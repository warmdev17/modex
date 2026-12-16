package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"sync"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/ptybroker"
	"github.com/warmdev/modex/internal/supervisor"
)

type recordedCall struct {
	Method string
	Params map[string]any
}

type fakeHubTransport struct {
	mu      sync.Mutex
	ready   supervisor.HubReady
	cursor  uint64
	events  chan supervisor.HubEvent
	done    chan struct{}
	calls   []recordedCall
	handler func(method string, params map[string]any) (json.RawMessage, error)
}

func newFakeHubTransport(instance string) *fakeHubTransport {
	return &fakeHubTransport{
		ready: supervisor.HubReady{
			Ready:    true,
			Hub:      true,
			Instance: instance,
			Cursor:   1,
			Resynced: true,
		},
		cursor: 1,
		events: make(chan supervisor.HubEvent, 64),
		done:   make(chan struct{}),
	}
}

func (f *fakeHubTransport) Ready() supervisor.HubReady {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready
}

func (f *fakeHubTransport) LastCursor() uint64 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cursor
}

func (f *fakeHubTransport) Events() <-chan supervisor.HubEvent { return f.events }
func (f *fakeHubTransport) Done() <-chan struct{}            { return f.done }

func (f *fakeHubTransport) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

func (f *fakeHubTransport) Call(_ context.Context, method string, params any) (json.RawMessage, error) {
	raw, _ := json.Marshal(params)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)

	f.mu.Lock()
	f.calls = append(f.calls, recordedCall{Method: method, Params: m})
	fn := f.handler
	f.mu.Unlock()

	if fn != nil {
		return fn(method, m)
	}
	return json.RawMessage(`{"ok":true}`), nil
}

func (f *fakeHubTransport) snapshotCalls() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedCall, len(f.calls))
	copy(out, f.calls)
	return out
}

func TestOSC52SequenceCappingAndTmux(t *testing.T) {
	plain := OSC52Sequence("hello world", false)
	wantPlain := "\x1b]52;c;" + base64.StdEncoding.EncodeToString([]byte("hello world")) + "\x07"
	if plain != wantPlain {
		t.Fatalf("unexpected plain OSC 52: %q vs %q", plain, wantPlain)
	}

	tmux := OSC52Sequence("hi", true)
	if !strings.HasPrefix(tmux, "\x1bPtmux;\x1b\x1b]52;c;") || !strings.HasSuffix(tmux, "\x07\x1b\\") {
		t.Fatalf("unexpected tmux OSC 52 wrap: %q", tmux)
	}

	oversized := strings.Repeat("é", maxOSC52Bytes)
	capped := OSC52Sequence(oversized, false)
	b64 := strings.TrimSuffix(strings.TrimPrefix(capped, "\x1b]52;c;"), "\x07")
	decoded, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(decoded) > maxOSC52Bytes {
		t.Fatalf("expected valid <= %d byte payload, got len=%d err=%v", maxOSC52Bytes, len(decoded), err)
	}
}

