package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

type Config struct {
	Mode              string // "all" | "control" | "edge"
	POPID             string
	Region            string
	PublicWSURL       string
	PublicPingURL     string
	TLSPin            string
	ExtraPOPs         []relayproto.RelayPOP
	MaxStreamsPerHost int
	Provisioner       Provisioner
	Auth              AuthConfig
	FCM               PushSender
}

type Server struct {
	cfg         Config
	store       *Store
	prov        Provisioner
	limiter     *rateLimiter
	pushLimiter *rateLimiter
	fcm         PushSender

	mu                 sync.RWMutex
	hosts              map[string]*hostSession
	tickets            map[string]*rendezvousTicket
	deviceAuths        map[string]*deviceAuthEntry
	oauthStates        map[string]oauthStateEntry
	oauthTickets       map[string]oauthTicketEntry
	nextSeq            atomic.Uint32
	closed             bool
	done               chan struct{}
	closeOne           sync.Once
	clientPingInterval  time.Duration
	clientPingTimeout   time.Duration
	clientPingMaxMisses int

	pushMu      sync.Mutex
	pushHistory map[string]*ownerPushHistory
	pushSubs    map[string]map[*pushSubscriber]struct{}
	pushWG      sync.WaitGroup
	pushCtx     context.Context
	pushCancel  context.CancelFunc
}

type hostSession struct {
	hostID       string
	ownerID      string
	popID        string
	conn         *websocket.Conn
	ctx          context.Context
	cancel       context.CancelFunc
	writeMu      sync.Mutex
	mu           sync.Mutex
	streams      map[uint32]*clientStream
	popRTTs      map[string]int
	capabilities []string
	maxStreams   int
}

type clientStream struct {
	id        uint32
	openCh    chan error
	dataCh    chan []byte
	closed    chan struct{}
	closeOnce sync.Once
}

func newClientStream(id uint32) *clientStream {
	return &clientStream{
		id:     id,
		openCh: make(chan error, 1),
		dataCh: make(chan []byte, 256),
		closed: make(chan struct{}),
	}
}

func (cs *clientStream) close() {
	cs.closeOnce.Do(func() { close(cs.closed) })
}

type rendezvousTicket struct {
	hostID    string
	ownerID   string
	expiresAt time.Time
	hostConn  chan *websocket.Conn
}

func NewServer(store *Store, cfg Config) *Server {
	if cfg.Mode == "" {
		cfg.Mode = "all"
	}
	if cfg.POPID == "" {
		cfg.POPID = "pop-1"
	}
	if cfg.Region == "" {
		cfg.Region = "default"
	}
	if cfg.MaxStreamsPerHost <= 0 {
		cfg.MaxStreamsPerHost = 16
	}
	prov := cfg.Provisioner
	if prov == nil {
		prov = NoopProvisioner{}
	}
	pushCtx, pushCancel := context.WithCancel(context.Background())
	return &Server{
		cfg:                cfg,
		store:              store,
		prov:               prov,
		limiter:            newRateLimiter(),
		pushLimiter:        newRateLimiter(),
		fcm:                cfg.FCM,
		hosts:              map[string]*hostSession{},
		tickets:            map[string]*rendezvousTicket{},
		deviceAuths:        map[string]*deviceAuthEntry{},
		oauthStates:        map[string]oauthStateEntry{},
		oauthTickets:       map[string]oauthTicketEntry{},
		done:                make(chan struct{}),
		clientPingInterval:  30 * time.Second,
		clientPingTimeout:   15 * time.Second,
		clientPingMaxMisses: 2,
		pushHistory:        map[string]*ownerPushHistory{},
		pushSubs:           map[string]map[*pushSubscriber]struct{}{},
		pushCtx:            pushCtx,
		pushCancel:         pushCancel,
	}
}

