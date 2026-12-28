package clientconfig

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// DefaultDir returns the per-user Modex configuration folder (~/.config/modex on Linux),
// honoring MODEX_CONFIG_DIR when explicitly set.
func DefaultDir() string {
	if override := strings.TrimSpace(os.Getenv("MODEX_CONFIG_DIR")); override != "" {
		return filepath.Clean(override)
	}
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "modex")
}

// Store provides thread-safe atomic load/save/merge access to split config files.
type Store struct {
	mu  sync.Mutex
	dir string
}

var storeDirMutexes sync.Map

func dirMutex(dir string) *sync.Mutex {
	clean := strings.TrimSpace(dir)
	if clean == "" {
		return &sync.Mutex{}
	}
	clean = filepath.Clean(clean)
	if abs, err := filepath.Abs(clean); err == nil {
		clean = abs
	}
	mu, _ := storeDirMutexes.LoadOrStore(clean, &sync.Mutex{})
	return mu.(*sync.Mutex)
}

// NewStore opens a config store backed by dir. An empty dir creates an isolated
// in-memory fallback store whose Load calls return defaults and Save calls no-op.
func NewStore(dir string) *Store {
	clean := strings.TrimSpace(dir)
	if clean != "" {
		clean = filepath.Clean(clean)
	}
	return &Store{dir: clean}
}

// Dir returns the store's backing directory.
func (s *Store) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

func (s *Store) pathFor(name string) string {
	if s == nil || s.dir == "" {
		return ""
	}
	return filepath.Join(s.dir, name)
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// LoadShared reads config.json merged atop defaults.
func (s *Store) LoadShared() SharedConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadSharedLocked()
}

func (s *Store) loadSharedLocked() SharedConfig {
	return LoadSharedFile(s.pathFor(SharedFileName))
}

// SaveShared normalizes and atomically writes config.json.
func (s *Store) SaveShared(cfg SharedConfig) (SharedConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	norm := cfg.Normalize()
	if err := saveJSONAtomic(s.pathFor(SharedFileName), norm); err != nil {
		return norm, err
	}
	return norm, nil
}

func unmarshalSharedPatch(raw json.RawMessage, dst *SharedConfig) error {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	if _, hasDefaultModels := keys["default_models"]; hasDefaultModels {
		// Replace default_models wholesale instead of letting encoding/json merge into existing keys.
		dst.DefaultModels = nil
	}
	return json.Unmarshal(raw, dst)
}

// MergeSharedJSON merges a partial JSON object onto current shared settings and persists it.
func (s *Store) MergeSharedJSON(raw json.RawMessage) (SharedConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.loadSharedLocked()
	if len(raw) > 0 {
		if err := unmarshalSharedPatch(raw, &cur); err != nil {
			return cur, err
		}
	}
	norm := cur.Normalize()
	if err := saveJSONAtomic(s.pathFor(SharedFileName), norm); err != nil {
		return norm, err
	}
	return norm, nil
}

// ApplyPatchJSON atomically validates and merges optional shared and desktop JSON objects
// before writing either file, preventing partial updates when one patch is malformed.
func (s *Store) ApplyPatchJSON(sharedRaw, desktopRaw json.RawMessage) (Bundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	writeShared := false
	nextShared := s.loadSharedLocked()
	if len(sharedRaw) > 0 {
		if err := unmarshalSharedPatch(sharedRaw, &nextShared); err != nil {
			return s.loadBundleLocked(), err
		}
		nextShared = nextShared.Normalize()
		writeShared = true
	}

	writeDesktop := false
	nextDesktop := s.loadDesktopLocked()
	if len(desktopRaw) > 0 {
		if err := json.Unmarshal(desktopRaw, &nextDesktop); err != nil {
			return s.loadBundleLocked(), err
		}
		nextDesktop = nextDesktop.Normalize()
		writeDesktop = true
	}

	if writeShared {
		if err := saveJSONAtomic(s.pathFor(SharedFileName), nextShared); err != nil {
			return s.loadBundleLocked(), err
		}
	}
	if writeDesktop {
		if err := saveJSONAtomic(s.pathFor(DesktopFileName), nextDesktop); err != nil {
			return s.loadBundleLocked(), err
		}
	}
	return s.loadBundleLocked(), nil
}

// LoadTUI reads tui.json merged atop defaults.
func (s *Store) LoadTUI() TUIConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadTUILocked()
}

func (s *Store) loadTUILocked() TUIConfig {
	return LoadTUIFile(s.pathFor(TUIFileName))
}

// SaveTUI normalizes and atomically writes tui.json.
func (s *Store) SaveTUI(cfg TUIConfig) (TUIConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	norm := cfg.Normalize()
	if err := saveJSONAtomic(s.pathFor(TUIFileName), norm); err != nil {
		return norm, err
	}
	return norm, nil
}

// LoadDesktop reads desktop.json merged atop defaults.
func (s *Store) LoadDesktop() DesktopConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadDesktopLocked()
}

