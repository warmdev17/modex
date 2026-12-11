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

type wireTokenBreakdown struct {
	TotalTokens           *int64 `json:"totalTokens"`
	InputTokens           *int64 `json:"inputTokens"`
	CachedInputTokens     *int64 `json:"cachedInputTokens"`
	CacheWriteInputTokens *int64 `json:"cacheWriteInputTokens"`
	OutputTokens          *int64 `json:"outputTokens"`
	ReasoningOutputTokens *int64 `json:"reasoningOutputTokens"`
}

type wireTokenUsage struct {
	Last               *wireTokenBreakdown `json:"last"`
	Total              *wireTokenBreakdown `json:"total"`
	ModelContextWindow *int64              `json:"modelContextWindow"`
}

func ptrInt64NonNeg(p *int64) int64 {
	if p == nil || *p < 0 {
		return 0
	}
	return *p
}

func subNonNegInt64(after, before int64) int64 {
	if after >= before {
		return after - before
	}
	return 0
}

func computeStepTokenDelta(prev orchestrator.StepTokenUsage, snap *wireTokenUsage, reused bool) (*orchestrator.StepTokenUsage, *orchestrator.StepTokenUsage) {
	if snap == nil {
		return nil, nil
	}
	var ctxTok int64
	if snap.Last != nil {
		ctxTok = ptrInt64NonNeg(snap.Last.TotalTokens)
	}
	ctxWin := ptrInt64NonNeg(snap.ModelContextWindow)

	if snap.Total != nil {
		tot := orchestrator.StepTokenUsage{
			InputTokens:       ptrInt64NonNeg(snap.Total.InputTokens),
			CachedInputTokens: ptrInt64NonNeg(snap.Total.CachedInputTokens),
			CacheWriteTokens:  ptrInt64NonNeg(snap.Total.CacheWriteInputTokens),
			OutputTokens:      ptrInt64NonNeg(snap.Total.OutputTokens),
			ReasoningTokens:   ptrInt64NonNeg(snap.Total.ReasoningOutputTokens),
			TotalTokens:       ptrInt64NonNeg(snap.Total.TotalTokens),
			ContextTokens:     ctxTok,
			ContextWindow:     ctxWin,
			Estimated:         false,
		}
		breakdownSum := tot.InputTokens + tot.CachedInputTokens + tot.CacheWriteTokens + tot.OutputTokens
		if tot.TotalTokens == 0 && breakdownSum > 0 {
			tot.TotalTokens = breakdownSum
		}
		if tot.TotalTokens > 0 || breakdownSum > 0 {
			var delta orchestrator.StepTokenUsage
			if reused && tot.TotalTokens >= prev.TotalTokens {
				delta = orchestrator.StepTokenUsage{
					InputTokens:       subNonNegInt64(tot.InputTokens, prev.InputTokens),
					CachedInputTokens: subNonNegInt64(tot.CachedInputTokens, prev.CachedInputTokens),
					CacheWriteTokens:  subNonNegInt64(tot.CacheWriteTokens, prev.CacheWriteTokens),
					OutputTokens:      subNonNegInt64(tot.OutputTokens, prev.OutputTokens),
					ReasoningTokens:   subNonNegInt64(tot.ReasoningTokens, prev.ReasoningTokens),
					TotalTokens:       tot.TotalTokens - prev.TotalTokens,
					ContextTokens:     ctxTok,
					ContextWindow:     ctxWin,
					Estimated:         false,
				}
			} else {
				delta = tot
			}
			return &delta, &tot
		}
	}

	if ctxTok > 0 {
		deltaTok := ctxTok
		if reused && ctxTok >= prev.ContextTokens {
			deltaTok = ctxTok - prev.ContextTokens
		}
		delta := orchestrator.StepTokenUsage{
			TotalTokens:   deltaTok,
			ContextTokens: ctxTok,
			ContextWindow: ctxWin,
			Estimated:     true,
		}
		cum := orchestrator.StepTokenUsage{
			TotalTokens:   prev.TotalTokens + deltaTok,
			ContextTokens: ctxTok,
			ContextWindow: ctxWin,
			Estimated:     true,
		}
		return &delta, &cum
	}
	return nil, nil
}

