package tui

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
	"github.com/warmdev/modex/internal/supervisor"
)

func sampleTUIOrchRun(id, status string) OrchRunSummary {
	now := time.Now().UnixMilli()
	return OrchRunSummary{
		ID:              id,
		Title:           "First-Class Pipeline",
		Goal:            "Implement end-to-end orchestrator conversation view",
		Status:          status,
		Workspace:       "/repo/modex",
		SourceThreadID:  "cx:source",
		SourceAgent:     "codex",
		EntryMode:       "handoff",
		CurrentStepID:   "step-impl",
		ReviewRound:     1,
		MaxReviewRounds: 3,
		WorktreeBranch:  "orch/first-class",
		WorktreePath:    "/repo/modex/.worktrees/orch-first-class",
		SoftTokenBudget: 40000,
		TokenUsage: OrchTokenUsage{
			InputTokens:  1200,
			OutputTokens: 800,
			TotalTokens:  2000,
			Estimated:    true,
		},
		RoleThreads: map[string]OrchRoleThread{
			"implementer": {ThreadID: "oc:step-impl", Agent: "opencode"},
		},
		Brief: OrchHandoffBrief{
			SourceThreadID: "cx:brief-source",
			Goal:           "Implement end-to-end orchestrator conversation view",
		},
		CreatedAt: now - 15_000,
		UpdatedAt: now - 2_000,
		Steps: []OrchRunStep{
			{
				ID:         "step-plan",
				Role:       "planner",
				Round:      1,
				Agent:      "claude",
				AgentLabel: "Claude",
				Model:      "sonnet",
				Status:     "completed",
				ThreadID:   "cl:step-plan",
				Output:     "1. Design UI\n2. Add tests",
			},
			{
				ID:         "step-impl",
				Role:       "implementer",
				Round:      1,
				Agent:      "opencode",
				AgentLabel: "OpenCode",
				Model:      "gpt-5",
				Effort:     "high",
				Status:     "running",
				ThreadID:   "oc:step-impl",
				Output:     "Implementing timeline view",
				Usage:      &OrchTokenUsage{TotalTokens: 1400},
				StartedAt:  now - 4_000,
			},
		},
	}
}

func TestFilterVisibleSessionsAndBootstrapHydration(t *testing.T) {
	runs := []OrchRunSummary{sampleTUIOrchRun("orch_0000000000000001", "running")}
	sessions := []SessionItem{
		{ID: "cx:source", Agent: "codex", Title: "Originating chat", Workspace: "/repo/modex"},
		{ID: "cx:brief-source", Agent: "codex", Title: "Brief source", Workspace: "/repo/modex"},
		{ID: "cl:step-plan", Agent: "claude", Title: "Planner child", Workspace: "/repo/modex"},
		{ID: "oc:step-impl", Agent: "opencode", Title: "Impl child", Workspace: "/repo/modex"},
		{ID: "cx:other", Agent: "codex", Title: "Standalone chat", Workspace: "/repo/modex"},
	}

	vis := filterVisibleSessions(sessions, runs)
	if len(vis) != 3 {
		t.Fatalf("expected 3 visible sessions (child threads filtered, sources kept), got %d (%+v)", len(vis), vis)
	}
	if vis[0].ID != "cx:source" || vis[1].ID != "cx:brief-source" || vis[2].ID != "cx:other" {
		t.Fatalf("unexpected filtered order: %+v", vis)
	}

	// Bootstrap hydrates orchRuns cleanly when available.
	fake := newFakeHubTransport("inst-orch-boot")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"agents":[{"id":"codex","label":"Codex","ready":true}]}`), nil
		case "threads/list":
			return json.RawMessage(`{"threads":[{"id":"cx:source","agent":"codex","title":"Origin","workspace":"/repo/modex"}]}`), nil
		case "orchestrator/run/list":
			return json.RawMessage(`{"data":[{"id":"orch_1111111111111111","title":"Boot Run","goal":"Ship","status":"running","workspace":"/repo/modex","updated_at":123}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}
	boot := fetchBootstrap(context.Background(), fake, "/repo/modex")
	if boot.err != nil || len(boot.orchRuns) != 1 || boot.orchRuns[0].ID != "orch_1111111111111111" {
		t.Fatalf("unexpected bootstrap result: err=%v runs=%+v", boot.err, boot.orchRuns)
	}

	// Bootstrap ignores errors from orchestrator/run/list without blocking session loading.
	fakeErr := newFakeHubTransport("inst-orch-boot-err")
	defer fakeErr.Close()
	fakeErr.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "agents/list":
			return json.RawMessage(`{"agents":[{"id":"codex","label":"Codex","ready":true}]}`), nil
		case "orchestrator/run/list":
			return nil, errors.New("orchestrator unavailable")
		default:
			return json.RawMessage(`{"threads":[]}`), nil
		}
	}
	bootErr := fetchBootstrap(context.Background(), fakeErr, "/repo/modex")
	if bootErr.err != nil || len(bootErr.orchRuns) != 0 {
		t.Fatalf("expected bootstrap to ignore orchestrator/run/list error gracefully, got err=%v runs=%+v", bootErr.err, bootErr.orchRuns)
	}
}

