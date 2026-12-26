// Package webui implements Modex's local loopback HTTP/WebSocket bridge and
// static UI asset server over modex-host's authenticated multi-client Hub.
package webui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/clientconfig"
	"github.com/warmdev/modex/internal/hubclient"
	"github.com/warmdev/modex/internal/notify"
	"github.com/warmdev/modex/internal/relayclient"
	"github.com/warmdev/modex/internal/remotehub"
	"github.com/warmdev/modex/internal/selfupdate"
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

// RemoteConn captures optional SSH/Relay attachment, tunnel, and transport hooks
// implemented by remotehub.RemoteHubClient.
type RemoteConn interface {
	Transport() string
	UploadAttachment(ctx context.Context, safeName string, head []byte, rest io.Reader, maxBytes int64) (string, int64, error)
	ReadAttachment(ctx context.Context, reqPath string, maxBytes int64) ([]byte, error)
	ReadWorkspaceFile(ctx context.Context, allowedRoot, workspaceRoot, reqPath string, maxBytes int64, allowTruncate bool) ([]byte, string, int64, bool, error)
	DialLoopback(ctx context.Context, host string, port int) (net.Conn, error)
}

// Dialer dials the local modex-host supervisor Hub.
type Dialer func(ctx context.Context, stateDir string, opts supervisor.HubDialOptions) (HubConn, supervisor.Endpoint, error)

// RemoteDialer dials a saved remote Modex host profile.
type RemoteDialer func(ctx context.Context, profile remotehub.HostProfile, instance string, opts supervisor.HubDialOptions) (HubConn, error)

// RemoteTester tests SSH/Relay connectivity and remote modex-host readiness.
type RemoteTester func(ctx context.Context, profile remotehub.HostProfile) remotehub.TestResult

