package relayclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/relayproto"
)

type LoginOptions struct {
	ControlURL       string
	TLSPin           string
	HostName         string
	TargetAddr       string
	StateDir         string
	RelayConfig      string
	NoBrowser        bool
	NoSyncSSHKeys    bool
	AutoApproveToken string
	PollInterval     time.Duration
	OnPrompt         func(started relayproto.DeviceStartResponse)
}

type LoginResult struct {
	Config   Config
	Account  *relayproto.AccountProfile
	Warnings []string
}

func localSSHHostKeyPaths(goos, programData string) []string {
	if goos == "windows" {
		pd := strings.TrimSpace(programData)
		if pd == "" {
			pd = `C:\ProgramData`
		}
		return []string{
			filepath.Join(pd, "ssh", "ssh_host_ed25519_key.pub"),
			filepath.Join(pd, "ssh", "ssh_host_ecdsa_key.pub"),
			filepath.Join(pd, "ssh", "ssh_host_rsa_key.pub"),
		}
	}
	return []string{
		"/etc/ssh/ssh_host_ed25519_key.pub",
		"/etc/ssh/ssh_host_ecdsa_key.pub",
		"/etc/ssh/ssh_host_rsa_key.pub",
	}
}

// DetectLocalSSHHostPin inspects the local machine's SSH Ed25519 host public key
// (falling back to a local TCP handshake probe against targetAddr) and returns
// its SHA256 fingerprint formatted for Modex host-key pinning.
func DetectLocalSSHHostPin(targetAddr string) string {
	for _, p := range localSSHHostKeyPaths(runtime.GOOS, os.Getenv("ProgramData")) {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		if pub, _, _, _, err := ssh.ParseAuthorizedKey(raw); err == nil {
			fp := ssh.FingerprintSHA256(pub)
			if relayproto.ValidTLSPin(fp) {
				return fp
			}
		}
	}
	if strings.TrimSpace(targetAddr) == "" {
		targetAddr = "127.0.0.1:22"
	}
	if ValidateLoopbackTarget(targetAddr) != nil {
		return ""
	}
	var found string
	cfg := &ssh.ClientConfig{
		User: "probe",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			found = ssh.FingerprintSHA256(key)
			return errors.New("probe-done")
		},
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519, ssh.KeyAlgoECDSA256, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA},
		Timeout:           2 * time.Second,
	}
	conn, err := net.DialTimeout("tcp", targetAddr, 2*time.Second)
	if err != nil {
		return ""
	}
	defer conn.Close()
	c, _, _, _ := ssh.NewClientConn(conn, targetAddr, cfg)
	if c != nil {
		_ = c.Close()
	}
	if relayproto.ValidTLSPin(found) {
		return found
	}
	return ""
}

