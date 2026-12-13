package projects

import (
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
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	storeSchemaVersion    = 1
	idPrefix              = "proj_"
	maxStoreFileBytes     = 4 << 20
	maxProjects           = 1024
	maxHiddenRoots        = 2048
	maxIdempotencyEntries = 256
	maxWorkspaceBytes     = 32768
	gitInitTimeout        = 10 * time.Second
)

// Project is an agent-neutral Modex project record owned by modex-host.
type Project struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Root         string `json:"root"`
	DefaultAgent string `json:"default_agent,omitempty"`
	CreatedAt    int64  `json:"created_at"`
	UpdatedAt    int64  `json:"updated_at"`
}

// CreateOptions specifies parameters for creating or registering a Modex project.
type CreateOptions struct {
	Name           string
	Workspace      string
	IdempotencyKey string
	CreateDir      bool
	InitGit        bool
}

// CreateResult describes a created or idempotently replayed Modex project.
type CreateResult struct {
	Project   Project
	IsGitRepo bool
}

type idempotencyRecord struct {
	Key       string `json:"key"`
	ProjectID string `json:"project_id"`
	Name      string `json:"name"`
	Root      string `json:"root"`
	CreateDir bool   `json:"create_dir"`
	InitGit   bool   `json:"init_git"`
	CreatedAt int64  `json:"created_at"`
}

type persistedState struct {
	Version     int                 `json:"version"`
	Projects    []Project           `json:"projects"`
	HiddenRoots []string            `json:"hidden_roots,omitempty"`
	Idempotency []idempotencyRecord `json:"idempotency,omitempty"`
}

// Store persists Modex-owned projects, hidden_roots tombstones, and the
// create idempotency ledger in a private 0600 JSON file (or in memory when
// opened with an empty stateDir).
type Store struct {
	createMu sync.Mutex
	mu       sync.RWMutex
	path     string

	byID        map[string]Project
	byRoot      map[string]string
	hiddenRoots map[string]struct{}
	idempotency []idempotencyRecord
}

// Open loads or initializes projects.json inside a private stateDir.
// Passing an empty stateDir returns an isolated in-memory Store.
func Open(stateDir string) (*Store, error) {
	s := &Store{
		byID:        map[string]Project{},
		byRoot:      map[string]string{},
		hiddenRoots: map[string]struct{}{},
	}
	stateDir = strings.TrimSpace(stateDir)
	if stateDir == "" {
		return s, nil
	}
	if err := ensurePrivateDir(stateDir); err != nil {
		return nil, err
	}
	s.path = filepath.Join(stateDir, "projects.json")
	f, err := hoststate.OpenPrivateFile(s.path, "project state file")
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxStoreFileBytes+1))
	if err != nil || len(raw) > maxStoreFileBytes {
		return nil, errors.New("invalid project store")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return s, nil
	}
	var disk persistedState
	if err := json.Unmarshal(raw, &disk); err != nil {
		return nil, errors.New("invalid project store JSON")
	}
	for _, p := range disk.Projects {
		if !strings.HasPrefix(p.ID, idPrefix) || len(p.ID) > 128 || !validProjectText(p.Name) || strings.TrimSpace(p.Root) == "" {
			continue
		}
		canon, err := hoststate.CanonicalPath(p.Root)
		if err != nil {
			continue
		}
		p.Root = canon
		s.byID[p.ID] = p
		s.byRoot[canon] = p.ID
	}
	for _, r := range disk.HiddenRoots {
		canon, err := hoststate.CanonicalPath(r)
		if err == nil && canon != "" {
			s.hiddenRoots[canon] = struct{}{}
		}
	}
	for _, rec := range disk.Idempotency {
		if validProjectText(rec.Key) && strings.HasPrefix(rec.ProjectID, idPrefix) && rec.Root != "" {
			s.idempotency = append(s.idempotency, rec)
		}
	}
	if len(s.idempotency) > maxIdempotencyEntries {
		s.idempotency = s.idempotency[len(s.idempotency)-maxIdempotencyEntries:]
	}
	return s, nil
}

