package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"testing"

	"github.com/warmdev/modex/internal/antigravity"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/claude"
	"github.com/warmdev/modex/internal/opencode"
	"github.com/warmdev/modex/internal/runtime"
)

func TestAccountsOrchestratorHostIntegration(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	stateDir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	cwd := t.TempDir()

	var mu sync.Mutex
	switchedHomes := []string{}
	codexAuthed := map[string]bool{"": true}
	var events []string

	fakeCaller := func(_ context.Context, _ string, _ any, _ func(string, json.RawMessage)) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}

	reg := runtime.NewRegistry()
	codexAd := newCodexAdapterWithHooks(cwd, fakeCaller, nil)
	cc := claude.New(context.Background(), "claude", cwd, stateDir)
	oc := opencode.NewRouter(context.Background(), "opencode", cwd, stateDir)
	agy := antigravity.New(context.Background(), "missing-agy", cwd, stateDir)
	defer agy.Close()
	defer oc.Close()
	defer cc.Close()

	reg.Register(codexAd)
	reg.Register(newAntigravityAdapter(cwd, agy))
	reg.Register(newOpenCodeAdapter(oc))
	reg.Register(newClaudeAdapter(cwd, cc))

	opts := &hostRuntimeOptions{
		CodexBinary:         "codex",
		ProbeCodexReadiness: true,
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
				ok := codexAuthed[home]
				mu.Unlock()
				if ok {
					return []byte("Logged in using ChatGPT\n"), nil, 0, nil
				}
				return nil, []byte("Not logged in\n"), 1, errors.New("exit 1")
			case "claude":
				return []byte(`{"loggedIn":true,"authMethod":"claudeai","subscriptionType":"pro"}`), nil, 0, nil
			case "opencode":
				if len(args) >= 2 && args[0] == "auth" && args[1] == "list" {
					return []byte(`[{"id":"opencode","name":"OpenCode","connections":[{"id":"cred_a","label":"Main","method":"oauth","type":"credential"}]}]`), nil, 0, nil
				}
			}
			return nil, nil, 1, errors.New("unexpected command")
		},
		SwitchCodexHome: func(_ context.Context, dir string) error {
			mu.Lock()
			switchedHomes = append(switchedHomes, dir)
			mu.Unlock()
			return nil
		},
	}

	ao := newAccountsOrchestratorHost(stateDir, opts, cwd, "claude", "opencode", reg, agy, cc, oc, func(method string, payload any) {
		b, _ := json.Marshal(payload)
		mu.Lock()
		events = append(events, method+":"+string(b))
		mu.Unlock()
	})
	if ao == nil {
		t.Fatal("newAccountsOrchestratorHost returned nil")
	}
	defer ao.Close()
	codexAd.readinessFn = func(pctx context.Context, _ string) map[string]any {
		p := ao.accounts.ProbeActiveCodex(pctx)
		return map[string]any{"id": "codex", "label": "Codex", "ready": p.Ready, "reason": p.Reason}
	}

	handler := runtimeRegistryHandlerWithAccountsOrchestrator(cwd, reg, fakeCaller, nil, nil, nil, nil, nil, nil, nil, ao)

	// 1. agents/list carries auth_summary, active_account_id, multi_account without secrets.
	agentsRaw, err := handler(context.Background(), bridge.Command{Method: "agents/list"}, nil)
	if err != nil {
		t.Fatalf("agents/list failed: %v", err)
	}
	agentsJSON, _ := json.Marshal(agentsRaw)
	if !strings.Contains(string(agentsJSON), `"active_account_id":"default"`) || !strings.Contains(string(agentsJSON), `"auth_summary":"ChatGPT"`) {
		t.Fatalf("expected enriched agents/list payload, got %s", agentsJSON)
	}

	// 2. Create a Codex account profile, mark it authed, and switch to it cleanly.
	createRaw, err := handler(context.Background(), bridge.Command{
		Method: "accounts/create",
		Params: json.RawMessage(`{"agent":"codex","label":"Second Seat"}`),
	}, nil)
	if err != nil {
		t.Fatalf("accounts/create failed: %v", err)
	}
	var createRes struct {
		Account struct {
			ID string `json:"id"`
		} `json:"account"`
	}
	bCreate, _ := json.Marshal(createRaw)
	_ = json.Unmarshal(bCreate, &createRes)
	if createRes.Account.ID == "" {
		t.Fatalf("missing created account ID: %s", bCreate)
	}
	profDir := ao.accounts.ActiveProfileDir("codex")
	if profDir != "" {
		t.Fatalf("expected initial active profile dir to be empty, got %q", profDir)
	}

	// Mark new profile dir authed so orchestrator allows assigning it.
	storeDir, _ := filepath.Abs(filepath.Join(stateDir, "accounts", "codex", createRes.Account.ID))
	mu.Lock()
	codexAuthed[storeDir] = true
	mu.Unlock()

	if _, err := handler(context.Background(), bridge.Command{
		Method: "accounts/switch",
		Params: json.RawMessage(`{"agent":"codex","account_id":"` + createRes.Account.ID + `"}`),
	}, nil); err != nil {
		t.Fatalf("accounts/switch failed: %v", err)
	}
	if len(switchedHomes) != 1 || switchedHomes[0] != storeDir {
		t.Fatalf("switchedHomes = %v, want [%q]", switchedHomes, storeDir)
	}

	// 3. orchestrator/config/get returns 4 roles; orchestrator/config/set rejects unready antigravity.
	cfgRaw, err := handler(context.Background(), bridge.Command{Method: "orchestrator/config/get"}, nil)
	if err != nil {
		t.Fatalf("orchestrator/config/get failed: %v", err)
	}
	cfgBytes, _ := json.Marshal(cfgRaw)
	if !strings.Contains(string(cfgBytes), `"planner"`) || !strings.Contains(string(cfgBytes), `"deployer"`) {
		t.Fatalf("unexpected orchestrator config: %s", cfgBytes)
	}

	if _, err := handler(context.Background(), bridge.Command{
		Method: "orchestrator/config/set",
		Params: json.RawMessage(`{"roles":{"planner":{"agent":"antigravity"}}}`),
	}, nil); err == nil {
		t.Fatal("expected unready antigravity assignment to be rejected")
	}

	// Valid role assignment for Codex alt profile persists cleanly.
	if _, err := handler(context.Background(), bridge.Command{
		Method: "orchestrator/config/set",
		Params: json.RawMessage(`{"roles":{"implementer":{"agent":"codex","account_id":"` + createRes.Account.ID + `"}},"worktree_isolation":true,"require_plan_approval":true,"require_deploy_approval":true}`),
	}, nil); err != nil {
		t.Fatalf("valid orchestrator/config/set failed: %v", err)
	}

	// Reject relative or control-char workspace paths cleanly.
	for _, method := range []string{"orchestrator/config/get", "orchestrator/config/set"} {
		if _, err := handler(context.Background(), bridge.Command{
			Method: method,
			Params: json.RawMessage(`{"workspace":"relative/path"}`),
		}, nil); err == nil {
			t.Fatalf("%s accepted relative workspace", method)
		}
	}
}

