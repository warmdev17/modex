package checkpoint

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
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/hoststate"
)

const (
	maxIndexBytes     = 16 << 20
	maxGitignoreBytes = 256 * 1024
	maxPendingTurns   = 256
	gcEveryNPrunes    = 20
)

var (
	validCheckpointIDRe = regexp.MustCompile(`^chk_[A-Za-z0-9_-]{1,64}$`)
	validHexOIDRe       = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
)

// defaultNonGitExcludes matches internal/bridge/workspace_files.go conservative
// build/dependency excludes for non-Git directories that lack a root .gitignore.
var defaultNonGitExcludes = []string{
	"node_modules/",
	".venv/",
	"venv/",
	"build/",
	"dist/",
	"target/",
	".gradle/",
	".next/",
	"__pycache__/",
	".cache/",
	".modex/",
}

// GitStore stores workspace snapshots inside isolated bare shadow Git repos
// under a private Modex state directory without touching the user's own .git.
type GitStore struct {
	root        string
	indexPath   string
	reposDir    string
	gitBin      string
	maxPerWS    int
	maxFileSize int64
	now         func() time.Time

	indexMu     sync.Mutex
	checkpoints []Checkpoint

	pendingMu    sync.Mutex
	pendingSeq   int64
	pendingTurns map[string]pendingTurnSnapshot

	wsMuLock   sync.Mutex
	wsMu       map[string]*sync.Mutex
	pruneCount map[string]int

	excludeMu    sync.RWMutex
	excludedDirs []string
}

type pendingTurnSnapshot struct {
	treeOID string
	skipped []string
	summary string
	seq     int64
}

type indexFile struct {
	Checkpoints []Checkpoint `json:"checkpoints"`
}

// GitAvailable reports whether a usable git executable is present in PATH.
func GitAvailable() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// CanInit checks whether git is installed and root can be created/validated as a private directory.
func CanInit(root string) bool {
	if !GitAvailable() || strings.TrimSpace(root) == "" {
		return false
	}
	if err := ensurePrivateDir(root); err != nil {
		return false
	}
	return true
}

// OpenGitStore opens or initializes a shadow Git checkpoint store rooted at root.
func OpenGitStore(root string) (*GitStore, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, errors.New("git executable not found")
	}
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("checkpoint directory is required")
	}
	if err := ensurePrivateDir(root); err != nil {
		return nil, err
	}
	reposDir := filepath.Join(root, "repos")
	if err := ensurePrivateDir(reposDir); err != nil {
		return nil, err
	}
	s := &GitStore{
		root:         root,
		indexPath:    filepath.Join(root, "index.json"),
		reposDir:     reposDir,
		gitBin:       gitBin,
		maxPerWS:     MaxCheckpointsPerWorkspace,
		maxFileSize:  MaxFileBytes,
		now:          time.Now,
		pendingTurns: map[string]pendingTurnSnapshot{},
		wsMu:         map[string]*sync.Mutex{},
		pruneCount:   map[string]int{},
	}
	if err := s.loadIndex(); err != nil {
		return nil, err
	}
	return s, nil
}

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return hoststate.ValidatePrivateDir(dir, "checkpoint directory")
}

func (s *GitStore) loadIndex() error {
	f, err := hoststate.OpenPrivateFile(s.indexPath, "checkpoint file")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxIndexBytes+1))
	if err != nil || len(raw) > maxIndexBytes {
		return errors.New("invalid checkpoint index")
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var parsed indexFile
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return errors.New("invalid checkpoint index JSON")
	}
	valid := make([]Checkpoint, 0, len(parsed.Checkpoints))
	for _, cp := range parsed.Checkpoints {
		if !validCheckpointIDRe.MatchString(cp.ID) || !validHexOIDRe.MatchString(cp.Ref) || cp.Workspace == "" {
			continue
		}
		valid = append(valid, cp)
	}
	s.checkpoints = valid
	return nil
}

func (s *GitStore) saveIndexLocked() error {
	raw, err := json.MarshalIndent(indexFile{Checkpoints: s.checkpoints}, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	tmp, err := os.CreateTemp(s.root, "index-*.tmp")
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
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.indexPath); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func (s *GitStore) workspaceLock(canonWS string) *sync.Mutex {
	s.wsMuLock.Lock()
	defer s.wsMuLock.Unlock()
	mu, ok := s.wsMu[canonWS]
	if !ok {
		mu = &sync.Mutex{}
		s.wsMu[canonWS] = mu
	}
	return mu
}

func (s *GitStore) shadowRepoPath(canonWS string) string {
	sum := sha256.Sum256([]byte(canonWS))
	return filepath.Join(s.reposDir, hex.EncodeToString(sum[:12])+".git")
}

func (s *GitStore) skippedSidecarPath(shadowRepo, cpID string) string {
	return filepath.Join(shadowRepo, "modex-skipped", cpID+".nul")
}

func (s *GitStore) preservedExcludesPath(shadowRepo string) string {
	return filepath.Join(shadowRepo, "modex-preserved-excludes")
}

func (s *GitStore) preservedTrackedPath(shadowRepo string) string {
	return filepath.Join(shadowRepo, "modex-preserved-tracked")
}

func truncateGitignore(raw []byte) []byte {
	if len(raw) <= maxGitignoreBytes {
		return raw
	}
	cut := raw[:maxGitignoreBytes]
	idx := bytes.LastIndexByte(cut, '\n')
	if idx < 0 {
		return nil
	}
	return cut[:idx+1]
}

func (s *GitStore) readPreservedExcludes(shadowRepo string) []byte {
	f, err := hoststate.OpenPrivateFile(s.preservedExcludesPath(shadowRepo), "checkpoint file")
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxGitignoreBytes+1))
	if err != nil || len(raw) == 0 || len(raw) > maxGitignoreBytes {
		return nil
	}
	return raw
}

func (s *GitStore) writePreservedExcludes(shadowRepo string, data []byte) error {
	path := s.preservedExcludesPath(shadowRepo)
	data = truncateGitignore(data)
	if len(data) == 0 {
		_ = os.Remove(path)
		return nil
	}
	if err := ensurePrivateDir(shadowRepo); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0600)
}

func (s *GitStore) readPreservedTracked(shadowRepo string) []string {
	f, err := hoststate.OpenPrivateFile(s.preservedTrackedPath(shadowRepo), "checkpoint file")
	if err != nil {
		return nil
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 8*1024*1024))
	if err != nil || len(raw) == 0 {
		return nil
	}
	var out []string
	for _, item := range bytes.Split(raw, []byte{0}) {
		if len(item) > 0 {
			rel := string(item)
			if isSafeRelativePath(rel) {
				out = append(out, rel)
			}
		}
	}
	return out
}

func (s *GitStore) writePreservedTracked(shadowRepo string, paths []string) error {
	path := s.preservedTrackedPath(shadowRepo)
	if len(paths) == 0 {
		_ = os.Remove(path)
		return nil
	}
	if err := ensurePrivateDir(shadowRepo); err != nil {
		return err
	}
	var buf bytes.Buffer
	for _, p := range paths {
		if !isSafeRelativePath(p) {
			continue
		}
		buf.WriteString(p)
		buf.WriteByte(0)
	}
	if buf.Len() == 0 {
		_ = os.Remove(path)
		return nil
	}
	return os.WriteFile(path, buf.Bytes(), 0600)
}

func (s *GitStore) clearPreservedExcludes(shadowRepo string) {
	_ = os.Remove(s.preservedExcludesPath(shadowRepo))
	_ = os.Remove(s.preservedTrackedPath(shadowRepo))
}

