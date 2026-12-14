package acp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"
)

func testACPAbsPath(elem ...string) string {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return filepath.Join(append([]string{root}, elem...)...)
}

func TestACPChild(t *testing.T) {
	if os.Getenv("MODEX_ACP_FIXTURE") != "1" {
		return
	}
	cwd, _ := os.Getwd()
	scanner := bufio.NewScanner(os.Stdin)
	send := json.NewEncoder(os.Stdout)
	var pending json.RawMessage
	var permissionMode string
	for scanner.Scan() {
		var request struct {
			Version string          `json:"jsonrpc"`
			ID      json.RawMessage `json:"id"`
			Method  string          `json:"method"`
			Params  struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
				Prompt    []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Data     string `json:"data"`
					MimeType string `json:"mimeType"`
					Resource *struct {
						URI      string `json:"uri"`
						MimeType string `json:"mimeType"`
						Text     string `json:"text"`
						Blob     string `json:"blob"`
					} `json:"resource"`
				} `json:"prompt"`
				Meta struct {
					JetBrains struct {
						Air struct {
							Fork struct {
								MessageID string `json:"messageId"`
							} `json:"fork"`
						} `json:"air"`
					} `json:"jetbrains"`
				} `json:"_meta"`
			} `json:"params"`
			Result struct {
				Outcome struct{ Outcome, OptionID string } `json:"outcome"`
			} `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &request) != nil || request.Version != "2.0" {
			os.Exit(2)
		}
		reply := func(id json.RawMessage, result any) {
			_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "result": result})
		}
		update := func(id, kind, text string) {
			_ = send.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": id, "update": map[string]any{"sessionUpdate": kind, "content": map[string]string{"type": "text", "text": text}},
			}})
		}
		switch request.Method {
		case "initialize":
			if os.Getenv("MODEX_ACP_1530") == "1" {
				reply(request.ID, json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.30"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"audio":true,"embeddedContext":true},"sessionCapabilities":{"list":{},"resume":{},"fork":{},"close":{}},"_meta":{"antigravity":{"autoReview":true,"turnUsage":true}}}}`))
				continue
			}
			if os.Getenv("MODEX_ACP_RESUME_FALLBACK") == "1" {
				reply(request.ID, json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.17"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},"sessionCapabilities":{"list":{},"resume":{}}}}`))
				continue
			}
			reply(request.ID, json.RawMessage(`{"protocolVersion":1,"agentInfo":{"name":"Antigravity ACP Server","version":"1.5.17"},"agentCapabilities":{"loadSession":true,"promptCapabilities":{"image":true,"embeddedContext":true},"sessionCapabilities":{"list":{}}}}`))
		case "session/list":
			if path := os.Getenv("MODEX_ACP_LIST_PAGE"); path != "" {
				page, err := os.ReadFile(path)
				if err != nil {
					os.Exit(21)
				}
				reply(request.ID, json.RawMessage(page))
				continue
			}
			savedCWD := cwd
			if alias := os.Getenv("MODEX_ACP_WORKSPACE_ALIAS"); alias != "" {
				savedCWD = alias
			}
			sessions := []map[string]string{
				{"sessionId": "saved", "cwd": savedCWD, "title": "Saved"},
				{"sessionId": "outside", "cwd": cwd + "-other"},
			}
			if os.Getenv("MODEX_ACP_RESUME_FALLBACK") == "1" || os.Getenv("MODEX_ACP_NO_RESUME_CAP") == "1" {
				sessions = append(sessions,
					map[string]string{"sessionId": "ide-only", "cwd": cwd, "title": "IDE Session"},
					map[string]string{"sessionId": "missing", "cwd": cwd, "title": "Missing Session"},
				)
			}
			reply(request.ID, map[string]any{"sessions": sessions, "nextCursor": "another-page"})
		case "session/load":
			if request.Params.SessionID == "ide-only" || request.Params.SessionID == "missing" {
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32002, "message": "Session not found: " + request.Params.SessionID}})
				continue
			}
			if request.Params.SessionID != "saved" {
				os.Exit(3)
			}
			update("saved", "user_message_chunk", "previous prompt")
			reply(request.ID, json.RawMessage(`{"configOptions":[{"id":"thought_level","category":"thought_level","name":"Thinking","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"}]}]}`))
		case "session/resume":
			if os.Getenv("MODEX_ACP_NO_RESUME_CAP") == "1" {
				os.Exit(9)
			}
			if request.Params.SessionID == "ide-only" {
				reply(request.ID, json.RawMessage(`{"sessionId":"ide-only","configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"gemini-4-neon","options":[{"value":"gemini-4-neon","name":"Gemini 4 Neon"}]}]}`))
				continue
			}
			_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32002, "message": "Session not found: " + request.Params.SessionID}})
		case "session/new":
			if os.Getenv("MODEX_ACP_COMMANDS") != "" {
				for _, id := range []string{"foreign", "fresh"} {
					_ = send.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": id, "update": map[string]any{"sessionUpdate": "available_commands_update", "availableCommands": []map[string]string{{"name": "plan", "description": "Plan first"}}}}})
				}
			}
			if os.Getenv("MODEX_ACP_COMMANDS") == "reject" {
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32000, "message": "fixture rejected"}})
				continue
			}
			if os.Getenv("MODEX_ACP_MODE_CONFLICT") == "1" {
				reply(request.ID, json.RawMessage(`{"sessionId":"fresh","configOptions":[{"id":"mode","type":"select","currentValue":"default","options":[{"value":"default","name":"Default"},{"value":"plan","name":"Plan"},{"value":"auto","name":"Auto"}]}]}`))
				continue
			}
			reply(request.ID, json.RawMessage(`{"sessionId":"fresh","configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"a","options":[{"group":"g","name":"Group","options":[{"value":"a","name":"A"},{"value":"b","name":"B"}]}]},{"id":"thought_level","category":"thought_level","name":"Thinking","type":"select","currentValue":"low","options":[{"value":"low","name":"Low"}]}]}`))
			if os.Getenv("MODEX_ACP_STALLED_INPUT") == "1" {
				time.Sleep(30 * time.Second)
				os.Exit(7)
			}
		case "session/fork":
			if msgID := request.Params.Meta.JetBrains.Air.Fork.MessageID; msgID == "bad-step" {
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32602, "message": "fork point message is not a message of this agent"}})
				continue
			}
			forkID := "forked-1"
			if msgID := request.Params.Meta.JetBrains.Air.Fork.MessageID; msgID != "" {
				forkID = "forked-" + msgID
			}
			reply(request.ID, json.RawMessage(`{"sessionId":"`+forkID+`","configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"a","options":[{"value":"a","name":"A"}]}]}`))
		case "session/close":
			reply(request.ID, map[string]any{})
		case "session/set_config_option":
			if os.Getenv("MODEX_ACP_MODE_CONFLICT") == "1" {
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fresh","update":{"sessionUpdate":"current_mode_update","currentModeId":"auto"}}}`))
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fresh","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"mode","type":"select","currentValue":"plan","options":[{"value":"default","name":"Default"},{"value":"plan","name":"Plan"},{"value":"auto","name":"Auto"}]}]}}}`))
				reply(request.ID, json.RawMessage(`{"configOptions":[{"id":"mode","type":"select","currentValue":"plan","options":[{"value":"default","name":"Default"},{"value":"plan","name":"Plan"},{"value":"auto","name":"Auto"}]}]}`))
				continue
			}
			if result := os.Getenv("MODEX_ACP_SET_RESPONSE"); result != "" {
				reply(request.ID, json.RawMessage(result))
				continue
			}
			if os.Getenv("MODEX_ACP_SET_UNCERTAIN") == "1" {
				_, _ = os.Stdout.WriteString(strings.Repeat("x", 16*1024*1024+1) + "\n")
				continue
			}
			if request.Params.SessionID != "fresh" || request.Params.ConfigID != "model" || request.Params.Value != "b" {
				os.Exit(8)
			}
			if os.Getenv("MODEX_ACP_CONFLICT") == "1" {
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fresh","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"a","options":[{"value":"a","name":"A"}]}]}}}`))
			}
			reply(request.ID, json.RawMessage(`{"configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"b","options":[{"value":"b","name":"B"}]},{"id":"thought_level","category":"thought_level","name":"Thinking","type":"select","currentValue":"high","options":[{"value":"high","name":"High"}]}]}`))
		case "session/prompt":
			switch request.Params.Prompt[0].Text {
			case "tools":
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fresh","update":{"sessionUpdate":"tool_call","name":"invoke_subagent","toolCallId":"call-1","status":"in_progress","rawInput":{"Role":"reviewer","Prompt":"SECRET","Model":"SECRET"}}}}`))
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fresh","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"completed","rawOutput":"SECRET"}}}`))
				reply(request.ID, map[string]string{"stopReason": "end_turn"})
			case "auth":
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32000, "message": "private extra provider detail"}})
			case "config-update":
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"fresh","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","category":"model","name":"Model","type":"select","currentValue":"b","options":[{"value":"b","name":"B"}]}]}}}`))
				reply(request.ID, map[string]string{"stopReason": "end_turn"})
			case "cancel", "cancel-late":
				permissionMode = request.Params.Prompt[0].Text
				pending = request.ID
				update("outside", "agent_message_chunk", "must not escape")
				update("fresh", "agent_message_chunk", "partial")
			case "permission", "permission-select", "permission-deny", "permission-cancel", "permission-ambiguous":
				pending = request.ID
				permissionMode = request.Params.Prompt[0].Text
				if permissionMode == "permission-ambiguous" {
					_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","id":"permission-1","method":"session/request_permission","params":{"sessionId":"fresh","options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"other","kind":"allow_once"},{"optionId":"same","kind":"reject_once"},{"optionId":"same","kind":"allow_always"}]}}`))
				} else {
					_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","id":"permission-1","method":"session/request_permission","params":{"sessionId":"fresh","toolCall":{"title":"Run command"},"options":[{"optionId":"allow","kind":"allow_once"},{"optionId":"deny","kind":"reject_once"},{"optionId":"always","kind":"allow_always"}]}}`))
				}
			case "steer-handover-1", "steer-handover-2", "steer-handover-3":
				update("fresh", "agent_message_chunk", request.Params.Prompt[0].Text)
				if pending != nil {
					if os.Getenv("MODEX_ACP_1530") == "1" {
						reply(pending, map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": 100, "outputTokens": 10, "totalTokens": 110}})
					} else {
						reply(pending, map[string]string{"stopReason": "end_turn"})
					}
				}
				pending = request.ID
			case "steer-handover-finish":
				update("fresh", "agent_message_chunk", "finished")
				if pending != nil {
					if os.Getenv("MODEX_ACP_1530") == "1" {
						reply(pending, map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": 100, "outputTokens": 10, "totalTokens": 110}})
					} else {
						reply(pending, map[string]string{"stopReason": "end_turn"})
					}
					pending = nil
				}
				if os.Getenv("MODEX_ACP_1530") == "1" {
					reply(request.ID, map[string]any{"stopReason": "end_turn", "usage": map[string]int{"inputTokens": 50, "outputTokens": 5, "totalTokens": 55}})
				} else {
					reply(request.ID, map[string]string{"stopReason": "end_turn"})
				}
			case "turn-usage":
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
					"sessionId": request.Params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"messageId":     "step-1",
						"content":       map[string]string{"type": "text", "text": "with usage"},
					},
				}})
				reply(request.ID, map[string]any{
					"stopReason": "end_turn",
					"usage": map[string]int64{
						"inputTokens":       1200,
						"outputTokens":      45,
						"cachedReadTokens":  100,
						"cachedWriteTokens": 0,
						"thoughtTokens":     30,
						"totalTokens":       1275,
					},
				})
			case "audio-prompt":
				if len(request.Params.Prompt) != 3 || request.Params.Prompt[1].Type != "audio" || request.Params.Prompt[2].Resource == nil || request.Params.Prompt[2].Resource.Blob == "" {
					os.Exit(11)
				}
				reply(request.ID, map[string]string{"stopReason": "end_turn"})
			case "steer-handover-fail":
				if pending != nil {
					reply(pending, map[string]string{"stopReason": "end_turn"})
					pending = nil
				}
				_ = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "error": map[string]any{"code": -32001, "message": "steer rejected"}})
			case "steer-hold":
				// Intentionally leave previous pending and this request open until Cancel.
				go func(id json.RawMessage) {
					// Never replies until process closes or cancel triggers.
					<-make(chan struct{})
					_ = id
				}(request.ID)
			case "uncertain":
				_, _ = os.Stdout.WriteString(strings.Repeat("x", 16*1024*1024+1) + "\n")
			default:
				update("fresh", "agent_message_chunk", "pong")
				reply(request.ID, map[string]string{"stopReason": "end_turn"})
			}
		case "session/cancel":
			if request.Params.SessionID != "fresh" || pending == nil {
				os.Exit(4)
			}
			if permissionMode == "cancel-late" {
				_ = send.Encode(json.RawMessage(`{"jsonrpc":"2.0","id":"permission-1","method":"session/request_permission","params":{"sessionId":"fresh","options":[{"optionId":"allow","kind":"allow_once"}]}}`))
				reply(pending, map[string]string{"stopReason": "cancelled"})
			} else {
				reply(pending, map[string]string{"stopReason": "cancelled"})
				pending = nil
			}
		case "":
			if ((permissionMode == "permission" || permissionMode == "cancel-late") && request.Result.Outcome.Outcome != "cancelled") || (permissionMode == "permission-select" && (request.Result.Outcome.Outcome != "selected" || request.Result.Outcome.OptionID != "allow")) || (permissionMode == "permission-deny" && (request.Result.Outcome.Outcome != "selected" || request.Result.Outcome.OptionID != "deny")) || ((permissionMode == "permission-cancel" || permissionMode == "permission-ambiguous") && request.Result.Outcome.Outcome != "cancelled") || string(request.ID) != `"permission-1"` || pending == nil {
				os.Exit(5)
			}
			if permissionMode != "cancel-late" {
				reply(pending, map[string]string{"stopReason": "end_turn"})
			}
			pending = nil
		default:
			os.Exit(6)
		}
	}
	os.Exit(0)
}

