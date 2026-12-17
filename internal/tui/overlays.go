package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

func builtInPaletteActions() []PaletteAction {
	return []PaletteAction{
		{ID: "new_chat", Title: "New chat session", Description: "Pick a ready runtime and start a fresh thread", Shortcut: "/new"},
		{ID: "go_home", Title: "Launch / Home screen", Description: "Return to welcome screen and agent switcher", Shortcut: "/home"},
		{ID: "switch_session", Title: "Switch conversation", Description: "Open another thread ordered by last used", Shortcut: "/sessions"},
		{ID: "switch_model", Title: "Switch model", Description: "Select runtime model for this session", Shortcut: "/model"},
		{ID: "switch_effort", Title: "Reasoning / thinking effort", Description: "Choose effort or Antigravity thinking level", Shortcut: "/effort"},
		{ID: "switch_mode", Title: "Switch mode", Description: "Toggle Plan mode or ACP/OpenCode session mode", Shortcut: "/mode"},
		{ID: "switch_planner", Title: "Orchestrator Planner", Description: "Select Antigravity Orchestrator planner model & effort", Shortcut: "/planner"},
		{ID: "switch_executor", Title: "Orchestrator Executor", Description: "Select Antigravity Orchestrator executor model & effort", Shortcut: "/executor"},
		{ID: "switch_permissions", Title: "Session permissions", Description: "Inspect or switch execution permission profile", Shortcut: "/permissions"},
		{ID: "accounts", Title: "Host Accounts & Sign-in", Description: "Manage Codex, Claude, OpenCode host accounts", Shortcut: "/accounts"},
		{ID: "orch", Title: "Orchestrator Roles & Runs", Description: "Inspect role routing & pipeline runs", Shortcut: "/orch"},
		{ID: "stash", Title: "Git Stashes", Description: "Save, pop, apply, or drop workspace stashes", Shortcut: "/stash"},
		{ID: "takeover", Title: "Take over session", Description: "Claim active writer ownership on this session", Shortcut: "/takeover"},
		{ID: "update", Title: "Host Release Update", Description: "Check or apply signed modex-host updates", Shortcut: "/update"},
		{ID: "load_older", Title: "Load earlier messages", Description: "Fetch older conversation history via next_cursor", Shortcut: "/older"},
		{ID: "show_usage", Title: "Usage & quota limits", Description: "Inspect context window and provider rate limits", Shortcut: "/usage"},
		{ID: "paste_clipboard", Title: "Paste image or text from clipboard", Description: "Attach clipboard screenshot or file path (/paste or /attach)", Shortcut: "Ctrl+V"},
		{ID: "toggle_detail", Title: "Toggle Vibe / Tech detail", Description: "Show compact summary vs full tool commands/paths", Shortcut: "Ctrl+D"},
		{ID: "toggle_sidebar", Title: "Toggle cockpit sidebar", Description: "Show/hide Sessions, Workers & Worktrees", Shortcut: "Ctrl+B"},
		{ID: "copy_last", Title: "Copy last assistant reply", Description: "Write last assistant reply via SSH-safe OSC 52", Shortcut: "Ctrl+Y"},
		{ID: "stop_turn", Title: "Stop active turn", Description: "Interrupt in-flight generation", Shortcut: "Esc"},
		{ID: "quit", Title: "Quit Modex TUI", Description: "Detach Hub cleanly without stopping host agents", Shortcut: "Ctrl+C"},
	}
}

func fuzzyMatchScore(query, target string) (bool, int) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true, 100
	}
	t := strings.ToLower(target)
	if strings.HasPrefix(t, q) {
		return true, 1000 - len(t)
	}
	if idx := strings.Index(t, q); idx >= 0 {
		return true, 600 - idx*4 - len(t)
	}
	qr := []rune(q)
	tr := []rune(t)
	qi := 0
	firstMatch := -1
	lastMatch := 0
	for i, r := range tr {
		if r == qr[qi] {
			if firstMatch < 0 {
				firstMatch = i
			}
			lastMatch = i
			qi++
			if qi == len(qr) {
				return true, 250 - (lastMatch - firstMatch) - firstMatch
			}
		}
	}
	return false, 0
}

