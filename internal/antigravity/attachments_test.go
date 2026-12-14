package antigravity

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/acp"
)

func TestAttachmentValidationAndNativeShapes(t *testing.T) {
	root := t.TempDir()
	text := filepath.Join(root, "note #1.txt")
	image := filepath.Join(root, "image.png")
	video := filepath.Join(root, "Record_2026.mp4")
	large := filepath.Join(root, "large.txt")
	video25 := filepath.Join(root, "large_clip.mp4")
	huge := filepath.Join(root, "huge.mp4")
	empty := filepath.Join(root, "empty.txt")
	for path, data := range map[string][]byte{
		text:  []byte("note"),
		image: []byte("\x89PNG\r\n\x1a\nexample"),
		video: append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, make([]byte, 300*1024)...),
		large: []byte(strings.Repeat("x", 256*1024+1)),
		empty: {},
	} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(video25, []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p'}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(video25, 25*1024*1024); err != nil {
		t.Fatal(err)
	}
	hf, err := os.OpenFile(huge, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := hf.Truncate(maxAttachmentFileSize + 1); err != nil {
		hf.Close()
		t.Fatal(err)
	}
	hf.Close()
	raw := func(path, kind string) json.RawMessage {
		b, _ := json.Marshal([]map[string]string{{"path": path, "kind": kind}})
		return b
	}
	capabilities := acp.Info{Image: true, EmbeddedContext: true}
	for _, tc := range []struct {
		name       string
		path, kind string
		info       acp.Info
	}{
		{"unsupported image", image, "image", acp.Info{}}, {"unsupported text", text, "file", acp.Info{}}, {"wrong MIME", text, "image", capabilities}, {"over 100 MiB", huge, "file", capabilities}, {"empty", empty, "file", capabilities}, {"directory", root, "file", capabilities}, {"relative", "relative", "file", capabilities},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := prepareAttachments(raw(tc.path, tc.kind), tc.info); err == nil || strings.Contains(err.Error(), tc.path) {
				t.Fatalf("expected private rejection, got %v", err)
			}
		})
	}
	blocks, meta, err := prepareAttachments(raw(image, "image"), capabilities)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(blocks)
	if !strings.Contains(string(b), `"type":"image"`) || !strings.Contains(string(b), `"mimeType":"image/png"`) || len(meta) != 1 || meta[0].Name != "image.png" {
		t.Fatalf("blocks=%s metadata=%v", b, meta)
	}
	// Videos (up to 100 MiB) and >256 KiB files pass through as JSON host-path references for native read_file.
	for _, filePath := range []string{video, large, video25} {
		vBlocks, vMeta, vErr := prepareAttachments(raw(filePath, "file"), capabilities)
		if vErr != nil {
			t.Fatalf("expected %s to succeed, got %v", filepath.Base(filePath), vErr)
		}
		if len(vBlocks) != 1 || vBlocks[0].Type != "text" || !strings.Contains(vBlocks[0].Text, "Attached files selected by the user (JSON paths):\n") || !strings.Contains(vBlocks[0].Text, filepath.Base(filePath)) {
			t.Fatalf("unexpected path-ref block for %s: %+v", filePath, vBlocks)
		}
		if len(vMeta) != 1 || vMeta[0].Name != filepath.Base(filePath) || vMeta[0].Kind != "file" {
			t.Fatalf("unexpected metadata for %s: %+v", filePath, vMeta)
		}
	}
}
func TestReplayOnlyLocalFileURIs(t *testing.T) {
	for _, uri := range []string{"https://example.com/a", "file://remote/tmp/a", "file:///tmp/a?x=1", "file:///tmp/a%00b", "file:relative"} {
		if a := replayAttachment(uri, "text/plain"); a != nil {
			t.Fatalf("accepted %q", uri)
		}
	}
	uri, wantPath := "file:///tmp/note%20%231.txt", "/tmp/note #1.txt"
	if runtime.GOOS == "windows" {
		uri, wantPath = "file:///C:/tmp/note%20%231.txt", "/C:/tmp/note #1.txt"
	}
	a := replayAttachment(uri, "text/plain")
	if a == nil || a.Path != wantPath || a.Kind != "file" {
		t.Fatalf("projection: %+v", a)
	}
}

func TestAttachmentCountAndAggregateSizeLimits(t *testing.T) {
	root := t.TempDir()
	image := func(name string, size int) string {
		t.Helper()
		path := filepath.Join(root, name)
		data := make([]byte, size)
		copy(data, "\x89PNG\r\n\x1a\n")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := image("first.png", 4*1024*1024)
	exact := image("exact.png", 4*1024*1024)
	over := image("over.png", 4*1024*1024+1)
	small := image("small.png", 8)
	encode := func(paths ...string) json.RawMessage {
		entries := make([]map[string]string, 0, len(paths))
		for _, path := range paths {
			entries = append(entries, map[string]string{"path": path, "kind": "image"})
		}
		raw, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		return raw
	}
	for _, tc := range []struct {
		name      string
		paths     []string
		wantError bool
	}{
		{"exact 8 MiB", []string{first, exact}, false},
		{"over 8 MiB", []string{first, over}, true},
		{"eight files", []string{small, small, small, small, small, small, small, small}, false},
		{"nine files", []string{small, small, small, small, small, small, small, small, small}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			blocks, metadata, err := prepareAttachments(encode(tc.paths...), acp.Info{Image: true})
			if (err != nil) != tc.wantError {
				t.Fatalf("error = %v", err)
			}
			if err == nil && (len(blocks) != len(tc.paths) || len(metadata) != len(tc.paths)) {
				t.Fatalf("blocks=%d metadata=%d", len(blocks), len(metadata))
			}
		})
	}
}

