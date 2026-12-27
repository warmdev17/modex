package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
)

func builtInPaletteActions() []PaletteAction {
	return builtInPaletteActionsWithKeybinds(clientconfig.DefaultTUIKeybindings())
}

func builtInPaletteActionsWithKeybinds(kb clientconfig.TUIKeybindings) []PaletteAction {
	kb = kb.Normalize()
	return []PaletteAction{
		{ID: "new_chat", Title: "New chat session", Description: "Pick a ready runtime and start a fresh thread", Shortcut: "/new"},
		{ID: "go_home", Title: "Launch / Home screen", Description: "Return to welcome screen and agent switcher", Shortcut: "/home"},
		{ID: "switch_session", Title: "Switch conversation", Description: "Open, rename (Ctrl+R) or delete (Ctrl+X) threads", Shortcut: "/sessions"},
		{ID: "switch_host", Title: "Switch host (Local / SSH / Relay)", Description: "Connect, test, pair or manage remote modex-host targets", Shortcut: "/hosts"},
		{ID: "start_local_host", Title: "Start local modex-host", Description: "Launch the local background modex-host service", Shortcut: "/host start"},
		{ID: "cloud_account", Title: "Modex Cloud account & relay", Description: "Sign in via browser, discover Cloud computers & link this host", Shortcut: "/cloud"},
		{ID: "snippets", Title: "Prompt snippets (/snip)", Description: "Insert, search, create or edit synced prompt templates", Shortcut: "/snip"},
		{ID: "resume_last", Title: "Resume last session", Description: "Reopen the most recent exited conversation or run", Shortcut: "/resume"},
		{ID: "rename_session", Title: "Rename conversation", Description: "Rename the active thread on host & synced clients", Shortcut: "/rename"},
		{ID: "export_transcript", Title: "Export conversation as Markdown", Description: "Save the active transcript atomically as .md", Shortcut: "/export"},
		{ID: "fork_session", Title: "Fork conversation", Description: "Branch the active thread into a new session", Shortcut: "/fork"},
		{ID: "pin_session", Title: "Pin / unpin conversation", Description: "Toggle pin on the active thread (shared with Desktop)", Shortcut: "/pin"},
		{ID: "queue_list", Title: "Follow-up prompt queue", Description: "Show queued prompts for the active conversation", Shortcut: "/queue"},
		{ID: "delete_session", Title: "Delete conversation", Description: "Delete the active thread (confirms first)", Shortcut: "/delete"},
		{ID: "checkpoints", Title: "Checkpoints & undo", Description: "List, preview diff, restore or undo workspace snapshots", Shortcut: "/checkpoints"},
		{ID: "browse_files", Title: "Browse workspace files", Description: "View code with syntax highlighting or open in $EDITOR", Shortcut: "/files"},
		{ID: "subagents", Title: "Subagent activity", Description: "Filter running/completed subagents or hide older entries", Shortcut: "/agents"},
		{ID: "find_in_chat", Title: "Find in conversation", Description: "Search transcript messages live in this thread", Shortcut: "Ctrl+F"},
		{ID: "global_search", Title: "Search across sessions", Description: "Search titles & cached messages (Vietnamese NFC/NFD aware)", Shortcut: "/search"},
		{ID: "bookmarks", Title: "Message bookmarks", Description: "List, jump to, or remove saved message bookmarks", Shortcut: "/bookmark"},
		{ID: "insights", Title: "Session insights", Description: "Context usage, turn durations, tool breakdown & diff stats", Shortcut: "/insights"},
		{ID: "jump_prompt", Title: "Jump to user prompt", Description: "Jump to a loaded prompt or earlier host prompt anchor", Shortcut: "Ctrl+G"},
		{ID: "switch_model", Title: "Switch model", Description: "Select runtime model for this session (Ctrl+S set default)", Shortcut: "/model"},
		{ID: "set_default_model", Title: "Set current model as default", Description: "Save active model & effort as default for this agent", Shortcut: "/model default"},
		{ID: "clear_default_model", Title: "Clear default model", Description: "Remove saved default model for the active agent", Shortcut: "/model default clear"},
		{ID: "set_default_agent", Title: "Set current agent as default", Description: "Always start Home on the active agent runtime", Shortcut: "/agent default"},
		{ID: "switch_effort", Title: "Reasoning / thinking effort", Description: "Choose effort or Antigravity thinking level", Shortcut: "/effort"},
		{ID: "switch_mode", Title: "Switch mode", Description: "Toggle Plan mode or ACP/OpenCode session mode", Shortcut: "/mode"},
		{ID: "switch_planner", Title: "Orchestrator Planner", Description: "Select Antigravity Orchestrator planner model & effort", Shortcut: "/planner"},
		{ID: "switch_executor", Title: "Orchestrator Executor", Description: "Select Antigravity Orchestrator executor model & effort", Shortcut: "/executor"},
		{ID: "switch_permissions", Title: "Session permissions", Description: "Inspect or switch execution permission profile", Shortcut: "/permissions"},
		{ID: "accounts", Title: "Host Accounts & Sign-in", Description: "Manage Codex, Claude, OpenCode host accounts", Shortcut: "/accounts"},
		{ID: "orch", Title: "Orchestrator Roles & Runs", Description: "Inspect role routing & pipeline runs", Shortcut: "/orch"},
		{ID: "stash", Title: "Git Stashes", Description: "Save, pop, apply, or drop workspace stashes", Shortcut: "/stash"},
		{ID: "takeover", Title: "Take over session", Description: "Claim active writer ownership on this session", Shortcut: "/takeover"},
		{ID: "update", Title: "Host Release Update", Description: "Check or apply signed modex-host updates", Shortcut: "/update"},
		{ID: "load_older", Title: "Load earlier messages", Description: "Fetch older conversation history via next_cursor", Shortcut: "/older"},
		{ID: "show_usage", Title: "Usage & quota limits", Description: "Inspect context window and provider rate limits", Shortcut: "/usage"},
		{ID: "paste_clipboard", Title: "Paste image or text from clipboard", Description: "Attach clipboard screenshot or file path (/paste or /attach)", Shortcut: keyDisplayLabel(kb.PasteClipboard)},
		{ID: "toggle_detail", Title: "Toggle Vibe / Tech detail", Description: "Show compact summary vs full tool commands/paths", Shortcut: keyDisplayLabel(kb.ToggleDetail)},
		{ID: "toggle_sidebar", Title: "Toggle cockpit sidebar", Description: "Show/hide Sessions, Quota, Workers & Worktrees", Shortcut: keyDisplayLabel(kb.ToggleSidebar)},
		{ID: "switch_theme", Title: "Switch UI theme", Description: "Browse 19 Dark & Light themes with live preview", Shortcut: "/theme"},
		{ID: "switch_accent", Title: "Switch accent color", Description: "Pick from 9 curated accent presets", Shortcut: "/accent"},
		{ID: "show_keybindings", Title: "Customize keybindings", Description: "View or rebind Modex TUI keyboard shortcuts", Shortcut: "/keys"},
		{ID: "tui_settings", Title: "TUI Settings", Description: "Configure layout, transparency, chrome & ~/.config/modex/", Shortcut: "/settings"},
		{ID: "jump_last_alert", Title: "Jump to last alert", Description: "Open thread or orchestrator run from latest notification", Shortcut: "/jump"},
		{ID: "copy_last", Title: "Copy last assistant reply", Description: "Write last assistant reply via SSH-safe OSC 52", Shortcut: keyDisplayLabel(kb.CopyLast)},
		{ID: "stop_turn", Title: "Stop active turn", Description: "Interrupt in-flight generation", Shortcut: "Esc"},
		{ID: "quit", Title: "Quit Modex TUI", Description: "Detach Hub cleanly without stopping host agents", Shortcut: "Ctrl+C"},
	}
}

