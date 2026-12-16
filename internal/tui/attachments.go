package tui

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/hubclient"
)

const (
	maxAttachments           = 8
	maxImageAttachmentBytes  = 20 * 1024 * 1024
	maxFileAttachmentBytes   = 100 * 1024 * 1024
	clipboardAttachmentTTL   = 24 * time.Hour
	clipboardImagePrefPrefix = "clip-"
)

var (
	errNoClipboardBackend = errors.New("no local clipboard available (use /attach <path> over SSH)")
	errClipboardTooLarge  = fmt.Errorf("clipboard image exceeds %s limit", formatAttachmentSize(maxImageAttachmentBytes))
)

func detectImageMIME(head []byte) (mimeType, ext string, ok bool) {
	if len(head) == 0 {
		return "", "", false
	}
	mimeType = http.DetectContentType(head)
	switch mimeType {
	case "image/png":
		return mimeType, ".png", true
	case "image/jpeg":
		return mimeType, ".jpg", true
	case "image/gif":
		return mimeType, ".gif", true
	case "image/webp":
		return mimeType, ".webp", true
	default:
		return mimeType, "", false
	}
}

func formatAttachmentSize(size int64) string {
	switch {
	case size >= 1024*1024:
		return fmt.Sprintf("%.1f MB", float64(size)/(1024*1024))
	case size >= 1024:
		return fmt.Sprintf("%d KB", (size+512)/1024)
	case size > 0:
		return fmt.Sprintf("%d B", size)
	default:
		return ""
	}
}

// attachmentDisplayLabel formats compact human-readable labels ("Image #1" /
// "File #1: basename") using 1-based per-kind indices across the list.
func attachmentDisplayLabel(atts []AttachmentItem, idx int) string {
	if idx < 0 || idx >= len(atts) {
		return ""
	}
	if atts[idx].Kind == "image" {
		n := 0
		for i := 0; i <= idx; i++ {
			if atts[i].Kind == "image" {
				n++
			}
		}
		return fmt.Sprintf("Image #%d", n)
	}
	n := 0
	for i := 0; i <= idx; i++ {
		if atts[i].Kind != "image" {
			n++
		}
	}
	name := strings.TrimSpace(hubclient.SanitizeTerminalText(atts[idx].Name))
	if name == "" {
		name = filepath.Base(atts[idx].Path)
	}
	r := []rune(name)
	if len(r) > 28 {
		name = string(r[:27]) + "…"
	}
	return fmt.Sprintf("File #%d: %s", n, name)
}

func inspectAttachmentPath(rawPath, workspace string, imagesOnly bool) (AttachmentItem, error) {
	candidates := candidateAttachmentPaths(rawPath, workspace, imagesOnly)
	if len(candidates) == 0 {
		return AttachmentItem{}, errors.New("invalid attachment path")
	}

	var resolved string
	var f *os.File
	var info os.FileInfo
	var openErr error
	for _, cand := range candidates {
		if len(cand) > 32768 || strings.ContainsAny(cand, "\r\n\x00") {
			continue
		}
		if !filepath.IsAbs(cand) {
			if imagesOnly {
				continue
			}
			base := strings.TrimSpace(workspace)
			if base == "" {
				base, _ = os.Getwd()
			}
			if base != "" {
				cand = filepath.Join(base, cand)
			}
		}
		cand = filepath.Clean(cand)
		if !filepath.IsAbs(cand) {
			continue
		}
		opened, oerr := hoststate.OpenRegularNoFollow(cand)
		if oerr == nil {
			st, serr := opened.Stat()
			if serr == nil && st.Mode().IsRegular() {
				resolved = cand
				f = opened
				info = st
				openErr = nil
				break
			}
			_ = opened.Close()
			if serr != nil {
				openErr = serr
			} else {
				openErr = errors.New("attachment must be a regular file")
			}
			continue
		}
		openErr = oerr
	}
	if f == nil {
		if openErr != nil {
			return AttachmentItem{}, fmt.Errorf("attachment unavailable: %w", openErr)
		}
		return AttachmentItem{}, errors.New("attachment path must point to an existing file")
	}
	var head [512]byte
	n, rerr := io.ReadFull(f, head[:])
	_ = f.Close()
	if rerr != nil && !errors.Is(rerr, io.EOF) && !errors.Is(rerr, io.ErrUnexpectedEOF) {
		return AttachmentItem{}, fmt.Errorf("attachment unreadable: %w", rerr)
	}

	_, _, isImg := detectImageMIME(head[:n])
	if imagesOnly && !isImg {
		return AttachmentItem{}, errors.New("select PNG, JPEG, GIF or WebP images")
	}

	kind := "file"
	limit := int64(maxFileAttachmentBytes)
	if isImg {
		kind = "image"
		limit = maxImageAttachmentBytes
	}
	if info.Size() > limit {
		return AttachmentItem{}, fmt.Errorf("%s exceeds size limit (%s)", filepath.Base(resolved), formatAttachmentSize(limit))
	}

	return AttachmentItem{
		Path: resolved,
		Kind: kind,
		Name: filepath.Base(resolved),
		Size: info.Size(),
	}, nil
}

