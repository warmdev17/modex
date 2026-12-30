// Package antigravity adapts ACP sessions to the Modex chat protocol.
package antigravity

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/diagnostic"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
	"github.com/warmdev/modex/internal/historycompact"
	"github.com/warmdev/modex/internal/hoststate"
)

const prefix = "agy:"

const maxState = 4 << 20

type record struct {
	ID                  string       `json:"id"`
	Native              string       `json:"native_id"`
	Workspace           string       `json:"workspace"`
	Project             string       `json:"project_id,omitempty"`
	Projectless         bool         `json:"projectless,omitempty"`
	Model               string       `json:"model,omitempty"`
	Thinking            string       `json:"thinking,omitempty"`
	Mode                string       `json:"mode,omitempty"`
	ModeRestoreRequired bool         `json:"mode_restore_required,omitempty"`
	Name                string       `json:"name,omitempty"`
	CustomName          bool         `json:"custom_name,omitempty"`
	Archived            bool         `json:"archived,omitempty"`
	Deleted             bool         `json:"deleted,omitempty"`
	UpdatedAt           int64        `json:"updated_at,omitempty"`
	ForkContext         string       `json:"fork_context,omitempty"`
	Goal                *goal.Record `json:"goal,omitempty"`
}

type message struct {
	ID              string                 `json:"id"`
	NativeMessageID string                 `json:"native_message_id,omitempty"`
	Role            string                 `json:"role"`
	Text            string                 `json:"text"`
	Command         string                 `json:"command,omitempty"`
	ExitCode        *int                   `json:"exit_code,omitempty"`
	Turn            string                 `json:"turn_id,omitempty"`
	Status          string                 `json:"status,omitempty"`
	StartedAtMs     *int64                 `json:"started_at_ms,omitempty"`
	ElapsedMs       *int64                 `json:"elapsed_ms,omitempty"`
	DurationMs      *int64                 `json:"duration_ms,omitempty"`
	PlanProposal    bool                   `json:"plan_proposal,omitempty"`
	PlanHandled     bool                   `json:"plan_handled,omitempty"`
	Notice          *diagnostic.TurnNotice          `json:"turn_notice,omitempty"`
	Activity        *invocationItem                 `json:"activity_item,omitempty"`
	Attachments     []attachment                    `json:"attachments,omitempty"`
	TurnSummary     *historycompact.TurnSummaryData `json:"turn_summary,omitempty"`
}

type contextUsage struct {
	Last struct {
		TotalTokens int64 `json:"totalTokens"`
	} `json:"last"`
	ModelContextWindow int64 `json:"modelContextWindow"`
}

type loadWait struct {
	done chan struct{}
	err  error
}

type chat struct {
	usage      *contextUsage
	usageModel string
	record
	loaded                bool
	loading               bool
	loadWait              *loadWait
	active                string
	turnMode              string
	turnStartedAt         time.Time
	turnStartTokens       int64
	messages              []message
	calls                 map[string]invocationTarget
	replayCalls           map[string]int
	deferredSubagents     map[string]string
	claimedSubagents      map[string]bool
	commandCalls          map[string]commandState
	webCalls              map[string]commandState
	exploreCalls          map[string]commandState
	diffCalls             map[string]bool
	reasoningOpen         string
	setting, optionsDirty bool
	titleDirty            bool
	emit                  func(string, json.RawMessage)
	admitting             bool
	queued                []acp.Update
	stagedDecisions       []string
	segment               int
	finishPending         *turnOutcome
	queuedBytes           int
	queueOverflow         bool
	transcriptSize        int64
	transcriptModTime     time.Time
	cachedDiskUpdatedAtMs int64
	lastModexTurnEnd      time.Time
}

type pending struct {
	request  acp.PermissionRequest
	question *acp.QuestionRequest
	thread   string
	client   *acp.Client
	event    map[string]any
	staged   bool
}

type discoveryCacheKey struct {
	workspace string
	all       bool
}

type discoveryCacheEntry struct {
	at     time.Time
	envKey string
	epoch  uint64
}

type readinessCacheKey struct {
	workspace string
	envKey    string
}

type readinessCacheEntry struct {
	at    time.Time
	entry map[string]any
	epoch uint64
}

type nativeChatKey struct {
	workspace string
	native    string
}

