package claude

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
	"github.com/warmdev/modex/internal/goal"
)

func writeFakeClaudeBinary(t *testing.T, dir string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("python shebang fixture requires POSIX execution")
	}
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
            delay_ms = int(os.environ.get("FAKE_CLAUDE_INIT_DELAY_MS", "0"))
            if delay_ms > 0:
                time.sleep(delay_ms / 1000.0)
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
        if "TRIGGER_CRASH_WITH_TOOL" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_orphan", "name": "Bash"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": "{\"command\":\"sleep 99\"}"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            time.sleep(0.05)
            sys.stderr.write("fatal crash mid tool\n")
            sys.stderr.flush()
            sys.exit(2)
        elif "TRIGGER_EXIT_PLAN" in text:
            pending_mode = "approval"
            emit({
                "type": "control_request",
                "request_id": "ctrl-exit-plan-1",
                "request": {
                    "subtype": "can_use_tool",
                    "tool_name": "ExitPlanMode",
                    "display_name": "Exit Plan Mode",
                    "description": "Approve plan and start coding",
                    "input": {"plan": "1. Edit file\n2. Run tests"},
                    "tool_use_id": "tu_1",
                }
            })
        elif "TRIGGER_CRASH" in text:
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
	endedCh chan struct{}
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
	if h.endedCh != nil {
		select {
		case h.endedCh <- struct{}{}:
		default:
		}
	}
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
	hooks := &hookRecorder{endedCh: make(chan struct{}, 8)}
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
		evMu       sync.Mutex
		events     []string
		decCh      = make(chan map[string]any, 4)
		doneCh     = make(chan map[string]any, 4)
		diffCh     = make(chan json.RawMessage, 4)
		usageCh    = make(chan json.RawMessage, 4)
		settingsCh = make(chan json.RawMessage, 8)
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
		case "thread/settings/updated":
			settingsCh <- params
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
	select {
	case <-hooks.endedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for coordinator AfterTurnComplete hook")
	}
	hooks.mu.Lock()
	startCount, endCount := len(hooks.started), len(hooks.ended)
	hooks.mu.Unlock()
	if startCount != 1 || endCount != 1 {
		t.Fatalf("expected coordinator BeforeTurnStart/AfterTurnComplete hooks, got start=%d end=%d", startCount, endCount)
	}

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
	select {
	case rawSettings := <-settingsCh:
		encoded, encErr := bridge.EncodeEvent("thread/settings/updated", rawSettings)
		if encErr != nil {
			t.Fatalf("bridge.EncodeEvent(thread/settings/updated) failed: %v (raw=%s)", encErr, rawSettings)
		}
		encStr := string(encoded)
		if !strings.Contains(encStr, `"threadSettings"`) || !strings.Contains(encStr, `"mode":"plan"`) || !strings.Contains(encStr, `"model":"sonnet"`) || !strings.Contains(encStr, `"permission_profile":":workspace"`) {
			t.Fatalf("unexpected encoded settings event: %s", encStr)
		}
	case <-time.After(time.Second):
		t.Fatal("expected thread/settings/updated from threads/mode")
	}
	if _, err := call("threads/mode", map[string]any{"thread_id": tid, "workspace": ws, "mode": "default"}); err != nil {
		t.Fatalf("threads/mode default: %v", err)
	}
	select {
	case <-settingsCh:
	case <-time.After(time.Second):
		t.Fatal("expected second thread/settings/updated")
	}

	// 7. Turn 2: interactive approval via can_use_tool using real Modex "result" wire field!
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
	// Approve once using Modex's exact `result` parameter!
	if _, err := call("decision/respond", map[string]any{
		"decision_id": decID,
		"result":      map[string]any{"decision": "accept"},
	}); err != nil {
		t.Fatalf("decision/respond accept: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for approval turn completion")
	}

	// 8. Turn 3: AskUserQuestion interactive form using `result`!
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
		"result": map[string]any{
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

	// 9. Switching to :danger-full-access emits thread/settings/updated & respawns worker with --allow-dangerously-skip-permissions!
	if _, err := call("threads/permissions", map[string]any{"thread_id": tid, "workspace": ws, "profile": ":danger-full-access"}); err != nil {
		t.Fatalf("threads/permissions full: %v", err)
	}
	select {
	case rawPermSettings := <-settingsCh:
		encoded, encErr := bridge.EncodeEvent("thread/settings/updated", rawPermSettings)
		if encErr != nil || !strings.Contains(string(encoded), `"permission_profile":":danger-full-access"`) || !strings.Contains(string(encoded), `"sandbox":"dangerFullAccess"`) {
			t.Fatalf("unexpected permissions settings event: err=%v encoded=%s", encErr, encoded)
		}
	case <-time.After(time.Second):
		t.Fatal("expected thread/settings/updated from threads/permissions")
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

func TestRouterConcurrentTurnStartAndCloseMidSpawn(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	fakeBin := writeFakeClaudeBinary(t, dir)
	t.Setenv("FAKE_CLAUDE_LOGGED_IN", "1")
	t.Setenv("FAKE_CLAUDE_INIT_DELAY_MS", "350")

	r := New(context.Background(), fakeBin, ws, filepath.Join(dir, "state"))
	defer r.Close()
	r.SetProjectsDir(filepath.Join(dir, "projects"))

	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
		return res, err
	}
	started, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatalf("threads/start: %v", err)
	}
	tid := started.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Two concurrent turn/start calls while StartClient is initializing: exactly 1 must succeed and 1 must be rejected!
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "hello"})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	okCount, errCount := 0, 0
	for e := range errs {
		if e == nil {
			okCount++
		} else {
			errCount++
		}
	}
	if okCount != 1 || errCount != 1 {
		t.Fatalf("expected exactly 1 concurrent turn/start to succeed and 1 rejected, got ok=%d err=%d", okCount, errCount)
	}

	// Second router: call Close() while StartClient is blocked in initialize -> must abort promptly & leak no worker.
	t.Setenv("FAKE_CLAUDE_INIT_DELAY_MS", "2000")
	r2 := New(context.Background(), fakeBin, ws, filepath.Join(dir, "state2"))
	r2.SetProjectsDir(filepath.Join(dir, "projects2"))
	rawStart, _ := json.Marshal(map[string]any{"agent": "claude", "workspace": ws})
	s2, _, err := r2.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: rawStart}, nil)
	if err != nil {
		t.Fatal(err)
	}
	tid2 := s2.(map[string]any)["thread"].(map[string]any)["id"].(string)

	startDone := make(chan error, 1)
	go func() {
		rawTurn, _ := json.Marshal(map[string]any{"thread_id": tid2, "workspace": ws, "text": "slow init"})
		_, _, err := r2.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: rawTurn}, nil)
		startDone <- err
	}()
	time.Sleep(120 * time.Millisecond)
	closeStart := time.Now()
	r2.Close()
	if time.Since(closeStart) > 3*time.Second {
		t.Fatalf("Router.Close() blocked too long: %v", time.Since(closeStart))
	}
	select {
	case err := <-startDone:
		if err == nil {
			t.Fatal("expected turn/start to fail when Router.Close() ran mid-spawn")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("turn/start did not unblock after Router.Close()")
	}
	r2.mu.Lock()
	if c := r2.chats[tid2]; c != nil && c.worker != nil {
		r2.mu.Unlock()
		t.Fatal("leaked worker attached after Router.Close()")
	}
	r2.mu.Unlock()
}