func (s *Server) Close() {
	s.closeOne.Do(func() {
		s.pushMu.Lock()
		s.mu.Lock()
		s.closed = true
		sessions := make([]*hostSession, 0, len(s.hosts))
		for _, hs := range s.hosts {
			sessions = append(sessions, hs)
		}
		s.hosts = map[string]*hostSession{}
		s.mu.Unlock()
		s.pushMu.Unlock()
		s.pushCancel()
		for _, hs := range sessions {
			hs.closeAll()
		}
		close(s.done)
		s.pushWG.Wait()
	})
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/ping", s.handlePing)
	if s.cfg.Mode == "all" || s.cfg.Mode == "control" {
		// Web Auth & Account Portal
		mux.HandleFunc("/", s.handleWebRoot)
		mux.HandleFunc("/login", s.handleWebLogin)
		mux.HandleFunc("/register", s.handleWebRegister)
		mux.HandleFunc("/logout", s.handleWebLogout)
		mux.HandleFunc("/auth/device", s.handleWebDevice)
		mux.HandleFunc("/account", s.handleWebAccount)
		mux.HandleFunc("/account/unlink-host", s.handleWebUnlinkHost)
		mux.HandleFunc("/account/revoke-key", s.handleWebRevokeKey)

		// Auth & Account JSON API
		mux.HandleFunc("/v1/auth/providers", s.handleAuthProviders)
		mux.HandleFunc("/v1/auth/register", s.handleAuthRegister)
		mux.HandleFunc("/v1/auth/login", s.handleAuthLogin)
		mux.HandleFunc("/v1/auth/logout", s.handleAuthLogout)
		mux.HandleFunc("/v1/auth/device/start", s.handleDeviceStart)
		mux.HandleFunc("/v1/auth/device/poll", s.handleDevicePoll)
		mux.HandleFunc("/v1/auth/device/approve", s.handleDeviceApproveAPI)
		mux.HandleFunc("/v1/auth/oauth/google/start", s.handleOAuthStart)
		mux.HandleFunc("/v1/auth/oauth/google/callback", s.handleOAuthCallback)
		mux.HandleFunc("/v1/auth/oauth/github/start", s.handleOAuthStart)
		mux.HandleFunc("/v1/auth/oauth/github/callback", s.handleOAuthCallback)
		mux.HandleFunc("/v1/auth/oauth/exchange", s.handleOAuthExchange)
		mux.HandleFunc("/v1/account/me", s.handleAccountMe)
		mux.HandleFunc("/v1/account/ssh-keys", s.handleAccountSSHKeys)
		mux.HandleFunc("/v1/account/ssh-keys/", s.handleAccountSSHKeyByID)
		mux.HandleFunc("/v1/account/push-devices", s.handlePushDevices)
		mux.HandleFunc("/v1/account/push-devices/", s.handlePushDeviceByID)
		mux.HandleFunc("/v1/host/authorized-keys", s.handleHostAuthorizedKeys)
		mux.HandleFunc("/v1/host/events", s.handleHostEvents)
		mux.HandleFunc("/v1/client/notifications/ws", s.handleClientNotificationsWS)

		// Relay control plane
		mux.HandleFunc("/v1/relays", s.handleRelays)
		mux.HandleFunc("/v1/hosts", s.handleHosts)
		mux.HandleFunc("/v1/hosts/", s.handleHostByID)
		mux.HandleFunc("/v1/cloud-hosts", s.handleCloudHosts)
	}
	if s.cfg.Mode == "all" || s.cfg.Mode == "edge" {
		mux.HandleFunc("/v1/host/ws", s.handleHostWS)
		mux.HandleFunc("/v1/client/ws", s.handleClientWS)
		mux.HandleFunc("/v1/tunnel/host", s.handleTunnelHost)
	}
	return mux
}

func bearerToken(r *http.Request) string {
	auth := strings.TrimSpace(r.Header.Get("Authorization"))
	if strings.HasPrefix(auth, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
	}
	return ""
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("X-Modex-POP", s.cfg.POPID)
	w.Header().Set("X-Modex-Region", s.cfg.Region)
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (s *Server) relaysList() []relayproto.RelayPOP {
	out := make([]relayproto.RelayPOP, 0, 1+len(s.cfg.ExtraPOPs))
	if s.cfg.PublicWSURL != "" {
		out = append(out, relayproto.RelayPOP{
			ID:      s.cfg.POPID,
			Region:  s.cfg.Region,
			WSURL:   s.cfg.PublicWSURL,
			PingURL: s.cfg.PublicPingURL,
			TLSPin:  s.cfg.TLSPin,
			Healthy: true,
		})
	}
	out = append(out, s.cfg.ExtraPOPs...)
	return out
}

func (s *Server) handleRelays(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if _, ok := s.store.Authenticate(bearerToken(r), relayproto.ScopeClient, relayproto.ScopeHost, relayproto.ScopeEdge); !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, relayproto.RelaysResponse{
		Relays:     s.relaysList(),
		TTLSeconds: 300,
	})
}

