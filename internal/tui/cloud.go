package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
	"github.com/warmdev/modex/internal/remotehub"
)

type cloudStatusMsg struct {
	gen    uint64
	status remotehub.PublicCloudStatus
}

type cloudLoginPromptMsg struct {
	gen           uint64
	serverURL     string
	deviceLabel   string
	started       relayproto.DeviceStartResponse
	browserOpened bool
	err           error
}

type cloudLoginDoneMsg struct {
	gen    uint64
	status remotehub.PublicCloudStatus
	err    error
}

type cloudHostLinkPromptMsg struct {
	gen           uint64
	serverURL     string
	hostName      string
	sshUser       string
	sshPin        string
	stateDir      string
	started       relayproto.DeviceStartResponse
	browserOpened bool
	err           error
}

type cloudHostLinkDoneMsg struct {
	gen           uint64
	autoApproved  bool
	expectedToken string
	hostName      string
	hostID        string
	warnings      []string
	err           error
}

type cloudLogoutDoneMsg struct {
	gen     uint64
	removed []string
	err     error
}

func (m *Model) ensureCloudStore() *remotehub.CloudStore {
	if m.cloudStore != nil {
		return m.cloudStore
	}
	if strings.TrimSpace(m.opts.StateDir) != "" {
		m.cloudStore = remotehub.NewCloudStore(m.opts.StateDir)
	}
	return m.cloudStore
}

func (m *Model) cancelPendingCloud() {
	m.cloudGen++
	if m.cloudCancel != nil {
		m.cloudCancel()
		m.cloudCancel = nil
	}
	m.cloudPendingCode = ""
	m.cloudPendingURL = ""
	m.cloudPendingKind = ""
	m.cloudLoading = false
}

func (m *Model) openCloudOverlay() tea.Cmd {
	m.pendingResume = false
	m.overlay = OverlayCloud
	m.ovFilter = ""
	m.ovSelected = 0
	return m.refreshCloudStatusCmd()
}

func (m *Model) refreshCloudStatusCmd() tea.Cmd {
	cs := m.ensureCloudStore()
	if cs == nil {
		m.setErrorToast("Modex Cloud store unavailable (specify --state-dir)")
		return nil
	}
	if m.cloudPendingKind != "" || m.cloudPendingCode != "" {
		return nil
	}
	m.cloudLoading = true
	m.cloudGen++
	gen := m.cloudGen
	hostStore := m.hostStore
	ctx := m.ctx
	return func() tea.Msg {
		rctx, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		st := cs.Status(rctx, hostStore, true, "", "")
		return cloudStatusMsg{gen: gen, status: st}
	}
}

func (m *Model) startCloudClientLoginCmd(rawURL string) tea.Cmd {
	cs := m.ensureCloudStore()
	if cs == nil {
		m.setErrorToast("Modex Cloud store unavailable (specify --state-dir)")
		return nil
	}
	serverURL := strings.TrimSpace(rawURL)
	if serverURL == "" {
		serverURL = remotehub.DefaultCloudURL
	}
	if !remotehub.ValidRelayControlURL(serverURL) {
		m.setErrorToast("Enter a valid https:// Modex Cloud Relay URL")
		return nil
	}
	m.cancelPendingCloud()
	m.cloudGen++
	gen := m.cloudGen
	m.cloudLoading = true
	m.cloudPendingKind = "login"
	m.overlay = OverlayCloud
	m.ovFilter = ""
	m.ovSelected = 0
	label := remotehub.DefaultDeviceLabel("Modex CLI")
	openFn := m.openBrowser
	lctx, lcancel := context.WithTimeout(m.ctx, 10*time.Minute)
	m.cloudCancel = lcancel
	return func() tea.Msg {
		sctx, scancel := context.WithTimeout(lctx, 12*time.Second)
		defer scancel()
		started, err := remotehub.StartClientDeviceLogin(sctx, serverURL, "", label)
		if err != nil {
			return cloudLoginPromptMsg{gen: gen, err: err}
		}
		opened := false
		if openFn != nil {
			if openFn(started.VerificationURL) == nil {
				opened = true
			}
		}
		return cloudLoginPromptMsg{
			gen:           gen,
			serverURL:     remotehub.NormalizeControlHTTPBase(serverURL),
			deviceLabel:   label,
			started:       started,
			browserOpened: opened,
		}
	}
}