func filterPaletteActions(actions []PaletteAction, query string) []PaletteAction {
	type ranked struct {
		action PaletteAction
		score  int
	}
	var matches []ranked
	for _, a := range actions {
		ok1, s1 := fuzzyMatchScore(query, a.Title)
		ok2, s2 := fuzzyMatchScore(query, a.Description+" "+a.Shortcut)
		if !ok1 && !ok2 {
			continue
		}
		best := s1
		if !ok1 || s2 > best {
			best = s2
		}
		matches = append(matches, ranked{action: a, score: best})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})
	out := make([]PaletteAction, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.action)
	}
	return out
}

func filterPickerOptions(options []PickerOption, query string) []PickerOption {
	if strings.TrimSpace(query) == "" {
		return options
	}
	type ranked struct {
		opt   PickerOption
		score int
	}
	var matches []ranked
	for _, o := range options {
		ok1, s1 := fuzzyMatchScore(query, o.Title)
		ok2, s2 := fuzzyMatchScore(query, o.Subtitle+" "+o.Badge)
		if !ok1 && !ok2 {
			continue
		}
		best := s1
		if !ok1 || s2 > best {
			best = s2
		}
		matches = append(matches, ranked{opt: o, score: best})
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	out := make([]PickerOption, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.opt)
	}
	return out
}