type Router struct {
	ctx                      context.Context
	cancel                   context.CancelFunc
	binary, workspace, state string
	mu                       sync.Mutex
	chats                    map[string]*chat
	nativeIndex              map[nativeChatKey]*chat
	saveMu                   sync.Mutex
	saveSeq                  uint64
	savedSeq                 uint64
	deferTitleSave           bool
	titleSavePending         bool
	clients                  map[string]*acp.Client
	clientStarting           map[string]chan struct{}
	pending                  map[string]pending
	handledPlans             map[string]bool
	handledPlanOrder         []string
	registration             chan struct{}
	loadErr                  error
	sshConnection            string
	discoveryTTL             time.Duration
	discoveryAt              map[discoveryCacheKey]discoveryCacheEntry
	discoveryRefreshing      bool
	discoveryWG              sync.WaitGroup
	discoveryLock            chan struct{}
	discoveryClient          *acp.Client
	discoveryWorkspace       string
	discoveryEnvKey          string
	quotaTTL                 time.Duration
	quotaMu                  sync.Mutex
	quotaGroups              []quotaGroup
	quotaCredits             *creditsInfo
	quotaAt                  time.Time
	creditsAt                time.Time
	quotaRefreshing          bool
	quotaWait                chan struct{}
	activeQuotaModel         string
	lastQuotaJSON            string
	quotaEmit                func(string, json.RawMessage)
	quotaWG                  sync.WaitGroup
	closing                  bool
	skillsTTL                time.Duration
	skillsMu                 sync.Mutex
	skillsCached             []installedSkill
	skillsWorkspace          string
	skillsAt                 time.Time
	skillsEpoch              uint64
	modelsTTL                time.Duration
	modelsMu                 sync.Mutex
	modelsCached             []modelEntry
	modelsWorkspace          string
	modelsAt                 time.Time
	modelsEpoch              uint64
	modelsRefreshing         bool
	modelsWG                 sync.WaitGroup
	readinessTTL             time.Duration
	readinessMu              sync.Mutex
	readinessCache           map[readinessCacheKey]readinessCacheEntry
	readinessInflight        map[readinessCacheKey]chan struct{}
	readinessWarm            bool
	readinessWG              sync.WaitGroup
	brainDirs                []string
	subagents                map[string]subagentRef
	subagentWatching         map[string]bool
	subagentWG               sync.WaitGroup
	subagentPoll             time.Duration
	subagentStartupGrace     time.Duration
	parentScanMu             sync.Mutex
	parentScanCache          map[string]parentTranscriptScanCacheEntry
	goalWG                   sync.WaitGroup
	turnWG                   sync.WaitGroup
	coordinator              *execution.Coordinator
	settingsMu               sync.Mutex
	settingsPath             string
	cachedOrchCfg            agyOrchestratorConfig
	lastModels               []modelEntry
	lastModelsWS             string
	lastModelsEpoch          uint64
	staleClients             map[*acp.Client]bool
	binaryCheckMu            sync.Mutex
	binaryID                 binaryIdentity
	hasBinaryID              bool
	binaryEpoch              uint64
	lastBinaryCheck          time.Time
	binaryCheckInterval      time.Duration
	binaryCheckIntervalSet   bool
	binaryStaleClients       map[*acp.Client]bool
	discoveryClientStale     bool
	clientLastUsed           map[string]time.Time
	idleClientTTL            time.Duration
	idleReaperStarted        bool
	discoveryIdleTTL         time.Duration
	discoveryIdleTimer       *time.Timer
	discoveryIdleGen         uint64
	reapWG                   sync.WaitGroup
}

// SetExecutionCoordinator attaches a shared cross-runtime execution coordinator.
func (r *Router) SetExecutionCoordinator(c *execution.Coordinator) {
	r.mu.Lock()
	r.coordinator = c
	r.mu.Unlock()
}

// HasPendingDecision reports whether threadID currently has an unresolved Antigravity permission or question.
func (r *Router) HasPendingDecision(threadID string) bool {
	if r == nil || threadID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, p := range r.pending {
		if p.thread == threadID {
			return true
		}
	}
	return false
}

// HasAnyPendingDecision reports whether any Antigravity session has an unresolved permission or question.
func (r *Router) HasAnyPendingDecision() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.pending) > 0
}

func (r *Router) SetDiscoveryCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.discoveryTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetUsageCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.quotaTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetSkillsCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.skillsTTL = ttl
	r.mu.Unlock()
}

