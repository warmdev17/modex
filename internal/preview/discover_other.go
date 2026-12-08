//go:build !linux

package preview

import "context"

// DiscoverLoopback returns nil on non-Linux hosts; manually registered preview targets
// remain supported across all operating systems.
func DiscoverLoopback(_ context.Context, _ string, _ map[int]bool) []Target {
	return nil
}
