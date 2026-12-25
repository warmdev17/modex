package projects

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	defaultListLimit     = 100
	maxListLimit         = 200
	externalListTimeout  = 3 * time.Second
	snapshotFreshnessTTL = 15 * time.Second
)

// ExternalProject is a read-only project discovered from an external runtime
// (such as Codex Desktop or OpenCode Desktop/CLI).
type ExternalProject struct {
	ID     string
	Name   string
	Roots  []string
	Source string
}

// ExternalProvider supplies optional read-only project discovery (and optional
// delete delegation for runtimes with a native project registry like Codex).
type ExternalProvider interface {
	Source() string
	ListProjects(ctx context.Context) ([]ExternalProject, error)
	DeleteProject(ctx context.Context, id string) error
}

// ProjectRoot matches Modex's wire shape {"path": "..."} for project roots.
type ProjectRoot struct {
	Path string `json:"path"`
}

// ListedProject is one entry returned by projects/list and projects/create.
type ListedProject struct {
	ID        string        `json:"id"`
	Name      string        `json:"name"`
	Roots     []ProjectRoot `json:"roots"`
	Source    string        `json:"source,omitempty"`
	IsGitRepo *bool         `json:"is_git_repo,omitempty"`
}

// ListResult is the wire-compatible response for projects/list.
type ListResult struct {
	Data               []ListedProject `json:"data"`
	NextCursor         *string         `json:"next_cursor"`
	DefaultProjectsDir string          `json:"default_projects_dir,omitempty"`
}

type mergedEntry struct {
	listed     ListedProject
	canonRoots []string
	source     string
	provider   ExternalProvider
}

// Manager coordinates Modex's authoritative projects.json store with optional
// external runtime overlays (Codex, OpenCode, future providers).
type Manager struct {
	store     *Store
	providers []ExternalProvider

	mu         sync.RWMutex
	snapshotAt time.Time
	ordered    []mergedEntry
	byID       map[string]mergedEntry
	byRoot     map[string]mergedEntry
}

// NewManager constructs an agent-neutral ProjectManager wrapping store and
// zero or more external runtime project providers.
func NewManager(store *Store, providers ...ExternalProvider) *Manager {
	clean := make([]ExternalProvider, 0, len(providers))
	for _, p := range providers {
		if p != nil {
			clean = append(clean, p)
		}
	}
	return &Manager{
		store:     store,
		providers: clean,
		byID:      map[string]mergedEntry{},
		byRoot:    map[string]mergedEntry{},
	}
}

// DefaultProjectsDir returns the suggested parent directory for creating new
// projects on this host: ~/Workspace -> ~/workspace -> ~ (canonicalized).
func DefaultProjectsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	for _, candidate := range []string{
		filepath.Join(home, "Workspace"),
		filepath.Join(home, "workspace"),
		home,
	} {
		info, statErr := os.Stat(candidate)
		if statErr == nil && info.IsDir() {
			if canon, err := hoststate.CanonicalPath(candidate); err == nil {
				return canon
			}
			return filepath.Clean(candidate)
		}
	}
	return filepath.Clean(home)
}

func sourcePriority(source string) int {
	switch source {
	case "modex":
		return 0
	case "codex":
		return 1
	case "opencode":
		return 2
	case "claude":
		return 3
	case "antigravity":
		return 4
	default:
		return 5
	}
}

