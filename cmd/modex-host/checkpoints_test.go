package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/conversation"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/runtime"
)

func TestCheckpointsRPCsAcrossRuntimesBusyFenceAndStandalone(t *testing.T) {
	if !checkpoint.GitAvailable() {
		t.Skip("git not available")
	}
	ctx := context.Background()
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	cpStore, err := checkpoint.OpenGitStore(filepath.Join(stateDir, "checkpoints"))
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	var emitted []string
	emit := func(event string, _ json.RawMessage) {
		emitted = append(emitted, event)
	}
	hooks := newCheckpointRuntimeHooks(cpStore, convs, func() func(string, json.RawMessage) { return emit })
	coord.SetHooks(hooks)

	ws := t.TempDir()
	wsLink := filepath.Join(t.TempDir(), "ws-link")
	if err := os.Symlink(ws, wsLink); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws, "code.go"), []byte("package demo\n// v1\n"), 0644); err != nil {
		t.Fatal(err)
	}

	// Register a Codex thread and an OpenCode thread pointing to the same workspace (via symlink!).
	if _, err := convs.EnsureForThread("codex-1", "codex", ws, "Codex chat"); err != nil {
		t.Fatal(err)
	}
	if _, err := convs.EnsureForThread("oc:1", "opencode", wsLink, "OpenCode chat"); err != nil {
		t.Fatal(err)
	}

	// Simulate Codex turn/start capturing via BeforeTurnStart (emits thread/checkpoint/created).
	if err := hooks.BeforeTurnStart(ctx, execution.TurnEvent{
		ThreadID: "codex-1", Runtime: "codex", Workspace: ws, Summary: "Refactor handler",
	}); err != nil {
		t.Fatal(err)
	}
	if len(emitted) != 1 || emitted[0] != "thread/checkpoint/created" {
		t.Fatalf("expected thread/checkpoint/created event, got %v", emitted)
	}

	// Simulate agent edit.
	if err := os.WriteFile(filepath.Join(ws, "code.go"), []byte("package demo\n// v2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	pendingDecision := false
	reg := runtime.NewRegistry()
	handler := runtimeRegistryHandlerWithCheckpoints(ws, reg, nil, convs, coord, cpStore, func(tid string) bool {
		return pendingDecision && tid == "codex-1"
	})

	// List checkpoints for codex-1.
	listRaw, err := handler(ctx, bridge.Command{
		Method: "checkpoints/list",
		Params: mustJSON(map[string]any{"thread_id": "codex-1", "workspace": ws}),
	}, emit)
	if err != nil {
		t.Fatalf("checkpoints/list: %v", err)
	}
	listMap := listRaw.(map[string]any)
	items := listMap["data"].([]checkpoint.Checkpoint)
	if len(items) != 1 || items[0].Summary != "Refactor handler" {
		t.Fatalf("unexpected checkpoints/list: %+v", items)
	}
	cpID := items[0].ID

	// Cross-runtime workspace_busy fence: OpenCode active turn in symlinked wsLink must block Codex restore in ws!
	coord.StartInWorkspace("oc:1", "opencode", "t-oc", wsLink, time.Now())
	previewBusyRaw, err := handler(ctx, bridge.Command{
		Method: "checkpoints/preview",
		Params: mustJSON(map[string]any{"thread_id": "codex-1", "checkpoint_id": cpID}),
	}, emit)
	if err != nil {
		t.Fatalf("checkpoints/preview while busy: %v", err)
	}
	previewBusy := previewBusyRaw.(checkpoint.RestorePreview)
	if !previewBusy.Busy || previewBusy.FilesModified != 1 {
		t.Fatalf("expected busy=true and files_modified=1, got %+v", previewBusy)
	}
	if _, err := handler(ctx, bridge.Command{
		Method: "checkpoints/restore",
		Params: mustJSON(map[string]any{"thread_id": "codex-1", "checkpoint_id": cpID}),
	}, emit); !errors.Is(err, checkpoint.ErrWorkspaceBusy) {
		t.Fatalf("expected ErrWorkspaceBusy across symlinked workspace, got %v", err)
	}
	coord.Complete("oc:1", "t-oc", "completed")

	// Pending decision on codex-1 must also block restore.
	pendingDecision = true
	if _, err := handler(ctx, bridge.Command{
		Method: "checkpoints/restore",
		Params: mustJSON(map[string]any{"thread_id": "codex-1", "checkpoint_id": cpID}),
	}, emit); err == nil || !strings.Contains(err.Error(), "workspace_busy") {
		t.Fatalf("expected pending decision refusal, got %v", err)
	}
	pendingDecision = false

	// Read-only subagent IDs must be rejected.
	for _, subID := range []string{"oc-sub:child1", "agy-sub:child1", "cc-sub:11111111-2222-4333-8444-555555555555:tu_1"} {
		if _, err := handler(ctx, bridge.Command{
			Method: "checkpoints/list",
			Params: mustJSON(map[string]any{"thread_id": subID}),
		}, emit); err == nil {
			t.Fatalf("expected subagent %s rejected", subID)
		}
	}

	// Standalone workspace returns unsupported_reason on list and rejects restore.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	standalone := filepath.Join(home, "Documents", "Modex")
	_ = os.MkdirAll(standalone, 0700)
	standaloneListRaw, err := handler(ctx, bridge.Command{
		Method: "checkpoints/list",
		Params: mustJSON(map[string]any{"thread_id": "standalone-1", "workspace": standalone}),
	}, emit)
	if err != nil {
		t.Fatalf("standalone checkpoints/list: %v", err)
	}
	if standaloneListRaw.(map[string]any)["unsupported_reason"] != "standalone_workspace" {
		t.Fatalf("expected standalone_workspace reason, got %+v", standaloneListRaw)
	}

	// Idle restore succeeds, restores file, emits thread/checkpoint/restored, and creates safety checkpoint.
	resRaw, err := handler(ctx, bridge.Command{
		Method: "checkpoints/restore",
		Params: mustJSON(map[string]any{"thread_id": "codex-1", "checkpoint_id": cpID}),
	}, emit)
	if err != nil {
		t.Fatalf("checkpoints/restore: %v", err)
	}
	res := resRaw.(checkpoint.RestoreResult)
	if res.SafetyCheckpoint == nil || res.FilesModified != 1 {
		t.Fatalf("unexpected restore result: %+v", res)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "code.go")); string(got) != "package demo\n// v1\n" {
		t.Fatalf("code.go=%q want v1", got)
	}
	if len(emitted) != 2 || emitted[1] != "thread/checkpoint/restored" {
		t.Fatalf("expected thread/checkpoint/restored event, got %v", emitted)
	}

	// Forged workspace parameter mismatch must be rejected on list, preview, and restore.
	otherWS := t.TempDir()
	for _, method := range []string{"checkpoints/list", "checkpoints/preview", "checkpoints/restore"} {
		params := map[string]any{
			"thread_id": "codex-1",
			"workspace": otherWS,
		}
		if method != "checkpoints/list" {
			params["checkpoint_id"] = cpID
		}
		_, err := handler(ctx, bridge.Command{
			Method: method,
			Params: mustJSON(params),
		}, emit)
		if err == nil || !strings.Contains(err.Error(), "thread outside workspace") {
			t.Fatalf("%s with mismatched workspace: got err=%v want thread outside workspace", method, err)
		}
	}

	// Standalone conversation cannot mask its standalone workspace with a forged project workspace param.
	if _, err := convs.EnsureForThread("standalone-t1", "codex", standalone, "Standalone chat"); err != nil {
		t.Fatalf("EnsureForThread standalone: %v", err)
	}
	if _, err := handler(ctx, bridge.Command{
		Method: "checkpoints/list",
		Params: mustJSON(map[string]any{
			"thread_id": "standalone-t1",
			"workspace": otherWS,
		}),
	}, emit); err == nil || !strings.Contains(err.Error(), "thread outside workspace") {
		t.Fatalf("forged workspace on standalone thread must fail, got err=%v", err)
	}
}

