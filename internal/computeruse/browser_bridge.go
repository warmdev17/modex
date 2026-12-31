package computeruse

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxBridgeLineBytes = 16 * 1024 * 1024
	bridgeRPCTimeout   = 8 * time.Second
)

type extBridgeEnvelope struct {
	ID          int64           `json:"id,omitempty"`
	Type        string          `json:"type,omitempty"`
	Version     string          `json:"version,omitempty"`
	Brand       string          `json:"brand,omitempty"`
	Method      string          `json:"method,omitempty"`
	Params      json.RawMessage `json:"params,omitempty"`
	Result      json.RawMessage `json:"result,omitempty"`
	Error       string          `json:"error,omitempty"`
	Tabs        []extTabPayload `json:"tabs,omitempty"`
	TabID       int             `json:"tab_id,omitempty"`
	OpenerTabID int             `json:"opener_tab_id,omitempty"`
	Title       string          `json:"title,omitempty"`
	Level       string          `json:"level,omitempty"`
	Text        string          `json:"text,omitempty"`
	URL         string          `json:"url,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	WasShared    bool            `json:"was_shared,omitempty"`
	WasAttached  bool            `json:"was_attached,omitempty"`
	RequestID    string          `json:"request_id,omitempty"`
	HTTPMethod   string          `json:"http_method,omitempty"`
	ResourceType string          `json:"resource_type,omitempty"`
	Status       int             `json:"status,omitempty"`
	StatusText   string          `json:"status_text,omitempty"`
	MimeType     string          `json:"mime_type,omitempty"`
	DurationMs   int64           `json:"duration_ms,omitempty"`
	Failed       bool            `json:"failed,omitempty"`
	ErrorText    string          `json:"error_text,omitempty"`
	TimestampMs  int64           `json:"timestamp_ms,omitempty"`
	Tag          string          `json:"tag,omitempty"`
	Role         string          `json:"role,omitempty"`
	Name         string          `json:"name,omitempty"`
	Selector     string          `json:"selector,omitempty"`
	TextExcerpt  string          `json:"text_excerpt,omitempty"`
	PX           int             `json:"px,omitempty"`
	PY           int             `json:"py,omitempty"`
	PW           int             `json:"pw,omitempty"`
	PH           int             `json:"ph,omitempty"`
	VW           int             `json:"vw,omitempty"`
	VH           int             `json:"vh,omitempty"`
	Data         string          `json:"data,omitempty"`
	Width        int             `json:"width,omitempty"`
	Height       int             `json:"height,omitempty"`
}

type extTabPayload struct {
	TabID       int    `json:"tab_id"`
	OpenerTabID int    `json:"opener_tab_id,omitempty"`
	Brand       string `json:"brand,omitempty"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	Shared      bool   `json:"shared"`
	Attached    bool   `json:"attached"`
	Active      bool   `json:"active"`
}

type bridgeReply struct {
	result json.RawMessage
	err    error
}

type bridgeClient struct {
	id      int64
	w       io.Writer
	closeFn func() error
	writeMu sync.Mutex
	mu      sync.Mutex
	pending map[int64]chan bridgeReply
	version string
	brand   string
	tabs    []BrowserTab
	closed  bool
}

func (c *bridgeClient) sendJSON(v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	c.writeMu.Lock()
	_, err = c.w.Write(raw)
	c.writeMu.Unlock()
	return err
}

func (c *bridgeClient) failPending(err error) {
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = make(map[int64]chan bridgeReply)
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- bridgeReply{err: err}
	}
}

type browserBridge struct {
	onChange        func()
	onTabOpened     func(childID, openerID, title, url string)
	onTabClosed     func(tabID string)
	onTabDetached     func(tabID, reason string)
	onElementPicked   func(tabID string, info cdpPickedElementInfo)
	onScreencastFrame func(tabID, b64Data string, width, height int)
	onLoadEvent       func(tabID string)
	policyFn          func() ([]string, []string)

	nextClientID atomic.Int64
	nextReqID    atomic.Int64

	mu      sync.Mutex
	clients map[int64]*bridgeClient
	console []BrowserConsoleEntry
	network []BrowserNetworkEntry
	closeFn func() error
}

func newBrowserBridge(onChange func()) *browserBridge {
	return &browserBridge{
		onChange: onChange,
		clients:  make(map[int64]*bridgeClient),
	}
}

