//go:build !windows

package procgroup

import (
	"errors"
	"os/exec"
	"syscall"
	"time"
)

// Configure places cmd into its own process group so Modex can terminate the
// agent server together with any child/grandchild MCP processes.
//
// Pdeathsig is intentionally NOT set because Go's runtime binds it to the OS
// thread (M) that executed fork/exec rather than the parent process, which
// causes spurious SIGTERM kills when unlocked goroutine threads exit.
func Configure(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		return
	}
	attr := *cmd.SysProcAttr
	attr.Setpgid = true
	cmd.SysProcAttr = &attr
}

// PGID returns the process group ID for a child started with Configure.
func PGID(cmd *exec.Cmd) int {
	if cmd == nil || cmd.Process == nil || cmd.Process.Pid <= 0 {
		return 0
	}
	return cmd.Process.Pid
}

// Signal sends sig to every process in the group (-pgid).
func Signal(pgid int, sig syscall.Signal) error {
	if pgid <= 0 {
		return nil
	}
	err := syscall.Kill(-pgid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// Kill forcibly terminates every process in the group (-pgid).
func Kill(pgid int) error {
	return Signal(pgid, syscall.SIGKILL)
}

// TerminateRemaining checks if any descendant remains alive in pgid after its
// leader exited, sends SIGTERM, waits up to grace, then escalates to SIGKILL.
func TerminateRemaining(pgid int, grace time.Duration) {
	if pgid <= 0 {
		return
	}
	if !groupAlive(pgid) {
		return
	}
	_ = Signal(pgid, syscall.SIGTERM)
	if grace <= 0 {
		grace = 150 * time.Millisecond
	}
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !groupAlive(pgid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	if groupAlive(pgid) {
		_ = Kill(pgid)
	}
}

func groupAlive(pgid int) bool {
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
