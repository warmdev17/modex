package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrepareUserContentFileSizeCaps(t *testing.T) {
	root := t.TempDir()
	okFile := filepath.Join(root, "screen-recording.mp4")
	if err := os.WriteFile(okFile, []byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p'}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(okFile, 25*1024*1024); err != nil {
		t.Fatal(err)
	}
	okRaw, _ := json.Marshal([]map[string]string{{"path": okFile, "kind": "file"}})
	blocks, meta, err := prepareUserContent("check video", okRaw)
	if err != nil {
		t.Fatalf("expected 25 MiB path-ref file to pass, got %v", err)
	}
	if len(meta) != 1 || meta[0].Kind != "file" {
		t.Fatalf("unexpected attachment meta: %+v", meta)
	}
	encoded, _ := json.Marshal(blocks)
	if !strings.Contains(string(encoded), "Attached files on host") || !strings.Contains(string(encoded), "screen-recording.mp4") {
		t.Fatalf("expected path reference block, got %s", encoded)
	}

	overFile := filepath.Join(root, "too-big.mp4")
	if err := os.WriteFile(overFile, []byte{0x00}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(overFile, maxAttachmentFileSize+1); err != nil {
		t.Fatal(err)
	}
	overRaw, _ := json.Marshal([]map[string]string{{"path": overFile, "kind": "file"}})
	if _, _, err := prepareUserContent("too big", overRaw); err == nil {
		t.Fatal("expected >100 MiB file to be rejected")
	}

	overImg := filepath.Join(root, "huge.png")
	if err := os.WriteFile(overImg, []byte("\x89PNG\r\n\x1a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(overImg, maxEmbeddedTotalBytes+1); err != nil {
		t.Fatal(err)
	}
	overImgRaw, _ := json.Marshal([]map[string]string{{"path": overImg, "kind": "image"}})
	if _, _, err := prepareUserContent("big img", overImgRaw); err == nil {
		t.Fatal("expected >8 MiB image to be rejected")
	}
}
