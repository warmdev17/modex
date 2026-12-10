package antigravity

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/acp"
)

type attachment struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"`
	Kind string `json:"kind"`
}

func attachmentPath(path string) string {
	if runtime.GOOS == "windows" && len(path) > 3 && path[0] == '/' && path[2] == ':' {
		path = path[1:]
	}
	return filepath.FromSlash(path)
}
func validAttachmentPath(path string) bool {
	return filepath.IsAbs(path) && len(path) <= 32768 && !strings.ContainsFunc(path, unicode.IsControl)
}
func fileURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}
func replayAttachment(uri, mime string) *attachment {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" || u.User != nil || u.Opaque != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.HasPrefix(u.Path, "//") {
		return nil
	}
	path := attachmentPath(u.Path)
	if !validAttachmentPath(path) {
		return nil
	}
	kind := "file"
	if mime == "image/png" || mime == "image/jpeg" {
		kind = "image"
	}
	metadataPath := path
	if runtime.GOOS == "windows" {
		metadataPath = u.Path
	}
	return &attachment{Path: metadataPath, Name: filepath.Base(path), Kind: kind}
}
const (
	maxEmbeddedTotalBytes = 8 * 1024 * 1024
	maxEmbeddedTextBytes  = 256 * 1024
	maxAttachmentFileSize = 100 * 1024 * 1024
)

func prepareAttachments(raw json.RawMessage, info acp.Info) ([]acp.PromptBlock, []attachment, error) {
	if raw == nil {
		return nil, nil, nil
	}
	var input []struct {
		Path string `json:"path"`
		Kind string `json:"kind"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || len(input) == 0 || len(input) > 8 {
		return nil, nil, errors.New("select up to 8 attachments")
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return nil, nil, errors.New("invalid attachments")
	}
	var blocks []acp.PromptBlock
	var metadata []attachment
	var pathRefs []map[string]string
	embeddedTotal := 0
	for _, a := range input {
		path := attachmentPath(a.Path)
		if !validAttachmentPath(path) || (a.Kind != "file" && a.Kind != "image") {
			return nil, nil, errors.New("invalid attachment path or kind")
		}
		if a.Kind == "image" && !info.Image {
			return nil, nil, errors.New("Antigravity does not support image attachments")
		}
		if a.Kind == "file" && !info.EmbeddedContext {
			return nil, nil, errors.New("Antigravity does not support text attachments")
		}
		stat, err := os.Stat(path)
		if err != nil || !stat.Mode().IsRegular() {
			return nil, nil, errors.New("attachment is unavailable or not a regular file")
		}
		f, err := openAttachment(path)
		if err != nil {
			return nil, nil, errors.New("attachment is not readable")
		}
		stat, err = f.Stat()
		if err != nil || !stat.Mode().IsRegular() {
			f.Close()
			return nil, nil, errors.New("attachment is unavailable or not a regular file")
		}
		if stat.Size() <= 0 || stat.Size() > maxAttachmentFileSize {
			f.Close()
			return nil, nil, errors.New("attachment is empty or exceeds the size limit")
		}
		uri := fileURI(path)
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
			if mime == "image/png" || mime == "image/jpeg" {
				embeddedTotal += len(data)
				blocks = append(blocks, acp.PromptBlock{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: mime, URI: uri})
			} else if mime == "image/gif" || mime == "image/webp" {
				pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
			} else {
				return nil, nil, errors.New("select a PNG or JPEG image")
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
				if len(data) == 0 {
					return nil, nil, errors.New("attachment is empty or exceeds the size limit")
				}
				if len(data) <= inlineLimit && utf8.Valid(data) && bytes.IndexFunc(data, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' && r != '\f' }) < 0 {
					embeddedTotal += len(data)
					blocks = append(blocks, acp.PromptBlock{Type: "resource", Resource: &acp.PromptResource{URI: uri, MimeType: "text/plain", Text: string(data)}})
				} else {
					// Binary/media files (video, audio, PDF, etc.) are passed by host path so Antigravity can inspect them with read_file.
					pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
				}
			} else {
				var probe [1]byte
				n, readErr := f.Read(probe[:])
				closeErr := f.Close()
				if readErr != nil || closeErr != nil || n == 0 {
					return nil, nil, errors.New("attachment is not readable")
				}
				pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
			}
		}
		metadata = append(metadata, attachment{Path: a.Path, Name: filepath.Base(path), Kind: a.Kind})
	}
	if len(pathRefs) > 0 {
		encoded, _ := json.Marshal(pathRefs)
		blocks = append(blocks, acp.PromptBlock{Type: "text", Text: "Attached files selected by the user (JSON paths):\n" + string(encoded)})
	}
	return blocks, metadata, nil
}
