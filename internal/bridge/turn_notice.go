package bridge

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode"

	"github.com/warmdev/modex/internal/diagnostic"
)

// SanitizeNotificationPreview strips control characters, normalizes whitespace to
// single spaces, and caps length in runes for notification previews.
func SanitizeNotificationPreview(raw string, maxRunes int) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(min(len(raw), maxRunes*4))
	for _, r := range raw {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			b.WriteByte(' ')
		case r < 0x20 || r == 0x7f || unicode.IsControl(r):
			continue
		default:
			b.WriteRune(r)
		}
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes <= 0 || cleaned == "" {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) <= maxRunes {
		return cleaned
	}
	return strings.TrimSpace(string(runes[:maxRunes-1])) + "…"
}

// This boundary is mobile-only: native TUI clients retain the original event.
func mobileEventParams(method string, raw json.RawMessage) (json.RawMessage, error) {
	if method == "thread/goal/updated" || method == "thread/goal/cleared" {
		var event struct {
			ThreadID string          `json:"threadId"`
			TurnID   *string         `json:"turnId"`
			Goal     json.RawMessage `json:"goal"`
		}
		if json.Unmarshal(raw, &event) != nil || event.ThreadID == "" {
			return nil, errors.New("invalid goal event")
		}
		if method == "thread/goal/cleared" {
			return json.Marshal(map[string]any{"threadId": event.ThreadID})
		}
		g, err := projectGoal(event.Goal, event.ThreadID)
		if err != nil || g == nil {
			return nil, errors.New("invalid goal event")
		}
		native := nativeGoal{g.ThreadID, g.Objective, g.Status, g.TokenBudget, g.TokensUsed, g.TimeUsedSeconds, g.CreatedAt, g.UpdatedAt}
		return json.Marshal(map[string]any{"threadId": event.ThreadID, "turnId": event.TurnID, "goal": native})
	}
	if method == "item/started" || method == "item/completed" || method == "item/fileChange/patchUpdated" {
		return mobileActivityParams(method, raw)
	}
	if method == "thread/settings/updated" || method == "thread/tokenUsage/updated" || method == "account/rateLimits/updated" {
		var event struct {
			ThreadID string          `json:"threadId"`
			TurnID   string          `json:"turnId"`
			Settings json.RawMessage `json:"threadSettings"`
			Usage    json.RawMessage `json:"tokenUsage"`
			Limits   json.RawMessage `json:"rateLimits"`
		}
		if json.Unmarshal(raw, &event) != nil {
			return nil, errors.New("invalid Codex event")
		}
		switch method {
		case "thread/settings/updated":
			var native struct {
				Mode struct {
					Mode string `json:"mode"`
				} `json:"collaborationMode"`
				Model    string          `json:"model"`
				Effort   *string         `json:"effort"`
				Approval json.RawMessage `json:"approvalPolicy"`
				Reviewer string          `json:"approvalsReviewer"`
				Sandbox  json.RawMessage `json:"sandboxPolicy"`
				Profile  json.RawMessage `json:"activePermissionProfile"`
			}
			if json.Unmarshal(event.Settings, &native) != nil {
				return nil, errors.New("invalid settings event")
			}
			raw, _ := json.Marshal(map[string]any{"approvalPolicy": native.Approval, "approvalsReviewer": native.Reviewer, "sandbox": native.Sandbox, "activePermissionProfile": native.Profile})
			safe, err := projectSession(raw)
			if err != nil {
				return nil, err
			}
			settingsMap := map[string]any{
				"collaborationMode":  map[string]string{"mode": native.Mode.Mode},
				"permission_profile": safe.Profile,
				"sandbox":            safe.Sandbox,
				"approval_policy":    safe.Approval,
				"approvals_reviewer": safe.Reviewer,
			}
			if native.Model != "" {
				settingsMap["model"] = native.Model
			}
			var rawFields map[string]json.RawMessage
			if json.Unmarshal(event.Settings, &rawFields) == nil {
				if _, ok := rawFields["effort"]; ok {
					settingsMap["effort"] = native.Effort
				}
			}
			return json.Marshal(map[string]any{"threadId": event.ThreadID, "threadSettings": settingsMap})
		case "thread/tokenUsage/updated":
			return json.Marshal(map[string]any{"threadId": event.ThreadID, "turnId": event.TurnID, "tokenUsage": SafeUsage(event.Usage)})
		default:
			return json.Marshal(map[string]any{"rateLimits": safeRateLimits(append(append([]byte(`{"rateLimits":`), event.Limits...), '}'))})
		}
	}
	if method != "error" && method != "turn/completed" {
		return raw, nil
	}
	var params map[string]json.RawMessage
	if json.Unmarshal(raw, &params) != nil || params == nil {
		return nil, errors.New("invalid Codex event")
	}
	if method == "error" {
		var retry bool
		_ = json.Unmarshal(params["willRetry"], &retry)
		notice := diagnostic.Notice(params["error"], retry)
		// Error envelopes are projected, not copied: unknown error fields may contain credentials.
		projected := map[string]any{"notice": notice, "error": map[string]string{"message": notice.Message}, "willRetry": retry}
		for _, key := range []string{"threadId", "turnId"} {
			var id string
			if json.Unmarshal(params[key], &id) == nil {
				projected[key] = id
			}
		}
		for _, key := range []string{"is_subagent", "subagent"} {
			var flag bool
			if json.Unmarshal(params[key], &flag) == nil && flag {
				projected["is_subagent"] = true
				break
			}
		}
		var orchStep bool
		if json.Unmarshal(params["is_orch_step"], &orchStep) == nil && orchStep {
			projected["is_orch_step"] = true
		}
		return json.Marshal(projected)
	}
	var turn map[string]json.RawMessage
	if json.Unmarshal(params["turn"], &turn) != nil || turn == nil {
		return nil, errors.New("invalid completed turn")
	}
	if errRaw := turn["error"]; len(errRaw) > 0 && string(errRaw) != "null" {
		notice := diagnostic.Notice(errRaw, false)
		turn["notice"], _ = json.Marshal(notice)
		turn["error"], _ = json.Marshal(map[string]string{"message": notice.Message})
		params["turn"], _ = json.Marshal(turn)
	}
	return json.Marshal(params)
}
