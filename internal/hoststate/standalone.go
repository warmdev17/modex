package hoststate

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// StandaloneDir returns Modex's agent-neutral directory for standalone
// (projectless) chats: ~/Documents/Modex.
func StandaloneDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("home directory unavailable")
	}
	return filepath.Join(home, "Documents", "Modex"), nil
}

// LegacyStandaloneDir returns the pre-v0.1.0-dev.61 standalone chat directory
// (~/Documents/Codex) so historical standalone threads stay recognized.
func LegacyStandaloneDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return "", errors.New("home directory unavailable")
	}
	return filepath.Join(home, "Documents", "Codex"), nil
}

// CanonicalPath normalizes a non-empty filesystem path into a cleaned absolute
// path, resolving symlinks when the path (or its nearest existing ancestor) exists.
func CanonicalPath(path string) (string, error) {
	path = strings.TrimSpace(path)
	if path == "" || strings.ContainsAny(path, "\r\n\x00") {
		return "", errors.New("invalid path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return filepath.Clean(resolved), nil
	}
	// Resolve symlinks on the nearest existing ancestor when the leaf does not exist yet
	// (for example ~/Documents/Modex before first creation on systems with symlinked /var or /home).
	cur := abs
	var tail []string
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := make([]string, 0, len(tail)+1)
			parts = append(parts, resolved)
			for i := len(tail) - 1; i >= 0; i-- {
				parts = append(parts, tail[i])
			}
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

// IsStandaloneWorkspace reports whether path refers to Modex's standalone
// scratch folder (~/Documents/Modex) or legacy ~/Documents/Codex.
func IsStandaloneWorkspace(path string) bool {
	target, err := CanonicalPath(path)
	if err != nil {
		return false
	}
	for _, fn := range []func() (string, error){StandaloneDir, LegacyStandaloneDir} {
		dir, err := fn()
		if err != nil {
			continue
		}
		canon, err := CanonicalPath(dir)
		if err == nil && target == canon {
			return true
		}
	}
	return false
}
