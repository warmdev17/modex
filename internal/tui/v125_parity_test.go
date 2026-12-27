package tui

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/supervisor"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("broken pipe")
}

func TestGlobalSearchVietnameseNormalizationParity(t *testing.T) {
	// All 15 Vietnamese tone-order pairs: oa/oe/uy x (grave, acute, hook, tilde, dot below).
	pairs := [][2]string{
		{"hoà", "hòa"},
		{"hoá", "hóa"},
		{"hoả", "hỏa"},
		{"hoã", "hõa"},
		{"hoạ", "họa"},
		{"hoè", "hòe"},
		{"hoé", "hóe"},
		{"hoẻ", "hỏe"},
		{"hoẽ", "hõe"},
		{"hoẹ", "họe"},
		{"thuỳ", "thùy"},
		{"thuý", "thúy"},
		{"thuỷ", "thủy"},
		{"thuỹ", "thũy"},
		{"thuỵ", "thụy"},
	}
	for _, pair := range pairs {
		oldTone := pair[0]
		newTone := pair[1]
		if gotOld, gotNew := normalizeSearchText(oldTone), normalizeSearchText(newTone); gotOld != gotNew {
			t.Errorf("tone-order mismatch: %q -> %q vs %q -> %q", oldTone, gotOld, newTone, gotNew)
		}
		upper := strings.ToUpper(newTone)
		if got := normalizeSearchText(upper); got != normalizeSearchText(oldTone) {
			t.Errorf("uppercase tone-order mismatch: %q -> %q vs %q", upper, got, normalizeSearchText(oldTone))
		}
	}

	// NFC vs NFD (including non-canonical combining mark order) must match identically.
	nfdHoa := "ho\u0300a"
	nfdHoaAlt := "hoa\u0300"
	if normalizeSearchText(nfdHoa) != normalizeSearchText("hòa") || normalizeSearchText(nfdHoaAlt) != normalizeSearchText("hoà") {
		t.Fatalf("NFD tone-order mismatch: %q / %q", normalizeSearchText(nfdHoa), normalizeSearchText(nfdHoaAlt))
	}
	// Combined vowel modifier + dot below in reversed order must match precomposed NFC.
	if normalizeSearchText("a\u0302\u0323") != normalizeSearchText("ậ") || normalizeSearchText("a\u0323\u0302") != normalizeSearchText("ậ") {
		t.Fatalf("combining mark ordering mismatch for ậ")
	}
	// Preserve Desktop/Android contract: do not over-fold distinct Vietnamese vowels/tones.
	if normalizeSearchText("chưa") == normalizeSearchText("chua") {
		t.Fatal("expected distinct Vietnamese vowels 'chưa' and 'chua' not to fold identically")
	}
	// Match ranges map cleanly back to original UTF-8 byte spans.
	src := "Chuẩn " + nfdHoa + " và HÒA bình"
	ranges := findNormalizedMatchRanges(src, "hoà")
	if len(ranges) != 2 {
		t.Fatalf("expected 2 match ranges, got %+v", ranges)
	}
	if got := src[ranges[0].Start:ranges[0].End]; got != nfdHoa {
		t.Fatalf("expected first span %q, got %q", nfdHoa, got)
	}
	if got := src[ranges[1].Start:ranges[1].End]; got != "HÒA" {
		t.Fatalf("expected second span %q, got %q", "HÒA", got)
	}
}

