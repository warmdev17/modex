package computeruse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// CDPCaller abstracts CDP commands over either a direct loopback WebSocket (internal browser)
// or the Chrome Companion Native Messaging bridge (user's real Chrome).
type CDPCaller interface {
	CallCDP(ctx context.Context, tabID, method string, params any) (json.RawMessage, error)
}

type cdpWireMessage struct {
	ID        int64           `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Params    json.RawMessage `json:"params,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Error     *cdpWireError   `json:"error,omitempty"`
}

type cdpWireError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type cdpReply struct {
	result json.RawMessage
	err    error
}

// cdpConn is a minimal thread-safe JSON-RPC client for Chrome DevTools Protocol WebSockets.
type cdpConn struct {
	conn    *websocket.Conn
	onEvent func(sessionID, method string, params json.RawMessage)

	nextID    atomic.Int64
	mu        sync.Mutex
	pending   map[int64]chan cdpReply
	closed    bool
	closeOnce sync.Once
	done      chan struct{}
}

func dialCDP(ctx context.Context, wsURL string, onEvent func(sessionID, method string, params json.RawMessage)) (*cdpConn, error) {
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("dial CDP websocket: %w", err)
	}
	conn.SetReadLimit(16 * 1024 * 1024)
	c := &cdpConn{
		conn:    conn,
		onEvent: onEvent,
		pending: make(map[int64]chan cdpReply),
		done:    make(chan struct{}),
	}
	go c.readLoop()
	return c, nil
}

func (c *cdpConn) readLoop() {
	defer func() {
		c.failPending(errors.New("CDP connection closed"))
		close(c.done)
	}()
	for {
		_, data, err := c.conn.Read(context.Background())
		if err != nil {
			return
		}
		var msg cdpWireMessage
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		if msg.ID > 0 {
			c.mu.Lock()
			ch := c.pending[msg.ID]
			delete(c.pending, msg.ID)
			c.mu.Unlock()
			if ch != nil {
				if msg.Error != nil {
					ch <- cdpReply{err: fmt.Errorf("CDP error %d: %s", msg.Error.Code, msg.Error.Message)}
				} else {
					ch <- cdpReply{result: msg.Result}
				}
			}
			continue
		}
		if msg.Method != "" && c.onEvent != nil {
			c.onEvent(msg.SessionID, msg.Method, msg.Params)
		}
	}
}

func (c *cdpConn) failPending(err error) {
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = make(map[int64]chan cdpReply)
	c.mu.Unlock()
	for _, ch := range pending {
		ch <- cdpReply{err: err}
	}
}

func (c *cdpConn) Call(ctx context.Context, sessionID, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	var rawParams json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return nil, err
		}
		rawParams = b
	}
	payload, err := json.Marshal(cdpWireMessage{
		ID:        id,
		SessionID: sessionID,
		Method:    method,
		Params:    rawParams,
	})
	if err != nil {
		return nil, err
	}

	ch := make(chan cdpReply, 1)
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errors.New("CDP connection closed")
	}
	c.pending[id] = ch
	c.mu.Unlock()

	if err := c.conn.Write(ctx, websocket.MessageText, payload); err != nil {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, err
	}

	select {
	case rep := <-ch:
		return rep.result, rep.err
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
		return nil, ctx.Err()
	}
}

func (c *cdpConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.failPending(errors.New("CDP connection closed"))
		err = c.conn.Close(websocket.StatusNormalClosure, "shutdown")
		select {
		case <-c.done:
		case <-time.After(500 * time.Millisecond):
		}
	})
	return err
}

func cdpCaptureTabJPEG(ctx context.Context, caller CDPCaller, tabID string, quality, maxBytes int) ([]byte, int, int, error) {
	if quality <= 0 {
		quality = DefaultStreamJPEGQuality
	}
	raw, err := caller.CallCDP(ctx, tabID, "Page.captureScreenshot", map[string]any{
		"format":  "jpeg",
		"quality": quality,
	})
	if err != nil {
		return nil, 0, 0, err
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Data == "" {
		return nil, 0, 0, errors.New("empty screenshot returned by CDP")
	}
	data, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decode CDP screenshot: %w", err)
	}
	cfg, _, cfgErr := image.DecodeConfig(bytes.NewReader(data))
	w, h := DefaultWidth, DefaultHeight
	if cfgErr == nil && cfg.Width > 0 && cfg.Height > 0 {
		w, h = cfg.Width, cfg.Height
	}
	if maxBytes > 0 && len(data) > maxBytes {
		img, _, derr := image.Decode(bytes.NewReader(data))
		if derr == nil {
			if redata, rw, rh, eerr := EncodeBoundedJPEG(img, 1280, quality, maxBytes); eerr == nil {
				return redata, rw, rh, nil
			}
		}
	}
	return data, w, h, nil
}