func renderModalOverlay(title, filter string, items []PickerOption, selected, termWidth, maxHeight int, accent lipgloss.Color) string {
	modalW := termWidth - 6
	if modalW > 96 {
		modalW = 96
	}
	if termWidth < 40 {
		modalW = max(24, termWidth-2)
	} else if modalW < 36 {
		modalW = 36
	}
	innerW := modalW - 4

	titleLeft := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Bold(true).Render(hubclient.SanitizeTerminalText(title))
	titleRight := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorSurface0).Render("Enter · Esc")
	titleGap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if titleGap < 1 {
		avail := innerW - lipgloss.Width(titleRight) - 2
		if avail < 10 {
			avail = 10
		}
		titleLeft = lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Bold(true).Render(ansi.Truncate(hubclient.SanitizeTerminalText(title), avail, "…"))
		titleGap = innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
		if titleGap < 1 {
			titleGap = 1
		}
	}
	titleBar := titleLeft + lipgloss.NewStyle().Background(colorSurface0).Render(strings.Repeat(" ", titleGap)) + titleRight
	modalBlank := lipgloss.NewStyle().Background(colorSurface0).Width(innerW).Render("")
	rowInnerW := innerW - 2
	if rowInnerW < 10 {
		rowInnerW = 10
	}
	filterReplacer := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")
	cleanFilter := filterReplacer.Replace(hubclient.SanitizeTerminalText(filter))
	cleanFilter = ansi.Truncate(cleanFilter, max(4, rowInnerW-3), "…")
	filterBar := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle).Width(innerW).Padding(0, 1).Render("> " + cleanFilter + "_")

	hasAnySubtitle := false
	maxTitleW := 0
	for _, opt := range items {
		if strings.TrimSpace(opt.Subtitle) != "" {
			hasAnySubtitle = true
		}
		tw := ansi.StringWidth("▸ " + singleLineTruncate(hubclient.SanitizeTerminalText(opt.Title), 0))
		if tw > maxTitleW {
			maxTitleW = tw
		}
	}

	maxRows := maxHeight - 9
	if hasAnySubtitle {
		maxRows = maxHeight - 11
	}
	if maxRows < 4 {
		maxRows = 4
	}
	if maxRows > 14 {
		maxRows = 14
	}

	titleColW := maxTitleW
	if hasAnySubtitle {
		if titleColW < 18 {
			titleColW = min(rowInnerW, 18)
		}
		if capW := rowInnerW * 42 / 100; titleColW > capW {
			titleColW = capW
		}
	}

	if len(items) > 0 && selected >= len(items) {
		selected = len(items) - 1
	}
	var listLines []string
	if len(items) == 0 {
		listLines = append(listLines, lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorSurface0).Width(innerW).Padding(0, 1).Render("No matching items."))
	} else {
		start := 0
		if selected >= maxRows {
			start = selected - maxRows + 1
		}
		end := start + maxRows
		if end > len(items) {
			end = len(items)
		}
		for i := start; i < end; i++ {
			opt := items[i]
			prefix := "  "
			fg := colorText
			bg := colorSurface0
			subFg := colorOverlay0
			badgeFg := colorOverlay0
			if opt.Disabled {
				fg = colorOverlay0
			}
			if i == selected {
				prefix = "▸ "
				fg = colorCrust
				bg = accent
				subFg = colorCrust
				badgeFg = colorCrust
				if opt.Disabled {
					bg = colorSurface1
					fg = colorSubtext
					subFg = colorSubtext
					badgeFg = colorSubtext
				}
			}

			badgeText := ansi.Truncate(singleLineTruncate(hubclient.SanitizeTerminalText(opt.Badge), 0), 32, "…")
			badgeSpan := ""
			badgeW := 0
			if badgeText != "" && rowInnerW > ansi.StringWidth(badgeText)+10 {
				badgeSpan = lipgloss.NewStyle().Foreground(badgeFg).Background(bg).Render(badgeText)
				badgeW = lipgloss.Width(badgeSpan)
			}
			availLeft := rowInnerW
			if badgeW > 0 {
				availLeft = rowInnerW - badgeW - 2
			}

			rawTitle := prefix + singleLineTruncate(hubclient.SanitizeTerminalText(opt.Title), 0)
			rawSub := singleLineTruncate(hubclient.SanitizeTerminalText(opt.Subtitle), 0)
			titleStyle := lipgloss.NewStyle().Foreground(fg).Background(bg)
			if i == selected {
				titleStyle = titleStyle.Bold(true)
			}

			var leftSpan string
			if rawSub != "" && availLeft >= titleColW+10 {
				tText := ansi.Truncate(rawTitle, titleColW, "…")
				padW := max(0, titleColW-ansi.StringWidth(tText))
				subBudget := max(6, availLeft-titleColW-2)
				sText := ansi.Truncate(rawSub, subBudget, "…")
				leftSpan = titleStyle.Render(tText) +
					lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", padW+2)) +
					lipgloss.NewStyle().Foreground(subFg).Background(bg).Render(sText)
			} else {
				leftSpan = titleStyle.Render(ansi.Truncate(rawTitle, max(6, availLeft), "…"))
			}

			renderedRow := leftSpan
			if badgeW > 0 {
				gap := rowInnerW - lipgloss.Width(leftSpan) - badgeW
				if gap < 1 {
					gap = 1
				}
				renderedRow = leftSpan + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", gap)) + badgeSpan
			}

			rowStyle := lipgloss.NewStyle().Foreground(fg).Background(bg).Width(innerW).Padding(0, 1)
			listLines = append(listLines, rowStyle.Render(renderedRow))
		}
	}

	content := titleBar + "\n" + modalBlank + "\n" + filterBar + "\n" + modalBlank + "\n" + strings.Join(listLines, "\n")
	if hasAnySubtitle {
		divider := lipgloss.NewStyle().Foreground(colorSurface1).Background(colorSurface0).Width(innerW).Render(strings.Repeat("─", innerW))
		desc := " "
		if len(items) > 0 && selected >= 0 && selected < len(items) {
			if cleanSub := strings.TrimSpace(singleLineTruncate(hubclient.SanitizeTerminalText(items[selected].Subtitle), 0)); cleanSub != "" {
				desc = ansi.Truncate(cleanSub, max(10, rowInnerW), "…")
			}
		}
		descBar := lipgloss.NewStyle().Foreground(colorSubtext).Background(colorMantle).Width(innerW).Padding(0, 1).Render(desc)
		content += "\n" + divider + "\n" + descBar
	}

	box := lipgloss.NewStyle().
		Background(colorSurface0).
		Foreground(colorText).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorSurface1).
		BorderBackground(colorSurface0).
		Padding(1, 2).
		Width(modalW)
	return box.Render(content)
}

