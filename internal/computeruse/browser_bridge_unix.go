//go:build !windows

package computeruse

import (
	"errors"
	"net"
	"os"
	"sync"
)

// StartBrowserBridge binds a mode-0600 Unix domain socket at <stateDir>/browser-bridge.sock
// for Chrome Native Messaging bridge connections (modex __browser-bridge).
func (m *Manager) StartBrowserBridge() (string, error) {
	sockPath := BrowserBridgeSocketPath(m.stateDir)
	if sockPath == "" {
		return "", errors.New("stateDir is required for browser bridge socket")
	}
	if err := os.MkdirAll(m.stateDir, 0o700); err != nil {
		return "", err
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return "", err
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return "", err
	}

	var closeOnce sync.Once
	closeFn := func() error {
		var cerr error
		closeOnce.Do(func() {
			cerr = ln.Close()
			_ = os.Remove(sockPath)
		})
		return cerr
	}
	m.bridge.mu.Lock()
	m.bridge.closeFn = closeFn
	m.bridge.mu.Unlock()

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				m.bridge.serveStream(c, c, c.Close)
			}(conn)
		}
	}()
	return sockPath, nil
}