func TestSwitchHomeGuardsAndAtomicSwap(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	t.Setenv("CODEX_HOME", "")
	cwd := t.TempDir()
	fakeBin := filepath.Join(t.TempDir(), "fake-codex")
	script := `#!/bin/sh
while IFS= read -r line; do
  case "$line" in
    *'"initialize"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
      printf '{"id":%s,"result":{"userAgent":"fake"}}\n' "${id:-1}"
      ;;
  esac
done
`
	if err := os.WriteFile(fakeBin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}

	p, err := bridge.StartProcess(context.Background(), fakeBin, []string{"app-server"}, cwd, nil)
	if err != nil {
		t.Fatal(err)
	}
	sb, err := newSharedBackendWithCoordinator(context.Background(), p, nil, nil)
	if err != nil {
		p.Close()
		t.Fatal(err)
	}
	defer sb.Close()
	sb.codexBin = fakeBin
	sb.cwd = cwd

	// Busy session, pending approval, and attached CLI client all refuse SwitchHome.
	sb.mu.Lock()
	sb.sessions["t1"] = &sharedSession{busy: true}
	sb.mu.Unlock()
	if err := sb.SwitchHome(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected SwitchHome to fail while turn busy")
	}

	sb.mu.Lock()
	sb.sessions["t1"].busy = false
	sb.pending["d1"] = bridge.Decision{}
	sb.mu.Unlock()
	if err := sb.SwitchHome(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected SwitchHome to fail with pending decision")
	}

	sb.mu.Lock()
	sb.pending = map[string]bridge.Decision{}
	sb.clients[&nativeClient{}] = true
	sb.mu.Unlock()
	if err := sb.SwitchHome(context.Background(), t.TempDir()); err == nil {
		t.Fatal("expected SwitchHome to fail with attached client")
	}

	sb.mu.Lock()
	sb.clients = map[*nativeClient]bool{}
	sb.threadCwd["t1"] = "/old/cwd"
	sb.mu.Unlock()

	altHome := filepath.Join(t.TempDir(), "codex-alt")
	if err := os.Mkdir(altHome, 0700); err != nil {
		t.Fatal(err)
	}
	if err := sb.SwitchHome(context.Background(), altHome); err != nil {
		t.Fatalf("idle SwitchHome failed: %v", err)
	}
	sb.mu.Lock()
	gotHome := sb.home
	sessionsLen := len(sb.sessions)
	cwdsLen := len(sb.threadCwd)
	newP := sb.p
	sb.mu.Unlock()
	if gotHome != altHome || sessionsLen != 0 || cwdsLen != 0 || newP == nil || newP == p {
		t.Fatalf("unexpected SwitchHome state: home=%q sessions=%d cwds=%d sameP=%v", gotHome, sessionsLen, cwdsLen, newP == p)
	}
}
