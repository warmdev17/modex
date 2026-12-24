package tui

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

func (m *Model) activeFloatingToast() (string, toastTone) {
	if m.noticeText != "" {
		if m.noticeIsErr {
			return m.noticeText, toastToneError
		}
		return m.noticeText, toastToneSuccess
	}
	if m.toast != "" {
		if m.hasToastTone {
			return m.toast, m.toastToneOverride
		}
		return m.toast, inferToastTone(m.toast)
	}
	if !m.connected && m.connErr != "" {
		msg := m.connErr
		if !m.isRemoteHost() && !m.localHostStarting && !strings.Contains(msg, "/host start") {
			msg += " (/host start)"
		}
		return msg, toastToneWarn
	}
	return "", toastToneSuccess
}

func (m *Model) View() string {
	w := m.width
	if w < 40 {
		w = 40
	}
	h := m.height
	if h < 12 {
		h = 12
	}
	pal := m.p()
	accent := pal.activeAccent(m.planMode)
	base := m.renderBaseView(w, h, accent)
	if toastText, tone := m.activeFloatingToast(); toastText != "" {
		minX, maxX := 0, w
		if m.overlay == OverlayNone && m.loadingThread == "" && (m.threadID != "" || m.activeOrchRunID != "") {
			if sideW := m.sidebarWidth(); sideW > 0 && w-sideW >= 24 {
				if m.isSidebarRight() {
					maxX = w - sideW
				} else {
					minX = sideW
				}
			}
		}
		toastBox := renderFloatingToastWithPalette(toastText, tone, max(16, maxX-minX), pal)
		base = overlayTopRightToastBounds(base, toastBox, w, h, minX, maxX)
	}
	return base
}

