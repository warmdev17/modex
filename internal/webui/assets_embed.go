//go:build embed_webui

package webui

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var rawEmbeddedWebUI embed.FS

var embeddedWebUIAssets fs.FS

func init() {
	sub, err := fs.Sub(rawEmbeddedWebUI, "dist")
	if err == nil {
		embeddedWebUIAssets = sub
	}
}
