package remotehub

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/warmdev/modex/internal/relayproto"
)

const (
	relayHTTPTimeout     = 10 * time.Second
	relayPOPProbeTimeout = 2500 * time.Millisecond
	relayPingInterval    = 20 * time.Second
	relayPingTimeout     = 10 * time.Second
	relayPingMaxMisses   = 2
	maxRelayJSONBytes    = 1 << 20
)

// RelayHostInfo summarizes a host returned by Cloud Relay GET /v1/hosts.
type RelayHostInfo struct {
	HostID         string         `json:"host_id"`
	Name           string         `json:"name"`
	Kind           string         `json:"kind,omitempty"`
	Online         bool           `json:"online"`
	SSHUser        string         `json:"ssh_user,omitempty"`
	SSHHostPin     string         `json:"ssh_host_pin,omitempty"`
	StateDir       string         `json:"state_dir,omitempty"`
	HomePOP        string         `json:"home_pop,omitempty"`
	LastSeen       string         `json:"last_seen,omitempty"`
	POPRTTs        map[string]int `json:"pop_rtts_ms,omitempty"`
}

func certFingerprintSHA256(rawCert []byte) string {
	sum := sha256.Sum256(rawCert)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// NormalizeControlHTTPBase canonicalizes ws/wss relay URLs into http/https control bases.
func NormalizeControlHTTPBase(rawURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	switch {
	case strings.HasPrefix(strings.ToLower(trimmed), "wss://"):
		return "https://" + trimmed[6:]
	case strings.HasPrefix(strings.ToLower(trimmed), "ws://"):
		return "http://" + trimmed[5:]
	default:
		return trimmed
	}
}

func httpToWSBase(rawURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(rawURL), "/")
	switch {
	case strings.HasPrefix(strings.ToLower(trimmed), "https://"):
		return "wss://" + trimmed[8:]
	case strings.HasPrefix(strings.ToLower(trimmed), "http://"):
		return "ws://" + trimmed[7:]
	default:
		return trimmed
	}
}

// HTTPClientWithTLSPin constructs an HTTP client that enforces an optional
// `SHA256:...` leaf certificate pin when communicating with a relay endpoint.
func HTTPClientWithTLSPin(tlsPin string, timeout time.Duration) *http.Client {
	pin := strings.TrimSpace(tlsPin)
	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout: 10 * time.Second,
	}
	if pin != "" {
		tr.TLSClientConfig = &tls.Config{
			MinVersion:         tls.VersionTLS12,
			InsecureSkipVerify: true, // Verified strictly against pinned SHA-256 certificate below.
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return errors.New("relay server presented no TLS certificate")
				}
				actual := certFingerprintSHA256(rawCerts[0])
				if subtle.ConstantTimeCompare([]byte(actual), []byte(pin)) != 1 {
					return fmt.Errorf("relay TLS certificate pin mismatch (got %s)", actual)
				}
				return nil
			},
		}
	}
	if timeout <= 0 {
		timeout = relayHTTPTimeout
	}
	return &http.Client{
		Transport: tr,
		Timeout:   timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func relayGetJSON(ctx context.Context, rawURL, tlsPin, token string, timeout time.Duration, out any) (int, error) {
	client := HTTPClientWithTLSPin(tlsPin, timeout)
	if tr, ok := client.Transport.(*http.Transport); ok && tr != nil {
		defer tr.CloseIdleConnections()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Accept", "application/json")
	if strings.TrimSpace(token) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(token))
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxRelayJSONBytes+1))
	if err != nil {
		return resp.StatusCode, err
	}
	if len(body) > maxRelayJSONBytes {
		return resp.StatusCode, errors.New("relay response exceeds maximum size")
	}
	if resp.StatusCode == http.StatusOK && out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return resp.StatusCode, fmt.Errorf("decode relay response: %w", err)
		}
	}
	return resp.StatusCode, nil
}

