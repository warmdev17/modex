package webui

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/netip"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxReferenceURLBytes    = 2048
	maxReferenceRedirects   = 5
	referenceProbeTimeout   = 10 * time.Second
	referenceRequestTimeout = 20 * time.Second
)

var (
	refSchemePrefixRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)
	metaSetCookieRe   = regexp.MustCompile(`(?i)<meta\b[^>]*\bhttp-equiv\s*=\s*["']?set-cookie["']?[^>]*>`)

	blockedRefPrefixes = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"),   // CGNAT
		netip.MustParsePrefix("192.0.0.0/24"),    // IETF protocol assignments
		netip.MustParsePrefix("192.0.2.0/24"),    // TEST-NET-1
		netip.MustParsePrefix("198.51.100.0/24"), // TEST-NET-2
		netip.MustParsePrefix("203.0.113.0/24"),  // TEST-NET-3
		netip.MustParsePrefix("198.18.0.0/15"),   // Benchmark testing
		netip.MustParsePrefix("240.0.0.0/4"),     // Reserved
		netip.MustParsePrefix("64:ff9b::/96"),    // NAT64 well-known
		netip.MustParsePrefix("64:ff9b:1::/48"),  // NAT64 local-use
		netip.MustParsePrefix("2001:db8::/32"),   // IPv6 documentation
		netip.MustParsePrefix("2001::/32"),       // Teredo
		netip.MustParsePrefix("100::/64"),        // Discard-only
	}
)

type trackedRefConn struct {
	net.Conn
	session   *referencePreviewSession
	closeOnce sync.Once
}

func (c *trackedRefConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		c.session.untrackConn(c)
		err = c.Conn.Close()
	})
	return err
}

type referencePreviewSession struct {
	id           string
	targetURL    string
	targetOrigin string
	targetHost   string
	localPort    int
	bridgeToken  string
	listener     net.Listener
	httpSrv      *http.Server
	tr           *http.Transport
	ctx          context.Context
	cancel       context.CancelFunc
	connMu       sync.Mutex
	conns        map[*trackedRefConn]struct{}
	connsClosed  bool
	closeOnce    sync.Once
}

func (r *referencePreviewSession) trackConn(nc net.Conn) (net.Conn, error) {
	tc := &trackedRefConn{Conn: nc, session: r}
	r.connMu.Lock()
	if r.connsClosed {
		r.connMu.Unlock()
		_ = nc.Close()
		return nil, context.Canceled
	}
	if r.conns == nil {
		r.conns = make(map[*trackedRefConn]struct{})
	}
	r.conns[tc] = struct{}{}
	r.connMu.Unlock()
	return tc, nil
}

func (r *referencePreviewSession) untrackConn(tc *trackedRefConn) {
	r.connMu.Lock()
	delete(r.conns, tc)
	r.connMu.Unlock()
}

func (r *referencePreviewSession) closeAllConns() {
	r.connMu.Lock()
	r.connsClosed = true
	pending := make([]*trackedRefConn, 0, len(r.conns))
	for c := range r.conns {
		pending = append(pending, c)
	}
	r.conns = nil
	r.connMu.Unlock()
	for _, c := range pending {
		_ = c.Close()
	}
}

func (r *referencePreviewSession) close() {
	if r == nil {
		return
	}
	r.closeOnce.Do(func() {
		r.closeAllConns()
		if r.cancel != nil {
			r.cancel()
		}
		if r.tr != nil {
			r.tr.CloseIdleConnections()
		}
		if r.httpSrv != nil {
			_ = r.httpSrv.Close()
		}
		if r.listener != nil {
			_ = r.listener.Close()
		}
	})
}

func (r *referencePreviewSession) snapshotMap(routePath string) map[string]any {
	cleanPath := sanitizePreviewRoutePath(routePath)
	origin := fmt.Sprintf("http://127.0.0.1:%d", r.localPort)
	return map[string]any{
		"active":        true,
		"session_id":    r.id,
		"target_url":    r.targetURL,
		"target_origin": r.targetOrigin,
		"local_port":    r.localPort,
		"origin":        origin,
		"url":           origin + cleanPath,
		"bridge_token":  r.bridgeToken,
	}
}

