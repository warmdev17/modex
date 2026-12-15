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
)

const (
	storageStatusTimeout  = 15 * time.Second
	storageCleanupTimeout = 75 * time.Second
)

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
	storageMu *sync.Mutex,
	cmd bridge.Command,
) (any, error) {
	if storageMu != nil {
		storageMu.Lock()
		defer storageMu.Unlock()
	}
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
		_, cancel := context.WithTimeout(ctx, storageStatusTimeout)
		defer cancel()
		return storage.Inspect(stateDir, cpStore, nil)

	case "storage/cleanup":
		req, err := storage.DecodeCleanupRequestJSON(cmd.Params)
		if err != nil {
			return nil, err
		}
		opCtx, cancel := context.WithTimeout(ctx, storageCleanupTimeout)
		defer cancel()
		return storage.Cleanup(opCtx, stateDir, cpStore, req, busyFn, nil)

	default:
		return nil, errors.New("unsupported storage command")
	}
}
