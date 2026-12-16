package worktree

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	MaxManagedWorktrees   = 128
	maxIndexFileBytes     = 4 << 20
	worktreesSubdir       = "worktrees"
	indexFileName         = "index.json"
	readTimeout           = 10 * time.Second
	mutateTimeout         = 20 * time.Second
	maxStatusSummaryBytes = 4 * 1024
	maxDiffStatBytes      = 8 * 1024
)

var (
	ErrWorktreeNotFound = errors.New("managed worktree not found")
	ErrNotGitRepo       = errors.New("workspace is not a Git repository")
	ErrUnbornHEAD       = errors.New("repository has no commits yet (unborn HEAD)")
	ErrDirtyWorktree    = errors.New("worktree has uncommitted changes; pass force=true to remove")
	ErrTooManyWorktrees = errors.New("maximum managed worktrees (128) reached")
)

var branchSlugRe = regexp.MustCompile(`[^a-z0-9]+`)

// WorktreeInfo describes one main, linked, or Modex-managed Git worktree.
type WorktreeInfo struct {
	WorktreeID string `json:"worktree_id,omitempty"`
	Path       string `json:"path"`
	RepoRoot   string `json:"repo_root"`
	Branch     string `json:"branch,omitempty"`
	BaseRef    string `json:"base_ref,omitempty"`
	HeadOID    string `json:"head_oid,omitempty"`
	Main       bool   `json:"main,omitempty"`
	Managed    bool   `json:"managed"`
	Dirty      bool   `json:"dirty"`
	Detached   bool   `json:"detached,omitempty"`
	Ahead      int    `json:"ahead"`
	Behind     int    `json:"behind"`
	Label      string `json:"label,omitempty"`
	CreatedAt  int64  `json:"created_at,omitempty"`
}

// ListResult returns discovered and managed worktrees for a Git workspace.
type ListResult struct {
	IsRepo            bool           `json:"is_repo"`
	RepoRoot          string         `json:"repo_root,omitempty"`
	UnsupportedReason string         `json:"unsupported_reason,omitempty"`
	Worktrees         []WorktreeInfo `json:"worktrees"`
}

// CreateRequest configures creating a new managed isolated worktree.
type CreateRequest struct {
	Workspace      string
	Branch         string
	BaseRef        string
	Label          string
	IdempotencyKey string
}

// StatusResult returns enriched status and diff stats for a target worktree.
type StatusResult struct {
	WorktreeInfo
	StatusSummary string `json:"status_summary,omitempty"`
	DiffStat      string `json:"diff_stat,omitempty"`
}

// RemoveResult reports the outcome of removing a managed worktree.
type RemoveResult struct {
	WorktreeID    string `json:"worktree_id"`
	Removed       bool   `json:"removed"`
	BranchDeleted bool   `json:"branch_deleted,omitempty"`
}

type managedRecord struct {
	ID             string `json:"id"`
	RepoRoot       string `json:"repo_root"`
	Path           string `json:"path"`
	Branch         string `json:"branch"`
	BaseRef        string `json:"base_ref"`
	Label          string `json:"label,omitempty"`
	IdempotencyKey string `json:"idempotency_key,omitempty"`
	CreatedAt      int64  `json:"created_at"`
}

type persistedIndex struct {
	Records []managedRecord `json:"records"`
}

// Manager persists and orchestrates Modex-managed Git worktrees inside <stateDir>/worktrees.
type Manager struct {
	rootDir   string
	indexPath string
	gitBin    string

	mu        sync.Mutex
	records   map[string]managedRecord
	repoMu    sync.Mutex
	repoLocks map[string]*sync.Mutex
}