func fuzzyMatchScore(query, target string) (bool, int) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true, 100
	}
	t := strings.ToLower(target)
	if strings.HasPrefix(t, q) {
		return true, 1000 - len(t)
	}
	if idx := strings.Index(t, q); idx >= 0 {
		return true, 600 - idx*4 - len(t)
	}
	qr := []rune(q)
	tr := []rune(t)
	qi := 0
	firstMatch := -1
	lastMatch := 0
	for i, r := range tr {
		if r == qr[qi] {
			if firstMatch < 0 {
				firstMatch = i
			}
			lastMatch = i
			qi++
			if qi == len(qr) {
				return true, 250 - (lastMatch - firstMatch) - firstMatch
			}
		}
	}
	return false, 0
}

func filterPaletteActions(actions []PaletteAction, query string) []PaletteAction {
	type ranked struct {
		action PaletteAction
		score  int
	}
	var matches []ranked
	for _, a := range actions {
		ok1, s1 := fuzzyMatchScore(query, a.Title)
		ok2, s2 := fuzzyMatchScore(query, a.Description+" "+a.Shortcut)
		if !ok1 && !ok2 {
			continue
		}
		best := s1
		if !ok1 || s2 > best {
			best = s2
		}
		matches = append(matches, ranked{action: a, score: best})
	}
	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})
	out := make([]PaletteAction, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.action)
	}
	return out
}

func filterPickerOptions(options []PickerOption, query string) []PickerOption {
	if strings.TrimSpace(query) == "" {
		return options
	}
	type ranked struct {
		opt   PickerOption
		score int
	}
	var matches []ranked
	for _, o := range options {
		ok1, s1 := fuzzyMatchScore(query, o.Title)
		ok2, s2 := fuzzyMatchScore(query, o.Subtitle+" "+o.Badge)
		if !ok1 && !ok2 {
			continue
		}
		best := s1
		if !ok1 || s2 > best {
			best = s2
		}
		matches = append(matches, ranked{opt: o, score: best})
	}
	sort.SliceStable(matches, func(i, j int) bool { return matches[i].score > matches[j].score })
	out := make([]PickerOption, 0, len(matches))
	for _, m := range matches {
		out = append(out, m.opt)
	}
	return out
}

func renderModalOverlay(title, filter string, items []PickerOption, selected, termWidth, maxHeight int, accent lipgloss.Color) string {
	return renderModalOverlayWithPalette(title, filter, items, selected, termWidth, maxHeight, accent, defaultTUIPalette())
}

func renderSwatchPills(hexes []string, bg lipgloss.Color) (string, int) {
	if len(hexes) == 0 {
		return "", 0
	}
	space := " "
	if bg != "" {
		space = lipgloss.NewStyle().Background(bg).Render(" ")
	}
	var parts []string
	for _, raw := range hexes {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			continue
		}
		st := lipgloss.NewStyle().Foreground(lipgloss.Color(clean))
		if bg != "" {
			st = st.Background(bg)
		}
		parts = append(parts, st.Render("■"))
	}
	if len(parts) == 0 {
		return "", 0
	}
	joined := strings.Join(parts, space)
	return joined, lipgloss.Width(joined)
}

func renderModalOverlayWithPalette(title, filter string, items []PickerOption, selected, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
	return renderModalOverlayStateWithPalette(title, filter, items, selected, termWidth, maxHeight, accent, pal, false)
}

