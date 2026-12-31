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

type overlayAwareCDPCaller interface {
	CallCDPWithOptions(ctx context.Context, tabID, method string, params any, hideOverlay bool) (json.RawMessage, error)
}

// passiveCDPCaller forces auto_attach=false on extension CDP calls so passive
// frame captures can never attach Chrome's debugger to an unshared tab.
type passiveCDPCaller struct {
	bridge *browserBridge
}

func (p passiveCDPCaller) CallCDP(ctx context.Context, tabID, method string, params any) (json.RawMessage, error) {
	return p.bridge.CallCDPPassive(ctx, tabID, method, params)
}

func (p passiveCDPCaller) CallCDPWithOptions(ctx context.Context, tabID, method string, params any, hideOverlay bool) (json.RawMessage, error) {
	return p.bridge.CallCDPPassiveWithOptions(ctx, tabID, method, params, hideOverlay)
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
	return cdpCaptureTabJPEGWithOptions(ctx, caller, tabID, quality, maxBytes, false)
}

func cdpCaptureTabJPEGWithOptions(ctx context.Context, caller CDPCaller, tabID string, quality, maxBytes int, hideOverlay bool) ([]byte, int, int, error) {
	data, _, w, h, err := cdpCaptureTabJPEGBase64WithOptions(ctx, caller, tabID, quality, maxBytes, hideOverlay)
	return data, w, h, err
}

func cdpCaptureTabJPEGBase64WithOptions(ctx context.Context, caller CDPCaller, tabID string, quality, maxBytes int, hideOverlay bool) ([]byte, string, int, int, error) {
	if quality <= 0 {
		quality = DefaultStreamJPEGQuality
	}
	params := map[string]any{
		"format":           "jpeg",
		"quality":          quality,
		"fromSurface":      true,
		"optimizeForSpeed": true,
	}
	var (
		raw json.RawMessage
		err error
	)
	if hideOverlay {
		if oc, ok := caller.(overlayAwareCDPCaller); ok {
			raw, err = oc.CallCDPWithOptions(ctx, tabID, "Page.captureScreenshot", params, true)
		} else {
			raw, err = caller.CallCDP(ctx, tabID, "Page.captureScreenshot", params)
		}
	} else {
		raw, err = caller.CallCDP(ctx, tabID, "Page.captureScreenshot", params)
	}
	if err != nil {
		return nil, "", 0, 0, err
	}
	var res struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Data == "" {
		return nil, "", 0, 0, errors.New("empty screenshot returned by CDP")
	}
	data, err := base64.StdEncoding.DecodeString(res.Data)
	if err != nil {
		return nil, "", 0, 0, fmt.Errorf("decode CDP screenshot: %w", err)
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
				return redata, base64.StdEncoding.EncodeToString(redata), rw, rh, nil
			}
		}
	}
	return data, res.Data, w, h, nil
}

const deepElementFromPointJS = `const deepElementFromPoint = (startX, startY) => {
  let doc = document;
  let x = startX;
  let y = startY;
  let offsetX = 0;
  let offsetY = 0;
  let hit = null;
  for (let depth = 0; depth < 8; depth++) {
    let cur = null;
    try { cur = doc.elementFromPoint(x, y); } catch { break; }
    if (!cur) break;
    hit = cur;
    if (cur.shadowRoot && typeof cur.shadowRoot.elementFromPoint === 'function') {
      try {
        const inner = cur.shadowRoot.elementFromPoint(x, y);
        if (inner && inner !== cur) {
          doc = cur.shadowRoot;
          continue;
        }
      } catch {}
    }
    if (cur.tagName === 'IFRAME') {
      try {
        const fdoc = cur.contentDocument;
        const fwin = cur.contentWindow;
        if (fdoc && fwin) {
          const fr = cur.getBoundingClientRect();
          const view = doc.defaultView || (doc.ownerDocument && doc.ownerDocument.defaultView) || window;
          const st = view.getComputedStyle(cur);
          const dx = (parseFloat(st.borderLeftWidth) || 0) + (parseFloat(st.paddingLeft) || 0);
          const dy = (parseFloat(st.borderTopWidth) || 0) + (parseFloat(st.paddingTop) || 0);
          offsetX += fr.left + dx;
          offsetY += fr.top + dy;
          x = x - fr.left - dx;
          y = y - fr.top - dy;
          doc = fdoc;
          continue;
        }
      } catch {}
    }
    break;
  }
  return { hit, doc, offsetX, offsetY };
};`

