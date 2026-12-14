//go:build !windows

package hoststate

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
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

// ValidateExternalPrivateDir matches ValidatePrivateDir on POSIX hosts.
func ValidateExternalPrivateDir(dir, label string) error {
	return ValidatePrivateDir(dir, label)
}

// OpenExternalPrivateFile matches OpenPrivateFile on POSIX hosts.
func OpenExternalPrivateFile(path, label string) (*os.File, error) {
	return OpenPrivateFile(path, label)
}

// OpenRegularNoFollow opens an existing regular file without following symlinks.
func OpenRegularNoFollow(path string) (*os.File, error) {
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
	if !info.Mode().IsRegular() {
		f.Close()
		return nil, os.ErrPermission
	}
	return f, nil
}

// EnsurePrivateDir creates dir with 0700 permissions if absent and validates ownership and privacy.
func EnsurePrivateDir(dir string) error {
	if _, err := os.Lstat(dir); os.IsNotExist(err) {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	return ValidatePrivateDir(dir, "private state directory")
}

// HardenNewPrivateDir enforces 0700 on a newly created directory (e.g. os.MkdirTemp) and validates it.
func HardenNewPrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("private state directory must be a non-symlink directory")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		return err
	}
	return ValidatePrivateDir(dir, "private state directory")
}

// EnsurePrivateFile validates an existing non-symlink private regular file.
func EnsurePrivateFile(path string) error {
	f, err := OpenPrivateFile(path, "private state file")
	if err != nil {
		return err
	}
	return f.Close()
}

func randomTempSuffix() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// WritePrivateFileAtomic writes data via a temporary 0600 file and renames it into path.
func WritePrivateFileAtomic(path string, data []byte) error {
	parent := filepath.Dir(path)
	if _, err := os.Lstat(parent); os.IsNotExist(err) {
		if err := EnsurePrivateDir(parent); err != nil {
			return err
		}
	}
	tmp := filepath.Join(parent, "."+filepath.Base(path)+".tmp-"+randomTempSuffix())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(tmp)
		return writeErr
	}
	if syncErr != nil {
		_ = os.Remove(tmp)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// WritePrivateFileIfAbsent writes data atomically with 0600 permissions only if path does not exist.
func WritePrivateFileIfAbsent(path string, data []byte) error {
	if _, err := os.Lstat(path); err == nil || !os.IsNotExist(err) {
		return os.ErrExist
	}
	parent := filepath.Dir(path)
	tmp := filepath.Join(parent, "."+filepath.Base(path)+".tmp-"+randomTempSuffix())
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if writeErr != nil {
		_ = os.Remove(tmp)
		return writeErr
	}
	if syncErr != nil {
		_ = os.Remove(tmp)
		return syncErr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return closeErr
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// ValidateUnixSocket verifies path is an owned non-symlink private Unix domain socket.
func ValidateUnixSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode()&os.ModeSymlink != 0 || info.Mode()&os.ModeSocket == 0 || info.Mode().Perm()&0077 != 0 || !ok || stat.Uid != uint32(os.Geteuid()) {
		return errors.New("native socket must be private (0600), owned by current user, and not a symlink")
	}
	return nil
}
