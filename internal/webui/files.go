package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/editor"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/remotehub"
)

const (
	maxCodePreviewBytes        = 1 * 1024 * 1024
	maxImagePreviewBytes       = 20 * 1024 * 1024
	maxLocalVideoStreamBytes   = 256 * 1024 * 1024
	maxRemoteVideoPreviewBytes = 50 * 1024 * 1024
	mediaTicketTTL             = 5 * time.Minute
	maxActiveMediaTickets      = 64
	textSniffBytes             = 8192
)

type mediaTicket struct {
	source      string
	allowedRoot string
	workspace   string
	path        string
	hostGen     uint64
	mime        string
	kind        string
	size        int64
	expiresAt   time.Time
}

type cachedRemoteMedia struct {
	ticketID string
	hostGen  uint64
	data     []byte
}

type filePreviewResponse struct {
	Source         string `json:"source"`
	Kind           string `json:"kind"`
	Name           string `json:"name"`
	Path           string `json:"path"`
	RelativePath   string `json:"relative_path,omitempty"`
	Size           int64  `json:"size"`
	MIME           string `json:"mime"`
	Language       string `json:"language,omitempty"`
	Content        string `json:"content,omitempty"`
	Truncated      bool   `json:"truncated,omitempty"`
	MaxBytes       int64  `json:"max_bytes,omitempty"`
	SVGPreviewable bool   `json:"svg_previewable,omitempty"`
}

func (s *Server) clearMediaTickets() {
	s.mediaTicketMu.Lock()
	clear(s.mediaTickets)
	s.remoteMediaCache = nil
	s.mediaTicketMu.Unlock()
}

func (s *Server) getCachedRemoteMedia(ticketID string, hostGen uint64) ([]byte, bool) {
	s.mediaTicketMu.Lock()
	defer s.mediaTicketMu.Unlock()
	if s.remoteMediaCache == nil || s.remoteMediaCache.ticketID != ticketID || s.remoteMediaCache.hostGen != hostGen {
		return nil, false
	}
	return s.remoteMediaCache.data, true
}

func (s *Server) setCachedRemoteMedia(ticketID string, hostGen uint64, data []byte) {
	if int64(len(data)) > maxRemoteVideoPreviewBytes {
		return
	}
	s.mediaTicketMu.Lock()
	if _, ok := s.mediaTickets[ticketID]; ok {
		s.remoteMediaCache = &cachedRemoteMedia{ticketID: ticketID, hostGen: hostGen, data: data}
	}
	s.mediaTicketMu.Unlock()
}

func (s *Server) storeMediaTicket(t mediaTicket) (string, error) {
	id, err := randomHexToken(16)
	if err != nil {
		return "", err
	}
	now := time.Now()
	s.mediaTicketMu.Lock()
	defer s.mediaTicketMu.Unlock()
	if s.mediaTickets == nil {
		s.mediaTickets = make(map[string]mediaTicket)
	}
	for k, v := range s.mediaTickets {
		if now.After(v.expiresAt) {
			delete(s.mediaTickets, k)
			if s.remoteMediaCache != nil && s.remoteMediaCache.ticketID == k {
				s.remoteMediaCache = nil
			}
		}
	}
	if len(s.mediaTickets) >= maxActiveMediaTickets {
		var oldestKey string
		var oldestExp time.Time
		for k, v := range s.mediaTickets {
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(s.mediaTickets, oldestKey)
			if s.remoteMediaCache != nil && s.remoteMediaCache.ticketID == oldestKey {
				s.remoteMediaCache = nil
			}
		}
	}
	s.mediaTickets[id] = t
	return id, nil
}

func (s *Server) lookupMediaTicket(id string) (mediaTicket, bool) {
	now := time.Now()
	s.mediaTicketMu.Lock()
	defer s.mediaTicketMu.Unlock()
	t, ok := s.mediaTickets[id]
	if !ok {
		return mediaTicket{}, false
	}
	if now.After(t.expiresAt) {
		delete(s.mediaTickets, id)
		if s.remoteMediaCache != nil && s.remoteMediaCache.ticketID == id {
			s.remoteMediaCache = nil
		}
		return mediaTicket{}, false
	}
	return t, true
}

