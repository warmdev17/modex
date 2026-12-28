package relayclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

const (
	defaultPingInterval    = 10 * time.Second
	defaultPingTimeout     = 10 * time.Second
	defaultPingMaxMisses   = 2
	defaultIPCheckInterval = 2 * time.Second
	maxOpenStreams         = 128
	maxConcurrentPOPDials  = 64
)

func isLoopbackHostname(host string) bool {
	h := strings.ToLower(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
	return h == "127.0.0.1" || h == "localhost" || h == "::1"
}

func validateRelayEndpointURL(raw string, ws bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return nil, fmt.Errorf("invalid relay endpoint URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if ws {
		if scheme == "wss" || (scheme == "ws" && isLoopbackHostname(u.Hostname())) {
			return u, nil
		}
		return nil, fmt.Errorf("relay WebSocket URL must use wss:// (or ws:// on loopback)")
	}
	if scheme == "https" || (scheme == "http" && isLoopbackHostname(u.Hostname())) {
		return u, nil
	}
	return nil, fmt.Errorf("relay HTTP URL must use https:// (or http:// on loopback)")
}

func validateOptionalTLSPin(pin string) error {
	trimmed := strings.TrimSpace(pin)
	if trimmed != "" && !relayproto.ValidTLSPin(trimmed) {
		return fmt.Errorf("invalid relay TLS pin format")
	}
	return nil
}

type Client struct {
	cfg             Config
	pingInterval    time.Duration
	pingTimeout     time.Duration
	pingMaxMisses   int
	ipCheckInterval time.Duration
	hasLocalIP      func(netip.Addr) bool
	authKeysMu      sync.Mutex
	authKeysSeq     atomic.Uint64
}

func New(cfg Config) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Client{cfg: cfg}, nil
}

func (c *Client) effectivePingInterval() time.Duration {
	if c.pingInterval > 0 {
		return c.pingInterval
	}
	return defaultPingInterval
}

func (c *Client) effectivePingTimeout() time.Duration {
	if c.pingTimeout > 0 {
		return c.pingTimeout
	}
	return defaultPingTimeout
}

func (c *Client) effectivePingMaxMisses() int {
	if c.pingMaxMisses > 0 {
		return c.pingMaxMisses
	}
	return defaultPingMaxMisses
}

func runHostPingLoop(
	ctx context.Context,
	onAbort func(),
	ping func(context.Context) error,
	interval, timeout time.Duration,
	maxMisses int,
) {
	if ping == nil || onAbort == nil || interval <= 0 || timeout <= 0 {
		return
	}
	if maxMisses < 1 {
		maxMisses = 1
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	consecutiveMisses := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			pctx, pcancel := context.WithTimeout(ctx, timeout)
			perr := ping(pctx)
			pcancel()
			if ctx.Err() != nil {
				return
			}
			if perr != nil {
				consecutiveMisses++
				if consecutiveMisses >= maxMisses {
					onAbort()
					return
				}
			} else {
				consecutiveMisses = 0
			}
		}
	}
}

func (c *Client) effectiveIPCheckInterval() time.Duration {
	if c.ipCheckInterval > 0 {
		return c.ipCheckInterval
	}
	return defaultIPCheckInterval
}

func (c *Client) localIPPresent(target netip.Addr) bool {
	if c.hasLocalIP != nil {
		return c.hasLocalIP(target)
	}
	return hasLocalInterfaceIP(target)
}

func hasLocalInterfaceIP(target netip.Addr) bool {
	if !target.IsValid() {
		return false
	}
	target = target.Unmap()
	ifaces, err := net.Interfaces()
	if err != nil {
		return true
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			addr, ok := netip.AddrFromSlice(ipNet.IP)
			if !ok {
				continue
			}
			if addr.Unmap() == target {
				return true
			}
		}
	}
	return false
}

func (c *Client) httpClient(tlsPin string) *http.Client {
	return c.httpClientWithObserver(tlsPin, nil)
}

// NewHTTPClient returns an HTTP/TLS client enforcing optional Modex certificate pinning.
func NewHTTPClient(tlsPin string) *http.Client {
	return (&Client{}).httpClient(tlsPin)
}

