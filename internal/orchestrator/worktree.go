package orchestrator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	worktreesSubdir     = "orchestrator-worktrees"
	maxGitStatusBytes   = 4 * 1024
	defaultDiffCapBytes = 12 * 1024
)

// InspectGitWorkspace safely inspects repository root, branch, HEAD presence, and status
// summary using explicit git CLI arguments without invoking a shell.
func InspectGitWorkspace(ctx context.Context, workspace string) (repoRoot, branch, statusSummary string, hasHead bool) {
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return "", "", "", false
	}
	rootOut, err := runGit(ctx, ws, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", "", "", false
	}
	repoRoot = strings.TrimSpace(rootOut)
	if canon, err := filepath.EvalSymlinks(repoRoot); err == nil && canon != "" {
		repoRoot = canon
	}
	if _, err := runGit(ctx, ws, "rev-parse", "--verify", "HEAD"); err == nil {
		hasHead = true
	}
	if brOut, err := runGit(ctx, ws, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		branch = strings.TrimSpace(brOut)
	}
	if stOut, err := runGit(ctx, ws, "status", "--short", "--branch"); err == nil {
		statusSummary = truncateUTF8Bytes(strings.TrimSpace(stOut), maxGitStatusBytes)
	}
	return repoRoot, branch, statusSummary, hasHead
}

// CreateIsolatedWorktree creates a dedicated git worktree under `<stateDir>/orchestrator-worktrees/<runID>`
// on a new branch created from HEAD, leaving any uncommitted edits in the main workspace untouched.
// For non-Git workspaces or unborn HEAD repos, it falls back cleanly to running in workspace.
func CreateIsolatedWorktree(ctx context.Context, stateDir, runID, workspace string) (worktreeRoot, stepWorkspace, branch, fallbackNote string, err error) {
	if !ValidRunID(runID) {
		return "", "", "", "", errors.New("invalid orchestrator run id")
	}
	if strings.TrimSpace(stateDir) == "" {
		return "", "", "", "", errors.New("state directory is required")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "orchestrator directory"); err != nil {
		return "", "", "", "", err
	}
	ws := strings.TrimSpace(workspace)
	if ws == "" {
		return "", "", "", "", errors.New("workspace is required")
	}
	repoRoot, _, _, hasHead := InspectGitWorkspace(ctx, ws)
	if repoRoot == "" || !hasHead {
		return "", ws, "", "Workspace is not an initialized Git repository; running directly in workspace.", nil
	}

	baseDir := filepath.Join(stateDir, worktreesSubdir)
	if err := os.Mkdir(baseDir, 0700); err != nil && !os.IsExist(err) {
		return "", "", "", "", err
	}
	if err := hoststate.ValidatePrivateDir(baseDir, "orchestrator directory"); err != nil {
		return "", "", "", "", err
	}

	canonWS := canonicalizeDir(ws)
	canonRepo := canonicalizeDir(repoRoot)
	rel, relErr := filepath.Rel(canonRepo, canonWS)
	if relErr != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", ws, "", "Workspace path resolved outside repository root; running directly in workspace.", nil
	}

	wtRoot := filepath.Join(baseDir, runID)
	if _, statErr := os.Lstat(wtRoot); statErr == nil {
		if removeErr := CleanupWorktree(ctx, stateDir, ws, wtRoot); removeErr != nil {
			return "", "", "", "", removeErr
		}
	}

	branchBase := "modex/orch-" + runID[len("orch_"):len("orch_")+8]
	chosenBranch := branchBase
	for suffix := 2; suffix <= 16; suffix++ {
		if _, existsErr := runGit(ctx, canonRepo, "rev-parse", "--verify", "refs/heads/"+chosenBranch); existsErr != nil {
			break
		}
		chosenBranch = fmt.Sprintf("%s-%d", branchBase, suffix)
	}

	if _, err := runGit(ctx, canonRepo, "worktree", "add", "-b", chosenBranch, wtRoot, "HEAD"); err != nil {
		return "", "", "", "", fmt.Errorf("create isolated worktree: %w", err)
	}
	_ = os.Chmod(wtRoot, 0700)

	stepWS := wtRoot
	if rel != "." && rel != "" {
		candidate := filepath.Join(wtRoot, rel)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			stepWS = candidate
		}
	}

	if dirtyOut, err := runGit(ctx, ws, "status", "--porcelain"); err == nil && strings.TrimSpace(dirtyOut) != "" {
		fallbackNote = "Isolated worktree started from HEAD; uncommitted changes in the main workspace were left untouched."
	}
	return wtRoot, stepWS, chosenBranch, fallbackNote, nil
}