func detectMediaMIME(head []byte, filename string) (string, string) {
	ext := strings.ToLower(filepath.Ext(strings.ReplaceAll(filename, `\`, `/`)))
	if len(head) >= 12 && string(head[4:8]) == "ftyp" {
		brand := string(head[8:12])
		switch brand {
		case "avif", "avis", "mif1":
			return "image/avif", "image"
		case "qt  ":
			return "video/quicktime", "video"
		case "isom", "iso2", "mp41", "mp42", "avc1", "M4V ", "M4VP", "mp71", "f4v ":
			return "video/mp4", "video"
		}
		if ext == ".mov" {
			return "video/quicktime", "video"
		}
		if ext == ".mp4" || ext == ".m4v" {
			return "video/mp4", "video"
		}
	}
	if len(head) >= 4 && head[0] == 0x1a && head[1] == 0x45 && head[2] == 0xdf && head[3] == 0xa3 {
		if ext == ".webm" || ext == ".mkv" || bytes.Contains(head, []byte("webm")) {
			return "video/webm", "video"
		}
	}
	if len(head) >= 4 && string(head[:4]) == "OggS" && (ext == ".ogv" || ext == ".ogg") {
		return "video/ogg", "video"
	}
	if len(head) >= 2 && head[0] == 'B' && head[1] == 'M' && ext == ".bmp" {
		return "image/bmp", "image"
	}

	detected := http.DetectContentType(head)
	mediaType, _, err := mime.ParseMediaType(detected)
	if err != nil {
		mediaType = detected
	}
	switch mediaType {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return mediaType, "image"
	case "video/mp4", "video/webm", "video/ogg", "video/quicktime":
		return mediaType, "video"
	}

	if ext == ".svg" && looksLikeSVG(head) {
		return "image/svg+xml", "image"
	}

	if len(head) == 0 || looksLikeUTF8Text(head) {
		return "text/plain; charset=utf-8", "code"
	}
	return "application/octet-stream", "binary"
}

func looksLikeSVG(head []byte) bool {
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")))
	lower := bytes.ToLower(trimmed)
	if bytes.HasPrefix(lower, []byte("<svg")) {
		return true
	}
	if bytes.HasPrefix(lower, []byte("<?xml")) || bytes.HasPrefix(lower, []byte("<!doctype svg")) || bytes.HasPrefix(lower, []byte("<!--")) {
		return bytes.Contains(lower, []byte("<svg"))
	}
	return false
}

func looksLikeUTF8Text(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	sample := data
	if len(sample) > textSniffBytes {
		sample = sample[:textSniffBytes]
	}
	if bytes.IndexByte(sample, 0) >= 0 {
		return false
	}
	if len(sample) == textSniffBytes {
		for i := 0; i < 3 && len(sample) > 0 && !utf8.Valid(sample); i++ {
			sample = sample[:len(sample)-1]
		}
	}
	return utf8.Valid(sample)
}

func detectCodeLanguage(filename string) string {
	norm := strings.ReplaceAll(filename, `\`, `/`)
	base := strings.ToLower(path.Base(norm))
	switch base {
	case "dockerfile":
		return "dockerfile"
	case "makefile", "gnumakefile":
		return "makefile"
	case "cmakelists.txt":
		return "cmake"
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
	switch ext {
	case "sh", "bash", "zsh", "fish", "env":
		return "bash"
	case "ps1", "psm1":
		return "powershell"
	case "ts", "mts", "cts":
		return "typescript"
	case "tsx":
		return "tsx"
	case "js", "mjs", "cjs":
		return "javascript"
	case "jsx":
		return "jsx"
	case "py", "pyi":
		return "python"
	case "go":
		return "go"
	case "rs":
		return "rust"
	case "kt", "kts", "gradle":
		return "kotlin"
	case "java":
		return "java"
	case "c", "h":
		return "c"
	case "cc", "cpp", "cxx", "hpp", "hh", "hxx":
		return "cpp"
	case "cs":
		return "csharp"
	case "swift":
		return "swift"
	case "rb":
		return "ruby"
	case "php":
		return "php"
	case "sql":
		return "sql"
	case "json", "jsonc", "json5", "jsonl":
		return "json"
	case "yaml", "yml":
		return "yaml"
	case "toml":
		return "toml"
	case "ini", "conf", "cfg", "properties":
		return "ini"
	case "html", "htm", "xhtml":
		return "html"
	case "xml", "svg":
		return "xml"
	case "css", "scss", "sass", "less":
		return "css"
	case "md", "markdown":
		return "markdown"
	case "diff", "patch":
		return "diff"
	case "cmake":
		return "cmake"
	default:
		return "text"
	}
}

func isRootPath(p string) bool {
	c := path.Clean(strings.ReplaceAll(strings.TrimSpace(p), `\`, `/`))
	trimmed := strings.TrimPrefix(c, "/")
	return c == "" || c == "." || c == "/" ||
		(len(trimmed) == 2 && trimmed[1] == ':') ||
		(len(trimmed) == 3 && trimmed[1] == ':' && trimmed[2] == '/')
}

func isRemotePathAbs(p string) bool {
	n := strings.ReplaceAll(strings.TrimSpace(p), `\`, `/`)
	return strings.HasPrefix(n, "/") || (len(n) >= 3 && n[1] == ':' && n[2] == '/')
}

func isRemotePathEqualOrWithin(root, candidate string) bool {
	r := strings.TrimRight(path.Clean(strings.ReplaceAll(strings.TrimSpace(root), `\`, `/`)), "/")
	c := strings.TrimRight(path.Clean(strings.ReplaceAll(strings.TrimSpace(candidate), `\`, `/`)), "/")
	if r == "" || c == "" || isRootPath(r) {
		return false
	}
	caseFold := (len(r) >= 2 && r[1] == ':') || (len(c) >= 2 && c[1] == ':')
	if caseFold {
		rl, cl := strings.ToLower(r), strings.ToLower(c)
		return cl == rl || strings.HasPrefix(cl, rl+"/")
	}
	return c == r || strings.HasPrefix(c, r+"/")
}

func trimRemoteRelative(canonPath, wsRoot string) string {
	c := strings.ReplaceAll(canonPath, `\`, `/`)
	r := strings.TrimRight(strings.ReplaceAll(wsRoot, `\`, `/`), "/")
	prefix := r + "/"
	if len(c) >= len(prefix) && ((len(r) >= 2 && r[1] == ':' && strings.EqualFold(c[:len(prefix)], prefix)) || c[:len(prefix)] == prefix) {
		return c[len(prefix):]
	}
	return c
}

func (s *Server) collectAllowedWorkspaces(ctx context.Context, hc HubConn, isRemote bool) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(raw string) {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.ContainsAny(trimmed, "\r\n\x00") || isRootPath(trimmed) {
			return
		}
		if !isRemote {
			if !filepath.IsAbs(trimmed) {
				return
			}
			if canon, err := filepath.EvalSymlinks(trimmed); err == nil && !isRootPath(canon) {
				trimmed = canon
			} else {
				trimmed = filepath.Clean(trimmed)
			}
		} else {
			if !isRemotePathAbs(trimmed) {
				return
			}
			trimmed = strings.TrimRight(path.Clean(strings.ReplaceAll(trimmed, `\`, `/`)), "/")
		}
		if _, ok := seen[trimmed]; !ok {
			seen[trimmed] = struct{}{}
			out = append(out, trimmed)
		}
	}

	if !isRemote && s.workspace != "" {
		add(s.workspace)
	}
	if hc == nil {
		return out
	}

	rpcCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	if rawProj, err := hc.Call(rpcCtx, "projects/list", map[string]any{"limit": 100}); err == nil {
		var obj struct {
			Projects []struct {
				Root  string   `json:"root"`
				Roots []string `json:"roots"`
			} `json:"projects"`
		}
		if json.Unmarshal(rawProj, &obj) == nil {
			for _, p := range obj.Projects {
				add(p.Root)
				for _, r := range p.Roots {
					add(r)
				}
			}
		}
	}

	if rawOrch, err := hc.Call(rpcCtx, "orchestrator/run/list", map[string]any{}); err == nil {
		var obj struct {
			Runs []struct {
				Workspace    string `json:"workspace"`
				WorktreePath string `json:"worktree_path"`
			} `json:"runs"`
		}
		if json.Unmarshal(rawOrch, &obj) == nil {
			for _, run := range obj.Runs {
				add(run.Workspace)
				add(run.WorktreePath)
			}
		}
	}

	for _, rt := range hc.Ready().Runtimes {
		if strings.TrimSpace(rt) == "" {
			continue
		}
		rawThreads, err := hc.Call(rpcCtx, "threads/list", map[string]any{
			"agent":          rt,
			"all_workspaces": true,
			"limit":          100,
		})
		if err != nil {
			continue
		}
		var obj struct {
			Threads []struct {
				Workspace string `json:"workspace"`
				Cwd       string `json:"cwd"`
			} `json:"threads"`
		}
		if json.Unmarshal(rawThreads, &obj) == nil {
			for _, th := range obj.Threads {
				add(th.Workspace)
				add(th.Cwd)
			}
		}
	}
	return out
}

func (s *Server) validateAllowedWorkspace(ctx context.Context, hc HubConn, rawWorkspace string, isRemote bool) (ws string, allowedRoot string, err error) {
	ws = strings.TrimSpace(rawWorkspace)
	if ws == "" || strings.ContainsAny(ws, "\r\n\x00") || isRootPath(ws) {
		return "", "", remotehub.ErrForbiddenPath
	}
	if !isRemote {
		if !filepath.IsAbs(ws) {
			return "", "", remotehub.ErrForbiddenPath
		}
		canon, evalErr := filepath.EvalSymlinks(ws)
		if evalErr != nil || isRootPath(canon) {
			return "", "", remotehub.ErrForbiddenPath
		}
		ws = canon
	} else {
		if !isRemotePathAbs(ws) {
			return "", "", remotehub.ErrForbiddenPath
		}
		ws = strings.TrimRight(path.Clean(strings.ReplaceAll(ws, `\`, `/`)), "/")
	}

	allowed := s.collectAllowedWorkspaces(ctx, hc, isRemote)
	for _, root := range allowed {
		if !isRemote {
			if ws == root || isPathWithinDir(root, ws) {
				return ws, root, nil
			}
		} else {
			if isRemotePathEqualOrWithin(root, ws) {
				return ws, root, nil
			}
		}
	}
	return "", "", remotehub.ErrForbiddenPath
}

func resolveLocalWorkspaceFile(wsRoot, reqPath string) (cleanPath string, relPath string, f *os.File, info os.FileInfo, err error) {
	if strings.TrimSpace(reqPath) == "" || strings.ContainsAny(reqPath, "\r\n\x00") {
		return "", "", nil, nil, remotehub.ErrForbiddenPath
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
	if !isPathWithinDir(wsRoot, resolved) {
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
	rel, err := filepath.Rel(wsRoot, resolved)
	if err != nil {
		rel = filepath.Base(resolved)
	}
	return resolved, filepath.ToSlash(rel), fh, fi, nil
}

func buildPreviewResponse(source, reqPath, relPath string, size int64, data []byte, truncated bool) filePreviewResponse {
	head := data
	if len(head) > textSniffBytes {
		head = head[:textSniffBytes]
	}
	detectedMIME, kind := detectMediaMIME(head, reqPath)
	name := path.Base(strings.ReplaceAll(reqPath, `\`, `/`))
	resp := filePreviewResponse{
		Source:       source,
		Kind:         kind,
		Name:         name,
		Path:         reqPath,
		RelativePath: relPath,
		Size:         size,
		MIME:         detectedMIME,
	}
	if detectedMIME == "image/svg+xml" {
		resp.Kind = "code"
		resp.Language = "xml"
		resp.SVGPreviewable = true
		resp.Content = truncateInvalidTrailingUTF8(data)
		resp.Truncated = truncated
		resp.MaxBytes = maxCodePreviewBytes
		return resp
	}
	if kind == "code" {
		resp.Language = detectCodeLanguage(name)
		resp.Content = truncateInvalidTrailingUTF8(data)
		resp.Truncated = truncated
		resp.MaxBytes = maxCodePreviewBytes
	}
	return resp
}

func truncateInvalidTrailingUTF8(data []byte) string {
	s := data
	for i := 0; i < 3 && len(s) > 0 && !utf8.Valid(s); i++ {
		s = s[:len(s)-1]
	}
	return string(s)
}

func (s *Server) handleWorkspaceFile(w http.ResponseWriter, r *http.Request) {
	rawWS := strings.TrimSpace(r.URL.Query().Get("workspace"))
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if rawWS == "" || reqPath == "" {
		http.Error(w, "missing workspace or path parameter", http.StatusBadRequest)
		return
	}

	_, activeHostID, hc := s.hubSnapshot()
	isRemote := activeHostID != "" && activeHostID != remotehub.LocalProfileID
	wsRoot, allowedRoot, err := s.validateAllowedWorkspace(r.Context(), hc, rawWS, isRemote)
	if err != nil {
		http.Error(w, "forbidden workspace", http.StatusForbidden)
		return
	}

	if isRemote {
		rc, ok := hc.(RemoteConn)
		if hc == nil || !ok {
			http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
			return
		}
		data, canonPath, size, truncated, rErr := rc.ReadWorkspaceFile(r.Context(), allowedRoot, wsRoot, reqPath, maxCodePreviewBytes, true)
		if rErr != nil {
			if errors.Is(rErr, remotehub.ErrForbiddenPath) {
				http.Error(w, "forbidden file path", http.StatusForbidden)
				return
			}
			http.Error(w, "file not found", http.StatusNotFound)
			return
		}
		rel := trimRemoteRelative(canonPath, wsRoot)
		if rel == "" {
			rel = reqPath
		}
		writeJSON(w, http.StatusOK, buildPreviewResponse("workspace", canonPath, rel, size, data, truncated))
		return
	}

	cleanPath, relPath, f, info, err := resolveLocalWorkspaceFile(wsRoot, reqPath)
	if err != nil {
		if errors.Is(err, remotehub.ErrForbiddenPath) {
			http.Error(w, "forbidden file path", http.StatusForbidden)
			return
		}
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	defer f.Close()

	readLimit := int64(maxCodePreviewBytes)
	buf := make([]byte, readLimit+1)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	truncated := info.Size() > readLimit || int64(n) > readLimit
	if int64(len(buf)) > readLimit {
		buf = buf[:readLimit]
	}
	writeJSON(w, http.StatusOK, buildPreviewResponse("workspace", cleanPath, relPath, info.Size(), buf, truncated))
}

func (s *Server) handleAttachmentFileMeta(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if reqPath == "" || strings.ContainsAny(reqPath, "\r\n\x00") {
		http.Error(w, "missing or invalid path parameter", http.StatusBadRequest)
		return
	}

	_, activeHostID, hc := s.hubSnapshot()
	if activeHostID != "" && activeHostID != remotehub.LocalProfileID {
		rc, isRemote := hc.(RemoteConn)
		if hc == nil || !isRemote {
			http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
			return
		}
		data, err := rc.ReadAttachment(r.Context(), reqPath, maxRemoteVideoPreviewBytes)
		if err != nil {
			if errors.Is(err, remotehub.ErrForbiddenPath) {
				http.Error(w, "forbidden attachment path", http.StatusForbidden)
				return
			}
			if strings.Contains(strings.ToLower(err.Error()), "exceeds") {
				name := path.Base(strings.ReplaceAll(reqPath, `\`, `/`))
				writeJSON(w, http.StatusOK, filePreviewResponse{
					Source: "attachment",
					Kind:   "binary",
					Name:   name,
					Path:   reqPath,
					MIME:   "application/octet-stream",
				})
				return
			}
			http.Error(w, "attachment not found", http.StatusNotFound)
			return
		}
		truncated := false
		body := data
		if int64(len(body)) > maxCodePreviewBytes && looksLikeUTF8Text(body[:min(len(body), textSniffBytes)]) {
			body = body[:maxCodePreviewBytes]
			truncated = true
		}
		writeJSON(w, http.StatusOK, buildPreviewResponse("attachment", reqPath, "", int64(len(data)), body, truncated))
		return
	}

	cleanTarget, f, info, err := s.openAllowedLocalAttachment(reqPath)
	if err != nil {
		if errors.Is(err, remotehub.ErrForbiddenPath) {
			http.Error(w, "forbidden attachment path", http.StatusForbidden)
			return
		}
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	defer f.Close()

	readLimit := int64(maxCodePreviewBytes)
	buf := make([]byte, readLimit+1)
	n, _ := io.ReadFull(f, buf)
	buf = buf[:n]
	truncated := info.Size() > readLimit || int64(n) > readLimit
	if int64(len(buf)) > readLimit {
		buf = buf[:readLimit]
	}
	writeJSON(w, http.StatusOK, buildPreviewResponse("attachment", cleanTarget, "", info.Size(), buf, truncated))
}

func (s *Server) openAllowedLocalAttachment(reqPath string) (string, *os.File, os.FileInfo, error) {
	if !filepath.IsAbs(reqPath) {
		return "", nil, nil, remotehub.ErrForbiddenPath
	}
	var cleanRoots []string
	for _, rootDir := range s.allowedPreviewDirs() {
		if cleanRoot, err := filepath.EvalSymlinks(rootDir); err == nil {
			cleanRoots = append(cleanRoots, cleanRoot)
		}
	}
	if len(cleanRoots) == 0 {
		return "", nil, nil, os.ErrNotExist
	}
	// Reject final-component symlinks via O_NOFOLLOW first, then verify canonical containment + SameFile.
	f, err := hoststate.OpenRegularNoFollow(reqPath)
	if err != nil {
		return "", nil, nil, err
	}
	cleanTarget, err := filepath.EvalSymlinks(reqPath)
	allowed := false
	if err == nil {
		for _, cleanRoot := range cleanRoots {
			if isPathWithinDir(cleanRoot, cleanTarget) {
				allowed = true
				break
			}
		}
	}
	if !allowed {
		_ = f.Close()
		return "", nil, nil, remotehub.ErrForbiddenPath
	}
	resolvedStat, err := os.Lstat(cleanTarget)
	if err != nil || !resolvedStat.Mode().IsRegular() {
		_ = f.Close()
		return "", nil, nil, os.ErrNotExist
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(info, resolvedStat) {
		_ = f.Close()
		return "", nil, nil, remotehub.ErrForbiddenPath
	}
	return cleanTarget, f, info, nil
}

func (s *Server) handleCreateMediaTicket(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Source    string `json:"source"`
		Workspace string `json:"workspace"`
		Path      string `json:"path"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}
	source := strings.TrimSpace(body.Source)
	reqPath := strings.TrimSpace(body.Path)
	if (source != "workspace" && source != "attachment") || reqPath == "" || strings.ContainsAny(reqPath, "\r\n\x00") {
		http.Error(w, "invalid media ticket request", http.StatusBadRequest)
		return
	}

	hostGen, activeHostID, hc := s.hubSnapshot()
	isRemote := activeHostID != "" && activeHostID != remotehub.LocalProfileID

	var (
		allowedRoot          string
		wsRoot               string
		resolved             string
		mimeType             string
		kind                 string
		size                 int64
		prefetchedRemoteData []byte
	)

	if source == "workspace" {
		var err error
		wsRoot, allowedRoot, err = s.validateAllowedWorkspace(r.Context(), hc, body.Workspace, isRemote)
		if err != nil {
			http.Error(w, "forbidden workspace", http.StatusForbidden)
			return
		}
		if isRemote {
			rc, ok := hc.(RemoteConn)
			if hc == nil || !ok {
				http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
				return
			}
			head, canon, fullSize, _, rErr := rc.ReadWorkspaceFile(r.Context(), allowedRoot, wsRoot, reqPath, textSniffBytes, true)
			if rErr != nil {
				if errors.Is(rErr, remotehub.ErrForbiddenPath) {
					http.Error(w, "forbidden file path", http.StatusForbidden)
					return
				}
				http.Error(w, "file not found", http.StatusNotFound)
				return
			}
			resolved = canon
			size = fullSize
			mimeType, kind = detectMediaMIME(head, canon)
		} else {
			cleanPath, _, f, info, lErr := resolveLocalWorkspaceFile(wsRoot, reqPath)
			if lErr != nil {
				if errors.Is(lErr, remotehub.ErrForbiddenPath) {
					http.Error(w, "forbidden file path", http.StatusForbidden)
					return
				}
				http.Error(w, "file not found", http.StatusNotFound)
				return
			}
			head := make([]byte, textSniffBytes)
			n, _ := io.ReadFull(f, head)
			_ = f.Close()
			resolved = cleanPath
			size = info.Size()
			mimeType, kind = detectMediaMIME(head[:n], cleanPath)
		}
	} else {
		if isRemote {
			rc, ok := hc.(RemoteConn)
			if hc == nil || !ok {
				http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
				return
			}
			data, rErr := rc.ReadAttachment(r.Context(), reqPath, maxRemoteVideoPreviewBytes)
			if rErr != nil {
				if errors.Is(rErr, remotehub.ErrForbiddenPath) {
					http.Error(w, "forbidden attachment path", http.StatusForbidden)
					return
				}
				http.Error(w, "attachment not found", http.StatusNotFound)
				return
			}
			head := data
			if len(head) > textSniffBytes {
				head = head[:textSniffBytes]
			}
			resolved = reqPath
			size = int64(len(data))
			mimeType, kind = detectMediaMIME(head, reqPath)
			prefetchedRemoteData = data
		} else {
			cleanTarget, f, info, lErr := s.openAllowedLocalAttachment(reqPath)
			if lErr != nil {
				if errors.Is(lErr, remotehub.ErrForbiddenPath) {
					http.Error(w, "forbidden attachment path", http.StatusForbidden)
					return
				}
				http.Error(w, "attachment not found", http.StatusNotFound)
				return
			}
			head := make([]byte, textSniffBytes)
			n, _ := io.ReadFull(f, head)
			_ = f.Close()
			resolved = cleanTarget
			size = info.Size()
			mimeType, kind = detectMediaMIME(head[:n], cleanTarget)
		}
	}

	if kind != "image" && kind != "video" {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	maxAllowed := int64(maxLocalVideoStreamBytes)
	if kind == "image" {
		maxAllowed = maxImagePreviewBytes
	} else if isRemote {
		maxAllowed = maxRemoteVideoPreviewBytes
	}
	if size > maxAllowed {
		http.Error(w, "media exceeds preview limit", http.StatusRequestEntityTooLarge)
		return
	}
	if s.currentHostGen() != hostGen {
		http.Error(w, "host changed while preparing media ticket", http.StatusConflict)
		return
	}

	ticketID, err := s.storeMediaTicket(mediaTicket{
		source:      source,
		allowedRoot: allowedRoot,
		workspace:   wsRoot,
		path:        resolved,
		hostGen:     hostGen,
		mime:        mimeType,
		kind:        kind,
		size:        size,
		expiresAt:   time.Now().Add(mediaTicketTTL),
	})
	if err != nil {
		http.Error(w, "failed issuing media ticket", http.StatusInternalServerError)
		return
	}
	if s.currentHostGen() != hostGen {
		s.clearMediaTickets()
		http.Error(w, "host changed while preparing media ticket", http.StatusConflict)
		return
	}
	if len(prefetchedRemoteData) > 0 {
		s.setCachedRemoteMedia(ticketID, hostGen, prefetchedRemoteData)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ticket": ticketID,
		"url":    "/api/media/" + ticketID,
		"mime":   mimeType,
		"kind":   kind,
		"size":   size,
	})
}

func (s *Server) handleServeMediaTicket(w http.ResponseWriter, r *http.Request) {
	ticketID := strings.TrimSpace(r.PathValue("ticket"))
	t, ok := s.lookupMediaTicket(ticketID)
	curGen, activeHostID, hc := s.hubSnapshot()
	if !ok || t.hostGen != curGen {
		http.Error(w, "media ticket expired or invalid", http.StatusNotFound)
		return
	}
	isRemote := activeHostID != "" && activeHostID != remotehub.LocalProfileID

	setMediaHeaders := func(contentType string) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		if contentType == "image/svg+xml" {
			w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
		}
	}

	if isRemote {
		data, hit := s.getCachedRemoteMedia(ticketID, curGen)
		if !hit {
			rc, ok := hc.(RemoteConn)
			if hc == nil || !ok {
				http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
				return
			}
			maxBytes := int64(maxRemoteVideoPreviewBytes)
			if t.kind == "image" {
				maxBytes = maxImagePreviewBytes
			}
			var err error
			if t.source == "workspace" {
				data, _, _, _, err = rc.ReadWorkspaceFile(r.Context(), t.allowedRoot, t.workspace, t.path, maxBytes, false)
			} else {
				data, err = rc.ReadAttachment(r.Context(), t.path, maxBytes)
			}
			if err != nil {
				if errors.Is(err, remotehub.ErrForbiddenPath) {
					http.Error(w, "forbidden media path", http.StatusForbidden)
					return
				}
				http.Error(w, "media unavailable", http.StatusNotFound)
				return
			}
			s.setCachedRemoteMedia(ticketID, curGen, data)
		}
		head := data
		if len(head) > textSniffBytes {
			head = head[:textSniffBytes]
		}
		detected, kind := detectMediaMIME(head, t.path)
		if kind != "image" && kind != "video" {
			http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
			return
		}
		setMediaHeaders(detected)
		http.ServeContent(w, r, path.Base(strings.ReplaceAll(t.path, `\`, `/`)), time.Time{}, bytes.NewReader(data))
		return
	}

	var (
		cleanPath string
		f         *os.File
		info      os.FileInfo
		err       error
	)
	if t.source == "workspace" {
		cleanPath, _, f, info, err = resolveLocalWorkspaceFile(t.workspace, t.path)
	} else {
		cleanPath, f, info, err = s.openAllowedLocalAttachment(t.path)
	}
	if err != nil {
		if errors.Is(err, remotehub.ErrForbiddenPath) {
			http.Error(w, "forbidden media path", http.StatusForbidden)
			return
		}
		http.Error(w, "media unavailable", http.StatusNotFound)
		return
	}
	defer f.Close()

	head := make([]byte, textSniffBytes)
	n, _ := io.ReadFull(f, head)
	detected, kind := detectMediaMIME(head[:n], cleanPath)
	if kind != "image" && kind != "video" {
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return
	}
	maxAllowed := int64(maxLocalVideoStreamBytes)
	if kind == "image" {
		maxAllowed = maxImagePreviewBytes
	}
	if info.Size() > maxAllowed {
		http.Error(w, "media exceeds preview limit", http.StatusRequestEntityTooLarge)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "failed reading media", http.StatusInternalServerError)
		return
	}

	setMediaHeaders(detected)
	http.ServeContent(w, r, filepath.Base(cleanPath), info.ModTime(), f)
}

func resolveOpenEditorFunc(override func(pref, path string) (string, error)) func(pref, path string) (string, error) {
	if override != nil {
		return override
	}
	return func(pref, filePath string) (string, error) {
		cmd, label, err := editor.ResolveDesktopEditor(pref, filePath)
		if err != nil {
			return "", err
		}
		if err := editor.LaunchDetached(cmd); err != nil {
			return "", err
		}
		return label, nil
	}
}

func (s *Server) handleOpenWorkspaceInEditor(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Workspace string `json:"workspace"`
		Path      string `json:"path"`
		Editor    string `json:"editor"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&body); err != nil {
		http.Error(w, "invalid json body", http.StatusBadRequest)
		return
	}
	rawWS := strings.TrimSpace(body.Workspace)
	reqPath := strings.TrimSpace(body.Path)
	if rawWS == "" || reqPath == "" {
		http.Error(w, "missing workspace or path parameter", http.StatusBadRequest)
		return
	}

	_, activeHostID, hc := s.hubSnapshot()
	if activeHostID != "" && activeHostID != remotehub.LocalProfileID {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "Open in editor is only available on the local host",
		})
		return
	}
	wsRoot, _, err := s.validateAllowedWorkspace(r.Context(), hc, rawWS, false)
	if err != nil {
		http.Error(w, "forbidden workspace", http.StatusForbidden)
		return
	}
	cleanPath, _, f, _, err := resolveLocalWorkspaceFile(wsRoot, reqPath)
	if err != nil {
		if errors.Is(err, remotehub.ErrForbiddenPath) {
			http.Error(w, "forbidden file path", http.StatusForbidden)
			return
		}
		http.Error(w, "file not found", http.StatusNotFound)
		return
	}
	_ = f.Close()

	pref, ok := editor.ParseEditorPreset(body.Editor)
	if !ok || strings.TrimSpace(body.Editor) == "" {
		if s.cfgStore != nil {
			pref = editor.NormalizeEditorPreset(s.cfgStore.LoadDesktop().Editor)
		} else {
			pref = editor.PresetAuto
		}
	}
	if pref == "" {
		pref = editor.PresetAuto
	}
	label, err := s.openEditor(pref, cleanPath)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"editor": label,
		"path":   cleanPath,
	})
}
