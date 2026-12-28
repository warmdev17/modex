package gitpanel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	MaxStatusFiles      = 500
	MaxBranches         = 200
	MaxStashes          = 50
	MaxDiffBytes        = 256 * 1024
	MaxOutputBytes      = 1 << 20
	MaxCommitMessageLen = 8192
	MaxBranchNameLen    = 200
	MaxStageBatchPaths  = 256

	readTimeout   = 10 * time.Second
	mutateTimeout = 15 * time.Second
	pushTimeout   = 45 * time.Second
)

var (
	stashRefRe = regexp.MustCompile(`^stash@\{[0-9]{1,4}\}$`)
	shaHexRe   = regexp.MustCompile(`\b[0-9a-f]{7,64}\b`)
)

// FileEntry represents one staged, unstaged, or untracked workspace entry.
type FileEntry struct {
	Path      string `json:"path"`
	OldPath   string `json:"old_path,omitempty"`
	Status    string `json:"status"`
	Staged    bool   `json:"staged"`
	Untracked bool   `json:"untracked,omitempty"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary,omitempty"`
}

// StatusResult summarizes Git repository health and working tree changes.
type StatusResult struct {
	IsRepo            bool        `json:"is_repo"`
	UnsupportedReason string      `json:"unsupported_reason,omitempty"`
	RepoRoot          string      `json:"repo_root,omitempty"`
	Branch            string      `json:"branch,omitempty"`
	HeadOID           string      `json:"head_oid,omitempty"`
	Upstream          string      `json:"upstream,omitempty"`
	Ahead             int         `json:"ahead"`
	Behind            int         `json:"behind"`
	Detached          bool        `json:"detached,omitempty"`
	Unborn            bool        `json:"unborn,omitempty"`
	OperationState    string      `json:"operation_state,omitempty"`
	StagedFiles       []FileEntry `json:"staged_files"`
	UnstagedFiles     []FileEntry `json:"unstaged_files"`
	Truncated         bool        `json:"truncated,omitempty"`
	TotalFiles        int         `json:"total_files"`
	StashCount        int         `json:"stash_count"`
	BusyReason        string      `json:"busy_reason,omitempty"`
}

// DiffResult contains unified diff content and line statistics for one path.
type DiffResult struct {
	Path      string `json:"path"`
	Staged    bool   `json:"staged"`
	Untracked bool   `json:"untracked,omitempty"`
	Diff      string `json:"diff"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	Binary    bool   `json:"binary,omitempty"`
	Truncated bool   `json:"truncated,omitempty"`
}

// BranchEntry describes a local Git branch.
type BranchEntry struct {
	Name      string `json:"name"`
	Current   bool   `json:"current"`
	Upstream  string `json:"upstream,omitempty"`
	Ahead     int    `json:"ahead"`
	Behind    int    `json:"behind"`
	CommitSHA string `json:"commit_sha,omitempty"`
	Subject   string `json:"subject,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// BranchesResult lists local Git branches in a repository.
type BranchesResult struct {
	Current   string        `json:"current,omitempty"`
	Detached  bool          `json:"detached,omitempty"`
	Unborn    bool          `json:"unborn,omitempty"`
	Branches  []BranchEntry `json:"branches"`
	Truncated bool          `json:"truncated,omitempty"`
}

// StashEntry describes one saved Git stash item.
type StashEntry struct {
	Ref       string `json:"ref"`
	Message   string `json:"message"`
	CreatedAt string `json:"created_at,omitempty"`
}

// StashesResult lists stash entries in reverse chronological order.
type StashesResult struct {
	Stashes   []StashEntry `json:"stashes"`
	Truncated bool         `json:"truncated,omitempty"`
}

// CommitResult returns metadata from a created commit plus refreshed status.
type CommitResult struct {
	CommitSHA string       `json:"commit_sha,omitempty"`
	Summary   string       `json:"summary,omitempty"`
	Status    StatusResult `json:"status"`
}

// PushResult returns push summary details plus refreshed status.
type PushResult struct {
	Remote  string       `json:"remote,omitempty"`
	Branch  string       `json:"branch,omitempty"`
	Summary string       `json:"summary,omitempty"`
	Status  StatusResult `json:"status"`
}

// Available reports whether a usable git executable exists in PATH.
func Available() bool {
	_, err := exec.LookPath("git")
	return err == nil
}

// Service runs safe, serialized workspace Git inspections and mutations.
type Service struct {
	gitBin string

	muLock sync.Mutex
	repoMu map[string]*sync.Mutex
}

// NewService constructs a Git panel service using the host git executable.
func NewService() (*Service, error) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		return nil, errors.New("git executable not found")
	}
	return &Service{
		gitBin: gitBin,
		repoMu: map[string]*sync.Mutex{},
	}, nil
}

func (s *Service) lockRepo(repoRoot string) func() {
	canonical := canonicalRepoKey(repoRoot)
	s.muLock.Lock()
	mu, ok := s.repoMu[canonical]
	if !ok {
		mu = &sync.Mutex{}
		s.repoMu[canonical] = mu
	}
	s.muLock.Unlock()
	mu.Lock()
	return mu.Unlock
}

