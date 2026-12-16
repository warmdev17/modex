//go:build windows

package worktree

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

func configureGitCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
}
