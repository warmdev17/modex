package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

type orchStageState struct {
	role  string
	label string
	state string // pending | active | gate | done | failed | skipped
}

func formatOrchStatusLabelTUI(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "pending":
		return "Queued"
	case "planning":
		return "Planning"
	case "awaiting_plan_approval":
		return "Plan approval"
	case "implementing":
		return "Implementing"
	case "reviewing":
		return "Reviewing"
	case "deploying":
		return "Deploying"
	case "awaiting_deploy_approval":
		return "Deploy approval"
	case "awaiting_budget_approval":
		return "Budget approval"
	case "awaiting_decision", "waiting_decision":
		return "Waiting decision"
	case "completed":
		return "Completed"
	case "failed":
		return "Failed"
	case "cancelled":
		return "Cancelled"
	case "running":
		return "Running"
	default:
		if strings.TrimSpace(status) == "" {
			return "Unknown"
		}
		return strings.ReplaceAll(strings.TrimSpace(status), "_", " ")
	}
}

func orchStatusColorTUI(status string) lipgloss.Color {
	return orchStatusColorTUIWithPalette(status, defaultTUIPalette())
}

func orchStatusColorTUIWithPalette(status string, pal tuiPalette) lipgloss.Color {
	pal = pal.resolved()
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed":
		return pal.Green
	case "failed":
		return pal.Red
	case "cancelled":
		return pal.Overlay0
	case "awaiting_plan_approval":
		return pal.PlanAccent
	case "awaiting_budget_approval", "awaiting_decision", "waiting_decision":
		return pal.Yellow
	case "awaiting_deploy_approval":
		return pal.Accent
	default:
		return pal.Accent
	}
}

func formatCompactTokensTUI(total int64, estimated bool) string {
	prefix := ""
	if estimated {
		prefix = "~"
	}
	switch {
	case total >= 1_000_000:
		return fmt.Sprintf("%s%.1fM", prefix, float64(total)/1_000_000)
	case total >= 1_000:
		return fmt.Sprintf("%s%.1fk", prefix, float64(total)/1_000)
	default:
		return fmt.Sprintf("%s%d", prefix, total)
	}
}

func computeOrchStageStates(run *OrchRunSummary) []orchStageState {
	roles := []struct {
		role  string
		label string
	}{
		{"planner", "Plan"},
		{"implementer", "Implement"},
		{"reviewer", "Review"},
		{"deployer", "Deploy"},
	}
	out := make([]orchStageState, 0, len(roles))
	var activeSteps []OrchRunStep
	isTerminal := false
	activeRole := ""
	gateRole := ""
	if run != nil {
		activeSteps = run.Steps
		for i := len(run.Steps) - 1; i >= 0; i-- {
			if run.Steps[i].Role == "user" {
				activeSteps = run.Steps[i+1:]
				break
			}
		}
		isTerminal = orchRunIsTerminal(run.Status)
		switch run.Status {
		case "planning":
			activeRole = "planner"
		case "awaiting_plan_approval":
			gateRole = "planner"
		case "implementing":
			activeRole = "implementer"
		case "reviewing":
			activeRole = "reviewer"
		case "deploying":
			activeRole = "deployer"
		case "awaiting_deploy_approval":
			gateRole = "deployer"
		}
		if run.PendingGate != nil {
			switch run.PendingGate.Gate {
			case "plan_approval":
				gateRole = "planner"
			case "deploy_approval":
				gateRole = "deployer"
			}
		}
	}

	for _, item := range roles {
		role := item.role
		var latest *OrchRunStep
		for i := len(activeSteps) - 1; i >= 0; i-- {
			if strings.EqualFold(activeSteps[i].Role, role) {
				latest = &activeSteps[i]
				break
			}
		}
		skipped := run != nil && ((role == "planner" && run.Brief.SkipPlanner && latest == nil) ||
			(role == "deployer" && run.SkipDeployer && latest == nil) ||
			(latest != nil && strings.EqualFold(latest.Status, "skipped")))
		st := "pending"
		switch {
		case run == nil:
			st = "pending"
		case gateRole == role:
			st = "gate"
		case skipped:
			st = "skipped"
		case latest == nil:
			if activeRole == role {
				if run.Status == "failed" {
					st = "failed"
				} else {
					st = "active"
				}
			}
		case strings.EqualFold(latest.Status, "running") || strings.EqualFold(latest.Status, "waiting_decision"):
			if run.Status == "failed" {
				st = "failed"
			} else {
				st = "active"
			}
		case strings.EqualFold(latest.Status, "failed"):
			st = "failed"
		case strings.EqualFold(latest.Status, "completed"):
			if role == "reviewer" && strings.EqualFold(latest.Verdict, "changes_requested") && !isTerminal {
				st = "pending"
			} else {
				st = "done"
			}
		}
		out = append(out, orchStageState{role: role, label: item.label, state: st})
	}
	return out
}

