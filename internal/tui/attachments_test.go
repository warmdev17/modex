package tui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/supervisor"
)

func testMinimalPNG() []byte {
	return []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4, 0x89,
		0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41, 0x54,
		0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00, 0x05, 0x00, 0x01,
		0x0d, 0x0a, 0x2d, 0xb4,
		0x00, 0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44,
		0xae, 0x42, 0x60, 0x82,
	}
}

func TestSaveClipboardImageValidationPermissionsAndPrune(t *testing.T) {
	stateDir := t.TempDir()
	attachDir := clipboardAttachDir(stateDir)
	if err := hoststate.EnsurePrivateDir(attachDir); err != nil {
		t.Fatal(err)
	}

	stalePath := filepath.Join(attachDir, "clip-stale.png")
	freshPath := filepath.Join(attachDir, "clip-fresh.png")
	if err := os.WriteFile(stalePath, testMinimalPNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(freshPath, testMinimalPNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	oldTime := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(stalePath, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	// Non-image, empty, and oversized buffers must fail cleanly.
	if _, err := saveClipboardImage(stateDir, nil); err == nil {
		t.Fatal("expected error for empty clipboard buffer")
	}
	if _, err := saveClipboardImage(stateDir, []byte("plain text not an image")); err == nil {
		t.Fatal("expected error for plain text passed to saveClipboardImage")
	}
	oversized := make([]byte, maxImageAttachmentBytes+1)
	copy(oversized, testMinimalPNG())
	if _, err := saveClipboardImage(stateDir, oversized); err == nil {
		t.Fatal("expected error for >20 MiB image")
	}

	// Valid PNG, JPEG, GIF, WebP all succeed; saved PNG has 0600 mode and prunes stale files.
	att, err := saveClipboardImage(stateDir, testMinimalPNG())
	if err != nil {
		t.Fatalf("saveClipboardImage PNG failed: %v", err)
	}
	if att.Kind != "image" || !strings.HasSuffix(att.Path, ".png") {
		t.Fatalf("unexpected saved attachment metadata: %+v", att)
	}
	if runtime.GOOS != "windows" {
		info, serr := os.Stat(att.Path)
		if serr != nil {
			t.Fatal(serr)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 perms on clipboard image, got %#o", info.Mode().Perm())
		}
	}
	if _, err := os.Stat(stalePath); !os.IsNotExist(err) {
		t.Fatalf("expected stale clipboard image to be pruned, err=%v", err)
	}
	if _, err := os.Stat(freshPath); err != nil {
		t.Fatalf("expected fresh clipboard image to stay intact: %v", err)
	}

	for _, sample := range []struct {
		name string
		data []byte
		ext  string
	}{
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F'}, ".jpg"},
		{"gif", []byte("GIF89a\x01\x00\x01\x00\x80\x00\x00"), ".gif"},
		{"webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 "), ".webp"},
	} {
		saved, serr := saveClipboardImage(stateDir, sample.data)
		if serr != nil || !strings.HasSuffix(saved.Path, sample.ext) {
			t.Fatalf("expected %s sample saved with ext %s, got %+v err=%v", sample.name, sample.ext, saved, serr)
		}
	}
}

func TestParsePastedImagePathsVariantsAndPlainText(t *testing.T) {
	dir := t.TempDir()
	spaced := filepath.Join(dir, "my screen shot.png")
	second := filepath.Join(dir, "second.png")
	textFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(spaced, testMinimalPNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(second, testMinimalPNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(textFile, []byte("just plain text"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Single quoted path with spaces.
	items, ok := parsePastedImagePaths("'"+spaced+"'", dir)
	if !ok || len(items) != 1 || items[0].Path != spaced {
		t.Fatalf("quoted path parse failed: ok=%v items=%+v", ok, items)
	}

	// file:// URI list (with percent-encoded space).
	toTestFileURI := func(p string) string {
		slashed := strings.ReplaceAll(filepath.ToSlash(p), " ", "%20")
		if !strings.HasPrefix(slashed, "/") {
			slashed = "/" + slashed
		}
		return "file://" + slashed
	}
	itemsURI, okURI := parsePastedImagePaths("# comment\n"+toTestFileURI(spaced)+"\n"+toTestFileURI(second), dir)
	if !okURI || len(itemsURI) != 2 {
		t.Fatalf("URI list parse failed: ok=%v items=%+v", okURI, itemsURI)
	}

	// Shell backslash-escaped spaces on POSIX.
	if runtime.GOOS != "windows" {
		escaped := strings.ReplaceAll(spaced, " ", `\ `)
		itemsEsc, okEsc := parsePastedImagePaths(escaped, dir)
		if !okEsc || len(itemsEsc) != 1 || itemsEsc[0].Path != spaced {
			t.Fatalf("backslash-escaped parse failed: ok=%v items=%+v", okEsc, itemsEsc)
		}
	}

	// Non-image file or plain prose must remain plain text (ok == false).
	if _, okTxt := parsePastedImagePaths(textFile, dir); okTxt {
		t.Fatal("expected non-image file path paste to return ok=false")
	}
	if _, okProse := parsePastedImagePaths("please inspect screenshot foo", dir); okProse {
		t.Fatal("expected normal prose to return ok=false")
	}

	// Single unquoted path containing spaces (e.g. Finder/Explorer with trailing CRLF) must resolve as an image.
	itemsSingle, okSingle := parsePastedImagePaths(spaced+"\r\n", dir)
	if !okSingle || len(itemsSingle) != 1 || itemsSingle[0].Path != spaced {
		t.Fatalf("single unquoted spaced path failed: ok=%v items=%+v", okSingle, itemsSingle)
	}
}

func TestAttachmentSecurityLimitsAndCodexWireParity(t *testing.T) {
	dir := t.TempDir()
	realImg := filepath.Join(dir, "real.png")
	if err := os.WriteFile(realImg, testMinimalPNG(), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		// Symlink file rejected by OpenRegularNoFollow in inspectAttachmentPath.
		symImg := filepath.Join(dir, "sym.png")
		if err := os.Symlink(realImg, symImg); err != nil {
			t.Fatal(err)
		}
		if _, err := inspectAttachmentPath(symImg, dir, true); err == nil {
			t.Fatal("expected symlink attachment to be rejected")
		}
		// Symlinked clipboard-attachments directory rejected by EnsurePrivateDir.
		symState := t.TempDir()
		realSub := filepath.Join(symState, "target")
		if err := os.MkdirAll(realSub, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(realSub, clipboardAttachDir(symState)); err != nil {
			t.Fatal(err)
		}
		if _, err := saveClipboardImage(symState, testMinimalPNG()); err == nil {
			t.Fatal("expected symlinked clipboard dir to fail EnsurePrivateDir")
		}
	}

	// limitedWriter and readFileCapped return errClipboardTooLarge sentinel even on multi-byte overflow.
	var lw limitedWriter
	lw.limit = 4
	if _, err := lw.Write([]byte("12345")); !errors.Is(err, errClipboardTooLarge) || !lw.overflowed || lw.buf.Len() != 0 {
		t.Fatalf("expected errClipboardTooLarge + overflowed=true from limitedWriter, got err=%v overflowed=%v len=%d", err, lw.overflowed, lw.buf.Len())
	}
	bigFile := filepath.Join(dir, "big.bin")
	if err := os.WriteFile(bigFile, []byte("123456"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := readFileCapped(bigFile, 4); !errors.Is(err, errClipboardTooLarge) {
		t.Fatalf("expected errClipboardTooLarge from readFileCapped, got %v", err)
	}

	// Codex item/completed localImage + file JSON suffix + threads/read display_text parity.
	fake := newFakeHubTransport("inst-codex")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/read":
			return json.RawMessage(`{
				"active_turn":false,
				"messages":[
					{"id":"u_hist","role":"user","text":"look\n[Image: real.png]","display_text":"look","attachments":[{"path":` + mustJSONTestString(realImg) + `,"name":"real.png","kind":"image"}]},
					{"id":"u_imgonly","role":"user","text":"\n[Image: real.png]","display_text":"","attachments":[{"path":` + mustJSONTestString(realImg) + `,"name":"real.png","kind":"image"}]}
				]
			}`), nil
		case "models/list":
			return json.RawMessage(`{"data":[]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	opened := openThreadSnapshot(context.Background(), fake, AgentInfo{ID: "codex", Ready: true}, "cx:1", dir, false, nil)
	if opened.err != nil || len(opened.messages) != 2 {
		t.Fatalf("expected 2 history messages (incl. empty display_text + attachment), got err=%v msgs=%+v", opened.err, opened.messages)
	}
	if opened.messages[0].Text != "look" || len(opened.messages[0].Attachments) != 1 || opened.messages[1].Text != "" || len(opened.messages[1].Attachments) != 1 {
		t.Fatalf("unexpected display_text preservation in openThreadSnapshot: %+v", opened.messages)
	}

	m := NewModel(context.Background(), Options{Workspace: dir, StateDir: dir})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.threadID = "cx:1"
	m.agentID = "codex"
	m.agents = []AgentInfo{{ID: "codex", Ready: true, Capabilities: []string{"attachments", "steer", "steer_attachments"}}}

	// Codex live item/completed userMessage with localImage and legacy JSON file payload.
	notePath := filepath.Join(dir, "note.txt")
	if err := os.WriteFile(notePath, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	fileSuffixJSON, _ := json.Marshal([]map[string]string{{"name": "note.txt", "path": notePath}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event: "item/completed",
		Params: json.RawMessage(`{
			"threadId":"cx:1",
			"item":{
				"id":"u_codex_live",
				"type":"userMessage",
				"content":[
					{"type":"text","text":` + mustJSONTestString("check this\n"+codexFileRefsPrefix+string(fileSuffixJSON)) + `},
					{"type":"localImage","path":` + mustJSONTestString(realImg) + `}
				]
			}
		}`),
	}})
	if len(m.messages) != 1 || m.messages[0].Text != "check this" || len(m.messages[0].Attachments) != 2 {
		t.Fatalf("expected Codex live userMessage extraction without raw JSON suffix, got %+v", m.messages)
	}

	// Restore across thread switch must drop stale thread attachments; F1 closes OverlayPalette.
	m.Update(tea.KeyMsg{Type: tea.KeyF1})
	if m.overlay != OverlayPalette {
		t.Fatalf("expected F1 to open OverlayPalette, got %v", m.overlay)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyF1})
	if m.overlay != OverlayNone {
		t.Fatalf("expected second F1 to close OverlayPalette, got %v", m.overlay)
	}

	m.threadID = "cx:2"
	m.Update(rpcNoticeMsg{
		text:               "old failure",
		isError:            true,
		restoreThreadID:    "cx:1",
		restoreAttachments: []AttachmentItem{{Path: realImg, Kind: "image", Name: "real.png"}},
	})
	if len(m.attachments) != 0 {
		t.Fatalf("expected mismatched restoreThreadID NOT to inject attachments into cx:2, got %+v", m.attachments)
	}

	// Steer turn with attachment forwards both turn_id and attachments.
	m.activeTurn = "t_live"
	m.attachments = []AttachmentItem{{Path: realImg, Kind: "image", Name: "real.png"}}
	m.comp.SetText("look again")
	_, steerCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if steerCmd == nil {
		t.Fatal("expected steer command with attachment")
	}
	for _, msg := range runTeaBatchAndCollect(steerCmd) {
		m.Update(msg)
	}
	var sawSteer bool
	for _, c := range fake.snapshotCalls() {
		if c.Method == "turn/steer" && c.Params["turn_id"] == "t_live" && c.Params["attachments"] != nil {
			sawSteer = true
		}
	}
	if !sawSteer {
		t.Fatalf("expected turn/steer call with attachments and turn_id, got %+v", fake.snapshotCalls())
	}
}

func TestTUICtrlVPasteChipsBackspaceSendRestoreCtrlPAndSolidComposerBg(t *testing.T) {
	dir := t.TempDir()
	imgPath := filepath.Join(dir, "shot.png")
	if err := os.WriteFile(imgPath, testMinimalPNG(), 0o600); err != nil {
		t.Fatal(err)
	}

	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() {
		lipgloss.SetColorProfile(prevProfile)
	})

	fake := newFakeHubTransport("inst-clip")
	defer fake.Close()

	failNextSend := false
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "turn/start" && failNextSend {
			return nil, errors.New("simulated host failure")
		}
		return json.RawMessage(`{"turn":{"id":"t-att"}}`), nil
	}

	m := NewModel(context.Background(), Options{
		Workspace: dir,
		StateDir:  dir,
		ClipboardPaste: func(_ context.Context, _, _ string) ([]AttachmentItem, string, error) {
			return []AttachmentItem{{Path: imgPath, Kind: "image", Name: "shot.png", Size: int64(len(testMinimalPNG()))}}, "", nil
		},
	})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.threadID = "cc:1"
	m.agentID = "claude"
	m.agents = []AgentInfo{{ID: "claude", Ready: true, Capabilities: []string{"attachments", "steer", "steer_attachments"}}}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// Verify composer placeholder keeps Mantle background ANSI (48;2;24;24;36m) on the placeholder text itself (no transparent hole).
	meta := composerMeta{AgentLabel: "Claude Code", ModelLabel: "Claude Opus", ModeLabel: "Default"}
	renderedEmpty := m.comp.View(100, true, false, "Ask anything · Ctrl+V paste img", nil, meta)
	if !strings.Contains(renderedEmpty, "48;2;24;24;36mAsk anything") {
		t.Fatalf("expected solid Mantle background inside composer placeholder text, got %q", renderedEmpty)
	}
	m.comp.SetText("hello world")
	renderedTyped := m.comp.View(100, true, false, "Ask anything · Ctrl+V paste img", nil, meta)
	if !strings.Contains(renderedTyped, "48;2;24;24;36mhello world") {
		t.Fatalf("expected solid Mantle background inside typed composer text, got %q", renderedTyped)
	}
	m.comp.Clear()

	// Ctrl+P opens Command Palette (tmux/herdr fallback alongside Ctrl+K).
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.overlay != OverlayPalette {
		t.Fatalf("expected Ctrl+P to open OverlayPalette, got %v", m.overlay)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlP})
	if m.overlay != OverlayNone {
		t.Fatalf("expected second Ctrl+P to close overlay, got %v", m.overlay)
	}

	// Ctrl+V triggers clipboard paste and queues compact [Image #1] chip (hiding raw hash filename).
	_, pasteCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if pasteCmd == nil {
		t.Fatal("expected non-nil clipboard paste command on Ctrl+V")
	}
	m.Update(pasteCmd())
	if len(m.attachments) != 1 || m.attachments[0].Path != imgPath {
		t.Fatalf("expected 1 queued image attachment, got %+v", m.attachments)
	}
	if compChipView := m.comp.View(100, true, false, "Ask anything", m.attachments, meta); !strings.Contains(compChipView, "[Image #1]") || strings.Contains(compChipView, "shot.png") {
		t.Fatalf("expected compact [Image #1] chip without raw filename, got:\n%s", compChipView)
	}

	// Backspace on empty composer removes last attachment chip cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if len(m.attachments) != 0 || !strings.Contains(m.toast, "Removed Image #1") {
		t.Fatalf("expected Backspace to remove chip, got atts=%+v toast=%q", m.attachments, m.toast)
	}

	// Bracketed file drag-drop attaches image chip instead of inserting text path.
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(imgPath), Paste: true})
	if len(m.attachments) != 1 || m.comp.Text() != "" {
		t.Fatalf("expected bracketed image drop to attach chip without text, got atts=%+v text=%q", m.attachments, m.comp.Text())
	}

	// Image-only send failure restores m.attachments so user does not lose the image.
	failNextSend = true
	_, sendErrCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if sendErrCmd == nil {
		t.Fatal("expected send command")
	}
	for _, msg := range runTeaBatchAndCollect(sendErrCmd) {
		m.Update(msg)
	}
	if len(m.attachments) != 1 {
		t.Fatalf("expected failed send to restore queued attachment, got %+v", m.attachments)
	}

	// Successful image-only submit forwards exact host attachments wire format.
	failNextSend = false
	_, sendOkCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if sendOkCmd == nil {
		t.Fatal("expected send command on retry")
	}
	for _, msg := range runTeaBatchAndCollect(sendOkCmd) {
		m.Update(msg)
	}
	if len(m.attachments) != 0 {
		t.Fatalf("expected attachments cleared after send, got %+v", m.attachments)
	}

	var sentParams map[string]any
	for _, c := range fake.snapshotCalls() {
		if c.Method == "turn/start" {
			sentParams = c.Params
		}
	}
	if sentParams == nil {
		t.Fatal("missing turn/start call")
	}
	rawAtts, _ := json.Marshal(sentParams["attachments"])
	if !strings.Contains(string(rawAtts), `"kind":"image"`) || !strings.Contains(string(rawAtts), "shot.png") {
		t.Fatalf("unexpected attachments payload: %s", rawAtts)
	}

	// Replayed userMessage event with attachment-only content displays [Image #1] in transcript view.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"cc:1","item":{"id":"u_att","type":"userMessage","attachments":[{"path":` + mustJSONTestString(imgPath) + `,"name":"shot.png","kind":"image"}]}}`),
	}})
	if !strings.Contains(m.View(), "[Image #1]") {
		t.Fatalf("expected [Image #1] chip in transcript view, got:\n%s", m.View())
	}
}

func mustJSONTestString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