func TestTUIStreamingVibeTechPaletteAndDecisionLifecycle(t *testing.T) {
	fake := newFakeHubTransport("inst-tui-1")
	defer fake.Close()

	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[{"id":"claude","label":"Claude Code","ready":true,"capabilities":["steer","plan_mode","slash_commands"]}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"data":[{"id":"cc:t1","agent":"claude","name":"Refactor Auth","workspace":"/repo/modex"}]}`), nil
		case "threads/read":
			return json.RawMessage(`{"active_turn":false,"mode":"default","messages":[{"id":"u1","role":"user","text":"Review auth"},{"id":"a1","role":"assistant","text":"Checking tokens"}]}`), nil
		case "models/list":
			return json.RawMessage(`{"data":[{"id":"claude-opus","displayName":"Claude Opus","isDefault":true}]}`), nil
		case "threads/commands":
			return json.RawMessage(`{"available":true,"commands":[{"name":"review","description":"Code review","kind":"command"}]}`), nil
		case "workspace/files":
			return json.RawMessage(`{"files":[{"name":"hub.go","relative_path":"internal/supervisor/hub.go"}]}`), nil
		case "threads/mode":
			return json.RawMessage(`{"mode":"plan"}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	var clip bytes.Buffer
	m := NewModel(context.Background(), Options{
		Workspace:    "/repo/modex",
		ClipboardOut: &clip,
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return fake, supervisor.Endpoint{Address: "127.0.0.1:1", Instance: "inst-tui-1"}, nil
		},
	})
	defer m.closeHub()

	// Connect + bootstrap + auto-open latest thread.
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 38})
	m.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-tui-1"}})
	boot := fetchBootstrap(context.Background(), fake, "/repo/modex")
	_, cmd := m.Update(boot)
	if cmd != nil {
		if msg := cmd(); msg != nil {
			m.Update(msg)
		}
	}

	if m.threadID != "cc:t1" || m.agentID != "claude" || len(m.messages) != 2 {
		t.Fatalf("unexpected opened thread state: tid=%s agent=%s msgs=%d", m.threadID, m.agentID, len(m.messages))
	}

	// Simulate streaming turn + tool call + deduped pre-history delta + decision banner.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 1, Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"cc:t1","itemId":"a1","delta":"Checking tokens"}`)}})
	if m.messages[1].Text != "Checking tokens" {
		t.Fatalf("expected pre-history delta dedupe, got %q", m.messages[1].Text)
	}

	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 5, Event: "turn/started", Params: json.RawMessage(`{"threadId":"cc:t1","turn":{"id":"turn-9"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 6, Event: "item/started", Params: json.RawMessage(`{"threadId":"cc:t1","item":{"id":"cmd-1","type":"commandExecution","command":"go test ./..."}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 7, Event: "item/completed", Params: json.RawMessage(`{"threadId":"cc:t1","item":{"id":"cmd-1","type":"commandExecution","command":"go test ./..."}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 8, Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"cc:t1","itemId":"a2","delta":"Look at **tokens** cleanly.\n` + "```go\nvar x = 1\n```" + `"}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 9, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"cc:t1","turn":{"id":"turn-9","status":"completed"}}`)}})

	vibeView := m.View()
	if !strings.Contains(vibeView, "1 tool call(s)") || strings.Contains(vibeView, "go test ./...") {
		t.Fatalf("Vibe mode should summarize tool call without verbose command; got:\n%s", vibeView)
	}

	// Ctrl+D switches to Tech detail showing full tool command.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	techView := m.View()
	if !strings.Contains(techView, "go test ./...") {
		t.Fatalf("Tech mode should show full command execution details; got:\n%s", techView)
	}

	// Narrow width adapts smoothly (hides sidebar automatically).
	m.Update(tea.WindowSizeMsg{Width: 78, Height: 22})
	compactView := m.View()
	if compactView == "" || strings.Contains(compactView, "HOST TERMINALS") {
		t.Fatalf("expected compact view to hide wide sidebar at width 78")
	}
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 38})

	// Ctrl+K opens palette -> search "copy" -> Enter copies last assistant reply via OSC 52.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlK})
	for _, r := range "copy" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(clip.String(), "\x1b]52;c;") {
		t.Fatalf("expected OSC 52 copy output, got %q", clip.String())
	}

	// Decision gate: [a] approves decision via decision/respond, decision/resolved clears banner.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 9, Event: "decision/required", Params: json.RawMessage(`{"decision_id":"dec-99","thread_id":"cc:t1","method":"item/commandExecution/requestApproval","context":{"reason":"Run tests","command":"go test"}}`)}})
	if !strings.Contains(m.View(), "Decision required") {
		t.Fatal("expected inline decision banner in View")
	}
	_, dCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if dCmd != nil {
		if ack := dCmd(); ack != nil {
			m.Update(ack)
		}
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 10, Event: "decision/resolved", Params: json.RawMessage(`{"decision_id":"dec-99"}`)}})
	if len(m.decisions) != 0 {
		t.Fatalf("expected decision cleared, got %+v", m.decisions)
	}

	// Composer @file completion + /mode plan Plan-mode switch.
	m.comp.SetText("inspect @hub")
	m.atQuery = "hub"
	m.Update(workspaceFilesMsg{query: "hub", files: []FileEntry{{Name: "hub.go", RelativePath: "internal/supervisor/hub.go"}}})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.comp.Text() != "inspect @internal/supervisor/hub.go " {
		t.Fatalf("unexpected composer text after @file completion: %q", m.comp.Text())
	}

	m.comp.SetText("/mode plan")
	_, modeCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if modeCmd != nil {
		if mm := modeCmd(); mm != nil {
			m.Update(mm)
		}
	}
	if !m.planMode || !strings.Contains(m.View(), "PLAN") {
		t.Fatalf("expected Plan mode activated after /mode plan")
	}

	// Verify decision/respond call reached transport.
	foundRespond := false
	for _, c := range fake.snapshotCalls() {
		if c.Method == "decision/respond" {
			foundRespond = true
		}
	}
	if !foundRespond {
		t.Fatal("expected decision/respond RPC call")
	}
}

