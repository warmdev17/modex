package tui

import (
	"fmt"
	"math"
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

func sanitizeComposerInput(s string) string {
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteByte('\n')
		case r == '\t':
			b.WriteByte(' ')
		case r == 0x7f || (r >= 0 && r < 0x20) || (r >= 0x80 && r <= 0x9f):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (c *composer) SetText(s string) {
	c.runes = []rune(sanitizeComposerInput(s))
	c.cursor = len(c.runes)
}

func (c *composer) Insert(s string) {
	s = sanitizeComposerInput(s)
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
	EffortLabel   string
	PlanMode      bool
	Busy          bool
	SpinnerFrame  string
	BeamTick      int
	RightHint     string
	MinInputLines int
	MaxInputLines int
}

var (
	rgbSurface0 = [3]int{0x31, 0x32, 0x44}
	rgbSurface1 = [3]int{0x45, 0x47, 0x5a}
	rgbBlue     = [3]int{0x89, 0xb4, 0xfa}
	rgbPink     = [3]int{0xf5, 0xc2, 0xe7}
	rgbText     = [3]int{0xcd, 0xd6, 0xf4}
)

func lerpHexRGB(a, b [3]int, t float64) lipgloss.Color {
	if t <= 0 {
		return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", a[0], a[1], a[2]))
	}
	if t >= 1 {
		return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", b[0], b[1], b[2]))
	}
	r := a[0] + int(math.Round(float64(b[0]-a[0])*t))
	g := a[1] + int(math.Round(float64(b[1]-a[1])*t))
	bl := a[2] + int(math.Round(float64(b[2]-a[2])*t))
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", r, g, bl))
}

// renderHorizonBeam draws the frameless uniform-weight hairline above the composer:
// a one-way left-to-right TrueColor comet wave spanning the full width when busy,
// a subtle edge-tapered glow when focused, or a muted hairline when blurred.
func renderHorizonBeam(width int, focused, busy, planMode bool, beamTick int) string {
	if width < 8 {
		width = 8
	}
	if !busy && !focused {
		return lipgloss.NewStyle().Foreground(colorSurface0).Render(strings.Repeat("─", width))
	}

	accentRGB := rgbBlue
	if planMode {
		accentRGB = rgbPink
	}
	baseRGB := rgbSurface0
	if planMode {
		baseRGB = rgbSurface1
	}

	var b strings.Builder
	b.Grow(width * 8)
	flushRun := func(fg lipgloss.Color, count int) {
		if count <= 0 {
			return
		}
		b.WriteString(lipgloss.NewStyle().Foreground(fg).Render(strings.Repeat("─", count)))
	}

	var curFg lipgloss.Color
	curCount := 0
	emitCell := func(fg lipgloss.Color) {
		if curCount > 0 && fg == curFg {
			curCount++
			return
		}
		flushRun(curFg, curCount)
		curFg, curCount = fg, 1
	}

	if busy {
		glowRadius := max(6, width/5)
		speed := max(1, width/28)
		totalTravel := width + 2*glowRadius
		pos := (beamTick * speed) % totalTravel
		if pos < 0 {
			pos += totalTravel
		}
		head := pos - glowRadius
		for i := 0; i < width; i++ {
			dist := head - i
			if dist < 0 {
				dist = -dist
			}
			if dist >= glowRadius {
				emitCell(lerpHexRGB(baseRGB, baseRGB, 0))
				continue
			}
			norm := 1.0 - float64(dist)/float64(glowRadius)
			q := norm * norm
			if q < 0.65 {
				emitCell(lerpHexRGB(baseRGB, accentRGB, q/0.65))
			} else {
				emitCell(lerpHexRGB(accentRGB, rgbText, (q-0.65)/0.35))
			}
		}
		flushRun(curFg, curCount)
		return b.String()
	}

	edgeW := max(2, width*18/100)
	if edgeW*2 >= width {
		edgeW = max(1, (width-1)/2)
	}
	edgeBase := rgbSurface1
	for i := 0; i < width; i++ {
		switch {
		case i < edgeW:
			t := float64(i+1) / float64(edgeW)
			emitCell(lerpHexRGB(edgeBase, accentRGB, t))
		case i >= width-edgeW:
			t := float64(width-i) / float64(edgeW)
			emitCell(lerpHexRGB(edgeBase, accentRGB, t))
		default:
			emitCell(lerpHexRGB(accentRGB, accentRGB, 1))
		}
	}
	flushRun(curFg, curCount)
	return b.String()
}

func (c *composer) View(width int, focused, planMode bool, placeholder string, attachments []AttachmentItem, meta composerMeta) string {
	if width < 20 {
		width = 20
	}
	accent := activeAccent(planMode)
	beam := renderHorizonBeam(width, focused, meta.Busy, planMode, meta.BeamTick)

	bodyW := width
	innerW := bodyW - 4
	if innerW < 10 {
		innerW = 10
	}
	inputInnerW := innerW - 2
	if inputInnerW < 6 {
		inputInnerW = 6
	}

	lineStyle := lipgloss.NewStyle().Background(colorMantle).Width(bodyW).Padding(0, 2)
	blankRow := lineStyle.Render("")
	rows := []string{beam, blankRow}

	if len(attachments) > 0 {
		rows = append(rows, lineStyle.Render(renderAttachmentStrip(attachments, innerW, accent)))
	}

	minLines := meta.MinInputLines
	if minLines <= 0 {
		minLines = 1
	}
	maxLines := meta.MaxInputLines
	if maxLines <= 0 {
		maxLines = 8
	}

	promptLead := lipgloss.NewStyle().Foreground(accent).Background(colorMantle).Bold(true).Render("❯ ")
	promptCont := lipgloss.NewStyle().Background(colorMantle).Render("  ")
	if !focused {
		promptLead = lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render("❯ ")
	}

	var rawLines []string
	cursorVisualRow := 0
	if len(c.runes) == 0 {
		cur := ""
		phMax := inputInnerW
		if focused {
			cur = lipgloss.NewStyle().Background(accent).Foreground(colorCrust).Render(" ")
			phMax = inputInnerW - 1
		}
		if phMax < 1 {
			phMax = 1
		}
		ph := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(ansi.Truncate(placeholder, phMax, "…"))
		wrapped := wrapLinesStrict(cur+ph, inputInnerW)
		for i, wl := range wrapped {
			prefix := promptCont
			if i == 0 {
				prefix = promptLead
			}
			rawLines = append(rawLines, prefix+wl)
		}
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
			hasCur := idx == curLine
			vRows := wrapLogicalLineRunes(lr, hasCur, curCol, inputInnerW)
			curRowInLogical := -1
			if hasCur {
				for vi, vr := range vRows {
					if curCol >= vr.startCol && curCol < vr.endCol {
						curRowInLogical = vi
						break
					}
				}
				if curRowInLogical < 0 {
					curRowInLogical = len(vRows) - 1
				}
			}
			for vi, vr := range vRows {
				prefix := promptCont
				if len(rawLines) == 0 {
					prefix = promptLead
				}
				if !hasCur || vi != curRowInLogical {
					if len(vr.runes) == 0 {
						rawLines = append(rawLines, prefix)
						continue
					}
					rawLines = append(rawLines, prefix+textSpan.Render(string(vr.runes)))
					continue
				}
				cursorVisualRow = len(rawLines)
				localCol := curCol - vr.startCol
				if localCol < 0 {
					localCol = 0
				}
				if localCol >= len(vr.runes) {
					before := textSpan.Render(string(vr.runes))
					rawLines = append(rawLines, prefix+before+cursorStyle.Render(" "))
				} else {
					before := textSpan.Render(string(vr.runes[:localCol]))
					atCur := cursorStyle.Render(string(vr.runes[localCol : localCol+1]))
					after := textSpan.Render(string(vr.runes[localCol+1:]))
					rawLines = append(rawLines, prefix+before+atCur+after)
				}
			}
		}
	}

	if len(rawLines) > maxLines {
		start := 0
		if cursorVisualRow >= maxLines {
			start = cursorVisualRow - maxLines + 1
		}
		if start > len(rawLines)-maxLines {
			start = len(rawLines) - maxLines
		}
		rawLines = rawLines[start : start+maxLines]
	}
	for _, rl := range rawLines {
		rows = append(rows, lineStyle.Render(rl))
	}
	for i := len(rawLines); i < minLines; i++ {
		rows = append(rows, lineStyle.Render(promptCont))
	}

	if metaRow := renderComposerMetaRow(innerW, accent, meta); metaRow != "" {
		rows = append(rows, blankRow, lineStyle.Render(metaRow))
	}

	rows = append(rows, blankRow)
	return strings.Join(rows, "\n")
}

func renderComposerMetaRow(innerW int, accent lipgloss.Color, meta composerMeta) string {
	agentText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.AgentLabel))
	modelText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.ModelLabel))
	effortText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.EffortLabel))
	rightText := strings.TrimSpace(hubclient.SanitizeTerminalText(meta.RightHint))
	if agentText == "" && modelText == "" && effortText == "" && !meta.PlanMode && rightText == "" {
		return ""
	}

	sep := lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(" · ")
	var leftParts []string
	if agentText != "" {
		lead := "▲ "
		if meta.Busy && strings.TrimSpace(meta.SpinnerFrame) != "" {
			lead = strings.TrimSpace(meta.SpinnerFrame) + " "
		}
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(accent).Background(colorMantle).Bold(true).Render(lead+agentText))
	}
	if modelText != "" {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(colorSubtext).Background(colorMantle).Render(modelText))
	}
	if effortText != "" {
		leftParts = append(leftParts, lipgloss.NewStyle().Foreground(colorOverlay0).Background(colorMantle).Render(effortText))
	}
	left := strings.Join(leftParts, sep)
	if meta.PlanMode {
		pill := lipgloss.NewStyle().Foreground(colorCrust).Background(colorPink).Bold(true).Render(" PLAN ")
		if left != "" {
			left += lipgloss.NewStyle().Background(colorMantle).Render(" ") + pill
		} else {
			left = pill
		}
	}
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

