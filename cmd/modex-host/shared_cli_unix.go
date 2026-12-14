//go:build !windows

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"
)

func cliCancelSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP}
}

func codexSupportsUnixRemote(context.Context, string, string) bool {
	return true
}

func runCLICommand(cli *exec.Cmd) error {
	// Ctrl-C belongs to the TUI. Terminating this launcher must only close its TUI.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := cli.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cli.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		_ = cli.Process.Signal(syscall.SIGTERM)
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cli.Process.Kill()
			<-done
		}
		return errors.New("CLI disconnected; supervisor and running turns retained")
	}
}
