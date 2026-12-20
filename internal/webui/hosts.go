package webui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

const maxHostsJSONBody = 1 << 20

func decodeBoundedJSON(r *http.Request, dst any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, maxHostsJSONBody+1))
	if err != nil {
		return err
	}
	if len(raw) > maxHostsJSONBody {
		return errors.New("request body exceeds maximum size")
	}
	return json.Unmarshal(raw, dst)
}

func (s *Server) activeHostSnapshot() (id, name, transport string) {
	s.hubMu.RLock()
	defer s.hubMu.RUnlock()
	return s.activeHostID, s.activeHostName, s.activeTransport
}

func (s *Server) switchHost(targetID string) (id, name, transport string, err error) {
	s.hostOpMu.Lock()
	defer s.hostOpMu.Unlock()
	return s.switchHostLocked(targetID)
}

func (s *Server) switchHostLocked(targetID string) (id, name, transport string, err error) {
	id = strings.TrimSpace(targetID)
	if id == "" || id == remotehub.LocalProfileID {
		id = remotehub.LocalProfileID
		name = "This computer"
		transport = "local"
	} else {
		prof, gErr := s.hostStore.Get(id)
		if gErr != nil {
			return "", "", "", gErr
		}
		name = prof.Name
		transport = prof.Mode
	}

	var oldHub HubConn
	s.hubMu.Lock()
	s.hostGen++
	s.clearMediaTickets()
	s.activeHostID = id
	s.activeHostName = name
	s.activeTransport = transport
	s.lastCursor = 0
	s.lastInst = ""
	s.hubReady = supervisor.HubReady{}
	s.hubErr = ""
	oldHub = s.hub
	s.hub = nil
	cancel := s.dialCancel
	s.dialCancel = nil
	s.broadcastWS(mustMarshalJSON(map[string]any{
		"type":           "host_switched",
		"host_id":        id,
		"host_name":      name,
		"host_transport": transport,
	}), false)
	s.broadcastWS(mustMarshalJSON(map[string]any{
		"type":           "hub_status",
		"connected":      false,
		"reconnecting":   true,
		"error":          "",
		"host_id":        id,
		"host_name":      name,
		"host_transport": transport,
	}), false)
	s.hubMu.Unlock()

	if cancel != nil {
		cancel()
	}
	if oldHub != nil {
		_ = oldHub.Close()
	}
	s.closeActivePreview()
	select {
	case s.hostWakeCh <- struct{}{}:
	default:
	}

	return id, name, transport, nil
}

func (s *Server) handleListHosts(w http.ResponseWriter, _ *http.Request) {
	saved, err := s.hostStore.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	out := make([]remotehub.PublicProfile, 0, 1+len(saved))
	out = append(out, remotehub.LocalPublicProfile(runtime.GOOS+"/"+runtime.GOARCH))
	for _, p := range saved {
		out = append(out, p.ToPublic())
	}
	activeID, activeName, activeTr := s.activeHostSnapshot()
	writeJSON(w, http.StatusOK, map[string]any{
		"active_host_id":        activeID,
		"active_host_name":      activeName,
		"active_host_transport": activeTr,
		"hosts":                 out,
	})
}

func (s *Server) handleSaveHost(w http.ResponseWriter, r *http.Request) {
	var in remotehub.SaveHostInput
	if err := decodeBoundedJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid host JSON payload"})
		return
	}
	s.hostOpMu.Lock()
	saved, err := s.hostStore.Upsert(in)
	if err != nil {
		s.hostOpMu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	activeID, _, _ := s.activeHostSnapshot()
	if saved.ID == activeID {
		_, _, _, _ = s.switchHostLocked(saved.ID)
	}
	s.hostOpMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"host":           saved.ToPublic(),
		"active_host_id": activeID,
	})
}

func (s *Server) handleDeleteHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || id == remotehub.LocalProfileID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": remotehub.ErrCannotDeleteLocal.Error()})
		return
	}
	s.hostOpMu.Lock()
	activeID, _, _ := s.activeHostSnapshot()
	if err := s.hostStore.Delete(id); err != nil {
		s.hostOpMu.Unlock()
		status := http.StatusBadRequest
		if errors.Is(err, remotehub.ErrHostNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	if activeID == id {
		_, _, _, _ = s.switchHostLocked(remotehub.LocalProfileID)
	}
	newActive, _, _ := s.activeHostSnapshot()
	s.hostOpMu.Unlock()
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"active_host_id": newActive,
	})
}

func (s *Server) handleConnectHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	resolvedID, name, tr, err := s.switchHost(id)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, remotehub.ErrHostNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":             true,
		"host_id":        resolvedID,
		"host_name":      name,
		"host_transport": tr,
	})
}

func (s *Server) handleTestHost(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if id == "" || id == remotehub.LocalProfileID {
		start := time.Now()
		hc, _, err := s.cfg.Dialer(ctx, s.stateDir, supervisor.HubDialOptions{
			ClientID:     s.clientID + "-probe",
			ClientKind:   s.clientKind,
			IgnoreEvents: true,
		})
		lat := time.Since(start).Milliseconds()
		if err != nil {
			writeJSON(w, http.StatusOK, remotehub.TestResult{
				OK:        false,
				Transport: "local",
				LatencyMS: lat,
				Error:     err.Error(),
			})
			return
		}
		inst := hc.Ready().Instance
		_ = hc.Close()
		writeJSON(w, http.StatusOK, remotehub.TestResult{
			OK:            true,
			Transport:     "local",
			LatencyMS:     lat,
			RemoteVersion: inst,
		})
		return
	}

	prof, err := s.hostStore.Get(id)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, remotehub.ErrHostNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	res := s.remoteTester(ctx, prof)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleParsePairURI(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URI string `json:"uri"`
	}
	if err := decodeBoundedJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
		return
	}
	parsed, err := remotehub.ParsePairURI(body.URI)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"parsed": parsed})
}

func (s *Server) handleDiscoverRelayHosts(w http.ResponseWriter, r *http.Request) {
	var body struct {
		HostID      string `json:"host_id"`
		RelayURL    string `json:"relay_url"`
		RelayTLSPin string `json:"relay_tls_pin"`
		RelayToken  string `json:"relay_token"`
	}
	if err := decodeBoundedJSON(r, &body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request payload"})
		return
	}
	if !remotehub.ValidRelayControlURL(body.RelayURL) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid Cloud Relay URL"})
		return
	}
	token := strings.TrimSpace(body.RelayToken)
	if token == "" && strings.TrimSpace(body.HostID) != "" {
		prof, err := s.hostStore.Get(strings.TrimSpace(body.HostID))
		if err != nil {
			status := http.StatusBadRequest
			if errors.Is(err, remotehub.ErrHostNotFound) {
				status = http.StatusNotFound
			}
			writeJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		if strings.TrimSpace(prof.RelayToken) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cloud Relay client token is required"})
			return
		}
		if !strings.EqualFold(remotehub.NormalizeControlHTTPBase(prof.RelayURL), remotehub.NormalizeControlHTTPBase(body.RelayURL)) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Enter the Relay token for the updated Relay URL"})
			return
		}
		token = prof.RelayToken
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	hosts, err := remotehub.DiscoverRelayHosts(ctx, body.RelayURL, body.RelayTLSPin, token)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": hosts})
}
