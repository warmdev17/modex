package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/service"
	"github.com/warmdev/modex/internal/storage"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestCleanupOfflineStatusDryRunApplyAndJSON(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "modex-phone")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	attDir := filepath.Join(stateDir, "attachments", "old-1")
	if err := os.MkdirAll(attDir, 0700); err != nil {
		t.Fatal(err)
	}
	oldFile := filepath.Join(attDir, "pic.png")
	if err := os.WriteFile(oldFile, bytes.Repeat([]byte("a"), 2048), 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	oldTS := now.Add(-45 * 24 * time.Hour)
	_ = os.Chtimes(oldFile, oldTS, oldTS)

	// No endpoint.json and valid offline state -> --status succeeds without deleting anything.
	var out bytes.Buffer
	deps := cleanupDeps{
		UserHomeDir:    func() (string, error) { return t.TempDir(), nil },
		InspectService: func(string) (string, service.RegistrationInfo, error) { return "", service.RegistrationInfo{}, os.ErrNotExist },
		Now:            func() time.Time { return now },
	}
	if err := runCleanupWithDeps([]string{"--state-dir", stateDir, "--status"}, &out, deps); err != nil {
		t.Fatalf("--status failed: %v", err)
	}
	if !strings.Contains(out.String(), "Modex host storage") || !strings.Contains(out.String(), "2.0 KB") {
		t.Fatalf("unexpected status output:\n%s", out.String())
	}

	// Default invocation (no --apply) performs dry-run preview and keeps oldFile intact.
	out.Reset()
	if err := runCleanupWithDeps([]string{"--state-dir", stateDir}, &out, deps); err != nil {
		t.Fatalf("dry-run failed: %v", err)
	}
	if !strings.Contains(out.String(), "Dry run") || !strings.Contains(out.String(), "1 removed") {
		t.Fatalf("unexpected dry-run output:\n%s", out.String())
	}
	if _, err := os.Stat(oldFile); err != nil {
		t.Fatalf("dry-run removed file unexpectedly: %v", err)
	}

	// --apply --json executes deletion and returns structured JSON.
	out.Reset()
	if err := runCleanupWithDeps([]string{"--state-dir", stateDir, "--apply", "--json"}, &out, deps); err != nil {
		t.Fatalf("--apply --json failed: %v", err)
	}
	var rep storage.CleanupReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("decode JSON output: %v\n%s", err, out.String())
	}
	if rep.DryRun || rep.AttachmentsRemoved != 1 || rep.AttachmentsBytesFreed != 2048 || rep.After == nil || rep.After.Attachments.Count != 0 {
		t.Fatalf("unexpected cleanup JSON report: %+v", rep)
	}
	if _, err := os.Stat(attDir); !os.IsNotExist(err) {
		t.Fatalf("expected attachment dir deleted, err=%v", err)
	}
}

func TestCleanupFailsClosedWhenLockedOffline(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "modex-phone")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	release, err := hoststate.Acquire(stateDir)
	if err != nil {
		t.Fatalf("Acquire: %v", err)
	}
	defer release()

	var out bytes.Buffer
	err = runCleanupWithDeps([]string{"--state-dir", stateDir, "--apply"}, &out, cleanupDeps{})
	if err == nil || !strings.Contains(err.Error(), "locked") {
		t.Fatalf("expected lock conflict error, got %v", err)
	}
}

