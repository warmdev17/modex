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
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

func TestExportFormatTranscriptMarkdownMatchesDesktop(t *testing.T) {
	exitOne := 1
	exitZero := 0
	exportedAt := time.Date(2026, 12, 25, 8, 0, 0, 0, time.UTC)

	messages := []ChatMessage{
		{
			ID:   "u1",
			Role: "user",
			Text: "Inspect the build\nfailure.   \n",
			Attachments: []AttachmentItem{
				{Path: "/tmp/error.log", Name: "error`1.log", Kind: "file"},
				{Path: "/tmp/raw.png", Kind: "image"},
			},
		},
		{
			ID:   "a1",
			Role: "assistant",
			Text: "Here is the fix:\n\n```go\nfunc ok() bool { return true }\n```  ",
			Tools: []ToolEvent{
				{ID: "t1", Kind: "command", Title: "go test\x1b[31m\n./...", Status: "failed", ExitCode: &exitOne},
				{ID: "t2", Kind: "file", Title: "main`v2.go", Status: "completed", ExitCode: &exitZero},
			},
		},
		{
			ID:   "t-only",
			Role: "assistant",
			Text: "   ",
			Tools: []ToolEvent{
				{ID: "t3", Kind: "search", Status: "completed"},
			},
		},
		{
			ID:   "empty",
			Role: "system",
			Text: "   \n\t  ",
		},
		{
			ID:   "err1",
			Role: "error",
			Text: "Network reset",
		},
	}

	md := formatTranscriptMarkdown(transcriptExportInput{
		Title:      "Fix\x00 Build\u202e\nReport",
		Agent:      "codex\x07",
		Workspace:  "/home/dev/`modex`",
		ExportedAt: exportedAt,
		Messages:   messages,
	})

	wantFragments := []string{
		"# Fix Build Report\n",
		"- **Agent:** codex\n",
		"- **Workspace:** `/home/dev/'modex'`\n",
		"- **Exported:** 2026-12-25T08:00:00Z\n",
		"---\n",
		"## User\n\n**Attachments:** `error'1.log`, `/tmp/raw.png`\n\nInspect the build\nfailure.",
		"## Assistant\n\n<details>\n<summary>Tools (2)</summary>\n\n- [failed] **command** — `go test[31m ./...` (exit 1)\n- [completed] **file** — `main'v2.go`\n\n</details>\n\nHere is the fix:\n\n```go\nfunc ok() bool { return true }\n```",
		"<details>\n<summary>Tools (1)</summary>\n\n- [completed] **search** — `search`\n\n</details>",
		"## Error\n\nNetwork reset\n",
	}
	for _, frag := range wantFragments {
		if !strings.Contains(md, frag) {
			t.Errorf("exported markdown missing fragment:\n%q\n\nfull output:\n%s", frag, md)
		}
	}
	if strings.Contains(md, "## System") {
		t.Errorf("expected empty system message to be skipped, got:\n%s", md)
	}
	if strings.ContainsRune(md, '\x00') || strings.ContainsRune(md, '\x1b') || strings.ContainsRune(md, '\u202e') {
		t.Errorf("exported markdown still contains unsafe control/BiDi runes: %q", md)
	}
	if !strings.HasSuffix(md, "\n") {
		t.Errorf("expected trailing newline in markdown output")
	}

	fallback := formatTranscriptMarkdown(transcriptExportInput{
		ExportedAt: exportedAt,
		Messages:   []ChatMessage{{Role: "user", Text: "hi"}},
	})
	if !strings.HasPrefix(fallback, "# Modex Conversation\n") {
		t.Errorf("expected fallback title, got:\n%s", fallback)
	}
	if strings.Contains(fallback, "**Agent:**") || strings.Contains(fallback, "**Workspace:**") {
		t.Errorf("expected empty agent/workspace metadata lines omitted, got:\n%s", fallback)
	}
}

