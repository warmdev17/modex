package webui

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/remotehub"
)

const (
	maxImageUploadBytes = 20 * 1024 * 1024
	maxFileUploadBytes  = 100 * 1024 * 1024
	maxUploadBodyBytes  = maxFileUploadBytes + 1024*1024
	attachmentMaxAge    = 24 * time.Hour
)

func (s *Server) attachmentsDir() string {
	return filepath.Join(s.stateDir, "ui-attachments")
}

func (s *Server) allowedPreviewDirs() []string {
	return []string{
		s.attachmentsDir(),
		filepath.Join(s.stateDir, "clipboard-attachments"),
		filepath.Join(s.stateDir, "attachments"),
	}
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBodyBytes)
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "expected multipart/form-data upload", http.StatusBadRequest)
		return
	}

	activeHostID, _, _ := s.activeHostSnapshot()
	isRemoteHost := activeHostID != "" && activeHostID != remotehub.LocalProfileID
	var rootDir string
	if !isRemoteHost {
		rootDir = s.attachmentsDir()
		if err := hoststate.EnsurePrivateDir(s.stateDir); err != nil {
			http.Error(w, "private state directory unavailable", http.StatusInternalServerError)
			return
		}
		if err := hoststate.EnsurePrivateDir(rootDir); err != nil {
			http.Error(w, "attachment storage unavailable", http.StatusInternalServerError)
			return
		}
		pruneExpiredAttachments(rootDir, attachmentMaxAge)
	}

	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			http.Error(w, "missing file form field", http.StatusBadRequest)
			return
		}
		if err != nil {
			http.Error(w, "invalid multipart payload", http.StatusBadRequest)
			return
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}

		safeName := sanitizeAttachmentName(part.FileName())
		head := make([]byte, 512)
		n, readErr := io.ReadFull(part, head)
		if readErr != nil && !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			_ = part.Close()
			http.Error(w, "failed reading uploaded file", http.StatusBadRequest)
			return
		}
		head = head[:n]
		if len(head) == 0 {
			_ = part.Close()
			http.Error(w, "empty attachment is not allowed", http.StatusBadRequest)
			return
		}

		detectedMIME := http.DetectContentType(head)
		kind := "file"
		maxBytes := int64(maxFileUploadBytes)
		if imageExt, ok := allowedImageExtForMIME(detectedMIME); ok {
			kind = "image"
			maxBytes = maxImageUploadBytes
			if !hasSafeImageExt(safeName) {
				safeName = strings.TrimSuffix(safeName, filepath.Ext(safeName)) + imageExt
			}
		} else if extLooksLikeImage(safeName) {
			// Treat non-matching image extensions safely as generic files.
			kind = "file"
		}

		// When attached to a remote host, stream directly over SFTP and never fall back to local disk.
		if isRemoteHost {
			hc, _ := s.currentHub()
			rc, isRemote := hc.(RemoteConn)
			if hc == nil || !isRemote {
				_ = part.Close()
				http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
				return
			}
			dstPath, totalWritten, upErr := rc.UploadAttachment(r.Context(), safeName, head, part, maxBytes)
			_ = part.Close()
			if upErr != nil {
				if strings.Contains(strings.ToLower(upErr.Error()), "exceeds size limit") {
					limitMsg := "file exceeds 100 MiB limit"
					if kind == "image" {
						limitMsg = "image exceeds 20 MiB limit"
					}
					http.Error(w, limitMsg, http.StatusRequestEntityTooLarge)
					return
				}
				http.Error(w, "failed uploading remote attachment", http.StatusBadGateway)
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"path": dstPath,
				"name": safeName,
				"kind": kind,
				"size": totalWritten,
				"mime": detectedMIME,
			})
			return
		}

		prefix, err := randomHexToken(8)
		if err != nil {
			_ = part.Close()
			http.Error(w, "failed allocating attachment name", http.StatusInternalServerError)
			return
		}
		dstPath := filepath.Join(rootDir, "att-"+prefix+"-"+safeName)
		outFile, err := os.OpenFile(dstPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			_ = part.Close()
			http.Error(w, "failed creating attachment file", http.StatusInternalServerError)
			return
		}

		totalWritten := int64(0)
		writeOK := false
		defer func() {
			if !writeOK {
				_ = os.Remove(dstPath)
			}
		}()

		w1, wErr := outFile.Write(head)
		totalWritten += int64(w1)
		if wErr == nil {
			limited := &io.LimitedReader{R: part, N: maxBytes - totalWritten + 1}
			w2, copyErr := io.Copy(outFile, limited)
			totalWritten += w2
			wErr = copyErr
		}
		_ = part.Close()
		syncErr := outFile.Sync()
		closeErr := outFile.Close()
		if wErr != nil || syncErr != nil || closeErr != nil {
			http.Error(w, "failed saving attachment", http.StatusBadRequest)
			return
		}
		if totalWritten > maxBytes {
			limitMsg := "file exceeds 100 MiB limit"
			if kind == "image" {
				limitMsg = "image exceeds 20 MiB limit"
			}
			http.Error(w, limitMsg, http.StatusRequestEntityTooLarge)
			return
		}
		writeOK = true

		writeJSON(w, http.StatusOK, map[string]any{
			"path": dstPath,
			"name": safeName,
			"kind": kind,
			"size": totalWritten,
			"mime": detectedMIME,
		})
		return
	}
}

