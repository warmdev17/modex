package cloud

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/crypto/ssh"

	"github.com/warmdev/modex/internal/relayproto"
)

type OwnerRecord struct {
	ID              string            `json:"id"`
	Email           string            `json:"email,omitempty"`
	EmailVerified   bool              `json:"email_verified,omitempty"`
	DisplayName     string            `json:"display_name,omitempty"`
	PasswordHash    string            `json:"password_hash,omitempty"`
	OAuthIdentities map[string]string `json:"oauth_identities,omitempty"` // provider -> subject
	CreatedAt       string            `json:"created_at"`
	UpdatedAt       string            `json:"updated_at,omitempty"`
}

type TokenRecord struct {
	ID        string                `json:"id"`
	Hash      string                `json:"hash"`
	Scope     relayproto.TokenScope `json:"scope"`
	OwnerID   string                `json:"owner_id"`
	HostID    string                `json:"host_id,omitempty"`
	Label     string                `json:"label,omitempty"`
	Revoked   bool                  `json:"revoked,omitempty"`
	CreatedAt string                `json:"created_at"`
}

type HostRecord struct {
	ID           string              `json:"id"`
	OwnerID      string              `json:"owner_id"`
	Name         string              `json:"name"`
	Kind         relayproto.HostKind `json:"kind"`
	Capabilities []string            `json:"capabilities,omitempty"`
	SSHUser      string              `json:"ssh_user,omitempty"`
	SSHHostPin   string              `json:"ssh_host_pin,omitempty"`
	StateDir     string              `json:"state_dir,omitempty"`
	CreatedAt    string              `json:"created_at"`
	LastSeen     string              `json:"last_seen,omitempty"`
}

type SSHKeyRecord struct {
	ID          string `json:"id"`
	OwnerID     string `json:"owner_id"`
	Label       string `json:"label"`
	PublicKey   string `json:"public_key"`
	Fingerprint string `json:"fingerprint"`
	CreatedAt   string `json:"created_at"`
}

type WebSessionRecord struct {
	Hash      string `json:"hash"`
	OwnerID   string `json:"owner_id"`
	CSRFToken string `json:"csrf_token"`
	ExpiresAt string `json:"expires_at"`
	CreatedAt string `json:"created_at"`
}

type PushDeviceRecord struct {
	ID         string `json:"id"`
	OwnerID    string `json:"owner_id"`
	Platform   string `json:"platform"`
	Label      string `json:"label,omitempty"`
	FCMToken   string `json:"fcm_token,omitempty"`
	UpdatedAt  string `json:"updated_at"`
	LastPushAt string `json:"last_push_at,omitempty"`
}

type storeState struct {
	Owners      map[string]OwnerRecord `json:"owners"`
	Tokens      []TokenRecord          `json:"tokens"`
	Hosts       map[string]HostRecord  `json:"hosts"`
	SSHKeys     []SSHKeyRecord         `json:"ssh_keys,omitempty"`
	WebSessions []WebSessionRecord     `json:"web_sessions,omitempty"`
	PushDevices []PushDeviceRecord     `json:"push_devices,omitempty"`
}

var (
	ErrOwnerLimitReached = errors.New("account capacity reached on this server")
	ErrHostLimitReached  = errors.New("host limit reached for this account")
)

// StoreLimits bounds stored owners, hosts, active tokens, and web sessions to protect a shared relay.
type StoreLimits struct {
	MaxOwners               int // 0 = unlimited
	MaxHostsPerOwner        int // 0 = unlimited
	MaxClientTokensPerOwner int // 0 = unlimited
	MaxHostTokensPerHost    int // 0 = unlimited
	MaxWebSessionsPerOwner  int // 0 = unlimited
}

type Store struct {
	mu           sync.RWMutex
	path         string
	limits       StoreLimits
	lastHostSave map[string]time.Time
	state        storeState
}

func (s *Store) SetLimits(lim StoreLimits) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limits = lim
}

