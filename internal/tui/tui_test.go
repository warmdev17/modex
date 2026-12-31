package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/worktree"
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
func (f *fakeHubTransport) Done() <-chan struct{}              { return f.done }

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

	// Connect + bootstrap + explicit open via Session Picker (bare launch stays on Home).
	m.Update(tea.WindowSizeMsg{Width: 130, Height: 38})
	m.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-tui-1"}})
	boot := fetchBootstrap(context.Background(), fake, "/repo/modex")
	_, bootCmd := m.Update(boot)
	if bootCmd != nil {
		if bmsg := bootCmd(); bmsg != nil {
			m.Update(bmsg)
		}
	}
	if m.threadID != "" || m.sidebarOpen {
		t.Fatalf("expected bare launch on Home screen with Vibe sidebar hidden, got tid=%q sidebarOpen=%v", m.threadID, m.sidebarOpen)
	}
	// Switch Session via Ctrl+P -> /sessions -> Enter opens cc:t1.
	m.comp.SetText("/sessions")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlaySessionPicker {
		t.Fatalf("expected OverlaySessionPicker, got %v", m.overlay)
	}
	_, openCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, rmsg := range runTeaBatchAndCollect(openCmd) {
		m.Update(rmsg)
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
	if strings.Contains(vibeView, "1 step completed") || strings.Contains(vibeView, "go test ./...") {
		t.Fatalf("Vibe mode should hide completed steps cleanly; got:\n%s", vibeView)
	}

	// Ctrl+D switches to Tech detail collapsed by default, then Ctrl+O expands clean '✓ $ tool command'.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	techCollapsed := m.View()
	if !strings.Contains(techCollapsed, "1 step completed") || strings.Contains(techCollapsed, "✓ $ go test ./...") {
		t.Fatalf("Tech mode should start collapsed with summary only; got:\n%s", techCollapsed)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	techView := m.View()
	if !strings.Contains(techView, "✓ $ go test ./...") || strings.Contains(techView, "[command]") {
		t.Fatalf("Tech Ctrl+O expand should show clean '✓ $ go test ./...' details; got:\n%s", techView)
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

func TestTUIHubReconnectAfterReloadAndInstanceChangeReset(t *testing.T) {
	fake1 := newFakeHubTransport("inst-old")
	fake2 := newFakeHubTransport("inst-reloaded")
	defer fake1.Close()
	defer fake2.Close()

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

	// Simulate supervisor disconnect (e.g. reload execve) -> reconnect tick -> new instance resets cursor/activeTurn.
	m.activeTurn = "turn-stale"
	m.pendingTurn = true
	m.cursor = 42
	m.Update(hubDisconnectedMsg{err: errors.New("eof")})
	if m.connected || m.activeTurn != "" || m.pendingTurn {
		t.Fatalf("expected clean disconnect state, got connected=%v turn=%q pending=%v", m.connected, m.activeTurn, m.pendingTurn)
	}
	reconnected := m.dialHubCmd()()
	m.Update(reconnected)
	m.Update(reconnectTickMsg{})

	fake2.ready.Cursor = 3
	m.instance = "inst-old"
	m.cursor = 99
	m.activeTurn = "stale-turn"
	m.Update(hubConnectedMsg{client: fake2, ep: supervisor.Endpoint{Instance: "inst-reloaded"}})
	if !m.connected || m.instance != "inst-reloaded" || m.cursor != 3 || m.activeTurn != "" {
		t.Fatalf("expected clean instance-change resync, got connected=%v inst=%s cursor=%d activeTurn=%q",
			m.connected, m.instance, m.cursor, m.activeTurn)
	}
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

	// Ctrl+B sidebar toggle works cleanly while disconnected -> zero panic.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})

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

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", Detail: DetailTech})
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

func TestTUIRedesignHomeScreenShiftTabAndAutoStartTurn(t *testing.T) {
	fake := newFakeHubTransport("inst-home")
	defer fake.Close()

	var startedAgent, startedModel, sentThread, sentText string
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[
				{"id":"codex","label":"Codex","ready":true},
				{"id":"antigravity","label":"Antigravity","ready":true,"capabilities":["session_options"]}
			]}`), nil
		case "threads/list":
			if params["agent"] == "codex" {
				return json.RawMessage(`{"data":[{"id":"cx-old","name":"Old Codex","updatedAt":1700000010}]}`), nil
			}
			return json.RawMessage(`{"data":[{"id":"agy:new","name":"Recent AGY","updated_at_ms":1700000090000}]}`), nil
		case "worktrees/list":
			return json.RawMessage(`{"worktrees":[{"worktree_id":"main","path":"/repo/modex","branch":"feat/tui-redesign"}]}`), nil
		case "models/list":
			if params["agent"] == "antigravity" {
				return json.RawMessage(`{"data":[{"model":"gemini-pro-orchestrator","displayName":"Orchestrator","isDefault":true}]}`), nil
			}
			return json.RawMessage(`{"data":[{"id":"gpt-5-codex","displayName":"GPT-5 Codex","isDefault":true}]}`), nil
		case "threads/start":
			startedAgent, _ = params["agent"].(string)
			startedModel, _ = params["model"].(string)
			return json.RawMessage(`{"thread":{"id":"cx-fresh","model":"gpt-5-codex"}}`), nil
		case "turn/start":
			sentThread, _ = params["thread_id"].(string)
			sentText, _ = params["text"].(string)
			return json.RawMessage(`{"turn":{"id":"turn-1","status":"inProgress"}}`), nil
		case "threads/read":
			return json.RawMessage(`{"active_turn":true,"active_turn_id":"turn-1","messages":[{"id":"u1","role":"user","text":"hello home"}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	cfgPath := filepath.Join(t.TempDir(), "tui.json")
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-home"}})

	// Default config hides RECENT on Home while Agent Dock uses bone skeletons and keeps 0-row shift on bootstrap.
	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	preHomeRaw := m.View()
	surfaceBg := strings.TrimSuffix(lipgloss.NewStyle().Background(colorSurface0).Render(" "), " \x1b[0m")
	lipgloss.SetColorProfile(prevProf)
	preHomePlain := ansi.Strip(preHomeRaw)
	if !strings.Contains(preHomePlain, "Loading…") || strings.Contains(preHomePlain, "RECENT") {
		t.Fatalf("expected Loading… dock skeleton and RECENT hidden by default prior to bootstrap, got:\n%s", preHomePlain)
	}
	if !strings.Contains(preHomeRaw, surfaceBg) {
		t.Fatalf("expected TrueColor bone-skeleton Surface0 dock pills during pre-bootstrap Home loading")
	}
	findLineIdx := func(view, needle string) int {
		for idx, line := range strings.Split(ansi.Strip(view), "\n") {
			if strings.Contains(line, needle) {
				return idx
			}
		}
		return -1
	}
	preWordmarkIdx := findLineIdx(preHomeRaw, "M O D E X")
	prePromptIdx := findLineIdx(preHomeRaw, "Ask anything")

	boot := fetchBootstrap(context.Background(), fake, "/repo/modex")
	_, cmd := m.Update(boot)
	if cmd == nil {
		t.Fatal("expected loadModelsCmd on Home bootstrap")
	}
	m.Update(cmd())

	// Global recency sorts agy:new ahead of cx-old, and bare launch stays on Home preselecting antigravity + Orchestrator with RECENT hidden by default.
	if m.threadID != "" || len(m.sessions) != 2 || m.sessions[0].ID != "agy:new" {
		t.Fatalf("expected Home screen with agy:new first, got tid=%q sessions=%+v", m.threadID, m.sessions)
	}
	if m.agentID != "antigravity" || m.modelID != "gemini-pro-orchestrator" {
		t.Fatalf("expected preselected agent/model antigravity/gemini-pro-orchestrator, got %q/%q", m.agentID, m.modelID)
	}
	homeView := m.View()
	wantFooter := filepath.Clean("/repo/modex") + ":feat/tui-redesign"
	if !strings.Contains(homeView, "M O D E X") || !strings.Contains(homeView, "Orchestrator") || !strings.Contains(homeView, wantFooter) || !strings.Contains(homeView, "/sessions (2)") {
		t.Fatalf("unexpected Home screen view:\n%s", homeView)
	}
	if strings.Contains(ansi.Strip(homeView), "RECENT") || strings.Contains(ansi.Strip(homeView), "Recent AGY") {
		t.Fatalf("expected Home RECENT hidden by default until enabled in /settings, got:\n%s", ansi.Strip(homeView))
	}
	if gotWordmarkIdx, gotPromptIdx := findLineIdx(homeView, "M O D E X"), findLineIdx(homeView, "Ask anything"); preWordmarkIdx != gotWordmarkIdx || prePromptIdx != gotPromptIdx {
		t.Fatalf("expected ZERO Home layout shift after bootstrap: wordmark %d->%d prompt %d->%d", preWordmarkIdx, gotWordmarkIdx, prePromptIdx, gotPromptIdx)
	}
	// Transparent terminal glass preserved on Home canvas (never painted with full-screen #1E1E2E colorBase).
	if strings.Contains(homeView, "48;2;30;30;46") {
		t.Fatal("Home screen must not paint opaque colorBase background over terminal transparency")
	}

	// Typing '/' on Home overlays Commands popup over the Logo/Dock right above the composer without shifting composer/workspace row.
	wantWsIdx := findLineIdx(homeView, wantFooter)
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'/'}})
	slashView := m.View()
	slashPlain := ansi.Strip(slashView)
	if !strings.Contains(slashPlain, "Commands") {
		t.Fatalf("expected Commands inline popup on '/', got:\n%s", slashPlain)
	}
	if gotSlashPromptIdx, gotSlashWsIdx := findLineIdx(slashView, "❯ /"), findLineIdx(slashView, wantFooter); gotSlashPromptIdx != prePromptIdx || gotSlashWsIdx != wantWsIdx {
		t.Fatalf("expected ZERO composer/workspace shift when '/' popup opens (prompt %d->%d, ws %d->%d):\n%s",
			prePromptIdx, gotSlashPromptIdx, wantWsIdx, gotSlashWsIdx, slashPlain)
	}
	if wmAfter := findLineIdx(slashView, "M O D E X"); wmAfter >= 0 && wmAfter < preWordmarkIdx {
		t.Fatalf("expected Commands popup to cover Logo in place instead of pushing Logo upward (%d -> %d)", preWordmarkIdx, wmAfter)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})

	// /settings toggles Show recent sessions on Home, persists tui.json, and shows RECENT + 0-shift bone skeletons on next launch.
	m.comp.SetText("/settings")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlaySettings {
		t.Fatalf("expected OverlaySettings opened on /settings, got %v", m.overlay)
	}
	settingsPlain := ansi.Strip(m.View())
	if !strings.Contains(settingsPlain, "Show recent sessions on Home") || !strings.Contains(settingsPlain, "OFF") {
		t.Fatalf("expected Home recent toggle OFF in settings modal, got:\n%s", settingsPlain)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.cfg.ShowHomeRecent || !strings.Contains(ansi.Strip(m.View()), "ON") {
		t.Fatalf("expected Enter in OverlaySettings to enable ShowHomeRecent")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	homeWithRecent := ansi.Strip(m.View())
	if !strings.Contains(homeWithRecent, "RECENT") || !strings.Contains(homeWithRecent, "Recent AGY") {
		t.Fatalf("expected Home RECENT visible once enabled via /settings, got:\n%s", homeWithRecent)
	}

	m2 := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: cfgPath})
	defer m2.closeHub()
	m2.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m2.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-home-2"}})
	preRecentView := m2.View()
	preRecentPlain := ansi.Strip(preRecentView)
	if !m2.cfg.ShowHomeRecent || !strings.Contains(preRecentPlain, "RECENT") || !strings.Contains(preRecentPlain, "━━━━") {
		t.Fatalf("expected persisted tui.json to enable Home RECENT with thin bone skeletons on reload, got:\n%s", preRecentPlain)
	}
	preRecentPromptIdx := findLineIdx(preRecentView, "Ask anything")
	m2.Update(fetchBootstrap(context.Background(), fake, "/repo/modex"))
	postRecentView := m2.View()
	if postRecentPromptIdx := findLineIdx(postRecentView, "Ask anything"); preRecentPromptIdx != postRecentPromptIdx {
		t.Fatalf("expected ZERO shift with persisted RECENT enabled (%d -> %d)", preRecentPromptIdx, postRecentPromptIdx)
	}

	// Shift+Tab cycles from antigravity to codex and loads GPT-5 Codex.
	_, cycCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if cycCmd != nil {
		m.Update(cycCmd())
	}
	if m.agentID != "codex" || m.modelID != "gpt-5-codex" {
		t.Fatalf("expected Shift+Tab cycle to codex/gpt-5-codex, got %q/%q", m.agentID, m.modelID)
	}

	// Submitting prompt from Home creates thread, sends turn/start, and opens active chat cleanly.
	m.comp.SetText("hello home")
	_, startCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if startCmd == nil {
		t.Fatal("expected startThreadAndSendCmd on Home Enter")
	}
	res := runTeaBatchAndCollect(startCmd)
	for _, rmsg := range res {
		m.Update(rmsg)
	}
	if startedAgent != "codex" || startedModel != "gpt-5-codex" || sentThread != "cx-fresh" || sentText != "hello home" {
		t.Fatalf("unexpected Home launch RPCs: agent=%q model=%q thread=%q text=%q", startedAgent, startedModel, sentThread, sentText)
	}
	if m.threadID != "cx-fresh" {
		t.Fatalf("expected transition to thread cx-fresh, got %q", m.threadID)
	}
}

func runTeaBatchAndCollect(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, c := range batch {
			if c != nil {
				out = append(out, runTeaBatchAndCollect(c)...)
			}
		}
		return out
	}
	if msg == nil {
		return nil
	}
	return []tea.Msg{msg}
}

func TestTUIStrictTwoColumnSplitWithSidebarAndNonJumpingPicker(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/home/tester/work/modex", Detail: DetailVibe})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.threadID = "cc:1"
	m.agentID = "claude"
	m.agents = []AgentInfo{{ID: "claude", Label: "Claude Code", Ready: true}}
	nowMs := time.Now().Add(-3 * time.Minute).UnixMilli()
	m.sessions = []SessionItem{
		{ID: "cc:1", Agent: "claude", Title: "Refactor Auth", Workspace: "/home/tester/work/modex", UpdatedAt: nowMs},
		{ID: "agy:1", Agent: "antigravity", Title: "Fix Layout", Workspace: "/home/tester/work/modex", UpdatedAt: nowMs - 60_000},
	}
	m.worktrees = []worktree.WorktreeInfo{{WorktreeID: "main", Path: "/home/tester/work/modex", Branch: "feat/tui-redesign"}}
	m.messages = []ChatMessage{
		{ID: "u1", Role: "user", Text: "Ensure prompt stays strictly inside left column"},
		{ID: "a1", Role: "assistant", Text: "Done."},
	}
	m.comp.SetText("draft prompt text while sidebar open")

	if m.sidebarOpen {
		t.Fatal("expected Vibe mode to hide sidebar by default")
	}

	// Open sidebar with Ctrl+B -> verify transparent left sidebar spans [0..sideW) with subtle │ hairline and no ▲ MODEX logo.
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)
	mantleBg := strings.TrimSuffix(lipgloss.NewStyle().Background(colorMantle).Render(" "), " \x1b[0m")

	m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	if !m.sidebarOpen || m.sidebarWidth() == 0 {
		t.Fatal("expected sidebar opened after Ctrl+B")
	}
	view := m.View()
	lines := strings.Split(view, "\n")
	if len(lines) < 30 {
		t.Fatalf("expected full height >= 30 lines, got %d", len(lines))
	}
	sideW := m.sidebarWidth()
	row0Plain := ansi.Strip(lines[0])
	if strings.Contains(row0Plain, "MODEX") || !strings.Contains(row0Plain, "work") {
		t.Fatalf("expected transparent workspace header on row 0 without ▲ MODEX logo, got %q", row0Plain)
	}
	if strings.Contains(lines[0], mantleBg) {
		t.Fatalf("expected row 0 transparent sidebar without opaque Mantle fill (%q): %q", mantleBg, lines[0])
	}
	for i, line := range lines {
		plain := ansi.Strip(line)
		runes := []rune(plain)
		if len(runes) <= sideW || runes[sideW-1] != '│' {
			t.Fatalf("row %d missing subtle left sidebar hairline '│' at col %d: %q", i, sideW-1, plain)
		}
		if strings.Contains(string(runes[:sideW]), "draft prompt") {
			t.Fatalf("row %d leaked main pane draft text into left sidebar: %q", i, plain)
		}
	}

	// Verify Session Picker keeps single-line rows (zero vertical height bounce on cursor move).
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	m.comp.SetText("/sessions")
	m.overlay = OverlaySessionPicker
	m.ovSelected = 0
	view0 := ansi.Strip(m.View())
	h0 := lipglossLinesCount(view0)
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	view1 := ansi.Strip(m.View())
	h1 := lipglossLinesCount(view1)
	if h0 != h1 {
		t.Fatalf("expected non-jumping single-line session picker height across cursor move, got %d vs %d", h0, h1)
	}
	if !strings.Contains(view0, "Switch Conversation") || strings.Contains(view0, "\n    "+filepath.Clean("/home/tester/work/modex")) {
		t.Fatalf("expected workspace shown once in header without per-row expansion, got:\n%s", view0)
	}
}

func lipglossLinesCount(s string) int {
	nonEmpty := 0
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) != "" {
			nonEmpty++
		}
	}
	return nonEmpty
}

func TestTUIAntigravityModelOptionsLiveSyncAndRollback(t *testing.T) {
	fake := newFakeHubTransport("inst-agy-opt")
	defer fake.Close()

	failSet := false
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/options":
			return json.RawMessage(`{
				"thread_id":"agy:opt1",
				"options":[
					{"id":"model","currentValue":"gemini-pro-orchestrator","options":[
						{"value":"gemini-pro-orchestrator","name":"Orchestrator"},
						{"value":"claude-4-sonnet","name":"Claude 4 Sonnet"}
					]},
					{"id":"mode","currentValue":"default","options":[{"value":"default","name":"Default"},{"value":"plan","name":"Plan"}]}
				]
			}`), nil
		case "threads/read":
			return json.RawMessage(`{"active_turn":false,"messages":[]}`), nil
		case "models/list":
			return json.RawMessage(`{"data":[
				{"model":"gemini-pro-orchestrator","displayName":"Orchestrator"},
				{"model":"claude-4-sonnet","displayName":"Claude 4 Sonnet"}
			]}`), nil
		case "threads/options/set":
			if failSet {
				return nil, errors.New("invalid Antigravity option")
			}
			return json.RawMessage(`{"ok":true}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	// Verify parseModelsList reads "model" key when "id" is absent (Antigravity wire format).
	rawList, _ := fake.Call(context.Background(), "models/list", nil)
	parsedModels := parseModelsList(rawList)
	if len(parsedModels) != 2 || parsedModels[0].ID != "gemini-pro-orchestrator" || parsedModels[0].DisplayName != "Orchestrator" {
		t.Fatalf("unexpected parseModelsList result for Antigravity: %+v", parsedModels)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	agy := AgentInfo{ID: "antigravity", Label: "Antigravity", Ready: true, Capabilities: []string{"session_options"}}
	m.agents = []AgentInfo{agy}

	opened := openThreadSnapshot(context.Background(), fake, agy, "agy:opt1", "/repo/modex", false, nil)
	m.Update(opened)
	if m.modelID != "gemini-pro-orchestrator" || !strings.Contains(m.View(), "Orchestrator") {
		t.Fatalf("expected Orchestrator resolved & visible from threads/options, got modelID=%q view:\n%s", m.modelID, m.View())
	}

	// Pick Claude 4 Sonnet via OverlayModelPicker -> sends non-empty "claude-4-sonnet" value.
	m.overlay = OverlayModelPicker
	m.ovSelected = 1
	_, pickCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if pickCmd == nil {
		t.Fatal("expected setOptionCmd when selecting model in OverlayModelPicker")
	}
	m.Update(pickCmd())

	// Next selection fails -> reverts m.modelID cleanly back to claude-4-sonnet.
	failSet = true
	m.overlay = OverlayModelPicker
	m.ovSelected = 0
	_, failCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(failCmd())
	if m.modelID != "claude-4-sonnet" {
		t.Fatalf("expected failed threads/options/set to revert modelID back to claude-4-sonnet, got %q", m.modelID)
	}

	// Live thread/options/updated event switches active model back to Orchestrator.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event: "thread/options/updated",
		Params: json.RawMessage(`{
			"thread_id":"agy:opt1",
			"options":[{"id":"model","currentValue":"gemini-pro-orchestrator","options":[{"value":"gemini-pro-orchestrator","name":"Orchestrator"}]}]
		}`),
	}})
	if m.modelID != "gemini-pro-orchestrator" {
		t.Fatalf("expected live thread/options/updated to set gemini-pro-orchestrator, got %q", m.modelID)
	}
}

func TestTUIMarkdownBoldCodeLinksHRListsAndSpinnerLifecycle(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prevProfile)
	})

	mdInput := strings.Join([]string{
		"## Heading Check",
		"**Bộ test local (`a5d6f9a`):**",
		"Vòng 3 chốt **`APPROVED`** trên [WORKPLAN.json](file:///home/warmdev/Workspace/modex/WORKPLAN.json) cùng [Image #1] và [PROJECT_STATE.md](file:///home/warmdev/Workspace/modex/PROJECT_STATE.md).",
		"",
		"---",
		"",
		"1. First item with `inline_code` and a very long continuation segment that wraps cleanly inside width",
		"  - Nested bullet with *italic* note",
	}, "\n")
	rendered := renderMarkdown(mdInput, 56, colorBlue)
	plain := ansi.Strip(rendered)

	if strings.Contains(plain, "**") {
		t.Fatalf("Markdown leaked raw '**' markers:\n%s", plain)
	}
	if strings.Contains(plain, "file:///") {
		t.Fatalf("Markdown leaked raw file:// URL:\n%s", plain)
	}
	if strings.Contains(rendered, "48;2;48;50;68m") || strings.Contains(rendered, "38;2;250;179;135m") {
		t.Fatalf("Inline code must not use heavy pill background or orange overload:\n%q", rendered)
	}
	if !strings.Contains(rendered, "38;2;166;227;161ma5d6f9a") || !strings.Contains(rendered, "38;2;166;227;161minline_code") {
		t.Fatalf("Expected crisp green foreground for inline code, got:\n%q", rendered)
	}
	if !strings.Contains(rendered, "38;2;203;166;247m") {
		t.Fatalf("Expected mauve foreground on markdown heading, got:\n%q", rendered)
	}
	if !strings.Contains(plain, "WORKPLAN.json") || !strings.Contains(plain, "────────") || !strings.Contains(plain, "[Image #1]") {
		t.Fatalf("Missing styled link, HR, or preserved literal bracket text:\n%s", plain)
	}
	for i, line := range strings.Split(plain, "\n") {
		if w := ansi.StringWidth(line); w > 56 {
			t.Fatalf("markdown line %d exceeded width 56 (%d): %q", i, w, line)
		}
	}

	// Verify animated spinner ticks ONLY while busy and stops cleanly when idle, plus solid user card surface & [Image #1] / [File #1] chips.
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.threadID = "cc:spin"
	m.pendingTurn = true
	m.turnStartedAt = time.Now().Add(-2 * time.Second)
	m.messages = []ChatMessage{{
		ID:   "u1",
		Role: "user",
		Text: "Check pasted shot with a deliberately longer second sentence exceeding one hundred and ten characters so wrapping onto the second card line is verified",
		Attachments: []AttachmentItem{
			{Path: "/tmp/clip-999.png", Kind: "image", Name: "clip-999.png"},
			{Path: "/repo/modex/main.go", Kind: "file", Name: "main.go"},
		},
	}}
	if spinCmd := m.ensureSpinnerCmd(); spinCmd == nil {
		t.Fatal("expected non-nil spinner tick command while busy")
	}
	_, nextCmd := m.Update(spinnerTickMsg{})
	if nextCmd == nil || m.spinnerIdx != 1 || m.beamTick < 1 {
		t.Fatalf("expected tick to advance beamTick and continue ticking while busy, spin=%d beam=%d cmd=%v", m.spinnerIdx, m.beamTick, nextCmd)
	}
	busyView := m.View()
	plainBusy := ansi.Strip(busyView)
	if !strings.Contains(plainBusy, "Sending prompt…") || !strings.Contains(plainBusy, "esc interrupt") {
		t.Fatalf("expected calm Sending prompt… telemetry & esc interrupt while Horizon Beam animates, got:\n%s", plainBusy)
	}
	activeFrame := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	busyLines := strings.Split(plainBusy, "\n")
	if !strings.Contains(plainBusy, activeFrame+" ") {
		t.Fatalf("expected single active Braille spinner %q inside composer slab, got:\n%s", activeFrame, plainBusy)
	}
	for _, line := range busyLines {
		if strings.Contains(line, "Sending prompt…") {
			for _, fr := range spinnerFrames {
				if strings.Contains(line, fr) {
					t.Fatalf("expected zero Braille spinner %q in bottom footer alongside composer spinner, got row %q", fr, line)
				}
			}
		}
	}
	if !strings.Contains(busyView, "48;2;48;50;68mCheck pasted shot") || !strings.Contains(busyView, "48;2;48;50;68mwrapping onto") || !strings.Contains(busyView, "[Image #1]") || !strings.Contains(busyView, "[File #1: main.go]") || strings.Contains(busyView, "clip-999.png") {
		t.Fatalf("expected roomy solid user card + compact [Image #1]/[File #1] chips without raw clip hash, got:\n%q", busyView)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cc:spin","turn":{"status":"completed"}}`),
	}})
	_, stopCmd := m.Update(spinnerTickMsg{})
	if stopCmd != nil || m.spinnerOn {
		t.Fatalf("expected spinner ticks to halt cleanly when idle, spinOn=%v stopCmd=%v", m.spinnerOn, stopCmd)
	}
	// Slash /home returns cleanly to Modex Home screen.
	m.comp.SetText("/home")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.threadID != "" || len(m.messages) != 0 {
		t.Fatalf("expected /home to return to launch screen, got tid=%q msgs=%d", m.threadID, len(m.messages))
	}
}

