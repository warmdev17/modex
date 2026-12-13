package accounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	DefaultAccountID    = "default"
	accountsDirName     = "accounts"
	accountsFileName    = "accounts.json"
	maxAccountsFileSize = 1 << 20
	maxLabelLen         = 48
)

// ProfileRecord stores non-secret host profile metadata for an agent runtime.
// OAuth tokens and API keys remain exclusively inside the provider's own directory.
type ProfileRecord struct {
	ID        string `json:"id"`
	Label     string `json:"label"`
	CreatedAt int64  `json:"created_at"`
}

type persistedState struct {
	Version  int                        `json:"version"`
	Profiles map[string][]ProfileRecord `json:"profiles,omitempty"`
	Active   map[string]string          `json:"active,omitempty"`
}

// Store persists host-local agent profile metadata under <stateDir>/accounts.
type Store struct {
	mu      sync.Mutex
	rootDir string
	path    string
	state   persistedState
}

// SupportsIsolatedProfiles reports whether a runtime isolates multiple accounts
// via separate host-side configuration/home directories managed by Store.
func SupportsIsolatedProfiles(runtime string) bool {
	return runtime == "codex" || runtime == "claude"
}

// ValidProfileID validates custom profile identifiers (excluding "default").
func ValidProfileID(id string) bool {
	if id == "" || id == DefaultAccountID || len(id) > 32 {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// SlugifyProfileLabel converts a human display label into a safe identifier prefix.
func SlugifyProfileLabel(label string) string {
	var b strings.Builder
	lastDash := true
	for _, r := range strings.ToLower(strings.TrimSpace(label)) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		if isAlnum {
			b.WriteRune(r)
			lastDash = false
		} else if !lastDash && b.Len() < 24 {
			b.WriteByte('-')
			lastDash = true
		}
		if b.Len() >= 24 {
			break
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" || out == DefaultAccountID {
		return "profile"
	}
	return out
}

// Open initializes or loads <stateDir>/accounts/accounts.json with private permissions.
func Open(stateDir string) (*Store, error) {
	if strings.TrimSpace(stateDir) == "" {
		return nil, errors.New("state directory is required")
	}
	if err := hoststate.ValidatePrivateDir(stateDir, "accounts directory"); err != nil {
		return nil, err
	}
	root := filepath.Join(stateDir, accountsDirName)
	if err := ensurePrivateDir(root); err != nil {
		return nil, err
	}
	s := &Store{
		rootDir: root,
		path:    filepath.Join(root, accountsFileName),
		state: persistedState{
			Version:  1,
			Profiles: map[string][]ProfileRecord{},
			Active:   map[string]string{},
		},
	}
	if err := s.loadLocked(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) loadLocked() error {
	f, err := hoststate.OpenPrivateFile(s.path, "accounts state file")
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxAccountsFileSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxAccountsFileSize {
		return errors.New("accounts metadata file exceeds maximum size")
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return nil
	}
	var parsed persistedState
	if err := json.Unmarshal(data, &parsed); err != nil {
		return fmt.Errorf("invalid accounts metadata: %w", err)
	}
	if parsed.Profiles == nil {
		parsed.Profiles = map[string][]ProfileRecord{}
	}
	if parsed.Active == nil {
		parsed.Active = map[string]string{}
	}
	// Sanitize loaded records cleanly against tampering or traversal.
	cleaned := persistedState{
		Version:  1,
		Profiles: map[string][]ProfileRecord{},
		Active:   map[string]string{},
	}
	for rt, list := range parsed.Profiles {
		if !SupportsIsolatedProfiles(rt) {
			continue
		}
		seen := map[string]bool{}
		for _, rec := range list {
			if !ValidProfileID(rec.ID) || seen[rec.ID] {
				continue
			}
			seen[rec.ID] = true
			label := sanitizeLabel(rec.Label)
			if label == "" {
				label = rec.ID
			}
			cleaned.Profiles[rt] = append(cleaned.Profiles[rt], ProfileRecord{
				ID:        rec.ID,
				Label:     label,
				CreatedAt: rec.CreatedAt,
			})
		}
	}
	for rt, activeID := range parsed.Active {
		if rt == "opencode" {
			if validOpenCodeID(activeID) {
				cleaned.Active[rt] = activeID
			}
			continue
		}
		if SupportsIsolatedProfiles(rt) {
			if activeID == "" || activeID == DefaultAccountID {
				cleaned.Active[rt] = DefaultAccountID
			} else if containsProfile(cleaned.Profiles[rt], activeID) {
				cleaned.Active[rt] = activeID
			}
		}
	}
	s.state = cleaned
	return nil
}

func (s *Store) saveLocked() error {
	s.state.Version = 1
	data, err := json.MarshalIndent(s.state, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(s.rootDir, "accounts.json.tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, s.path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// RootDir returns the host path containing private isolated account directories.
func (s *Store) RootDir() string {
	return s.rootDir
}

// ActiveAccountID returns the active profile identifier for runtime ("default" when unset).
func (s *Store) ActiveAccountID(runtime string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := s.state.Active[runtime]
	if runtime == "opencode" {
		return id
	}
	if id == "" || id == DefaultAccountID {
		return DefaultAccountID
	}
	if containsProfile(s.state.Profiles[runtime], id) {
		return id
	}
	return DefaultAccountID
}

// ListProfiles returns a copy of stored custom profiles for a runtime.
func (s *Store) ListProfiles(runtime string) []ProfileRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := s.state.Profiles[runtime]
	out := make([]ProfileRecord, len(src))
	copy(out, src)
	return out
}

// ActiveProfileDir returns the host profile directory for the runtime's current
// active account, or "" when using the host default environment.
func (s *Store) ActiveProfileDir(runtime string) (string, error) {
	id := s.ActiveAccountID(runtime)
	return s.ProfileDir(runtime, id)
}

// ProfileDir resolves and validates the isolated profile directory for accountID,
// returning "" for "default".
func (s *Store) ProfileDir(runtime, accountID string) (string, error) {
	if accountID == "" || accountID == DefaultAccountID {
		return "", nil
	}
	if !SupportsIsolatedProfiles(runtime) {
		return "", fmt.Errorf("runtime %q does not use directory-isolated accounts", runtime)
	}
	if !ValidProfileID(accountID) {
		return "", errors.New("invalid account profile identifier")
	}
	s.mu.Lock()
	exists := containsProfile(s.state.Profiles[runtime], accountID)
	s.mu.Unlock()
	if !exists {
		return "", errors.New("account profile not found")
	}
	dir := filepath.Join(s.rootDir, runtime, accountID)
	if err := hoststate.ValidatePrivateDir(dir, "accounts directory"); err != nil {
		return "", err
	}
	return dir, nil
}

// CreateProfile creates a new 0700 isolated account directory and saves metadata.
func (s *Store) CreateProfile(runtime, label string) (ProfileRecord, error) {
	if !SupportsIsolatedProfiles(runtime) {
		return ProfileRecord{}, fmt.Errorf("account profiles are unsupported for %q", runtime)
	}
	cleanLabel := sanitizeLabel(label)
	if cleanLabel == "" {
		return ProfileRecord{}, errors.New("enter an account label")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := hoststate.ValidatePrivateDir(s.rootDir, "accounts directory"); err != nil {
		return ProfileRecord{}, err
	}
	rtDir := filepath.Join(s.rootDir, runtime)
	if err := ensurePrivateDir(rtDir); err != nil {
		return ProfileRecord{}, err
	}

	base := SlugifyProfileLabel(cleanLabel)
	candidate := base
	for suffix := 2; containsProfile(s.state.Profiles[runtime], candidate); suffix++ {
		if suffix > 1000 {
			return ProfileRecord{}, errors.New("too many profiles with similar name")
		}
		candidate = fmt.Sprintf("%s-%d", base, suffix)
	}
	if !ValidProfileID(candidate) {
		return ProfileRecord{}, errors.New("invalid profile identifier")
	}

	profileDir := filepath.Join(rtDir, candidate)
	if err := os.Mkdir(profileDir, 0700); err != nil {
		return ProfileRecord{}, err
	}
	if err := hoststate.ValidatePrivateDir(profileDir, "accounts directory"); err != nil {
		_ = os.Remove(profileDir)
		return ProfileRecord{}, err
	}

	rec := ProfileRecord{
		ID:        candidate,
		Label:     cleanLabel,
		CreatedAt: time.Now().Unix(),
	}
	s.state.Profiles[runtime] = append(s.state.Profiles[runtime], rec)
	if err := s.saveLocked(); err != nil {
		s.state.Profiles[runtime] = s.state.Profiles[runtime][:len(s.state.Profiles[runtime])-1]
		_ = os.Remove(profileDir)
		return ProfileRecord{}, err
	}
	return rec, nil
}

// SetActive updates the persisted active account ID after validating it exists.
func (s *Store) SetActive(runtime, accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if runtime == "opencode" {
		if !validOpenCodeID(accountID) {
			return errors.New("invalid OpenCode account identifier")
		}
		s.state.Active[runtime] = accountID
		return s.saveLocked()
	}
	if !SupportsIsolatedProfiles(runtime) {
		return fmt.Errorf("switching accounts is unsupported for %q", runtime)
	}
	if accountID == "" || accountID == DefaultAccountID {
		s.state.Active[runtime] = DefaultAccountID
		return s.saveLocked()
	}
	if !ValidProfileID(accountID) || !containsProfile(s.state.Profiles[runtime], accountID) {
		return errors.New("account profile not found")
	}
	dir := filepath.Join(s.rootDir, runtime, accountID)
	if err := hoststate.ValidatePrivateDir(dir, "accounts directory"); err != nil {
		return err
	}
	s.state.Active[runtime] = accountID
	return s.saveLocked()
}

// DeleteProfile deletes a non-default, non-active custom profile and its directory.
func (s *Store) DeleteProfile(runtime, accountID string) error {
	if !SupportsIsolatedProfiles(runtime) {
		return fmt.Errorf("account profiles are unsupported for %q", runtime)
	}
	if accountID == "" || accountID == DefaultAccountID {
		return errors.New("cannot delete default host account")
	}
	if !ValidProfileID(accountID) {
		return errors.New("invalid account profile identifier")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	active := s.state.Active[runtime]
	if active == "" {
		active = DefaultAccountID
	}
	if active == accountID {
		return errors.New("cannot delete active account; switch to another account first")
	}
	list := s.state.Profiles[runtime]
	idx := -1
	for i, rec := range list {
		if rec.ID == accountID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return errors.New("account profile not found")
	}

	rtDir := filepath.Join(s.rootDir, runtime)
	profileDir := filepath.Join(rtDir, accountID)
	rel, err := filepath.Rel(rtDir, profileDir)
	if err != nil || rel != accountID {
		return errors.New("unsafe profile directory path")
	}
	if _, lerr := os.Lstat(profileDir); lerr == nil {
		if verr := hoststate.ValidatePrivateDir(profileDir, "accounts directory"); verr != nil {
			return verr
		}
		if rerr := os.RemoveAll(profileDir); rerr != nil {
			return rerr
		}
	} else if !os.IsNotExist(lerr) {
		return lerr
	}

	next := make([]ProfileRecord, 0, len(list)-1)
	next = append(next, list[:idx]...)
	next = append(next, list[idx+1:]...)
	s.state.Profiles[runtime] = next
	return s.saveLocked()
}

func containsProfile(list []ProfileRecord, id string) bool {
	for _, rec := range list {
		if rec.ID == id {
			return true
		}
	}
	return false
}

func sanitizeLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(s) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= maxLabelLen {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func validOpenCodeID(id string) bool {
	if id == "" || len(id) > 128 || id[0] == '-' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c <= 0x20 || c == 0x7f || c == '/' || c == '\\' {
			return false
		}
	}
	return true
}