func TestGlobalSearchAcrossSessionsAndOverlay(t *testing.T) {
	threads := []SessionItem{
		{ID: "t1", Agent: "codex", Title: "Bàn về chữ hòa", Workspace: "/repo", UpdatedAt: 200},
		{ID: "t2", Agent: "claude", Title: "API Refactor", Workspace: "/repo", UpdatedAt: 300},
		{ID: "t3", Agent: "opencode", Title: "Long log", Workspace: "/repo", UpdatedAt: 100},
	}
	longPrefix := strings.Repeat("alpha beta ", 25)
	cache := map[string][]ChatMessage{
		"t2": {
			{ID: "m2", Role: "assistant", Text: "Kiểm tra thuỷ tinh và ho\u0300a bình", CreatedAt: time.Unix(301, 0)},
		},
		"t3": {
			{ID: "m3", Role: "user", Text: longPrefix + "needle_target_token trailing", CreatedAt: time.Unix(101, 0)},
		},
	}

	hits := searchAcrossSessions("hoà", threads, cache, 3, 20)
	if len(hits) != 2 {
		t.Fatalf("expected 2 hits for 'hoà', got %d: %+v", len(hits), hits)
	}
	if hits[0].ThreadID != "t1" || hits[0].Source != "title" {
		t.Fatalf("expected title hit on t1 ranked first, got %+v", hits[0])
	}
	if hits[1].ThreadID != "t2" || hits[1].Source != "message" || hits[1].MessageID != "m2" {
		t.Fatalf("expected message hit on t2/m2 ranked second, got %+v", hits[1])
	}

	longHits := searchAcrossSessions("needle_target_token", threads, cache, 3, 20)
	if len(longHits) != 1 || !strings.Contains(longHits[0].Snippet, "needle_target_token") || !strings.HasPrefix(longHits[0].Snippet, "…") {
		t.Fatalf("expected centered snippet containing match, got %+v", longHits)
	}

	// Overlay wiring via /search, Up/Down, Enter jump, Esc close, and /find preservation.
	var openedID string
	fakeHub := newFakeHubTransport("inst-1")
	fakeHub.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "threads/read" {
			openedID = params["thread_id"].(string)
			return json.RawMessage(`{"messages":[{"id":"m2","role":"assistant","text":"Kiểm tra thuỷ tinh"}]}`), nil
		}
		return json.RawMessage(`{}`), nil
	}
	m := NewModel(context.Background(), Options{StateDir: t.TempDir(), Workspace: "/repo"})
	m.hub = fakeHub
	m.connected = true
	m.sessions = threads
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}, {ID: "claude", Label: "Claude", Ready: true}}
	m.threadID = "t1"
	m.messages = []ChatMessage{{ID: "m1", Role: "user", Text: "Active live message with thuỷ"}}
	m.cacheThreadMessages("t2", cache["t2"])

	// Slash /search with initial query opens OverlayGlobalSearch (while /find stays in-thread search).
	m.comp.SetText("/search thủy")
	_, _ = m.submitComposer()
	if m.overlay != OverlayGlobalSearch {
		t.Fatalf("expected /search to open OverlayGlobalSearch, got %v", m.overlay)
	}
	if len(m.globalSearchHits) != 2 {
		t.Fatalf("expected active m.messages + cached t2 hits for 'thủy', got %+v", m.globalSearchHits)
	}
	rendered := ansi.Strip(m.View())
	if !strings.Contains(rendered, "Search") || !strings.Contains(rendered, "API Refactor") {
		t.Fatalf("expected rendered global search overlay with matched session, got:\n%s", rendered)
	}

	// Navigate down to t2 and hit Enter to trigger openThreadCmd.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	if m.globalSearchSelected != 1 {
		t.Fatalf("expected selection 1 after Down, got %d", m.globalSearchSelected)
	}
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayNone {
		t.Fatalf("expected Enter to close OverlayGlobalSearch, got %v", m.overlay)
	}
	if cmd == nil {
		t.Fatal("expected Enter on another thread to return open command")
	}
	for _, msg := range collectCmdMsgs(cmd) {
		m.Update(msg)
	}
	if openedID != "t2" || m.threadID != "t2" {
		t.Fatalf("expected Jump to open thread t2, openedID=%q threadID=%q", openedID, m.threadID)
	}

	// Esc closes OverlayGlobalSearch cleanly; Ctrl+F stays in-thread search.
	m.openGlobalSearch("thủy")
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone {
		t.Fatalf("expected Esc to close OverlayGlobalSearch, got %v", m.overlay)
	}
	_, _ = m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	if !m.searchActive || m.overlay != OverlayNone {
		t.Fatalf("expected Ctrl+F to stay in-thread search, searchActive=%v overlay=%v", m.searchActive, m.overlay)
	}
	m.closeSearch()
	m.comp.SetText("/find live")
	_, _ = m.submitComposer()
	if !m.searchActive || m.overlay != OverlayNone {
		t.Fatalf("expected /find to stay in-thread search, searchActive=%v overlay=%v", m.searchActive, m.overlay)
	}
	m.closeSearch()

	// Host switch clears cached thread messages so sessions never leak across hosts.
	m.switchHostInternal("local", true)
	if len(m.threadMessagesCache) != 0 {
		t.Fatalf("expected threadMessagesCache cleared on host switch, got %d", len(m.threadMessagesCache))
	}
}

func collectCmdMsgs(cmd tea.Cmd) []tea.Msg {
	if cmd == nil {
		return nil
	}
	msg := cmd()
	if msg == nil {
		return nil
	}
	if batch, ok := msg.(tea.BatchMsg); ok {
		var out []tea.Msg
		for _, sub := range batch {
			out = append(out, collectCmdMsgs(sub)...)
		}
		return out
	}
	return []tea.Msg{msg}
}

