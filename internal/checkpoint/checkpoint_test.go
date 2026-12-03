package checkpoint

import (
	"context"
	"testing"

	"github.com/warmdev/modex/internal/execution"
)

type stubStore struct {
	before []execution.TurnEvent
	after  []execution.TurnEvent
}

func (s *stubStore) CaptureBefore(_ context.Context, ev execution.TurnEvent) (Checkpoint, error) {
	s.before = append(s.before, ev)
	return Checkpoint{ID: "cp-1", TurnID: ev.TurnID, Workspace: ev.Workspace}, nil
}
func (s *stubStore) CaptureAfter(_ context.Context, ev execution.TurnEvent) (Checkpoint, error) {
	s.after = append(s.after, ev)
	return Checkpoint{ID: "cp-2", TurnID: ev.TurnID, Workspace: ev.Workspace}, nil
}
func (s *stubStore) List(_ context.Context, _ string) ([]Checkpoint, error) { return nil, nil }
func (s *stubStore) Restore(_ context.Context, _, _ string) error           { return nil }

func TestExecutionHooksForwardsLifecycleToCheckpointStore(t *testing.T) {
	st := &stubStore{}
	hooks := ExecutionHooks(st)
	ev := execution.TurnEvent{ThreadID: "oc:1", Runtime: "opencode", TurnID: "u1", Workspace: "/work", Status: "completed"}
	if err := hooks.BeforeTurnStart(context.Background(), ev); err != nil {
		t.Fatalf("BeforeTurnStart failed: %v", err)
	}
	hooks.AfterTurnComplete(context.Background(), ev)
	if len(st.before) != 1 || len(st.after) != 1 || st.after[0].Workspace != "/work" {
		t.Fatalf("expected before/after checkpoint capture, got before=%d after=%d", len(st.before), len(st.after))
	}
	noop := ExecutionHooks(NoopStore{})
	if err := noop.BeforeTurnStart(context.Background(), ev); err != nil {
		t.Fatalf("NoopStore failed: %v", err)
	}
}