func (m *Model) pollCloudClientLoginCmd(gen uint64, serverURL, deviceLabel string, started relayproto.DeviceStartResponse) tea.Cmd {
	cs := m.ensureCloudStore()
	if cs == nil {
		return nil
	}
	hostStore := m.hostStore
	interval := m.cloudPollInterval
	if interval <= 0 {
		if started.Interval > 0 {
			interval = time.Duration(started.Interval) * time.Second
		} else {
			interval = 2 * time.Second
		}
	}
	ttl := time.Duration(started.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	pctx, pcancel := context.WithTimeout(m.ctx, ttl)
	if m.cloudCancel != nil {
		m.cloudCancel()
	}
	m.cloudCancel = pcancel
	return func() tea.Msg {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pctx.Done():
				if errors.Is(pctx.Err(), context.DeadlineExceeded) {
					return cloudLoginDoneMsg{gen: gen, err: errors.New("Sign-in code expired. Run /cloud login again.")}
				}
				return cloudLoginDoneMsg{gen: gen, err: pctx.Err()}
			case <-ticker.C:
				reqCtx, reqCancel := context.WithTimeout(pctx, 10*time.Second)
				polled, err := remotehub.PollClientDeviceLogin(reqCtx, serverURL, "", started.DeviceCode)
				reqCancel()
				if err != nil {
					if remotehub.IsPermanentPollError(err) {
						return cloudLoginDoneMsg{gen: gen, err: err}
					}
					continue
				}
				switch polled.Status {
				case "pending":
					continue
				case "denied":
					return cloudLoginDoneMsg{gen: gen, err: errors.New("Sign-in request was denied in the browser.")}
				case "expired":
					return cloudLoginDoneMsg{gen: gen, err: errors.New("Sign-in code expired. Run /cloud login again.")}
				case "approved":
					if strings.TrimSpace(polled.ClientToken) == "" {
						return cloudLoginDoneMsg{gen: gen, err: errors.New("Relay returned no client token.")}
					}
					cctx, ccancel := context.WithTimeout(pctx, 15*time.Second)
					st, cErr := cs.CompleteSignIn(cctx, serverURL, "", polled.ClientToken, polled.Account, deviceLabel, hostStore)
					ccancel()
					if cErr != nil {
						cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
						_ = remotehub.LogoutToken(cleanCtx, serverURL, "", polled.ClientToken)
						cleanCancel()
					}
					return cloudLoginDoneMsg{gen: gen, status: st, err: cErr}
				}
			}
		}
	}
}

