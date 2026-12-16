package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worker"
	"github.com/warmdev/modex/internal/worktree"
)

type cliHubHarness struct {
	srv    *supervisor.Server
	addr   string
	token  string
	mu     sync.Mutex
	calls  []map[string]any
	handle func(method string, id any, params json.RawMessage) (any, error)
}

func startCLIHubHarness(t *testing.T) *cliHubHarness {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)

	h := &cliHubHarness{token: "cli-test-token"}
	pr, pw := io.Pipe()
	h.srv = supervisor.NewServer(ctx, h.token, "inst-cli-test", pw, cancel)

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	h.addr = ln.Addr().String()

	go func() {
		for {
			conn, aerr := ln.Accept()
			if aerr != nil {
				return
			}
			go h.srv.Handle(conn)
		}
	}()

	go func() {
		dec := json.NewDecoder(pr)
		for {
			var cmd map[string]any
			if derr := dec.Decode(&cmd); derr != nil {
				return
			}
			h.mu.Lock()
			h.calls = append(h.calls, cmd)
			fn := h.handle
			h.mu.Unlock()

			method, _ := cmd["method"].(string)
			rawParams, _ := json.Marshal(cmd["params"])
			var res any = map[string]any{"ok": true}
			var callErr error
			if fn != nil {
				res, callErr = fn(method, cmd["id"], rawParams)
			}
			reply := map[string]any{"id": cmd["id"]}
			if callErr != nil {
				reply["error"] = map[string]any{"message": callErr.Error()}
			} else {
				reply["result"] = res
			}
			b, _ := json.Marshal(reply)
			_ = h.srv.Publish(b)
		}
	}()

	return h
}

func (h *cliHubHarness) deps(stdin io.Reader, stdout, stderr *bytes.Buffer) Deps {
	return Deps{
		Dial: func(ctx context.Context, _ string, opts supervisor.HubDialOptions) (Client, supervisor.Endpoint, error) {
			if opts.ClientID == "" {
				opts.ClientID = "aabbccddeeff00112233445566778899"
			}
			hc, err := supervisor.DialHub(ctx, h.addr, h.token, "", opts)
			return hc, supervisor.Endpoint{Address: h.addr, Instance: "inst-cli-test"}, err
		},
		Stdin:       stdin,
		Stdout:      stdout,
		Stderr:      stderr,
		Getwd:       func() (string, error) { return "/repo/app", nil },
		IsTTY:       func(any) bool { return false },
		TermSize:    func(any) (int, int, error) { return 100, 30, nil },
		MakeRaw:     func(any) (any, error) { return "raw-state", nil },
		RestoreTerm: func(any, any) error { return nil },
	}
}

func TestReorderFlagsBeforeAfterPositionalAndStopAtDashDash(t *testing.T) {
	got := reorderFlags([]string{"wk_abc", "--json", "--force", "--model", "opus"}, map[string]bool{"json": true, "force": true})
	want := []string{"--json", "--force", "--model", "opus", "wk_abc"}
	if !slices.Equal(got, want) {
		t.Fatalf("reorderFlags got %v, want %v", got, want)
	}

	// Arguments after "--" stay untouched and "--" precedes pre-separator positionals
	// so flag.FlagSet consumes "--" cleanly before post-"--" dash-prefixed tokens.
	got2 := reorderFlags([]string{"--cwd", "/tmp", "--", "sh", "-c", "echo hi"}, map[string]bool{})
	want2 := []string{"--cwd", "/tmp", "--", "sh", "-c", "echo hi"}
	if !slices.Equal(got2, want2) {
		t.Fatalf("reorderFlags dash-dash got %v, want %v", got2, want2)
	}

	got3 := reorderFlags([]string{"cc:1", "--wait", "--", "-hello", "--json"}, map[string]bool{"wait": true})
	want3 := []string{"--wait", "--", "cc:1", "-hello", "--json"}
	if !slices.Equal(got3, want3) {
		t.Fatalf("reorderFlags positional-before-dash got %v, want %v", got3, want3)
	}
}

