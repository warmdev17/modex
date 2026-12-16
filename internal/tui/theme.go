package tui

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

// DESIGN.md Catppuccin Mocha palette (pink strictly reserved for Plan mode).
var (
	colorCrust    = lipgloss.Color("#11111B")
	colorMantle   = lipgloss.Color("#181825")
	colorBase     = lipgloss.Color("#1E1E2E")
	colorSurface0 = lipgloss.Color("#313244")
	colorSurface1 = lipgloss.Color("#45475A")
	colorOverlay0 = lipgloss.Color("#585B70")
	colorText     = lipgloss.Color("#CDD6F4")
	colorSubtext  = lipgloss.Color("#BAC2DE")
	colorBlue     = lipgloss.Color("#89B4FA")
	colorPink     = lipgloss.Color("#F5C2E7")
	colorGreen    = lipgloss.Color("#A6E3A1")
	colorYellow   = lipgloss.Color("#F9E2AF")
	colorPeach    = lipgloss.Color("#FAB387")
	colorRed      = lipgloss.Color("#F38BA8")
	colorMauve    = lipgloss.Color("#CBA6F7")
)

const maxOSC52Bytes = 64 * 1024

// OSC52Sequence formats an SSH-compatible terminal clipboard write sequence capped at 64 KiB.
func OSC52Sequence(text string, inTmux bool) string {
	if text == "" {
		return ""
	}
	raw := []byte(text)
	if len(raw) > maxOSC52Bytes {
		raw = raw[:maxOSC52Bytes]
		for len(raw) > 0 && !utf8.Valid(raw) {
			raw = raw[:len(raw)-1]
		}
	}
	encoded := base64.StdEncoding.EncodeToString(raw)
	if inTmux {
		return "\x1bPtmux;\x1b\x1b]52;c;" + encoded + "\x07\x1b\\"
	}
	return "\x1b]52;c;" + encoded + "\x07"
}

func activeAccent(planMode bool) lipgloss.Color {
	if planMode {
		return colorPink
	}
	return colorBlue
}

func statusColor(status string) lipgloss.Color {
	switch strings.ToLower(status) {
	case "ready", "running", "completed", "clean":
		return colorGreen
	case "waiting_decision", "dirty", "draining":
		return colorYellow
	case "failed", "unavailable", "error":
		return colorRed
	case "interrupted", "exited":
		return colorOverlay0
	default:
		return colorBlue
	}
}

// shortenHome replaces a leading user home directory prefix with "~".
func shortenHome(p string) string {
	clean := strings.TrimSpace(p)
	if clean == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err == nil && home != "" {
		if clean == home {
			return "~"
		}
		sep := string(os.PathSeparator)
		if strings.HasPrefix(clean, home+sep) {
			return "~" + clean[len(home):]
		}
	}
	return clean
}

// formatRelativeTime renders a compact recency age ("now", "4m", "3h", "2d", "Dec 12").
func formatRelativeTime(ms int64, now time.Time) string {
	if ms <= 0 {
		return ""
	}
	t := time.UnixMilli(ms)
	diff := now.Sub(t)
	if diff < 0 {
		diff = 0
	}
	switch {
	case diff < time.Minute:
		return "now"
	case diff < time.Hour:
		return fmt.Sprintf("%dm", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return fmt.Sprintf("%dh", int(diff.Hours()))
	case diff < 7*24*time.Hour:
		return fmt.Sprintf("%dd", int(diff.Hours()/24))
	default:
		return t.Format("Jan 2")
	}
}

// modexWordmark renders a crisp geometric 4-line Modex wordmark centered cleanly on Home.
func modexWordmark(accent lipgloss.Color) string {
	leftStyle := lipgloss.NewStyle().Foreground(colorText).Bold(true)
	rightStyle := lipgloss.NewStyle().Foreground(accent).Bold(true)
	rows := [][2]string{
		{"█▀▄▀█  ▄▀▀▀▄  █▀▀▀▄", "  ▄▀▀▀▄  █   █"},
		{"█ ▀ █  █   █  █   █", "  █▀▀▀█   ▀▄▀ "},
		{"█   █  █   █  █   █", "  █       ▄▀▄ "},
		{"█   █  ▀▄▄▄▀  █▄▄▄▀", "  ▀▄▄▄▀  █   █"},
	}
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = leftStyle.Render(r[0]) + rightStyle.Render(r[1])
	}
	return strings.Join(out, "\n")
}

