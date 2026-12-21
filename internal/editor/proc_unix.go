//go:build !windows

package editor

import (
	"os/exec"
	"syscall"
)

func configureDetachedProcess(cmd *exec.Cmd, _ bool) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setsid = true
}