func validProjectText(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 256 && !strings.ContainsFunc(s, unicode.IsControl)
}

func newProjectID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return idPrefix + hex.EncodeToString(b[:]), nil
}

func hasTraversalSegment(raw string) bool {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == '/' || r == '\\'
	})
	for _, seg := range fields {
		if seg == ".." {
			return true
		}
	}
	return false
}

// ExpandAndValidateWorkspace validates a user-supplied workspace path, expands
// leading "~/" shorthand against os.UserHomeDir(), rejects traversal, root,
// standalone scratch directories, and $HOME for create/git-init operations, and
// returns the canonical path.
func ExpandAndValidateWorkspace(raw string, createDir, initGit bool) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > maxWorkspaceBytes || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", errors.New("workspace must be an absolute path")
	}
	if hasTraversalSegment(trimmed) {
		return "", errors.New("workspace path must not contain '..' segments")
	}
	expanded := trimmed
	if trimmed == "~" || strings.HasPrefix(trimmed, "~/") || strings.HasPrefix(trimmed, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("home directory unavailable")
		}
		if trimmed == "~" {
			expanded = home
		} else {
			expanded = filepath.Join(home, trimmed[2:])
		}
	} else if strings.HasPrefix(trimmed, "~") {
		return "", errors.New("workspace must use an absolute path or '~/'")
	}
	if !filepath.IsAbs(expanded) {
		return "", errors.New("workspace must be an absolute path")
	}
	canon, err := hoststate.CanonicalPath(expanded)
	if err != nil {
		return "", errors.New("invalid workspace path")
	}
	if filepath.Dir(canon) == canon {
		return "", errors.New("filesystem root cannot be used as a project")
	}
	if hoststate.IsStandaloneWorkspace(canon) {
		return "", errors.New("standalone chat folder cannot be registered as a project")
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		if canonHome, err := hoststate.CanonicalPath(home); err == nil && canon == canonHome && (createDir || initGit) {
			return "", errors.New("home directory cannot be created or initialized as a Git project")
		}
	}
	return canon, nil
}

// IsGitRepo reports whether dir directly contains a .git entry.
func IsGitRepo(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return false
	}
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// Projects returns a deterministic copy of all Modex-owned projects ordered by
// most recently updated first (tie-breaking by ID).
func (s *Store) Projects() []Project {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Project, 0, len(s.byID))
	for _, p := range s.byID {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].UpdatedAt != out[j].UpdatedAt {
			return out[i].UpdatedAt > out[j].UpdatedAt
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns a Modex-owned project by ID.
func (s *Store) Get(id string) (Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p, ok := s.byID[id]
	return p, ok
}

// FindByRoot returns a Modex-owned project matching canonRoot.
func (s *Store) FindByRoot(canonRoot string) (Project, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	id, ok := s.byRoot[canonRoot]
	if !ok {
		return Project{}, false
	}
	p, exists := s.byID[id]
	return p, exists
}

// IsHidden reports whether canonRoot has been tombstoned in hidden_roots.
func (s *Store) IsHidden(canonRoot string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, hidden := s.hiddenRoots[canonRoot]
	return hidden
}

// HiddenRoots returns a snapshot of all tombstoned canonical roots.
func (s *Store) HiddenRoots() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.hiddenRoots))
	for r := range s.hiddenRoots {
		out = append(out, r)
	}
	return out
}

// HideRoot records canonRoot in hidden_roots so externally discovered projects
// at that path do not reappear in Modex.
func (s *Store) HideRoot(canonRoot string) error {
	canon, err := hoststate.CanonicalPath(canonRoot)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, already := s.hiddenRoots[canon]; already {
		return nil
	}
	snap := s.snapshotLocked()
	s.hiddenRoots[canon] = struct{}{}
	if len(s.hiddenRoots) > maxHiddenRoots {
		// Evict deterministic lexicographically smallest entry when above cap.
		roots := make([]string, 0, len(s.hiddenRoots))
		for r := range s.hiddenRoots {
			roots = append(roots, r)
		}
		sort.Strings(roots)
		for _, r := range roots[:len(roots)-maxHiddenRoots] {
			delete(s.hiddenRoots, r)
		}
	}
	if err := s.saveLocked(); err != nil {
		s.restoreLocked(snap)
		return err
	}
	return nil
}

