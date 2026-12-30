package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
)

const (
	defaultIdleWorkerTTL       = 10 * time.Minute
	defaultSubagentWakeupGrace = 8 * time.Second
	maxIdleWorkers             = 6
)

type streamBlock struct {
	kind     string // "thinking", "text", "tool_use"
	msgIdx   int    // index inside chat.activeMsgs (-1 if not appended yet)
	itemID   string
	toolName string
	inputBuf strings.Builder
	started  bool
}

type workerState struct {
	client      *Client
	lastUsed    time.Time
	model       string
	effort      string
	permMode    string
	allowBypass bool
}

type pendingEmit struct {
	method  string
	payload map[string]any
}

type chat struct {
	chatRecord
	nativeTerminal    bool
	starting          bool
	active            string
	interruptedTurn   string
	waitingSubagents  bool
	pendingBgWakeup   bool
	wakeupGraceCancel context.CancelFunc
	wakeupGraceGen    uint64
	liveBgTasks       map[string]bool
	turnStartedAt     time.Time
	messages          []message
	activeMsgs        []message
	streamBlocks      map[int]*streamBlock
	toolMsgIdx        map[string]int // tool_use_id -> index in activeMsgs
	streamedTools     map[string]bool
	streamedText      bool
	streamedThink     bool
	subagents         map[string]*subagentState
	usage             *tokenUsagePayload
	completedUsage    usageStats
	curTurnUsage      usageStats
	rateLimits        *rateLimitsPayload
	usageProbeAt      time.Time
	recentSteerAt     time.Time
	recentTaskNotifAt time.Time
	steerSeq          uint64
	transcriptPath    string
	transcriptSize    int64
	transcriptMod     time.Time
	emit                     func(string, json.RawMessage)
	worker                   *workerState
	tailCancel               context.CancelFunc
	sessionAllowedMCPServers map[string]bool
	sessionAllowedTools      map[string]bool
}

func (c *chat) isToolSessionAllowedLocked(toolName string) bool {
	if toolName == "" {
		return false
	}
	if c.sessionAllowedTools != nil && c.sessionAllowedTools[toolName] {
		return true
	}
	if srv, _, ok := mcpServerFromTool(toolName); ok && c.sessionAllowedMCPServers != nil && c.sessionAllowedMCPServers[srv] {
		return true
	}
	return false
}

// Router manages Claude Code sessions, direct JSONL discovery/history, and
// persistent per-active-session bidirectional stream-json workers.
type Router struct {
	ctx       context.Context
	cancel    context.CancelFunc
	binary    string
	workspace string
	stateDir  string

	mu                  sync.Mutex
	closing             bool
	chats               map[string]*chat
	metas               map[string]sessionMeta
	pending             map[string]pendingDecision
	projectsDir         string
	projectsDirSet      bool
	configDir           string
	readinessEpoch      uint64
	sshConn             string
	coordinator         *execution.Coordinator
	discoveryTTL        time.Duration
	discoveryAt         time.Time
	readinessTTL        time.Duration
	readinessCache      map[string]readinessCacheEntry
	modelsTTL           time.Duration
	initCache           map[string]initCacheEntry
	idleWorkerTTL       time.Duration
	subagentWakeupGrace time.Duration
	tailInterval        time.Duration
	bgWG                sync.WaitGroup
}

