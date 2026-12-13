package claude

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/goal"
)

type chatRecord struct {
	ID                string `json:"id"`
	Native            string `json:"native_id"`
	Workspace         string `json:"workspace"`
	Project           string `json:"project_id,omitempty"`
	Projectless       bool   `json:"projectless,omitempty"`
	Model             string `json:"model,omitempty"`
	Effort            string `json:"effort,omitempty"`
	Mode              string `json:"mode,omitempty"`
	PermissionProfile string `json:"permission_profile,omitempty"`
	Name              string `json:"name,omitempty"`
	CustomName        bool   `json:"custom_name,omitempty"`
	Archived          bool   `json:"archived,omitempty"`
	Deleted           bool   `json:"deleted,omitempty"`
	Persisted         bool         `json:"persisted,omitempty"`
	CreatedAt         int64        `json:"created_at,omitempty"`
	UpdatedAt         int64        `json:"updated_at,omitempty"`
	Goal              *goal.Record `json:"goal,omitempty"`
}

type persistedState struct {
	Version int          `json:"version"`
	Chats   []chatRecord `json:"chats"`
}

type attachmentMeta struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
	Kind string `json:"kind"`
}

const (
	maxEmbeddedTotalBytes = 8 * 1024 * 1024
	maxEmbeddedTextBytes  = 256 * 1024
	maxAttachmentFileSize = 100 * 1024 * 1024
)

func statePath(dir string) string {
	return filepath.Join(dir, "claude_chats.json")
}

func loadRecords(dir string) ([]chatRecord, error) {
	if dir == "" {
		return nil, nil
	}
	f, err := openRegularNoFollow(statePath(dir))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxStateBytes {
		return nil, errors.New("invalid Claude Code chat state")
	}
	raw, err := io.ReadAll(io.LimitReader(f, maxStateBytes+1))
	if err != nil || len(raw) > maxStateBytes {
		return nil, errors.New("Claude Code chat state exceeds size limit")
	}
	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		return nil, err
	}
	return st.Chats, nil
}

func saveRecords(dir string, records []chatRecord) error {
	if dir == "" {
		return nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(persistedState{Version: 1, Chats: records}, "", "  ")
	if err != nil {
		return err
	}
	if len(raw) > maxStateBytes {
		return errors.New("Claude Code chat state exceeds size limit")
	}
	target := statePath(dir)
	tmp, err := os.CreateTemp(dir, "claude_chats.*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(tmpName, target); err != nil {
		cleanup()
		return err
	}
	return nil
}

func normalizeAttachmentPath(path string) string {
	if runtime.GOOS == "windows" && len(path) > 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}

func validAttachmentPath(path string) bool {
	return filepath.IsAbs(path) && len(path) <= 32768 && !strings.ContainsFunc(path, unicode.IsControl)
}

// prepareUserContent validates optional attachments and builds Anthropic content
// blocks (text + base64 images + inline UTF-8 text or path references).
func prepareUserContent(text string, rawAttachments json.RawMessage) ([]map[string]any, []attachmentMeta, error) {
	var blocks []map[string]any
	var metadata []attachmentMeta
	var pathRefs []map[string]string
	embeddedTotal := 0

	if len(rawAttachments) > 0 && string(bytes.TrimSpace(rawAttachments)) != "null" {
		var input []struct {
			Path string `json:"path"`
			Kind string `json:"kind"`
		}
		dec := json.NewDecoder(bytes.NewReader(rawAttachments))
		dec.DisallowUnknownFields()
		if dec.Decode(&input) != nil || len(input) == 0 || len(input) > 8 {
			return nil, nil, errors.New("select up to 8 attachments")
		}
		var extra any
		if dec.Decode(&extra) != io.EOF {
			return nil, nil, errors.New("invalid attachments")
		}
		for _, a := range input {
			path := normalizeAttachmentPath(a.Path)
			if !validAttachmentPath(path) || (a.Kind != "file" && a.Kind != "image") {
				return nil, nil, errors.New("invalid attachment path or kind")
			}
			f, err := openRegularNoFollow(path)
			if err != nil {
				return nil, nil, errors.New("attachment is unavailable or not readable")
			}
			stat, err := f.Stat()
			if err != nil || !stat.Mode().IsRegular() {
				_ = f.Close()
				return nil, nil, errors.New("attachment is unavailable or not a regular file")
			}
			if stat.Size() <= 0 || stat.Size() > maxAttachmentFileSize {
				_ = f.Close()
				return nil, nil, errors.New("attachment is empty or exceeds the size limit")
			}
			if a.Kind == "image" {
				limit := maxEmbeddedTotalBytes - embeddedTotal
				data, readErr := io.ReadAll(io.LimitReader(f, int64(limit)+1))
				closeErr := f.Close()
				if readErr != nil || closeErr != nil {
					return nil, nil, errors.New("attachment is not readable")
				}
				if len(data) == 0 || len(data) > limit {
					return nil, nil, errors.New("attachment is empty or exceeds the size limit")
				}
				mime := http.DetectContentType(data)
				switch mime {
				case "image/png", "image/jpeg", "image/gif", "image/webp":
					embeddedTotal += len(data)
					blocks = append(blocks, map[string]any{
						"type": "image",
						"source": map[string]any{
							"type":       "base64",
							"media_type": mime,
							"data":       base64.StdEncoding.EncodeToString(data),
						},
					})
				default:
					return nil, nil, errors.New("select a PNG, JPEG, GIF, or WebP image")
				}
			} else {
				inlineLimit := maxEmbeddedTotalBytes - embeddedTotal
				if inlineLimit > maxEmbeddedTextBytes {
					inlineLimit = maxEmbeddedTextBytes
				}
				if stat.Size() <= int64(inlineLimit) {
					data, readErr := io.ReadAll(io.LimitReader(f, int64(inlineLimit)+1))
					closeErr := f.Close()
					if readErr != nil || closeErr != nil {
						return nil, nil, errors.New("attachment is not readable")
					}
					if len(data) > 0 && len(data) <= inlineLimit && utf8.Valid(data) &&
						bytes.IndexFunc(data, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' && r != '\f' }) < 0 {
						embeddedTotal += len(data)
						blocks = append(blocks, map[string]any{
							"type": "text",
							"text": fmt.Sprintf("Attached file %s (%s):\n%s", filepath.Base(path), path, string(data)),
						})
					} else {
						pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
					}
				} else {
					_ = f.Close()
					pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
				}
			}
			metadata = append(metadata, attachmentMeta{Path: path, Name: filepath.Base(path), Kind: a.Kind})
		}
	}

	if len(pathRefs) > 0 {
		refJSON, _ := json.Marshal(pathRefs)
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": "Attached files on host (inspect directly with Read/Bash as needed):\n" + string(refJSON),
		})
	}
	if strings.TrimSpace(text) != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": text,
		})
	}
	if len(blocks) == 0 {
		return nil, nil, errors.New("enter a prompt or select an attachment")
	}
	return blocks, metadata, nil
}
