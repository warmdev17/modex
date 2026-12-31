package tui

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestPromptIndexSentMergedDedupedAndJumpDispatchesTurnCursor(t *testing.T) {
	var (
		mu       sync.Mutex
		readReqs []map[string]any
	)
	fake := newFakeHubTransport("inst-pidx")
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "threads/read" {
			mu.Lock()
			copied := make(map[string]any, len(params))
			for k, v := range params {
				copied[k] = v
			}
			readReqs = append(readReqs, copied)
			mu.Unlock()
			if cur, _ := params["cursor"].(string); cur == "turn:0" {
				return json.RawMessage(`{
					"messages": [{"id":"u0","role":"user","text":"Earliest prompt"}],
					"next_cursor": "",
					"prompt_index": [
						{"id":"u0","turn_id":"t0","preview":"Earliest prompt","cursor":"turn:0"},
						{"id":"u1","turn_id":"t1","preview":"Middle prompt","cursor":"turn:2"},
						{"id":"u2","turn_id":"t2","preview":"Latest loaded prompt","cursor":"turn:4"}
					]
				}`), nil
			}
			return json.RawMessage(`{
				"thread": {"agent":"claude"},
				"messages": [{"id":"u2","role":"user","text":"Latest loaded prompt"}],
				"next_cursor": "cur-older",
				"prompt_anchor": {"id":"u1","preview":"Middle prompt","cursor":"turn:2"},
				"prompt_index": [
					{"id":"u0","turn_id":"t0","preview":"Earliest prompt","cursor":"turn:0"},
					{"id":"u-codex-empty","turn_id":"tc","preview":"Codex unindexed","cursor":""},
					{"id":"u1","turn_id":"t1","preview":"Middle prompt","cursor":"turn:2"},
					{"id":"u2","turn_id":"t2","preview":"Latest loaded prompt","cursor":"turn:4"}
				]
			}`), nil
		}
		return json.RawMessage(`{}`), nil
	}

	opened := openThreadSnapshot(context.Background(), fake, AgentInfo{ID: "claude"}, "cc:pidx", "/repo/modex", false, nil)
	if !opened.readOK || opened.err != nil {
		t.Fatalf("openThread failed: %+v", opened)
	}
	if len(opened.promptIndex) != 4 {
		t.Fatalf("expected 4 decoded prompt_index items, got %+v", opened.promptIndex)
	}
	mu.Lock()
	if len(readReqs) == 0 || readReqs[0]["include_prompt_index"] != true {
		mu.Unlock()
		t.Fatalf("expected openThread threads/read to send include_prompt_index=true, got %+v", readReqs)
	}
	mu.Unlock()

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.applyOpenedThread(opened)

	// Prompt options: u2 loaded (#1) -> u1 from index (#3, dedupes prompt_anchor!) -> u0 from index (#1).
	// Codex empty-cursor entry must be skipped.
	opts := m.promptJumpOptions()
	if len(opts) != 3 {
		t.Fatalf("expected 3 deduplicated jump options (no empty-cursor or duplicate anchor), got %+v", opts)
	}
	if opts[0].ID != "prompt:0" || opts[1].ID != "anchor:turn:2" || opts[2].ID != "anchor:turn:0" {
		t.Fatalf("unexpected promptJumpOptions order/IDs: %+v", opts)
	}

	// Selecting the earliest index entry dispatches threads/read with cursor=turn:0 & include_prompt_index=true.
	m.overlay = OverlayPromptJump
	m.ovSelected = 2
	_, cmd := m.executeOverlayChoice(opts[2])
	if cmd == nil {
		t.Fatal("expected jumpPromptAnchorCmd returned")
	}
	msg := cmd()
	jumped, ok := msg.(promptAnchorJumpedMsg)
	if !ok || jumped.err != nil {
		t.Fatalf("unexpected jump msg: %+v", msg)
	}
	mu.Lock()
	last := readReqs[len(readReqs)-1]
	mu.Unlock()
	if last["cursor"] != "turn:0" || last["include_prompt_index"] != true {
		t.Fatalf("expected jump RPC with cursor=turn:0 and include_prompt_index=true, got %+v", last)
	}
}

