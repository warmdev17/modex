//go:build windows

package webui

import (
	"os/exec"
	"syscall"
)

const createNoWindowFlag = 0x08000000

func configureLocalHostCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindowFlag,
	}
}