func (m *Model) startCloudHostLinkCmd(rawURL string) tea.Cmd {
	cs := m.ensureCloudStore()
	if cs == nil {
		m.setErrorToast("Modex Cloud store unavailable (specify --state-dir)")
		return nil
	}
	sess, _ := cs.Load()
	serverURL := strings.TrimSpace(rawURL)
	if serverURL == "" {
		if sess != nil && sess.ServerURL != "" {
			serverURL = sess.ServerURL
		} else {
			serverURL = remotehub.DefaultCloudURL
		}
	}
	if !remotehub.ValidRelayControlURL(serverURL) {
		m.setErrorToast("Enter a valid https:// Modex Cloud Relay URL")
		return nil
	}
	normURL := remotehub.NormalizeControlHTTPBase(serverURL)
	stateDir := cs.StateDir()
	relayCfgPath := filepath.Join(stateDir, "relay.json")
	hostName, _ := os.Hostname()
	if strings.TrimSpace(hostName) == "" {
		hostName = "My computer"
	}

	m.cancelPendingCloud()
	m.cloudGen++
	gen := m.cloudGen
	m.cloudLoading = true
	m.cloudPendingKind = "link"
	m.overlay = OverlayCloud
	m.ovFilter = ""
	m.ovSelected = 0
	pollInterval := m.cloudPollInterval
	openFn := m.openBrowser

	// One-click auto-approve when already signed in to this Cloud Relay.
	if sess != nil && strings.EqualFold(sess.ServerURL, normURL) && sess.ClientToken != "" {
		token := sess.ClientToken
		tlsPin := sess.TLSPin
		lctx, lcancel := context.WithTimeout(m.ctx, 20*time.Second)
		m.cloudCancel = lcancel
		return func() tea.Msg {
			defer lcancel()
			res, err := relayclient.LoginAndConfigure(lctx, relayclient.LoginOptions{
				ControlURL:       normURL,
				TLSPin:           tlsPin,
				HostName:         hostName,
				StateDir:         stateDir,
				RelayConfig:      relayCfgPath,
				NoBrowser:        true,
				AutoApproveToken: token,
				PollInterval:     pollInterval,
			})
			return cloudHostLinkDoneMsg{
				gen:           gen,
				autoApproved:  true,
				expectedToken: token,
				hostName:      res.Config.HostName,
				hostID:        res.Config.HostID,
				warnings:      res.Warnings,
				err:           err,
			}
		}
	}

	// Signed out: start host device flow and display code/URL in OverlayCloud.
	sshUser := relayclient.CurrentSSHUsername()
	sshPin := relayclient.DetectLocalSSHHostPin("127.0.0.1:22")
	lctx, lcancel := context.WithTimeout(m.ctx, 10*time.Minute)
	m.cloudCancel = lcancel
	return func() tea.Msg {
		sctx, scancel := context.WithTimeout(lctx, 12*time.Second)
		defer scancel()
		body, _ := json.Marshal(relayproto.DeviceStartRequest{
			Mode:       "host",
			HostName:   hostName,
			SSHUser:    sshUser,
			SSHHostPin: sshPin,
			StateDir:   stateDir,
		})
		hc := remotehub.HTTPClientWithTLSPin("", 12*time.Second)
		req, err := http.NewRequestWithContext(sctx, http.MethodPost, normURL+"/v1/auth/device/start", bytes.NewReader(body))
		if err != nil {
			return cloudHostLinkPromptMsg{gen: gen, err: err}
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := hc.Do(req)
		if err != nil {
			return cloudHostLinkPromptMsg{gen: gen, err: err}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			msg, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return cloudHostLinkPromptMsg{gen: gen, err: fmt.Errorf("host link start failed (HTTP %d): %s", resp.StatusCode, singleLineTruncate(hubclient.SanitizeTerminalText(string(msg)), 160))}
		}
		var started relayproto.DeviceStartResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&started); err != nil || started.DeviceCode == "" {
			return cloudHostLinkPromptMsg{gen: gen, err: errors.New("invalid response from Modex Cloud")}
		}
		if !relayclient.ValidBrowserURL(started.VerificationURL) {
			return cloudHostLinkPromptMsg{gen: gen, err: errors.New("Modex Cloud returned an unsafe verification URL")}
		}
		opened := false
		if openFn != nil && openFn(started.VerificationURL) == nil {
			opened = true
		}
		return cloudHostLinkPromptMsg{
			gen:           gen,
			serverURL:     normURL,
			hostName:      hostName,
			sshUser:       sshUser,
			sshPin:        sshPin,
			stateDir:      stateDir,
			started:       started,
			browserOpened: opened,
		}
	}
}

