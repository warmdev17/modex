package tui

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

type tableAlign int

const (
	alignLeft tableAlign = iota
	alignCenter
	alignRight
)

type parsedTable struct {
	headers  []string
	aligns   []tableAlign
	rows     [][]string
	consumed int
}

// splitTableRow splits a GFM table row into trimmed cells while preserving
// escaped pipes (\|) and pipes inside inline backtick code spans.
func splitTableRow(line string) []string {
	s := strings.TrimSpace(line)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(s, "|") {
		s = s[1:]
	}
	if strings.HasSuffix(s, "|") && !isEscapedAt(s, len(s)-1) {
		s = s[:len(s)-1]
	}

	var cells []string
	var cur strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '`' {
			ticks := countBackticks(s, i)
			if closeIdx := findClosingBackticks(s, i+ticks, ticks); closeIdx >= 0 {
				cur.WriteString(s[i : closeIdx+ticks])
				i = closeIdx + ticks
				continue
			}
			cur.WriteString(s[i : i+ticks])
			i += ticks
			continue
		}
		if s[i] == '\\' && i+1 < len(s) && s[i+1] == '|' {
			cur.WriteByte('|')
			i += 2
			continue
		}
		if s[i] == '|' {
			cells = append(cells, strings.TrimSpace(cur.String()))
			cur.Reset()
			i++
			continue
		}
		cur.WriteByte(s[i])
		i++
	}
	cells = append(cells, strings.TrimSpace(cur.String()))
	return cells
}

func isEscapedAt(s string, idx int) bool {
	bs := 0
	for i := idx - 1; i >= 0 && s[i] == '\\'; i-- {
		bs++
	}
	return bs%2 == 1
}

func countBackticks(s string, start int) int {
	n := 0
	for start+n < len(s) && s[start+n] == '`' {
		n++
	}
	return n
}

func findClosingBackticks(s string, start, tickLen int) int {
	for i := start; i < len(s); {
		if s[i] != '`' {
			i++
			continue
		}
		run := countBackticks(s, i)
		if run == tickLen {
			return i
		}
		i += run
	}
	return -1
}

func parseTableDelimiterRow(line string) ([]tableAlign, bool) {
	if !strings.Contains(line, "|") {
		return nil, false
	}
	cells := splitTableRow(line)
	if len(cells) == 0 {
		return nil, false
	}
	aligns := make([]tableAlign, len(cells))
	for i, raw := range cells {
		c := strings.TrimSpace(raw)
		if c == "" {
			return nil, false
		}
		leftColon := strings.HasPrefix(c, ":")
		rightColon := strings.HasSuffix(c, ":")
		if leftColon {
			c = c[1:]
		}
		if rightColon && len(c) > 0 {
			c = c[:len(c)-1]
		}
		if c == "" {
			return nil, false
		}
		for j := 0; j < len(c); j++ {
			if c[j] != '-' {
				return nil, false
			}
		}
		switch {
		case leftColon && rightColon:
			aligns[i] = alignCenter
		case rightColon:
			aligns[i] = alignRight
		default:
			aligns[i] = alignLeft
		}
	}
	return aligns, true
}

func parseMarkdownTable(lines []string, start int) (parsedTable, bool) {
	if start+1 >= len(lines) || !strings.Contains(lines[start], "|") {
		return parsedTable{}, false
	}
	aligns, ok := parseTableDelimiterRow(lines[start+1])
	if !ok {
		return parsedTable{}, false
	}
	headers := splitTableRow(lines[start])
	if len(headers) == 0 || len(headers) != len(aligns) {
		return parsedTable{}, false
	}
	numCols := len(headers)
	var rows [][]string
	idx := start + 2
	for idx < len(lines) {
		trimmed := strings.TrimSpace(lines[idx])
		if trimmed == "" || !strings.Contains(trimmed, "|") || strings.HasPrefix(trimmed, "```") {
			break
		}
		if level, _ := parseHeadingLine(trimmed); level > 0 {
			break
		}
		if isHorizontalRule(trimmed) {
			break
		}
		row := splitTableRow(lines[idx])
		if len(row) < numCols {
			padded := make([]string, numCols)
			copy(padded, row)
			row = padded
		} else if len(row) > numCols {
			row = row[:numCols]
		}
		rows = append(rows, row)
		idx++
	}
	return parsedTable{
		headers:  headers,
		aligns:   aligns,
		rows:     rows,
		consumed: idx - start,
	}, true
}