func (s *Server) handleHosts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.store.Authenticate(bearerToken(r), relayproto.ScopeClient)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	writeJSON(w, http.StatusOK, relayproto.HostsResponse{Hosts: s.hostSummariesForOwner(tok.OwnerID)})
}

func (s *Server) handleCloudHosts(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tok, ok := s.store.Authenticate(bearerToken(r), relayproto.ScopeClient)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	owner, ok := s.store.Owner(tok.OwnerID)
	if !ok || owner.Plan != relayproto.PlanPro {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "pro plan required for managed cloud hosts"})
		return
	}
	var req ProvisionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	req.OwnerID = tok.OwnerID
	host, err := s.prov.Provision(r.Context(), req)
	if errors.Is(err, ErrProvisionerNotConfigured) {
		writeJSON(w, http.StatusNotImplemented, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "provisioning failed"})
		return
	}
	writeJSON(w, http.StatusCreated, host)
}

func (hs *hostSession) writeFrame(ctx context.Context, f relayproto.Frame) error {
	raw, err := relayproto.Encode(f)
	if err != nil {
		return err
	}
	hs.writeMu.Lock()
	defer hs.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return hs.conn.Write(wctx, websocket.MessageBinary, raw)
}

func (hs *hostSession) closeAll() {
	hs.cancel()
	hs.mu.Lock()
	streams := make([]*clientStream, 0, len(hs.streams))
	for _, st := range hs.streams {
		streams = append(streams, st)
	}
	hs.streams = map[uint32]*clientStream{}
	hs.mu.Unlock()
	for _, st := range streams {
		select {
		case st.openCh <- errors.New("host disconnected"):
		default:
		}
		st.close()
	}
	_ = hs.conn.Close(websocket.StatusNormalClosure, "closed")
}