func orchRunElapsedText(run *OrchRunSummary, now time.Time) string {
	if run == nil || run.CreatedAt <= 0 {
		return ""
	}
	nowMs := now.UnixMilli()
	if orchRunIsTerminal(run.Status) {
		endMs := run.FinishedAt
		if endMs <= run.CreatedAt {
			endMs = run.UpdatedAt
		}
		if endMs <= run.CreatedAt {
			return ""
		}
		return formatElapsedShort(time.Duration(endMs-run.CreatedAt) * time.Millisecond)
	}
	if nowMs < run.CreatedAt {
		return "0.0s"
	}
	return formatElapsedShort(time.Duration(nowMs-run.CreatedAt) * time.Millisecond)
}

func stepElapsedText(step OrchRunStep, now time.Time) string {
	if step.StartedAt <= 0 {
		return ""
	}
	if step.Status == "running" || step.Status == "waiting_decision" {
		d := time.Duration(max(int64(0), now.UnixMilli()-step.StartedAt)) * time.Millisecond
		return formatElapsedShort(d)
	}
	if step.FinishedAt > step.StartedAt {
		return formatElapsedShort(time.Duration(step.FinishedAt-step.StartedAt) * time.Millisecond)
	}
	return ""
}

func orchRoleTitle(role string) string {
	clean := strings.TrimSpace(hubclient.SanitizeTerminalText(role))
	if clean == "" {
		return "Step"
	}
	return strings.ToUpper(clean[:1]) + clean[1:]
}

