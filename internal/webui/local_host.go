package webui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/supervisor"
)

const (
	localHostStartTimeout   = 25 * time.Second
	localHostStopTimeout    = 6 * time.Second
	maxLocalHostStderrBytes = 1024
	maxLocalHostLogRead     = 64 * 1024
	defaultLocalHostLogTail = 120
	minLocalHostLogTail     = 10
	maxLocalHostLogTail     = 400
)

// LocalHostStarter launches a local modex-host supervisor for the desktop app.
type LocalHostStarter func(ctx context.Context, workspace, stateDir string) error

// LocalHostStopper stops the running local modex-host supervisor gracefully.
type LocalHostStopper func(ctx context.Context, stateDir string) error

// LocalHostLogReader reads bounded, sanitized tail lines from local host logs.
type LocalHostLogReader func(ctx context.Context, stateDir string, maxLines int) ([]string, string, error)

// LocalHostStatus reports bundled/installed local host availability, runtime info, and lifecycle state.
type LocalHostStatus struct {
	Available     bool   `json:"available"`
	BinaryKind    string `json:"binary_kind,omitempty"`
	BinaryPath    string `json:"binary_path,omitempty"`
	Running       bool   `json:"running"`
	PID           int    `json:"pid,omitempty"`
	Instance      string `json:"instance,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	StateDir      string `json:"state_dir,omitempty"`
	Starting      bool   `json:"starting"`
	Stopping      bool   `json:"stopping"`
	AutoAttempted bool   `json:"auto_attempted"`
	LastError     string `json:"last_error,omitempty"`
}

var (
	redactBearerRe = regexp.MustCompile(`(?i)\b(bearer)\s+[A-Za-z0-9._~+/=-]+`)
	redactTokenKV  = regexp.MustCompile(`(?i)\b(token|access_token|refresh_token|api_key)\s*[:=]\s*["']?[A-Za-z0-9._~+/=-]+["']?`)
)

type boundedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	rem := b.max - b.buf.Len()
	if rem > 0 {
		if len(p) <= rem {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:rem])
		}
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string {
	return strings.TrimSpace(b.buf.String())
}