func isAbsoluteAnyOSPath(p string) bool {
	if filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		return true
	}
	if len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') {
		return true
	}
	return false
}

func (s *Server) handleAttachmentPreview(w http.ResponseWriter, r *http.Request) {
	reqPath := strings.TrimSpace(r.URL.Query().Get("path"))
	if reqPath == "" || strings.ContainsAny(reqPath, "\r\n\x00") || !isAbsoluteAnyOSPath(reqPath) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}

	activeHostID, _, _ := s.activeHostSnapshot()
	if activeHostID != "" && activeHostID != remotehub.LocalProfileID {
		hc, _ := s.currentHub()
		rc, isRemote := hc.(RemoteConn)
		if hc == nil || !isRemote {
			http.Error(w, "remote host is disconnected", http.StatusServiceUnavailable)
			return
		}
		data, err := rc.ReadAttachment(r.Context(), reqPath, maxImageUploadBytes)
		if err != nil {
			if errors.Is(err, remotehub.ErrForbiddenPath) {
				http.Error(w, "forbidden attachment path", http.StatusForbidden)
				return
			}
			if strings.Contains(strings.ToLower(err.Error()), "exceeds") {
				http.Error(w, "attachment exceeds size limit", http.StatusRequestEntityTooLarge)
				return
			}
			http.Error(w, "attachment not found", http.StatusNotFound)
			return
		}
		head := data
		if len(head) > 512 {
			head = head[:512]
		}
		detected := http.DetectContentType(head)
		if _, ok := allowedImageExtForMIME(detected); !ok {
			http.Error(w, "unsupported preview media type", http.StatusUnsupportedMediaType)
			return
		}
		w.Header().Set("Content-Type", detected)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "private, max-age=300")
		http.ServeContent(w, r, filepath.Base(strings.ReplaceAll(reqPath, `\`, `/`)), time.Time{}, bytes.NewReader(data))
		return
	}

	if !filepath.IsAbs(reqPath) {
		http.Error(w, "invalid path", http.StatusBadRequest)
		return
	}
	var cleanRoots []string
	for _, rootDir := range s.allowedPreviewDirs() {
		if cleanRoot, err := filepath.EvalSymlinks(rootDir); err == nil {
			cleanRoots = append(cleanRoots, cleanRoot)
		}
	}
	if len(cleanRoots) == 0 {
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	f, err := hoststate.OpenRegularNoFollow(reqPath)
	if err != nil {
		http.Error(w, "attachment not found", http.StatusNotFound)
		return
	}
	defer f.Close()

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
		http.Error(w, "forbidden attachment path", http.StatusForbidden)
		return
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxImageUploadBytes {
		http.Error(w, "attachment unavailable", http.StatusNotFound)
		return
	}

	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	detected := http.DetectContentType(head)
	if _, ok := allowedImageExtForMIME(detected); !ok {
		http.Error(w, "unsupported preview media type", http.StatusUnsupportedMediaType)
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		http.Error(w, "failed reading attachment", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", detected)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=300")
	http.ServeContent(w, r, filepath.Base(cleanTarget), info.ModTime(), f)
}

func isPathWithinDir(root, target string) bool {
	root = filepath.Clean(root)
	target = filepath.Clean(target)
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func allowedImageExtForMIME(mimeType string) (string, bool) {
	mediaType, _, err := mime.ParseMediaType(mimeType)
	if err != nil {
		mediaType = mimeType
	}
	switch mediaType {
	case "image/png":
		return ".png", true
	case "image/jpeg":
		return ".jpg", true
	case "image/gif":
		return ".gif", true
	case "image/webp":
		return ".webp", true
	default:
		return "", false
	}
}

func hasSafeImageExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp":
		return true
	default:
		return false
	}
}

func extLooksLikeImage(name string) bool {
	return hasSafeImageExt(name)
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

func sanitizeAttachmentName(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/"))
	clean := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || r == 0 || strings.ContainsRune(`/\:*?"<>|`, r) {
			return -1
		}
		return r
	}, base)
	clean = strings.TrimSpace(clean)
	if clean == "" || clean == "." || clean == ".." {
		var b [4]byte
		_, _ = rand.Read(b[:])
		return "attachment-" + hex.EncodeToString(b[:])
	}
	if len(clean) > 80 {
		ext := filepath.Ext(clean)
		stem := strings.TrimSuffix(clean, ext)
		ext = truncateUTF8Bytes(ext, 12)
		stem = truncateUTF8Bytes(stem, 80-len(ext))
		clean = stem + ext
	}
	return clean
}

func pruneExpiredAttachments(dir string, maxAge time.Duration) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-maxAge)
	for _, e := range entries {
		if e.IsDir() || e.Type()&os.ModeSymlink != 0 {
			continue
		}
		info, err := e.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
