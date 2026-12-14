//go:build windows

package main

import (
	"errors"
	"os"
	"os/exec"
	"os/signal"
)

func execCLI(binary string, args []string) error {
	// Ctrl-C belongs to the child TUI; keep this wrapper alive while the host CLI runs.
	interrupts := make(chan os.Signal, 1)
	signal.Notify(interrupts, os.Interrupt)
	defer signal.Stop(interrupts)

	cmd := exec.Command(binary, args...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			code := exitErr.ExitCode()
			if code <= 0 {
				code = 1
			}
			return &cliExitError{code: code}
		}
		return err
	}
	return nil
}
