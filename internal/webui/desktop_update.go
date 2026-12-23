package webui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"runtime"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/selfupdate"
)

const desktopUpdateCacheTTL = 10 * time.Minute

type cachedDesktopUpdate struct {
	result    selfupdate.DesktopCheckResult
	expiresAt time.Time
	gen       uint64
}

func (s *Server) handleDesktopUpdateCheck(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1" || strings.EqualFold(r.URL.Query().Get("force"), "true")
	rawFormat := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	_, canonicalFormat, ferr := selfupdate.ValidateDesktopFormat(runtime.GOOS, runtime.GOARCH, rawFormat)
	if ferr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ferr.Error()})
		return
	}
	now := time.Now()

	if !force {
		s.desktopUpdateMu.Lock()
		cached, ok := s.desktopUpdateCache[canonicalFormat]
		s.desktopUpdateMu.Unlock()
		if ok && now.Before(cached.expiresAt) {
			writeJSON(w, http.StatusOK, cached.result)
			return
		}
	}

	s.desktopUpdateMu.Lock()
	s.desktopUpdateGen++
	reqGen := s.desktopUpdateGen
	checkFn := s.desktopCheckFn
	s.desktopUpdateMu.Unlock()
	if checkFn == nil {
		checkFn = selfupdate.CheckDesktop
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	res, err := checkFn(ctx, selfupdate.DesktopCheckOptions{
		CurrentVersion: s.versionStr,
		Format:         canonicalFormat,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}

	cacheKey := res.SelectedFormat
	if cacheKey == "" {
		cacheKey = canonicalFormat
	}
	s.desktopUpdateMu.Lock()
	if s.desktopUpdateCache == nil {
		s.desktopUpdateCache = make(map[string]cachedDesktopUpdate)
	}
	if prev, ok := s.desktopUpdateCache[cacheKey]; !ok || reqGen >= prev.gen {
		s.desktopUpdateCache[cacheKey] = cachedDesktopUpdate{
			result:    res,
			expiresAt: time.Now().Add(desktopUpdateCacheTTL),
			gen:       reqGen,
		}
	}
	s.desktopUpdateMu.Unlock()
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDesktopUpdateDownload(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Version string `json:"version"`
		Format  string `json:"format"`
	}
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4097))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading request"})
			return
		}
		if len(raw) > 4096 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "request body too large"})
			return
		}
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON body"})
				return
			}
		}
	}

	version := strings.TrimSpace(body.Version)
	if version != "" && !selfupdate.IsValidTag(version) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid version tag"})
		return
	}
	_, canonicalFormat, ferr := selfupdate.ValidateDesktopFormat(runtime.GOOS, runtime.GOARCH, body.Format)
	if ferr != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": ferr.Error()})
		return
	}

	s.desktopUpdateMu.Lock()
	if s.desktopUpdateDownloading {
		s.desktopUpdateMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "A desktop update download is already in progress."})
		return
	}
	s.desktopUpdateDownloading = true
	downloadFn := s.desktopDownloadFn
	s.desktopUpdateMu.Unlock()
	defer func() {
		s.desktopUpdateMu.Lock()
		s.desktopUpdateDownloading = false
		s.desktopUpdateMu.Unlock()
	}()

	if downloadFn == nil {
		downloadFn = selfupdate.DownloadDesktop
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	res, err := downloadFn(ctx, selfupdate.DesktopDownloadOptions{
		CurrentVersion: s.versionStr,
		Version:        version,
		Format:         canonicalFormat,
	})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, res)
}