func TestTUIReviewFixesFastTurnSpinnerLongTokenWrapAndOpenCodeMode(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prevProfile)
	})

	// 1. Fast-completed turn from Home (readOK=true, activeTurn=="") must NOT wedge spinner even when turnID is non-empty.
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.pendingTurn = true
	m.turnStartedAt = time.Now().Add(-time.Second)
	m.Update(homePromptStartedMsg{
		opened: threadOpenedMsg{
			readOK:    true,
			threadID:  "cc:fast",
			agent:     "claude",
			workspace: "/repo/modex",
			messages:  []ChatMessage{{ID: "u1", Role: "user", Text: "hi"}},
		},
		turnID: "turn-already-done",
	})
	if m.isBusy() || m.activeTurn != "" || m.pendingTurn {
		t.Fatalf("expected fast-completed Home launch NOT to wedge spinner, busy=%v active=%q pending=%v", m.isBusy(), m.activeTurn, m.pendingTurn)
	}

	// 2. Unspaced 120-char token wraps cleanly in frameless Surface0 user slab & Mantle composer without overflowing viewport width.
	longToken := strings.Repeat("a", 120)
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 24})
	m.messages = []ChatMessage{{ID: "u1", Role: "user", Text: longToken}}
	m.comp.SetText(longToken)
	view := m.View()
	plainView := ansi.Strip(view)
	lines := strings.Split(view, "\n")
	if len(lines) > 24 {
		t.Fatalf("expected wrapped long token NOT to overflow 24-row viewport, got %d rows", len(lines))
	}
	leadMarkerCount := 0
	for _, pl := range strings.Split(plainView, "\n") {
		if ansi.StringWidth(pl) > 50 {
			t.Fatalf("row exceeded viewport width 50 (%d): %q", ansi.StringWidth(pl), pl)
		}
		if strings.Contains(pl, "❯ aaaa") {
			leadMarkerCount++
		}
	}
	if leadMarkerCount != 2 {
		t.Fatalf("expected frameless ❯ lead on both user slab & composer wrapped tokens, count=%d\n%s", leadMarkerCount, plainView)
	}
	surfaceBg := strings.TrimSuffix(lipgloss.NewStyle().Background(colorSurface0).Render(" "), " \x1b[0m")
	mantleBg := strings.TrimSuffix(lipgloss.NewStyle().Background(colorMantle).Render(" "), " \x1b[0m")
	if !strings.Contains(view, surfaceBg) || !strings.Contains(view, mantleBg) {
		t.Fatalf("expected tonal Surface0 (%q) user slab and Mantle (%q) composer backgrounds", surfaceBg, mantleBg)
	}

	mdNarrow := renderMarkdown("        - "+longToken+"\n> *tiếng* quote", 16, colorBlue)
	if !strings.Contains(mdNarrow, "38;2;186;194;222mtiếng") {
		t.Fatalf("expected UTF-8 *italic* + blockquote subtext foreground, got %q", mdNarrow)
	}
	for _, ml := range strings.Split(ansi.Strip(mdNarrow), "\n") {
		if w := ansi.StringWidth(ml); w > 16 {
			t.Fatalf("narrow markdown line exceeded width 16 (%d): %q", w, ml)
		}
	}

	// 3. OpenCode Shift+Tab exits Plan mode via "build" (never "default"), and stale modeUpdatedMsg from another thread is ignored.
	fake := newFakeHubTransport("inst-oc-mode")
	defer fake.Close()
	var sentModes []any
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "threads/mode" {
			sentModes = append(sentModes, params["mode"])
			return json.RawMessage(`{"mode":"build"}`), nil
		}
		return json.RawMessage(`{"ok":true}`), nil
	}
	m.hub = fake
	m.connected = true
	m.agentID = "opencode"
	m.agents = []AgentInfo{{ID: "opencode", Ready: true, Capabilities: []string{"plan_mode"}}}
	m.threadID = "oc:1"
	m.mode = "plan"
	m.planMode = true
	m.availableModes = []string{"plan", "build"}
	_, stCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if stCmd == nil {
		t.Fatal("expected setModeCmd on Shift+Tab")
	}
	m.Update(stCmd())
	if len(sentModes) != 1 || sentModes[0] != "build" || m.planMode {
		t.Fatalf("expected OpenCode Shift+Tab to exit plan via 'build', sent=%+v planMode=%v", sentModes, m.planMode)
	}

	// Switch to oc:2 then receive late modeUpdatedMsg for oc:1 -> must be ignored.
	m.threadID = "oc:2"
	m.mode = "plan"
	m.planMode = true
	m.Update(modeUpdatedMsg{threadID: "oc:1", mode: "default"})
	if m.mode != "plan" || !m.planMode {
		t.Fatalf("expected stale modeUpdatedMsg for oc:1 ignored on oc:2, got mode=%q plan=%v", m.mode, m.planMode)
	}

	// 4. Rapid option change A -> B -> C followed by late A->B failure must NOT revert C back to A.
	m.modelID = "model-c"
	m.Update(optionUpdatedMsg{threadID: "oc:2", optionID: "model", prevValue: "model-a", value: "model-b", err: errors.New("late fail")})
	if m.modelID != "model-c" {
		t.Fatalf("expected late failure for model-b NOT to clobber model-c, got %q", m.modelID)
	}
}