func TestOrchSidebarPickerAndSessionIndexPreservation(t *testing.T) {
	fake := newFakeHubTransport("inst-orch-sidebar")
	defer fake.Close()

	run := sampleTUIOrchRun("orch_aaaaaaaaaaaaaaaa", "running")
	runBytes, _ := json.Marshal(map[string]any{"run": run})
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "orchestrator/run/get":
			return runBytes, nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.hub = fake
	m.connected = true
	m.width = 128
	m.height = 38
	m.sidebarOpen = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.sessions = []SessionItem{
		{ID: "cx:source", Agent: "codex", Title: "Source Chat", Workspace: "/repo/modex"},
		{ID: "oc:step-impl", Agent: "opencode", Title: "Impl child", Workspace: "/repo/modex"},
	}

	// Empty orchRuns -> sidebar omits ORCHESTRATOR section, OverlaySessionPicker index 0 is cx:source.
	sideEmpty := ansi.Strip(renderSidebar(m, 34, 30))
	if strings.Contains(sideEmpty, "ORCHESTRATOR") {
		t.Fatalf("expected empty orchRuns not to render ORCHESTRATOR sidebar section, got:\n%s", sideEmpty)
	}
	m.overlay = OverlaySessionPicker
	optsEmpty := m.activeOverlayOptions()
	if len(optsEmpty) != 2 || optsEmpty[0].ID != "cx:source" {
		t.Fatalf("expected unchanged 0-based session picker indices when orchRuns empty, got %+v", optsEmpty)
	}
	m.overlay = OverlayNone

	// Populate orchRuns -> sidebar renders ORCHESTRATOR section and hides child step thread in SESSIONS.
	m.orchRuns = []OrchRunSummary{run}
	sideWith := ansi.Strip(renderSidebar(m, 34, 34))
	if !strings.Contains(sideWith, "ORCHESTRATOR") || !strings.Contains(sideWith, "First-Class P") || !strings.Contains(sideWith, "Running") {
		t.Fatalf("expected ORCHESTRATOR section in sidebar, got:\n%s", sideWith)
	}
	if strings.Contains(sideWith, "Impl child") {
		t.Fatalf("expected child step thread hidden from SESSIONS section, got:\n%s", sideWith)
	}

	// Select Orchestrator run in OverlaySessionPicker -> opens first-class full view.
	m.overlay = OverlaySessionPicker
	optsWith := m.activeOverlayOptions()
	if len(optsWith) != 2 || optsWith[0].ID != "__orch__:"+run.ID || optsWith[1].ID != "cx:source" {
		t.Fatalf("unexpected picker options with orch runs & filtered child thread: %+v", optsWith)
	}
	m.ovSelected = 0
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeOrchRunID != run.ID || m.orchLoadingRunID != run.ID {
		t.Fatalf("expected run opened & loading started, active=%q loading=%q", m.activeOrchRunID, m.orchLoadingRunID)
	}
	for _, msg := range runTeaBatchAndCollect(cmd) {
		m.Update(msg)
	}
	if m.orchLoadingRunID != "" {
		t.Fatalf("expected loading cleared after run/get response, got %q", m.orchLoadingRunID)
	}
}

