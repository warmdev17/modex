package main

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/checkpoint"
	"github.com/warmdev/modex/internal/gitpanel"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestSupervisorClientSendsSSHEnvironmentInPrivateHello(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("private state ACL support pending")
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeEndpoint(dir, supervisorEndpoint{Address: listener.Addr().String(), Token: "secret", Instance: "instance"}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_CONNECTION", "192.0.2.1 1234 192.0.2.2 22")
	hello := make(chan supervisor.Hello, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var h supervisor.Hello
		if json.NewDecoder(conn).Decode(&h) != nil {
			return
		}
		hello <- h
		_ = json.NewEncoder(conn).Encode(map[string]bool{"stopping": true})
	}()
	if err := supervisorClient(dir, 0, "", true, false); err != nil {
		t.Fatal(err)
	}
	if got := <-hello; got.SSHConnection != "192.0.2.1 1234 192.0.2.2 22" || got.Token != "secret" {
		t.Fatalf("hello = %+v", got)
	}
}

func TestSupervisorStateExclusiveAndPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	release, err := claimSupervisorState(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	if _, err := claimSupervisorState(dir); err == nil {
		t.Fatal("claimed same state twice")
	}
	if err := writeEndpoint(dir, supervisorEndpoint{Address: "127.0.0.1:1234", Token: "secret", Instance: "instance"}); err != nil {
		t.Fatal(err)
	}
	endpoint, err := readEndpoint(dir)
	if err != nil || endpoint.Token != "secret" {
		t.Fatalf("endpoint=%+v err=%v", endpoint, err)
	}
	grantWorldReadForTest(t, filepath.Join(dir, "endpoint.json"), false)
	if _, err := readEndpoint(dir); err == nil {
		t.Fatal("read public token file")
	}
}

func TestSupervisorRejectsUnsafeState(t *testing.T) {
	root := t.TempDir()
	unsafe := filepath.Join(root, "public")
	if err := os.Mkdir(unsafe, 0755); err != nil {
		t.Fatal(err)
	}
	grantWorldReadForTest(t, unsafe, true)
	if _, err := claimSupervisorState(unsafe); err == nil {
		t.Fatal("accepted public state directory")
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(unsafe, link); err != nil {
		if runtime.GOOS == "windows" && os.IsPermission(err) {
			return
		}
		t.Fatal(err)
	}
	if _, err := claimSupervisorState(link); err == nil {
		t.Fatal("accepted symlink")
	}
}

func TestSupervisorRefusesStaleEndpointWithoutDeletingIt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "endpoint.json")
	if err := os.WriteFile(path, []byte("old endpoint"), 0600); err != nil {
		t.Fatal(err)
	}
	if release, err := claimSupervisorState(dir); err == nil {
		release()
		t.Fatal("accepted stale endpoint")
	}
	raw, err := os.ReadFile(path)
	if err != nil || string(raw) != "old endpoint" {
		t.Fatal("removed foreign state")
	}
	if _, err := os.Stat(filepath.Join(dir, "owner.lock")); !os.IsNotExist(err) {
		t.Fatal("left lock on failed claim")
	}
}