func TestPrepareMultimodal1530AudioPDFVideoWebPAndUTF8Boundary(t *testing.T) {
	root := t.TempDir()
	mp3 := filepath.Join(root, "voice.mp3")
	pdf := filepath.Join(root, "spec.pdf")
	mp4Small := filepath.Join(root, "clip.mp4")
	mp4Large := filepath.Join(root, "big.mp4")
	webp := filepath.Join(root, "anim.webp")
	utf8Split := filepath.Join(root, "vietnamese.txt")

	_ = os.WriteFile(mp3, append([]byte("ID3\x03\x00"), make([]byte, 32)...), 0600)
	_ = os.WriteFile(pdf, []byte("%PDF-1.4\n1 0 obj\n<<>>\nendobj\n"), 0600)
	_ = os.WriteFile(mp4Small, append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, make([]byte, 256)...), 0600)
	_ = os.WriteFile(mp4Large, []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'm', 'p', '4', '2'}, 0600)
	_ = os.Truncate(mp4Large, maxInlineMediaBytes+1024)
	// Minimal WebP RIFF header
	webpBytes := append([]byte("RIFF\x1a\x00\x00\x00WEBPVP8 "), make([]byte, 16)...)
	_ = os.WriteFile(webp, webpBytes, 0600)
	// Place a 3-byte UTF-8 rune ("ữ" = 0xE1 0xBB 0xAF) straddling byte 512.
	splitBuf := append([]byte(strings.Repeat("a", 511)), []byte("ữ cuối")...)
	_ = os.WriteFile(utf8Split, splitBuf, 0600)

	info := acp.Info{Image: true, Audio: true, EmbeddedContext: true}
	raw := func(path, kind string) json.RawMessage {
		b, _ := json.Marshal([]map[string]string{{"path": path, "kind": kind}})
		return b
	}

	bAudio, _, err := prepareAttachments(raw(mp3, "file"), info)
	if err != nil || len(bAudio) != 1 || bAudio[0].Type != "audio" || bAudio[0].MimeType != "audio/mpeg" || bAudio[0].Data == "" {
		t.Fatalf("expected inline audio block, got %+v err=%v", bAudio, err)
	}
	bPDF, _, err := prepareAttachments(raw(pdf, "file"), info)
	if err != nil || len(bPDF) != 1 || bPDF[0].Type != "resource" || bPDF[0].Resource == nil || bPDF[0].Resource.MimeType != "application/pdf" || bPDF[0].Resource.Blob == "" || bPDF[0].Resource.Text != "" {
		t.Fatalf("expected inline pdf resource blob, got %+v err=%v", bPDF, err)
	}
	bVid, _, err := prepareAttachments(raw(mp4Small, "file"), info)
	if err != nil || len(bVid) != 1 || bVid[0].Type != "resource" || bVid[0].Resource == nil || bVid[0].Resource.MimeType != "video/mp4" || bVid[0].Resource.Blob == "" {
		t.Fatalf("expected inline video resource blob, got %+v err=%v", bVid, err)
	}
	bLarge, _, err := prepareAttachments(raw(mp4Large, "file"), info)
	if err != nil || len(bLarge) != 1 || bLarge[0].Type != "text" || !strings.Contains(bLarge[0].Text, "big.mp4") {
		t.Fatalf("expected >6 MiB mp4 fallback to host-path JSON ref, got %+v err=%v", bLarge, err)
	}
	bWebp, _, err := prepareAttachments(raw(webp, "image"), info)
	if err != nil || len(bWebp) != 1 || bWebp[0].Type != "image" || bWebp[0].MimeType != "image/webp" {
		t.Fatalf("expected inline webp image block, got %+v err=%v", bWebp, err)
	}
	bTxt, _, err := prepareAttachments(raw(utf8Split, "file"), info)
	if err != nil || len(bTxt) != 1 || bTxt[0].Type != "resource" || bTxt[0].Resource == nil || bTxt[0].Resource.MimeType != "text/plain" || bTxt[0].Resource.Text != string(splitBuf) {
		t.Fatalf("expected split-UTF8 text file inline resource, got %+v err=%v", bTxt, err)
	}
	webpURI := "file:///tmp/photo.webp"
	if runtime.GOOS == "windows" {
		webpURI = "file:///C:/tmp/photo.webp"
	}
	if rep := replayAttachment(webpURI, "image/webp"); rep == nil || rep.Kind != "image" {
		t.Fatalf("expected webp replay kind=image, got %+v", rep)
	}
}
