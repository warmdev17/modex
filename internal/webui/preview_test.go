package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestPreviewProxyLocalGzipHTMLWebSocketAndSecurityGuards(t *testing.T) {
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

	var seenWSOrigin string
	var seenHostHeader string
	upstreamSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenHostHeader = r.Host
		switch r.URL.Path {
		case "/redir":
			http.Redirect(w, r, "http://"+r.Host+"/dashboard?tab=1", http.StatusFound)
		case "/ext-redir":
			http.Redirect(w, r, "https://example.com/auth", http.StatusFound)
		case "/ws":
			seenWSOrigin = r.Header.Get("Origin")
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			typ, msg, rErr := conn.Read(r.Context())
			if rErr == nil {
				_ = conn.Write(r.Context(), typ, append([]byte("hmr:"), msg...))
			}
			_ = conn.Close(websocket.StatusNormalClosure, "ok")
		case "/ws-hold":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			defer conn.CloseNow()
			for {
				if _, _, rErr := conn.Read(r.Context()); rErr != nil {
					return
				}
			}
		case "/csp-strict":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; frame-ancestors 'none'")
			_, _ = io.WriteString(w, "<html><head></head><body>StrictCSP</body></html>")
		case "/csp-unsafe":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "script-src 'self' 'unsafe-inline'; frame-ancestors 'none'")
			_, _ = io.WriteString(w, "<html><head></head><body>UnsafeCSP</body></html>")
		case "/csp-multi":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Add("Content-Security-Policy", "frame-ancestors 'none'")
			w.Header().Add("Content-Security-Policy", "default-src 'self'; script-src 'self', style-src 'self'")
			_, _ = io.WriteString(w, "<html><head></head><body>MultiCSP</body></html>")
		case "/gzip":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'")
			var gzBuf bytes.Buffer
			gw := gzip.NewWriter(&gzBuf)
			_, _ = gw.Write([]byte("<!doctype html><html><head><title>App</title></head><body><h1>Hi</h1></body></html>"))
			_ = gw.Close()
			_, _ = w.Write(gzBuf.Bytes())
		default:
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			_, _ = io.WriteString(w, "<html><head></head><body><button>Go</button></body></html>")
		}
	}))
	defer upstreamSrv.Close()

	u, _ := url.Parse(upstreamSrv.URL)
	targetPort, _ := strconv.Atoi(u.Port())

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

	uiURL, _ := url.Parse(st.URL)
	uiPort, _ := strconv.Atoi(uiURL.Port())

	// 401 unauthenticated /api/preview/status
	unauthResp, err := http.Get(st.URL + "/api/preview/status")
	if err != nil || unauthResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth /api/preview/status, got %v err=%v", unauthResp, err)
	}
	_ = unauthResp.Body.Close()

	// Security validations on /api/preview/open: non-loopback host, excluded DB port, Modex own UI port, evil origin.
	for _, tc := range []struct {
		name   string
		origin string
		body   map[string]any
		want   int
	}{
		{"evil-origin", "https://evil.example", map[string]any{"port": targetPort}, http.StatusForbidden},
		{"non-loopback-host", "", map[string]any{"host": "169.254.169.254", "port": targetPort}, http.StatusBadRequest},
		{"excluded-db-port", "", map[string]any{"port": 5432}, http.StatusBadRequest},
		{"excluded-cdp-port", "", map[string]any{"port": 9222}, http.StatusBadRequest},
		{"self-webui-port", "", map[string]any{"port": uiPort}, http.StatusBadRequest},
		{"bad-port-zero", "", map[string]any{"port": 0}, http.StatusBadRequest},
	} {
		reqBody, _ := json.Marshal(tc.body)
		req, _ := http.NewRequest(http.MethodPost, st.URL+"/api/preview/open", bytes.NewReader(reqBody))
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

	// Open preview tunnel to upstream test server.
	openResp := authedReq(t, http.MethodPost, st.URL+"/api/preview/open", st.Token, map[string]any{
		"host": "localhost",
		"port": targetPort,
		"path": "/gzip",
	})
	if openResp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(openResp.Body)
		_ = openResp.Body.Close()
		t.Fatalf("open preview HTTP %d: %s", openResp.StatusCode, string(raw))
	}
	var openOut struct {
		TunnelID    string `json:"tunnel_id"`
		LocalPort   int    `json:"local_port"`
		Origin      string `json:"origin"`
		URL         string `json:"url"`
		BridgeToken string `json:"bridge_token"`
	}
	_ = json.NewDecoder(openResp.Body).Decode(&openOut)
	_ = openResp.Body.Close()
	if openOut.LocalPort == 0 || openOut.LocalPort == uiPort || openOut.Origin == st.URL || openOut.BridgeToken == "" {
		t.Fatalf("expected isolated proxy origin, got %+v (uiURL=%s)", openOut, st.URL)
	}

	// Fetch gzipped HTML via isolated proxy: strips X-Frame-Options & frame-ancestors, keeps default-src, injects bridge script.
	pResp, err := http.Get(openOut.URL)
	if err != nil {
		t.Fatalf("GET preview HTML: %v", err)
	}
	htmlBytes, _ := io.ReadAll(pResp.Body)
	_ = pResp.Body.Close()
	if pResp.StatusCode != http.StatusOK {
		t.Fatalf("preview HTML status %d", pResp.StatusCode)
	}
	if pResp.Header.Get("X-Frame-Options") != "" {
		t.Fatalf("expected X-Frame-Options stripped, got %q", pResp.Header.Get("X-Frame-Options"))
	}
	csp := pResp.Header.Get("Content-Security-Policy")
	if strings.Contains(strings.ToLower(csp), "frame-ancestors") || !strings.Contains(csp, "default-src 'self'") {
		t.Fatalf("expected frame-ancestors stripped while preserving default-src, got %q", csp)
	}
	htmlStr := string(htmlBytes)
	if !strings.Contains(htmlStr, `data-modex-preview="1"`) || !strings.Contains(htmlStr, openOut.BridgeToken) {
		t.Fatalf("missing bridge injection/token in HTML: %s", htmlStr)
	}
	if !strings.HasPrefix(seenHostHeader, "localhost:") {
		t.Fatalf("expected upstream Host localhost:port, got %q", seenHostHeader)
	}

	// Loopback Location redirects rewrite to proxy origin; external redirects stay intact.
	noFollow := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	rResp, err := noFollow.Get(openOut.Origin + "/redir")
	if err != nil {
		t.Fatal(err)
	}
	_ = rResp.Body.Close()
	if gotLoc := rResp.Header.Get("Location"); gotLoc != openOut.Origin+"/dashboard?tab=1" {
		t.Fatalf("expected rewritten loopback Location %q, got %q", openOut.Origin+"/dashboard?tab=1", gotLoc)
	}
	extResp, err := noFollow.Get(openOut.Origin + "/ext-redir")
	if err != nil {
		t.Fatal(err)
	}
	_ = extResp.Body.Close()
	if gotLoc := extResp.Header.Get("Location"); gotLoc != "https://example.com/auth" {
		t.Fatalf("expected external Location unchanged, got %q", gotLoc)
	}

	// DNS rebinding guard on isolated proxy listener (non-loopback Host header -> 403).
	rebReq, _ := http.NewRequest(http.MethodGet, openOut.Origin+"/", nil)
	rebReq.Host = "evil.example:" + strconv.Itoa(openOut.LocalPort)
	rebResp, err := noFollow.Do(rebReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = rebResp.Body.Close()
	if rebResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on DNS rebinding Host header, got %d", rebResp.StatusCode)
	}

	// WebSocket HMR upgrade + Origin rewrite through isolated proxy.
	wsCtx, wsCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer wsCancel()
	wsURL := strings.Replace(openOut.Origin, "http://", "ws://", 1) + "/ws"
	wsHdr := http.Header{"Origin": {openOut.Origin}}
	wsConn, _, err := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{HTTPHeader: wsHdr})
	if err != nil {
		t.Fatalf("WebSocket through preview proxy failed: %v", err)
	}
	if err := wsConn.Write(wsCtx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatal(err)
	}
	_, echoMsg, err := wsConn.Read(wsCtx)
	_ = wsConn.CloseNow()
	if err != nil || string(echoMsg) != "hmr:ping" {
		t.Fatalf("unexpected WS echo %q err=%v", string(echoMsg), err)
	}
	if seenWSOrigin != "http://localhost:"+strconv.Itoa(targetPort) {
		t.Fatalf("expected rewritten WS Origin, got %q", seenWSOrigin)
	}

	// CSWSH guard: foreign WebSocket Origin must be rejected with 403 Forbidden.
	_, cswshResp, cswshErr := websocket.Dial(wsCtx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://evil.example"}},
	})
	if cswshErr == nil || cswshResp == nil || cswshResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 CSWSH rejection, got resp=%v err=%v", cswshResp, cswshErr)
	}

	// Foreign unsafe POST must also be rejected with 403 Forbidden.
	csrfReq, _ := http.NewRequest(http.MethodPost, openOut.Origin+"/submit", strings.NewReader("x=1"))
	csrfReq.Header.Set("Origin", "https://evil.example")
	csrfResp, csrfErr := noFollow.Do(csrfReq)
	if csrfErr != nil {
		t.Fatal(csrfErr)
	}
	_ = csrfResp.Body.Close()
	if csrfResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 foreign POST, got %d", csrfResp.StatusCode)
	}

	// Strict CSP gets matching sha256 script hash; unsafe-inline CSP stays hash-free.
	cspStrictResp, err := http.Get(openOut.Origin + "/csp-strict")
	if err != nil {
		t.Fatal(err)
	}
	strictHTML, _ := io.ReadAll(cspStrictResp.Body)
	_ = cspStrictResp.Body.Close()
	marker := `<script data-modex-preview="1">`
	sIdx := strings.Index(string(strictHTML), marker)
	eIdx := -1
	if sIdx >= 0 {
		eIdx = strings.Index(string(strictHTML[sIdx+len(marker):]), `</script>`)
	}
	if sIdx < 0 || eIdx < 0 {
		t.Fatalf("missing bridge script in strict CSP HTML")
	}
	scriptInner := string(strictHTML[sIdx+len(marker) : sIdx+len(marker)+eIdx])
	sum := sha256.Sum256([]byte(scriptInner))
	wantHash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	strictCSPHeader := cspStrictResp.Header.Get("Content-Security-Policy")
	if !strings.Contains(strictCSPHeader, wantHash) || !strings.Contains(strictCSPHeader, "script-src 'self'") {
		t.Fatalf("expected strict CSP with %s, got %q", wantHash, strictCSPHeader)
	}

	cspUnsafeResp, err := http.Get(openOut.Origin + "/csp-unsafe")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(cspUnsafeResp.Body)
	_ = cspUnsafeResp.Body.Close()
	unsafeCSPHeader := cspUnsafeResp.Header.Get("Content-Security-Policy")
	if strings.Contains(unsafeCSPHeader, "'sha256-") || !strings.Contains(unsafeCSPHeader, "'unsafe-inline'") {
		t.Fatalf("expected unsafe-inline CSP preserved without hash, got %q", unsafeCSPHeader)
	}

	// Multiple CSP headers + comma-separated policies rewrite cleanly without dropping secondary policies.
	cspMultiResp, err := http.Get(openOut.Origin + "/csp-multi")
	if err != nil {
		t.Fatal(err)
	}
	multiHTML, _ := io.ReadAll(cspMultiResp.Body)
	_ = cspMultiResp.Body.Close()
	mIdx := strings.Index(string(multiHTML), marker)
	meIdx := -1
	if mIdx >= 0 {
		meIdx = strings.Index(string(multiHTML[mIdx+len(marker):]), `</script>`)
	}
	if mIdx < 0 || meIdx < 0 {
		t.Fatalf("missing bridge script in multi CSP HTML")
	}
	multiSum := sha256.Sum256([]byte(string(multiHTML[mIdx+len(marker) : mIdx+len(marker)+meIdx])))
	wantMultiHash := "'sha256-" + base64.StdEncoding.EncodeToString(multiSum[:]) + "'"
	multiCSPVals := strings.Join(cspMultiResp.Header.Values("Content-Security-Policy"), ", ")
	if strings.Contains(strings.ToLower(multiCSPVals), "frame-ancestors") || !strings.Contains(multiCSPVals, "style-src 'self'") || !strings.Contains(multiCSPVals, wantMultiHash) {
		t.Fatalf("expected multi-header CSP with style-src preserved and %s, got %q", wantMultiHash, multiCSPVals)
	}

	// HEAD response strips X-Frame-Options without injecting HTML bytes.
	headReq, _ := http.NewRequest(http.MethodHead, openOut.Origin+"/", nil)
	headResp, err := http.DefaultClient.Do(headReq)
	if err != nil {
		t.Fatal(err)
	}
	headBody, _ := io.ReadAll(headResp.Body)
	_ = headResp.Body.Close()
	if headResp.Header.Get("X-Frame-Options") != "" || len(headBody) != 0 {
		t.Fatalf("unexpected HEAD response: XFO=%q bodyLen=%d", headResp.Header.Get("X-Frame-Options"), len(headBody))
	}

	// Active hijacked WebSocket MUST terminate promptly when /api/preview/close runs.
	holdWS, _, err := websocket.Dial(wsCtx, strings.Replace(openOut.Origin, "http://", "ws://", 1)+"/ws-hold", &websocket.DialOptions{HTTPHeader: wsHdr})
	if err != nil {
		t.Fatalf("dial /ws-hold: %v", err)
	}
	holdClosed := make(chan error, 1)
	go func() {
		_, _, rErr := holdWS.Read(context.Background())
		holdClosed <- rErr
	}()
	// Give upstream time to upgrade before closing tunnel.
	time.Sleep(40 * time.Millisecond)

	// Opening a second tunnel replaces and shuts down the first listener & active hijacked WS.
	openResp2 := authedReq(t, http.MethodPost, st.URL+"/api/preview/open", st.Token, map[string]any{
		"port": targetPort,
		"path": "/",
	})
	if openResp2.StatusCode != http.StatusOK {
		t.Fatalf("second open HTTP %d", openResp2.StatusCode)
	}
	var openOut2 struct {
		Origin string `json:"origin"`
	}
	_ = json.NewDecoder(openResp2.Body).Decode(&openOut2)
	_ = openResp2.Body.Close()
	if _, err := http.Get(openOut.Origin + "/"); err == nil {
		t.Fatal("expected first preview proxy listener to be closed after replacement")
	}
	select {
	case <-holdClosed:
	case <-time.After(2 * time.Second):
		_ = holdWS.CloseNow()
		t.Fatal("active hijacked WebSocket leaked after tunnel replacement")
	}

	// Active hijacked WS also closes promptly on /api/preview/close.
	holdWS2, _, err := websocket.Dial(wsCtx, strings.Replace(openOut2.Origin, "http://", "ws://", 1)+"/ws-hold", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {openOut2.Origin}},
	})
	if err != nil {
		t.Fatalf("dial /ws-hold 2: %v", err)
	}
	holdClosed2 := make(chan error, 1)
	go func() {
		_, _, rErr := holdWS2.Read(context.Background())
		holdClosed2 <- rErr
	}()
	time.Sleep(40 * time.Millisecond)

	closeResp := authedReq(t, http.MethodPost, st.URL+"/api/preview/close", st.Token, nil)
	_ = closeResp.Body.Close()
	if closeResp.StatusCode != http.StatusOK {
		t.Fatalf("close preview HTTP %d", closeResp.StatusCode)
	}
	select {
	case <-holdClosed2:
	case <-time.After(2 * time.Second):
		_ = holdWS2.CloseNow()
		t.Fatal("active hijacked WebSocket leaked after /api/preview/close")
	}
	stResp := authedReq(t, http.MethodGet, st.URL+"/api/preview/status", st.Token, nil)
	var statusOut map[string]any
	_ = json.NewDecoder(stResp.Body).Decode(&statusOut)
	_ = stResp.Body.Close()
	if statusOut["active"] != false {
		t.Fatalf("expected preview inactive after close, got %+v", statusOut)
	}
}