func canonicalRepoKey(path string) string {
	cleaned := filepath.Clean(strings.TrimSpace(path))
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved
	}
	return cleaned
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

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func (l *limitedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if l.limit <= 0 {
		l.truncated = true
		return n, nil
	}
	rem := l.limit - l.buf.Len()
	if rem <= 0 {
		l.truncated = true
		return n, nil
	}
	if len(p) > rem {
		l.buf.Write(p[:rem])
		l.truncated = true
		return n, nil
	}
	l.buf.Write(p)
	return n, nil
}

func (s *Service) runGit(ctx context.Context, dir string, timeout time.Duration, limit int, stdin []byte, args ...string) ([]byte, bool, string, error) {
	if s == nil || s.gitBin == "" {
		return nil, false, "", errors.New("git executable not found")
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	fullArgs := make([]string, 0, len(args)+4)
	fullArgs = append(fullArgs, "-c", "core.fsmonitor=false", "-c", "core.quotepath=false")
	fullArgs = append(fullArgs, args...)
	cmd := exec.CommandContext(runCtx, s.gitBin, fullArgs...)
	configureGitCommand(cmd)
	cmd.Dir = dir
	cmd.Env = cleanWorkspaceGitEnv()
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	if limit <= 0 {
		limit = MaxOutputBytes
	}
	stdout := &limitedBuffer{limit: limit}
	stderr := &limitedBuffer{limit: 64 * 1024}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	errText := compactGitErrorText(stderr.buf.String())
	if runCtx.Err() == context.DeadlineExceeded {
		return stdout.buf.Bytes(), stdout.truncated, errText, errors.New("git command timed out")
	}
	return stdout.buf.Bytes(), stdout.truncated, errText, err
}

func compactGitErrorText(raw string) string {
	lines := make([]string, 0, 4)
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r", ""), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		lines = append(lines, trimmed)
		if len(lines) >= 4 {
			break
		}
	}
	joined := strings.Join(lines, " ")
	if len(joined) > 400 {
		return joined[:400]
	}
	return joined
}

func (s *Service) resolveRepoRoot(ctx context.Context, workspace string) (repoRoot string, isRepo bool, reason string, err error) {
	ws := strings.TrimSpace(workspace)
	if ws == "" || !filepath.IsAbs(ws) || strings.ContainsAny(ws, "\r\n\x00") {
		return "", false, "", errors.New("valid workspace path is required")
	}
	info, statErr := os.Stat(ws)
	if statErr != nil || !info.IsDir() {
		return "", false, "", errors.New("workspace directory does not exist")
	}
	out, _, errText, runErr := s.runGit(ctx, ws, readTimeout, MaxOutputBytes, nil, "rev-parse", "--show-toplevel")
	if runErr != nil {
		lower := strings.ToLower(errText)
		if strings.Contains(lower, "not a git repository") || strings.Contains(lower, "must be run in a work tree") {
			return "", false, "not_git_repo", nil
		}
		if errText != "" {
			return "", false, "", errors.New(errText)
		}
		return "", false, "", runErr
	}
	top := strings.TrimSpace(strings.ReplaceAll(string(out), "\r", ""))
	if top == "" {
		return "", false, "not_git_repo", nil
	}
	return canonicalRepoKey(top), true, "", nil
}

// RepoRoot resolves the canonical Git repository root for workspace, if any.
func (s *Service) RepoRoot(ctx context.Context, workspace string) (string, bool, error) {
	root, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	return root, isRepo, err
}

// ValidateRepoRelPath normalizes and validates a repository-relative path.
func ValidateRepoRelPath(raw string) (string, error) {
	if strings.ContainsAny(raw, "\x00\r\n\\") {
		return "", errors.New("invalid repository path")
	}
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 4096 {
		return "", errors.New("repository path is required")
	}
	if strings.HasPrefix(trimmed, "/") || (len(trimmed) >= 2 && trimmed[1] == ':') {
		return "", errors.New("repository path must be relative")
	}
	parts := strings.Split(trimmed, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, part := range parts {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			return "", errors.New("repository path cannot traverse parent directories")
		}
		if strings.EqualFold(part, ".git") {
			return "", errors.New("cannot target .git internal directory")
		}
		cleanParts = append(cleanParts, part)
	}
	if len(cleanParts) == 0 {
		return "", errors.New("repository path is required")
	}
	normalized := strings.Join(cleanParts, "/")
	if strings.HasPrefix(normalized, "-") {
		return "", errors.New("repository path cannot start with '-'")
	}
	if normalized == ".git" || strings.HasPrefix(normalized, ".git/") {
		return "", errors.New("cannot target .git internal directory")
	}
	return normalized, nil
}

func (s *Service) validateBranchName(ctx context.Context, repoRoot, raw string) (string, error) {
	if strings.ContainsAny(raw, "\x00\r\n\t ") {
		return "", errors.New("branch name cannot contain whitespace or control characters")
	}
	name := strings.TrimSpace(raw)
	if name == "" || len(name) > MaxBranchNameLen {
		return "", errors.New("branch name must be 1..200 characters")
	}
	if strings.HasPrefix(name, "-") {
		return "", errors.New("branch name cannot start with '-'")
	}
	_, _, _, err := s.runGit(ctx, repoRoot, readTimeout, 4096, nil, "check-ref-format", "--branch", name)
	if err != nil {
		return "", errors.New("invalid Git branch name")
	}
	return name, nil
}