// DiscoverRelayHosts lists hosts owned by the supplied client relay token.
func DiscoverRelayHosts(ctx context.Context, controlURL, tlsPin, token string) ([]RelayHostInfo, error) {
	if !ValidRelayControlURL(controlURL) {
		return nil, errors.New("invalid Cloud Relay URL")
	}
	if strings.TrimSpace(tlsPin) != "" && !ValidFingerprint(tlsPin) {
		return nil, errors.New("invalid Relay TLS pin")
	}
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("Cloud Relay client token is required")
	}
	base := NormalizeControlHTTPBase(controlURL)
	var resp relayproto.HostsResponse
	status, err := relayGetJSON(ctx, base+"/v1/hosts", tlsPin, token, relayHTTPTimeout, &resp)
	if err != nil {
		return nil, err
	}
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return nil, errors.New("Cloud Relay token was rejected")
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("Cloud Relay /v1/hosts returned HTTP %d", status)
	}
	out := make([]RelayHostInfo, 0, len(resp.Hosts))
	for _, h := range resp.Hosts {
		kind := PlatformPOSIX
		if strings.EqualFold(string(h.Kind), PlatformWindows) {
			kind = PlatformWindows
		}
		out = append(out, RelayHostInfo{
			HostID:     h.HostID,
			Name:       h.Name,
			Kind:       kind,
			Online:     h.Online,
			SSHUser:    h.SSHUser,
			SSHHostPin: h.SSHHostPin,
			StateDir:   h.StateDir,
			HomePOP:    h.HomePOP,
			LastSeen:   h.LastSeen,
			POPRTTs:    h.POPRTTs,
		})
	}
	return out, nil
}

func selectBestRelayPOP(
	clientRTTs map[string]int,
	hostRTTs map[string]int,
	homePOP string,
	pops []relayproto.RelayPOP,
) *relayproto.RelayPOP {
	healthy := make([]relayproto.RelayPOP, 0, len(pops))
	for _, p := range pops {
		if p.Healthy && strings.TrimSpace(p.ID) != "" && strings.TrimSpace(p.WSURL) != "" {
			healthy = append(healthy, p)
		}
	}
	if len(healthy) == 0 {
		return nil
	}
	if len(healthy) == 1 {
		chosen := healthy[0]
		return &chosen
	}
	const missingPenalty = 10_000
	const homeBonus = 10
	score := func(p relayproto.RelayPOP) int {
		c, ok := clientRTTs[p.ID]
		if !ok || c < 0 {
			c = missingPenalty
		}
		h, ok := hostRTTs[p.ID]
		if !ok || h < 0 {
			if len(hostRTTs) == 0 {
				h = 0
			} else {
				h = 500
			}
		}
		total := c + h
		if p.ID == homePOP && total >= homeBonus {
			total -= homeBonus
		}
		return total
	}
	sort.Slice(healthy, func(i, j int) bool {
		si, sj := score(healthy[i]), score(healthy[j])
		if si != sj {
			return si < sj
		}
		return healthy[i].ID < healthy[j].ID
	})
	chosen := healthy[0]
	return &chosen
}

func probeRelayPOPs(ctx context.Context, pops []relayproto.RelayPOP, fallbackPin string) map[string]int {
	type res struct {
		id string
		ms int
	}
	var targets []relayproto.RelayPOP
	for _, p := range pops {
		if p.Healthy &&
			ValidRelayControlURL(p.PingURL) &&
			ValidRelayControlURL(p.WSURL) &&
			(strings.TrimSpace(p.TLSPin) == "" || ValidFingerprint(p.TLSPin)) {
			targets = append(targets, p)
		}
	}
	out := make(map[string]int, len(targets))
	if len(targets) <= 1 {
		return out
	}
	ch := make(chan res, len(targets))
	var wg sync.WaitGroup
	for _, pop := range targets {
		wg.Add(1)
		go func(p relayproto.RelayPOP) {
			defer wg.Done()
			pin := strings.TrimSpace(p.TLSPin)
			if pin == "" {
				pin = fallbackPin
			}
			pctx, cancel := context.WithTimeout(ctx, relayPOPProbeTimeout)
			defer cancel()
			start := time.Now()
			client := HTTPClientWithTLSPin(pin, relayPOPProbeTimeout)
			if tr, ok := client.Transport.(*http.Transport); ok && tr != nil {
				defer tr.CloseIdleConnections()
			}
			req, err := http.NewRequestWithContext(pctx, http.MethodGet, p.PingURL, nil)
			if err != nil {
				return
			}
			resp, err := client.Do(req)
			if err != nil {
				return
			}
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				ms := int(time.Since(start).Milliseconds())
				if ms < 1 {
					ms = 1
				}
				ch <- res{id: p.ID, ms: ms}
			}
		}(pop)
	}
	wg.Wait()
	close(ch)
	for item := range ch {
		out[item.id] = item.ms
	}
	return out
}

