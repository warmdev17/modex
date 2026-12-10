package checkpoint

import (
	"context"
	"errors"
	"testing"

	"github.com/warmdev/modex/internal/execution"
)

type stubStore struct {
	before    []execution.TurnEvent
	after     []execution.TurnEvent
	beforeErr error
	afterID   string
}

func (s *stubStore) CaptureBefore(_ context.Context, ev execution.TurnEvent) (Checkpoint, error) {
	s.before = append(s.before, ev)
	if s.beforeErr != nil {
		return Checkpoint{}, s.beforeErr
	}
	return Checkpoint{ID: "chk_1_abcd", TurnID: ev.TurnID, Workspace: ev.Workspace, Kind: KindInitial}, nil
}
func (s *stubStore) CaptureAfter(_ context.Context, ev execution.TurnEvent) (Checkpoint, error) {
	s.after = append(s.after, ev)
	id := s.afterID
	if id == "" {
		id = "chk_2_ef01"
	}
	if id == "-" {
		return Checkpoint{}, nil
	}
	return Checkpoint{ID: id, TurnID: ev.TurnID, Workspace: ev.Workspace, Kind: KindAfterTurn}, nil
}
func (s *stubStore) List(_ context.Context, _, _, _ string, _ int) ([]Checkpoint, error) {
	return nil, nil
}
func (s *stubStore) PreviewRestore(_ context.Context, _, _, _ string) (RestorePreview, error) {
	return RestorePreview{}, nil
}
func (s *stubStore) Restore(_ context.Context, _, _, _ string) (RestoreResult, error) {
	return RestoreResult{}, nil
}

func TestExecutionHooksForwardsLifecycleAndSwallowsCaptureErrors(t *testing.T) {
	st := &stubStore{}
	var captured []Checkpoint
	hooks := ExecutionHooksWithCallback(st, func(cp Checkpoint) { captured = append(captured, cp) })
	ev := execution.TurnEvent{ThreadID: "oc:1", Runtime: "opencode", TurnID: "u1", Workspace: "/work", Summary: "fix tests", Status: "completed"}
	if err := hooks.BeforeTurnStart(context.Background(), ev); err != nil {
		t.Fatalf("BeforeTurnStart failed: %v", err)
	}
	hooks.AfterTurnComplete(context.Background(), ev)
	if len(st.before) != 1 || len(st.after) != 1 || st.after[0].Workspace != "/work" {
		t.Fatalf("expected before/after checkpoint capture, got before=%d after=%d", len(st.before), len(st.after))
	}
	if len(captured) != 2 || captured[0].ID != "chk_1_abcd" || captured[1].ID != "chk_2_ef01" {
		t.Fatalf("expected onCaptured callback for both initial and after_turn, got %+v", captured)
	}

	// Best-effort policy: store error must NOT block turn/start or trigger callback,
	// and empty CaptureAfter (no-op turn) must not emit callback.
	st.beforeErr = errors.New("disk full")
	st.afterID = "-"
	if err := hooks.BeforeTurnStart(context.Background(), ev); err != nil {
		t.Fatalf("expected best-effort BeforeTurnStart to swallow capture error, got %v", err)
	}
	hooks.AfterTurnComplete(context.Background(), ev)
	if len(captured) != 2 {
		t.Fatalf("failed/empty capture must not emit callback, got %d", len(captured))
	}

	noop := ExecutionHooks(NoopStore{})
	if err := noop.BeforeTurnStart(context.Background(), ev); err != nil {
		t.Fatalf("NoopStore failed: %v", err)
	}
}
