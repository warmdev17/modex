'use strict';

importScripts('overlay.js');

const NATIVE_HOST_NAME = 'dev.modex.browser';
const DEBUGGER_PROTOCOL_VERSION = '1.3';
const DEFAULT_SETTINGS = {
  allowTabListing: true,
  autoAttachOnTarget: true,
  domainDenylist: [],
  domainAllowlist: [],
};

let nativePort = null;
let connected = false;
let lastError = '';
let reconnectTimer = null;
let reconnectDelayMs = 1000;
let snapshotTimer = null;
let settings = { ...DEFAULT_SETTINGS };
let detectedBrand = 'chrome';
let expectedExtensionVersion = '';
let hostDenylist = [];
let hostAllowlist = [];
const screencastTabs = new Set();
const lastScreencastSentAt = new Map();
const SCREENCAST_MIN_INTERVAL_MS = 100;

function normalizeDomainPatterns(list) {
  if (!Array.isArray(list)) return [];
  const seen = new Set();
  const out = [];
  for (const raw of list) {
    let s = String(raw || '').trim().toLowerCase();
    if (!s || s === '*' || s === '*.') continue;
    if (s.includes('://')) {
      try {
        s = new URL(s).hostname.toLowerCase();
      } catch {
        continue;
      }
    } else {
      s = s.split(/[/?#]/)[0];
      if (!s.includes(']')) s = s.split(':')[0];
    }
    s = s.replace(/^\.+|\.+$/g, '');
    let wildcard = false;
    if (s.startsWith('*.')) {
      wildcard = true;
      s = s.slice(2).replace(/^\.+|\.+$/g, '');
    }
    if (!s || !s.includes('.') || /[\s*@\\]/.test(s)) continue;
    const pat = wildcard ? `*.${s}` : s;
    if (!seen.has(pat)) {
      seen.add(pat);
      out.push(pat);
      if (out.length >= 100) break;
    }
  }
  return out;
}

function matchDomainPattern(host, pattern) {
  const h = String(host || '').trim().toLowerCase().replace(/^\.+|\.+$/g, '');
  const p = String(pattern || '').trim().toLowerCase().replace(/^\.+|\.+$/g, '');
  if (!h || !p) return false;
  if (p.startsWith('*.')) {
    const base = p.slice(2);
    return h === base || h.endsWith(`.${base}`);
  }
  return h === p;
}

function effectiveDenylist() {
  return normalizeDomainPatterns([...hostDenylist, ...(settings.domainDenylist || [])]);
}

function effectiveAllowlist() {
  const local = normalizeDomainPatterns(settings.domainAllowlist || []);
  return local.length > 0 ? local : normalizeDomainPatterns(hostAllowlist);
}

function extractHost(rawUrl) {
  try {
    const u = new URL(String(rawUrl || ''));
    if (u.protocol !== 'http:' && u.protocol !== 'https:') return '';
    return u.hostname.toLowerCase().replace(/^\.+|\.+$/g, '');
  } catch {
    return '';
  }
}

function isDomainAllowed(rawUrl) {
  const trimmed = String(rawUrl || '').trim();
  if (!trimmed || trimmed.toLowerCase() === 'about:blank') return true;
  const host = extractHost(trimmed);
  if (!host) return true;
  for (const pat of effectiveDenylist()) {
    if (matchDomainPattern(host, pat)) return false;
  }
  const allow = effectiveAllowlist();
  if (allow.length > 0) {
    return allow.some((pat) => matchDomainPattern(host, pat));
  }
  return true;
}

async function detectBrowserBrand() {
  try {
    if (navigator.brave && typeof navigator.brave.isBrave === 'function') {
      if (await navigator.brave.isBrave()) return 'brave';
    }
  } catch {
    // Ignore Brave probe errors.
  }
  try {
    const brands = navigator.userAgentData && Array.isArray(navigator.userAgentData.brands)
      ? navigator.userAgentData.brands.map((b) => String((b && b.brand) || '').toLowerCase())
      : [];
    if (brands.some((b) => b.includes('brave'))) return 'brave';
    if (brands.some((b) => b.includes('microsoft edge') || b.includes('edge'))) return 'edge';
    if (brands.some((b) => b.includes('vivaldi'))) return 'vivaldi';
    if (brands.some((b) => b.includes('opera'))) return 'opera';
    if (brands.some((b) => b.includes('google chrome'))) return 'chrome';
    if (brands.some((b) => b.includes('chromium'))) return 'chromium';
  } catch {
    // Ignore UA-CH errors.
  }
  const ua = typeof navigator !== 'undefined' ? String(navigator.userAgent || '') : '';
  if (/Edg\//i.test(ua)) return 'edge';
  if (/OPR\//i.test(ua)) return 'opera';
  if (/Vivaldi/i.test(ua)) return 'vivaldi';
  if (/Brave/i.test(ua)) return 'brave';
  if (/Chrome\//i.test(ua)) return 'chrome';
  return 'chrome';
}

const sharedTabIds = new Set();
const attachedTabIds = new Set();
const overlayTokens = new Map();
const overlayScriptIds = new Map();
const userStoppedUntil = new Map();
const openerByTabId = new Map();
const pendingNetwork = new Map();
const MAX_PENDING_NETWORK = 200;
const USER_STOP_COOLDOWN_MS = 15000;
const OVERLAY_HEARTBEAT_MS = 4000;
let overlayHeartbeatTimer = null;

const SENSITIVE_QUERY_KEYS = new Set([
  'token', 'access_token', 'id_token', 'refresh_token',
  'api_key', 'apikey', 'key', 'secret',
  'password', 'passwd', 'code', 'auth',
  'sig', 'signature', 'session', 'jwt',
]);

function isSensitiveQueryKey(k) {
  const low = String(k || '').trim().toLowerCase();
  if (SENSITIVE_QUERY_KEYS.has(low)) return true;
  return (
    low.includes('token') ||
    low.includes('secret') ||
    low.includes('password') ||
    low.includes('apikey') ||
    low.includes('api_key')
  );
}

function sanitizeNetworkUrl(raw) {
  const trimmed = String(raw || '').trim();
  if (!trimmed) return '';
  const low = trimmed.toLowerCase();
  if (
    low.startsWith('data:') ||
    low.startsWith('blob:') ||
    low.startsWith('chrome-extension:') ||
    low.startsWith('about:')
  ) {
    return '';
  }
  try {
    const u = new URL(trimmed);
    u.username = '';
    u.password = '';
    let changed = false;
    for (const key of Array.from(u.searchParams.keys())) {
      if (isSensitiveQueryKey(key)) {
        const count = u.searchParams.getAll(key).length;
        u.searchParams.delete(key);
        for (let i = 0; i < count; i++) u.searchParams.append(key, '[REDACTED]');
        changed = true;
      }
    }
    let out = u.toString();
    if (changed) {
      out = out.replace(/%5BREDACTED%5D/gi, '[REDACTED]');
    }
    return out.slice(0, 512);
  } catch {
    return trimmed.slice(0, 512);
  }
}

function prunePendingNetworkForTab(tabId) {
  const prefix = `${tabId}:`;
  for (const key of Array.from(pendingNetwork.keys())) {
    if (key.startsWith(prefix)) pendingNetwork.delete(key);
  }
}

function formatTabError(err, tabId) {
  const msg = String(err && err.message ? err.message : err);
  if (/No tab with id/i.test(msg)) {
    return `tab_closed: tab ${tabId} was closed; call browser_tabs to list currently open tabs`;
  }
  return msg;
}

function generateOverlayToken() {
  try {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return crypto.randomUUID();
    }
  } catch {
    // Fallback below.
  }
  return `${Math.random().toString(36).slice(2)}-${Date.now().toString(36)}`;
}

function withTimeout(promise, ms) {
  return Promise.race([
    promise,
    new Promise((resolve) => setTimeout(resolve, ms)),
  ]);
}

function syncOverlayHeartbeat() {
  if (attachedTabIds.size > 0 && !overlayHeartbeatTimer) {
    overlayHeartbeatTimer = setInterval(() => {
      if (attachedTabIds.size === 0) {
        clearInterval(overlayHeartbeatTimer);
        overlayHeartbeatTimer = null;
        return;
      }
      const pingExpr = buildOverlayPingScript();
      for (const tabId of attachedTabIds) {
        chrome.debugger
          .sendCommand({ tabId }, 'Runtime.evaluate', { expression: pingExpr, silent: true })
          .catch(() => {});
      }
    }, OVERLAY_HEARTBEAT_MS);
  } else if (attachedTabIds.size === 0 && overlayHeartbeatTimer) {
    clearInterval(overlayHeartbeatTimer);
    overlayHeartbeatTimer = null;
  }
}

async function mountControlOverlay(tabId) {
  let token = overlayTokens.get(tabId);
  if (!token) {
    token = generateOverlayToken();
    overlayTokens.set(tabId, token);
  }
  const source = buildOverlayMountScript(token);
  const tasks = [
    chrome.debugger.sendCommand({ tabId }, 'Page.enable', {}).catch(() => {}),
    chrome.debugger.sendCommand({ tabId }, 'Runtime.addBinding', { name: '__modexCompanionStop' }).catch(() => {}),
    chrome.debugger.sendCommand({ tabId }, 'Runtime.addBinding', { name: '__modexCompanionPick' }).catch(() => {}),
  ];
  if (!overlayScriptIds.has(tabId)) {
    tasks.push(
      chrome.debugger
        .sendCommand({ tabId }, 'Page.addScriptToEvaluateOnNewDocument', { source })
        .then((added) => {
          if (added && added.identifier) {
            overlayScriptIds.set(tabId, added.identifier);
          }
        })
        .catch(() => {}),
    );
  }
  tasks.push(
    chrome.debugger
      .sendCommand({ tabId }, 'Runtime.evaluate', { expression: source, silent: true })
      .catch(() => {}),
  );
  await Promise.all(tasks);
  syncOverlayHeartbeat();
}

async function unmountControlOverlay(tabId) {
  const scriptId = overlayScriptIds.get(tabId);
  overlayScriptIds.delete(tabId);
  overlayTokens.delete(tabId);
  const tasks = [];
  if (scriptId) {
    tasks.push(
      chrome.debugger
        .sendCommand({ tabId }, 'Page.removeScriptToEvaluateOnNewDocument', { identifier: scriptId })
        .catch(() => {}),
    );
  }
  tasks.push(
    chrome.debugger
      .sendCommand({ tabId }, 'Runtime.evaluate', { expression: buildOverlayUnmountScript(), silent: true })
      .catch(() => {}),
  );
  await withTimeout(Promise.all(tasks), 250);
}

function dispatchOverlayEvent(tabId, evt) {
  if (!attachedTabIds.has(tabId) || !evt) return;
  chrome.debugger
    .sendCommand({ tabId }, 'Runtime.evaluate', { expression: buildOverlayEventScript(evt), silent: true })
    .catch(() => {});
}

function overlayEventForCDP(cdpMethod, p) {
  const params = p && typeof p === 'object' ? p : {};
  switch (cdpMethod) {
    case 'Input.dispatchMouseEvent': {
      const kind = String(params.type || '');
      if (kind === 'mouseMoved') return { type: 'move', x: Number(params.x), y: Number(params.y) };
      if (kind === 'mousePressed') {
        return {
          type: 'click',
          x: Number(params.x),
          y: Number(params.y),
          button: String(params.button || 'left'),
        };
      }
      if (kind === 'mouseWheel') {
        return {
          type: 'scroll',
          x: Number(params.x),
          y: Number(params.y),
          dx: Number(params.deltaX || 0),
          dy: Number(params.deltaY || 0),
        };
      }
      return null;
    }
    case 'Input.insertText':
      return { type: 'type', chars: String(params.text || '').length };
    case 'Input.dispatchKeyEvent':
      if (params.type === 'keyDown') return { type: 'key', key: String(params.key || '') };
      return null;
    case 'Page.navigate':
      return { type: 'navigate' };
    case 'Runtime.evaluate': {
      const expr = String(params.expression || '');
      if (expr.includes('__modexOverlay')) return null;
      if (expr.includes('activeModal') || expr.includes('editableSelector')) {
        return { type: 'observe' };
      }
      return null;
    }
    default:
      return null;
  }
}

async function loadSettings() {
  try {
    const stored = await chrome.storage.local.get(DEFAULT_SETTINGS);
    settings = {
      allowTabListing: stored.allowTabListing !== false,
      autoAttachOnTarget: stored.autoAttachOnTarget !== false,
      domainDenylist: normalizeDomainPatterns(stored.domainDenylist),
      domainAllowlist: normalizeDomainPatterns(stored.domainAllowlist),
    };
  } catch {
    settings = { ...DEFAULT_SETTINGS };
  }
  detectedBrand = await detectBrowserBrand();
}

async function saveSettings(patch) {
  const next = { ...settings, ...patch };
  if (patch && 'domainDenylist' in patch) {
    next.domainDenylist = normalizeDomainPatterns(patch.domainDenylist);
  }
  if (patch && 'domainAllowlist' in patch) {
    next.domainAllowlist = normalizeDomainPatterns(patch.domainAllowlist);
  }
  settings = next;
  await chrome.storage.local.set(settings);
  for (const tabId of Array.from(attachedTabIds)) {
    try {
      const tab = await chrome.tabs.get(tabId);
      if (!isDomainAllowed(tab.url || '')) {
        await detachTab(tabId, 'domain_blocked');
      }
    } catch {
      // Ignore closed tabs.
    }
  }
  scheduleTabsSnapshot();
}

function isControllableUrl(url) {
  if (!url) return false;
  try {
    const u = new URL(url);
    return u.protocol === 'http:' || u.protocol === 'https:';
  } catch {
    return false;
  }
}

function updateBadge() {
  const count = attachedTabIds.size;
  chrome.action.setBadgeText({ text: count > 0 ? String(count) : '' });
  if (count > 0) {
    chrome.action.setBadgeBackgroundColor({ color: '#89b4fa' });
    chrome.action.setBadgeTextColor?.({ color: '#11111b' });
  }
}

function sendNative(msg) {
  if (!nativePort) return false;
  try {
    nativePort.postMessage(msg);
    return true;
  } catch (err) {
    lastError = String(err && err.message ? err.message : err);
    return false;
  }
}

async function buildTabsList() {
  const allTabs = await chrome.tabs.query({});
  const out = [];
  for (const tab of allTabs) {
    if (typeof tab.id !== 'number') continue;
    const isShared = sharedTabIds.has(tab.id);
    const isAttached = attachedTabIds.has(tab.id);
    const tabUrl = String(tab.url || tab.pendingUrl || '');
    if (isControllableUrl(tabUrl) && !isDomainAllowed(tabUrl)) continue;
    if (!isShared && !isAttached) {
      if (!settings.allowTabListing) continue;
      if (!isControllableUrl(tabUrl)) continue;
    }
    out.push({
      tab_id: tab.id,
      opener_tab_id: typeof tab.openerTabId === 'number' ? tab.openerTabId : 0,
      title: String(tab.title || '').slice(0, 160),
      url: tabUrl,
      shared: isShared,
      attached: isAttached,
      active: Boolean(tab.active),
    });
  }
  return out;
}

async function pushTabsSnapshot() {
  if (!connected) return;
  const tabs = await buildTabsList();
  sendNative({ type: 'tabs_snapshot', brand: detectedBrand, tabs });
}

function scheduleTabsSnapshot() {
  if (!nativePort && !reconnectTimer) {
    connectNativeHost();
  }
  if (snapshotTimer) clearTimeout(snapshotTimer);
  snapshotTimer = setTimeout(() => {
    snapshotTimer = null;
    pushTabsSnapshot().catch(() => {});
  }, 120);
}

async function ensureAttached(tabId, allowAutoAttach) {
  let currentTab = null;
  try {
    currentTab = await chrome.tabs.get(tabId);
  } catch (err) {
    throw new Error(formatTabError(err, tabId));
  }
  if (isControllableUrl(currentTab.url || '') && !isDomainAllowed(currentTab.url || '')) {
    await detachTab(tabId, 'domain_blocked');
    throw new Error(`domain_blocked: ${extractHost(currentTab.url || '')} is blocked by Zero-Trust guard`);
  }
  if (attachedTabIds.has(tabId)) return;
  if (!sharedTabIds.has(tabId)) {
    const stoppedUntil = userStoppedUntil.get(tabId) || 0;
    if (allowAutoAttach && Date.now() < stoppedUntil) {
      throw new Error('user_stopped: user clicked Stop on this tab; re-share in extension or wait before retrying');
    }
    if (!allowAutoAttach || !settings.autoAttachOnTarget) {
      throw new Error('tab_not_shared: click the Modex extension icon to share this tab first');
    }
    if (!isControllableUrl(currentTab.url || '')) {
      throw new Error('restricted_url: only http and https tabs can be attached');
    }
    sharedTabIds.add(tabId);
  }
  try {
    await chrome.debugger.attach({ tabId }, DEBUGGER_PROTOCOL_VERSION);
  } catch (err) {
    throw new Error(formatTabError(err, tabId));
  }
  attachedTabIds.add(tabId);
  // Best-effort console/log/network domain enable + overlay mount in parallel to minimize attach latency.
  await Promise.all([
    chrome.debugger.sendCommand({ tabId }, 'Runtime.enable', {}).catch(() => {}),
    chrome.debugger.sendCommand({ tabId }, 'Log.enable', {}).catch(() => {}),
    chrome.debugger
      .sendCommand({ tabId }, 'Network.enable', {
        maxTotalBufferSize: 0,
        maxResourceBufferSize: 0,
      })
      .catch(() => {}),
    mountControlOverlay(tabId).catch(() => {}),
  ]);
  updateBadge();
  scheduleTabsSnapshot();
}

async function navigateRestrictedTabViaUpdate(tabId, targetUrl, allowAutoAttach) {
  if (!isControllableUrl(targetUrl)) {
    throw new Error('invalid_url: only http and https URLs are allowed');
  }
  if (!isDomainAllowed(targetUrl)) {
    throw new Error(`domain_blocked: ${extractHost(targetUrl)} is blocked by Zero-Trust guard`);
  }
  if (!sharedTabIds.has(tabId)) {
    const stoppedUntil = userStoppedUntil.get(tabId) || 0;
    if (allowAutoAttach && Date.now() < stoppedUntil) {
      throw new Error('user_stopped: user clicked Stop on this tab; re-share in extension or wait before retrying');
    }
    if (!allowAutoAttach || !settings.autoAttachOnTarget) {
      throw new Error('tab_not_shared: click the Modex extension icon to share this tab first');
    }
  }
  await chrome.tabs.update(tabId, { url: targetUrl, active: true });
  const deadline = Date.now() + 1500;
  while (Date.now() < deadline) {
    try {
      const updated = await chrome.tabs.get(tabId);
      if (isControllableUrl(String(updated.url || ''))) {
        break;
      }
    } catch {
      break;
    }
    await new Promise((r) => setTimeout(r, 60));
  }
  sharedTabIds.add(tabId);
  await ensureAttached(tabId, allowAutoAttach);
  scheduleTabsSnapshot();
}

async function detachTab(tabId, reason = '') {
  sharedTabIds.delete(tabId);
  openerByTabId.delete(tabId);
  screencastTabs.delete(tabId);
  lastScreencastSentAt.delete(tabId);
  prunePendingNetworkForTab(tabId);
  if (!attachedTabIds.has(tabId)) {
    overlayTokens.delete(tabId);
    overlayScriptIds.delete(tabId);
    syncOverlayHeartbeat();
    scheduleTabsSnapshot();
    return;
  }
  await unmountControlOverlay(tabId);
  attachedTabIds.delete(tabId);
  syncOverlayHeartbeat();
  try {
    await chrome.debugger.detach({ tabId });
  } catch {
    // Already detached by Chrome or tab closed.
  }
  if (reason) {
    sendNative({ type: 'detached', tab_id: tabId, reason: String(reason) });
  }
  updateBadge();
  scheduleTabsSnapshot();
}

async function detachAllTabs() {
  const ids = Array.from(new Set([...sharedTabIds, ...attachedTabIds]));
  const wasAttached = Array.from(attachedTabIds);
  sharedTabIds.clear();
  openerByTabId.clear();
  screencastTabs.clear();
  lastScreencastSentAt.clear();
  await Promise.all(
    wasAttached.map((tabId) => unmountControlOverlay(tabId).catch(() => {})),
  );
  attachedTabIds.clear();
  overlayTokens.clear();
  overlayScriptIds.clear();
  pendingNetwork.clear();
  syncOverlayHeartbeat();
  await Promise.all(
    ids.map(async (tabId) => {
      try {
        await chrome.debugger.detach({ tabId });
      } catch {
        // Ignore already-detached tabs.
      }
    }),
  );
  updateBadge();
  scheduleTabsSnapshot();
  return { detached: ids.length };
}

async function handleHostRequest(msg) {
  const id = msg.id;
  const method = msg.method;
  const params = msg.params || {};
  const replyOk = (result) => sendNative({ id, result: result ?? {} });
  const replyErr = (err) => {
    const tabId = Number(params.tab_id);
    const text = Number.isInteger(tabId) && tabId > 0 ? formatTabError(err, tabId) : String(err && err.message ? err.message : err);
    sendNative({ id, error: text });
  };

  try {
    switch (method) {
      case 'list_tabs': {
        const tabs = await buildTabsList();
        replyOk({ tabs });
        return;
      }
      case 'attach_tab': {
        const tabId = Number(params.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        let addedShared = false;
        if (params.auto === false) {
          let targetTab = null;
          try {
            targetTab = await chrome.tabs.get(tabId);
          } catch (err) {
            throw new Error(formatTabError(err, tabId));
          }
          const tabUrl = String(targetTab.url || targetTab.pendingUrl || '');
          if (!isControllableUrl(tabUrl)) {
            throw new Error('restricted_url: only http and https tabs can be attached');
          }
          if (!isDomainAllowed(tabUrl)) {
            throw new Error(`domain_blocked: ${extractHost(tabUrl)} is blocked by Zero-Trust guard`);
          }
          userStoppedUntil.delete(tabId);
          if (!sharedTabIds.has(tabId)) {
            sharedTabIds.add(tabId);
            addedShared = true;
          }
        }
        try {
          await ensureAttached(tabId, params.auto !== false);
        } catch (err) {
          if (addedShared) sharedTabIds.delete(tabId);
          throw err;
        }
        const tab = await chrome.tabs.get(tabId);
        replyOk({
          tab_id: tabId,
          title: String(tab.title || '').slice(0, 160),
          url: String(tab.url || ''),
          shared: true,
          attached: true,
          active: Boolean(tab.active),
        });
        scheduleTabsSnapshot();
        return;
      }
      case 'detach_tab': {
        const tabId = Number(params.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        await detachTab(tabId);
        replyOk({ detached: true });
        return;
      }
      case 'detach_all': {
        const out = await detachAllTabs();
        replyOk(out);
        return;
      }
      case 'open_tab': {
        const url = String(params.url || '').trim() || 'about:blank';
        if (url !== 'about:blank' && !isControllableUrl(url)) {
          throw new Error('invalid_url: only http and https URLs are allowed');
        }
        if (url !== 'about:blank' && !isDomainAllowed(url)) {
          throw new Error(`domain_blocked: ${extractHost(url)} is blocked by Zero-Trust guard`);
        }
        const tab = await chrome.tabs.create({ url, active: params.active !== false });
        if (typeof tab.id === 'number') {
          sharedTabIds.add(tab.id);
          if (isControllableUrl(url)) {
            try {
              await ensureAttached(tab.id, true);
            } catch {
              // Tab may still be initializing; caller can attach on observe.
            }
          }
          replyOk({
            tab_id: tab.id,
            title: String(tab.title || '').slice(0, 160),
            url: String(tab.url || url),
            shared: sharedTabIds.has(tab.id),
            attached: attachedTabIds.has(tab.id),
            active: Boolean(tab.active),
          });
          scheduleTabsSnapshot();
          return;
        }
        throw new Error('failed to create browser tab');
      }
      case 'close_tab': {
        const tabId = Number(params.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        await detachTab(tabId);
        await chrome.tabs.remove(tabId);
        replyOk({ closed: true });
        return;
      }
      case 'start_screencast': {
        const tabId = Number(params.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        if (!attachedTabIds.has(tabId)) {
          throw new Error('tab_not_shared: tab must be attached before starting screencast');
        }
        const quality = Math.max(35, Math.min(85, Number(params.quality) || 68));
        const maxWidth = Math.max(320, Math.min(1920, Number(params.max_width) || 1280));
        const maxHeight = Math.max(240, Math.min(1080, Number(params.max_height) || 720));
        screencastTabs.add(tabId);
        await chrome.debugger.sendCommand({ tabId }, 'Page.startScreencast', {
          format: 'jpeg',
          quality,
          maxWidth,
          maxHeight,
          everyNthFrame: 1,
        });
        replyOk({ started: true });
        return;
      }
      case 'stop_screencast': {
        const tabId = Number(params.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        screencastTabs.delete(tabId);
        lastScreencastSentAt.delete(tabId);
        if (attachedTabIds.has(tabId)) {
          await chrome.debugger.sendCommand({ tabId }, 'Page.stopScreencast', {}).catch(() => {});
        }
        replyOk({ stopped: true });
        return;
      }
      case 'reload_extension': {
        replyOk({ ok: true, reloading: true });
        setTimeout(() => {
          try {
            chrome.runtime.reload();
          } catch {
            // Ignore shutdown races.
          }
        }, 120);
        return;
      }
      case 'set_takeover': {
        const tabId = Number(params.tab_id);
        const active = Boolean(params.active);
        const reason = String(params.reason || '');
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        if (attachedTabIds.has(tabId)) {
          await chrome.debugger
            .sendCommand({ tabId }, 'Runtime.evaluate', {
              expression: buildOverlayTakeoverScript(active, reason),
              silent: true,
            })
            .catch(() => {});
        }
        replyOk({ ok: true, active });
        return;
      }
      case 'cdp': {
        const tabId = Number(params.tab_id);
        const cdpMethod = String(params.method || '').trim();
        const cdpParams = params.params && typeof params.params === 'object' ? params.params : {};
        const hideOverlay = Boolean(params.hide_overlay);
        const allowAutoAttach = params.auto_attach !== false;
        if (!Number.isInteger(tabId) || tabId <= 0) throw new Error('invalid tab_id');
        if (!cdpMethod) throw new Error('cdp method is required');
        if (cdpMethod === 'Page.navigate' && !attachedTabIds.has(tabId)) {
          const targetUrl = String(cdpParams.url || '').trim();
          let currentUrl = '';
          try {
            const currentTab = await chrome.tabs.get(tabId);
            currentUrl = String(currentTab.url || currentTab.pendingUrl || '');
          } catch (err) {
            throw new Error(formatTabError(err, tabId));
          }
          if (!isControllableUrl(currentUrl)) {
            await navigateRestrictedTabViaUpdate(tabId, targetUrl, allowAutoAttach);
            replyOk({ frameId: '', navigated_via: 'tabs_update' });
            return;
          }
          try {
            await ensureAttached(tabId, allowAutoAttach);
          } catch (err) {
            const msg = String(err && err.message ? err.message : err);
            if (/Cannot access|chrome-extension:\/\/|chrome:\/\//i.test(msg)) {
              await navigateRestrictedTabViaUpdate(tabId, targetUrl, allowAutoAttach);
              replyOk({ frameId: '', navigated_via: 'tabs_update' });
              return;
            }
            throw err;
          }
        } else {
          await ensureAttached(tabId, allowAutoAttach);
        }
        if (
          cdpMethod === 'Input.dispatchMouseEvent' &&
          ['mousePressed', 'mouseWheel'].includes(String(cdpParams.type || ''))
        ) {
          await withTimeout(
            chrome.debugger
              .sendCommand({ tabId }, 'Runtime.evaluate', {
                expression: buildOverlayPrepareInputScript(cdpParams.x, cdpParams.y),
                silent: true,
              })
              .catch(() => {}),
            80,
          );
        }
        const overlayEvt = overlayEventForCDP(cdpMethod, cdpParams);
        if (overlayEvt) {
          dispatchOverlayEvent(tabId, overlayEvt);
        }
        if (cdpMethod === 'Page.captureScreenshot' && hideOverlay) {
          await withTimeout(
            chrome.debugger
              .sendCommand({ tabId }, 'Runtime.evaluate', {
                expression: buildOverlayCaptureHideScript(true),
                awaitPromise: true,
                silent: true,
              })
              .catch(() => {}),
            120,
          );
          try {
            const result = await chrome.debugger.sendCommand({ tabId }, cdpMethod, cdpParams);
            replyOk(result || {});
          } finally {
            chrome.debugger
              .sendCommand({ tabId }, 'Runtime.evaluate', {
                expression: buildOverlayCaptureHideScript(false),
                silent: true,
              })
              .catch(() => {});
          }
          return;
        }
        const result = await chrome.debugger.sendCommand({ tabId }, cdpMethod, cdpParams);
        replyOk(result || {});
        return;
      }
      default:
        replyErr(`unsupported bridge method: ${method}`);
    }
  } catch (err) {
    replyErr(err);
  }
}

function connectNativeHost() {
  if (nativePort) return;
  if (reconnectTimer) {
    clearTimeout(reconnectTimer);
    reconnectTimer = null;
  }
  try {
    const port = chrome.runtime.connectNative(NATIVE_HOST_NAME);
    nativePort = port;
    connected = true;
    lastError = '';
    reconnectDelayMs = 1000;

    port.onMessage.addListener((msg) => {
      if (!msg || typeof msg !== 'object') return;
      if (msg.type === 'pong') {
        if (typeof msg.expected_extension_version === 'string') {
          expectedExtensionVersion = msg.expected_extension_version.trim();
        }
        if (Array.isArray(msg.domain_denylist)) {
          hostDenylist = normalizeDomainPatterns(msg.domain_denylist);
        }
        if (Array.isArray(msg.domain_allowlist)) {
          hostAllowlist = normalizeDomainPatterns(msg.domain_allowlist);
        }
        scheduleTabsSnapshot();
        return;
      }
      if (msg.type === 'policy_sync') {
        if (Array.isArray(msg.domain_denylist)) {
          hostDenylist = normalizeDomainPatterns(msg.domain_denylist);
        }
        if (Array.isArray(msg.domain_allowlist)) {
          hostAllowlist = normalizeDomainPatterns(msg.domain_allowlist);
        }
        for (const tabId of Array.from(attachedTabIds)) {
          chrome.tabs.get(tabId).then((tab) => {
            if (!isDomainAllowed(tab.url || '')) {
              return detachTab(tabId, 'domain_blocked');
            }
            return null;
          }).catch(() => {});
        }
        scheduleTabsSnapshot();
        return;
      }
      if (typeof msg.id === 'number' && typeof msg.method === 'string') {
        handleHostRequest(msg);
      }
    });

    port.onDisconnect.addListener(() => {
      const err = chrome.runtime.lastError;
      lastError = err ? String(err.message || err) : 'disconnected';
      nativePort = null;
      connected = false;
      scheduleReconnect();
    });

    sendNative({ type: 'hello', version: chrome.runtime.getManifest().version, brand: detectedBrand, agent: 'chrome-companion' });
    pushTabsSnapshot().catch(() => {});
  } catch (err) {
    lastError = String(err && err.message ? err.message : err);
    nativePort = null;
    connected = false;
    scheduleReconnect();
  }
}

function scheduleReconnect() {
  if (reconnectTimer) return;
  const delay = reconnectDelayMs;
  reconnectDelayMs = Math.min(15000, Math.floor(reconnectDelayMs * 1.6));
  reconnectTimer = setTimeout(() => {
    reconnectTimer = null;
    connectNativeHost();
  }, delay);
}

chrome.debugger.onEvent.addListener((source, method, params) => {
  const tabId = source && typeof source.tabId === 'number' ? source.tabId : 0;
  if (!tabId) return;
  if (method === 'Page.screencastFrame' && params) {
    if (params.sessionId !== undefined) {
      chrome.debugger.sendCommand({ tabId }, 'Page.screencastFrameAck', { sessionId: params.sessionId }).catch(() => {});
    }
    if (screencastTabs.has(tabId) && typeof params.data === 'string' && params.data) {
      const now = Date.now();
      if (now - (lastScreencastSentAt.get(tabId) || 0) >= SCREENCAST_MIN_INTERVAL_MS) {
        lastScreencastSentAt.set(tabId, now);
        const meta = params.metadata || {};
        sendNative({
          type: 'screencast_frame',
          tab_id: tabId,
          data: params.data,
          width: Number(meta.deviceWidth) || 1280,
          height: Number(meta.deviceHeight) || 720,
          timestamp_ms: now,
        });
      }
    }
    return;
  }
  if (method === 'Page.loadEventFired' || method === 'Page.domContentEventFired') {
    sendNative({ type: 'page_loaded', tab_id: tabId, timestamp_ms: Date.now() });
    return;
  }
  if (method === 'Runtime.bindingCalled' && params && params.name === '__modexCompanionStop') {
    const expected = overlayTokens.get(tabId);
    if (expected && params.payload === expected) {
      userStoppedUntil.set(tabId, Date.now() + USER_STOP_COOLDOWN_MS);
      detachTab(tabId, 'user_stop').catch(() => {});
    }
    return;
  }
  if (method === 'Runtime.bindingCalled' && params && params.name === '__modexCompanionPick') {
    const expected = overlayTokens.get(tabId);
    if (!expected) return;
    let data = null;
    try { data = JSON.parse(String(params.payload || '')); } catch { return; }
    if (!data || typeof data !== 'object' || data.token !== expected) return;
    chrome.tabs.get(tabId).then((tab) => {
      if (isControllableUrl(tab.url || '') && !isDomainAllowed(tab.url || '')) return;
      sendNative({
        type: 'element_picked',
        tab_id: tabId,
        tag: String(data.tag || '').toLowerCase().slice(0, 32),
        role: String(data.role || '').slice(0, 32),
        name: String(data.name || '').slice(0, 120),
        selector: String(data.selector || '').slice(0, 240),
        text_excerpt: String(data.text_excerpt || '').slice(0, 160),
        px: Number(data.px) || 0,
        py: Number(data.py) || 0,
        pw: Math.max(1, Number(data.pw) || 1),
        ph: Math.max(1, Number(data.ph) || 1),
        vw: Math.max(1, Number(data.vw) || 1280),
        vh: Math.max(1, Number(data.vh) || 720),
        timestamp_ms: Date.now(),
      });
    }).catch(() => {});
    return;
  }
  if (method === 'Runtime.consoleAPICalled') {
    const args = Array.isArray(params && params.args) ? params.args : [];
    const text = args
      .map((a) => (a && a.value !== undefined ? String(a.value) : (a && a.description) || ''))
      .filter(Boolean)
      .join(' ')
      .slice(0, 512);
    if (text) {
      sendNative({
        type: 'console_event',
        tab_id: tabId,
        level: String((params && params.type) || 'log'),
        text,
        timestamp_ms: Date.now(),
      });
    }
  } else if (method === 'Log.entryAdded' && params && params.entry) {
    sendNative({
      type: 'console_event',
      tab_id: tabId,
      level: String(params.entry.level || 'error'),
      text: String(params.entry.text || '').slice(0, 512),
      url: String(params.entry.url || ''),
      timestamp_ms: Date.now(),
    });
  } else if (method === 'Network.requestWillBeSent' && params && params.requestId && params.request) {
    const cleanUrl = sanitizeNetworkUrl(params.request.url);
    if (!cleanUrl) return;
    if (pendingNetwork.size >= MAX_PENDING_NETWORK) {
      const oldest = pendingNetwork.keys().next().value;
      if (oldest !== undefined) pendingNetwork.delete(oldest);
    }
    pendingNetwork.set(`${tabId}:${params.requestId}`, {
      tabId,
      requestId: String(params.requestId),
      httpMethod: String(params.request.method || 'GET').toUpperCase(),
      url: cleanUrl,
      resourceType: String(params.type || ''),
      startMs: Date.now(),
      status: 0,
      statusText: '',
      mimeType: '',
    });
  } else if (method === 'Network.responseReceived' && params && params.requestId && params.response) {
    const key = `${tabId}:${params.requestId}`;
    const pend = pendingNetwork.get(key);
    const cleanUrl = (pend && pend.url) || sanitizeNetworkUrl(params.response.url);
    if (!cleanUrl) return;
    const status = Number(params.response.status) || 0;
    const statusText = String(params.response.statusText || '').slice(0, 64);
    const mimeType = String(params.response.mimeType || '').slice(0, 96);
    const resourceType = String((pend && pend.resourceType) || params.type || '');
    const httpMethod = String((pend && pend.httpMethod) || '');
    if (pend) {
      pend.status = status;
      pend.statusText = statusText;
      pend.mimeType = mimeType;
      pend.resourceType = resourceType;
    }
    sendNative({
      type: 'network_event',
      tab_id: tabId,
      request_id: String(params.requestId),
      http_method: httpMethod,
      url: cleanUrl,
      resource_type: resourceType,
      status,
      status_text: statusText,
      mime_type: mimeType,
      timestamp_ms: Date.now(),
    });
  } else if (method === 'Network.loadingFinished' && params && params.requestId) {
    const key = `${tabId}:${params.requestId}`;
    const pend = pendingNetwork.get(key);
    pendingNetwork.delete(key);
    if (!pend || !pend.url) return;
    sendNative({
      type: 'network_event',
      tab_id: tabId,
      request_id: pend.requestId,
      http_method: pend.httpMethod,
      url: pend.url,
      resource_type: pend.resourceType,
      status: pend.status,
      status_text: pend.statusText,
      mime_type: pend.mimeType,
      duration_ms: Math.max(0, Date.now() - pend.startMs),
      timestamp_ms: Date.now(),
    });
  } else if (method === 'Network.loadingFailed' && params && params.requestId) {
    const key = `${tabId}:${params.requestId}`;
    const pend = pendingNetwork.get(key);
    pendingNetwork.delete(key);
    if (!pend || !pend.url) return;
    sendNative({
      type: 'network_event',
      tab_id: tabId,
      request_id: pend.requestId,
      http_method: pend.httpMethod,
      url: pend.url,
      resource_type: String(pend.resourceType || params.type || ''),
      status: pend.status,
      status_text: pend.statusText,
      mime_type: pend.mimeType,
      duration_ms: Math.max(0, Date.now() - pend.startMs),
      failed: true,
      error_text: String(params.errorText || '').slice(0, 160),
      timestamp_ms: Date.now(),
    });
  }
});

chrome.debugger.onDetach.addListener((source, reason) => {
  const tabId = source && typeof source.tabId === 'number' ? source.tabId : 0;
  if (!tabId) return;
  attachedTabIds.delete(tabId);
  sharedTabIds.delete(tabId);
  screencastTabs.delete(tabId);
  lastScreencastSentAt.delete(tabId);
  overlayTokens.delete(tabId);
  overlayScriptIds.delete(tabId);
  prunePendingNetworkForTab(tabId);
  syncOverlayHeartbeat();
  updateBadge();
  sendNative({ type: 'detached', tab_id: tabId, reason: String(reason || '') });
  scheduleTabsSnapshot();
});

chrome.tabs.onCreated.addListener((tab) => {
  if (
    tab &&
    typeof tab.id === 'number' &&
    typeof tab.openerTabId === 'number' &&
    (attachedTabIds.has(tab.openerTabId) || sharedTabIds.has(tab.openerTabId))
  ) {
    openerByTabId.set(tab.id, tab.openerTabId);
    sharedTabIds.add(tab.id);
    const tabUrl = String(tab.pendingUrl || tab.url || '');
    if (isControllableUrl(tabUrl) && !isDomainAllowed(tabUrl)) {
      return;
    }
    sendNative({
      type: 'tab_opened',
      tab_id: tab.id,
      opener_tab_id: tab.openerTabId,
      title: String(tab.title || '').slice(0, 160),
      url: tabUrl,
      active: Boolean(tab.active),
      timestamp_ms: Date.now(),
    });
    pushTabsSnapshot().catch(() => {});
    if (settings.autoAttachOnTarget && isControllableUrl(tabUrl)) {
      ensureAttached(tab.id, true).catch(() => {});
    }
    return;
  }
  scheduleTabsSnapshot();
});
chrome.tabs.onRemoved.addListener((tabId) => {
  const wasShared = sharedTabIds.has(tabId);
  const wasAttached = attachedTabIds.has(tabId);
  sharedTabIds.delete(tabId);
  attachedTabIds.delete(tabId);
  screencastTabs.delete(tabId);
  lastScreencastSentAt.delete(tabId);
  overlayTokens.delete(tabId);
  overlayScriptIds.delete(tabId);
  userStoppedUntil.delete(tabId);
  openerByTabId.delete(tabId);
  prunePendingNetworkForTab(tabId);
  syncOverlayHeartbeat();
  updateBadge();
  sendNative({
    type: 'tab_closed',
    tab_id: tabId,
    was_shared: wasShared,
    was_attached: wasAttached,
    timestamp_ms: Date.now(),
  });
  pushTabsSnapshot().catch(() => {});
});
chrome.tabs.onUpdated.addListener((tabId, changeInfo, tab) => {
  const curUrl = String(changeInfo.url || (tab && (tab.url || tab.pendingUrl)) || '');
  if (curUrl && isControllableUrl(curUrl) && !isDomainAllowed(curUrl) && (attachedTabIds.has(tabId) || sharedTabIds.has(tabId))) {
    detachTab(tabId, 'domain_blocked').catch(() => {});
    return;
  }
  if (changeInfo.status === 'complete' && attachedTabIds.has(tabId)) {
    mountControlOverlay(tabId).catch(() => {});
  }
  if (openerByTabId.has(tabId)) {
    if (changeInfo.url && isControllableUrl(curUrl) && isDomainAllowed(curUrl)) {
      sendNative({
        type: 'tab_opened',
        tab_id: tabId,
        opener_tab_id: openerByTabId.get(tabId),
        title: String((tab && tab.title) || '').slice(0, 160),
        url: curUrl,
        active: Boolean(tab && tab.active),
        timestamp_ms: Date.now(),
      });
      if (!attachedTabIds.has(tabId) && settings.autoAttachOnTarget) {
        ensureAttached(tabId, true).catch(() => {});
      }
      pushTabsSnapshot().catch(() => {});
      return;
    }
  }
  if (changeInfo.url || changeInfo.title || changeInfo.status === 'complete') {
    scheduleTabsSnapshot();
  }
});
chrome.tabs.onActivated.addListener(() => scheduleTabsSnapshot());

chrome.runtime.onMessage.addListener((msg, _sender, sendResponse) => {
  (async () => {
    if (!msg || typeof msg !== 'object') {
      sendResponse({ ok: false });
      return;
    }
    switch (msg.type) {
      case 'get_popup_state': {
        if (!nativePort) {
          reconnectDelayMs = 1000;
          connectNativeHost();
        }
        const [activeTab] = await chrome.tabs.query({ active: true, currentWindow: true });
        const sharedTabs = [];
        for (const tabId of new Set([...sharedTabIds, ...attachedTabIds])) {
          try {
            const tab = await chrome.tabs.get(tabId);
            sharedTabs.push({
              tab_id: tabId,
              title: String(tab.title || tab.url || `Tab ${tabId}`).slice(0, 80),
              url: String(tab.url || ''),
              attached: attachedTabIds.has(tabId),
            });
          } catch {
            sharedTabIds.delete(tabId);
            attachedTabIds.delete(tabId);
          }
        }
        const curVersion = chrome.runtime.getManifest().version;
        const activeUrl = activeTab ? String(activeTab.url || '') : '';
        const activeHost = extractHost(activeUrl);
        sendResponse({
          ok: true,
          connected,
          lastError,
          version: curVersion,
          expectedExtensionVersion,
          versionMismatch: Boolean(expectedExtensionVersion && curVersion !== expectedExtensionVersion),
          domainDenylist: effectiveDenylist(),
          domainAllowlist: settings.domainAllowlist || [],
          settings,
          activeTab: activeTab
            ? {
                tab_id: activeTab.id,
                title: String(activeTab.title || '').slice(0, 80),
                url: activeUrl,
                host: activeHost,
                blocked: Boolean(activeHost && !isDomainAllowed(activeUrl)),
                controllable: isControllableUrl(activeUrl),
                shared: sharedTabIds.has(activeTab.id),
                attached: attachedTabIds.has(activeTab.id),
              }
            : null,
          sharedTabs,
        });
        return;
      }
      case 'toggle_block_host': {
        const host = String(msg.host || '').trim().toLowerCase();
        const block = Boolean(msg.block);
        if (!host) {
          sendResponse({ ok: false, error: 'invalid host' });
          return;
        }
        let nextLocal = [...(settings.domainDenylist || [])];
        if (block) {
          if (!nextLocal.includes(host)) nextLocal.push(host);
        } else {
          nextLocal = nextLocal.filter((p) => !matchDomainPattern(host, p));
          hostDenylist = hostDenylist.filter((p) => !matchDomainPattern(host, p));
        }
        await saveSettings({ domainDenylist: nextLocal });
        sendResponse({ ok: true, domainDenylist: effectiveDenylist() });
        return;
      }
      case 'update_domain_lists': {
        const patch = {};
        if (Array.isArray(msg.domainDenylist)) patch.domainDenylist = msg.domainDenylist;
        if (Array.isArray(msg.domainAllowlist)) patch.domainAllowlist = msg.domainAllowlist;
        await saveSettings(patch);
        sendResponse({ ok: true, domainDenylist: effectiveDenylist(), domainAllowlist: settings.domainAllowlist || [] });
        return;
      }
      case 'toggle_share_active': {
        const tabId = Number(msg.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) {
          sendResponse({ ok: false, error: 'invalid tab_id' });
          return;
        }
        if (sharedTabIds.has(tabId) || attachedTabIds.has(tabId)) {
          await detachTab(tabId);
        } else {
          userStoppedUntil.delete(tabId);
          sharedTabIds.add(tabId);
          await ensureAttached(tabId, true);
        }
        sendResponse({ ok: true });
        return;
      }
      case 'start_element_picker': {
        const tabId = Number(msg.tab_id);
        if (!Number.isInteger(tabId) || tabId <= 0) {
          sendResponse({ ok: false, error: 'invalid tab_id' });
          return;
        }
        const tab = await chrome.tabs.get(tabId);
        const tabUrl = String(tab.url || '');
        if (!isControllableUrl(tabUrl)) {
          sendResponse({ ok: false, error: 'restricted_url: only http and https tabs support element picking' });
          return;
        }
        if (!isDomainAllowed(tabUrl)) {
          sendResponse({ ok: false, error: `domain_blocked: ${extractHost(tabUrl)} is blocked by Zero-Trust guard` });
          return;
        }
        userStoppedUntil.delete(tabId);
        sharedTabIds.add(tabId);
        await ensureAttached(tabId, true);
        await mountControlOverlay(tabId);
        await chrome.debugger.sendCommand({ tabId }, 'Runtime.evaluate', {
          expression: buildOverlayStartPickerScript(overlayTokens.get(tabId)),
          silent: true,
        });
        sendResponse({ ok: true });
        return;
      }
      case 'detach_tab': {
        await detachTab(Number(msg.tab_id));
        sendResponse({ ok: true });
        return;
      }
      case 'detach_all': {
        await detachAllTabs();
        sendResponse({ ok: true });
        return;
      }
      case 'update_settings': {
        await saveSettings(msg.patch || {});
        sendResponse({ ok: true, settings });
        return;
      }
      case 'reconnect': {
        reconnectDelayMs = 1000;
        connectNativeHost();
        sendResponse({ ok: true });
        return;
      }
      default:
        sendResponse({ ok: false });
    }
  })().catch((err) => sendResponse({ ok: false, error: String(err && err.message ? err.message : err) }));
  return true;
});

loadSettings().finally(() => {
  connectNativeHost();
});
