package webui

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func newFilesTestServer(t *testing.T, wsDir string, stateDir string) *Server {
	t.Helper()
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	fakeHub := newFakeHubConn("inst-files")
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  filepath.Join(t.TempDir(), "cfg"),
		Workspace:  wsDir,
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return fakeHub, supervisor.Endpoint{}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	go func() { _ = srv.Serve() }()
	t.Cleanup(srv.Close)
	return srv
}

func TestWorkspaceFileAndMediaTicketFlows(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "repo")
	outsideDir := filepath.Join(base, "outside")
	stateDir := filepath.Join(base, "state")
	if err := os.MkdirAll(filepath.Join(wsDir, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wsDir, "src", "hello.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// > 1 MiB code file for truncation test.
	bigContent := strings.Repeat("var x = 1\n", 120000)
	if err := os.WriteFile(filepath.Join(wsDir, "big.js"), []byte(bigContent), 0o600); err != nil {
		t.Fatal(err)
	}
	// Synthetic MP4 bytes (ISO BMFF ftyp header + filler).
	mp4Bytes := append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, bytes.Repeat([]byte("A"), 200)...)
	if err := os.WriteFile(filepath.Join(wsDir, "demo.mp4"), mp4Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// SVG file (returned as code + svg_previewable, served sandboxed via media ticket).
	svgBytes := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 10 10"><rect width="10" height="10"/></svg>`)
	if err := os.WriteFile(filepath.Join(wsDir, "icon.svg"), svgBytes, 0o600); err != nil {
		t.Fatal(err)
	}
	// Secret outside workspace + symlink escape inside workspace.
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("top-secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(wsDir, "leak.txt"))

	// Attachment code & video files.
	attDir := filepath.Join(stateDir, "ui-attachments")
	if err := hoststate.EnsurePrivateDir(attDir); err != nil {
		t.Fatal(err)
	}
	attCodePath := filepath.Join(attDir, "notes.sh")
	if err := os.WriteFile(attCodePath, []byte("echo hi\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	srv := newFilesTestServer(t, wsDir, stateDir)
	info := srv.Startup()

	// 1. Unauthenticated rejected.
	resp, err := http.Get(info.URL + "/api/workspace/file?workspace=" + url.QueryEscape(wsDir) + "&path=src/hello.go")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth, got %d", resp.StatusCode)
	}

	// 2. Valid code read.
	resp = authedReq(t, http.MethodGet, info.URL+"/api/workspace/file?workspace="+url.QueryEscape(wsDir)+"&path=src/hello.go", info.Token, nil)
	var codeOut filePreviewResponse
	_ = json.NewDecoder(resp.Body).Decode(&codeOut)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || codeOut.Kind != "code" || codeOut.Language != "go" || !strings.Contains(codeOut.Content, "package main") || codeOut.Truncated {
		t.Fatalf("unexpected code preview: status=%d out=%+v", resp.StatusCode, codeOut)
	}

	// 3. Large code file truncated cleanly at 1 MiB.
	resp = authedReq(t, http.MethodGet, info.URL+"/api/workspace/file?workspace="+url.QueryEscape(wsDir)+"&path=big.js", info.Token, nil)
	var bigOut filePreviewResponse
	_ = json.NewDecoder(resp.Body).Decode(&bigOut)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bigOut.Truncated || len(bigOut.Content) != maxCodePreviewBytes || bigOut.Size != int64(len(bigContent)) {
		t.Fatalf("unexpected truncated response: status=%d trunc=%v len=%d size=%d", resp.StatusCode, bigOut.Truncated, len(bigOut.Content), bigOut.Size)
	}

	// 4. Unauthorized workspace, traversal, and symlink escape -> 403.
	for _, tc := range []struct {
		name string
		ws   string
		path string
	}{
		{"outside-workspace", outsideDir, "secret.txt"},
		{"traversal", wsDir, "../outside/secret.txt"},
		{"symlink-escape", wsDir, "leak.txt"},
	} {
		r := authedReq(t, http.MethodGet, info.URL+"/api/workspace/file?workspace="+url.QueryEscape(tc.ws)+"&path="+url.QueryEscape(tc.path), info.Token, nil)
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Errorf("%s: expected 403, got %d", tc.name, r.StatusCode)
		}
	}

	// 5. SVG meta returns code + svg_previewable; media ticket serves sandboxed CSP.
	resp = authedReq(t, http.MethodGet, info.URL+"/api/workspace/file?workspace="+url.QueryEscape(wsDir)+"&path=icon.svg", info.Token, nil)
	var svgMeta filePreviewResponse
	_ = json.NewDecoder(resp.Body).Decode(&svgMeta)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || svgMeta.Kind != "code" || !svgMeta.SVGPreviewable {
		t.Fatalf("unexpected SVG meta: status=%d out=%+v", resp.StatusCode, svgMeta)
	}
	resp = authedReq(t, http.MethodPost, info.URL+"/api/media-ticket", info.Token, map[string]string{
		"source":    "workspace",
		"workspace": wsDir,
		"path":      "icon.svg",
	})
	var svgTicket struct {
		URL string `json:"url"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&svgTicket)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || svgTicket.URL == "" {
		t.Fatalf("svg media ticket failed: %d", resp.StatusCode)
	}
	resp, err = http.Get(info.URL + svgTicket.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("expected sandbox CSP on SVG media ticket, status=%d csp=%q", resp.StatusCode, resp.Header.Get("Content-Security-Policy"))
	}

	// 6. Non-media code file rejected for media ticket (415).
	resp = authedReq(t, http.MethodPost, info.URL+"/api/media-ticket", info.Token, map[string]string{
		"source":    "workspace",
		"workspace": wsDir,
		"path":      "src/hello.go",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for non-media ticket, got %d", resp.StatusCode)
	}

	// 7. Video MP4 ticket + HTTP Range 206 Partial Content.
	resp = authedReq(t, http.MethodPost, info.URL+"/api/media-ticket", info.Token, map[string]string{
		"source":    "workspace",
		"workspace": wsDir,
		"path":      "demo.mp4",
	})
	var vidTicket struct {
		Ticket string `json:"ticket"`
		URL    string `json:"url"`
		MIME   string `json:"mime"`
		Kind   string `json:"kind"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&vidTicket)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || vidTicket.Kind != "video" || vidTicket.MIME != "video/mp4" {
		t.Fatalf("unexpected video ticket: status=%d out=%+v", resp.StatusCode, vidTicket)
	}
	rangeReq, _ := http.NewRequest(http.MethodGet, info.URL+vidTicket.URL, nil)
	rangeReq.Header.Set("Range", "bytes=0-15")
	resp, err = http.DefaultClient.Do(rangeReq)
	if err != nil {
		t.Fatal(err)
	}
	rangeBody, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusPartialContent || len(rangeBody) != 16 || !strings.HasPrefix(resp.Header.Get("Content-Range"), "bytes 0-15/") {
		t.Fatalf("expected 206 partial content (16B), got status=%d len=%d range=%q", resp.StatusCode, len(rangeBody), resp.Header.Get("Content-Range"))
	}

	// 8. HostGen bump invalidates existing media ticket.
	srv.hubMu.Lock()
	srv.hostGen++
	srv.clearMediaTickets()
	srv.hubMu.Unlock()
	resp, err = http.Get(info.URL + vidTicket.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after hostGen bump, got %d", resp.StatusCode)
	}

	// 9. Attachment code metadata endpoint.
	resp = authedReq(t, http.MethodGet, info.URL+"/api/attachment-file?path="+url.QueryEscape(attCodePath), info.Token, nil)
	var attOut filePreviewResponse
	_ = json.NewDecoder(resp.Body).Decode(&attOut)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || attOut.Kind != "code" || attOut.Language != "bash" || attOut.Content != "echo hi\n" {
		t.Fatalf("unexpected attachment-file response: status=%d out=%+v", resp.StatusCode, attOut)
	}
	// Remote path traversal rejected even when local.
	_ = remotehub.ErrForbiddenPath
	resp = authedReq(t, http.MethodGet, info.URL+"/api/attachment-file?path="+url.QueryEscape(outsideFile), info.Token, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for outside attachment path, got %d", resp.StatusCode)
	}
}

type countingRemoteHubConn struct {
	*fakeRemoteHubConn
	mu    sync.Mutex
	reads int
}

func (c *countingRemoteHubConn) ReadAttachment(ctx context.Context, reqPath string, maxBytes int64) ([]byte, error) {
	c.mu.Lock()
	c.reads++
	c.mu.Unlock()
	return c.fakeRemoteHubConn.ReadAttachment(ctx, reqPath, maxBytes)
}

func (c *countingRemoteHubConn) readCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reads
}

func TestRemoteAttachmentMediaTicketCachesPrefetch(t *testing.T) {
	remote := &countingRemoteHubConn{
		fakeRemoteHubConn: newFakeRemoteHubConn("inst-remote", "ssh"),
	}
	attPath := `C:\Users\warmdev\.local\state\modex-phone\attachments\pic.png`
	pngBytes := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01")
	remote.files[attPath] = pngBytes

	srv := &Server{
		activeHostID: "remote-1",
		hub:          remote,
		hostGen:      7,
		mediaTickets: make(map[string]mediaTicket),
	}

	body, _ := json.Marshal(map[string]string{
		"source": "attachment",
		"path":   attPath,
	})
	req := httptest.NewRequest(http.MethodPost, "/api/media-ticket", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	srv.handleCreateMediaTicket(rec, req)
	var ticket struct {
		Ticket string `json:"ticket"`
		URL    string `json:"url"`
	}
	if err := json.NewDecoder(rec.Body).Decode(&ticket); err != nil {
		t.Fatalf("status=%d decode err=%v body=%q", rec.Code, err, rec.Body.String())
	}
	if rec.Code != http.StatusOK || ticket.Ticket == "" {
		t.Fatalf("expected 200 ticket, got status=%d ticket=%+v", rec.Code, ticket)
	}
	if got := remote.readCount(); got != 1 {
		t.Fatalf("expected 1 remote read after ticket creation, got %d", got)
	}

	serveReq := httptest.NewRequest(http.MethodGet, ticket.URL, nil)
	serveReq.SetPathValue("ticket", ticket.Ticket)
	serveRec := httptest.NewRecorder()
	srv.handleServeMediaTicket(serveRec, serveReq)
	if serveRec.Code != http.StatusOK || !bytes.Equal(serveRec.Body.Bytes(), pngBytes) {
		t.Fatalf("expected served png bytes, status=%d len=%d", serveRec.Code, serveRec.Body.Len())
	}
	if got := remote.readCount(); got != 1 {
		t.Fatalf("expected cached media serve without re-reading attachment, got %d reads", got)
	}

	// Advancing hostGen invalidates the cached payload and ticket.
	srv.hubMu.Lock()
	srv.hostGen++
	srv.clearMediaTickets()
	srv.hubMu.Unlock()
	expiredReq := httptest.NewRequest(http.MethodGet, ticket.URL, nil)
	expiredReq.SetPathValue("ticket", ticket.Ticket)
	expiredRec := httptest.NewRecorder()
	srv.handleServeMediaTicket(expiredRec, expiredReq)
	if expiredRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 after hostGen bump, got %d", expiredRec.Code)
	}
}

func TestOpenWorkspaceInEditorFlows(t *testing.T) {
	base := t.TempDir()
	wsDir := filepath.Join(base, "repo")
	outsideDir := filepath.Join(base, "outside")
	stateDir := filepath.Join(base, "state")
	if err := os.MkdirAll(filepath.Join(wsDir, "src"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(wsDir, "src", "main.go")
	if err := os.WriteFile(target, []byte("package main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("nope"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(outsideFile, filepath.Join(wsDir, "escape.txt"))

	var gotPref, gotPath string
	fakeHub := newFakeHubConn("inst-ed")
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		ConfigDir:  filepath.Join(base, "cfg"),
		Workspace:  wsDir,
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return fakeHub, supervisor.Endpoint{}, nil
		},
		OpenEditor: func(pref, path string) (string, error) {
			gotPref = pref
			gotPath = path
			return "cursor", nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve() }()
	defer srv.Close()
	info := srv.Startup()

	// 1. Unauthenticated -> 401.
	body, _ := json.Marshal(map[string]string{"workspace": wsDir, "path": "src/main.go"})
	resp, err := http.Post(info.URL+"/api/workspace/open-editor", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", resp.StatusCode)
	}

	// 2. Outside workspace, traversal, symlink escape -> 403.
	for _, tc := range []struct{ name, ws, p string }{
		{"outside-ws", outsideDir, "secret.txt"},
		{"traversal", wsDir, "../outside/secret.txt"},
		{"symlink", wsDir, "escape.txt"},
	} {
		r := authedReq(t, http.MethodPost, info.URL+"/api/workspace/open-editor", info.Token, map[string]string{
			"workspace": tc.ws,
			"path":      tc.p,
		})
		r.Body.Close()
		if r.StatusCode != http.StatusForbidden {
			t.Errorf("%s: expected 403, got %d", tc.name, r.StatusCode)
		}
	}

	// 3. Valid local open -> 200 with canonical path + preset.
	r := authedReq(t, http.MethodPost, info.URL+"/api/workspace/open-editor", info.Token, map[string]string{
		"workspace": wsDir,
		"path":      "src/main.go",
		"editor":    "cursor",
	})
	var out struct {
		OK     bool   `json:"ok"`
		Editor string `json:"editor"`
		Path   string `json:"path"`
	}
	_ = json.NewDecoder(r.Body).Decode(&out)
	r.Body.Close()
	canonTarget, _ := filepath.EvalSymlinks(target)
	if r.StatusCode != http.StatusOK || !out.OK || out.Editor != "cursor" || gotPref != "cursor" || gotPath != canonTarget {
		t.Fatalf("unexpected open-editor response: status=%d out=%+v got=(%q,%q)", r.StatusCode, out, gotPref, gotPath)
	}

	// 4. Remote active host -> 400.
	srv.hubMu.Lock()
	srv.activeHostID = "remote-1"
	srv.hubMu.Unlock()
	r = authedReq(t, http.MethodPost, info.URL+"/api/workspace/open-editor", info.Token, map[string]string{
		"workspace": wsDir,
		"path":      "src/main.go",
	})
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for remote host, got %d", r.StatusCode)
	}

	// Restore local host for fallback and error-path tests.
	srv.hubMu.Lock()
	srv.activeHostID = ""
	srv.hubMu.Unlock()
	if srv.cfgStore != nil {
		d := srv.cfgStore.LoadDesktop()
		d.Editor = "zed"
		if _, err := srv.cfgStore.SaveDesktop(d); err != nil {
			t.Fatal(err)
		}
	}

	// 5. Omitted and invalid body.Editor fall back to persisted DesktopConfig.Editor.
	for _, tc := range []struct {
		name string
		body map[string]string
	}{
		{"omitted", map[string]string{"workspace": wsDir, "path": "src/main.go"}},
		{"invalid", map[string]string{"workspace": wsDir, "path": "src/main.go", "editor": "rm -rf /"}},
	} {
		gotPref = ""
		r = authedReq(t, http.MethodPost, info.URL+"/api/workspace/open-editor", info.Token, tc.body)
		r.Body.Close()
		if r.StatusCode != http.StatusOK || gotPref != "zed" {
			t.Fatalf("%s: expected 200 with persisted pref zed, got status=%d pref=%q", tc.name, r.StatusCode, gotPref)
		}
	}

	// 6. Malformed JSON -> 400, missing path -> 400, nonexistent file -> 404.
	req, _ := http.NewRequest(http.MethodPost, info.URL+"/api/workspace/open-editor", strings.NewReader("{bad json"))
	req.Header.Set("Authorization", "Bearer "+info.Token)
	req.Header.Set("Content-Type", "application/json")
	r, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for malformed JSON, got %d", r.StatusCode)
	}

	r = authedReq(t, http.MethodPost, info.URL+"/api/workspace/open-editor", info.Token, map[string]string{
		"workspace": wsDir,
	})
	r.Body.Close()
	if r.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing path, got %d", r.StatusCode)
	}

	r = authedReq(t, http.MethodPost, info.URL+"/api/workspace/open-editor", info.Token, map[string]string{
		"workspace": wsDir,
		"path":      "src/does-not-exist.go",
	})
	r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent file, got %d", r.StatusCode)
	}
}
