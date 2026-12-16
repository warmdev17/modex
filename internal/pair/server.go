package pair

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/relayproto"
)

const (
	DefaultTTL          = 3 * time.Minute
	MaxTTL              = 15 * time.Minute
	maxPairRequestBytes = 16 * 1024
	maxFailedAttempts   = 5
)

var (
	// ErrExpired indicates the pairing window elapsed before a valid phone completed registration.
	ErrExpired = errors.New("pairing session expired")
	// ErrTooManyAttempts indicates repeated invalid requests aborted the pairing session.
	ErrTooManyAttempts = errors.New("too many invalid pairing attempts")
)

// ServerConfig configures the ephemeral TLS-pinned public-key exchange listener.
type ServerConfig struct {
	Payload    Payload
	BindHost   string
	PairPort   int
	TTL        time.Duration
	HomeDir    string
	InstallKey func(rawPublicKey, deviceName string) (KeyInstallResult, error)
}

// PairResult describes the outcome of a completed pairing exchange.
type PairResult struct {
	AuthorizedKeysPath string   `json:"authorized_keys_path"`
	KeyFingerprint     string   `json:"key_fingerprint"`
	DeviceName         string   `json:"device_name,omitempty"`
	RemoteAddr         string   `json:"remote_addr,omitempty"`
	Warnings           []string `json:"warnings,omitempty"`
}

type pairRequest struct {
	Token      string `json:"token"`
	PublicKey  string `json:"public_key"`
	DeviceName string `json:"device_name"`
}

type pairResponse struct {
	OK             bool     `json:"ok"`
	Error          string   `json:"error,omitempty"`
	SSHPort        int      `json:"ssh_port,omitempty"`
	SSHUser        string   `json:"ssh_user,omitempty"`
	SSHPin         string   `json:"ssh_pin,omitempty"`
	Platform       string   `json:"platform,omitempty"`
	KeyFingerprint string   `json:"key_fingerprint,omitempty"`
	Warnings       []string `json:"warnings,omitempty"`
}

// Server owns a single-use ephemeral TLS HTTPS endpoint (`POST /v1/pair`) for onboarding.
type Server struct {
	payload    Payload
	expiresAt  time.Time
	token      string
	installKey func(rawPublicKey, deviceName string) (KeyInstallResult, error)
	srv        *http.Server
	ln         net.Listener

	mu             sync.Mutex
	inFlight       bool
	committing     bool
	done           bool
	failedAttempts int

	outcomeRes PairResult
	outcomeErr error
	doneSignal chan struct{}
	doneOnce   sync.Once
	closeOnce  sync.Once
	timer      *time.Timer
}

// StartServer starts a single-use TLS-pinned HTTPS pairing server bound cleanly on BindHost:PairPort.
func StartServer(ctx context.Context, cfg ServerConfig) (*Server, error) {
	basePayload, err := cfg.Payload.Normalized()
	if err != nil {
		return nil, err
	}
	if basePayload.PairPort != 0 || basePayload.TLSPin != "" || basePayload.Token != "" {
		return nil, errors.New("server config payload must not pre-populate exchange credentials")
	}

	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = DefaultTTL
	}
	if ttl > MaxTTL {
		return nil, fmt.Errorf("pairing TTL exceeds maximum of %s", MaxTTL)
	}

	installFn := cfg.InstallKey
	if installFn == nil {
		home := strings.TrimSpace(cfg.HomeDir)
		if home == "" {
			home, err = os.UserHomeDir()
			if err != nil {
				return nil, fmt.Errorf("resolve home directory: %w", err)
			}
		}
		installFn = func(rawPublicKey, deviceName string) (KeyInstallResult, error) {
			return UpsertAuthorizedKey(home, rawPublicKey, deviceName)
		}
	}

	token, err := GenerateToken()
	if err != nil {
		return nil, fmt.Errorf("generate pairing token: %w", err)
	}

	tlsCert, tlsPin, err := generateEphemeralTLSCert(basePayload.Candidates(), ttl)
	if err != nil {
		return nil, fmt.Errorf("generate ephemeral TLS certificate: %w", err)
	}

	listenAddr := net.JoinHostPort(strings.TrimSpace(cfg.BindHost), strconv.Itoa(cfg.PairPort))
	rawLn, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", listenAddr, err)
	}
	tcpAddr, ok := rawLn.Addr().(*net.TCPAddr)
	if !ok || tcpAddr.Port <= 0 {
		_ = rawLn.Close()
		return nil, errors.New("unexpected listener address type")
	}

	tlsCfg := &tls.Config{
		Certificates: []tls.Certificate{tlsCert},
		MinVersion:   tls.VersionTLS12,
	}
	tlsLn := tls.NewListener(rawLn, tlsCfg)

	basePayload.PairPort = tcpAddr.Port
	basePayload.TLSPin = tlsPin
	basePayload.Token = token

	s := &Server{
		payload:    basePayload,
		expiresAt:  time.Now().Add(ttl),
		token:      token,
		installKey: installFn,
		ln:         tlsLn,
		doneSignal: make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/pair", s.handlePair)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeJSONResponse(w, http.StatusNotFound, pairResponse{OK: false, Error: "not found"})
	})

	s.srv = &http.Server{
		Handler:           mux,
		ErrorLog:          log.New(io.Discard, "", 0),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}

	s.mu.Lock()
	s.timer = time.AfterFunc(ttl, func() {
		s.abort(ErrExpired)
	})
	s.mu.Unlock()

	go func() {
		_ = s.srv.Serve(tlsLn)
	}()

	if ctx != nil && ctx.Done() != nil {
		go func() {
			select {
			case <-ctx.Done():
				s.abort(ctx.Err())
			case <-s.doneSignal:
			}
		}()
	}

	return s, nil
}