func TestBookmarksLifecyclePersistenceCapAndPrune(t *testing.T) {
	stateDir := t.TempDir()
	m := NewModel(context.Background(), Options{StateDir: stateDir, Workspace: "/repo"})
	m.activeHostID = "local"
	m.threadID = "th:1"
	m.sessions = []SessionItem{{ID: "th:1", Title: "Alpha chat", Agent: "codex"}}
	m.messages = []ChatMessage{
		{ID: "m1", Role: "user", Text: "First question"},
		{ID: "m2", Role: "assistant", Text: "Important answer   with   spaces"},
	}

	// Collision-free bookmark IDs when threadID contains colons.
	if makeBookmarkID("a:b", "c") == makeBookmarkID("a", "b:c") {
		t.Fatal("bookmark IDs collided across colon boundaries")
	}

	// Add via /bookmark add, dedupe on repeat add, toggle off via /bookmark toggle.
	m.comp.SetText("/bookmark add")
	_, _ = m.submitComposer()
	list := m.loadBookmarksForActiveHost()
	if len(list) != 1 || list[0].MessageID != "m2" || list[0].Snippet != "Important answer with spaces" {
		t.Fatalf("unexpected bookmarks after add: %+v", list)
	}
	m.comp.SetText("/bookmark add m2")
	_, _ = m.submitComposer()
	if got := m.loadBookmarksForActiveHost(); len(got) != 1 {
		t.Fatalf("expected dedupe on repeated add, got %d", len(got))
	}

	// Atomic 0600 file check and no leftover temp files.
	bmPath := filepath.Join(stateDir, bookmarksFileName)
	info, err := os.Stat(bmPath)
	if err != nil {
		t.Fatalf("expected %s to exist: %v", bmPath, err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatalf("expected 0600 perms on bookmarks file, got %04o", info.Mode().Perm())
	}
	entries, _ := os.ReadDir(stateDir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("leftover temp file in stateDir: %s", e.Name())
		}
	}

	// Reload from disk in a fresh Model instance.
	m2 := NewModel(context.Background(), Options{StateDir: stateDir, Workspace: "/repo"})
	m2.activeHostID = "local"
	reloaded := m2.loadBookmarksForActiveHost()
	if len(reloaded) != 1 || reloaded[0].ThreadID != "th:1" || reloaded[0].MessageID != "m2" {
		t.Fatalf("reload mismatch: %+v", reloaded)
	}

	// Host isolation + hard cap 200 per host (evicting oldest).
	m2.activeHostID = "remote-b"
	if err := m2.saveBookmarksForActiveHost([]BookmarkEntry{
		{ThreadID: "rem-1", MessageID: "rm1", Snippet: "Remote bookmark", CreatedAt: 10},
	}); err != nil {
		t.Fatalf("save remote bookmark failed: %v", err)
	}
	m2.activeHostID = "local"
	bulk := make([]BookmarkEntry, 0, 210)
	for i := 0; i < 210; i++ {
		bulk = append(bulk, BookmarkEntry{
			ThreadID:  "bulk",
			MessageID: strings.Repeat("x", 1) + jsonNumber(i),
			Snippet:   "entry " + jsonNumber(i),
			CreatedAt: int64(i + 1),
		})
	}
	if err := m2.saveBookmarksForActiveHost(bulk); err != nil {
		t.Fatalf("bulk save failed: %v", err)
	}
	capped := m2.loadBookmarksForActiveHost()
	if len(capped) != maxBookmarksPerHost {
		t.Fatalf("expected cap %d, got %d", maxBookmarksPerHost, len(capped))
	}
	if capped[0].CreatedAt != 210 || capped[len(capped)-1].CreatedAt != 11 {
		t.Fatalf("expected oldest 10 evicted (210..11), got newest=%d oldest=%d", capped[0].CreatedAt, capped[len(capped)-1].CreatedAt)
	}
	m2.activeHostID = "remote-b"
	if len(m2.loadBookmarksForActiveHost()) != 1 {
		t.Fatal("expected remote-b bookmarks preserved when local cap evicted")
	}

	// Pruning deleted thread removes only that thread's bookmarks.
	m2.activeHostID = "local"
	_ = m2.saveBookmarksForActiveHost([]BookmarkEntry{
		{ThreadID: "del-me", MessageID: "a", Snippet: "drop1", CreatedAt: 1},
		{ThreadID: "keep-me", MessageID: "b", Snippet: "keep", CreatedAt: 2},
		{ThreadID: "del-me", MessageID: "c", Snippet: "drop2", CreatedAt: 3},
	})
	m2.pruneLocalSessions([]string{"del-me"})
	afterPrune := m2.loadBookmarksForActiveHost()
	if len(afterPrune) != 1 || afterPrune[0].ThreadID != "keep-me" {
		t.Fatalf("expected del-me bookmarks pruned, got %+v", afterPrune)
	}

	// 'd' deletes when filter is empty; 'x' also deletes; Esc closes.
	_ = m2.addBookmarkEntry(BookmarkEntry{ThreadID: "keep-2", MessageID: "m9", Snippet: "second keep", CreatedAt: 20})
	m2.comp.SetText("/bookmark list")
	_, _ = m2.submitComposer()
	if m2.overlay != OverlayBookmarks {
		t.Fatalf("expected OverlayBookmarks, got %v", m2.overlay)
	}
	if view := ansi.Strip(m2.View()); !strings.Contains(view, "keep") {
		t.Fatalf("expected bookmark snippet in overlay view, got:\n%s", view)
	}
	// Typing filter prevents accidental 'd' delete.
	m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("s")})
	m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if len(m2.loadBookmarksForActiveHost()) != 2 {
		t.Fatalf("expected 'd' while filtering not to delete bookmark, got %d", len(m2.loadBookmarksForActiveHost()))
	}
	m2.ovFilter = ""
	m2.ovSelected = 0
	m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("d")})
	if got := m2.loadBookmarksForActiveHost(); len(got) != 1 {
		t.Fatalf("expected 'd' to delete selected bookmark, got %+v", got)
	}
	m2.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("x")})
	if got := m2.loadBookmarksForActiveHost(); len(got) != 0 {
		t.Fatalf("expected 'x' to delete selected bookmark, got %+v", got)
	}
	m2.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m2.overlay != OverlayNone {
		t.Fatalf("expected Esc to close OverlayBookmarks, got %v", m2.overlay)
	}

	// Corrupt JSON recovers gracefully without crashing.
	if err := os.WriteFile(bmPath, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := m2.loadBookmarksForActiveHost(); len(got) != 0 {
		t.Fatalf("expected empty bookmarks on corrupt file, got %+v", got)
	}
}

