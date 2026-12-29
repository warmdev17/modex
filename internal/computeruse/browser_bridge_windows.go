//go:build windows

package computeruse

// StartBrowserBridge is a no-op stub on Windows until named-pipe bridge support lands.
func (m *Manager) StartBrowserBridge() (string, error) {
	return "", nil
}
