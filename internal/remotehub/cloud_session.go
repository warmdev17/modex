package remotehub

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/relayproto"
)

const (
	// DefaultCloudURL is the default Modex Cloud Relay control endpoint.
	DefaultCloudURL = "https://relay.modex.io.vn"

	cloudSessionFileName = "cloud-session.json"
	cloudClientKeyName   = "cloud-client-ed25519.key"
	maxCloudSessionBytes = 128 * 1024
)

var (
	// ErrCloudUnauthorized indicates the saved Modex Cloud client token was rejected or expired.
	ErrCloudUnauthorized = errors.New("Your Modex Cloud session expired. Sign in again.")
	// ErrClientDeviceFlowUnsupported indicates the target relay predates mode="client" device login.
	ErrClientDeviceFlowUnsupported = errors.New("this Modex Cloud Relay server does not support browser client sign-in yet; update modex-cloud")
)

// RelayHTTPError carries an HTTP status code returned by a Cloud Relay endpoint.
type RelayHTTPError struct {
	StatusCode int
	Message    string
}

func (e *RelayHTTPError) Error() string { return e.Message }

// IsPermanentPollError reports whether err represents a non-retryable poll failure.
func IsPermanentPollError(err error) bool {
	var he *RelayHTTPError
	if !errors.As(err, &he) {
		return false
	}
	return he.StatusCode == http.StatusBadRequest ||
		he.StatusCode == http.StatusUnauthorized ||
		he.StatusCode == http.StatusForbidden ||
		he.StatusCode == http.StatusNotFound ||
		he.StatusCode == http.StatusGone
}

// CloudSession persists an authenticated Modex Cloud client session on disk (0600).
type CloudSession struct {
	ServerURL            string                    `json:"server_url"`
	TLSPin               string                    `json:"tls_pin,omitempty"`
	ClientToken          string                    `json:"client_token"`
	Account              relayproto.AccountProfile `json:"account"`
	DeviceKeyID          string                    `json:"device_key_id,omitempty"`
	DeviceKeyFingerprint string                    `json:"device_key_fingerprint,omitempty"`
	DeviceLabel          string                    `json:"device_label,omitempty"`
	UpdatedAt            int64                     `json:"updated_at,omitempty"`
}

// LocalRelayLinkInfo describes this machine's relay.json link without exposing HostToken.
type LocalRelayLinkInfo struct {
	Linked     bool   `json:"linked"`
	ControlURL string `json:"control_url,omitempty"`
	HostID     string `json:"host_id,omitempty"`
	HostName   string `json:"host_name,omitempty"`
	SSHUser    string `json:"ssh_user,omitempty"`
	SSHHostPin string `json:"ssh_host_pin,omitempty"`
	ConfigPath string `json:"config_path,omitempty"`
}

// PublicCloudStatus is the secret-free Cloud status payload safe for HTTP/WS/UI serialization.
type PublicCloudStatus struct {
	SignedIn             bool                              `json:"signed_in"`
	DefaultServerURL     string                            `json:"default_server_url"`
	ServerURL            string                            `json:"server_url,omitempty"`
	TLSPin               string                            `json:"tls_pin,omitempty"`
	Account              *relayproto.AccountProfile        `json:"account,omitempty"`
	DeviceKeyID          string                            `json:"device_key_id,omitempty"`
	DeviceKeyFingerprint string                            `json:"device_key_fingerprint,omitempty"`
	Hosts                []RelayHostInfo                   `json:"hosts"`
	HostsError           string                            `json:"hosts_error,omitempty"`
	SessionExpired       bool                              `json:"session_expired,omitempty"`
	Providers            *relayproto.AuthProvidersResponse `json:"providers,omitempty"`
	LocalRelay           LocalRelayLinkInfo                `json:"local_relay"`
}

// CloudStore manages the shared Modex Cloud client session and Ed25519 key under stateDir.
type CloudStore struct {
	stateDir string
	mu       sync.Mutex
}

// NewCloudStore creates a Cloud session store anchored at stateDir.
func NewCloudStore(stateDir string) *CloudStore {
	return &CloudStore{stateDir: filepath.Clean(strings.TrimSpace(stateDir))}
}

// StateDir returns the store's backing directory.
func (c *CloudStore) StateDir() string {
	return c.stateDir
}

func (c *CloudStore) sessionFilePath() string {
	return filepath.Join(c.stateDir, cloudSessionFileName)
}