func TestRenderOrchRunViewGatesBeamSanitizationAndNarrowWidth(t *testing.T) {
	prevProfile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(prevProfile) })

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.width = 120
	m.height = 36
	m.sidebarOpen = true
	m.connected = true

	// 1. Loading skeleton when run missing & loading.
	m.activeOrchRunID = "orch_loading"
	m.orchLoadingRunID = "orch_loading"
	skelView := ansi.Strip(m.View())
	if !strings.Contains(skelView, "Loading Orchestrator run") {
		t.Fatalf("expected loading skeleton view, got:\n%s", skelView)
	}
	m.orchLoadingRunID = ""

	// 2. Plan gate renders pink accent, markdown plan body, and ANSI-sanitized title/output.
	gateRun := sampleTUIOrchRun("orch_gate", "awaiting_plan_approval")
	gateRun.Title = "Dangerous\x1b[31mTitle\x1b]2;evil\x07"
	gateRun.PlanText = "## Plan\n- Step A\n- Step B"
	gateRun.PendingGate = &OrchPendingGate{
		Gate:    "plan_approval",
		StepID:  "step-plan",
		Title:   "Approve plan",
		Summary: "Ready for approval",
	}
	m.orchRuns = []OrchRunSummary{gateRun}
	m.activeOrchRunID = gateRun.ID
	if m.isBusy() {
		t.Fatal("expected awaiting_plan_approval gate not to spin isBusy() ticker")
	}
	rawGate := m.View()
	plainGate := ansi.Strip(rawGate)
	if !strings.Contains(plainGate, "plan gate") || strings.Contains(plainGate, "Working") {
		t.Fatalf("expected calm plan gate footer without Working spinner, got:\n%s", plainGate)
	}
	if !strings.Contains(rawGate, "245;194;231") {
		t.Fatal("expected pink Plan accent RGB sequence during plan_approval gate")
	}
	if strings.Contains(rawGate, "\x1b[31m") || strings.Contains(rawGate, "\x1b]2;evil") {
		t.Fatal("expected injected CSI/OSC control sequences stripped from sanitized run title")
	}
	if !strings.Contains(plainGate, "Dangerous[31mTitle") || !strings.Contains(plainGate, "Approve plan") || !strings.Contains(plainGate, "/revise <notes>") {
		t.Fatalf("unexpected rendered gate view:\n%s", plainGate)
	}

	// 3. Completed run renders Delivery Summary + narrow 40-col viewport never panics or wraps badly.
	doneRun := sampleTUIOrchRun("orch_done", "completed")
	doneRun.CurrentStepID = ""
	doneRun.Steps[1].Status = "completed"
	doneRun.FinalSummary = "Deployed cleanly with zero warnings."
	m.orchRuns = []OrchRunSummary{doneRun}
	m.activeOrchRunID = doneRun.ID
	m.width = 40
	m.height = 18
	narrowView := m.View()
	plainNarrow := ansi.Strip(narrowView)
	if !strings.Contains(plainNarrow, "Delivery Summary") {
		t.Fatalf("expected Delivery Summary on completed run:\n%s", plainNarrow)
	}
	for i, line := range strings.Split(plainNarrow, "\n") {
		if lipgloss.Width(line) > 40 {
			t.Fatalf("narrow view row %d exceeded 40 cols (%d): %q", i, lipgloss.Width(line), line)
		}
	}
}

