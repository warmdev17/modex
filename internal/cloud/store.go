package cloud

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/relayproto"
)

type OwnerRecord struct {
	ID        string              `json:"id"`
	Plan      relayproto.PlanTier `json:"plan"`
	CreatedAt string              `json:"created_at"`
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
	CreatedAt    string              `json:"created_at"`
	LastSeen     string              `json:"last_seen,omitempty"`
}

type storeState struct {
	Owners map[string]OwnerRecord `json:"owners"`
	Tokens []TokenRecord          `json:"tokens"`
	Hosts  map[string]HostRecord  `json:"hosts"`
}

type Store struct {
	mu    sync.RWMutex
	path  string
	state storeState
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "state.json")
	s := &Store{
		path: path,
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

func (s *Store) EnsureOwner(ownerID string, plan relayproto.PlanTier) error {
	if strings.TrimSpace(ownerID) == "" {
		return errors.New("owner_id is required")
	}
	if plan == "" {
		plan = relayproto.PlanBasic
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cur, ok := s.state.Owners[ownerID]; ok {
		if cur.Plan != plan {
			cur.Plan = plan
			s.state.Owners[ownerID] = cur
			return s.saveLocked()
		}
		return nil
	}
	s.state.Owners[ownerID] = OwnerRecord{
		ID:        ownerID,
		Plan:      plan,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	return s.saveLocked()
}

func (s *Store) Owner(ownerID string) (OwnerRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	o, ok := s.state.Owners[ownerID]
	return o, ok
}

func (s *Store) RegisterHost(ownerID, hostID, name string, kind relayproto.HostKind) (HostRecord, error) {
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.state.Owners[ownerID]; !ok {
		return HostRecord{}, errors.New("unknown owner")
	}
	rec := HostRecord{
		ID:        hostID,
		OwnerID:   ownerID,
		Name:      name,
		Kind:      kind,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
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
		Label:     label,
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
	s.state.Tokens = append(s.state.Tokens, rec)
	if err := s.saveLocked(); err != nil {
		return "", TokenRecord{}, err
	}
	return rawToken, rec, nil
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
	for i := range s.state.Tokens {
		if s.state.Tokens[i].ID == tokenID {
			s.state.Tokens[i].Revoked = true
			return s.saveLocked()
		}
	}
	return errors.New("token not found")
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

func (s *Store) TouchHost(hostID, name string, kind relayproto.HostKind, caps []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	h, ok := s.state.Hosts[hostID]
	if !ok {
		return errors.New("unknown host")
	}
	if strings.TrimSpace(name) != "" {
		h.Name = strings.TrimSpace(name)
	}
	if kind != "" {
		h.Kind = kind
	}
	if len(caps) > 0 {
		h.Capabilities = append([]string(nil), caps...)
	}
	h.LastSeen = time.Now().UTC().Format(time.RFC3339)
	s.state.Hosts[hostID] = h
	return s.saveLocked()
}
