package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

func builtInPaletteActions() []PaletteAction {
	return []PaletteAction{
		{ID: "new_chat", Title: "New chat session", Description: "Pick a ready runtime and start a fresh thread", Shortcut: "/new"},
		{ID: "switch_session", Title: "Switch conversation", Description: "Open another thread from the host", Shortcut: "/sessions"},
		{ID: "switch_model", Title: "Switch model", Description: "Select runtime model for this session", Shortcut: "/model"},
		{ID: "switch_mode", Title: "Switch mode (default / plan)", Description: "Toggle Plan mode or ACP session mode", Shortcut: "/mode"},
		{ID: "paste_clipboard", Title: "Paste image or text from clipboard", Description: "Attach clipboard screenshot or file path (/paste or /attach)", Shortcut: "Ctrl+V"},
		{ID: "toggle_detail", Title: "Toggle Vibe / Tech detail", Description: "Show compact summary vs full tool commands/paths", Shortcut: "Ctrl+D"},
		{ID: "toggle_sidebar", Title: "Toggle cockpit sidebar", Description: "Show/hide Sessions, Workers, Worktrees & PTYs", Shortcut: "Ctrl+B"},
		{ID: "toggle_terminal", Title: "Toggle embedded PTY terminal", Description: "Open or focus persistent host terminal drawer", Shortcut: "Ctrl+T"},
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
	if modalW > 76 {
		modalW = 76
	}
	if modalW < 34 {
		modalW = 34
	}
	innerW := modalW - 4

	titleBar := lipgloss.NewStyle().Foreground(accent).Bold(true).Render(hubclient.SanitizeTerminalText(title)) +
		"  " + lipgloss.NewStyle().Foreground(colorOverlay0).Render("Enter select · Esc close")
	filterBar := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle).Width(innerW).Padding(0, 1).Render("> " + filter + "_")

	maxRows := maxHeight - 8
	if maxRows < 4 {
		maxRows = 4
	}
	if maxRows > 12 {
		maxRows = 12
	}

	var listLines []string
	if len(items) == 0 {
		listLines = append(listLines, lipgloss.NewStyle().Foreground(colorOverlay0).Render("No matching items."))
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
			if opt.Disabled {
				fg = colorOverlay0
			}
			if i == selected {
				prefix = "▸ "
				fg = colorCrust
				bg = accent
				if opt.Disabled {
					bg = colorSurface1
					fg = colorSubtext
				}
			}
			badge := ""
			if opt.Badge != "" {
				badge = " [" + hubclient.SanitizeTerminalText(opt.Badge) + "]"
			}
			mainText := ansi.Truncate(prefix+hubclient.SanitizeTerminalText(opt.Title)+badge, innerW-2, "…")
			rowStyle := lipgloss.NewStyle().Foreground(fg).Background(bg).Width(innerW).Padding(0, 1)
			listLines = append(listLines, rowStyle.Render(mainText))
			if opt.Subtitle != "" && (i == selected || len(items) <= 6) {
				subColor := colorSubtext
				if i == selected {
					subColor = colorCrust
				}
				subText := ansi.Truncate("    "+hubclient.SanitizeTerminalText(opt.Subtitle), innerW-2, "…")
				listLines = append(listLines, lipgloss.NewStyle().Foreground(subColor).Background(bg).Width(innerW).Padding(0, 1).Render(subText))
			}
		}
	}

	content := titleBar + "\n\n" + filterBar + "\n\n" + strings.Join(listLines, "\n")
	box := lipgloss.NewStyle().
		Background(colorSurface0).
		Foreground(colorText).
		Border(lipgloss.RoundedBorder()).
		BorderForeground(colorSurface1).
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

	var lines []string
	lines = append(lines, sectionTitle("SESSIONS"))
	if len(m.sessions) == 0 {
		lines = append(lines, muted("  (none yet — Ctrl+K /new)"))
	} else {
		limit := 4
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
			row := mark + hubclient.SanitizeTerminalText(s.Agent) + ": " + hubclient.SanitizeTerminalText(s.Title)
			lines = append(lines, lipgloss.NewStyle().Foreground(fg).Width(innerW).Render(ansi.Truncate(row, innerW, "…")))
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

	lines = append(lines, "", sectionTitle("HOST TERMINALS (Ctrl+T)"))
	if len(m.term.Terms) == 0 {
		lines = append(lines, muted("  (press Ctrl+T to open)"))
	} else {
		limit := 3
		if len(m.term.Terms) < limit {
			limit = len(m.term.Terms)
		}
		for i := 0; i < limit; i++ {
			t := m.term.Terms[i]
			mark := "  "
			if t.TermID == m.term.ActiveID {
				mark = "▸ "
			}
			label := hubclient.SanitizeTerminalText(firstNonEmpty(t.Title, t.Shell, t.TermID))
			status := hubclient.SanitizeTerminalText(t.Status)
			lines = append(lines, lipgloss.NewStyle().Foreground(statusColor(t.Status)).Width(innerW).Render(ansi.Truncate(mark+label+" ("+status+")", innerW, "…")))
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
		out[i] = sep + lines[i]
	}
	return strings.Join(out, "\n")
}

func renderPTYDrawer(ts TerminalState, width, height int, focused bool, accent lipgloss.Color) string {
	if height < 3 {
		return ""
	}
	hdrColor := colorSubtext
	if focused {
		hdrColor = accent
	}
	termName := hubclient.SanitizeTerminalText(firstNonEmpty(ts.ActiveID, "starting..."))
	status := hubclient.SanitizeTerminalText(firstNonEmpty(ts.Status, "running"))
	hdr := lipgloss.NewStyle().Foreground(hdrColor).Background(colorSurface0).Bold(focused).Width(width).Padding(0, 1).
		Render(ansi.Truncate(fmt.Sprintf("PTY · %s (%s)  |  Tab swap focus · Ctrl+T hide", termName, status), width-2, "…"))

	bodyH := height - 1
	safe := hubclient.SanitizeTerminalText(ts.Scrollback)
	rawLines := strings.Split(strings.TrimRight(safe, "\n"), "\n")
	if len(rawLines) == 1 && rawLines[0] == "" {
		rawLines = []string{lipgloss.NewStyle().Foreground(colorOverlay0).Render("Waiting for shell output...")}
	}
	if len(rawLines) > bodyH {
		rawLines = rawLines[len(rawLines)-bodyH:]
	}
	rowStyle := lipgloss.NewStyle().Background(colorCrust).Foreground(colorText).Width(width).Padding(0, 1)
	rows := []string{hdr}
	for _, rl := range rawLines {
		rows = append(rows, rowStyle.Render(ansi.Truncate(rl, width-2, "…")))
	}
	for len(rows) < height {
		rows = append(rows, rowStyle.Render(""))
	}
	return strings.Join(rows, "\n")
}
