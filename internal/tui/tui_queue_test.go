package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/supervisor"
)

func TestTUIQueueSlashLifecycleCapAndSafeAutoDispatch(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "tui.json")
	m := NewModel(context.Background(), Options{ConfigPath: cfgPath, StateDir: t.TempDir()})
	m.threadID = ""
	if _, _ = m.handleQueueSlash("hello"); m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast with empty threadID, got tone=%q toast=%q", m.toastToneOverride, m.toast)
	}
	m.threadID = "cx:q1"
	m.activeOrchRunID = "orch-1"
	if _, _ = m.handleQueueSlash("hello"); m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast inside orchestrator run, got tone=%q toast=%q", m.toastToneOverride, m.toast)
	}
	m.activeOrchRunID = ""

	// Enqueue up to maxTUIFollowUpQueue (10) and reject #11.
	for i := 1; i <= maxTUIFollowUpQueue; i++ {
		submitComposerLine(m, fmt.Sprintf("/queue add step %d", i))
	}
	if _, _ = m.handleQueueSlash("overflow"); m.toastToneOverride != toastToneError || !strings.Contains(m.toast, "full") {
		t.Fatalf("expected queue-full error toast on #11, got tone=%q toast=%q", m.toastToneOverride, m.toast)
	}
	if summary := m.followUpQueueSummary("cx:q1"); !strings.Contains(summary, "Queue (10, armed)") {
		t.Fatalf("unexpected queue summary: %s", summary)
	}

	// Pause, resume, clear.
	submitComposerLine(m, "/queue pause")
	if !strings.Contains(m.followUpQueueSummary("cx:q1"), "paused") {
		t.Fatalf("expected paused state, got %s", m.followUpQueueSummary("cx:q1"))
	}
	submitComposerLine(m, "/queue resume")
	if !strings.Contains(m.followUpQueueSummary("cx:q1"), "armed") {
		t.Fatalf("expected armed state after resume, got %s", m.followUpQueueSummary("cx:q1"))
	}
	submitComposerLine(m, "/queue clear")
	if got := m.followUpQueueSummary("cx:q1"); got != "Queue is empty" {
		t.Fatalf("expected empty queue after clear, got %s", got)
	}

	// Failed turn pauses queue instead of auto-dispatching.
	submitComposerLine(m, "/queue after fail")
	m.activeTurn = "turn-1"
	cmd := m.handleHubEvent(supervisor.HubEvent{
		Seq:    1,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cx:q1","turn":{"id":"turn-1","status":"failed"}}`),
	})
	if cmd != nil {
		t.Fatalf("expected no auto-dispatch command on failed turn, got %v", cmd)
	}
	if !strings.Contains(m.followUpQueueSummary("cx:q1"), "paused") {
		t.Fatalf("expected queue paused on failed turn, got %s", m.followUpQueueSummary("cx:q1"))
	}

	// Completed turn with active runnable queue auto-dispatches head cleanly.
	submitComposerLine(m, "/queue resume")
	m.activeTurn = "turn-2"
	cmd = m.handleHubEvent(supervisor.HubEvent{
		Seq:    2,
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cx:q1","turn":{"id":"turn-2","status":"completed"}}`),
	})
	if cmd == nil {
		t.Fatal("expected auto-dispatch command after completed turn")
	}
	if !m.pendingTurn || m.followUpQueueSummary("cx:q1") != "Queue is empty" {
		t.Fatalf("expected head dequeued and pendingTurn=true, got pending=%v summary=%s", m.pendingTurn, m.followUpQueueSummary("cx:q1"))
	}
}
