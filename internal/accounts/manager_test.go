package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDeviceProc struct {
	pr   *io.PipeReader
	pw   *io.PipeWriter
	done chan error
	once sync.Once
}

func newFakeDeviceProc() *fakeDeviceProc {
	pr, pw := io.Pipe()
	return &fakeDeviceProc{pr: pr, pw: pw, done: make(chan error, 1)}
}

func (f *fakeDeviceProc) Output() io.Reader { return f.pr }
func (f *fakeDeviceProc) Wait() error       { return <-f.done }
func (f *fakeDeviceProc) Kill() error {
	f.once.Do(func() {
		_ = f.pw.CloseWithError(errors.New("killed"))
		f.done <- errors.New("killed")
	})
	return nil
}
func (f *fakeDeviceProc) finish(err error) {
	f.once.Do(func() {
		_ = f.pw.Close()
		f.done <- err
	})
}

func TestManagerProbesSwitchingAndDeviceLogin(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	var events []string
	var switchedCodexHome string
	var switchedClaudeDir string
	claudeBusy := false
	openCodeCreds := `[{"id":"opencode","name":"OpenCode","connections":[{"id":"cred_1","label":"Main","method":"oauth","type":"credential"},{"id":"cred_2","label":"Backup","method":"oauth","type":"credential"}]}]`
	var fakeProc *fakeDeviceProc
	codexAuthedHomes := map[string]bool{"": true}

	mgr := NewManager(store, RuntimeCallbacks{
		CodexBin:    "codex",
		ClaudeBin:   "claude",
		OpenCodeBin: "opencode",
		BaseEnv:     []string{"PATH=/bin"},
		LookPath: func(file string) (string, error) {
			return "/usr/bin/" + file, nil
		},
		RunCommand: func(_ context.Context, binary string, args []string, env []string, _ string, _ int) ([]byte, []byte, int, error) {
			switch filepath.Base(binary) {
			case "codex":
				home := ""
				for _, e := range env {
					if strings.HasPrefix(e, "CODEX_HOME=") {
						home = strings.TrimPrefix(e, "CODEX_HOME=")
					}
				}
				mu.Lock()
				authed := codexAuthedHomes[home]
				mu.Unlock()
				if authed {
					return []byte("Logged in using ChatGPT\n"), nil, 0, nil
				}
				return nil, []byte("Not logged in\n"), 1, errors.New("exit 1")
			case "claude":
				return []byte(`{"loggedIn":true,"authMethod":"claudeai","subscriptionType":"max","secret":"DO_NOT_EXPOSED"}`), nil, 0, nil
			case "opencode":
				if len(args) >= 2 && args[0] == "auth" && args[1] == "list" {
					return []byte(openCodeCreds), nil, 0, nil
				}
				if len(args) >= 4 && args[0] == "auth" && args[1] == "switch" {
					return []byte("switched\n"), nil, 0, nil
				}
			}
			return nil, nil, 1, errors.New("unexpected command")
		},
		ProbeOtherReadiness: func(_ context.Context, agentID, _ string) map[string]any {
			return map[string]any{"id": agentID, "ready": true}
		},
		SwitchCodexHome: func(_ context.Context, dir string) error {
			mu.Lock()
			switchedCodexHome = dir
			mu.Unlock()
			return nil
		},
		SwitchClaudeDir: func(dir string) error {
			if claudeBusy {
				return errors.New("cannot switch while Claude Code has active turn")
			}
			mu.Lock()
			switchedClaudeDir = dir
			mu.Unlock()
			return nil
		},
		StartDeviceAuth: func(_ context.Context, _ string, _ []string) (DeviceAuthProcess, error) {
			fakeProc = newFakeDeviceProc()
			go func() {
				_, _ = io.WriteString(fakeProc.pw, "\x1b[36mOpen this link:\x1b[0m\n   https://auth.openai.com/codex/device\nCode:\n   K9P2-M4QZ\n")
			}()
			return fakeProc, nil
		},
		Emit: func(method string, payload any) {
			b, _ := json.Marshal(payload)
			mu.Lock()
			events = append(events, method+":"+string(b))
			mu.Unlock()
		},
	})
	defer mgr.Close()

	// 1. Verify secret field from claude JSON is never leaked anywhere in summary.
	all, err := mgr.ListAccounts(context.Background(), "", "")
	if err != nil || len(all) != 4 {
		t.Fatalf("ListAccounts failed: len=%d err=%v", len(all), err)
	}
	raw, _ := json.Marshal(all)
	if strings.Contains(string(raw), "DO_NOT_EXPOSED") {
		t.Fatal("secret leaked into account summary")
	}

	// 2. Create secondary Codex profile and start device-code login.
	rec, _, err := mgr.CreateAccount(context.Background(), "codex", "Team Alt")
	if err != nil {
		t.Fatal(err)
	}
	loginRes, err := mgr.StartLogin(context.Background(), "codex", rec.ID)
	if err != nil {
		t.Fatalf("StartLogin failed: %v", err)
	}
	if loginRes.Mode != "device_code" || loginRes.VerificationURL != "https://auth.openai.com/codex/device" || loginRes.UserCode != "K9P2-M4QZ" {
		t.Fatalf("unexpected device code result: %+v", loginRes)
	}

	// Simulate user completing device login.
	recDir, _ := store.ProfileDir("codex", rec.ID)
	mu.Lock()
	codexAuthedHomes[recDir] = true
	mu.Unlock()
	fakeProc.finish(nil)

	deadline := time.Now().Add(2 * time.Second)
	for {
		mu.Lock()
		joined := strings.Join(events, "\n")
		mu.Unlock()
		if strings.Contains(joined, `"status":"completed"`) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for accounts/login/updated completed, events=%s", joined)
		}
		time.Sleep(15 * time.Millisecond)
	}

	// 3. Switch Codex and verify runtime hook receives isolated CODEX_HOME.
	sum, err := mgr.SwitchAccount(context.Background(), "codex", rec.ID, "")
	if err != nil || sum.ActiveAccountID != rec.ID || !sum.Ready {
		t.Fatalf("SwitchAccount(codex) failed: %+v err=%v", sum, err)
	}
	if switchedCodexHome != recDir {
		t.Fatalf("switchedCodexHome = %q, want %q", switchedCodexHome, recDir)
	}

	// 4. Busy guard refuses switching Claude while active, allows when idle.
	ccRec, _, err := mgr.CreateAccount(context.Background(), "claude", "Anthropic 2")
	if err != nil {
		t.Fatal(err)
	}
	claudeBusy = true
	if _, err := mgr.SwitchAccount(context.Background(), "claude", ccRec.ID, ""); err == nil {
		t.Fatal("expected busy Claude switch to fail")
	}
	claudeBusy = false
	if _, err := mgr.SwitchAccount(context.Background(), "claude", ccRec.ID, ""); err != nil || switchedClaudeDir == "" {
		t.Fatalf("idle Claude switch failed: err=%v dir=%q", err, switchedClaudeDir)
	}

	// 5. OpenCode switches between discovered credentials cleanly.
	ocSum, err := mgr.SwitchAccount(context.Background(), "opencode", "cred_2", "opencode")
	if err != nil || ocSum.ActiveAccountID != "cred_2" {
		t.Fatalf("OpenCode switch failed: %+v err=%v", ocSum, err)
	}

	// 6. Claude host CLI login quotes path safely.
	ccLogin, err := mgr.StartLogin(context.Background(), "claude", ccRec.ID)
	if err != nil || ccLogin.Mode != "host_cli" || !strings.Contains(ccLogin.Command, "CLAUDE_CONFIG_DIR=") || !strings.Contains(ccLogin.Command, "claude auth login") {
		t.Fatalf("unexpected Claude host_cli login: %+v err=%v", ccLogin, err)
	}
}