// Payload returns the full pairing URI payload including the ephemeral exchange port, TLS pin, and one-time token.
func (s *Server) Payload() Payload {
	return s.payload
}

// URI returns the encoded modex://pair/v1?... URI ready to render into a QR code.
func (s *Server) URI() (string, error) {
	return s.payload.Encode()
}

// ExpiresAt returns when the pairing session expires.
func (s *Server) ExpiresAt() time.Time {
	return s.expiresAt
}

// ListenAddr returns the active local TCP address of the ephemeral HTTPS server.
func (s *Server) ListenAddr() net.Addr {
	return s.ln.Addr()
}

// Wait blocks until a device pairs cleanly, the TTL expires, too many invalid attempts abort, or ctx is canceled.
func (s *Server) Wait(ctx context.Context) (PairResult, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-s.doneSignal:
		return s.outcomeRes, s.outcomeErr
	case <-ctx.Done():
		s.abort(ctx.Err())
		<-s.doneSignal
		return s.outcomeRes, s.outcomeErr
	}
}

// Close shuts down the pairing server if still active.
func (s *Server) Close() error {
	s.abort(context.Canceled)
	return nil
}

func (s *Server) finish(res PairResult, err error) {
	s.doneOnce.Do(func() {
		s.mu.Lock()
		timer := s.timer
		s.timer = nil
		s.mu.Unlock()
		if timer != nil {
			timer.Stop()
		}
		s.outcomeRes = res
		s.outcomeErr = err
		close(s.doneSignal)
	})
}

func (s *Server) abort(err error) {
	s.mu.Lock()
	if s.done || (s.committing && errors.Is(err, ErrExpired)) {
		shouldClose := !s.committing
		s.mu.Unlock()
		if shouldClose {
			s.closeServerAsync()
		}
		return
	}
	s.done = true
	s.mu.Unlock()

	if err == nil {
		err = context.Canceled
	}
	s.finish(PairResult{}, err)
	s.closeServerAsync()
}

func (s *Server) closeServerAsync() {
	s.closeOnce.Do(func() {
		go func() {
			s.srv.SetKeepAlivesEnabled(false)
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if err := s.srv.Shutdown(ctx); err != nil {
				_ = s.srv.Close()
			}
		}()
	})
}

