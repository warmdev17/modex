package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	n := 0
	for idx := range s {
		if idx > maxBytes {
			return s[:n]
		}
		n = idx
	}
	if len(s) > maxBytes {
		return s[:n]
	}
	return s
}

func (m *Model) activeTranscriptMessages() []ChatMessage {
	if m != nil && m.jumpedActive {
		return m.jumpedMessages
	}
	return m.messages
}

func (m *Model) activePromptAnchor() *PromptAnchor {
	if m != nil && m.jumpedActive {
		return m.jumpedAnchor
	}
	return m.promptAnchor
}

func (m *Model) ensureTranscriptLines(accent lipgloss.Color) {
	msgs := m.activeTranscriptMessages()
	if m == nil || len(msgs) == 0 {
		return
	}
	sideW := m.sidebarWidth()
	mainW := m.width - sideW
	if mainW < 24 {
		mainW = m.width
	}
	w := max(12, mainW-4)
	h := m.transcriptViewportHeight()
	_ = m.renderTranscript(w, h, accent)
}

func (m *Model) transcriptBannerHeight() int {
	if m != nil && (m.jumpedActive || m.loadingOlder || m.historyCursor != "") {
		return 2
	}
	return 0
}

func (m *Model) transcriptLiveRowTail(msgs []ChatMessage) int {
	if m == nil || m.jumpedActive {
		return 0
	}
	hasStreamingAsst := len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" && msgs[len(msgs)-1].Streaming
	if (m.activeTurn != "" || m.pendingTurn) && !hasStreamingAsst {
		return 2
	}
	return 0
}

func (m *Model) transcriptViewportHeight() int {
	if m == nil {
		return 16
	}
	if m.lastBodyH >= 3 {
		return m.lastBodyH
	}
	if m.height <= 0 {
		return 16
	}
	return max(3, m.height-11)
}

func (m *Model) scrollToTranscriptLine(allLineIdx int, center bool) {
	if m == nil {
		return
	}
	m.ensureTranscriptLines(m.p().activeAccent(m.planMode))
	if allLineIdx < 0 || allLineIdx >= len(m.txCache.allLines) {
		return
	}
	msgs := m.activeTranscriptMessages()
	banner := m.transcriptBannerHeight()
	liveTail := m.transcriptLiveRowTail(msgs)
	total := len(m.txCache.allLines) + banner + liveTail
	bodyH := m.transcriptViewportHeight()
	if total <= bodyH {
		m.scrollOffset = 0
		return
	}
	dispIdx := banner + allLineIdx
	var offset int
	if center {
		targetBottom := dispIdx + bodyH/2 + 1
		offset = total - targetBottom
	} else {
		offset = total - (dispIdx + bodyH)
	}
	maxOff := total - bodyH
	if offset < 0 {
		offset = 0
	}
	if offset > maxOff {
		offset = maxOff
	}
	m.scrollOffset = offset
}

func (m *Model) openSearch(initialQuery string) {
	if strings.TrimSpace(m.threadID) == "" {
		m.setToast("Open a conversation first to search")
		return
	}
	m.searchActive = true
	if initialQuery != "" {
		m.searchQuery = initialQuery
	}
	m.recomputeSearchMatches(true)
}

func (m *Model) closeSearch() {
	m.searchActive = false
	m.searchQuery = ""
	m.searchMatches = nil
	m.searchMatchIdx = 0
}

func (m *Model) refreshSearchMatchesInPlace() {
	prevActiveLine := -1
	if m.searchMatchIdx >= 0 && m.searchMatchIdx < len(m.searchMatches) {
		prevActiveLine = m.searchMatches[m.searchMatchIdx]
	}
	m.searchMatches = nil
	q := strings.ToLower(strings.TrimSpace(m.searchQuery))
	if q == "" {
		m.searchMatchIdx = 0
		return
	}
	for i, ln := range m.txCache.allLines {
		plain := strings.ToLower(ansi.Strip(ln))
		if plain != "" && strings.Contains(plain, q) {
			m.searchMatches = append(m.searchMatches, i)
		}
	}
	if len(m.searchMatches) == 0 {
		m.searchMatchIdx = 0
		return
	}
	if prevActiveLine >= 0 {
		bestIdx := 0
		bestDist := 1 << 30
		for i, li := range m.searchMatches {
			d := li - prevActiveLine
			if d < 0 {
				d = -d
			}
			if d < bestDist {
				bestDist = d
				bestIdx = i
			}
		}
		m.searchMatchIdx = bestIdx
		return
	}
	if m.searchMatchIdx < 0 || m.searchMatchIdx >= len(m.searchMatches) {
		m.searchMatchIdx = len(m.searchMatches) - 1
	}
}