func TestTUITranscriptCacheAndHistoryToolFolding(t *testing.T) {
	fake := newFakeHubTransport("inst-perf")
	defer fake.Close()

	// Build a heavy threads/read payload with 500 x 2KB command stdout items, mixed web/agent_activity
	// activity_item schemas, reasoning, file_change, 30 assistant markdown replies, and 10 user prompts.
	bigStdout := strings.Repeat("RAW_STDOUT_DO_NOT_LEAK_LINE\n", 80)
	wireMsgs := make([]map[string]any, 0, 550)
	for i := 0; i < 10; i++ {
		wireMsgs = append(wireMsgs, map[string]any{
			"id":   fmt.Sprintf("u-%d", i),
			"role": "user",
			"text": fmt.Sprintf("Prompt #%d check **perf**", i),
		})
		for c := 0; c < 50; c++ {
			wireMsgs = append(wireMsgs, map[string]any{
				"id":        fmt.Sprintf("cmd-%d-%d", i, c),
				"role":      "command",
				"command":   "go test ./pkg",
				"status":    "completed",
				"exit_code": 0,
				"text":      bigStdout,
			})
		}
		wireMsgs = append(wireMsgs,
			map[string]any{"id": fmt.Sprintf("fc-%d", i), "role": "file_change", "status": "completed", "changes": []map[string]string{{"path": "internal/tui/model.go"}}},
			map[string]any{"id": fmt.Sprintf("wb-%d", i), "role": "web", "activity_item": map[string]any{"action": map[string]any{"type": "search", "query": "bubbletea cache"}}},
			map[string]any{"id": fmt.Sprintf("aa-%d", i), "role": "agent_activity", "activity_item": map[string]any{"action": "completed", "targets": []map[string]string{{"id": "sub1", "label": "Reviewer"}}}},
			map[string]any{"id": fmt.Sprintf("rs-%d", i), "role": "reasoning", "text": "Checking layout cache keys carefully"},
			map[string]any{"id": fmt.Sprintf("rs-empty-%d", i), "role": "reasoning", "text": "   "},
		)
		for a := 0; a < 3; a++ {
			wireMsgs = append(wireMsgs, map[string]any{
				"id":   fmt.Sprintf("a-%d-%d", i, a),
				"role": "assistant",
				"text": fmt.Sprintf("Assistant reply %d.%d with `inline_code` and **bold** text.", i, a),
			})
		}
	}
	readBytes, err := json.Marshal(map[string]any{"active_turn": false, "messages": wireMsgs})
	if err != nil {
		t.Fatalf("marshal heavy history: %v", err)
	}
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "threads/read" {
			return readBytes, nil
		}
		return json.RawMessage(`{"ok":true}`), nil
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})

	opened := openThreadSnapshot(context.Background(), fake, AgentInfo{ID: "codex", Ready: true}, "cx:heavy", "/repo/modex", false, nil)
	m.Update(opened)

	// Vibe view must hide completed tools cleanly without leaking raw command stdout; Tech shows collapsed summary.
	initialView := ansi.Strip(m.View())
	if strings.Contains(initialView, "RAW_STDOUT_DO_NOT_LEAK_LINE") {
		t.Fatal("raw command stdout leaked into Vibe transcript")
	}
	if strings.Contains(initialView, "steps completed") {
		t.Fatalf("expected completed steps hidden in Vibe view, got:\n%s", initialView)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	techFolded := ansi.Strip(m.View())
	if !strings.Contains(techFolded, "steps completed") || strings.Contains(techFolded, "RAW_STDOUT_DO_NOT_LEAK_LINE") {
		t.Fatalf("expected collapsed step summary in Tech view without raw stdout, got:\n%s", techFolded)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	_ = m.View()

	// Simulate 30+ Vietnamese IME keystrokes (including Backspace bursts) -> ZERO transcript message re-renders.
	initialRenders := m.txCache.renderCount
	for _, r := range "tiếng việt" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m.View()
	}
	for i := 0; i < 4; i++ {
		m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
		m.View()
	}
	for _, r := range "việt cực mượt không lag!" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
		m.View()
	}
	if m.comp.Text() != "tiếng việt cực mượt không lag!" {
		t.Fatalf("unexpected Vietnamese composer text: %q", m.comp.Text())
	}
	if m.txCache.renderCount != initialRenders {
		t.Fatalf("expected ZERO transcript message re-renders during typing, got %d -> %d", initialRenders, m.txCache.renderCount)
	}

	// Active turn tool running in Vibe stays calm inside transcript (no above-composer activity bar),
	// renders animated pulse + esc interrupt below the composer, and deltas re-render only 1 message.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 10, Event: "turn/started", Params: json.RawMessage(`{"threadId":"cx:heavy","turn":{"id":"t-stream"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 11, Event: "item/started", Params: json.RawMessage(`{"threadId":"cx:heavy","item":{"id":"cmd-live","type":"commandExecution","command":"golangci-lint run"}}`)}})
	liveView := ansi.Strip(m.View())
	if !strings.Contains(liveView, "Working · 1 step (1 command)") || strings.Contains(liveView, "golangci-lint run") || !strings.Contains(liveView, "esc interrupt") {
		t.Fatalf("expected calm Vibe Working summary (no dimmed command detail) and below-composer esc interrupt, got:\n%s", liveView)
	}
	rendersBeforeDelta := m.txCache.renderCount
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 12, Event: "item/completed", Params: json.RawMessage(`{"threadId":"cx:heavy","item":{"id":"cmd-live","type":"commandExecution","command":"golangci-lint run"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 13, Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"cx:heavy","itemId":"a-live","delta":"Streamed delta"}`)}})
	streamView := ansi.Strip(m.View())
	if !strings.Contains(streamView, "Streamed delta") || !strings.Contains(streamView, "Working · 1 step") {
		t.Fatalf("expected streamed assistant delta and calm step count, got:\n%s", streamView)
	}
	if m.txCache.renderCount != rendersBeforeDelta+1 {
		t.Fatalf("expected only 1 streaming message re-rendered on delta, got %d -> %d", rendersBeforeDelta, m.txCache.renderCount)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 14, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"cx:heavy","turn":{"status":"completed"}}`)}})

	// Toggle Tech mode (Ctrl+D) -> starts collapsed; Ctrl+O expands clean '$ golangci-lint run' row without stdout blobs.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	techCollapsed := ansi.Strip(m.View())
	if !strings.Contains(techCollapsed, "1 step completed") || strings.Contains(techCollapsed, "$ golangci-lint run") {
		t.Fatalf("expected collapsed Tech step summary before Ctrl+O, got:\n%s", techCollapsed)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	techView := ansi.Strip(m.View())
	if !strings.Contains(techView, "$ golangci-lint run") || strings.Contains(techView, "RAW_STDOUT_DO_NOT_LEAK_LINE") {
		t.Fatalf("unexpected Tech view after Ctrl+O expand:\n%s", techView)
	}
}

func TestTUISessionSwitchLoadingCancelAndAsyncHydration(t *testing.T) {
	fake := newFakeHubTransport("inst-async")
	defer fake.Close()

	var cmdCalls, modelCalls, statusCalls int
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/read":
			return json.RawMessage(`{"active_turn":false,"messages":[{"id":"u1","role":"user","text":"hello async"}]}`), nil
		case "threads/status":
			statusCalls++
			return json.RawMessage(`{
				"session":{
					"model":"opencode-go/deepseek-v4-pro",
					"collaboration_mode":"builder",
					"available_modes":[{"id":"builder","label":"builder"},{"id":"plan","label":"Plan"}]
				},
				"rate_limits":{"limitId":"opencode","planType":"OpenCode Go","primary":{"usedPercent":10,"windowDurationMins":300}}
			}`), nil
		case "models/list":
			modelCalls++
			return json.RawMessage(`{"data":[{"id":"opencode-go/deepseek-v4-pro","displayName":"DeepSeek V4 Pro","isDefault":true}]}`), nil
		case "threads/commands":
			cmdCalls++
			return json.RawMessage(`{"available":true,"commands":[{"name":"review","description":"Code review","kind":"command"}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	ocAgent := AgentInfo{
		ID:           "opencode",
		Label:        "OpenCode",
		Ready:        true,
		Capabilities: []string{"session_status", "plan_mode", "slash_commands", "requires_start_model"},
	}
	m.agents = []AgentInfo{ocAgent}
	m.sessions = []SessionItem{
		{ID: "oc:s1", Agent: "opencode", Title: "Fast Switch Chat", Workspace: "/repo/modex"},
		{ID: "oc:s2", Agent: "opencode", Title: "Warm Cache Chat", Workspace: "/repo/modex"},
	}

	// 1. Open Session Picker -> Enter starts transparent Loading Screen; typing is ignored and Esc cancels.
	m.overlay = OverlaySessionPicker
	m.ovSelected = 0
	_, openCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.loadingThread != "oc:s1" || !m.isBusy() {
		t.Fatalf("expected active loading screen for oc:s1, loading=%q busy=%v", m.loadingThread, m.isBusy())
	}
	loadView := m.View()
	if !strings.Contains(ansi.Strip(loadView), "Opening Fast Switch Chat") || !strings.Contains(ansi.Strip(loadView), "esc cancel") {
		t.Fatalf("unexpected loading view:\n%s", loadView)
	}
	if strings.Contains(loadView, "48;2;30;30;46") {
		t.Fatal("loading view must preserve transparent terminal glass")
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("xyz")})
	if m.comp.Text() != "" {
		t.Fatalf("expected typing ignored during loading screen, got %q", m.comp.Text())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.loadingThread != "" || !strings.Contains(m.toast, "Cancelled") {
		t.Fatalf("expected Esc to cancel loading, loading=%q toast=%q", m.loadingThread, m.toast)
	}
	// Run stale openCmd result -> must be ignored cleanly.
	for _, rmsg := range runTeaBatchAndCollect(openCmd) {
		m.Update(rmsg)
	}
	if m.threadID != "" {
		t.Fatalf("expected cancelled late open ignored, got threadID=%q", m.threadID)
	}

	// 2. Open oc:s1 cleanly: Stage 1 skips blocking on threads/status, models/list, threads/commands.
	m.overlay = OverlaySessionPicker
	m.ovSelected = 0
	_, openCmd1 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	var stage1Msg threadOpenedMsg
	for _, rmsg := range runTeaBatchAndCollect(openCmd1) {
		if om, ok := rmsg.(threadOpenedMsg); ok {
			stage1Msg = om
		}
	}
	if stage1Msg.threadID != "oc:s1" || cmdCalls != 0 || modelCalls != 0 || statusCalls != 0 {
		t.Fatalf("expected Stage 1 to open oc:s1 without blocking on status/models/commands, got tid=%q cmds=%d models=%d status=%d",
			stage1Msg.threadID, cmdCalls, modelCalls, statusCalls)
	}
	_, hydrateCmd := m.Update(stage1Msg)
	if hydrateCmd == nil {
		t.Fatal("expected Stage 2 hydrateThreadMetaCmd queued after Stage 1 open")
	}

	// Simulate user selecting a model before Stage 2 finishes -> userSetModel protects against overwrite.
	m.overlay = OverlayModelPicker
	m.models = []ModelInfo{{ID: "custom-model", DisplayName: "Custom Model"}}
	m.ovSelected = 0
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.modelID != "custom-model" || !m.userSetModel {
		t.Fatalf("expected user-chosen model set cleanly, got model=%q userSet=%v", m.modelID, m.userSetModel)
	}

	for _, rmsg := range runTeaBatchAndCollect(hydrateCmd) {
		m.Update(rmsg)
	}
	if cmdCalls != 1 || modelCalls != 1 || statusCalls != 1 {
		t.Fatalf("expected Stage 2 to fetch status/models/commands once concurrently, got status=%d models=%d cmds=%d",
			statusCalls, modelCalls, cmdCalls)
	}
	if len(m.availableModes) != 2 || m.availableModes[0] != "builder" || len(m.slashCmds) != 1 || m.usage == nil {
		t.Fatalf("expected hydrated object available_modes, slashCmds, and usage, got modes=%v cmds=%+v usage=%+v",
			m.availableModes, m.slashCmds, m.usage)
	}
	if m.modelID != "custom-model" {
		t.Fatalf("expected Stage 2 NOT to overwrite user-picked model 'custom-model', got %q", m.modelID)
	}

	// 3. Switch to oc:s2 -> models & slash commands served from warm cache (zero extra models/commands RPCs).
	m.overlay = OverlaySessionPicker
	m.ovSelected = 1
	_, openCmd2 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, rmsg := range runTeaBatchAndCollect(openCmd2) {
		_, h2 := m.Update(rmsg)
		if h2 != nil {
			for _, fmsg := range runTeaBatchAndCollect(h2) {
				m.Update(fmsg)
			}
		}
	}
	if m.threadID != "oc:s2" || modelCalls != 1 || cmdCalls != 1 {
		t.Fatalf("expected warm modelsCache & slashCache to avoid repeat calls, got tid=%q modelCalls=%d cmdCalls=%d",
			m.threadID, modelCalls, cmdCalls)
	}
}

func TestTUIUsageCommandSidebarSteeringAndComposerHeight(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prevProfile)
	})

	fake := newFakeHubTransport("inst-usage")
	defer fake.Close()

	var startTurnCalls, forceStatusCalls int
	var steerShouldFail bool
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/status":
			if params["force_reload"] == true {
				forceStatusCalls++
			}
			resets := time.Now().Add(2*time.Hour + 15*time.Minute).Unix()
			return json.RawMessage(fmt.Sprintf(`{
				"rate_limits":{
					"limitId":"antigravity",
					"limitName":"Gemini Models",
					"planType":"Google AI Ultra",
					"groups":[
						{
							"name":"Gemini Models",
							"primary":{"usedPercent":24,"windowDurationMins":300,"resetsAt":%d},
							"secondary":{"usedPercent":74,"windowDurationMins":10080,"resetsAt":%d}
						},
						{
							"name":"Claude and GPT models",
							"primary":{"usedPercent":0,"windowDurationMins":300},
							"secondary":{"usedPercent":0,"windowDurationMins":10080}
						}
					]
				},
				"token_usage":{
					"last":{"totalTokens":305455},
					"total":{"totalTokens":388084549},
					"modelContextWindow":1048576
				}
			}`, resets, resets)), nil
		case "turn/start":
			startTurnCalls++
			return json.RawMessage(`{"turn":{"id":"t1"}}`), nil
		case "turn/steer":
			if steerShouldFail {
				return nil, errors.New("Antigravity turn is unavailable for steering")
			}
			return json.RawMessage(`{"turnId":"t-live"}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", Detail: DetailVibe})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.agents = []AgentInfo{{
		ID:           "antigravity",
		Label:        "Antigravity",
		Ready:        true,
		Capabilities: []string{"session_options", "session_status", "context_usage", "steer"},
	}}
	m.agentID = "antigravity"
	m.threadID = "agy:u1"
	m.modelID = "gemini-pro-orchestrator"
	m.models = []ModelInfo{{ID: "gemini-pro-orchestrator", DisplayName: "Orchestrator"}}
	m.sessions = []SessionItem{{ID: "agy:u1", Agent: "antigravity", Title: "Usage Test", Workspace: "/repo/modex", UpdatedAt: time.Now().UnixMilli()}}

	// 1. Typing /usage handles command locally (NEVER calls turn/start) and opens OverlayUsage with force_reload.
	m.comp.SetText("/usage")
	_, usageCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if startTurnCalls != 0 || m.overlay != OverlayUsage {
		t.Fatalf("expected /usage to open OverlayUsage without calling turn/start, overlay=%v startCalls=%d", m.overlay, startTurnCalls)
	}
	for _, rmsg := range runTeaBatchAndCollect(usageCmd) {
		m.Update(rmsg)
	}
	if forceStatusCalls != 1 {
		t.Fatalf("expected /usage to query threads/status with force_reload=true, got %d", forceStatusCalls)
	}
	usageModal := ansi.Strip(m.View())
	if !strings.Contains(usageModal, "Google AI Ultra") ||
		!strings.Contains(usageModal, "Context") ||
		!strings.Contains(usageModal, "29%") ||
		!strings.Contains(usageModal, "Gemini Models") ||
		!strings.Contains(usageModal, "76% left") ||
		!strings.Contains(usageModal, "26% left") ||
		!strings.Contains(usageModal, "━") {
		t.Fatalf("unexpected OverlayUsage rendering:\n%s", usageModal)
	}

	// Esc closes OverlayUsage; Ctrl+B opens transparent sidebar showing separated USAGE bars and hairline at col sideW-1.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone {
		t.Fatalf("expected Esc to close OverlayUsage, got %v", m.overlay)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlB})
	sideW := m.sidebarWidth()
	m.comp.SetText("hi")
	chatWithSidebar := m.View()
	plainChat := ansi.Strip(chatWithSidebar)
	if !strings.Contains(plainChat, "USAGE") || !strings.Contains(plainChat, "Context 29%") || !strings.Contains(plainChat, "76%") || !strings.Contains(plainChat, "26%") || !strings.Contains(plainChat, "━") {
		t.Fatalf("expected compact separated USAGE quota bars in sidebar, got:\n%s", plainChat)
	}
	mantleBg := strings.TrimSuffix(lipgloss.NewStyle().Background(colorMantle).Render(" "), " \x1b[0m")
	chatRows := strings.Split(chatWithSidebar, "\n")
	if strings.Contains(chatRows[0], mantleBg) {
		t.Fatalf("expected transparent sidebar header row without opaque Mantle background: %q", chatRows[0])
	}
	for i, line := range chatRows {
		runes := []rune(ansi.Strip(line))
		if len(runes) <= sideW || runes[sideW-1] != '│' {
			t.Fatalf("row %d lost left sidebar hairline at col %d: %q", i, sideW-1, ansi.Strip(line))
		}
	}

	// Verify live thread/tokenUsage/updated updates Context % dynamically and composer keeps vertical breathing room.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "thread/tokenUsage/updated",
		Params: json.RawMessage(`{"threadId":"agy:u1","tokenUsage":{"last":{"totalTokens":524288},"modelContextWindow":1048576}}`),
	}})
	if !strings.Contains(ansi.Strip(m.View()), "Context 50%") {
		t.Fatalf("expected live thread/tokenUsage/updated to update sidebar Context to 50%%")
	}

	// Composer symmetry & multi-line Alt+Enter cursor alignment check:
	// 6 rows at rest (Horizon beam + top blank + 1 input + middle spacer + meta + bottom blank) and 2-space inner margins.
	m.comp.Clear()
	restView := m.comp.View(80, true, false, "Ask anything", nil, m.buildComposerMeta(false))
	restLines := strings.Split(ansi.Strip(restView), "\n")
	if len(restLines) != 6 {
		t.Fatalf("expected symmetrical 6-row Horizon composer at rest, got %d:\n%s", len(restLines), strings.Join(restLines, "\n"))
	}
	if strings.Trim(restLines[0], "─") != "" || ansi.StringWidth(restLines[0]) != 80 || strings.Contains(restLines[0], "━") {
		t.Fatalf("expected uniform 80-cell '─' Horizon Light Beam on row 0 without mixed heavy bars, got %q", restLines[0])
	}
	// Verify busy Horizon Beam sweeps bright highlight cleanly from left to right edge via monotonic beamTick.
	peakFgPrefix := strings.TrimSuffix(lipgloss.NewStyle().Foreground(lipgloss.Color("#cdd6f4")).Render("─"), "─\x1b[0m")
	beamLeft := renderHorizonBeam(60, true, true, false, 7)
	beamRight := renderHorizonBeam(60, true, true, false, 35)
	if strings.Trim(ansi.Strip(beamRight), "─") != "" || ansi.StringWidth(ansi.Strip(beamRight)) != 60 {
		t.Fatalf("expected uniform 60-cell busy Horizon Beam, got %q", ansi.Strip(beamRight))
	}
	leftIdx := strings.Index(beamLeft, peakFgPrefix)
	rightIdx := strings.LastIndex(beamRight, peakFgPrefix)
	if leftIdx < 0 || leftIdx >= len(beamLeft)/2 || rightIdx <= len(beamRight)/2 {
		t.Fatalf("expected busy Horizon Beam highlight to sweep from left to far-right edge (leftIdx=%d/%d rightIdx=%d/%d)", leftIdx, len(beamLeft), rightIdx, len(beamRight))
	}
	if !strings.HasPrefix(restLines[2], "  ❯  Ask anything") || !strings.HasSuffix(restLines[2], "  ") {
		t.Fatalf("expected symmetrical 2-space horizontal inner margins on input row with ❯ lead, got %q", restLines[2])
	}
	if !strings.HasPrefix(restLines[4], "  ▲ Antigravity") || !strings.HasSuffix(restLines[4], "shift+tab mode · /model  ") {
		t.Fatalf("expected symmetrical 2-space left/right inner margins on meta row without duplicate ctrl+p hint, got %q", restLines[4])
	}
	m.comp.SetText("long first line exceeding forty characters here\nshort")
	multiRaw := m.comp.View(80, true, false, "Ask anything", nil, m.buildComposerMeta(false))
	multiLines := strings.Split(multiRaw, "\n")
	wantCursor := lipgloss.NewStyle().Background(colorBlue).Foreground(colorCrust).Render(" ")
	if len(multiLines) < 7 || !strings.Contains(multiLines[3], "short\x1b[0m"+wantCursor) {
		t.Fatalf("expected cursor block immediately adjacent to 'short' without trailing-space float on Alt+Enter line 2, got:\n%q", multiLines[3])
	}
	if strings.Contains(multiLines[3], "short   ") {
		t.Fatalf("floating right-padded spaces detected between 'short' and cursor on multiline input: %q", multiLines[3])
	}

	// Regression checks for hardwrap cursor, space-boundary cursor, empty line, '\n' cursor, UTF-8 Vietnamese, and viewport up-scroll.
	curBgPrefix := strings.TrimSuffix(wantCursor, " \x1b[0m")
	hasAccentCursor := func(line, expectedCh string) bool {
		return strings.Contains(line, curBgPrefix+expectedCh+"\x1b[0m")
	}
	assertComposerWidth := func(raw string, wantW int) []string {
		lines := strings.Split(raw, "\n")
		for idx, l := range lines {
			if gw := ansi.StringWidth(ansi.Strip(l)); gw != wantW {
				t.Fatalf("composer row %d width=%d != %d: %q", idx, gw, wantW, ansi.Strip(l))
			}
		}
		return lines
	}
	// Width 20 -> bodyW=20 -> innerW=16 -> inputInnerW=14 (after "❯ " lead).
	m.comp.SetText("abcdefghij1234") // exact inputInnerW boundary, cursor at col 14
	hwLines := assertComposerWidth(m.comp.View(20, true, false, "", nil, m.buildComposerMeta(false)), 20)
	if len(hwLines) < 7 || !hasAccentCursor(hwLines[3], " ") {
		t.Fatalf("expected cursor wrapped onto row 3 at exact hardwrap boundary inputInnerW=14, got:\n%q", hwLines)
	}
	m.comp.SetText("abcdefghij1234zxc")
	m.comp.cursor = 14 // cursor sits on 'z' at wrapped boundary
	hwMid := assertComposerWidth(m.comp.View(20, true, false, "", nil, m.buildComposerMeta(false)), 20)
	if !hasAccentCursor(hwMid[3], "z") {
		t.Fatalf("expected cursor on 'z' at hardwrap row 3, got:\n%q", hwMid[3])
	}
	m.comp.SetText("1234567890 abcdefgh")
	m.comp.cursor = 10 // cursor sits directly on separating space at word-wrap boundary
	spWrap := assertComposerWidth(m.comp.View(20, true, false, "", nil, m.buildComposerMeta(false)), 20)
	if !hasAccentCursor(spWrap[2], " ") {
		t.Fatalf("expected cursor preserved on word-wrap space at col 10, got:\n%q", spWrap[2])
	}
	m.comp.SetText("first\n\nlast")
	m.comp.cursor = 6 // empty middle line
	empLine := assertComposerWidth(m.comp.View(40, true, false, "", nil, m.buildComposerMeta(false)), 40)
	if !hasAccentCursor(empLine[3], " ") {
		t.Fatalf("expected cursor on empty middle line, got:\n%q", empLine[3])
	}
	m.comp.SetText("abc\ndef")
	m.comp.cursor = 3 // directly on '\n'
	nlLine := assertComposerWidth(m.comp.View(40, true, false, "", nil, m.buildComposerMeta(false)), 40)
	if !strings.Contains(nlLine[2], "abc\x1b[0m"+wantCursor) {
		t.Fatalf("expected cursor immediately after 'abc' when cursor sits on '\\n', got:\n%q", nlLine[2])
	}
	m.comp.SetText("tiếng việt cực mượt mà")
	m.comp.cursor = 6 // mid-line UTF-8 Vietnamese near inputInnerW=14
	viLine := assertComposerWidth(m.comp.View(20, true, false, "", nil, m.buildComposerMeta(false)), 20)
	if !hasAccentCursor(viLine[2], "v") {
		t.Fatalf("expected UTF-8 Vietnamese mid-line cursor on 'v', got:\n%q", viLine[2])
	}
	// Long multiline prompt (7 lines) with MaxInputLines=3: moving cursor to Home shows row 0 cursor.
	m.comp.SetText("top0\nl1\nl2\nl3\nl4\nl5\nbot6")
	m.comp.Home()
	sliceMeta := m.buildComposerMeta(false)
	sliceMeta.MaxInputLines = 3
	upView := assertComposerWidth(m.comp.View(40, true, false, "", nil, sliceMeta), 40)
	if !hasAccentCursor(upView[2], "t") || strings.Contains(ansi.Strip(strings.Join(upView, "\n")), "bot6") {
		t.Fatalf("expected viewport window to scroll up with cursor to line 0 ('top0'), got:\n%s", ansi.Strip(strings.Join(upView, "\n")))
	}

	// 2. Esc sets m.stoppingTurn and blocks accidental steering while turn is cancelling, preserving draft!
	m.sidebarOpen = false
	m.activeTurn = "t-live"
	_, intCmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if !m.stoppingTurn || intCmd == nil {
		t.Fatalf("expected Esc during activeTurn to mark stoppingTurn and invoke interruptCmd, stopping=%v cmd=%v", m.stoppingTurn, intCmd)
	}
	if !strings.Contains(ansi.Strip(m.View()), "Stopping turn…") {
		t.Fatalf("expected 'Stopping turn…' visible immediately after Esc")
	}
	m.comp.SetText("wait draft while stopping")
	_, blockedSteerCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if blockedSteerCmd != nil || m.comp.Text() != "wait draft while stopping" {
		t.Fatalf("expected Enter blocked & draft preserved while stoppingTurn, cmd=%v text=%q", blockedSteerCmd, m.comp.Text())
	}

	// 3. Even when steering is rejected by host, both typed prompt and queued attachment restore cleanly.
	m.stoppingTurn = false
	steerShouldFail = true
	m.attachments = []AttachmentItem{{Path: "/tmp/shot.png", Kind: "image", Name: "shot.png"}}
	m.comp.SetText("steer draft")
	_, failSteerCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, rmsg := range runTeaBatchAndCollect(failSteerCmd) {
		m.Update(rmsg)
	}
	if m.comp.Text() != "steer draft" || len(m.attachments) != 1 {
		t.Fatalf("expected failed steer to restore BOTH draft text and attachments, got text=%q atts=%+v", m.comp.Text(), m.attachments)
	}
}

func TestTUIReviewGapUsageIsolationInterruptResumeWebPlanAndNarrowModal(t *testing.T) {
	fake := newFakeHubTransport("inst-gaps")
	defer fake.Close()

	var statusWS []any
	var resumeCount, statusAttempts int
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/status":
			statusWS = append(statusWS, params["workspace"])
			statusAttempts++
			if params["thread_id"] == "cx:reopen" && resumeCount == 0 {
				return nil, errors.New("session_not_owned: reload session")
			}
			return json.RawMessage(`{
				"session":{"model":"gpt-5-codex","collaboration_mode":"default"},
				"rate_limits":{"limitId":"codex","planType":"Plus","primary":{"usedPercent":40,"windowDurationMins":300},"credits":{"remaining":0}},
				"token_usage":{"last":{"totalTokens":4096},"modelContextWindow":16384}
			}`), nil
		case "threads/resume":
			resumeCount++
			return json.RawMessage(`{"ok":true}`), nil
		case "turn/interrupt":
			return nil, errors.New("Antigravity turn is no longer active")
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	// 1. Home /usage uses session's own workspace, strips ContextTokens on Home, and guards stale gen & agent switches.
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 48, Height: 24})
	if m.openGen == 0 {
		t.Fatal("expected initial openGen >= 1")
	}
	m.agents = []AgentInfo{
		{ID: "claude", Label: "Claude", Ready: true, Capabilities: []string{"session_status"}},
		{ID: "codex", Label: "Codex", Ready: true, Capabilities: []string{"session_status", "context_usage"}},
	}
	m.agentID = "claude"
	m.sessions = []SessionItem{{ID: "cc:other-wt", Agent: "claude", Workspace: "/repo/other-worktree", UpdatedAt: 1000}}

	m.comp.SetText("/usage")
	_, uCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.sessions) == 0 || uCmd == nil {
		t.Fatal("expected /usage command")
	}
	// User presses Esc + Shift+Tab to switch Home agent to Codex before Home usage returns.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.usageLoading || m.usageErr != "" {
		t.Fatalf("expected cycleHomeAgent to clear usageLoading and usageErr immediately, loading=%v err=%q", m.usageLoading, m.usageErr)
	}
	for _, rmsg := range runTeaBatchAndCollect(uCmd) {
		m.Update(rmsg)
	}
	wantWS := "/repo/other-worktree"
	if len(statusWS) != 1 || statusWS[0] != wantWS {
		t.Fatalf("expected Home /usage to pass session's workspace %q, got %v", wantWS, statusWS)
	}
	if m.agentID != "codex" || (m.usage != nil && m.usage.LimitID == "codex" && m.usage.ContextTokens != nil) {
		t.Fatalf("unexpected Home state after agent switch during stale usageLoadedMsg: agent=%q usage=%+v", m.agentID, m.usage)
	}
	// Same-agent Home usage strips ContextTokens so Home never shows unopened session context.
	m.Update(usageLoadedMsg{
		gen:   m.openGen,
		agent: "codex",
		usage: &SessionUsage{LimitID: "codex", PlanType: "Plus", ContextTokens: ptrInt64(999), ContextWindow: ptrInt64(4096)},
	})
	if m.usage == nil || m.usage.ContextTokens != nil || m.usage.PlanType != "Plus" {
		t.Fatalf("expected Home usage to preserve quota PlanType while stripping ContextTokens, got %+v", m.usage)
	}

	// 2. Narrow OverlayUsage (48x24) shows Credits 0.00 cleanly without row wrapping, and height <= 24 keeps composer compact.
	m.overlay = OverlayUsage
	m.Update(usageLoadedMsg{
		gen:   m.openGen,
		agent: "codex",
		usage: &SessionUsage{
			LimitID:          "codex",
			PlanType:         "Plus",
			CreditsRemaining: ptrFloat64(0),
			Primary:          &RateLimitWindow{UsedPercent: ptrFloat64(40), WindowDurationMins: ptrInt64(300), ResetsAt: ptrInt64(time.Now().Add(90 * time.Minute).Unix())},
		},
	})
	narrowModal := ansi.Strip(m.View())
	if !strings.Contains(narrowModal, "Credits remaining: 0.00") || !strings.Contains(narrowModal, "60% left") {
		t.Fatalf("expected 0.00 credits and 60%% quota row on narrow modal:\n%s", narrowModal)
	}
	for i, row := range strings.Split(narrowModal, "\n") {
		if rw := ansi.StringWidth(row); rw > 48 {
			t.Fatalf("narrow OverlayUsage row %d exceeded width 48 (%d): %q", i, rw, row)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if meta := m.buildComposerMeta(false); meta.MinInputLines != 1 || meta.MaxInputLines != 4 {
		t.Fatalf("expected compact composer limits on height <= 24, got %+v", meta)
	}

	// 3. Reopened Codex thread recovers automatically from session_not_owned in refreshUsageCmd(false).
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.threadID = "cx:reopen"
	m.agentID = "codex"
	postTurnUsageCmd := m.handleHubEvent(supervisor.HubEvent{
		Event:  "turn/completed",
		Params: json.RawMessage(`{"threadId":"cx:reopen","turn":{"status":"completed"}}`),
	})
	if postTurnUsageCmd == nil {
		t.Fatal("expected post-turn refreshUsageCmd")
	}
	m.Update(postTurnUsageCmd())
	if resumeCount != 1 || statusAttempts < 2 || m.usage == nil || m.usage.ContextTokens == nil {
		t.Fatalf("expected session_not_owned -> threads/resume -> threads/status recovery, resume=%d status=%d usage=%+v",
			resumeCount, statusAttempts, m.usage)
	}

	// 4. Live account/rateLimits/updated caches quota and tokenUsage: null clears Context on compaction.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "account/rateLimits/updated",
		Params: json.RawMessage(`{"rateLimits":{"limitId":"codex","primary":{"usedPercent":15,"windowDurationMins":300}}}`),
	}})
	if m.usage == nil || m.usage.Primary == nil || m.usage.Primary.UsedPercent == nil || *m.usage.Primary.UsedPercent != 15 {
		t.Fatalf("expected account/rateLimits/updated to update live quota, got %+v", m.usage)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "thread/tokenUsage/updated",
		Params: json.RawMessage(`{"threadId":"cx:reopen","tokenUsage":null}`),
	}})
	if m.usage.ContextTokens != nil || m.usage.Primary == nil {
		t.Fatalf("expected compaction tokenUsage:null to clear context while preserving quota, got %+v", m.usage)
	}

	// 5. interruptCmd clears activeTurn/stoppingTurn on "turn is no longer active", and stale cross-thread rpcNoticeMsg is ignored.
	m.activeTurn = "turn-ended"
	_, escCmd := m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	m.Update(escCmd())
	if m.activeTurn != "" || m.stoppingTurn {
		t.Fatalf("expected 'turn is no longer active' to clear activeTurn and stoppingTurn, active=%q stop=%v", m.activeTurn, m.stoppingTurn)
	}
	m.stoppingTurn = true
	m.Update(rpcNoticeMsg{restoreGen: m.openGen + 99, restoreThreadID: "other:thread", text: "stale error", isError: true, clearStopping: true})
	if !m.stoppingTurn {
		t.Fatal("expected stale cross-gen/cross-thread rpcNoticeMsg to be ignored")
	}
	m.stoppingTurn = false

	// 6. decodeHistoryMessages handles Claude web_search and Codex plan; userSetMode blocks Stage 2 overwrite.
	var wire historyWirePayload
	if err := json.Unmarshal([]byte(`{"messages":[
		{"id":"w1","role":"web_search","query":"golang slice clear","status":"completed"},
		{"id":"p1","role":"plan","text":"## Plan Step\nDo thing safely"}
	]}`), &wire); err != nil {
		t.Fatalf("unmarshal test history: %v", err)
	}
	decoded := decodeHistoryMessages(wire.Messages)
	if len(decoded) != 1 || len(decoded[0].Tools) != 1 || !strings.Contains(decoded[0].Tools[0].Title, "golang slice clear") || !strings.Contains(decoded[0].Text, "Plan Step") {
		t.Fatalf("expected web_search folded into tool and plan rendered cleanly, got %+v", decoded)
	}

	m.threadID = "oc:1"
	m.agentID = "opencode"
	m.mode = "plan"
	m.planMode = true
	m.userSetMode = true
	m.Update(threadMetaHydratedMsg{gen: m.openGen, threadID: "oc:1", agent: "opencode", mode: "builder"})
	if m.mode != "plan" || !m.planMode {
		t.Fatalf("expected userSetMode to prevent Stage 2 mode overwrite, got mode=%q plan=%v", m.mode, m.planMode)
	}

	// 7. Cancelling initial --thread launch returns cleanly to Home rather than a ghost unhydrated thread.
	m.hasOpenedThread = false
	m.threadID = "cx:boot"
	m.beginThreadLoading("codex", "cx:boot", "Boot Thread")
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.threadID != "" || m.loadingThread != "" {
		t.Fatalf("expected cancelling initial --thread launch to reset to Home, got tid=%q loading=%q", m.threadID, m.loadingThread)
	}
}

func TestTUIBelowComposerPulseStructuredToolsZeroReparseGuardAndModals(t *testing.T) {
	fake := newFakeHubTransport("inst-ux2")
	defer fake.Close()

	var modeSetCalls, optSetCalls int
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/mode":
			modeSetCalls++
			return json.RawMessage(`{"mode":"plan"}`), nil
		case "threads/options/set":
			optSetCalls++
			return json.RawMessage(`{"ok":true}`), nil
		case "turn/interrupt":
			return json.RawMessage(`{"ok":true}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.agents = []AgentInfo{{
		ID:           "antigravity",
		Label:        "Antigravity",
		Ready:        true,
		Capabilities: []string{"plan_mode", "session_options"},
	}}
	m.agentID = "antigravity"
	m.threadID = "agy:ux2"
	m.models = []ModelInfo{
		{ID: "gemini-pro-orchestrator", DisplayName: "Orchestrator", IsDefault: true},
		{ID: "claude-sonnet-4-6", DisplayName: "Claude Sonnet 4.6"},
	}
	m.modelID = "gemini-pro-orchestrator"
	m.mode = "default"
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	m.messages = []ChatMessage{
		{ID: "u0", Role: "user", Text: "First prompt"},
		{ID: "a0", Role: "assistant", Text: "Toolless **reply** that stays cached on Ctrl+D."},
	}

	// 1. Check composer baseline row while idle.
	idleLines := strings.Split(ansi.Strip(m.View()), "\n")
	findComposerBounds := func(lines []string) (first, last int) {
		first, last = -1, -1
		metaIdx := -1
		for i, l := range lines {
			if strings.Contains(l, "shift+tab mode · /model") {
				metaIdx = i
				last = i + 1
			}
		}
		for i := metaIdx - 1; i >= 0; i-- {
			trimmed := strings.TrimSpace(lines[i])
			if trimmed != "" && strings.Trim(trimmed, "─") == "" {
				first = i
				break
			}
		}
		return first, last
	}
	idleFirst, idleLast := findComposerBounds(idleLines)
	if idleFirst < 0 || idleLast <= idleFirst {
		t.Fatalf("expected Horizon composer slab bounds in idle view:\n%s", strings.Join(idleLines, "\n"))
	}

	// 2. Start turn -> animated pulse & esc interrupt appear STRICTLY BELOW composer with invariant composer position,
	//    and live reasoning + structured tools render inside transcript.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 1, Event: "turn/started", Params: json.RawMessage(`{"threadId":"agy:ux2","turn":{"id":"turn-1"}}`)}})
	busyIdleView := ansi.Strip(m.View())
	busyLines := strings.Split(busyIdleView, "\n")
	busyFirst, busyLast := findComposerBounds(busyLines)
	if busyFirst != idleFirst || busyLast != idleLast {
		t.Fatalf("expected invariant composer vertical bounds idle=(%d,%d) vs busy=(%d,%d)", idleFirst, idleLast, busyFirst, busyLast)
	}
	if !strings.Contains(busyIdleView, "Thinking…") {
		t.Fatalf("expected calm in-transcript Thinking indicator before tool events, got:\n%s", busyIdleView)
	}
	interruptRow := -1
	for i, l := range busyLines {
		if strings.Contains(l, "esc interrupt") {
			interruptRow = i
		}
	}
	if interruptRow <= busyLast {
		t.Fatalf("expected esc interrupt pulse BELOW composer (row > %d), found at row %d:\n%s", busyLast, interruptRow, busyIdleView)
	}
	m.stoppingTurn = true
	stopLines := strings.Split(ansi.Strip(m.View()), "\n")
	stopRow := -1
	for i, l := range stopLines {
		if strings.Contains(l, "Stopping turn…") {
			stopRow = i
		}
	}
	if stopRow <= busyLast {
		t.Fatalf("expected Stopping turn pulse BELOW composer (row > %d), found at row %d", busyLast, stopRow)
	}
	m.stoppingTurn = false

	// 3. Mid-turn mode/option changes MUST block RPC, NOT append errors to m.messages, and show floating warning notice.
	msgCountBefore := len(m.messages)
	_, stCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if stCmd == nil {
		t.Fatal("expected notice expire timer cmd on blocked Shift+Tab")
	}
	m.comp.SetText("/mode plan")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.overlay = OverlayModePicker
	m.ovSelected = 1
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.overlay = OverlayModelPicker
	m.ovSelected = 1
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if modeSetCalls != 0 || optSetCalls != 0 {
		t.Fatalf("expected ZERO mode/option RPC calls while turn active, got mode=%d opt=%d", modeSetCalls, optSetCalls)
	}
	if len(m.messages) != msgCountBefore {
		t.Fatalf("expected ZERO error messages appended into transcript during active turn, got %d -> %d", msgCountBefore, len(m.messages))
	}
	noticeView := ansi.Strip(m.View())
	if !strings.Contains(noticeView, "Cannot change") || !strings.Contains(noticeView, "press Esc to stop first") {
		t.Fatalf("expected floating warning banner above composer, got:\n%s", noticeView)
	}

	// Stale RPC failures route to floating banner (never transcript error spam) and auto-expire via noticeExpireMsg.
	staleSeq := m.noticeSeq
	m.Update(modeUpdatedMsg{threadID: "agy:ux2", mode: "plan", err: errors.New("session is unavailable for changing options")})
	if len(m.messages) != msgCountBefore || !strings.Contains(ansi.Strip(m.View()), "Mode update failed") {
		t.Fatalf("expected modeUpdatedMsg error routed to single floating banner, msgs=%d", len(m.messages))
	}
	m.Update(noticeExpireMsg{seq: staleSeq})
	if m.noticeText == "" {
		t.Fatal("stale noticeExpireMsg sequence must not dismiss newer notice")
	}
	m.Update(noticeExpireMsg{seq: m.noticeSeq})
	if m.noticeText != "" {
		t.Fatalf("matching noticeExpireMsg should clear floating notice, got %q", m.noticeText)
	}

	// 4. Structured live reasoning, read, search, shell command, completed-only fileChange, and Markdown zero-reparse check.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 2, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"r1","type":"reasoning"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 3, Event: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"threadId":"agy:ux2","itemId":"r1","delta":"Checking modal alignment in overlays.go"}`)}})
	thinkRailView := ansi.Strip(m.View())
	if !strings.Contains(thinkRailView, "● Thinking…") || strings.Contains(thinkRailView, "Checking modal alignment") {
		t.Fatalf("expected calm Thinking… without dimmed detail rail in Vibe mode, got:\n%s", thinkRailView)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 4, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"r1","type":"reasoning"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 5, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"c-read","type":"commandExecution","command":"cat internal/tui/overlays.go","commandActions":[{"type":"read","path":"internal/tui/overlays.go"}]}}`)}})
	readVibeView := ansi.Strip(m.View())
	if !strings.Contains(readVibeView, "Working · 2 steps (1 thought, 1 read)") || strings.Contains(readVibeView, "→ Read internal/tui/overlays.go") {
		t.Fatalf("expected calm Working summary without dimmed step rail in Vibe mode, got:\n%s", readVibeView)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 6, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"c-read","type":"commandExecution","command":"cat internal/tui/overlays.go","commandActions":[{"type":"read","path":"internal/tui/overlays.go"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 7, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"c-sh","type":"commandExecution","command":"go test ./internal/tui/..."}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 8, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"c-sh","type":"commandExecution","command":"go test ./internal/tui/..."}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 9, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"w1","type":"webSearch","query":"bubbletea lipgloss"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 10, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"f1","type":"fileChange","changes":[{"path":"internal/tui/overlays.go"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 11, Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"agy:ux2","itemId":"a1","delta":"All **checked** with ` + "`clean`" + ` code."}`)}})

	// While a running command spins on 90ms ticks, existing markdown must NOT be re-parsed.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 12, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"c-spin","type":"commandExecution","command":"sleep 1"}}`)}})
	m.View()
	mdBeforeSpin := m.txCache.mdRenderCount
	for s := 0; s < 4; s++ {
		m.Update(spinnerTickMsg{})
		m.View()
	}
	if m.txCache.mdRenderCount != mdBeforeSpin {
		t.Fatalf("expected 0 markdown reparses on spinner ticks, got %d -> %d", mdBeforeSpin, m.txCache.mdRenderCount)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 13, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","item":{"id":"c-spin","type":"commandExecution","command":"sleep 1"}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 14, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"agy:ux2","turn":{"id":"turn-1","status":"completed"}}`)}})

	vibeDone := ansi.Strip(m.View())
	if strings.Contains(vibeDone, "steps completed") || strings.Contains(vibeDone, "go test ./internal/tui/...") {
		t.Fatalf("expected completed Vibe steps completely hidden, got:\n%s", vibeDone)
	}

	// Toggle Ctrl+D to Tech (collapsed by default): ONLY messages with tools re-render, markdown is NOT reparsed!
	rendersBeforeToggle := m.txCache.renderCount
	mdBeforeToggle := m.txCache.mdRenderCount
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	techCollapsed := ansi.Strip(m.View())
	if m.txCache.mdRenderCount != mdBeforeToggle {
		t.Fatalf("expected ZERO markdown reparses on Ctrl+D Vibe->Tech toggle, got %d -> %d", mdBeforeToggle, m.txCache.mdRenderCount)
	}
	if m.txCache.renderCount != rendersBeforeToggle+1 {
		t.Fatalf("expected only 1 tool-bearing message re-rendered on Ctrl+D (skipping toolless messages), got %d -> %d", rendersBeforeToggle, m.txCache.renderCount)
	}
	if !strings.Contains(techCollapsed, "6 steps completed (1 thought, 1 read, 1 search, 2 commands, 1 edit) · click or ctrl+o expand") ||
		strings.Contains(techCollapsed, "✓ $ go test ./internal/tui/...") {
		t.Fatalf("expected collapsed summary row in Tech before Ctrl+O/click, got:\n%s", techCollapsed)
	}

	// Click header row via MouseMsg -> expands step details with ZERO markdown reparses; Ctrl+O collapses/expands too.
	stepY := -1
	for y, k := range m.stepHitRows {
		if k != "" {
			stepY = y
			break
		}
	}
	if stepY < 0 {
		t.Fatalf("expected clickable step row registered in stepHitRows, got %+v", m.stepHitRows)
	}
	m.Update(tea.MouseMsg{X: 4, Y: stepY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	techDone := ansi.Strip(m.View())
	if m.txCache.mdRenderCount != mdBeforeToggle {
		t.Fatalf("expected ZERO markdown reparses on step click expand, got %d -> %d", mdBeforeToggle, m.txCache.mdRenderCount)
	}
	for _, want := range []string{
		"▾ 6 steps (1 thought, 1 read, 1 search, 2 commands, 1 edit) · click or ctrl+o collapse",
		"· Thought",
		"· Checking modal alignment in overlays.go",
		"✓ → Read internal/tui/overlays.go",
		"✓ $ go test ./internal/tui/...",
		"✓ * bubbletea lipgloss",
		"✓ edit internal/tui/overlays.go",
	} {
		if !strings.Contains(techDone, want) {
			t.Fatalf("expected expanded Tech view to contain %q, got:\n%s", want, techDone)
		}
	}

	// Proportional scroll offset preservation on Ctrl+D round-trip when transcript exceeds viewport height.
	// m is currently in DetailTech (taller). Use Height=13 so even compact Vibe overflows bodyH.
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 13})
	m.View()
	m.scrollOffset = 6
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD}) // Tech -> Vibe (shorter)
	m.View()
	if m.scrollOffset <= 0 || m.scrollOffset >= 6 {
		t.Fatalf("expected proportional scroll offset scaled down cleanly within (0, 6), got %d", m.scrollOffset)
	}
	vibeScroll := m.scrollOffset
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD}) // Vibe -> Tech (taller)
	m.View()
	if m.scrollOffset <= vibeScroll {
		t.Fatalf("expected proportional scroll offset scaled back up from %d, got %d", vibeScroll, m.scrollOffset)
	}
	m.scrollOffset = 0
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})

	// 5. Wider uniform-height non-jumping Command Palette & Mode Picker across ALL cursor steps & scroll bounds.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.overlay != OverlayPalette {
		t.Fatalf("expected OverlayPalette, got %v", m.overlay)
	}
	paletteOpts := m.activeOverlayOptions()
	baselineModal := ansi.Strip(renderModalOverlay(m.overlayTitle(), "", paletteOpts, 0, 120, 20, activeAccent(false)))
	baselineH := lipglossLinesCount(baselineModal)
	if !strings.Contains(baselineModal, "Return to welcome screen") {
		t.Fatalf("expected unselected item inline description visible on wider modal, got:\n%s", baselineModal)
	}
	for idx, opt := range paletteOpts {
		stepModal := ansi.Strip(renderModalOverlay(m.overlayTitle(), "", paletteOpts, idx, 120, 20, activeAccent(false)))
		if h := lipglossLinesCount(stepModal); h != baselineH {
			t.Fatalf("Command Palette modal height jumped at item %d (%q): got %d vs %d\n%s", idx, opt.Title, h, baselineH, stepModal)
		}
		if !strings.Contains(stepModal, ansi.Truncate(opt.Subtitle, 30, "")) {
			t.Fatalf("expected fixed description footer to show item %d subtitle prefix, got:\n%s", idx, stepModal)
		}
	}
	// Width of modal exceeds old 80-col cap (now up to 96 + border = 98 at 120 termWidth).
	if mw := lipgloss.Width(baselineModal); mw <= 84 {
		t.Fatalf("expected widened Command Palette (> 84 cols), got %d", mw)
	}

	m.overlay = OverlayModePicker
	modeOpts := m.activeOverlayOptions()
	mode0 := ansi.Strip(renderModalOverlay("Select Mode", "", modeOpts, 0, 120, 34, activeAccent(false)))
	mode1 := ansi.Strip(renderModalOverlay("Select Mode", "", modeOpts, 1, 120, 34, activeAccent(false)))
	if lipglossLinesCount(mode0) != lipglossLinesCount(mode1) {
		t.Fatalf("expected identical height across OverlayModePicker cursor moves (%d vs %d)", lipglossLinesCount(mode0), lipglossLinesCount(mode1))
	}
	if !strings.Contains(mode0, "Read-only planning & architecture mode") {
		t.Fatalf("expected unselected mode inline description visible, got:\n%s", mode0)
	}
}