// Open opens or initializes managed worktree metadata beneath stateDir.
func Open(stateDir string) (*Manager, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("worktree state directory is required")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "worktree state directory"); err != nil {
		return nil, err
	}
	rootDir := filepath.Join(stateDir, worktreesSubdir)
	if err := hoststate.EnsurePrivateDir(rootDir); err != nil {
		return nil, err
	}
	canonRoot := canonicalPath(rootDir)
	gitBin, _ := exec.LookPath("git")

	m := &Manager{
		rootDir:   canonRoot,
		indexPath: filepath.Join(canonRoot, indexFileName),
		gitBin:    gitBin,
		records:   make(map[string]managedRecord),
		repoLocks: make(map[string]*sync.Mutex),
	}
	f, err := hoststate.OpenPrivateFile(m.indexPath, "worktree index")
	if os.IsNotExist(err) {
		return m, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()

	raw, err := io.ReadAll(io.LimitReader(f, maxIndexFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxIndexFileBytes {
		return nil, errors.New("worktree index exceeds maximum size")
	}
	var idx persistedIndex
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &idx); err != nil {
			return nil, fmt.Errorf("corrupt worktree index: %w", err)
		}
		for _, rec := range idx.Records {
			if ValidID(rec.ID) {
				m.records[rec.ID] = rec
			}
		}
	}
	return m, nil
}