func buildBrowserSnapshotJS(opts BrowserObserveOptions) string {
	selJSON, _ := json.Marshal(strings.TrimSpace(opts.Selector))
	fullTextFlag := "false"
	if opts.FullText {
		fullTextFlag = "true"
	}
	return fmt.Sprintf(`(() => {
  // browserSnapshotJS
  const fullText = %s;
  const scopeQuery = %s;
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  const scrollEl = document.scrollingElement || document.documentElement;
  const scrollY = Math.max(0, Math.round(window.scrollY || (scrollEl && scrollEl.scrollTop) || 0));
  const scrollHeight = Math.max(vh, Math.round((scrollEl && scrollEl.scrollHeight) || vh));
  const scrollMaxY = Math.max(0, scrollHeight - vh);
  const scrollPct = scrollMaxY > 0 ? Math.max(0, Math.min(100, Math.round((scrollY / scrollMaxY) * 100))) : 0;

  let rootNode = document.documentElement;
  if (scopeQuery) {
    try {
      const scoped = document.querySelector(scopeQuery);
      if (!scoped) {
        return { error: 'selector_not_found: ' + scopeQuery, title: String(document.title || '').slice(0, 160), url: String(location.href || ''), width: Math.round(vw), height: Math.round(vh) };
      }
      rootNode = scoped;
    } catch (e) {
      return { error: 'invalid_selector: ' + String((e && e.message) || e), title: String(document.title || '').slice(0, 160), url: String(location.href || ''), width: Math.round(vw), height: Math.round(vh) };
    }
  }

  const maxVisited = 4000;
  const maxShadowDepth = 6;
  const maxFrameDepth = 3;
  const maxElements = fullText ? 40 : 100;
  const maxTextChars = fullText ? 14000 : 4000;
  const skipTags = new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE', 'HEAD', 'META', 'LINK', 'BR', 'HR', 'WBR', 'SVG', 'PATH', 'DEFS', 'CLIPPATH']);
  const editableSelector = 'input,textarea,select,[role="textbox"],[role="searchbox"],[role="combobox"],[contenteditable="true"],[contenteditable="plaintext-only"]';
  const interactiveSelector = 'a[href],button,input,textarea,select,[role="button"],[role="link"],[role="textbox"],[role="searchbox"],[role="tab"],[role="checkbox"],[role="radio"],[role="combobox"],[role="menuitem"],[contenteditable="true"],[contenteditable="plaintext-only"]';
  const isOverlayHost = (el) => el.id === '__modex_overlay_host__' || el.id === '__modex_control_overlay_host';
  const isDialogNode = (el) => {
    if (!el || el.nodeType !== 1) return false;
    const role = el.getAttribute('role');
    if (role === 'dialog' || el.getAttribute('aria-modal') === 'true') return true;
    return el.tagName === 'DIALOG' && el.hasAttribute('open');
  };
  const isInComposed = (target, node) => {
    let cur = node;
    while (cur) {
      if (cur === target) return true;
      cur = cur.parentNode || cur.host || null;
    }
    return false;
  };
  const effectiveZ = (el, win) => {
    let cur = el;
    let maxZ = 0;
    while (cur) {
      if (cur.nodeType === 1) {
        try {
          const st = win.getComputedStyle(cur);
          const z = parseInt(st.zIndex, 10);
          if (Number.isFinite(z) && z > maxZ) maxZ = z;
        } catch {}
      }
      cur = cur.parentNode || cur.host || null;
    }
    return maxZ;
  };
  const compactHref = (el) => {
    if (!el || el.tagName !== 'A') return '';
    const raw = (el.getAttribute('href') || '').trim();
    if (!raw || raw.startsWith('#') || /^javascript:/i.test(raw)) return '';
    if (raw.startsWith('/')) return raw.slice(0, 120);
    if (/^https?:\/\//i.test(raw)) return raw.slice(0, 120);
    return '';
  };

  let visited = 0;
  let order = 0;
  const rawCandidates = [];
  const dialogCandidates = [];
  const extraTextParts = [];
  const seen = new Set();

  const walkElement = (el, win, offX, offY, frameDepth, shadowDepth, ctxLabel, inAriaHidden) => {
    if (!el || el.nodeType !== 1 || visited >= maxVisited) return;
    if (el.hidden === true || isOverlayHost(el) || skipTags.has(el.tagName)) return;
    if (fullText && !scopeQuery && (el.tagName === 'NAV' || el.tagName === 'HEADER' || el.tagName === 'FOOTER' || el.tagName === 'ASIDE')) return;
    visited++;

    const ariaHidden = inAriaHidden || el.getAttribute('aria-hidden') === 'true';
    const isIframe = el.tagName === 'IFRAME';
    const isDialog = isDialogNode(el);
    let matchesInteractive = false;
    try { matchesInteractive = el.matches(interactiveSelector); } catch {}

    let st = null;
    const zeroBox = el.offsetWidth === 0 && el.offsetHeight === 0;
    if (zeroBox || matchesInteractive || isDialog || isIframe) {
      try { st = win.getComputedStyle(el); } catch {}
      if (st && st.display === 'none') return;
    }

    const needRect = !ariaHidden && (matchesInteractive || isDialog || isIframe);
    let gx = offX;
    let gy = offY;
    let r = null;
    let visibleSelf = !st || (st.visibility !== 'hidden' && parseFloat(st.opacity || '1') !== 0);
    let inViewport = false;
    if (needRect) {
      r = el.getBoundingClientRect();
      gx = r.left + offX;
      gy = r.top + offY;
      inViewport = r.width >= 2 && r.height >= 2 && (gx + r.width) >= 0 && (gy + r.height) >= 0 && gy <= vh && gx <= vw;
      if (visibleSelf && inViewport) {
        if (isDialog && r.width >= 120 && r.height >= 80) {
          dialogCandidates.push({ el, z: effectiveZ(el, win), order: order++ });
        }
        if (matchesInteractive) {
          const role = (el.getAttribute('role') || el.tagName.toLowerCase()).slice(0, 24);
          const aria = el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('title') || '';
          const txt = (el.textContent || '').replace(/\s+/g, ' ').trim();
          const name = (aria || txt || el.getAttribute('name') || '').slice(0, 80);
          const rx = Math.round(gx);
          const ry = Math.round(gy);
          const rw = Math.round(r.width);
          const rh = Math.round(r.height);
          const dedupKey = rx + ':' + ry + ':' + rw + ':' + rh + ':' + name.toLowerCase();
          if (!seen.has(dedupKey)) {
            seen.add(dedupKey);
            let isEditable = false;
            try { isEditable = el.matches(editableSelector) || Boolean(el.isContentEditable); } catch {}
            const isPassword = el.tagName === 'INPUT' && el.type === 'password';
            const val = isPassword ? '' : (typeof el.value === 'string' ? el.value.slice(0, 60) : '');
            const href = compactHref(el);
            let newTab = false;
            try {
              const targetAttr = el.getAttribute('target') || '';
              newTab = Boolean(targetAttr.toLowerCase() === '_blank' || (el.closest && el.closest('a[target="_blank"]')));
            } catch {}
            rawCandidates.push({
              el,
              isEditable,
              order: order++,
              role,
              name,
              value: val,
              href,
              new_tab: newTab,
              context: ctxLabel || '',
              x: rx,
              y: ry,
              width: rw,
              height: rh,
              center_x: Math.max(0, Math.min(1000, Math.round(((gx + r.width / 2) / vw) * 1000))),
              center_y: Math.max(0, Math.min(1000, Math.round(((gy + r.height / 2) / vh) * 1000))),
            });
          }
        }
      }
    }

    if (el.shadowRoot && shadowDepth < maxShadowDepth) {
      const sLabel = ctxLabel || 'shadow';
      if (extraTextParts.length < 8) {
        try {
          const stxt = (el.shadowRoot.textContent || '').replace(/\s+/g, ' ').trim();
          if (stxt) extraTextParts.push(stxt.slice(0, 320));
        } catch {}
      }
      const sChildren = el.shadowRoot.children;
      for (let i = 0; i < sChildren.length && visited < maxVisited; i++) {
        walkElement(sChildren[i], win, offX, offY, frameDepth, shadowDepth + 1, sLabel, ariaHidden);
      }
    }

    if (isIframe && frameDepth < maxFrameDepth && visibleSelf && inViewport) {
      try {
        const fdoc = el.contentDocument;
        const fwin = el.contentWindow;
        if (fdoc && fdoc.documentElement && fwin) {
          const dx = st ? ((parseFloat(st.borderLeftWidth) || 0) + (parseFloat(st.paddingLeft) || 0)) : 0;
          const dy = st ? ((parseFloat(st.borderTopWidth) || 0) + (parseFloat(st.paddingTop) || 0)) : 0;
          const rawTitle = (el.getAttribute('title') || el.getAttribute('name') || '').replace(/\s+/g, ' ').trim().slice(0, 24);
          const fLabel = rawTitle ? ('iframe:' + rawTitle) : 'iframe';
          if (extraTextParts.length < 8 && fdoc.body) {
            const ftxt = (fdoc.body.textContent || '').replace(/\s+/g, ' ').trim();
            if (ftxt) extraTextParts.push(ftxt.slice(0, 360));
          }
          walkElement(fdoc.documentElement, fwin, gx + dx, gy + dy, frameDepth + 1, shadowDepth, fLabel, ariaHidden);
        }
      } catch {}
    }

    const children = el.children;
    for (let i = 0; i < children.length && visited < maxVisited; i++) {
      walkElement(children[i], win, offX, offY, frameDepth, shadowDepth, ctxLabel, ariaHidden);
    }
  };

  if (rootNode) {
    walkElement(rootNode, window, 0, 0, 0, 0, '', false);
  }

  let activeModal = null;
  let bestZ = -1;
  let bestOrder = -1;
  for (const d of dialogCandidates) {
    if (d.z > bestZ || (d.z === bestZ && d.order > bestOrder)) {
      bestZ = d.z;
      bestOrder = d.order;
      activeModal = d.el;
    }
  }

  const ranked = rawCandidates.map((c) => {
    const inModal = Boolean(activeModal && isInComposed(activeModal, c.el));
    const tier = inModal ? (c.isEditable ? 0 : 1) : (c.isEditable ? 2 : 3);
    return { ...c, tier };
  });
  ranked.sort((a, b) => (a.tier - b.tier) || (a.order - b.order));

  // Repetitive-feed dedup: keep modal/editable controls untouched; cap identical tier-3 (role, name) at 3.
  const kept = [];
  const repCounts = new Map();
  const collapsed = new Map();
  for (const c of ranked) {
    if (c.tier === 3 && c.name) {
      const key = c.role + '|' + c.name.trim().toLowerCase();
      const count = repCounts.get(key) || 0;
      repCounts.set(key, count + 1);
      if (count >= 3) {
        const entry = collapsed.get(key) || { role: c.role, name: c.name.trim(), count: 0 };
        entry.count++;
        collapsed.set(key, entry);
        continue;
      }
    }
    kept.push(c);
  }
  const collapsedNotes = Array.from(collapsed.values())
    .sort((a, b) => b.count - a.count)
    .slice(0, 6)
    .map((e) => '(+' + e.count + ' more [' + e.role + '] "' + e.name.slice(0, 40) + '")');

  const elements = kept.slice(0, maxElements).map((c, idx) => ({
    ref: '@e' + (idx + 1),
    role: c.role,
    name: c.name,
    value: c.value,
    href: c.href || '',
    new_tab: Boolean(c.new_tab),
    context: c.context || '',
    x: c.x,
    y: c.y,
    width: c.width,
    height: c.height,
    center_x: c.center_x,
    center_y: c.center_y,
  }));

  const extractCleanText = (node) => {
    if (!node) return '';
    const pieces = [];
    const blockSkip = scopeQuery ? new Set(['SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE']) : new Set(['NAV', 'HEADER', 'FOOTER', 'ASIDE', 'SCRIPT', 'STYLE', 'NOSCRIPT', 'TEMPLATE']);
    const cleanElementText = (el) => {
      if (!el) return '';
      const hasHiddenTags = Boolean(el.querySelector && el.querySelector('script, style, noscript, template'));
      const raw = hasHiddenTags ? (typeof el.innerText === 'string' ? el.innerText : '') : (el.textContent || '');
      return raw.replace(/\s+/g, ' ').trim();
    };
    const walkText = (n, total) => {
      if (!n || total.len >= maxTextChars) return;
      if (n.nodeType === 1) {
        if (n.hidden === true || isOverlayHost(n) || blockSkip.has(n.tagName)) return;
        const tag = n.tagName;
        if (tag === 'H1' || tag === 'H2' || tag === 'H3' || tag === 'H4' || n.getAttribute('role') === 'heading') {
          const h = cleanElementText(n);
          if (h) {
            const line = '## ' + h;
            pieces.push(line);
            total.len += line.length + 1;
          }
          return;
        }
        if (tag === 'PRE' || tag === 'P' || tag === 'LI' || tag === 'TR' || tag === 'BLOCKQUOTE') {
          const t = cleanElementText(n);
          if (t) {
            let line = tag === 'LI' ? '- ' + t : t;
            if (fullText) {
              const links = n.querySelectorAll ? n.querySelectorAll('a[href]') : [];
              const seenLinks = new Set();
              const extra = [];
              for (let i = 0; i < links.length && extra.length < 3; i++) {
                const hr = compactHref(links[i]);
                if (hr && !seenLinks.has(hr)) {
                  seenLinks.add(hr);
                  extra.push(hr);
                }
              }
              if (extra.length > 0) line += ' [' + extra.join(', ') + ']';
            }
            pieces.push(line);
            total.len += line.length + 1;
          }
          return;
        }
        if (n.children && n.children.length > 0) {
          for (let i = 0; i < n.children.length && total.len < maxTextChars; i++) {
            walkText(n.children[i], total);
          }
          return;
        }
        const leaf = cleanElementText(n);
        if (leaf) {
          pieces.push(leaf);
          total.len += leaf.length + 1;
        }
      }
    };
    const total = { len: 0 };
    walkText(node, total);
    if (pieces.length === 0) {
      return (typeof node.innerText === 'string' ? node.innerText : '').replace(/\s+/g, ' ').trim().slice(0, maxTextChars);
    }
    return pieces.join('\n').slice(0, maxTextChars);
  };

  let primaryRoot = null;
  if (scopeQuery) {
    primaryRoot = rootNode;
  } else {
    try {
      const cand = document.querySelector('main, article, [role="main"], ytd-browse, #content, #readme, .markdown-body');
      if (cand && ((cand.textContent || '').trim().length >= 160)) primaryRoot = cand;
    } catch {}
    if (!primaryRoot) primaryRoot = document.body || rootNode;
  }

  let bodyText = '';
  if (activeModal && !scopeQuery) {
    const modalText = (activeModal.textContent || '').replace(/\s+/g, ' ').trim();
    const head = '[Active dialog] ' + modalText.slice(0, 1800);
    const remain = Math.max(0, maxTextChars - head.length - 1);
    const rest = remain > 60 ? extractCleanText(primaryRoot).slice(0, Math.min(800, remain)) : '';
    bodyText = rest ? (head + '\n' + rest).slice(0, maxTextChars) : head.slice(0, maxTextChars);
  } else if (fullText) {
    bodyText = extractCleanText(primaryRoot);
    if (bodyText.length < 300 && extraTextParts.length > 0) {
      bodyText = (bodyText ? bodyText + '\n' : '') + extraTextParts.join('\n');
      bodyText = bodyText.slice(0, maxTextChars);
    }
  } else {
    bodyText = extractCleanText(primaryRoot);
    if (bodyText.length < 600 && extraTextParts.length > 0) {
      const merged = (bodyText ? bodyText + '\n' : '') + extraTextParts.join('\n');
      bodyText = merged.slice(0, maxTextChars);
    }
  }
  return {
    title: String(document.title || '').slice(0, 160),
    url: String(location.href || ''),
    width: Math.round(vw),
    height: Math.round(vh),
    scroll_y: scrollY,
    scroll_max_y: scrollMaxY,
    scroll_pct: scrollPct,
    text: bodyText,
    collapsed_notes: collapsedNotes,
    elements,
  };
})()`, fullTextFlag, string(selJSON))
}

