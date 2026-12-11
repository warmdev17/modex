// Package claude adapts Claude Code CLI (`claude` stream-json + ~/.claude/projects JSONL)
// to the Modex chat protocol.
package claude

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	prefix                  = "cc:"
	subagentPrefix          = "cc-sub:"
	decisionPrefix          = "cc:decision:"
	maxStateBytes           = 4 << 20
	maxDiffBytes            = 65536
	maxOutputBytes          = 16384
	maxControlLines         = 4 << 20
	maxCommandsPayloadBytes = 110 * 1024
)

// PermissionProfile describes a selectable Modex permission profile mapped to
// Claude Code's native --permission-mode / set_permission_mode values.
type PermissionProfile struct {
	ID          string `json:"id"`
	Description string `json:"description,omitempty"`
	Allowed     bool   `json:"allowed"`
}

func builtinPermissionProfiles() []PermissionProfile {
	return []PermissionProfile{
		{
			ID:          ":default",
			Description: "Ask before file edits and shell commands (Claude default).",
			Allowed:     true,
		},
		{
			ID:          ":read-only",
			Description: "Read and search only; deny edits and commands unless pre-approved (dontAsk).",
			Allowed:     true,
		},
		{
			ID:          ":workspace",
			Description: "Auto-approve workspace file edits; ask before shell commands (acceptEdits).",
			Allowed:     true,
		},
		{
			ID:          ":danger-full-access",
			Description: "Bypass all permission checks without prompting (bypassPermissions).",
			Allowed:     true,
		},
	}
}

func startPermissionModeToProfile(mode string) (string, bool) {
	switch strings.TrimSpace(mode) {
	case "", "host-default":
		return ":default", true
	case "read-only":
		return ":read-only", true
	case "workspace-write":
		return ":workspace", true
	case "full-access":
		return ":danger-full-access", true
	default:
		return "", false
	}
}

func profileToClaudePermissionMode(profile string) (string, bool) {
	switch strings.TrimSpace(profile) {
	case "", ":default":
		return "default", true
	case ":read-only":
		return "dontAsk", true
	case ":workspace":
		return "acceptEdits", true
	case ":danger-full-access":
		return "bypassPermissions", true
	default:
		return "", false
	}
}

func claudePermissionModeToProfileAndMode(native string) (profile string, collabMode string) {
	switch strings.TrimSpace(native) {
	case "plan":
		return ":default", "plan"
	case "dontAsk":
		return ":read-only", "default"
	case "acceptEdits", "auto":
		return ":workspace", "default"
	case "bypassPermissions":
		return ":danger-full-access", "default"
	default:
		return ":default", "default"
	}
}

func profileMetadata(profile string) (sandbox, approvalPolicy, reviewer string) {
	switch profile {
	case ":read-only":
		return "readOnly", "never", "user"
	case ":workspace":
		return "workspaceWrite", "on-request", "user"
	case ":danger-full-access":
		return "dangerFullAccess", "never", "user"
	default:
		return "workspaceWrite", "on-request", "user"
	}
}

// InitModel mirrors each entry of Claude Code's `initialize` control_response.models.
type InitModel struct {
	Value                 string   `json:"value"`
	ResolvedModel         string   `json:"resolvedModel"`
	DisplayName           string   `json:"displayName"`
	Description           string   `json:"description"`
	SupportsEffort        bool     `json:"supportsEffort"`
	SupportedEffortLevels []string `json:"supportedEffortLevels"`
}

// InitCommand mirrors each entry of Claude Code's `initialize` control_response.commands.
type InitCommand struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	ArgumentHint string `json:"argumentHint"`
}

// InitInfo holds the parsed handshake response from `claude` stream-json.
type InitInfo struct {
	Models                []InitModel
	Commands              []InitCommand
	CurrentPermissionMode string
	Version               string
	SessionID             string
}

type authStatusPayload struct {
	LoggedIn          bool   `json:"loggedIn"`
	AuthMethod        string `json:"authMethod"`
	APIProvider       string `json:"apiProvider"`
	ProjectsDirectory string `json:"projectsDirectory"`
	ConfigDirectory   string `json:"configDirectory"`
}

