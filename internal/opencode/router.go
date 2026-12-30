package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
	"github.com/warmdev/modex/internal/hoststate"
)

type managedWorkspace struct {
	client    *Client
	synth     *Synthesizer
	decisions *Decisions
	stream    *Stream
}

var versionPattern = regexp.MustCompile(`^v?2\.([0-9]+)\.[0-9]+(?:\+[0-9A-Za-z.-]+)?$`)

// CompatibleVersion reports whether version matches OpenCode 2.x >= 2.4.
func CompatibleVersion(version string) bool {
	match := versionPattern.FindStringSubmatch(strings.TrimSpace(version))
	if match == nil {
		return false
	}
	minor, err := strconv.Atoi(match[1])
	return err == nil && minor >= 4
}

func compatibleVersion(version string) bool {
	return CompatibleVersion(version)
}

type readinessCacheEntry struct {
	at    time.Time
	entry map[string]any
}

type Router struct {
	ctx                  context.Context
	cancel               context.CancelFunc
	binary, cwd, dir     string
	registry             *registry
	loadErr              error
	mu                   sync.Mutex
	closing              bool
	process              *Process
	processCtx           context.Context
	processCancel        context.CancelFunc
	processStarting      chan struct{}
	lastManagedActivity  atomic.Int64
	idleProcessTTL       time.Duration
	idleReaperStarted    bool
	reapWG               sync.WaitGroup
	workspaces           map[string]*managedWorkspace
	externalServicePath  string
	externalCtx          context.Context
	externalCancel       context.CancelFunc
	externalFingerprint  [sha256.Size]byte
	externalBaseURL      string
	externalPassword     string
	externalHTTP         *http.Client
	externalWorkspaces   map[string]*managedWorkspace
	subagents            map[string]subagentRef
	emitFn               atomic.Pointer[func(string, json.RawMessage)]
	readinessTTL         time.Duration
	readinessMu          sync.Mutex
	readinessCache       map[string]readinessCacheEntry
	readinessInflight    map[string]chan struct{}
	readinessWarm        bool
	readinessWG          sync.WaitGroup
	discoveryLock        chan struct{}
	discoveryMu          sync.Mutex
	discoveryTTL         time.Duration
	discoveryAt          time.Time
	discoveryAll         bool
	discoveryScope       string
	discoveryFingerprint [sha256.Size]byte
	discoveryWarm        bool
	discoveryWG          sync.WaitGroup
	streamWG             sync.WaitGroup
	goalWG               sync.WaitGroup
	coordinator          *execution.Coordinator
}

func (r *Router) executionCoordinator() *execution.Coordinator {
	r.mu.Lock()
	c := r.coordinator
	r.mu.Unlock()
	return c
}

// SetExecutionCoordinator attaches a shared cross-runtime coordinator without
// holding Router.mu across Synthesizer.mu (avoiding ABBA lock inversions).
func (r *Router) SetExecutionCoordinator(c *execution.Coordinator) {
	type target struct {
		source string
		path   string
		synth  *Synthesizer
	}
	r.mu.Lock()
	r.coordinator = c
	var targets []target
	for path, w := range r.workspaces {
		if w != nil && w.synth != nil {
			targets = append(targets, target{sourceManaged, path, w.synth})
		}
	}
	for path, w := range r.externalWorkspaces {
		if w != nil && w.synth != nil {
			targets = append(targets, target{sourceExternal, path, w.synth})
		}
	}
	r.mu.Unlock()
	for _, t := range targets {
		r.attachCoordinator(c, t.source, t.path, t.synth)
	}
}

// HasPendingDecision reports whether threadID currently has an unresolved OpenCode permission or form.
func (r *Router) HasPendingDecision(threadID string) bool {
	if r == nil || threadID == "" || r.registry == nil {
		return false
	}
	chat, ok := r.registry.get(threadID)
	if !ok {
		return false
	}
	r.mu.Lock()
	var w *managedWorkspace
	if chat.Source == sourceExternal {
		w = r.externalWorkspaces[chat.Workspace]
	} else {
		w = r.workspaces[chat.Workspace]
	}
	r.mu.Unlock()
	return w != nil && w.decisions != nil && w.decisions.HasPending(chat.Native)
}

// ActivePorts returns the active loopback TCP ports used by OpenCode's managed child
// server and any discovered external service so Vibe Code Studio excludes them from previews.
func (r *Router) ActivePorts() []int {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	var urls []string
	if r.process != nil {
		urls = append(urls, r.process.BaseURL())
	}
	if r.externalBaseURL != "" {
		urls = append(urls, r.externalBaseURL)
	}
	r.mu.Unlock()
	var ports []int
	seen := map[int]bool{}
	for _, raw := range urls {
		u, err := url.Parse(strings.TrimSpace(raw))
		if err != nil {
			continue
		}
		if p, err := strconv.Atoi(u.Port()); err == nil && p >= 1 && p <= 65535 && !seen[p] {
			seen[p] = true
			ports = append(ports, p)
		}
	}
	return ports
}