func cdpSnapshotTab(ctx context.Context, caller CDPCaller, tabID string) (BrowserObservation, map[string]BrowserElementRef, error) {
	return cdpSnapshotTabWithOptions(ctx, caller, tabID, BrowserObserveOptions{})
}

func cdpSnapshotTabWithOptions(ctx context.Context, caller CDPCaller, tabID string, opts BrowserObserveOptions) (BrowserObservation, map[string]BrowserElementRef, error) {
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    buildBrowserSnapshotJS(opts),
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return BrowserObservation{}, nil, err
	}
	var env struct {
		Result struct {
			Value struct {
				Error          string              `json:"error"`
				Title          string              `json:"title"`
				URL            string              `json:"url"`
				Width          int                 `json:"width"`
				Height         int                 `json:"height"`
				ScrollY        int                 `json:"scroll_y"`
				ScrollMaxY     int                 `json:"scroll_max_y"`
				ScrollPct      int                 `json:"scroll_pct"`
				Text           string              `json:"text"`
				CollapsedNotes []string            `json:"collapsed_notes"`
				Elements       []BrowserElementRef `json:"elements"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return BrowserObservation{}, nil, fmt.Errorf("decode snapshot: %w", err)
	}
	v := env.Result.Value
	if v.Error != "" {
		return BrowserObservation{}, nil, errors.New(v.Error)
	}
	if v.Width <= 0 {
		v.Width = DefaultWidth
	}
	if v.Height <= 0 {
		v.Height = DefaultHeight
	}
	refs := make(map[string]BrowserElementRef, len(v.Elements))
	var b strings.Builder
	scrollLine := "Scroll: top"
	if v.ScrollMaxY > 0 {
		scrollLine = fmt.Sprintf("Scroll: y=%d/%d (%d%%)", v.ScrollY, v.ScrollMaxY, v.ScrollPct)
	}
	fmt.Fprintf(&b, "Title: %s\nURL: %s\nViewport: %dx%d\n%s\n", v.Title, v.URL, v.Width, v.Height, scrollLine)
	if len(v.Elements) > 0 {
		b.WriteString("Interactive elements:\n")
		for _, el := range v.Elements {
			refs[el.Ref] = el
			line := fmt.Sprintf("  %s [%s] %q", el.Ref, el.Role, el.Name)
			if el.Value != "" {
				line += fmt.Sprintf(" value=%q", el.Value)
			}
			if el.Href != "" {
				line += fmt.Sprintf(" href=%q", el.Href)
			}
			extra := ""
			if el.Context != "" {
				extra += fmt.Sprintf(" [%s]", el.Context)
			}
			if el.NewTab {
				extra += " [opens new tab]"
			}
			fmt.Fprintf(&b, "%s (%d,%d)%s\n", line, el.CenterX, el.CenterY, extra)
		}
	}
	if len(v.CollapsedNotes) > 0 {
		fmt.Fprintf(&b, "Collapsed repetitive controls: %s\n", strings.Join(v.CollapsedNotes, ", "))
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

var cdpWheelTimeout = 1500 * time.Millisecond

func browserScrollFallbackJS(px, py, dx, dy int) string {
	return fmt.Sprintf(`(() => {
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  const x = Math.max(0, Math.min(vw - 1, %d));
  const y = Math.max(0, Math.min(vh - 1, %d));
  const dx = %d;
  const dy = %d;
  const canScroll = (el) => {
    if (!el || el === document.body || el === document.documentElement) return false;
    const st = window.getComputedStyle(el);
    if (!st) return false;
    const oy = st.overflowY;
    const ox = st.overflowX;
    const sy = dy !== 0 && (oy === 'auto' || oy === 'scroll' || oy === 'overlay') && el.scrollHeight > el.clientHeight + 1;
    const sx = dx !== 0 && (ox === 'auto' || ox === 'scroll' || ox === 'overlay') && el.scrollWidth > el.clientWidth + 1;
    return sy || sx;
  };
  %s
  const deep = deepElementFromPoint(x, y);
  let cur = deep.hit;
  let moved = false;
  while (cur && cur.nodeType === 1) {
    if (canScroll(cur)) {
      const prevTop = cur.scrollTop;
      const prevLeft = cur.scrollLeft;
      cur.scrollBy({ left: dx, top: dy, behavior: 'instant' });
      if (cur.scrollTop !== prevTop || cur.scrollLeft !== prevLeft) {
        moved = true;
        break;
      }
    }
    cur = cur.parentElement || (cur.parentNode && cur.parentNode.host) || null;
  }
  if (!moved) {
    const se = document.scrollingElement || document.documentElement;
    const prevTop = se ? se.scrollTop : window.scrollY;
    const prevLeft = se ? se.scrollLeft : window.scrollX;
    window.scrollBy({ left: dx, top: dy, behavior: 'instant' });
    if (se && se.scrollTop === prevTop && se.scrollLeft === prevLeft) {
      if (dy !== 0) se.scrollTop = prevTop + dy;
      if (dx !== 0) se.scrollLeft = prevLeft + dx;
    }
  }
  return true;
})()`, px, py, dx, dy, deepElementFromPointJS)
}

func cdpJSScroll(ctx context.Context, caller CDPCaller, tabID string, px, py, dx, dy int) error {
	_, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    browserScrollFallbackJS(px, py, dx, dy),
		"returnByValue": true,
		"awaitPromise":  false,
	})
	return err
}

func cdpMouseWheel(ctx context.Context, caller CDPCaller, tabID string, px, py, dx, dy int) error {
	// Convert step deltas into smooth pixel wheel deltas matching standard mouse notches.
	deltaX := dx * 100
	deltaY := dy * 100
	wheelCtx, cancel := context.WithTimeout(ctx, cdpWheelTimeout)
	_, err := caller.CallCDP(wheelCtx, tabID, "Input.dispatchMouseEvent", map[string]any{
		"type":   "mouseWheel",
		"x":      px,
		"y":      py,
		"deltaX": deltaX,
		"deltaY": deltaY,
	})
	cancel()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	// Heavy/unfocused extension tabs occasionally stall mouseWheel; fall back to instant JS scroll.
	return cdpJSScroll(ctx, caller, tabID, px, py, deltaX, deltaY)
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

func cdpReadPageState(ctx context.Context, caller CDPCaller, tabID string) (state, url, title string, textLen int, ok bool) {
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    `({state: String(document.readyState || ''), url: String(location.href || ''), title: String(document.title || '').slice(0, 160), textLen: (document.body && typeof document.body.innerText === 'string' ? document.body.innerText.trim().length : 0)})`,
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return "", "", "", 0, false
	}
	var env struct {
		Result struct {
			Value struct {
				State   string `json:"state"`
				URL     string `json:"url"`
				Title   string `json:"title"`
				TextLen int    `json:"textLen"`
			} `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &env) != nil || env.Result.Value.State == "" {
		return "", "", "", 0, false
	}
	return env.Result.Value.State, env.Result.Value.URL, env.Result.Value.Title, env.Result.Value.TextLen, true
}

func cdpSettleAfterAction(ctx context.Context, caller CDPCaller, tabID, prevURL string, maxWait time.Duration, waitURLChange bool) {
	cdpSettleAfterActionWithWake(ctx, caller, tabID, prevURL, maxWait, waitURLChange, nil)
}

func cdpSettleAfterActionWithWake(ctx context.Context, caller CDPCaller, tabID, prevURL string, maxWait time.Duration, waitURLChange bool, wakeCh <-chan struct{}) {
	if maxWait <= 0 {
		return
	}
	start := time.Now()
	deadline := start.Add(maxWait)
	for {
		checkCtx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
		state, curURL, title, textLen, ok := cdpReadPageState(checkCtx, caller, tabID)
		cancel()
		if !ok {
			// Fake/unresponsive caller or tab without readyState: avoid blocking unnecessarily.
			return
		}
		urlReady := !waitURLChange || prevURL == "" || curURL != prevURL
		blankShell := waitURLChange && state == "complete" && textLen == 0 && strings.TrimSpace(title) == "" && time.Since(start) < 600*time.Millisecond
		if urlReady && !blankShell && (state == "complete" || (state == "interactive" && textLen >= 200 && time.Since(start) >= 120*time.Millisecond)) {
			return
		}
		if time.Now().After(deadline) {
			return
		}
		timer := time.NewTimer(50 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wakeCh:
			timer.Stop()
			wakeCh = nil
		case <-timer.C:
		}
	}
}

func splitBrowserSnapshotSections(snap string) (header, elements, text string) {
	const elemMarker = "Interactive elements:\n"
	const textMarker = "\nVisible text excerpt:\n"

	rest := snap
	if ti := strings.Index(rest, textMarker); ti >= 0 {
		text = rest[ti+len(textMarker):]
		rest = rest[:ti]
	}
	if ei := strings.Index(rest, elemMarker); ei >= 0 {
		header = rest[:ei]
		elements = rest[ei:]
	} else {
		header = rest
	}
	return header, elements, text
}

func diffTextLinesCompact(prevText, curText string) (string, bool) {
	if prevText == curText {
		return "(page text unchanged)\n", true
	}
	prevSet := make(map[string]int)
	for _, ln := range strings.Split(prevText, "\n") {
		if t := strings.TrimSpace(ln); t != "" {
			prevSet[t]++
		}
	}
	var added []string
	for _, ln := range strings.Split(curText, "\n") {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if prevSet[t] > 0 {
			prevSet[t]--
			continue
		}
		added = append(added, ln)
	}
	if len(added) == 0 {
		return "(page text unchanged)\n", true
	}
	delta := strings.Join(added, "\n") + "\n"
	if len(delta) < int(float64(len(curText))*0.6) {
		return delta, true
	}
	return curText, false
}

// computeBrowserSnapshotDelta produces a ref-safe compact delta when URL is unchanged.
// Interactive @eN elements are either confirmed 100% identical or emitted in full so refs never drift.
func computeBrowserSnapshotDelta(prevURL, prevSnap, curURL, curSnap string) (string, bool) {
	if strings.TrimSpace(prevURL) == "" || strings.TrimSpace(prevURL) != strings.TrimSpace(curURL) || strings.TrimSpace(prevSnap) == "" {
		return curSnap, false
	}
	_, prevElems, prevText := splitBrowserSnapshotSections(prevSnap)
	curHeader, curElems, curText := splitBrowserSnapshotSections(curSnap)

	var b strings.Builder
	b.WriteString(curHeader)
	elemsSame := prevElems == curElems
	textDelta, textCompact := diffTextLinesCompact(prevText, curText)
	if !elemsSame && !textCompact {
		return curSnap, false
	}
	if elemsSame {
		b.WriteString("[DELTA same URL — interactive @eN elements unchanged]\n")
	} else {
		b.WriteString(curElems)
		if curElems != "" && !strings.HasSuffix(curElems, "\n") {
			b.WriteByte('\n')
		}
	}
	if textCompact {
		b.WriteString("\nVisible text delta:\n")
		b.WriteString(textDelta)
	} else if curText != "" {
		b.WriteString("\nVisible text excerpt:\n")
		b.WriteString(curText)
	}
	out := b.String()
	if len(out) >= len(curSnap) {
		return curSnap, false
	}
	return out, true
}

func cdpWaitForCondition(ctx context.Context, caller CDPCaller, tabID, text, selector, urlContains, readyState string, timeoutMs int) (BrowserWaitResult, error) {
	text = strings.TrimSpace(text)
	selector = strings.TrimSpace(selector)
	urlContains = strings.TrimSpace(urlContains)
	readyState = strings.ToLower(strings.TrimSpace(readyState))
	if text == "" && selector == "" && urlContains == "" && readyState == "" {
		readyState = "complete"
	}
	if timeoutMs <= 0 {
		timeoutMs = 5000
	}
	if timeoutMs < 100 {
		timeoutMs = 100
	}
	if timeoutMs > 15000 {
		timeoutMs = 15000
	}

	var parts []string
	if text != "" {
		parts = append(parts, "text="+truncateUTF8(text, 48))
	}
	if selector != "" {
		parts = append(parts, "selector="+truncateUTF8(selector, 48))
	}
	if urlContains != "" {
		parts = append(parts, "url="+truncateUTF8(urlContains, 48))
	}
	if readyState != "" {
		parts = append(parts, "ready="+readyState)
	}
	condDesc := strings.Join(parts, " && ")

	textJSON, _ := json.Marshal(strings.ToLower(text))
	selJSON, _ := json.Marshal(selector)
	urlJSON, _ := json.Marshal(strings.ToLower(urlContains))
	rsJSON, _ := json.Marshal(readyState)

	expr := fmt.Sprintf(`(() => {
  const wantText = %s;
  const wantSel = %s;
  const wantURL = %s;
  const wantRS = %s;
  const rs = String(document.readyState || '').toLowerCase();
  const curURL = String(location.href || '');
  const curTitle = String(document.title || '').slice(0, 160);
  let matched = true;
  if (matched && wantRS) {
    if (wantRS === 'interactive') matched = (rs === 'interactive' || rs === 'complete');
    else matched = (rs === wantRS);
  }
  if (matched && wantURL) {
    matched = curURL.toLowerCase().includes(wantURL);
  }
  if (matched && wantText) {
    const body = (document.body && document.body.innerText) ? document.body.innerText.toLowerCase() : '';
    matched = body.includes(wantText);
  }
  if (matched && wantSel) {
    try { matched = Boolean(document.querySelector(wantSel)); } catch (e) { return { matched: false, error: 'invalid_selector: ' + String(e && e.message || e), url: curURL, title: curTitle }; }
  }
  return { matched, url: curURL, title: curTitle };
})()`, string(textJSON), string(selJSON), string(urlJSON), string(rsJSON))

	start := time.Now()
	deadline := start.Add(time.Duration(timeoutMs) * time.Millisecond)
	var lastURL, lastTitle string
	for {
		raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
			"expression":    expr,
			"returnByValue": true,
			"awaitPromise":  false,
		})
		if err != nil {
			return BrowserWaitResult{}, err
		}
		var env struct {
			Result struct {
				Value struct {
					Matched bool   `json:"matched"`
					Error   string `json:"error"`
					URL     string `json:"url"`
					Title   string `json:"title"`
				} `json:"value"`
			} `json:"result"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			return BrowserWaitResult{}, fmt.Errorf("decode wait result: %w", err)
		}
		if env.Result.Value.Error != "" {
			return BrowserWaitResult{}, errors.New(env.Result.Value.Error)
		}
		lastURL = env.Result.Value.URL
		lastTitle = env.Result.Value.Title
		if env.Result.Value.Matched {
			return BrowserWaitResult{
				Matched:   true,
				Condition: condDesc,
				ElapsedMs: time.Since(start).Milliseconds(),
				URL:       lastURL,
				Title:     lastTitle,
			}, nil
		}
		if time.Now().After(deadline) {
			return BrowserWaitResult{
				Matched:   false,
				Condition: condDesc,
				ElapsedMs: time.Since(start).Milliseconds(),
				URL:       lastURL,
				Title:     lastTitle,
				TimedOut:  true,
			}, nil
		}
		select {
		case <-ctx.Done():
			return BrowserWaitResult{}, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func cdpSelectOption(ctx context.Context, caller CDPCaller, tabID string, px, py int, values, labels []string) ([]string, error) {
	if values == nil {
		values = []string{}
	}
	if labels == nil {
		labels = []string{}
	}
	valsJSON, _ := json.Marshal(values)
	lblsJSON, _ := json.Marshal(labels)
	expr := fmt.Sprintf(`(() => {
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  const x = Math.max(0, Math.min(vw - 1, %d));
  const y = Math.max(0, Math.min(vh - 1, %d));
  %s
  const hit = deepElementFromPoint(x, y).hit;
  const sel = hit && hit.closest ? hit.closest('select') : null;
  if (!sel || sel.tagName !== 'SELECT') {
    return { error: 'element is not a <select> dropdown' };
  }
  const wantValues = %s;
  const wantLabels = %s;
  const opts = Array.from(sel.options || []);
  const norm = (s) => String(s || '').trim();
  const matchOpt = (opt) => {
    const ov = norm(opt.value);
    const ol = norm(opt.textContent || opt.label || '');
    for (const w of wantValues) { if (ov === norm(w)) return true; }
    for (const w of wantLabels) { if (ol === norm(w)) return true; }
    const ovl = ov.toLowerCase();
    const oll = ol.toLowerCase();
    for (const w of wantValues) { if (ovl === norm(w).toLowerCase()) return true; }
    for (const w of wantLabels) { if (oll === norm(w).toLowerCase()) return true; }
    return false;
  };
  let matched = [];
  if (sel.multiple) {
    for (const opt of opts) {
      const m = matchOpt(opt);
      opt.selected = m;
      if (m) matched.push(norm(opt.value) || norm(opt.textContent || ''));
    }
  } else {
    const found = opts.find(matchOpt);
    if (found) {
      sel.value = found.value;
      found.selected = true;
      matched.push(norm(found.value) || norm(found.textContent || ''));
    }
  }
  if (matched.length === 0) {
    return { error: 'no matching option found in <select>' };
  }
  sel.dispatchEvent(new Event('input', { bubbles: true }));
  sel.dispatchEvent(new Event('change', { bubbles: true }));
  return { selected: matched };
})()`, px, py, deepElementFromPointJS, string(valsJSON), string(lblsJSON))

	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return nil, err
	}
	var env struct {
		Result struct {
			Value struct {
				Error    string   `json:"error"`
				Selected []string `json:"selected"`
			} `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, fmt.Errorf("decode select result: %w", err)
	}
	if env.Result.Value.Error != "" {
		return nil, errors.New(env.Result.Value.Error)
	}
	return env.Result.Value.Selected, nil
}

