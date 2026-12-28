package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/relayproto"
)

func testEd25519PublicKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen ed25519: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh pub: %v", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

func TestAuthRegisterLoginAndSSHKeys(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Providers
	resp, err := http.Get(ts.URL + "/v1/auth/providers")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("providers: %v status=%v", err, resp)
	}
	var prov relayproto.AuthProvidersResponse
	_ = json.NewDecoder(resp.Body).Decode(&prov)
	resp.Body.Close()
	if !prov.Password || !prov.PasswordRegistration || !prov.RegistrationOpen || prov.Google || prov.GitHub {
		t.Fatalf("unexpected providers: %+v", prov)
	}

	// Register
	body := `{"email":"Bradar@Example.com","password":"super-secret-password","display_name":"Bradar","device_label":"pixel"}`
	resp, err = http.Post(ts.URL+"/v1/auth/register", "application/json", strings.NewReader(body))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("register failed: err=%v resp=%v", err, resp)
	}
	var regOut struct {
		Token   string                    `json:"token"`
		Account relayproto.AccountProfile `json:"account"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&regOut)
	resp.Body.Close()
	if !strings.HasPrefix(regOut.Token, "mxc_client_") || regOut.Account.Email != "bradar@example.com" {
		t.Fatalf("unexpected register output: %+v", regOut)
	}

	// Wrong password fails
	badResp, err := http.Post(ts.URL+"/v1/auth/login", "application/json", strings.NewReader(`{"email":"bradar@example.com","password":"wrong-password"}`))
	if err != nil || badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %v %v", err, badResp)
	}
	badResp.Body.Close()

	// Correct login succeeds
	loginResp, err := http.Post(ts.URL+"/v1/auth/login", "application/json", strings.NewReader(`{"email":"bradar@example.com","password":"super-secret-password"}`))
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("login failed: %v %v", err, loginResp)
	}
	var loginOut struct {
		Token   string                    `json:"token"`
		Account relayproto.AccountProfile `json:"account"`
	}
	_ = json.NewDecoder(loginResp.Body).Decode(&loginOut)
	loginResp.Body.Close()
	if !strings.HasPrefix(loginOut.Token, "mxc_client_") || loginOut.Account.Email != "bradar@example.com" {
		t.Fatalf("unexpected login account: %+v", loginOut.Account)
	}

	// Reject malformed SSH key with options/command injection
	pubKey := testEd25519PublicKey(t)
	injectedKey := `command="/bin/sh" ` + pubKey
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/account/ssh-keys", strings.NewReader(`{"label":"bad","public_key":`+mustQuote(injectedKey)+`}`))
	req.Header.Set("Authorization", "Bearer "+loginOut.Token)
	kresp, err := http.DefaultClient.Do(req)
	if err != nil || kresp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for injected ssh key options, got %v %v", err, kresp)
	}
	kresp.Body.Close()

	// Valid SSH key accepted & deduplicated
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/v1/account/ssh-keys", strings.NewReader(`{"label":"Android Phone","public_key":`+mustQuote(pubKey+" user@phone")+`}`))
	req.Header.Set("Authorization", "Bearer "+loginOut.Token)
	kresp, err = http.DefaultClient.Do(req)
	if err != nil || kresp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for valid ssh key, got %v %v", err, kresp)
	}
	var keyOut relayproto.SSHKeySummary
	_ = json.NewDecoder(kresp.Body).Decode(&keyOut)
	kresp.Body.Close()
	if !strings.HasPrefix(keyOut.Fingerprint, "SHA256:") || strings.Contains(keyOut.PublicKey, "user@phone") {
		t.Fatalf("expected stripped canonical public key & SHA256 fingerprint, got %+v", keyOut)
	}
}

func TestDeviceAuthBrowserFlowAndLiveAuthorizedKeysPush(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	owner, err := store.RegisterAccount("owner@example.com", "password1234", "Owner")
	if err != nil {
		t.Fatalf("RegisterAccount: %v", err)
	}
	clientToken, _, err := store.CreateToken(relayproto.ScopeClient, owner.ID, "", "phone")
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}

	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. CLI starts device auth with SSH metadata
	pin := relayproto.CertFingerprint([]byte("host-ssh-key"))
	startReq, _ := json.Marshal(relayproto.DeviceStartRequest{
		HostName:   "Arch Desktop",
		SSHUser:    "warmdev",
		SSHHostPin: pin,
		StateDir:   "/home/warmdev/.local/state/modex-phone",
	})
	sresp, err := http.Post(ts.URL+"/v1/auth/device/start", "application/json", bytes.NewReader(startReq))
	if err != nil || sresp.StatusCode != http.StatusOK {
		t.Fatalf("device start failed: %v %v", err, sresp)
	}

	// Verify Windows drive paths are accepted while UNC/relative/control chars are rejected.
	for _, validWin := range []string{`C:\Users\alice\.local\state\modex-phone`, `D:/Modex/state`} {
		wReq, _ := json.Marshal(relayproto.DeviceStartRequest{
			HostName:   "Win Workstation",
			SSHUser:    "alice",
			SSHHostPin: pin,
			StateDir:   validWin,
		})
		wr, werr := http.Post(ts.URL+"/v1/auth/device/start", "application/json", bytes.NewReader(wReq))
		if werr != nil || wr.StatusCode != http.StatusOK {
			t.Fatalf("expected Windows state_dir %q accepted: err=%v resp=%v", validWin, werr, wr)
		}
		wr.Body.Close()
	}
	for _, invalidDir := range []string{`\\server\share\modex`, `//server/share/modex`, `C:\Users\..\secret`, `/tmp/../etc`, `relative\state`, "C:\\bad\nnewline"} {
		badReq, _ := json.Marshal(relayproto.DeviceStartRequest{
			HostName:   "Bad Host",
			SSHUser:    "alice",
			SSHHostPin: pin,
			StateDir:   invalidDir,
		})
		br, berr := http.Post(ts.URL+"/v1/auth/device/start", "application/json", bytes.NewReader(badReq))
		if berr != nil {
			t.Fatalf("post invalid state_dir %q: %v", invalidDir, berr)
		}
		br.Body.Close()
		if br.StatusCode != http.StatusBadRequest {
			t.Fatalf("expected invalid state_dir %q rejected with 400, got %d", invalidDir, br.StatusCode)
		}
	}
	var started relayproto.DeviceStartResponse
	_ = json.NewDecoder(sresp.Body).Decode(&started)
	sresp.Body.Close()
	if started.DeviceCode == "" || len(started.UserCode) != 9 || !strings.Contains(started.VerificationURL, "/auth/device?code=") {
		t.Fatalf("unexpected device start response: %+v", started)
	}

	// 2. Poll before approval -> pending
	poll := func() relayproto.DevicePollResponse {
		r, err := http.Post(ts.URL+"/v1/auth/device/poll", "application/json", strings.NewReader(`{"device_code":`+mustQuote(started.DeviceCode)+`}`))
		if err != nil {
			t.Fatalf("poll: %v", err)
		}
		defer r.Body.Close()
		var out relayproto.DevicePollResponse
		_ = json.NewDecoder(r.Body).Decode(&out)
		return out
	}
	if p := poll(); p.Status != "pending" {
		t.Fatalf("expected pending, got %+v", p)
	}

	// 3. Sign in via Web HTML form & approve device with CSRF token
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	loginForm := url.Values{"email": {"owner@example.com"}, "password": {"password1234"}, "next": {"/auth/device?code=" + started.UserCode}}
	lresp, err := client.PostForm(ts.URL+"/login", loginForm)
	if err != nil || lresp.StatusCode != http.StatusSeeOther {
		t.Fatalf("web login failed: %v %v", err, lresp)
	}
	cookies := lresp.Cookies()
	lresp.Body.Close()
	if len(cookies) == 0 {
		t.Fatal("expected session cookie")
	}

	// Fetch /auth/device page to get CSRF token
	dreq, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/device?code="+started.UserCode, nil)
	for _, c := range cookies {
		dreq.AddCookie(c)
	}
	dresp, err := client.Do(dreq)
	if err != nil || dresp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/device: %v %v", err, dresp)
	}
	var htmlBuf bytes.Buffer
	_, _ = htmlBuf.ReadFrom(dresp.Body)
	dresp.Body.Close()
	htmlStr := htmlBuf.String()
	marker := `name="csrf" value="`
	idx := strings.Index(htmlStr, marker)
	if idx < 0 {
		t.Fatalf("missing csrf token in device page")
	}
	csrf := htmlStr[idx+len(marker):]
	csrf = csrf[:strings.IndexByte(csrf, '"')]

	// Reject bad CSRF
	badApprove := url.Values{"csrf": {"bad"}, "code": {started.UserCode}, "action": {"approve"}}
	bareq, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/device", strings.NewReader(badApprove.Encode()))
	bareq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		bareq.AddCookie(c)
	}
	baresp, _ := client.Do(bareq)
	baresp.Body.Close()
	if baresp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for bad CSRF, got %d", baresp.StatusCode)
	}

	// Approve with valid CSRF
	approveForm := url.Values{"csrf": {csrf}, "code": {started.UserCode}, "action": {"approve"}}
	areq, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/device", strings.NewReader(approveForm.Encode()))
	areq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		areq.AddCookie(c)
	}
	aresp, err := client.Do(areq)
	if err != nil || aresp.StatusCode != http.StatusOK {
		t.Fatalf("approve failed: %v %v", err, aresp)
	}
	aresp.Body.Close()

	// 4. Poll returns approved with host_id + host_token (one-time delivery)
	approved := poll()
	if approved.Status != "approved" || approved.HostID == "" || !strings.HasPrefix(approved.HostToken, "mxc_host_") || approved.Account == nil || approved.Account.Email != "owner@example.com" {
		t.Fatalf("unexpected approved poll: %+v", approved)
	}
	if second := poll(); second.Status != "expired" {
		t.Fatalf("expected one-time delivery to clear device_code, got %+v", second)
	}

	// 5. GET /v1/hosts includes SSH metadata for 1-tap connect
	hreq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hosts", nil)
	hreq.Header.Set("Authorization", "Bearer "+clientToken)
	hresp, err := http.DefaultClient.Do(hreq)
	if err != nil || hresp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/hosts: %v %v", err, hresp)
	}
	var hostsOut relayproto.HostsResponse
	_ = json.NewDecoder(hresp.Body).Decode(&hostsOut)
	hresp.Body.Close()
	if len(hostsOut.Hosts) != 1 || hostsOut.Hosts[0].SSHUser != "warmdev" || hostsOut.Hosts[0].SSHHostPin != pin {
		t.Fatalf("unexpected hosts metadata: %+v", hostsOut.Hosts)
	}

	// 5b. TouchHostMetadata preserves Windows state_dir and ignores unsafe paths.
	winState := `C:\Users\alice\.local\state\modex-phone`
	if err := store.TouchHostMetadata(approved.HostID, "", "", nil, "", "", winState); err != nil {
		t.Fatalf("TouchHostMetadata valid Windows state_dir: %v", err)
	}
	for _, badState := range []string{`\\server\share\state`, `//server/share`, `C:\Users\..\secret`, `/tmp/../etc`, "C:\\bad\nline"} {
		_ = store.TouchHostMetadata(approved.HostID, "", "", nil, "", "", badState)
	}
	hostAfterTouch, ok := store.Host(approved.HostID)
	if !ok || hostAfterTouch.StateDir != winState {
		t.Fatalf("expected TouchHostMetadata to preserve %q and reject unsafe paths, got %+v ok=%v", winState, hostAfterTouch, ok)
	}

	// 6. Connect host WS and verify live FrameAuthorizedKeys push when phone adds key
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/v1/host/ws"
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	hconn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + approved.HostToken}},
	})
	if err != nil {
		t.Fatalf("dial host ws: %v", err)
	}
	defer hconn.Close(websocket.StatusNormalClosure, "done")

	pubKey := testEd25519PublicKey(t)
	kreq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/account/ssh-keys", strings.NewReader(`{"label":"Phone","public_key":`+mustQuote(pubKey)+`}`))
	kreq.Header.Set("Authorization", "Bearer "+clientToken)
	kresp, err := http.DefaultClient.Do(kreq)
	if err != nil || kresp.StatusCode != http.StatusCreated {
		t.Fatalf("add ssh key: %v %v", err, kresp)
	}
	kresp.Body.Close()

	_, raw, err := hconn.Read(ctx)
	if err != nil {
		t.Fatalf("read pushed FrameAuthorizedKeys: %v", err)
	}
	frame, err := relayproto.Decode(raw)
	if err != nil || frame.Type != relayproto.FrameAuthorizedKeys {
		t.Fatalf("expected FrameAuthorizedKeys, got %+v err=%v", frame, err)
	}
	var pushed relayproto.AuthorizedKeysPayload
	if err := json.Unmarshal(frame.Payload, &pushed); err != nil || len(pushed.Keys) != 1 {
		t.Fatalf("unexpected pushed keys: %+v err=%v", pushed, err)
	}
}

func mustQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestAuthHardeningPasswordRegistrationAndOAuthOnly(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	existing, err := store.RegisterAccount("existing@example.com", "super-secret-password", "Existing")
	if err != nil {
		t.Fatalf("RegisterAccount: %v", err)
	}

	// 1. DisablePasswordRegistration keeps password login & OAuth signups, blocks password registration.
	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{
			AllowRegistration:           true,
			DisablePasswordRegistration: true,
			GitHub:                      OAuthProviderConfig{ClientID: "gh_id", ClientSecret: "gh_sec"},
		},
	})
	ts := httptest.NewServer(srv.Handler())

	resp, err := http.Get(ts.URL + "/v1/auth/providers")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("providers: %v %v", err, resp)
	}
	var prov relayproto.AuthProvidersResponse
	_ = json.NewDecoder(resp.Body).Decode(&prov)
	resp.Body.Close()
	if !prov.Password || prov.PasswordRegistration || !prov.GitHub || !prov.RegistrationOpen {
		t.Fatalf("unexpected providers with password registration disabled: %+v", prov)
	}

	regResp, err := http.Post(ts.URL+"/v1/auth/register", "application/json", strings.NewReader(`{"email":"new@example.com","password":"super-secret-password"}`))
	if err != nil || regResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on disabled password register API, got %v %v", err, regResp)
	}
	regResp.Body.Close()

	webRegGet, err := http.Get(ts.URL + "/register")
	if err != nil || webRegGet.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on GET /register, got %v %v", err, webRegGet)
	}
	webRegGet.Body.Close()

	loginResp, err := http.Post(ts.URL+"/v1/auth/login", "application/json", strings.NewReader(`{"email":"existing@example.com","password":"super-secret-password"}`))
	if err != nil || loginResp.StatusCode != http.StatusOK {
		t.Fatalf("expected existing password login 200, got %v %v", err, loginResp)
	}
	loginResp.Body.Close()

	oauthOwner, err := store.FindOrCreateOAuthOwner("github", "9001", "oauth-user@example.com", "OAuth User", true)
	if err != nil || oauthOwner.ID == "" || oauthOwner.ID == existing.ID {
		t.Fatalf("expected OAuth owner creation to stay open: owner=%+v err=%v", oauthOwner, err)
	}
	srv.Close()
	ts.Close()

	// 2. DisablePasswordAuth enforces OAuth-only across API and web login templates.
	srv2 := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{
			AllowRegistration:   true,
			DisablePasswordAuth: true,
			GitHub:              OAuthProviderConfig{ClientID: "gh_id", ClientSecret: "gh_sec"},
		},
	})
	defer srv2.Close()
	ts2 := httptest.NewServer(srv2.Handler())
	defer ts2.Close()

	resp, err = http.Get(ts2.URL + "/v1/auth/providers")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("providers oauth-only: %v %v", err, resp)
	}
	_ = json.NewDecoder(resp.Body).Decode(&prov)
	resp.Body.Close()
	if prov.Password || prov.PasswordRegistration || !prov.GitHub || !prov.RegistrationOpen {
		t.Fatalf("unexpected oauth-only providers: %+v", prov)
	}

	for _, ep := range []string{"/v1/auth/login", "/v1/auth/register"} {
		r, err := http.Post(ts2.URL+ep, "application/json", strings.NewReader(`{"email":"existing@example.com","password":"super-secret-password"}`))
		if err != nil || r.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 on %s in oauth-only mode, got %v %v", ep, err, r)
		}
		r.Body.Close()
	}

	formResp, err := http.PostForm(ts2.URL+"/login", url.Values{"email": {"existing@example.com"}, "password": {"super-secret-password"}})
	if err != nil || formResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 on POST /login in oauth-only mode, got %v %v", err, formResp)
	}
	formResp.Body.Close()

	pageResp, err := http.Get(ts2.URL + "/login")
	if err != nil || pageResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /login: %v %v", err, pageResp)
	}
	var pageBuf bytes.Buffer
	_, _ = pageBuf.ReadFrom(pageResp.Body)
	pageResp.Body.Close()
	html := pageBuf.String()
	if !strings.Contains(html, "Continue with GitHub") || strings.Contains(html, `id="password"`) || strings.Contains(html, "Create an account") {
		t.Fatalf("expected OAuth-only /login HTML without password inputs or create link, got:\n%s", html)
	}
}

