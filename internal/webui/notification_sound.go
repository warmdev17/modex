package webui

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/notify"
)

var notificationSoundContentTypes = map[string]string{
	".wav":  "audio/wav",
	".mp3":  "audio/mpeg",
	".ogg":  "audio/ogg",
	".oga":  "audio/ogg",
	".m4a":  "audio/mp4",
	".flac": "audio/flac",
	".opus": "audio/opus",
	".aac":  "audio/aac",
	".webm": "audio/webm",
}

func resolveSoundExtension(filenameHeader, contentTypeHeader string) string {
	if ext := strings.ToLower(filepath.Ext(strings.TrimSpace(filenameHeader))); clientconfig.IsSupportedNotificationSoundExt(ext) {
		return ext
	}
	mediaType, _, err := mime.ParseMediaType(contentTypeHeader)
	if err != nil {
		mediaType = strings.ToLower(strings.TrimSpace(contentTypeHeader))
	} else {
		mediaType = strings.ToLower(strings.TrimSpace(mediaType))
	}
	switch mediaType {
	case "audio/wav", "audio/x-wav", "audio/wave":
		return ".wav"
	case "audio/mpeg", "audio/mp3":
		return ".mp3"
	case "audio/ogg":
		return ".ogg"
	case "audio/mp4", "audio/x-m4a", "audio/m4a":
		return ".m4a"
	case "audio/flac", "audio/x-flac":
		return ".flac"
	case "audio/opus":
		return ".opus"
	case "audio/aac":
		return ".aac"
	case "audio/webm":
		return ".webm"
	default:
		return ""
	}
}

func managedSoundsDir(cfgDir string) string {
	clean := strings.TrimSpace(cfgDir)
	if clean == "" {
		return ""
	}
	return filepath.Join(filepath.Clean(clean), "sounds")
}

func isInsideManagedSoundsDir(cfgDir, targetPath string) bool {
	soundsDir := managedSoundsDir(cfgDir)
	if soundsDir == "" || strings.TrimSpace(targetPath) == "" {
		return false
	}
	cleanTarget := filepath.Clean(targetPath)
	rel, err := filepath.Rel(soundsDir, cleanTarget)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func cleanupManagedNotificationSoundIfChanged(cfgDir, prevPath, nextPath string) {
	if prevPath == "" || prevPath == nextPath {
		return
	}
	if !isInsideManagedSoundsDir(cfgDir, prevPath) {
		return
	}
	_ = os.Remove(filepath.Clean(prevPath))
}

func (s *Server) handleGetNotificationSound(w http.ResponseWriter, _ *http.Request) {
	rawPath := s.cfgStore.LoadShared().Notifications.CustomSoundPath
	cleanPath, ok := notify.ValidateCustomSoundFile(rawPath)
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "no custom notification sound configured"})
		return
	}
	data, err := os.ReadFile(cleanPath)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "custom notification sound unavailable"})
		return
	}
	ext := strings.ToLower(filepath.Ext(cleanPath))
	ct := notificationSoundContentTypes[ext]
	if ct == "" {
		ct = "application/octet-stream"
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) handleUploadNotificationSound(w http.ResponseWriter, r *http.Request) {
	cfgDir := s.cfgStore.Dir()
	soundsDir := managedSoundsDir(cfgDir)
	if soundsDir == "" {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "config directory unavailable"})
		return
	}
	ext := resolveSoundExtension(r.Header.Get("X-Modex-Filename"), r.Header.Get("Content-Type"))
	if ext == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported notification sound format"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, notify.MaxCustomSoundBytes)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "notification sound exceeds 10 MiB limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading notification sound payload"})
		return
	}
	if len(data) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty notification sound payload"})
		return
	}
	if err := os.MkdirAll(soundsDir, 0o700); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed creating sounds directory"})
		return
	}
	targetPath := filepath.Join(soundsDir, "custom"+ext)
	tmpFile, err := os.CreateTemp(soundsDir, "custom-*.tmp")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed staging notification sound"})
		return
	}
	tmpName := tmpFile.Name()
	success := false
	defer func() {
		if !success {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmpFile.Write(data); err != nil {
		_ = tmpFile.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed writing notification sound"})
		return
	}
	if err := tmpFile.Chmod(0o600); err != nil {
		_ = tmpFile.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed securing notification sound"})
		return
	}
	if err := tmpFile.Close(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed closing notification sound"})
		return
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed saving notification sound"})
		return
	}
	success = true

	// Clean up stale custom.* siblings with other extensions.
	if entries, err := os.ReadDir(soundsDir); err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			name := entry.Name()
			if strings.HasPrefix(name, "custom.") && name != "custom"+ext {
				_ = os.Remove(filepath.Join(soundsDir, name))
			}
		}
	}

	patch, err := json.Marshal(map[string]any{
		"notifications": map[string]any{
			"custom_sound_path": targetPath,
		},
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed encoding config patch"})
		return
	}
	bundle, err := s.cfgStore.ApplyPatchJSON(patch, nil)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed updating notification sound config: " + err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, bundle)
}
