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

func (m *Model) checkpointTarget() (string, string) {
	if m == nil {
		return "", ""
	}
	if tid := strings.TrimSpace(m.threadID); tid != "" {
		return tid, m.workspace
	}
	if rid := strings.TrimSpace(m.activeOrchRunID); rid != "" {
		return "orch:" + rid, m.orchWorkspace()
	}
	return "", ""
}

func (m *Model) openCheckpointsOverlay() tea.Cmd {
	tid, ws := m.checkpointTarget()
	if tid == "" {
		m.setToast("Open a conversation or Orchestrator run first to inspect checkpoints")
		return nil
	}
	m.pendingResume = false
	m.overlay = OverlayCheckpoints
	m.ovFilter = ""
	m.ovSelected = 0
	m.checkpointsLoading = true
	m.checkpointsUnsupported = ""
	m.checkpointPreview = nil
	m.checkpointPreviewTitle = ""
	m.checkpointPreviewLoading = false
	m.checkpointGen++
	return m.loadCheckpointsCmd(m.openGen, m.checkpointGen, tid, ws)
}

func (m *Model) loadCheckpointsCmd(openGen, cpGen uint64, tid, ws string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	if strings.TrimSpace(tid) == "" {
		return nil
	}
	if hub == nil {
		return func() tea.Msg {
			return checkpointsLoadedMsg{gen: openGen, cpGen: cpGen, threadID: tid, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		params := map[string]any{
			"thread_id": tid,
			"limit":     30,
		}
		if ws != "" {
			params["workspace"] = ws
		}
		raw, err := hub.Call(cctx, "checkpoints/list", params)
		if err != nil {
			return checkpointsLoadedMsg{gen: openGen, cpGen: cpGen, threadID: tid, err: err}
		}
		var wire struct {
			Data                []CheckpointItem `json:"data"`
			CurrentCheckpointID string           `json:"current_checkpoint_id"`
			UnsupportedReason   string           `json:"unsupported_reason"`
		}
		if json.Unmarshal(raw, &wire) != nil {
			return checkpointsLoadedMsg{gen: openGen, cpGen: cpGen, threadID: tid, err: errors.New("invalid checkpoints/list response")}
		}
		return checkpointsLoadedMsg{
			gen:         openGen,
			cpGen:       cpGen,
			threadID:    tid,
			items:       wire.Data,
			currentID:   strings.TrimSpace(wire.CurrentCheckpointID),
			unsupported: strings.TrimSpace(wire.UnsupportedReason),
		}
	}
}

func (m *Model) previewCheckpointCmd(openGen, cpGen uint64, tid, ws, cpID, title string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	cleanID := strings.TrimSpace(cpID)
	if strings.TrimSpace(tid) == "" || cleanID == "" {
		return nil
	}
	if hub == nil {
		return func() tea.Msg {
			return checkpointPreviewLoadedMsg{gen: openGen, cpGen: cpGen, threadID: tid, targetTitle: title, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		pctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		params := map[string]any{
			"thread_id":     tid,
			"checkpoint_id": cleanID,
		}
		if ws != "" {
			params["workspace"] = ws
		}
		raw, err := hub.Call(pctx, "checkpoints/preview", params)
		if err != nil {
			return checkpointPreviewLoadedMsg{gen: openGen, cpGen: cpGen, threadID: tid, targetTitle: title, err: err}
		}
		var preview CheckpointPreview
		if json.Unmarshal(raw, &preview) != nil || strings.TrimSpace(preview.CheckpointID) == "" {
			return checkpointPreviewLoadedMsg{gen: openGen, cpGen: cpGen, threadID: tid, targetTitle: title, err: errors.New("invalid checkpoints/preview response")}
		}
		return checkpointPreviewLoadedMsg{
			gen:         openGen,
			cpGen:       cpGen,
			threadID:    tid,
			preview:     &preview,
			targetTitle: title,
		}
	}
}

func (m *Model) restoreCheckpointCmd(openGen, cpGen uint64, tid, ws, cpID string) tea.Cmd {
	hub := m.hub
	ctx := m.ctx
	cleanID := strings.TrimSpace(cpID)
	if strings.TrimSpace(tid) == "" || cleanID == "" {
		return nil
	}
	if hub == nil {
		return func() tea.Msg {
			return checkpointRestoredMsg{gen: openGen, cpGen: cpGen, threadID: tid, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		params := map[string]any{
			"thread_id":     tid,
			"checkpoint_id": cleanID,
		}
		if ws != "" {
			params["workspace"] = ws
		}
		raw, err := hub.Call(rctx, "checkpoints/restore", params)
		if err != nil {
			return checkpointRestoredMsg{gen: openGen, cpGen: cpGen, threadID: tid, err: err}
		}
		var res struct {
			RestoredID       string          `json:"restored_id"`
			UndoCheckpointID string          `json:"undo_checkpoint_id"`
			SafetyCheckpoint *CheckpointItem `json:"safety_checkpoint"`
			FilesAdded       int             `json:"files_added"`
			FilesModified    int             `json:"files_modified"`
			FilesDeleted     int             `json:"files_deleted"`
		}
		if json.Unmarshal(raw, &res) != nil {
			return checkpointRestoredMsg{gen: openGen, cpGen: cpGen, threadID: tid, err: errors.New("invalid checkpoints/restore response")}
		}
		undoID := strings.TrimSpace(res.UndoCheckpointID)
		if undoID == "" && res.SafetyCheckpoint != nil {
			undoID = strings.TrimSpace(res.SafetyCheckpoint.ID)
		}
		return checkpointRestoredMsg{
			gen:        openGen,
			cpGen:      cpGen,
			threadID:   tid,
			restoredID: firstNonEmpty(strings.TrimSpace(res.RestoredID), cleanID),
			undoID:     undoID,
			added:      res.FilesAdded,
			modified:   res.FilesModified,
			deleted:    res.FilesDeleted,
		}
	}
}

func formatCheckpointUnsupported(reason string) (string, string) {
	switch strings.TrimSpace(reason) {
	case "standalone_workspace":
		return "Checkpoints disabled in standalone workspace", "Open a project workspace folder to enable pre-turn snapshots"
	case "worktree_cleaned":
		return "Isolated worktree was cleaned up", "Worktree checkpoints are unavailable after cleanup"
	default:
		clean := singleLineTruncate(hubclient.SanitizeTerminalText(reason), 96)
		return "Checkpoints unavailable: " + clean, "Host reported unsupported checkpoint state"
	}
}

func (m *Model) checkpointPickerOptions() []PickerOption {
	if m.checkpointsLoading && len(m.checkpoints) == 0 && m.checkpointsUnsupported == "" && strings.TrimSpace(m.ovFilter) == "" {
		return nil
	}
	var opts []PickerOption
	if m.checkpointsUnsupported != "" {
		title, sub := formatCheckpointUnsupported(m.checkpointsUnsupported)
		opts = append(opts, PickerOption{
			ID:       "cp-unsupported",
			Title:    title,
			Subtitle: sub,
			Badge:    "disabled",
			Disabled: true,
		})
		return filterPickerOptions(opts, m.ovFilter)
	}
	if strings.TrimSpace(m.lastUndoCheckpointID) != "" {
		opts = append(opts, PickerOption{
			ID:       "cp-undo:" + m.lastUndoCheckpointID,
			Title:    "Undo last restore (pre_restore safety backup)",
			Subtitle: "Preview reverting workspace to backup " + m.lastUndoCheckpointID,
			Badge:    "undo",
		})
	}
	now := time.Now()
	for _, cp := range m.checkpoints {
		kindLbl := firstNonEmpty(strings.TrimSpace(cp.Kind), "auto")
		var subParts []string
		subParts = append(subParts, kindLbl)
		if !cp.CreatedAt.IsZero() {
			if rel := formatRelativeTime(cp.CreatedAt.UnixMilli(), now); rel != "" {
				subParts = append(subParts, rel)
			}
		}
		if cp.SkippedLargeFiles > 0 {
			subParts = append(subParts, fmt.Sprintf("skipped %d large", cp.SkippedLargeFiles))
		}
		badge := kindLbl
		if cp.ID != "" && cp.ID == m.currentCheckpointID {
			badge = "current"
		}
		opts = append(opts, PickerOption{
			ID:       "cp:" + cp.ID,
			Title:    singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(cp.Summary, cp.ID)), 96),
			Subtitle: strings.Join(subParts, " · "),
			Badge:    badge,
		})
	}
	if len(opts) == 0 {
		opts = append(opts, PickerOption{
			ID:       "cp-empty",
			Title:    "No checkpoints recorded yet",
			Subtitle: "Modex captures workspace snapshots before turns in project workspaces",
			Badge:    "empty",
			Disabled: true,
		})
	}
	opts = append(opts, PickerOption{
		ID:       "cp-refresh",
		Title:    "Refresh checkpoints",
		Subtitle: "Reload workspace checkpoint snapshots from host",
		Badge:    "refresh",
	})
	return filterPickerOptions(opts, m.ovFilter)
}

func (m *Model) handleCheckpointPreviewKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		m.checkpointPreviewLoading = false
		m.checkpointGen++
		m.overlay = OverlayCheckpoints
		return m, nil
	case tea.KeyEnter:
		if m.checkpointPreviewLoading {
			m.setToast("Still loading checkpoint diff preview…")
			return m, nil
		}
		p := m.checkpointPreview
		if p == nil {
			m.setToast("No checkpoint preview available")
			return m, nil
		}
		if m.checkpointRestoring {
			m.setToast("Checkpoint restore already in progress…")
			return m, nil
		}
		if p.Busy {
			return m, m.showNotice(firstNonEmpty(p.BusyReason, "Workspace is busy — finish the active turn before restoring"), true)
		}
		if p.ConflictPath != "" {
			return m, m.showNotice("Restore blocked by conflict path: "+p.ConflictPath, true)
		}
		tid, ws := m.checkpointTarget()
		m.confirmAction = &PendingConfirmAction{
			Kind:      "checkpoint_restore",
			Title:     "Restore workspace to checkpoint?",
			Subtitle:  fmt.Sprintf("+%d added · ~%d modified · -%d deleted · creates pre_restore safety backup", p.FilesAdded, p.FilesModified, p.FilesDeleted),
			ThreadID:  tid,
			Workspace: ws,
			Target:    p.CheckpointID,
		}
		m.overlay = OverlayConfirmAction
		m.ovFilter = ""
		m.ovSelected = 0
		return m, nil
	}
	return m, nil
}

func renderCheckpointPreviewModalWithPalette(m *Model, termWidth, maxHeight int, accent lipgloss.Color, pal tuiPalette) string {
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
	if modalW > 84 {
		modalW = 84
	}
	if modalW < 40 {
		modalW = 40
	}
	boxW := modalW
	innerW := modalW - 4
	bg := pal.Surface0
	maxRows := max(6, maxHeight-9)
	if transparent {
		boxW = max(16, modalW-2)
		innerW = max(12, boxW-4)
		bg = ""
		maxRows = max(6, maxHeight-10)
	}

	titleText := singleLineTruncate(hubclient.SanitizeTerminalText(firstNonEmpty(m.checkpointPreviewTitle, "Checkpoint Preview")), 0)
	rightHint := "Esc back"
	if !m.checkpointPreviewLoading && m.checkpointPreview != nil && !m.checkpointPreview.Busy && m.checkpointPreview.ConflictPath == "" && !m.checkpointRestoring {
		rightHint = "Enter restore · Esc back"
	}
	titleLeft := optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render("▲ " + titleText)
	titleRight := optBg(lipgloss.NewStyle().Foreground(pal.Overlay0), bg).Render(rightHint)
	gap := innerW - lipgloss.Width(titleLeft) - lipgloss.Width(titleRight)
	if gap < 1 {
		avail := max(8, innerW-lipgloss.Width(titleRight)-3)
		titleLeft = optBg(lipgloss.NewStyle().Foreground(accent).Bold(true), bg).Render("▲ " + ansi.Truncate(titleText, avail, "…"))
		gap = max(1, innerW-lipgloss.Width(titleLeft)-lipgloss.Width(titleRight))
	}
	titleBar := titleLeft + bgSpaces(gap, bg) + titleRight
	sep := ""
	if bg != "" {
		sep = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	} else {
		sep = lipgloss.NewStyle().Foreground(pal.Surface1).Width(innerW).Render(strings.Repeat("─", innerW))
	}
	rowRender := func(content string, fg lipgloss.Color, bold bool) string {
		st := optBg(lipgloss.NewStyle().Foreground(fg), bg).Width(innerW).Padding(0, 1)
		if bold {
			st = st.Bold(true)
		}
		return st.Render(ansi.Truncate(content, max(8, innerW-2), "…"))
	}

	var rows []string
	if m.checkpointPreviewLoading {
		skelSt := optBg(lipgloss.NewStyle(), bg).Width(innerW).Padding(0, 1)
		boneArea := max(6, innerW-2)
		for _, pct := range []int{42, 74, 62, 55} {
			bw := max(4, boneArea*pct/100)
			rows = append(rows, skelSt.Render(renderBoneLineWithPalette(bw, bg, pal)))
		}
	} else if p := m.checkpointPreview; p != nil {
		rows = append(rows, rowRender(
			fmt.Sprintf("Target: %s   (+%d added · ~%d modified · -%d deleted)",
				hubclient.SanitizeTerminalText(p.CheckpointID), p.FilesAdded, p.FilesModified, p.FilesDeleted),
			pal.Subtext, true,
		))
		if strings.TrimSpace(p.ConflictPath) != "" {
			rows = append(rows, rowRender("Conflict: "+hubclient.SanitizeTerminalText(p.ConflictPath), pal.Red, true))
		}
		if p.Busy && strings.TrimSpace(p.BusyReason) != "" {
			rows = append(rows, rowRender("Blocked: "+hubclient.SanitizeTerminalText(p.BusyReason), pal.Yellow, true))
		}
		if len(p.Paths) == 0 {
			rows = append(rows, rowRender("Workspace already matches this checkpoint (0 changed files).", pal.Overlay0, false))
		} else {
			pathSlots := max(2, maxRows-len(rows)-1)
			shown := min(len(p.Paths), pathSlots)
			for i := 0; i < shown; i++ {
				entry := p.Paths[i]
				tag := "~"
				fg := pal.Yellow
				switch strings.ToLower(strings.TrimSpace(entry.Status)) {
				case "added":
					tag = "+"
					fg = pal.Green
				case "deleted":
					tag = "-"
					fg = pal.Red
				}
				rows = append(rows, rowRender(tag+" "+hubclient.SanitizeTerminalText(entry.Path), fg, false))
			}
			if p.Truncated || len(p.Paths) > shown {
				rows = append(rows, rowRender(fmt.Sprintf("… %d path(s) previewed (truncated or clipped to fit)", shown), pal.Overlay0, false))
			}
		}
	} else {
		rows = append(rows, rowRender("Preview unavailable.", pal.Overlay0, false))
	}

	if len(rows) > maxRows {
		rows = rows[:maxRows]
	}
	blank := ""
	if bg != "" {
		blank = lipgloss.NewStyle().Background(bg).Width(innerW).Render("")
	}
	targetRows := min(maxRows, 12)
	for len(rows) < targetRows {
		rows = append(rows, blank)
	}

	content := titleBar + "\n" + sep + "\n" + strings.Join(rows, "\n")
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
