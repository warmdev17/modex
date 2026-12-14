package claude

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
	"github.com/warmdev/modex/internal/hoststate"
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
	nativeTerminal bool
	starting        bool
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
	transcriptPath string
	transcriptSize int64
	transcriptMod  time.Time
	emit           func(string, json.RawMessage)
	worker         *workerState
	tailCancel     context.CancelFunc
}

type readinessCacheEntry struct {
	at    time.Time
	entry map[string]any
}

type initCacheEntry struct {
	at   time.Time
	info InitInfo
}

// DiscoveredProject represents a workspace discovered from ~/.claude/projects.
type DiscoveredProject struct {
	Path      string
	UpdatedAt int64
}

// Router manages Claude Code sessions, direct JSONL discovery/history, and
// persistent per-active-session bidirectional stream-json workers.
type Router struct {
	ctx       context.Context
	cancel    context.CancelFunc
	binary    string
	workspace string
	stateDir  string

	mu              sync.Mutex
	closing         bool
	chats           map[string]*chat
	metas           map[string]sessionMeta
	pending         map[string]pendingDecision
	projectsDir     string
	projectsDirSet  bool
	configDir       string
	readinessEpoch  uint64
	sshConn         string
	coordinator     *execution.Coordinator
	discoveryTTL    time.Duration
	discoveryAt     time.Time
	readinessTTL    time.Duration
	readinessCache  map[string]readinessCacheEntry
	modelsTTL       time.Duration
	initCache       map[string]initCacheEntry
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

// InvalidateReadinessCache clears cached readiness status (for instance after
// signing in or switching Claude profiles).
func (r *Router) InvalidateReadinessCache() {
	r.mu.Lock()
	r.readinessEpoch++
	r.readinessCache = map[string]readinessCacheEntry{}
	r.mu.Unlock()
}

// SetConfigDir switches the isolated CLAUDE_CONFIG_DIR used for subsequent
// readiness checks, transcript discovery, and spawned sessions, refusing if any
// Claude turn, pending decision, background subagent, or attached native CLI is active.
func (r *Router) SetConfigDir(dir string) error {
	r.mu.Lock()
	if len(r.pending) > 0 {
		r.mu.Unlock()
		return errors.New("resolve pending Claude Code approvals or questions before switching account")
	}
	var toClose []*Client
	for _, c := range r.chats {
		if c.nativeTerminal {
			r.mu.Unlock()
			return errors.New("close attached Claude Code terminal views before switching account")
		}
		if c.active != "" || c.starting || c.waitingSubagents || r.hasRunningBackgroundSubagentLocked(c) {
			r.mu.Unlock()
			return errors.New("cannot switch Claude Code account while a turn is running")
		}
	}
	for _, c := range r.chats {
		if c.worker != nil {
			toClose = append(toClose, c.worker.client)
			c.worker = nil
		}
	}
	r.configDir = dir
	r.readinessEpoch++
	r.projectsDir = ""
	r.projectsDirSet = false
	r.discoveryAt = time.Time{}
	r.readinessCache = map[string]readinessCacheEntry{}
	r.initCache = map[string]initCacheEntry{}
	r.mu.Unlock()

	for _, w := range toClose {
		w.Close()
	}
	return nil
}

func (r *Router) resolveProjectsDir() string {
	r.mu.Lock()
	cfgDir := r.configDir
	if r.projectsDirSet || r.projectsDir != "" {
		dir := r.projectsDir
		r.mu.Unlock()
		return dir
	}
	r.mu.Unlock()

	if cfgDir != "" {
		return filepath.Join(cfgDir, "projects")
	}
	if cfg := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); cfg != "" {
		return filepath.Join(cfg, "projects")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return filepath.Join(home, ".claude", "projects")
	}
	return ""
}

// Readiness checks whether Claude Code CLI is installed and authenticated via
// `claude auth status`, never reporting an unauthenticated binary as ready.
func (r *Router) Readiness(ctx context.Context, workspace string) map[string]any {
	r.mu.Lock()
	ttl := r.readinessTTL
	binary := r.binary
	epoch := r.readinessEpoch
	if ttl > 0 {
		if cached, ok := r.readinessCache[workspace]; ok && time.Since(cached.at) < ttl {
			entry := cloneMap(cached.entry)
			r.mu.Unlock()
			return entry
		}
	}
	r.mu.Unlock()

	result := map[string]any{
		"id":    "claude",
		"label": "Claude Code",
		"ready": false,
	}
	path, err := exec.LookPath(binary)
	if err != nil {
		result["reason"] = "Install Claude Code CLI (claude) and sign in with 'claude auth login' or ANTHROPIC_API_KEY."
		r.cacheReadiness(workspace, epoch, result)
		return result
	}

	pctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pctx, path, "auth", "status")
	if workspace != "" {
		if st, serr := os.Stat(workspace); serr == nil && st.IsDir() {
			cmd.Dir = workspace
		}
	}
	cmd.Env = r.childEnvironment()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &limitedBuf{dst: &stdout, remaining: 64 * 1024}
	cmd.Stderr = &limitedBuf{dst: &stderr, remaining: 4096}
	runErr := cmd.Run()
	if ctx.Err() != nil {
		result["reason"] = "Claude Code readiness check cancelled."
		return result
	}
	var auth authStatusPayload
	if json.Unmarshal(bytes.TrimSpace(stdout.Bytes()), &auth) == nil {
		if auth.ProjectsDirectory != "" {
			r.mu.Lock()
			if !r.projectsDirSet && r.readinessEpoch == epoch {
				r.projectsDir = auth.ProjectsDirectory
			}
			r.mu.Unlock()
		}
		if auth.LoggedIn {
			result["ready"] = true
			r.cacheReadiness(workspace, epoch, result)
			return result
		}
		result["reason"] = "Sign in to Claude Code on the host ('claude auth login' or configure ANTHROPIC_API_KEY)."
		r.cacheReadiness(workspace, epoch, result)
		return result
	}
	if runErr != nil {
		result["reason"] = "Claude Code authentication check failed; run 'claude auth status' on the host."
	} else {
		result["reason"] = "Sign in to Claude Code on the host ('claude auth login' or configure ANTHROPIC_API_KEY)."
	}
	r.cacheReadiness(workspace, epoch, result)
	return result
}

func (r *Router) cacheReadiness(workspace string, epoch uint64, entry map[string]any) {
	r.mu.Lock()
	if r.readinessTTL > 0 && !r.closing && r.readinessEpoch == epoch {
		r.readinessCache[workspace] = readinessCacheEntry{at: time.Now(), entry: cloneMap(entry)}
	}
	r.mu.Unlock()
}

func cloneMap(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

type limitedBuf struct {
	dst       *bytes.Buffer
	remaining int
}

func (w *limitedBuf) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		if w.remaining > 0 {
			_, _ = w.dst.Write(p[:w.remaining])
			w.remaining = 0
		}
		return len(p), nil
	}
	w.remaining -= len(p)
	return w.dst.Write(p)
}

// PrepareThreadDiscovery returns a bounded discovery closure for host background slots.
func (r *Router) PrepareThreadDiscovery() func(context.Context, string, bool) error {
	return r.DiscoverThreads
}

// DiscoverThreads scans ~/.claude/projects/*/*.jsonl incrementally and reconciles
// discovered sessions with Modex's local claude_chats.json metadata.
func (r *Router) DiscoverThreads(ctx context.Context, workspace string, all bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	r.mu.Lock()
	epoch := r.readinessEpoch
	if r.discoveryTTL > 0 && !r.discoveryAt.IsZero() && time.Since(r.discoveryAt) < r.discoveryTTL {
		r.mu.Unlock()
		return nil
	}
	prevMetas := make(map[string]sessionMeta, len(r.metas))
	for k, v := range r.metas {
		prevMetas[k] = v
	}
	r.mu.Unlock()

	projectsDir := r.resolveProjectsDir()
	scanned := scanProjectsDir(projectsDir, prevMetas)

	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closing || r.readinessEpoch != epoch {
		return nil
	}
	r.metas = scanned
	r.discoveryAt = time.Now()
	dirty := false
	for sid, meta := range scanned {
		id := prefix + sid
		c, exists := r.chats[id]
		if exists {
			if c.Deleted {
				continue
			}
			c.transcriptPath = meta.Path
			c.Persisted = true
			if !c.CustomName && meta.Title != "" && c.Name == "" {
				c.Name = meta.Title
				dirty = true
			}
			if c.Model == "" && meta.Model != "" {
				c.Model = meta.Model
			}
			if c.Effort == "" && meta.Effort != "" {
				c.Effort = meta.Effort
			}
			if meta.UpdatedAt > c.UpdatedAt {
				c.UpdatedAt = meta.UpdatedAt
			}
			if c.CreatedAt == 0 && meta.CreatedAt > 0 {
				c.CreatedAt = meta.CreatedAt
			}
			if c.usage == nil && meta.TokenUsage != nil {
				setUsageFromHistoryLocked(c, meta.TokenUsage)
			}
			continue
		}
		profile, mode := claudePermissionModeToProfileAndMode(meta.PermissionMode)
		c = &chat{
			chatRecord: chatRecord{
				ID:                id,
				Native:            sid,
				Workspace:         meta.Workspace,
				Model:             meta.Model,
				Effort:            meta.Effort,
				Mode:              mode,
				PermissionProfile: profile,
				Name:              meta.Title,
				Persisted:         true,
				CreatedAt:         meta.CreatedAt,
				UpdatedAt:         meta.UpdatedAt,
			},
			transcriptPath: meta.Path,
		}
		if meta.TokenUsage != nil {
			setUsageFromHistoryLocked(c, meta.TokenUsage)
		}
		r.chats[id] = c
	}
	if dirty {
		_ = r.saveLocked()
	}
	return nil
}

// DiscoverProjects returns unique workspaces seen in ~/.claude/projects for Modex's
// read-only external project overlay.
func (r *Router) DiscoverProjects(ctx context.Context) ([]DiscoveredProject, error) {
	_ = r.DiscoverThreads(ctx, r.workspace, true)
	r.mu.Lock()
	metas := make(map[string]sessionMeta, len(r.metas))
	for k, v := range r.metas {
		metas[k] = v
	}
	r.mu.Unlock()

	sorted := sortedProjectPaths(metas)
	out := make([]DiscoveredProject, 0, len(sorted))
	for _, p := range sorted {
		if st, err := os.Stat(p.Path); err != nil || !st.IsDir() {
			continue
		}
		out = append(out, DiscoveredProject{Path: p.Path, UpdatedAt: p.UpdatedAt})
	}
	return out, nil
}

// Threads returns cached non-archived Claude Code threads in the wire format
// expected by agentChatPageWithWarning.
func (r *Router) Threads() []map[string]any {
	return r.ThreadsFiltered(false)
}

// ThreadsFiltered returns cached Claude Code threads filtered by archived state.
func (r *Router) ThreadsFiltered(archived bool) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	list := make([]*chat, 0, len(r.chats))
	for _, c := range r.chats {
		if c.Deleted || c.Archived != archived {
			continue
		}
		list = append(list, c)
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].ID < list[j].ID
	})
	out := make([]map[string]any, 0, len(list))
	for _, c := range list {
		out = append(out, r.threadMapLocked(c))
	}
	return out
}