func (bb *browserBridge) ClientCount() int {
	bb.mu.Lock()
	defer bb.mu.Unlock()
	return len(bb.clients)
}

func (bb *browserBridge) ClientBrands() map[string]int {
	bb.mu.Lock()
	defer bb.mu.Unlock()
	out := make(map[string]int)
	for _, cl := range bb.clients {
		cl.mu.Lock()
		brand := cl.brand
		cl.mu.Unlock()
		if brand == "" {
			brand = "chrome"
		}
		out[brand]++
	}
	return out
}

func (bb *browserBridge) ExtensionVersion() string {
	cl := bb.activeClient()
	if cl == nil {
		return ""
	}
	cl.mu.Lock()
	defer cl.mu.Unlock()
	return cl.version
}

func (bb *browserBridge) PushPolicy(denylist, allowlist []string) {
	bb.mu.Lock()
	clients := make([]*bridgeClient, 0, len(bb.clients))
	for _, cl := range bb.clients {
		clients = append(clients, cl)
	}
	bb.mu.Unlock()
	for _, cl := range clients {
		_ = cl.sendJSON(map[string]any{
			"type":             "policy_sync",
			"domain_denylist":  denylist,
			"domain_allowlist": allowlist,
		})
	}
}

func (bb *browserBridge) SetTabTakeover(ctx context.Context, rawTabID string, active bool, reason string) error {
	numID, err := strconv.Atoi(rawTabID)
	if err != nil || numID <= 0 {
		return nil
	}
	cl := bb.clientForTab(rawTabID)
	if cl == nil {
		return nil
	}
	_, err = bb.callClient(ctx, cl, "set_takeover", map[string]any{
		"tab_id": numID,
		"active": active,
		"reason": reason,
	})
	return err
}

func (bb *browserBridge) Tabs() []BrowserTab {
	bb.mu.Lock()
	defer bb.mu.Unlock()
	var out []BrowserTab
	for _, cl := range bb.clients {
		cl.mu.Lock()
		out = append(out, cl.tabs...)
		cl.mu.Unlock()
	}
	return out
}

func (bb *browserBridge) Console(tabID string) []BrowserConsoleEntry {
	bb.mu.Lock()
	defer bb.mu.Unlock()
	var out []BrowserConsoleEntry
	for _, entry := range bb.console {
		if tabID == "" || entry.TabID == tabID {
			out = append(out, entry)
		}
	}
	return out
}

func (bb *browserBridge) Network(tabID string) []BrowserNetworkEntry {
	bb.mu.Lock()
	defer bb.mu.Unlock()
	var out []BrowserNetworkEntry
	for _, entry := range bb.network {
		if tabID == "" || entry.TabID == tabID {
			out = append(out, entry)
		}
	}
	return out
}

func (bb *browserBridge) activeClient() *bridgeClient {
	bb.mu.Lock()
	defer bb.mu.Unlock()
	var best *bridgeClient
	for _, cl := range bb.clients {
		if best == nil || cl.id > best.id {
			best = cl
		}
	}
	return best
}

func (bb *browserBridge) clientForTab(rawTabID string) *bridgeClient {
	fullID := "ext:" + rawTabID
	bb.mu.Lock()
	defer bb.mu.Unlock()
	for _, cl := range bb.clients {
		cl.mu.Lock()
		for _, t := range cl.tabs {
			if t.ID == fullID {
				cl.mu.Unlock()
				return cl
			}
		}
		cl.mu.Unlock()
	}
	var best *bridgeClient
	for _, cl := range bb.clients {
		if best == nil || cl.id > best.id {
			best = cl
		}
	}
	return best
}

func (bb *browserBridge) callClient(ctx context.Context, cl *bridgeClient, method string, params any) (json.RawMessage, error) {
	if cl == nil {
		return nil, errors.New("browser_extension_offline: Chrome Companion extension is not connected")
	}
	reqID := bb.nextReqID.Add(1)
	rawParams := json.RawMessage(`{}`)
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		rawParams = b
	}
	ch := make(chan bridgeReply, 1)
	cl.mu.Lock()
	if cl.closed {
		cl.mu.Unlock()
		return nil, errors.New("browser_extension_offline: extension bridge closed")
	}
	cl.pending[reqID] = ch
	cl.mu.Unlock()

	if err := cl.sendJSON(map[string]any{
		"id":     reqID,
		"method": method,
		"params": rawParams,
	}); err != nil {
		cl.mu.Lock()
		delete(cl.pending, reqID)
		cl.mu.Unlock()
		return nil, err
	}

	tctx, cancel := context.WithTimeout(ctx, bridgeRPCTimeout)
	defer cancel()
	select {
	case rep := <-ch:
		return rep.result, rep.err
	case <-tctx.Done():
		cl.mu.Lock()
		delete(cl.pending, reqID)
		cl.mu.Unlock()
		return nil, tctx.Err()
	}
}

