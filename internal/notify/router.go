package notify

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/warmdev/modex/internal/clientconfig"
)

// PendingPlanMeta describes a pending plan inside turn/completed notification_context.
type PendingPlanMeta struct {
	TurnID string `json:"turn_id"`
	ItemID string `json:"item_id"`
}

// QueuedQuestionMeta describes one queued clarification prompt in notification_context.
type QueuedQuestionMeta struct {
	ID      string   `json:"id"`
	Title   string   `json:"question"`
	Options []string `json:"-"`
}

// NotificationContextMeta captures optional host enrichment from notification_context.
type NotificationContextMeta struct {
	Workspace       string
	ReplySupported  bool
	Preview         string
	PendingPlan     *PendingPlanMeta
	QueuedItemID    string
	QueuedQuestions []QueuedQuestionMeta
}

// LookupContext provides host/session state required by EvaluateEvent.
type LookupContext struct {
	HostKey         string
	HostName        string
	ActiveThreadID  string
	ActiveOrchRunID string
	Focused         bool
	Lang            string
	ThreadTitle     func(tid string) string
	ThreadAgent     func(tid string) string
	OrchRunForStep  func(tid string) (runID, runTitle, agent string, ok bool)
	IsOrchStep      func(tid string) bool
}

// Decision contains the evaluated alert decision and display payload.
type Decision struct {
	Kind           string
	ActionRequired bool
	DecisionKind   string
	DecisionID     string
	ThreadID       string
	TurnID         string
	NavThreadID    string
	NavOrchRunID   string
	Agent          string
	Heading        string
	Body           string
	ToastLine      string
	Tag            string
	Urgency        string
	DedupKey       string
	ShowInApp      bool
	SendOS         bool
	ViewingTarget  bool
}

// Deduplicator bounds recently emitted alert keys and resolved tombstones.
type Deduplicator struct {
	mu                 sync.Mutex
	maxEntries         int
	seen               map[string]struct{}
	seenOrder          []string
	resolvedTombstones map[string]struct{}
	tombstoneOrder     []string
}

// NewDeduplicator creates a bounded deduplicator (default 256 entries, matching Android).
func NewDeduplicator(maxEntries int) *Deduplicator {
	if maxEntries <= 0 {
		maxEntries = 256
	}
	return &Deduplicator{
		maxEntries:         maxEntries,
		seen:               make(map[string]struct{}, maxEntries),
		seenOrder:          make([]string, 0, maxEntries),
		resolvedTombstones: make(map[string]struct{}, maxEntries),
		tombstoneOrder:     make([]string, 0, maxEntries),
	}
}

