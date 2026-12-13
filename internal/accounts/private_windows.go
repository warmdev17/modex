//go:build windows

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
		return nil
	}
	if err := os.Mkdir(clean, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return hoststate.ValidatePrivateDir(clean, "accounts directory")
}

func claudeLoginCommand(dir string) string {
	escaped := strings.NewReplacer(`"`, "", "%", "%%").Replace(dir)
	return `set "CLAUDE_CONFIG_DIR=` + escaped + `" && claude auth login`
}
