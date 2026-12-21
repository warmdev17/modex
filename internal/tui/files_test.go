package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestTUIFilePickerViewerAndEditorFlow(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "repo")
	outsideDir := filepath.Join(base, "outside")
	if err := os.MkdirAll(filepath.Join(wsDir, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	mainPath := filepath.Join(wsDir, "src", "main.go")
	if err := os.WriteFile(mainPath, []byte("package main\nfunc main() { println(\"hi\") }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(wsDir, "leak.txt"))

	// Create fake $EDITOR on PATH.
	binDir := filepath.Join(base, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	editorName := "myed"
	editorBody := []byte("#!/bin/sh\nexit 0\n")
	if runtime.GOOS == "windows" {
		editorName = "myed.cmd"
		editorBody = []byte("@exit /b 0\r\n")
	}
	fakeEditor := filepath.Join(binDir, editorName)
	if err := os.WriteFile(fakeEditor, editorBody, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", editorName)

	var (
		launchedCmd *exec.Cmd
		clipBuf     bytes.Buffer
	)
	fakeHub := newFakeHubTransport("inst-files")
	fakeHub.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "workspace/files" {
			return json.Marshal(map[string]any{
				"workspace": wsDir,
				"files": []map[string]any{
					{"name": "main.go", "relative_path": "src/main.go", "size": 43},
				},
				"truncated": false,
			})
		}
		return json.RawMessage(`{}`), nil
	}

	m := NewModel(context.Background(), Options{
		Workspace:    wsDir,
		StateDir:     filepath.Join(base, "state"),
		ClipboardOut: &clipBuf,
		ExecEditor: func(cmd *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
			launchedCmd = cmd
			return func() tea.Msg { return done(nil) }
		},
	})
	m.hub = fakeHub
	m.workspace = wsDir
	m.width = 100
	m.height = 30

	// 1. /files opens OverlayFilePicker skeleton -> loads file list.
	m.comp.SetText("/files")
	_, cmd := m.submitComposer()
	if m.overlay != OverlayFilePicker || !m.filesLoading {
		t.Fatalf("expected OverlayFilePicker loading, got overlay=%v loading=%v", m.overlay, m.filesLoading)
	}
	driveTestCmd(m, cmd)
	if m.filesLoading || len(m.fileEntries) != 1 || m.fileEntries[0].RelativePath != "src/main.go" {
		t.Fatalf("unexpected file entries: loading=%v entries=%+v err=%q", m.filesLoading, m.fileEntries, m.filesErr)
	}

	// 2. Enter opens OverlayFileViewer with highlighted Go code.
	_, enterCmd := m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayFileViewer || !m.fileViewerLoading {
		t.Fatalf("expected OverlayFileViewer loading, got overlay=%v loading=%v", m.overlay, m.fileViewerLoading)
	}
	driveTestCmd(m, enterCmd)
	rendered := renderFileViewerModalWithPalette(m, 100, 30, m.p().Accent, m.p())
	plain := ansi.Strip(rendered)
	if !strings.Contains(plain, "src/main.go") || !strings.Contains(plain, "package main") {
		t.Fatalf("expected rendered viewer containing src/main.go and code, got:\n%s", plain)
	}

	// 3. Pressing 'y' copies via OSC 52.
	_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if !strings.Contains(clipBuf.String(), "\x1b]52;c;") {
		t.Fatalf("expected OSC 52 copy output, got %q", clipBuf.String())
	}

	// 4. Pressing 'e' launches $EDITOR with canonical path and reloads viewer.
	_, editCmd := m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if editCmd == nil {
		t.Fatal("expected editCmd to launch $EDITOR")
	}
	driveTestCmd(m, editCmd)
	canonMain, _ := filepath.EvalSymlinks(mainPath)
	if launchedCmd == nil || launchedCmd.Path != fakeEditor || launchedCmd.Args[len(launchedCmd.Args)-1] != canonMain {
		t.Fatalf("expected fakeEditor with %s, got cmd=%v", canonMain, launchedCmd)
	}

	// 5. Esc returns to OverlayFilePicker.
	_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayFilePicker {
		t.Fatalf("expected Esc to return to OverlayFilePicker, got %v", m.overlay)
	}

	// 6. Traversal and symlink escape blocked before spawning $EDITOR.
	launchedCmd = nil
	m.comp.SetText("/edit ../outside/secret.txt")
	_, _ = m.submitComposer()
	if launchedCmd != nil || !m.noticeIsErr {
		t.Fatalf("expected traversal blocked with error notice, cmd=%v notice=%q err=%v", launchedCmd, m.noticeText, m.noticeIsErr)
	}
	m.comp.SetText("/edit leak.txt")
	_, _ = m.submitComposer()
	if launchedCmd != nil || !m.noticeIsErr {
		t.Fatalf("expected symlink escape blocked with error notice, cmd=%v notice=%q err=%v", launchedCmd, m.noticeText, m.noticeIsErr)
	}

	// 7. Remote host supports read-only view and rejects local $EDITOR.
	m.activeHostID = "remote-ssh"
	m.hub = &fakeRemoteHubTransport{fakeHubTransport: fakeHub, transport: "direct"}
	m.comp.SetText("/view remote.go")
	_, remViewCmd := m.submitComposer()
	driveTestCmd(m, remViewCmd)
	if m.overlay != OverlayFileViewer || !strings.Contains(strings.Join(m.fileViewerLines, "\n"), "package remote") {
		t.Fatalf("expected remote read-only view, overlay=%v lines=%v err=%q", m.overlay, m.fileViewerLines, m.fileViewerErr)
	}
	launchedCmd = nil
	_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'e'}})
	if launchedCmd != nil || !m.noticeIsErr || !strings.Contains(m.noticeText, "read-only") {
		t.Fatalf("expected remote edit rejected read-only, cmd=%v notice=%q", launchedCmd, m.noticeText)
	}
	_ = remotehub.LocalProfileID
}

func TestTUIFileViewerSafetyScrollAndWorkspaceReset(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "repo")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	var openedPath string
	m := NewModel(context.Background(), Options{
		Workspace: wsDir,
		StateDir:  filepath.Join(base, "state"),
		OpenSystemFile: func(p string) (string, error) {
			openedPath = p
			return "system", nil
		},
	})
	m.workspace = wsDir
	m.localWorkspace = wsDir
	m.width = 80
	m.height = 30

	// 1. Pressing 'o' while loading or after failed /view never calls OpenSystemFile.
	m.comp.SetText("/view ../outside.txt")
	_, failCmd := m.submitComposer()
	if m.fileViewerPath != "" {
		t.Fatalf("expected fileViewerPath cleared while loading, got %q", m.fileViewerPath)
	}
	_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if openedPath != "" {
		t.Fatalf("expected 'o' blocked while loading, opened %q", openedPath)
	}
	driveTestCmd(m, failCmd)
	if m.fileViewerErr == "" || m.fileViewerPath != "" {
		t.Fatalf("expected error and empty path, got err=%q path=%q", m.fileViewerErr, m.fileViewerPath)
	}
	_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'o'}})
	if openedPath != "" {
		t.Fatalf("expected 'o' blocked after failed /view, opened %q", openedPath)
	}

	// 2. ANSI/OSC escape sequences are neutralized in viewer, err, mime, and overlayTitle, while 'y' copies raw.
	var clipBuf bytes.Buffer
	m.opts.ClipboardOut = &clipBuf
	rawLine := "ok\x1b]52;c;QUFB\x07\x1b[31mred"
	m.overlay = OverlayFileViewer
	m.fileViewerLoading = false
	m.fileViewerErr = "bad\x1b]52;c;QkJC\x07err"
	m.fileViewerRelPath = "evil\x1b]52;c;Q0ND\x07.go"
	m.fileViewerMime = "text/\x1b]52;c;RERE\x07plain"
	m.fileViewerLines = []string{rawLine}
	m.fileViewerHighlighted = [][]syntaxSpan{{{Text: rawLine, Kind: tokPlain}}}
	if strings.Contains(m.overlayTitle(), "\x1b]52;") {
		t.Fatalf("overlayTitle leaked escape sequence: %q", m.overlayTitle())
	}
	if strings.Contains(renderFileViewerModalWithPalette(m, 80, 30, m.p().Accent, m.p()), "\x1b]52;") {
		t.Fatal("error viewer leaked escape sequence")
	}
	m.fileViewerErr = ""
	m.fileViewerBinary = true
	if strings.Contains(renderFileViewerModalWithPalette(m, 80, 30, m.p().Accent, m.p()), "\x1b]52;") {
		t.Fatal("binary viewer mime leaked escape sequence")
	}
	m.fileViewerBinary = false
	if strings.Contains(renderFileViewerModalWithPalette(m, 80, 30, m.p().Accent, m.p()), "\x1b]52;") {
		t.Fatal("code viewer leaked escape sequence")
	}
	_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'y'}})
	if !strings.Contains(clipBuf.String(), "\x1b]52;c;") {
		t.Fatal("expected OSC 52 copy output on raw line")
	}

	// 3. Scroll bounds align across tall (h=50), short (h=12), and truncated views; long line shows ellipsis.
	lines := make([]string, 60)
	for i := range lines {
		lines[i] = "line-" + string(rune('A'+(i%26)))
	}
	lines[59] = "LAST-LINE-" + strings.Repeat("x", 120)
	m.fileViewerLines = lines
	m.fileViewerHighlighted = nil
	for _, tc := range []struct {
		h         int
		truncated bool
	}{
		{50, false},
		{12, false},
		{50, true},
	} {
		m.height = tc.h
		m.fileViewerTruncated = tc.truncated
		m.fileViewerScroll = 0
		_, _ = m.handleFileViewerKey(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'G'}})
		plain := ansi.Strip(renderFileViewerModalWithPalette(m, 80, tc.h, m.p().Accent, m.p()))
		if !strings.Contains(plain, "LAST-LINE-") || !strings.Contains(plain, "…") {
			t.Fatalf("h=%d truncated=%v: expected last line and ellipsis, got:\n%s", tc.h, tc.truncated, plain)
		}
		if !strings.Contains(plain, "60/60") {
			t.Fatalf("h=%d truncated=%v: expected header ending in 60/60, got:\n%s", tc.h, tc.truncated, plain)
		}
	}

	// 4. Remote host with empty workspace never leaks localWorkspace.
	m.activeHostID = "remote-ssh"
	m.workspace = ""
	m.repoWorkspace = ""
	m.localWorkspace = wsDir
	if got := m.activeFileWorkspace(); got != "" {
		t.Fatalf("expected empty remote activeFileWorkspace, got %q", got)
	}

	// 5. applyWorkspaceChange bumps fileGen and clears stale browser/viewer state.
	m.activeHostID = remotehub.LocalProfileID
	m.fileEntries = []FileEntry{{Name: "a.go", RelativePath: "a.go"}}
	m.fileViewerPath = filepath.Join(wsDir, "a.go")
	prevGen := m.fileGen
	m.applyWorkspaceChange(filepath.Join(base, "other"))
	if m.fileGen <= prevGen || len(m.fileEntries) != 0 || m.fileViewerPath != "" {
		t.Fatalf("expected file browser reset on workspace change, gen=%d->%d entries=%d path=%q",
			prevGen, m.fileGen, len(m.fileEntries), m.fileViewerPath)
	}
}