// ResolveRelayConnectURL discovers Multi-POP endpoints, scores latency, and
// returns the target `wss://.../v1/client/ws?host_id=...` URI and effective TLS pin.
func ResolveRelayConnectURL(ctx context.Context, controlURL, tlsPin, hostID, token string) (wsURL string, effectivePin string, err error) {
	if !ValidRelayControlURL(controlURL) {
		return "", "", errors.New("invalid Cloud Relay URL")
	}
	base := NormalizeControlHTTPBase(controlURL)
	chosenWSBase := httpToWSBase(base)
	effectivePin = strings.TrimSpace(tlsPin)

	var relaysResp relayproto.RelaysResponse
	status, rErr := relayGetJSON(ctx, base+"/v1/relays", tlsPin, token, relayHTTPTimeout, &relaysResp)
	if status == http.StatusUnauthorized || status == http.StatusForbidden {
		return "", "", errors.New("Cloud Relay token was rejected")
	}
	if rErr != nil {
		if status != http.StatusNotFound && status != http.StatusNotImplemented {
			return "", "", rErr
		}
	} else if status != http.StatusOK && status != http.StatusNotFound && status != http.StatusNotImplemented {
		return "", "", fmt.Errorf("Cloud Relay /v1/relays returned HTTP %d", status)
	}

	pinFor := func(popURL, popPin string) string {
		if strings.TrimSpace(popPin) != "" {
			return strings.TrimSpace(popPin)
		}
		pu, err1 := url.Parse(popURL)
		bu, err2 := url.Parse(base)
		if err1 == nil && err2 == nil && pu.Hostname() != "" && strings.EqualFold(pu.Hostname(), bu.Hostname()) {
			return strings.TrimSpace(tlsPin)
		}
		return ""
	}

	if rErr == nil && status == http.StatusOK && len(relaysResp.Relays) > 0 {
		validPOPs := make([]relayproto.RelayPOP, 0, len(relaysResp.Relays))
		for _, p := range relaysResp.Relays {
			if p.Healthy && !ValidRelayControlURL(p.WSURL) {
				return "", "", errors.New("Cloud Relay returned an invalid POP WebSocket URL")
			}
			if p.Healthy && strings.TrimSpace(p.TLSPin) != "" && !ValidFingerprint(p.TLSPin) {
				return "", "", errors.New("Cloud Relay returned an invalid POP TLS pin")
			}
			if ValidRelayControlURL(p.WSURL) && (strings.TrimSpace(p.TLSPin) == "" || ValidFingerprint(p.TLSPin)) {
				validPOPs = append(validPOPs, p)
			}
		}
		if len(validPOPs) == 0 {
			return "", "", errors.New("Cloud Relay returned no valid POP endpoints")
		}
		if len(validPOPs) == 1 && validPOPs[0].Healthy {
			chosenWSBase = strings.TrimRight(strings.TrimSpace(validPOPs[0].WSURL), "/")
			effectivePin = pinFor(validPOPs[0].WSURL, validPOPs[0].TLSPin)
		} else {
			clientRTTs := probeRelayPOPs(ctx, validPOPs, tlsPin)
			var hostRTTs map[string]int
			homePOP := ""
			if hosts, hErr := DiscoverRelayHosts(ctx, base, tlsPin, token); hErr == nil {
				for _, h := range hosts {
					if h.HostID == hostID {
						homePOP = h.HomePOP
						hostRTTs = h.POPRTTs
						break
					}
				}
			}
			if best := selectBestRelayPOP(clientRTTs, hostRTTs, homePOP, validPOPs); best != nil {
				chosenWSBase = strings.TrimRight(strings.TrimSpace(best.WSURL), "/")
				effectivePin = pinFor(best.WSURL, best.TLSPin)
			}
		}
	}

	target := strings.TrimRight(httpToWSBase(chosenWSBase), "/") + "/v1/client/ws?host_id=" + url.QueryEscape(strings.TrimSpace(hostID))
	if !ValidateRelayWSURL(target) {
		return "", "", errors.New("resolved Cloud Relay WebSocket URL is unsafe")
	}
	return target, effectivePin, nil
}