func (r *Router) SetReadinessCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.readinessTTL = ttl
	r.mu.Unlock()
}

// SetDiscoveryClientIdleTTL configures how long a standalone discovery ACP process
// may sit idle before being shut down automatically.
func (r *Router) SetDiscoveryClientIdleTTL(ttl time.Duration) {
	r.mu.Lock()
	if ttl < 0 {
		ttl = 0
	}
	r.discoveryIdleTTL = ttl
	r.mu.Unlock()
}

// SetIdleClientTTL configures idle reaping for inactive workspace ACP clients.
// Cached session lists, models, and disk transcripts remain intact across reaps.
func (r *Router) SetIdleClientTTL(ttl time.Duration) {
	r.mu.Lock()
	if ttl < 0 {
		ttl = 0
	}
	r.idleClientTTL = ttl
	if ttl > 0 && !r.idleReaperStarted && !r.closing && r.ctx != nil && r.ctx.Err() == nil {
		r.idleReaperStarted = true
		r.reapWG.Add(1)
		go r.runIdleReaper(ttl)
	}
	r.mu.Unlock()
}

func (r *Router) touchClientLocked(workspace string) {
	if r.clientLastUsed == nil {
		r.clientLastUsed = map[string]time.Time{}
	}
	r.clientLastUsed[workspace] = time.Now()
}

func (r *Router) runIdleReaper(initialTTL time.Duration) {
	defer r.reapWG.Done()
	interval := initialTTL / 4
	if interval < 25*time.Millisecond {
		interval = 25 * time.Millisecond
	}
	if interval > 30*time.Second {
		interval = 30 * time.Second
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-r.ctx.Done():
			return
		case <-ticker.C:
			r.ReapIdleClientsNow()
		}
	}
}

func (r *Router) workspaceIdleForReapLocked(ws string) bool {
	if !r.workspaceIdleLocked(ws) {
		return false
	}
	for _, ch := range r.chats {
		if ch.Workspace != ws {
			continue
		}
		if ch.admitting || ch.finishPending != nil {
			return false
		}
		if r.subagentWatching[ch.ID] {
			return false
		}
	}
	return true
}

// ReapIdleClientsNow shuts down workspace ACP clients whose idle time meets idleClientTTL
// and that have no active turns, admissions, pending decisions, or subagent watchers.
func (r *Router) ReapIdleClientsNow() int {
	if r == nil {
		return 0
	}
	var toClose []*acp.Client
	r.mu.Lock()
	ttl := r.idleClientTTL
	if ttl <= 0 || r.closing {
		r.mu.Unlock()
		return 0
	}
	now := time.Now()
	for ws, c := range r.clients {
		lastUsed, ok := r.clientLastUsed[ws]
		if !ok || now.Sub(lastUsed) < ttl {
			continue
		}
		if !r.workspaceIdleForReapLocked(ws) {
			continue
		}
		if r.retireLocked(ws, c) {
			toClose = append(toClose, c)
		}
	}
	r.mu.Unlock()
	for _, c := range toClose {
		c.Close()
	}
	return len(toClose)
}

// InvalidateReadinessCache drops cached readiness results cleanly.
func (r *Router) InvalidateReadinessCache() {
	r.readinessMu.Lock()
	r.readinessCache = map[readinessCacheKey]readinessCacheEntry{}
	r.readinessMu.Unlock()
}

func (r *Router) WarmReadiness() {
	r.mu.Lock()
	if r.closing || r.readinessTTL <= 0 || r.workspace == "" || r.readinessWarm || r.ctx == nil || r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.readinessWarm = true
	workspace := r.workspace
	r.readinessWG.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.readinessWG.Done()
		defer func() {
			r.mu.Lock()
			r.readinessWarm = false
			r.mu.Unlock()
		}()
		_ = r.Readiness(r.ctx, workspace)
	}()
}

func (r *Router) SetSSHConnection(value string) {
	r.mu.Lock()
	r.sshConnection = value
	r.mu.Unlock()
}

// childEnvironment is called with r.mu held.
func (r *Router) childEnvironment() []string {
	env := os.Environ()
	if r.sshConnection != "" {
		env = append(env, "SSH_CONNECTION="+r.sshConnection)
	}
	return acp.Environment(env)
}

