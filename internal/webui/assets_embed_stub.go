//go:build !embed_webui

package webui

import "io/fs"

// embeddedWebUIAssets is nil when built without -tags embed_webui so normal
// Go builds and tests do not require Node/pnpm frontend artifacts on disk.
var embeddedWebUIAssets fs.FS