type modelEntry struct {
	ID                        string                 `json:"id"`
	Model                     string                 `json:"model"`
	DisplayName               string                 `json:"displayName"`
	DefaultReasoningEffort    string                 `json:"defaultReasoningEffort,omitempty"`
	SupportedReasoningEfforts []reasoningEffortEntry `json:"supportedReasoningEfforts"`
}

type reasoningEffortEntry struct {
	ReasoningEffort string `json:"reasoningEffort"`
	Description     string `json:"description"`
}

type commandCatalogEntry struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Kind        string `json:"kind,omitempty"`
	Hint        string `json:"hint,omitempty"`
}

type controlRequestEnvelope struct {
	Type      string          `json:"type"`
	RequestID string          `json:"request_id"`
	Request   json.RawMessage `json:"request"`
}

type controlResponseEnvelope struct {
	Type     string `json:"type"`
	Response struct {
		Subtype   string          `json:"subtype"`
		RequestID string          `json:"request_id"`
		Response  json.RawMessage `json:"response,omitempty"`
		Error     string          `json:"error,omitempty"`
	} `json:"response"`
}

// CanUseToolRequest represents an inbound `can_use_tool` control_request from Claude Code.
type CanUseToolRequest struct {
	RequestID             string            `json:"-"`
	Subtype               string            `json:"subtype"`
	ToolName              string            `json:"tool_name"`
	DisplayName           string            `json:"display_name"`
	Description           string            `json:"description"`
	ToolUseID             string            `json:"tool_use_id"`
	Input                 json.RawMessage   `json:"input"`
	PermissionSuggestions []json.RawMessage `json:"permission_suggestions,omitempty"`
}

type askUserQuestionInput struct {
	Questions []askUserQuestionItem `json:"questions"`
}

type askUserQuestionItem struct {
	Question    string                  `json:"question"`
	Header      string                  `json:"header,omitempty"`
	MultiSelect bool                    `json:"multiSelect,omitempty"`
	Options     []askUserQuestionOption `json:"options,omitempty"`
}

type askUserQuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type usageStats struct {
	InputTokens              int64 `json:"input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
}

func (u usageStats) contextTokens() int64 {
	return u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens
}

func (u usageStats) totalTokens() int64 {
	return u.contextTokens() + u.OutputTokens
}

func addUsageStats(a, b usageStats) usageStats {
	return usageStats{
		InputTokens:              a.InputTokens + b.InputTokens,
		CacheCreationInputTokens: a.CacheCreationInputTokens + b.CacheCreationInputTokens,
		CacheReadInputTokens:     a.CacheReadInputTokens + b.CacheReadInputTokens,
		OutputTokens:             a.OutputTokens + b.OutputTokens,
	}
}

func maxUsageStats(a, b usageStats) usageStats {
	if b.totalTokens() > a.totalTokens() {
		return b
	}
	return a
}

type modelUsageDetail struct {
	InputTokens              int64   `json:"inputTokens"`
	OutputTokens             int64   `json:"outputTokens"`
	CacheReadInputTokens     int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens int64   `json:"cacheCreationInputTokens"`
	ContextWindow            int64   `json:"contextWindow"`
	CostUSD                  float64 `json:"costUSD"`
}

type resultEnvelope struct {
	Type              string                      `json:"type"`
	Subtype           string                      `json:"subtype"`
	IsError           bool                        `json:"is_error"`
	Result            string                      `json:"result"`
	DurationMs        int64                       `json:"duration_ms"`
	DurationAPIMs     int64                       `json:"duration_api_ms"`
	NumTurns          int                         `json:"num_turns"`
	StopReason        string                      `json:"stop_reason"`
	Origin            json.RawMessage             `json:"origin"`
	OriginKind        string                      `json:"-"`
	SessionID         string                      `json:"session_id"`
	Usage             usageStats                  `json:"usage"`
	ModelUsage        map[string]modelUsageDetail `json:"modelUsage"`
	Errors            []string                    `json:"errors"`
	PermissionDenials []struct {
		ToolName  string `json:"tool_name"`
		ToolUseID string `json:"tool_use_id"`
	} `json:"permission_denials"`
}

func parseResultOriginKind(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(trimmed, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(trimmed, &obj) == nil {
		return strings.TrimSpace(obj.Kind)
	}
	return ""
}

// parseResultEnvelope decodes a Claude Code `result` frame tolerantly so minor
// upstream schema variations (e.g., fractional duration_ms or non-string error
// entries) can never drop turn completion and wedge the session inProgress.
func parseResultEnvelope(raw []byte) resultEnvelope {
	var res resultEnvelope
	if json.Unmarshal(raw, &res) == nil {
		res.OriginKind = parseResultOriginKind(res.Origin)
		return res
	}
	var flex struct {
		Type          string                      `json:"type"`
		Subtype       string                      `json:"subtype"`
		IsError       bool                        `json:"is_error"`
		Result        json.RawMessage             `json:"result"`
		DurationMs    float64                     `json:"duration_ms"`
		DurationAPIMs float64                     `json:"duration_api_ms"`
		NumTurns      float64                     `json:"num_turns"`
		StopReason    string                      `json:"stop_reason"`
		Origin        json.RawMessage             `json:"origin"`
		SessionID     string                      `json:"session_id"`
		Usage         usageStats                  `json:"usage"`
		ModelUsage    map[string]modelUsageDetail `json:"modelUsage"`
		Errors        []json.RawMessage           `json:"errors"`
	}
	if json.Unmarshal(raw, &flex) != nil {
		return resultEnvelope{
			Type:    "result",
			Subtype: "error",
			IsError: true,
			Result:  "Claude Code returned an unrecognized result frame",
		}
	}
	res = resultEnvelope{
		Type:          flex.Type,
		Subtype:       flex.Subtype,
		IsError:       flex.IsError,
		DurationMs:    int64(flex.DurationMs),
		DurationAPIMs: int64(flex.DurationAPIMs),
		NumTurns:      int(flex.NumTurns),
		StopReason:    flex.StopReason,
		Origin:        flex.Origin,
		OriginKind:    parseResultOriginKind(flex.Origin),
		SessionID:     flex.SessionID,
		Usage:         flex.Usage,
		ModelUsage:    flex.ModelUsage,
	}
	if len(flex.Result) > 0 {
		var s string
		if json.Unmarshal(flex.Result, &s) == nil {
			res.Result = s
		} else {
			res.Result = cleanText(string(flex.Result), 400)
		}
	}
	for _, e := range flex.Errors {
		var s string
		if json.Unmarshal(e, &s) == nil && strings.TrimSpace(s) != "" {
			res.Errors = append(res.Errors, s)
		} else if trimmed := strings.TrimSpace(string(e)); trimmed != "" && trimmed != "null" {
			res.Errors = append(res.Errors, cleanText(trimmed, 200))
		}
	}
	return res
}

type tokenUsageBreakdown struct {
	TotalTokens           int64 `json:"totalTokens"`
	InputTokens           int64 `json:"inputTokens,omitempty"`
	CachedInputTokens     int64 `json:"cachedInputTokens,omitempty"`
	CacheWriteInputTokens int64 `json:"cacheWriteInputTokens,omitempty"`
	OutputTokens          int64 `json:"outputTokens,omitempty"`
}

func (b tokenUsageBreakdown) hasBreakdown() bool {
	return b.InputTokens > 0 || b.CachedInputTokens > 0 || b.CacheWriteInputTokens > 0 || b.OutputTokens > 0
}

func (b tokenUsageBreakdown) toUsageStats() usageStats {
	return usageStats{
		InputTokens:              b.InputTokens,
		CacheCreationInputTokens: b.CacheWriteInputTokens,
		CacheReadInputTokens:     b.CachedInputTokens,
		OutputTokens:             b.OutputTokens,
	}
}

func breakdownLastFromUsageStats(u usageStats) tokenUsageBreakdown {
	return tokenUsageBreakdown{
		TotalTokens:           u.contextTokens(),
		InputTokens:           u.InputTokens,
		CachedInputTokens:     u.CacheReadInputTokens,
		CacheWriteInputTokens: u.CacheCreationInputTokens,
		OutputTokens:          u.OutputTokens,
	}
}

func breakdownTotalFromUsageStats(u usageStats) tokenUsageBreakdown {
	return tokenUsageBreakdown{
		TotalTokens:           u.totalTokens(),
		InputTokens:           u.InputTokens,
		CachedInputTokens:     u.CacheReadInputTokens,
		CacheWriteInputTokens: u.CacheCreationInputTokens,
		OutputTokens:          u.OutputTokens,
	}
}

type tokenUsagePayload struct {
	Last               tokenUsageBreakdown `json:"last"`
	Total              tokenUsageBreakdown `json:"total"`
	ModelContextWindow int64               `json:"modelContextWindow,omitempty"`
}

type rateWindowPayload struct {
	UsedPercent        int64  `json:"usedPercent"`
	WindowDurationMins int64  `json:"windowDurationMins"`
	ResetsAt           *int64 `json:"resetsAt,omitempty"`
}

type rateLimitsPayload struct {
	LimitID   string             `json:"limitId"`
	LimitName string             `json:"limitName,omitempty"`
	PlanType  string             `json:"planType,omitempty"`
	Primary   *rateWindowPayload `json:"primary,omitempty"`
	Secondary *rateWindowPayload `json:"secondary,omitempty"`
}

func cloneTokenUsage(u *tokenUsagePayload) *tokenUsagePayload {
	if u == nil {
		return nil
	}
	cp := *u
	return &cp
}

func cloneRateWindow(w *rateWindowPayload) *rateWindowPayload {
	if w == nil {
		return nil
	}
	cp := *w
	if w.ResetsAt != nil {
		v := *w.ResetsAt
		cp.ResetsAt = &v
	}
	return &cp
}

func cloneRateLimits(rl *rateLimitsPayload) *rateLimitsPayload {
	if rl == nil {
		return nil
	}
	cp := *rl
	cp.Primary = cloneRateWindow(rl.Primary)
	cp.Secondary = cloneRateWindow(rl.Secondary)
	return &cp
}

func parseFlexibleTimestampUnix(raw json.RawMessage) *int64 {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil && num > 0 {
		v := int64(num)
		if v > 1_000_000_000_000 {
			v /= 1000
		}
		return &v
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		if sec, _ := parseRFC3339Unix(s); sec > 0 {
			return &sec
		}
	}
	return nil
}

func parseRateWindow(raw json.RawMessage, defaultMins int64) *rateWindowPayload {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(raw, &m) != nil || len(m) == 0 {
		return nil
	}
	var pct float64
	hasPct := false
	for _, k := range []string{"usedPercent", "used_percent", "utilization", "percent"} {
		if vRaw, ok := m[k]; ok {
			var f float64
			if json.Unmarshal(vRaw, &f) == nil {
				if k == "utilization" && f > 0 && f <= 1.0 {
					f *= 100.0
				}
				pct = f
				hasPct = true
				break
			}
		}
	}
	if !hasPct {
		return nil
	}
	used := int64(math.Round(pct))
	if used < 0 {
		used = 0
	}
	if used > 100 {
		used = 100
	}
	dur := defaultMins
	for _, k := range []string{"windowDurationMins", "window_duration_mins", "duration_mins"} {
		if vRaw, ok := m[k]; ok {
			var d int64
			if json.Unmarshal(vRaw, &d) == nil && d > 0 {
				dur = d
				break
			}
		}
	}
	var resets *int64
	for _, k := range []string{"resetsAt", "resets_at", "resetAt", "reset_at"} {
		if vRaw, ok := m[k]; ok {
			if ts := parseFlexibleTimestampUnix(vRaw); ts != nil {
				resets = ts
				break
			}
		}
	}
	return &rateWindowPayload{
		UsedPercent:        used,
		WindowDurationMins: dur,
		ResetsAt:           resets,
	}
}

// parseUsageControlResponse parses Claude Code's `get_usage` control_response into
// Modex's rate_limits and optional cumulative token usage payloads.
// On API-key hosts where `rate_limits_available` is false, rateLimits is nil.
func parseUsageControlResponse(raw json.RawMessage, fallbackModel string) (*rateLimitsPayload, *tokenUsagePayload) {
	if len(raw) == 0 {
		return nil, nil
	}
	var resp struct {
		SubscriptionType    string                      `json:"subscription_type"`
		RateLimitsAvailable bool                        `json:"rate_limits_available"`
		RateLimits          map[string]json.RawMessage  `json:"rate_limits"`
		Session             struct {
			ModelUsage map[string]modelUsageDetail `json:"model_usage"`
		} `json:"session"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil, nil
	}

	var rl *rateLimitsPayload
	if resp.RateLimitsAvailable && len(resp.RateLimits) > 0 {
		primary := parseRateWindow(resp.RateLimits["primary"], 300)
		if primary == nil {
			primary = parseRateWindow(resp.RateLimits["five_hour"], 300)
		}
		if primary == nil {
			primary = parseRateWindow(resp.RateLimits["5h"], 300)
		}
		secondary := parseRateWindow(resp.RateLimits["secondary"], 10080)
		if secondary == nil {
			secondary = parseRateWindow(resp.RateLimits["seven_day"], 10080)
		}
		if secondary == nil {
			secondary = parseRateWindow(resp.RateLimits["7d"], 10080)
		}
		if primary != nil || secondary != nil || strings.TrimSpace(resp.SubscriptionType) != "" {
			rl = &rateLimitsPayload{
				LimitID:   "claude",
				LimitName: "Claude Code",
				PlanType:  cleanText(strings.TrimSpace(resp.SubscriptionType), 64),
				Primary:   primary,
				Secondary: secondary,
			}
		}
	} else if strings.TrimSpace(resp.SubscriptionType) != "" {
		rl = &rateLimitsPayload{
			LimitID:   "claude",
			LimitName: "Claude Code",
			PlanType:  cleanText(strings.TrimSpace(resp.SubscriptionType), 64),
		}
	}

	var tu *tokenUsagePayload
	var totalStats usageStats
	var ctxWin int64
	for _, mu := range resp.Session.ModelUsage {
		totalStats.InputTokens += mu.InputTokens
		totalStats.CacheReadInputTokens += mu.CacheReadInputTokens
		totalStats.CacheCreationInputTokens += mu.CacheCreationInputTokens
		totalStats.OutputTokens += mu.OutputTokens
		if mu.ContextWindow > ctxWin {
			ctxWin = mu.ContextWindow
		}
	}
	if totalStats.totalTokens() > 0 || ctxWin > 0 {
		tu = &tokenUsagePayload{
			Total: breakdownTotalFromUsageStats(totalStats),
		}
		if ctxWin == 0 && fallbackModel != "" {
			ctxWin = defaultContextWindow(fallbackModel)
		}
		tu.ModelContextWindow = ctxWin
	}
	return rl, tu
}

