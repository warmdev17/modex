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

func writeSubagentFakeClaude(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude-sub")
	body := `#!/usr/bin/env python3
import sys, json, os, time

args = sys.argv[1:]
if len(args) >= 2 and args[0] == "auth" and args[1] == "status":
    print(json.dumps({"loggedIn": True, "authMethod": "api_key", "projectsDirectory": os.environ.get("FAKE_CLAUDE_PROJECTS_DIR", "")}))
    sys.exit(0)

log_path = os.environ.get("FAKE_CLAUDE_ARGS_LOG", "")
if log_path:
    with open(log_path, "a") as f:
        f.write(json.dumps(args) + "\n")

def emit(obj):
    sys.stdout.write(json.dumps(obj) + "\n")
    sys.stdout.flush()

active_sub_id = None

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
                        "models": [{"value": "default", "resolvedModel": "claude-opus-5-5", "displayName": "Default (recommended)", "supportsEffort": True, "supportedEffortLevels": ["low", "high"]}],
                        "commands": [],
                    },
                },
            })
        elif sub == "stop_task":
            task_id = req.get("task_id", "")
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"stopped": task_id}}})
            if active_sub_id and task_id == active_sub_id:
                emit({"type": "user", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": task_id, "content": "Stopped by user", "is_error": True}]}})
                emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 60, "result": "Subagent stopped"})
                active_sub_id = None
        elif sub == "interrupt":
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"still_queued": []}}})
            emit({"type": "result", "subtype": "interrupted", "is_error": True, "duration_ms": 20})
    elif t_type == "user":
        blocks = msg.get("message", {}).get("content", [])
        text = " ".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text")
        if "RUN_LIVE_SUBAGENT" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_sub_1", "name": "Agent"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": json.dumps({"subagent_type": "Explore", "description": "Inspect auth flow", "prompt": "Find auth files"})}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "thinking"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": "Scanning auth dir..."}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_start", "index": 1, "content_block": {"type": "tool_use", "id": "tu_child_cmd", "name": "Bash"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_delta", "index": 1, "delta": {"type": "input_json_delta", "partial_json": "{\"command\":\"ls auth\"}"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_stop", "index": 1}})
            emit({"type": "user", "parent_tool_use_id": "tu_sub_1", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_child_cmd", "content": "auth.go", "is_error": False}]}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_start", "index": 2, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_sub_1", "event": {"type": "content_block_delta", "index": 2, "delta": {"type": "text_delta", "text": "Found auth.go"}}})
            emit({"type": "user", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_sub_1", "content": "Found auth.go", "is_error": False}]}})
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 1, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 1, "delta": {"type": "text_delta", "text": "Subagent summary ready."}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 110, "result": "Subagent summary ready."})
        elif "RUN_STOPPABLE_SUBAGENT" in text:
            active_sub_id = "tu_sub_stop"
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_sub_stop", "name": "Task"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": json.dumps({"description": "Long background check", "prompt": "Wait for stop"})}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestSubagentLiveStreamingReadOnlyAndStopTask(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	pdir := t.TempDir()
	argsLog := filepath.Join(t.TempDir(), "args.log")
	bin := writeSubagentFakeClaude(t, binDir)
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", pdir)
	t.Setenv("FAKE_CLAUDE_ARGS_LOG", argsLog)

	coord := execution.NewCoordinator(nil, nil)
	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	r.SetExecutionCoordinator(coord)
	defer r.Close()

	var (
		evMu          sync.Mutex
		events        []struct{ method string; raw json.RawMessage }
		turnDone      = make(chan string, 8)
		subStartedCh  = make(chan string, 4)
		stopReqCh     = make(chan struct{}, 4)
	)
	emit := func(method string, raw json.RawMessage) {
		// Every emitted event MUST encode cleanly through bridge.EncodeEvent.
		if _, err := bridge.EncodeEvent(method, raw); err != nil {
			t.Errorf("bridge.EncodeEvent(%s) failed: %v (raw=%s)", method, err, string(raw))
		}
		evMu.Lock()
		events = append(events, struct{ method string; raw json.RawMessage }{method, append(json.RawMessage(nil), raw...)})
		evMu.Unlock()
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		tid, _ := p["threadId"].(string)
		switch method {
		case "turn/completed":
			if strings.HasPrefix(tid, "cc:") {
				turnDone <- tid
			}
		case "item/started":
			if item, ok := p["item"].(map[string]any); ok && item["type"] == "agentActivity" {
				if targets, ok := item["targets"].([]any); ok && len(targets) > 0 {
					if first, ok := targets[0].(map[string]any); ok {
						if sid, _ := first["id"].(string); sid != "" {
							subStartedCh <- sid
						}
					}
				}
			}
		case "item/completed":
			if item, ok := p["item"].(map[string]any); ok && item["type"] == "agentActivity" && item["action"] == "stopRequested" {
				stopReqCh <- struct{}{}
			}
		}
	}

	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		if !handled {
			t.Fatalf("expected %s handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	parentID := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// 1. Live subagent run with forwarded thinking, child Bash tool, and assistant text.
	if _, err := call("turn/start", map[string]any{"thread_id": parentID, "workspace": ws, "text": "RUN_LIVE_SUBAGENT"}); err != nil {
		t.Fatal(err)
	}
	var subID string
	select {
	case subID = <-subStartedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for agentActivity started")
	}
	select {
	case <-turnDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for parent turn completion")
	}

	// Verify --forward-subagent-text was passed to claude CLI.
	argsBytes, err := os.ReadFile(argsLog)
	if err != nil || !strings.Contains(string(argsBytes), "--forward-subagent-text") {
		t.Fatalf("expected --forward-subagent-text in worker args, got %q (err=%v)", string(argsBytes), err)
	}

	// Verify cc-sub: resume & paginated read work and contain prompt, thinking, command, and assistant text.
	if _, err := call("threads/resume", map[string]any{"thread_id": subID, "workspace": ws}); err != nil {
		t.Fatalf("threads/resume subagent: %v", err)
	}
	readRes, err := call("threads/read", map[string]any{"thread_id": subID, "workspace": ws, "include_turns": true, "limit": 20})
	if err != nil {
		t.Fatalf("threads/read subagent: %v", err)
	}
	rm := readRes.(map[string]any)
	rawMsgs, _ := json.Marshal(rm["messages"])
	msgJSON := string(rawMsgs)
	for _, want := range []string{"Find auth files", "Scanning auth dir...", "ls auth", "auth.go", "Found auth.go"} {
		if !strings.Contains(msgJSON, want) {
			t.Fatalf("expected %q in subagent transcript, got %s", want, msgJSON)
		}
	}
	if rm["history_revision"] == "" {
		t.Fatalf("expected history_revision on paginated subagent read")
	}

	// Verify mutating commands on cc-sub: are rejected as read-only.
	for _, m := range []string{"turn/start", "threads/rename", "threads/delete"} {
		if _, err := call(m, map[string]any{"thread_id": subID, "workspace": ws, "text": "hi", "name": "x", "confirm": true}); err == nil || !strings.Contains(err.Error(), "read-only") {
			t.Fatalf("expected read-only error for %s on subagent, got %v", m, err)
		}
	}

	// Verify parent threads/read carries agent_activity message.
	pRead, err := call("threads/read", map[string]any{"thread_id": parentID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	pMsgsJSON, _ := json.Marshal(pRead.(map[string]any)["messages"])
	if !strings.Contains(string(pMsgsJSON), `"role":"agent_activity"`) || !strings.Contains(string(pMsgsJSON), subID) {
		t.Fatalf("expected agent_activity with %s in parent transcript, got %s", subID, pMsgsJSON)
	}

	// 2. Active subagent turn/interrupt triggers stop_task control RPC and emits stopRequested.
	if _, err := call("turn/start", map[string]any{"thread_id": parentID, "workspace": ws, "text": "RUN_STOPPABLE_SUBAGENT"}); err != nil {
		t.Fatal(err)
	}
	var stopSubID string
	select {
	case stopSubID = <-subStartedCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for stoppable subagent start")
	}
	if _, err := call("turn/interrupt", map[string]any{"thread_id": stopSubID, "workspace": ws}); err != nil {
		t.Fatalf("turn/interrupt subagent failed: %v", err)
	}
	select {
	case <-stopReqCh:
	case <-time.After(3 * time.Second):
		t.Fatal("expected stopRequested agentActivity event")
	}
	select {
	case <-turnDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for parent turn after stop_task")
	}
}

func TestCarryOlderAgentActivitiesAndHistoricalJSONLSubagents(t *testing.T) {
	ws := t.TempDir()
	sid := "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	subID := makeSubagentID(sid, "tu_hist_sub")
	pdir := t.TempDir()
	slugDir := filepath.Join(pdir, encodeProjectSlug(ws))
	if err := os.MkdirAll(slugDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(slugDir, sid+".jsonl")
	lines := []string{
		`{"type":"user","cwd":"` + ws + `","uuid":"u1","timestamp":"2026-12-08T01:00:00Z","message":{"role":"user","content":"Check repo"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-08T01:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu_hist_sub","name":"Agent","input":{"subagent_type":"Reviewer","description":"Audit diff","prompt":"Review main.go"}}]}}`,
		`{"type":"assistant","uuid":"a2","parent_tool_use_id":"tu_hist_sub","timestamp":"2026-12-08T01:00:02Z","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Checking diff"},{"type":"text","text":"Looks solid."}]}}`,
		`{"type":"user","uuid":"u2","timestamp":"2026-12-08T01:00:03Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_hist_sub","content":"Looks solid.","is_error":false}]}}`,
		`{"type":"assistant","uuid":"a3","timestamp":"2026-12-08T01:00:04Z","message":{"role":"assistant","content":[{"type":"text","text":"All clear."}]}}`,
	}
	if err := os.WriteFile(jsonlPath, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	msgs, subs, _, _, _, _, err := projectSessionWithSubagents(jsonlPath, ws, sid)
	if err != nil {
		t.Fatal(err)
	}
	sub := subs["tu_hist_sub"]
	if sub == nil || sub.id != subID || sub.status != "completed" {
		t.Fatalf("unexpected historical subagent: %+v", sub)
	}
	if len(sub.messages) < 3 {
		t.Fatalf("expected prompt + thinking + assistant in historical subagent, got %+v", sub.messages)
	}

	// Verify carryOlderAgentActivities carries older agent_activity onto a paginated latest slice.
	carried := carryOlderAgentActivities(msgs, len(msgs)-1)
	if len(carried) != 1 || !strings.Contains(carried[0].ID, ":summary:") {
		t.Fatalf("expected 1 carried :summary: activity, got %+v", carried)
	}
}

func TestSubagentEarlyDeltaSystemTaskIDAndExternalSidechainJSONL(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	pdir := t.TempDir()
	sid := "bbbbbbbb-cccc-4ddd-8eee-ffffffffffff"

	// 1. External <sid>/subagents/*.jsonl fallback (and symlink rejection).
	slugDir := filepath.Join(pdir, encodeProjectSlug(ws))
	subDir := filepath.Join(slugDir, sid, "subagents")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}
	jsonlPath := filepath.Join(slugDir, sid+".jsonl")
	mainLines := []string{
		`{"type":"user","cwd":"` + ws + `","uuid":"u1","timestamp":"2026-12-08T01:00:00Z","message":{"role":"user","content":"Audit"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-08T01:00:01Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"tu_ext_sub","name":"Agent","input":{"description":"External sub","prompt":"Inspect file"}}]}}`,
		`{"type":"user","uuid":"u2","timestamp":"2026-12-08T01:00:05Z","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_ext_sub","content":"Summary only","is_error":false}]}}`,
	}
	if err := os.WriteFile(jsonlPath, []byte(strings.Join(mainLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sidechainLines := []string{
		`{"type":"assistant","parent_tool_use_id":"tu_ext_sub","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Deep sidechain thought"},{"type":"tool_use","id":"tu_sc_cmd","name":"Bash","input":{"command":"git status"}},{"type":"text","text":"Sidechain conclusion"}]}}`,
		`{"type":"user","parent_tool_use_id":"tu_ext_sub","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_sc_cmd","content":"clean","is_error":false}]}}`,
	}
	if err := os.WriteFile(filepath.Join(subDir, "agent-1.jsonl"), []byte(strings.Join(sidechainLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Symlink inside subagents/ must be ignored safely.
	secret := filepath.Join(t.TempDir(), "secret.jsonl")
	_ = os.WriteFile(secret, []byte(`{"type":"assistant","parent_tool_use_id":"tu_ext_sub","message":{"role":"assistant","content":[{"type":"text","text":"SECRET_LEAK"}]}}`+"\n"), 0o600)
	_ = os.Symlink(secret, filepath.Join(subDir, "link.jsonl"))

	_, subs, _, _, _, _, err := projectSessionWithSubagents(jsonlPath, ws, sid)
	if err != nil {
		t.Fatal(err)
	}
	sub := subs["tu_ext_sub"]
	if sub == nil {
		t.Fatal("expected tu_ext_sub loaded")
	}
	subJSON, _ := json.Marshal(sub.messages)
	if !strings.Contains(string(subJSON), "Deep sidechain thought") || !strings.Contains(string(subJSON), "git status") || !strings.Contains(string(subJSON), "Sidechain conclusion") {
		t.Fatalf("expected external sidechain messages merged, got %s", subJSON)
	}
	if strings.Contains(string(subJSON), "SECRET_LEAK") {
		t.Fatalf("symlinked sidechain jsonl must never be read: %s", subJSON)
	}

	// 2. Early parent_tool_use_id delta before parent content_block_stop must enrich (NOT fall through to commandExecution),
	//    and system.task_started binds Claude's distinct task_id for stop_task.
	r := New(context.Background(), "/bin/true", ws, stateDir)
	defer r.Close()
	c := &chat{
		chatRecord: chatRecord{ID: prefix + sid, Native: sid, Workspace: ws},
		active:     "turn-1",
		streamBlocks: make(map[int]*streamBlock),
		toolMsgIdx:   make(map[string]int),
		streamedTools: make(map[string]bool),
	}
	fakeClient := &Client{}
	c.worker = &workerState{client: fakeClient}
	r.chats[c.ID] = c

	// Early subagent delta arrives first -> ensureSubagentLocked creates placeholder.
	r.handleSubagentStreamEvent(c, fakeClient, "tu_early", json.RawMessage(`{"type":"content_block_start","index":0,"content_block":{"type":"text"}}`))
	// System task_started arrives mapping tu_early -> task_999.
	r.handleSystemEvent(c, fakeClient, json.RawMessage(`{"type":"system","subtype":"task_started","task_id":"task_999","tool_use_id":"tu_early"}`))

	// Parent content_block_stop arrives later with real description & prompt.
	r.mu.Lock()
	emits := r.recordToolStartLocked(c, "turn-1", "tu_early", "Agent", ws, json.RawMessage(`{"subagent_type":"Reviewer","description":"Check locks","prompt":"Inspect mutexes"}`))
	subState := c.subagents["tu_early"]
	activeCount := len(c.activeMsgs)
	roleAtIdx := c.activeMsgs[c.toolMsgIdx["tu_early"]].Role
	r.mu.Unlock()

	if roleAtIdx != "agent_activity" || activeCount != 1 {
		t.Fatalf("expected single agent_activity (no fallback commandExecution), role=%q count=%d", roleAtIdx, activeCount)
	}
	if subState.label != "Reviewer · Check locks" || subState.taskID != "task_999" {
		t.Fatalf("expected enriched label & mapped taskID, got label=%q taskID=%q", subState.label, subState.taskID)
	}
	if len(subState.messages) == 0 || subState.messages[0].Role != "user" || subState.messages[0].Text != "Inspect mutexes" {
		t.Fatalf("expected prompt prepended onto early subagent, got %+v", subState.messages)
	}
	if len(emits) == 0 {
		t.Fatal("expected enrichment emits on delayed parent block")
	}
	r.mu.Lock()
	c.worker = nil
	r.mu.Unlock()
}

func writeAsyncSubagentFakeClaude(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "fake-claude-async-sub")
	body := `#!/usr/bin/env python3
import sys, json, os, threading, time

args = sys.argv[1:]
if len(args) >= 2 and args[0] == "auth" and args[1] == "status":
    print(json.dumps({"loggedIn": True, "authMethod": "api_key", "projectsDirectory": os.environ.get("FAKE_CLAUDE_PROJECTS_DIR", "")}))
    sys.exit(0)

stop_log = os.environ.get("FAKE_CLAUDE_STOP_LOG", "")
write_lock = threading.Lock()

def emit(obj):
    with write_lock:
        sys.stdout.write(json.dumps(obj) + "\n")
        sys.stdout.flush()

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
                        "models": [{"value": "default", "resolvedModel": "claude-opus-5-5", "displayName": "Default"}],
                        "commands": [],
                    },
                },
            })
        elif sub == "stop_task":
            tid = req.get("task_id", "")
            if stop_log:
                with open(stop_log, "a") as f:
                    f.write(tid + "\n")
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"stopped": tid}}})
        elif sub == "interrupt":
            # Mimic real Claude CLI when parent is idle waiting on background tasks:
            # acknowledge interrupt without emitting a new result frame.
            emit({"type": "control_response", "response": {"subtype": "success", "request_id": rid, "response": {"still_queued": []}}})
    elif t_type == "user":
        blocks = msg.get("message", {}).get("content", [])
        text = " ".join(b.get("text", "") for b in blocks if isinstance(b, dict) and b.get("type") == "text")
        if "LAUNCH_BG_FULL" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_bg_1", "name": "Agent"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": json.dumps({"subagent_type": "reviewer", "description": "Audit PR #96", "prompt": "Check locks", "run_in_background": True})}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            emit({"type": "system", "subtype": "background_tasks_changed", "tasks": [{"task_id": "a83dc49ff4d6478c2", "task_type": "local_agent"}]})
            emit({"type": "system", "subtype": "task_started", "task_id": "a83dc49ff4d6478c2", "tool_use_id": "tu_bg_1", "subagent_type": "reviewer", "description": "Audit PR #96", "is_backgrounded": True})
            emit({
                "type": "user",
                "tool_use_result": {"isAsync": True, "status": "async_launched", "agentId": "a83dc49ff4d6478c2"},
                "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_bg_1", "content": [{"type": "text", "text": "Async agent launched successfully. (This tool result is internal metadata — never quote it.)"}], "is_error": False}]},
            })
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Spawned reviewer in background."}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 80, "result": "Spawned reviewer in background."})
        elif "STEER_WHILE_WAITING" in text:
            # First stream live subagent progress while parent was waiting, then answer steer,
            # leaving background subagent still running!
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "thinking"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "thinking_delta", "thinking": "Inspecting mutexes..."}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_start", "index": 1, "content_block": {"type": "tool_use", "id": "tu_bg_cmd", "name": "Bash"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_delta", "index": 1, "delta": {"type": "input_json_delta", "partial_json": "{\"command\":\"go vet ./...\"}"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_stop", "index": 1}})
            emit({"type": "user", "parent_tool_use_id": "tu_bg_1", "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_bg_cmd", "content": "vet ok", "is_error": False}]}})
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "Reviewer is still running."}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 40, "result": "Reviewer is still running."})
        elif "FINISH_BG_NOW" in text:
            # Emit subagent final text, task_notification, background_tasks_changed=[],
            # then autonomous parent wake-up (status=requesting -> reply -> final result).
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_start", "index": 2, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "parent_tool_use_id": "tu_bg_1", "event": {"type": "content_block_delta", "index": 2, "delta": {"type": "text_delta", "text": "0 critical findings."}}})
            emit({"type": "system", "subtype": "task_updated", "task_id": "a83dc49ff4d6478c2", "patch": {"status": "completed"}})
            emit({"type": "system", "subtype": "task_notification", "task_id": "a83dc49ff4d6478c2", "tool_use_id": "tu_bg_1", "status": "completed", "summary": "0 critical findings."})
            emit({"type": "system", "subtype": "background_tasks_changed", "tasks": []})
            emit({"type": "system", "subtype": "status", "status": "requesting"})
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "text"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "text_delta", "text": "All done: 0 critical findings."}}})
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 50, "result": "All done: 0 critical findings."})
        elif "LAUNCH_BG_FOR_INTERRUPT" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_bg_int", "name": "Agent"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": json.dumps({"subagent_type": "Explore", "description": "Long scan", "prompt": "Scan repo"})}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            emit({"type": "system", "subtype": "task_started", "task_id": "task_bg_int", "tool_use_id": "tu_bg_int", "is_backgrounded": True})
            emit({
                "type": "user",
                "tool_use_result": {"isAsync": True, "status": "async_launched", "agentId": "task_bg_int"},
                "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_bg_int", "content": "Async agent launched successfully.", "is_error": False}]},
            })
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 30, "result": "Launched"})
        elif "LAUNCH_BG_NO_WAKEUP" in text:
            emit({"type": "stream_event", "event": {"type": "content_block_start", "index": 0, "content_block": {"type": "tool_use", "id": "tu_bg_grace", "name": "Agent"}}})
            emit({"type": "stream_event", "event": {"type": "content_block_delta", "index": 0, "delta": {"type": "input_json_delta", "partial_json": json.dumps({"subagent_type": "Explore", "description": "Silent finish", "prompt": "Check"})}}})
            emit({"type": "stream_event", "event": {"type": "content_block_stop", "index": 0}})
            emit({"type": "system", "subtype": "task_started", "task_id": "task_bg_grace", "tool_use_id": "tu_bg_grace", "is_backgrounded": True})
            emit({
                "type": "user",
                "tool_use_result": {"isAsync": True, "status": "async_launched", "agentId": "task_bg_grace"},
                "message": {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "tu_bg_grace", "content": "Async agent launched successfully.", "is_error": False}]},
            })
            emit({"type": "result", "subtype": "success", "is_error": False, "duration_ms": 30, "result": "Launched"})
            time.sleep(0.05)
            emit({"type": "system", "subtype": "task_notification", "task_id": "task_bg_grace", "tool_use_id": "tu_bg_grace", "status": "failed", "summary": "Subagent failed cleanly"})
            emit({"type": "system", "subtype": "background_tasks_changed", "tasks": []})
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func TestAsyncBackgroundSubagentLifecycleEvictionProtectionAndWakeup(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	pdir := t.TempDir()
	bin := writeAsyncSubagentFakeClaude(t, binDir)
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", pdir)

	coord := execution.NewCoordinator(nil, nil)
	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	r.SetExecutionCoordinator(coord)
	r.SetIdleWorkerTTL(15 * time.Millisecond)
	defer r.Close()

	var (
		evMu       sync.Mutex
		turnDone   = make(chan string, 8)
		phaseCh    = make(chan string, 16)
		subDoneCh  = make(chan string, 4)
		subIDCh    = make(chan string, 4)
		turnDoneCt int
	)
	emit := func(method string, raw json.RawMessage) {
		if _, err := bridge.EncodeEvent(method, raw); err != nil {
			t.Errorf("bridge.EncodeEvent(%s) failed: %v (raw=%s)", method, err, string(raw))
		}
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		tid, _ := p["threadId"].(string)
		switch method {
		case "turn/completed":
			if strings.HasPrefix(tid, "cc:") {
				evMu.Lock()
				turnDoneCt++
				evMu.Unlock()
				turnDone <- tid
			} else if strings.HasPrefix(tid, "cc-sub:") {
				subDoneCh <- tid
			}
		case "thread/execution/updated":
			if ph, _ := p["phase"].(string); ph != "" {
				phaseCh <- ph
			}
		case "item/started":
			if item, ok := p["item"].(map[string]any); ok && item["type"] == "agentActivity" {
				if targets, ok := item["targets"].([]any); ok && len(targets) > 0 {
					if first, ok := targets[0].(map[string]any); ok {
						if sid, _ := first["id"].(string); sid != "" {
							subIDCh <- sid
						}
					}
				}
			}
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		if !handled {
			t.Fatalf("expected %s handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	parentID := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// 1. Launch background subagent; parent launch result must hold turn in waiting_subagents.
	if _, err := call("turn/start", map[string]any{"thread_id": parentID, "workspace": ws, "text": "LAUNCH_BG_FULL"}); err != nil {
		t.Fatal(err)
	}
	var subID string
	select {
	case subID = <-subIDCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for background subagent start")
	}
	waitPhase := func(want string) {
		t.Helper()
		deadline := time.After(5 * time.Second)
		for {
			select {
			case got := <-phaseCh:
				if got == want {
					return
				}
			case <-deadline:
				t.Fatalf("timed out waiting for execution phase %q", want)
			}
		}
	}
	waitPhase(string(execution.PhaseWaitingSubagents))

	// Parent turn must NOT have completed yet!
	select {
	case <-turnDone:
		t.Fatal("parent turn completed prematurely while background subagent was still running")
	case <-time.After(80 * time.Millisecond):
	}
	if snap, ok := coord.Snapshot(parentID); !ok || snap.Phase != execution.PhaseWaitingSubagents || snap.ActiveSubagents != 1 {
		t.Fatalf("expected coordinator waiting_subagents (1), got ok=%v snap=%+v", ok, snap)
	}

	// Verify parent threads/read shows active waiting_subagents, and subagent threads/read shows working with zero leaked metadata.
	pRead, err := call("threads/read", map[string]any{"thread_id": parentID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	pm := pRead.(map[string]any)
	if pm["active_turn"] != true || pm["execution_phase"] != string(execution.PhaseWaitingSubagents) {
		t.Fatalf("expected parent active waiting_subagents, got active=%v phase=%v", pm["active_turn"], pm["execution_phase"])
	}
	subRead, err := call("threads/read", map[string]any{"thread_id": subID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	sm := subRead.(map[string]any)
	if sm["active_turn"] != true || sm["execution_phase"] != string(execution.PhaseWorking) {
		t.Fatalf("expected subagent working while parent waits, got active=%v phase=%v", sm["active_turn"], sm["execution_phase"])
	}
	subJSON, _ := json.Marshal(sm["messages"])
	if strings.Contains(string(subJSON), "Async agent launched successfully") {
		t.Fatalf("internal async launch metadata leaked into subagent transcript: %s", subJSON)
	}

	// 2. Idle worker reaper MUST NOT kill a worker with a running background subagent.
	r.mu.Lock()
	c := r.chats[parentID]
	if c == nil || c.worker == nil {
		r.mu.Unlock()
		t.Fatal("expected live worker while waiting on background subagent")
	}
	c.worker.lastUsed = time.Now().Add(-time.Hour)
	r.mu.Unlock()
	r.evictIdleWorkers()
	r.mu.Lock()
	alive := c.worker != nil && c.worker.client.Alive()
	r.mu.Unlock()
	if !alive {
		t.Fatal("evictIdleWorkers assassinated worker with running background subagent")
	}

	// 3. User steers parent while waiting; subagent streams live & parent returns to waiting_subagents.
	if _, err := call("turn/steer", map[string]any{"thread_id": parentID, "workspace": ws, "text": "STEER_WHILE_WAITING"}); err != nil {
		t.Fatalf("turn/steer during waiting_subagents failed: %v", err)
	}
	waitPhase(string(execution.PhaseWorking))
	waitPhase(string(execution.PhaseWaitingSubagents))

	subReadMid, err := call("threads/read", map[string]any{"thread_id": subID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	subMidJSON, _ := json.Marshal(subReadMid.(map[string]any)["messages"])
	for _, want := range []string{"Inspecting mutexes...", "go vet ./...", "vet ok"} {
		if !strings.Contains(string(subMidJSON), want) {
			t.Fatalf("expected live subagent progress %q while parent waited, got %s", want, subMidJSON)
		}
	}

	// 4. Trigger subagent completion + autonomous parent wake-up + final result.
	if _, err := call("turn/steer", map[string]any{"thread_id": parentID, "workspace": ws, "text": "FINISH_BG_NOW"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-subDoneCh:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for subagent turn/completed")
	}
	select {
	case <-turnDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for final parent turn/completed")
	}
	evMu.Lock()
	gotDone := turnDoneCt
	evMu.Unlock()
	if gotDone != 1 {
		t.Fatalf("expected parent turn/completed exactly once, got %d", gotDone)
	}
	if snap, ok := coord.Snapshot(parentID); ok && snap.Phase != execution.PhaseIdle {
		t.Fatalf("expected coordinator idle after completion, got %+v", snap)
	}
	finalParent, err := call("threads/read", map[string]any{"thread_id": parentID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	finalParentJSON, _ := json.Marshal(finalParent.(map[string]any)["messages"])
	for _, want := range []string{"Spawned reviewer in background.", "Reviewer is still running.", "All done: 0 critical findings."} {
		if !strings.Contains(string(finalParentJSON), want) {
			t.Fatalf("expected %q in final parent transcript, got %s", want, finalParentJSON)
		}
	}
	finalSub, err := call("threads/read", map[string]any{"thread_id": subID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	finalSubJSON, _ := json.Marshal(finalSub.(map[string]any)["messages"])
	if !strings.Contains(string(finalSubJSON), "0 critical findings.") || strings.Contains(string(finalSubJSON), "Async agent launched successfully") {
		t.Fatalf("unexpected final subagent transcript: %s", finalSubJSON)
	}
}

func TestAsyncBackgroundSubagentInterruptAndWakeupGraceTimeout(t *testing.T) {
	ws := t.TempDir()
	stateDir := t.TempDir()
	binDir := t.TempDir()
	pdir := t.TempDir()
	stopLog := filepath.Join(t.TempDir(), "stop.log")
	bin := writeAsyncSubagentFakeClaude(t, binDir)
	t.Setenv("FAKE_CLAUDE_PROJECTS_DIR", pdir)
	t.Setenv("FAKE_CLAUDE_STOP_LOG", stopLog)

	coord := execution.NewCoordinator(nil, nil)
	r := New(context.Background(), bin, ws, stateDir)
	r.SetProjectsDir(pdir)
	r.SetExecutionCoordinator(coord)
	r.SetSubagentWakeupGrace(120 * time.Millisecond)
	defer r.Close()

	var (
		phaseCh  = make(chan string, 16)
		turnDone = make(chan string, 8)
		subIDCh  = make(chan string, 4)
	)
	emit := func(method string, raw json.RawMessage) {
		var p map[string]any
		_ = json.Unmarshal(raw, &p)
		tid, _ := p["threadId"].(string)
		switch method {
		case "thread/execution/updated":
			if ph, _ := p["phase"].(string); ph != "" {
				phaseCh <- ph
			}
		case "turn/completed":
			if strings.HasPrefix(tid, "cc:") {
				status := ""
				if tm, ok := p["turn"].(map[string]any); ok {
					status, _ = tm["status"].(string)
				}
				turnDone <- status
			}
		case "item/started":
			if item, ok := p["item"].(map[string]any); ok && item["type"] == "agentActivity" {
				if targets, ok := item["targets"].([]any); ok && len(targets) > 0 {
					if first, ok := targets[0].(map[string]any); ok {
						if sid, _ := first["id"].(string); sid != "" {
							subIDCh <- sid
						}
					}
				}
			}
		}
	}
	call := func(method string, params map[string]any) (any, error) {
		raw, _ := json.Marshal(params)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		if !handled {
			t.Fatalf("expected %s handled", method)
		}
		return res, err
	}

	startRes, err := call("threads/start", map[string]any{"agent": "claude", "workspace": ws})
	if err != nil {
		t.Fatal(err)
	}
	parentID := startRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// 1. Parent turn/interrupt during waiting_subagents stops background task and settles turn as interrupted.
	if _, err := call("turn/start", map[string]any{"thread_id": parentID, "workspace": ws, "text": "LAUNCH_BG_FOR_INTERRUPT"}); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case ph := <-phaseCh:
			if ph == string(execution.PhaseWaitingSubagents) {
				goto interruptedCase
			}
		case <-deadline:
			t.Fatal("timed out entering waiting_subagents for interrupt test")
		}
	}
interruptedCase:
	if _, err := call("turn/interrupt", map[string]any{"thread_id": parentID, "workspace": ws}); err != nil {
		t.Fatalf("turn/interrupt while waiting_subagents failed: %v", err)
	}
	select {
	case st := <-turnDone:
		if st != "interrupted" {
			t.Fatalf("expected interrupted turn/completed, got %q", st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for interrupted turn settlement")
	}
	stopBytes, err := os.ReadFile(stopLog)
	if err != nil || !strings.Contains(string(stopBytes), "task_bg_int") {
		t.Fatalf("expected stop_task RPC for task_bg_int, got %q (err=%v)", string(stopBytes), err)
	}
	if snap, ok := coord.Snapshot(parentID); ok && snap.Phase != execution.PhaseIdle {
		t.Fatalf("expected coordinator idle after waiting_subagents interrupt, got %+v", snap)
	}

	// 2. Wake-up grace timeout settles parent cleanly if Claude emits task_notification without waking parent.
	if _, err := call("turn/start", map[string]any{"thread_id": parentID, "workspace": ws, "text": "LAUNCH_BG_NO_WAKEUP"}); err != nil {
		t.Fatal(err)
	}
	var graceSubID string
	for graceSubID == "" || !strings.HasSuffix(graceSubID, ":tu_bg_grace") {
		select {
		case graceSubID = <-subIDCh:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for grace subagent start")
		}
	}
	select {
	case st := <-turnDone:
		if st != "completed" {
			t.Fatalf("expected grace-timeout turn completion status completed, got %q", st)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for wake-up grace settlement")
	}
	subRead, err := call("threads/read", map[string]any{"thread_id": graceSubID, "workspace": ws, "include_turns": true})
	if err != nil {
		t.Fatal(err)
	}
	subJSON, _ := json.Marshal(subRead.(map[string]any)["messages"])
	if !strings.Contains(string(subJSON), "Subagent failed cleanly") {
		t.Fatalf("expected task_notification summary preserved in subagent transcript, got %s", subJSON)
	}
}

func TestDiskSidechainMetaJSONAndAsyncLaunchFiltering(t *testing.T) {
	ws := t.TempDir()
	pdir := t.TempDir()
	sid := "cccccccc-dddd-4eee-8fff-111111111111"
	slugDir := filepath.Join(pdir, encodeProjectSlug(ws))
	subDir := filepath.Join(slugDir, sid, "subagents")
	if err := os.MkdirAll(subDir, 0o700); err != nil {
		t.Fatal(err)
	}

	jsonlPath := filepath.Join(slugDir, sid+".jsonl")
	mainLines := []string{
		`{"type":"user","cwd":"` + ws + `","uuid":"u1","timestamp":"2026-12-08T06:35:00Z","message":{"role":"user","content":"Review PR #96"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-12-08T06:35:05Z","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_01meta","name":"Agent","input":{"subagent_type":"reviewer","description":"Re-review PR #96","prompt":"Audit runtime","run_in_background":true}},{"type":"tool_use","id":"toolu_02agentid","name":"Agent","input":{"subagent_type":"Explore","description":"Check tests","prompt":"Check tests","run_in_background":true}}]}}`,
		`{"type":"user","uuid":"u2","timestamp":"2026-12-08T06:35:06Z","toolUseResult":{"isAsync":true,"status":"async_launched","agentId":"aca45bdef1b9552a1"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01meta","content":[{"type":"text","text":"Async agent launched successfully.\nagentId: aca45bdef1b9552a1 (internal ID - do not mention)"}],"is_error":false}]}}`,
		`{"type":"user","uuid":"u3","timestamp":"2026-12-08T06:35:07Z","toolUseResult":{"isAsync":true,"status":"async_launched","agentId":"bbbb111122223333"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_02agentid","content":[{"type":"text","text":"Async agent launched successfully.\nagentId: bbbb111122223333"}],"is_error":false}]}}`,
		`{"type":"user","uuid":"u4","timestamp":"2026-12-08T06:40:00Z","message":{"role":"user","content":"<task-notification><task-id>bbbb111122223333</task-id><status>failed</status></task-notification>"}}`,
		`{"type":"assistant","uuid":"a2","timestamp":"2026-12-08T06:40:05Z","message":{"role":"assistant","content":[{"type":"text","text":"Review summary ready."}]}}`,
	}
	if err := os.WriteFile(jsonlPath, []byte(strings.Join(mainLines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Subagent 1: real Claude Code format — companion .meta.json (toolUseId) + sidechain .jsonl with agentId only (NO parent_tool_use_id).
	meta1 := `{"agentType":"reviewer","description":"Re-review PR #96","toolUseId":"toolu_01meta","requestShape":"background"}`
	if err := os.WriteFile(filepath.Join(subDir, "agent-aca45bdef1b9552a1.meta.json"), []byte(meta1), 0o600); err != nil {
		t.Fatal(err)
	}
	side1 := []string{
		`{"type":"assistant","isSidechain":true,"agentId":"aca45bdef1b9552a1","message":{"role":"assistant","content":[{"type":"thinking","thinking":"Checking router mutex"},{"type":"tool_use","id":"tu_r1","name":"Bash","input":{"command":"git diff --stat"}},{"type":"text","text":"All locks verified."}]}}`,
		`{"type":"user","isSidechain":true,"agentId":"aca45bdef1b9552a1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu_r1","content":"3 files changed","is_error":false}]}}`,
	}
	if err := os.WriteFile(filepath.Join(subDir, "agent-aca45bdef1b9552a1.jsonl"), []byte(strings.Join(side1, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Subagent 2: NO .meta.json, mapped via parent toolUseResult.agentId + sidechain agentId/filename stem.
	side2 := []string{
		`{"type":"assistant","isSidechain":true,"agentId":"bbbb111122223333","message":{"role":"assistant","content":[{"type":"text","text":"Found flaky test."}]}}`,
	}
	if err := os.WriteFile(filepath.Join(subDir, "agent-bbbb111122223333.jsonl"), []byte(strings.Join(side2, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Symlinked .meta.json must NEVER be followed.
	secretMeta := filepath.Join(t.TempDir(), "evil.meta.json")
	_ = os.WriteFile(secretMeta, []byte(`{"toolUseId":"toolu_01meta"}`), 0o600)
	_ = os.Symlink(secretMeta, filepath.Join(subDir, "agent-evil.meta.json"))
	_ = os.WriteFile(filepath.Join(subDir, "agent-evil.jsonl"), []byte(`{"type":"assistant","isSidechain":true,"message":{"role":"assistant","content":[{"type":"text","text":"SYMLINK_META_LEAK"}]}}`+"\n"), 0o600)

	msgs, subs, _, _, _, _, err := projectSessionWithSubagents(jsonlPath, ws, sid)
	if err != nil {
		t.Fatal(err)
	}

	// Parent messages must NOT include synthetic <task-notification> XML as a user bubble.
	parentJSON, _ := json.Marshal(msgs)
	if strings.Contains(string(parentJSON), "<task-notification>") {
		t.Fatalf("synthetic <task-notification> leaked into parent messages: %s", parentJSON)
	}

	sub1 := subs["toolu_01meta"]
	if sub1 == nil {
		t.Fatal("expected toolu_01meta subagent")
	}
	s1JSON, _ := json.Marshal(sub1.messages)
	for _, want := range []string{"Audit runtime", "Checking router mutex", "git diff --stat", "3 files changed", "All locks verified."} {
		if !strings.Contains(string(s1JSON), want) {
			t.Fatalf("expected %q in .meta.json sidechain transcript, got %s", want, s1JSON)
		}
	}
	if strings.Contains(string(s1JSON), "Async agent launched successfully") || strings.Contains(string(s1JSON), "SYMLINK_META_LEAK") {
		t.Fatalf("unexpected leaked text in sub1 transcript: %s", s1JSON)
	}

	sub2 := subs["toolu_02agentid"]
	if sub2 == nil || sub2.status != "errored" {
		t.Fatalf("expected toolu_02agentid errored from <task-notification>, got %+v", sub2)
	}
	s2JSON, _ := json.Marshal(sub2.messages)
	if !strings.Contains(string(s2JSON), "Found flaky test.") || strings.Contains(string(s2JSON), "Async agent launched successfully") {
		t.Fatalf("unexpected sub2 transcript: %s", s2JSON)
	}
}