func TestLiveAntigravitySessionDiscovery(t *testing.T) {
	binary := os.Getenv("MODEX_TEST_AGY")
	if binary == "" {
		t.Skip("set MODEX_TEST_AGY to the Antigravity CLI executable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	if err := os.Mkdir(workspace, 0700); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "XDG_CONFIG_HOME=" + filepath.Join(root, "config")}
	args := []string{"acp", "--disable-telemetry", "--log-file", filepath.Join(root, "acp.log")}
	client, err := startWithHandlers(ctx, binary, args, workspace, env, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	page, err := client.List(ctx, "")
	if err != nil || len(page.Sessions) != 0 {
		t.Fatalf("isolated workspace list: count=%d err=%v", len(page.Sessions), err)
	}
	id, err := client.NewSession(ctx)
	if errors.Is(err, ErrAuthenticationRequired) {
		t.Log("the installed CLI requires sign-in for session creation")
		return
	}
	if err != nil || id == "" {
		t.Fatalf("native session creation failed: %v", err)
	}
	t.Log("native session creation succeeded")
}

func TestAntigravityPromptDeadlineInterruptsBlockedWrite(t *testing.T) {
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_STALLED_INPUT=1")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := client.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	deadline, cancelPrompt := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancelPrompt()
	result := make(chan error, 1)
	go func() {
		_, err := client.Prompt(deadline, id, "stalled", strings.Repeat("x", 1024*1024))
		result <- err
	}()
	select {
	case err := <-result:
		if err == nil {
			t.Fatal("stalled prompt returned success")
		}
	case <-time.After(time.Second):
		t.Fatal("prompt did not return after the deadline while stdin was blocked")
	}
}

func TestGlobalListDoesNotAuthorizeLoadAndScopedListAcceptsAlias(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	root := t.TempDir()
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("workspace symlinks are unavailable: %v", err)
	}
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_WORKSPACE_ALIAS="+alias)
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, root, env, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	page, err := client.ListAll(ctx, "")
	if err != nil || len(page.Sessions) != 2 || page.Sessions[1].ID != "outside" || page.NextCursor != "another-page" {
		t.Fatalf("global session page: %+v %v", page, err)
	}
	for _, id := range []string{"saved", "outside"} {
		if err := client.Load(ctx, id); err == nil {
			t.Fatalf("metadata enumeration authorized loading %s", id)
		}
	}
	page, err = client.List(ctx, "")
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != "saved" || page.Sessions[0].CWD != client.cwd {
		t.Fatalf("workspace session page: %+v %v", page, err)
	}
	if err := client.Load(ctx, "saved"); err != nil {
		t.Fatalf("workspace alias prevented opening session: %v", err)
	}
	if err := client.Load(ctx, "outside"); err == nil {
		t.Fatal("scoped listing authorized a foreign session")
	}
}

type cancelDuringSessionScan struct {
	context.Context
	cancel context.CancelFunc
	checks atomic.Int32
}

func (c *cancelDuringSessionScan) Err() error {
	if c.checks.Add(1) == 100 {
		c.cancel()
	}
	return c.Context.Err()
}

func TestSessionListBoundsMalformedRowsAndKeepsValidMetadata(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	root := t.TempDir()
	file := filepath.Join(root, "page.json")
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_LIST_PAGE="+file)
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, root, env, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	valid := fmt.Sprintf(`{"sessionId":"saved","cwd":%q}`, client.cwd)
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(`{"sessions":[`+body+`],"nextCursor":"next"}`), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(strings.Repeat(`0,`, 999) + valid + `,{"sessionId":13},null`)
	if page, err := client.ListAll(ctx, ""); err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != "saved" || page.NextCursor != "next" {
		t.Fatalf("malformed rows discarded valid metadata: %+v, %v", page, err)
	}
	write(strings.Repeat(`0,`, 100_000) + valid)
	if page, err := client.ListAll(ctx, ""); err == nil || len(page.Sessions) != 0 {
		t.Errorf("metadata listing accepted an over-budget page: %+v, %v", page, err)
	}
	write(strings.Repeat(`0,`, 999) + valid)
	scanCtx, stop := context.WithCancel(ctx)
	defer stop()
	if page, err := client.ListAll(&cancelDuringSessionScan{Context: scanCtx, cancel: stop}, ""); !errors.Is(err, context.Canceled) || len(page.Sessions) != 0 {
		t.Fatalf("page scan did not observe cancellation: %+v, %v", page, err)
	}
}

func TestAntigravitySessionLifecycle(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	events := make(chan Update, 8)
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1")
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, func(update Update) {
		events <- update
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if client.Info().Version != "1.5.17" || !client.Info().ListSessions || !client.Info().LoadSession || !client.Info().Image || !client.Info().EmbeddedContext {
		t.Fatalf("handshake: %+v", client.Info())
	}
	page, err := client.List(ctx, "")
	if err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != "saved" || page.NextCursor != "another-page" {
		t.Fatalf("session page: %+v %v", page, err)
	}
	if err := client.Load(ctx, "outside"); err == nil {
		t.Fatal("loaded an out-of-workspace session")
	}
	if err := client.Load(ctx, "saved"); err != nil {
		t.Fatal(err)
	}
	checkUpdate := func(id, turn, kind, text string) {
		t.Helper()
		select {
		case event := <-events:
			if event.SessionID != id || event.TurnID != turn || event.Kind != kind || event.Text != text {
				t.Fatalf("unexpected update: %+v", event)
			}
		case <-ctx.Done():
			t.Fatal("missing ACP update")
		}
	}
	checkUpdate("saved", "", "user_message_chunk", "previous prompt")
	id, err := client.NewSession(ctx)
	if err != nil || id != "fresh" {
		t.Fatalf("new session: %s %v", id, err)
	}
	if _, err := client.Prompt(ctx, id, "auth", "auth"); !errors.Is(err, ErrAuthenticationRequired) {
		t.Fatalf("authentication error: %v", err)
	}
	if stop, err := client.Prompt(ctx, id, "one", "ping"); err != nil || stop != "end_turn" {
		t.Fatalf("prompt: %s %v", stop, err)
	}
	checkUpdate(id, "one", "agent_message_chunk", "pong")

	type result struct {
		stop string
		err  error
	}
	completed := make(chan result, 1)
	go func() {
		stop, err := client.Prompt(ctx, id, "two", "cancel")
		completed <- result{stop, err}
	}()
	checkUpdate(id, "two", "agent_message_chunk", "partial")
	if _, err := client.Prompt(ctx, id, "duplicate", "ping"); err == nil {
		t.Fatal("overlapping prompt was accepted")
	}
	if err := client.Cancel(ctx, id, "one"); err == nil {
		t.Fatal("stale Stop was accepted")
	}
	if err := client.Cancel(ctx, id, "two"); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-completed:
		if got.err != nil || got.stop != "cancelled" {
			t.Fatalf("cancel: %+v", got)
		}
	case <-ctx.Done():
		t.Fatal("cancel did not finish")
	}
	if stop, err := client.Prompt(ctx, id, "three", "permission"); err != nil || stop != "end_turn" {
		t.Fatalf("permission fallback: %s %v", stop, err)
	}
	if _, err := client.Prompt(ctx, id, "four", "uncertain"); err == nil {
		t.Fatal("oversized frame should make turn outcome uncertain")
	}
	if _, err := client.Prompt(ctx, id, "five", "ping"); err == nil {
		t.Fatal("a new prompt used the ACP process with an uncertain active turn")
	}
}

func TestPermissionReplyIsOneShotAndUsesOfferedOption(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	requests := make(chan PermissionRequest, 1)
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1")
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, nil, func(p PermissionRequest) bool { requests <- p; return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := client.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	finished := make(chan error, 1)
	sent := make(chan struct{}, 1)
	go func() {
		_, _, err := client.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "permission-select"}}, func() { sent <- struct{}{} })
		finished <- err
	}()
	select {
	case <-sent:
	case <-ctx.Done():
		t.Fatal("prompt not sent")
	}
	var p PermissionRequest
	select {
	case p = <-requests:
	case <-ctx.Done():
		t.Fatal("permission missing")
	}
	if p.ID == "" || p.SessionID != id || p.TurnID != "turn" || p.Title != "Run command" || p.AllowOption != "allow" || p.DenyOption != "deny" {
		t.Fatalf("permission: %+v", p)
	}
	if err := client.ReplyPermission(ctx, p.ID, "always"); err == nil {
		t.Fatal("accepted unsafe option")
	}
	if err := client.ReplyPermission(ctx, p.ID, "allow"); err != nil {
		t.Fatal(err)
	}
	if err := client.ReplyPermission(ctx, p.ID, "allow"); err == nil {
		t.Fatal("accepted duplicate response")
	}
	if err := <-finished; err != nil {
		t.Fatal(err)
	}
}