func TestOrchRunViewInteractionsClicksCommandsFollowUpAndDecisions(t *testing.T) {
	fake := newFakeHubTransport("inst-orch-interact")
	defer fake.Close()

	var (
		approveParams  map[string]any
		retryCalls     int
		cancelCalls    int
		cleanupCalls   int
		followUpParams map[string]any
		followUpFail   = true
		openedThread   string
		decisionResp   map[string]any
	)
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "orchestrator/run/approve":
			approveParams = maps.Clone(params)
			return json.RawMessage(`{"run":{"id":"orch_interact","status":"running"}}`), nil
		case "orchestrator/run/retry":
			retryCalls++
			return json.RawMessage(`{"run":{"id":"orch_interact","status":"running"}}`), nil
		case "orchestrator/run/cancel":
			cancelCalls++
			return json.RawMessage(`{"run":{"id":"orch_interact","status":"cancelled"}}`), nil
		case "orchestrator/run/cleanup":
			cleanupCalls++
			return json.RawMessage(`{"run":{"id":"orch_interact","status":"completed"}}`), nil
		case "orchestrator/run/followup":
			followUpParams = maps.Clone(params)
			if followUpFail {
				return nil, errors.New("followup rejected")
			}
			return json.RawMessage(`{"run":{"id":"orch_interact","status":"running"}}`), nil
		case "threads/open", "threads/read":
			openedThread, _ = params["thread_id"].(string)
			return json.RawMessage(`{"id":"` + openedThread + `","messages":[]}`), nil
		case "threads/status", "models/list", "threads/commands":
			return json.RawMessage(`{"ok":true}`), nil
		case "decision/respond":
			decisionResp = maps.Clone(params)
			return json.RawMessage(`{"ok":true}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.hub = fake
	m.connected = true
	m.width = 110
	m.height = 36
	m.agents = []AgentInfo{
		{ID: "codex", Label: "Codex", Ready: true},
		{ID: "opencode", Label: "OpenCode", Ready: true},
		{ID: "claude", Label: "Claude", Ready: true},
	}
	m.sessions = []SessionItem{
		{ID: "cx:source", Agent: "codex", Title: "Source Chat", Workspace: "/repo/modex"},
	}

	// Active run -> Shift+Tab blocked, Ctrl+O toggles latest step, Mouse click toggles step header, Esc opens confirm cancel.
	activeRun := sampleTUIOrchRun("orch_interact", "running")
	m.orchRuns = []OrchRunSummary{activeRun}
	m.activeOrchRunID = activeRun.ID
	_ = m.View() // populates m.lastMainW and m.stepHitRows

	if len(m.stepHitRows) == 0 {
		t.Fatal("expected timeline step hit rows recorded during View()")
	}
	var clickY int
	var clickStep string
	for y, id := range m.stepHitRows {
		clickY = y
		clickStep = id
		break
	}
	wasExp := m.orchStepExpanded(clickStep)
	m.Update(tea.MouseMsg{X: m.lastSideW + 4, Y: clickY, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft})
	if m.orchStepExpanded(clickStep) == wasExp {
		t.Fatalf("expected mouse click on row %d (%s) to toggle expanded state", clickY, clickStep)
	}

	// Ctrl+O toggles latest step (step-impl).
	beforeImpl := m.orchStepExpanded("step-impl")
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlO})
	if m.orchStepExpanded("step-impl") == beforeImpl {
		t.Fatal("expected Ctrl+O to toggle latest orchestrator step")
	}

	// Shift+Tab blocked while active (no agent cycling either).
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if !strings.Contains(m.noticeText, "once the pipeline finishes") {
		t.Fatalf("expected notice blocking Shift+Tab while running, got %q", m.noticeText)
	}

	// Live step decision attaches to orchestrator view when matching step threadID.
	decRaw, _ := json.Marshal(map[string]any{
		"decision_id": "dec-step-1",
		"thread_id":   "oc:step-impl",
		"method":      "item/commandExecution/requestApproval",
		"context": map[string]any{
			"command":            "go test ./...",
			"reason":             "Run tests",
			"availableDecisions": []string{"accept", "decline"},
		},
	})
	m.handleHubEvent(supervisor.HubEvent{Event: "decision/required", Params: decRaw})
	if len(m.decisions) != 1 || m.decisions[0].ID != "dec-step-1" {
		t.Fatalf("expected step thread decision surfaced in m.decisions, got %+v", m.decisions)
	}
	if !strings.Contains(ansi.Strip(m.View()), "go test ./...") {
		t.Fatal("expected decision banner rendered inside Orchestrator view")
	}
	_, decCmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("a")})
	for _, msg := range runTeaBatchAndCollect(decCmd) {
		m.Update(msg)
	}
	if decisionResp == nil || decisionResp["decision_id"] != "dec-step-1" {
		t.Fatalf("expected decision/respond call, got %+v", decisionResp)
	}

	// Esc opens Cancel confirmation dialog and confirms orchestrator/run/cancel.
	m.Update(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "orch_cancel" {
		t.Fatalf("expected Esc to open orch_cancel confirm dialog, overlay=%v confirm=%+v", m.overlay, m.confirmAction)
	}
	_, cancelCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(cancelCmd) {
		m.Update(msg)
	}
	if cancelCalls != 1 {
		t.Fatalf("expected 1 orchestrator/run/cancel call, got %d", cancelCalls)
	}

	// Gate commands: /revise, /approve, /reject + /orch revise
	m.orchRuns[0].Status = "awaiting_plan_approval"
	m.orchRuns[0].PendingGate = &OrchPendingGate{Gate: "plan_approval", Title: "Approve plan"}
	m.comp.SetText("/revise tighten error handling")
	_, revCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(revCmd) {
		m.Update(msg)
	}
	if approveParams["action"] != "revise" || approveParams["feedback"] != "tighten error handling" {
		t.Fatalf("unexpected /revise params: %+v", approveParams)
	}

	m.orchRuns[0].Status = "awaiting_plan_approval"
	m.orchRuns[0].PendingGate = &OrchPendingGate{Gate: "plan_approval", Title: "Approve plan"}
	m.comp.SetText("/approve looks solid")
	_, appCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(appCmd) {
		m.Update(msg)
	}
	if approveParams["action"] != "approve" || approveParams["feedback"] != "looks solid" {
		t.Fatalf("unexpected /approve params: %+v", approveParams)
	}

	m.orchRuns[0].Status = "awaiting_plan_approval"
	m.orchRuns[0].PendingGate = &OrchPendingGate{Gate: "plan_approval", Title: "Approve plan"}
	m.comp.SetText("/orch revise orch_interact more tests please")
	_, orchRevCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(orchRevCmd) {
		m.Update(msg)
	}
	if approveParams["action"] != "revise" || approveParams["feedback"] != "more tests please" {
		t.Fatalf("unexpected /orch revise params: %+v", approveParams)
	}

	m.orchRuns[0].Status = "awaiting_plan_approval"
	m.orchRuns[0].PendingGate = &OrchPendingGate{Gate: "plan_approval", Title: "Approve plan"}
	m.comp.SetText("/reject stop it")
	_, rejCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(rejCmd) {
		m.Update(msg)
	}
	if approveParams["action"] != "reject" || approveParams["feedback"] != "stop it" {
		t.Fatalf("unexpected /reject params: %+v", approveParams)
	}

	// Failed run -> /retry
	m.orchRuns[0].Status = "failed"
	m.orchRuns[0].PendingGate = nil
	m.comp.SetText("/retry")
	_, retryCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(retryCmd) {
		m.Update(msg)
	}
	if retryCalls != 1 {
		t.Fatalf("expected /retry call, got %d", retryCalls)
	}

	// Terminal completed run -> Shift+Tab toggles Re-plan, failed follow-up restores draft, succeeded follow-up sends replan:true.
	m.orchRuns[0].Status = "completed"
	m.Update(tea.KeyMsg{Type: tea.KeyShiftTab})
	if !m.orchReplanMode || !strings.Contains(m.toast, "Re-plan") {
		t.Fatalf("expected Shift+Tab on terminal run to enable orchReplanMode, got %v toast=%q", m.orchReplanMode, m.toast)
	}

	m.comp.SetText("Re-verify dark theme")
	_, fuErrCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(fuErrCmd) {
		m.Update(msg)
	}
	if m.comp.Text() != "Re-verify dark theme" {
		t.Fatalf("expected draft restored when followup fails, got %q", m.comp.Text())
	}

	followUpFail = false
	_, fuOkCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(fuOkCmd) {
		m.Update(msg)
	}
	if followUpParams["replan"] != true || followUpParams["message"] != "Re-verify dark theme" {
		t.Fatalf("unexpected followup params: %+v", followUpParams)
	}

	// /cleanup opens confirmation and confirms cleanup.
	m.orchRuns[0] = sampleTUIOrchRun("orch_interact", "completed")
	m.comp.SetText("/cleanup")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "orch_cleanup" {
		t.Fatalf("expected /cleanup confirm dialog, got %v %+v", m.overlay, m.confirmAction)
	}
	_, clCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(clCmd) {
		m.Update(msg)
	}
	if cleanupCalls != 1 {
		t.Fatalf("expected 1 cleanup call, got %d", cleanupCalls)
	}

	// /step 1 inspects step thread, and /orch open + /source inspect source chat.
	m.orchRuns[0] = sampleTUIOrchRun("orch_interact", "completed")
	m.comp.SetText("/step 1")
	_, stCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(stCmd) {
		m.Update(msg)
	}
	if openedThread != "cl:step-plan" || m.threadID != "cl:step-plan" || m.activeOrchRunID != "" {
		t.Fatalf("expected /step 1 to open cl:step-plan chat thread, got opened=%q threadID=%q orch=%q", openedThread, m.threadID, m.activeOrchRunID)
	}

	m.comp.SetText("/orch open orch_interact")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.activeOrchRunID != "orch_interact" {
		t.Fatalf("expected /orch open to restore orch_interact, got %q", m.activeOrchRunID)
	}

	m.comp.SetText("/source")
	_, srcCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(srcCmd) {
		m.Update(msg)
	}
	if openedThread != "cx:source" || m.threadID != "cx:source" {
		t.Fatalf("expected /source to open cx:source, got opened=%q threadID=%q", openedThread, m.threadID)
	}
}

func TestOrchWorktreeStepRepoWorkspaceReconnectAndStageSlicing(t *testing.T) {
	fake := newFakeHubTransport("inst-orch-wt")
	defer fake.Close()

	var (
		listWorkspaces []string
		getRunIDs      []string
	)
	wtRun := sampleTUIOrchRun("orch_wt", "running")
	wtRunBytes, _ := json.Marshal(map[string]any{"run": wtRun})
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "threads/open", "threads/read":
			tid, _ := params["thread_id"].(string)
			ws, _ := params["workspace"].(string)
			return json.RawMessage(`{"id":"` + tid + `","workspace":"` + ws + `","messages":[]}`), nil
		case "orchestrator/config/get":
			return json.RawMessage(`{"roles":[]}`), nil
		case "orchestrator/run/list":
			ws, _ := params["workspace"].(string)
			listWorkspaces = append(listWorkspaces, ws)
			dataBytes, _ := json.Marshal(map[string]any{"data": []OrchRunSummary{wtRun}})
			return dataBytes, nil
		case "orchestrator/run/get":
			rid, _ := params["run_id"].(string)
			getRunIDs = append(getRunIDs, rid)
			return wtRunBytes, nil
		case "agents/list":
			return json.RawMessage(`{"agents":[{"id":"codex","label":"Codex","ready":true}]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	wantRepoWS := filepath.Clean("/repo/modex")
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.hub = fake
	m.connected = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}, {ID: "claude", Label: "Claude", Ready: true}}
	m.orchRuns = []OrchRunSummary{wtRun}
	m.activeOrchRunID = wtRun.ID

	// 1. Inspecting an isolated-worktree child step keeps canonical m.repoWorkspace pinned to "/repo/modex".
	m.comp.SetText("/step 1")
	_, stepCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(stepCmd) {
		m.Update(msg)
	}
	if m.threadID != "cl:step-plan" || m.workspace != wtRun.WorktreePath || m.orchWorkspace() != wantRepoWS {
		t.Fatalf("expected child step workspace=%q while orchWorkspace=%q, got tid=%q ws=%q orchWS=%q",
			wtRun.WorktreePath, wantRepoWS, m.threadID, m.workspace, m.orchWorkspace())
	}

	// /orch list still queries "/repo/modex" rather than the ephemeral worktree path.
	m.comp.SetText("/orch")
	_, orchCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(orchCmd) {
		m.Update(msg)
	}
	if len(listWorkspaces) == 0 || listWorkspaces[len(listWorkspaces)-1] != wantRepoWS || len(m.orchRuns) != 1 {
		t.Fatalf("expected /orch list against %q keeping run list populated, got ws=%v runs=%d", wantRepoWS, listWorkspaces, len(m.orchRuns))
	}

	// Live orchestrator/run/updated event for "/repo/modex" still updates while inspecting worktree step.
	m.overlay = OverlayNone
	updRaw, _ := json.Marshal(map[string]any{
		"run": map[string]any{
			"id":        "orch_wt",
			"title":     "Live Updated Pipeline",
			"goal":      wtRun.Goal,
			"status":    "running",
			"workspace": "/repo/modex",
		},
	})
	m.handleHubEvent(supervisor.HubEvent{Event: "orchestrator/run/updated", Params: updRaw})
	if m.orchRuns[0].Title != "Live Updated Pipeline" {
		t.Fatalf("expected live run update applied while inspecting worktree step, got title=%q", m.orchRuns[0].Title)
	}

	// /home (resetToHome) restores m.workspace to "/repo/modex".
	m.comp.SetText("/home")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.workspace != wantRepoWS {
		t.Fatalf("expected /home to restore workspace=%q, got %q", wantRepoWS, m.workspace)
	}

	// 2. Reconnect to same instance while viewing activeOrchRunID re-hydrates via loadOrchRunCmd,
	//    and hubDisconnectedMsg clears orchLoadingRunID.
	m.instance = "inst-orch-wt"
	m.activeOrchRunID = "orch_wt"
	m.orchLoadingRunID = "orch_wt"
	m.Update(hubDisconnectedMsg{err: errors.New("eof")})
	if m.orchLoadingRunID != "" {
		t.Fatalf("expected hubDisconnectedMsg to clear orchLoadingRunID, got %q", m.orchLoadingRunID)
	}
	m.Update(hubConnectedMsg{client: fake})
	if !m.pendingBootstrapOpen {
		t.Fatal("expected pendingBootstrapOpen=true on same-instance reconnect while viewing activeOrchRunID")
	}
	_, rehydrateCmd := m.Update(bootstrapDataMsg{
		agents:   m.agents,
		orchRuns: []OrchRunSummary{wtRun},
	})
	for _, msg := range runTeaBatchAndCollect(rehydrateCmd) {
		m.Update(msg)
	}
	if len(getRunIDs) == 0 || getRunIDs[len(getRunIDs)-1] != "orch_wt" {
		t.Fatalf("expected bootstrap reconnect to reload orch_wt, got getRunIDs=%v", getRunIDs)
	}

	// 3. computeOrchStageStates slices after last user follow-up, evaluates latest step per role,
	//    and resets reviewer changes_requested to pending while non-terminal.
	retriedRun := &OrchRunSummary{
		ID:     "orch_stages",
		Status: "running",
		Steps: []OrchRunStep{
			{ID: "p1", Role: "planner", Status: "completed"},
			{ID: "i1", Role: "implementer", Status: "failed"},
			{ID: "i2", Role: "implementer", Status: "running"},
			{ID: "r1", Role: "reviewer", Status: "completed", Verdict: "changes_requested"},
		},
	}
	stages := computeOrchStageStates(retriedRun)
	if stages[0].state != "done" || stages[1].state != "active" || stages[2].state != "pending" || stages[3].state != "pending" {
		t.Fatalf("unexpected retried/review-loop stage states: %+v", stages)
	}

	followUpRun := &OrchRunSummary{
		ID:     "orch_followup",
		Status: "running",
		Steps: []OrchRunStep{
			{ID: "p1", Role: "planner", Status: "completed"},
			{ID: "i1", Role: "implementer", Status: "completed"},
			{ID: "r1", Role: "reviewer", Status: "completed", Verdict: "approved"},
			{ID: "u1", Role: "user", Status: "completed", Output: "Fix typo in footer"},
			{ID: "i2", Role: "implementer", Status: "running"},
		},
	}
	fuStages := computeOrchStageStates(followUpRun)
	if fuStages[0].state != "pending" || fuStages[1].state != "active" || fuStages[2].state != "pending" || fuStages[3].state != "pending" {
		t.Fatalf("expected computeOrchStageStates to slice after user follow-up, got %+v", fuStages)
	}
}