// ClientKeyPath returns the path to the managed Ed25519 private key used for Cloud Relay SSH.
func (c *CloudStore) ClientKeyPath() string {
	return filepath.Join(c.stateDir, cloudClientKeyName)
}

// DefaultDeviceLabel builds a sanitized device label (<= 80 runes) from prefix and hostname.
func DefaultDeviceLabel(prefix string) string {
	p := strings.TrimSpace(prefix)
	if p == "" {
		p = "Modex Client"
	}
	label := p
	if hn, err := os.Hostname(); err == nil {
		cleanHost := sanitizeCloudText(hn)
		if cleanHost != "" {
			label = p + " (" + cleanHost + ")"
		}
	}
	r := []rune(label)
	if len(r) > 80 {
		return string(r[:80])
	}
	return label
}

func sanitizeCloudText(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			continue
		}
		b.WriteByte(s[i])
	}
	return strings.TrimSpace(b.String())
}

// Load reads the persisted CloudSession from disk, or (nil, nil) if not signed in.
func (c *CloudStore) Load() (*CloudSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.loadLocked()
}

func (c *CloudStore) loadLocked() (*CloudSession, error) {
	path := c.sessionFilePath()
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil, nil
	}
	f, err := hoststate.OpenPrivateFile(path, "cloud session")
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxCloudSessionBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxCloudSessionBytes {
		return nil, errors.New("cloud session file exceeds maximum size")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var sess CloudSession
	if err := json.Unmarshal(raw, &sess); err != nil {
		return nil, fmt.Errorf("parse cloud session: %w", err)
	}
	sess.ServerURL = NormalizeControlHTTPBase(sess.ServerURL)
	sess.TLSPin = strings.TrimSpace(sess.TLSPin)
	sess.ClientToken = strings.TrimSpace(sess.ClientToken)
	if sess.ServerURL == "" || sess.ClientToken == "" {
		return nil, nil
	}
	return &sess, nil
}

// Save atomically persists sess with private 0600 permissions.
func (c *CloudStore) Save(sess CloudSession) error {
	sess.ServerURL = NormalizeControlHTTPBase(sess.ServerURL)
	sess.TLSPin = strings.TrimSpace(sess.TLSPin)
	sess.ClientToken = strings.TrimSpace(sess.ClientToken)
	sess.DeviceKeyID = strings.TrimSpace(sess.DeviceKeyID)
	sess.DeviceKeyFingerprint = strings.TrimSpace(sess.DeviceKeyFingerprint)
	sess.DeviceLabel = sanitizeCloudText(sess.DeviceLabel)
	sess.UpdatedAt = time.Now().Unix()

	if !ValidRelayControlURL(sess.ServerURL) {
		return errors.New("invalid Cloud Relay URL")
	}
	if sess.TLSPin != "" && !ValidFingerprint(sess.TLSPin) {
		return errors.New("invalid Relay TLS pin")
	}
	if sess.ClientToken == "" || hasControlOrNewline(sess.ClientToken) {
		return errors.New("invalid Cloud Relay client token")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if err := hoststate.EnsurePrivateDir(c.stateDir); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(sess, "", "  ")
	if err != nil {
		return err
	}
	return hoststate.WritePrivateFileAtomic(c.sessionFilePath(), append(raw, '\n'))
}

// Clear deletes both the saved Cloud session and managed Ed25519 client SSH key.
func (c *CloudStore) Clear() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	err1 := os.Remove(c.sessionFilePath())
	err2 := os.Remove(c.ClientKeyPath())
	if os.IsNotExist(err1) {
		err1 = nil
	}
	if os.IsNotExist(err2) {
		err2 = nil
	}
	if err1 != nil {
		return err1
	}
	return err2
}

// InspectLocalRelay reads stateDir/relay.json without exposing HostToken.
func (c *CloudStore) InspectLocalRelay() LocalRelayLinkInfo {
	cfgPath := filepath.Join(c.stateDir, "relay.json")
	cfg, err := relayclient.LoadConfig(cfgPath)
	if err != nil {
		return LocalRelayLinkInfo{Linked: false, ConfigPath: cfgPath}
	}
	return LocalRelayLinkInfo{
		Linked:     true,
		ControlURL: cfg.ControlURL,
		HostID:     cfg.HostID,
		HostName:   cfg.HostName,
		SSHUser:    cfg.SSHUser,
		SSHHostPin: cfg.SSHHostPin,
		ConfigPath: cfgPath,
	}
}

