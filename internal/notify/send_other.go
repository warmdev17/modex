//go:build !linux && !darwin && !windows

package notify

import "context"

func detectOSBackend() Capabilities {
	return Capabilities{}
}

func sendOSNotification(_ context.Context, _ Request) error {
	return ErrUnsupported
}
