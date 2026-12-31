package tui

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/hubclient"
)

func stepToggleKey(cm ChatMessage, msgIdx int) string {
	if len(cm.Tools) > 0 && cm.Tools[0].ID != "" {
		return cm.Tools[0].ID
	}
	if cm.ID != "" {
		return cm.ID
	}
	return fmt.Sprintf("msg-%d", msgIdx)
}

func (m *Model) toggleLatestStepExpanded(forceExpand bool) {
	msgs := m.activeTranscriptMessages()
	if !forceExpand {
		hasExpanded := false
		for i, cm := range msgs {
			if len(cm.Tools) > 0 && m.expandedSteps[stepToggleKey(cm, i)] {
				hasExpanded = true
				break
			}
		}
		if hasExpanded {
			clear(m.expandedSteps)
			return
		}
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if len(msgs[i].Tools) > 0 {
			m.expandedSteps[stepToggleKey(msgs[i], i)] = true
			return
		}
	}
}

func settleHistoricalRunningTools(msgs []ChatMessage, hasActiveTurn bool) {
	lastIdx := len(msgs) - 1
	for i := range msgs {
		if hasActiveTurn && i == lastIdx && msgs[i].Role == "assistant" {
			continue
		}
		changed := false
		for j := range msgs[i].Tools {
			if msgs[i].Tools[j].Status == "running" {
				msgs[i].Tools[j].Status = "completed"
				changed = true
			}
		}
		if changed {
			msgs[i].Rev++
		}
	}
}

type toolRenderKey struct {
	kind      string
	title     string
	status    string
	hasExit   bool
	exitCode  int
	detailLen int
	duration  time.Duration
}

type cachedMsgRender struct {
	role           string
	text           string
	rev            uint64
	attCount       int
	streaming      bool
	streamLive     bool
	detail         DetailLevel
	stepsExpanded  bool
	hasStepHeader  bool
	stepHeaderIdx  int
	tools          []toolRenderKey
	mdText         string
	mdLines        []string
	mdStablePrefix string
	mdStableLines  []string
	lines          []string
	rendered       bool
}

type transcriptCache struct {
	width           int
	planMode        bool
	themeRev        uint64
	compact         bool
	transparent     bool
	entries         []cachedMsgRender
	allLines        []string
	allLineMsgIdx   []int
	allLineStepKeys []string
	allLineLinks    [][]transcriptLinkHit
	visStepKeys     []string
	visLineLinks    [][]transcriptLinkHit
	renderCount     int
	mdRenderCount   int
}

func (c *transcriptCache) reset() {
	clear(c.entries)
	c.entries = c.entries[:0]
	c.allLines = c.allLines[:0]
	c.allLineMsgIdx = c.allLineMsgIdx[:0]
	c.allLineStepKeys = c.allLineStepKeys[:0]
	c.allLineLinks = c.allLineLinks[:0]
	c.visStepKeys = nil
	c.visLineLinks = nil
}

func buildToolKeys(tools []ToolEvent) []toolRenderKey {
	if len(tools) == 0 {
		return nil
	}
	keys := make([]toolRenderKey, len(tools))
	for i, tl := range tools {
		k := toolRenderKey{
			kind:      tl.Kind,
			title:     tl.Title,
			status:    tl.Status,
			detailLen: len(tl.Detail),
			duration:  tl.Duration,
		}
		if tl.ExitCode != nil {
			k.hasExit = true
			k.exitCode = *tl.ExitCode
		}
		keys[i] = k
	}
	return keys
}

func (e *cachedMsgRender) matches(cm ChatMessage, detail DetailLevel, stepsExpanded, streamLive bool) bool {
	if e.role != cm.Role || e.text != cm.Text || e.rev != cm.Rev || e.attCount != len(cm.Attachments) || e.streaming != cm.Streaming || e.streamLive != streamLive {
		return false
	}
	if len(e.tools) != len(cm.Tools) {
		return false
	}
	if len(cm.Tools) > 0 && (e.detail != detail || (detail == DetailTech && e.stepsExpanded != stepsExpanded)) {
		return false
	}
	for i, tl := range cm.Tools {
		k := e.tools[i]
		if k.kind != tl.Kind || k.title != tl.Title || k.status != tl.Status || k.detailLen != len(tl.Detail) || k.duration != tl.Duration {
			return false
		}
		if (tl.ExitCode != nil) != k.hasExit || (tl.ExitCode != nil && *tl.ExitCode != k.exitCode) {
			return false
		}
	}
	return true
}