func (m *Model) pollCloudHostLinkCmd(msg cloudHostLinkPromptMsg) tea.Cmd {
	interval := m.cloudPollInterval
	if interval <= 0 {
		if msg.started.Interval > 0 {
			interval = time.Duration(msg.started.Interval) * time.Second
		} else {
			interval = 2 * time.Second
		}
	}
	ttl := time.Duration(msg.started.ExpiresIn) * time.Second
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	pctx, pcancel := context.WithTimeout(m.ctx, ttl)
	if m.cloudCancel != nil {
		m.cloudCancel()
	}
	m.cloudCancel = pcancel
	relayCfgPath := filepath.Join(msg.stateDir, "relay.json")
	gen := msg.gen
	return func() tea.Msg {
		hc := remotehub.HTTPClientWithTLSPin("", 12*time.Second)
		pollPayload, _ := json.Marshal(map[string]string{"device_code": msg.started.DeviceCode})
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-pctx.Done():
				if errors.Is(pctx.Err(), context.DeadlineExceeded) {
					return cloudHostLinkDoneMsg{gen: gen, err: errors.New("Host link code expired. Run /cloud link again.")}
				}
				return cloudHostLinkDoneMsg{gen: gen, err: pctx.Err()}
			case <-ticker.C:
				reqCtx, reqCancel := context.WithTimeout(pctx, 10*time.Second)
				req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, msg.serverURL+"/v1/auth/device/poll", bytes.NewReader(pollPayload))
				if err != nil {
					reqCancel()
					continue
				}
				req.Header.Set("Content-Type", "application/json")
				resp, err := hc.Do(req)
				if err != nil {
					reqCancel()
					continue
				}
				if resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusGone {
					bodyMsg, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
					resp.Body.Close()
					reqCancel()
					return cloudHostLinkDoneMsg{gen: gen, err: fmt.Errorf("host link poll failed (HTTP %d): %s", resp.StatusCode, singleLineTruncate(hubclient.SanitizeTerminalText(string(bodyMsg)), 160))}
				}
				if resp.StatusCode != http.StatusOK {
					resp.Body.Close()
					reqCancel()
					continue
				}
				var poll relayproto.DevicePollResponse
				decErr := json.NewDecoder(io.LimitReader(resp.Body, 32*1024)).Decode(&poll)
				resp.Body.Close()
				reqCancel()
				if decErr != nil {
					continue
				}
				switch poll.Status {
				case "pending":
					continue
				case "denied":
					return cloudHostLinkDoneMsg{gen: gen, err: errors.New("Host link request was denied in the browser.")}
				case "expired":
					return cloudHostLinkDoneMsg{gen: gen, err: errors.New("Host link code expired. Run /cloud link again.")}
				case "approved":
					cfg := relayclient.Config{
						ControlURL: msg.serverURL,
						HostID:     poll.HostID,
						HostToken:  poll.HostToken,
						HostName:   msg.hostName,
						TargetAddr: "127.0.0.1:22",
						SSHUser:    msg.sshUser,
						SSHHostPin: msg.sshPin,
						StateDir:   msg.stateDir,
					}
					if err := relayclient.SaveConfig(relayCfgPath, cfg); err != nil {
						return cloudHostLinkDoneMsg{gen: gen, err: err}
					}
					var warnings []string
					if c, err := relayclient.New(cfg); err == nil {
						if keys, err := c.FetchAuthorizedKeys(pctx); err == nil {
							if home, hErr := os.UserHomeDir(); hErr == nil {
								if sErr := relayclient.SyncAuthorizedKeys(home, keys); sErr != nil {
									warnings = append(warnings, fmt.Sprintf("Could not update local SSH authorized_keys (%v).", sErr))
								}
							}
						}
					}
					return cloudHostLinkDoneMsg{
						gen:      gen,
						hostName: cfg.HostName,
						hostID:   cfg.HostID,
						warnings: warnings,
					}
				}
			}
		}
	}
}

func (m *Model) logoutCloudCmd() tea.Cmd {
	cs := m.ensureCloudStore()
	if cs == nil {
		m.setErrorToast("Modex Cloud store unavailable")
		return nil
	}
	m.cancelPendingCloud()
	m.cloudGen++
	gen := m.cloudGen
	m.cloudLoading = true
	hostStore := m.hostStore
	ctx := m.ctx
	return func() tea.Msg {
		removed, err := cs.SignOut(ctx, hostStore)
		return cloudLogoutDoneMsg{gen: gen, removed: removed, err: err}
	}
}

func (m *Model) handleCloudSlash(arg string) (tea.Model, tea.Cmd) {
	fields := strings.Fields(strings.TrimSpace(arg))
	if len(fields) == 0 {
		return m, m.openCloudOverlay()
	}
	sub := strings.ToLower(fields[0])
	rest := ""
	if len(fields) > 1 {
		rest = fields[1]
	}
	switch sub {
	case "status":
		return m, m.openCloudOverlay()
	case "login", "signin":
		return m, m.startCloudClientLoginCmd(rest)
	case "link":
		return m, m.startCloudHostLinkCmd(rest)
	case "refresh":
		return m, m.refreshCloudStatusCmd()
	case "logout", "signout":
		return m, m.logoutCloudCmd()
	default:
		return m, m.showNotice("Usage: /cloud [status|login [url]|link [url]|refresh|logout]", true)
	}
}