func (r *Router) attachCoordinator(coord *execution.Coordinator, source, path string, synth *Synthesizer) {
	synth.SetExecutionCoordinator(coord)
	if coord != nil {
		synth.SetCoordinatorKey(func(native string) string {
			if chat, ok := r.findNativeForSource(source, path, native); ok {
				return chat.ID
			}
			return native
		})
	}
}

func NewRouter(ctx context.Context, binary, cwd, dir string) *Router {
	c, cancel := context.WithCancel(ctx)
	r := &Router{
		ctx:                c,
		cancel:             cancel,
		binary:             binary,
		cwd:                cwd,
		dir:                filepath.Join(dir, "opencode"),
		workspaces:         map[string]*managedWorkspace{},
		externalWorkspaces: map[string]*managedWorkspace{},
		subagents:          map[string]subagentRef{},
		discoveryLock:      make(chan struct{}, 1),
	}
	if err := os.Mkdir(r.dir, 0700); err != nil && !os.IsExist(err) {
		r.loadErr = errors.New("cannot create private opencode state")
		return r
	}
	r.registry, r.loadErr = openRegistry(r.dir)
	return r
}
func (r *Router) SetReadinessCacheTTL(ttl time.Duration) {
	r.mu.Lock()
	r.readinessTTL = ttl
	r.mu.Unlock()
}

// SetIdleProcessTTL configures automatic shutdown of the managed `opencode serve`
// process when idle (zero active turns, pending decisions, or native TUI leases).
func (r *Router) SetIdleProcessTTL(ttl time.Duration) {
	r.mu.Lock()
	if ttl < 0 {
		ttl = 0
	}
	r.idleProcessTTL = ttl
	if ttl > 0 && !r.idleReaperStarted && !r.closing && r.ctx != nil && r.ctx.Err() == nil {
		r.idleReaperStarted = true
		r.reapWG.Add(1)
		go r.runIdleReaper(ttl)
	}
	r.mu.Unlock()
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
			r.ReapIdleProcessNow()
		}
	}
}

func (r *Router) setEmit(fn func(string, json.RawMessage)) {
	if fn == nil {
		r.emitFn.Store(nil)
		return
	}
	f := fn
	r.emitFn.Store(&f)
}

func (r *Router) getEmit() func(string, json.RawMessage) {
	if p := r.emitFn.Load(); p != nil {
		return *p
	}
	return nil
}

func (r *Router) touchManagedActivity() {
	r.lastManagedActivity.Store(time.Now().UnixNano())
}

// ReapIdleProcessNow shuts down the managed OpenCode server if it has been idle
// for at least idleProcessTTL with no active work, pending decisions, or native leases.
// It never holds Router.mu across workspace sub-locks (synth, decisions, stream.nativeMu)
// so concurrent callbacks into emitEventForSource cannot trigger ABBA deadlocks.
func (r *Router) ReapIdleProcessNow() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	ttl := r.idleProcessTTL
	lastActivity := r.lastManagedActivity.Load()
	if r.closing || ttl <= 0 || r.process == nil || r.processStarting != nil || lastActivity <= 0 {
		r.mu.Unlock()
		return false
	}
	if time.Since(time.Unix(0, lastActivity)) < ttl {
		r.mu.Unlock()
		return false
	}
	proc := r.process
	ws := make([]*managedWorkspace, 0, len(r.workspaces))
	wsSet := make(map[*managedWorkspace]struct{}, len(r.workspaces))
	for _, w := range r.workspaces {
		if w != nil {
			ws = append(ws, w)
			wsSet[w] = struct{}{}
		}
	}
	r.mu.Unlock()

	for _, w := range ws {
		if w.synth != nil && w.synth.HasActiveWork() {
			return false
		}
		if w.decisions != nil && w.decisions.HasAnyPending() {
			return false
		}
		if w.stream != nil {
			w.stream.nativeMu.Lock()
			busy := false
			for _, watch := range w.stream.native {
				if watch != nil && watch.refs > 0 {
					busy = true
					break
				}
			}
			w.stream.nativeMu.Unlock()
			if busy {
				return false
			}
		}
	}

	r.mu.Lock()
	if r.closing || r.process != proc || r.processStarting != nil || r.lastManagedActivity.Load() != lastActivity || len(r.workspaces) != len(ws) {
		r.mu.Unlock()
		return false
	}
	for _, w := range r.workspaces {
		if w == nil {
			continue
		}
		if _, checked := wsSet[w]; !checked {
			r.mu.Unlock()
			return false
		}
	}
	p := r.process
	pCancel := r.processCancel
	r.process = nil
	r.processCancel = nil
	r.workspaces = map[string]*managedWorkspace{}
	r.mu.Unlock()
	if pCancel != nil {
		pCancel()
	}
	p.CloseIdle()
	return true
}
func (r *Router) WarmReadiness() {
	r.mu.Lock()
	if r.closing || r.readinessTTL <= 0 || r.cwd == "" || r.readinessWarm || r.ctx == nil || r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.readinessWarm = true
	workspace := r.cwd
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
func (r *Router) Close() {
	r.cancel()
	r.mu.Lock()
	r.closing = true
	p := r.process
	pCancel := r.processCancel
	r.process = nil
	r.processCancel = nil
	extCancel := r.externalCancel
	r.mu.Unlock()
	if pCancel != nil {
		pCancel()
	}
	if extCancel != nil {
		extCancel()
	}
	if p != nil {
		p.Close()
	}
	r.reapWG.Wait()
	r.readinessWG.Wait()
	r.discoveryWG.Wait()
	r.goalWG.Wait()
	r.streamWG.Wait()
}

// InvalidateReadinessCache clears cached OpenCode readiness probes.
func (r *Router) InvalidateReadinessCache() {
	if r == nil {
		return
	}
	r.readinessMu.Lock()
	r.readinessCache = map[string]readinessCacheEntry{}
	r.readinessMu.Unlock()
}

// HasActiveTurn reports whether any managed or external OpenCode session has an
// active turn, starting turn, or unresolved permission/form decision.
func (r *Router) HasActiveTurn() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	ws := make([]*managedWorkspace, 0, len(r.workspaces)+len(r.externalWorkspaces))
	for _, w := range r.workspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	for _, w := range r.externalWorkspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	r.mu.Unlock()
	for _, w := range ws {
		if w.synth != nil && (len(w.synth.ActiveSessions()) > 0 || len(w.synth.StartingSessions()) > 0) {
			return true
		}
		if w.decisions != nil && len(w.decisions.Pending()) > 0 {
			return true
		}
	}
	return false
}

