package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/projects"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/runtime"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

const workerPreviewInterval = 450 * time.Millisecond

type workerHost struct {
	cwd       string
	reg       *runtime.Registry
	convs     *conversation.Store
	pm        *projects.Manager
	worktrees *worktree.Manager
	coord     *execution.Coordinator
	ptyBroker *ptybroker.Broker
	store     *worker.Store
	dc        *drainController
	getEmit   func() func(string, json.RawMessage)

	storeMu sync.Mutex

	mu               sync.Mutex
	byThread         map[string]string
	decisionToWorker map[string]string
	lastPreviewEmit  map[string]time.Time
}

func newWorkerHost(
	cwd string,
	reg *runtime.Registry,
	convs *conversation.Store,
	pm *projects.Manager,
	wtMgr *worktree.Manager,
	coord *execution.Coordinator,
	ptyBroker *ptybroker.Broker,
	store *worker.Store,
	dc *drainController,
	getEmit func() func(string, json.RawMessage),
) *workerHost {
	if store == nil {
		return nil
	}
	return &workerHost{
		cwd:              cwd,
		reg:              reg,
		convs:            convs,
		pm:               pm,
		worktrees:        wtMgr,
		coord:            coord,
		ptyBroker:        ptyBroker,
		store:            store,
		dc:               dc,
		getEmit:          getEmit,
		byThread:         make(map[string]string),
		decisionToWorker: make(map[string]string),
		lastPreviewEmit:  make(map[string]time.Time),
	}
}

func (h *workerHost) WrapEmit(next func(string, json.RawMessage)) func(string, json.RawMessage) {
	if h == nil {
		return next
	}
	return func(method string, params json.RawMessage) {
		h.observe(method, params)
		if next != nil {
			next(method, params)
		}
	}
}

func (h *workerHost) emitEvent(method string, payload any) {
	if h == nil || h.getEmit == nil {
		return
	}
	if fn := h.getEmit(); fn != nil {
		fn(method, mustJSON(payload))
	}
}

func (h *workerHost) ActiveCount() int {
	if h == nil || h.store == nil {
		return 0
	}
	return h.store.ActiveCount()
}

func (h *workerHost) ActiveInWorktree(wtID, wtPath string) bool {
	if h == nil || h.store == nil {
		return false
	}
	return h.store.ActiveInWorktree(wtID, wtPath)
}

func (h *workerHost) trackThread(threadID, workerID string) {
	if threadID == "" || workerID == "" {
		return
	}
	h.mu.Lock()
	h.byThread[threadID] = workerID
	h.mu.Unlock()
}

func (h *workerHost) untrackThread(threadID string) {
	if threadID == "" {
		return
	}
	h.mu.Lock()
	delete(h.byThread, threadID)
	h.mu.Unlock()
}

