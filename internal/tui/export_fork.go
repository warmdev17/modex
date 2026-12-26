package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"
	"unicode"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
)

type transcriptExportInput struct {
	Title      string
	Agent      string
	Workspace  string
	ExportedAt time.Time
	Messages   []ChatMessage
}

var (
	exportSlashesRe   = regexp.MustCompile(`[\\/]+`)
	exportMultiDotRe  = regexp.MustCompile(`\.\.+`)
	exportIllegalRe   = regexp.MustCompile(`[:*?"<>|]+`)
	exportMultiDashRe = regexp.MustCompile(`-+`)
	exportSpaceRe     = regexp.MustCompile(`\s+`)
)

func isExportUnsafeControl(r rune) bool {
	return (r >= 0x0000 && r <= 0x0008) ||
		r == 0x000B || r == 0x000C ||
		(r >= 0x000E && r <= 0x001F) ||
		(r >= 0x007F && r <= 0x009F) ||
		(r >= 0x200B && r <= 0x200F) ||
		(r >= 0x202A && r <= 0x202E) ||
		(r >= 0x2066 && r <= 0x2069)
}

func stripExportControls(raw string, dropWhitespaceControls bool) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if isExportUnsafeControl(r) {
			continue
		}
		if dropWhitespaceControls && (r == '\t' || r == '\n' || r == '\r') {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func sanitizeExportSingleLine(raw string) string {
	cleaned := stripExportControls(raw, false)
	return strings.Join(strings.Fields(cleaned), " ")
}

func escapeInlineCode(raw string) string {
	return strings.ReplaceAll(raw, "`", "'")
}

func exportRoleHeading(role string) string {
	switch role {
	case "user":
		return "## User"
	case "assistant":
		return "## Assistant"
	case "error":
		return "## Error"
	default:
		return "## System"
	}
}

func hasExportableMessages(messages []ChatMessage) bool {
	for _, msg := range messages {
		if strings.TrimSpace(msg.Text) != "" || len(msg.Attachments) > 0 || len(msg.Tools) > 0 {
			return true
		}
	}
	return false
}

func formatTranscriptMarkdown(in transcriptExportInput) string {
	safeTitle := firstNonEmpty(sanitizeExportSingleLine(in.Title), "Modex Conversation")
	safeAgent := sanitizeExportSingleLine(in.Agent)
	safeWorkspace := sanitizeExportSingleLine(in.Workspace)
	ts := in.ExportedAt
	if ts.IsZero() {
		ts = time.Now().UTC()
	}
	isoExported := ts.UTC().Format(time.RFC3339)

	lines := []string{"# " + safeTitle, ""}
	if safeAgent != "" {
		lines = append(lines, "- **Agent:** "+safeAgent)
	}
	if safeWorkspace != "" {
		lines = append(lines, "- **Workspace:** `"+escapeInlineCode(safeWorkspace)+"`")
	}
	lines = append(lines, "- **Exported:** "+isoExported, "", "---")

	for _, msg := range in.Messages {
		body := strings.TrimRightFunc(msg.Text, unicode.IsSpace)
		hasText := strings.TrimSpace(body) != ""
		hasAtts := len(msg.Attachments) > 0
		hasTools := len(msg.Tools) > 0
		if !hasText && !hasAtts && !hasTools {
			continue
		}

		lines = append(lines, "", exportRoleHeading(msg.Role), "")

		if hasAtts {
			names := make([]string, 0, len(msg.Attachments))
			for _, att := range msg.Attachments {
				name := firstNonEmpty(sanitizeExportSingleLine(firstNonEmpty(att.Name, att.Path)), "attachment")
				names = append(names, "`"+escapeInlineCode(name)+"`")
			}
			lines = append(lines, "**Attachments:** "+strings.Join(names, ", "), "")
		}

		if hasTools {
			lines = append(lines, "<details>", fmt.Sprintf("<summary>Tools (%d)</summary>", len(msg.Tools)), "")
			for _, tool := range msg.Tools {
				status := firstNonEmpty(sanitizeExportSingleLine(tool.Status), "unknown")
				kind := firstNonEmpty(sanitizeExportSingleLine(tool.Kind), "tool")
				title := firstNonEmpty(sanitizeExportSingleLine(tool.Title), kind)
				exitSuffix := ""
				if tool.ExitCode != nil && *tool.ExitCode != 0 {
					exitSuffix = fmt.Sprintf(" (exit %d)", *tool.ExitCode)
				}
				lines = append(lines, fmt.Sprintf("- [%s] **%s** — `%s`%s", status, kind, escapeInlineCode(title), exitSuffix))
			}
			lines = append(lines, "", "</details>")
			if hasText {
				lines = append(lines, "")
			}
		}

		if hasText {
			lines = append(lines, body)
		}
	}

	return strings.Join(lines, "\n") + "\n"
}

func isWindowsReservedName(name string) bool {
	stem := name
	if idx := strings.IndexByte(stem, '.'); idx >= 0 {
		stem = stem[:idx]
	}
	switch strings.ToUpper(stem) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func sanitizeExportStem(raw string, maxBytes int, lowercase bool) string {
	s := stripExportControls(raw, true)
	s = exportSlashesRe.ReplaceAllString(s, "-")
	s = exportMultiDotRe.ReplaceAllString(s, ".")
	s = exportIllegalRe.ReplaceAllString(s, "")
	s = exportSpaceRe.ReplaceAllString(s, "-")
	s = exportMultiDashRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, ".-_")
	if strings.HasSuffix(strings.ToLower(s), ".md") {
		s = s[:len(s)-3]
		s = strings.Trim(s, ".-_")
	}
	if lowercase {
		s = strings.ToLower(s)
	}
	if s == "" {
		s = "conversation"
	}
	if isWindowsReservedName(s) {
		s = "modex-" + s
	}
	if maxBytes > 0 && len(s) > maxBytes {
		s = strings.TrimRight(truncateUTF8Bytes(s, maxBytes), ".-_")
		if s == "" {
			s = "conversation"
		}
	}
	return s
}

func sanitizeExportFilename(rawName string) string {
	return sanitizeExportStem(rawName, 80, false) + ".md"
}

func buildExportFilename(title string, exportedAt time.Time) string {
	if exportedAt.IsZero() {
		exportedAt = time.Now().UTC()
	}
	slug := sanitizeExportStem(title, 58, true)
	return fmt.Sprintf("modex-%s-%s.md", slug, exportedAt.UTC().Format("2006-01-02"))
}

func resolveExportPath(rawArg, title string, exportedAt time.Time) (string, error) {
	if strings.ContainsRune(rawArg, '\x00') {
		return "", errors.New("export path cannot contain null bytes")
	}
	if strings.ContainsAny(rawArg, "\r\n") {
		return "", errors.New("export path cannot contain newlines")
	}
	arg := strings.TrimSpace(rawArg)
	if arg == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		return filepath.Join(cwd, buildExportFilename(title, exportedAt)), nil
	}
	if arg == "~" || arg == "." || arg == ".." {
		return "", errors.New("export path is a directory; provide a file path")
	}
	if strings.HasSuffix(arg, "/") || (runtime.GOOS == "windows" && strings.HasSuffix(arg, `\`)) {
		return "", errors.New("export path is a directory; provide a file path")
	}
	if strings.HasPrefix(arg, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(arg, `~\`)) {
		home, err := os.UserHomeDir()
		if err != nil || strings.TrimSpace(home) == "" {
			return "", errors.New("could not resolve home directory")
		}
		arg = filepath.Join(home, arg[2:])
	}
	if base := filepath.Base(arg); base == "." || base == ".." || base == "" || base == string(filepath.Separator) || strings.Trim(base, ".") == "" {
		if strings.Trim(filepath.Base(arg), ".") == "" && filepath.Base(arg) != "" && filepath.Base(arg) != "." && filepath.Base(arg) != ".." {
			return "", errors.New("export path filename cannot be dots only")
		}
		return "", errors.New("export path is a directory; provide a file path")
	}
	if info, err := os.Stat(arg); err == nil && info.IsDir() {
		return "", errors.New("export path is a directory; provide a file path")
	}
	dir, base := filepath.Split(arg)
	if dir == "" {
		dir = "."
	}
	dest := filepath.Join(dir, sanitizeExportFilename(base))
	if info, err := os.Stat(dest); err == nil && info.IsDir() {
		return "", errors.New("export path is a directory; provide a file path")
	}
	if abs, err := filepath.Abs(dest); err == nil {
		return abs, nil
	}
	return filepath.Clean(dest), nil
}

func writeFileAtomic0600(destPath string, data []byte) error {
	dir := filepath.Dir(destPath)
	tmp, err := os.CreateTemp(dir, ".modex-export-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return err
	}
	committed = true
	return nil
}

func (m *Model) handleExportSlash(arg string) (tea.Model, tea.Cmd) {
	m.flushStreamPacer()
	if strings.TrimSpace(m.threadID) == "" {
		m.setErrorToast("Open a conversation first to export it")
		return m, nil
	}
	if !hasExportableMessages(m.messages) {
		m.setErrorToast("Nothing to export yet — transcript is empty")
		return m, nil
	}
	now := time.Now().UTC()
	title := firstNonEmpty(m.sessionTitleByID(m.threadID), m.activeSessionTitle(), "Modex Conversation")
	destPath, err := resolveExportPath(arg, title, now)
	if err != nil {
		m.setErrorToast("Export failed: " + hubclient.SanitizeTerminalText(err.Error()))
		return m, nil
	}
	md := formatTranscriptMarkdown(transcriptExportInput{
		Title:      title,
		Agent:      m.agentID,
		Workspace:  m.workspace,
		ExportedAt: now,
		Messages:   m.messages,
	})
	if err := writeFileAtomic0600(destPath, []byte(md)); err != nil {
		m.setErrorToast("Export failed: " + hubclient.SanitizeTerminalText(err.Error()))
		return m, nil
	}
	m.setToast("Exported " + hubclient.SanitizeTerminalText(destPath))
	return m, nil
}

func extractForkedThreadMeta(raw json.RawMessage) (id, workspace string) {
	var payload struct {
		ID        string `json:"id"`
		Workspace string `json:"workspace"`
		Cwd       string `json:"cwd"`
		Thread    struct {
			ID        string `json:"id"`
			Workspace string `json:"workspace"`
			Cwd       string `json:"cwd"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &payload) != nil {
		return "", ""
	}
	id = firstNonEmpty(strings.TrimSpace(payload.Thread.ID), strings.TrimSpace(payload.ID))
	workspace = firstNonEmpty(
		strings.TrimSpace(payload.Thread.Workspace),
		strings.TrimSpace(payload.Thread.Cwd),
		strings.TrimSpace(payload.Workspace),
		strings.TrimSpace(payload.Cwd),
	)
	return id, workspace
}

func (m *Model) handleForkSlash() (tea.Model, tea.Cmd) {
	if m.hub == nil || !m.connected {
		m.setErrorToast("Not connected to host — cannot fork conversation")
		return m, nil
	}
	if m.activeOrchRunID != "" {
		m.setErrorToast("Cannot fork an Orchestrator run — open a chat conversation first")
		return m, nil
	}
	tid := strings.TrimSpace(m.threadID)
	if tid == "" {
		m.setErrorToast("Open a conversation first to fork it")
		return m, nil
	}
	if m.turnBlocksOptionChange() || m.stoppingTurn {
		m.setErrorToast("Wait for the active turn to finish before forking")
		return m, nil
	}
	if m.forking {
		m.setToast("Fork already in progress…")
		return m, nil
	}
	ws := strings.TrimSpace(firstNonEmpty(m.workspaceForThread(tid), m.workspace))
	m.forking = true
	m.setToast("Forking conversation…")
	return m, m.forkSessionCmd(tid, ws)
}

func (m *Model) forkSessionCmd(threadID, ws string) tea.Cmd {
	hub := m.hub
	hostGen := m.hostGen
	openGen := m.openGen
	ctx := m.ctx
	tid := strings.TrimSpace(threadID)
	cleanWS := strings.TrimSpace(ws)
	if tid == "" {
		return nil
	}
	if hub == nil {
		return func() tea.Msg {
			return sessionActionMsg{hostGen: hostGen, openGen: openGen, action: "fork", err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		params := map[string]any{"thread_id": tid}
		if cleanWS != "" {
			params["workspace"] = cleanWS
		}
		raw, err := hub.Call(fctx, "threads/fork", params)
		if err != nil {
			return sessionActionMsg{hostGen: hostGen, openGen: openGen, action: "fork", err: err}
		}
		forkedID, forkedWS := extractForkedThreadMeta(raw)
		if forkedID == "" {
			return sessionActionMsg{hostGen: hostGen, openGen: openGen, action: "fork", err: errors.New("runtime returned empty forked thread ID")}
		}
		return sessionActionMsg{
			hostGen:   hostGen,
			openGen:   openGen,
			action:    "fork",
			threadID:  forkedID,
			workspace: firstNonEmpty(forkedWS, cleanWS),
		}
	}
}
