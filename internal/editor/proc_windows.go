//go:build windows

package editor

import (
	"os/exec"
	"syscall"
)

const (
	createNewConsole      uint32 = 0x00000010
	createNewProcessGroup uint32 = 0x00000200
)

func configureDetachedProcess(cmd *exec.Cmd, newConsole bool) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	flags := createNewProcessGroup
	if newConsole {
		flags |= createNewConsole
	}
	cmd.SysProcAttr.CreationFlags |= flags
}
