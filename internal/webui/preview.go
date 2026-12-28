package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/warmdev/modex/internal/preview"
	"github.com/warmdev/modex/internal/remotehub"
)

const (
	maxPreviewHTMLBytes = 8 << 20 // 8 MiB max buffered HTML for bridge script injection
	maxPreviewPathBytes = 384
)

var (
	headOpenTagRe  = regexp.MustCompile(`(?i)<head(?:\s[^>]*)?>`)
	bodyCloseTagRe = regexp.MustCompile(`(?i)</body>`)
)

type trackedPreviewConn struct {
	net.Conn
	tunnel    *previewTunnel
	closeOnce sync.Once
}

func (c *trackedPreviewConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.tunnel.untrackConn(c)
		err = c.Conn.Close()
	})
	return err
}

type compositeReadCloser struct {
	io.Reader
	closer io.Closer
}

func (c *compositeReadCloser) Close() error {
	if c.closer == nil {
		return nil
	}
	return c.closer.Close()
}

type previewTunnel struct {
	id          string
	hostID      string
	hostGen     uint64
	targetHost  string
	targetPort  int
	dialHost    string
	localPort   int
	bridgeToken string
	listener    net.Listener
	httpSrv     *http.Server
	tr          *http.Transport
	ctx         context.Context
	cancel      context.CancelFunc
	connMu      sync.Mutex
	conns       map[*trackedPreviewConn]struct{}
	connsClosed bool
	closeOnce   sync.Once
}

func (t *previewTunnel) trackConn(nc net.Conn) (net.Conn, error) {
	tc := &trackedPreviewConn{Conn: nc, tunnel: t}
	t.connMu.Lock()
	if t.connsClosed {
		t.connMu.Unlock()
		_ = nc.Close()
		return nil, context.Canceled
	}
	if t.conns == nil {
		t.conns = make(map[*trackedPreviewConn]struct{})
	}
	t.conns[tc] = struct{}{}
	t.connMu.Unlock()
	return tc, nil
}

func (t *previewTunnel) untrackConn(tc *trackedPreviewConn) {
	t.connMu.Lock()
	delete(t.conns, tc)
	t.connMu.Unlock()
}

func (t *previewTunnel) closeAllConns() {
	t.connMu.Lock()
	t.connsClosed = true
	pending := make([]*trackedPreviewConn, 0, len(t.conns))
	for c := range t.conns {
		pending = append(pending, c)
	}
	t.conns = nil
	t.connMu.Unlock()
	for _, c := range pending {
		_ = c.Close()
	}
}

func (t *previewTunnel) close() {
	if t == nil {
		return
	}
	t.closeOnce.Do(func() {
		t.closeAllConns()
		if t.cancel != nil {
			t.cancel()
		}
		if t.tr != nil {
			t.tr.CloseIdleConnections()
		}
		if t.httpSrv != nil {
			_ = t.httpSrv.Close()
		}
		if t.listener != nil {
			_ = t.listener.Close()
		}
	})
}

func (t *previewTunnel) snapshotMap(routePath string) map[string]any {
	cleanPath := sanitizePreviewRoutePath(routePath)
	origin := fmt.Sprintf("http://127.0.0.1:%d", t.localPort)
	return map[string]any{
		"active":       true,
		"tunnel_id":    t.id,
		"host_id":      t.hostID,
		"target_host":  t.targetHost,
		"target_port":  t.targetPort,
		"local_port":   t.localPort,
		"origin":       origin,
		"url":          origin + cleanPath,
		"bridge_token": t.bridgeToken,
	}
}

func sanitizePreviewRoutePath(raw string) string {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		if raw[i] < 0x20 || raw[i] == 0x7f {
			continue
		}
		b.WriteByte(raw[i])
	}
	clean := strings.TrimSpace(b.String())
	if clean == "" {
		return "/"
	}
	// Refuse scheme/authority injection like //evil.com or http://...
	if strings.HasPrefix(clean, "//") {
		clean = "/" + strings.TrimLeft(clean, "/")
	}
	if !strings.HasPrefix(clean, "/") {
		if strings.HasPrefix(clean, "?") || strings.HasPrefix(clean, "#") {
			clean = "/" + clean
		} else {
			clean = "/" + clean
		}
	}
	if len(clean) > maxPreviewPathBytes {
		clean = clean[:maxPreviewPathBytes]
	}
	return clean
}

func normalizePreviewHostParam(raw string) (string, bool) {
	trimmed := strings.ToLower(strings.Trim(strings.TrimSpace(raw), "[]"))
	switch trimmed {
	case "", "localhost":
		return "localhost", true
	case "127.0.0.1":
		return "127.0.0.1", true
	case "::1":
		return "::1", true
	default:
		return "", false
	}
}

func directiveAllowsArbitraryInline(tokens []string) bool {
	hasUnsafeInline := false
	for _, tok := range tokens {
		low := strings.ToLower(tok)
		if low == "'unsafe-inline'" {
			hasUnsafeInline = true
		} else if low == "'strict-dynamic'" ||
			strings.HasPrefix(low, "'nonce-") ||
			strings.HasPrefix(low, "'sha256-") ||
			strings.HasPrefix(low, "'sha384-") ||
			strings.HasPrefix(low, "'sha512-") {
			return false
		}
	}
	return hasUnsafeInline
}

func appendCSPScriptHash(name string, tokens []string, scriptHashToken string) string {
	kept := make([]string, 0, len(tokens)+1)
	seenHash := false
	for _, tok := range tokens {
		if strings.EqualFold(tok, "'none'") {
			continue
		}
		if tok == scriptHashToken {
			seenHash = true
		}
		kept = append(kept, tok)
	}
	if !seenHash {
		kept = append(kept, scriptHashToken)
	}
	return name + " " + strings.Join(kept, " ")
}

