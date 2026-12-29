package computeruse

import (
	"context"
	"errors"
	"image"
	"image/color"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeBackend struct {
	mu          sync.Mutex
	ready       bool
	startCount  int
	cleanupCnt  int
	lastHandle  *fakeHandle
	startErr    error
}

func (b *fakeBackend) Diagnose(_ context.Context) Diagnostics {
	b.mu.Lock()
	defer b.mu.Unlock()
	return Diagnostics{OS: "linux", Ready: b.ready}
}

func (b *fakeBackend) CleanupStale(_ string) {
	b.mu.Lock()
	b.cleanupCnt++
	b.mu.Unlock()
}

func (b *fakeBackend) StartVirtual(_ context.Context, opts VirtualStartOptions) (VirtualHandle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.startErr != nil {
		return nil, b.startErr
	}
	b.startCount++
	h := newFakeHandle(opts.Width, opts.Height)
	b.lastHandle = h
	return h, nil
}

type fakeHandle struct {
	mu        sync.Mutex
	w, h      int
	alive     bool
	closed    bool
	clicks    []string
	typed     []string
	keys      []string
	clipboard string
	frameTick atomic.Int64
	imgFill   uint8
}

func newFakeHandle(w, h int) *fakeHandle {
	return &fakeHandle{w: w, h: h, alive: true, imgFill: 20}
}

func (h *fakeHandle) Display() string       { return ":99" }
func (h *fakeHandle) Width() int            { return h.w }
func (h *fakeHandle) Height() int           { return h.h }
func (h *fakeHandle) WindowManager() string { return "i3" }
func (h *fakeHandle) Alive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.alive && !h.closed
}
func (h *fakeHandle) Close() error {
	h.mu.Lock()
	h.closed = true
	h.alive = false
	h.mu.Unlock()
	return nil
}
func (h *fakeHandle) LaunchApp(_ context.Context, req LaunchAppRequest) (AppInfo, error) {
	return AppInfo{ID: "app-1", Preset: req.Preset, Executable: "chromium", Label: "chromium", URL: req.URL}, nil
}
func (h *fakeHandle) Click(_ context.Context, px, py int, button string, count int) error {
	h.mu.Lock()
	h.clicks = append(h.clicks, button)
	h.imgFill += 17
	h.mu.Unlock()
	return nil
}
func (h *fakeHandle) Move(_ context.Context, _, _ int) error     { return nil }
func (h *fakeHandle) Drag(_ context.Context, _, _, _, _ int) error { return nil }
func (h *fakeHandle) Type(_ context.Context, text string) error {
	h.mu.Lock()
	h.typed = append(h.typed, text)
	h.mu.Unlock()
	return nil
}
func (h *fakeHandle) Key(_ context.Context, combo string) error {
	h.mu.Lock()
	h.keys = append(h.keys, combo)
	h.mu.Unlock()
	return nil
}
func (h *fakeHandle) Scroll(_ context.Context, _, _, _, _ int) error { return nil }
func (h *fakeHandle) ClipboardGet(_ context.Context) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clipboard, nil
}
func (h *fakeHandle) ClipboardSet(_ context.Context, text string) error {
	h.mu.Lock()
	h.clipboard = text
	h.mu.Unlock()
	return nil
}
func (h *fakeHandle) CaptureImage(_ context.Context) (image.Image, error) {
	h.mu.Lock()
	fill := h.imgFill
	h.mu.Unlock()
	h.frameTick.Add(1)
	img := image.NewRGBA(image.Rect(0, 0, h.w, h.h))
	c := color.RGBA{R: fill, G: 40, B: 80, A: 255}
	for y := 0; y < h.h; y++ {
		for x := 0; x < h.w; x++ {
			img.SetRGBA(x, y, c)
		}
	}
	return img, nil
}
func (h *fakeHandle) ListWindows(_ context.Context) ([]WindowInfo, error) {
	return []WindowInfo{{ID: "123", Title: "Chromium", Width: h.w, Height: h.h}}, nil
}
func (h *fakeHandle) AccessibilitySummary(_ context.Context) (string, error) {
	return "- [push button] Submit", nil
}