func renderFloatingNotice(text string, isErr bool, width int) string {
	clean := strings.TrimSpace(singleLineTruncate(hubclient.SanitizeTerminalText(text), 0))
	if clean == "" {
		return ""
	}
	boxW := min(width, 78)
	if boxW < 24 {
		boxW = max(16, width)
	}
	innerW := max(10, boxW-4)
	borderFg := colorBlue
	icon := "ℹ"
	if isErr {
		borderFg = colorYellow
		icon = "⚠"
	}
	prefix := icon + " "
	wrapped := wrapLinesStrict(prefix+clean, innerW)
	if len(wrapped) > 2 {
		wrapped = append(wrapped[:1], ansi.Truncate(strings.Join(wrapped[1:], " "), max(4, innerW), "…"))
	}
	styled := make([]string, len(wrapped))
	for i, line := range wrapped {
		if i == 0 && strings.HasPrefix(line, prefix) {
			styled[i] = lipgloss.NewStyle().Foreground(borderFg).Background(colorSurface0).Bold(true).Render(prefix) +
				lipgloss.NewStyle().Foreground(colorText).Background(colorSurface0).Render(strings.TrimPrefix(line, prefix))
		} else {
			styled[i] = lipgloss.NewStyle().Foreground(colorText).Background(colorSurface0).Render(line)
		}
	}
	return lipgloss.NewStyle().
		Background(colorSurface0).
		Foreground(colorText).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderFg).
		BorderBackground(colorSurface0).
		Padding(0, 1).
		Width(boxW - 2).
		Render(strings.Join(styled, "\n"))
}

func renderInlinePopup(title string, items []PickerOption, selected, width int, accent lipgloss.Color) string {
	if len(items) == 0 {
		return ""
	}
	maxItems := 6
	if len(items) < maxItems {
		maxItems = len(items)
	}
	start := 0
	if selected >= maxItems {
		start = selected - maxItems + 1
	}
	end := start + maxItems
	if end > len(items) {
		end = len(items)
	}
	header := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Bold(true).Width(width).Padding(0, 1).Render(title)
	rows := []string{header}
	for i := start; i < end; i++ {
		opt := items[i]
		fg := colorText
		bg := colorSurface0
		prefix := "  "
		if i == selected {
			fg = colorCrust
			bg = accent
			prefix = "▸ "
		}
		line := prefix + hubclient.SanitizeTerminalText(opt.Title)
		if opt.Subtitle != "" {
			line += "  — " + hubclient.SanitizeTerminalText(opt.Subtitle)
		}
		rows = append(rows, lipgloss.NewStyle().Foreground(fg).Background(bg).Width(width).Padding(0, 1).Render(ansi.Truncate(line, width-2, "…")))
	}
	return strings.Join(rows, "\n")
}

func renderDecisionBanner(d *DecisionItem, qIdx int, qInput string, width int, accent lipgloss.Color) string {
	if d == nil {
		return ""
	}
	bar := lipgloss.NewStyle().Foreground(colorYellow).Background(colorMantle).Render("┃ ")
	innerW := width - 3
	if innerW < 12 {
		innerW = 12
	}
	var lines []string
	lines = append(lines, lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render("Decision required · "+hubclient.SanitizeTerminalText(firstNonEmpty(d.Reason, d.Method))))
	if d.Command != "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(colorPeach).Render("  $ "+ansi.Truncate(d.Command, innerW-6, "…")))
	}
	for _, ex := range d.Extra {
		lines = append(lines, lipgloss.NewStyle().Foreground(colorSubtext).Render("  "+ansi.Truncate(ex, innerW-4, "…")))
	}
	if len(d.Questions) > 0 && qIdx < len(d.Questions) {
		q := d.Questions[qIdx]
		qHeader := hubclient.SanitizeTerminalText(q.Question)
		if len(d.Questions) > 1 {
			qHeader = fmt.Sprintf("(%d/%d) %s", qIdx+1, len(d.Questions), qHeader)
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(colorText).Render("  "+ansi.Truncate(qHeader, innerW-4, "…")))
		for i, o := range q.Options {
			if i >= 5 {
				break
			}
			lines = append(lines, lipgloss.NewStyle().Foreground(accent).Render(fmt.Sprintf("  [%d] %s", i+1, ansi.Truncate(hubclient.SanitizeTerminalText(o.Label), innerW-10, "…"))))
		}
		promptHint := "  Type number or custom text, Enter to submit, Esc/c to cancel: "
		if len(q.Options) > 0 && q.AllowOther != nil && !*q.AllowOther {
			promptHint = "  Pick option number, Enter to submit, Esc/c to cancel: "
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(colorOverlay0).Render(promptHint+hubclient.SanitizeTerminalText(qInput)+"_"))
	} else {
		lines = append(lines, lipgloss.NewStyle().Foreground(colorSubtext).Render("  Press [a] accept · [d] decline · [c] cancel"))
	}
	rowStyle := lipgloss.NewStyle().Background(colorMantle).Width(width - 2)
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, bar+rowStyle.Render(l))
	}
	return strings.Join(out, "\n")
}

