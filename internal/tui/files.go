package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/warmdev/modex/internal/editor"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/remotehub"
)

const tuiMaxFilePreviewBytes = 1 * 1024 * 1024

type fileListLoadedMsg struct {
	gen       uint64
	workspace string
	entries   []FileEntry
	truncated bool
	err       error
}

type fileViewerLoadedMsg struct {
	gen       uint64
	workspace string
	cleanPath string
	relPath   string
	lang      string
	mime      string
	size      int64
	truncated bool
	binary    bool
	lines     []string
	err       error
}

type fileEditorDoneMsg struct {
	gen          uint64
	workspace    string
	relPath      string
	editorName   string
	reloadViewer bool
	err          error
}

type tuiFileLink struct {
	Label     string
	Path      string
	WebURL    string
	LineStart int
	LineEnd   int
	IsAbs     bool
}

type transcriptLinkHit struct {
	colStart int
	colEnd   int
	link     tuiFileLink
}

var tuiKnownExtensionlessFiles = map[string]bool{
	"makefile": true, "gnumakefile": true, "dockerfile": true,
	"readme": true, "changelog": true, "license": true,
	".gitignore": true, ".gitattributes": true, ".editorconfig": true, ".env": true,
}

func parseTUILineFragment(fragment string) (lineStart, lineEnd int) {
	f := strings.TrimSpace(fragment)
	if f == "" {
		return 0, 0
	}
	f = strings.TrimPrefix(strings.TrimPrefix(f, "L"), "l")
	startStr, endStr, hasRange := strings.Cut(f, "-")
	s, err := strconv.Atoi(startStr)
	if err != nil || s <= 0 {
		return 0, 0
	}
	if !hasRange {
		return s, 0
	}
	endStr = strings.TrimPrefix(strings.TrimPrefix(endStr, "L"), "l")
	e, err := strconv.Atoi(endStr)
	if err != nil || e < s {
		return s, 0
	}
	return s, e
}

