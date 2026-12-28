//go:build windows

package procgroup

import (
	"os/exec"
	"syscall"
	"time"
)

// Configure is a no-op stub on Windows; child cleanup falls back to Process.Kill.
func Configure(cmd *exec.Cmd) {}

// PGID returns 0 on Windows where Unix process-group signaling does not apply.
func PGID(cmd *exec.Cmd) int { return 0 }

// Signal is a no-op stub on Windows.
func Signal(pgid int, sig syscall.Signal) error { return nil }

// Kill is a no-op stub on Windows.
func Kill(pgid int) error { return nil }

// TerminateRemaining is a no-op stub on Windows.
func TerminateRemaining(pgid int, grace time.Duration) {}