func renderSidebar(m *Model, width, height int) string {
	if width < 22 || height < 6 {
		return ""
	}
	innerW := width - 2
	sectionTitle := func(title string) string {
		return lipgloss.NewStyle().Foreground(colorSubtext).Bold(true).Width(innerW).Render(title)
	}
	muted := func(text string) string {
		return lipgloss.NewStyle().Foreground(colorOverlay0).Width(innerW).Render(ansi.Truncate(text, innerW, "…"))
	}

	now := time.Now()
	var lines []string
	lines = append(lines, "")
	lines = append(lines, sectionTitle("SESSIONS"))
	if len(m.sessions) == 0 {
		lines = append(lines, muted("  (none yet · /new)"))
	} else {
		limit := 6
		if len(m.sessions) < limit {
			limit = len(m.sessions)
		}
		for i := 0; i < limit; i++ {
			s := m.sessions[i]
			mark := "  "
			fg := colorText
			if s.ID == m.threadID {
				mark = "▸ "
				fg = activeAccent(m.planMode)
			}
			rel := formatRelativeTime(s.UpdatedAt, now)
			suffix := hubclient.SanitizeTerminalText(s.Agent)
			if rel != "" {
				suffix += " · " + rel
			}
			availTitle := innerW - lipgloss.Width(mark) - lipgloss.Width(suffix) - 2
			if availTitle < 6 {
				row := mark + hubclient.SanitizeTerminalText(s.Title)
				lines = append(lines, lipgloss.NewStyle().Foreground(fg).Width(innerW).Render(ansi.Truncate(row, innerW, "…")))
				continue
			}
			left := lipgloss.NewStyle().Foreground(fg).Render(ansi.Truncate(mark+hubclient.SanitizeTerminalText(s.Title), innerW-lipgloss.Width(suffix)-1, "…"))
			right := lipgloss.NewStyle().Foreground(colorOverlay0).Render(suffix)
			gap := innerW - lipgloss.Width(left) - lipgloss.Width(right)
			if gap < 1 {
				gap = 1
			}
			lines = append(lines, left+strings.Repeat(" ", gap)+right)
		}
	}

	lines = append(lines, "", sectionTitle("USAGE"))
	lines = append(lines, renderSidebarUsageLines(m, innerW, muted)...)

	lines = append(lines, "", sectionTitle("WORKERS"))
	if len(m.workers) == 0 {
		lines = append(lines, muted("  (no background workers)"))
	} else {
		limit := 4
		if len(m.workers) < limit {
			limit = len(m.workers)
		}
		for i := 0; i < limit; i++ {
			w := m.workers[i]
			label := hubclient.SanitizeTerminalText(firstNonEmpty(w.Role, w.Agent) + " " + string(w.Status))
			lines = append(lines, lipgloss.NewStyle().Foreground(statusColor(w.Status)).Width(innerW).Render("  "+ansi.Truncate(label, innerW-2, "…")))
		}
	}

	lines = append(lines, "", sectionTitle("WORKTREES"))
	if len(m.worktrees) == 0 {
		lines = append(lines, muted("  (single workspace)"))
	} else {
		limit := 4
		if len(m.worktrees) < limit {
			limit = len(m.worktrees)
		}
		for i := 0; i < limit; i++ {
			wt := m.worktrees[i]
			flag := "clean"
			if wt.Dirty {
				flag = "dirty"
			}
			name := hubclient.SanitizeTerminalText(firstNonEmpty(wt.Branch, wt.WorktreeID, "main"))
			lines = append(lines, lipgloss.NewStyle().Foreground(statusColor(flag)).Width(innerW).Render("  "+ansi.Truncate(name+" · "+flag, innerW-2, "…")))
		}
	}

	for len(lines) < height {
		lines = append(lines, strings.Repeat(" ", innerW))
	}
	if len(lines) > height {
		lines = lines[:height]
	}

	sep := lipgloss.NewStyle().Foreground(colorSurface1).Render("│ ")
	out := make([]string, height)
	for i := 0; i < height; i++ {
		line := lines[i]
		lineW := lipgloss.Width(line)
		if lineW > innerW {
			line = ansi.Truncate(line, innerW, "…")
			lineW = lipgloss.Width(line)
		}
		pad := ""
		if lineW < innerW {
			pad = strings.Repeat(" ", innerW-lineW)
		}
		out[i] = sep + line + pad
	}
	return strings.Join(out, "\n")
}

