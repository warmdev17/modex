// Package remotehub manages saved Direct SSH / Cloud Relay host profiles and
// establishes authenticated remote supervisor, attachment SFTP, and loopback
// tunnel sessions for Modex Desktop / Web UI.
package remotehub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/pair"
)

const (
	LocalProfileID = "local"

	ModeDirect = "direct"
	ModeRelay  = "relay"
	ModeAuto   = "auto"

	PlatformPOSIX   = "posix"
	PlatformWindows = "windows"

	maxHostsFileBytes  = 2 << 20
	maxPrivateKeyBytes = 256 * 1024
	maxSavedHosts      = 64
)

var (
	ErrHostNotFound      = errors.New("host profile not found")
	ErrCannotDeleteLocal = errors.New("cannot delete the built-in local host")
	ErrForbiddenPath     = errors.New("forbidden remote attachment path")

	pinPattern     = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)
	hostIDPattern  = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)
	winUnsafeChars = ";|&<>$`%\"'^!{}@#"
)

// HostProfile stores non-key connection configuration for a saved remote Modex host.
type HostProfile struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Mode            string `json:"mode"`
	Platform        string `json:"platform"`
	Host            string `json:"host,omitempty"`
	Port            int    `json:"port,omitempty"`
	User            string `json:"user,omitempty"`
	HostFingerprint string `json:"host_fingerprint"`
	HostBinary      string `json:"host_binary,omitempty"`
	StateDir        string `json:"state_dir,omitempty"`
	IdentityPath    string `json:"identity_path,omitempty"`
	HasManagedKey   bool   `json:"has_managed_key,omitempty"`
	RelayURL        string `json:"relay_url,omitempty"`
	RelayTLSPin     string `json:"relay_tls_pin,omitempty"`
	RelayHostID     string `json:"relay_host_id,omitempty"`
	RelayToken      string `json:"relay_token,omitempty"`
	CloudManaged    bool   `json:"cloud_managed,omitempty"`
	UpdatedAt       int64  `json:"updated_at,omitempty"`
}

// PublicProfile is the sanitized API view of a HostProfile without secret tokens or keys.
type PublicProfile struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Local           bool   `json:"local,omitempty"`
	Mode            string `json:"mode"`
	Platform        string `json:"platform"`
	Host            string `json:"host,omitempty"`
	Port            int    `json:"port,omitempty"`
	User            string `json:"user,omitempty"`
	HostFingerprint string `json:"host_fingerprint,omitempty"`
	HostBinary      string `json:"host_binary,omitempty"`
	StateDir        string `json:"state_dir,omitempty"`
	IdentityPath    string `json:"identity_path,omitempty"`
	KeySource       string `json:"key_source"`
	HasKey          bool   `json:"has_key"`
	RelayURL        string `json:"relay_url,omitempty"`
	RelayTLSPin     string `json:"relay_tls_pin,omitempty"`
	RelayHostID     string `json:"relay_host_id,omitempty"`
	HasRelayToken   bool   `json:"has_relay_token"`
	CloudManaged    bool   `json:"cloud_managed,omitempty"`
	UpdatedAt       int64  `json:"updated_at,omitempty"`
}

// SaveHostInput defines caller-supplied fields when adding or updating a remote host profile.
type SaveHostInput struct {
	ID              string `json:"id,omitempty"`
	Name            string `json:"name"`
	Mode            string `json:"mode"`
	Platform        string `json:"platform"`
	Host            string `json:"host,omitempty"`
	Port            int    `json:"port,omitempty"`
	User            string `json:"user,omitempty"`
	HostFingerprint string `json:"host_fingerprint"`
	HostBinary      string `json:"host_binary,omitempty"`
	StateDir        string `json:"state_dir,omitempty"`
	IdentityPath    string `json:"identity_path,omitempty"`
	PrivateKeyPEM   string `json:"private_key_pem,omitempty"`
	ClearManagedKey bool   `json:"clear_managed_key,omitempty"`
	RelayURL        string `json:"relay_url,omitempty"`
	RelayTLSPin     string `json:"relay_tls_pin,omitempty"`
	RelayHostID     string `json:"relay_host_id,omitempty"`
	RelayToken      string `json:"relay_token,omitempty"`
	CloudManaged    bool   `json:"cloud_managed,omitempty"`
}