// ValidID reports whether id matches Modex's managed worktree ID format.
func ValidID(id string) bool {
	if len(id) < 6 || len(id) > 64 || !strings.HasPrefix(id, "wt_") {
		return false
	}
	for i := 3; i < len(id); i++ {
		c := id[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

func randomWorktreeID() string {
	var raw [6]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return fmt.Sprintf("wt_%x", time.Now().UnixNano())
	}
	return "wt_" + hex.EncodeToString(raw[:])
}

func (m *Manager) lockRepo(repoRoot string) func() {
	key := canonicalPath(repoRoot)
	m.repoMu.Lock()
	mu, ok := m.repoLocks[key]
	if !ok {
		mu = &sync.Mutex{}
		m.repoLocks[key] = mu
	}
	m.repoMu.Unlock()
	mu.Lock()
	return mu.Unlock
}

func (m *Manager) saveLocked() error {
	recs := make([]managedRecord, 0, len(m.records))
	for _, r := range m.records {
		recs = append(recs, r)
	}
	sort.Slice(recs, func(i, j int) bool {
		if recs[i].CreatedAt != recs[j].CreatedAt {
			return recs[i].CreatedAt < recs[j].CreatedAt
		}
		return recs[i].ID < recs[j].ID
	})
	raw, err := json.MarshalIndent(persistedIndex{Records: recs}, "", "  ")
	if err != nil {
		return err
	}
	return hoststate.WritePrivateFileAtomic(m.indexPath, append(raw, '\n'))
}

// Get returns a managed worktree record's core info if present.
func (m *Manager) Get(id string) (WorktreeInfo, bool) {
	if m == nil || !ValidID(id) {
		return WorktreeInfo{}, false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	rec, ok := m.records[id]
	if !ok {
		return WorktreeInfo{}, false
	}
	return WorktreeInfo{
		WorktreeID: rec.ID,
		Path:       rec.Path,
		RepoRoot:   rec.RepoRoot,
		Branch:     rec.Branch,
		BaseRef:    rec.BaseRef,
		Managed:    true,
		Label:      rec.Label,
		CreatedAt:  rec.CreatedAt,
	}, true
}

func cleanWorkspaceGitEnv() []string {
	stripped := map[string]bool{
		"GIT_DIR":                          true,
		"GIT_WORK_TREE":                    true,
		"GIT_INDEX_FILE":                   true,
		"GIT_COMMON_DIR":                   true,
		"GIT_OBJECT_DIRECTORY":             true,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
		"GIT_NAMESPACE":                    true,
		"GIT_SUPER_PREFIX":                 true,
		"GIT_CONFIG":                       true,
		"GIT_CONFIG_PARAMETERS":            true,
		"GIT_CONFIG_COUNT":                 true,
	}
	base := os.Environ()
	out := make([]string, 0, len(base)+4)
	for _, entry := range base {
		key := entry
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			key = entry[:idx]
		}
		if stripped[key] {
			continue
		}
		out = append(out, entry)
	}
	return append(out,
		"GIT_TERMINAL_PROMPT=0",
		"GCM_INTERACTIVE=never",
		"LC_ALL=C",
	)
}

func (m *Manager) runGit(ctx context.Context, dir string, timeout time.Duration, args ...string) (string, error) {
	if m == nil || m.gitBin == "" {
		return "", errors.New("git executable not found")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	fullArgs := make([]string, 0, len(args)+2)
	fullArgs = append(fullArgs, "-c", "core.quotepath=false")
	fullArgs = append(fullArgs, args...)
	cmd := exec.CommandContext(runCtx, m.gitBin, fullArgs...)
	configureGitCommand(cmd)
	cmd.Dir = dir
	cmd.Env = cleanWorkspaceGitEnv()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.String(), errors.New(msg)
	}
	return stdout.String(), nil
}

type porcelainWorktree struct {
	Path     string
	HeadOID  string
	Branch   string
	Detached bool
}

func parseWorktreePorcelain(raw string) []porcelainWorktree {
	normalized := strings.ReplaceAll(raw, "\r\n", "\n")
	blocks := strings.Split(strings.TrimSpace(normalized), "\n\n")
	out := make([]porcelainWorktree, 0, len(blocks))
	for _, block := range blocks {
		if strings.TrimSpace(block) == "" {
			continue
		}
		var wt porcelainWorktree
		for _, line := range strings.Split(block, "\n") {
			line = strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(line, "worktree "):
				wt.Path = canonicalPath(strings.TrimSpace(strings.TrimPrefix(line, "worktree ")))
			case strings.HasPrefix(line, "HEAD "):
				wt.HeadOID = strings.TrimSpace(strings.TrimPrefix(line, "HEAD "))
			case strings.HasPrefix(line, "branch "):
				ref := strings.TrimSpace(strings.TrimPrefix(line, "branch "))
				wt.Branch = strings.TrimPrefix(ref, "refs/heads/")
			case line == "detached":
				wt.Detached = true
			}
		}
		if wt.Path != "" {
			out = append(out, wt)
		}
	}
	return out
}

func (m *Manager) inspectWorktreeState(ctx context.Context, path string) (dirty bool, ahead, behind int, branch, headOID string, detached bool) {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return false, 0, 0, "", "", false
	}
	if stOut, err := m.runGit(ctx, path, readTimeout, "status", "--porcelain"); err == nil && strings.TrimSpace(stOut) != "" {
		dirty = true
	}
	if oidOut, err := m.runGit(ctx, path, readTimeout, "rev-parse", "HEAD"); err == nil {
		headOID = strings.TrimSpace(oidOut)
	}
	if brOut, err := m.runGit(ctx, path, readTimeout, "symbolic-ref", "--quiet", "--short", "HEAD"); err == nil {
		branch = strings.TrimSpace(brOut)
	} else {
		detached = true
	}
	if countOut, err := m.runGit(ctx, path, readTimeout, "rev-list", "--left-right", "--count", "@{upstream}...HEAD"); err == nil {
		fields := strings.Fields(countOut)
		if len(fields) == 2 {
			behind, _ = strconv.Atoi(fields[0])
			ahead, _ = strconv.Atoi(fields[1])
		}
	}
	return dirty, ahead, behind, branch, headOID, detached
}

func (m *Manager) managedByPathLocked() map[string]managedRecord {
	out := make(map[string]managedRecord, len(m.records))
	for _, rec := range m.records {
		out[canonicalPath(rec.Path)] = rec
	}
	return out
}

