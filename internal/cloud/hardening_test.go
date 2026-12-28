package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

func TestRateLimiterBoundedCapSweepAndAuthTrack(t *testing.T) {
	rl := newRateLimiterWithCap(3)
	t0 := time.Unix(1700000000, 0)

	if !rl.AllowAt(t0, "k1", 5, time.Minute) {
		t.Fatal("k1 should be allowed")
	}
	if !rl.AllowAt(t0.Add(1*time.Second), "k2", 5, time.Minute) {
		t.Fatal("k2 should be allowed")
	}
	if !rl.AllowAt(t0.Add(2*time.Second), "k3", 5, time.Minute) {
		t.Fatal("k3 should be allowed")
	}
	// Adding k4 at capacity evicts the oldest-expiring bucket (k1).
	if !rl.AllowAt(t0.Add(3*time.Second), "k4", 5, time.Minute) {
		t.Fatal("k4 should be allowed")
	}
	rl.mu.Lock()
	if got := len(rl.buckets); got != 3 {
		rl.mu.Unlock()
		t.Fatalf("expected bounded cap of 3 buckets, got %d", got)
	}
	_, hasK1 := rl.buckets["k1"]
	rl.mu.Unlock()
	if hasK1 {
		t.Fatal("expected earliest-expiring bucket k1 to be evicted at cap")
	}

	// Sweep after expiry removes remaining stale buckets.
	rl.Sweep(t0.Add(2 * time.Minute))
	rl.mu.Lock()
	if got := len(rl.buckets); got != 0 {
		rl.mu.Unlock()
		t.Fatalf("expected 0 buckets after sweep, got %d", got)
	}
	rl.mu.Unlock()

	// Check/Record for failed bearer tracking does not record on Check alone.
	if !rl.CheckAt(t0, "badip", 2, time.Minute) {
		t.Fatal("fresh badip Check should pass")
	}
	rl.RecordAt(t0.Add(time.Second), "badip", time.Minute)
	if !rl.CheckAt(t0.Add(2*time.Second), "badip", 2, time.Minute) {
		t.Fatal("Check with 1 failure (limit 2) should still pass")
	}
	rl.RecordAt(t0.Add(3*time.Second), "badip", time.Minute)
	if rl.CheckAt(t0.Add(4*time.Second), "badip", 2, time.Minute) {
		t.Fatal("Check with 2 failures must block")
	}
	if !rl.CheckAt(t0.Add(2*time.Minute), "badip", 2, time.Minute) {
		t.Fatal("Check after failure window should allow again")
	}
}

func TestClientIPRightmostPublicXFF(t *testing.T) {
	reqSpoof := httptest.NewRequest(http.MethodGet, "/", nil)
	reqSpoof.RemoteAddr = "127.0.0.1:41234"
	reqSpoof.Header.Set("X-Forwarded-For", "1.1.1.1, 203.0.113.9")
	if got := clientIP(reqSpoof); got != "203.0.113.9" {
		t.Fatalf("expected rightmost public XFF IP 203.0.113.9, got %q", got)
	}

	reqProxy := httptest.NewRequest(http.MethodGet, "/", nil)
	reqProxy.RemoteAddr = "[::1]:41234"
	reqProxy.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if got := clientIP(reqProxy); got != "203.0.113.9" {
		t.Fatalf("expected rightmost non-private IP 203.0.113.9, got %q", got)
	}

	reqAllPriv := httptest.NewRequest(http.MethodGet, "/", nil)
	reqAllPriv.RemoteAddr = "127.0.0.1:41234"
	reqAllPriv.Header.Set("X-Forwarded-For", "10.0.0.2, 192.168.1.50")
	if got := clientIP(reqAllPriv); got != "192.168.1.50" {
		t.Fatalf("expected rightmost valid private fallback 192.168.1.50, got %q", got)
	}

	// Multiple X-Forwarded-For header lines + untrusted CF-Connecting-IP spoof behind Caddy/nginx.
	reqMultiHdr := httptest.NewRequest(http.MethodGet, "/", nil)
	reqMultiHdr.RemoteAddr = "127.0.0.1:41234"
	reqMultiHdr.Header.Set("CF-Connecting-IP", "9.9.9.9")
	reqMultiHdr.Header.Set("X-Real-IP", "8.8.8.8")
	reqMultiHdr.Header.Add("X-Forwarded-For", "1.1.1.1")
	reqMultiHdr.Header.Add("X-Forwarded-For", "224.0.0.1, 198.51.100.42, 100.64.0.5")
	if got := clientIP(reqMultiHdr); got != "198.51.100.42" {
		t.Fatalf("expected rightmost routable IP across multiple XFF headers (ignoring CF/multicast/CGNAT), got %q", got)
	}
	if got := clientIPWithTrust(reqMultiHdr, true); got != "9.9.9.9" {
		t.Fatalf("expected TrustCFConnectingIP=true to honor CF-Connecting-IP 9.9.9.9, got %q", got)
	}
}