func (m *Manager) refresh(ctx context.Context) []mergedEntry {
	type providerResult struct {
		provider ExternalProvider
		items    []ExternalProject
	}
	results := make([]providerResult, len(m.providers))
	if len(m.providers) > 0 {
		var wg sync.WaitGroup
		for i, prov := range m.providers {
			wg.Add(1)
			go func(idx int, p ExternalProvider) {
				defer wg.Done()
				pCtx, cancel := context.WithTimeout(ctx, externalListTimeout)
				defer cancel()
				items, err := p.ListProjects(pCtx)
				if err != nil {
					return
				}
				results[idx] = providerResult{provider: p, items: items}
			}(i, prov)
		}
		wg.Wait()
	}

	seenRoots := map[string]struct{}{}
	seenIDs := map[string]struct{}{}
	ordered := make([]mergedEntry, 0, 16)
	byID := map[string]mergedEntry{}
	byRoot := map[string]mergedEntry{}

	addEntry := func(entry mergedEntry) {
		if entry.listed.ID == "" || len(entry.canonRoots) == 0 {
			return
		}
		if _, dupID := seenIDs[entry.listed.ID]; dupID {
			return
		}
		primary := entry.canonRoots[0]
		if _, dupRoot := seenRoots[primary]; dupRoot {
			return
		}
		seenIDs[entry.listed.ID] = struct{}{}
		for _, r := range entry.canonRoots {
			seenRoots[r] = struct{}{}
			byRoot[r] = entry
		}
		byID[entry.listed.ID] = entry
		ordered = append(ordered, entry)
	}

	// Priority 1: Authoritative Modex store entries.
	if m.store != nil {
		for _, p := range m.store.Projects() {
			canon, err := hoststate.CanonicalPath(p.Root)
			if err != nil || hoststate.IsStandaloneWorkspace(canon) {
				continue
			}
			addEntry(mergedEntry{
				listed: ListedProject{
					ID:     p.ID,
					Name:   p.Name,
					Roots:  []ProjectRoot{{Path: canon}},
					Source: "modex",
				},
				canonRoots: []string{canon},
				source:     "modex",
			})
		}
	}

	// Priority 2+: External runtime providers sorted by deterministic priority.
	// Collect external batches grouped by priority rank (Codex=1, OpenCode=2, Claude=3, Antigravity=4, others=5).
	for rank := 1; rank <= 5; rank++ {
		for _, res := range results {
			if res.provider == nil || sourcePriority(res.provider.Source()) != rank {
				continue
			}
			for _, ext := range res.items {
				if !validProjectText(ext.ID) {
					continue
				}
				var roots []ProjectRoot
				var canonRoots []string
				rootSeen := map[string]struct{}{}
				hidden := false
				for _, rawRoot := range ext.Roots {
					canon, err := hoststate.CanonicalPath(rawRoot)
					if err != nil || filepath.Dir(canon) == canon || hoststate.IsStandaloneWorkspace(canon) {
						continue
					}
					if m.store != nil && m.store.IsHidden(canon) {
						hidden = true
						break
					}
					if _, dup := rootSeen[canon]; dup {
						continue
					}
					rootSeen[canon] = struct{}{}
					canonRoots = append(canonRoots, canon)
					roots = append(roots, ProjectRoot{Path: canon})
				}
				if hidden || len(canonRoots) == 0 {
					continue
				}
				name := strings.TrimSpace(ext.Name)
				if name == "" {
					name = filepath.Base(canonRoots[0])
				}
				src := ext.Source
				if src == "" {
					src = res.provider.Source()
				}
				addEntry(mergedEntry{
					listed: ListedProject{
						ID:     ext.ID,
						Name:   name,
						Roots:  roots,
						Source: src,
					},
					canonRoots: canonRoots,
					source:     src,
					provider:   res.provider,
				})
			}
		}
	}

	m.mu.Lock()
	m.ordered = ordered
	m.byID = byID
	m.byRoot = byRoot
	m.snapshotAt = time.Now()
	m.mu.Unlock()
	return ordered
}

func (m *Manager) invalidateSnapshot() {
	m.mu.Lock()
	m.snapshotAt = time.Time{}
	m.mu.Unlock()
}

func (m *Manager) ensureFresh(ctx context.Context) {
	m.mu.RLock()
	fresh := !m.snapshotAt.IsZero() && time.Since(m.snapshotAt) < snapshotFreshnessTTL
	m.mu.RUnlock()
	if !fresh {
		m.refresh(ctx)
	}
}