func isPublicReferenceAddr(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	if !addr.IsGlobalUnicast() ||
		addr.IsLoopback() ||
		addr.IsPrivate() ||
		addr.IsLinkLocalUnicast() ||
		addr.IsLinkLocalMulticast() ||
		addr.IsMulticast() ||
		addr.IsUnspecified() {
		return false
	}
	for _, p := range blockedRefPrefixes {
		if p.Contains(addr) {
			return false
		}
	}
	return true
}

func isBlockedReferenceHostname(host string) bool {
	if host == "" {
		return true
	}
	if host == "localhost" ||
		strings.HasSuffix(host, ".localhost") ||
		strings.HasSuffix(host, ".local") ||
		strings.HasSuffix(host, ".internal") ||
		strings.HasSuffix(host, ".home.arpa") ||
		strings.HasSuffix(host, ".lan") ||
		strings.HasSuffix(host, ".localdomain") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return !isPublicReferenceAddr(addr)
	}
	if !strings.Contains(host, ".") {
		return true
	}
	return false
}

func normalizeReferenceURL(raw string, allowTestTargets bool) (*url.URL, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, errors.New("reference URL is required")
	}
	if len(trimmed) > maxReferenceURLBytes {
		return nil, errors.New("reference URL is too long")
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] <= 0x20 || trimmed[i] == 0x7f {
			return nil, errors.New("reference URL contains invalid whitespace or control characters")
		}
	}
	candidate := trimmed
	if !strings.Contains(trimmed, "://") {
		if strings.HasPrefix(trimmed, "//") || refSchemePrefixRe.MatchString(trimmed) {
			return nil, errors.New("only public https:// reference URLs are allowed")
		}
		candidate = "https://" + trimmed
	}
	u, err := url.Parse(candidate)
	if err != nil {
		return nil, errors.New("invalid reference URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return nil, errors.New("only public https:// reference URLs are allowed")
	}
	u.Scheme = "https"
	if u.User != nil {
		return nil, errors.New("reference URL must not include credentials")
	}
	host := strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(u.Hostname()), "[]"), "."))
	if host == "" {
		return nil, errors.New("reference URL host is required")
	}
	port := u.Port()
	if allowTestTargets && host == "127.0.0.1" {
		if port != "" {
			pNum, convErr := strconv.Atoi(port)
			if convErr != nil || pNum < 1 || pNum > 65535 {
				return nil, errors.New("invalid reference URL port")
			}
		}
	} else {
		if port != "" && port != "443" {
			return nil, errors.New("only standard HTTPS port 443 is allowed for reference URLs")
		}
		if isBlockedReferenceHostname(host) {
			return nil, errors.New("reference URL must point to a public external website")
		}
		port = ""
	}
	if port != "" {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	if u.Path == "" {
		u.Path = "/"
	}
	u.Fragment = ""
	return u, nil
}

func dialVerifiedReference(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, errors.New("invalid reference target address")
	}
	cleanHost := strings.ToLower(strings.TrimSuffix(strings.Trim(strings.TrimSpace(host), "[]"), "."))
	if cleanHost == "" {
		return nil, errors.New("empty reference host")
	}
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	if addrIP, parseErr := netip.ParseAddr(cleanHost); parseErr == nil {
		if !isPublicReferenceAddr(addrIP) {
			return nil, errors.New("blocked non-public reference IP address")
		}
		return dialer.DialContext(ctx, network, net.JoinHostPort(addrIP.Unmap().String(), port))
	}
	if isBlockedReferenceHostname(cleanHost) {
		return nil, errors.New("blocked internal reference hostname")
	}
	ips, err := net.DefaultResolver.LookupIPAddr(ctx, cleanHost)
	if err != nil {
		return nil, fmt.Errorf("failed resolving reference host: %w", err)
	}
	if len(ips) == 0 {
		return nil, errors.New("reference host resolved to no addresses")
	}
	verified := make([]netip.Addr, 0, len(ips))
	for _, ipAddr := range ips {
		parsed, ok := netip.AddrFromSlice(ipAddr.IP)
		if !ok || !isPublicReferenceAddr(parsed) {
			return nil, errors.New("reference host resolved to a blocked private or local address")
		}
		verified = append(verified, parsed.Unmap())
	}
	return dialer.DialContext(ctx, network, net.JoinHostPort(verified[0].String(), port))
}

