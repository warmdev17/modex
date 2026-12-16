package tui

import (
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

type composerMeta struct {
	AgentLabel    string
	ModelLabel    string
	ModeLabel     string
	PlanMode      bool
	RightHint     string
	MinInputLines int
	MaxInputLines int
}

func (c *composer) View(width int, focused, planMode bool, placeholder string, attachments []AttachmentItem, meta composerMeta) string {
	if width < 20 {
		width = 20
	}
	accent := activeAccent(planMode)
	barColor := accent
	if !focused {
		barColor = colorSurface1
	}
	bar := lipgloss.NewStyle().Foreground(barColor).Background(colorMantle).Render("┃")
	bodyW := width - 1
	innerW := bodyW - 4
	if innerW < 8 {
		innerW = 8
	}

	lineStyle := lipgloss.NewStyle().Background(colorMantle).Width(bodyW).Padding(0, 2)
	blankRow := bar + lineStyle.Render("")
	rows := []string{blankRow}

	if len(attachments) > 0 {
		rows = append(rows, bar+lineStyle.Render(renderAttachmentStrip(attachments, innerW, accent)))
	}

	minLines := meta.MinInputLines
	if minLines <= 0 {
		minLines = 1
	}
	maxLines := meta.MaxInputLines
	if maxLines <= 0 {
		maxLines = 8
	}

	var rawLines []string
	cursorVisualRow := 0
	if len(c.runes) == 0 {
		cur := ""
		phMax := innerW
		if focused {
			cur = lipgloss.NewStyle().Background(accent).Foreground(colorCrust).Render(" ")
			phMax = innerW - 1
		}
		if phMax < 1 {
			phMax = 1
		}
		ph := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(ansi.Truncate(placeholder, phMax, "…"))
		rawLines = wrapLinesStrict(cur+ph, innerW)
	} else {
		cursorStyle := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle)
		if focused {
			cursorStyle = lipgloss.NewStyle().Background(accent).Foreground(colorCrust)
		}
		textSpan := lipgloss.NewStyle().Foreground(colorText).Background(colorMantle)

		var logicalLines [][]rune
		lineStart := 0
		curLine, curCol := 0, 0
		for i, r := range c.runes {
			if r == '\n' {
				logicalLines = append(logicalLines, c.runes[lineStart:i])
				if c.cursor >= lineStart && c.cursor <= i {
					curLine = len(logicalLines) - 1
					curCol = c.cursor - lineStart
				}
				lineStart = i + 1
			}
		}
		logicalLines = append(logicalLines, c.runes[lineStart:])
		if c.cursor >= lineStart && c.cursor <= len(c.runes) {
			curLine = len(logicalLines) - 1
			curCol = c.cursor - lineStart
		}

		for idx, lr := range logicalLines {
			if idx != curLine {
				if len(lr) == 0 {
					rawLines = append(rawLines, "")
					continue
				}
				rawLines = append(rawLines, wrapLinesStrict(textSpan.Render(string(lr)), innerW)...)
				continue
			}
			before := string(lr[:curCol])
			atCursor := " "
			after := ""
			if curCol < len(lr) {
				atCursor = string(lr[curCol : curCol+1])
				after = string(lr[curCol+1:])
			}
			prefixCursor := textSpan.Render(before) + cursorStyle.Render(atCursor)
			beforeCursorWrapped := wrapLinesStrict(prefixCursor, innerW)
			cursorVisualRow = len(rawLines) + max(0, len(beforeCursorWrapped)-1)
			fullLine := prefixCursor + textSpan.Render(after)
			rawLines = append(rawLines, wrapLinesStrict(fullLine, innerW)...)
		}
	}

	if len(rawLines) > maxLines {
		start := len(rawLines) - maxLines
		if cursorVisualRow < start {
			start = cursorVisualRow
		} else if cursorVisualRow >= start+maxLines {
			start = cursorVisualRow - maxLines + 1
		}
		if start < 0 {
			start = 0
		}
		if start+maxLines > len(rawLines) {
			start = len(rawLines) - maxLines
		}
		rawLines = rawLines[start : start+maxLines]
	}
	for _, rl := range rawLines {
		rows = append(rows, bar+lineStyle.Render(rl))
	}
	for i := len(rawLines); i < minLines; i++ {
		rows = append(rows, blankRow)
	}

	if metaRow := renderComposerMetaRow(innerW, accent, meta); metaRow != "" {
		rows = append(rows, blankRow, bar+lineStyle.Render(metaRow))
	}

	rows = append(rows, blankRow)
	return strings.Join(rows, "\n")
}

func renderComposerMetaRow(innerW int, accent lipgloss.Color, meta composerMeta) string {
	agentText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.AgentLabel))
	modelText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.ModelLabel))
	modeText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.ModeLabel))
	rightText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.RightHint))
	if agentText == "" && modelText == "" && modeText == "" && rightText == "" {
		return ""
	}

	sep := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(" · ")
	var leftParts []string
	if agentText != "" {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(accent).Background(colorMantle).Bold(true).Render(agentText))
	}
	if modelText != "" {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(colorSubtext).Background(colorMantle).Render(modelText))
	}
	if modeText != "" {
		mColor := colorOverlay0
		mStyle := lipgloss.NewStyle().Foreground(mColor).Background(colorMantle)
		if meta.PlanMode {
			mStyle = lipgloss.NewStyle().Foreground(colorPink).Background(colorMantle).Bold(true)
		}
		leftParts = append(leftParts, mStyle.Render(modeText))
	}
	left := strings.Join(leftParts, sep)
	right := ""
	if rightText != "" {
		right = lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(rightText)
	}

	leftW := lipgloss.Width(left)
	rightW := lipgloss.Width(right)
	if right == "" {
		return ansi.Truncate(left, innerW, "…")
	}
	if leftW+2+rightW > innerW {
		availLeft := innerW - rightW - 2
		if availLeft < 8 {
			return ansi.Truncate(left, innerW, "…")
		}
		left = ansi.Truncate(left, availLeft, "…")
		leftW = lipgloss.Width(left)
	}
	gap := innerW - leftW - rightW
	if gap < 1 {
		gap = 1
	}
	spacer := lipgloss.NewStyle().Background(colorMantle).Render(strings.Repeat(" ", gap))
	return left + spacer + right
}

func renderAttachmentStrip(attachments []AttachmentItem, innerW int, accent lipgloss.Color) string {
	space := lipgloss.NewStyle().Background(colorMantle).Foreground(colorOverlay0).Render(" ")
	chipStyle := lipgloss.NewStyle().Foreground(accent).Background(colorSurface0).Bold(true)
	hintStyle := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle)

	parts := make([]string, 0, len(attachments))
	for i := range attachments {
		parts = append(parts, chipStyle.Render("["+attachmentDisplayLabel(attachments, i)+"]"))
	}
	strip := strings.Join(parts, space) + space + hintStyle.Render("· Backspace removes")
	return ansi.Truncate(strip, innerW, "…")
}