func jsonNumber(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestInsightsComputationMarkdownAndCopyFallback(t *testing.T) {
	ctxTok := int64(45000)
	ctxWin := int64(100000)
	totTok := int64(60000)
	usage := &SessionUsage{
		ContextTokens: &ctxTok,
		ContextWindow: &ctxWin,
		TotalTokens:   &totTok,
	}
	t0 := time.Unix(1000, 0)
	diffDetail := strings.Join([]string{
		"diff --git a/foo.go b/foo.go",
		"index 111..222 100644",
		"--- a/foo.go",
		"+++ b/foo.go",
		"@@ -1,2 +1,3 @@",
		" line1",
		"-old",
		"+new1",
		"+new2",
		"diff --git a/bin.png b/bin.png",
		"Binary files a/bin.png and b/bin.png differ",
	}, "\n")
	msgs := []ChatMessage{
		{ID: "u1", Role: "user", Text: "Inspect repo", CreatedAt: t0},
		{
			ID:        "a1",
			Role:      "assistant",
			Text:      "Done",
			CreatedAt: t0.Add(4 * time.Second),
			Tools: []ToolEvent{
				{ID: "r1", Kind: "read", Title: "Read main.go", Status: "completed", Duration: 100 * time.Millisecond},
				{ID: "e1", Kind: "file", Title: "foo.go, bar.go", Detail: diffDetail, Status: "completed", Duration: 200 * time.Millisecond},
				{ID: "s1", Kind: "command", Title: "go test ./...", Status: "failed", Duration: 500 * time.Millisecond},
				{ID: "q1", Kind: "search", Title: "rg needle", Status: "completed"},
				{ID: "mc1", Kind: "tool", Title: "mcp__github__search_issues", Status: "completed"},
				{ID: "o1", Kind: "thought", Title: "Thinking...", Status: "completed"},
			},
		},
		{ID: "u2", Role: "user", Text: "Second turn", CreatedAt: t0.Add(10 * time.Second)},
		{
			ID:        "a2",
			Role:      "assistant",
			Text:      "Replied",
			Duration:  10 * time.Second,
			CreatedAt: t0.Add(20 * time.Second),
		},
	}

	ins := computeSessionInsights(msgs, usage)
	if ins.ContextPercent == nil || *ins.ContextPercent != 45 {
		t.Fatalf("expected 45%% context, got %v", ins.ContextPercent)
	}
	if ins.TurnCount != 2 || ins.AvgTurnDuration != 7*time.Second || ins.MaxTurnDuration != 10*time.Second {
		t.Fatalf("unexpected turn metrics: count=%d avg=%v max=%v", ins.TurnCount, ins.AvgTurnDuration, ins.MaxTurnDuration)
	}
	if ins.ToolTotal != 6 || ins.ToolSucceeded != 5 || ins.ToolFailed != 1 {
		t.Fatalf("unexpected tool totals: %+v", ins)
	}
	for _, cat := range insightToolCategories {
		if ins.ToolCategories[cat] != 1 {
			t.Errorf("expected category %s = 1, got %d (all=%+v)", cat, ins.ToolCategories[cat], ins.ToolCategories)
		}
	}
	if ins.DiffFiles != 3 || ins.DiffAdded != 2 || ins.DiffDeleted != 1 {
		t.Fatalf("unexpected diff stats: files=%d +%d -%d (%v)", ins.DiffFiles, ins.DiffAdded, ins.DiffDeleted, ins.TouchedFiles)
	}

	md := formatInsightsMarkdown("Test Chat", ins)
	for _, want := range []string{"# Session Insights", "45%", "45.0k / 100.0k", "Read", "Edit", "Shell", "Search", "MCP", "Other", "+2", "-1", "3 files"} {
		if !strings.Contains(md, want) {
			t.Errorf("insights markdown missing %q:\n%s", want, md)
		}
	}

	// Headless render + 'c' OSC52 copy.
	var clipBuf bytes.Buffer
	m := NewModel(context.Background(), Options{StateDir: t.TempDir(), ClipboardOut: &clipBuf})
	m.threadID = "t1"
	m.messages = msgs
	m.usage = usage
	m.comp.SetText("/insights")
	_, _ = m.submitComposer()
	if m.overlay != OverlayInsights {
		t.Fatalf("expected OverlayInsights, got %v", m.overlay)
	}
	view := ansi.Strip(m.View())
	for _, want := range []string{"Session Insights", "45%", "Read", "Edit", "Shell", "Search", "MCP", "Other", "+2", "-1"} {
		if !strings.Contains(view, want) {
			t.Errorf("insights overlay view missing %q:\n%s", want, view)
		}
	}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	rawClip := clipBuf.String()
	if !strings.Contains(rawClip, "\x1b]52;c;") {
		t.Fatalf("expected OSC52 sequence written to ClipboardOut, got %q", rawClip)
	}
	b64Start := strings.Index(rawClip, ";c;") + 3
	b64End := strings.Index(rawClip[b64Start:], "\x07")
	decoded, err := base64.StdEncoding.DecodeString(rawClip[b64Start : b64Start+b64End])
	if err != nil || !strings.Contains(string(decoded), "Session Insights") {
		t.Fatalf("unexpected OSC52 decoded payload: err=%v body=%q", err, string(decoded))
	}

	// Fallback to atomic 0600 file when ClipboardOut fails (no panic).
	fbDir := t.TempDir()
	mFail := NewModel(context.Background(), Options{StateDir: fbDir, ClipboardOut: failingWriter{}})
	mFail.threadID = "t1"
	mFail.messages = msgs
	mFail.usage = usage
	mFail.overlay = OverlayInsights
	mFail.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("c")})
	fbPath := filepath.Join(fbDir, "session-insights.md")
	fbData, err := os.ReadFile(fbPath)
	if err != nil {
		t.Fatalf("expected atomic fallback file %s: %v", fbPath, err)
	}
	if !strings.Contains(string(fbData), "Session Insights") {
		t.Fatalf("unexpected fallback insights content: %s", string(fbData))
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(fbPath); err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("expected 0600 fallback file perms, err=%v", err)
		}
	}

	mFail.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if mFail.overlay != OverlayNone {
		t.Fatalf("expected Esc to close OverlayInsights, got %v", mFail.overlay)
	}
}

