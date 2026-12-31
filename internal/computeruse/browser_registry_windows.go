//go:build windows

package computeruse

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows/registry"
)

func windowsNativeMessagingKeyPath(browserID string) (string, bool) {
	switch NormalizeBrowserBrand(browserID) {
	case "chrome":
		return `Software\Google\Chrome\NativeMessagingHosts\` + NativeMessagingHostName, true
	case "brave":
		return `Software\BraveSoftware\Brave-Browser\NativeMessagingHosts\` + NativeMessagingHostName, true
	case "chromium":
		return `Software\Chromium\NativeMessagingHosts\` + NativeMessagingHostName, true
	case "edge":
		return `Software\Microsoft\Edge\NativeMessagingHosts\` + NativeMessagingHostName, true
	case "vivaldi":
		return `Software\Vivaldi\NativeMessagingHosts\` + NativeMessagingHostName, true
	case "opera":
		return `Software\Opera Software\NativeMessagingHosts\` + NativeMessagingHostName, true
	default:
		return "", false
	}
}

func registerWindowsNativeMessagingManifest(browserID, manifestPath string) error {
	cleanPath := strings.TrimSpace(manifestPath)
	if cleanPath == "" {
		return errors.New("manifest path is required")
	}
	var targets []string
	if strings.TrimSpace(browserID) == "" {
		targets = []string{"chrome", "edge", "brave"}
	} else {
		norm := NormalizeBrowserBrand(browserID)
		if _, ok := windowsNativeMessagingKeyPath(norm); !ok {
			targets = []string{"chrome", "edge", "brave"}
		} else {
			targets = []string{norm}
		}
	}
	var firstErr error
	registered := 0
	for _, id := range targets {
		keyPath, ok := windowsNativeMessagingKeyPath(id)
		if !ok {
			continue
		}
		k, _, err := registry.CreateKey(registry.CURRENT_USER, keyPath, registry.SET_VALUE)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		serr := k.SetStringValue("", cleanPath)
		_ = k.Close()
		if serr != nil {
			if firstErr == nil {
				firstErr = serr
			}
			continue
		}
		registered++
	}
	if registered == 0 && firstErr != nil {
		return firstErr
	}
	return nil
}

func hasWindowsNativeMessagingManifest(browserID, _ string) bool {
	keyPath, ok := windowsNativeMessagingKeyPath(browserID)
	if !ok {
		return false
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, keyPath, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	val, _, err := k.GetStringValue("")
	if err != nil || strings.TrimSpace(val) == "" {
		return false
	}
	st, err := os.Stat(strings.TrimSpace(val))
	return err == nil && !st.IsDir()
}