// List returns merged, deduplicated projects with pagination and default_projects_dir.
func (m *Manager) List(ctx context.Context, limit int, cursor string) (ListResult, error) {
	if limit <= 0 {
		limit = defaultListLimit
	}
	if limit > maxListLimit {
		limit = maxListLimit
	}
	offset := 0
	if strings.TrimSpace(cursor) != "" {
		parsed, err := strconv.Atoi(strings.TrimSpace(cursor))
		if err != nil || parsed < 0 {
			return ListResult{}, errors.New("invalid cursor")
		}
		offset = parsed
	}
	// First page always refreshes external overlays so Sessions pull-to-refresh is fresh.
	var entries []mergedEntry
	if offset == 0 {
		entries = m.refresh(ctx)
	} else {
		m.ensureFresh(ctx)
		m.mu.RLock()
		entries = append([]mergedEntry(nil), m.ordered...)
		m.mu.RUnlock()
	}

	if offset >= len(entries) {
		return ListResult{
			Data:               []ListedProject{},
			NextCursor:         nil,
			DefaultProjectsDir: DefaultProjectsDir(),
		}, nil
	}
	end := offset + limit
	var next *string
	if end < len(entries) {
		token := strconv.Itoa(end)
		next = &token
	} else {
		end = len(entries)
	}
	data := make([]ListedProject, 0, end-offset)
	for _, entry := range entries[offset:end] {
		data = append(data, entry.listed)
	}
	return ListResult{
		Data:               data,
		NextCursor:         next,
		DefaultProjectsDir: DefaultProjectsDir(),
	}, nil
}

// Create creates or registers a Modex-owned project, rejecting duplicates that
// are already visible via any external runtime overlay while allowing explicit
// re-adding of previously hidden folders.
func (m *Manager) Create(ctx context.Context, opts CreateOptions) (CreateResult, error) {
	if m.store == nil {
		return CreateResult{}, errors.New("project store unavailable")
	}
	// Refresh snapshot so duplicate check accurately sees currently visible external projects.
	m.refresh(ctx)
	externalVisible := func(canonRoot string) bool {
		m.mu.RLock()
		entry, ok := m.byRoot[canonRoot]
		m.mu.RUnlock()
		return ok && entry.source != "modex"
	}
	res, err := m.store.Create(ctx, opts, externalVisible)
	if err != nil {
		return CreateResult{}, err
	}
	m.invalidateSnapshot()
	// Update snapshot immediately with the newly created project for subsequent lookups.
	m.mu.Lock()
	entry := mergedEntry{
		listed: ListedProject{
			ID:     res.Project.ID,
			Name:   res.Project.Name,
			Roots:  []ProjectRoot{{Path: res.Project.Root}},
			Source: "modex",
		},
		canonRoots: []string{res.Project.Root},
		source:     "modex",
	}
	m.byID[res.Project.ID] = entry
	m.byRoot[res.Project.Root] = entry
	m.mu.Unlock()
	return res, nil
}

func (m *Manager) removeFromCacheLocked(id string, roots []string) {
	delete(m.byID, id)
	for _, r := range roots {
		if m.byRoot[r].listed.ID == id {
			delete(m.byRoot, r)
		}
	}
	if len(m.ordered) > 0 {
		filtered := m.ordered[:0]
		for _, entry := range m.ordered {
			if entry.listed.ID != id {
				filtered = append(filtered, entry)
			}
		}
		m.ordered = filtered
	}
}

// Lookup resolves a known non-deleted project's canonical roots (Modex-owned or
// external) without mutating the registry, refreshing the external overlay so
// subsequent longest-prefix workspace matching sees nested external child projects.
func (m *Manager) Lookup(ctx context.Context, id string) ([]string, bool) {
	id = strings.TrimSpace(id)
	if !validProjectText(id) {
		return nil, false
	}
	m.refresh(ctx)
	if m.store != nil {
		if rec, ok := m.store.Get(id); ok {
			if canon, err := hoststate.CanonicalPath(rec.Root); err == nil {
				return []string{canon}, true
			}
			return []string{rec.Root}, true
		}
	}
	m.mu.RLock()
	entry, ok := m.byID[id]
	m.mu.RUnlock()
	if !ok {
		return nil, false
	}
	return append([]string(nil), entry.canonRoots...), true
}

