//go:build darwin

package notify

import (
	"context"
	"os"
	"os/exec"
	"time"
)

func findTerminalNotifier() string {
	if path, err := exec.LookPath("terminal-notifier"); err == nil {
		return path
	}
	for _, candidate := range []string{
		"/opt/homebrew/bin/terminal-notifier",
		"/usr/local/bin/terminal-notifier",
	} {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

func detectOSBackend() Capabilities {
	if findTerminalNotifier() != "" {
		return Capabilities{
			NativeOS: true,
			Backend:  "terminal-notifier",
		}
	}
	if _, err := exec.LookPath("osascript"); err != nil {
		return Capabilities{}
	}
	return Capabilities{
		NativeOS: true,
		Backend:  "osascript",
	}
}

func sendOSNotification(ctx context.Context, req Request) error {
	callCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	playedCustom := false
	if req.Sound {
		if clean, ok := ValidateCustomSoundFile(req.SoundPath); ok {
			if afplay, err := exec.LookPath("afplay"); err == nil && afplay != "" {
				playedCustom = true
				go func() {
					sndCtx, sndCancel := context.WithTimeout(ctx, 6*time.Second)
					defer sndCancel()
					_ = exec.CommandContext(sndCtx, afplay, "-t", "6", "--", clean).Run()
				}()
			}
		}
	}

	if tn := findTerminalNotifier(); tn != "" {
		args := []string{
			"-title", req.Title,
			"-message", req.Body,
			"-group", SanitizeTag(req.Tag),
		}
		if req.Sound && !playedCustom {
			args = append(args, "-sound", "default")
		}
		if uri := SanitizeActivationURI(req.ActivationURI); uri != "" {
			args = append(args, "-open", uri)
		} else {
			args = append(args, "-activate", "dev.modex.desktop")
		}
		cmd := exec.CommandContext(callCtx, tn, args...)
		return cmd.Run()
	}

	if _, err := exec.LookPath("osascript"); err != nil {
		return ErrUnsupported
	}
	scriptLine := `display notification (item 2 of argv) with title (item 1 of argv)`
	if req.Sound && !playedCustom {
		scriptLine += ` sound name "Glass"`
	}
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