func renderSidebarUsageLines(m *Model, innerW int, muted func(string) string) []string {
	u := m.usage
	if u == nil {
		if m.usageLoading {
			return []string{muted("  (loading usage…)")}
		}
		return []string{muted("  (type /usage to load)")}
	}

	var out []string
	if u.ContextTokens != nil && u.ContextWindow != nil && *u.ContextWindow > 0 {
		usedPct := clampPercent(float64(*u.ContextTokens) / float64(*u.ContextWindow) * 100)
		pctInt := int(math.Round(usedPct))
		remColor := remainingQuotaColor(100 - usedPct)
		leftText := fmt.Sprintf("  Context %d%%", pctInt)
		rightBar := renderMiniBar(usedPct, 8, remColor, "")
		if innerW >= lipgloss.Width(leftText)+lipgloss.Width(rightBar)+2 {
			gap := innerW - lipgloss.Width(leftText) - lipgloss.Width(rightBar)
			out = append(out, lipgloss.NewStyle().Foreground(colorText).Render(leftText)+strings.Repeat(" ", gap)+rightBar)
		} else {
			out = append(out, lipgloss.NewStyle().Foreground(colorText).Width(innerW).Render(ansi.Truncate(leftText, innerW, "…")))
		}
	}

	if len(u.Groups) > 0 {
		limit := len(u.Groups)
		if limit > 2 {
			limit = 2
		}
		for i := 0; i < limit; i++ {
			g := u.Groups[i]
			out = append(out, formatCompactSidebarGroup(shortQuotaGroupHeader(g.Name), g.Primary, g.Secondary, innerW)...)
		}
	} else if u.Primary != nil || u.Secondary != nil {
		label := "Quota"
		if strings.TrimSpace(u.PlanType) != "" {
			label = ansi.Truncate(u.PlanType, innerW-2, "…")
		}
		out = append(out, formatCompactSidebarGroup(label, u.Primary, u.Secondary, innerW)...)
	}

	if len(out) == 0 && u.TotalTokens != nil {
		out = append(out, lipgloss.NewStyle().Foreground(colorSubtext).Width(innerW).Render(ansi.Truncate("  Tokens "+formatTokenCount(*u.TotalTokens), innerW, "…")))
	}
	if len(out) == 0 {
		out = append(out, muted("  (no quota data · /usage)"))
	}
	return out
}

func formatCompactSidebarGroup(label string, primary, secondary *RateLimitWindow, innerW int) []string {
	var rows []string
	barW := min(10, max(5, innerW-12))
	appendWin := func(defLabel string, w *RateLimitWindow) {
		if w == nil || w.UsedPercent == nil {
			return
		}
		rem := clampPercent(100 - *w.UsedPercent)
		fg := remainingQuotaColor(rem)
		wLbl := formatWindowDurationLabel(w.WindowDurationMins, defLabel)
		prefix := lipgloss.NewStyle().Foreground(colorSubtext).Render(fmt.Sprintf("  %-3s ", wLbl))
		bar := renderMiniBar(rem, barW, fg, "")
		pct := lipgloss.NewStyle().Foreground(fg).Render(fmt.Sprintf(" %3d%%", int(math.Round(rem))))
		rows = append(rows, ansi.Truncate(prefix+bar+pct, innerW, "…"))
	}
	if primary != nil || secondary != nil {
		if label != "" {
			rows = append(rows, lipgloss.NewStyle().Foreground(colorSubtext).Width(innerW).Render(ansi.Truncate("  "+hubclient.SanitizeTerminalText(label), innerW, "…")))
		}
		appendWin("5h", primary)
		appendWin("7d", secondary)
	}
	return rows
}