// EnsureClientSSHKey loads the existing managed Ed25519 client key or generates
// a new one atomically (0600) only if missing, returning its authorized-key line
// and SHA-256 fingerprint.
func (c *CloudStore) EnsureClientSSHKey() (pubKeyLine, fingerprint string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	keyPath := c.ClientKeyPath()
	_, statErr := os.Lstat(keyPath)
	if statErr == nil {
		f, oErr := hoststate.OpenPrivateFile(keyPath, "cloud client SSH key")
		if oErr != nil {
			return "", "", fmt.Errorf("open cloud client SSH key: %w", oErr)
		}
		data, rErr := io.ReadAll(io.LimitReader(f, maxPrivateKeyBytes+1))
		_ = f.Close()
		if rErr != nil {
			return "", "", fmt.Errorf("read cloud client SSH key: %w", rErr)
		}
		if len(data) > maxPrivateKeyBytes {
			return "", "", errors.New("cloud client SSH key exceeds maximum size")
		}
		signer, pErr := ssh.ParsePrivateKey(data)
		if pErr != nil {
			return "", "", errors.New("cloud client SSH key is invalid; sign out and sign in again to rotate it")
		}
		pub := signer.PublicKey()
		return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(pub))), ssh.FingerprintSHA256(pub), nil
	}
	if !os.IsNotExist(statErr) {
		return "", "", fmt.Errorf("stat cloud client SSH key: %w", statErr)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", fmt.Errorf("generate Ed25519 client key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "modex-cloud-client")
	if err != nil {
		return "", "", fmt.Errorf("marshal Ed25519 client key: %w", err)
	}
	pemBytes := pem.EncodeToMemory(block)
	sshPub, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", "", err
	}
	if err := hoststate.EnsurePrivateDir(c.stateDir); err != nil {
		return "", "", err
	}
	if err := hoststate.WritePrivateFileAtomic(keyPath, pemBytes); err != nil {
		return "", "", err
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(sshPub))), ssh.FingerprintSHA256(sshPub), nil
}

func validateCloudTarget(serverURL, tlsPin string) (string, string, error) {
	base := NormalizeControlHTTPBase(serverURL)
	if !ValidRelayControlURL(base) {
		return "", "", errors.New("Enter a valid https:// Modex Cloud Relay URL.")
	}
	pin := strings.TrimSpace(tlsPin)
	if pin != "" && !ValidFingerprint(pin) {
		return "", "", errors.New("Invalid Relay TLS pin.")
	}
	return base, pin, nil
}

func relayDoJSON(ctx context.Context, method, fullURL, tlsPin, token string, body any, timeout time.Duration, out any) (int, []byte, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		reader = bytes.NewReader(raw)
	}
	client := HTTPClientWithTLSPin(tlsPin, timeout)
	if tr, ok := client.Transport.(*http.Transport); ok && tr != nil {
		defer tr.CloseIdleConnections()
	}
	req, err := http.NewRequestWithContext(ctx, method, fullURL, reader)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxRelayJSONBytes+1))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	if len(respBody) > maxRelayJSONBytes {
		return resp.StatusCode, nil, errors.New("relay response exceeds maximum size")
	}
	if out != nil && resp.StatusCode >= 200 && resp.StatusCode < 300 && len(bytes.TrimSpace(respBody)) > 0 {
		if err := json.Unmarshal(respBody, out); err != nil {
			return resp.StatusCode, respBody, fmt.Errorf("decode relay response: %w", err)
		}
	}
	return resp.StatusCode, respBody, nil
}

func parseRelayError(status int, body []byte, fallback string) error {
	var payload struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &payload) == nil && strings.TrimSpace(payload.Error) != "" {
		return errors.New(strings.TrimSpace(payload.Error))
	}
	if fallback != "" {
		return fmt.Errorf("%s (HTTP %d)", fallback, status)
	}
	return fmt.Errorf("Modex Cloud returned HTTP %d", status)
}