func renderModalOverlayStateWithPalette(title, filter string, items []PickerOption, selected, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette, loading bool) string {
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

	modalW := termWidth - 6
	if modalW > 96 {
		modalW = 96
	}
	if termWidth < 40 {
		modalW = max(24, termWidth-2)
	} else if modalW < 36 {
		modalW = 36
	}
	boxW := modalW
	innerW := modalW - 4
	containerBg := pal.Surface0
	inputBg := pal.Mantle
	if transparent {
		boxW = max(16, modalW-2)
		innerW = max(12, boxW-4)
		containerBg = ""
		inputBg = ""
	}

	titleText := singleLineTruncate(hubclient.SanitizeTerminalText(title), 0)
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), containerBg).Render(titleText)
	rightLabel := "Enter · Esc"
	if loading && len(items) == 0 {
		rightLabel = "Loading… · Esc"
	}
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), containerBg).Render(rightLabel)
	titleGap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if titleGap < 1 {
		avail := max(1, innerW-lipgloss.Width(titleRight)-2)
		titleLeft = optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), containerBg).Render(ansi.Truncate(titleText, avail, "…"))
		titleGap = innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
		if titleGap < 1 {
			titleGap = 1
		}
	}
	titleBar := titleLeft + bgSpaces(titleGap, containerBg) + titleRight
	modalBlank := ""
	if containerBg != "" {
		modalBlank = lipgloss.NewStyle().Background(containerBg).Width(innerW).Render("")
	}
	rowInnerW := innerW - 2
	if rowInnerW < 10 {
		rowInnerW = 10
	}
	filterReplacer := strings.NewReplacer("\r", " ", "\n", " ", "\t", " ")
	cleanFilter := filterReplacer.Replace(hubclient.SanitizeTerminalText(filter))
	cleanFilter = ansi.Truncate(cleanFilter, max(4, rowInnerW-3), "…")
	var filterBar string
	if transparent {
		filterContent := lipgloss.NewStyle().Foreground(accent).Bold(true).Render("> ") +
			lipgloss.NewStyle().Foreground(pal.Text).Render(cleanFilter) +
			lipgloss.NewStyle().Foreground(accent).Render("_")
		filterBar = lipgloss.NewStyle().Width(innerW).Padding(0, 1).Render(filterContent)
	} else {
		filterBar = lipgloss.NewStyle().Foreground(pal.Text).Background(inputBg).Width(innerW).Padding(0, 1).Render("> " + cleanFilter + "_")
	}
	filterSep := modalBlank
	if transparent {
		filterSep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	}

	hasAnySubtitle := false
	maxTitleW := 0
	for _, opt := range items {
		if strings.TrimSpace(opt.Subtitle) != "" {
			hasAnySubtitle = true
		}
		tw := ansi.StringWidth("▸ " + singleLineTruncate(hubclient.SanitizeTerminalText(opt.Title), 0))
		if tw > maxTitleW {
			maxTitleW = tw
		}
	}

	maxRows := maxHeight - 11
	if transparent {
		maxRows = maxHeight - 12
	}
	if maxRows < 4 {
		maxRows = 4
	}
	if maxRows > 14 {
		maxRows = 14
	}

	titleColW := maxTitleW
	if hasAnySubtitle {
		if titleColW < 18 {
			titleColW = min(rowInnerW, 18)
		}
		if capW := rowInnerW * 42 / 100; titleColW > capW {
			titleColW = capW
		}
	}

	if len(items) > 0 && selected >= len(items) {
		selected = len(items) - 1
	}
	selectedInk := pal.contrastInk(accent, false)
	var listLines []string
	if len(items) == 0 {
		if loading {
			titlePcts := []int{54, 42, 60, 38, 48}
			metaPcts := []int{16, 13, 18, 12, 15}
			skelCount := min(5, maxRows)
			rowSt := optBg(lipgloss.NewStyle(), containerBg).Width(innerW).Padding(0, 1)
			for i := 0; i < skelCount; i++ {
				titleW := max(4, min(48, rowInnerW*titlePcts[i%len(titlePcts)]/100))
				if rowInnerW < 14 {
					leftW := max(4, min(titleW, rowInnerW-2))
					listLines = append(listLines, rowSt.Render(bgSpaces(2, containerBg)+renderBoneLineWithPalette(leftW, containerBg, pal)))
					continue
				}
				metaW := min(min(18, max(5, rowInnerW*metaPcts[i%len(metaPcts)]/100)), rowInnerW/3)
				leftW := min(titleW, rowInnerW-metaW-4)
				if leftW < 4 {
					leftW = 4
				}
				leftBone := bgSpaces(2, containerBg) + renderBoneLineWithPalette(leftW, containerBg, pal)
				rightBone := renderBoneLineWithPalette(metaW, containerBg, pal)
				gap := max(1, rowInnerW-lipgloss.Width(leftBone)-lipgloss.Width(rightBone))
				listLines = append(listLines, rowSt.Render(leftBone+bgSpaces(gap, containerBg)+rightBone))
			}
		} else {
			listLines = append(listLines, optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), containerBg).Width(innerW).Padding(0, 1).Render("No matching items."))
		}
	} else {
		start := 0
		if selected >= maxRows {
			start = selected - maxRows + 1
		}
		end := start + maxRows
		if end > len(items) {
			end = len(items)
		}
		for i := start; i < end; i++ {
			opt := items[i]
			prefix := "  "
			fg := pal.Text
			bg := containerBg
			subFg := pal.Overlay0
			badgeFg := pal.Overlay0
			if opt.Disabled {
				fg = pal.Overlay0
			}
			if i == selected {
				prefix = "▸ "
				fg = selectedInk
				bg = accent
				subFg = selectedInk
				badgeFg = selectedInk
				if opt.Disabled {
					if transparent {
						bg = ""
						fg = pal.Subtext
						subFg = pal.Overlay0
						badgeFg = pal.Overlay0
					} else {
						bg = pal.Surface1
						fg = pal.Subtext
						subFg = pal.Subtext
						badgeFg = pal.Subtext
					}
				}
			}

			swatchSpan, swatchW := renderSwatchPills(opt.SwatchColors, bg)
			badgeText := ansi.Truncate(singleLineTruncate(hubclient.SanitizeTerminalText(opt.Badge), 0), 32, "…")
			badgeSpan := ""
			badgeW := 0
			if badgeText != "" && rowInnerW > ansi.StringWidth(badgeText)+swatchW+10 {
				badgeSpan = optBg(lipgloss.NewStyle().Foreground(badgeFg), bg).Render(badgeText)
				badgeW = lipgloss.Width(badgeSpan)
			}
			rightSpan := ""
			rightW := 0
			switch {
			case swatchSpan != "" && badgeSpan != "":
				rightSpan = swatchSpan + bgSpaces(2, bg) + badgeSpan
				rightW = swatchW + 2 + badgeW
			case swatchSpan != "" && rowInnerW > swatchW+10:
				rightSpan = swatchSpan
				rightW = swatchW
			case badgeSpan != "":
				rightSpan = badgeSpan
				rightW = badgeW
			}
			availLeft := rowInnerW
			if rightW > 0 {
				availLeft = rowInnerW - rightW - 2
			}

			rawTitle := prefix + singleLineTruncate(hubclient.SanitizeTerminalText(opt.Title), 0)
			rawSub := singleLineTruncate(hubclient.SanitizeTerminalText(opt.Subtitle), 0)
			titleStyle := optBg(lipgloss.NewStyle().Foreground(fg), bg)
			if i == selected {
				titleStyle = titleStyle.Bold(true)
			}

			var leftSpan string
			if rawSub != "" && availLeft >= titleColW+10 {
				tText := ansi.Truncate(rawTitle, titleColW, "…")
				padW := max(0, titleColW-ansi.StringWidth(tText))
				subBudget := max(6, availLeft-titleColW-2)
				sText := ansi.Truncate(rawSub, subBudget, "…")
				leftSpan = titleStyle.Render(tText) +
					bgSpaces(padW+2, bg) +
					optBg(lipgloss.NewStyle().Foreground(subFg), bg).Render(sText)
			} else {
				leftSpan = titleStyle.Render(ansi.Truncate(rawTitle, max(6, availLeft), "…"))
			}

			renderedRow := leftSpan
			if rightW > 0 {
				gap := rowInnerW - lipgloss.Width(leftSpan) - rightW
				if gap < 1 {
					gap = 1
				}
				renderedRow = leftSpan + bgSpaces(gap, bg) + rightSpan
			}

			rowStyle := optBg(lipgloss.NewStyle().Foreground(fg), bg).Width(innerW).Padding(0, 1)
			listLines = append(listLines, rowStyle.Render(renderedRow))
		}
	}

	for len(listLines) < maxRows {
		listLines = append(listLines, modalBlank)
	}
	divider := optBg(lipgloss.NewStyle().Foreground(pal.Surface1), containerBg).Width(innerW).Render(strings.Repeat("─", innerW))
	desc := " "
	if len(items) > 0 && selected >= 0 && selected < len(items) {
		if cleanSub := strings.TrimSpace(singleLineTruncate(hubclient.SanitizeTerminalText(items[selected].Subtitle), 0)); cleanSub != "" {
			desc = ansi.Truncate(cleanSub, max(10, rowInnerW), "…")
		}
	}
	descBar := optBg(lipgloss.NewStyle().Foreground(pal.Subtext), inputBg).Width(innerW).Padding(0, 1).Render(desc)
	content := titleBar + "\n" + modalBlank + "\n" + filterBar + "\n" + filterSep + "\n" + strings.Join(listLines, "\n") + "\n" + divider + "\n" + descBar

	if transparent {
		box := lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Foreground(pal.Text).
			Padding(1, 2).
			Width(boxW)
		return box.Render(content)
	}
	topRule := lipgloss.NewStyle().Foreground(accent).Background(pal.Surface0).Render(strings.Repeat("━", modalW))
	box := lipgloss.NewStyle().
		Background(pal.Surface0).
		Foreground(pal.Text).
		Padding(1, 2).
		Width(modalW)
	return lipgloss.JoinVertical(lipgloss.Left, topRule, box.Render(content))
}

