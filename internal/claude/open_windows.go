//go:build windows

package claude

import (
	"os"

	"github.com/warmdev/modex/internal/hoststate"
)

func openRegularNoFollow(path string) (*os.File, error) {
	return hoststate.OpenRegularNoFollow(path)
}
