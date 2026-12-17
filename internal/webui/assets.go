package webui

import (
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
)

func resolveAssetsDir(explicit, workspace string) string {
	candidates := make([]string, 0, 5)
	if v := strings.TrimSpace(explicit); v != "" {
		candidates = append(candidates, v)
	}
	if v := strings.TrimSpace(os.Getenv("MODEX_UI_ASSETS_DIR")); v != "" {
		candidates = append(candidates, v)
	}
	if exe, err := os.Executable(); err == nil {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates, filepath.Join(exeDir, "..", "share", "modex", "ui"))
	}
	if home, err := os.UserHomeDir(); err == nil && strings.TrimSpace(home) != "" {
		candidates = append(candidates, filepath.Join(home, ".local", "share", "modex", "ui"))
	}
	if strings.TrimSpace(workspace) != "" {
		candidates = append(candidates, filepath.Join(workspace, "desktop", "dist"))
	}
	if cwd, err := os.Getwd(); err == nil && strings.TrimSpace(cwd) != "" {
		candidates = append(candidates, filepath.Join(cwd, "desktop", "dist"))
	}

	for _, cand := range candidates {
		clean := filepath.Clean(cand)
		info, err := os.Stat(filepath.Join(clean, "index.html"))
		if err == nil && !info.IsDir() {
			return clean
		}
	}
	return ""
}

func resolveAssetsFS(explicit, workspace string) (fs.FS, string) {
	if dir := resolveAssetsDir(explicit, workspace); dir != "" {
		return os.DirFS(dir), dir
	}
	if embeddedWebUIAssets != nil {
		if info, err := fs.Stat(embeddedWebUIAssets, "index.html"); err == nil && !info.IsDir() {
			return embeddedWebUIAssets, "<embedded>"
		}
	}
	return nil, ""
}

func (s *Server) handleAssets(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		http.NotFound(w, r)
		return
	}
	if s.assetsFS == nil {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(fallbackAssetsHTML))
		return
	}

	cleanURLPath := path.Clean("/" + r.URL.Path)
	rel := strings.TrimPrefix(cleanURLPath, "/")
	if rel == "" {
		rel = "index.html"
	}

	info, err := fs.Stat(s.assetsFS, rel)
	if err == nil && !info.IsDir() {
		if rel == "index.html" {
			w.Header().Set("Cache-Control", "no-store")
		}
		http.ServeFileFS(w, r, s.assetsFS, rel)
		return
	}

	// SPA route fallback to index.html for extensionless navigation routes; 404 for missing assets.
	if strings.Contains(path.Base(rel), ".") {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.ServeFileFS(w, r, s.assetsFS, "index.html")
}

const fallbackAssetsHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width,initial-scale=1" />
<title>Modex UI</title>
<style>
  body { margin:0; font-family: system-ui, -apple-system, sans-serif; background:#1E1E2E; color:#CDD6F4; display:grid; place-items:center; min-height:100vh; }
  .card { max-width:520px; background:#181825; border:1px solid #45475A; border-radius:12px; padding:24px; }
  h1 { margin:0 0 8px; font-size:16px; font-weight:600; }
  p { margin:0 0 12px; color:#BAC2DE; font-size:14px; line-height:1.5; }
  code { font-family: monospace; background:#11111B; padding:2px 6px; border-radius:6px; color:#A6E3A1; }
</style>
</head>
<body>
  <div class="card">
    <h1>Modex UI assets not built yet</h1>
    <p>Build the desktop web bundle and pass <code>--assets-dir desktop/dist</code> or install it into <code>~/.local/share/modex/ui</code>.</p>
    <p><code>pnpm --dir desktop build</code></p>
  </div>
</body>
</html>
`