func (bb *browserBridge) CallCDP(ctx context.Context, tabID, method string, params any) (json.RawMessage, error) {
	return bb.callCDP(ctx, tabID, method, params, false, true)
}

func (bb *browserBridge) CallCDPWithOptions(ctx context.Context, tabID, method string, params any, hideOverlay bool) (json.RawMessage, error) {
	return bb.callCDP(ctx, tabID, method, params, hideOverlay, true)
}

func (bb *browserBridge) CallCDPPassive(ctx context.Context, tabID, method string, params any) (json.RawMessage, error) {
	return bb.callCDP(ctx, tabID, method, params, false, false)
}

func (bb *browserBridge) CallCDPPassiveWithOptions(ctx context.Context, tabID, method string, params any, hideOverlay bool) (json.RawMessage, error) {
	return bb.callCDP(ctx, tabID, method, params, hideOverlay, false)
}

func (bb *browserBridge) callCDP(ctx context.Context, tabID, method string, params any, hideOverlay bool, allowAutoAttach bool) (json.RawMessage, error) {
	_, rawID, ok := ParseBrowserTabID(tabID)
	if !ok {
		rawID = tabID
	}
	numID, err := strconv.Atoi(rawID)
	if err != nil || numID <= 0 {
		return nil, fmt.Errorf("invalid extension tab_id: %s", tabID)
	}
	cl := bb.clientForTab(rawID)
	payload := map[string]any{
		"tab_id": numID,
		"method": method,
		"params": params,
	}
	if hideOverlay {
		payload["hide_overlay"] = true
	}
	if !allowAutoAttach {
		payload["auto_attach"] = false
	}
	return bb.callClient(ctx, cl, "cdp", payload)
}

func (bb *browserBridge) AttachTab(ctx context.Context, rawTabID string) error {
	numID, err := strconv.Atoi(rawTabID)
	if err != nil || numID <= 0 {
		return fmt.Errorf("invalid extension tab_id: %s", rawTabID)
	}
	cl := bb.clientForTab(rawTabID)
	_, err = bb.callClient(ctx, cl, "attach_tab", map[string]any{
		"tab_id": numID,
		"auto":   false,
	})
	if err == nil && cl != nil {
		targetID := "ext:" + rawTabID
		cl.mu.Lock()
		for i := range cl.tabs {
			if cl.tabs[i].ID == targetID {
				cl.tabs[i].Shared = true
				cl.tabs[i].Attached = true
				break
			}
		}
		cl.mu.Unlock()
	}
	return err
}

func (bb *browserBridge) OpenTab(ctx context.Context, rawURL string) (BrowserTab, error) {
	if strings.TrimSpace(rawURL) != "" {
		if err := ValidateAppURL(rawURL); err != nil {
			return BrowserTab{}, err
		}
	}
	cl := bb.activeClient()
	raw, err := bb.callClient(ctx, cl, "open_tab", map[string]any{"url": strings.TrimSpace(rawURL), "active": true})
	if err != nil {
		return BrowserTab{}, err
	}
	var p extTabPayload
	if err := json.Unmarshal(raw, &p); err != nil || p.TabID <= 0 {
		return BrowserTab{}, errors.New("invalid open_tab response from extension")
	}
	cl.mu.Lock()
	brand := cl.brand
	cl.mu.Unlock()
	return extPayloadToTab(p, brand), nil
}

func (bb *browserBridge) CloseTab(ctx context.Context, rawTabID string) error {
	numID, err := strconv.Atoi(rawTabID)
	if err != nil || numID <= 0 {
		return fmt.Errorf("invalid extension tab_id: %s", rawTabID)
	}
	cl := bb.clientForTab(rawTabID)
	_, err = bb.callClient(ctx, cl, "close_tab", map[string]any{"tab_id": numID})
	if err == nil && cl != nil {
		targetID := "ext:" + rawTabID
		cl.mu.Lock()
		filtered := cl.tabs[:0]
		for _, t := range cl.tabs {
			if t.ID != targetID {
				filtered = append(filtered, t)
			}
		}
		cl.tabs = filtered
		cl.mu.Unlock()
	}
	return err
}