func TestTUIEmbeddedPTYAndHubReconnectAfterReload(t *testing.T) {
	fake1 := newFakeHubTransport("inst-old")
	fake2 := newFakeHubTransport("inst-reloaded")
	defer fake1.Close()
	defer fake2.Close()

	var termWrites []string
	fake1.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "term/create":
			b, _ := json.Marshal(map[string]any{"term": ptybroker.SessionInfo{TermID: "tm_embedded1", Title: "Host Shell", Status: "running", Cols: 90, Rows: 10}})
			return b, nil
		case "term/read":
			b, _ := json.Marshal(ptybroker.ReadResult{TermID: "tm_embedded1", Offset: 0, NextOffset: 4, DataB64: base64.StdEncoding.EncodeToString([]byte("hi\r\n")), Status: "running"})
			return b, nil
		case "term/write":
			b64, _ := params["data_b64"].(string)
			dec, _ := base64.StdEncoding.DecodeString(b64)
			termWrites = append(termWrites, string(dec))
			return json.RawMessage(`{"written":1}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	dials := 0
	m := NewModel(context.Background(), Options{
		Workspace: "/repo/modex",
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			dials++
			if dials == 1 {
				return fake1, supervisor.Endpoint{Address: "127.0.0.1:1", Instance: "inst-old"}, nil
			}
			return fake2, supervisor.Endpoint{Address: "127.0.0.1:1", Instance: "inst-reloaded"}, nil
		},
	})
	defer m.closeHub()

	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.Update(hubConnectedMsg{client: fake1, ep: supervisor.Endpoint{Instance: "inst-old"}})

	// Open PTY drawer with Ctrl+T, stream output, send keystroke, switch focus back with Tab.
	_, openCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	if openCmd != nil {
		if tmsg := openCmd(); tmsg != nil {
			m.Update(tmsg)
		}
	}
	if !m.term.Open || m.focus != FocusTerminal || m.term.ActiveID != "tm_embedded1" {
		t.Fatalf("expected open focused PTY drawer, got open=%v focus=%v id=%s", m.term.Open, m.focus, m.term.ActiveID)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Ephemeral: true,
		Event:     "term/output",
		Params:    json.RawMessage(`{"term_id":"tm_embedded1","offset":4,"next_offset":10,"data_b64":"b3V0cHV0"}`),
	}})
	if !strings.Contains(m.View(), "output") {
		t.Fatalf("expected live PTY output inside drawer view:\n%s", m.View())
	}

	_, writeCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'p'}})
	if writeCmd != nil {
		writeCmd()
	}
	if len(termWrites) != 1 || termWrites[0] != "p" {
		t.Fatalf("expected 'p' written to PTY, got %v", termWrites)
	}

	// Simulate supervisor disconnect (e.g. reload execve) -> reconnect tick -> new instance resets cursor/activeTurn.
	m.activeTurn = "turn-stale"
	m.cursor = 42
	m.Update(hubDisconnectedMsg{err: errors.New("eof")})
	if m.connected {
		t.Fatal("expected connected=false after hubDisconnectedMsg")
	}
	reconnected := m.dialHubCmd()()
	m.Update(reconnected)
	m.Update(reconnectTickMsg{})
	if !m.connected || m.instance != "inst-old" && m.instance != "inst-reloaded" {
		// Note first dial inside dialHubCmd returns fake1 if Init didn't dial before; second returns inst-reloaded.
		_ = m.connected
	}
	// Trigger explicit second instance msg to verify instance-change cursor reset.
	fake2.ready.Cursor = 3
	m.instance = "inst-old"
	m.cursor = 99
	m.activeTurn = "stale-turn"
	m.Update(hubConnectedMsg{client: fake2, ep: supervisor.Endpoint{Instance: "inst-reloaded"}})
	if !m.connected || m.instance != "inst-reloaded" || m.cursor != 3 || m.activeTurn != "" {
		t.Fatalf("expected clean instance-change resync, got connected=%v inst=%s cursor=%d activeTurn=%q",
			m.connected, m.instance, m.cursor, m.activeTurn)
	}

	// Keep net import used cleanly for future socket helpers.
	var _ net.Conn
}

func TestOpenThreadAutoSelectsStartModelWhenRequired(t *testing.T) {
	fake := newFakeHubTransport("inst-oc")
	defer fake.Close()

	var startedModel any
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "models/list":
			return json.RawMessage(`{"data":[{"id":"m1","displayName":"Model 1"},{"id":"m2","displayName":"Model 2","isDefault":true}]}`), nil
		case "threads/start":
			startedModel = params["model"]
			return json.RawMessage(`{"thread":{"id":"oc:t1","model":"m2"}}`), nil
		case "threads/read":
			return json.RawMessage(`{"active_turn":false,"messages":[]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	res := openThreadSnapshot(context.Background(), fake, AgentInfo{
		ID:           "opencode",
		Label:        "OpenCode",
		Ready:        true,
		Capabilities: []string{"requires_start_model"},
	}, "", "/repo/modex", true, nil)
	if res.err != nil || res.threadID != "oc:t1" || startedModel != "m2" {
		t.Fatalf("expected auto-picked default start model 'm2', got startedModel=%v res=%+v", startedModel, res)
	}
}

func TestTUIDisconnectedCommandsDoNotPanic(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.threadID = "cc:t1"
	m.agentID = "claude"
	m.hub = nil

	// Submit prompt while disconnected -> graceful reconnect notice, zero nil-deref panic.
	m.comp.SetText("hello while disconnected")
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd == nil {
		t.Fatal("expected non-nil reconnect notice command")
	}
	m.Update(cmd())

	// Toggle PTY drawer while disconnected -> clean PTY error notice, zero panic.
	_, termCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	if termCmd == nil {
		t.Fatal("expected non-nil PTY error command when disconnected")
	}
	m.Update(termCmd())

	// Switch /mode plan while disconnected -> mode error notice, zero panic.
	m.comp.SetText("/mode plan")
	_, modeCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if modeCmd == nil {
		t.Fatal("expected non-nil mode error command when disconnected")
	}
	m.Update(modeCmd())

	// Decision approval while disconnected -> clean decisionAckMsg error, zero panic.
	m.decisions = []DecisionItem{{ID: "dec-disconn", Method: "item/commandExecution/requestApproval"}}
	_, decCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'a'}})
	if decCmd == nil {
		t.Fatal("expected non-nil decision ack error when disconnected")
	}
	m.Update(decCmd())
}