// ParsedPairURI normalizes fields decoded from a modex://pair/v1?... URI.
type ParsedPairURI struct {
	Name            string   `json:"name,omitempty"`
	Host            string   `json:"host"`
	Alternates      []string `json:"alternates,omitempty"`
	Port            int      `json:"port"`
	User            string   `json:"user"`
	HostFingerprint string   `json:"host_fingerprint"`
	Platform        string   `json:"platform"`
	HostBinary      string   `json:"host_binary,omitempty"`
	StateDir        string   `json:"state_dir,omitempty"`
	PairPort        int      `json:"pair_port,omitempty"`
	TLSPin          string   `json:"tls_pin,omitempty"`
	Token           string   `json:"token,omitempty"`
}

// LocalPublicProfile describes the built-in local modex-host target.
func LocalPublicProfile(platform string) PublicProfile {
	return PublicProfile{
		ID:        LocalProfileID,
		Name:      "This computer",
		Local:     true,
		Mode:      "local",
		Platform:  platform,
		KeySource: "none",
	}
}

// ToPublic strips secrets from p for safe HTTP/WS serialization.
func (p HostProfile) ToPublic() PublicProfile {
	keySource := "none"
	hasKey := false
	switch {
	case p.HasManagedKey:
		keySource = "managed"
		hasKey = true
	case strings.TrimSpace(p.IdentityPath) != "":
		keySource = "file"
		hasKey = true
	}
	return PublicProfile{
		ID:              p.ID,
		Name:            p.Name,
		Mode:            p.Mode,
		Platform:        p.Platform,
		Host:            p.Host,
		Port:            p.Port,
		User:            p.User,
		HostFingerprint: p.HostFingerprint,
		HostBinary:      p.HostBinary,
		StateDir:        p.StateDir,
		IdentityPath:    p.IdentityPath,
		KeySource:       keySource,
		HasKey:          hasKey,
		RelayURL:        p.RelayURL,
		RelayTLSPin:     p.RelayTLSPin,
		RelayHostID:     p.RelayHostID,
		HasRelayToken:   strings.TrimSpace(p.RelayToken) != "",
		CloudManaged:    p.CloudManaged,
		UpdatedAt:       p.UpdatedAt,
	}
}

// CloudProfileID returns a deterministic HostProfile ID for a Cloud Relay host ID.
func CloudProfileID(relayHostID string) string {
	raw := strings.TrimSpace(relayHostID)
	var b strings.Builder
	needsHash := raw == ""
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
			needsHash = true
		}
	}
	slug := b.String()
	const prefix = "cloud_"
	if len(prefix)+len(slug) > 64 || needsHash {
		sum := sha256.Sum256([]byte(raw))
		h := hex.EncodeToString(sum[:6])
		maxSlug := 64 - len(prefix) - 1 - len(h)
		if len(slug) > maxSlug {
			slug = slug[:maxSlug]
		}
		if slug == "" {
			return prefix + h
		}
		return prefix + slug + "_" + h
	}
	return prefix + slug
}

// EffectivePlatform resolves posix vs windows from explicit platform or target paths.
func (p HostProfile) EffectivePlatform() string {
	if strings.EqualFold(p.Platform, PlatformWindows) ||
		isWindowsDrivePath(strings.TrimSpace(p.HostBinary)) ||
		isWindowsDrivePath(strings.TrimSpace(p.StateDir)) ||
		strings.HasSuffix(strings.ToLower(strings.TrimSpace(p.HostBinary)), ".exe") {
		return PlatformWindows
	}
	return PlatformPOSIX
}

