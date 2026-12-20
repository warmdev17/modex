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
	Mode                      string // "all" | "control" | "edge"
	POPID                     string
	Region                    string
	PublicWSURL               string
	PublicPingURL             string
	TLSPin                    string
	ExtraPOPs                 []relayproto.RelayPOP
	MaxStreamsPerHost         int           // 0 = default (16), < 0 = unlimited
	MaxStreamsPerOwner        int           // 0 = default (32), < 0 = unlimited
	MaxTotalStreams           int           // 0 = default (512), < 0 = unlimited
	MaxPushSubsPerOwner       int           // 0 = default (8), < 0 = unlimited
	ClientIdleTimeout         time.Duration // 0 = default (15m), < 0 = disabled
	CleanupInterval           time.Duration // 0 = default (1m), < 0 = disabled
	StreamBackpressureTimeout time.Duration // 0 = default (15s), < 0 = disabled
	Auth                      AuthConfig
	FCM                       PushSender
}

const (
	defaultMaxStreamsPerHost         = 16
	defaultMaxStreamsPerOwner        = 32
	defaultMaxTotalStreams           = 512
	defaultMaxPushSubsPerOwner       = 8
	defaultClientIdleTimeout         = 15 * time.Minute
	defaultCleanupInterval           = 1 * time.Minute
	defaultStreamBackpressureTimeout = 15 * time.Second
)

type ServerStats struct {
	OnlineHosts         int `json:"online_hosts"`
	TotalStreams        int `json:"total_streams"`
	PushSubscribers     int `json:"push_subscribers"`
	PendingDeviceAuths  int `json:"pending_device_auths"`
	PendingOAuthStates  int `json:"pending_oauth_states"`
	PendingOAuthTickets int `json:"pending_oauth_tickets"`
	PendingTickets      int `json:"pending_tickets"`
}

type Server struct {
	cfg             Config
	store           *Store
	limiter         *rateLimiter
	pushLimiter     *rateLimiter
	authFailLimiter *rateLimiter
	fcm             PushSender

	mu                   sync.RWMutex
	hosts                map[string]*hostSession
	activeStreamsByOwner map[string]int
	totalActiveStreams   int
	tickets              map[string]*rendezvousTicket
	deviceAuths          map[string]*deviceAuthEntry
	oauthStates          map[string]oauthStateEntry
	oauthTickets         map[string]oauthTicketEntry
	nextSeq              atomic.Uint32
	closed               bool
	done                 chan struct{}
	closeOne             sync.Once
	bgWG                 sync.WaitGroup
	clientPingInterval   time.Duration
	clientPingTimeout    time.Duration
	clientPingMaxMisses  int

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
	id           uint32
	openCh       chan error
	notifyCh     chan struct{}
	closed       chan struct{}
	evictCh      chan struct{}
	closeOnce    sync.Once
	evictOnce    sync.Once
	mu           sync.Mutex
	queue        [][]byte
	queuedBytes  int
	stalledSince time.Time
	isClosed     bool
	evicted      bool
	cancelWrite  context.CancelFunc
}

const (
	maxStreamQueueFrames    = 256
	maxStreamOverflowFrames = 512
	maxStreamOverflowBytes  = 8 * 1024 * 1024
)

func newClientStream(id uint32) *clientStream {
	return &clientStream{
		id:       id,
		openCh:   make(chan error, 1),
		notifyCh: make(chan struct{}, 1),
		closed:   make(chan struct{}),
		evictCh:  make(chan struct{}),
	}
}

func (cs *clientStream) setCancelWrite(fn context.CancelFunc) {
	cs.mu.Lock()
	alreadyEvicted := cs.evicted
	if !alreadyEvicted {
		cs.cancelWrite = fn
	}
	cs.mu.Unlock()
	if alreadyEvicted && fn != nil {
		fn()
	}
}