func validateStashRef(raw string) (string, error) {
	ref := strings.TrimSpace(raw)
	if !stashRefRe.MatchString(ref) {
		return "", errors.New("stash ref must match stash@{N}")
	}
	return ref, nil
}

func validateCommitMessage(raw string) (string, error) {
	if strings.ContainsRune(raw, '\x00') {
		return "", errors.New("commit message contains invalid null character")
	}
	msg := strings.TrimSpace(strings.ReplaceAll(raw, "\r\n", "\n"))
	if msg == "" {
		return "", errors.New("commit message is required")
	}
	if len(msg) > MaxCommitMessageLen {
		return "", fmt.Errorf("commit message exceeds %d bytes", MaxCommitMessageLen)
	}
	return msg + "\n", nil
}

func (s *Service) hasHead(ctx context.Context, repoRoot string) bool {
	_, _, _, err := s.runGit(ctx, repoRoot, readTimeout, 256, nil, "rev-parse", "--verify", "-q", "HEAD")
	return err == nil
}

func (s *Service) detectOperationState(ctx context.Context, repoRoot string) string {
	out, _, _, err := s.runGit(ctx, repoRoot, readTimeout, 4096, nil, "rev-parse", "--git-dir")
	if err != nil {
		return ""
	}
	gitDir := strings.TrimSpace(strings.ReplaceAll(string(out), "\r", ""))
	if gitDir == "" {
		return ""
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(repoRoot, gitDir)
	}
	exists := func(rel string) bool {
		_, e := os.Stat(filepath.Join(gitDir, rel))
		return e == nil
	}
	switch {
	case exists("rebase-merge") || exists("rebase-apply"):
		return "rebase"
	case exists("MERGE_HEAD"):
		return "merge"
	case exists("CHERRY_PICK_HEAD"):
		return "cherry_pick"
	case exists("REVERT_HEAD"):
		return "revert"
	case exists("BISECT_LOG"):
		return "bisect"
	default:
		return ""
	}
}

type numstat struct {
	added   int
	removed int
	binary  bool
}

func (s *Service) collectNumstat(ctx context.Context, repoRoot string, cached bool) map[string]numstat {
	args := []string{"diff", "--numstat", "-z"}
	if cached {
		args = []string{"diff", "--cached", "--numstat", "-z"}
	}
	out, _, _, err := s.runGit(ctx, repoRoot, readTimeout, MaxOutputBytes, nil, args...)
	if err != nil {
		return nil
	}
	return parseNumstatZ(out)
}

func parseNumstatZ(out []byte) map[string]numstat {
	res := map[string]numstat{}
	tokens := bytes.Split(out, []byte{0})
	for i := 0; i < len(tokens); i++ {
		tok := tokens[i]
		if len(tok) == 0 {
			continue
		}
		parts := strings.SplitN(string(tok), "\t", 3)
		if len(parts) != 3 {
			continue
		}
		stat := numstat{}
		if parts[0] == "-" || parts[1] == "-" {
			stat.binary = true
		} else {
			stat.added, _ = strconv.Atoi(parts[0])
			stat.removed, _ = strconv.Atoi(parts[1])
		}
		path := parts[2]
		if path == "" && i+2 < len(tokens) {
			// Rename/copy entry in --numstat -z: <add>\t<del>\t\0<oldPath>\0<newPath>\0
			i += 2
			path = string(tokens[i])
		}
		if path != "" {
			res[path] = stat
		}
	}
	return res
}

