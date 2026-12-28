package webui

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestIsPublicReferenceAddrAndNormalizeURL(t *testing.T) {
	blocked := []string{
		"0.0.0.0",
		"127.0.0.1",
		"127.0.1.5",
		"10.0.0.1",
		"172.16.0.1",
		"192.168.1.10",
		"169.254.169.254",
		"100.64.0.1",
		"192.0.0.1",
		"192.0.2.1",
		"198.51.100.1",
		"203.0.113.1",
		"198.18.0.1",
		"240.0.0.1",
		"224.0.0.1",
		"::",
		"::1",
		"fe80::1",
		"fc00::1",
		"fd12:3456::1",
		"::ffff:127.0.0.1",
		"::ffff:169.254.169.254",
		"::ffff:10.0.0.1",
		"2001:db8::1",
		"2001::1",
		"64:ff9b::1",
		"64:ff9b:1::1",
		"100::1",
	}
	for _, raw := range blocked {
		addr := netip.MustParseAddr(raw)
		if isPublicReferenceAddr(addr) {
			t.Errorf("expected blocked non-public addr %s", raw)
		}
	}
	allowed := []string{
		"1.1.1.1",
		"8.8.8.8",
		"2606:4700:4700::1111",
	}
	for _, raw := range allowed {
		addr := netip.MustParseAddr(raw)
		if !isPublicReferenceAddr(addr) {
			t.Errorf("expected allowed public addr %s", raw)
		}
	}

	got, err := normalizeReferenceURL("linear.app/features#hero", false)
	if err != nil || got.String() != "https://linear.app/features" {
		t.Fatalf("expected bare domain normalized to https://linear.app/features, got %v err=%v", got, err)
	}
	got2, err := normalizeReferenceURL("HTTPS://Stripe.com:443/pricing?plan=pro", false)
	if err != nil || got2.String() != "https://stripe.com/pricing?plan=pro" {
		t.Fatalf("expected port 443 normalized, got %v err=%v", got2, err)
	}

	badURLs := []string{
		"",
		"http://linear.app",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"data:text/html,hi",
		"https://user:pass@linear.app/",
		"https://localhost/",
		"https://foo.localhost/",
		"https://printer.local/",
		"https://meta.internal/",
		"https://router.home.arpa/",
		"https://nas.lan/",
		"https://intranet/",
		"https://127.0.0.1/",
		"https://169.254.169.254/latest/meta-data/",
		"https://[::1]/",
		"https://linear.app:8443/",
		"//evil.example/path",
		"https://linear.app/bad\npath",
	}
	for _, raw := range badURLs {
		if u, err := normalizeReferenceURL(raw, false); err == nil {
			t.Errorf("expected rejection for %q, got %v", raw, u)
		}
	}
}

func TestRewriteReferenceCSPHeaderValues(t *testing.T) {
	vals := []string{
		"default-src 'self'; script-src 'self'; frame-ancestors 'none'; upgrade-insecure-requests; block-all-mixed-content",
	}
	out := rewriteReferenceCSPHeaderValues(vals, "'sha256-abc123='")
	if len(out) != 1 {
		t.Fatalf("expected 1 CSP value, got %v", out)
	}
	low := strings.ToLower(out[0])
	for _, forbidden := range []string{"frame-ancestors", "upgrade-insecure-requests", "block-all-mixed-content"} {
		if strings.Contains(low, forbidden) {
			t.Errorf("expected %q stripped from CSP, got %q", forbidden, out[0])
		}
	}
	if !strings.Contains(out[0], "'sha256-abc123='") || !strings.Contains(out[0], "default-src 'self'") {
		t.Errorf("expected script hash & default-src kept, got %q", out[0])
	}
	if !strings.Contains(low, "form-action 'none'") || !strings.Contains(low, "frame-src 'none'") {
		t.Errorf("expected form-action 'none' and frame-src 'none' injected, got %q", out[0])
	}
	stripped := metaSetCookieRe.ReplaceAllString(`<html><head><meta http-equiv="Set-Cookie" content="sid=1"></head></html>`, "")
	if strings.Contains(strings.ToLower(stripped), "set-cookie") {
		t.Errorf("expected meta Set-Cookie stripped, got %q", stripped)
	}
	tag, _ := buildReferenceBridgeScriptTag("tok", []string{"http://127.0.0.1:5173"}, "https://linear.app")
	if !strings.Contains(tag, "document.currentScript") || !strings.Contains(tag, "removeChild") {
		t.Errorf("expected bridge script tag to self-detach from DOM")
	}
}