func TestTUIResponseFileLinksAndScrollRouting(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "repo")
	if err := os.MkdirAll(filepath.Join(wsDir, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	var srcBuf strings.Builder
	for i := 1; i <= 40; i++ {
		srcBuf.WriteString("package main // line ")
		srcBuf.WriteString(string(rune('0' + (i % 10))))
		srcBuf.WriteByte('\n')
	}
	srcPath := filepath.Join(wsDir, "src", "main.go")
	if err := os.WriteFile(srcPath, []byte(srcBuf.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	slashedSrc := filepath.ToSlash(srcPath)
	if !strings.HasPrefix(slashedSrc, "/") {
		slashedSrc = "/" + slashedSrc
	}
	fileURL := "file://" + slashedSrc + "#L20"

	m := NewModel(context.Background(), Options{
		Workspace: wsDir,
		StateDir:  filepath.Join(base, "state"),
	})
	m.workspace = wsDir
	m.localWorkspace = wsDir
	m.threadID = "t-links"
	m.width = 100
	m.height = 24
	m.messages = []ChatMessage{
		{ID: "u1", Role: "user", Text: "Where is main?"},
		{ID: "a1", Role: "assistant", Text: "See [main.go](" + fileURL + ") for details."},
	}
	// Add enough messages so chat can scroll up/down.
	for i := 0; i < 20; i++ {
		m.messages = append(m.messages, ChatMessage{ID: "pad-" + string(rune('a'+i)), Role: "assistant", Text: "padding line\nsecond line\nthird line"})
	}
	// Place the link message at the bottom so it is guaranteed visible before clicking.
	m.messages = append(m.messages, ChatMessage{ID: "a-last", Role: "assistant", Text: "Check [main.go](" + fileURL + ") now."})

	// 1. Render includes OSC 8 hyperlink while ansi.Strip hides raw file:// URL.
	rawView := m.View()
	if !strings.Contains(rawView, "\x1b]8;;"+fileURL+"\x1b\\") {
		t.Fatalf("expected OSC 8 hyperlink for %s in rendered view", fileURL)
	}
	if strings.Contains(ansi.Strip(rawView), "file://") {
		t.Fatal("plain stripped view leaked raw file:// URL")
	}

	// 2. KeyUp / KeyDown scroll main chat even when focus is on composer.
	m.Update(tea.KeyMsg{Type: tea.KeyUp})
	if m.scrollOffset != 3 {
		t.Fatalf("expected KeyUp to scroll up by 3, got %d", m.scrollOffset)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.scrollOffset != 0 {
		t.Fatalf("expected KeyDown to scroll back to 0, got %d", m.scrollOffset)
	}

	// 3. Re-render at bottom and left-click rendered [main.go] link -> opens OverlayFileViewer jumped to line 20.
	_ = m.View()
	clickY, clickX := -1, -1
	for y, hits := range m.linkHitRows {
		for _, h := range hits {
			if h.link.Label == "main.go" {
				clickY = y
				clickX = h.colStart + 2
				break
			}
		}
	}
	if clickY < 0 {
		t.Fatalf("expected main.go link recorded in linkHitRows, got %+v", m.linkHitRows)
	}
	_, openCmd := m.Update(tea.MouseMsg{X: clickX, Y: clickY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if m.overlay != OverlayFileViewer || openCmd == nil {
		t.Fatalf("expected left-click on link to open OverlayFileViewer, got overlay=%v cmd=%v", m.overlay, openCmd)
	}
	driveTestCmd(m, openCmd)
	if m.fileViewerLineStart != 20 || m.fileViewerScroll == 0 {
		t.Fatalf("expected viewer jumped to line 20, got lineStart=%d scroll=%d", m.fileViewerLineStart, m.fileViewerScroll)
	}
	if !strings.Contains(ansi.Strip(renderFileViewerModalWithPalette(m, 100, 24, m.p().Accent, m.p())), "jump L20") {
		t.Fatal("expected jump L20 indicator in file viewer header")
	}

	// 4. Mouse wheel inside OverlayFileViewer scrolls fileViewerScroll, NOT chat scrollOffset.
	prevViewerScroll := m.fileViewerScroll
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if m.fileViewerScroll <= prevViewerScroll || m.scrollOffset != 0 {
		t.Fatalf("expected wheel down in viewer to scroll fileViewerScroll only: %d->%d chat=%d",
			prevViewerScroll, m.fileViewerScroll, m.scrollOffset)
	}

	// 5. Reply file links appear pinned at top of /files picker with 'link' badge and wheel moves ovSelected.
	m.overlay = OverlayFilePicker
	m.ovFilter = ""
	m.ovSelected = 0
	m.filesLoading = false
	m.fileEntries = []FileEntry{{Name: "other.go", RelativePath: "other.go", Size: 10}}
	opts := m.filePickerOptions()
	if len(opts) < 2 || !strings.HasPrefix(opts[0].ID, "filelink:") || opts[0].Badge != "link" {
		t.Fatalf("expected reply file link pinned at top of /files, got %+v", opts)
	}
	m.Update(tea.MouseMsg{Button: tea.MouseButtonWheelDown, Action: tea.MouseActionPress})
	if m.ovSelected != 1 {
		t.Fatalf("expected wheel down in OverlayFilePicker to move ovSelected to 1, got %d", m.ovSelected)
	}
}

func TestTUIWebLinkClickOpensBrowser(t *testing.T) {
	var opened string
	m := NewModel(context.Background(), Options{
		Workspace: "/repo/modex",
		StateDir:  t.TempDir(),
		OpenBrowser: func(u string) error {
			opened = u
			return nil
		},
	})
	defer m.closeHub()

	m.width = 100
	m.height = 24
	m.hasWindowSize = true
	m.connected = true
	m.threadID = "thr-web"
	m.workspace = "/repo/modex"
	m.messages = []ChatMessage{{
		ID:   "a1",
		Role: "assistant",
		Text: "Read [Modex Docs](https://example.com/docs) for details.",
	}}
	_ = m.View()

	clickY, clickX := -1, -1
	for y, hits := range m.linkHitRows {
		for _, h := range hits {
			if h.link.WebURL == "https://example.com/docs" {
				clickY = y
				clickX = h.colStart + 2
				break
			}
		}
	}
	if clickY < 0 {
		t.Fatalf("expected https link recorded in linkHitRows, got %+v", m.linkHitRows)
	}
	_, cmd := m.Update(tea.MouseMsg{X: clickX, Y: clickY, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress})
	if cmd == nil {
		t.Fatal("expected web link click to return openBrowser cmd")
	}
	msg := cmd()
	m.Update(msg)
	if opened != "https://example.com/docs" {
		t.Fatalf("expected openBrowser called with https://example.com/docs, got %q", opened)
	}
	if m.overlay == OverlayFileViewer {
		t.Fatal("web URL click must not open OverlayFileViewer")
	}
}

func TestTUILocalHostAutoStartOnceAndManualStart(t *testing.T) {
	var starts int
	dialCalls := 0
	m := NewModel(context.Background(), Options{
		Workspace:          "/repo/modex",
		StateDir:           t.TempDir(),
		AutoStartLocalHost: true,
		Dialer: func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			dialCalls++
			return nil, supervisor.Endpoint{}, errors.New("connection refused")
		},
		LocalHostStarter: func(ctx context.Context, workspace, stateDir string) error {
			starts++
			return nil
		},
	})
	defer m.closeHub()

	// First failed local connection triggers auto-start exactly once.
	_, cmd := m.Update(hubConnectedMsg{err: errors.New("connection refused")})
	if !m.localHostAutoAttempted || !m.localHostStarting || cmd == nil {
		t.Fatalf("expected auto-start triggered on first offline local error, attempted=%v starting=%v cmd=%v", m.localHostAutoAttempted, m.localHostStarting, cmd)
	}
	var startedMsg tea.Msg
	for _, msg := range runTeaBatchAndCollect(cmd) {
		if _, ok := msg.(localHostStartedMsg); ok {
			startedMsg = msg
		}
	}
	if starts != 1 || startedMsg == nil {
		t.Fatalf("expected starter invoked once, starts=%d msg=%v", starts, startedMsg)
	}
	_, dialCmd := m.Update(startedMsg)
	if m.localHostStarting || dialCmd == nil {
		t.Fatalf("expected immediate dial retry after local host started, starting=%v dialCmd=%v", m.localHostStarting, dialCmd)
	}
	// Second offline failure must NOT auto-start again.
	_, _ = m.Update(hubConnectedMsg{err: errors.New("connection refused")})
	if m.localHostStarting {
		t.Fatal("auto-start must fire only once")
	}
	// Manual /host start triggers starter again and dials immediately.
	m.comp.SetText("/host start")
	_, manualCmd := m.submitComposer()
	if !m.localHostStarting || manualCmd == nil {
		t.Fatalf("expected /host start to invoke starter, starting=%v cmd=%v", m.localHostStarting, manualCmd)
	}
	_ = manualCmd()
	if starts != 2 {
		t.Fatalf("expected manual /host start to invoke starter a second time, got %d", starts)
	}
	if dialCalls < 0 {
		t.Fatal("unreachable")
	}
}
