//go:build linux

package computeruse

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/warmdev/modex/internal/procgroup"
)

const (
	sessionSubdirName  = "computeruse"
	metaFileName       = "meta.json"
	minVirtualDisplay  = 99
	maxVirtualDisplay  = 199
	maxVisibleWindows  = 24
	maxScrollRepeat    = 20
	xvfbReadyTimeout   = 4 * time.Second
	atspiQueryTimeout  = 1500 * time.Millisecond
)

type linuxBackend struct{}

func NewDefaultBackend() Backend {
	return linuxBackend{}
}

type sessionMeta struct {
	SessionID     string `json:"session_id"`
	Display       string `json:"display"`
	PGID          int    `json:"pgid"`
	RuntimeTmpDir string `json:"runtime_tmp_dir,omitempty"`
	CreatedAt     int64  `json:"created_at"`
}

func isSafeRuntimeTmpDir(dir string) bool {
	trimmed := strings.TrimSpace(dir)
	if trimmed == "" || !filepath.IsAbs(trimmed) {
		return false
	}
	clean := filepath.Clean(trimmed)
	base := filepath.Base(clean)
	return filepath.Dir(clean) == filepath.Clean(os.TempDir()) &&
		strings.HasPrefix(base, "mcu-") &&
		len(base) > len("mcu-")
}

type limitedBuffer struct {
	mu    sync.Mutex
	limit int
	buf   []byte
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit <= 0 {
		return len(p), nil
	}
	if len(p) >= b.limit {
		b.buf = append(b.buf[:0], p[len(p)-b.limit:]...)
		return len(p), nil
	}
	overflow := len(b.buf) + len(p) - b.limit
	if overflow > 0 {
		copy(b.buf, b.buf[overflow:])
		b.buf = b.buf[:len(b.buf)-overflow]
	}
	b.buf = append(b.buf, p...)
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (linuxBackend) Diagnose(ctx context.Context) Diagnostics {
	check := func(name string, required bool, hint string) ToolCheck {
		p, err := exec.LookPath(name)
		return ToolCheck{
			Name:        name,
			Available:   err == nil && p != "",
			Path:        p,
			Required:    required,
			InstallHint: hint,
		}
	}
	xvfb := check("Xvfb", true, "Install xorg-server-xvfb / xvfb")
	xdotool := check("xdotool", true, "Install xdotool")
	maim := check("maim", false, "Install maim (preferred fast X11 capture)")
	imImport := check("import", false, "Install imagemagick (fallback X11 capture)")
	xclip := check("xclip", false, "Install xclip (sandbox clipboard sync)")
	i3 := check("i3", false, "Install i3 (optional window manager for virtual sandbox)")
	niri := check("niri", false, "Optional for M3 real Wayland live peek")
	grim := check("grim", false, "Optional for M3 real Wayland live peek")

	atspi := ToolCheck{
		Name:        "at-spi",
		Required:    false,
		InstallHint: "Install python3-gobject / python-gobject and at-spi2-core",
	}
	if py, err := exec.LookPath("python3"); err == nil {
		pctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		cmd := exec.CommandContext(pctx, py, "-c", "import gi; gi.require_version('Atspi', '2.0'); from gi.repository import Atspi")
		if err := cmd.Run(); err == nil {
			atspi.Available = true
			atspi.Path = py
		}
		cancel()
	}

	tools := []ToolCheck{xvfb, xdotool, maim, imImport, xclip, i3, atspi, niri, grim}
	var missing []string
	if !xvfb.Available {
		missing = append(missing, "Xvfb")
	}
	if !xdotool.Available {
		missing = append(missing, "xdotool")
	}
	if !maim.Available && !imImport.Available {
		missing = append(missing, "maim or import")
	}
	ready := len(missing) == 0
	reason := ""
	if !ready {
		reason = "Missing required tools: " + strings.Join(missing, ", ")
	}
	return Diagnostics{
		OS:     runtime.GOOS,
		Ready:  ready,
		Reason: reason,
		Tools:  tools,
	}
}

func (linuxBackend) CleanupStale(stateDir string) {
	if strings.TrimSpace(stateDir) == "" {
		return
	}
	base := filepath.Join(stateDir, sessionSubdirName)
	entries, err := os.ReadDir(base)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(base, ent.Name())
		metaPath := filepath.Join(dir, metaFileName)
		if data, err := os.ReadFile(metaPath); err == nil {
			var meta sessionMeta
			if json.Unmarshal(data, &meta) == nil {
				if meta.PGID > 0 && pidCmdlineContains(meta.PGID, "Xvfb") {
					procgroup.TerminateRemaining(meta.PGID, 500*time.Millisecond)
				}
				if isSafeRuntimeTmpDir(meta.RuntimeTmpDir) {
					_ = os.RemoveAll(meta.RuntimeTmpDir)
				}
			}
		}
		_ = os.RemoveAll(dir)
	}
}

func pidCmdlineContains(pid int, needle string) bool {
	if pid <= 0 {
		return false
	}
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil {
		return false
	}
	return bytes.Contains(data, []byte(needle))
}

