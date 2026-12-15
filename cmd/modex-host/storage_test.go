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

	storageGate := newStorageGate()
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
	resAny, err := handleStorageCommand(context.Background(), supDir, cpStore, busyFn, storageGate, bridge.Command{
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
	storageGate := newStorageGate()

	go func() {
		done <- bridge.ServeCommandsWithBackgroundSlots(ctx, inR, outW, func(cctx context.Context, cmd bridge.Command, _ func(string, json.RawMessage)) (any, error) {
			if cmd.Method == "threads/start" {
				close(slowStarted)
				<-releaseSlow
				return map[string]any{"ok": true}, nil
			}
			if cmd.Method == "storage/status" {
				return handleStorageCommand(cctx, supDir, nil, nil, storageGate, cmd)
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

func TestStorageGateHonorsContextCancellation(t *testing.T) {
	gate := newStorageGate()
	rel, err := gate.acquire(context.Background())
	if err != nil {
		t.Fatalf("initial acquire: %v", err)
	}
	supDir := filepath.Join(t.TempDir(), "sup")
	_ = os.MkdirAll(supDir, 0700)

	qCtx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err = handleStorageCommand(qCtx, supDir, nil, nil, gate, bridge.Command{
		ID:     supervisor.StorageCommandIDStart,
		Method: "storage/status",
		Params: json.RawMessage(`{}`),
	})
	rel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected context.DeadlineExceeded while gate busy, got %v", err)
	}
}

func TestStorageControlDispatcherDropsLateTimedOutReplyAndCorrelatesNext(t *testing.T) {
	disp := newStorageControlDispatcher()
	var reqMu sync.Mutex
	var reqIDs []int
	writeLine := func(raw []byte) error {
		var frame struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal(raw, &frame); err != nil {
			return err
		}
		reqMu.Lock()
		reqIDs = append(reqIDs, frame.ID)
		reqMu.Unlock()
		return nil
	}

	// Call #1 times out before child replies.
	_, err := disp.call(context.Background(), writeLine, "storage/status", nil, 15*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected timeout on call 1, got %v", err)
	}

	reqMu.Lock()
	if len(reqIDs) != 1 {
		reqMu.Unlock()
		t.Fatalf("expected 1 request ID, got %v", reqIDs)
	}
	id1 := reqIDs[0]
	reqMu.Unlock()

	// Call #2 must use a distinct ID, ignore any late ID #1 reply, and return only ID #2's reply.
	call2Done := make(chan json.RawMessage, 1)
	call2Err := make(chan error, 1)
	go func() {
		raw, cerr := disp.call(context.Background(), writeLine, "storage/status", nil, 500*time.Millisecond)
		call2Err <- cerr
		call2Done <- raw
	}()

	var id2 int
	deadline := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(deadline) {
		reqMu.Lock()
		if len(reqIDs) == 2 {
			id2 = reqIDs[1]
			reqMu.Unlock()
			break
		}
		reqMu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	if id2 == 0 || id2 == id1 || !supervisor.IsStorageCommandID(id2) {
		t.Fatalf("unexpected id2=%d (id1=%d)", id2, id1)
	}

	if disp.dispatch(id1, controlPipeReply{result: json.RawMessage(`{"total_bytes":111}`)}) {
		t.Fatal("late reply for timed-out id1 must be dropped")
	}
	if !disp.dispatch(id2, controlPipeReply{result: json.RawMessage(`{"total_bytes":222}`)}) {
		t.Fatal("expected dispatch for active id2 to deliver")
	}
	if cerr := <-call2Err; cerr != nil {
		t.Fatalf("call 2 failed: %v", cerr)
	}
	got := string(<-call2Done)
	if !strings.Contains(got, `"total_bytes":222`) {
		t.Fatalf("call 2 got wrong reply: %s", got)
	}
}
