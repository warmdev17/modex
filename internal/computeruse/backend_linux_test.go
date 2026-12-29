//go:build linux

package computeruse

import (
	"context"
	"os"
	"os/exec"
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

	dir := t.TempDir()
	backend := NewDefaultBackend()
	diag := backend.Diagnose(context.Background())
	if !diag.Ready {
		t.Fatalf("expected Linux diagnostics ready, got %+v", diag)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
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
	t.Cleanup(func() {
		_ = h.Close()
	})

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

	if err := h.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// Verify Xvfb process exited cleanly with zero leftovers.
	time.Sleep(150 * time.Millisecond)
	if _, err := os.Stat("/proc/" + itoa(xvfbPID)); err == nil && pidCmdlineContains(xvfbPID, "Xvfb") {
		t.Fatalf("expected Xvfb PID %d to be terminated after Close()", xvfbPID)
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
