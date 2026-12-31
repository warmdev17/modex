//go:build linux

package computeruse

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLinuxXvfbVirtualSandboxIntegration(t *testing.T) {
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb not installed")
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		t.Skip("xdotool not installed")
	}
	_, maimErr := exec.LookPath("maim")
	_, impErr := exec.LookPath("import")
	if maimErr != nil && impErr != nil {
		t.Skip("neither maim nor import installed")
	}

	dir := filepath.Join(t.TempDir(), "deep-home-segment", ".local", "state", "modex-phone", "agent-chats")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	backend := NewDefaultBackend()
	diag := backend.Diagnose(context.Background())
	if !diag.Ready {
		t.Fatalf("expected Linux diagnostics ready, got %+v", diag)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	h, err := backend.StartVirtual(ctx, VirtualStartOptions{
		SessionID:        "cu-integration",
		StateDir:         dir,
		Width:            1280,
		Height:           720,
		UseWindowManager: true,
	})
	if err != nil {
		t.Fatalf("StartVirtual: %v", err)
	}
	lh := h.(*linuxVirtualHandle)
	xvfbPID := lh.xvfbPGID
	runtimeTmp := lh.runtimeTmpDir
	t.Cleanup(func() {
		_ = h.Close()
	})
	if !isSafeRuntimeTmpDir(runtimeTmp) {
		t.Fatalf("expected short safe runtimeTmpDir under os.TempDir(), got %q", runtimeTmp)
	}
	if len(runtimeTmp) >= 40 {
		t.Fatalf("expected runtimeTmpDir shorter than 40 bytes for AF_UNIX sockets, got %q (%d bytes)", runtimeTmp, len(runtimeTmp))
	}
	if _, err := os.Stat(runtimeTmp); err != nil {
		t.Fatalf("expected runtimeTmpDir to exist: %v", err)
	}

	img, err := h.CaptureImage(ctx)
	if err != nil {
		t.Fatalf("CaptureImage: %v", err)
	}
	// Verify wallpaper/i3bar rendered non-black pixels on initial boot.
	var nonBlack int
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y += 8 {
		for x := b.Min.X; x < b.Max.X; x += 8 {
			r, g, bl, _ := img.At(x, y).RGBA()
			if r > 0x0500 || g > 0x0500 || bl > 0x0500 {
				nonBlack++
			}
		}
	}
	if nonBlack == 0 {
		t.Fatal("initial Xvfb frame is completely black; expected rendered wallpaper/i3bar")
	}
	data, w, ht, err := EncodeBoundedJPEG(img, 1280, DefaultStreamJPEGQuality, DefaultMaxFrameBytes)
	if err != nil {
		t.Fatalf("EncodeBoundedJPEG: %v", err)
	}
	if w != 1280 || ht != 720 || len(data) == 0 || len(data) > DefaultMaxFrameBytes {
		t.Fatalf("unexpected frame: %dx%d %d bytes", w, ht, len(data))
	}

	// Verify launching a real terminal (kitty/xterm) works without crashing or leaving zombies.
	if _, err := exec.LookPath("kitty"); err == nil {
		if _, err := h.LaunchApp(ctx, LaunchAppRequest{Preset: "terminal"}); err != nil {
			t.Fatalf("LaunchApp(terminal): %v", err)
		}
		time.Sleep(600 * time.Millisecond)
		wins, _ := h.ListWindows(ctx)
		if len(wins) == 0 {
			t.Log("note: terminal launched; no window matched name filter within 600ms")
		}
	}

	if err := h.Click(ctx, 640, 360, "left", 1); err != nil {
		t.Fatalf("Click: %v", err)
	}
	if err := h.Key(ctx, "Escape"); err != nil {
		t.Fatalf("Key: %v", err)
	}

	if _, err := exec.LookPath("xclip"); err == nil {
		const secret = "modex-sandbox-clip-test"
		if err := h.ClipboardSet(ctx, secret); err != nil {
			t.Fatalf("ClipboardSet: %v", err)
		}
		got, err := h.ClipboardGet(ctx)
		if err != nil {
			t.Fatalf("ClipboardGet: %v", err)
		}
		if got != secret {
			t.Fatalf("clipboard mismatch: got %q want %q", got, secret)
		}
	}

	// Verify launching a real browser succeeds even with a deeply nested stateDir (AF_UNIX sun_path < 108 bytes).
	_, chromeErr := exec.LookPath("google-chrome-stable")
	_, chromiumErr := exec.LookPath("chromium")
	if chromeErr == nil || chromiumErr == nil {
		if _, err := h.LaunchApp(ctx, LaunchAppRequest{Preset: "browser"}); err != nil {
			t.Fatalf("LaunchApp(browser): %v", err)
		}
		deadline := time.Now().Add(5 * time.Second)
		foundBrowser := false
		var lastWins []WindowInfo
		for time.Now().Before(deadline) {
			wins, _ := h.ListWindows(ctx)
			lastWins = wins
			for _, w := range wins {
				title := strings.ToLower(w.Title)
				if title != "" && title != "i3" && !strings.HasPrefix(title, "[i3 con]") && !strings.HasPrefix(title, "i3bar") &&
					(strings.Contains(title, "chrome") || strings.Contains(title, "chromium") || strings.Contains(title, "new tab")) {
					foundBrowser = true
					break
				}
			}
			if foundBrowser {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
		if !foundBrowser {
			t.Fatalf("expected browser window to appear within 5s, got windows: %+v", lastWins)
		}
	}

	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Verify runtimeTmpDir was cleaned up and Xvfb exited cleanly with zero leftovers.
	if _, err := os.Stat(runtimeTmp); !os.IsNotExist(err) {
		t.Fatalf("expected runtimeTmpDir %q to be deleted after Close(), err=%v", runtimeTmp, err)
	}
	time.Sleep(150 * time.Millisecond)
	if _, err := os.Stat("/proc/" + itoa(xvfbPID)); err == nil && pidCmdlineContains(xvfbPID, "Xvfb") {
		t.Fatalf("expected Xvfb PID %d to be terminated after Close()", xvfbPID)
	}
}

func TestLinuxLaunchAppSurfacesEarlyCrash(t *testing.T) {
	if _, err := exec.LookPath("Xvfb"); err != nil {
		t.Skip("Xvfb not installed")
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		t.Skip("xdotool not installed")
	}
	_, maimErr := exec.LookPath("maim")
	_, impErr := exec.LookPath("import")
	if maimErr != nil && impErr != nil {
		t.Skip("neither maim nor import installed")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	backend := NewDefaultBackend()
	h, err := backend.StartVirtual(ctx, VirtualStartOptions{
		SessionID:        "cu-early-crash",
		StateDir:         t.TempDir(),
		Width:            640,
		Height:           480,
		UseWindowManager: false,
	})
	if err != nil {
		t.Fatalf("StartVirtual: %v", err)
	}
	defer h.Close()

	_, err = h.LaunchApp(ctx, LaunchAppRequest{
		Preset:     "custom",
		Executable: "sh",
		Args:       []string{"-c", "echo boom >&2; exit 2"},
	})
	if err == nil {
		t.Fatal("expected LaunchApp to return error for immediate crash")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("expected error to include stderr detail %q, got %v", "boom", err)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

func TestExtractMJPEGFrames(t *testing.T) {
	f1 := []byte{0xFF, 0xD8, 0x01, 0x02, 0xFF, 0xD9}
	f2 := []byte{0xFF, 0xD8, 0x03, 0x04, 0x05, 0xFF, 0xD9}
	partial := []byte{0xFF, 0xD8, 0x06, 0x07}
	stream := append([]byte("--boundary\r\n"), f1...)
	stream = append(stream, []byte("\r\n--boundary\r\n")...)
	stream = append(stream, f2...)
	stream = append(stream, partial...)

	frames, rest := extractMJPEGFrames(stream)
	if len(frames) != 2 {
		t.Fatalf("expected 2 complete frames, got %d", len(frames))
	}
	if string(frames[0]) != string(f1) || string(frames[1]) != string(f2) {
		t.Fatalf("extracted frames mismatch: %x / %x", frames[0], frames[1])
	}
	if string(rest) != string(partial) {
		t.Fatalf("expected trailing partial preserved, got %x", rest)
	}

	// Trailing incomplete frame larger than maxMJPEGBufferBytes must be dropped.
	huge := append([]byte{0xFF, 0xD8}, make([]byte, maxMJPEGBufferBytes+10)...)
	frames2, rest2 := extractMJPEGFrames(huge)
	if len(frames2) != 0 || rest2 != nil {
		t.Fatalf("expected oversized incomplete buffer dropped, got %d frames, rest=%d", len(frames2), len(rest2))
	}
}
