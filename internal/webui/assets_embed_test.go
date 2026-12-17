//go:build embed_webui

package webui

import (
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedWebUIAssetsPresent(t *testing.T) {
	if embeddedWebUIAssets == nil {
		t.Fatal("expected non-nil embeddedWebUIAssets when built with -tags embed_webui")
	}
	data, err := fs.ReadFile(embeddedWebUIAssets, "index.html")
	if err != nil {
		t.Fatalf("failed reading embedded index.html: %v", err)
	}
	if !strings.Contains(string(data), `<div id="root">`) {
		t.Fatalf("embedded index.html missing React root mount: %q", string(data))
	}
}