func (r *Router) threadMapLocked(c *chat) map[string]any {
	name := strings.TrimSpace(c.Name)
	preview := name
	if preview == "" {
		preview = "New Claude Code chat"
	}
	statusType := "idle"
	if c.active != "" {
		statusType = "active"
	}
	m := map[string]any{
		"id":         c.ID,
		"agent":      "claude",
		"cwd":        c.Workspace,
		"name":       name,
		"preview":    preview,
		"archived":   c.Archived,
		"created_at": c.CreatedAt,
		"updated_at": c.UpdatedAt,
		"status":     map[string]any{"type": statusType},
	}
	if c.Project != "" {
		m["project_id"] = c.Project
	}
	if c.Projectless {
		m["projectless"] = true
	}
	return m
}

func (r *Router) sessionMapLocked(c *chat) map[string]any {
	sandbox, approvalPolicy, reviewer := profileMetadata(c.PermissionProfile)
	mode := c.Mode
	if mode == "" {
		mode = "default"
	}
	return map[string]any{
		"thread":             r.threadMapLocked(c),
		"model":              c.Model,
		"effort":             c.Effort,
		"collaboration_mode": mode,
		"sandbox":            sandbox,
		"approval_policy":    approvalPolicy,
		"approvals_reviewer": reviewer,
		"permission_profile": c.PermissionProfile,
	}
}

func (r *Router) threadSettingsEventLocked(c *chat) map[string]any {
	sandbox, approvalPolicy, reviewer := profileMetadata(c.PermissionProfile)
	mode := c.Mode
	if mode == "" {
		mode = "default"
	}
	settings := map[string]any{
		"collaborationMode": map[string]string{"mode": mode},
		"approvalPolicy":    approvalPolicy,
		"approvalsReviewer": reviewer,
		"sandboxPolicy":     map[string]string{"type": sandbox},
	}
	if c.PermissionProfile != "" {
		settings["activePermissionProfile"] = map[string]string{"id": c.PermissionProfile}
	}
	if c.Model != "" {
		settings["model"] = c.Model
	}
	if c.Effort != "" {
		settings["effort"] = c.Effort
	} else {
		settings["effort"] = nil
	}
	return map[string]any{
		"threadId":       c.ID,
		"threadSettings": settings,
	}
}

// Models returns the live model + effort catalog reported by Claude Code's
// `initialize` handshake (cached per workspace with static fallback).
func (r *Router) Models(ctx context.Context, workspace string) (any, error) {
	info, err := r.getInitInfo(ctx, workspace, false)
	if err != nil {
		return map[string]any{"data": fallbackModels()}, nil
	}
	return projectInitModels(info.Models), nil
}

func (r *Router) getInitInfo(ctx context.Context, workspace string, force bool) (InitInfo, error) {
	if workspace == "" {
		workspace = r.workspace
	}
	if ws, err := canonicalPath(workspace); err == nil {
		workspace = ws
	}
	r.mu.Lock()
	epoch := r.readinessEpoch
	ttl := r.modelsTTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	if !force {
		if cached, ok := r.initCache[workspace]; ok && time.Since(cached.at) < ttl {
			info := cached.info
			r.mu.Unlock()
			return info, nil
		}
		// Reuse any already-warm worker's InitInfo with 0 subprocess cost!
		for _, c := range r.chats {
			if c.worker != nil && c.worker.client != nil && c.worker.client.Alive() {
				info := c.worker.client.Info()
				if len(info.Models) > 0 || len(info.Commands) > 0 {
					r.initCache[workspace] = initCacheEntry{at: time.Now(), info: info}
					r.mu.Unlock()
					return info, nil
				}
			}
		}
	}
	binary := r.binary
	r.mu.Unlock()

	client, err := StartClient(ctx, ClientConfig{
		Binary:         binary,
		Workspace:      workspace,
		Env:            r.childEnvironment(),
		NoPersistence:  true,
		PermissionMode: "default",
		ExtraArgs:      []string{"--strict-mcp-config"},
		InitTimeout:    15 * time.Second,
	})
	if err != nil {
		return InitInfo{}, err
	}
	info := client.Info()
	client.Close()

	r.mu.Lock()
	if !r.closing && r.readinessEpoch == epoch {
		r.initCache[workspace] = initCacheEntry{at: time.Now(), info: info}
	}
	r.mu.Unlock()
	return info, nil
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
		if cmd.Method == "threads/read" && canonicalPathAllowDeleted(wsParam) == c.Workspace {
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

func (r *Router) handleThreadStart(ctx context.Context, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}
	standalone := false
	if raw, ok := p["standalone"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &standalone) != nil {
			return nil, true, errors.New("standalone must be boolean")
		}
	}
	ws := str("workspace")
	projectID := str("project_id")
	if standalone {
		if ws != "" || projectID != "" {
			return nil, true, errors.New("standalone cannot specify workspace or project_id")
		}
		dir, err := hoststate.StandaloneDir()
		if err != nil {
			return nil, true, err
		}
		ws = dir
	} else if ws == "" {
		ws = r.workspace
	}
	canonicalWS, err := canonicalPath(ws)
	if err != nil {
		return nil, true, errors.New("invalid workspace")
	}
	if st, err := os.Stat(canonicalWS); err != nil || !st.IsDir() {
		return nil, true, errors.New("workspace directory does not exist")
	}

	model := strings.TrimSpace(str("model"))
	if !validModelID(model) {
		return nil, true, errors.New("invalid model")
	}
	effort := strings.TrimSpace(str("effort"))
	if !validEffort(effort) {
		return nil, true, errors.New("invalid reasoning effort")
	}
	profile, ok := startPermissionModeToProfile(str("permission_mode"))
	if !ok {
		return nil, true, errors.New("invalid permission mode")
	}

	uuid, err := newUUIDv4()
	if err != nil {
		return nil, true, err
	}
	now := time.Now().Unix()
	c := &chat{
		chatRecord: chatRecord{
			ID:                prefix + uuid,
			Native:            uuid,
			Workspace:         canonicalWS,
			Project:           projectID,
			Projectless:       standalone,
			Model:             model,
			Effort:            effort,
			Mode:              "default",
			PermissionProfile: profile,
			CreatedAt:         now,
			UpdatedAt:         now,
		},
		emit: emit,
	}

	r.mu.Lock()
	r.chats[c.ID] = c
	if err := r.saveLocked(); err != nil {
		delete(r.chats, c.ID)
		r.mu.Unlock()
		return nil, true, err
	}
	res := r.sessionMapLocked(c)
	r.mu.Unlock()
	return res, true, nil
}

func (r *Router) syncTranscriptFromDisk(c *chat) {
	r.mu.Lock()
	if c.active != "" || c.starting {
		r.mu.Unlock()
		return
	}
	path := c.transcriptPath
	ws := c.Workspace
	sid := c.Native
	prevSize := c.transcriptSize
	prevMod := c.transcriptMod
	r.mu.Unlock()

	if path == "" {
		path = safeCandidateJSONL(r.resolveProjectsDir(), ws, sid)
	}
	if path == "" {
		return
	}
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return
	}
	if info.Size() == prevSize && info.ModTime().Equal(prevMod) {
		return
	}
	msgs, subs, usage, model, effort, permMode, err := projectSessionWithSubagents(path, ws, sid)
	if err != nil {
		return
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if c.active != "" || c.starting {
		return
	}
	mergePreservedUserMetadata(c.messages, msgs)
	c.transcriptPath = path
	c.transcriptSize = info.Size()
	c.transcriptMod = info.ModTime()
	c.Persisted = true
	c.messages = msgs
	mergeHistoricalSubagentsLocked(c, subs)
	if usage != nil {
		setUsageFromHistoryLocked(c, usage)
	}
	if c.Model == "" && model != "" {
		c.Model = model
	}
	if c.Effort == "" && effort != "" {
		c.Effort = effort
	}
	if permMode != "" && c.Mode == "" {
		_, mode := claudePermissionModeToProfileAndMode(permMode)
		c.Mode = mode
	}
	if !c.CustomName && c.Name == "" {
		for _, m := range msgs {
			if m.Role == "user" {
				if title := titleFromPrompt(m.Text); title != "" {
					c.Name = title
					break
				}
			}
		}
	}
}

func mergePreservedUserMetadata(prev, next []message) {
	if len(prev) == 0 || len(next) == 0 {
		return
	}
	var prevUsers []message
	for _, m := range prev {
		if m.Role == "user" {
			prevUsers = append(prevUsers, m)
		}
	}
	if len(prevUsers) == 0 {
		return
	}
	pi := 0
	for i := range next {
		if next[i].Role != "user" {
			continue
		}
		targetText := strings.TrimSpace(next[i].Text)
		matchIdx := -1
		for j := pi; j < len(prevUsers); j++ {
			prevText := strings.TrimSpace(prevUsers[j].Text)
			hasAtt := len(prevUsers[j].Attachments) > 0
			filePrefixed := strings.HasPrefix(targetText, "Attached file ") || strings.HasPrefix(targetText, "Attached files on host ")
			if prevText == targetText ||
				(hasAtt && targetText == "") ||
				(hasAtt && filePrefixed && (prevText == "" || strings.HasSuffix(targetText, prevText))) {
				matchIdx = j
				break
			}
		}
		if matchIdx < 0 {
			continue
		}
		matched := prevUsers[matchIdx]
		pi = matchIdx + 1
		if len(next[i].Attachments) == 0 && len(matched.Attachments) > 0 {
			next[i].Attachments = append([]attachmentMeta(nil), matched.Attachments...)
		}
		if next[i].DurationMs == nil && matched.DurationMs != nil {
			d := *matched.DurationMs
			next[i].DurationMs = &d
		}
		if next[i].Notice == nil && matched.Notice != nil {
			n := *matched.Notice
			next[i].Notice = &n
		}
	}
}

func (r *Router) handleThreadRead(ctx context.Context, c *chat, p map[string]json.RawMessage) (any, bool, error) {
	include := false
	if raw, ok := p["include_turns"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &include) != nil {
			return nil, true, errors.New("include_turns must be boolean")
		}
	}
	if !include {
		r.mu.Lock()
		res := map[string]any{"thread": r.threadMapLocked(c)}
		r.mu.Unlock()
		return res, true, nil
	}

	limit := 0
	if raw, ok := p["limit"]; ok {
		if json.Unmarshal(raw, &limit) != nil || limit < 1 || limit > 50 {
			return nil, true, errors.New("history limit must be 1..50")
		}
	} else if _, ok := p["cursor"]; ok {
		return nil, true, errors.New("history cursor requires limit")
	}
	var cursor string
	if raw, ok := p["cursor"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &cursor) != nil {
			return nil, true, errors.New("invalid history cursor")
		}
	}

	r.syncTranscriptFromDisk(c)

	r.mu.Lock()
	defer r.mu.Unlock()
	msgs := make([]message, 0, len(c.messages)+len(c.activeMsgs))
	msgs = append(msgs, c.messages...)
	if c.active != "" && len(c.activeMsgs) > 0 {
		msgs = append(msgs, c.activeMsgs...)
	}

	phase := execution.PhaseIdle
	if c.active != "" {
		phase = execution.PhaseWorking
		if r.hasPendingLocked(c.ID) {
			phase = execution.PhaseWaitingDecision
		} else {
			hasCoordPhase := false
			if r.coordinator != nil {
				if snap, ok := r.coordinator.Snapshot(c.ID); ok && snap.Phase != execution.PhaseIdle {
					phase = snap.Phase
					hasCoordPhase = true
				}
			}
			if !hasCoordPhase && c.waitingSubagents && r.hasRunningBackgroundSubagentLocked(c) {
				phase = execution.PhaseWaitingSubagents
			}
		}
	}

	var revision string
	if limit > 0 {
		h := sha256.New()
		h.Write([]byte("cc-history-v1\x00"))
		if c.active != "" {
			h.Write([]byte("active:1\x00"))
		} else {
			h.Write([]byte("active:0\x00"))
		}
		h.Write([]byte(string(phase)))
		h.Write([]byte{0})
		b, _ := json.Marshal(msgs)
		h.Write(b)
		revision = fmt.Sprintf("%x", h.Sum(nil))
	}

	var activeElapsedMs *int64
	if c.active != "" && !c.turnStartedAt.IsZero() {
		elapsed := time.Since(c.turnStartedAt).Milliseconds()
		if elapsed < 0 {
			elapsed = 0
		}
		activeElapsedMs = &elapsed
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i].Turn == c.active && msgs[i].Role == "user" {
				e := elapsed
				msgs[i].ElapsedMs = &e
				break
			}
		}
	}

	end := len(msgs)
	if cursor != "" {
		n, e := strconv.Atoi(cursor)
		if e != nil || n < 0 || n > end {
			return nil, true, errors.New("invalid history cursor")
		}
		end = n
	}
	start := 0
	if limit > 0 && end > limit {
		start = end - limit
	}
	pageMsgs := cloneMessages(msgs[start:end])
	if cursor == "" && start > 0 {
		if carried := carryOlderAgentActivities(msgs, start); len(carried) > 0 {
			pageMsgs = append(carried, pageMsgs...)
		}
	}
	result := map[string]any{"thread": r.threadMapLocked(c), "messages": pageMsgs}
	execution.AnnotateReadResult(result, c.active != "", c.active, activeElapsedMs, phase)
	if limit > 0 {
		result["history_revision"] = revision
		result["next_cursor"] = nil
		if start > 0 {
			result["next_cursor"] = strconv.Itoa(start)
			if anchor := promptAnchorBefore(msgs, start, limit); anchor != nil {
				result["prompt_anchor"] = anchor
			}
		}
	}
	return result, true, nil
}