// Delete removes a project from Modex (and delegates delete to Codex when the
// project originated from Codex), unconditionally tombstoning its canonical
// root in hidden_roots so offline runtimes never resurrect it as a zombie.
// Delete NEVER removes files on disk.
func (m *Manager) Delete(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if !validProjectText(id) {
		return errors.New("invalid project_id")
	}
	if m.store == nil {
		return errors.New("project store unavailable")
	}

	// Case 1: Modex-owned project.
	if _, existed, err := m.store.Delete(id); err != nil {
		return err
	} else if existed {
		m.invalidateSnapshot()
		m.mu.Lock()
		if old, ok := m.byID[id]; ok {
			m.removeFromCacheLocked(id, old.canonRoots)
		} else {
			m.removeFromCacheLocked(id, nil)
		}
		m.mu.Unlock()
		return nil
	}

	// Case 2 & 3: External project (Codex or OpenCode).
	m.mu.RLock()
	entry, ok := m.byID[id]
	m.mu.RUnlock()
	if !ok {
		m.refresh(ctx)
		m.mu.RLock()
		entry, ok = m.byID[id]
		m.mu.RUnlock()
	}
	if !ok {
		return errors.New("project not found")
	}

	// Best-effort delegate native deletion when supported (e.g. Codex Desktop).
	if entry.provider != nil && entry.source == "codex" {
		_ = entry.provider.DeleteProject(ctx, id)
	}
	for _, r := range entry.canonRoots {
		if err := m.store.HideRoot(r); err != nil {
			return err
		}
	}
	m.invalidateSnapshot()
	m.mu.Lock()
	m.removeFromCacheLocked(id, entry.canonRoots)
	m.mu.Unlock()
	return nil
}

// ValidateWorkspace verifies that projectID exists in the merged registry and
// owns workspace, returning the project's source ("modex", "codex", "opencode")
// and canonical root path.
func (m *Manager) ValidateWorkspace(ctx context.Context, projectID, workspace string) (string, string, error) {
	if !validProjectText(projectID) {
		return "", "", errors.New("invalid project_id")
	}
	if !filepath.IsAbs(workspace) {
		return "", "", errors.New("project_id requires an explicit project workspace")
	}
	info, err := os.Stat(workspace)
	if err != nil || !info.IsDir() {
		return "", "", errors.New("workspace is unavailable")
	}
	selected, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return "", "", errors.New("workspace is unavailable")
	}
	if hoststate.IsStandaloneWorkspace(selected) {
		return "", "", errors.New("workspace does not belong to selected project")
	}

	// Check Modex store first for O(1) fast path without external RPC.
	if m.store != nil {
		if p, ok := m.store.Get(projectID); ok {
			if p.Root == selected {
				return "modex", p.Root, nil
			}
			return "", "", errors.New("workspace does not belong to selected project")
		}
	}

	lookup := func() (mergedEntry, bool) {
		m.mu.RLock()
		defer m.mu.RUnlock()
		e, ok := m.byID[projectID]
		return e, ok
	}
	entry, ok := lookup()
	if !ok {
		m.refresh(ctx)
		entry, ok = lookup()
	}
	if !ok {
		return "", "", errors.New("workspace does not belong to selected project")
	}
	for _, r := range entry.canonRoots {
		if r == selected {
			return entry.source, r, nil
		}
	}
	return "", "", errors.New("workspace does not belong to selected project")
}

