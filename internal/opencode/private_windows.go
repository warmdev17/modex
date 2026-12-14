//go:build windows

package opencode

import (
	"os"

	"golang.org/x/sys/windows"

	"github.com/warmdev/modex/internal/hoststate"
)

const winProcessStillActive = 259

func validatePrivateDirectory(path string) error {
	return hoststate.ValidateExternalPrivateDir(path, "opencode state directory")
}

func validateProcessDirectory(path string, temporary bool) error {
	if temporary {
		return nil
	}
	return validatePrivateDirectory(path)
}

func validatePrivateFile(path string) error {
	f, err := hoststate.OpenExternalPrivateFile(path, "opencode state file")
	if err != nil {
		return err
	}
	return f.Close()
}

func openPrivateFile(path string) (*os.File, error) {
	return hoststate.OpenExternalPrivateFile(path, "opencode state file")
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == winProcessStillActive
}