func hasControlOrNewline(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func isWindowsDrivePath(value string) bool {
	if len(value) < 3 {
		return false
	}
	c := value[0]
	isAlpha := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
	return isAlpha && value[1] == ':' && (value[2] == '\\' || value[2] == '/')
}

func isSafeRemotePath(value, platform string) bool {
	if value == "" {
		return true
	}
	if hasControlOrNewline(value) || strings.HasPrefix(value, `\\`) {
		return false
	}
	eff := platform
	if eff != PlatformWindows && isWindowsDrivePath(value) {
		eff = PlatformWindows
	}
	if eff == PlatformWindows {
		if platform == PlatformWindows && strings.HasPrefix(value, "/") {
			return false
		}
		return isWindowsDrivePath(value) && !strings.ContainsAny(value, winUnsafeChars)
	}
	return strings.HasPrefix(value, "/")
}

// ValidFingerprint reports whether s matches `SHA256:<43-char-unpadded-base64>`.
func ValidFingerprint(s string) bool {
	return pinPattern.MatchString(strings.TrimSpace(s))
}

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.Trim(strings.TrimSpace(host), "[]"))
	if h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func validRelayURL(raw string, allowQuery, wsOnly bool) bool {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 512 || hasControlOrNewline(trimmed) || strings.ContainsAny(trimmed, " #") {
		return false
	}
	if !allowQuery && strings.ContainsRune(trimmed, '?') {
		return false
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	if !allowQuery && (u.RawQuery != "" || u.ForceQuery) {
		return false
	}
	if strings.TrimSpace(u.Hostname()) == "" {
		return false
	}
	if portStr := u.Port(); portStr != "" {
		p, perr := strconv.Atoi(portStr)
		if perr != nil || p < 1 || p > 65535 {
			return false
		}
	}
	switch strings.ToLower(u.Scheme) {
	case "wss":
		return true
	case "https":
		return !wsOnly
	case "ws":
		return isLoopbackHostname(u.Hostname())
	case "http":
		return !wsOnly && isLoopbackHostname(u.Hostname())
	default:
		return false
	}
}

// ValidRelayControlURL checks whether raw is an https/wss URL (or loopback http/ws)
// with no embedded userinfo, query string, or fragment.
func ValidRelayControlURL(raw string) bool {
	return validRelayURL(raw, false, false)
}

// ValidateRelayWSURL checks whether raw is a wss URL (or loopback ws) safe for
// carrying Bearer authentication over WebSocket.
func ValidateRelayWSURL(raw string) bool {
	return validRelayURL(raw, true, true)
}

func normalizeSaveInput(in SaveHostInput, existing *HostProfile) (HostProfile, []byte, error) {
	id := strings.TrimSpace(in.ID)
	if id == "" && existing != nil {
		id = existing.ID
	}
	if id == LocalProfileID {
		return HostProfile{}, nil, errors.New("id 'local' is reserved")
	}
	if id != "" && !hostIDPattern.MatchString(id) {
		return HostProfile{}, nil, errors.New("invalid host id")
	}
	if id == "" {
		var b [8]byte
		if _, err := rand.Read(b[:]); err != nil {
			return HostProfile{}, nil, err
		}
		id = "host_" + hex.EncodeToString(b[:])
	}

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return HostProfile{}, nil, errors.New("Enter a display name for this host.")
	}
	if len(name) > 80 || hasControlOrNewline(name) {
		return HostProfile{}, nil, errors.New("Host name is invalid or too long.")
	}

	mode := strings.ToLower(strings.TrimSpace(in.Mode))
	switch mode {
	case ModeDirect, ModeRelay, ModeAuto:
	case "":
		mode = ModeDirect
	default:
		return HostProfile{}, nil, errors.New("Mode must be direct, relay, or auto.")
	}

	platform := strings.ToLower(strings.TrimSpace(in.Platform))
	switch platform {
	case PlatformPOSIX, PlatformWindows:
	case "":
		platform = PlatformPOSIX
	default:
		return HostProfile{}, nil, errors.New("Platform must be posix or windows.")
	}

	host := strings.TrimSpace(in.Host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		inner := strings.TrimSpace(host[1 : len(host)-1])
		if ip := net.ParseIP(inner); ip != nil {
			host = inner
		}
	}
	port := in.Port
	user := strings.TrimSpace(in.User)
	needsDirect := mode == ModeDirect || mode == ModeAuto
	if needsDirect {
		if host == "" || len(host) > 253 || strings.ContainsAny(host, " \t\r\n\x00/?#@[]") || (strings.ContainsRune(host, ':') && net.ParseIP(host) == nil) {
			return HostProfile{}, nil, errors.New("Enter a valid hostname or IP address without spaces.")
		}
		if port == 0 {
			port = 22
		}
		if port < 1 || port > 65535 {
			return HostProfile{}, nil, errors.New("Enter an SSH port from 1 to 65535.")
		}
	} else if port != 0 && (port < 1 || port > 65535) {
		return HostProfile{}, nil, errors.New("Enter an SSH port from 1 to 65535.")
	}

	if user == "" || hasControlOrNewline(user) {
		return HostProfile{}, nil, errors.New("Enter the SSH username.")
	}

	hostFP := strings.TrimSpace(in.HostFingerprint)
	if !ValidFingerprint(hostFP) {
		return HostProfile{}, nil, errors.New("Paste the verified SHA256:... SSH host key fingerprint.")
	}

	hostBin := strings.TrimSpace(in.HostBinary)
	stateDir := strings.TrimSpace(in.StateDir)
	effPlatform := platform
	if effPlatform == PlatformPOSIX && (isWindowsDrivePath(hostBin) || isWindowsDrivePath(stateDir) || strings.HasSuffix(strings.ToLower(hostBin), ".exe")) {
		effPlatform = PlatformWindows
	}
	if !isSafeRemotePath(hostBin, effPlatform) {
		return HostProfile{}, nil, errors.New("Host binary must be an absolute path or blank.")
	}
	if !isSafeRemotePath(stateDir, effPlatform) {
		return HostProfile{}, nil, errors.New("Remote state directory must be an absolute path or blank.")
	}

	relayURL := strings.TrimRight(strings.TrimSpace(in.RelayURL), "/")
	relayPin := strings.TrimSpace(in.RelayTLSPin)
	relayHostID := strings.TrimSpace(in.RelayHostID)
	relayToken := strings.TrimSpace(in.RelayToken)
	if relayToken == "" && existing != nil {
		relayToken = existing.RelayToken
	}

	needsRelay := mode == ModeRelay || mode == ModeAuto
	if needsRelay {
		if !ValidRelayControlURL(relayURL) {
			return HostProfile{}, nil, errors.New("Enter an https:// or wss:// Cloud Relay URL.")
		}
		if relayHostID == "" || len(relayHostID) > 128 || strings.ContainsAny(relayHostID, " \t\r\n\x00") {
			return HostProfile{}, nil, errors.New("Enter the Cloud Relay Host ID.")
		}
		if relayToken == "" || hasControlOrNewline(relayToken) {
			return HostProfile{}, nil, errors.New("Paste the Cloud Relay client token.")
		}
		if relayPin != "" && !ValidFingerprint(relayPin) {
			return HostProfile{}, nil, errors.New("Leave Relay TLS pin blank for CA certs or paste SHA256:...")
		}
	} else if relayPin != "" && !ValidFingerprint(relayPin) {
		return HostProfile{}, nil, errors.New("Relay TLS pin must be SHA256:...")
	}

	idPath := strings.TrimSpace(in.IdentityPath)
	if hasControlOrNewline(idPath) {
		return HostProfile{}, nil, errors.New("Identity path contains invalid control characters.")
	}

	var keyBytes []byte
	hasManagedKey := existing != nil && existing.HasManagedKey && !in.ClearManagedKey
	if strings.TrimSpace(in.PrivateKeyPEM) != "" {
		rawPEM := strings.TrimSpace(in.PrivateKeyPEM) + "\n"
		if len(rawPEM) > maxPrivateKeyBytes {
			return HostProfile{}, nil, errors.New("SSH private key exceeds maximum size.")
		}
		if _, err := ssh.ParsePrivateKey([]byte(rawPEM)); err != nil {
			return HostProfile{}, nil, errors.New("Import a valid unencrypted SSH private key.")
		}
		keyBytes = []byte(rawPEM)
		hasManagedKey = true
		idPath = ""
	}
	if !hasManagedKey && idPath == "" {
		return HostProfile{}, nil, errors.New("Provide an SSH private key path or paste an unencrypted SSH private key.")
	}

	p := HostProfile{
		ID:              id,
		Name:            name,
		Mode:            mode,
		Platform:        platform,
		Host:            host,
		Port:            port,
		User:            user,
		HostFingerprint: hostFP,
		HostBinary:      hostBin,
		StateDir:        stateDir,
		IdentityPath:    idPath,
		HasManagedKey:   hasManagedKey,
		RelayURL:        relayURL,
		RelayTLSPin:     relayPin,
		RelayHostID:     relayHostID,
		RelayToken:      relayToken,
		CloudManaged:    in.CloudManaged || (existing != nil && existing.CloudManaged),
		UpdatedAt:       time.Now().Unix(),
	}
	return p, keyBytes, nil
}