func (s *GitStore) readTreeRootGitignore(ctx context.Context, shadowRepo, treeOID string) []byte {
	blobOID, ok := s.rootGitignoreBlobOID(ctx, shadowRepo, treeOID)
	if !ok {
		return nil
	}
	raw, err := s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "cat-file", "blob", blobOID)
	if err != nil || len(raw) == 0 {
		return nil
	}
	return truncateGitignore(raw)
}

func (s *GitStore) ensureShadowRepo(ctx context.Context, shadowRepo string) error {
	if _, err := os.Stat(filepath.Join(shadowRepo, "HEAD")); err == nil {
		return hoststate.ValidatePrivateDir(shadowRepo, "checkpoint directory")
	}
	if err := ensurePrivateDir(shadowRepo); err != nil {
		return err
	}
	if _, err := s.runGit(ctx, shadowRepo, "", "", "", nil, "init", "--bare"); err != nil {
		return fmt.Errorf("init shadow repo: %w", err)
	}
	if err := ensurePrivateDir(filepath.Join(shadowRepo, "modex-skipped")); err != nil {
		return err
	}
	return nil
}

func cleanGitEnv(shadowRepo, workspace, indexFile string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+10)
	for _, entry := range base {
		key := entry
		if idx := strings.IndexByte(entry, '='); idx >= 0 {
			key = entry[:idx]
		}
		if strings.HasPrefix(key, "GIT_") {
			continue
		}
		out = append(out, entry)
	}
	out = append(out,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_CONFIG_NOSYSTEM=1",
		"LC_ALL=C",
		"GIT_AUTHOR_NAME=Modex",
		"GIT_AUTHOR_EMAIL=modex@local",
		"GIT_COMMITTER_NAME=Modex",
		"GIT_COMMITTER_EMAIL=modex@local",
		"GIT_AUTHOR_DATE=1700000000 +0000",
		"GIT_COMMITTER_DATE=1700000000 +0000",
	)
	if shadowRepo != "" {
		out = append(out, "GIT_DIR="+shadowRepo)
	}
	if workspace != "" {
		out = append(out, "GIT_WORK_TREE="+workspace)
	}
	if indexFile != "" {
		out = append(out, "GIT_INDEX_FILE="+indexFile)
	}
	return out
}

