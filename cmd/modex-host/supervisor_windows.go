//go:build windows

package main

import (
	"errors"
	"os/exec"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"

	"github.com/warmdev/modex/internal/hoststate"
)

func checkPrivatePath(path string, directory bool) error {
	return hoststate.Validate(path, directory)
}

func detachSupervisor(cmd *exec.Cmd) {
	// DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x00000008 | 0x00000200 | 0x08000000}
}

func isConnectionRefused(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED) || strings.Contains(strings.ToLower(err.Error()), "actively refused")
}

func reapAdoptedEngine(int) {}