// splitCellBreaks splits a table cell on HTML <br>, <br/>, or <br /> tags
// outside inline code spans into separate explicit lines.
func splitCellBreaks(cell string) []string {
	if cell == "" {
		return []string{""}
	}
	var out []string
	var cur strings.Builder
	for i := 0; i < len(cell); {
		if cell[i] == '`' {
			ticks := countBackticks(cell, i)
			if closeIdx := findClosingBackticks(cell, i+ticks, ticks); closeIdx >= 0 {
				cur.WriteString(cell[i : closeIdx+ticks])
				i = closeIdx + ticks
				continue
			}
			cur.WriteString(cell[i : i+ticks])
			i += ticks
			continue
		}
		if cell[i] == '<' {
			if consumed := matchHTMLBreakTag(cell[i:]); consumed > 0 {
				out = append(out, strings.TrimSpace(cur.String()))
				cur.Reset()
				i += consumed
				continue
			}
		}
		cur.WriteByte(cell[i])
		i++
	}
	out = append(out, strings.TrimSpace(cur.String()))
	return out
}

func matchHTMLBreakTag(s string) int {
	if len(s) < 4 || s[0] != '<' {
		return 0
	}
	b := s[1]
	r := s[2]
	if (b != 'b' && b != 'B') || (r != 'r' && r != 'R') {
		return 0
	}
	i := 3
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	if i < len(s) && s[i] == '/' {
		i++
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
	}
	if i < len(s) && s[i] == '>' {
		return i + 1
	}
	return 0
}

func renderMarkdownTable(tbl parsedTable, width int, accent lipgloss.Color, pal tuiPalette) []string {
	pal = pal.resolved()
	numCols := len(tbl.headers)
	if numCols == 0 {
		return nil
	}
	if width < 8 {
		width = 8
	}

	styleSubs := func(cell string, fg lipgloss.Color, bold bool) []string {
		rawSubs := splitCellBreaks(cell)
		styled := make([]string, len(rawSubs))
		for i, sub := range rawSubs {
			if sub == "" {
				continue
			}
			styled[i] = renderInlineMarkdownWithPalette(sub, accent, fg, bold, pal)
		}
		return styled
	}

	bodySubs := make([][][]string, len(tbl.rows))
	for r, row := range tbl.rows {
		bodySubs[r] = make([][]string, numCols)
		for c, cell := range row {
			bodySubs[r][c] = styleSubs(cell, pal.Text, false)
		}
	}

	chrome := 3*numCols + 1
	avail := width - chrome
	const minColW = 6
	if avail < numCols*minColW {
		return renderStackedTable(tbl, bodySubs, width, accent, pal)
	}

	headerSubs := make([][]string, numCols)
	for c, h := range tbl.headers {
		headerSubs[c] = styleSubs(h, accent, true)
	}

	natural := make([]int, numCols)
	for c := 0; c < numCols; c++ {
		w := 3
		for _, sub := range headerSubs[c] {
			if sw := ansi.StringWidth(sub); sw > w {
				w = sw
			}
		}
		for r := range bodySubs {
			for _, sub := range bodySubs[r][c] {
				if sw := ansi.StringWidth(sub); sw > w {
					w = sw
				}
			}
		}
		natural[c] = w
	}

	colW := allocateTableColumnWidths(natural, avail, minColW)

	wrapCell := func(subs []string, w int) []string {
		var lines []string
		for _, sub := range subs {
			if sub == "" {
				lines = append(lines, "")
				continue
			}
			lines = append(lines, wrapLinesStrict(sub, w)...)
		}
		if len(lines) == 0 {
			return []string{""}
		}
		return lines
	}

	wrappedHeaders := make([][]string, numCols)
	hdrHeight := 1
	for c := 0; c < numCols; c++ {
		wrappedHeaders[c] = wrapCell(headerSubs[c], colW[c])
		if len(wrappedHeaders[c]) > hdrHeight {
			hdrHeight = len(wrappedHeaders[c])
		}
	}

	wrappedRows := make([][][]string, len(tbl.rows))
	rowHeights := make([]int, len(tbl.rows))
	hasMultiLineBody := false
	for r := range tbl.rows {
		wrappedRows[r] = make([][]string, numCols)
		rh := 1
		for c := 0; c < numCols; c++ {
			wrappedRows[r][c] = wrapCell(bodySubs[r][c], colW[c])
			if len(wrappedRows[r][c]) > rh {
				rh = len(wrappedRows[r][c])
			}
		}
		rowHeights[r] = rh
		if rh > 1 {
			hasMultiLineBody = true
		}
	}

	borderStyle := lipgloss.NewStyle().Foreground(pal.Surface1)
	makeRule := func(left, mid, right string) string {
		segs := make([]string, numCols)
		for c := 0; c < numCols; c++ {
			segs[c] = strings.Repeat("─", colW[c]+2)
		}
		return borderStyle.Render(left + strings.Join(segs, mid) + right)
	}
	vbar := borderStyle.Render("│")

	emitRow := func(cells [][]string, height int) []string {
		lines := make([]string, height)
		for y := 0; y < height; y++ {
			var b strings.Builder
			b.WriteString(vbar)
			for c := 0; c < numCols; c++ {
				text := ""
				if y < len(cells[c]) {
					text = cells[c][y]
				}
				b.WriteByte(' ')
				b.WriteString(alignTableCell(text, colW[c], tbl.aligns[c]))
				b.WriteByte(' ')
				b.WriteString(vbar)
			}
			lines[y] = b.String()
		}
		return lines
	}

	out := make([]string, 0, hdrHeight+len(tbl.rows)*2+4)
	out = append(out, makeRule("╭", "┬", "╮"))
	out = append(out, emitRow(wrappedHeaders, hdrHeight)...)
	if len(tbl.rows) > 0 {
		out = append(out, makeRule("├", "┼", "┤"))
		for r := range tbl.rows {
			out = append(out, emitRow(wrappedRows[r], rowHeights[r])...)
			if hasMultiLineBody && r < len(tbl.rows)-1 {
				out = append(out, makeRule("├", "┼", "┤"))
			}
		}
	}
	out = append(out, makeRule("╰", "┴", "╯"))
	return out
}

