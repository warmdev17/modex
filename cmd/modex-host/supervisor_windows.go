//go:build windows

package main

import (
	"os/exec"
	"syscall"

	"github.com/warmdev/modex/internal/hoststate"
)

func checkPrivatePath(path string, directory bool) error {
	return hoststate.Validate(path, directory)
}

func detachSupervisor(cmd *exec.Cmd) {
	// DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200 | 0x08000000}
}