func (m *Model) renderTranscript(width, height int, accent lipgloss.Color) string {
	pal := m.p()
	if width < 12 {
		width = 12
	}
	msgs := m.activeTranscriptMessages()
	if len(msgs) == 0 && (!m.isBusy() || m.jumpedActive) {
		m.txCache.visStepKeys = nil
		kb := m.activeKeybinds()
		welcome := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("Ready to collaborate") + "\n\n" +
			lipgloss.NewStyle().Foreground(pal.Subtext).Render(fmt.Sprintf(
				"Type a prompt below to start this thread.\nUse %s for commands, %s for Plan mode, %s to paste images.",
				keyDisplayLabel(kb.Palette), keyDisplayLabel(kb.SwitchMode), keyDisplayLabel(kb.PasteClipboard),
			))
		return lipgloss.Place(width, height, lipgloss.Left, lipgloss.Center, ansi.Wordwrap(welcome, width, ""))
	}

	c := &m.txCache
	widthChanged := c.width != width
	planChanged := c.planMode != m.planMode
	styleChanged := c.themeRev != m.themeRev || c.compact != m.cfg.CompactMessages || c.transparent != m.cfg.TransparentPrompt
	if widthChanged || styleChanged {
		c.width = width
		c.planMode = m.planMode
		c.themeRev = m.themeRev
		c.compact = m.cfg.CompactMessages
		c.transparent = m.cfg.TransparentPrompt
		clear(c.entries)
		c.entries = c.entries[:0]
	} else if planChanged {
		c.planMode = m.planMode
		for i := range c.entries {
			c.entries[i].rendered = false
			c.entries[i].lines = nil
		}
	}

	dirty := widthChanged || planChanged || styleChanged || len(c.entries) != len(msgs)
	if len(c.entries) < len(msgs) {
		c.entries = slices.Grow(c.entries, len(msgs)-len(c.entries))[:len(msgs)]
	} else if len(c.entries) > len(msgs) {
		clear(c.entries[len(msgs):])
		c.entries = c.entries[:len(msgs)]
	}

	activeTurnOn := !m.jumpedActive && m.activeTurn != ""
	for i, cm := range msgs {
		streamLive := cm.Streaming && activeTurnOn
		stepsExpanded := len(cm.Tools) > 0 && m.detail == DetailTech && m.expandedSteps[stepToggleKey(cm, i)]
		if c.entries[i].rendered && c.entries[i].matches(cm, m.detail, stepsExpanded, streamLive) {
			continue
		}
		var reuseMD []string
		var reuseMDRendered bool
		var nextStablePrefix string
		var nextStableLines []string
		if cm.Role == "assistant" && strings.TrimSpace(cm.Text) != "" {
			reuseMD, reuseMDRendered, nextStablePrefix, nextStableLines = renderAssistantMarkdownCachedWithPalette(cm, &c.entries[i], widthChanged, width, accent, pal)
		}
		lines, mdLines, mdRendered, hasStepHeader, stepHeaderIdx := renderMessageLinesWithPalette(cm, width, accent, m.detail, stepsExpanded, streamLive, reuseMD, pal, m.cfg.CompactMessages, m.cfg.TransparentPrompt)
		if mdRendered || reuseMDRendered {
			c.mdRenderCount++
		}
		c.entries[i] = cachedMsgRender{
			role:           cm.Role,
			text:           cm.Text,
			rev:            cm.Rev,
			attCount:       len(cm.Attachments),
			streaming:      cm.Streaming,
			streamLive:     streamLive,
			detail:         m.detail,
			stepsExpanded:  stepsExpanded,
			hasStepHeader:  hasStepHeader,
			stepHeaderIdx:  stepHeaderIdx,
			tools:          buildToolKeys(cm.Tools),
			mdText:         cm.Text,
			mdLines:        mdLines,
			mdStablePrefix: nextStablePrefix,
			mdStableLines:  nextStableLines,
			lines:          lines,
			rendered:       true,
		}
		c.renderCount++
		dirty = true
	}

	if dirty {
		c.allLines = c.allLines[:0]
		c.allLineMsgIdx = c.allLineMsgIdx[:0]
		c.allLineStepKeys = c.allLineStepKeys[:0]
		c.allLineLinks = c.allLineLinks[:0]
		for i, entry := range c.entries {
			if len(entry.lines) == 0 {
				continue
			}
			if len(c.allLines) > 0 && c.allLines[len(c.allLines)-1] != "" {
				c.allLines = append(c.allLines, "")
				c.allLineMsgIdx = append(c.allLineMsgIdx, -1)
				c.allLineStepKeys = append(c.allLineStepKeys, "")
				c.allLineLinks = append(c.allLineLinks, nil)
			}
			stepKey := ""
			if entry.hasStepHeader && i < len(msgs) {
				stepKey = stepToggleKey(msgs[i], i)
			}
			var msgLinks []tuiFileLink
			if i < len(msgs) && msgs[i].Role == "assistant" {
				msgLinks = extractMarkdownTranscriptLinks(msgs[i].Text)
			}
			for lineIdx, ln := range entry.lines {
				c.allLines = append(c.allLines, ln)
				c.allLineMsgIdx = append(c.allLineMsgIdx, i)
				if stepKey != "" && lineIdx == entry.stepHeaderIdx {
					c.allLineStepKeys = append(c.allLineStepKeys, stepKey)
				} else {
					c.allLineStepKeys = append(c.allLineStepKeys, "")
				}
				c.allLineLinks = append(c.allLineLinks, matchLineFileLinks(ln, msgLinks))
			}
		}
		if len(c.allLines) > 0 {
			c.allLines = append(c.allLines, "")
			c.allLineMsgIdx = append(c.allLineMsgIdx, -1)
			c.allLineStepKeys = append(c.allLineStepKeys, "")
			c.allLineLinks = append(c.allLineLinks, nil)
		}
		if m.searchActive {
			m.refreshSearchMatchesInPlace()
		}
	}

	if m.prevTotalLines > 0 && len(c.allLines) > 0 {
		m.scrollOffset = int(math.Round(float64(m.scrollOffset) * float64(len(c.allLines)) / float64(m.prevTotalLines)))
		m.prevTotalLines = 0
	} else {
		m.prevTotalLines = 0
	}

	displayLines := c.allLines
	displayStepKeys := c.allLineStepKeys
	displayLineLinks := c.allLineLinks
	if m.jumpedActive || m.loadingOlder || m.historyCursor != "" {
		bannerText := "↑ Scroll up or /older to load earlier messages"
		bannerFg := pal.Overlay0
		if m.jumpedActive {
			bannerText = "↑ Viewing earlier prompt · End or Esc returns to live transcript (0 RPCs)"
			bannerFg = accent
		} else if m.loadingOlder {
			bannerText = spinnerFrames[m.spinnerIdx%len(spinnerFrames)] + " Loading earlier messages…"
		}
		bannerRow := lipgloss.NewStyle().Foreground(bannerFg).Render(ansi.Truncate(bannerText, width, "…"))
		withBanner := make([]string, 0, len(displayLines)+2)
		withBanner = append(withBanner, bannerRow, "")
		withBanner = append(withBanner, displayLines...)
		displayLines = withBanner
		withBannerKeys := make([]string, 0, len(displayStepKeys)+2)
		withBannerKeys = append(withBannerKeys, "", "")
		withBannerKeys = append(withBannerKeys, displayStepKeys...)
		displayStepKeys = withBannerKeys
		withBannerLinks := make([][]transcriptLinkHit, 0, len(displayLineLinks)+2)
		withBannerLinks = append(withBannerLinks, nil, nil)
		withBannerLinks = append(withBannerLinks, displayLineLinks...)
		displayLineLinks = withBannerLinks
	}
	hasStreamingAsst := len(msgs) > 0 && msgs[len(msgs)-1].Role == "assistant" && msgs[len(msgs)-1].Streaming
	if !m.jumpedActive && (m.activeTurn != "" || m.pendingTurn) && !hasStreamingAsst {
		label := "Thinking…"
		if m.pendingTurn && m.activeTurn == "" {
			label = "Sending prompt…"
		}
		liveRow := lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
			lipgloss.NewStyle().Foreground(pal.Subtext).Render(label)
		withLive := make([]string, 0, len(displayLines)+3)
		withLive = append(withLive, displayLines...)
		if len(withLive) > 0 && withLive[len(withLive)-1] != "" {
			withLive = append(withLive, "")
		}
		withLive = append(withLive, liveRow, "")
		displayLines = withLive
	}

	visible, clamped := clampLines(displayLines, m.scrollOffset, height)
	m.scrollOffset = clamped
	if len(displayStepKeys) < len(displayLines) {
		paddedKeys := make([]string, len(displayLines))
		copy(paddedKeys, displayStepKeys)
		displayStepKeys = paddedKeys
	}
	c.visStepKeys, _ = clampLines(displayStepKeys, clamped, height)
	if len(displayLineLinks) < len(displayLines) {
		paddedLinks := make([][]transcriptLinkHit, len(displayLines))
		copy(paddedLinks, displayLineLinks)
		displayLineLinks = paddedLinks
	}
	c.visLineLinks = clampLinkSlices(displayLineLinks, clamped, height)
	var matchSet map[int]bool
	activeAllIdx := -1
	startDispIdx := 0
	bannerRows := m.transcriptBannerHeight()
	if m.searchActive && strings.TrimSpace(m.searchQuery) != "" && len(m.searchMatches) > 0 {
		if len(displayLines) > height {
			end := len(displayLines) - clamped
			startDispIdx = max(0, end-height)
		}
		matchSet = make(map[int]bool, len(m.searchMatches))
		for idx, allLineIdx := range m.searchMatches {
			matchSet[allLineIdx] = true
			if idx == m.searchMatchIdx {
				activeAllIdx = allLineIdx
			}
		}
	}
	padded := make([]string, 0, height)
	for visIdx, l := range visible {
		lineOut := ansi.Truncate(l, width, "")
		if matchSet != nil {
			allIdx := startDispIdx + visIdx - bannerRows
			if allIdx == activeAllIdx {
				marker := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("▎")
				lineOut = marker + ansi.Truncate(l, max(1, width-1), "")
			} else if matchSet[allIdx] {
				marker := lipgloss.NewStyle().Foreground(pal.Overlay0).Render("│")
				lineOut = marker + ansi.Truncate(l, max(1, width-1), "")
			}
		}
		padded = append(padded, lineOut)
	}
	for len(padded) < height {
		padded = append(padded, "")
	}
	return strings.Join(padded[:height], "\n")
}

