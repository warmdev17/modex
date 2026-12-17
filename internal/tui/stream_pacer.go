package tui

import (
	"math"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
)

type streamPaceTickMsg struct {
	gen uint64
	at  time.Time
}

const (
	streamPaceInterval        = 24 * time.Millisecond
	streamImmediateRunes      = 40
	streamUnbrokenThreshold   = 2048
	streamUnbrokenChunkTarget = 1500
)

func nextStreamSlice(pending string, elapsed time.Duration) (chunk, rest string) {
	runes := []rune(pending)
	totalRunes := len(runes)
	if totalRunes == 0 {
		return "", ""
	}
	if elapsed <= 0 {
		elapsed = streamPaceInterval
	}

	frames := float64(elapsed) / float64(streamPaceInterval)
	if frames < 0.5 {
		frames = 0.5
	} else if frames > 4.0 {
		frames = 4.0
	}

	minStep := max(6, int(math.Ceil(8.0*frames)))
	propStep := int(math.Ceil(float64(totalRunes) * 0.16 * frames))
	softCap := 48
	if totalRunes > 1200 {
		softCap = max(48, int(math.Ceil(float64(totalRunes)/12.0)))
	}
	step := min(softCap, max(minStep, propStep))
	if step >= totalRunes {
		return pending, ""
	}

	cut := step
	if step >= 6 && cut < totalRunes {
		limit := min(4, totalRunes-cut)
		for off := 0; off < limit; off++ {
			if unicode.IsSpace(runes[cut+off]) {
				cut += off + 1
				break
			}
		}
	}

	for cut < totalRunes {
		if cut > 0 && runes[cut-1] == '\u200D' {
			cut++
			continue
		}
		r := runes[cut]
		if r == '\u200D' {
			cut++
			if cut < totalRunes {
				cut++
			}
			continue
		}
		if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Mc, r) || unicode.Is(unicode.Me, r) || r == '\uFE0F' || (r >= 0x1F3FB && r <= 0x1F3FF) {
			cut++
			continue
		}
		if r >= 0x1F1E6 && r <= 0x1F1FF && cut > 0 {
			riBefore := 0
			for s := cut - 1; s >= 0 && runes[s] >= 0x1F1E6 && runes[s] <= 0x1F1FF; s-- {
				riBefore++
			}
			if riBefore%2 == 1 {
				cut++
				continue
			}
		}
		break
	}

	if cut >= totalRunes {
		return pending, ""
	}
	return string(runes[:cut]), string(runes[cut:])
}

type termMarkdownLine struct {
	start         int
	contentEnd    int
	end           int
	blank         bool
	leadingIndent int
	inFenceAfter  bool
	tableLike     bool
}

func isTermTableLikeLine(trimmed string) bool {
	if trimmed == "" || !strings.ContainsRune(trimmed, '|') {
		return false
	}
	if strings.HasPrefix(trimmed, "|") || strings.HasSuffix(trimmed, "|") {
		return true
	}
	hasSep := false
	for i := 0; i < len(trimmed); i++ {
		c := trimmed[i]
		if c != '-' && c != ':' && c != '|' && c != ' ' {
			return false
		}
		if c == '|' {
			hasSep = true
		}
	}
	return hasSep && strings.Contains(trimmed, "--")
}

func scanTerminalMarkdownLines(raw string) []termMarkdownLine {
	lines := make([]termMarkdownLine, 0, 16)
	var (
		inFence   bool
		fenceChar byte
		fenceLen  int
	)
	n := len(raw)
	for i := 0; i < n; {
		lineStart := i
		nlRel := strings.IndexByte(raw[i:], '\n')
		lineEnd := n
		contentEnd := n
		if nlRel >= 0 {
			contentEnd = i + nlRel
			lineEnd = contentEnd + 1
		}
		if contentEnd > lineStart && raw[contentEnd-1] == '\r' {
			contentEnd--
		}

		spaces := 0
		for lineStart+spaces < contentEnd && raw[lineStart+spaces] == ' ' {
			spaces++
		}
		firstNonSpace := lineStart + spaces
		hasTab := firstNonSpace < contentEnd && raw[firstNonSpace] == '\t'
		effectiveIndent := spaces
		if hasTab {
			effectiveIndent = 4
		}
		trimmedStart := raw[firstNonSpace:contentEnd]
		blank := strings.TrimSpace(trimmedStart) == ""

		if !blank {
			ch := trimmedStart[0]
			if ch == '`' || ch == '~' {
				run := 0
				for run < len(trimmedStart) && trimmedStart[run] == ch {
					run++
				}
				if !inFence {
					if run >= 3 {
						info := trimmedStart[run:]
						if ch != '`' || !strings.ContainsRune(info, '`') {
							inFence = true
							fenceChar = ch
							fenceLen = run
						}
					}
				} else if ch == fenceChar && run >= fenceLen {
					if strings.TrimSpace(trimmedStart[run:]) == "" {
						inFence = false
						fenceChar = 0
						fenceLen = 0
					}
				}
			}
		}

		trimmed := strings.TrimSpace(trimmedStart)
		lines = append(lines, termMarkdownLine{
			start:         lineStart,
			contentEnd:    contentEnd,
			end:           lineEnd,
			blank:         blank,
			leadingIndent: effectiveIndent,
			inFenceAfter:  inFence,
			tableLike:     !inFence && !blank && isTermTableLikeLine(trimmed),
		})
		i = lineEnd
	}
	return lines
}