func (s *GitStore) runGit(ctx context.Context, shadowRepo, workspace, indexFile, dir string, stdin []byte, args ...string) ([]byte, error) {
	fullArgs := make([]string, 0, len(args)+8)
	fullArgs = append(fullArgs,
		"-c", "core.autocrlf=false",
		"-c", "core.safecrlf=false",
		"-c", "core.quotepath=false",
		"-c", "core.symlinks=true",
	)
	fullArgs = append(fullArgs, args...)
	cmd := exec.CommandContext(ctx, s.gitBin, fullArgs...)
	cmd.Env = cleanGitEnv(shadowRepo, workspace, indexFile)
	if dir != "" {
		cmd.Dir = dir
	} else if workspace != "" {
		cmd.Dir = workspace
	}
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

func isGitWorkspace(workspace string) bool {
	_, err := os.Lstat(filepath.Join(workspace, ".git"))
	return err == nil
}

// AddExcludedDir registers an internal directory (e.g., Modex host/agent state)
// to exclude from workspace snapshots whenever it is nested inside a workspace.
func (s *GitStore) AddExcludedDir(dir string) {
	if s == nil {
		return
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		return
	}
	canon, err := hoststate.CanonicalPath(dir)
	if err != nil || canon == "" {
		canon = filepath.Clean(dir)
	}
	s.excludeMu.Lock()
	defer s.excludeMu.Unlock()
	for _, existing := range s.excludedDirs {
		if existing == canon {
			return
		}
	}
	s.excludedDirs = append(s.excludedDirs, canon)
}

func escapeGitignoreSegment(rel string) string {
	slash := filepath.ToSlash(rel)
	if slash == "" || strings.ContainsAny(slash, "\r\n\x00") {
		return ""
	}
	var b strings.Builder
	for i := 0; i < len(slash); i++ {
		c := slash[i]
		if (i == 0 && (c == '#' || c == '!')) || c == '\\' || c == '*' || c == '?' || c == '[' || c == ']' {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
	return b.String()
}

func (s *GitStore) internalExcludeLines(workspace string) []string {
	canonWS, err := hoststate.CanonicalPath(workspace)
	if err != nil || canonWS == "" {
		canonWS = filepath.Clean(workspace)
	}
	s.excludeMu.RLock()
	candidates := make([]string, 0, 1+len(s.excludedDirs))
	candidates = append(candidates, s.root)
	candidates = append(candidates, s.excludedDirs...)
	s.excludeMu.RUnlock()

	seen := map[string]bool{}
	var lines []string
	for _, dir := range candidates {
		dir = strings.TrimSpace(dir)
		if dir == "" {
			continue
		}
		target, err := hoststate.CanonicalPath(dir)
		if err != nil || target == "" {
			target = filepath.Clean(dir)
		}
		rel, err := filepath.Rel(canonWS, target)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		seg := escapeGitignoreSegment(rel)
		if seg == "" || seen[seg] {
			continue
		}
		seen[seg] = true
		lines = append(lines, "/"+seg+"/")
	}
	return lines
}

func (s *GitStore) syncExcludeFile(ctx context.Context, shadowRepo, workspace string, forceDefaultNonGit bool, extraExcludes []byte) error {
	infoDir := filepath.Join(shadowRepo, "info")
	if err := os.MkdirAll(infoDir, 0700); err != nil {
		return err
	}
	var buf bytes.Buffer
	// Anchor .git to the worktree root so nested subrepo/.git stays visible to git's
	// embedded-repository detector (which skips subrepo/ as a whole directory).
	buf.WriteString("/.git\n")
	if stateLines := s.internalExcludeLines(workspace); len(stateLines) > 0 {
		buf.WriteString("\n# modex internal state\n")
		for _, line := range stateLines {
			buf.WriteString(line)
			buf.WriteByte('\n')
		}
	}

	if isGitWorkspace(workspace) {
		// Copy the real repo/worktree's local info/exclude if present without writing to it.
		cmd := exec.CommandContext(ctx, s.gitBin, "rev-parse", "--git-path", "info/exclude")
		cmd.Dir = workspace
		cmd.Env = cleanGitEnv("", "", "")
		if out, err := cmd.Output(); err == nil {
			excludePath := strings.TrimSpace(string(out))
			if excludePath != "" {
				if !filepath.IsAbs(excludePath) {
					excludePath = filepath.Join(workspace, excludePath)
				}
				if raw, readErr := os.ReadFile(excludePath); readErr == nil && len(raw) > 0 {
					buf.WriteString("\n# synced from workspace info/exclude\n")
					buf.Write(raw)
					if raw[len(raw)-1] != '\n' {
						buf.WriteByte('\n')
					}
				}
			}
		}
	}

	_, giErr := os.Lstat(filepath.Join(workspace, ".gitignore"))
	missingRootGI := os.IsNotExist(giErr)
	if missingRootGI || (!isGitWorkspace(workspace) && forceDefaultNonGit) {
		// Keep conservative build/dependency ignores active whenever root .gitignore is absent
		// (including after restoring past an added .gitignore in either Git or non-Git dirs).
		buf.WriteString("\n# default non-git ignores\n")
		for _, pattern := range defaultNonGitExcludes {
			buf.WriteString(pattern)
			buf.WriteByte('\n')
		}
	}
	if missingRootGI {
		if preserved := s.readPreservedExcludes(shadowRepo); len(preserved) > 0 {
			buf.WriteString("\n# preserved from deleted root .gitignore\n")
			buf.Write(preserved)
			if preserved[len(preserved)-1] != '\n' {
				buf.WriteByte('\n')
			}
		}
	}
	if len(extraExcludes) > 0 {
		buf.WriteString("\n# extra restore target ignores\n")
		buf.Write(extraExcludes)
		if extraExcludes[len(extraExcludes)-1] != '\n' {
			buf.WriteByte('\n')
		}
	}
	return os.WriteFile(filepath.Join(infoDir, "exclude"), buf.Bytes(), 0600)
}

func newCheckpointID(now time.Time) (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return fmt.Sprintf("chk_%d_%s", now.UnixMilli(), hex.EncodeToString(b[:])), nil
}

func isSafeRelativePath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.ContainsRune(rel, 0) {
		return false
	}
	if rel == ".git" || strings.HasPrefix(rel, ".git/") {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || seg == ".git" {
			return false
		}
	}
	return true
}

func (s *GitStore) createTempIndex(shadowRepo string) (string, func(), error) {
	f, err := os.CreateTemp(shadowRepo, "idx-*")
	if err != nil {
		return "", nil, err
	}
	name := f.Name()
	// git requires GIT_INDEX_FILE to either not exist yet or be a valid index file.
	_ = f.Close()
	_ = os.Remove(name)
	return name, func() { _ = os.Remove(name) }, nil
}

type capturedTree struct {
	treeOID      string
	skippedPaths []string
}

func (s *GitStore) captureWorkspaceTree(ctx context.Context, shadowRepo, workspace string, forceDefaultNonGit bool, extraExcludes []byte) (capturedTree, error) {
	if err := s.ensureShadowRepo(ctx, shadowRepo); err != nil {
		return capturedTree{}, err
	}
	if err := s.syncExcludeFile(ctx, shadowRepo, workspace, forceDefaultNonGit, extraExcludes); err != nil {
		return capturedTree{}, err
	}
	idxFile, cleanupIdx, err := s.createTempIndex(shadowRepo)
	if err != nil {
		return capturedTree{}, err
	}
	defer cleanupIdx()

	// Empty temporary index means --others --exclude-standard enumerates all non-ignored files
	// while skipping embedded git repositories (emitted with a trailing slash).
	rawList, err := s.runGit(ctx, shadowRepo, workspace, idxFile, workspace, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return capturedTree{}, err
	}

	var stageBuf bytes.Buffer
	var skipped []string
	stageCount := 0
	seenPaths := map[string]bool{}
	appendPath := func(rel string) {
		if strings.HasSuffix(rel, "/") || !isSafeRelativePath(rel) || seenPaths[rel] {
			return
		}
		seenPaths[rel] = true
		fullPath := filepath.Join(workspace, filepath.FromSlash(rel))
		info, statErr := os.Lstat(fullPath)
		if statErr != nil || info.Mode().IsDir() || (!info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0) {
			return
		}
		if info.Mode().IsRegular() && info.Size() > s.maxFileSize {
			skipped = append(skipped, rel)
			return
		}
		stageBuf.WriteString(rel)
		stageBuf.WriteByte(0)
		stageCount++
	}
	for _, item := range bytes.Split(rawList, []byte{0}) {
		if len(item) == 0 {
			continue
		}
		appendPath(string(item))
	}
	if _, giErr := os.Lstat(filepath.Join(workspace, ".gitignore")); os.IsNotExist(giErr) {
		if len(s.readPreservedExcludes(shadowRepo)) > 0 {
			for _, rel := range s.readPreservedTracked(shadowRepo) {
				appendPath(rel)
			}
		}
	}
	sort.Strings(skipped)

	if stageCount > 0 {
		if _, err := s.runGit(ctx, shadowRepo, workspace, idxFile, workspace, stageBuf.Bytes(), "update-index", "--add", "--replace", "-z", "--stdin"); err != nil {
			return capturedTree{}, err
		}
	}
	treeOut, err := s.runGit(ctx, shadowRepo, workspace, idxFile, workspace, nil, "write-tree")
	if err != nil {
		return capturedTree{}, err
	}
	treeOID := strings.TrimSpace(string(treeOut))
	if !validHexOIDRe.MatchString(treeOID) {
		return capturedTree{}, errors.New("unexpected tree OID")
	}
	return capturedTree{treeOID: treeOID, skippedPaths: skipped}, nil
}

func (s *GitStore) persistSnapshotLocked(ctx context.Context, shadowRepo, canonWS string, ev execution.TurnEvent, kind string, captured capturedTree) (Checkpoint, error) {
	now := s.now().UTC()
	id, err := newCheckpointID(now)
	if err != nil {
		return Checkpoint{}, err
	}
	commitOut, err := s.runGit(ctx, shadowRepo, canonWS, "", canonWS, nil, "commit-tree", captured.treeOID, "-m", id)
	if err != nil {
		return Checkpoint{}, err
	}
	commitOID := strings.TrimSpace(string(commitOut))
	if !validHexOIDRe.MatchString(commitOID) {
		return Checkpoint{}, errors.New("unexpected commit OID")
	}
	refName := "refs/modex/chk/" + id
	if _, err := s.runGit(ctx, shadowRepo, canonWS, "", canonWS, nil, "update-ref", refName, commitOID); err != nil {
		return Checkpoint{}, err
	}
	if err := s.writeSkippedSidecar(shadowRepo, id, captured.skippedPaths); err != nil {
		return Checkpoint{}, err
	}

	cp := Checkpoint{
		ID:                id,
		ConversationID:    strings.TrimSpace(ev.ConversationID),
		ThreadID:          strings.TrimSpace(ev.ThreadID),
		TurnID:            strings.TrimSpace(ev.TurnID),
		Runtime:           strings.TrimSpace(ev.Runtime),
		Workspace:         canonWS,
		Kind:              kind,
		CreatedAt:         now,
		Summary:           PromptSnippet(ev.Summary),
		Ref:               commitOID,
		TreeOID:           captured.treeOID,
		SkippedLargeFiles: len(captured.skippedPaths),
	}

	var pruned []Checkpoint
	s.indexMu.Lock()
	prev := append([]Checkpoint(nil), s.checkpoints...)
	s.checkpoints = append(s.checkpoints, cp)
	pruned = s.pruneWorkspaceLocked(canonWS)
	saveErr := s.saveIndexLocked()
	if saveErr != nil {
		s.checkpoints = prev
	}
	s.indexMu.Unlock()
	if saveErr != nil {
		return Checkpoint{}, saveErr
	}

	if len(pruned) > 0 {
		for _, old := range pruned {
			_, _ = s.runGit(ctx, shadowRepo, canonWS, "", canonWS, nil, "update-ref", "-d", "refs/modex/chk/"+old.ID)
			_ = os.Remove(s.skippedSidecarPath(shadowRepo, old.ID))
		}
		s.maybeTriggerGCLocked(ctx, shadowRepo, len(pruned))
	}
	return cp, nil
}

func (s *GitStore) pruneWorkspaceLocked(canonWS string) []Checkpoint {
	var indices []int
	for i, cp := range s.checkpoints {
		if cp.Workspace == canonWS {
			indices = append(indices, i)
		}
	}
	excess := len(indices) - s.maxPerWS
	if excess <= 0 {
		return nil
	}
	dropSet := make(map[int]bool, excess)
	pruned := make([]Checkpoint, 0, excess)
	for i := 0; i < excess; i++ {
		idx := indices[i]
		dropSet[idx] = true
		pruned = append(pruned, s.checkpoints[idx])
	}
	kept := make([]Checkpoint, 0, len(s.checkpoints)-excess)
	for i, cp := range s.checkpoints {
		if !dropSet[i] {
			kept = append(kept, cp)
		}
	}
	s.checkpoints = kept
	return pruned
}

// maybeTriggerGCLocked runs a bounded synchronous `git gc --auto` while the caller
// holds wsLock, preventing packed-refs.lock races and dangling background goroutines.
func (s *GitStore) maybeTriggerGCLocked(ctx context.Context, shadowRepo string, dropped int) {
	s.wsMuLock.Lock()
	s.pruneCount[shadowRepo] += dropped
	shouldGC := s.pruneCount[shadowRepo] >= gcEveryNPrunes
	if shouldGC {
		s.pruneCount[shadowRepo] = 0
	}
	s.wsMuLock.Unlock()
	if !shouldGC {
		return
	}
	gcCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, _ = s.runGit(gcCtx, shadowRepo, "", "", shadowRepo, nil, "gc", "--auto")
}

func (s *GitStore) writeSkippedSidecar(shadowRepo, cpID string, paths []string) error {
	sidecarDir := filepath.Join(shadowRepo, "modex-skipped")
	if err := ensurePrivateDir(sidecarDir); err != nil {
		return err
	}
	path := s.skippedSidecarPath(shadowRepo, cpID)
	if len(paths) == 0 {
		_ = os.Remove(path)
		return nil
	}
	var buf bytes.Buffer
	for _, p := range paths {
		buf.WriteString(p)
		buf.WriteByte(0)
	}
	return os.WriteFile(path, buf.Bytes(), 0600)
}

func (s *GitStore) readSkippedSidecar(shadowRepo, cpID string) map[string]bool {
	out := map[string]bool{}
	f, err := hoststate.OpenPrivateFile(s.skippedSidecarPath(shadowRepo, cpID), "checkpoint file")
	if err != nil {
		return out
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxIndexBytes))
	if err != nil {
		return out
	}
	for _, item := range bytes.Split(raw, []byte{0}) {
		if len(item) > 0 {
			out[string(item)] = true
		}
	}
	return out
}

func resolveProjectWorkspace(workspace string) (string, error) {
	canon, err := hoststate.CanonicalPath(workspace)
	if err != nil {
		return "", errors.New("workspace is required")
	}
	if hoststate.IsStandaloneWorkspace(canon) {
		return "", ErrStandaloneWorkspace
	}
	info, err := os.Stat(canon)
	if err != nil || !info.IsDir() {
		return "", errors.New("workspace directory is unavailable")
	}
	return canon, nil
}

func pendingTurnKey(threadID, conversationID, canonWS string) string {
	id := strings.TrimSpace(threadID)
	if id == "" {
		id = strings.TrimSpace(conversationID)
	}
	return id + "\x00" + canonWS
}

func (s *GitStore) recordPendingTurn(threadID, conversationID, canonWS, treeOID string, skipped []string, summary string) {
	key := pendingTurnKey(threadID, conversationID, canonWS)
	if strings.HasPrefix(key, "\x00") {
		return
	}
	copiedSkipped := append([]string(nil), skipped...)
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	if s.pendingTurns == nil {
		s.pendingTurns = map[string]pendingTurnSnapshot{}
	}
	if _, exists := s.pendingTurns[key]; !exists && len(s.pendingTurns) >= maxPendingTurns {
		oldestKey := ""
		var oldestSeq int64
		for k, v := range s.pendingTurns {
			if oldestKey == "" || v.seq < oldestSeq {
				oldestKey = k
				oldestSeq = v.seq
			}
		}
		if oldestKey != "" {
			delete(s.pendingTurns, oldestKey)
		}
	}
	s.pendingSeq++
	s.pendingTurns[key] = pendingTurnSnapshot{
		treeOID: treeOID,
		skipped: copiedSkipped,
		summary: summary,
		seq:     s.pendingSeq,
	}
}

func (s *GitStore) popPendingTurn(threadID, conversationID, canonWS string) (pendingTurnSnapshot, bool) {
	key := pendingTurnKey(threadID, conversationID, canonWS)
	if strings.HasPrefix(key, "\x00") {
		return pendingTurnSnapshot{}, false
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	snap, ok := s.pendingTurns[key]
	if ok {
		delete(s.pendingTurns, key)
	}
	return snap, ok
}

// DiscardPending removes any pre-registered pending turn baseline when a turn aborts
// after CaptureBefore but before execution starts.
func (s *GitStore) DiscardPending(ev execution.TurnEvent) {
	id := strings.TrimSpace(ev.ThreadID)
	if id == "" {
		id = strings.TrimSpace(ev.ConversationID)
	}
	if id == "" {
		return
	}
	if strings.TrimSpace(ev.Workspace) != "" {
		if canonWS, err := hoststate.CanonicalPath(ev.Workspace); err == nil && canonWS != "" {
			s.popPendingTurn(ev.ThreadID, ev.ConversationID, canonWS)
			return
		}
	}
	prefix := id + "\x00"
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	for k := range s.pendingTurns {
		if strings.HasPrefix(k, prefix) {
			delete(s.pendingTurns, k)
		}
	}
}

func equalStringSlices(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func sameSkippedSet(sidecar map[string]bool, paths []string) bool {
	if len(sidecar) != len(paths) {
		return false
	}
	for _, p := range paths {
		if !sidecar[p] {
			return false
		}
	}
	return true
}

func matchesOwnerAndWorkspace(cp Checkpoint, threadID, conversationID, canonWS string) bool {
	if canonWS != "" && cp.Workspace != canonWS {
		return false
	}
	if conversationID != "" && cp.ConversationID == conversationID {
		return true
	}
	return threadID != "" && cp.ThreadID == threadID
}

func (s *GitStore) ownedCheckpointsCopy(threadID, conversationID, canonWS string) []Checkpoint {
	threadID = strings.TrimSpace(threadID)
	conversationID = strings.TrimSpace(conversationID)
	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	out := make([]Checkpoint, 0, len(s.checkpoints))
	for i := len(s.checkpoints) - 1; i >= 0; i-- {
		cp := s.checkpoints[i]
		if matchesOwnerAndWorkspace(cp, threadID, conversationID, canonWS) {
			out = append(out, cp)
		}
	}
	return out
}

func (s *GitStore) matchCheckpointForTreeLocked(ctx context.Context, shadowRepo string, candidates []Checkpoint, current capturedTree) (Checkpoint, bool) {
	if len(candidates) == 0 {
		return Checkpoint{}, false
	}
	backfill := map[string]string{}
	var matched Checkpoint
	found := false
	for _, cp := range candidates {
		treeOID := cp.TreeOID
		if treeOID == "" {
			resolved, err := s.resolveCommitTree(ctx, shadowRepo, cp.Ref)
			if err != nil {
				continue
			}
			treeOID = resolved
			backfill[cp.ID] = treeOID
		}
		if treeOID != current.treeOID {
			continue
		}
		if sameSkippedSet(s.readSkippedSidecar(shadowRepo, cp.ID), current.skippedPaths) {
			matched = cp
			matched.TreeOID = treeOID
			found = true
			break
		}
	}
	if len(backfill) > 0 {
		s.indexMu.Lock()
		for i := range s.checkpoints {
			if oid, ok := backfill[s.checkpoints[i].ID]; ok && s.checkpoints[i].TreeOID == "" {
				s.checkpoints[i].TreeOID = oid
			}
		}
		s.indexMu.Unlock()
	}
	return matched, found
}

// CaptureBefore snapshots the canonical workspace prior to starting a turn.
// On a workspace's first turn for a thread, it records an "initial" baseline.
// On later turns it avoids duplicating already-saved states, creating a
// "before_turn" checkpoint only when unsaved manual/external disk changes exist.
func (s *GitStore) CaptureBefore(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error) {
	canonWS, err := resolveProjectWorkspace(ev.Workspace)
	if err != nil {
		return Checkpoint{}, err
	}
	wsLock := s.workspaceLock(canonWS)
	wsLock.Lock()
	defer wsLock.Unlock()

	shadowRepo := s.shadowRepoPath(canonWS)
	captured, err := s.captureWorkspaceTree(ctx, shadowRepo, canonWS, false, nil)
	if err != nil {
		return Checkpoint{}, err
	}
	summary := PromptSnippet(ev.Summary)
	s.recordPendingTurn(ev.ThreadID, ev.ConversationID, canonWS, captured.treeOID, captured.skippedPaths, summary)

	candidates := s.ownedCheckpointsCopy(ev.ThreadID, ev.ConversationID, canonWS)
	if len(candidates) == 0 {
		baselineEv := ev
		baselineEv.Summary = ""
		return s.persistSnapshotLocked(ctx, shadowRepo, canonWS, baselineEv, KindInitial, captured)
	}
	if _, matched := s.matchCheckpointForTreeLocked(ctx, shadowRepo, candidates, captured); matched {
		return Checkpoint{}, nil
	}
	return s.persistSnapshotLocked(ctx, shadowRepo, canonWS, ev, KindBeforeTurn, captured)
}

// CaptureAfter persists an "after_turn" version-history checkpoint when a turn finishes
// with actual workspace file changes compared to the pre-turn state.
func (s *GitStore) CaptureAfter(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error) {
	canonWS, err := resolveProjectWorkspace(ev.Workspace)
	if err != nil {
		return Checkpoint{}, err
	}
	wsLock := s.workspaceLock(canonWS)
	wsLock.Lock()
	defer wsLock.Unlock()

	pending, hasPending := s.popPendingTurn(ev.ThreadID, ev.ConversationID, canonWS)
	summary := PromptSnippet(ev.Summary)
	if summary == "" && hasPending {
		summary = pending.summary
	}
	shadowRepo := s.shadowRepoPath(canonWS)
	if _, giErr := os.Lstat(filepath.Join(canonWS, ".gitignore")); giErr == nil {
		s.clearPreservedExcludes(shadowRepo)
	}
	captured, err := s.captureWorkspaceTree(ctx, shadowRepo, canonWS, false, nil)
	if err != nil {
		return Checkpoint{}, err
	}
	if hasPending {
		if captured.treeOID == pending.treeOID && equalStringSlices(captured.skippedPaths, pending.skipped) {
			return Checkpoint{}, nil
		}
	} else {
		candidates := s.ownedCheckpointsCopy(ev.ThreadID, ev.ConversationID, canonWS)
		if len(candidates) > 0 {
			if _, matched := s.matchCheckpointForTreeLocked(ctx, shadowRepo, candidates[:1], captured); matched {
				return Checkpoint{}, nil
			}
		}
	}
	afterEv := ev
	afterEv.Summary = summary
	return s.persistSnapshotLocked(ctx, shadowRepo, canonWS, afterEv, KindAfterTurn, captured)
}

// CurrentCheckpointID returns the ID of the newest owned checkpoint whose tree and skipped
// large-file set currently match the workspace on disk, or "" if modified/unsaved.
func (s *GitStore) CurrentCheckpointID(ctx context.Context, threadID, conversationID, workspace string) string {
	threadID = strings.TrimSpace(threadID)
	conversationID = strings.TrimSpace(conversationID)
	workspace = strings.TrimSpace(workspace)
	if workspace != "" && hoststate.IsStandaloneWorkspace(workspace) {
		return ""
	}
	if workspace == "" {
		candidates := s.ownedCheckpointsCopy(threadID, conversationID, "")
		if len(candidates) == 0 {
			return ""
		}
		workspace = candidates[0].Workspace
	}
	canonWS, err := resolveProjectWorkspace(workspace)
	if err != nil {
		return ""
	}
	if len(s.ownedCheckpointsCopy(threadID, conversationID, canonWS)) == 0 {
		return ""
	}
	wsLock := s.workspaceLock(canonWS)
	wsLock.Lock()
	defer wsLock.Unlock()

	return s.currentCheckpointIDLocked(ctx, threadID, conversationID, canonWS)
}

func (s *GitStore) currentCheckpointIDLocked(ctx context.Context, threadID, conversationID, canonWS string) string {
	candidates := s.ownedCheckpointsCopy(threadID, conversationID, canonWS)
	if len(candidates) == 0 {
		return ""
	}
	shadowRepo := s.shadowRepoPath(canonWS)
	captured, err := s.captureWorkspaceTree(ctx, shadowRepo, canonWS, false, nil)
	if err != nil {
		return ""
	}
	matched, ok := s.matchCheckpointForTreeLocked(ctx, shadowRepo, candidates, captured)
	if !ok {
		return ""
	}
	return matched.ID
}

// ListWithCurrent atomically reads newest-first checkpoints and resolves the current
// checkpoint ID under wsLock when a workspace is available, preventing torn list/current pairs.
func (s *GitStore) ListWithCurrent(ctx context.Context, threadID, conversationID, workspace string, limit int) ([]Checkpoint, string, error) {
	workspace = strings.TrimSpace(workspace)
	if workspace != "" && hoststate.IsStandaloneWorkspace(workspace) {
		return nil, "", ErrStandaloneWorkspace
	}
	threadID = strings.TrimSpace(threadID)
	conversationID = strings.TrimSpace(conversationID)

	resolveWS := workspace
	if resolveWS == "" {
		candidates := s.ownedCheckpointsCopy(threadID, conversationID, "")
		if len(candidates) > 0 {
			resolveWS = candidates[0].Workspace
		}
	}
	canonWS, wsErr := resolveProjectWorkspace(resolveWS)
	if wsErr == nil && canonWS != "" {
		wsLock := s.workspaceLock(canonWS)
		wsLock.Lock()
		defer wsLock.Unlock()

		items, err := s.List(ctx, threadID, conversationID, workspace, limit)
		if err != nil {
			return nil, "", err
		}
		currentID := ""
		if len(items) > 0 {
			curCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			currentID = s.currentCheckpointIDLocked(curCtx, threadID, conversationID, canonWS)
			cancel()
		}
		return items, currentID, nil
	}

	items, err := s.List(ctx, threadID, conversationID, workspace, limit)
	return items, "", err
}

// List returns newest-first checkpoints matching threadID or conversationID.
func (s *GitStore) List(_ context.Context, threadID, conversationID, workspace string, limit int) ([]Checkpoint, error) {
	if strings.TrimSpace(workspace) != "" && hoststate.IsStandaloneWorkspace(workspace) {
		return nil, ErrStandaloneWorkspace
	}
	if limit <= 0 || limit > MaxCheckpointsPerWorkspace {
		limit = 30
	}
	threadID = strings.TrimSpace(threadID)
	conversationID = strings.TrimSpace(conversationID)

	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	out := make([]Checkpoint, 0, min(limit, len(s.checkpoints)))
	for i := len(s.checkpoints) - 1; i >= 0; i-- {
		cp := s.checkpoints[i]
		matched := false
		if conversationID != "" && cp.ConversationID == conversationID {
			matched = true
		} else if threadID != "" && cp.ThreadID == threadID {
			matched = true
		}
		if !matched {
			continue
		}
		out = append(out, cp)
		if len(out) >= limit {
			break
		}
	}
	return out, nil
}

func (s *GitStore) lookupOwned(threadID, conversationID, checkpointID string) (Checkpoint, error) {
	checkpointID = strings.TrimSpace(checkpointID)
	if !validCheckpointIDRe.MatchString(checkpointID) {
		return Checkpoint{}, ErrInvalidCheckpointID
	}
	threadID = strings.TrimSpace(threadID)
	conversationID = strings.TrimSpace(conversationID)

	s.indexMu.Lock()
	defer s.indexMu.Unlock()
	for i := len(s.checkpoints) - 1; i >= 0; i-- {
		cp := s.checkpoints[i]
		if cp.ID != checkpointID {
			continue
		}
		if conversationID != "" && cp.ConversationID == conversationID {
			return cp, nil
		}
		if threadID != "" && cp.ThreadID == threadID {
			return cp, nil
		}
		return Checkpoint{}, ErrCheckpointNotFound
	}
	return Checkpoint{}, ErrCheckpointNotFound
}

type rawDiffOp struct {
	status string // "A", "M", "T", "D"
	path   string
}

func parseDiffTreeRawZ(raw []byte) []rawDiffOp {
	parts := bytes.Split(raw, []byte{0})
	ops := make([]rawDiffOp, 0, len(parts)/2)
	for i := 0; i+1 < len(parts); i += 2 {
		meta := string(parts[i])
		path := string(parts[i+1])
		if !strings.HasPrefix(meta, ":") || !isSafeRelativePath(path) {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) < 5 {
			continue
		}
		status := fields[4]
		if len(status) > 0 {
			status = status[:1]
		}
		if status != "A" && status != "M" && status != "T" && status != "D" {
			continue
		}
		ops = append(ops, rawDiffOp{status: status, path: path})
	}
	return ops
}

type restorePlan struct {
	target       Checkpoint
	shadowRepo   string
	targetTree   string
	current      capturedTree
	ops          []rawDiffOp
	filesAdded   int
	filesMod     int
	filesDel     int
	conflictPath string
}

func (s *GitStore) resolveCommitTree(ctx context.Context, shadowRepo, commitOID string) (string, error) {
	out, err := s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "rev-parse", "--verify", commitOID+"^{tree}")
	if err != nil {
		return "", ErrCheckpointNotFound
	}
	treeOID := strings.TrimSpace(string(out))
	if !validHexOIDRe.MatchString(treeOID) {
		return "", ErrCheckpointNotFound
	}
	return treeOID, nil
}

func (s *GitStore) rootGitignoreBlobOID(ctx context.Context, shadowRepo, targetTree string) (string, bool) {
	if !validHexOIDRe.MatchString(strings.TrimSpace(targetTree)) {
		return "", false
	}
	out, err := s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "ls-tree", targetTree, "--", ".gitignore")
	if err != nil {
		return "", false
	}
	line := strings.TrimSpace(string(out))
	tabIdx := strings.IndexByte(line, '\t')
	if tabIdx <= 0 || line[tabIdx+1:] != ".gitignore" {
		return "", false
	}
	fields := strings.Fields(line[:tabIdx])
	if len(fields) != 3 {
		return "", false
	}
	mode, typ, oid := fields[0], fields[1], fields[2]
	if typ != "blob" || (mode != "100644" && mode != "100755") || !validHexOIDRe.MatchString(oid) {
		return "", false
	}
	return oid, true
}

func (s *GitStore) targetHasRootGitignore(ctx context.Context, shadowRepo, targetTree string) bool {
	_, ok := s.rootGitignoreBlobOID(ctx, shadowRepo, targetTree)
	return ok
}

func (s *GitStore) listTreePaths(ctx context.Context, shadowRepo, treeOID string) []string {
	out, err := s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "ls-tree", "-r", "--name-only", "-z", treeOID)
	if err != nil {
		return nil
	}
	var paths []string
	for _, item := range bytes.Split(out, []byte{0}) {
		if len(item) == 0 {
			continue
		}
		rel := string(item)
		if isSafeRelativePath(rel) {
			paths = append(paths, rel)
		}
	}
	return paths
}