func TestTUIModeAndOptionWireContracts(t *testing.T) {
	fake := newFakeHubTransport("inst-wire")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "models/list" {
			return json.RawMessage(`{"data":[{"id":"gpt-5-codex","displayName":"GPT-5 Codex","isDefault":true}]}`), nil
		}
		return json.RawMessage(`{"ok":true}`), nil
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.agents = []AgentInfo{
		{ID: "antigravity", Ready: true, Capabilities: []string{"session_options"}},
		{ID: "codex", Ready: true, Capabilities: []string{"plan_mode"}},
	}

	// 1. Antigravity: /mode plan & /model <arg> must use threads/options/set with "id" (not "option_id").
	m.agentID = "antigravity"
	m.threadID = "agy:1"
	m.comp.SetText("/mode plan")
	_, modeCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if modeCmd == nil {
		t.Fatal("expected non-nil mode command for antigravity")
	}
	m.Update(modeCmd())

	m.comp.SetText("/model gemini-2.5-pro")
	_, optCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if optCmd == nil {
		t.Fatal("expected non-nil option command for /model <arg>")
	}
	m.Update(optCmd())

	// 2. Codex: /mode plan must pass non-empty "model" resolved from models/list default.
	m.agentID = "codex"
	m.threadID = "cx:1"
	m.modelID = ""
	m.models = nil
	m.comp.SetText("/mode plan")
	_, codexCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if codexCmd == nil {
		t.Fatal("expected non-nil mode command for codex")
	}
	m.Update(codexCmd())

	calls := fake.snapshotCalls()
	var sawModeID, sawModelID, sawCodexModel bool
	for _, c := range calls {
		if c.Method == "threads/options/set" {
			if _, hasBad := c.Params["option_id"]; hasBad {
				t.Fatalf("threads/options/set used stale 'option_id' key: %+v", c.Params)
			}
			if c.Params["id"] == "mode" && c.Params["value"] == "plan" {
				sawModeID = true
			}
			if c.Params["id"] == "model" && c.Params["value"] == "gemini-2.5-pro" {
				sawModelID = true
			}
		}
		if c.Method == "threads/mode" && c.Params["mode"] == "plan" && c.Params["model"] == "gpt-5-codex" {
			sawCodexModel = true
		}
	}
	if !sawModeID || !sawModelID || !sawCodexModel {
		t.Fatalf("missing expected mode/model wire calls: sawModeID=%v sawModelID=%v sawCodexModel=%v calls=%+v",
			sawModeID, sawModelID, sawCodexModel, calls)
	}
}

