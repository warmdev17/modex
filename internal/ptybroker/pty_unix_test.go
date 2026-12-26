//go:build !windows

package ptybroker

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestUnixPTYCloseUnblocksWhenGrandchildHoldsSlaveFD(t *testing.T) {
	spy := newEventSpy()
	b := New(spy.emit)
	defer b.CloseAll()

	ws := t.TempDir()
	gate := filepath.Join(ws, "release")
	// setsid detaches sleep from the shell's process group while inheriting the PTY slave FD.
	// Wait on a gate file so Resize runs deterministically before the shell exits.
	info, err := b.Create(CreateRequest{
		Cwd:     ws,
		Command: []string{"sh", "-c", `setsid sleep 30 & echo GRANDCHILD=$!; while [ ! -f "$1" ]; do sleep 0.01; done; exit 0`, "_", gate},
		Cols:    80,
		Rows:    24,
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}

	var grandchildPID int
	grandchildDeadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(grandchildDeadline) && grandchildPID == 0 {
		out := spy.decodedOutput(info.TermID)
		for _, line := range strings.Split(out, "\n") {
			if idx := strings.Index(line, "GRANDCHILD="); idx >= 0 {
				pidStr := strings.TrimSpace(line[idx+len("GRANDCHILD="):])
				if pid, convErr := strconv.Atoi(pidStr); convErr == nil && pid > 0 {
					grandchildPID = pid
				}
			}
		}
		if grandchildPID == 0 {
			select {
			case <-spy.wake:
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	t.Cleanup(func() {
		if grandchildPID > 0 {
			_ = syscall.Kill(grandchildPID, syscall.SIGKILL)
		}
	})
	if grandchildPID == 0 {
		t.Fatalf("timed out waiting for GRANDCHILD pid before Resize (output=%q)", spy.decodedOutput(info.TermID))
	}

	// Ensure Resize does not flip the master FD back into blocking mode.
	if _, err := b.Resize(info.TermID, 100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}

	if err := os.WriteFile(gate, []byte("go"), 0o600); err != nil {
		t.Fatalf("WriteFile gate: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if _, exited := spy.findMethod(info.TermID, "term/exited"); exited {
			break
		}
		select {
		case <-spy.wake:
		case <-time.After(50 * time.Millisecond):
		}
	}

	if _, exited := spy.findMethod(info.TermID, "term/exited"); !exited {
		t.Fatalf("timed out waiting for term/exited while grandchild retained slave FD (output=%q)", spy.decodedOutput(info.TermID))
	}

	done := make(chan struct{})
	go func() {
		b.CloseAll()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("CloseAll deadlocked while grandchild held PTY slave FD")
	}
}
