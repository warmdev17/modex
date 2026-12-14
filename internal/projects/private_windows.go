//go:build windows

package projects

import (
	"errors"
	"os"

	"github.com/warmdev/modex/internal/hoststate"
)

func ensurePrivateDir(dir string) error {
	return hoststate.EnsurePrivateDir(dir)
}

func isPermissionErr(err error) bool {
	return errors.Is(err, os.ErrPermission)
}