func (r *Router) handleThreadStatus(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	force := false
	if raw, ok := p["force_reload"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &force) != nil {
			return nil, true, errors.New("force_reload must be boolean")
		}
	}
	r.syncTranscriptFromDisk(c)

	r.mu.Lock()
	if emit != nil {
		c.emit = emit
	}
	var worker *Client
	if c.worker != nil && c.worker.client != nil && c.worker.client.Alive() && c.active == "" && !c.starting {
		worker = c.worker.client
	}
	staleProbe := force || c.usageProbeAt.IsZero() || time.Since(c.usageProbeAt) >= 30*time.Second
	model := c.Model
	needCtx := c.usage == nil || c.usage.Last.TotalTokens == 0 || force
	r.mu.Unlock()

	var (
		probedRL   *rateLimitsPayload
		probedTU   *tokenUsagePayload
		probedCtx  *tokenUsagePayload
		didProbe   bool
	)
	if worker != nil && staleProbe {
		pctx, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if rawUsage, err := worker.GetUsage(pctx); err == nil {
			probedRL, probedTU = parseUsageControlResponse(rawUsage, model)
			didProbe = true
		}
		if needCtx {
			if rawCtx, err := worker.GetContextUsage(pctx); err == nil {
				probedCtx = parseContextUsageControlResponse(rawCtx, model)
				didProbe = true
			}
		}
	}

	var (
		emitRL    *rateLimitsPayload
		emitUsage *tokenUsagePayload
		activeEm  func(string, json.RawMessage)
	)
	r.mu.Lock()
	if didProbe {
		c.usageProbeAt = time.Now()
		if probedRL != nil {
			c.rateLimits = probedRL
			emitRL = cloneRateLimits(c.rateLimits)
		}
		if probedTU != nil || probedCtx != nil {
			emitUsage = applyThreadStatusProbesLocked(c, probedTU, probedCtx)
		}
	}
	activeEm = c.emit
	res := map[string]any{
		"session":     r.sessionMapLocked(c),
		"token_usage": cloneTokenUsage(c.usage),
		"rate_limits": cloneRateLimits(c.rateLimits),
	}
	r.mu.Unlock()

	if emitUsage != nil {
		emitEvent(activeEm, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": emitUsage})
	}
	if emitRL != nil {
		emitEvent(activeEm, "account/rateLimits/updated", map[string]any{"rateLimits": emitRL})
	}
	return res, true, nil
}

func (r *Router) handleThreadMode(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	var mode, model, effort string
	if raw, ok := p["mode"]; !ok || json.Unmarshal(raw, &mode) != nil || (mode != "plan" && mode != "default") {
		return nil, true, errors.New("invalid mode")
	}
	if raw, ok := p["model"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &model) != nil || !validModelID(model) {
			return nil, true, errors.New("invalid model")
		}
	}
	if raw, ok := p["effort"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &effort) != nil || !validEffort(effort) {
			return nil, true, errors.New("invalid reasoning effort")
		}
	}

	r.mu.Lock()
	if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change mode while a turn or decision is active")
	}
	var worker *Client
	var targetPermMode string
	var needRespawn bool
	if c.worker != nil && c.worker.client.Alive() {
		worker = c.worker.client
		if effort != "" && effort != c.worker.effort {
			needRespawn = true
		}
	}
	if mode == "plan" {
		targetPermMode = "plan"
	} else if m, ok := profileToClaudePermissionMode(c.PermissionProfile); ok {
		targetPermMode = m
	} else {
		targetPermMode = "default"
	}
	r.mu.Unlock()

	if worker != nil && !needRespawn {
		if err := worker.SetPermissionMode(ctx, targetPermMode); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker.permMode = targetPermMode
			c.worker.lastUsed = time.Now()
		}
		r.mu.Unlock()
		if model != "" {
			if err := worker.SetModel(ctx, model); err != nil {
				return nil, true, err
			}
			r.mu.Lock()
			if c.worker != nil && c.worker.client == worker {
				c.worker.model = model
				c.worker.lastUsed = time.Now()
			}
			r.mu.Unlock()
		}
	} else if worker != nil && needRespawn {
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker = nil
		}
		r.mu.Unlock()
		worker.Close()
	}

	r.mu.Lock()
	if c.Deleted || c.active != "" || c.starting || c.nativeTerminal {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change mode while a turn or decision is active")
	}
	c.Mode = mode
	if model != "" {
		c.Model = model
	}
	if effort != "" {
		c.Effort = effort
	}
	if err := r.saveLocked(); err != nil {
		r.mu.Unlock()
		return nil, true, err
	}
	sess := r.sessionMapLocked(c)
	settingsEvent := r.threadSettingsEventLocked(c)
	r.mu.Unlock()
	if emit != nil {
		emitEvent(emit, "thread/settings/updated", settingsEvent)
	}
	return sess, true, nil
}

func (r *Router) handleThreadPermissions(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	var selected string
	if raw, ok := p["profile"]; ok && string(raw) != "null" {
		if json.Unmarshal(raw, &selected) != nil {
			return nil, true, errors.New("invalid permission profile")
		}
	}
	if selected == "" {
		return map[string]any{"profiles": builtinPermissionProfiles()}, true, nil
	}
	targetMode, ok := profileToClaudePermissionMode(selected)
	if !ok {
		return nil, true, errors.New("permission profile unavailable")
	}

	r.mu.Lock()
	if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change permissions while a turn or decision is active")
	}
	var worker *Client
	var needRespawn bool
	if c.worker != nil && c.worker.client.Alive() {
		worker = c.worker.client
		// Switching into bypassPermissions requires --allow-dangerously-skip-permissions at spawn.
		if targetMode == "bypassPermissions" && !c.worker.allowBypass {
			needRespawn = true
		}
	}
	applyLiveMode := c.Mode != "plan"
	r.mu.Unlock()

	if worker != nil && needRespawn {
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker = nil
		}
		r.mu.Unlock()
		worker.Close()
	} else if worker != nil && applyLiveMode {
		if err := worker.SetPermissionMode(ctx, targetMode); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker.permMode = targetMode
			c.worker.lastUsed = time.Now()
		}
		r.mu.Unlock()
	}

	r.mu.Lock()
	if c.Deleted || c.active != "" || c.starting || c.nativeTerminal {
		r.mu.Unlock()
		return nil, true, errors.New("cannot change permissions while a turn or decision is active")
	}
	c.PermissionProfile = selected
	if err := r.saveLocked(); err != nil {
		r.mu.Unlock()
		return nil, true, err
	}
	sess := r.sessionMapLocked(c)
	settingsEvent := r.threadSettingsEventLocked(c)
	r.mu.Unlock()
	if emit != nil {
		emitEvent(emit, "thread/settings/updated", settingsEvent)
	}
	return sess, true, nil
}

func (r *Router) handleThreadCommands(ctx context.Context, c *chat, p map[string]json.RawMessage) (any, bool, error) {
	for k := range p {
		if k != "thread_id" && k != "workspace" {
			return nil, true, errors.New("unknown Claude Code command catalog parameter")
		}
	}
	info, err := r.getInitInfo(ctx, c.Workspace, false)
	if err != nil {
		return map[string]any{"thread_id": c.ID, "available": false, "commands": []commandCatalogEntry{}}, true, nil
	}
	entries := projectInitCommands(info.Commands)
	return map[string]any{"thread_id": c.ID, "available": true, "commands": entries}, true, nil
}