func (m *Model) renderBaseView(w, h int, accent lipgloss.Color) string {
	pal := m.p()

	if m.overlay != OverlayNone {
		if m.overlay == OverlayUsage {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderUsageModalWithPalette(m, w, h, accent, pal))
		}
		if m.overlay == OverlayCheckpointPreview {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderCheckpointPreviewModalWithPalette(m, w, h, accent, pal))
		}
		if m.overlay == OverlayFileViewer {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderFileViewerModalWithPalette(m, w, h, accent, pal))
		}
		if m.overlay == OverlayRenameSession {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderRenameSessionModalWithPalette(m, w, h, accent, pal))
		}
		if m.overlay == OverlayHostForm {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderHostFormModalWithPalette(m, w, h, accent, pal))
		}
		if m.overlay == OverlaySnippetForm {
			return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, renderSnippetFormModalWithPalette(m, w, h, accent, pal))
		}
		loading := (m.overlay == OverlaySessionPicker && m.isSessionsLoading()) ||
			(m.overlay == OverlayCheckpoints && m.checkpointsLoading && len(m.checkpoints) == 0 && m.checkpointsUnsupported == "" && strings.TrimSpace(m.ovFilter) == "") ||
			(m.overlay == OverlayFilePicker && m.filesLoading && len(m.fileEntries) == 0 && m.filesErr == "" && strings.TrimSpace(m.ovFilter) == "") ||
			(m.overlay == OverlayCloud && m.cloudLoading && m.cloudStatus == nil && m.cloudPendingCode == "")
		modal := renderModalOverlayStateWithPalette(m.overlayTitle(), m.ovFilter, m.activeOverlayOptions(), m.ovSelected, w, h, accent, pal, loading)
		return lipgloss.Place(w, h, lipgloss.Center, lipgloss.Center, modal)
	}

	if m.loadingThread != "" {
		return m.renderLoadingView(w, h, accent)
	}

	if m.activeOrchRunID != "" {
		return m.renderOrchRunView(w, h, accent)
	}

	if m.threadID == "" {
		return m.renderHomeView(w, h, accent)
	}

	// Strict 2-column layout when sidebar is open so prompt slab never overlaps sidebar.
	sideW := m.sidebarWidth()
	mainW := w - sideW
	if mainW < 24 {
		sideW = 0
		mainW = w
	}

	// 1. Borderless compact top HUD + subtle horizon separator (mainW wide).
	titleText := hubclient.SanitizeTerminalText(m.activeSessionTitle())
	agentInfo := m.findAgent(m.agentID)
	agentBadge := hubclient.SanitizeTerminalText(firstNonEmpty(agentInfo.Label, m.agentID, "agent"))
	modelName := modelDisplayName(m.modelID, m.models)
	if modelName != "" {
		agentBadge += " · " + modelName
	}
	connLabel := "◉"
	connFg := pal.Green
	if !m.connected {
		connLabel = "◉ reconnecting"
		connFg = pal.Yellow
	}
	rightHead := ""
	if m.cfg.ShowHeaderMeta {
		detailLabel := strings.ToUpper(string(m.detail))
		planTag := ""
		if m.planMode {
			planTag = lipgloss.NewStyle().Foreground(pal.PlanAccent).Bold(true).Render("PLAN  ")
		}
		agentActTag := ""
		if len(m.subagents) > 0 {
			if running := countRunningSubagents(m.subagents); running > 0 {
				agentActTag = lipgloss.NewStyle().Foreground(accent).Bold(true).Render(fmt.Sprintf("◈ %d running  ", running))
			} else {
				agentActTag = lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("◈ %d agents  ", len(m.subagents)))
			}
		}
		rightHead = lipgloss.NewStyle().Foreground(pal.Overlay0).Render(agentBadge+"  ") +
			agentActTag +
			planTag +
			lipgloss.NewStyle().Foreground(pal.Mauve).Render(detailLabel+"  ")
	}
	if m.isRemoteHost() {
		rightHead += lipgloss.NewStyle().Foreground(accent).Bold(true).Render("@"+hubclient.SanitizeTerminalText(m.activeHostName)+"  ")
	}
	rightHead += lipgloss.NewStyle().Foreground(connFg).Render(connLabel)
	rightW := lipgloss.Width(rightHead)
	maxLeft := mainW - rightW - 5
	if maxLeft < 8 {
		maxLeft = 8
	}
	leftHead := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("▲") + " " +
		lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render(ansi.Truncate(titleText, max(4, maxLeft-2), "…"))
	spacerW := mainW - lipgloss.Width(leftHead) - rightW - 4
	if spacerW < 1 {
		spacerW = 1
	}
	headLine := leftHead + strings.Repeat(" ", spacerW) + rightHead
	if lipgloss.Width(headLine) > mainW-4 {
		headLine = ansi.Truncate(headLine, max(4, mainW-4), "…")
	}
	headTop := lipgloss.NewStyle().Width(mainW).Padding(0, 2).MaxHeight(1).Render(headLine)
	headRule := lipgloss.NewStyle().Foreground(pal.Surface0).Width(mainW).Padding(0, 2).MaxHeight(1).Render(
		strings.Repeat("─", max(8, mainW-4)),
	)
	header := headTop + "\n" + headRule

	// 2. Bottom block inside mainW: optional popups, Horizon composer slab, calm telemetry footer.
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
		bottomParts = append(bottomParts, indentBlock(renderDecisionBannerWithPalette(&m.decisions[0], m.qIdx, m.qInput, cardW, accent, pal)))
	} else if m.searchActive {
		bottomParts = append(bottomParts, indentBlock(renderSearchBarWithPalette(m.searchQuery, m.searchMatchIdx, len(m.searchMatches), cardW, accent, pal)))
	} else if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
		var opts []PickerOption
		for _, f := range m.atFiles {
			opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopupWithPalette("Files", opts, m.atSelected, cardW, accent, pal)))
	} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
		var opts []PickerOption
		for _, s := range m.slashMatches {
			opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
		}
		bottomParts = append(bottomParts, indentBlock(renderInlinePopupWithPalette("Commands", opts, m.slashSel, cardW, accent, pal)))
	}

	placeholder := "Ask anything · @ file · / command"
	if m.stoppingTurn {
		placeholder = "Stopping turn… wait a moment to send next prompt"
	} else if m.activeTurn != "" {
		placeholder = "Turn running · type to steer or Esc to stop"
	}
	compView := m.comp.View(cardW, m.focus == FocusComposer, m.planMode, placeholder, m.attachments, m.buildComposerMeta(false))
	bottomParts = append(bottomParts, indentBlock(compView))

	wsFooter := ""
	if m.cfg.ShowWorkspacePath {
		wsFooter = m.displayWorkspace()
		if br := m.activeBranch(); br != "" && wsFooter != "" {
			wsFooter += ":" + br
		}
	}
	modeTag := m.renderQuietModeTag()
	footInnerW := max(12, mainW-4)
	kb := m.activeKeybinds()
	var footerText string
	if m.isBusy() {
		var statusParts []string
		if modeTag != "" {
			statusParts = append(statusParts, modeTag)
		}
		switch {
		case m.stoppingTurn:
			statusParts = append(statusParts, lipgloss.NewStyle().Foreground(pal.Yellow).Bold(true).Render("Stopping turn…"))
		case m.pendingTurn && m.activeTurn == "":
			statusParts = append(statusParts,
				lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("Sending prompt…"),
				lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("esc")+
					lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" interrupt"),
			)
		default:
			working := lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("Working")
			if !m.turnStartedAt.IsZero() {
				working += lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · " + formatElapsedShort(time.Since(m.turnStartedAt)))
			}
			statusParts = append(statusParts,
				working,
				lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("esc")+
					lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" interrupt"),
			)
		}
		pulseLeft := strings.Join(statusParts, "  ")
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
			hintRight = keyDisplayLabel(kb.Palette) + " palette · " + keyDisplayLabel(kb.ToggleSidebar) + " sidebar · " + keyDisplayLabel(kb.ToggleDetail) + " vibe/tech"
		}
		footLeftSpan := modeTag
		if wsFooter != "" {
			footLeftText := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(wsFooter, max(8, footInnerW/2-lipgloss.Width(modeTag)-3), "…"))
			if modeTag != "" {
				footLeftSpan = modeTag + lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · ") + footLeftText
			} else {
				footLeftSpan = footLeftText
			}
		}
		availRight := footInnerW - lipgloss.Width(footLeftSpan) - 2
		if hintRight != "" && availRight >= 12 {
			footRightSpan := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(hintRight, availRight, "…"))
			gap := footInnerW - lipgloss.Width(footLeftSpan) - lipgloss.Width(footRightSpan)
			if gap < 1 {
				gap = 1
			}
			footerText = footLeftSpan + strings.Repeat(" ", gap) + footRightSpan
		} else {
			footerText = ansi.Truncate(footLeftSpan, footInnerW, "…")
		}
	}
	footer := lipgloss.NewStyle().Width(mainW).Padding(0, 2).Render(footerText)

	bottomBlock := strings.Join(append(bottomParts, footer, ""), "\n")
	bottomH := lipgloss.Height(bottomBlock)

	bodyH := h - lipgloss.Height(header) - bottomH
	if bodyH < 3 {
		bodyH = 3
	}

	innerTranscriptW := mainW - 4
	if innerTranscriptW < 12 {
		innerTranscriptW = 12
	}
	transcript := m.renderTranscript(innerTranscriptW, bodyH, accent)
	clear(m.stepHitRows)
	clear(m.linkHitRows)
	m.lastSideW = sideW
	m.lastMainW = mainW
	m.lastBodyH = bodyH
	headerH := lipgloss.Height(header)
	for visIdx, k := range m.txCache.visStepKeys {
		if k != "" {
			m.stepHitRows[headerH+visIdx] = k
		}
	}
	for visIdx, hits := range m.txCache.visLineLinks {
		if len(hits) > 0 {
			m.linkHitRows[headerH+visIdx] = hits
		}
	}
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