type toastTone int

const (
	toastToneSuccess toastTone = iota
	toastToneWarn
	toastToneError
)

func inferToastTone(text string) toastTone {
	lower := strings.ToLower(strings.TrimSpace(text))
	switch {
	case strings.Contains(lower, "failed"),
		strings.Contains(lower, "error"),
		strings.Contains(lower, "unavailable"),
		strings.Contains(lower, "no ready agent"),
		strings.Contains(lower, "does not advertise"),
		strings.Contains(lower, "cannot "):
		return toastToneError
	case strings.Contains(lower, "warning"),
		strings.Contains(lower, "saved in memory only"),
		strings.Contains(lower, "reconnecting"),
		strings.Contains(lower, "empty"),
		strings.Contains(lower, "cancelled"),
		strings.Contains(lower, "canceled"),
		strings.Contains(lower, "already "),
		strings.Contains(lower, "wait "),
		strings.Contains(lower, "stopping"),
		strings.Contains(lower, "maximum "),
		strings.Contains(lower, "reached start"),
		strings.Contains(lower, "open a conversation"),
		strings.Contains(lower, "pick option"),
		strings.HasPrefix(lower, "no "):
		return toastToneWarn
	default:
		return toastToneSuccess
	}
}

func renderFloatingNotice(text string, isErr bool, width int) string {
	tone := toastToneSuccess
	if isErr {
		tone = toastToneError
	}
	return renderFloatingToast(text, tone, width)
}

func renderFloatingToast(text string, tone toastTone, width int) string {
	return renderFloatingToastWithPalette(text, tone, width, defaultTUIPalette())
}

func renderFloatingToastWithPalette(text string, tone toastTone, width int, pal tuiPalette) string {
	pal = pal.resolved()
	clean := strings.TrimSpace(singleLineTruncate(hubclient.SanitizeTerminalText(text), 0))
	if clean == "" {
		return ""
	}
	accentFg := pal.Green
	switch tone {
	case toastToneWarn:
		accentFg = pal.Yellow
	case toastToneError:
		accentFg = pal.Red
	}
	maxBoxW := min(max(24, width-6), 54)
	if maxBoxW > width || width < 24 {
		maxBoxW = max(12, width)
	}
	innerW := max(8, maxBoxW-4)
	textW := max(6, innerW-2)

	wrapped := wrapLinesStrict(clean, textW)
	if len(wrapped) > 2 {
		wrapped = append(wrapped[:1], ansi.Truncate(strings.Join(wrapped[1:], " "), max(4, textW), "…"))
	}
	styled := make([]string, len(wrapped))
	for i, line := range wrapped {
		if i == 0 {
			styled[i] = lipgloss.NewStyle().Foreground(accentFg).Render("● ") +
				lipgloss.NewStyle().Foreground(pal.Text).Render(line)
		} else {
			styled[i] = "  " + lipgloss.NewStyle().Foreground(pal.Text).Render(line)
		}
	}
	return lipgloss.NewStyle().
		Border(lipgloss.NormalBorder()).
		BorderForeground(accentFg).
		Padding(0, 1).
		Render(strings.Join(styled, "\n"))
}

func overlayTopRightToast(base, toastBox string, w, h, minX int) string {
	return overlayTopRightToastBounds(base, toastBox, w, h, minX, w)
}

func overlayTopRightToastBounds(base, toastBox string, w, h, minX, maxX int) string {
	if base == "" || toastBox == "" || w <= 0 || h <= 0 {
		return base
	}
	if maxX <= 0 || maxX > w {
		maxX = w
	}
	baseLines := strings.Split(base, "\n")
	toastLines := strings.Split(toastBox, "\n")
	toastW := 0
	for _, tl := range toastLines {
		if tw := ansi.StringWidth(tl); tw > toastW {
			toastW = tw
		}
	}
	if toastW <= 0 {
		return base
	}
	topY := 1
	if topY+len(toastLines) > len(baseLines) {
		topY = 0
	}
	rightMargin := 2
	startX := maxX - rightMargin - toastW
	if startX < minX {
		startX = minX
	}
	if startX < 0 {
		startX = 0
	}
	for i, tl := range toastLines {
		rowIdx := topY + i
		if rowIdx < 0 || rowIdx >= len(baseLines) {
			continue
		}
		line := baseLines[rowIdx]
		lineW := ansi.StringWidth(line)
		var left string
		if lineW <= startX {
			left = line + "\x1b[0m" + strings.Repeat(" ", startX-lineW)
		} else {
			left = ansi.Cut(line, 0, startX) + "\x1b[0m"
			if lw := ansi.StringWidth(left); lw < startX {
				left += strings.Repeat(" ", startX-lw)
			}
		}
		endX := startX + toastW
		right := ""
		if lineW > endX {
			right = ansi.Cut(line, endX, lineW)
			expectedRightW := lineW - endX
			if rw := ansi.StringWidth(right); rw > expectedRightW {
				right = ansi.Cut(line, endX+(rw-expectedRightW), lineW)
			}
			if rw := ansi.StringWidth(right); rw < expectedRightW {
				right = strings.Repeat(" ", expectedRightW-rw) + right
			}
		}
		baseLines[rowIdx] = left + tl + "\x1b[0m" + right
	}
	return strings.Join(baseLines, "\n")
}

func renderInlinePopup(title string, items []PickerOption, selected, width int, accent lipgloss.Color) string {
	return renderInlinePopupSizedWithPalette(title, items, selected, width, 6, true, accent, defaultTUIPalette())
}

func renderInlinePopupWithPalette(title string, items []PickerOption, selected, width int, accent lipgloss.Color, pal tuiPalette) string {
	return renderInlinePopupSizedWithPalette(title, items, selected, width, 6, true, accent, pal)
}

func renderInlinePopupSized(title string, items []PickerOption, selected, width, maxItems int, withRule bool, accent lipgloss.Color) string {
	return renderInlinePopupSizedWithPalette(title, items, selected, width, maxItems, withRule, accent, defaultTUIPalette())
}