// filterIgnoredDeletes removes delete candidates that were ignored by .gitignore
// files present inside targetTree (or defaultNonGitExcludes when target was a non-Git
// workspace without a root .gitignore).
func (s *GitStore) filterIgnoredDeletes(ctx context.Context, shadowRepo, targetTree string, deletes []string, includeDefaultNonGit bool) map[string]bool {
	ignored := map[string]bool{}
	if len(deletes) == 0 {
		return ignored
	}
	// List .gitignore files inside targetTree.
	lsOut, err := s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "ls-tree", "-r", "--name-only", "-z", targetTree)
	if err != nil {
		return ignored
	}
	var gitignorePaths []string
	for _, item := range bytes.Split(lsOut, []byte{0}) {
		rel := string(item)
		if rel == ".gitignore" || strings.HasSuffix(rel, "/.gitignore") {
			if isSafeRelativePath(rel) {
				gitignorePaths = append(gitignorePaths, rel)
			}
		}
	}
	if len(gitignorePaths) == 0 && !includeDefaultNonGit {
		return ignored
	}
	tmpDir, err := os.MkdirTemp(s.root, "gi-*")
	if err != nil {
		return ignored
	}
	defer os.RemoveAll(tmpDir)
	for _, rel := range gitignorePaths {
		content, catErr := s.runGit(ctx, shadowRepo, "", "", shadowRepo, nil, "cat-file", "blob", targetTree+":"+rel)
		if catErr != nil {
			continue
		}
		dest := filepath.Join(tmpDir, filepath.FromSlash(rel))
		if os.MkdirAll(filepath.Dir(dest), 0700) == nil {
			_ = os.WriteFile(dest, content, 0600)
		}
	}
	if includeDefaultNonGit {
		var defBuf bytes.Buffer
		for _, pattern := range defaultNonGitExcludes {
			defBuf.WriteString(pattern)
			defBuf.WriteByte('\n')
		}
		rootGI := filepath.Join(tmpDir, ".gitignore")
		if existing, readErr := os.ReadFile(rootGI); readErr == nil && len(existing) > 0 {
			defBuf.WriteByte('\n')
			defBuf.Write(existing)
		}
		_ = os.WriteFile(rootGI, defBuf.Bytes(), 0600)
	}
	var inBuf bytes.Buffer
	for _, d := range deletes {
		inBuf.WriteString(d)
		inBuf.WriteByte(0)
	}
	cmd := exec.CommandContext(ctx, s.gitBin, "check-ignore", "--no-index", "-z", "--stdin")
	cmd.Dir = tmpDir
	cmd.Env = cleanGitEnv(shadowRepo, tmpDir, "")
	cmd.Stdin = bytes.NewReader(inBuf.Bytes())
	// git check-ignore exits 1 when no paths are ignored; ignore exit code and inspect stdout.
	out, _ := cmd.Output()
	for _, item := range bytes.Split(out, []byte{0}) {
		if len(item) > 0 {
			ignored[string(item)] = true
		}
	}
	return ignored
}