func renderBoneBar(width int, boneBg lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	return lipgloss.NewStyle().Background(boneBg).Render(strings.Repeat(" ", width))
}

func renderBoneLine(width int, bg lipgloss.Color) string {
	return renderBoneLineWithPalette(width, bg, defaultTUIPalette())
}

func renderBoneLineWithPalette(width int, bg lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	if width <= 0 {
		return ""
	}
	st := lipgloss.NewStyle().Foreground(pal.Surface1)
	if bg != "" {
		st = st.Background(bg)
	}
	return st.Render(strings.Repeat("━", width))
}

func (m *Model) isHomeBootstrapping() bool {
	return !m.bootstrapLoaded && len(m.sessions) == 0 && len(m.agents) == 0
}

func (m *Model) renderHomeAgentDock(cardW int, accent lipgloss.Color) string {
	pal := m.p()
	if len(m.agents) == 0 && !m.bootstrapLoaded {
		widths := []int{10, 12, 11}
		pills := make([]string, 0, len(widths))
		for _, pw := range widths {
			if pal.Transparent {
				pills = append(pills, renderBoneLineWithPalette(pw, "", pal))
			} else {
				pills = append(pills, renderBoneBar(pw, pal.Surface0))
			}
		}
		row := ansi.Truncate(strings.Join(pills, "  "), cardW, "…")
		return lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(row)
	}
	pillInk := pal.contrastInk(accent, m.planMode)
	var pills []string
	if len(m.agents) == 0 {
		lbl := hubclient.SanitizeTerminalText(firstNonEmpty(m.agentID, "Select agent"))
		pills = append(pills, lipgloss.NewStyle().Foreground(pillInk).Background(accent).Bold(true).Render(" ● "+lbl+" "))
	} else {
		for _, ag := range m.agents {
			lbl := hubclient.SanitizeTerminalText(firstNonEmpty(ag.Label, ag.ID))
			switch {
			case ag.ID == m.agentID:
				pills = append(pills, lipgloss.NewStyle().Foreground(pillInk).Background(accent).Bold(true).Render(" ● "+lbl+" "))
			case ag.Ready:
				pills = append(pills, lipgloss.NewStyle().Foreground(pal.Subtext).Render(" ○ "+lbl+" "))
			default:
				pills = append(pills, lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · "+lbl+" "))
			}
		}
	}
	row := strings.Join(pills, " ")
	row = ansi.Truncate(row, cardW, "…")
	return lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(row)
}

func (m *Model) renderHomeView(w, h int, accent lipgloss.Color) string {
	pal := m.p()
	cardW := w - 8
	if cardW > 100 {
		cardW = 100
	}
	if cardW < 36 {
		cardW = w - 2
	}
	if cardW < 24 {
		cardW = 24
	}

	headerParts := []string{
		lipgloss.NewStyle().Width(cardW).Align(lipgloss.Center).Render(modexWordmarkWithPalette(accent, pal)),
		"",
		m.renderHomeAgentDock(cardW, accent),
		"",
	}
	headerLines := strings.Split(strings.Join(headerParts, "\n"), "\n")

	placeholder := "Ask anything · @ file · / command"
	if m.pendingTurn {
		placeholder = "Starting session…"
	}
	compCard := m.comp.View(cardW, m.focus == FocusComposer, m.planMode, placeholder, m.attachments, m.buildComposerMeta(true))

	kb := m.activeKeybinds()
	paletteKey := keyDisplayLabel(kb.Palette)
	wsShort := ""
	if m.cfg.ShowWorkspacePath {
		wsShort = m.displayWorkspace()
		if br := m.activeBranch(); br != "" && wsShort != "" {
			wsShort += ":" + br
		}
	}
	homeModeTag := m.renderQuietModeTag()
	visSessions := m.visibleSessions()
	rightInfo := ""
	if m.cfg.ShowFooterHints {
		rightInfo = paletteKey + " commands"
		if len(visSessions) > 0 {
			rightInfo = fmt.Sprintf("%s commands · /sessions (%d)", paletteKey, len(visSessions))
		}
	} else if len(visSessions) > 0 {
		rightInfo = fmt.Sprintf("/sessions (%d)", len(visSessions))
	}
	leftInfoSpan := homeModeTag
	if wsShort != "" {
		wsSpan := lipgloss.NewStyle().Foreground(pal.Subtext).Render(ansi.Truncate(wsShort, max(8, cardW/2-lipgloss.Width(homeModeTag)-3), "…"))
		if homeModeTag != "" {
			leftInfoSpan = homeModeTag + lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · ") + wsSpan
		} else {
			leftInfoSpan = wsSpan
		}
	}
	rightInfoSpan := ""
	if rightInfo != "" {
		rightInfoSpan = lipgloss.NewStyle().Foreground(pal.Overlay0).Render(rightInfo)
	}
	var infoRow string
	if rightInfoSpan == "" {
		infoRow = ansi.Truncate(leftInfoSpan, cardW, "…")
	} else if leftInfoSpan == "" {
		infoRow = rightInfoSpan
	} else if infoGap := cardW - lipgloss.Width(leftInfoSpan) - lipgloss.Width(rightInfoSpan); infoGap >= 2 {
		infoRow = leftInfoSpan + strings.Repeat(" ", infoGap) + rightInfoSpan
	} else if wsShort != "" {
		infoRow = ansi.Truncate(wsShort+" · "+rightInfo, cardW, "…")
	} else {
		infoRow = ansi.Truncate(rightInfo, cardW, "…")
	}

	restParts := []string{compCard, "", lipgloss.NewStyle().Width(cardW).Render(infoRow)}
	if m.cfg.ShowHomeRecent && h >= 22 {
		restParts = append(restParts, "", lipgloss.NewStyle().Foreground(pal.Overlay0).Bold(true).Width(cardW).Render("RECENT"))
		const recentRows = 3
		switch {
		case m.isHomeBootstrapping():
			titlePcts := []int{42, 32, 36}
			metaPcts := []int{16, 14, 18}
			bullet := lipgloss.NewStyle().Foreground(pal.Surface1).Render("  · ")
			for i := 0; i < recentRows; i++ {
				metaW := min(16, max(5, cardW*metaPcts[i]/100))
				titleW := min(40, max(8, cardW*titlePcts[i]/100))
				if 4+titleW+metaW+2 > cardW {
					titleW = max(4, cardW-metaW-6)
				}
				left := bullet + renderBoneLineWithPalette(titleW, "", pal)
				right := renderBoneLineWithPalette(metaW, "", pal)
				gap := max(1, cardW-lipgloss.Width(left)-lipgloss.Width(right))
				restParts = append(restParts, lipgloss.NewStyle().Width(cardW).Render(left+strings.Repeat(" ", gap)+right))
			}
		case len(visSessions) == 0:
			restParts = append(restParts,
				lipgloss.NewStyle().Foreground(pal.Overlay0).Width(cardW).Render(ansi.Truncate("  · No conversations in this workspace yet", cardW, "…")),
				"",
				"",
			)
		default:
			now := time.Now()
			limit := min(recentRows, len(visSessions))
			for i := 0; i < limit; i++ {
				s := visSessions[i]
				rel := formatRelativeTime(s.UpdatedAt, now)
				rightMeta := firstNonEmpty(ansi.Truncate(strings.TrimSpace(strings.ReplaceAll(hubclient.SanitizeTerminalText(s.Agent), "\n", " ")), max(4, cardW/3), "…"), "agent")
				if rel != "" {
					rightMeta = ansi.Truncate(rightMeta+" · "+rel, max(6, cardW/3+4), "…")
				}
				rightStyled := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(rightMeta)
				cleanTitle := strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(hubclient.SanitizeTerminalText(s.Title), "\n", " "), "\t", " "))
				availTitle := cardW - lipgloss.Width(rightStyled) - 5
				if availTitle < 4 {
					rightStyled = ""
					availTitle = max(4, cardW-4)
				}
				titleLeft := lipgloss.NewStyle().Foreground(pal.Subtext).Render("  · " + ansi.Truncate(cleanTitle, availTitle, "…"))
				gap := max(1, cardW-lipgloss.Width(titleLeft)-lipgloss.Width(rightStyled))
				restParts = append(restParts, lipgloss.NewStyle().Width(cardW).Render(titleLeft+strings.Repeat(" ", gap)+rightStyled))
			}
			for i := limit; i < recentRows; i++ {
				restParts = append(restParts, "")
			}
		}
	}
	restLines := strings.Split(strings.Join(restParts, "\n"), "\n")

	bodyH := h - 2
	if bodyH < 8 {
		bodyH = 8
	}
	baseLines := make([]string, 0, len(headerLines)+len(restLines))
	baseLines = append(baseLines, headerLines...)
	baseLines = append(baseLines, restLines...)

	leftPad := max(0, (w-cardW)/2)
	topPad := max(0, (bodyH-len(baseLines))/2)
	canvas := make([]string, bodyH)
	blankFull := strings.Repeat(" ", w)
	for i := range canvas {
		canvas[i] = blankFull
	}
	placeLine := func(y int, s string) {
		if y < 0 || y >= bodyH || s == "" {
			return
		}
		lw := lipgloss.Width(s)
		rightPad := max(0, w-leftPad-lw)
		canvas[y] = strings.Repeat(" ", leftPad) + s + strings.Repeat(" ", rightPad)
	}
	for i, bl := range baseLines {
		placeLine(topPad+i, bl)
	}

	// Inline popups (@Files, /Commands) overlay the Logo/Dock right above the composer
	// so the composer and RECENT stay pinned at fixed rows without shifting the layout.
	// Budget popup rows strictly inside compY so selected items never clip.
	compY := topPad + len(headerLines)
	availForPopup := compY
	var popupLines []string
	if availForPopup >= 2 {
		withRule := availForPopup >= 3
		overhead := 1
		if withRule {
			overhead = 2
		}
		maxPopupItems := min(6, max(1, availForPopup-overhead))
		if q, _, _, ok := m.comp.activeAtQuery(); ok && len(m.atFiles) > 0 && q == m.atQuery {
			var opts []PickerOption
			for _, f := range m.atFiles {
				opts = append(opts, PickerOption{Title: "@" + f.RelativePath})
			}
			if p := renderInlinePopupSizedWithPalette("Files", opts, m.atSelected, cardW, maxPopupItems, withRule, accent, pal); p != "" {
				popupLines = strings.Split(p, "\n")
			}
		} else if _, _, _, ok := m.comp.activeSlashQuery(); ok && len(m.slashMatches) > 0 {
			var opts []PickerOption
			for _, s := range m.slashMatches {
				opts = append(opts, PickerOption{Title: "/" + s.Name, Subtitle: s.Description})
			}
			if p := renderInlinePopupSizedWithPalette("Commands", opts, m.slashSel, cardW, maxPopupItems, withRule, accent, pal); p != "" {
				popupLines = strings.Split(p, "\n")
			}
		}
	}
	if len(popupLines) > 0 && compY > 0 {
		ovLines := popupLines
		if len(ovLines) > compY {
			ovLines = ovLines[len(ovLines)-compY:]
		}
		startY := compY - len(ovLines)
		for i, ol := range ovLines {
			placeLine(startY+i, ol)
		}
	}
	centerBody := strings.Join(canvas, "\n")

	var connDot string
	if m.isRemoteHost() {
		hostLbl := hubclient.SanitizeTerminalText(m.activeHostName)
		if !m.connected {
			connDot = lipgloss.NewStyle().Foreground(pal.Yellow).Render("◉ " + hostLbl + " · reconnecting")
		} else if m.pendingTurn {
			connDot = lipgloss.NewStyle().Foreground(accent).Render("● " + hostLbl + " · starting session…")
		} else {
			connDot = lipgloss.NewStyle().Foreground(pal.Green).Render("◉ " + hostLbl + " · " + firstNonEmpty(m.activeHostTransport, "ssh"))
		}
	} else {
		connDot = lipgloss.NewStyle().Foreground(pal.Green).Render("◉ synced")
		if !m.connected {
			connDot = lipgloss.NewStyle().Foreground(pal.Yellow).Render("◉ reconnecting")
		} else if m.pendingTurn {
			connDot = lipgloss.NewStyle().Foreground(accent).Render("● starting session…")
		}
	}
	footRight := ""
	if m.cfg.ShowFooterHints {
		footRight = keyDisplayLabel(kb.PasteClipboard) + " paste img · " + keyDisplayLabel(kb.ToggleDetail) + " vibe/tech · " + keyDisplayLabel(kb.ToggleSidebar) + " sidebar"
	}
	footInner := w - 4
	if footInner < 12 {
		footInner = 12
	}
	footerContent := connDot
	if footRight != "" {
		footRightStyled := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(footRight, footInner-lipgloss.Width(connDot)-2, "…"))
		fGap := footInner - lipgloss.Width(connDot) - lipgloss.Width(footRightStyled)
		if fGap < 1 {
			fGap = 1
		}
		footerContent = connDot + strings.Repeat(" ", fGap) + footRightStyled
	}
	footer := lipgloss.NewStyle().Width(w).Padding(0, 2).Render(footerContent)

	return lipgloss.JoinVertical(lipgloss.Left, centerBody, footer, "")
}

