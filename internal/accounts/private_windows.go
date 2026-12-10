//go:build windows

package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

func validatePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("accounts directory must be a non-symlink directory")
	}
	return nil
}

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
	return validatePrivateDir(clean)
}

func openPrivateFile(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("accounts state file must be a regular non-symlink file")
	}
	return os.Open(path)
}

func claudeLoginCommand(dir string) string {
	escaped := strings.NewReplacer(`"`, "", "%", "%%").Replace(dir)
	return `set "CLAUDE_CONFIG_DIR=` + escaped + `" && claude auth login`
}