func TestCheckpointsEndToEndThroughServeCommandsWire(t *testing.T) {
	if !checkpoint.GitAvailable() {
		t.Skip("git not available")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	convs, err := conversation.Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	cpStore, err := checkpoint.OpenGitStore(filepath.Join(stateDir, "checkpoints"))
	if err != nil {
		t.Fatal(err)
	}
	coord := execution.NewCoordinator()
	ws := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v1\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := convs.EnsureForThread("agy:wire-1", "antigravity", ws, "Wire test"); err != nil {
		t.Fatal(err)
	}
	cp, err := cpStore.CaptureBefore(ctx, execution.TurnEvent{
		ThreadID: "agy:wire-1", Runtime: "antigravity", Workspace: ws, Summary: "before edit",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "app.txt"), []byte("v2\n"), 0644); err != nil {
		t.Fatal(err)
	}

	reg := runtime.NewRegistry()
	handler := runtimeRegistryHandlerWithCheckpoints(ws, reg, nil, convs, coord, cpStore, nil)

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	serveDone := make(chan error, 1)
	go func() {
		serveDone <- bridge.ServeCommands(ctx, inR, outW, handler)
		_ = outW.Close()
	}()

	scan := bufio.NewScanner(outR)
	sendAndRead := func(id int, method string, params map[string]any) map[string]any {
		t.Helper()
		line, err := json.Marshal(map[string]any{"id": id, "method": method, "params": params})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := inW.Write(append(line, '\n')); err != nil {
			t.Fatalf("write %s: %v", method, err)
		}
		for scan.Scan() {
			var frame map[string]any
			if err := json.Unmarshal(scan.Bytes(), &frame); err != nil {
				t.Fatalf("bad wire frame: %v", err)
			}
			if gotID, ok := frame["id"].(float64); ok && int(gotID) == id {
				if errObj, hasErr := frame["error"]; hasErr {
					t.Fatalf("%s returned wire error: %v", method, errObj)
				}
				return frame
			}
		}
		t.Fatalf("EOF waiting for %s response (scanner err=%v)", method, scan.Err())
		return nil
	}

	listFrame := sendAndRead(1, "checkpoints/list", map[string]any{"thread_id": "agy:wire-1", "workspace": ws, "limit": 30})
	listRes := listFrame["result"].(map[string]any)
	data := listRes["data"].([]any)
	if len(data) != 1 {
		t.Fatalf("expected 1 checkpoint in wire list, got %d", len(data))
	}

	prevFrame := sendAndRead(2, "checkpoints/preview", map[string]any{"thread_id": "agy:wire-1", "workspace": ws, "checkpoint_id": cp.ID})
	prevRes := prevFrame["result"].(map[string]any)
	if int(prevRes["files_modified"].(float64)) != 1 {
		t.Fatalf("expected files_modified=1 in wire preview, got %+v", prevRes)
	}

	restFrame := sendAndRead(3, "checkpoints/restore", map[string]any{"thread_id": "agy:wire-1", "workspace": ws, "checkpoint_id": cp.ID})
	restRes := restFrame["result"].(map[string]any)
	if restRes["restored_id"] != cp.ID {
		t.Fatalf("expected restored_id=%s, got %+v", cp.ID, restRes)
	}
	if got, _ := os.ReadFile(filepath.Join(ws, "app.txt")); string(got) != "v1\n" {
		t.Fatalf("app.txt=%q want v1", got)
	}

	_ = inW.Close()
	if err := <-serveDone; err != nil {
		t.Fatalf("ServeCommands error: %v", err)
	}
}