func (m *Model) overlayTitle() string {
	switch m.overlay {
	case OverlayPalette:
		return "Command Palette"
	case OverlayAgentPicker:
		return "New Chat — Choose Agent · Ctrl+S set default · Ctrl+X clear"
	case OverlaySessionPicker:
		return "Switch Conversation · Ctrl+R rename · Ctrl+X delete"
	case OverlayRenameSession:
		return "Rename Conversation"
	case OverlayCheckpoints:
		return "Checkpoints · Preview & Restore"
	case OverlayCheckpointPreview:
		return firstNonEmpty(m.checkpointPreviewTitle, "Checkpoint Preview")
	case OverlayPromptJump:
		return "Jump to Prompt · Loaded & Anchored"
	case OverlayModelPicker:
		return "Select Model · Ctrl+S set default · Ctrl+X clear"
	case OverlayModePicker:
		return "Select Mode"
	case OverlayEffortPicker:
		if len(m.thoughtOptions) > 0 {
			return "Select Thinking Level · Ctrl+S set default · Ctrl+X clear"
		}
		return "Select Reasoning Effort · Ctrl+S set default · Ctrl+X clear"
	case OverlayPlannerPicker:
		if m.orchChainStep == 2 {
			return "Orchestrator Planner (1/2 · Esc keep)"
		}
		return "Orchestrator Planner"
	case OverlayExecutorPicker:
		return "Orchestrator Executor (Esc keep)"
	case OverlayPermissionsPicker:
		if m.threadID == "" {
			return "Start Permissions"
		}
		return "Session Permissions"
	case OverlayAccountsPicker:
		return "Host Accounts & Sign-in"
	case OverlayStashPicker:
		return "Git Stashes"
	case OverlayOrchOverview:
		return "Orchestrator Roles & Runs"
	case OverlayConfirmAction:
		if m.confirmAction != nil {
			return firstNonEmpty(m.confirmAction.Title, "Confirm Action")
		}
		return "Confirm Action"
	case OverlayUsage:
		return "Usage & Quota Limits"
	case OverlayTheme:
		pal := m.p()
		return "UI Theme · " + pal.ThemeName + " (" + m.sharedCfg.ThemeMode + ")"
	case OverlayAccent:
		return "Global Accent · " + firstNonEmpty(m.sharedCfg.Accent, "theme")
	case OverlayKeys:
		if m.keyCaptureAction != "" {
			if a, ok := keyActionByID(m.keyCaptureAction); ok {
				return "Press new key for " + a.Title + " · Esc cancel · Backspace reset"
			}
		}
		return "TUI Keybindings · Enter rebind · Backspace reset"
	case OverlayHostPicker:
		return "Hosts · Enter connect · Ctrl+T test · Ctrl+A add · Ctrl+E edit · Ctrl+X del"
	case OverlayCloud:
		if m.cloudPendingCode != "" {
			return "Modex Cloud · Open URL & Confirm Code · Esc cancel"
		}
		if m.cloudStatus != nil && m.cloudStatus.SignedIn {
			who := "Signed in"
			if m.cloudStatus.Account != nil {
				who = firstNonEmpty(m.cloudStatus.Account.Email, m.cloudStatus.Account.DisplayName, who)
			}
			return "Modex Cloud · " + who
		}
		return "Modex Cloud · /cloud [status|login|link|refresh|logout]"
	case OverlayHostForm:
		return "Remote Host Profile"
	case OverlayWorkspacePicker:
		return "Remote Workspaces · /workspace <path>"
	case OverlaySnippetPicker:
		return "Snippets · Enter insert · Ctrl+A add · Ctrl+E edit · Ctrl+X del"
	case OverlaySnippetForm:
		return "Prompt Snippet"
	case OverlayFilePicker:
		if m.isRemoteHost() {
			return "Files · Enter view (read-only) · Tab @mention"
		}
		return "Files · Enter view · Ctrl+E $EDITOR · Tab @mention"
	case OverlayFileViewer:
		return hubclient.SanitizeTerminalText(firstNonEmpty(m.fileViewerRelPath, "File Viewer"))
	case OverlaySubagents:
		return m.subagentOverlayTitle()
	case OverlaySettings:
		if strings.TrimSpace(m.opts.ConfigPath) != "" {
			return "TUI Settings · " + shortenHome(m.opts.ConfigPath)
		}
		return "TUI Settings"
	default:
		return ""
	}
}