func TestComputerSlashCommandsAndRejectsRemovedControls(t *testing.T) {
	found := false
	for _, s := range builtinSlashCommands() {
		if s.Name == "computer" {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("builtinSlashCommands missing /computer")
	}

	var (
		mu      sync.Mutex
		methods []string
	)
	fake := newFakeHubTransport("inst-comp")
	fake.handler = func(method string, _ map[string]any) (json.RawMessage, error) {
		mu.Lock()
		methods = append(methods, method)
		mu.Unlock()
		switch method {
		case "computer/status":
			return json.RawMessage(`{"session":{"state":"running"},"browser":{"internal_running":false,"extension_connected":true,"view_source":"extension","tabs":[{"id":"ext:1"},{"id":"ext:2"}]}}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.threadID = "cc:comp"

	runCmd := func(slash string) computerSlashResultMsg {
		t.Helper()
		_, cmd := m.handleComputerSlash(slash)
		if cmd == nil {
			t.Fatalf("/computer %s returned nil cmd", slash)
		}
		raw := cmd()
		res, ok := raw.(computerSlashResultMsg)
		if !ok {
			t.Fatalf("/computer %s expected computerSlashResultMsg, got %T", slash, raw)
		}
		return res
	}

	st := runCmd("status")
	if st.err != nil || !strings.Contains(st.summary, "sandbox=running") || !strings.Contains(st.summary, "2 tabs") {
		t.Fatalf("unexpected status result: %+v", st)
	}
	if res := runCmd("stop"); res.err != nil {
		t.Fatalf("stop failed: %+v", res)
	}
	if res := runCmd("reload-ext"); res.err != nil {
		t.Fatalf("reload-ext failed: %+v", res)
	}
	if res := runCmd("reload"); res.err != nil {
		t.Fatalf("reload failed: %+v", res)
	}

	mu.Lock()
	beforeInvalid := len(methods)
	mu.Unlock()

	for _, bad := range []string{"volume 50", "brightness 20", "lock", "sleep", "status extra", "bogus"} {
		m.handleComputerSlash(bad)
	}
	mu.Lock()
	if len(methods) != beforeInvalid {
		t.Fatalf("invalid or removed /computer args must not issue RPCs: before=%d after=%d", beforeInvalid, len(methods))
	}
	for _, want := range []string{"computer/status", "computer/panic_stop", "computer/browser/reload_extension"} {
		if !slices.Contains(methods, want) {
			t.Fatalf("expected RPC %q in %v", want, methods)
		}
	}
	if slices.Contains(methods, "computer/device/status") || slices.Contains(methods, "computer/device/set") {
		t.Fatalf("removed device control RPCs must never be called: %v", methods)
	}
	mu.Unlock()
}

func TestUserPromptStripsBrowserTargetMetadataIntoChipsAndPreservesPlainText(t *testing.T) {
	raw := "Check the Buy button alignment\n\n" +
		"[Modex Browser Target]\n" +
		"The user tagged these live browser tab(s). Use Modex browser MCP tools targeting the exact tab_id below:\n" +
		"- @tab:ext-116862-modex-store -> tab_id=ext:1168621563 source=extension brand=chrome title=\"modex-store\" url=http://127.0.0.1:5173/\n\n" +
		"[Modex Picked Element]\n" +
		"- tab_id=ext:1168621563 tag=button role=button selector=\".buy-btn\" name=\"Buy now\" coords=40,80 size=120x44"

	clean, badges := parseUserPromptTargetMetadata(raw)
	if clean != "Check the Buy button alignment" {
		t.Fatalf("unexpected clean prompt: %q", clean)
	}
	if len(badges) != 2 || badges[0] != "Tab: modex-store" || badges[1] != "Element: Buy now" {
		t.Fatalf("unexpected badges: %+v", badges)
	}

	rendered, _, _, _, _ := renderMessageLines(ChatMessage{Role: "user", Text: raw}, 64, "#89b4fa", DetailVibe, false, false, nil)
	joined := ansi.Strip(strings.Join(rendered, "\n"))
	if strings.Contains(joined, "tab_id=") || strings.Contains(joined, "[Modex Browser Target]") || strings.Contains(joined, "[Modex Picked Element]") {
		t.Fatalf("rendered user slab leaked raw metadata:\n%s", joined)
	}
	if !strings.Contains(joined, "[Tab: modex-store]") || !strings.Contains(joined, "[Element: Buy now]") || !strings.Contains(joined, "Check the Buy button alignment") {
		t.Fatalf("rendered user slab missing chips or prompt text:\n%s", joined)
	}

	plain := "Plain multi-line prompt\nwith second line untouched"
	gotPlain, plainBadges := parseUserPromptTargetMetadata(plain)
	if gotPlain != plain || len(plainBadges) != 0 {
		t.Fatalf("plain prompt mutated: text=%q badges=%+v", gotPlain, plainBadges)
	}

	wrapped, _, _, _, _ := renderMessageLines(ChatMessage{Role: "user", Text: strings.Repeat("word ", 22)}, 40, "#89b4fa", DetailVibe, false, false, nil)
	for i, line := range wrapped {
		if w := ansi.StringWidth(line); w != 40 {
			t.Fatalf("wrapped user slab line %d expected width 40, got %d: %q", i, w, ansi.Strip(line))
		}
	}
}