func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONResponse(w, http.StatusMethodNotAllowed, pairResponse{OK: false, Error: "method not allowed"})
		return
	}

	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		writeJSONResponse(w, http.StatusGone, pairResponse{OK: false, Error: "pairing session is no longer active"})
		return
	}
	if s.inFlight {
		s.mu.Unlock()
		writeJSONResponse(w, http.StatusConflict, pairResponse{OK: false, Error: "pairing request already in progress"})
		return
	}
	s.inFlight = true
	s.mu.Unlock()

	resetInFlight := true
	defer func() {
		if resetInFlight {
			s.mu.Lock()
			s.inFlight = false
			s.mu.Unlock()
		}
	}()

	bodyBytes, err := io.ReadAll(io.LimitReader(r.Body, maxPairRequestBytes+1))
	if err != nil {
		writeJSONResponse(w, http.StatusBadRequest, pairResponse{OK: false, Error: "could not read pairing request"})
		return
	}
	if len(bodyBytes) > maxPairRequestBytes {
		writeJSONResponse(w, http.StatusRequestEntityTooLarge, pairResponse{OK: false, Error: "pairing request too large"})
		return
	}

	var req pairRequest
	if err := json.Unmarshal(bodyBytes, &req); err != nil {
		if s.recordInvalidAttempt() {
			writeJSONResponse(w, http.StatusUnauthorized, pairResponse{OK: false, Error: "too many invalid pairing attempts"})
			return
		}
		writeJSONResponse(w, http.StatusBadRequest, pairResponse{OK: false, Error: "invalid JSON pairing payload"})
		return
	}

	if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(req.Token)), []byte(s.token)) != 1 {
		s.recordInvalidAttempt()
		writeJSONResponse(w, http.StatusUnauthorized, pairResponse{OK: false, Error: "invalid or expired pairing token"})
		return
	}

	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		writeJSONResponse(w, http.StatusGone, pairResponse{OK: false, Error: "pairing session is no longer active"})
		return
	}
	s.committing = true
	s.mu.Unlock()

	installRes, err := s.installKey(req.PublicKey, req.DeviceName)
	if err != nil {
		s.mu.Lock()
		s.committing = false
		expiredWhileWaiting := !s.done && time.Now().After(s.expiresAt)
		s.mu.Unlock()
		if expiredWhileWaiting {
			s.abort(ErrExpired)
		}
		if errors.Is(err, ErrInvalidPublicKey) {
			s.recordInvalidAttempt()
			writeJSONResponse(w, http.StatusBadRequest, pairResponse{OK: false, Error: err.Error()})
			return
		}
		writeJSONResponse(w, http.StatusInternalServerError, pairResponse{OK: false, Error: "could not register SSH key on host"})
		return
	}

	s.mu.Lock()
	s.committing = false
	if s.done {
		s.mu.Unlock()
		writeJSONResponse(w, http.StatusGone, pairResponse{OK: false, Error: "pairing session expired"})
		return
	}
	s.done = true
	s.inFlight = false
	resetInFlight = false
	s.mu.Unlock()

	s.srv.SetKeepAlivesEnabled(false)
	w.Header().Set("Connection", "close")
	writeJSONResponse(w, http.StatusOK, pairResponse{
		OK:             true,
		SSHPort:        s.payload.SSHPort,
		SSHUser:        s.payload.SSHUser,
		SSHPin:         s.payload.SSHPin,
		Platform:       s.payload.Platform,
		KeyFingerprint: installRes.KeyFingerprint,
		Warnings:       installRes.Warnings,
	})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}

	s.finish(PairResult{
		AuthorizedKeysPath: installRes.AuthorizedKeysPath,
		KeyFingerprint:     installRes.KeyFingerprint,
		DeviceName:         strings.TrimSpace(req.DeviceName),
		RemoteAddr:         r.RemoteAddr,
		Warnings:           installRes.Warnings,
	}, nil)
	s.closeServerAsync()
}

func (s *Server) recordInvalidAttempt() bool {
	s.mu.Lock()
	if s.done {
		s.mu.Unlock()
		return true
	}
	s.failedAttempts++
	aborted := s.failedAttempts >= maxFailedAttempts
	if aborted {
		s.done = true
	}
	s.mu.Unlock()
	if aborted {
		s.finish(PairResult{}, ErrTooManyAttempts)
		s.closeServerAsync()
	}
	return aborted
}

func writeJSONResponse(w http.ResponseWriter, status int, payload pairResponse) {
	body, err := json.Marshal(payload)
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	body = append(body, '\n')
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func generateEphemeralTLSCert(candidates []string, ttl time.Duration) (tls.Certificate, string, error) {
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	serialLimit := new(big.Int).Lsh(big.NewInt(1), 128)
	serial, err := rand.Int(rand.Reader, serialLimit)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	now := time.Now().UTC()
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "Modex Direct SSH Pairing"},
		NotBefore:    now.Add(-2 * time.Minute),
		NotAfter:     now.Add(ttl + 10*time.Minute),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
	}
	for _, c := range candidates {
		if addr, err := netip.ParseAddr(c); err == nil {
			ip := net.IP(addr.AsSlice())
			if !containsIP(tmpl.IPAddresses, ip) {
				tmpl.IPAddresses = append(tmpl.IPAddresses, ip)
			}
			continue
		}
		if c != "" {
			tmpl.DNSNames = append(tmpl.DNSNames, c)
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tlsCert := tls.Certificate{
		Certificate: [][]byte{der},
		PrivateKey:  priv,
	}
	return tlsCert, relayproto.CertFingerprint(der), nil
}

func containsIP(list []net.IP, target net.IP) bool {
	for _, existing := range list {
		if existing.Equal(target) {
			return true
		}
	}
	return false
}