func TestReferencePreviewProxySecurityAndIndependence(t *testing.T) {
	baseTmp := t.TempDir()
	stateDir := filepath.Join(baseTmp, "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	distDir := filepath.Join(baseTmp, "dist")
	if err := os.MkdirAll(distDir, 0755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(distDir, "index.html"), []byte("<html></html>"), 0644)

	var seenCookie, seenAuth string
	refSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenCookie = r.Header.Get("Cookie")
		seenAuth = r.Header.Get("Authorization")
		switch r.URL.Path {
		case "/redir-private":
			http.Redirect(w, r, "https://169.254.169.254/latest/meta-data/", http.StatusFound)
		case "/redir-same":
			http.Redirect(w, r, "/features", http.StatusFound)
		case "/start":
			http.Redirect(w, r, "/features", http.StatusFound)
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Set-Cookie", "sid=secret; HttpOnly")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; frame-ancestors 'none'; upgrade-insecure-requests")
			_, _ = io.WriteString(w, "<html><head><title>Ref</title></head><body><button>Inspected</button></body></html>")
		}
	}))
	defer refSrv.Close()

	liveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><body>LiveApp</body></html>")
	}))
	defer liveSrv.Close()
	liveURL, _ := url.Parse(liveSrv.URL)
	livePort, _ := strconv.Atoi(liveURL.Port())

	localHub := newFakeHubConn("inst-local")
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		AssetsDir:  distDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return localHub, supervisor.Endpoint{Instance: "inst-local"}, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()
	st := srv.Startup()

	// Unauth -> 401
	unauth, err := http.Get(st.URL + "/api/preview/reference/status")
	if err != nil || unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth status, got %v err=%v", unauth, err)
	}
	_ = unauth.Body.Close()

	// Production validation rejects http://, loopback, metadata, evil origin.
	for _, tc := range []struct {
		name   string
		origin string
		url    string
		want   int
	}{
		{"evil-origin", "https://evil.example", "https://linear.app", http.StatusForbidden},
		{"http-scheme", "", "http://linear.app", http.StatusBadRequest},
		{"loopback", "", "https://127.0.0.1/", http.StatusBadRequest},
		{"metadata", "", "https://169.254.169.254/", http.StatusBadRequest},
	} {
		body, _ := json.Marshal(map[string]string{"url": tc.url})
		req, _ := http.NewRequest(http.MethodPost, st.URL+"/api/preview/reference/open", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+st.Token)
		req.Header.Set("Content-Type", "application/json")
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		resp, dErr := http.DefaultClient.Do(req)
		if dErr != nil {
			t.Fatalf("%s: %v", tc.name, dErr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("%s: want %d, got %d", tc.name, tc.want, resp.StatusCode)
		}
	}

	// Open a live app tunnel first so we verify Reference Mode does not clobber it.
	liveOpen := authedReq(t, http.MethodPost, st.URL+"/api/preview/open", st.Token, map[string]any{"port": livePort})
	if liveOpen.StatusCode != http.StatusOK {
		t.Fatalf("open live preview failed: %d", liveOpen.StatusCode)
	}
	_ = liveOpen.Body.Close()

	// Enable package-internal test hook strictly for httptest TLSServer.
	srv.refAllowTestTargets = true
	srv.refTestDialer = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	srv.refTestTLSConfig = func(_ string) *tls.Config {
		return &tls.Config{InsecureSkipVerify: true}
	}

	openResp := authedReq(t, http.MethodPost, st.URL+"/api/preview/reference/open", st.Token, map[string]any{
		"url": refSrv.URL + "/start",
	})
	if openResp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(openResp.Body)
		_ = openResp.Body.Close()
		t.Fatalf("open reference preview HTTP %d: %s", openResp.StatusCode, string(raw))
	}
	var openOut struct {
		SessionID    string `json:"session_id"`
		TargetURL    string `json:"target_url"`
		TargetOrigin string `json:"target_origin"`
		LocalPort    int    `json:"local_port"`
		Origin       string `json:"origin"`
		URL          string `json:"url"`
		BridgeToken  string `json:"bridge_token"`
	}
	_ = json.NewDecoder(openResp.Body).Decode(&openOut)
	_ = openResp.Body.Close()
	if !strings.HasSuffix(openOut.TargetURL, "/features") || openOut.BridgeToken == "" || openOut.Origin == "" {
		t.Fatalf("unexpected canonical reference session: %+v", openOut)
	}

	// Fetch proxied HTML with outbound Cookie/Authorization headers -> must be stripped!
	req, _ := http.NewRequest(http.MethodGet, openOut.URL, nil)
	req.Header.Set("Cookie", "user=leak")
	req.Header.Set("Authorization", "Bearer leak")
	pResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET ref HTML: %v", err)
	}
	htmlBytes, _ := io.ReadAll(pResp.Body)
	_ = pResp.Body.Close()
	if seenCookie != "" || seenAuth != "" {
		t.Fatalf("expected outbound credentials stripped, got cookie=%q auth=%q", seenCookie, seenAuth)
	}
	if pResp.Header.Get("Set-Cookie") != "" ||
		pResp.Header.Get("X-Frame-Options") != "" ||
		pResp.Header.Get("Strict-Transport-Security") != "" {
		t.Fatalf("expected Set-Cookie/XFO/HSTS stripped, got %v", pResp.Header)
	}
	csp := strings.ToLower(pResp.Header.Get("Content-Security-Policy"))
	if strings.Contains(csp, "frame-ancestors") || strings.Contains(csp, "upgrade-insecure-requests") {
		t.Fatalf("expected framing & upgrade-insecure-requests stripped, got %q", csp)
	}
	htmlStr := string(htmlBytes)
	if !strings.Contains(htmlStr, `data-modex-preview="1"`) || !strings.Contains(htmlStr, openOut.BridgeToken) {
		t.Fatalf("missing reference bridge script/token")
	}
	if strings.Contains(htmlStr, "console.error") || strings.Contains(htmlStr, "XMLHttpRequest") {
		t.Fatalf("reference script must not hook console/XHR")
	}

	// Read-only: POST -> 405, WebSocket upgrade -> 403, DNS-rebinding Host -> 403.
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	postResp, _ := noFollow.Post(openOut.Origin+"/features", "text/plain", strings.NewReader("x"))
	if postResp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405 on POST, got %d", postResp.StatusCode)
	}
	_ = postResp.Body.Close()

	upReq, _ := http.NewRequest(http.MethodGet, openOut.Origin+"/ws", nil)
	upReq.Header.Set("Upgrade", "websocket")
	upReq.Header.Set("Connection", "Upgrade")
	upResp, _ := noFollow.Do(upReq)
	if upResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on websocket upgrade, got %d", upResp.StatusCode)
	}
	_ = upResp.Body.Close()

	rebReq, _ := http.NewRequest(http.MethodGet, openOut.Origin+"/features", nil)
	rebReq.Host = "evil.example:" + strconv.Itoa(openOut.LocalPort)
	rebResp, _ := noFollow.Do(rebReq)
	if rebResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on DNS rebinding host, got %d", rebResp.StatusCode)
	}
	_ = rebResp.Body.Close()

	// Private redirect blocked with 403; same-origin redirect rewritten to proxy origin.
	privResp, _ := noFollow.Get(openOut.Origin + "/redir-private")
	if privResp.StatusCode != http.StatusForbidden || privResp.Header.Get("Location") != "" {
		t.Fatalf("expected 403 & stripped Location on private redirect, got %d loc=%q", privResp.StatusCode, privResp.Header.Get("Location"))
	}
	_ = privResp.Body.Close()

	sameResp, _ := noFollow.Get(openOut.Origin + "/redir-same")
	if sameResp.StatusCode != http.StatusFound || sameResp.Header.Get("Location") != openOut.Origin+"/features" {
		t.Fatalf("expected rewritten same-origin redirect, got %d loc=%q", sameResp.StatusCode, sameResp.Header.Get("Location"))
	}
	_ = sameResp.Body.Close()

	// Live preview status remains active independently!
	liveStatus := authedReq(t, http.MethodGet, st.URL+"/api/preview/status", st.Token, nil)
	var liveOut map[string]any
	_ = json.NewDecoder(liveStatus.Body).Decode(&liveOut)
	_ = liveStatus.Body.Close()
	if liveOut["active"] != true {
		t.Fatalf("expected live preview tunnel still active, got %+v", liveOut)
	}

	// Close reference preview cleanly without closing live preview.
	closeResp := authedReq(t, http.MethodPost, st.URL+"/api/preview/reference/close", st.Token, nil)
	_ = closeResp.Body.Close()
	refStatus := authedReq(t, http.MethodGet, st.URL+"/api/preview/reference/status", st.Token, nil)
	var refOut map[string]any
	_ = json.NewDecoder(refStatus.Body).Decode(&refOut)
	_ = refStatus.Body.Close()
	if refOut["active"] != false {
		t.Fatalf("expected reference preview inactive after close, got %+v", refOut)
	}
}
