package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/supervisor"
)

func testActivityMsg(id, turnID, action, status string, live bool, targets ...historyActivityTarget) historyWireMsg {
	return historyWireMsg{
		ID:     id,
		Role:   "agent_activity",
		TurnID: turnID,
		Status: status,
		ActivityItem: struct {
			Query          string                 `json:"query"`
			Action         json.RawMessage        `json:"action"`
			CommandActions []historyCommandAction `json:"commandActions"`
			Changes        []struct {
				Path string `json:"path"`
			} `json:"changes"`
			Targets []historyActivityTarget `json:"targets"`
			Live    bool                    `json:"live"`
		}{
			Action:  json.RawMessage(`"` + action + `"`),
			Live:    live,
			Targets: targets,
		},
	}
}

func TestSubagentsSummaryFilteredFromInlineAndCapturedInTimeline(t *testing.T) {
	items := []historyWireMsg{
		{ID: "u1", Role: "user", Text: "run many subagents"},
		testActivityMsg("sub-live:summary:running", "turn-1", "started", "", true, historyActivityTarget{ID: "sub-live", Label: "Live Reviewer", Status: "running"}),
		testActivityMsg("sub-old:summary:completed", "", "completed", "", false, historyActivityTarget{ID: "sub-old", Label: "Old Helper", Status: "completed"}),
		testActivityMsg("sub-stale:summary:running", "", "started", "", false, historyActivityTarget{ID: "sub-stale", Label: "Stale Agent", Status: "in_progress"}),
		testActivityMsg("sub-alias:summary:started", "", "started", "", false, historyActivityTarget{ID: "sub-alias", Label: "Alias Agent", Status: "Started"}),
		{ID: "a1", Role: "assistant", Text: "done"},
	}

	decoded := decodeHistoryMessages(items)
	if len(decoded) != 2 {
		t.Fatalf("expected only user + assistant without :summary: ghost block, got %d: %+v", len(decoded), decoded)
	}
	for _, cm := range decoded {
		if len(cm.Tools) != 0 {
			t.Fatalf("expected zero inline tools from :summary: entries, got %+v", cm.Tools)
		}
	}

	timeline := extractSubagentsFromHistory(items, "", true)
	if len(timeline) != 4 {
		t.Fatalf("expected 4 subagents captured from history, got %+v", timeline)
	}
	if timeline[0].Status != "running" || !timeline[0].Live {
		t.Fatalf("expected live summary subagent to stay running, got %+v", timeline[0])
	}
	if timeline[1].Status != "completed" {
		t.Fatalf("expected completed summary subagent, got %+v", timeline[1])
	}
	if timeline[2].Status != "unknown" || timeline[3].Status != "unknown" {
		t.Fatalf("expected stale non-live alias active statuses downgraded to unknown, got %+v", timeline)
	}

	if got := normalizeAgentActivityID("agy-sub:42:summary:completed", nil); got != "agy-sub:42" {
		t.Fatalf("expected :summary:completed stripped, got %q", got)
	}
	if got := normalizeAgentActivityID("oc-sub:7:summary:activity", nil); got != "oc-sub:7" {
		t.Fatalf("expected :summary:activity stripped, got %q", got)
	}

	// Target error must override aggregate item.status="completed".
	if got := agentActivityStatus("completed", json.RawMessage(`"completed"`), []historyActivityTarget{{ID: "x", Status: "errored"}}); got != "failed" {
		t.Fatalf("expected target errored to override aggregate completed, got %q", got)
	}

	// mergeOlderSubagents backfills placeholder label, action, openable, and unknown status.
	merged := mergeOlderSubagents(
		[]SubagentItem{{ID: "sub-x", Label: "Real Reviewer", HasLabel: true, Status: "completed", Action: "completed", Openable: true}},
		[]SubagentItem{{ID: "sub-x", Label: "Agent sub-x", HasLabel: false, Status: "unknown"}},
	)
	if len(merged) != 1 || merged[0].Label != "Real Reviewer" || !merged[0].HasLabel || merged[0].Status != "completed" || !merged[0].Openable || merged[0].Action != "completed" {
		t.Fatalf("expected older metadata backfilled onto placeholder entry, got %+v", merged)
	}
}