// renderMarkdown renders structured terminal markdown (fenced code slabs, headings,
// horizontal rules, blockquotes, ordered/bullet lists with hanging indents, inline
// bold with nested code/links, italic, and crisp links) constrained to width visual cells.
func renderMarkdown(raw string, width int, accent lipgloss.Color) string {
	if width <= 8 {
		width = 8
	}
	safe := hubclient.SanitizeTerminalText(raw)
	lines := strings.Split(safe, "\n")

	var (
		out      []string
		inCode   bool
		codeLang string
		codeBuf  []string
	)

	h1Style := lipgloss.NewStyle().Foreground(accent).Bold(true)
	h3Style := lipgloss.NewStyle().Foreground(colorText).Bold(true)
	codeHeaderStyle := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorCrust).Padding(0, 1)
	codeLineStyle := lipgloss.NewStyle().Foreground(colorText).Background(colorCrust)
	bulletStyle := lipgloss.NewStyle().Foreground(accent)
	quoteBar := lipgloss.NewStyle().Foreground(colorSurface1).Render("┃ ")
	quoteText := lipgloss.NewStyle().Foreground(colorSubtext)
	hrW := width
	if hrW > 48 {
		hrW = 48
	}
	hrLine := lipgloss.NewStyle().Foreground(colorSurface1).Render(strings.Repeat("─", hrW))

	flushCode := func() {
		if codeLang != "" {
			out = append(out, codeHeaderStyle.Width(width).Render(codeLang))
		}
		innerWidth := width - 2
		if innerWidth < 8 {
			innerWidth = 8
		}
		for _, cl := range codeBuf {
			wrapped := ansi.Hardwrap(cl, innerWidth, true)
			for _, part := range strings.Split(wrapped, "\n") {
				out = append(out, codeLineStyle.Width(width).Padding(0, 1).Render(part))
			}
		}
		codeBuf = nil
		codeLang = ""
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			if !inCode {
				inCode = true
				codeLang = strings.TrimSpace(strings.TrimPrefix(trimmed, "```"))
			} else {
				inCode = false
				flushCode()
			}
			continue
		}
		if inCode {
			codeBuf = append(codeBuf, line)
			continue
		}

		if isHorizontalRule(trimmed) {
			out = append(out, hrLine)
			continue
		}

		if level, heading := parseHeadingLine(trimmed); level > 0 {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			hFg := accent
			hStyle := h1Style
			if level >= 3 {
				hFg = colorText
				hStyle = h3Style
			}
			styledHeading := renderInlineMarkdown(heading, accent, hFg, true)
			for _, part := range wrapLinesStrict(styledHeading, width) {
				if !strings.Contains(part, "\x1b[") {
					out = append(out, hStyle.Render(part))
				} else {
					out = append(out, part)
				}
			}
			continue
		}

		if strings.HasPrefix(trimmed, "> ") || trimmed == ">" {
			body := strings.TrimSpace(strings.TrimPrefix(trimmed, ">"))
			if body == "" {
				out = append(out, quoteBar)
				continue
			}
			styled := renderInlineMarkdown(body, accent, colorSubtext, false)
			bodyW := width - 2
			if bodyW < 4 {
				bodyW = 4
			}
			for _, part := range wrapLinesStrict(styled, bodyW) {
				out = append(out, quoteBar+quoteText.Render(part))
			}
			continue
		}

		if indent, body, ok := parseBulletItem(line); ok {
			markerW := 2
			if indent+markerW > width-4 {
				indent = max(0, width-4-markerW)
			}
			prefixW := indent + markerW
			bodyW := width - prefixW
			if bodyW < 4 {
				bodyW = 4
			}
			styled := renderInlineMarkdown(body, accent, colorText, false)
			leadPad := strings.Repeat(" ", indent)
			contPad := strings.Repeat(" ", prefixW)
			for i, part := range wrapLinesStrict(styled, bodyW) {
				if i == 0 {
					out = append(out, leadPad+bulletStyle.Render("• ")+part)
				} else {
					out = append(out, contPad+part)
				}
			}
			continue
		}

		if indent, marker, body, ok := parseOrderedItem(line); ok {
			markerW := len(marker) + 1
			if indent+markerW > width-4 {
				indent = max(0, width-4-markerW)
			}
			prefixW := indent + markerW
			bodyW := width - prefixW
			if bodyW < 4 {
				bodyW = 4
			}
			styled := renderInlineMarkdown(body, accent, colorText, false)
			leadPad := strings.Repeat(" ", indent)
			contPad := strings.Repeat(" ", prefixW)
			for i, part := range wrapLinesStrict(styled, bodyW) {
				if i == 0 {
					out = append(out, leadPad+bulletStyle.Render(marker+" ")+part)
				} else {
					out = append(out, contPad+part)
				}
			}
			continue
		}

		if trimmed == "" {
			out = append(out, "")
			continue
		}

		styled := renderInlineMarkdown(line, accent, colorText, false)
		out = append(out, wrapLinesStrict(styled, width)...)
	}
	if inCode && len(codeBuf) > 0 {
		flushCode()
	}
	return strings.Join(out, "\n")
}

