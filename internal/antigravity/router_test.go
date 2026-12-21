package antigravity

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/acp"
	"github.com/warmdev/modex/internal/bridge"
	"github.com/warmdev/modex/internal/execution"
)

func TestRouterRejectsUnknownTaggedThread(t *testing.T) {
	r := New(context.Background(), "missing-agy", t.TempDir(), t.TempDir())
	defer r.Close()
	_, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":"agy:missing"}`)}, nil)
	if !handled || err == nil {
		t.Fatalf("unknown AGY thread: handled=%v err=%v", handled, err)
	}
}

func TestStoredThreadsStayWorkspaceBound(t *testing.T) {
	root := t.TempDir()
	state := t.TempDir()
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), "missing-agy", root, state)
	defer r.Close()
	threads := r.Threads()
	if len(threads) != 1 || threads[0]["id"] != "agy:123" {
		t.Fatalf("threads: %#v", threads)
	}
	_, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/status", Params: json.RawMessage(`{"thread_id":"agy:123","workspace":"/other"}`)}, nil)
	if !handled || err == nil || !strings.Contains(err.Error(), "workspace") {
		t.Fatalf("workspace mismatch: handled=%v err=%v", handled, err)
	}
}
func quote(s string) string { b, _ := json.Marshal(s); return string(b) }

func TestRouterACPFixture(t *testing.T) {
	if os.Getenv("MODEX_ROUTER_FIXTURE") != "1" {
		return
	}
	cwd, _ := os.Getwd()
	newSessions := 0
	s := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	var promptID, secondID json.RawMessage
	var discoveryPages map[string]json.RawMessage
	if path := os.Getenv("MODEX_ROUTER_DISCOVERY_PAGES"); path != "" {
		data, err := os.ReadFile(path)
		if err != nil || json.Unmarshal(data, &discoveryPages) != nil {
			os.Exit(7)
		}
	}
	loadText := "restored"
	if path := os.Getenv("MODEX_ROUTER_LOAD_TEXT_FILE"); path != "" {
		if data, err := os.ReadFile(path); err == nil {
			loadText = string(data)
		}
	}
	model, level, mode := "fixture-default", "high", "default"
	options := func() []map[string]any {
		items := []map[string]any{
			{"id": "model", "type": "select", "name": "Model", "category": "model", "currentValue": model, "options": []map[string]string{
				{"value": "fixture-default", "name": "Default"}, {"value": "fixture-alt", "name": "Alternate"},
			}},
			{"id": "thought_level", "type": "select", "name": "Thinking level", "category": "thought_level", "currentValue": level, "options": []map[string]string{
				{"value": "low", "name": "Low"}, {"value": "high", "name": "High"},
			}},
		}
		if os.Getenv("MODEX_ROUTER_MODES") == "1" {
			items = append(items, map[string]any{"id": "mode", "type": "select", "name": "Mode", "currentValue": mode, "options": []map[string]string{{"value": "default", "name": "Default"}, {"value": "plan", "name": "Plan", "description": "Review changes"}}})
		}
		if os.Getenv("MODEX_MODE_DUPLICATE_ACK") == "1" && mode == "plan" {
			items = append(items, map[string]any{"id": "mode", "name": "Mode", "type": "select", "currentValue": "default", "options": []map[string]string{{"value": "default", "name": "Default"}}})
		}
		return items
	}
	for s.Scan() {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Session string `json:"sessionId"`
				Cursor  string `json:"cursor"`
				Config  string `json:"configId"`
				Value   string `json:"value"`
				Prompt  []struct {
					Text string `json:"text"`
				} `json:"prompt"`
			} `json:"params"`
		}
		if json.Unmarshal(s.Bytes(), &req) != nil {
			os.Exit(2)
		}
		if path := os.Getenv("MODEX_ROUTER_DISCOVERY_LOG"); path != "" {
			file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
			if err != nil {
				os.Exit(8)
			}
			_, _ = file.WriteString(req.Method + "\n")
			_ = file.Close()
		}
		reply := func(v any) { _ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": v}) }
		emitOptions := func() {
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": req.Params.Session, "update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": options()}}})
		}
		switch req.Method {
		case "initialize":
			if os.Getenv("MODEX_PRE_INIT_UPDATE") == "1" {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "native", "update": map[string]any{"sessionUpdate": "usage_update", "used": 999, "size": 1000}}})
				time.Sleep(150 * time.Millisecond)
			}
			reply(json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.17"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},"sessionCapabilities":{"list":{}}}}`))
		case "":
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "end_turn"}})
		case "session/cancel":
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "cancelled"}})
			if len(secondID) > 0 {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": secondID, "result": map[string]string{"stopReason": "cancelled"}})
				secondID = nil
			}
		case "session/new":
			for release := os.Getenv("MODEX_ROUTER_DISCOVERY_NEW_RELEASE"); release != ""; {
				if _, err := os.Stat(release); err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			newSessions++
			sessionID := "native"
			if newSessions > 1 {
				sessionID = "native-" + strconv.Itoa(newSessions)
			}
			if os.Getenv("MODEX_ROUTER_COMMANDS") == "1" {
				_ = out.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + sessionID + `","update":{"sessionUpdate":"available_commands_update","availableCommands":[{"name":"plan","description":"Plan carefully"}]}}}`))
			}
			reply(map[string]any{"sessionId": sessionID, "configOptions": options()})
		case "session/list":
			if path := os.Getenv("MODEX_ROUTER_DISCOVERY_PAGES"); path != "" && req.Params.Cursor == "" {
				data, err := os.ReadFile(path)
				if err != nil || json.Unmarshal(data, &discoveryPages) != nil {
					os.Exit(7)
				}
			}
			if discoveryPages != nil {
				if req.Params.Cursor == os.Getenv("MODEX_ROUTER_DISCOVERY_STALL") && req.Params.Cursor != "" {
					time.Sleep(30 * time.Second)
					os.Exit(9)
				}
				reply(discoveryPages[req.Params.Cursor])
				continue
			}
			reply(map[string]any{"sessions": []any{map[string]string{"sessionId": "native", "cwd": cwd, "title": "List title"}}})
		case "session/load":
			sid := req.Params.Session
			if sid == "" {
				sid = "native"
			}
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": map[string]any{"sessionUpdate": "session_info_update", "title": "Load title"}}})
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]string{"type": "resource_link", "uri": "file:///tmp/note%20%231.txt", "mimeType": "text/plain"}}}})
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": sid, "update": map[string]any{"sessionUpdate": "user_message_chunk", "content": map[string]string{"type": "text", "text": loadText}}}})
			reply(map[string]any{"configOptions": options()})
		case "session/set_config_option":
			switch req.Params.Config {
			case "mode":
				if os.Getenv("MODEX_REJECT_MODE") == "1" && req.Params.Value == "plan" {
					emitOptions()
					f, _ := os.OpenFile(filepath.Join(cwd, "mode-attempts"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
					if f != nil {
						_, _ = f.WriteString("x")
						_ = f.Close()
					}
					_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32000, "message": "rejected"}})
					continue
				}
				mode = req.Params.Value
				if path := os.Getenv("MODEX_MODE_FAIL_FINAL_SAVE"); path != "" && mode == "plan" {
					if err := os.Rename(path, path+"-away"); err != nil {
						os.Exit(5)
					}
				}
				if os.Getenv("MODEX_REVIEW_BAD_MODE_ACK") == "1" {
					f, _ := os.OpenFile(filepath.Join(cwd, "review-mode-log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
					if f != nil {
						_, _ = f.WriteString(mode + "\n")
						_ = f.Close()
					}
					if mode == "plan" {
						reply(map[string]any{})
						continue
					}
				}
				emitOptions()
			case "model":
				model, level = req.Params.Value, "high"
			case "thought_level":
				if os.Getenv("MODEX_ROUTER_ECHO_PREVIOUS_OPTIONS") == "1" {
					_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
						"sessionId": req.Params.Session, "update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": options()},
					}})
				}
				level = req.Params.Value
			default:
				os.Exit(4)
			}
			reply(map[string]any{"configOptions": options()})
		case "session/prompt":
			_ = os.WriteFile(filepath.Join(cwd, "captured-prompt.json"), s.Bytes(), 0600)
			if reason, ok := strings.CutPrefix(req.Params.Prompt[0].Text, "stop:"); ok {
				reply(map[string]string{"stopReason": reason})
				continue
			}
			if reason, ok := strings.CutPrefix(req.Params.Prompt[0].Text, "stop-original:"); ok {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": reason}})
				reply(map[string]string{"stopReason": "end_turn"})
				continue
			}
			if reason, ok := strings.CutPrefix(req.Params.Prompt[0].Text, "stop-followup:"); ok {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "end_turn"}})
				reply(map[string]string{"stopReason": reason})
				continue
			}
			if req.Params.Prompt[0].Text == "wait" {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "native", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "before"}}}})
				promptID = req.ID
				continue
			}
			if req.Params.Prompt[0].Text == "both" {
				secondID = req.ID
				continue
			}
			if req.Params.Prompt[0].Text == "fast" {
				reply(map[string]string{"stopReason": "end_turn"})
				continue
			}
			if req.Params.Prompt[0].Text == "fail" {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32001, "message": "private"}})
				continue
			}
			if req.Params.Prompt[0].Text == "follow" {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "native", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "after"}}}})
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "end_turn"}})
				promptID = req.ID
				continue
			}
			if req.Params.Prompt[0].Text == "again" {
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "native", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "third"}}}})
				_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": promptID, "result": map[string]string{"stopReason": "end_turn"}})
				promptID = req.ID
				continue
			}
			if req.Params.Prompt[0].Text == "permission" {
				promptID = req.ID
				switch os.Getenv("MODEX_ROUTER_PERMISSION_CONTEXT") {
				case "1":
					_ = out.Encode(json.RawMessage(`{"jsonrpc":"2.0","id":"request-1","method":"session/request_permission","params":{"sessionId":"native","toolCall":{"name":"run_command","kind":"execute","title":"Run fixture command","rawInput":{"CommandLine":"printf fixture\nprintf done","secret":"PRIVATE"},"args":{"CommandLine":"printf fixture\nprintf done"},"rawOutput":"PRIVATE"},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}}`))
				case "2":
					_ = out.Encode(json.RawMessage(`{"jsonrpc":"2.0","id":"request-1","method":"session/request_permission","params":{"sessionId":"native","toolCall":{"name":"edit_file","kind":"edit","title":"Edit external file","content":[{"type":"diff","path":"/tmp/out.txt","oldText":"orig","newText":"updated"}]},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"always","kind":"allow_always"},{"optionId":"no","kind":"reject_once"}],"_meta":{"antigravity":{"autoReview":{"outcome":"escalate","trigger":"non_workspace_write","details":"Outside workspace"}}}}}`))
				default:
					_ = out.Encode(json.RawMessage(`{"jsonrpc":"2.0","id":"request-1","method":"session/request_permission","params":{"sessionId":"native","toolCall":{"title":"Run tool"},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}}`))
				}
				continue
			}
			if req.Params.Prompt[0].Text == "subagent" {
				for _, update := range []string{
					`{"sessionUpdate":"tool_call","toolCallId":"a","status":"in_progress","name":"invoke_subagent","kind":"other","rawInput":{"Role":"reviewer","Prompt":"PRIVATE_PROBE_TEXT"}}`,
					`{"sessionUpdate":"tool_call_update","toolCallId":"unrelated","status":"completed"}`,
					`{"sessionUpdate":"tool_call_update","toolCallId":"a","status":"completed"}`,
				} {
					_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "native", "update": json.RawMessage(update)}})
				}
			}
			_ = out.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "native", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]string{"type": "text", "text": "hello"}}}})
			reply(map[string]string{"stopReason": "end_turn"})
		default:
			os.Exit(3)
		}
	}
	os.Exit(0)
}

func TestSessionOptionsRestoreAcknowledgedSettings(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	call := func(method string, params map[string]any) any {
		t.Helper()
		raw, _ := json.Marshal(params)
		value, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
		if err != nil || !handled {
			t.Fatalf("%s: handled=%v err=%v", method, handled, err)
		}
		return value
	}
	result := call("threads/start", map[string]any{"agent": "antigravity"})
	id := result.(map[string]any)["thread"].(map[string]any)["id"].(string)
	call("threads/options/set", map[string]any{"thread_id": id, "id": "model", "value": "fixture-alt"})
	call("threads/options/set", map[string]any{"thread_id": id, "id": "thought_level", "value": "low"})
	r.Close()
	t.Setenv("MODEX_ROUTER_ECHO_PREVIOUS_OPTIONS", "1")
	r = New(context.Background(), bin, root, state)
	options := call("threads/options", map[string]any{"thread_id": id})
	raw, _ := json.Marshal(options)
	var snapshot struct {
		Options []struct {
			ID    string `json:"id"`
			Value string `json:"currentValue"`
		} `json:"options"`
	}
	if json.Unmarshal(raw, &snapshot) != nil || len(snapshot.Options) != 2 {
		t.Fatalf("invalid options: %s", raw)
	}
	values := map[string]string{}
	for _, option := range snapshot.Options {
		values[option.ID] = option.Value
	}
	if values["model"] != "fixture-alt" || values["thought_level"] != "low" {
		t.Fatalf("restored options = %v", values)
	}
}