type dialLoopbackRecordingRemote struct {
	*fakeRemoteHubConn
	dialCalls int
	lastHost  string
	lastPort  int
	targetSrv string
}

func (r *dialLoopbackRecordingRemote) DialLoopback(ctx context.Context, host string, port int) (net.Conn, error) {
	r.dialCalls++
	r.lastHost = host
	r.lastPort = port
	return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "tcp", r.targetSrv)
}

func TestPreviewProxyRemoteDialLoopbackDisconnectedAndHostSwitchTeardown(t *testing.T) {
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

	remoteEchoSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><head></head><body>remote-preview-ok</body></html>")
	}))
	defer remoteEchoSrv.Close()
	ru, _ := url.Parse(remoteEchoSrv.URL)

	keyPEM, fp := genKeyAndFP(t)
	localHub := newFakeHubConn("inst-local")
	remoteHub := &dialLoopbackRecordingRemote{
		fakeRemoteHubConn: newFakeRemoteHubConn("inst-remote", "direct"),
		targetSrv:         ru.Host,
	}

	var failRemote bool
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		AssetsDir:  distDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return localHub, supervisor.Endpoint{Instance: "inst-local"}, nil
		},
		RemoteDialer: func(_ context.Context, _ remotehub.HostProfile, _ string, _ supervisor.HubDialOptions) (HubConn, error) {
			if failRemote {
				return nil, errors.New("offline")
			}
			return remoteHub, nil
		},
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()
	st := srv.Startup()

	// Save two remote profiles: connected & disconnected.
	save1 := authedReq(t, http.MethodPost, st.URL+"/api/hosts", st.Token, map[string]any{
		"name":             "RemoteOK",
		"mode":             "direct",
		"platform":         "posix",
		"host":             "100.80.1.5",
		"port":             22,
		"user":             "dev",
		"host_fingerprint": fp,
		"private_key_pem":  keyPEM,
	})
	var sOut struct {
		Host struct {
			ID string `json:"id"`
		} `json:"host"`
	}
	_ = json.NewDecoder(save1.Body).Decode(&sOut)
	_ = save1.Body.Close()

	// Connect to remote host and open preview -> must route via RemoteConn.DialLoopback.
	cResp := authedReq(t, http.MethodPost, st.URL+"/api/hosts/"+sOut.Host.ID+"/connect", st.Token, nil)
	_ = cResp.Body.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if hc, _ := srv.currentHub(); hc != nil {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	openRemote := authedReq(t, http.MethodPost, st.URL+"/api/preview/open", st.Token, map[string]any{"port": 5173})
	if openRemote.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(openRemote.Body)
		_ = openRemote.Body.Close()
		t.Fatalf("open remote preview HTTP %d: %s", openRemote.StatusCode, string(raw))
	}
	var ro struct {
		Origin string `json:"origin"`
		URL    string `json:"url"`
	}
	_ = json.NewDecoder(openRemote.Body).Decode(&ro)
	_ = openRemote.Body.Close()

	resp, err := http.Get(ro.URL)
	if err != nil {
		t.Fatalf("GET remote proxied HTML: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if !strings.Contains(string(body), "remote-preview-ok") || remoteHub.dialCalls == 0 || remoteHub.lastPort != 5173 {
		t.Fatalf("expected DialLoopback proxy hit (calls=%d port=%d), got %q", remoteHub.dialCalls, remoteHub.lastPort, string(body))
	}

	// Switching host to local automatically tears down active remote preview tunnel.
	failRemote = true
	swLocal := authedReq(t, http.MethodPost, st.URL+"/api/hosts/local/connect", st.Token, nil)
	_ = swLocal.Body.Close()
	if _, gErr := http.Get(ro.Origin + "/"); gErr == nil {
		t.Fatal("expected preview tunnel torn down on host switch")
	}

	// Switch to disconnected remote host -> POST /api/preview/open MUST fail closed with 503.
	swRemote := authedReq(t, http.MethodPost, st.URL+"/api/hosts/"+sOut.Host.ID+"/connect", st.Token, nil)
	_ = swRemote.Body.Close()
	disconnResp := authedReq(t, http.MethodPost, st.URL+"/api/preview/open", st.Token, map[string]any{"port": 5173})
	_ = disconnResp.Body.Close()
	if disconnResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when remote host is disconnected, got %d", disconnResp.StatusCode)
	}
}