func TestGitHubOAuthVerifiedEmailResolution(t *testing.T) {
	origTokenURL, origUserURL, origEmailsURL := githubOAuthTokenURL, githubUserURL, githubUserEmailsURL
	t.Cleanup(func() {
		githubOAuthTokenURL = origTokenURL
		githubUserURL = origUserURL
		githubUserEmailsURL = origEmailsURL
	})

	mode := "private_verified"
	fakeGitHub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/login/oauth/access_token":
			_, _ = w.Write([]byte(`{"access_token":"gho_test_token"}`))
		case "/user":
			if mode == "unverified_spoof" {
				_, _ = w.Write([]byte(`{"id":2222,"login":"attacker","name":"Attacker","email":"victim@example.com"}`))
				return
			}
			_, _ = w.Write([]byte(`{"id":1111,"login":"bradar-gh","name":"Bradar GH","email":""}`))
		case "/user/emails":
			if mode == "unverified_spoof" {
				_, _ = w.Write([]byte(`[{"email":"victim@example.com","primary":true,"verified":false}]`))
				return
			}
			_, _ = w.Write([]byte(`[{"email":"alt@example.com","primary":false,"verified":true},{"email":"primary-verified@example.com","primary":true,"verified":true}]`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer fakeGitHub.Close()

	githubOAuthTokenURL = fakeGitHub.URL + "/login/oauth/access_token"
	githubUserURL = fakeGitHub.URL + "/user"
	githubUserEmailsURL = fakeGitHub.URL + "/user/emails"

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	victim, err := store.RegisterAccount("victim@example.com", "victim-secret-password", "Victim")
	if err != nil {
		t.Fatalf("RegisterAccount victim: %v", err)
	}

	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{
			AllowRegistration: true,
			GitHub:            OAuthProviderConfig{ClientID: "gh_id", ClientSecret: "gh_sec"},
		},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	noRedirect := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	runMobileOAuth := func(modeName string) string {
		mode = modeName
		clientState := "client-state-test-123456"
		startResp, err := noRedirect.Get(ts.URL + "/v1/auth/oauth/github/start?mobile=1&client_state=" + url.QueryEscape(clientState))
		if err != nil || startResp.StatusCode != http.StatusFound {
			t.Fatalf("oauth start: err=%v resp=%v", err, startResp)
		}
		startResp.Body.Close()
		loc, _ := url.Parse(startResp.Header.Get("Location"))
		state := loc.Query().Get("state")
		if loc.Query().Get("code_challenge") == "" || loc.Query().Get("code_challenge_method") != "S256" {
			t.Fatalf("expected PKCE S256 challenge on oauth start, got %q", loc.RawQuery)
		}
		var bindCookie *http.Cookie
		for _, c := range startResp.Cookies() {
			if c.Name == oauthBindCookieName {
				bindCookie = c
			}
		}
		if bindCookie == nil {
			t.Fatal("expected modex_oauth_bind cookie on oauth start")
		}

		// Missing bind cookie must fail closed with 400 without consuming real flow? (Check separately below.)
		cbReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/auth/oauth/github/callback?code=code123&state="+url.QueryEscape(state), nil)
		cbReq.AddCookie(bindCookie)
		cbResp, err := noRedirect.Do(cbReq)
		if err != nil || cbResp.StatusCode != http.StatusFound {
			t.Fatalf("oauth callback: err=%v resp=%v", err, cbResp)
		}
		cbResp.Body.Close()
		cbLoc, _ := url.Parse(cbResp.Header.Get("Location"))
		if cbLoc.Query().Get("client_state") != clientState {
			t.Fatalf("expected echoed client_state %q, got %q", clientState, cbResp.Header.Get("Location"))
		}
		ticket := cbLoc.Query().Get("ticket")
		if ticket == "" {
			t.Fatalf("missing mobile oauth ticket in %q", cbResp.Header.Get("Location"))
		}
		exResp, err := http.Post(ts.URL+"/v1/auth/oauth/exchange", "application/json", strings.NewReader(`{"ticket":`+mustQuote(ticket)+`,"device_label":"pixel"}`))
		if err != nil || exResp.StatusCode != http.StatusOK {
			t.Fatalf("oauth exchange: err=%v resp=%v", err, exResp)
		}
		var out struct {
			Account relayproto.AccountProfile `json:"account"`
		}
		_ = json.NewDecoder(exResp.Body).Decode(&out)
		exResp.Body.Close()
		return out.Account.Email + "|" + out.Account.OwnerID
	}

	resPrivate := runMobileOAuth("private_verified")
	if !strings.HasPrefix(resPrivate, "primary-verified@example.com|") {
		t.Fatalf("expected primary verified email from /user/emails, got %q", resPrivate)
	}

	resSpoof := runMobileOAuth("unverified_spoof")
	if strings.HasPrefix(resSpoof, "victim@example.com|") || strings.HasSuffix(resSpoof, "|"+victim.ID) {
		t.Fatalf("unverified GitHub email must never link to existing owner: got %q victim=%s", resSpoof, victim.ID)
	}
}

func TestStoreResourceCapsAndTokenPruning(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	store.SetLimits(StoreLimits{
		MaxOwners:               2,
		MaxHostsPerOwner:        2,
		MaxClientTokensPerOwner: 2,
		MaxHostTokensPerHost:    2,
	})

	o1, err := store.RegisterAccount("one@example.com", "password1234", "One")
	if err != nil {
		t.Fatalf("o1: %v", err)
	}
	o2, err := store.FindOrCreateOAuthOwner("github", "2002", "two@example.com", "Two", true)
	if err != nil {
		t.Fatalf("o2: %v", err)
	}

	// Owner limit blocks new password and OAuth signups, but existing OAuth user still signs in.
	if _, err := store.RegisterAccount("three@example.com", "password1234", "Three"); !errors.Is(err, ErrOwnerLimitReached) {
		t.Fatalf("expected ErrOwnerLimitReached on password signup, got %v", err)
	}
	if _, err := store.FindOrCreateOAuthOwner("github", "3003", "three@example.com", "Three", true); !errors.Is(err, ErrOwnerLimitReached) {
		t.Fatalf("expected ErrOwnerLimitReached on OAuth signup, got %v", err)
	}
	if again, err := store.FindOrCreateOAuthOwner("github", "2002", "two@example.com", "Two", true); err != nil || again.ID != o2.ID {
		t.Fatalf("existing OAuth owner sign-in must succeed at cap: %+v err=%v", again, err)
	}

	srv := NewServer(store, Config{Mode: "all", Auth: AuthConfig{AllowRegistration: true}})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	capResp, err := http.Post(ts.URL+"/v1/auth/register", "application/json", strings.NewReader(`{"email":"three@example.com","password":"password1234"}`))
	if err != nil || capResp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when owner capacity reached, got err=%v resp=%v", err, capResp)
	}
	capResp.Body.Close()

	// Host cap + DeleteHost frees slot + device approval API respects cap & pin dedup.
	h1, err := store.RegisterHostWithSSH(o1.ID, "", "Host 1", relayproto.HostKindRelay, "dev", relayproto.CertFingerprint([]byte("pin1")), "")
	if err != nil {
		t.Fatalf("h1: %v", err)
	}
	if _, err := store.RegisterHostWithSSH(o1.ID, "", "Host 2", relayproto.HostKindRelay, "dev", relayproto.CertFingerprint([]byte("pin2")), ""); err != nil {
		t.Fatalf("h2: %v", err)
	}
	if _, err := store.RegisterHostWithSSH(o1.ID, "", "Host 3", relayproto.HostKindRelay, "dev", relayproto.CertFingerprint([]byte("pin3")), ""); !errors.Is(err, ErrHostLimitReached) {
		t.Fatalf("expected ErrHostLimitReached, got %v", err)
	}
	if err := store.DeleteHost(o1.ID, h1.ID); err != nil {
		t.Fatalf("DeleteHost: %v", err)
	}
	if _, err := store.RegisterHostWithSSH(o1.ID, "", "Host 3", relayproto.HostKindRelay, "dev", relayproto.CertFingerprint([]byte("pin3")), ""); err != nil {
		t.Fatalf("expected host slot freed after DeleteHost, got %v", err)
	}

	// Token pruning drops revoked tokens and enforces MaxClientTokensPerOwner keeping newest tokens.
	revTok, revRec, err := store.CreateToken(relayproto.ScopeClient, o1.ID, "", "revoked")
	if err != nil {
		t.Fatalf("CreateToken rev: %v", err)
	}
	if err := store.RevokeToken(revRec.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	tok1, _, err := store.CreateToken(relayproto.ScopeClient, o1.ID, "", "c1")
	if err != nil {
		t.Fatal(err)
	}
	tok2, _, err := store.CreateToken(relayproto.ScopeClient, o1.ID, "", "c2")
	if err != nil {
		t.Fatal(err)
	}
	tok3, _, err := store.CreateToken(relayproto.ScopeClient, o1.ID, "", "c3")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := store.Authenticate(revTok); ok {
		t.Fatalf("revoked token should stay invalid")
	}
	if _, ok := store.Authenticate(tok1); ok {
		t.Fatalf("oldest client token beyond cap should be evicted")
	}
	if _, ok := store.Authenticate(tok2); !ok {
		t.Fatalf("second newest token must remain valid")
	}
	if _, ok := store.Authenticate(tok3); !ok {
		t.Fatalf("newest token must remain valid")
	}
	if got := len(store.ListTokens()); got != 2 {
		t.Fatalf("expected 2 stored tokens after pruning, got %d", got)
	}
}

func TestClientIPLoopbackProxyTrustAndSpoofRejection(t *testing.T) {
	reqLoopCF := httptest.NewRequest(http.MethodGet, "/", nil)
	reqLoopCF.RemoteAddr = "127.0.0.1:41234"
	reqLoopCF.Header.Set("CF-Connecting-IP", "198.51.100.7")
	reqLoopCF.Header.Set("X-Real-IP", "198.51.100.8")
	if got := clientIP(reqLoopCF); got != "198.51.100.7" {
		t.Fatalf("expected CF-Connecting-IP from loopback proxy, got %q", got)
	}

	reqLoopXFF := httptest.NewRequest(http.MethodGet, "/", nil)
	reqLoopXFF.RemoteAddr = "[::1]:41234"
	reqLoopXFF.Header.Set("CF-Connecting-IP", "not-an-ip")
	reqLoopXFF.Header.Set("X-Forwarded-For", "203.0.113.9, 10.0.0.1")
	if got := clientIP(reqLoopXFF); got != "203.0.113.9" {
		t.Fatalf("expected first valid X-Forwarded-For IP from ::1 proxy, got %q", got)
	}

	reqDirectSpoof := httptest.NewRequest(http.MethodGet, "/", nil)
	reqDirectSpoof.RemoteAddr = "192.0.2.50:55555"
	reqDirectSpoof.Header.Set("CF-Connecting-IP", "1.2.3.4")
	reqDirectSpoof.Header.Set("X-Real-IP", "5.6.7.8")
	reqDirectSpoof.Header.Set("X-Forwarded-For", "9.9.9.9")
	if got := clientIP(reqDirectSpoof); got != "192.0.2.50" {
		t.Fatalf("direct peer must ignore spoofed proxy headers, got %q", got)
	}
}

func TestDeviceAuthClientFlowBrowserAndPoll(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatalf("OpenStore: %v", err)
	}
	store.SetLimits(StoreLimits{MaxHostsPerOwner: 1})
	owner, err := store.RegisterAccount("clientflow@example.com", "password1234", "Client Owner")
	if err != nil {
		t.Fatalf("RegisterAccount: %v", err)
	}
	// Exhaust host limit to prove client sign-in never registers a host or hits host cap.
	if _, err := store.RegisterHostWithSSH(owner.ID, "", "Existing Host", relayproto.HostKindRelay, "dev", relayproto.CertFingerprint([]byte("existing-host")), "/home/dev/.local/state/modex-phone"); err != nil {
		t.Fatalf("RegisterHostWithSSH: %v", err)
	}

	srv := NewServer(store, Config{
		Mode: "all",
		Auth: AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Invalid mode rejected with 400.
	badResp, err := http.Post(ts.URL+"/v1/auth/device/start", "application/json", strings.NewReader(`{"mode":"admin"}`))
	if err != nil {
		t.Fatalf("post bad mode: %v", err)
	}
	badResp.Body.Close()
	if badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid mode, got %d", badResp.StatusCode)
	}

	// Start client device login.
	startBody, _ := json.Marshal(relayproto.DeviceStartRequest{
		Mode:        "client",
		DeviceLabel: "Modex Desktop (arch)",
	})
	sresp, err := http.Post(ts.URL+"/v1/auth/device/start", "application/json", bytes.NewReader(startBody))
	if err != nil || sresp.StatusCode != http.StatusOK {
		t.Fatalf("client device start failed: err=%v resp=%v", err, sresp)
	}
	var started relayproto.DeviceStartResponse
	if err := json.NewDecoder(sresp.Body).Decode(&started); err != nil {
		t.Fatalf("decode start: %v", err)
	}
	sresp.Body.Close()
	if started.Mode != "client" || started.DeviceCode == "" || started.UserCode == "" {
		t.Fatalf("unexpected client device start: %+v", started)
	}

	// Sign in via browser and load /auth/device?code=...
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	lresp, err := client.PostForm(ts.URL+"/login", url.Values{
		"email":    {"clientflow@example.com"},
		"password": {"password1234"},
		"next":     {"/auth/device?code=" + started.UserCode},
	})
	if err != nil || lresp.StatusCode != http.StatusSeeOther {
		t.Fatalf("web login failed: err=%v resp=%v", err, lresp)
	}
	cookies := lresp.Cookies()
	lresp.Body.Close()

	dreq, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/device?code="+started.UserCode, nil)
	for _, c := range cookies {
		dreq.AddCookie(c)
	}
	dresp, err := client.Do(dreq)
	if err != nil || dresp.StatusCode != http.StatusOK {
		t.Fatalf("GET /auth/device failed: err=%v resp=%v", err, dresp)
	}
	var htmlBuf bytes.Buffer
	_, _ = htmlBuf.ReadFrom(dresp.Body)
	dresp.Body.Close()
	htmlStr := htmlBuf.String()
	for _, want := range []string{"Sign in client", "Sign in to Modex Cloud", "Modex Desktop (arch)", "Approve sign-in"} {
		if !strings.Contains(htmlStr, want) {
			t.Fatalf("expected %q in client device page, got: %s", want, htmlStr)
		}
	}
	marker := `name="csrf" value="`
	idx := strings.Index(htmlStr, marker)
	if idx < 0 {
		t.Fatal("missing csrf token in device page")
	}
	csrf := htmlStr[idx+len(marker):]
	csrf = csrf[:strings.IndexByte(csrf, '"')]

	// Posting without confirm_client must show the client confirmation screen instead of minting a token.
	unconfirmedForm := url.Values{"csrf": {csrf}, "code": {started.UserCode}, "action": {"approve"}}
	ucReq, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/device", strings.NewReader(unconfirmedForm.Encode()))
	ucReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		ucReq.AddCookie(c)
	}
	ucResp, err := client.Do(ucReq)
	if err != nil || ucResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/device unconfirmed failed: err=%v resp=%v", err, ucResp)
	}
	var ucBuf bytes.Buffer
	_, _ = ucBuf.ReadFrom(ucResp.Body)
	ucResp.Body.Close()
	if !strings.Contains(ucBuf.String(), `name="confirm_client" value="1"`) || strings.Contains(ucBuf.String(), "Client signed in to your Modex account.") {
		t.Fatalf("expected client confirmation interstitial before approval, got: %s", ucBuf.String())
	}

	// Approve via browser form with confirm_client=1.
	form := url.Values{"csrf": {csrf}, "code": {started.UserCode}, "action": {"approve"}, "confirm_client": {"1"}}
	areq, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/device", strings.NewReader(form.Encode()))
	areq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range cookies {
		areq.AddCookie(c)
	}
	aresp, err := client.Do(areq)
	if err != nil || aresp.StatusCode != http.StatusOK {
		t.Fatalf("POST /auth/device approve failed: err=%v resp=%v", err, aresp)
	}
	var approveBuf bytes.Buffer
	_, _ = approveBuf.ReadFrom(aresp.Body)
	aresp.Body.Close()
	if !strings.Contains(approveBuf.String(), "Client signed in to your Modex account.") {
		t.Fatalf("expected client approval confirmation, got: %s", approveBuf.String())
	}

	// Poll returns ScopeClient token once, no host fields, and second poll is expired.
	pollOnce := func() relayproto.DevicePollResponse {
		pr, perr := http.Post(ts.URL+"/v1/auth/device/poll", "application/json", strings.NewReader(`{"device_code":`+mustQuote(started.DeviceCode)+`}`))
		if perr != nil {
			t.Fatalf("poll: %v", perr)
		}
		defer pr.Body.Close()
		var out relayproto.DevicePollResponse
		_ = json.NewDecoder(pr.Body).Decode(&out)
		return out
	}
	first := pollOnce()
	if first.Status != "approved" || first.Mode != "client" || first.ClientToken == "" || first.HostID != "" || first.HostToken != "" || first.Account == nil || first.Account.Email != "clientflow@example.com" {
		t.Fatalf("unexpected first poll response: %+v", first)
	}
	if second := pollOnce(); second.Status != "expired" {
		t.Fatalf("expected second poll expired (one-time delivery), got %+v", second)
	}
	if got := len(store.HostsForOwner(owner.ID)); got != 1 {
		t.Fatalf("expected host count to stay 1, got %d", got)
	}

	// Minted token works on client endpoints (GET /v1/hosts, POST /v1/account/ssh-keys).
	hreq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/hosts", nil)
	hreq.Header.Set("Authorization", "Bearer "+first.ClientToken)
	hresp, err := http.DefaultClient.Do(hreq)
	if err != nil || hresp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/hosts with client token failed: err=%v resp=%v", err, hresp)
	}
	hresp.Body.Close()

	// Minted token must be rejected on host-only endpoint.
	hkReq, _ := http.NewRequest(http.MethodGet, ts.URL+"/v1/host/authorized-keys", nil)
	hkReq.Header.Set("Authorization", "Bearer "+first.ClientToken)
	hkResp, err := http.DefaultClient.Do(hkReq)
	if err != nil {
		t.Fatalf("GET /v1/host/authorized-keys: %v", err)
	}
	hkResp.Body.Close()
	if hkResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 on host-only endpoint with client token, got %d", hkResp.StatusCode)
	}

	// Denied client device flow returns denied.
	denyStart, _ := json.Marshal(relayproto.DeviceStartRequest{Mode: "client", DeviceLabel: "Denied Laptop"})
	dsr, err := http.Post(ts.URL+"/v1/auth/device/start", "application/json", bytes.NewReader(denyStart))
	if err != nil || dsr.StatusCode != http.StatusOK {
		t.Fatalf("deny start failed: %v %v", err, dsr)
	}
	var denyStarted relayproto.DeviceStartResponse
	_ = json.NewDecoder(dsr.Body).Decode(&denyStarted)
	dsr.Body.Close()
	if err := srv.approveOrDenyDevice(owner.ID, denyStarted.UserCode, false); err != nil {
		t.Fatalf("deny device: %v", err)
	}
	dpr, err := http.Post(ts.URL+"/v1/auth/device/poll", "application/json", strings.NewReader(`{"device_code":`+mustQuote(denyStarted.DeviceCode)+`}`))
	if err != nil {
		t.Fatalf("deny poll: %v", err)
	}
	var denyOut relayproto.DevicePollResponse
	_ = json.NewDecoder(dpr.Body).Decode(&denyOut)
	dpr.Body.Close()
	if denyOut.Status != "denied" || denyOut.ClientToken != "" {
		t.Fatalf("expected denied without token, got %+v", denyOut)
	}
}