// findProtectedDirEntry reports any non-directory entry (or embedded .git) inside dirPath
// that is NOT scheduled for safe deletion in deletedSet.
func findProtectedDirEntry(workspace, dirRel string, deletedSet map[string]bool) string {
	fullDir := filepath.Join(workspace, filepath.FromSlash(dirRel))
	var found string
	stopErr := errors.New("found")
	err := filepath.WalkDir(fullDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			found = dirRel
			return stopErr
		}
		if path == fullDir {
			return nil
		}
		relOS, relErr := filepath.Rel(workspace, path)
		if relErr != nil {
			found = dirRel
			return stopErr
		}
		rel := filepath.ToSlash(relOS)
		if d.Name() == ".git" {
			found = rel
			return stopErr
		}
		if !d.IsDir() && !deletedSet[rel] {
			found = rel
			return stopErr
		}
		return nil
	})
	if err != nil && !errors.Is(err, stopErr) && found == "" {
		return dirRel
	}
	return found
}

// findAncestorConflict checks every parent directory segment of relPath (e.g., "a", "a/b"
// for "a/b/c.txt") against skipped large files and non-directory disk entries not scheduled for deletion.
func findAncestorConflict(workspace, relPath string, currentSkipped, deletedSet map[string]bool) string {
	parts := strings.Split(relPath, "/")
	for i := 1; i < len(parts); i++ {
		anc := strings.Join(parts[:i], "/")
		if currentSkipped[anc] {
			return anc
		}
		if st, err := os.Lstat(filepath.Join(workspace, filepath.FromSlash(anc))); err == nil && !st.IsDir() {
			if !deletedSet[anc] {
				return anc
			}
		}
	}
	return ""
}