func formatToolBreakdown(tools []ToolEvent) string {
	var thoughts, reads, searches, cmds, edits, agents, other int
	for _, tl := range tools {
		switch tl.Kind {
		case "thought":
			thoughts++
		case "read":
			reads++
		case "search":
			searches++
		case "command":
			cmds++
		case "file":
			edits++
		case "agent":
			agents++
		default:
			other++
		}
	}
	var parts []string
	addPart := func(n int, singular, plural string) {
		if n == 0 {
			return
		}
		if n == 1 {
			parts = append(parts, "1 "+singular)
		} else {
			parts = append(parts, fmt.Sprintf("%d %s", n, plural))
		}
	}
	addPart(thoughts, "thought", "thoughts")
	addPart(reads, "read", "reads")
	addPart(searches, "search", "searches")
	addPart(cmds, "command", "commands")
	addPart(edits, "edit", "edits")
	addPart(agents, "agent", "agents")
	addPart(other, "tool", "tools")
	return strings.Join(parts, ", ")
}

func formatToolDuration(d time.Duration) string {
	if d < 100*time.Millisecond {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	return formatElapsedShort(d)
}

func renderAssistantMarkdownCached(cm ChatMessage, prev *cachedMsgRender, widthChanged bool, width int, accent lipgloss.Color) (mdLines []string, mdRendered bool, stablePrefix string, stableLines []string) {
	return renderAssistantMarkdownCachedWithPalette(cm, prev, widthChanged, width, accent, defaultTUIPalette())
}

func renderAssistantMarkdownCachedWithPalette(cm ChatMessage, prev *cachedMsgRender, widthChanged bool, width int, accent lipgloss.Color, pal tuiPalette) (mdLines []string, mdRendered bool, stablePrefix string, stableLines []string) {
	pal = pal.resolved()
	if !widthChanged && prev != nil && prev.mdLines != nil && prev.mdText == cm.Text {
		if cm.Streaming {
			return prev.mdLines, false, prev.mdStablePrefix, prev.mdStableLines
		}
		return prev.mdLines, false, "", nil
	}
	if cm.Streaming {
		sp, tail := splitTerminalMarkdown(cm.Text)
		if sp != "" && tail != "" {
			var baseLines []string
			if !widthChanged && prev != nil && prev.mdStableLines != nil && prev.mdStablePrefix == sp {
				baseLines = prev.mdStableLines
			} else {
				baseStr := renderMarkdownWithPalette(sp, width, accent, pal)
				if baseStr != "" {
					baseLines = strings.Split(baseStr, "\n")
				}
			}
			tailStr := renderMarkdownWithPalette(tail, width, accent, pal)
			combined := make([]string, 0, len(baseLines)+16)
			combined = append(combined, baseLines...)
			if tailStr != "" {
				gap := cm.Text[len(sp) : len(cm.Text)-len(tail)]
				if strings.Count(gap, "\n") >= 2 && len(combined) > 0 && combined[len(combined)-1] != "" {
					combined = append(combined, "")
				}
				combined = append(combined, strings.Split(tailStr, "\n")...)
			}
			return combined, true, sp, baseLines
		}
	}
	rendered := renderMarkdownWithPalette(cm.Text, width, accent, pal)
	return strings.Split(rendered, "\n"), true, "", nil
}

func renderMessageLines(cm ChatMessage, width int, accent lipgloss.Color, detail DetailLevel, stepsExpanded, streamLive bool, reuseMD []string) ([]string, []string, bool, bool, int) {
	return renderMessageLinesWithPalette(cm, width, accent, detail, stepsExpanded, streamLive, reuseMD, defaultTUIPalette(), false, false)
}

var (
	tuiBrowserTargetLineRE = regexp.MustCompile(`^-\s+(@tab:[^\s]+)\s*->\s*tab_id=[^\s]+\s+source=[^\s]+(?:\s+brand=[^\s]+)?\s+title=("(?:\\.|[^"\\])*")\s+url=\S*`)
	tuiPickedElementLineRE = regexp.MustCompile(`^-\s+tab_id=[^\s]+\s+tag=([^\s]+)(?:\s+role=[^\s]+)?\s+selector="(?:\\.|[^"\\])*"\s+name=("(?:\\.|[^"\\])*")`)
)

func unquotePromptMeta(raw string) string {
	if s, err := strconv.Unquote(raw); err == nil {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(strings.Trim(raw, `"`))
}

// parseUserPromptTargetMetadata strips [Modex Browser Target] and [Modex Picked Element]
// metadata blocks appended by Android/Desktop and returns compact display chips.
func parseUserPromptTargetMetadata(raw string) (string, []string) {
	if !strings.Contains(raw, "[Modex Browser Target]") && !strings.Contains(raw, "[Modex Picked Element]") {
		return raw, nil
	}
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	var (
		kept   []string
		badges []string
		mode   string
	)
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch trimmed {
		case "[Modex Browser Target]":
			mode = "target"
			continue
		case "[Modex Picked Element]":
			mode = "picked"
			continue
		}
		if mode != "" {
			if m := tuiBrowserTargetLineRE.FindStringSubmatch(trimmed); mode == "target" && len(m) == 3 {
				title := unquotePromptMeta(m[2])
				if title == "" {
					title = m[1]
				}
				badges = append(badges, "Tab: "+ansi.Truncate(title, 36, "…"))
				continue
			}
			if m := tuiPickedElementLineRE.FindStringSubmatch(trimmed); mode == "picked" && len(m) == 3 {
				name := unquotePromptMeta(m[2])
				if name == "" {
					name = m[1]
				}
				badges = append(badges, "Element: "+ansi.Truncate(name, 32, "…"))
				continue
			}
			// Skip helper hint lines inside recognized metadata blocks; end block on blank line.
			if trimmed == "" {
				mode = ""
				continue
			}
			continue
		}
		kept = append(kept, line)
	}
	if len(badges) == 0 {
		return raw, nil
	}
	clean := strings.TrimRight(strings.Join(kept, "\n"), " \t\n")
	return clean, badges
}

func renderMessageLinesWithPalette(cm ChatMessage, width int, accent lipgloss.Color, detail DetailLevel, stepsExpanded, streamLive bool, reuseMD []string, pal tuiPalette, compact, transparent bool) ([]string, []string, bool, bool, int) {
	pal = pal.resolved()
	var allLines []string
	var mdLines []string
	mdRendered := false
	hasStepHeader := false
	stepHeaderIdx := -1

	switch cm.Role {
	case "user":
		bodyW := width
		if bodyW < 14 {
			bodyW = 14
		}
		innerW := bodyW - 4
		if innerW < 8 {
			innerW = 8
		}
		contentW := max(6, innerW-2)
		optRowBg := func(st lipgloss.Style) lipgloss.Style {
			if transparent {
				return st
			}
			return st.Background(pal.Surface0)
		}
		rowStyle := optRowBg(lipgloss.NewStyle()).Width(bodyW).Padding(0, 2)
		blankRow := rowStyle.Render("")
		lead := optRowBg(lipgloss.NewStyle().Foreground(accent).Bold(true)).Render("❯ ")
		cont := optRowBg(lipgloss.NewStyle()).Render("  ")
		if !compact {
			allLines = append(allLines, blankRow)
		}
		rowIdx := 0
		appendSlabRow := func(renderedContent string) {
			prefix := cont
			if rowIdx == 0 {
				prefix = lead
			}
			allLines = append(allLines, rowStyle.Render(prefix+renderedContent))
			rowIdx++
		}
		cleanPrompt, metaBadges := parseUserPromptTargetMetadata(cm.Text)
		if len(cm.Attachments) > 0 || len(metaBadges) > 0 {
			chipStyle := lipgloss.NewStyle().Foreground(accent).Bold(true)
			if !transparent {
				chipStyle = chipStyle.Background(pal.Mantle)
			}
			space := optRowBg(lipgloss.NewStyle()).Render(" ")
			var chips []string
			for idx := range cm.Attachments {
				chips = append(chips, chipStyle.Render("["+attachmentDisplayLabel(cm.Attachments, idx)+"]"))
			}
			for _, badge := range metaBadges {
				chips = append(chips, chipStyle.Render("["+hubclient.SanitizeTerminalText(badge)+"]"))
			}
			attLine := strings.Join(chips, space)
			for _, part := range wrapLinesStrict(attLine, contentW) {
				appendSlabRow(part)
			}
		}
		if strings.TrimSpace(cleanPrompt) != "" {
			textSpan := optRowBg(lipgloss.NewStyle().Foreground(pal.Text))
			for _, part := range wrapLinesStrict(hubclient.SanitizeTerminalText(cleanPrompt), contentW) {
				appendSlabRow(textSpan.Render(part))
			}
		}
		if !compact {
			allLines = append(allLines, blankRow)
		}

	case "assistant":
		var bodyLines []string
		if len(cm.Tools) > 0 {
			breakdown := formatToolBreakdown(cm.Tools)
			breakdownSuffix := ""
			if breakdown != "" {
				breakdownSuffix = " (" + breakdown + ")"
			}
			noun := pluralStep(len(cm.Tools))
			if detail == DetailVibe {
				hasAnyRunning := false
				latestIdx := len(cm.Tools) - 1
				runningIdx := -1
				for i, tl := range cm.Tools {
					if tl.Status == "running" {
						hasAnyRunning = true
						runningIdx = i
					}
				}
				if streamLive || hasAnyRunning {
					focusIdx := latestIdx
					if runningIdx >= 0 {
						focusIdx = runningIdx
					}
					focusTool := cm.Tools[focusIdx]
					headText := fmt.Sprintf("Working · %d %s%s", len(cm.Tools), noun, breakdownSuffix)
					if focusTool.Kind == "thought" && focusTool.Status == "running" && len(cm.Tools) == 1 {
						headText = "Thinking…"
					}
					head := lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
						lipgloss.NewStyle().Foreground(pal.Subtext).Render(ansi.Truncate(headText, max(12, width-4), "…"))
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				} else {
					// Vibe hides completed tool/command summaries for clean reading.
				}
			} else {
				hasStepHeader = true
				stepHeaderIdx = len(bodyLines)
				anyRunning := false
				failedCount := 0
				for _, tl := range cm.Tools {
					if tl.Status == "running" {
						anyRunning = true
					} else if tl.Status == "failed" {
						failedCount++
					}
				}
				if anyRunning || streamLive {
					actionHint := "click or ctrl+o expand"
					if stepsExpanded {
						actionHint = "click or ctrl+o collapse"
					}
					head := lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
						lipgloss.NewStyle().Foreground(pal.Subtext).Render(fmt.Sprintf("Working · %d %s%s · %s", len(cm.Tools), noun, breakdownSuffix, actionHint))
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				} else if !stepsExpanded {
					var head string
					if failedCount > 0 {
						head = lipgloss.NewStyle().Foreground(pal.Red).Render("✗") + " " +
							lipgloss.NewStyle().Foreground(pal.Red).Render(fmt.Sprintf("%d %s · %d failed%s", len(cm.Tools), noun, failedCount, breakdownSuffix)) +
							lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · click or ctrl+o expand")
					} else {
						head = lipgloss.NewStyle().Foreground(pal.Green).Render("▸") + " " +
							lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("%d %s completed%s · click or ctrl+o expand", len(cm.Tools), noun, breakdownSuffix))
					}
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				} else {
					head := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(fmt.Sprintf("▾ %d %s%s · click or ctrl+o collapse", len(cm.Tools), noun, breakdownSuffix))
					bodyLines = append(bodyLines, ansi.Truncate(head, width, "…"))
				}

				if stepsExpanded {
					var completedAgentIdxs []int
					for idx, tl := range cm.Tools {
						if tl.Kind == "agent" && tl.Status != "running" && tl.Status != "failed" {
							completedAgentIdxs = append(completedAgentIdxs, idx)
						}
					}
					var hiddenAgents map[int]bool
					emittedHiddenSummary := false
					if len(completedAgentIdxs) > defaultVisibleFinishedSubagents {
						keepStart := len(completedAgentIdxs) - defaultVisibleFinishedSubagents
						hiddenAgents = make(map[int]bool, keepStart)
						for _, hi := range completedAgentIdxs[:keepStart] {
							hiddenAgents[hi] = true
						}
					}
					for idx, tl := range cm.Tools {
						if hiddenAgents[idx] {
							if !emittedHiddenSummary {
								emittedHiddenSummary = true
								summary := fmt.Sprintf("  · … +%d older completed agents hidden (/agents to view all)", len(hiddenAgents))
								bodyLines = append(bodyLines, ansi.Truncate(lipgloss.NewStyle().Foreground(pal.Overlay0).Render(summary), width, "…"))
							}
							continue
						}
						if tl.Kind == "thought" {
							rail := lipgloss.NewStyle().Foreground(pal.Surface1).Render("  · ")
							var tHead string
							if tl.Status == "running" {
								tHead = lipgloss.NewStyle().Foreground(accent).Render("●") + " " +
									lipgloss.NewStyle().Foreground(pal.Yellow).Render("Thinking…")
							} else {
								dur := formatToolDuration(tl.Duration)
								if dur != "" {
									tHead = lipgloss.NewStyle().Foreground(pal.Yellow).Render("Thought") +
										lipgloss.NewStyle().Foreground(pal.Overlay0).Render(" · "+dur)
								} else {
									tHead = lipgloss.NewStyle().Foreground(pal.Yellow).Render("Thought")
								}
							}
							bodyLines = append(bodyLines, ansi.Truncate(rail+tHead, width, "…"))
							body := strings.TrimSpace(hubclient.SanitizeTerminalText(firstNonEmpty(tl.Detail, tl.Title)))
							if body != "" {
								bodyW := max(12, width-6)
								wrapped := wrapLinesStrict(body, bodyW)
								if len(wrapped) > 6 {
									wrapped = append(wrapped[:5], ansi.Truncate(strings.Join(wrapped[5:], " "), bodyW, "…"))
								}
								for _, bl := range wrapped {
									bodyLines = append(bodyLines, rail+lipgloss.NewStyle().Foreground(pal.Overlay0).Render(bl))
								}
							}
							continue
						}

						var glyph string
						titleFg := pal.Subtext
						switch tl.Status {
						case "running":
							glyph = lipgloss.NewStyle().Foreground(accent).Render("●")
							titleFg = pal.Text
						case "failed":
							glyph = lipgloss.NewStyle().Foreground(pal.Red).Render("✗")
							titleFg = pal.Red
						default:
							glyph = lipgloss.NewStyle().Foreground(pal.Green).Render("✓")
						}
						prefix := "* "
						switch tl.Kind {
						case "command":
							prefix = "$ "
						case "read":
							prefix = "→ Read "
						case "file":
							prefix = "edit "
						case "search":
							prefix = "* "
						case "agent":
							prefix = "◈ "
						}
						exitSuffix := ""
						if tl.ExitCode != nil && *tl.ExitCode != 0 {
							exitSuffix = lipgloss.NewStyle().Foreground(pal.Red).Render(fmt.Sprintf(" (exit %d)", *tl.ExitCode))
						}
						titleMax := width - 6 - ansi.StringWidth(prefix)
						if exitSuffix != "" {
							titleMax -= 10
						}
						if titleMax < 8 {
							titleMax = 8
						}
						line := "  · " + glyph + " " + lipgloss.NewStyle().Foreground(titleFg).Render(prefix+ansi.Truncate(tl.Title, titleMax, "…")) + exitSuffix
						bodyLines = append(bodyLines, ansi.Truncate(line, width, "…"))
					}
				}
			}
			if strings.TrimSpace(cm.Text) != "" && len(bodyLines) > 0 && stepsExpanded {
				bodyLines = append(bodyLines, "")
			}
		}
		if strings.TrimSpace(cm.Text) != "" {
			if reuseMD != nil {
				mdLines = reuseMD
			} else {
				rendered := renderMarkdownWithPalette(cm.Text, width, accent, pal)
				mdLines = strings.Split(rendered, "\n")
				mdRendered = true
			}
			bodyLines = append(bodyLines, mdLines...)
		} else if streamLive && len(cm.Tools) == 0 {
			bodyLines = append(bodyLines, lipgloss.NewStyle().Foreground(accent).Render("●")+" "+
				lipgloss.NewStyle().Foreground(pal.Subtext).Render("Thinking…"))
		}

		allLines = append(allLines, bodyLines...)

	case "error":
		for _, part := range wrapLinesStrict("! "+hubclient.SanitizeTerminalText(cm.Text), width) {
			allLines = append(allLines, lipgloss.NewStyle().Foreground(pal.Red).Render(part))
		}

	default:
		for _, part := range wrapLinesStrict("· "+hubclient.SanitizeTerminalText(cm.Text), width) {
			allLines = append(allLines, lipgloss.NewStyle().Foreground(pal.Subtext).Render(part))
		}
	}

	return allLines, mdLines, mdRendered, hasStepHeader, stepHeaderIdx
}

