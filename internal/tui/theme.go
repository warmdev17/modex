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
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/theme"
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

// tuiPalette maps semantic Modex UI & syntax tokens into lipgloss colors.
// An unset tuiPalette resolves cleanly to defaultTUIPalette() (Catppuccin Mocha).
type tuiPalette struct {
	ThemeID     string
	AccentID    string
	ThemeName   string
	IsDark      bool
	Base        lipgloss.Color
	Mantle      lipgloss.Color
	Crust       lipgloss.Color
	Surface0    lipgloss.Color
	Surface1    lipgloss.Color
	Overlay0    lipgloss.Color
	Text        lipgloss.Color
	Subtext     lipgloss.Color
	Accent      lipgloss.Color
	PlanAccent  lipgloss.Color
	OnAccent    lipgloss.Color
	OnPlan      lipgloss.Color
	Green       lipgloss.Color
	Yellow      lipgloss.Color
	Peach       lipgloss.Color
	Red         lipgloss.Color
	Mauve       lipgloss.Color
	CodeStr     lipgloss.Color
	CodeFunc    lipgloss.Color
	CodeType    lipgloss.Color
	CodeNum     lipgloss.Color
	CodeOp      lipgloss.Color
	CodeAttr    lipgloss.Color
	DiffAdd     lipgloss.Color
	DiffDel     lipgloss.Color
	DiffHunk    lipgloss.Color
	Comment     lipgloss.Color
	Keyword     lipgloss.Color
	Transparent bool
}

func defaultTUIPalette() tuiPalette {
	return tuiPalette{
		ThemeID:    "catppuccin-mocha",
		AccentID:   "theme",
		ThemeName:  "Catppuccin Mocha",
		IsDark:     true,
		Base:       colorBase,
		Mantle:     colorMantle,
		Crust:      colorCrust,
		Surface0:   colorSurface0,
		Surface1:   colorSurface1,
		Overlay0:   colorOverlay0,
		Text:       colorText,
		Subtext:    colorSubtext,
		Accent:     colorBlue,
		PlanAccent: colorPink,
		OnAccent:   colorCrust,
		OnPlan:     colorCrust,
		Green:      colorGreen,
		Yellow:     colorYellow,
		Peach:      colorPeach,
		Red:        colorRed,
		Mauve:      colorMauve,
		CodeStr:    colorGreen,
		CodeFunc:   colorBlue,
		CodeType:   colorYellow,
		CodeNum:    colorPeach,
		CodeOp:     colorSubtext,
		CodeAttr:   colorYellow,
		DiffAdd:    colorGreen,
		DiffDel:    colorRed,
		DiffHunk:   colorBlue,
		Comment:    colorOverlay0,
		Keyword:    colorMauve,
	}
}

func paletteFromShared(cfg clientconfig.SharedConfig, systemDark bool) tuiPalette {
	res := theme.Resolve(cfg.ThemeMode, cfg.DarkTheme, cfg.LightTheme, cfg.Accent, systemDark)
	p := res.Palette
	s := res.Syntax
	return tuiPalette{
		ThemeID:    res.Spec.ID,
		AccentID:   res.AccentID,
		ThemeName:  res.Spec.NameEn,
		IsDark:     p.IsDark,
		Base:       lipgloss.Color(p.Base),
		Mantle:     lipgloss.Color(p.Mantle),
		Crust:      lipgloss.Color(p.Crust),
		Surface0:   lipgloss.Color(p.Surface),
		Surface1:   lipgloss.Color(p.Hairline),
		Overlay0:   lipgloss.Color(p.Overlay),
		Text:       lipgloss.Color(p.Text),
		Subtext:    lipgloss.Color(p.Subtext),
		Accent:     lipgloss.Color(p.Accent),
		PlanAccent: lipgloss.Color(p.PlanAccent),
		OnAccent:   lipgloss.Color(p.OnAccent),
		OnPlan:     lipgloss.Color(p.OnPlan),
		Green:      lipgloss.Color(p.Success),
		Yellow:     lipgloss.Color(p.Warning),
		Peach:      lipgloss.Color(p.Caution),
		Red:        lipgloss.Color(p.Danger),
		Mauve:      lipgloss.Color(s.Keyword),
		CodeStr:    lipgloss.Color(s.String),
		CodeFunc:   lipgloss.Color(s.Function),
		CodeType:   lipgloss.Color(s.Type),
		CodeNum:    lipgloss.Color(s.Number),
		CodeOp:     lipgloss.Color(s.Operator),
		CodeAttr:   lipgloss.Color(s.Annotation),
		DiffAdd:    lipgloss.Color(s.DiffAdd),
		DiffDel:    lipgloss.Color(s.DiffDel),
		DiffHunk:   lipgloss.Color(s.DiffHunk),
		Comment:    lipgloss.Color(s.Comment),
		Keyword:    lipgloss.Color(s.Keyword),
	}
}