func TestPreviewConcurrentOpenCloseAndSwitchRace(t *testing.T) {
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

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = io.WriteString(w, "<html><body>ok</body></html>")
	}))
	defer upstream.Close()
	u, _ := url.Parse(upstream.URL)
	targetPort, _ := strconv.Atoi(u.Port())

	localHub := newFakeHubConn("inst-race")
	srv, err := NewServer(context.Background(), Config{
		ListenAddr: "127.0.0.1:0",
		StateDir:   stateDir,
		AssetsDir:  distDir,
		Dialer: func(_ context.Context, _ string, _ supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return localHub, supervisor.Endpoint{Instance: "inst-race"}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() { _ = srv.Serve() }()
	st := srv.Startup()

	var wg sync.WaitGroup
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 6; i++ {
				switch (id + i) % 3 {
				case 0:
					r := authedReq(t, http.MethodPost, st.URL+"/api/preview/open", st.Token, map[string]any{"port": targetPort})
					_ = r.Body.Close()
				case 1:
					r := authedReq(t, http.MethodGet, st.URL+"/api/preview/status", st.Token, nil)
					_ = r.Body.Close()
				default:
					r := authedReq(t, http.MethodPost, st.URL+"/api/preview/close", st.Token, nil)
					_ = r.Body.Close()
				}
			}
		}(g)
	}
	wg.Wait()
}
