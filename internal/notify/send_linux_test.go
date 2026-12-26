//go:build linux

package notify

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestBuildNotifySendArgsPlacesDoubleDashBeforeLeadingDashTitle(t *testing.T) {
	args := buildNotifySendArgs(Request{
		Title:   "-dash-title",
		Body:    "--help",
		Tag:     "modex:test",
		Urgency: UrgencyCritical,
	}, true)

	sepIdx := slices.Index(args, "--")
	if sepIdx < 0 {
		t.Fatalf("expected '--' separator in notify-send args, got %v", args)
	}
	if len(args) <= sepIdx+2 || args[sepIdx+1] != "-dash-title" || args[sepIdx+2] != "--help" {
		t.Fatalf("expected positional title and body immediately after '--', got %v", args)
	}
}

func TestBuildLinuxCustomSoundCommandPriorityAndSeparator(t *testing.T) {
	soundWav := filepath.Join("/tmp", "-weird name.wav")
	soundMp3 := filepath.Join("/tmp", "-weird name.mp3")

	only := func(allowed ...string) func(string) (string, error) {
		return func(name string) (string, error) {
			if slices.Contains(allowed, name) {
				return "/usr/bin/" + name, nil
			}
			return "", filepath.ErrBadPattern
		}
	}

	// WAV prefers pw-play -> paplay -> mpv -> ffplay -> canberra-gtk-play.
	bin, args := buildLinuxCustomSoundCommand(soundWav, only("pw-play", "paplay", "mpv"))
	if bin != "/usr/bin/pw-play" || !slices.Equal(args, []string{"--", soundWav}) {
		t.Fatalf("unexpected wav pw-play cmd: %q %v", bin, args)
	}
	bin, args = buildLinuxCustomSoundCommand(soundWav, only("paplay", "mpv"))
	if bin != "/usr/bin/paplay" || !slices.Equal(args, []string{"--", soundWav}) {
		t.Fatalf("unexpected wav paplay fallback: %q %v", bin, args)
	}
	bin, args = buildLinuxCustomSoundCommand(soundWav, only("canberra-gtk-play"))
	if bin != "/usr/bin/canberra-gtk-play" || !slices.Equal(args, []string{"-f", soundWav}) {
		t.Fatalf("unexpected wav canberra fallback: %q %v", bin, args)
	}

	// MP3 prefers pw-play -> mpv -> ffplay -> paplay.
	bin, args = buildLinuxCustomSoundCommand(soundMp3, only("paplay", "mpv"))
	if bin != "/usr/bin/mpv" || !slices.Equal(args, []string{"--no-video", "--really-quiet", "--", soundMp3}) {
		t.Fatalf("unexpected mp3 mpv cmd: %q %v", bin, args)
	}
	bin, args = buildLinuxCustomSoundCommand(soundMp3, only("canberra-gtk-play"))
	if bin != "" || args != nil {
		t.Fatalf("expected mp3 to skip canberra-gtk-play, got %q %v", bin, args)
	}
}