func renderInlinePopupSizedWithPalette(title string, items []PickerOption, selected, width, maxItems int, withRule bool, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	if len(items) == 0 || maxItems <= 0 {
		return ""
	}
	if len(items) < maxItems {
		maxItems = len(items)
	}
	if selected < 0 {
		selected = 0
	} else if selected >= len(items) {
		selected = len(items) - 1
	}
	start := 0
	if selected >= maxItems {
		start = selected - maxItems + 1
	}
	end := start + maxItems
	if end > len(items) {
		end = len(items)
	}
	containerBg := pal.Surface0
	if pal.Transparent {
		containerBg = ""
	}
	optBg := func(st lipgloss.Style, bg lipgloss.Color) lipgloss.Style {
		if bg == "" {
			return st
		}
		return st.Background(bg)
	}
	var rows []string
	if withRule {
		rows = append(rows, optBg(lipgloss.NewStyle().Foreground(pal.Surface1), containerBg).Render(strings.Repeat("─", max(1, width))))
	}
	if maxItems >= 1 && width >= 4 {
		header := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), containerBg).Width(width).Padding(0, 2).Render(ansi.Truncate(singleLineTruncate(hubclient.SanitizeTerminalText(title), 0), max(1, width-4), "…"))
		rows = append(rows, header)
	}
	selectedInk := pal.contrastInk(accent, false)
	innerW := max(1, width-4)
	for i := start; i < end; i++ {
		opt := items[i]
		cleanTitle := singleLineTruncate(hubclient.SanitizeTerminalText(opt.Title), 0)
		cleanSub := singleLineTruncate(hubclient.SanitizeTerminalText(opt.Subtitle), 0)
		if i == selected {
			line := "▸ " + cleanTitle
			if cleanSub != "" {
				line += "  — " + cleanSub
			}
			rows = append(rows, lipgloss.NewStyle().Foreground(selectedInk).Background(accent).Bold(true).Width(width).Padding(0, 2).Render(ansi.Truncate(line, innerW, "…")))
			continue
		}
		titlePart := ansi.Truncate("  "+cleanTitle, innerW, "…")
		titleSpan := optBg(lipgloss.NewStyle().Foreground(pal.Text), containerBg).Render(titlePart)
		subSpan := ""
		if cleanSub != "" {
			if rem := innerW - ansi.StringWidth(titlePart) - 4; rem >= 4 {
				subSpan = optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), containerBg).Render("  — " + ansi.Truncate(cleanSub, rem, "…"))
			}
		}
		rows = append(rows, optBg(lipgloss.NewStyle(), containerBg).Width(width).Padding(0, 2).Render(titleSpan+subSpan))
	}
	return strings.Join(rows, "\n")
}

func renderDecisionBanner(d *DecisionItem, qIdx int, qInput string, width int, accent lipgloss.Color) string {
	return renderDecisionBannerWithPalette(d, qIdx, qInput, width, accent, defaultTUIPalette())
}

func renderDecisionBannerWithPalette(d *DecisionItem, qIdx int, qInput string, width int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	if d == nil {
		return ""
	}
	barSt := lipgloss.NewStyle().Foreground(pal.Yellow)
	rowStyle := lipgloss.NewStyle().Width(width - 2)
	if !pal.Transparent {
		barSt = barSt.Background(pal.Mantle)
		rowStyle = rowStyle.Background(pal.Mantle)
	}
	bar := barSt.Render("┃ ")
	innerW := width - 3
	if innerW < 12 {
		innerW = 12
	}
	var lines []string
	lines = append(lines, lipgloss.NewStyle().Foreground(pal.Yellow).Bold(true).Render("Decision required · "+hubclient.SanitizeTerminalText(firstNonEmpty(d.Reason, d.Method))))
	if d.Command != "" {
		lines = append(lines, lipgloss.NewStyle().Foreground(pal.Peach).Render("  $ "+ansi.Truncate(d.Command, innerW-6, "…")))
	}
	for _, ex := range d.Extra {
		lines = append(lines, lipgloss.NewStyle().Foreground(pal.Subtext).Render("  "+ansi.Truncate(ex, innerW-4, "…")))
	}
	if len(d.Questions) > 0 && qIdx < len(d.Questions) {
		q := d.Questions[qIdx]
		qHeader := hubclient.SanitizeTerminalText(q.Question)
		if len(d.Questions) > 1 {
			qHeader = fmt.Sprintf("(%d/%d) %s", qIdx+1, len(d.Questions), qHeader)
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(pal.Text).Render("  "+ansi.Truncate(qHeader, innerW-4, "…")))
		for i, o := range q.Options {
			if i >= 5 {
				break
			}
			lines = append(lines, lipgloss.NewStyle().Foreground(accent).Render(fmt.Sprintf("  [%d] %s", i+1, ansi.Truncate(hubclient.SanitizeTerminalText(o.Label), innerW-10, "…"))))
		}
		promptHint := "  Type number or custom text, Enter to submit, Esc/c to cancel: "
		if len(q.Options) > 0 && q.AllowOther != nil && !*q.AllowOther {
			promptHint = "  Pick option number, Enter to submit, Esc/c to cancel: "
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(pal.Overlay0).Render(promptHint+hubclient.SanitizeTerminalText(qInput)+"_"))
	} else {
		lines = append(lines, lipgloss.NewStyle().Foreground(pal.Subtext).Render("  Press [a] accept · [d] decline · [c] cancel"))
	}
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, bar+rowStyle.Render(l))
	}
	return strings.Join(out, "\n")
}

