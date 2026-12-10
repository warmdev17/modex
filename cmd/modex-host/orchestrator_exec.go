package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/accounts"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/orchestrator"
	"github.com/warmdev/modex/internal/runtime"
)

const (
	maxCapturedStepBytes = 64 * 1024
	liveUpdateInterval   = 450 * time.Millisecond
	stepExecutionTimeout = 20 * time.Minute
)

type stepWatcher struct {
	threadID string
	onLive   func(threadID, turnID string, status orchestrator.StepStatus, liveOutput string)

	mu         sync.Mutex
	buf        strings.Builder
	completed  string
	turnID     string
	lastErr    string
	turnStatus string
	lastEmit   time.Time
	doneOnce   sync.Once
	doneCh     chan struct{}
}

func newStepWatcher(threadID string, onLive func(string, string, orchestrator.StepStatus, string)) *stepWatcher {
	return &stepWatcher{
		threadID: threadID,
		onLive:   onLive,
		doneCh:   make(chan struct{}),
	}
}

func (w *stepWatcher) appendDelta(delta string) (live string, turnID string, notify bool) {
	if delta == "" {
		return "", "", false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.buf.Len() < maxCapturedStepBytes {
		remaining := maxCapturedStepBytes - w.buf.Len()
		if len(delta) > remaining {
			delta = truncateUTF8String(delta, remaining)
		}
		w.buf.WriteString(delta)
	}
	now := time.Now()
	if w.onLive != nil && now.Sub(w.lastEmit) >= liveUpdateInterval {
		w.lastEmit = now
		return w.buf.String(), w.turnID, true
	}
	return "", "", false
}

func (w *stepWatcher) recordCompletedMessage(text string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return
	}
	w.mu.Lock()
	w.completed = truncateUTF8String(trimmed, maxCapturedStepBytes)
	w.mu.Unlock()
}

func (w *stepWatcher) finish(turnID, status, errMsg string) {
	w.mu.Lock()
	if turnID != "" {
		w.turnID = turnID
	}
	if status != "" {
		w.turnStatus = status
	}
	if errMsg != "" {
		w.lastErr = errMsg
	}
	w.mu.Unlock()
	w.doneOnce.Do(func() {
		close(w.doneCh)
	})
}

