package tui

import (
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

var insightToolCategories = []string{"Read", "Edit", "Shell", "Search", "MCP", "Other"}

// SessionInsights summarizes context utilization, turn timings, tool categories, and diff churn.
type SessionInsights struct {
	ContextPercent  *int
	ContextTokens   *int64
	ContextWindow   *int64
	TotalTokens     *int64
	TurnCount       int
	UserTurns       int
	AssistantTurns  int
	TurnDurations   []time.Duration
	AvgTurnDuration time.Duration
	MaxTurnDuration time.Duration
	ToolTotal       int
	ToolSucceeded   int
	ToolFailed      int
	ToolOther       int
	ToolCategories  map[string]int
	DiffFiles       int
	DiffAdded       int
	DiffDeleted     int
	TouchedFiles    []string
}

var (
	insightDiffGitRe        = regexp.MustCompile(`^diff --git a/.+ b/(.+)$`)
	insightDiffPlusHeaderRe = regexp.MustCompile(`^\+\+\+ (?:b/)?(.+)$`)
	insightDiffHunkRe       = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
)

func classifyInsightToolCategory(tool ToolEvent) string {
	kind := strings.ToLower(strings.TrimSpace(tool.Kind))
	title := strings.ToLower(strings.TrimSpace(tool.Title))
	if kind == "mcp" || strings.HasPrefix(kind, "mcp") ||
		strings.HasPrefix(title, "mcp:") || strings.HasPrefix(title, "mcp__") ||
		strings.HasPrefix(title, "mcp ") || strings.Contains(title, "mcp_") ||
		strings.HasPrefix(title, "use_mcp") || strings.Contains(title, "call_mcp") {
		return "MCP"
	}
	switch kind {
	case "read", "view", "open":
		return "Read"
	case "file", "file_change", "edit", "write", "patch":
		return "Edit"
	case "search", "web", "web_search", "grep", "find", "glob":
		return "Search"
	case "command", "shell", "bash", "exec", "terminal":
		return "Shell"
	}
	switch {
	case strings.HasPrefix(title, "read ") || strings.HasPrefix(title, "read_file") || strings.HasPrefix(title, "view ") || strings.HasPrefix(title, "cat ") || strings.HasPrefix(title, "open_file"):
		return "Read"
	case strings.HasPrefix(title, "edit ") || strings.HasPrefix(title, "write ") || strings.HasPrefix(title, "patch ") || strings.HasPrefix(title, "replace_") || strings.HasPrefix(title, "create "):
		return "Edit"
	case strings.HasPrefix(title, "search ") || strings.HasPrefix(title, "grep ") || strings.HasPrefix(title, "rg ") || strings.HasPrefix(title, "find ") || strings.HasPrefix(title, "glob ") || strings.HasPrefix(title, "web_search"):
		return "Search"
	case strings.HasPrefix(title, "run ") || strings.HasPrefix(title, "exec ") || strings.HasPrefix(title, "bash ") || strings.HasPrefix(title, "sh ") || strings.HasPrefix(title, "$ "):
		return "Shell"
	default:
		return "Other"
	}
}

func normalizeInsightDiffPath(raw string) string {
	clean := strings.Trim(strings.TrimSpace(raw), `"`)
	if clean == "" || clean == "/dev/null" || strings.EqualFold(clean, "file change") {
		return ""
	}
	return clean
}

func recordInsightFilePaths(title string, touched map[string]bool, order *[]string) {
	if title == "" {
		return
	}
	for _, part := range strings.Split(title, ",") {
		clean := normalizeInsightDiffPath(part)
		if clean != "" && !touched[clean] {
			touched[clean] = true
			*order = append(*order, clean)
		}
	}
}

func scanInsightToolDiff(detail string, touched map[string]bool, order *[]string) (added, deleted int) {
	if detail == "" {
		return 0, 0
	}
	lines := strings.Split(strings.ReplaceAll(detail, "\r\n", "\n"), "\n")
	sawDiffMarker := false
	for _, line := range lines {
		if insightDiffGitRe.MatchString(line) || insightDiffHunkRe.MatchString(line) {
			sawDiffMarker = true
			break
		}
	}
	if !sawDiffMarker {
		return 0, 0
	}

	addPath := func(raw string) {
		clean := normalizeInsightDiffPath(raw)
		if clean != "" && !touched[clean] {
			touched[clean] = true
			*order = append(*order, clean)
		}
	}

	inHunk := false
	inDiffGit := false
	hasCounts := false
	oldRem, newRem := 0, 0

	for _, line := range lines {
		if m := insightDiffHunkRe.FindStringSubmatch(line); m != nil {
			oldRem = 1
			if m[2] != "" {
				oldRem, _ = strconv.Atoi(m[2])
			}
			newRem = 1
			if m[4] != "" {
				newRem, _ = strconv.Atoi(m[4])
			}
			hasCounts = true
			inHunk = true
			inDiffGit = false
			continue
		}
		if inHunk {
			if strings.HasPrefix(line, `\ No newline at end of file`) {
				continue
			}
			if m := insightDiffGitRe.FindStringSubmatch(line); m != nil {
				addPath(m[1])
				inHunk = false
				hasCounts = false
				oldRem, newRem = 0, 0
				inDiffGit = true
				continue
			}
			if strings.HasPrefix(line, "Binary files ") {
				inHunk = false
				hasCounts = false
				oldRem, newRem = 0, 0
				inDiffGit = false
				continue
			}
			if hasCounts && oldRem == 0 && newRem == 0 {
				inHunk = false
				hasCounts = false
			} else {
				if strings.HasPrefix(line, "+") && (!hasCounts || newRem > 0) {
					added++
					if hasCounts {
						newRem--
					}
					continue
				}
				if strings.HasPrefix(line, "-") && (!hasCounts || oldRem > 0) {
					deleted++
					if hasCounts {
						oldRem--
					}
					continue
				}
				if strings.HasPrefix(line, " ") || line == "" {
					if hasCounts {
						if oldRem > 0 {
							oldRem--
						}
						if newRem > 0 {
							newRem--
						}
					}
					continue
				}
				continue
			}
		}

		if m := insightDiffGitRe.FindStringSubmatch(line); m != nil {
			addPath(m[1])
			inDiffGit = true
			continue
		}
		if m := insightDiffPlusHeaderRe.FindStringSubmatch(line); m != nil {
			addPath(m[1])
			continue
		}
		if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") || line == "---" || line == "+++" || strings.HasPrefix(line, "index ") {
			continue
		}
		if strings.HasPrefix(line, "Binary files ") {
			inDiffGit = false
			continue
		}
		if inDiffGit {
			if strings.HasPrefix(line, "+") {
				added++
			} else if strings.HasPrefix(line, "-") {
				deleted++
			}
		}
	}
	return added, deleted
}

