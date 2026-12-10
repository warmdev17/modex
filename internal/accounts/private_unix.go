//go:build !windows

package accounts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func validatePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm()&0077 != 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("accounts directory must be private (0700), owned by current user, and not a symlink")
	}
	return nil
}

func ensurePrivateDir(dir string) error {
	clean := filepath.Clean(dir)
	if info, err := os.Lstat(clean); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return errors.New("accounts directory cannot be a symlink or regular file")
		}
		return validatePrivateDir(clean)
	}
	parent := filepath.Dir(clean)
	if parent != clean {
		if err := validatePrivateDir(parent); err != nil {
			return err
		}
	}
	if err := os.Mkdir(clean, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	return validatePrivateDir(clean)
}

func openPrivateFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		f.Close()
		return nil, errors.New("accounts state file must be a private (0600) regular file owned by current user")
	}
	return f, nil
}

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func claudeLoginCommand(dir string) string {
	return "CLAUDE_CONFIG_DIR=" + shellQuoteSingle(dir) + " claude auth login"
}
