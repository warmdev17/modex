//go:build !linux

package computeruse

import (
	"context"
	"runtime"
)

type stubBackend struct{}

func NewDefaultBackend() Backend {
	return stubBackend{}
}

func (stubBackend) Diagnose(_ context.Context) Diagnostics {
	return Diagnostics{
		OS:     runtime.GOOS,
		Ready:  false,
		Reason: "Linux Xvfb virtual sandbox is not available on this OS yet (macOS/Windows adapters planned for M3).",
		Tools:  []ToolCheck{},
	}
}

func (stubBackend) CleanupStale(_ string) {}

func (stubBackend) StartVirtual(_ context.Context, _ VirtualStartOptions) (VirtualHandle, error) {
	return nil, ErrUnsupportedOS
}
