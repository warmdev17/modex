package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/storage"
	"github.com/warmdev/modex/internal/supervisor"
)

type cleanupDeps struct {
	UserHomeDir    func() (string, error)
	InspectService func(home string) (string, service.RegistrationInfo, error)
	ReadEndpoint   func(stateDir string) (supervisor.Endpoint, error)
	ControlHello   func(ep supervisor.Endpoint, hello supervisor.Hello, timeout time.Duration) (map[string]any, error)
	AcquireLock    func(dir string) (func(), error)
	Now            func() time.Time
}

func (d cleanupDeps) withDefaults() cleanupDeps {
	if d.UserHomeDir == nil {
		d.UserHomeDir = os.UserHomeDir
	}
	if d.InspectService == nil {
		d.InspectService = service.InspectRegistration
	}
	if d.ReadEndpoint == nil {
		d.ReadEndpoint = supervisor.ReadEndpoint
	}
	if d.ControlHello == nil {
		d.ControlHello = supervisor.ControlHello
	}
	if d.AcquireLock == nil {
		d.AcquireLock = hoststate.Acquire
	}
	if d.Now == nil {
		d.Now = time.Now
	}
	return d
}

func resolveCleanupStateDir(flagStateDir string, deps cleanupDeps) (string, error) {
	if raw := strings.TrimSpace(flagStateDir); raw != "" {
		abs, err := filepath.Abs(raw)
		if err != nil {
			return "", err
		}
		return filepath.Clean(abs), nil
	}
	home, err := deps.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("cannot resolve user home directory; pass --state-dir")
	}
	if _, reg, regErr := deps.InspectService(home); regErr == nil && strings.TrimSpace(reg.State) != "" {
		return filepath.Clean(strings.TrimSpace(reg.State)), nil
	}
	return filepath.Join(home, ".local", "state", "modex-phone"), nil
}

func isOfflineControlDialError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	var opErr *net.OpError
	if errors.As(err, &opErr) && opErr.Op == "dial" {
		return true
	}
	lower := strings.ToLower(err.Error())
	return strings.Contains(lower, "connection refused") || strings.Contains(lower, "actively refused")
}

func mapCleanupSupervisorError(err error) error {
	if err == nil {
		return nil
	}
	msg := err.Error()
	if msg == "supervisor storage is unsupported" ||
		msg == "supervisor instance changed; do not reuse cursor" ||
		msg == "another client is attached" {
		return errors.New("running modex-host does not support live storage cleanup yet; run 'modex service reload' and retry")
	}
	return err
}

func decodeControlReport[T any](reply map[string]any) (T, error) {
	var zero T
	if len(reply) == 0 {
		return zero, errors.New("invalid supervisor storage reply: empty payload")
	}
	if _, hasType := reply["type"]; hasType {
		return zero, errors.New("running modex-host does not support live storage cleanup yet; run 'modex service reload' and retry")
	}
	if _, hasReady := reply["ready"]; hasReady {
		return zero, errors.New("running modex-host does not support live storage cleanup yet; run 'modex service reload' and retry")
	}
	if _, hasCursor := reply["cursor"]; hasCursor {
		return zero, errors.New("running modex-host does not support live storage cleanup yet; run 'modex service reload' and retry")
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return zero, err
	}
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		return zero, fmt.Errorf("invalid supervisor storage reply: %w", err)
	}
	return out, nil
}

func decodeStatusControlReport(reply map[string]any) (storage.StatusReport, error) {
	rep, err := decodeControlReport[storage.StatusReport](reply)
	if err != nil {
		return storage.StatusReport{}, err
	}
	if strings.TrimSpace(rep.StateDir) == "" {
		return storage.StatusReport{}, errors.New("invalid supervisor storage status reply: missing state_dir")
	}
	return rep, nil
}

func decodeCleanupControlReport(reply map[string]any) (storage.CleanupReport, error) {
	dryRunRaw, ok := reply["dry_run"]
	if !ok {
		// Reject handshake frames first with the clear reload error if it was a stream hello frame.
		if _, err := decodeControlReport[storage.CleanupReport](reply); err != nil {
			return storage.CleanupReport{}, err
		}
		return storage.CleanupReport{}, errors.New("invalid supervisor storage cleanup reply: missing dry_run")
	}
	if _, isBool := dryRunRaw.(bool); !isBool {
		return storage.CleanupReport{}, errors.New("invalid supervisor storage cleanup reply: dry_run must be a boolean")
	}
	return decodeControlReport[storage.CleanupReport](reply)
}