// HasAnyPendingDecision reports whether any managed or external OpenCode workspace has an unresolved decision.
func (r *Router) HasAnyPendingDecision() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	ws := make([]*managedWorkspace, 0, len(r.workspaces)+len(r.externalWorkspaces))
	for _, w := range r.workspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	for _, w := range r.externalWorkspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	r.mu.Unlock()
	for _, w := range ws {
		if w.decisions != nil && w.decisions.HasAnyPending() {
			return true
		}
	}
	return false
}

// ActiveNativeCLICount returns the number of active OpenCode native TUI leases held via cli/native.
func (r *Router) ActiveNativeCLICount() int {
	if r == nil {
		return 0
	}
	r.mu.Lock()
	ws := make([]*managedWorkspace, 0, len(r.workspaces)+len(r.externalWorkspaces))
	for _, w := range r.workspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	for _, w := range r.externalWorkspaces {
		if w != nil {
			ws = append(ws, w)
		}
	}
	r.mu.Unlock()
	count := 0
	for _, w := range ws {
		if w.stream == nil {
			continue
		}
		w.stream.nativeMu.Lock()
		for _, watch := range w.stream.native {
			if watch != nil && watch.refs > 0 {
				count++
			}
		}
		w.stream.nativeMu.Unlock()
	}
	return count
}

// IsThreadBusy reports whether an OpenCode conversation has an active turn,
// a turn currently starting, or a pending permission/form decision.
func (r *Router) IsThreadBusy(id string) bool {
	if r == nil || id == "" {
		return false
	}
	chat, ok := r.registry.get(id)
	if !ok {
		return false
	}
	r.mu.Lock()
	w := r.activeWorkspaceLocked(chat.Source, chat.Workspace)
	r.mu.Unlock()
	if w == nil {
		return false
	}
	if w.synth != nil {
		if _, active := w.synth.ActiveTurn(chat.Native); active || w.synth.IsStarting(chat.Native) {
			return true
		}
	}
	if w.decisions != nil && w.decisions.HasPending(chat.Native) {
		return true
	}
	return false
}

func (r *Router) workspaceFor(source, path string) (*managedWorkspace, error) {
	if source == sourceExternal {
		return r.externalWorkspace(path)
	}
	return r.workspace(path)
}

func (r *Router) activeWorkspaceLocked(source, path string) *managedWorkspace {
	if source == sourceExternal {
		return r.externalWorkspaces[path]
	}
	return r.workspaces[path]
}

func (r *Router) newWorkspaceLocked(source, path, baseURL string, httpClient *http.Client, streamCtx context.Context) *managedWorkspace {
	client := NewClient(baseURL, httpClient, path)
	emit := func(method string, raw json.RawMessage) { r.emitEventForSource(source, path, method, raw) }
	synth := NewSynthesizer(path, emit)
	r.attachCoordinator(r.coordinator, source, path, synth)
	synth.ContextWindow = client.ContextWindowForSession
	synth.OnModelSelected = client.RememberSessionModel
	client.SetInboxWaiter(synth.WaitInbox)
	decisions := NewDecisions(path, emit, synth.TurnID, func(ctx context.Context, sid, rid, answer string) error {
		return client.ReplyPermission(ctx, sid, rid, answer)
	})
	decisions.ReplyForm = client.ReplyForm
	synth.OnTurnComplete = decisions.Resolve
	synth.OnTurnSettled = func(st TurnSettlement) { r.onTurnSettled(source, path, st) }
	decisions.OnUnsupportedInput = synth.UnsupportedInput
	stream := NewStream(client, synth, decisions.Handle)
	stream.ScopedPoll = true
	stream.OnScopedPermissions = decisions.reconcileTurn
	stream.Forms = decisions
	// shortcut: poll anchored history until native events reliably identify their turn;
	// still pass session-level usage/settings/catalog/inbox metadata events for live sync.
	stream.Filter = func(typ string, _ json.RawMessage, directory string) bool {
		if directory != "" && !sameWorkspaceDir(directory, path) {
			return false
		}
		switch typ {
		case "session.agent.selected", "session.model.selected", "session.step.ended", "session.usage.updated", "session.compaction.ended",
			"command.updated", "skill.updated", "session.inbox.enqueued", "session.inbox.delivered", "session.execution.started":
			return true
		default:
			return false
		}
	}
	w := &managedWorkspace{client: client, synth: synth, decisions: decisions, stream: stream}
	r.streamWG.Add(1)
	go func() {
		defer r.streamWG.Done()
		_ = stream.Run(streamCtx)
	}()
	return w
}