func candidateAttachmentPaths(raw, workspace string, imagesOnly bool) []string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	s = stripMatchingQuotes(s)
	if s == "" {
		return nil
	}
	if strings.HasPrefix(strings.ToLower(s), "file://") {
		p, ok := parseFileURI(s)
		if !ok {
			return nil
		}
		return []string{p}
	}
	if s == "~" || strings.HasPrefix(s, "~/") || (runtime.GOOS == "windows" && strings.HasPrefix(s, `~\`)) {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if s == "~" {
				s = home
			} else {
				s = filepath.Join(home, s[2:])
			}
		}
	}
	out := []string{s}
	if runtime.GOOS != "windows" && strings.ContainsRune(s, '\\') {
		unescaped := unescapeShellSpaces(s)
		if unescaped != s {
			out = append(out, unescaped)
		}
	}
	_ = workspace
	_ = imagesOnly
	return out
}

func stripMatchingQuotes(s string) string {
	if len(s) >= 2 {
		if (s[0] == '\'' && s[len(s)-1] == '\'') || (s[0] == '"' && s[len(s)-1] == '"') {
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}

func parseFileURI(raw string) (string, bool) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !strings.EqualFold(u.Scheme, "file") {
		return "", false
	}
	if u.Host != "" && !strings.EqualFold(u.Host, "localhost") {
		return "", false
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) > 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	p = filepath.FromSlash(p)
	if p == "" {
		return "", false
	}
	return p, true
}

func unescapeShellSpaces(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			b.WriteByte(ch)
			escaped = false
			continue
		}
		if ch == '\\' {
			escaped = true
			continue
		}
		b.WriteByte(ch)
	}
	if escaped {
		b.WriteByte('\\')
	}
	return b.String()
}

// parsePastedImagePaths parses pasted text (shell-quoted paths or file:// URI lists)
// and returns image attachments ONLY if every token resolves to an existing regular image.
func parsePastedImagePaths(pasted, workspace string) ([]AttachmentItem, bool) {
	trimmed := strings.TrimSpace(pasted)
	if trimmed == "" || strings.ContainsRune(trimmed, '\x00') {
		return nil, false
	}

	// Single unquoted path containing spaces (e.g. Explorer copy or Finder filename)
	// resolves cleanly as an exact file before falling back to token splitting.
	if att, err := inspectAttachmentPath(trimmed, workspace, true); err == nil {
		return []AttachmentItem{att}, true
	}

	tokens := tokenizePastedPaths(trimmed)
	if len(tokens) == 0 || len(tokens) > maxAttachments {
		return nil, false
	}

	items := make([]AttachmentItem, 0, len(tokens))
	seen := make(map[string]bool, len(tokens))
	for _, tok := range tokens {
		att, err := inspectAttachmentPath(tok, workspace, true)
		if err != nil {
			return nil, false
		}
		if !seen[att.Path] {
			seen[att.Path] = true
			items = append(items, att)
		}
	}
	return items, len(items) > 0
}

func tokenizePastedPaths(s string) []string {
	normalized := strings.ReplaceAll(s, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	if strings.ContainsRune(normalized, '\n') {
		rawLines := strings.Split(normalized, "\n")
		var out []string
		hasFileURI := false
		for _, line := range rawLines {
			t := strings.TrimSpace(line)
			if strings.HasPrefix(strings.ToLower(t), "file://") {
				hasFileURI = true
				break
			}
		}
		for _, line := range rawLines {
			t := strings.TrimSpace(line)
			if t == "" || (hasFileURI && strings.HasPrefix(t, "#")) {
				continue
			}
			out = append(out, t)
		}
		return out
	}

	var tokens []string
	var cur strings.Builder
	var quote rune
	escaped := false
	hasToken := false
	flush := func() {
		if hasToken {
			tokens = append(tokens, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	for _, r := range normalized {
		if escaped {
			cur.WriteRune(r)
			escaped = false
			hasToken = true
			continue
		}
		if r == '\\' && quote != '\'' && runtime.GOOS != "windows" {
			escaped = true
			hasToken = true
			continue
		}
		if quote != 0 {
			if r == quote {
				quote = 0
			} else {
				cur.WriteRune(r)
				hasToken = true
			}
			continue
		}
		if r == '\'' || r == '"' {
			quote = r
			hasToken = true
			continue
		}
		if unicode.IsSpace(r) {
			flush()
			continue
		}
		cur.WriteRune(r)
		hasToken = true
	}
	if escaped {
		cur.WriteRune('\\')
	}
	flush()
	if quote != 0 {
		return nil
	}
	return tokens
}

func clipboardAttachDir(stateDir string) string {
	if strings.TrimSpace(stateDir) != "" {
		return filepath.Join(strings.TrimSpace(stateDir), "clipboard-attachments")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("modex-clipboard-%d", os.Getuid()))
}

func saveClipboardImage(stateDir string, data []byte) (AttachmentItem, error) {
	if len(data) == 0 {
		return AttachmentItem{}, errors.New("clipboard contains no image data")
	}
	if len(data) > maxImageAttachmentBytes {
		return AttachmentItem{}, errClipboardTooLarge
	}
	headLen := len(data)
	if headLen > 512 {
		headLen = 512
	}
	_, ext, ok := detectImageMIME(data[:headLen])
	if !ok {
		return AttachmentItem{}, errors.New("clipboard content is not a supported image (PNG, JPEG, GIF, WebP)")
	}

	dir := clipboardAttachDir(stateDir)
	if err := hoststate.EnsurePrivateDir(dir); err != nil {
		return AttachmentItem{}, fmt.Errorf("create clipboard attachment dir: %w", err)
	}
	pruneExpiredClipboardAttachments(dir, time.Now().Add(-clipboardAttachmentTTL))

	var rb [4]byte
	if _, err := rand.Read(rb[:]); err != nil {
		return AttachmentItem{}, err
	}
	name := fmt.Sprintf("%s%d-%s%s", clipboardImagePrefPrefix, time.Now().UnixNano(), hex.EncodeToString(rb[:]), ext)
	finalPath := filepath.Join(dir, name)
	tmpPath := finalPath + ".tmp"

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return AttachmentItem{}, err
	}
	if _, werr := f.Write(data); werr != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return AttachmentItem{}, werr
	}
	if cerr := f.Close(); cerr != nil {
		_ = os.Remove(tmpPath)
		return AttachmentItem{}, cerr
	}
	if rerr := os.Rename(tmpPath, finalPath); rerr != nil {
		_ = os.Remove(tmpPath)
		return AttachmentItem{}, rerr
	}

	return AttachmentItem{
		Path: finalPath,
		Kind: "image",
		Name: name,
		Size: int64(len(data)),
	}, nil
}

func pruneExpiredClipboardAttachments(dir string, cutoff time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasPrefix(entry.Name(), clipboardImagePrefPrefix) {
			continue
		}
		info, err := entry.Info()
		if err == nil && info.Mode().IsRegular() && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}

type limitedWriter struct {
	buf        bytes.Buffer
	limit      int
	overflowed bool
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if l.buf.Len()+len(p) > l.limit {
		l.overflowed = true
		return 0, errClipboardTooLarge
	}
	return l.buf.Write(p)
}

type silentCapWriter struct {
	buf   bytes.Buffer
	limit int
}

func (s *silentCapWriter) Write(p []byte) (int, error) {
	if remain := s.limit - s.buf.Len(); remain > 0 {
		take := len(p)
		if take > remain {
			take = remain
		}
		_, _ = s.buf.Write(p[:take])
	}
	return len(p), nil
}

func runCappedClipboardCmd(ctx context.Context, timeout time.Duration, extraEnv []string, name string, args ...string) ([]byte, error) {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, name, args...)
	if len(extraEnv) > 0 {
		cmd.Env = append(os.Environ(), extraEnv...)
	}
	var lw limitedWriter
	lw.limit = maxImageAttachmentBytes
	var errBuf silentCapWriter
	errBuf.limit = 4096
	cmd.Stdout = &lw
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		if lw.overflowed || errors.Is(err, errClipboardTooLarge) {
			return nil, errClipboardTooLarge
		}
		msg := strings.TrimSpace(errBuf.buf.String())
		if msg != "" {
			return nil, fmt.Errorf("%s: %s", name, msg)
		}
		return nil, err
	}
	if lw.overflowed {
		return nil, errClipboardTooLarge
	}
	return lw.buf.Bytes(), nil
}

func pickImageTargetMIME(targetsRaw string) string {
	order := []string{"image/png", "image/jpeg", "image/webp", "image/gif"}
	avail := make(map[string]bool)
	for _, line := range strings.Split(targetsRaw, "\n") {
		t := strings.ToLower(strings.TrimSpace(line))
		if t != "" {
			avail[t] = true
		}
	}
	for _, want := range order {
		if avail[want] {
			return want
		}
	}
	return ""
}

func hasMIME(targetsRaw, want string) bool {
	want = strings.ToLower(want)
	for _, line := range strings.Split(targetsRaw, "\n") {
		if strings.ToLower(strings.TrimSpace(line)) == want {
			return true
		}
	}
	return false
}

func readSystemClipboard(ctx context.Context, stateDir, workspace string) ([]AttachmentItem, string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	switch runtime.GOOS {
	case "darwin":
		return readDarwinClipboard(ctx, stateDir, workspace)
	case "windows":
		return readWindowsClipboard(ctx, stateDir, workspace)
	default:
		return readLinuxClipboard(ctx, stateDir, workspace)
	}
}

func readLinuxClipboard(ctx context.Context, stateDir, workspace string) ([]AttachmentItem, string, error) {
	triedBackend := false
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		if wlPaste, err := exec.LookPath("wl-paste"); err == nil {
			triedBackend = true
			if items, text, cerr := readLinuxTargetsClipboard(ctx, stateDir, workspace, wlPaste,
				[]string{"--list-types"},
				func(mime string) []string { return []string{"--no-newline", "--type", mime} },
				[]string{"--no-newline"},
			); cerr != nil {
				if errors.Is(cerr, errClipboardTooLarge) || os.Getenv("DISPLAY") == "" {
					return nil, "", cerr
				}
			} else if len(items) > 0 || text != "" {
				return items, text, nil
			}
		}
	}
	if os.Getenv("DISPLAY") != "" {
		if xclip, err := exec.LookPath("xclip"); err == nil {
			triedBackend = true
			return readLinuxTargetsClipboard(ctx, stateDir, workspace, xclip,
				[]string{"-selection", "clipboard", "-t", "TARGETS", "-o"},
				func(mime string) []string { return []string{"-selection", "clipboard", "-t", mime, "-o"} },
				[]string{"-selection", "clipboard", "-o"},
			)
		}
	}
	if !triedBackend {
		return nil, "", errNoClipboardBackend
	}
	return nil, "", errors.New("clipboard is empty")
}

func readLinuxTargetsClipboard(
	ctx context.Context,
	stateDir, workspace, bin string,
	targetsArgs []string,
	typedArgs func(mime string) []string,
	plainArgs []string,
) ([]AttachmentItem, string, error) {
	rawTargets, err := runCappedClipboardCmd(ctx, 2*time.Second, nil, bin, targetsArgs...)
	if err == nil {
		targets := string(rawTargets)
		if imgMIME := pickImageTargetMIME(targets); imgMIME != "" {
			imgData, ierr := runCappedClipboardCmd(ctx, 5*time.Second, nil, bin, typedArgs(imgMIME)...)
			if ierr != nil {
				return nil, "", ierr
			}
			att, serr := saveClipboardImage(stateDir, imgData)
			if serr != nil {
				return nil, "", serr
			}
			return []AttachmentItem{att}, "", nil
		}
		if hasMIME(targets, "text/uri-list") {
			uriRaw, uerr := runCappedClipboardCmd(ctx, 2*time.Second, nil, bin, typedArgs("text/uri-list")...)
			if uerr == nil {
				if items, ok := parsePastedImagePaths(string(uriRaw), workspace); ok {
					return items, "", nil
				}
			}
		}
	}
	textRaw, terr := runCappedClipboardCmd(ctx, 2*time.Second, nil, bin, plainArgs...)
	if terr != nil {
		return nil, "", errors.New("clipboard is empty or unavailable")
	}
	text := string(textRaw)
	if items, ok := parsePastedImagePaths(text, workspace); ok {
		return items, "", nil
	}
	return nil, text, nil
}

func readDarwinClipboard(ctx context.Context, stateDir, workspace string) ([]AttachmentItem, string, error) {
	if pngpaste, err := exec.LookPath("pngpaste"); err == nil {
		data, perr := runCappedClipboardCmd(ctx, 3*time.Second, nil, pngpaste, "-")
		if errors.Is(perr, errClipboardTooLarge) {
			return nil, "", perr
		}
		if perr == nil && len(data) > 0 {
			att, serr := saveClipboardImage(stateDir, data)
			if serr == nil {
				return []AttachmentItem{att}, "", nil
			}
			if errors.Is(serr, errClipboardTooLarge) {
				return nil, "", serr
			}
		}
	}
	if osascript, err := exec.LookPath("osascript"); err == nil {
		tmpFile, terr := os.CreateTemp("", "modex-darwin-clip-*.png")
		if terr == nil {
			tmpPath := tmpFile.Name()
			_ = tmpFile.Chmod(0o600)
			_ = tmpFile.Close()
			defer func() { _ = os.Remove(tmpPath) }()
			script := `on run argv
set outPath to POSIX file (item 1 of argv)
set imgData to the clipboard as «class PNGf»
set fp to open for access outPath with write permission
set eof of fp to 0
write imgData to fp
close access fp
end run`
			if _, oerr := runCappedClipboardCmd(ctx, 4*time.Second, nil, osascript, "-e", script, tmpPath); oerr == nil {
				data, rerr := readFileCapped(tmpPath, maxImageAttachmentBytes)
				if errors.Is(rerr, errClipboardTooLarge) {
					return nil, "", rerr
				}
				if rerr == nil && len(data) > 0 {
					att, serr := saveClipboardImage(stateDir, data)
					if serr != nil {
						return nil, "", serr
					}
					return []AttachmentItem{att}, "", nil
				}
			}
		}
	}
	if pbpaste, err := exec.LookPath("pbpaste"); err == nil {
		raw, perr := runCappedClipboardCmd(ctx, 2*time.Second, nil, pbpaste)
		if perr != nil {
			return nil, "", perr
		}
		text := string(raw)
		if items, ok := parsePastedImagePaths(text, workspace); ok {
			return items, "", nil
		}
		return nil, text, nil
	}
	return nil, "", errNoClipboardBackend
}

func readWindowsClipboard(ctx context.Context, stateDir, workspace string) ([]AttachmentItem, string, error) {
	ps, err := exec.LookPath("powershell")
	if err != nil {
		ps, err = exec.LookPath("powershell.exe")
	}
	if err != nil {
		return nil, "", errNoClipboardBackend
	}
	tmpFile, terr := os.CreateTemp("", "modex-win-clip-*.png")
	if terr != nil {
		return nil, "", terr
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer func() { _ = os.Remove(tmpPath) }()

	psScript := `Add-Type -AssemblyName System.Windows.Forms,System.Drawing
if ([Windows.Forms.Clipboard]::ContainsImage()) {
  $img = [Windows.Forms.Clipboard]::GetImage()
  $img.Save($env:MODEX_CLIP_OUT, [System.Drawing.Imaging.ImageFormat]::Png)
  Write-Output "__MODEX_IMG__"
} elseif ([Windows.Forms.Clipboard]::ContainsFileDropList()) {
  $files = [Windows.Forms.Clipboard]::GetFileDropList()
  foreach ($f in $files) { Write-Output $f }
} else {
  [Console]::Out.Write([Windows.Forms.Clipboard]::GetText())
}`
	out, perr := runCappedClipboardCmd(ctx, 4*time.Second, []string{"MODEX_CLIP_OUT=" + tmpPath}, ps, "-NoProfile", "-NonInteractive", "-STA", "-Command", psScript)
	if perr != nil {
		return nil, "", perr
	}
	if strings.TrimSpace(string(out)) == "__MODEX_IMG__" {
		if st, serr := os.Stat(tmpPath); serr == nil && st.Size() > 0 {
			data, rerr := readFileCapped(tmpPath, maxImageAttachmentBytes)
			if rerr != nil {
				return nil, "", rerr
			}
			att, serr := saveClipboardImage(stateDir, data)
			if serr != nil {
				return nil, "", serr
			}
			return []AttachmentItem{att}, "", nil
		}
	}
	text := string(out)
	if items, ok := parsePastedImagePaths(text, workspace); ok {
		return items, "", nil
	}
	return nil, text, nil
}

func readFileCapped(path string, maxBytes int64) ([]byte, error) {
	f, err := hoststate.OpenRegularNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errClipboardTooLarge
	}
	return data, nil
}