func isHorizontalRule(trimmed string) bool {
	if len(trimmed) < 3 {
		return false
	}
	var marker byte
	count := 0
	for i := 0; i < len(trimmed); i++ {
		ch := trimmed[i]
		if ch == ' ' || ch == '\t' {
			continue
		}
		if ch != '-' && ch != '*' && ch != '_' {
			return false
		}
		if marker == 0 {
			marker = ch
		} else if ch != marker {
			return false
		}
		count++
	}
	return count >= 3
}

func parseHeadingLine(trimmed string) (int, string) {
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 4 || level >= len(trimmed) || trimmed[level] != ' ' {
		return 0, ""
	}
	return level, strings.TrimSpace(trimmed[level+1:])
}

func parseBulletItem(line string) (indent int, body string, ok bool) {
	spaces := 0
	for _, r := range line {
		if r == ' ' {
			spaces++
		} else if r == '\t' {
			spaces += 2
		} else {
			break
		}
	}
	rest := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(rest, "- ") || strings.HasPrefix(rest, "* ") {
		if spaces > 8 {
			spaces = 8
		}
		return spaces, strings.TrimSpace(rest[2:]), true
	}
	return 0, "", false
}

func parseOrderedItem(line string) (indent int, marker, body string, ok bool) {
	spaces := 0
	for _, r := range line {
		if r == ' ' {
			spaces++
		} else if r == '\t' {
			spaces += 2
		} else {
			break
		}
	}
	rest := strings.TrimLeft(line, " \t")
	i := 0
	for i < len(rest) && i < 4 && rest[i] >= '0' && rest[i] <= '9' {
		i++
	}
	if i == 0 || i+1 >= len(rest) || rest[i] != '.' || rest[i+1] != ' ' {
		return 0, "", "", false
	}
	if spaces > 8 {
		spaces = 8
	}
	return spaces, rest[:i+1], strings.TrimSpace(rest[i+2:]), true
}

// wrapLinesStrict wraps s at word boundaries and hard-wraps any single overlong
// unspaced token so rendered rows strictly respect the width budget.
func wrapLinesStrict(s string, width int) []string {
	if width < 1 {
		width = 1
	}
	wrapped := ansi.Wordwrap(s, width, "")
	rawLines := strings.Split(wrapped, "\n")
	out := make([]string, 0, len(rawLines))
	for _, line := range rawLines {
		if ansi.StringWidth(line) > width {
			hard := ansi.Hardwrap(line, width, true)
			out = append(out, strings.Split(hard, "\n")...)
		} else {
			out = append(out, line)
		}
	}
	return out
}