func (s *Service) countStashes(ctx context.Context, repoRoot string) int {
	out, _, _, err := s.runGit(ctx, repoRoot, readTimeout, 64*1024, nil, "stash", "list", "--format=%gd")
	if err != nil || len(out) == 0 {
		return 0
	}
	count := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

func mapXYStatusChar(c byte) string {
	switch c {
	case 'M', 'A', 'D', 'R', 'C':
		return string(c)
	case 'T':
		return "M"
	default:
		return "M"
	}
}

func (s *Service) statusInRepo(ctx context.Context, repoRoot string) (StatusResult, error) {
	result := StatusResult{
		IsRepo:        true,
		RepoRoot:      repoRoot,
		StagedFiles:   []FileEntry{},
		UnstagedFiles: []FileEntry{},
	}
	out, _, errText, err := s.runGit(ctx, repoRoot, readTimeout, MaxOutputBytes, nil, "status", "--porcelain=v2", "--branch", "-z")
	if err != nil {
		if errText != "" {
			return StatusResult{}, errors.New(errText)
		}
		return StatusResult{}, err
	}
	stagedStats := s.collectNumstat(ctx, repoRoot, true)
	unstagedStats := s.collectNumstat(ctx, repoRoot, false)
	result.OperationState = s.detectOperationState(ctx, repoRoot)
	result.StashCount = s.countStashes(ctx, repoRoot)

	tokens := bytes.Split(out, []byte{0})
	for i := 0; i < len(tokens); i++ {
		rec := string(tokens[i])
		if rec == "" {
			continue
		}
		switch {
		case strings.HasPrefix(rec, "# branch.oid "):
			oid := strings.TrimSpace(strings.TrimPrefix(rec, "# branch.oid "))
			if oid == "(initial)" {
				result.Unborn = true
			} else {
				result.HeadOID = oid
			}
		case strings.HasPrefix(rec, "# branch.head "):
			head := strings.TrimSpace(strings.TrimPrefix(rec, "# branch.head "))
			if head == "(detached)" {
				result.Detached = true
				result.Branch = "HEAD"
			} else {
				result.Branch = head
			}
		case strings.HasPrefix(rec, "# branch.upstream "):
			result.Upstream = strings.TrimSpace(strings.TrimPrefix(rec, "# branch.upstream "))
		case strings.HasPrefix(rec, "# branch.ab "):
			ab := strings.TrimSpace(strings.TrimPrefix(rec, "# branch.ab "))
			for _, field := range strings.Fields(ab) {
				if strings.HasPrefix(field, "+") {
					result.Ahead, _ = strconv.Atoi(field[1:])
				} else if strings.HasPrefix(field, "-") {
					result.Behind, _ = strconv.Atoi(field[1:])
				}
			}
		case strings.HasPrefix(rec, "1 "):
			fields := strings.SplitN(rec, " ", 9)
			if len(fields) < 9 || len(fields[1]) < 2 {
				continue
			}
			xy := fields[1]
			path := fields[8]
			if xy[0] != '.' {
				st := stagedStats[path]
				result.TotalFiles++
				if len(result.StagedFiles)+len(result.UnstagedFiles) < MaxStatusFiles {
					result.StagedFiles = append(result.StagedFiles, FileEntry{
						Path:    path,
						Status:  mapXYStatusChar(xy[0]),
						Staged:  true,
						Added:   st.added,
						Removed: st.removed,
						Binary:  st.binary,
					})
				} else {
					result.Truncated = true
				}
			}
			if xy[1] != '.' {
				st := unstagedStats[path]
				result.TotalFiles++
				if len(result.StagedFiles)+len(result.UnstagedFiles) < MaxStatusFiles {
					result.UnstagedFiles = append(result.UnstagedFiles, FileEntry{
						Path:    path,
						Status:  mapXYStatusChar(xy[1]),
						Staged:  false,
						Added:   st.added,
						Removed: st.removed,
						Binary:  st.binary,
					})
				} else {
					result.Truncated = true
				}
			}
		case strings.HasPrefix(rec, "2 "):
			fields := strings.SplitN(rec, " ", 10)
			oldPath := ""
			if i+1 < len(tokens) {
				i++
				oldPath = string(tokens[i])
			}
			if len(fields) < 10 || len(fields[1]) < 2 {
				continue
			}
			xy := fields[1]
			path := fields[9]
			if xy[0] != '.' {
				st := stagedStats[path]
				result.TotalFiles++
				if len(result.StagedFiles)+len(result.UnstagedFiles) < MaxStatusFiles {
					result.StagedFiles = append(result.StagedFiles, FileEntry{
						Path:    path,
						OldPath: oldPath,
						Status:  mapXYStatusChar(xy[0]),
						Staged:  true,
						Added:   st.added,
						Removed: st.removed,
						Binary:  st.binary,
					})
				} else {
					result.Truncated = true
				}
			}
			if xy[1] != '.' {
				st := unstagedStats[path]
				result.TotalFiles++
				if len(result.StagedFiles)+len(result.UnstagedFiles) < MaxStatusFiles {
					result.UnstagedFiles = append(result.UnstagedFiles, FileEntry{
						Path:    path,
						OldPath: oldPath,
						Status:  mapXYStatusChar(xy[1]),
						Staged:  false,
						Added:   st.added,
						Removed: st.removed,
						Binary:  st.binary,
					})
				} else {
					result.Truncated = true
				}
			}
		case strings.HasPrefix(rec, "u "):
			fields := strings.SplitN(rec, " ", 11)
			if len(fields) < 11 {
				continue
			}
			path := fields[10]
			st := unstagedStats[path]
			result.TotalFiles++
			if len(result.StagedFiles)+len(result.UnstagedFiles) < MaxStatusFiles {
				result.UnstagedFiles = append(result.UnstagedFiles, FileEntry{
					Path:    path,
					Status:  "U",
					Staged:  false,
					Added:   st.added,
					Removed: st.removed,
					Binary:  st.binary,
				})
			} else {
				result.Truncated = true
			}
		case strings.HasPrefix(rec, "? "):
			path := strings.TrimPrefix(rec, "? ")
			if path == "" {
				continue
			}
			result.TotalFiles++
			if len(result.StagedFiles)+len(result.UnstagedFiles) < MaxStatusFiles {
				result.UnstagedFiles = append(result.UnstagedFiles, FileEntry{
					Path:      path,
					Status:    "?",
					Staged:    false,
					Untracked: true,
				})
			} else {
				result.Truncated = true
			}
		}
	}
	return result, nil
}

// Status inspects repository branch, staged/unstaged/untracked files, and stash count.
func (s *Service) Status(ctx context.Context, workspace string) (StatusResult, error) {
	repoRoot, isRepo, reason, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return StatusResult{}, err
	}
	if !isRepo {
		return StatusResult{
			IsRepo:            false,
			UnsupportedReason: reason,
			StagedFiles:       []FileEntry{},
			UnstagedFiles:     []FileEntry{},
		}, nil
	}
	return s.statusInRepo(ctx, repoRoot)
}