func TestSupervisorAttachCLIAdvertisesRunningBackend(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix executable fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 unavailable")
	}
	root := t.TempDir()
	binary := filepath.Join(root, "modex-host")
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	codexList := []string{
		"goals", "session_status", "plan_mode", "permission_profiles", "session_lifecycle",
		"session_rename", "projects", "project_deletion", "project_init", "references", "takeover",
		"agent_discovery", "agent_accounts", "orchestrator_config", "orchestrator_runs", "runtime_routing",
		"antigravity_session_options", "antigravity_session_modes", "antigravity_attachments",
		"antigravity_steer", "antigravity_steer_attachments", "antigravity_start_options",
		"antigravity_context_usage", "antigravity_commands", "workspace_files", "preview_tunnel",
	}
	if checkpoint.GitAvailable() {
		codexList = append(codexList, "checkpoints")
	}
	if gitpanel.Available() {
		codexList = append(codexList, "workspace_git")
	}
	codexList = append(codexList, "multi_client", "pty", "compact_history")
	if gitpanel.Available() {
		codexList = append(codexList, "worktrees")
	}
	codexList = append(codexList, "workers", "computer_use")
	codexCapsBytes, _ := json.Marshal(codexList)
	codexCaps := string(codexCapsBytes)

	opencodeList := []string{"projects_read", "projects", "project_deletion", "project_init", "session_status", "plan_mode", "permission_profiles", "native_commands"}
	if gitpanel.Available() {
		opencodeList = append(opencodeList, "workspace_git")
	}
	opencodeList = append(opencodeList, "multi_client", "pty", "compact_history")
	if gitpanel.Available() {
		opencodeList = append(opencodeList, "worktrees")
	}
	opencodeCapsBytes, _ := json.Marshal(opencodeList)
	opencodeCaps := string(opencodeCapsBytes)
	cases := []struct{ kind, attachKind, script, capabilities string }{
		{"opencode", "codex", `
import http.server, socketserver, time
class Handler(http.server.BaseHTTPRequestHandler):
 def log_message(self, *args): pass
 def do_GET(self):
  if self.path.startswith('/api/event'):
   self.send_response(200); self.send_header('Content-Type','text/event-stream'); self.end_headers()
   try:
    while True: self.wfile.write(b': keepalive\n\n'); self.wfile.flush(); time.sleep(.2)
   except Exception: pass
  else:
   body = b'[]' if self.path.startswith('/api/config') else b'{}'
   self.send_response(200); self.send_header('Content-Length',str(len(body))); self.end_headers(); self.wfile.write(body)
class Server(socketserver.ThreadingMixIn, http.server.HTTPServer): daemon_threads = True
s=Server(('127.0.0.1',0),Handler)
print('server listening on http://127.0.0.1:%d' % s.server_port,flush=True)
s.serve_forever()
`, opencodeCaps},
		{"codex", "opencode", `
import json,sys
for line in sys.stdin:
 r=json.loads(line)
 if r.get('method') != 'initialized':
  result={'config':{'model':'fixture','model_provider':'fixture'}} if r.get('method') == 'config/read' else {}
  print(json.dumps({'id':r.get('id'),'result':result}),flush=True)
`, codexCaps},
	}
	for _, tc := range cases {
		t.Run(tc.kind, func(t *testing.T) {
			dir := t.TempDir()
			fake := filepath.Join(dir, tc.kind)
			if err := os.WriteFile(fake, []byte("#!"+python+"\n"+tc.script), 0700); err != nil {
				t.Fatal(err)
			}
			state := filepath.Join(dir, "state")
			t.Cleanup(func() {
				cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				for {
					if _, err := os.Stat(filepath.Join(state, "endpoint.json")); err == nil {
						if out, err := exec.CommandContext(cleanupCtx, binary, "--stop", "--state-dir", state).CombinedOutput(); err != nil {
							t.Errorf("stop fixture supervisor: %v: %s", err, out)
						}
						return
					}
					select {
					case <-cleanupCtx.Done():
						return
					case <-time.After(50 * time.Millisecond):
					}
				}
			})
			start := exec.CommandContext(ctx, binary, "--background", "--workspace", dir, "--state-dir", state, "--backend", tc.kind, "--"+tc.kind, fake)
			if out, err := start.CombinedOutput(); err != nil {
				t.Fatalf("start: %v: %s", err, out)
			}
			attach := exec.CommandContext(ctx, binary, "--attach", "--state-dir", state, "--backend", tc.attachKind)
			stdin, err := attach.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			stdout, err := attach.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := attach.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() { attach.Process.Kill(); attach.Wait() }()
			line, err := bufio.NewReader(stdout).ReadBytes('\n')
			if err != nil {
				t.Fatal(err)
			}
			wantRuntimes := `["codex","antigravity","opencode","claude"]`
			if tc.kind == "opencode" {
				wantRuntimes = `["opencode"]`
			}
			var ready map[string]json.RawMessage
			if err := json.Unmarshal(line, &ready); err != nil || string(ready["backend"]) != `"`+tc.kind+`"` || string(ready["capabilities"]) != tc.capabilities || string(ready["runtimes"]) != wantRuntimes || string(ready["ready"]) != `true` {
				t.Fatalf("ready=%s err=%v", line, err)
			}
		})
	}
}

