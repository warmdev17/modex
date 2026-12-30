package computeruse

import (
	"context"
	"image"
)

// Backend abstracts OS-specific virtual display management and tool probing.
type Backend interface {
	Diagnose(ctx context.Context) Diagnostics
	CleanupStale(stateDir string)
	StartVirtual(ctx context.Context, opts VirtualStartOptions) (VirtualHandle, error)
}

// VirtualHandle represents one running isolated virtual display instance.
type VirtualHandle interface {
	Display() string
	Width() int
	Height() int
	WindowManager() string
	LaunchApp(ctx context.Context, req LaunchAppRequest) (AppInfo, error)
	Click(ctx context.Context, px, py int, button string, count int) error
	Move(ctx context.Context, px, py int) error
	Drag(ctx context.Context, x1, y1, x2, y2 int) error
	Type(ctx context.Context, text string) error
	Key(ctx context.Context, combo string) error
	Scroll(ctx context.Context, px, py, deltaX, deltaY int) error
	ClipboardGet(ctx context.Context) (string, error)
	ClipboardSet(ctx context.Context, text string) error
	CaptureImage(ctx context.Context) (image.Image, error)
	ListWindows(ctx context.Context) ([]WindowInfo, error)
	AccessibilitySummary(ctx context.Context) (string, error)
	Alive() bool
	Close() error
}

// fastJPEGCapturer is an optional interface implemented by backends that maintain a
// persistent low-latency MJPEG capture stream (avoiding per-frame fork/PNG overhead).
type fastJPEGCapturer interface {
	CaptureFastJPEG(ctx context.Context, quality, maxBytes int) ([]byte, int, int, error)
}