func (m *Manager) findRepoRoot(ctx context.Context, workspace string) (repoRoot string, hasHead bool, err error) {
	ws := strings.TrimSpace(workspace)
	if ws == "" || !filepath.IsAbs(ws) || strings.ContainsAny(ws, "\r\n\x00") {
		return "", false, errors.New("workspace must be an existing absolute directory")
	}
	canonWS := canonicalPath(ws)
	stat, statErr := os.Stat(canonWS)
	if statErr != nil || !stat.IsDir() {
		return "", false, errors.New("workspace directory not found")
	}
	if _, err := m.runGit(ctx, canonWS, readTimeout, "rev-parse", "--show-toplevel"); err != nil {
		return "", false, ErrNotGitRepo
	}
	porcOut, err := m.runGit(ctx, canonWS, readTimeout, "worktree", "list", "--porcelain")
	if err != nil {
		return "", false, ErrNotGitRepo
	}
	entries := parseWorktreePorcelain(porcOut)
	if len(entries) == 0 {
		return "", false, ErrNotGitRepo
	}
	repoRoot = canonicalPath(entries[0].Path)
	if _, headErr := m.runGit(ctx, repoRoot, readTimeout, "rev-parse", "--verify", "HEAD"); headErr == nil {
		hasHead = true
	}
	return repoRoot, hasHead, nil
}

// List discovers all repository and Modex-managed worktrees for workspace.
func (m *Manager) List(ctx context.Context, workspace string) (ListResult, error) {
	if m == nil || m.gitBin == "" {
		return ListResult{IsRepo: false, UnsupportedReason: "git_unavailable", Worktrees: []WorktreeInfo{}}, nil
	}
	repoRoot, _, err := m.findRepoRoot(ctx, workspace)
	if err != nil {
		if errors.Is(err, ErrNotGitRepo) {
			return ListResult{IsRepo: false, UnsupportedReason: "not_git_repo", Worktrees: []WorktreeInfo{}}, nil
		}
		return ListResult{}, err
	}

	porcOut, err := m.runGit(ctx, repoRoot, readTimeout, "worktree", "list", "--porcelain")
	if err != nil {
		return ListResult{}, err
	}
	entries := parseWorktreePorcelain(porcOut)

	m.mu.Lock()
	byPath := m.managedByPathLocked()
	m.mu.Unlock()

	worktrees := make([]WorktreeInfo, 0, len(entries))
	for i, ent := range entries {
		dirty, ahead, behind, liveBranch, liveOID, liveDetached := m.inspectWorktreeState(ctx, ent.Path)
		branch := ent.Branch
		if branch == "" {
			branch = liveBranch
		}
		headOID := ent.HeadOID
		if headOID == "" {
			headOID = liveOID
		}
		wi := WorktreeInfo{
			Path:     ent.Path,
			RepoRoot: repoRoot,
			Branch:   branch,
			HeadOID:  headOID,
			Main:     i == 0,
			Dirty:    dirty,
			Detached: ent.Detached || liveDetached,
			Ahead:    ahead,
			Behind:   behind,
		}
		if rec, ok := byPath[ent.Path]; ok {
			wi.WorktreeID = rec.ID
			wi.Managed = true
			wi.BaseRef = rec.BaseRef
			wi.Label = rec.Label
			wi.CreatedAt = rec.CreatedAt
		}
		worktrees = append(worktrees, wi)
	}
	return ListResult{
		IsRepo:    true,
		RepoRoot:  repoRoot,
		Worktrees: worktrees,
	}, nil
}