func (m *Model) recomputeSearchMatches(jumpLatest bool) {
	m.searchMatches = nil
	m.searchMatchIdx = 0
	q := strings.ToLower(strings.TrimSpace(m.searchQuery))
	if q == "" {
		return
	}
	m.ensureTranscriptLines(m.p().activeAccent(m.planMode))
	m.refreshSearchMatchesInPlace()
	if len(m.searchMatches) == 0 {
		return
	}
	if jumpLatest {
		m.searchMatchIdx = len(m.searchMatches) - 1
	} else if m.searchMatchIdx >= len(m.searchMatches) {
		m.searchMatchIdx = len(m.searchMatches) - 1
	}
	m.scrollToTranscriptLine(m.searchMatches[m.searchMatchIdx], true)
}

func (m *Model) stepSearchMatch(delta int) {
	if len(m.searchMatches) == 0 {
		return
	}
	n := len(m.searchMatches)
	m.searchMatchIdx = ((m.searchMatchIdx+delta)%n + n) % n
	m.scrollToTranscriptLine(m.searchMatches[m.searchMatchIdx], true)
}

func (m *Model) handleSearchKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.closeSearch()
		return m, nil
	case tea.KeyEnter, tea.KeyDown:
		m.stepSearchMatch(1)
		return m, nil
	case tea.KeyUp:
		m.stepSearchMatch(-1)
		return m, nil
	case tea.KeyCtrlU:
		m.searchQuery = ""
		m.recomputeSearchMatches(true)
		return m, nil
	case tea.KeyCtrlW:
		r := []rune(strings.TrimRight(m.searchQuery, " "))
		for len(r) > 0 && r[len(r)-1] != ' ' {
			r = r[:len(r)-1]
		}
		m.searchQuery = string(r)
		m.recomputeSearchMatches(true)
		return m, nil
	case tea.KeyBackspace:
		if len(m.searchQuery) > 0 {
			r := []rune(m.searchQuery)
			m.searchQuery = string(r[:len(r)-1])
			m.recomputeSearchMatches(true)
		}
		return m, nil
	case tea.KeySpace:
		m.searchQuery += " "
		m.recomputeSearchMatches(true)
		return m, nil
	case tea.KeyRunes:
		m.searchQuery += string(msg.Runes)
		m.recomputeSearchMatches(true)
		return m, nil
	}
	return m, nil
}

func renderSearchBarWithPalette(query string, matchIdx, matchCount, width int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	innerW := max(16, width-4)
	replacer := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")
	cleanQ := replacer.Replace(hubclient.SanitizeTerminalText(query))
	countText := "type to search"
	countColor := pal.Overlay0
	if strings.TrimSpace(query) != "" {
		if matchCount == 0 {
			countText = "0 matches"
			countColor = pal.Yellow
		} else {
			countText = fmt.Sprintf("%d/%d", matchIdx+1, matchCount)
			countColor = pal.Green
		}
	}
	hints := " · Enter/↓/↑ · Esc"
	rightPlainLen := lipgloss.Width(countText) + lipgloss.Width(hints)
	maxQ := max(4, innerW-len("Find: _")-rightPlainLen-2)
	cleanQ = ansi.Truncate(cleanQ, maxQ, "…")

	var bg lipgloss.Color
	if !pal.Transparent {
		bg = pal.Mantle
	}
	optBg := func(st lipgloss.Style) lipgloss.Style {
		if bg != "" {
			return st.Background(bg)
		}
		return st
	}
	left := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true)).Render("Find: ") +
		optBg(lipgloss.NewStyle().Foreground(pal.Text)).Render(cleanQ) +
		optBg(lipgloss.NewStyle().Foreground(accent)).Render("_")
	right := optBg(lipgloss.NewStyle().Foreground(countColor).Bold(true)).Render(countText) +
		optBg(lipgloss.NewStyle().Foreground(pal.Overlay0)).Render(hints)
	gap := max(1, innerW-lipgloss.Width(left)-lipgloss.Width(right))
	spacer := strings.Repeat(" ", gap)
	if bg != "" {
		spacer = lipgloss.NewStyle().Background(bg).Render(spacer)
	}
	row := left + spacer + right
	if pal.Transparent {
		return lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Padding(0, 1).
			Width(max(16, width-2)).
			Render(row)
	}
	return lipgloss.NewStyle().
		Background(bg).
		Foreground(pal.Text).
		Padding(0, 2).
		Width(width).
		Render(row)
}

func (m *Model) openPromptJumpOverlay() tea.Cmd {
	if strings.TrimSpace(m.threadID) == "" {
		m.setToast("Open a conversation first to jump between prompts")
		return nil
	}
	m.pendingResume = false
	m.overlay = OverlayPromptJump
	m.ovFilter = ""
	m.ovSelected = 0
	return nil
}

