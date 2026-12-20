package tui

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/cloud"
	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

func TestTUICloudLoginConnectLinkAndLogout(t *testing.T) {
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	t.Setenv("USERPROFILE", fakeHome)
	if err := os.MkdirAll(filepath.Join(fakeHome, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}

	cStore, err := cloud.OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := cStore.RegisterAccount("tui@example.com", "password1234", "TUI User")
	if err != nil {
		t.Fatal(err)
	}
	approverTok, _, err := cStore.CreateToken(relayproto.ScopeClient, owner.ID, "", "approver")
	if err != nil {
		t.Fatal(err)
	}
	hostPin := relayproto.CertFingerprint([]byte("tui-cloud-host"))
	linkedHost, err := cStore.RegisterHostWithSSH(owner.ID, "", "Cloud Box", relayproto.HostKindRelay, "warmdev", hostPin, "/home/warmdev/.local/state/modex-phone")
	if err != nil {
		t.Fatal(err)
	}

	cSrv := cloud.NewServer(cStore, cloud.Config{
		Mode: "all",
		Auth: cloud.AuthConfig{AllowRegistration: true},
	})
	defer cSrv.Close()
	ts := httptest.NewServer(cSrv.Handler())
	defer ts.Close()

	stateDir := filepath.Join(t.TempDir(), "state")
	if err := hoststate.EnsurePrivateDir(stateDir); err != nil {
		t.Fatal(err)
	}
	var openedURL string
	m := NewModel(context.Background(), Options{
		StateDir:   stateDir,
		ConfigPath: filepath.Join(t.TempDir(), "tui.json"),
		Dialer: func(context.Context, string, supervisor.HubDialOptions) (HubTransport, supervisor.Endpoint, error) {
			return newFakeHubTransport("local-inst"), supervisor.Endpoint{}, nil
		},
		RemoteDialer: func(context.Context, remotehub.HostProfile, string, supervisor.HubDialOptions) (HubTransport, error) {
			return &fakeRemoteHubTransport{fakeHubTransport: newFakeHubTransport("cloud-inst"), transport: "relay"}, nil
		},
		OpenBrowser: func(u string) error {
			openedURL = u
			return nil
		},
	})
	defer m.closeHub()
	m.cloudPollInterval = 30 * time.Millisecond

	// 1. /cloud login <url> -> prompt msg -> approve -> done msg.
	_, startCmd := m.handleCloudSlash("login " + ts.URL)
	if startCmd == nil {
		t.Fatal("expected startCmd from /cloud login")
	}
	promptMsg := startCmd()
	lp, ok := promptMsg.(cloudLoginPromptMsg)
	if !ok || lp.err != nil || lp.started.UserCode == "" {
		t.Fatalf("unexpected cloudLoginPromptMsg: %#v", promptMsg)
	}
	if openedURL != lp.started.VerificationURL {
		t.Fatalf("expected OpenBrowser(%q), got %q", lp.started.VerificationURL, openedURL)
	}
	_, pollCmd := m.Update(lp)
	if m.overlay != OverlayCloud || m.cloudPendingCode != lp.started.UserCode {
		t.Fatalf("expected OverlayCloud with pending code, got overlay=%v code=%q", m.overlay, m.cloudPendingCode)
	}
	if pollCmd == nil {
		t.Fatal("expected pollCmd after cloudLoginPromptMsg")
	}

	// Approve externally before executing pollCmd.
	areq, _ := http.NewRequest(http.MethodPost, ts.URL+"/v1/auth/device/approve", strings.NewReader(`{"user_code":"`+lp.started.UserCode+`"}`))
	areq.Header.Set("Authorization", "Bearer "+approverTok)
	areq.Header.Set("Content-Type", "application/json")
	aresp, err := http.DefaultClient.Do(areq)
	if err != nil || aresp.StatusCode != http.StatusOK {
		t.Fatalf("approve failed: err=%v resp=%v", err, aresp)
	}
	aresp.Body.Close()

	doneMsg := pollCmd()
	ld, ok := doneMsg.(cloudLoginDoneMsg)
	if !ok || ld.err != nil || !ld.status.SignedIn {
		t.Fatalf("unexpected cloudLoginDoneMsg: %#v", doneMsg)
	}
	_, _ = m.Update(ld)
	if m.cloudPendingCode != "" || m.cloudStatus == nil || !m.cloudStatus.SignedIn {
		t.Fatalf("expected signed-in status after login, got %+v", m.cloudStatus)
	}

	// 2. Cloud host appears in OverlayCloud and selecting it connects.
	opts := m.cloudOverlayOptions()
	var hostOpt *PickerOption
	for i := range opts {
		if opts[i].ID == "cloud:host:"+linkedHost.ID {
			hostOpt = &opts[i]
			break
		}
	}
	if hostOpt == nil {
		t.Fatalf("expected Cloud Box in OverlayCloud options, got %+v", opts)
	}
	_ = m.handleCloudOverlaySelection(*hostOpt)
	expectedProfID := remotehub.CloudProfileID(linkedHost.ID)
	if m.activeHostID != expectedProfID {
		t.Fatalf("expected activeHostID=%q, got %q", expectedProfID, m.activeHostID)
	}

	// 3. /cloud link auto-approves while signed in and writes relay.json.
	_, linkCmd := m.handleCloudSlash("link " + ts.URL)
	if linkCmd == nil {
		t.Fatal("expected linkCmd from /cloud link")
	}
	linkMsg := linkCmd()
	linkDone, ok := linkMsg.(cloudHostLinkDoneMsg)
	if !ok || linkDone.err != nil || !linkDone.autoApproved {
		t.Fatalf("unexpected cloudHostLinkDoneMsg: %#v", linkMsg)
	}
	if _, err := relayclient.LoadConfig(filepath.Join(stateDir, "relay.json")); err != nil {
		t.Fatalf("expected relay.json created by /cloud link: %v", err)
	}
	_, _ = m.Update(linkDone)

	// 4. /cloud logout clears session, revokes token, and switches active host back to local.
	_, logoutCmd := m.handleCloudSlash("logout")
	if logoutCmd == nil {
		t.Fatal("expected logoutCmd from /cloud logout")
	}
	logoutMsg := logoutCmd()
	lo, ok := logoutMsg.(cloudLogoutDoneMsg)
	if !ok || lo.err != nil {
		t.Fatalf("unexpected cloudLogoutDoneMsg: %#v", logoutMsg)
	}
	_, _ = m.Update(lo)
	if m.activeHostID != remotehub.LocalProfileID {
		t.Fatalf("expected activeHostID reset to local on logout, got %q", m.activeHostID)
	}
	if sess, _ := m.cloudStore.Load(); sess != nil {
		t.Fatalf("expected cloud session cleared on logout, got %+v", sess)
	}

	// 5. Esc cancels pending Cloud login cleanly.
	m.overlay = OverlayCloud
	m.cloudPendingCode = "WXYZ-1234"
	m.cloudPendingKind = "login"
	_, _ = m.handleOverlayKey(tea.KeyMsg{Type: tea.KeyEsc})
	if m.overlay != OverlayNone || m.cloudPendingCode != "" {
		t.Fatalf("expected Esc to close OverlayCloud and clear pending code, got overlay=%v code=%q", m.overlay, m.cloudPendingCode)
	}
}