func (r *Router) handleLifecycle(ctx context.Context, c *chat, method string, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	switch method {
	case "threads/rename":
		var name string
		if raw, ok := p["name"]; !ok || json.Unmarshal(raw, &name) != nil {
			return nil, true, errors.New("invalid thread name")
		}
		name = strings.TrimSpace(name)
		if name == "" || len(name) > 200 || strings.ContainsAny(name, "\r\n\x00") {
			return nil, true, errors.New("invalid thread name")
		}
		r.mu.Lock()
		c.Name = name
		c.CustomName = true
		c.UpdatedAt = time.Now().Unix()
		if err := r.saveLocked(); err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
		res := map[string]any{"thread": r.threadMapLocked(c)}
		r.mu.Unlock()
		if emit != nil {
			emitEvent(emit, "thread/name/updated", map[string]any{"threadId": c.ID, "threadName": name})
		}
		return res, true, nil

	case "threads/archive", "threads/unarchive":
		archived := method == "threads/archive"
		r.mu.Lock()
		if archived && (c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID)) {
			r.mu.Unlock()
			return nil, true, errors.New("cannot archive an active Claude Code session")
		}
		c.Archived = archived
		c.UpdatedAt = time.Now().Unix()
		if err := r.saveLocked(); err != nil {
			r.mu.Unlock()
			return nil, true, err
		}
		res := map[string]any{"thread": r.threadMapLocked(c)}
		r.mu.Unlock()
		return res, true, nil

	case "threads/fork":
		r.mu.Lock()
		if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
			r.mu.Unlock()
			return nil, true, errors.New("cannot fork an active Claude Code session")
		}
		srcPath := c.transcriptPath
		srcNative := c.Native
		ws := c.Workspace
		orig := c.chatRecord
		r.mu.Unlock()

		if srcPath == "" {
			srcPath = safeCandidateJSONL(r.resolveProjectsDir(), ws, srcNative)
		}
		newID, err := newUUIDv4()
		if err != nil {
			return nil, true, err
		}
		dstPath := ""
		persisted := false
		if srcPath != "" {
			dstPath = filepath.Join(filepath.Dir(srcPath), newID+".jsonl")
			if err := copySessionJSONL(srcPath, dstPath, srcNative, newID); err != nil {
				return nil, true, err
			}
			persisted = true
		}
		now := time.Now().Unix()
		forkName := strings.TrimSpace(orig.Name)
		if forkName != "" {
			forkName = forkName + " (fork)"
		}
		forked := &chat{
			chatRecord: chatRecord{
				ID:                prefix + newID,
				Native:            newID,
				Workspace:         ws,
				Project:           orig.Project,
				Projectless:       orig.Projectless,
				Model:             orig.Model,
				Effort:            orig.Effort,
				Mode:              orig.Mode,
				PermissionProfile: orig.PermissionProfile,
				Name:              forkName,
				CustomName:        forkName != "",
				Persisted:         persisted,
				CreatedAt:         now,
				UpdatedAt:         now,
			},
			transcriptPath: dstPath,
			emit:           emit,
		}
		r.mu.Lock()
		r.chats[forked.ID] = forked
		if err := r.saveLocked(); err != nil {
			delete(r.chats, forked.ID)
			r.mu.Unlock()
			if dstPath != "" {
				_ = os.Remove(dstPath)
			}
			return nil, true, err
		}
		res := r.sessionMapLocked(forked)
		r.mu.Unlock()
		return res, true, nil

	case "threads/delete":
		var confirm bool
		if raw, ok := p["confirm"]; !ok || json.Unmarshal(raw, &confirm) != nil || !confirm {
			return nil, true, errors.New("delete requires explicit confirmation")
		}
		var toClose *Client
		r.mu.Lock()
		if c.active != "" || c.starting || c.nativeTerminal || r.hasPendingLocked(c.ID) {
			r.mu.Unlock()
			return nil, true, errors.New("cannot delete an active Claude Code session")
		}
		if c.worker != nil {
			toClose = c.worker.client
			c.worker = nil
		}
		path := c.transcriptPath
		ws := c.Workspace
		native := c.Native
		c.Deleted = true
		r.stopNativeTailLocked(c)
		if c.Goal != nil {
			c.Goal.Gen++
			c.Goal = nil
		}
		c.messages = nil
		delete(r.metas, native)
		if err := r.saveLocked(); err != nil {
			c.Deleted = false
			r.mu.Unlock()
			return nil, true, err
		}
		r.mu.Unlock()

		if toClose != nil {
			toClose.Close()
		}
		if path == "" {
			path = safeCandidateJSONL(r.resolveProjectsDir(), ws, native)
		}
		if path != "" {
			if dirInfo, derr := os.Lstat(filepath.Dir(path)); derr == nil && dirInfo.IsDir() && dirInfo.Mode()&os.ModeSymlink == 0 {
				if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
					_ = os.Remove(path)
				}
			}
		}
		return map[string]any{"deleted": true, "thread_id": c.ID}, true, nil
	}
	return nil, true, errors.New("unsupported lifecycle method")
}

func (r *Router) ensureWorker(ctx context.Context, c *chat, desiredModel, desiredEffort string) (*Client, error) {
	r.mu.Lock()
	if r.closing || c.Deleted || c.nativeTerminal {
		r.mu.Unlock()
		return nil, errors.New("Claude Code session is unavailable")
	}
	targetPerm := r.effectiveClaudePermissionModeLocked(c)
	wantBypass := targetPerm == "bypassPermissions"
	if desiredModel == "" {
		desiredModel = c.Model
	}
	if desiredEffort == "" {
		desiredEffort = c.Effort
	}
	var existing *workerState
	if c.worker != nil && c.worker.client != nil && c.worker.client.Alive() {
		existing = c.worker
	} else {
		c.worker = nil
	}
	var staleToClose *Client
	needSpawn := existing == nil
	if existing != nil {
		if (desiredEffort != "" && desiredEffort != existing.effort) || (wantBypass && !existing.allowBypass) {
			staleToClose = existing.client
			c.worker = nil
			needSpawn = true
		}
	}
	binary := r.binary
	ws := c.Workspace
	sid := c.Native
	resume := c.Persisted
	r.mu.Unlock()

	if staleToClose != nil {
		staleToClose.Close()
	}

	if !needSpawn {
		if desiredModel != "" && desiredModel != existing.model {
			if err := existing.client.SetModel(ctx, desiredModel); err != nil {
				return nil, err
			}
			r.mu.Lock()
			if c.worker == existing {
				existing.model = desiredModel
				existing.lastUsed = time.Now()
			}
			r.mu.Unlock()
		}
		if targetPerm != existing.permMode {
			if err := existing.client.SetPermissionMode(ctx, targetPerm); err != nil {
				return nil, err
			}
			r.mu.Lock()
			if c.worker == existing {
				existing.permMode = targetPerm
				existing.lastUsed = time.Now()
			}
			r.mu.Unlock()
		}
		r.mu.Lock()
		if r.closing || c.Deleted || c.nativeTerminal || c.worker != existing || !existing.client.Alive() {
			r.mu.Unlock()
			return nil, errors.New("Claude Code worker became unavailable")
		}
		existing.lastUsed = time.Now()
		r.mu.Unlock()
		return existing.client, nil
	}

	spawnCtx, cancelSpawn := context.WithCancel(ctx)
	stopRouterCancel := context.AfterFunc(r.ctx, cancelSpawn)
	defer func() {
		stopRouterCancel()
		cancelSpawn()
	}()

	client, err := StartClient(spawnCtx, ClientConfig{
		Binary:         binary,
		Workspace:      ws,
		Env:            r.childEnvironment(),
		SessionID:      sid,
		Resume:         resume,
		Model:          desiredModel,
		Effort:         desiredEffort,
		PermissionMode: targetPerm,
		AllowBypass:    wantBypass,
		OnStreamEvent: func(cl *Client, raw json.RawMessage) {
			r.onStreamEvent(c, cl, raw)
		},
		OnAssistant: func(cl *Client, raw json.RawMessage) {
			r.onAssistant(c, cl, raw)
		},
		OnUser: func(cl *Client, raw json.RawMessage) {
			r.onUser(c, cl, raw)
		},
		OnSystem: func(cl *Client, _ string, raw json.RawMessage) {
			r.handleSystemEvent(c, cl, raw)
		},
		OnResult: func(cl *Client, res resultEnvelope) {
			r.onResult(c, cl, res)
		},
		OnControlRequest: func(cl *Client, req CanUseToolRequest) {
			r.onControlRequest(c, cl, req)
		},
		OnExit: func(cl *Client, exitErr error) {
			r.onWorkerExit(c, cl, exitErr)
		},
	})
	if err != nil {
		return nil, err
	}
	info := client.Info()

	r.mu.Lock()
	if r.closing || c.Deleted || c.nativeTerminal || c.worker != nil {
		r.mu.Unlock()
		client.Close()
		return nil, errors.New("Claude Code session became unavailable while starting worker")
	}
	c.worker = &workerState{
		client:      client,
		lastUsed:    time.Now(),
		model:       desiredModel,
		effort:      desiredEffort,
		permMode:    targetPerm,
		allowBypass: wantBypass,
	}
	if len(info.Models) > 0 || len(info.Commands) > 0 {
		r.initCache[ws] = initCacheEntry{at: time.Now(), info: info}
	}
	r.mu.Unlock()
	r.evictIdleWorkers()
	return client, nil
}

func (r *Router) handleTurnStart(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	return r.startTurn(ctx, c, p, emit, false, 0)
}

func (r *Router) startTurn(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage), isGoalAuto bool, expectedGoalGen uint64) (any, bool, error) {
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}
	text := str("text")
	if len(text) > 1024*1024 {
		return nil, true, errors.New("invalid text prompt")
	}
	model := strings.TrimSpace(str("model"))
	if !validModelID(model) {
		return nil, true, errors.New("invalid model")
	}
	effort := strings.TrimSpace(str("effort"))
	if !validEffort(effort) {
		return nil, true, errors.New("invalid reasoning effort")
	}

	blocks, attachments, err := prepareUserContent(text, p["attachments"])
	if err != nil {
		return nil, true, err
	}

	r.syncTranscriptFromDisk(c)

	turnTok, err := newToken()
	if err != nil {
		return nil, true, err
	}
	turnID := "cc-turn-" + turnTok

	r.mu.Lock()
	if r.closing {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code router is shutting down")
	}
	if c.Deleted {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code session not found")
	}
	if isGoalAuto && (c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen) {
		r.mu.Unlock()
		return nil, true, goal.ErrSuperseded
	}
	if c.active != "" || c.starting {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("a Claude Code turn is already running")
	}
	if c.nativeTerminal {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code native terminal is attached; close it to send messages here")
	}
	if r.hasPendingLocked(c.ID) {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("resolve pending approvals before sending a new prompt")
	}
	c.starting = true
	coord := r.coordinator
	ws := c.Workspace
	r.mu.Unlock()

	committed := false
	beforeStarted := false
	var beforeEv execution.TurnEvent
	defer func() {
		if !committed {
			r.mu.Lock()
			c.starting = false
			r.mu.Unlock()
			if beforeStarted && coord != nil {
				coord.CancelBeforeStart(beforeEv)
			}
		}
	}()

	if coord != nil {
		beforeEv = execution.TurnEvent{
			ThreadID:  c.ID,
			Runtime:   "claude",
			TurnID:    turnID,
			Workspace: ws,
			Summary:   titleFromPrompt(text),
		}
		if err := coord.CheckAndBeforeStart(ctx, beforeEv); err != nil {
			return nil, true, err
		}
		beforeStarted = true
	}

	client, err := r.ensureWorker(ctx, c, model, effort)
	if err != nil {
		return nil, true, err
	}

	now := time.Now()
	nowMs := now.UnixMilli()
	userItemID := turnID + ":user"
	userMsg := message{
		ID:          userItemID,
		Role:        "user",
		Text:        text,
		Turn:        turnID,
		Status:      "inProgress",
		StartedAtMs: &nowMs,
		Attachments: attachments,
	}

	r.mu.Lock()
	if r.closing || c.Deleted || c.nativeTerminal || c.active != "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		if isGoalAuto {
			return nil, true, goal.ErrSuperseded
		}
		return nil, true, errors.New("Claude Code session became unavailable before turn start")
	}
	if isGoalAuto && (c.Goal == nil || c.Goal.Status != "active" || c.Goal.Gen != expectedGoalGen) {
		r.mu.Unlock()
		return nil, true, goal.ErrSuperseded
	}
	if emit != nil {
		c.emit = emit
	}
	if model != "" {
		c.Model = model
	}
	if effort != "" {
		c.Effort = effort
	}
	if !c.CustomName && c.Name == "" {
		if title := titleFromPrompt(text); title != "" {
			c.Name = title
		}
	}
	c.starting = false
	committed = true
	r.cancelWakeupGraceLocked(c)
	c.active = turnID
	c.interruptedTurn = ""
	c.waitingSubagents = false
	c.pendingBgWakeup = false
	c.liveBgTasks = nil
	c.turnStartedAt = now
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	if isGoalAuto {
		c.Goal.AutoTurns++
	} else if c.Goal != nil && c.Goal.Status == "active" {
		c.Goal.AutoTurns = 0
		c.Goal.Gen++
	}
	c.activeMsgs = []message{userMsg}
	c.streamBlocks = make(map[int]*streamBlock)
	c.toolMsgIdx = make(map[string]int)
	c.streamedTools = make(map[string]bool)
	c.streamedText = false
	c.streamedThink = false
	c.UpdatedAt = now.Unix()
	activeEmit := c.emit
	if coord != nil {
		coord.StartInWorkspace(c.ID, "claude", turnID, ws, now)
	}
	r.mu.Unlock()

	emitEvent(activeEmit, "turn/started", map[string]any{
		"threadId": c.ID,
		"turn":     map[string]any{"id": turnID, "status": "inProgress", "startedAtMs": nowMs},
	})
	emitEvent(activeEmit, "item/completed", map[string]any{
		"threadId": c.ID,
		"turnId":   turnID,
		"item": map[string]any{
			"id":          userItemID,
			"type":        "userMessage",
			"content":     []map[string]any{{"type": "text", "text": text}},
			"attachments": attachments,
		},
	})

	if err := client.SendUserMessage(blocks); err != nil {
		var notifyHook func()
		cleared := false
		r.mu.Lock()
		if c.active == turnID {
			c.active = ""
			c.activeMsgs = nil
			c.streamBlocks = nil
			c.toolMsgIdx = nil
			c.streamedTools = nil
			cleared = true
			if coord != nil {
				_, _, notifyHook = coord.CompleteDetached(c.ID, turnID, "failed")
			}
		}
		r.mu.Unlock()
		if cleared {
			emitEvent(activeEmit, "turn/completed", map[string]any{
				"threadId": c.ID,
				"turn":     map[string]any{"id": turnID, "status": "failed"},
			})
			if notifyHook != nil {
				notifyHook()
			}
		}
		return nil, true, err
	}

	r.mu.Lock()
	c.Persisted = true
	_ = r.saveLocked()
	r.mu.Unlock()
	return map[string]any{"turn": map[string]any{"id": turnID, "status": "inProgress"}}, true, nil
}