func TestBearerAuthFailureThrottling(t *testing.T) {
	_, _, ts, _, _, clientTok := setupTestCloud(t)

	// ts connects from loopback, so X-Real-IP identifies distinct clients cleanly.
	for i := 0; i < 60; i++ {
		req, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hosts", nil)
		req.Header.Set("X-Real-IP", "198.51.100.10")
		req.Header.Set("Authorization", "Bearer invalid-token")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("attempt %d: %v", i, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("attempt %d: expected 401, got %d", i, resp.StatusCode)
		}
	}

	// Even a valid token from the throttled IP gets 429 during cooldown.
	req61, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hosts", nil)
	req61.Header.Set("X-Real-IP", "198.51.100.10")
	req61.Header.Set("Authorization", "Bearer "+clientTok)
	resp61, err := http.DefaultClient.Do(req61)
	if err != nil || resp61.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on throttled IP, got err=%v resp=%v", err, resp61)
	}
	resp61.Body.Close()

	// Another IP remains unaffected.
	reqOther, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hosts", nil)
	reqOther.Header.Set("X-Real-IP", "198.51.100.11")
	reqOther.Header.Set("Authorization", "Bearer "+clientTok)
	respOther, err := http.DefaultClient.Do(reqOther)
	if err != nil || respOther.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for unrelated IP, got err=%v resp=%v", err, respOther)
	}
	respOther.Body.Close()
}

func TestWebFormsOversizeUnifiedRateLimitAndHostCap(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.SetLimits(StoreLimits{MaxHostsPerOwner: 1, MaxWebSessionsPerOwner: 4})
	owner, err := store.RegisterAccount("webuser@example.com", "super-secret-password", "Web User")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.RegisterHost(owner.ID, "h-1", "Existing Host", relayproto.HostKindRelay); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Oversize >16KB web form rejected with 413.
	bigForm := url.Values{"email": {"webuser@example.com"}, "password": {strings.Repeat("a", 20*1024)}}.Encode()
	bigReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/login", strings.NewReader(bigForm))
	bigReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	bigReq.Header.Set("X-Real-IP", "203.0.113.50")
	bigResp, err := http.DefaultClient.Do(bigReq)
	if err != nil || bigResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 on oversized web form, got err=%v resp=%v", err, bigResp)
	}
	bigResp.Body.Close()

	// 2. Unified login rate limit shared across POST /v1/auth/login and POST /login.
	for i := 0; i < 15; i++ {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/login", strings.NewReader(`{"email":"nobody@example.com","password":"wrong-password"}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Real-IP", "203.0.113.51")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}
	for i := 0; i < 5; i++ {
		form := url.Values{"email": {"nobody@example.com"}, "password": {"wrong-password"}}.Encode()
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/login", strings.NewReader(form))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("X-Real-IP", "203.0.113.51")
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		r.Body.Close()
	}
	req21, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/login", strings.NewReader(`{"email":"webuser@example.com","password":"super-secret-password"}`))
	req21.Header.Set("Content-Type", "application/json")
	req21.Header.Set("X-Real-IP", "203.0.113.51")
	resp21, err := http.DefaultClient.Do(req21)
	if err != nil || resp21.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected shared login limit 429 on 21st attempt, got err=%v resp=%v", err, resp21)
	}
	resp21.Body.Close()

	// 3. Account page renders "1 / 1" and /auth/device approval returns 429 on host cap.
	rawSess, csrf, err := store.CreateWebSession(owner.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	acctReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/account", nil)
	acctReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: rawSess})
	acctResp, err := http.DefaultClient.Do(acctReq)
	if err != nil || acctResp.StatusCode != http.StatusOK {
		t.Fatalf("account GET: err=%v resp=%v", err, acctResp)
	}
	acctBuf := make([]byte, 32*1024)
	n, _ := acctResp.Body.Read(acctBuf)
	acctResp.Body.Close()
	if !strings.Contains(string(acctBuf[:n]), "Linked computers (1 / 1)") {
		t.Fatalf("expected Linked computers (1 / 1) in /account HTML, got:\n%s", string(acctBuf[:n]))
	}

	devStartResp, err := http.Post(ts.URL+"/v1/auth/device/start", "application/json", strings.NewReader(`{"host_name":"Second PC"}`))
	if err != nil || devStartResp.StatusCode != http.StatusOK {
		t.Fatalf("device start: err=%v resp=%v", err, devStartResp)
	}
	var startOut relayproto.DeviceStartResponse
	_ = json.NewDecoder(devStartResp.Body).Decode(&startOut)
	devStartResp.Body.Close()

	approveForm := url.Values{"csrf": {csrf}, "code": {startOut.UserCode}, "action": {"approve"}}.Encode()
	appReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/device", strings.NewReader(approveForm))
	appReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	appReq.AddCookie(&http.Cookie{Name: sessionCookieName, Value: rawSess})
	appResp, err := http.DefaultClient.Do(appReq)
	if err != nil || appResp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on web /auth/device over host limit, got err=%v resp=%v", err, appResp)
	}
	appResp.Body.Close()
}

