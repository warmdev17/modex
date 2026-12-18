package tui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestTUICheckpointsListPreviewRestoreAndUndo(t *testing.T) {
	fake := newFakeHubTransport("inst-cp")
	defer fake.Close()

	var previewCalls []string
	var restoreCalls []string
	var busyMode bool

	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "checkpoints/list":
			return json.Marshal(map[string]any{
				"current_checkpoint_id": "chk_2",
				"data": []map[string]any{
					{"id": "chk_2", "kind": "before_turn", "summary": "Before step 2", "created_at": "2026-12-18T10:02:00Z"},
					{"id": "chk_1", "kind": "after_turn", "summary": "After step 1", "skipped_large_files": 2, "created_at": "2026-12-18T10:00:00Z"},
				},
			})
		case "checkpoints/preview":
			cpID, _ := params["checkpoint_id"].(string)
			previewCalls = append(previewCalls, cpID)
			return json.Marshal(map[string]any{
				"checkpoint_id":  cpID,
				"files_added":    1,
				"files_modified": 2,
				"files_deleted":  1,
				"busy":           busyMode,
				"busy_reason":    map[bool]string{true: "Wait for active turn to finish"}[busyMode],
				"paths": []map[string]any{
					{"path": "new.go", "status": "added"},
					{"path": "mod.go", "status": "modified"},
					{"path": "old.go", "status": "deleted"},
				},
			})
		case "checkpoints/restore":
			cpID, _ := params["checkpoint_id"].(string)
			restoreCalls = append(restoreCalls, cpID)
			return json.Marshal(map[string]any{
				"restored_id":        cpID,
				"undo_checkpoint_id": "chk_safety_pre",
				"files_added":        1,
				"files_modified":     2,
				"files_deleted":      1,
			})
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.cfg.TransparentPrompt = true
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 34})

	// 1. /checkpoints on Home surfaces friendly prompt without RPC.
	submitComposerLine(m, "/checkpoints")
	if m.overlay != OverlayNone || !strings.Contains(m.toast, "Open a conversation") {
		t.Fatalf("expected /checkpoints on Home to toast guidance, overlay=%v toast=%q", m.overlay, m.toast)
	}

	// 2. Open conversation -> /checkpoints starts loading skeleton (transparent zero 48; codes).
	m.threadID = "cx:cp-1"
	m.agentID = "codex"
	m.workspace = "/repo/modex"
	m.openGen = 5
	cmd := submitComposerLine(m, "/checkpoints")
	if m.overlay != OverlayCheckpoints || !m.checkpointsLoading || len(m.activeOverlayOptions()) != 0 {
		t.Fatalf("expected OverlayCheckpoints skeleton state, overlay=%v loading=%v opts=%d", m.overlay, m.checkpointsLoading, len(m.activeOverlayOptions()))
	}
	skelView := m.View()
	if strings.Contains(skelView, "48;") {
		t.Fatalf("expected transparent checkpoint picker skeleton without 48; fill, got %q", skelView)
	}

	// Deliver list response.
	m.Update(cmd())
	if m.checkpointsLoading || len(m.checkpoints) != 2 || m.currentCheckpointID != "chk_2" {
		t.Fatalf("unexpected loaded checkpoints state: loading=%v count=%d cur=%q", m.checkpointsLoading, len(m.checkpoints), m.currentCheckpointID)
	}
	opts := m.activeOverlayOptions()
	if opts[0].Badge != "current" || !strings.Contains(opts[1].Subtitle, "skipped 2 large") {
		t.Fatalf("unexpected checkpoint options formatting: %+v", opts)
	}

	// 3. Stale checkpointGen / openGen response must be dropped cleanly.
	m.Update(checkpointsLoadedMsg{gen: m.openGen - 1, cpGen: m.checkpointGen, threadID: m.threadID, items: nil})
	if len(m.checkpoints) != 2 {
		t.Fatalf("stale openGen overwrote checkpoints: %+v", m.checkpoints)
	}

	// 4. Busy preview blocks Enter confirm; Esc returns to OverlayCheckpoints cleanly.
	busyMode = true
	m.ovSelected = 1 // chk_1
	_, prevCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayCheckpointPreview || !m.checkpointPreviewLoading || prevCmd == nil {
		t.Fatalf("expected Enter on checkpoint to open OverlayCheckpointPreview, overlay=%v loading=%v", m.overlay, m.checkpointPreviewLoading)
	}
	m.Update(prevCmd())
	if m.checkpointPreview == nil || !m.checkpointPreview.Busy {
		t.Fatalf("expected busy preview loaded, got %+v", m.checkpointPreview)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayCheckpointPreview || !strings.Contains(m.noticeText, "Wait for active turn") {
		t.Fatalf("expected Enter on busy preview to stay on preview and show block notice, overlay=%v notice=%q", m.overlay, m.noticeText)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayCheckpoints {
		t.Fatalf("expected Esc on preview to return to OverlayCheckpoints, got %v", m.overlay)
	}

	// 5. Ready preview renders diff cleanly (transparent zero 48;) -> Enter confirm -> restore -> records undoID.
	busyMode = false
	_, prevCmd2 := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(prevCmd2())
	previewRender := m.View()
	plainPreview := ansi.Strip(previewRender)
	if !strings.Contains(plainPreview, "+1 added · ~2 modified · -1 deleted") || !strings.Contains(plainPreview, "mod.go") {
		t.Fatalf("expected diff counts and paths in preview render, got:\n%s", plainPreview)
	}
	if strings.Contains(previewRender, "48;") {
		t.Fatalf("expected transparent checkpoint preview modal without 48; codes, got %q", previewRender)
	}

	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "checkpoint_restore" {
		t.Fatalf("expected checkpoint_restore confirm overlay, got %v (%+v)", m.overlay, m.confirmAction)
	}
	_, restCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if restCmd == nil || !m.checkpointRestoring {
		t.Fatalf("expected confirm Enter to dispatch restore command")
	}
	m.Update(restCmd())
	if m.checkpointRestoring || m.lastUndoCheckpointID != "chk_safety_pre" || !strings.Contains(m.toast, "/checkpoints undo") {
		t.Fatalf("unexpected post-restore state: restoring=%v undo=%q toast=%q", m.checkpointRestoring, m.lastUndoCheckpointID, m.toast)
	}
	if len(restoreCalls) != 1 || restoreCalls[0] != "chk_1" {
		t.Fatalf("expected restore called with chk_1, got %v", restoreCalls)
	}

	// 6. /checkpoints undo opens preview directly for chk_safety_pre.
	undoCmd := submitComposerLine(m, "/checkpoints undo")
	if m.overlay != OverlayCheckpointPreview || undoCmd == nil {
		t.Fatalf("expected /checkpoints undo to open preview modal, overlay=%v", m.overlay)
	}
	m.Update(undoCmd())
	if previewCalls[len(previewCalls)-1] != "chk_safety_pre" {
		t.Fatalf("expected last preview for chk_safety_pre, got %v", previewCalls)
	}

	// 7. Unsupported reason from host renders disabled guidance cleanly.
	m.Update(checkpointsLoadedMsg{gen: m.openGen, cpGen: m.checkpointGen, threadID: m.threadID, unsupported: "standalone_workspace"})
	m.overlay = OverlayCheckpoints
	uOpts := m.activeOverlayOptions()
	if len(uOpts) == 0 || !uOpts[0].Disabled || !strings.Contains(uOpts[0].Title, "standalone workspace") {
		t.Fatalf("expected disabled standalone workspace message, got %+v", uOpts)
	}
}

func TestTUITranscriptSearchCtrlFAndPromptJump(t *testing.T) {
	fake := newFakeHubTransport("inst-search")
	defer fake.Close()

	var readCursors []string
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		if method == "threads/read" {
			cur, _ := params["cursor"].(string)
			readCursors = append(readCursors, cur)
			if cur == "cur-anchor-u0" {
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "cur-older",
					"prompt_anchor": map[string]any{
						"id":      "u0-earlier",
						"preview": "Earlier zero prompt",
						"cursor":  "cur-zero",
					},
					"messages": []map[string]any{
						{"id": "u-anc", "role": "user", "text": "Target anchored user prompt"},
						{"id": "a-anc", "role": "assistant", "text": "Anchored assistant reply"},
					},
				})
			}
		}
		return json.RawMessage(`{"ok":true}`), nil
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.cfg.TransparentPrompt = true
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 22})

	m.threadID = "agy:s-1"
	m.agentID = "antigravity"
	m.workspace = "/repo/modex"
	m.historyCursor = "cur-page-2"
	m.promptAnchor = &PromptAnchor{ID: "u-anc", Preview: "Target anchored user prompt", Cursor: "cur-anchor-u0"}

	// Build enough transcript lines so scrolling differences are unmistakable.
	m.messages = []ChatMessage{
		{ID: "u1", Role: "user", Text: "First prompt mentioning Alpha keyword"},
		{ID: "a1", Role: "assistant", Text: "Line 1\nLine 2\nLine 3\nLine 4\nLine 5\nLine 6\nLine 7\nLine 8\nLine 9\nLine 10"},
		{ID: "u2", Role: "user", Text: "Second prompt without keyword"},
		{ID: "a2", Role: "assistant", Text: "Line 11\nLine 12\nLine 13\nALPHA bottom match\nLine 15\nLine 16"},
	}

	// 1. Ctrl+F opens transparent search bar, live query matches case-insensitively and steps with Enter/Up.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	if !m.searchActive {
		t.Fatal("expected Ctrl+F to open search bar")
	}
	for _, r := range "alpha" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	if len(m.searchMatches) != 2 || m.searchMatchIdx != 1 {
		t.Fatalf("expected 2 matches for 'alpha' defaulting to latest index 1, got count=%d idx=%d", len(m.searchMatches), m.searchMatchIdx)
	}
	searchView := m.View()
	if strings.Contains(searchView, "48;") {
		t.Fatalf("expected transparent search bar + highlight without 48; codes, got %q", searchView)
	}
	plainSearch := ansi.Strip(searchView)
	if !strings.Contains(plainSearch, "Find: alpha") || !strings.Contains(plainSearch, "2/2") || !strings.Contains(plainSearch, "▎") {
		t.Fatalf("expected search bar with 2/2 and active marker ▎, got:\n%s", plainSearch)
	}

	bottomMatchScroll := m.scrollOffset
	m.Update(tea.KeyMsg{Type: tea.KeyUp}) // step to earlier match 1/2
	if m.searchMatchIdx != 0 || m.scrollOffset <= bottomMatchScroll {
		t.Fatalf("expected Up to jump to match 0 scrolling upward, idx=%d scroll=%d (was %d)", m.searchMatchIdx, m.scrollOffset, bottomMatchScroll)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyDown}) // wrap back to match 2/2
	if m.searchMatchIdx != 1 {
		t.Fatalf("expected Down to return to match idx 1, got %d", m.searchMatchIdx)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.searchActive || m.searchQuery != "" || len(m.searchMatches) != 0 {
		t.Fatalf("expected Esc to close and clear search state")
	}

	// /find pre-populates query immediately.
	submitComposerLine(m, "/find Alpha")
	if !m.searchActive || len(m.searchMatches) != 2 {
		t.Fatalf("expected /find Alpha to activate search with 2 matches, active=%v count=%d", m.searchActive, len(m.searchMatches))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// 2. Ctrl+G opens OverlayPromptJump listing loaded prompts newest-first + O(1) prompt_anchor.
	m.scrollOffset = 0
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.overlay != OverlayPromptJump {
		t.Fatalf("expected Ctrl+G to open OverlayPromptJump, got %v", m.overlay)
	}
	jumpOpts := m.activeOverlayOptions()
	if len(jumpOpts) != 3 || jumpOpts[0].ID != "prompt:2" || jumpOpts[1].ID != "prompt:0" || jumpOpts[2].ID != "anchor:cur-anchor-u0" {
		t.Fatalf("unexpected OverlayPromptJump options: %+v", jumpOpts)
	}
	// Select loaded prompt:0 (Down -> Enter).
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayNone || m.scrollOffset == 0 {
		t.Fatalf("expected jump to prompt:0 to scroll upward and close overlay, overlay=%v scroll=%d", m.overlay, m.scrollOffset)
	}

	// 3. Selecting O(1) anchor triggers threads/read(cur-anchor-u0), prepends u-anc, and jumps to u-anc.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	m.ovSelected = 2 // anchor:cur-anchor-u0
	_, anchorCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.jumpingPrompt || anchorCmd == nil {
		t.Fatalf("expected selecting O(1) anchor to dispatch jumpPromptAnchorCmd")
	}
	m.Update(anchorCmd())
	if m.jumpingPrompt || len(readCursors) != 1 || readCursors[0] != "cur-anchor-u0" {
		t.Fatalf("expected anchor cursor cur-anchor-u0 fetched cleanly, jumping=%v cursors=%v", m.jumpingPrompt, readCursors)
	}
	if m.messages[0].ID != "u-anc" || m.promptAnchor == nil || m.promptAnchor.Cursor != "cur-zero" || m.historyCursor != "cur-older" {
		t.Fatalf("unexpected prepended anchor state: first=%+v anchor=%+v cursor=%q", m.messages[0], m.promptAnchor, m.historyCursor)
	}

	// 4. Custom bindings via isKeyBoundElsewhere override Ctrl+F and Ctrl+G.
	m.cfg.Keybindings.ToggleSidebar = "ctrl+f"
	m.cfg.Keybindings.CopyLast = "ctrl+g"
	wasSide := m.sidebarOpen
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlF})
	if m.searchActive || m.sidebarOpen == wasSide {
		t.Fatalf("expected rebound ctrl+f to toggle sidebar instead of opening search, searchActive=%v sidebar=%v", m.searchActive, m.sidebarOpen)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	if m.overlay == OverlayPromptJump {
		t.Fatal("expected rebound ctrl+g to run copy_last instead of OverlayPromptJump")
	}
}