func (r *Router) handleTurnInterrupt(ctx context.Context, c *chat) (any, bool, error) {
	r.mu.Lock()
	if c.active == "" {
		r.mu.Unlock()
		return nil, true, errors.New("turn is no longer active")
	}
	turnID := c.active
	wasWaiting := c.waitingSubagents
	c.interruptedTurn = turnID
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	c.pendingBgWakeup = false
	r.cancelWakeupGraceLocked(c)
	var worker *Client
	if c.worker != nil {
		worker = c.worker.client
	}
	var bgStopIDs []string
	for _, sub := range c.subagents {
		if sub.background && sub.status == "running" {
			stopID := sub.taskID
			if stopID == "" {
				stopID = sub.toolUseID
			}
			if stopID != "" {
				bgStopIDs = append(bgStopIDs, stopID)
			}
		}
	}
	sort.Strings(bgStopIDs)
	// Deny any pending decisions for this chat so Claude unblocks immediately on interrupt.
	var pendingToDeny []pendingDecision
	for id, p := range r.pending {
		if p.threadID == c.ID {
			pendingToDeny = append(pendingToDeny, p)
			delete(r.pending, id)
		}
	}
	if len(pendingToDeny) > 0 {
		r.syncPendingCountLocked(c.ID)
	}
	emit := c.emit
	r.mu.Unlock()

	for _, p := range pendingToDeny {
		emitEvent(emit, "decision/resolved", map[string]any{"decision_id": p.id})
		if p.client != nil {
			_ = p.client.ReplyControlDeny(p.requestID, "Turn interrupted by user")
		}
	}
	if worker == nil {
		return nil, true, errors.New("Claude Code worker unavailable")
	}
	stoppedAny := false
	for _, stopID := range bgStopIDs {
		if worker.StopTask(ctx, stopID) == nil {
			stoppedAny = true
		}
	}
	interruptErr := worker.Interrupt(ctx)
	if wasWaiting {
		// When the parent is idle in waiting_subagents, Claude CLI's interrupt RPC
		// may not emit a new result frame; settle the held turn deterministically.
		var (
			settled    bool
			settlement turnSettlement
		)
		r.mu.Lock()
		if c.active == turnID && c.waitingSubagents {
			settlement = r.settleTurnLocked(c, "interrupted", 0, 0, "", nil, nil)
			settled = true
		}
		r.mu.Unlock()
		if settled {
			r.emitTurnSettlement(c, settlement)
			return map[string]any{"interrupted": true}, true, nil
		}
		if interruptErr != nil && !stoppedAny {
			return nil, true, interruptErr
		}
		return map[string]any{"interrupted": true}, true, nil
	}
	if interruptErr != nil {
		return nil, true, interruptErr
	}
	return map[string]any{"interrupted": true}, true, nil
}

func (r *Router) handleDecisionRespond(id string, rawResp json.RawMessage) (any, bool, error) {
	r.mu.Lock()
	p, ok := r.pending[id]
	if !ok {
		r.mu.Unlock()
		return nil, true, errors.New("decision is missing or already resolved")
	}
	c := r.chats[p.threadID]
	if c == nil || c.active != p.turnID || p.client == nil || !p.client.Alive() {
		delete(r.pending, id)
		r.syncPendingCountLocked(p.threadID)
		var emit func(string, json.RawMessage)
		if c != nil {
			emit = c.emit
		}
		r.mu.Unlock()
		emitEvent(emit, "decision/resolved", map[string]any{"decision_id": id})
		return nil, true, errors.New("decision is missing or already resolved")
	}
	allow, updatedInput, updatedPerms, denyMsg, err := parseDecisionResponse(p, rawResp)
	if err != nil {
		r.mu.Unlock()
		return nil, true, err
	}
	delete(r.pending, id)
	r.syncPendingCountLocked(c.ID)
	if c.waitingSubagents && !r.hasRunningBackgroundSubagentLocked(c) && !r.hasPendingLocked(c.ID) {
		r.startWakeupGraceLocked(c, c.active)
	}
	emit := c.emit
	r.mu.Unlock()

	emitEvent(emit, "decision/resolved", map[string]any{"decision_id": id})
	var sendErr error
	if allow {
		sendErr = p.client.ReplyControlAllow(p.requestID, updatedInput, updatedPerms)
	} else {
		sendErr = p.client.ReplyControlDeny(p.requestID, denyMsg)
	}
	if sendErr != nil {
		return nil, true, sendErr
	}
	return map[string]any{"resolved": true, "decision_id": id}, true, nil
}

func (r *Router) onControlRequest(c *chat, client *Client, req CanUseToolRequest) {
	tok, err := newToken()
	if err != nil {
		_ = client.ReplyControlDeny(req.RequestID, "internal decision token error")
		return
	}
	decID := decisionPrefix + tok

	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client || len(r.pending) >= 128 {
		r.mu.Unlock()
		_ = client.ReplyControlDeny(req.RequestID, "session is not accepting approvals")
		return
	}
	ev, qs := buildDecisionEvent(decID, c.ID, c.active, req, c.Workspace)
	r.pending[decID] = pendingDecision{
		id:          decID,
		threadID:    c.ID,
		turnID:      c.active,
		requestID:   req.RequestID,
		toolName:    req.ToolName,
		client:      client,
		origInput:   req.Input,
		suggestions: req.PermissionSuggestions,
		questions:   qs,
		event:       ev,
	}
	r.syncPendingCountLocked(c.ID)
	emit := c.emit
	r.mu.Unlock()

	emitEvent(emit, "decision/required", ev)
}

func (r *Router) handleTurnSteer(ctx context.Context, c *chat, p map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, bool, error) {
	str := func(k string) string {
		var v string
		if raw, ok := p[k]; ok {
			_ = json.Unmarshal(raw, &v)
		}
		return v
	}
	text := str("text")
	if len(text) > 1024*1024 {
		return nil, true, errors.New("invalid text prompt")
	}
	model := strings.TrimSpace(str("model"))
	if !validModelID(model) {
		return nil, true, errors.New("invalid model")
	}
	effort := strings.TrimSpace(str("effort"))
	if !validEffort(effort) {
		return nil, true, errors.New("invalid reasoning effort")
	}

	blocks, attachments, err := prepareUserContent(text, p["attachments"])
	if err != nil {
		return nil, true, err
	}

	r.mu.Lock()
	if r.closing || c.Deleted {
		r.mu.Unlock()
		return nil, true, errors.New("Claude Code session is unavailable")
	}
	if c.nativeTerminal {
		r.mu.Unlock()
		return nil, true, errors.New("Claude Code native terminal is attached; close it to send messages here")
	}
	if c.active == "" {
		r.mu.Unlock()
		return nil, true, errors.New("turn is no longer active")
	}
	if c.worker == nil || c.worker.client == nil || !c.worker.client.Alive() {
		r.mu.Unlock()
		return nil, true, errors.New("Claude Code worker unavailable")
	}
	worker := c.worker.client
	curModel := c.worker.model
	turnID := c.active
	r.mu.Unlock()

	if model != "" && model != curModel {
		if err := worker.SetModel(ctx, model); err != nil {
			return nil, true, err
		}
		r.mu.Lock()
		if c.worker != nil && c.worker.client == worker {
			c.worker.model = model
			c.Model = model
		}
		r.mu.Unlock()
	}

	now := time.Now()
	nowMs := now.UnixMilli()

	r.mu.Lock()
	if r.closing || c.Deleted || c.active == "" || c.worker == nil || c.worker.client != worker {
		r.mu.Unlock()
		return nil, true, errors.New("turn is no longer active")
	}
	if emit != nil {
		c.emit = emit
	}
	// Claude CLI applies --effort at process spawn (no live set_effort RPC),
	// so record any explicit effort override for the next worker spawn without
	// rejecting mid-turn steers that echo the current effort.
	if effort != "" && effort != c.Effort {
		c.Effort = effort
	}
	turnID = c.active
	c.steerSeq++
	itemID := fmt.Sprintf("%s:steer:%d", turnID, c.steerSeq)
	steerMsg := message{
		ID:          itemID,
		Role:        "user",
		Text:        text,
		Turn:        turnID,
		Status:      "completed",
		StartedAtMs: &nowMs,
		Attachments: attachments,
	}
	c.activeMsgs = append(c.activeMsgs, steerMsg)
	prevRecentSteerAt := c.recentSteerAt
	c.recentSteerAt = now
	wasWaiting := c.waitingSubagents
	if wasWaiting {
		r.cancelWakeupGraceLocked(c)
	}
	if c.Goal != nil && c.Goal.Status == "active" {
		c.Goal.AutoTurns = 0
	}
	c.UpdatedAt = now.Unix()
	activeEmit := c.emit
	r.mu.Unlock()

	if err := worker.SendUserMessage(blocks); err != nil {
		r.mu.Lock()
		if len(c.activeMsgs) > 0 && c.activeMsgs[len(c.activeMsgs)-1].ID == itemID {
			c.activeMsgs = c.activeMsgs[:len(c.activeMsgs)-1]
		}
		if c.recentSteerAt.Equal(now) {
			c.recentSteerAt = prevRecentSteerAt
		}
		if wasWaiting && c.active == turnID && c.waitingSubagents && !r.hasRunningBackgroundSubagentLocked(c) && !r.hasPendingLocked(c.ID) {
			r.startWakeupGraceLocked(c, turnID)
		}
		r.mu.Unlock()
		return nil, true, err
	}

	var wakeEmits []pendingEmit
	r.mu.Lock()
	if c.active == turnID && c.waitingSubagents {
		wakeEmits = r.resumeParentFromWaitingSubagentsLocked(c)
	}
	if c.worker != nil && c.worker.client == worker {
		c.worker.lastUsed = time.Now()
	}
	r.mu.Unlock()
	for _, we := range wakeEmits {
		emitEvent(activeEmit, we.method, we.payload)
	}

	emitEvent(activeEmit, "item/completed", map[string]any{
		"threadId": c.ID,
		"turnId":   turnID,
		"item": map[string]any{
			"id":          itemID,
			"type":        "userMessage",
			"content":     []map[string]any{{"type": "text", "text": text}},
			"attachments": attachments,
		},
	})
	return map[string]any{
		"turnId": turnID,
		"turn":   map[string]any{"id": turnID, "status": "inProgress"},
	}, true, nil
}