func (m *Model) renderOrchRunView(w, h int, accent lipgloss.Color) string {
	pal := m.p()
	sideW := m.sidebarWidth()
	mainW := w - sideW
	if mainW < 24 {
		sideW = 0
		mainW = w
	}

	run := m.activeOrchRun()
	isPlanGate := run != nil && strings.HasPrefix(run.Status, "awaiting_") && run.PendingGate != nil && run.PendingGate.Gate == "plan_approval"
	runAccent := accent
	if m.orchReplanMode || isPlanGate {
		runAccent = pal.PlanAccent
	}

	// 1. Borderless compact top HUD + subtle horizon rule.
	titleRaw := "Orchestrator Run"
	if run != nil {
		titleRaw = firstNonEmpty(run.Title, run.Goal, run.ID)
	}
	titleText := singleLineTruncate(hubclient.SanitizeTerminalText(titleRaw), 0)
	statusLabel := "Loading"
	statusCol := runAccent
	var metaParts []string
	if run != nil {
		statusLabel = formatOrchStatusLabelTUI(run.Status)
		statusCol = orchStatusColorTUIWithPalette(run.Status, pal)
		if run.ReviewRound > 0 {
			maxRounds := run.MaxReviewRounds
			if maxRounds <= 0 {
				maxRounds = 3
			}
			metaParts = append(metaParts, fmt.Sprintf("R%d/%d", run.ReviewRound, maxRounds))
		}
		metaParts = append(metaParts, statusLabel)
	} else {
		metaParts = append(metaParts, statusLabel)
	}
	connLabel := "◉"
	connFg := pal.Green
	if !m.connected {
		connLabel = "◉ reconnecting"
		connFg = pal.Yellow
	}
	rightHead := ""
	if m.cfg.ShowHeaderMeta {
		rightHead = lipgloss.NewStyle().Foreground(statusCol).Bold(true).Render(strings.Join(metaParts, " · ")+"  ") +
			lipgloss.NewStyle().Foreground(pal.Mauve).Render("ORCH  ")
	}
	if m.isRemoteHost() {
		rightHead += lipgloss.NewStyle().Foreground(runAccent).Bold(true).Render("@"+hubclient.SanitizeTerminalText(m.activeHostName)+"  ")
	}
	rightHead += lipgloss.NewStyle().Foreground(connFg).Render(connLabel)
	availTitle := mainW - lipgloss.Width(rightHead) - 9
	if availTitle < 8 {
		availTitle = 8
	}
	leftHead := lipgloss.NewStyle().Foreground(runAccent).Bold(true).Render("◆") + " " +
		lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render(ansi.Truncate(titleText, availTitle, "…"))
	spacerW := mainW - lipgloss.Width(leftHead) - lipgloss.Width(rightHead) - 4
	if spacerW < 1 {
		spacerW = 1
	}
	headTop := lipgloss.NewStyle().Width(mainW).Padding(0, 2).MaxHeight(1).Render(
		ansi.Truncate(leftHead+strings.Repeat(" ", spacerW)+rightHead, max(8, mainW-4), "…"),
	)
	headRule := lipgloss.NewStyle().Foreground(pal.Surface0).Width(mainW).Padding(0, 2).MaxHeight(1).Render(
		strings.Repeat("─", max(8, mainW-4)),
	)
	header := headTop + "\n" + headRule
	headerH := lipgloss.Height(header)

	// 2. Bottom block: optional decisions/popups/notices + Horizon composer + telemetry footer.
	cardW := mainW - 4
	if cardW < 20 {
		cardW = mainW - 2
	}
	if cardW < 16 {
		cardW = 16
	}
	leftMargin := ""
	if mainW-cardW >= 4 {
		leftMargin = "  "
	} else if mainW-cardW >= 2 {
		leftMargin = " "
	}
	indentBlock := func(block string) string {
		if leftMargin == "" || block == "" {
			return block
		}
		lines := strings.Split(block, "\n")
		for i := range lines {
			lines[i] = leftMargin + lines[i]
		}
		return strings.Join(lines, "\n")
	}

	var bottomParts []string
	if len(m.decisions) > 0 {
		bottomParts = append(bottomParts, indentBlock(renderDecisionBannerWithPalette(&m.decisions[0], m.qIdx, m.qInput, cardW, runAccent, pal)))
	} else if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		var opts []PickerOption
		for _, f := range m.atFiles {
			opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopupWithPalette("Files", opts, m.atSelected, cardW, runAccent, pal)))
	} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		var opts []PickerOption
		for _, s := range m.slashMatches {
			opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopupWithPalette("Commands", opts, m.slashSel, cardW, runAccent, pal)))
	}

	isActive := run != nil && orchRunIsActive(run.Status)
	isExecuting := run != nil && orchRunIsExecuting(run.Status)
	isAwaitingGate := run != nil && strings.HasPrefix(run.Status, "awaiting_") && run.PendingGate != nil
	isTerminal := run != nil && orchRunIsTerminal(run.Status)

	kb := m.activeKeybinds()
	expandKey := keyDisplayLabel(kb.ToggleExpandStep)
	paletteKey := keyDisplayLabel(kb.Palette)
	sidebarKey := keyDisplayLabel(kb.ToggleSidebar)
	switchKey := keyDisplayLabel(kb.SwitchMode)

	placeholder := "Loading orchestrator run…"
	rightHint := ""
	if m.cfg.ShowFooterHints {
		rightHint = expandKey + " expand · " + paletteKey + " palette"
	}
	modeLabel := statusLabel
	switch {
	case run == nil:
		modeLabel = "Loading"
	case isAwaitingGate:
		placeholder = "/approve [note] · /revise <notes> · /reject · Esc stop"
		modeLabel = statusLabel
		if m.cfg.ShowFooterHints {
			rightHint = "/approve · /revise · /reject"
		}
	case isActive:
		placeholder = "Pipeline running · Esc stop · " + expandKey + " step · /orch"
		modeLabel = statusLabel
		if m.cfg.ShowFooterHints {
			rightHint = "esc stop · " + expandKey + " step"
		}
	case isTerminal:
		if m.orchReplanMode {
			modeLabel = "Re-plan"
			placeholder = "Send re-plan follow-up… · " + switchKey + " Direct · /retry"
		} else {
			modeLabel = "Direct"
			placeholder = "Send follow-up… · " + switchKey + " Re-plan · /step <n>"
		}
		if m.cfg.ShowFooterHints {
			rightHint = switchKey + " mode · " + expandKey + " step"
		}
	}

	spinnerFrame := ""
	if isExecuting || m.orchLoadingRunID != "" {
		spinnerFrame = spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	}
	compMeta := composerMeta{
		AgentLabel:    "Orchestrator",
		ModelLabel:    modeLabel,
		PlanMode:      m.orchReplanMode || isPlanGate,
		Busy:          isExecuting || m.orchLoadingRunID != "",
		SpinnerFrame:  spinnerFrame,
		BeamTick:      m.beamTick,
		RightHint:     rightHint,
		MinInputLines: 1,
		MaxInputLines: 4,
		Palette:       pal,
		Transparent:   m.cfg.TransparentPrompt,
	}
	compView := m.comp.View(cardW, m.focus == FocusComposer, compMeta.PlanMode, placeholder, m.attachments, compMeta)
	bottomParts = append(bottomParts, indentBlock(compView))

	// Telemetry footer inside mainW.
	wsFooter := ""
	if m.cfg.ShowWorkspacePath {
		wsFooter = m.displayWorkspace()
		if run != nil && strings.TrimSpace(run.Workspace) != "" {
			if m.isRemoteHost() {
				wsFooter = strings.TrimSpace(run.Workspace)
			} else {
				wsFooter = shortenHome(run.Workspace)
			}
		}
		if wsFooter != "" {
			if run != nil && strings.TrimSpace(run.WorktreeBranch) != "" {
				wsFooter += ":" + singleLineTruncate(hubclient.SanitizeTerminalText(run.WorktreeBranch), 0)
			} else if br := m.activeBranch(); br != "" {
				wsFooter += ":" + br
			}
		}
	}
	var modeTag string
	if isTerminal {
		if m.orchReplanMode {
			modeTag = lipgloss.NewStyle().Foreground(pal.PlanAccent).Bold(true).Render("● replan")
		} else {
			modeTag = lipgloss.NewStyle().Foreground(pal.Overlay0).Render("direct")
		}
	} else if isPlanGate {
		modeTag = lipgloss.NewStyle().Foreground(pal.PlanAccent).Bold(true).Render("● plan gate")
	} else {
		modeTag = lipgloss.NewStyle().Foreground(pal.Overlay0).Render("orchestrator")
	}
	footInnerW := max(12, mainW-4)
	var footerText string
	if isExecuting || (run == nil && m.orchLoadingRunID != "") {
		elapsed := orchRunElapsedText(run, time.Now())
		working := lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("Working")
		if elapsed != "" {
			working += lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · " + elapsed)
		}
		stopHint := lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("esc") +
			lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" stop")
		pulseLeft := working + "  " + stopHint
		availRight := footInnerW - lipgloss.Width(pulseLeft) - 2
		if wsFooter != "" && availRight >= 12 {
			hintRight := wsFooter
			footRightSpan := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(hintRight, availRight, "…"))
			gap := max(1, footInnerW-lipgloss.Width(pulseLeft)-lipgloss.Width(footRightSpan))
			footerText = pulseLeft + strings.Repeat(" ", gap) + footRightSpan
		} else {
			footerText = ansi.Truncate(pulseLeft, footInnerW, "…")
		}
	} else {
		hintRight := ""
		if m.cfg.ShowFooterHints {
			hintRight = paletteKey + " palette · " + sidebarKey + " sidebar · /home"
			if isAwaitingGate {
				hintRight = "/approve · /revise · /reject · esc stop"
			}
		} else if isAwaitingGate {
			hintRight = "/approve · /revise · /reject · esc stop"
		}
		footLeftSpan := modeTag
		if wsFooter != "" {
			footLeftText := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(wsFooter, max(8, footInnerW/2-lipgloss.Width(modeTag)-3), "…"))
			footLeftSpan = modeTag + lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · ") + footLeftText
		}
		availRight := footInnerW - lipgloss.Width(footLeftSpan) - 2
		if hintRight != "" && availRight >= 12 {
			footRightSpan := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(hintRight, availRight, "…"))
			gap := max(1, footInnerW-lipgloss.Width(footLeftSpan)-lipgloss.Width(footRightSpan))
			footerText = footLeftSpan + strings.Repeat(" ", gap) + footRightSpan
		} else {
			footerText = ansi.Truncate(footLeftSpan, footInnerW, "…")
		}
	}
	footer := lipgloss.NewStyle().Width(mainW).Padding(0, 2).Render(footerText)

	bottomBlock := strings.Join(append(bottomParts, footer, ""), "\n")
	bottomH := lipgloss.Height(bottomBlock)
	bodyH := h - headerH - bottomH
	if bodyH < 3 {
		bodyH = 3
	}

	innerW := mainW - 4
	if innerW < 12 {
		innerW = 12
	}

	allLines, stepKeys := m.buildOrchBodyLines(run, innerW, runAccent)
	vis, actualOffset := clampLines(allLines, m.scrollOffset, bodyH)
	m.scrollOffset = actualOffset
	clear(m.stepHitRows)
	clear(m.linkHitRows)
	m.lastSideW = sideW
	m.lastMainW = mainW
	startIdx := len(allLines) - actualOffset - len(vis)
	if startIdx < 0 {
		startIdx = 0
	}
	for visIdx := range vis {
		idx := startIdx + visIdx
		if idx >= 0 && idx < len(stepKeys) && stepKeys[idx] != "" {
			m.stepHitRows[headerH+visIdx] = stepKeys[idx]
		}
	}

	transcript := strings.Join(vis, "\n")
	mainPane := lipgloss.NewStyle().Width(mainW).Height(bodyH).MaxHeight(bodyH).Padding(0, 2).Render(transcript)
	mainCol := lipgloss.JoinVertical(lipgloss.Left, header, mainPane, bottomBlock)

	if sideW > 0 {
		sideH := lipgloss.Height(mainCol)
		if sideH < h {
			sideH = h
		}
		sidebar := renderSidebar(m, sideW, sideH)
		if m.isSidebarRight() {
			return lipgloss.JoinHorizontal(lipgloss.Top, mainCol, sidebar)
		}
		return lipgloss.JoinHorizontal(lipgloss.Top, sidebar, mainCol)
	}
	return mainCol
}