// FetchAuthProviders queries GET /v1/auth/providers on serverURL.
func FetchAuthProviders(ctx context.Context, serverURL, tlsPin string) (relayproto.AuthProvidersResponse, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return relayproto.AuthProvidersResponse{}, err
	}
	var out relayproto.AuthProvidersResponse
	status, body, err := relayDoJSON(ctx, http.MethodGet, base+"/v1/auth/providers", pin, "", nil, relayHTTPTimeout, &out)
	if err != nil {
		return relayproto.AuthProvidersResponse{}, err
	}
	if status != http.StatusOK {
		return relayproto.AuthProvidersResponse{}, parseRelayError(status, body, "Could not query sign-in providers")
	}
	return out, nil
}

// StartClientDeviceLogin initiates an RFC 8628 client sign-in request (mode="client").
// It fails with ErrClientDeviceFlowUnsupported if the relay does not echo mode="client".
func StartClientDeviceLogin(ctx context.Context, serverURL, tlsPin, deviceLabel string) (relayproto.DeviceStartResponse, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return relayproto.DeviceStartResponse{}, err
	}
	label := sanitizeCloudText(deviceLabel)
	if label == "" {
		label = DefaultDeviceLabel("Modex Client")
	}
	reqBody := relayproto.DeviceStartRequest{
		Mode:        "client",
		DeviceLabel: label,
	}
	var out relayproto.DeviceStartResponse
	status, body, err := relayDoJSON(ctx, http.MethodPost, base+"/v1/auth/device/start", pin, "", reqBody, relayHTTPTimeout, &out)
	if err != nil {
		return relayproto.DeviceStartResponse{}, err
	}
	if status != http.StatusOK {
		return relayproto.DeviceStartResponse{}, parseRelayError(status, body, "Could not start browser sign-in")
	}
	if strings.ToLower(strings.TrimSpace(out.Mode)) != "client" {
		return relayproto.DeviceStartResponse{}, ErrClientDeviceFlowUnsupported
	}
	if strings.TrimSpace(out.DeviceCode) == "" || strings.TrimSpace(out.UserCode) == "" || strings.TrimSpace(out.VerificationURL) == "" {
		return relayproto.DeviceStartResponse{}, errors.New("invalid device login response from Modex Cloud")
	}
	if !relayclient.ValidBrowserURL(out.VerificationURL) {
		return relayproto.DeviceStartResponse{}, errors.New("Modex Cloud returned an unsafe verification URL")
	}
	return out, nil
}

// PollClientDeviceLogin polls POST /v1/auth/device/poll for a pending client login.
func PollClientDeviceLogin(ctx context.Context, serverURL, tlsPin, deviceCode string) (relayproto.DevicePollResponse, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return relayproto.DevicePollResponse{}, err
	}
	var out relayproto.DevicePollResponse
	status, body, err := relayDoJSON(ctx, http.MethodPost, base+"/v1/auth/device/poll", pin, "", map[string]string{
		"device_code": strings.TrimSpace(deviceCode),
	}, relayHTTPTimeout, &out)
	if err != nil {
		return relayproto.DevicePollResponse{}, err
	}
	if status != http.StatusOK {
		return relayproto.DevicePollResponse{}, &RelayHTTPError{
			StatusCode: status,
			Message:    parseRelayError(status, body, "Could not check sign-in status").Error(),
		}
	}
	return out, nil
}

// LoginWithPassword authenticates via POST /v1/auth/login on relays that enable password auth.
func LoginWithPassword(ctx context.Context, serverURL, tlsPin, email, password, deviceLabel string) (string, relayproto.AccountProfile, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return "", relayproto.AccountProfile{}, err
	}
	label := sanitizeCloudText(deviceLabel)
	if label == "" {
		label = DefaultDeviceLabel("Modex Client")
	}
	var out struct {
		Token   string                    `json:"token"`
		Account relayproto.AccountProfile `json:"account"`
	}
	status, body, err := relayDoJSON(ctx, http.MethodPost, base+"/v1/auth/login", pin, "", map[string]string{
		"email":        strings.TrimSpace(email),
		"password":     password,
		"device_label": label,
	}, relayHTTPTimeout, &out)
	if err != nil {
		return "", relayproto.AccountProfile{}, err
	}
	if status != http.StatusOK {
		return "", relayproto.AccountProfile{}, parseRelayError(status, body, "Sign-in failed")
	}
	if strings.TrimSpace(out.Token) == "" {
		return "", relayproto.AccountProfile{}, errors.New("Modex Cloud returned no session token")
	}
	return strings.TrimSpace(out.Token), out.Account, nil
}

