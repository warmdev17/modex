package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"

	"github.com/warmdev/modex/internal/notify"
)

const maxNotifyBodyBytes = 16 * 1024

func (s *Server) handleNotify(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxNotifyBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "notification payload exceeds 16 KiB limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading notification payload"})
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty notification payload"})
		return
	}

	var req struct {
		Title      string `json:"title"`
		Body       string `json:"body"`
		Tag        string `json:"tag"`
		Urgency    string `json:"urgency"`
		Sound      bool   `json:"sound"`
		ThreadID   string `json:"thread_id"`
		OrchRunID  string `json:"orch_run_id"`
		HostID     string `json:"host_id"`
		DecisionID string `json:"decision_id"`
	}
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid notification JSON payload"})
		return
	}

	title := notify.SanitizeText(req.Title, 100, false)
	body := notify.SanitizeText(req.Body, 240, true)
	if title == "" && body == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "notification title or body required"})
		return
	}

	threadID := notify.SanitizeText(req.ThreadID, 200, false)
	orchRunID := notify.SanitizeText(req.OrchRunID, 200, false)
	hostID := notify.SanitizeText(req.HostID, 120, false)
	decisionID := notify.SanitizeText(req.DecisionID, 200, false)

	caps := notify.Capabilities{}
	if s.notifyDisp != nil {
		caps = s.notifyDisp.Capabilities()
	}
	if !caps.NativeOS || s.notifyDisp == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":        false,
			"native_os": caps.NativeOS,
			"backend":   caps.Backend,
			"in_ssh":    caps.InSSH,
		})
		return
	}

	activationURI := ""
	if s.clientKind == "desktop" {
		q := url.Values{}
		if hostID != "" {
			q.Set("host", hostID)
		}
		if threadID != "" {
			q.Set("thread", threadID)
		}
		if orchRunID != "" {
			q.Set("orch_run", orchRunID)
		}
		if decisionID != "" {
			q.Set("decision", decisionID)
		}
		if encoded := q.Encode(); encoded != "" {
			activationURI = notify.SanitizeActivationURI("modex://open?" + encoded)
		}
	}

	soundPath := ""
	if req.Sound && s.cfgStore != nil {
		soundPath = s.cfgStore.LoadShared().Notifications.CustomSoundPath
	}
	notifyReq := notify.Request{
		Title:         title,
		Body:          body,
		Tag:           notify.SanitizeTag(req.Tag),
		Urgency:       req.Urgency,
		Sound:         req.Sound,
		SoundPath:     soundPath,
		ActivationURI: activationURI,
		OnClick: func() {
			if s.ctx.Err() != nil {
				return
			}
			s.broadcastWS(mustMarshalJSON(map[string]any{
				"type":        "notification_click",
				"thread_id":   threadID,
				"orch_run_id": orchRunID,
				"host_id":     hostID,
				"decision_id": decisionID,
			}), false)
		},
	}
	s.notifyDisp.SendAsync(s.ctx, notifyReq)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":        true,
		"native_os": caps.NativeOS,
		"backend":   caps.Backend,
		"in_ssh":    caps.InSSH,
	})
}
