package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/runtime"
	"github.com/warmdev/modex/internal/storage"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestHandleStorageCommandAndDrainAdmissionGates(t *testing.T) {
	if !checkpoint.GitAvailable() {
		t.Skip("git binary not available")
	}

	supDir := filepath.Join(t.TempDir(), "modex-phone")
	agentDir := filepath.Join(supDir, "agent-chats")
	cpDir := filepath.Join(agentDir, "checkpoints")
	attDir := filepath.Join(supDir, "attachments", "att-old")
	if err := os.MkdirAll(attDir, 0700); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(attDir, "shot.png")
	_ = os.WriteFile(oldFile, bytes.Repeat([]byte("p"), 1024), 0600)
	oldTime := time.Now().Add(-40 * 24 * time.Hour)
	_ = os.Chtimes(oldFile, oldTime, oldTime)

	cpStore, err := checkpoint.OpenGitStore(cpDir)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	cpStore.AddExcludedDir(supDir)

	wsBusy := t.TempDir()
	_ = os.WriteFile(filepath.Join(wsBusy, "app.txt"), []byte("1\n"), 0644)
	_, _ = cpStore.CaptureBefore(context.Background(), execution.TurnEvent{ThreadID: "t-busy", Runtime: "codex", Workspace: wsBusy, Summary: "b"})
	_, _ = cpStore.CaptureAfter(context.Background(), execution.TurnEvent{ThreadID: "t-busy", Runtime: "codex", Workspace: wsBusy, Summary: "b", Status: "completed"})

	coord := execution.NewCoordinator()
	coord.StartInWorkspace("t-busy", "codex", "turn-1", wsBusy, time.Now())

	dc := newDrainController(15*time.Millisecond, func() (int, []string) { return 0, nil }, nil)
	defer dc.Close()

	// 1. Resolve supervisor dir from agent-chats dir when MODEX_HOST_STATE_DIR is unset.
	t.Setenv("MODEX_HOST_STATE_DIR", "")
	if got := resolveSupervisorStateDirForStorage(agentDir); got != supDir {
		t.Fatalf("resolveSupervisorStateDirForStorage=%q want %q", got, supDir)
	}

	var storageMu sync.Mutex
	busyFn := newStorageBusyChecker(coord, nil)

	// 2. While draining: dry_run cleanup and storage/status are allowed, mutating cleanup returns host_draining.
	dc.SetDraining(true)
	if rel, err := dc.Admit("storage/cleanup", json.RawMessage(`{"dry_run":true,"attachments_max_age_days":30}`)); err != nil {
		t.Fatalf("dry_run cleanup must be admitted while draining: %v", err)
	} else {
		rel()
	}
	if rel, err := dc.Admit("storage/status", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("storage/status must be admitted while draining: %v", err)
	} else {
		rel()
	}
	if _, err := dc.Admit("storage/cleanup", json.RawMessage(`{"dry_run":false,"attachments_max_age_days":30}`)); err == nil || !strings.Contains(err.Error(), "host_draining") {
		t.Fatalf("expected mutating storage/cleanup blocked while draining, got %v", err)
	}

	// 3. Clearing drain permits mutating cleanup, and holding admission keeps drain active count >= 1.
	dc.SetDraining(false)
	relMut, err := dc.Admit("storage/cleanup", json.RawMessage(`{"dry_run":false,"attachments_max_age_days":30,"checkpoints_keep_per_workspace":0}`))
	if err != nil {
		t.Fatalf("admit mutating cleanup: %v", err)
	}
	if snap := dc.Status(); snap.Active < 1 {
		t.Fatalf("expected active admission count >= 1 during storage/cleanup, got %+v", snap)
	}
	resAny, err := handleStorageCommand(context.Background(), supDir, cpStore, busyFn, &storageMu, bridge.Command{
		ID:     1,
		Method: "storage/cleanup",
		Params: json.RawMessage(`{"dry_run":false,"attachments_max_age_days":30,"checkpoints_keep_per_workspace":0}`),
	})
	relMut()
	if err != nil {
		t.Fatalf("handleStorageCommand: %v", err)
	}
	rep := resAny.(storage.CleanupReport)
	if rep.AttachmentsRemoved != 1 || rep.SkippedBusyWorkspaces != 1 || rep.CheckpointsRemoved != 0 {
		t.Fatalf("unexpected cleanup result with busy workspace: %+v", rep)
	}
}

func TestBridgeServeCommandsRunsStorageOutOfBandAndSupervisorSkipsJournal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Part A: bridge.ServeCommandsWithBackgroundSlots dispatches storage/* on dedicated storageSlots even if sequential queue is busy.
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	slowStarted := make(chan struct{})
	releaseSlow := make(chan struct{})
	done := make(chan error, 1)

	supDir := filepath.Join(t.TempDir(), "sup")
	_ = os.MkdirAll(supDir, 0700)
	var storageMu sync.Mutex

	go func() {
		done <- bridge.ServeCommandsWithBackgroundSlots(ctx, inR, outW, func(cctx context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, error) {
			if cmd.Method == "threads/start" {
				close(slowStarted)
				<-releaseSlow
				return map[string]any{"ok": true}, nil
			}
			if cmd.Method == "storage/status" {
				return handleStorageCommand(cctx, supDir, nil, nil, &storageMu, cmd)
			}
			return nil, errors.New("unexpected method")
		}, nil)
		_ = outW.Close()
	}()

	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(outR)
		sc.Buffer(make([]byte, 4096), bridge.MaxResponseFrame)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()

	_, _ = inW.Write([]byte(`{"id":1,"method":"threads/start","params":{}}` + "\n"))
	<-slowStarted
	storageReq, _ := json.Marshal(map[string]any{"id": supervisor.StorageCommandID, "method": "storage/status", "params": map[string]any{}})
	_, _ = inW.Write(append(storageReq, '\n'))

	select {
	case line := <-lines:
		if !strings.Contains(line, `"id":2147483643`) || !strings.Contains(line, `"total_bytes"`) {
			t.Fatalf("expected out-of-band storage/status reply, got %q", line)
		}
	case <-time.After(500 * time.Millisecond):
		close(releaseSlow)
		t.Fatal("storage/status blocked behind slow sequential command")
	}

	close(releaseSlow)
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("ServeCommandsWithBackgroundSlots: %v", err)
	}
	for range lines {
	}

	// Part B: supervisor.Journal must never publish StorageCommandID responses when intercepted cleanly.
	var childBuf bytes.Buffer
	_ = runtime.NewRegistry()
	sup := supervisor.NewServer(ctx, "tok-s", "inst-s", &childBuf, cancel)
	sup.OnStorageStatus = func() (map[string]any, error) {
		return map[string]any{"state_dir": supDir, "total_bytes": 0}, nil
	}
	if err := sup.Publish(json.RawMessage(`{"event":"turn/started","params":{"threadId":"t1"}}`)); err != nil {
		t.Fatalf("Publish event: %v", err)
	}
	entries, _, err := sup.Journal.After(0)
	if err != nil || len(entries) != 1 {
		t.Fatalf("expected 1 journal event, got %+v err=%v", entries, err)
	}
}