func TestCancelLoginConcurrentStartAndDeleteGuard(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	var starts int
	var mu sync.Mutex
	var emittedAfterClose bool

	mgr := NewManager(store, RuntimeCallbacks{
		CodexBin: "codex",
		LookPath: func(file string) (string, error) { return "/usr/bin/" + file, nil },
		RunCommand: func(_ context.Context, _ string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			return nil, []byte("Not logged in\n"), 1, errors.New("exit 1")
		},
		StartDeviceAuth: func(_ context.Context, _ string, _ []string) (DeviceAuthProcess, error) {
			mu.Lock()
			starts++
			mu.Unlock()
			time.Sleep(40 * time.Millisecond)
			proc := newFakeDeviceProc()
			go func() {
				_, _ = io.WriteString(proc.pw, "https://auth.openai.com/codex/device\nDEAD-BEEF\n")
			}()
			return proc, nil
		},
		Emit: func(method string, _ any) {
			if method == "accounts/updated" || method == "accounts/login/updated" {
				mu.Lock()
				if starts < 0 {
					emittedAfterClose = true
				}
				mu.Unlock()
			}
		},
	})
	rec, _, err := mgr.CreateAccount(context.Background(), "codex", "Concurrent")
	if err != nil {
		t.Fatal(err)
	}

	// Two concurrent StartLogin calls must spawn only 1 device-auth process.
	var wg sync.WaitGroup
	results := make([]LoginStartResult, 2)
	errs := make([]error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = mgr.StartLogin(context.Background(), "codex", rec.ID)
		}(i)
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || results[0].LoginID == "" || results[0].LoginID != results[1].LoginID {
		t.Fatalf("concurrent StartLogin mismatch: res=%+v err=%+v", results, errs)
	}
	mu.Lock()
	count := starts
	mu.Unlock()
	if count != 1 {
		t.Fatalf("expected 1 device-auth spawn, got %d", count)
	}

	// DeleteAccount refuses while sign-in is active.
	if _, err := mgr.DeleteAccount(context.Background(), "codex", rec.ID); err == nil {
		t.Fatal("expected DeleteAccount to reject while login active")
	}

	// CancelLogin cancels cleanly and allows DeleteAccount once stopped.
	if !mgr.CancelLogin(results[0].LoginID) {
		t.Fatal("CancelLogin returned false")
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := mgr.DeleteAccount(context.Background(), "codex", rec.ID); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for cancelled login cleanup before delete")
		}
		time.Sleep(15 * time.Millisecond)
	}

	mu.Lock()
	starts = -1
	mu.Unlock()
	mgr.Close()
	if emittedAfterClose {
		t.Fatal("Manager emitted events after Close")
	}
}