func (h *workerHost) observe(method string, params json.RawMessage) {
	if h == nil || h.store == nil || len(params) == 0 {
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

	h.mu.Lock()
	workerID := ""
	if tid != "" {
		workerID = h.byThread[tid]
	}
	if workerID == "" && decID != "" {
		workerID = h.decisionToWorker[decID]
	}
	if method == "decision/required" && workerID != "" && decID != "" {
		h.decisionToWorker[decID] = workerID
	}
	if method == "decision/resolved" && decID != "" {
		delete(h.decisionToWorker, decID)
	}
	h.mu.Unlock()
	if workerID == "" {
		return
	}

	var (
		emitUpdated bool
		updatedRec  worker.Record
		completed   bool
	)

	h.storeMu.Lock()
	rec, ok := h.store.Get(workerID)
	if !ok || !rec.IsActive() {
		h.storeMu.Unlock()
		return
	}
	now := time.Now().Unix()

	switch method {
	case "turn/started":
		turnID := firstNonEmptyStr(head.Turn.ID, head.TurnID, head.TurnIDSC)
		if turnID != "" && rec.TurnID != turnID {
			rec.TurnID = turnID
			rec.UpdatedAt = now
			if h.store.Upsert(rec) == nil {
				emitUpdated = true
				updatedRec = rec
			}
		}

	case "item/agentMessage/delta":
		if head.Delta != "" {
			if rec.TurnID == "" {
				if tidDelta := firstNonEmptyStr(head.TurnID, head.TurnIDSC); tidDelta != "" {
					rec.TurnID = tidDelta
				}
			}
			rec.OutputPreview = worker.AppendPreview(rec.OutputPreview, head.Delta)
			rec.UpdatedAt = now
			if h.store.Upsert(rec) == nil {
				h.mu.Lock()
				last := h.lastPreviewEmit[workerID]
				if time.Since(last) >= workerPreviewInterval {
					h.lastPreviewEmit[workerID] = time.Now()
					emitUpdated = true
					updatedRec = rec
				}
				h.mu.Unlock()
			}
		}

	case "item/completed":
		if text := strings.TrimSpace(extractTextFromCompletedItem(head.Item)); text != "" {
			rec.OutputPreview = worker.AppendPreview("", text)
			rec.UpdatedAt = now
			_ = h.store.Upsert(rec)
		}

	case "decision/required":
		if rec.Status != worker.StatusWaitingDecision {
			rec.Status = worker.StatusWaitingDecision
			rec.UpdatedAt = now
			if h.store.Upsert(rec) == nil {
				emitUpdated = true
				updatedRec = rec
			}
		}

	case "decision/resolved":
		if rec.Status == worker.StatusWaitingDecision {
			rec.Status = worker.StatusRunning
			rec.UpdatedAt = now
			if h.store.Upsert(rec) == nil {
				emitUpdated = true
				updatedRec = rec
			}
		}

	case "error":
		if !head.WillRetry && head.Error.Message != "" {
			rec.LastError = head.Error.Message
			rec.UpdatedAt = now
			if h.store.Upsert(rec) == nil {
				emitUpdated = true
				updatedRec = rec
			}
		}

	case "turn/completed":
		turnID := firstNonEmptyStr(head.Turn.ID, head.TurnID, head.TurnIDSC)
		if rec.TurnID != "" && turnID != "" && rec.TurnID != turnID {
			break
		}
		if turnID != "" {
			rec.TurnID = turnID
		}
		statusStr := strings.ToLower(strings.TrimSpace(head.Turn.Status))
		switch statusStr {
		case "interrupted":
			rec.Status = worker.StatusInterrupted
			rec.LastError = firstNonEmptyStr(head.Turn.Error.Message, rec.LastError, "worker was interrupted")
		case "failed":
			rec.Status = worker.StatusFailed
			rec.LastError = firstNonEmptyStr(head.Turn.Error.Message, rec.LastError, "worker failed")
		default:
			rec.Status = worker.StatusCompleted
		}
		doneAt := now
		rec.UpdatedAt = now
		rec.CompletedAt = &doneAt
		if h.store.Upsert(rec) == nil {
			emitUpdated = true
			updatedRec = rec
			completed = true
		}
	}
	h.storeMu.Unlock()

	if completed {
		h.mu.Lock()
		for dec, wid := range h.decisionToWorker {
			if wid == workerID {
				delete(h.decisionToWorker, dec)
			}
		}
		h.mu.Unlock()
	}

	if emitUpdated {
		h.emitEvent("worker/updated", map[string]any{"worker": updatedRec})
	}
	if completed && h.dc != nil {
		h.dc.NotifyChange()
	}
}

func (h *workerHost) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, error) {
	if !bridge.IsWorkerMethod(cmd.Method) {
		return nil, errors.New("unsupported worker command")
	}

	switch cmd.Method {
	case "workers/list":
		var p struct {
			Workspace string `json:"workspace"`
			Status    string `json:"status"`
			Agent     string `json:"agent"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid workers/list params")
		}
		list := h.store.List(worker.ListFilter{
			Workspace: p.Workspace,
			Status:    p.Status,
			Agent:     p.Agent,
		})
		if list == nil {
			list = []worker.Record{}
		}
		return map[string]any{"workers": list}, nil

	case "workers/get":
		var p struct {
			WorkerID string `json:"worker_id"`
		}
		if err := decodeStrictParams(cmd.Params, &p); err != nil {
			return nil, errors.New("invalid workers/get params")
		}
		rec, ok := h.store.Get(p.WorkerID)
		if !ok {
			return nil, worker.ErrWorkerNotFound
		}
		return map[string]any{"worker": rec}, nil

	case "workers/spawn":
		return h.handleSpawn(ctx, cmd.Params, emit)

	case "workers/send":
		return h.handleSend(ctx, cmd.Params, emit)

	case "workers/stop":
		return h.handleStop(ctx, cmd.Params, emit)

	case "workers/cleanup":
		return h.handleCleanup(ctx, cmd.Params)

	default:
		return nil, errors.New("unsupported worker command")
	}
}

func (h *workerHost) handleSpawn(ctx context.Context, raw json.RawMessage, emit func(string, json.RawMessage)) (any, error) {
	var p struct {
		Agent                string `json:"agent"`
		Prompt               string `json:"prompt"`
		Workspace            string `json:"workspace"`
		Title                string `json:"title"`
		Role                 string `json:"role"`
		Model                string `json:"model"`
		Effort               string `json:"effort"`
		Worktree             bool   `json:"worktree"`
		WorktreeID           string `json:"worktree_id"`
		Branch               string `json:"branch"`
		BaseRef              string `json:"base_ref"`
		ParentConversationID string `json:"parent_conversation_id"`
		ProjectID            string `json:"project_id"`
		PermissionMode       string `json:"permission_mode"`
	}
	if err := decodeStrictParams(raw, &p); err != nil {
		return nil, errors.New("invalid workers/spawn params")
	}
	agentID := strings.TrimSpace(p.Agent)
	if agentID == "" {
		return nil, errors.New("agent is required")
	}
	if h.reg == nil {
		return nil, errors.New("runtime registry unavailable")
	}
	adapter, ok := h.reg.ByID(agentID)
	if !ok {
		return nil, fmt.Errorf("unknown agent %q", agentID)
	}
	prompt := strings.TrimSpace(p.Prompt)
	if prompt == "" || strings.ContainsRune(prompt, 0) {
		return nil, errors.New("prompt is required")
	}
	if p.Worktree && strings.TrimSpace(p.WorktreeID) != "" {
		return nil, errors.New("provide either worktree=true or worktree_id, not both")
	}
	permMode := strings.TrimSpace(p.PermissionMode)
	if agentID == "antigravity" && permMode != "" {
		return nil, errors.New("antigravity workers do not support permission_mode; configure mode via threads/start or threads/mode")
	}
	effort := strings.TrimSpace(p.Effort)
	projectID := strings.TrimSpace(p.ProjectID)

	baseWS := strings.TrimSpace(p.Workspace)
	if baseWS == "" {
		baseWS = h.cwd
	}
	if !filepath.IsAbs(baseWS) || strings.ContainsAny(baseWS, "\r\n\x00") {
		return nil, errors.New("workspace must be an absolute path")
	}
	resolvedWS, err := filepath.EvalSymlinks(baseWS)
	if err != nil {
		return nil, errors.New("workspace directory not found")
	}
	info, err := os.Stat(resolvedWS)
	if err != nil || !info.IsDir() {
		return nil, errors.New("workspace must be a directory")
	}
	baseWS = filepath.Clean(resolvedWS)

	// Zero-Trust readiness enforcement: never silently spawn unauthenticated/unavailable runtimes.
	readiness := adapter.Readiness(ctx, baseWS)
	if ready, _ := readiness["ready"].(bool); !ready {
		reason, _ := readiness["reason"].(string)
		return nil, fmt.Errorf("%s runtime unavailable: %s", adapter.Descriptor().Label, firstNonEmptyStr(reason, "check host diagnostics"))
	}

	effectiveWS := baseWS
	wtID := strings.TrimSpace(p.WorktreeID)
	wtBranch := ""
	var (
		createdWT     *worktree.WorktreeInfo
		existingWT    *worktree.WorktreeInfo
		projectSource string
	)

	if wtID != "" {
		if h.worktrees == nil {
			return nil, errors.New("worktree manager unavailable")
		}
		wtInfo, found := h.worktrees.Get(wtID)
		if !found {
			return nil, worktree.ErrWorktreeNotFound
		}
		wtStat, statErr := os.Stat(wtInfo.Path)
		if statErr != nil || !wtStat.IsDir() {
			return nil, errors.New("referenced worktree directory is missing on disk")
		}
		existingWT = &wtInfo
		wtBranch = wtInfo.Branch
		effectiveWS = wtInfo.Path
	}

	if projectID != "" && h.pm != nil {
		validationRoot := baseWS
		if existingWT != nil && existingWT.RepoRoot != "" {
			validationRoot = existingWT.RepoRoot
		}
		source, canonRoot, projErr := h.pm.ValidateWorkspace(ctx, projectID, validationRoot)
		if projErr != nil {
			return nil, projErr
		}
		projectSource = source
		if !p.Worktree && wtID == "" && canonRoot != "" {
			baseWS = canonRoot
			effectiveWS = canonRoot
		}
	}

	if p.Worktree {
		if h.worktrees == nil {
			return nil, errors.New("worktree manager unavailable")
		}
		if hoststate.IsStandaloneWorkspace(baseWS) {
			return nil, errors.New("standalone workspace cannot create isolated worktrees")
		}
		wtInfo, wtErr := h.worktrees.Create(ctx, worktree.CreateRequest{
			Workspace: baseWS,
			Branch:    p.Branch,
			BaseRef:   p.BaseRef,
			Label:     firstNonEmptyStr(strings.TrimSpace(p.Role), strings.TrimSpace(p.Title), agentID+" worker"),
		})
		if wtErr != nil {
			return nil, wtErr
		}
		createdWT = &wtInfo
		wtID = wtInfo.WorktreeID
		wtBranch = wtInfo.Branch
		effectiveWS = wtInfo.Path
	}

	rollbackWorktree := func() {
		if createdWT != nil && h.worktrees != nil {
			_, _ = h.worktrees.Remove(context.Background(), createdWT.WorktreeID, true, true)
		}
	}

	model := strings.TrimSpace(p.Model)
	if agentID == "opencode" && model == "" {
		model = pickFirstModelID(ctx, adapter, effectiveWS, emit)
	}
	startParams := map[string]any{
		"agent":     agentID,
		"workspace": effectiveWS,
	}
	if model != "" {
		startParams["model"] = model
	}
	if effort != "" && (agentID == "antigravity" || agentID == "claude" || agentID == "opencode") {
		startParams["effort"] = effort
	}
	if permMode != "" {
		startParams["permission_mode"] = permMode
	}
	if projectID != "" && h.pm != nil &&
		(agentID != "codex" || (projectSource == "codex" && !strings.HasPrefix(projectID, "codex-ws:"))) &&
		(agentID != "opencode" || (projectSource == "opencode" && !strings.HasPrefix(projectID, "opencode-ws:"))) {
		startParams["project_id"] = projectID
	}

	threadRes, handledStart, err := adapter.Handle(ctx, bridge.Command{
		ID:     1,
		Method: "threads/start",
		Params: mustJSON(startParams),
	}, emit)
	if err != nil {
		rollbackWorktree()
		return nil, err
	}
	if !handledStart {
		rollbackWorktree()
		return nil, errors.New("runtime rejected threads/start")
	}
	threadID := extractThreadIDFromResult(threadRes)
	if threadID == "" {
		rollbackWorktree()
		return nil, errors.New("runtime returned empty thread id")
	}

	workerID := worker.NewID()
	title := strings.TrimSpace(p.Title)
	if title == "" {
		if role := strings.TrimSpace(p.Role); role != "" {
			title = fmt.Sprintf("%s worker (%s)", role, adapter.Descriptor().Label)
		} else {
			title = fmt.Sprintf("%s worker", adapter.Descriptor().Label)
		}
	}
	role := strings.TrimSpace(p.Role)
	parentConvID := strings.TrimSpace(p.ParentConversationID)

	var convID string
	rollbackConv := func() {
		if convID != "" && h.convs != nil {
			_ = h.convs.Delete(convID)
		}
	}
	if h.convs != nil {
		if conv, convErr := h.convs.EnsureForThread(threadID, agentID, effectiveWS, title); convErr == nil {
			convID = conv.ID
			if projectID != "" {
				_ = h.convs.SetProjectID(threadID, projectID)
			}
			if effectiveWS != baseWS || parentConvID != "" {
				_ = h.convs.BindExecution(conv.ID, conversation.ExecutionBinding{
					ExecID:       "exec_" + workerID,
					Runtime:      agentID,
					NativeID:     threadID,
					Role:         "primary",
					ParentExecID: parentConvID,
					Worktree:     effectiveWS,
					Status:       worker.StatusRunning,
				})
			}
		}
	}

	now := time.Now().Unix()
	rec := worker.Record{
		ID:                   workerID,
		Title:                title,
		Role:                 role,
		Agent:                agentID,
		Model:                model,
		Effort:               effort,
		ConversationID:       convID,
		ThreadID:             threadID,
		Workspace:            baseWS,
		EffectiveWorkspace:   effectiveWS,
		WorktreeID:           wtID,
		WorktreeBranch:       wtBranch,
		ParentConversationID: parentConvID,
		Status:               worker.StatusRunning,
		Prompt:               prompt,
		CreatedAt:            now,
		UpdatedAt:            now,
	}

	h.storeMu.Lock()
	err = h.store.Upsert(rec)
	h.storeMu.Unlock()
	if err != nil {
		rollbackConv()
		rollbackWorktree()
		return nil, err
	}
	h.trackThread(threadID, workerID)

	turnParams := map[string]any{
		"thread_id": threadID,
		"workspace": effectiveWS,
		"text":      prompt,
	}
	if agentID != "antigravity" {
		if model != "" {
			turnParams["model"] = model
		}
		if effort != "" {
			turnParams["effort"] = effort
		}
	}

	turnRes, handledTurn, turnErr := adapter.Handle(ctx, bridge.Command{
		ID:     2,
		Method: "turn/start",
		Params: mustJSON(turnParams),
	}, emit)
	if turnErr != nil || !handledTurn {
		h.untrackThread(threadID)
		h.storeMu.Lock()
		_ = h.store.ForceDelete(workerID)
		h.storeMu.Unlock()
		rollbackConv()
		rollbackWorktree()
		if h.dc != nil {
			h.dc.NotifyChange()
		}
		if turnErr != nil {
			return nil, turnErr
		}
		return nil, errors.New("runtime rejected turn/start")
	}

	if turnID := extractTurnIDFromResult(turnRes); turnID != "" {
		h.storeMu.Lock()
		if latest, ok := h.store.Get(workerID); ok && latest.IsActive() && latest.TurnID == "" {
			latest.TurnID = turnID
			latest.UpdatedAt = time.Now().Unix()
			if h.store.Upsert(latest) == nil {
				rec = latest
			}
		}
		h.storeMu.Unlock()
	} else {
		h.storeMu.Lock()
		if latest, ok := h.store.Get(workerID); ok {
			rec = latest
		}
		h.storeMu.Unlock()
	}

	if createdWT != nil {
		h.emitEvent("worktrees/updated", map[string]any{
			"action":    "created",
			"worktree":  *createdWT,
			"repo_root": createdWT.RepoRoot,
		})
	}
	h.emitEvent("worker/updated", map[string]any{"worker": rec})
	return map[string]any{"worker": rec}, nil
}

func (h *workerHost) handleSend(ctx context.Context, raw json.RawMessage, emit func(string, json.RawMessage)) (any, error) {
	var p struct {
		WorkerID string `json:"worker_id"`
		Prompt   string `json:"prompt"`
		Steer    bool   `json:"steer"`
		Model    string `json:"model"`
		Effort   string `json:"effort"`
	}
	if err := decodeStrictParams(raw, &p); err != nil {
		return nil, errors.New("invalid workers/send params")
	}
	prompt := strings.TrimSpace(p.Prompt)
	if prompt == "" || strings.ContainsRune(prompt, 0) {
		return nil, errors.New("prompt is required")
	}
	reqModel := strings.TrimSpace(p.Model)
	reqEffort := strings.TrimSpace(p.Effort)

	h.storeMu.Lock()
	rec, ok := h.store.Get(p.WorkerID)
	if !ok {
		h.storeMu.Unlock()
		return nil, worker.ErrWorkerNotFound
	}
	if rec.Agent == "antigravity" && ((reqModel != "" && reqModel != rec.Model) || (reqEffort != "" && reqEffort != rec.Effort)) {
		h.storeMu.Unlock()
		return nil, errors.New("antigravity workers do not support changing model or effort mid-worker")
	}
	if rec.Status == worker.StatusWaitingDecision {
		h.storeMu.Unlock()
		return nil, errors.New("worker is waiting on a pending decision; respond to it before sending more instructions")
	}
	if rec.Status == worker.StatusRunning && !p.Steer {
		h.storeMu.Unlock()
		return nil, errors.New("worker is actively running; pass steer=true or stop it first")
	}
	if p.Steer && rec.Status != worker.StatusRunning {
		h.storeMu.Unlock()
		return nil, errors.New("cannot steer a worker that is not actively running")
	}
	if p.Steer && strings.TrimSpace(rec.TurnID) == "" {
		h.storeMu.Unlock()
		return nil, errors.New("active worker has no steer-capable turn_id yet")
	}

	if wtStat, statErr := os.Stat(rec.EffectiveWorkspace); statErr != nil || !wtStat.IsDir() {
		h.storeMu.Unlock()
		return nil, errors.New("worker workspace no longer exists")
	}
	adapter, ok := h.reg.ForThread(rec.ThreadID)
	if !ok {
		adapter, ok = h.reg.ByID(rec.Agent)
	}
	if !ok {
		h.storeMu.Unlock()
		return nil, fmt.Errorf("agent runtime %q is unavailable", rec.Agent)
	}

	prevRec := rec
	method := "turn/start"
	if p.Steer {
		method = "turn/steer"
	} else {
		rec.Status = worker.StatusRunning
		rec.TurnID = ""
		rec.LastError = ""
		rec.CompletedAt = nil
		rec.UpdatedAt = time.Now().Unix()
		if err := h.store.Upsert(rec); err != nil {
			h.storeMu.Unlock()
			return nil, err
		}
	}
	h.storeMu.Unlock()

	h.trackThread(rec.ThreadID, rec.ID)

	turnParams := map[string]any{
		"thread_id": rec.ThreadID,
		"workspace": rec.EffectiveWorkspace,
		"text":      prompt,
	}
	if p.Steer {
		turnParams["turn_id"] = prevRec.TurnID
	}
	model := firstNonEmptyStr(reqModel, rec.Model)
	effort := firstNonEmptyStr(reqEffort, rec.Effort)
	if rec.Agent != "antigravity" {
		if model != "" {
			turnParams["model"] = model
		}
		if effort != "" {
			turnParams["effort"] = effort
		}
	}

	turnRes, handled, err := adapter.Handle(ctx, bridge.Command{
		ID:     3,
		Method: method,
		Params: mustJSON(turnParams),
	}, emit)
	if err != nil || !handled {
		if !p.Steer {
			h.storeMu.Lock()
			if cur, found := h.store.Get(rec.ID); found && cur.IsActive() {
				_ = h.store.Upsert(prevRec)
			}
			h.storeMu.Unlock()
		}
		if err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("runtime rejected %s", method)
	}

	h.storeMu.Lock()
	if latest, found := h.store.Get(rec.ID); found {
		if !p.Steer {
			if turnID := extractTurnIDFromResult(turnRes); turnID != "" && latest.IsActive() && latest.TurnID == "" {
				latest.TurnID = turnID
				latest.UpdatedAt = time.Now().Unix()
				_ = h.store.Upsert(latest)
			}
		}
		rec = latest
	}
	h.storeMu.Unlock()

	if !p.Steer {
		h.emitEvent("worker/updated", map[string]any{"worker": rec})
	}
	return map[string]any{"worker": rec}, nil
}

func (h *workerHost) handleStop(ctx context.Context, raw json.RawMessage, emit func(string, json.RawMessage)) (any, error) {
	var p struct {
		WorkerID string `json:"worker_id"`
	}
	if err := decodeStrictParams(raw, &p); err != nil {
		return nil, errors.New("invalid workers/stop params")
	}
	rec, ok := h.store.Get(p.WorkerID)
	if !ok {
		return nil, worker.ErrWorkerNotFound
	}
	adapter, ok := h.reg.ForThread(rec.ThreadID)
	if !ok {
		adapter, ok = h.reg.ByID(rec.Agent)
	}
	if !ok {
		return nil, fmt.Errorf("agent runtime %q is unavailable", rec.Agent)
	}
	intParams := map[string]any{
		"thread_id": rec.ThreadID,
		"workspace": rec.EffectiveWorkspace,
	}
	if rec.TurnID != "" {
		intParams["turn_id"] = rec.TurnID
	}
	if _, _, err := adapter.Handle(ctx, bridge.Command{
		ID:     4,
		Method: "turn/interrupt",
		Params: mustJSON(intParams),
	}, emit); err != nil {
		return nil, err
	}
	return map[string]any{"stopping": true, "worker": rec}, nil
}

func (h *workerHost) handleCleanup(ctx context.Context, raw json.RawMessage) (any, error) {
	var p struct {
		WorkerID       string `json:"worker_id"`
		RemoveWorktree bool   `json:"remove_worktree"`
		DeleteBranch   bool   `json:"delete_branch"`
		Force          bool   `json:"force"`
	}
	if err := decodeStrictParams(raw, &p); err != nil {
		return nil, errors.New("invalid workers/cleanup params")
	}
	rec, ok := h.store.Get(p.WorkerID)
	if !ok {
		return nil, worker.ErrWorkerNotFound
	}
	if rec.IsActive() {
		return nil, worker.ErrWorkerActive
	}

	worktreeRemoved := false
	branchDeleted := false
	if p.RemoveWorktree && rec.WorktreeID != "" && h.worktrees != nil {
		if wtInfo, found := h.worktrees.Get(rec.WorktreeID); found {
			if h.store.AnyOtherUsesWorktree(rec.ID, rec.WorktreeID, wtInfo.Path) {
				return nil, errors.New("worktree_busy: another worker still references this worktree")
			}
			if h.coord != nil {
				if _, active := h.coord.ActiveInWorkspace(wtInfo.Path); active {
					return nil, errors.New("worktree_busy: an active turn is using this worktree")
				}
			}
			if h.ptyBroker != nil && h.ptyBroker.ActiveInWorkspace(wtInfo.Path) {
				if !p.Force {
					return nil, errors.New("worktree_has_terminal: close open terminals in this worktree or pass force=true")
				}
				for _, term := range h.ptyBroker.List(wtInfo.Path) {
					_ = h.ptyBroker.Close(term.TermID)
				}
			}
			remRes, err := h.worktrees.Remove(ctx, rec.WorktreeID, p.Force, p.DeleteBranch)
			if remRes.Removed {
				worktreeRemoved = true
				branchDeleted = remRes.BranchDeleted
				h.emitEvent("worktrees/updated", map[string]any{
					"action":         "removed",
					"worktree_id":    rec.WorktreeID,
					"repo_root":      wtInfo.RepoRoot,
					"branch_deleted": remRes.BranchDeleted,
				})
			}
			if err != nil {
				return nil, err
			}
		}
	}

	h.storeMu.Lock()
	err := h.store.Delete(rec.ID)
	h.storeMu.Unlock()
	if err != nil {
		return nil, err
	}
	h.untrackThread(rec.ThreadID)
	h.emitEvent("worker/removed", map[string]any{"worker_id": rec.ID})
	return map[string]any{
		"worker_id":        rec.ID,
		"cleaned":          true,
		"worktree_removed": worktreeRemoved,
		"branch_deleted":   branchDeleted,
	}, nil
}
