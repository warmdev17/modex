//go:build !linux && !windows

package preview

import "context"

// DiscoverLoopback returns nil on hosts without native socket-owner discovery;
// manually registered preview targets remain supported across all operating systems.
func DiscoverLoopback(_ context.Context, _ string, _ map[int]bool) []Target {
	return nil
}