// Delete removes a Modex-owned project by ID and unconditionally records its
// canonical root in hidden_roots (never deleting files on disk).
func (s *Store) Delete(id string) (Project, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.byID[id]
	if !ok {
		return Project{}, false, nil
	}
	snap := s.snapshotLocked()
	delete(s.byID, id)
	if s.byRoot[p.Root] == id {
		delete(s.byRoot, p.Root)
	}
	if p.Root != "" {
		s.hiddenRoots[p.Root] = struct{}{}
	}
	if err := s.saveLocked(); err != nil {
		s.restoreLocked(snap)
		return Project{}, false, err
	}
	return p, true, nil
}

// Create validates inputs, handles idempotent replay, optionally creates
// missing directories (without sudo) and initializes Git, and persists the
// Modex-owned project atomically.
func (s *Store) Create(ctx context.Context, opts CreateOptions, externalRootVisible func(canonRoot string) bool) (CreateResult, error) {
	name := strings.TrimSpace(opts.Name)
	key := strings.TrimSpace(opts.IdempotencyKey)
	if !validProjectText(name) || !validProjectText(key) {
		return CreateResult{}, errors.New("project requires name, workspace and idempotency_key")
	}
	targetRoot, err := ExpandAndValidateWorkspace(opts.Workspace, opts.CreateDir, opts.InitGit)
	if err != nil {
		return CreateResult{}, err
	}

	s.createMu.Lock()
	defer s.createMu.Unlock()

	// 1. Check idempotency ledger BEFORE any filesystem mutation.
	if replay, handled, err := s.checkIdempotency(key, name, targetRoot, opts.CreateDir, opts.InitGit); handled {
		return replay, err
	}

	// 2. Check duplicate against Modex store and any visible external project.
	if _, exists := s.FindByRoot(targetRoot); exists {
		return CreateResult{}, errors.New("project already exists for this folder")
	}
	if externalRootVisible != nil && externalRootVisible(targetRoot) {
		return CreateResult{}, errors.New("project already exists for this folder")
	}

	// 3. Check git availability BEFORE touching the filesystem when git init is needed.
	needGitInit := opts.InitGit && !IsGitRepo(targetRoot)
	var gitBin string
	if needGitInit {
		gitBin, err = exec.LookPath("git")
		if err != nil {
			return CreateResult{}, errors.New("git is not installed on host")
		}
	}

	// 4. Create or verify directory without elevated privileges.
	var createdDirs []string
	var canonRoot string
	if opts.CreateDir {
		createdDirs, canonRoot, err = createMissingDirs(targetRoot)
		if err != nil {
			return CreateResult{}, err
		}
	} else {
		info, statErr := os.Stat(targetRoot)
		if statErr != nil {
			if isPermissionErr(statErr) {
				return CreateResult{}, errors.New("permission denied: cannot access folder")
			}
			return CreateResult{}, errors.New("project folder is unavailable")
		}
		if !info.IsDir() {
			return CreateResult{}, errors.New("project path is not a directory")
		}
		canonRoot, err = hoststate.CanonicalPath(targetRoot)
		if err != nil {
			return CreateResult{}, errors.New("project folder is unavailable")
		}
	}

	rollbackDirs := func() {
		if len(createdDirs) == 0 {
			return
		}
		// Only remove newly created leaf's partial .git if we created the leaf dir.
		leaf := createdDirs[len(createdDirs)-1]
		if needGitInit {
			_ = os.RemoveAll(filepath.Join(leaf, ".git"))
		}
		for i := len(createdDirs) - 1; i >= 0; i-- {
			_ = os.Remove(createdDirs[i])
		}
	}

	// Re-check canonicalized root against forbidden targets & duplicates (covers symlinked ancestors).
	if hoststate.IsStandaloneWorkspace(canonRoot) {
		rollbackDirs()
		return CreateResult{}, errors.New("standalone chat folder cannot be registered as a project")
	}
	if _, exists := s.FindByRoot(canonRoot); exists {
		rollbackDirs()
		return CreateResult{}, errors.New("project already exists for this folder")
	}
	if externalRootVisible != nil && canonRoot != targetRoot && externalRootVisible(canonRoot) {
		rollbackDirs()
		return CreateResult{}, errors.New("project already exists for this folder")
	}

	// 5. Optional git init (stripped GIT_* env, bounded timeout).
	isGit := IsGitRepo(canonRoot)
	if opts.InitGit && !isGit {
		if err := runGitInit(ctx, gitBin, canonRoot); err != nil {
			rollbackDirs()
			return CreateResult{}, err
		}
		isGit = true
	}

	// 6. Persist atomically in projects.json; roll back dirs if persistence fails.
	id, err := newProjectID()
	if err != nil {
		rollbackDirs()
		return CreateResult{}, err
	}
	now := time.Now().UnixMilli()
	proj := Project{
		ID:        id,
		Name:      name,
		Root:      canonRoot,
		CreatedAt: now,
		UpdatedAt: now,
	}

	s.mu.Lock()
	if len(s.byID) >= maxProjects {
		s.mu.Unlock()
		rollbackDirs()
		return CreateResult{}, errors.New("project limit reached")
	}
	snap := s.snapshotLocked()
	delete(s.hiddenRoots, canonRoot)
	s.byID[proj.ID] = proj
	s.byRoot[proj.Root] = proj.ID
	s.idempotency = append(s.idempotency, idempotencyRecord{
		Key:       key,
		ProjectID: proj.ID,
		Name:      proj.Name,
		Root:      proj.Root,
		CreateDir: opts.CreateDir,
		InitGit:   opts.InitGit,
		CreatedAt: now,
	})
	if len(s.idempotency) > maxIdempotencyEntries {
		s.idempotency = s.idempotency[len(s.idempotency)-maxIdempotencyEntries:]
	}
	if err := s.saveLocked(); err != nil {
		s.restoreLocked(snap)
		s.mu.Unlock()
		rollbackDirs()
		return CreateResult{}, err
	}
	s.mu.Unlock()
	return CreateResult{Project: proj, IsGitRepo: isGit}, nil
}

