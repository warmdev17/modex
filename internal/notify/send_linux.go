//go:build linux

package notify

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

var (
	notifySendActionOnce sync.Once
	notifySendHasAction  bool
)

func hasLinuxDisplayEnv() bool {
	return strings.TrimSpace(os.Getenv("DISPLAY")) != "" ||
		strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != "" ||
		strings.TrimSpace(os.Getenv("DBUS_SESSION_BUS_ADDRESS")) != ""
}

func detectOSBackend() Capabilities {
	if !hasLinuxDisplayEnv() {
		return Capabilities{}
	}
	if _, err := exec.LookPath("notify-send"); err != nil {
		return Capabilities{}
	}
	return Capabilities{
		NativeOS: true,
		Backend:  "notify-send",
	}
}

func notifySendSupportsAction() bool {
	notifySendActionOnce.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, _ := exec.CommandContext(ctx, "notify-send", "--help").CombinedOutput()
		notifySendHasAction = strings.Contains(string(out), "--action")
	})
	return notifySendHasAction
}

func buildNotifySendArgs(req Request, waitClick bool) []string {
	expireArg := "--expire-time=6000"
	urgencyArg := "--urgency=normal"
	if req.Urgency == UrgencyCritical {
		expireArg = "--expire-time=10000"
		urgencyArg = "--urgency=critical"
	}
	args := []string{
		"--app-name=Modex",
		urgencyArg,
		expireArg,
		"--hint=string:x-canonical-private-synchronous:" + SanitizeTag(req.Tag),
	}
	if waitClick {
		args = append(args, "--action=default=Open", "--wait")
	}
	args = append(args, "--", req.Title)
	if req.Body != "" {
		args = append(args, req.Body)
	}
	return args
}

func sendOSNotification(ctx context.Context, req Request) error {
	if !hasLinuxDisplayEnv() {
		return ErrUnsupported
	}
	if _, err := exec.LookPath("notify-send"); err != nil {
		return ErrUnsupported
	}

	waitClick := req.OnClick != nil && notifySendSupportsAction()
	timeout := 5 * time.Second
	if waitClick {
		timeout = 30 * time.Second
	}
	args := buildNotifySendArgs(req, waitClick)

	if req.Sound {
		playLinuxNotificationSound(ctx, req.SoundPath)
	}

	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(callCtx, "notify-send", args...)
	out, err := cmd.Output()
	if err != nil {
		if waitClick && callCtx.Err() != nil && ctx.Err() == nil {
			// Clicking timeout after 30s without user interaction is not a delivery failure.
			return nil
		}
		return err
	}
	if waitClick && strings.TrimSpace(string(out)) == "default" {
		req.OnClick()
	}
	return nil
}

func buildLinuxCustomSoundCommand(soundPath string, lookPath func(string) (string, error)) (string, []string) {
	if lookPath == nil {
		lookPath = exec.LookPath
	}
	ext := strings.ToLower(filepath.Ext(soundPath))
	var candidates []struct {
		name string
		args []string
	}
	switch ext {
	case ".wav", ".ogg", ".oga", ".flac":
		candidates = []struct {
			name string
			args []string
		}{
			{"pw-play", []string{"--", soundPath}},
			{"paplay", []string{"--", soundPath}},
			{"mpv", []string{"--no-video", "--really-quiet", "--", soundPath}},
			{"ffplay", []string{"-nodisp", "-autoexit", "-loglevel", "quiet", "--", soundPath}},
		}
		if strings.HasPrefix(soundPath, "/") {
			candidates = append(candidates, struct {
				name string
				args []string
			}{"canberra-gtk-play", []string{"-f", soundPath}})
		}
	default:
		candidates = []struct {
			name string
			args []string
		}{
			{"pw-play", []string{"--", soundPath}},
			{"mpv", []string{"--no-video", "--really-quiet", "--", soundPath}},
			{"ffplay", []string{"-nodisp", "-autoexit", "-loglevel", "quiet", "--", soundPath}},
			{"paplay", []string{"--", soundPath}},
		}
	}
	for _, cand := range candidates {
		if bin, err := lookPath(cand.name); err == nil && bin != "" {
			return bin, cand.args
		}
	}
	return "", nil
}

func playLinuxNotificationSound(parent context.Context, soundPath string) {
	if clean, ok := ValidateCustomSoundFile(soundPath); ok {
		if bin, args := buildLinuxCustomSoundCommand(clean, exec.LookPath); bin != "" {
			go func() {
				sndCtx, cancel := context.WithTimeout(parent, 6*time.Second)
				defer cancel()
				_ = exec.CommandContext(sndCtx, bin, args...).Run()
			}()
			return
		}
	}
	bin, err := exec.LookPath("canberra-gtk-play")
	if err != nil {
		return
	}
	go func() {
		sndCtx, cancel := context.WithTimeout(parent, 2*time.Second)
		defer cancel()
		_ = exec.CommandContext(sndCtx, bin, "-i", "message-new-instant").Run()
	}()
}