func (r *Router) workspace(path string) (*managedWorkspace, error) {
	for {
		r.mu.Lock()
		if r.loadErr != nil {
			err := r.loadErr
			r.mu.Unlock()
			return nil, err
		}
		if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
			r.mu.Unlock()
			return nil, errors.New("OpenCode runtime is closed")
		}
		if r.workspaces == nil {
			r.workspaces = map[string]*managedWorkspace{}
		}
		if w := r.workspaces[path]; w != nil {
			r.touchManagedActivity()
			r.mu.Unlock()
			return w, nil
		}
		if r.process != nil {
			pCtx := r.processCtx
			if pCtx == nil {
				pCtx = r.ctx
			}
			w := r.newWorkspaceLocked(sourceManaged, path, r.process.BaseURL(), r.process.Client(), pCtx)
			r.workspaces[path] = w
			r.touchManagedActivity()
			r.mu.Unlock()
			return w, nil
		}
		if waitCh := r.processStarting; waitCh != nil {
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
				return nil, errors.New("OpenCode runtime is closed")
			}
		}
		waitCh := make(chan struct{})
		r.processStarting = waitCh
		binary, cwd, dir, rCtx := r.binary, r.cwd, r.dir, r.ctx
		r.mu.Unlock()

		p, err := StartPersistentProcess(rCtx, binary, cwd, os.Environ(), dir)

		r.mu.Lock()
		r.processStarting = nil
		close(waitCh)
		if err != nil {
			r.mu.Unlock()
			return nil, err
		}
		if r.closing || (r.ctx != nil && r.ctx.Err() != nil) {
			r.mu.Unlock()
			p.Close()
			return nil, errors.New("OpenCode runtime is closed")
		}
		if r.process == nil {
			pCtx, pCancel := context.WithCancel(r.ctx)
			r.process = p
			r.processCtx = pCtx
			r.processCancel = pCancel
		} else {
			p.Close()
		}
		if r.workspaces == nil {
			r.workspaces = map[string]*managedWorkspace{}
		}
		if w := r.workspaces[path]; w != nil {
			r.touchManagedActivity()
			r.mu.Unlock()
			return w, nil
		}
		pCtx := r.processCtx
		if pCtx == nil {
			pCtx = r.ctx
		}
		w := r.newWorkspaceLocked(sourceManaged, path, r.process.BaseURL(), r.process.Client(), pCtx)
		r.workspaces[path] = w
		r.touchManagedActivity()
		r.mu.Unlock()
		return w, nil
	}
}
func (r *Router) findNativeForSource(source, workspace, native string) (registeredChat, bool) {
	if native == "" || r.registry == nil {
		return registeredChat{}, false
	}
	r.registry.mu.Lock()
	defer r.registry.mu.Unlock()
	for _, v := range r.registry.chats {
		if v.Dismissed {
			continue
		}
		if v.Source == source && v.Workspace == workspace && v.Native == native {
			return v, true
		}
	}
	return registeredChat{}, false
}
func (r *Router) emitEvent(workspace, method string, raw json.RawMessage) {
	r.emitEventForSource(sourceManaged, workspace, method, raw)
}
func (r *Router) emitEventForSource(source, workspace, method string, raw json.RawMessage) {
	if source == sourceManaged {
		r.touchManagedActivity()
	}
	var p map[string]any
	if json.Unmarshal(raw, &p) != nil {
		return
	}
	native, _ := p["threadId"].(string)
	if native == "" {
		native, _ = p["thread_id"].(string)
	}
	if native == "" {
		if id, ok := p["decision_id"].(string); ok {
			native = strings.SplitN(id, "/", 2)[0]
		}
	}
	chat, ok := r.findNativeForSource(source, workspace, native)
	if ok {
		if (method == "item/started" || method == "item/completed") {
			if item, ok := p["item"].(map[string]any); ok && item["type"] == "agentActivity" {
				r.rewriteSubagentTargets(chat, item["targets"])
			}
		}
		if _, ok := p["threadId"]; ok {
			p["threadId"] = chat.ID
		}
		if _, ok := p["thread_id"]; ok {
			p["thread_id"] = chat.ID
		}
		if id, ok := p["decision_id"].(string); ok && strings.HasPrefix(id, native+"/") {
			p["decision_id"] = chat.ID + strings.TrimPrefix(id, native)
		}
	} else if sub, ok := r.findSubagentNativeForSource(source, workspace, native); ok {
		if _, ok := p["threadId"]; ok {
			p["threadId"] = sub.ID
		}
		if _, ok := p["thread_id"]; ok {
			p["thread_id"] = sub.ID
		}
	} else {
		return
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		return
	}
	if emit := r.getEmit(); emit != nil {
		emit(method, encoded)
	}
}
func canonicalWorkspace(path string) (string, error) {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\x00") || len(path) > 32768 {
		return "", errors.New("invalid workspace")
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", errors.New("workspace is unavailable")
	}
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return "", errors.New("workspace is unavailable")
	}
	return path, nil
}

