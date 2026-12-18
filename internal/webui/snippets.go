package webui

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/warmdev/modex/internal/clientconfig"
)

const maxSnippetBodyBytes = 128 * 1024

func (s *Server) handleListSnippets(w http.ResponseWriter, _ *http.Request) {
	file := s.cfgStore.LoadSnippets()
	writeJSON(w, http.StatusOK, map[string]any{
		"version":    file.Version,
		"snippets":   file.Snippets,
		"config_dir": s.cfgStore.Dir(),
	})
}

func (s *Server) handleUpsertSnippet(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxSnippetBodyBytes)
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "snippet payload exceeds 128 KiB limit"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "failed reading snippet payload"})
		return
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "empty JSON body"})
		return
	}
	var req clientconfig.Snippet
	if err := json.Unmarshal(raw, &req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid snippet JSON payload"})
		return
	}
	saved, file, err := s.cfgStore.UpsertSnippet(req)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"snippet":  saved,
		"snippets": file.Snippets,
	})
}

func (s *Server) handleDeleteSnippet(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PathValue("name"))
	if _, err := clientconfig.NormalizeSnippetName(name); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	deleted, file, err := s.cfgStore.DeleteSnippet(name)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !deleted {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "snippet not found"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":       true,
		"snippets": file.Snippets,
	})
}
