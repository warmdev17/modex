//go:build !windows

package computeruse

func registerWindowsNativeMessagingManifest(_, _ string) error {
	return nil
}

func hasWindowsNativeMessagingManifest(_, _ string) bool {
	return true
}