// New creates a Claude Code Router backed by the given CLI binary and private stateDir.
func New(parent context.Context, binary, workspace, stateDir string) *Router {
	if parent == nil {
		parent = context.Background()
	}
	if strings.TrimSpace(binary) == "" {
		binary = "claude"
	}
	if ws, err := canonicalPath(workspace); err == nil {
		workspace = ws
	}
	ctx, cancel := context.WithCancel(parent)
	r := &Router{
		ctx:            ctx,
		cancel:         cancel,
		binary:         binary,
		workspace:      workspace,
		stateDir:       stateDir,
		chats:          make(map[string]*chat),
		metas:          make(map[string]sessionMeta),
		pending:        make(map[string]pendingDecision),
		readinessCache: make(map[string]readinessCacheEntry),
		initCache:      make(map[string]initCacheEntry),
		idleWorkerTTL:  defaultIdleWorkerTTL,
	}
	if recs, err := loadRecords(stateDir); err == nil {
		for _, rec := range recs {
			if !strings.HasPrefix(rec.ID, prefix) || !validUUID(rec.Native) {
				continue
			}
			goal.NormalizeOnLoad(rec.Goal)
			c := &chat{chatRecord: rec}
			if c.PermissionProfile == "" {
				c.PermissionProfile = ":default"
			}
			if c.Mode == "" {
				c.Mode = "default"
			}
			r.chats[c.ID] = c
		}
	}
	r.bgWG.Add(1)
	go r.reapLoop()
	return r
}

func (r *Router) SetExecutionCoordinator(coord *execution.Coordinator) {
	r.mu.Lock()
	r.coordinator = coord
	r.mu.Unlock()
}

func (r *Router) SetSSHConnection(conn string) {
	r.mu.Lock()
	r.sshConn = strings.TrimSpace(conn)
	r.mu.Unlock()
}

func (r *Router) SetDiscoveryCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.discoveryTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetReadinessCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.readinessTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetModelsCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.modelsTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetProjectsDir(dir string) {
	r.mu.Lock()
	r.projectsDir = dir
	r.projectsDirSet = true
	r.mu.Unlock()
}

func (r *Router) SetIdleWorkerTTL(ttl time.Duration) {
	r.mu.Lock()
	if ttl > 0 {
		r.idleWorkerTTL = ttl
	}
	r.mu.Unlock()
}

func (r *Router) SetSubagentWakeupGrace(d time.Duration) {
	r.mu.Lock()
	if d > 0 {
		r.subagentWakeupGrace = d
	}
	r.mu.Unlock()
}

// WarmDiscovery kicks off a non-blocking initial ~/.claude/projects scan.
func (r *Router) WarmDiscovery() {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.bgWG.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.bgWG.Done()
		ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
		defer cancel()
		_ = r.DiscoverThreads(ctx, r.workspace, true)
	}()
}

// WarmReadiness kicks off a non-blocking `claude auth status` probe.
func (r *Router) WarmReadiness() {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.bgWG.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.bgWG.Done()
		ctx, cancel := context.WithTimeout(r.ctx, 8*time.Second)
		defer cancel()
		_ = r.Readiness(ctx, r.workspace)
	}()
}

// Close shuts down all active Claude workers and background goroutines cleanly.
func (r *Router) Close() {
	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		return
	}
	r.closing = true
	workers := make([]*Client, 0)
	for _, c := range r.chats {
		r.stopNativeTailLocked(c)
		r.cancelWakeupGraceLocked(c)
		c.waitingSubagents = false
		if c.Goal != nil {
			c.Goal.Gen++
		}
		if c.worker != nil && c.worker.client != nil {
			workers = append(workers, c.worker.client)
			c.worker = nil
		}
	}
	r.mu.Unlock()

	r.cancel()
	for _, w := range workers {
		w.Close()
	}
	r.bgWG.Wait()
}

func (r *Router) reapLoop() {
	defer r.bgWG.Done()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.evictIdleWorkers()
		}
	}
}

func (r *Router) evictIdleWorkers() {
	now := time.Now()
	var toClose []*Client
	type idleCand struct {
		chat     *chat
		lastUsed time.Time
	}
	r.mu.Lock()
	ttl := r.idleWorkerTTL
	var idle []idleCand
	for _, c := range r.chats {
		if c.worker == nil || c.active != "" || c.starting || c.waitingSubagents || r.hasRunningBackgroundSubagentLocked(c) || r.hasPendingLocked(c.ID) {
			continue
		}
		if !c.worker.client.Alive() || (ttl > 0 && now.Sub(c.worker.lastUsed) >= ttl) {
			toClose = append(toClose, c.worker.client)
			c.worker = nil
			continue
		}
		idle = append(idle, idleCand{chat: c, lastUsed: c.worker.lastUsed})
	}
	if len(idle) > maxIdleWorkers {
		sort.Slice(idle, func(i, j int) bool {
			return idle[i].lastUsed.Before(idle[j].lastUsed)
		})
		for _, cand := range idle[:len(idle)-maxIdleWorkers] {
			if cand.chat.worker != nil {
				toClose = append(toClose, cand.chat.worker.client)
				cand.chat.worker = nil
			}
		}
	}
	r.mu.Unlock()

	for _, w := range toClose {
		w.Close()
	}
}

