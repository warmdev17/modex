//go:build !windows

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func reloadSupported() bool { return true }

func cleanupStaleOldBinaries(string) {}

var execReplace = execReplaceOS

func execReplaceOS(path string, argv, env []string) error {
	return syscall.Exec(path, argv, env)
}

func resolveReloadExecutable() (string, error) {
	if len(os.Args) > 0 {
		if arg0 := strings.TrimSpace(os.Args[0]); arg0 != "" {
			if strings.ContainsRune(arg0, filepath.Separator) {
				if abs, err := filepath.Abs(arg0); err == nil {
					return abs, nil
				}
			} else if looked, err := exec.LookPath(arg0); err == nil {
				if abs, absErr := filepath.Abs(looked); absErr == nil {
					return abs, nil
				}
			}
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe = strings.TrimSuffix(exe, " (deleted)")
	return filepath.Abs(exe)
}

func checkSafeDirOwner(dir string, uid uint32) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("executable parent directory unavailable: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		if info.Mode()&os.ModeSymlink != 0 {
			lstat, ok := info.Sys().(*syscall.Stat_t)
			if !ok || (lstat.Uid != uid && lstat.Uid != 0) {
				return errors.New("executable parent symlink must be owned by current user or root")
			}
		}
		// Permit system symlinked parents such as /var -> /private/var only after checking link ownership.
		sinfo, serr := os.Stat(dir)
		if serr != nil || !sinfo.IsDir() {
			return errors.New("executable parent is not a directory")
		}
		info = sinfo
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (stat.Uid != uid && stat.Uid != 0) {
		return errors.New("executable parent directory must be owned by current user or root")
	}
	if info.Mode().Perm()&0002 != 0 {
		return errors.New("executable parent directory must not be world-writable")
	}
	return nil
}

func validateReloadExecutable(path string) (string, error) {
	if !filepath.IsAbs(path) {
		return "", errors.New("reload executable path must be absolute")
	}
	uid := uint32(os.Geteuid())
	linfo, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("reload executable unavailable: %w", err)
	}
	if err := checkSafeDirOwner(filepath.Dir(path), uid); err != nil {
		return "", err
	}
	resolved := path
	if linfo.Mode()&os.ModeSymlink != 0 {
		lstat, ok := linfo.Sys().(*syscall.Stat_t)
		if !ok || (lstat.Uid != uid && lstat.Uid != 0) {
			return "", errors.New("reload executable symlink must be owned by current user or root")
		}
		target, err := filepath.EvalSymlinks(path)
		if err != nil {
			return "", fmt.Errorf("cannot resolve reload executable symlink: %w", err)
		}
		resolved = target
		if err := checkSafeDirOwner(filepath.Dir(resolved), uid); err != nil {
			return "", err
		}
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("reload executable target unavailable: %w", err)
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		return "", errors.New("reload executable must be an executable regular file")
	}
	if info.Mode().Perm()&0002 != 0 {
		return "", errors.New("reload executable must not be world-writable")
	}
	tstat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (tstat.Uid != uid && tstat.Uid != 0) {
		return "", errors.New("reload executable must be owned by current user or root")
	}

	probeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "--version")
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &bytes.Buffer{}
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("reload executable --version check failed: %w", err)
	}
	ver := strings.TrimSpace(out.String())
	if !strings.HasPrefix(ver, "modex-host ") {
		return "", errors.New("reload executable did not report a modex-host version")
	}
	return ver, nil
}
