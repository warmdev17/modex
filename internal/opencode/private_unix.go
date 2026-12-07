//go:build !windows

package opencode

import (
	"errors"
	"os"
	"syscall"

	"github.com/warmdev/modex/internal/hoststate"
)

func validatePrivateDirectory(path string) error { return hoststate.Validate(path, true) }

func validateProcessDirectory(path string, _ bool) error { return validatePrivateDirectory(path) }

func validatePrivateFile(path string) error { return hoststate.Validate(path, false) }

// openPrivateFile opens a private regular file without following symlinks or
// blocking on FIFOs, then verifies regular type, 0600 permissions, and UID on
// the opened file descriptor to prevent Lstat-to-Open TOCTOU races.
func openPrivateFile(path string) (*os.File, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) {
			return nil, os.ErrNotExist
		}
		return nil, errors.New("cannot open private file")
	}
	f := os.NewFile(uintptr(fd), path)
	if f == nil {
		_ = syscall.Close(fd)
		return nil, errors.New("cannot open private file")
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		_ = f.Close()
		return nil, errors.New("invalid private file")
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != uint32(os.Getuid()) {
		_ = f.Close()
		return nil, errors.New("invalid private file")
	}
	return f, nil
}

// processAlive reports whether pid refers to an existing local process owned by
// the current user (matching openPrivateFile's same-UID requirement). ESRCH or
// EPERM (recycled by another user) indicates a stale service.json.
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	return syscall.Kill(pid, 0) == nil
}