const browserSnapshotJS = `(() => {
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  const selector = 'a[href],button,input,textarea,select,[role="button"],[role="link"],[role="textbox"],[role="tab"],[role="checkbox"],[role="radio"],[role="combobox"],[contenteditable="true"]';
  const nodes = Array.from(document.querySelectorAll(selector));
  const elements = [];
  for (const el of nodes) {
    if (elements.length >= 80) break;
    const style = window.getComputedStyle(el);
    if (!style || style.display === 'none' || style.visibility === 'hidden' || parseFloat(style.opacity || '1') === 0) continue;
    const r = el.getBoundingClientRect();
    if (r.width < 2 || r.height < 2) continue;
    if (r.bottom < 0 || r.right < 0 || r.top > vh || r.left > vw) continue;
    const role = (el.getAttribute('role') || el.tagName.toLowerCase()).slice(0, 24);
    const aria = el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('title') || '';
    const txt = (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim();
    const name = (aria || txt || el.getAttribute('name') || '').slice(0, 80);
    const isPassword = el.tagName === 'INPUT' && el.type === 'password';
    const val = isPassword ? '' : (typeof el.value === 'string' ? el.value.slice(0, 60) : '');
    elements.push({
      ref: '@e' + (elements.length + 1),
      role,
      name,
      value: val,
      x: Math.round(r.left),
      y: Math.round(r.top),
      width: Math.round(r.width),
      height: Math.round(r.height),
      center_x: Math.max(0, Math.min(1000, Math.round(((r.left + r.width / 2) / vw) * 1000))),
      center_y: Math.max(0, Math.min(1000, Math.round(((r.top + r.height / 2) / vh) * 1000))),
    });
  }
  const bodyText = (document.body ? document.body.innerText : '').replace(/\s+/g, ' ').trim().slice(0, 1400);
  return {
    title: String(document.title || '').slice(0, 160),
    url: String(location.href || ''),
    width: Math.round(vw),
    height: Math.round(vh),
    text: bodyText,
    elements,
  };
})()`

func cdpSnapshotTab(ctx context.Context, caller CDPCaller, tabID string) (BrowserObservation, map[string]BrowserElementRef, error) {
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    browserSnapshotJS,
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return BrowserObservation{}, nil, err
	}
	var env struct {
		Result struct {
			Value struct {
				Title    string              `json:"title"`
				URL      string              `json:"url"`
				Width    int                 `json:"width"`
				Height   int                 `json:"height"`
				Text     string              `json:"text"`
				Elements []BrowserElementRef `json:"elements"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return BrowserObservation{}, nil, fmt.Errorf("decode snapshot: %w", err)
	}
	v := env.Result.Value
	if v.Width <= 0 {
		v.Width = DefaultWidth
	}
	if v.Height <= 0 {
		v.Height = DefaultHeight
	}
	refs := make(map[string]BrowserElementRef, len(v.Elements))
	var b strings.Builder
	fmt.Fprintf(&b, "Title: %s\nURL: %s\nViewport: %dx%d\n", v.Title, v.URL, v.Width, v.Height)
	if len(v.Elements) > 0 {
		b.WriteString("Interactive elements:\n")
		for _, el := range v.Elements {
			refs[el.Ref] = el
			line := fmt.Sprintf("  %s [%s] %q", el.Ref, el.Role, el.Name)
			if el.Value != "" {
				line += fmt.Sprintf(" value=%q", el.Value)
			}
			fmt.Fprintf(&b, "%s (%d,%d)\n", line, el.CenterX, el.CenterY)
		}
	}
	if v.Text != "" {
		b.WriteString("\nVisible text excerpt:\n")
		b.WriteString(v.Text)
	}
	obs := BrowserObservation{
		TabID:    tabID,
		Title:    v.Title,
		URL:      v.URL,
		Width:    v.Width,
		Height:   v.Height,
		Snapshot: truncateUTF8(b.String(), MaxAccessibilityBytes),
		Elements: v.Elements,
	}
	return obs, refs, nil
}

func cdpViewportSize(ctx context.Context, caller CDPCaller, tabID string) (int, int) {
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    `({w: Math.max(1, window.innerWidth||1280), h: Math.max(1, window.innerHeight||720)})`,
		"returnByValue": true,
	})
	if err != nil {
		return DefaultWidth, DefaultHeight
	}
	var env struct {
		Result struct {
			Value struct {
				W int `json:"w"`
				H int `json:"h"`
			} `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &env) != nil || env.Result.Value.W <= 0 || env.Result.Value.H <= 0 {
		return DefaultWidth, DefaultHeight
	}
	return env.Result.Value.W, env.Result.Value.H
}

func cdpMouseClick(ctx context.Context, caller CDPCaller, tabID string, px, py int, button string, count int) error {
	btn, _, err := ValidateButton(button)
	if err != nil {
		return err
	}
	if count < 1 {
		count = 1
	}
	if count > 2 {
		count = 2
	}
	_, _ = caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": px, "y": py,
	})
	for i := 1; i <= count; i++ {
		if _, err := caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
			"type": "mousePressed", "x": px, "y": py, "button": btn, "clickCount": i,
		}); err != nil {
			return err
		}
		if _, err := caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
			"type": "mouseReleased", "x": px, "y": py, "button": btn, "clickCount": i,
		}); err != nil {
			return err
		}
	}
	return nil
}