func TestPermissionDenyCancelAndExpiry(t *testing.T) {
	for _, tc := range []struct {
		prompt, option string
		cancelTurn     bool
	}{{"permission-deny", "deny", false}, {"permission-cancel", "", false}, {"permission-select", "allow", true}} {
		t.Run(tc.prompt+tc.option, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			requests := make(chan PermissionRequest, 1)
			env := append(os.Environ(), "MODEX_ACP_FIXTURE=1")
			client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, nil, func(p PermissionRequest) bool { requests <- p; return true }, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			id, err := client.NewSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { _, err := client.Prompt(ctx, id, "turn", tc.prompt); done <- err }()
			var p PermissionRequest
			select {
			case p = <-requests:
			case <-ctx.Done():
				t.Fatal("permission missing")
			}
			if tc.cancelTurn {
				if err := client.Cancel(ctx, id, "turn"); err != nil {
					t.Fatal(err)
				}
				if err := client.ReplyPermission(ctx, p.ID, tc.option); err == nil {
					t.Fatal("accepted expired decision")
				}
			} else if err := client.ReplyPermission(ctx, p.ID, tc.option); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if err := client.ReplyPermission(ctx, p.ID, tc.option); err == nil {
				t.Fatal("accepted stale decision")
			}
		})
	}
}