// adoptQueuedSteerLocked adopts unsolicited streaming output arriving shortly
// after a turn/steer or fast background-subagent notification completed its
// prior segment inside the same persistent worker.
func (r *Router) adoptQueuedSteerLocked(c *chat, client *Client) *pendingEmit {
	if c.active != "" || r.closing || c.Deleted || c.worker == nil || c.worker.client != client {
		return nil
	}
	recentSteer := !c.recentSteerAt.IsZero() && time.Since(c.recentSteerAt) <= 15*time.Second
	recentNotif := !c.recentTaskNotifAt.IsZero() && time.Since(c.recentTaskNotifAt) <= 15*time.Second
	if !recentSteer && !recentNotif {
		return nil
	}
	tok, err := newToken()
	if err != nil {
		return nil
	}
	now := time.Now()
	nowMs := now.UnixMilli()
	turnID := "cc-steer-" + tok
	c.active = turnID
	c.waitingSubagents = false
	c.turnStartedAt = now
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	if c.Goal != nil {
		c.Goal.Gen++
	}
	c.activeMsgs = nil
	c.streamBlocks = make(map[int]*streamBlock)
	c.toolMsgIdx = make(map[string]int)
	c.streamedTools = make(map[string]bool)
	c.streamedText = false
	c.streamedThink = false
	c.UpdatedAt = now.Unix()
	if r.coordinator != nil {
		r.coordinator.StartInWorkspace(c.ID, "claude", turnID, c.Workspace, now)
	}
	return &pendingEmit{
		method: "turn/started",
		payload: map[string]any{
			"threadId": c.ID,
			"turn":     map[string]any{"id": turnID, "status": "inProgress", "startedAtMs": nowMs},
		},
	}
}

func (r *Router) onStreamEvent(c *chat, client *Client, raw json.RawMessage) {
	var env struct {
		ParentToolUseID      string          `json:"parent_tool_use_id"`
		ParentToolUseIDCamel string          `json:"parentToolUseID"`
		Event                json.RawMessage `json:"event"`
	}
	if json.Unmarshal(raw, &env) != nil || len(env.Event) == 0 {
		return
	}
	parentTool := strings.TrimSpace(env.ParentToolUseID)
	if parentTool == "" {
		parentTool = strings.TrimSpace(env.ParentToolUseIDCamel)
	}
	if parentTool != "" {
		r.handleSubagentStreamEvent(c, client, parentTool, env.Event)
		return
	}
	var ev struct {
		Type         string `json:"type"`
		Index        int    `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"content_block"`
		Delta struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
		Usage *usageStats `json:"usage"`
	}
	if json.Unmarshal(env.Event, &ev) != nil {
		return
	}

	var preEmits []pendingEmit
	r.mu.Lock()
	if c.active == "" {
		if ae := r.adoptQueuedSteerLocked(c, client); ae != nil {
			preEmits = append(preEmits, *ae)
		}
	}
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	c.worker.lastUsed = time.Now()
	if c.waitingSubagents {
		preEmits = append(preEmits, r.resumeParentFromWaitingSubagentsLocked(c)...)
	}
	turnID := c.active
	emit := c.emit
	ws := c.Workspace
	emitPre := func() {
		for _, pe := range preEmits {
			emitEvent(emit, pe.method, pe.payload)
		}
	}

	switch ev.Type {
	case "content_block_start":
		idx := ev.Index
		switch ev.ContentBlock.Type {
		case "thinking":
			itemID := fmt.Sprintf("%s:think:%d", turnID, len(c.activeMsgs))
			c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "reasoning", Turn: turnID})
			c.streamBlocks[idx] = &streamBlock{kind: "thinking", msgIdx: len(c.activeMsgs) - 1, itemID: itemID}
			c.streamedThink = true
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "item/reasoning/summaryPartAdded", map[string]any{
				"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0,
			})
			return
		case "text":
			itemID := fmt.Sprintf("%s:msg:%d", turnID, len(c.activeMsgs))
			c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "assistant", Turn: turnID})
			c.streamBlocks[idx] = &streamBlock{kind: "text", msgIdx: len(c.activeMsgs) - 1, itemID: itemID}
			c.streamedText = true
			r.mu.Unlock()
			emitPre()
			return
		case "tool_use":
			tid := ev.ContentBlock.ID
			if tid == "" {
				tid = fmt.Sprintf("%s:tool:%d", turnID, len(c.activeMsgs))
			}
			c.streamBlocks[idx] = &streamBlock{kind: "tool_use", msgIdx: -1, itemID: tid, toolName: ev.ContentBlock.Name}
			r.mu.Unlock()
			emitPre()
			return
		}

	case "content_block_delta":
		blk := c.streamBlocks[ev.Index]
		if blk == nil {
			r.mu.Unlock()
			emitPre()
			return
		}
		switch ev.Delta.Type {
		case "thinking_delta":
			if ev.Delta.Thinking == "" {
				r.mu.Unlock()
				emitPre()
				return
			}
			if blk.msgIdx >= 0 && blk.msgIdx < len(c.activeMsgs) {
				c.activeMsgs[blk.msgIdx].Text += ev.Delta.Thinking
			}
			itemID := blk.itemID
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "item/reasoning/summaryTextDelta", map[string]any{
				"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0, "delta": ev.Delta.Thinking,
			})
			return
		case "text_delta":
			if ev.Delta.Text == "" {
				r.mu.Unlock()
				emitPre()
				return
			}
			if blk.msgIdx >= 0 && blk.msgIdx < len(c.activeMsgs) {
				c.activeMsgs[blk.msgIdx].Text += ev.Delta.Text
			}
			itemID := blk.itemID
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "item/agentMessage/delta", map[string]any{
				"threadId": c.ID, "turnId": turnID, "itemId": itemID, "delta": ev.Delta.Text,
			})
			return
		case "input_json_delta":
			if blk.inputBuf.Len() < 256*1024 {
				blk.inputBuf.WriteString(ev.Delta.PartialJSON)
			}
		}

	case "content_block_stop":
		blk := c.streamBlocks[ev.Index]
		if blk != nil && blk.kind == "tool_use" && !blk.started {
			blk.started = true
			rawIn := json.RawMessage(blk.inputBuf.String())
			toolEmits := r.recordToolStartLocked(c, turnID, blk.itemID, blk.toolName, ws, rawIn)
			r.mu.Unlock()
			emitPre()
			for _, te := range toolEmits {
				emitEvent(emit, te.method, te.payload)
			}
			return
		}

	case "message_delta":
		if ev.Usage != nil && ev.Usage.contextTokens() > 0 {
			r.updateLiveUsageLocked(c, *ev.Usage, 0, false)
			tu := cloneTokenUsage(c.usage)
			r.mu.Unlock()
			emitPre()
			emitEvent(emit, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": tu})
			return
		}
	}
	r.mu.Unlock()
	emitPre()
}

func (r *Router) recordToolStartLocked(c *chat, turnID, tid, toolName, ws string, rawInput json.RawMessage) []pendingEmit {
	if c.streamedTools[tid] {
		return nil
	}
	c.streamedTools[tid] = true
	if isSubagentTool(toolName) {
		return r.registerSubagentStartLocked(c, turnID, tid, toolName, rawInput)
	}
	if isFileChangeTool(toolName) {
		changes := projectToolFileChanges(toolName, ws, rawInput)
		c.activeMsgs = append(c.activeMsgs, message{
			ID: tid, Role: "file_change", Turn: turnID, Status: "inProgress", Changes: changes,
		})
		c.toolMsgIdx[tid] = len(c.activeMsgs) - 1
		out := []pendingEmit{{
			"item/started",
			map[string]any{
				"threadId": c.ID, "turnId": turnID,
				"item": map[string]any{"id": tid, "type": "fileChange", "status": "inProgress", "changes": changes},
			},
		}}
		if len(changes) > 0 {
			out = append(out, pendingEmit{
				"item/fileChange/patchUpdated",
				map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": tid, "changes": changes},
			})
		}
		return out
	}
	if isWebSearchTool(toolName) {
		cmd, q := summarizeToolInvocation(toolName, ws, rawInput)
		c.activeMsgs = append(c.activeMsgs, message{
			ID: tid, Role: "web_search", Command: cmd, Query: q, Turn: turnID, Status: "inProgress",
		})
		c.toolMsgIdx[tid] = len(c.activeMsgs) - 1
		return []pendingEmit{{
			"item/started",
			map[string]any{
				"threadId": c.ID, "turnId": turnID,
				"item": map[string]any{"id": tid, "type": "webSearch", "query": q, "status": "inProgress"},
			},
		}}
	}
	cmd, _ := summarizeToolInvocation(toolName, ws, rawInput)
	c.activeMsgs = append(c.activeMsgs, message{
		ID: tid, Role: "command", Command: cmd, Turn: turnID, Status: "inProgress",
	})
	c.toolMsgIdx[tid] = len(c.activeMsgs) - 1
	return []pendingEmit{{
		"item/started",
		map[string]any{
			"threadId": c.ID, "turnId": turnID,
			"item": map[string]any{"id": tid, "type": "commandExecution", "command": cmd, "status": "inProgress"},
		},
	}}
}

