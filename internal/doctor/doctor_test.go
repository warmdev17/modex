package doctor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/service"
)

type fakeFileInfo struct {
	name string
	dir  bool
}

func (f fakeFileInfo) Name() string       { return f.name }
func (f fakeFileInfo) Size() int64        { return 128 }
func (f fakeFileInfo) Mode() os.FileMode  { return 0o700 }
func (f fakeFileInfo) ModTime() time.Time { return time.Unix(1700000000, 0) }
func (f fakeFileInfo) IsDir() bool        { return f.dir }
func (f fakeFileInfo) Sys() any           { return nil }

type stubConn struct{ net.Conn }

func (stubConn) Close() error { return nil }

func baseHealthyDeps(tmpDir, cloudURL string) Deps {
	binDir := filepath.Join(tmpDir, "bin")
	stateDir := filepath.Join(tmpDir, "state")
	modexExe := filepath.Join(binDir, "modex")
	hostExe := filepath.Join(binDir, "modex-host")
	regPath := filepath.Join(tmpDir, "service.unit")
	relayPath := filepath.Join(stateDir, "relay.json")

	return Deps{
		GOOS:         "linux",
		GOARCH:       "amd64",
		HomeDir:      func() (string, error) { return tmpDir, nil },
		Getwd:        func() (string, error) { return tmpDir, nil },
		Executable:   func() (string, error) { return modexExe, nil },
		ModexVersion: func() string { return "modex 0.1.0-dev.91 (d6feb7c)" },
		Env:          []string{"PATH=" + binDir},
		Now:          func() time.Time { return time.Date(2026, 12, 15, 7, 0, 0, 0, time.UTC) },
		Stat: func(p string) (os.FileInfo, error) {
			switch p {
			case modexExe, hostExe, relayPath:
				return fakeFileInfo{name: filepath.Base(p), dir: false}, nil
			case stateDir, tmpDir:
				return fakeFileInfo{name: filepath.Base(p), dir: true}, nil
			default:
				return nil, os.ErrNotExist
			}
		},
		LookPath: func(file string) (string, error) {
			switch file {
			case "modex":
				return modexExe, nil
			case "modex-host":
				return hostExe, nil
			case "codex":
				return "/usr/bin/codex", nil
			case "claude":
				return "/usr/bin/claude", nil
			case "opencode":
				return "/usr/bin/opencode", nil
			case "agy":
				return "/usr/bin/agy", nil
			default:
				return "", errors.New("not found")
			}
		},
		InspectService: func(string) (string, service.RegistrationInfo, error) {
			return regPath, service.RegistrationInfo{Binary: hostExe, State: stateDir}, nil
		},
		ValidatePrivateDir: func(dir, _ string) error {
			if dir != stateDir {
				return errors.New("unexpected dir")
			}
			return nil
		},
		LoadRelayConfig: func(p string) (relayclient.Config, error) {
			if p != relayPath {
				return relayclient.Config{}, errors.New("unexpected relay path")
			}
			return relayclient.Config{
				ControlURL: cloudURL,
				HostID:     "host_123",
				HostToken:  "SECRET_RELAY_TOKEN_DO_NOT_LEAK",
				HostName:   "dev-box",
				TargetAddr: "127.0.0.1:22",
			}, nil
		},
		DialTimeout: func(_, _ string, _ time.Duration) (net.Conn, error) {
			return stubConn{}, nil
		},
		DetectSSHPin: func(string) string {
			return "SHA256:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		},
		InspectSSHKeys: func(string, string, string) SSHKeysReport {
			return SSHKeysReport{KeyCount: 2}
		},
		HTTPClient: func(string) *http.Client { return http.DefaultClient },
		RunCommand: func(_ context.Context, binary string, args []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
			cmd := strings.TrimSuffix(filepath.Base(binary), ".exe")
			joined := strings.Join(args, " ")
			switch {
			case cmd == "modex-host" && joined == "--version":
				return []byte("modex-host 0.1.0-dev.91 (d6feb7c)\n"), nil, 0, nil
			case cmd == "modex-host" && strings.Contains(joined, "--reload-status"):
				return []byte(`{"active":0,"committing":false,"draining":false,"version":"modex-host 0.1.0-dev.91 (d6feb7c)"}` + "\n"), nil, 0, nil
			case cmd == "systemctl":
				return []byte("active\n"), nil, 0, nil
			case cmd == "codex" && joined == "--version":
				return []byte("codex-cli 0.177.4\n"), nil, 0, nil
			case cmd == "codex" && joined == "login status":
				return []byte("Logged in using ChatGPT\n"), nil, 0, nil
			case cmd == "claude" && joined == "--version":
				return []byte("2.1.0 (Claude Code)\n"), nil, 0, nil
			case cmd == "claude" && joined == "auth status":
				return []byte(`{"loggedIn":true,"authMethod":"claudeai","subscriptionType":"max"}`), nil, 0, nil
			case cmd == "opencode" && joined == "--version":
				return []byte("2.5.1\n"), nil, 0, nil
			case cmd == "opencode" && joined == "auth list --format json":
				return []byte(`[{"id":"anthropic","name":"Anthropic","connections":[{"id":"default","label":"Main","method":"oauth","type":"credential","active":true}]}]`), nil, 0, nil
			case cmd == "agy" && joined == "--version":
				return []byte("1.5.30\n"), nil, 0, nil
			case cmd == "agy" && joined == "models":
				return []byte("gemini-4-neon\n"), nil, 0, nil
			default:
				return nil, []byte("unexpected command"), 1, errors.New("unexpected")
			}
		},
		ProbeAntigravityACP: func(context.Context, string, string, []string) (AntigravityACPInfo, error) {
			return AntigravityACPInfo{LoadSession: true, ListSessions: true}, nil
		},
	}
}

func checkByID(t *testing.T, checks []Check, id string) Check {
	t.Helper()
	for _, c := range checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("missing check %q in %+v", id, checks)
	return Check{}
}

func agentByID(t *testing.T, agents []AgentStatus, id string) AgentStatus {
	t.Helper()
	for _, a := range agents {
		if a.ID == id {
			return a
		}
	}
	t.Fatalf("missing agent %q in %+v", id, agents)
	return AgentStatus{}
}

func TestDoctorHealthyReportAndNoSecretLeakage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/ping" {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	deps := baseHealthyDeps(t.TempDir(), ts.URL)
	rep := RunWithDeps(context.Background(), Options{}, deps)

	if rep.Summary.Failed != 0 || rep.Summary.Warnings != 0 || rep.Summary.Passed != 6 {
		t.Fatalf("unexpected summary: %+v checks=%+v", rep.Summary, rep.Checks)
	}
	if rep.Summary.ReadyAgents != 4 || rep.Summary.TotalAgents != 4 {
		t.Fatalf("expected 4/4 ready agents, got %+v", rep.Summary)
	}

	var textBuf, jsonBuf bytes.Buffer
	FormatText(&textBuf, rep)
	if err := FormatJSON(&jsonBuf, rep); err != nil {
		t.Fatalf("FormatJSON: %v", err)
	}
	if strings.Contains(textBuf.String(), "SECRET_RELAY_TOKEN_DO_NOT_LEAK") ||
		strings.Contains(jsonBuf.String(), "SECRET_RELAY_TOKEN_DO_NOT_LEAK") {
		t.Fatal("host_token leaked into doctor output")
	}
	var decoded Report
	if err := json.Unmarshal(jsonBuf.Bytes(), &decoded); err != nil {
		t.Fatalf("unmarshal json report: %v", err)
	}
	if decoded.HostVersion != "modex-host 0.1.0-dev.91 (d6feb7c)" {
		t.Fatalf("unexpected decoded HostVersion %q", decoded.HostVersion)
	}
}

