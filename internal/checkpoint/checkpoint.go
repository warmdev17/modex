package checkpoint

import (
	"context"
	"time"

	"github.com/warmdev/modex/internal/execution"
)

// Checkpoint identifies a workspace snapshot captured around an agent turn.
type Checkpoint struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id,omitempty"`
	ThreadID       string    `json:"thread_id,omitempty"`
	TurnID         string    `json:"turn_id,omitempty"`
	Runtime        string    `json:"runtime,omitempty"`
	Workspace      string    `json:"workspace,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
	Summary        string    `json:"summary,omitempty"`
	Ref            string    `json:"ref,omitempty"`
}

// Store is the host-owned, agent-neutral Checkpoint/Undo persistence interface.
type Store interface {
	CaptureBefore(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error)
	CaptureAfter(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error)
	List(ctx context.Context, conversationID string) ([]Checkpoint, error)
	Restore(ctx context.Context, conversationID, checkpointID string) error
}

// NoopStore disables snapshotting while keeping TurnHooks wired cleanly.
type NoopStore struct{}

func (NoopStore) CaptureBefore(context.Context, execution.TurnEvent) (Checkpoint, error) {
	return Checkpoint{}, nil
}
func (NoopStore) CaptureAfter(context.Context, execution.TurnEvent) (Checkpoint, error) {
	return Checkpoint{}, nil
}
func (NoopStore) List(context.Context, string) ([]Checkpoint, error) { return nil, nil }
func (NoopStore) Restore(context.Context, string, string) error      { return nil }

type hookAdapter struct {
	store Store
}

// ExecutionHooks adapts a checkpoint.Store into execution.TurnHooks.
func ExecutionHooks(store Store) execution.TurnHooks {
	if store == nil {
		return execution.NoopHooks{}
	}
	return hookAdapter{store: store}
}

func (h hookAdapter) BeforeTurnStart(ctx context.Context, ev execution.TurnEvent) error {
	_, err := h.store.CaptureBefore(ctx, ev)
	return err
}

func (h hookAdapter) AfterTurnComplete(ctx context.Context, ev execution.TurnEvent) {
	_, _ = h.store.CaptureAfter(ctx, ev)
}