func TestV125SlashAndPaletteEntriesRegistered(t *testing.T) {
	slashes := map[string]bool{}
	for _, s := range builtinSlashCommands() {
		slashes[s.Name] = true
	}
	for _, name := range []string{"search", "bookmark", "insights", "find"} {
		if !slashes[name] {
			t.Errorf("builtinSlashCommands missing /%s", name)
		}
	}
	palIDs := map[string]bool{}
	for _, a := range builtInPaletteActions() {
		palIDs[a.ID] = true
	}
	for _, id := range []string{"global_search", "bookmarks", "insights"} {
		if !palIDs[id] {
			t.Errorf("builtInPaletteActions missing %q", id)
		}
	}
}

func TestHistoryDecodeTurnDurationIntoInsights(t *testing.T) {
	rawJSON := `{
		"messages": [
			{"id":"u1","role":"user","turn_id":"t1","text":"First","duration_ms":4200},
			{"id":"c1","role":"command","turn_id":"t1","command":"go test","status":"completed"},
			{"id":"a1","role":"assistant","turn_id":"t1","text":"Done 1"},
			{"id":"u2","role":"user","turn_id":"t2","text":"Second","duration_ms":12000},
			{"id":"a2a","role":"assistant","turn_id":"t2","text":"Checking","duration_ms":12000},
			{"id":"c2","role":"command","turn_id":"t2","command":"rg foo","status":"completed","duration_ms":12000},
			{"id":"a2b","role":"assistant","turn_id":"t2","text":"Done 2","duration_ms":12000},
			{"id":"u3","role":"user","turn_id":"t3","text":"Third"},
			{"id":"p3","role":"plan","turn_id":"t3","text":"Plan 3","duration_ms":1500.5},
			{"id":"u4","role":"user","turn_id":"t4","text":"Fourth invalid","duration_ms":-500},
			{"id":"a4","role":"assistant","turn_id":"t4","text":"No leak"},
			{"id":"u5","role":"user","turn_id":"t5","text":"Fifth active","status":"inProgress","elapsed_ms":9000},
			{"id":"a5","role":"assistant","turn_id":"t5","text":"Working"},
			{"id":"u6","role":"user","turn_id":"t6","text":"Sixth huge","duration_ms":99999999},
			{"id":"a6","role":"assistant","turn_id":"t6","text":"Rejected"}
		]
	}`
	var wire historyWirePayload
	if err := json.Unmarshal([]byte(rawJSON), &wire); err != nil {
		t.Fatalf("unmarshal history payload: %v", err)
	}
	decoded := decodeHistoryMessages(wire.Messages)

	// Direct guard checks for non-JSON float values (NaN / Inf / zero).
	for _, bad := range []float64{0, -1, math.NaN(), math.Inf(1), math.Inf(-1), maxTurnDurationMs + 1} {
		if got := parseWireDurationMs(&bad); got != 0 {
			t.Errorf("parseWireDurationMs(%v) = %v, want 0", bad, got)
		}
	}

	gotByID := map[string]time.Duration{}
	for _, msg := range decoded {
		if msg.Role == "assistant" {
			gotByID[msg.ID] = msg.Duration
		}
	}
	if got := gotByID["a1"]; got != 4200*time.Millisecond {
		t.Errorf("a1 duration = %v, want 4.2s", got)
	}
	if got := gotByID["a2a"]; got != 12*time.Second {
		t.Errorf("a2a duration = %v, want 12s", got)
	}
	if got := gotByID["a2b"]; got != 0 {
		t.Errorf("a2b duplicate turn duration = %v, want 0", got)
	}
	if got := gotByID["p3"]; got != 1500500*time.Microsecond {
		t.Errorf("p3 fractional duration = %v, want 1500.5ms", got)
	}
	for _, id := range []string{"a4", "a5", "a6"} {
		if got := gotByID[id]; got != 0 {
			t.Errorf("%s duration = %v, want 0", id, got)
		}
	}

	ins := computeSessionInsights(decoded, nil)
	if len(ins.TurnDurations) != 3 {
		t.Fatalf("expected 3 recorded turn durations, got %v", ins.TurnDurations)
	}
	if ins.MaxTurnDuration != 12*time.Second {
		t.Fatalf("expected MaxTurnDuration 12s, got %v", ins.MaxTurnDuration)
	}
	if got := formatInsightDuration(ins.AvgTurnDuration); got != "5.9s" {
		t.Fatalf("expected formatted AvgTurnDuration 5.9s, got %q (%v)", got, ins.AvgTurnDuration)
	}

	m := NewModel(context.Background(), Options{StateDir: t.TempDir()})
	m.threadID = "t1"
	m.messages = decoded
	m.openInsightsOverlay()
	view := ansi.Strip(m.View())
	for _, want := range []string{"avg 5.9s", "max 12.0s"} {
		if !strings.Contains(view, want) {
			t.Errorf("insights overlay missing %q:\n%s", want, view)
		}
	}
}