func computeSessionInsights(messages []ChatMessage, usage *SessionUsage) SessionInsights {
	cats := make(map[string]int, len(insightToolCategories))
	for _, k := range insightToolCategories {
		cats[k] = 0
	}
	ins := SessionInsights{ToolCategories: cats}

	if usage != nil {
		if usage.ContextTokens != nil && *usage.ContextTokens >= 0 {
			v := *usage.ContextTokens
			ins.ContextTokens = &v
		}
		if usage.ContextWindow != nil && *usage.ContextWindow > 0 {
			v := *usage.ContextWindow
			ins.ContextWindow = &v
		}
		if usage.TotalTokens != nil && *usage.TotalTokens >= 0 {
			v := *usage.TotalTokens
			ins.TotalTokens = &v
		}
		if ins.ContextTokens != nil && ins.ContextWindow != nil {
			pct := int(math.Round(clampPercent(float64(*ins.ContextTokens) / float64(*ins.ContextWindow) * 100)))
			ins.ContextPercent = &pct
		}
	}

	touched := make(map[string]bool)
	var touchedOrder []string
	var lastUserAt time.Time
	var durSum time.Duration

	for _, msg := range messages {
		switch msg.Role {
		case "user":
			ins.UserTurns++
			lastUserAt = msg.CreatedAt
		case "assistant":
			ins.AssistantTurns++
			var turnDur time.Duration
			if msg.Duration > 0 {
				turnDur = msg.Duration
				lastUserAt = time.Time{}
			} else {
				var toolSum time.Duration
				for _, tl := range msg.Tools {
					if tl.Duration > 0 {
						toolSum += tl.Duration
					}
				}
				if !lastUserAt.IsZero() && !msg.CreatedAt.IsZero() && msg.CreatedAt.After(lastUserAt) {
					turnDur = msg.CreatedAt.Sub(lastUserAt)
					lastUserAt = time.Time{}
				} else if toolSum > 0 {
					turnDur = toolSum
				}
			}
			if turnDur > 0 {
				ins.TurnDurations = append(ins.TurnDurations, turnDur)
				durSum += turnDur
				if turnDur > ins.MaxTurnDuration {
					ins.MaxTurnDuration = turnDur
				}
			}
		}

		for _, tool := range msg.Tools {
			ins.ToolTotal++
			switch strings.ToLower(strings.TrimSpace(tool.Status)) {
			case "completed":
				ins.ToolSucceeded++
			case "failed":
				ins.ToolFailed++
			default:
				ins.ToolOther++
			}
			cat := classifyInsightToolCategory(tool)
			ins.ToolCategories[cat]++
			if cat == "Edit" || strings.EqualFold(tool.Kind, "file") || strings.EqualFold(tool.Kind, "file_change") {
				recordInsightFilePaths(tool.Title, touched, &touchedOrder)
			}
			if tool.Detail != "" {
				a, d := scanInsightToolDiff(tool.Detail, touched, &touchedOrder)
				ins.DiffAdded += a
				ins.DiffDeleted += d
			}
		}
	}

	if ins.UserTurns > 0 {
		ins.TurnCount = ins.UserTurns
	} else {
		ins.TurnCount = ins.AssistantTurns
	}
	if len(ins.TurnDurations) > 0 {
		ins.AvgTurnDuration = durSum / time.Duration(len(ins.TurnDurations))
	}
	ins.TouchedFiles = touchedOrder
	ins.DiffFiles = len(touchedOrder)
	return ins
}