// parseContextUsageControlResponse parses Claude Code's `get_context_usage` control_response
// to supply live context window utilization even on idle/freshly-opened sessions.
func parseContextUsageControlResponse(raw json.RawMessage, fallbackModel string) *tokenUsagePayload {
	if len(raw) == 0 {
		return nil
	}
	var resp struct {
		TotalTokens   int64 `json:"totalTokens"`
		MaxTokens     int64 `json:"maxTokens"`
		ContextWindow int64 `json:"contextWindow"`
		Categories    []struct {
			Tokens     int64  `json:"tokens"`
			Kind       string `json:"kind"`
			IsDeferred bool   `json:"isDeferred"`
		} `json:"categories"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return nil
	}
	used := resp.TotalTokens
	if used <= 0 {
		for _, cat := range resp.Categories {
			if cat.IsDeferred || cat.Tokens <= 0 {
				continue
			}
			if cat.Kind == "" || cat.Kind == "used" {
				used += cat.Tokens
			}
		}
	}
	ctxWin := resp.ContextWindow
	if ctxWin <= 0 {
		ctxWin = resp.MaxTokens
	}
	if ctxWin <= 0 && fallbackModel != "" {
		ctxWin = defaultContextWindow(fallbackModel)
	}
	if used <= 0 && ctxWin <= 0 {
		return nil
	}
	tu := &tokenUsagePayload{ModelContextWindow: ctxWin}
	tu.Last.TotalTokens = used
	tu.Total.TotalTokens = used
	return tu
}

func defaultContextWindow(model string) int64 {
	lower := strings.ToLower(strings.TrimSpace(model))
	if strings.Contains(lower, "1m") || strings.Contains(lower, "opus-5") || strings.Contains(lower, "sonnet-5") || strings.Contains(lower, "haiku-5") || strings.Contains(lower, "fable") {
		return 1_000_000
	}
	if lower != "" {
		return 200_000
	}
	return 0
}

func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

func newToken() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func validUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

func validModelID(s string) bool {
	if s == "" {
		return true
	}
	if strings.TrimSpace(s) != s || strings.HasPrefix(s, "-") || len(s) > 256 || !utf8.ValidString(s) {
		return false
	}
	return !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func validEffort(s string) bool {
	switch strings.TrimSpace(s) {
	case "", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func validCommandName(name string) bool {
	return name != "" && len(name) <= 128 && !strings.HasPrefix(name, "/") && utf8.ValidString(name) &&
		!strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
}

func cleanText(s string, maxBytes int) string {
	s = strings.ReplaceAll(s, "\x00", "")
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if maxBytes > 0 && len(s) > maxBytes {
		n := maxBytes
		if n > 3 {
			n -= 3
		}
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		return s[:n] + "..."
	}
	return s
}

func truncateUTF8(s string, maxBytes int, suffix string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "")
	}
	if len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + suffix
}

func effortDescription(level string) string {
	switch level {
	case "low":
		return "Fast"
	case "medium":
		return "Balanced"
	case "high":
		return "Deep"
	case "xhigh":
		return "Extra deep"
	case "max":
		return "Maximum"
	default:
		return level
	}
}

func cleanModelDisplayName(name string) string {
	s := strings.TrimSpace(name)
	for _, suffix := range []string{" (recommended)", " (Recommended)", "(recommended)", "(Recommended)"} {
		s = strings.ReplaceAll(s, suffix, "")
	}
	return strings.TrimSpace(s)
}

func projectInitModels(models []InitModel) map[string]any {
	out := make([]modelEntry, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.Value)
		if id == "" {
			id = strings.TrimSpace(m.ResolvedModel)
		}
		if id == "" || !validModelID(id) || seen[id] {
			continue
		}
		seen[id] = true
		label := cleanModelDisplayName(m.DisplayName)
		if label == "" {
			label = id
		}
		if m.ResolvedModel != "" && !strings.Contains(strings.ToLower(label), strings.ToLower(m.ResolvedModel)) && id != m.ResolvedModel {
			label = label + " · " + m.ResolvedModel
		}
		efforts := make([]reasoningEffortEntry, 0, len(m.SupportedEffortLevels))
		for _, e := range m.SupportedEffortLevels {
			e = strings.TrimSpace(e)
			if e == "" || !validEffort(e) {
				continue
			}
			efforts = append(efforts, reasoningEffortEntry{
				ReasoningEffort: e,
				Description:     effortDescription(e),
			})
		}
		defaultEff := ""
		if len(efforts) > 0 {
			defaultEff = "high"
			found := false
			for _, e := range efforts {
				if e.ReasoningEffort == defaultEff {
					found = true
					break
				}
			}
			if !found {
				defaultEff = efforts[0].ReasoningEffort
			}
		}
		out = append(out, modelEntry{
			ID:                        id,
			Model:                     id,
			DisplayName:               cleanText(label, 160),
			DefaultReasoningEffort:    defaultEff,
			SupportedReasoningEfforts: efforts,
		})
	}
	if len(out) == 0 {
		out = fallbackModels()
	}
	return map[string]any{"data": out}
}

func fallbackModels() []modelEntry {
	efforts := []reasoningEffortEntry{
		{ReasoningEffort: "low", Description: "Fast"},
		{ReasoningEffort: "medium", Description: "Balanced"},
		{ReasoningEffort: "high", Description: "Deep"},
		{ReasoningEffort: "max", Description: "Maximum"},
	}
	return []modelEntry{
		{ID: "default", Model: "default", DisplayName: "Default", DefaultReasoningEffort: "high", SupportedReasoningEfforts: efforts},
		{ID: "opus", Model: "opus", DisplayName: "Opus", DefaultReasoningEffort: "high", SupportedReasoningEfforts: efforts},
		{ID: "sonnet", Model: "sonnet", DisplayName: "Sonnet", DefaultReasoningEffort: "high", SupportedReasoningEfforts: efforts},
		{ID: "haiku", Model: "haiku", DisplayName: "Haiku", DefaultReasoningEffort: "medium", SupportedReasoningEfforts: efforts},
	}
}

func projectInitCommands(commands []InitCommand) []commandCatalogEntry {
	out := make([]commandCatalogEntry, 0, len(commands))
	seen := make(map[string]bool, len(commands))
	budget := maxCommandsPayloadBytes
	for _, c := range commands {
		name := strings.TrimPrefix(strings.TrimSpace(c.Name), "/")
		if !validCommandName(name) || seen[name] {
			continue
		}
		seen[name] = true
		kind := "command"
		if strings.Contains(c.Description, "(user)") || strings.Contains(c.Description, "(project)") {
			kind = "skill"
		}
		entry := commandCatalogEntry{
			Name:        name,
			Description: cleanText(strings.TrimSpace(c.Description), 512),
			Kind:        kind,
			Hint:        cleanText(strings.TrimSpace(c.ArgumentHint), 128),
		}
		encoded, err := json.Marshal(entry)
		if err != nil {
			continue
		}
		cost := len(encoded) + 1
		if cost > budget {
			break
		}
		budget -= cost
		out = append(out, entry)
		if len(out) >= 512 {
			break
		}
	}
	return out
}

// fileChange represents a single file diff projected for Modex diff cards.
type fileChange struct {
	Path string `json:"path"`
	Diff string `json:"diff"`
}

func relOrBasePath(workspace, target string) string {
	target = strings.TrimSpace(target)
	if target == "" {
		return ""
	}
	if workspace != "" {
		if rel, err := filepath.Rel(workspace, target); err == nil && rel != "" && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return filepath.ToSlash(rel)
		}
	}
	return filepath.ToSlash(target)
}

func buildUnifiedDiff(path, oldText, newText string) string {
	var b strings.Builder
	b.WriteString("--- a/")
	b.WriteString(path)
	b.WriteString("\n+++ b/")
	b.WriteString(path)
	b.WriteString("\n@@\n")
	if oldText != "" {
		for _, line := range strings.Split(strings.TrimSuffix(oldText, "\n"), "\n") {
			b.WriteByte('-')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	if newText != "" {
		for _, line := range strings.Split(strings.TrimSuffix(newText, "\n"), "\n") {
			b.WriteByte('+')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return truncateUTF8(b.String(), maxDiffBytes, "\n[Diff truncated; view full diff on host]")
}

func projectToolFileChanges(toolName, workspace string, rawInput json.RawMessage) []fileChange {
	var m map[string]any
	if json.Unmarshal(rawInput, &m) != nil {
		return nil
	}
	str := func(k string) string {
		if v, ok := m[k].(string); ok {
			return v
		}
		return ""
	}
	switch toolName {
	case "Edit":
		p := relOrBasePath(workspace, str("file_path"))
		if p == "" {
			return nil
		}
		return []fileChange{{Path: p, Diff: buildUnifiedDiff(p, str("old_string"), str("new_string"))}}
	case "Write":
		p := relOrBasePath(workspace, str("file_path"))
		if p == "" {
			return nil
		}
		return []fileChange{{Path: p, Diff: buildUnifiedDiff(p, "", str("content"))}}
	case "NotebookEdit":
		p := relOrBasePath(workspace, str("notebook_path"))
		if p == "" {
			return nil
		}
		return []fileChange{{Path: p, Diff: buildUnifiedDiff(p, "", str("new_source"))}}
	case "MultiEdit":
		p := relOrBasePath(workspace, str("file_path"))
		edits, _ := m["edits"].([]any)
		if p == "" || len(edits) == 0 {
			return nil
		}
		var b strings.Builder
		b.WriteString("--- a/" + p + "\n+++ b/" + p + "\n")
		for _, item := range edits {
			em, ok := item.(map[string]any)
			if !ok {
				continue
			}
			oldS, _ := em["old_string"].(string)
			newS, _ := em["new_string"].(string)
			b.WriteString("@@\n")
			if oldS != "" {
				for _, l := range strings.Split(strings.TrimSuffix(oldS, "\n"), "\n") {
					b.WriteString("-" + l + "\n")
				}
			}
			if newS != "" {
				for _, l := range strings.Split(strings.TrimSuffix(newS, "\n"), "\n") {
					b.WriteString("+" + l + "\n")
				}
			}
		}
		return []fileChange{{Path: p, Diff: truncateUTF8(b.String(), maxDiffBytes, "\n[Diff truncated; view full diff on host]")}}
	default:
		return nil
	}
}

func isFileChangeTool(name string) bool {
	switch name {
	case "Edit", "Write", "NotebookEdit", "MultiEdit":
		return true
	default:
		return false
	}
}

func isWebSearchTool(name string) bool {
	return name == "WebSearch" || name == "WebFetch"
}

func summarizeToolInvocation(toolName, workspace string, rawInput json.RawMessage) (command string, query string) {
	var m map[string]any
	_ = json.Unmarshal(rawInput, &m)
	str := func(k string) string {
		if v, ok := m[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	switch toolName {
	case "Bash":
		if cmd := str("command"); cmd != "" {
			return cleanText(cmd, 1024), ""
		}
		return "Bash", ""
	case "Read":
		if p := relOrBasePath(workspace, str("file_path")); p != "" {
			return "Read " + p, ""
		}
		return "Read", ""
	case "Glob":
		pat := str("pattern")
		if pat != "" {
			return "Glob " + pat, ""
		}
		return "Glob", ""
	case "Grep":
		pat := str("pattern")
		if pat != "" {
			return "Grep " + pat, ""
		}
		return "Grep", ""
	case "WebSearch":
		q := str("query")
		return "WebSearch " + q, cleanText(q, 512)
	case "WebFetch":
		u := str("url")
		return "WebFetch " + u, cleanText(u, 512)
	case "Agent", "Task":
		desc := str("description")
		sub := str("subagent_type")
		if sub != "" && desc != "" {
			return fmt.Sprintf("Agent (%s): %s", sub, cleanText(desc, 200)), ""
		}
		if desc != "" {
			return "Agent: " + cleanText(desc, 200), ""
		}
		return "Agent", ""
	default:
		if p := relOrBasePath(workspace, str("file_path")); p != "" {
			return toolName + " " + p, ""
		}
		if cmd := str("command"); cmd != "" {
			return toolName + ": " + cleanText(cmd, 512), ""
		}
		return toolName, ""
	}
}

func extractToolResultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return truncateUTF8(strings.ReplaceAll(s, "\x00", ""), maxOutputBytes, "\n[Output truncated]")
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if b.Type == "text" && b.Text != "" {
				parts = append(parts, b.Text)
			}
		}
		if len(parts) > 0 {
			return truncateUTF8(strings.ReplaceAll(strings.Join(parts, "\n"), "\x00", ""), maxOutputBytes, "\n[Output truncated]")
		}
	}
	return ""
}