func TestAttachForwardsModexClientIDForImmediateHandover(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script shebang fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required for supervisor handover test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "modex-host")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	dir := t.TempDir()
	fakeCodex := filepath.Join(dir, "codex")
	script := `import json,sys
for line in sys.stdin:
 r=json.loads(line)
 if r.get('method') != 'initialized':
  result={'config':{'model':'fixture','model_provider':'fixture'}} if r.get('method') == 'config/read' else {}
  print(json.dumps({'id':r.get('id'),'result':result}),flush=True)
`
	if err := os.WriteFile(fakeCodex, []byte("#!"+python+"\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(dir, "state")
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = exec.CommandContext(cleanupCtx, binary, "--stop", "--state-dir", state).Run()
	})
	if out, err := exec.CommandContext(ctx, binary, "--background", "--workspace", dir, "--state-dir", state, "--codex", fakeCodex).CombinedOutput(); err != nil {
		t.Fatalf("start: %v: %s", err, out)
	}
	phoneA := "0123456789abcdef0123456789abcdef"
	phoneB := "fedcba9876543210fedcba9876543210"

	attach1 := exec.CommandContext(ctx, binary, "--attach", "--heartbeat", "--state-dir", state)
	attach1.Env = append(os.Environ(), "MODEX_CLIENT_ID="+phoneA)
	stdin1, _ := attach1.StdinPipe()
	stdout1, _ := attach1.StdoutPipe()
	if err := attach1.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin1.Close(); _ = attach1.Process.Kill(); _ = attach1.Wait() }()
	if _, err := bufio.NewReader(stdout1).ReadBytes('\n'); err != nil {
		t.Fatalf("attach1 ready: %v", err)
	}

	// Different phone must still be rejected while phoneA is fresh.
	attachOther := exec.CommandContext(ctx, binary, "--attach", "--heartbeat", "--state-dir", state)
	attachOther.Env = append(os.Environ(), "MODEX_CLIENT_ID="+phoneB)
	outOther, err := attachOther.CombinedOutput()
	if err == nil || !strings.Contains(string(outOther), "another client is attached") {
		t.Fatalf("expected different client rejected, err=%v out=%s", err, outOther)
	}

	// Same phoneA via MODEX_CLIENT_ID must preempt immediately (< 2s vs 15s stalePreemptAfter).
	start := time.Now()
	attach2 := exec.CommandContext(ctx, binary, "--attach", "--heartbeat", "--state-dir", state)
	attach2.Env = append(os.Environ(), "MODEX_CLIENT_ID="+phoneA)
	stdin2, _ := attach2.StdinPipe()
	stdout2, _ := attach2.StdoutPipe()
	if err := attach2.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stdin2.Close(); _ = attach2.Process.Kill(); _ = attach2.Wait() }()
	line2, err := bufio.NewReader(stdout2).ReadBytes('\n')
	if err != nil {
		t.Fatalf("attach2 ready failed: %v", err)
	}
	if !strings.Contains(string(line2), `"ready":true`) {
		t.Fatalf("expected ready reply on same-client handover, got %s", line2)
	}
	if elapsed := time.Since(start); elapsed >= 3*time.Second {
		t.Fatalf("same-client handover took %v, expected immediate preemption", elapsed)
	}
}