func formatInsightDuration(d time.Duration) string {
	if d <= 0 {
		return "—"
	}
	if d < time.Second {
		return fmt.Sprintf("%dms", d.Milliseconds())
	}
	if d < 10*time.Second {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return formatElapsedShort(d)
}

func formatInsightsMarkdown(title string, ins SessionInsights) string {
	safeTitle := firstNonEmpty(sanitizeExportSingleLine(title), "Modex Session")
	lines := []string{
		"# Session Insights — " + safeTitle,
		"",
	}
	if ins.ContextPercent != nil && ins.ContextTokens != nil && ins.ContextWindow != nil {
		lines = append(lines, fmt.Sprintf("- **Context:** %d%% (%s / %s)", *ins.ContextPercent, formatTokenCount(*ins.ContextTokens), formatTokenCount(*ins.ContextWindow)))
	} else {
		lines = append(lines, "- **Context:** unavailable")
	}
	if ins.TotalTokens != nil {
		lines = append(lines, fmt.Sprintf("- **Total tokens:** %s", formatTokenCount(*ins.TotalTokens)))
	}
	lines = append(lines, fmt.Sprintf("- **Turns:** %d (avg %s, max %s)", ins.TurnCount, formatInsightDuration(ins.AvgTurnDuration), formatInsightDuration(ins.MaxTurnDuration)))
	lines = append(lines, fmt.Sprintf("- **Diff:** %d files (+%d -%d)", ins.DiffFiles, ins.DiffAdded, ins.DiffDeleted))
	lines = append(lines, "", fmt.Sprintf("## Tools (%d total: %d ok, %d failed, %d other)", ins.ToolTotal, ins.ToolSucceeded, ins.ToolFailed, ins.ToolOther), "")
	for _, cat := range insightToolCategories {
		lines = append(lines, fmt.Sprintf("- **%s:** %d", cat, ins.ToolCategories[cat]))
	}
	return strings.Join(lines, "\n") + "\n"
}

func (m *Model) openInsightsOverlay() {
	m.pendingResume = false
	m.overlay = OverlayInsights
	m.ovFilter = ""
	m.ovSelected = 0
}

func (m *Model) copyInsightsSummary() {
	title := firstNonEmpty(m.sessionTitleByID(m.threadID), m.activeSessionTitle(), "Modex Session")
	ins := computeSessionInsights(m.activeTranscriptMessages(), m.usage)
	md := formatInsightsMarkdown(title, ins)

	if m.opts.ClipboardOut != nil {
		if seq := OSC52Sequence(md, m.opts.InTmux); seq != "" {
			if _, err := io.WriteString(m.opts.ClipboardOut, seq); err == nil {
				m.setToast("Copied session insights summary via OSC 52")
				return
			}
		}
	}
	dir := strings.TrimSpace(m.opts.StateDir)
	if dir == "" && m.cfgStore != nil {
		dir = strings.TrimSpace(m.cfgStore.Dir())
	}
	if dir == "" {
		m.setErrorToast("Clipboard unavailable and no state dir configured for insights fallback")
		return
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		m.setErrorToast("Could not prepare insights dir: " + hubclient.SanitizeTerminalText(err.Error()))
		return
	}
	dest := filepath.Join(dir, "session-insights.md")
	if err := writeFileAtomic0600(dest, []byte(md)); err != nil {
		m.setErrorToast("Could not write insights summary: " + hubclient.SanitizeTerminalText(err.Error()))
		return
	}
	m.setToast("Clipboard unavailable — saved insights to " + hubclient.SanitizeTerminalText(dest))
}

func (m *Model) handleInsightsKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.Type == tea.KeyEsc || msg.Type == tea.KeyEnter {
		m.overlay = OverlayNone
		return m, nil
	}
	if msg.Type == tea.KeyRunes && len(msg.Runes) == 1 {
		switch msg.Runes[0] {
		case 'q', 'Q':
			m.overlay = OverlayNone
		case 'c', 'C':
			m.copyInsightsSummary()
		}
	}
	return m, nil
}

func renderInsightsModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	transparent := pal.Transparent
	optBg := func(st lipgloss.Style, bg lipgloss.Color) lipgloss.Style {
		if bg == "" {
			return st
		}
		return st.Background(bg)
	}
	bgSpaces := func(n int, bg lipgloss.Color) string {
		if n <= 0 {
			return ""
		}
		s := strings.Repeat(" ", n)
		if bg == "" {
			return s
		}
		return lipgloss.NewStyle().Background(bg).Render(s)
	}

	modalW := termWidth - 8
	if modalW > 76 {
		modalW = 76
	}
	if modalW < 40 {
		modalW = 40
	}
	boxW := modalW
	innerW := modalW - 4
	bg := pal.Surface0
	if transparent {
		boxW = max(16, modalW-2)
		innerW = max(12, boxW-4)
		bg = ""
	}

	ins := computeSessionInsights(m.activeTranscriptMessages(), m.usage)
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render("▲ Session Insights")
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("c copy · Esc close")
	gap := max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight))
	titleBar := titleLeft + bgSpaces(gap, bg) + titleRight

	sep := ""
	if bg != "" {
		sep = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	} else {
		sep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	}
	rowRender := func(text string, fg lipgloss.Color, bold bool) string {
		st := optBg(lipgloss.NewStyle().Foreground(fg), bg).Width(innerW).Padding(0, 1)
		if bold {
			st = st.Bold(true)
		}
		return st.Render(ansi.Truncate(text, max(8, innerW-2), "…"))
	}

	var rows []string
	barW := 18
	if innerW < 52 {
		barW = 10
	}
	if ins.ContextPercent != nil && ins.ContextTokens != nil && ins.ContextWindow != nil {
		pct := float64(*ins.ContextPercent)
		ctxFg := remainingQuotaColorWithPalette(100-pct, pal)
		bar := renderMiniBarWithPalette(pct, barW, ctxFg, bg, pal)
		line := optBg(lipgloss.NewStyle().Foreground(pal.Text).Bold(true), bg).Render("Context ") +
			bar +
			optBg(lipgloss.NewStyle().Foreground(ctxFg).Bold(true), bg).Render(fmt.Sprintf(" %d%%", *ins.ContextPercent)) +
			optBg(lipgloss.NewStyle().Foreground(pal.Subtext), bg).Render(fmt.Sprintf(" · %s / %s", formatTokenCount(*ins.ContextTokens), formatTokenCount(*ins.ContextWindow)))
		rows = append(rows, optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(line, max(8, innerW-2), "…")))
	} else {
		rows = append(rows, rowRender("Context: unavailable", pal.Overlay0, false))
	}
	if ins.TotalTokens != nil {
		rows = append(rows, rowRender("Total tokens: "+formatTokenCount(*ins.TotalTokens), pal.Subtext, false))
	}

	rows = append(rows, sep)
	rows = append(rows, rowRender(
		fmt.Sprintf("Turns: %d   ·   avg %s   ·   max %s", ins.TurnCount, formatInsightDuration(ins.AvgTurnDuration), formatInsightDuration(ins.MaxTurnDuration)),
		pal.Text,
		true,
	))
	fileWord := "files"
	if ins.DiffFiles == 1 {
		fileWord = "file"
	}
	diffLine := optBg(lipgloss.NewStyle().Foreground(pal.Text).Bold(true), bg).Render(fmt.Sprintf("Diff: %d %s  ", ins.DiffFiles, fileWord)) +
		optBg(lipgloss.NewStyle().Foreground(pal.Green).Bold(true), bg).Render(fmt.Sprintf("+%d", ins.DiffAdded)) +
		optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("  ") +
		optBg(lipgloss.NewStyle().Foreground(pal.Red).Bold(true), bg).Render(fmt.Sprintf("-%d", ins.DiffDeleted))
	rows = append(rows, optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1).Render(diffLine))

	rows = append(rows, sep)
	rows = append(rows, rowRender(
		fmt.Sprintf("Tools (%d total · %d ok · %d failed · %d other)", ins.ToolTotal, ins.ToolSucceeded, ins.ToolFailed, ins.ToolOther),
		pal.Subtext,
		true,
	))
	maxCat := 1
	for _, cat := range insightToolCategories {
		if ins.ToolCategories[cat] > maxCat {
			maxCat = ins.ToolCategories[cat]
		}
	}
	for _, cat := range insightToolCategories {
		cnt := ins.ToolCategories[cat]
		fillPct := float64(cnt) / float64(maxCat) * 100
		if cnt == 0 {
			fillPct = 0
		}
		bar := renderMiniBarWithPalette(fillPct, barW, accent, bg, pal)
		line := optBg(lipgloss.NewStyle().Foreground(pal.Text), bg).Render(fmt.Sprintf("%-7s ", cat)) +
			bar +
			optBg(lipgloss.NewStyle().Foreground(pal.Subtext), bg).Render(fmt.Sprintf(" %d", cnt))
		rows = append(rows, optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1).Render(line))
	}

	maxRows := max(8, maxHeight-6)
	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	content := strings.Join(append([]string{titleBar, sep}, rows...), "\n")
	if transparent {
		return lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Foreground(pal.Text).
			Padding(1, 2).
			Width(boxW).
			Render(content)
	}
	topRule := lipgloss.NewStyle().Foreground(accent).Background(bg).Render(strings.Repeat("━", modalW))
	box := lipgloss.NewStyle().
		Background(bg).
		Foreground(pal.Text).
		Padding(1, 2).
		Width(modalW)
	return lipgloss.JoinVertical(lipgloss.Left, topRule, box.Render(content))
}