func renderSidebar(m *Model, width, height int) string {
	if width < 22 || height < 6 {
		return ""
	}
	pal := m.p()
	var bg lipgloss.Color
	contentW := width - 1
	innerW := contentW - 3
	if innerW < 8 {
		innerW = max(6, contentW-2)
	}
	sep := lipgloss.NewStyle().Foreground(pal.Surface0).Render("│")
	sidebarRight := m.isSidebarRight()
	wrapRow := func(inner string) string {
		lw := lipgloss.Width(inner)
		if lw > innerW {
			inner = ansi.Truncate(inner, innerW, "…")
			lw = lipgloss.Width(inner)
		}
		pad := max(0, contentW-2-lw)
		if sidebarRight {
			return sep + "  " + inner + strings.Repeat(" ", pad)
		}
		return "  " + inner + strings.Repeat(" ", pad) + sep
	}
	blankRow := strings.Repeat(" ", contentW) + sep
	if sidebarRight {
		blankRow = sep + strings.Repeat(" ", contentW)
	}
	sectionTitle := func(title string) string {
		return lipgloss.NewStyle().Foreground(pal.Subtext).Bold(true).Render(ansi.Truncate(title, innerW, "…"))
	}
	muted := func(text string) string {
		return lipgloss.NewStyle().Foreground(pal.Overlay0).Render(ansi.Truncate(text, innerW, "…"))
	}

	accent := pal.activeAccent(m.planMode)
	topRule := lipgloss.NewStyle().Foreground(pal.Surface0).Render(strings.Repeat("─", innerW))
	wsLabel := m.displayWorkspace()
	if m.isRemoteHost() {
		hostTag := "@" + hubclient.SanitizeTerminalText(m.activeHostName)
		if wsLabel != "" {
			wsLabel = hostTag + " · " + wsLabel
		} else {
			wsLabel = hostTag
		}
	}
	wsLine := lipgloss.NewStyle().Foreground(pal.Subtext).Bold(true).Render(ansi.Truncate(singleLineTruncate(wsLabel, 0), innerW, "…"))

	now := time.Now()
	lines := []string{wrapRow(wsLine), wrapRow(topRule)}
	if len(m.orchRuns) > 0 {
		lines = append(lines, blankRow, wrapRow(sectionTitle("ORCHESTRATOR")))
		orchLimit := 4
		if len(m.orchRuns) < orchLimit {
			orchLimit = len(m.orchRuns)
		}
		for i := 0; i < orchLimit; i++ {
			r := m.orchRuns[i]
			mark := "  "
			fg := pal.Text
			if r.ID == m.activeOrchRunID {
				mark = "▸ "
				fg = accent
				if r.Status == "awaiting_plan_approval" || m.orchReplanMode {
					fg = pal.PlanAccent
				}
			}
			cleanTitle := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(r.Title, r.Goal, r.ID)), 0)
			statusBadge := singleLineTruncate(hubclient.SanitizeTerminalText(formatOrchStatusLabelTUI(r.Status)), 0)
			rel := formatRelativeTime(r.UpdatedAt, now)
			suffix := statusBadge
			if rel != "" {
				suffix += " · " + rel
			}
			availTitle := innerW - lipgloss.Width(mark) - lipgloss.Width(suffix) - 2
			if availTitle < 6 {
				row := mark + cleanTitle
				lines = append(lines, wrapRow(lipgloss.NewStyle().Foreground(fg).Render(ansi.Truncate(row, innerW, "…"))))
				continue
			}
			left := lipgloss.NewStyle().Foreground(fg).Render(ansi.Truncate(mark+cleanTitle, innerW-lipgloss.Width(suffix)-1, "…"))
			right := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(suffix)
			gap := max(1, innerW-lipgloss.Width(left)-lipgloss.Width(right))
			lines = append(lines, wrapRow(left+strings.Repeat(" ", gap)+right))
		}
	}
	visSessions := m.visibleSessions()
	lines = append(lines, blankRow, wrapRow(sectionTitle("SESSIONS")))
	if m.isHomeBootstrapping() {
		for _, frac := range []int{62, 48, 56} {
			wBar := min(max(6, innerW-4), max(6, innerW*frac/100))
			lines = append(lines, wrapRow("  "+renderBoneLineWithPalette(wBar, bg, pal)))
		}
	} else if len(visSessions) == 0 {
		lines = append(lines, wrapRow(muted("  (none yet · /new)")), blankRow, blankRow)
	} else {
		limit := 6
		if len(visSessions) < limit {
			limit = len(visSessions)
		}
		for i := 0; i < limit; i++ {
			s := visSessions[i]
			mark := "  "
			fg := pal.Text
			if m.activeOrchRunID == "" && s.ID == m.threadID {
				mark = "▸ "
				fg = accent
			}
			cleanTitle := singleLineTruncate(hubclient.SanitizeTerminalText(s.Title), 0)
			if m.isPinnedThread(s.ID) {
				cleanTitle = "★ " + cleanTitle
			}
			cleanAgent := singleLineTruncate(hubclient.SanitizeTerminalText(s.Agent), 0)
			rel := formatRelativeTime(s.UpdatedAt, now)
			suffix := cleanAgent
			if rel != "" {
				suffix += " · " + rel
			}
			availTitle := innerW - lipgloss.Width(mark) - lipgloss.Width(suffix) - 2
			if availTitle < 6 {
				row := mark + cleanTitle
				lines = append(lines, wrapRow(lipgloss.NewStyle().Foreground(fg).Render(ansi.Truncate(row, innerW, "…"))))
				continue
			}
			left := lipgloss.NewStyle().Foreground(fg).Render(ansi.Truncate(mark+cleanTitle, innerW-lipgloss.Width(suffix)-1, "…"))
			right := lipgloss.NewStyle().Foreground(pal.Overlay0).Render(suffix)
			gap := max(1, innerW-lipgloss.Width(left)-lipgloss.Width(right))
			lines = append(lines, wrapRow(left+strings.Repeat(" ", gap)+right))
		}
	}

	if m.cfg.ShowQuotaInSidebar {
		lines = append(lines, blankRow, wrapRow(sectionTitle("USAGE")))
		for _, ul := range renderSidebarUsageLinesWithPalette(m, innerW, bg, muted, pal) {
			lines = append(lines, wrapRow(ul))
		}
	}

	lines = append(lines, blankRow, wrapRow(sectionTitle("WORKERS")))
	if !m.bootstrapLoaded && len(m.workers) == 0 {
		for _, frac := range []int{58, 44} {
			wBar := min(max(6, innerW-4), max(6, innerW*frac/100))
			lines = append(lines, wrapRow("  "+renderBoneLineWithPalette(wBar, bg, pal)))
		}
	} else if len(m.workers) == 0 {
		lines = append(lines, wrapRow(muted("  (no background workers)")), blankRow)
	} else {
		limit := 4
		if len(m.workers) < limit {
			limit = len(m.workers)
		}
		for i := 0; i < limit; i++ {
			w := m.workers[i]
			label := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(w.Role, w.Agent)+" "+string(w.Status)), 0)
			lines = append(lines, wrapRow(lipgloss.NewStyle().Foreground(pal.statusColor(w.Status)).Render("  "+ansi.Truncate(label, innerW-2, "…"))))
		}
	}

	lines = append(lines, blankRow, wrapRow(sectionTitle("WORKTREES")))
	if !m.bootstrapLoaded && len(m.worktrees) == 0 {
		for _, frac := range []int{54, 42} {
			wBar := min(max(6, innerW-4), max(6, innerW*frac/100))
			lines = append(lines, wrapRow("  "+renderBoneLineWithPalette(wBar, bg, pal)))
		}
	} else if len(m.worktrees) == 0 {
		lines = append(lines, wrapRow(muted("  (single workspace)")), blankRow)
	} else {
		limit := 4
		if len(m.worktrees) < limit {
			limit = len(m.worktrees)
		}
		for i := 0; i < limit; i++ {
			wt := m.worktrees[i]
			flag := "clean"
			if wt.Dirty {
				flag = "dirty"
			}
			name := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(wt.Branch, wt.WorktreeID, "main")), 0)
			lines = append(lines, wrapRow(lipgloss.NewStyle().Foreground(pal.statusColor(flag)).Render("  "+ansi.Truncate(name+" · "+flag, innerW-2, "…"))))
		}
	}

	for len(lines) < height {
		lines = append(lines, blankRow)
	}
	if len(lines) > height {
		lines = lines[:height]
	}
	return strings.Join(lines, "\n")
}

func renderSidebarUsageLines(m *Model, innerW int, bg lipgloss.Color, muted func(string) string) []string {
	return renderSidebarUsageLinesWithPalette(m, innerW, bg, muted, defaultTUIPalette())
}

