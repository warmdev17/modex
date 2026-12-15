package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/storage"
	"github.com/warmdev/modex/internal/supervisor"
)

const (
	storageStatusTimeout            = 15 * time.Second
	storageCleanupTimeout           = 70 * time.Second
	supervisorStorageStatusTimeout  = 18 * time.Second
	supervisorStorageCleanupTimeout = 76 * time.Second
)

type controlPipeReply struct {
	result json.RawMessage
	err    json.RawMessage
}

// storageControlDispatcher correlates internal child storage RPCs using monotonic
// command IDs inside [supervisor.StorageCommandIDStart..supervisor.StorageCommandIDEnd]
// so timed-out requests never receive late replies from prior calls.
type storageControlDispatcher struct {
	callMu  sync.Mutex
	replyMu sync.Mutex
	nextID  int
	pending map[int]chan controlPipeReply
}

func newStorageControlDispatcher() *storageControlDispatcher {
	return &storageControlDispatcher{
		nextID:  supervisor.StorageCommandIDStart,
		pending: make(map[int]chan controlPipeReply),
	}
}

func (d *storageControlDispatcher) call(
	ctx context.Context,
	writeLine func([]byte) error,
	method string,
	params any,
	timeout time.Duration,
) (json.RawMessage, error) {
	if d == nil {
		return nil, errors.New("storage dispatcher unavailable")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	d.callMu.Lock()
	defer d.callMu.Unlock()

	window := supervisor.StorageCommandIDEnd - supervisor.StorageCommandIDStart + 1
	ch := make(chan controlPipeReply, 1)

	d.replyMu.Lock()
	cmdID := 0
	for i := 0; i < window; i++ {
		candidate := d.nextID
		d.nextID++
		if d.nextID > supervisor.StorageCommandIDEnd {
			d.nextID = supervisor.StorageCommandIDStart
		}
		if _, exists := d.pending[candidate]; !exists {
			cmdID = candidate
			d.pending[cmdID] = ch
			break
		}
	}
	d.replyMu.Unlock()
	if cmdID == 0 {
		return nil, errors.New("storage request queue is full")
	}
	defer func() {
		d.replyMu.Lock()
		delete(d.pending, cmdID)
		d.replyMu.Unlock()
	}()

	reqBytes, err := json.Marshal(struct {
		ID     int    `json:"id"`
		Method string `json:"method"`
		Params any    `json:"params,omitempty"`
	}{ID: cmdID, Method: method, Params: params})
	if err != nil {
		return nil, err
	}
	if err := writeLine(reqBytes); err != nil {
		return nil, err
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case rep := <-ch:
		if len(rep.err) > 0 {
			var errObj struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(rep.err, &errObj) == nil && errObj.Message != "" {
				return nil, errors.New(errObj.Message)
			}
			return nil, errors.New("supervisor control request failed")
		}
		return rep.result, nil
	case <-timer.C:
		return nil, errors.New("storage request timed out")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (d *storageControlDispatcher) dispatch(id int, rep controlPipeReply) bool {
	if d == nil {
		return false
	}
	d.replyMu.Lock()
	ch := d.pending[id]
	d.replyMu.Unlock()
	if ch == nil {
		return false
	}
	select {
	case ch <- rep:
		return true
	default:
		return false
	}
}

// storageGate serializes storage inspection/cleanup with context cancellation so
// timed-out queued calls never begin late.
type storageGate chan struct{}

func newStorageGate() storageGate {
	return make(chan struct{}, 1)
}

func (g storageGate) acquire(ctx context.Context) (func(), error) {
	if g == nil {
		return func() {}, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case g <- struct{}{}:
		return func() { <-g }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func resolveSupervisorStateDirForStorage(agentStateDir string) string {
	if hostDir := strings.TrimSpace(os.Getenv("MODEX_HOST_STATE_DIR")); hostDir != "" {
		return filepath.Clean(hostDir)
	}
	clean := filepath.Clean(strings.TrimSpace(agentStateDir))
	if clean == "" || clean == "." {
		return ""
	}
	if filepath.Base(clean) == "agent-chats" {
		return filepath.Dir(clean)
	}
	return clean
}

func newStorageBusyChecker(coord *execution.Coordinator, ao *accountsOrchestratorHost) func(string) bool {
	if coord == nil && ao == nil {
		return nil
	}
	return func(canonWS string) bool {
		if strings.TrimSpace(canonWS) == "" {
			return false
		}
		if coord != nil {
			if _, active := coord.ActiveInWorkspace(canonWS); active {
				return true
			}
		}
		if ao != nil && ao.HasActiveRunInWorkspace(canonWS) {
			return true
		}
		return false
	}
}

func handleStorageCommand(
	ctx context.Context,
	supervisorStateDir string,
	cpStore *checkpoint.GitStore,
	busyFn func(string) bool,
	gate storageGate,
	cmd bridge.Command,
) (any, error) {
	stateDir := strings.TrimSpace(supervisorStateDir)
	if stateDir == "" {
		return nil, errors.New("host state directory is unavailable")
	}

	switch cmd.Method {
	case "storage/status":
		trimmed := bytes.TrimSpace(cmd.Params)
		if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
			var obj map[string]json.RawMessage
			if json.Unmarshal(trimmed, &obj) != nil || obj == nil {
				return nil, errors.New("params must be an object")
			}
			if len(obj) > 0 {
				return nil, errors.New("unknown parameter")
			}
		}
		opCtx, cancel := context.WithTimeout(ctx, storageStatusTimeout)
		defer cancel()
		release, err := gate.acquire(opCtx)
		if err != nil {
			return nil, err
		}
		defer release()
		return storage.Inspect(opCtx, stateDir, cpStore, nil)

	case "storage/cleanup":
		req, err := storage.DecodeCleanupRequestJSON(cmd.Params)
		if err != nil {
			return nil, err
		}
		opCtx, cancel := context.WithTimeout(ctx, storageCleanupTimeout)
		defer cancel()
		release, err := gate.acquire(opCtx)
		if err != nil {
			return nil, err
		}
		defer release()
		return storage.Cleanup(opCtx, stateDir, cpStore, req, busyFn, nil)

	default:
		return nil, errors.New("unsupported storage command")
	}
}
