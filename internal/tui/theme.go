package tui

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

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

// renderMarkdown renders lightweight OpenCode-style markdown (fenced code blocks,
// headings, bullets, inline code, bold) constrained to width visual cells.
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

	headingStyle := lipgloss.NewStyle().Foreground(accent).Bold(true)
	codeHeaderStyle := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorCrust).Padding(0, 1)
	codeLineStyle := lipgloss.NewStyle().Foreground(colorText).Background(colorCrust)
	bulletStyle := lipgloss.NewStyle().Foreground(accent)
	textStyle := lipgloss.NewStyle().Foreground(colorText)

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

		if strings.HasPrefix(trimmed, "### ") || strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "# ") {
			h := strings.TrimLeft(trimmed, "# ")
			wrapped := ansi.Wordwrap(h, width, "")
			for _, part := range strings.Split(wrapped, "\n") {
				out = append(out, headingStyle.Render(part))
			}
			continue
		}

		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") {
			body := styleInlineSegments(strings.TrimSpace(trimmed[2:]), accent)
			wrapped := ansi.Wordwrap("• "+body, width, " ")
			for i, part := range strings.Split(wrapped, "\n") {
				if i == 0 {
					out = append(out, bulletStyle.Render("• ")+strings.TrimPrefix(part, "• "))
				} else {
					out = append(out, "  "+part)
				}
			}
			continue
		}

		if trimmed == "" {
			out = append(out, "")
			continue
		}

		styled := styleInlineSegments(line, accent)
		wrapped := ansi.Wordwrap(styled, width, "")
		for _, part := range strings.Split(wrapped, "\n") {
			out = append(out, textStyle.Render(part))
		}
	}
	if inCode && len(codeBuf) > 0 {
		flushCode()
	}
	return strings.Join(out, "\n")
}

func styleInlineSegments(s string, accent lipgloss.Color) string {
	codeStyle := lipgloss.NewStyle().Foreground(colorPeach).Background(colorSurface0)
	boldStyle := lipgloss.NewStyle().Bold(true).Foreground(colorText)

	// Highlight backtick spans first without nested rewrites.
	var b strings.Builder
	for len(s) > 0 {
		idx := strings.IndexByte(s, '`')
		if idx < 0 {
			b.WriteString(highlightBold(s, boldStyle))
			break
		}
		b.WriteString(highlightBold(s[:idx], boldStyle))
		rest := s[idx+1:]
		end := strings.IndexByte(rest, '`')
		if end < 0 {
			b.WriteByte('`')
			b.WriteString(rest)
			break
		}
		b.WriteString(codeStyle.Render(" " + rest[:end] + " "))
		s = rest[end+1:]
	}
	_ = accent
	return b.String()
}

func highlightBold(s string, style lipgloss.Style) string {
	var b strings.Builder
	for len(s) > 0 {
		start := strings.Index(s, "**")
		if start < 0 {
			b.WriteString(s)
			break
		}
		b.WriteString(s[:start])
		rest := s[start+2:]
		end := strings.Index(rest, "**")
		if end < 0 {
			b.WriteString("**")
			b.WriteString(rest)
			break
		}
		b.WriteString(style.Render(rest[:end]))
		s = rest[end+2:]
	}
	return b.String()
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