func rewritePreviewCSP(raw, scriptHashToken string) string {
	parts := strings.Split(raw, ";")
	directives := make([]string, 0, len(parts)+1)
	scriptElemIdx := -1
	scriptSrcIdx := -1
	defaultSrcIdx := -1
	var defaultSrcTokens []string
	var scriptElemTokens []string
	var scriptSrcTokens []string

	for _, p := range parts {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		fields := strings.Fields(trimmed)
		if len(fields) == 0 {
			continue
		}
		name := strings.ToLower(fields[0])
		if name == "frame-ancestors" {
			continue
		}
		idx := len(directives)
		directives = append(directives, trimmed)
		switch name {
		case "script-src-elem":
			scriptElemIdx = idx
			scriptElemTokens = fields[1:]
		case "script-src":
			scriptSrcIdx = idx
			scriptSrcTokens = fields[1:]
		case "default-src":
			defaultSrcIdx = idx
			defaultSrcTokens = fields[1:]
		}
	}

	if scriptHashToken != "" && len(directives) > 0 {
		if scriptElemIdx >= 0 && !directiveAllowsArbitraryInline(scriptElemTokens) {
			fields := strings.Fields(directives[scriptElemIdx])
			directives[scriptElemIdx] = appendCSPScriptHash(fields[0], fields[1:], scriptHashToken)
		}
		if scriptSrcIdx >= 0 && !directiveAllowsArbitraryInline(scriptSrcTokens) {
			fields := strings.Fields(directives[scriptSrcIdx])
			directives[scriptSrcIdx] = appendCSPScriptHash(fields[0], fields[1:], scriptHashToken)
		}
		if scriptElemIdx < 0 && scriptSrcIdx < 0 && defaultSrcIdx >= 0 && !directiveAllowsArbitraryInline(defaultSrcTokens) {
			directives = append(directives, appendCSPScriptHash("script-src", defaultSrcTokens, scriptHashToken))
		}
	}

	return strings.Join(directives, "; ")
}

func rewriteCSPHeaderValues(values []string, scriptHashToken string) []string {
	out := make([]string, 0, len(values))
	for _, rawVal := range values {
		// Per CSP3 grammar, one header field may combine comma-separated policies.
		subPolicies := strings.Split(rawVal, ",")
		rewrittenSubs := make([]string, 0, len(subPolicies))
		for _, sub := range subPolicies {
			if cleaned := rewritePreviewCSP(sub, scriptHashToken); cleaned != "" {
				rewrittenSubs = append(rewrittenSubs, cleaned)
			}
		}
		if len(rewrittenSubs) > 0 {
			out = append(out, strings.Join(rewrittenSubs, ", "))
		}
	}
	return out
}

func rewriteLoopbackRedirectLocation(loc string, targetPort, localPort int) string {
	trimmed := strings.TrimSpace(loc)
	if trimmed == "" {
		return loc
	}
	u, err := url.Parse(trimmed)
	if err != nil || !u.IsAbs() {
		return loc
	}
	if !strings.EqualFold(u.Scheme, "http") {
		return loc
	}
	host := strings.ToLower(strings.Trim(u.Hostname(), "[]"))
	if host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return loc
	}
	p, err := strconv.Atoi(u.Port())
	if err != nil || p != targetPort {
		return loc
	}
	u.Host = fmt.Sprintf("127.0.0.1:%d", localPort)
	return u.String()
}

func marshalScriptSafeJSON(v any) string {
	raw := mustMarshalJSON(v)
	r := strings.NewReplacer(
		"<", `\u003c`,
		">", `\u003e`,
		"&", `\u0026`,
		"</", `<\/`,
		"\u2028", `\u2028`,
		"\u2029", `\u2029`,
	)
	return r.Replace(string(raw))
}