func TestCleanupLiveSupervisorRPCAndUnsupportedFailClosed(t *testing.T) {
	stateDir := filepath.Join(t.TempDir(), "modex-phone")
	if err := os.MkdirAll(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	// Fake valid endpoint via injected deps so offline fallback is never triggered.
	ep := supervisor.Endpoint{Address: "127.0.0.1:41234", Token: "tok", Instance: "inst-1"}
	var gotHello supervisor.Hello

	var out bytes.Buffer
	err := runCleanupWithDeps([]string{"--state-dir", stateDir, "--apply"}, &out, cleanupDeps{
		ReadEndpoint: func(string) (supervisor.Endpoint, error) { return ep, nil },
		ControlHello: func(_ supervisor.Endpoint, hello supervisor.Hello, _ time.Duration) (map[string]any, error) {
			gotHello = hello
			return map[string]any{
				"dry_run":                false,
				"attachments_removed":    2,
				"attachments_bytes_freed": 4096,
				"total_bytes_freed":      4096,
			}, nil
		},
		AcquireLock: func(string) (func(), error) {
			t.Fatal("AcquireLock must not run when live supervisor succeeded")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("live supervisor cleanup failed: %v", err)
	}
	if len(gotHello.StorageCleanup) == 0 || gotHello.Instance == "" || gotHello.Instance == ep.Instance || !strings.Contains(out.String(), "2 removed") {
		t.Fatalf("unexpected hello/output: hello=%+v out=%q", gotHello, out.String())
	}

	// Live --status RPC sends Instance != ep.Instance and formats returned StatusReport.
	var statusHello supervisor.Hello
	out.Reset()
	err = runCleanupWithDeps([]string{"--state-dir", stateDir, "--status"}, &out, cleanupDeps{
		ReadEndpoint: func(string) (supervisor.Endpoint, error) { return ep, nil },
		ControlHello: func(_ supervisor.Endpoint, hello supervisor.Hello, _ time.Duration) (map[string]any, error) {
			statusHello = hello
			return map[string]any{
				"state_dir":   stateDir,
				"total_bytes": 4096,
			}, nil
		},
		AcquireLock: func(string) (func(), error) {
			t.Fatal("AcquireLock must not run when live supervisor succeeded")
			return nil, nil
		},
	})
	if err != nil {
		t.Fatalf("live supervisor --status failed: %v", err)
	}
	if !statusHello.StorageStatus || statusHello.Instance == "" || statusHello.Instance == ep.Instance {
		t.Fatalf("unexpected status hello: %+v", statusHello)
	}

	// Outdated supervisors reporting unsupported, instance-mismatch, or attached errors must fail closed with reload guidance.
	for _, msg := range []string{
		"supervisor storage is unsupported",
		"supervisor instance changed; do not reuse cursor",
		"another client is attached",
	} {
		out.Reset()
		err = runCleanupWithDeps([]string{"--state-dir", stateDir}, &out, cleanupDeps{
			ReadEndpoint: func(string) (supervisor.Endpoint, error) { return ep, nil },
			ControlHello: func(supervisor.Endpoint, supervisor.Hello, time.Duration) (map[string]any, error) {
				return nil, errors.New(msg)
			},
			AcquireLock: func(string) (func(), error) {
				t.Fatal("must not fall back to offline when live supervisor is running")
				return nil, nil
			},
		})
		if err == nil || !strings.Contains(err.Error(), "modex service reload") {
			t.Fatalf("msg=%q: expected reload guidance on unsupported live supervisor, got %v", msg, err)
		}
	}

	// Phone-stream attach hello/ready frames must never silently decode as a 0 B status or cleanup report.
	for _, streamFrame := range []map[string]any{
		{"type": "hello", "cursor": 0, "instance": "inst-1"},
		{"ready": true, "instance": "inst-1"},
	} {
		for _, tcArgs := range [][]string{{"--state-dir", stateDir, "--status"}, {"--state-dir", stateDir}} {
			out.Reset()
			err = runCleanupWithDeps(tcArgs, &out, cleanupDeps{
				ReadEndpoint: func(string) (supervisor.Endpoint, error) { return ep, nil },
				ControlHello: func(supervisor.Endpoint, supervisor.Hello, time.Duration) (map[string]any, error) {
					return streamFrame, nil
				},
				AcquireLock: func(string) (func(), error) {
					t.Fatal("must not fall back to offline on unexpected stream frame")
					return nil, nil
				},
			})
			if err == nil || !strings.Contains(err.Error(), "modex service reload") {
				t.Fatalf("frame=%v args=%v: expected reload guidance on stream frame, got %v", streamFrame, tcArgs, err)
			}
		}
	}

	// Dial connection refused falls back cleanly to offline path (nonexistent state dir or locked dir).
	var dialFallbackOut bytes.Buffer
	missingDir := filepath.Join(t.TempDir(), "missing-state")
	err = runCleanupWithDeps([]string{"--state-dir", missingDir, "--status"}, &dialFallbackOut, cleanupDeps{
		ReadEndpoint: func(string) (supervisor.Endpoint, error) { return ep, nil },
		ControlHello: func(supervisor.Endpoint, supervisor.Hello, time.Duration) (map[string]any, error) {
			return nil, &net.OpError{Op: "dial", Net: "tcp4", Err: errors.New("connect: connection refused")}
		},
	})
	if err != nil || !strings.Contains(dialFallbackOut.String(), "Modex host storage") {
		t.Fatalf("expected dial-refused fallback to succeed on missing dir, got err=%v out=%q", err, dialFallbackOut.String())
	}
}

func TestCleanupRejectsInvalidFlagsAndNonexistentDirCreation(t *testing.T) {
	missingDir := filepath.Join(t.TempDir(), "never-created")
	var out bytes.Buffer
	if err := runCleanupWithDeps([]string{"--state-dir", missingDir, "--status"}, &out, cleanupDeps{}); err != nil {
		t.Fatalf("status on nonexistent dir: %v", err)
	}
	if _, err := os.Lstat(missingDir); !os.IsNotExist(err) {
		t.Fatalf("expected nonexistent state dir not to be created on --status, err=%v", err)
	}
	if err := runCleanupWithDeps([]string{"--state-dir", missingDir, "--checkpoints-days", "0"}, &out, cleanupDeps{}); err == nil {
		t.Fatal("expected error for --checkpoints-days=0")
	}
	if err := runCleanupWithDeps([]string{"--state-dir", missingDir, "extra-arg"}, &out, cleanupDeps{}); err == nil {
		t.Fatal("expected positional arg rejection")
	}
}