func (bb *browserBridge) DetachTab(ctx context.Context, rawTabID string) error {
	numID, err := strconv.Atoi(rawTabID)
	if err != nil || numID <= 0 {
		return nil
	}
	cl := bb.clientForTab(rawTabID)
	if cl == nil {
		return nil
	}
	_, err = bb.callClient(ctx, cl, "detach_tab", map[string]any{"tab_id": numID})
	targetID := "ext:" + rawTabID
	cl.mu.Lock()
	for i := range cl.tabs {
		if cl.tabs[i].ID == targetID {
			cl.tabs[i].Shared = false
			cl.tabs[i].Attached = false
			break
		}
	}
	cl.mu.Unlock()
	return err
}

func (bb *browserBridge) DetachAll(ctx context.Context) {
	bb.mu.Lock()
	clients := make([]*bridgeClient, 0, len(bb.clients))
	for _, cl := range bb.clients {
		clients = append(clients, cl)
	}
	bb.mu.Unlock()
	for _, cl := range clients {
		_, _ = bb.callClient(ctx, cl, "detach_all", map[string]any{})
		cl.mu.Lock()
		for i := range cl.tabs {
			cl.tabs[i].Shared = false
			cl.tabs[i].Attached = false
		}
		cl.mu.Unlock()
	}
}

func (bb *browserBridge) StartScreencast(ctx context.Context, rawTabID string, quality, maxW, maxH int) error {
	numID, err := strconv.Atoi(rawTabID)
	if err != nil || numID <= 0 {
		return fmt.Errorf("invalid extension tab_id: %s", rawTabID)
	}
	cl := bb.clientForTab(rawTabID)
	_, err = bb.callClient(ctx, cl, "start_screencast", map[string]any{
		"tab_id":     numID,
		"quality":    quality,
		"max_width":  maxW,
		"max_height": maxH,
	})
	return err
}

func (bb *browserBridge) StopScreencast(ctx context.Context, rawTabID string) error {
	numID, err := strconv.Atoi(rawTabID)
	if err != nil || numID <= 0 {
		return nil
	}
	cl := bb.clientForTab(rawTabID)
	if cl == nil {
		return nil
	}
	_, err = bb.callClient(ctx, cl, "stop_screencast", map[string]any{"tab_id": numID})
	return err
}