// ShouldAlert returns true only the first time a non-empty key is seen unless resolved.
func (d *Deduplicator) ShouldAlert(key string) bool {
	if d == nil {
		return true
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, dead := d.resolvedTombstones[key]; dead {
		return false
	}
	if _, dup := d.seen[key]; dup {
		return false
	}
	d.addBounded(&d.seen, &d.seenOrder, key)
	return true
}

// MarkResolved suppresses future alerts for a decision or turn key.
func (d *Deduplicator) MarkResolved(key string) {
	if d == nil {
		return
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.addBounded(&d.seen, &d.seenOrder, key)
	d.addBounded(&d.resolvedTombstones, &d.tombstoneOrder, key)
}

func (d *Deduplicator) addBounded(set *map[string]struct{}, order *[]string, key string) {
	if _, exists := (*set)[key]; !exists {
		*order = append(*order, key)
		(*set)[key] = struct{}{}
	}
	for len(*order) > d.maxEntries {
		evict := (*order)[0]
		*order = (*order)[1:]
		delete(*set, evict)
	}
}

// CanonicalDedupKey computes the canonical dedup key matching Android ModexNotifier.
func CanonicalDedupKey(hostKey, kind, threadID, decisionID, turnID string, nowMs int64) string {
	hk := strings.TrimSpace(hostKey)
	if hk == "" {
		hk = "local"
	}
	if kind == KindDecisionRequired {
		return "dec:" + hk + ":" + threadID + ":" + decisionID
	}
	suffix := strings.TrimSpace(turnID)
	if suffix == "" {
		suffix = strconv.FormatInt(nowMs/5000, 10)
	}
	return "turn:" + hk + ":" + threadID + ":" + suffix
}

// InferAgentFromThreadID mirrors Android legacyInferAgentFromThreadId.
func InferAgentFromThreadID(tid, fallback string) string {
	switch {
	case strings.HasPrefix(tid, "cc:") || strings.HasPrefix(tid, "cc-sub:"):
		return "claude"
	case strings.HasPrefix(tid, "oc:") || strings.HasPrefix(tid, "oc-sub:"):
		return "opencode"
	case strings.HasPrefix(tid, "agy:") || strings.HasPrefix(tid, "agy-sub:"):
		return "antigravity"
	case strings.TrimSpace(fallback) != "":
		return strings.ToLower(strings.TrimSpace(fallback))
	default:
		return "codex"
	}
}

// FormatAgentLabel maps runtime IDs to human-readable labels matching Android formatRuntimeLabel.
func FormatAgentLabel(agentID string) string {
	switch strings.ToLower(strings.TrimSpace(agentID)) {
	case "codex":
		return "Codex"
	case "claude", "claude-code", "claude_code":
		return "Claude Code"
	case "opencode":
		return "OpenCode"
	case "antigravity":
		return "Antigravity"
	case "":
		return "Modex"
	default:
		clean := SanitizeText(agentID, 24, false)
		if clean == "" {
			return "Modex"
		}
		return strings.ToUpper(clean[:1]) + clean[1:]
	}
}

// IsSubagentOrInternalEvent returns true for subagent or internal threads that must stay quiet.
func IsSubagentOrInternalEvent(tid string, params json.RawMessage) bool {
	for _, prefix := range []string{"cc-sub:", "oc-sub:", "agy-sub:"} {
		if strings.HasPrefix(tid, prefix) {
			return true
		}
	}
	if len(params) == 0 {
		return false
	}
	var p struct {
		IsSubagent     bool   `json:"is_subagent"`
		Subagent       bool   `json:"subagent"`
		ThreadSource   string `json:"thread_source"`
		ParentThreadID string `json:"parent_thread_id"`
		ParentThread   string `json:"parentThreadId"`
		Thread         struct {
			ThreadSource   string `json:"thread_source"`
			ParentThreadID string `json:"parent_thread_id"`
			ParentThread   string `json:"parentThreadId"`
		} `json:"thread"`
	}
	if json.Unmarshal(params, &p) != nil {
		return false
	}
	if p.IsSubagent || p.Subagent {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(p.ThreadSource), "subagent") ||
		strings.EqualFold(strings.TrimSpace(p.Thread.ThreadSource), "subagent") {
		return true
	}
	return strings.TrimSpace(p.ParentThreadID) != "" ||
		strings.TrimSpace(p.ParentThread) != "" ||
		strings.TrimSpace(p.Thread.ParentThreadID) != "" ||
		strings.TrimSpace(p.Thread.ParentThread) != ""
}

// ParseNotificationContext decodes additive host metadata from notification_context.
func ParseNotificationContext(raw json.RawMessage) NotificationContextMeta {
	if len(raw) == 0 {
		return NotificationContextMeta{}
	}
	var outer struct {
		NotificationContext *struct {
			Workspace       string           `json:"workspace"`
			ReplySupported  bool             `json:"reply_supported"`
			Preview         string           `json:"preview"`
			PendingPlan     *PendingPlanMeta `json:"pending_plan"`
			QueuedQuestions *struct {
				ItemID    string `json:"item_id"`
				Questions []struct {
					ID       string `json:"id"`
					Question string `json:"question"`
				} `json:"questions"`
			} `json:"queued_questions"`
		} `json:"notification_context"`
	}
	if json.Unmarshal(raw, &outer) != nil || outer.NotificationContext == nil {
		return NotificationContextMeta{}
	}
	nc := outer.NotificationContext
	out := NotificationContextMeta{
		Workspace:      SanitizeText(nc.Workspace, 260, false),
		ReplySupported: nc.ReplySupported,
		Preview:        SanitizeText(nc.Preview, 140, false),
	}
	if nc.PendingPlan != nil && strings.TrimSpace(nc.PendingPlan.ItemID) != "" {
		out.PendingPlan = &PendingPlanMeta{
			TurnID: strings.TrimSpace(nc.PendingPlan.TurnID),
			ItemID: strings.TrimSpace(nc.PendingPlan.ItemID),
		}
	}
	if nc.QueuedQuestions != nil && strings.TrimSpace(nc.QueuedQuestions.ItemID) != "" {
		qs := make([]QueuedQuestionMeta, 0, len(nc.QueuedQuestions.Questions))
		for _, q := range nc.QueuedQuestions.Questions {
			prompt := SanitizeText(q.Question, 140, false)
			if strings.TrimSpace(q.ID) != "" || prompt != "" {
				qs = append(qs, QueuedQuestionMeta{
					ID:    strings.TrimSpace(q.ID),
					Title: prompt,
				})
			}
		}
		if len(qs) > 0 {
			out.QueuedItemID = strings.TrimSpace(nc.QueuedQuestions.ItemID)
			out.QueuedQuestions = qs
		}
	}
	return out
}

// EvaluateEvent applies Modex's Android notification routing, suppression, dedup,
// and localization rules to a Hub event.
func EvaluateEvent(
	eventName string,
	params json.RawMessage,
	l LookupContext,
	cfg clientconfig.NotificationConfig,
	dedup *Deduplicator,
	nowMs int64,
) (*Decision, bool) {
	if eventName != "decision/required" && eventName != "turn/completed" && eventName != "error" {
		return nil, false
	}

	var p struct {
		ThreadID   string `json:"thread_id"`
		Thread     string `json:"threadId"`
		TurnID     string `json:"turn_id"`
		TurnCamel  string `json:"turnId"`
		DecisionID string `json:"decision_id"`
		Method     string `json:"method"`
		Agent      string `json:"agent"`
		Message    string `json:"message"`
		WillRetry  bool   `json:"willRetry"`
		IsOrchStep bool   `json:"is_orch_step"`
		Turn       struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"turn"`
		Context json.RawMessage `json:"context"`
	}
	if len(params) > 0 && json.Unmarshal(params, &p) != nil {
		return nil, false
	}

	tid := firstNonEmptyStr(p.ThreadID, p.Thread)
	if tid == "" || IsSubagentOrInternalEvent(tid, params) {
		return nil, false
	}

	isStep := p.IsOrchStep || (l.IsOrchStep != nil && l.IsOrchStep(tid))
	var (
		navThreadID   = tid
		navOrchRunID  = ""
		overrideTitle = ""
		stepAgent     = ""
		viewingTarget bool
	)

	if eventName == "turn/completed" || eventName == "error" {
		if isStep {
			return nil, false
		}
		if l.OrchRunForStep != nil {
			if _, _, _, ok := l.OrchRunForStep(tid); ok {
				return nil, false
			}
		}
	}

	notifCtx := ParseNotificationContext(params)
	var (
		kind, decKind, decID, turnID string
		isActionTurn                 bool
	)
	switch eventName {
	case "decision/required":
		decID = strings.TrimSpace(p.DecisionID)
		if decID == "" || !cfg.OnDecisionRequired {
			return nil, false
		}
		kind = KindDecisionRequired
		turnID = firstNonEmptyStr(p.TurnID, p.TurnCamel)
		if p.Method == "item/tool/requestUserInput" || p.Method == "elicitation/create" {
			decKind = "question"
		} else {
			decKind = "approval"
		}
		if l.OrchRunForStep != nil {
			if runID, runTitle, rAgent, ok := l.OrchRunForStep(tid); ok {
				navOrchRunID = runID
				navThreadID = ""
				overrideTitle = runTitle
				stepAgent = rAgent
				viewingTarget = l.ActiveOrchRunID != "" && l.ActiveOrchRunID == runID
			}
		}
		if navOrchRunID == "" && isStep {
			return nil, false
		}
		if navOrchRunID == "" {
			viewingTarget = l.ActiveThreadID != "" && l.ActiveThreadID == tid && l.ActiveOrchRunID == ""
		}

	case "turn/completed":
		status := strings.ToLower(strings.TrimSpace(p.Turn.Status))
		if status == "interrupted" {
			return nil, false
		}
		turnID = firstNonEmptyStr(p.Turn.ID, p.TurnID, p.TurnCamel)
		if status == "failed" {
			if !cfg.OnTurnFailed {
				return nil, false
			}
			kind = KindTurnFailed
		} else {
			isActionTurn = notifCtx.PendingPlan != nil || len(notifCtx.QueuedQuestions) > 0
			if !cfg.OnTurnCompleted && !(isActionTurn && cfg.OnDecisionRequired) {
				return nil, false
			}
			kind = KindTurnCompleted
		}
		viewingTarget = l.ActiveThreadID != "" && l.ActiveThreadID == tid && l.ActiveOrchRunID == ""

	case "error":
		if p.WillRetry || !cfg.OnTurnFailed {
			return nil, false
		}
		kind = KindTurnFailed
		turnID = firstNonEmptyStr(p.TurnID, p.TurnCamel)
		viewingTarget = l.ActiveThreadID != "" && l.ActiveThreadID == tid && l.ActiveOrchRunID == ""
	}

	showInApp := cfg.InApp && !(viewingTarget && l.Focused)
	sendOS := cfg.OS && !(viewingTarget && l.Focused) && (!cfg.WhenUnfocusedOnly || !l.Focused)
	if !showInApp && !sendOS {
		return nil, false
	}

	hostKey := strings.TrimSpace(l.HostKey)
	if hostKey == "" {
		hostKey = "local"
	}
	dedupKey := CanonicalDedupKey(hostKey, kind, tid, decID, turnID, nowMs)
	if dedup != nil && !dedup.ShouldAlert(dedupKey) {
		return nil, false
	}

	agent := strings.ToLower(strings.TrimSpace(p.Agent))
	if agent == "" && stepAgent != "" {
		agent = strings.ToLower(strings.TrimSpace(stepAgent))
	}
	if agent == "" && l.ThreadAgent != nil {
		agent = strings.ToLower(strings.TrimSpace(l.ThreadAgent(tid)))
	}
	agent = InferAgentFromThreadID(tid, agent)

	title := strings.TrimSpace(overrideTitle)
	if title == "" && l.ThreadTitle != nil {
		title = strings.TrimSpace(l.ThreadTitle(tid))
	}

	vi := strings.EqualFold(strings.TrimSpace(l.Lang), "vi")
	agentLabel := FormatAgentLabel(agent)

	var heading string
	switch kind {
	case KindDecisionRequired:
		if decKind == "question" {
			heading = chooseLang(vi, agentLabel+" needs an answer", agentLabel+" cần câu trả lời")
		} else {
			heading = chooseLang(vi, agentLabel+" needs approval", agentLabel+" cần duyệt")
		}
	case KindTurnFailed:
		heading = chooseLang(vi, agentLabel+" turn failed", agentLabel+" gặp lỗi")
	default:
		switch {
		case notifCtx.PendingPlan != nil:
			heading = chooseLang(vi, agentLabel+" proposed a plan", agentLabel+" đề xuất kế hoạch")
		case len(notifCtx.QueuedQuestions) > 0:
			heading = chooseLang(vi, agentLabel+" has a question", agentLabel+" có câu hỏi")
		default:
			heading = chooseLang(vi, agentLabel+" finished", agentLabel+" đã chạy xong")
		}
	}

	cleanHost := SanitizeText(l.HostName, 40, false)
	cleanTitle := SanitizeText(title, 80, false)
	metaParts := make([]string, 0, 2)
	if cleanHost != "" {
		metaParts = append(metaParts, cleanHost)
	}
	if cleanTitle != "" {
		metaParts = append(metaParts, cleanTitle)
	}
	metaLine := strings.Join(metaParts, " · ")

	var detail string
	if kind == KindDecisionRequired {
		detail = formatDecisionDetail(p.Method, decKind, p.Context, vi)
	} else {
		detail = notifCtx.Preview
		if detail == "" && kind == KindTurnFailed {
			detail = SanitizeText(p.Message, 140, false)
		}
	}

	body := metaLine
	switch {
	case detail != "" && metaLine != "" && detail != cleanTitle:
		body = metaLine + "\n" + detail
	case detail != "":
		body = detail
	case metaLine == "":
		body = chooseLang(vi, "Open in Modex", "Mở trong Modex")
	}

	toastSummary := cleanTitle
	if toastSummary == "" {
		toastSummary = SanitizeText(detail, 70, false)
	} else if detail != "" && detail != cleanTitle {
		toastSummary += " — " + SanitizeText(detail, 60, false)
	}
	toastLine := heading
	if toastSummary != "" {
		toastLine = heading + " · " + SanitizeText(toastSummary, 90, false)
	}

	actionReq := kind == KindDecisionRequired || isActionTurn
	urgency := UrgencyNormal
	if actionReq || kind == KindTurnFailed {
		urgency = UrgencyCritical
	}

	tagTarget := firstNonEmptyStr(navOrchRunID, tid)
	return &Decision{
		Kind:           kind,
		ActionRequired: actionReq,
		DecisionKind:   decKind,
		DecisionID:    decID,
		ThreadID:      tid,
		TurnID:        turnID,
		NavThreadID:   navThreadID,
		NavOrchRunID:  navOrchRunID,
		Agent:         agent,
		Heading:       heading,
		Body:          body,
		ToastLine:     toastLine,
		Tag:           SanitizeTag(fmt.Sprintf("modex:%s:%s", kind, tagTarget)),
		Urgency:       urgency,
		DedupKey:      dedupKey,
		ShowInApp:     showInApp,
		SendOS:        sendOS,
		ViewingTarget: viewingTarget,
	}, true
}

func formatDecisionDetail(method, decKind string, rawCtx json.RawMessage, vi bool) string {
	if len(rawCtx) == 0 {
		if method == "item/fileChange/requestApproval" {
			return chooseLang(vi, "File change review requested", "Yêu cầu xem xét thay đổi tệp")
		}
		return ""
	}
	var ctx struct {
		Command      string `json:"command"`
		Reason       string `json:"reason"`
		Path         string `json:"path"`
		GrantRoot    string `json:"grantRoot"`
		QuestionsRaw []struct {
			Question string `json:"question"`
			Prompt   string `json:"prompt"`
		} `json:"questions"`
	}
	if json.Unmarshal(rawCtx, &ctx) != nil {
		return ""
	}
	if decKind == "question" {
		if len(ctx.QuestionsRaw) == 0 {
			return ""
		}
		first := SanitizeText(firstNonEmptyStr(ctx.QuestionsRaw[0].Question, ctx.QuestionsRaw[0].Prompt), 140, false)
		if len(ctx.QuestionsRaw) > 1 && first != "" {
			noun := chooseLang(vi, "questions", "câu hỏi")
			return SanitizeText(fmt.Sprintf("%d %s · %s", len(ctx.QuestionsRaw), noun, first), 140, false)
		}
		return first
	}
	fileMode := method == "item/fileChange/requestApproval"
	preferred := SanitizeText(firstNonEmptyStr(ctx.Command, ctx.GrantRoot, ctx.Reason, ctx.Path), 140, false)
	if fileMode {
		if preferred != "" {
			return SanitizeText(chooseLang(vi, "File change: ", "Sửa tệp: ")+preferred, 140, false)
		}
		return chooseLang(vi, "File change review requested", "Yêu cầu xem xét thay đổi tệp")
	}
	return preferred
}

func chooseLang(vi bool, en, viText string) string {
	if vi {
		return viText
	}
	return en
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