func (c *Client) httpClientWithObserver(tlsPin string, onLocalIP func(netip.Addr)) *http.Client {
	dialer := &net.Dialer{
		Timeout: 10 * time.Second,
		KeepAliveConfig: net.KeepAliveConfig{
			Enable:   true,
			Idle:     10 * time.Second,
			Interval: 5 * time.Second,
			Count:    3,
		},
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetNoDelay(true)
				if onLocalIP != nil {
					if laddr, ok := tcp.LocalAddr().(*net.TCPAddr); ok {
						if ip, ok := netip.AddrFromSlice(laddr.IP); ok {
							onLocalIP(ip.Unmap())
						}
					}
				}
			}
			return conn, nil
		},
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
	}
	if tlsPin != "" {
		tr.TLSClientConfig = &tls.Config{
			MinVersion:            tls.VersionTLS12,
			InsecureSkipVerify:    true,
			VerifyPeerCertificate: relayproto.VerifyPinnedCert(tlsPin),
		}
	}
	return &http.Client{Transport: tr}
}

func (c *Client) FetchRelays(ctx context.Context) ([]relayproto.RelayPOP, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.ControlURL+"/v1/relays", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.HostToken)
	hc := c.httpClient(c.cfg.TLSPin)
	defer hc.CloseIdleConnections()
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch relays: status %d", resp.StatusCode)
	}
	var body relayproto.RelaysResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Relays, nil
}

func (c *Client) FetchAuthorizedKeys(ctx context.Context) ([]relayproto.SSHKeySummary, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.cfg.ControlURL+"/v1/host/authorized-keys", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.cfg.HostToken)
	hc := c.httpClient(c.cfg.TLSPin)
	defer hc.CloseIdleConnections()
	resp, err := hc.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch authorized keys: status %d", resp.StatusCode)
	}
	var body relayproto.AuthorizedKeysPayload
	if err := json.NewDecoder(io.LimitReader(resp.Body, 256*1024)).Decode(&body); err != nil {
		return nil, err
	}
	return body.Keys, nil
}

func (c *Client) syncAuthorizedKeys(keys []relayproto.SSHKeySummary) {
	if c.cfg.NoSyncSSHKeys {
		return
	}
	c.authKeysMu.Lock()
	defer c.authKeysMu.Unlock()
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		_ = SyncAuthorizedKeys(home, keys)
	}
}

func (c *Client) syncAuthorizedKeysIfSeq(seq uint64, keys []relayproto.SSHKeySummary) bool {
	if c.cfg.NoSyncSSHKeys {
		return false
	}
	c.authKeysMu.Lock()
	defer c.authKeysMu.Unlock()
	if c.authKeysSeq.Load() != seq {
		return false
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		_ = SyncAuthorizedKeys(home, keys)
	}
	return true
}

func (c *Client) syncAuthorizedKeysPush(keys []relayproto.SSHKeySummary) {
	c.authKeysSeq.Add(1)
	c.syncAuthorizedKeys(keys)
}

// ProbePOPs concurrently measures RTT in milliseconds to each healthy POP.
func (c *Client) ProbePOPs(ctx context.Context, pops []relayproto.RelayPOP) map[string]int {
	rtts := map[string]int{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, pop := range pops {
		if !pop.Healthy || pop.PingURL == "" {
			continue
		}
		if _, err := validateRelayEndpointURL(pop.PingURL, false); err != nil {
			continue
		}
		if err := validateOptionalTLSPin(pop.TLSPin); err != nil {
			continue
		}
		wg.Add(1)
		go func(p relayproto.RelayPOP) {
			defer wg.Done()
			pin := p.TLSPin
			if pin == "" && sameHost(p.PingURL, c.cfg.ControlURL) {
				pin = c.cfg.TLSPin
			}
			hc := c.httpClient(pin)
			defer hc.CloseIdleConnections()
			best := -1
			for attempt := 0; attempt < 2; attempt++ {
				pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
				req, err := http.NewRequestWithContext(pctx, http.MethodGet, p.PingURL, nil)
				if err != nil {
					cancel()
					break
				}
				start := time.Now()
				resp, err := hc.Do(req)
				elapsed := int(time.Since(start).Milliseconds())
				cancel()
				if err != nil {
					continue
				}
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					if elapsed < 1 {
						elapsed = 1
					}
					if best < 0 || elapsed < best {
						best = elapsed
					}
				}
			}
			if best >= 0 {
				mu.Lock()
				rtts[p.ID] = best
				mu.Unlock()
			}
		}(pop)
	}
	wg.Wait()
	return rtts
}

func (c *Client) fallbackPOP() relayproto.RelayPOP {
	wsURL := strings.Replace(c.cfg.ControlURL, "https://", "wss://", 1)
	wsURL = strings.Replace(wsURL, "http://", "ws://", 1)
	return relayproto.RelayPOP{
		ID:      "default",
		WSURL:   wsURL,
		PingURL: c.cfg.ControlURL + "/v1/ping",
		TLSPin:  c.cfg.TLSPin,
		Healthy: true,
	}
}