func TestDoctorDetectsMissingBinaryMismatchAndUnsafePermissions(t *testing.T) {
	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "https://relay.invalid")
	deps.LookPath = func(file string) (string, error) {
		return "", errors.New("missing")
	}
	deps.Stat = func(p string) (os.FileInfo, error) {
		if p == filepath.Join(tmp, "state") || p == tmp {
			return fakeFileInfo{name: filepath.Base(p), dir: true}, nil
		}
		return nil, os.ErrNotExist
	}
	deps.ValidatePrivateDir = func(string, string) error {
		return errors.New("group/world accessible permissions 0755")
	}
	deps.InspectSSHKeys = func(string, string, string) SSHKeysReport {
		return SSHKeysReport{DirErr: errors.New(".ssh permissions must not allow group/other access")}
	}
	deps.InspectService = func(string) (string, service.RegistrationInfo, error) {
		return filepath.Join(tmp, "unit"), service.RegistrationInfo{}, os.ErrNotExist
	}

	rep := RunWithDeps(context.Background(), Options{StateDir: filepath.Join(tmp, "state"), NoNetwork: true}, deps)
	if c := checkByID(t, rep.Checks, "binaries"); c.Status != StatusFail {
		t.Fatalf("expected binaries fail, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "state_dir"); c.Status != StatusFail {
		t.Fatalf("expected state_dir fail, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "ssh"); c.Status != StatusFail {
		t.Fatalf("expected ssh fail, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "service"); c.Status != StatusWarn {
		t.Fatalf("expected service warn, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "cloud_relay"); c.Status != StatusSkip {
		t.Fatalf("expected cloud_relay skip when unlinked, got %+v", c)
	}
	if rep.Summary.Failed != 3 {
		t.Fatalf("expected 3 failed checks, got %+v", rep.Summary)
	}
}

func TestDoctorWarnsOnVersionMismatchAndStaleRunningSupervisor(t *testing.T) {
	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "https://relay.example.com")
	origRun := deps.RunCommand
	deps.RunCommand = func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
		cmd := filepath.Base(binary)
		joined := strings.Join(args, " ")
		if cmd == "modex-host" && joined == "--version" {
			return []byte("modex-host 0.1.0-dev.90 (oldhost)\n"), nil, 0, nil
		}
		if cmd == "modex-host" && strings.Contains(joined, "--reload-status") {
			return []byte(`{"active":0,"committing":false,"draining":false,"version":"modex-host 0.1.0-dev.89 (older)"}` + "\n"), nil, 0, nil
		}
		return origRun(ctx, binary, args, env, dir, maxBytes)
	}

	rep := RunWithDeps(context.Background(), Options{StateDir: filepath.Join(tmp, "state"), NoNetwork: true}, deps)
	if c := checkByID(t, rep.Checks, "binaries"); c.Status != StatusWarn {
		t.Fatalf("expected binaries mismatch warn, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "service"); c.Status != StatusWarn || !strings.Contains(c.Fix, "modex service reload") {
		t.Fatalf("expected service reload hint warn, got %+v", c)
	}
}

func TestDoctorAgentReadinessNeverConflatesInstalledWithReady(t *testing.T) {
	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "https://relay.example.com")
	deps.RunCommand = func(_ context.Context, binary string, args []string, _ []string, _ string, _ int) ([]byte, []byte, int, error) {
		cmd := filepath.Base(binary)
		joined := strings.Join(args, " ")
		switch {
		case cmd == "modex-host" && joined == "--version":
			return []byte("modex-host 0.1.0-dev.91 (d6feb7c)\n"), nil, 0, nil
		case cmd == "modex-host" && strings.Contains(joined, "--reload-status"):
			return []byte(`{"active":0,"committing":false,"draining":false,"version":"modex-host 0.1.0-dev.91"}` + "\n"), nil, 0, nil
		case cmd == "systemctl":
			return []byte("active\n"), nil, 0, nil
		case cmd == "codex" && joined == "--version":
			return []byte("codex-cli 0.177.4\n"), nil, 0, nil
		case cmd == "codex" && joined == "login status":
			return []byte("Not logged in"), nil, 1, errors.New("exit 1")
		case cmd == "claude" && joined == "--version":
			return []byte("2.1.0\n"), nil, 0, nil
		case cmd == "claude" && joined == "auth status":
			return []byte(`{"loggedIn":true,"authMethod":"oauth"}`), nil, 0, nil
		case cmd == "opencode" && joined == "--version":
			return []byte("2.3.9\n"), nil, 0, nil
		case cmd == "agy" && joined == "--version":
			return []byte("1.5.30\n"), nil, 0, nil
		case cmd == "agy" && joined == "models":
			return nil, []byte("Please sign in first"), 1, errors.New("exit 1")
		default:
			return nil, nil, 1, errors.New("unexpected")
		}
	}

	rep := RunWithDeps(context.Background(), Options{StateDir: filepath.Join(tmp, "state"), NoNetwork: true}, deps)
	if a := agentByID(t, rep.Agents, "codex"); !a.Installed || a.Ready || a.AuthStatus != "signed_out" {
		t.Fatalf("unexpected codex status: %+v", a)
	}
	if a := agentByID(t, rep.Agents, "claude"); !a.Ready {
		t.Fatalf("expected claude ready even when codex signed out: %+v", a)
	}
	if a := agentByID(t, rep.Agents, "opencode"); !a.Installed || a.Ready || a.AuthStatus != "incompatible" {
		t.Fatalf("expected opencode 2.3.9 incompatible, got %+v", a)
	}
	if a := agentByID(t, rep.Agents, "antigravity"); !a.Installed || a.Ready || !strings.Contains(a.Fix, "agy acp --login") {
		t.Fatalf("expected antigravity login fix, got %+v", a)
	}
	// Agent-neutral: 1 ready runtime (Claude) satisfies agents_ready without requiring Codex.
	if c := checkByID(t, rep.Checks, "agents_ready"); c.Status != StatusOK || rep.Summary.ReadyAgents != 1 {
		t.Fatalf("expected agent-neutral 1/4 ok, got %+v summary=%+v", c, rep.Summary)
	}
}

func TestDoctorOpenCode24RequiresCredentials(t *testing.T) {
	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "https://relay.example.com")
	origRun := deps.RunCommand
	deps.RunCommand = func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
		if filepath.Base(binary) == "opencode" && strings.Join(args, " ") == "auth list --format json" {
			return []byte(`[]`), nil, 0, nil
		}
		return origRun(ctx, binary, args, env, dir, maxBytes)
	}
	rep := RunWithDeps(context.Background(), Options{StateDir: filepath.Join(tmp, "state"), NoNetwork: true}, deps)
	if a := agentByID(t, rep.Agents, "opencode"); !a.Installed || a.Ready || a.AuthStatus != "signed_out" {
		t.Fatalf("expected opencode with 0 credentials to be not ready, got %+v", a)
	}
}