func TestManagerFailClosedTakeoverAndPanicStop(t *testing.T) {
	dir := t.TempDir()
	fb := &fakeBackend{ready: true}

	var mu sync.Mutex
	var events []string
	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  fb,
		Emit: func(method string, _ any) {
			mu.Lock()
			events = append(events, method)
			mu.Unlock()
		},
	})
	defer mgr.Close()

	ctx := context.Background()
	if _, err := mgr.StartSession(ctx, "agent"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("expected ErrDisabled when off by default, got %v", err)
	}
	enabled := true
	if _, err := mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &enabled}); err != nil {
		t.Fatalf("enable: %v", err)
	}

	sess, err := mgr.StartSession(ctx, "agent")
	if err != nil {
		t.Fatalf("StartSession: %v", err)
	}
	if sess.State != StateRunning || sess.LeaseOwner != LeaseAgent {
		t.Fatalf("unexpected initial session: %+v", sess)
	}
	if mgr.ActiveCount() != 1 {
		t.Fatalf("expected ActiveCount=1, got %d", mgr.ActiveCount())
	}

	// Agent click succeeds and emits thumbnail.
	evt, err := mgr.ExecuteInput(ctx, "agent", InputRequest{Kind: "click", X: 500, Y: 500})
	if err != nil {
		t.Fatalf("agent click: %v", err)
	}
	if evt.ThumbnailBase64 == "" {
		t.Fatal("expected red-dot thumbnail on click event")
	}

	// Agent requests takeover -> agent blocked, user allowed.
	if _, err := mgr.RequestTakeover("2FA required"); err != nil {
		t.Fatalf("RequestTakeover: %v", err)
	}
	if _, err := mgr.ExecuteInput(ctx, "agent", InputRequest{Kind: "click", X: 100, Y: 100}); !errors.Is(err, ErrTakeoverActive) {
		t.Fatalf("expected ErrTakeoverActive, got %v", err)
	}
	if _, err := mgr.ExecuteInput(ctx, "user", InputRequest{Kind: "type", Text: "123456"}); err != nil {
		t.Fatalf("user input during takeover should pass: %v", err)
	}

	// Hand back -> agent allowed again.
	if _, err := mgr.SetTakeover(false, ""); err != nil {
		t.Fatalf("hand back: %v", err)
	}
	if _, err := mgr.ExecuteInput(ctx, "agent", InputRequest{Kind: "key", Keys: "Return"}); err != nil {
		t.Fatalf("agent key after hand back: %v", err)
	}

	// Panic stop freeze blocks both agent and user, drops ActiveCount to 0.
	if _, err := mgr.PanicStop(ctx, false); err != nil {
		t.Fatalf("PanicStop freeze: %v", err)
	}
	if mgr.ActiveCount() != 0 {
		t.Fatalf("expected ActiveCount=0 when frozen, got %d", mgr.ActiveCount())
	}
	if _, err := mgr.ExecuteInput(ctx, "agent", InputRequest{Kind: "click", X: 10, Y: 10}); !errors.Is(err, ErrFrozen) {
		t.Fatalf("expected ErrFrozen for agent, got %v", err)
	}
	if _, err := mgr.ExecuteInput(ctx, "user", InputRequest{Kind: "click", X: 10, Y: 10}); !errors.Is(err, ErrFrozen) {
		t.Fatalf("expected ErrFrozen for user, got %v", err)
	}

	// Disabling stops active sandbox immediately.
	disabled := false
	if _, err := mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &disabled}); err != nil {
		t.Fatalf("disable: %v", err)
	}
	if !fb.lastHandle.closed {
		t.Fatal("expected disabling config to terminate live sandbox")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) == 0 {
		t.Fatal("expected emitted events")
	}
}