func (w *stepWatcher) currentTurnID() string {
	if w == nil {
		return ""
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.turnID
}

func (w *stepWatcher) result() (turnID, status, output, errMsg string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.completed
	if out == "" || len(w.buf.String()) > len(out) {
		if b := strings.TrimSpace(w.buf.String()); b != "" && out == "" {
			out = b
		}
	}
	if out == "" {
		out = w.buf.String()
	}
	return w.turnID, w.turnStatus, truncateUTF8String(out, maxCapturedStepBytes), w.lastErr
}

// orchEventTap centrally inspects outbound adapter/host events while any
// orchestrated step watcher is registered without hijacking adapter emit callbacks.
type orchEventTap struct {
	activeCount atomic.Int32
	mu          sync.Mutex
	watchers    map[string]*stepWatcher
	decisions   map[string]string
}

func newOrchEventTap() *orchEventTap {
	return &orchEventTap{
		watchers:  make(map[string]*stepWatcher),
		decisions: make(map[string]string),
	}
}

func (t *orchEventTap) Watch(threadID string, onLive func(string, string, orchestrator.StepStatus, string)) *stepWatcher {
	w := newStepWatcher(threadID, onLive)
	t.mu.Lock()
	t.watchers[threadID] = w
	t.activeCount.Store(int32(len(t.watchers)))
	t.mu.Unlock()
	return w
}

func (t *orchEventTap) Unwatch(threadID string) {
	t.mu.Lock()
	delete(t.watchers, threadID)
	for decID, tid := range t.decisions {
		if tid == threadID {
			delete(t.decisions, decID)
		}
	}
	t.activeCount.Store(int32(len(t.watchers)))
	t.mu.Unlock()
}

func (t *orchEventTap) WrapEmit(next func(string, json.RawMessage)) func(string, json.RawMessage) {
	return func(method string, params json.RawMessage) {
		t.Observe(method, params)
		if next != nil {
			next(method, params)
		}
	}
}

func (t *orchEventTap) Observe(method string, params json.RawMessage) {
	if t == nil || t.activeCount.Load() == 0 || len(params) == 0 {
		return
	}
	switch method {
	case "turn/started", "item/agentMessage/delta", "item/completed", "turn/completed", "decision/required", "decision/resolved", "error":
	default:
		return
	}

	var head struct {
		ThreadID     string `json:"threadId"`
		ThreadIDSC   string `json:"thread_id"`
		TurnID       string `json:"turnId"`
		TurnIDSC     string `json:"turn_id"`
		DecisionID   string `json:"decision_id"`
		DecisionIDSC string `json:"decisionId"`
		Delta        string `json:"delta"`
		WillRetry    bool   `json:"willRetry"`
		Turn         struct {
			ID     string `json:"id"`
			Status string `json:"status"`
			Error  struct {
				Message string `json:"message"`
			} `json:"error"`
		} `json:"turn"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
		Item json.RawMessage `json:"item"`
	}
	if json.Unmarshal(params, &head) != nil {
		return
	}
	tid := firstNonEmptyStr(head.ThreadID, head.ThreadIDSC)
	decID := firstNonEmptyStr(head.DecisionID, head.DecisionIDSC)

	t.mu.Lock()
	if method == "decision/resolved" && tid == "" && decID != "" {
		if mapped, ok := t.decisions[decID]; ok {
			tid = mapped
		}
	}
	if method == "decision/resolved" && decID != "" {
		delete(t.decisions, decID)
	}
	var w *stepWatcher
	if tid != "" {
		w = t.watchers[tid]
		if method == "decision/required" && w != nil && decID != "" {
			t.decisions[decID] = tid
		}
	}
	t.mu.Unlock()
	if w == nil {
		return
	}

	switch method {
	case "turn/started":
		turnID := firstNonEmptyStr(head.Turn.ID, head.TurnID, head.TurnIDSC)
		w.mu.Lock()
		if turnID != "" {
			w.turnID = turnID
		}
		curTurn := w.turnID
		live := w.buf.String()
		w.mu.Unlock()
		if w.onLive != nil && curTurn != "" {
			w.onLive(tid, curTurn, orchestrator.StepRunning, live)
		}

	case "item/agentMessage/delta":
		deltaTurnID := firstNonEmptyStr(head.TurnID, head.TurnIDSC)
		if deltaTurnID != "" {
			w.mu.Lock()
			if w.turnID == "" {
				w.turnID = deltaTurnID
			}
			w.mu.Unlock()
		}
		if live, turnID, notify := w.appendDelta(head.Delta); notify && w.onLive != nil {
			w.onLive(tid, turnID, orchestrator.StepRunning, live)
		}

	case "item/completed":
		if text := extractTextFromCompletedItem(head.Item); text != "" {
			w.recordCompletedMessage(text)
		}

	case "decision/required":
		if w.onLive != nil {
			w.mu.Lock()
			turnID := firstNonEmptyStr(head.TurnID, head.TurnIDSC, w.turnID)
			live := w.buf.String()
			w.mu.Unlock()
			w.onLive(tid, turnID, orchestrator.StepWaitingDecision, live)
		}

	case "decision/resolved":
		if w.onLive != nil {
			w.mu.Lock()
			turnID := firstNonEmptyStr(head.TurnID, head.TurnIDSC, w.turnID)
			live := w.buf.String()
			w.mu.Unlock()
			w.onLive(tid, turnID, orchestrator.StepRunning, live)
		}

	case "error":
		if !head.WillRetry && head.Error.Message != "" {
			w.mu.Lock()
			w.lastErr = head.Error.Message
			w.mu.Unlock()
		}

	case "turn/completed":
		turnID := firstNonEmptyStr(head.Turn.ID, head.TurnID, head.TurnIDSC)
		status := strings.TrimSpace(head.Turn.Status)
		if status == "" {
			status = "completed"
		}
		w.finish(turnID, status, head.Turn.Error.Message)
	}
}

type hostStepExecutor struct {
	cwd             string
	reg             *runtime.Registry
	accounts        *accounts.Manager
	tap             *orchEventTap
	enricher        *notificationContextEnricher
	getEmit         func() func(string, json.RawMessage)
	accountSwitchMu sync.Mutex
	providerMusMu   sync.Mutex
	providerMus     map[string]*sync.Mutex
}

func (e *hostStepExecutor) lockProviderSetup(agent string) func() {
	e.providerMusMu.Lock()
	if e.providerMus == nil {
		e.providerMus = make(map[string]*sync.Mutex)
	}
	mu := e.providerMus[agent]
	if mu == nil {
		mu = &sync.Mutex{}
		e.providerMus[agent] = mu
	}
	e.providerMusMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (e *hostStepExecutor) hostEmit() func(string, json.RawMessage) {
	return func(method string, params json.RawMessage) {
		if e.getEmit != nil {
			if fn := e.getEmit(); fn != nil {
				fn(method, params)
				return
			}
		}
		if e.tap != nil {
			e.tap.Observe(method, params)
		}
	}
}

func (e *hostStepExecutor) ExecuteStep(ctx context.Context, req orchestrator.StepRequest) orchestrator.StepResult {
	if err := ctx.Err(); err != nil {
		return orchestrator.StepResult{Status: "interrupted", Err: err}
	}
	adapter, ok := e.reg.ByID(req.Agent)
	if !ok {
		return orchestrator.StepResult{Status: "failed", Err: errors.New("assigned runtime is not registered")}
	}

	unlockSetup := e.lockProviderSetup(req.Agent)
	if err := e.alignAccountProfileLocked(ctx, req.Agent, req.AccountID, req.Workspace); err != nil {
		unlockSetup()
		return orchestrator.StepResult{Status: "failed", Err: err}
	}

	modelID := strings.TrimSpace(req.Model)
	if req.Agent == "opencode" && modelID == "" {
		modelID = pickFirstModelID(ctx, adapter, req.Workspace, e.hostEmit())
	}

	startParams := map[string]any{
		"agent":     req.Agent,
		"workspace": req.Workspace,
	}
	if modelID != "" {
		startParams["model"] = modelID
	}
	if req.Effort != "" && (req.Agent == "antigravity" || req.Agent == "claude" || req.Agent == "opencode") {
		startParams["effort"] = req.Effort
	}

	startRes, handled, err := adapter.Handle(ctx, bridge.Command{
		ID:     1,
		Method: "threads/start",
		Params: mustJSON(startParams),
	}, e.hostEmit())
	unlockSetup()
	if err != nil {
		return orchestrator.StepResult{Status: "failed", Err: err}
	}
	if !handled {
		return orchestrator.StepResult{Status: "failed", Err: errors.New("runtime rejected threads/start")}
	}

	nativeThreadID := extractThreadIDFromResult(startRes)
	if nativeThreadID == "" {
		return orchestrator.StepResult{Status: "failed", Err: errors.New("runtime did not return a thread id")}
	}
	if err := ctx.Err(); err != nil {
		return orchestrator.StepResult{ThreadID: nativeThreadID, Status: "interrupted", Err: err}
	}

	if e.enricher != nil {
		e.enricher.RememberOrchestratorThread(nativeThreadID)
	}

	watcher := e.tap.Watch(nativeThreadID, req.OnLiveUpdate)
	defer e.tap.Unwatch(nativeThreadID)

	if req.OnLiveUpdate != nil {
		req.OnLiveUpdate(nativeThreadID, "", orchestrator.StepRunning, "")
	}

	turnParams := map[string]any{
		"thread_id": nativeThreadID,
		"workspace": req.Workspace,
		"text":      req.Prompt,
	}
	if req.Agent != "antigravity" {
		if modelID != "" {
			turnParams["model"] = modelID
		}
		if req.Effort != "" {
			turnParams["effort"] = req.Effort
		}
	}

	turnRes, handledTurn, err := adapter.Handle(ctx, bridge.Command{
		ID:     2,
		Method: "turn/start",
		Params: mustJSON(turnParams),
	}, e.hostEmit())
	if err != nil {
		return orchestrator.StepResult{ThreadID: nativeThreadID, Status: "failed", Err: err}
	}
	if !handledTurn {
		return orchestrator.StepResult{ThreadID: nativeThreadID, Status: "failed", Err: errors.New("runtime rejected turn/start")}
	}

	startedTurnID := extractTurnIDFromResult(turnRes)
	if startedTurnID != "" {
		watcher.mu.Lock()
		if watcher.turnID == "" {
			watcher.turnID = startedTurnID
		}
		watcher.mu.Unlock()
		if req.OnLiveUpdate != nil {
			req.OnLiveUpdate(nativeThreadID, startedTurnID, orchestrator.StepRunning, "")
		}
	}

	timer := time.NewTimer(stepExecutionTimeout)
	defer timer.Stop()

	select {
	case <-watcher.doneCh:
	case <-ctx.Done():
		activeTurnID := firstNonEmptyStr(watcher.currentTurnID(), startedTurnID)
		ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
		e.InterruptStep(ictx, req.Agent, nativeThreadID, activeTurnID, req.Workspace)
		icancel()
		select {
		case <-watcher.doneCh:
		case <-time.After(1 * time.Second):
		}
		turnID, _, out, _ := watcher.result()
		return orchestrator.StepResult{
			ThreadID: nativeThreadID,
			TurnID:   firstNonEmptyStr(turnID, activeTurnID),
			Output:   out,
			Status:   "interrupted",
			Err:      context.Canceled,
		}
	case <-timer.C:
		activeTurnID := firstNonEmptyStr(watcher.currentTurnID(), startedTurnID)
		ictx, icancel := context.WithTimeout(context.Background(), 5*time.Second)
		e.InterruptStep(ictx, req.Agent, nativeThreadID, activeTurnID, req.Workspace)
		icancel()
		select {
		case <-watcher.doneCh:
		case <-time.After(1 * time.Second):
		}
		turnID, _, out, _ := watcher.result()
		return orchestrator.StepResult{
			ThreadID: nativeThreadID,
			TurnID:   firstNonEmptyStr(turnID, activeTurnID),
			Output:   out,
			Status:   "failed",
			Err:      errors.New("orchestrator step timed out"),
		}
	}

	turnID, status, output, errMsg := watcher.result()
	if strings.TrimSpace(output) == "" {
		output = readLatestAssistantText(ctx, adapter, nativeThreadID, req.Workspace, e.hostEmit())
	}
	if status == "interrupted" {
		return orchestrator.StepResult{
			ThreadID: nativeThreadID,
			TurnID:   firstNonEmptyStr(turnID, startedTurnID),
			Output:   output,
			Status:   "interrupted",
			Err:      errors.New("step was interrupted"),
		}
	}
	if status == "failed" {
		if errMsg == "" {
			errMsg = "step failed"
		}
		return orchestrator.StepResult{
			ThreadID: nativeThreadID,
			TurnID:   firstNonEmptyStr(turnID, startedTurnID),
			Output:   output,
			Status:   "failed",
			Err:      errors.New(errMsg),
		}
	}
	return orchestrator.StepResult{
		ThreadID: nativeThreadID,
		TurnID:   firstNonEmptyStr(turnID, startedTurnID),
		Output:   output,
		Status:   "completed",
	}
}

func (e *hostStepExecutor) InterruptStep(ctx context.Context, agent, threadID, turnID, workspace string) {
	if threadID == "" {
		return
	}
	adapter, ok := e.reg.ByID(agent)
	if !ok {
		adapter, ok = e.reg.ForThread(threadID)
	}
	if !ok {
		return
	}
	ws := workspace
	if ws == "" {
		ws = e.cwd
	}
	params := map[string]any{
		"thread_id": threadID,
		"workspace": ws,
	}
	if turnID != "" {
		params["turn_id"] = turnID
	}
	_, _, _ = adapter.Handle(ctx, bridge.Command{
		ID:     3,
		Method: "turn/interrupt",
		Params: mustJSON(params),
	}, e.hostEmit())
}

func (e *hostStepExecutor) alignAccountProfileLocked(ctx context.Context, agentID, targetAccountID, workspace string) error {
	if e.accounts == nil || strings.TrimSpace(targetAccountID) == "" {
		return nil
	}
	e.accountSwitchMu.Lock()
	defer e.accountSwitchMu.Unlock()

	sum := e.accounts.SummarizeAgent(ctx, agentID, workspace)
	if !sum.MultiAccount || sum.ActiveAccountID == targetAccountID {
		return nil
	}
	integration := ""
	for _, opt := range sum.Accounts {
		if opt.ID == targetAccountID {
			integration = opt.Integration
			break
		}
	}
	_, err := e.accounts.SwitchAccount(ctx, agentID, targetAccountID, integration)
	return err
}

func readLatestAssistantText(ctx context.Context, adapter runtime.Adapter, threadID, workspace string, emit func(string, json.RawMessage)) string {
	if adapter == nil || threadID == "" {
		return ""
	}
	params := map[string]any{
		"thread_id":     threadID,
		"include_turns": true,
		"limit":         4,
	}
	if strings.TrimSpace(workspace) != "" {
		params["workspace"] = workspace
	}
	val, handled, err := adapter.Handle(ctx, bridge.Command{
		ID:     4,
		Method: "threads/read",
		Params: mustJSON(params),
	}, emit)
	if err != nil || !handled || val == nil {
		return ""
	}
	return extractLatestAssistantFromThreadRead(val)
}

func extractLatestAssistantFromThreadRead(val any) string {
	raw := mustJSON(val)
	var doc struct {
		Thread struct {
			Turns []struct {
				Items []json.RawMessage `json:"items"`
			} `json:"turns"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}
	for ti := len(doc.Thread.Turns) - 1; ti >= 0; ti-- {
		items := doc.Thread.Turns[ti].Items
		for ii := len(items) - 1; ii >= 0; ii-- {
			if txt := extractTextFromCompletedItem(items[ii]); strings.TrimSpace(txt) != "" {
				return txt
			}
		}
	}
	return ""
}

func extractTextFromCompletedItem(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var item struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		Text    string `json:"text"`
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if json.Unmarshal(raw, &item) != nil {
		return ""
	}
	t := strings.ToLower(strings.TrimSpace(item.Type))
	if t != "agentmessage" && t != "plan" && t != "assistant" && item.Role != "assistant" {
		return ""
	}
	if strings.TrimSpace(item.Text) != "" {
		return item.Text
	}
	var b strings.Builder
	for _, c := range item.Content {
		if strings.TrimSpace(c.Text) != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(c.Text)
		}
	}
	return b.String()
}