func buildPreviewBridgeScriptTag(bridgeToken string, parentOrigins []string) (string, string) {
	sorted := append([]string(nil), parentOrigins...)
	sort.Strings(sorted)
	tokenJS := marshalScriptSafeJSON(bridgeToken)
	originsJS := marshalScriptSafeJSON(sorted)
	scriptTemplate := `(function(){
  var __cs = document.currentScript;
  if (__cs && __cs.parentNode) __cs.parentNode.removeChild(__cs);
  if (window.__modexPreviewInstalled) return;
  window.__modexPreviewInstalled = true;
  var BRIDGE_TOKEN = __BRIDGE_TOKEN__;
  var ALLOWED_ORIGINS = __ALLOWED_ORIGINS__;
  var ALLOWED_SET = {};
  for (var i = 0; i < ALLOWED_ORIGINS.length; i++) ALLOWED_SET[ALLOWED_ORIGINS[i]] = true;
  var MAX_STR = 240;

  function cleanStr(s, maxLen) {
    return String(s || '').replace(/[\r\n\t\x00-\x1f\x7f]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, maxLen || MAX_STR);
  }

  function postToParent(type, extra) {
    if (!window.parent || window.parent === window) return;
    var payload = { __modexPreview: true, token: BRIDGE_TOKEN, type: type };
    if (extra) {
      var ks = Object.keys(extra);
      for (var k = 0; k < ks.length; k++) payload[ks[k]] = extra[ks[k]];
    }
    var anc = window.location && window.location.ancestorOrigins;
    if (anc && anc.length > 0 && ALLOWED_SET[anc[0]]) {
      try { window.parent.postMessage(payload, anc[0]); } catch (_) {}
      return;
    }
    for (var j = 0; j < ALLOWED_ORIGINS.length; j++) {
      try { window.parent.postMessage(payload, ALLOWED_ORIGINS[j]); } catch (_) {}
    }
  }

  function emitRoute() {
    try {
      var p = (window.location.pathname || '/') + (window.location.search || '') + (window.location.hash || '');
      postToParent('route', { path: String(p).slice(0, 384) });
    } catch (_) {}
  }

  var origPush = history.pushState;
  history.pushState = function() {
    var ret = origPush.apply(this, arguments);
    setTimeout(emitRoute, 0);
    return ret;
  };
  var origReplace = history.replaceState;
  history.replaceState = function() {
    var ret = origReplace.apply(this, arguments);
    setTimeout(emitRoute, 0);
    return ret;
  };
  window.addEventListener('popstate', emitRoute);
  window.addEventListener('hashchange', emitRoute);

  var lastConsoleMsg = '';
  var origConsoleError = console.error;
  console.error = function() {
    try {
      var parts = [];
      for (var i = 0; i < arguments.length && i < 6; i++) {
        var a = arguments[i];
        if (a && a.message) parts.push(a.message);
        else if (typeof a === 'object') {
          try { parts.push(JSON.stringify(a)); } catch (_) { parts.push(String(a)); }
        } else {
          parts.push(String(a));
        }
      }
      var msg = cleanStr(parts.join(' '), MAX_STR);
      if (msg && msg !== lastConsoleMsg) {
        lastConsoleMsg = msg;
        postToParent('console_error', { message: msg, source: '', line: 0 });
      }
    } catch (_) {}
    if (origConsoleError) return origConsoleError.apply(this, arguments);
  };

  window.addEventListener('error', function(ev) {
    try {
      var msg = cleanStr((ev && ev.message) || 'Uncaught error', MAX_STR);
      var src = cleanStr((ev && ev.filename) || '', 120);
      var line = (ev && typeof ev.lineno === 'number') ? ev.lineno : 0;
      postToParent('console_error', { message: msg, source: src, line: line });
    } catch (_) {}
  });

  window.addEventListener('unhandledrejection', function(ev) {
    try {
      var r = ev && ev.reason;
      var msg = cleanStr((r && r.message) ? r.message : String(r || 'Unhandled promise rejection'), MAX_STR);
      postToParent('console_error', { message: 'Unhandled rejection: ' + msg, source: '', line: 0 });
    } catch (_) {}
  });

  if (typeof window.fetch === 'function') {
    var origFetch = window.fetch;
    window.fetch = function(input, init) {
      var method = (init && init.method) ? String(init.method).toUpperCase() : ((input && input.method) ? String(input.method).toUpperCase() : 'GET');
      var rawUrl = typeof input === 'string' ? input : (input && input.url ? String(input.url) : '');
      return origFetch.apply(this, arguments).then(function(res) {
        if (res && res.status >= 400) {
          postToParent('network_error', { method: method, url: rawUrl, statusCode: res.status, reason: cleanStr(res.statusText || '', 80) });
        }
        return res;
      }, function(err) {
        postToParent('network_error', { method: method, url: rawUrl, statusCode: 0, reason: cleanStr(err && err.message ? err.message : 'Fetch failed', 80) });
        throw err;
      });
    };
  }

  if (typeof XMLHttpRequest === 'function') {
    var origOpen = XMLHttpRequest.prototype.open;
    var origSend = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.open = function(m, u) {
      this.__modexM = m ? String(m).toUpperCase() : 'GET';
      this.__modexU = u ? String(u) : '';
      return origOpen.apply(this, arguments);
    };
    XMLHttpRequest.prototype.send = function() {
      var xhr = this;
      if (!xhr.__modexHooked) {
        xhr.__modexHooked = true;
        xhr.addEventListener('loadend', function() {
          if (xhr.status === 0 || xhr.status >= 400) {
            postToParent('network_error', { method: xhr.__modexM || 'GET', url: xhr.__modexU || '', statusCode: xhr.status || 0, reason: cleanStr(xhr.statusText || '', 80) });
          }
        });
      }
      return origSend.apply(this, arguments);
    };
  }

  var inspectEnabled = false;
  var hlBox = null;
  var hlLabel = null;

  function ensureHighlightOverlay() {
    if (hlBox) return;
    hlBox = document.createElement('div');
    hlBox.setAttribute('data-modex-preview', '1');
    hlBox.style.cssText = 'position:fixed;pointer-events:none;z-index:2147483646;border:2px solid #89B4FA;background:rgba(137,180,250,0.14);border-radius:4px;display:none;box-sizing:border-box;';
    hlLabel = document.createElement('div');
    hlLabel.setAttribute('data-modex-preview', '1');
    hlLabel.style.cssText = 'position:fixed;pointer-events:none;z-index:2147483647;background:#181825;color:#CDD6F4;border:1px solid #45475A;font:11px/1.3 ui-monospace,monospace;padding:2px 6px;border-radius:5px;display:none;max-width:300px;white-space:nowrap;overflow:hidden;text-overflow:ellipsis;';
    var root = document.body || document.documentElement;
    if (root) {
      root.appendChild(hlBox);
      root.appendChild(hlLabel);
    }
  }

  function hideHighlight() {
    if (hlBox) hlBox.style.display = 'none';
    if (hlLabel) hlLabel.style.display = 'none';
  }

  function isOverlayEl(el) {
    return !el || (el.getAttribute && el.getAttribute('data-modex-preview') === '1');
  }

  function extractElementInfo(el) {
    if (!el || el === document.documentElement || el === document.body || isOverlayEl(el)) return null;
    var rect = el.getBoundingClientRect();
    if (!rect || rect.width <= 0 || rect.height <= 0) return null;
    var vw = window.innerWidth || document.documentElement.clientWidth || 1;
    var vh = window.innerHeight || document.documentElement.clientHeight || 1;

    function buildSelector(node) {
      var parts = [];
      var cur = node;
      for (var depth = 0; depth < 4 && cur && cur.nodeType === 1 && cur !== document.body && cur !== document.documentElement; depth++) {
        var tag = (cur.tagName || '').toLowerCase();
        if (!tag) break;
        if (cur.id && /^[A-Za-z_][A-Za-z0-9_:-]{0,40}$/.test(cur.id)) { parts.unshift(tag + '#' + cur.id); break; }
        var tid = cur.getAttribute && cur.getAttribute('data-testid');
        if (tid && tid.length <= 48 && !/["\\\r\n]/.test(tid)) { parts.unshift(tag + '[data-testid="' + tid + '"]'); break; }
        var seg = tag;
        if (typeof cur.className === 'string' && cur.className.trim()) {
          var cls = cur.className.trim().split(/\s+/).filter(function(c){ return c.length > 0 && c.length <= 32 && /^[A-Za-z_-][A-Za-z0-9_-]*$/.test(c); }).slice(0, 2);
          if (cls.length) seg += '.' + cls.join('.');
        }
        if (cur.parentElement) {
          var same = 0, idx = 1, sibs = cur.parentElement.children;
          for (var i = 0; i < sibs.length; i++) {
            if (sibs[i].tagName === cur.tagName) { same++; if (sibs[i] === cur) idx = same; }
          }
          if (same > 1) seg += ':nth-of-type(' + idx + ')';
        }
        parts.unshift(seg);
        cur = cur.parentElement;
      }
      return parts.join(' > ');
    }

    var skipNames = { InnerLayoutRouter:1, OuterLayoutRouter:1, RenderFromTemplateContext:1, ScrollAndFocusHandler:1, ErrorBoundary:1, ErrorBoundaryHandler:1, LoadingBoundary:1, NotFoundBoundary:1, RedirectBoundary:1, HotReload:1, AppRouter:1, Router:1, Suspense:1, Fragment:1, Provider:1, Consumer:1, ServerRoot:1, RootErrorBoundary:1, TemplateContext:1 };
    function parseDebugStack(stack) {
      if (typeof stack !== 'string') return '';
      var lines = stack.split('\n');
      for (var i = 0; i < lines.length; i++) {
        var line = lines[i];
        if (!line || line.indexOf('node_modules') >= 0) continue;
        var m = line.match(/(?:webpack-internal:\/\/\/[^/]*\/|\(?https?:\/\/[^/]+\/|file:\/\/)?([A-Za-z0-9_./@-]+\.(?:tsx|ts|jsx|js|vue|svelte|astro)):(\d+)/);
        if (m && m[1]) return m[1] + ':' + m[2];
      }
      return '';
    }

    var component = '', source = '', probe = el;
    for (var hop = 0; hop < 8 && probe && (!component || !source); hop++) {
      var keys = Object.keys(probe);
      for (var k = 0; k < keys.length; k++) {
        var key = keys[k];
        if (key.indexOf('__reactFiber$') === 0 || key.indexOf('__reactInternalInstance$') === 0) {
          var fiber = probe[key];
          for (var f = 0; f < 24 && fiber; f++) {
            if (!source && fiber._debugSource && fiber._debugSource.fileName) {
              source = fiber._debugSource.fileName + (fiber._debugSource.lineNumber ? ':' + fiber._debugSource.lineNumber : '');
            }
            if (!source && fiber._debugStack) {
              source = parseDebugStack(typeof fiber._debugStack === 'string' ? fiber._debugStack : fiber._debugStack.stack);
            }
            var t = fiber.type, nm = '';
            if (typeof t === 'function') nm = t.displayName || t.name || '';
            else if (t && typeof t === 'object') nm = t.displayName || (t.render && (t.render.displayName || t.render.name)) || (t.type && (t.type.displayName || t.type.name)) || '';
            if (!component && nm && nm.length <= 64 && !skipNames[nm] && /^[A-Z]/.test(nm)) component = nm;
            if (component && source) break;
            fiber = fiber.return;
          }
          break;
        }
      }
      if (!component && probe.__vueParentComponent && probe.__vueParentComponent.type) {
        var vt = probe.__vueParentComponent.type;
        component = vt.__name || vt.name || '';
        if (!source && vt.__file) source = vt.__file;
      }
      if (!source && probe.__svelte_meta && probe.__svelte_meta.loc && probe.__svelte_meta.loc.file) {
        var loc = probe.__svelte_meta.loc;
        source = loc.file + (loc.line ? ':' + (loc.line + 1) : '');
      }
      if (!source && probe.getAttribute) {
        source = probe.getAttribute('data-source') || probe.getAttribute('data-loc') || probe.getAttribute('data-astro-source-file') || '';
      }
      probe = probe.parentElement;
    }

    var bx = Math.max(0, Math.min(0.99, rect.left / vw));
    var by = Math.max(0, Math.min(0.99, rect.top / vh));
    var br = Math.max(bx + 0.01, Math.min(1, rect.right / vw));
    var bb = Math.max(by + 0.01, Math.min(1, rect.bottom / vh));
    var snippet = cleanStr(el.innerText || (el.getAttribute && (el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('alt'))) || '', 80);
    return {
      tag: cleanStr((el.tagName || '').toLowerCase(), 24),
      selector: cleanStr(buildSelector(el), 180),
      component: cleanStr(component, 80),
      source: cleanStr(source, 200),
      textSnippet: snippet,
      bounds: { x: bx, y: by, w: Math.max(0.01, br - bx), h: Math.max(0.01, bb - by) }
    };
  }

  document.addEventListener('pointermove', function(ev) {
    if (!inspectEnabled) return;
    ensureHighlightOverlay();
    var target = document.elementFromPoint(ev.clientX, ev.clientY);
    var info = extractElementInfo(target);
    if (!info || !target) { hideHighlight(); return; }
    var rect = target.getBoundingClientRect();
    hlBox.style.display = 'block';
    hlBox.style.left = rect.left + 'px';
    hlBox.style.top = rect.top + 'px';
    hlBox.style.width = rect.width + 'px';
    hlBox.style.height = rect.height + 'px';
    hlLabel.style.display = 'block';
    hlLabel.textContent = info.component ? ('<' + info.component + ' />') : (info.selector || ('<' + info.tag + '>'));
    hlLabel.style.left = Math.max(4, Math.min(window.innerWidth - 220, rect.left)) + 'px';
    hlLabel.style.top = Math.max(4, rect.top > 26 ? rect.top - 24 : rect.bottom + 4) + 'px';
  }, true);

  document.addEventListener('click', function(ev) {
    if (!inspectEnabled) return;
    ev.preventDefault();
    ev.stopPropagation();
    var target = document.elementFromPoint(ev.clientX, ev.clientY);
    var info = extractElementInfo(target);
    hideHighlight();
    inspectEnabled = false;
    document.documentElement.style.cursor = '';
    if (info) postToParent('element_picked', { element: info });
  }, true);

  function collectInlineCSS() {
    var out = '';
    try {
      var sheets = document.styleSheets;
      for (var i = 0; i < sheets.length; i++) {
        try {
          var rules = sheets[i].cssRules;
          if (!rules) continue;
          for (var j = 0; j < rules.length; j++) out += rules[j].cssText + '\n';
        } catch (_) {}
      }
    } catch (_) {}
    return out;
  }

  function renderTier2Snapshot(vw, vh, outW, outH) {
    var canvas = document.createElement('canvas');
    canvas.width = outW;
    canvas.height = outH;
    var ctx = canvas.getContext('2d');
    if (!ctx) return '';
    var sx = outW / vw, sy = outH / vh;
    var bodyStyle = window.getComputedStyle(document.body || document.documentElement);
    ctx.fillStyle = (bodyStyle && bodyStyle.backgroundColor && bodyStyle.backgroundColor !== 'rgba(0, 0, 0, 0)') ? bodyStyle.backgroundColor : '#1E1E2E';
    ctx.fillRect(0, 0, outW, outH);
    var nodes = document.querySelectorAll('*');
    var drawn = 0;
    for (var i = 0; i < nodes.length && drawn < 600; i++) {
      var el = nodes[i];
      if (isOverlayEl(el)) continue;
      var st = window.getComputedStyle(el);
      if (!st || st.display === 'none' || st.visibility === 'hidden' || st.opacity === '0') continue;
      var r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0 || r.right < 0 || r.bottom < 0 || r.left > vw || r.top > vh) continue;
      var rx = r.left * sx, ry = r.top * sy, rw = r.width * sx, rh = r.height * sy;
      if (st.backgroundColor && st.backgroundColor !== 'rgba(0, 0, 0, 0)' && st.backgroundColor !== 'transparent') {
        ctx.fillStyle = st.backgroundColor;
        ctx.fillRect(rx, ry, rw, rh);
        drawn++;
      }
      var bw = parseFloat(st.borderTopWidth || '0') || 0;
      if (bw > 0 && st.borderTopColor && st.borderTopColor !== 'rgba(0, 0, 0, 0)') {
        ctx.strokeStyle = st.borderTopColor;
        ctx.lineWidth = Math.max(1, bw * sx);
        ctx.strokeRect(rx, ry, rw, rh);
      }
      var txt = '';
      for (var c = 0; c < el.childNodes.length; c++) {
        if (el.childNodes[c].nodeType === 3) txt += el.childNodes[c].nodeValue || '';
      }
      txt = cleanStr(txt, 140);
      if (txt) {
        var fz = Math.max(9, (parseFloat(st.fontSize || '14') || 14) * sy);
        ctx.fillStyle = st.color || '#CDD6F4';
        ctx.font = (st.fontWeight || '400') + ' ' + Math.round(fz) + 'px sans-serif';
        ctx.textBaseline = 'top';
        ctx.fillText(txt, rx + 2, ry + 2, Math.max(12, rw - 4));
        drawn++;
      }
    }
    return canvas.toDataURL('image/png');
  }

  function encodeCanvasLimit(canvas) {
    var png = canvas.toDataURL('image/png');
    if (png.length <= 2700000) return png;
    return canvas.toDataURL('image/jpeg', 0.9);
  }

  function captureViewport(reqId) {
    var vw = Math.max(1, window.innerWidth || document.documentElement.clientWidth || 800);
    var vh = Math.max(1, window.innerHeight || document.documentElement.clientHeight || 600);
    var scale = Math.min(1, 1440 / Math.max(vw, vh));
    var outW = Math.max(1, Math.round(vw * scale));
    var outH = Math.max(1, Math.round(vh * scale));
    var wasInspect = inspectEnabled;
    hideHighlight();
    try {
      var clone = document.documentElement.cloneNode(true);
      var rm = clone.querySelectorAll('script, style, link[rel="stylesheet"], [data-modex-preview], noscript');
      for (var i = 0; i < rm.length; i++) {
        if (rm[i].parentNode) rm[i].parentNode.removeChild(rm[i]);
      }
      var origInputs = document.querySelectorAll('input, textarea, select');
      var cloneInputs = clone.querySelectorAll('input, textarea, select');
      for (var k = 0; k < origInputs.length && k < cloneInputs.length; k++) {
        cloneInputs[k].setAttribute('value', origInputs[k].value || '');
        if (origInputs[k].tagName === 'TEXTAREA') cloneInputs[k].textContent = origInputs[k].value || '';
      }
      var head = clone.querySelector('head') || clone;
      var styleEl = document.createElementNS('http://www.w3.org/1999/xhtml', 'style');
      styleEl.textContent = collectInlineCSS();
      head.appendChild(styleEl);
      var xhtml = new XMLSerializer().serializeToString(clone);
      var svg = '<svg xmlns="http://www.w3.org/2000/svg" width="' + vw + '" height="' + vh + '"><foreignObject width="100%" height="100%">' + xhtml + '</foreignObject></svg>';
      var img = new Image();
      var done = false;
      var fallbackTimer = setTimeout(function() {
        if (done) return;
        done = true;
        var dataUrl = renderTier2Snapshot(vw, vh, outW, outH);
        inspectEnabled = wasInspect;
        postToParent('captured', { reqId: reqId, dataUrl: dataUrl, width: outW, height: outH, fallback: true });
      }, 900);
      img.onload = function() {
        if (done) return;
        done = true;
        clearTimeout(fallbackTimer);
        try {
          var canvas = document.createElement('canvas');
          canvas.width = outW;
          canvas.height = outH;
          var ctx = canvas.getContext('2d');
          ctx.drawImage(img, 0, 0, outW, outH);
          var url = encodeCanvasLimit(canvas);
          inspectEnabled = wasInspect;
          postToParent('captured', { reqId: reqId, dataUrl: url, width: outW, height: outH, fallback: false });
        } catch (_) {
          var dataUrl = renderTier2Snapshot(vw, vh, outW, outH);
          inspectEnabled = wasInspect;
          postToParent('captured', { reqId: reqId, dataUrl: dataUrl, width: outW, height: outH, fallback: true });
        }
      };
      img.onerror = function() {
        if (done) return;
        done = true;
        clearTimeout(fallbackTimer);
        var dataUrl = renderTier2Snapshot(vw, vh, outW, outH);
        inspectEnabled = wasInspect;
        postToParent('captured', { reqId: reqId, dataUrl: dataUrl, width: outW, height: outH, fallback: true });
      };
      img.src = 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(svg);
    } catch (_) {
      var dataUrl = renderTier2Snapshot(vw, vh, outW, outH);
      inspectEnabled = wasInspect;
      postToParent('captured', { reqId: reqId, dataUrl: dataUrl, width: outW, height: outH, fallback: true });
    }
  }

  window.addEventListener('message', function(ev) {
    if (!ALLOWED_SET[ev.origin] || !ev.data || ev.data.__modexPreviewCmd !== true || ev.data.token !== BRIDGE_TOKEN) return;
    if (ev.data.cmd === 'set_inspect') {
      inspectEnabled = Boolean(ev.data.enabled);
      document.documentElement.style.cursor = inspectEnabled ? 'crosshair' : '';
      if (!inspectEnabled) hideHighlight();
    } else if (ev.data.cmd === 'navigate') {
      var p = String(ev.data.path || '/');
      if (p.indexOf('/') === 0 && p.indexOf('//') !== 0) {
        window.location.assign(p);
      }
    } else if (ev.data.cmd === 'capture') {
      captureViewport(String(ev.data.reqId || ''));
    }
  });

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', emitRoute);
  } else {
    setTimeout(emitRoute, 0);
  }
})();`

	scriptBody := strings.NewReplacer(
		"__BRIDGE_TOKEN__", tokenJS,
		"__ALLOWED_ORIGINS__", originsJS,
	).Replace(scriptTemplate)

	sum := sha256.Sum256([]byte(scriptBody))
	scriptHashToken := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

	return `<script data-modex-preview="1">` + scriptBody + `</script>`, scriptHashToken
}