func (linuxBackend) StartVirtual(ctx context.Context, opts VirtualStartOptions) (VirtualHandle, error) {
	if opts.Width <= 0 {
		opts.Width = DefaultWidth
	}
	if opts.Height <= 0 {
		opts.Height = DefaultHeight
	}
	xvfbBin, err := exec.LookPath("Xvfb")
	if err != nil {
		return nil, errors.New("Xvfb is not installed")
	}
	if _, err := exec.LookPath("xdotool"); err != nil {
		return nil, errors.New("xdotool is not installed")
	}
	captureTool := ""
	if p, err := exec.LookPath("maim"); err == nil {
		captureTool = p
	} else if p, err := exec.LookPath("import"); err == nil {
		captureTool = p
	} else {
		return nil, errors.New("neither maim nor import is installed for X11 screen capture")
	}
	xclipBin, _ := exec.LookPath("xclip")
	i3Bin, _ := exec.LookPath("i3")
	ffmpegBin, _ := exec.LookPath("ffmpeg")

	dispNum, err := allocateDisplay()
	if err != nil {
		return nil, err
	}
	display := fmt.Sprintf(":%d", dispNum)

	sessionDir := filepath.Join(opts.StateDir, sessionSubdirName, opts.SessionID)
	runtimeTmpDir, err := os.MkdirTemp(os.TempDir(), "mcu-")
	if err != nil {
		return nil, fmt.Errorf("create runtime tmp dir: %w", err)
	}
	cleanupDirs := func() {
		_ = os.RemoveAll(sessionDir)
		if isSafeRuntimeTmpDir(runtimeTmpDir) {
			_ = os.RemoveAll(runtimeTmpDir)
		}
	}
	for _, sub := range []string{"", "home", "config", "cache", "tmp", "browser-profile"} {
		target := filepath.Join(sessionDir, sub)
		if err := os.MkdirAll(target, 0o700); err != nil {
			cleanupDirs()
			return nil, fmt.Errorf("create sandbox dir: %w", err)
		}
	}

	xauthPath := filepath.Join(sessionDir, "Xauthority")
	if err := writeXAuthorityCookie(xauthPath, strconv.Itoa(dispNum)); err != nil {
		cleanupDirs()
		return nil, fmt.Errorf("create Xauthority: %w", err)
	}

	geom := fmt.Sprintf("%dx%dx24", opts.Width, opts.Height)
	xvfbCmd := exec.Command(xvfbBin, display, "-screen", "0", geom, "-nolisten", "tcp", "-noreset", "-auth", xauthPath)
	xvfbCmd.Env = minimalBaseEnv(sessionDir, runtimeTmpDir)
	xvfbCmd.Stdout = io.Discard
	xvfbCmd.Stderr = io.Discard
	procgroup.Configure(xvfbCmd)
	if err := xvfbCmd.Start(); err != nil {
		cleanupDirs()
		return nil, fmt.Errorf("start Xvfb: %w", err)
	}
	xvfbPGID := procgroup.PGID(xvfbCmd)

	h := &linuxVirtualHandle{
		sessionID:     opts.SessionID,
		sessionDir:    sessionDir,
		runtimeTmpDir: runtimeTmpDir,
		workspace:     opts.Workspace,
		display:       display,
		dispNum:       dispNum,
		xauthPath:     xauthPath,
		width:         opts.Width,
		height:        opts.Height,
		captureTool:   captureTool,
		captureKind:   filepath.Base(captureTool),
		xclipBin:      xclipBin,
		ffmpegBin:     ffmpegBin,
		xvfbCmd:       xvfbCmd,
		xvfbPGID:      xvfbPGID,
		xvfbDone:      make(chan struct{}),
		wmName:        "frameless",
	}
	go func() {
		_ = xvfbCmd.Wait()
		h.mu.Lock()
		h.xvfbExited = true
		h.mu.Unlock()
		close(h.xvfbDone)
	}()

	meta := sessionMeta{
		SessionID:     opts.SessionID,
		Display:       display,
		PGID:          xvfbPGID,
		RuntimeTmpDir: runtimeTmpDir,
		CreatedAt:     time.Now().Unix(),
	}
	if raw, err := json.Marshal(meta); err == nil {
		_ = os.WriteFile(filepath.Join(sessionDir, metaFileName), raw, 0o600)
	}

	if err := waitDisplayReady(ctx, h, xvfbReadyTimeout); err != nil {
		_ = h.Close()
		return nil, err
	}

	// Paint a clean Catppuccin Mocha grid wallpaper so empty sandboxes never look pitch-black.
	wallpaperPath := filepath.Join(sessionDir, "wallpaper.png")
	if err := writeWallpaperPNG(wallpaperPath, opts.Width, opts.Height); err == nil {
		if feh, err := exec.LookPath("feh"); err == nil {
			rctx, cancel := context.WithTimeout(ctx, 2*time.Second)
			c := exec.CommandContext(rctx, feh, "--no-fehbg", "--bg-fill", wallpaperPath)
			c.Env = h.sandboxEnv()
			_ = c.Run()
			cancel()
		} else if xsetroot, err := exec.LookPath("xsetroot"); err == nil {
			rctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
			c := exec.CommandContext(rctx, xsetroot, "-solid", "#1e1e2e")
			c.Env = h.sandboxEnv()
			_ = c.Run()
			cancel()
		}
	}

	if opts.UseWindowManager && i3Bin != "" {
		i3Conf := filepath.Join(sessionDir, "i3.conf")
		confLines := []string{
			"font pango:monospace 9",
			"default_border pixel 1",
			"default_floating_border pixel 1",
			"hide_edge_borders smart",
			"focus_follows_mouse no",
			"workspace_layout default",
			"client.focused #89b4fa #1e1e2e #cdd6f4 #89b4fa #89b4fa",
			"client.unfocused #313244 #181825 #a6adc8 #313244 #313244",
		}
		if _, err := exec.LookPath("i3bar"); err == nil {
			confLines = append(confLines,
				"bar {",
				"  position bottom",
				"  colors {",
				"    background #181825",
				"    statusline #cdd6f4",
				"    separator #45475a",
				"    focused_workspace #89b4fa #89b4fa #11111b",
				"    inactive_workspace #313244 #181825 #a6adc8",
				"  }",
				"}",
			)
		}
		confLines = append(confLines, "")
		if err := os.WriteFile(i3Conf, []byte(strings.Join(confLines, "\n")), 0o600); err == nil {
			i3Cmd := exec.Command(i3Bin, "-c", i3Conf)
			i3Cmd.Env = h.sandboxEnv()
			i3Cmd.Stdout = io.Discard
			i3Cmd.Stderr = io.Discard
			procgroup.Configure(i3Cmd)
			if err := i3Cmd.Start(); err == nil {
				h.wmName = "i3"
				h.trackCmd(i3Cmd)
			}
		}
	}

	// Give feh/i3bar a brief beat to paint before returning so the first frame is visibly rendered.
	time.Sleep(250 * time.Millisecond)

	return h, nil
}