func (s *Server) handleHostWS(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.store.Authenticate(bearerToken(r), relayproto.ScopeHost)
	if !ok || tok.HostID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled, // SSH payload is already encrypted/compressed
	})
	if err != nil {
		return
	}
	conn.SetReadLimit(relayproto.HeaderSize + relayproto.MaxPayload)

	ctx, cancel := context.WithCancel(r.Context())
	hs := &hostSession{
		hostID:     tok.HostID,
		ownerID:    tok.OwnerID,
		popID:      s.cfg.POPID,
		conn:       conn,
		ctx:        ctx,
		cancel:     cancel,
		streams:    map[uint32]*clientStream{},
		maxStreams: s.cfg.MaxStreamsPerHost,
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		hs.closeAll()
		return
	}
	prev := s.hosts[tok.HostID]
	s.hosts[tok.HostID] = hs
	s.mu.Unlock()
	if prev != nil {
		prev.closeAll()
	}
	_ = s.store.TouchHost(tok.HostID, "", "", nil)
	// Push current authorized device keys immediately on host connect.
	if keys := s.store.ListSSHKeys(tok.OwnerID); len(keys) > 0 {
		if payload, err := json.Marshal(relayproto.AuthorizedKeysPayload{Keys: keys}); err == nil {
			go func() {
				_ = hs.writeFrame(ctx, relayproto.Frame{
					Type:    relayproto.FrameAuthorizedKeys,
					Payload: payload,
				})
			}()
		}
	}

	defer func() {
		s.mu.Lock()
		if s.hosts[tok.HostID] == hs {
			delete(s.hosts, tok.HostID)
		}
		s.mu.Unlock()
		hs.closeAll()
	}()

	// Periodic WebSocket ping to keep NAT/mobile firewalls alive and detect dead hosts.
	go func() {
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(ctx, 10*time.Second)
				err := conn.Ping(pctx)
				pcancel()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		msgType, raw, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if msgType != websocket.MessageBinary {
			continue
		}
		frame, err := relayproto.Decode(raw)
		if err != nil {
			return
		}
		switch frame.Type {
		case relayproto.FramePing:
			_ = hs.writeFrame(ctx, relayproto.Frame{Type: relayproto.FramePong, Payload: frame.Payload})
		case relayproto.FrameHostUpdate:
			var upd relayproto.HostUpdate
			if json.Unmarshal(frame.Payload, &upd) == nil {
				hs.mu.Lock()
				if len(upd.POPRTTs) > 0 {
					hs.popRTTs = upd.POPRTTs
				}
				if len(upd.Capabilities) > 0 {
					hs.capabilities = upd.Capabilities
				}
				hs.mu.Unlock()
				_ = s.store.TouchHostMetadata(tok.HostID, upd.Name, upd.Kind, upd.Capabilities, upd.SSHUser, upd.SSHHostPin, upd.StateDir)
			}
		case relayproto.FrameOpenOK:
			hs.mu.Lock()
			st := hs.streams[frame.StreamID]
			hs.mu.Unlock()
			if st != nil {
				select {
				case st.openCh <- nil:
				default:
				}
			}
		case relayproto.FrameOpenErr:
			hs.mu.Lock()
			st := hs.streams[frame.StreamID]
			delete(hs.streams, frame.StreamID)
			hs.mu.Unlock()
			if st != nil {
				msg := string(frame.Payload)
				if msg == "" {
					msg = "host refused local target connection"
				}
				select {
				case st.openCh <- errors.New(msg):
				default:
				}
				st.close()
			}
		case relayproto.FrameData:
			hs.mu.Lock()
			st := hs.streams[frame.StreamID]
			hs.mu.Unlock()
			if st != nil {
				select {
				case st.dataCh <- frame.Payload:
				case <-st.closed:
				case <-ctx.Done():
					return
				}
			}
		case relayproto.FrameClose:
			hs.mu.Lock()
			st := hs.streams[frame.StreamID]
			delete(hs.streams, frame.StreamID)
			hs.mu.Unlock()
			if st != nil {
				st.close()
			}
		}
	}
}