func TestBuiltHostMultiClientHubPTYAndWorktreeRPCs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX script shebang fixture")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	binary := filepath.Join(t.TempDir(), "modex-host")
	if out, err := exec.CommandContext(ctx, "go", "build", "-o", binary, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}

	ws := initHostTestRepo(t)
	fakeCodex := filepath.Join(t.TempDir(), "codex")
	script := `import json,sys
for line in sys.stdin:
 r=json.loads(line)
 if r.get('method') != 'initialized':
  result={'config':{'model':'fixture','model_provider':'fixture'}} if r.get('method') == 'config/read' else {}
  print(json.dumps({'id':r.get('id'),'result':result}),flush=True)
`
	if err := os.WriteFile(fakeCodex, []byte("#!"+python+"\n"+script), 0700); err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(t.TempDir(), "state")
	t.Cleanup(func() {
		stopCtx, stopCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer stopCancel()
		_ = exec.CommandContext(stopCtx, binary, "--stop", "--state-dir", state).Run()
	})
	if out, err := exec.CommandContext(ctx, binary, "--background", "--workspace", ws, "--state-dir", state, "--codex", fakeCodex).CombinedOutput(); err != nil {
		t.Fatalf("start background host: %v: %s", err, out)
	}

	ep, err := supervisor.ReadEndpoint(state)
	if err != nil {
		t.Fatalf("ReadEndpoint: %v", err)
	}

	// 1. Legacy Primary (--attach) holds legacy phone slot.
	legacyCmd := exec.CommandContext(ctx, binary, "--attach", "--heartbeat", "--state-dir", state)
	legacyIn, _ := legacyCmd.StdinPipe()
	legacyOut, _ := legacyCmd.StdoutPipe()
	if err := legacyCmd.Start(); err != nil {
		t.Fatalf("legacy attach start: %v", err)
	}
	defer func() { _ = legacyIn.Close(); _ = legacyCmd.Process.Kill(); _ = legacyCmd.Wait() }()
	legacyLines := make(chan string, 32)
	go func() {
		sc := bufio.NewScanner(legacyOut)
		for sc.Scan() {
			legacyLines <- sc.Text()
		}
		close(legacyLines)
	}()
	select {
	case line := <-legacyLines:
		if !strings.Contains(line, `"ready":true`) {
			t.Fatalf("legacy ready line=%q", line)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for legacy ready")
	}

	// 2. Simultaneously attach two Hub clients (desktop remote + tui local CLI).
	hDesktop, err := supervisor.DialHub(ctx, ep.Address, ep.Token, ep.Instance, supervisor.HubDialOptions{
		ClientID:   "desktophub00000001",
		ClientKind: "desktop",
		Heartbeat:  true,
	})
	if err != nil {
		t.Fatalf("DialHub desktop: %v", err)
	}
	defer hDesktop.Close()

	hTUI, err := supervisor.DialHub(ctx, ep.Address, ep.Token, ep.Instance, supervisor.HubDialOptions{
		ClientID:   "tuihubclient000001",
		ClientKind: "tui",
		CLI:        true,
		Heartbeat:  true,
	})
	if err != nil {
		t.Fatalf("DialHub tui: %v", err)
	}
	defer hTUI.Close()

	// Verify HubClients reports Legacy + 2 Hub sessions concurrently.
	ctrlRep, err := supervisor.ControlHello(ep, supervisor.Hello{HubClients: true}, 5*time.Second)
	if err != nil {
		t.Fatalf("ControlHello HubClients: %v", err)
	}
	if ctrlRep["count"] != float64(3) {
		t.Fatalf("expected 3 concurrent clients, got %+v", ctrlRep)
	}

	// 3. Hub TUI spawns persistent PTY -> write -> receive ephemeral term/output -> term/read -> close.
	createRaw, err := hTUI.Call(ctx, "term/create", map[string]any{
		"cwd":     ws,
		"command": []string{"sh"},
	})
	if err != nil {
		t.Fatalf("term/create over Hub: %v", err)
	}
	var createRes struct {
		Term ptybroker.SessionInfo `json:"term"`
	}
	if err := json.Unmarshal(createRaw, &createRes); err != nil || !ptybroker.ValidID(createRes.Term.TermID) {
		t.Fatalf("invalid term/create response %s: %v", createRaw, err)
	}
	termID := createRes.Term.TermID

	if _, err := hTUI.Call(ctx, "term/write", map[string]any{
		"term_id": termID,
		"data":    "echo HUB_PTY_WIRE_OK\n",
	}); err != nil {
		t.Fatalf("term/write over Hub: %v", err)
	}

	deadline := time.Now().Add(5 * time.Second)
	var liveOut string
	sawEphemeral := false
	for time.Now().Before(deadline) && !strings.Contains(liveOut, "HUB_PTY_WIRE_OK") {
		select {
		case ev, ok := <-hDesktop.Events():
			if !ok {
				t.Fatal("desktop Hub event stream closed early")
			}
			if ev.Event == "term/output" {
				if !ev.Ephemeral {
					t.Fatalf("expected ephemeral=true on term/output event: %+v", ev)
				}
				sawEphemeral = true
				var p struct {
					TermID  string `json:"term_id"`
					DataB64 string `json:"data_b64"`
				}
				_ = json.Unmarshal(ev.Params, &p)
				if p.TermID == termID {
					decoded, _ := base64.StdEncoding.DecodeString(p.DataB64)
					liveOut += string(decoded)
				}
			}
		case <-time.After(100 * time.Millisecond):
		}
	}
	if !sawEphemeral || !strings.Contains(liveOut, "HUB_PTY_WIRE_OK") {
		t.Fatalf("desktop Hub missed ephemeral PTY output; sawEphemeral=%v out=%q", sawEphemeral, liveOut)
	}

	readRaw, err := hDesktop.Call(ctx, "term/read", map[string]any{"term_id": termID, "offset": 0})
	if err != nil {
		t.Fatalf("term/read from desktop Hub: %v", err)
	}
	var rr ptybroker.ReadResult
	if err := json.Unmarshal(readRaw, &rr); err != nil {
		t.Fatal(err)
	}
	bufDecoded, _ := base64.StdEncoding.DecodeString(rr.DataB64)
	if !strings.Contains(string(bufDecoded), "HUB_PTY_WIRE_OK") {
		t.Fatalf("term/read missed marker: %q", string(bufDecoded))
	}

	if _, err := hTUI.Call(ctx, "term/close", map[string]any{"term_id": termID}); err != nil {
		t.Fatalf("term/close: %v", err)
	}

	// Ensure Legacy Primary never received any ephemeral term/output frames.
	for len(legacyLines) > 0 {
		l := <-legacyLines
		if strings.Contains(l, `"term/output"`) {
			t.Fatalf("legacy client received ephemeral term/output: %s", l)
		}
	}

	// 4. Desktop Hub queries worktrees/list on real git repo.
	wtRaw, err := hDesktop.Call(ctx, "worktrees/list", map[string]any{"workspace": ws})
	if err != nil {
		t.Fatalf("worktrees/list over Hub: %v", err)
	}
	if !strings.Contains(string(wtRaw), `"is_repo":true`) {
		t.Fatalf("unexpected worktrees/list result: %s", wtRaw)
	}
}