func cdpReadCheckedAt(ctx context.Context, caller CDPCaller, tabID string, px, py int) (bool, bool) {
	expr := fmt.Sprintf(`(() => {
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  %s
  const hit = deepElementFromPoint(Math.max(0, Math.min(vw - 1, %d)), Math.max(0, Math.min(vh - 1, %d))).hit;
  if (!hit) return { ok: false };
  const inp = (hit.tagName === 'INPUT') ? hit : (hit.closest && hit.closest('input[type="checkbox"],input[type="radio"]'));
  if (inp && typeof inp.checked === 'boolean') return { ok: true, checked: inp.checked };
  const aria = hit.getAttribute && hit.getAttribute('aria-checked');
  if (aria === 'true' || aria === 'false') return { ok: true, checked: aria === 'true' };
  return { ok: false };
})()`, deepElementFromPointJS, px, py)
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return false, false
	}
	var env struct {
		Result struct {
			Value struct {
				OK      bool `json:"ok"`
				Checked bool `json:"checked"`
			} `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &env) != nil || !env.Result.Value.OK {
		return false, false
	}
	return env.Result.Value.Checked, true
}

func cdpUploadFiles(ctx context.Context, caller CDPCaller, tabID string, px, py int, files []string) error {
	_, _ = caller.CallCDP(ctx, tabID, "DOM.enable", nil)
	_, _ = caller.CallCDP(ctx, tabID, "DOM.getDocument", map[string]any{"depth": 1})

	expr := fmt.Sprintf(`(() => {
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  %s
  const deep = deepElementFromPoint(Math.max(0, Math.min(vw - 1, %d)), Math.max(0, Math.min(vh - 1, %d)));
  const hit = deep.hit;
  const doc = deep.doc || document;
  if (!hit) return null;
  if (hit.tagName === 'INPUT' && String(hit.type || '').toLowerCase() === 'file') return hit;
  if (hit.closest) {
    const direct = hit.closest('input[type="file"]');
    if (direct) return direct;
    const lbl = hit.closest('label');
    if (lbl) {
      if (lbl.htmlFor) {
        const byId = (doc.getElementById ? doc.getElementById(lbl.htmlFor) : document.getElementById(lbl.htmlFor));
        if (byId && byId.tagName === 'INPUT' && String(byId.type || '').toLowerCase() === 'file') return byId;
      }
      const nested = lbl.querySelector('input[type="file"]');
      if (nested) return nested;
    }
  }
  return hit.querySelector ? hit.querySelector('input[type="file"]') : null;
})()`, deepElementFromPointJS, px, py)

	evalRaw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": false,
		"awaitPromise":  false,
	})
	if err != nil {
		return err
	}
	var evalEnv struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := json.Unmarshal(evalRaw, &evalEnv); err != nil {
		return fmt.Errorf("decode upload target: %w", err)
	}
	if evalEnv.Result.ObjectID == "" {
		return errors.New("no <input type=\"file\"> found at target ref")
	}

	reqRaw, err := caller.CallCDP(ctx, tabID, "DOM.requestNode", map[string]any{
		"objectId": evalEnv.Result.ObjectID,
	})
	if err != nil {
		return err
	}
	var reqEnv struct {
		NodeID int `json:"nodeId"`
	}
	if err := json.Unmarshal(reqRaw, &reqEnv); err != nil {
		return fmt.Errorf("decode DOM.requestNode: %w", err)
	}
	if reqEnv.NodeID <= 0 {
		return errors.New("could not resolve DOM node for file input")
	}
	_, err = caller.CallCDP(ctx, tabID, "DOM.setFileInputFiles", map[string]any{
		"nodeId": reqEnv.NodeID,
		"files":  files,
	})
	return err
}

func cdpInspectSensitiveTarget(ctx context.Context, caller CDPCaller, tabID string, px, py int, hasCoords, checkButton bool) (string, bool) {
	expr := fmt.Sprintf(`(() => {
  %s
  let el = null;
  if (%v) {
    const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
    const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
    el = deepElementFromPoint(Math.max(0, Math.min(vw - 1, %d)), Math.max(0, Math.min(vh - 1, %d))).hit;
  } else {
    el = document.activeElement;
    let depth = 0;
    while (el && el.shadowRoot && el.shadowRoot.activeElement && depth < 6) {
      el = el.shadowRoot.activeElement;
      depth++;
    }
  }
  if (!el || el.nodeType !== 1) return { sensitive: false, label: '' };
  const tag = String(el.tagName || '').toUpperCase();
  const type = String(el.type || '').toLowerCase();
  const ac = String(el.getAttribute && el.getAttribute('autocomplete') || '').toLowerCase();
  const hint = [
    el.getAttribute && el.getAttribute('name') || '',
    el.getAttribute && el.getAttribute('id') || '',
    el.getAttribute && el.getAttribute('aria-label') || '',
    el.getAttribute && el.getAttribute('placeholder') || '',
  ].join(' ');
  const sensitiveInputRe = /\b(otp|2fa|totp|mfa|verification.?code|security.?code|cvv|cvc|passcode|password)\b/i;
  if (tag === 'INPUT' && type === 'password') {
    return { sensitive: true, reason: 'Password field detected — hand over to human', label: hint };
  }
  if (ac && /(one-time-code|current-password|new-password|cc-number|cc-csc)/i.test(ac)) {
    return { sensitive: true, reason: 'Sensitive credential/OTP/card input detected (' + ac + ')', label: hint };
  }
  if ((tag === 'INPUT' || tag === 'TEXTAREA') && sensitiveInputRe.test(hint)) {
    return { sensitive: true, reason: 'Sensitive verification/password input detected', label: hint };
  }
  const label = [
    el.getAttribute && el.getAttribute('aria-label') || '',
    el.getAttribute && el.getAttribute('title') || '',
    (el.innerText || el.textContent || '').replace(/\s+/g, ' ').trim(),
  ].join(' ').slice(0, 120);
  return { sensitive: false, label };
})()`, deepElementFromPointJS, hasCoords, px, py)
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return "", false
	}
	var env struct {
		Result struct {
			Value struct {
				Sensitive bool   `json:"sensitive"`
				Reason    string `json:"reason"`
				Label     string `json:"label"`
			} `json:"value"`
		} `json:"result"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return "", false
	}
	if env.Result.Value.Sensitive {
		return defaultStr(env.Result.Value.Reason, "Sensitive input requires human takeover"), true
	}
	if checkButton {
		if phrase, hit := DetectSensitiveActionPhrase(env.Result.Value.Label); hit {
			return fmt.Sprintf("Sensitive action detected (%q) — human confirmation required", phrase), true
		}
	}
	return "", false
}