func (s *Server) handleClientWS(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.store.Authenticate(bearerToken(r), relayproto.ScopeClient)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	hostID := strings.TrimSpace(r.URL.Query().Get("host_id"))
	if hostID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "host_id is required"})
		return
	}
	hostRec, exists := s.store.Host(hostID)
	if !exists || hostRec.OwnerID != tok.OwnerID {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "host not accessible"})
		return
	}
	s.mu.RLock()
	hs := s.hosts[hostID]
	s.mu.RUnlock()
	if hs == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "host is offline"})
		return
	}

	streamID := s.nextSeq.Add(1)
	if streamID == 0 {
		streamID = s.nextSeq.Add(1)
	}
	st := newClientStream(streamID)

	hs.mu.Lock()
	if len(hs.streams) >= hs.maxStreams {
		hs.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "host stream limit reached"})
		return
	}
	hs.streams[streamID] = st
	hs.mu.Unlock()

	cleanupStream := func(notifyHost bool) {
		hs.mu.Lock()
		_, stillThere := hs.streams[streamID]
		delete(hs.streams, streamID)
		hs.mu.Unlock()
		st.close()
		if notifyHost && stillThere {
			_ = hs.writeFrame(hs.ctx, relayproto.Frame{Type: relayproto.FrameClose, StreamID: streamID})
		}
	}

	// Open local target stream on the already-open host WSS (0-handshake fast path!).
	if err := hs.writeFrame(hs.ctx, relayproto.Frame{Type: relayproto.FrameOpen, StreamID: streamID}); err != nil {
		cleanupStream(false)
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "host unreachable"})
		return
	}
	openTimer := time.NewTimer(5 * time.Second)
	select {
	case err := <-st.openCh:
		openTimer.Stop()
		if err != nil {
			cleanupStream(false)
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": "target sshd unavailable on host"})
			return
		}
	case <-openTimer.C:
		cleanupStream(true)
		writeJSON(w, http.StatusGatewayTimeout, map[string]string{"error": "host did not answer stream open"})
		return
	case <-r.Context().Done():
		openTimer.Stop()
		cleanupStream(true)
		return
	}

	clientConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		cleanupStream(true)
		return
	}
	clientConn.SetReadLimit(relayproto.MaxPayload)
	defer func() {
		cleanupStream(true)
		_ = clientConn.Close(websocket.StatusNormalClosure, "done")
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Pump Host -> Client.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			select {
			case payload := <-st.dataCh:
				wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
				err := clientConn.Write(wctx, websocket.MessageBinary, payload)
				wcancel()
				if err != nil {
					return
				}
			case <-st.closed:
				// Drain remaining buffered data before closing cleanly.
				for {
					select {
					case payload := <-st.dataCh:
						wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
						_ = clientConn.Write(wctx, websocket.MessageBinary, payload)
						wcancel()
					default:
						return
					}
				}
			case <-ctx.Done():
				return
			}
		}
	}()

	// Periodic WebSocket ping to detect silently dropped mobile sockets and release host streams.
	if s.clientPingInterval > 0 && s.clientPingTimeout > 0 {
		pingInterval, pingTimeout, maxMisses := s.clientPingInterval, s.clientPingTimeout, s.clientPingMaxMisses
		wg.Add(1)
		go func() {
			defer wg.Done()
			runClientPingLoop(ctx, cancel, clientConn.Ping, pingInterval, pingTimeout, maxMisses)
		}()
	}

	// Pump Client -> Host.
	for {
		msgType, payload, err := clientConn.Read(ctx)
		if err != nil {
			cancel()
			break
		}
		if msgType != websocket.MessageBinary || len(payload) == 0 {
			continue
		}
		for len(payload) > 0 {
			chunk := payload
			if len(chunk) > relayproto.MaxPayload {
				chunk = payload[:relayproto.MaxPayload]
			}
			payload = payload[len(chunk):]
			if err := hs.writeFrame(hs.ctx, relayproto.Frame{
				Type:     relayproto.FrameData,
				StreamID: streamID,
				Payload:  chunk,
			}); err != nil {
				cancel()
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
	}
	wg.Wait()
}

// handleTunnelHost handles on-demand cross-POP host data connections matched by one-time ticket.
func (s *Server) handleTunnelHost(w http.ResponseWriter, r *http.Request) {
	tok, ok := s.store.Authenticate(bearerToken(r), relayproto.ScopeHost)
	if !ok || tok.HostID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	ticketID := strings.TrimSpace(r.URL.Query().Get("ticket"))
	s.mu.Lock()
	tk := s.tickets[ticketID]
	if tk != nil {
		delete(s.tickets, ticketID)
	}
	s.mu.Unlock()
	if tk == nil || tk.hostID != tok.HostID || time.Now().After(tk.expiresAt) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "invalid or expired ticket"})
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	select {
	case tk.hostConn <- conn:
	case <-time.After(5 * time.Second):
		_ = conn.Close(websocket.StatusGoingAway, "client gone")
	}
}

// runClientPingLoop periodically probes a client WebSocket and cancels ctx
// only after maxMisses consecutive ping failures, tolerating brief mobile
// background/5G pauses without leaking timers or goroutines.
func runClientPingLoop(
	ctx context.Context,
	cancel context.CancelFunc,
	ping func(context.Context) error,
	interval time.Duration,
	timeout time.Duration,
	maxMisses int,
) {
	if ping == nil || interval <= 0 || timeout <= 0 {
		return
	}
	if maxMisses <= 0 {
		maxMisses = 1
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	misses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(ctx, timeout)
			err := ping(pctx)
			pcancel()
			if ctx.Err() != nil {
				return
			}
			if err == nil {
				misses = 0
				continue
			}
			misses++
			if misses >= maxMisses {
				if cancel != nil {
					cancel()
				}
				return
			}
		}
	}
}