// Config configures a local Modex Web/Desktop bridge server instance.
type Config struct {
	ListenAddr     string
	StateDir       string
	ConfigDir      string
	Workspace      string
	AssetsDir      string
	DevOrigin      string
	ClientKind     string
	ExitOnStdinEOF bool
	Stdin          io.Reader
	Dialer           Dialer
	HostStore        *remotehub.Store
	CloudStore       *remotehub.CloudStore
	OpenBrowser      func(string) error
	OpenEditor       func(pref, path string) (string, error)
	RemoteDialer       RemoteDialer
	RemoteTester       RemoteTester
	NotifyDispatcher   *notify.Dispatcher
	AutoStartLocalHost bool
	LocalHostStarter   LocalHostStarter
	LocalHostStopper   LocalHostStopper
	LocalHostLogReader LocalHostLogReader
	PairDeps           *PairDeps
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
	assetsFS       fs.FS
	devOrigin      string
	listener       net.Listener
	boundAddr      string
	boundPort      string
	boundPortInt   int
	allowedOrigins map[string]struct{}

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	hostStore    *remotehub.Store
	cloudStore   *remotehub.CloudStore
	openBrowser  func(string) error
	openEditor   func(pref, path string) (string, error)
	cfgStore     *clientconfig.Store
	notifyDisp   *notify.Dispatcher
	remoteDialer RemoteDialer
	remoteTester RemoteTester
	hostWakeCh   chan struct{}
	hostOpMu     sync.Mutex

	localHostMu            sync.Mutex
	autoStartLocalHost     bool
	localHostStarter       LocalHostStarter
	localHostStopper       LocalHostStopper
	localHostLogReader     LocalHostLogReader
	localHostBinKind       string
	localHostBinPath       string
	localHostStarting      bool
	localHostStopping      bool
	localHostAutoAttempted bool
	localHostLastErr       string

	pairMu      sync.Mutex
	pairGen     uint64
	pairSession *activePairSession

	cloudOpMu         sync.Mutex
	cloudLoginGen     uint64
	pendingCloudLogin *pendingCloudLoginState
	hostLinkGen       uint64
	pendingHostLink   *pendingHostLinkState
	cloudPollInterval time.Duration

	previewMu           sync.Mutex
	activePreview       *previewTunnel
	activeRefPreview    *referencePreviewSession
	refTestDialer       func(ctx context.Context, network, addr string) (net.Conn, error)

	desktopUpdateMu          sync.Mutex
	desktopUpdateGen         uint64
	desktopUpdateCache       map[string]cachedDesktopUpdate
	desktopUpdateDownloading bool
	desktopCheckFn           func(context.Context, selfupdate.DesktopCheckOptions) (selfupdate.DesktopCheckResult, error)
	desktopDownloadFn        func(context.Context, selfupdate.DesktopDownloadOptions) (selfupdate.DesktopDownloadResult, error)
	refAllowTestTargets bool
	refTestTLSConfig    func(host string) *tls.Config

	mediaTicketMu    sync.Mutex
	mediaTickets     map[string]mediaTicket
	remoteMediaCache *cachedRemoteMedia

	hubMu           sync.RWMutex
	hub             HubConn
	hubReady        supervisor.HubReady
	hubErr          string
	lastCursor      uint64
	lastInst        string
	activeHostID    string
	activeHostName  string
	activeTransport string
	hostGen         uint64
	dialCancel      context.CancelFunc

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
	boundPortInt, convErr := strconv.Atoi(boundPort)
	if convErr != nil {
		_ = ln.Close()
		return nil, convErr
	}
	// If configured as 0.0.0.0 isn't allowed, host is loopback; normalize display URL host.
	if net.ParseIP(host) == nil && strings.EqualFold(host, "localhost") {
		boundAddr = net.JoinHostPort("127.0.0.1", boundPort)
	}

	hostname, _ := os.Hostname()
	assetsFS, assetsDir := resolveAssetsFS(cfg.AssetsDir, workspace)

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

	hostStore := cfg.HostStore
	if hostStore == nil {
		hostStore = remotehub.NewStore(stateDir)
	}
	cloudStore := cfg.CloudStore
	if cloudStore == nil {
		cloudStore = remotehub.NewCloudStore(stateDir)
	}
	openBrowser := cfg.OpenBrowser
	if openBrowser == nil {
		openBrowser = relayclient.OpenBrowser
	}
	configDir := strings.TrimSpace(cfg.ConfigDir)
	if configDir == "" {
		configDir = clientconfig.DefaultDir()
	}
	cfgStore := clientconfig.NewStore(configDir)
	notifyDisp := cfg.NotifyDispatcher
	if notifyDisp == nil {
		notifyDisp = notify.NewDispatcher()
	}
	remoteDialer := cfg.RemoteDialer
	if remoteDialer == nil {
		remoteDialer = func(ctx context.Context, p remotehub.HostProfile, instance string, opts supervisor.HubDialOptions) (HubConn, error) {
			keyBytes, err := hostStore.LoadKeyBytes(p)
			if err != nil {
				return nil, err
			}
			return remotehub.DialProfile(ctx, p, keyBytes, instance, opts)
		}
	}
	remoteTester := cfg.RemoteTester
	if remoteTester == nil {
		remoteTester = func(ctx context.Context, p remotehub.HostProfile) remotehub.TestResult {
			keyBytes, err := hostStore.LoadKeyBytes(p)
			if err != nil {
				return remotehub.TestResult{OK: false, Error: err.Error()}
			}
			return remotehub.TestProfile(ctx, p, keyBytes)
		}
	}

	localHostStarter := cfg.LocalHostStarter
	localHostBinKind := ""
	localHostBinPath := ""
	if localHostStarter != nil {
		localHostBinKind = "custom"
	} else if binPath, kind := resolveLocalHostBinary(); binPath != "" {
		localHostStarter = defaultLocalHostStarter(binPath)
		localHostBinKind = kind
		localHostBinPath = binPath
	}

	ctx, cancel := context.WithCancel(parent)
	s := &Server{
		cfg:                cfg,
		token:              token,
		clientID:           hubclient.NewClientID(),
		clientKind:         clientKind,
		stateDir:           stateDir,
		workspace:          workspace,
		hostname:           hostname,
		versionStr:         version.String("modex"),
		assetsDir:          assetsDir,
		assetsFS:           assetsFS,
		devOrigin:          devOrigin,
		listener:           ln,
		boundAddr:          boundAddr,
		boundPort:          boundPort,
		boundPortInt:       boundPortInt,
		allowedOrigins:     allowedOrigins,
		ctx:                ctx,
		cancel:             cancel,
		hostStore:          hostStore,
		cloudStore:         cloudStore,
		openBrowser:        openBrowser,
		openEditor:         resolveOpenEditorFunc(cfg.OpenEditor),
		cfgStore:           cfgStore,
		autoStartLocalHost: cfg.AutoStartLocalHost,
		localHostStarter:   localHostStarter,
		localHostStopper:   cfg.LocalHostStopper,
		localHostLogReader: cfg.LocalHostLogReader,
		localHostBinKind:   localHostBinKind,
		localHostBinPath:   localHostBinPath,
		notifyDisp:      notifyDisp,
		remoteDialer:    remoteDialer,
		remoteTester:    remoteTester,
		hostWakeCh:      make(chan struct{}, 1),
		activeHostID:    remotehub.LocalProfileID,
		activeHostName:  "This computer",
		activeTransport: "local",
		mediaTickets:    make(map[string]mediaTicket),
		wsClients:       make(map[*wsClient]struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.HandleFunc("GET /api/info", s.requireAuth(s.handleInfo))
	mux.HandleFunc("GET /api/desktop/update/check", s.requireAuth(s.handleDesktopUpdateCheck))
	mux.HandleFunc("POST /api/desktop/update/download", s.requireAuth(s.handleDesktopUpdateDownload))
	mux.HandleFunc("GET /api/local-host/status", s.requireAuth(s.handleLocalHostStatus))
	mux.HandleFunc("POST /api/local-host/start", s.requireAuth(s.handleStartLocalHost))
	mux.HandleFunc("POST /api/local-host/stop", s.requireAuth(s.handleStopLocalHost))
	mux.HandleFunc("POST /api/local-host/restart", s.requireAuth(s.handleRestartLocalHost))
	mux.HandleFunc("GET /api/local-host/logs", s.requireAuth(s.handleLocalHostLogs))
	mux.HandleFunc("POST /api/pair/start", s.requireAuth(s.handlePairStart))
	mux.HandleFunc("GET /api/pair/status", s.requireAuth(s.handlePairStatus))
	mux.HandleFunc("POST /api/pair/cancel", s.requireAuth(s.handlePairCancel))
	mux.HandleFunc("GET /api/config", s.requireAuth(s.handleGetConfig))
	mux.HandleFunc("PUT /api/config", s.requireAuth(s.handlePutConfig))
	mux.HandleFunc("POST /api/config/reset", s.requireAuth(s.handleResetConfig))
	mux.HandleFunc("GET /api/config/notification-sound", s.requireAuth(s.handleGetNotificationSound))
	mux.HandleFunc("POST /api/config/notification-sound", s.requireAuth(s.handleUploadNotificationSound))
	mux.HandleFunc("GET /api/snippets", s.requireAuth(s.handleListSnippets))
	mux.HandleFunc("POST /api/snippets", s.requireAuth(s.handleUpsertSnippet))
	mux.HandleFunc("DELETE /api/snippets/{name}", s.requireAuth(s.handleDeleteSnippet))
	mux.HandleFunc("POST /api/notify", s.requireAuth(s.handleNotify))
	mux.HandleFunc("GET /api/hosts", s.requireAuth(s.handleListHosts))
	mux.HandleFunc("POST /api/hosts", s.requireAuth(s.handleSaveHost))
	mux.HandleFunc("POST /api/hosts/parse-pair", s.requireAuth(s.handleParsePairURI))
	mux.HandleFunc("POST /api/hosts/discover-relay", s.requireAuth(s.handleDiscoverRelayHosts))
	mux.HandleFunc("POST /api/hosts/{id}/connect", s.requireAuth(s.handleConnectHost))
	mux.HandleFunc("POST /api/hosts/{id}/test", s.requireAuth(s.handleTestHost))
	mux.HandleFunc("DELETE /api/hosts/{id}", s.requireAuth(s.handleDeleteHost))
	mux.HandleFunc("GET /api/cloud/status", s.requireAuth(s.handleCloudStatus))
	mux.HandleFunc("GET /api/cloud/providers", s.requireAuth(s.handleCloudProviders))
	mux.HandleFunc("POST /api/cloud/login/start", s.requireAuth(s.handleCloudLoginStart))
	mux.HandleFunc("GET /api/cloud/login/status", s.requireAuth(s.handleCloudLoginStatus))
	mux.HandleFunc("POST /api/cloud/login/cancel", s.requireAuth(s.handleCloudLoginCancel))
	mux.HandleFunc("POST /api/cloud/login/password", s.requireAuth(s.handleCloudLoginPassword))
	mux.HandleFunc("POST /api/cloud/logout", s.requireAuth(s.handleCloudLogout))
	mux.HandleFunc("POST /api/cloud/hosts/{hostId}/connect", s.requireAuth(s.handleCloudConnectHost))
	mux.HandleFunc("POST /api/cloud/hosts/{hostId}/test", s.requireAuth(s.handleCloudTestHost))
	mux.HandleFunc("DELETE /api/cloud/hosts/{hostId}", s.requireAuth(s.handleCloudUnlinkHost))
	mux.HandleFunc("POST /api/cloud/host-link/start", s.requireAuth(s.handleCloudHostLinkStart))
	mux.HandleFunc("GET /api/cloud/host-link/status", s.requireAuth(s.handleCloudHostLinkStatus))
	mux.HandleFunc("POST /api/cloud/host-link/cancel", s.requireAuth(s.handleCloudHostLinkCancel))
	mux.HandleFunc("POST /api/preview/open", s.requireAuth(s.handleOpenPreview))
	mux.HandleFunc("POST /api/preview/close", s.requireAuth(s.handleClosePreview))
	mux.HandleFunc("GET /api/preview/status", s.requireAuth(s.handlePreviewStatus))
	mux.HandleFunc("POST /api/preview/reference/open", s.requireAuth(s.handleOpenReferencePreview))
	mux.HandleFunc("POST /api/preview/reference/close", s.requireAuth(s.handleCloseReferencePreview))
	mux.HandleFunc("GET /api/preview/reference/status", s.requireAuth(s.handleReferencePreviewStatus))
	mux.HandleFunc("GET /api/ws", s.handleWS)
	mux.HandleFunc("POST /api/attachments", s.requireAuth(s.handleUploadAttachment))
	mux.HandleFunc("GET /api/attachment-preview", s.requireAuth(s.handleAttachmentPreview))
	mux.HandleFunc("GET /api/attachment-file", s.requireAuth(s.handleAttachmentFileMeta))
	mux.HandleFunc("GET /api/workspace/file", s.requireAuth(s.handleWorkspaceFile))
	mux.HandleFunc("POST /api/workspace/open-editor", s.requireAuth(s.handleOpenWorkspaceInEditor))
	mux.HandleFunc("POST /api/media-ticket", s.requireAuth(s.handleCreateMediaTicket))
	mux.HandleFunc("GET /api/media/{ticket}", s.handleServeMediaTicket)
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
	s.cancelActivePair()
	s.cancelPendingCloudOps()
	if s.notifyDisp != nil {
		s.notifyDisp.Close()
	}
	s.closeActivePreview()
	s.closeActiveReferencePreview()
	s.clearMediaTickets()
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
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Modex-Filename")
			w.Header().Set("Access-Control-Allow-Methods", "GET, PUT, POST, DELETE, OPTIONS")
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

func (s *Server) infoSnapshotLocked() map[string]any {
	connected := s.hub != nil
	hubErr := s.hubErr
	ready := s.hubReady
	hostID := s.activeHostID
	hostName := s.activeHostName
	hostTransport := s.activeTransport
	isLocal := hostID == "" || hostID == remotehub.LocalProfileID
	lh := s.localHostStatusLockedHub(isLocal, connected)
	return map[string]any{
		"hostname":             s.hostname,
		"workspace":            s.workspace,
		"version":              s.versionStr,
		"platform":             runtime.GOOS + "/" + runtime.GOARCH,
		"hub_connected":        connected,
		"hub_error":            hubErr,
		"ready":                ready,
		"host_id":              hostID,
		"host_name":            hostName,
		"host_transport":       hostTransport,
		"local_host_available": lh.Available,
		"local_host_starting":  lh.Starting,
		"local_host_error":     lh.LastError,
	}
}

func (s *Server) infoSnapshot() map[string]any {
	s.hubMu.RLock()
	defer s.hubMu.RUnlock()
	return s.infoSnapshotLocked()
}

func (s *Server) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.infoSnapshot())
}

func (s *Server) currentHub() (HubConn, string) {
	s.hubMu.RLock()
	defer s.hubMu.RUnlock()
	return s.hub, s.hubErr
}

func (s *Server) hubSnapshot() (gen uint64, hostID string, hc HubConn) {
	s.hubMu.RLock()
	defer s.hubMu.RUnlock()
	return s.hostGen, s.activeHostID, s.hub
}

func (s *Server) dialTarget(
	dialCtx context.Context,
	hostID string,
	cursor uint64,
	prevInst string,
) (HubConn, string, error) {
	opts := supervisor.HubDialOptions{
		Cursor:      cursor,
		ClientID:    s.clientID,
		ClientKind:  s.clientKind,
		Heartbeat:   true,
		EventBuffer: 1024,
	}
	if hostID == "" || hostID == remotehub.LocalProfileID {
		hc, _, err := s.cfg.Dialer(dialCtx, s.stateDir, opts)
		if err != nil && cursor > 0 && strings.Contains(err.Error(), "instance") {
			opts.Cursor = 0
			hc, _, err = s.cfg.Dialer(dialCtx, s.stateDir, opts)
		}
		return hc, "local", err
	}
	prof, err := s.hostStore.Get(hostID)
	if err != nil {
		return nil, "", err
	}
	hc, err := s.remoteDialer(dialCtx, prof, prevInst, opts)
	if err != nil && cursor > 0 && strings.Contains(err.Error(), "instance") {
		opts.Cursor = 0
		hc, err = s.remoteDialer(dialCtx, prof, "", opts)
	}
	if err != nil {
		return nil, "", err
	}
	tr := prof.Mode
	if rc, ok := hc.(RemoteConn); ok && strings.TrimSpace(rc.Transport()) != "" {
		tr = rc.Transport()
	}
	return hc, tr, nil
}

func (s *Server) runHubLoop() {
	defer s.wg.Done()
	backoff := 500 * time.Millisecond
	const maxBackoff = 3 * time.Second
	var lastGen uint64

	for {
		if s.ctx.Err() != nil {
			return
		}

		s.hubMu.Lock()
		gen := s.hostGen
		if gen != lastGen {
			backoff = 500 * time.Millisecond
			lastGen = gen
		}
		hostID := s.activeHostID
		hostName := s.activeHostName
		hostTransport := s.activeTransport
		cursor := s.lastCursor
		prevInst := s.lastInst
		dialCtx, dialCancel := context.WithTimeout(s.ctx, 18*time.Second)
		s.dialCancel = dialCancel
		s.hubMu.Unlock()

		hc, resolvedTransport, err := s.dialTarget(dialCtx, hostID, cursor, prevInst)
		dialCancel()

		s.hubMu.Lock()
		if s.dialCancel != nil {
			s.dialCancel = nil
		}
		if s.ctx.Err() != nil {
			s.hubMu.Unlock()
			if hc != nil {
				_ = hc.Close()
			}
			return
		}
		switchedWhileDialing := s.hostGen != gen
		if switchedWhileDialing {
			s.hubMu.Unlock()
			if hc != nil {
				_ = hc.Close()
			}
			continue
		}

		if err != nil {
			isLocal := hostID == "" || hostID == remotehub.LocalProfileID
			lh := s.localHostStatusLockedHub(isLocal, false)
			s.hub = nil
			s.hubErr = err.Error()
			payload := map[string]any{
				"type":           "hub_status",
				"connected":      false,
				"reconnecting":   true,
				"error":          err.Error(),
				"host_id":        hostID,
				"host_name":      hostName,
				"host_transport": hostTransport,
			}
			if isLocal {
				payload["local_host_available"] = lh.Available
				payload["local_host_starting"] = lh.Starting
				payload["local_host_error"] = lh.LastError
			}
			s.broadcastWS(mustMarshalJSON(payload), false)
			s.hubMu.Unlock()
			if isLocal {
				s.startLocalHostAsync(false)
			}

			timer := time.NewTimer(backoff)
			select {
			case <-s.ctx.Done():
				timer.Stop()
				return
			case <-s.hostWakeCh:
				timer.Stop()
				continue
			case <-timer.C:
			}
			backoff *= 2
			if backoff > maxBackoff {
				backoff = maxBackoff
			}
			continue
		}

		ready := hc.Ready()
		connectedAt := time.Now()
		instanceChanged := prevInst != "" && ready.Instance != "" && prevInst != ready.Instance
		isLocalConnected := hostID == "" || hostID == remotehub.LocalProfileID
		if isLocalConnected {
			s.clearLocalHostError()
		}
		lhConnected := s.localHostStatusLockedHub(isLocalConnected, true)
		s.hub = hc
		s.hubReady = ready
		s.hubErr = ""
		if resolvedTransport != "" {
			s.activeTransport = resolvedTransport
			hostTransport = resolvedTransport
		}
		if ready.Instance != "" {
			s.lastInst = ready.Instance
		}
		if ready.Cursor > s.lastCursor || instanceChanged {
			s.lastCursor = ready.Cursor
		}
		connPayload := map[string]any{
			"type":             "hub_status",
			"connected":        true,
			"reconnecting":     false,
			"instance":         ready.Instance,
			"instance_changed": instanceChanged,
			"ready":            ready,
			"host_id":          hostID,
			"host_name":        hostName,
			"host_transport":   hostTransport,
		}
		if isLocalConnected {
			connPayload["local_host_available"] = lhConnected.Available
			connPayload["local_host_starting"] = lhConnected.Starting
			connPayload["local_host_error"] = lhConnected.LastError
		}
		s.broadcastWS(mustMarshalJSON(connPayload), false)
		s.hubMu.Unlock()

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
				s.hubMu.Lock()
				stale := s.hostGen != gen
				if !stale {
					if ev.Seq > 0 && ev.Seq > s.lastCursor {
						s.lastCursor = ev.Seq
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
				s.hubMu.Unlock()
				if stale {
					break readEvents
				}
			}
		}

		_ = hc.Close()
		s.hubMu.Lock()
		stale := s.hostGen != gen
		if !stale {
			s.hub = nil
			s.hubErr = "disconnected from modex-host; reconnecting"
			s.broadcastWS(mustMarshalJSON(map[string]any{
				"type":           "hub_status",
				"connected":      false,
				"reconnecting":   true,
				"error":          "disconnected from modex-host; reconnecting",
				"host_id":        hostID,
				"host_name":      hostName,
				"host_transport": hostTransport,
			}), false)
		}
		s.hubMu.Unlock()
		if stale {
			continue
		}
		if time.Since(connectedAt) >= 5*time.Second {
			backoff = 500 * time.Millisecond
		}
		timer := time.NewTimer(backoff)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-s.hostWakeCh:
			timer.Stop()
			continue
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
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
	return relayclient.OpenBrowser(targetURL)
}
