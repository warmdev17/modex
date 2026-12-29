//go:build windows

package computeruse

import (
	"context"
	"errors"
)

// StartIPC is a no-op stub on Windows until the M3 Windows backend lands.
func (m *Manager) StartIPC() (string, error) {
	return "", nil
}

type UnixIPCClient struct {
	sockPath string
}

func NewIPCClient(sockPath string) *UnixIPCClient {
	return &UnixIPCClient{sockPath: sockPath}
}

func (c *UnixIPCClient) Call(_ context.Context, _ string, _ any, _ any) error {
	return errors.New("computeruse IPC is not implemented on Windows yet")
}