func TestLiveTurnCompletedDurationIntoInsights(t *testing.T) {
	m := NewModel(context.Background(), Options{StateDir: t.TempDir()})
	m.threadID = "t1"

	// Turn 1: host-recorded turn.durationMs on turn/completed (opencode/antigravity/claude contract).
	m.messages = append(m.messages, ChatMessage{ID: "u1", Role: "user", Text: "One"})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/started", Params: json.RawMessage(`{"threadId":"t1","turn":{"id":"turn-1"}}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"t1","itemId":"a1","delta":"First reply"}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/completed", Params: json.RawMessage(`{"threadId":"t1","turn":{"id":"turn-1","status":"completed","durationMs":4200}}`)})

	// Turn 2: invalid turn.durationMs falls back to top-level snake_case duration_ms; turn 1 stays untouched.
	m.messages = append(m.messages, ChatMessage{ID: "u2", Role: "user", Text: "Two"})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/started", Params: json.RawMessage(`{"threadId":"t1","turn":{"id":"turn-2"}}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"t1","itemId":"a2","delta":"Second reply"}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/completed", Params: json.RawMessage(`{"threadId":"t1","duration_ms":12000,"turn":{"id":"turn-2","status":"completed","durationMs":-10}}`)})

	var a1Dur, a2Dur time.Duration
	for _, msg := range m.messages {
		if msg.ID == "a1" {
			a1Dur = msg.Duration
		}
		if msg.ID == "a2" {
			a2Dur = msg.Duration
		}
	}
	if a1Dur != 4200*time.Millisecond {
		t.Fatalf("a1 live duration = %v, want 4.2s", a1Dur)
	}
	if a2Dur != 12*time.Second {
		t.Fatalf("a2 live duration = %v, want 12s", a2Dur)
	}

	ins := computeSessionInsights(m.messages, nil)
	if len(ins.TurnDurations) != 2 || ins.AvgTurnDuration != 8100*time.Millisecond || ins.MaxTurnDuration != 12*time.Second {
		t.Fatalf("unexpected live insights durations: list=%v avg=%v max=%v", ins.TurnDurations, ins.AvgTurnDuration, ins.MaxTurnDuration)
	}
	m.openInsightsOverlay()
	view := ansi.Strip(m.View())
	for _, want := range []string{"avg 8.1s", "max 12.0s"} {
		if !strings.Contains(view, want) {
			t.Errorf("live insights overlay missing %q:\n%s", want, view)
		}
	}

	// Turn 3: unreasonable host duration (>24h) is rejected; falls back to turnStartedAt elapsed.
	m.messages = append(m.messages, ChatMessage{ID: "u3", Role: "user", Text: "Three"})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/started", Params: json.RawMessage(`{"threadId":"t1","turn":{"id":"turn-3"},"elapsed_ms":2500}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"t1","itemId":"a3","delta":"Third reply"}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/completed", Params: json.RawMessage(`{"threadId":"t1","duration_ms":999999999,"turn":{"id":"turn-3","status":"completed"}}`)})
	var a3Dur time.Duration
	for _, msg := range m.messages {
		if msg.ID == "a3" {
			a3Dur = msg.Duration
		}
	}
	if a3Dur < 2500*time.Millisecond || a3Dur > time.Minute {
		t.Fatalf("a3 fallback duration = %v, want [2.5s, 1m]", a3Dur)
	}

	// Turn 4: unreasonable host duration with no turnStartedAt leaves Duration unset (0).
	m.messages = append(m.messages, ChatMessage{ID: "u4", Role: "user", Text: "Four"})
	m.handleHubEvent(supervisor.HubEvent{Event: "item/agentMessage/delta", Params: json.RawMessage(`{"threadId":"t1","itemId":"a4","delta":"Fourth reply"}`)})
	m.handleHubEvent(supervisor.HubEvent{Event: "turn/completed", Params: json.RawMessage(`{"threadId":"t1","turn":{"id":"turn-4","status":"completed","durationMs":999999999}}`)})
	for _, msg := range m.messages {
		if msg.ID == "a4" && msg.Duration != 0 {
			t.Fatalf("a4 unreasonable duration without start = %v, want 0", msg.Duration)
		}
	}
}

