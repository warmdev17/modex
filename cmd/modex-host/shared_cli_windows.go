//go:build windows

package main

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/windows"

	"github.com/warmdev/modex/internal/hoststate"
)

func cliCancelSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}

var probeWindowsCodexHelp = defaultProbeWindowsCodexHelp

func defaultProbeWindowsCodexHelp(ctx context.Context, binary string) ([]byte, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(pctx, binary, "--help")
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW}
	return cmd.CombinedOutput()
}

func codexSupportsUnixRemote(ctx context.Context, binary, socket string) bool {
	if socket == "" || !filepath.IsAbs(socket) || checkPrivatePath(filepath.Dir(socket), true) != nil {
		return false
	}
	if hoststate.ValidateUnixSocket(socket) != nil {
		return false
	}
	switch strings.TrimSpace(os.Getenv("MODEX_WINDOWS_CODEX_REMOTE")) {
	case "1":
		return true
	case "0":
		return false
	}
	out, err := probeWindowsCodexHelp(ctx, binary)
	if err != nil {
		return false
	}
	help := string(out)
	return strings.Contains(help, "--remote") && strings.Contains(help, "unix://")
}

func runCLICommand(cli *exec.Cmd) error {
	// Ctrl-C belongs to the TUI; keep this launcher alive while the child CLI exits.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	if err := cli.Start(); err != nil {
		return err
	}
	return cli.Wait()
}