func (p tuiPalette) resolved() tuiPalette {
	if p.ThemeID == "" && p.Accent == "" {
		d := defaultTUIPalette()
		d.Transparent = p.Transparent
		return d
	}
	return p
}

func (p tuiPalette) activeAccent(planMode bool) lipgloss.Color {
	pal := p.resolved()
	if planMode {
		return pal.PlanAccent
	}
	return pal.Accent
}

func (p tuiPalette) contrastInk(bg lipgloss.Color, planMode bool) lipgloss.Color {
	pal := p.resolved()
	if planMode && bg == pal.PlanAccent && pal.OnPlan != "" {
		return pal.OnPlan
	}
	if !planMode && bg == pal.Accent && pal.OnAccent != "" {
		return pal.OnAccent
	}
	if s := strings.TrimSpace(string(bg)); s != "" {
		return lipgloss.Color(theme.ContrastInkFor(s))
	}
	return pal.Crust
}

func (p tuiPalette) statusColor(status string) lipgloss.Color {
	pal := p.resolved()
	switch strings.ToLower(status) {
	case "ready", "running", "completed", "clean":
		return pal.Green
	case "waiting_decision", "dirty", "draining":
		return pal.Yellow
	case "failed", "unavailable", "error":
		return pal.Red
	case "interrupted", "exited":
		return pal.Overlay0
	default:
		return pal.Accent
	}
}

func activeAccent(planMode bool) lipgloss.Color {
	return defaultTUIPalette().activeAccent(planMode)
}