func renderInlineMarkdown(s string, accent, baseFg lipgloss.Color, bold bool) string {
	baseStyle := lipgloss.NewStyle().Foreground(baseFg)
	if bold {
		baseStyle = baseStyle.Bold(true)
	}
	codeStyle := lipgloss.NewStyle().Foreground(colorPeach).Background(colorSurface0)
	if bold {
		codeStyle = codeStyle.Bold(true)
	}
	linkStyle := lipgloss.NewStyle().Foreground(accent).Underline(true)
	if bold {
		linkStyle = linkStyle.Bold(true)
	}
	italicStyle := lipgloss.NewStyle().Foreground(colorSubtext).Italic(true)
	if bold {
		italicStyle = italicStyle.Bold(true)
	}

	var b strings.Builder
	i := 0
	emitPlain := func(from, to int) {
		if to > from {
			b.WriteString(baseStyle.Render(s[from:to]))
		}
	}

	for i < len(s) {
		// 1. Inline code span (`code`) without fat padding spaces.
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				content := s[i+1 : i+1+end]
				if content != "" {
					b.WriteString(codeStyle.Render(content))
					i += 1 + end + 1
					continue
				}
			}
		}

		// 2. Bold (**...**) supporting nested `code` and [links](url).
		if !bold && i+1 < len(s) && s[i] == '*' && s[i+1] == '*' {
			if end := findClosingDoubleStar(s[i+2:]); end > 0 {
				inner := s[i+2 : i+2+end]
				b.WriteString(renderInlineMarkdown(inner, accent, baseFg, true))
				i += 2 + end + 2
				continue
			}
		}

		// 3. Markdown link [label](url) -> styled underlined label without raw URL noise.
		if s[i] == '[' {
			if label, consumed, ok := parseMarkdownLink(s[i:]); ok {
				b.WriteString(linkStyle.Render(label))
				i += consumed
				continue
			}
		}

		// 4. Single-asterisk *italic* (UTF-8 aware boundary checks).
		if s[i] == '*' && i+1 < len(s) && s[i+1] != '*' {
			nextRune, _ := utf8.DecodeRuneInString(s[i+1:])
			if !unicode.IsSpace(nextRune) {
				if end := findClosingSingleStar(s[i+1:]); end > 0 {
					inner := s[i+1 : i+1+end]
					b.WriteString(italicStyle.Render(inner))
					i += 1 + end + 1
					continue
				}
			}
		}

		next := i + 1
		for next < len(s) {
			ch := s[next]
			if ch == '`' || ch == '*' || ch == '[' {
				break
			}
			next++
		}
		emitPlain(i, next)
		i = next
	}
	return b.String()
}

func findClosingDoubleStar(s string) int {
	for i := 0; i+1 < len(s); i++ {
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				i += 1 + end
				continue
			}
		}
		if s[i] == '*' && s[i+1] == '*' {
			return i
		}
	}
	return -1
}

func findClosingSingleStar(s string) int {
	for i := 0; i < len(s); i++ {
		if s[i] == '`' {
			if end := strings.IndexByte(s[i+1:], '`'); end >= 0 {
				i += 1 + end
				continue
			}
		}
		if s[i] == '*' {
			if i+1 < len(s) && s[i+1] == '*' {
				i++
				continue
			}
			if i > 0 {
				prevRune, _ := utf8.DecodeLastRuneInString(s[:i])
				if !unicode.IsSpace(prevRune) {
					return i
				}
			}
			return -1
		}
	}
	return -1
}

func parseMarkdownLink(s string) (label string, consumed int, ok bool) {
	if len(s) < 5 || s[0] != '[' {
		return "", 0, false
	}
	closeBracket := strings.IndexByte(s[1:], ']')
	if closeBracket <= 0 {
		return "", 0, false
	}
	rawLabel := s[1 : 1+closeBracket]
	if strings.ContainsAny(rawLabel, "[\r\n") {
		return "", 0, false
	}
	openParen := 1 + closeBracket + 1
	if openParen >= len(s) || s[openParen] != '(' {
		return "", 0, false
	}
	rest := s[openParen+1:]
	depth := 1
	closeIdx := -1
	for i := 0; i < len(rest); i++ {
		switch rest[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				closeIdx = i
			}
		case ' ', '\t', '\n', '\r':
			return "", 0, false
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx <= 0 {
		return "", 0, false
	}
	cleanLabel := strings.TrimSpace(strings.ReplaceAll(rawLabel, "`", ""))
	if cleanLabel == "" {
		cleanLabel = rest[:closeIdx]
	}
	return cleanLabel, openParen + 1 + closeIdx + 1, true
}

func clampLines(lines []string, offsetFromBottom, height int) ([]string, int) {
	if height <= 0 {
		return nil, 0
	}
	total := len(lines)
	if total <= height {
		return lines, 0
	}
	maxOffset := total - height
	if offsetFromBottom < 0 {
		offsetFromBottom = 0
	}
	if offsetFromBottom > maxOffset {
		offsetFromBottom = maxOffset
	}
	end := total - offsetFromBottom
	start := end - height
	if start < 0 {
		start = 0
	}
	return lines[start:end], offsetFromBottom
}

func badgePill(label string, fg, bg lipgloss.Color) string {
	return lipgloss.NewStyle().Foreground(fg).Background(bg).Bold(true).Padding(0, 1).Render(label)
}

func dotStatus(status string) string {
	c := statusColor(status)
	return lipgloss.NewStyle().Foreground(c).Render("●") + " " + fmt.Sprintf("%s", hubclient.SanitizeTerminalText(status))
}