func TestTUISpacingAndReviewRegressionFixes(t *testing.T) {
	// 1. Tight steps-to-prose spacing in Vibe mode and single inter-message blank line (no double blank chasms).
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.threadID = "agy:space"
	m.agentID = "antigravity"
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	m.messages = []ChatMessage{
		{ID: "a1", Role: "assistant", Text: "Previous reply ending cleanly.\n\n"},
		{
			ID:   "a2",
			Role: "assistant",
			Tools: []ToolEvent{
				{ID: "t1", Kind: "command", Title: "go vet ./...", Status: "completed"},
				{ID: "t2", Kind: "command", Title: "go test ./...", Status: "completed"},
			},
			Text: "\n\nFirst prose line immediately below steps.\n\n\nSecond paragraph cleanly separated.\n\n",
		},
	}
	vibePlain := ansi.Strip(m.View())
	if strings.Contains(vibePlain, "2 steps completed") || !strings.Contains(vibePlain, "First prose line") {
		t.Fatalf("expected Vibe mode to hide completed steps cleanly while preserving prose, got:\n%s", vibePlain)
	}
	orphanLines, _, _, _, _ := renderMessageLines(ChatMessage{
		ID:    "a-tools-only",
		Role:  "assistant",
		Tools: []ToolEvent{{ID: "t1", Kind: "command", Title: "go vet", Status: "completed"}},
	}, 80, colorBlue, DetailVibe, false, false, nil)
	if len(orphanLines) != 0 {
		t.Fatalf("expected 0 rendered lines for completed tool-only assistant message in Vibe mode (no orphan signature), got %q", orphanLines)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	techToastPlain := ansi.Strip(m.View())
	if !strings.Contains(techToastPlain, "● Detail mode: Tech") {
		t.Fatalf("expected top-right floating toast after Ctrl+D, got:\n%s", techToastPlain)
	}
	// Dismiss top-right toast via idle Esc so transcript lines under the top rows are checked cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	techLines := strings.Split(ansi.Strip(m.View()), "\n")
	stepIdx, proseIdx, secondIdx := -1, -1, -1
	for i, l := range techLines {
		tr := strings.TrimSpace(l)
		if strings.Contains(tr, "2 steps completed") {
			stepIdx = i
		} else if strings.Contains(tr, "First prose line") {
			proseIdx = i
		} else if strings.Contains(tr, "Second paragraph") {
			secondIdx = i
		}
	}
	if stepIdx < 0 || proseIdx != stepIdx+1 {
		t.Fatalf("expected prose immediately below step summary in Tech collapsed view (step=%d prose=%d), got:\n%s", stepIdx, proseIdx, strings.Join(techLines, "\n"))
	}
	if secondIdx != proseIdx+2 {
		t.Fatalf("expected collapsed single blank line between paragraphs (prose=%d second=%d), got:\n%s", proseIdx, secondIdx, strings.Join(techLines, "\n"))
	}
	if stepIdx < 2 || strings.Contains(techLines[stepIdx-1], "▲ antigravity") || strings.TrimSpace(techLines[stepIdx-1]) != "" || !strings.Contains(techLines[stepIdx-2], "Previous reply") {
		t.Fatalf("expected single blank separator directly before step block without duplicate assistant speaker header (step=%d), got:\n%s", stepIdx, strings.Join(techLines, "\n"))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD})
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// 2. Live agentActivity start->complete ID normalization & live status:"failed" with exitCode:null.
	m.messages = nil
	m.activeTurn = "turn-act"
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 1, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:space","item":{"id":"sub1:activity","type":"agentActivity","action":"started","targets":[{"id":"sub1","label":"Reviewer","status":"running"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 2, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:space","item":{"id":"sub1:completed","type":"agentActivity","action":"completed","targets":[{"id":"sub1","label":"Reviewer","status":"invocationCompleted"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 3, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:space","item":{"id":"sub2:running","type":"agentActivity","action":"started","targets":[{"id":"sub2","label":"Tester","status":"running"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 4, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:space","item":{"id":"sub2:errored","type":"agentActivity","action":"completed","targets":[{"id":"sub2","label":"Tester","status":"errored"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 5, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:space","item":{"id":"cmd-null-fail","type":"commandExecution","command":"make check","status":"failed","exitCode":null}}`)}})
	if len(m.messages) != 1 || len(m.messages[0].Tools) != 3 {
		t.Fatalf("expected 3 settled tools with no agentActivity duplicates, got msgs=%+v", m.messages)
	}
	if m.messages[0].Tools[0].Status != "completed" || m.messages[0].Tools[0].Title != "completed: Reviewer" {
		t.Fatalf("unexpected sub1 settled state: %+v", m.messages[0].Tools[0])
	}
	if m.messages[0].Tools[1].Status != "failed" || m.messages[0].Tools[2].Status != "failed" {
		t.Fatalf("expected sub2 errored and cmd status=failed(exitCode=nil) marked failed, got %+v", m.messages[0].Tools)
	}
	m.detail = DetailTech
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 6, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"agy:space","turn":{"id":"turn-act","status":"completed"}}`)}})
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	techFailView := ansi.Strip(m.View())
	if !strings.Contains(techFailView, "✗ $ make check") {
		t.Fatalf("expected red/failed glyph for status=failed exitCode=nil command, got:\n%s", techFailView)
	}

	// 3. History replay dedupe (ev.Seq <= historySeq), mid-turn Streaming attach, and orphan running-tool settle.
	var wire historyWirePayload
	if err := json.Unmarshal([]byte(`{
		"active_turn":true,
		"active_turn_id":"turn-mid",
		"messages":[
			{"id":"cmd-stale","role":"command","command":"stale orphan","status":"inProgress"},
			{"id":"u-old","role":"user","text":"continue please"},
			{"id":"r-hist","role":"reasoning","text":"Already thought step","status":"inProgress"},
			{"id":"act-hist","role":"agent_activity","activity_item":{"action":"started","targets":[{"id":"sub-h","label":"Worker","status":"running"}]},"status":"inProgress"},
			{"id":"a-mid","role":"assistant","text":"Working on it"}
		]
	}`), &wire); err != nil {
		t.Fatalf("unmarshal replay test history: %v", err)
	}
	// Assign ID matching wire for agent_activity test.
	wire.Messages[3].ID = "sub-h:running"
	opened := threadOpenedMsg{
		threadID:   "agy:mid",
		agent:      "antigravity",
		workspace:  "/repo/modex",
		activeTurn: "turn-mid",
		historySeq: 10,
		messages:   decodeHistoryMessages(wire.Messages),
	}
	m.applyOpenedThread(opened)
	if len(m.messages) != 3 || !m.messages[2].Streaming {
		t.Fatalf("expected trailing history assistant marked Streaming=true on mid-turn open, got %+v", m.messages)
	}
	toolsBeforeReplay := len(m.messages[2].Tools)
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 8, Event: "item/started", Params: json.RawMessage(`{"threadId":"agy:mid","item":{"id":"sub-h:activity","type":"agentActivity","action":"started","targets":[{"id":"sub-h","label":"Worker","status":"running"}]}}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 9, Event: "item/reasoning/summaryTextDelta", Params: json.RawMessage(`{"threadId":"agy:mid","itemId":"r-hist","delta":"Already thought step"}`)}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 10, Event: "item/completed", Params: json.RawMessage(`{"threadId":"agy:mid","item":{"id":"r-hist","type":"reasoning","summary":["Already thought step"]}}`)}})
	if len(m.messages[2].Tools) != toolsBeforeReplay {
		t.Fatalf("expected ZERO duplicate tools from replay seq <= historySeq, got %d -> %d", toolsBeforeReplay, len(m.messages[2].Tools))
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 11, Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"agy:mid","itemId":"a-mid","delta":" smoothly."}`)}})
	if len(m.messages) != 3 || m.messages[2].Text != "Working on it smoothly." {
		t.Fatalf("expected live delta attached to trailing mid-turn message, got %+v", m.messages)
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 12, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"agy:mid","turn":{"id":"turn-mid","status":"completed"}}`)}})
	if m.isBusy() {
		t.Fatalf("expected turn/completed to settle even non-streaming historical inProgress tools, busy=%v msgs=%+v", m.isBusy(), m.messages)
	}

	// 4. Toolless whitespace streaming assistant renders calm static "● Thinking…" while Horizon Beam animates on beamTick, and clears cleanly on clearActiveTurn.
	m.messages = []ChatMessage{{ID: "a-ws", Role: "assistant", Text: "\n ", Streaming: true}}
	m.activeTurn = "turn-ws"
	beamBefore := m.beamTick
	ws0 := ansi.Strip(m.View())
	m.Update(spinnerTickMsg{})
	ws1 := ansi.Strip(m.View())
	if !strings.Contains(ws0, "● Thinking…") || !strings.Contains(ws1, "● Thinking…") || m.beamTick != beamBefore+1 {
		t.Fatalf("expected calm '● Thinking…' and beamTick advance (%d -> %d), got:\n%s\n---\n%s",
			beamBefore, m.beamTick, ws0, ws1)
	}
	wantSpin := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	if !strings.Contains(ws1, wantSpin+" ") {
		t.Fatalf("expected single active Braille spinner %q inside composer meta row, got:\n%s", wantSpin, ws1)
	}
	for _, line := range strings.Split(ws1, "\n") {
		if strings.Contains(line, "Thinking…") || (strings.Contains(line, "Working") && strings.Contains(line, "esc interrupt")) {
			for _, fr := range spinnerFrames {
				if strings.Contains(line, fr) {
					t.Fatalf("expected zero Braille spinner %q outside composer slab, got line %q", fr, line)
				}
			}
		}
	}
	m.Update(rpcNoticeMsg{clearActiveTurn: true})
	wsDone := ansi.Strip(m.View())
	if strings.Contains(wsDone, "Thinking…") {
		t.Fatalf("expected Thinking… to clear after clearActiveTurn, got:\n%s", wsDone)
	}

	// 5. Wide/CJK modal subtitles and long tab-containing filter never wrap descBar or filterBar across cursor moves.
	wideOpts := []PickerOption{
		{ID: "a", Title: "Alpha", Subtitle: "日本語とTiếng Việtの長すぎる説明テキストで幅をテストしますデータ確認", Badge: "Alt+1"},
		{ID: "b", Title: "Beta", Subtitle: "Quá dài với ký tự rộng 日本語テスト và tiếng Việt có dấu đầy đủ", Badge: "Alt+2"},
	}
	longFilter := strings.Repeat("フィルター\t", 16)
	for _, tw := range []int{40, 120} {
		h0 := lipglossLinesCount(ansi.Strip(renderModalOverlay("Pick Agent", longFilter, wideOpts, 0, tw, 22, activeAccent(false))))
		h1 := lipglossLinesCount(ansi.Strip(renderModalOverlay("Pick Agent", longFilter, wideOpts, 1, tw, 22, activeAccent(false))))
		if h0 != h1 {
			t.Fatalf("modal height jumped with wide/CJK subtitles + long filter at width=%d (%d vs %d)", tw, h0, h1)
		}
	}

	// 6. classifyCommandTool fallbacks, Tech Thought single ellipsis, floating notice background, and Home mode guard.
	if k, ttl := classifyCommandTool("", []historyCommandAction{{Type: "search", Query: "needle"}}); k != "search" || ttl != "needle" {
		t.Fatalf("unexpected classifyCommandTool search: %q %q", k, ttl)
	}
	if k, ttl := classifyCommandTool("ls src", []historyCommandAction{{Type: "listFiles", Path: ""}}); k != "search" || ttl != "ls src" {
		t.Fatalf("unexpected classifyCommandTool listFiles empty-path cmd fallback: %q %q", k, ttl)
	}
	if k, ttl := classifyCommandTool("", []historyCommandAction{{Type: "listFiles", Path: ""}}); k != "search" || ttl != "list files" {
		t.Fatalf("unexpected classifyCommandTool listFiles blank fallback: %q %q", k, ttl)
	}

	longThought := strings.Repeat("Detailed reasoning token segment wrapping well past six visual lines. ", 8)
	m.messages = []ChatMessage{{
		ID:    "a-th",
		Role:  "assistant",
		Tools: []ToolEvent{{ID: "th1", Kind: "thought", Title: "Thought", Detail: longThought, Status: "completed"}},
		Text:  "Done.",
	}}
	m.detail = DetailTech
	m.Update(tea.WindowSizeMsg{Width: 60, Height: 30})
	thView := ansi.Strip(m.View())
	if strings.Contains(thView, "……") {
		t.Fatalf("expected single ellipsis on truncated Tech Thought, found double '……':\n%s", thView)
	}

	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)
	wantPrefix := lipgloss.NewStyle().Foreground(colorRed).Render("● ")
	noticeOut := renderFloatingNotice("bad\tmode\nhere", true, 60)
	if strings.Contains(noticeOut, "\t") || !strings.Contains(noticeOut, wantPrefix) ||
		!strings.Contains(noticeOut, "┌") || !strings.Contains(noticeOut, "┘") ||
		strings.Contains(noticeOut, "48;") {
		t.Fatalf("expected transparent thin-bordered notice without background codes or tabs, got %q", noticeOut)
	}

	m.resetToHome()
	m.overlay = OverlayModePicker
	m.ovSelected = 1
	_, homeModeCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if homeModeCmd != nil || !m.planMode || m.mode != "plan" {
		t.Fatalf("expected Home OverlayModePicker to apply Plan mode locally without RPC, cmd=%v mode=%q plan=%v", homeModeCmd, m.mode, m.planMode)
	}
	m.pendingTurn = true
	m.overlay = OverlayModePicker
	m.ovSelected = 0
	_, blockedHomeCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if blockedHomeCmd == nil || m.mode != "plan" || m.noticeText == "" {
		t.Fatalf("expected pendingTurn on Home to block OverlayModePicker with notice, mode=%q notice=%q", m.mode, m.noticeText)
	}
}