func TestRequireVerifiedOAuthEmailEnforcement(t *testing.T) {
	origTokenURL, origUserURL, origEmailsURL := githubOAuthTokenURL, githubUserURL, githubUserEmailsURL
	t.Cleanup(func() {
		githubOAuthTokenURL = origTokenURL
		githubUserURL = origUserURL
		githubUserEmailsURL = origEmailsURL
	})

	var ghID int64
	verified := false
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_, _ = w.Write([]byte(`{"access_token":"gho_test"}`))
		case "/user":
			_, _ = w.Write([]byte(fmt.Sprintf(`{"id":%d,"login":"user-%d","name":"User"}`, ghID, ghID)))
		case "/user/emails":
			if verified {
				_, _ = w.Write([]byte(`[{"email":"verified@example.com","primary":true,"verified":true}]`))
			} else {
				_, _ = w.Write([]byte(`[{"email":"unverified@example.com","primary":true,"verified":false}]`))
			}
		}
	}))
	defer fakeGitHub.Close()
	githubOAuthTokenURL = fakeGitHub.URL + "/login/oauth/access_token"
	githubUserURL = fakeGitHub.URL + "/user"
	githubUserEmailsURL = fakeGitHub.URL + "/user/emails"

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Pre-existing owner without an email must still be allowed to sign in.
	if _, err := store.FindOrCreateOAuthOwner("github", "8888", "", "Existing No-Email", true); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{
			AllowRegistration:         true,
			RequireVerifiedOAuthEmail: true,
			GitHub:                    OAuthProviderConfig{ClientID: "id", ClientSecret: "sec"},
		},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	doOAuth := func(id int64, isVerified bool) *http.Response {
		ghID = id
		verified = isVerified
		sr, err := noRedirect.Get(ts.URL + "/v1/auth/oauth/github/start?mobile=1")
		if err != nil || sr.StatusCode != http.StatusFound {
			t.Fatalf("start: err=%v resp=%v", err, sr)
		}
		sr.Body.Close()
		loc, _ := url.Parse(sr.Header.Get("Location"))
		cbReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/auth/oauth/github/callback?code=c&state="+url.QueryEscape(loc.Query().Get("state")), nil)
		for _, c := range sr.Cookies() {
			if c.Name == oauthBindCookieName {
				cbReq.AddCookie(c)
			}
		}
		cb, err := noRedirect.Do(cbReq)
		if err != nil {
			t.Fatalf("callback: %v", err)
		}
		return cb
	}

	// Missing cookie binding must fail closed with 400.
	srBad, err := noRedirect.Get(ts.URL + "/v1/auth/oauth/github/start?mobile=1")
	if err != nil || srBad.StatusCode != http.StatusFound {
		t.Fatalf("start bad: err=%v resp=%v", err, srBad)
	}
	srBad.Body.Close()
	badLoc, _ := url.Parse(srBad.Header.Get("Location"))
	badCB, err := noRedirect.Get(ts.URL + "/v1/auth/oauth/github/callback?code=c&state=" + url.QueryEscape(badLoc.Query().Get("state")))
	if err != nil {
		t.Fatalf("bad callback: %v", err)
	}
	badCB.Body.Close()
	if badCB.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing oauth bind cookie, got %d", badCB.StatusCode)
	}

	// New account without verified email rejected with 403.
	r1 := doOAuth(9999, false)
	r1.Body.Close()
	if r1.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for new unverified OAuth user, got %d", r1.StatusCode)
	}

	// Existing account without email still allowed.
	r2 := doOAuth(8888, false)
	r2.Body.Close()
	if r2.StatusCode != http.StatusFound || !strings.HasPrefix(r2.Header.Get("Location"), "modex://auth/callback?ticket=") {
		t.Fatalf("expected existing OAuth owner to sign in cleanly, got %d %q", r2.StatusCode, r2.Header.Get("Location"))
	}

	// New account with verified email succeeds.
	r3 := doOAuth(7777, true)
	r3.Body.Close()
	if r3.StatusCode != http.StatusFound || !strings.HasPrefix(r3.Header.Get("Location"), "modex://auth/callback?ticket=") {
		t.Fatalf("expected verified OAuth signup to succeed, got %d %q", r3.StatusCode, r3.Header.Get("Location"))
	}
}