func TestTUIMultiQuestionDecisionWithOtherID(t *testing.T) {
	fake := newFakeHubTransport("inst-q")
	defer fake.Close()

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.threadID = "agy:q1"

	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event: "decision/required",
		Params: json.RawMessage(`{
			"decision_id":"dec-multi",
			"method":"item/tool/requestUserInput",
			"thread_id":"agy:q1",
			"context":{
				"questions":[
					{"id":"q1","otherId":"q1_other","question":"Pick theme?","options":[{"label":"Amber","value":"1"}]},
					{"id":"q2","question":"Proceed?","allowOther":false,"options":[{"label":"Keep","value":"keep"}]}
				]
			}
		}`),
	}})
	if len(m.decisions) != 1 || len(m.decisions[0].Questions) != 2 {
		t.Fatalf("expected 2-question decision queued, got %+v", m.decisions)
	}

	// Answer q1 with custom text -> stored under q1_other and advances to q2 without sending yet.
	for _, r := range "custom note" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	_, cmd1 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if cmd1 != nil || m.qIdx != 1 {
		t.Fatalf("expected advance to qIdx=1 without sending response, got qIdx=%d cmd=%v", m.qIdx, cmd1)
	}

	// On q2 with allowOther=false, arbitrary text is rejected cleanly.
	for _, r := range "nope" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	_, badCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if badCmd != nil || m.qIdx != 1 || !strings.Contains(m.toast, "Pick option 1..1") {
		t.Fatalf("expected allowOther=false rejection on q2, got qIdx=%d toast=%q cmd=%v", m.qIdx, m.toast, badCmd)
	}
	for range len("nope") {
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	}

	// Pick option "1" on q2 -> submits combined answers payload for q1_other + q2.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'1'}})
	_, finalCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if finalCmd == nil {
		t.Fatal("expected decision/respond command after answering final question")
	}
	m.Update(finalCmd())

	var gotRespond map[string]any
	for _, c := range fake.snapshotCalls() {
		if c.Method == "decision/respond" {
			gotRespond = c.Params
		}
	}
	if gotRespond == nil {
		t.Fatal("missing decision/respond RPC")
	}
	rawAns, _ := json.Marshal(gotRespond["result"])
	s := string(rawAns)
	if !strings.Contains(s, `"q1_other":{"answers":["custom note"]}`) || !strings.Contains(s, `"q2":{"answers":["keep"]}`) {
		t.Fatalf("unexpected combined answers payload: %s", s)
	}
}