func ptrInt64(v int64) *int64       { return &v }
func ptrFloat64(v float64) *float64 { return &v }

func TestTUIRealtimeThreadsUpdatedAndCrossThreadRecency(t *testing.T) {
	fake := newFakeHubTransport("inst-sync")
	defer fake.Close()

	var (
		threadListCalls int
		agentsCalls     int
		workersCalls    int
		worktreesCalls  int
		listedSessions  = []map[string]any{
			{"id": "cc:s1", "agent": "claude", "name": "Existing One", "cwd": "/repo/modex", "updated_at": 2000},
			{"id": "cc:s2", "agent": "claude", "name": "Existing Two", "cwd": "/repo/modex", "updated_at": 1000},
		}
	)
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			agentsCalls++
			return json.RawMessage(`{"data":[{"id":"claude","label":"Claude","ready":true}]}`), nil
		case "threads/list":
			threadListCalls++
			return mustMarshalJSONForTest(map[string]any{"data": listedSessions}), nil
		case "workers/list":
			workersCalls++
			return json.RawMessage(`{"workers":[]}`), nil
		case "worktrees/list":
			worktreesCalls++
			return json.RawMessage(`{"worktrees":[]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.agents = []AgentInfo{{ID: "claude", Label: "Claude", Ready: true}}
	m.sessions = []SessionItem{
		{ID: "cc:s1", Agent: "claude", Title: "Existing One", Workspace: "/repo/modex", UpdatedAt: 2000},
		{ID: "cc:s2", Agent: "claude", Title: "Existing Two", Workspace: "/repo/modex", UpdatedAt: 1000},
	}

	// 1. Cross-thread turn/started for existing s2 bubbles s2 to index 0 with 0 RPC calls.
	m.threadID = "cc:s1"
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 1, Event: "turn/started", Params: json.RawMessage(`{"threadId":"cc:s2","turn":{"id":"t-s2"}}`)}})
	if m.sessions[0].ID != "cc:s2" || threadListCalls != 0 {
		t.Fatalf("expected cc:s2 bubbled to top with 0 RPCs, sessions=%+v calls=%d", m.sessions, threadListCalls)
	}

	// Subagent and orchestrator step turn events must NOT add/bubble or trigger refresh.
	if cmd := m.handleHubEvent(supervisor.HubEvent{Seq: 2, Event: "turn/started", Params: json.RawMessage(`{"threadId":"cc-sub:worker-1"}`)}); cmd != nil {
		t.Fatalf("expected nil cmd for subagent turn/started, got %v", cmd)
	}
	if cmd := m.handleHubEvent(supervisor.HubEvent{Seq: 3, Event: "turn/completed", Params: json.RawMessage(`{"threadId":"cc:orch-1","is_orch_step":true}`)}); cmd != nil {
		t.Fatalf("expected nil cmd for hidden orch step turn/completed, got %v", cmd)
	}

	// 2. Rename & thread/name/updated update Title in place at 0 RPCs.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 4, Event: "threads/updated", Params: json.RawMessage(`{"action":"renamed","agent":"claude","thread_id":"cc:s2","title":"Renamed from Phone"}`)}})
	if m.sessions[0].Title != "Renamed from Phone" {
		t.Fatalf("expected immediate rename update, got %+v", m.sessions[0])
	}
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 5, Event: "thread/name/updated", Params: json.RawMessage(`{"threadId":"cc:s1","threadName":"Auto Named"}`)}})
	if m.sessions[1].Title != "Auto Named" {
		t.Fatalf("expected thread/name/updated title sync, got %+v", m.sessions[1])
	}

	// 3. Burst of threads/updated events coalesces via sessionsRefreshTickMsg into 1 lightweight threads/list fetch (never agents/workers/worktrees).
	listedSessions = append([]map[string]any{
		{"id": "cc:phone-new", "agent": "claude", "name": "Created on Phone", "cwd": "/repo/modex", "updated_at": 9000},
	}, listedSessions...)
	cmdA := m.handleHubEvent(supervisor.HubEvent{Seq: 6, Event: "threads/updated", Params: json.RawMessage(`{"action":"project_created","project_id":"proj_1"}`)})
	staleSeq := m.sessionsRefreshSeq
	cmdB := m.handleHubEvent(supervisor.HubEvent{Seq: 7, Event: "threads/updated", Params: json.RawMessage(`{"action":"started","agent":"claude","thread_id":"cc:phone-new"}`)})
	if cmdA == nil || cmdB == nil {
		t.Fatal("expected debounce tick cmd on threads/updated")
	}
	// Stale debounce tick seq must be ignored.
	_, staleExec := m.Update(sessionsRefreshTickMsg{seq: staleSeq})
	if staleExec != nil {
		t.Fatal("expected stale sessionsRefreshTickMsg seq ignored")
	}
	// Current debounce tick runs fetchSessions only.
	_, refreshCmd := m.Update(sessionsRefreshTickMsg{seq: m.sessionsRefreshSeq})
	if refreshCmd == nil {
		t.Fatal("expected refreshSessionsCmd on matching debounce tick")
	}
	m.Update(refreshCmd())
	if threadListCalls != 1 || agentsCalls != 0 || workersCalls != 0 || worktreesCalls != 0 {
		t.Fatalf("expected single lightweight threads/list refresh, got threads=%d agents=%d workers=%d worktrees=%d",
			threadListCalls, agentsCalls, workersCalls, worktreesCalls)
	}
	if len(m.sessions) != 3 || m.sessions[0].ID != "cc:phone-new" {
		t.Fatalf("expected phone-created thread at index 0, got %+v", m.sessions)
	}

	// Stale sessionsRefreshedMsg gen must be discarded.
	m.Update(sessionsRefreshedMsg{gen: m.sessionsRefreshGen - 1, sessions: []SessionItem{{ID: "cc:stale"}}})
	if len(m.sessions) != 3 || m.sessions[0].ID == "cc:stale" {
		t.Fatalf("expected stale sessionsRefreshedMsg ignored, got %+v", m.sessions)
	}

	// 4. Remote delete of active thread prunes sessions, resets to Home, and displays floating notice without polluting m.messages.
	m.overlay = OverlaySessionPicker
	m.ovSelected = 2
	m.threadID = "cc:s2"
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 8, Event: "threads/updated", Params: json.RawMessage(`{"action":"deleted","agent":"claude","thread_id":"cc:s2"}`)}})
	if m.threadID != "" || m.noticeText == "" || !strings.Contains(m.noticeText, "deleted") {
		t.Fatalf("expected active session deletion to reset to Home with notice, tid=%q notice=%q", m.threadID, m.noticeText)
	}
	if m.ovSelected >= len(m.sessions) {
		t.Fatalf("expected ovSelected clamped after prune, ovSelected=%d sessions=%d", m.ovSelected, len(m.sessions))
	}

	// 5. project_deleted prunes deleted_threads and resets if active, closing thread-scoped overlays (e.g. OverlayModelPicker).
	m.threadID = "cc:s1"
	m.overlay = OverlayModelPicker
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 9, Event: "threads/updated", Params: json.RawMessage(`{"action":"project_deleted","project_id":"proj_1","deleted_threads":["cc:s1"]}`)}})
	if m.threadID != "" || !strings.Contains(m.noticeText, "project was deleted") || m.overlay != OverlayNone {
		t.Fatalf("expected project_deleted of active session to reset with notice and close thread overlay, tid=%q notice=%q overlay=%v", m.threadID, m.noticeText, m.overlay)
	}
	for _, s := range m.sessions {
		if s.ID == "cc:s1" {
			t.Fatalf("expected cc:s1 pruned locally on project_deleted, got %+v", m.sessions)
		}
	}

	// 6. Remote delete of mid-open m.loadingThread cleanly aborts load, dismisses OverlayModePicker, and shows notice.
	m.sessions = append(m.sessions, SessionItem{ID: "cc:loading-1", Agent: "claude", Title: "Loading One"})
	m.beginThreadLoading("claude", "cc:loading-1", "Loading One")
	m.overlay = OverlayModePicker
	m.Update(hubEventMsg{ev: supervisor.HubEvent{Seq: 10, Event: "threads/updated", Params: json.RawMessage(`{"action":"deleted","agent":"claude","thread_id":"cc:loading-1"}`)}})
	if m.loadingThread != "" || m.overlay != OverlayNone || !strings.Contains(m.noticeText, "deleted") {
		t.Fatalf("expected remote delete of loadingThread to abort load & dismiss mode overlay, loading=%q overlay=%v notice=%q", m.loadingThread, m.overlay, m.noticeText)
	}
}

func mustMarshalJSONForTest(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

func TestTUIAndroidParityOptionsPaginationAndLayout(t *testing.T) {
	// 1. parseModelsList parses defaultReasoningEffort & supportedReasoningEfforts.
	rawModels := json.RawMessage(`{
		"data": [{
			"model": "gpt-5.4",
			"displayName": "GPT-5.4",
			"isDefault": true,
			"defaultReasoningEffort": "medium",
			"supportedReasoningEfforts": [
				{"reasoningEffort": "low", "description": "Fast responses"},
				{"reasoningEffort": "medium", "description": "Balanced"},
				{"reasoningEffort": "high", "description": "Deep reasoning"}
			]
		}]
	}`)
	models := parseModelsList(rawModels)
	if len(models) != 1 || models[0].DefaultEffort != "medium" || len(models[0].SupportedEfforts) != 3 || models[0].SupportedEfforts[2].Label != "High" {
		t.Fatalf("unexpected parseModelsList effort metadata: %+v", models)
	}

	// 2. parseSessionOptionsFull parses all 5 Antigravity options cleanly.
	rawOpts := json.RawMessage(`{
		"options": [
			{"id": "model", "name": "Model", "currentValue": "gemini-pro-orchestrator", "options": [
				{"value": "gemini-4-neon", "name": "Gemini 4 Neon"},
				{"value": "gemini-pro-orchestrator", "name": "Orchestrator"}
			]},
			{"id": "mode", "name": "Mode", "currentValue": "accept-edits", "options": [
				{"value": "default", "name": "Default", "description": "Ask before edits"},
				{"value": "accept-edits", "name": "Accept edits", "description": "Auto-approve workspace edits"},
				{"value": "auto", "name": "Auto", "description": "Approve edits and safe commands"},
				{"value": "plan", "name": "Plan", "description": "Plan first"}
			]},
			{"id": "thought_level", "name": "Thinking", "category": "thought_level", "currentValue": "medium", "options": [
				{"value": "low", "name": "Low"},
				{"value": "medium", "name": "Medium"},
				{"value": "high", "name": "High"}
			]},
			{"id": "orchestrator_planner", "name": "Planner", "currentValue": "Claude Opus 5.5 (High)", "options": [
				{"value": "Gemini 4 Neon (High)", "name": "Gemini 4 Neon (High)", "group": "Gemini 4 Neon", "description": "high"},
				{"value": "Claude Opus 5.5 (High)", "name": "Claude Opus 5.5 (High)", "group": "Claude Opus 5.5", "description": "high"}
			]},
			{"id": "orchestrator_executor", "name": "Executor", "currentValue": "Gemini 4 Hydrogen (Low)", "options": [
				{"value": "Gemini 4 Hydrogen (Low)", "name": "Gemini 4 Hydrogen (Low)", "group": "Gemini 4 Hydrogen", "description": "low"},
				{"value": "Claude Sonnet 5.5 (Medium)", "name": "Claude Sonnet 5.5 (Medium)", "group": "Claude Sonnet 5.5", "description": "medium"}
			]}
		]
	}`)
	parsedOpts := parseSessionOptionsFull(rawOpts)
	if !parsedOpts.HasOptions || parsedOpts.ThoughtLevel != "medium" || len(parsedOpts.ModeOptions) != 4 ||
		parsedOpts.Planner == nil || parsedOpts.Planner.CurrentValue != "Claude Opus 5.5 (High)" ||
		parsedOpts.Executor == nil || len(parsedOpts.Executor.Options) != 2 {
		t.Fatalf("unexpected parseSessionOptionsFull output: %+v", parsedOpts)
	}

	// 3. History next_cursor pagination, strict transcript bounds, and option overlays.
	fake := newFakeHubTransport("inst-parity")
	var mu sync.Mutex
	var optionSets [][2]string
	var permSets []string
	var turnEfforts []string
	var modeSets []string

	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		switch method {
		case "threads/read":
			cur, _ := params["cursor"].(string)
			if cur == "cur-page-1" {
				return mustMarshalJSONForTest(map[string]any{
					"next_cursor": "",
					"messages": []map[string]any{
						{"id": "u-older", "role": "user", "text": "Earlier prompt"},
						{"id": "a-older", "role": "assistant", "text": "Earlier reply"},
					},
				}), nil
			}
			return mustMarshalJSONForTest(map[string]any{
				"active_turn_id": "",
				"next_cursor":    "cur-page-1",
				"thread":         map[string]any{"agent": "antigravity", "model": "gemini-pro-orchestrator"},
				"messages": []map[string]any{
					{"id": "u-new", "role": "user", "text": "Latest prompt"},
					{"id": "a-new", "role": "assistant", "text": strings.Repeat("LongUnbreakableToken", 10)},
				},
			}), nil
		case "threads/options":
			return rawOpts, nil
		case "threads/options/set":
			id, _ := params["id"].(string)
			val, _ := params["value"].(string)
			optionSets = append(optionSets, [2]string{id, val})
			return rawOpts, nil
		case "threads/permissions":
			prof, _ := params["profile"].(string)
			if prof != "" {
				permSets = append(permSets, prof)
			}
			activeProf := firstNonEmpty(prof, ":default")
			return mustMarshalJSONForTest(map[string]any{
				"permission_profile": activeProf,
				"sandbox":            "workspaceWrite",
				"profiles": []map[string]any{
					{"id": ":default", "label": "Default (ask)", "description": "Ask first", "allowed": true},
					{"id": ":workspace", "label": "Workspace write", "description": "Edit workspace", "allowed": true},
				},
			}), nil
		case "threads/mode":
			modeVal, _ := params["mode"].(string)
			modeSets = append(modeSets, modeVal)
			return json.RawMessage(`{"ok":true}`), nil
		case "turn/start":
			eff, _ := params["effort"].(string)
			turnEfforts = append(turnEfforts, eff)
			return json.RawMessage(`{"turn":{"id":"turn-eff-1","status":"inProgress"}}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.width = 92
	m.height = 28
	agy := AgentInfo{ID: "antigravity", Label: "Antigravity", Ready: true, Capabilities: []string{"session_options", "start_options"}}
	oc := AgentInfo{ID: "opencode", Label: "OpenCode", Ready: true, Capabilities: []string{"plan_mode", "session_modes", "permission_profiles", "steer"}}
	m.agents = []AgentInfo{agy, oc}

	opened := openThreadSnapshot(context.Background(), fake, agy, "agy:orch1", "/repo/modex", false, nil)
	m.Update(opened)
	if m.historyCursor != "cur-page-1" || m.effort != "medium" || m.plannerOption == nil {
		t.Fatalf("expected cursor+effort+planner hydrated, got cursor=%q effort=%q planner=%+v", m.historyCursor, m.effort, m.plannerOption)
	}

	// Render strict height & width check (no wrap overflow pushes composer or sidebar).
	renderedTx := m.renderTranscript(64, 14, activeAccent(m.planMode))
	txLines := strings.Split(renderedTx, "\n")
	if len(txLines) != 14 {
		t.Fatalf("expected exact 14 lines from renderTranscript, got %d", len(txLines))
	}
	for i, line := range txLines {
		if w := ansi.StringWidth(line); w > 64 {
			t.Fatalf("line %d exceeded strict width 64 (width=%d)", i, w)
		}
	}
	if !strings.Contains(ansi.Strip(renderedTx), "/older") {
		t.Fatalf("expected /older pagination banner in transcript with next_cursor, got:\n%s", ansi.Strip(renderedTx))
	}

	// Trigger /older keeping scrollOffset intact cleanly.
	m.scrollOffset = 2
	m.comp.SetText("/older")
	_, olderCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if olderCmd == nil {
		t.Fatal("expected /older command to run loadOlderHistoryCmd")
	}
	m.Update(olderCmd())
	if m.historyCursor != "" || len(m.messages) != 4 || m.messages[0].ID != "u-older" || m.scrollOffset != 2 {
		t.Fatalf("unexpected pagination state after /older: cursor=%q msgs=%d first=%q scroll=%d", m.historyCursor, len(m.messages), m.messages[0].ID, m.scrollOffset)
	}

	// Test /planner overlay & selection -> threads/options/set orchestrator_planner.
	m.comp.SetText("/planner")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayPlannerPicker {
		t.Fatalf("expected OverlayPlannerPicker, got %v", m.overlay)
	}
	m.ovSelected = 0
	_, pCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if pCmd == nil {
		t.Fatal("expected setOptionCmd from planner overlay")
	}
	m.Update(pCmd())

	// Test /effort overlay & selection -> threads/options/set thought_level.
	m.comp.SetText("/effort")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayEffortPicker {
		t.Fatalf("expected OverlayEffortPicker, got %v", m.overlay)
	}
	m.ovSelected = 2 // high
	_, eCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if eCmd == nil {
		t.Fatal("expected setOptionCmd for thought_level")
	}
	m.Update(eCmd())

	mu.Lock()
	gotOptSets := slices.Clone(optionSets)
	mu.Unlock()
	if len(gotOptSets) != 2 || gotOptSets[0] != [2]string{"orchestrator_planner", "Gemini 4 Neon (High)"} ||
		gotOptSets[1] != [2]string{"thought_level", "high"} {
		t.Fatalf("unexpected option sets: %+v", gotOptSets)
	}

	// Test OpenCode session: 3-mode Shift+Tab cycling, /permissions profile apply, and effort on turn/start.
	m.applyOpenedThread(threadOpenedMsg{
		threadID:  "oc:m3",
		agent:     "opencode",
		workspace: "/repo/modex",
		model:     "gpt-5.4",
		models:    models,
		mode:      "builder",
		effort:    "high",
		modeOptions: []ModeOption{
			{ID: "builder", Label: "Builder"},
			{ID: "plan", Label: "Plan"},
			{ID: "docs", Label: "Docs"},
		},
		availableModes: []string{"builder", "plan", "docs"},
	})
	_, cyc1 := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m.Update(cyc1())
	_, cyc2 := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m.Update(cyc2())
	_, cyc3 := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	m.Update(cyc3())
	mu.Lock()
	gotModeSets := slices.Clone(modeSets)
	mu.Unlock()
	if len(gotModeSets) != 3 || gotModeSets[0] != "plan" || gotModeSets[1] != "docs" || gotModeSets[2] != "builder" {
		t.Fatalf("expected 3-mode Shift+Tab cycle [plan docs builder], got %+v", gotModeSets)
	}

	m.comp.SetText("/permissions")
	_, openPermCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayPermissionsPicker || openPermCmd == nil {
		t.Fatalf("expected OverlayPermissionsPicker + loadPermissionsCmd, got overlay=%v cmd=%v", m.overlay, openPermCmd)
	}
	m.Update(openPermCmd())
	m.ovSelected = 1 // :workspace
	_, applyPermCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if applyPermCmd == nil {
		t.Fatal("expected permissions apply cmd")
	}
	m.Update(applyPermCmd())

	m.comp.SetText("Ship feature")
	_, turnCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if turnCmd == nil {
		t.Fatal("expected turn/start cmd")
	}
	var runCmd func(tea.Cmd)
	runCmd = func(cmd tea.Cmd) {
		if cmd == nil {
			return
		}
		res := cmd()
		if batch, ok := res.(tea.BatchMsg); ok {
			for _, sub := range batch {
				runCmd(sub)
			}
			return
		}
		if res != nil {
			m.Update(res)
		}
	}
	runCmd(turnCmd)

	mu.Lock()
	gotPerms := slices.Clone(permSets)
	gotEffs := slices.Clone(turnEfforts)
	mu.Unlock()
	if len(gotPerms) != 1 || gotPerms[0] != ":workspace" {
		t.Fatalf("expected :workspace permission applied, got %+v", gotPerms)
	}
	if len(gotEffs) != 1 || gotEffs[0] != "high" {
		t.Fatalf("expected effort=\"high\" on turn/start, got %+v", gotEffs)
	}
}

func TestOperationsParityCommandsAndEvents(t *testing.T) {
	fake := newFakeHubTransport("inst-ops")
	var mu sync.Mutex
	var calls []string
	var stashActions []string
	var stashDropConfirmed bool
	var takeoverConfirmed bool
	var orchRolesSaved map[string]any
	var orchAutoParams map[string]any
	var orchFollowUpParams map[string]any
	var orchCleanupCalled bool
	var accountDeleted bool
	var createdAccountLabel string
	var takeoverThreadID string
	var failOrchGet bool
	var updateApplyVersion string

	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, method)
		switch method {
		case "accounts/list":
			return mustMarshalJSONForTest(map[string]any{
				"data": []map[string]any{{
					"agent": "codex", "label": "Codex", "multi_account": true, "installed": true, "ready": true, "auth_status": "signed_in",
					"accounts": []map[string]any{
						{"id": "default", "label": "Personal", "active": true, "ready": true},
						{"id": "work", "label": "Work", "active": false, "ready": true, "removable": true},
					},
				}},
			}), nil
		case "accounts/switch":
			return json.RawMessage(`{"agent":"codex","summary":{}}`), nil
		case "accounts/create":
			createdAccountLabel, _ = params["label"].(string)
			return json.RawMessage(`{"agent":"codex","summary":{}}`), nil
		case "accounts/delete":
			accountDeleted = true
			return json.RawMessage(`{"agent":"codex","summary":{}}`), nil
		case "accounts/login/start":
			return json.RawMessage(`{"login_id":"lg-tui","mode":"device_code","agent":"codex","account_id":"work","verification_url":"https://auth.openai.com/device","user_code":"EFGH-5678"}`), nil
		case "orchestrator/config/get":
			if failOrchGet {
				return nil, errors.New("config read failed")
			}
			return json.RawMessage(`{"roles":[{"role":"planner","agent":"antigravity","agent_label":"Antigravity","account_id":"default","ready":true,"is_default":true},{"role":"implementer","agent":"codex","agent_label":"Codex","account_id":"default","ready":true,"is_default":false},{"role":"reviewer","agent":"claude","agent_label":"Claude","account_id":"default","ready":true,"is_default":true},{"role":"deployer","agent":"codex","agent_label":"Codex","account_id":"default","ready":true,"is_default":true}],"worktree_isolation":false,"require_plan_approval":false,"require_deploy_approval":true,"reuse_role_threads":true,"soft_token_budget":50000}`), nil
		case "orchestrator/config/set":
			if r, ok := params["roles"].(map[string]any); ok {
				orchRolesSaved = r
				if len(r) == 0 {
					orchAutoParams = maps.Clone(params)
				}
			}
			return json.RawMessage(`{"roles":[]}`), nil
		case "orchestrator/run/list":
			return json.RawMessage(`{"data":[]}`), nil
		case "orchestrator/run/retry":
			return json.RawMessage(`{"run":{"id":"orch_0123456789abcdef","status":"running"}}`), nil
		case "orchestrator/run/followup":
			orchFollowUpParams = maps.Clone(params)
			return json.RawMessage(`{"run":{"id":"orch_0123456789abcdef","status":"running"}}`), nil
		case "orchestrator/run/cleanup":
			orchCleanupCalled = true
			return json.RawMessage(`{"run":{"id":"orch_0123456789abcdef","status":"completed"}}`), nil
		case "git/stashes":
			return json.RawMessage(`{"stashes":[{"ref":"stash@{0}","message":"WIP before parity"}]}`), nil
		case "git/stash":
			act, _ := params["action"].(string)
			stashActions = append(stashActions, act)
			if act == "drop" {
				if c, ok := params["confirm"].(bool); ok && c {
					stashDropConfirmed = true
				}
			}
			return json.RawMessage(`{"is_repo":true}`), nil
		case "threads/takeover":
			takeoverThreadID, _ = params["thread_id"].(string)
			if c, ok := params["confirm"].(bool); ok && c {
				takeoverConfirmed = true
			}
			return json.RawMessage(`{"thread":{"id":"` + takeoverThreadID + `"}}`), nil
		case "threads/read":
			tid, _ := params["thread_id"].(string)
			if tid == "cx-locked" && !takeoverConfirmed {
				return nil, errors.New("active_writer: owned elsewhere")
			}
			if tid == "oc-locked" {
				return nil, errors.New("session_busy: locked elsewhere")
			}
			ag := "codex"
			if tid == "cc-1" {
				ag = "claude"
			}
			return mustMarshalJSONForTest(map[string]any{
				"active_turn_id": "",
				"thread":         map[string]any{"id": tid, "agent": ag, "cwd": "/repo/modex"},
				"messages":       []map[string]any{},
			}), nil
		case "host/update/check":
			return json.RawMessage(`{"current_version":"0.1.0-dev.98","latest_version":"v0.1.0-dev.99","update_available":true,"reload_supported":true,"release_url":"https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.99"}`), nil
		case "host/update/apply":
			updateApplyVersion, _ = params["version"].(string)
			return json.RawMessage(`{"updated":true,"current_version":"0.1.0-dev.98","target_version":"v0.1.0-dev.99","reload_supported":true,"reload_armed":true,"reload_note":"Host reload armed."}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.width = 100
	m.height = 30
	codex := AgentInfo{ID: "codex", Label: "Codex", Ready: true, Capabilities: []string{"takeover", "steer", "plan_mode"}}
	claude := AgentInfo{ID: "claude", Label: "Claude", Ready: true, Capabilities: []string{"steer"}}
	oc := AgentInfo{ID: "opencode", Label: "OpenCode", Ready: true, Capabilities: []string{"steer"}}
	m.agents = []AgentInfo{codex, claude, oc}

	var drainCmd func(tea.Cmd, int)
	drainCmd = func(cmd tea.Cmd, depth int) {
		if cmd == nil || depth > 4 {
			return
		}
		res := cmd()
		if res == nil {
			return
		}
		if batch, ok := res.(tea.BatchMsg); ok {
			for _, sub := range batch {
				drainCmd(sub, depth+1)
			}
			return
		}
		if _, ok := res.(spinnerTickMsg); ok {
			return
		}
		_, next := m.Update(res)
		if next != nil {
			drainCmd(next, depth+1)
		}
	}

	// Open Claude session first.
	drainCmd(m.openThreadCmd(claude, "cc-1", "/repo/modex", false), 0)

	// Attempting to open OpenCode locked session MUST NOT arm /takeover.
	drainCmd(m.openThreadCmd(oc, "oc-locked", "/repo/modex", false), 0)
	if m.lastBlockedThreadID != "" {
		t.Fatalf("expected non-takeover runtime not to record lastBlockedThreadID, got %q", m.lastBlockedThreadID)
	}

	// Attempting to switch from Claude (cc-1) to locked Codex session (cx-locked) MUST record cx-locked.
	drainCmd(m.openThreadCmd(codex, "cx-locked", "/repo/modex", false), 0)
	if m.lastBlockedThreadID != "cx-locked" {
		t.Fatalf("expected lastBlockedThreadID=cx-locked, got %q", m.lastBlockedThreadID)
	}

	// /takeover targets cx-locked (NOT cc-1) behind OverlayConfirmAction, then opens cx-locked cleanly.
	m.comp.SetText("/takeover")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "takeover" || m.confirmAction.ThreadID != "cx-locked" {
		t.Fatalf("expected takeover confirm targeting cx-locked, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)
	if m.threadID != "cx-locked" {
		t.Fatalf("expected active thread switched to cx-locked after takeover, got %q", m.threadID)
	}

	// /orch auto with m.orchConfig == nil omits policy/budget fields instead of overwriting host config.
	m.comp.SetText("/orch auto")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)
	mu.Lock()
	autoSnap := maps.Clone(orchAutoParams)
	mu.Unlock()
	if _, hasIso := autoSnap["worktree_isolation"]; hasIso {
		t.Fatalf("expected /orch auto when orchConfig==nil to omit policy overrides, got %+v", autoSnap)
	}

	// /orch role aborts without calling config/set when orchConfig==nil and config/get fails.
	m.orchConfig = nil
	mu.Lock()
	failOrchGet = true
	prevSaved := orchRolesSaved
	orchRolesSaved = nil
	mu.Unlock()
	m.comp.SetText("/orch role planner codex")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)
	mu.Lock()
	failOrchGet = false
	clobbered := orchRolesSaved != nil
	orchRolesSaved = prevSaved
	mu.Unlock()
	if clobbered {
		t.Fatal("expected /orch role not to call orchestrator/config/set when config/get failed")
	}

	// 1. /accounts overlay, create whitespace handling, delete confirmation gate, and device login.
	m.comp.SetText("/accounts")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayAccountsPicker {
		t.Fatalf("expected OverlayAccountsPicker, got %v", m.overlay)
	}
	drainCmd(cmd, 0)
	if len(m.accounts) != 1 || len(m.accounts[0].Accounts) != 2 {
		t.Fatalf("expected accounts loaded, got %+v", m.accounts)
	}
	m.overlay = OverlayNone
	m.comp.SetText("/accounts login codex work")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)
	if m.activeLogin == nil || m.activeLogin.UserCode != "EFGH-5678" {
		t.Fatalf("expected activeLogin device code populated, got %+v", m.activeLogin)
	}
	m.handleHubEvent(supervisor.HubEvent{Event: "accounts/login/updated", Params: json.RawMessage(`{"login_id":"lg-tui","agent":"codex","account_id":"work","status":"completed"}`)})
	if m.activeLogin != nil {
		t.Fatalf("expected accounts/login/updated to clear activeLogin")
	}

	m.comp.SetText("/accounts create codex   Team   Workspace")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	m.comp.SetText("/accounts delete codex work")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "account_delete" {
		t.Fatalf("expected OverlayConfirmAction for account_delete, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	// 2. /orch role update preserves implementer + sets planner, live run update, followup, and gated cleanup.
	m.comp.SetText("/orch role planner codex gpt-5-codex")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)
	m.handleHubEvent(supervisor.HubEvent{
		Event:  "orchestrator/run/updated",
		Params: json.RawMessage(`{"run":{"id":"orch_0123456789abcdef","title":"Live Sync","goal":"Go","status":"failed","workspace":"/repo/modex"}}`),
	})
	if len(m.orchRuns) != 1 || m.orchRuns[0].Title != "Live Sync" {
		t.Fatalf("expected live orchestrator run upserted, got %+v", m.orchRuns)
	}

	m.comp.SetText("/orch followup orch_0123456789abcdef --replan Fix tests")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	m.comp.SetText("/orch cleanup orch_0123456789abcdef")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "orch_cleanup" {
		t.Fatalf("expected OverlayConfirmAction for orch_cleanup, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	// 3. /stash save uses action="save", and /stash drop opens OverlayConfirmAction with confirm=true.
	m.comp.SetText("/stash save checkpoint before edit")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	m.comp.SetText("/stash drop stash@{0}")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "stash_drop" {
		t.Fatalf("expected OverlayConfirmAction for stash_drop, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	// 4. /takeover opens OverlayConfirmAction and confirming sends threads/takeover with confirm=true.
	m.comp.SetText("/takeover")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "takeover" {
		t.Fatalf("expected OverlayConfirmAction for takeover, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	// 5. /update check + /update apply confirmed.
	m.comp.SetText("/update check")
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)
	if m.hostUpdate == nil || m.hostUpdate.LatestVersion != "v0.1.0-dev.99" {
		t.Fatalf("expected hostUpdate populated, got %+v", m.hostUpdate)
	}
	m.comp.SetText("/update apply")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "host_update_apply" {
		t.Fatalf("expected OverlayConfirmAction for host_update_apply, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.ovSelected = 0
	_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	drainCmd(cmd, 0)

	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(stashActions, []string{"save", "drop"}) || !stashDropConfirmed {
		t.Fatalf("unexpected stash actions=%+v dropConfirmed=%v", stashActions, stashDropConfirmed)
	}
	if !takeoverConfirmed || takeoverThreadID != "cx-locked" {
		t.Fatalf("expected threads/takeover called with confirm=true on cx-locked, got confirmed=%v id=%q", takeoverConfirmed, takeoverThreadID)
	}
	if _, ok := orchRolesSaved["planner"]; !ok || orchRolesSaved["implementer"] == nil {
		t.Fatalf("expected planner set while preserving implementer, got %+v", orchRolesSaved)
	}
	if createdAccountLabel != "Team Workspace" {
		t.Fatalf("expected normalized multi-whitespace label 'Team Workspace', got %q", createdAccountLabel)
	}
	if !accountDeleted || !orchCleanupCalled {
		t.Fatalf("expected confirmed delete & cleanup called, deleted=%v cleanup=%v", accountDeleted, orchCleanupCalled)
	}
	if orchFollowUpParams["run_id"] != "orch_0123456789abcdef" || orchFollowUpParams["replan"] != true || orchFollowUpParams["message"] != "Fix tests" {
		t.Fatalf("unexpected followup params: %+v", orchFollowUpParams)
	}
	if updateApplyVersion != "v0.1.0-dev.99" {
		t.Fatalf("expected host/update/apply with v0.1.0-dev.99, got %q", updateApplyVersion)
	}
	_ = calls
}

func TestTUIModelEffortCleanBarOrchChainAndQuietMode(t *testing.T) {
	var mu sync.Mutex
	var optionSets [][2]string
	var modeSets []string
	fake := newFakeHubTransport("tui-clean-ui")
	fake.handler = func(method string, p map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/options/set":
			id, _ := p["id"].(string)
			val, _ := p["value"].(string)
			mu.Lock()
			optionSets = append(optionSets, [2]string{id, val})
			mu.Unlock()
			if id == "model" && val == "gemini-pro-orchestrator" {
				return json.RawMessage(`{
					"options":[
						{"id":"model","name":"Model","currentValue":"gemini-pro-orchestrator","options":[
							{"value":"gemini-4-neon","name":"Gemini 4 Neon"},
							{"value":"gemini-pro-orchestrator","name":"Orchestrator"}
						]},
						{"id":"mode","name":"Mode","currentValue":"default","options":[
							{"value":"default","name":"Default"},
							{"value":"plan","name":"Plan"}
						]},
						{"id":"orchestrator_planner","name":"Planner","currentValue":"Gemini 4 Neon (High)","options":[
							{"value":"Gemini 4 Neon (High)","name":"Gemini 4 Neon (High)","group":"Gemini 4 Neon","description":"high"},
							{"value":"Claude Opus 5.5 (High)","name":"Claude Opus 5.5 (High)","group":"Claude Opus 5.5","description":"high"}
						]},
						{"id":"orchestrator_executor","name":"Executor","currentValue":"Gemini 4 Hydrogen (Low)","options":[
							{"value":"Gemini 4 Hydrogen (Low)","name":"Gemini 4 Hydrogen (Low)","group":"Gemini 4 Hydrogen","description":"low"}
						]}
					]
				}`), nil
			}
			return json.RawMessage(`{}`), nil
		case "threads/mode":
			mode, _ := p["mode"].(string)
			mu.Lock()
			modeSets = append(modeSets, mode)
			mu.Unlock()
			return json.RawMessage(`{}`), nil
		}
		return json.RawMessage(`{}`), nil
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.hub = fake
	m.connected = true
	m.width = 120
	m.height = 36
	m.agents = []AgentInfo{{
		ID:           "antigravity",
		Label:        "Antigravity",
		Ready:        true,
		Capabilities: []string{"plan_mode", "session_options"},
	}}
	m.applyOpenedThread(threadOpenedMsg{
		threadID:  "agy:orch-clean",
		agent:     "antigravity",
		workspace: "/repo/modex",
		model:     "gemini-pro-orchestrator",
		mode:      "default",
		effort:    "high",
		models: []ModelInfo{
			{ID: "gemini-4-neon", DisplayName: "Gemini 4 Neon"},
			{ID: "gemini-pro-orchestrator", DisplayName: "Orchestrator"},
		},
		availableModes: []string{"default", "plan"},
		modeOptions: []ModeOption{
			{ID: "default", Label: "Default"},
			{ID: "plan", Label: "Plan"},
		},
		plannerOption: &SessionOption{
			ID:           "orchestrator_planner",
			CurrentValue: "Gemini 4 Neon (High)",
			Options: []SessionOptionChoice{
				{Value: "Gemini 4 Neon (High)", Label: "Gemini 4 Neon (High)"},
				{Value: "Claude Opus 5.5 (High)", Label: "Claude Opus 5.5 (High)"},
			},
		},
		executorOption: &SessionOption{
			ID:           "orchestrator_executor",
			CurrentValue: "Gemini 4 Hydrogen (Low)",
			Options: []SessionOptionChoice{
				{Value: "Gemini 4 Hydrogen (Low)", Label: "Gemini 4 Hydrogen (Low)"},
			},
		},
		messages: []ChatMessage{
			{ID: "m1", Role: "assistant", Text: "## Heading\nHere is `code` and a list:\n- item one"},
		},
	})

	// 1. Composer bar omits Effort on Orchestrator, P:/E:, and Mode inside card; quiet mode renders below card.
	meta := m.buildComposerMeta(false)
	if meta.ModelLabel != "Orchestrator" || meta.EffortLabel != "" {
		t.Fatalf("expected Orchestrator with empty EffortLabel, got %+v", meta)
	}
	compPlain := ansi.Strip(m.comp.View(80, true, m.planMode, "Ask", nil, meta))
	if strings.Contains(compPlain, "P:") || strings.Contains(compPlain, "E:") || strings.Contains(compPlain, "High") || strings.Contains(compPlain, "Default") {
		t.Fatalf("expected clean composer meta row without P:/E:/High/Default, got:\n%s", compPlain)
	}

	// Render transcript once to seed Markdown cache, then toggle Plan mode quietly.
	_ = m.View()
	mdBefore := m.txCache.mdRenderCount
	if mdBefore == 0 {
		t.Fatal("expected initial Markdown render count > 0")
	}

	_, modeCmd := m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if !m.planMode || m.mode != "plan" {
		t.Fatalf("expected optimistic Shift+Tab to plan mode, got mode=%q plan=%v", m.mode, m.planMode)
	}
	if m.toast != "" {
		t.Fatalf("expected quiet Shift+Tab with zero toast, got %q", m.toast)
	}
	m.Update(modeCmd())
	if m.toast != "" {
		t.Fatalf("expected zero toast after options/set mode reply, got %q", m.toast)
	}
	m.Update(modeUpdatedMsg{threadID: "agy:orch-clean", prevMode: "default", mode: "plan"})
	if m.toast != "" {
		t.Fatalf("expected zero toast after modeUpdatedMsg, got %q", m.toast)
	}
	viewPlain := ansi.Strip(m.View())
	if !strings.Contains(viewPlain, "● plan") {
		t.Fatalf("expected small quiet '● plan' below prompt card, got:\n%s", viewPlain)
	}
	if m.txCache.mdRenderCount != mdBefore {
		t.Fatalf("expected Markdown cache reused across Plan toggle (before=%d after=%d)", mdBefore, m.txCache.mdRenderCount)
	}

	// Mode update failure rolls back optimistic state cleanly (including empty initial mode).
	m.mode = "plan"
	m.planMode = true
	m.Update(modeUpdatedMsg{threadID: "agy:orch-clean", prevMode: "", hasPrevMode: true, mode: "plan", err: context.DeadlineExceeded})
	if m.planMode || m.mode != "" {
		t.Fatalf("expected failed modeUpdatedMsg rollback to empty mode, got mode=%q plan=%v", m.mode, m.planMode)
	}
	m.mode = "default"
	m.planMode = false
	m.Update(modeUpdatedMsg{threadID: "agy:orch-clean", prevMode: "default", mode: "plan", err: context.DeadlineExceeded})
	if m.planMode || m.mode != "default" {
		t.Fatalf("expected failed modeUpdatedMsg rollback to default, got mode=%q plan=%v", m.mode, m.planMode)
	}

	// 2. Selecting Orchestrator in OverlayModelPicker chains Planner -> serialized Executor -> Esc close cleanly.
	m.modelID = "gemini-4-neon"
	m.plannerOption = nil
	m.executorOption = nil
	m.overlay = OverlayModelPicker
	m.ovSelected = 1 // Orchestrator
	_, selCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.orchChainStep != 1 || selCmd == nil {
		t.Fatalf("expected orchChainStep=1 + model setOptionCmd, got step=%d cmd=%v", m.orchChainStep, selCmd)
	}
	m.Update(selCmd())
	if m.overlay != OverlayPlannerPicker || m.orchChainStep != 2 {
		t.Fatalf("expected chained OverlayPlannerPicker (step=2), got overlay=%v step=%d", m.overlay, m.orchChainStep)
	}
	m.ovSelected = 1 // Claude Opus 5.5 (High), changed from Gemini 4 Neon (High)
	_, plCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayNone || m.orchChainStep != 3 || plCmd == nil {
		t.Fatalf("expected serialized planner wait (overlay=OverlayNone step=3) before opening executor, got overlay=%v step=%d cmd=%v", m.overlay, m.orchChainStep, plCmd)
	}
	m.Update(plCmd())
	if m.overlay != OverlayExecutorPicker || m.orchChainStep != 0 {
		t.Fatalf("expected OverlayExecutorPicker after orchestrator_planner optionUpdatedMsg, got overlay=%v step=%d", m.overlay, m.orchChainStep)
	}
	m.ovSelected = 0 // Gemini 4 Hydrogen (Low) already active -> skips redundant RPC
	_, execSkipCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayNone || m.orchChainStep != 0 || execSkipCmd != nil {
		t.Fatalf("expected unchanged executor selection to skip RPC, got overlay=%v step=%d cmd=%v", m.overlay, m.orchChainStep, execSkipCmd)
	}

	// Re-selecting active Orchestrator chains Planner without RPC, and keeping unchanged Planner opens Executor without RPC.
	mu.Lock()
	setsBeforeReopen := len(optionSets)
	mu.Unlock()
	m.overlay = OverlayModelPicker
	m.ovSelected = 1 // Orchestrator (already active)
	_, reopenCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayPlannerPicker || m.orchChainStep != 2 || reopenCmd != nil {
		t.Fatalf("expected immediate OverlayPlannerPicker (step=2) without RPC when Orchestrator already active, got overlay=%v step=%d cmd=%v", m.overlay, m.orchChainStep, reopenCmd)
	}
	m.ovSelected = 1 // Claude Opus 5.5 (High) already active -> opens Executor immediately without RPC
	_, plSkipCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayExecutorPicker || m.orchChainStep != 0 || plSkipCmd != nil {
		t.Fatalf("expected unchanged planner selection to open OverlayExecutorPicker without RPC, got overlay=%v step=%d cmd=%v", m.overlay, m.orchChainStep, plSkipCmd)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone || m.orchChainStep != 0 {
		t.Fatalf("expected Esc to close executor overlay cleanly, got overlay=%v step=%d", m.overlay, m.orchChainStep)
	}
	mu.Lock()
	setsAfterReopen := len(optionSets)
	mu.Unlock()
	if setsAfterReopen != setsBeforeReopen {
		t.Fatalf("expected zero option RPCs on unchanged planner/executor selections, before=%d after=%d (%+v)", setsBeforeReopen, setsAfterReopen, optionSets)
	}
	_ = modeSets
}

func TestTUIIdleHistorySettlesStaleRunningToolsAndStopsSpinner(t *testing.T) {
	var wire historyWirePayload
	if err := json.Unmarshal([]byte(`{
		"active_turn": false,
		"active_turn_id": "",
		"messages": [
			{"id":"u1","role":"user","text":"Check workspace"},
			{"id":"cmd-idle-stale","role":"command","command":"cargo check","status":"inProgress"},
			{"id":"r-idle-stale","role":"reasoning","text":"Checking deps","status":"running"},
			{"id":"act-idle-stale","role":"agent_activity","activity_item":{"action":"started","targets":[{"id":"sub-x","label":"Helper","status":"running"}]},"status":"running"},
			{"id":"a1","role":"assistant","text":"Done checking."}
		]
	}`), &wire); err != nil {
		t.Fatalf("unmarshal idle fixture: %v", err)
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.width = 120
	m.height = 36
	m.connected = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}

	cmd := m.applyOpenedThread(threadOpenedMsg{
		threadID:   "cx-idle-stale",
		agent:      "codex",
		workspace:  "/repo/modex",
		activeTurn: wire.ActiveID,
		messages:   decodeHistoryMessages(wire.Messages),
	})
	_ = cmd

	if m.isBusy() || m.spinnerOn || m.hasRunningTool() {
		t.Fatalf("expected idle Codex thread with stale running tools to settle cleanly, busy=%v spin=%v runningTool=%v", m.isBusy(), m.spinnerOn, m.hasRunningTool())
	}
	viewPlain := ansi.Strip(m.View())
	if strings.Contains(viewPlain, "esc interrupt") {
		t.Fatalf("expected zero phantom 'esc interrupt' spinner on idle Codex thread, got:\n%s", viewPlain)
	}

	added := m.prependOlderMessages([]ChatMessage{
		{
			ID:   "older-a1",
			Role: "assistant",
			Tools: []ToolEvent{
				{ID: "old-cmd", Kind: "command", Title: "git status", Status: "running"},
			},
			Text: "Older check",
		},
	})
	if added != 1 || m.isBusy() || m.hasRunningTool() {
		t.Fatalf("expected prependOlderMessages to settle stale running tools too, added=%d busy=%v runningTool=%v", added, m.isBusy(), m.hasRunningTool())
	}
}

func TestTUIActiveTurnElapsedTimerSyncsWithHostRead(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	elapsedMs := int64(7_676_000) // 127m 56s
	userElapsedMs := int64(95_000)
	asstElapsedMs := int64(10_000)
	userStartSec := int64(1_699_999_800)

	// 1. active_turn_elapsed_ms takes top precedence.
	got := resolveActiveTurnStartedAt(historyWirePayload{
		Active:              true,
		ActiveID:            "turn-1",
		ActiveTurnElapsedMs: &elapsedMs,
	}, now)
	if !got.Equal(now.Add(-7_676_000 * time.Millisecond)) {
		t.Fatalf("expected active_turn_elapsed_ms start %v, got %v", now.Add(-7_676_000*time.Millisecond), got)
	}

	// 2. Falls back to user message elapsed_ms ahead of assistant elapsed_ms.
	got = resolveActiveTurnStartedAt(historyWirePayload{
		Active: true,
		Messages: []historyWireMsg{
			{Role: "user", Status: "inProgress", ElapsedMs: &userElapsedMs},
			{Role: "assistant", Status: "inProgress", ElapsedMs: &asstElapsedMs},
		},
	}, now)
	if !got.Equal(now.Add(-95_000 * time.Millisecond)) {
		t.Fatalf("expected user elapsed_ms start, got %v", got)
	}

	// 3. Falls back to user started_at_ms (seconds or ms normalized).
	got = resolveActiveTurnStartedAt(historyWirePayload{
		ActiveID: "turn-2",
		Messages: []historyWireMsg{
			{Role: "user", TurnID: "turn-2", StartedAtMs: &userStartSec},
		},
	}, now)
	if !got.Equal(time.Unix(userStartSec, 0)) {
		t.Fatalf("expected Unix sec normalized start, got %v", got)
	}

	// 4. Opening an active thread via applyOpenedThread renders host elapsed duration in status line.
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.width = 120
	m.height = 36
	m.connected = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}

	m.applyOpenedThread(threadOpenedMsg{
		threadID:            "cx-long",
		agent:               "codex",
		workspace:           "/repo/modex",
		activeTurn:          "turn-long",
		activeTurnStartedAt: time.Now().Add(-7_676_000 * time.Millisecond),
		messages:            []ChatMessage{{ID: "u1", Role: "user", Text: "long turn"}},
	})
	plain := ansi.Strip(m.View())
	if !strings.Contains(plain, "127m 56s") {
		t.Fatalf("expected TUI footer timer to match host elapsed (127m 56s), got:\n%s", plain)
	}
}

func TestTUIHorizonSurfaceHardeningConfigAndEdgeCases(t *testing.T) {
	// 1. config.go permissions (0700 dir / 0600 file), malformed JSON recovery, empty-path no-op, DefaultConfigPath.
	if err := saveTUIConfig("", TUIConfig{ShowHomeRecent: true}); err != nil {
		t.Fatalf("empty ConfigPath must be a no-op, got %v", err)
	}
	if def := loadTUIConfig(""); def.ShowHomeRecent {
		t.Fatalf("expected zero value for empty ConfigPath, got %+v", def)
	}
	if defPath := DefaultConfigPath(); defPath == "" {
		t.Fatal("expected non-empty DefaultConfigPath()")
	}

	tmpDir := t.TempDir()
	cfgDir := filepath.Join(tmpDir, "nested-modex")
	cfgFile := filepath.Join(cfgDir, "tui.json")
	if err := saveTUIConfig(cfgFile, TUIConfig{ShowHomeRecent: true}); err != nil {
		t.Fatalf("saveTUIConfig failed: %v", err)
	}
	if loaded := loadTUIConfig(cfgFile); !loaded.ShowHomeRecent {
		t.Fatalf("expected ShowHomeRecent=true loaded back from %s", cfgFile)
	}
	if runtime.GOOS != "windows" {
		dInfo, err := os.Stat(cfgDir)
		if err != nil || dInfo.Mode().Perm() != 0o700 {
			t.Fatalf("expected 0700 config dir perm, got mode=%v err=%v", dInfo.Mode().Perm(), err)
		}
		fInfo, err := os.Stat(cfgFile)
		if err != nil || fInfo.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 config file perm, got mode=%v err=%v", fInfo.Mode().Perm(), err)
		}
	}
	if err := os.WriteFile(cfgFile, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatalf("corrupt write: %v", err)
	}
	if recovered := loadTUIConfig(cfgFile); recovered.ShowHomeRecent {
		t.Fatalf("expected malformed JSON to fall back safely to default, got %+v", recovered)
	}

	// 2. /settings recent subcommands, tui_settings palette action, and surfaced write errors inside OverlaySettings.
	blockingFile := filepath.Join(tmpDir, "not-a-dir")
	if err := os.WriteFile(blockingFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	badCfgPath := filepath.Join(blockingFile, "tui.json")
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", ConfigPath: badCfgPath})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 28})
	m.connected = true
	m.bootstrapLoaded = true

	m.executePaletteAction("tui_settings")
	if m.overlay != OverlaySettings {
		t.Fatalf("expected tui_settings palette action to open OverlaySettings, got %v", m.overlay)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	settingsView := ansi.Strip(m.View())
	if !strings.Contains(settingsView, "Saved in memory only (config write failed:") {
		t.Fatalf("expected config write failure surfaced visibly inside OverlaySettings modal, got:\n%s", settingsView)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone || !strings.Contains(m.toast, "Saved in memory only") {
		t.Fatalf("expected Esc to close OverlaySettings while preserving failure toast, overlay=%v toast=%q", m.overlay, m.toast)
	}

	// Switch to valid path and verify /settings recent off|on|toggle|invalid.
	goodCfg := filepath.Join(tmpDir, "sub", "tui.json")
	m.opts.ConfigPath = goodCfg
	m.comp.SetText("/settings recent off")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.ShowHomeRecent || loadTUIConfig(goodCfg).ShowHomeRecent {
		t.Fatal("expected /settings recent off persisted as false")
	}
	m.comp.SetText("/settings recent on")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.cfg.ShowHomeRecent || !loadTUIConfig(goodCfg).ShowHomeRecent {
		t.Fatal("expected /settings recent on persisted as true")
	}
	m.comp.SetText("/settings recent toggle")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.cfg.ShowHomeRecent {
		t.Fatal("expected /settings recent toggle to flip back to false")
	}
	m.comp.SetText("/settings bogus")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !strings.Contains(m.noticeText, "Usage: /settings") {
		t.Fatalf("expected usage notice on invalid /settings args, got %q", m.noticeText)
	}

	// 3. Multi-line session preview/title and narrow widths (24 cols) keep transparent sidebar │ hairline & Home RECENT single-line.
	m.noticeText = ""
	m.cfg.ShowHomeRecent = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.agentID = "codex"
	m.sessions = []SessionItem{
		{ID: "s1", Agent: "codex", Title: "Line one preview\nLine two broken\tindent", Workspace: "/repo/modex", UpdatedAt: time.Now().UnixMilli()},
	}
	m.Update(tea.WindowSizeMsg{Width: 40, Height: 26})
	narrowHome := ansi.Strip(m.View())
	for _, line := range strings.Split(narrowHome, "\n") {
		if strings.Contains(line, "Line two broken") {
			t.Fatalf("multi-line preview leaked second line into Home RECENT:\n%s", narrowHome)
		}
		if w := ansi.StringWidth(line); w > 40 {
			t.Fatalf("narrow Home line exceeded clamped min width 40 (%d): %q", w, line)
		}
	}

	m.threadID = "s1"
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 26})
	m.sidebarOpen = true
	sideRows := strings.Split(ansi.Strip(m.View()), "\n")
	sideW := m.sidebarWidth()
	if len(sideRows) != 26 {
		t.Fatalf("expected exact 26 sidebar/main rows with multiline title, got %d", len(sideRows))
	}
	for i, r := range sideRows {
		if strings.Contains(r, "Line two broken") {
			t.Fatalf("row %d leaked newline from session title into sidebar: %q", i, r)
		}
		if runes := []rune(r); len(runes) <= sideW || runes[sideW-1] != '│' {
			t.Fatalf("row %d broke sidebar hairline boundary col %d: %q", i, sideW-1, r)
		}
	}

	// 4. Short-height Home (h=16) with scrolled '/' Commands popup + active notice keeps selected item & notice visible.
	m.threadID = ""
	m.sidebarOpen = false
	m.Update(tea.WindowSizeMsg{Width: 90, Height: 16})
	m.noticeText = "Floating status notice visible"
	m.comp.SetText("/")
	m.refreshSlashMatches()
	if len(m.slashMatches) > 6 {
		m.slashSel = len(m.slashMatches) - 1
	}
	shortHome := ansi.Strip(m.View())
	if !strings.Contains(shortHome, "Floating status notice visible") {
		t.Fatalf("expected notice preserved on short Home viewport (h=16), got:\n%s", shortHome)
	}
	wantSelected := "/" + m.slashMatches[m.slashSel].Name
	if !strings.Contains(shortHome, "▸ "+wantSelected) {
		t.Fatalf("expected selected slash item %q visible above notice/composer on short h=16 viewport, got:\n%s", wantSelected, shortHome)
	}

	// 5. Left-sidebar open MouseMsg coordinate guard: X < lastSideW ignored; X >= lastSideW toggles Tech steps.
	m.noticeText = ""
	m.comp.Clear()
	m.threadID = "s1"
	m.detail = DetailTech
	m.messages = []ChatMessage{{
		ID:    "a-step",
		Role:  "assistant",
		Tools: []ToolEvent{{ID: "t1", Kind: "command", Title: "go version", Status: "completed"}},
		Text:  "Checked.",
	}}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})
	m.sidebarOpen = true
	m.View()
	stepY := -1
	for y, k := range m.stepHitRows {
		if k != "" {
			stepY = y
			break
		}
	}
	if stepY < 0 || m.lastSideW == 0 {
		t.Fatalf("expected stepY >= 0 and lastSideW > 0, got stepY=%d sideW=%d", stepY, m.lastSideW)
	}
	m.Update(tea.MouseMsg{X: 2, Y: stepY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.expandedSteps[m.stepHitRows[stepY]] {
		t.Fatal("click inside left sidebar [0..lastSideW) must not toggle main-pane step details")
	}
	m.Update(tea.MouseMsg{X: m.lastSideW + 4, Y: stepY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if !m.expandedSteps[m.stepHitRows[stepY]] {
		t.Fatal("click inside main pane [lastSideW..lastSideW+lastMainW) should expand Tech step details")
	}

	// 6. Horizon Beam handles Plan pink accent, ASCII profile fallback, and extreme/negative beamTick without panics.
	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	planPink := strings.TrimSuffix(lipgloss.NewStyle().Foreground(lipgloss.Color("#f5c2e7")).Render("─"), "─\x1b[0m")
	beamPlan := renderHorizonBeam(60, true, false, true, 0)
	lipgloss.SetColorProfile(termenv.Ascii)
	beamAscii := renderHorizonBeam(40, true, true, false, -5)
	beamHuge := renderHorizonBeam(20, true, true, false, 1<<30)
	lipgloss.SetColorProfile(prevProf)
	if !strings.Contains(beamPlan, planPink) {
		t.Fatalf("expected Plan mode Horizon Beam to use pink #f5c2e7")
	}
	if ansi.StringWidth(ansi.Strip(beamAscii)) != 40 || ansi.StringWidth(ansi.Strip(beamHuge)) != 20 {
		t.Fatalf("expected exact width under ASCII fallback & extreme beamTick")
	}
	_ = io.Discard
}

func TestTUITopRightTransparentToastOverlayAndAutoExpiry(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	// 1. Tone mapping, shrink-to-fit, 2-line cap, and strict zero-background transparency.
	for _, tc := range []struct {
		name string
		tone toastTone
		text string
		fg   lipgloss.Color
	}{
		{"success", toastToneSuccess, "copied to clipboard", colorGreen},
		{"warn", toastToneWarn, "Clipboard is empty", colorYellow},
		{"error", toastToneError, "Request failed: boom", colorRed},
	} {
		rendered := renderFloatingToast(tc.text, tc.tone, 80)
		if strings.Contains(rendered, "48;") {
			t.Fatalf("%s toast leaked ANSI background code into transparent glass: %q", tc.name, rendered)
		}
		wantDot := lipgloss.NewStyle().Foreground(tc.fg).Render("● ")
		if !strings.Contains(rendered, wantDot) || !strings.Contains(rendered, "┌") || !strings.Contains(rendered, "┘") {
			t.Fatalf("%s toast missing thin border or %v dot: %q", tc.name, tc.fg, rendered)
		}
		lines := strings.Split(ansi.Strip(rendered), "\n")
		if len(lines) != 3 || ansi.StringWidth(lines[0]) > 35 {
			t.Fatalf("%s toast did not shrink-to-fit compactly, got width=%d lines=%v", tc.name, ansi.StringWidth(lines[0]), lines)
		}
	}
	longToast := renderFloatingToast(strings.Repeat("word ", 40), toastToneSuccess, 80)
	if rows := strings.Split(ansi.Strip(longToast), "\n"); len(rows) > 4 || !strings.Contains(longToast, "…") {
		t.Fatalf("expected long toast capped at 2 content lines (4 box rows) with ellipsis, got %d rows:\n%s", len(rows), ansi.Strip(longToast))
	}

	// 2. Top-right placement across Home, Chat, Chat+Sidebar (respects sideW boundary), and Modal Overlay.
	msgCh := make(chan tea.Msg, 8)
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.sendMsg = func(msg tea.Msg) { msgCh <- msg }
	m.toastTTL = 15 * time.Millisecond
	defer m.closeHub()
	m.connected = true
	m.bootstrapLoaded = true
	m.agents = []AgentInfo{{ID: "antigravity", Label: "Antigravity", Ready: true}}
	m.agentID = "antigravity"
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 26})

	// Keypresses must NOT clear an active toast; idle Esc dismisses it immediately.
	m.Update(clipboardPasteMsg{})
	if m.toast != "Clipboard is empty" {
		t.Fatalf("expected empty clipboard toast, got %q", m.toast)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if m.toast != "Clipboard is empty" {
		t.Fatalf("expected keypress not to clear active toast, got %q", m.toast)
	}
	homePlain := ansi.Strip(m.View())
	homeLines := strings.Split(homePlain, "\n")
	if len(homeLines) < 5 || !strings.Contains(strings.Join(homeLines[1:4], "\n"), "● Clipboard is empty") {
		t.Fatalf("expected toast in top-right rows 1..3 on Home, got:\n%s", homePlain)
	}
	if strings.Contains(homeLines[len(homeLines)-2], "Clipboard is empty") {
		t.Fatalf("expected bottom footer free of toast text on Home, got footer %q", homeLines[len(homeLines)-2])
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.toast != "" {
		t.Fatalf("expected idle Esc to clear toast, got %q", m.toast)
	}

	// Chat + Sidebar preserves border column sideW-1 and overlays cleanly right of sidebar.
	m.threadID = "agy:toast"
	m.sidebarOpen = true
	m.Update(clipboardPasteMsg{})
	chatSidePlain := ansi.Strip(m.View())
	sideRows := strings.Split(chatSidePlain, "\n")
	sideW := m.sidebarWidth()
	if len(sideRows) != 26 || sideW <= 0 {
		t.Fatalf("expected 26 rows with sidebar active, got %d (sideW=%d)", len(sideRows), sideW)
	}
	for i, r := range sideRows {
		runes := []rune(r)
		if len(runes) <= sideW || runes[sideW-1] != '│' {
			t.Fatalf("row %d lost sidebar separator col %d under top-right toast: %q", i, sideW-1, r)
		}
		if i >= 1 && i <= 3 {
			rightSlice := string(runes[sideW:])
			if !strings.Contains(rightSlice, "│") && !strings.Contains(rightSlice, "┌") && !strings.Contains(rightSlice, "└") {
				t.Fatalf("expected toast box inside main pane on row %d, got rightSlice=%q", i, rightSlice)
			}
		}
	}

	// Modal Overlay still surfaces top-right toast.
	m.overlay = OverlaySettings
	ovPlain := ansi.Strip(m.View())
	if !strings.Contains(strings.Join(strings.Split(ovPlain, "\n")[1:4], "\n"), "● Clipboard is empty") {
		t.Fatalf("expected top-right toast preserved over modal overlay, got:\n%s", ovPlain)
	}
	m.overlay = OverlayNone
	m.sidebarOpen = false

	// 3. Stale sequence guard & non-blocking AfterFunc auto-expiry under -race.
	staleSeq := m.toastSeq - 1
	m.Update(toastExpireMsg{seq: staleSeq})
	if m.toast == "" {
		t.Fatal("stale toastExpireMsg sequence must not clear active toast")
	}
	deadline := time.After(2 * time.Second)
	for m.toast != "" {
		select {
		case exp := <-msgCh:
			m.Update(exp)
		case <-deadline:
			t.Fatalf("timed out waiting for non-blocking toastExpireMsg, toast=%q seq=%d", m.toast, m.toastSeq)
		}
	}

	// New notice cancels/clears prior toast cleanly.
	m.Update(clipboardPasteMsg{})
	if noticeCmd := m.showNotice("Superseding notice", true); noticeCmd == nil || m.toast != "" || m.noticeText != "Superseding notice" {
		t.Fatalf("expected showNotice to clear prior toast and activate notice, toast=%q notice=%q cmd=%v", m.toast, m.noticeText, noticeCmd)
	}
	m.clearNotice()

	// 4. Single Braille spinner lives ONLY inside composer meta row in both Chat and Orchestrator views.
	m.activeTurn = "turn-spin"
	m.spinnerIdx = 2
	spinChar := spinnerFrames[2]
	chatBusyLines := strings.Split(ansi.Strip(m.View()), "\n")
	if !strings.Contains(ansi.Strip(m.View()), spinChar+" Antigravity") {
		t.Fatalf("expected single spinner next to Antigravity in composer slab, got:\n%s", strings.Join(chatBusyLines, "\n"))
	}
	for _, l := range chatBusyLines {
		if strings.Contains(l, "Working") && strings.Contains(l, "esc interrupt") && strings.Contains(l, spinChar) {
			t.Fatalf("expected zero spinner in Chat bottom Working footer row, got %q", l)
		}
	}

	m.activeOrchRunID = "orch_spin_only"
	m.orchRuns = []OrchRunSummary{{
		ID: "orch_spin_only", Title: "Spin check", Goal: "Verify single spinner", Status: "running",
		Steps: []OrchRunStep{{Role: "implementer", Status: "running"}},
	}}
	orchLines := strings.Split(ansi.Strip(m.View()), "\n")
	if !strings.Contains(strings.Join(orchLines, "\n"), spinChar+" Orchestrator") {
		t.Fatalf("expected single spinner next to Orchestrator in composer slab, got:\n%s", strings.Join(orchLines, "\n"))
	}
	for _, l := range orchLines {
		if strings.Contains(l, "Working") && strings.Contains(l, "esc stop") && strings.Contains(l, spinChar) {
			t.Fatalf("expected zero spinner in Orchestrator bottom Working footer row, got %q", l)
		}
	}
}

func TestTUIAgentsLocalCacheStaleWhileRevalidateAndFastHydration(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	stateDir := t.TempDir()
	fake := newFakeHubTransport("inst-agent-cache")
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[
				{"id":"codex","label":"Codex","ready":true,"auth_summary":"secret@example.com","capabilities":["session_lifecycle","session_options"]},
				{"id":"antigravity","label":"Antigravity","ready":true,"capabilities":["session_lifecycle","session_options"]}
			]}`), nil
		case "models/list":
			return json.RawMessage(`{"data":[{"id":"claude-sonnet-4","display_name":"Claude Sonnet 4","default":true}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"data":[{"id":"agy:recent","agent":"antigravity","title":"Recent AGY","workspace":"/repo/modex","updated_at":1775000000}]}`), nil
		case "orchestrator/run/list", "workers/list", "worktrees/list":
			return json.RawMessage(`{"data":[]}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}

	// 1. Cold start: skeleton shown before hub connect; agentsLoadedMsg hydrates BEFORE bootstrapDataMsg and writes 0600 cache.
	m1 := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer m1.closeHub()
	m1.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	bonePill := renderBoneBar(10, colorSurface0)
	coldRaw := m1.View()
	coldPlain := ansi.Strip(coldRaw)
	if !strings.Contains(coldPlain, "Loading…") || !strings.Contains(coldRaw, bonePill) {
		t.Fatalf("expected cold start Home to show agent bone skeletons before cache exists, got:\n%s", coldPlain)
	}
	m1.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-agent-cache"}})
	_, agCmd := m1.Update(m1.loadAgentsFastCmd()())
	if m1.agentID != "codex" {
		t.Fatalf("expected initial ready agent codex selected from fast agents/list, got %q", m1.agentID)
	}
	fastPlain := ansi.Strip(m1.View())
	if strings.Contains(fastPlain, "Loading…") || !strings.Contains(fastPlain, "Codex") || !strings.Contains(fastPlain, "Antigravity") {
		t.Fatalf("expected agentsLoadedMsg to render real agent pills before bootstrapDataMsg, got:\n%s", fastPlain)
	}
	for _, msg := range runTeaBatchAndCollect(agCmd) {
		m1.Update(msg)
	}
	if m1.modelID != "claude-sonnet-4" {
		t.Fatalf("expected loadModelsCmd after fast agents load to populate model, got %q", m1.modelID)
	}
	cachePath := agentsCachePath(stateDir)
	info, err := os.Stat(cachePath)
	if err != nil {
		t.Fatalf("expected cache file written at %s: %v", cachePath, err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 cache permissions, got %o", perm)
		}
	}
	rawCache, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatalf("read cache file: %v", err)
	}
	if strings.Contains(string(rawCache), "secret@example.com") || strings.Contains(string(rawCache), "auth_summary") {
		t.Fatalf("expected cache file to omit auth_summary secrets, got:\n%s", rawCache)
	}

	// 2. Warm start #2 reads cached agents at T=0ms without skeletons; manual Shift+Tab is preserved on bootstrapDataMsg.
	m2 := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer m2.closeHub()
	m2.Update(tea.WindowSizeMsg{Width: 110, Height: 30})
	if !m2.agentsFromCache || len(m2.agents) != 2 || m2.agentID != "codex" {
		t.Fatalf("expected warm T=0ms cache hydration, agentsFromCache=%v agentID=%q agents=%+v", m2.agentsFromCache, m2.agentID, m2.agents)
	}
	warmRaw := m2.View()
	warmPlain := ansi.Strip(warmRaw)
	if strings.Contains(warmPlain, "Loading…") || strings.Contains(warmRaw, bonePill) || !strings.Contains(warmPlain, "Codex") {
		t.Fatalf("expected zero skeleton bars on warm cached Home launch, got:\n%s", warmPlain)
	}
	_, cycCmd := m2.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	for _, msg := range runTeaBatchAndCollect(cycCmd) {
		m2.Update(msg)
	}
	if m2.agentID != "antigravity" || m2.homeAgentAutoPicked {
		t.Fatalf("expected manual Shift+Tab to clear homeAgentAutoPicked and select antigravity, got agent=%q auto=%v", m2.agentID, m2.homeAgentAutoPicked)
	}
	m2.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-agent-cache"}})
	if !m2.pendingBootstrapOpen {
		t.Fatal("expected pendingBootstrapOpen true on warm cache connect so bootstrap refreshes recency")
	}
	// Late bootstrap with recent session on codex must NOT override manual Shift+Tab selection.
	_, bsCmd := m2.Update(bootstrapDataMsg{
		agents:   m2.agents,
		sessions: []SessionItem{{ID: "cx:recent", Agent: "codex", Title: "Recent CX"}},
	})
	for _, msg := range runTeaBatchAndCollect(bsCmd) {
		m2.Update(msg)
	}
	if m2.agentID != "antigravity" {
		t.Fatalf("expected manual Shift+Tab choice preserved after bootstrapDataMsg, got %q", m2.agentID)
	}

	// 3. Auto-picked launch #3 updates to most recent session agent when bootstrapDataMsg arrives, and refreshes models on agentsLoadedMsg.
	m3 := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer m3.closeHub()
	m3.Update(hubConnectedMsg{client: fake, ep: supervisor.Endpoint{Instance: "inst-agent-cache"}})
	_, revalCmd := m3.Update(agentsLoadedMsg{agents: m1.agents})
	for _, msg := range runTeaBatchAndCollect(revalCmd) {
		m3.Update(msg)
	}
	if m3.modelID != "claude-sonnet-4" {
		t.Fatalf("expected revalidation agentsLoadedMsg to populate model for cached agent, got %q", m3.modelID)
	}
	_, bsAutoCmd := m3.Update(bootstrapDataMsg{
		agents:   m1.agents,
		sessions: []SessionItem{{ID: "agy:recent", Agent: "antigravity", Title: "Recent AGY"}},
	})
	for _, msg := range runTeaBatchAndCollect(bsAutoCmd) {
		m3.Update(msg)
	}
	if m3.agentID != "antigravity" {
		t.Fatalf("expected auto-picked cached launch to refine to most recent session agent antigravity, got %q", m3.agentID)
	}

	// 4. Corrupt and expired cache files fall back safely to empty/skeleton.
	if err := os.WriteFile(cachePath, []byte("{corrupt json"), 0o600); err != nil {
		t.Fatal(err)
	}
	mCorrupt := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer mCorrupt.closeHub()
	if len(mCorrupt.agents) != 0 || mCorrupt.agentsFromCache {
		t.Fatalf("expected corrupt cache ignored cleanly, got agents=%+v fromCache=%v", mCorrupt.agents, mCorrupt.agentsFromCache)
	}

	expiredPayload, _ := json.Marshal(tuiAgentsCache{
		Version:     tuiAgentsCacheVersion,
		UpdatedAt:   time.Now().Add(-8 * 24 * time.Hour),
		LastAgentID: "codex",
		Agents:      []cachedAgentEntry{{ID: "codex", Label: "Codex", Ready: true}},
	})
	if err := os.WriteFile(cachePath, expiredPayload, 0o600); err != nil {
		t.Fatal(err)
	}
	mExpired := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer mExpired.closeHub()
	if len(mExpired.agents) != 0 || mExpired.agentsFromCache {
		t.Fatalf("expected expired cache (>7d) ignored cleanly, got agents=%+v fromCache=%v", mExpired.agents, mExpired.agentsFromCache)
	}
}

func TestTUIReviewRegressionsWideRuneToastRepeatTTLUnreadyFallbackAndSpinners(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProfile)

	// 1. Wide CJK/emoji straddling startX and endX in overlayTopRightToast must keep exact cell width == w (zero +1 overflow).
	const termW, termH = 81, 14
	toastBox := renderFloatingToast("ok", toastToneSuccess, termW)
	wideRow := strings.Repeat("語", 40) + "a" // 81 display cells: 40 double-width runes + 1 ASCII col
	baseLines := make([]string, termH)
	for i := range baseLines {
		if i == 1 || i == 2 || i == 3 {
			baseLines[i] = wideRow
		} else {
			baseLines[i] = strings.Repeat("x", termW)
		}
	}
	composited := overlayTopRightToast(strings.Join(baseLines, "\n"), toastBox, termW, termH, 0)
	for i, row := range strings.Split(composited, "\n") {
		if rw := ansi.StringWidth(row); rw != termW {
			t.Fatalf("row %d overflowed width under wide CJK toast cut: got %d want %d (%q)", i, rw, termW, ansi.Strip(row))
		}
	}

	// 2. Repeated identical toast messages MUST advance toastSeq and reset TTL timer; raw non-keyword errors stay red Error tone.
	msgCh := make(chan tea.Msg, 8)
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.sendMsg = func(msg tea.Msg) { msgCh <- msg }
	m.toastTTL = 25 * time.Millisecond
	defer m.closeHub()
	m.connected = true
	m.bootstrapLoaded = true
	m.Update(tea.WindowSizeMsg{Width: 112, Height: 26})

	m.Update(clipboardPasteMsg{})
	seq1 := m.toastSeq
	m.Update(clipboardPasteMsg{})
	seq2 := m.toastSeq
	if m.toast != "Clipboard is empty" || seq2 <= seq1 {
		t.Fatalf("expected second identical clipboardPasteMsg toast to increment toastSeq (%d -> %d)", seq1, seq2)
	}
	m.Update(toastExpireMsg{seq: seq1})
	if m.toast == "" {
		t.Fatal("stale seq1 from first identical toast must not expire refreshed toast")
	}
	m.Update(toastExpireMsg{seq: seq2})
	if m.toast != "" {
		t.Fatalf("expected matching seq2 to expire repeated toast, got %q", m.toast)
	}

	// Raw error without "error"/"failed" keywords from homePromptStartedMsg / clipboardPasteMsg renders red toastToneError.
	m.Update(clipboardPasteMsg{err: errors.New("context deadline exceeded")})
	errToastRaw := m.View()
	wantRedDot := lipgloss.NewStyle().Foreground(colorRed).Render("● ")
	if !strings.Contains(errToastRaw, wantRedDot) || !strings.Contains(ansi.Strip(errToastRaw), "context deadline exceeded") {
		t.Fatalf("expected explicit toastToneError red dot on non-keyword error string, got:\n%s", errToastRaw)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// 3. Single spinner exclusively inside composer slab across Home pendingTurn, Orch skeleton, and Orch step-0, plus 1-row bottom breathing & Orch+sidebar toast.
	m.agents = []AgentInfo{{ID: "antigravity", Label: "Antigravity", Ready: true}}
	m.agentID = "antigravity"
	m.pendingTurn = true
	m.spinnerIdx = 3
	spinChar := spinnerFrames[3]
	homeBusyLines := strings.Split(ansi.Strip(m.View()), "\n")
	if strings.TrimSpace(homeBusyLines[len(homeBusyLines)-1]) != "" {
		t.Fatalf("expected 1 trailing breathing row on Home bottom, got last row %q", homeBusyLines[len(homeBusyLines)-1])
	}
	for _, l := range homeBusyLines {
		if strings.Contains(l, "starting session") && strings.Contains(l, spinChar) {
			t.Fatalf("expected zero secondary Braille spinner in Home footer, got %q", l)
		}
	}
	m.pendingTurn = false

	m.activeOrchRunID = "orch_loading_spin"
	m.orchLoadingRunID = "orch_loading_spin"
	m.sidebarOpen = true
	m.Update(clipboardPasteMsg{})
	orchSkelPlain := ansi.Strip(m.View())
	orchSkelLines := strings.Split(orchSkelPlain, "\n")
	sideW := m.sidebarWidth()
	if runesLast := []rune(orchSkelLines[len(orchSkelLines)-1]); len(runesLast) <= sideW || strings.TrimSpace(string(runesLast[sideW:])) != "" {
		t.Fatalf("expected 1 trailing breathing row on Orch main-pane bottom, got %q", orchSkelLines[len(orchSkelLines)-1])
	}
	for i, r := range orchSkelLines {
		runes := []rune(r)
		if len(runes) <= sideW || runes[sideW-1] != '│' {
			t.Fatalf("Orch+sidebar row %d broke sidebar boundary %d under top-right toast: %q", i, sideW-1, r)
		}
	}
	for _, l := range orchSkelLines {
		if strings.Contains(l, "Loading Orchestrator run") && strings.Contains(l, spinChar) {
			t.Fatalf("expected zero secondary spinner in Orch loading skeleton, got %q", l)
		}
	}
	m.orchLoadingRunID = ""
	m.orchRuns = []OrchRunSummary{{ID: "orch_loading_spin", Title: "Step0", Goal: "Start", Status: "running"}}
	for _, l := range strings.Split(ansi.Strip(m.View()), "\n") {
		if strings.Contains(l, "Starting multi-agent pipeline") && strings.Contains(l, spinChar) {
			t.Fatalf("expected zero secondary spinner in Orch step-0 pipeline notice, got %q", l)
		}
	}
	m.activeOrchRunID = ""
	m.sidebarOpen = false

	// 4. agentsLoadedMsg respects m.loadingThread != "" guard AND clears stale models/effort/usage/flags on unready switch.
	fake := newFakeHubTransport("inst-unready-guard")
	fake.handler = func(method string, _ map[string]any) (json.RawMessage, error) {
		if method == "models/list" {
			return json.RawMessage(`{"data":[{"id":"gemini-4","display_name":"Gemini 4","default":true}]}`), nil
		}
		return json.RawMessage(`{"data":[]}`), nil
	}
	mGuard := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer mGuard.closeHub()
	mGuard.connected = true
	mGuard.hub = fake
	mGuard.agents = []AgentInfo{{ID: "codex", Ready: true}, {ID: "antigravity", Ready: true}}
	mGuard.agentID = "codex"
	mGuard.models = []ModelInfo{{ID: "gpt-5-codex", DisplayName: "GPT-5 Codex"}}
	mGuard.modelID = "gpt-5-codex"
	mGuard.effort = "high"
	mGuard.usage = &SessionUsage{PlanType: "Plus"}
	mGuard.userSetModel = true
	mGuard.userSetEffort = true
	mGuard.mode = "plan"
	mGuard.planMode = true

	// Mid-open loadingThread != "" must ignore agentsLoadedMsg Home mutation.
	mGuard.loadingThread = "cx:opening"
	mGuard.Update(agentsLoadedMsg{agents: []AgentInfo{{ID: "codex", Ready: false}, {ID: "antigravity", Ready: true}}})
	if mGuard.agentID != "codex" || mGuard.modelID != "gpt-5-codex" || mGuard.usage == nil {
		t.Fatalf("expected loadingThread guard to prevent Home state reset while opening session, got agent=%q model=%q usage=%+v", mGuard.agentID, mGuard.modelID, mGuard.usage)
	}

	// Clearing loadingThread and re-receiving agentsLoadedMsg switches cleanly and clears codex's stale state.
	mGuard.loadingThread = ""
	mGuard.Update(agentsLoadedMsg{agents: []AgentInfo{{ID: "codex", Ready: false}, {ID: "antigravity", Ready: true}}})
	if mGuard.agentID != "antigravity" || mGuard.modelID != "" || mGuard.effort != "" || mGuard.usage != nil || mGuard.userSetModel || mGuard.userSetEffort || mGuard.planMode {
		t.Fatalf("expected unready fallback in agentsLoadedMsg to clear stale codex state, got agent=%q model=%q effort=%q usage=%+v userModel=%v plan=%v",
			mGuard.agentID, mGuard.modelID, mGuard.effort, mGuard.usage, mGuard.userSetModel, mGuard.planMode)
	}

	// 5. bootstrapDataMsg unready fallback clears stale selection state AND preserves manual Shift+Tab choice across instanceChanged reload.
	mBoot := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer mBoot.closeHub()
	mBoot.agents = []AgentInfo{{ID: "codex", Ready: true}, {ID: "antigravity", Ready: true}}
	mBoot.agentID = "codex"
	mBoot.models = []ModelInfo{{ID: "gpt-5-codex", DisplayName: "GPT-5 Codex"}}
	mBoot.modelID = "gpt-5-codex"
	mBoot.effort = "high"
	mBoot.usage = &SessionUsage{PlanType: "Pro"}
	mBoot.pendingBootstrapOpen = true
	mBoot.Update(bootstrapDataMsg{
		agents: []AgentInfo{{ID: "codex", Ready: false}, {ID: "antigravity", Ready: true}},
	})
	if mBoot.agentID != "antigravity" || mBoot.modelID != "" || mBoot.effort != "" || mBoot.usage != nil {
		t.Fatalf("expected bootstrapDataMsg unready fallback to clear stale codex state, got agent=%q model=%q effort=%q usage=%+v",
			mBoot.agentID, mBoot.modelID, mBoot.effort, mBoot.usage)
	}

	// User manually picks codex via Shift+Tab -> hub reconnects with instanceChanged -> second bootstrapDataMsg must keep codex!
	mBoot.agents = []AgentInfo{{ID: "codex", Ready: true}, {ID: "antigravity", Ready: true}}
	mBoot.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if mBoot.agentID != "codex" || mBoot.homeAgentAutoPicked {
		t.Fatalf("expected manual Shift+Tab to codex with homeAgentAutoPicked=false, got agent=%q auto=%v", mBoot.agentID, mBoot.homeAgentAutoPicked)
	}
	mBoot.instance = "inst-old"
	readyFake := newFakeHubTransport("inst-new")
	mBoot.Update(hubConnectedMsg{client: readyFake, ep: supervisor.Endpoint{Instance: "inst-new"}})
	mBoot.Update(bootstrapDataMsg{
		agents:   []AgentInfo{{ID: "codex", Ready: true}, {ID: "antigravity", Ready: true}},
		sessions: []SessionItem{{ID: "agy:top", Agent: "antigravity", Title: "Top AGY"}},
	})
	if mBoot.agentID != "codex" || mBoot.homeAgentAutoPicked {
		t.Fatalf("expected manual Shift+Tab choice preserved across instanceChanged reconnect & bootstrapDataMsg, got agent=%q auto=%v",
			mBoot.agentID, mBoot.homeAgentAutoPicked)
	}
}

func TestTUIRunCleanQuitSpinnerGenHubLeakAndStaleAsyncGuards(t *testing.T) {
	// 1. Ctrl+C quit via runProgram must return nil (NOT tea.ErrProgramKilled).
	var quitHubClosed atomic.Bool
	quitFake := newFakeHubTransport("inst-quit")
	connected := make(chan struct{})
	var connOnce sync.Once
	quitFake.handler = func(_ string, _ map[string]any) (json.RawMessage, error) {
		connOnce.Do(func() { close(connected) })
		return json.RawMessage(`{}`), nil
	}
	inR, inW := io.Pipe()
	defer inR.Close()
	defer inW.Close()
	go func() {
		select {
		case <-connected:
		case <-time.After(5 * time.Second):
		}
		_, _ = inW.Write([]byte{3}) // Ctrl+C
		_ = inW.Close()
	}()
	err := runProgram(
		context.Background(),
		Options{
			Workspace: "/repo/modex",
			Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
				return quitFake, supervisor.Endpoint{Instance: "inst-quit"}, nil
			},
		},
		tea.WithInput(inR),
		tea.WithOutput(io.Discard),
		tea.WithoutRenderer(),
	)
	if err != nil {
		t.Fatalf("expected clean nil return on Ctrl+C quit, got %v", err)
	}
	select {
	case <-connected:
	default:
		t.Fatal("expected HubTransport attached and queried before Ctrl+C quit")
	}
	select {
	case <-quitFake.Done():
		quitHubClosed.Store(true)
	case <-time.After(2 * time.Second):
	}
	if !quitHubClosed.Load() {
		t.Fatal("expected connected HubTransport closed on clean Ctrl+C quit")
	}

	// 2. dialHubCmd canceled mid-dial and hubConnectedMsg while quitting must close HubTransport.
	mDial := NewModel(context.Background(), Options{
		Workspace: "/repo/modex",
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return nil, supervisor.Endpoint{}, nil
		},
	})
	lateHub := newFakeHubTransport("inst-late-dial")
	mDial.opts.Dialer = func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
		mDial.cancel()
		return lateHub, supervisor.Endpoint{Instance: "inst-late-dial"}, nil
	}
	res := mDial.dialHubCmd()()
	if msg, ok := res.(hubConnectedMsg); !ok || msg.client != nil || msg.err == nil {
		t.Fatalf("expected canceled dialHubCmd to drop client and return err, got %+v", res)
	}
	select {
	case <-lateHub.Done():
	default:
		t.Fatal("expected canceled dialHubCmd to close returned HubTransport immediately")
	}

	mQuit := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer mQuit.closeHub()
	mQuit.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	lateArriving := newFakeHubTransport("inst-arrived-after-quit")
	_, qCmd := mQuit.Update(hubConnectedMsg{client: lateArriving})
	if qCmd != nil || mQuit.hub != nil {
		t.Fatalf("expected hubConnectedMsg while quitting ignored, hub=%v cmd=%v", mQuit.hub, qCmd)
	}
	select {
	case <-lateArriving.Done():
	default:
		t.Fatal("expected hubConnectedMsg while quitting to close late HubTransport")
	}

	// 3. spinnerGen drops stale 90ms ticker chains across idle -> busy transitions.
	mSpin := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer mSpin.closeHub()
	mSpin.threadID = "cc:spin-gen"
	mSpin.pendingTurn = true
	cmd1 := mSpin.ensureSpinnerCmd()
	if cmd1 == nil {
		t.Fatal("expected initial spinner cmd")
	}
	gen1 := mSpin.spinnerGen
	mSpin.applyOpenedThread(threadOpenedMsg{gen: mSpin.openGen, threadID: "cc:spin-gen", agent: "claude"})
	mSpin.pendingTurn = true
	if cmd2 := mSpin.ensureSpinnerCmd(); cmd2 == nil {
		t.Fatal("expected restarted spinner cmd")
	}
	beamBefore := mSpin.beamTick
	_, staleSpinCmd := mSpin.Update(spinnerTickMsg{gen: gen1})
	if staleSpinCmd != nil || mSpin.beamTick != beamBefore {
		t.Fatalf("expected stale spinnerTickMsg gen=%d ignored when spinnerGen=%d, cmd=%v beam=%d->%d",
			gen1, mSpin.spinnerGen, staleSpinCmd, beamBefore, mSpin.beamTick)
	}

	// 4. Stale bootstrapDataMsg, modeUpdatedMsg, optionUpdatedMsg, modelsLoadedMsg, and hydrateThreadMetaCmd permissions guard.
	permFake := newFakeHubTransport("inst-perms")
	var permsCalled atomic.Int32
	permFake.handler = func(method string, _ map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"data":[{"id":"claude","label":"Claude Code","ready":true,"capabilities":["permission_profiles","models"]}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"data":[{"id":"cc:1","agent":"claude","name":"Live"}]}`), nil
		case "threads/permissions":
			permsCalled.Add(1)
			return json.RawMessage(`{"profile":"workspace","profiles":[{"id":"workspace","label":"Workspace"}]}`), nil
		case "models/list":
			return json.RawMessage(`{"data":[{"id":"m-home","displayName":"Home Model"}]}`), nil
		default:
			return json.RawMessage(`{}`), nil
		}
	}
	mAsync := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer mAsync.closeHub()
	mAsync.hub = permFake
	mAsync.connected = true
	mAsync.agents = []AgentInfo{{ID: "claude", Label: "Claude Code", Ready: true, Capabilities: []string{"permission_profiles", "models"}}}
	mAsync.agentID = "claude"
	mAsync.sessions = []SessionItem{{ID: "cc:keep", Agent: "claude", Title: "Keep"}}
	mAsync.modelsCache["claude"] = []ModelInfo{{ID: "m-cached", DisplayName: "Cached"}}
	mAsync.slashCache[slashCacheKey("claude", "/repo/modex")] = []SlashItem{{Name: "help"}}

	homeModelCmd := mAsync.loadModelsCmd("claude")
	bsCmd := mAsync.bootstrapCmd()
	bsMsg := bsCmd().(bootstrapDataMsg)
	// Prune locally before bootstrap finishes -> stale sessions in bootstrap must NOT resurrect deleted session!
	mAsync.pruneLocalSessions([]string{"cc:1"})
	bsMsg.sessions = []SessionItem{{ID: "cc:1", Agent: "claude", Title: "Deleted"}}
	mAsync.Update(bsMsg)
	for _, s := range mAsync.sessions {
		if s.ID == "cc:1" {
			t.Fatalf("expected stale bootstrapDataMsg not to resurrect locally pruned session, got %+v", mAsync.sessions)
		}
	}
	// Bump bootstrapGen via refreshWorktreesCmd -> earlier bootstrapMsg is dropped entirely.
	bsOld := bootstrapDataMsg{gen: mAsync.bootstrapGen, err: errors.New("old failure")}
	_ = mAsync.refreshWorktreesCmd()
	mAsync.Update(bsOld)
	if strings.Contains(mAsync.toast, "old failure") {
		t.Fatalf("expected stale bootstrapDataMsg error dropped, got toast %q", mAsync.toast)
	}

	// applyOpenedThread with cached models/slash must STILL hydrate threads/permissions!
	openCmd := mAsync.applyOpenedThread(threadOpenedMsg{
		gen:       mAsync.openGen + 1,
		threadID:  "cc:1",
		agent:     "claude",
		workspace: "/repo/modex",
		model:     "m-session",
		mode:      "default",
		models:    []ModelInfo{{ID: "m-session", DisplayName: "Session Model"}},
		slashCmds: []SlashItem{{Name: "help"}},
	})
	mAsync.openGen++
	if openCmd == nil {
		t.Fatal("expected hydrateThreadMetaCmd for permission_profiles when models/slash cached")
	}
	hCmd := mAsync.hydrateThreadMetaCmd(mAsync.openGen, mAsync.agents[0], "cc:1", "/repo/modex", false, false, false)
	if hCmd == nil {
		t.Fatal("expected hydrateThreadMetaCmd non-nil for permission_profiles-only hydration")
	}
	hydrated := hCmd().(threadMetaHydratedMsg)
	mAsync.Update(hydrated)
	if permsCalled.Load() != 1 || mAsync.permissionProfile != "workspace" {
		t.Fatalf("expected threads/permissions hydrated, calls=%d profile=%q", permsCalled.Load(), mAsync.permissionProfile)
	}

	// Stale Home modelsLoadedMsg must NOT overwrite session models!
	mAsync.Update(homeModelCmd())
	if len(mAsync.models) != 1 || mAsync.models[0].ID != "m-session" {
		t.Fatalf("expected stale Home modelsLoadedMsg not to overwrite session models, got %+v", mAsync.models)
	}

	// Rapid out-of-order modeUpdatedMsg & stale optionUpdatedMsg must be dropped.
	modeCmd1 := mAsync.setModeCmd("default", "plan")
	modeCmd2 := mAsync.setModeCmd("plan", "default")
	mAsync.mode = "default"
	mAsync.planMode = false
	mAsync.Update(modeCmd2())
	mAsync.Update(modeCmd1())
	if mAsync.mode != "default" || mAsync.planMode {
		t.Fatalf("expected stale modeUpdatedMsg #1 dropped, got mode=%q plan=%v", mAsync.mode, mAsync.planMode)
	}

	mAsync.orchChainStep = 1
	optCmd1 := mAsync.setOptionCmd("model", "m-session", "m-other", "Other")
	_ = mAsync.setOptionCmd("model", "m-other", "m-final", "Final")
	oldOpt := optCmd1().(optionUpdatedMsg)
	oldOpt.err = errors.New("stale opt err")
	mAsync.Update(oldOpt)
	if mAsync.orchChainStep != 1 || mAsync.noticeText != "" {
		t.Fatalf("expected stale optionUpdatedMsg dropped before touching orchChainStep/notice, step=%d notice=%q",
			mAsync.orchChainStep, mAsync.noticeText)
	}
}