func TestJanitorSweepsExpiredStateAndPushHistory(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := NewServer(store, Config{
		Mode:            "all",
		CleanupInterval: 25 * time.Millisecond,
	})
	defer srv.Close()

	past := time.Now().Add(-time.Minute)
	srv.mu.Lock()
	srv.deviceAuths["DEAD-BEEF"] = &deviceAuthEntry{ExpiresAt: past}
	srv.oauthStates["st1"] = oauthStateEntry{ExpiresAt: past}
	srv.oauthTickets["tk1"] = oauthTicketEntry{ExpiresAt: past}
	srv.tickets["rt1"] = &rendezvousTicket{expiresAt: past}
	srv.mu.Unlock()

	srv.pushMu.Lock()
	srv.pushHistory["owner1"] = &ownerPushHistory{
		events: []storedPushEvent{{
			event:     relayproto.PushEvent{EventID: "ev1"},
			createdAt: time.Now().Add(-25 * time.Hour),
		}},
	}
	srv.pushMu.Unlock()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := srv.Stats()
		srv.pushMu.Lock()
		histCount := len(srv.pushHistory)
		srv.pushMu.Unlock()
		if st.PendingDeviceAuths == 0 && st.PendingOAuthStates == 0 && st.PendingOAuthTickets == 0 && st.PendingTickets == 0 && histCount == 0 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("janitor did not sweep expired entries in time: stats=%+v", srv.Stats())
}

func waitHostOnline(t *testing.T, srv *Server, hostID string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		srv.mu.RLock()
		_, ok := srv.hosts[hostID]
		srv.mu.RUnlock()
		if ok {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for host %s online", hostID)
}

func startEchoHostWS(t *testing.T, srv *Server, tsURL, hostID, hostTok string, onData func(streamID uint32, payload []byte) []byte) (chan uint32, func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	wsURL := strings.Replace(tsURL, "http://", "ws://", 1) + "/v1/host/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + hostTok}},
	})
	if err != nil {
		cancel()
		t.Fatalf("host dial: %v", err)
	}
	closedCh := make(chan uint32, 32)
	var writeMu sync.Mutex
	var done sync.WaitGroup
	done.Add(1)
	go func() {
		defer done.Done()
		for {
			_, raw, err := conn.Read(ctx)
			if err != nil {
				return
			}
			f, err := relayproto.Decode(raw)
			if err != nil {
				continue
			}
			switch f.Type {
			case relayproto.FrameOpen:
				b, _ := relayproto.Encode(relayproto.Frame{Type: relayproto.FrameOpenOK, StreamID: f.StreamID})
				writeMu.Lock()
				_ = conn.Write(ctx, websocket.MessageBinary, b)
				writeMu.Unlock()
			case relayproto.FrameClose:
				select {
				case closedCh <- f.StreamID:
				default:
				}
			case relayproto.FrameData:
				if onData != nil {
					if reply := onData(f.StreamID, f.Payload); reply != nil {
						b, _ := relayproto.Encode(relayproto.Frame{Type: relayproto.FrameData, StreamID: f.StreamID, Payload: reply})
						writeMu.Lock()
						_ = conn.Write(ctx, websocket.MessageBinary, b)
						writeMu.Unlock()
					}
				}
			}
		}
	}()
	stop := func() {
		cancel()
		_ = conn.CloseNow()
		done.Wait()
	}
	t.Cleanup(stop)
	waitHostOnline(t, srv, hostID)
	return closedCh, stop
}