func TestPermissionAmbiguousOptionsAreUnavailable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	requests := make(chan PermissionRequest, 1)
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1")
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, nil, func(p PermissionRequest) bool { requests <- p; return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := client.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := client.Prompt(ctx, id, "turn", "permission-ambiguous"); done <- err }()
	var p PermissionRequest
	select {
	case p = <-requests:
	case <-ctx.Done():
		t.Fatal("permission missing")
	}
	if p.AllowOption != "" || p.DenyOption != "" {
		t.Fatalf("ambiguous options exposed: %+v", p)
	}
	if err := client.ReplyPermission(ctx, p.ID, "allow"); err == nil {
		t.Fatal("ambiguous option accepted")
	}
	if err := client.ReplyPermission(ctx, p.ID, ""); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPermissionCallbackDoesNotHoldClientLock(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	requests := make(chan PermissionRequest, 1)
	release := make(chan struct{})
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1")
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, nil, func(p PermissionRequest) bool { requests <- p; <-release; return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := client.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := client.Prompt(ctx, id, "turn", "permission-select"); done <- err }()
	var p PermissionRequest
	select {
	case p = <-requests:
	case <-ctx.Done():
		t.Fatal("permission missing")
	}
	cancelled := make(chan error, 1)
	go func() { cancelled <- client.Cancel(ctx, id, "turn") }()
	select {
	case err := <-cancelled:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("cancel blocked by permission callback")
	}
	if err := client.ReplyPermission(ctx, p.ID, p.AllowOption); err == nil {
		t.Fatal("cancelled permission accepted")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestPermissionAfterStopIsCancelled(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	requests := make(chan PermissionRequest, 1)
	updates := make(chan Update, 2)
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1")
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, func(u Update) { updates <- u }, func(p PermissionRequest) bool { requests <- p; return true }, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := client.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := client.Prompt(ctx, id, "turn", "cancel-late"); done <- err }()
	select {
	case <-updates:
	case <-ctx.Done():
		t.Fatal("update missing")
	}
	if err := client.Cancel(ctx, id, "turn"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case p := <-requests:
		t.Fatalf("permission after stop exposed: %+v", p)
	default:
	}
}

func TestSessionOptionsAreScopedValidatedAndAcknowledged(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err = c.List(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if err = c.Load(ctx, "saved"); err != nil {
		t.Fatal(err)
	}
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	options := c.Options(id)
	if len(options) != 2 || options[0].CurrentValue != "a" || len(options[0].Values) != 2 {
		t.Fatalf("new options: %+v", options)
	}
	options[0].Values[0].Value = "mutated"
	if c.Options(id)[0].Values[0].Value != "a" {
		t.Fatal("options expose mutable state")
	}
	if err := c.SetOption(ctx, id, "model", "invalid"); err == nil {
		t.Fatal("accepted invalid option")
	}
	if err := c.SetOption(ctx, id, "model", "b"); err != nil {
		t.Fatal(err)
	}
	if got := c.Options(id); len(got) != 2 || got[0].CurrentValue != "b" || got[1].CurrentValue != "high" {
		t.Fatalf("acknowledged options: %+v", got)
	}
	if got := c.Options("saved"); len(got) != 1 || got[0].CurrentValue != "low" {
		t.Fatalf("load or session isolation: %+v", got)
	}
	if err := c.SetOption(ctx, id, "model", "a"); err == nil {
		t.Fatal("accepted stale option")
	}
}

func TestSubagentEventsKeepOnlySafeScalars(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	events := make(chan Update, 4)
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), func(u Update) { events <- u }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prompt(ctx, id, "turn", "tools"); err != nil {
		t.Fatal(err)
	}
	start, end := <-events, <-events
	if start.Kind != "tool_call" || start.ToolCallID != "call-1" || !start.Subagent || start.Role != "reviewer" || start.Status != "in_progress" || start.TurnID != "turn" {
		t.Fatalf("start: %+v", start)
	}
	if end.Kind != "tool_call_update" || end.ToolCallID != "call-1" || end.Subagent || end.Status != "completed" {
		t.Fatalf("end: %+v", end)
	}
	raw, _ := json.Marshal([]Update{start, end})
	if strings.Contains(string(raw), "SECRET") {
		t.Fatal("retained private tool data")
	}
}

func TestOptionUpdatesAndBusySession(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	events := make(chan Update, 4)
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), func(u Update) { events <- u }, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Prompt(ctx, id, "update", "config-update"); err != nil {
		t.Fatal(err)
	}
	if got := c.Options(id); len(got) != 1 || got[0].CurrentValue != "b" {
		t.Fatalf("notification: %+v", got)
	}
	if err := c.SetOption(ctx, id, "model", "a"); err == nil {
		t.Fatal("accepted invalidated value")
	}
	done := make(chan error, 1)
	go func() { _, err := c.Prompt(ctx, id, "busy", "cancel"); done <- err }()
	for event := range events {
		if event.TurnID == "busy" {
			break
		}
	}
	if err := c.SetOption(ctx, id, "model", "b"); err != nil {
		t.Fatalf("expected live model change during active prompt to succeed, got %v", err)
	}
	if err := c.SetOption(ctx, id, "mode", "plan"); err == nil {
		t.Fatal("accepted mode change during active prompt")
	}
	if err := c.Cancel(ctx, id, "busy"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestConflictingOptionUpdateRequiresReload(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_CONFLICT=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetOption(ctx, id, "model", "b"); err == nil {
		t.Fatal("conflicting notification accepted as confirmed")
	}
	if len(c.Options(id)) != 0 {
		t.Fatal("conflicting options remained available")
	}
}

func TestSessionLoadedDistinguishesRejectionFromUncertainExchange(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_SET_UNCERTAIN=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetOption(ctx, id, "model", "invalid"); err == nil || !c.SessionLoaded(id) {
		t.Fatal("local rejection should preserve loaded session")
	}
	if err := c.SetOption(ctx, id, "model", "b"); err == nil || c.SessionLoaded(id) {
		t.Fatal("uncertain exchange should invalidate session")
	}
}

func TestMalformedConfigurationAcknowledgementRequiresReload(t *testing.T) {
	for _, response := range []string{"null", "[]", `{"configOptions":[]}`} {
		t.Run(response, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_SET_RESPONSE="+response), nil, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()
			id, err := c.NewSession(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err := c.SetOption(ctx, id, "model", "b"); err == nil || c.SessionLoaded(id) || len(c.Options(id)) != 0 {
				t.Fatal("unacknowledged value left the session usable")
			}
		})
	}
}

func TestNativeReplyOverflowClosesClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	defer close(release)
	c.queueReply(func() { close(started); <-release })
	<-started
	for i := 0; i < 129; i++ {
		c.queueReply(func() {})
	}
	deadline := time.After(3 * time.Second)
	for c.SessionLoaded(id) {
		select {
		case <-deadline:
			t.Fatal("reply overflow left client usable")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestStalledNativeReplyClosesClient(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	defer close(release)
	go c.runReply(func() { <-release }, 10*time.Millisecond)
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		t.Fatal("stalled reply did not close client")
	}
	deadline := time.After(3 * time.Second)
	for c.SessionLoaded(id) {
		select {
		case <-deadline:
			t.Fatal("stalled reply left client usable")
		default:
			time.Sleep(time.Millisecond)
		}
	}
}

func TestSteerRejectsUntestedVersion(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan struct{})
	done := make(chan error, 1)
	go func() { _, _, e := c.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "cancel"}}, func() { close(sent) }); done <- e }()
	<-sent
	for _, unsupported := range []string{"1.5.16", "1.4.9", "0.9.0", "invalid", "1.5"} {
		c.info.Version = unsupported
		if err := c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "follow"}}, nil); err == nil {
			t.Fatalf("version %q accepted steering", unsupported)
		}
	}
	if err := c.Cancel(ctx, id, "turn"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSteerAccepts1517AndNewer(t *testing.T) {
	for _, v := range []string{"1.5.17", "1.5.19", "1.5.20-beta.1", "1.6.0", "2.0.0"} {
		if !supportsSteeringVersion(v) {
			t.Fatalf("expected steering support for %q", v)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.info.Version = "1.5.19"
	sent := make(chan struct{})
	done := make(chan error, 1)
	go func() { _, _, e := c.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "cancel"}}, func() { close(sent) }); done <- e }()
	<-sent
	if err := c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{
		{Type: "text", Text: "pong"},
		{Type: "image", Data: "YWJj", MimeType: "image/png", URI: "file:///tmp/x.png"},
	}, nil); err != nil {
		t.Fatalf("steer with attachment on 1.5.19: %v", err)
	}
	if err := c.Cancel(ctx, id, "turn"); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSteerAllowsMultipleSequentialFollowUpsDuringActiveTurn(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	c.info.Version = "1.5.19"
	sent := make(chan struct{})
	type promptOut struct {
		stop string
		err  error
	}
	promptDone := make(chan promptOut, 1)
	go func() {
		stop, _, e := c.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "cancel"}}, func() { close(sent) })
		promptDone <- promptOut{stop: stop, err: e}
	}()
	<-sent

	steerErrs := make([]chan error, 0, 3)
	for _, text := range []string{"steer-handover-1", "steer-handover-2", "steer-handover-3"} {
		steerSent := make(chan struct{})
		errCh := make(chan error, 1)
		steerErrs = append(steerErrs, errCh)
		go func(msg string) {
			errCh <- c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: msg}}, func() { close(steerSent) })
		}(text)
		select {
		case <-steerSent:
		case e := <-errCh:
			t.Fatalf("steer %q rejected before send: %v", text, e)
		case <-ctx.Done():
			t.Fatalf("timed out waiting for steer %q to send", text)
		}
	}
	if err := c.Cancel(ctx, id, "turn"); err != nil {
		t.Fatalf("cancel after multiple steers: %v", err)
	}
	for i, ch := range steerErrs {
		if e := <-ch; e != nil {
			t.Fatalf("steer %d returned error: %v", i+1, e)
		}
	}
	out := <-promptDone
	if out.err != nil || out.stop != "cancelled" {
		t.Fatalf("prompt outcome after multi-steer cancel: stop=%q err=%v", out.stop, out.err)
	}
}