// Create provisions a new isolated Modex-managed Git worktree and records it atomically.
func (m *Manager) Create(ctx context.Context, req CreateRequest) (WorktreeInfo, error) {
	if m == nil || m.gitBin == "" {
		return WorktreeInfo{}, errors.New("git executable unavailable")
	}
	if strings.ContainsAny(req.Branch, "\r\n\x00") || strings.ContainsAny(req.BaseRef, "\r\n\x00") || strings.ContainsAny(req.Label, "\r\n\x00") {
		return WorktreeInfo{}, errors.New("worktree parameters contain invalid control characters")
	}
	repoRoot, hasHead, err := m.findRepoRoot(ctx, req.Workspace)
	if err != nil {
		return WorktreeInfo{}, err
	}
	if !hasHead {
		return WorktreeInfo{}, ErrUnbornHEAD
	}

	unlockRepo := m.lockRepo(repoRoot)
	defer unlockRepo()

	idemKey := strings.TrimSpace(req.IdempotencyKey)
	if len(idemKey) > 128 {
		return WorktreeInfo{}, errors.New("idempotency_key exceeds 128 characters")
	}

	m.mu.Lock()
	if idemKey != "" {
		for _, rec := range m.records {
			if rec.IdempotencyKey == idemKey && canonicalPath(rec.RepoRoot) == repoRoot {
				if info, statErr := os.Stat(rec.Path); statErr == nil && info.IsDir() {
					m.mu.Unlock()
					dirty, ahead, behind, branch, headOID, detached := m.inspectWorktreeState(ctx, rec.Path)
					if branch == "" {
						branch = rec.Branch
					}
					return WorktreeInfo{
						WorktreeID: rec.ID,
						Path:       rec.Path,
						RepoRoot:   repoRoot,
						Branch:     branch,
						BaseRef:    rec.BaseRef,
						HeadOID:    headOID,
						Managed:    true,
						Dirty:      dirty,
						Detached:   detached,
						Ahead:      ahead,
						Behind:     behind,
						Label:      rec.Label,
						CreatedAt:  rec.CreatedAt,
					}, nil
				}
			}
		}
	}
	if len(m.records) >= MaxManagedWorktrees {
		m.mu.Unlock()
		return WorktreeInfo{}, ErrTooManyWorktrees
	}
	m.mu.Unlock()

	baseRef := strings.TrimSpace(req.BaseRef)
	if baseRef == "" {
		baseRef = "HEAD"
	}
	if strings.HasPrefix(baseRef, "-") {
		return WorktreeInfo{}, errors.New("base_ref cannot start with '-'")
	}
	if _, err := m.runGit(ctx, repoRoot, readTimeout, "rev-parse", "--verify", baseRef+"^{commit}"); err != nil {
		return WorktreeInfo{}, fmt.Errorf("invalid base_ref %q", baseRef)
	}

	label := strings.TrimSpace(req.Label)
	if len(label) > 80 {
		label = label[:80]
	}

	wtID := randomWorktreeID()
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		slug := buildBranchSlug(label)
		if slug != "" {
			branch = fmt.Sprintf("modex/%s-%s", slug, wtID[3:9])
		} else {
			branch = fmt.Sprintf("modex/%s", wtID)
		}
	} else {
		if strings.HasPrefix(branch, "-") {
			return WorktreeInfo{}, errors.New("branch cannot start with '-'")
		}
		if _, err := m.runGit(ctx, repoRoot, readTimeout, "check-ref-format", "--branch", branch); err != nil {
			return WorktreeInfo{}, fmt.Errorf("invalid branch name %q", branch)
		}
		if _, existsErr := m.runGit(ctx, repoRoot, readTimeout, "rev-parse", "--verify", "refs/heads/"+branch); existsErr == nil {
			return WorktreeInfo{}, fmt.Errorf("branch %q already exists", branch)
		}
	}

	wtPath := filepath.Join(m.rootDir, wtID)
	if _, statErr := os.Lstat(wtPath); statErr == nil {
		return WorktreeInfo{}, errors.New("worktree directory collision; retry")
	}
	if _, err := m.runGit(ctx, repoRoot, mutateTimeout, "worktree", "add", "-b", branch, wtPath, baseRef); err != nil {
		return WorktreeInfo{}, err
	}
	_ = os.Chmod(wtPath, 0700)
	wtPath = canonicalPath(wtPath)

	rec := managedRecord{
		ID:             wtID,
		RepoRoot:       repoRoot,
		Path:           wtPath,
		Branch:         branch,
		BaseRef:        baseRef,
		Label:          label,
		IdempotencyKey: idemKey,
		CreatedAt:      time.Now().Unix(),
	}

	m.mu.Lock()
	if len(m.records) >= MaxManagedWorktrees {
		m.mu.Unlock()
		_, _ = m.runGit(ctx, repoRoot, mutateTimeout, "worktree", "remove", "--force", wtPath)
		_, _ = m.runGit(ctx, repoRoot, mutateTimeout, "branch", "-D", branch)
		return WorktreeInfo{}, ErrTooManyWorktrees
	}
	m.records[wtID] = rec
	saveErr := m.saveLocked()
	if saveErr != nil {
		delete(m.records, wtID)
		m.mu.Unlock()
		_, _ = m.runGit(ctx, repoRoot, mutateTimeout, "worktree", "remove", "--force", wtPath)
		_, _ = m.runGit(ctx, repoRoot, mutateTimeout, "branch", "-D", branch)
		return WorktreeInfo{}, saveErr
	}
	m.mu.Unlock()

	dirty, ahead, behind, liveBranch, headOID, detached := m.inspectWorktreeState(ctx, wtPath)
	if liveBranch == "" {
		liveBranch = branch
	}
	return WorktreeInfo{
		WorktreeID: rec.ID,
		Path:       wtPath,
		RepoRoot:   repoRoot,
		Branch:     liveBranch,
		BaseRef:    rec.BaseRef,
		HeadOID:    headOID,
		Managed:    true,
		Dirty:      dirty,
		Detached:   detached,
		Ahead:      ahead,
		Behind:     behind,
		Label:      rec.Label,
		CreatedAt:  rec.CreatedAt,
	}, nil
}

