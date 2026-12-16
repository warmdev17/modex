//go:build windows

package main

import "os"

func uiShutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