// enqueue appends a FrameData payload in O(1) without blocking the host WebSocket reader.
// Returns false if the consumer exceeded overflow bounds or StreamBackpressureTimeout and must be evicted.
func (cs *clientStream) enqueue(payload []byte, now time.Time, bpTimeout time.Duration) bool {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.isClosed || cs.evicted {
		return true
	}
	if len(cs.queue) >= maxStreamOverflowFrames || cs.queuedBytes+len(payload) > maxStreamOverflowBytes {
		return false
	}
	if len(cs.queue) >= maxStreamQueueFrames {
		if cs.stalledSince.IsZero() {
			cs.stalledSince = now
		} else if bpTimeout > 0 && now.Sub(cs.stalledSince) >= bpTimeout {
			return false
		}
	} else {
		cs.stalledSince = time.Time{}
	}
	cs.queue = append(cs.queue, payload)
	cs.queuedBytes += len(payload)
	select {
	case cs.notifyCh <- struct{}{}:
	default:
	}
	return true
}

func (cs *clientStream) dequeue() ([]byte, bool, bool) {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	if cs.evicted {
		return nil, false, true
	}
	if len(cs.queue) == 0 {
		return nil, false, false
	}
	p := cs.queue[0]
	cs.queue[0] = nil
	cs.queue = cs.queue[1:]
	cs.queuedBytes -= len(p)
	if len(cs.queue) == 0 {
		cs.queue = nil
	}
	if len(cs.queue) < maxStreamQueueFrames {
		cs.stalledSince = time.Time{}
	}
	return p, true, false
}

func (cs *clientStream) close() {
	cs.mu.Lock()
	cs.isClosed = true
	cs.mu.Unlock()
	cs.closeOnce.Do(func() { close(cs.closed) })
}

func (cs *clientStream) evict() {
	var cancelFn context.CancelFunc
	cs.mu.Lock()
	cs.evicted = true
	cs.isClosed = true
	cs.queue = nil
	cs.queuedBytes = 0
	cancelFn = cs.cancelWrite
	cs.mu.Unlock()
	if cancelFn != nil {
		cancelFn()
	}
	cs.evictOnce.Do(func() { close(cs.evictCh) })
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
	if cfg.MaxStreamsPerHost == 0 {
		cfg.MaxStreamsPerHost = defaultMaxStreamsPerHost
	}
	if cfg.MaxStreamsPerOwner == 0 {
		cfg.MaxStreamsPerOwner = defaultMaxStreamsPerOwner
	}
	if cfg.MaxTotalStreams == 0 {
		cfg.MaxTotalStreams = defaultMaxTotalStreams
	}
	if cfg.MaxPushSubsPerOwner == 0 {
		cfg.MaxPushSubsPerOwner = defaultMaxPushSubsPerOwner
	}
	if cfg.ClientIdleTimeout == 0 {
		cfg.ClientIdleTimeout = defaultClientIdleTimeout
	}
	if cfg.CleanupInterval == 0 {
		cfg.CleanupInterval = defaultCleanupInterval
	}
	if cfg.StreamBackpressureTimeout == 0 {
		cfg.StreamBackpressureTimeout = defaultStreamBackpressureTimeout
	}
	pushCtx, pushCancel := context.WithCancel(context.Background())
	srv := &Server{
		cfg:                  cfg,
		store:                store,
		limiter:              newRateLimiter(),
		pushLimiter:          newRateLimiter(),
		authFailLimiter:      newRateLimiter(),
		fcm:                  cfg.FCM,
		hosts:                map[string]*hostSession{},
		activeStreamsByOwner: map[string]int{},
		tickets:              map[string]*rendezvousTicket{},
		deviceAuths:          map[string]*deviceAuthEntry{},
		oauthStates:          map[string]oauthStateEntry{},
		oauthTickets:         map[string]oauthTicketEntry{},
		done:                 make(chan struct{}),
		clientPingInterval:   30 * time.Second,
		clientPingTimeout:    15 * time.Second,
		clientPingMaxMisses:  2,
		pushHistory:          map[string]*ownerPushHistory{},
		pushSubs:             map[string]map[*pushSubscriber]struct{}{},
		pushCtx:              pushCtx,
		pushCancel:           pushCancel,
	}
	if cfg.CleanupInterval > 0 {
		srv.bgWG.Add(1)
		go srv.runJanitor()
	}
	return srv
}

