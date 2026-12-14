//go:build !windows

package relayclient

import "github.com/warmdev/modex/internal/relayproto"

func syncWindowsAdminAuthorizedKeys([]relayproto.SSHKeySummary) []string {
	return nil
}