func (m *Model) promptJumpOptions() []PickerOption {
	msgs := m.activeTranscriptMessages()
	var userIdx []int
	for i := range msgs {
		if msgs[i].Role == "user" {
			userIdx = append(userIdx, i)
		}
	}
	var opts []PickerOption
	if m.jumpedActive {
		opts = append(opts, PickerOption{
			ID:       "jump-live",
			Title:    "↓ Return to live transcript (0 RPCs)",
			Subtitle: "Restore latest messages and live scroll position",
			Badge:    "live",
		})
	}
	seenIDs := make(map[string]bool, len(userIdx))
	for k := len(userIdx) - 1; k >= 0; k-- {
		idx := userIdx[k]
		cm := msgs[idx]
		if id := strings.TrimSpace(cm.ID); id != "" {
			seenIDs[id] = true
		}
		preview := singleLineTruncate(hubclient.SanitizeTerminalText(cm.Text), 96)
		if preview == "" && len(cm.Attachments) > 0 {
			preview = fmt.Sprintf("[%d attachment(s)]", len(cm.Attachments))
		}
		if preview == "" {
			preview = "(empty prompt)"
		}
		opts = append(opts, PickerOption{
			ID:       fmt.Sprintf("prompt:%d", idx),
			Title:    preview,
			Subtitle: fmt.Sprintf("Jump to loaded user prompt #%d", k+1),
			Badge:    fmt.Sprintf("#%d", k+1),
		})
	}
	seenCursors := make(map[string]bool, len(m.promptIndex)+1)
	for i := len(m.promptIndex) - 1; i >= 0; i-- {
		entry := m.promptIndex[i]
		cur := strings.TrimSpace(entry.Cursor)
		if cur == "" {
			continue
		}
		eid := strings.TrimSpace(entry.ID)
		if (eid != "" && seenIDs[eid]) || seenCursors[cur] {
			continue
		}
		seenCursors[cur] = true
		if eid != "" {
			seenIDs[eid] = true
		}
		prev := singleLineTruncate(hubclient.SanitizeTerminalText(entry.Preview), 96)
		opts = append(opts, PickerOption{
			ID:          "anchor:" + cur,
			Title:       firstNonEmpty(prev, "(earlier prompt)"),
			Subtitle:    "O(1) jump to session prompt",
			Badge:       fmt.Sprintf("#%d", i+1),
			PayloadText: eid,
		})
	}
	if anchor := m.activePromptAnchor(); anchor != nil && strings.TrimSpace(anchor.Cursor) != "" {
		cur := strings.TrimSpace(anchor.Cursor)
		aid := strings.TrimSpace(anchor.ID)
		if !seenCursors[cur] && (aid == "" || !seenIDs[aid]) {
			prev := singleLineTruncate(hubclient.SanitizeTerminalText(anchor.Preview), 96)
			opts = append(opts, PickerOption{
				ID:          "anchor:" + cur,
				Title:       "↑ Earlier prompt: " + firstNonEmpty(prev, "Jump via host anchor"),
				Subtitle:    "O(1) jump to earlier prompt without scrolling",
				Badge:       "O(1)",
				PayloadText: aid,
			})
		}
	}
	if len(opts) == 0 {
		opts = append(opts, PickerOption{
			ID:       "prompt-empty",
			Title:    "No user prompts loaded yet",
			Subtitle: "Send a prompt or run /older to load earlier turns",
			Badge:    "empty",
			Disabled: true,
		})
	}
	return filterPickerOptions(opts, m.ovFilter)
}

func (m *Model) jumpToPromptMessage(msgIdx int) bool {
	msgs := m.activeTranscriptMessages()
	if m == nil || msgIdx < 0 || msgIdx >= len(msgs) {
		return false
	}
	m.ensureTranscriptLines(m.p().activeAccent(m.planMode))
	for lineIdx, owner := range m.txCache.allLineMsgIdx {
		if owner == msgIdx {
			m.scrollToTranscriptLine(lineIdx, false)
			return true
		}
	}
	return false
}