func waitTotalStreams(t *testing.T, srv *Server, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if srv.Stats().TotalStreams == want {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for TotalStreams=%d, got %+v", want, srv.Stats())
}

func TestStreamQuotasOwnerAndTotal(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.EnsureOwner("ownerA")
	_ = store.EnsureOwner("ownerB")
	ha1, _ := store.RegisterHost("ownerA", "ha1", "A1", relayproto.HostKindRelay)
	ha2, _ := store.RegisterHost("ownerA", "ha2", "A2", relayproto.HostKindRelay)
	hb1, _ := store.RegisterHost("ownerB", "hb1", "B1", relayproto.HostKindRelay)
	ha1Tok, _, _ := store.CreateToken(relayproto.ScopeHost, "ownerA", ha1.ID, "ha1")
	ha2Tok, _, _ := store.CreateToken(relayproto.ScopeHost, "ownerA", ha2.ID, "ha2")
	hb1Tok, _, _ := store.CreateToken(relayproto.ScopeHost, "ownerB", hb1.ID, "hb1")
	cliA, _, _ := store.CreateToken(relayproto.ScopeClient, "ownerA", "", "ca")
	cliB, _, _ := store.CreateToken(relayproto.ScopeClient, "ownerB", "", "cb")

	srv := NewServer(store, Config{
		Mode:               "all",
		MaxStreamsPerHost:  5,
		MaxStreamsPerOwner: 2,
		MaxTotalStreams:    3,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	_, stopA1 := startEchoHostWS(t, srv, ts.URL, ha1.ID, ha1Tok, nil)
	defer stopA1()
	_, stopA2 := startEchoHostWS(t, srv, ts.URL, ha2.ID, ha2Tok, nil)
	defer stopA2()
	_, stopB1 := startEchoHostWS(t, srv, ts.URL, hb1.ID, hb1Tok, nil)
	defer stopB1()

	dialClient := func(hostID, token string) (*websocket.Conn, int) {
		wsURL := strings.Replace(ts.URL, "http://", "ws://", 1) + "/v1/client/ws?host_id=" + hostID
		c, resp, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
		})
		if err != nil {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			return nil, code
		}
		return c, http.StatusSwitchingProtocols
	}

	cA1, code := dialClient(ha1.ID, cliA)
	if cA1 == nil {
		t.Fatalf("cA1 failed with %d", code)
	}
	cA2, code := dialClient(ha2.ID, cliA)
	if cA2 == nil {
		t.Fatalf("cA2 failed with %d", code)
	}
	// Owner A has 2 streams (MaxStreamsPerOwner=2); 3rd attempt must be 429.
	if cA3, code := dialClient(ha2.ID, cliA); cA3 != nil || code != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on ownerA 3rd stream, got conn=%v code=%d", cA3, code)
	}

	// Owner B opens 1 stream -> total reaches MaxTotalStreams=3 -> next attempt returns 503.
	cB1, code := dialClient(hb1.ID, cliB)
	if cB1 == nil {
		t.Fatalf("cB1 failed with %d", code)
	}
	if cB2, code := dialClient(hb1.ID, cliB); cB2 != nil || code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 on global stream cap, got conn=%v code=%d", cB2, code)
	}

	_ = cA1.Close(websocket.StatusNormalClosure, "done")
	_ = cA2.Close(websocket.StatusNormalClosure, "done")
	_ = cB1.Close(websocket.StatusNormalClosure, "done")
	waitTotalStreams(t, srv, 0)

	// Owner A can open a stream again once slots released.
	cA4, code := dialClient(ha1.ID, cliA)
	if cA4 == nil {
		t.Fatalf("expected ownerA stream after cleanup, got code=%d", code)
	}
	_ = cA4.Close(websocket.StatusNormalClosure, "done")
	waitTotalStreams(t, srv, 0)
}

func TestPushSubscriberQuotaAndRelease(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.EnsureOwner("bradar")
	cliTok, _, _ := store.CreateToken(relayproto.ScopeClient, "bradar", "", "phone")
	srv := NewServer(store, Config{
		Mode:                "all",
		MaxPushSubsPerOwner: 2,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	dialPush := func() (*websocket.Conn, int) {
		wsURL := strings.Replace(ts.URL, "http://", "ws://", 1) + "/v1/client/notifications/ws"
		c, resp, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cliTok}},
		})
		if err != nil {
			code := 0
			if resp != nil {
				code = resp.StatusCode
			}
			return nil, code
		}
		return c, http.StatusSwitchingProtocols
	}

	p1, c1 := dialPush()
	p2, c2 := dialPush()
	if p1 == nil || p2 == nil {
		t.Fatalf("expected 2 push subs to connect (%d, %d)", c1, c2)
	}
	if p3, c3 := dialPush(); p3 != nil || c3 != http.StatusTooManyRequests {
		t.Fatalf("expected 429 on 3rd push sub, got conn=%v code=%d", p3, c3)
	}
	_ = p1.CloseNow()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && srv.Stats().PushSubscribers != 1 {
		time.Sleep(15 * time.Millisecond)
	}
	p3, c3 := dialPush()
	if p3 == nil {
		t.Fatalf("expected freed push slot, got %d", c3)
	}
	_ = p2.CloseNow()
	_ = p3.CloseNow()
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && srv.Stats().PushSubscribers != 0 {
		time.Sleep(15 * time.Millisecond)
	}
	if got := srv.Stats().PushSubscribers; got != 0 {
		t.Fatalf("expected 0 push subscribers after close, got %d", got)
	}
}