func TestManagerFrameStreamRespectsPauseAndBackpressure(t *testing.T) {
	dir := t.TempDir()
	fb := &fakeBackend{ready: true}
	var frames atomic.Int64
	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  fb,
		Emit: func(method string, _ any) {
			if method == "computer/frame" {
				frames.Add(1)
			}
		},
	})
	defer mgr.Close()

	ctx := context.Background()
	en := true
	fps := 5
	_, _ = mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en, StreamMaxFPS: &fps, StreamIdleFPS: &fps})
	if _, err := mgr.StartSession(ctx, "agent"); err != nil {
		t.Fatal(err)
	}

	// No viewer -> zero frames captured.
	time.Sleep(150 * time.Millisecond)
	if frames.Load() != 0 {
		t.Fatalf("expected 0 frames with no viewer, got %d", frames.Load())
	}

	// Watching -> at least one frame arrives quickly.
	mgr.SetStream(true, false)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && frames.Load() == 0 {
		time.Sleep(25 * time.Millisecond)
	}
	if frames.Load() == 0 {
		t.Fatal("expected frame emission while watching")
	}

	// Pausing stops capture immediately.
	mgr.SetStream(false, true)
	time.Sleep(100 * time.Millisecond)
	before := fb.lastHandle.frameTick.Load()
	time.Sleep(350 * time.Millisecond)
	if after := fb.lastHandle.frameTick.Load(); after != before {
		t.Fatalf("expected no captures after pause, before=%d after=%d", before, after)
	}
}

func TestManagerLaunchAppExtendsBurstWithoutShrinking(t *testing.T) {
	dir := t.TempDir()
	fb := &fakeBackend{ready: true}
	mgr := NewManager(ManagerOptions{
		StateDir: dir,
		Backend:  fb,
	})
	defer mgr.Close()

	base := time.Unix(1_700_000_000, 0)
	var nowNano atomic.Int64
	nowNano.Store(base.UnixNano())
	mgr.mu.Lock()
	mgr.nowFn = func() time.Time { return time.Unix(0, nowNano.Load()) }
	mgr.mu.Unlock()

	ctx := context.Background()
	en := true
	if _, err := mgr.UpdateConfig(ctx, ConfigPatch{Enabled: &en}); err != nil {
		t.Fatalf("enable: %v", err)
	}
	if _, err := mgr.StartSession(ctx, "agent"); err != nil {
		t.Fatalf("StartSession: %v", err)
	}

	if _, err := mgr.LaunchApp(ctx, "agent", LaunchAppRequest{Preset: "browser"}); err != nil {
		t.Fatalf("LaunchApp: %v", err)
	}
	wantLaunch := base.Add(launchBurstDuration)
	mgr.mu.Lock()
	got := mgr.burstUntil
	mgr.mu.Unlock()
	if !got.Equal(wantLaunch) {
		t.Fatalf("expected burstUntil=%v after LaunchApp, got %v", wantLaunch, got)
	}

	// Shorter action burst inside the launch window must not truncate burstUntil.
	nowNano.Store(base.Add(time.Second).UnixNano())
	mgr.bumpBurst()
	mgr.mu.Lock()
	got = mgr.burstUntil
	mgr.mu.Unlock()
	if !got.Equal(wantLaunch) {
		t.Fatalf("expected shorter bumpBurst not to shrink burstUntil=%v, got %v", wantLaunch, got)
	}

	// Action burst extending past the launch window advances burstUntil.
	later := base.Add(launchBurstDuration)
	nowNano.Store(later.UnixNano())
	mgr.bumpBurst()
	wantLater := later.Add(actionBurstDuration)
	mgr.mu.Lock()
	got = mgr.burstUntil
	mgr.mu.Unlock()
	if !got.Equal(wantLater) {
		t.Fatalf("expected burstUntil=%v after later bumpBurst, got %v", wantLater, got)
	}
}
