package claude

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
)

func writeFakeClaudeBinary(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude")
	body := `#!/usr/bin/env python3
import sys, json, os, time

args = sys.argv[1:]
if len(args) >= 2 and args[0] == "auth" and args[1] == "status":
    logged = os.environ.get("FAKE_CLAUDE_LOGGED_IN", "1") == "1"
    pdir = os.environ.get("FAKE_CLAUDE_PROJECTS_DIR", "")
    print(json.dumps({
        "loggedIn": logged,
        "authMethod": "api_key",
        "apiProvider": "firstParty",
        "projectsDirectory": pdir,
    }))
    sys.exit(0)

# Record spawn args for verification when requested
log_path = os.environ.get("FAKE_CLAUDE_ARGS_LOG", "")
if log_path:
    with open(log_path, "a") as f:
        f.write(json.dumps(args) + "\n")

perm_mode = "default"
if "--permission-mode" in args:
    idx = args.index("--permission-mode")
    if idx + 1 < len(args):
        perm_mode = args[idx + 1]

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

pending_approval_id = None
pending_mode = None

for raw in sys.stdin:
    raw = raw.strip()
    if not raw:
        continue
    msg = json.loads(raw)
    t_type = msg.get("type")
    if t_type == "control_request":
        rid = msg.get("request_id")
        req = msg.get("request", {})
        sub = req.get("subtype")
        if sub == "initialize":
            emit({
                "type": "control_response",
                "response": {
                    "subtype": "success",
                    "request_id": rid,
                    "response": {
                        "claude_code_version": "2.1.332",
                        "current_permission_mode": perm_mode,
                        "models": [
                            {"value": "default", "resolvedModel": "claude-opus-5-5", "displayName": "Default", "supportsEffort": True, "supportedEffortLevels": ["low", "medium", "high", "xhigh", "max"]},
                            {"value": "sonnet", "resolvedModel": "claude-sonnet-5-5", "displayName": "Sonnet", "supportsEffort": True, "supportedEffortLevels": ["low", "medium", "high", "max"]},
                        ],
                        "commands": [
                            {"name": "review", "description": "Review changes", "argumentHint": "[path]"},
                            {"name": "brainstorming", "description": "Brainstorm feature (user)", "argumentHint": ""},
                        ],
                    }
                }
            })
        elif sub == "set_permission_mode":
            perm_mode = req.get("mode", perm_mode)
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"mode": perm_mode}}})
        elif sub == "set_model":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"model": req.get("model", "")}}})
        elif sub == "interrupt":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"still_queued": []}}})
            emit({"type": "result", "subtype": "interrupted", "is_error": True, "duration_ms": 50, "result": "Interrupted"})
    elif t_type == "control_response":
        resp = msg.get("response", {})
        inner = resp.get("response", {})
        if pending_mode == "approval":
            behavior = inner.get("behavior")
            if behavior == "allow":
                emit({"type": "user", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_1", "content": "APPROVED_OUTPUT", "is_error": False}]}})
                emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}}})
                emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Done after approval."}}})
                emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 120, "usage": {"input_tokens": 5000, "output_tokens": 100}, "modelUsage": {"claude-opus-5-5": {"contextWindow": 1000000}}})
            else:
                emit({"type": "user", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_1", "content": "Denied", "is_error": True}]}})
                emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 90})
            pending_mode = None
        elif pending_mode == "question":
            answers = inner.get("updatedInput", {}).get("answers", {})
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text", "text": ""}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Answered: " + json.dumps(answers, sort_keys=True)}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 80})
            pending_mode = None
    elif t_type == "user":
        blocks = msg.get("message", {}).get("content", [])
        text = " ".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text")
        has_img = any(isinstance(b, dict) and b.get("type") == "image" for b in blocks)
        if "TRIGGER_CRASH" in text:
            sys.stderr.write("fatal simulated crash\n")
            sys.stderr.flush()
            sys.exit(2)
        elif "TRIGGER_APPROVAL" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_1", "name": "Bash"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": "{\"command\":\"echo ok\"}"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            pending_mode = "approval"
            emit({
                "type": "control_request",
                "request_id": "ctrl-approve-1",
                "request": {
                    "subtype": "can_use_tool",
                    "tool_name": "Bash",
                    "display_name": "Bash",
                    "description": "echo ok",
                    "input": {"command": "echo ok"},
                    "tool_use_id": "tu_1",
                }
            })
        elif "TRIGGER_QUESTION" in text:
            pending_mode = "question"
            emit({
                "type": "control_request",
                "request_id": "ctrl-q-1",
                "request": {
                    "subtype": "can_use_tool",
                    "tool_name": "AskUserQuestion",
                    "input": {
                        "questions": [{
                            "question": "Pick database?",
                            "header": "DB",
                            "options": [
                                {"label": "SQLite", "description": "Embedded"},
                                {"label": "Postgres", "description": "Server"},
                            ]
                        }]
                    },
                    "tool_use_id": "tu_q1",
                }
            })
        else:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "thinking", "thinking": ""}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": "Planning edit"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 1, "content_block": {"type": "tool_use", "id": "tu_e1", "name": "Edit"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 1, "delta": {"type": "input_json_delta", "partial_json": "{\"file_path\":\"main.go\",\"old_string\":\"a\",\"new_string\":\"b\"}"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 1}})
            emit({"type": "user", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_e1", "content": "ok", "is_error": False}]}})
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 2, "content_block": {"type": "text", "text": ""}}})
            reply = "Image received! " if has_img else ""
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 2, "delta": {"type": "text_delta", "text": reply + "Hello from Claude"}}})
            emit({"type": "stream_event", "event": {"type": "message_delta", "usage": {"input_tokens": 10000, "cache_read_input_tokens": 2000, "output_tokens": 50}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 250, "usage": {"input_tokens": 10000, "cache_read_input_tokens": 2000, "output_tokens": 50}, "modelUsage": {"claude-opus-5-5": {"contextWindow": 1000000}}})
`
	if err := os.WriteFile(script, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	return script
}

type hookRecorder struct {
	mu      sync.Mutex
	started []execution.TurnEvent
	ended   []execution.TurnEvent
}

func (h *hookRecorder) BeforeTurnStart(_ context.Context, ev execution.TurnEvent) error {
	h.mu.Lock()
	h.started = append(h.started, ev)
	h.mu.Unlock()
	return nil
}

func (h *hookRecorder) AfterTurnComplete(_ context.Context, ev execution.TurnEvent) {
	h.mu.Lock()
	h.ended = append(h.ended, ev)
	h.mu.Unlock()
}

func TestRouterEndToEndStreamingApprovalsQuestionsModesAndLifecycle(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	stateDir := filepath.Join(dir, "state")
	projectsDir := filepath.Join(dir, "projects")
	argsLog := filepath.Join(dir, "args.log")
	fakeBin := writeFakeClaudeBinary(t, dir)

	t.Setenv("FAKE_CLAUDE_LOGGED_IN", "1")
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", projectsDir)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", argsLog)

	r := New(context.Background(), fakeBin, ws, stateDir)
	defer r.Close()
	r.SetProjectsDir(projectsDir)
	hooks := &hookRecorder{}
	coord := execution.NewCoordinator(execution.WithHooks(hooks))
	r.SetExecutionCoordinator(coord)

	// 1. Readiness checks auth status JSON cleanly.
	ready := r.Readiness(context.Background(), ws)
	if ready["ready"] != true {
		t.Fatalf("expected ready=true, got %+v", ready)
	}
	t.Setenv("FAKE_CLAUDE_LOGGED_IN", "0")
	rNotReady := New(context.Background(), fakeBin, ws, t.TempDir())
	defer rNotReady.Close()
	if res := rNotReady.Readiness(context.Background(), ws); res["ready"] != false {
		t.Fatalf("expected ready=false when loggedIn=false, got %+v", res)
	}
	t.Setenv("FAKE_CLAUDE_LOGGED_IN", "1")

	// 2. Models & commands from initialize.
	modelsRaw, err := r.Models(context.Background(), ws)
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	mb, _ := json.Marshal(modelsRaw)
	if !strings.Contains(string(mb), "claude-opus-5-5") || !strings.Contains(string(mb), `"xhigh"`) {
		t.Fatalf("unexpected models payload: %s", mb)
	}

	// 3. Create thread + event collector.
	var (
		evMu    sync.Mutex
		events  []string
		decCh   = make(chan map[string]any, 4)
		doneCh  = make(chan map[string]any, 4)
		diffCh  = make(chan json.RawMessage, 4)
		usageCh = make(chan json.RawMessage, 4)
	)
	emit := func(method string, params json.RawMessage) {
		evMu.Lock()
		events = append(events, method)
		evMu.Unlock()
		switch method {
		case "decision/required":
			var m map[string]any
			_ = json.Unmarshal(params, &m)
			decCh <- m
		case "turn/completed":
			var m map[string]any
			_ = json.Unmarshal(params, &m)
			doneCh <- m
		case "item/fileChange/patchUpdated":
			diffCh <- params
		case "thread/tokenUsage/updated":
			usageCh <- params
		}
	}

	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		if !handled {
			t.Fatalf("expected %s to be handled", method)
		}
		return res, err
	}

	started, err := call("threads/start", map[string]any{
		"agent":           "claude",
		"workspace":       ws,
		"model":           "default",
		"effort":          "high",
		"permission_mode": "workspace-write",
	})
	if err != nil {
		t.Fatalf("threads/start: %v", err)
	}
	sb, _ := json.Marshal(started)
	var startResp struct {
		Thread struct {
			ID string `json:"id"`
		} `json:"thread"`
		PermissionProfile string `json:"permission_profile"`
	}
	_ = json.Unmarshal(sb, &startResp)
	tid := startResp.Thread.ID
	if !strings.HasPrefix(tid, "cc:") || startResp.PermissionProfile != ":workspace" {
		t.Fatalf("unexpected start response: %s", sb)
	}

	// 4. threads/commands returns commands & skills.
	cmds, err := call("threads/commands", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil {
		t.Fatalf("threads/commands: %v", err)
	}
	cb, _ := json.Marshal(cmds)
	if !strings.Contains(string(cb), `"review"`) || !strings.Contains(string(cb), `"brainstorming"`) {
		t.Fatalf("unexpected commands: %s", cb)
	}

	// 5. Turn 1: streaming thinking + Edit diff + text + PNG attachment + live token usage + Coordinator hooks!
	pngPath := filepath.Join(dir, "shot.png")
	// Minimal valid PNG header so http.DetectContentType detects image/png.
	pngBytes := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 13, 'I', 'H', 'D', 'R'}
	if err := os.WriteFile(pngPath, pngBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := call("turn/start", map[string]any{
		"thread_id":   tid,
		"workspace":   ws,
		"text":        "Edit main.go",
		"attachments": []map[string]string{{"path": pngPath, "kind": "image"}},
	}); err != nil {
		t.Fatalf("turn/start 1: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for turn 1 completion")
	}
	select {
	case rawDiff := <-diffCh:
		if !strings.Contains(string(rawDiff), "+b") {
			t.Fatalf("unexpected diff event: %s", rawDiff)
		}
	case <-time.After(time.Second):
		t.Fatal("expected item/fileChange/patchUpdated for Edit tool")
	}
	select {
	case rawUsage := <-usageCh:
		if !strings.Contains(string(rawUsage), `"totalTokens":12000`) {
			t.Fatalf("unexpected live usage event: %s", rawUsage)
		}
	case <-time.After(time.Second):
		t.Fatal("expected thread/tokenUsage/updated event")
	}
	hooks.mu.Lock()
	if len(hooks.started) != 1 || len(hooks.ended) != 1 {
		t.Fatalf("expected coordinator BeforeTurnStart/AfterTurnComplete hooks, got start=%d end=%d", len(hooks.started), len(hooks.ended))
	}
	hooks.mu.Unlock()

	// 6. threads/status reports context usage & permission profile; threads/mode switches to plan & back.
	stRes, err := call("threads/status", map[string]any{"thread_id": tid, "workspace": ws})
	if err != nil {
		t.Fatalf("threads/status: %v", err)
	}
	stb, _ := json.Marshal(stRes)
	if !strings.Contains(string(stb), `"modelContextWindow":1000000`) {
		t.Fatalf("unexpected threads/status: %s", stb)
	}
	if _, err := call("threads/mode", map[string]any{"thread_id": tid, "workspace": ws, "mode": "plan", "model": "sonnet"}); err != nil {
		t.Fatalf("threads/mode plan: %v", err)
	}
	if _, err := call("threads/mode", map[string]any{"thread_id": tid, "workspace": ws, "mode": "default"}); err != nil {
		t.Fatalf("threads/mode default: %v", err)
	}

	// 7. Turn 2: interactive approval via can_use_tool + client/attached replay!
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "TRIGGER_APPROVAL"}); err != nil {
		t.Fatalf("turn/start approval: %v", err)
	}
	var dec map[string]any
	select {
	case dec = <-decCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for decision/required approval")
	}
	decID, _ := dec["decision_id"].(string)
	if !strings.HasPrefix(decID, decisionPrefix) || dec["method"] != "item/commandExecution/requestApproval" {
		t.Fatalf("unexpected approval event: %+v", dec)
	}
	if !r.HasPendingDecision(tid) {
		t.Fatal("expected HasPendingDecision=true while approval pending")
	}
	// Approve once!
	if _, err := call("decision/respond", map[string]any{
		"decision_id": decID,
		"response":    map[string]any{"decision": "accept"},
	}); err != nil {
		t.Fatalf("decision/respond accept: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approval turn completion")
	}

	// 8. Turn 3: AskUserQuestion interactive form!
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "TRIGGER_QUESTION"}); err != nil {
		t.Fatalf("turn/start question: %v", err)
	}
	select {
	case dec = <-decCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for AskUserQuestion decision")
	}
	if dec["method"] != "item/tool/requestUserInput" {
		t.Fatalf("expected requestUserInput, got %+v", dec)
	}
	qDecID, _ := dec["decision_id"].(string)
	if _, err := call("decision/respond", map[string]any{
		"decision_id": qDecID,
		"response": map[string]any{
			"answers": map[string]any{"q0": map[string]any{"answers": []string{"SQLite"}}},
		},
	}); err != nil {
		t.Fatalf("decision/respond question: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for question turn completion")
	}

	// 8b. Interrupt while approval is pending resolves decision & completes turn cleanly.
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "TRIGGER_APPROVAL"}); err != nil {
		t.Fatalf("turn/start interrupt: %v", err)
	}
	select {
	case <-decCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approval before interrupt")
	}
	if _, err := call("turn/interrupt", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("turn/interrupt: %v", err)
	}
	select {
	case res := <-doneCh:
		turnObj, _ := res["turn"].(map[string]any)
		if turnObj["status"] != "interrupted" && turnObj["status"] != "completed" {
			t.Fatalf("unexpected status after interrupt: %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for interrupted turn/completed")
	}
	if r.HasPendingDecision(tid) {
		t.Fatal("expected pending decision cleared after turn/interrupt")
	}

	// Verify threads/read includes pagination + O(1) prompt_anchor back to TRIGGER_QUESTION -> SQLite!
	readRes, err := call("threads/read", map[string]any{"thread_id": tid, "workspace": ws, "include_turns": true, "limit": 2})
	if err != nil {
		t.Fatalf("threads/read: %v", err)
	}
	rb, _ := json.Marshal(readRes)
	var paged struct {
		PromptAnchor *promptAnchor `json:"prompt_anchor"`
	}
	_ = json.Unmarshal(rb, &paged)
	if paged.PromptAnchor == nil || paged.PromptAnchor.Preview != "TRIGGER_QUESTION" {
		t.Fatalf("expected prompt_anchor pointing to TRIGGER_QUESTION, got %s", rb)
	}
	jumpedRes, err := call("threads/read", map[string]any{"thread_id": tid, "workspace": ws, "include_turns": true, "limit": 2, "cursor": paged.PromptAnchor.Cursor})
	if err != nil {
		t.Fatalf("threads/read jumped: %v", err)
	}
	jb, _ := json.Marshal(jumpedRes)
	if !strings.Contains(string(jb), `SQLite`) {
		t.Fatalf("expected jumped O(1) page to include SQLite answer, got %s", jb)
	}

	// 9. Switching to :danger-full-access respawns worker with --allow-dangerously-skip-permissions!
	if _, err := call("threads/permissions", map[string]any{"thread_id": tid, "workspace": ws, "profile": ":danger-full-access"}); err != nil {
		t.Fatalf("threads/permissions full: %v", err)
	}

	// 10. NativeCLI descriptor stops warm worker cleanly and ReleaseNativeCLI unlocks!
	desc, err := r.NativeCLI(context.Background(), ws, tid)
	if err != nil {
		t.Fatalf("NativeCLI: %v", err)
	}
	if desc["permission_mode"] != "bypassPermissions" || !validUUID(desc["session_id"]) {
		t.Fatalf("unexpected NativeCLI descriptor: %+v", desc)
	}
	r.ReleaseNativeCLI(ws, tid)

	// 11. Unexpected process crash during active turn fails cleanly (never stuck!).
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "TRIGGER_CRASH"}); err != nil {
		t.Fatalf("turn/start crash: %v", err)
	}
	select {
	case res := <-doneCh:
		turnObj, _ := res["turn"].(map[string]any)
		if turnObj["status"] != "failed" {
			t.Fatalf("expected failed turn on process crash, got %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for crash turn/completed")
	}
	if r.IsThreadBusy(tid) {
		t.Fatal("thread remained busy after worker crash")
	}
	rawArgs, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(rawArgs), "--allow-dangerously-skip-permissions") {
		t.Fatalf("expected --allow-dangerously-skip-permissions on bypass respawn, args=%s", rawArgs)
	}

	// 12. Lifecycle: rename, archive, unarchive, fork, delete.
	if _, err := call("threads/rename", map[string]any{"thread_id": tid, "workspace": ws, "name": "Renamed CC"}); err != nil {
		t.Fatalf("threads/rename: %v", err)
	}
	if _, err := call("threads/archive", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("threads/archive: %v", err)
	}
	if _, err := call("threads/unarchive", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("threads/unarchive: %v", err)
	}
	if _, err := call("threads/fork", map[string]any{"thread_id": tid, "workspace": ws}); err != nil {
		t.Fatalf("threads/fork: %v", err)
	}
	if _, err := call("threads/delete", map[string]any{"thread_id": tid, "workspace": ws, "confirm": true}); err != nil {
		t.Fatalf("threads/delete: %v", err)
	}
	if _, err := call("threads/read", map[string]any{"thread_id": tid, "workspace": ws}); err == nil {
		t.Fatal("expected deleted thread to fail threads/read")
	}
}