func TestCLIAgentsSessionsWorktreesWorkersJSON(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx := context.Background()

	h.handle = func(method string, _ any, rawParams json.RawMessage) (any, error) {
		switch method {
		case "agents/list":
			return map[string]any{
				"data": []map[string]any{
					{"id": "claude", "label": "Claude Code", "ready": true, "auth_summary": "Ready"},
				},
			}, nil
		case "cli/agents/check":
			return map[string]any{
				"data": []map[string]any{
					{"id": "claude", "label": "Claude Code", "ready": true},
				},
			}, nil
		case "threads/list":
			return map[string]any{
				"data": []map[string]any{
					{"id": "cc:s1", "name": "Fix Hub\x1b[31m", "workspace": "/repo/app"},
				},
			}, nil
		case "turn/start":
			go func() {
				time.Sleep(25 * time.Millisecond)
				_ = h.srv.Publish(json.RawMessage(`{"event":"item/agentMessage/delta","params":{"threadId":"cc:s1","turnId":"t-1","delta":"Done\x1b[2J!"}}`))
				_ = h.srv.Publish(json.RawMessage(`{"event":"turn/completed","params":{"threadId":"cc:s1","turn":{"id":"t-1","status":"completed"}}}`))
			}()
			return map[string]any{"turn": map[string]any{"id": "t-1"}}, nil
		case "worktrees/create":
			return map[string]any{
				"worktree": worktree.WorktreeInfo{WorktreeID: "wt_111111111111", Branch: "wt/p14", Path: "/tmp/wt_1", RepoRoot: "/repo/app", Managed: true},
			}, nil
		case "workers/spawn":
			go func() {
				time.Sleep(25 * time.Millisecond)
				b, _ := json.Marshal(map[string]any{
					"event": "worker/updated",
					"params": map[string]any{
						"worker": worker.Record{ID: "wk_1234567890ab", Agent: "claude", Status: worker.StatusCompleted, EffectiveWorkspace: "/tmp/wt_1", OutputPreview: "All green"},
					},
				})
				_ = h.srv.Publish(b)
			}()
			return map[string]any{
				"worker": worker.Record{ID: "wk_1234567890ab", Agent: "claude", Status: worker.StatusRunning, EffectiveWorkspace: "/tmp/wt_1"},
			}, nil
		case "workers/get":
			return map[string]any{
				"worker": worker.Record{ID: "wk_1234567890ab", Agent: "claude", Status: worker.StatusRunning, EffectiveWorkspace: "/tmp/wt_1"},
			}, nil
		case "workers/stop":
			return map[string]any{"worker": worker.Record{ID: "wk_1234567890ab", Status: worker.StatusInterrupted}}, nil
		default:
			return map[string]any{"ok": true, "params": json.RawMessage(rawParams)}, nil
		}
	}

	var out, errBuf bytes.Buffer
	d := h.deps(strings.NewReader(""), &out, &errBuf)

	if err := Run(ctx, []string{"agents", "list", "--json"}, d); err != nil {
		t.Fatalf("agents list --json: %v", err)
	}
	if !strings.Contains(out.String(), `"id": "claude"`) {
		t.Fatalf("unexpected agents list JSON: %s", out.String())
	}

	out.Reset()
	if err := Run(ctx, []string{"agents", "check", "claude"}, d); err != nil {
		t.Fatalf("agents check: %v", err)
	}
	if !strings.Contains(out.String(), "claude (Claude Code): ready") {
		t.Fatalf("unexpected agents check text: %s", out.String())
	}

	// Sanitization check: table strips ANSI escape sequences from remote session title.
	out.Reset()
	if err := Run(ctx, []string{"sessions", "list"}, d); err != nil {
		t.Fatalf("sessions list: %v", err)
	}
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "cc:s1") {
		t.Fatalf("sessions list unsanitized or missing ID: %q", out.String())
	}

	// sessions send --wait --json streams & awaits turn/completed.
	out.Reset()
	if err := Run(ctx, []string{"sessions", "send", "cc:s1", "hello", "world", "--wait", "--json"}, d); err != nil {
		t.Fatalf("sessions send --wait --json: %v", err)
	}
	if !strings.Contains(out.String(), `"status": "completed"`) {
		t.Fatalf("expected completed JSON, got %s", out.String())
	}

	out.Reset()
	if err := Run(ctx, []string{"wt", "create", "--branch", "wt/p14", "--json"}, d); err != nil {
		t.Fatalf("wt create: %v", err)
	}
	if !strings.Contains(out.String(), "wt_111111111111") {
		t.Fatalf("unexpected wt create output: %s", out.String())
	}

	out.Reset()
	if err := Run(ctx, []string{"workers", "spawn", "--agent", "claude", "--worktree", "--prompt", "run checks", "--wait", "--json"}, d); err != nil {
		t.Fatalf("workers spawn --wait: %v", err)
	}
	if !strings.Contains(out.String(), `"status": "completed"`) || !strings.Contains(out.String(), "All green") {
		t.Fatalf("unexpected workers spawn output: %s", out.String())
	}

	out.Reset()
	if err := Run(ctx, []string{"wk", "stop", "wk_1234567890ab", "--json"}, d); err != nil {
		t.Fatalf("wk stop (trailing flags): %v", err)
	}
	if !strings.Contains(out.String(), `"status": "interrupted"`) {
		t.Fatalf("unexpected wk stop output: %s", out.String())
	}
}