func TestCrossThreadJumpScrollsAfterOpenAndClearsOnError(t *testing.T) {
	m := NewModel(context.Background(), Options{StateDir: t.TempDir()})
	m.width = 100
	m.height = 24
	m.connected = true
	m.hub = newFakeHubTransport("inst-jump")
	m.threadID = "t-cur"
	m.sessions = []SessionItem{
		{ID: "t-cur", Agent: "codex", Title: "Current"},
		{ID: "t-other", Agent: "codex", Title: "Other"},
	}

	_ = m.jumpToThreadMessage("t-other", "m-target")
	if m.pendingJumpThreadID != "t-other" || m.pendingJumpMsgID != "m-target" {
		t.Fatalf("pending jump not recorded: thread=%q msg=%q", m.pendingJumpThreadID, m.pendingJumpMsgID)
	}

	// Build a long transcript where m-target sits near the top so jumping increases scrollOffset > 0.
	msgs := make([]ChatMessage, 0, 30)
	for i := 0; i < 30; i++ {
		id := fmt.Sprintf("m-%d", i)
		text := fmt.Sprintf("Message line %d with several words so transcript exceeds viewport height comfortably.", i)
		if i == 2 {
			id = "m-target"
			text = "Target search hit needle across threads"
		}
		role := "assistant"
		if i%2 == 0 {
			role = "user"
		}
		msgs = append(msgs, ChatMessage{ID: id, Role: role, Text: text})
	}
	m.applyOpenedThread(threadOpenedMsg{
		gen:      m.openGen,
		threadID: "t-other",
		agent:    "codex",
		messages: msgs,
	})
	if m.pendingJumpMsgID != "" || m.pendingJumpThreadID != "" {
		t.Fatalf("pending jump not cleared after applyOpenedThread: thread=%q msg=%q", m.pendingJumpThreadID, m.pendingJumpMsgID)
	}
	if m.scrollOffset == 0 {
		t.Fatalf("expected scrollOffset > 0 after cross-thread jump to early message, got 0")
	}

	// Manual beginThreadLoading clears any stale pending jump.
	_ = m.jumpToThreadMessage("t-cur", "m-stale")
	m.beginThreadLoading("codex", "t-other", "Other")
	if m.pendingJumpMsgID != "" || m.pendingJumpThreadID != "" {
		t.Fatalf("beginThreadLoading did not clear pending jump: thread=%q msg=%q", m.pendingJumpThreadID, m.pendingJumpMsgID)
	}

	// Escape cancel while loading clears pending jump.
	_ = m.jumpToThreadMessage("t-other", "m-esc")
	m.hasOpenedThread = true
	_, _ = m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.pendingJumpMsgID != "" || m.pendingJumpThreadID != "" {
		t.Fatalf("Escape cancel did not clear pending jump: thread=%q msg=%q", m.pendingJumpThreadID, m.pendingJumpMsgID)
	}

	// Disconnection clears pending jump.
	_ = m.jumpToThreadMessage("t-other", "m-disc")
	_, _ = m.Update(hubDisconnectedMsg{hostGen: m.hostGen})
	if m.pendingJumpMsgID != "" || m.pendingJumpThreadID != "" {
		t.Fatalf("hubDisconnectedMsg did not clear pending jump: thread=%q msg=%q", m.pendingJumpThreadID, m.pendingJumpMsgID)
	}

	// resetToHomeDiscardSession clears pending jump.
	m.connected = true
	_ = m.jumpToThreadMessage("t-other", "m-reset")
	_ = m.resetToHomeDiscardSession()
	if m.pendingJumpMsgID != "" || m.pendingJumpThreadID != "" {
		t.Fatalf("resetToHomeDiscardSession did not clear pending jump: thread=%q msg=%q", m.pendingJumpThreadID, m.pendingJumpMsgID)
	}
}

