package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// TUIConfig holds persistent local Modex TUI visual preferences stored at ~/.config/modex/tui.json.
type TUIConfig struct {
	ShowHomeRecent bool `json:"show_home_recent"`
}

// DefaultConfigPath returns the per-user Modex TUI config file path (~/.config/modex/tui.json on Linux).
func DefaultConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, "modex", "tui.json")
}

func loadTUIConfig(path string) TUIConfig {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return TUIConfig{}
	}
	raw, err := os.ReadFile(clean)
	if err != nil {
		return TUIConfig{}
	}
	var cfg TUIConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return TUIConfig{}
	}
	return cfg
}

func saveTUIConfig(path string, cfg TUIConfig) error {
	clean := strings.TrimSpace(path)
	if clean == "" {
		return nil
	}
	dir := filepath.Dir(clean)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')

	tmp, err := os.CreateTemp(dir, "tui.json.tmp-*")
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