func TestLiveReadOnlyClaudeHostSmoke(t *testing.T) {
	if os.Getenv("MODEX_LIVE_CLAUDE_SMOKE") != "1" {
		t.Skip("set MODEX_LIVE_CLAUDE_SMOKE=1 to run read-only live claude host smoke")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	ws, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	r := New(ctx, "claude", ws, "")
	defer r.Close()

	ready := r.Readiness(ctx, ws)
	t.Logf("readiness=%+v", ready)
	if ready["ready"] != true {
		t.Fatalf("expected live claude ready=true, got %+v", ready)
	}
	if err := r.DiscoverThreads(ctx, ws, true); err != nil {
		t.Fatalf("DiscoverThreads: %v", err)
	}
	threads := r.Threads()
	projs, _ := r.DiscoverProjects(ctx)
	t.Logf("discovered threads=%d projects=%d", len(threads), len(projs))
	models, err := r.Models(ctx, ws)
	if err != nil {
		t.Fatalf("Models: %v", err)
	}
	mb, _ := json.Marshal(models)
	if !strings.Contains(string(mb), `"supportedReasoningEfforts"`) {
		t.Fatalf("unexpected live models: %s", mb)
	}
	if len(threads) > 0 {
		id := threads[0]["id"].(string)
		tws := threads[0]["cwd"].(string)
		rp, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": tws, "include_turns": true, "limit": 5})
		res, handled, err := r.Handle(ctx, bridge.Command{Method: "threads/read", Params: rp}, nil)
		if !handled || err != nil {
			t.Fatalf("live threads/read failed: handled=%v err=%v", handled, err)
		}
		rb, _ := json.Marshal(res)
		t.Logf("live threads/read id=%s bytes=%d", id, len(rb))
		cp, _ := json.Marshal(map[string]any{"thread_id": id, "workspace": tws})
		cres, _, cerr := r.Handle(ctx, bridge.Command{Method: "threads/commands", Params: cp}, nil)
		if cerr != nil {
			t.Fatalf("live threads/commands: %v", cerr)
		}
		cb, _ := json.Marshal(cres)
		t.Logf("live threads/commands bytes=%d", len(cb))
	}
}