func countUnifiedDiffLines(diff string) (added, removed int, binary bool) {
	for _, rawLine := range strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n") {
		if strings.HasPrefix(rawLine, "Binary files ") || strings.HasPrefix(rawLine, "GIT binary patch") {
			return 0, 0, true
		}
		if strings.HasPrefix(rawLine, "+++") || strings.HasPrefix(rawLine, "---") {
			continue
		}
		if strings.HasPrefix(rawLine, "+") {
			added++
		} else if strings.HasPrefix(rawLine, "-") {
			removed++
		}
	}
	return added, removed, false
}

func synthesizeUntrackedDiff(repoRoot, relPath string) (DiffResult, error) {
	canonicalRoot := canonicalRepoKey(repoRoot)
	fullPath := filepath.Join(canonicalRoot, filepath.FromSlash(relPath))
	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(fullPath))
	if err != nil {
		return DiffResult{}, errors.New("file path is unreadable")
	}
	relToRoot, err := filepath.Rel(canonicalRoot, resolvedParent)
	if err != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
		return DiffResult{}, errors.New("file path escapes repository root")
	}
	info, err := os.Lstat(fullPath)
	if err != nil {
		return DiffResult{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		target, linkErr := os.Readlink(fullPath)
		if linkErr != nil {
			return DiffResult{}, linkErr
		}
		return DiffResult{
			Path:      relPath,
			Untracked: true,
			Diff:      fmt.Sprintf("--- /dev/null\n+++ b/%s\n@@ -0,0 +1,1 @@\n+%s\n", relPath, target),
			Added:     1,
		}, nil
	}
	if info.IsDir() {
		return DiffResult{}, errors.New("cannot preview directory diff directly")
	}
	if !info.Mode().IsRegular() {
		return DiffResult{}, errors.New("cannot preview non-regular file diff")
	}
	f, err := hoststate.OpenRegularNoFollow(fullPath)
	if err != nil {
		return DiffResult{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxDiffBytes+1))
	if err != nil {
		return DiffResult{}, err
	}
	truncated := false
	if len(data) > MaxDiffBytes {
		truncated = true
		data = data[:MaxDiffBytes]
	}
	if bytes.IndexByte(data, 0) != -1 || !utf8.Valid(data) {
		return DiffResult{
			Path:      relPath,
			Untracked: true,
			Binary:    true,
		}, nil
	}
	normalized := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n", relPath)
	if len(lines) > 0 {
		fmt.Fprintf(&b, "@@ -0,0 +1,%d @@\n", len(lines))
		for _, line := range lines {
			b.WriteByte('+')
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return DiffResult{
		Path:      relPath,
		Untracked: true,
		Diff:      strings.TrimSuffix(b.String(), "\n"),
		Added:     len(lines),
		Truncated: truncated,
	}, nil
}

// Diff returns the bounded unified diff for a staged, unstaged, or untracked path.
func (s *Service) Diff(ctx context.Context, workspace, rawPath string, staged bool) (DiffResult, error) {
	relPath, err := ValidateRepoRelPath(rawPath)
	if err != nil {
		return DiffResult{}, err
	}
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return DiffResult{}, err
	}
	if !isRepo {
		return DiffResult{}, errors.New("workspace is not a Git repository")
	}
	if !staged {
		uOut, _, _, uErr := s.runGit(ctx, repoRoot, readTimeout, 8192, nil, "ls-files", "--others", "--exclude-standard", "--", relPath)
		if uErr == nil && strings.TrimSpace(string(bytes.TrimRight(uOut, "\r\n"))) == relPath {
			return synthesizeUntrackedDiff(repoRoot, relPath)
		}
	}
	args := []string{"diff", "--no-color", "--no-ext-diff", "--unified=3"}
	if staged {
		args = append(args, "--cached")
	}
	args = append(args, "--", relPath)
	out, truncated, errText, runErr := s.runGit(ctx, repoRoot, readTimeout, MaxDiffBytes, nil, args...)
	if runErr != nil {
		if errText != "" {
			return DiffResult{}, errors.New(errText)
		}
		return DiffResult{}, runErr
	}
	diffText := strings.TrimSuffix(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
	added, removed, binary := countUnifiedDiffLines(diffText)
	if binary {
		diffText = ""
	}
	return DiffResult{
		Path:      relPath,
		Staged:    staged,
		Diff:      diffText,
		Added:     added,
		Removed:   removed,
		Binary:    binary,
		Truncated: truncated,
	}, nil
}

var (
	aheadRe  = regexp.MustCompile(`ahead (\d+)`)
	behindRe = regexp.MustCompile(`behind (\d+)`)
)

func parseTrackCounts(track string) (ahead, behind int) {
	if m := aheadRe.FindStringSubmatch(track); len(m) == 2 {
		ahead, _ = strconv.Atoi(m[1])
	}
	if m := behindRe.FindStringSubmatch(track); len(m) == 2 {
		behind, _ = strconv.Atoi(m[1])
	}
	return ahead, behind
}

// Branches lists local Git branches and upstream tracking counts.
func (s *Service) Branches(ctx context.Context, workspace string) (BranchesResult, error) {
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return BranchesResult{}, err
	}
	if !isRepo {
		return BranchesResult{}, errors.New("workspace is not a Git repository")
	}
	st, err := s.statusInRepo(ctx, repoRoot)
	if err != nil {
		return BranchesResult{}, err
	}
	res := BranchesResult{
		Current:  st.Branch,
		Detached: st.Detached,
		Unborn:   st.Unborn,
		Branches: []BranchEntry{},
	}
	out, _, errText, runErr := s.runGit(
		ctx,
		repoRoot,
		readTimeout,
		MaxOutputBytes,
		nil,
		"for-each-ref",
		"--sort=-committerdate",
		"--format=%(HEAD)\x1f%(refname:short)\x1f%(upstream:short)\x1f%(upstream:track,nobracket)\x1f%(objectname:short)\x1f%(contents:subject)\x1f%(committerdate:iso-strict)",
		"refs/heads",
	)
	if runErr != nil {
		if errText != "" {
			return BranchesResult{}, errors.New(errText)
		}
		return BranchesResult{}, runErr
	}
	for _, rawLine := range strings.Split(strings.TrimRight(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n"), "\n") {
		if rawLine == "" {
			continue
		}
		if len(res.Branches) >= MaxBranches {
			res.Truncated = true
			break
		}
		parts := strings.SplitN(rawLine, "\x1f", 7)
		if len(parts) < 7 {
			continue
		}
		ahead, behind := parseTrackCounts(parts[3])
		res.Branches = append(res.Branches, BranchEntry{
			Current:   strings.TrimSpace(parts[0]) == "*",
			Name:      parts[1],
			Upstream:  parts[2],
			Ahead:     ahead,
			Behind:    behind,
			CommitSHA: parts[4],
			Subject:   parts[5],
			UpdatedAt: parts[6],
		})
	}
	return res, nil
}

// Stashes lists stash entries in reverse chronological order.
func (s *Service) Stashes(ctx context.Context, workspace string) (StashesResult, error) {
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return StashesResult{}, err
	}
	if !isRepo {
		return StashesResult{}, errors.New("workspace is not a Git repository")
	}
	res := StashesResult{Stashes: []StashEntry{}}
	out, _, errText, runErr := s.runGit(
		ctx,
		repoRoot,
		readTimeout,
		MaxOutputBytes,
		nil,
		"stash", "list", "--format=%gd\x1f%gs\x1f%cI",
	)
	if runErr != nil {
		if errText != "" {
			return StashesResult{}, errors.New(errText)
		}
		return StashesResult{}, runErr
	}
	for _, rawLine := range strings.Split(strings.TrimRight(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n"), "\n") {
		if rawLine == "" {
			continue
		}
		if len(res.Stashes) >= MaxStashes {
			res.Truncated = true
			break
		}
		parts := strings.SplitN(rawLine, "\x1f", 3)
		if len(parts) < 3 {
			continue
		}
		res.Stashes = append(res.Stashes, StashEntry{
			Ref:       strings.TrimSpace(parts[0]),
			Message:   strings.TrimSpace(parts[1]),
			CreatedAt: strings.TrimSpace(parts[2]),
		})
	}
	return res, nil
}

// Stage adds or unstages files in the repository index.
func (s *Service) Stage(ctx context.Context, workspace string, rawPaths []string, all bool, unstage bool) (StatusResult, error) {
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return StatusResult{}, err
	}
	if !isRepo {
		return StatusResult{}, errors.New("workspace is not a Git repository")
	}
	var paths []string
	if !all {
		if len(rawPaths) == 0 {
			return StatusResult{}, errors.New("paths are required unless all=true")
		}
		if len(rawPaths) > MaxStageBatchPaths {
			return StatusResult{}, fmt.Errorf("too many paths (max %d)", MaxStageBatchPaths)
		}
		paths = make([]string, 0, len(rawPaths))
		seen := map[string]bool{}
		for _, raw := range rawPaths {
			clean, pathErr := ValidateRepoRelPath(raw)
			if pathErr != nil {
				return StatusResult{}, pathErr
			}
			if !seen[clean] {
				seen[clean] = true
				paths = append(paths, clean)
			}
		}
	}

	unlock := s.lockRepo(repoRoot)
	defer unlock()

	if !unstage {
		args := []string{"add"}
		if all {
			args = append(args, "-A")
		} else {
			args = append(args, "--")
			args = append(args, paths...)
		}
		if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, nil, args...); runErr != nil {
			if errText != "" {
				return StatusResult{}, errors.New(errText)
			}
			return StatusResult{}, runErr
		}
		return s.statusInRepo(ctx, repoRoot)
	}

	if s.hasHead(ctx, repoRoot) {
		args := []string{"reset", "-q", "HEAD", "--"}
		if !all {
			args = append(args, paths...)
		}
		if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, nil, args...); runErr != nil {
			if errText != "" {
				return StatusResult{}, errors.New(errText)
			}
			return StatusResult{}, runErr
		}
	} else {
		var args []string
		if all {
			args = []string{"rm", "-r", "--cached", "-q", "--ignore-unmatch", "."}
		} else {
			args = append([]string{"rm", "--cached", "-q", "--ignore-unmatch", "--"}, paths...)
		}
		if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, nil, args...); runErr != nil {
			if errText != "" {
				return StatusResult{}, errors.New(errText)
			}
			return StatusResult{}, runErr
		}
	}
	return s.statusInRepo(ctx, repoRoot)
}