func (r *Router) onAssistant(c *chat, client *Client, raw json.RawMessage) {
	var env struct {
		ParentToolUseID      string           `json:"parent_tool_use_id"`
		ParentToolUseIDCamel string           `json:"parentToolUseID"`
		Message              jsonlMessageBody `json:"message"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	parentTool := strings.TrimSpace(env.ParentToolUseID)
	if parentTool == "" {
		parentTool = strings.TrimSpace(env.ParentToolUseIDCamel)
	}
	if parentTool != "" {
		r.handleSubagentAssistant(c, client, parentTool, env.Message)
		return
	}
	var blocks []jsonlContentBlock
	_ = json.Unmarshal(env.Message.Content, &blocks)

	var emits []pendingEmit

	r.mu.Lock()
	if c.active == "" {
		if ae := r.adoptQueuedSteerLocked(c, client); ae != nil {
			emits = append(emits, *ae)
		}
	}
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	c.worker.lastUsed = time.Now()
	if c.waitingSubagents {
		emits = append(emits, r.resumeParentFromWaitingSubagentsLocked(c)...)
	}
	turnID := c.active
	emit := c.emit
	ws := c.Workspace

	if env.Message.Usage != nil && env.Message.Usage.contextTokens() > 0 {
		r.updateLiveUsageLocked(c, *env.Message.Usage, 0, false)
		emits = append(emits, pendingEmit{"thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": cloneTokenUsage(c.usage)}})
	}
	for i, b := range blocks {
		switch b.Type {
		case "thinking":
			if !c.streamedThink && strings.TrimSpace(b.Thinking) != "" {
				itemID := fmt.Sprintf("%s:think-a:%d", turnID, len(c.activeMsgs))
				c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "reasoning", Text: b.Thinking, Turn: turnID})
				emits = append(emits,
					pendingEmit{"item/reasoning/summaryPartAdded", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0}},
					pendingEmit{"item/reasoning/summaryTextDelta", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": itemID, "summaryIndex": 0, "delta": b.Thinking}},
				)
			}
		case "text":
			if !c.streamedText && strings.TrimSpace(b.Text) != "" {
				itemID := fmt.Sprintf("%s:msg-a:%d", turnID, len(c.activeMsgs))
				c.activeMsgs = append(c.activeMsgs, message{ID: itemID, Role: "assistant", Text: b.Text, Turn: turnID})
				emits = append(emits, pendingEmit{"item/agentMessage/delta", map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": itemID, "delta": b.Text}})
			}
		case "tool_use":
			tid := b.ID
			if tid == "" {
				tid = fmt.Sprintf("%s:tool-a:%d", turnID, i)
			}
			emits = append(emits, r.recordToolStartLocked(c, turnID, tid, b.Name, ws, b.Input)...)
		}
	}
	// Reset per-message streaming flags so the next assistant message in a multi-step
	// tool loop captures fallback blocks cleanly if partial deltas are omitted.
	c.streamBlocks = make(map[int]*streamBlock)
	c.streamedText = false
	c.streamedThink = false
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

func (r *Router) onUser(c *chat, client *Client, raw json.RawMessage) {
	var env struct {
		ParentToolUseID      string           `json:"parent_tool_use_id"`
		ParentToolUseIDCamel string           `json:"parentToolUseID"`
		ToolUseResult        json.RawMessage  `json:"tool_use_result"`
		ToolUseResultCamel   json.RawMessage  `json:"toolUseResult"`
		Message              jsonlMessageBody `json:"message"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	parentTool := strings.TrimSpace(env.ParentToolUseID)
	if parentTool == "" {
		parentTool = strings.TrimSpace(env.ParentToolUseIDCamel)
	}
	if parentTool != "" {
		r.handleSubagentUser(c, client, parentTool, env.Message)
		return
	}
	_, _, toolResults := extractUserMessageText(env.Message.Content)
	if len(toolResults) == 0 {
		return
	}
	rawTUR := env.ToolUseResult
	if len(rawTUR) == 0 {
		rawTUR = env.ToolUseResultCamel
	}

	var emits []pendingEmit

	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	c.worker.lastUsed = time.Now()
	turnID := c.active
	emit := c.emit
	singleToolResult := len(toolResults) == 1
	for _, tr := range toolResults {
		outText := extractToolResultText(tr.Content)
		isAsync, agentID := false, ""
		if !tr.IsError {
			isAsync, agentID = isAsyncLaunchToolResult(rawTUR, outText, singleToolResult)
		}
		if sub := r.findSubagentByToolOrTaskLocked(c, tr.ToolUseID, ""); sub != nil {
			if isAsync {
				_, reactEmits := r.reactivateBackgroundSubagentLocked(c, turnID, tr.ToolUseID, agentID, "", "")
				emits = append(emits, reactEmits...)
				// If the launching tool (e.g., SendMessage) was also recorded as a regular
				// command item before task_started aliased it, settle that command item cleanly.
				if idx, ok := c.toolMsgIdx[tr.ToolUseID]; ok && idx >= 0 && idx < len(c.activeMsgs) && c.activeMsgs[idx].Role != "agent_activity" && c.activeMsgs[idx].Status == "inProgress" {
					ec := 0
					c.activeMsgs[idx].Status = "completed"
					c.activeMsgs[idx].ExitCode = &ec
					emits = append(emits, pendingEmit{
						"item/completed",
						map[string]any{"threadId": c.ID, "turnId": turnID, "item": map[string]any{
							"id": tr.ToolUseID, "type": "commandExecution", "command": c.activeMsgs[idx].Command, "status": "completed", "exitCode": ec,
						}},
					})
				}
				continue
			}
			st := "completed"
			if tr.IsError {
				st = "errored"
			}
			emits = append(emits, r.completeSubagentLocked(c, turnID, sub.toolUseID, st, outText)...)
			continue
		}
		if idx, ok := c.toolMsgIdx[tr.ToolUseID]; ok && idx >= 0 && idx < len(c.activeMsgs) {
			status := "completed"
			ec := 0
			if tr.IsError {
				status = "failed"
				ec = 1
			}
			c.activeMsgs[idx].Status = status
			c.activeMsgs[idx].ExitCode = &ec
			role := c.activeMsgs[idx].Role
			if role == "command" && outText != "" && !isAsync {
				if c.activeMsgs[idx].Text != "" {
					c.activeMsgs[idx].Text += "\n" + outText
				} else {
					c.activeMsgs[idx].Text = outText
				}
				emits = append(emits, pendingEmit{
					"item/commandExecution/outputDelta",
					map[string]any{"threadId": c.ID, "turnId": turnID, "itemId": tr.ToolUseID, "delta": outText},
				})
			}
			item := map[string]any{"id": tr.ToolUseID, "status": status}
			switch role {
			case "file_change":
				item["type"] = "fileChange"
				item["changes"] = c.activeMsgs[idx].Changes
			case "web_search":
				item["type"] = "webSearch"
				item["query"] = c.activeMsgs[idx].Query
			default:
				item["type"] = "commandExecution"
				item["command"] = c.activeMsgs[idx].Command
				item["exitCode"] = ec
			}
			emits = append(emits, pendingEmit{
				"item/completed",
				map[string]any{"threadId": c.ID, "turnId": turnID, "item": item},
			})
		}
		if isAsync {
			_, reactEmits := r.reactivateBackgroundSubagentLocked(c, turnID, tr.ToolUseID, agentID, "", "")
			emits = append(emits, reactEmits...)
		}
	}
	r.mu.Unlock()

	for _, e := range emits {
		emitEvent(emit, e.method, e.payload)
	}
}

func (r *Router) finalizeActiveToolsLocked(c *chat, turnID, status string) []pendingEmit {
	if len(c.activeMsgs) <= 1 {
		return nil
	}
	toolStatus := status
	if toolStatus == "" || toolStatus == "inProgress" {
		toolStatus = "failed"
	}
	ec := 0
	if toolStatus != "completed" {
		ec = 1
	}
	var emits []pendingEmit
	for i := 1; i < len(c.activeMsgs); i++ {
		m := &c.activeMsgs[i]
		if m.Status != "inProgress" {
			continue
		}
		m.Status = toolStatus
		item := map[string]any{"id": m.ID, "status": toolStatus}
		switch m.Role {
		case "file_change":
			item["type"] = "fileChange"
			item["changes"] = m.Changes
		case "web_search":
			item["type"] = "webSearch"
			item["query"] = m.Query
		default:
			v := ec
			m.ExitCode = &v
			item["type"] = "commandExecution"
			item["command"] = m.Command
			item["exitCode"] = v
		}
		emits = append(emits, pendingEmit{
			method:  "item/completed",
			payload: map[string]any{"threadId": c.ID, "turnId": turnID, "item": item},
		})
	}
	return emits
}

type turnSettlement struct {
	threadID       string
	turnID         string
	status         string
	durMs          int64
	notice         *diagnostic.TurnNotice
	emit           func(string, json.RawMessage)
	resolvedIDs    []string
	subEmits       []pendingEmit
	toolEmits      []pendingEmit
	tokenEmit      *tokenUsagePayload
	goalEv         map[string]any
	shouldContinue bool
	goalGen        uint64
	notifyHook     func()
}

func (r *Router) wakeupGraceLocked() time.Duration {
	if r.subagentWakeupGrace > 0 {
		return r.subagentWakeupGrace
	}
	return defaultSubagentWakeupGrace
}

func (r *Router) cancelWakeupGraceLocked(c *chat) {
	c.wakeupGraceGen++
	if c.wakeupGraceCancel != nil {
		c.wakeupGraceCancel()
		c.wakeupGraceCancel = nil
	}
}

func (r *Router) startWakeupGraceLocked(c *chat, turnID string) {
	r.cancelWakeupGraceLocked(c)
	if r.closing || c.Deleted || turnID == "" {
		return
	}
	grace := r.wakeupGraceLocked()
	gen := c.wakeupGraceGen
	gctx, gcancel := context.WithCancel(r.ctx)
	c.wakeupGraceCancel = gcancel
	r.bgWG.Add(1)
	go func() {
		defer r.bgWG.Done()
		defer gcancel()
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-gctx.Done():
			return
		case <-timer.C:
		}
		r.finishWaitingTurn(c, turnID, gen, "completed")
	}()
}

func (r *Router) finishWaitingTurn(c *chat, turnID string, gen uint64, status string) {
	var (
		settled    bool
		settlement turnSettlement
	)
	r.mu.Lock()
	if !r.closing && !c.Deleted && c.active == turnID && c.waitingSubagents && c.wakeupGraceGen == gen &&
		!r.hasRunningBackgroundSubagentLocked(c) && !r.hasPendingLocked(c.ID) {
		if status == "completed" {
			c.pendingBgWakeup = true
		}
		settlement = r.settleTurnLocked(c, status, 0, 0, "", nil, nil)
		settled = true
	}
	r.mu.Unlock()
	if settled {
		r.emitTurnSettlement(c, settlement)
	}
}

func (r *Router) settleTurnLocked(c *chat, status string, durMs, deltaTokens int64, fallbackAssistantText string, notice *diagnostic.TurnNotice, tokenEmit *tokenUsagePayload) turnSettlement {
	r.cancelWakeupGraceLocked(c)
	c.waitingSubagents = false
	turnID := c.active
	emit := c.emit

	if !c.turnStartedAt.IsZero() {
		wall := time.Since(c.turnStartedAt).Milliseconds()
		if wall < 0 {
			wall = 0
		}
		if durMs <= 0 || wall > durMs {
			durMs = wall
		}
	}

	lastAssistantText := fallbackAssistantText
	for i := len(c.activeMsgs) - 1; i >= 0; i-- {
		if c.activeMsgs[i].Role == "assistant" && strings.TrimSpace(c.activeMsgs[i].Text) != "" {
			lastAssistantText = c.activeMsgs[i].Text
			break
		}
	}

	if len(c.activeMsgs) > 0 && c.activeMsgs[0].Role == "user" {
		d := durMs
		c.activeMsgs[0].DurationMs = &d
		c.activeMsgs[0].Status = status
		c.activeMsgs[0].Notice = notice
	}
	subEmits := r.finalizeActiveSubagentsLocked(c, turnID, status)
	toolEmits := r.finalizeActiveToolsLocked(c, turnID, status)
	c.messages = append(c.messages, c.activeMsgs...)
	c.activeMsgs = nil
	c.streamBlocks = nil
	c.toolMsgIdx = nil
	c.streamedTools = nil
	c.streamedText = false
	c.streamedThink = false
	c.active = ""
	c.interruptedTurn = ""
	c.liveBgTasks = nil
	if status != "completed" {
		c.recentSteerAt = time.Time{}
		c.recentTaskNotifAt = time.Time{}
		c.pendingBgWakeup = false
	} else if c.pendingBgWakeup {
		c.recentTaskNotifAt = time.Now()
		c.pendingBgWakeup = false
	}
	c.UpdatedAt = time.Now().Unix()
	// Invalidate transcript mtime and usage probe caches so subsequent reads/status
	// pick up the authoritative JSONL and refreshed subscription quota.
	c.transcriptSize = 0
	c.transcriptMod = time.Time{}
	c.usageProbeAt = time.Time{}
	if c.curTurnUsage.totalTokens() > 0 {
		c.completedUsage = addUsageStats(c.completedUsage, c.curTurnUsage)
		if c.usage == nil {
			c.usage = &tokenUsagePayload{}
		}
		if tot := c.completedUsage.totalTokens(); tot > c.usage.Total.TotalTokens || (tot > 0 && !c.usage.Total.hasBreakdown()) {
			c.usage.Total = breakdownTotalFromUsageStats(c.completedUsage)
		}
		if tokenEmit == nil {
			tokenEmit = cloneTokenUsage(c.usage)
		}
	}
	c.curTurnUsage = usageStats{}
	if c.worker != nil {
		c.worker.lastUsed = time.Now()
	}

	var resolvedIDs []string
	for id, p := range r.pending {
		if p.threadID == c.ID {
			resolvedIDs = append(resolvedIDs, id)
			delete(r.pending, id)
		}
	}
	if len(resolvedIDs) > 0 {
		r.syncPendingCountLocked(c.ID)
	}
	goalEv, shouldContinue, goalGen := r.advanceGoalAfterTurnLocked(c, turnID, status, deltaTokens, durMs, lastAssistantText)
	var notifyHook func()
	if r.coordinator != nil {
		_, _, notifyHook = r.coordinator.CompleteDetached(c.ID, turnID, status)
	}
	return turnSettlement{
		threadID:       c.ID,
		turnID:         turnID,
		status:         status,
		durMs:          durMs,
		notice:         notice,
		emit:           emit,
		resolvedIDs:    resolvedIDs,
		subEmits:       subEmits,
		toolEmits:      toolEmits,
		tokenEmit:      tokenEmit,
		goalEv:         goalEv,
		shouldContinue: shouldContinue,
		goalGen:        goalGen,
		notifyHook:     notifyHook,
	}
}