func New(ctx context.Context, binary, defaultWorkspace, stateDir string) *Router {
	c, cancel := context.WithCancel(ctx)
	r := &Router{ctx: c, cancel: cancel, binary: binary, workspace: defaultWorkspace, state: filepath.Join(stateDir, "antigravity-threads.json"), chats: map[string]*chat{}, nativeIndex: map[nativeChatKey]*chat{}, clients: map[string]*acp.Client{}, pending: map[string]pending{}, registration: make(chan struct{}, 1), discoveryLock: make(chan struct{}, 1)}
	data, err := os.ReadFile(r.state)
	if err != nil && !os.IsNotExist(err) {
		r.loadErr = errors.New("cannot read Antigravity session state")
	}
	if err == nil {
		var records []record
		if len(data) > maxState || json.Unmarshal(data, &records) != nil {
			r.loadErr = errors.New("invalid Antigravity session state")
		} else {
			for _, v := range records {
				if !strings.HasPrefix(v.ID, prefix) || !valid(v.ID) || !valid(v.Native) || !filepath.IsAbs(v.Workspace) || r.chats[v.ID] != nil {
					r.loadErr = errors.New("invalid Antigravity session state")
					break
				}
				goal.NormalizeOnLoad(v.Goal)
				r.setChatLocked(&chat{record: v})
			}
		}
	}
	return r
}

func (r *Router) Close() {
	r.cancel()
	r.mu.Lock()
	r.closing = true
	r.stopDiscoveryIdleTimerLocked()
	clients := r.clients
	r.clients = map[string]*acp.Client{}
	r.clientLastUsed = map[string]time.Time{}
	for id, p := range r.pending {
		r.resolveDecisionLocked(id, p)
	}
	r.mu.Unlock()
	for _, c := range clients {
		c.Close()
	}
	r.closeDiscoveryClient()
	r.reapWG.Wait()
	r.discoveryWG.Wait()
	r.quotaWG.Wait()
	r.subagentWG.Wait()
	r.readinessWG.Wait()
	r.goalWG.Wait()
	r.turnWG.Wait()
	r.modelsWG.Wait()
}

func (r *Router) startTurnWorkerLocked() bool {
	if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
		return false
	}
	r.turnWG.Add(1)
	return true
}

func (r *Router) markPlanHandledLocked(key string) {
	if key == "" {
		return
	}
	if r.handledPlans == nil {
		r.handledPlans = map[string]bool{}
	}
	if !r.handledPlans[key] {
		r.handledPlans[key] = true
		r.handledPlanOrder = append(r.handledPlanOrder, key)
	}
	for len(r.handledPlanOrder) > 512 {
		evict := r.handledPlanOrder[0]
		r.handledPlanOrder = r.handledPlanOrder[1:]
		delete(r.handledPlans, evict)
	}
}

func (r *Router) pruneChatTrackingLocked(threadID string) {
	if threadID == "" {
		return
	}
	for subID, ref := range r.subagents {
		if ref.ParentID == threadID {
			delete(r.subagents, subID)
		}
	}
	if len(r.handledPlans) > 0 {
		prefix := threadID + "\x00"
		kept := r.handledPlanOrder[:0]
		for _, k := range r.handledPlanOrder {
			if strings.HasPrefix(k, prefix) {
				delete(r.handledPlans, k)
				continue
			}
			kept = append(kept, k)
		}
		r.handledPlanOrder = kept
		for k := range r.handledPlans {
			if strings.HasPrefix(k, prefix) {
				delete(r.handledPlans, k)
			}
		}
	}
}

func valid(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 4096 && !strings.ContainsAny(s, "\r\n\x00")
}

func title(s string) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 512 || !utf8.ValidString(s) {
		return ""
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return ""
		}
	}
	return s
}

func uid() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:]), nil
}

func canonical(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("workspace must be absolute")
	}
	p, e := filepath.EvalSymlinks(path)
	if e != nil {
		return "", errors.New("workspace is unavailable")
	}
	info, e := os.Stat(p)
	if e != nil || !info.IsDir() {
		return "", errors.New("workspace is unavailable")
	}
	return p, nil
}

func canonicalAllowDeleted(path string) string {
	if !filepath.IsAbs(path) {
		return ""
	}
	cur := filepath.Clean(path)
	var suffix []string
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{filepath.Clean(resolved)}, suffix...)
			return filepath.Join(parts...)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(path)
		}
		suffix = append([]string{filepath.Base(cur)}, suffix...)
		cur = parent
	}
}

