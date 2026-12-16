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
	if err := os.MkdirAll(attachDir, 0o700); err != nil {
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
	uri := "file://" + strings.ReplaceAll(filepath.ToSlash(spaced), " ", "%20")
	if runtime.GOOS == "windows" {
		uri = "file:///" + strings.ReplaceAll(filepath.ToSlash(spaced), " ", "%20")
	}
	itemsURI, okURI := parsePastedImagePaths("# comment\n"+uri+"\nfile://"+filepath.ToSlash(second), dir)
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
	renderedEmpty := m.comp.View(100, true, false, "Ask anything · Ctrl+V paste img", nil)
	if !strings.Contains(renderedEmpty, "48;2;24;24;36mAsk anything") {
		t.Fatalf("expected solid Mantle background inside composer placeholder text, got %q", renderedEmpty)
	}
	m.comp.SetText("hello world")
	renderedTyped := m.comp.View(100, true, false, "Ask anything · Ctrl+V paste img", nil)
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

	// Ctrl+V triggers clipboard paste and queues chip.
	_, pasteCmd := m.Update(tea.KeyMsg{Type: tea.KeyCtrlV})
	if pasteCmd == nil {
		t.Fatal("expected non-nil clipboard paste command on Ctrl+V")
	}
	m.Update(pasteCmd())
	if len(m.attachments) != 1 || m.attachments[0].Path != imgPath {
		t.Fatalf("expected 1 queued image attachment, got %+v", m.attachments)
	}

	// Backspace on empty composer removes last attachment chip cleanly.
	m.Update(tea.KeyMsg{Type: tea.KeyBackspace})
	if len(m.attachments) != 0 || !strings.Contains(m.toast, "Removed attachment: shot.png") {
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
	m.Update(sendErrCmd())
	if len(m.attachments) != 1 {
		t.Fatalf("expected failed send to restore queued attachment, got %+v", m.attachments)
	}

	// Successful image-only submit forwards exact host attachments wire format.
	failNextSend = false
	_, sendOkCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if sendOkCmd == nil {
		t.Fatal("expected send command on retry")
	}
	m.Update(sendOkCmd())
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

	// Replayed userMessage event with attachment-only content displays [img: ...] in transcript view.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"cc:1","item":{"id":"u_att","type":"userMessage","attachments":[{"path":` + mustJSONTestString(imgPath) + `,"name":"shot.png","kind":"image"}]}}`),
	}})
	if !strings.Contains(m.View(), "[img: shot.png]") {
		t.Fatalf("expected [img: shot.png] chip in transcript view, got:\n%s", m.View())
	}
}

func mustJSONTestString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
