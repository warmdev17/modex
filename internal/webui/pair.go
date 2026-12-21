package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/pair"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/remotehub"
)

const (
	maxPairStartBodyBytes = 8 * 1024
	minPairTTLSeconds     = 30
	maxPairTTLSeconds     = 900
	defaultPairTTLSeconds = 180
)

// PairDeps allows tests to override OS/network discovery for QR phone pairing.
type PairDeps struct {
	GOOS             string
	Hostname         func() (string, error)
	UserHomeDir      func() (string, error)
	CurrentSSHUser   func() string
	DetectHostIPs    func(override string) (string, []string, error)
	DetectSSHHostPin func(targetAddr string) string
	InstallKey       func(rawPublicKey, deviceName string) (pair.KeyInstallResult, error)
}

func (d PairDeps) withDefaults() PairDeps {
	if d.GOOS == "" {
		d.GOOS = runtime.GOOS
	}
	if d.Hostname == nil {
		d.Hostname = os.Hostname
	}
	if d.UserHomeDir == nil {
		d.UserHomeDir = os.UserHomeDir
	}
	if d.CurrentSSHUser == nil {
		d.CurrentSSHUser = relayclient.CurrentSSHUsername
	}
	if d.DetectHostIPs == nil {
		d.DetectHostIPs = pair.DetectHostCandidates
	}
	if d.DetectSSHHostPin == nil {
		d.DetectSSHHostPin = relayclient.DetectLocalSSHHostPin
	}
	return d
}

// PairStatusResponse describes the current desktop QR pairing state.
type PairStatusResponse struct {
	Status     string           `json:"status"`
	Mode       string           `json:"mode,omitempty"`
	URI        string           `json:"uri,omitempty"`
	QRSVG      string           `json:"qr_svg,omitempty"`
	ListenAddr string           `json:"listen_addr,omitempty"`
	ExpiresAt  string           `json:"expires_at,omitempty"`
	Payload    *pair.Payload    `json:"payload,omitempty"`
	Result     *pair.PairResult `json:"result,omitempty"`
	Error      string           `json:"error,omitempty"`
}

type activePairSession struct {
	gen    uint64
	srv    *pair.Server
	status PairStatusResponse
}

func (s *Server) pairDeps() PairDeps {
	if s.cfg.PairDeps != nil {
		return s.cfg.PairDeps.withDefaults()
	}
	return (PairDeps{}).withDefaults()
}

func (s *Server) cancelActivePair() {
	s.pairMu.Lock()
	sess := s.pairSession
	s.pairGen++
	var srv *pair.Server
	if sess != nil {
		srv = sess.srv
		sess.srv = nil
		if sess.status.Status == "waiting" || sess.status.Status == "prefill" {
			sess.status.Status = "cancelled"
			sess.status.URI = ""
			sess.status.QRSVG = ""
			if sess.status.Payload != nil {
				scrubbed := *sess.status.Payload
				scrubbed.Token = ""
				scrubbed.TLSPin = ""
				scrubbed.PairPort = 0
				sess.status.Payload = &scrubbed
			}
		}
	}
	s.pairMu.Unlock()
	if srv != nil {
		_ = srv.Close()
	}
}

func (s *Server) pairStatusSnapshot() PairStatusResponse {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	if s.pairSession == nil {
		return PairStatusResponse{Status: "idle"}
	}
	snap := s.pairSession.status
	if snap.Status != "waiting" && snap.Status != "prefill" {
		snap.URI = ""
		snap.QRSVG = ""
	}
	return snap
}

