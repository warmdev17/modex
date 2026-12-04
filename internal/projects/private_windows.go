//go:build windows

package projects

import (
	"errors"
	"os"
)

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("project state directory must be a non-symlink directory")
	}
	return nil
}

func openPrivateFile(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("project state file must be a regular non-symlink file")
	}
	return os.Open(path)
}

func isPermissionErr(err error) bool {
	return errors.Is(err, os.ErrPermission)
}