// ResolveStepWorkspace resolves the effective step workspace directory inside an active worktree
// (supporting monorepo subdirectories), falling back to baseWorkspace if worktreeRoot is empty.
func ResolveStepWorkspace(ctx context.Context, worktreeRoot, baseWorkspace string) string {
	ws := strings.TrimSpace(baseWorkspace)
	wt := strings.TrimSpace(worktreeRoot)
	if wt == "" {
		return ws
	}
	if info, err := os.Stat(wt); err != nil || !info.IsDir() {
		return ws
	}
	rootOut, err := runGit(ctx, ws, "rev-parse", "--show-toplevel")
	if err != nil {
		return ws
	}
	repoRoot := strings.TrimSpace(rootOut)
	if canon, symErr := filepath.EvalSymlinks(repoRoot); symErr == nil && canon != "" {
		repoRoot = canon
	}
	if repoRoot == "" {
		return wt
	}
	canonWS := canonicalizeDir(ws)
	canonRepo := canonicalizeDir(repoRoot)
	rel, err := filepath.Rel(canonRepo, canonWS)
	if err != nil || rel == "." || rel == "" || strings.HasPrefix(rel, "..") {
		return wt
	}
	candidate := filepath.Join(wt, rel)
	if info, err := os.Stat(candidate); err == nil && info.IsDir() {
		return candidate
	}
	return wt
}

// CleanupWorktree safely removes only direct child worktrees created under `<stateDir>/orchestrator-worktrees/<runID>`.
func CleanupWorktree(ctx context.Context, stateDir, workspace, worktreePath string) error {
	target := strings.TrimSpace(worktreePath)
	if target == "" {
		return nil
	}
	if strings.TrimSpace(stateDir) == "" {
		return errors.New("state directory is required for worktree cleanup")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "orchestrator directory"); err != nil {
		return err
	}
	baseDir := filepath.Clean(filepath.Join(stateDir, worktreesSubdir))
	if _, err := os.Lstat(baseDir); err == nil {
		if err := hoststate.ValidatePrivateDir(baseDir, "orchestrator directory"); err != nil {
			return err
		}
	}
	cleanTarget := filepath.Clean(target)
	if filepath.Dir(cleanTarget) != baseDir || !ValidRunID(filepath.Base(cleanTarget)) {
		return errors.New("refusing to clean up path outside managed orchestrator worktrees directory")
	}

	repoDir := ""
	if ws := strings.TrimSpace(workspace); ws != "" {
		if root, err := runGit(ctx, ws, "rev-parse", "--show-toplevel"); err == nil {
			repoDir = strings.TrimSpace(root)
		}
	}
	if repoDir != "" {
		_, _ = runGit(ctx, repoDir, "worktree", "remove", "--force", cleanTarget)
	}
	if info, err := os.Lstat(cleanTarget); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			_ = os.Remove(cleanTarget)
		} else {
			if err := os.RemoveAll(cleanTarget); err != nil {
				return err
			}
		}
	}
	if repoDir != "" {
		_, _ = runGit(ctx, repoDir, "worktree", "prune")
	}
	return nil
}

// CaptureWorktreeTree snapshots the current workspace state (tracked + untracked files)
// via a throwaway temporary index into a Git tree OID without touching the repo's real
// index, working tree, commits, or stash refs.
func CaptureWorktreeTree(ctx context.Context, dir string) (string, bool) {
	ws := strings.TrimSpace(dir)
	if ws == "" {
		return "", false
	}
	repoRoot, _, _, _ := InspectGitWorkspace(ctx, ws)
	if repoRoot == "" {
		return "", false
	}
	tmpDir, err := os.MkdirTemp("", "modex-orch-idx-*")
	if err != nil {
		return "", false
	}
	defer os.RemoveAll(tmpDir)
	tmpIdx := filepath.Join(tmpDir, "index")

	extraEnv := []string{"GIT_INDEX_FILE=" + tmpIdx}
	if _, err := runGitEnv(ctx, repoRoot, extraEnv, "add", "-A"); err != nil {
		return "", false
	}
	treeOut, err := runGitEnv(ctx, repoRoot, extraEnv, "write-tree")
	if err != nil {
		return "", false
	}
	sha := strings.TrimSpace(treeOut)
	if !validTreeOID(sha) {
		return "", false
	}
	return sha, true
}