func TestCLITermAttachStreamsGapRecoveryResizeAndDetachesCleanly(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var (
		mu       sync.Mutex
		writes   []string
		resizes  []string
		rawCalls int
		restored int
	)

	h.handle = func(method string, _ any, rawParams json.RawMessage) (any, error) {
		switch method {
		case "term/resize":
			mu.Lock()
			resizes = append(resizes, string(rawParams))
			mu.Unlock()
			return map[string]any{"term_id": "tm_attach01", "cols": 120, "rows": 40}, nil
		case "term/read":
			var p struct {
				Offset uint64 `json:"offset"`
			}
			_ = json.Unmarshal(rawParams, &p)
			if p.Offset == 0 {
				return ptybroker.ReadResult{
					TermID:     "tm_attach01",
					Offset:     0,
					NextOffset: 6,
					DataB64:    base64.StdEncoding.EncodeToString([]byte("hello ")),
					Status:     "running",
				}, nil
			}
			// Catch-up for skipped gap [6..12].
			return ptybroker.ReadResult{
				TermID:     "tm_attach01",
				Offset:     6,
				NextOffset: 12,
				DataB64:    base64.StdEncoding.EncodeToString([]byte("world!")),
				Status:     "running",
			}, nil
		case "term/write":
			var p struct {
				DataB64 string `json:"data_b64"`
			}
			_ = json.Unmarshal(rawParams, &p)
			raw, _ := base64.StdEncoding.DecodeString(p.DataB64)
			mu.Lock()
			writes = append(writes, string(raw))
			mu.Unlock()
			return map[string]any{"term_id": "tm_attach01", "written": len(raw)}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	}

	inR, inW := io.Pipe()
	var out, errBuf bytes.Buffer
	d := h.deps(inR, &out, &errBuf)
	d.IsTTY = func(any) bool { return true }
	d.TermSize = func(any) (int, int, error) { return 120, 40, nil }
	d.MakeRaw = func(any) (any, error) {
		mu.Lock()
		rawCalls++
		mu.Unlock()
		return "saved-term-state", nil
	}
	d.RestoreTerm = func(_ any, st any) error {
		if st == "saved-term-state" {
			mu.Lock()
			restored++
			mu.Unlock()
		}
		return nil
	}

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"term", "attach", "tm_attach01"}, d)
	}()

	// Wait for initial resize & hello write, then simulate ephemeral gap + stdin + Ctrl+] detach.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		rCount := len(resizes)
		mu.Unlock()
		if rCount > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	// Emit gap chunk starting at offset 9 (triggers catch-up read from offset 6 -> "world!")
	_ = h.srv.Publish(json.RawMessage(`{"ephemeral":true,"event":"term/output","params":{"term_id":"tm_attach01","offset":9,"next_offset":12,"data_b64":"bGQh"}}`))
	time.Sleep(30 * time.Millisecond)

	// Send keystrokes followed by Ctrl+] (0x1d) detach.
	_, _ = inW.Write([]byte{'l', 's', '\n', 0x1d})

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("term attach failed: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("term attach did not exit cleanly on Ctrl+]")
	}
	_ = inW.Close()

	mu.Lock()
	defer mu.Unlock()
	if rawCalls != 1 || restored != 1 {
		t.Fatalf("expected raw/restore pair (1,1), got (%d,%d)", rawCalls, restored)
	}
	if !strings.Contains(out.String(), "hello world!") {
		t.Fatalf("expected gap-recovered output 'hello world!', got %q", out.String())
	}
	if !slices.Contains(writes, "ls\n") {
		t.Fatalf("expected stdin forwarded before Ctrl+], got %v", writes)
	}
}

