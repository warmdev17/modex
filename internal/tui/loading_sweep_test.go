package tui

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestTUIPinnedCockpitDuringThreadOpenAndReload(t *testing.T) {
	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProf)

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.cfg.TransparentPrompt = true
	m.sidebarOpen = true
	m.connected = true
	m.bootstrapLoaded = true
	m.instance = "inst-1"
	m.agentID = "codex"
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.sessions = []SessionItem{
		{ID: "cx:open", Agent: "codex", Title: "Pinned Session", Workspace: "/repo/modex"},
	}
	m.threadID = "cx:open"
	m.messages = []ChatMessage{{ID: "u1", Role: "user", Text: "hello"}}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 30})

	// 1. Direct beginThreadLoading keeps 2-column cockpit pinned with bones inside transcript.
	m.beginThreadLoading("codex", "cx:next", "Next Thread")
	view := m.View()
	plain := ansi.Strip(view)
	for _, want := range []string{"Next Thread", "Opening Next Thread", "SESSIONS", "Opening conversation… · esc cancel", "esc cancel", "━"} {
		if !strings.Contains(plain, want) {
			t.Fatalf("expected pinned cockpit loading view to contain %q, got:\n%s", want, plain)
		}
	}
	if strings.Contains(view, "48;2;30;30;46") {
		t.Fatal("pinned loading cockpit must preserve transparent glass")
	}

	// 2. instanceChanged reconnect -> bootstrapDataMsg reload path keeps cockpit pinned with bones.
	fake := newFakeHubTransport("inst-2")
	defer fake.Close()
	m.clearThreadLoading()
	m.Update(hubConnectedMsg{hostGen: m.hostGen, dialGen: m.dialGen, client: fake, transport: "local"})
	if !m.pendingBootstrapOpen {
		t.Fatal("expected pendingBootstrapOpen=true after instanceChanged")
	}
	m.Update(bootstrapDataMsg{
		hostGen:  m.hostGen,
		gen:      m.bootstrapGen,
		agents:   m.agents,
		sessions: m.sessions,
	})
	if m.loadingThread != "cx:open" {
		t.Fatalf("expected reload bootstrapDataMsg to beginThreadLoading for cx:open, got %q", m.loadingThread)
	}
	reloadPlain := ansi.Strip(m.View())
	for _, want := range []string{"Pinned Session", "SESSIONS", "Opening conversation… · esc cancel", "esc cancel", "━"} {
		if !strings.Contains(reloadPlain, want) {
			t.Fatalf("expected pinned cockpit during instanceChanged reload to contain %q, got:\n%s", want, reloadPlain)
		}
	}
	if !strings.Contains(reloadPlain, "Opening Pinned Session") {
		t.Fatalf("expected reload headline to retain session title, got:\n%s", reloadPlain)
	}
}

func TestTUIHomeBootstrappingAndSidebarBonesWithCachedAgents(t *testing.T) {
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.sidebarOpen = true
	m.cfg.ShowHomeRecent = true
	m.bootstrapLoaded = false
	m.agentsFromCache = true
	m.agentID = "codex"
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.sessions = nil
	m.workers = nil
	m.worktrees = nil
	m.usage = nil
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 32})

	if !m.isHomeBootstrapping() {
		t.Fatal("expected isHomeBootstrapping() == true when !bootstrapLoaded && len(sessions) == 0 even with cached agents")
	}

	homePlain := ansi.Strip(m.View())
	if strings.Contains(homePlain, "No conversations in this workspace yet") {
		t.Fatalf("Home RECENT must not flash empty copy while bootstrapping with cached agents:\n%s", homePlain)
	}
	if !strings.Contains(homePlain, "━") {
		t.Fatalf("expected Home RECENT bone lines while bootstrapping:\n%s", homePlain)
	}

	sideBoot := ansi.Strip(renderSidebar(m, 34, 32))
	for _, forbidden := range []string{"(none yet · /new)", "(type /usage to load)", "(no background workers)", "(single workspace)"} {
		if strings.Contains(sideBoot, forbidden) {
			t.Fatalf("sidebar must not flash %q while bootstrapping:\n%s", forbidden, sideBoot)
		}
	}
	if strings.Count(sideBoot, "━") < 6 {
		t.Fatalf("expected bone lines across SESSIONS/USAGE/WORKERS/WORKTREES while bootstrapping, got:\n%s", sideBoot)
	}

	// Once bootstrap completes with empty workspace, sidebar shows empty hints without jumping section positions.
	m.bootstrapLoaded = true
	sideLoaded := ansi.Strip(renderSidebar(m, 34, 32))
	lineIndex := func(s, needle string) int {
		for i, l := range strings.Split(s, "\n") {
			if strings.Contains(l, needle) {
				return i
			}
		}
		return -1
	}
	for _, hdr := range []string{"SESSIONS", "USAGE", "WORKERS", "WORKTREES"} {
		if gotB, gotL := lineIndex(sideBoot, hdr), lineIndex(sideLoaded, hdr); gotB < 0 || gotB != gotL {
			t.Fatalf("sidebar section %q shifted vertically from line %d to %d across bootstrap", hdr, gotB, gotL)
		}
	}
}