// Run maintains a persistent outbound connection to the lowest-RTT Edge POP until ctx is canceled.
func (c *Client) Run(ctx context.Context) error {
	backoff := 500 * time.Millisecond
	const maxBackoff = 15 * time.Second

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		start := time.Now()
		err := c.runOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		// Reset backoff if the session stayed healthy for at least 30 seconds.
		if time.Since(start) >= 30*time.Second {
			backoff = 500 * time.Millisecond
		}
		_ = err
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (c *Client) runOnce(ctx context.Context) error {
	setupCtx, setupCancel := context.WithTimeout(ctx, 5*time.Second)
	pops, err := c.FetchRelays(setupCtx)
	var chosen relayproto.RelayPOP
	var rtts map[string]int
	if err == nil && len(pops) > 0 {
		probeCtx, probeCancel := context.WithTimeout(ctx, 4*time.Second)
		rtts = c.ProbePOPs(probeCtx, pops)
		probeCancel()
		if best, ok := relayproto.SelectBestPOP(rtts, nil, "", pops); ok {
			chosen = best
		}
	}
	setupCancel()
	if chosen.WSURL == "" {
		chosen = c.fallbackPOP()
	}
	if _, err := validateRelayEndpointURL(chosen.WSURL, true); err != nil {
		return err
	}
	pin := chosen.TLSPin
	if pin == "" && sameHost(chosen.WSURL, c.cfg.ControlURL) {
		pin = c.cfg.TLSPin
	}
	if err := validateOptionalTLSPin(pin); err != nil {
		return err
	}

	var boundIP atomic.Pointer[netip.Addr]
	hc := c.httpClientWithObserver(pin, func(addr netip.Addr) {
		if addr.IsValid() {
			copyAddr := addr
			boundIP.Store(&copyAddr)
		}
	})
	defer hc.CloseIdleConnections()

	dialCtx, dialCancel := context.WithTimeout(ctx, 15*time.Second)
	conn, _, err := websocket.Dial(dialCtx, strings.TrimRight(chosen.WSURL, "/")+"/v1/host/ws", &websocket.DialOptions{
		HTTPClient:      hc,
		HTTPHeader:      http.Header{"Authorization": []string{"Bearer " + c.cfg.HostToken}},
		CompressionMode: websocket.CompressionDisabled,
	})
	dialCancel()
	if err != nil {
		return err
	}

	sessCtx, sessCancel := context.WithCancel(ctx)
	defer sessCancel()

	var aborted atomic.Bool
	abortSession := func() {
		aborted.Store(true)
		sessCancel()
		_ = conn.CloseNow()
	}
	defer func() {
		if aborted.Load() {
			_ = conn.CloseNow()
		} else {
			_ = conn.Close(websocket.StatusNormalClosure, "shutdown")
		}
	}()
	conn.SetReadLimit(relayproto.HeaderSize + relayproto.MaxPayload)

	// Active WebSocket Ping/Pong heartbeat tolerates transient jitter before aborting blackholed NAT/TCP drops.
	go runHostPingLoop(sessCtx, abortSession, conn.Ping, c.effectivePingInterval(), c.effectivePingTimeout(), c.effectivePingMaxMisses())

	// Fast local-IP watcher aborts stale sockets within seconds after Wi-Fi/DHCP changes.
	if ip := boundIP.Load(); ip != nil && ip.IsValid() && (!ip.IsLoopback() || c.hasLocalIP != nil) {
		go func(expected netip.Addr) {
			ticker := time.NewTicker(c.effectiveIPCheckInterval())
			defer ticker.Stop()
			for {
				select {
				case <-sessCtx.Done():
					return
				case <-ticker.C:
					if !c.localIPPresent(expected) {
						abortSession()
						return
					}
				}
			}
		}(*ip)
	}

	var writeMu sync.Mutex
	sendFrame := func(f relayproto.Frame) error {
		raw, err := relayproto.Encode(f)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(sessCtx, 25*time.Second)
		defer wcancel()
		return conn.Write(wctx, websocket.MessageBinary, raw)
	}

	// Report initial metadata (including SSH bootstrap user/pin) and POP RTTs.
	sshUser := c.cfg.SSHUser
	if sshUser == "" {
		sshUser = currentUsername()
	}
	sshPin := c.cfg.SSHHostPin
	if sshPin == "" {
		sshPin = DetectLocalSSHHostPin(c.cfg.TargetAddr)
	}
	updRaw, _ := json.Marshal(relayproto.HostUpdate{
		Name:         c.cfg.HostName,
		Kind:         relayproto.HostKindRelay,
		POPRTTs:      rtts,
		Capabilities: []string{"ssh_tcp", "sftp"},
		SSHUser:      sshUser,
		SSHHostPin:   sshPin,
		StateDir:     c.cfg.StateDir,
	})
	if err := sendFrame(relayproto.Frame{Type: relayproto.FrameHostUpdate, Payload: updRaw}); err != nil {
		return err
	}
	if !c.cfg.NoSyncSSHKeys {
		go func() {
			seq := c.authKeysSeq.Load()
			if keys, err := c.FetchAuthorizedKeys(sessCtx); err == nil {
				c.syncAuthorizedKeysIfSeq(seq, keys)
			}
		}()
	}

	var streamMu sync.Mutex
	streams := map[uint32]net.Conn{}
	reservedStreams := map[uint32]struct{}{}
	popDialSem := make(chan struct{}, maxConcurrentPOPDials)
	closeStream := func(id uint32, notify bool) {
		streamMu.Lock()
		tc, ok := streams[id]
		delete(streams, id)
		delete(reservedStreams, id)
		streamMu.Unlock()
		if ok && tc != nil {
			_ = tc.Close()
		}
		if notify && ok {
			_ = sendFrame(relayproto.Frame{Type: relayproto.FrameClose, StreamID: id})
		}
	}
	defer func() {
		streamMu.Lock()
		all := make([]net.Conn, 0, len(streams))
		for _, tc := range streams {
			all = append(all, tc)
		}
		streams = map[uint32]net.Conn{}
		streamMu.Unlock()
		for _, tc := range all {
			_ = tc.Close()
		}
	}()

	// Periodically refresh POP RTTs for multi-POP optimal routing.
	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-ticker.C:
				freshPOPs, err := c.FetchRelays(sessCtx)
				if err != nil || len(freshPOPs) == 0 {
					continue
				}
				freshRTTs := c.ProbePOPs(sessCtx, freshPOPs)
				if len(freshRTTs) == 0 {
					continue
				}
				b, _ := json.Marshal(relayproto.HostUpdate{
					Name:         c.cfg.HostName,
					Kind:         relayproto.HostKindRelay,
					POPRTTs:      freshRTTs,
					Capabilities: []string{"ssh_tcp", "sftp"},
				})
				_ = sendFrame(relayproto.Frame{Type: relayproto.FrameHostUpdate, Payload: b})
			}
		}
	}()

	for {
		msgType, raw, err := conn.Read(sessCtx)
		if err != nil {
			return err
		}
		if msgType != websocket.MessageBinary {
			continue
		}
		frame, err := relayproto.Decode(raw)
		if err != nil {
			return err
		}
		switch frame.Type {
		case relayproto.FramePing:
			_ = sendFrame(relayproto.Frame{Type: relayproto.FramePong, Payload: frame.Payload})
		case relayproto.FramePong:
			// Heartbeat response; connection is healthy.
		case relayproto.FrameOpen:
			id := frame.StreamID
			streamMu.Lock()
			if _, exists := streams[id]; exists {
				streamMu.Unlock()
				_ = sendFrame(relayproto.Frame{Type: relayproto.FrameOpenErr, StreamID: id, Payload: []byte("duplicate stream id")})
				continue
			}
			if _, dialing := reservedStreams[id]; dialing {
				streamMu.Unlock()
				_ = sendFrame(relayproto.Frame{Type: relayproto.FrameOpenErr, StreamID: id, Payload: []byte("duplicate stream id")})
				continue
			}
			if len(streams)+len(reservedStreams) >= maxOpenStreams {
				streamMu.Unlock()
				_ = sendFrame(relayproto.Frame{Type: relayproto.FrameOpenErr, StreamID: id, Payload: []byte("stream limit reached")})
				continue
			}
			reservedStreams[id] = struct{}{}
			streamMu.Unlock()
			go func() {
				d := net.Dialer{Timeout: 3 * time.Second}
				tc, err := d.DialContext(sessCtx, "tcp", c.cfg.TargetAddr)
				if err != nil {
					streamMu.Lock()
					delete(reservedStreams, id)
					streamMu.Unlock()
					_ = sendFrame(relayproto.Frame{Type: relayproto.FrameOpenErr, StreamID: id, Payload: []byte("local target unreachable")})
					return
				}
				if tcp, ok := tc.(*net.TCPConn); ok {
					_ = tcp.SetNoDelay(true)
					_ = tcp.SetKeepAlive(true)
					_ = tcp.SetKeepAlivePeriod(30 * time.Second)
				}
				streamMu.Lock()
				delete(reservedStreams, id)
				if sessCtx.Err() != nil {
					streamMu.Unlock()
					_ = tc.Close()
					return
				}
				if _, exists := streams[id]; exists {
					streamMu.Unlock()
					_ = tc.Close()
					_ = sendFrame(relayproto.Frame{Type: relayproto.FrameOpenErr, StreamID: id, Payload: []byte("duplicate stream id")})
					return
				}
				streams[id] = tc
				streamMu.Unlock()
				if err := sendFrame(relayproto.Frame{Type: relayproto.FrameOpenOK, StreamID: id}); err != nil {
					closeStream(id, false)
					return
				}
				buf := make([]byte, 32*1024)
				for {
					n, rerr := tc.Read(buf)
					if n > 0 {
						chunk := make([]byte, n)
						copy(chunk, buf[:n])
						if werr := sendFrame(relayproto.Frame{Type: relayproto.FrameData, StreamID: id, Payload: chunk}); werr != nil {
							closeStream(id, false)
							return
						}
					}
					if rerr != nil {
						closeStream(id, true)
						return
					}
				}
			}()
		case relayproto.FrameData:
			streamMu.Lock()
			tc := streams[frame.StreamID]
			streamMu.Unlock()
			if tc != nil && len(frame.Payload) > 0 {
				if _, err := tc.Write(frame.Payload); err != nil {
					closeStream(frame.StreamID, true)
				}
			}
		case relayproto.FrameClose:
			closeStream(frame.StreamID, false)
		case relayproto.FrameDialPOP:
			var cmd relayproto.DialPOPCommand
			if json.Unmarshal(frame.Payload, &cmd) == nil && cmd.POPURL != "" && cmd.Ticket != "" {
				if _, err := validateRelayEndpointURL(cmd.POPURL, true); err != nil {
					continue
				}
				if err := validateOptionalTLSPin(cmd.TLSPin); err != nil {
					continue
				}
				select {
				case popDialSem <- struct{}{}:
					go func(command relayproto.DialPOPCommand) {
						defer func() { <-popDialSem }()
						c.handleDialPOP(sessCtx, command)
					}(cmd)
				default:
					// Concurrent POP dial cap reached; drop excess request safely.
				}
			}
		case relayproto.FrameAuthorizedKeys:
			var payload relayproto.AuthorizedKeysPayload
			if json.Unmarshal(frame.Payload, &payload) == nil {
				go c.syncAuthorizedKeysPush(payload.Keys)
			}
		}
	}
}