func canonicalWorkspaceAllowDeleted(path string) string {
	if !filepath.IsAbs(path) || strings.ContainsAny(path, "\r\n\x00") || len(path) > 32768 {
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
func sameWorkspaceDir(reported, target string) bool {
	if reported == target {
		return true
	}
	if reported == "" || target == "" {
		return false
	}
	p, err := canonicalWorkspace(reported)
	if err != nil {
		return false
	}
	if p == target {
		return true
	}
	t, err := canonicalWorkspace(target)
	return err == nil && p == t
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
	entry := map[string]any{
		"id":    "opencode",
		"label": "OpenCode",
		"ready": false,
		"capabilities": []string{
			"session_lifecycle",
			"session_rename",
			"session_status",
			"plan_mode",
			"session_modes",
			"goals",
			"permission_profiles",
			"slash_commands",
			"native_commands",
			"attachments",
			"steer",
			"steer_attachments",
			"context_usage",
			"live_token_usage",
			"turn_model_override",
			"requires_start_model",
			"provider_model_disambiguation",
			"archived_list",
			"subagents",
			"workspace_files",
		},
	}
	r.mu.Lock()
	ttl := r.readinessTTL
	defaultWS := r.cwd
	r.mu.Unlock()
	if workspace == "" {
		workspace = defaultWS
	}
	path, err := canonicalWorkspace(workspace)
	if err != nil {
		entry["reason"] = "Workspace is unavailable"
		return entry
	}
	if ttl > 0 {
		r.readinessMu.Lock()
		if cached, ok := r.readinessCache[path]; ok && time.Since(cached.at) < ttl {
			out := cloneReadiness(cached.entry)
			r.readinessMu.Unlock()
			return out
		}
		waitCh := r.readinessInflight[path]
		if waitCh == nil {
			waitCh = make(chan struct{})
			if r.readinessInflight == nil {
				r.readinessInflight = map[string]chan struct{}{}
			}
			r.readinessInflight[path] = waitCh
			r.readinessMu.Unlock()
			defer func() {
				r.readinessMu.Lock()
				if r.readinessInflight[path] == waitCh {
					delete(r.readinessInflight, path)
				}
				r.readinessMu.Unlock()
				close(waitCh)
			}()
		} else {
			r.readinessMu.Unlock()
			select {
			case <-waitCh:
				r.readinessMu.Lock()
				if cached, ok := r.readinessCache[path]; ok && time.Since(cached.at) < ttl {
					out := cloneReadiness(cached.entry)
					r.readinessMu.Unlock()
					return out
				}
				r.readinessMu.Unlock()
			case <-ctx.Done():
				entry["reason"] = "OpenCode API is unavailable or incompatible"
				return entry
			}
		}
	}
	w, err := r.workspace(path)
	if err != nil {
		entry["reason"] = "OpenCode runtime is unavailable"
		return entry
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	info, err := w.client.Info(ctx)
	if err != nil {
		entry["reason"] = "OpenCode API is unavailable or incompatible"
		return entry
	}
	if !compatibleVersion(info.Version) {
		entry["reason"] = "OpenCode 2.4 or newer in the 2.x series is required"
		return entry
	}
	models, err := w.client.ListModels(ctx)
	if err != nil {
		entry["reason"] = "OpenCode model API is unavailable or incompatible"
		return entry
	}
	for _, m := range models {
		if m.ProviderID != "" && m.ModelID != "" {
			entry["ready"] = true
			if ttl > 0 {
				r.readinessMu.Lock()
				if r.readinessCache == nil {
					r.readinessCache = map[string]readinessCacheEntry{}
				}
				r.readinessCache[path] = readinessCacheEntry{at: time.Now(), entry: cloneReadiness(entry)}
				r.readinessMu.Unlock()
			}
			return entry
		}
	}
	entry["reason"] = "Configure an OpenCode provider and model on the host"
	return entry
}
func (r *Router) Threads() []map[string]any {
	return r.ThreadsFiltered(false)
}

func (r *Router) ThreadsFiltered(archived bool) []map[string]any {
	out := []map[string]any{}
	if r.registry == nil {
		return out
	}
	r.registry.mu.Lock()
	defer r.registry.mu.Unlock()
	type item struct {
		m  map[string]any
		ts int64
		id string
	}
	items := make([]item, 0, len(r.registry.chats))
	for _, v := range r.registry.chats {
		if v.Dismissed || v.Archived != archived {
			continue
		}
		m := map[string]any{"id": v.ID, "cwd": v.Workspace, "agent": "opencode"}
		if v.Name != "" {
			m["name"] = v.Name
		}
		if v.Project != "" {
			m["projectId"] = v.Project
		}
		if v.Projectless {
			m["projectless"] = true
		}
		if v.UpdatedAt > 0 {
			m["updated_at"] = v.UpdatedAt / 1000
			m["updated_at_ms"] = v.UpdatedAt
		}
		items = append(items, item{m: m, ts: v.UpdatedAt, id: v.ID})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].ts != items[j].ts {
			return items[i].ts > items[j].ts
		}
		return items[i].id < items[j].id
	})
	for _, it := range items {
		out = append(out, it.m)
	}
	return out
}
func (r *Router) Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error) {
	return r.handleInternal(ctx, cmd, emit, false, 0)
}