func TestCLIEventsFiltersEphemeralAndPrefix(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx, cancel := context.WithCancel(context.Background())

	var out, errBuf bytes.Buffer
	d := h.deps(strings.NewReader(""), &out, &errBuf)

	done := make(chan error, 1)
	go func() {
		done <- Run(ctx, []string{"events", "--filter", "worker/", "--json"}, d)
	}()

	time.Sleep(40 * time.Millisecond)
	_ = h.srv.Publish(json.RawMessage(`{"ephemeral":true,"event":"term/output","params":{"term_id":"tm_1"}}`))
	_ = h.srv.Publish(json.RawMessage(`{"event":"turn/started","params":{"turnId":"t1"}}`))
	_ = h.srv.Publish(json.RawMessage(`{"event":"worker/updated","params":{"worker":{"worker_id":"wk_1"}}}`))
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("events exited with error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("events did not stop on context cancel")
	}

	got := out.String()
	if strings.Contains(got, "term/output") || strings.Contains(got, "turn/started") || !strings.Contains(got, `"event":"worker/updated"`) {
		t.Fatalf("unexpected filtered events output: %s", got)
	}
}

func TestCLISubcommandHelpExitsZeroAndPrintsDefaults(t *testing.T) {
	var out, errBuf bytes.Buffer
	d := Deps{
		Stdout: &out,
		Stderr: &errBuf,
		Stdin:  strings.NewReader(""),
	}
	if err := Run(context.Background(), []string{"workers", "spawn", "--help"}, d); err != nil {
		t.Fatalf("expected nil error on subcommand --help, got %v", err)
	}
	if !strings.Contains(out.String(), "-worktree") || !strings.Contains(out.String(), "-wait") {
		t.Fatalf("expected flag defaults in help output, got %q", out.String())
	}
}

func TestCLIDoubleDashPositionalAndTermWrite(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx := context.Background()

	var sentText string
	var termWriteB64 string
	h.handle = func(method string, _ any, rawParams json.RawMessage) (any, error) {
		switch method {
		case "turn/start":
			var p map[string]any
			_ = json.Unmarshal(rawParams, &p)
			sentText, _ = p["text"].(string)
			return map[string]any{"turn": map[string]any{"id": "t_1"}}, nil
		case "term/write":
			var p map[string]any
			_ = json.Unmarshal(rawParams, &p)
			termWriteB64, _ = p["data_b64"].(string)
			return map[string]any{"ok": true}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	}

	var out, errBuf bytes.Buffer
	d := h.deps(strings.NewReader(""), &out, &errBuf)
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "--", "-hello"}, d); err != nil {
		t.Fatalf("sessions send -- -hello: %v", err)
	}
	if sentText != "-hello" {
		t.Fatalf("expected sent text '-hello', got %q", sentText)
	}
	if err := Run(ctx, []string{"term", "write", "tm_1", "--", "-n"}, d); err != nil {
		t.Fatalf("term write -- -n: %v", err)
	}
	if termWriteB64 != "LW4=" {
		t.Fatalf("expected base64 'LW4=' for '-n', got %q", termWriteB64)
	}
}