func TestPartitionSubagentsAndInlineFolding(t *testing.T) {
	var list []SubagentItem
	for i := 1; i <= 8; i++ {
		list = append(list, SubagentItem{ID: fmt.Sprintf("d%d", i), Label: fmt.Sprintf("Done %d", i), Status: "completed"})
	}
	list = append(list, SubagentItem{ID: "r1", Label: "Run 1", Status: "running", Live: true})

	pAll := partitionSubagents(list, SubagentFilterAll, false, defaultVisibleFinishedSubagents)
	if pAll.totalCount != 9 || pAll.runningCount != 1 || pAll.doneCount != 8 || pAll.hiddenCount != 3 || pAll.canCollapse {
		t.Fatalf("unexpected all collapsed partition: %+v", pAll)
	}
	if pAll.visible[0].ID != "r1" || pAll.visible[1].ID != "d8" || len(pAll.visible) != 6 {
		t.Fatalf("expected running pinned first + latest 5 completed, got %+v", pAll.visible)
	}

	pExpanded := partitionSubagents(list, SubagentFilterAll, true, defaultVisibleFinishedSubagents)
	if len(pExpanded.visible) != 9 || pExpanded.hiddenCount != 0 || !pExpanded.canCollapse {
		t.Fatalf("unexpected expanded partition: %+v", pExpanded)
	}

	// Inline Tech expanded mode folds >5 completed agent tools, keeping running/failed + 5 newest completed.
	tools := []ToolEvent{
		{ID: "cmd-1", Kind: "command", Title: "go test", Status: "completed"},
		{ID: "ag-1", Kind: "agent", Title: "completed: Old 1", Status: "completed"},
		{ID: "ag-2", Kind: "agent", Title: "completed: Old 2", Status: "completed"},
		{ID: "ag-3", Kind: "agent", Title: "completed: Recent 3", Status: "completed"},
		{ID: "ag-4", Kind: "agent", Title: "completed: Recent 4", Status: "completed"},
		{ID: "ag-fail", Kind: "agent", Title: "errored: Broken", Status: "failed"},
		{ID: "ag-5", Kind: "agent", Title: "completed: Recent 5", Status: "completed"},
		{ID: "ag-6", Kind: "agent", Title: "completed: Recent 6", Status: "completed"},
		{ID: "ag-7", Kind: "agent", Title: "completed: Recent 7", Status: "completed"},
		{ID: "ag-run", Kind: "agent", Title: "started: Active", Status: "running"},
	}
	cm := ChatMessage{ID: "a-fold", Role: "assistant", Text: "Summary", Tools: tools}
	pal := defaultTUIPalette()
	lines, _, _, _, _ := renderMessageLinesWithPalette(cm, 120, pal.activeAccent(false), DetailTech, true, false, nil, pal, false, false)
	joined := ansi.Strip(strings.Join(lines, "\n"))
	if !strings.Contains(joined, "+2 older completed agents hidden (/agents to view all)") {
		t.Fatalf("expected hidden completed agents summary line, got:\n%s", joined)
	}
	for _, mustKeep := range []string{"go test", "errored: Broken", "Recent 3", "Recent 4", "Recent 5", "Recent 6", "Recent 7", "started: Active"} {
		if !strings.Contains(joined, mustKeep) {
			t.Fatalf("expected %q kept inline, got:\n%s", mustKeep, joined)
		}
	}
	if strings.Contains(joined, "Old 1") || strings.Contains(joined, "Old 2") {
		t.Fatalf("expected older completed agents folded, got:\n%s", joined)
	}
}

