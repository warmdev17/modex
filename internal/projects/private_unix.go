//go:build !windows

package projects

import (
	"errors"
	"os"
	"syscall"

	"github.com/warmdev/modex/internal/hoststate"
)

func ensurePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	return hoststate.ValidatePrivateDir(dir, "project state directory")
}

func isPermissionErr(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EACCES) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EROFS)
}