// Discard reverts unstaged changes on a tracked file or deletes a confirmed untracked file.
func (s *Service) Discard(ctx context.Context, workspace, rawPath string, untracked, confirm bool) (StatusResult, error) {
	if !confirm {
		return StatusResult{}, errors.New("confirm=true is required to discard local changes")
	}
	relPath, err := ValidateRepoRelPath(rawPath)
	if err != nil {
		return StatusResult{}, err
	}
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return StatusResult{}, err
	}
	if !isRepo {
		return StatusResult{}, errors.New("workspace is not a Git repository")
	}

	unlock := s.lockRepo(repoRoot)
	defer unlock()

	if untracked {
		uOut, _, _, uErr := s.runGit(ctx, repoRoot, readTimeout, 8192, nil, "ls-files", "--others", "--exclude-standard", "--", relPath)
		if uErr != nil || strings.TrimSpace(strings.TrimRight(string(uOut), "\r\n")) != relPath {
			return StatusResult{}, errors.New("file is no longer an untracked workspace file")
		}
		canonicalRoot := canonicalRepoKey(repoRoot)
		fullPath := filepath.Join(canonicalRoot, filepath.FromSlash(relPath))
		resolvedParent, pErr := filepath.EvalSymlinks(filepath.Dir(fullPath))
		if pErr != nil {
			return StatusResult{}, pErr
		}
		relToRoot, rErr := filepath.Rel(canonicalRoot, resolvedParent)
		if rErr != nil || relToRoot == ".." || strings.HasPrefix(relToRoot, ".."+string(filepath.Separator)) {
			return StatusResult{}, errors.New("file path escapes repository root")
		}
		if rmErr := os.Remove(fullPath); rmErr != nil {
			return StatusResult{}, rmErr
		}
		return s.statusInRepo(ctx, repoRoot)
	}

	if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, nil, "checkout", "--", relPath); runErr != nil {
		if errText != "" {
			return StatusResult{}, errors.New(errText)
		}
		return StatusResult{}, runErr
	}
	return s.statusInRepo(ctx, repoRoot)
}

