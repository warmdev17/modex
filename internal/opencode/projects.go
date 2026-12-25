package opencode

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

const projectDiscoveryTimeout = 2 * time.Second

// DiscoveredProject is a filtered, read-only project discovered from an
// already-running OpenCode server or external opencode service.json.
type DiscoveredProject struct {
	ID    string
	Name  string
	Roots []string
}

func filterNativeProjects(items []nativeProject) []DiscoveredProject {
	out := make([]DiscoveredProject, 0, len(items))
	seen := map[string]struct{}{}
	for _, p := range items {
		rawRoots := p.roots()
		if len(rawRoots) == 0 {
			continue
		}
		roots := make([]string, 0, len(rawRoots))
		for _, rm := range rawRoots {
			rawPath := rm["path"]
			canon, err := hoststate.CanonicalPath(rawPath)
			if err != nil || filepath.Dir(canon) == canon || hoststate.IsStandaloneWorkspace(canon) {
				continue
			}
			// Skip deleted worktrees / stale temp directories that no longer exist on disk.
			info, statErr := os.Stat(canon)
			if statErr != nil || !info.IsDir() {
				continue
			}
			roots = append(roots, canon)
		}
		if len(roots) == 0 {
			continue
		}
		if _, dup := seen[roots[0]]; dup {
			continue
		}
		seen[roots[0]] = struct{}{}
		name := safePreview(p.Name)
		if strings.TrimSpace(name) == "" {
			name = filepath.Base(roots[0])
		}
		out = append(out, DiscoveredProject{
			ID:    p.ID,
			Name:  name,
			Roots: roots,
		})
	}
	return out
}

// ListProjects queries GET /api/project on this OpenCode client and supplements
// it with non-git directories seen in top-level "global" sessions, filtering out
// filesystem roots, standalone scratch directories, and nonexistent paths.
func (c *Client) ListProjects(ctx context.Context) ([]DiscoveredProject, error) {
	if c == nil {
		return nil, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, projectDiscoveryTimeout)
	defer cancel()
	raw, err := c.Call(reqCtx, callProjects, nil, nil)
	if err != nil {
		return nil, err
	}
	var items []nativeProject
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := filterNativeProjects(items)
	seen := make(map[string]struct{}, len(out))
	for _, p := range out {
		for _, r := range p.Roots {
			seen[r] = struct{}{}
		}
	}
	if globalSessions, sErr := c.ListSessions(reqCtx, 100, "global"); sErr == nil {
		for _, s := range globalSessions {
			if s.ParentID != "" || strings.TrimSpace(s.Location.Directory) == "" {
				continue
			}
			canon, cErr := hoststate.CanonicalPath(s.Location.Directory)
			if cErr != nil || filepath.Dir(canon) == canon || hoststate.IsStandaloneWorkspace(canon) {
				continue
			}
			if _, dup := seen[canon]; dup {
				continue
			}
			info, statErr := os.Stat(canon)
			if statErr != nil || !info.IsDir() {
				continue
			}
			seen[canon] = struct{}{}
			sum := sha256.Sum256([]byte(canon))
			name := filepath.Base(canon)
			if name == "" || name == "." || name == string(filepath.Separator) {
				name = canon
			}
			out = append(out, DiscoveredProject{
				ID:    "opencode-ws:" + hex.EncodeToString(sum[:12]),
				Name:  name,
				Roots: []string{canon},
			})
		}
	}
	return out, nil
}

// ListProjects performs a best-effort, non-spawning project lookup against the
// external OpenCode service (when service.json exists and validates) and any
// already-running managed OpenCode process. Never cold-spawns opencode serve.
func (r *Router) ListProjects(ctx context.Context) ([]DiscoveredProject, error) {
	if r == nil {
		return nil, nil
	}
	reqCtx, cancel := context.WithTimeout(ctx, projectDiscoveryTimeout)
	defer cancel()

	var merged []DiscoveredProject
	seen := map[string]struct{}{}
	appendFiltered := func(items []DiscoveredProject) {
		for _, item := range items {
			if len(item.Roots) == 0 {
				continue
			}
			if _, dup := seen[item.Roots[0]]; dup {
				continue
			}
			seen[item.Roots[0]] = struct{}{}
			merged = append(merged, item)
		}
	}

	// 1. External OpenCode Desktop/CLI service (only if service.json exists).
	if cfg, err := readExternalService(r.externalServiceFile()); err == nil {
		httpClient := &http.Client{
			Transport: &authTransport{
				base:     http.DefaultTransport,
				username: authUsername,
				password: cfg.password,
			},
		}
		extClient := NewClient(cfg.baseURL, httpClient, r.cwd)
		if items, listErr := extClient.ListProjects(reqCtx); listErr == nil {
			appendFiltered(items)
		}
	}

	// 2. Managed OpenCode server ONLY if already started (never cold-spawn).
	r.mu.Lock()
	proc := r.process
	cwd := r.cwd
	r.mu.Unlock()
	if proc != nil {
		managedClient := NewClient(proc.BaseURL(), proc.Client(), cwd)
		if items, listErr := managedClient.ListProjects(reqCtx); listErr == nil {
			appendFiltered(items)
		}
	}
	return merged, nil
}