func (m *Model) buildOrchBodyLines(run *OrchRunSummary, innerW int, runAccent lipgloss.Color) ([]string, []string) {
	pal := m.p()
	var lines []string
	var stepKeys []string
	addLine := func(s string) {
		lines = append(lines, ansi.Truncate(s, innerW, "…"))
		stepKeys = append(stepKeys, "")
	}
	addStepHeader := func(stepID, s string) {
		lines = append(lines, ansi.Truncate(s, innerW, "…"))
		stepKeys = append(stepKeys, stepID)
	}
	addBorderedMarkdown := func(raw string, borderCol, mdAccent lipgloss.Color) {
		clean := hubclient.SanitizeTerminalText(strings.TrimSpace(raw))
		if clean == "" {
			return
		}
		bar := lipgloss.NewStyle().Foreground(borderCol).Render("┃ ")
		mdW := max(8, innerW-2)
		rendered := renderMarkdownWithPalette(clean, mdW, mdAccent, pal)
		for _, rl := range strings.Split(rendered, "\n") {
			addLine(bar + rl)
		}
	}

	if run == nil {
		if m.orchLoadingRunID != "" {
			addLine(lipgloss.NewStyle().Foreground(runAccent).Bold(true).Render("● Loading Orchestrator run…"))
			addLine("")
			for _, frac := range []int{68, 86, 54, 74} {
				addLine(renderBoneLineWithPalette(min(innerW, max(10, innerW*frac/100)), "", pal))
			}
		} else {
			addLine(lipgloss.NewStyle().Foreground(pal.Overlay0).Render("Select an Orchestrator run from /sessions or /orch."))
		}
		return lines, stepKeys
	}

	now := time.Now()
	// 1. Goal + Pipeline Progress Rail + Metadata
	goalClean := strings.TrimSpace(hubclient.SanitizeTerminalText(run.Goal))
	if goalClean != "" {
		goalLines := wrapLinesStrict(goalClean, innerW)
		if len(goalLines) > 6 {
			goalLines = append(goalLines[:5], ansi.Truncate(goalLines[5], max(4, innerW-1), "…"))
		}
		for _, gl := range goalLines {
			addLine(lipgloss.NewStyle().Foreground(pal.Text).Render(gl))
		}
		addLine("")
	}

	stages := computeOrchStageStates(run)
	segW := max(4, (innerW-(len(stages)-1))/len(stages))
	var barSegs []string
	var labelSegs []string
	for _, st := range stages {
		var col lipgloss.Color
		barChar := "─"
		lbl := st.label
		switch st.state {
		case "done":
			col = pal.Green
			barChar = "━"
		case "active":
			col = pal.Accent
			barChar = "━"
		case "gate":
			col = pal.Accent
			if st.role == "planner" {
				col = pal.PlanAccent
			}
			barChar = "━"
		case "failed":
			col = pal.Red
			barChar = "━"
		case "skipped":
			col = pal.Overlay0
			lbl += " (skip)"
		default:
			col = pal.Surface1
		}
		barSegs = append(barSegs, lipgloss.NewStyle().Foreground(col).Render(strings.Repeat(barChar, segW)))
		lblFg := col
		if st.state == "pending" {
			lblFg = pal.Overlay0
		}
		lblTrunc := ansi.Truncate(lbl, segW, "…")
		padR := max(0, segW-lipgloss.Width(lblTrunc))
		labelSegs = append(labelSegs, lipgloss.NewStyle().Foreground(lblFg).Render(lblTrunc)+strings.Repeat(" ", padR))
	}
	addLine(strings.Join(barSegs, " "))
	addLine(strings.Join(labelSegs, " "))

	var metaChips []string
	if run.WorktreeBranch != "" {
		metaChips = append(metaChips, "wt:"+singleLineTruncate(hubclient.SanitizeTerminalText(run.WorktreeBranch), 0))
	}
	if el := orchRunElapsedText(run, now); el != "" {
		metaChips = append(metaChips, el)
	}
	if run.TokenUsage.TotalTokens > 0 {
		tok := formatCompactTokensTUI(run.TokenUsage.TotalTokens, run.TokenUsage.Estimated) + " tok"
		if run.SoftTokenBudget > 0 {
			tok += "/" + formatCompactTokensTUI(run.SoftTokenBudget, false)
		}
		metaChips = append(metaChips, tok)
	}
	if run.SourceThreadID != "" {
		metaChips = append(metaChips, "/source chat")
	}
	if len(metaChips) > 0 {
		addLine(lipgloss.NewStyle().Foreground(pal.Overlay0).Render(strings.Join(metaChips, " · ")))
	}
	if strings.TrimSpace(run.WorktreeFallbackNote) != "" {
		for _, nl := range wrapLinesStrict(hubclient.SanitizeTerminalText(run.WorktreeFallbackNote), innerW) {
			addLine(lipgloss.NewStyle().Foreground(pal.Overlay0).Render(nl))
		}
	}

	// 2. Run Error Banner
	if errTxt := strings.TrimSpace(hubclient.SanitizeTerminalText(run.Error)); errTxt != "" {
		addLine("")
		errBar := lipgloss.NewStyle().Foreground(pal.Red).Render("┃ ")
		for idx, wl := range wrapLinesStrict("Error: "+errTxt, max(8, innerW-2)) {
			if idx == 0 && strings.HasPrefix(wl, "Error: ") {
				rest := strings.TrimPrefix(wl, "Error: ")
				addLine(errBar + lipgloss.NewStyle().Foreground(pal.Red).Bold(true).Render("Error: ") + lipgloss.NewStyle().Foreground(pal.Red).Render(rest))
				continue
			}
			addLine(errBar + lipgloss.NewStyle().Foreground(pal.Red).Render(wl))
		}
	}

	// 3. Completed Delivery Summary
	if run.Status == "completed" && strings.TrimSpace(run.FinalSummary) != "" {
		addLine("")
		addLine(lipgloss.NewStyle().Foreground(pal.Green).Bold(true).Render("✓ Delivery Summary"))
		addBorderedMarkdown(run.FinalSummary, pal.Green, pal.Green)
	}

	// 4. Explicit Approval Gate Card
	if strings.HasPrefix(run.Status, "awaiting_") && run.PendingGate != nil {
		gateCol := pal.Accent
		switch run.PendingGate.Gate {
		case "plan_approval":
			gateCol = pal.PlanAccent
		case "budget_approval":
			gateCol = pal.Yellow
		}
		addLine("")
		gateBar := lipgloss.NewStyle().Foreground(gateCol).Render("┃ ")
		gateTitle := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(run.PendingGate.Title, "Approval required")), 0)
		addLine(gateBar + lipgloss.NewStyle().Foreground(gateCol).Bold(true).Render("◆ "+gateTitle))
		gateBody := ""
		if run.PendingGate.Gate == "plan_approval" {
			gateBody = firstNonEmpty(run.PlanText, run.PendingGate.Summary)
		} else {
			gateBody = firstNonEmpty(run.PendingGate.Summary, run.PlanText)
		}
		if strings.TrimSpace(gateBody) != "" {
			addBorderedMarkdown(gateBody, gateCol, gateCol)
		}
		hints := "/approve [note]  ·  /revise <notes>  ·  /reject [reason]"
		if run.PendingGate.Gate == "budget_approval" {
			hints = "/approve  ·  /reject  ·  esc stop"
		}
		addLine(gateBar + lipgloss.NewStyle().Foreground(pal.Subtext).Render(hints))
	}

	// 5. Execution Timeline
	addLine("")
	agentCount := 0
	for _, s := range run.Steps {
		if s.Role != "user" {
			agentCount++
		}
	}
	timelineHead := lipgloss.NewStyle().Foreground(pal.Subtext).Bold(true).Render("EXECUTION TIMELINE")
	if agentCount > 0 {
		timelineHead += lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("  (%d %s · click or %s)", agentCount, pluralStep(agentCount), expandKeyLabel(m)))
	}
	addLine(timelineHead)

	if len(run.Steps) == 0 {
		addLine(lipgloss.NewStyle().Foreground(runAccent).Render("● ") +
			lipgloss.NewStyle().Foreground(pal.Subtext).Render("Starting multi-agent pipeline…"))
		return lines, stepKeys
	}

	stepNum := 0
	for _, step := range run.Steps {
		if step.Role == "user" {
			userBody := strings.TrimSpace(hubclient.SanitizeTerminalText(firstNonEmpty(step.Output, step.Summary)))
			if userBody == "" {
				continue
			}
			addLine("")
			quoteBar := lipgloss.NewStyle().Foreground(runAccent).Render("❯ ")
			for _, ul := range wrapLinesStrict(userBody, max(8, innerW-2)) {
				addLine(quoteBar + lipgloss.NewStyle().Foreground(pal.Text).Render(ul))
			}
			continue
		}

		stepNum++
		expanded := m.orchStepExpanded(step.ID)
		chev := "▸"
		if expanded {
			chev = "▾"
		}

		dotCol := pal.Overlay0
		switch step.Status {
		case "failed":
			dotCol = pal.Red
		case "waiting_decision":
			dotCol = pal.Yellow
		case "running":
			dotCol = runAccent
		case "completed", "skipped":
			if step.Verdict == "changes_requested" {
				dotCol = pal.Peach
			} else {
				dotCol = pal.Green
			}
		}

		roleLabel := orchRoleTitle(step.Role)
		if step.Round > 1 || (step.Round > 0 && (step.Role == "implementer" || step.Role == "reviewer")) {
			roleLabel += fmt.Sprintf(" R%d", step.Round)
		}
		agentMeta := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(step.AgentLabel, step.Agent)), 0)
		if mClean := singleLineTruncate(hubclient.SanitizeTerminalText(step.Model), 0); mClean != "" {
			agentMeta += " · " + mClean
		}
		if eClean := singleLineTruncate(hubclient.SanitizeTerminalText(step.Effort), 0); eClean != "" {
			agentMeta += " (" + eClean + ")"
		}
		if vClean := singleLineTruncate(hubclient.SanitizeTerminalText(step.Verdict), 0); vClean != "" {
			agentMeta += " [" + vClean + "]"
		}

		var rightMeta []string
		if dur := stepElapsedText(step, now); dur != "" {
			rightMeta = append(rightMeta, dur)
		} else if step.Status != "" {
			rightMeta = append(rightMeta, singleLineTruncate(hubclient.SanitizeTerminalText(step.Status), 0))
		}
		if step.Usage != nil && step.Usage.TotalTokens > 0 {
			rightMeta = append(rightMeta, formatCompactTokensTUI(step.Usage.TotalTokens, step.Usage.Estimated)+" tok")
		}

		leftHead := lipgloss.NewStyle().Foreground(dotCol).Render("● ") +
			lipgloss.NewStyle().Foreground(pal.Overlay0).Render(chev+" ") +
			lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render(fmt.Sprintf("[%d] %s", stepNum, roleLabel))
		if agentMeta != "" {
			leftHead += lipgloss.NewStyle().Foreground(pal.Subtext).Render(" · " + agentMeta)
		}
		rightHead := ""
		if len(rightMeta) > 0 {
			rightHead = lipgloss.NewStyle().Foreground(pal.Overlay0).Render(strings.Join(rightMeta, " · "))
		}
		availLeft := innerW - lipgloss.Width(rightHead) - 2
		if availLeft < 10 {
			rightHead = ""
			availLeft = innerW
		}
		leftTrunc := ansi.Truncate(leftHead, availLeft, "…")
		rowLine := leftTrunc
		if rightHead != "" {
			gap := max(1, innerW-lipgloss.Width(leftTrunc)-lipgloss.Width(rightHead))
			rowLine = leftTrunc + strings.Repeat(" ", gap) + rightHead
		}
		addStepHeader(step.ID, rowLine)

		if expanded {
			subBar := lipgloss.NewStyle().Foreground(pal.Surface1).Render("  │ ")
			if sErr := strings.TrimSpace(hubclient.SanitizeTerminalText(step.Error)); sErr != "" {
				for _, el := range wrapLinesStrict(sErr, max(8, innerW-4)) {
					addLine(subBar + lipgloss.NewStyle().Foreground(pal.Red).Render(el))
				}
			}
			bodyRaw := strings.TrimSpace(hubclient.SanitizeTerminalText(firstNonEmpty(step.Output, step.Summary)))
			if bodyRaw != "" {
				rendered := renderMarkdownWithPalette(bodyRaw, max(8, innerW-4), runAccent, pal)
				for _, ml := range strings.Split(rendered, "\n") {
					addLine(subBar + ml)
				}
			}
			if step.ThreadID != "" {
				addLine(subBar + lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("/step %d to open conversation", stepNum)))
			}
		}
	}

	return lines, stepKeys
}

func expandKeyLabel(m *Model) string {
	return keyDisplayLabel(m.activeKeybinds().ToggleExpandStep)
}