// Checkout switches to an existing branch or creates a new branch without forcing overwrites.
func (s *Service) Checkout(ctx context.Context, workspace, rawBranch string, create bool) (StatusResult, error) {
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return StatusResult{}, err
	}
	if !isRepo {
		return StatusResult{}, errors.New("workspace is not a Git repository")
	}
	branch, err := s.validateBranchName(ctx, repoRoot, rawBranch)
	if err != nil {
		return StatusResult{}, err
	}

	unlock := s.lockRepo(repoRoot)
	defer unlock()

	var args []string
	if create {
		args = []string{"checkout", "-b", branch}
	} else {
		if _, _, _, refErr := s.runGit(ctx, repoRoot, readTimeout, 256, nil, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); refErr != nil {
			return StatusResult{}, fmt.Errorf("branch %s not found", branch)
		}
		args = []string{"switch", branch}
	}
	if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, nil, args...); runErr != nil {
		if errText != "" {
			return StatusResult{}, errors.New(errText)
		}
		return StatusResult{}, runErr
	}
	return s.statusInRepo(ctx, repoRoot)
}

// Stash executes save, pop, apply, or confirmed drop against the workspace stash stack.
func (s *Service) Stash(ctx context.Context, workspace, action, message, ref string, includeUntracked, confirm bool) (StatusResult, error) {
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return StatusResult{}, err
	}
	if !isRepo {
		return StatusResult{}, errors.New("workspace is not a Git repository")
	}
	cleanAction := strings.TrimSpace(action)
	var args []string
	switch cleanAction {
	case "save":
		args = []string{"stash", "push"}
		if includeUntracked {
			args = append(args, "-u")
		}
		cleanMsg := strings.TrimSpace(strings.ReplaceAll(message, "\r\n", " "))
		cleanMsg = strings.ReplaceAll(cleanMsg, "\n", " ")
		if strings.ContainsRune(cleanMsg, '\x00') {
			return StatusResult{}, errors.New("stash message contains invalid null character")
		}
		if len(cleanMsg) > 512 {
			return StatusResult{}, errors.New("stash message exceeds 512 characters")
		}
		if cleanMsg != "" {
			args = append(args, "-m", cleanMsg)
		}
	case "pop", "apply":
		cleanRef, refErr := validateStashRef(ref)
		if refErr != nil {
			return StatusResult{}, refErr
		}
		args = []string{"stash", cleanAction, cleanRef}
	case "drop":
		if !confirm {
			return StatusResult{}, errors.New("confirm=true is required to drop a stash")
		}
		cleanRef, refErr := validateStashRef(ref)
		if refErr != nil {
			return StatusResult{}, refErr
		}
		args = []string{"stash", "drop", cleanRef}
	default:
		return StatusResult{}, errors.New("stash action must be save, pop, apply, or drop")
	}

	unlock := s.lockRepo(repoRoot)
	defer unlock()

	if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, nil, args...); runErr != nil {
		if errText != "" {
			return StatusResult{}, errors.New(errText)
		}
		return StatusResult{}, runErr
	}
	return s.statusInRepo(ctx, repoRoot)
}