type relayNetConn struct {
	net.Conn
	httpTr     *http.Transport
	ws         *websocket.Conn
	cancelConn context.CancelFunc
	closeOnce  sync.Once
}

func (c *relayNetConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.cancelConn()
		// Force immediate TCP teardown before Conn.Close() so a blackholed relay
		// cannot stall callers for the 5-10s WebSocket closeHandshake timeout.
		if c.ws != nil {
			err = c.ws.CloseNow()
		}
		_ = c.Conn.Close()
		if c.httpTr != nil {
			c.httpTr.CloseIdleConnections()
		}
	})
	return err
}

// DialRelayNetConn opens a binary WebSocket stream through a Modex Cloud Relay
// compatible with golang.org/x/crypto/ssh.NewClientConn.
func DialRelayNetConn(ctx context.Context, wsURL, tlsPin, token string) (net.Conn, error) {
	if !ValidateRelayWSURL(wsURL) {
		return nil, errors.New("refusing to dial unsafe Cloud Relay WebSocket URL")
	}
	httpClient := HTTPClientWithTLSPin(tlsPin, 15*time.Second)
	httpTr, _ := httpClient.Transport.(*http.Transport)

	hdr := make(http.Header)
	hdr.Set("Authorization", "Bearer "+strings.TrimSpace(token))

	dialCtx, cancelDial := context.WithTimeout(ctx, 15*time.Second)
	defer cancelDial()

	ws, resp, err := websocket.Dial(dialCtx, wsURL, &websocket.DialOptions{
		HTTPClient: httpClient,
		HTTPHeader: hdr,
	})
	if err != nil {
		if httpTr != nil {
			httpTr.CloseIdleConnections()
		}
		if resp != nil {
			switch resp.StatusCode {
			case http.StatusUnauthorized:
				return nil, errors.New("Relay token was rejected.")
			case http.StatusForbidden:
				return nil, errors.New("This relay token cannot access the selected host.")
			case http.StatusTooManyRequests:
				return nil, errors.New("Relay stream limit reached for this host.")
			case http.StatusServiceUnavailable:
				return nil, errors.New("Remote host is offline on Modex Cloud Relay.")
			case http.StatusBadGateway, http.StatusGatewayTimeout:
				return nil, errors.New("Remote host is online on relay, but its local SSH service did not answer.")
			default:
				return nil, fmt.Errorf("Relay rejected connection (HTTP %d): %w", resp.StatusCode, err)
			}
		}
		return nil, fmt.Errorf("Could not open Modex Cloud Relay tunnel: %w", err)
	}
	ws.SetReadLimit(32 * 1024 * 1024)

	connCtx, cancelConn := context.WithCancel(context.Background())
	nc := websocket.NetConn(connCtx, ws, websocket.MessageBinary)
	wrapped := &relayNetConn{
		Conn:       nc,
		httpTr:     httpTr,
		ws:         ws,
		cancelConn: cancelConn,
	}

	// Background ping liveness watchdog over the long-lived relay tunnel.
	go func() {
		ticker := time.NewTicker(relayPingInterval)
		defer ticker.Stop()
		misses := 0
		for {
			select {
			case <-connCtx.Done():
				return
			case <-ticker.C:
				pctx, pcancel := context.WithTimeout(connCtx, relayPingTimeout)
				perr := ws.Ping(pctx)
				pcancel()
				if connCtx.Err() != nil {
					return
				}
				if perr != nil {
					misses++
					if misses >= relayPingMaxMisses {
						_ = wrapped.Close()
						return
					}
				} else {
					misses = 0
				}
			}
		}
	}()

	return wrapped, nil
}
