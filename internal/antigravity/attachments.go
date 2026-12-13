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
	cleanMIME := strings.ToLower(strings.TrimSpace(strings.Split(mime, ";")[0]))
	kind := "file"
	if cleanMIME == "image/png" || cleanMIME == "image/jpeg" || cleanMIME == "image/webp" || cleanMIME == "image/gif" {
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
	maxInlineMediaBytes   = 6 * 1024 * 1024
	maxAttachmentFileSize = 100 * 1024 * 1024
)

func isPlainText(data []byte) bool {
	return utf8.Valid(data) && bytes.IndexFunc(data, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' && r != '\f'
	}) < 0
}

func detectMultimodalMIME(path string, head []byte) (mediaKind, mime string) {
	ext := strings.ToLower(filepath.Ext(path))
	if bytes.HasPrefix(head, []byte("%PDF-")) {
		return "blob", "application/pdf"
	}
	if len(head) >= 12 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WAVE" {
		return "audio", "audio/wav"
	}
	if bytes.HasPrefix(head, []byte("ID3")) {
		return "audio", "audio/mpeg"
	}
	if bytes.HasPrefix(head, []byte("fLaC")) {
		return "audio", "audio/flac"
	}
	if bytes.HasPrefix(head, []byte("OggS")) {
		if ext == ".ogv" {
			return "blob", "video/ogg"
		}
		return "audio", "audio/ogg"
	}
	if len(head) >= 8 && string(head[4:8]) == "ftyp" {
		if ext == ".m4a" {
			return "audio", "audio/mp4"
		}
		if ext == ".mov" || (len(head) >= 12 && string(head[8:12]) == "qt  ") {
			return "blob", "video/quicktime"
		}
		return "blob", "video/mp4"
	}
	if bytes.HasPrefix(head, []byte{0x1a, 0x45, 0xdf, 0xa3}) {
		if ext == ".weba" {
			return "audio", "audio/webm"
		}
		return "blob", "video/webm"
	}
	detected := strings.ToLower(strings.TrimSpace(strings.Split(http.DetectContentType(head), ";")[0]))
	if detected == "audio/wave" || detected == "audio/x-wav" {
		return "audio", "audio/wav"
	}
	if strings.HasPrefix(detected, "audio/") {
		return "audio", detected
	}
	if strings.HasPrefix(detected, "video/") {
		return "blob", detected
	}
	if isPlainText(head) {
		return "", ""
	}
	// Trim up to 3 trailing bytes in case a 512-byte head splits a multi-byte UTF-8 rune.
	for trim := 1; trim <= 3 && len(head) > trim; trim++ {
		if utf8.Valid(head[:len(head)-trim]) && isPlainText(head[:len(head)-trim]) {
			return "", ""
		}
	}
	switch ext {
	case ".mp3":
		return "audio", "audio/mpeg"
	case ".wav":
		return "audio", "audio/wav"
	case ".ogg", ".opus", ".oga":
		return "audio", "audio/ogg"
	case ".m4a":
		return "audio", "audio/mp4"
	case ".aac":
		return "audio", "audio/aac"
	case ".flac":
		return "audio", "audio/flac"
	case ".weba":
		return "audio", "audio/webm"
	case ".mp4":
		return "blob", "video/mp4"
	case ".webm":
		return "blob", "video/webm"
	case ".mov":
		return "blob", "video/quicktime"
	}
	return "", ""
}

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
			if mime == "image/png" || mime == "image/jpeg" || ((mime == "image/gif" || mime == "image/webp") && info.Audio) {
				embeddedTotal += len(data)
				blocks = append(blocks, acp.PromptBlock{Type: "image", Data: base64.StdEncoding.EncodeToString(data), MimeType: mime, URI: uri})
			} else if mime == "image/gif" || mime == "image/webp" {
				pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
			} else {
				return nil, nil, errors.New("select a PNG or JPEG image")
			}
		} else {
			remaining := maxEmbeddedTotalBytes - embeddedTotal
			textLimit := min(remaining, maxEmbeddedTextBytes)
			mediaLimit := min(remaining, maxInlineMediaBytes)
			var head [512]byte
			hn, headErr := io.ReadFull(f, head[:])
			if headErr != nil && !errors.Is(headErr, io.EOF) && !errors.Is(headErr, io.ErrUnexpectedEOF) {
				_ = f.Close()
				return nil, nil, errors.New("attachment is not readable")
			}
			if hn == 0 {
				_ = f.Close()
				return nil, nil, errors.New("attachment is empty or exceeds the size limit")
			}
			headSlice := head[:hn]
			mediaKind, mediaMIME := detectMultimodalMIME(path, headSlice)
			data := bytes.Clone(headSlice)
			if info.Audio && mediaKind != "" && stat.Size() <= int64(mediaLimit) && (mediaKind == "audio" || info.EmbeddedContext) {
				rest, readErr := io.ReadAll(io.LimitReader(f, int64(mediaLimit-hn)+1))
				closeErr := f.Close()
				if readErr != nil || closeErr != nil {
					return nil, nil, errors.New("attachment is not readable")
				}
				data = append(data, rest...)
				if len(data) <= mediaLimit {
					embeddedTotal += len(data)
					encoded := base64.StdEncoding.EncodeToString(data)
					if mediaKind == "audio" {
						blocks = append(blocks, acp.PromptBlock{Type: "audio", Data: encoded, MimeType: mediaMIME, URI: uri})
					} else {
						blocks = append(blocks, acp.PromptBlock{Type: "resource", Resource: &acp.PromptResource{URI: uri, MimeType: mediaMIME, Blob: encoded}})
					}
				} else {
					pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
				}
			} else if mediaKind == "" && stat.Size() <= int64(textLimit) {
				rest, readErr := io.ReadAll(io.LimitReader(f, int64(textLimit-hn)+1))
				closeErr := f.Close()
				if readErr != nil || closeErr != nil {
					return nil, nil, errors.New("attachment is not readable")
				}
				data = append(data, rest...)
				if len(data) <= textLimit && isPlainText(data) {
					embeddedTotal += len(data)
					blocks = append(blocks, acp.PromptBlock{Type: "resource", Resource: &acp.PromptResource{URI: uri, MimeType: "text/plain", Text: string(data)}})
				} else {
					pathRefs = append(pathRefs, map[string]string{"name": filepath.Base(path), "path": path})
				}
			} else {
				_ = f.Close()
				// Oversized or non-media binary files are passed by host path so Antigravity can inspect them with read_file.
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