func (r *Router) setChatLocked(c *chat) {
	if c == nil {
		return
	}
	if r.chats == nil {
		r.chats = map[string]*chat{}
	}
	r.chats[c.ID] = c
	if c.Workspace != "" && c.Native != "" {
		if r.nativeIndex == nil {
			r.nativeIndex = map[nativeChatKey]*chat{}
		}
		r.nativeIndex[nativeChatKey{workspace: c.Workspace, native: c.Native}] = c
	}
}

func (r *Router) deleteChatLocked(id string) {
	c := r.chats[id]
	if c == nil {
		return
	}
	delete(r.chats, id)
	key := nativeChatKey{workspace: c.Workspace, native: c.Native}
	if r.nativeIndex != nil && r.nativeIndex[key] == c {
		delete(r.nativeIndex, key)
	}
}

func (r *Router) chatByNativeLocked(workspace, native string) *chat {
	if workspace == "" || native == "" {
		return nil
	}
	key := nativeChatKey{workspace: workspace, native: native}
	if r.nativeIndex != nil {
		if c := r.nativeIndex[key]; c != nil && r.chats[c.ID] == c && c.Workspace == workspace && c.Native == native {
			return c
		}
	}
	// Fallback for tests that inject entries into r.chats directly.
	for _, c := range r.chats {
		if c != nil && c.Workspace == workspace && c.Native == native {
			if r.nativeIndex == nil {
				r.nativeIndex = map[nativeChatKey]*chat{}
			}
			r.nativeIndex[key] = c
			return c
		}
	}
	return nil
}

func (r *Router) snapshotStateLocked() (uint64, []byte, error) {
	if r.loadErr != nil {
		return 0, nil, r.loadErr
	}
	records := make([]record, 0, len(r.chats))
	for _, c := range r.chats {
		records = append(records, c.record)
	}
	sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
	data, e := json.Marshal(records)
	if e != nil || len(data) > maxState {
		return 0, nil, errors.New("Antigravity session state exceeds limit")
	}
	r.saveSeq++
	return r.saveSeq, data, nil
}

func (r *Router) writeStateSnapshot(seq uint64, data []byte) error {
	r.saveMu.Lock()
	defer r.saveMu.Unlock()
	if seq < r.savedSeq {
		return nil
	}
	if err := hoststate.WritePrivateFileAtomic(r.state, data); err != nil {
		return errors.New("cannot save Antigravity session")
	}
	r.savedSeq = seq
	return nil
}

func (r *Router) saveLocked() error {
	seq, data, err := r.snapshotStateLocked()
	if err != nil {
		return err
	}
	if err := r.writeStateSnapshot(seq, data); err != nil {
		return err
	}
	for _, c := range r.chats {
		c.optionsDirty = false
		c.titleDirty = false
	}
	return nil
}

func effectiveChatUpdatedAtMs(c *chat) int64 {
	if c == nil {
		return 0
	}
	ts := c.UpdatedAt
	if !c.transcriptModTime.IsZero() {
		if ms := c.transcriptModTime.UnixMilli(); ms > ts {
			ts = ms
		}
	}
	if c.cachedDiskUpdatedAtMs > ts {
		ts = c.cachedDiskUpdatedAtMs
	}
	return ts
}

func (r *Router) threadWithTimestampLocked(c *chat) map[string]any {
	if c != nil && c.Native != "" {
		if _, p := findTranscript(r.effectiveBrainDirsLocked(), c.Native); p != "" {
			if info, err := os.Stat(p); err == nil && info.Mode().IsRegular() {
				if ms := info.ModTime().UnixMilli(); ms > c.cachedDiskUpdatedAtMs {
					c.cachedDiskUpdatedAtMs = ms
				}
			}
		}
	}
	return thread(c)
}

func thread(c *chat) map[string]any {
	m := map[string]any{"id": c.ID, "cwd": c.Workspace, "agent": "antigravity", "modelProvider": "antigravity", "status": map[string]any{"type": "idle"}}
	if name := title(c.Name); name != "" {
		m["name"] = name
	}
	if c.Project != "" {
		m["projectId"] = c.Project
	} else if c.Projectless {
		m["projectless"] = true
	}
	if c.active != "" {
		m["status"] = map[string]any{"type": "active"}
	}
	if ts := effectiveChatUpdatedAtMs(c); ts > 0 {
		m["updated_at"] = ts / 1000
		m["updated_at_ms"] = ts
	}
	return m
}