func statusColor(status string) lipgloss.Color {
	return defaultTUIPalette().statusColor(status)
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

// modexWordmark renders a minimal 2-line Horizon emblem centered cleanly on Home.
func modexWordmark(accent lipgloss.Color) string {
	return modexWordmarkWithPalette(accent, defaultTUIPalette())
}

func modexWordmarkWithPalette(accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	tri := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("▲")
	title := lipgloss.NewStyle().Foreground(pal.Text).Bold(true).Render("M O D E X")
	sub := lipgloss.NewStyle().Foreground(pal.Overlay0).Render("multi-agent cockpit · synced")
	return tri + "  " + title + "\n" + sub
}

// renderMarkdown renders structured terminal markdown (fenced code slabs, headings,
// horizontal rules, blockquotes, ordered/bullet lists with hanging indents, inline
// bold with nested code/links, italic, and crisp links) constrained to width visual cells.
func renderMarkdown(raw string, width int, accent lipgloss.Color) string {
	return renderMarkdownWithPalette(raw, width, accent, defaultTUIPalette())
}

func renderMarkdownWithPalette(raw string, width int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	if width <= 8 {
		width = 8
	}
	safe := strings.Trim(hubclient.SanitizeTerminalText(raw), "\r\n")
	lines := strings.Split(safe, "\n")

	var (
		out      []string
		inCode   bool
		codeLang string
		codeBuf  []string
	)

	headingStyle := lipgloss.NewStyle().Foreground(pal.Keyword).Bold(true)
	codeHeaderStyle := lipgloss.NewStyle().Foreground(pal.Comment).Background(pal.Crust).Padding(0, 1)
	codeBar := lipgloss.NewStyle().Foreground(pal.Surface1)
	codeComment := lipgloss.NewStyle().Foreground(pal.Comment)
	bulletStyle := lipgloss.NewStyle().Foreground(accent)
	quoteBar := lipgloss.NewStyle().Foreground(pal.Surface1).Render("┃ ")
	quoteText := lipgloss.NewStyle().Foreground(pal.Subtext)
	hrW := width
	if hrW > 48 {
		hrW = 48
	}
	hrLine := lipgloss.NewStyle().Foreground(pal.Surface1).Render(strings.Repeat("─", hrW))

	flushCode := func() {
		tokenized := highlightCodeLines(codeBuf, codeLang)
		if pal.Transparent {
			if codeLang != "" {
				out = append(out, codeBar.Render("╭─ ")+codeComment.Render(ansi.Truncate(codeLang, max(4, width-3), "…")))
			}
			innerWidth := max(4, width-2)
			for _, spans := range tokenized {
				out = append(out, renderHighlightedCodeLine(spans, pal, innerWidth, width, codeBar)...)
			}
			codeBuf = nil
			codeLang = ""
			return
		}
		if codeLang != "" {
			out = append(out, codeHeaderStyle.Width(width).Render(ansi.Truncate(codeLang, max(4, width-2), "…")))
		}
		innerWidth := width - 2
		if innerWidth < 4 {
			innerWidth = 4
		}
		for _, spans := range tokenized {
			out = append(out, renderHighlightedCodeLine(spans, pal, innerWidth, width, codeBar)...)
		}
		codeBuf = nil
		codeLang = ""
	}

	for i := 0; i < len(lines); i++ {
		line := lines[i]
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

		if tbl, ok := parseMarkdownTable(lines, i); ok {
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			out = append(out, renderMarkdownTable(tbl, width, accent, pal)...)
			i += tbl.consumed - 1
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
			styledHeading := renderInlineMarkdownWithPalette(heading, accent, pal.Keyword, true, pal)
			for _, part := range wrapLinesStrict(styledHeading, width) {
				if !strings.Contains(part, "\x1b[") {
					out = append(out, headingStyle.Render(part))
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
			styled := renderInlineMarkdownWithPalette(body, accent, pal.Subtext, false, pal)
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
			styled := renderInlineMarkdownWithPalette(body, accent, pal.Text, false, pal)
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
			styled := renderInlineMarkdownWithPalette(body, accent, pal.Text, false, pal)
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
			if len(out) > 0 && out[len(out)-1] != "" {
				out = append(out, "")
			}
			continue
		}

		styled := renderInlineMarkdownWithPalette(line, accent, pal.Text, false, pal)
		out = append(out, wrapLinesStrict(styled, width)...)
	}
	if inCode && len(codeBuf) > 0 {
		flushCode()
	}
	for len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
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
	return renderInlineMarkdownWithPalette(s, accent, baseFg, bold, defaultTUIPalette())
}

func renderInlineMarkdownWithPalette(s string, accent, baseFg lipgloss.Color, bold bool, pal tuiPalette) string {
	pal = pal.resolved()
	baseStyle := lipgloss.NewStyle().Foreground(baseFg)
	if bold {
		baseStyle = baseStyle.Bold(true)
	}
	codeStyle := lipgloss.NewStyle().Foreground(pal.CodeStr)
	if bold {
		codeStyle = codeStyle.Bold(true)
	}
	linkStyle := lipgloss.NewStyle().Foreground(accent).Underline(true)
	if bold {
		linkStyle = linkStyle.Bold(true)
	}
	italicStyle := lipgloss.NewStyle().Foreground(pal.Subtext).Italic(true)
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
				b.WriteString(renderInlineMarkdownWithPalette(inner, accent, baseFg, true, pal))
				i += 2 + end + 2
				continue
			}
		}

		// 3. Markdown link [label](url) -> styled underlined label with OSC 8 hyperlink when safe.
		if s[i] == '[' {
			if label, rawURL, consumed, ok := parseMarkdownLinkWithURL(s[i:]); ok {
				rendered := linkStyle.Render(label)
				safeURL := hubclient.SanitizeTerminalText(strings.TrimSpace(rawURL))
				lowerURL := strings.ToLower(safeURL)
				if (strings.HasPrefix(lowerURL, "file://") || strings.HasPrefix(lowerURL, "http://") || strings.HasPrefix(lowerURL, "https://")) &&
					!strings.ContainsAny(safeURL, "\r\n\t\x1b\x07") {
					rendered = "\x1b]8;;" + safeURL + "\x1b\\" + rendered + "\x1b]8;;\x1b\\"
				}
				b.WriteString(rendered)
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
	label, _, consumed, ok = parseMarkdownLinkWithURL(s)
	return label, consumed, ok
}

func parseMarkdownLinkWithURL(s string) (label, rawURL string, consumed int, ok bool) {
	if len(s) < 5 || s[0] != '[' {
		return "", "", 0, false
	}
	closeBracket := strings.IndexByte(s[1:], ']')
	if closeBracket <= 0 {
		return "", "", 0, false
	}
	rawLabel := s[1 : 1+closeBracket]
	if strings.ContainsAny(rawLabel, "[\r\n") {
		return "", "", 0, false
	}
	openParen := 1 + closeBracket + 1
	if openParen >= len(s) || s[openParen] != '(' {
		return "", "", 0, false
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
			return "", "", 0, false
		}
		if closeIdx >= 0 {
			break
		}
	}
	if closeIdx <= 0 {
		return "", "", 0, false
	}
	rawURL = rest[:closeIdx]
	cleanLabel := strings.TrimSpace(strings.ReplaceAll(rawLabel, "`", ""))
	if cleanLabel == "" {
		cleanLabel = rawURL
	}
	return cleanLabel, rawURL, openParen + 1 + closeIdx + 1, true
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

func dotStatus(status string) string {
	return dotStatusWithPalette(status, defaultTUIPalette())
}

func dotStatusWithPalette(status string, pal tuiPalette) string {
	c := pal.statusColor(status)
	return lipgloss.NewStyle().Foreground(c).Render("●") + " " + fmt.Sprintf("%s", hubclient.SanitizeTerminalText(status))
}