// removeEmptyDirTree removes dir and any nested subdirectories ONLY if the entire subtree
// contains zero non-directory entries (never deletes files or symlinks).
func removeEmptyDirTree(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return fmt.Errorf("refusing to remove non-empty directory containing %s", entry.Name())
		}
		if err := removeEmptyDirTree(filepath.Join(dir, entry.Name())); err != nil {
			return err
		}
	}
	if err := os.Remove(dir); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func (s *GitStore) buildRestorePlanLocked(ctx context.Context, target Checkpoint) (restorePlan, error) {
	if hoststate.IsStandaloneWorkspace(target.Workspace) {
		return restorePlan{}, ErrStandaloneWorkspace
	}
	info, err := os.Stat(target.Workspace)
	if err != nil || !info.IsDir() {
		return restorePlan{}, errors.New("workspace directory is unavailable")
	}
	shadowRepo := s.shadowRepoPath(target.Workspace)
	targetTree, err := s.resolveCommitTree(ctx, shadowRepo, target.Ref)
	if err != nil {
		return restorePlan{}, err
	}
	targetHasGI := s.targetHasRootGitignore(ctx, shadowRepo, targetTree)
	forceDefaultNonGit := !isGitWorkspace(target.Workspace) && !targetHasGI
	var extraExcludes []byte
	if _, giErr := os.Lstat(filepath.Join(target.Workspace, ".gitignore")); os.IsNotExist(giErr) && targetHasGI {
		extraExcludes = s.readTreeRootGitignore(ctx, shadowRepo, targetTree)
	}
	current, err := s.captureWorkspaceTree(ctx, shadowRepo, target.Workspace, forceDefaultNonGit, extraExcludes)
	if err != nil {
		return restorePlan{}, err
	}
	if current.treeOID == targetTree {
		return restorePlan{target: target, shadowRepo: shadowRepo, targetTree: targetTree, current: current}, nil
	}

	rawDiff, err := s.runGit(ctx, shadowRepo, target.Workspace, "", target.Workspace, nil, "diff-tree", "-r", "--raw", "-z", "--no-renames", current.treeOID, targetTree)
	if err != nil {
		return restorePlan{}, err
	}
	rawOps := parseDiffTreeRawZ(rawDiff)
	targetSkipped := s.readSkippedSidecar(shadowRepo, target.ID)
	currentSkipped := make(map[string]bool, len(current.skippedPaths))
	for _, p := range current.skippedPaths {
		currentSkipped[p] = true
	}

	gitignoreChanged := false
	var candidateDeletes []string
	for _, op := range rawOps {
		if op.path == ".gitignore" || strings.HasSuffix(op.path, "/.gitignore") {
			gitignoreChanged = true
		}
		if op.status == "D" {
			candidateDeletes = append(candidateDeletes, op.path)
		}
	}
	var targetIgnored map[string]bool
	if len(candidateDeletes) > 0 && (gitignoreChanged || forceDefaultNonGit) {
		targetIgnored = s.filterIgnoredDeletes(ctx, shadowRepo, targetTree, candidateDeletes, forceDefaultNonGit)
	}

	plan := restorePlan{
		target:     target,
		shadowRepo: shadowRepo,
		targetTree: targetTree,
		current:    current,
		ops:        make([]rawDiffOp, 0, len(rawOps)),
	}
	// Pass 1: collect verified delete ops so Pass 2 can inspect directory/ancestor conflicts accurately.
	deletedSet := make(map[string]bool)
	for _, op := range rawOps {
		if op.status != "D" {
			continue
		}
		if targetSkipped[op.path] || targetIgnored[op.path] {
			continue
		}
		deletedSet[op.path] = true
		plan.ops = append(plan.ops, op)
		plan.filesDel++
	}
	// Pass 2: validate and collect add/modify/type-change ops.
	recordConflict := func(path string) {
		if plan.conflictPath == "" && path != "" {
			plan.conflictPath = path
		}
	}
	for _, op := range rawOps {
		if op.status != "A" && op.status != "M" && op.status != "T" {
			continue
		}
		fullPath := filepath.Join(target.Workspace, filepath.FromSlash(op.path))
		// Never silently overwrite a current >10 MiB file that pre_restore excluded.
		if currentSkipped[op.path] {
			recordConflict(op.path)
		} else if st, stErr := os.Lstat(fullPath); stErr == nil {
			if st.Mode().IsRegular() && st.Size() > s.maxFileSize {
				recordConflict(op.path)
			} else if st.IsDir() {
				// Directory-to-file replacement: refuse if any child inside the directory is
				// protected (skipped >10 MiB file, .gitignored file, embedded .git repo, etc.).
				if protected := findProtectedDirEntry(target.Workspace, op.path, deletedSet); protected != "" {
					recordConflict(protected)
				}
			}
		}
		// File-to-directory / ancestor replacement: refuse if an ancestor segment is a skipped
		// large file or a non-directory entry not scheduled for safe deletion.
		if ancConflict := findAncestorConflict(target.Workspace, op.path, currentSkipped, deletedSet); ancConflict != "" {
			recordConflict(ancConflict)
		}
		plan.ops = append(plan.ops, op)
		if op.status == "A" {
			plan.filesAdded++
		} else {
			plan.filesMod++
		}
	}
	return plan, nil
}