func TestDoctorWindowsAdminSSHRuleAndPingWarning(t *testing.T) {
	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "http://127.0.0.1:1")
	deps.GOOS = "windows"
	deps.InspectSSHKeys = func(string, string, string) SSHKeysReport {
		return SSHKeysReport{
			KeyCount:         1,
			WindowsAdminRule: true,
			SSHDConfigPath:   `C:\ProgramData\ssh\sshd_config`,
			AdminKeysPath:    `C:\ProgramData\ssh\administrators_authorized_keys`,
		}
	}
	binDir := filepath.Join(tmp, "bin")
	stateDir := filepath.Join(tmp, "state")
	modexExe := filepath.Join(binDir, "modex")
	hostExe := filepath.Join(binDir, "modex-host.exe")
	relayPath := filepath.Join(stateDir, "relay.json")
	deps.Stat = func(p string) (os.FileInfo, error) {
		switch p {
		case modexExe, hostExe, relayPath:
			return fakeFileInfo{name: filepath.Base(p), dir: false}, nil
		case stateDir, tmp:
			return fakeFileInfo{name: filepath.Base(p), dir: true}, nil
		default:
			return nil, os.ErrNotExist
		}
	}
	origLook := deps.LookPath
	deps.LookPath = func(file string) (string, error) {
		if file == "modex.exe" {
			return modexExe, nil
		}
		if file == "modex-host.exe" {
			return hostExe, nil
		}
		return origLook(file)
	}
	origRun := deps.RunCommand
	deps.RunCommand = func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
		if filepath.Base(binary) == "schtasks.exe" {
			return []byte(`"\ModexHost","N/A","Running"` + "\n"), nil, 0, nil
		}
		return origRun(ctx, binary, args, env, dir, maxBytes)
	}

	rep := RunWithDeps(context.Background(), Options{}, deps)
	if c := checkByID(t, rep.Checks, "ssh"); c.Status != StatusOK || !strings.Contains(c.Detail, "administrators_authorized_keys") {
		t.Fatalf("expected Windows admin note in ssh check, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "service"); c.Status != StatusOK {
		t.Fatalf("expected Windows service ok, got %+v", c)
	}
	if c := checkByID(t, rep.Checks, "cloud_relay"); c.Status != StatusWarn {
		t.Fatalf("expected unreachable relay ping warning, got %+v", c)
	}
}