func session(c *chat) map[string]any {
	modelID := c.Model
	if isOrchestratorModel(modelID) {
		modelID = canonicalOrchestratorModelID
	}
	m := map[string]any{"thread": thread(c), "model": modelID}
	if c.Thinking != "" {
		m["effort"] = c.Thinking
	}
	if c.Mode != "" {
		m["collaboration_mode"] = c.Mode
	}
	return m
}

func effectiveChatModeLocked(c *chat, client *acp.Client) string {
	if c != nil && c.Mode != "" {
		return c.Mode
	}
	if client != nil && c != nil && c.Native != "" {
		for _, opt := range client.Options(c.Native) {
			if opt.ID == modeOption && opt.CurrentValue != "" {
				return opt.CurrentValue
			}
		}
	}
	return "default"
}

func (r *Router) Threads() []map[string]any {
	return r.ThreadsFiltered(false)
}

// IsThreadBusy reports whether an Antigravity conversation is currently active,
// mutating options, or awaiting a pending decision.
func (r *Router) IsThreadBusy(id string) bool {
	if r == nil || id == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.chats[id]
	if c == nil || c.Deleted {
		return false
	}
	return c.active != "" || c.setting || r.hasPendingDecisionsLocked(c.ID)
}

func (r *Router) ThreadsFiltered(archived bool) []map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	type item struct {
		m  map[string]any
		ts int64
		id string
	}
	items := make([]item, 0, len(r.chats))
	for _, c := range r.chats {
		if c.Deleted || c.Archived != archived {
			continue
		}
		m := r.threadWithTimestampLocked(c)
		items = append(items, item{m: m, ts: effectiveChatUpdatedAtMs(c), id: c.ID})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ts != items[j].ts {
			return items[i].ts > items[j].ts
		}
		return items[i].id < items[j].id
	})
	out := make([]map[string]any, len(items))
	for i, it := range items {
		out[i] = it.m
	}
	return out
}

func emitEvent(emit func(string, json.RawMessage), method string, params any) {
	if emit == nil {
		return
	}
	b, e := json.Marshal(params)
	if e == nil {
		emit(method, b)
	}
}

func (r *Router) client(workspace string) (*acp.Client, error) {
	r.checkBinaryUpdated()
	for {
		r.mu.Lock()
		if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
			r.mu.Unlock()
			return nil, errors.New("Antigravity runtime is closed")
		}
		if c := r.clients[workspace]; c != nil {
			if r.binaryStaleClients[c] && r.workspaceIdleLocked(workspace) {
				retired := r.retireLocked(workspace, c)
				r.mu.Unlock()
				if retired {
					c.Close()
				}
				continue
			}
			r.touchClientLocked(workspace)
			r.mu.Unlock()
			return c, nil
		}
		if waitCh := r.clientStarting[workspace]; waitCh != nil {
			rCtx := r.ctx
			r.mu.Unlock()
			var doneCh <-chan struct{}
			if rCtx != nil {
				doneCh = rCtx.Done()
			}
			select {
			case <-waitCh:
				continue
			case <-doneCh:
				return nil, errors.New("Antigravity runtime is closed")
			}
		}
		if r.clientStarting == nil {
			r.clientStarting = map[string]chan struct{}{}
		}
		waitCh := make(chan struct{})
		r.clientStarting[workspace] = waitCh
		env := r.childEnvironment()
		rCtx, binary := r.ctx, r.binary
		startEpoch := r.binaryEpoch
		r.mu.Unlock()

		var clientAtom atomic.Pointer[acp.Client]
		c, e := acp.StartWithChatHandlers(rCtx, binary, workspace, env,
			func(u acp.Update) {
				if cur := clientAtom.Load(); cur != nil {
					r.updateResolved(workspace, cur, u)
				}
			},
			func(p acp.PermissionRequest) bool {
				cur := clientAtom.Load()
				if cur == nil {
					return false
				}
				return r.permissionResolved(workspace, cur, p)
			},
			func(q acp.QuestionRequest) bool {
				cur := clientAtom.Load()
				if cur == nil {
					return false
				}
				return r.questionResolved(workspace, cur, q)
			},
		)
		if e == nil && c != nil {
			clientAtom.Store(c)
		}

		r.mu.Lock()
		delete(r.clientStarting, workspace)
		close(waitCh)
		if e != nil {
			r.mu.Unlock()
			return nil, e
		}
		if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
			r.mu.Unlock()
			c.Close()
			return nil, errors.New("Antigravity runtime is closed")
		}
		if existing := r.clients[workspace]; existing != nil {
			r.mu.Unlock()
			c.Close()
			return existing, nil
		}
		if r.binaryEpoch != startEpoch {
			if r.binaryStaleClients == nil {
				r.binaryStaleClients = map[*acp.Client]bool{}
			}
			r.binaryStaleClients[c] = true
		}
		r.clients[workspace] = c
		r.touchClientLocked(workspace)
		r.mu.Unlock()
		return c, nil
	}
}