func TestCLISteerAndInterruptIncludeTurnsAndRejectIdle(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx := context.Background()

	activeID := "turn_99"
	var readIncludeTurns bool
	var readLimit float64
	var steerTurnID, interruptTurnID string
	h.handle = func(method string, _ any, rawParams json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(rawParams, &p)
		switch method {
		case "threads/read":
			readIncludeTurns, _ = p["include_turns"].(bool)
			readLimit, _ = p["limit"].(float64)
			return map[string]any{"active_turn_id": activeID}, nil
		case "turn/steer":
			steerTurnID, _ = p["turn_id"].(string)
			return map[string]any{"turn": map[string]any{"id": steerTurnID}}, nil
		case "turn/interrupt":
			interruptTurnID, _ = p["turn_id"].(string)
			return map[string]any{"ok": true}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	}

	var out, errBuf bytes.Buffer
	d := h.deps(strings.NewReader(""), &out, &errBuf)
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "nudge", "--steer"}, d); err != nil {
		t.Fatalf("sessions send --steer: %v", err)
	}
	if !readIncludeTurns || readLimit != 1 || steerTurnID != "turn_99" {
		t.Fatalf("unexpected steer resolution: includeTurns=%v limit=%v turnID=%q", readIncludeTurns, readLimit, steerTurnID)
	}

	readIncludeTurns = false
	readLimit = 0
	if err := Run(ctx, []string{"sessions", "interrupt", "cc:1"}, d); err != nil {
		t.Fatalf("sessions interrupt: %v", err)
	}
	if !readIncludeTurns || readLimit != 1 || interruptTurnID != "turn_99" {
		t.Fatalf("unexpected interrupt resolution: includeTurns=%v limit=%v turnID=%q", readIncludeTurns, readLimit, interruptTurnID)
	}

	activeID = ""
	steerTurnID = ""
	interruptTurnID = ""
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "nudge", "--steer"}, d); err == nil {
		t.Fatal("expected error when steering without active turn")
	}
	if steerTurnID != "" {
		t.Fatalf("expected turn/steer not called when active_turn_id empty, got %q", steerTurnID)
	}
	if err := Run(ctx, []string{"sessions", "interrupt", "cc:1"}, d); err == nil {
		t.Fatal("expected error when interrupting without active turn")
	}
	if interruptTurnID != "" {
		t.Fatalf("expected turn/interrupt not called when active_turn_id empty, got %q", interruptTurnID)
	}
}

func TestCLISessionsStatusHumanAndJSON(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx := context.Background()

	h.handle = func(method string, _ any, _ json.RawMessage) (any, error) {
		if method == "threads/status" {
			return map[string]any{
				"session": map[string]any{
					"thread":             map[string]any{"id": "cc:\x1b[31m1"},
					"model":              "claude-opus",
					"collaboration_mode": "plan",
				},
				"execution_phase": "idle",
			}, nil
		}
		return map[string]any{"ok": true}, nil
	}

	var out, errBuf bytes.Buffer
	d := h.deps(strings.NewReader(""), &out, &errBuf)
	if err := Run(ctx, []string{"sessions", "status", "cc:1"}, d); err != nil {
		t.Fatalf("sessions status: %v", err)
	}
	got := out.String()
	if strings.Contains(got, "\x1b") || !strings.Contains(got, "Model:   claude-opus") || !strings.Contains(got, "Mode:    plan") {
		t.Fatalf("unexpected human sessions status output: %q", got)
	}

	out.Reset()
	if err := Run(ctx, []string{"sessions", "status", "cc:1", "--json"}, d); err != nil {
		t.Fatalf("sessions status --json: %v", err)
	}
	if !strings.Contains(out.String(), `"collaboration_mode": "plan"`) {
		t.Fatalf("expected JSON output with --json, got %s", out.String())
	}
}