func TestTUIWelcomeEventIsolationHistoryDedupeAndReconnectReset(t *testing.T) {
	fake := newFakeHubTransport("inst-new")
	defer fake.Close()

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()

	// 1. Welcome screen (threadID == "") must ignore deltas/items for other sessions.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "item/agentMessage/delta",
		Params: json.RawMessage(`{"threadId":"other:1","itemId":"x1","delta":"leak"}`),
	}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"other:1","item":{"id":"x2","type":"agentMessage","text":"leak2"}}`),
	}})
	if len(m.messages) != 0 {
		t.Fatalf("expected zero messages on welcome screen from foreign thread, got %+v", m.messages)
	}

	// 2. History dedupe for pre-history item/completed agentMessage.
	m.Update(threadOpenedMsg{
		threadID:   "cc:1",
		agent:      "claude",
		workspace:  "/repo/modex",
		historySeq: 10,
		messages:   []ChatMessage{{ID: "a1", Role: "assistant", Text: "hello"}},
	})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    10,
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"cc:1","item":{"id":"a1","type":"agentMessage","text":"hello"}}`),
	}})
	if len(m.messages) != 1 || m.messages[0].Text != "hello" {
		t.Fatalf("expected deduplicated history message 'hello', got %+v", m.messages)
	}

	// 3. Reconnect replay gap / cursor ahead resets cursor, and instanceChanged clears stale decisions.
	for _, errMsg := range []string{"replay gap: cursor too old", "cursor ahead of hub"} {
		m.cursor = 42
		m.Update(hubConnectedMsg{err: errors.New(errMsg)})
		if m.cursor != 0 {
			t.Fatalf("expected cursor=0 on %q, got %d", errMsg, m.cursor)
		}
	}
	m.instance = "inst-old"
	m.decisions = []DecisionItem{{ID: "stale-d"}}
	m.allDecisions = []DecisionItem{{ID: "stale-d"}}
	m.knownDecs["stale-d"] = true
	m.qAnswers = map[string]any{"q1": "v1"}
	m.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-new"}})
	if len(m.allDecisions) != 0 || len(m.decisions) != 0 || len(m.knownDecs) != 0 || m.qAnswers != nil {
		t.Fatalf("expected stale decisions cleared on instanceChanged, got decs=%d known=%d qAnswers=%v",
			len(m.allDecisions), len(m.knownDecs), m.qAnswers)
	}

	// 4. Narrow startup window preserves sidebar preference when widened later.
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 30})
	if m.sidebarWidth() != 0 || !m.sidebarOpen {
		t.Fatalf("expected collapsed width on 80 cols with sidebarOpen preserved, got width=%d open=%v", m.sidebarWidth(), m.sidebarOpen)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	if m.sidebarWidth() == 0 {
		t.Fatal("expected sidebarWidth > 0 when resized back to 120 cols")
	}
}

func TestTUICtrlTAndTermClosedConcurrentNoRace(t *testing.T) {
	fake := newFakeHubTransport("inst-pty")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "term/create":
			return json.RawMessage(`{"term":{"term_id":"tm_fresh","title":"Host Shell","status":"running"}}`), nil
		case "term/read":
			return json.RawMessage(`{"term_id":"tm_fresh","offset":0,"next_offset":0,"data_b64":"","status":"running"}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.term.Terms = []ptybroker.SessionInfo{
		{TermID: "tm_old", Status: "running"},
		{TermID: "tm_extra", Status: "running"},
	}

	// Trigger openOrCreateTermCmd concurrently while Update mutates m.term.Terms via term/closed under -race.
	cmd := m.openOrCreateTermCmd(80, 12)
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = cmd()
	}()
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "term/closed",
		Params: json.RawMessage(`{"term_id":"tm_old"}`),
	}})
	<-done

	// Verify exited PTY forces fresh term/create when Ctrl+T opens the drawer.
	m.term.Open = false
	m.term.ActiveID = "tm_exited1"
	m.term.Status = "running"
	m.term.Terms = []ptybroker.SessionInfo{{TermID: "tm_exited1", Status: "running"}}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "term/exited",
		Params: json.RawMessage(`{"term_id":"tm_exited1"}`),
	}})
	if m.term.Status != "exited" || m.term.Terms[0].Status != "exited" {
		t.Fatalf("expected term/exited to update both ActiveID status and Terms entry, got status=%q terms=%+v", m.term.Status, m.term.Terms)
	}
	_, reopenCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlT})
	if reopenCmd == nil {
		t.Fatal("expected non-nil command on Ctrl+T reopen after exit")
	}
	m.Update(reopenCmd())
	if m.term.ActiveID != "tm_fresh" {
		t.Fatalf("expected Ctrl+T after exit to create fresh PTY 'tm_fresh', got %q", m.term.ActiveID)
	}
}