func TestSteerHandoverNaturalCompletionErrorAndCap(t *testing.T) {
	t.Run("natural-end-turn", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		id, err := c.NewSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c.info.Version = "1.5.19"
		sent := make(chan struct{})
		type out struct {
			stop string
			err  error
		}
		promptDone := make(chan out, 1)
		go func() {
			s, _, e := c.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "cancel"}}, func() { close(sent) })
			promptDone <- out{stop: s, err: e}
		}()
		<-sent
		s1Sent := make(chan struct{})
		s1Err := make(chan error, 1)
		go func() { s1Err <- c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "steer-handover-1"}}, func() { close(s1Sent) }) }()
		<-s1Sent
		if err := c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "steer-handover-finish"}}, nil); err != nil {
			t.Fatalf("final steer failed: %v", err)
		}
		if err := <-s1Err; err != nil {
			t.Fatalf("first steer error: %v", err)
		}
		got := <-promptDone
		if got.err != nil || got.stop != "end_turn" {
			t.Fatalf("expected clean end_turn, got stop=%q err=%v", got.stop, got.err)
		}
	})

	t.Run("error-after-handover-fails-turn", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		id, err := c.NewSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c.info.Version = "1.5.19"
		sent := make(chan struct{})
		promptErr := make(chan error, 1)
		go func() {
			_, _, e := c.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "cancel"}}, func() { close(sent) })
			promptErr <- e
		}()
		<-sent
		s1Sent := make(chan struct{})
		s1Err := make(chan error, 1)
		go func() { s1Err <- c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "steer-handover-1"}}, func() { close(s1Sent) }) }()
		<-s1Sent
		if err := c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "steer-handover-fail"}}, nil); !errors.Is(err, ErrRequestRejected) {
			t.Fatalf("expected ErrRequestRejected from failing steer, got %v", err)
		}
		if err := <-s1Err; err != nil {
			t.Fatalf("first steer error: %v", err)
		}
		if err := <-promptErr; !errors.Is(err, ErrRequestRejected) {
			t.Fatalf("expected turn error ErrRequestRejected, got %v", err)
		}
	})

	t.Run("unresolved-cap-rejects-cleanly", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1"), nil, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		id, err := c.NewSession(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c.info.Version = "1.5.19"
		sent := make(chan struct{})
		promptDone := make(chan struct{})
		go func() {
			_, _, _ = c.PromptBlocksWithSentUsage(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "cancel"}}, func() { close(sent) })
			close(promptDone)
		}()
		<-sent
		for i := 1; i < maxActiveTurnPrompts; i++ {
			sSent := make(chan struct{})
			go func() { _ = c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "steer-hold"}}, func() { close(sSent) }) }()
			select {
			case <-sSent:
			case <-ctx.Done():
				t.Fatalf("timed out sending steer %d", i)
			}
		}
		if err := c.SteerBlocksWithSent(ctx, id, "turn", []PromptBlock{{Type: "text", Text: "steer-hold"}}, nil); err == nil {
			t.Fatal("expected rejection when active prompts reach maxActiveTurnPrompts")
		}
		c.Close()
		<-promptDone
	})
}