func (r *Router) childEnvironment() []string {
	env := os.Environ()
	r.mu.Lock()
	cfgDir := r.configDir
	r.mu.Unlock()
	if cfgDir == "" {
		return env
	}
	out := make([]string, 0, len(env)+1)
	for _, entry := range env {
		if strings.HasPrefix(entry, "CLAUDE_CONFIG_DIR=") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "CLAUDE_CONFIG_DIR="+cfgDir)
}

func (r *Router) saveLocked() error {
	if r.stateDir == "" {
		return nil
	}
	recs := make([]chatRecord, 0, len(r.chats))
	for _, c := range r.chats {
		recs = append(recs, c.chatRecord)
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].ID < recs[j].ID })
	return saveRecords(r.stateDir, recs)
}

func (r *Router) hasPendingLocked(threadID string) bool {
	for _, p := range r.pending {
		if p.threadID == threadID {
			return true
		}
	}
	return false
}

func (r *Router) syncPendingCountLocked(threadID string) {
	if r.coordinator == nil || threadID == "" {
		return
	}
	count := 0
	for _, p := range r.pending {
		if p.threadID == threadID {
			count++
		}
	}
	r.coordinator.SetPendingDecisions(threadID, count)
}

// HasPendingDecision reports whether threadID has an unresolved approval or question.
func (r *Router) HasPendingDecision(threadID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hasPendingLocked(threadID)
}

// HasAnyPendingDecision reports whether any Claude Code session has an unresolved approval or question.
func (r *Router) HasAnyPendingDecision() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending) > 0
}

// ActiveNativeCLICount returns the number of sessions currently locked by a native `claude` CLI terminal.
func (r *Router) ActiveNativeCLICount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	count := 0
	for _, c := range r.chats {
		if c != nil && c.nativeTerminal {
			count++
		}
	}
	return count
}

// IsThreadBusy reports whether threadID currently has an active turn, native terminal,
// or unresolved decision.
func (r *Router) IsThreadBusy(threadID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.chats[threadID]
	if c == nil {
		return false
	}
	return c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(threadID)
}

// NativeCLI stops any warm idle stream-json worker and returns a native `claude`
// terminal launch descriptor for `modex cli`.
func (r *Router) NativeCLI(ctx context.Context, workspace, threadID string) (map[string]string, error) {
	if !strings.HasPrefix(threadID, prefix) {
		return nil, errors.New("not a Claude Code session")
	}
	ws, err := canonicalPath(workspace)
	if err != nil {
		return nil, err
	}
	path, err := exec.LookPath(r.binary)
	if err != nil {
		return nil, errors.New("Claude Code CLI is unavailable")
	}
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}

	var toClose *Client
	r.mu.Lock()
	c := r.chats[threadID]
	if c == nil || c.Deleted {
		r.mu.Unlock()
		return nil, errors.New("Claude Code session not found")
	}
	if c.Workspace != ws {
		r.mu.Unlock()
		return nil, errors.New("thread outside workspace")
	}
	if c.active != "" || c.starting || r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		return nil, errors.New("wait for the active Claude Code turn and approvals to finish before opening native CLI")
	}
	if c.nativeTerminal {
		r.mu.Unlock()
		return nil, errors.New("Claude Code native terminal is already attached")
	}
	if c.worker != nil {
		toClose = c.worker.client
		c.worker = nil
	}
	c.nativeTerminal = true
	if c.Goal != nil {
		c.Goal.Gen++
	}
	r.startNativeTailLocked(c)
	desc := map[string]string{
		"binary":     path,
		"workspace":  c.Workspace,
		"session_id": c.Native,
		"persisted":  strconv.FormatBool(c.Persisted),
	}
	if c.Model != "" {
		desc["model"] = c.Model
	}
	if c.Effort != "" {
		desc["effort"] = c.Effort
	}
	permMode := r.effectiveClaudePermissionModeLocked(c)
	if permMode != "" {
		desc["permission_mode"] = permMode
	}
	r.mu.Unlock()

	if toClose != nil {
		toClose.Close()
	}
	return desc, nil
}