// FetchAccount queries GET /v1/account/me.
func FetchAccount(ctx context.Context, serverURL, tlsPin, token string) (relayproto.AccountProfile, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return relayproto.AccountProfile{}, err
	}
	var out relayproto.AccountProfile
	status, body, err := relayDoJSON(ctx, http.MethodGet, base+"/v1/account/me", pin, token, nil, relayHTTPTimeout, &out)
	if err != nil {
		return relayproto.AccountProfile{}, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return relayproto.AccountProfile{}, ErrCloudUnauthorized
	}
	if status != http.StatusOK {
		return relayproto.AccountProfile{}, parseRelayError(status, body, "Could not load account profile")
	}
	return out, nil
}

// UploadSSHKey registers this client's Ed25519 public key via POST /v1/account/ssh-keys.
func UploadSSHKey(ctx context.Context, serverURL, tlsPin, token, label, publicKey string) (relayproto.SSHKeySummary, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return relayproto.SSHKeySummary{}, err
	}
	var out relayproto.SSHKeySummary
	status, body, err := relayDoJSON(ctx, http.MethodPost, base+"/v1/account/ssh-keys", pin, token, map[string]string{
		"label":      sanitizeCloudText(label),
		"public_key": strings.TrimSpace(publicKey),
	}, relayHTTPTimeout, &out)
	if err != nil {
		return relayproto.SSHKeySummary{}, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return relayproto.SSHKeySummary{}, ErrCloudUnauthorized
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return relayproto.SSHKeySummary{}, parseRelayError(status, body, "Could not register device SSH key")
	}
	return out, nil
}

// DeleteSSHKey best-effort revokes a previously registered SSH key via DELETE /v1/account/ssh-keys/{id}.
func DeleteSSHKey(ctx context.Context, serverURL, tlsPin, token, keyID string) error {
	cleanID := strings.TrimSpace(keyID)
	if cleanID == "" || strings.Contains(cleanID, "/") || hasControlOrNewline(cleanID) {
		return nil
	}
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return err
	}
	status, body, err := relayDoJSON(ctx, http.MethodDelete, base+"/v1/account/ssh-keys/"+url.PathEscape(cleanID), pin, token, nil, 5*time.Second, nil)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound || status == http.StatusOK || status == http.StatusNoContent {
		return nil
	}
	return parseRelayError(status, body, "Could not revoke device SSH key")
}

// UnlinkCloudHost removes a linked computer from the account via DELETE /v1/hosts/{hostID}.
func UnlinkCloudHost(ctx context.Context, serverURL, tlsPin, token, hostID string) error {
	cleanID := strings.TrimSpace(hostID)
	if cleanID == "" || strings.Contains(cleanID, "/") || hasControlOrNewline(cleanID) {
		return errors.New("invalid Cloud host id")
	}
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return err
	}
	status, body, err := relayDoJSON(ctx, http.MethodDelete, base+"/v1/hosts/"+url.PathEscape(cleanID), pin, token, nil, relayHTTPTimeout, nil)
	if err != nil {
		return err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return ErrCloudUnauthorized
	}
	if status != http.StatusOK && status != http.StatusNoContent {
		return parseRelayError(status, body, "Could not unlink computer")
	}
	return nil
}

// LogoutToken revokes a client Bearer token via POST /v1/auth/logout.
func LogoutToken(ctx context.Context, serverURL, tlsPin, token string) error {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return err
	}
	status, body, err := relayDoJSON(ctx, http.MethodPost, base+"/v1/auth/logout", pin, token, nil, 5*time.Second, nil)
	if err != nil {
		return err
	}
	if status == http.StatusOK || status == http.StatusUnauthorized {
		return nil
	}
	return parseRelayError(status, body, "Could not sign out")
}

func discoverHostsWithUnauthorized(ctx context.Context, serverURL, tlsPin, token string) ([]RelayHostInfo, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return nil, err
	}
	var resp relayproto.HostsResponse
	status, body, err := relayDoJSON(ctx, http.MethodGet, base+"/v1/hosts", pin, token, nil, relayHTTPTimeout, &resp)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, ErrCloudUnauthorized
	}
	if status != http.StatusOK {
		return nil, parseRelayError(status, body, "Could not load your linked computers")
	}
	out := make([]RelayHostInfo, 0, len(resp.Hosts))
	for _, h := range resp.Hosts {
		kind := PlatformPOSIX
		if strings.EqualFold(string(h.Kind), PlatformWindows) {
			kind = PlatformWindows
		}
		out = append(out, RelayHostInfo{
			HostID:     h.HostID,
			Name:       h.Name,
			Kind:       kind,
			Online:     h.Online,
			SSHUser:    h.SSHUser,
			SSHHostPin: h.SSHHostPin,
			StateDir:   h.StateDir,
			HomePOP:    h.HomePOP,
			LastSeen:   h.LastSeen,
			POPRTTs:    h.POPRTTs,
		})
	}
	return out, nil
}