func (r *Router) handleInternal(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage), autoGoal bool, expectedGoalGen uint64) (any, bool, error) {
	p := map[string]json.RawMessage{}
	if len(cmd.Params) > 0 && string(cmd.Params) != "null" && (json.Unmarshal(cmd.Params, &p) != nil || p == nil) {
		return nil, true, errors.New("params must be an object")
	}
	str := func(k string) string { var s string; _ = json.Unmarshal(p[k], &s); return s }
	agent := str("agent")
	id := str("thread_id")
	decision := str("decision_id")
	if cmd.Method == "client/attached" {
		r.setEmit(emit)
		r.mu.Lock()
		ws := make([]*managedWorkspace, 0, len(r.workspaces)+len(r.externalWorkspaces))
		for _, w := range r.workspaces {
			ws = append(ws, w)
		}
		for _, w := range r.externalWorkspaces {
			ws = append(ws, w)
		}
		r.mu.Unlock()
		if string(p["attached"]) == "true" {
			for _, w := range ws {
				w.decisions.Replay(true)
			}
		}
		return nil, false, nil
	}
	if strings.HasPrefix(id, subagentPrefix) || strings.HasPrefix(decision, subagentPrefix) {
		r.setEmit(emit)
		if r.loadErr != nil {
			return nil, true, r.loadErr
		}
		return r.handleSubagentRead(ctx, cmd, p, id, emit)
	}
	if !(cmd.Method == "threads/start" && agent == "opencode") && !(cmd.Method == "models/list" && agent == "opencode") && !strings.HasPrefix(id, "oc:") && !strings.HasPrefix(decision, "oc:") {
		return nil, false, nil
	}
	r.setEmit(emit)
	if r.loadErr != nil {
		return nil, true, r.loadErr
	}
	workspace := r.cwd
	project := ""
	standalone := false
	var chat registeredChat
	if id != "" || decision != "" {
		key := id
		if key == "" {
			key = strings.SplitN(decision, "/", 2)[0]
		}
		var ok bool
		chat, ok = r.registry.get(key)
		if !ok {
			return nil, true, errors.New("OpenCode session not found")
		}
		workspace = chat.Workspace
		if raw, ok := p["workspace"]; ok {
			var supplied string
			if json.Unmarshal(raw, &supplied) != nil {
				return nil, true, errors.New("invalid workspace")
			}
			path, err := canonicalWorkspace(supplied)
			if err != nil {
				cleanWS := canonicalWorkspaceAllowDeleted(supplied)
				if (cmd.Method == "threads/delete" || cmd.Method == "threads/read" || cmd.Method == "threads/turn_activity") &&
					(filepath.Clean(supplied) == filepath.Clean(workspace) || (cleanWS != "" && cleanWS == filepath.Clean(workspace))) {
					path = workspace
				} else {
					return nil, true, errors.New("thread outside workspace")
				}
			}
			if path != workspace {
				return nil, true, errors.New("thread outside workspace")
			}
		}
		if cmd.Method == "threads/goal/get" || cmd.Method == "threads/goal/set" || cmd.Method == "threads/goal/clear" {
			return r.handleGoalCommand(ctx, chat, cmd.Method, p, emit)
		}
		if id != "" {
			p["thread_id"], _ = json.Marshal(chat.Native)
		}
		if decision != "" {
			p["decision_id"], _ = json.Marshal(chat.Native + strings.TrimPrefix(decision, chat.ID))
		}
	} else {
		if raw, ok := p["workspace"]; ok {
			if json.Unmarshal(raw, &workspace) != nil {
				return nil, true, errors.New("invalid workspace")
			}
		}
		if raw, ok := p["standalone"]; ok && (string(raw) == "null" || json.Unmarshal(raw, &standalone) != nil) {
			return nil, true, errors.New("standalone must be boolean")
		}
		if standalone {
			if _, ok := p["workspace"]; ok {
				return nil, true, errors.New("standalone cannot specify workspace")
			}
			if _, ok := p["project_id"]; ok {
				return nil, true, errors.New("standalone cannot specify project_id")
			}
			var err error
			workspace, err = hoststate.StandaloneDir()
			if err != nil {
				return nil, true, err
			}
			if err := os.MkdirAll(workspace, 0700); err != nil {
				return nil, true, err
			}
			delete(p, "standalone")
		}
		var err error
		workspace, err = canonicalWorkspace(workspace)
		if err != nil {
			return nil, true, err
		}
		project = str("project_id")
	}
	delete(p, "agent")
	delete(p, "project_id")
	if cmd.Method != "decision/respond" {
		p["workspace"], _ = json.Marshal(workspace)
	}
	if cmd.Method == "models/list" {
		delete(p, "workspace")
	}
	encoded, _ := json.Marshal(p)
	cmd.Params = encoded
	if cmd.Method == "threads/archive" || cmd.Method == "threads/unarchive" {
		return r.handleArchive(chat, cmd.Method)
	}
	w, err := r.workspaceFor(chat.Source, workspace)
	if err != nil {
		if cmd.Method == "threads/delete" && chat.Source == sourceExternal && errors.Is(err, errExternalServiceMissing) {
			return r.handleOfflineExternalDelete(chat, p)
		}
		return nil, true, err
	}
	switch cmd.Method {
	case "threads/rename", "threads/delete", "threads/fork":
		return r.handleLifecycle(ctx, w, chat, cmd.Method, p, emit)
	}
	call := func(ctx context.Context, method string, params any, emit func(string, json.RawMessage)) (json.RawMessage, error) {
		values, _ := params.(map[string]any)
		sid, _ := values["sessionID"].(string)
		if method == "decision/respond" {
			if err := w.decisions.Answer(ctx, stringParam(values, "decisionID"), values["result"].(json.RawMessage)); err != nil {
				return nil, err
			}
			return json.RawMessage(`{"delivered":true}`), nil
		}
		var beforeCoord *execution.Coordinator
		var beforeEv execution.TurnEvent
		beforeStarted := false
		turnDispatched := false
		if method == "turn/start" {
			defer func() {
				if beforeStarted && !turnDispatched && beforeCoord != nil {
					beforeCoord.CancelBeforeStart(beforeEv)
				}
			}()
			if _, active := w.synth.ActiveTurn(sid); active || (autoGoal && w.synth.IsStarting(sid)) {
				if autoGoal {
					return nil, goal.ErrSuperseded
				}
				return nil, errors.New("turn is already active")
			}
			if autoGoal && w.decisions != nil && w.decisions.HasPending(sid) {
				return nil, goal.ErrSuperseded
			}
			r.mu.Lock()
			beforeCoord = r.coordinator
			r.mu.Unlock()
			if beforeCoord != nil {
				beforeEv = execution.TurnEvent{
					ThreadID:  chat.ID,
					Runtime:   "opencode",
					Workspace: workspace,
					Summary:   stringParam(values, "text"),
				}
				if err := beforeCoord.CheckAndBeforeStart(ctx, beforeEv); err != nil {
					return nil, err
				}
				beforeStarted = true
			}
			done := w.synth.BeginStart(sid)
			defer done()
			permissions, err := w.client.ListPermissions(ctx, sid)
			if err != nil {
				return nil, errors.New("cannot verify pending OpenCode requests")
			}
			forms, err := w.client.listForms(ctx, sid)
			if err != nil {
				return nil, errors.New("cannot verify pending OpenCode requests")
			}
			if err = w.decisions.excludeExisting(sid, permissions, forms); err != nil {
				return nil, err
			}
			if autoGoal {
				cur, ok := r.registry.get(chat.ID)
				if !ok || cur.Archived || cur.Goal == nil || cur.Goal.Status != "active" || cur.Goal.Gen != expectedGoalGen {
					return nil, goal.ErrSuperseded
				}
			}
		}
		if method == "turn/steer" {
			steerRes, steerErr := SteerTurn(ctx, w.client, w.synth, sid, stringParam(values, "turnID"), workspace, params, emit)
			if steerErr == nil && chat.ID != "" {
				r.registry.touch(chat.ID, time.Now().UnixMilli())
			}
			return steerRes, steerErr
		}
		if method == "turn/interrupt" {
			return InterruptTurn(ctx, w.client, w.synth, sid, stringParam(values, "turnID"), params, emit)
		}
		if method == callSessionAgent && w.decisions != nil && w.decisions.HasPending(stringParam(values, "id")) {
			return nil, errors.New("cannot change mode while a decision is pending")
		}
		if method == callSessionPermissions && w.decisions != nil && w.decisions.HasPending(stringParam(values, "id")) {
			return nil, errors.New("cannot change permissions while a turn or decision is active")
		}
		raw, err := w.client.Call(ctx, method, params, emit)
		if err != nil {
			return nil, err
		}
		turnDispatched = true
		if method == "turn/start" {
			if chat.ID != "" {
				r.registry.touch(chat.ID, time.Now().UnixMilli())
				if autoGoal {
					_, _ = r.registry.updateGoal(chat.ID, func(cur registeredChat) (*goal.Record, error) {
						if cur.Goal == nil || cur.Goal.Status != "active" || cur.Goal.Gen != expectedGoalGen {
							return nil, goal.ErrSuperseded
						}
						cur.Goal.AutoTurns++
						return cur.Goal, nil
					})
				} else {
					_, _ = r.registry.updateGoal(chat.ID, func(cur registeredChat) (*goal.Record, error) {
						if cur.Goal == nil || cur.Goal.Status != "active" {
							return nil, errNoGoal
						}
						cur.Goal.AutoTurns = 0
						cur.Goal.Gen++
						return cur.Goal, nil
					})
				}
			}
			var v struct {
				AnchorBeforeID string `json:"anchorBeforeId"`
				Turn           struct {
					ID     string `json:"id"`
					Status string `json:"status"`
				} `json:"turn"`
			}
			if json.Unmarshal(raw, &v) == nil && v.Turn.ID != "" && v.Turn.Status != "completed" {
				w.synth.StartTurnWithAnchor(sid, v.Turn.ID, workspace, v.AnchorBeforeID)
			}
		}
		return raw, nil
	}
	if w.stream != nil && (cmd.Method == "turn/start" || cmd.Method == "turn/steer") {
		opMu := w.stream.nativeSessionLock(chat.Native)
		opMu.Lock()
		defer opMu.Unlock()
		if err := w.stream.reconcileNativeLocked(ctx, chat.Native); err != nil {
			return nil, true, err
		}
	}
	forward := func(method string, raw json.RawMessage) { r.emitEventForSource(chat.Source, workspace, method, raw) }
	value, err := handleEvents(ctx, workspace, cmd, call, forward, w.synth)
	if err != nil {
		return nil, true, err
	}
	if cmd.Method == "threads/commands" {
		result, ok := value.(map[string]any)
		if !ok {
			return nil, true, errors.New("invalid commands response")
		}
		result["thread_id"] = chat.ID
		return result, true, nil
	}
	if cmd.Method == "threads/start" || cmd.Method == "threads/read" || cmd.Method == "threads/resume" || cmd.Method == "threads/status" || cmd.Method == "threads/mode" || cmd.Method == "threads/permissions" {
		result, ok := value.(map[string]any)
		if !ok {
			return nil, true, errors.New("invalid thread response")
		}
		if cmd.Method == "threads/permissions" && result["thread"] == nil {
			return result, true, nil
		}
		threadHost := result
		if cmd.Method == "threads/status" {
			sess, ok := result["session"].(map[string]any)
			if !ok {
				return nil, true, errors.New("invalid session response")
			}
			threadHost = sess
		}
		thread, ok := threadHost["thread"].(map[string]any)
		if !ok {
			return nil, true, errors.New("invalid thread response")
		}
		if cmd.Method == "threads/start" {
			native, _ := thread["id"].(string)
			chat, err = r.registry.add(native, workspace, project, standalone)
			if err != nil {
				return nil, true, err
			}
			r.registry.touch(chat.ID, time.Now().UnixMilli())
		}
		thread["id"] = chat.ID
		thread["agent"] = "opencode"
		if name, _ := thread["name"].(string); strings.TrimSpace(name) != "" && chat.Name != name {
			if updated, err := r.registry.setName(chat.ID, strings.TrimSpace(name)); err == nil {
				chat = updated
			}
		} else if chat.Name != "" {
			thread["name"] = chat.Name
		}
		delete(thread, "projectId")
		if chat.Project != "" {
			thread["projectId"] = chat.Project
		}
		if chat.Projectless {
			thread["projectless"] = true
		}
		if cmd.Method == "threads/read" {
			anyActiveSubagent := false
			if msgs, ok := result["messages"].([]map[string]any); ok {
				for _, entry := range msgs {
					if entry["role"] != "agent_activity" {
						continue
					}
					if item, ok := entry["activity_item"].(map[string]any); ok {
						if r.rewriteSubagentTargets(chat, item["targets"]) {
							anyActiveSubagent = true
						}
					}
				}
			}
			if anyActiveSubagent && w.stream != nil {
				activeTurnID, _ := result["active_turn_id"].(string)
				w.stream.WatchParentSubagents(chat.Native, workspace, activeTurnID)
			}
			// If threads/read detected an autonomous wake-up while synth still holds
			// a completed turn (e.g. missed SSE session.execution.started), re-arm the
			// background wake reconciler so streaming and Stop work cleanly.
			// When waiting_subagents, WatchParentSubagents above already tracks children
			// and any subsequent wake-up without falsely adopting a busy turn early.
			if active, _ := result["active_turn"].(bool); active && w.stream != nil && result["execution_phase"] != string(execution.PhaseWaitingSubagents) {
				if _, running := w.synth.ActiveTurn(chat.Native); !running && !w.synth.IsStarting(chat.Native) {
					w.stream.queueWakeSession(chat.Native, workspace)
				}
			}
		}
		return result, true, nil
	}
	return value, true, nil
}