func writeWallpaperPNG(path string, width, height int) error {
	if width <= 0 {
		width = DefaultWidth
	}
	if height <= 0 {
		height = DefaultHeight
	}
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	cx := float64(width) * 0.5
	cy := float64(height) * 0.35
	maxR := float64(width) * 0.72
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			d := (dx*dx + dy*dy) / (maxR * maxR)
			if d > 1 {
				d = 1
			}
			// Soft radial Catppuccin Mocha base (#1e1e2e -> subtle blue-slate glow #2a2f4a).
			glow := 1.0 - d
			r := uint8(26 + 18*glow)
			g := uint8(26 + 22*glow)
			b := uint8(42 + 34*glow)
			if x%64 == 0 || y%64 == 0 {
				r = uint8(minInt(255, int(r)+16))
				g = uint8(minInt(255, int(g)+18))
				b = uint8(minInt(255, int(b)+24))
			}
			if y < 3 {
				r, g, b = 137, 180, 250 // subtle accent top stripe (#89b4fa)
			}
			img.SetRGBA(x, y, color.RGBA{R: r, G: g, B: b, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o600)
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func allocateDisplay() (int, error) {
	for n := minVirtualDisplay; n <= maxVirtualDisplay; n++ {
		lockPath := fmt.Sprintf("/tmp/.X%d-lock", n)
		sockPath := fmt.Sprintf("/tmp/.X11-unix/X%d", n)
		if _, err := os.Lstat(lockPath); err == nil {
			continue
		}
		if _, err := os.Lstat(sockPath); err == nil {
			continue
		}
		return n, nil
	}
	return 0, errors.New("no free virtual X11 display in :99..:199")
}

func writeXAuthorityCookie(path, displayNum string) error {
	cookie := make([]byte, 16)
	if _, err := rand.Read(cookie); err != nil {
		return err
	}
	host, err := os.Hostname()
	if err != nil || strings.TrimSpace(host) == "" {
		host = "localhost"
	}
	var buf bytes.Buffer
	writeRec := func(family uint16, addr string) {
		_ = binary.Write(&buf, binary.BigEndian, family)
		writeXAuthBytes(&buf, []byte(addr))
		writeXAuthBytes(&buf, []byte(displayNum))
		writeXAuthBytes(&buf, []byte("MIT-MAGIC-COOKIE-1"))
		writeXAuthBytes(&buf, cookie)
	}
	// FamilyLocal (256) matching hostname plus FamilyWild (0xFFFF) so local Xlib clients work reliably.
	writeRec(0x0100, host)
	writeRec(0xFFFF, "")
	return os.WriteFile(path, buf.Bytes(), 0o600)
}

func writeXAuthBytes(buf *bytes.Buffer, b []byte) {
	_ = binary.Write(buf, binary.BigEndian, uint16(len(b)))
	_, _ = buf.Write(b)
}

func waitDisplayReady(ctx context.Context, h *linuxVirtualHandle, timeout time.Duration) error {
	sockPath := fmt.Sprintf("/tmp/.X11-unix/X%d", h.dispNum)
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !h.Alive() {
			return errors.New("Xvfb exited unexpectedly during startup")
		}
		if _, err := os.Stat(sockPath); err == nil {
			pctx, cancel := context.WithTimeout(ctx, 1*time.Second)
			cmd := exec.CommandContext(pctx, "xdotool", "getdisplaygeometry")
			cmd.Env = h.sandboxEnv()
			err := cmd.Run()
			cancel()
			if err == nil {
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("timed out waiting for Xvfb display readiness")
}

type linuxVirtualHandle struct {
	sessionID     string
	sessionDir    string
	runtimeTmpDir string
	workspace     string
	display     string
	dispNum     int
	xauthPath   string
	width       int
	height      int
	captureTool string
	captureKind string
	xclipBin    string
	ffmpegBin   string
	wmName      string

	xvfbCmd  *exec.Cmd
	xvfbPGID int
	xvfbDone chan struct{}

	mu         sync.Mutex
	xvfbExited bool
	closed     bool
	pgids      []int
	clipPGID   int
	appSeq     int

	fastMu         sync.Mutex
	fastPGID       int
	fastRunning    bool
	fastStop       chan struct{}
	fastLatest     []byte
	fastLatestAt   time.Time
	fastLastReadAt time.Time
}

func minimalBaseEnv(sessionDir, runtimeTmpDir string) []string {
	pathEnv := os.Getenv("PATH")
	if pathEnv == "" {
		pathEnv = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	tmpDir := filepath.Join(sessionDir, "tmp")
	if runtimeTmpDir != "" {
		tmpDir = runtimeTmpDir
	}
	return []string{
		"PATH=" + pathEnv,
		"HOME=" + filepath.Join(sessionDir, "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(sessionDir, "config"),
		"XDG_CACHE_HOME=" + filepath.Join(sessionDir, "cache"),
		"XDG_RUNTIME_DIR=" + tmpDir,
		"TMPDIR=" + tmpDir,
		"LANG=C.UTF-8",
		"TERM=xterm-256color",
	}
}

func (h *linuxVirtualHandle) sandboxEnv() []string {
	// Strictly omit host WAYLAND_DISPLAY, NIRI_SOCKET, SWAYSOCK, I3SOCK, DBUS_SESSION_BUS_ADDRESS,
	// and host XAUTHORITY so sandboxed apps cannot leak or touch the real desktop session.
	env := minimalBaseEnv(h.sessionDir, h.runtimeTmpDir)
	return append(env,
		"DISPLAY="+h.display,
		"XAUTHORITY="+h.xauthPath,
		"NO_AT_BRIDGE=0",
		"LIBGL_ALWAYS_SOFTWARE=1",
		"GALLIUM_DRIVER=llvmpipe",
	)
}

func (h *linuxVirtualHandle) trackCmd(cmd *exec.Cmd) {
	_ = h.trackCmdWait(cmd)
}

func (h *linuxVirtualHandle) trackCmdWait(cmd *exec.Cmd) <-chan error {
	done := make(chan error, 1)
	pgid := procgroup.PGID(cmd)
	if pgid > 0 {
		h.mu.Lock()
		h.pgids = append(h.pgids, pgid)
		h.mu.Unlock()
	}
	go func() {
		done <- cmd.Wait()
		close(done)
	}()
	return done
}

func (h *linuxVirtualHandle) Display() string       { return h.display }
func (h *linuxVirtualHandle) Width() int            { return h.width }
func (h *linuxVirtualHandle) Height() int           { return h.height }
func (h *linuxVirtualHandle) WindowManager() string { return h.wmName }

func (h *linuxVirtualHandle) Alive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.closed && !h.xvfbExited
}

func (h *linuxVirtualHandle) Close() error {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return nil
	}
	h.closed = true
	pgids := append([]int(nil), h.pgids...)
	clipPGID := h.clipPGID
	xvfbPGID := h.xvfbPGID
	h.clipPGID = 0
	h.pgids = nil
	h.mu.Unlock()

	h.stopFastCapture()
	if clipPGID > 0 {
		procgroup.TerminateRemaining(clipPGID, 200*time.Millisecond)
	}
	for i := len(pgids) - 1; i >= 0; i-- {
		procgroup.TerminateRemaining(pgids[i], 400*time.Millisecond)
	}
	if xvfbPGID > 0 {
		procgroup.TerminateRemaining(xvfbPGID, 600*time.Millisecond)
	}
	select {
	case <-h.xvfbDone:
	case <-time.After(1 * time.Second):
	}
	_ = os.RemoveAll(h.sessionDir)
	if isSafeRuntimeTmpDir(h.runtimeTmpDir) {
		_ = os.RemoveAll(h.runtimeTmpDir)
	}
	return nil
}

func (h *linuxVirtualHandle) LaunchApp(ctx context.Context, req LaunchAppRequest) (AppInfo, error) {
	if !h.Alive() {
		return AppInfo{}, ErrNoSession
	}
	preset := strings.ToLower(strings.TrimSpace(req.Preset))
	if preset == "" {
		preset = "browser"
	}
	var binPath string
	var args []string
	var label string

	switch preset {
	case "browser":
		if err := ValidateAppURL(req.URL); err != nil {
			return AppInfo{}, err
		}
		profileDir := filepath.Join(h.sessionDir, "browser-profile")
		_ = os.MkdirAll(profileDir, 0o700)
		chromeCandidates := []string{
			"google-chrome-stable",
			"chromium",
			"google-chrome",
			"chromium-browser",
			"brave",
			"brave-browser",
			"/opt/google/chrome/google-chrome",
			"/opt/google/chrome/chrome",
		}
		for _, candidate := range chromeCandidates {
			var p string
			var err error
			if filepath.IsAbs(candidate) {
				if st, statErr := os.Stat(candidate); statErr == nil && !st.IsDir() {
					p = candidate
				} else {
					err = statErr
				}
			} else {
				p, err = exec.LookPath(candidate)
			}
			if err == nil && p != "" {
				binPath = p
				label = filepath.Base(p)
				args = []string{
					"--user-data-dir=" + profileDir,
					"--ozone-platform=x11",
					"--disable-gpu",
					"--no-first-run",
					"--no-default-browser-check",
					"--disable-dev-shm-usage",
					"--disable-infobars",
					fmt.Sprintf("--window-size=%d,%d", h.width, h.height),
				}
				if u := strings.TrimSpace(req.URL); u != "" {
					args = append(args, u)
				}
				break
			}
		}
		if binPath == "" {
			if p, err := exec.LookPath("firefox"); err == nil {
				binPath = p
				label = "firefox"
				args = []string{"-no-remote", "-profile", profileDir}
				if u := strings.TrimSpace(req.URL); u != "" {
					args = append(args, u)
				}
			}
		}
		if binPath == "" {
			return AppInfo{}, errors.New("no supported browser found (google-chrome-stable, chromium, google-chrome, brave, firefox)")
		}

	case "terminal":
		for _, candidate := range []string{"kitty", "xterm", "alacritty", "foot", "gnome-terminal", "konsole", "xfce4-terminal"} {
			if p, err := exec.LookPath(candidate); err == nil {
				binPath = p
				label = candidate
				if candidate == "kitty" {
					args = []string{"--override", "background=#1e1e2e", "--override", "foreground=#cdd6f4"}
				}
				break
			}
		}
		if binPath == "" {
			return AppInfo{}, errors.New("no supported terminal emulator found")
		}

	case "custom":
		exe := strings.TrimSpace(req.Executable)
		if exe == "" || strings.ContainsAny(exe, "\r\n\x00") {
			return AppInfo{}, errors.New("executable is required for custom preset")
		}
		p, err := exec.LookPath(exe)
		if err != nil {
			return AppInfo{}, fmt.Errorf("executable not found: %s", exe)
		}
		binPath = p
		label = filepath.Base(p)
		for _, a := range req.Args {
			if strings.ContainsRune(a, 0) {
				return AppInfo{}, errors.New("invalid argument")
			}
			args = append(args, a)
		}

	default:
		return AppInfo{}, fmt.Errorf("unsupported app preset: %s", preset)
	}

	cmd := exec.Command(binPath, args...)
	cmd.Env = h.sandboxEnv()
	if ws := strings.TrimSpace(req.Workspace); ws != "" && filepath.IsAbs(ws) {
		cmd.Dir = ws
	} else if h.workspace != "" && filepath.IsAbs(h.workspace) {
		cmd.Dir = h.workspace
	}
	stderrBuf := &limitedBuffer{limit: 4096}
	cmd.Stdout = io.Discard
	cmd.Stderr = stderrBuf
	procgroup.Configure(cmd)
	if err := cmd.Start(); err != nil {
		return AppInfo{}, fmt.Errorf("launch %s: %w", label, err)
	}
	waitCh := h.trackCmdWait(cmd)

	// Surface immediate startup crashes (e.g. AF_UNIX path overflow, missing libs) instead of
	// falsely reporting success while discarding stderr.
	launchTimer := time.NewTimer(400 * time.Millisecond)
	select {
	case err, ok := <-waitCh:
		launchTimer.Stop()
		if ok && err != nil {
			detail := strings.TrimSpace(stderrBuf.String())
			if detail == "" {
				detail = err.Error()
			} else if len(detail) > 360 {
				detail = detail[len(detail)-360:]
			}
			return AppInfo{}, fmt.Errorf("launch %s exited immediately: %s", label, detail)
		}
	case <-ctx.Done():
		launchTimer.Stop()
	case <-launchTimer.C:
	}

	h.mu.Lock()
	h.appSeq++
	id := fmt.Sprintf("app-%d", h.appSeq)
	h.mu.Unlock()

	return AppInfo{
		ID:         id,
		Preset:     preset,
		Executable: filepath.Base(binPath),
		Label:      label,
		PID:        cmd.Process.Pid,
		URL:        strings.TrimSpace(req.URL),
		StartedAt:  time.Now().Unix(),
	}, nil
}

func (h *linuxVirtualHandle) runXdotool(ctx context.Context, stdin io.Reader, args ...string) error {
	if !h.Alive() {
		return ErrNoSession
	}
	tctx, cancel := context.WithTimeout(ctx, toolActionTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "xdotool", args...)
	cmd.Env = h.sandboxEnv()
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return fmt.Errorf("xdotool failed: %s", msg)
		}
		return fmt.Errorf("xdotool failed: %w", err)
	}
	return nil
}

func (h *linuxVirtualHandle) Click(ctx context.Context, px, py int, button string, count int) error {
	_, btnNum, err := ValidateButton(button)
	if err != nil {
		return err
	}
	if count < 1 {
		count = 1
	}
	if count > 2 {
		count = 2
	}
	return h.runXdotool(ctx, nil,
		"mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py),
		"click", "--repeat", strconv.Itoa(count), strconv.Itoa(btnNum),
	)
}

func (h *linuxVirtualHandle) Move(ctx context.Context, px, py int) error {
	return h.runXdotool(ctx, nil, "mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py))
}

func (h *linuxVirtualHandle) Drag(ctx context.Context, x1, y1, x2, y2 int) error {
	return h.runXdotool(ctx, nil,
		"mousemove", "--sync", strconv.Itoa(x1), strconv.Itoa(y1),
		"mousedown", "1",
		"mousemove", "--sync", strconv.Itoa(x2), strconv.Itoa(y2),
		"mouseup", "1",
	)
}

func (h *linuxVirtualHandle) Type(ctx context.Context, text string) error {
	if len(text) > MaxTypeTextBytes {
		return fmt.Errorf("text exceeds %d bytes limit", MaxTypeTextBytes)
	}
	if text == "" {
		return nil
	}
	return h.runXdotool(ctx, bytes.NewReader([]byte(text)), "type", "--clearmodifiers", "--delay", "12", "--file", "-")
}

func (h *linuxVirtualHandle) Key(ctx context.Context, combo string) error {
	canon, err := ValidateKeyCombo(combo)
	if err != nil {
		return err
	}
	return h.runXdotool(ctx, nil, "key", "--clearmodifiers", canon)
}

func (h *linuxVirtualHandle) Scroll(ctx context.Context, px, py, deltaX, deltaY int) error {
	args := []string{"mousemove", "--sync", strconv.Itoa(px), strconv.Itoa(py)}
	appendWheel := func(btn string, steps int) {
		if steps <= 0 {
			return
		}
		if steps > maxScrollRepeat {
			steps = maxScrollRepeat
		}
		args = append(args, "click", "--repeat", strconv.Itoa(steps), btn)
	}
	if deltaY < 0 {
		appendWheel("4", -deltaY)
	} else if deltaY > 0 {
		appendWheel("5", deltaY)
	}
	if deltaX < 0 {
		appendWheel("6", -deltaX)
	} else if deltaX > 0 {
		appendWheel("7", deltaX)
	}
	return h.runXdotool(ctx, nil, args...)
}

func (h *linuxVirtualHandle) ClipboardGet(ctx context.Context) (string, error) {
	if !h.Alive() {
		return "", ErrNoSession
	}
	if h.xclipBin == "" {
		return "", errors.New("xclip is not installed")
	}
	tctx, cancel := context.WithTimeout(ctx, toolActionTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, h.xclipBin, "-selection", "clipboard", "-o")
	cmd.Env = h.sandboxEnv()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		return "", err
	}
	data, readErr := io.ReadAll(io.LimitReader(stdout, MaxClipboardBytes+1))
	waitErr := cmd.Wait()
	if waitErr != nil {
		// Empty clipboard exits non-zero in xclip ("Error: target STRING not available").
		return "", nil
	}
	if readErr != nil {
		return "", readErr
	}
	if len(data) > MaxClipboardBytes {
		data = data[:MaxClipboardBytes]
	}
	return string(data), nil
}

func (h *linuxVirtualHandle) ClipboardSet(ctx context.Context, text string) error {
	if !h.Alive() {
		return ErrNoSession
	}
	if h.xclipBin == "" {
		return errors.New("xclip is not installed")
	}
	if len(text) > MaxClipboardBytes {
		return fmt.Errorf("clipboard text exceeds %d bytes", MaxClipboardBytes)
	}

	// Kill any prior xclip selection owner we spawned so we never accumulate daemons.
	h.mu.Lock()
	prev := h.clipPGID
	h.clipPGID = 0
	h.mu.Unlock()
	if prev > 0 {
		procgroup.TerminateRemaining(prev, 150*time.Millisecond)
	}

	// xclip forks a selection owner inheriting stdout/stderr; redirect both to /dev/null
	// and isolate in its own process group so Wait returns immediately after stdin closes.
	tctx, cancel := context.WithTimeout(ctx, toolActionTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, h.xclipBin, "-selection", "clipboard", "-i")
	cmd.Env = h.sandboxEnv()
	cmd.Stdin = bytes.NewReader([]byte(text))
	cmd.Stdout = nil
	cmd.Stderr = nil
	procgroup.Configure(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	pgid := procgroup.PGID(cmd)
	if err := cmd.Wait(); err != nil {
		procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
		return fmt.Errorf("xclip set failed: %w", err)
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		procgroup.TerminateRemaining(pgid, 150*time.Millisecond)
		return ErrNoSession
	}
	h.clipPGID = pgid
	h.mu.Unlock()
	return nil
}

func (h *linuxVirtualHandle) CaptureImage(ctx context.Context) (image.Image, error) {
	if !h.Alive() {
		return nil, ErrNoSession
	}
	tctx, cancel := context.WithTimeout(ctx, toolActionTimeout)
	defer cancel()
	var cmd *exec.Cmd
	if h.captureKind == "maim" {
		cmd = exec.CommandContext(tctx, h.captureTool, "-f", "png")
	} else {
		cmd = exec.CommandContext(tctx, h.captureTool, "-window", "root", "png:-")
	}
	cmd.Env = h.sandboxEnv()
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return nil, fmt.Errorf("capture failed: %s", msg)
		}
		return nil, fmt.Errorf("capture failed: %w", err)
	}
	img, err := png.Decode(&stdout)
	if err != nil {
		return nil, fmt.Errorf("decode captured PNG: %w", err)
	}
	return img, nil
}

const (
	maxMJPEGBufferBytes = 2 * 1024 * 1024
	fastCaptureIdleTTL  = 5 * time.Second
)

// extractMJPEGFrames extracts complete JPEG frames (SOI 0xFF 0xD8 .. EOI 0xFF 0xD9)
// from a concatenated MJPEG byte stream while capping trailing buffer size at 2 MiB.
func extractMJPEGFrames(buf []byte) (frames [][]byte, rest []byte) {
	offset := 0
	for {
		relStart := bytes.Index(buf[offset:], []byte{0xFF, 0xD8})
		if relStart < 0 {
			return frames, nil
		}
		start := offset + relStart
		relEnd := bytes.Index(buf[start+2:], []byte{0xFF, 0xD9})
		if relEnd < 0 {
			rem := buf[start:]
			if len(rem) > maxMJPEGBufferBytes {
				return frames, nil
			}
			cp := make([]byte, len(rem))
			copy(cp, rem)
			return frames, cp
		}
		end := start + 2 + relEnd + 2
		frame := make([]byte, end-start)
		copy(frame, buf[start:end])
		frames = append(frames, frame)
		offset = end
	}
}

func (h *linuxVirtualHandle) stopFastCapture() {
	h.fastMu.Lock()
	stop := h.fastStop
	pgid := h.fastPGID
	h.fastStop = nil
	h.fastPGID = 0
	h.fastRunning = false
	h.fastMu.Unlock()
	if stop != nil {
		select {
		case <-stop:
		default:
			close(stop)
		}
	}
	if pgid > 0 {
		procgroup.TerminateRemaining(pgid, 250*time.Millisecond)
	}
}

func (h *linuxVirtualHandle) ensureFastCapture() error {
	if h.ffmpegBin == "" {
		return errors.New("ffmpeg unavailable")
	}
	h.fastMu.Lock()
	if h.fastRunning {
		h.fastLastReadAt = time.Now()
		h.fastMu.Unlock()
		return nil
	}
	stopCh := make(chan struct{})
	cmd := exec.Command(
		h.ffmpegBin,
		"-loglevel", "error",
		"-f", "x11grab",
		"-video_size", fmt.Sprintf("%dx%d", h.width, h.height),
		"-framerate", "10",
		"-i", h.display,
		"-f", "mpjpeg",
		"-q:v", "6",
		"-",
	)
	cmd.Env = h.sandboxEnv()
	cmd.Stderr = io.Discard
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		h.fastMu.Unlock()
		return err
	}
	procgroup.Configure(cmd)
	if err := cmd.Start(); err != nil {
		h.fastMu.Unlock()
		return err
	}
	pgid := procgroup.PGID(cmd)
	now := time.Now()
	h.fastPGID = pgid
	h.fastStop = stopCh
	h.fastRunning = true
	h.fastLastReadAt = now
	h.fastMu.Unlock()

	go func() {
		defer func() {
			h.fastMu.Lock()
			if h.fastStop == stopCh {
				h.fastRunning = false
				h.fastPGID = 0
				h.fastStop = nil
			}
			h.fastMu.Unlock()
			_ = stdout.Close()
			if pgid > 0 {
				procgroup.TerminateRemaining(pgid, 200*time.Millisecond)
			}
			_ = cmd.Wait()
		}()
		tmp := make([]byte, 64*1024)
		var acc []byte
		for {
			select {
			case <-stopCh:
				return
			default:
			}
			n, rerr := stdout.Read(tmp)
			if n > 0 {
				acc = append(acc, tmp[:n]...)
				if len(acc) > maxMJPEGBufferBytes {
					acc = nil
					continue
				}
				frames, rest := extractMJPEGFrames(acc)
				acc = rest
				if len(frames) > 0 {
					latest := frames[len(frames)-1]
					h.fastMu.Lock()
					idle := time.Since(h.fastLastReadAt) >= fastCaptureIdleTTL
					h.fastLatest = latest
					h.fastLatestAt = time.Now()
					h.fastMu.Unlock()
					if idle {
						return
					}
				}
			}
			if rerr != nil {
				return
			}
		}
	}()
	return nil
}