func TestTUISessionsRenameAndDeleteModalAndSlash(t *testing.T) {
	stateDir := t.TempDir()
	fake := newFakeHubTransport("inst-sess")
	defer fake.Close()

	var renameCalls []map[string]any
	var deleteCalls []map[string]any
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/rename":
			renameCalls = append(renameCalls, params)
			return json.RawMessage(`{"ok":true}`), nil
		case "threads/delete":
			deleteCalls = append(deleteCalls, params)
			return json.RawMessage(`{"ok":true}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: stateDir})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.bootstrapLoaded = true
	m.cfg.TransparentPrompt = true
	m.Update(tea.WindowSizeMsg{Width: 110, Height: 34})
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.orchRuns = []OrchRunSummary{{ID: "run-1", Title: "Pipeline", Status: "completed", Workspace: "/repo/modex"}}
	m.sessions = []SessionItem{
		{ID: "cx:s1", Agent: "codex", Title: "Old Title", Workspace: "/repo/modex", UpdatedAt: 200},
		{ID: "cx:s2", Agent: "codex", Title: "Keep Me", Workspace: "/repo/modex", UpdatedAt: 100},
	}
	m.threadID = "cx:s1"
	m.agentID = "codex"
	m.workspace = cleanWorkspaceKey("/repo/modex")
	if err := saveLastSession(stateDir, tuiLastSessionEntry{
		Kind:      "thread",
		ThreadID:  "cx:s1",
		Agent:     "codex",
		Workspace: cleanWorkspaceKey("/repo/modex"),
		Title:     "Old Title",
	}); err != nil {
		t.Fatalf("saveLastSession: %v", err)
	}

	// 1. Open /sessions, verify orchestrator row cannot be renamed/deleted with Ctrl+R/Ctrl+X.
	submitComposerLine(m, "/sessions")
	if m.overlay != OverlaySessionPicker {
		t.Fatalf("expected OverlaySessionPicker, got %v", m.overlay)
	}
	m.ovSelected = 0 // __orch__:run-1
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if m.overlay != OverlaySessionPicker || !strings.Contains(m.toast, "Only chat conversations") {
		t.Fatalf("expected orch rename blocked cleanly, overlay=%v toast=%q", m.overlay, m.toast)
	}

	// 2. Move to cx:s1, press Ctrl+R -> transparent OverlayRenameSession -> Esc returns to picker.
	m.ovSelected = 1 // cx:s1
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if m.overlay != OverlayRenameSession || m.renameInput != "Old Title" {
		t.Fatalf("expected OverlayRenameSession prefilled with Old Title, overlay=%v input=%q", m.overlay, m.renameInput)
	}
	renameRender := m.View()
	if strings.Contains(renameRender, "48;") {
		t.Fatalf("expected transparent rename modal without 48; fill, got %q", renameRender)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlaySessionPicker {
		t.Fatalf("expected Esc on rename modal opened from /sessions to return to OverlaySessionPicker, got %v", m.overlay)
	}

	// Re-open with Ctrl+R, clear via Ctrl+U, type new title, press Enter -> calls threads/rename & updates title.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	for _, r := range "New Title" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	_, rnCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if rnCmd == nil || m.overlay != OverlaySessionPicker {
		t.Fatalf("expected Enter to dispatch rename and return to OverlaySessionPicker, overlay=%v", m.overlay)
	}
	m.Update(rnCmd())
	if len(renameCalls) != 1 || renameCalls[0]["thread_id"] != "cx:s1" || renameCalls[0]["name"] != "New Title" {
		t.Fatalf("unexpected threads/rename RPC payload: %+v", renameCalls)
	}
	if m.sessions[0].Title != "New Title" {
		t.Fatalf("expected m.sessions[0] renamed to New Title, got %q", m.sessions[0].Title)
	}

	// 3. Ctrl+X on cx:s1 -> OverlayConfirmAction -> Enter deletes session, prunes sessions & disk cache, and resets active thread to Home.
	m.ovSelected = 1 // cx:s1
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "session_delete" {
		t.Fatalf("expected session_delete confirm modal, overlay=%v confirm=%+v", m.overlay, m.confirmAction)
	}
	_, delCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if delCmd == nil {
		t.Fatal("expected confirm delete to dispatch deleteSessionCmd")
	}
	for _, msg := range runTeaBatchAndCollect(delCmd) {
		m.Update(msg)
	}
	if len(deleteCalls) != 1 || deleteCalls[0]["thread_id"] != "cx:s1" || deleteCalls[0]["confirm"] != true {
		t.Fatalf("unexpected threads/delete RPC payload: %+v", deleteCalls)
	}
	if m.threadID != "" || len(m.sessions) != 1 || m.sessions[0].ID != "cx:s2" {
		t.Fatalf("expected active cx:s1 reset to Home and pruned, threadID=%q sessions=%+v", m.threadID, m.sessions)
	}
	if diskLast := loadLastSession(filepath.Clean(stateDir), "/repo/modex"); diskLast != nil && diskLast.ThreadID == "cx:s1" {
		t.Fatalf("expected deleted cx:s1 purged from tui-last-session.json, got %+v", diskLast)
	}

	// 4. Inline /rename and /delete slash commands on remaining active thread cx:s2.
	m.threadID = "cx:s2"
	m.workspace = cleanWorkspaceKey("/repo/modex")
	inlineCmd := submitComposerLine(m, "/rename   Inline   Renamed  ")
	if inlineCmd == nil {
		t.Fatal("expected inline /rename command to dispatch RPC")
	}
	m.Update(inlineCmd())
	if m.sessions[0].Title != "Inline Renamed" {
		t.Fatalf("expected cx:s2 renamed inline to 'Inline Renamed', got %q", m.sessions[0].Title)
	}
	submitComposerLine(m, "/delete")
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "session_delete" || m.confirmAction.ThreadID != "cx:s2" {
		t.Fatalf("expected /delete to open session_delete confirm for cx:s2, got overlay=%v confirm=%+v", m.overlay, m.confirmAction)
	}
}
