//go:build windows

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/warmdev/modex/internal/hoststate"
)

const (
	reloadExitCode     = 75
	serviceWatchEnvVar = "MODEX_SERVICE_WATCH"
)

var exitForReload = os.Exit

func reloadSupported() bool { return true }

var execReplace = execReplaceOS

func execReplaceOS(path string, argv, env []string) error {
	cleanupStaleOldBinaries(path)
	if os.Getenv(serviceWatchEnvVar) == "1" {
		exitForReload(reloadExitCode)
		return nil
	}
	var childArgs []string
	if len(argv) > 1 {
		childArgs = argv[1:]
	}
	cmd := exec.Command(path, childArgs...)
	cmd.Env = env
	if cwd, err := os.Getwd(); err == nil {
		cmd.Dir = cwd
	}
	null, err := os.OpenFile(os.DevNull, os.O_RDWR, 0)
	if err == nil {
		defer null.Close()
		cmd.Stdin = null
		cmd.Stdout = null
		cmd.Stderr = null
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS | windows.CREATE_NO_WINDOW,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_ = cmd.Process.Release()
	return nil
}

func resolveReloadExecutable() (string, error) {
	if len(os.Args) > 0 {
		if arg0 := strings.TrimSpace(os.Args[0]); arg0 != "" {
			if strings.ContainsAny(arg0, `/\`) {
				if abs, err := filepath.Abs(arg0); err == nil {
					if !strings.EqualFold(filepath.Ext(abs), ".exe") {
						if _, statErr := os.Stat(abs + ".exe"); statErr == nil {
							return abs + ".exe", nil
						}
					}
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
	return filepath.Abs(exe)
}

func validateReloadExecutable(path string) (string, error) {
	if !hoststate.IsSafeWindowsAbs(path) {
		return "", errors.New("reload executable path must be a local Windows drive path")
	}
	if !strings.EqualFold(filepath.Ext(path), ".exe") {
		return "", errors.New("reload executable must have a .exe extension")
	}
	if err := hoststate.ValidateExecutablePath(filepath.Dir(path), true); err != nil {
		return "", err
	}
	if err := hoststate.ValidateExecutablePath(path, false); err != nil {
		return "", err
	}

	probeCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(probeCtx, path, "--version")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &bytes.Buffer{}
	if err := cmd.Run(); err != nil {
		return "", err
	}
	ver := strings.TrimSpace(out.String())
	if !strings.HasPrefix(ver, "modex-host ") {
		return "", errors.New("reload executable did not report a modex-host version")
	}
	return ver, nil
}

func cleanupStaleOldBinaries(execPath string) {
	if execPath == "" {
		return
	}
	dir := filepath.Dir(execPath)
	prefix := strings.ToLower(filepath.Base(execPath) + ".old")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		nameLower := strings.ToLower(entry.Name())
		if strings.HasPrefix(nameLower, prefix) {
			_ = os.Remove(filepath.Join(dir, entry.Name()))
		}
	}
}