func (bb *browserBridge) ReloadExtension(ctx context.Context) error {
	bb.mu.Lock()
	clients := make([]*bridgeClient, 0, len(bb.clients))
	for _, cl := range bb.clients {
		clients = append(clients, cl)
	}
	bb.mu.Unlock()
	if len(clients) == 0 {
		return errors.New("browser_extension_offline: Chrome Companion extension is not connected")
	}
	var firstErr error
	for _, cl := range clients {
		if _, err := bb.callClient(ctx, cl, "reload_extension", map[string]any{}); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func (bb *browserBridge) Close() error {
	bb.mu.Lock()
	cf := bb.closeFn
	bb.closeFn = nil
	clients := make([]*bridgeClient, 0, len(bb.clients))
	for _, cl := range bb.clients {
		clients = append(clients, cl)
	}
	bb.clients = make(map[int64]*bridgeClient)
	bb.mu.Unlock()
	for _, cl := range clients {
		cl.failPending(errors.New("browser bridge closed"))
		if cl.closeFn != nil {
			_ = cl.closeFn()
		}
	}
	if cf != nil {
		return cf()
	}
	return nil
}

func (bb *browserBridge) serveStream(r io.Reader, w io.Writer, closeFn func() error) {
	cl := &bridgeClient{
		id:      bb.nextClientID.Add(1),
		w:       w,
		closeFn: closeFn,
		pending: make(map[int64]chan bridgeReply),
	}
	bb.mu.Lock()
	bb.clients[cl.id] = cl
	bb.mu.Unlock()
	if bb.onChange != nil {
		bb.onChange()
	}
	defer func() {
		cl.failPending(errors.New("extension disconnected"))
		bb.mu.Lock()
		delete(bb.clients, cl.id)
		bb.mu.Unlock()
		if bb.onChange != nil {
			bb.onChange()
		}
	}()

	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), maxBridgeLineBytes)
	for sc.Scan() {
		var env extBridgeEnvelope
		if json.Unmarshal(sc.Bytes(), &env) != nil {
			continue
		}
		if env.ID > 0 {
			cl.mu.Lock()
			ch := cl.pending[env.ID]
			delete(cl.pending, env.ID)
			cl.mu.Unlock()
			if ch != nil {
				if env.Error != "" {
					ch <- bridgeReply{err: errors.New(env.Error)}
				} else {
					ch <- bridgeReply{result: env.Result}
				}
			}
			continue
		}
		switch env.Type {
		case "hello":
			brand := NormalizeBrowserBrand(env.Brand)
			if brand == "" || brand == BrowserSourceInternal {
				brand = "chrome"
			}
			cl.mu.Lock()
			cl.brand = brand
			cl.version = strings.TrimSpace(env.Version)
			cl.mu.Unlock()
			var deny, allow []string
			if bb.policyFn != nil {
				deny, allow = bb.policyFn()
			}
			_ = cl.sendJSON(map[string]any{
				"type":                       "pong",
				"expected_extension_version": ExpectedExtensionVersion,
				"domain_denylist":            deny,
				"domain_allowlist":           allow,
			})
			if bb.onChange != nil {
				bb.onChange()
			}
		case "tabs_snapshot":
			cl.mu.Lock()
			if b := NormalizeBrowserBrand(env.Brand); b != "" && b != BrowserSourceInternal {
				cl.brand = b
			}
			clientBrand := cl.brand
			cl.mu.Unlock()
			if clientBrand == "" {
				clientBrand = "chrome"
			}
			tabs := make([]BrowserTab, 0, len(env.Tabs))
			for _, pt := range env.Tabs {
				if pt.TabID <= 0 {
					continue
				}
				tabs = append(tabs, extPayloadToTab(pt, clientBrand))
			}
			cl.mu.Lock()
			cl.tabs = tabs
			cl.mu.Unlock()
			if bb.onChange != nil {
				bb.onChange()
			}
		case "console_event":
			if env.Text != "" {
				ts := env.TimestampMs
				if ts <= 0 {
					ts = time.Now().UnixMilli()
				}
				tabID := ""
				if env.TabID > 0 {
					tabID = "ext:" + strconv.Itoa(env.TabID)
				}
				bb.mu.Lock()
				bb.console = append(bb.console, BrowserConsoleEntry{
					TabID:       tabID,
					Level:       env.Level,
					Text:        truncateUTF8(env.Text, 512),
					URL:         env.URL,
					TimestampMs: ts,
				})
				if len(bb.console) > MaxBrowserConsoleEntries {
					bb.console = append([]BrowserConsoleEntry(nil), bb.console[len(bb.console)-MaxBrowserConsoleEntries:]...)
				}
				bb.mu.Unlock()
			}
		case "tab_opened":
			if env.TabID > 0 {
				childID := "ext:" + strconv.Itoa(env.TabID)
				cl.mu.Lock()
				clientBrand := cl.brand
				if clientBrand == "" {
					clientBrand = "chrome"
				}
				found := false
				for i := range cl.tabs {
					if cl.tabs[i].ID == childID {
						if env.Title != "" {
							cl.tabs[i].Title = env.Title
						}
						if env.URL != "" {
							cl.tabs[i].URL = env.URL
						}
						cl.tabs[i].Shared = true
						found = true
						break
					}
				}
				if !found {
					cl.tabs = append(cl.tabs, extPayloadToTab(extTabPayload{
						TabID:       env.TabID,
						OpenerTabID: env.OpenerTabID,
						Title:       env.Title,
						URL:         env.URL,
						Shared:      true,
					}, clientBrand))
				}
				cl.mu.Unlock()
				if env.OpenerTabID > 0 && bb.onTabOpened != nil {
					bb.onTabOpened(childID, "ext:"+strconv.Itoa(env.OpenerTabID), env.Title, env.URL)
				} else if bb.onChange != nil {
					bb.onChange()
				}
			}
		case "network_event":
			if env.URL != "" {
				cleanURL := SanitizeNetworkURL(env.URL)
				if cleanURL != "" {
					ts := env.TimestampMs
					if ts <= 0 {
						ts = time.Now().UnixMilli()
					}
					tabID := ""
					if env.TabID > 0 {
						tabID = "ext:" + strconv.Itoa(env.TabID)
					}
					bb.mu.Lock()
					bb.network = upsertBrowserNetworkEntry(bb.network, BrowserNetworkEntry{
						TabID:        tabID,
						RequestID:    env.RequestID,
						Method:       strings.ToUpper(strings.TrimSpace(env.HTTPMethod)),
						URL:          cleanURL,
						ResourceType: truncateUTF8(env.ResourceType, 32),
						Status:       env.Status,
						StatusText:   truncateUTF8(env.StatusText, 64),
						MimeType:     truncateUTF8(env.MimeType, 96),
						DurationMs:   env.DurationMs,
						Failed:       env.Failed,
						ErrorText:    truncateUTF8(env.ErrorText, 160),
						TimestampMs:  ts,
					})
					bb.mu.Unlock()
				}
			}
		case "tab_closed":
			if env.TabID > 0 {
				closedID := "ext:" + strconv.Itoa(env.TabID)
				cl.mu.Lock()
				kept := make([]BrowserTab, 0, len(cl.tabs))
				for _, t := range cl.tabs {
					if t.ID != closedID {
						kept = append(kept, t)
					}
				}
				cl.tabs = kept
				cl.mu.Unlock()
				bb.mu.Lock()
				keptNet := bb.network[:0]
				for _, ne := range bb.network {
					if ne.TabID != closedID {
						keptNet = append(keptNet, ne)
					}
				}
				bb.network = keptNet
				bb.mu.Unlock()
				if bb.onTabClosed != nil {
					bb.onTabClosed(closedID)
				} else if bb.onChange != nil {
					bb.onChange()
				}
			}
		case "element_picked":
			if env.TabID > 0 && bb.onElementPicked != nil {
				tabID := "ext:" + strconv.Itoa(env.TabID)
				info := cdpPickedElementInfo{
					Tag:         truncateUTF8(strings.ToLower(strings.TrimSpace(env.Tag)), 32),
					Role:        truncateUTF8(strings.TrimSpace(env.Role), 32),
					Name:        truncateUTF8(strings.TrimSpace(env.Name), 120),
					Selector:    truncateUTF8(strings.TrimSpace(env.Selector), 240),
					TextExcerpt: truncateUTF8(strings.TrimSpace(env.TextExcerpt), 160),
					PX:          env.PX,
					PY:          env.PY,
					PW:          env.PW,
					PH:          env.PH,
					VW:          env.VW,
					VH:          env.VH,
				}
				go bb.onElementPicked(tabID, info)
			}
		case "screencast_frame":
			if env.TabID > 0 && env.Data != "" && bb.onScreencastFrame != nil {
				tabID := "ext:" + strconv.Itoa(env.TabID)
				w, h := env.Width, env.Height
				if w <= 0 {
					w = DefaultWidth
				}
				if h <= 0 {
					h = DefaultHeight
				}
				bb.onScreencastFrame(tabID, env.Data, w, h)
			}
		case "page_loaded":
			if env.TabID > 0 && bb.onLoadEvent != nil {
				bb.onLoadEvent("ext:" + strconv.Itoa(env.TabID))
			}
		case "detached":
			if env.TabID > 0 {
				detachedID := "ext:" + strconv.Itoa(env.TabID)
				cl.mu.Lock()
				for i := range cl.tabs {
					if cl.tabs[i].ID == detachedID {
						cl.tabs[i].Shared = false
						cl.tabs[i].Attached = false
						break
					}
				}
				cl.mu.Unlock()
				if bb.onTabDetached != nil {
					bb.onTabDetached(detachedID, env.Reason)
					continue
				}
			}
			if bb.onChange != nil {
				bb.onChange()
			}
		}
	}
}

func extPayloadToTab(p extTabPayload, fallbackBrand string) BrowserTab {
	rawID := strconv.Itoa(p.TabID)
	slug := BuildTabSlug(BrowserSourceExtension, rawID, p.URL, p.Title)
	brand := NormalizeBrowserBrand(p.Brand)
	if brand == "" || brand == BrowserSourceInternal {
		brand = NormalizeBrowserBrand(fallbackBrand)
	}
	if brand == "" || brand == BrowserSourceInternal {
		brand = "chrome"
	}
	return BrowserTab{
		ID:       "ext:" + rawID,
		Source:   BrowserSourceExtension,
		Brand:    brand,
		Slug:     slug,
		Marker:   "@tab:" + slug,
		Title:    p.Title,
		URL:      p.URL,
		Shared:   p.Shared,
		Attached: p.Attached,
		Active:   p.Active,
	}
}