func (r *Router) emitTurnSettlement(c *chat, s turnSettlement) {
	for _, id := range s.resolvedIDs {
		emitEvent(s.emit, "decision/resolved", map[string]any{"decision_id": id})
	}
	for _, se := range s.subEmits {
		emitEvent(s.emit, se.method, se.payload)
	}
	for _, te := range s.toolEmits {
		emitEvent(s.emit, te.method, te.payload)
	}
	if s.tokenEmit != nil {
		emitEvent(s.emit, "thread/tokenUsage/updated", map[string]any{"threadId": s.threadID, "tokenUsage": s.tokenEmit})
	}
	if s.goalEv != nil {
		emitEvent(s.emit, "thread/goal/updated", s.goalEv)
	}
	turnPayload := map[string]any{"id": s.turnID, "status": s.status, "durationMs": s.durMs}
	params := map[string]any{"threadId": s.threadID, "turn": turnPayload}
	if s.notice != nil {
		params["notice"] = s.notice
	}
	emitEvent(s.emit, "turn/completed", params)
	if s.notifyHook != nil {
		s.notifyHook()
	}
	if s.shouldContinue {
		r.scheduleGoalContinuation(c, s.goalGen, false)
	}
}

// isZeroTurnTaskNotificationDrainLocked identifies Claude Code's synthetic
// zero-turn result (`origin.kind == "task-notification"`, `num_turns == 0`,
// empty result, zero API usage) emitted when resuming a session that had an
// unfinished background task right before executing the newly sent user turn.
func isZeroTurnTaskNotificationDrainLocked(c *chat, res resultEnvelope) bool {
	if res.IsError || len(res.Errors) > 0 || c.waitingSubagents || c.interruptedTurn == c.active || len(c.activeMsgs) == 0 {
		return false
	}
	if res.Subtype != "" && res.Subtype != "success" {
		return false
	}
	if !strings.EqualFold(strings.TrimSpace(res.OriginKind), "task-notification") {
		return false
	}
	if res.NumTurns != 0 || res.DurationAPIMs != 0 || strings.TrimSpace(res.StopReason) != "" ||
		strings.TrimSpace(res.Result) != "" || res.Usage.totalTokens() != 0 {
		return false
	}
	for _, m := range c.activeMsgs {
		if m.Role != "user" {
			return false
		}
	}
	return true
}

func (r *Router) onResult(c *chat, client *Client, res resultEnvelope) {
	r.mu.Lock()
	if c.active == "" || c.worker == nil || c.worker.client != client {
		r.mu.Unlock()
		return
	}
	if isZeroTurnTaskNotificationDrainLocked(c, res) {
		c.worker.lastUsed = time.Now()
		r.mu.Unlock()
		return
	}
	turnID := c.active
	emit := c.emit

	var ctxWin int64
	for _, mu := range res.ModelUsage {
		if mu.ContextWindow > ctxWin {
			ctxWin = mu.ContextWindow
		}
	}
	var tokenEmit *tokenUsagePayload
	if res.Usage.totalTokens() > 0 || ctxWin > 0 {
		r.updateLiveUsageLocked(c, res.Usage, ctxWin, true)
		tokenEmit = cloneTokenUsage(c.usage)
	}

	status := "completed"
	var notice *diagnostic.TurnNotice
	if c.interruptedTurn == turnID {
		status = "interrupted"
	} else if res.IsError || (res.Subtype != "" && res.Subtype != "success") {
		status = "failed"
		if strings.Contains(strings.ToLower(res.Subtype), "interrupt") {
			status = "interrupted"
		}
		msg := strings.TrimSpace(res.Result)
		if msg == "" && len(res.Errors) > 0 {
			msg = strings.Join(res.Errors, "; ")
		}
		if msg != "" {
			notice = &diagnostic.TurnNotice{
				Category: "turn_failed",
				Message:  cleanText(msg, 400),
			}
		}
	}

	// Background subagents outlive the parent's initial launch result: keep the
	// worker and turn alive in waiting_subagents until task_notification completes
	// them and Claude's autonomous parent wake-up finishes (or wake-up grace expires).
	if status == "completed" && r.hasRunningBackgroundSubagentLocked(c) && !r.closing && !c.Deleted {
		r.cancelWakeupGraceLocked(c)
		c.interruptedTurn = ""
		c.waitingSubagents = true
		c.streamBlocks = make(map[int]*streamBlock)
		c.streamedText = false
		c.streamedThink = false
		now := time.Now()
		c.UpdatedAt = now.Unix()
		c.worker.lastUsed = now
		subEmits := r.finalizeForegroundSubagentsLocked(c, turnID, status)
		toolEmits := r.finalizeActiveToolsLocked(c, turnID, status)
		r.syncActiveSubagentsLocked(c)
		if r.coordinator != nil {
			r.coordinator.SetParentBusy(c.ID, false)
		}
		snap := r.executionSnapshotLocked(c, execution.PhaseWaitingSubagents)
		execParams := execution.ExecutionUpdatedParams(c.ID, snap, now)
		r.mu.Unlock()

		for _, se := range subEmits {
			emitEvent(emit, se.method, se.payload)
		}
		for _, te := range toolEmits {
			emitEvent(emit, te.method, te.payload)
		}
		if tokenEmit != nil {
			emitEvent(emit, "thread/tokenUsage/updated", map[string]any{"threadId": c.ID, "tokenUsage": tokenEmit})
		}
		emitEvent(emit, "thread/execution/updated", execParams)
		return
	}

	settlement := r.settleTurnLocked(c, status, res.DurationMs, res.Usage.totalTokens(), res.Result, notice, tokenEmit)
	r.mu.Unlock()
	r.emitTurnSettlement(c, settlement)
}

func (r *Router) onWorkerExit(c *chat, client *Client, exitErr error) {
	r.mu.Lock()
	if c.worker != nil && c.worker.client == client {
		c.worker = nil
	}
	if c.active == "" {
		r.cancelWakeupGraceLocked(c)
		c.waitingSubagents = false
		r.mu.Unlock()
		return
	}
	c.recentSteerAt = time.Time{}
	c.recentTaskNotifAt = time.Time{}
	notice := &diagnostic.TurnNotice{
		Category: "turn_failed",
		Message:  "Claude Code process stopped: " + cleanText(exitErr.Error(), 320),
	}
	settlement := r.settleTurnLocked(c, "failed", 0, 0, "", notice, nil)
	r.mu.Unlock()
	r.emitTurnSettlement(c, settlement)
}

func applyThreadStatusProbesLocked(c *chat, probedTU, probedCtx *tokenUsagePayload) *tokenUsagePayload {
	var emitUsage *tokenUsagePayload
	if probedTU != nil {
		if c.usage == nil {
			setUsageFromHistoryLocked(c, probedTU)
		} else {
			if probedTU.Total.TotalTokens > c.usage.Total.TotalTokens ||
				(probedTU.Total.TotalTokens > 0 && probedTU.Total.TotalTokens == c.usage.Total.TotalTokens && probedTU.Total.hasBreakdown() && !c.usage.Total.hasBreakdown()) {
				c.usage.Total = probedTU.Total
				if c.active == "" && c.usage.Total.hasBreakdown() {
					c.completedUsage = c.usage.Total.toUsageStats()
				}
			}
			if probedTU.ModelContextWindow > 0 && c.usage.ModelContextWindow == 0 {
				c.usage.ModelContextWindow = probedTU.ModelContextWindow
			}
		}
		emitUsage = cloneTokenUsage(c.usage)
	}
	if probedCtx != nil {
		if c.usage == nil {
			c.usage = cloneTokenUsage(probedCtx)
		} else {
			if probedCtx.Last.TotalTokens > 0 {
				c.usage.Last.TotalTokens = probedCtx.Last.TotalTokens
			}
			if probedCtx.ModelContextWindow > 0 && c.usage.ModelContextWindow == 0 {
				c.usage.ModelContextWindow = probedCtx.ModelContextWindow
			}
			if probedCtx.Total.TotalTokens > c.usage.Total.TotalTokens {
				c.usage.Total = tokenUsageBreakdown{TotalTokens: probedCtx.Total.TotalTokens}
			}
		}
		emitUsage = cloneTokenUsage(c.usage)
	}
	return emitUsage
}

func setUsageFromHistoryLocked(c *chat, u *tokenUsagePayload) {
	if c == nil || u == nil {
		return
	}
	if c.usage == nil {
		c.usage = cloneTokenUsage(u)
	} else {
		advancedTotal := u.Total.TotalTokens > c.usage.Total.TotalTokens
		sameTotalWithBreakdown := u.Total.TotalTokens > 0 &&
			u.Total.TotalTokens == c.usage.Total.TotalTokens &&
			u.Total.hasBreakdown() && !c.usage.Total.hasBreakdown()
		if advancedTotal || sameTotalWithBreakdown {
			c.usage.Total = u.Total
		}
		if u.Last.TotalTokens > 0 && (c.usage.Last.TotalTokens == 0 || advancedTotal ||
			(u.Last.TotalTokens == c.usage.Last.TotalTokens && u.Last.hasBreakdown() && !c.usage.Last.hasBreakdown())) {
			c.usage.Last = u.Last
		}
		if u.ModelContextWindow > 0 && c.usage.ModelContextWindow == 0 {
			c.usage.ModelContextWindow = u.ModelContextWindow
		}
	}
	if c.active == "" && c.usage.Total.hasBreakdown() && c.usage.Total.TotalTokens >= c.completedUsage.totalTokens() {
		c.completedUsage = c.usage.Total.toUsageStats()
		c.curTurnUsage = usageStats{}
	}
}

func (r *Router) updateLiveUsageLocked(c *chat, u usageStats, ctxWin int64, isTurnResult bool) {
	if c.usage == nil {
		c.usage = &tokenUsagePayload{}
	}
	if ctxTok := u.contextTokens(); ctxTok > 0 {
		c.usage.Last = breakdownLastFromUsageStats(u)
	}
	if isTurnResult {
		if u.totalTokens() > 0 {
			c.completedUsage = addUsageStats(c.completedUsage, u)
		}
		c.curTurnUsage = usageStats{}
	} else if u.totalTokens() > 0 {
		c.curTurnUsage = maxUsageStats(c.curTurnUsage, u)
	}
	combined := addUsageStats(c.completedUsage, c.curTurnUsage)
	if combined.totalTokens() > c.usage.Total.TotalTokens || (combined.totalTokens() > 0 && !c.usage.Total.hasBreakdown()) {
		c.usage.Total = breakdownTotalFromUsageStats(combined)
	}
	if ctxWin > 0 {
		c.usage.ModelContextWindow = ctxWin
	} else if c.usage.ModelContextWindow == 0 && c.Model != "" {
		c.usage.ModelContextWindow = defaultContextWindow(c.Model)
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