func TestInvocationActivityUsesIdentifiedNativeCall(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	result, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := result.(map[string]any)["thread"].(map[string]any)["id"].(string)
	var activity []string
	done := make(chan struct{})
	emit := func(method string, raw json.RawMessage) {
		if strings.Contains(string(raw), "agentActivity") {
			activity = append(activity, string(raw))
		}
		if method == "turn/completed" {
			close(done)
		}
	}
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":"subagent"}`)}, emit); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("missing turn completion")
	}
	if len(activity) != 2 || !strings.Contains(activity[0], "reviewer") || !strings.Contains(activity[1], "invocationCompleted") {
		t.Fatalf("unexpected activity: %v", activity)
	}
	if strings.Contains(strings.Join(activity, " "), "PRIVATE_PROBE_TEXT") {
		t.Fatal("raw tool prompt escaped to the journal")
	}
}

func TestSessionOptionsRetryFailedSaveBeforeAcknowledging(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	call := func(method string, params map[string]any) (any, error) {
		t.Helper()
		raw, _ := json.Marshal(params)
		value, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
		if !handled {
			t.Fatalf("%s was not handled", method)
		}
		return value, err
	}
	result, err := call("threads/start", map[string]any{"agent": "antigravity"})
	if err != nil {
		t.Fatal(err)
	}
	id := result.(map[string]any)["thread"].(map[string]any)["id"].(string)
	broken := state + "-away"
	if err := os.Rename(state, broken); err != nil {
		t.Fatal(err)
	}
	if _, err := call("threads/options/set", map[string]any{"thread_id": id, "id": "model", "value": "fixture-alt"}); err == nil {
		t.Fatal("acknowledged an unsaved option change")
	}
	params := map[string]any{"thread_id": id}
	if _, err := call("threads/options", params); err == nil {
		t.Fatal("refresh acknowledged an unsaved configuration")
	}
	if err := os.Rename(broken, state); err != nil {
		t.Fatal(err)
	}
	if _, err := call("threads/options", params); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	got, err := call("threads/options", params)
	if err != nil {
		t.Fatal(err)
	}
	if options := got.(map[string]any)["options"].([]map[string]any); options[0]["currentValue"] != "fixture-alt" {
		t.Fatalf("restored options: %v", options)
	}
}

func TestReplayInvocationUpdatesExistingCall(t *testing.T) {
	c := chat{loading: true}
	launch := acp.Update{Kind: "tool_call", ToolCallID: "a", Subagent: true, Status: "in_progress", Role: "reviewer"}
	c.updateInvocation(launch)
	c.updateInvocation(launch)
	c.updateInvocation(acp.Update{Kind: "tool_call_update", ToolCallID: "other", Status: "completed"})
	c.updateInvocation(acp.Update{Kind: "tool_call_update", ToolCallID: "a", Status: "completed"})
	c.updateInvocation(acp.Update{Kind: "tool_call", ToolCallID: "b", Subagent: true, Status: "pending"})
	if len(c.messages) != 2 {
		t.Fatalf("replayed %d invocations, want 2", len(c.messages))
	}
	first, second := c.messages[0].Activity.Targets[0], c.messages[1].Activity.Targets[0]
	if first.Status != "invocationCompleted" || second.Status != "unknown" || first.Label != "reviewer" {
		t.Fatalf("replayed statuses: %+v, %+v", first, second)
	}
}