func TestDoctorRunningVersionLagAndDrainingPrecedence(t *testing.T) {
	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "")
	origRun := deps.RunCommand
	deps.RunCommand = func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
		if strings.TrimSuffix(filepath.Base(binary), ".exe") == "modex-host" && strings.Contains(strings.Join(args, " "), "--reload-status") {
			return []byte(`{"active":0,"committing":false,"draining":false,"running_version":"modex-host 0.1.0-dev.90 (old)","version":"modex-host 0.1.0-dev.91"}` + "\n"), nil, 0, nil
		}
		return origRun(ctx, binary, args, env, dir, maxBytes)
	}
	rep := RunWithDeps(context.Background(), Options{NoNetwork: true}, deps)
	svc := checkByID(t, rep.Checks, "service")
	if svc.Status != StatusWarn || !strings.Contains(svc.Summary, "lags") || !strings.Contains(svc.Detail, "0.1.0-dev.90") {
		t.Fatalf("expected running_version lag warning, got %+v", svc)
	}

	// Active reload drain must take precedence over version lag so users don't re-trigger reload.
	deps.RunCommand = func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
		if strings.TrimSuffix(filepath.Base(binary), ".exe") == "modex-host" && strings.Contains(strings.Join(args, " "), "--reload-status") {
			return []byte(`{"active":1,"committing":false,"draining":true,"running_version":"modex-host 0.1.0-dev.90","version":"modex-host 0.1.0-dev.91"}` + "\n"), nil, 0, nil
		}
		return origRun(ctx, binary, args, env, dir, maxBytes)
	}
	rep = RunWithDeps(context.Background(), Options{NoNetwork: true}, deps)
	svc = checkByID(t, rep.Checks, "service")
	if svc.Status != StatusWarn || !strings.Contains(svc.Summary, "reload drain in progress") {
		t.Fatalf("expected draining warning to take precedence, got %+v", svc)
	}
}

