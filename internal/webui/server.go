// Package webui implements Modex's local loopback HTTP/WebSocket bridge and
// static UI asset server over modex-host's authenticated multi-client Hub.
package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/supervisor"
	"github.com/warmdev/modex/internal/version"
)

// HubConn abstracts *supervisor.HubClient so unit tests can inject fake transports.
type HubConn interface {
	Ready() supervisor.HubReady
	Call(ctx context.Context, method string, params any) (json.RawMessage, error)
	Events() <-chan supervisor.HubEvent
	Done() <-chan struct{}
	LastCursor() uint64
	Close() error
}

// Dialer dials the local modex-host supervisor Hub.
type Dialer func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error)

// Config configures a local Modex Web/Desktop bridge server instance.
type Config struct {
	ListenAddr     string
	StateDir       string
	Workspace      string
	AssetsDir      string
	DevOrigin      string
	ClientKind     string
	ExitOnStdinEOF bool
	Stdin          io.Reader
	Dialer         Dialer
}

// StartupInfo captures resolved URLs and bearer token for headless/UI callers.
type StartupInfo struct {
	URL     string `json:"url"`
	WSURL   string `json:"ws_url"`
	Token   string `json:"token"`
	Version string `json:"version"`
}

// Server serves static UI assets, attachment HTTP endpoints, and authenticated
// multiplexed WebSocket RPC/event frames backed by modex-host.
type Server struct {
	cfg            Config
	token          string
	clientID       string
	clientKind     string
	stateDir       string
	workspace      string
	hostname       string
	versionStr     string
	assetsDir      string
	devOrigin      string
	listener       net.Listener
	boundAddr      string
	boundPort      string
	allowedOrigins map[string]struct{}

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	hubMu       sync.RWMutex
	hub         HubConn
	hubReady    supervisor.HubReady
	hubErr      string
	lastCursor  uint64
	lastInst    string

	wsMu      sync.Mutex
	wsClients map[*wsClient]struct{}

	httpSrv *http.Server
}