func isRegularFile(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func resolveLocalHostBinary() (string, string) {
	hostName := "modex-host"
	bundledName := "modex-desktop-host"
	if runtime.GOOS == "windows" {
		hostName += ".exe"
		bundledName += ".exe"
	}

	if envBin := strings.TrimSpace(os.Getenv("MODEX_HOST_BINARY")); envBin != "" {
		if isRegularFile(envBin) {
			return envBin, "override"
		}
	}

	if exe, err := os.Executable(); err == nil {
		if resolved, symErr := filepath.EvalSymlinks(exe); symErr == nil {
			exe = resolved
		}
		exeDir := filepath.Dir(exe)
		bundled := filepath.Join(exeDir, bundledName)
		if isRegularFile(bundled) {
			return bundled, "bundled"
		}
		sibling := filepath.Join(exeDir, hostName)
		if isRegularFile(sibling) {
			return sibling, "installed"
		}
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		localBin := filepath.Join(home, ".local", "bin", hostName)
		if isRegularFile(localBin) {
			return localBin, "installed"
		}
	}

	if runtime.GOOS == "darwin" {
		for _, candidate := range []string{
			filepath.Join("/opt/homebrew/bin", hostName),
			filepath.Join("/usr/local/bin", hostName),
		} {
			if isRegularFile(candidate) {
				return candidate, "installed"
			}
		}
	}

	if looked, err := exec.LookPath(hostName); err == nil && isRegularFile(looked) {
		return looked, "installed"
	}
	return "", ""
}

func isUnsafeLocalWorkspace(dir string) bool {
	clean := filepath.Clean(dir)
	if clean == "" || clean == "." {
		return true
	}
	if filepath.Dir(clean) == clean {
		return true
	}
	if runtime.GOOS == "windows" {
		lower := strings.ToLower(clean)
		if winDir := strings.TrimSpace(os.Getenv("WINDIR")); winDir != "" {
			winLower := strings.ToLower(filepath.Clean(winDir))
			if lower == winLower || strings.HasPrefix(lower, winLower+`\`) {
				return true
			}
		}
	}
	return false
}

func resolveSafeLocalHostWorkspace(preferred string) string {
	if trimmed := strings.TrimSpace(preferred); trimmed != "" {
		if abs, err := filepath.Abs(trimmed); err == nil && !isUnsafeLocalWorkspace(abs) {
			if info, statErr := os.Stat(abs); statErr == nil && info.IsDir() {
				return filepath.Clean(abs)
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		docsModex := filepath.Join(home, "Documents", "Modex")
		if mkErr := os.MkdirAll(docsModex, 0o755); mkErr == nil {
			return docsModex
		}
		if info, statErr := os.Stat(home); statErr == nil && info.IsDir() {
			return home
		}
	}
	return preferred
}

func defaultLocalHostStarter(binPath string) LocalHostStarter {
	return func(ctx context.Context, workspace, stateDir string) error {
		if binPath == "" {
			return errors.New("local modex-host binary is unavailable")
		}
		safeWS := resolveSafeLocalHostWorkspace(workspace)
		cmd := exec.CommandContext(ctx, binPath, "--background", "--workspace", safeWS, "--state-dir", stateDir)
		cmd.Dir = safeWS
		configureLocalHostCommand(cmd)
		stderr := &boundedBuffer{max: maxLocalHostStderrBytes}
		cmd.Stderr = stderr
		cmd.Stdin = nil
		cmd.Stdout = nil
		if err := cmd.Run(); err != nil {
			msg := stderr.String()
			if msg != "" {
				return fmt.Errorf("failed starting local modex-host: %s", msg)
			}
			return fmt.Errorf("failed starting local modex-host: %w", err)
		}
		return nil
	}
}

func defaultLocalHostStopper(ctx context.Context, stateDir string) error {
	ep, err := supervisor.ReadEndpoint(stateDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if _, err := supervisor.ControlHello(ep, supervisor.Hello{Stop: true}, 5*time.Second); err != nil {
		// If the endpoint disappeared or refused connection concurrently, treat as already stopped.
		if _, readErr := supervisor.ReadEndpoint(stateDir); errors.Is(readErr, os.ErrNotExist) {
			return nil
		}
		return err
	}
	deadline := time.Now().Add(localHostStopTimeout)
	for time.Now().Before(deadline) {
		if _, readErr := supervisor.ReadEndpoint(stateDir); errors.Is(readErr, os.ErrNotExist) {
			return nil
		}
		if conn, dialErr := net.DialTimeout("tcp4", ep.Address, 150*time.Millisecond); dialErr != nil {
			return nil
		} else {
			_ = conn.Close()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
	return errors.New("timed out waiting for local modex-host to stop")
}

func clampLogLines(raw int) int {
	if raw <= 0 {
		return defaultLocalHostLogTail
	}
	if raw < minLocalHostLogTail {
		return minLocalHostLogTail
	}
	if raw > maxLocalHostLogTail {
		return maxLocalHostLogTail
	}
	return raw
}

func sanitizeLogLine(raw string) string {
	cleaned := notify.SanitizeText(raw, 400, false)
	cleaned = redactBearerRe.ReplaceAllString(cleaned, "${1} [REDACTED]")
	cleaned = redactTokenKV.ReplaceAllString(cleaned, "${1}=[REDACTED]")
	return cleaned
}

func readTailLinesFromFile(path string, maxLines int) ([]string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, errors.New("local host log path must be a regular non-symlink file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	size := info.Size()
	start := int64(0)
	if size > maxLocalHostLogRead {
		start = size - maxLocalHostLogRead
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return nil, err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLocalHostLogRead))
	if err != nil {
		return nil, err
	}
	raw := strings.ReplaceAll(string(data), "\r\n", "\n")
	raw = strings.TrimRight(raw, "\n")
	if raw == "" {
		return []string{}, nil
	}
	parts := strings.Split(raw, "\n")
	if start > 0 && len(parts) > 1 {
		// Drop partial first line after seeking into the middle of the file.
		parts = parts[1:]
	}
	if len(parts) > maxLines {
		parts = parts[len(parts)-maxLines:]
	}
	out := make([]string, 0, len(parts))
	for _, ln := range parts {
		if s := sanitizeLogLine(ln); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func defaultLocalHostLogReader(ctx context.Context, stateDir string, maxLines int) ([]string, string, error) {
	limit := clampLogLines(maxLines)
	logPath := filepath.Join(stateDir, "local-host.log")
	lines, err := readTailLinesFromFile(logPath, limit)
	if err == nil && len(lines) > 0 {
		return lines, "local-host.log", nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, "local-host.log", err
	}

	if runtime.GOOS == "linux" {
		if journalctl, lookErr := exec.LookPath("journalctl"); lookErr == nil {
			jCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			cmd := exec.CommandContext(
				jCtx,
				journalctl,
				"--user",
				"-u", "dev.modex.host.service",
				"-n", strconv.Itoa(limit),
				"--no-pager",
				"--output=short-iso",
			)
			out, jErr := cmd.Output()
			if jErr == nil {
				raw := strings.TrimRight(strings.ReplaceAll(string(out), "\r\n", "\n"), "\n")
				if raw != "" {
					parts := strings.Split(raw, "\n")
					if len(parts) > limit {
						parts = parts[len(parts)-limit:]
					}
					sanitized := make([]string, 0, len(parts))
					for _, ln := range parts {
						if s := sanitizeLogLine(ln); s != "" {
							sanitized = append(sanitized, s)
						}
					}
					return sanitized, "systemd", nil
				}
			}
		}
	}

	return []string{}, "none", nil
}

func sanitizeLocalHostError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.TrimSpace(err.Error())
	var b strings.Builder
	b.Grow(len(msg))
	for _, r := range msg {
		if r == '\r' || r == '\n' || r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
		if b.Len() >= 240 {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

func (s *Server) localHostStatusLockedHub(activeLocal, hubLive bool) LocalHostStatus {
	s.localHostMu.Lock()
	st := LocalHostStatus{
		Available:     s.localHostStarter != nil,
		BinaryKind:    s.localHostBinKind,
		BinaryPath:    s.localHostBinPath,
		StateDir:      s.stateDir,
		Starting:      s.localHostStarting,
		Stopping:      s.localHostStopping,
		AutoAttempted: s.localHostAutoAttempted,
		LastError:     s.localHostLastErr,
	}
	s.localHostMu.Unlock()

	if ep, err := supervisor.ReadEndpoint(s.stateDir); err == nil {
		// Never expose ep.Token over the HTTP status endpoint.
		st.Running = true
		st.PID = ep.PID
		st.Instance = ep.Instance
		st.Workspace = ep.Workspace
	}
	if activeLocal && hubLive {
		st.Running = true
	}
	return st
}

func (s *Server) localHostStatusSnapshot() LocalHostStatus {
	s.hubMu.RLock()
	activeLocal := s.activeHostID == "" || s.activeHostID == remotehub.LocalProfileID
	hubLive := s.hub != nil
	s.hubMu.RUnlock()
	return s.localHostStatusLockedHub(activeLocal, hubLive)
}

func (s *Server) clearLocalHostError() {
	s.localHostMu.Lock()
	s.localHostLastErr = ""
	s.localHostMu.Unlock()
}

func (s *Server) wakeHubLoop() {
	select {
	case s.hostWakeCh <- struct{}{}:
	default:
	}
}

func (s *Server) broadcastLocalHostHubStatus() {
	st := s.localHostStatusSnapshot()
	s.hubMu.RLock()
	connected := s.hub != nil
	hubErr := s.hubErr
	hostID := s.activeHostID
	hostName := s.activeHostName
	hostTransport := s.activeTransport
	s.hubMu.RUnlock()
	if hostID != "" && hostID != remotehub.LocalProfileID {
		return
	}
	s.broadcastWS(mustMarshalJSON(map[string]any{
		"type":                 "hub_status",
		"connected":            connected,
		"reconnecting":         !connected,
		"error":                hubErr,
		"host_id":              hostID,
		"host_name":            hostName,
		"host_transport":       hostTransport,
		"local_host_available": st.Available,
		"local_host_starting":  st.Starting,
		"local_host_error":     st.LastError,
	}), false)
}

func (s *Server) disconnectLocalHub() {
	s.hubMu.Lock()
	isLocal := s.activeHostID == "" || s.activeHostID == remotehub.LocalProfileID
	if !isLocal {
		s.hubMu.Unlock()
		return
	}
	dialCancel := s.dialCancel
	s.dialCancel = nil
	hub := s.hub
	s.hub = nil
	s.hubMu.Unlock()
	if dialCancel != nil {
		dialCancel()
	}
	if hub != nil {
		_ = hub.Close()
	}
}

func (s *Server) stopLocalHostSync(ctx context.Context) error {
	s.localHostMu.Lock()
	if s.localHostStopping {
		s.localHostMu.Unlock()
		return errors.New("local host stop already in progress")
	}
	stopper := s.localHostStopper
	if stopper == nil {
		stopper = defaultLocalHostStopper
	}
	s.localHostStopping = true
	s.localHostAutoAttempted = true
	s.localHostLastErr = ""
	s.localHostMu.Unlock()

	s.broadcastLocalHostHubStatus()

	stopCtx, cancel := context.WithTimeout(ctx, localHostStopTimeout+2*time.Second)
	defer cancel()
	err := stopper(stopCtx, s.stateDir)

	s.localHostMu.Lock()
	s.localHostStopping = false
	if err != nil {
		s.localHostLastErr = sanitizeLocalHostError(err)
	} else {
		s.localHostLastErr = ""
	}
	s.localHostMu.Unlock()

	if err == nil {
		s.disconnectLocalHub()
	}
	s.broadcastLocalHostHubStatus()
	return err
}

func (s *Server) startLocalHostAsync(manual bool) bool {
	s.localHostMu.Lock()
	starter := s.localHostStarter
	if starter == nil || s.localHostStarting || s.localHostStopping {
		s.localHostMu.Unlock()
		return false
	}
	if !manual {
		if !s.autoStartLocalHost || s.localHostAutoAttempted {
			s.localHostMu.Unlock()
			return false
		}
		s.localHostAutoAttempted = true
	}
	s.localHostStarting = true
	s.localHostLastErr = ""
	s.localHostMu.Unlock()

	s.broadcastLocalHostHubStatus()

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		startCtx, cancel := context.WithTimeout(s.ctx, localHostStartTimeout)
		defer cancel()
		err := starter(startCtx, s.workspace, s.stateDir)

		s.localHostMu.Lock()
		s.localHostStarting = false
		if err != nil {
			s.localHostLastErr = sanitizeLocalHostError(err)
		} else {
			s.localHostLastErr = ""
		}
		s.localHostMu.Unlock()

		s.broadcastLocalHostHubStatus()
		s.wakeHubLoop()
	}()
	return true
}

func (s *Server) handleLocalHostStatus(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.localHostStatusSnapshot())
}

func (s *Server) handleStartLocalHost(w http.ResponseWriter, _ *http.Request) {
	s.hubMu.RLock()
	activeHost := s.activeHostID
	s.hubMu.RUnlock()
	if activeHost != "" && activeHost != remotehub.LocalProfileID {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "Switch active host back to This computer before starting the local host.",
			"status": s.localHostStatusSnapshot(),
		})
		return
	}
	st := s.localHostStatusSnapshot()
	if !st.Available {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":  "Local modex-host binary was not found.",
			"status": st,
		})
		return
	}
	s.startLocalHostAsync(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"started": true,
		"status":  s.localHostStatusSnapshot(),
	})
}

func (s *Server) handleStopLocalHost(w http.ResponseWriter, r *http.Request) {
	s.hubMu.RLock()
	activeHost := s.activeHostID
	s.hubMu.RUnlock()
	if activeHost != "" && activeHost != remotehub.LocalProfileID {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "Switch active host back to This computer before stopping the local host.",
			"status": s.localHostStatusSnapshot(),
		})
		return
	}
	if err := s.stopLocalHostSync(r.Context()); err != nil {
		statusCode := http.StatusInternalServerError
		if strings.Contains(err.Error(), "already in progress") {
			statusCode = http.StatusConflict
		}
		writeJSON(w, statusCode, map[string]any{
			"error":  sanitizeLocalHostError(err),
			"status": s.localHostStatusSnapshot(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"stopped": true,
		"status":  s.localHostStatusSnapshot(),
	})
}

func (s *Server) handleRestartLocalHost(w http.ResponseWriter, r *http.Request) {
	s.hubMu.RLock()
	activeHost := s.activeHostID
	s.hubMu.RUnlock()
	if activeHost != "" && activeHost != remotehub.LocalProfileID {
		writeJSON(w, http.StatusConflict, map[string]any{
			"error":  "Switch active host back to This computer before restarting the local host.",
			"status": s.localHostStatusSnapshot(),
		})
		return
	}
	st := s.localHostStatusSnapshot()
	if !st.Available {
		writeJSON(w, http.StatusNotFound, map[string]any{
			"error":  "Local modex-host binary was not found.",
			"status": st,
		})
		return
	}
	if st.Running {
		if err := s.stopLocalHostSync(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{
				"error":  sanitizeLocalHostError(err),
				"status": s.localHostStatusSnapshot(),
			})
			return
		}
	}
	s.startLocalHostAsync(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"restarted": true,
		"status":    s.localHostStatusSnapshot(),
	})
}

func (s *Server) handleLocalHostLogs(w http.ResponseWriter, r *http.Request) {
	maxLines := defaultLocalHostLogTail
	if raw := strings.TrimSpace(r.URL.Query().Get("lines")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			maxLines = n
		}
	}
	reader := s.localHostLogReader
	if reader == nil {
		reader = defaultLocalHostLogReader
	}
	lines, source, err := reader(r.Context(), s.stateDir, clampLogLines(maxLines))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{
			"error":     sanitizeLocalHostError(err),
			"lines":     []string{},
			"source":    source,
			"state_dir": s.stateDir,
		})
		return
	}
	if lines == nil {
		lines = []string{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines":     lines,
		"source":    source,
		"state_dir": s.stateDir,
	})
}
