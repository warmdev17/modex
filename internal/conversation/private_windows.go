//go:build windows

package conversation

import (
	"errors"
	"os"
)

func validatePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("conversation state directory must be a non-symlink directory")
	}
	return nil
}

func openPrivateFile(path string) (*os.File, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("conversation state file must be a regular non-symlink file")
	}
	return os.Open(path)
}