func promptAnchorPreview(text string, files []attachment) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	if collapsed != "" {
		return boundedUTF8(collapsed, 200)
	}
	if len(files) > 0 && strings.TrimSpace(files[0].Name) != "" {
		return boundedUTF8(strings.TrimSpace(files[0].Name), 200)
	}
	return "Previous prompt"
}

func promptAnchorBefore(msgs []message, start, limit int) map[string]any {
	if start <= 0 || limit <= 0 || start > len(msgs) {
		return nil
	}
	for i := start - 1; i >= 0; i-- {
		if msgs[i].Role != "user" {
			continue
		}
		jumpEnd := i + limit
		if jumpEnd > len(msgs) {
			jumpEnd = len(msgs)
		}
		return map[string]any{
			"id":      msgs[i].ID,
			"preview": promptAnchorPreview(msgs[i].Text, msgs[i].Attachments),
			"cursor":  strconv.Itoa(jumpEnd),
		}
	}
	return nil
}

func cloneReadiness(entry map[string]any) map[string]any {
	out := make(map[string]any, len(entry))
	for k, v := range entry {
		if s, ok := v.([]string); ok {
			out[k] = append([]string(nil), s...)
		} else {
			out[k] = v
		}
	}
	return out
}

func (r *Router) Readiness(ctx context.Context, workspace string) map[string]any {
	r.checkBinaryUpdated()
	r.mu.Lock()
	env := r.childEnvironment()
	ttl := r.readinessTTL
	defaultWS := r.workspace
	startEpoch := r.binaryEpoch
	r.mu.Unlock()
	entry := map[string]any{
		"id":    "antigravity",
		"label": "Antigravity",
		"ready": false,
		"capabilities": []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"session_options",
			"session_modes",
			"start_options",
			"goals",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"slash_commands",
			"queued_questions",
			"reply_as_plan",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	}
	if workspace == "" {
		workspace = defaultWS
	}
	var cacheKey readinessCacheKey
	cacheEnabled := false
	if ttl > 0 {
		if ws, err := canonical(workspace); err == nil {
			cacheKey = readinessCacheKey{workspace: ws, envKey: readinessEnvKey(env)}
			cacheEnabled = true
			r.readinessMu.Lock()
			if cached, ok := r.readinessCache[cacheKey]; ok && cached.epoch == startEpoch && time.Since(cached.at) < ttl {
				out := cloneReadiness(cached.entry)
				r.readinessMu.Unlock()
				return out
			}
			waitCh := r.readinessInflight[cacheKey]
			if waitCh == nil {
				waitCh = make(chan struct{})
				if r.readinessInflight == nil {
					r.readinessInflight = map[readinessCacheKey]chan struct{}{}
				}
				r.readinessInflight[cacheKey] = waitCh
				r.readinessMu.Unlock()
				defer func() {
					r.readinessMu.Lock()
					if r.readinessInflight[cacheKey] == waitCh {
						delete(r.readinessInflight, cacheKey)
					}
					r.readinessMu.Unlock()
					close(waitCh)
				}()
			} else {
				r.readinessMu.Unlock()
				select {
				case <-waitCh:
					r.readinessMu.Lock()
					if cached, ok := r.readinessCache[cacheKey]; ok && cached.epoch == startEpoch && time.Since(cached.at) < ttl {
						out := cloneReadiness(cached.entry)
						r.readinessMu.Unlock()
						return out
					}
					r.readinessMu.Unlock()
				case <-ctx.Done():
					entry["reason"] = "Antigravity model discovery timed out"
					return entry
				}
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	path, e := exec.LookPath(r.binary)
	if e != nil {
		entry["reason"] = "Install the agy CLI on the host"
		return entry
	}
	workspace, e = canonical(workspace)
	if e != nil {
		entry["reason"] = "Host workspace is unavailable"
		return entry
	}
	// The models command reports a missing login without starting OAuth.
	cmd := exec.CommandContext(ctx, path, "models")
	cmd.Dir = workspace
	cmd.Env = env
	var output, problems bytes.Buffer
	cmd.Stdout = &limitedWriter{dst: &output, remaining: 65536}
	cmd.Stderr = &limitedWriter{dst: &problems, remaining: 4096}
	if e = cmd.Run(); e != nil {
		entry["reason"] = "Antigravity model discovery failed"
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			entry["reason"] = "Antigravity model discovery timed out"
		} else if bytes.Contains(bytes.ToLower(problems.Bytes()), []byte("sign in")) {
			entry["reason"] = "Run agy acp --login on the host"
		}
		return entry
	}
	if len(bytes.TrimSpace(output.Bytes())) == 0 {
		entry["reason"] = "Antigravity returned no models"
		return entry
	}
	c, e := acp.StartWithEnvironment(ctx, path, workspace, env, nil, nil)
	if e != nil {
		entry["reason"] = "Antigravity ACP is unavailable"
		return entry
	}
	info := c.Info()
	c.Close()
	if !info.LoadSession || !info.ListSessions {
		entry["reason"] = "Antigravity ACP does not support session recovery"
		return entry
	}
	entry["ready"] = true
	if cacheEnabled && r.currentBinaryEpoch() == startEpoch {
		now := time.Now()
		r.readinessMu.Lock()
		if r.readinessCache == nil {
			r.readinessCache = map[readinessCacheKey]readinessCacheEntry{}
		}
		for k, v := range r.readinessCache {
			if v.epoch != startEpoch || now.Sub(v.at) >= ttl {
				delete(r.readinessCache, k)
			}
		}
		if len(r.readinessCache) >= 64 {
			var oldestKey readinessCacheKey
			var oldestAt time.Time
			for k, v := range r.readinessCache {
				if oldestAt.IsZero() || v.at.Before(oldestAt) {
					oldestAt = v.at
					oldestKey = k
				}
			}
			delete(r.readinessCache, oldestKey)
		}
		r.readinessCache[cacheKey] = readinessCacheEntry{at: now, entry: cloneReadiness(entry), epoch: startEpoch}
		r.readinessMu.Unlock()
	}
	return entry
}

// readinessEnvKey normalizes ephemeral SSH_CONNECTION ports before hashing so
// repeated SSH reconnects do not churn readinessCache with duplicate entries.
func readinessEnvKey(env []string) string {
	h := sha256.New()
	for _, pair := range env {
		if strings.HasPrefix(pair, "SSH_CONNECTION=") {
			pair = "SSH_CONNECTION=1"
		}
		_, _ = h.Write([]byte(pair))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// limitedWriter bounds probe output without retaining provider details beyond the check.
type limitedWriter struct {
	dst       io.Writer
	remaining int
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	n := len(p)
	if n > w.remaining {
		return 0, errors.New("probe output exceeds limit")
	}
	written, err := w.dst.Write(p)
	w.remaining -= written
	return written, err
}

func (r *Router) retireLocked(workspace string, client *acp.Client) bool {
	delete(r.staleClients, client)
	delete(r.binaryStaleClients, client)
	if r.clients[workspace] != client {
		return false
	}
	delete(r.clients, workspace)
	delete(r.clientLastUsed, workspace)
	for id, p := range r.pending {
		if p.client == client {
			r.resolveDecisionLocked(id, p)
		}
	}
	for _, c := range r.chats {
		if c.Workspace == workspace {
			c.loaded = false
			r.clearUsageLocked(c)
			c.usageModel = ""
		}
	}
	return true
}

func (r *Router) retire(workspace string, client *acp.Client) {
	r.mu.Lock()
	retired := r.retireLocked(workspace, client)
	r.mu.Unlock()
	if retired {
		client.Close()
	}
}
