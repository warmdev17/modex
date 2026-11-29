package cloud

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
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

func TestAuthRegisterLoginSubscriptionAndSSHKeys(t *testing.T) {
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
	if !prov.Password || !prov.RegistrationOpen || prov.Google || prov.GitHub {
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
	if !strings.HasPrefix(regOut.Token, "mxc_client_") || regOut.Account.Email != "bradar@example.com" || regOut.Account.Plan != relayproto.PlanBasic {
		t.Fatalf("unexpected register output: %+v", regOut)
	}

	// Upgrade to Plus
	if _, err := store.SetOwnerPlanByEmailOrID("bradar@example.com", relayproto.PlanPlus); err != nil {
		t.Fatalf("SetOwnerPlan: %v", err)
	}

	// Wrong password fails
	badResp, err := http.Post(ts.URL+"/v1/auth/login", "application/json", strings.NewReader(`{"email":"bradar@example.com","password":"wrong-password"}`))
	if err != nil || badResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for bad password, got %v %v", err, badResp)
	}
	badResp.Body.Close()

	// Correct login reflects Plus plan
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
	if loginOut.Account.Plan != relayproto.PlanPlus || loginOut.Account.Subscription.MaxConcurrentAgents != 5 {
		t.Fatalf("expected plus subscription: %+v", loginOut.Account)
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
	owner, err := store.RegisterAccount("owner@example.com", "password1234", "Owner", relayproto.PlanPlus)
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
	if approved.Status != "approved" || approved.HostID == "" || !strings.HasPrefix(approved.HostToken, "mxc_host_") || approved.Account == nil || approved.Account.Plan != relayproto.PlanPlus {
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
