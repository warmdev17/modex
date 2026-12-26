package notify

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/clientconfig"
)

// MaxCustomSoundBytes caps custom alert audio files at 10 MiB.
const MaxCustomSoundBytes = 10 * 1024 * 1024

// ValidateCustomSoundFile verifies that path points to a readable regular audio file within size limits.
func ValidateCustomSoundFile(raw string) (string, bool) {
	clean := strings.TrimSpace(raw)
	if clean == "" || len(clean) > 1024 || strings.ContainsAny(clean, "\r\n\x00") {
		return "", false
	}
	clean = filepath.Clean(clean)
	if !filepath.IsAbs(clean) || !clientconfig.IsSupportedNotificationSoundExt(filepath.Ext(clean)) {
		return "", false
	}
	info, err := os.Stat(clean)
	if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > MaxCustomSoundBytes {
		return "", false
	}
	return clean, true
}