func (s *Server) Stats() ServerStats {
	s.mu.RLock()
	st := ServerStats{
		OnlineHosts:         len(s.hosts),
		TotalStreams:        s.totalActiveStreams,
		PendingDeviceAuths:  len(s.deviceAuths),
		PendingOAuthStates:  len(s.oauthStates),
		PendingOAuthTickets: len(s.oauthTickets),
		PendingTickets:      len(s.tickets),
	}
	s.mu.RUnlock()

	s.pushMu.Lock()
	for _, subs := range s.pushSubs {
		st.PushSubscribers += len(subs)
	}
	s.pushMu.Unlock()
	return st
}

func (s *Server) sweepExpired(now time.Time) {
	var expiredTokenIDs []string
	s.mu.Lock()
	for k, v := range s.deviceAuths {
		if now.After(v.ExpiresAt) {
			if v.TokenID != "" {
				expiredTokenIDs = append(expiredTokenIDs, v.TokenID)
			}
			delete(s.deviceAuths, k)
		}
	}
	for k, v := range s.oauthStates {
		if now.After(v.ExpiresAt) {
			delete(s.oauthStates, k)
		}
	}
	for k, v := range s.oauthTickets {
		if now.After(v.ExpiresAt) {
			delete(s.oauthTickets, k)
		}
	}
	for k, v := range s.tickets {
		if now.After(v.expiresAt) {
			delete(s.tickets, k)
		}
	}
	s.mu.Unlock()
	for _, id := range expiredTokenIDs {
		_ = s.store.RevokeToken(id)
	}

	s.sweepPushHistory(now)
	s.limiter.Sweep(now)
	s.pushLimiter.Sweep(now)
	s.authFailLimiter.Sweep(now)
}

func (s *Server) runJanitor() {
	defer s.bgWG.Done()
	ticker := time.NewTicker(s.cfg.CleanupInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.done:
			return
		case now := <-ticker.C:
			s.sweepExpired(now)
		}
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
		s.bgWG.Wait()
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
	if _, ok := s.authenticateBearer(w, r, relayproto.ScopeClient, relayproto.ScopeHost, relayproto.ScopeEdge); !ok {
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
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, relayproto.HostsResponse{Hosts: s.hostSummariesForOwner(tok.OwnerID)})
}

