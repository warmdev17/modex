package antigravity

import (
	"context"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/hoststate"
)

// DiscoveredProject represents a workspace discovered from active Antigravity chats.
type DiscoveredProject struct {
	Path      string
	UpdatedAt int64
}

// DiscoverProjects returns unique existing workspaces from cached/persisted
// non-deleted, non-archived Antigravity chats for Modex's read-only external
// project overlay. Never spawns ACP discovery so projects/list and threads/list
// stay non-blocking even when Antigravity is slow or offline.
func (r *Router) DiscoverProjects(_ context.Context) ([]DiscoveredProject, error) {
	if r == nil {
		return nil, nil
	}
	r.mu.Lock()
	latest := make(map[string]int64)
	for _, c := range r.chats {
		if c == nil || c.Deleted || c.Archived || strings.TrimSpace(c.Workspace) == "" {
			continue
		}
		canon, err := hoststate.CanonicalPath(c.Workspace)
		if err != nil || filepath.Dir(canon) == canon || hoststate.IsStandaloneWorkspace(canon) {
			continue
		}
		ts := effectiveChatUpdatedAtMs(c)
		if cur, ok := latest[canon]; !ok || ts > cur {
			latest[canon] = ts
		}
	}
	r.mu.Unlock()

	out := make([]DiscoveredProject, 0, len(latest))
	for p, updatedAt := range latest {
		st, err := os.Stat(p)
		if err != nil || !st.IsDir() {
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

type nativeSessionKey struct{ workspace, id string }

// DiscoverThreads adopts native metadata without using the live chat clients.
func (r *Router) DiscoverThreads(ctx context.Context, workspace string, all bool) error {
	return r.PrepareThreadDiscovery()(ctx, workspace, all)
}

// PrepareThreadDiscovery captures the SSH environment in command order.
func (r *Router) PrepareThreadDiscovery() func(context.Context, string, bool) error {
	r.mu.Lock()
	env := r.childEnvironment()
	r.mu.Unlock()
	return func(ctx context.Context, workspace string, all bool) error {
		return r.discoverThreads(ctx, workspace, all, env)
	}
}

// WarmDiscovery pre-warms the discovery cache in the background at startup.
func (r *Router) WarmDiscovery() {
	r.mu.Lock()
	if r.discoveryTTL <= 0 || r.workspace == "" {
		r.mu.Unlock()
		return
	}
	workspace := r.workspace
	env := r.childEnvironment()
	r.mu.Unlock()
	r.startBackgroundDiscovery(workspace, true, env, strings.Join(env, "\x00"), false, false)
}

func (r *Router) lockDiscovery(ctx context.Context) error {
	select {
	case r.discoveryLock <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}

func (r *Router) stopDiscoveryIdleTimerLocked() {
	r.discoveryIdleGen++
	if r.discoveryIdleTimer != nil {
		r.discoveryIdleTimer.Stop()
		r.discoveryIdleTimer = nil
	}
}

func (r *Router) armDiscoveryIdleTimer(client *acp.Client) {
	r.mu.Lock()
	ttl := r.discoveryIdleTTL
	if ttl <= 0 || r.closing || r.ctx == nil || r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.stopDiscoveryIdleTimerLocked()
	gen := r.discoveryIdleGen
	var timer *time.Timer
	timer = time.AfterFunc(ttl, func() {
		r.mu.Lock()
		if r.discoveryIdleGen != gen || r.discoveryIdleTimer != timer || r.closing {
			r.mu.Unlock()
			return
		}
		r.discoveryIdleTimer = nil
		r.mu.Unlock()
		select {
		case r.discoveryLock <- struct{}{}:
			defer func() { <-r.discoveryLock }()
			r.mu.Lock()
			ok := r.discoveryIdleGen == gen && !r.closing
			r.mu.Unlock()
			if ok && r.discoveryClient == client {
				r.retireDiscoveryClientLocked(client, false)
			}
		default:
			// Discovery currently active; leave timer cleared until it finishes.
		}
	})
	r.discoveryIdleTimer = timer
	r.mu.Unlock()
}

func (r *Router) closeDiscoveryClient() {
	r.mu.Lock()
	r.stopDiscoveryIdleTimerLocked()
	r.mu.Unlock()
	r.discoveryLock <- struct{}{}
	client := r.discoveryClient
	r.discoveryClient = nil
	r.discoveryWorkspace = ""
	r.discoveryEnvKey = ""
	<-r.discoveryLock
	if client != nil {
		client.Close()
	}
}

func (r *Router) acquireDiscoveryClient(ctx context.Context, workspace string, all bool, env []string, envKey string) (*acp.Client, error) {
	r.mu.Lock()
	r.stopDiscoveryIdleTimerLocked()
	stale := r.discoveryClientStale
	r.discoveryClientStale = false
	r.mu.Unlock()
	if !stale && r.discoveryClient != nil && r.discoveryEnvKey == envKey && (all || r.discoveryWorkspace == workspace) {
		return r.discoveryClient, nil
	}
	if old := r.discoveryClient; old != nil {
		r.discoveryClient = nil
		r.discoveryWorkspace = ""
		r.discoveryEnvKey = ""
		go old.CloseImmediate()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	client, err := acp.StartWithEnvironment(r.ctx, r.binary, workspace, env, nil, nil)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	r.discoveryClient = client
	r.discoveryWorkspace = workspace
	r.discoveryEnvKey = envKey
	return client, nil
}

func (r *Router) retireDiscoveryClientLocked(client *acp.Client, async bool) {
	if r.discoveryClient == client {
		r.discoveryClient = nil
		r.discoveryWorkspace = ""
		r.discoveryEnvKey = ""
	}
	if client != nil {
		if async {
			go client.CloseImmediate()
		} else {
			client.Close()
		}
	}
}

func (r *Router) startBackgroundDiscovery(workspace string, all bool, env []string, envKey string, force, invalidateOnError bool) {
	r.mu.Lock()
	if r.closing || r.discoveryRefreshing || r.ctx.Err() != nil {
		r.mu.Unlock()
		return
	}
	r.discoveryRefreshing = true
	r.discoveryWG.Add(1)
	r.mu.Unlock()
	go func() {
		defer r.discoveryWG.Done()
		defer func() {
			r.mu.Lock()
			r.discoveryRefreshing = false
			r.mu.Unlock()
		}()
		ws, err := canonical(workspace)
		if err != nil {
			return
		}
		err = r.discoverThreadsSync(r.ctx, ws, all, env, envKey, force)
		if err != nil && invalidateOnError && r.ctx.Err() == nil {
			r.mu.Lock()
			r.discoveryAt = nil
			r.mu.Unlock()
		}
	}()
}

func (r *Router) discoverThreads(ctx context.Context, workspace string, all bool, env []string) error {
	r.checkBinaryUpdated()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	workspace, err := canonical(workspace)
	if err != nil {
		return err
	}
	if r.loadErr != nil {
		return r.loadErr
	}
	envKey := strings.Join(env, "\x00")
	if stale, refreshAll, ok := r.discoveryCacheHit(workspace, all, envKey); ok {
		if stale {
			r.startBackgroundDiscovery(workspace, refreshAll, env, envKey, true, true)
		}
		return nil
	}
	return r.discoverThreadsSync(ctx, workspace, all, env, envKey, false)
}

func (r *Router) discoverThreadsSync(ctx context.Context, workspace string, all bool, env []string, envKey string, force bool) error {
	const (
		maxPages      = 100
		maxCandidates = 10_000
	)
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.loadErr != nil {
		return r.loadErr
	}
	if err := r.lockDiscovery(ctx); err != nil {
		return err
	}
	defer func() { <-r.discoveryLock }()
	if err := r.ctx.Err(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if !force {
		if _, _, ok := r.discoveryCacheHit(workspace, all, envKey); ok {
			return nil
		}
	}
	r.mu.Lock()
	startEpoch := r.binaryEpoch
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
	client, err := r.acquireDiscoveryClient(ctx, workspace, all, env, envKey)
	if err != nil {
		return err
	}
	// Cancel an in-flight discovery by closing only the dedicated discovery client.
	stopCancel := context.AfterFunc(ctx, func() { client.CloseImmediate() })
	keepWarm := false
	defer func() {
		stopCancel()
		if !keepWarm {
			r.retireDiscoveryClientLocked(client, ctx.Err() != nil)
			return
		}
		r.armDiscoveryIdleTimer(client)
	}()
	if !client.Info().LoadSession {
		return errors.New("Antigravity ACP does not advertise session loading")
	}

	type canonicalResult struct {
		path string
		ok   bool
	}
	canonicalCache := make(map[string]canonicalResult)
	resolveCWD := func(raw string) (string, bool) {
		if res, found := canonicalCache[raw]; found {
			return res.path, res.ok
		}
		p, err := canonical(raw)
		res := canonicalResult{path: p, ok: err == nil}
		canonicalCache[raw] = res
		return res.path, res.ok
	}

	staged := make(map[nativeSessionKey]string)
	seenCursors := make(map[[sha256.Size]byte]struct{})
	cursor := ""
	candidates := 0
	for range maxPages {
		page, err := client.ListAll(ctx, cursor)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		for _, session := range page.Sessions {
			if err := ctx.Err(); err != nil {
				return err
			}
			if !valid(session.ID) {
				continue
			}
			cwd, ok := resolveCWD(session.CWD)
			if !ok || (!all && cwd != workspace) {
				continue
			}
			candidates++
			if candidates > maxCandidates {
				return errors.New("Antigravity session discovery exceeds the candidate limit")
			}
			key := nativeSessionKey{cwd, session.ID}
			if _, exists := staged[key]; !exists {
				staged[key] = title(session.Title)
			}
		}
		cursor = page.NextCursor
		if cursor == "" {
			if err := r.adoptDiscovered(ctx, staged); err != nil {
				return err
			}
			r.markDiscoveryFresh(workspace, all, envKey, startEpoch)
			keepWarm = true
			return nil
		}
		digest := sha256.Sum256([]byte(cursor))
		if _, exists := seenCursors[digest]; exists {
			return errors.New("repeated Antigravity session cursor")
		}
		seenCursors[digest] = struct{}{}
	}
	return errors.New("Antigravity session discovery exceeds the page limit")
}

func (r *Router) adoptDiscovered(ctx context.Context, staged map[nativeSessionKey]string) error {
	if err := r.lockRegistration(ctx); err != nil {
		return err
	}
	defer func() { <-r.registration }()
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := r.ctx.Err(); err != nil {
		return err
	}
	for _, c := range r.chats {
		delete(staged, nativeSessionKey{c.Workspace, c.Native})
	}
	if len(staged) == 0 {
		return nil
	}
	additions := make(map[string]*chat, len(staged))
	for key, name := range staged {
		id, err := uid()
		if err != nil {
			return err
		}
		id = prefix + id
		if r.chats[id] != nil || additions[id] != nil {
			return errors.New("duplicate Antigravity conversation ID")
		}
		additions[id] = &chat{record: record{ID: id, Native: key.id, Workspace: key.workspace, Name: name}}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for id, c := range additions {
		r.setChatLocked(c)
		_ = id
	}
	if err := r.saveLocked(); err != nil {
		for id := range additions {
			r.deleteChatLocked(id)
		}
		return err
	}
	return nil
}

// Native session creation can become visible before its Modex record is saved.
func (r *Router) lockRegistration(ctx context.Context) error {
	select {
	case r.registration <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// HasFreshDiscovery reports whether a valid discovery cache entry already covers
// workspace (or all workspaces) without spawning ACP discovery.
func (r *Router) HasFreshDiscovery(workspace string, all bool) bool {
	if r == nil {
		return false
	}
	ws, err := canonical(workspace)
	if err != nil {
		return false
	}
	r.mu.Lock()
	env := r.childEnvironment()
	r.mu.Unlock()
	_, _, ok := r.discoveryCacheHit(ws, all, strings.Join(env, "\x00"))
	return ok
}

func (r *Router) discoveryCacheHit(workspace string, all bool, envKey string) (stale bool, refreshAll bool, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discoveryTTL <= 0 || len(r.discoveryAt) == 0 {
		return false, false, false
	}
	now := time.Now()
	curEpoch := r.binaryEpoch
	var newest time.Time
	found := false
	matchedAll := false
	if !all {
		if entry, exists := r.discoveryAt[discoveryCacheKey{workspace: workspace, all: false}]; exists && entry.envKey == envKey && entry.epoch == curEpoch && now.Sub(entry.at) < r.discoveryTTL {
			newest = entry.at
			found = true
		}
	}
	// An all-workspaces scan satisfies both global and single-workspace listings.
	for k, entry := range r.discoveryAt {
		if k.all && entry.envKey == envKey && entry.epoch == curEpoch && now.Sub(entry.at) < r.discoveryTTL && (!found || entry.at.After(newest)) {
			newest = entry.at
			found = true
			matchedAll = true
		}
	}
	if !found {
		return false, false, false
	}
	return now.Sub(newest) >= r.discoveryTTL/2, all || matchedAll, true
}

func (r *Router) markDiscoveryFresh(workspace string, all bool, envKey string, startEpoch uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discoveryTTL <= 0 || r.binaryEpoch != startEpoch {
		return
	}
	if r.discoveryAt == nil {
		r.discoveryAt = make(map[discoveryCacheKey]discoveryCacheEntry)
	}
	r.discoveryAt[discoveryCacheKey{workspace: workspace, all: all}] = discoveryCacheEntry{at: time.Now(), envKey: envKey, epoch: startEpoch}
}