func injectPreviewScriptHTML(htmlBytes []byte, scriptTag string) []byte {
	if loc := headOpenTagRe.FindIndex(htmlBytes); loc != nil {
		out := make([]byte, 0, len(htmlBytes)+len(scriptTag))
		out = append(out, htmlBytes[:loc[1]]...)
		out = append(out, scriptTag...)
		out = append(out, htmlBytes[loc[1]:]...)
		return out
	}
	if loc := bodyCloseTagRe.FindIndex(htmlBytes); loc != nil {
		out := make([]byte, 0, len(htmlBytes)+len(scriptTag))
		out = append(out, htmlBytes[:loc[0]]...)
		out = append(out, scriptTag...)
		out = append(out, htmlBytes[loc[0]:]...)
		return out
	}
	out := make([]byte, 0, len(htmlBytes)+len(scriptTag))
	out = append(out, scriptTag...)
	out = append(out, htmlBytes...)
	return out
}

func (s *Server) currentHostGen() uint64 {
	s.hubMu.RLock()
	defer s.hubMu.RUnlock()
	return s.hostGen
}

func (s *Server) closeActivePreview() {
	s.previewMu.Lock()
	old := s.activePreview
	s.activePreview = nil
	s.previewMu.Unlock()
	if old != nil {
		old.close()
	}
}