// CompleteSignIn registers the managed Ed25519 client SSH key, fetches account & host
// list, saves the private session, syncs any Cloud-managed HostProfiles, and returns
// a secret-free status snapshot.
func (c *CloudStore) CompleteSignIn(
	ctx context.Context,
	serverURL, tlsPin, token string,
	initialAccount *relayproto.AccountProfile,
	deviceLabel string,
	hostStore *Store,
) (PublicCloudStatus, error) {
	base, pin, err := validateCloudTarget(serverURL, tlsPin)
	if err != nil {
		return PublicCloudStatus{}, err
	}
	cleanToken := strings.TrimSpace(token)
	if cleanToken == "" {
		return PublicCloudStatus{}, errors.New("missing Cloud Relay client token")
	}
	label := sanitizeCloudText(deviceLabel)
	if label == "" {
		label = DefaultDeviceLabel("Modex Client")
	}

	prevSess, _ := c.Load()
	var profile relayproto.AccountProfile
	if initialAccount != nil {
		profile = *initialAccount
	}
	if fresh, fErr := FetchAccount(ctx, base, pin, cleanToken); fErr == nil {
		profile = fresh
	} else if errors.Is(fErr, ErrCloudUnauthorized) {
		return PublicCloudStatus{}, fErr
	}

	// Rotate the managed Ed25519 key when switching accounts on this device.
	if prevSess != nil && prevSess.Account.OwnerID != "" && profile.OwnerID != "" && prevSess.Account.OwnerID != profile.OwnerID {
		c.mu.Lock()
		_ = os.Remove(c.ClientKeyPath())
		c.mu.Unlock()
	}

	pubKeyLine, fp, err := c.EnsureClientSSHKey()
	if err != nil {
		return PublicCloudStatus{}, err
	}
	uploadedKey, err := UploadSSHKey(ctx, base, pin, cleanToken, label, pubKeyLine)
	if err != nil {
		return PublicCloudStatus{}, err
	}
	if uploadedKey.Fingerprint != "" {
		fp = uploadedKey.Fingerprint
	}

	hosts, hostsErr := discoverHostsWithUnauthorized(ctx, base, pin, cleanToken)
	if errors.Is(hostsErr, ErrCloudUnauthorized) {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = DeleteSSHKey(cleanCtx, base, pin, cleanToken, uploadedKey.ID)
		return PublicCloudStatus{}, hostsErr
	}

	sess := CloudSession{
		ServerURL:            base,
		TLSPin:               pin,
		ClientToken:          cleanToken,
		Account:              profile,
		DeviceKeyID:          uploadedKey.ID,
		DeviceKeyFingerprint: fp,
		DeviceLabel:          label,
	}
	if err := c.Save(sess); err != nil {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		_ = DeleteSSHKey(cleanCtx, base, pin, cleanToken, uploadedKey.ID)
		_ = LogoutToken(cleanCtx, base, pin, cleanToken)
		return PublicCloudStatus{}, err
	}
	if prevSess != nil && prevSess.ClientToken != "" && prevSess.ClientToken != cleanToken {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanCancel()
		if prevSess.DeviceKeyID != "" && (prevSess.Account.OwnerID == "" || profile.OwnerID == "" || prevSess.Account.OwnerID != profile.OwnerID || prevSess.ServerURL != base || prevSess.DeviceKeyID != uploadedKey.ID) {
			_ = DeleteSSHKey(cleanCtx, prevSess.ServerURL, prevSess.TLSPin, prevSess.ClientToken, prevSess.DeviceKeyID)
		}
		_ = LogoutToken(cleanCtx, prevSess.ServerURL, prevSess.TLSPin, prevSess.ClientToken)
	}
	if hostStore != nil {
		_ = hostStore.SyncCloudManagedToken(base, pin, cleanToken)
	}
	if hosts == nil {
		hosts = []RelayHostInfo{}
	}
	status := PublicCloudStatus{
		SignedIn:             true,
		DefaultServerURL:     DefaultCloudURL,
		ServerURL:            base,
		TLSPin:               pin,
		Account:              &profile,
		DeviceKeyID:          sess.DeviceKeyID,
		DeviceKeyFingerprint: sess.DeviceKeyFingerprint,
		Hosts:                hosts,
		LocalRelay:           c.InspectLocalRelay(),
	}
	if hostsErr != nil {
		status.HostsError = hostsErr.Error()
	}
	return status, nil
}