func allocateTableColumnWidths(natural []int, avail, minColW int) []int {
	numCols := len(natural)
	colW := make([]int, numCols)
	totalNatural := 0
	for _, n := range natural {
		totalNatural += n
	}
	if totalNatural <= avail {
		copy(colW, natural)
		return colW
	}

	locked := make([]bool, numCols)
	remaining := avail
	for {
		unassigned := 0
		for c := 0; c < numCols; c++ {
			if !locked[c] {
				unassigned++
			}
		}
		if unassigned == 0 {
			break
		}
		fair := remaining / unassigned
		if fair < minColW {
			fair = minColW
		}
		changed := false
		for c := 0; c < numCols; c++ {
			if !locked[c] && natural[c] <= fair {
				colW[c] = natural[c]
				remaining -= natural[c]
				locked[c] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	var wideIdx []int
	weightSum := 0
	for c := 0; c < numCols; c++ {
		if !locked[c] {
			wideIdx = append(wideIdx, c)
			weightSum += natural[c]
		}
	}
	if len(wideIdx) == 0 {
		return colW
	}
	used := 0
	for _, c := range wideIdx {
		share := minColW
		if weightSum > 0 {
			share = remaining * natural[c] / weightSum
		}
		if share < minColW {
			share = minColW
		}
		colW[c] = share
		used += share
	}
	for used > remaining {
		best := -1
		for _, c := range wideIdx {
			if colW[c] > minColW && (best < 0 || colW[c] > colW[best]) {
				best = c
			}
		}
		if best < 0 {
			break
		}
		colW[best]--
		used--
	}
	for rem := remaining - used; rem > 0; rem-- {
		best := wideIdx[0]
		bestDef := natural[best] - colW[best]
		for _, c := range wideIdx[1:] {
			def := natural[c] - colW[c]
			if def > bestDef {
				best = c
				bestDef = def
			}
		}
		colW[best]++
	}
	return colW
}

func alignTableCell(styled string, targetW int, align tableAlign) string {
	w := ansi.StringWidth(styled)
	if w > targetW {
		styled = ansi.Truncate(styled, targetW, "…")
		w = ansi.StringWidth(styled)
	}
	pad := targetW - w
	if pad <= 0 {
		return styled
	}
	switch align {
	case alignCenter:
		left := pad / 2
		right := pad - left
		return strings.Repeat(" ", left) + styled + strings.Repeat(" ", right)
	case alignRight:
		return strings.Repeat(" ", pad) + styled
	default:
		return styled + strings.Repeat(" ", pad)
	}
}

func renderStackedTable(tbl parsedTable, bodySubs [][][]string, width int, accent lipgloss.Color, pal tuiPalette) []string {
	sepW := width
	if sepW > 48 {
		sepW = 48
	}
	sep := lipgloss.NewStyle().Foreground(pal.Surface1).Render(strings.Repeat("─", sepW))
	indent := ""
	bodyW := width
	if width >= 10 {
		indent = "  "
		bodyW = width - 2
	}

	var out []string
	if len(tbl.rows) == 0 {
		for c := range tbl.headers {
			label := strings.Join(splitCellBreaks(tbl.headers[c]), " ")
			styled := renderInlineMarkdownWithPalette(label, accent, accent, true, pal)
			out = append(out, wrapLinesStrict(styled, width)...)
		}
		return out
	}

	for r := range tbl.rows {
		if r > 0 {
			out = append(out, sep)
		}
		for c := range tbl.headers {
			label := strings.TrimSpace(strings.Join(splitCellBreaks(tbl.headers[c]), " "))
			hdrLine := renderInlineMarkdownWithPalette(label+":", accent, accent, true, pal)
			out = append(out, wrapLinesStrict(hdrLine, width)...)
			for _, sub := range bodySubs[r][c] {
				if sub == "" {
					continue
				}
				for _, part := range wrapLinesStrict(sub, bodyW) {
					out = append(out, indent+part)
				}
			}
		}
	}
	return out
}