type cdpPickedElementInfo struct {
	Tag         string `json:"tag"`
	Role        string `json:"role"`
	Name        string `json:"name"`
	Selector    string `json:"selector"`
	TextExcerpt string `json:"text_excerpt"`
	PX          int    `json:"px"`
	PY          int    `json:"py"`
	PW          int    `json:"pw"`
	PH          int    `json:"ph"`
	VW          int    `json:"vw"`
	VH          int    `json:"vh"`
}

func cdpInspectElementAt(ctx context.Context, caller CDPCaller, tabID string, px, py int) (cdpPickedElementInfo, error) {
	expr := fmt.Sprintf(`(() => {
  %s
  const vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 1280);
  const vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 720);
  const cx = Math.max(0, Math.min(vw - 1, %d));
  const cy = Math.max(0, Math.min(vh - 1, %d));
  const deep = deepElementFromPoint(cx, cy);
  const el = deep.hit;
  if (!el || el.nodeType !== 1) return null;
  const tag = String(el.tagName || '').toLowerCase();
  const type = String(el.type || '').toLowerCase();
  const ac = String(el.getAttribute && el.getAttribute('autocomplete') || '').toLowerCase();
  const sensHint = [
    el.getAttribute && el.getAttribute('name') || '',
    el.getAttribute && el.getAttribute('id') || '',
    el.getAttribute && el.getAttribute('aria-label') || '',
    el.getAttribute && el.getAttribute('placeholder') || '',
  ].join(' ');
  const isSensitive = tag === 'input' && (
    type === 'password' ||
    /(one-time-code|current-password|new-password|cc-number|cc-csc)/i.test(ac) ||
    /\b(otp|2fa|totp|mfa|cvv|cvc|passcode|password)\b/i.test(sensHint)
  );
  const role = String(el.getAttribute && el.getAttribute('role') || '').trim().slice(0, 32);
  const esc = (s) => String(s || '').replace(/\\/g, '\\\\').replace(/"/g, '\\"');
  const safeId = (el.id && /^[a-zA-Z_][a-zA-Z0-9_-]{0,48}$/.test(el.id)) ? el.id : '';
  const buildSelector = (node) => {
    if (!node || node.nodeType !== 1) return '';
    const nTag = String(node.tagName || '').toLowerCase();
    const id = (node.id && /^[a-zA-Z_][a-zA-Z0-9_-]{0,48}$/.test(node.id)) ? node.id : '';
    if (id) return '#' + id;
    const tid = node.getAttribute && (node.getAttribute('data-testid') || node.getAttribute('data-test'));
    if (tid && tid.length <= 64) return '[data-testid="' + esc(tid) + '"]';
    const aria = node.getAttribute && node.getAttribute('aria-label');
    if (aria && aria.length <= 48) return nTag + '[aria-label="' + esc(aria) + '"]';
    const parts = [];
    let cur = node;
    for (let i = 0; i < 4 && cur && cur.nodeType === 1; i++) {
      const t = String(cur.tagName || '').toLowerCase();
      if (t === 'html' || t === 'body') { parts.unshift(t); break; }
      const cid = (cur.id && /^[a-zA-Z_][a-zA-Z0-9_-]{0,48}$/.test(cur.id)) ? cur.id : '';
      if (cid) { parts.unshift('#' + cid); break; }
      const parent = cur.parentElement;
      if (parent) {
        const siblings = Array.from(parent.children).filter((c) => c.tagName === cur.tagName);
        if (siblings.length > 1) {
          parts.unshift(t + ':nth-of-type(' + (siblings.indexOf(cur) + 1) + ')');
        } else {
          parts.unshift(t);
        }
      } else {
        parts.unshift(t);
      }
      cur = parent;
    }
    return parts.join(' > ');
  };
  const rect = el.getBoundingClientRect ? el.getBoundingClientRect() : { left: cx, top: cy, width: 1, height: 1 };
  const rawName = (el.getAttribute && (el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('title') || el.getAttribute('alt') || el.getAttribute('name'))) || '';
  const textSrc = isSensitive ? '' : String(el.innerText || el.textContent || (tag === 'input' ? (el.value || '') : '')).replace(/\s+/g, ' ').trim();
  const name = isSensitive ? String(rawName || safeId).replace(/\s+/g, ' ').trim().slice(0, 120) : String(rawName || textSrc || safeId).replace(/\s+/g, ' ').trim().slice(0, 120);
  const text_excerpt = isSensitive ? '' : textSrc.slice(0, 160);
  return {
    tag,
    role,
    name,
    selector: String(buildSelector(el) || tag).slice(0, 240),
    text_excerpt,
    px: Math.max(0, Math.round((rect.left || 0) + (deep.offsetX || 0))),
    py: Math.max(0, Math.round((rect.top || 0) + (deep.offsetY || 0))),
    pw: Math.max(1, Math.round(rect.width || 1)),
    ph: Math.max(1, Math.round(rect.height || 1)),
    vw,
    vh,
  };
})()`, deepElementFromPointJS, px, py)
	raw, err := caller.CallCDP(ctx, tabID, "Runtime.evaluate", map[string]any{
		"expression":    expr,
		"returnByValue": true,
		"awaitPromise":  false,
	})
	if err != nil {
		return cdpPickedElementInfo{}, err
	}
	var env struct {
		Result struct {
			Value *cdpPickedElementInfo `json:"value"`
		} `json:"result"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return cdpPickedElementInfo{}, err
	}
	if env.Result.Value == nil || env.Result.Value.Tag == "" {
		return cdpPickedElementInfo{}, errors.New("no element found at coordinates")
	}
	return *env.Result.Value, nil
}