// ReleaseNativeCLI releases native CLI ownership and invalidates JSONL cache so
// desktop terminal messages sync back immediately on the next threads/read.
func (r *Router) ReleaseNativeCLI(workspace, threadID string) {
	pdir := r.resolveProjectsDir()
	r.mu.Lock()
	c := r.chats[threadID]
	if c == nil {
		r.discoveryAt = time.Time{}
		r.mu.Unlock()
		return
	}
	ws := c.Workspace
	sid := c.Native
	c.nativeTerminal = false
	r.stopNativeTailLocked(c)
	c.transcriptSize = 0
	c.transcriptMod = time.Time{}
	r.discoveryAt = time.Time{}
	r.mu.Unlock()

	if cand := safeCandidateJSONL(pdir, ws, sid); cand != "" {
		r.mu.Lock()
		if r.chats[threadID] == c && !c.Deleted {
			c.transcriptPath = cand
			if !c.Persisted {
				c.Persisted = true
				_ = r.saveLocked()
			}
		}
		r.mu.Unlock()
	}
}

// ReleaseNativeCLIs releases all native CLI locks on disconnect.
func (r *Router) ReleaseNativeCLIs() {
	pdir := r.resolveProjectsDir()
	type releasedEntry struct {
		id  string
		c   *chat
		ws  string
		sid string
	}
	var released []releasedEntry
	r.mu.Lock()
	for id, c := range r.chats {
		if c.nativeTerminal {
			c.nativeTerminal = false
			r.stopNativeTailLocked(c)
			c.transcriptSize = 0
			c.transcriptMod = time.Time{}
			released = append(released, releasedEntry{id: id, c: c, ws: c.Workspace, sid: c.Native})
		}
	}
	r.discoveryAt = time.Time{}
	r.mu.Unlock()

	var found []struct {
		entry releasedEntry
		path  string
	}
	for _, e := range released {
		if cand := safeCandidateJSONL(pdir, e.ws, e.sid); cand != "" {
			found = append(found, struct {
				entry releasedEntry
				path  string
			}{entry: e, path: cand})
		}
	}
	if len(found) == 0 {
		return
	}
	r.mu.Lock()
	dirty := false
	for _, f := range found {
		if r.chats[f.entry.id] == f.entry.c && !f.entry.c.Deleted {
			f.entry.c.transcriptPath = f.path
			if !f.entry.c.Persisted {
				f.entry.c.Persisted = true
				dirty = true
			}
		}
	}
	if dirty {
		_ = r.saveLocked()
	}
	r.mu.Unlock()
}

func (r *Router) effectiveClaudePermissionModeLocked(c *chat) string {
	if c.Mode == "plan" {
		return "plan"
	}
	if m, ok := profileToClaudePermissionMode(c.PermissionProfile); ok {
		return m
	}
	return "default"
}