// Commit commits currently staged index changes with the supplied message.
func (s *Service) Commit(ctx context.Context, workspace, rawMessage string, signoff bool) (CommitResult, error) {
	msg, err := validateCommitMessage(rawMessage)
	if err != nil {
		return CommitResult{}, err
	}
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return CommitResult{}, err
	}
	if !isRepo {
		return CommitResult{}, errors.New("workspace is not a Git repository")
	}

	unlock := s.lockRepo(repoRoot)
	defer unlock()

	st, err := s.statusInRepo(ctx, repoRoot)
	if err != nil {
		return CommitResult{}, err
	}
	if len(st.StagedFiles) == 0 {
		return CommitResult{}, errors.New("nothing staged to commit")
	}
	args := []string{"commit"}
	if signoff {
		args = append(args, "-s")
	}
	args = append(args, "-F", "-")
	out, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, []byte(msg), args...)
	if runErr != nil {
		if errText != "" {
			return CommitResult{}, errors.New(errText)
		}
		return CommitResult{}, runErr
	}
	sha := ""
	if revOut, _, _, revErr := s.runGit(ctx, repoRoot, readTimeout, 256, nil, "rev-parse", "--short", "HEAD"); revErr == nil {
		sha = strings.TrimSpace(string(revOut))
	} else {
		sha = shaHexRe.FindString(string(out))
	}
	summary := strings.TrimSpace(strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")[0])
	after, err := s.statusInRepo(ctx, repoRoot)
	if err != nil {
		return CommitResult{}, err
	}
	return CommitResult{
		CommitSHA: sha,
		Summary:   summary,
		Status:    after,
	}, nil
}

func (s *Service) resolvePushRemote(ctx context.Context, repoRoot string) string {
	out, _, _, err := s.runGit(ctx, repoRoot, readTimeout, 4096, nil, "remote")
	if err != nil {
		return "origin"
	}
	var remotes []string
	for _, line := range strings.Split(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			remotes = append(remotes, trimmed)
		}
	}
	for _, r := range remotes {
		if r == "origin" {
			return "origin"
		}
	}
	if len(remotes) == 1 {
		return remotes[0]
	}
	if len(remotes) > 0 {
		return remotes[0]
	}
	return "origin"
}

// Push pushes the current branch to its upstream remote (never force-pushing).
func (s *Service) Push(ctx context.Context, workspace string, setUpstream bool) (PushResult, error) {
	repoRoot, isRepo, _, err := s.resolveRepoRoot(ctx, workspace)
	if err != nil {
		return PushResult{}, err
	}
	if !isRepo {
		return PushResult{}, errors.New("workspace is not a Git repository")
	}

	unlock := s.lockRepo(repoRoot)
	defer unlock()

	branchOut, _, _, bErr := s.runGit(ctx, repoRoot, readTimeout, 512, nil, "symbolic-ref", "--short", "-q", "HEAD")
	if bErr != nil {
		return PushResult{}, errors.New("cannot push from a detached HEAD")
	}
	branch := strings.TrimSpace(strings.ReplaceAll(string(branchOut), "\r", ""))
	if branch == "" {
		return PushResult{}, errors.New("cannot push from a detached HEAD")
	}
	if !s.hasHead(ctx, repoRoot) {
		return PushResult{}, errors.New("cannot push an empty repository with no commits")
	}

	upOut, _, _, upErr := s.runGit(ctx, repoRoot, readTimeout, 512, nil, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	hasUpstream := upErr == nil && strings.TrimSpace(string(upOut)) != ""
	remote := s.resolvePushRemote(ctx, repoRoot)
	if hasUpstream {
		upstream := strings.TrimSpace(string(upOut))
		if slash := strings.IndexByte(upstream, '/'); slash > 0 {
			remote = upstream[:slash]
		}
	}

	var args []string
	if hasUpstream {
		args = []string{"push"}
	} else if setUpstream {
		args = []string{"push", "-u", remote, branch}
	} else {
		return PushResult{}, fmt.Errorf("branch %s has no upstream tracking branch; use set_upstream=true to publish", branch)
	}

	out, _, errText, runErr := s.runGit(ctx, repoRoot, pushTimeout, MaxOutputBytes, nil, args...)
	if runErr != nil {
		if errText != "" {
			return PushResult{}, errors.New(errText)
		}
		return PushResult{}, runErr
	}
	summary := errText
	if summary == "" {
		summary = strings.TrimSpace(string(out))
	}
	after, err := s.statusInRepo(ctx, repoRoot)
	if err != nil {
		return PushResult{}, err
	}
	return PushResult{
		Remote:  remote,
		Branch:  branch,
		Summary: summary,
		Status:  after,
	}, nil
}
