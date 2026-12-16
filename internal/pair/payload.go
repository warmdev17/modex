package pair

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayproto"
)

const (
	Scheme         = "modex"
	HostRoute      = "pair"
	PathV1         = "/v1"
	DefaultSSHPort = 22
	PlatformPOSIX  = "posix"
	PlatformWin    = "windows"
	MaxAlternates  = 3
)

var (
	tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{16,128}$`)
	// Rejected substrings and query keys so private key material can never ride in a QR code.
	privateKeyMarkers = []string{
		"BEGIN OPENSSH PRIVATE KEY",
		"BEGIN RSA PRIVATE KEY",
		"BEGIN EC PRIVATE KEY",
		"BEGIN DSA PRIVATE KEY",
		"BEGIN PRIVATE KEY",
		"BEGIN ENCRYPTED PRIVATE KEY",
	}
	disallowedQueryKeys = map[string]struct{}{
		"priv":        {},
		"private_key": {},
		"key":         {},
		"secret":      {},
		"secret_key":  {},
		"pem":         {},
		"password":    {},
		"passphrase":  {},
	}
)

// Payload captures the Direct SSH QR pairing parameters carried by modex://pair/v1 URIs.
type Payload struct {
	Host        string   `json:"host"`
	Alternates  []string `json:"alternates,omitempty"`
	SSHPort     int      `json:"ssh_port"`
	SSHUser     string   `json:"ssh_user"`
	SSHPin      string   `json:"ssh_pin"`
	Platform    string   `json:"platform"`
	DisplayName string   `json:"display_name,omitempty"`
	HostBinary  string   `json:"host_binary,omitempty"`
	StateDir    string   `json:"state_dir,omitempty"`
	PairPort    int      `json:"pair_port,omitempty"`
	TLSPin      string   `json:"tls_pin,omitempty"`
	Token       string   `json:"token,omitempty"`
}

// GenerateToken returns a cryptographically random 192-bit URL-safe one-time pairing token.
func GenerateToken() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

// SupportsExchange reports whether this payload advertises a temporary TLS-pinned public-key exchange endpoint.
func (p Payload) SupportsExchange() bool {
	return p.PairPort > 0 && p.TLSPin != "" && p.Token != ""
}

// Candidates returns the de-duplicated ordered host list with primary first followed by alternates.
func (p Payload) Candidates() []string {
	out := make([]string, 0, 1+len(p.Alternates))
	seen := map[string]struct{}{}
	add := func(raw string) {
		h := normalizeHostCandidate(raw)
		if h == "" {
			return
		}
		key := strings.ToLower(h)
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		out = append(out, h)
	}
	add(p.Host)
	for _, alt := range p.Alternates {
		add(alt)
	}
	return out
}

// Normalized validates and canonicalizes p.
func (p Payload) Normalized() (Payload, error) {
	host := normalizeHostCandidate(p.Host)
	if !isValidHostCandidate(host) {
		return Payload{}, errors.New("invalid SSH host address")
	}

	var alternates []string
	seen := map[string]struct{}{strings.ToLower(host): {}}
	for _, rawAlt := range p.Alternates {
		alt := normalizeHostCandidate(rawAlt)
		if alt == "" {
			continue
		}
		if !isValidHostCandidate(alt) {
			return Payload{}, fmt.Errorf("invalid alternate host address %q", rawAlt)
		}
		key := strings.ToLower(alt)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		alternates = append(alternates, alt)
		if len(alternates) > MaxAlternates {
			return Payload{}, fmt.Errorf("at most %d alternate hosts are supported", MaxAlternates)
		}
	}

	port := p.SSHPort
	if port == 0 {
		port = DefaultSSHPort
	}
	if port < 1 || port > 65535 {
		return Payload{}, fmt.Errorf("invalid SSH port %d", port)
	}

	user := strings.TrimSpace(p.SSHUser)
	if user == "" || len(user) > 128 || hasSpaceOrControl(user) {
		return Payload{}, errors.New("invalid SSH username")
	}

	sshPin := strings.TrimSpace(p.SSHPin)
	if !relayproto.ValidTLSPin(sshPin) {
		return Payload{}, errors.New("invalid SSH host-key SHA256 fingerprint")
	}

	platform, err := normalizePlatform(p.Platform)
	if err != nil {
		return Payload{}, err
	}

	name := strings.TrimSpace(p.DisplayName)
	if utf8.RuneCountInString(name) > 80 || hasControlRune(name) || containsPrivateKeyMaterial(name) {
		return Payload{}, errors.New("invalid display name")
	}

	binary := strings.TrimSpace(p.HostBinary)
	if !isSafeRemotePath(binary, platform) || containsPrivateKeyMaterial(binary) {
		return Payload{}, errors.New("invalid host binary path")
	}
	stateDir := strings.TrimSpace(p.StateDir)
	if !isSafeRemotePath(stateDir, platform) || containsPrivateKeyMaterial(stateDir) {
		return Payload{}, errors.New("invalid state directory path")
	}

	tlsPin := strings.TrimSpace(p.TLSPin)
	token := strings.TrimSpace(p.Token)
	pairPort := p.PairPort
	hasAnyExchange := pairPort != 0 || tlsPin != "" || token != ""
	if hasAnyExchange {
		if pairPort < 1 || pairPort > 65535 {
			return Payload{}, errors.New("invalid pairing exchange port")
		}
		if !relayproto.ValidTLSPin(tlsPin) {
			return Payload{}, errors.New("invalid pairing TLS SHA256 fingerprint")
		}
		if !tokenPattern.MatchString(token) {
			return Payload{}, errors.New("invalid one-time pairing token")
		}
	}

	return Payload{
		Host:        host,
		Alternates:  alternates,
		SSHPort:     port,
		SSHUser:     user,
		SSHPin:      sshPin,
		Platform:    platform,
		DisplayName: name,
		HostBinary:  binary,
		StateDir:    stateDir,
		PairPort:    pairPort,
		TLSPin:      tlsPin,
		Token:       token,
	}, nil
}

// Encode validates p and serializes it into a compact modex://pair/v1?... URI.
func (p Payload) Encode() (string, error) {
	norm, err := p.Normalized()
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("h", norm.Host)
	if len(norm.Alternates) > 0 {
		q.Set("addrs", strings.Join(norm.Alternates, ","))
	}
	if norm.SSHPort != DefaultSSHPort {
		q.Set("p", strconv.Itoa(norm.SSHPort))
	}
	q.Set("u", norm.SSHUser)
	q.Set("k", norm.SSHPin)
	if norm.Platform != PlatformPOSIX {
		q.Set("os", norm.Platform)
	}
	if norm.DisplayName != "" {
		q.Set("n", norm.DisplayName)
	}
	if norm.HostBinary != "" {
		q.Set("b", norm.HostBinary)
	}
	if norm.StateDir != "" {
		q.Set("s", norm.StateDir)
	}
	if norm.SupportsExchange() {
		q.Set("ep", strconv.Itoa(norm.PairPort))
		q.Set("tp", norm.TLSPin)
		q.Set("t", norm.Token)
	}
	uri := Scheme + "://" + HostRoute + PathV1 + "?" + q.Encode()
	if containsPrivateKeyMaterial(uri) {
		return "", errors.New("refusing to encode private key material in pairing URI")
	}
	return uri, nil
}

// Parse validates and decodes a modex://pair/v1?... URI into a normalized Payload.
func Parse(raw string) (Payload, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 4096 || containsPrivateKeyMaterial(trimmed) {
		return Payload{}, errors.New("invalid or unsafe pairing URI")
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return Payload{}, errors.New("malformed pairing URI")
	}
	if !strings.EqualFold(u.Scheme, Scheme) || !strings.EqualFold(u.Host, HostRoute) || u.Path != PathV1 {
		return Payload{}, errors.New("unsupported pairing URI scheme or version")
	}
	if u.User != nil {
		return Payload{}, errors.New("pairing URI must not include userinfo")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return Payload{}, errors.New("malformed pairing URI query")
	}
	for k, vals := range q {
		if _, banned := disallowedQueryKeys[strings.ToLower(strings.TrimSpace(k))]; banned {
			return Payload{}, fmt.Errorf("disallowed parameter %q in pairing URI", k)
		}
		if containsPrivateKeyMaterial(k) {
			return Payload{}, errors.New("invalid or unsafe pairing URI")
		}
		for _, v := range vals {
			if containsPrivateKeyMaterial(v) {
				return Payload{}, errors.New("invalid or unsafe pairing URI")
			}
		}
	}

	sshPort := DefaultSSHPort
	if rawPort := strings.TrimSpace(q.Get("p")); rawPort != "" {
		parsed, err := strconv.Atoi(rawPort)
		if err != nil || parsed < 1 || parsed > 65535 {
			return Payload{}, errors.New("invalid SSH port in pairing URI")
		}
		sshPort = parsed
	}

	var pairPort int
	if rawPairPort := strings.TrimSpace(q.Get("ep")); rawPairPort != "" {
		parsed, err := strconv.Atoi(rawPairPort)
		if err != nil || parsed < 1 || parsed > 65535 {
			return Payload{}, errors.New("invalid pairing port in pairing URI")
		}
		pairPort = parsed
	}

	var alternates []string
	if rawAddrs := strings.TrimSpace(q.Get("addrs")); rawAddrs != "" {
		alternates = strings.Split(rawAddrs, ",")
	}

	osName := strings.TrimSpace(q.Get("os"))
	if osName == "" {
		osName = PlatformPOSIX
	}

	p := Payload{
		Host:        q.Get("h"),
		Alternates:  alternates,
		SSHPort:     sshPort,
		SSHUser:     q.Get("u"),
		SSHPin:      q.Get("k"),
		Platform:    osName,
		DisplayName: q.Get("n"),
		HostBinary:  q.Get("b"),
		StateDir:    q.Get("s"),
		PairPort:    pairPort,
		TLSPin:      q.Get("tp"),
		Token:       q.Get("t"),
	}
	return p.Normalized()
}

func containsPrivateKeyMaterial(raw string) bool {
	upper := strings.ToUpper(raw)
	for _, m := range privateKeyMarkers {
		if strings.Contains(upper, m) {
			return true
		}
	}
	return false
}

func normalizePlatform(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", PlatformPOSIX, "linux", "darwin", "macos":
		return PlatformPOSIX, nil
	case PlatformWin:
		return PlatformWin, nil
	default:
		return "", fmt.Errorf("unsupported host platform %q", raw)
	}
}

func normalizeHostCandidate(raw string) string {
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]") {
		inner := s[1 : len(s)-1]
		if addr, err := netip.ParseAddr(inner); err == nil && addr.Is6() {
			return addr.WithZone("").String()
		}
	}
	if addr, err := netip.ParseAddr(s); err == nil {
		return addr.Unmap().WithZone("").String()
	}
	return s
}

func isValidHostCandidate(host string) bool {
	if host == "" || len(host) > 253 || hasSpaceOrControl(host) {
		return false
	}
	if strings.ContainsAny(host, `/\?#@[]`) {
		return false
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsValid() && !addr.IsUnspecified() && !addr.IsMulticast()
	}
	if strings.Contains(host, ":") || strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return false
	}
	return true
}

func hasControlRune(s string) bool {
	return strings.IndexFunc(s, unicode.IsControl) >= 0
}

func hasSpaceOrControl(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}) >= 0
}

func isSafeRemotePath(value, platform string) bool {
	if value == "" {
		return true
	}
	if strings.ContainsAny(value, "\r\n\x00") || strings.HasPrefix(value, `\\`) {
		return false
	}
	if platform == PlatformWin || hoststate.IsSafeWindowsAbs(value) {
		if platform == PlatformWin && strings.HasPrefix(value, "/") {
			return false
		}
		return hoststate.IsSafeWindowsAbs(value) && !strings.ContainsAny(value, ";|&<>$`%\"'^!{}@#")
	}
	return strings.HasPrefix(value, "/")
}
