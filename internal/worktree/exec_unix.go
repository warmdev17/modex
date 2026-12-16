//go:build !windows

package worktree

import "os/exec"

func configureGitCommand(_ *exec.Cmd) {}