// ParsePairURI parses and validates a `modex://pair/v1?...` URI from `modex pair`.
func ParsePairURI(raw string) (ParsedPairURI, error) {
	pl, err := pair.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ParsedPairURI{}, err
	}
	plat := strings.ToLower(strings.TrimSpace(pl.Platform))
	if plat != PlatformWindows {
		plat = PlatformPOSIX
	}
	port := pl.SSHPort
	if port < 1 || port > 65535 {
		port = 22
	}
	return ParsedPairURI{
		Name:            pl.DisplayName,
		Host:            pl.Host,
		Alternates:      pl.Alternates,
		Port:            port,
		User:            pl.SSHUser,
		HostFingerprint: pl.SSHPin,
		Platform:        plat,
		HostBinary:      pl.HostBinary,
		StateDir:        pl.StateDir,
		PairPort:        pl.PairPort,
		TLSPin:          pl.TLSPin,
		Token:           pl.Token,
	}, nil
}

// Store persists saved remote host profiles and managed private SSH keys under a private state dir.
type Store struct {
	stateDir string
	mu       sync.Mutex
}

// NewStore creates a host profile store anchored at stateDir.
func NewStore(stateDir string) *Store {
	return &Store{stateDir: filepath.Clean(strings.TrimSpace(stateDir))}
}

