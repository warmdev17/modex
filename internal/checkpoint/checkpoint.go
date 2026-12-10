package checkpoint

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/execution"
)

const (
	KindInitial    = "initial"
	KindBeforeTurn = "before_turn"
	KindAfterTurn  = "after_turn"
	KindPreRestore = "pre_restore"

	MaxFileBytes               = 10 * 1024 * 1024
	MaxCheckpointsPerWorkspace = 50
	MaxPreviewPaths            = 100
	CaptureTimeout             = 8 * time.Second
)

var (
	ErrWorkspaceBusy       = errors.New("workspace_busy: wait for the active turn in this workspace to finish before restoring")
	ErrStandaloneWorkspace = errors.New("standalone_workspace: checkpoints are only available in project workspaces")
	ErrCheckpointNotFound  = errors.New("checkpoint not found")
	ErrLargeFileConflict   = errors.New("large_file_conflict: cannot safely overwrite file exceeding 10 MiB without backup")
	ErrInvalidCheckpointID = errors.New("invalid checkpoint_id")
)

// Checkpoint identifies a workspace snapshot captured around an agent turn or restore.
type Checkpoint struct {
	ID                string    `json:"id"`
	ConversationID    string    `json:"conversation_id,omitempty"`
	ThreadID          string    `json:"thread_id,omitempty"`
	TurnID            string    `json:"turn_id,omitempty"`
	Runtime           string    `json:"runtime,omitempty"`
	Workspace         string    `json:"workspace,omitempty"`
	Kind              string    `json:"kind,omitempty"`
	CreatedAt         time.Time `json:"created_at"`
	Summary           string    `json:"summary,omitempty"`
	Ref               string    `json:"ref,omitempty"`
	TreeOID           string    `json:"tree_oid,omitempty"`
	SkippedLargeFiles int       `json:"skipped_large_files,omitempty"`
}

// DiffEntry describes one workspace path that Restore would add, modify, or delete.
type DiffEntry struct {
	Path   string `json:"path"`
	Status string `json:"status"` // "added" | "modified" | "deleted"
}

// RestorePreview describes the exact disk impact of restoring a checkpoint.
type RestorePreview struct {
	CheckpointID  string      `json:"checkpoint_id"`
	FilesAdded    int         `json:"files_added"`
	FilesModified int         `json:"files_modified"`
	FilesDeleted  int         `json:"files_deleted"`
	Paths         []DiffEntry `json:"paths"`
	Truncated     bool        `json:"truncated,omitempty"`
	ConflictPath  string      `json:"conflict_path,omitempty"`
	Busy          bool        `json:"busy,omitempty"`
	BusyReason    string      `json:"busy_reason,omitempty"`
}

// RestoreResult reports the applied restore and optional pre-restore safety backup.
type RestoreResult struct {
	RestoredID       string      `json:"restored_id"`
	SafetyCheckpoint *Checkpoint `json:"safety_checkpoint,omitempty"`
	UndoCheckpointID string      `json:"undo_checkpoint_id,omitempty"`
	FilesAdded       int         `json:"files_added"`
	FilesModified    int         `json:"files_modified"`
	FilesDeleted     int         `json:"files_deleted"`
}

// Store is the host-owned, agent-neutral Checkpoint/Undo persistence interface.
type Store interface {
	CaptureBefore(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error)
	CaptureAfter(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error)
	List(ctx context.Context, threadID, conversationID, workspace string, limit int) ([]Checkpoint, error)
	PreviewRestore(ctx context.Context, threadID, conversationID, checkpointID string) (RestorePreview, error)
	Restore(ctx context.Context, threadID, conversationID, checkpointID string) (RestoreResult, error)
}

// NoopStore disables snapshotting while keeping TurnHooks wired cleanly.
type NoopStore struct{}

func (NoopStore) CaptureBefore(context.Context, execution.TurnEvent) (Checkpoint, error) {
	return Checkpoint{}, nil
}
func (NoopStore) CaptureAfter(context.Context, execution.TurnEvent) (Checkpoint, error) {
	return Checkpoint{}, nil
}
func (NoopStore) List(context.Context, string, string, string, int) ([]Checkpoint, error) {
	return nil, nil
}
func (NoopStore) PreviewRestore(context.Context, string, string, string) (RestorePreview, error) {
	return RestorePreview{}, ErrCheckpointNotFound
}
func (NoopStore) Restore(context.Context, string, string, string) (RestoreResult, error) {
	return RestoreResult{}, ErrCheckpointNotFound
}

type hookAdapter struct {
	store      Store
	onCaptured func(Checkpoint)
}

// ExecutionHooks adapts a checkpoint.Store into best-effort execution.TurnHooks.
func ExecutionHooks(store Store) execution.TurnHooks {
	return ExecutionHooksWithCallback(store, nil)
}

// ExecutionHooksWithCallback adapts a checkpoint.Store into execution.TurnHooks
// and invokes onCaptured whenever a real checkpoint is persisted.
// Capture failures and timeouts are swallowed so turn/start is never blocked.
func ExecutionHooksWithCallback(store Store, onCaptured func(Checkpoint)) execution.TurnHooks {
	if store == nil {
		return execution.NoopHooks{}
	}
	return hookAdapter{store: store, onCaptured: onCaptured}
}

func (h hookAdapter) BeforeTurnStart(ctx context.Context, ev execution.TurnEvent) error {
	captureCtx, cancel := context.WithTimeout(ctx, CaptureTimeout)
	defer cancel()
	cp, err := h.store.CaptureBefore(captureCtx, ev)
	if err == nil && cp.ID != "" && h.onCaptured != nil {
		h.onCaptured(cp)
	}
	// Best-effort by design: never fail or stall user turns if snapshotting cannot run.
	return nil
}

func (h hookAdapter) AfterTurnComplete(ctx context.Context, ev execution.TurnEvent) {
	captureCtx, cancel := context.WithTimeout(ctx, CaptureTimeout)
	defer cancel()
	cp, err := h.store.CaptureAfter(captureCtx, ev)
	if err == nil && cp.ID != "" && h.onCaptured != nil {
		h.onCaptured(cp)
	}
}

func (h hookAdapter) CancelBeforeStart(ev execution.TurnEvent) {
	if canceller, ok := h.store.(interface{ DiscardPending(execution.TurnEvent) }); ok && canceller != nil {
		canceller.DiscardPending(ev)
	}
}

// PromptSnippet sanitizes user prompt text into a single-line summary capped at 120 runes.
func PromptSnippet(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var b strings.Builder
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			b.WriteString(line)
			break
		}
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(out) <= 120 {
		return out
	}
	runes := []rune(out)
	return strings.TrimSpace(string(runes[:119])) + "…"
}