// splitTerminalMarkdown splits streaming terminal Markdown at completed blank lines outside
// fenced code blocks, or at safe line boundaries when a giant unbroken tail exceeds 2 KiB.
func splitTerminalMarkdown(raw string) (stablePrefix, activeTail string) {
	if raw == "" {
		return "", ""
	}
	lines := scanTerminalMarkdownLines(raw)
	if len(lines) == 0 {
		return "", raw
	}

	regionStartLineIdx := 0
	regionStart := lines[0].start
	lastSplitContentEnd := 0
	tailStart := 0

	advanceUnbroken := func(startLineIdx, endLineIdxInclusive, startByte, endByte int) int {
		curLineIdx := startLineIdx
		curStart := startByte
		for endByte-curStart > streamUnbrokenThreshold && curLineIdx < endLineIdxInclusive {
			targetOffset := curStart + streamUnbrokenChunkTarget
			chosenIdx := -1
			firstSafeAfter := -1
			for k := curLineIdx; k < endLineIdxInclusive; k++ {
				curLine := lines[k]
				nextLine := lines[k+1]
				safe := !curLine.inFenceAfter && !(curLine.tableLike && nextLine.tableLike)
				if safe {
					if curLine.end <= targetOffset {
						chosenIdx = k
					} else if firstSafeAfter < 0 {
						firstSafeAfter = k
					}
				}
				if curLine.end > targetOffset && chosenIdx >= 0 {
					break
				}
			}
			splitIdx := chosenIdx
			if splitIdx < 0 {
				splitIdx = firstSafeAfter
			}
			if splitIdx < 0 {
				break
			}
			lastSplitContentEnd = lines[splitIdx].contentEnd
			curLineIdx = splitIdx + 1
			curStart = lines[curLineIdx].start
			tailStart = curStart
		}
		return curStart
	}

	for idx := 0; idx < len(lines); idx++ {
		line := lines[idx]
		if line.blank && !line.inFenceAfter && idx > regionStartLineIdx {
			prevContentIdx := idx - 1
			for prevContentIdx >= regionStartLineIdx && lines[prevContentIdx].blank {
				prevContentIdx--
			}
			nextNonBlankIdx := idx + 1
			for nextNonBlankIdx < len(lines) && lines[nextNonBlankIdx].blank {
				nextNonBlankIdx++
			}
			if prevContentIdx >= regionStartLineIdx && nextNonBlankIdx < len(lines) && lines[nextNonBlankIdx].leadingIndent < 4 {
				lastSplitContentEnd = lines[prevContentIdx].contentEnd
				tailStart = lines[nextNonBlankIdx].start
				regionStartLineIdx = nextNonBlankIdx
				regionStart = tailStart
				idx = nextNonBlankIdx
				continue
			}
		}
	}

	tailStart = advanceUnbroken(regionStartLineIdx, len(lines)-1, regionStart, len(raw))
	if lastSplitContentEnd <= 0 || tailStart <= lastSplitContentEnd || tailStart >= len(raw) {
		return "", raw
	}
	stablePrefix = raw[:lastSplitContentEnd]
	activeTail = raw[tailStart:]
	if strings.TrimSpace(stablePrefix) == "" || strings.TrimSpace(activeTail) == "" {
		return "", raw
	}
	return stablePrefix, activeTail
}

func (m *Model) scheduleStreamPaceTickCmd() tea.Cmd {
	m.streamPaceGen++
	gen := m.streamPaceGen
	return tea.Tick(streamPaceInterval, func(ts time.Time) tea.Msg {
		return streamPaceTickMsg{gen: gen, at: ts}
	})
}

func (m *Model) enqueueAssistantDelta(itemID, delta string) tea.Cmd {
	if delta == "" {
		return nil
	}
	if m.streamPending != "" && itemID != "" && m.streamPendingItemID != "" && m.streamPendingItemID != itemID {
		m.flushStreamPacer()
	}
	if m.streamPending == "" && !m.streamPaceOn && utf8.RuneCountInString(delta) <= streamImmediateRunes {
		m.appendAssistantDelta(itemID, delta)
		return nil
	}

	m.streamPending += delta
	if itemID != "" {
		m.streamPendingItemID = itemID
	}
	if !m.streamPaceOn {
		chunk, rest := nextStreamSlice(m.streamPending, streamPaceInterval)
		if chunk != "" {
			m.appendAssistantDelta(m.streamPendingItemID, chunk)
		}
		m.streamPending = rest
		if m.streamPending == "" {
			m.clearStreamPacer()
			return nil
		}
		m.streamPaceOn = true
		m.streamPaceLast = time.Now()
		return m.scheduleStreamPaceTickCmd()
	}
	return nil
}

func (m *Model) flushStreamPacer() {
	if m.streamPending != "" {
		m.appendAssistantDelta(m.streamPendingItemID, m.streamPending)
	}
	m.clearStreamPacer()
}

func (m *Model) clearStreamPacer() {
	m.streamPaceGen++
	m.streamPending = ""
	m.streamPendingItemID = ""
	m.streamPaceOn = false
	m.streamPaceLast = time.Time{}
}
