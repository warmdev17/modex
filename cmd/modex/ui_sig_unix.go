//go:build !windows

package main

import (
	"os"
	"syscall"
)

func uiShutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