func TestSessionTitleUpdateForKnownIdleSession(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"known": {loaded: true}}}
	var updates []Update
	emit := func(u Update) { updates = append(updates, u) }
	c.handleUpdate(json.RawMessage(`{"sessionId":"known","update":{"sessionUpdate":"session_info_update","title":"  Native title  "}}`), emit)
	c.handleUpdate(json.RawMessage(`{"sessionId":"unknown","update":{"sessionUpdate":"session_info_update","title":"Other"}}`), emit)
	c.handleUpdate(json.RawMessage(`{"sessionId":"known","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"idle"}}}`), emit)
	if len(updates) != 1 || updates[0].Text != "  Native title  " {
		t.Fatalf("updates: %#v", updates)
	}
}

func TestUsageUpdatesValidateAndScopeNativeSamples(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"known": {loaded: true, options: []Option{{ID: "model", CurrentValue: "initial"}}}}}
	var updates []Update
	emit := func(u Update) { updates = append(updates, u) }
	for _, raw := range []string{
		`{"sessionId":"known","update":{"sessionUpdate":"usage_update","used":0,"size":1048576}}`,
		`{"sessionId":"known","update":{"sessionUpdate":"usage_update","used":15709,"size":1048576}}`,
		`{"sessionId":"other","update":{"sessionUpdate":"usage_update","used":1,"size":10}}`,
		`{"sessionId":"known","update":{"sessionUpdate":"usage_update","used":-1,"size":10}}`,
		`{"sessionId":"known","update":{"sessionUpdate":"usage_update","used":1,"size":0}}`,
		`{"sessionId":"known","update":{"sessionUpdate":"usage_update","used":1.5,"size":10}}`,
		`{"sessionId":"known","update":{"sessionUpdate":"usage_update","size":10}}`,
	} {
		c.handleUpdate(json.RawMessage(raw), emit)
	}
	if len(updates) != 2 || updates[0].Used != 0 || updates[1].Used != 15709 || updates[1].Size != 1048576 || updates[0].Model != "initial" {
		t.Fatalf("updates: %#v", updates)
	}
}

func TestCommandToolFramesDecodeArrayWithoutPrivateMetadata(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"s": {loading: true}}}
	var updates []Update
	for _, raw := range []string{
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"c","name":"run_command","kind":"execute","status":"in_progress","rawInput":{"CommandLine":"printf hello","secret":"PRIVATE"}}}`,
		`{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"c","status":"completed","rawOutput":{"output":"hello","exit_code":0,"secret":"PRIVATE"},"content":[{"type":"content","content":{"type":"text","text":"hello"}}]}}`,
	} {
		c.handleUpdate(json.RawMessage(raw), func(u Update) { updates = append(updates, u) })
	}
	if len(updates) != 2 {
		t.Fatalf("got %d updates, want both frames", len(updates))
	}
	b, _ := json.Marshal(updates)
	if strings.Contains(string(b), "PRIVATE") || !strings.Contains(string(b), "printf hello") || !strings.Contains(string(b), "hello") {
		t.Fatalf("decoded updates: %s", b)
	}
}

func TestCommandOutputBoundsAndForeignPayload(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"s": {loading: true}}}
	var got []Update
	emit := func(u Update) { got = append(got, u) }
	c.handleUpdate(json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"x","name":"other","kind":"read","rawOutput":{"output":"PRIVATE"}}}`), emit)
	raw, _ := json.Marshal(map[string]any{"sessionId": "s", "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c", "name": "run_command", "kind": "execute", "rawInput": map[string]any{"CommandLine": strings.Repeat("界", 2000)}, "rawOutput": map[string]any{"output": strings.Repeat("界", 30000)}}})
	c.handleUpdate(raw, emit)
	if len(got) != 2 || got[0].Output != "" || len(got[1].Command) > 4096 || len(got[1].Output) > 65536 || !utf8.ValidString(got[1].Command) || !utf8.ValidString(got[1].Output) || !strings.Contains(got[1].Output, "truncated") {
		t.Fatalf("updates: %#v", got)
	}
}

func TestCompletedDiffFramesAreDecoded(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"s": {loading: true}}}
	pathA := testACPAbsPath("tmp", "a")
	pathB := testACPAbsPath("tmp", "b")
	msgA, _ := json.Marshal(map[string]any{
		"sessionId": "s",
		"update": map[string]any{
			"sessionUpdate": "tool_call",
			"toolCallId":    "a",
			"status":        "completed",
			"content":       []any{map[string]any{"type": "diff", "path": pathA, "oldText": "old\n", "newText": "new\n"}},
		},
	})
	msgB, _ := json.Marshal(map[string]any{
		"sessionId": "s",
		"update": map[string]any{
			"sessionUpdate": "tool_call_update",
			"toolCallId":    "b",
			"status":        "completed",
			"content":       []any{map[string]any{"type": "diff", "path": pathB, "oldText": nil, "newText": "new"}},
		},
	})
	var updates []Update
	for _, raw := range [][]byte{msgA, msgB} {
		c.handleUpdate(raw, func(u Update) { updates = append(updates, u) })
	}
	if len(updates) != 2 || len(updates[0].Diffs) != 1 || updates[0].Diffs[0].Path != pathA || len(updates[1].Diffs) != 1 || updates[1].Diffs[0].Path != pathB {
		t.Fatalf("missing diffs: %+v", updates)
	}
}

