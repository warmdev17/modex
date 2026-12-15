package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/execution"
)

func intPtr(v int) *int    { return &v }
func boolPtr(v bool) *bool { return &v }

func TestDecodeCleanupRequestStrictValidation(t *testing.T) {
	if _, err := DecodeCleanupRequestJSON(json.RawMessage(`{"unknown":true}`)); err == nil {
		t.Fatal("expected unknown field error")
	}
	if _, err := DecodeCleanupRequestJSON(json.RawMessage(`"bad"`)); err == nil {
		t.Fatal("expected non-object error")
	}
	if _, err := DecodeCleanupRequestJSON(json.RawMessage(`{"attachments_max_age_days":-2}`)); err == nil {
		t.Fatal("expected attachments_max_age_days bounds error")
	}
	if _, err := DecodeCleanupRequestJSON(json.RawMessage(`{"checkpoints_max_age_days":0}`)); err == nil {
		t.Fatal("expected checkpoints_max_age_days=0 validation error")
	}
	if _, err := DecodeCleanupRequestJSON(json.RawMessage(`{"checkpoints_keep_per_workspace":9999}`)); err == nil {
		t.Fatal("expected checkpoints_keep_per_workspace bounds error")
	}

	req, err := DecodeCleanupRequestJSON(nil)
	if err != nil {
		t.Fatalf("empty params: %v", err)
	}
	norm, err := req.Normalize()
	if err != nil {
		t.Fatalf("normalize defaults: %v", err)
	}
	if !norm.DryRun || norm.AttachmentsMaxAgeDays != -1 || norm.CheckpointsMaxAgeDays != -1 || norm.CheckpointsKeepPerWorkspace != -1 {
		t.Fatalf("unexpected defaults: %+v", norm)
	}
}

func TestInspectAndCleanupAttachmentsAndSymlinkSafety(t *testing.T) {
	now := time.Date(2026, 12, 15, 18, 0, 0, 0, time.UTC)
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	attRoot := filepath.Join(stateDir, "attachments")
	if err := os.MkdirAll(attRoot, 0700); err != nil {
		t.Fatal(err)
	}

	// Old completed attachment (40d ago)
	oldDir := filepath.Join(attRoot, "att-old")
	_ = os.MkdirAll(oldDir, 0700)
	_ = os.WriteFile(filepath.Join(oldDir, "img.png"), bytes.Repeat([]byte("a"), 2048), 0600)
	_ = os.Chtimes(filepath.Join(oldDir, "img.png"), now.Add(-40*24*time.Hour), now.Add(-40*24*time.Hour))

	// Recent completed attachment (2d ago)
	newDir := filepath.Join(attRoot, "att-new")
	_ = os.MkdirAll(newDir, 0700)
	_ = os.WriteFile(filepath.Join(newDir, "note.txt"), bytes.Repeat([]byte("b"), 1024), 0600)
	_ = os.Chtimes(filepath.Join(newDir, "note.txt"), now.Add(-2*24*time.Hour), now.Add(-2*24*time.Hour))

	// In-flight .upload (10m ago) -> must ALWAYS be protected even when max_age_days=0
	inFlightDir := filepath.Join(attRoot, "att-inflight")
	_ = os.MkdirAll(inFlightDir, 0700)
	_ = os.WriteFile(filepath.Join(inFlightDir, ".upload"), bytes.Repeat([]byte("c"), 512), 0600)
	_ = os.Chtimes(filepath.Join(inFlightDir, ".upload"), now.Add(-10*time.Minute), now.Add(-10*time.Minute))

	// Stale partial .upload (5d ago > 1h grace) -> treated as stale partial
	staleDir := filepath.Join(attRoot, "att-stale")
	_ = os.MkdirAll(staleDir, 0700)
	_ = os.WriteFile(filepath.Join(staleDir, ".upload"), bytes.Repeat([]byte("d"), 256), 0600)
	_ = os.Chtimes(filepath.Join(staleDir, ".upload"), now.Add(-5*24*time.Hour), now.Add(-5*24*time.Hour))

	// Symlink escape decoy inside attachments -> must never be traversed or deleted
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "precious.txt")
	_ = os.WriteFile(outsideFile, []byte("keep-me"), 0600)
	_ = os.Symlink(outsideDir, filepath.Join(attRoot, "evil-link"))

	// OpenCode + other state sizing
	ocDir := filepath.Join(stateDir, "agent-chats", "opencode")
	_ = os.MkdirAll(ocDir, 0700)
	_ = os.WriteFile(filepath.Join(ocDir, "db.bin"), bytes.Repeat([]byte("o"), 3000), 0600)
	_ = os.WriteFile(filepath.Join(stateDir, "relay.json"), []byte(`{"token":"secret"}`), 0600)

	cancelledCtx, cancelInspect := context.WithCancel(context.Background())
	cancelInspect()
	if _, cerr := Inspect(cancelledCtx, stateDir, nil, func() time.Time { return now }); !errors.Is(cerr, context.Canceled) {
		t.Fatalf("expected context.Canceled from Inspect, got %v", cerr)
	}
	status, err := Inspect(context.Background(), stateDir, nil, func() time.Time { return now })
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if status.Attachments.Count != 4 || status.Attachments.InFlightCount != 1 || status.Attachments.StalePartialCount != 1 {
		t.Fatalf("unexpected Attachments stats: %+v", status.Attachments)
	}
	if status.Attachments.Bytes != 2048+1024+512+256 {
		t.Fatalf("unexpected Attachments bytes: %d", status.Attachments.Bytes)
	}
	if status.Attachments.OldestAgeDays != 40 {
		t.Fatalf("OldestAgeDays=%d want 40", status.Attachments.OldestAgeDays)
	}
	if status.OpenCodeBytes != 3000 || status.OtherBytes == 0 {
		t.Fatalf("unexpected opencode/other bytes: %+v", status)
	}
	if wantTotal := status.Attachments.Bytes + status.Checkpoints.Bytes + status.OpenCodeBytes + status.OtherBytes; status.TotalBytes != wantTotal {
		t.Fatalf("TotalBytes=%d want %d", status.TotalBytes, wantTotal)
	}

	// Dry run with 30d threshold should select att-old only (2048B) and protect att-inflight
	dry, err := Cleanup(context.Background(), stateDir, nil, CleanupRequest{
		DryRun:                boolPtr(true),
		AttachmentsMaxAgeDays: intPtr(30),
	}, nil, func() time.Time { return now })
	if err != nil {
		t.Fatalf("DryRun Cleanup: %v", err)
	}
	if !dry.DryRun || dry.AttachmentsRemoved != 1 || dry.AttachmentsBytesFreed != 2048 || dry.AttachmentsSkippedInFlight != 1 {
		t.Fatalf("unexpected dry cleanup report: %+v", dry)
	}
	if _, err := os.Stat(oldDir); err != nil {
		t.Fatalf("dry-run deleted oldDir: %v", err)
	}

	// Apply with max_age_days=0 deletes att-old, att-new, att-stale while protecting att-inflight and outside symlink target.
	applied, err := Cleanup(context.Background(), stateDir, nil, CleanupRequest{
		DryRun:                boolPtr(false),
		AttachmentsMaxAgeDays: intPtr(0),
	}, nil, func() time.Time { return now })
	if err != nil {
		t.Fatalf("Applied Cleanup: %v", err)
	}
	if applied.DryRun || applied.AttachmentsRemoved != 3 || applied.AttachmentsBytesFreed != 2048+1024+256 || applied.AttachmentsSkippedInFlight != 1 || applied.After == nil {
		t.Fatalf("unexpected applied report: %+v", applied)
	}
	if _, err := os.Stat(inFlightDir); err != nil {
		t.Fatalf("in-flight upload was deleted: %v", err)
	}
	if _, err := os.ReadFile(outsideFile); err != nil {
		t.Fatalf("symlink target was touched: %v", err)
	}
	if applied.After.Attachments.Count != 1 || applied.After.Attachments.InFlightCount != 1 {
		t.Fatalf("unexpected after status: %+v", applied.After)
	}

	var buf bytes.Buffer
	FormatStatusText(&buf, *applied.After)
	FormatCleanupText(&buf, applied)
	if strings.Contains(buf.String(), "secret") {
		t.Fatalf("formatted output leaked secret: %s", buf.String())
	}
}

