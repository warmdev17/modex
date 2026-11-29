package relayclient

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

type Client struct {
	cfg Config
}

func New(cfg Config) (*Client, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &Client{cfg: cfg}, nil
}

func (c *Client) httpClient(tlsPin string) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 30 * time.Second,
	}
	tr := &http.Transport{
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			conn, err := dialer.DialContext(ctx, network, addr)
			if err != nil {
				return nil, err
			}
			if tcp, ok := conn.(*net.TCPConn); ok {
				_ = tcp.SetNoDelay(true)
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
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		_ = SyncAuthorizedKeys(home, keys)
	}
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
	pops, err := c.FetchRelays(ctx)
	var chosen relayproto.RelayPOP
	var rtts map[string]int
	if err == nil && len(pops) > 0 {
		rtts = c.ProbePOPs(ctx, pops)
		if best, ok := relayproto.SelectBestPOP(rtts, nil, "", pops); ok {
			chosen = best
		}
	}
	if chosen.WSURL == "" {
		chosen = c.fallbackPOP()
	}
	pin := chosen.TLSPin
	if pin == "" && sameHost(chosen.WSURL, c.cfg.ControlURL) {
		pin = c.cfg.TLSPin
	}

	hc := c.httpClient(pin)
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
	defer conn.Close(websocket.StatusNormalClosure, "shutdown")
	conn.SetReadLimit(relayproto.HeaderSize + relayproto.MaxPayload)

	sessCtx, sessCancel := context.WithCancel(ctx)
	defer sessCancel()

	var writeMu sync.Mutex
	sendFrame := func(f relayproto.Frame) error {
		raw, err := relayproto.Encode(f)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		wctx, wcancel := context.WithTimeout(sessCtx, 10*time.Second)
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
			if keys, err := c.FetchAuthorizedKeys(sessCtx); err == nil {
				c.syncAuthorizedKeys(keys)
			}
		}()
	}

	var streamMu sync.Mutex
	streams := map[uint32]net.Conn{}
	closeStream := func(id uint32, notify bool) {
		streamMu.Lock()
		tc, ok := streams[id]
		delete(streams, id)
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
		case relayproto.FrameOpen:
			id := frame.StreamID
			go func() {
				d := net.Dialer{Timeout: 3 * time.Second}
				tc, err := d.DialContext(sessCtx, "tcp", c.cfg.TargetAddr)
				if err != nil {
					_ = sendFrame(relayproto.Frame{Type: relayproto.FrameOpenErr, StreamID: id, Payload: []byte("local target unreachable")})
					return
				}
				if tcp, ok := tc.(*net.TCPConn); ok {
					_ = tcp.SetNoDelay(true)
					_ = tcp.SetKeepAlive(true)
					_ = tcp.SetKeepAlivePeriod(30 * time.Second)
				}
				streamMu.Lock()
				if sessCtx.Err() != nil {
					streamMu.Unlock()
					_ = tc.Close()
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
				go c.handleDialPOP(sessCtx, cmd)
			}
		case relayproto.FrameAuthorizedKeys:
			var payload relayproto.AuthorizedKeysPayload
			if json.Unmarshal(frame.Payload, &payload) == nil {
				go c.syncAuthorizedKeys(payload.Keys)
			}
		}
	}
}

func (c *Client) handleDialPOP(ctx context.Context, cmd relayproto.DialPOPCommand) {
	pin := cmd.TLSPin
	if pin == "" {
		pin = c.cfg.TLSPin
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

	wsURL := strings.TrimRight(cmd.POPURL, "/") + "/v1/tunnel/host?ticket=" + cmd.Ticket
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

// RunOneShot dials once for testing or short-lived verification.
func (c *Client) RunOneShot(ctx context.Context) error {
	if ctx == nil {
		return errors.New("nil context")
	}
	return c.runOnce(ctx)
}

func sameHost(rawA, rawB string) bool {
	a, errA := url.Parse(rawA)
	b, errB := url.Parse(rawB)
	if errA != nil || errB != nil {
		return false
	}
	return strings.EqualFold(a.Hostname(), b.Hostname())
}