func TestInvalidateCacheEpochAndOpenCodeSingleActive(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	invalidated := map[string]int{}
	probeStarted := make(chan struct{})
	releaseProbe := make(chan struct{})
	var mu sync.Mutex
	codexAuthed := false

	mgr := NewManager(store, RuntimeCallbacks{
		CodexBin:    "codex",
		ClaudeBin:   "claude",
		OpenCodeBin: "opencode",
		LookPath:    func(file string) (string, error) { return "/usr/bin/" + file, nil },
		RunCommand: func(ctx context.Context, bin string, args []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			switch filepath.Base(bin) {
			case "codex":
				mu.Lock()
				authed := codexAuthed
				mu.Unlock()
				if !authed {
					select {
					case <-probeStarted:
					default:
						close(probeStarted)
					}
					select {
					case <-releaseProbe:
					case <-ctx.Done():
						return nil, nil, -1, ctx.Err()
					}
					return nil, []byte("Not logged in\n"), 1, errors.New("exit 1")
				}
				return []byte("Logged in using ChatGPT\n"), nil, 0, nil
			case "claude":
				return []byte(`{"loggedIn":true,"authMethod":"oauth"}`), nil, 0, nil
			case "opencode":
				if len(args) >= 2 && args[0] == "auth" && args[1] == "list" {
					// Explicit active cred_1 alongside recorded cred_2 must NOT mark both active.
					return []byte(`[{"id":"opencode","name":"OpenCode","connections":[` +
						`{"id":"cred_1","label":"First","method":"oauth","type":"credential","active":true},` +
						`{"id":"cred_2","label":"Second","method":"oauth","type":"credential","active":false}]}]`), nil, 0, nil
				}
			}
			return nil, nil, 1, errors.New("unexpected")
		},
		InvalidateRuntime: func(agentID string) {
			mu.Lock()
			invalidated[agentID]++
			mu.Unlock()
		},
	})
	defer mgr.Close()

	// Start in-flight false probe, invalidate after it starts, then release so stale probe can't poison cache.
	staleDone := make(chan AuthProbeResult, 1)
	go func() {
		staleDone <- mgr.ProbeActiveCodex(context.Background())
	}()
	<-probeStarted
	mu.Lock()
	codexAuthed = true
	mu.Unlock()
	mgr.InvalidateCache("")
	close(releaseProbe)
	<-staleDone

	fresh := mgr.ProbeActiveCodex(context.Background())
	if !fresh.Ready {
		t.Fatalf("expected fresh Codex probe after InvalidateCache, got %+v", fresh)
	}
	mu.Lock()
	for _, id := range []string{"codex", "claude", "opencode", "antigravity"} {
		if invalidated[id] == 0 {
			t.Errorf("expected InvalidateCache(\"\") to notify InvalidateRuntime(%q)", id)
		}
	}
	mu.Unlock()

	// Cancelled probe returns unknown instead of signed_out.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelledRes := ProbeCodex(cctx, "codex", nil, func(f string) (string, error) { return "/usr/bin/" + f, nil },
		func(ctx context.Context, _ string, _ []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			return nil, nil, -1, ctx.Err()
		})
	if cancelledRes.AuthStatus != "unknown" {
		t.Fatalf("expected cancelled probe AuthStatus=unknown, got %+v", cancelledRes)
	}

	// OpenCode reconciles recordedActive when cred_1 is explicitly active on the integration.
	_ = store.SetActive("opencode", "cred_2")
	ocSum := mgr.SummarizeAgent(context.Background(), "opencode", "")
	if ocSum.ActiveAccountID != "cred_1" {
		t.Fatalf("expected ActiveAccountID=cred_1, got %q", ocSum.ActiveAccountID)
	}
	activeCredCount := 0
	for _, opt := range ocSum.Accounts {
		if opt.Active && opt.ID != "" {
			activeCredCount++
		}
	}
	if activeCredCount != 1 {
		t.Fatalf("expected exactly 1 active OpenCode account, got %d (%+v)", activeCredCount, ocSum.Accounts)
	}
}

