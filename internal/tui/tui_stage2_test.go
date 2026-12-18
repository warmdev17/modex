package tui

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/supervisor"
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

	// 3. Selecting O(1) anchor loads isolated jumpedMessages view without mutating live m.messages or historyCursor, and End returns in 0 RPCs.
	origLen := len(m.messages)
	origCursor := m.historyCursor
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
	if !m.jumpedActive || len(m.jumpedMessages) != 2 || m.jumpedMessages[0].ID != "u-anc" ||
		m.jumpedAnchor == nil || m.jumpedAnchor.Cursor != "cur-zero" || m.jumpedNextCursor != "cur-older" {
		t.Fatalf("unexpected isolated jumped view state: active=%v msgs=%+v anchor=%+v cursor=%q", m.jumpedActive, m.jumpedMessages, m.jumpedAnchor, m.jumpedNextCursor)
	}
	if len(m.messages) != origLen || m.historyCursor != origCursor || m.promptAnchor == nil || m.promptAnchor.Cursor != "cur-anchor-u0" {
		t.Fatalf("expected live m.messages/historyCursor/promptAnchor untouched during O(1) jump, msgs=%d cur=%q anchor=%+v", len(m.messages), m.historyCursor, m.promptAnchor)
	}
	if jumpedView := ansi.Strip(m.View()); !strings.Contains(jumpedView, "Viewing earlier prompt") || !strings.Contains(jumpedView, "Target anchored user prompt") {
		t.Fatalf("expected isolated jumped view banner and prompt in View(), got:\n%s", jumpedView)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEnd})
	if m.jumpedActive || len(readCursors) != 1 {
		t.Fatalf("expected End to exit jumped view in 0 RPCs, active=%v reads=%v", m.jumpedActive, readCursors)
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

func TestTUIStage2ReviewHardeningAndEdgeCases(t *testing.T) {
	// 1. OpenCode multi-user O(1) anchor jump targets exact anchor.ID + prompt_anchor backfill & /older preservation.
	fake := newFakeHubTransport("inst-hard")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/read":
			cur, _ := params["cursor"].(string)
			switch cur {
			case "":
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "p1",
					"prompt_anchor": map[string]any{
						"id":      "u-mid",
						"preview": "Middle target prompt",
						"cursor":  "p2-oc",
					},
					"messages": []map[string]any{
						{"id": "t0", "role": "command", "command": "echo page0", "status": "completed"},
					},
				})
			case "p1":
				// Intermediate page where host omitted prompt_anchor (e.g. scan timeout), still has non-empty next_cursor.
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "p2-oc",
					"messages": []map[string]any{
						{"id": "u-recent", "role": "user", "text": "Recent question"},
						{"id": "a-recent", "role": "assistant", "text": "Recent reply"},
					},
				})
			case "p2-oc":
				// Target OpenCode page contains multiple user prompts; anchor points specifically to the latest (u-mid).
				return json.Marshal(map[string]any{
					"active_turn": false,
					"next_cursor": "p3-pre",
					"messages": []map[string]any{
						{"id": "u-older", "role": "user", "text": strings.Repeat("Earlier filler line\n", 14) + "Older filler"},
						{"id": "u-mid", "role": "user", "text": "MIDDLE_ANCHOR_MARKER exact target"},
						{"id": "a-mid", "role": "assistant", "text": "Middle answer"},
					},
				})
			}
		case "checkpoints/list":
			return json.Marshal(map[string]any{
				"data":               []any{},
				"unsupported_reason": "worktree_cleaned",
			})
		}
		return json.RawMessage(`{"ok":true}`), nil
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex", StateDir: t.TempDir()})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 96, Height: 20})

	// Initial open backfills p1 and must preserve page 0's non-nil prompt_anchor (u-mid) even though p1 omitted it.
	opened := openThreadStage1(context.Background(), fake, AgentInfo{ID: "opencode", Ready: true}, "oc:multi", "/repo/modex", false, "", "", nil, nil, nil)
	m.Update(opened)
	if m.promptAnchor == nil || m.promptAnchor.ID != "u-mid" {
		t.Fatalf("expected initial backfill to preserve non-nil prompt_anchor u-mid, got %+v", m.promptAnchor)
	}

	// Open Ctrl+G, trigger anchor jump -> must land directly on u-mid ("MIDDLE_ANCHOR_MARKER"), NOT u-older!
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlG})
	var ancIdx = -1
	for i, opt := range m.activeOverlayOptions() {
		if strings.HasPrefix(opt.ID, "anchor:") {
			ancIdx = i
			if opt.PayloadText != "u-mid" {
				t.Fatalf("expected anchor PayloadText=u-mid, got %q", opt.PayloadText)
			}
		}
	}
	if ancIdx < 0 {
		t.Fatal("expected anchor item in OverlayPromptJump")
	}
	m.ovSelected = ancIdx
	_, ancCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	m.Update(ancCmd())
	viewJump := ansi.Strip(m.View())
	if !strings.Contains(viewJump, "MIDDLE_ANCHOR_MARKER") {
		t.Fatalf("expected viewport landed on target u-mid (MIDDLE_ANCHOR_MARKER), got:\n%s", viewJump)
	}

	// Idle Esc returns to live transcript (0 RPCs) cleanly; /older loading u-mid clears now-stale m.promptAnchor.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.jumpedActive {
		t.Fatal("expected idle Esc to return from jumped view to live")
	}
	m.Update(m.loadOlderHistoryCmd()())
	if m.promptAnchor != nil {
		t.Fatalf("expected stale prompt_anchor u-mid cleared once /older loaded it, got %+v", m.promptAnchor)
	}

	// 2. Checkpoints restore gen isolation (concurrent /checkpoints open mid-restore must NOT lock checkpointRestoring),
	// ConflictPath blocks restore, Esc cancels stale preview error, and /checkpoints works on active Orchestrator run.
	m.checkpointPreview = &CheckpointPreview{CheckpointID: "chk_conflict", ConflictPath: "dirty.go"}
	m.overlay = OverlayCheckpointPreview
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayCheckpointPreview || !strings.Contains(m.noticeText, "dirty.go") {
		t.Fatalf("expected ConflictPath to block restore cleanly, overlay=%v notice=%q", m.overlay, m.noticeText)
	}

	// Esc during preview loading bumps checkpointGen so stale preview failure is ignored.
	m.checkpointPreviewLoading = true
	oldPrevGen := m.checkpointGen
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.checkpointGen == oldPrevGen || m.overlay != OverlayCheckpoints {
		t.Fatalf("expected Preview Esc to bump checkpointGen and return to OverlayCheckpoints")
	}
	m.Update(checkpointPreviewLoadedMsg{gen: m.openGen, cpGen: oldPrevGen, threadID: m.threadID, err: errors.New("stale fail")})
	if strings.Contains(m.noticeText, "stale fail") {
		t.Fatal("expected stale preview error ignored after Esc")
	}

	// Start restore (sets checkpointRestoring + bumps checkpointRestoreGen), then open /checkpoints mid-flight (bumps checkpointGen).
	m.confirmAction = &PendingConfirmAction{Kind: "checkpoint_restore", ThreadID: m.threadID, Workspace: m.workspace, Target: "chk_1"}
	m.overlay = OverlayConfirmAction
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if !m.checkpointRestoring {
		t.Fatal("expected checkpointRestoring=true")
	}
	restGen := m.checkpointRestoreGen
	m.openCheckpointsOverlay() // bumps m.checkpointGen, NOT m.checkpointRestoreGen
	m.Update(checkpointRestoredMsg{gen: m.openGen, cpGen: restGen, threadID: m.threadID, restoredID: "chk_1", undoID: "chk_undo"})
	if m.checkpointRestoring || m.lastUndoCheckpointID != "chk_undo" {
		t.Fatalf("expected concurrent checkpointGen bump NOT to strand checkpointRestoring, restoring=%v undo=%q", m.checkpointRestoring, m.lastUndoCheckpointID)
	}

	// Active Orchestrator run supports /checkpoints using "orch:<runID>" target and surfaces worktree_cleaned.
	m.orchRuns = []OrchRunSummary{{ID: "run-42", Title: "Orch CP", Workspace: "/repo/modex"}}
	m.openOrchRun("run-42")
	if m.searchActive || m.lastUndoCheckpointID != "" || m.jumpedActive {
		t.Fatal("expected openOrchRun to clear transient chat state")
	}
	orchCPCmd := submitComposerLine(m, "/checkpoints")
	if m.overlay != OverlayCheckpoints || orchCPCmd == nil {
		t.Fatalf("expected /checkpoints allowed on active Orchestrator run, overlay=%v", m.overlay)
	}
	m.Update(orchCPCmd())
	oOpts := m.activeOverlayOptions()
	if len(oOpts) == 0 || !oOpts[0].Disabled || !strings.Contains(oOpts[0].Title, "worktree was cleaned up") {
		t.Fatalf("expected worktree_cleaned option on Orchestrator run checkpoints, got %+v", oOpts)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})

	// 3. Decisions > searchActive precedence, search refresh on Vibe/Tech toggle + resize, and live-row scroll accuracy.
	m.Update(applyOpenedThreadMsgForTest(m, "cx:s-live", "/repo/modex", []ChatMessage{
		{ID: "u1", Role: "user", Text: "Prompt above"},
		{ID: "a1", Role: "assistant", Text: "FoundTarget line", Tools: []ToolEvent{{ID: "tl-1", Kind: "command", Title: "$ FoundTarget tool", Status: "completed"}}},
	}))
	m.detail = DetailVibe
	m.openSearch("FoundTarget")
	if len(m.searchMatches) != 1 {
		t.Fatalf("expected 1 FoundTarget match in Vibe mode, got %d", len(m.searchMatches))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlD}) // Tech mode
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO}) // Expand latest tool step revealing "$ FoundTarget tool"
	_ = m.View()
	if len(m.searchMatches) != 2 {
		t.Fatalf("expected searchMatches refreshed after Ctrl+D/Ctrl+O expand, got %d", len(m.searchMatches))
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO}) // Collapse step back -> back to 1 match
	_ = m.View()
	if len(m.searchMatches) != 1 {
		t.Fatalf("expected searchMatches refreshed after collapsing tool step, got %d", len(m.searchMatches))
	}
	// Resize narrow -> View() recomputes wrapped lines & keeps searchMatches valid.
	m.Update(tea.WindowSizeMsg{Width: 44, Height: 18})
	_ = m.View()
	for _, li := range m.searchMatches {
		if li < 0 || li >= len(m.txCache.allLines) {
			t.Fatalf("out-of-range searchMatch %d after resize (allLines=%d)", li, len(m.txCache.allLines))
		}
	}
	// When a decision arrives while searchActive, handleDecisionKey takes priority over search keys.
	m.decisions = []DecisionItem{{ID: "dec-1", ThreadID: m.threadID, Reason: "Approve?"}}
	m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{'x'}})
	if strings.HasSuffix(m.searchQuery, "x") {
		t.Fatal("expected decision handler to intercept keys ahead of search bar when decision banner is active")
	}
	m.decisions = nil

	// 4. Filtered /sessions Ctrl+R -> Esc preserves ovFilter + ovSelected; Delete deletes; non-active remote event closes modal; local delete avoids "another client" notice; UTF-8 rename <= 200 bytes.
	m.sessions = []SessionItem{
		{ID: "cx:a", Agent: "codex", Title: "Alpha Chat", Workspace: "/repo/modex", UpdatedAt: 300},
		{ID: "cx:b1", Agent: "codex", Title: "Beta One", Workspace: "/repo/modex", UpdatedAt: 200},
		{ID: "cx:b2", Agent: "codex", Title: "Beta Two", Workspace: "/repo/modex", UpdatedAt: 100},
	}
	submitComposerLine(m, "/sessions")
	m.ovFilter = "beta"
	m.ovSelected = 1 // cx:b2 in filtered view
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	if m.overlay != OverlayRenameSession || m.renameTargetID != "cx:b2" || m.ovFilter != "beta" {
		t.Fatalf("expected Ctrl+R on filtered cx:b2 to keep filter, overlay=%v target=%q filter=%q", m.overlay, m.renameTargetID, m.ovFilter)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlaySessionPicker || m.ovFilter != "beta" || m.ovSelected != 1 {
		t.Fatalf("expected Esc on rename to restore filtered picker + index 1, overlay=%v filter=%q sel=%d", m.overlay, m.ovFilter, m.ovSelected)
	}

	// Non-active remote threads/updated(deleted) closes open rename modal for cx:b1.
	m.ovSelected = 0 // cx:b1
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlR})
	m.handleHubEvent(supervisor.HubEvent{Event: "threads/updated", Params: json.RawMessage(`{"action":"deleted","thread_id":"cx:b1"}`)})
	if m.overlay != OverlayNone {
		t.Fatalf("expected remote delete of non-active cx:b1 to close its OverlayRenameSession, got %v", m.overlay)
	}

	// Delete key in OverlaySessionPicker opens confirm; local active delete suppresses "from another client" notice.
	m.threadID = "cx:b2"
	m.ovFilter = ""
	submitComposerLine(m, "/sessions")
	// Select cx:b2 (after run-42? clear orchRuns so index is predictable).
	m.orchRuns = nil
	m.ovSelected = 1 // cx:b2
	m.Update(tea.KeyMsg{Type: tea.KeyDelete})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.ThreadID != "cx:b2" {
		t.Fatalf("expected Delete key on cx:b2 to open session_delete confirm, overlay=%v confirm=%+v", m.overlay, m.confirmAction)
	}
	m.deleteSessionCmd("cx:b2", "/repo/modex") // marks localDeletingThreads["cx:b2"]
	m.handleHubEvent(supervisor.HubEvent{Event: "threads/updated", Params: json.RawMessage(`{"action":"deleted","thread_id":"cx:b2"}`)})
	if strings.Contains(m.noticeText, "another client") || m.threadID != "" {
		t.Fatalf("expected local delete event to suppress 'another client' notice and reset home, threadID=%q notice=%q", m.threadID, m.noticeText)
	}

	// UTF-8 multi-byte Vietnamese rename stays <= 200 bytes.
	longVN := strings.Repeat("TiếngViệt ", 40) // > 400 bytes, < 400 runes
	m.threadID = "cx:a"
	m.renameTargetID = "cx:a"
	m.renameTargetWS = "/repo/modex"
	m.renameInput = longVN
	m.overlay = OverlayRenameSession
	_, capMsgCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if capMsgCmd == nil {
		t.Fatal("expected Enter on long UTF-8 rename to emit sessionActionMsg")
	}
	msg := capMsgCmd().(sessionActionMsg)
	if len(msg.newTitle) > 200 || msg.newTitle == "" {
		t.Fatalf("expected truncated UTF-8 rename <= 200 bytes, got %d bytes", len(msg.newTitle))
	}
}

func applyOpenedThreadMsgForTest(m *Model, tid, ws string, msgs []ChatMessage) threadOpenedMsg {
	m.openGen++
	return threadOpenedMsg{
		gen:       m.openGen,
		threadID:  tid,
		agent:     "codex",
		workspace: ws,
		mode:      "default",
		readOK:    true,
		messages:  msgs,
	}
}