func renderSidebarUsageLinesWithPalette(m *Model, innerW int, bg lipgloss.Color, muted func(string) string, pal tuiPalette) []string {
	pal = pal.resolved()
	u := m.usage
	if u == nil {
		if m.usageLoading || !m.bootstrapLoaded {
			pad := "  "
			if bg != "" {
				pad = lipgloss.NewStyle().Background(bg).Render("  ")
			}
			return []string{
				pad + renderBoneLineWithPalette(min(max(6, innerW-4), max(6, innerW*65/100)), bg, pal),
				pad + renderBoneLineWithPalette(min(max(6, innerW-4), max(6, innerW*50/100)), bg, pal),
			}
		}
		return []string{muted("  (type /usage to load)"), ""}
	}

	styledText := func(fg lipgloss.Color, text string) string {
		st := lipgloss.NewStyle().Foreground(fg)
		if bg != "" {
			st = st.Background(bg)
		}
		return st.Render(text)
	}
	spacer := func(n int) string {
		if n <= 0 {
			return ""
		}
		if bg != "" {
			return lipgloss.NewStyle().Background(bg).Render(strings.Repeat(" ", n))
		}
		return strings.Repeat(" ", n)
	}

	var out []string
	if u.ContextTokens != nil && u.ContextWindow != nil && *u.ContextWindow > 0 {
		usedPct := clampPercent(float64(*u.ContextTokens) / float64(*u.ContextWindow) * 100)
		pctInt := int(math.Round(usedPct))
		remColor := remainingQuotaColorWithPalette(100-usedPct, pal)
		leftText := fmt.Sprintf("  Context %d%%", pctInt)
		rightBar := renderMiniBarWithPalette(usedPct, 8, remColor, bg, pal)
		if innerW >= lipgloss.Width(leftText)+lipgloss.Width(rightBar)+2 {
			gap := innerW - lipgloss.Width(leftText) - lipgloss.Width(rightBar)
			out = append(out, styledText(pal.Text, leftText)+spacer(gap)+rightBar)
		} else {
			out = append(out, styledText(pal.Text, ansi.Truncate(leftText, innerW, "…")))
		}
	}

	if len(u.Groups) > 0 {
		limit := len(u.Groups)
		if limit > 2 {
			limit = 2
		}
		for i := 0; i < limit; i++ {
			g := u.Groups[i]
			out = append(out, formatCompactSidebarGroupWithPalette(shortQuotaGroupHeader(g.Name), g.Primary, g.Secondary, innerW, bg, pal)...)
		}
	} else if u.Primary != nil || u.Secondary != nil {
		label := "Quota"
		if strings.TrimSpace(u.PlanType) != "" {
			label = ansi.Truncate(u.PlanType, innerW-2, "…")
		}
		out = append(out, formatCompactSidebarGroupWithPalette(label, u.Primary, u.Secondary, innerW, bg, pal)...)
	}

	if len(out) == 0 && u.TotalTokens != nil {
		out = append(out, styledText(pal.Subtext, ansi.Truncate("  Tokens "+formatTokenCount(*u.TotalTokens), innerW, "…")))
	}
	if len(out) == 0 {
		out = append(out, muted("  (no quota data · /usage)"))
	}
	return out
}

func formatCompactSidebarGroup(label string, primary, secondary *RateLimitWindow, innerW int, bg lipgloss.Color) []string {
	return formatCompactSidebarGroupWithPalette(label, primary, secondary, innerW, bg, defaultTUIPalette())
}

func formatCompactSidebarGroupWithPalette(label string, primary, secondary *RateLimitWindow, innerW int, bg lipgloss.Color, pal tuiPalette) []string {
	pal = pal.resolved()
	var rows []string
	barW := min(10, max(5, innerW-12))
	styled := func(fg lipgloss.Color, text string) string {
		st := lipgloss.NewStyle().Foreground(fg)
		if bg != "" {
			st = st.Background(bg)
		}
		return st.Render(text)
	}
	appendWin := func(defLabel string, w *RateLimitWindow) {
		if w == nil || w.UsedPercent == nil {
			return
		}
		rem := clampPercent(100 - *w.UsedPercent)
		fg := remainingQuotaColorWithPalette(rem, pal)
		wLbl := formatWindowDurationLabel(w.WindowDurationMins, defLabel)
		prefix := styled(pal.Subtext, fmt.Sprintf("  %-3s ", wLbl))
		bar := renderMiniBarWithPalette(rem, barW, fg, bg, pal)
		pct := styled(fg, fmt.Sprintf(" %3d%%", int(math.Round(rem))))
		rows = append(rows, ansi.Truncate(prefix+bar+pct, innerW, "…"))
	}
	if primary != nil || secondary != nil {
		if label != "" {
			rows = append(rows, styled(pal.Subtext, ansi.Truncate("  "+singleLineTruncate(hubclient.SanitizeTerminalText(label), 0), innerW, "…")))
		}
		appendWin("5h", primary)
		appendWin("7d", secondary)
	}
	return rows
}

func shortQuotaGroupHeader(name string) string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(lower, "claude") && strings.Contains(lower, "gpt"):
		return "Claude & GPT"
	default:
		return singleLineTruncate(hubclient.SanitizeTerminalText(name), 0)
	}
}

func renderUsageModal(m *Model, termWidth, maxHeight int, accent lipgloss.Color) string {
	return renderUsageModalWithPalette(m, termWidth, maxHeight, accent, defaultTUIPalette())
}

func renderUsageModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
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
	if modalW > 74 {
		modalW = 74
	}
	if modalW < 40 {
		modalW = 40
	}
	boxW := modalW
	innerW := modalW - 4
	bg := pal.Surface0
	maxRows := max(6, maxHeight-8)
	if transparent {
		boxW = max(16, modalW-2)
		innerW = max(12, boxW-4)
		bg = ""
		maxRows = max(6, maxHeight-9)
	}

	lead := "▲ "
	if m.usageLoading {
		lead = spinnerFrames[m.spinnerIdx%len(spinnerFrames)] + " "
	}
	ag := m.findAgent(m.agentID)
	agTitle := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(ag.Label, m.agentID, "Active Runtime")), 0)
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render(lead + "Usage & Quota · " + agTitle)
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render("r refresh · Esc close")
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if gap < 1 {
		avail := max(10, innerW-lipgloss.Width(titleRight)-2)
		titleLeft = optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render(ansi.Truncate(lead+"Usage · "+agTitle, avail, "…"))
		gap = max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight))
	}
	titleBar := titleLeft + bgSpaces(gap, bg) + titleRight
	blank := ""
	if bg != "" {
		blank = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	}
	headerSep := blank
	if transparent {
		headerSep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	}

	rowRender := func(content string, fg lipgloss.Color, bold bool) string {
		st := optBg(lipgloss.NewStyle().Foreground(fg), bg).Width(innerW).Padding(0, 1)
		if bold {
			st = st.Bold(true)
		}
		return st.Render(ansi.Truncate(content, innerW-2, "…"))
	}

	var rows []string
	if m.usageErr != "" {
		rows = append(rows, rowRender("Refresh failed: "+hubclient.SanitizeTerminalText(m.usageErr), pal.Red, false))
	}

	u := m.usage
	if u == nil {
		if m.usageLoading {
			skelSt := optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1)
			boneArea := max(6, innerW-2)
			for _, pct := range []int{45, 70, 58, 64} {
				bw := max(4, boneArea*pct/100)
				rows = append(rows, skelSt.Render(renderBoneLineWithPalette(bw, bg, pal)))
			}
		} else if m.usageErr == "" {
			rows = append(rows, rowRender("No usage metrics loaded yet. Press r to refresh.", pal.Subtext, false))
		}
	} else {
		if plan := firstNonEmpty(u.PlanType, u.LimitName); plan != "" {
			rows = append(rows, rowRender("Plan: "+plan, pal.Subtext, true))
		}
		barW := 18
		if innerW < 52 {
			barW = 10
		}
		if u.ContextTokens != nil && u.ContextWindow != nil && *u.ContextWindow > 0 {
			usedPct := clampPercent(float64(*u.ContextTokens) / float64(*u.ContextWindow) * 100)
			ctxFg := remainingQuotaColorWithPalette(100-usedPct, pal)
			bar := renderMiniBarWithPalette(usedPct, barW, ctxFg, bg, pal)
			label := optBg(lipgloss.NewStyle().Foreground(pal.Text).Bold(true), bg).Render("Context ")
			info := optBg(lipgloss.NewStyle().Foreground(pal.Subtext), bg).Render(
				fmt.Sprintf(" %d%% · %s / %s", int(math.Round(usedPct)), formatTokenCount(*u.ContextTokens), formatTokenCount(*u.ContextWindow)),
			)
			rows = append(rows, optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(label+bar+info, innerW-2, "…")))
		} else if m.threadID != "" {
			rows = append(rows, rowRender("Context window: unavailable for current thread", pal.Overlay0, false))
		}
		if u.TotalTokens != nil {
			rows = append(rows, rowRender("Session total tokens: "+formatTokenCount(*u.TotalTokens), pal.Overlay0, false))
		}

		now := time.Now()
		appendWindowRow := func(prefix string, defLabel string, w *RateLimitWindow) {
			if w == nil || w.UsedPercent == nil {
				return
			}
			rem := clampPercent(100 - *w.UsedPercent)
			fg := remainingQuotaColorWithPalette(rem, pal)
			lbl := formatWindowDurationLabel(w.WindowDurationMins, defLabel)
			leftSpan := optBg(lipgloss.NewStyle().Foreground(pal.Subtext), bg).Render(fmt.Sprintf("%s%-4s ", prefix, lbl))
			bar := renderMiniBarWithPalette(rem, barW, fg, bg, pal)
			remText := fmt.Sprintf(" %3d%% left", int(math.Round(rem)))
			if w.ResetsAt != nil && *w.ResetsAt > 0 {
				remText += " · " + formatResetCountdown(*w.ResetsAt, now)
			}
			rightSpan := optBg(lipgloss.NewStyle().Foreground(fg), bg).Render(remText)
			rows = append(rows, optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1).Render(ansi.Truncate(leftSpan+bar+rightSpan, innerW-2, "…")))
		}

		if len(u.Groups) > 0 {
			for _, g := range u.Groups {
				rows = append(rows, blank)
				rows = append(rows, rowRender(g.Name, pal.Text, true))
				appendWindowRow("  ", "5h", g.Primary)
				appendWindowRow("  ", "7d", g.Secondary)
			}
		} else if u.Primary != nil || u.Secondary != nil {
			rows = append(rows, blank)
			rows = append(rows, rowRender("Rate Limits", pal.Text, true))
			appendWindowRow("  ", "5h", u.Primary)
			appendWindowRow("  ", "7d", u.Secondary)
		} else if u.CreditsRemaining == nil {
			rows = append(rows, blank)
			rows = append(rows, rowRender("No provider quota windows reported for this runtime.", pal.Overlay0, false))
		}

		if u.CreditsRemaining != nil && *u.CreditsRemaining >= 0 {
			rows = append(rows, rowRender(fmt.Sprintf("Credits remaining: %.2f", *u.CreditsRemaining), pal.Subtext, false))
		}
	}

	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	targetRows := min(maxRows, 12)
	for len(rows) < targetRows {
		rows = append(rows, blank)
	}

	content := titleBar + "\n" + headerSep + "\n" + strings.Join(rows, "\n")
	if transparent {
		box := lipgloss.NewStyle().
			Border(lipgloss.NormalBorder()).
			BorderForeground(pal.Surface1).
			Foreground(pal.Text).
			Padding(1, 2).
			Width(boxW)
		return box.Render(content)
	}
	topRule := lipgloss.NewStyle().Foreground(accent).Background(bg).Render(strings.Repeat("━", modalW))
	box := lipgloss.NewStyle().
		Background(bg).
		Foreground(pal.Text).
		Padding(1, 2).
		Width(modalW)
	return lipgloss.JoinVertical(lipgloss.Left, topRule, box.Render(content))
}

func renderMiniBar(fillPercent float64, width int, fg, bg lipgloss.Color) string {
	return renderMiniBarWithPalette(fillPercent, width, fg, bg, defaultTUIPalette())
}

func renderMiniBarWithPalette(fillPercent float64, width int, fg, bg lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	if width <= 0 {
		return ""
	}
	pct := clampPercent(fillPercent)
	filled := int(math.Round(pct / 100 * float64(width)))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	fillSt := lipgloss.NewStyle().Foreground(fg)
	emptySt := lipgloss.NewStyle().Foreground(pal.Surface1)
	if bg != "" {
		fillSt = fillSt.Background(bg)
		emptySt = emptySt.Background(bg)
	}
	return fillSt.Render(strings.Repeat("━", filled)) + emptySt.Render(strings.Repeat("─", width-filled))
}

func clampPercent(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func remainingQuotaColor(rem float64) lipgloss.Color {
	return remainingQuotaColorWithPalette(rem, defaultTUIPalette())
}

func remainingQuotaColorWithPalette(rem float64, pal tuiPalette) lipgloss.Color {
	pal = pal.resolved()
	switch {
	case rem < 10:
		return pal.Red
	case rem < 30:
		return pal.Yellow
	default:
		return pal.Green
	}
}

func formatWindowDurationLabel(mins *int64, fallback string) string {
	if mins == nil || *mins <= 0 {
		return fallback
	}
	switch *mins {
	case 300:
		return "5h"
	case 10080:
		return "7d"
	default:
		if *mins%60 == 0 {
			return fmt.Sprintf("%dh", *mins/60)
		}
		return fmt.Sprintf("%dm", *mins)
	}
}

func formatResetCountdown(resetsAt int64, now time.Time) string {
	rem := time.Unix(resetsAt, 0).Sub(now)
	if rem <= 0 {
		return "resetting"
	}
	if rem < time.Hour {
		return fmt.Sprintf("resets %dm", max(1, int(rem.Minutes())))
	}
	if rem < 24*time.Hour {
		h := int(rem.Hours())
		m := int(rem.Minutes()) % 60
		return fmt.Sprintf("resets %dh%dm", h, m)
	}
	d := int(rem.Hours()) / 24
	h := int(rem.Hours()) % 24
	return fmt.Sprintf("resets %dd%dh", d, h)
}

func formatTokenCount(n int64) string {
	if n >= 1_000_000 {
		return fmt.Sprintf("%.1fM", float64(n)/1_000_000)
	}
	if n >= 1_000 {
		return fmt.Sprintf("%.1fk", float64(n)/1_000)
	}
	return fmt.Sprintf("%d", n)
}
