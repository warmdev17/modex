package remotehub

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/warmdev/modex/internal/cloud"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
)

func TestCloudStoreDeviceFlowKeySyncPrepareAndSignOut(t *testing.T) {
	cStore, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := cStore.RegisterAccount("cloud@example.com", "password1234", "Cloud User")
	if err != nil {
		t.Fatal(err)
	}
	approverTok, _, err := cStore.CreateToken(relayproto.ScopeClient, owner.ID, "", "approver")
	if err != nil {
		t.Fatal(err)
	}
	hostPin := relayproto.CertFingerprint([]byte("remote-ssh-host-key"))
	linkedHost, err := cStore.RegisterHostWithSSH(owner.ID, "", "Workstation", relayproto.HostKindRelay, "warmdev", hostPin, "/home/warmdev/.local/state/modex-phone")
	if err != nil {
		t.Fatal(err)
	}

	srv := cloud.NewServer(cStore, cloud.Config{
		Mode: "all",
		Auth: cloud.AuthConfig{AllowRegistration: true},
	})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Providers check.
	prov, err := FetchAuthProviders(ctx, ts.URL, "")
	if err != nil || !prov.Password {
		t.Fatalf("FetchAuthProviders: prov=%+v err=%v", prov, err)
	}

	// Device start -> approve -> poll -> CompleteSignIn.
	started, err := StartClientDeviceLogin(ctx, ts.URL, "", "Modex Desktop (test)")
	if err != nil {
		t.Fatalf("StartClientDeviceLogin: %v", err)
	}
	if started.Mode != "client" {
		t.Fatalf("expected mode=client, got %q", started.Mode)
	}

	areq, _ := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/v1/auth/device/approve",
		strings.NewReader(`{"user_code":"`+started.UserCode+`"}`))
	areq.Header.Set("Authorization", "Bearer "+approverTok)
	areq.Header.Set("Content-Type", "application/json")
	aresp, err := http.DefaultClient.Do(areq)
	if err != nil || aresp.StatusCode != http.StatusOK {
		t.Fatalf("approve failed: err=%v resp=%v", err, aresp)
	}
	aresp.Body.Close()

	polled, err := PollClientDeviceLogin(ctx, ts.URL, "", started.DeviceCode)
	if err != nil {
		t.Fatalf("PollClientDeviceLogin: %v", err)
	}
	if polled.Status != "approved" || polled.ClientToken == "" {
		t.Fatalf("unexpected poll result: %+v", polled)
	}

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	hostStore := NewStore(stateDir)
	cloudStore := NewCloudStore(stateDir)

	status, err := cloudStore.CompleteSignIn(ctx, ts.URL, "", polled.ClientToken, polled.Account, "Modex Desktop (test)", hostStore)
	if err != nil {
		t.Fatalf("CompleteSignIn: %v", err)
	}
	if !status.SignedIn || status.DeviceKeyID == "" || !ValidFingerprint(status.DeviceKeyFingerprint) {
		t.Fatalf("unexpected status after sign-in: %+v", status)
	}
	if len(status.Hosts) != 1 || status.Hosts[0].HostID != linkedHost.ID {
		t.Fatalf("expected linked host in status, got %+v", status.Hosts)
	}

	// Verify private file permissions on POSIX.
	if runtime.GOOS != "windows" {
		for _, p := range []string{cloudStore.sessionFilePath(), cloudStore.ClientKeyPath()} {
			info, sErr := os.Stat(p)
			if sErr != nil {
				t.Fatalf("stat %s: %v", p, sErr)
			}
			if info.Mode().Perm() != 0o600 {
				t.Fatalf("expected 0600 on %s, got %o", p, info.Mode().Perm())
			}
		}
	}

	// Verify SSH key was registered in cloud store.
	if keys := cStore.ListSSHKeys(owner.ID); len(keys) != 1 {
		t.Fatalf("expected 1 registered SSH key, got %d", len(keys))
	}

	// Local relay.json inspection hides host token.
	if err := relayclient.SaveConfig(filepath.Join(stateDir, "relay.json"), relayclient.Config{
		ControlURL: ts.URL,
		HostID:     linkedHost.ID,
		HostToken:  "super-secret-host-token",
		HostName:   "LocalBox",
		SSHUser:    "warmdev",
		SSHHostPin: hostPin,
		StateDir:   stateDir,
	}); err != nil {
		t.Fatalf("SaveConfig relay.json: %v", err)
	}
	localInfo := cloudStore.InspectLocalRelay()
	if !localInfo.Linked || localInfo.HostID != linkedHost.ID || localInfo.HostName != "LocalBox" {
		t.Fatalf("unexpected InspectLocalRelay: %+v", localInfo)
	}

	// PrepareHostProfile creates CloudManaged profile and rejects missing SSH user/pin.
	if _, err := cloudStore.PrepareHostProfile(hostStore, RelayHostInfo{HostID: "incomplete", Name: "Incomplete"}); err == nil {
		t.Fatal("expected error for host missing SSH user/pin")
	}
	prof, err := cloudStore.PrepareHostProfile(hostStore, status.Hosts[0])
	if err != nil {
		t.Fatalf("PrepareHostProfile: %v", err)
	}
	if !prof.CloudManaged || prof.Mode != ModeRelay || prof.RelayHostID != linkedHost.ID || prof.IdentityPath != cloudStore.ClientKeyPath() {
		t.Fatalf("unexpected Cloud-managed profile: %+v", prof)
	}

	// SignOut clears local files, deletes CloudManaged profiles, and revokes remote key & token.
	removed, err := cloudStore.SignOut(ctx, hostStore)
	if err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if len(removed) != 1 || removed[0] != prof.ID {
		t.Fatalf("expected removed profile %q, got %v", prof.ID, removed)
	}
	if sess, _ := cloudStore.Load(); sess != nil {
		t.Fatalf("expected local session cleared, got %+v", sess)
	}
	if _, statErr := os.Stat(cloudStore.ClientKeyPath()); !os.IsNotExist(statErr) {
		t.Fatalf("expected managed key removed, statErr=%v", statErr)
	}
	if keys := cStore.ListSSHKeys(owner.ID); len(keys) != 0 {
		t.Fatalf("expected remote SSH key revoked, got %d", len(keys))
	}
	if _, ok := cStore.Authenticate(polled.ClientToken); ok {
		t.Fatal("expected remote client token revoked on sign-out")
	}
}

