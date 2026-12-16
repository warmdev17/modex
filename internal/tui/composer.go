package tui

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

type composer struct {
	runes  []rune
	cursor int
}

func (c *composer) Text() string {
	return string(c.runes)
}

func (c *composer) SetText(s string) {
	c.runes = []rune(s)
	c.cursor = len(c.runes)
}

func (c *composer) Insert(s string) {
	if s == "" {
		return
	}
	ins := []rune(s)
	next := make([]rune, 0, len(c.runes)+len(ins))
	next = append(next, c.runes[:c.cursor]...)
	next = append(next, ins...)
	next = append(next, c.runes[c.cursor:]...)
	c.runes = next
	c.cursor += len(ins)
}

func (c *composer) Backspace() {
	if c.cursor <= 0 || len(c.runes) == 0 {
		return
	}
	c.runes = append(c.runes[:c.cursor-1], c.runes[c.cursor:]...)
	c.cursor--
}

func (c *composer) DeleteForward() {
	if c.cursor >= len(c.runes) {
		return
	}
	c.runes = append(c.runes[:c.cursor], c.runes[c.cursor+1:]...)
}

func (c *composer) DeleteWordBack() {
	if c.cursor <= 0 {
		return
	}
	pos := c.cursor
	for pos > 0 && unicode.IsSpace(c.runes[pos-1]) {
		pos--
	}
	for pos > 0 && !unicode.IsSpace(c.runes[pos-1]) {
		pos--
	}
	c.runes = append(c.runes[:pos], c.runes[c.cursor:]...)
	c.cursor = pos
}

func (c *composer) Clear() {
	c.runes = nil
	c.cursor = 0
}

func (c *composer) MoveLeft() {
	if c.cursor > 0 {
		c.cursor--
	}
}

func (c *composer) MoveRight() {
	if c.cursor < len(c.runes) {
		c.cursor++
	}
}

func (c *composer) Home() { c.cursor = 0 }

func (c *composer) End() { c.cursor = len(c.runes) }

// activeAtQuery checks if the cursor sits inside or right at the end of an @file token.
func (c *composer) activeAtQuery() (query string, start, end int, ok bool) {
	pos := c.cursor
	for pos > 0 && !unicode.IsSpace(c.runes[pos-1]) {
		pos--
	}
	if pos >= len(c.runes) || c.runes[pos] != '@' {
		return "", 0, 0, false
	}
	endPos := c.cursor
	for endPos < len(c.runes) && !unicode.IsSpace(c.runes[endPos]) {
		endPos++
	}
	return string(c.runes[pos+1 : c.cursor]), pos, endPos, true
}

// activeSlashQuery returns the typed command prefix when composing a leading /command.
func (c *composer) activeSlashQuery() (query string, start, end int, ok bool) {
	if len(c.runes) == 0 || c.runes[0] != '/' {
		return "", 0, 0, false
	}
	for i := 1; i < c.cursor; i++ {
		if unicode.IsSpace(c.runes[i]) {
			return "", 0, 0, false
		}
	}
	endPos := c.cursor
	for endPos < len(c.runes) && !unicode.IsSpace(c.runes[endPos]) {
		endPos++
	}
	return string(c.runes[1:c.cursor]), 0, endPos, true
}

func (c *composer) ReplaceRange(start, end int, replacement string) {
	if start < 0 {
		start = 0
	}
	if end > len(c.runes) {
		end = len(c.runes)
	}
	if start > end {
		return
	}
	rep := []rune(replacement)
	next := make([]rune, 0, len(c.runes)-(end-start)+len(rep))
	next = append(next, c.runes[:start]...)
	next = append(next, rep...)
	next = append(next, c.runes[end:]...)
	c.runes = next
	c.cursor = start + len(rep)
}

func (c *composer) View(width int, focused, planMode bool, placeholder string, attachments []AttachmentItem) string {
	accent := activeAccent(planMode)
	barColor := accent
	if !focused {
		barColor = colorSurface1
	}
	bar := lipgloss.NewStyle().Foreground(barColor).Background(colorMantle).Render("┃ ")
	innerW := width - 3
	if innerW < 10 {
		innerW = 10
	}

	lineStyle := lipgloss.NewStyle().Background(colorMantle).Width(width - 2)
	var rows []string
	if len(attachments) > 0 {
		rows = append(rows, bar+lineStyle.Render(renderAttachmentStrip(attachments, innerW, accent)))
	}

	var renderedContent string
	if len(c.runes) == 0 {
		cur := ""
		if focused {
			cur = lipgloss.NewStyle().Background(accent).Foreground(colorCrust).Render(" ")
		}
		ph := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(ansi.Truncate(placeholder, innerW-1, "…"))
		renderedContent = cur + ph
	} else {
		before := string(c.runes[:c.cursor])
		atCursor := " "
		after := ""
		if c.cursor < len(c.runes) {
			atCursor = string(c.runes[c.cursor : c.cursor+1])
			if atCursor == "\n" {
				atCursor = " \n"
			}
			after = string(c.runes[c.cursor+1:])
		}
		cursorStyle := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle)
		if focused {
			cursorStyle = lipgloss.NewStyle().Background(accent).Foreground(colorCrust)
		}
		textSpan := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle)
		full := textSpan.Render(before) +
			cursorStyle.Render(atCursor) +
			textSpan.Render(after)
		renderedContent = ansi.Wordwrap(full, innerW, "")
	}

	rawLines := strings.Split(renderedContent, "\n")
	if len(rawLines) > 5 {
		rawLines = rawLines[len(rawLines)-5:]
	}
	for _, rl := range rawLines {
		rows = append(rows, bar+lineStyle.Render(rl))
	}
	return strings.Join(rows, "\n")
}

func renderAttachmentStrip(attachments []AttachmentItem, innerW int, accent lipgloss.Color) string {
	space := lipgloss.NewStyle().Background(colorMantle).Foreground(colorOverlay0).Render(" ")
	chipStyle := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Bold(true)
	hintStyle := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle)

	var parts []string
	for i, a := range attachments {
		tag := "file"
		if a.Kind == "image" {
			tag = "img"
		}
		name := hubclient.SanitizeTerminalText(a.Name)
		if sizeStr := formatAttachmentSize(a.Size); sizeStr != "" {
			name += " · " + sizeStr
		}
		parts = append(parts, chipStyle.Render(fmt.Sprintf(" %s %d: %s ", tag, i+1, ansi.Truncate(name, 26, "…"))))
	}
	strip := strings.Join(parts, space) + space + hintStyle.Render("· Backspace removes")
	return ansi.Truncate(strip, innerW, "…")
}