func TestCleanupIntegratesWithCheckpointStoreAndBusyWorkspaces(t *testing.T) {
	if !checkpoint.GitAvailable() {
		t.Skip("git binary not available")
	}
	now := time.Now().UTC().Truncate(time.Second)
	stateDir := filepath.Join(t.TempDir(), "state")
	cpDir := filepath.Join(stateDir, "agent-chats", "checkpoints")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	cpStore, err := checkpoint.OpenGitStore(cpDir)
	if err != nil {
		t.Fatalf("OpenGitStore: %v", err)
	}
	cpStore.AddExcludedDir(stateDir)

	ws := t.TempDir()
	_ = os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n"), 0644)
	if _, err := cpStore.CaptureBefore(context.Background(), execution.TurnEvent{ThreadID: "t1", Runtime: "codex", Workspace: ws, Summary: "init"}); err != nil {
		t.Fatalf("CaptureBefore: %v", err)
	}
	_ = os.WriteFile(filepath.Join(ws, "main.go"), []byte("package main\n// v2\n"), 0644)
	if _, err := cpStore.CaptureAfter(context.Background(), execution.TurnEvent{ThreadID: "t1", Runtime: "codex", Workspace: ws, Summary: "init", Status: "completed"}); err != nil {
		t.Fatalf("CaptureAfter: %v", err)
	}

	orphanDir := filepath.Join(cpDir, "repos", "feedface0011223344556677.git")
	_ = os.MkdirAll(orphanDir, 0700)
	_ = os.WriteFile(filepath.Join(orphanDir, "junk"), bytes.Repeat([]byte("z"), 1024), 0600)
	oldTS := now.Add(-15 * time.Minute)
	_ = os.Chtimes(orphanDir, oldTS, oldTS)

	// Busy workspace skips keep-0 while non-workspace orphan repo is still cleaned.
	rep, err := Cleanup(context.Background(), stateDir, cpStore, CleanupRequest{
		DryRun:                      boolPtr(false),
		PruneOrphanCheckpoints:      true,
		CheckpointsKeepPerWorkspace: intPtr(0),
	}, func(canonWS string) bool {
		return filepath.Base(canonWS) == filepath.Base(ws)
	}, func() time.Time { return now })
	if err != nil {
		t.Fatalf("Cleanup: %v", err)
	}
	if rep.SkippedBusyWorkspaces != 1 || rep.OrphanReposRemoved != 1 || rep.CheckpointsRemoved != 0 || rep.After == nil || rep.After.Checkpoints.CheckpointCount != 2 {
		t.Fatalf("unexpected busy+orphan cleanup report: %+v", rep)
	}
}
