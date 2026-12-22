package runtime

import (
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func testRuntimeAbsPath(elem ...string) string {
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	return filepath.Join(append([]string{root}, elem...)...)
}

func TestParseAndLowerMultimodalInputParts(t *testing.T) {
	previewPath := testRuntimeAbsPath("tmp", "preview.png")
	specPath := testRuntimeAbsPath("tmp", "spec.md")
	badFilePath := testRuntimeAbsPath("tmp", "a.txt")
	manyFilePath := testRuntimeAbsPath("tmp", "file.txt")
	partsRaw, _ := json.Marshal([]map[string]any{
		{"type": "text", "text": "Fix this button alignment"},
		{
			"type":     "annotation",
			"kind":     "live",
			"path":     previewPath,
			"url":      "http://127.0.0.1:5173/dashboard",
			"viewport": "390x844",
			"bounds":   map[string]any{"x": 0.1, "y": 0.2, "w": 0.5, "h": 0.15},
			"text":     "Too close to notch",
		},
		{
			"type":     "annotation",
			"kind":     "reference",
			"path":     previewPath,
			"url":      "https://linear.app/features",
			"viewport": "1280x800 (desktop)",
			"bounds":   map[string]any{"x": 0.2, "y": 0.1, "w": 0.4, "h": 0.2},
			"text":     "External UI design reference",
		},
		{"type": "voice_note", "transcript": "Make it 16dp padding like the header"},
		{"type": "file_attachment", "path": specPath, "kind": "file"},
	})
	raw := map[string]json.RawMessage{
		"parts": partsRaw,
	}
	parts, hasParts, err := ParsePromptInput(raw)
	if err != nil || !hasParts || len(parts) != 5 {
		t.Fatalf("ParsePromptInput failed: has=%v len=%d err=%v", hasParts, len(parts), err)
	}
	text, attachments, refs := LowerPartsToLegacy(parts)
	if !strings.Contains(text, "Fix this button alignment") ||
		!strings.Contains(text, "url=http://127.0.0.1:5173/dashboard") ||
		!strings.Contains(text, "[UI Reference annotation url=https://linear.app/features") ||
		!strings.Contains(text, "Too close to notch") ||
		!strings.Contains(text, "0.10,0.20,0.50,0.15") ||
		!strings.Contains(text, "Make it 16dp padding") {
		t.Fatalf("lowered text missing annotation/voice content: %q", text)
	}
	if len(attachments) != 3 || attachments[0]["kind"] != "image" || attachments[1]["kind"] != "image" || attachments[2]["kind"] != "file" {
		t.Fatalf("unexpected lowered attachments: %#v", attachments)
	}
	if len(refs) != 0 {
		t.Fatalf("expected 0 refs, got %d", len(refs))
	}

	// Reject out-of-range bounds, relative paths, control chars, invalid kinds, empty annotation/voice, and >32 attachments.
	badExec, _ := json.Marshal([]map[string]any{{"type": "file_attachment", "path": badFilePath, "kind": "executable"}})
	for _, bad := range []string{
		`[{"type":"annotation","kind":"evil","text":"bad-kind"}]`,
		`[{"type":"annotation","bounds":{"x":0.9,"y":0.1,"w":0.5,"h":0.2},"text":"oob"}]`,
		`[{"type":"annotation","bounds":{"x":0,"y":0,"w":1.0001,"h":0.2},"text":"wide"}]`,
		`[{"type":"annotation","viewport":"390x844\tbad","text":"ctrl"}]`,
		`[{"type":"annotation","url":"http://127.0.0.1:5173\nbad","text":"ctrl-url"}]`,
		`[{"type":"annotation","url":"http://127.0.0.1:5173"}]`,
		`[{"type":"annotation","url":"http://127.0.0.1:5173/` + strings.Repeat("a", 512) + `","text":"long"}]`,
		`[{"type":"annotation"}]`,
		`[{"type":"voice_note"}]`,
		string(badExec),
		`[{"type":"file_attachment","path":"relative/file.txt"}]`,
		`[{"type":"unknown_part"}]`,
	} {
		if _, _, err := ParsePromptInput(map[string]json.RawMessage{"parts": json.RawMessage(bad)}); err == nil {
			t.Fatalf("expected error for invalid parts %s", bad)
		}
	}
	var many []InputPart
	for i := 0; i < maxLoweredFiles+1; i++ {
		many = append(many, InputPart{Type: "file_attachment", Path: manyFilePath})
	}
	manyRaw, _ := json.Marshal(many)
	if _, _, err := ParsePromptInput(map[string]json.RawMessage{"parts": manyRaw}); err == nil {
		t.Fatal("expected error when attachment parts exceed maxLoweredFiles")
	}

	// Windows SFTP realpath normalization (/C:/...) must be accepted cleanly on GOOS=windows.
	if got := normalizePartPathForOS("windows", "/C:/Users/dev/preview.png"); got != "C:/Users/dev/preview.png" {
		t.Fatalf("unexpected Windows SFTP normalization: %q", got)
	}
	if !validPartPathForOS("windows", "/C:/Users/dev/preview.png") {
		t.Fatal("expected Windows SFTP leading-slash path valid")
	}
	if validPartPathForOS("windows", "relative/preview.png") {
		t.Fatal("expected relative Windows path rejected")
	}
}