func TestCLISessionsSendWithAttachImageAndFile(t *testing.T) {
	h := startCLIHubHarness(t)
	ctx := context.Background()

	dir := t.TempDir()
	imgPath := filepath.Join(dir, "clip.png")
	txtPath := filepath.Join(dir, "notes.txt")
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89,
	}
	if err := os.WriteFile(imgPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txtPath, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	var sentParams map[string]any
	h.handle = func(method string, _ any, rawParams json.RawMessage) (any, error) {
		if method == "turn/start" {
			_ = json.Unmarshal(rawParams, &sentParams)
			return map[string]any{"turn": map[string]any{"id": "t_att"}}, nil
		}
		return map[string]any{"ok": true}, nil
	}

	var out, errBuf bytes.Buffer
	d := h.deps(strings.NewReader(""), &out, &errBuf)

	// Image-only send without prompt succeeds when --attach is present.
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "--attach", imgPath}, d); err != nil {
		t.Fatalf("sessions send --attach image-only: %v", err)
	}
	rawAtts, _ := json.Marshal(sentParams["attachments"])
	if !strings.Contains(string(rawAtts), `"kind":"image"`) || !strings.Contains(string(rawAtts), "clip.png") {
		t.Fatalf("unexpected image attachments wire payload: %s", rawAtts)
	}

	// Missing attachment fails fast before RPC call.
	sentParams = nil
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "check", "--attach", filepath.Join(dir, "missing.png")}, d); err == nil {
		t.Fatal("expected error for missing --attach file")
	}
	if sentParams != nil {
		t.Fatal("turn/start should not be called when --attach file is missing")
	}

	// Non-image file sends with kind="file" alongside prompt.
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "see", "both", "--attach", imgPath, "--attach", txtPath}, d); err != nil {
		t.Fatalf("sessions send multi-attach: %v", err)
	}
	rawMulti, _ := json.Marshal(sentParams["attachments"])
	if !strings.Contains(string(rawMulti), `"kind":"image"`) || !strings.Contains(string(rawMulti), `"kind":"file"`) {
		t.Fatalf("expected both image and file kinds in payload: %s", rawMulti)
	}

	// Empty --attach "" and >8 attachments must be rejected cleanly before RPC.
	sentParams = nil
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "hi", "--attach", ""}, d); err == nil {
		t.Fatal("expected error for empty --attach flag")
	}
	manyArgs := []string{"sessions", "send", "cc:1", "hi"}
	for range 9 {
		manyArgs = append(manyArgs, "--attach", imgPath)
	}
	if err := Run(ctx, manyArgs, d); err == nil {
		t.Fatal("expected error for >8 --attach flags")
	}
	if sentParams != nil {
		t.Fatal("turn/start should not fire for invalid --attach counts/values")
	}

	// --attach + --steer combines active_turn_id resolution with attachments payload.
	var steerGotTurnID any
	var steerGotAtts any
	h.handle = func(method string, _ any, rawParams json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(rawParams, &p)
		switch method {
		case "threads/read":
			return map[string]any{"active_turn_id": "turn_steer_att"}, nil
		case "turn/steer":
			steerGotTurnID = p["turn_id"]
			steerGotAtts = p["attachments"]
			return map[string]any{"turn": map[string]any{"id": "turn_steer_att"}}, nil
		default:
			return map[string]any{"ok": true}, nil
		}
	}
	if err := Run(ctx, []string{"sessions", "send", "cc:1", "--steer", "--attach", imgPath}, d); err != nil {
		t.Fatalf("sessions send --steer --attach: %v", err)
	}
	if steerGotTurnID != "turn_steer_att" || steerGotAtts == nil {
		t.Fatalf("expected steer with turn_id and attachments, got turn_id=%v atts=%v", steerGotTurnID, steerGotAtts)
	}
}