func (m *Model) renderLoadingView(w, h int, accent lipgloss.Color) string {
	pal := m.p()
	cardW := min(64, max(28, w-8))
	frame := spinnerFrames[m.spinnerIdx%len(spinnerFrames)]
	title := hubclient.SanitizeTerminalText(strings.TrimSpace(m.loadingTitle))
	if title == "" {
		title = "conversation"
	}
	headline := lipgloss.NewStyle().Foreground(accent).Bold(true).Render(frame+" ") +
		lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render(ansi.Truncate("Opening "+title+"…", cardW-4, "…"))

	ag := m.findAgent(m.loadingAgent)
	subParts := []string{}
	if lbl := hubclient.SanitizeTerminalText(firstNonEmpty(ag.Label, m.loadingAgent)); lbl != "" {
		subParts = append(subParts, lbl)
	}
	if !m.loadingStartedAt.IsZero() {
		subParts = append(subParts, formatElapsedShort(time.Since(m.loadingStartedAt)))
	}
	subParts = append(subParts, "loading conversation history")
	subline := lipgloss.NewStyle().Foreground(pal.Subtext).Render(ansi.Truncate(strings.Join(subParts, " · "), cardW, "…"))
	paletteKey := keyDisplayLabel(m.activeKeybinds().Palette)
	hintLine := lipgloss.NewStyle().Foreground(pal.Overlay0).Render("esc cancel · " + paletteKey + " palette")

	stack := strings.Join([]string{headline, "", subline, hintLine}, "\n")
	bodyH := max(8, h-1)
	centerBody := lipgloss.Place(w, bodyH, lipgloss.Center, lipgloss.Center, stack)

	var connDot string
	if m.isRemoteHost() {
		hostLbl := hubclient.SanitizeTerminalText(m.activeHostName)
		if !m.connected {
			connDot = lipgloss.NewStyle().Foreground(pal.Yellow).Render("● " + hostLbl + " · reconnecting")
		} else {
			connDot = lipgloss.NewStyle().Foreground(pal.Green).Render("● " + hostLbl + " · synced")
		}
	} else {
		connDot = lipgloss.NewStyle().Foreground(pal.Green).Render("● synced")
		if !m.connected {
			connDot = lipgloss.NewStyle().Foreground(pal.Yellow).Render("● reconnecting")
		}
	}
	footInner := max(12, w-4)
	wsRight := ""
	if m.cfg.ShowWorkspacePath {
		wsRight = ansi.Truncate(m.displayWorkspace(), max(8, footInner-lipgloss.Width(connDot)-2), "…")
	}
	footerLine := connDot
	if wsRight != "" {
		wsStyled := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(wsRight)
		fGap := max(1, footInner-lipgloss.Width(connDot)-lipgloss.Width(wsStyled))
		footerLine = connDot + strings.Repeat(" ", fGap) + wsStyled
	}
	footer := lipgloss.NewStyle().Width(w).Padding(0, 2).Render(footerLine)
	return lipgloss.JoinVertical(lipgloss.Left, centerBody, footer)
}

func (m *Model) currentModeDisplayLabel() string {
	if m.planMode {
		return "Plan"
	}
	for _, mo := range m.effectiveModeOptions() {
		if strings.EqualFold(mo.ID, m.mode) && strings.TrimSpace(mo.Label) != "" {
			return mo.Label
		}
	}
	if strings.TrimSpace(m.mode) != "" && !strings.EqualFold(m.mode, "default") {
		return firstNonEmpty(formatEffortLabel(m.mode), m.mode)
	}
	return "Default"
}

func (m *Model) renderQuietModeTag() string {
	pal := m.p()
	label := strings.TrimSpace(hubclient.SanitizeTerminalText(m.currentModeDisplayLabel()))
	if label == "" {
		return ""
	}
	if m.planMode {
		return lipgloss.NewStyle().Foreground(pal.PlanAccent).Bold(true).Render("● " + strings.ToLower(label))
	}
	return lipgloss.NewStyle().Foreground(pal.Overlay0).Render(strings.ToLower(label))
}