func normalizeSSHUsername(raw, goos, computerName, hostname, envUser string) string {
	name := strings.TrimSpace(raw)
	if goos == "windows" {
		if name == "" {
			name = strings.TrimSpace(envUser)
		}
		if domain, account, ok := strings.Cut(name, `\`); ok {
			shortHost, _, _ := strings.Cut(strings.TrimSpace(hostname), ".")
			comp := strings.TrimSpace(computerName)
			if (comp != "" && strings.EqualFold(domain, comp)) || (shortHost != "" && strings.EqualFold(domain, shortHost)) {
				return account
			}
		}
		return name
	}
	if name != "" {
		return name
	}
	return strings.TrimSpace(envUser)
}

func currentUsername() string {
	raw := ""
	if u, err := user.Current(); err == nil && u.Username != "" {
		raw = u.Username
	}
	hostname, _ := os.Hostname()
	envVar := "USER"
	if runtime.GOOS == "windows" {
		envVar = "USERNAME"
	}
	return normalizeSSHUsername(raw, runtime.GOOS, os.Getenv("COMPUTERNAME"), hostname, os.Getenv(envVar))
}

// CurrentSSHUsername returns the normalized local OS username suitable for SSH login.
func CurrentSSHUsername() string {
	return currentUsername()
}

// ErrAutoApproveUnauthorized indicates the supplied AutoApproveToken was rejected (401/403).
var ErrAutoApproveUnauthorized = errors.New("Modex Cloud session expired or unauthorized; sign in again")

// ValidBrowserURL reports whether rawURL is safe to open in a system browser or render
// as a clickable hyperlink: https:// or loopback http:// (127.0.0.1, localhost, ::1)
// with no embedded userinfo and no control characters.
func ValidBrowserURL(rawURL string) bool {
	trimmed := strings.TrimSpace(rawURL)
	if trimmed == "" {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] < 0x20 || trimmed[i] == 0x7f {
			return false
		}
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	hostname := strings.ToLower(strings.Trim(strings.TrimSpace(u.Hostname()), "[]"))
	if hostname == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return true
	case "http":
		return hostname == "127.0.0.1" || hostname == "localhost" || hostname == "::1"
	default:
		return false
	}
}

func sanitizeLoginText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			b.WriteByte(' ')
			continue
		}
		b.WriteByte(s[i])
	}
	return strings.TrimSpace(b.String())
}

// OpenBrowser best-effort opens rawURL in the user's desktop browser and reaps the child process.
func OpenBrowser(rawURL string) error {
	if !ValidBrowserURL(rawURL) {
		return errors.New("refusing to open non-HTTPS URL")
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", rawURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", rawURL)
	default:
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return errors.New("no desktop display available")
		}
		cmd = exec.Command("xdg-open", rawURL)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		_ = cmd.Wait()
	}()
	return nil
}

func LoginAndConfigure(ctx context.Context, opts LoginOptions) (LoginResult, error) {
	controlURL := strings.TrimRight(strings.TrimSpace(opts.ControlURL), "/")
	if controlURL == "" {
		return LoginResult{}, errors.New("--cloud-url is required")
	}
	targetAddr := strings.TrimSpace(opts.TargetAddr)
	if targetAddr == "" {
		targetAddr = "127.0.0.1:22"
	}
	if err := ValidateLoopbackTarget(targetAddr); err != nil {
		return LoginResult{}, err
	}
	hostName := strings.TrimSpace(opts.HostName)
	if hostName == "" {
		if h, err := os.Hostname(); err == nil && strings.TrimSpace(h) != "" {
			hostName = strings.TrimSpace(h)
		} else {
			hostName = "My computer"
		}
	}
	homeDir, err := os.UserHomeDir()
	if err != nil {
		return LoginResult{}, err
	}
	stateDir := strings.TrimSpace(opts.StateDir)
	if stateDir == "" {
		stateDir = filepath.Join(homeDir, ".local", "state", "modex-phone")
	}
	relayConfigPath := strings.TrimSpace(opts.RelayConfig)
	if relayConfigPath == "" {
		relayConfigPath = filepath.Join(stateDir, "relay.json")
	}
	sshUser := currentUsername()
	sshPin := DetectLocalSSHHostPin(targetAddr)

	tempClient := &Client{cfg: Config{ControlURL: controlURL, TLSPin: strings.TrimSpace(opts.TLSPin)}}
	hc := tempClient.httpClient(strings.TrimSpace(opts.TLSPin))
	defer hc.CloseIdleConnections()

	startBody, _ := json.Marshal(relayproto.DeviceStartRequest{
		Mode:       "host",
		HostName:   hostName,
		SSHUser:    sshUser,
		SSHHostPin: sshPin,
		StateDir:   stateDir,
	})
	startReq, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL+"/v1/auth/device/start", bytes.NewReader(startBody))
	if err != nil {
		return LoginResult{}, err
	}
	startReq.Header.Set("Content-Type", "application/json")
	startResp, err := hc.Do(startReq)
	if err != nil {
		return LoginResult{}, fmt.Errorf("contact Modex Cloud: %w", err)
	}
	defer startResp.Body.Close()
	if startResp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(startResp.Body, 4096))
		return LoginResult{}, fmt.Errorf("device login start failed (HTTP %d): %s", startResp.StatusCode, sanitizeLoginText(string(msg)))
	}
	var started relayproto.DeviceStartResponse
	if err := json.NewDecoder(io.LimitReader(startResp.Body, 16*1024)).Decode(&started); err != nil || started.DeviceCode == "" {
		return LoginResult{}, errors.New("invalid response from Modex Cloud")
	}
	if !ValidBrowserURL(started.VerificationURL) {
		return LoginResult{}, errors.New("Modex Cloud returned an unsafe verification URL")
	}

	autoApproveToken := strings.TrimSpace(opts.AutoApproveToken)
	if autoApproveToken != "" {
		approveBody, _ := json.Marshal(map[string]string{"user_code": started.UserCode})
		areq, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL+"/v1/auth/device/approve", bytes.NewReader(approveBody))
		if err != nil {
			return LoginResult{}, err
		}
		areq.Header.Set("Content-Type", "application/json")
		areq.Header.Set("Authorization", "Bearer "+autoApproveToken)
		aresp, err := hc.Do(areq)
		if err != nil {
			return LoginResult{}, fmt.Errorf("auto-approve device link: %w", err)
		}
		msg, _ := io.ReadAll(io.LimitReader(aresp.Body, 4096))
		aresp.Body.Close()
		if aresp.StatusCode == http.StatusUnauthorized || aresp.StatusCode == http.StatusForbidden {
			return LoginResult{}, ErrAutoApproveUnauthorized
		}
		if aresp.StatusCode < 200 || aresp.StatusCode >= 300 {
			return LoginResult{}, fmt.Errorf("auto-approve failed (HTTP %d): %s", aresp.StatusCode, sanitizeLoginText(string(msg)))
		}
	} else {
		if opts.OnPrompt != nil {
			opts.OnPrompt(started)
		}
		if !opts.NoBrowser {
			_ = OpenBrowser(started.VerificationURL)
		}
	}

	interval := opts.PollInterval
	if interval <= 0 {
		if started.Interval > 0 {
			interval = time.Duration(started.Interval) * time.Second
		} else {
			interval = 2 * time.Second
		}
	}
	deadline := time.Now().Add(time.Duration(started.ExpiresIn) * time.Second)
	if started.ExpiresIn <= 0 {
		deadline = time.Now().Add(10 * time.Minute)
	}

	pollPayload, _ := json.Marshal(map[string]string{"device_code": started.DeviceCode})
	firstPoll := autoApproveToken != ""
	for {
		if time.Now().After(deadline) {
			return LoginResult{}, errors.New("login timed out; run modex-host --login again")
		}
		if firstPoll {
			firstPoll = false
		} else {
			select {
			case <-ctx.Done():
				return LoginResult{}, ctx.Err()
			case <-time.After(interval):
			}
		}
		preq, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL+"/v1/auth/device/poll", bytes.NewReader(pollPayload))
		if err != nil {
			return LoginResult{}, err
		}
		preq.Header.Set("Content-Type", "application/json")
		presp, err := hc.Do(preq)
		if err != nil {
			continue
		}
		if presp.StatusCode == http.StatusBadRequest || presp.StatusCode == http.StatusUnauthorized || presp.StatusCode == http.StatusForbidden || presp.StatusCode == http.StatusNotFound || presp.StatusCode == http.StatusGone {
			msg, _ := io.ReadAll(io.LimitReader(presp.Body, 2048))
			presp.Body.Close()
			return LoginResult{}, fmt.Errorf("device login poll failed (HTTP %d): %s", presp.StatusCode, sanitizeLoginText(string(msg)))
		}
		if presp.StatusCode != http.StatusOK {
			presp.Body.Close()
			continue
		}
		var poll relayproto.DevicePollResponse
		decErr := json.NewDecoder(io.LimitReader(presp.Body, 32*1024)).Decode(&poll)
		presp.Body.Close()
		if decErr != nil {
			continue
		}
		switch poll.Status {
		case "pending":
			continue
		case "denied":
			return LoginResult{}, errors.New("login request was denied in the browser")
		case "expired":
			return LoginResult{}, errors.New("login code expired; run modex-host --login again")
		case "approved":
			cfg := Config{
				ControlURL:    controlURL,
				TLSPin:        strings.TrimSpace(opts.TLSPin),
				HostID:        poll.HostID,
				HostToken:     poll.HostToken,
				HostName:      hostName,
				TargetAddr:    targetAddr,
				SSHUser:       sshUser,
				SSHHostPin:    sshPin,
				StateDir:      stateDir,
				NoSyncSSHKeys: opts.NoSyncSSHKeys,
			}
			if err := SaveConfig(relayConfigPath, cfg); err != nil {
				return LoginResult{}, err
			}
			var warnings []string
			if !opts.NoSyncSSHKeys {
				if c, err := New(cfg); err == nil {
					if keys, err := c.FetchAuthorizedKeys(ctx); err == nil {
						if syncErr := SyncAuthorizedKeys(homeDir, keys); syncErr != nil {
							warnings = append(warnings, fmt.Sprintf("Could not update local SSH authorized_keys (%v); check ~/.ssh permissions.", syncErr))
						}
						warnings = append(warnings, syncWindowsAdminAuthorizedKeys(keys)...)
					}
				}
			}
			return LoginResult{Config: cfg, Account: poll.Account, Warnings: warnings}, nil
		}
	}
}
