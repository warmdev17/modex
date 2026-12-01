package antigravity

import (
	"context"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/acp"
)

type nativeSessionKey struct{ workspace, id string }

// DiscoverThreads adopts native metadata without using the live chat clients.
func (r *Router) DiscoverThreads(ctx context.Context, workspace string, all bool) error {
	return r.PrepareThreadDiscovery()(ctx, workspace, all)
}

// PrepareThreadDiscovery captures the SSH environment in command order.
func (r *Router) PrepareThreadDiscovery() func(context.Context, string, bool) error {
	r.mu.Lock()
	env := r.childEnvironment()
	ssh := r.sshConnection
	r.mu.Unlock()
	return func(ctx context.Context, workspace string, all bool) error {
		return r.discoverThreads(ctx, workspace, all, env, ssh)
	}
}

func (r *Router) closeDiscoveryClient() {
	r.discoveryMu.Lock()
	client := r.discoveryClient
	r.discoveryClient = nil
	r.discoveryWorkspace = ""
	r.discoveryEnvKey = ""
	r.discoveryMu.Unlock()
	if client != nil {
		client.Close()
	}
}

func (r *Router) acquireDiscoveryClient(ctx context.Context, workspace string, env []string, envKey string) (*acp.Client, error) {
	if r.discoveryClient != nil && r.discoveryWorkspace == workspace && r.discoveryEnvKey == envKey {
		return r.discoveryClient, nil
	}
	if r.discoveryClient != nil {
		r.discoveryClient.Close()
		r.discoveryClient = nil
		r.discoveryWorkspace = ""
		r.discoveryEnvKey = ""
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

func (r *Router) discoverThreads(ctx context.Context, workspace string, all bool, env []string, ssh string) error {
	const (
		maxPages      = 100
		maxCandidates = 10_000
	)
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	stop := context.AfterFunc(r.ctx, cancel)
	defer stop()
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
	if r.isDiscoveryFresh(workspace, all) {
		return nil
	}
	r.discoveryMu.Lock()
	defer r.discoveryMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	envKey := ssh + "\x00" + strings.Join(env, "\x00")
	client, err := r.acquireDiscoveryClient(ctx, workspace, env, envKey)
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
		}
	}()
	if !client.Info().LoadSession {
		return errors.New("Antigravity ACP does not advertise session loading")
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
			cwd, err := canonical(session.CWD)
			if err != nil || (!all && cwd != workspace) {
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
			r.markDiscoveryFresh(workspace, all)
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
		r.chats[id] = c
	}
	if err := r.saveLocked(); err != nil {
		for id := range additions {
			delete(r.chats, id)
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

func (r *Router) isDiscoveryFresh(workspace string, all bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discoveryTTL <= 0 || len(r.discoveryAt) == 0 {
		return false
	}
	now := time.Now()
	if ts, ok := r.discoveryAt[discoveryCacheKey{workspace: workspace, all: all}]; ok && now.Sub(ts) < r.discoveryTTL {
		return true
	}
	// A fresh all-workspaces scan also satisfies a single-workspace listing.
	if !all {
		for k, ts := range r.discoveryAt {
			if k.all && now.Sub(ts) < r.discoveryTTL {
				return true
			}
		}
	}
	return false
}

func (r *Router) markDiscoveryFresh(workspace string, all bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.discoveryTTL <= 0 {
		return
	}
	if r.discoveryAt == nil {
		r.discoveryAt = make(map[discoveryCacheKey]time.Time)
	}
	r.discoveryAt[discoveryCacheKey{workspace: workspace, all: all}] = time.Now()
}