func (h *linuxVirtualHandle) CaptureFastJPEG(ctx context.Context, quality, maxBytes int) ([]byte, int, int, error) {
	if !h.Alive() {
		return nil, 0, 0, ErrNoSession
	}
	if h.ffmpegBin == "" {
		return nil, 0, 0, errors.New("ffmpeg unavailable")
	}
	reqAt := time.Now()
	if err := h.ensureFastCapture(); err != nil {
		return nil, 0, 0, err
	}
	deadline := reqAt.Add(400 * time.Millisecond)
	var jpg []byte
	for {
		h.fastMu.Lock()
		h.fastLastReadAt = time.Now()
		if len(h.fastLatest) > 0 && !h.fastLatestAt.IsZero() && time.Since(h.fastLatestAt) < 2*time.Second {
			jpg = append([]byte(nil), h.fastLatest...)
			h.fastMu.Unlock()
			break
		}
		running := h.fastRunning
		h.fastMu.Unlock()
		if !running || time.Now().After(deadline) {
			return nil, 0, 0, errors.New("ffmpeg fast capture frame timeout")
		}
		select {
		case <-ctx.Done():
			return nil, 0, 0, ctx.Err()
		case <-time.After(15 * time.Millisecond):
		}
	}
	w, ht := h.width, h.height
	if cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(jpg)); cfgErr == nil && cfg.Width > 0 && cfg.Height > 0 {
		w, ht = cfg.Width, cfg.Height
	}
	if maxBytes > 0 && len(jpg) > maxBytes {
		img, _, derr := image.Decode(bytes.NewReader(jpg))
		if derr != nil {
			return nil, 0, 0, derr
		}
		return EncodeBoundedJPEG(img, 1280, quality, maxBytes)
	}
	return jpg, w, ht, nil
}