func writeJSONIndented(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func openOptionalOfflineCheckpoints(stateDir string) (*checkpoint.GitStore, error) {
	cpDir := filepath.Join(stateDir, "agent-chats", "checkpoints")
	info, err := os.Lstat(cpDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || !checkpoint.GitAvailable() {
		return nil, nil
	}
	store, err := checkpoint.OpenGitStore(cpDir)
	if err != nil {
		return nil, err
	}
	store.AddExcludedDir(stateDir)
	store.AddExcludedDir(filepath.Join(stateDir, "agent-chats"))
	return store, nil
}

func runCleanupWithDeps(args []string, out io.Writer, rawDeps cleanupDeps) error {
	deps := rawDeps.withDefaults()
	if out == nil {
		out = os.Stdout
	}
	f := flag.NewFlagSet("modex cleanup", flag.ContinueOnError)
	f.SetOutput(out)
	stateDirFlag := f.String("state-dir", "", "Override host supervisor state directory")
	statusOnly := f.Bool("status", false, "Show host storage usage without planning or applying cleanup")
	apply := f.Bool("apply", false, "Delete matching expired attachments and orphan checkpoints (default: dry-run preview)")
	jsonOut := f.Bool("json", false, "Emit JSON report")
	attDays := f.Int("attachments-days", 30, "Prune attachments older than N days (0=all completed, -1=skip)")
	pruneOrphans := f.Bool("prune-orphans", true, "Prune orphan shadow Git repos and deleted workspace checkpoints")
	cpDays := f.Int("checkpoints-days", -1, "Prune checkpoints older than N days (-1=skip)")
	cpKeep := f.Int("checkpoints-keep", -1, "Retain newest N checkpoints per workspace (-1=skip)")
	runGC := f.Bool("gc", true, "Run git gc --prune=now on pruned shadow Git repos")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional arguments; use modex cleanup --help")
	}

	stateDir, err := resolveCleanupStateDir(*stateDirFlag, deps)
	if err != nil {
		return err
	}

	dryRun := !*apply
	req := storage.CleanupRequest{
		DryRun:                      &dryRun,
		AttachmentsMaxAgeDays:       attDays,
		PruneOrphanCheckpoints:      *pruneOrphans,
		CheckpointsMaxAgeDays:       cpDays,
		CheckpointsKeepPerWorkspace: cpKeep,
		RunCheckpointGC:             *runGC,
	}
	if !*statusOnly {
		if _, err := req.Normalize(); err != nil {
			return err
		}
	}

	// 1. Try live running supervisor first so busy workspaces stay protected and locking never races.
	ep, readErr := deps.ReadEndpoint(stateDir)
	if readErr == nil {
		controlInstance := ep.Instance + ":storage-control"
		if *statusOnly {
			reply, callErr := deps.ControlHello(ep, supervisor.Hello{
				Instance:      controlInstance,
				StorageStatus: true,
			}, 22*time.Second)
			if callErr == nil {
				rep, derr := decodeStatusControlReport(reply)
				if derr != nil {
					return derr
				}
				if *jsonOut {
					return writeJSONIndented(out, rep)
				}
				storage.FormatStatusText(out, rep)
				return nil
			}
			if !isOfflineControlDialError(callErr) {
				return mapCleanupSupervisorError(callErr)
			}
		} else {
			rawReq, merr := json.Marshal(req)
			if merr != nil {
				return merr
			}
			reply, callErr := deps.ControlHello(ep, supervisor.Hello{
				Instance:       controlInstance,
				StorageCleanup: json.RawMessage(bytes.TrimSpace(rawReq)),
			}, 85*time.Second)
			if callErr == nil {
				rep, derr := decodeCleanupControlReport(reply)
				if derr != nil {
					return derr
				}
				if *jsonOut {
					return writeJSONIndented(out, rep)
				}
				storage.FormatCleanupText(out, rep)
				return nil
			}
			if !isOfflineControlDialError(callErr) {
				return mapCleanupSupervisorError(callErr)
			}
		}
	} else if !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}

	// 2. Offline fallback: avoid creating nonexistent state directories on status/dry-run.
	if _, statErr := os.Lstat(stateDir); os.IsNotExist(statErr) {
		if *statusOnly {
			rep, err := storage.Inspect(context.Background(), stateDir, nil, deps.Now)
			if err != nil {
				return err
			}
			if *jsonOut {
				return writeJSONIndented(out, rep)
			}
			storage.FormatStatusText(out, rep)
			return nil
		}
		rep, err := storage.Cleanup(context.Background(), stateDir, nil, req, nil, deps.Now)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSONIndented(out, rep)
		}
		storage.FormatCleanupText(out, rep)
		return nil
	}

	// Fail closed unless exclusive owner.lock can be acquired.
	release, lockErr := deps.AcquireLock(stateDir)
	if lockErr != nil {
		return fmt.Errorf("state directory is locked by another modex-host process; reload or stop the service before offline cleanup: %w", lockErr)
	}
	defer release()

	cpStore, cpErr := openOptionalOfflineCheckpoints(stateDir)
	if cpErr != nil {
		return cpErr
	}

	if *statusOnly {
		rep, err := storage.Inspect(context.Background(), stateDir, cpStore, deps.Now)
		if err != nil {
			return err
		}
		if *jsonOut {
			return writeJSONIndented(out, rep)
		}
		storage.FormatStatusText(out, rep)
		return nil
	}

	rep, err := storage.Cleanup(context.Background(), stateDir, cpStore, req, nil, deps.Now)
	if err != nil {
		return err
	}
	if *jsonOut {
		return writeJSONIndented(out, rep)
	}
	storage.FormatCleanupText(out, rep)
	return nil
}

func runCleanup(args []string, out io.Writer) error {
	return runCleanupWithDeps(args, out, cleanupDeps{})
}
