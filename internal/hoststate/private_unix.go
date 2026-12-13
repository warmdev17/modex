//go:build !windows

package hoststate

import (
	"errors"
	"os"
	"syscall"
)

func Validate(path string, directory bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return errors.New("private supervisor state does not exist")
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSymlink != 0 || info.IsDir() != directory || (!directory && !info.Mode().IsRegular()) || info.Mode().Perm()&0077 != 0 || !ok || owner.Uid != uint32(os.Geteuid()) {
		return errors.New("supervisor state must be owned by current user, private (0700 directory/0600 file), and not a symlink")
	}
	return nil
}

func ValidatePrivateDir(dir, label string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() || info.Mode().Perm()&0077 != 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return errors.New(label + " must be private (0700), owned by current user, and not a symlink")
	}
	return nil
}

func OpenPrivateFile(path, label string) (*os.File, error) {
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
		return nil, errors.New(label + " must be a private (0600) regular file owned by current user")
	}
	return f, nil
}