func TestDiffRejectsInvalidContentAndNoncompleted(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"s": {loading: true}}}
	okPath := testACPAbsPath("ok")
	traversalPath := testACPAbsPath("a") + string(filepath.Separator) + ".." + string(filepath.Separator) + "secret"
	for _, tc := range []struct {
		status  string
		content any
	}{
		{"failed", []any{map[string]any{"type": "diff", "path": okPath, "oldText": "a", "newText": "b"}}},
		{"completed", []any{map[string]any{"type": "diff", "path": traversalPath, "oldText": "a", "newText": "b"}}},
		{"completed", []any{map[string]any{"type": "diff", "path": "relative", "oldText": nil, "newText": "b"}}},
		{"completed", []any{map[string]any{"type": "diff", "path": okPath, "oldText": nil, "newText": nil}}},
		{"completed", []any{map[string]any{"type": "diff", "path": okPath, "newText": "b"}}},
		{"completed", []any{map[string]any{"type": "diff", "path": okPath, "oldText": "a", "newText": "bad\u0000"}}},
	} {
		raw, _ := json.Marshal(map[string]any{
			"sessionId": "s",
			"update": map[string]any{
				"sessionUpdate": "tool_call_update",
				"toolCallId":    "x",
				"status":        tc.status,
				"content":       tc.content,
			},
		})
		c.handleUpdate(raw, func(u Update) {
			if len(u.Diffs) != 0 {
				t.Errorf("accepted %s: %+v", raw, u.Diffs)
			}
		})
	}
	huge, _ := json.Marshal(map[string]any{"sessionId": "s", "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "x", "status": "completed", "content": []any{map[string]any{"type": "diff", "path": okPath, "oldText": nil, "newText": strings.Repeat("x", 65537)}}}})
	c.handleUpdate(huge, func(u Update) {
		if len(u.Diffs) != 0 {
			t.Error("accepted oversized text")
		}
	})
}

func TestLoadFallsBackToResumeOnSessionNotFound(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	// 1. When resume capability is advertised, -32002 on session/load falls back to session/resume.
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_RESUME_FALLBACK=1")
	client, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	if !client.Info().ResumeSession {
		t.Fatal("expected ResumeSession capability to be negotiated")
	}
	if _, err := client.List(ctx, ""); err != nil {
		t.Fatalf("list: %v", err)
	}
	if err := client.Load(ctx, "ide-only"); err != nil {
		t.Fatalf("expected session/resume fallback to succeed for ide-only: %v", err)
	}
	if !client.SessionLoaded("ide-only") {
		t.Fatal("expected ide-only to be marked loaded after resume fallback")
	}
	opts := client.Options("ide-only")
	if len(opts) != 1 || opts[0].ID != "model" || opts[0].CurrentValue != "gemini-4-neon" {
		t.Fatalf("unexpected options after resume fallback: %+v", opts)
	}

	// 2. When both session/load and session/resume fail with -32002, Load still rejects.
	if err := client.Load(ctx, "missing"); !errors.Is(err, ErrRequestRejected) {
		t.Fatalf("expected ErrRequestRejected for missing session, got %v", err)
	}
	if client.SessionLoaded("missing") {
		t.Fatal("missing session must not be marked loaded")
	}

	// 3. When resume capability is NOT advertised, -32002 fails without calling session/resume.
	noResumeEnv := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_NO_RESUME_CAP=1")
	noResume, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), noResumeEnv, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer noResume.Close()
	if noResume.Info().ResumeSession {
		t.Fatal("expected ResumeSession=false when not advertised")
	}
	if _, err := noResume.List(ctx, ""); err != nil {
		t.Fatalf("list no-resume: %v", err)
	}
	if err := noResume.Load(ctx, "ide-only"); !errors.Is(err, ErrRequestRejected) {
		t.Fatalf("expected ErrRequestRejected without resume capability, got %v", err)
	}
}

func TestDiffAggregateLimitReportsOmissions(t *testing.T) {
	blocks := make([]any, 17)
	for i := range blocks {
		blocks[i] = map[string]any{"type": "diff", "path": testACPAbsPath(fmt.Sprintf("file%d", i)), "oldText": nil, "newText": "x"}
	}
	raw, _ := json.Marshal(map[string]any{"sessionId": "s", "update": map[string]any{"sessionUpdate": "tool_call", "toolCallId": "x", "status": "completed", "content": blocks}})
	c := &Client{sessions: map[string]*sessionState{"s": {loading: true}}}
	c.handleUpdate(raw, func(u Update) {
		b, _ := json.Marshal(u)
		if !strings.Contains(string(b), `"DiffsTruncated":true`) {
			t.Fatalf("missing truncation: %s", b)
		}
	})
}

func TestModeCatalogRequiresOfferedCurrentAndPreservesDescription(t *testing.T) {
	var result configResult
	if err := json.Unmarshal([]byte(`{"configOptions":[{"id":"mode","name":"Mode","type":"select","currentValue":"plan","options":[{"value":"default","name":"Default"},{"value":"plan","name":"Plan","description":"Review changes"}]}]}`), &result); err != nil {
		t.Fatal(err)
	}
	got := parseOptions(result.ConfigOptions)
	if len(got) != 1 || got[0].CurrentValue != "plan" || len(got[0].Values) != 2 {
		t.Fatalf("mode catalog = %+v", got)
	}
	data, _ := json.Marshal(got[0].Values[1])
	if !strings.Contains(string(data), "Review changes") {
		t.Fatalf("description missing: %s", data)
	}
	result.ConfigOptions[0].CurrentValue = "missing"
	if got := parseOptions(result.ConfigOptions); len(got) != 0 {
		t.Fatalf("accepted invalid current mode: %+v", got)
	}
}

func TestCurrentModeUpdatePublishesKnownSessionSnapshot(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"known": {loaded: true, options: []Option{{ID: "mode", CurrentValue: "default", Values: []OptionValue{{Value: "default"}, {Value: "plan"}}}}}}}
	var updates []Update
	c.handleUpdate(json.RawMessage(`{"sessionId":"known","update":{"sessionUpdate":"current_mode_update","currentModeId":"plan"}}`), func(u Update) { updates = append(updates, u) })
	got := c.Options("known")
	if len(got) != 1 || got[0].CurrentValue != "plan" || len(updates) != 1 || updates[0].Kind != "options_update" {
		t.Fatalf("mode update: %+v %+v", got, updates)
	}
}

func TestModeSetRejectsConflictingCurrentModeEvent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_MODE_CONFLICT=1"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	id, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.SetOption(ctx, id, "mode", "plan"); err == nil || c.SessionLoaded(id) {
		t.Fatalf("accepted conflicting mode update: %v", err)
	}
}

func TestToolCallMetadataExtractsReadAndWebWithoutLeakingOutput(t *testing.T) {
	c := &Client{sessions: map[string]*sessionState{"s": {loading: true}}}
	var got []Update
	emit := func(u Update) { got = append(got, u) }
	c.handleUpdate(json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"r1","name":"read_file","kind":"read","title":"File hello.txt","status":"completed","locations":[{"path":"/work/hello.txt"}],"rawInput":{"Path":"/work/hello.txt"},"rawOutput":"PRIVATE_CONTENT"}}`), emit)
	c.handleUpdate(json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"w1","name":"search_web","kind":"search","title":"\"go 1.24\" on Web","status":"completed","rawInput":{"query":"go 1.24"},"rawOutput":"PRIVATE_WEB"}}`), emit)
	c.handleUpdate(json.RawMessage(`{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"f1","name":"read_url_content","kind":"fetch","title":"Fetch page","status":"completed","rawInput":{"Url":"https://example.com/docs"},"rawOutput":"PRIVATE_FETCH"}}`), emit)
	if len(got) != 3 {
		t.Fatalf("got %d updates, want 3", len(got))
	}
	if got[0].ToolName != "read_file" || got[0].ToolKind != "read" || got[0].ToolPath != "/work/hello.txt" || got[0].Output != "" {
		t.Fatalf("unexpected read metadata: %+v", got[0])
	}
	if got[1].ToolName != "search_web" || got[1].ToolKind != "search" || got[1].ToolQuery != "go 1.24" || got[1].Output != "" {
		t.Fatalf("unexpected web metadata: %+v", got[1])
	}
	if got[2].ToolKind != "fetch" || got[2].ToolURL != "https://example.com/docs" || got[2].Output != "" {
		t.Fatalf("unexpected fetch metadata: %+v", got[2])
	}
}