func (s *Store) loadDesktopLocked() DesktopConfig {
	return LoadDesktopFile(s.pathFor(DesktopFileName))
}

// SaveDesktop normalizes and atomically writes desktop.json.
func (s *Store) SaveDesktop(cfg DesktopConfig) (DesktopConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	norm := cfg.Normalize()
	if err := saveJSONAtomic(s.pathFor(DesktopFileName), norm); err != nil {
		return norm, err
	}
	return norm, nil
}

// MergeDesktopJSON merges a partial JSON object onto current desktop settings and persists it.
func (s *Store) MergeDesktopJSON(raw json.RawMessage) (DesktopConfig, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur := s.loadDesktopLocked()
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &cur); err != nil {
			return cur, err
		}
	}
	norm := cur.Normalize()
	if err := saveJSONAtomic(s.pathFor(DesktopFileName), norm); err != nil {
		return norm, err
	}
	return norm, nil
}

// LoadBundle returns all three config files plus presence flags atomically under the store lock.
func (s *Store) LoadBundle() Bundle {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadBundleLocked()
}

func (s *Store) loadBundleLocked() Bundle {
	sharedPath := s.pathFor(SharedFileName)
	desktopPath := s.pathFor(DesktopFileName)
	tuiPath := s.pathFor(TUIFileName)
	return Bundle{
		ConfigDir:     s.Dir(),
		SharedExists:  fileExists(sharedPath),
		DesktopExists: fileExists(desktopPath),
		TUIExists:     fileExists(tuiPath),
		Shared:        s.loadSharedLocked(),
		Desktop:       s.loadDesktopLocked(),
		TUI:           s.loadTUILocked(),
	}
}

// Reset resets "shared", "desktop", "tui", or "all" scopes back to defaults on disk.
func (s *Store) Reset(scope string) (Bundle, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	norm := strings.ToLower(strings.TrimSpace(scope))
	if norm == "" {
		norm = "all"
	}
	if norm == "shared" || norm == "all" {
		if err := saveJSONAtomic(s.pathFor(SharedFileName), DefaultSharedConfig()); err != nil {
			return s.loadBundleLocked(), err
		}
	}
	if norm == "desktop" || norm == "all" {
		if err := saveJSONAtomic(s.pathFor(DesktopFileName), DefaultDesktopConfig()); err != nil {
			return s.loadBundleLocked(), err
		}
	}
	if norm == "tui" || norm == "all" {
		if err := saveJSONAtomic(s.pathFor(TUIFileName), DefaultTUIConfig()); err != nil {
			return s.loadBundleLocked(), err
		}
	}
	return s.loadBundleLocked(), nil
}

// LoadSharedFile reads a SharedConfig JSON file onto defaults.
func LoadSharedFile(path string) SharedConfig {
	cfg := DefaultSharedConfig()
	clean := strings.TrimSpace(path)
	if clean == "" {
		return cfg
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultSharedConfig()
	}
	return cfg.Normalize()
}

// LoadTUIFile reads a TUIConfig JSON file onto defaults (preserving legacy partial files).
func LoadTUIFile(path string) TUIConfig {
	cfg := DefaultTUIConfig()
	clean := strings.TrimSpace(path)
	if clean == "" {
		return cfg
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultTUIConfig()
	}
	return cfg.Normalize()
}

// SaveTUIFile normalizes and atomically writes a TUIConfig JSON file at path.
func SaveTUIFile(path string, cfg TUIConfig) error {
	return saveJSONAtomic(path, cfg.Normalize())
}

// LoadDesktopFile reads a DesktopConfig JSON file onto defaults.
// For existing valid JSON objects that omit enhanced_effects, onboarding_completed,
// or backdrop_intensity (or set them to null), they default to true, true, and "vivid"
// so upgrades preserve effects, skip onboarding, and keep the vivid backdrop.
func LoadDesktopFile(path string) DesktopConfig {
	cfg := DefaultDesktopConfig()
	clean := strings.TrimSpace(path)
	if clean == "" {
		return cfg
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return cfg
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return DefaultDesktopConfig()
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return DefaultDesktopConfig()
	}
	var presence struct {
		EnhancedEffects     *bool   `json:"enhanced_effects"`
		OnboardingCompleted *bool   `json:"onboarding_completed"`
		BackdropIntensity   *string `json:"backdrop_intensity"`
	}
	if err := json.Unmarshal(raw, &presence); err != nil {
		return DefaultDesktopConfig()
	}
	if presence.EnhancedEffects == nil {
		cfg.EnhancedEffects = true
	}
	if presence.OnboardingCompleted == nil {
		cfg.OnboardingCompleted = true
	}
	if presence.BackdropIntensity == nil {
		cfg.BackdropIntensity = "vivid"
	}
	return cfg.Normalize()
}

func saveJSONAtomic(path string, val any) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil
	}
	dir := filepath.Dir(clean)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(val, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, filepath.Base(clean)+".tmp-*")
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
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, clean); err != nil {
		return err
	}
	cleanup = false
	return nil
}
