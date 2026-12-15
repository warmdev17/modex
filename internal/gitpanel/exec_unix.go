//go:build !windows

package gitpanel

import "os/exec"

func configureGitCommand(_ *exec.Cmd) {}