func (m *Model) cloudOverlayOptions() []PickerOption {
	if m.cloudPendingCode != "" {
		action := "Sign in"
		if m.cloudPendingKind == "link" {
			action = "Link this computer"
		}
		return []PickerOption{
			{
				ID:       "cloud:code",
				Title:    "Code: " + m.cloudPendingCode,
				Subtitle: action + " · open URL below and confirm this code",
				Badge:    "waiting",
				Disabled: true,
			},
			{
				ID:       "cloud:url",
				Title:    "URL: " + m.cloudPendingURL,
				Subtitle: "Open in any browser (works over headless SSH too)",
				Disabled: true,
			},
			{
				ID:       "cloud:cancel",
				Title:    "Cancel waiting",
				Subtitle: "Abort pending Modex Cloud authorization (or press Esc)",
				Badge:    "Esc",
			},
		}
	}

	st := m.cloudStatus
	if st == nil || !st.SignedIn {
		linkTitle := "Link this computer to Modex Cloud"
		if st != nil && st.LocalRelay.Linked {
			linkTitle = "Re-link this computer (" + firstNonEmpty(st.LocalRelay.HostName, st.LocalRelay.HostID) + ")"
		}
		return filterPickerOptions([]PickerOption{
			{
				ID:       "cloud:login",
				Title:    "Sign in to Modex Cloud (Browser)",
				Subtitle: "Authorize this CLI via GitHub OAuth / Relay device code",
				Badge:    "/cloud login",
			},
			{
				ID:       "cloud:link",
				Title:    linkTitle,
				Subtitle: "Write relay.json & sync authorized_keys for this machine",
				Badge:    "/cloud link",
			},
		}, m.ovFilter)
	}

	opts := make([]PickerOption, 0, len(st.Hosts)+3)
	for _, h := range st.Hosts {
		dot := "○"
		badge := "offline"
		if h.Online {
			dot = "●"
			badge = "online"
		}
		if m.activeHostID == remotehub.CloudProfileID(h.HostID) {
			badge = "active · " + badge
		}
		var sub []string
		if h.SSHUser != "" {
			sub = append(sub, h.SSHUser)
		}
		if h.HomePOP != "" {
			sub = append(sub, h.HomePOP)
		}
		if st.LocalRelay.Linked && st.LocalRelay.HostID == h.HostID {
			sub = append(sub, "this computer")
		}
		if h.SSHUser == "" || !remotehub.ValidFingerprint(h.SSHHostPin) {
			sub = append(sub, "run modex-host --login to publish SSH pin")
		}
		opts = append(opts, PickerOption{
			ID:       "cloud:host:" + h.HostID,
			Title:    dot + " " + firstNonEmpty(h.Name, h.HostID),
			Subtitle: strings.Join(sub, " · "),
			Badge:    badge,
		})
	}
	opts = append(opts,
		PickerOption{
			ID:       "cloud:refresh",
			Title:    "Refresh Cloud computers",
			Subtitle: firstNonEmpty(st.ServerURL, remotehub.DefaultCloudURL),
			Badge:    "/cloud refresh",
		},
		PickerOption{
			ID:       "cloud:link",
			Title:    "Link this computer to Cloud Relay",
			Subtitle: "1-click auto-approve using your signed-in Modex Cloud session",
			Badge:    "/cloud link",
		},
		PickerOption{
			ID:       "cloud:logout",
			Title:    "Sign out of Modex Cloud",
			Subtitle: "Revoke CLI Ed25519 key and remove Cloud-synced profiles",
			Badge:    "/cloud logout",
		},
	)
	return filterPickerOptions(opts, m.ovFilter)
}

func (m *Model) handleCloudOverlaySelection(chosen PickerOption) tea.Cmd {
	switch chosen.ID {
	case "cloud:cancel":
		m.cancelPendingCloud()
		m.setToast("Cancelled Modex Cloud authorization")
		return nil
	case "cloud:login":
		return m.startCloudClientLoginCmd("")
	case "cloud:link":
		return m.startCloudHostLinkCmd("")
	case "cloud:refresh":
		return m.refreshCloudStatusCmd()
	case "cloud:logout":
		return m.logoutCloudCmd()
	}
	if hostID := strings.TrimPrefix(chosen.ID, "cloud:host:"); hostID != chosen.ID {
		cs := m.ensureCloudStore()
		if cs == nil || m.cloudStatus == nil {
			m.setErrorToast("Modex Cloud status unavailable")
			return nil
		}
		for _, h := range m.cloudStatus.Hosts {
			if h.HostID == hostID {
				prof, err := cs.PrepareHostProfile(m.hostStore, h)
				if err != nil {
					m.setErrorToast(err.Error())
					return nil
				}
				_ = m.reloadSavedHosts()
				return m.switchHost(prof.ID)
			}
		}
		m.setErrorToast("Cloud host not found; refresh with /cloud refresh")
	}
	return nil
}