func cdpMouseMove(ctx context.Context, caller CDPCaller, tabID string, px, py int) error {
	_, err := caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": px, "y": py,
	})
	return err
}

func cdpMouseDrag(ctx context.Context, caller CDPCaller, tabID string, x1, y1, x2, y2 int) error {
	if _, err := caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type": "mousePressed", "x": x1, "y": y1, "button": "left", "clickCount": 1,
	}); err != nil {
		return err
	}
	_, _ = caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseMoved", "x": x2, "y": y2, "button": "left",
	})
	_, err := caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type": "mouseReleased", "x": x2, "y": y2, "button": "left", "clickCount": 1,
	})
	return err
}

func cdpMouseWheel(ctx context.Context, caller CDPCaller, tabID string, px, py, dx, dy int) error {
	// Convert step deltas into smooth pixel wheel deltas matching standard mouse notches.
	_, err := caller.CallCDP(ctx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type":   "mouseWheel",
		"x":      px,
		"y":      py,
		"deltaX": dx * 100,
		"deltaY": dy * 100,
	})
	return err
}

func cdpInsertText(ctx context.Context, caller CDPCaller, tabID, text string) error {
	if len(text) > MaxTypeTextBytes {
		return fmt.Errorf("text exceeds %d bytes limit", MaxTypeTextBytes)
	}
	if text == "" {
		return nil
	}
	_, err := caller.CallCDP(ctx, tabID, "Input.insertText", map[string]any{"text": text})
	return err
}

func cdpNavigateTab(ctx context.Context, caller CDPCaller, tabID, rawURL string) error {
	clean := strings.TrimSpace(rawURL)
	if clean == "" {
		return ErrInvalidURL
	}
	if err := ValidateAppURL(clean); err != nil {
		return err
	}
	_, err := caller.CallCDP(ctx, tabID, "Page.navigate", map[string]any{"url": clean})
	return err
}

func cdpKeyCombo(ctx context.Context, caller CDPCaller, tabID, combo string) error {
	canon, err := ValidateKeyCombo(combo)
	if err != nil {
		return err
	}
	parts := strings.Split(canon, "+")
	modifiers := 0
	keyToken := parts[len(parts)-1]
	for _, mod := range parts[:len(parts)-1] {
		switch strings.ToLower(mod) {
		case "alt":
			modifiers |= 1
		case "ctrl", "control":
			modifiers |= 2
		case "super", "meta":
			modifiers |= 4
		case "shift":
			modifiers |= 8
		}
	}
	keyName, code, vk, txt := mapX11KeyToCDP(keyToken)
	down := map[string]any{
		"type":                  "keyDown",
		"modifiers":             modifiers,
		"key":                   keyName,
		"code":                  code,
		"windowsVirtualKeyCode": vk,
		"nativeVirtualKeyCode":  vk,
	}
	if txt != "" && modifiers == 0 {
		down["text"] = txt
		down["unmodifiedText"] = txt
	}
	if _, err := caller.CallCDP(ctx, tabID, "Input.dispatchKeyEvent", down); err != nil {
		return err
	}
	up := map[string]any{
		"type":                  "keyUp",
		"modifiers":             modifiers,
		"key":                   keyName,
		"code":                  code,
		"windowsVirtualKeyCode": vk,
		"nativeVirtualKeyCode":  vk,
	}
	_, err = caller.CallCDP(ctx, tabID, "Input.dispatchKeyEvent", up)
	return err
}

func mapX11KeyToCDP(k string) (key, code string, vk int, text string) {
	switch strings.ToLower(k) {
	case "return", "enter":
		return "Enter", "Enter", 13, "\r"
	case "escape", "esc":
		return "Escape", "Escape", 27, ""
	case "tab":
		return "Tab", "Tab", 9, ""
	case "backspace":
		return "Backspace", "Backspace", 8, ""
	case "delete":
		return "Delete", "Delete", 46, ""
	case "space":
		return " ", "Space", 32, " "
	case "left":
		return "ArrowLeft", "ArrowLeft", 37, ""
	case "up":
		return "ArrowUp", "ArrowUp", 38, ""
	case "right":
		return "ArrowRight", "ArrowRight", 39, ""
	case "down":
		return "ArrowDown", "ArrowDown", 40, ""
	case "home":
		return "Home", "Home", 36, ""
	case "end":
		return "End", "End", 35, ""
	case "page_up", "prior":
		return "PageUp", "PageUp", 33, ""
	case "page_down", "next":
		return "PageDown", "PageDown", 34, ""
	default:
		if len(k) == 1 {
			ch := k[0]
			if ch >= 'a' && ch <= 'z' {
				upper := string(ch - 32)
				return k, "Key" + upper, int(ch - 32), k
			}
			if ch >= 'A' && ch <= 'Z' {
				return k, "Key" + k, int(ch), k
			}
			if ch >= '0' && ch <= '9' {
				return k, "Digit" + k, int(ch), k
			}
		}
		return k, k, 0, ""
	}
}