func TestSubagentsOverlayReplayDisconnectAndPartialTargets(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.applyOpenedThread(threadOpenedMsg{
		gen:        m.openGen,
		threadID:   "agy:sub-test",
		agent:      "antigravity",
		activeTurn: "turn-1",
		historySeq: 10,
		messages:   []ChatMessage{{ID: "a1", Role: "assistant", Text: "ok", Tools: []ToolEvent{{ID: "sub-h", Kind: "agent", Title: "started: Hist", Status: "running"}}}},
		subagents: []SubagentItem{
			{ID: "d1", Label: "Ancient Auditor", HasLabel: true, Status: "completed"},
			{ID: "d2", Label: "Done Two", HasLabel: true, Status: "completed"},
			{ID: "d3", Label: "Done Three", HasLabel: true, Status: "completed"},
			{ID: "d4", Label: "Done Four", HasLabel: true, Status: "completed"},
			{ID: "d5", Label: "Done Five", HasLabel: true, Status: "completed"},
			{ID: "d6", Label: "Done Six", HasLabel: true, Status: "completed"},
			{ID: "sub-h", Label: "Hist", HasLabel: true, Status: "running", Live: true},
		},
	})
	m.historyTools["sub-h"] = true

	// Replayed terminal item/completed advances subagent even when normID is in historyTools.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    5,
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"agy:sub-test","item":{"id":"sub-h:completed","type":"agentActivity","action":"completed","targets":[{"id":"sub-h","label":"Hist","status":"errored"}]}}`),
	}})
	for _, it := range m.subagents {
		if it.ID == "sub-h" && it.Status != "errored" {
			t.Fatalf("expected replayed terminal completion to advance sub-h to errored, got %+v", it)
		}
	}

	// Replayed started event must NOT revert settled sub-h back to running.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    6,
		Event:  "item/started",
		Params: json.RawMessage(`{"threadId":"agy:sub-test","item":{"id":"sub-h:activity","type":"agentActivity","action":"started","targets":[{"id":"sub-h","label":"Hist","status":"running"}]}}`),
	}})
	for _, it := range m.subagents {
		if it.ID == "sub-h" && it.Status != "errored" {
			t.Fatalf("expected replayed started event not to clobber settled sub-h, got %+v", it)
		}
	}

	// Partial targets must NOT bleed sibling status onto target with empty status.
	m.upsertSubagentActivity("mix", json.RawMessage(`"waited"`), []historyActivityTarget{
		{ID: "sib-a", Label: "Sibling A", Status: "completed"},
		{ID: "sib-b", Label: "Sibling B", Status: ""},
	}, "", false, false)
	for _, it := range m.subagents {
		if it.ID == "sib-b" && it.Status != "unknown" {
			t.Fatalf("expected sibling empty status not to borrow completed, got %+v", it)
		}
	}

	// Live :summary: event updates timeline without polluting inline Tools.
	toolsBefore := len(m.messages[0].Tools)
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    12,
		Event:  "item/started",
		Params: json.RawMessage(`{"threadId":"agy:sub-test","item":{"id":"r1:summary:running","type":"agentActivity","action":"started","targets":[{"id":"r1","label":"Live Tester","status":"running"}]}}`),
	}})
	if len(m.messages[0].Tools) != toolsBefore {
		t.Fatalf("expected live :summary: event excluded from inline Tools")
	}

	headerView := ansi.Strip(m.View())
	if !strings.Contains(headerView, "◈ 1 running") {
		t.Fatalf("expected header running subagent badge on 80-col terminal, got:\n%s", headerView)
	}

	// Open /agents overlay.
	m.comp.SetText("/agents")
	m.submitComposer()
	if m.overlay != OverlaySubagents {
		t.Fatalf("expected OverlaySubagents, got %v", m.overlay)
	}
	if title := m.overlayTitle(); !strings.Contains(title, "[All 10]") || !strings.Contains(title, "Run 1") || !strings.Contains(title, "Done 9") {
		t.Fatalf("unexpected overlay title: %q", title)
	}
	if len([]rune(m.overlayTitle())) > 55 {
		t.Fatalf("expected compact overlay title for 80-col terminals, got %q", m.overlayTitle())
	}

	// Typing searches across hidden older subagents, and Ctrl+A clears filter & toggles expand.
	m.ovFilter = "Ancient"
	if searchOpts := m.activeOverlayOptions(); len(searchOpts) != 1 || searchOpts[0].ID != "sub:d1" {
		t.Fatalf("expected search to find hidden older subagent d1, got %+v", searchOpts)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlA})
	if m.ovFilter != "" || !m.subagentShowAll {
		t.Fatalf("expected Ctrl+A to clear filter and expand, filter=%q showAll=%v", m.ovFilter, m.subagentShowAll)
	}

	// Tab cycles Running -> Done; Shift+Tab cycles back; Esc closes overlay.
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if m.subagentFilter != SubagentFilterRunning || len(m.activeOverlayOptions()) != 1 || m.activeOverlayOptions()[0].ID != "sub:r1" {
		t.Fatalf("expected Running filter with r1 only, filter=%v opts=%+v", m.subagentFilter, m.activeOverlayOptions())
	}
	m.Update(tea.KeyMsg{Type: tea.KeyTab})
	if doneOpts := m.activeOverlayOptions(); m.subagentFilter != SubagentFilterDone || len(doneOpts) != 7 || doneOpts[len(doneOpts)-1].ID != "__subagent_clear_done__" {
		t.Fatalf("expected Done filter capped at 5 + expand + clear-done row, filter=%v opts=%+v", m.subagentFilter, doneOpts)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if m.subagentFilter != SubagentFilterRunning {
		t.Fatalf("expected Shift+Tab to return to Running filter, got %v", m.subagentFilter)
	}
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone {
		t.Fatalf("expected Esc to close OverlaySubagents, got %v", m.overlay)
	}

	// Disconnect downgrades active subagents to unknown.
	m.Update(hubDisconnectedMsg{hostGen: m.hostGen})
	if got := countRunningSubagents(m.subagents); got != 0 {
		t.Fatalf("expected disconnect to downgrade active subagents to unknown, running=%d", got)
	}
}

func TestSubagentsClearCompletedNonResurrectionAndReactivation(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.connected = true
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.applyOpenedThread(threadOpenedMsg{
		gen:        m.openGen,
		threadID:   "cx:clear-test",
		agent:      "codex",
		activeTurn: "turn-1",
		historySeq: 10,
		subagents: []SubagentItem{
			{ID: "run-1", Label: "Active One", HasLabel: true, Status: "running", Live: true},
			{ID: "done-1", Label: "Done One", HasLabel: true, Status: "completed"},
			{ID: "err-1", Label: "Errored One", HasLabel: true, Status: "errored"},
		},
	})

	// Open /agents and verify __subagent_clear_done__ row is offered.
	m.comp.SetText("/agents")
	m.submitComposer()
	opts := m.activeOverlayOptions()
	var foundClear bool
	clearIdx := -1
	for i, o := range opts {
		if o.ID == "__subagent_clear_done__" {
			foundClear = true
			clearIdx = i
			break
		}
	}
	if !foundClear {
		t.Fatalf("expected __subagent_clear_done__ row when doneCount > 0, got %+v", opts)
	}

	// Selecting __subagent_clear_done__ removes completed/errored items and preserves running.
	m.ovSelected = clearIdx
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if len(m.subagents) != 1 || m.subagents[0].ID != "run-1" {
		t.Fatalf("expected only running agent left after clear, got %+v", m.subagents)
	}
	for _, o := range m.activeOverlayOptions() {
		if o.ID == "__subagent_clear_done__" {
			t.Fatalf("expected __subagent_clear_done__ hidden when doneCount == 0, got %+v", m.activeOverlayOptions())
		}
	}

	// olderHistoryLoadedMsg must NOT resurrect cleared completed items, while allowing brand-new ones.
	m.Update(olderHistoryLoadedMsg{
		gen:      m.openGen,
		threadID: "cx:clear-test",
		subagents: []SubagentItem{
			{ID: "done-1", Label: "Done One", HasLabel: true, Status: "completed"},
			{ID: "new-old", Label: "Older Never Cleared", HasLabel: true, Status: "completed"},
		},
	})
	for _, it := range m.subagents {
		if it.ID == "done-1" {
			t.Fatalf("olderHistoryLoadedMsg resurrected cleared subagent done-1: %+v", m.subagents)
		}
	}

	// Ctrl+X clears newly loaded completed item directly.
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlX})
	if len(m.subagents) != 1 || m.subagents[0].ID != "run-1" {
		t.Fatalf("expected Ctrl+X to clear completed items, got %+v", m.subagents)
	}

	// Replayed item/started and item/completed (seq <= historySeq) must NOT resurrect cleared items.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    4,
		Event:  "item/started",
		Params: json.RawMessage(`{"threadId":"cx:clear-test","item":{"id":"done-1:activity","type":"agentActivity","action":"started","targets":[{"id":"done-1","label":"Done One","status":"running"}]}}`),
	}})
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    5,
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"cx:clear-test","item":{"id":"err-1:completed","type":"agentActivity","action":"completed","targets":[{"id":"err-1","label":"Errored One","status":"errored"}]}}`),
	}})
	if len(m.subagents) != 1 || m.subagents[0].ID != "run-1" {
		t.Fatalf("expected replayed events not to resurrect cleared items, got %+v", m.subagents)
	}

	// Live terminal completion (seq > historySeq) for cleared item stays hidden.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    15,
		Event:  "item/completed",
		Params: json.RawMessage(`{"threadId":"cx:clear-test","item":{"id":"done-1:done2","type":"agentActivity","action":"completed","targets":[{"id":"done-1","label":"Done One","status":"completed"}]}}`),
	}})
	if len(m.subagents) != 1 || m.subagents[0].ID != "run-1" {
		t.Fatalf("expected live completed event not to resurrect cleared item, got %+v", m.subagents)
	}

	// Live re-activation (seq > historySeq, running) drops ID from clearedSubagentIDs and resurrects it.
	m.Update(hubEventMsg{ev: supervisor.HubEvent{
		Seq:    16,
		Event:  "item/started",
		Params: json.RawMessage(`{"threadId":"cx:clear-test","item":{"id":"done-1:rerun","type":"agentActivity","action":"started","targets":[{"id":"done-1","label":"Done One","status":"running"}]}}`),
	}})
	if len(m.subagents) != 2 || m.clearedSubagentIDs["done-1"] {
		t.Fatalf("expected live re-activation to restore done-1 and drop cleared ID, subs=%+v cleared=%+v", m.subagents, m.clearedSubagentIDs)
	}

	// Switching threads clears clearedSubagentIDs.
	m.applyOpenedThread(threadOpenedMsg{
		gen:       m.openGen,
		threadID:  "cx:other",
		agent:     "codex",
		subagents: []SubagentItem{{ID: "err-1", Label: "Errored One", HasLabel: true, Status: "completed"}},
	})
	if len(m.clearedSubagentIDs) != 0 || len(m.subagents) != 1 || m.subagents[0].ID != "err-1" {
		t.Fatalf("expected thread switch to reset clearedSubagentIDs, cleared=%+v subs=%+v", m.clearedSubagentIDs, m.subagents)
	}
}