func shortQuotaGroupHeader(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lower, "claude") && strings.Contains(lower, "gpt"):
		return "Claude & GPT"
	default:
		return hubclient.SanitizeTerminalText(name)
	}
}

func renderUsageModal(m *Model, termWidth, maxHeight int, accent lipgloss.Color) string {
	modalW := termWidth - 8
	if modalW > 74 {
		modalW = 74
	}
	if modalW < 40 {
		modalW = 40
	}
	innerW := modalW - 4
	bg := colorSurface0

	ag := m.findAgent(m.agentID)
	agTitle := hubclient.SanitizeTerminalText(firstNonEmpty(ag.Label, m.agentID, "Active Runtime"))
	titleLeft := lipgloss.NewStyle().Foreground(accent).Background(bg).Bold(true).Render("Usage & Quota · " + agTitle)
	titleRight := lipgloss.NewStyle().Foreground(colorOverlay0).Background(bg).Render("r refresh · Esc close")
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if gap < 1 {
		avail := max(10, innerW-lipgloss.Width(titleRight)-2)
		titleLeft = lipgloss.NewStyle().Foreground(accent).Background(bg).Bold(true).Render(ansi.Truncate("Usage · "+agTitle, avail, "…"))
		gap = max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight))
	}
	titleBar := titleLeft + lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", gap)) + titleRight
	blank := lipgloss.NewStyle().Background(bg).Width(innerW).Render("")

	rowRender := func(content string, fg lipgloss.Color, bold bool) string {
		st := lipgloss.NewStyle().Foreground(fg).Background(bg).Width(innerW).Padding(0, 1)
		if bold {
			st = st.Bold(true)
		}
		return st.Render(ansi.Truncate(content, innerW-2, "…"))
	}

	var rows []string
	if m.usageLoading {
		rows = append(rows, rowRender("Refreshing context & quota limits…", accent, false))
	} else if m.usageErr != "" {
		rows = append(rows, rowRender("Refresh failed: "+hubclient.SanitizeTerminalText(m.usageErr), colorRed, false))
	}

	u := m.usage
	if u == nil {
		if !m.usageLoading && m.usageErr == "" {
			rows = append(rows, rowRender("No usage metrics loaded yet. Press r to refresh.", colorSubtext, false))
		}
	} else {
		if plan := firstNonEmpty(u.PlanType, u.LimitName); plan != "" {
			rows = append(rows, rowRender("Plan: "+plan, colorSubtext, true))
		}
		barW := 18
		if innerW < 52 {
			barW = 10
		}
		if u.ContextTokens != nil && u.ContextWindow != nil && *u.ContextWindow > 0 {
			usedPct := clampPercent(float64(*u.ContextTokens) / float64(*u.ContextWindow) * 100)
			ctxFg := remainingQuotaColor(100 - usedPct)
			bar := renderMiniBar(usedPct, barW, ctxFg, bg)
			label := lipgloss.NewStyle().Foreground(colorText).Background(bg).Bold(true).Render("Context ")
			info := lipgloss.NewStyle().Foreground(colorSubtext).Background(bg).Render(
				fmt.Sprintf(" %d%% · %s / %s", int(math.Round(usedPct)), formatTokenCount(*u.ContextTokens), formatTokenCount(*u.ContextWindow)),
			)
			rows = append(rows, lipgloss.NewStyle().Background(bg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(label+bar+info, innerW-2, "…")))
		} else if m.threadID != "" {
			rows = append(rows, rowRender("Context window: unavailable for current thread", colorOverlay0, false))
		}
		if u.TotalTokens != nil {
			rows = append(rows, rowRender("Session total tokens: "+formatTokenCount(*u.TotalTokens), colorOverlay0, false))
		}

		now := time.Now()
		appendWindowRow := func(prefix string, defLabel string, w *RateLimitWindow) {
			if w == nil || w.UsedPercent == nil {
				return
			}
			rem := clampPercent(100 - *w.UsedPercent)
			fg := remainingQuotaColor(rem)
			lbl := formatWindowDurationLabel(w.WindowDurationMins, defLabel)
			leftSpan := lipgloss.NewStyle().Foreground(colorSubtext).Background(bg).Render(fmt.Sprintf("%s%-4s ", prefix, lbl))
			bar := renderMiniBar(rem, barW, fg, bg)
			remText := fmt.Sprintf(" %3d%% left", int(math.Round(rem)))
			if w.ResetsAt != nil && *w.ResetsAt > 0 {
				remText += " · " + formatResetCountdown(*w.ResetsAt, now)
			}
			rightSpan := lipgloss.NewStyle().Foreground(fg).Background(bg).Render(remText)
			rows = append(rows, lipgloss.NewStyle().Background(bg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(leftSpan+bar+rightSpan, innerW-2, "…")))
		}

		if len(u.Groups) > 0 {
			for _, g := range u.Groups {
				rows = append(rows, blank)
				rows = append(rows, rowRender(g.Name, colorText, true))
				appendWindowRow("  ", "5h", g.Primary)
				appendWindowRow("  ", "7d", g.Secondary)
			}
		} else if u.Primary != nil || u.Secondary != nil {
			rows = append(rows, blank)
			rows = append(rows, rowRender("Rate Limits", colorText, true))
			appendWindowRow("  ", "5h", u.Primary)
			appendWindowRow("  ", "7d", u.Secondary)
		} else if u.CreditsRemaining == nil {
			rows = append(rows, blank)
			rows = append(rows, rowRender("No provider quota windows reported for this runtime.", colorOverlay0, false))
		}

		if u.CreditsRemaining != nil && *u.CreditsRemaining >= 0 {
			rows = append(rows, rowRender(fmt.Sprintf("Credits remaining: %.2f", *u.CreditsRemaining), colorSubtext, false))
		}
	}

	maxRows := max(6, maxHeight-8)
	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}

	content := titleBar + "\n" + blank + "\n" + strings.Join(rows, "\n")
	box := lipgloss.NewStyle().
		Background(bg).
		Foreground(colorText).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorSurface1).
		BorderBackground(bg).
		Padding(1, 2).
		Width(modalW)
	return box.Render(content)
}