// NewServer validates configuration, binds a strictly loopback TCP listener,
// resolves UI assets, and prepares the Hub connection manager without blocking
// if modex-host is currently offline.
func NewServer(parent context.Context, cfg Config) (*Server, error) {
	if parent == nil {
		parent = context.Background()
	}
	listenAddr := strings.TrimSpace(cfg.ListenAddr)
	if listenAddr == "" {
		listenAddr = "127.0.0.1:0"
	}
	network, host, _, err := validateLoopbackListenAddr(listenAddr)
	if err != nil {
		return nil, err
	}
	devOrigin, err := normalizeAllowedOrigin(cfg.DevOrigin)
	if err != nil {
		return nil, fmt.Errorf("invalid dev-origin: %w", err)
	}
	clientKind := strings.TrimSpace(cfg.ClientKind)
	if clientKind == "" {
		clientKind = "web"
	}
	if normalized, ok := supervisor.ValidClientKind(clientKind); !ok {
		return nil, fmt.Errorf("invalid client-kind %q", clientKind)
	} else {
		clientKind = normalized
	}

	stateDir := strings.TrimSpace(cfg.StateDir)
	if stateDir == "" {
		resolved, err := hubclient.ResolveStateDir("")
		if err != nil {
			return nil, err
		}
		stateDir = resolved
	} else {
		abs, err := filepath.Abs(stateDir)
		if err != nil {
			return nil, err
		}
		stateDir = filepath.Clean(abs)
	}

	workspace := strings.TrimSpace(cfg.Workspace)
	if workspace == "" {
		if cwd, err := os.Getwd(); err == nil {
			workspace = cwd
		}
	}
	if workspace != "" {
		if abs, err := filepath.Abs(workspace); err == nil {
			workspace = filepath.Clean(abs)
		}
	}

	dialer := cfg.Dialer
	if dialer == nil {
		dialer = func(ctx context.Context, dir string, opts supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error) {
			return hubclient.DialLocal(ctx, dir, opts)
		}
	}
	cfg.Dialer = dialer

	token, err := randomHexToken(32)
	if err != nil {
		return nil, err
	}

	ln, err := net.Listen(network, listenAddr)
	if err != nil {
		return nil, err
	}
	boundAddr := ln.Addr().String()
	_, boundPort, err := net.SplitHostPort(boundAddr)
	if err != nil {
		_ = ln.Close()
		return nil, err
	}
	// If configured as 0.0.0.0 isn't allowed, host is loopback; normalize display URL host.
	if net.ParseIP(host) == nil && strings.EqualFold(host, "localhost") {
		boundAddr = net.JoinHostPort("127.0.0.1", boundPort)
	}

	hostname, _ := os.Hostname()
	assetsDir := resolveAssetsDir(cfg.AssetsDir, workspace)

	allowedOrigins := map[string]struct{}{
		"http://127.0.0.1:" + boundPort: {},
		"http://localhost:" + boundPort: {},
		"http://[::1]:" + boundPort:     {},
		"tauri://localhost":             {},
		"http://tauri.localhost":        {},
		"https://tauri.localhost":       {},
	}
	if devOrigin != "" {
		allowedOrigins[devOrigin] = struct{}{}
	}

	ctx, cancel := context.WithCancel(parent)
	s := &Server{
		cfg:            cfg,
		token:          token,
		clientID:       hubclient.NewClientID(),
		clientKind:     clientKind,
		stateDir:       stateDir,
		workspace:      workspace,
		hostname:       hostname,
		versionStr:     version.String("modex"),
		assetsDir:      assetsDir,
		devOrigin:      devOrigin,
		listener:       ln,
		boundAddr:      boundAddr,
		boundPort:      boundPort,
		allowedOrigins: allowedOrigins,
		ctx:            ctx,
		cancel:         cancel,
		wsClients:      make(map[*wsClient]struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/info", s.requireAuth(s.handleInfo))
	mux.HandleFunc("GET /api/ws", s.handleWS)
	mux.HandleFunc("POST /api/attachments", s.requireAuth(s.handleUploadAttachment))
	mux.HandleFunc("GET /api/attachment-preview", s.requireAuth(s.handleAttachmentPreview))
	mux.HandleFunc("/", s.handleAssets)

	s.httpSrv = &http.Server{
		Handler:           s.securityMiddleware(mux),
		ReadHeaderTimeout: 10 * time.Second,
	}

	s.wg.Add(1)
	go s.runHubLoop()

	if cfg.ExitOnStdinEOF {
		stdin := cfg.Stdin
		if stdin == nil {
			stdin = os.Stdin
		}
		go func() {
			buf := make([]byte, 64)
			for {
				_, readErr := stdin.Read(buf)
				if readErr != nil {
					s.cancel()
					return
				}
			}
		}()
	}

	return s, nil
}

// Startup returns the bound HTTP/WS URLs and per-run bearer token.
func (s *Server) Startup() StartupInfo {
	return StartupInfo{
		URL:     "http://" + s.boundAddr,
		WSURL:   "ws://" + s.boundAddr + "/api/ws",
		Token:   s.token,
		Version: s.versionStr,
	}
}

// Serve serves HTTP/WS requests until ctx is cancelled or Close is called.
func (s *Server) Serve() error {
	serveErr := make(chan error, 1)
	go func() {
		err := s.httpSrv.Serve(s.listener)
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		serveErr <- err
	}()

	var err error
	select {
	case <-s.ctx.Done():
		_ = s.shutdownHTTP()
		err = <-serveErr
	case err = <-serveErr:
		s.cancel()
	}
	s.Close()
	return err
}

// Close shuts down the HTTP server, active WebSocket clients, and Hub connection.
func (s *Server) Close() {
	s.cancel()
	_ = s.shutdownHTTP()
	_ = s.listener.Close()

	s.wsMu.Lock()
	clients := make([]*wsClient, 0, len(s.wsClients))
	for c := range s.wsClients {
		clients = append(clients, c)
	}
	s.wsMu.Unlock()
	for _, c := range clients {
		c.closeNow()
	}

	s.hubMu.Lock()
	if s.hub != nil {
		_ = s.hub.Close()
		s.hub = nil
	}
	s.hubMu.Unlock()

	s.wg.Wait()
}

func (s *Server) shutdownHTTP() error {
	shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.httpSrv.Shutdown(shutCtx)
}

func validateLoopbackListenAddr(addr string) (network, host, port string, err error) {
	host, port, err = net.SplitHostPort(addr)
	if err != nil {
		return "", "", "", fmt.Errorf("invalid --listen address %q (expected host:port): %w", addr, err)
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "", "", "", errors.New("--listen host must be explicitly loopback (127.0.0.1, localhost, or [::1])")
	}
	if strings.EqualFold(host, "localhost") {
		return "tcp4", host, port, nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", "", "", fmt.Errorf("refusing non-loopback --listen host %q", host)
	}
	if ip.To4() != nil {
		return "tcp4", host, port, nil
	}
	return "tcp6", host, port, nil
}

func normalizeAllowedOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("expected bare origin such as http://127.0.0.1:5173")
	}
	if u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "tauri" {
		return "", errors.New("unsupported origin scheme")
	}
	host := u.Hostname()
	if !strings.EqualFold(host, "localhost") && !strings.EqualFold(host, "tauri.localhost") {
		ip := net.ParseIP(host)
		if ip == nil || !ip.IsLoopback() {
			return "", errors.New("dev-origin host must be loopback")
		}
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

func randomHexToken(numBytes int) (string, error) {
	buf := make([]byte, numBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

func isLoopbackHostHeader(rawHost string) bool {
	rawHost = strings.TrimSpace(rawHost)
	if rawHost == "" {
		return false
	}
	host := rawHost
	if h, _, err := net.SplitHostPort(rawHost); err == nil {
		host = h
	} else if strings.HasPrefix(rawHost, "[") && strings.HasSuffix(rawHost, "]") {
		host = strings.TrimSuffix(strings.TrimPrefix(rawHost, "["), "]")
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func (s *Server) isOriginAllowed(origin string) (string, bool) {
	if origin == "" {
		return "", true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", false
	}
	norm := strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host)
	_, ok := s.allowedOrigins[norm]
	return norm, ok
}

func (s *Server) securityMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isLoopbackHostHeader(r.Host) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin != "" {
			normOrigin, ok := s.isOriginAllowed(origin)
			if !ok {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
			w.Header().Set("Access-Control-Allow-Origin", normOrigin)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
		} else if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) tokenMatches(candidate string) bool {
	if len(candidate) != len(s.token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(s.token)) == 1
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		const prefix = "Bearer "
		if len(auth) <= len(prefix) || !strings.EqualFold(auth[:len(prefix)], prefix) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if !s.tokenMatches(strings.TrimSpace(auth[len(prefix):])) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) infoSnapshot() map[string]any {
	s.hubMu.RLock()
	connected := s.hub != nil
	hubErr := s.hubErr
	ready := s.hubReady
	s.hubMu.RUnlock()
	return map[string]any{
		"hostname":      s.hostname,
		"workspace":     s.workspace,
		"version":       s.versionStr,
		"platform":      runtime.GOOS + "/" + runtime.GOARCH,
		"hub_connected": connected,
		"hub_error":     hubErr,
		"ready":         ready,
	}
}

func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.infoSnapshot())
}

func (s *Server) currentHub() (HubConn, string) {
	s.hubMu.RLock()
	defer s.hubMu.RUnlock()
	return s.hub, s.hubErr
}

func (s *Server) runHubLoop() {
	defer s.wg.Done()
	backoff := 500 * time.Millisecond
	const maxBackoff = 3 * time.Second

	for {
		if s.ctx.Err() != nil {
			return
		}

		s.hubMu.RLock()
		cursor := s.lastCursor
		prevInst := s.lastInst
		s.hubMu.RUnlock()

		dialCtx, cancelDial := context.WithTimeout(s.ctx, 5*time.Second)
		hc, _, err := s.cfg.Dialer(dialCtx, s.stateDir, supervisor.HubDialOptions{
			Cursor:      cursor,
			ClientID:    s.clientID,
			ClientKind:  s.clientKind,
			Heartbeat:   true,
			EventBuffer: 1024,
		})
		cancelDial()

		// Retry from cursor=0 if instance mismatch occurred after a host reload.
		if err != nil && cursor > 0 && strings.Contains(err.Error(), "instance") {
			dialCtx2, cancelDial2 := context.WithTimeout(s.ctx, 5*time.Second)
			hc, _, err = s.cfg.Dialer(dialCtx2, s.stateDir, supervisor.HubDialOptions{
				Cursor:      0,
				ClientID:    s.clientID,
				ClientKind:  s.clientKind,
				Heartbeat:   true,
				EventBuffer: 1024,
			})
			cancelDial2()
		}

		if err != nil {
			s.hubMu.Lock()
			s.hub = nil
			s.hubErr = err.Error()
			s.hubMu.Unlock()
			s.broadcastWS(mustMarshalJSON(map[string]any{
				"type":         "hub_status",
				"connected":    false,
				"reconnecting": true,
				"error":        err.Error(),
			}), false)

			timer := time.NewTimer(backoff)
			select {
			case <-s.ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		backoff = 500 * time.Millisecond
		ready := hc.Ready()
		instanceChanged := prevInst != "" && ready.Instance != "" && prevInst != ready.Instance

		s.hubMu.Lock()
		s.hub = hc
		s.hubReady = ready
		s.hubErr = ""
		if ready.Instance != "" {
			s.lastInst = ready.Instance
		}
		if ready.Cursor > s.lastCursor || instanceChanged {
			s.lastCursor = ready.Cursor
		}
		s.hubMu.Unlock()

		s.broadcastWS(mustMarshalJSON(map[string]any{
			"type":             "hub_status",
			"connected":        true,
			"reconnecting":     false,
			"instance":         ready.Instance,
			"instance_changed": instanceChanged,
			"ready":            ready,
		}), false)

	readEvents:
		for {
			select {
			case <-s.ctx.Done():
				_ = hc.Close()
				return
			case ev, ok := <-hc.Events():
				if !ok {
					break readEvents
				}
				if ev.Seq > 0 {
					s.hubMu.Lock()
					if ev.Seq > s.lastCursor {
						s.lastCursor = ev.Seq
					}
					s.hubMu.Unlock()
				}
				s.broadcastWS(mustMarshalJSON(map[string]any{
					"type":      "event",
					"seq":       ev.Seq,
					"snapshot":  ev.Snapshot,
					"ephemeral": ev.Ephemeral,
					"event":     ev.Event,
					"params":    rawOrNull(ev.Params),
				}), ev.Ephemeral)
			}
		}

		_ = hc.Close()
		s.hubMu.Lock()
		s.hub = nil
		s.hubErr = "disconnected from modex-host; reconnecting"
		s.hubMu.Unlock()
		s.broadcastWS(mustMarshalJSON(map[string]any{
			"type":         "hub_status",
			"connected":    false,
			"reconnecting": true,
			"error":        "disconnected from modex-host; reconnecting",
		}), false)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func mustMarshalJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func rawOrNull(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

// OpenBrowser opens targetURL in the user's default system browser.
func OpenBrowser(targetURL string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetURL)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", targetURL)
	default:
		cmd = exec.Command("xdg-open", targetURL)
	}
	return cmd.Start()
}