func (m *Model) streamingToolCount() int {
	for i := len(m.messages) - 1; i >= 0; i-- {
		if m.messages[i].Role == "assistant" {
			if m.messages[i].Streaming {
				return len(m.messages[i].Tools)
			}
			break
		}
	}
	return 0
}

func pluralStep(n int) string {
	if n == 1 {
		return "step"
	}
	return "steps"
}

func formatElapsedShort(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	if d < time.Minute {
		return fmt.Sprintf("%.1fs", d.Seconds())
	}
	mins := int(d.Minutes())
	rem := int(d.Seconds()) % 60
	return fmt.Sprintf("%dm %ds", mins, rem)
}

func (m *Model) hasRunningTool() bool {
	return m.runningToolTitle() != ""
}

func (m *Model) runningToolTitle() string {
	for i := len(m.messages) - 1; i >= 0; i-- {
		for j := len(m.messages[i].Tools) - 1; j >= 0; j-- {
			if m.messages[i].Tools[j].Status == "running" {
				return firstNonEmpty(m.messages[i].Tools[j].Title, m.messages[i].Tools[j].Kind)
			}
		}
	}
	return ""
}

func (m *Model) triggerLoadOlderCommand() tea.Cmd {
	if m.threadID == "" {
		m.setToast("Open a conversation first")
		return nil
	}
	if m.jumpedActive {
		m.setToast("Viewing jumped prompt — press End for live transcript or Ctrl+G for earlier anchor")
		return nil
	}
	if m.loadingOlder {
		m.setToast("Already loading earlier messages…")
		return nil
	}
	if m.historyCursor == "" {
		m.setToast("No earlier messages remaining")
		return nil
	}
	m.loadingOlder = true
	return m.loadOlderHistoryCmd()
}