// Status returns the sanitized Cloud account status, optionally refreshing from the relay.
func (c *CloudStore) Status(ctx context.Context, hostStore *Store, refresh bool, providersURL, providersPin string) PublicCloudStatus {
	out := PublicCloudStatus{
		DefaultServerURL: DefaultCloudURL,
		Hosts:            []RelayHostInfo{},
		LocalRelay:       c.InspectLocalRelay(),
	}
	sess, err := c.Load()
	if err != nil {
		out.HostsError = err.Error()
		return out
	}
	if sess == nil {
		if refresh {
			target := strings.TrimSpace(providersURL)
			if target == "" {
				target = DefaultCloudURL
			}
			if prov, pErr := FetchAuthProviders(ctx, target, providersPin); pErr == nil {
				out.Providers = &prov
			}
		}
		return out
	}

	out.SignedIn = true
	out.ServerURL = sess.ServerURL
	out.TLSPin = sess.TLSPin
	acctCopy := sess.Account
	out.Account = &acctCopy
	out.DeviceKeyID = sess.DeviceKeyID
	out.DeviceKeyFingerprint = sess.DeviceKeyFingerprint

	if !refresh {
		return out
	}

	// Capture snapshot token so concurrent SignOut or account switch cannot be clobbered.
	expectedToken := sess.ClientToken
	expiredStatus := func(serverURL, tlsPin string) PublicCloudStatus {
		c.HandleExpiredIfTokenMatches(expectedToken, hostStore)
		resp := PublicCloudStatus{
			SignedIn:         false,
			DefaultServerURL: DefaultCloudURL,
			Hosts:            []RelayHostInfo{},
			HostsError:       ErrCloudUnauthorized.Error(),
			SessionExpired:   true,
			LocalRelay:       out.LocalRelay,
		}
		target := strings.TrimSpace(providersURL)
		if target == "" {
			target = serverURL
		}
		pin := providersPin
		if pin == "" {
			pin = tlsPin
		}
		if target != "" {
			if prov, pErr := FetchAuthProviders(ctx, target, pin); pErr == nil {
				resp.Providers = &prov
			}
		}
		return resp
	}

	// Ensure managed key exists and is uploaded if missing.
	_, statErr := os.Lstat(c.ClientKeyPath())
	keyChanged := false
	if sess.DeviceKeyID == "" || statErr != nil {
		pubKeyLine, fp, kErr := c.EnsureClientSSHKey()
		if kErr == nil {
			label := sess.DeviceLabel
			if label == "" {
				label = DefaultDeviceLabel("Modex Client")
			}
			uploaded, uErr := UploadSSHKey(ctx, sess.ServerURL, sess.TLSPin, expectedToken, label, pubKeyLine)
			if errors.Is(uErr, ErrCloudUnauthorized) {
				return expiredStatus(sess.ServerURL, sess.TLSPin)
			}
			if uErr == nil {
				sess.DeviceKeyID = uploaded.ID
				if uploaded.Fingerprint != "" {
					sess.DeviceKeyFingerprint = uploaded.Fingerprint
				} else {
					sess.DeviceKeyFingerprint = fp
				}
				keyChanged = true
			}
		}
	}

	freshAcct, aErr := FetchAccount(ctx, sess.ServerURL, sess.TLSPin, expectedToken)
	if errors.Is(aErr, ErrCloudUnauthorized) {
		return expiredStatus(sess.ServerURL, sess.TLSPin)
	}
	if aErr == nil {
		sess.Account = freshAcct
		acctCopy = freshAcct
		out.Account = &acctCopy
	}
	hosts, hErr := discoverHostsWithUnauthorized(ctx, sess.ServerURL, sess.TLSPin, expectedToken)
	if errors.Is(hErr, ErrCloudUnauthorized) {
		return expiredStatus(sess.ServerURL, sess.TLSPin)
	}
	if hErr != nil {
		out.HostsError = hErr.Error()
	} else {
		out.Hosts = hosts
	}
	if keyChanged || aErr == nil {
		c.saveIfTokenMatches(expectedToken, *sess)
		out.DeviceKeyID = sess.DeviceKeyID
		out.DeviceKeyFingerprint = sess.DeviceKeyFingerprint
	}
	return out
}

