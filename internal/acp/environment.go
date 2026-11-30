package acp

import (
	"os"
	"path/filepath"
	"strings"
)

// Environment reuses the native login; legacy file profiles retain their SSH path.
func Environment(env []string) []string {
	var home, storage string
	explicit := false
	for _, pair := range env {
		if value, ok := strings.CutPrefix(pair, "HOME="); ok {
			home = value
		}
		if value, ok := strings.CutPrefix(pair, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE="); ok {
			storage = value
			explicit = true
		}
	}
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if !explicit && home != "" {
		if info, err := os.Stat(filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token")); err == nil && info.Mode().IsRegular() {
			storage = "1"
		}
	}
	result := make([]string, 0, len(env)+1)
	for _, pair := range env {
		// AGY treats SSH as file-only auth even when FORCE_FILE_TOKEN_STORAGE=0.
		if storage != "1" && strings.HasPrefix(pair, "SSH_CONNECTION=") {
			continue
		}
		result = append(result, pair)
	}
	if !explicit && storage == "1" {
		result = append(result, "AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1")
	}
	return result
}