// Status returns detailed Git status and diff stats for a managed ID or workspace path.
func (m *Manager) Status(ctx context.Context, worktreeID, path string) (StatusResult, error) {
	if m == nil || m.gitBin == "" {
		return StatusResult{}, errors.New("git executable unavailable")
	}
	var rec *managedRecord
	targetPath := strings.TrimSpace(path)

	if strings.TrimSpace(worktreeID) != "" {
		if !ValidID(worktreeID) {
			return StatusResult{}, ErrWorktreeNotFound
		}
		m.mu.Lock()
		r, ok := m.records[worktreeID]
		m.mu.Unlock()
		if !ok {
			return StatusResult{}, ErrWorktreeNotFound
		}
		rec = &r
		targetPath = r.Path
	} else {
		if targetPath == "" || !filepath.IsAbs(targetPath) || strings.ContainsAny(targetPath, "\r\n\x00") {
			return StatusResult{}, errors.New("worktree_id or absolute path is required")
		}
		canonTarget := canonicalPath(targetPath)
		m.mu.Lock()
		if r, ok := m.managedByPathLocked()[canonTarget]; ok {
			recCopy := r
			rec = &recCopy
		}
		m.mu.Unlock()
		targetPath = canonTarget
	}

	repoRoot, hasHead, err := m.findRepoRoot(ctx, targetPath)
	if err != nil {
		return StatusResult{}, err
	}
	dirty, ahead, behind, branch, headOID, detached := m.inspectWorktreeState(ctx, targetPath)

	var statusSummary, diffStat string
	if stOut, err := m.runGit(ctx, targetPath, readTimeout, "status", "--short", "--branch"); err == nil {
		statusSummary = truncateUTF8Bytes(strings.TrimSpace(stOut), maxStatusSummaryBytes)
	}
	if hasHead {
		if statOut, err := m.runGit(ctx, targetPath, readTimeout, "diff", "--stat", "HEAD"); err == nil {
			diffStat = truncateUTF8Bytes(strings.TrimSpace(statOut), maxDiffStatBytes)
		}
	}

	info := WorktreeInfo{
		Path:     targetPath,
		RepoRoot: repoRoot,
		Branch:   branch,
		HeadOID:  headOID,
		Main:     canonicalPath(targetPath) == repoRoot,
		Dirty:    dirty,
		Detached: detached,
		Ahead:    ahead,
		Behind:   behind,
	}
	if rec != nil {
		info.WorktreeID = rec.ID
		info.Managed = true
		info.BaseRef = rec.BaseRef
		info.Label = rec.Label
		info.CreatedAt = rec.CreatedAt
	}
	return StatusResult{
		WorktreeInfo:  info,
		StatusSummary: statusSummary,
		DiffStat:      diffStat,
	}, nil
}

