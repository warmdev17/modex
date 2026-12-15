package doctor

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/warmdev/modex/internal/hoststate"
	"github.com/warmdev/modex/internal/relayclient"
)

func defaultInspectSSHKeys(homeDir, goos, programData string) SSHKeysReport {
	var rep SSHKeysReport
	sshDir := filepath.Join(homeDir, ".ssh")
	if _, err := os.Lstat(sshDir); err == nil {
		if err := hoststate.ValidateExternalPrivateDir(sshDir, ".ssh directory"); err != nil {
			rep.DirErr = err
			return rep
		}
		authPath := filepath.Join(sshDir, "authorized_keys")
		if f, err := hoststate.OpenExternalPrivateFile(authPath, "authorized_keys"); err == nil {
			defer f.Close()
			rep.KeyCount = countAuthorizedKeys(io.LimitReader(f, 4<<20))
		} else if os.IsNotExist(err) {
			rep.Missing = true
		} else {
			rep.FileErr = err
			return rep
		}
	} else if os.IsNotExist(err) {
		rep.Missing = true
	} else {
		rep.DirErr = err
		return rep
	}

	if goos == "windows" {
		pd := strings.TrimSpace(programData)
		if pd == "" {
			pd = `C:\ProgramData`
		}
		sshdCfg := filepath.Join(pd, "ssh", "sshd_config")
		if raw, err := os.ReadFile(sshdCfg); err == nil && relayclient.HasAdminAuthorizedKeysRule(string(raw)) {
			rep.WindowsAdminRule = true
			rep.SSHDConfigPath = sshdCfg
			rep.AdminKeysPath = filepath.Join(pd, "ssh", "administrators_authorized_keys")
		}
	}
	return rep
}

func countAuthorizedKeys(r io.Reader) int {
	count := 0
	scanner := bufio.NewScanner(r)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		count++
	}
	return count
}