func (h *linuxVirtualHandle) ListWindows(ctx context.Context) ([]WindowInfo, error) {
	if !h.Alive() {
		return nil, ErrNoSession
	}
	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "xdotool", "search", "--onlyvisible", "--name", ".")
	cmd.Env = h.sandboxEnv()
	out, err := cmd.Output()
	if err != nil {
		// Empty display returns exit status 1 with no visible windows.
		return []WindowInfo{}, nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	windows := make([]WindowInfo, 0, len(lines))
	for _, rawID := range lines {
		id := strings.TrimSpace(rawID)
		if id == "" || len(windows) >= maxVisibleWindows {
			continue
		}
		if _, err := strconv.Atoi(id); err != nil {
			continue
		}
		wi := WindowInfo{ID: id}
		nameCmd := exec.CommandContext(tctx, "xdotool", "getwindowname", id)
		nameCmd.Env = h.sandboxEnv()
		if nameOut, err := nameCmd.Output(); err == nil {
			wi.Title = sanitizeActionText(string(nameOut), 120)
		}
		geomCmd := exec.CommandContext(tctx, "xdotool", "getwindowgeometry", "--shell", id)
		geomCmd.Env = h.sandboxEnv()
		if geomOut, err := geomCmd.Output(); err == nil {
			for _, gl := range strings.Split(string(geomOut), "\n") {
				kv := strings.SplitN(strings.TrimSpace(gl), "=", 2)
				if len(kv) != 2 {
					continue
				}
				val, _ := strconv.Atoi(kv[1])
				switch kv[0] {
				case "X":
					wi.X = val
				case "Y":
					wi.Y = val
				case "WIDTH":
					wi.Width = val
				case "HEIGHT":
					wi.Height = val
				}
			}
		}
		windows = append(windows, wi)
	}
	return windows, nil
}