func (s *Store) checkIdempotency(key, name, targetRoot string, createDir, initGit bool) (CreateResult, bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := len(s.idempotency) - 1; i >= 0; i-- {
		rec := s.idempotency[i]
		if rec.Key != key {
			continue
		}
		if rec.Name != name || rec.Root != targetRoot || rec.CreateDir != createDir || rec.InitGit != initGit {
			return CreateResult{}, true, errors.New("idempotency_key conflict")
		}
		proj, exists := s.byID[rec.ProjectID]
		if !exists {
			return CreateResult{}, true, errors.New("idempotency_key already used for a deleted project")
		}
		info, statErr := os.Stat(proj.Root)
		if statErr != nil || !info.IsDir() {
			return CreateResult{}, true, errors.New("project folder is unavailable")
		}
		return CreateResult{Project: proj, IsGitRepo: IsGitRepo(proj.Root)}, true, nil
	}
	return CreateResult{}, false, nil
}

func createMissingDirs(target string) ([]string, string, error) {
	if _, err := os.Lstat(target); err == nil {
		return nil, "", errors.New("folder already exists; choose another name or switch to Existing folder")
	} else if !errors.Is(err, os.ErrNotExist) {
		if isPermissionErr(err) {
			return nil, "", errors.New("permission denied: cannot create folder without elevated privileges")
		}
		return nil, "", fmt.Errorf("cannot inspect folder: %v", err)
	}

	// Walk upward to find the nearest existing ancestor and collect missing segments.
	var missing []string
	cur := target
	for {
		info, err := os.Stat(cur)
		if err == nil {
			if !info.IsDir() {
				return nil, "", errors.New("parent path is not a directory")
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			if isPermissionErr(err) {
				return nil, "", errors.New("permission denied: cannot create folder without elevated privileges")
			}
			return nil, "", fmt.Errorf("cannot access parent folder: %v", err)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil, "", errors.New("parent folder does not exist")
		}
		missing = append(missing, cur)
		cur = parent
	}

	// Create top-to-leaf with os.Mkdir so we track every directory we created.
	created := make([]string, 0, len(missing))
	for i := len(missing) - 1; i >= 0; i-- {
		dir := missing[i]
		if err := os.Mkdir(dir, 0755); err != nil {
			for j := len(created) - 1; j >= 0; j-- {
				_ = os.Remove(created[j])
			}
			if isPermissionErr(err) {
				return nil, "", errors.New("permission denied: cannot create folder without elevated privileges")
			}
			if errors.Is(err, os.ErrExist) {
				return nil, "", errors.New("folder already exists; choose another name or switch to Existing folder")
			}
			return nil, "", fmt.Errorf("cannot create folder: %v", err)
		}
		created = append(created, dir)
	}

	info, err := os.Lstat(target)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		for j := len(created) - 1; j >= 0; j-- {
			_ = os.Remove(created[j])
		}
		return nil, "", errors.New("created folder is invalid")
	}
	canon, err := hoststate.CanonicalPath(target)
	if err != nil {
		for j := len(created) - 1; j >= 0; j-- {
			_ = os.Remove(created[j])
		}
		return nil, "", errors.New("created folder is invalid")
	}
	return created, canon, nil
}

func cleanGitEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		if strings.HasPrefix(kv, "GIT_") {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func runGitInit(ctx context.Context, gitBin, dir string) error {
	if gitBin == "" {
		var err error
		gitBin, err = exec.LookPath("git")
		if err != nil {
			return errors.New("git is not installed on host")
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, gitInitTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, gitBin, "init")
	cmd.Dir = dir
	cmd.Env = cleanGitEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.ToLower(string(out))
		if isPermissionErr(err) || strings.Contains(msg, "permission denied") || strings.Contains(msg, "read-only file system") {
			return errors.New("permission denied: git init cannot write to folder")
		}
		if runCtx.Err() != nil {
			return errors.New("git init timed out")
		}
		return errors.New("git init failed")
	}
	return nil
}

type stateSnapshot struct {
	byID        map[string]Project
	byRoot      map[string]string
	hiddenRoots map[string]struct{}
	idempotency []idempotencyRecord
}

func (s *Store) snapshotLocked() stateSnapshot {
	snap := stateSnapshot{
		byID:        make(map[string]Project, len(s.byID)),
		byRoot:      make(map[string]string, len(s.byRoot)),
		hiddenRoots: make(map[string]struct{}, len(s.hiddenRoots)),
		idempotency: append([]idempotencyRecord(nil), s.idempotency...),
	}
	for k, v := range s.byID {
		snap.byID[k] = v
	}
	for k, v := range s.byRoot {
		snap.byRoot[k] = v
	}
	for k := range s.hiddenRoots {
		snap.hiddenRoots[k] = struct{}{}
	}
	return snap
}

func (s *Store) restoreLocked(snap stateSnapshot) {
	s.byID = snap.byID
	s.byRoot = snap.byRoot
	s.hiddenRoots = snap.hiddenRoots
	s.idempotency = snap.idempotency
}

func (s *Store) saveLocked() error {
	if s.path == "" {
		return nil
	}
	projects := make([]Project, 0, len(s.byID))
	for _, p := range s.byID {
		projects = append(projects, p)
	}
	sort.Slice(projects, func(i, j int) bool { return projects[i].ID < projects[j].ID })
	hidden := make([]string, 0, len(s.hiddenRoots))
	for r := range s.hiddenRoots {
		hidden = append(hidden, r)
	}
	sort.Strings(hidden)
	payload, err := json.MarshalIndent(persistedState{
		Version:     storeSchemaVersion,
		Projects:    projects,
		HiddenRoots: hidden,
		Idempotency: s.idempotency,
	}, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(s.path)
	tmp, err := os.CreateTemp(dir, "projects-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(payload); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