func (m *Model) jumpPromptAnchorCmd(openGen uint64, tid, ws, cursor, anchorID string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	cleanCursor := strings.TrimSpace(cursor)
	cleanAnchorID := strings.TrimSpace(anchorID)
	if strings.TrimSpace(tid) == "" || cleanCursor == "" {
		return nil
	}
	if hub == nil {
		return func() tea.Msg {
			return promptAnchorJumpedMsg{gen: openGen, threadID: tid, targetAnchorID: cleanAnchorID, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		jctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		raw, err := hub.Call(jctx, "threads/read", map[string]any{
			"thread_id":            tid,
			"workspace":            ws,
			"include_turns":        true,
			"include_prompt_index": true,
			"cursor":               cleanCursor,
			"limit":                defaultHistoryReadLimit,
		})
		if err != nil {
			return promptAnchorJumpedMsg{gen: openGen, threadID: tid, targetAnchorID: cleanAnchorID, err: err}
		}
		var hist historyWirePayload
		if json.Unmarshal(raw, &hist) != nil {
			return promptAnchorJumpedMsg{gen: openGen, threadID: tid, targetAnchorID: cleanAnchorID, err: errors.New("invalid threads/read response")}
		}
		next := strings.TrimSpace(hist.NextCursor)
		if next == cleanCursor {
			next = ""
		}
		msgs, finalCursor, anchor := backfillHistoryPages(jctx, hub, tid, ws, hist.Messages, next, hist.PromptAnchor, cleanCursor)
		return promptAnchorJumpedMsg{
			gen:            openGen,
			threadID:       tid,
			targetAnchorID: cleanAnchorID,
			messages:       msgs,
			nextCursor:     finalCursor,
			promptAnchor:   anchor,
			promptIndex:    hist.PromptIndex,
		}
	}
}

func renderRenameSessionModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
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
	if modalW > 72 {
		modalW = 72
	}
	if modalW < 36 {
		modalW = 36
	}
	boxW := modalW
	innerW := modalW - 4
	var bg lipgloss.Color
	var inputBg lipgloss.Color
	if !transparent {
		bg = pal.Surface0
		inputBg = pal.Mantle
	} else {
		boxW = max(16, modalW-2)
		innerW = max(12, boxW-4)
	}

	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render("Rename Conversation")
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("Enter save · Esc cancel")
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if gap < 1 {
		avail := max(8, innerW-lipgloss.Width(titleRight)-2)
		titleLeft = optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render(ansi.Truncate("Rename", avail, "…"))
		gap = max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight))
	}
	titleBar := titleLeft + bgSpaces(gap, bg) + titleRight
	sep := ""
	if bg != "" {
		sep = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	} else {
		sep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	}

	replacer := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")
	cleanInput := replacer.Replace(hubclient.SanitizeTerminalText(m.renameInput))
	cleanInput = ansi.Truncate(cleanInput, max(4, innerW-6), "…")
	inputContent := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("> ") +
		lipgloss.NewStyle().Foreground(pal.Text).Render(cleanInput) +
		lipgloss.NewStyle().Foreground(accent).Render("_")
	var inputBar string
	if transparent {
		inputBar = lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Padding(0, 1).
			Width(max(8, innerW-2)).
			Render(inputContent)
	} else {
		inputBar = lipgloss.NewStyle().
			Background(inputBg).
			Padding(0, 1).
			Width(innerW).
			Render(lipgloss.NewStyle().Foreground(accent).Background(inputBg).Bold(true).Render("> ") +
				lipgloss.NewStyle().Foreground(pal.Text).Background(inputBg).Render(cleanInput) +
				lipgloss.NewStyle().Foreground(accent).Background(inputBg).Render("_"))
	}

	hint := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Width(innerW).Render("Updates conversation title on host and synced clients")
	content := titleBar + "\n" + sep + "\n" + inputBar + "\n" + sep + "\n" + hint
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

func (m *Model) handleRenameSessionKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		if m.renameReturnToSessions {
			m.renameReturnToSessions = false
			m.overlay = OverlaySessionPicker
			m.clampSessionOverlaySelection()
		} else {
			m.overlay = OverlayNone
			m.ovFilter = ""
			m.ovSelected = 0
		}
		return m, nil
	case tea.KeyEnter:
		clean := strings.Join(strings.Fields(hubclient.SanitizeTerminalText(m.renameInput)), " ")
		if clean == "" {
			m.setToast("Title cannot be empty")
			return m, nil
		}
		clean = truncateUTF8Bytes(clean, 200)
		tid := m.renameTargetID
		ws := m.renameTargetWS
		ret := m.renameReturnToSessions
		m.renameReturnToSessions = false
		if ret {
			m.overlay = OverlaySessionPicker
			m.clampSessionOverlaySelection()
		} else {
			m.overlay = OverlayNone
			m.ovFilter = ""
			m.ovSelected = 0
		}
		return m, m.renameSessionCmd(tid, ws, clean)
	case tea.KeyCtrlU:
		m.renameInput = ""
		return m, nil
	case tea.KeyCtrlW:
		r := []rune(strings.TrimRight(m.renameInput, " "))
		for len(r) > 0 && r[len(r)-1] != ' ' {
			r = r[:len(r)-1]
		}
		m.renameInput = string(r)
		return m, nil
	case tea.KeyBackspace:
		if len(m.renameInput) > 0 {
			r := []rune(m.renameInput)
			m.renameInput = string(r[:len(r)-1])
		}
		return m, nil
	case tea.KeySpace:
		m.renameInput += " "
		return m, nil
	case tea.KeyRunes:
		m.renameInput += string(msg.Runes)
		return m, nil
	}
	return m, nil
}