// KnowsProject reports whether projectID is currently an active (non-deleted)
// project in Modex's store or cached overlay.
func (m *Manager) KnowsProject(id string) bool {
	if id == "" {
		return false
	}
	if m.store != nil {
		if _, ok := m.store.Get(id); ok {
			return true
		}
	}
	m.mu.RLock()
	_, ok := m.byID[id]
	m.mu.RUnlock()
	return ok
}

func isHomeDirectory(canon string) bool {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return false
	}
	canonHome, err := hoststate.CanonicalPath(home)
	if err != nil {
		return false
	}
	return canon == canonHome
}

func matchesRootPath(dir, root string) bool {
	if root == "" {
		return false
	}
	if isHomeDirectory(root) {
		return dir == root
	}
	return dir == root || strings.HasPrefix(dir, root+string(os.PathSeparator))
}

// ProjectMatchesWorkspace reports whether workspace matches any active root of
// project id under matchesRootPath rules (exact-match only for $HOME).
func (m *Manager) ProjectMatchesWorkspace(id, workspace string) bool {
	if m == nil || id == "" || strings.TrimSpace(workspace) == "" {
		return false
	}
	canon, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return false
	}
	if m.store != nil {
		if p, ok := m.store.Get(id); ok {
			if p.Root != "" && matchesRootPath(canon, p.Root) && !m.store.IsHidden(p.Root) {
				return true
			}
		}
	}
	m.mu.RLock()
	entry, ok := m.byID[id]
	m.mu.RUnlock()
	if !ok {
		return false
	}
	for _, r := range entry.canonRoots {
		if r != "" && matchesRootPath(canon, r) && (m.store == nil || !m.store.IsHidden(r)) {
			return true
		}
	}
	return false
}

func (m *Manager) longestActiveMatch(canon string) (string, int) {
	bestID := ""
	bestLen := -1
	consider := func(id, root string) {
		if root == "" || !matchesRootPath(canon, root) {
			return
		}
		if m.store != nil && m.store.IsHidden(root) {
			return
		}
		if len(root) > bestLen {
			bestLen = len(root)
			bestID = id
		}
	}
	if m.store != nil {
		for _, p := range m.store.Projects() {
			consider(p.ID, p.Root)
		}
	}
	m.mu.RLock()
	for _, entry := range m.ordered {
		for _, r := range entry.canonRoots {
			consider(entry.listed.ID, r)
		}
	}
	m.mu.RUnlock()
	return bestID, bestLen
}

func (m *Manager) longestHiddenMatchLen(canon string) int {
	if m.store == nil {
		return -1
	}
	best := -1
	for _, h := range m.store.HiddenRoots() {
		if matchesRootPath(canon, h) && len(h) > best {
			best = len(h)
		}
	}
	return best
}

// MatchWorkspace returns the longest-prefix project ID matching workspace
// across Modex-owned projects (and external overlay), excluding standalone
// scratch directories and hidden roots/descendants.
func (m *Manager) MatchWorkspace(ctx context.Context, workspace string) (string, bool) {
	if ctx != nil {
		m.ensureFresh(ctx)
	}
	canon, err := hoststate.CanonicalPath(workspace)
	if err != nil || hoststate.IsStandaloneWorkspace(canon) {
		return "", false
	}
	activeID, activeLen := m.longestActiveMatch(canon)
	hiddenLen := m.longestHiddenMatchLen(canon)
	if activeID == "" || hiddenLen >= activeLen {
		return "", false
	}
	return activeID, true
}

// IsHiddenWorkspace reports whether workspace (or its nearest matching project
// ancestor) is tombstoned in hidden_roots without a more-specific active project.
func (m *Manager) IsHiddenWorkspace(workspace string) bool {
	if m.store == nil || strings.TrimSpace(workspace) == "" {
		return false
	}
	canon, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return false
	}
	hiddenLen := m.longestHiddenMatchLen(canon)
	if hiddenLen < 0 {
		return false
	}
	_, activeLen := m.longestActiveMatch(canon)
	return hiddenLen >= activeLen
}