func (c *Client) handleDialPOP(ctx context.Context, cmd relayproto.DialPOPCommand) {
	if _, err := validateRelayEndpointURL(cmd.POPURL, true); err != nil {
		return
	}
	pin := cmd.TLSPin
	if pin == "" {
		pin = c.cfg.TLSPin
	}
	if err := validateOptionalTLSPin(pin); err != nil {
		return
	}
	hc := c.httpClient(pin)
	defer hc.CloseIdleConnections()

	d := net.Dialer{Timeout: 3 * time.Second}
	tc, err := d.DialContext(ctx, "tcp", c.cfg.TargetAddr)
	if err != nil {
		return
	}
	defer tc.Close()
	if tcp, ok := tc.(*net.TCPConn); ok {
		_ = tcp.SetNoDelay(true)
	}

	wsURL := strings.TrimRight(cmd.POPURL, "/") + "/v1/tunnel/host?ticket=" + url.QueryEscape(cmd.Ticket)
	wsConn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient:      hc,
		HTTPHeader:      http.Header{"Authorization": []string{"Bearer " + c.cfg.HostToken}},
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	defer wsConn.Close(websocket.StatusNormalClosure, "done")
	wsConn.SetReadLimit(relayproto.MaxPayload)

	tctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer cancel()
		buf := make([]byte, 32*1024)
		for {
			n, err := tc.Read(buf)
			if n > 0 {
				if werr := wsConn.Write(tctx, websocket.MessageBinary, buf[:n]); werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	for {
		msgType, payload, err := wsConn.Read(tctx)
		if err != nil {
			cancel()
			break
		}
		if msgType != websocket.MessageBinary || len(payload) == 0 {
			continue
		}
		if _, err := tc.Write(payload); err != nil {
			cancel()
			break
		}
	}
	_ = tc.Close()
	wg.Wait()
}

func sameHost(rawA, rawB string) bool {
	a, errA := url.Parse(rawA)
	b, errB := url.Parse(rawB)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(a.Hostname(), b.Hostname())
}
