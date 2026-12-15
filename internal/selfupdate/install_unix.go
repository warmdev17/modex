//go:build !windows

package selfupdate

import (
	"fmt"
	"os"
	"path/filepath"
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
	cleanupStages := func() {
		for _, s := range stages {
			if s != "" {
				_ = os.Remove(s)
			}
		}
		for _, b := range backups {
			if b != "" {
				_ = os.Remove(b)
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
		// Keep a zero-gap hardlink backup of existing inode when present so we can roll back
		// cleanly if installing the second binary fails.
		if info, err := os.Lstat(p.dst); err == nil && info.Mode()&os.ModeSymlink == 0 && info.Mode().IsRegular() {
			bak := filepath.Join(installDir, fmt.Sprintf(".%s.bak.%s", p.name, stamp))
			if linkErr := os.Link(p.dst, bak); linkErr == nil {
				backups[i] = bak
			}
		}
	}

	if err := os.Rename(stages[0], pairs[0].dst); err != nil {
		return fmt.Errorf("install %s: %w", pairs[0].name, err)
	}
	stages[0] = ""
	if err := os.Rename(stages[1], pairs[1].dst); err != nil {
		if backups[0] != "" {
			_ = os.Rename(backups[0], pairs[0].dst)
			backups[0] = ""
		}
		return fmt.Errorf("install %s: %w", pairs[1].name, err)
	}
	stages[1] = ""
	return nil
}