type composerVisualRow struct {
	runes    []rune
	startCol int
	endCol   int
}

func runeDisplayWidth(r rune) int {
	w := ansi.StringWidth(string(r))
	if w < 0 {
		return 0
	}
	return w
}

// wrapLogicalLineRunes wraps one plain logical line cleanly into visual rows within innerW cells,
// preserving exact rune indices and cursor visibility on spaces, wide runes, and hardwrap bounds.
func wrapLogicalLineRunes(lr []rune, hasCur bool, curCol, innerW int) []composerVisualRow {
	if innerW < 1 {
		innerW = 1
	}
	if len(lr) == 0 {
		return []composerVisualRow{{runes: nil, startCol: 0, endCol: 0}}
	}

	var rows []composerVisualRow
	i := 0
	for i < len(lr) {
		rowStart := i
		w := 0
		lastSpaceIdx := -1
		broke := false

		for j := i; j < len(lr); j++ {
			rw := runeDisplayWidth(lr[j])
			if rw > innerW {
				rw = innerW
			}
			if w+rw > innerW && j > rowStart {
				if lastSpaceIdx >= rowStart {
					// Keep the space in this row if cursor sits on it; otherwise break right before words after it.
					if hasCur && curCol == lastSpaceIdx {
						rows = append(rows, composerVisualRow{runes: lr[rowStart : lastSpaceIdx+1], startCol: rowStart, endCol: lastSpaceIdx + 1})
						i = lastSpaceIdx + 1
					} else {
						rows = append(rows, composerVisualRow{runes: lr[rowStart:lastSpaceIdx], startCol: rowStart, endCol: lastSpaceIdx})
						i = lastSpaceIdx + 1
					}
				} else {
					rows = append(rows, composerVisualRow{runes: lr[rowStart:j], startCol: rowStart, endCol: j})
					i = j
				}
				broke = true
				break
			}
			w += rw
			if lr[j] == ' ' {
				lastSpaceIdx = j
			}
		}
		if !broke {
			rows = append(rows, composerVisualRow{runes: lr[rowStart:], startCol: rowStart, endCol: len(lr)})
			if hasCur && curCol >= len(lr) && w >= innerW {
				rows = append(rows, composerVisualRow{runes: nil, startCol: len(lr), endCol: len(lr)})
			}
			break
		}
	}
	return rows
}