func matchLineFileLinks(renderedLine string, links []tuiFileLink) []transcriptLinkHit {
	if len(links) == 0 || renderedLine == "" {
		return nil
	}
	plain := ansi.Strip(renderedLine)
	if plain == "" {
		return nil
	}
	var hits []transcriptLinkHit
	for _, fl := range links {
		if fl.Label == "" {
			continue
		}
		searchFrom := 0
		for searchFrom < len(plain) {
			rel := strings.Index(plain[searchFrom:], fl.Label)
			if rel < 0 {
				break
			}
			idx := searchFrom + rel
			colStart := ansi.StringWidth(plain[:idx])
			colEnd := colStart + ansi.StringWidth(fl.Label)
			hits = append(hits, transcriptLinkHit{colStart: colStart, colEnd: colEnd, link: fl})
			searchFrom = idx + len(fl.Label)
		}
	}
	return hits
}

func clampLinkSlices(lines [][]transcriptLinkHit, offsetFromBottom, height int) [][]transcriptLinkHit {
	if height <= 0 {
		return nil
	}
	total := len(lines)
	if total <= height {
		return lines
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
	return lines[start:end]
}

func (m *Model) maybeLoadOlderHistory() tea.Cmd {
	if m.jumpedActive || m.threadID == "" || m.historyCursor == "" || m.loadingOlder {
		return nil
	}
	bodyH := m.lastBodyH
	if bodyH < 6 {
		bodyH = max(6, m.height-9)
	}
	maxOff := max(0, len(m.txCache.allLines)-bodyH-3)
	if m.scrollOffset >= maxOff {
		m.loadingOlder = true
		return m.loadOlderHistoryCmd()
	}
	return nil
}

func (m *Model) prependOlderMessages(older []ChatMessage) int {
	if len(older) == 0 {
		return 0
	}
	settleHistoricalRunningTools(older, false)
	var add []ChatMessage
	for _, cm := range older {
		if cm.ID != "" {
			if _, seenAsst := m.historyAsst[cm.ID]; (cm.Role == "user" && m.historyUsers[cm.ID]) ||
				(cm.Role == "assistant" && seenAsst) ||
				slices.ContainsFunc(m.messages, func(e ChatMessage) bool { return e.ID == cm.ID }) {
				continue
			}
		}
		if cm.ID != "" && cm.Role == "user" {
			m.historyUsers[cm.ID] = true
		}
		if cm.ID != "" && cm.Role == "assistant" {
			m.historyAsst[cm.ID] = cm.Text
		}
		for _, tl := range cm.Tools {
			if tl.ID != "" {
				m.historyTools[tl.ID] = true
			}
		}
		add = append(add, cm)
	}
	mergedTools := 0
	if len(add) > 0 && len(m.messages) > 0 {
		last := add[len(add)-1]
		if last.Role == "assistant" && strings.TrimSpace(last.Text) == "" && len(last.Attachments) == 0 && len(last.Tools) > 0 && m.messages[0].Role == "assistant" {
			existingIDs := make(map[string]bool, len(m.messages[0].Tools))
			for _, tl := range m.messages[0].Tools {
				if tl.ID != "" {
					existingIDs[tl.ID] = true
				}
			}
			var toPrepend []ToolEvent
			for _, tl := range last.Tools {
				if tl.ID != "" && existingIDs[tl.ID] {
					continue
				}
				if tl.ID != "" {
					existingIDs[tl.ID] = true
				}
				toPrepend = append(toPrepend, tl)
			}
			if len(toPrepend) > 0 {
				m.messages[0].Tools = append(toPrepend, m.messages[0].Tools...)
				m.messages[0].Rev++
				mergedTools = len(toPrepend)
			}
			add = add[:len(add)-1]
		}
	}
	if len(add) == 0 && mergedTools == 0 {
		return 0
	}
	if len(add) > 0 {
		m.messages = append(add, m.messages...)
	}
	m.txCache.entries = nil
	return len(add) + mergedTools
}
