package relayproto

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

const (
	PushKindDecisionRequired = "decision_required"
	PushKindDecisionResolved = "decision_resolved"
	PushKindTurnCompleted    = "turn_completed"
	PushKindTurnFailed       = "turn_failed"

	PushDecisionApproval = "approval"
	PushDecisionQuestion = "question"

	MaxPushEventBodyBytes = 4096
	MaxPushTitleRunes     = 80
)

// PushEvent is the metadata-only notification envelope sent from modex-host -> modex-cloud -> Android.
// It intentionally excludes prompts, assistant text, diffs, commands, paths, and raw error details.
type PushEvent struct {
	EventID      string `json:"event_id"`
	HostID       string `json:"host_id"`
	HostName     string `json:"host_name,omitempty"`
	ThreadID     string `json:"thread_id"`
	Agent        string `json:"agent,omitempty"`
	Kind         string `json:"kind"`
	DecisionID   string `json:"decision_id,omitempty"`
	DecisionKind string `json:"decision_kind,omitempty"`
	TurnID       string `json:"turn_id,omitempty"`
	Title        string `json:"title,omitempty"`
	TimestampMS  int64  `json:"timestamp_ms"`
}

type PushDeviceRegistrationRequest struct {
	DeviceID string `json:"device_id"`
	Platform string `json:"platform"`
	Label    string `json:"label,omitempty"`
	FCMToken string `json:"fcm_token,omitempty"`
}

type PushDeviceRegistrationResponse struct {
	DeviceID   string `json:"device_id"`
	FCMEnabled bool   `json:"fcm_enabled"`
	WSURL      string `json:"ws_url,omitempty"`
}

func ValidPushKind(kind string) bool {
	switch kind {
	case PushKindDecisionRequired, PushKindDecisionResolved, PushKindTurnCompleted, PushKindTurnFailed:
		return true
	default:
		return false
	}
}

// SanitizePushField removes control characters, normalizes whitespace, and caps length in runes.
func SanitizePushField(s string, maxRunes int) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		if r == '\n' || r == '\r' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	cleaned := strings.Join(strings.Fields(b.String()), " ")
	if maxRunes <= 0 {
		return cleaned
	}
	runes := []rune(cleaned)
	if len(runes) > maxRunes {
		return strings.TrimSpace(string(runes[:maxRunes]))
	}
	return cleaned
}

func SanitizePushTitle(s string) string {
	return SanitizePushField(s, MaxPushTitleRunes)
}

func hasControlRune(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return true
		}
	}
	return false
}

// ValidatePushEvent normalizes metadata fields and enforces strict bounds on a PushEvent.
func ValidatePushEvent(ev *PushEvent) error {
	if ev == nil {
		return errors.New("nil push event")
	}
	ev.Kind = strings.TrimSpace(ev.Kind)
	if !ValidPushKind(ev.Kind) {
		return fmt.Errorf("invalid push event kind %q", ev.Kind)
	}
	ev.ThreadID = strings.TrimSpace(ev.ThreadID)
	if ev.ThreadID == "" || len(ev.ThreadID) > 256 || hasControlRune(ev.ThreadID) {
		return errors.New("invalid thread_id")
	}
	ev.EventID = strings.TrimSpace(ev.EventID)
	if len(ev.EventID) > 256 || hasControlRune(ev.EventID) {
		return errors.New("invalid event_id")
	}
	ev.DecisionID = strings.TrimSpace(ev.DecisionID)
	if len(ev.DecisionID) > 256 || hasControlRune(ev.DecisionID) {
		return errors.New("invalid decision_id")
	}
	if (ev.Kind == PushKindDecisionRequired || ev.Kind == PushKindDecisionResolved) && ev.DecisionID == "" {
		return errors.New("decision_id is required for decision events")
	}
	ev.DecisionKind = strings.TrimSpace(ev.DecisionKind)
	if ev.DecisionKind != "" && ev.DecisionKind != PushDecisionApproval && ev.DecisionKind != PushDecisionQuestion {
		return errors.New("invalid decision_kind")
	}
	if ev.Kind == PushKindDecisionRequired && ev.DecisionKind == "" {
		ev.DecisionKind = PushDecisionApproval
	}
	ev.TurnID = strings.TrimSpace(ev.TurnID)
	if len(ev.TurnID) > 256 || hasControlRune(ev.TurnID) {
		return errors.New("invalid turn_id")
	}
	ev.HostName = SanitizePushTitle(ev.HostName)
	ev.Agent = SanitizePushField(strings.ToLower(ev.Agent), 32)
	ev.Title = SanitizePushTitle(ev.Title)
	if ev.TimestampMS <= 0 {
		ev.TimestampMS = time.Now().UnixMilli()
	}
	return nil
}
