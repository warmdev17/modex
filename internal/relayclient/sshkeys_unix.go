//go:build !windows

package relayclient

import "github.com/warmdev/modex/internal/relayproto"

func syncWindowsAdminAuthorizedKeys([]relayproto.SSHKeySummary) []string {
	return nil
}

// AppendWindowsAdminAuthorizedKey appends or updates a single paired key in
// Windows OpenSSH's administrators_authorized_keys file when required; on non-Windows it is a no-op.
func AppendWindowsAdminAuthorizedKey(string, string) []string {
	return nil
}