func (s *Server) handlePairStart(w http.ResponseWriter, r *http.Request) {
	s.hubMu.RLock()
	activeHost := s.activeHostID
	s.hubMu.RUnlock()
	if activeHost != "" && activeHost != remotehub.LocalProfileID {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "Switch active host back to This computer before pairing a phone.",
		})
		return
	}

	var req struct {
		Host       string `json:"host"`
		Port       int    `json:"port"`
		User       string `json:"user"`
		Name       string `json:"name"`
		SSHPin     string `json:"ssh_pin"`
		TTLSeconds int    `json:"ttl_seconds"`
		NoExchange bool   `json:"no_exchange"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPairStartBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "pairing request payload too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading pairing request"})
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pairing JSON payload"})
			return
		}
	}

	sshPort := req.Port
	if sshPort == 0 {
		sshPort = pair.DefaultSSHPort
	}
	if sshPort < 1 || sshPort > 65535 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "port must be between 1 and 65535"})
		return
	}

	ttlSec := req.TTLSeconds
	if ttlSec == 0 {
		ttlSec = defaultPairTTLSeconds
	}
	if !req.NoExchange && (ttlSec < minPairTTLSeconds || ttlSec > maxPairTTLSeconds) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ttl_seconds must be between 30 and 900"})
		return
	}

	deps := s.pairDeps()
	resolvedUser := strings.TrimSpace(req.User)
	if resolvedUser == "" {
		resolvedUser = strings.TrimSpace(deps.CurrentSSHUser())
	}
	if resolvedUser == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "could not determine current SSH username; specify user explicitly"})
		return
	}

	resolvedName := strings.TrimSpace(req.Name)
	if resolvedName == "" {
		if h, hErr := deps.Hostname(); hErr == nil {
			resolvedName = strings.TrimSpace(h)
		}
	}

	primaryHost, alternates, err := deps.DetectHostIPs(strings.TrimSpace(req.Host))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	resolvedPin := strings.TrimSpace(req.SSHPin)
	if resolvedPin == "" {
		probeAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(sshPort))
		resolvedPin = strings.TrimSpace(deps.DetectSSHHostPin(probeAddr))
	}
	if resolvedPin == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "Could not detect local SSH host-key SHA256 fingerprint. Ensure an SSH server is running on this computer or provide ssh_pin explicitly.",
		})
		return
	}

	platform := pair.PlatformPOSIX
	if deps.GOOS == "windows" {
		platform = pair.PlatformWin
	}

	basePayload := pair.Payload{
		Host:        primaryHost,
		Alternates:  alternates,
		SSHPort:     sshPort,
		SSHUser:     resolvedUser,
		SSHPin:      resolvedPin,
		Platform:    platform,
		DisplayName: resolvedName,
	}

	s.cancelActivePair()

	if req.NoExchange {
		norm, normErr := basePayload.Normalized()
		if normErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": normErr.Error()})
			return
		}
		uri, encErr := norm.Encode()
		if encErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": encErr.Error()})
			return
		}
		qrSVG, qrErr := pair.RenderSVG(uri, 2)
		if qrErr != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": qrErr.Error()})
			return
		}
		s.pairMu.Lock()
		s.pairGen++
		snap := PairStatusResponse{
			Status:  "prefill",
			Mode:    "prefill_only",
			URI:     uri,
			QRSVG:   qrSVG,
			Payload: &norm,
		}
		s.pairSession = &activePairSession{
			gen:    s.pairGen,
			status: snap,
		}
		s.pairMu.Unlock()
		writeJSON(w, http.StatusOK, snap)
		return
	}

	homeDir, homeErr := deps.UserHomeDir()
	if (homeErr != nil || strings.TrimSpace(homeDir) == "") && deps.InstallKey == nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cannot resolve user home directory for ~/.ssh/authorized_keys"})
		return
	}

	srv, err := pair.StartServer(s.ctx, pair.ServerConfig{
		Payload:    basePayload,
		TTL:        time.Duration(ttlSec) * time.Second,
		HomeDir:    homeDir,
		InstallKey: deps.InstallKey,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	fullPayload := srv.Payload()
	uri, err := srv.URI()
	if err != nil {
		_ = srv.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	qrSVG, err := pair.RenderSVG(uri, 2)
	if err != nil {
		_ = srv.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	snap := PairStatusResponse{
		Status:     "waiting",
		Mode:       "key_exchange",
		URI:        uri,
		QRSVG:      qrSVG,
		ListenAddr: srv.ListenAddr().String(),
		ExpiresAt:  srv.ExpiresAt().UTC().Format(time.RFC3339),
		Payload:    &fullPayload,
	}

	s.pairMu.Lock()
	s.pairGen++
	gen := s.pairGen
	s.pairSession = &activePairSession{
		gen:    gen,
		srv:    srv,
		status: snap,
	}
	s.pairMu.Unlock()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		res, waitErr := srv.Wait(s.ctx)

		s.pairMu.Lock()
		defer s.pairMu.Unlock()
		if s.pairSession == nil || s.pairSession.gen != gen {
			return
		}
		s.pairSession.srv = nil
		s.pairSession.status.URI = ""
		s.pairSession.status.QRSVG = ""
		if s.pairSession.status.Payload != nil {
			scrubbed := *s.pairSession.status.Payload
			scrubbed.Token = ""
			scrubbed.TLSPin = ""
			scrubbed.PairPort = 0
			s.pairSession.status.Payload = &scrubbed
		}
		if waitErr == nil {
			copied := res
			s.pairSession.status.Status = "paired"
			s.pairSession.status.Result = &copied
			s.pairSession.status.Error = ""
			return
		}
		switch {
		case errors.Is(waitErr, pair.ErrExpired):
			s.pairSession.status.Status = "expired"
		case errors.Is(waitErr, pair.ErrTooManyAttempts):
			s.pairSession.status.Status = "aborted"
		case errors.Is(waitErr, context.Canceled):
			s.pairSession.status.Status = "cancelled"
		default:
			s.pairSession.status.Status = "error"
		}
		s.pairSession.status.Error = waitErr.Error()
	}()

	writeJSON(w, http.StatusOK, snap)
}

func (s *Server) handlePairStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.pairStatusSnapshot())
}

func (s *Server) handlePairCancel(w http.ResponseWriter, _ *http.Request) {
	s.cancelActivePair()
	writeJSON(w, http.StatusOK, s.pairStatusSnapshot())
}
