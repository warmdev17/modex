//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

func checkPrivatePath(path string, directory bool) error { return hoststate.Validate(path, directory) }

func detachSupervisor(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

func isConnectionRefused(err error) bool {
	return errors.Is(err, syscall.ECONNREFUSED)
}

func reapAdoptedEngine(pid int) {
	if pid <= 0 {
		return
	}
	deadline := time.Now().Add(time.Second)
	for {
		var ws syscall.WaitStatus
		wpid, err := syscall.Wait4(pid, &ws, syscall.WNOHANG, nil)
		if wpid == pid || errors.Is(err, syscall.ECHILD) {
			return
		}
		if err != nil && !errors.Is(err, syscall.EINTR) {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