func TestManagerConcurrentSwitchAndDeleteSerialized(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := Open(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	workRec, err := store.CreateProfile("codex", "Work")
	if err != nil {
		t.Fatal(err)
	}
	persRec, err := store.CreateProfile("codex", "Personal")
	if err != nil {
		t.Fatal(err)
	}
	workDir, err := store.ProfileDir("codex", workRec.ID)
	if err != nil {
		t.Fatal(err)
	}

	var switchMu sync.Mutex
	var lastSwitchedDir string
	workEntered := make(chan struct{})
	releaseWork := make(chan struct{})

	mgr := NewManager(store, RuntimeCallbacks{
		CodexBin:  "missing-codex",
		ClaudeBin: "missing-claude",
		LookPath:  func(string) (string, error) { return "", errors.New("missing") },
		SwitchCodexHome: func(_ context.Context, targetDir string) error {
			if targetDir == workDir {
				select {
				case <-workEntered:
				default:
					close(workEntered)
				}
				<-releaseWork
			}
			switchMu.Lock()
			lastSwitchedDir = targetDir
			switchMu.Unlock()
			return nil
		},
	})
	defer mgr.Close()

	workDone := make(chan error, 1)
	personalDone := make(chan error, 1)
	deleteErr := make(chan error, 1)

	go func() {
		_, sErr := mgr.SwitchAccount(context.Background(), "codex", workRec.ID, "")
		workDone <- sErr
	}()
	<-workEntered
	go func() {
		_, sErr := mgr.SwitchAccount(context.Background(), "codex", persRec.ID, "")
		personalDone <- sErr
	}()
	go func() {
		_, dErr := mgr.DeleteAccount(context.Background(), "codex", workRec.ID)
		deleteErr <- dErr
	}()

	time.Sleep(40 * time.Millisecond)
	close(releaseWork)

	if err := <-workDone; err != nil {
		t.Fatalf("work switch failed: %v", err)
	}
	if err := <-personalDone; err != nil {
		t.Fatalf("personal switch failed: %v", err)
	}
	_ = <-deleteErr // Either rejected (while work active) or allowed cleanly after personal became active, never split-brain.

	switchMu.Lock()
	gotDir := lastSwitchedDir
	switchMu.Unlock()
	activeID := store.ActiveAccountID("codex")
	wantDir, err := store.ProfileDir("codex", activeID)
	if err != nil {
		t.Fatalf("active ProfileDir(%q): %v", activeID, err)
	}
	if gotDir != wantDir {
		t.Fatalf("split-brain active Codex home: runtime switched to %q while store ActiveAccountID=%q (%q)", gotDir, activeID, wantDir)
	}
}