func (s *Server) allowedParentOriginsList() []string {
	out := make([]string, 0, len(s.allowedOrigins))
	for origin := range s.allowedOrigins {
		out = append(out, origin)
	}
	return out
}

func (s *Server) handleOpenPreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Host string `json:"host"`
		Port int    `json:"port"`
		Path string `json:"path"`
	}
	if err := decodeBoundedJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid preview request JSON payload"})
		return
	}
	if in.Port < 1 || in.Port > 65535 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preview port must be 1..65535"})
		return
	}
	excluded := map[int]bool{}
	if s.boundPortInt > 0 {
		excluded[s.boundPortInt] = true
	}
	if preview.IsExcludedPort(in.Port, excluded) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "that port is reserved by Modex or system daemons"})
		return
	}
	reqHost, ok := normalizePreviewHostParam(in.Host)
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "preview host must be localhost, 127.0.0.1, or ::1"})
		return
	}
	cleanPath := sanitizePreviewRoutePath(in.Path)

	s.hubMu.RLock()
	hostID := s.activeHostID
	hostGen := s.hostGen
	hc := s.hub
	s.hubMu.RUnlock()

	var dialContext func(ctx context.Context, network, addr string) (net.Conn, error)
	dialHost := reqHost

	if hostID != "" && hostID != remotehub.LocalProfileID {
		_, isRemote := hc.(RemoteConn)
		if hc == nil || !isRemote {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "remote host is disconnected"})
			return
		}
		expectedHostID := hostID
		expectedHostGen := hostGen
		targetPort := in.Port
		dialContext = func(dctx context.Context, _, _ string) (net.Conn, error) {
			s.hubMu.RLock()
			curID := s.activeHostID
			curGen := s.hostGen
			curHC := s.hub
			s.hubMu.RUnlock()
			if curID != expectedHostID || curGen != expectedHostGen {
				return nil, errors.New("active host changed")
			}
			rcNow, ok := curHC.(RemoteConn)
			if !ok || rcNow == nil {
				return nil, errors.New("remote host is disconnected")
			}
			return rcNow.DialLoopback(dctx, reqHost, targetPort)
		}
	} else {
		probedHost, _ := preview.ProbeLoopback(r.Context(), reqHost, in.Port)
		if probedHost != "" {
			dialHost = probedHost
		} else {
			dialHost = "127.0.0.1"
		}
		targetPort := in.Port
		netDialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		dialContext = func(dctx context.Context, _, _ string) (net.Conn, error) {
			nc, derr := netDialer.DialContext(dctx, "tcp", net.JoinHostPort(dialHost, strconv.Itoa(targetPort)))
			if derr != nil && reqHost == "localhost" {
				alt := "::1"
				if dialHost == "::1" {
					alt = "127.0.0.1"
				}
				if nc2, err2 := netDialer.DialContext(dctx, "tcp", net.JoinHostPort(alt, strconv.Itoa(targetPort))); err2 == nil {
					return nc2, nil
				}
			}
			return nc, derr
		}
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed binding isolated loopback preview proxy"})
		return
	}
	_, portStr, splitErr := net.SplitHostPort(ln.Addr().String())
	localPort, convErr := strconv.Atoi(portStr)
	if splitErr != nil || convErr != nil || localPort < 1 {
		_ = ln.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed reading loopback proxy port"})
		return
	}

	tunnelID, err := randomHexToken(8)
	if err != nil {
		_ = ln.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	bridgeToken, err := randomHexToken(16)
	if err != nil {
		_ = ln.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	tunCtx, tunCancel := context.WithCancel(s.ctx)
	proxyOrigin := fmt.Sprintf("http://127.0.0.1:%d", localPort)
	targetAddr := net.JoinHostPort(dialHost, strconv.Itoa(in.Port))
	upstreamHostHeader := net.JoinHostPort("localhost", strconv.Itoa(in.Port))
	targetOriginForUpstream := "http://" + upstreamHostHeader

	var tunPtrMu sync.Mutex
	var tunPtr *previewTunnel

	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			if tunCtx.Err() != nil {
				return nil, tunCtx.Err()
			}
			ctxDial, cancelDial := context.WithTimeout(dctx, 15*time.Second)
			defer cancelDial()
			stopCancel := context.AfterFunc(tunCtx, cancelDial)
			defer stopCancel()
			nc, derr := dialContext(ctxDial, network, addr)
			if derr != nil {
				return nil, derr
			}
			tunPtrMu.Lock()
			tRef := tunPtr
			tunPtrMu.Unlock()
			if tRef == nil {
				_ = nc.Close()
				return nil, context.Canceled
			}
			return tRef.trackConn(nc)
		},
		ForceAttemptHTTP2:   false,
		MaxIdleConns:        32,
		IdleConnTimeout:     60 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	scriptTag, scriptHashToken := buildPreviewBridgeScriptTag(bridgeToken, s.allowedParentOriginsList())

	rp := &httputil.ReverseProxy{
		Transport: tr,
		Director: func(req *http.Request) {
			req.URL.Scheme = "http"
			req.URL.Host = targetAddr
			req.Host = upstreamHostHeader
			if reqOrigin := strings.TrimSpace(req.Header.Get("Origin")); reqOrigin != "" && strings.EqualFold(reqOrigin, proxyOrigin) {
				req.Header.Set("Origin", targetOriginForUpstream)
			}
			if strings.Contains(strings.ToLower(req.Header.Get("Accept")), "text/html") {
				req.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			if loc := resp.Header.Get("Location"); loc != "" {
				resp.Header.Set("Location", rewriteLoopbackRedirectLocation(loc, in.Port, localPort))
			}
			if resp.StatusCode == http.StatusSwitchingProtocols || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
				return nil
			}
			isHead := resp.Request != nil && resp.Request.Method == http.MethodHead
			ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
			if !strings.HasPrefix(ct, "text/html") {
				return nil
			}
			resp.Header.Del("X-Frame-Options")
			hashTok := scriptHashToken
			if isHead {
				hashTok = ""
			}
			for _, hdrName := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
				vals := resp.Header.Values(hdrName)
				if len(vals) == 0 {
					continue
				}
				patchedVals := rewriteCSPHeaderValues(vals, hashTok)
				resp.Header.Del(hdrName)
				for _, v := range patchedVals {
					resp.Header.Add(hdrName, v)
				}
			}
			if isHead {
				return nil
			}

			enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
			if enc != "" && enc != "identity" && enc != "gzip" {
				return nil
			}
			rawRead, rErr := io.ReadAll(io.LimitReader(resp.Body, maxPreviewHTMLBytes+1))
			if rErr != nil {
				resp.Body = &compositeReadCloser{Reader: io.MultiReader(bytes.NewReader(rawRead), resp.Body), closer: resp.Body}
				return nil
			}
			if int64(len(rawRead)) > maxPreviewHTMLBytes {
				resp.Body = &compositeReadCloser{Reader: io.MultiReader(bytes.NewReader(rawRead), resp.Body), closer: resp.Body}
				return nil
			}
			_ = resp.Body.Close()

			htmlBody := rawRead
			decompressed := false
			if enc == "gzip" {
				gr, gErr := gzip.NewReader(bytes.NewReader(rawRead))
				if gErr != nil {
					resp.Body = io.NopCloser(bytes.NewReader(rawRead))
					return nil
				}
				unpacked, uErr := io.ReadAll(io.LimitReader(gr, maxPreviewHTMLBytes+1))
				_ = gr.Close()
				if uErr != nil || int64(len(unpacked)) > maxPreviewHTMLBytes {
					resp.Body = io.NopCloser(bytes.NewReader(rawRead))
					return nil
				}
				htmlBody = unpacked
				decompressed = true
			}

			patched := injectPreviewScriptHTML(htmlBody, scriptTag)
			resp.Body = io.NopCloser(bytes.NewReader(patched))
			resp.ContentLength = int64(len(patched))
			resp.Header.Set("Content-Length", strconv.Itoa(len(patched)))
			resp.Header.Del("Transfer-Encoding")
			resp.Header.Del("Content-MD5")
			if decompressed {
				resp.Header.Del("Content-Encoding")
			}
			return nil
		},
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, _ error) {
			if tunCtx.Err() != nil {
				return
			}
			http.Error(rw, fmt.Sprintf("Preview target localhost:%d is unreachable on the host", in.Port), http.StatusBadGateway)
		},
	}

	isUpgradeRequest := func(req *http.Request) bool {
		if strings.TrimSpace(req.Header.Get("Upgrade")) != "" {
			return true
		}
		for _, val := range req.Header.Values("Connection") {
			for _, tok := range strings.Split(val, ",") {
				if strings.EqualFold(strings.TrimSpace(tok), "upgrade") {
					return true
				}
			}
		}
		return false
	}

	tunHandler := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if !isLoopbackHostHeader(req.Host) {
			http.Error(rw, "forbidden host", http.StatusForbidden)
			return
		}
		reqOrigin := strings.TrimSpace(req.Header.Get("Origin"))
		if isUpgradeRequest(req) {
			if reqOrigin != "" && !strings.EqualFold(reqOrigin, proxyOrigin) {
				http.Error(rw, "forbidden websocket origin", http.StatusForbidden)
				return
			}
		} else if reqOrigin != "" &&
			req.Method != http.MethodGet &&
			req.Method != http.MethodHead &&
			req.Method != http.MethodOptions &&
			!strings.EqualFold(reqOrigin, proxyOrigin) {
			http.Error(rw, "forbidden origin", http.StatusForbidden)
			return
		}
		rp.ServeHTTP(rw, req)
	})

	tun := &previewTunnel{
		id:          "tun_" + tunnelID,
		hostID:      hostID,
		hostGen:     hostGen,
		targetHost:  reqHost,
		targetPort:  in.Port,
		dialHost:    dialHost,
		localPort:   localPort,
		bridgeToken: bridgeToken,
		listener:    ln,
		tr:          tr,
		ctx:         tunCtx,
		cancel:      tunCancel,
		httpSrv: &http.Server{
			Handler:           tunHandler,
			ReadHeaderTimeout: 10 * time.Second,
		},
	}
	tunPtrMu.Lock()
	tunPtr = tun
	tunPtrMu.Unlock()

	s.previewMu.Lock()
	if s.ctx.Err() != nil {
		s.previewMu.Unlock()
		tun.close()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "server shutting down"})
		return
	}
	old := s.activePreview
	s.activePreview = tun
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := tun.httpSrv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) && s.ctx.Err() == nil {
			s.previewMu.Lock()
			if s.activePreview == tun {
				s.activePreview = nil
			}
			s.previewMu.Unlock()
		}
	}()
	s.previewMu.Unlock()

	if old != nil {
		old.close()
	}

	if s.currentHostGen() != hostGen {
		s.previewMu.Lock()
		if s.activePreview == tun {
			s.activePreview = nil
		}
		s.previewMu.Unlock()
		tun.close()
		writeJSON(w, http.StatusConflict, map[string]string{"error": "active host changed while opening preview"})
		return
	}

	writeJSON(w, http.StatusOK, tun.snapshotMap(cleanPath))
}

func (s *Server) handleClosePreview(w http.ResponseWriter, _ *http.Request) {
	s.closeActivePreview()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handlePreviewStatus(w http.ResponseWriter, _ *http.Request) {
	s.previewMu.Lock()
	tun := s.activePreview
	s.previewMu.Unlock()
	if tun == nil {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	writeJSON(w, http.StatusOK, tun.snapshotMap("/"))
}