// Handle routes all Modex protocol commands targeting Claude Code (`cc:` or `agent: "claude"`).
func (r *Router) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	var p map[string]json.RawMessage
	if len(cmd.Params) > 0 && json.Unmarshal(cmd.Params, &p) != nil {
		return nil, false, nil
	}
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}

	if cmd.Method == "client/attached" {
		r.replayPendingDecisions(emit)
		return nil, false, nil
	}

	if cmd.Method == "decision/respond" {
		id := str("decision_id")
		if !strings.HasPrefix(id, decisionPrefix) {
			return nil, false, nil
		}
		return r.handleDecisionRespond(id, p["result"])
	}

	if cmd.Method == "threads/start" {
		if str("agent") != "claude" {
			return nil, false, nil
		}
		return r.handleThreadStart(ctx, p, emit)
	}

	if cmd.Method == "models/list" {
		if str("agent") != "claude" {
			return nil, false, nil
		}
		ws := str("workspace")
		res, err := r.Models(ctx, ws)
		return res, true, err
	}

	threadID := str("thread_id")
	isSubagent := strings.HasPrefix(threadID, subagentPrefix)
	if !strings.HasPrefix(threadID, prefix) && !isSubagent {
		return nil, false, nil
	}

	wsParam := str("workspace")
	if wsParam == "" {
		wsParam = r.workspace
	}
	canonicalWS, err := canonicalPath(wsParam)
	if err != nil {
		return nil, true, errors.New("invalid workspace")
	}
	if isSubagent {
		return r.handleSubagentCommand(ctx, cmd, threadID, canonicalWS, p, emit)
	}

	r.mu.Lock()
	c := r.chats[threadID]
	deleted := c != nil && c.Deleted
	r.mu.Unlock()
	if c == nil {
		// One quick refresh in case an external CLI session was just created on disk.
		_ = r.DiscoverThreads(ctx, canonicalWS, true)
		r.mu.Lock()
		c = r.chats[threadID]
		deleted = c != nil && c.Deleted
		r.mu.Unlock()
	}
	if c == nil || deleted {
		return nil, true, errors.New("Claude Code session not found")
	}
	if c.Workspace != canonicalWS && cmd.Method != "threads/delete" {
		if (cmd.Method == "threads/read" || cmd.Method == "threads/turn_activity") && canonicalPathAllowDeleted(wsParam) == c.Workspace {
			canonicalWS = c.Workspace
		} else {
			return nil, true, errors.New("thread outside workspace")
		}
	}

	switch cmd.Method {
	case "threads/resume":
		r.mu.Lock()
		if emit != nil {
			c.emit = emit
		}
		res := r.sessionMapLocked(c)
		r.mu.Unlock()
		return res, true, nil
	case "threads/read":
		return r.handleThreadRead(ctx, c, p)
	case "threads/turn_activity":
		return r.handleThreadTurnActivity(ctx, c, p)
	case "threads/status":
		return r.handleThreadStatus(ctx, c, p, emit)
	case "threads/mode":
		return r.handleThreadMode(ctx, c, p, emit)
	case "threads/permissions":
		return r.handleThreadPermissions(ctx, c, p, emit)
	case "threads/commands":
		return r.handleThreadCommands(ctx, c, p)
	case "threads/goal/get", "threads/goal/set", "threads/goal/clear":
		return r.handleGoalCommand(ctx, c, cmd.Method, p, emit)
	case "threads/rename", "threads/archive", "threads/unarchive", "threads/fork", "threads/delete":
		return r.handleLifecycle(ctx, c, cmd.Method, p, emit)
	case "turn/start":
		return r.handleTurnStart(ctx, c, p, emit)
	case "turn/interrupt":
		return r.handleTurnInterrupt(ctx, c)
	case "turn/steer":
		return r.handleTurnSteer(ctx, c, p, emit)
	default:
		return nil, true, errors.New("unsupported Claude Code command")
	}
}

func (r *Router) replayPendingDecisions(emit func(string, json.RawMessage)) {
	if emit == nil {
		return
	}
	r.mu.Lock()
	events := make([]map[string]any, 0, len(r.pending))
	for _, p := range r.pending {
		if c := r.chats[p.threadID]; c != nil {
			c.emit = emit
		}
		events = append(events, p.event)
	}
	r.mu.Unlock()
	for _, ev := range events {
		emitEvent(emit, "decision/required", ev)
	}
}

func emitEvent(emit func(string, json.RawMessage), method string, payload any) {
	if emit == nil {
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return
	}
	emit(method, raw)
}