func TestIdleClientTunnelCleanupVsActiveTraffic(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.EnsureOwner("bradar")
	host, _ := store.RegisterHost("bradar", "h1", "Host", relayproto.HostKindRelay)
	hostTok, _, _ := store.CreateToken(relayproto.ScopeHost, "bradar", host.ID, "h1")
	cliTok, _, _ := store.CreateToken(relayproto.ScopeClient, "bradar", "", "c1")

	srv := NewServer(store, Config{
		Mode:              "all",
		ClientIdleTimeout: 400 * time.Millisecond,
	})
	// Force short WS pings too so we verify ping frames do not reset idle timer.
	srv.clientPingInterval = 80 * time.Millisecond
	srv.clientPingTimeout = 300 * time.Millisecond
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	hostClosedCh, stopHost := startEchoHostWS(t, srv, ts.URL, host.ID, hostTok, func(_ uint32, p []byte) []byte { return p })
	defer stopHost()

	wsURL := strings.Replace(ts.URL, "http://", "ws://", 1) + "/v1/client/ws?host_id=" + host.ID

	// 1. Silent tunnel is closed promptly despite WS pings.
	silentConn, _, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cliTok}},
	})
	if err != nil {
		t.Fatalf("silent dial: %v", err)
	}
	readErrCh := make(chan error, 1)
	go func() {
		_, _, err := silentConn.Read(context.Background())
		readErrCh <- err
	}()
	select {
	case err := <-readErrCh:
		if err == nil {
			t.Fatal("expected silent tunnel to be closed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("silent tunnel did not close after ClientIdleTimeout")
	}
	select {
	case <-hostClosedCh:
	case <-time.After(2 * time.Second):
		t.Fatal("expected host to receive FrameClose for idle stream")
	}
	waitTotalStreams(t, srv, 0)

	// 2. Active tunnel exchanging FrameData stays alive well past ClientIdleTimeout.
	activeConn, _, err := websocket.Dial(context.Background(), wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cliTok}},
	})
	if err != nil {
		t.Fatalf("active dial: %v", err)
	}
	for i := 0; i < 6; i++ {
		wctx, wcancel := context.WithTimeout(context.Background(), time.Second)
		if err := activeConn.Write(wctx, websocket.MessageBinary, []byte("keepalive")); err != nil {
			wcancel()
			t.Fatalf("tick %d write failed prematurely: %v", i, err)
		}
		wcancel()
		rctx, rcancel := context.WithTimeout(context.Background(), time.Second)
		_, got, err := activeConn.Read(rctx)
		rcancel()
		if err != nil || string(got) != "keepalive" {
			t.Fatalf("tick %d echo failed: got=%q err=%v", i, got, err)
		}
		time.Sleep(90 * time.Millisecond)
	}
	_ = activeConn.Close(websocket.StatusNormalClosure, "done")
	waitTotalStreams(t, srv, 0)
}

