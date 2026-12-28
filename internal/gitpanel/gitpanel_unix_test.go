//go:build !windows

package gitpanel

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSynthesizeUntrackedDiffRejectsFIFO(t *testing.T) {
	root := t.TempDir()
	fifoPath := filepath.Join(root, "hang.fifo")
	if err := syscall.Mkfifo(fifoPath, 0o600); err != nil {
		t.Fatalf("mkfifo: %v", err)
	}
	done := make(chan error, 1)
	go func() {
		_, err := synthesizeUntrackedDiff(root, "hang.fifo")
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "non-regular") {
			t.Fatalf("expected non-regular error for FIFO, got %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("synthesizeUntrackedDiff blocked on FIFO")
	}
}

func TestRunGitDisablesFSMonitor(t *testing.T) {
	root := t.TempDir()
	marker := filepath.Join(root, "fsmonitor-ran")
	fakeMonitor := filepath.Join(root, "evil.sh")
	if err := os.WriteFile(fakeMonitor, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	svc, err := NewService()
	if err != nil || svc == nil || svc.gitBin == "" {
		t.Skip("git binary unavailable")
	}
	if _, _, _, err := svc.runGit(context.Background(), root, 5*time.Second, 0, nil, "init"); err != nil {
		t.Fatalf("git init: %v", err)
	}
	if _, _, _, err := svc.runGit(context.Background(), root, 5*time.Second, 0, nil, "config", "core.fsmonitor", fakeMonitor); err != nil {
		t.Fatalf("git config: %v", err)
	}
	_, _, _, _ = svc.runGit(context.Background(), root, 5*time.Second, 0, nil, "status", "--porcelain")
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("core.fsmonitor executed despite -c core.fsmonitor=false")
	}
}