func renderMiniBar(fillPercent float64, width int, fg, bg lipgloss.Color) string {
	if width <= 0 {
		return ""
	}
	pct := clampPercent(fillPercent)
	filled := int(math.Round(pct / 100 * float64(width)))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	fillSt := lipgloss.NewStyle().Foreground(fg)
	emptySt := lipgloss.NewStyle().Foreground(colorSurface1)
	if bg != "" {
		fillSt = fillSt.Background(bg)
		emptySt = emptySt.Background(bg)
	}
	return fillSt.Render(strings.Repeat("█", filled)) + emptySt.Render(strings.Repeat("░", width-filled))
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func remainingQuotaColor(rem float64) lipgloss.Color {
	switch {
	case rem < 10:
		return colorRed
	case rem < 30:
		return colorYellow
	default:
		return colorGreen
	}
}

func formatWindowDurationLabel(mins *int64, fallback string) string {
	if mins == nil || *mins <= 0 {
		return fallback
	}
	switch *mins {
	case 300:
		return "5h"
	case 10080:
		return "7d"
	default:
		if *mins%60 == 0 {
			return fmt.Sprintf("%dh", *mins/60)
		}
		return fmt.Sprintf("%dm", *mins)
	}
}

func formatResetCountdown(resetsAt int64, now time.Time) string {
	rem := time.Unix(resetsAt, 0).Sub(now)
	if rem <= 0 {
		return "resetting"
	}
	if rem < time.Hour {
		return fmt.Sprintf("resets %dm", max(1, int(rem.Minutes())))
	}
	if rem < 24*time.Hour {
		h := int(rem.Hours())
		m := int(rem.Minutes()) % 60
		return fmt.Sprintf("resets %dh%dm", h, m)
	}
	d := int(rem.Hours()) / 24
	h := int(rem.Hours()) % 24
	return fmt.Sprintf("resets %dd%dh", d, h)
}

func formatTokenCount(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}