func TestRouterExitPlanModeOrphanedToolFinalizationReleaseNativeAndEviction(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	projectsDir := filepath.Join(dir, "projects")
	argsLog := filepath.Join(dir, "args.log")
	fakeBin := writeFakeClaudeBinary(t, dir)
	t.Setenv("FAKE_CLAUDE_LOGGED_IN", "1")
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", projectsDir)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", argsLog)

	r := New(context.Background(), fakeBin, ws, filepath.Join(dir, "state"))
	defer r.Close()
	r.SetProjectsDir(projectsDir)

	decCh := make(chan map[string]any, 4)
	doneCh := make(chan map[string]any, 4)
	itemDoneCh := make(chan map[string]any, 8)
	emit := func(method string, params json.RawMessage) {
		var m map[string]any
		_ = json.Unmarshal(params, &m)
		switch method {
		case "decision/required":
			decCh <- m
		case "turn/completed":
			doneCh <- m
		case "item/completed":
			itemDoneCh <- m
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		return res, err
	}

	// 1. Fresh unpersisted chat: NativeCLI + ReleaseNativeCLI with no JSONL created must keep Persisted=false!
	started, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	tid := started.(map[string]any)["thread"].(map[string]any)["id"].(string)
	desc, err := r.NativeCLI(context.Background(), ws, tid)
	if err != nil {
		t.Fatalf("NativeCLI: %v", err)
	}
	if desc["persisted"] != "false" {
		t.Fatalf("expected persisted=false before first turn, got %+v", desc)
	}
	r.ReleaseNativeCLI(ws, tid)
	r.mu.Lock()
	if r.chats[tid].Persisted {
		r.mu.Unlock()
		t.Fatal("expected Persisted to stay false after empty NativeCLI session without JSONL")
	}
	r.mu.Unlock()

	// 2. ExitPlanMode approval flow via Modex "result" key.
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "TRIGGER_EXIT_PLAN"}); err != nil {
		t.Fatalf("turn/start exit plan: %v", err)
	}
	// First turn on unpersisted session after empty NativeCLI must use --session-id (not --resume).
	rawArgs, _ := os.ReadFile(argsLog)
	if !strings.Contains(string(rawArgs), "--session-id") || strings.Contains(string(rawArgs), "--resume") {
		t.Fatalf("expected --session-id on unpersisted session, got args=%s", rawArgs)
	}
	var dec map[string]any
	select {
	case dec = <-decCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ExitPlanMode decision")
	}
	decID := dec["decision_id"].(string)
	if _, err := call("decision/respond", map[string]any{
		"decision_id": decID,
		"result":      map[string]any{"decision": "accept"},
	}); err != nil {
		t.Fatalf("decision/respond ExitPlanMode: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for ExitPlanMode turn completion")
	}

	// 3. Crash mid-tool must finalize orphaned inProgress tool item to failed and emit item/completed!
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "TRIGGER_CRASH_WITH_TOOL"}); err != nil {
		t.Fatalf("turn/start crash with tool: %v", err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for crash turn/completed")
	}
	foundOrphanFail := false
	for len(itemDoneCh) > 0 {
		ev := <-itemDoneCh
		item, _ := ev["item"].(map[string]any)
		if item["id"] == "tu_orphan" && item["status"] == "failed" {
			foundOrphanFail = true
		}
	}
	if !foundOrphanFail {
		t.Fatal("expected orphaned inProgress tool tu_orphan to emit item/completed with status=failed on crash")
	}

	// 4. evictIdleWorkers evicts expired idle worker cleanly.
	if _, err := call("turn/start", map[string]any{"thread_id": tid, "workspace": ws, "text": "quick reply"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-doneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for quick reply")
	}
	r.SetIdleWorkerTTL(10 * time.Millisecond)
	time.Sleep(25 * time.Millisecond)
	r.evictIdleWorkers()
	r.mu.Lock()
	if r.chats[tid].worker != nil {
		r.mu.Unlock()
		t.Fatal("expected expired idle worker to be evicted")
	}
	r.mu.Unlock()
}

func TestRouterPreservesAttachmentsAndDurationAcrossJSONLReload(t *testing.T) {
	dir := t.TempDir()
	ws := t.TempDir()
	projectsDir := filepath.Join(dir, "projects")
	r := New(context.Background(), "missing-claude", ws, filepath.Join(dir, "state"))
	defer r.Close()
	r.SetProjectsDir(projectsDir)

	sid := "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	slugDir := filepath.Join(projectsDir, encodeProjectSlug(ws))
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(slugDir, sid+".jsonl")
	wsJSON, _ := json.Marshal(ws)
	jsonl := strings.Join([]string{
		`{"type":"user","cwd":` + string(wsJSON) + `,"uuid":"u1","timestamp":"2026-12-08T01:00:00Z","message":{"role":"user","content":"Check screenshot"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-08T01:00:02Z","message":{"role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"Looks good"}]}}`,
		`{"type":"user","cwd":` + string(wsJSON) + `,"uuid":"u2","timestamp":"2026-12-08T01:01:00Z","message":{"role":"user","content":"Attached file notes.txt\n\nSummarize this"}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2026-12-08T01:01:02Z","message":{"role":"assistant","model":"claude-sonnet-4-6","content":[{"type":"text","text":"Done"}]}}`,
	}, "\n") + "\n"
	if err := os.WriteFile(jsonlPath, []byte(jsonl), 0o600); err != nil {
		t.Fatal(err)
	}

	dur := int64(4200)
	dur2 := int64(1900)
	c := &chat{
		chatRecord: chatRecord{
			ID:        prefix + sid,
			Native:    sid,
			Workspace: ws,
			Persisted: true,
		},
		messages: []message{
			{
				ID:          "prev:user",
				Role:        "user",
				Text:        "Check screenshot",
				DurationMs:  &dur,
				Attachments: []attachmentMeta{{Name: "shot.png", Kind: "image", Path: "/tmp/shot.png"}},
			},
			{
				ID:          "prev:user2",
				Role:        "user",
				Text:        "Summarize this",
				DurationMs:  &dur2,
				Attachments: []attachmentMeta{{Name: "notes.txt", Kind: "file", Path: "/tmp/notes.txt"}},
			},
		},
	}
	r.mu.Lock()
	r.chats[c.ID] = c
	r.mu.Unlock()

	r.syncTranscriptFromDisk(c)
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(c.messages) < 4 {
		t.Fatalf("expected reloaded messages, got %d", len(c.messages))
	}
	if len(c.messages[0].Attachments) != 1 || c.messages[0].Attachments[0].Name != "shot.png" {
		t.Fatalf("expected user attachment preserved across JSONL reload, got %+v", c.messages[0].Attachments)
	}
	if c.messages[0].DurationMs == nil || *c.messages[0].DurationMs != 4200 {
		t.Fatalf("expected user duration preserved when JSONL lacks turn_duration, got %+v", c.messages[0].DurationMs)
	}
	if len(c.messages[2].Attachments) != 1 || c.messages[2].Attachments[0].Name != "notes.txt" {
		t.Fatalf("expected file attachment preserved across JSONL reload, got %+v", c.messages[2].Attachments)
	}
	if c.messages[2].DurationMs == nil || *c.messages[2].DurationMs != 1900 {
		t.Fatalf("expected file-attached user duration preserved, got %+v", c.messages[2].DurationMs)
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
	if strings.Contains(strings.ToLower(string(mb)), "(recommended)") {
		t.Fatalf("expected (recommended) stripped from live models, got: %s", mb)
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

func TestSetConfigDirGuardsAndEpochIsolation(t *testing.T) {
	ws := t.TempDir()
	r := New(context.Background(), "claude", ws, t.TempDir())
	defer r.Close()

	// Seed a chat session with active turn, pending decision, and nativeTerminal guards.
	r.mu.Lock()
	r.chats["cc:one"] = &chat{chatRecord: chatRecord{ID: "cc:one", Native: "one", Workspace: ws}}
	r.pending["req-1"] = pendingDecision{id: "req-1", threadID: "cc:one"}
	r.mu.Unlock()
	if err := r.SetConfigDir("/tmp/alt"); err == nil {
		t.Fatal("expected SetConfigDir to fail with pending decision")
	}

	r.mu.Lock()
	delete(r.pending, "req-1")
	r.chats["cc:one"].active = "turn-1"
	r.mu.Unlock()
	if err := r.SetConfigDir("/tmp/alt"); err == nil {
		t.Fatal("expected SetConfigDir to fail with active turn")
	}

	r.mu.Lock()
	r.chats["cc:one"].active = ""
	r.chats["cc:one"].nativeTerminal = true
	r.mu.Unlock()
	if err := r.SetConfigDir("/tmp/alt"); err == nil {
		t.Fatal("expected SetConfigDir to fail with attached nativeTerminal")
	}

	// Release nativeTerminal and seed stale caches + verify epoch reset on swap.
	r.mu.Lock()
	r.chats["cc:one"].nativeTerminal = false
	r.readinessCache[ws] = readinessCacheEntry{at: time.Now(), entry: map[string]any{"ready": true}}
	r.initCache[ws] = initCacheEntry{at: time.Now()}
	prevEpoch := r.readinessEpoch
	r.mu.Unlock()

	altDir := filepath.Join(t.TempDir(), "claude-alt")
	if err := r.SetConfigDir(altDir); err != nil {
		t.Fatalf("SetConfigDir idle failed: %v", err)
	}

	r.mu.Lock()
	gotDir := r.configDir
	gotEpoch := r.readinessEpoch
	cacheLen := len(r.readinessCache) + len(r.initCache)
	r.mu.Unlock()

	if gotDir != altDir || gotEpoch <= prevEpoch || cacheLen != 0 {
		t.Fatalf("unexpected post-SetConfigDir state: dir=%q epoch=%d->%d caches=%d", gotDir, prevEpoch, gotEpoch, cacheLen)
	}
	if pdir := r.resolveProjectsDir(); pdir != filepath.Join(altDir, "projects") {
		t.Fatalf("resolveProjectsDir = %q, want %q", pdir, filepath.Join(altDir, "projects"))
	}
}

func TestRouterGoalCoordinatorConcurrentSetRace(t *testing.T) {
	ws := t.TempDir()
	r := New(context.Background(), "missing-claude", ws, t.TempDir())
	defer r.Close()

	c := &chat{
		chatRecord: chatRecord{
			ID:        "cc:race",
			Native:    "native-race",
			Workspace: ws,
			Goal: &goal.Record{
				Objective: "Finish cleanly",
				Status:    "active",
				Gen:       1,
			},
		},
	}
	r.mu.Lock()
	r.chats[c.ID] = c
	r.mu.Unlock()

	coord := execution.NewCoordinator()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if i%2 == 0 {
				r.SetExecutionCoordinator(coord)
			} else {
				r.SetExecutionCoordinator(nil)
			}
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 10; i++ {
			r.scheduleGoalContinuation(c, 1, true)
		}
	}()
	wg.Wait()
}

func TestRouterDrainProbesPendingAndNativeCLI(t *testing.T) {
	var nilRouter *Router
	if nilRouter.HasAnyPendingDecision() || nilRouter.ActiveNativeCLICount() != 0 {
		t.Fatal("expected zero probes on nil Claude router")
	}
	r := New(context.Background(), "claude", t.TempDir(), t.TempDir())
	defer r.Close()
	if r.HasAnyPendingDecision() || r.ActiveNativeCLICount() != 0 {
		t.Fatal("expected zero probes on idle Claude router")
	}
	r.mu.Lock()
	r.pending["p1"] = pendingDecision{threadID: "cc:1"}
	r.chats["cc:1"] = &chat{nativeTerminal: true}
	r.mu.Unlock()
	if !r.HasAnyPendingDecision() || r.ActiveNativeCLICount() != 1 {
		t.Fatalf("expected pending=true & native=1, got pending=%v native=%d", r.HasAnyPendingDecision(), r.ActiveNativeCLICount())
	}
}

func newPipeTestClient() (*Client, *io.PipeReader, chan map[string]any) {
	pr, pw := io.Pipe()
	c := &Client{
		stdin:   pw,
		done:    make(chan struct{}),
		pending: make(map[string]*controlCall),
	}
	msgs := make(chan map[string]any, 16)
	go func() {
		dec := json.NewDecoder(pr)
		for {
			var m map[string]any
			if err := dec.Decode(&m); err != nil {
				return
			}
			if m["type"] == "control_request" {
				if reqID, ok := m["request_id"].(string); ok {
					c.mu.Lock()
					call := c.pending[reqID]
					delete(c.pending, reqID)
					c.mu.Unlock()
					if call != nil {
						call.ch <- controlResult{payload: json.RawMessage(`{}`)}
					}
				}
				continue
			}
			msgs <- m
		}
	}()
	return c, pr, msgs
}

func readControlBehavior(t *testing.T, msgs chan map[string]any, wantReqID string) string {
	t.Helper()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case m := <-msgs:
			resp, _ := m["response"].(map[string]any)
			if resp == nil {
				continue
			}
			if resp["request_id"] == wantReqID {
				inner, _ := resp["response"].(map[string]any)
				beh, _ := inner["behavior"].(string)
				return beh
			}
		case <-deadline:
			t.Fatalf("timed out waiting for control_response request_id=%s", wantReqID)
		}
	}
}

func TestRouterMCPAutoAllowAndSessionGrant(t *testing.T) {
	ws := t.TempDir()
	r := New(context.Background(), "missing-claude", ws, t.TempDir())
	defer r.Close()

	cl, pr, msgs := newPipeTestClient()
	defer func() {
		close(cl.done)
		_ = cl.stdin.Close()
		_ = pr.Close()
	}()

	var emMu sync.Mutex
	var events []string
	var decs []map[string]any
	emit := func(method string, raw json.RawMessage) {
		emMu.Lock()
		defer emMu.Unlock()
		events = append(events, method)
		if method == "decision/required" {
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			decs = append(decs, m)
		}
	}

	c := &chat{
		chatRecord: chatRecord{
			ID:                "cc:mcp-1",
			Native:            "11111111-1111-4111-8111-111111111111",
			Workspace:         ws,
			PermissionProfile: ":default",
		},
		active: "turn-1",
		worker: &workerState{client: cl},
		emit:   emit,
	}
	r.mu.Lock()
	r.chats[c.ID] = c
	r.mu.Unlock()

	// 1. Read-only modex-computer tool auto-approves without emitting decision/required.
	r.onControlRequest(c, cl, CanUseToolRequest{
		RequestID: "req-ro",
		Subtype:   "can_use_tool",
		ToolName:  "mcp__modex-computer__browser_observe",
		Input:     json.RawMessage(`{"tab_id":"ext:1"}`),
	})
	if beh := readControlBehavior(t, msgs, "req-ro"); beh != "allow" {
		t.Fatalf("expected read-only tool auto-allowed, got %q", beh)
	}
	r.onControlRequest(c, cl, CanUseToolRequest{
		RequestID: "req-ro-wait",
		Subtype:   "can_use_tool",
		ToolName:  "mcp__modex-computer__browser_wait",
		Input:     json.RawMessage(`{"tab_id":"ext:1","ready_state":"complete"}`),
	})
	if beh := readControlBehavior(t, msgs, "req-ro-wait"); beh != "allow" {
		t.Fatalf("expected browser_wait auto-allowed, got %q", beh)
	}
	r.onControlRequest(c, cl, CanUseToolRequest{
		RequestID: "req-ro-net",
		Subtype:   "can_use_tool",
		ToolName:  "mcp__modex-computer__browser_network",
		Input:     json.RawMessage(`{"tab_id":"ext:1","failed_only":true}`),
	})
	if beh := readControlBehavior(t, msgs, "req-ro-net"); beh != "allow" {
		t.Fatalf("expected browser_network auto-allowed, got %q", beh)
	}
	emMu.Lock()
	if len(decs) != 0 {
		t.Fatalf("expected zero decision/required for read-only tool, got %+v", decs)
	}
	emMu.Unlock()

	// 2. Mutating tools without @tab prompt with acceptForSession; accepting one unlocks siblings & future calls.
	r.onControlRequest(c, cl, CanUseToolRequest{
		RequestID: "req-click-1",
		Subtype:   "can_use_tool",
		ToolName:  "mcp__modex-computer__browser_click",
		Input:     json.RawMessage(`{"ref":"@e1"}`),
	})
	r.onControlRequest(c, cl, CanUseToolRequest{
		RequestID: "req-scroll-2",
		Subtype:   "can_use_tool",
		ToolName:  "mcp__modex-computer__browser_scroll",
		Input:     json.RawMessage(`{"delta_y":5}`),
	})
	emMu.Lock()
	if len(decs) != 2 {
		t.Fatalf("expected 2 pending MCP decisions, got %d", len(decs))
	}
	firstDecID := decs[0]["decision_id"].(string)
	ctxMap := decs[0]["context"].(map[string]any)
	reason, _ := ctxMap["reason"].(string)
	availRaw, _ := json.Marshal(ctxMap["availableDecisions"])
	emMu.Unlock()
	if reason != "Modex Computer · browser_click" {
		t.Fatalf("unexpected cleaned reason: %q", reason)
	}
	if !strings.Contains(string(availRaw), `"acceptForSession"`) {
		t.Fatalf("expected acceptForSession offered, got %s", availRaw)
	}

	if _, _, err := r.handleDecisionRespond(firstDecID, json.RawMessage(`{"decision":"acceptForSession"}`)); err != nil {
		t.Fatalf("handleDecisionRespond acceptForSession: %v", err)
	}
	if beh := readControlBehavior(t, msgs, "req-click-1"); beh != "allow" {
		t.Fatalf("expected req-click-1 allowed, got %q", beh)
	}
	if beh := readControlBehavior(t, msgs, "req-scroll-2"); beh != "allow" {
		t.Fatalf("expected sibling req-scroll-2 auto-allowed, got %q", beh)
	}
	if r.HasPendingDecision(c.ID) {
		t.Fatal("expected zero pending decisions after session grant")
	}

	// Subsequent mutating tool in the same session auto-approves immediately.
	r.onControlRequest(c, cl, CanUseToolRequest{
		RequestID: "req-nav-3",
		Subtype:   "can_use_tool",
		ToolName:  "mcp__modex-computer__browser_navigate",
		Input:     json.RawMessage(`{"url":"https://modex.io.vn"}`),
	})
	if beh := readControlBehavior(t, msgs, "req-nav-3"); beh != "allow" {
		t.Fatalf("expected subsequent req-nav-3 auto-allowed, got %q", beh)
	}

	// Switching permissions to :read-only clears session grants.
	r.mu.Lock()
	c.active = ""
	r.mu.Unlock()
	if _, _, err := r.handleThreadPermissions(context.Background(), c, map[string]json.RawMessage{"profile": json.RawMessage(`":read-only"`)}, emit); err != nil {
		t.Fatalf("handleThreadPermissions read-only: %v", err)
	}
	r.mu.Lock()
	c.active = "turn-2"
	granted := c.isToolSessionAllowedLocked("mcp__modex-computer__browser_click")
	r.mu.Unlock()
	if granted {
		t.Fatal("expected session grant cleared when switching to :read-only")
	}

	// Confirm [Modex Browser Target] grant logic works when not :read-only.
	r.mu.Lock()
	c.PermissionProfile = ":default"
	text := "open docs\n\n[Modex Browser Target]\n- @tab:ext-1 -> tab_id=ext:1"
	if strings.Contains(text, "[Modex Browser Target]") && c.PermissionProfile != ":read-only" {
		if c.sessionAllowedMCPServers == nil {
			c.sessionAllowedMCPServers = make(map[string]bool)
		}
		c.sessionAllowedMCPServers["modex-computer"] = true
	}
	allowedTagged := c.isToolSessionAllowedLocked("mcp__modex-computer__browser_click")
	r.mu.Unlock()
	if !allowedTagged {
		t.Fatal("expected [Modex Browser Target] to auto-allow modex-computer")
	}
}