// Remove deletes a managed Git worktree (never external worktrees) and optionally its branch.
func (m *Manager) Remove(ctx context.Context, worktreeID string, force, deleteBranch bool) (RemoveResult, error) {
	if m == nil || m.gitBin == "" {
		return RemoveResult{}, errors.New("git executable unavailable")
	}
	if !ValidID(worktreeID) {
		return RemoveResult{}, ErrWorktreeNotFound
	}

	m.mu.Lock()
	rec, ok := m.records[worktreeID]
	m.mu.Unlock()
	if !ok {
		return RemoveResult{}, ErrWorktreeNotFound
	}

	slotPath := filepath.Join(m.rootDir, rec.ID)
	if filepath.Clean(rec.Path) != filepath.Clean(slotPath) {
		return RemoveResult{}, errors.New("refusing to remove path outside managed worktrees root")
	}
	if lstatInfo, lerr := os.Lstat(slotPath); lerr == nil && lstatInfo.Mode()&os.ModeSymlink != 0 {
		return RemoveResult{}, errors.New("refusing to remove symlinked worktree path")
	}
	cleanPath := canonicalPath(slotPath)
	if filepath.Dir(cleanPath) != m.rootDir || cleanPath != slotPath {
		return RemoveResult{}, errors.New("refusing to remove path outside managed worktrees root")
	}

	unlockRepo := m.lockRepo(rec.RepoRoot)
	defer unlockRepo()

	if statInfo, statErr := os.Stat(cleanPath); statErr == nil && statInfo.IsDir() {
		dirty, _, _, _, _, _ := m.inspectWorktreeState(ctx, cleanPath)
		if dirty && !force {
			return RemoveResult{}, ErrDirtyWorktree
		}
		args := []string{"worktree", "remove"}
		if force {
			args = append(args, "--force")
		}
		args = append(args, cleanPath)
		if _, err := m.runGit(ctx, rec.RepoRoot, mutateTimeout, args...); err != nil && !force {
			return RemoveResult{}, err
		}
	}

	if lstatInfo, lstatErr := os.Lstat(cleanPath); lstatErr == nil {
		if lstatInfo.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(cleanPath)
		} else if err := os.RemoveAll(cleanPath); err != nil {
			return RemoveResult{}, err
		}
	}
	_, _ = m.runGit(ctx, rec.RepoRoot, mutateTimeout, "worktree", "prune")

	branchDeleted := false
	if deleteBranch && rec.Branch != "" && !strings.HasPrefix(rec.Branch, "-") {
		flag := "-d"
		if force {
			flag = "-D"
		}
		if _, err := m.runGit(ctx, rec.RepoRoot, mutateTimeout, "branch", flag, rec.Branch); err == nil {
			branchDeleted = true
		} else if !force {
			m.mu.Lock()
			delete(m.records, worktreeID)
			_ = m.saveLocked()
			m.mu.Unlock()
			return RemoveResult{WorktreeID: worktreeID, Removed: true}, err
		}
	}

	m.mu.Lock()
	delete(m.records, worktreeID)
	err := m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return RemoveResult{}, err
	}
	return RemoveResult{
		WorktreeID:    worktreeID,
		Removed:       true,
		BranchDeleted: branchDeleted,
	}, nil
}

func buildBranchSlug(label string) string {
	lower := strings.ToLower(strings.TrimSpace(label))
	slug := strings.Trim(branchSlugRe.ReplaceAllString(lower, "-"), "-")
	if len(slug) > 32 {
		slug = strings.Trim(slug[:32], "-")
	}
	return slug
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	b := []byte(s[:maxBytes])
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b) + "\n...[truncated]"
}

func canonicalPath(p string) string {
	cleaned := filepath.Clean(strings.TrimSpace(p))
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil && resolved != "" {
		return filepath.Clean(resolved)
	}
	return cleaned
}
