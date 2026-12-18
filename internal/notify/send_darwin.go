//go:build darwin

package notify

import (
	"context"
	"os/exec"
	"time"
)

func detectOSBackend() Capabilities {
	if _, err := exec.LookPath("osascript"); err != nil {
		return Capabilities{}
	}
	return Capabilities{
		NativeOS: true,
		Backend:  "osascript",
	}
}

func sendOSNotification(ctx context.Context, req Request) error {
	if _, err := exec.LookPath("osascript"); err != nil {
		return ErrUnsupported
	}
	scriptLine := `display notification (item 2 of argv) with title (item 1 of argv)`
	if req.Sound {
		scriptLine += ` sound name "Glass"`
	}
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(
		callCtx,
		"osascript",
		"-e", "on run argv",
		"-e", scriptLine,
		"-e", "end run",
		"--",
		req.Title,
		req.Body,
	)
	return cmd.Run()
}