func TestOAuthPreventsPreAccountHijackingAndAllowsOAuthCrossLink(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	pwOwner, err := store.RegisterAccount("victim@example.com", "attacker-chosen-password", "PreRegistered")
	if err != nil {
		t.Fatalf("RegisterAccount: %v", err)
	}
	if _, err := store.FindOrCreateOAuthOwner("google", "g-123", "victim@example.com", "Victim", true); err == nil {
		t.Fatal("expected OAuth auto-link onto unverified password account to be rejected")
	}
	store.mu.RLock()
	stillUnlinked := len(store.state.Owners[pwOwner.ID].OAuthIdentities) == 0
	store.mu.RUnlock()
	if !stillUnlinked {
		t.Fatal("password owner's OAuthIdentities was mutated on rejected auto-link")
	}

	// OAuth-only account created by Google may still auto-link GitHub with same verified email.
	o1, err := store.FindOrCreateOAuthOwner("google", "g-999", "oauth-only@example.com", "OAuth User", true)
	if err != nil {
		t.Fatalf("first OAuth create: %v", err)
	}
	o2, err := store.FindOrCreateOAuthOwner("github", "gh-999", "oauth-only@example.com", "OAuth User", true)
	if err != nil || o2.ID != o1.ID {
		t.Fatalf("expected OAuth-only cross-link to succeed with same owner ID: o1=%s o2=%s err=%v", o1.ID, o2.ID, err)
	}
}
