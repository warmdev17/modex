package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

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

// DiscoverProjects returns unique existing workspaces seen in ~/.claude/projects
// and active cached Claude Code chats for Modex's read-only external project overlay.
func (r *Router) DiscoverProjects(ctx context.Context) ([]DiscoveredProject, error) {
	_ = r.DiscoverThreads(ctx, r.workspace, true)
	r.mu.Lock()
	metas := make(map[string]sessionMeta, len(r.metas))
	for k, v := range r.metas {
		metas[k] = v
	}
	latest := make(map[string]int64)
	hasActive := make(map[string]bool)
	hasChat := make(map[string]bool)
	for _, c := range r.chats {
		if c.Workspace == "" {
			continue
		}
		canon, err := hoststate.CanonicalPath(c.Workspace)
		if err != nil {
			continue
		}
		hasChat[canon] = true
		if c.Deleted || c.Archived {
			continue
		}
		hasActive[canon] = true
		if cur, ok := latest[canon]; !ok || c.UpdatedAt > cur {
			latest[canon] = c.UpdatedAt
		}
	}
	r.mu.Unlock()

	for _, p := range sortedProjectPaths(metas) {
		canon, err := hoststate.CanonicalPath(p.Path)
		if err != nil {
			continue
		}
		// Skip workspaces where every known chat has been explicitly deleted/archived.
		if hasChat[canon] && !hasActive[canon] {
			continue
		}
		if cur, ok := latest[canon]; !ok || p.UpdatedAt > cur {
			latest[canon] = p.UpdatedAt
		}
	}

	out := make([]DiscoveredProject, 0, len(latest))
	for p, updatedAt := range latest {
		if filepath.Dir(p) == p || hoststate.IsStandaloneWorkspace(p) {
			continue
		}
		if st, err := os.Stat(p); err != nil || !st.IsDir() {
			continue
		}
		out = append(out, DiscoveredProject{Path: p, UpdatedAt: updatedAt})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].Path < out[j].Path
	})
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
