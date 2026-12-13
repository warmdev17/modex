//go:build !windows

package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/hoststate"
)

func ensurePrivateDir(dir string) error {
	clean := filepath.Clean(dir)
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("accounts directory cannot be a symlink or regular file")
		}
		return hoststate.ValidatePrivateDir(clean, "accounts directory")
	}
	parent := filepath.Dir(clean)
	if parent != clean {
		if err := hoststate.ValidatePrivateDir(parent, "accounts directory"); err != nil {
			return err
		}
	}
	if err := os.Mkdir(clean, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return hoststate.ValidatePrivateDir(clean, "accounts directory")
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func claudeLoginCommand(dir string) string {
	return "CLAUDE_CONFIG_DIR=" + shellQuoteSingle(dir) + " claude auth login"
}
