package hoststate

import (
	"os"
	"strings"
)

// EnsureDirIfMissing creates dir with private permissions only when it does not exist.
func EnsureDirIfMissing(dir string) error {
	_, err := os.Lstat(dir)
	if os.IsNotExist(err) {
		return EnsurePrivateDir(dir)
	}
	return err
}

// IsSafeWindowsAbs reports whether path is a clean local Windows drive path
// (for example C:\Users\alice\state or C:/Users/alice/state), rejecting UNC
// shares, device paths, relative paths, and control characters.
func IsSafeWindowsAbs(path string) bool {
	if len(path) < 3 {
		return false
	}
	if strings.IndexFunc(path, func(r rune) bool { return r < 32 || r == 127 }) >= 0 {
		return false
	}
	if strings.HasPrefix(path, `\\`) || strings.HasPrefix(path, `//`) {
		return false
	}
	drive := path[0]
	if !((drive >= 'A' && drive <= 'Z') || (drive >= 'a' && drive <= 'z')) {
		return false
	}
	return path[1] == ':' && (path[2] == '\\' || path[2] == '/')
}