func TestTUIModalHeightsStableAndFileViewerUsesBoneLines(t *testing.T) {
	prevProf := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	defer lipgloss.SetColorProfile(prevProf)

	pal := defaultTUIPalette()
	pal.Transparent = true
	accent := pal.activeAccent(false)

	// 1. renderModalOverlayStateWithPalette stays constant height across loading -> loaded (no subtitles) -> loaded (with subtitles) -> empty filter.
	hLoading := lipglossLinesCount(ansi.Strip(renderModalOverlayStateWithPalette("Picker", "", nil, 0, 100, 30, accent, pal, true)))
	hNoSub := lipglossLinesCount(ansi.Strip(renderModalOverlayStateWithPalette("Picker", "", []PickerOption{{ID: "1", Title: "One"}}, 0, 100, 30, accent, pal, false)))
	hWithSub := lipglossLinesCount(ansi.Strip(renderModalOverlayStateWithPalette("Picker", "", []PickerOption{
		{ID: "1", Title: "One", Subtitle: "First"},
		{ID: "2", Title: "Two", Subtitle: "Second"},
		{ID: "3", Title: "Three", Subtitle: "Third"},
		{ID: "4", Title: "Four", Subtitle: "Fourth"},
		{ID: "5", Title: "Five", Subtitle: "Fifth"},
		{ID: "6", Title: "Six", Subtitle: "Sixth"},
		{ID: "7", Title: "Seven", Subtitle: "Seventh"},
	}, 0, 100, 30, accent, pal, false)))
	hEmpty := lipglossLinesCount(ansi.Strip(renderModalOverlayStateWithPalette("Picker", "zzz", nil, 0, 100, 30, accent, pal, false)))
	if hLoading != hNoSub || hLoading != hWithSub || hLoading != hEmpty {
		t.Fatalf("modal height jumped across states: loading=%d noSub=%d withSub=%d empty=%d", hLoading, hNoSub, hWithSub, hEmpty)
	}

	// 2. renderUsageModalWithPalette stays constant height across cold loading -> loaded usage.
	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.cfg.TransparentPrompt = true
	m.threadID = "t-u"
	m.usage = nil
	m.usageLoading = true
	uLoadH := lipglossLinesCount(ansi.Strip(renderUsageModalWithPalette(m, 100, 30, accent, m.p())))
	pct := 40.0
	tok, win, mins := int64(40000), int64(200000), int64(300)
	m.usageLoading = false
	m.usage = &SessionUsage{
		PlanType:      "Pro",
		ContextTokens: &tok,
		ContextWindow: &win,
		Primary:       &RateLimitWindow{UsedPercent: &pct, WindowDurationMins: &mins},
	}
	uLoadedH := lipglossLinesCount(ansi.Strip(renderUsageModalWithPalette(m, 100, 30, accent, m.p())))
	if uLoadH != uLoadedH {
		t.Fatalf("usage modal height jumped from cold loading (%d) to loaded (%d)", uLoadH, uLoadedH)
	}

	// 3. renderCheckpointPreviewModalWithPalette stays constant height across loading -> loaded preview.
	m.checkpointPreviewLoading = true
	cpLoadH := lipglossLinesCount(ansi.Strip(renderCheckpointPreviewModalWithPalette(m, 100, 30, accent, m.p())))
	m.checkpointPreviewLoading = false
	m.checkpointPreview = &CheckpointPreview{
		CheckpointID:  "cp-1",
		FilesAdded:    1,
		FilesModified: 2,
		Paths: []CheckpointDiffEntry{
			{Path: "a.go", Status: "added"},
			{Path: "b.go", Status: "modified"},
			{Path: "c.go", Status: "modified"},
		},
	}
	cpLoadedH := lipglossLinesCount(ansi.Strip(renderCheckpointPreviewModalWithPalette(m, 100, 30, accent, m.p())))
	if cpLoadH != cpLoadedH {
		t.Fatalf("checkpoint preview modal height jumped from loading (%d) to loaded (%d)", cpLoadH, cpLoadedH)
	}

	// 4. File viewer loading uses renderBoneLineWithPalette (━), never raw ░.
	m.fileViewerLoading = true
	fvPlain := ansi.Strip(renderFileViewerModalWithPalette(m, 100, 30, accent, m.p()))
	if strings.Contains(fvPlain, "░") || !strings.Contains(fvPlain, "━") {
		t.Fatalf("expected file viewer loading skeleton to use ━ bones without ░, got:\n%s", fvPlain)
	}
}