type stepWatcher struct {
	threadID    string
	reused      bool
	baseline    orchestrator.StepTokenUsage
	onLive      func(threadID, turnID string, status orchestrator.StepStatus, liveOutput string)
	onLiveUsage func(orchestrator.StepTokenUsage)

	mu            sync.Mutex
	buf           strings.Builder
	completed     string
	turnID        string
	turnStarted   bool
	lastErr       string
	turnStatus    string
	lastUsage     *wireTokenUsage
	sawUsage      bool
	lastEmit      time.Time
	lastUsageEmit time.Time
	doneOnce      sync.Once
	doneCh        chan struct{}
}

func newStepWatcher(
	threadID string,
	reused bool,
	baseline orchestrator.StepTokenUsage,
	onLive func(string, string, orchestrator.StepStatus, string),
	onLiveUsage func(orchestrator.StepTokenUsage),
) *stepWatcher {
	return &stepWatcher{
		threadID:    threadID,
		reused:      reused,
		baseline:    baseline,
		onLive:      onLive,
		onLiveUsage: onLiveUsage,
		doneCh:      make(chan struct{}),
	}
}

func (w *stepWatcher) recordUsage(u *wireTokenUsage) (*orchestrator.StepTokenUsage, bool) {
	if u == nil {
		return nil, false
	}
	delta, _ := computeStepTokenDelta(w.baseline, u, w.reused)
	w.mu.Lock()
	w.lastUsage = u
	w.sawUsage = true
	now := time.Now()
	notify := delta != nil && w.onLiveUsage != nil && now.Sub(w.lastUsageEmit) >= liveUpdateInterval
	if notify {
		w.lastUsageEmit = now
	}
	w.mu.Unlock()
	return delta, notify
}

