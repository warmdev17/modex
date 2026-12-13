//go:build windows

package hoststate

import (
	"errors"
	"os"
)

func ValidatePrivateDir(dir, label string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New(label + " must be a non-symlink directory")
	}
	return nil
}

func OpenPrivateFile(path, label string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New(label + " must be a regular non-symlink file")
	}
	return os.Open(path)
}