// WorkspaceDeltaDiffSummary computes a bounded diff against baseTreeSHA when both the
// previous and current shadow tree snapshots succeed, falling back to WorkspaceDiffSummary.
func WorkspaceDeltaDiffSummary(ctx context.Context, dir, baseTreeSHA string, maxBytes int) (diffText, newTreeSHA string, usedDelta bool) {
	ws := strings.TrimSpace(dir)
	if ws == "" {
		return "", "", false
	}
	if maxBytes <= 0 {
		maxBytes = defaultDiffCapBytes
	}
	curTreeSHA, ok := CaptureWorktreeTree(ctx, ws)
	if validTreeOID(baseTreeSHA) && ok {
		if curTreeSHA == baseTreeSHA {
			return "No file changes since the previous review round.", curTreeSHA, true
		}
		var b strings.Builder
		limit := maxBytes + 4096
		if statOut, err := runGitBounded(ctx, ws, limit, "diff", "--stat", baseTreeSHA, curTreeSHA); err == nil && strings.TrimSpace(statOut) != "" {
			b.WriteString("Diff summary (since last round):\n")
			b.WriteString(strings.TrimSpace(statOut))
			b.WriteString("\n\n")
		}
		if diffOut, err := runGitBounded(ctx, ws, limit, "diff", baseTreeSHA, curTreeSHA); err == nil && strings.TrimSpace(diffOut) != "" {
			b.WriteString("Patch excerpt (since last round):\n")
			b.WriteString(strings.TrimSpace(diffOut))
			b.WriteByte('\n')
		}
		if b.Len() > 0 {
			return truncateUTF8Bytes(b.String(), maxBytes), curTreeSHA, true
		}
		return "No tracked diff detected since the previous review round.", curTreeSHA, true
	}
	return WorkspaceDiffSummary(ctx, ws, maxBytes), curTreeSHA, false
}

// WorkspaceDiffSummary produces a bounded git status + diff excerpt inside dir for Reviewer prompts.
func WorkspaceDiffSummary(ctx context.Context, dir string, maxBytes int) string {
	ws := strings.TrimSpace(dir)
	if ws == "" {
		return ""
	}
	if maxBytes <= 0 {
		maxBytes = defaultDiffCapBytes
	}
	repoRoot, _, _, hasHead := InspectGitWorkspace(ctx, ws)
	if repoRoot == "" {
		return "Workspace is not a Git repository; inspect files directly."
	}
	var b strings.Builder
	limit := maxBytes + 4096
	if statusOut, err := runGitBounded(ctx, ws, limit, "status", "--short"); err == nil && strings.TrimSpace(statusOut) != "" {
		b.WriteString("Git status:\n")
		b.WriteString(strings.TrimSpace(statusOut))
		b.WriteString("\n\n")
	}
	if hasHead {
		if statOut, err := runGitBounded(ctx, ws, limit, "diff", "--stat", "HEAD"); err == nil && strings.TrimSpace(statOut) != "" {
			b.WriteString("Diff summary (vs HEAD):\n")
			b.WriteString(strings.TrimSpace(statOut))
			b.WriteString("\n\n")
		}
		if diffOut, err := runGitBounded(ctx, ws, limit, "diff", "HEAD"); err == nil && strings.TrimSpace(diffOut) != "" {
			b.WriteString("Patch excerpt:\n")
			b.WriteString(strings.TrimSpace(diffOut))
			b.WriteByte('\n')
		}
	}
	if b.Len() == 0 {
		return "No tracked Git diff detected."
	}
	return truncateUTF8Bytes(b.String(), maxBytes)
}

type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if b.limit <= 0 {
		return b.buf.Write(p)
	}
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		chunk := p
		if len(chunk) > rem {
			chunk = chunk[:rem]
		}
		b.buf.Write(chunk)
	}
	return len(p), nil
}

func runGit(ctx context.Context, dir string, args ...string) (string, error) {
	return runGitEnv(ctx, dir, nil, args...)
}

func runGitBounded(ctx context.Context, dir string, maxStdoutBytes int, args ...string) (string, error) {
	return runGitEnvBounded(ctx, dir, nil, maxStdoutBytes, args...)
}

func runGitEnv(ctx context.Context, dir string, extraEnv []string, args ...string) (string, error) {
	return runGitEnvBounded(ctx, dir, extraEnv, 0, args...)
}

func runGitEnvBounded(ctx context.Context, dir string, extraEnv []string, maxStdoutBytes int, args ...string) (string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	cmdArgs := make([]string, 0, len(args)+4)
	cmdArgs = append(cmdArgs, "-c", "core.fsmonitor=false")
	if dir != "" {
		cmdArgs = append(cmdArgs, "-C", dir)
	}
	cmdArgs = append(cmdArgs, args...)
	cmd := exec.CommandContext(ctx, "git", cmdArgs...)
	base := make([]string, 0, len(os.Environ())+len(extraEnv)+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "GIT_") {
			continue
		}
		base = append(base, entry)
	}
	base = append(base, "GIT_TERMINAL_PROMPT=0")
	if len(extraEnv) > 0 {
		base = append(base, extraEnv...)
	}
	cmd.Env = base
	out := limitedBuffer{limit: maxStdoutBytes}
	errBuf := limitedBuffer{limit: 16 * 1024}
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.buf.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.buf.String(), errors.New(msg)
	}
	return out.buf.String(), nil
}

func validTreeOID(s string) bool {
	if len(s) < 40 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func canonicalizeDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = filepath.Clean(dir)
	}
	if canon, err := filepath.EvalSymlinks(abs); err == nil && canon != "" {
		return canon
	}
	return abs
}