func TestOrchDeleteFlowsAndLiveDeletedEvent(t *testing.T) {
	fake := newFakeHubTransport("inst-orch-del")
	defer fake.Close()

	var deletedIDs []string
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		switch method {
		case "orchestrator/run/delete":
			rid, _ := params["run_id"].(string)
			deletedIDs = append(deletedIDs, rid)
			return json.RawMessage(`{"deleted":true,"run_id":"` + rid + `"}`), nil
		case "orchestrator/run/list":
			return json.RawMessage(`{"data":[]}`), nil
		case "orchestrator/config/get":
			return json.RawMessage(`{"roles":[]}`), nil
		default:
			return json.RawMessage(`{"ok":true}`), nil
		}
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	m.hub = fake
	m.connected = true
	m.width = 110
	m.height = 36

	// 1. /delete inside active Orchestrator view rejects active and awaiting-gate runs.
	m.orchRuns = []OrchRunSummary{sampleTUIOrchRun("orch_active", "running")}
	m.activeOrchRunID = "orch_active"
	m.comp.SetText("/delete")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay == OverlayConfirmAction || !strings.Contains(m.noticeText, "Stop or wait") {
		t.Fatalf("expected /delete rejected for active run, overlay=%v notice=%q", m.overlay, m.noticeText)
	}

	m.orchRuns = []OrchRunSummary{sampleTUIOrchRun("orch_gate", "awaiting_plan_approval")}
	m.activeOrchRunID = "orch_gate"
	m.comp.SetText("/delete")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay == OverlayConfirmAction || !strings.Contains(m.noticeText, "Stop or wait") {
		t.Fatalf("expected /delete rejected for awaiting-gate run, overlay=%v notice=%q", m.overlay, m.noticeText)
	}

	// 2. /delete on terminal run opens confirmation, dispatches delete, clears active view and lastExitedSession.
	m.orchRuns = []OrchRunSummary{sampleTUIOrchRun("orch_term", "failed")}
	m.activeOrchRunID = "orch_term"
	m.lastExitedSession = &tuiLastSessionEntry{OrchRunID: "orch_term"}
	m.comp.SetText("/delete")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "orch_delete" || m.confirmAction.Target != "orch_term" {
		t.Fatalf("expected /delete confirm overlay for orch_term, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	_, delCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(delCmd) {
		m.Update(msg)
	}
	if len(deletedIDs) != 1 || deletedIDs[0] != "orch_term" {
		t.Fatalf("expected orchestrator/run/delete orch_term, got %v", deletedIDs)
	}
	if m.activeOrchRunID != "" || len(m.orchRuns) != 0 || m.lastExitedSession != nil {
		t.Fatalf("expected active view, run list, and lastExitedSession cleared; active=%q runs=%d last=%+v", m.activeOrchRunID, len(m.orchRuns), m.lastExitedSession)
	}

	// 3. /orch delete <id> opens confirmation; /orch delete <id> confirm dispatches directly.
	m.comp.SetText("/orch delete orch_cli")
	m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	if m.overlay != OverlayConfirmAction || m.confirmAction == nil || m.confirmAction.Kind != "orch_delete" || m.confirmAction.Target != "orch_cli" {
		t.Fatalf("expected /orch delete confirm overlay, got overlay=%v action=%+v", m.overlay, m.confirmAction)
	}
	m.overlay = OverlayNone
	m.confirmAction = nil
	m.comp.SetText("/orch delete orch_cli confirm")
	_, directCmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	for _, msg := range runTeaBatchAndCollect(directCmd) {
		m.Update(msg)
	}
	if len(deletedIDs) != 2 || deletedIDs[1] != "orch_cli" {
		t.Fatalf("expected direct /orch delete confirm dispatch, got %v", deletedIDs)
	}

	// 4. Live orchestrator/run/deleted event removes run and exits active view cleanly.
	m.orchRuns = []OrchRunSummary{sampleTUIOrchRun("orch_ev", "completed")}
	m.activeOrchRunID = "orch_ev"
	m.handleHubEvent(supervisor.HubEvent{
		Event:  "orchestrator/run/deleted",
		Params: json.RawMessage(`{"run_id":"orch_ev","workspace":"/repo/modex"}`),
	})
	if m.activeOrchRunID != "" || len(m.orchRuns) != 0 {
		t.Fatalf("expected live deleted event to clear active run and list; active=%q runs=%d", m.activeOrchRunID, len(m.orchRuns))
	}
}
