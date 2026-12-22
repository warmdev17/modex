package runtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	maxInputParts     = 64
	maxInputTextBytes = 256 << 10
	maxLoweredFiles   = 32
)

// NormalizedRect locates a circled/highlighted region in normalized [0..1] viewport coordinates.
type NormalizedRect struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
	W float64 `json:"w"`
	H float64 `json:"h"`
}

func (r *NormalizedRect) valid() bool {
	if r == nil {
		return true
	}
	vals := []float64{r.X, r.Y, r.W, r.H}
	for _, v := range vals {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return r.X >= 0 && r.Y >= 0 && r.W > 0 && r.H > 0 &&
		r.W <= 1 && r.H <= 1 &&
		r.X+r.W <= 1.0001 && r.Y+r.H <= 1.0001
}

func hasASCIIControl(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// InputPart is the unified structured prompt element supporting text, files,
// references, visual circle annotations, and voice comments across all runtimes.
type InputPart struct {
	Type       string          `json:"type"`
	Text       string          `json:"text,omitempty"`
	Path       string          `json:"path,omitempty"`
	Kind       string          `json:"kind,omitempty"`
	Ref        json.RawMessage `json:"ref,omitempty"`
	Bounds     *NormalizedRect `json:"bounds,omitempty"`
	Viewport   string          `json:"viewport,omitempty"`
	URL        string          `json:"url,omitempty"`
	Transcript string          `json:"transcript,omitempty"`
	AudioPath  string          `json:"audio_path,omitempty"`
}

func normalizePartPathForOS(goos, p string) string {
	// Android SFTP realpath returns Windows paths with a leading slash (/C:/...).
	if goos == "windows" && len(p) > 3 && p[0] == '/' && p[2] == ':' {
		return p[1:]
	}
	return p
}

func isWindowsAbsPath(p string) bool {
	if len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '/' || p[2] == '\\') {
		return true
	}
	return strings.HasPrefix(p, `\\`)
}

func validPartPathForOS(goos, p string) bool {
	p = normalizePartPathForOS(goos, p)
	if p == "" || len(p) > 32768 || strings.ContainsAny(p, "\r\n\x00") {
		return false
	}
	if goos == "windows" {
		return isWindowsAbsPath(p)
	}
	return filepath.IsAbs(p)
}

func validPartPath(p string) bool {
	return validPartPathForOS(runtime.GOOS, p)
}

// ParsePromptInput parses optional additive `parts` from turn/start or turn/steer params.
// Returns (nil, false, nil) when `parts` is omitted or null.
func ParsePromptInput(params map[string]json.RawMessage) ([]InputPart, bool, error) {
	raw, ok := params["parts"]
	if !ok || len(raw) == 0 || string(raw) == "null" {
		return nil, false, nil
	}
	var parts []InputPart
	if err := json.Unmarshal(raw, &parts); err != nil {
		return nil, true, errors.New("parts must be an array of input parts")
	}
	if len(parts) > maxInputParts {
		return nil, true, errors.New("too many input parts")
	}
	totalText := 0
	attachmentCount := 0
	for i := range parts {
		p := &parts[i]
		switch p.Type {
		case "text":
			totalText += len(p.Text)
		case "file_attachment":
			if !validPartPath(p.Path) {
				return nil, true, errors.New("attachment part path must be an absolute path")
			}
			p.Path = normalizePartPathForOS(runtime.GOOS, p.Path)
			if p.Kind != "" && p.Kind != "file" && p.Kind != "image" {
				return nil, true, errors.New("attachment part kind must be file or image")
			}
			attachmentCount++
		case "image_attachment":
			if !validPartPath(p.Path) {
				return nil, true, errors.New("attachment part path must be an absolute path")
			}
			p.Path = normalizePartPathForOS(runtime.GOOS, p.Path)
			attachmentCount++
		case "reference":
			if len(p.Ref) == 0 || string(p.Ref) == "null" {
				return nil, true, errors.New("reference part requires ref payload")
			}
		case "annotation":
			if p.Path == "" && strings.TrimSpace(p.Text) == "" && p.Bounds == nil {
				return nil, true, errors.New("annotation part requires path, bounds, or text")
			}
			if p.Path != "" {
				if !validPartPath(p.Path) {
					return nil, true, errors.New("annotation path must be an absolute path")
				}
				p.Path = normalizePartPathForOS(runtime.GOOS, p.Path)
				attachmentCount++
			}
			if p.Kind != "" && p.Kind != "live" && p.Kind != "reference" {
				return nil, true, errors.New("annotation part kind must be live or reference")
			}
			if !p.Bounds.valid() {
				return nil, true, errors.New("annotation bounds must be normalized within [0,1]")
			}
			if hasASCIIControl(p.Viewport) || len(p.Viewport) > 64 {
				return nil, true, errors.New("invalid annotation viewport")
			}
			if hasASCIIControl(p.URL) || len(p.URL) > 512 {
				return nil, true, errors.New("invalid annotation url")
			}
			totalText += len(p.Text) + len(p.URL)
		case "voice_note":
			if p.AudioPath == "" && strings.TrimSpace(p.Transcript) == "" && strings.TrimSpace(p.Text) == "" {
				return nil, true, errors.New("voice_note part requires transcript, text, or audio_path")
			}
			if p.AudioPath != "" {
				if !validPartPath(p.AudioPath) {
					return nil, true, errors.New("voice_note audio_path must be an absolute path")
				}
				p.AudioPath = normalizePartPathForOS(runtime.GOOS, p.AudioPath)
				attachmentCount++
			}
			totalText += len(p.Transcript) + len(p.Text)
		default:
			return nil, true, errors.New("unsupported input part type")
		}
		if attachmentCount > maxLoweredFiles {
			return nil, true, errors.New("too many attachment parts")
		}
		if totalText > maxInputTextBytes {
			return nil, true, errors.New("input parts exceed maximum text size")
		}
	}
	return parts, true, nil
}

// LowerPartsToLegacy converts structured multimodal InputParts into the legacy
// {text, attachments, references} prompt shape consumed by current runtime adapters.
func LowerPartsToLegacy(parts []InputPart) (text string, attachments []map[string]any, references []json.RawMessage) {
	var blocks []string
	addAttachment := func(path, kind string) {
		if path == "" || len(attachments) >= maxLoweredFiles {
			return
		}
		if kind == "" {
			kind = "file"
		}
		attachments = append(attachments, map[string]any{"path": path, "kind": kind})
	}
	for _, p := range parts {
		switch p.Type {
		case "text":
			if t := strings.TrimSpace(p.Text); t != "" {
				blocks = append(blocks, t)
			}
		case "file_attachment":
			kind := p.Kind
			if kind == "" {
				kind = "file"
			}
			addAttachment(p.Path, kind)
		case "image_attachment":
			addAttachment(p.Path, "image")
		case "reference":
			if len(p.Ref) > 0 {
				references = append(references, p.Ref)
			}
		case "annotation":
			if p.Path != "" {
				addAttachment(p.Path, "image")
			}
			header := "[Visual annotation"
			if p.Kind == "reference" {
				header = "[UI Reference annotation"
			}
			if pageURL := strings.TrimSpace(p.URL); pageURL != "" {
				header += " url=" + pageURL
			}
			if p.Bounds != nil {
				header += fmt.Sprintf(" region=(%.2f,%.2f,%.2f,%.2f)", p.Bounds.X, p.Bounds.Y, p.Bounds.W, p.Bounds.H)
			}
			if vp := strings.TrimSpace(p.Viewport); vp != "" {
				header += " viewport=" + vp
			}
			header += "]"
			if note := strings.TrimSpace(p.Text); note != "" {
				blocks = append(blocks, header+" "+note)
			} else {
				blocks = append(blocks, header)
			}
		case "voice_note":
			if p.AudioPath != "" {
				addAttachment(p.AudioPath, "file")
			}
			note := strings.TrimSpace(p.Transcript)
			if note == "" {
				note = strings.TrimSpace(p.Text)
			}
			if note != "" {
				blocks = append(blocks, "[Voice note] "+note)
			}
		}
	}
	return strings.Join(blocks, "\n\n"), attachments, references
}