func TestBookmarkOverlayOptionsUsesCacheAndCapsRead(t *testing.T) {
	dir := t.TempDir()
	m := NewModel(context.Background(), Options{StateDir: dir})
	m.threadID = "t1"
	m.messages = []ChatMessage{{ID: "m1", Role: "assistant", Text: "Cached bookmark reply"}}
	if err := m.addBookmarkEntry(BookmarkEntry{ThreadID: "t1", MessageID: "m1", Role: "assistant", Snippet: "Cached bookmark reply", ThreadTitle: "One"}); err != nil {
		t.Fatalf("addBookmarkEntry: %v", err)
	}
	m.openBookmarksOverlay()
	opts := m.bookmarkOverlayOptions()
	if len(opts) != 1 || opts[0].Disabled {
		t.Fatalf("unexpected initial bookmark options: %+v", opts)
	}

	// Overwrite disk file with corrupt data; cached overlay render must keep returning the in-memory list with zero disk read,
	// and saving must refuse to overwrite corrupt data.
	path := m.bookmarksFilePath()
	corruptBytes := []byte("{corrupt")
	if err := os.WriteFile(path, corruptBytes, 0o600); err != nil {
		t.Fatalf("corrupt write: %v", err)
	}
	cached := m.bookmarkOverlayOptions()
	if len(cached) != 1 || cached[0].ID != opts[0].ID {
		t.Fatalf("expected bookmarkOverlayOptions to use in-memory cache, got %+v", cached)
	}
	if err := m.saveBookmarksForActiveHost([]BookmarkEntry{{ThreadID: "t2", MessageID: "m2", Snippet: "Must not overwrite"}}); err == nil {
		t.Fatal("expected saveBookmarksForActiveHost to fail on corrupt bookmarks.json")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != string(corruptBytes) {
		t.Fatalf("corrupt bookmarks.json was altered: got=%q err=%v", got, err)
	}

	// Oversized bookmarks.json (> 2 MiB) is rejected safely by readBookmarkStore and never overwritten.
	big := make([]byte, maxBookmarkFileBytes+10)
	for i := range big {
		big[i] = ' '
	}
	if err := os.WriteFile(path, big, 0o600); err != nil {
		t.Fatalf("oversized write: %v", err)
	}
	store, err := readBookmarkStore(path)
	if err == nil || len(store.Hosts) != 0 {
		t.Fatalf("expected oversized bookmarks file to return error and empty store, got err=%v hosts=%d", err, len(store.Hosts))
	}
	if err := m.saveBookmarksForActiveHost([]BookmarkEntry{{ThreadID: "t2", MessageID: "m2", Snippet: "Must not overwrite"}}); err == nil {
		t.Fatal("expected saveBookmarksForActiveHost to fail on oversized bookmarks.json")
	}
	if fi, err := os.Stat(path); err != nil || fi.Size() != int64(len(big)) {
		t.Fatalf("oversized bookmarks.json size changed: fi=%v err=%v", fi, err)
	}

	// Host-keyed bookmark cache isolates entries across hosts.
	isoDir := t.TempDir()
	hm := NewModel(context.Background(), Options{StateDir: isoDir})
	hm.activeHostID = "host-a"
	hm.activeHostName = "Host A"
	if err := hm.addBookmarkEntry(BookmarkEntry{ThreadID: "ta", MessageID: "ma", Snippet: "Alpha"}); err != nil {
		t.Fatalf("add host-a bookmark: %v", err)
	}
	hm.activeHostID = "host-b"
	hm.activeHostName = "Host B"
	if err := hm.addBookmarkEntry(BookmarkEntry{ThreadID: "tb", MessageID: "mb", Snippet: "Beta"}); err != nil {
		t.Fatalf("add host-b bookmark: %v", err)
	}
	hm.activeHostID = "host-a"
	hm.openBookmarksOverlay()
	aOpts := hm.bookmarkOverlayOptions()
	if len(aOpts) != 1 || aOpts[0].Subtitle != "Alpha" {
		t.Fatalf("expected host-a bookmark isolation, got %+v", aOpts)
	}
	hm.activeHostID = "host-b"
	hm.openBookmarksOverlay()
	bOpts := hm.bookmarkOverlayOptions()
	if len(bOpts) != 1 || bOpts[0].Subtitle != "Beta" {
		t.Fatalf("expected host-b bookmark isolation, got %+v", bOpts)
	}
}