// PreviewRestore computes the exact file diff of restoring checkpointID without modifying disk.
func (s *GitStore) PreviewRestore(ctx context.Context, threadID, conversationID, checkpointID string) (RestorePreview, error) {
	target, err := s.lookupOwned(threadID, conversationID, checkpointID)
	if err != nil {
		return RestorePreview{}, err
	}
	wsLock := s.workspaceLock(target.Workspace)
	wsLock.Lock()
	defer wsLock.Unlock()

	plan, err := s.buildRestorePlanLocked(ctx, target)
	if err != nil {
		return RestorePreview{}, err
	}
	preview := RestorePreview{
		CheckpointID:  target.ID,
		FilesAdded:    plan.filesAdded,
		FilesModified: plan.filesMod,
		FilesDeleted:  plan.filesDel,
		Paths:         make([]DiffEntry, 0, min(len(plan.ops), MaxPreviewPaths)),
		ConflictPath:  plan.conflictPath,
	}
	for _, op := range plan.ops {
		if len(preview.Paths) >= MaxPreviewPaths {
			preview.Truncated = true
			break
		}
		st := "modified"
		switch op.status {
		case "A":
			st = "added"
		case "D":
			st = "deleted"
		}
		preview.Paths = append(preview.Paths, DiffEntry{Path: op.path, Status: st})
	}
	return preview, nil
}