func (s *Store) Limits() StoreLimits {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.limits
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "state.json")
	s := &Store{
		path:         path,
		lastHostSave: map[string]time.Time{},
		state: storeState{
			Owners: map[string]OwnerRecord{},
			Hosts:  map[string]HostRecord{},
		},
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(raw, &s.state); err != nil {
		return nil, fmt.Errorf("corrupt cloud state: %w", err)
	}
	if s.state.Owners == nil {
		s.state.Owners = map[string]OwnerRecord{}
	}
	if s.state.Hosts == nil {
		s.state.Hosts = map[string]HostRecord{}
	}
	return s, nil
}

func (s *Store) saveLocked() error {
	raw, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(raw); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, s.path)
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if len(email) < 3 || len(email) > 254 || strings.ContainsAny(email, " \t\r\n\x00") {
		return "", errors.New("enter a valid email address")
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at != strings.LastIndexByte(email, '@') {
		return "", errors.New("enter a valid email address")
	}
	domain := email[at+1:]
	if len(domain) < 3 || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", errors.New("enter a valid email address")
	}
	return email, nil
}

func validatePassword(password string) error {
	if len(password) < 8 || len(password) > 128 {
		return errors.New("password must be 8 to 128 characters")
	}
	if strings.ContainsRune(password, '\x00') {
		return errors.New("invalid password")
	}
	return nil
}

func HashPassword(password string) (string, error) {
	if err := validatePassword(password); err != nil {
		return "", err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	dk, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("scrypt$%s$%s", hex.EncodeToString(salt), hex.EncodeToString(dk)), nil
}

func VerifyPassword(stored, password string) bool {
	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != "scrypt" {
		return false
	}
	salt, err := hex.DecodeString(parts[1])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := hex.DecodeString(parts[2])
	if err != nil || len(want) != 32 {
		return false
	}
	got, err := scrypt.Key([]byte(password), salt, 32768, 8, 1, 32)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(got, want) == 1
}

// ValidateSSHPublicKey strictly validates a single-line OpenSSH public key
// (ssh-ed25519 or ssh-rsa only, no options or newlines) and returns its
// normalized key material ("<type> <base64>") and SHA256 fingerprint.
func ValidateSSHPublicKey(raw string) (string, string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" || len(trimmed) > 4096 || strings.ContainsAny(trimmed, "\r\n\x00") {
		return "", "", errors.New("invalid SSH public key")
	}
	pub, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(trimmed))
	if err != nil || len(options) > 0 || len(strings.TrimSpace(string(rest))) > 0 {
		return "", "", errors.New("SSH public key must be a single clean key without options")
	}
	switch pub.Type() {
	case ssh.KeyAlgoED25519, ssh.KeyAlgoRSA:
	default:
		return "", "", fmt.Errorf("unsupported SSH key type %q (use ssh-ed25519 or ssh-rsa)", pub.Type())
	}
	canonical := pub.Type() + " " + base64.StdEncoding.EncodeToString(pub.Marshal())
	fp := ssh.FingerprintSHA256(pub)
	return canonical, fp, nil
}