func TestDoctorProbeAntigravityUsesACPEnvironment(t *testing.T) {
	tmp := t.TempDir()
	fakeHome := t.TempDir()
	deps := baseHealthyDeps(tmp, "")
	deps.Env = []string{"HOME=" + fakeHome, "SSH_CONNECTION=10.0.0.1 12345 10.0.0.2 22", "PATH=/usr/bin"}

	var modelsEnv, acpEnv []string
	origRun := deps.RunCommand
	deps.RunCommand = func(ctx context.Context, binary string, args []string, env []string, dir string, maxBytes int) ([]byte, []byte, int, error) {
		if strings.TrimSuffix(filepath.Base(binary), ".exe") == "agy" && strings.Join(args, " ") == "models" {
			modelsEnv = append([]string(nil), env...)
		}
		return origRun(ctx, binary, args, env, dir, maxBytes)
	}
	deps.ProbeAntigravityACP = func(_ context.Context, _ string, _ string, env []string) (AntigravityACPInfo, error) {
		acpEnv = append([]string(nil), env...)
		return AntigravityACPInfo{LoadSession: true, ListSessions: true}, nil
	}

	rep := RunWithDeps(context.Background(), Options{NoNetwork: true}, deps)
	if a := agentByID(t, rep.Agents, "antigravity"); !a.Ready {
		t.Fatalf("expected antigravity ready, got %+v", a)
	}
	for _, pair := range modelsEnv {
		if strings.HasPrefix(pair, "SSH_CONNECTION=") {
			t.Fatalf("expected SSH_CONNECTION stripped from agy models env, got %v", modelsEnv)
		}
	}
	for _, pair := range acpEnv {
		if strings.HasPrefix(pair, "SSH_CONNECTION=") {
			t.Fatalf("expected SSH_CONNECTION stripped from agy ACP env, got %v", acpEnv)
		}
	}
}