func rewriteReferenceCSP(raw, scriptHashToken string) string {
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
		if name == "frame-ancestors" || name == "upgrade-insecure-requests" || name == "block-all-mixed-content" {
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

	// Prevent untrusted reference pages from submitting forms or embedding nested frames.
	filtered := make([]string, 0, len(directives)+2)
	for _, d := range directives {
		fields := strings.Fields(d)
		if len(fields) == 0 {
			continue
		}
		name := strings.ToLower(fields[0])
		if name == "form-action" || name == "frame-src" {
			continue
		}
		filtered = append(filtered, d)
	}
	filtered = append(filtered, "form-action 'none'", "frame-src 'none'")

	return strings.Join(filtered, "; ")
}

func rewriteReferenceCSPHeaderValues(values []string, scriptHashToken string) []string {
	out := make([]string, 0, len(values))
	for _, rawVal := range values {
		subPolicies := strings.Split(rawVal, ",")
		rewrittenSubs := make([]string, 0, len(subPolicies))
		for _, sub := range subPolicies {
			if cleaned := rewriteReferenceCSP(sub, scriptHashToken); cleaned != "" {
				rewrittenSubs = append(rewrittenSubs, cleaned)
			}
		}
		if len(rewrittenSubs) > 0 {
			out = append(out, strings.Join(rewrittenSubs, ", "))
		}
	}
	return out
}

func buildReferenceBridgeScriptTag(bridgeToken string, parentOrigins []string, targetOrigin string) (string, string) {
	sorted := append([]string(nil), parentOrigins...)
	sort.Strings(sorted)
	tokenJS := marshalScriptSafeJSON(bridgeToken)
	originsJS := marshalScriptSafeJSON(sorted)
	originJS := marshalScriptSafeJSON(targetOrigin)
	scriptTemplate := `(function(){
  var __cs = document.currentScript;
  if (__cs && __cs.parentNode) __cs.parentNode.removeChild(__cs);
  if (window.__modexRefPreviewInstalled) return;
  window.__modexRefPreviewInstalled = true;
  var BRIDGE_TOKEN = __BRIDGE_TOKEN__;
  var ALLOWED_ORIGINS = __ALLOWED_ORIGINS__;
  var TARGET_ORIGIN = __TARGET_ORIGIN__;
  var ALLOWED_SET = {};
  for (var i = 0; i < ALLOWED_ORIGINS.length; i++) ALLOWED_SET[ALLOWED_ORIGINS[i]] = true;
  var MAX_STR = 240;

  function cleanStr(s, maxLen) {
    return String(s || '').replace(/[\r\n\t\x00-\x1f\x7f]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, maxLen || MAX_STR);
  }

  function postToParent(type, extra) {
    if (!window.parent || window.parent === window) return;
    var payload = { __modexPreview: true, mode: 'reference', token: BRIDGE_TOKEN, type: type };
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

  function currentRelPath() {
    return (window.location.pathname || '/') + (window.location.search || '') + (window.location.hash || '');
  }

  function emitRoute() {
    try {
      var p = String(currentRelPath()).slice(0, 384);
      postToParent('route', { path: p, url: TARGET_ORIGIN + p });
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

  function normalizeColor(raw) {
    var s = String(raw || '').trim();
    if (!s || s === 'transparent') return '';
    var m = s.match(/^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)(?:\s*,\s*([0-9.]+))?\s*\)$/i);
    if (!m) return cleanStr(s, 40);
    var a = m[4] === undefined ? 1 : parseFloat(m[4]);
    if (isNaN(a) || a <= 0) return '';
    var r = Math.max(0, Math.min(255, parseInt(m[1], 10) || 0));
    var g = Math.max(0, Math.min(255, parseInt(m[2], 10) || 0));
    var b = Math.max(0, Math.min(255, parseInt(m[3], 10) || 0));
    function hex2(n) { return (n < 16 ? '0' : '') + n.toString(16).toUpperCase(); }
    if (a < 1) return s;
    return '#' + hex2(r) + hex2(g) + hex2(b);
  }

  function firstTwoFonts(raw) {
    var parts = String(raw || '').split(',');
    var out = [];
    for (var i = 0; i < parts.length && out.length < 2; i++) {
      var f = parts[i].trim().replace(/^["']|["']$/g, '');
      if (f) out.push(f);
    }
    return cleanStr(out.join(', '), 60);
  }

  function nonZero(val) {
    var s = cleanStr(val, 48);
    if (!s || s === '0px' || s === '0' || s === 'none' || s === 'normal') return '';
    return s;
  }

  function extractReferenceElementInfo(el) {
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

    var cs = window.getComputedStyle(el);
    var bgImg = '';
    if (cs && cs.backgroundImage && cs.backgroundImage.indexOf('gradient(') >= 0) {
      bgImg = cleanStr(cs.backgroundImage, 120);
    }
    var border = '';
    if (cs && cs.borderTopWidth && cs.borderTopWidth !== '0px' && cs.borderTopStyle && cs.borderTopStyle !== 'none') {
      border = cleanStr(cs.borderTopWidth + ' ' + cs.borderTopStyle + ' ' + normalizeColor(cs.borderTopColor), 64);
    }
    var styles = {
      widthPx: Math.round(rect.width),
      heightPx: Math.round(rect.height),
      color: cs ? normalizeColor(cs.color) : '',
      backgroundColor: cs ? normalizeColor(cs.backgroundColor) : '',
      backgroundImage: bgImg,
      fontFamily: cs ? firstTwoFonts(cs.fontFamily) : '',
      fontSize: cs ? cleanStr(cs.fontSize, 24) : '',
      fontWeight: cs ? cleanStr(cs.fontWeight, 16) : '',
      lineHeight: cs ? nonZero(cs.lineHeight) : '',
      letterSpacing: cs ? nonZero(cs.letterSpacing) : '',
      borderRadius: cs ? nonZero(cs.borderRadius) : '',
      border: border,
      padding: cs ? nonZero(cs.padding) : '',
      boxShadow: cs ? nonZero(cleanStr(cs.boxShadow, 120)) : '',
      display: cs ? cleanStr(cs.display, 24) : '',
      gap: cs ? nonZero(cs.gap) : ''
    };

    var bx = Math.max(0, Math.min(0.99, rect.left / vw));
    var by = Math.max(0, Math.min(0.99, rect.top / vh));
    var br = Math.max(bx + 0.01, Math.min(1, rect.right / vw));
    var bb = Math.max(by + 0.01, Math.min(1, rect.bottom / vh));
    var snippet = cleanStr(el.innerText || (el.getAttribute && (el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('alt'))) || '', 80);
    return {
      tag: cleanStr((el.tagName || '').toLowerCase(), 24),
      selector: cleanStr(buildSelector(el), 180),
      component: '',
      source: '',
      textSnippet: snippet,
      isReference: true,
      styles: styles,
      bounds: { x: bx, y: by, w: Math.max(0.01, br - bx), h: Math.max(0.01, bb - by) }
    };
  }

  document.addEventListener('pointermove', function(ev) {
    if (!inspectEnabled) return;
    ensureHighlightOverlay();
    var target = document.elementFromPoint(ev.clientX, ev.clientY);
    var info = extractReferenceElementInfo(target);
    if (!info || !target) { hideHighlight(); return; }
    var rect = target.getBoundingClientRect();
    hlBox.style.display = 'block';
    hlBox.style.left = rect.left + 'px';
    hlBox.style.top = rect.top + 'px';
    hlBox.style.width = rect.width + 'px';
    hlBox.style.height = rect.height + 'px';
    hlLabel.style.display = 'block';
    hlLabel.textContent = '<' + info.tag + '> · ' + info.styles.widthPx + 'x' + info.styles.heightPx;
    hlLabel.style.left = Math.max(4, Math.min(window.innerWidth - 220, rect.left)) + 'px';
    hlLabel.style.top = Math.max(4, rect.top > 26 ? rect.top - 24 : rect.bottom + 4) + 'px';
  }, true);

  document.addEventListener('click', function(ev) {
    if (inspectEnabled) {
      ev.preventDefault();
      ev.stopPropagation();
      var target = document.elementFromPoint(ev.clientX, ev.clientY);
      var info = extractReferenceElementInfo(target);
      hideHighlight();
      inspectEnabled = false;
      document.documentElement.style.cursor = '';
      if (info) postToParent('element_picked', { element: info });
      return;
    }
    var a = ev.target && ev.target.closest ? ev.target.closest('a[href]') : null;
    if (!a) return;
    var href = a.getAttribute('href') || '';
    if (!href || href.charAt(0) === '#' || href.indexOf('javascript:') === 0 || href.indexOf('mailto:') === 0) return;
    try {
      var parsed = new URL(href, TARGET_ORIGIN + currentRelPath());
      if (parsed.protocol === 'https:') {
        if (parsed.origin === TARGET_ORIGIN) {
          ev.preventDefault();
          var rel = (parsed.pathname || '/') + (parsed.search || '') + (parsed.hash || '');
          window.location.assign(rel);
        } else {
          ev.preventDefault();
          ev.stopPropagation();
          postToParent('open_reference_url', { url: parsed.toString() });
        }
      }
    } catch (_) {}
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

  function traceRoundRect(ctx, x, y, w, h, r) {
    var rad = Math.max(0, Math.min(r, w / 2, h / 2));
    ctx.beginPath();
    ctx.moveTo(x + rad, y);
    ctx.lineTo(x + w - rad, y);
    ctx.quadraticCurveTo(x + w, y, x + w, y + rad);
    ctx.lineTo(x + w, y + h - rad);
    ctx.quadraticCurveTo(x + w, y + h, x + w - rad, y + h);
    ctx.lineTo(x + rad, y + h);
    ctx.quadraticCurveTo(x, y + h, x, y + h - rad);
    ctx.lineTo(x, y + rad);
    ctx.quadraticCurveTo(x, y, x + rad, y);
    ctx.closePath();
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
      var rad = (parseFloat(st.borderTopLeftRadius || '0') || 0) * Math.min(sx, sy);
      if (st.backgroundColor && st.backgroundColor !== 'rgba(0, 0, 0, 0)' && st.backgroundColor !== 'transparent') {
        ctx.fillStyle = st.backgroundColor;
        traceRoundRect(ctx, rx, ry, rw, rh, rad);
        ctx.fill();
        drawn++;
      }
      var bw = parseFloat(st.borderTopWidth || '0') || 0;
      if (bw > 0 && st.borderTopColor && st.borderTopColor !== 'rgba(0, 0, 0, 0)') {
        ctx.strokeStyle = st.borderTopColor;
        ctx.lineWidth = Math.max(1, bw * sx);
        traceRoundRect(ctx, rx, ry, rw, rh, rad);
        ctx.stroke();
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
    } else if (ev.data.cmd === 'go_back') {
      window.history.back();
    } else if (ev.data.cmd === 'go_forward') {
      window.history.forward();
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
		"__TARGET_ORIGIN__", originJS,
	).Replace(scriptTemplate)

	sum := sha256.Sum256([]byte(scriptBody))
	scriptHashToken := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"

	return `<script data-modex-preview="1">` + scriptBody + `</script>`, scriptHashToken
}

func (s *Server) closeActiveReferencePreview() {
	s.previewMu.Lock()
	old := s.activeRefPreview
	s.activeRefPreview = nil
	s.previewMu.Unlock()
	if old != nil {
		old.close()
	}
}

func (s *Server) referenceDialContext(dctx context.Context, network, addr string) (net.Conn, error) {
	if s.refTestDialer != nil {
		return s.refTestDialer(dctx, network, addr)
	}
	return dialVerifiedReference(dctx, network, addr)
}

func (s *Server) referenceTLSConfig(host string) *tls.Config {
	if s.refTestTLSConfig != nil {
		return s.refTestTLSConfig(host)
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
	}
}

func (s *Server) probeCanonicalReferenceURL(ctx context.Context, start *url.URL) (*url.URL, error) {
	probeCtx, cancel := context.WithTimeout(ctx, referenceProbeTimeout)
	defer cancel()

	var testBlockErr error
	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			return s.referenceDialContext(dctx, network, addr)
		},
		TLSClientConfig:     s.referenceTLSConfig(start.Hostname()),
		ForceAttemptHTTP2:   true,
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: 8 * time.Second,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		Timeout:   referenceProbeTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxReferenceRedirects {
				return errors.New("too many reference redirects")
			}
			norm, err := normalizeReferenceURL(req.URL.String(), s.refAllowTestTargets)
			if err != nil {
				testBlockErr = err
				return err
			}
			req.URL = norm
			return nil
		},
	}

	doProbe := func(method string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(probeCtx, method, start.String(), nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 ModexReferencePreview/1.0")
		req.Header.Set("Accept", "text/html,application/xhtml+xml,*/*;q=0.8")
		return client.Do(req)
	}

	resp, err := doProbe(http.MethodHead)
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusMethodNotAllowed ||
			resp.StatusCode == http.StatusForbidden ||
			resp.StatusCode == http.StatusNotImplemented {
			resp, err = doProbe(http.MethodGet)
			if err == nil {
				_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
				_ = resp.Body.Close()
			}
		}
	}
	if err != nil {
		if testBlockErr != nil {
			return nil, testBlockErr
		}
		return nil, err
	}
	finalURL := start
	if resp.Request != nil && resp.Request.URL != nil {
		norm, normErr := normalizeReferenceURL(resp.Request.URL.String(), s.refAllowTestTargets)
		if normErr != nil {
			return nil, normErr
		}
		finalURL = norm
	}
	return finalURL, nil
}

func (s *Server) handleOpenReferencePreview(w http.ResponseWriter, r *http.Request) {
	var in struct {
		URL string `json:"url"`
	}
	if err := decodeBoundedJSON(r, &in); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid reference preview JSON payload"})
		return
	}
	parsed, err := normalizeReferenceURL(in.URL, s.refAllowTestTargets)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	canonical, probeErr := s.probeCanonicalReferenceURL(r.Context(), parsed)
	if probeErr != nil {
		msg := probeErr.Error()
		if strings.Contains(msg, "blocked") ||
			strings.Contains(msg, "public") ||
			strings.Contains(msg, "https://") ||
			strings.Contains(msg, "redirect") ||
			strings.Contains(msg, "credentials") ||
			strings.Contains(msg, "port") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": msg})
			return
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "could not reach reference website: " + msg})
		return
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed binding reference preview proxy"})
		return
	}
	_, portStr, splitErr := net.SplitHostPort(ln.Addr().String())
	localPort, convErr := strconv.Atoi(portStr)
	if splitErr != nil || convErr != nil || localPort < 1 {
		_ = ln.Close()
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed reading reference proxy port"})
		return
	}

	sessionID, err := randomHexToken(8)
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

	refCtx, refCancel := context.WithCancel(s.ctx)
	targetHost := canonical.Host
	targetHostname := canonical.Hostname()
	targetOrigin := "https://" + targetHost
	cleanPath := canonical.RequestURI()
	if cleanPath == "" {
		cleanPath = "/"
	}

	var sesPtrMu sync.Mutex
	var sesPtr *referencePreviewSession

	tr := &http.Transport{
		DialContext: func(dctx context.Context, network, addr string) (net.Conn, error) {
			if refCtx.Err() != nil {
				return nil, refCtx.Err()
			}
			ctxDial, cancelDial := context.WithTimeout(dctx, referenceRequestTimeout)
			defer cancelDial()
			stopCancel := context.AfterFunc(refCtx, cancelDial)
			defer stopCancel()
			nc, derr := s.referenceDialContext(ctxDial, network, addr)
			if derr != nil {
				return nil, derr
			}
			sesPtrMu.Lock()
			sRef := sesPtr
			sesPtrMu.Unlock()
			if sRef == nil {
				_ = nc.Close()
				return nil, context.Canceled
			}
			return sRef.trackConn(nc)
		},
		TLSClientConfig:     s.referenceTLSConfig(targetHostname),
		ForceAttemptHTTP2:   false,
		MaxIdleConns:        24,
		IdleConnTimeout:     45 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
	}

	scriptTag, scriptHashToken := buildReferenceBridgeScriptTag(bridgeToken, s.allowedParentOriginsList(), targetOrigin)

	rp := &httputil.ReverseProxy{
		Transport: tr,
		Director: func(req *http.Request) {
			req.URL.Scheme = "https"
			req.URL.Host = targetHost
			req.Host = targetHost
			for _, hdr := range []string{
				"Cookie",
				"Authorization",
				"Proxy-Authorization",
				"Origin",
				"Referer",
				"X-Forwarded-For",
				"X-Forwarded-Host",
				"X-Forwarded-Proto",
				"Forwarded",
			} {
				req.Header.Del(hdr)
			}
			if strings.Contains(strings.ToLower(req.Header.Get("Accept")), "text/html") {
				req.Header.Set("Accept-Encoding", "identity")
			}
		},
		ModifyResponse: func(resp *http.Response) error {
			for _, hdr := range []string{
				"Set-Cookie",
				"Set-Cookie2",
				"X-Frame-Options",
				"Strict-Transport-Security",
				"Cross-Origin-Opener-Policy",
				"Cross-Origin-Embedder-Policy",
				"Cross-Origin-Resource-Policy",
			} {
				resp.Header.Del(hdr)
			}
			resp.Header.Set("Referrer-Policy", "no-referrer")

			if loc := strings.TrimSpace(resp.Header.Get("Location")); loc != "" && resp.StatusCode >= 300 && resp.StatusCode < 400 {
				base := resp.Request.URL
				if base == nil {
					base = canonical
				}
				resolved, rErr := base.Parse(loc)
				if rErr != nil {
					resp.Header.Del("Location")
					resp.StatusCode = http.StatusForbidden
					resp.Status = "403 Forbidden"
					_ = resp.Body.Close()
					resp.Body = io.NopCloser(strings.NewReader("blocked invalid redirect"))
					resp.ContentLength = int64(len("blocked invalid redirect"))
					resp.Header.Set("Content-Length", strconv.Itoa(len("blocked invalid redirect")))
					return nil
				}
				if strings.EqualFold(resolved.Scheme, "https") && strings.EqualFold(resolved.Host, targetHost) {
					rel := resolved.RequestURI()
					if rel == "" {
						rel = "/"
					}
					resp.Header.Set("Location", fmt.Sprintf("http://127.0.0.1:%d%s", localPort, sanitizePreviewRoutePath(rel)))
				} else if _, nErr := normalizeReferenceURL(resolved.String(), s.refAllowTestTargets); nErr != nil {
					resp.Header.Del("Location")
					resp.StatusCode = http.StatusForbidden
					resp.Status = "403 Forbidden"
					_ = resp.Body.Close()
					resp.Body = io.NopCloser(strings.NewReader("blocked unsafe redirect"))
					resp.ContentLength = int64(len("blocked unsafe redirect"))
					resp.Header.Set("Content-Length", strconv.Itoa(len("blocked unsafe redirect")))
					return nil
				} else {
					resp.Header.Set("Location", resolved.String())
				}
			}

			if resp.StatusCode == http.StatusSwitchingProtocols || resp.StatusCode == http.StatusNoContent || resp.StatusCode == http.StatusNotModified {
				return nil
			}
			// Opaque sandbox="allow-scripts" iframes use null origin; allow read-only CORS
			// (cookies are stripped) so CSS/fonts/capture continue working cleanly.
			resp.Header.Set("Access-Control-Allow-Origin", "*")
			isHead := resp.Request != nil && resp.Request.Method == http.MethodHead
			ct := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Type")))
			if !strings.HasPrefix(ct, "text/html") {
				return nil
			}
			hashTok := scriptHashToken
			if isHead {
				hashTok = ""
			}
			hasCSP := false
			for _, hdrName := range []string{"Content-Security-Policy", "Content-Security-Policy-Report-Only"} {
				vals := resp.Header.Values(hdrName)
				if len(vals) == 0 {
					continue
				}
				if hdrName == "Content-Security-Policy" {
					hasCSP = true
				}
				patchedVals := rewriteReferenceCSPHeaderValues(vals, hashTok)
				resp.Header.Del(hdrName)
				for _, v := range patchedVals {
					resp.Header.Add(hdrName, v)
				}
			}
			if !hasCSP {
				resp.Header.Set("Content-Security-Policy", "form-action 'none'; frame-src 'none'")
			}
			if isHead {
				return nil
			}

			enc := strings.ToLower(strings.TrimSpace(resp.Header.Get("Content-Encoding")))
			if enc != "" && enc != "identity" && enc != "gzip" {
				return nil
			}
			rawRead, rErr := io.ReadAll(io.LimitReader(resp.Body, maxPreviewHTMLBytes+1))
			if rErr != nil || int64(len(rawRead)) > maxPreviewHTMLBytes {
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

			stripped := metaSetCookieRe.ReplaceAll(htmlBody, nil)
			patched := injectPreviewScriptHTML(stripped, scriptTag)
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
		ErrorHandler: func(rw http.ResponseWriter, _ *http.Request, _ error) {
			if refCtx.Err() != nil {
				return
			}
			http.Error(rw, fmt.Sprintf("Reference website %s is unreachable", targetOrigin), http.StatusBadGateway)
		},
	}

	isUpgrade := func(req *http.Request) bool {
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

	refHandler := http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		if !isLoopbackHostHeader(req.Host) {
			http.Error(rw, "forbidden host", http.StatusForbidden)
			return
		}
		if isUpgrade(req) {
			http.Error(rw, "websocket upgrade disabled in reference mode", http.StatusForbidden)
			return
		}
		if req.Method != http.MethodGet && req.Method != http.MethodHead {
			http.Error(rw, "reference mode is read-only", http.StatusMethodNotAllowed)
			return
		}
		rp.ServeHTTP(rw, req)
	})

	ses := &referencePreviewSession{
		id:           "ref_" + sessionID,
		targetURL:    canonical.String(),
		targetOrigin: targetOrigin,
		targetHost:   targetHost,
		localPort:    localPort,
		bridgeToken:  bridgeToken,
		listener:     ln,
		tr:           tr,
		ctx:          refCtx,
		cancel:       refCancel,
		httpSrv: &http.Server{
			Handler:           refHandler,
			ReadHeaderTimeout: 10 * time.Second,
		},
	}
	sesPtrMu.Lock()
	sesPtr = ses
	sesPtrMu.Unlock()

	s.previewMu.Lock()
	if s.ctx.Err() != nil {
		s.previewMu.Unlock()
		ses.close()
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "server shutting down"})
		return
	}
	old := s.activeRefPreview
	s.activeRefPreview = ses
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		err := ses.httpSrv.Serve(ln)
		if err != nil && !errors.Is(err, http.ErrServerClosed) && s.ctx.Err() == nil {
			s.previewMu.Lock()
			if s.activeRefPreview == ses {
				s.activeRefPreview = nil
			}
			s.previewMu.Unlock()
		}
	}()
	s.previewMu.Unlock()

	if old != nil {
		old.close()
	}

	writeJSON(w, http.StatusOK, ses.snapshotMap(cleanPath))
}

func (s *Server) handleCloseReferencePreview(w http.ResponseWriter, _ *http.Request) {
	s.closeActiveReferencePreview()
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleReferencePreviewStatus(w http.ResponseWriter, _ *http.Request) {
	s.previewMu.Lock()
	ses := s.activeRefPreview
	s.previewMu.Unlock()
	if ses == nil {
		writeJSON(w, http.StatusOK, map[string]any{"active": false})
		return
	}
	writeJSON(w, http.StatusOK, ses.snapshotMap("/"))
}