func (s *Store) EnsureOwner(ownerID string) error {
	if strings.TrimSpace(ownerID) == "" {
		return errors.New("owner_id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Owners[ownerID]; ok {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339)
	s.state.Owners[ownerID] = OwnerRecord{
		ID:        ownerID,
		CreatedAt: now,
		UpdatedAt: now,
	}
	return s.saveLocked()
}

func (s *Store) ListOwners() []OwnerRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]OwnerRecord, 0, len(s.state.Owners))
	for _, o := range s.state.Owners {
		out = append(out, o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (s *Store) RegisterAccount(rawEmail, password, displayName string) (OwnerRecord, error) {
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return OwnerRecord{}, err
	}
	pwHash, err := HashPassword(password)
	if err != nil {
		return OwnerRecord{}, err
	}
	name := strings.TrimSpace(displayName)
	if len(name) > 80 {
		name = name[:80]
	}
	if name == "" {
		name = email[:strings.IndexByte(email, '@')]
	}
	id, err := randomHex(12)
	if err != nil {
		return OwnerRecord{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.state.Owners {
		if existing.Email != "" && strings.EqualFold(existing.Email, email) {
			return OwnerRecord{}, errors.New("an account with this email already exists")
		}
	}
	if s.limits.MaxOwners > 0 && len(s.state.Owners) >= s.limits.MaxOwners {
		return OwnerRecord{}, ErrOwnerLimitReached
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rec := OwnerRecord{
		ID:           "usr_" + id,
		Email:        email,
		DisplayName:  name,
		PasswordHash: pwHash,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	s.state.Owners[rec.ID] = rec
	if err := s.saveLocked(); err != nil {
		return OwnerRecord{}, err
	}
	return rec, nil
}

// LinkOwnerAccount attaches email/password credentials to an existing owner
// record (preserving its registered hosts and tokens).
func (s *Store) LinkOwnerAccount(ownerID, rawEmail, password, displayName string) (OwnerRecord, error) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" {
		return OwnerRecord{}, errors.New("owner_id is required")
	}
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return OwnerRecord{}, err
	}
	pwHash, err := HashPassword(password)
	if err != nil {
		return OwnerRecord{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.state.Owners[ownerID]
	if !ok {
		return OwnerRecord{}, fmt.Errorf("owner %q not found", ownerID)
	}
	for id, existing := range s.state.Owners {
		if id != ownerID && existing.Email != "" && strings.EqualFold(existing.Email, email) {
			return OwnerRecord{}, errors.New("email is already used by another account")
		}
	}
	rec.Email = email
	rec.PasswordHash = pwHash
	if strings.TrimSpace(displayName) != "" {
		rec.DisplayName = strings.TrimSpace(displayName)
	} else if rec.DisplayName == "" {
		rec.DisplayName = email[:strings.IndexByte(email, '@')]
	}
	rec.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	s.state.Owners[ownerID] = rec
	if err := s.saveLocked(); err != nil {
		return OwnerRecord{}, err
	}
	return rec, nil
}

func (s *Store) AuthenticatePassword(rawEmail, password string) (OwnerRecord, error) {
	email, err := normalizeEmail(rawEmail)
	if err != nil {
		return OwnerRecord{}, errors.New("invalid email or password")
	}
	s.mu.RLock()
	var found *OwnerRecord
	for _, o := range s.state.Owners {
		if o.Email != "" && strings.EqualFold(o.Email, email) {
			cp := o
			found = &cp
			break
		}
	}
	s.mu.RUnlock()
	if found == nil || found.PasswordHash == "" {
		return OwnerRecord{}, errors.New("invalid email or password")
	}
	if !VerifyPassword(found.PasswordHash, password) {
		return OwnerRecord{}, errors.New("invalid email or password")
	}
	return *found, nil
}

func (s *Store) HasOAuthIdentity(provider, subject string) bool {
	provider = strings.ToLower(strings.TrimSpace(provider))
	subject = strings.TrimSpace(subject)
	if provider == "" || subject == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, o := range s.state.Owners {
		if o.OAuthIdentities != nil && o.OAuthIdentities[provider] == subject {
			return true
		}
	}
	return false
}

func (s *Store) FindOrCreateOAuthOwner(provider, subject, rawEmail, displayName string, allowCreate bool) (OwnerRecord, error) {
	provider = strings.ToLower(strings.TrimSpace(provider))
	subject = strings.TrimSpace(subject)
	if provider == "" || subject == "" {
		return OwnerRecord{}, errors.New("invalid OAuth identity")
	}
	var email string
	if strings.TrimSpace(rawEmail) != "" {
		var err error
		email, err = normalizeEmail(rawEmail)
		if err != nil {
			email = ""
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for id, o := range s.state.Owners {
		if o.OAuthIdentities != nil && o.OAuthIdentities[provider] == subject {
			if email != "" && o.Email == "" {
				o.Email = email
				o.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				s.state.Owners[id] = o
				_ = s.saveLocked()
			}
			return o, nil
		}
	}
	if email != "" {
		for id, o := range s.state.Owners {
			if o.Email != "" && strings.EqualFold(o.Email, email) {
				// Prevent pre-account hijacking: never auto-link an OAuth identity
				// onto an unverified password-registered account.
				if o.PasswordHash != "" && !o.EmailVerified {
					return OwnerRecord{}, errors.New("an account with this email already exists using password sign-in; sign in with your password instead")
				}
				if o.OAuthIdentities == nil {
					o.OAuthIdentities = map[string]string{}
				}
				o.OAuthIdentities[provider] = subject
				o.EmailVerified = true
				o.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
				s.state.Owners[id] = o
				if err := s.saveLocked(); err != nil {
					return OwnerRecord{}, err
				}
				return o, nil
			}
		}
	}
	if !allowCreate {
		return OwnerRecord{}, errors.New("account registration is disabled on this server")
	}
	if s.limits.MaxOwners > 0 && len(s.state.Owners) >= s.limits.MaxOwners {
		return OwnerRecord{}, ErrOwnerLimitReached
	}
	id, err := randomHex(12)
	if err != nil {
		return OwnerRecord{}, err
	}
	name := strings.TrimSpace(displayName)
	if name == "" && email != "" {
		name = email[:strings.IndexByte(email, '@')]
	}
	if name == "" {
		name = provider + "-user"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	rec := OwnerRecord{
		ID:              "usr_" + id,
		Email:           email,
		EmailVerified:   email != "",
		DisplayName:     name,
		OAuthIdentities: map[string]string{provider: subject},
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	s.state.Owners[rec.ID] = rec
	if err := s.saveLocked(); err != nil {
		return OwnerRecord{}, err
	}
	return rec, nil
}

func (s *Store) AccountProfile(ownerID string) (relayproto.AccountProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.state.Owners[ownerID]
	if !ok {
		return relayproto.AccountProfile{}, false
	}
	hostsCount := 0
	for _, h := range s.state.Hosts {
		if h.OwnerID == ownerID {
			hostsCount++
		}
	}
	keysCount := 0
	for _, k := range s.state.SSHKeys {
		if k.OwnerID == ownerID {
			keysCount++
		}
	}
	display := o.DisplayName
	if display == "" {
		display = o.Email
	}
	if display == "" {
		display = o.ID
	}
	return relayproto.AccountProfile{
		OwnerID:      o.ID,
		Email:        o.Email,
		DisplayName:  display,
		HostsCount:   hostsCount,
		SSHKeysCount: keysCount,
		CreatedAt:    o.CreatedAt,
	}, true
}

func (s *Store) RegisterHost(ownerID, hostID, name string, kind relayproto.HostKind) (HostRecord, error) {
	return s.RegisterHostWithSSH(ownerID, hostID, name, kind, "", "", "")
}

func (s *Store) RegisterHostWithSSH(ownerID, hostID, name string, kind relayproto.HostKind, sshUser, sshHostPin, stateDir string) (HostRecord, error) {
	if strings.TrimSpace(ownerID) == "" {
		return HostRecord{}, errors.New("owner_id is required")
	}
	if kind == "" {
		kind = relayproto.HostKindRelay
	}
	if hostID == "" {
		id, err := randomHex(16)
		if err != nil {
			return HostRecord{}, err
		}
		hostID = id
	}
	if strings.TrimSpace(name) == "" {
		name = hostID
	}
	sshUser = strings.TrimSpace(sshUser)
	sshHostPin = strings.TrimSpace(sshHostPin)
	stateDir = strings.TrimSpace(stateDir)
	if sshHostPin != "" && !relayproto.ValidTLSPin(sshHostPin) {
		return HostRecord{}, errors.New("invalid ssh_host_pin")
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Owners[ownerID]; !ok {
		return HostRecord{}, errors.New("unknown owner")
	}
	if _, exists := s.state.Hosts[hostID]; !exists && s.limits.MaxHostsPerOwner > 0 {
		count := 0
		for _, h := range s.state.Hosts {
			if h.OwnerID == ownerID {
				count++
			}
		}
		if count >= s.limits.MaxHostsPerOwner {
			return HostRecord{}, ErrHostLimitReached
		}
	}
	rec := HostRecord{
		ID:         hostID,
		OwnerID:    ownerID,
		Name:       strings.TrimSpace(name),
		Kind:       kind,
		SSHUser:    sshUser,
		SSHHostPin: sshHostPin,
		StateDir:   stateDir,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339),
	}
	s.state.Hosts[hostID] = rec
	if err := s.saveLocked(); err != nil {
		return HostRecord{}, err
	}
	return rec, nil
}

func (s *Store) CreateToken(scope relayproto.TokenScope, ownerID, hostID, label string) (string, TokenRecord, error) {
	switch scope {
	case relayproto.ScopeClient, relayproto.ScopeHost, relayproto.ScopeEdge:
	default:
		return "", TokenRecord{}, fmt.Errorf("invalid token scope %q", scope)
	}
	if scope != relayproto.ScopeEdge && strings.TrimSpace(ownerID) == "" {
		return "", TokenRecord{}, errors.New("owner_id is required")
	}
	if scope == relayproto.ScopeHost && strings.TrimSpace(hostID) == "" {
		return "", TokenRecord{}, errors.New("host_id is required for host token")
	}
	secret, err := randomHex(32)
	if err != nil {
		return "", TokenRecord{}, err
	}
	tokenID, err := randomHex(8)
	if err != nil {
		return "", TokenRecord{}, err
	}
	rawToken := fmt.Sprintf("mxc_%s_%s", scope, secret)
	rec := TokenRecord{
		ID:        tokenID,
		Hash:      hashToken(rawToken),
		Scope:     scope,
		OwnerID:   ownerID,
		HostID:    hostID,
		Label:     strings.TrimSpace(label),
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if scope == relayproto.ScopeHost {
		h, ok := s.state.Hosts[hostID]
		if !ok || h.OwnerID != ownerID {
			return "", TokenRecord{}, errors.New("host does not belong to owner")
		}
	}
	active := make([]TokenRecord, 0, len(s.state.Tokens)+1)
	for _, existing := range s.state.Tokens {
		if !existing.Revoked {
			active = append(active, existing)
		}
	}
	active = append(active, rec)
	active = enforceTokenCap(active, scope, ownerID, hostID, s.limits)
	s.state.Tokens = active
	if err := s.saveLocked(); err != nil {
		return "", TokenRecord{}, err
	}
	return rawToken, rec, nil
}

func enforceTokenCap(tokens []TokenRecord, scope relayproto.TokenScope, ownerID, hostID string, lim StoreLimits) []TokenRecord {
	capLimit := 0
	switch scope {
	case relayproto.ScopeClient:
		capLimit = lim.MaxClientTokensPerOwner
	case relayproto.ScopeHost:
		capLimit = lim.MaxHostTokensPerHost
	}
	if capLimit <= 0 {
		return tokens
	}
	matches := func(t TokenRecord) bool {
		if t.Scope != scope || t.OwnerID != ownerID {
			return false
		}
		return scope != relayproto.ScopeHost || t.HostID == hostID
	}
	count := 0
	for _, t := range tokens {
		if matches(t) {
			count++
		}
	}
	if count <= capLimit {
		return tokens
	}
	toDrop := count - capLimit
	out := make([]TokenRecord, 0, len(tokens)-toDrop)
	for _, t := range tokens {
		if toDrop > 0 && matches(t) {
			toDrop--
			continue
		}
		out = append(out, t)
	}
	return out
}

func (s *Store) Authenticate(rawToken string, scopes ...relayproto.TokenScope) (TokenRecord, bool) {
	rawToken = strings.TrimSpace(rawToken)
	if rawToken == "" {
		return TokenRecord{}, false
	}
	targetHash := []byte(hashToken(rawToken))
	allowed := func(sc relayproto.TokenScope) bool {
		if len(scopes) == 0 {
			return true
		}
		for _, want := range scopes {
			if sc == want {
				return true
			}
		}
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, rec := range s.state.Tokens {
		if rec.Revoked || !allowed(rec.Scope) {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(rec.Hash), targetHash) == 1 {
			return rec, true
		}
	}
	return TokenRecord{}, false
}

func (s *Store) RevokeToken(tokenID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := make([]TokenRecord, 0, len(s.state.Tokens))
	found := false
	for _, tok := range s.state.Tokens {
		if tok.ID == tokenID {
			found = true
			continue
		}
		if !tok.Revoked {
			kept = append(kept, tok)
		}
	}
	if !found {
		return errors.New("token not found")
	}
	s.state.Tokens = kept
	return s.saveLocked()
}

func (s *Store) ListTokens() []TokenRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]TokenRecord, len(s.state.Tokens))
	copy(out, s.state.Tokens)
	return out
}

func (s *Store) Host(hostID string) (HostRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	h, ok := s.state.Hosts[hostID]
	return h, ok
}

func (s *Store) HostsForOwner(ownerID string) []HostRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]HostRecord, 0, len(s.state.Hosts))
	for _, h := range s.state.Hosts {
		if h.OwnerID == ownerID {
			out = append(out, h)
		}
	}
	return out
}

func (s *Store) DeleteHost(ownerID, hostID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.state.Hosts[hostID]
	if !ok || h.OwnerID != ownerID {
		return errors.New("host not found")
	}
	delete(s.state.Hosts, hostID)
	kept := make([]TokenRecord, 0, len(s.state.Tokens))
	for _, tok := range s.state.Tokens {
		if tok.Scope == relayproto.ScopeHost && tok.HostID == hostID {
			continue
		}
		if !tok.Revoked {
			kept = append(kept, tok)
		}
	}
	s.state.Tokens = kept
	if err := s.saveLocked(); err != nil {
		return err
	}
	delete(s.lastHostSave, hostID)
	return nil
}

func (s *Store) TouchHost(hostID, name string, kind relayproto.HostKind, caps []string) error {
	return s.TouchHostMetadata(hostID, name, kind, caps, "", "", "")
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (s *Store) TouchHostMetadata(hostID, name string, kind relayproto.HostKind, caps []string, sshUser, sshHostPin, stateDir string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.state.Hosts[hostID]
	if !ok {
		return errors.New("unknown host")
	}
	changed := false
	if trimName := strings.TrimSpace(name); trimName != "" && trimName != h.Name {
		h.Name = trimName
		changed = true
	}
	if kind != "" && kind != h.Kind {
		h.Kind = kind
		changed = true
	}
	if len(caps) > 0 && !stringSlicesEqual(caps, h.Capabilities) {
		h.Capabilities = append([]string(nil), caps...)
		changed = true
	}
	if trimUser := strings.TrimSpace(sshUser); trimUser != "" && !strings.ContainsAny(trimUser, " \t\r\n\x00") && trimUser != h.SSHUser {
		h.SSHUser = trimUser
		changed = true
	}
	if pin := strings.TrimSpace(sshHostPin); pin != "" && relayproto.ValidTLSPin(pin) && pin != h.SSHHostPin {
		h.SSHHostPin = pin
		changed = true
	}
	if sd := strings.TrimSpace(stateDir); isSafeStateDir(sd) && sd != h.StateDir {
		h.StateDir = sd
		changed = true
	}
	now := time.Now().UTC()
	prevSave := s.lastHostSave[hostID]
	needSave := changed || prevSave.IsZero() || now.Sub(prevSave) >= 30*time.Second
	h.LastSeen = now.Format(time.RFC3339)
	s.state.Hosts[hostID] = h
	if !needSave {
		return nil
	}
	if err := s.saveLocked(); err != nil {
		return err
	}
	s.lastHostSave[hostID] = now
	return nil
}

func (s *Store) AddSSHKey(ownerID, label, publicKey string) (SSHKeyRecord, error) {
	canonical, fp, err := ValidateSSHPublicKey(publicKey)
	if err != nil {
		return SSHKeyRecord{}, err
	}
	cleanLabel := strings.TrimSpace(label)
	if len(cleanLabel) > 80 {
		cleanLabel = cleanLabel[:80]
	}
	if cleanLabel == "" {
		cleanLabel = "Android device"
	}
	id, err := randomHex(8)
	if err != nil {
		return SSHKeyRecord{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Owners[ownerID]; !ok {
		return SSHKeyRecord{}, errors.New("unknown owner")
	}
	for i := range s.state.SSHKeys {
		k := &s.state.SSHKeys[i]
		if k.OwnerID == ownerID && k.Fingerprint == fp {
			k.Label = cleanLabel
			k.PublicKey = canonical
			if err := s.saveLocked(); err != nil {
				return SSHKeyRecord{}, err
			}
			return *k, nil
		}
	}
	ownerKeys := 0
	for _, k := range s.state.SSHKeys {
		if k.OwnerID == ownerID {
			ownerKeys++
		}
	}
	if ownerKeys >= 32 {
		return SSHKeyRecord{}, errors.New("maximum of 32 SSH keys per account reached")
	}
	rec := SSHKeyRecord{
		ID:          "key_" + id,
		OwnerID:     ownerID,
		Label:       cleanLabel,
		PublicKey:   canonical,
		Fingerprint: fp,
		CreatedAt:   time.Now().UTC().Format(time.RFC3339),
	}
	s.state.SSHKeys = append(s.state.SSHKeys, rec)
	if err := s.saveLocked(); err != nil {
		return SSHKeyRecord{}, err
	}
	return rec, nil
}

func (s *Store) ListSSHKeys(ownerID string) []relayproto.SSHKeySummary {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]relayproto.SSHKeySummary, 0)
	for _, k := range s.state.SSHKeys {
		if k.OwnerID == ownerID {
			out = append(out, relayproto.SSHKeySummary{
				ID:          k.ID,
				Label:       k.Label,
				PublicKey:   k.PublicKey,
				Fingerprint: k.Fingerprint,
				CreatedAt:   k.CreatedAt,
			})
		}
	}
	return out
}

func (s *Store) DeleteSSHKey(ownerID, keyID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, k := range s.state.SSHKeys {
		if k.OwnerID == ownerID && k.ID == keyID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("SSH key not found")
	}
	s.state.SSHKeys = append(s.state.SSHKeys[:idx], s.state.SSHKeys[idx+1:]...)
	return s.saveLocked()
}

func (s *Store) CreateWebSession(ownerID string, ttl time.Duration) (string, string, error) {
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	raw, err := randomHex(32)
	if err != nil {
		return "", "", err
	}
	csrf, err := randomHex(16)
	if err != nil {
		return "", "", err
	}
	now := time.Now().UTC()
	rec := WebSessionRecord{
		Hash:      hashToken(raw),
		OwnerID:   ownerID,
		CSRFToken: csrf,
		CreatedAt: now.Format(time.RFC3339),
		ExpiresAt: now.Add(ttl).Format(time.RFC3339),
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Owners[ownerID]; !ok {
		return "", "", errors.New("unknown owner")
	}
	// Prune expired web sessions on write using a fresh slice so failed saves preserve state.
	prevSessions := s.state.WebSessions
	kept := make([]WebSessionRecord, 0, len(prevSessions)+1)
	for _, sess := range prevSessions {
		if exp, err := time.Parse(time.RFC3339, sess.ExpiresAt); err == nil && exp.After(now) {
			kept = append(kept, sess)
		}
	}
	if capLimit := s.limits.MaxWebSessionsPerOwner; capLimit > 0 {
		ownerCount := 0
		for _, sess := range kept {
			if sess.OwnerID == ownerID {
				ownerCount++
			}
		}
		if ownerCount >= capLimit {
			toDrop := ownerCount - capLimit + 1
			trimmed := make([]WebSessionRecord, 0, len(kept))
			for _, sess := range kept {
				if toDrop > 0 && sess.OwnerID == ownerID {
					toDrop--
					continue
				}
				trimmed = append(trimmed, sess)
			}
			kept = trimmed
		}
	}
	s.state.WebSessions = append(kept, rec)
	if err := s.saveLocked(); err != nil {
		s.state.WebSessions = prevSessions
		return "", "", err
	}
	return raw, csrf, nil
}

func (s *Store) ValidateWebSession(raw string) (WebSessionRecord, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return WebSessionRecord{}, false
	}
	target := []byte(hashToken(raw))
	now := time.Now().UTC()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, sess := range s.state.WebSessions {
		if subtle.ConstantTimeCompare([]byte(sess.Hash), target) == 1 {
			exp, err := time.Parse(time.RFC3339, sess.ExpiresAt)
			if err != nil || !exp.After(now) {
				return WebSessionRecord{}, false
			}
			return sess, true
		}
	}
	return WebSessionRecord{}, false
}

func (s *Store) DeleteWebSession(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return
	}
	target := []byte(hashToken(raw))
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.state.WebSessions[:0]
	changed := false
	for _, sess := range s.state.WebSessions {
		if subtle.ConstantTimeCompare([]byte(sess.Hash), target) == 1 {
			changed = true
			continue
		}
		kept = append(kept, sess)
	}
	if changed {
		s.state.WebSessions = kept
		_ = s.saveLocked()
	}
}

func validPushDeviceID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, r := range id {
		if r <= 0x20 || r >= 0x7f || r == '/' || r == '?' || r == '#' {
			return false
		}
	}
	return true
}

func validFCMToken(tok string) bool {
	if len(tok) > 4096 {
		return false
	}
	for _, r := range tok {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return true
}

// UpsertPushDevice creates or updates a push device for an owner, capped at 16 devices per owner.
func (s *Store) UpsertPushDevice(rec PushDeviceRecord) (PushDeviceRecord, error) {
	rec.ID = strings.TrimSpace(rec.ID)
	rec.OwnerID = strings.TrimSpace(rec.OwnerID)
	rec.Platform = strings.ToLower(relayproto.SanitizePushField(rec.Platform, 32))
	if rec.Platform == "" {
		rec.Platform = "android"
	}
	rec.Label = relayproto.SanitizePushTitle(rec.Label)
	rec.FCMToken = strings.TrimSpace(rec.FCMToken)
	if !validPushDeviceID(rec.ID) {
		return PushDeviceRecord{}, errors.New("invalid device_id")
	}
	if !validFCMToken(rec.FCMToken) {
		return PushDeviceRecord{}, errors.New("invalid fcm_token")
	}
	nowTime := time.Now().UTC()
	now := nowTime.Format("2006-01-02T15:04:05.000000000Z")
	rec.UpdatedAt = now

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Owners[rec.OwnerID]; !ok {
		return PushDeviceRecord{}, errors.New("unknown owner")
	}

	foundIdx := -1
	for i := range s.state.PushDevices {
		d := &s.state.PushDevices[i]
		if d.OwnerID != rec.OwnerID {
			continue
		}
		if d.ID == rec.ID {
			foundIdx = i
			continue
		}
		// Deduplicate the same FCM registration token across reinstalls on the same owner.
		if rec.FCMToken != "" && d.FCMToken == rec.FCMToken {
			d.FCMToken = ""
		}
	}
	if foundIdx >= 0 {
		rec.LastPushAt = s.state.PushDevices[foundIdx].LastPushAt
		s.state.PushDevices[foundIdx] = rec
	} else {
		// Enforce at most 16 devices per owner by evicting the oldest UpdatedAt.
		ownerCount := 0
		oldestIdx := -1
		var oldestTime time.Time
		for i, d := range s.state.PushDevices {
			if d.OwnerID != rec.OwnerID {
				continue
			}
			ownerCount++
			tParsed, err := time.Parse(time.RFC3339Nano, d.UpdatedAt)
			if err != nil {
				tParsed = time.Time{}
			}
			if oldestIdx < 0 || tParsed.Before(oldestTime) {
				oldestIdx = i
				oldestTime = tParsed
			}
		}
		if ownerCount >= 16 && oldestIdx >= 0 {
			s.state.PushDevices = append(s.state.PushDevices[:oldestIdx], s.state.PushDevices[oldestIdx+1:]...)
		}
		s.state.PushDevices = append(s.state.PushDevices, rec)
	}
	if err := s.saveLocked(); err != nil {
		return PushDeviceRecord{}, err
	}
	return rec, nil
}

func (s *Store) PushDevicesForOwner(ownerID string) []PushDeviceRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []PushDeviceRecord
	for _, d := range s.state.PushDevices {
		if d.OwnerID == ownerID {
			out = append(out, d)
		}
	}
	return out
}

func (s *Store) DeletePushDevice(ownerID, deviceID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	idx := -1
	for i, d := range s.state.PushDevices {
		if d.OwnerID == ownerID && d.ID == deviceID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return false
	}
	s.state.PushDevices = append(s.state.PushDevices[:idx], s.state.PushDevices[idx+1:]...)
	_ = s.saveLocked()
	return true
}

func (s *Store) RemoveFCMToken(ownerID, fcmToken string) bool {
	if fcmToken == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for i := range s.state.PushDevices {
		if (ownerID == "" || s.state.PushDevices[i].OwnerID == ownerID) && s.state.PushDevices[i].FCMToken == fcmToken {
			s.state.PushDevices[i].FCMToken = ""
			changed = true
		}
	}
	if changed {
		_ = s.saveLocked()
	}
	return changed
}