func (hs *hostSession) writeFrame(ctx context.Context, f relayproto.Frame) error {
	raw, err := relayproto.Encode(f)
	if err != nil {
		return err
	}
	hs.writeMu.Lock()
	defer hs.writeMu.Unlock()
	wctx, cancel := context.WithTimeout(ctx, 25*time.Second)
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
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeHost)
	if !ok {
		return
	}
	if tok.HostID == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !s.limiter.Allow("hostws:"+tok.HostID, 30, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many host reconnects; retry shortly"})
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

	// Periodic WebSocket ping to keep NAT/mobile firewalls alive and detect dead hosts without dropping on a single jitter spike.
	go runClientPingLoop(ctx, cancel, conn.Ping, 25*time.Second, 10*time.Second, 2)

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
			if !s.limiter.Allow("hostupd:"+tok.HostID, 12, time.Minute) {
				continue
			}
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
			if st != nil && !st.enqueue(frame.Payload, time.Now(), s.cfg.StreamBackpressureTimeout) {
				hs.mu.Lock()
				_, active := hs.streams[frame.StreamID]
				delete(hs.streams, frame.StreamID)
				hs.mu.Unlock()
				st.evict()
				if active {
					go func(id uint32) {
						_ = hs.writeFrame(ctx, relayproto.Frame{Type: relayproto.FrameClose, StreamID: id})
					}(frame.StreamID)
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
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeClient)
	if !ok {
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
	if !s.limiter.Allow("clientws:"+tok.OwnerID, 60, time.Minute) {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "too many tunnel requests; try again later"})
		return
	}

	streamID := s.nextSeq.Add(1)
	if streamID == 0 {
		streamID = s.nextSeq.Add(1)
	}
	st := newClientStream(streamID)

	// Acquire Server lock before hostSession lock (s.mu -> hs.mu).
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "relay shutting down"})
		return
	}
	hs := s.hosts[hostID]
	if hs == nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "host is offline"})
		return
	}
	if s.cfg.MaxTotalStreams > 0 && s.totalActiveStreams >= s.cfg.MaxTotalStreams {
		s.mu.Unlock()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "relay stream capacity reached"})
		return
	}
	if s.cfg.MaxStreamsPerOwner > 0 && s.activeStreamsByOwner[tok.OwnerID] >= s.cfg.MaxStreamsPerOwner {
		s.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "account stream limit reached"})
		return
	}
	hs.mu.Lock()
	if hs.maxStreams > 0 && len(hs.streams) >= hs.maxStreams {
		hs.mu.Unlock()
		s.mu.Unlock()
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "host stream limit reached"})
		return
	}
	hs.streams[streamID] = st
	hs.mu.Unlock()
	s.totalActiveStreams++
	s.activeStreamsByOwner[tok.OwnerID]++
	s.mu.Unlock()

	var releaseQuotaOnce sync.Once
	cleanupStream := func(notifyHost bool) {
		hs.mu.Lock()
		_, stillThere := hs.streams[streamID]
		delete(hs.streams, streamID)
		hs.mu.Unlock()
		st.close()
		releaseQuotaOnce.Do(func() {
			s.mu.Lock()
			if s.totalActiveStreams > 0 {
				s.totalActiveStreams--
			}
			if cur := s.activeStreamsByOwner[tok.OwnerID]; cur <= 1 {
				delete(s.activeStreamsByOwner, tok.OwnerID)
			} else {
				s.activeStreamsByOwner[tok.OwnerID] = cur - 1
			}
			s.mu.Unlock()
		})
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
	var lastActivity atomic.Int64
	lastActivity.Store(time.Now().UnixNano())
	var idleClosed atomic.Bool
	defer func() {
		cleanupStream(true)
		closeReason := "done"
		if idleClosed.Load() {
			closeReason = "idle timeout"
		}
		_ = clientConn.Close(websocket.StatusNormalClosure, closeReason)
	}()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	writeCtx, writeCancel := context.WithCancel(ctx)
	st.setCancelWrite(writeCancel)
	defer writeCancel()

	// Pump Host -> Client.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		for {
			payload, ok, evicted := st.dequeue()
			if evicted {
				return
			}
			if !ok {
				select {
				case <-st.evictCh:
					return
				case <-st.notifyCh:
					continue
				case <-st.closed:
					// Drain remaining buffered data only on graceful close; abort immediately on write failure.
					for {
						p, ok2, ev2 := st.dequeue()
						if ev2 || !ok2 {
							return
						}
						wctx, wcancel := context.WithTimeout(writeCtx, 5*time.Second)
						wErr := clientConn.Write(wctx, websocket.MessageBinary, p)
						wcancel()
						if wErr != nil {
							return
						}
					}
				case <-writeCtx.Done():
					return
				}
			}
			if len(payload) > 0 {
				lastActivity.Store(time.Now().UnixNano())
			}
			wctx, wcancel := context.WithTimeout(writeCtx, 25*time.Second)
			err := clientConn.Write(wctx, websocket.MessageBinary, payload)
			wcancel()
			if err != nil {
				return
			}
		}
	}()

	// Reap idle tunnels that carry no application data (WebSocket ping/pong alone does not reset activity).
	if idleTimeout := s.cfg.ClientIdleTimeout; idleTimeout > 0 {
		tickInterval := idleTimeout / 4
		if tickInterval > 30*time.Second {
			tickInterval = 30 * time.Second
		}
		if tickInterval < 10*time.Millisecond {
			tickInterval = 10 * time.Millisecond
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			ticker := time.NewTicker(tickInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if time.Since(time.Unix(0, lastActivity.Load())) >= idleTimeout {
						idleClosed.Store(true)
						cancel()
						return
					}
				}
			}
		}()
	}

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
		lastActivity.Store(time.Now().UnixNano())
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
	tok, ok := s.authenticateBearer(w, r, relayproto.ScopeHost)
	if !ok {
		return
	}
	if tok.HostID == "" {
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
