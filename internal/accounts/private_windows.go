//go:build windows

package accounts

import (
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/hoststate"
)

func ensurePrivateDir(dir string) error {
	return hoststate.EnsurePrivateDir(filepath.Clean(dir))
}

func claudeLoginCommand(dir string) string {
	escaped := strings.NewReplacer(`"`, "", "%", "%%").Replace(dir)
	return `set "CLAUDE_CONFIG_DIR=` + escaped + `" && claude auth login`
}