// Restore reuses an existing matching checkpoint for undo when possible (never stacking
// duplicate or recursive safety backups) and surgically restores only differing paths.
func (s *GitStore) Restore(ctx context.Context, threadID, conversationID, checkpointID string) (RestoreResult, error) {
	target, err := s.lookupOwned(threadID, conversationID, checkpointID)
	if err != nil {
		return RestoreResult{}, err
	}
	wsLock := s.workspaceLock(target.Workspace)
	wsLock.Lock()
	defer wsLock.Unlock()

	plan, err := s.buildRestorePlanLocked(ctx, target)
	if err != nil {
		return RestoreResult{}, err
	}
	if plan.conflictPath != "" {
		return RestoreResult{}, fmt.Errorf("%w: %s", ErrLargeFileConflict, plan.conflictPath)
	}
	if len(plan.ops) == 0 {
		return RestoreResult{RestoredID: target.ID}, nil
	}

	// Reuse an existing checkpoint when current disk state already matches one; otherwise
	// create a single clean non-recursive pre-restore safety backup BEFORE touching disk.
	var safetyPtr *Checkpoint
	var undoID string
	candidates := s.ownedCheckpointsCopy(threadID, conversationID, target.Workspace)
	if matched, ok := s.matchCheckpointForTreeLocked(ctx, plan.shadowRepo, candidates, plan.current); ok {
		undoID = matched.ID
	} else {
		safety, saveErr := s.persistSnapshotLocked(ctx, plan.shadowRepo, target.Workspace, execution.TurnEvent{
			ThreadID:       target.ThreadID,
			ConversationID: target.ConversationID,
			Runtime:        target.Runtime,
			Workspace:      target.Workspace,
			Summary:        "Safety backup before restore",
		}, KindPreRestore, plan.current)
		if saveErr != nil {
			return RestoreResult{}, fmt.Errorf("failed to create safety backup before restore: %w", saveErr)
		}
		safetyPtr = &safety
		undoID = safety.ID
	}

	var deletedGI []byte
	for _, op := range plan.ops {
		if op.status == "D" && op.path == ".gitignore" {
			deletedGI = s.readTreeRootGitignore(ctx, plan.shadowRepo, plan.current.treeOID)
			break
		}
	}

	// 1. Execute ALL delete ops first and prune newly-emptied parent dirs.
	for _, op := range plan.ops {
		if op.status != "D" {
			continue
		}
		fullPath := filepath.Join(target.Workspace, filepath.FromSlash(op.path))
		if rmErr := os.Remove(fullPath); rmErr != nil && !os.IsNotExist(rmErr) {
			return RestoreResult{}, fmt.Errorf("remove %s: %w", op.path, rmErr)
		}
		pruneEmptyParents(filepath.Dir(fullPath), target.Workspace)
	}
	if len(deletedGI) > 0 {
		_ = s.writePreservedExcludes(plan.shadowRepo, deletedGI)
	}

	// 2. Prepare add/modify/type-change paths without ever calling os.RemoveAll.
	var checkoutPaths []string
	for _, op := range plan.ops {
		if op.status != "A" && op.status != "M" && op.status != "T" {
			continue
		}
		fullPath := filepath.Join(target.Workspace, filepath.FromSlash(op.path))
		if info, stErr := os.Lstat(fullPath); stErr == nil {
			if info.IsDir() {
				if rmErr := removeEmptyDirTree(fullPath); rmErr != nil {
					return RestoreResult{}, fmt.Errorf("clear empty directory %s: %w", op.path, rmErr)
				}
			} else if op.status == "T" {
				if rmErr := os.Remove(fullPath); rmErr != nil && !os.IsNotExist(rmErr) {
					return RestoreResult{}, fmt.Errorf("replace entry %s: %w", op.path, rmErr)
				}
			}
		}
		checkoutPaths = append(checkoutPaths, op.path)
	}

	// 2. Restore only changed/missing paths from targetTree using a temporary index.
	if len(checkoutPaths) > 0 {
		idxFile, cleanupIdx, err := s.createTempIndex(plan.shadowRepo)
		if err != nil {
			return RestoreResult{}, err
		}
		defer cleanupIdx()
		if _, err := s.runGit(ctx, plan.shadowRepo, target.Workspace, idxFile, target.Workspace, nil, "read-tree", plan.targetTree); err != nil {
			return RestoreResult{}, fmt.Errorf("read target tree: %w", err)
		}
		var pathBuf bytes.Buffer
		for _, rel := range checkoutPaths {
			pathBuf.WriteString(rel)
			pathBuf.WriteByte(0)
		}
		if _, err := s.runGit(ctx, plan.shadowRepo, target.Workspace, idxFile, target.Workspace, pathBuf.Bytes(), "checkout-index", "--index", "--force", "-z", "--stdin"); err != nil {
			return RestoreResult{}, fmt.Errorf("checkout restored files: %w", err)
		}
	}
	if _, giErr := os.Lstat(filepath.Join(target.Workspace, ".gitignore")); giErr == nil {
		s.clearPreservedExcludes(plan.shadowRepo)
	} else if os.IsNotExist(giErr) && len(s.readPreservedExcludes(plan.shadowRepo)) > 0 {
		_ = s.writePreservedTracked(plan.shadowRepo, s.listTreePaths(ctx, plan.shadowRepo, plan.targetTree))
	}

	return RestoreResult{
		RestoredID:       target.ID,
		SafetyCheckpoint: safetyPtr,
		UndoCheckpointID: undoID,
		FilesAdded:       plan.filesAdded,
		FilesModified:    plan.filesMod,
		FilesDeleted:     plan.filesDel,
	}, nil
}

// WorkspaceForCheckpoint looks up the canonical workspace for an owned checkpoint ID
// so callers can check Coordinator.ActiveInWorkspace before calling Restore.
func (s *GitStore) WorkspaceForCheckpoint(threadID, conversationID, checkpointID string) (string, error) {
	cp, err := s.lookupOwned(threadID, conversationID, checkpointID)
	if err != nil {
		return "", err
	}
	return cp.Workspace, nil
}

func pruneEmptyParents(dir, stopAt string) {
	stopClean := filepath.Clean(stopAt)
	for {
		cur := filepath.Clean(dir)
		if cur == stopClean || !strings.HasPrefix(cur, stopClean+string(filepath.Separator)) {
			return
		}
		if filepath.Base(cur) == ".git" {
			return
		}
		entries, err := os.ReadDir(cur)
		if err != nil || len(entries) > 0 {
			return
		}
		if err := os.Remove(cur); err != nil {
			return
		}
		dir = filepath.Dir(cur)
	}
}

// FormatCountSummary produces a compact human-readable file change count for logs/tests.
func FormatCountSummary(added, modified, deleted int) string {
	return "+" + strconv.Itoa(added) + " ~" + strconv.Itoa(modified) + " -" + strconv.Itoa(deleted)
}
