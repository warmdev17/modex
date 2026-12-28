package gitpanel

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// MaxHunkDiffBytes caps the per-file unified diff inspected for hunk-level operations.
const MaxHunkDiffBytes = 2 * 1024 * 1024

var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

func stripTrailingCR(s string) string {
	return strings.TrimSuffix(s, "\r")
}

// ExtractSingleHunkPatch slices a unified diff down to its file header plus a single hunk.
func ExtractSingleHunkPatch(diffText string, hunkIndex int) (string, error) {
	if strings.TrimSpace(diffText) == "" {
		return "", errors.New("diff is empty")
	}
	trimmed := strings.TrimRight(diffText, "\n")
	lines := strings.Split(trimmed, "\n")
	for len(lines) > 0 && stripTrailingCR(lines[0]) == "" {
		lines = lines[1:]
	}

	var header []string
	var hunks [][]string
	hasMinus := false
	hasPlus := false

	for _, line := range lines {
		clean := stripTrailingCR(line)
		if strings.HasPrefix(clean, "diff --git ") && (len(header) > 0 || len(hunks) > 0) {
			return "", errors.New("multi-section diffs do not support hunk operations")
		}
		isHeaderOrMeta := len(hunks) == 0 || (!strings.HasPrefix(clean, "+") && !strings.HasPrefix(clean, "-") && !strings.HasPrefix(clean, " ") && !strings.HasPrefix(clean, "\\"))
		if isHeaderOrMeta && (strings.HasPrefix(clean, "Binary files ") || strings.HasPrefix(clean, "GIT binary patch")) {
			return "", errors.New("binary diffs do not support hunk operations")
		}
		if hunkHeaderRe.MatchString(clean) {
			hunks = append(hunks, []string{clean})
			continue
		}
		if len(hunks) == 0 {
			if strings.HasPrefix(clean, "--- ") {
				hasMinus = true
			} else if strings.HasPrefix(clean, "+++ ") {
				hasPlus = true
			}
			header = append(header, clean)
			continue
		}
		if strings.HasPrefix(clean, "\\") {
			hunks[len(hunks)-1] = append(hunks[len(hunks)-1], clean)
		} else {
			hunks[len(hunks)-1] = append(hunks[len(hunks)-1], line)
		}
	}

	if !hasMinus || !hasPlus {
		return "", errors.New("diff is missing file headers")
	}
	if len(hunks) == 0 {
		return "", errors.New("diff contains no hunks")
	}
	if hunkIndex < 0 || hunkIndex >= len(hunks) {
		return "", fmt.Errorf("hunk index %d out of range (0..%d)", hunkIndex, len(hunks)-1)
	}
	return strings.Join(header, "\n") + "\n" + strings.Join(hunks[hunkIndex], "\n") + "\n", nil
}

func (s *Service) applyHunk(ctx context.Context, workspace, rawPath string, hunkIndex int, cached bool, applyArgs []string) (StatusResult, error) {
	if hunkIndex < 0 {
		return StatusResult{}, errors.New("hunk_index must be a non-negative integer")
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

	uOut, _, _, uErr := s.runGit(ctx, repoRoot, readTimeout, 8192, nil, "ls-files", "--others", "--exclude-standard", "--", relPath)
	if uErr == nil && strings.TrimSpace(string(bytes.TrimRight(uOut, "\r\n"))) == relPath {
		return StatusResult{}, errors.New("cannot apply hunk operation to an untracked file")
	}

	diffArgs := []string{"-c", "diff.noprefix=false", "diff", "--no-color", "--no-ext-diff", "--no-textconv", "--unified=3"}
	if cached {
		diffArgs = append(diffArgs, "--cached")
	}
	diffArgs = append(diffArgs, "--", relPath)
	out, truncated, errText, runErr := s.runGit(ctx, repoRoot, readTimeout, MaxHunkDiffBytes, nil, diffArgs...)
	if runErr != nil {
		if errText != "" {
			return StatusResult{}, errors.New(errText)
		}
		return StatusResult{}, runErr
	}
	if truncated {
		return StatusResult{}, errors.New("file diff too large for hunk operation")
	}

	patch, err := ExtractSingleHunkPatch(string(out), hunkIndex)
	if err != nil {
		return StatusResult{}, err
	}
	if _, _, errText, runErr := s.runGit(ctx, repoRoot, mutateTimeout, MaxOutputBytes, []byte(patch), applyArgs...); runErr != nil {
		if errText != "" {
			return StatusResult{}, errors.New(errText)
		}
		return StatusResult{}, runErr
	}
	return s.statusInRepo(ctx, repoRoot)
}

// StageHunk stages or unstages a single unified diff hunk in the repository index.
func (s *Service) StageHunk(ctx context.Context, workspace, rawPath string, hunkIndex int, unstage bool) (StatusResult, error) {
	applyArgs := []string{"apply", "--cached", "--whitespace=nowarn", "-"}
	if unstage {
		applyArgs = []string{"apply", "--cached", "-R", "--whitespace=nowarn", "-"}
	}
	return s.applyHunk(ctx, workspace, rawPath, hunkIndex, unstage, applyArgs)
}

// DiscardHunk reverses a single unstaged unified diff hunk in the working tree.
func (s *Service) DiscardHunk(ctx context.Context, workspace, rawPath string, hunkIndex int, confirm bool) (StatusResult, error) {
	if !confirm {
		return StatusResult{}, errors.New("confirm=true is required to discard hunk changes")
	}
	return s.applyHunk(ctx, workspace, rawPath, hunkIndex, false, []string{"apply", "-R", "--whitespace=nowarn", "-"})
}