func (w *stepWatcher) usageResult() (*wireTokenUsage, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.lastUsage, w.sawUsage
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

func (t *orchEventTap) Watch(
	threadID string,
	reused bool,
	baseline orchestrator.StepTokenUsage,
	onLive func(string, string, orchestrator.StepStatus, string),
	onLiveUsage func(orchestrator.StepTokenUsage),
) *stepWatcher {
	w := newStepWatcher(threadID, reused, baseline, onLive, onLiveUsage)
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
	case "turn/started", "item/agentMessage/delta", "item/completed", "thread/tokenUsage/updated", "turn/completed", "decision/required", "decision/resolved", "error":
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
		Item       json.RawMessage `json:"item"`
		TokenUsage json.RawMessage `json:"tokenUsage"`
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
		w.turnStarted = true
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

	case "thread/tokenUsage/updated":
		usageTurnID := firstNonEmptyStr(head.TurnID, head.TurnIDSC)
		if usageTurnID != "" {
			w.mu.Lock()
			reused := w.reused
			started := w.turnStarted
			curTurn := w.turnID
			w.mu.Unlock()
			if reused && started && curTurn != "" && usageTurnID != curTurn {
				return
			}
		}
		if len(head.TokenUsage) == 0 || string(head.TokenUsage) == "null" {
			return
		}
		var tu wireTokenUsage
		if json.Unmarshal(head.TokenUsage, &tu) != nil {
			return
		}
		if delta, notify := w.recordUsage(&tu); notify && w.onLiveUsage != nil {
			w.onLiveUsage(*delta)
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
	nativeThreadID := ""
	reused := false
	promptToSend := firstNonEmptyStr(req.ColdPrompt, req.Prompt)
	baseline := orchestrator.StepTokenUsage{}

	if strings.TrimSpace(req.ReuseThreadID) != "" {
		resumeParams := map[string]any{
			"thread_id": req.ReuseThreadID,
			"workspace": req.Workspace,
		}
		if _, handledResume, resumeErr := adapter.Handle(ctx, bridge.Command{
			ID:     1,
			Method: "threads/resume",
			Params: mustJSON(resumeParams),
		}, e.hostEmit()); resumeErr == nil && handledResume {
			nativeThreadID = req.ReuseThreadID
			reused = true
			promptToSend = req.Prompt
			baseline = req.BaselineUsage
		}
	}

	if nativeThreadID == "" {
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
		if err != nil {
			unlockSetup()
			return orchestrator.StepResult{Status: "failed", Err: err}
		}
		if !handled {
			unlockSetup()
			return orchestrator.StepResult{Status: "failed", Err: errors.New("runtime rejected threads/start")}
		}
		nativeThreadID = extractThreadIDFromResult(startRes)
	}
	unlockSetup()

	if nativeThreadID == "" {
		return orchestrator.StepResult{Status: "failed", Err: errors.New("runtime did not return a thread id")}
	}
	if err := ctx.Err(); err != nil {
		return orchestrator.StepResult{ThreadID: nativeThreadID, ReusedThread: reused, Status: "interrupted", Err: err}
	}

	if e.enricher != nil {
		e.enricher.RememberOrchestratorThread(nativeThreadID)
	}

	if reused && baseline.TotalTokens == 0 && baseline.ContextTokens == 0 {
		if probed := e.probeThreadUsage(ctx, adapter, nativeThreadID, req.Workspace); probed != nil {
			if _, cum := computeStepTokenDelta(orchestrator.StepTokenUsage{}, probed, false); cum != nil {
				baseline = *cum
			}
		}
	}

	watcher := e.tap.Watch(nativeThreadID, reused, baseline, req.OnLiveUpdate, req.OnLiveUsage)
	defer e.tap.Unwatch(nativeThreadID)

	if req.OnLiveUpdate != nil {
		req.OnLiveUpdate(nativeThreadID, "", orchestrator.StepRunning, "")
	}

	turnParams := map[string]any{
		"thread_id": nativeThreadID,
		"workspace": req.Workspace,
		"text":      promptToSend,
	}
	if len(req.Attachments) > 0 {
		atts := make([]map[string]any, 0, len(req.Attachments))
		for _, att := range req.Attachments {
			if strings.TrimSpace(att.Path) == "" {
				continue
			}
			kind := strings.ToLower(strings.TrimSpace(att.Kind))
			if kind != "image" {
				kind = "file"
			}
			atts = append(atts, map[string]any{
				"path": att.Path,
				"kind": kind,
			})
		}
		if len(atts) > 0 {
			turnParams["attachments"] = atts
		}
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
		return orchestrator.StepResult{ThreadID: nativeThreadID, ReusedThread: reused, Status: "failed", Err: err}
	}
	if !handledTurn {
		return orchestrator.StepResult{ThreadID: nativeThreadID, ReusedThread: reused, Status: "failed", Err: errors.New("runtime rejected turn/start")}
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
		snap, _ := watcher.usageResult()
		stepUsage, threadCum := computeStepTokenDelta(baseline, snap, reused)
		return orchestrator.StepResult{
			ThreadID:         nativeThreadID,
			TurnID:           firstNonEmptyStr(turnID, activeTurnID),
			Output:           out,
			Status:           "interrupted",
			Err:              context.Canceled,
			ReusedThread:     reused,
			Usage:            stepUsage,
			ThreadCumulative: threadCum,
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
		snap, _ := watcher.usageResult()
		stepUsage, threadCum := computeStepTokenDelta(baseline, snap, reused)
		return orchestrator.StepResult{
			ThreadID:         nativeThreadID,
			TurnID:           firstNonEmptyStr(turnID, activeTurnID),
			Output:           out,
			Status:           "failed",
			Err:              errors.New("orchestrator step timed out"),
			ReusedThread:     reused,
			Usage:            stepUsage,
			ThreadCumulative: threadCum,
		}
	}

	turnID, status, output, errMsg := watcher.result()
	snap, sawUsage := watcher.usageResult()
	if status != "interrupted" && needsUsageProbe(snap, sawUsage, reused, baseline) {
		if probed := e.probeThreadUsage(ctx, adapter, nativeThreadID, req.Workspace); probed != nil {
			snap = selectRicherTokenUsage(snap, probed)
		}
	}
	stepUsage, threadCum := computeStepTokenDelta(baseline, snap, reused)

	if strings.TrimSpace(output) == "" && (status == "" || status == "completed") {
		output = readLatestAssistantText(ctx, adapter, nativeThreadID, req.Workspace, e.hostEmit())
	}
	if status == "interrupted" {
		return orchestrator.StepResult{
			ThreadID:         nativeThreadID,
			TurnID:           firstNonEmptyStr(turnID, startedTurnID),
			Output:           output,
			Status:           "interrupted",
			Err:              errors.New("step was interrupted"),
			ReusedThread:     reused,
			Usage:            stepUsage,
			ThreadCumulative: threadCum,
		}
	}
	if status == "failed" {
		if errMsg == "" {
			errMsg = "step failed"
		}
		return orchestrator.StepResult{
			ThreadID:         nativeThreadID,
			TurnID:           firstNonEmptyStr(turnID, startedTurnID),
			Output:           output,
			Status:           "failed",
			Err:              errors.New(errMsg),
			ReusedThread:     reused,
			Usage:            stepUsage,
			ThreadCumulative: threadCum,
		}
	}
	return orchestrator.StepResult{
		ThreadID:         nativeThreadID,
		TurnID:           firstNonEmptyStr(turnID, startedTurnID),
		Output:           output,
		Status:           "completed",
		ReusedThread:     reused,
		Usage:            stepUsage,
		ThreadCumulative: threadCum,
	}
}

func needsUsageProbe(snap *wireTokenUsage, sawUsage, reused bool, baseline orchestrator.StepTokenUsage) bool {
	if !sawUsage || snap == nil || snap.Total == nil {
		return true
	}
	tot := ptrInt64NonNeg(snap.Total.TotalTokens)
	if tot == 0 {
		tot = ptrInt64NonNeg(snap.Total.InputTokens) +
			ptrInt64NonNeg(snap.Total.CachedInputTokens) +
			ptrInt64NonNeg(snap.Total.CacheWriteInputTokens) +
			ptrInt64NonNeg(snap.Total.OutputTokens)
	}
	if tot == 0 {
		return true
	}
	return reused && tot <= baseline.TotalTokens
}

func selectRicherTokenUsage(observed, probed *wireTokenUsage) *wireTokenUsage {
	if observed == nil {
		return probed
	}
	if probed == nil {
		return observed
	}
	obsTotal := int64(0)
	if observed.Total != nil {
		obsTotal = ptrInt64NonNeg(observed.Total.TotalTokens)
	}
	probedTotal := int64(0)
	if probed.Total != nil {
		probedTotal = ptrInt64NonNeg(probed.Total.TotalTokens)
	}
	if probed.Total != nil && (observed.Total == nil || probedTotal > obsTotal) {
		merged := *probed
		if merged.Last == nil || ptrInt64NonNeg(merged.Last.TotalTokens) == 0 {
			merged.Last = observed.Last
		}
		if merged.ModelContextWindow == nil || ptrInt64NonNeg(merged.ModelContextWindow) == 0 {
			merged.ModelContextWindow = observed.ModelContextWindow
		}
		return &merged
	}
	merged := *observed
	if (merged.Last == nil || ptrInt64NonNeg(merged.Last.TotalTokens) == 0) && probed.Last != nil {
		merged.Last = probed.Last
	}
	if (merged.ModelContextWindow == nil || ptrInt64NonNeg(merged.ModelContextWindow) == 0) && probed.ModelContextWindow != nil {
		merged.ModelContextWindow = probed.ModelContextWindow
	}
	return &merged
}

func (e *hostStepExecutor) probeThreadUsage(ctx context.Context, adapter runtime.Adapter, threadID, workspace string) *wireTokenUsage {
	if adapter == nil || strings.TrimSpace(threadID) == "" {
		return nil
	}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	params := map[string]any{"thread_id": threadID}
	if strings.TrimSpace(workspace) != "" {
		params["workspace"] = workspace
	}
	val, handled, err := adapter.Handle(pctx, bridge.Command{
		ID:     5,
		Method: "threads/status",
		Params: mustJSON(params),
	}, e.hostEmit())
	if err != nil || !handled || val == nil {
		return nil
	}
	var res struct {
		TokenUsage json.RawMessage `json:"token_usage"`
	}
	if json.Unmarshal(mustJSON(val), &res) != nil || len(res.TokenUsage) == 0 || string(res.TokenUsage) == "null" {
		return nil
	}
	var tu wireTokenUsage
	if json.Unmarshal(res.TokenUsage, &tu) != nil {
		return nil
	}
	return &tu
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