func (c *CloudStore) saveIfTokenMatches(expectedToken string, updated CloudSession) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, err := c.loadLocked()
	if err != nil || cur == nil || cur.ClientToken != expectedToken {
		return false
	}
	updated.UpdatedAt = time.Now().Unix()
	raw, err := json.MarshalIndent(updated, "", "  ")
	if err != nil {
		return false
	}
	return hoststate.WritePrivateFileAtomic(c.sessionFilePath(), append(raw, '\n')) == nil
}

// HandleExpiredIfTokenMatches clears local Cloud session state and Cloud-managed
// profiles only if the on-disk session still matches expectedToken.
func (c *CloudStore) HandleExpiredIfTokenMatches(expectedToken string, hostStore *Store) bool {
	c.mu.Lock()
	cur, err := c.loadLocked()
	if err != nil || cur == nil || cur.ClientToken != expectedToken {
		c.mu.Unlock()
		return false
	}
	_ = os.Remove(c.sessionFilePath())
	_ = os.Remove(c.ClientKeyPath())
	c.mu.Unlock()
	if hostStore != nil {
		_, _ = hostStore.DeleteCloudManaged()
	}
	return true
}

// SignOut clears local session state & Cloud-managed profiles immediately and
// best-effort revokes the remote SSH key and session token.
func (c *CloudStore) SignOut(ctx context.Context, hostStore *Store) ([]string, error) {
	sess, _ := c.Load()
	_ = c.Clear()
	var removed []string
	if hostStore != nil {
		var err error
		removed, err = hostStore.DeleteCloudManaged()
		if err != nil {
			return removed, err
		}
	}
	if sess != nil {
		rctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if sess.DeviceKeyID != "" {
			_ = DeleteSSHKey(rctx, sess.ServerURL, sess.TLSPin, sess.ClientToken, sess.DeviceKeyID)
		}
		_ = LogoutToken(rctx, sess.ServerURL, sess.TLSPin, sess.ClientToken)
	}
	return removed, nil
}

// PrepareHostProfile upserts a Cloud-managed HostProfile for the given Relay host
// bound to the active CloudSession token and local managed Ed25519 client key.
func (c *CloudStore) PrepareHostProfile(hostStore *Store, host RelayHostInfo) (HostProfile, error) {
	if hostStore == nil {
		return HostProfile{}, errors.New("host store unavailable")
	}
	sess, err := c.Load()
	if err != nil {
		return HostProfile{}, err
	}
	if sess == nil {
		return HostProfile{}, errors.New("Sign in to Modex Cloud first.")
	}
	if strings.TrimSpace(host.SSHUser) == "" || !ValidFingerprint(host.SSHHostPin) {
		return HostProfile{}, fmt.Errorf("Run modex-host --login on %q so it publishes its SSH user and host fingerprint.", host.Name)
	}
	if _, _, err := c.EnsureClientSSHKey(); err != nil {
		return HostProfile{}, err
	}
	platform := PlatformPOSIX
	if isWindowsDrivePath(strings.TrimSpace(host.StateDir)) {
		platform = PlatformWindows
	}
	name := sanitizeCloudText(host.Name)
	if name == "" {
		name = host.HostID
	}
	return hostStore.Upsert(SaveHostInput{
		ID:              CloudProfileID(host.HostID),
		Name:            name,
		Mode:            ModeRelay,
		Platform:        platform,
		User:            strings.TrimSpace(host.SSHUser),
		HostFingerprint: strings.TrimSpace(host.SSHHostPin),
		StateDir:        strings.TrimSpace(host.StateDir),
		IdentityPath:    c.ClientKeyPath(),
		ClearManagedKey: true,
		RelayURL:        sess.ServerURL,
		RelayTLSPin:     sess.TLSPin,
		RelayHostID:     strings.TrimSpace(host.HostID),
		RelayToken:      sess.ClientToken,
		CloudManaged:    true,
	})
}
