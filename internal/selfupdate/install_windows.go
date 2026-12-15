//go:build windows

package selfupdate

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func swapBinaries(installDir, clientName, stagedClient, hostName, stagedHost string) error {
	pairs := [2]struct {
		name string
		src  string
		dst  string
	}{
		{name: clientName, src: stagedClient, dst: filepath.Join(installDir, clientName)},
		{name: hostName, src: stagedHost, dst: filepath.Join(installDir, hostName)},
	}
	stamp := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())

	var stages [2]string
	var backups [2]string
	var replaced [2]bool

	cleanupStages := func() {
		for _, s := range stages {
			if s != "" {
				_ = os.Remove(s)
			}
		}
	}
	defer cleanupStages()

	for i, p := range pairs {
		if info, err := os.Lstat(p.dst); err == nil && info.IsDir() {
			return fmt.Errorf("destination %s is a directory", p.dst)
		}
		stageFile, err := os.CreateTemp(installDir, "."+p.name+".stage-*")
		if err != nil {
			return fmt.Errorf("stage %s: %w", p.name, err)
		}
		stages[i] = stageFile.Name()
		_ = stageFile.Close()
		if err := copyFileWithMode(p.src, stages[i], 0755); err != nil {
			return fmt.Errorf("copy %s: %w", p.name, err)
		}
	}

	rollback := func() {
		for i := 1; i >= 0; i-- {
			if backups[i] != "" {
				if replaced[i] {
					_ = os.Remove(pairs[i].dst)
				}
				_ = os.Rename(backups[i], pairs[i].dst)
			}
		}
	}

	for i, p := range pairs {
		if _, statErr := os.Lstat(p.dst); statErr == nil {
			bak := filepath.Join(installDir, fmt.Sprintf("%s.old.%s", p.name, stamp))
			if err := os.Rename(p.dst, bak); err != nil {
				rollback()
				return fmt.Errorf("rename active %s aside: %w", p.name, err)
			}
			backups[i] = bak
		}
		if err := os.Rename(stages[i], p.dst); err != nil {
			rollback()
			return fmt.Errorf("install %s: %w", p.name, err)
		}
		stages[i] = ""
		replaced[i] = true
	}

	// Best-effort cleanup of stale *.old.* backups; active executables stay until next restart/reload.
	cleanupOldPrefix(installDir, clientName+".old.")
	cleanupOldPrefix(installDir, hostName+".old.")
	return nil
}

func cleanupOldPrefix(dir, prefix string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	lowerPrefix := strings.ToLower(prefix)
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if strings.HasPrefix(strings.ToLower(entry.Name()), lowerPrefix) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