func TestCloudStoreRejectsLegacyRelayAndHandlesExpiredSession(t *testing.T) {
	// Pre-upgrade relay omitting mode="client".
	legacy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/auth/device/start" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":      "dev123",
				"user_code":        "ABCD-EFGH",
				"verification_url": "http://127.0.0.1/auth/device?code=ABCD-EFGH",
				"expires_in":       600,
				"interval":         2,
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer legacy.Close()

	_, err := StartClientDeviceLogin(context.Background(), legacy.URL, "", "Modex Desktop")
	if !errors.Is(err, ErrClientDeviceFlowUnsupported) {
		t.Fatalf("expected ErrClientDeviceFlowUnsupported, got %v", err)
	}

	// Expired session cleanup via Status(refresh=true).
	cStore, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := cStore.RegisterAccount("exp@example.com", "password1234", "Exp User")
	if err != nil {
		t.Fatal(err)
	}
	tok, tokRec, err := cStore.CreateToken(relayproto.ScopeClient, owner.ID, "", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	hostPin := relayproto.CertFingerprint([]byte("exp-host"))
	linkedHost, err := cStore.RegisterHostWithSSH(owner.ID, "", "ExpHost", relayproto.HostKindRelay, "dev", hostPin, "/home/dev/.local/state/modex-phone")
	if err != nil {
		t.Fatal(err)
	}
	srv := cloud.NewServer(cStore, cloud.Config{Mode: "all", Auth: cloud.AuthConfig{AllowRegistration: true}})
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	hostStore := NewStore(stateDir)
	cloudStore := NewCloudStore(stateDir)
	if _, err := cloudStore.CompleteSignIn(context.Background(), ts.URL, "", tok, nil, "Modex Desktop", hostStore); err != nil {
		t.Fatalf("CompleteSignIn: %v", err)
	}
	if _, err := cloudStore.PrepareHostProfile(hostStore, RelayHostInfo{
		HostID:     linkedHost.ID,
		Name:       linkedHost.Name,
		SSHUser:    linkedHost.SSHUser,
		SSHHostPin: linkedHost.SSHHostPin,
		StateDir:   linkedHost.StateDir,
	}); err != nil {
		t.Fatalf("PrepareHostProfile: %v", err)
	}
	// Revoke token server-side.
	_ = cStore.RevokeToken(tokRec.ID)

	st := cloudStore.Status(context.Background(), hostStore, true, "", "")
	if st.SignedIn || !st.SessionExpired {
		t.Fatalf("expected SignedIn=false SessionExpired=true, got %+v", st)
	}
	if saved, _ := hostStore.List(); len(saved) != 0 {
		t.Fatalf("expected Cloud-managed profile removed on session expiry, got %+v", saved)
	}
	if sess, _ := cloudStore.Load(); sess != nil {
		t.Fatalf("expected saved session wiped on expiry, got %+v", sess)
	}
}

func TestCloudProfileIDAndSyncToken(t *testing.T) {
	id1 := CloudProfileID("host-abc_123")
	if id1 != "cloud_host-abc_123" || !hostIDPattern.MatchString(id1) {
		t.Fatalf("unexpected deterministic CloudProfileID: %q", id1)
	}
	longID := CloudProfileID(strings.Repeat("x", 80) + "/weird")
	if !hostIDPattern.MatchString(longID) || len(longID) > 64 {
		t.Fatalf("invalid sanitized CloudProfileID: %q (len %d)", longID, len(longID))
	}

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	hostStore := NewStore(stateDir)
	pin := relayproto.CertFingerprint([]byte("sync-host"))
	manual, err := hostStore.Upsert(SaveHostInput{
		Name:            "Manual SSH",
		Mode:            ModeDirect,
		Host:            "10.0.0.5",
		Port:            22,
		User:            "dev",
		HostFingerprint: pin,
		IdentityPath:    "~/.ssh/id_ed25519",
	})
	if err != nil {
		t.Fatal(err)
	}
	sameSrv, err := hostStore.Upsert(SaveHostInput{
		ID:              CloudProfileID("h1"),
		Name:            "Same Relay",
		Mode:            ModeRelay,
		User:            "dev",
		HostFingerprint: pin,
		IdentityPath:    "~/.ssh/id_ed25519",
		RelayURL:        "https://relay.example.com",
		RelayHostID:     "h1",
		RelayToken:      "old-tok",
		CloudManaged:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherSrv, err := hostStore.Upsert(SaveHostInput{
		ID:              CloudProfileID("h2"),
		Name:            "Other Relay",
		Mode:            ModeRelay,
		User:            "dev",
		HostFingerprint: pin,
		IdentityPath:    "~/.ssh/id_ed25519",
		RelayURL:        "https://other.example.com",
		RelayHostID:     "h2",
		RelayToken:      "other-tok",
		CloudManaged:    true,
	})
	if err != nil {
		t.Fatal(err)
	}

	if err := hostStore.SyncCloudManagedToken("https://relay.example.com", "", "new-tok"); err != nil {
		t.Fatal(err)
	}
	gotSame, err := hostStore.Get(sameSrv.ID)
	if err != nil || gotSame.RelayToken != "new-tok" {
		t.Fatalf("expected sameSrv token rotated, got %+v err=%v", gotSame, err)
	}
	if _, err := hostStore.Get(otherSrv.ID); !errors.Is(err, ErrHostNotFound) {
		t.Fatalf("expected otherSrv removed, err=%v", err)
	}
	if _, err := hostStore.Get(manual.ID); err != nil {
		t.Fatalf("expected manual profile preserved, err=%v", err)
	}
}