func TestDefaultInspectSSHKeys(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.Mkdir(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	authPath := filepath.Join(sshDir, "authorized_keys")
	keysBody := "# comment line\n\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKeyOne user@phone\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIMockKeyTwo tablet\n"
	if err := os.WriteFile(authPath, []byte(keysBody), 0o600); err != nil {
		t.Fatal(err)
	}

	programData := t.TempDir()
	sshPD := filepath.Join(programData, "ssh")
	if err := os.Mkdir(sshPD, 0o755); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(sshPD, "sshd_config")
	if err := os.WriteFile(cfgPath, []byte("Match Group administrators\nAuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	rep := defaultInspectSSHKeys(home, "windows", programData)
	if rep.DirErr != nil || rep.FileErr != nil || rep.Missing {
		t.Fatalf("unexpected SSH key errors: %+v", rep)
	}
	if rep.KeyCount != 2 {
		t.Fatalf("expected 2 non-comment keys, got %d", rep.KeyCount)
	}
	if !rep.WindowsAdminRule || rep.SSHDConfigPath != cfgPath || !strings.HasSuffix(rep.AdminKeysPath, "administrators_authorized_keys") {
		t.Fatalf("expected WindowsAdminRule detected, got %+v", rep)
	}

	if err := os.WriteFile(cfgPath, []byte("#Match Group administrators\n#AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	repCommented := defaultInspectSSHKeys(home, "windows", programData)
	if repCommented.WindowsAdminRule {
		t.Fatalf("did not expect WindowsAdminRule when commented out: %+v", repCommented)
	}

	if runtime.GOOS != "windows" {
		if err := os.Chmod(authPath, 0o644); err != nil {
			t.Fatal(err)
		}
		repUnsafe := defaultInspectSSHKeys(home, "linux", "")
		if repUnsafe.FileErr == nil {
			t.Fatalf("expected unsafe 0644 authorized_keys to set FileErr, got %+v", repUnsafe)
		}
	}
}

func TestDoctorRelativePathsCloudURLOverrideAndSymlinkWorkspace(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/ping" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	tmp := t.TempDir()
	deps := baseHealthyDeps(tmp, "https://configured-other.example")
	deps.Getwd = func() (string, error) { return tmp, nil }

	var seenPin string
	deps.HTTPClient = func(tlsPin string) *http.Client {
		seenPin = tlsPin
		return http.DefaultClient
	}
	// Make LoadRelayConfig include a non-empty TLSPin so we verify --cloud-url override ignores it.
	deps.LoadRelayConfig = func(path string) (relayclient.Config, error) {
		if path != filepath.Join(tmp, "state", "relay.json") {
			t.Fatalf("expected resolved absolute relay path, got %q", path)
		}
		return relayclient.Config{
			ControlURL: "https://configured-other.example",
			HostID:     "host_123",
			HostToken:  "SECRET_RELAY_TOKEN_DO_NOT_LEAK",
			HostName:   "dev-box",
			TargetAddr: "127.0.0.1:22",
			TLSPin:     "sha256:STALE_PIN",
		}, nil
	}

	rep := RunWithDeps(context.Background(), Options{
		StateDir:    "state",
		RelayConfig: filepath.Join("state", "relay.json"),
		CloudURL:    srv.URL,
	}, deps)
	if checkByID(t, rep.Checks, "state_dir").Status != StatusOK {
		t.Fatalf("expected relative --state-dir normalized to OK, got %+v", checkByID(t, rep.Checks, "state_dir"))
	}
	if checkByID(t, rep.Checks, "cloud_relay").Status != StatusOK {
		t.Fatalf("expected relative --relay-config + --cloud-url override OK, got %+v", checkByID(t, rep.Checks, "cloud_relay"))
	}
	if seenPin != "" {
		t.Fatalf("expected --cloud-url override to ignore stale relay TLSPin, got %q", seenPin)
	}

	// Verify resolveProbeWorkspace follows symlinked workspace dirs on real FS.
	realWS := filepath.Join(tmp, "real-ws")
	if err := os.Mkdir(realWS, 0o755); err != nil {
		t.Fatal(err)
	}
	linkWS := filepath.Join(tmp, "link-ws")
	if symlinkErr := os.Symlink(realWS, linkWS); symlinkErr == nil {
		realDeps := Deps{Stat: os.Lstat, Getwd: func() (string, error) { return tmp, nil }}
		got := resolveProbeWorkspace(Options{Workspace: linkWS}, realDeps, tmp)
		if got != linkWS {
			t.Fatalf("expected symlinked workspace %q, got %q", linkWS, got)
		}
	}
}