func (s *Store) hostsFile() string {
	return filepath.Join(s.stateDir, "desktop-hosts.json")
}

func (s *Store) keysDir() string {
	return filepath.Join(s.stateDir, "host-keys")
}

func (s *Store) managedKeyPath(id string) string {
	return filepath.Join(s.keysDir(), id+".key")
}

func (s *Store) loadAllLocked() ([]HostProfile, error) {
	path := s.hostsFile()
	if _, err := os.Lstat(path); os.IsNotExist(err) {
		return nil, nil
	}
	f, err := hoststate.OpenPrivateFile(path, "desktop hosts config")
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, maxHostsFileBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxHostsFileBytes {
		return nil, errors.New("desktop hosts config exceeds maximum size")
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var list []HostProfile
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("parse desktop hosts config: %w", err)
	}
	return list, nil
}

func (s *Store) saveAllLocked(list []HostProfile) error {
	if err := hoststate.EnsurePrivateDir(s.stateDir); err != nil {
		return err
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].Name < list[j].Name
	})
	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return hoststate.WritePrivateFileAtomic(s.hostsFile(), append(raw, '\n'))
}

// List returns all saved host profiles sorted most-recently-updated first.
func (s *Store) List() ([]HostProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadAllLocked()
}

// Get fetches one saved host profile by ID.
func (s *Store) Get(id string) (HostProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list, err := s.loadAllLocked()
	if err != nil {
		return HostProfile{}, err
	}
	for _, item := range list {
		if item.ID == id {
			return item, nil
		}
	}
	return HostProfile{}, ErrHostNotFound
}

// Upsert validates, stores any supplied private key atomically with 0600 permissions,
// and saves the host profile.
func (s *Store) Upsert(in SaveHostInput) (HostProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.loadAllLocked()
	if err != nil {
		return HostProfile{}, err
	}
	var existing *HostProfile
	existingIdx := -1
	if trimID := strings.TrimSpace(in.ID); trimID != "" {
		for i := range list {
			if list[i].ID == trimID {
				cp := list[i]
				existing = &cp
				existingIdx = i
				break
			}
		}
	}
	if existing == nil && len(list) >= maxSavedHosts {
		return HostProfile{}, fmt.Errorf("maximum of %d saved host profiles reached", maxSavedHosts)
	}

	prof, keyBytes, err := normalizeSaveInput(in, existing)
	if err != nil {
		return HostProfile{}, err
	}
	if len(keyBytes) > 0 {
		if err := hoststate.EnsurePrivateDir(s.stateDir); err != nil {
			return HostProfile{}, err
		}
		if err := hoststate.EnsurePrivateDir(s.keysDir()); err != nil {
			return HostProfile{}, err
		}
		if err := hoststate.WritePrivateFileAtomic(s.managedKeyPath(prof.ID), keyBytes); err != nil {
			return HostProfile{}, err
		}
	} else if !prof.HasManagedKey && existing != nil && existing.HasManagedKey {
		_ = os.Remove(s.managedKeyPath(prof.ID))
	}

	if existingIdx >= 0 {
		list[existingIdx] = prof
	} else {
		list = append(list, prof)
	}
	if err := s.saveAllLocked(list); err != nil {
		return HostProfile{}, err
	}
	return prof, nil
}