func parseTUIFileLink(rawURL string) (targetPath string, lineStart, lineEnd int, isAbs bool, ok bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") || strings.HasPrefix(trimmed, "#") || strings.HasPrefix(trimmed, "//") {
		return "", 0, 0, false, false
	}
	rawBase, fragment, _ := strings.Cut(trimmed, "#")
	if rawBase == "" {
		return "", 0, 0, false, false
	}
	lower := strings.ToLower(rawBase)
	if strings.HasPrefix(lower, "file://") {
		rest := rawBase[len("file://"):]
		if strings.HasPrefix(strings.ToLower(rest), "localhost/") {
			rest = rest[len("localhost"):]
		}
		if !strings.HasPrefix(rest, "/") {
			return "", 0, 0, false, false
		}
		decoded, err := url.PathUnescape(rest)
		if err != nil || decoded == "" || strings.ContainsAny(decoded, "\r\n\x00") {
			return "", 0, 0, false, false
		}
		if len(decoded) >= 4 && decoded[0] == '/' && ((decoded[1] >= 'A' && decoded[1] <= 'Z') || (decoded[1] >= 'a' && decoded[1] <= 'z')) && decoded[2] == ':' && decoded[3] == '/' {
			decoded = decoded[1:]
		}
		ls, le := parseTUILineFragment(fragment)
		return decoded, ls, le, true, true
	}
	for _, reject := range []string{"http:", "https:", "mailto:", "tel:", "javascript:", "data:", "blob:", "conversation:"} {
		if strings.HasPrefix(lower, reject) {
			return "", 0, 0, false, false
		}
	}
	if colon := strings.IndexByte(rawBase, ':'); colon > 0 && !strings.ContainsAny(rawBase[:colon], "/\\") {
		if !(colon == 1 && len(rawBase) >= 3 && (rawBase[2] == '/' || rawBase[2] == '\\')) {
			return "", 0, 0, false, false
		}
	}
	decoded, err := url.PathUnescape(rawBase)
	if err != nil || decoded == "" || strings.ContainsAny(decoded, "\r\n\x00") {
		return "", 0, 0, false, false
	}
	isWinAbs := len(decoded) >= 3 && ((decoded[0] >= 'A' && decoded[0] <= 'Z') || (decoded[0] >= 'a' && decoded[0] <= 'z')) && decoded[1] == ':' && (decoded[2] == '/' || decoded[2] == '\\')
	isAbs = strings.HasPrefix(decoded, "/") || isWinAbs
	cleaned := decoded
	if !isAbs {
		cleaned = strings.TrimPrefix(cleaned, "./")
	}
	if cleaned == "" || cleaned == "." || cleaned == ".." {
		return "", 0, 0, false, false
	}
	base := path.Base(strings.ReplaceAll(cleaned, `\`, `/`))
	if !isAbs {
		hasSlash := strings.ContainsAny(cleaned, `/\`)
		ext := path.Ext(base)
		hasExt := len(ext) >= 2 && len(ext) <= 13
		if !hasSlash && !hasExt && !tuiKnownExtensionlessFiles[strings.ToLower(base)] {
			return "", 0, 0, false, false
		}
	}
	ls, le := parseTUILineFragment(fragment)
	return cleaned, ls, le, isAbs, true
}

func parseTUIWebLink(rawURL string) (string, bool) {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" || strings.ContainsAny(trimmed, " \t\r\n\x00\x1b\x07") {
		return "", false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return u.String(), true
}

func extractMarkdownTranscriptLinks(raw string) []tuiFileLink {
	if raw == "" || !strings.Contains(raw, "](") {
		return nil
	}
	var out []tuiFileLink
	seen := make(map[string]bool)
	for i := 0; i < len(raw); {
		if raw[i] != '[' {
			i++
			continue
		}
		label, rawURL, consumed, ok := parseMarkdownLinkWithURL(raw[i:])
		if !ok {
			i++
			continue
		}
		if webURL, validWeb := parseTUIWebLink(rawURL); validWeb {
			key := "web:" + webURL
			if !seen[key] {
				seen[key] = true
				out = append(out, tuiFileLink{
					Label:  label,
					WebURL: webURL,
				})
			}
		} else if p, ls, le, isAbs, validFile := parseTUIFileLink(rawURL); validFile {
			key := fmt.Sprintf("file:%s#%d-%d", p, ls, le)
			if !seen[key] {
				seen[key] = true
				out = append(out, tuiFileLink{
					Label:     label,
					Path:      p,
					LineStart: ls,
					LineEnd:   le,
					IsAbs:     isAbs,
				})
			}
		}
		i += consumed
	}
	return out
}

func (m *Model) openWebURLCmd(rawURL string) tea.Cmd {
	openFn := m.openBrowser
	return func() tea.Msg {
		if openFn == nil {
			return webOpenDoneMsg{url: rawURL, err: errors.New("browser opener unavailable")}
		}
		return webOpenDoneMsg{url: rawURL, err: openFn(rawURL)}
	}
}

func extractMarkdownFileLinks(raw string) []tuiFileLink {
	if raw == "" || !strings.Contains(raw, "](") {
		return nil
	}
	var out []tuiFileLink
	seen := make(map[string]bool)
	for i := 0; i < len(raw); {
		if raw[i] != '[' {
			i++
			continue
		}
		label, rawURL, consumed, ok := parseMarkdownLinkWithURL(raw[i:])
		if !ok {
			i++
			continue
		}
		p, ls, le, isAbs, valid := parseTUIFileLink(rawURL)
		if valid {
			key := fmt.Sprintf("%s#%d-%d", p, ls, le)
			if !seen[key] {
				seen[key] = true
				out = append(out, tuiFileLink{
					Label:     label,
					Path:      p,
					LineStart: ls,
					LineEnd:   le,
					IsAbs:     isAbs,
				})
			}
		}
		i += consumed
	}
	return out
}

func (m *Model) resolveFileLinkWorkspace(link tuiFileLink) string {
	primary := m.activeFileWorkspace()
	if !link.IsAbs {
		return primary
	}
	candidates := []string{primary, m.workspace, m.repoWorkspace}
	for _, p := range m.remoteProjects {
		candidates = append(candidates, p.Root)
	}
	for _, s := range m.sessions {
		candidates = append(candidates, s.Workspace)
	}
	targetNorm := strings.TrimRight(strings.ReplaceAll(link.Path, `\`, `/`), "/")
	best := ""
	bestLen := -1
	for _, ws := range candidates {
		ws = strings.TrimSpace(ws)
		if ws == "" {
			continue
		}
		wsNorm := strings.TrimRight(strings.ReplaceAll(ws, `\`, `/`), "/")
		if wsNorm == "" {
			wsNorm = "/"
		}
		if (targetNorm == wsNorm || strings.HasPrefix(targetNorm, wsNorm+"/")) && len(wsNorm) > bestLen {
			best = ws
			bestLen = len(wsNorm)
		}
	}
	if best != "" {
		return best
	}
	return primary
}

func (m *Model) recentReplyFileLinks() []tuiFileLink {
	msgs := m.activeTranscriptMessages()
	var out []tuiFileLink
	seen := make(map[string]bool)
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role != "assistant" {
			continue
		}
		for _, fl := range extractMarkdownFileLinks(msgs[i].Text) {
			key := fmt.Sprintf("%s#%d-%d", fl.Path, fl.LineStart, fl.LineEnd)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, fl)
		}
	}
	return out
}

func (m *Model) resetFileBrowserState() {
	m.fileGen++
	m.filesLoading = false
	m.fileEntries = nil
	m.filesTruncated = false
	m.filesErr = ""
	m.fileViewerLoading = false
	m.fileViewerPath = ""
	m.fileViewerRelPath = ""
	m.fileViewerWorkspace = ""
	m.fileViewerLang = ""
	m.fileViewerSize = 0
	m.fileViewerTruncated = false
	m.fileViewerBinary = false
	m.fileViewerMime = ""
	m.fileViewerLines = nil
	m.fileViewerHighlighted = nil
	m.fileViewerScroll = 0
	m.fileViewerLineStart = 0
	m.fileViewerLineEnd = 0
	m.fileViewerReturnPicker = false
	m.fileViewerErr = ""
}

func (m *Model) activeFileWorkspace() string {
	if m.isRemoteHost() {
		return firstNonEmpty(m.workspace, m.repoWorkspace)
	}
	return firstNonEmpty(m.workspace, m.repoWorkspace, m.localWorkspace)
}

func fileViewerBodyHeight(termHeight int) int {
	boxH := min(max(12, termHeight-4), 34)
	return max(4, boxH-6)
}

func fileViewerVisibleCodeRows(termHeight int, truncated bool) int {
	bodyH := fileViewerBodyHeight(termHeight)
	if truncated && bodyH > 1 {
		return bodyH - 1
	}
	return bodyH
}

func (m *Model) handleFilesSlash(arg string) (tea.Model, tea.Cmd) {
	return m, m.openFilePickerOverlay(strings.TrimSpace(arg))
}

func (m *Model) handleViewSlash(arg string) (tea.Model, tea.Cmd) {
	reqPath := strings.TrimSpace(arg)
	if reqPath == "" {
		return m, m.openFilePickerOverlay("")
	}
	ws := m.activeFileWorkspace()
	if ws == "" {
		return m, m.showNotice("Open a workspace first to view files", true)
	}
	return m, m.startFileViewer(ws, reqPath, false)
}

func (m *Model) handleEditSlash(arg string) (tea.Model, tea.Cmd) {
	reqPath := strings.TrimSpace(arg)
	if reqPath == "" {
		return m, m.openFilePickerOverlay("")
	}
	ws := m.activeFileWorkspace()
	if ws == "" {
		return m, m.showNotice("Open a workspace first to edit files", true)
	}
	return m, m.openFileInEditorCmd(ws, reqPath, false)
}

func (m *Model) openFilePickerOverlay(initialQuery string) tea.Cmd {
	ws := m.activeFileWorkspace()
	if ws == "" {
		return m.showNotice("Open a workspace first to browse files", true)
	}
	m.pendingResume = false
	m.overlay = OverlayFilePicker
	m.ovFilter = initialQuery
	m.ovSelected = 0
	m.filesLoading = true
	m.filesErr = ""
	m.fileEntries = nil
	m.filesTruncated = false
	m.fileGen++
	gen := m.fileGen
	hub := m.hub
	ctx := m.ctx
	if hub == nil {
		return func() tea.Msg {
			return fileListLoadedMsg{gen: gen, workspace: ws, err: errHubReconnecting}
		}
	}
	return func() tea.Msg {
		fctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		raw, err := hub.Call(fctx, "workspace/files", map[string]any{
			"workspace": ws,
			"query":     "",
			"limit":     200,
		})
		if err != nil {
			return fileListLoadedMsg{gen: gen, workspace: ws, err: err}
		}
		var out struct {
			Files []struct {
				Name         string `json:"name"`
				RelativePath string `json:"relative_path"`
				Path         string `json:"path"`
				Size         int64  `json:"size"`
			} `json:"files"`
			Truncated bool `json:"truncated"`
		}
		if json.Unmarshal(raw, &out) != nil {
			return fileListLoadedMsg{gen: gen, workspace: ws, err: errors.New("invalid workspace/files response")}
		}
		entries := make([]FileEntry, 0, len(out.Files))
		for _, f := range out.Files {
			rel := firstNonEmpty(f.RelativePath, f.Path, f.Name)
			if rel == "" {
				continue
			}
			entries = append(entries, FileEntry{
				Name:         firstNonEmpty(f.Name, path.Base(strings.ReplaceAll(rel, `\`, `/`))),
				RelativePath: rel,
				Size:         f.Size,
			})
		}
		return fileListLoadedMsg{gen: gen, workspace: ws, entries: entries, truncated: out.Truncated}
	}
}

func (m *Model) startFileViewer(ws, reqPath string, returnToPicker bool) tea.Cmd {
	return m.startFileViewerAtLine(ws, reqPath, 0, 0, returnToPicker)
}

func (m *Model) startFileViewerAtLine(ws, reqPath string, lineStart, lineEnd int, returnToPicker bool) tea.Cmd {
	m.overlay = OverlayFileViewer
	m.fileViewerLoading = true
	m.fileViewerWorkspace = ws
	m.fileViewerRelPath = reqPath
	m.fileViewerPath = ""
	m.fileViewerLang = detectTUILangFromPath(reqPath)
	m.fileViewerSize = 0
	m.fileViewerTruncated = false
	m.fileViewerBinary = false
	m.fileViewerMime = ""
	m.fileViewerLines = nil
	m.fileViewerHighlighted = nil
	m.fileViewerScroll = 0
	m.fileViewerLineStart = lineStart
	m.fileViewerLineEnd = lineEnd
	m.fileViewerReturnPicker = returnToPicker
	m.fileViewerErr = ""
	m.fileGen++
	gen := m.fileGen
	isRemote := m.isRemoteHost()
	hub := m.hub
	ctx := m.ctx
	return func() tea.Msg {
		if isRemote {
			rc, ok := hub.(RemoteHubTransport)
			if hub == nil || !ok {
				return fileViewerLoadedMsg{gen: gen, workspace: ws, relPath: reqPath, err: errors.New("remote host is disconnected")}
			}
			rctx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			data, canonPath, size, truncated, err := rc.ReadWorkspaceFile(rctx, ws, ws, reqPath, tuiMaxFilePreviewBytes, true)
			if err != nil {
				return fileViewerLoadedMsg{gen: gen, workspace: ws, relPath: reqPath, err: err}
			}
			return buildTUIFileLoadedMsg(gen, ws, canonPath, reqPath, size, data, truncated)
		}
		cleanPath, relPath, f, info, err := openLocalTUIRegularFile(ws, reqPath)
		if err != nil {
			return fileViewerLoadedMsg{gen: gen, workspace: ws, relPath: reqPath, err: err}
		}
		defer f.Close()
		buf := make([]byte, tuiMaxFilePreviewBytes+1)
		n, _ := io.ReadFull(f, buf)
		buf = buf[:n]
		truncated := info.Size() > tuiMaxFilePreviewBytes || int64(n) > tuiMaxFilePreviewBytes
		if int64(len(buf)) > tuiMaxFilePreviewBytes {
			buf = buf[:tuiMaxFilePreviewBytes]
		}
		return buildTUIFileLoadedMsg(gen, ws, cleanPath, relPath, info.Size(), buf, truncated)
	}
}

func openLocalTUIRegularFile(ws, reqPath string) (string, string, *os.File, os.FileInfo, error) {
	if strings.TrimSpace(ws) == "" || strings.TrimSpace(reqPath) == "" ||
		strings.ContainsAny(ws, "\r\n\x00") || strings.ContainsAny(reqPath, "\r\n\x00") {
		return "", "", nil, nil, remotehub.ErrForbiddenPath
	}
	wsRoot, err := filepath.EvalSymlinks(ws)
	if err != nil {
		return "", "", nil, nil, fmt.Errorf("workspace unavailable: %w", err)
	}
	var candidate string
	if filepath.IsAbs(reqPath) {
		candidate = filepath.Clean(reqPath)
	} else {
		candidate = filepath.Join(wsRoot, filepath.FromSlash(reqPath))
	}
	resolved, err := filepath.EvalSymlinks(candidate)
	if err != nil {
		return "", "", nil, nil, err
	}
	rel, err := filepath.Rel(wsRoot, resolved)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", "", nil, nil, remotehub.ErrForbiddenPath
	}
	resolvedStat, err := os.Lstat(resolved)
	if err != nil || !resolvedStat.Mode().IsRegular() {
		return "", "", nil, nil, errors.New("not a regular file")
	}
	openPath := candidate
	if lInfo, lErr := os.Lstat(candidate); lErr == nil && lInfo.Mode()&os.ModeSymlink != 0 {
		openPath = resolved
	}
	fh, err := hoststate.OpenRegularNoFollow(openPath)
	if err != nil {
		return "", "", nil, nil, err
	}
	fi, err := fh.Stat()
	if err != nil || !fi.Mode().IsRegular() || !os.SameFile(fi, resolvedStat) {
		_ = fh.Close()
		return "", "", nil, nil, remotehub.ErrForbiddenPath
	}
	return resolved, filepath.ToSlash(rel), fh, fi, nil
}

func buildTUIFileLoadedMsg(gen uint64, ws, cleanPath, relPath string, size int64, data []byte, truncated bool) fileViewerLoadedMsg {
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	mimeType := "text/plain; charset=utf-8"
	if len(head) > 0 {
		mimeType = http.DetectContentType(head)
	}
	isText := len(head) == 0 || looksLikeTUIText(head)
	msg := fileViewerLoadedMsg{
		gen:       gen,
		workspace: ws,
		cleanPath: cleanPath,
		relPath:   relPath,
		lang:      detectTUILangFromPath(relPath),
		mime:      mimeType,
		size:      size,
		truncated: truncated,
		binary:    !isText,
	}
	if isText {
		s := data
		for i := 0; i < 3 && len(s) > 0 && !utf8.Valid(s); i++ {
			s = s[:len(s)-1]
		}
		text := strings.ReplaceAll(string(s), "\r\n", "\n")
		msg.lines = strings.Split(text, "\n")
	}
	return msg
}

func looksLikeTUIText(sample []byte) bool {
	if bytes.IndexByte(sample, 0) >= 0 {
		return false
	}
	if len(sample) == 8192 {
		for i := 0; i < 3 && len(sample) > 0 && !utf8.Valid(sample); i++ {
			sample = sample[:len(sample)-1]
		}
	}
	return utf8.Valid(sample)
}

func detectTUILangFromPath(filePath string) string {
	norm := strings.ReplaceAll(filePath, `\`, `/`)
	base := strings.ToLower(path.Base(norm))
	switch base {
	case "dockerfile":
		return "dockerfile"
	case "makefile", "gnumakefile":
		return "makefile"
	case ".bashrc", ".zshrc", ".profile", ".env", ".env.local", ".env.example":
		return "bash"
	}
	if strings.HasPrefix(base, "dockerfile.") {
		return "dockerfile"
	}
	if strings.HasPrefix(base, ".env.") {
		return "bash"
	}
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(base)), ".")
	if ext == "" {
		return "text"
	}
	if normLang := normalizeSyntaxLang(ext); normLang != "" {
		return normLang
	}
	return "text"
}

func formatTUIFileSize(bytes int64) string {
	if bytes <= 0 {
		return "0 B"
	}
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(bytes)/(1024*1024))
	}
}

func (m *Model) openFileInEditorCmd(ws, reqPath string, reloadViewer bool) tea.Cmd {
	if m.isRemoteHost() {
		return m.showNotice("Editing remote files in local $EDITOR is not supported yet — viewing is read-only", true)
	}
	cleanPath, relPath, f, _, err := openLocalTUIRegularFile(ws, reqPath)
	if err != nil {
		return m.showNotice("Cannot open file: "+err.Error(), true)
	}
	_ = f.Close()
	cmd, editorName, err := editor.ResolveTerminalEditor(cleanPath)
	if err != nil {
		return m.showNotice(err.Error(), true)
	}
	gen := m.fileGen
	execFn := m.opts.ExecEditor
	if execFn == nil {
		execFn = func(c *exec.Cmd, done func(error) tea.Msg) tea.Cmd {
			return tea.ExecProcess(c, done)
		}
	}
	return execFn(cmd, func(runErr error) tea.Msg {
		return fileEditorDoneMsg{
			gen:          gen,
			workspace:    ws,
			relPath:      relPath,
			editorName:   editorName,
			reloadViewer: reloadViewer,
			err:          runErr,
		}
	})
}

func (m *Model) filePickerOptions() []PickerOption {
	if m.filesLoading && len(m.fileEntries) == 0 && m.filesErr == "" && strings.TrimSpace(m.ovFilter) == "" {
		return nil
	}
	if m.filesErr != "" {
		return []PickerOption{{ID: "file-retry", Title: "Retry loading files", Subtitle: hubclient.SanitizeTerminalText(m.filesErr), Badge: "error"}}
	}
	replyLinks := m.recentReplyFileLinks()
	opts := make([]PickerOption, 0, len(replyLinks)+len(m.fileEntries))
	seenRel := make(map[string]bool, len(replyLinks))
	for idx, fl := range replyLinks {
		sub := "From reply"
		if fl.LineStart > 0 {
			if fl.LineEnd > fl.LineStart {
				sub += fmt.Sprintf(" · L%d-%d", fl.LineStart, fl.LineEnd)
			} else {
				sub += fmt.Sprintf(" · L%d", fl.LineStart)
			}
		}
		if !m.isRemoteHost() {
			sub += " · Enter view · Ctrl+E $EDITOR"
		} else {
			sub += " · Enter view (read-only)"
		}
		title := hubclient.SanitizeTerminalText(fl.Path)
		if fl.LineStart > 0 {
			title = fmt.Sprintf("%s:%d", title, fl.LineStart)
		}
		opts = append(opts, PickerOption{
			ID:       fmt.Sprintf("filelink:%d", idx),
			Title:    title,
			Subtitle: sub,
			Badge:    "link",
		})
		seenRel[fl.Path] = true
	}
	for _, f := range m.fileEntries {
		if seenRel[f.RelativePath] {
			continue
		}
		badge := strings.ToUpper(detectTUILangFromPath(f.RelativePath))
		if badge == "TEXT" {
			badge = ""
		}
		if len(badge) > 4 {
			badge = badge[:4]
		}
		sub := formatTUIFileSize(f.Size)
		if !m.isRemoteHost() {
			sub += " · Enter view · Ctrl+E $EDITOR · Tab @mention"
		} else {
			sub += " · Enter view (read-only) · Tab @mention"
		}
		opts = append(opts, PickerOption{
			ID:       "file:" + f.RelativePath,
			Title:    f.RelativePath,
			Subtitle: sub,
			Badge:    badge,
		})
	}
	if len(opts) == 0 && !m.filesLoading {
		return []PickerOption{{ID: "file-empty", Title: "No files indexed in workspace", Subtitle: m.activeFileWorkspace(), Disabled: true}}
	}
	return filterPickerOptions(opts, m.ovFilter)
}

func (m *Model) handleFileViewerKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	maxLines := len(m.fileViewerLines)
	viewH := fileViewerVisibleCodeRows(m.height, m.fileViewerTruncated)
	maxScroll := max(0, maxLines-viewH)

	switch msg.Type {
	case tea.KeyEsc:
		if m.fileViewerReturnPicker {
			m.overlay = OverlayFilePicker
			return m, nil
		}
		m.overlay = OverlayNone
		return m, nil
	case tea.KeyUp:
		m.fileViewerScroll = max(0, m.fileViewerScroll-1)
		return m, nil
	case tea.KeyDown:
		m.fileViewerScroll = min(maxScroll, m.fileViewerScroll+1)
		return m, nil
	case tea.KeyPgUp, tea.KeyCtrlU:
		m.fileViewerScroll = max(0, m.fileViewerScroll-max(4, viewH/2))
		return m, nil
	case tea.KeyPgDown, tea.KeyCtrlD, tea.KeySpace:
		m.fileViewerScroll = min(maxScroll, m.fileViewerScroll+max(4, viewH/2))
		return m, nil
	case tea.KeyHome:
		m.fileViewerScroll = 0
		return m, nil
	case tea.KeyEnd:
		m.fileViewerScroll = maxScroll
		return m, nil
	case tea.KeyCtrlE:
		if m.fileViewerWorkspace != "" && m.fileViewerRelPath != "" {
			return m, m.openFileInEditorCmd(m.fileViewerWorkspace, m.fileViewerRelPath, true)
		}
		return m, nil
	case tea.KeyRunes:
		if len(msg.Runes) == 1 {
			switch msg.Runes[0] {
			case 'q', 'Q':
				if m.fileViewerReturnPicker {
					m.overlay = OverlayFilePicker
					return m, nil
				}
				m.overlay = OverlayNone
				return m, nil
			case 'j':
				m.fileViewerScroll = min(maxScroll, m.fileViewerScroll+1)
			case 'k':
				m.fileViewerScroll = max(0, m.fileViewerScroll-1)
			case 'g':
				m.fileViewerScroll = 0
			case 'G':
				m.fileViewerScroll = maxScroll
			case 'e', 'E':
				if m.fileViewerWorkspace != "" && m.fileViewerRelPath != "" {
					return m, m.openFileInEditorCmd(m.fileViewerWorkspace, m.fileViewerRelPath, true)
				}
			case 'o', 'O':
				if m.isRemoteHost() {
					return m, m.showNotice("Opening remote files in a local app is not supported yet", true)
				}
				if m.fileViewerLoading || m.fileViewerErr != "" || m.fileViewerPath == "" {
					return m, nil
				}
				openFn := m.opts.OpenSystemFile
				if openFn == nil {
					openFn = func(p string) (string, error) {
						cmd, lbl, err := editor.ResolveDesktopEditor(editor.PresetSystem, p)
						if err != nil {
							return "", err
						}
						if err := editor.LaunchDetached(cmd); err != nil {
							return "", err
						}
						return lbl, nil
					}
				}
				if _, err := openFn(m.fileViewerPath); err != nil {
					return m, m.showNotice("Open failed: "+hubclient.SanitizeTerminalText(err.Error()), true)
				}
				baseName := hubclient.SanitizeTerminalText(path.Base(strings.ReplaceAll(m.fileViewerRelPath, `\`, `/`)))
				m.setToast("Opened " + baseName + " with OS default")
			case 'y', 'c':
				if len(m.fileViewerLines) > 0 {
					raw := strings.Join(m.fileViewerLines, "\n")
					seq := OSC52Sequence(raw, m.opts.InTmux)
					if seq != "" && m.opts.ClipboardOut != nil {
						_, _ = io.WriteString(m.opts.ClipboardOut, seq)
						if len(raw) > maxOSC52Bytes {
							m.setToast("Copied first 64 KB via OSC 52 (clipboard limit)")
						} else {
							m.setToast("Copied file contents via OSC 52")
						}
					}
				}
			case '@', 'i':
				if m.fileViewerRelPath != "" {
					m.insertComposerMention(m.fileViewerRelPath)
					m.overlay = OverlayNone
					m.setToast("Inserted @" + hubclient.SanitizeTerminalText(m.fileViewerRelPath))
				}
			}
		}
	}
	return m, nil
}

func (m *Model) insertComposerMention(relPath string) {
	token := "@" + relPath + " "
	cur := m.comp.Text()
	if cur != "" && !strings.HasSuffix(cur, " ") && !strings.HasSuffix(cur, "\n") {
		cur += " "
	}
	m.comp.SetText(cur + token)
}

func renderFileViewerModalWithPalette(m *Model, w, h int, accent lipgloss.Color, pal tuiPalette) string {
	pal = pal.resolved()
	boxW := min(max(36, w-4), 112)
	innerW := max(20, boxW-4)
	bodyH := fileViewerBodyHeight(h)
	avail := fileViewerVisibleCodeRows(h, m.fileViewerTruncated)
	totalLines := len(m.fileViewerLines)
	viewStart := max(0, min(m.fileViewerScroll, max(0, totalLines-avail)))
	viewEnd := min(totalLines, viewStart+avail)

	titleStyle := lipgloss.NewStyle().Foreground(accent).Bold(true)
	dimStyle := lipgloss.NewStyle().Foreground(pal.Comment)
	textStyle := lipgloss.NewStyle().Foreground(pal.Text)
	warnStyle := lipgloss.NewStyle().Foreground(pal.Yellow)
	errStyle := lipgloss.NewStyle().Foreground(pal.Red)
	lnStyle := lipgloss.NewStyle().Foreground(pal.Overlay0)
	barStyle := lipgloss.NewStyle().Foreground(pal.Surface1)

	title := hubclient.SanitizeTerminalText(firstNonEmpty(m.fileViewerRelPath, "File Viewer"))
	badge := ""
	if m.fileViewerLang != "" && !m.fileViewerBinary {
		badge = " [" + strings.ToUpper(m.fileViewerLang) + "]"
	}
	meta := formatTUIFileSize(m.fileViewerSize)
	if !m.fileViewerBinary && totalLines > 0 {
		if m.fileViewerLineStart > 0 {
			if m.fileViewerLineEnd > m.fileViewerLineStart {
				meta += fmt.Sprintf(" · jump L%d-%d", m.fileViewerLineStart, m.fileViewerLineEnd)
			} else {
				meta += fmt.Sprintf(" · jump L%d", m.fileViewerLineStart)
			}
		}
		meta += fmt.Sprintf(" · L%d-%d/%d", viewStart+1, viewEnd, totalLines)
	}
	if m.isRemoteHost() {
		meta += " · read-only"
	}
	header := titleStyle.Render(ansi.Truncate(title+badge, max(12, innerW-ansi.StringWidth(meta)-2), "…")) + "  " + dimStyle.Render(meta)

	var bodyLines []string
	switch {
	case m.fileViewerLoading:
		bodyLines = append(bodyLines, dimStyle.Render("Loading file…"))
		for i := 0; i < min(6, bodyH-1); i++ {
			bodyLines = append(bodyLines, renderBoneLineWithPalette(max(10, innerW-12-i*5), "", pal))
		}
	case m.fileViewerErr != "":
		safeErr := hubclient.SanitizeTerminalText(m.fileViewerErr)
		bodyLines = append(bodyLines, errStyle.Render(ansi.Truncate(safeErr, innerW, "…")))
	case m.fileViewerBinary:
		safeMime := hubclient.SanitizeTerminalText(m.fileViewerMime)
		bodyLines = append(bodyLines, textStyle.Render("Binary / media file — preview not available in terminal."))
		bodyLines = append(bodyLines, dimStyle.Render("MIME: "+safeMime+" · Size: "+formatTUIFileSize(m.fileViewerSize)))
		if !m.isRemoteHost() {
			bodyLines = append(bodyLines, dimStyle.Render("Press o to open with OS default app, or @ to mention in chat."))
		}
	default:
		if m.fileViewerTruncated && bodyH > 1 {
			bodyLines = append(bodyLines, warnStyle.Render("Showing first 1.0 MB of "+formatTUIFileSize(m.fileViewerSize)))
		}
		gutterW := len(fmt.Sprintf("%d", max(1, totalLines)))
		codeW := max(10, innerW-gutterW-3)
		hlEnd := m.fileViewerLineEnd
		if hlEnd < m.fileViewerLineStart {
			hlEnd = m.fileViewerLineStart
		}
		for i := viewStart; i < viewEnd; i++ {
			lineNo := i + 1
			isHL := m.fileViewerLineStart > 0 && lineNo >= m.fileViewerLineStart && lineNo <= hlEnd
			ln := lnStyle.Render(fmt.Sprintf("%*d", gutterW, lineNo)) + barStyle.Render(" │ ")
			if isHL {
				ln = titleStyle.Render(fmt.Sprintf("%*d", gutterW, lineNo)) + titleStyle.Render(" ▎ ")
			}
			var spans []syntaxSpan
			if i < len(m.fileViewerHighlighted) {
				spans = m.fileViewerHighlighted[i]
			} else {
				spans = []syntaxSpan{{Text: m.fileViewerLines[i], Kind: tokPlain}}
			}
			cleanSpans := make([]syntaxSpan, 0, len(spans))
			for _, sp := range spans {
				cleanText := hubclient.SanitizeTerminalText(sp.Text)
				if cleanText == "" {
					continue
				}
				cleanSpans = append(cleanSpans, syntaxSpan{Text: cleanText, Kind: sp.Kind})
			}
			expanded := expandTabsInSpans(cleanSpans)
			segs := wrapStyledSpans(expanded, codeW)
			clipped := len(segs) > 1
			renderSeg := segs[0]
			if clipped {
				renderSeg = wrapStyledSpans(expanded, max(1, codeW-1))[0]
			}
			var b strings.Builder
			b.WriteString(ln)
			for _, sp := range renderSeg {
				if sp.Text == "" {
					continue
				}
				fg := tokenColor(sp.Kind, pal)
				b.WriteString(lipgloss.NewStyle().Foreground(fg).Render(sp.Text))
			}
			if clipped {
				b.WriteString(dimStyle.Render("…"))
			}
			bodyLines = append(bodyLines, b.String())
		}
	}

	for len(bodyLines) < bodyH {
		bodyLines = append(bodyLines, "")
	}

	footerText := "↑↓/jk scroll · PgUp/PgDn · e edit ($EDITOR) · y copy · @ mention · o open OS · Esc back"
	if m.isRemoteHost() {
		footerText = "↑↓/jk scroll · PgUp/PgDn · y copy · @ mention · Esc back (remote read-only)"
	}
	footer := dimStyle.Render(ansi.Truncate(footerText, innerW, "…"))

	content := strings.Join(append([]string{header, barStyle.Render(strings.Repeat("─", innerW))}, append(bodyLines[:bodyH], barStyle.Render(strings.Repeat("─", innerW)), footer)...), "\n")
	style := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(pal.Surface1).
		Padding(0, 1).
		Width(boxW)
	if !pal.Transparent {
		style = style.Background(pal.Mantle)
	}
	return style.Render(content)
}