func extractThreadIDFromResult(val any) string {
	var doc struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
	}
	if json.Unmarshal(mustJSON(val), &doc) != nil {
		return ""
	}
	return strings.TrimSpace(doc.Thread.ID)
}

func extractTurnIDFromResult(val any) string {
	var doc struct {
		Turn struct {
			ID string `json:"id"`
		} `json:"turn"`
	}
	if json.Unmarshal(mustJSON(val), &doc) != nil {
		return ""
	}
	return strings.TrimSpace(doc.Turn.ID)
}

func pickFirstModelID(ctx context.Context, adapter runtime.Adapter, workspace string, emit func(string, json.RawMessage)) string {
	val, err := adapter.ListModels(ctx, workspace, map[string]json.RawMessage{}, emit)
	if err != nil || val == nil {
		return ""
	}
	var page struct {
		Data []struct {
			ID      string `json:"id"`
			Model   string `json:"model"`
			Default bool   `json:"isDefault"`
		} `json:"data"`
	}
	if json.Unmarshal(mustJSON(val), &page) != nil || len(page.Data) == 0 {
		return ""
	}
	for _, entry := range page.Data {
		if entry.Default {
			return firstNonEmptyStr(entry.Model, entry.ID)
		}
	}
	return firstNonEmptyStr(page.Data[0].Model, page.Data[0].ID)
}

func truncateUTF8String(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}