func TestExportFilenameSanitizationAndReservedNames(t *testing.T) {
	fixed := time.Date(2026, 12, 25, 10, 20, 30, 0, time.UTC)

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{name: "traversal and wildcards", raw: "../../evil:name*?\"<>|.txt", want: "evilname.txt.md"},
		{name: "control and bidi chars", raw: "a\x00b\x07c\x1fd\x7fe\u202ef.md", want: "abcdef.md"},
		{name: "empty slashes", raw: "   ///\\\\   ", want: "conversation.md"},
		{name: "enforces md suffix", raw: "notes", want: "notes.md"},
		{name: "preserves single md suffix", raw: "notes.MD", want: "notes.md"},
		{name: "windows CON", raw: "CON", want: "modex-CON.md"},
		{name: "windows prn with ext", raw: "prn.txt", want: "modex-prn.txt.md"},
		{name: "windows aux md", raw: "Aux.md", want: "modex-Aux.md"},
		{name: "windows nul", raw: "NUL", want: "modex-NUL.md"},
		{name: "windows com1", raw: "com1", want: "modex-com1.md"},
		{name: "windows com9", raw: "COM9.md", want: "modex-COM9.md"},
		{name: "windows lpt1", raw: "lpt1", want: "modex-lpt1.md"},
		{name: "windows lpt9", raw: "LPT9.log", want: "modex-LPT9.log.md"},
		{name: "non-reserved com10", raw: "COM10", want: "COM10.md"},
		{name: "non-reserved console", raw: "console", want: "console.md"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sanitizeExportFilename(tc.raw); got != tc.want {
				t.Fatalf("sanitizeExportFilename(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}

	// Length clamping must stay valid UTF-8 and keep .md suffix.
	longUTF8 := strings.Repeat("é", 120)
	clamped := sanitizeExportFilename(longUTF8)
	if !utf8.ValidString(clamped) || !strings.HasSuffix(clamped, ".md") || len(clamped) > 83 {
		t.Fatalf("unexpected clamped UTF-8 filename: len=%d valid=%v value=%q", len(clamped), utf8.ValidString(clamped), clamped)
	}

	if got := buildExportFilename("My Chat: v2.md", fixed); got != "modex-my-chat-v2-2026-12-25.md" {
		t.Fatalf("buildExportFilename = %q", got)
	}
	if got := buildExportFilename("../../   ///   ", fixed); got != "modex-conversation-2026-12-25.md" {
		t.Fatalf("buildExportFilename blank = %q", got)
	}
	longBuilt := buildExportFilename(strings.Repeat("a", 120), fixed)
	if !strings.HasPrefix(longBuilt, "modex-") || !strings.HasSuffix(longBuilt, "-2026-12-25.md") || len(longBuilt) > 80 {
		t.Fatalf("unexpected clamped generated filename: len=%d value=%q", len(longBuilt), longBuilt)
	}
}

func TestExportAtomicWriteCleansTempAndEnforces0600(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "transcript.md")
	if err := writeFileAtomic0600(dest, []byte("# First\n")); err != nil {
		t.Fatalf("first writeFileAtomic0600 failed: %v", err)
	}
	info, err := os.Stat(dest)
	if err != nil {
		t.Fatalf("stat dest: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 permissions, got %04o", perm)
		}
	}
	if err := writeFileAtomic0600(dest, []byte("# Second\n")); err != nil {
		t.Fatalf("overwrite writeFileAtomic0600 failed: %v", err)
	}
	data, err := os.ReadFile(dest)
	if err != nil || string(data) != "# Second\n" {
		t.Fatalf("unexpected overwritten content: %q err=%v", string(data), err)
	}

	// Attempting atomic rename onto an existing directory must fail and clean up its temp file.
	subDir := filepath.Join(dir, "existing-dir")
	if err := os.Mkdir(subDir, 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := writeFileAtomic0600(subDir, []byte("# Should Fail\n")); err == nil {
		t.Fatal("expected writeFileAtomic0600 onto directory to fail")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".modex-export-") {
			t.Fatalf("temp file leaked after failed rename: %s", e.Name())
		}
	}
}

func TestExportSlashCommandPathsGuardsAndPalette(t *testing.T) {
	homeDir := t.TempDir()
	cwdDir := t.TempDir()
	t.Setenv("HOME", homeDir)
	t.Setenv("USERPROFILE", homeDir)
	origWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(cwdDir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(origWD) })

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()

	// 1. No active conversation.
	submitComposerLine(m, "/export")
	if !strings.Contains(strings.ToLower(m.toast), "open a conversation") || !m.hasToastTone || m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast when no conversation open, toast=%q tone=%v/%v", m.toast, m.hasToastTone, m.toastToneOverride)
	}

	// 2. Active conversation with empty transcript (only whitespace system msg).
	m.threadID = "cx:exp-1"
	m.agentID = "codex"
	m.workspace = "/repo/modex"
	m.sessions = []SessionItem{{ID: "cx:exp-1", Agent: "codex", Title: "Demo Export", Workspace: "/repo/modex"}}
	m.messages = []ChatMessage{{Role: "system", Text: "   "}}
	submitComposerLine(m, "/export")
	if !strings.Contains(strings.ToLower(m.toast), "empty") || !m.hasToastTone || m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast on empty transcript, toast=%q tone=%v/%v", m.toast, m.hasToastTone, m.toastToneOverride)
	}

	// 3. Valid transcript, reject null byte, newlines, and directory paths cleanly.
	// Call handleExportSlash directly for control chars because composer.SetText sanitizes them on entry.
	m.messages = []ChatMessage{
		{Role: "user", Text: "Hello"},
		{Role: "assistant", Text: "World"},
	}
	_, _ = m.handleExportSlash("bad\x00file.md")
	if !strings.Contains(strings.ToLower(m.toast), "null") || m.toastToneOverride != toastToneError {
		t.Fatalf("expected null-byte rejection error toast, toast=%q", m.toast)
	}
	_, _ = m.handleExportSlash("bad\nfile.md")
	if !strings.Contains(strings.ToLower(m.toast), "newline") || m.toastToneOverride != toastToneError {
		t.Fatalf("expected newline rejection error toast, toast=%q", m.toast)
	}
	submitComposerLine(m, "/export "+cwdDir)
	if !strings.Contains(strings.ToLower(m.toast), "directory") || m.toastToneOverride != toastToneError {
		t.Fatalf("expected directory rejection error toast, toast=%q", m.toast)
	}
	submitComposerLine(m, "/export ~/")
	if !strings.Contains(strings.ToLower(m.toast), "directory") || m.toastToneOverride != toastToneError {
		t.Fatalf("expected trailing-slash dir rejection error toast, toast=%q", m.toast)
	}
	submitComposerLine(m, "/export ...")
	if !strings.Contains(strings.ToLower(m.toast), "dots only") || m.toastToneOverride != toastToneError {
		t.Fatalf("expected dot-only filename rejection error toast, toast=%q", m.toast)
	}
	submitComposerLine(m, "/export "+filepath.Join(cwdDir, "missing-dir", "out.md"))
	if !strings.Contains(strings.ToLower(m.toast), "export failed") || m.toastToneOverride != toastToneError {
		t.Fatalf("expected write failure error toast for missing parent dir, toast=%q", m.toast)
	}

	// 4. Default path writes into cwd with modex-<slug>-YYYY-MM-DD.md and 0600 perms.
	submitComposerLine(m, "/export")
	today := time.Now().UTC().Format("2006-01-02")
	wantDefault := filepath.Join(cwdDir, "modex-demo-export-"+today+".md")
	if !strings.Contains(m.toast, wantDefault) || (m.hasToastTone && m.toastToneOverride == toastToneError) {
		t.Fatalf("expected success toast with default output path %q, got %q", wantDefault, m.toast)
	}
	info, err := os.Stat(wantDefault)
	if err != nil {
		t.Fatalf("expected exported file at %s: %v", wantDefault, err)
	}
	if runtime.GOOS != "windows" {
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 perms on exported file, got %04o", info.Mode().Perm())
		}
	}
	body, err := os.ReadFile(wantDefault)
	if err != nil || !strings.Contains(string(body), "# Demo Export") || !strings.Contains(string(body), "## Assistant") {
		t.Fatalf("unexpected exported file body: %q err=%v", string(body), err)
	}

	// 5. Leading ~/ expansion + enforcing .md suffix.
	submitComposerLine(m, "/export ~/my-note")
	wantHome := filepath.Join(homeDir, "my-note.md")
	if !strings.Contains(m.toast, wantHome) {
		t.Fatalf("expected success toast with expanded home path %q, got %q", wantHome, m.toast)
	}
	if _, err := os.Stat(wantHome); err != nil {
		t.Fatalf("expected home-expanded exported file at %s: %v", wantHome, err)
	}

	// 6. Reserved basename via explicit path is prefixed safely.
	submitComposerLine(m, "/export ~/CON")
	wantReserved := filepath.Join(homeDir, "modex-CON.md")
	if _, err := os.Stat(wantReserved); err != nil {
		t.Fatalf("expected sanitized reserved export at %s (toast=%q): %v", wantReserved, m.toast, err)
	}

	// 7. Palette action export_transcript delegates cleanly.
	_, _ = m.executePaletteAction("export_transcript")
	if !strings.Contains(m.toast, wantDefault) {
		t.Fatalf("expected export_transcript palette action to export to %q, toast=%q", wantDefault, m.toast)
	}
}