func TestTUIPickerLoadingFlagsAndBones(t *testing.T) {
	fake := newFakeHubTransport("inst-pickers")
	defer fake.Close()
	fake.handler = func(method string, params map[string]any) (json.RawMessage, error) {
		return json.RawMessage(`{}`), nil
	}

	m := NewModel(context.Background(), Options{Workspace: "/repo/modex"})
	defer m.closeHub()
	m.hub = fake
	m.connected = true
	m.bootstrapLoaded = true
	m.threadID = "cx:pick"
	m.workspace = "/repo/modex"
	m.agentID = "codex"
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true, Capabilities: []string{"permission_profiles"}}}
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	assertLoadingBones := func(name string) {
		t.Helper()
		plain := ansi.Strip(m.View())
		if !strings.Contains(plain, "Loading… · Esc") || !strings.Contains(plain, "━") {
			t.Fatalf("%s: expected Loading… · Esc + bone lines, got:\n%s", name, plain)
		}
	}

	// 1. OverlayAccountsPicker
	m.comp.SetText("/accounts")
	_, _ = m.submitComposer()
	if m.overlay != OverlayAccountsPicker || !m.accountsLoading {
		t.Fatalf("expected OverlayAccountsPicker loading, overlay=%v loading=%v", m.overlay, m.accountsLoading)
	}
	assertLoadingBones("OverlayAccountsPicker")
	m.Update(accountsLoadedMsg{hostGen: m.hostGen, err: errors.New("boom")})
	if m.accountsLoading {
		t.Fatal("expected accountsLoadedMsg error to clear accountsLoading")
	}

	// 2. OverlayOrchOverview
	m.comp.SetText("/orch")
	_, _ = m.submitComposer()
	if m.overlay != OverlayOrchOverview || !m.orchOverviewLoading {
		t.Fatalf("expected OverlayOrchOverview loading, overlay=%v loading=%v", m.overlay, m.orchOverviewLoading)
	}
	assertLoadingBones("OverlayOrchOverview")
	m.Update(orchLoadedMsg{hostGen: m.hostGen, err: errors.New("boom")})
	if m.orchOverviewLoading {
		t.Fatal("expected orchLoadedMsg error to clear orchOverviewLoading")
	}

	// 3. OverlayStashPicker
	m.comp.SetText("/stash")
	_, _ = m.submitComposer()
	if m.overlay != OverlayStashPicker || !m.stashesLoading {
		t.Fatalf("expected OverlayStashPicker loading, overlay=%v loading=%v", m.overlay, m.stashesLoading)
	}
	assertLoadingBones("OverlayStashPicker")
	m.Update(stashesLoadedMsg{gen: m.openGen, threadID: m.threadID, err: errors.New("boom")})
	if m.stashesLoading {
		t.Fatal("expected stashesLoadedMsg error to clear stashesLoading")
	}

	// 4. OverlayPermissionsPicker
	m.comp.SetText("/permissions")
	_, _ = m.submitComposer()
	if m.overlay != OverlayPermissionsPicker || !m.permissionsLoading {
		t.Fatalf("expected OverlayPermissionsPicker loading, overlay=%v loading=%v", m.overlay, m.permissionsLoading)
	}
	assertLoadingBones("OverlayPermissionsPicker")
	m.Update(permissionsLoadedMsg{gen: m.openGen, threadID: m.threadID, err: errors.New("boom")})
	if m.permissionsLoading {
		t.Fatal("expected permissionsLoadedMsg error to clear permissionsLoading")
	}

	// 5. OverlayAgentPicker
	m.agents = nil
	m.bootstrapLoaded = false
	m.comp.SetText("/new")
	_, _ = m.submitComposer()
	if m.overlay != OverlayAgentPicker || !m.agentsLoading {
		t.Fatalf("expected OverlayAgentPicker loading, overlay=%v loading=%v", m.overlay, m.agentsLoading)
	}
	assertLoadingBones("OverlayAgentPicker")
	m.Update(agentsLoadedMsg{hostGen: m.hostGen, err: errors.New("boom")})
	if m.agentsLoading {
		t.Fatal("expected agentsLoadedMsg error to clear agentsLoading")
	}

	// 6. OverlayModelPicker
	m.bootstrapLoaded = true
	m.agents = []AgentInfo{{ID: "codex", Label: "Codex", Ready: true}}
	m.models = nil
	m.comp.SetText("/model")
	_, _ = m.submitComposer()
	if m.overlay != OverlayModelPicker || !m.modelsLoading {
		t.Fatalf("expected OverlayModelPicker loading, overlay=%v loading=%v", m.overlay, m.modelsLoading)
	}
	assertLoadingBones("OverlayModelPicker")
	m.Update(modelsLoadedMsg{hostGen: m.hostGen, gen: m.openGen, agent: "codex", err: errors.New("boom")})
	if m.modelsLoading {
		t.Fatal("expected modelsLoadedMsg error to clear modelsLoading")
	}

	// 7. OverlayFilePicker keeps showing bones while m.filesLoading even when reply links exist.
	m.messages = []ChatMessage{{
		ID:   "a1",
		Role: "assistant",
		Text: "See [main.go](src/main.go#L12) for details.",
	}}
	m.comp.SetText("/files")
	_, _ = m.submitComposer()
	if m.overlay != OverlayFilePicker || !m.filesLoading {
		t.Fatalf("expected OverlayFilePicker loading, overlay=%v loading=%v", m.overlay, m.filesLoading)
	}
	assertLoadingBones("OverlayFilePicker with reply links")
	m.Update(fileListLoadedMsg{gen: m.fileGen, entries: []FileEntry{{Name: "other.go", RelativePath: "other.go"}}})
	if m.filesLoading {
		t.Fatal("expected fileListLoadedMsg to clear filesLoading")
	}
	afterFiles := ansi.Strip(m.View())
	if strings.Contains(afterFiles, "Loading… · Esc") || !strings.Contains(afterFiles, "src/main.go:12") {
		t.Fatalf("expected reply links after files finish loading, got:\n%s", afterFiles)
	}

	// 8. hubDisconnectedMsg clears all picker loading flags so skeletons never stall.
	m.accountsLoading = true
	m.orchOverviewLoading = true
	m.stashesLoading = true
	m.permissionsLoading = true
	m.agentsLoading = true
	m.modelsLoading = true
	m.filesLoading = true
	m.Update(hubDisconnectedMsg{hostGen: m.hostGen})
	if m.accountsLoading || m.orchOverviewLoading || m.stashesLoading || m.permissionsLoading || m.agentsLoading || m.modelsLoading || m.filesLoading {
		t.Fatal("expected hubDisconnectedMsg to clear all picker loading flags")
	}
}