func TestHostFrameDataBackpressureIsolatesStalledStream(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	_ = store.EnsureOwner("bradar")
	host, _ := store.RegisterHost("bradar", "h1", "Host", relayproto.HostKindRelay)
	hostTok, _, _ := store.CreateToken(relayproto.ScopeHost, "bradar", host.ID, "h1")
	cliTok, _, _ := store.CreateToken(relayproto.ScopeClient, "bradar", "", "c1")

	srv := NewServer(store, Config{
		Mode:                      "all",
		StreamBackpressureTimeout: 100 * time.Millisecond,
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Connect host manually so we control FrameData burst to the slow stream.
	hostCtx, hostCancel := context.WithCancel(context.Background())
	defer hostCancel()
	hConn, _, err := websocket.Dial(hostCtx, strings.Replace(ts.URL, "http://", "ws://", 1)+"/v1/host/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + hostTok}},
	})
	if err != nil {
		t.Fatalf("host dial: %v", err)
	}
	defer hConn.CloseNow()
	waitHostOnline(t, srv, host.ID)

	var slowID, fastID atomic.Uint32
	closedIDs := make(chan uint32, 8)
	var hWriteMu sync.Mutex
	sendHostFrame := func(f relayproto.Frame) {
		raw, _ := relayproto.Encode(f)
		hWriteMu.Lock()
		_ = hConn.Write(hostCtx, websocket.MessageBinary, raw)
		hWriteMu.Unlock()
	}

	go func() {
		for {
			_, raw, err := hConn.Read(hostCtx)
			if err != nil {
				return
			}
			f, err := relayproto.Decode(raw)
			if err != nil {
				continue
			}
			switch f.Type {
			case relayproto.FrameOpen:
				if slowID.Load() == 0 {
					slowID.Store(f.StreamID)
				} else {
					fastID.Store(f.StreamID)
				}
				sendHostFrame(relayproto.Frame{Type: relayproto.FrameOpenOK, StreamID: f.StreamID})
			case relayproto.FrameClose:
				closedIDs <- f.StreamID
			}
		}
	}()

	// Dial slow client without reading from its WebSocket, using a small kernel RCVBUF so TCP + 256-slot dataCh fill cleanly.
	slowHTTPClient := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				var d net.Dialer
				conn, err := d.DialContext(ctx, network, addr)
				if err != nil {
					return nil, err
				}
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.SetReadBuffer(4096)
				}
				return conn, nil
			},
		},
	}
	cSlow, _, err := websocket.Dial(context.Background(), strings.Replace(ts.URL, "http://", "ws://", 1)+"/v1/client/ws?host_id="+host.ID, &websocket.DialOptions{
		HTTPClient: slowHTTPClient,
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cliTok}},
	})
	if err != nil {
		t.Fatalf("slow client dial: %v", err)
	}
	defer cSlow.CloseNow()

	cFast, _, err := websocket.Dial(context.Background(), strings.Replace(ts.URL, "http://", "ws://", 1)+"/v1/client/ws?host_id="+host.ID, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + cliTok}},
	})
	if err != nil {
		t.Fatalf("fast client dial: %v", err)
	}
	defer cFast.CloseNow()

	for slowID.Load() == 0 || fastID.Load() == 0 {
		time.Sleep(10 * time.Millisecond)
	}

	// Overflow slow stream's TCP buffer + 256-slot dataCh using pre-encoded 48KB frames.
	chunk := make([]byte, 48*1024)
	slowRaw, _ := relayproto.Encode(relayproto.Frame{Type: relayproto.FrameData, StreamID: slowID.Load(), Payload: chunk})
	var stopPump atomic.Bool
	pumpDone := make(chan struct{})
	go func() {
		defer close(pumpDone)
		for i := 0; i < 450 && !stopPump.Load(); i++ {
			hWriteMu.Lock()
			wErr := hConn.Write(hostCtx, websocket.MessageBinary, slowRaw)
			hWriteMu.Unlock()
			if wErr != nil {
				return
			}
		}
	}()
	// Eviction of slowID must trigger FrameClose back to host quickly.
	select {
	case cid := <-closedIDs:
		stopPump.Store(true)
		<-pumpDone
		if cid != slowID.Load() {
			t.Fatalf("expected FrameClose for slow stream %d, got %d", slowID.Load(), cid)
		}
	case <-time.After(3 * time.Second):
		stopPump.Store(true)
		<-pumpDone
		t.Fatal("stalled slow stream was not evicted on backpressure")
	}

	// Healthy fast stream on the exact same host continues receiving FrameData immediately,
	// and evicted slow stream released its quota immediately (TotalStreams drops from 2 -> 1 without waiting 25s).
	waitTotalStreams(t, srv, 1)
	sendHostFrame(relayproto.Frame{Type: relayproto.FrameData, StreamID: fastID.Load(), Payload: []byte("fast-ok")})
	rctx, rcancel := context.WithTimeout(context.Background(), time.Second)
	_, got, err := cFast.Read(rctx)
	rcancel()
	if err != nil || string(got) != "fast-ok" {
		t.Fatalf("expected fast stream to keep working, got=%q err=%v", got, err)
	}
	_ = cFast.CloseNow()
	waitTotalStreams(t, srv, 0)

	// Verify O(1) StreamBackpressureTimeout unit path when frames exceed stall deadline without 8MiB cap.
	st := newClientStream(999)
	t0 := time.Unix(1700000000, 0)
	for i := 0; i < maxStreamQueueFrames; i++ {
		if !st.enqueue([]byte("a"), t0, 100*time.Millisecond) {
			t.Fatalf("frame %d within base queue unexpectedly rejected", i)
		}
	}
	if !st.enqueue([]byte("b"), t0.Add(10*time.Millisecond), 100*time.Millisecond) {
		t.Fatal("first overflow frame within bpTimeout must be queued")
	}
	if st.enqueue([]byte("c"), t0.Add(150*time.Millisecond), 100*time.Millisecond) {
		t.Fatal("overflow frame past bpTimeout must trigger O(1) eviction")
	}
}

