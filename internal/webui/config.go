package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

const maxConfigBodyBytes = 64 * 1024

func (s *Server) handleGetConfig(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.cfgStore.LoadBundle())
}

func (s *Server) handlePutConfig(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxConfigBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "config payload exceeds 64 KiB limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading config payload"})
		return
	}
	var req struct {
		Shared  json.RawMessage `json:"shared"`
		Desktop json.RawMessage `json:"desktop"`
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty JSON body"})
		return
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON config payload"})
		return
	}

	var sharedPatch json.RawMessage
	sharedTrim := bytes.TrimSpace(req.Shared)
	if len(sharedTrim) > 0 && string(sharedTrim) != "null" {
		if sharedTrim[0] != '{' {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "shared config patch must be a JSON object"})
			return
		}
		sharedPatch = sharedTrim
	}

	var desktopPatch json.RawMessage
	desktopTrim := bytes.TrimSpace(req.Desktop)
	if len(desktopTrim) > 0 && string(desktopTrim) != "null" {
		if desktopTrim[0] != '{' {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "desktop config patch must be a JSON object"})
			return
		}
		desktopPatch = desktopTrim
	}

	prevSoundPath := s.cfgStore.LoadShared().Notifications.CustomSoundPath
	bundle, err := s.cfgStore.ApplyPatchJSON(sharedPatch, desktopPatch)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid config patch: " + err.Error()})
		return
	}
	if len(sharedPatch) > 0 {
		cleanupManagedNotificationSoundIfChanged(s.cfgStore.Dir(), prevSoundPath, bundle.Shared.Notifications.CustomSoundPath)
	}

	writeJSON(w, http.StatusOK, bundle)
}

func (s *Server) handleResetConfig(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "reset payload too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading reset payload"})
		return
	}
	scope := "all"
	if len(bytes.TrimSpace(raw)) > 0 {
		var req struct {
			Scope string `json:"scope"`
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid reset payload"})
			return
		}
		if trimmed := strings.ToLower(strings.TrimSpace(req.Scope)); trimmed != "" {
			switch trimmed {
			case "shared", "desktop", "tui", "all":
				scope = trimmed
			default:
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid reset scope (expected shared, desktop, tui, or all)"})
				return
			}
		}
	}

	prevSoundPath := s.cfgStore.LoadShared().Notifications.CustomSoundPath
	bundle, err := s.cfgStore.Reset(scope)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed resetting config: " + err.Error()})
		return
	}
	if scope == "shared" || scope == "all" {
		cleanupManagedNotificationSoundIfChanged(s.cfgStore.Dir(), prevSoundPath, bundle.Shared.Notifications.CustomSoundPath)
	}
	writeJSON(w, http.StatusOK, bundle)
}