func TestForkSlashCommandGuardsNestedFlatAndErrors(t *testing.T) {
	fake := newFakeHubTransport("inst-fork")
	defer fake.Close()

	var forkCalls []map[string]any
	var listCalls int
	var readIDs []string
	var forkResp json.RawMessage
	var forkErr error

	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/fork":
			forkCalls = append(forkCalls, params)
			if forkErr != nil {
				return nil, forkErr
			}
			return forkResp, nil
		case "threads/list":
			listCalls++
			return json.RawMessage(`{"data":[]}`), nil
		case "threads/read":
			if tid, ok := params["thread_id"].(string); ok {
				readIDs = append(readIDs, tid)
			}
			return json.RawMessage(`{"thread":{"id":"` + params["thread_id"].(string) + `"},"messages":[]}`), nil
		case "threads/resume":
			return json.RawMessage(`{"thread":{"id":"` + params["thread_id"].(string) + `"}}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}

	// Guards: disconnected, empty threadID, active orchestrator run, active turn, pending turn, stopping turn, loading thread, already forking.
	m.hub = fake
	m.connected = false
	m.threadID = "cx:orig"
	if cmd := submitComposerLine(m, "/fork"); cmd != nil || m.toastToneOverride != toastToneError {
		t.Fatalf("expected disconnected /fork to error-toast and no-op, cmd=%v toast=%q", cmd, m.toast)
	}
	m.connected = true
	m.threadID = ""
	if cmd := submitComposerLine(m, "/fork"); cmd != nil || m.toastToneOverride != toastToneError {
		t.Fatalf("expected empty threadID /fork to error-toast and no-op, cmd=%v toast=%q", cmd, m.toast)
	}
	m.threadID = "cx:orig"
	m.activeOrchRunID = "run-1"
	if cmd := submitComposerLine(m, "/fork"); cmd != nil || m.toastToneOverride != toastToneError {
		t.Fatalf("expected active orch /fork to error-toast and no-op, cmd=%v toast=%q", cmd, m.toast)
	}
	m.activeOrchRunID = ""
	for _, tc := range []struct {
		name  string
		setup func()
		clear func()
	}{
		{"activeTurn", func() { m.activeTurn = "t1" }, func() { m.activeTurn = "" }},
		{"pendingTurn", func() { m.pendingTurn = true }, func() { m.pendingTurn = false }},
		{"stoppingTurn", func() { m.stoppingTurn = true }, func() { m.stoppingTurn = false }},
		{"loadingThread", func() { m.loadingThread = "cx:other" }, func() { m.loadingThread = "" }},
	} {
		tc.setup()
		if cmd := submitComposerLine(m, "/fork"); cmd != nil || m.toastToneOverride != toastToneError {
			t.Fatalf("expected %s guard on /fork to error-toast and no-op, cmd=%v toast=%q", tc.name, cmd, m.toast)
		}
		tc.clear()
	}
	if len(forkCalls) != 0 {
		t.Fatalf("expected zero threads/fork RPCs while guarded, got %+v", forkCalls)
	}

	// 1. Nested response { thread: { id, workspace } }.
	m.agentID = "codex"
	m.workspace = "/repo/modex"
	m.threadID = "cx:orig"
	forkResp = json.RawMessage(`{"thread":{"id":"cx:fork-nested","workspace":"/repo/forked"}}`)
	cmd := submitComposerLine(m, "/fork")
	if cmd == nil || !m.forking {
		t.Fatalf("expected /fork to dispatch RPC and set forking=true, cmd=%v forking=%v", cmd, m.forking)
	}
	if dup := submitComposerLine(m, "/fork"); dup != nil {
		t.Fatal("expected duplicate /fork while forking to be ignored")
	}
	_, followCmd := m.Update(cmd())
	if m.forking {
		t.Fatal("expected m.forking cleared after fork response")
	}
	if !strings.Contains(strings.ToLower(m.toast), "forked") || (m.hasToastTone && m.toastToneOverride == toastToneError) {
		t.Fatalf("expected success toast after nested fork, got %q", m.toast)
	}
	for _, msg := range runTeaBatchAndCollect(followCmd) {
		m.Update(msg)
	}
	wsFork, _ := forkCalls[0]["workspace"].(string)
	if len(forkCalls) != 1 || forkCalls[0]["thread_id"] != "cx:orig" || filepath.ToSlash(wsFork) != "/repo/modex" {
		t.Fatalf("unexpected threads/fork params: %+v", forkCalls)
	}
	if listCalls == 0 {
		t.Fatal("expected sessions list refresh after fork")
	}
	if m.threadID != "cx:fork-nested" || filepath.ToSlash(m.workspace) != "/repo/forked" || len(readIDs) == 0 || readIDs[len(readIDs)-1] != "cx:fork-nested" {
		t.Fatalf("expected forked nested thread opened, threadID=%q workspace=%q readIDs=%v", m.threadID, m.workspace, readIDs)
	}

	// 2. Flat response { id } with empty workspace omitted from RPC payload.
	m.workspace = ""
	m.repoWorkspace = ""
	m.sessions = nil
	forkResp = json.RawMessage(`{"id":"cx:fork-flat"}`)
	_, palCmd := m.executePaletteAction("fork_session")
	if palCmd == nil {
		t.Fatal("expected fork_session palette action to dispatch threads/fork")
	}
	_, followFlat := m.Update(palCmd())
	for _, msg := range runTeaBatchAndCollect(followFlat) {
		m.Update(msg)
	}
	lastCall := forkCalls[len(forkCalls)-1]
	if lastCall["thread_id"] != "cx:fork-nested" {
		t.Fatalf("expected second fork from cx:fork-nested, got %+v", lastCall)
	}
	if _, hasWS := lastCall["workspace"]; hasWS {
		t.Fatalf("expected empty workspace omitted from threads/fork params, got %+v", lastCall)
	}
	if m.threadID != "cx:fork-flat" {
		t.Fatalf("expected flat forked thread cx:fork-flat opened, got %q", m.threadID)
	}

	// 3. RPC error leaves current thread open and shows error toast.
	forkErr = errors.New("source thread is active")
	errCmd := submitComposerLine(m, "/fork")
	m.Update(errCmd())
	if m.forking {
		t.Fatal("expected m.forking cleared after RPC error")
	}
	if m.threadID != "cx:fork-flat" || !strings.Contains(m.toast, "source thread is active") || !m.hasToastTone || m.toastToneOverride != toastToneError {
		t.Fatalf("expected error toast preserving threadID, threadID=%q toast=%q tone=%v/%v", m.threadID, m.toast, m.hasToastTone, m.toastToneOverride)
	}

	// 4. Empty thread ID in success payload shows error toast.
	forkErr = nil
	forkResp = json.RawMessage(`{"thread":{"id":"   "}}`)
	emptyCmd := submitComposerLine(m, "/fork")
	m.Update(emptyCmd())
	if m.forking || !m.hasToastTone || m.toastToneOverride != toastToneError || !strings.Contains(strings.ToLower(m.toast), "empty") {
		t.Fatalf("expected error toast on empty forked thread ID, forking=%v toast=%q", m.forking, m.toast)
	}

	// 5. Stale openGen / hostGen response is ignored cleanly.
	m.forking = false
	m.Update(sessionActionMsg{hostGen: m.hostGen + 99, openGen: m.openGen, action: "fork", threadID: "cx:stale-host"})
	if m.threadID != "cx:fork-flat" {
		t.Fatalf("stale hostGen fork hijacked active thread: %q", m.threadID)
	}
	m.Update(sessionActionMsg{hostGen: m.hostGen, openGen: m.openGen + 99, action: "fork", threadID: "cx:stale-open"})
	if m.threadID != "cx:fork-flat" {
		t.Fatalf("stale openGen fork hijacked active thread: %q", m.threadID)
	}
}

func TestExportAndForkDiscoverability(t *testing.T) {
	slashNames := make(map[string]bool)
	for _, s := range builtinSlashCommands() {
		slashNames[s.Name] = true
	}
	for _, name := range []string{"export", "fork"} {
		if !slashNames[name] {
			t.Errorf("builtinSlashCommands missing /%s", name)
		}
	}

	paletteIDs := make(map[string]bool)
	for _, a := range builtInPaletteActions() {
		paletteIDs[a.ID] = true
	}
	for _, id := range []string{"export_transcript", "fork_session"} {
		if !paletteIDs[id] {
			t.Errorf("builtInPaletteActions missing %q", id)
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 34})
	submitComposerLine(m, "/help")
	if !strings.Contains(m.toast, "/export") || !strings.Contains(m.toast, "/fork") {
		t.Errorf("expected /help output to list /export and /fork, got %q", m.toast)
	}

	m.comp.SetText("/exp")
	m.refreshSlashMatches()
	if len(m.slashMatches) == 0 || m.slashMatches[0].Name != "export" {
		t.Errorf("expected slash autocomplete for /exp to match export, got %+v", m.slashMatches)
	}
	m.comp.SetText("/for")
	m.refreshSlashMatches()
	if len(m.slashMatches) == 0 || m.slashMatches[0].Name != "fork" {
		t.Errorf("expected slash autocomplete for /for to match fork, got %+v", m.slashMatches)
	}
}

func TestForkClearsLatchOnDisconnectAndOpenGenBump(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.connected = true
	m.threadID = "thr-1"
	m.hasOpenedThread = true
	m.forking = true
	staleGen := m.openGen

	m.Update(hubDisconnectedMsg{hostGen: m.hostGen})
	if m.forking {
		t.Fatal("expected hubDisconnectedMsg to clear m.forking")
	}

	m.connected = true
	m.forking = true
	m.loadingThread = "thr-next"
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.forking {
		t.Fatal("expected Escape-cancel loading (openGen++) to clear m.forking")
	}
	// Late stale fork completion must remain ignored without re-latching m.forking.
	m.Update(sessionActionMsg{action: "fork", hostGen: m.hostGen, openGen: staleGen, threadID: "thr-stale"})
	if m.forking || m.threadID != "thr-1" {
		t.Fatalf("expected stale fork result dropped cleanly, got forking=%v threadID=%q", m.forking, m.threadID)
	}
}