func TestTierCapturedFromSessionMeta(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{
			name: "object tier (agy 1.5.19)",
			raw:  `{"_meta":{"antigravity":{"tier":{"name":"Google AI Ultra","id":"g1-ultra-lite-tier","upgradeUri":"https://antigravity.google/g1-upgrade"}}}}`,
			want: "Google AI Ultra",
		},
		{
			name: "object id fallback",
			raw:  `{"_meta":{"antigravity":{"tier":{"id":"g1-pro-tier"}}}}`,
			want: "g1-pro-tier",
		},
		{
			name: "string fallback",
			raw:  `{"_meta":{"antigravity":{"tier":"Google AI Ultra"}}}`,
			want: "Google AI Ultra",
		},
		{
			name: "unexpected non-fatal type",
			raw:  `{"_meta":{"antigravity":{"tier":123}}}`,
			want: "",
		},
	} {
		var res configResult
		if err := json.Unmarshal([]byte(tc.raw), &res); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := parseTier(res); got != tc.want {
			t.Fatalf("%s: tier = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestACP1530CapabilitiesForkCloseUsageAndMultimodal(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	var updates []Update
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_1530=1", "MODEX_ACP_COMMANDS=1")
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, func(u Update) {
		updates = append(updates, u)
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	info := c.Info()
	if !info.ForkSession || !info.CloseSession || !info.Audio || !info.AutoReview || !info.TurnUsage {
		t.Fatalf("missing 1.5.30 capabilities: %+v", info)
	}
	sid, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Prompt with turn usage + messageId update.
	stop, usage, err := c.PromptBlocksWithSentUsage(ctx, sid, "turn-1", []PromptBlock{{Type: "text", Text: "turn-usage"}}, nil)
	if err != nil || stop != "end_turn" || usage == nil || usage.TotalTokens != 1275 || usage.ThoughtTokens != 30 {
		t.Fatalf("unexpected usage result: stop=%q usage=%+v err=%v", stop, usage, err)
	}
	foundMsgID := false
	for _, u := range updates {
		if u.MessageID == "step-1" {
			foundMsgID = true
		}
	}
	if !foundMsgID {
		t.Fatalf("expected step-1 MessageID update, got %+v", updates)
	}
	// Multimodal audio + PDF blob resource JSON encoding omits empty text field.
	resBlock := PromptBlock{Type: "resource", Resource: &PromptResource{URI: "file:///tmp/doc.pdf", MimeType: "application/pdf", Blob: "JVBERi0="}}
	rawRes, _ := json.Marshal(resBlock)
	if strings.Contains(string(rawRes), `"text"`) || !strings.Contains(string(rawRes), `"blob":"JVBERi0="`) {
		t.Fatalf("unexpected resource json encoding: %s", rawRes)
	}
	stop, _, err = c.PromptBlocksWithSentUsage(ctx, sid, "turn-2", []PromptBlock{
		{Type: "text", Text: "audio-prompt"},
		{Type: "audio", Data: "AAAA", MimeType: "audio/mpeg"},
		resBlock,
	}, nil)
	if err != nil || stop != "end_turn" {
		t.Fatalf("multimodal prompt failed: stop=%q err=%v", stop, err)
	}
	// Native session/fork full + per-turn messageId + -32602 non-fatal error.
	forkedFull, err := c.Fork(ctx, sid, "")
	if err != nil || forkedFull != "forked-1" || !c.SessionLoaded(forkedFull) {
		t.Fatalf("full fork failed: id=%q err=%v", forkedFull, err)
	}
	if cmds, ok := c.Commands(forkedFull); !ok || len(cmds) != 1 || cmds[0].Name != "plan" {
		t.Fatalf("expected inherited commands on forked session, got ok=%v cmds=%+v", ok, cmds)
	}
	forkedTurn, err := c.Fork(ctx, sid, "step-2")
	if err != nil || forkedTurn != "forked-step-2" || !c.SessionLoaded(forkedTurn) {
		t.Fatalf("turn fork failed: id=%q err=%v", forkedTurn, err)
	}
	if _, err := c.Fork(ctx, sid, "bad-step"); !errors.Is(err, ErrRequestRejected) {
		t.Fatalf("expected ErrRequestRejected for bad messageId, got %v", err)
	}
	if !c.SessionLoaded(sid) {
		t.Fatal("client session unexpectedly lost after -32602 fork rejection")
	}
	if err := c.CloseSession(ctx, forkedFull); err != nil {
		t.Fatalf("close session failed: %v", err)
	}
	if c.SessionLoaded(forkedFull) {
		t.Fatal("closed session still reports loaded")
	}
	// Invalid audio/blob combinations fail client-side validation.
	if err := validatePromptBlocks(info, []PromptBlock{{Type: "audio", Data: "", MimeType: "audio/mpeg"}}); err == nil {
		t.Fatal("expected error for empty audio data")
	}
	if err := validatePromptBlocks(info, []PromptBlock{{Type: "resource", Resource: &PromptResource{URI: "file:///x", MimeType: "application/pdf", Text: "a", Blob: "b"}}}); err == nil {
		t.Fatal("expected error when both text and blob are set")
	}
}

func TestPromptUsageSumsAcrossSteersAndAudioReplayChunk(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	env := append(os.Environ(), "MODEX_ACP_FIXTURE=1", "MODEX_ACP_1530=1")
	var updates []Update
	c, err := startWithHandlers(ctx, os.Args[0], []string{"-test.run=^TestACPChild$"}, t.TempDir(), env, func(u Update) {
		updates = append(updates, u)
	}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.handleUpdate(json.RawMessage(`{"sessionId":"fresh","update":{"sessionUpdate":"user_message_chunk","content":{"type":"audio","uri":"file:///tmp/voice.mp3","mimeType":"audio/mpeg"}}}`), func(u Update) {
		updates = append(updates, u)
	})
	sid, err := c.NewSession(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sent := make(chan struct{})
	type outRes struct {
		stop  string
		usage *PromptUsage
		err   error
	}
	done := make(chan outRes, 1)
	go func() {
		stop, usage, err := c.PromptBlocksWithSentUsage(ctx, sid, "turn-steer", []PromptBlock{{Type: "text", Text: "steer-handover-1"}}, func() { close(sent) })
		done <- outRes{stop, usage, err}
	}()
	<-sent
	if err := c.SteerBlocksWithSent(ctx, sid, "turn-steer", []PromptBlock{{Type: "text", Text: "steer-handover-finish"}}, nil); err != nil {
		t.Fatalf("steer failed: %v", err)
	}
	res := <-done
	if res.err != nil || res.stop != "end_turn" || res.usage == nil || res.usage.TotalTokens != 165 || res.usage.InputTokens != 150 {
		t.Fatalf("unexpected summed steer usage: %+v", res)
	}
	if _, err := c.Fork(ctx, sid, "bad/scalar"); !errors.Is(err, ErrRequestRejected) {
		t.Fatalf("expected ErrRequestRejected for client-side invalid fork target, got %v", err)
	}
	if !c.SessionLoaded(sid) {
		t.Fatal("session lost loaded state after client-side fork rejection")
	}
	c.mu.Lock()
	if s := c.sessions[sid]; s != nil {
		s.closing = true
	}
	c.mu.Unlock()
	if err := c.Load(ctx, sid); !errors.Is(err, ErrRequestRejected) {
		t.Fatalf("expected Load on closing session to reject with ErrRequestRejected, got %v", err)
	}
	c.mu.Lock()
	if s := c.sessions[sid]; s != nil {
		s.closing = false
	}
	c.mu.Unlock()
}