const atspiDumpScript = `
import sys
try:
    import gi
    gi.require_version('Atspi', '2.0')
    from gi.repository import Atspi
except Exception:
    sys.exit(0)
desktop = Atspi.get_desktop(0)
count = 0
max_nodes = 80
def walk(obj, depth):
    global count
    if obj is None or count >= max_nodes or depth > 6:
        return
    try:
        role = obj.get_role_name() or ""
        name = (obj.get_name() or "").strip().replace("\n", " ")[:80]
    except Exception:
        return
    if name and role in ("frame", "window", "push button", "button", "link", "entry", "text", "password text", "menu item", "page tab", "check box", "radio button", "combo box"):
        print("  " * depth + f"- [{role}] {name}")
        count += 1
    try:
        n = min(obj.get_child_count(), 25)
    except Exception:
        return
    for i in range(n):
        if count >= max_nodes:
            break
        try:
            walk(obj.get_child_at_index(i), depth + 1)
        except Exception:
            pass
for i in range(min(desktop.get_child_count(), 12)):
    walk(desktop.get_child_at_index(i), 0)
`

func (h *linuxVirtualHandle) AccessibilitySummary(ctx context.Context) (string, error) {
	if !h.Alive() {
		return "", ErrNoSession
	}
	py, err := exec.LookPath("python3")
	if err != nil {
		return "", nil
	}
	tctx, cancel := context.WithTimeout(ctx, atspiQueryTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, py, "-c", atspiDumpScript)
	cmd.Env = h.sandboxEnv()
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", nil
	}
	return truncateUTF8(strings.TrimSpace(stdout.String()), MaxAccessibilityBytes), nil
}

// Keep unused syscall import guarded cleanly if not directly referenced on some builds.
var _ = syscall.SIGTERM