func TestStoreTouchDebounceSessionCapAndTokenCompaction(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	store.SetLimits(StoreLimits{MaxWebSessionsPerOwner: 2})
	if err := store.EnsureOwner("bradar"); err != nil {
		t.Fatal(err)
	}
	host, err := store.RegisterHostWithSSH("bradar", "h1", "Desktop", relayproto.HostKindRelay, "dev", "", "")
	if err != nil {
		t.Fatal(err)
	}

	// 1. First TouchHostMetadata records initial LastSeen, then repeated unchanged calls within 30s skip disk writes.
	if err := store.TouchHostMetadata(host.ID, "Desktop", relayproto.HostKindRelay, nil, "dev", "", ""); err != nil {
		t.Fatal(err)
	}
	statePath := filepath.Join(dir, "state.json")
	past := time.Now().Add(-10 * time.Second).Truncate(time.Second)
	if err := os.Chtimes(statePath, past, past); err != nil {
		t.Fatal(err)
	}
	if err := store.TouchHostMetadata(host.ID, "Desktop", relayproto.HostKindRelay, nil, "dev", "", ""); err != nil {
		t.Fatal(err)
	}
	infoAfterSame, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !infoAfterSame.ModTime().Equal(past) {
		t.Fatalf("expected unchanged TouchHostMetadata within 30s to skip disk write (mtime=%v want=%v)", infoAfterSame.ModTime(), past)
	}

	// Metadata change writes immediately.
	if err := store.TouchHostMetadata(host.ID, "Renamed Desktop", relayproto.HostKindRelay, []string{"codex"}, "dev", "", ""); err != nil {
		t.Fatal(err)
	}
	infoAfterChange, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !infoAfterChange.ModTime().After(past) {
		t.Fatalf("expected metadata change to persist immediately (mtime=%v)", infoAfterChange.ModTime())
	}

	// Sliding-window anti-starvation: even if LastSeen kept updating every 5s in memory, once lastHostSave is >=30s old the next call writes.
	if err := os.Chtimes(statePath, past, past); err != nil {
		t.Fatal(err)
	}
	store.mu.Lock()
	store.lastHostSave[host.ID] = time.Now().UTC().Add(-31 * time.Second)
	store.mu.Unlock()
	if err := store.TouchHostMetadata(host.ID, "Renamed Desktop", relayproto.HostKindRelay, []string{"codex"}, "dev", "", ""); err != nil {
		t.Fatal(err)
	}
	infoFlushed, err := os.Stat(statePath)
	if err != nil {
		t.Fatal(err)
	}
	if !infoFlushed.ModTime().After(past) {
		t.Fatalf("expected >=30s since lastHostSave to flush even with repeated touches (mtime=%v)", infoFlushed.ModTime())
	}

	// 2. Web session cap keeps only newest MaxWebSessionsPerOwner sessions.
	s1, _, err := store.CreateWebSession("bradar", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s2, _, err := store.CreateWebSession("bradar", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	s3, _, err := store.CreateWebSession("bradar", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.ValidateWebSession(s1); ok {
		t.Fatal("oldest web session beyond cap should be evicted")
	}
	if _, ok := store.ValidateWebSession(s2); !ok {
		t.Fatal("second newest web session must stay valid")
	}
	if _, ok := store.ValidateWebSession(s3); !ok {
		t.Fatal("newest web session must stay valid")
	}

	// 3. RevokeToken and DeleteHost compact revoked tokens immediately.
	_, cRec, err := store.CreateToken(relayproto.ScopeClient, "bradar", "", "c1")
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = store.CreateToken(relayproto.ScopeHost, "bradar", host.ID, "h1")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeToken(cRec.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(store.ListTokens()); got != 1 {
		t.Fatalf("expected RevokeToken to compact immediately to 1 token, got %d", got)
	}
	if err := store.DeleteHost("bradar", host.ID); err != nil {
		t.Fatal(err)
	}
	if got := len(store.ListTokens()); got != 0 {
		t.Fatalf("expected DeleteHost to compact host token to 0 tokens, got %d", got)
	}

	// Dummy use of net to avoid unused import if refactored later.
	var _ net.IP
}