// Delete removes a saved host profile and wipes any managed private key file.
func (s *Store) Delete(id string) error {
	id = strings.TrimSpace(id)
	if id == LocalProfileID {
		return ErrCannotDeleteLocal
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.loadAllLocked()
	if err != nil {
		return err
	}
	filtered := make([]HostProfile, 0, len(list))
	found := false
	for _, item := range list {
		if item.ID == id {
			found = true
			continue
		}
		filtered = append(filtered, item)
	}
	if !found {
		return ErrHostNotFound
	}
	if err := s.saveAllLocked(filtered); err != nil {
		return err
	}
	_ = os.Remove(s.managedKeyPath(id))
	return nil
}

// DeleteCloudManaged removes all Cloud-managed host profiles and their managed key files.
func (s *Store) DeleteCloudManaged() ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.loadAllLocked()
	if err != nil {
		return nil, err
	}
	filtered := make([]HostProfile, 0, len(list))
	var removed []string
	for _, item := range list {
		if item.CloudManaged {
			removed = append(removed, item.ID)
			continue
		}
		filtered = append(filtered, item)
	}
	if len(removed) == 0 {
		return nil, nil
	}
	if err := s.saveAllLocked(filtered); err != nil {
		return nil, err
	}
	for _, id := range removed {
		_ = os.Remove(s.managedKeyPath(id))
	}
	return removed, nil
}

// SyncCloudManagedToken refreshes RelayToken/RelayTLSPin on Cloud-managed profiles
// matching serverURL and removes Cloud-managed profiles pointing to a different server.
func (s *Store) SyncCloudManagedToken(serverURL, tlsPin, token string) error {
	normServer := NormalizeControlHTTPBase(serverURL)
	cleanPin := strings.TrimSpace(tlsPin)
	cleanToken := strings.TrimSpace(token)
	if normServer == "" || cleanToken == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	list, err := s.loadAllLocked()
	if err != nil {
		return err
	}
	next := make([]HostProfile, 0, len(list))
	var removed []string
	changed := false
	for _, item := range list {
		if !item.CloudManaged {
			next = append(next, item)
			continue
		}
		if !strings.EqualFold(NormalizeControlHTTPBase(item.RelayURL), normServer) {
			removed = append(removed, item.ID)
			changed = true
			continue
		}
		if item.RelayToken != cleanToken || item.RelayTLSPin != cleanPin {
			item.RelayToken = cleanToken
			item.RelayTLSPin = cleanPin
			item.UpdatedAt = time.Now().Unix()
			changed = true
		}
		next = append(next, item)
	}
	if !changed {
		return nil
	}
	if err := s.saveAllLocked(next); err != nil {
		return err
	}
	for _, id := range removed {
		_ = os.Remove(s.managedKeyPath(id))
	}
	return nil
}

// ExpandLocalPath expands a leading `~/` against the current user's home directory.
func ExpandLocalPath(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", nil
	}
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		if p == "~" {
			return home, nil
		}
		return filepath.Join(home, p[2:]), nil
	}
	return p, nil
}

// LoadKeyBytes loads and parses the private key configured on profile.
func (s *Store) LoadKeyBytes(p HostProfile) ([]byte, error) {
	var (
		f   *os.File
		err error
	)
	if p.HasManagedKey {
		f, err = hoststate.OpenPrivateFile(s.managedKeyPath(p.ID), "SSH private key")
	} else if strings.TrimSpace(p.IdentityPath) != "" {
		expanded, eErr := ExpandLocalPath(p.IdentityPath)
		if eErr != nil {
			return nil, eErr
		}
		if expanded == "" {
			return nil, errors.New("no SSH private key configured for this host")
		}
		f, err = hoststate.OpenRegularNoFollow(expanded)
	} else {
		return nil, errors.New("no SSH private key configured for this host")
	}
	if err != nil {
		return nil, fmt.Errorf("open SSH private key: %w", err)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxPrivateKeyBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxPrivateKeyBytes {
		return nil, errors.New("SSH private key exceeds maximum size")
	}
	if _, err := ssh.ParsePrivateKey(data); err != nil {
		return nil, errors.New("SSH private key is invalid or encrypted")
	}
	return data, nil
}
