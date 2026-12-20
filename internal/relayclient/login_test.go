package relayclient

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/cloud"
	"github.com/warmdev/modex/internal/relayproto"
)

func genTestPubKey(t *testing.T) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("gen key: %v", err)
	}
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		t.Fatalf("ssh pub: %v", err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub)))
}

func TestSyncAuthorizedKeysPreservesUserKeysAndRejectsMalformed(t *testing.T) {
	home := t.TempDir()
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	userKey := genTestPubKey(t) + " personal@laptop"
	staleModex := genTestPubKey(t) + " # modex-cloud-key:old"
	authPath := filepath.Join(sshDir, "authorized_keys")
	if err := os.WriteFile(authPath, []byte(userKey+"\n"+staleModex+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	phoneKey := genTestPubKey(t)
	err := SyncAuthorizedKeys(home, []relayproto.SSHKeySummary{
		{ID: "k1", PublicKey: phoneKey},
		{ID: "bad", PublicKey: `command="/bin/sh" ` + genTestPubKey(t)},
		{ID: "newline", PublicKey: phoneKey + "\nextra"},
	})
	if err != nil {
		t.Fatalf("SyncAuthorizedKeys: %v", err)
	}
	raw, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if !strings.Contains(text, userKey) {
		t.Fatalf("existing user key was lost: %s", text)
	}
	if strings.Contains(text, "modex-cloud-key:old") {
		t.Fatalf("stale modex key was not removed: %s", text)
	}
	if !strings.Contains(text, phoneKey+" # modex-cloud-key:k1") {
		t.Fatalf("new phone key missing: %s", text)
	}
	if strings.Contains(text, "command=") || strings.Contains(text, "modex-cloud-key:bad") {
		t.Fatalf("injected key was accepted: %s", text)
	}
}

func TestLoginAndConfigureEndToEnd(t *testing.T) {
	store, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.RegisterAccount("bradar@example.com", "password1234", "Bradar")
	if err != nil {
		t.Fatal(err)
	}
	clientToken, _, err := store.CreateToken(relayproto.ScopeClient, owner.ID, "", "approver")
	if err != nil {
		t.Fatal(err)
	}
	srv := cloud.NewServer(store, cloud.Config{
		Mode: "all",
		Auth: cloud.AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	stateDir := t.TempDir()
	relayCfgPath := filepath.Join(stateDir, "relay.json")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := LoginAndConfigure(ctx, LoginOptions{
		ControlURL:    ts.URL,
		HostName:      "Workstation",
		StateDir:      stateDir,
		RelayConfig:   relayCfgPath,
		NoBrowser:     true,
		NoSyncSSHKeys: true,
		PollInterval:  50 * time.Millisecond,
		OnPrompt: func(started relayproto.DeviceStartResponse) {
			go func() {
				req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/device/approve",
					strings.NewReader(`{"user_code":"`+started.UserCode+`"}`))
				req.Header.Set("Authorization", "Bearer "+clientToken)
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if err == nil {
					resp.Body.Close()
				}
			}()
		},
	})
	if err != nil {
		t.Fatalf("LoginAndConfigure: %v", err)
	}
	if res.Account == nil || res.Account.Email != "bradar@example.com" || res.Account.OwnerID != owner.ID {
		t.Fatalf("unexpected account: %+v", res.Account)
	}
	loaded, err := LoadConfig(relayCfgPath)
	if err != nil {
		t.Fatalf("LoadConfig saved relay.json: %v", err)
	}
	if loaded.HostID != res.Config.HostID || loaded.HostToken != res.Config.HostToken || loaded.HostName != "Workstation" {
		t.Fatalf("saved config mismatch: %+v vs %+v", loaded, res.Config)
	}
}

func TestWindowsOpenSSHHelpers(t *testing.T) {
	paths := localSSHHostKeyPaths("windows", `D:\ProgramData`)
	if len(paths) != 3 || !strings.HasSuffix(paths[0], filepath.Join("ssh", "ssh_host_ed25519_key.pub")) || !strings.HasPrefix(paths[0], `D:\ProgramData`) {
		t.Fatalf("unexpected Windows host key paths: %v", paths)
	}
	defPaths := localSSHHostKeyPaths("windows", "")
	if len(defPaths) != 3 || !strings.HasPrefix(defPaths[0], `C:\ProgramData`) {
		t.Fatalf("unexpected default Windows host key paths: %v", defPaths)
	}

	if got := normalizeSSHUsername(`WORKSTATION\alice`, "windows", "workstation", "workstation.local", ""); got != "alice" {
		t.Fatalf("expected local COMPUTERNAME prefix stripped, got %q", got)
	}
	if got := normalizeSSHUsername(`CORPDOMAIN\alice`, "windows", "MYLAPTOP", "mylaptop.corp", ""); got != `CORPDOMAIN\alice` {
		t.Fatalf("expected distinct AD domain preserved, got %q", got)
	}
	if got := normalizeSSHUsername("", "windows", "PC", "PC", "alice"); got != "alice" {
		t.Fatalf("expected USERNAME fallback, got %q", got)
	}

	if !hasAdminAuthorizedKeysRule("# comment\nMatch Group administrators\n  AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys\n") {
		t.Fatal("expected administrators_authorized_keys rule detection")
	}
	if hasAdminAuthorizedKeysRule("# Match Group administrators\n# AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys\n") {
		t.Fatal("commented-out administrators_authorized_keys should not match")
	}

	psSnippet := formatWindowsAdminKeysPowerShellSnippet([]string{
		"ssh-ed25519 AAAA1 # modex-cloud-key:1",
		"ssh-ed25519 AAAA2 o'brien # modex-cloud-key:2",
	})
	if !strings.Contains(psSnippet, `-Value @('ssh-ed25519 AAAA1 # modex-cloud-key:1', 'ssh-ed25519 AAAA2 o''brien # modex-cloud-key:2')`) {
		t.Fatalf("unexpected PowerShell snippet formatting: %s", psSnippet)
	}
	if strings.Contains(psSnippet, "`n") {
		t.Fatalf("unexpected literal backtick-n in PowerShell single quotes: %s", psSnippet)
	}
}

func TestLoginAndConfigureWarnsOnSSHKeySyncFailure(t *testing.T) {
	store, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.RegisterAccount("bradar2@example.com", "password1234", "Bradar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.AddSSHKey(owner.ID, "Phone", genTestPubKey(t)); err != nil {
		t.Fatal(err)
	}
	clientToken, _, err := store.CreateToken(relayproto.ScopeClient, owner.ID, "", "approver")
	if err != nil {
		t.Fatal(err)
	}
	srv := cloud.NewServer(store, cloud.Config{Mode: "all", Auth: cloud.AuthConfig{AllowRegistration: true}})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Make ~/.ssh a regular file so SyncAuthorizedKeys fails cleanly without blocking login.
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	if err := os.WriteFile(filepath.Join(fakeHome, ".ssh"), []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}

	stateDir := t.TempDir()
	relayCfgPath := filepath.Join(stateDir, "relay.json")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	res, err := LoginAndConfigure(ctx, LoginOptions{
		ControlURL:   ts.URL,
		HostName:     "WarnBox",
		StateDir:     stateDir,
		RelayConfig:  relayCfgPath,
		NoBrowser:    true,
		PollInterval: 50 * time.Millisecond,
		OnPrompt: func(started relayproto.DeviceStartResponse) {
			go func() {
				req, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/device/approve",
					strings.NewReader(`{"user_code":"`+started.UserCode+`"}`))
				req.Header.Set("Authorization", "Bearer "+clientToken)
				req.Header.Set("Content-Type", "application/json")
				resp, err := http.DefaultClient.Do(req)
				if err == nil {
					resp.Body.Close()
				}
			}()
		},
	})
	if err != nil {
		t.Fatalf("LoginAndConfigure should succeed with warning on SSH key sync failure: %v", err)
	}
	if len(res.Warnings) == 0 || !strings.Contains(res.Warnings[0], "Could not update local SSH authorized_keys") {
		t.Fatalf("expected SSH sync warning, got %v", res.Warnings)
	}
}

func TestLoginAndConfigureAutoApproveToken(t *testing.T) {
	store, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.RegisterAccount("autoapprove@example.com", "password1234", "Auto User")
	if err != nil {
		t.Fatal(err)
	}
	clientToken, _, err := store.CreateToken(relayproto.ScopeClient, owner.ID, "", "desktop-client")
	if err != nil {
		t.Fatal(err)
	}
	srv := cloud.NewServer(store, cloud.Config{
		Mode: "all",
		Auth: cloud.AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	stateDir := t.TempDir()
	relayCfgPath := filepath.Join(stateDir, "relay.json")
	prompted := false
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	res, err := LoginAndConfigure(ctx, LoginOptions{
		ControlURL:       ts.URL,
		HostName:         "AutoBox",
		StateDir:         stateDir,
		RelayConfig:      relayCfgPath,
		NoBrowser:        false,
		NoSyncSSHKeys:    true,
		AutoApproveToken: clientToken,
		PollInterval:     50 * time.Millisecond,
		OnPrompt: func(relayproto.DeviceStartResponse) {
			prompted = true
		},
	})
	if err != nil {
		t.Fatalf("LoginAndConfigure auto-approve: %v", err)
	}
	if prompted {
		t.Fatal("OnPrompt should not be called when AutoApproveToken succeeds")
	}
	loaded, err := LoadConfig(relayCfgPath)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if loaded.HostID != res.Config.HostID || loaded.HostToken != res.Config.HostToken || loaded.HostName != "AutoBox" {
		t.Fatalf("saved relay config mismatch: %+v vs %+v", loaded, res.Config)
	}

	// Bad token fails fast with unauthorized error.
	if _, err := LoginAndConfigure(ctx, LoginOptions{
		ControlURL:       ts.URL,
		HostName:         "FailBox",
		StateDir:         stateDir,
		RelayConfig:      filepath.Join(stateDir, "relay2.json"),
		NoSyncSSHKeys:    true,
		AutoApproveToken: "bad-token",
	}); err == nil || !strings.Contains(strings.ToLower(err.Error()), "unauthorized") {
		t.Fatalf("expected unauthorized error for bad AutoApproveToken, got %v", err)
	}
}

func TestValidBrowserURL(t *testing.T) {
	allowed := []string{
		"https://relay.modex.io.vn/auth/device?code=ABCD-EFGH",
		"http://127.0.0.1:8080/auth/device",
		"http://localhost:3000/auth/device",
		"http://[::1]:9000/auth/device",
	}
	for _, u := range allowed {
		if !ValidBrowserURL(u) {
			t.Fatalf("expected ValidBrowserURL(%q) == true", u)
		}
	}
	rejected := []string{
		"",
		"javascript:alert(1)",
		"data:text/html,hi",
		"file:///etc/passwd",
		"http://example.com/auth",
		"http://127.0.0.1.evil.com/auth",
		"http://localhost.evil.com/auth",
		"http://localhost@evil.com/auth",
		"https://user:pass@relay.modex.io.vn/auth",
		"https://relay.modex.io.vn/auth\r\nfoo",
	}
	for _, u := range rejected {
		if ValidBrowserURL(u) {
			t.Fatalf("expected ValidBrowserURL(%q) == false", u)
		}
	}
}
