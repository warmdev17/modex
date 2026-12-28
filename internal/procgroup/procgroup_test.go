//go:build !windows

package procgroup

import (
	"bufio"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestTerminateRemainingReapsGrandchildProcess(t *testing.T) {
	cmd := exec.Command("sh", "-c", "sleep 60 & echo $!; wait")
	Configure(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	pgid := PGID(cmd)
	if pgid <= 0 {
		t.Fatalf("expected positive pgid, got %d", pgid)
	}
	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		_ = Kill(pgid)
		_ = cmd.Wait()
		t.Fatalf("read grandchild pid: %v", err)
	}
	childPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || childPID <= 0 {
		_ = Kill(pgid)
		_ = cmd.Wait()
		t.Fatalf("invalid grandchild pid %q: %v", line, err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(childPID, syscall.SIGKILL)
		_ = Kill(pgid)
	})

	// Kill only the direct shell leader so the grandchild becomes orphaned inside the group.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatalf("kill leader: %v", err)
	}
	_ = cmd.Wait()

	TerminateRemaining(pgid, 250*time.Millisecond)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if errors.Is(syscall.Kill(childPID, 0), syscall.ESRCH) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("grandchild pid %d survived TerminateRemaining(pgid=%d)", childPID, pgid)
}