func canonicalTestDir(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func stage3RouterFixture(t *testing.T) (root, binary, state string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root, state = canonicalTestDir(t), t.TempDir()
	binary = filepath.Join(t.TempDir(), "agy")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(binary, []byte("#!/bin/sh\nMODEX_ROUTER_FIXTURE=1 exec "+strconv.Quote(exe)+" -test.run=^TestRouterACPFixture$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return
}

func TestSessionStreamAndRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root, state := t.TempDir(), t.TempDir()
	bin := filepath.Join(t.TempDir(), "agy")
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nMODEX_ROUTER_FIXTURE=1 exec " + strconv.Quote(executable) + " -test.run=^TestRouterACPFixture$\n"
	if err = os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	result, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil || !handled {
		t.Fatalf("start: %v", err)
	}
	id := result.(map[string]any)["thread"].(map[string]any)["id"].(string)
	var mu sync.Mutex
	var events []string
	complete := make(chan struct{})
	emit := func(method string, _ json.RawMessage) {
		mu.Lock()
		events = append(events, method)
		mu.Unlock()
		if method == "turn/completed" {
			close(complete)
		}
	}
	_, _, err = r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":"hi"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-complete:
	case <-time.After(3 * time.Second):
		t.Fatal("missing completion")
	}
	mu.Lock()
	got := strings.Join(events, ",")
	mu.Unlock()
	if got != "turn/started,item/completed,item/agentMessage/delta,turn/completed" {
		t.Fatalf("event ordering: %s", got)
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	defer r.Close()
	result, _, err = r.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"include_turns":true,"limit":10}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	history := result.(map[string]any)["messages"].([]message)
	if len(history) != 1 || history[0].Text != "restored" || len(history[0].Attachments) != 1 || history[0].Attachments[0].Path != "/tmp/note #1.txt" {
		t.Fatalf("recovered history: %#v", history)
	}
}

func TestDecisionRejectsUnrequestedFields(t *testing.T) {
	r := New(context.Background(), "missing", t.TempDir(), t.TempDir())
	defer r.Close()
	r.pending["agy:decision:test"] = pending{request: acp.PermissionRequest{AllowOption: "yes"}}
	_, handled, err := r.Handle(context.Background(), bridge.Command{Method: "decision/respond", Params: json.RawMessage(`{"decision_id":"agy:decision:test","result":{"decision":"accept","extra":true}}`)}, nil)
	if !handled || err == nil {
		t.Fatalf("unexpected decision accepted: %v", err)
	}
	if _, ok := r.pending["agy:decision:test"]; !ok {
		t.Fatal("invalid decision removed pending request")
	}
}

func TestPermissionIsReplayedAndOneShot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root, state := t.TempDir(), t.TempDir()
	bin := filepath.Join(t.TempDir(), "agy")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(bin, []byte("#!/bin/sh\nMODEX_ROUTER_FIXTURE=1 exec "+strconv.Quote(exe)+" -test.run=^TestRouterACPFixture$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	result, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := result.(map[string]any)["thread"].(map[string]any)["id"].(string)
	decisions := make(chan json.RawMessage, 2)
	complete := make(chan struct{})
	emit := func(method string, raw json.RawMessage) {
		if method == "decision/required" {
			decisions <- raw
		}
		if method == "turn/completed" {
			close(complete)
		}
	}
	_, _, err = r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":"permission"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	var decision struct {
		ID string `json:"decision_id"`
	}
	select {
	case raw := <-decisions:
		if json.Unmarshal(raw, &decision) != nil {
			t.Fatal("invalid decision")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing decision")
	}
	_, _, _ = r.Handle(context.Background(), bridge.Command{Method: "client/attached", Params: json.RawMessage(`{"attached":true}`)}, emit)
	select {
	case <-decisions:
	case <-time.After(time.Second):
		t.Fatal("missing replay")
	}
	answer := bridge.Command{Method: "decision/respond", Params: json.RawMessage(`{"decision_id":` + quote(decision.ID) + `,"result":{"decision":"decline"}}`)}
	if _, _, err = r.Handle(context.Background(), answer, emit); err != nil {
		t.Fatal(err)
	}
	if _, _, err = r.Handle(context.Background(), answer, emit); err == nil {
		t.Fatal("accepted decision twice")
	}
	select {
	case <-complete:
	case <-time.After(3 * time.Second):
		t.Fatal("missing completion")
	}
}

func TestInterruptMatchesActiveTurn(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root, state := t.TempDir(), t.TempDir()
	bin := filepath.Join(t.TempDir(), "agy")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(bin, []byte("#!/bin/sh\nMODEX_ROUTER_FIXTURE=1 exec "+strconv.Quote(exe)+" -test.run=^TestRouterACPFixture$\n"), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	start, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
	completed := make(chan json.RawMessage, 1)
	emit := func(method string, raw json.RawMessage) {
		if method == "turn/completed" {
			completed <- raw
		}
	}
	turn, _, err := r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"text":"wait"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	turnID := turn.(map[string]any)["turn"].(map[string]any)["id"].(string)
	interrupt := func(turn string) error {
		_, _, e := r.Handle(context.Background(), bridge.Command{Method: "turn/interrupt", Params: json.RawMessage(`{"thread_id":` + quote(id) + `,"turn_id":` + quote(turn) + `}`)}, emit)
		return e
	}
	if interrupt("wrong") == nil {
		t.Fatal("wrong turn was interrupted")
	}
	if err = interrupt(turnID); err != nil {
		t.Fatal(err)
	}
	select {
	case raw := <-completed:
		if !strings.Contains(string(raw), `"interrupted"`) {
			t.Fatalf("status: %s", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no completion")
	}
}

func TestSteerKeepsActiveTurnUntilBothPromptsFinish(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	call := func(method string, p map[string]any, emit func(string, json.RawMessage)) (any, error) {
		raw, _ := json.Marshal(p)
		v, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		return v, err
	}
	start, err := call("threads/start", map[string]any{"agent": "antigravity"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
	completed := make(chan json.RawMessage, 1)
	firstDelta := make(chan struct{}, 1)
	emit := func(method string, raw json.RawMessage) {
		if method == "item/agentMessage/delta" && strings.Contains(string(raw), "before") {
			firstDelta <- struct{}{}
		}
		if method == "turn/completed" {
			completed <- raw
		}
	}
	turn, err := call("turn/start", map[string]any{"thread_id": id, "text": "wait"}, emit)
	if err != nil {
		t.Fatal(err)
	}
	turnID := turn.(map[string]any)["turn"].(map[string]any)["id"].(string)
	select {
	case <-firstDelta:
	case <-time.After(3 * time.Second):
		t.Fatal("missing initial delta")
	}
	if _, err = call("turn/steer", map[string]any{"thread_id": id, "turn_id": "stale", "text": "follow"}, emit); err == nil {
		t.Fatal("accepted stale turn")
	}
	for _, extra := range []map[string]any{{"text": " "}, {"text": "follow", "attachments": []any{}}, {"text": "follow", "references": []any{}}, {"text": "follow", "model": "x"}, {"text": "follow", "effort": "high"}} {
		extra["thread_id"] = id
		extra["turn_id"] = turnID
		if _, err = call("turn/steer", extra, emit); err == nil {
			t.Fatalf("accepted invalid steer %v", extra)
		}
	}
	got, err := call("turn/steer", map[string]any{"thread_id": id, "turn_id": turnID, "text": "follow"}, emit)
	if err != nil || got.(map[string]any)["turnId"] != turnID {
		t.Fatalf("steer: %v %v", got, err)
	}
	select {
	case <-completed:
		t.Fatal("completed before follow-up response")
	case <-time.After(100 * time.Millisecond):
	}
	got2, err := call("turn/steer", map[string]any{"thread_id": id, "turn_id": turnID, "text": "again"}, emit)
	if err != nil || got2.(map[string]any)["turnId"] != turnID {
		t.Fatalf("second steer during active turn: %v %v", got2, err)
	}
	select {
	case <-completed:
		t.Fatal("completed before second follow-up response")
	case <-time.After(100 * time.Millisecond):
	}
	if _, err = call("turn/interrupt", map[string]any{"thread_id": id, "turn_id": turnID}, emit); err != nil {
		t.Fatal(err)
	}
	select {
	case raw := <-completed:
		if !strings.Contains(string(raw), `"interrupted"`) {
			t.Fatalf("completion: %s", raw)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("missing completion")
	}
	history, err := call("threads/read", map[string]any{"thread_id": id, "include_turns": true}, emit)
	if err != nil {
		t.Fatal(err)
	}
	messages := history.(map[string]any)["messages"].([]message)
	var assistants []message
	for _, m := range messages {
		if m.Role == "assistant" {
			assistants = append(assistants, m)
		}
	}
	if len(assistants) != 3 || assistants[0].ID == assistants[1].ID || assistants[1].ID == assistants[2].ID || assistants[0].Text != "before" || assistants[1].Text != "after" || assistants[2].Text != "third" {
		t.Fatalf("assistant segments: %+v", assistants)
	}
}

func TestSteerResponseBeforeOriginalAndNativeError(t *testing.T) {
	for _, tc := range []struct{ text, status string }{{"fast", "interrupted"}, {"fail", "failed"}, {"both", "interrupted"}} {
		t.Run(tc.text, func(t *testing.T) {
			root, bin, state := stage3RouterFixture(t)
			r := New(context.Background(), bin, root, state)
			defer r.Close()
			call := func(method string, p map[string]any, emit func(string, json.RawMessage)) (any, error) {
				raw, _ := json.Marshal(p)
				v, _, e := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
				return v, e
			}
			start, e := call("threads/start", map[string]any{"agent": "antigravity"}, nil)
			if e != nil {
				t.Fatal(e)
			}
			id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
			completed := make(chan json.RawMessage, 1)
			emit := func(method string, raw json.RawMessage) {
				if method == "turn/completed" {
					completed <- raw
				}
			}
			turn, e := call("turn/start", map[string]any{"thread_id": id, "text": "wait"}, emit)
			if e != nil {
				t.Fatal(e)
			}
			turnID := turn.(map[string]any)["turn"].(map[string]any)["id"].(string)
			_, e = call("turn/steer", map[string]any{"thread_id": id, "turn_id": turnID, "text": tc.text}, emit)
			if e != nil {
				t.Fatal(e)
			}
			select {
			case <-completed:
				t.Fatal("completed before original response")
			case <-time.After(100 * time.Millisecond):
			}
			_, e = call("turn/interrupt", map[string]any{"thread_id": id, "turn_id": turnID}, emit)
			if e != nil {
				t.Fatal(e)
			}
			select {
			case raw := <-completed:
				if !strings.Contains(string(raw), `"`+tc.status+`"`) {
					t.Fatalf("completion: %s", raw)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing completion")
			}
		})
	}
}

func TestAntigravityTurnOutcomes(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	completed := make(chan json.RawMessage, 1)
	call := func(method string, p map[string]any) any {
		t.Helper()
		raw, _ := json.Marshal(p)
		value, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, func(event string, params json.RawMessage) {
			if event == "turn/completed" {
				completed <- params
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	start := call("threads/start", map[string]any{"agent": "antigravity"}).(map[string]any)
	id := start["thread"].(map[string]any)["id"].(string)
	for _, tc := range []struct {
		text, followup, status, category string
	}{
		{"stop:end_turn", "", "completed", ""},
		{"stop:cancelled", "", "interrupted", ""},
		{"stop:max_tokens", "", "failed", "response_token_limit"},
		{"stop:refusal", "", "failed", "agent_refusal"},
		{"stop:private-upstream-value", "", "failed", "turn_failed"},
		{"fail", "", "failed", "turn_failed"},
		{"wait", "stop-original:max_turn_requests", "failed", "turn_request_limit"},
		{"wait", "stop-followup:max_tokens", "failed", "response_token_limit"},
	} {
		t.Run(tc.text+"_"+tc.followup, func(t *testing.T) {
			turn := call("turn/start", map[string]any{"thread_id": id, "text": tc.text}).(map[string]any)["turn"].(map[string]any)["id"].(string)
			if tc.followup != "" {
				call("turn/steer", map[string]any{"thread_id": id, "turn_id": turn, "text": tc.followup})
			}
			select {
			case raw := <-completed:
				var result struct {
					Turn struct {
						ID, Status string
					}
					Notice struct {
						Category, Message string
					}
				}
				if err := json.Unmarshal(raw, &result); err != nil || result.Turn.ID != turn || result.Turn.Status != tc.status ||
					result.Notice.Category != tc.category || (tc.category != "" && result.Notice.Message == "") ||
					strings.Contains(string(raw), "private-upstream-value") ||
					strings.Contains(strings.ToLower(result.Notice.Message), "private") {
					t.Fatalf("unexpected terminal event: %s", raw)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("missing terminal event")
			}
			raw, _ := json.Marshal(call("threads/read", map[string]any{"thread_id": id, "include_turns": true}))
			var history struct {
				Messages []struct {
					Role, Status string
					TurnID       string                    `json:"turn_id"`
					Notice       struct{ Category string } `json:"turn_notice"`
				}
			}
			if err := json.Unmarshal(raw, &history); err != nil {
				t.Fatal(err)
			}
			found := false
			for _, message := range history.Messages {
				if message.Role == "user" && message.TurnID == turn {
					found = true
					if message.Status != tc.status || message.Notice.Category != tc.category {
						t.Fatalf("history lost terminal outcome: %+v", message)
					}
				}
			}
			if !found {
				t.Fatal("submitted prompt missing from history")
			}
		})
	}
}

func TestReadinessRejectsEmptyModelList(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	bin := filepath.Join(t.TempDir(), "agy")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nexit 0\n"), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, t.TempDir(), t.TempDir())
	defer r.Close()
	if entry := r.Readiness(context.Background(), ""); entry["ready"] != false || entry["reason"] != "Antigravity returned no models" {
		t.Fatalf("empty model list readiness: %v", entry)
	}
}

func TestReadinessReportsMissingSSHLoginWithoutOpeningIt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\n" +
		"[ \"$1\" = models ] || exit 2\n" +
		"printf 'Please sign in before fetching models.\\n' >&2\n" +
		"exit 1\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, t.TempDir(), t.TempDir())
	defer r.Close()
	entry := r.Readiness(context.Background(), "")
	if entry["ready"] != false || entry["reason"] != "Run agy acp --login on the host" {
		t.Fatalf("sign-in readiness: %v", entry)
	}
}

func TestAttachmentTurnSendsNativeBlocksAndConfirmsMetadata(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	path := filepath.Join(root, "note #1.txt")
	if err := os.WriteFile(path, []byte("hello attached"), 0600); err != nil {
		t.Fatal(err)
	}
	imagePath := filepath.Join(root, "image #1.png")
	if err := os.WriteFile(imagePath, []byte("\x89PNG\r\n\x1a\nexample"), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	start, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
	raw, _ := json.Marshal(map[string]any{"thread_id": id, "text": "look", "attachments": []map[string]string{{"path": imagePath, "kind": "image"}, {"path": path, "kind": "file"}}})
	events := make(chan json.RawMessage, 1)
	done := make(chan struct{})
	_, _, err = r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: raw}, func(method string, b json.RawMessage) {
		if method == "item/completed" {
			events <- b
		} else if method == "turn/completed" {
			close(done)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	event := <-events
	<-done
	if !strings.Contains(string(event), `"attachments"`) || strings.Contains(string(event), "hello attached") {
		t.Fatalf("confirmation: %s", event)
	}
	b, err := os.ReadFile(filepath.Join(root, "captured-prompt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Params struct {
			Prompt []struct {
				Type     string `json:"type"`
				Text     string `json:"text"`
				MIME     string `json:"mimeType"`
				Data     string `json:"data"`
				URI      string `json:"uri"`
				Resource struct {
					URI  string `json:"uri"`
					MIME string `json:"mimeType"`
					Text string `json:"text"`
				} `json:"resource"`
			} `json:"prompt"`
		} `json:"params"`
	}
	if err := json.Unmarshal(b, &request); err != nil {
		t.Fatal(err)
	}
	p := request.Params.Prompt
	if len(p) != 3 || p[0].Type != "text" || p[0].Text != "look" || p[1].Type != "image" || p[1].MIME != "image/png" || p[1].Data != "iVBORw0KGgpleGFtcGxl" || !strings.HasSuffix(p[1].URI, "/image%20%231.png") || p[2].Type != "resource" || p[2].Resource.MIME != "text/plain" || p[2].Resource.Text != "hello attached" || !strings.HasSuffix(p[2].Resource.URI, "/note%20%231.txt") {
		t.Fatalf("native prompt: %s", b)
	}
}

func TestAttachmentOnlyAndRefusalBeforeDispatch(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	path := filepath.Join(root, "file.txt")
	if err := os.WriteFile(path, []byte("private note"), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	start, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
	call := func(p string, emit func(string, json.RawMessage)) error {
		raw, _ := json.Marshal(map[string]any{"thread_id": id, "text": "", "attachments": []map[string]string{{"path": p, "kind": "file"}}})
		_, _, err := r.Handle(context.Background(), bridge.Command{Method: "turn/start", Params: raw}, emit)
		return err
	}
	if err := call(filepath.Join(root, "missing-secret"), nil); err == nil || strings.Contains(err.Error(), "missing-secret") {
		t.Fatalf("invalid file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "captured-prompt.json")); !os.IsNotExist(err) {
		t.Fatal("invalid attachment dispatched")
	}
	done := make(chan struct{})
	if err := call(path, func(method string, raw json.RawMessage) {
		if method == "turn/completed" {
			close(done)
		}
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("missing completion")
	}
	b, err := os.ReadFile(filepath.Join(root, "captured-prompt.json"))
	if err != nil {
		t.Fatal(err)
	}
	var request struct {
		Params struct {
			Prompt []struct {
				Type string `json:"type"`
			} `json:"prompt"`
		} `json:"params"`
	}
	if json.Unmarshal(b, &request) != nil || len(request.Params.Prompt) != 1 || request.Params.Prompt[0].Type != "resource" {
		t.Fatalf("attachment only prompt: %s", b)
	}
}

func TestNativeTitleUpdatesAndRecovery(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(`[{"id":"agy:123","native_id":"native","workspace":`+quote(root)+`}]`), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	result, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/resume", Params: json.RawMessage(`{"thread_id":"agy:123"}`)}, nil)
	if err != nil || !handled {
		t.Fatalf("resume: %v %v", handled, err)
	}
	if got := result.(map[string]any)["thread"].(map[string]any)["name"]; got != "Load title" {
		t.Fatalf("resume title: %v", got)
	}
	var events []string
	r.mu.Lock()
	client := r.clients[root]
	r.chats["agy:123"].emit = func(method string, params json.RawMessage) { events = append(events, method+":"+string(params)) }
	r.mu.Unlock()
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "  Live title  "})
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "Live title"})
	r.update("/other", nil, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "Wrong"})
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "bad\x01title"})
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: strings.Repeat("é", 257)})
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "   "})
	if len(events) != 1 || !strings.Contains(events[0], `"threadName":"Live title"`) {
		t.Fatalf("events: %v", events)
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	if got := r.Threads()[0]["name"]; got != "Live title" {
		t.Fatalf("persisted title: %v", got)
	}
}

func TestTitleSaveRetriesWithoutDuplicateEventsOrInterruptingStream(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	var events []string
	emit := func(method string, _ json.RawMessage) { events = append(events, method) }
	result, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	id := result.(map[string]any)["thread"].(map[string]any)["id"].(string)
	r.mu.Lock()
	c := r.chats[id]
	client := r.clients[root]
	c.emit = emit
	c.active = "turn"
	r.mu.Unlock()
	broken := state + "-away"
	if err := os.Rename(state, broken); err != nil {
		t.Fatal(err)
	}
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "New title"})
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "agent_message_chunk", TurnID: "turn", Text: "still streaming"})
	if got := r.Threads()[0]["name"]; got != "New title" {
		t.Fatalf("visible title: %v", got)
	}
	if err := os.Rename(broken, state); err != nil {
		t.Fatal(err)
	}
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "New title"})
	saved := New(context.Background(), bin, root, state)
	if got := saved.Threads()[0]["name"]; got != "New title" {
		t.Fatalf("duplicate retry did not persist title: %v", got)
	}
	saved.Close()
	if len(events) != 2 || events[0] != "thread/name/updated" || events[1] != "item/agentMessage/delta" {
		t.Fatalf("events: %v", events)
	}
	if err := os.Rename(state, broken); err != nil {
		t.Fatal(err)
	}
	r.update(root, &client, acp.Update{SessionID: "native", Kind: "session_info_update", Text: "Next title"})
	if err := os.Rename(broken, state); err != nil {
		t.Fatal(err)
	}
	_, _, err = r.Handle(context.Background(), bridge.Command{Method: "threads/resume", Params: json.RawMessage(`{"thread_id":` + quote(id) + `}`)}, emit)
	if err != nil {
		t.Fatal(err)
	}
	saved = New(context.Background(), bin, root, state)
	if got := saved.Threads()[0]["name"]; got != "Next title" {
		t.Fatalf("resume retry did not persist title: %v", got)
	}
	saved.Close()
	if len(events) != 3 {
		t.Fatalf("duplicate event on resume: %v", events)
	}
}

func TestUsageSnapshotDeduplicatesAndAcceptsCompaction(t *testing.T) {
	root := canonicalTestDir(t)
	r := New(context.Background(), "", root, t.TempDir())
	defer r.Close()
	var events []string
	c := &chat{record: record{ID: "agy:test", Native: "native", Workspace: root}, emit: func(method string, raw json.RawMessage) {
		if method == "thread/tokenUsage/updated" {
			events = append(events, string(raw))
		}
	}}
	r.chats[c.ID] = c
	r.update(root, nil, acp.Update{SessionID: "native", Kind: "usage_update", Used: 15709, Size: 1048576})
	r.update(root, nil, acp.Update{SessionID: "native", Kind: "usage_update", Used: 15709, Size: 1048576})
	r.update(root, nil, acp.Update{SessionID: "native", Kind: "usage_update", Used: 100, Size: 1048576})
	r.update(root, nil, acp.Update{SessionID: "foreign", Kind: "usage_update", Used: 200, Size: 1048576})
	r.update(t.TempDir(), nil, acp.Update{SessionID: "native", Kind: "usage_update", Used: 300, Size: 1048576})
	v, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/status", Params: json.RawMessage(`{"thread_id":"agy:test"}`)}, nil)
	raw, _ := json.Marshal(v)
	if err != nil || len(events) != 2 || !strings.Contains(events[0], `"totalTokens":15709`) || !strings.Contains(string(raw), `"totalTokens":100`) {
		t.Fatalf("events=%v status=%s err=%v", events, raw, err)
	}
}

func TestUsageModelChangesResetOnlyPreviousSample(t *testing.T) {
	root := t.TempDir()
	r := New(context.Background(), "", root, t.TempDir())
	defer r.Close()
	var events []string
	c := &chat{record: record{ID: "agy:test", Native: "native", Workspace: root}, emit: func(method string, raw json.RawMessage) {
		if method == "thread/tokenUsage/updated" {
			events = append(events, string(raw))
		}
	}}
	r.chats[c.ID] = c
	update := func(u acp.Update) { u.SessionID = "native"; r.update(root, nil, u) }
	update(acp.Update{Kind: "usage_update", Model: "a", Used: 50, Size: 100})
	update(acp.Update{Kind: "model_update", Model: "b"})
	update(acp.Update{Kind: "usage_update", Used: 20, Size: 200})
	update(acp.Update{Kind: "model_update", Model: "b"})
	if len(events) != 3 || !strings.Contains(events[1], `"tokenUsage":null`) || c.usage == nil || c.usage.Last.TotalTokens != 20 {
		t.Fatalf("events=%v usage=%+v", events, c.usage)
	}
}

func TestRetiredClientUpdatesCannotRestoreUsage(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	old, err := r.client(root)
	if err != nil {
		t.Fatal(err)
	}
	c := &chat{record: record{ID: "agy:test", Native: "native", Workspace: root}}
	r.chats[c.ID] = c
	r.update(root, &old, acp.Update{SessionID: "native", Kind: "usage_update", Used: 10, Size: 100})
	r.retire(root, old)
	r.update(root, &old, acp.Update{SessionID: "native", Kind: "usage_update", Used: 10, Size: 100})
	if c.usage != nil {
		t.Fatalf("retired callback restored usage: %+v", c.usage)
	}
	current, err := r.client(root)
	if err != nil {
		t.Fatal(err)
	}
	r.update(root, &current, acp.Update{SessionID: "native", Kind: "usage_update", Used: 20, Size: 100})
	r.update(root, &old, acp.Update{SessionID: "native", Kind: "usage_update", Used: 10, Size: 100})
	if c.usage == nil || c.usage.Last.TotalTokens != 20 {
		t.Fatalf("stale callback changed usage: %+v", c.usage)
	}
}

func TestCommandCardLiveAndReplay(t *testing.T) {
	var events []string
	c := &chat{record: record{ID: "thread"}, active: "turn", emit: func(method string, raw json.RawMessage) { events = append(events, method+":"+string(raw)) }}
	r := &Router{}
	for _, raw := range []string{
		`{"Kind":"tool_call","TurnID":"turn","ToolCallID":"c","Status":"in_progress","CommandTool":true,"Command":"printf hi"}`,
		`{"Kind":"tool_call_update","TurnID":"turn","ToolCallID":"c","Status":"pending"}`,
		`{"Kind":"tool_call_update","TurnID":"turn","ToolCallID":"c","Status":"completed","Output":"hi","ExitCode":0}`,
		`{"Kind":"tool_call_update","TurnID":"turn","ToolCallID":"c","Status":"in_progress"}`,
	} {
		var u acp.Update
		if err := json.Unmarshal([]byte(raw), &u); err != nil {
			t.Fatal(err)
		}
		r.updateLocked(c, u)
	}
	b, _ := json.Marshal(c.messages)
	if len(c.messages) != 1 || !strings.Contains(string(b), `"role":"command"`) || !strings.Contains(string(b), `"text":"hi"`) || !strings.Contains(string(b), `"exit_code":0`) {
		t.Fatalf("history: %s", b)
	}
	if len(events) != 2 || !strings.Contains(events[0], "item/started") || !strings.Contains(events[1], "item/completed") {
		t.Fatalf("events: %v", events)
	}
	replay := &chat{loading: true}
	var u acp.Update
	_ = json.Unmarshal([]byte(`{"Kind":"tool_call","ToolCallID":"c","Status":"completed","CommandTool":true,"Command":"printf hi","Output":"hi","ExitCode":0}`), &u)
	r.updateLocked(replay, u)
	b, _ = json.Marshal(replay.messages)
	if len(replay.messages) != 1 || !strings.Contains(string(b), `"status":"completed"`) {
		t.Fatalf("replay: %s", b)
	}
}

func TestCommandSeparatesAssistantSegmentsAndClosesUnknown(t *testing.T) {
	r := &Router{pending: map[string]pending{}}
	c := &chat{record: record{ID: "t"}, active: "turn"}
	r.updateLocked(c, acp.Update{Kind: "agent_message_chunk", TurnID: "turn", Text: "before"})
	var u acp.Update
	_ = json.Unmarshal([]byte(`{"Kind":"tool_call","TurnID":"turn","ToolCallID":"c","Status":"in_progress","CommandTool":true,"Command":"echo"}`), &u)
	r.updateLocked(c, u)
	r.updateLocked(c, acp.Update{Kind: "agent_message_chunk", TurnID: "turn", Text: "after"})
	r.finishLocked(c, "turn", turnOutcome{status: "failed"})
	if len(c.messages) != 3 || c.messages[0].ID == c.messages[2].ID || c.messages[1].Status != "unknown" {
		t.Fatalf("messages: %+v", c.messages)
	}
}

func TestInterleavedReasoningAndAssistantHaveUniqueTimelineIDs(t *testing.T) {
	r := &Router{}
	type event struct {
		method string
		params struct {
			ItemID string `json:"itemId"`
			Delta  string `json:"delta"`
			Item   struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"item"`
		}
	}
	var events []event
	c := &chat{record: record{ID: "thread"}, active: "turn", emit: func(method string, raw json.RawMessage) {
		e := event{method: method}
		if err := json.Unmarshal(raw, &e.params); err != nil {
			t.Fatal(err)
		}
		events = append(events, e)
	}}
	for _, u := range []acp.Update{
		{Kind: "agent_message_chunk", TurnID: "turn", Text: "be"},
		{Kind: "agent_message_chunk", TurnID: "turn", Text: "fore"},
		{Kind: "agent_thought_chunk", TurnID: "turn", Text: "thinking"},
		{Kind: "agent_message_chunk", TurnID: "turn", Text: "after"},
		{Kind: "agent_thought_chunk", TurnID: "turn", Text: "more"},
		{Kind: "tool_call", TurnID: "turn", ToolCallID: "unrecognized"},
		{Kind: "agent_thought_chunk", TurnID: "turn", Text: "again"},
		{Kind: "agent_message_chunk", TurnID: "turn", Text: "done"},
	} {
		r.updateLocked(c, u)
	}
	wantRoles := []string{"assistant", "reasoning", "assistant", "reasoning", "reasoning", "assistant"}
	wantText := []string{"before", "thinking", "after", "more", "again", "done"}
	if len(c.messages) != len(wantRoles) {
		t.Fatalf("messages: %+v", c.messages)
	}
	ids := map[string]bool{}
	for i, m := range c.messages {
		if m.Role != wantRoles[i] || m.Text != wantText[i] || ids[m.ID] {
			t.Fatalf("message %d: %+v; timeline: %+v", i, m, c.messages)
		}
		ids[m.ID] = true
		var streamed string
		started, completed := 0, 0
		for _, e := range events {
			if e.method == "item/agentMessage/delta" && e.params.ItemID == m.ID {
				streamed += e.params.Delta
			}
			if e.params.Item.ID == m.ID && e.params.Item.Type == "reasoning" {
				if e.method == "item/started" {
					started++
				}
				if e.method == "item/completed" {
					completed++
				}
			}
		}
		if m.Role == "assistant" && streamed != m.Text || m.Role == "reasoning" && (started != 1 || completed != 1) {
			t.Fatalf("stream mismatch for %+v: text %q, starts %d, completions %d", m, streamed, started, completed)
		}
	}
}

func TestReasoningChunksContinueAfterAsyncDiff(t *testing.T) {
	r := &Router{}
	c := &chat{active: "turn"}
	r.updateLocked(c, acp.Update{Kind: "tool_call", TurnID: "turn", ToolCallID: "edit"})
	r.updateLocked(c, acp.Update{Kind: "agent_thought_chunk", TurnID: "turn", Text: "before"})
	r.updateLocked(c, acp.Update{Kind: "tool_call_update", TurnID: "turn", ToolCallID: "edit", Status: "completed", Diffs: []acp.Diff{{Path: "a", OldText: "old", NewText: "new"}}})
	for _, text := range []string{"a", "b", "c"} {
		r.updateLocked(c, acp.Update{Kind: "agent_thought_chunk", TurnID: "turn", Text: text})
	}
	if len(c.messages) != 3 || c.messages[0].Role != "reasoning" || c.messages[0].Text != "before" || c.messages[1].Role != "file_change" || c.messages[2].Role != "reasoning" || c.messages[2].Text != "abc" || c.messages[0].ID == c.messages[2].ID {
		t.Fatalf("timeline: %+v", c.messages)
	}
}

func TestCommandSparseCompletionAndTurnIsolation(t *testing.T) {
	r := &Router{pending: map[string]pending{}}
	var events []string
	c := &chat{record: record{ID: "thread"}, active: "one", emit: func(method string, raw json.RawMessage) { events = append(events, method+string(raw)) }}
	apply := func(s string) {
		var u acp.Update
		if err := json.Unmarshal([]byte(s), &u); err != nil {
			t.Fatal(err)
		}
		r.updateLocked(c, u)
	}
	apply(`{"Kind":"tool_call","TurnID":"wrong","ToolCallID":"c","CommandTool":true,"Command":"bad"}`)
	apply(`{"Kind":"tool_call","TurnID":"one","ToolCallID":"c","CommandTool":true,"Command":"echo ok","Status":"in_progress"}`)
	apply(`{"Kind":"tool_call_update","TurnID":"one","ToolCallID":"c","ForeignTool":true,"Status":"completed","Output":"bad"}`)
	apply(`{"Kind":"tool_call_update","TurnID":"one","ToolCallID":"c","Output":"ok","ExitCode":0}`)
	apply(`{"Kind":"tool_call_update","TurnID":"one","ToolCallID":"c","Status":"completed"}`)
	apply(`{"Kind":"tool_call_update","TurnID":"one","ToolCallID":"c","Status":"failed","Output":"late"}`)
	if len(c.messages) != 1 || c.messages[0].Text != "ok" || c.messages[0].Status != "completed" || c.messages[0].ExitCode == nil || *c.messages[0].ExitCode != 0 || len(events) != 2 {
		t.Fatalf("messages %+v events %v", c.messages, events)
	}
}

func TestFileDiffLiveReplayAndOrdering(t *testing.T) {
	r := &Router{}
	var events []string
	c := &chat{record: record{ID: "thread"}, active: "turn", emit: func(method string, raw json.RawMessage) { events = append(events, method+string(raw)) }}
	apply := func(c *chat, s string) {
		var u acp.Update
		if err := json.Unmarshal([]byte(s), &u); err != nil {
			t.Fatal(err)
		}
		r.updateLocked(c, u)
	}
	apply(c, `{"Kind":"agent_message_chunk","TurnID":"turn","Text":"before"}`)
	frame := `{"Kind":"tool_call_update","TurnID":"turn","ToolCallID":"a","Status":"completed","Diffs":[{"Path":"/tmp/a","OldText":"same\nold\nend\n","NewText":"same\nnew\nend\n"}]}`
	apply(c, frame)
	apply(c, frame)
	apply(c, `{"Kind":"agent_message_chunk","TurnID":"turn","Text":"after"}`)
	b, _ := json.Marshal(c.messages)
	if len(c.messages) != 3 || c.messages[0].ID == c.messages[2].ID || !strings.Contains(string(b), `"role":"file_change"`) || !strings.Contains(string(b), `-old\n+new`) || len(events) != 3 || !strings.Contains(events[1], `"type":"fileChange"`) {
		t.Fatalf("history %s events %v", b, events)
	}
	replay := &chat{loading: true}
	apply(replay, frame)
	apply(replay, frame)
	if len(replay.messages) != 1 {
		t.Fatalf("replay: %+v", replay.messages)
	}
}

func TestFileDiffReplayBoundaryAndLimits(t *testing.T) {
	r := &Router{}
	c := &chat{loading: true}
	apply := func(s string) {
		var u acp.Update
		if err := json.Unmarshal([]byte(s), &u); err != nil {
			t.Fatal(err)
		}
		r.updateLocked(c, u)
	}
	frame := `{"Kind":"tool_call","ToolCallID":"a","Status":"completed","Diffs":[{"Path":"/a","OldText":"x","NewText":"y"}]}`
	apply(frame)
	apply(frame)
	apply(`{"Kind":"user_message_chunk","Text":"next"}`)
	apply(frame)
	if len(c.messages) != 3 || c.messages[2].Role != "file_change" {
		t.Fatalf("replay: %+v", c.messages)
	}
	patch := displayDiffLimit(strings.Repeat("x\n", 30000), strings.Repeat("y\n", 30000), 32<<10)
	if len(patch) > 33000 || !strings.Contains(patch, "[Diff truncated]") {
		t.Fatalf("unbounded patch length %d", len(patch))
	}
}

func TestFileDiffShowsOmissionAndLiteralMarker(t *testing.T) {
	r := &Router{}
	c := &chat{loading: true}
	var u acp.Update
	_ = json.Unmarshal([]byte(`{"Kind":"tool_call","ToolCallID":"x","Status":"completed","DiffsTruncated":true,"Diffs":[{"Path":"/a","OldText":"[Diff truncated]\n","NewText":"new\n"}]}`), &u)
	r.updateLocked(c, u)
	b, _ := json.Marshal(c.messages)
	if !strings.Contains(string(b), `-[Diff truncated]\n+new\n`) || !strings.Contains(string(b), "[Additional diffs truncated]") {
		t.Fatalf("history: %s", b)
	}
}

func TestAttachmentContextAppliesOnlyToFutureProcesses(t *testing.T) {
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	root, bin, state := stage3RouterFixture(t)
	log := filepath.Join(t.TempDir(), "env")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"${SSH_CONNECTION-unset}\" >> " + strconv.Quote(log) + "\nif [ \"$1\" = models ]; then printf 'fixture-model\\tFixture model\\n'; exit; fi\nMODEX_ROUTER_FIXTURE=1 exec " + strconv.Quote(exe) + " -test.run=^TestRouterACPFixture$\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SSH_CONNECTION", "inherited")
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetSSHConnection("first")
	first, err := r.client(root)
	if err != nil {
		t.Fatal(err)
	}
	r.SetSSHConnection("second")
	again, err := r.client(root)
	if err != nil || again != first {
		t.Fatalf("existing client changed: %v", err)
	}
	other := t.TempDir()
	if _, err := r.client(other); err != nil {
		t.Fatal(err)
	}
	if got := r.Readiness(context.Background(), "")["ready"]; got != true {
		t.Fatalf("readiness: %v", got)
	}
	r.SetSSHConnection("")
	if _, err := r.client(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(data), "first\nsecond\nsecond\nsecond\ninherited\n"; got != want {
		t.Fatalf("child contexts: %q, want %q", got, want)
	}
}

func TestReadinessUsesRequestedWorkspaceAndCancellation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root := canonicalTestDir(t)
	marker := filepath.Join(root, "marker")
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\npwd > \"${MODEX_TEST_MARKER}.tmp\" && mv \"${MODEX_TEST_MARKER}.tmp\" \"$MODEX_TEST_MARKER\"\nexec sleep 30\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODEX_TEST_MARKER", marker)
	r := New(context.Background(), bin, t.TempDir(), t.TempDir())
	defer r.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); r.Readiness(ctx, root) }()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(marker); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatal("probe did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("probe ignored cancellation")
	}
	data, err := os.ReadFile(marker)
	if err != nil || strings.TrimSpace(string(data)) != root {
		t.Fatalf("workspace=%q error=%v", data, err)
	}
}

func TestRemovedModeRequiresDurableExplicitRecovery(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"removed"}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	call := func(method, params string) (any, error) {
		v, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: json.RawMessage(params)}, nil)
		return v, err
	}
	params := `{"thread_id":"agy:123"}`
	for i := 0; i < 2; i++ {
		v, err := call("threads/options", params)
		if err != nil || v.(map[string]any)["mode_restore_required"] != true {
			t.Fatalf("refresh %d: %v %v", i, v, err)
		}
	}
	if _, err := call("turn/start", `{"thread_id":"agy:123","text":"no"}`); err == nil {
		t.Fatal("recovery admitted turn")
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	v, err := call("threads/options", params)
	if err != nil || v.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("restart: %v %v", v, err)
	}
	v, err = call("threads/options/set", `{"thread_id":"agy:123","id":"mode","value":"default"}`)
	if err != nil || v.(map[string]any)["mode_restore_required"] != false {
		t.Fatalf("recovery: %v %v", v, err)
	}
}

func TestRejectedModeRestoreDoesNotRetryAfterRestart(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_REJECT_MODE", "1")
	root, bin, state := stage3RouterFixture(t)
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"plan"}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	events := make(chan json.RawMessage, 8)
	emit := func(method string, raw json.RawMessage) {
		if method == "thread/options/updated" {
			events <- raw
		}
	}
	call := func() (any, error) {
		v, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options", Params: json.RawMessage(`{"thread_id":"agy:123"}`)}, emit)
		return v, err
	}
	for i := 0; i < 2; i++ {
		v, err := call()
		if err != nil || v.(map[string]any)["mode_restore_required"] != true {
			t.Fatalf("refresh: %v %v", v, err)
		}
	}
	var last json.RawMessage
	for len(events) > 0 {
		last = <-events
	}
	if len(last) > 0 && (!strings.Contains(string(last), `"mode_restore_required":true`) || !strings.Contains(string(last), `"currentValue":"default"`)) {
		t.Errorf("latest live options disagree with Refresh: %s", last)
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	if v, err := call(); err != nil || v.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("restart: %v %v", v, err)
	}
	attempts, err := os.ReadFile(filepath.Join(root, "mode-attempts"))
	if err != nil || string(attempts) != "x" {
		t.Fatalf("restore attempted again: %q %v", attempts, err)
	}
}

func TestNewChatPublishesOptionUpdateAfterDurableSet(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	v, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)
	events := make(chan json.RawMessage, 4)
	emit := func(method string, raw json.RawMessage) {
		if method == "thread/options/updated" {
			events <- raw
		}
	}
	params, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: params}, emit); err != nil {
		t.Fatal(err)
	}
	var event json.RawMessage
	for len(events) > 0 {
		event = <-events
	}
	if !strings.Contains(string(event), `"mode_restore_required":false`) || !strings.Contains(string(event), `"currentValue":"plan"`) {
		t.Fatalf("missing final durable options event: %s", event)
	}
}

func TestModeRestoreMarkerSaveFailureBlocksUntilDurableRefresh(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_REJECT_MODE", "1")
	root, bin, state := stage3RouterFixture(t)
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"plan"}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	away := state + "-away"
	if err := os.Rename(state, away); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(away); err == nil {
			_ = os.Rename(away, state)
		}
	}()
	call := func(method, params string) (any, error) {
		value, handled, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: json.RawMessage(params)}, nil)
		if !handled {
			t.Fatalf("%s was not handled", method)
		}
		return value, err
	}
	if _, err := call("threads/options", `{"thread_id":"agy:123"}`); err == nil {
		t.Fatal("acknowledged unsaved recovery marker")
	}
	if _, err := call("turn/start", `{"thread_id":"agy:123","text":"must not run"}`); err == nil {
		t.Fatal("admitted turn with unsaved recovery marker")
	}
	if _, err := call("turn/steer", `{"thread_id":"agy:123","turn_id":"turn","text":"must not run"}`); err == nil {
		t.Fatal("admitted steer with unsaved recovery marker")
	}
	if _, err := os.Stat(filepath.Join(root, "captured-prompt.json")); !os.IsNotExist(err) {
		t.Fatalf("unexpected prompt: %v", err)
	}
	if err := os.Rename(away, state); err != nil {
		t.Fatal(err)
	}
	value, err := call("threads/options", `{"thread_id":"agy:123"}`)
	if err != nil || value.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("refresh: %v %v", value, err)
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	value, err = call("threads/options", `{"thread_id":"agy:123"}`)
	if err != nil || value.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("restart: %v %v", value, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "mode-attempts")); !os.IsNotExist(err) {
		t.Fatalf("restore sent despite unsaved recovery marker: %q %v", data, err)
	}
}

func TestReviewUncertainModeRefreshDoesNotMutate(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_REVIEW_BAD_MODE_ACK", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	call := func(method string, params map[string]string) (any, error) {
		raw, _ := json.Marshal(params)
		v, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
		return v, err
	}
	v, err := call("threads/start", map[string]string{"agent": "antigravity"})
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)
	if _, err = call("threads/options/set", map[string]string{"thread_id": id, "id": "mode", "value": "default"}); err != nil {
		t.Fatal(err)
	}
	if _, err = call("threads/options/set", map[string]string{"thread_id": id, "id": "mode", "value": "plan"}); err == nil {
		t.Fatal("malformed ACK accepted")
	}
	v, err = call("threads/options", map[string]string{"thread_id": id})
	if err != nil {
		t.Fatal(err)
	}
	log, _ := os.ReadFile(filepath.Join(root, "review-mode-log"))
	t.Logf("refresh=%v; SET log=%q", v, log)
	if string(log) != "default\nplan\n" {
		t.Fatalf("read-only refresh replayed a mutation: %q", log)
	}
	if v.(map[string]any)["mode_restore_required"] != true {
		t.Fatal("refresh cleared uncertainty without explicit offered-mode ACK")
	}
	r.Close()
	r = New(context.Background(), bin, root, state)
	v, err = call("threads/options", map[string]string{"thread_id": id})
	if err != nil || v.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("restart recovery: %v %v", v, err)
	}
	log, _ = os.ReadFile(filepath.Join(root, "review-mode-log"))
	if string(log) != "default\nplan\n" {
		t.Fatalf("restart replayed mutation: %q", log)
	}
	v, err = call("threads/options/set", map[string]string{"thread_id": id, "id": "mode", "value": "default"})
	if err != nil || v.(map[string]any)["mode_restore_required"] != false {
		t.Fatalf("same value recovery: %v %v", v, err)
	}
}

func TestModeSetRequiresDurableMarkerBeforeNativeMutation(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_REVIEW_BAD_MODE_ACK", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	v, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)
	invalid, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "unoffered"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: invalid}, nil); err == nil {
		t.Fatal("accepted unoffered mode")
	}
	if r.chats[id].ModeRestoreRequired {
		t.Fatal("invalid local request marked recovery")
	}
	away := state + "-away"
	if err := os.Rename(state, away); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if _, err := os.Stat(away); err == nil {
			_ = os.Rename(away, state)
		}
	}()
	params, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: params}, nil); err == nil {
		t.Fatal("accepted mutation without durable marker")
	}
	if _, err := os.Stat(filepath.Join(root, "review-mode-log")); !os.IsNotExist(err) {
		t.Fatalf("native mutation sent despite failed save: %v", err)
	}
}

func TestModeRestoreWritesMarkerBeforeAttemptAcrossRestart(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_REJECT_MODE", "1")
	root, bin, state := stage3RouterFixture(t)
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"plan"}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer func() { r.Close() }()
	cmd := bridge.Command{Method: "threads/options", Params: json.RawMessage(`{"thread_id":"agy:123"}`)}
	away := state + "-away"
	if err := os.Rename(state, away); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Handle(context.Background(), cmd, nil); err == nil {
		t.Fatal("accepted restore without a durable recovery marker")
	}
	r.Close()
	if err := os.Rename(away, state); err != nil {
		t.Fatal(err)
	}

	r = New(context.Background(), bin, root, state)
	got, _, err := r.Handle(context.Background(), cmd, nil)
	if err != nil || got.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("recovery after restart: %v, %v", got, err)
	}
	attempts, err := os.ReadFile(filepath.Join(root, "mode-attempts"))
	if err != nil || string(attempts) != "x" {
		t.Fatalf("expected only one attempt after disk repair: %q, %v", attempts, err)
	}
}

func TestModeRecoveryReplaysHistoryOnceAfterMalformedRestoreAck(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_REVIEW_BAD_MODE_ACK", "1")
	root, bin, state := stage3RouterFixture(t)
	data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"plan"}]`
	if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	got, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/read", Params: json.RawMessage(`{"thread_id":"agy:123","include_turns":true}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	msgs := got.(map[string]any)["messages"].([]message)
	if len(msgs) != 1 || msgs[0].Text != "restored" || len(msgs[0].Attachments) != 1 {
		t.Fatalf("recovery history: %+v", msgs)
	}
}

func TestModeSetRejectsAmbiguousAcknowledgement(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	t.Setenv("MODEX_MODE_DUPLICATE_ACK", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	created, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start", Params: json.RawMessage(`{"agent":"antigravity"}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := created.(map[string]any)["thread"].(map[string]any)["id"].(string)
	params, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: params}, nil); err == nil {
		t.Fatal("accepted contradictory mode selectors")
	}
	query, _ := json.Marshal(map[string]string{"thread_id": id})
	got, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options", Params: query}, nil)
	if err != nil || got.(map[string]any)["mode_restore_required"] != true {
		t.Fatalf("refresh after ambiguous ACK: %v, %v", got, err)
	}
}

func TestModeSaveFailureRequiresExplicitRecovery(t *testing.T) {
	for _, method := range []string{"threads/options/set", "threads/options"} {
		t.Run(method, func(t *testing.T) {
			t.Setenv("MODEX_ROUTER_MODES", "1")
			root, bin, state := stage3RouterFixture(t)
			t.Setenv("MODEX_MODE_FAIL_FINAL_SAVE", state)
			id := "agy:123"
			data := `[{"id":"agy:123","native_id":"native","workspace":` + quote(root) + `,"mode":"plan"}]`
			if method == "threads/options" {
				if err := os.WriteFile(filepath.Join(state, "antigravity-threads.json"), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			r := New(context.Background(), bin, root, state)
			defer r.Close()
			call := func(method string, params map[string]string) (any, error) {
				t.Helper()
				raw, _ := json.Marshal(params)
				value, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, nil)
				return value, err
			}
			params := map[string]string{"thread_id": id}
			wantSaved := "plan"
			if method == "threads/options/set" {
				created, err := call("threads/start", map[string]string{"agent": "antigravity"})
				if err != nil {
					t.Fatal(err)
				}
				id = created.(map[string]any)["thread"].(map[string]any)["id"].(string)
				if _, err := call(method, map[string]string{"thread_id": id, "id": "mode", "value": "default"}); err != nil {
					t.Fatal(err)
				}
				params = map[string]string{"thread_id": id, "id": "mode", "value": "plan"}
				wantSaved = "default"
			}
			if _, err := call(method, params); err == nil {
				t.Error("acknowledged mode despite failed final save")
			}
			if err := os.Rename(state+"-away", state); err != nil {
				t.Fatal(err)
			}
			got, err := call("threads/options", map[string]string{"thread_id": id})
			if err != nil || got.(map[string]any)["mode_restore_required"] != true {
				t.Fatalf("refresh cleared recovery without an explicit choice: %v, %v", got, err)
			}
			saved, err := os.ReadFile(filepath.Join(state, "antigravity-threads.json"))
			if err != nil {
				t.Fatal(err)
			}
			var records []record
			if err := json.Unmarshal(saved, &records); err != nil || len(records) != 1 || records[0].Mode != wantSaved || !records[0].ModeRestoreRequired {
				t.Fatalf("durable recovery after failed commit: %s, %v", saved, err)
			}
			if _, err := call("turn/start", map[string]string{"thread_id": id, "text": "must not run"}); err == nil {
				t.Fatal("admitted turn before explicit recovery")
			}
			got, err = call("threads/options/set", map[string]string{"thread_id": id, "id": "mode", "value": "default"})
			if err != nil || got.(map[string]any)["mode_restore_required"] != false {
				t.Fatalf("explicit recovery: %v, %v", got, err)
			}
		})
	}
}

func TestNativeLoginNormalizationRunsAfterSSHContextInsertion(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "0")
	r := New(context.Background(), "unused", t.TempDir(), t.TempDir())
	defer r.Close()
	r.SetSSHConnection("phone 100 host 22")
	r.mu.Lock()
	env := r.childEnvironment()
	r.mu.Unlock()
	for _, pair := range env {
		if strings.HasPrefix(pair, "SSH_CONNECTION=") {
			t.Fatal("forwarded context re-enabled file-only native authentication")
		}
	}
}

func TestReasoningAndTimersAndToolActivityLiveAndReplay(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	c := &chat{
		record: record{ID: "agy:live", Native: "native", Workspace: root},
		loaded: true,
		active: "turn-1",
	}
	now := time.Now().Add(-1500 * time.Millisecond)
	startedMs := now.UnixMilli()
	c.turnStartedAt = now
	c.messages = append(c.messages, message{ID: "user-turn-1", Role: "user", Text: "check files", Turn: "turn-1", Status: "inProgress", StartedAtMs: &startedMs})

	var events []string
	c.emit = func(method string, raw json.RawMessage) {
		events = append(events, method+":"+string(raw))
	}

	r.mu.Lock()
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", Kind: "agent_thought_chunk", Text: "**Reading**\nScanning"})
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", Kind: "agent_thought_chunk", Text: " workspace"})
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", ToolCallID: "read-1", Kind: "tool_call", Status: "in_progress", ToolName: "read_file", ToolKind: "read", ToolPath: "/work/hello.txt", ForeignTool: true})
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", ToolCallID: "read-1", Kind: "tool_call_update", Status: "completed", ToolName: "read_file", ToolKind: "read", ForeignTool: true})
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", ToolCallID: "web-1", Kind: "tool_call", Status: "in_progress", ToolName: "search_web", ToolKind: "search", ToolQuery: "golang 1.24", ForeignTool: true})
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", ToolCallID: "web-1", Kind: "tool_call_update", Status: "completed", ToolName: "search_web", ToolKind: "search", ForeignTool: true})
	r.updateLocked(c, acp.Update{SessionID: "native", TurnID: "turn-1", Kind: "agent_message_chunk", Text: "Done."})
	r.finishLocked(c, "turn-1", turnOutcome{status: "completed"})
	r.mu.Unlock()

	joined := strings.Join(events, "\n")
	for _, want := range []string{
		"item/reasoning/summaryPartAdded",
		"item/reasoning/summaryTextDelta",
		`"type":"reasoning"`,
		`"commandActions":[{"type":"read","name":"hello.txt","path":"/work/hello.txt"}]`,
		`"type":"webSearch"`,
		`"query":"golang 1.24"`,
		`"durationMs":`,
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in events:\n%s", want, joined)
		}
	}
	if len(c.messages) != 5 || c.messages[0].DurationMs == nil || *c.messages[0].DurationMs < 1000 {
		t.Fatalf("unexpected user message duration/state: %+v", c.messages)
	}
	if c.messages[1].Role != "reasoning" || c.messages[1].Text != "**Reading**\nScanning workspace" || c.messages[1].Status != "completed" {
		t.Fatalf("unexpected reasoning message: %+v", c.messages[1])
	}
	if c.messages[2].Role != "command" || c.messages[3].Role != "web" || c.messages[4].Role != "assistant" {
		t.Fatalf("unexpected timeline roles: %+v", c.messages)
	}

	// Replay path preserves reasoning, read, and web messages.
	replay := &chat{record: record{ID: "agy:replay", Native: "native", Workspace: root}, loading: true}
	r.mu.Lock()
	r.updateLocked(replay, acp.Update{SessionID: "native", Kind: "user_message_chunk", Text: "check"})
	r.updateLocked(replay, acp.Update{SessionID: "native", Kind: "agent_thought_chunk", Text: "Thinking..."})
	r.updateLocked(replay, acp.Update{SessionID: "native", ToolCallID: "r1", Kind: "tool_call", Status: "completed", ToolName: "list_dir", ToolKind: "search", ToolPath: "/work", ForeignTool: true})
	r.updateLocked(replay, acp.Update{SessionID: "native", ToolCallID: "w1", Kind: "tool_call", Status: "completed", ToolName: "read_url_content", ToolKind: "fetch", ToolURL: "https://example.com", ForeignTool: true})
	r.updateLocked(replay, acp.Update{SessionID: "native", Kind: "agent_message_chunk", Text: "Done"})
	r.mu.Unlock()
	if len(replay.messages) != 5 || replay.messages[1].Role != "reasoning" || replay.messages[2].Activity.CommandActions[0].Type != "listFiles" || replay.messages[3].Role != "web" {
		t.Fatalf("unexpected replay messages: %+v", replay.messages)
	}
}

func TestSteerWithAttachmentsSendsNativeBlocks(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	call := func(method string, p map[string]any, emit func(string, json.RawMessage)) (any, error) {
		raw, _ := json.Marshal(p)
		v, _, err := r.Handle(context.Background(), bridge.Command{Method: method, Params: raw}, emit)
		return v, err
	}
	start, err := call("threads/start", map[string]any{"agent": "antigravity"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := start.(map[string]any)["thread"].(map[string]any)["id"].(string)
	firstDelta := make(chan struct{}, 1)
	completed := make(chan struct{}, 1)
	emit := func(method string, raw json.RawMessage) {
		if method == "item/agentMessage/delta" && strings.Contains(string(raw), "before") {
			select {
			case firstDelta <- struct{}{}:
			default:
			}
		}
		if method == "turn/completed" {
			select {
			case completed <- struct{}{}:
			default:
			}
		}
	}
	turn, err := call("turn/start", map[string]any{"thread_id": id, "text": "wait"}, emit)
	if err != nil {
		t.Fatal(err)
	}
	turnID := turn.(map[string]any)["turn"].(map[string]any)["id"].(string)
	select {
	case <-firstDelta:
	case <-time.After(3 * time.Second):
		t.Fatal("missing initial delta")
	}

	note := filepath.Join(root, "steer-note.txt")
	if err := os.WriteFile(note, []byte("steer body"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := call("turn/steer", map[string]any{
		"thread_id":   id,
		"turn_id":     turnID,
		"text":        "follow",
		"attachments": []map[string]string{{"path": note, "kind": "file"}},
	}, emit)
	if err != nil || got.(map[string]any)["turnId"] != turnID {
		t.Fatalf("steer with attachment failed: %v %v", got, err)
	}
	if _, err := call("turn/interrupt", map[string]any{"thread_id": id, "turn_id": turnID}, emit); err != nil {
		t.Fatal(err)
	}
	select {
	case <-completed:
	case <-time.After(3 * time.Second):
		t.Fatal("missing completion")
	}
	captured, err := os.ReadFile(filepath.Join(root, "captured-prompt.json"))
	if err != nil || !strings.Contains(string(captured), `"steer body"`) {
		t.Fatalf("steer attachments were not sent cleanly: %s (%v)", captured, err)
	}
}

func TestThreadsReadEmptySerializesEmptyMessagesArray(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	started, handled, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: json.RawMessage(`{"agent":"antigravity"}`),
	}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/start: handled=%v err=%v", handled, err)
	}
	id := started.(map[string]any)["thread"].(map[string]any)["id"].(string)
	for _, params := range []string{
		`{"thread_id":` + quote(id) + `,"include_turns":true}`,
		`{"thread_id":` + quote(id) + `,"include_turns":true,"limit":20}`,
	} {
		res, handled, err := r.Handle(context.Background(), bridge.Command{
			Method: "threads/read",
			Params: json.RawMessage(params),
		}, nil)
		if !handled || err != nil {
			t.Fatalf("threads/read(%s): handled=%v err=%v", params, handled, err)
		}
		raw, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), `"messages":[]`) || strings.Contains(string(raw), `"messages":null`) {
			t.Fatalf("threads/read(%s) serialized invalid empty messages: %s", params, raw)
		}
	}
}

func TestRouterExternalTranscriptReloadsOnlyWhenIdle(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	brain := t.TempDir()
	nativeID := "44444444-4444-4444-8444-444444444444"
	otherNativeID := "55555555-5555-4555-8555-555555555555"

	pagesFile := filepath.Join(t.TempDir(), "pages.json")
	pages, err := json.Marshal(map[string]acp.Page{
		"": {Sessions: []acp.Session{
			{ID: nativeID, CWD: root, Title: "External Sync"},
			{ID: otherNativeID, CWD: root, Title: "Sibling Chat"},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pagesFile, pages, 0600); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(t.TempDir(), "rpc.log")
	textFile := filepath.Join(t.TempDir(), "load-text.txt")
	if err := os.WriteFile(textFile, []byte("initial-history"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MODEX_ROUTER_DISCOVERY_PAGES", pagesFile)
	t.Setenv("MODEX_ROUTER_DISCOVERY_LOG", logFile)
	t.Setenv("MODEX_ROUTER_LOAD_TEXT_FILE", textFile)

	transcriptFile := writeTranscriptFixture(t, brain, nativeID, []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","content":"initial"}`,
	})
	initialTime := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(transcriptFile, initialTime, initialTime); err != nil {
		t.Fatal(err)
	}

	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetBrainDirs(brain)
	chatA := &chat{record: record{ID: "agy:sync-a", Native: nativeID, Workspace: root}}
	chatB := &chat{record: record{ID: "agy:sync-b", Native: otherNativeID, Workspace: root}}
	r.chats[chatA.ID] = chatA
	r.chats[chatB.ID] = chatB

	readMessages := func(threadID string) []message {
		t.Helper()
		res, handled, err := r.Handle(context.Background(), bridge.Command{
			Method: "threads/read",
			Params: json.RawMessage(`{"thread_id":` + quote(threadID) + `,"include_turns":true}`),
		}, nil)
		if !handled || err != nil {
			t.Fatalf("threads/read(%s): handled=%v err=%v", threadID, handled, err)
		}
		return res.(map[string]any)["messages"].([]message)
	}
	rpcCount := func(method string) int {
		t.Helper()
		data, err := os.ReadFile(logFile)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), method+"\n")
	}

	// 1. Initial load and unchanged re-read reuse warm client.
	msgs := readMessages(chatA.ID)
	if len(msgs) != 1 || msgs[0].Text != "initial-history" {
		t.Fatalf("initial messages = %+v", msgs)
	}
	if got := rpcCount("initialize"); got != 1 {
		t.Fatalf("initial initialize count = %d, want 1", got)
	}
	msgs = readMessages(chatA.ID)
	if len(msgs) != 1 || msgs[0].Text != "initial-history" {
		t.Fatalf("unchanged re-read messages = %+v", msgs)
	}
	if got := rpcCount("initialize"); got != 1 || rpcCount("session/load") != 1 {
		t.Fatalf("unchanged transcript recycled warm client: init=%d load=%d", got, rpcCount("session/load"))
	}

	// 2. Post-turn flush within 2s of Modex turn completion does NOT falsely recycle.
	turnDone := make(chan struct{})
	emit := func(method string, _ json.RawMessage) {
		if method == "turn/completed" {
			close(turnDone)
		}
	}
	if _, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "turn/start",
		Params: json.RawMessage(`{"thread_id":` + quote(chatA.ID) + `,"text":"fast"}`),
	}, emit); err != nil {
		t.Fatal(err)
	}
	select {
	case <-turnDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Modex turn completion")
	}
	if err := os.WriteFile(textFile, []byte("should-not-reload-yet"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcriptFile, []byte(`{"step_index":0,"content":"modex-flush"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	flushTime := time.Now().Add(500 * time.Millisecond)
	if err := os.Chtimes(transcriptFile, flushTime, flushTime); err != nil {
		t.Fatal(err)
	}
	_ = readMessages(chatA.ID)
	if got := rpcCount("initialize"); got != 1 {
		t.Fatalf("post-turn disk flush within 2s recycled client: init=%d, want 1", got)
	}

	// 3. External modification (> lastModexTurnEnd + 2s) while idle recycles and reloads once.
	if err := os.WriteFile(textFile, []byte("external-cli-update"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcriptFile, []byte(`{"step_index":0,"content":"modex-flush"}`+"\n"+`{"step_index":1,"content":"external-cli-update"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	extTime := time.Now().Add(5 * time.Second)
	if err := os.Chtimes(transcriptFile, extTime, extTime); err != nil {
		t.Fatal(err)
	}
	msgs = readMessages(chatA.ID)
	if len(msgs) != 1 || msgs[0].Text != "external-cli-update" {
		t.Fatalf("reloaded messages = %+v, want external-cli-update", msgs)
	}
	if got := rpcCount("initialize"); got != 2 || rpcCount("session/load") != 2 {
		t.Fatalf("external change did not recycle cleanly: init=%d load=%d", got, rpcCount("session/load"))
	}
	// Next read without further change must NOT recycle again.
	msgs = readMessages(chatA.ID)
	if len(msgs) != 1 || msgs[0].Text != "external-cli-update" {
		t.Fatalf("second read after reload = %+v", msgs)
	}
	if got := rpcCount("initialize"); got != 2 || rpcCount("session/load") != 2 {
		t.Fatalf("subsequent read recycled again: init=%d load=%d", got, rpcCount("session/load"))
	}

	// 4. Another active chat in the same workspace prevents retiring the shared client.
	r.mu.Lock()
	chatB.active = "busy-turn"
	sharedClient := r.clients[root]
	r.mu.Unlock()

	if err := os.WriteFile(textFile, []byte("external-while-busy"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcriptFile, []byte(`{"step_index":0,"content":"modex-flush"}`+"\n"+`{"step_index":1,"content":"external-cli-update"}`+"\n"+`{"step_index":2,"content":"external-while-busy"}`+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	busyExtTime := time.Now().Add(10 * time.Second)
	if err := os.Chtimes(transcriptFile, busyExtTime, busyExtTime); err != nil {
		t.Fatal(err)
	}
	msgs = readMessages(chatA.ID)
	if len(msgs) != 1 || msgs[0].Text != "external-cli-update" {
		t.Fatalf("expected stale warm history while sibling active, got %+v", msgs)
	}
	r.mu.Lock()
	stillSame := r.clients[root] == sharedClient
	chatB.active = ""
	r.mu.Unlock()
	if !stillSame || rpcCount("initialize") != 2 {
		t.Fatalf("retired shared workspace client while sibling chat was active: same=%v init=%d", stillSame, rpcCount("initialize"))
	}

	// Once sibling finishes, the pending external modification reloads on the next read.
	msgs = readMessages(chatA.ID)
	if len(msgs) != 1 || msgs[0].Text != "external-while-busy" {
		t.Fatalf("expected reload once workspace became idle, got %+v", msgs)
	}
	if got := rpcCount("initialize"); got != 3 || rpcCount("session/load") != 3 {
		t.Fatalf("expected single recycle after workspace became idle: init=%d load=%d", got, rpcCount("session/load"))
	}
}

func TestReadinessCachesPositiveAndNotNegative(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root := canonicalTestDir(t)
	state := t.TempDir()
	probeLog := filepath.Join(t.TempDir(), "probes")
	readyFlag := filepath.Join(t.TempDir(), "ready")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "agy")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = models ]; then\n" +
		"  printf 'x\\n' >> " + strconv.Quote(probeLog) + "\n" +
		"  if [ ! -f " + strconv.Quote(readyFlag) + " ]; then\n" +
		"    printf 'Please sign in\\n' >&2\n" +
		"    exit 1\n" +
		"  fi\n" +
		"  printf 'gemini-4-neon\\tGemini 4 Neon\\n'\n" +
		"  exit 0\n" +
		"fi\n" +
		"MODEX_ROUTER_FIXTURE=1 exec " + strconv.Quote(exe) + " -test.run=^TestRouterACPFixture$\n"
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	probeCount := func() int {
		data, err := os.ReadFile(probeLog)
		if err != nil {
			return 0
		}
		return strings.Count(string(data), "x\n")
	}

	r := New(context.Background(), bin, root, state)
	defer r.Close()
	r.SetReadinessCacheTTL(5 * time.Minute)

	// Negative readiness must NOT be cached.
	for i := 1; i <= 2; i++ {
		entry := r.Readiness(context.Background(), root)
		if entry["ready"] != false {
			t.Fatalf("negative probe %d unexpectedly ready: %v", i, entry)
		}
		if got := probeCount(); got != i {
			t.Fatalf("negative probe %d count=%d want %d", i, got, i)
		}
	}

	// Positive readiness IS cached and returns a fresh copy.
	if err := os.WriteFile(readyFlag, []byte("ok"), 0600); err != nil {
		t.Fatal(err)
	}
	first := r.Readiness(context.Background(), root)
	if first["ready"] != true || probeCount() != 3 {
		t.Fatalf("first positive readiness=%v probes=%d", first, probeCount())
	}
	first["ready"] = false
	first["capabilities"].([]string)[0] = "mutated"

	second := r.Readiness(context.Background(), root)
	if second["ready"] != true || second["capabilities"].([]string)[0] != "session_lifecycle" {
		t.Fatalf("cached entry mutated or invalid: %v", second)
	}
	if got := probeCount(); got != 3 {
		t.Fatalf("second positive call re-probed: count=%d want 3", got)
	}

	// Changing child environment invalidates the envKey match.
	t.Setenv("AGY_CLI_FORCE_FILE_TOKEN_STORAGE", "1")
	r.SetSSHConnection("1.2.3.4 1 2 3")
	third := r.Readiness(context.Background(), root)
	if third["ready"] != true || probeCount() != 4 {
		t.Fatalf("env change readiness=%v probes=%d want 4", third, probeCount())
	}

	// WarmReadiness populates the cache asynchronously for the default workspace.
	warmRouter := New(context.Background(), bin, root, t.TempDir())
	defer warmRouter.Close()
	warmRouter.SetReadinessCacheTTL(5 * time.Minute)
	warmRouter.WarmReadiness()
	deadline := time.Now().Add(5 * time.Second)
	for probeCount() < 5 {
		if time.Now().After(deadline) {
			t.Fatalf("WarmReadiness did not run; probes=%d", probeCount())
		}
		time.Sleep(10 * time.Millisecond)
	}
	warmed := warmRouter.Readiness(context.Background(), root)
	if warmed["ready"] != true || probeCount() != 5 {
		t.Fatalf("warmed readiness=%v probes=%d want 5", warmed, probeCount())
	}
}

func TestActiveTurnElapsedMsAndStableHistoryRevisionAcrossLongTurn(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()

	startParams, _ := json.Marshal(map[string]any{"agent": "antigravity", "workspace": root})
	startedRes, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/start", Params: startParams}, nil)
	if !handled || err != nil {
		t.Fatalf("threads/start failed: handled=%v err=%v", handled, err)
	}
	chatID := startedRes.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Populate an active turn with >10 messages so the initial user prompt falls off page 1 (limit=10),
	// plus an interleaved empty-turn activity entry after the user prompt.
	started := time.Now().Add(-12 * time.Second)
	startedMs := started.UnixMilli()
	r.mu.Lock()
	c := r.chats[chatID]
	c.active = "turn-long"
	c.turnStartedAt = started
	c.messages = []message{
		{ID: "user-turn-long", Role: "user", Text: "run deep audit", Turn: "turn-long", Status: "inProgress", StartedAtMs: &startedMs},
		{ID: "act-other", Role: "agent_activity", Turn: ""},
	}
	for i := 0; i < 12; i++ {
		c.messages = append(c.messages, message{
			ID: fmt.Sprintf("cmd-%d", i), Role: "command", Turn: "turn-long", Command: "check", Status: "completed",
		})
	}
	r.mu.Unlock()

	readPage := func(limit int) map[string]any {
		params, _ := json.Marshal(map[string]any{"thread_id": chatID, "workspace": root, "include_turns": true, "limit": limit})
		raw, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: params}, nil)
		if !handled || err != nil {
			t.Fatalf("threads/read(limit=%d) failed: handled=%v err=%v", limit, handled, err)
		}
		return raw.(map[string]any)
	}

	page1a := readPage(10)
	time.Sleep(15 * time.Millisecond)
	page1b := readPage(10)

	if page1a["history_revision"] != page1b["history_revision"] {
		t.Fatalf("history_revision churned while active: %v != %v", page1a["history_revision"], page1b["history_revision"])
	}
	// Execution phase transitions must invalidate history_revision even when messages are unchanged.
	r.SetExecutionCoordinator(execution.NewCoordinator())
	r.coordinator.Start(chatID, "antigravity", "turn-long", time.UnixMilli(startedMs))
	r.coordinator.SetPendingDecisions(chatID, 1)
	pageWaiting := readPage(10)
	if pageWaiting["history_revision"] == page1a["history_revision"] {
		t.Fatalf("history_revision did not change when phase shifted to waiting_decision: %v", pageWaiting["history_revision"])
	}
	r.coordinator.SetPendingDecisions(chatID, 0)
	pageBack := readPage(10)
	if pageBack["history_revision"] != page1a["history_revision"] {
		t.Fatalf("history_revision did not match working revision after returning to working: %v != %v", pageBack["history_revision"], page1a["history_revision"])
	}
	elapsed, ok := page1a["active_turn_elapsed_ms"].(int64)
	if !ok || elapsed < 11000 {
		t.Fatalf("expected top-level active_turn_elapsed_ms >= 11000 on >10-item page, got %#v", page1a["active_turn_elapsed_ms"])
	}

	// Full read confirms ElapsedMs was still stamped onto user-turn-long despite interleaved empty-turn item.
	full := readPage(50)
	msgs := full["messages"].([]message)
	if msgs[0].ID != "user-turn-long" || msgs[0].ElapsedMs == nil || *msgs[0].ElapsedMs < 11000 {
		t.Fatalf("expected user message ElapsedMs >= 11000 despite interleaved item, got %+v", msgs[0])
	}

	// Completing the turn with an interleaved empty-turn trailing item must still stamp status & DurationMs on user-turn-long.
	r.mu.Lock()
	c.messages = append(c.messages, message{ID: "act-tail", Role: "agent_activity", Turn: ""})
	r.finishLocked(c, "turn-long", turnOutcome{status: "completed"})
	r.mu.Unlock()
	if c.messages[0].Status != "completed" || c.messages[0].DurationMs == nil || *c.messages[0].DurationMs < 11000 {
		t.Fatalf("finishLocked skipped user message due to trailing empty-turn item: %+v", c.messages[0])
	}
}

func TestRouterMidTurnAllowsModelAndThoughtLevelButBlocksMode(t *testing.T) {
	t.Setenv("MODEX_ROUTER_MODES", "1")
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	v, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: json.RawMessage(`{"agent":"antigravity"}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Mark chat active to simulate an in-flight turn.
	r.mu.Lock()
	r.chats[id].active = "turn-busy"
	r.mu.Unlock()

	// mode MUST stay blocked while busy.
	modeParams, _ := json.Marshal(map[string]string{"thread_id": id, "id": "mode", "value": "plan"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: modeParams}, nil); err == nil || !strings.Contains(err.Error(), "unavailable for changing options") {
		t.Fatalf("expected mode change to be blocked while busy, got err=%v", err)
	}

	// model and thought_level MUST pass through while busy.
	modelParams, _ := json.Marshal(map[string]string{"thread_id": id, "id": "model", "value": "fixture-alt"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: modelParams}, nil); err != nil {
		t.Fatalf("expected mid-turn model change to succeed, got err=%v", err)
	}
	thoughtParams, _ := json.Marshal(map[string]string{"thread_id": id, "id": "thought_level", "value": "low"})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/options/set", Params: thoughtParams}, nil); err != nil {
		t.Fatalf("expected mid-turn thought_level change to succeed, got err=%v", err)
	}
}

func TestRouterConcurrentLoadCoalescesWaiters(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	v, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: json.RawMessage(`{"agent":"antigravity"}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Simulate an in-flight load on chat id by holding c.loading + loadWait,
	// then complete it while a concurrent r.load caller is waiting.
	r.mu.Lock()
	c := r.chats[id]
	lw := &loadWait{done: make(chan struct{})}
	c.loading = true
	c.loadWait = lw
	r.mu.Unlock()

	errCh := make(chan error, 1)
	go func() {
		_, err := r.load(context.Background(), c)
		errCh <- err
	}()
	time.Sleep(30 * time.Millisecond)
	r.mu.Lock()
	c.loading = false
	c.loadWait = nil
	c.loaded = true
	close(lw.done)
	r.mu.Unlock()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("concurrent load waiter failed instead of coalescing: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("concurrent load waiter hung")
	}
}

func TestRouterThreadsReadReturnsPromptAnchorForLongTurnAndSupportsDirectJump(t *testing.T) {
	root, bin, state := stage3RouterFixture(t)
	r := New(context.Background(), bin, root, state)
	defer r.Close()
	v, _, err := r.Handle(context.Background(), bridge.Command{
		Method: "threads/start",
		Params: json.RawMessage(`{"agent":"antigravity"}`),
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	id := v.(map[string]any)["thread"].(map[string]any)["id"].(string)

	// Build a 2-turn transcript where Turn 2 has 25 tool/assistant items so page 0 (limit=10) has no user prompt.
	msgs := make([]message, 0, 30)
	msgs = append(msgs,
		message{ID: "u0", Role: "user", Text: "First question"},
		message{ID: "a1", Role: "assistant", Text: "First answer"},
		message{ID: "c2", Role: "command", Text: "ls"},
		message{ID: "a3", Role: "assistant", Text: "Done 1"},
		message{ID: "u4", Role: "user", Text: "Fix the relay bug\nwith long trace"},
	)
	for i := 5; i < 30; i++ {
		msgs = append(msgs, message{ID: fmt.Sprintf("step-%d", i), Role: "command", Text: fmt.Sprintf("cmd %d", i)})
	}
	r.mu.Lock()
	r.chats[id].messages = msgs
	r.chats[id].loaded = true
	r.mu.Unlock()

	readPage := func(cursor string) map[string]any {
		req := map[string]any{"thread_id": id, "workspace": root, "include_turns": true, "limit": 10}
		if cursor != "" {
			req["cursor"] = cursor
		}
		rawParams, _ := json.Marshal(req)
		res, handled, err := r.Handle(context.Background(), bridge.Command{Method: "threads/read", Params: rawParams}, nil)
		if !handled || err != nil {
			t.Fatalf("threads/read(cursor=%q) failed: handled=%v err=%v", cursor, handled, err)
		}
		return res.(map[string]any)
	}

	// 1. Page 0 returns msgs[20:30] and prompt_anchor pointing to u4 (cursor="14").
	page0 := readPage("")
	anchor0, ok := page0["prompt_anchor"].(map[string]any)
	if !ok {
		t.Fatalf("expected prompt_anchor on long-turn page 0, got %#v", page0["prompt_anchor"])
	}
	if anchor0["id"] != "u4" || anchor0["cursor"] != "14" || anchor0["preview"] != "Fix the relay bug with long trace" {
		t.Fatalf("unexpected page 0 prompt_anchor: %#v", anchor0)
	}

	// 2. One-hop O(1) jump using cursor="14" lands directly with u4 at index 0 and chains prompt_anchor to u0!
	jumped := readPage(anchor0["cursor"].(string))
	jumpedMsgs := jumped["messages"].([]message)
	if len(jumpedMsgs) != 10 || jumpedMsgs[0].ID != "u4" || jumpedMsgs[1].ID != "step-5" {
		t.Fatalf("jumped page did not start at u4: len=%d first=%+v", len(jumpedMsgs), jumpedMsgs[:2])
	}
	if jumped["next_cursor"] != "4" {
		t.Fatalf("expected next_cursor='4' on jumped page, got %#v", jumped["next_cursor"])
	}
	anchor1, ok := jumped["prompt_anchor"].(map[string]any)
	if !ok || anchor1["id"] != "u0" || anchor1["cursor"] != "10" {
		t.Fatalf("expected chained prompt_anchor to u0 (cursor=10), got %#v", jumped["prompt_anchor"])
	}

	// 3. Second hop lands at u0 (index 0) with nil next_cursor and no older prompt_anchor.
	firstPage := readPage(anchor1["cursor"].(string))
	firstMsgs := firstPage["messages"].([]message)
	if len(firstMsgs) != 10 || firstMsgs[0].ID != "u0" {
		t.Fatalf("second hop did not land at u0: first=%+v", firstMsgs[0])
	}
	if firstPage["next_cursor"] != nil || firstPage["prompt_anchor"] != nil {
		t.Fatalf("expected no older cursor/anchor at start of transcript: next=%v anchor=%v", firstPage["next_cursor"], firstPage["prompt_anchor"])
	}
}

func TestRouterHasAnyPendingDecision(t *testing.T) {
	var nilRouter *Router
	if nilRouter.HasAnyPendingDecision() {
		t.Fatal("expected nil router HasAnyPendingDecision=false")
	}
	r := New(context.Background(), "missing-agy", t.TempDir(), t.TempDir())
	defer r.Close()
	if r.HasAnyPendingDecision() {
		t.Fatal("expected fresh router HasAnyPendingDecision=false")
	}
	r.mu.Lock()
	r.pending["d1"] = pending{thread: "agy:1"}
	r.mu.Unlock()
	if !r.HasAnyPendingDecision() {
		t.Fatal("expected HasAnyPendingDecision=true with unresolved pending entry")
	}
}

func TestThreadsFilteredSortsByRecencyAndTranscriptMtime(t *testing.T) {
	root := t.TempDir()
	brain := filepath.Join(root, "brain")
	r := &Router{
		workspace:   root,
		brainDirs:   []string{brain},
		chats:       map[string]*chat{},
		clients:     map[string]*acp.Client{},
		pending:     map[string]pending{},
		lastModels:  nil,
		registration: make(chan struct{}, 1),
	}

	// Thread 1 has older explicit UpdatedAt.
	r.chats["agy:a-older"] = &chat{record: record{ID: "agy:a-older", Workspace: root, UpdatedAt: 1700000001000}}
	// Thread 2 has zero UpdatedAt, resolved from external transcript file mtime (newest).
	extNative := "11111111-1111-1111-1111-111111111111"
	transcriptFile := writeTranscriptFixture(t, brain, extNative, []string{`{"step_index":0,"content":"hello"}`})
	newestTime := time.UnixMilli(1700000099000)
	if err := os.Chtimes(transcriptFile, newestTime, newestTime); err != nil {
		t.Fatal(err)
	}
	r.chats["agy:b-ext"] = &chat{record: record{ID: "agy:b-ext", Native: extNative, Workspace: root}}
	// Thread 3 & 4 tie on UpdatedAt and break deterministically by ID.
	r.chats["agy:z-tie"] = &chat{record: record{ID: "agy:z-tie", Workspace: root, UpdatedAt: 1700000050000}}
	r.chats["agy:m-tie"] = &chat{record: record{ID: "agy:m-tie", Workspace: root, UpdatedAt: 1700000050000}}

	got := r.ThreadsFiltered(false)
	wantOrder := []string{"agy:b-ext", "agy:m-tie", "agy:z-tie", "agy:a-older"}
	if len(got) != len(wantOrder) {
		t.Fatalf("len=%d want %d (%+v)", len(got), len(wantOrder), got)
	}
	for i, wantID := range wantOrder {
		if got[i]["id"] != wantID {
			t.Fatalf("idx %d got %v want %s (full=%+v)", i, got[i]["id"], wantID, got)
		}
		if _, ok := got[i]["updated_at_ms"]; !ok {
			t.Fatalf("expected updated_at_ms on %s, got %+v", wantID, got[i])
		}
	}
	if got[0]["updated_at_ms"] != int64(1700000099000) || got[0]["updated_at"] != int64(1700000099) {
		t.Fatalf("unexpected transcript timestamp normalization: %+v", got[0])
	}
}

func TestRouterClientInitOutsideMuAndBoundedTrackingMaps(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell fixture requires POSIX /bin/sh")
	}
	root, bin, state := stage3RouterFixture(t)
	t.Setenv("MODEX_PRE_INIT_UPDATE", "1")
	r := New(context.Background(), bin, root, state)
	defer r.Close()

	// Seed a chat before client() returns so a pre-init update would have mutated c.usage if nil == nil bypassed guard.
	r.mu.Lock()
	r.chats["agy:pre"] = &chat{record: record{ID: "agy:pre", Native: "native", Workspace: root}}
	r.subagents = map[string]subagentRef{"agy-sub:s1": {ID: "agy-sub:s1", ParentID: "agy:pre"}}
	r.markPlanHandledLocked("agy:pre\x00t1\x00i1")
	r.mu.Unlock()

	clientDone := make(chan error, 1)
	go func() {
		_, err := r.client(root)
		clientDone <- err
	}()
	// HasAnyPendingDecision acquires r.mu and must not stall behind acp.StartWithChatHandlers during initialize.
	time.Sleep(15 * time.Millisecond)
	muFree := make(chan struct{})
	go func() {
		_ = r.HasAnyPendingDecision()
		close(muFree)
	}()
	select {
	case <-muFree:
	case <-time.After(100 * time.Millisecond):
		t.Fatal("HasAnyPendingDecision stalled on r.mu while Router.client initialized")
	}
	if err := <-clientDone; err != nil {
		t.Fatalf("Router.client with pre-init update failed: %v", err)
	}

	r.mu.Lock()
	if r.chats["agy:pre"].usage != nil {
		r.mu.Unlock()
		t.Fatalf("pre-init session/update mutated chat usage via nil client bypass: %+v", r.chats["agy:pre"].usage)
	}
	r.mu.Unlock()

	// threads/delete must prune child subagents and handledPlans entries for deleted chat.
	delParams, _ := json.Marshal(map[string]any{"thread_id": "agy:pre", "confirm": true})
	if _, _, err := r.Handle(context.Background(), bridge.Command{Method: "threads/delete", Params: delParams}, nil); err != nil {
		t.Fatalf("threads/delete: %v", err)
	}
	r.mu.Lock()
	_, hasSub := r.subagents["agy-sub:s1"]
	hasPlan := r.handledPlans["agy:pre\x00t1\x00i1"]
	r.mu.Unlock()
	if hasSub || hasPlan {
		t.Fatalf("expected subagents (%v) and handledPlans (%v) pruned on threads/delete", hasSub, hasPlan)
	}

	// readinessEnvKey must ignore ephemeral SSH_CONNECTION source ports across reconnects.
	k1 := readinessEnvKey([]string{"HOME=/home/u", "SSH_CONNECTION=10.0.0.2 51001 10.0.0.1 22", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1"})
	k2 := readinessEnvKey([]string{"HOME=/home/u", "SSH_CONNECTION=10.0.0.2 51002 10.0.0.1 22", "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1"})
	if k1 != k2 {
		t.Fatalf("expected identical readinessEnvKey across SSH source ports, got %q != %q", k1, k2)
	}
}
