package tui

import (
	"fmt"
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
		{ID: "switch_mode", Title: "Switch mode (default / plan)", Description: "Toggle Plan mode or ACP session mode", Shortcut: "/mode"},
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
	modalW := termWidth - 8
	if modalW > 80 {
		modalW = 80
	}
	if modalW < 36 {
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
	filterBar := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle).Width(innerW).Padding(0, 1).Render("> " + hubclient.SanitizeTerminalText(filter) + "_")

	maxRows := maxHeight - 9
	if maxRows < 4 {
		maxRows = 4
	}
	if maxRows > 12 {
		maxRows = 12
	}

	rowInnerW := innerW - 2
	if rowInnerW < 10 {
		rowInnerW = 10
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
			badgeFg := colorOverlay0
			if opt.Disabled {
				fg = colorOverlay0
			}
			if i == selected {
				prefix = "▸ "
				fg = colorCrust
				bg = accent
				badgeFg = colorCrust
				if opt.Disabled {
					bg = colorSurface1
					fg = colorSubtext
					badgeFg = colorSubtext
				}
			}

			badgeText := hubclient.SanitizeTerminalText(opt.Badge)
			titleText := prefix + hubclient.SanitizeTerminalText(opt.Title)
			var renderedRow string
			if badgeText != "" && rowInnerW > len(badgeText)+8 {
				badgeSpan := lipgloss.NewStyle().Foreground(badgeFg).Background(bg).Render(badgeText)
				maxTitleW := rowInnerW - lipgloss.Width(badgeSpan) - 2
				if maxTitleW < 6 {
					maxTitleW = 6
				}
				leftText := ansi.Truncate(titleText, maxTitleW, "…")
				leftSpan := lipgloss.NewStyle().Foreground(fg).Background(bg).Render(leftText)
				gap := rowInnerW - lipgloss.Width(leftSpan) - lipgloss.Width(badgeSpan)
				if gap < 1 {
					gap = 1
				}
				padSpan := lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", gap))
				renderedRow = leftSpan + padSpan + badgeSpan
			} else {
				renderedRow = ansi.Truncate(titleText, rowInnerW, "…")
			}

			rowStyle := lipgloss.NewStyle().Foreground(fg).Background(bg).Width(innerW).Padding(0, 1)
			listLines = append(listLines, rowStyle.Render(renderedRow))
			if opt.Subtitle != "" && (i == selected || len(items) <= 6) {
				subColor := colorSubtext
				if i == selected {
					subColor = colorCrust
				}
				subText := ansi.Truncate("  "+hubclient.SanitizeTerminalText(opt.Subtitle), rowInnerW, "…")
				listLines = append(listLines, lipgloss.NewStyle().Foreground(subColor).Background(bg).Width(innerW).Padding(0, 1).Render(subText))
			}
		}
	}

	content := titleBar + "\n" + modalBlank + "\n" + filterBar + "\n" + modalBlank + "\n" + strings.Join(listLines, "\n")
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
		lineW := lipgloss.Width(lines[i])
		pad := ""
		if lineW < innerW {
			pad = strings.Repeat(" ", innerW-lineW)
		}
		out[i] = sep + lines[i] + pad
	}
	return strings.Join(out, "\n")
}
