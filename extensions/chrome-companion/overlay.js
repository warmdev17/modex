'use strict';

(function (globalScope) {
  function mountOverlayRuntime(initialToken) {
    const globalScope = typeof window !== 'undefined' ? window : globalThis;
    const HOST_ID = '__modex_control_overlay_host';
    const GLOBAL_KEY = '__modexOverlay';
    const STOP_BINDING = '__modexCompanionStop';
    const PICK_BINDING = '__modexCompanionPick';
    const OVERLAY_VERSION = 4;
    const WATCHDOG_MS = 10000;
    const WATCHDOG_TICK_MS = 3000;
    const BUSY_RESET_MS = 1800;
    const TAG_RESET_MS = 1200;

    const existing = globalScope[GLOBAL_KEY];
    const existingHost = document.getElementById(HOST_ID);
    if (
      existing &&
      existingHost &&
      existingHost.isConnected &&
      existing.version === OVERLAY_VERSION &&
      typeof existing.setCaptureHidden === 'function' &&
      typeof existing.prepareInput === 'function' &&
      typeof existing.setTakeover === 'function' &&
      typeof existing.startPicker === 'function'
    ) {
      if (typeof existing.updateToken === 'function') existing.updateToken(initialToken);
      if (typeof existing.ping === 'function') existing.ping();
      return;
    }
    if (existing && typeof existing.unmount === 'function') {
      try { existing.unmount(); } catch (_) {}
    }
    if (existingHost && existingHost.parentNode) {
      existingHost.parentNode.removeChild(existingHost);
    }

    const rootEl = document.documentElement;
    if (!rootEl) return;

    let activeToken = String(initialToken || '');
    let lastPing = Date.now();
    let mounted = true;
    let busyTimer = null;
    let tagTimer = null;
    let cursorTimer = null;
    let dockShiftTimer = null;
    let passThroughTimer = null;
    let watchdogTimer = null;
    let cursorVisible = false;
    let lastX = Math.round((window.innerWidth || 1280) / 2);
    let lastY = Math.round((window.innerHeight || 720) / 2);

    const host = document.createElement('div');
    host.id = HOST_ID;
    host.setAttribute('aria-hidden', 'true');
    host.style.cssText = 'all:initial!important;position:fixed!important;inset:0!important;width:0!important;height:0!important;z-index:2147483647!important;pointer-events:none!important;display:block!important;';
    const shadow = host.attachShadow({ mode: 'closed' });

    const style = document.createElement('style');
    style.textContent = `
      :host {
        all: initial;
      }
      .mx-root {
        position: fixed;
        inset: 0;
        z-index: 2147483647;
        pointer-events: none;
        font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, "Helvetica Neue", sans-serif;
        color: #cdd6f4;
        opacity: 1;
        transition: opacity 180ms cubic-bezier(0.22, 1, 0.36, 1);
      }
      .mx-root.mx-leaving {
        opacity: 0;
      }
      .mx-frame {
        position: fixed;
        inset: 0;
        pointer-events: none;
        border-radius: 0;
        box-shadow:
          inset 0 0 0 2.5px rgba(137, 180, 250, 0.78),
          inset 0 0 0 4.5px rgba(116, 199, 236, 0.18),
          inset 0 0 28px rgba(137, 180, 250, 0.24),
          inset 0 0 64px rgba(116, 199, 236, 0.10);
        animation: mx-breathe 3.2s ease-in-out infinite;
        transition: box-shadow 200ms cubic-bezier(0.22, 1, 0.36, 1);
      }
      .mx-frame::before {
        content: "";
        position: absolute;
        inset: 0;
        border: 1px solid rgba(255, 255, 255, 0.22);
        pointer-events: none;
      }
      .mx-root[data-busy="1"] .mx-frame {
        box-shadow:
          inset 0 0 0 3px rgba(137, 180, 250, 0.96),
          inset 0 0 0 6px rgba(116, 199, 236, 0.28),
          inset 0 0 38px rgba(137, 180, 250, 0.36),
          inset 0 0 84px rgba(116, 199, 236, 0.16);
      }
      .mx-root[data-takeover="1"] .mx-frame {
        box-shadow:
          inset 0 0 0 3.5px rgba(250, 179, 135, 0.92),
          inset 0 0 0 7px rgba(249, 226, 175, 0.28),
          inset 0 0 42px rgba(250, 179, 135, 0.34),
          inset 0 0 90px rgba(249, 226, 175, 0.18);
      }
      .mx-root[data-takeover="1"] .mx-dock {
        border-color: rgba(250, 179, 135, 0.72);
      }
      .mx-root[data-takeover="1"] .mx-live-dot {
        background: #fab387;
      }
      .mx-root[data-takeover="1"] .mx-cursor {
        opacity: 0 !important;
      }
      .mx-root[data-picking="1"] .mx-frame {
        box-shadow:
          inset 0 0 0 3px rgba(137, 180, 250, 0.96),
          inset 0 0 0 6px rgba(116, 199, 236, 0.30),
          inset 0 0 36px rgba(137, 180, 250, 0.32);
      }
      .mx-pick-box {
        position: fixed;
        left: 0;
        top: 0;
        width: 0;
        height: 0;
        border: 2px solid #89b4fa;
        background: rgba(137, 180, 250, 0.16);
        border-radius: 6px;
        pointer-events: none;
        display: none;
        box-sizing: border-box;
        box-shadow: 0 0 0 1px rgba(17, 17, 27, 0.45);
      }
      .mx-pick-tip {
        position: fixed;
        left: 0;
        top: 0;
        display: none;
        pointer-events: none;
        max-width: min(320px, calc(100vw - 24px));
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        padding: 4px 9px;
        border-radius: 999px;
        background: rgba(17, 17, 27, 0.94);
        border: 1px solid rgba(137, 180, 250, 0.56);
        color: #eff1f5;
        font-size: 11px;
        font-weight: 600;
        line-height: 1.2;
        box-shadow: 0 6px 18px rgba(0, 0, 0, 0.40);
      }
      @keyframes mx-breathe {
        0%, 100% {
          opacity: 0.76;
        }
        50% {
          opacity: 1;
        }
      }
      .mx-ripples {
        position: fixed;
        inset: 0;
        pointer-events: none;
        overflow: hidden;
      }
      .mx-ripple {
        position: fixed;
        left: 0;
        top: 0;
        width: 14px;
        height: 14px;
        margin-left: -7px;
        margin-top: -7px;
        border-radius: 999px;
        border: 2px solid rgba(137, 180, 250, 0.92);
        background: rgba(137, 180, 250, 0.22);
        pointer-events: none;
        animation: mx-ripple-expand 560ms cubic-bezier(0.22, 1, 0.36, 1) forwards;
      }
      @keyframes mx-ripple-expand {
        0% {
          transform: translate3d(var(--rx), var(--ry), 0) scale(0.5);
          opacity: 0.95;
        }
        100% {
          transform: translate3d(var(--rx), var(--ry), 0) scale(4.2);
          opacity: 0;
        }
      }
      .mx-cursor {
        position: fixed;
        left: 0;
        top: 0;
        pointer-events: none;
        transform: translate3d(-120px, -120px, 0);
        opacity: 0;
        transition:
          transform 220ms cubic-bezier(0.22, 1, 0.36, 1),
          opacity 180ms cubic-bezier(0.22, 1, 0.36, 1);
        will-change: transform, opacity;
      }
      .mx-cursor.mx-visible {
        opacity: 1;
      }
      .mx-cursor-inner {
        position: relative;
        left: -4px;
        top: -3px;
        display: flex;
        align-items: flex-start;
        transform-origin: 4px 3px;
        transition: transform 110ms cubic-bezier(0.22, 1, 0.36, 1);
      }
      .mx-cursor.mx-clicking .mx-cursor-inner {
        transform: scale(0.86);
      }
      .mx-cursor-svg {
        width: 26px;
        height: 26px;
        display: block;
        filter: drop-shadow(0 3px 8px rgba(17, 17, 27, 0.45));
      }
      .mx-cursor-badge {
        position: absolute;
        left: 20px;
        top: 19px;
        display: inline-flex;
        align-items: center;
        gap: 5px;
        padding: 3px 8px;
        border-radius: 999px;
        background: rgba(17, 17, 27, 0.92);
        border: 1px solid rgba(137, 180, 250, 0.48);
        color: #eff1f5;
        font-size: 11px;
        font-weight: 600;
        line-height: 1.15;
        letter-spacing: 0.01em;
        white-space: nowrap;
        box-shadow: 0 4px 14px rgba(0, 0, 0, 0.36);
      }
      .mx-cursor-dot {
        width: 6px;
        height: 6px;
        border-radius: 999px;
        background: #89b4fa;
        flex-shrink: 0;
      }
      .mx-cursor-action {
        color: #89b4fa;
        font-weight: 600;
      }
      .mx-cursor-action:empty {
        display: none;
      }
      .mx-dock {
        position: fixed;
        right: 14px;
        bottom: 14px;
        left: auto;
        top: auto;
        transform: none;
        display: inline-flex;
        align-items: center;
        gap: 10px;
        padding: 6px 6px 6px 10px;
        border-radius: 999px;
        background: rgba(24, 24, 37, 0.90);
        -webkit-backdrop-filter: blur(18px) saturate(160%);
        backdrop-filter: blur(18px) saturate(160%);
        border: 1px solid rgba(137, 180, 250, 0.32);
        box-shadow: 0 10px 30px rgba(0, 0, 0, 0.42);
        pointer-events: auto;
        max-width: calc(100vw - 28px);
        transition:
          top 220ms cubic-bezier(0.22, 1, 0.36, 1),
          bottom 220ms cubic-bezier(0.22, 1, 0.36, 1),
          transform 220ms cubic-bezier(0.22, 1, 0.36, 1),
          border-color 180ms ease;
      }
      .mx-dock[data-pos="top"] {
        top: 14px;
        bottom: auto;
      }
      .mx-dock.mx-no-transition {
        transition: none !important;
      }
      .mx-dock.mx-pass-through,
      .mx-dock.mx-pass-through * {
        pointer-events: none !important;
      }
      .mx-capture-hidden {
        visibility: hidden !important;
        opacity: 0 !important;
        transition: none !important;
      }
      .mx-root[data-busy="1"] .mx-dock {
        border-color: rgba(137, 180, 250, 0.56);
      }
      .mx-mark {
        width: 20px;
        height: 20px;
        display: block;
        flex-shrink: 0;
        border-radius: 6px;
      }
      .mx-status-wrap {
        display: inline-flex;
        align-items: center;
        gap: 7px;
        min-width: 0;
      }
      .mx-live-dot {
        width: 7px;
        height: 7px;
        border-radius: 999px;
        background: #89b4fa;
        flex-shrink: 0;
        animation: mx-dot-pulse 1.8s ease-in-out infinite;
      }
      @keyframes mx-dot-pulse {
        0%, 100% { opacity: 0.55; transform: scale(0.92); }
        50% { opacity: 1; transform: scale(1.1); }
      }
      .mx-status {
        font-size: 12.5px;
        font-weight: 600;
        color: #cdd6f4;
        line-height: 1;
        white-space: nowrap;
        overflow: hidden;
        text-overflow: ellipsis;
        max-width: 210px;
        letter-spacing: -0.005em;
      }
      .mx-stop {
        appearance: none;
        -webkit-appearance: none;
        border: 0;
        outline: none;
        display: inline-flex;
        align-items: center;
        justify-content: center;
        gap: 5px;
        height: 30px;
        padding: 0 12px 0 10px;
        border-radius: 999px;
        background: rgba(243, 139, 168, 0.22);
        color: #f38ba8;
        font: 600 12px/1 -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
        cursor: pointer;
        pointer-events: auto;
        flex-shrink: 0;
        transition: background-color 140ms ease, transform 100ms ease;
      }
      .mx-stop:hover {
        background: rgba(243, 139, 168, 0.34);
      }
      .mx-stop:active {
        transform: scale(0.96);
        background: rgba(243, 139, 168, 0.40);
      }
      .mx-stop:focus-visible {
        box-shadow: 0 0 0 2px #f38ba8;
      }
      .mx-stop svg {
        width: 10px;
        height: 10px;
        display: block;
        flex-shrink: 0;
      }
      @media (prefers-reduced-motion: reduce) {
        .mx-frame,
        .mx-live-dot {
          animation: none;
        }
        .mx-cursor,
        .mx-cursor-inner,
        .mx-dock,
        .mx-root {
          transition: none;
        }
        .mx-ripple {
          animation: none;
          opacity: 0;
        }
      }
    `;

    const root = document.createElement('div');
    root.className = 'mx-root';
    root.setAttribute('data-busy', '0');

    const frame = document.createElement('div');
    frame.className = 'mx-frame';

    const ripples = document.createElement('div');
    ripples.className = 'mx-ripples';

    const cursor = document.createElement('div');
    cursor.className = 'mx-cursor';
    const cursorInner = document.createElement('div');
    cursorInner.className = 'mx-cursor-inner';

    const SVG_NS = 'http://www.w3.org/2000/svg';
    const cursorSvg = document.createElementNS(SVG_NS, 'svg');
    cursorSvg.setAttribute('viewBox', '0 0 26 26');
    cursorSvg.setAttribute('class', 'mx-cursor-svg');
    cursorSvg.setAttribute('fill', 'none');
    const arrowOuter = document.createElementNS(SVG_NS, 'path');
    arrowOuter.setAttribute('d', 'M4.2 3.4L20.4 11.2L13.1 13.7L10.3 21.1L4.2 3.4Z');
    arrowOuter.setAttribute('fill', 'none');
    arrowOuter.setAttribute('stroke', 'rgba(255,255,255,0.92)');
    arrowOuter.setAttribute('stroke-width', '3.6');
    arrowOuter.setAttribute('stroke-linejoin', 'round');
    const arrowInner = document.createElementNS(SVG_NS, 'path');
    arrowInner.setAttribute('d', 'M4.2 3.4L20.4 11.2L13.1 13.7L10.3 21.1L4.2 3.4Z');
    arrowInner.setAttribute('fill', '#11111b');
    arrowInner.setAttribute('stroke', '#89b4fa');
    arrowInner.setAttribute('stroke-width', '1.4');
    arrowInner.setAttribute('stroke-linejoin', 'round');
    cursorSvg.appendChild(arrowOuter);
    cursorSvg.appendChild(arrowInner);

    const badge = document.createElement('div');
    badge.className = 'mx-cursor-badge';
    const badgeDot = document.createElement('span');
    badgeDot.className = 'mx-cursor-dot';
    const badgeName = document.createElement('span');
    badgeName.textContent = 'Modex';
    const badgeAction = document.createElement('span');
    badgeAction.className = 'mx-cursor-action';
    badge.appendChild(badgeDot);
    badge.appendChild(badgeName);
    badge.appendChild(badgeAction);

    cursorInner.appendChild(cursorSvg);
    cursorInner.appendChild(badge);
    cursor.appendChild(cursorInner);

    const dock = document.createElement('div');
    dock.className = 'mx-dock';
    dock.setAttribute('data-pos', 'bottom');
    dock.setAttribute('role', 'region');
    dock.setAttribute('aria-label', 'Modex browser control');

    const markSvg = document.createElementNS(SVG_NS, 'svg');
    markSvg.setAttribute('viewBox', '0 0 28 28');
    markSvg.setAttribute('class', 'mx-mark');
    markSvg.setAttribute('fill', 'none');
    const markBg = document.createElementNS(SVG_NS, 'rect');
    markBg.setAttribute('width', '28');
    markBg.setAttribute('height', '28');
    markBg.setAttribute('rx', '8');
    markBg.setAttribute('fill', '#313244');
    const markGroup = document.createElementNS(SVG_NS, 'g');
    markGroup.setAttribute('transform', 'translate(2 2)');
    markGroup.setAttribute('stroke', '#89b4fa');
    markGroup.setAttribute('stroke-width', '2.55');
    markGroup.setAttribute('stroke-linecap', 'round');
    markGroup.setAttribute('stroke-linejoin', 'round');
    [
      'M4.3 5.2L7.5 8.4L4.3 11.6',
      'M4.3 15.6V18.7',
      'M8.9 18.7H15.1',
      'M11.1 11.9L12.8 13.6L19.7 5.2V18.7',
    ].forEach((d) => {
      const p = document.createElementNS(SVG_NS, 'path');
      p.setAttribute('d', d);
      markGroup.appendChild(p);
    });
    markSvg.appendChild(markBg);
    markSvg.appendChild(markGroup);

    const statusWrap = document.createElement('div');
    statusWrap.className = 'mx-status-wrap';
    const liveDot = document.createElement('span');
    liveDot.className = 'mx-live-dot';
    const statusLabel = document.createElement('span');
    statusLabel.className = 'mx-status';
    statusLabel.textContent = 'Modex in control';
    statusWrap.appendChild(liveDot);
    statusWrap.appendChild(statusLabel);

    const stopBtn = document.createElement('button');
    stopBtn.type = 'button';
    stopBtn.className = 'mx-stop';
    stopBtn.setAttribute('aria-label', 'Stop Modex control');
    const stopSvg = document.createElementNS(SVG_NS, 'svg');
    stopSvg.setAttribute('viewBox', '0 0 10 10');
    const stopRect = document.createElementNS(SVG_NS, 'rect');
    stopRect.setAttribute('x', '1');
    stopRect.setAttribute('y', '1');
    stopRect.setAttribute('width', '8');
    stopRect.setAttribute('height', '8');
    stopRect.setAttribute('rx', '2');
    stopRect.setAttribute('fill', 'currentColor');
    stopSvg.appendChild(stopRect);
    const stopText = document.createElement('span');
    stopText.textContent = 'Stop';
    stopBtn.appendChild(stopSvg);
    stopBtn.appendChild(stopText);

    dock.appendChild(markSvg);
    dock.appendChild(statusWrap);
    dock.appendChild(stopBtn);

    root.appendChild(frame);
    root.appendChild(ripples);
    const pickBox = document.createElement('div');
    pickBox.className = 'mx-pick-box';
    const pickTip = document.createElement('div');
    pickTip.className = 'mx-pick-tip';
    root.appendChild(pickBox);
    root.appendChild(pickTip);
    root.appendChild(cursor);
    root.appendChild(dock);
    shadow.appendChild(style);
    shadow.appendChild(root);
    rootEl.appendChild(host);

    function setBusyStatus(label) {
      if (!mounted) return;
      root.setAttribute('data-busy', '1');
      statusLabel.textContent = String(label || 'Modex in control').slice(0, 48);
      if (busyTimer) clearTimeout(busyTimer);
      busyTimer = setTimeout(() => {
        busyTimer = null;
        if (!mounted) return;
        root.setAttribute('data-busy', '0');
        statusLabel.textContent = 'Modex in control';
      }, BUSY_RESET_MS);
    }

    function setCursorTag(label) {
      if (!mounted) return;
      badgeAction.textContent = label ? '· ' + String(label).slice(0, 18) : '';
      if (tagTimer) clearTimeout(tagTimer);
      if (label) {
        tagTimer = setTimeout(() => {
          tagTimer = null;
          if (!mounted) return;
          badgeAction.textContent = '';
        }, TAG_RESET_MS);
      }
    }

    function avoidDockOverlap(x, y, instant) {
      const vw = Math.max(1, window.innerWidth || 1280);
      const vh = Math.max(1, window.innerHeight || 720);
      const rect = dock.getBoundingClientRect();
      const pad = 56;
      const inRect = rect && rect.width > 0 && rect.height > 0
        ? (x >= rect.left - pad && x <= rect.right + pad && y >= rect.top - pad && y <= rect.bottom + pad)
        : (y >= vh - 96 && x >= vw - 320);
      if (inRect) {
        const curPos = dock.getAttribute('data-pos') === 'top' ? 'top' : 'bottom';
        const nextPos = curPos === 'bottom' ? 'top' : 'bottom';
        if (instant) {
          dock.classList.add('mx-no-transition');
          dock.setAttribute('data-pos', nextPos);
          void dock.offsetWidth;
          setTimeout(() => {
            if (mounted) dock.classList.remove('mx-no-transition');
          }, 0);
        } else {
          dock.setAttribute('data-pos', nextPos);
        }
        if (dockShiftTimer) clearTimeout(dockShiftTimer);
        if (nextPos === 'top') {
          dockShiftTimer = setTimeout(() => {
            dockShiftTimer = null;
            if (mounted) dock.setAttribute('data-pos', 'bottom');
          }, 2400);
        }
      }
    }

    function prepareInput(x, y) {
      if (!mounted) return false;
      lastPing = Date.now();
      dock.classList.add('mx-pass-through');
      const nx = Number(x);
      const ny = Number(y);
      if (Number.isFinite(nx) && Number.isFinite(ny)) {
        avoidDockOverlap(nx, ny, true);
      }
      void dock.offsetWidth;
      if (passThroughTimer) clearTimeout(passThroughTimer);
      passThroughTimer = setTimeout(() => {
        passThroughTimer = null;
        if (mounted) dock.classList.remove('mx-pass-through');
      }, 260);
      return true;
    }

    function setCaptureHidden(hidden) {
      if (!mounted) return true;
      lastPing = Date.now();
      if (hidden) {
        dock.classList.add('mx-capture-hidden');
        cursor.classList.add('mx-capture-hidden');
        void dock.offsetWidth;
        return new Promise((resolve) => {
          let done = false;
          const finish = () => {
            if (done) return;
            done = true;
            resolve(true);
          };
          setTimeout(finish, 32);
          if (typeof globalScope.requestAnimationFrame === 'function') {
            globalScope.requestAnimationFrame(() => finish());
          } else {
            finish();
          }
        });
      }
      dock.classList.remove('mx-capture-hidden');
      cursor.classList.remove('mx-capture-hidden');
      return true;
    }

    function setTakeover(active, reason) {
      if (!mounted) return false;
      lastPing = Date.now();
      if (busyTimer) {
        clearTimeout(busyTimer);
        busyTimer = null;
      }
      if (active) {
        root.setAttribute('data-takeover', '1');
        root.setAttribute('data-busy', '0');
        cursorVisible = false;
        cursor.classList.remove('mx-visible');
        const clean = String(reason || 'Your turn').trim().slice(0, 44);
        statusLabel.textContent = clean ? `Take Over · ${clean}` : 'Take Over';
      } else {
        root.setAttribute('data-takeover', '0');
        statusLabel.textContent = 'Modex in control';
      }
      return true;
    }

    function moveCursor(x, y) {
      if (!mounted) return;
      const vw = Math.max(1, window.innerWidth || 1280);
      const vh = Math.max(1, window.innerHeight || 720);
      const cx = Math.max(2, Math.min(vw - 2, Number(x)));
      const cy = Math.max(2, Math.min(vh - 2, Number(y)));
      if (!Number.isFinite(cx) || !Number.isFinite(cy)) return;
      lastX = cx;
      lastY = cy;
      avoidDockOverlap(cx, cy);
      if (!cursorVisible) {
        cursorVisible = true;
        cursor.classList.add('mx-visible');
      }
      cursor.style.transform = `translate3d(${Math.round(cx)}px, ${Math.round(cy)}px, 0)`;
    }

    function spawnRipple(x, y) {
      if (!mounted) return;
      const el = document.createElement('div');
      el.className = 'mx-ripple';
      el.style.setProperty('--rx', `${Math.round(x)}px`);
      el.style.setProperty('--ry', `${Math.round(y)}px`);
      ripples.appendChild(el);
      setTimeout(() => {
        if (el.parentNode) el.parentNode.removeChild(el);
      }, 650);
    }

    function pulseCursorClick() {
      cursor.classList.add('mx-clicking');
      if (cursorTimer) clearTimeout(cursorTimer);
      cursorTimer = setTimeout(() => {
        cursorTimer = null;
        if (mounted) cursor.classList.remove('mx-clicking');
      }, 160);
    }

    function handle(evt) {
      if (!mounted || !evt || typeof evt !== 'object') return;
      lastPing = Date.now();
      switch (evt.type) {
        case 'move':
          moveCursor(evt.x, evt.y);
          break;
        case 'click':
          moveCursor(evt.x, evt.y);
          pulseCursorClick();
          spawnRipple(lastX, lastY);
          setCursorTag('Click');
          setBusyStatus('Clicking…');
          break;
        case 'scroll': {
          if (Number.isFinite(Number(evt.x)) && Number.isFinite(Number(evt.y))) {
            moveCursor(evt.x, evt.y);
          }
          setCursorTag('Scroll');
          setBusyStatus('Scrolling…');
          break;
        }
        case 'type':
          setCursorTag('Type');
          setBusyStatus('Typing…');
          break;
        case 'key': {
          const keyName = String(evt.key || '').trim().slice(0, 16);
          setCursorTag(keyName || 'Key');
          setBusyStatus(keyName ? `Pressing ${keyName}…` : 'Pressing key…');
          break;
        }
        case 'navigate':
          setCursorTag('');
          setBusyStatus('Navigating…');
          break;
        case 'observe':
          setBusyStatus('Reading page…');
          break;
        default:
          break;
      }
    }

    function ping() {
      lastPing = Date.now();
    }

    function updateToken(nextToken) {
      if (typeof nextToken === 'string' && nextToken) {
        activeToken = nextToken;
      }
    }

    let picking = false;
    let prevRootCursor = '';
    let onPickMove = null;
    let onPickClick = null;
    let onPickKey = null;

    function resolvePickTarget(clientX, clientY) {
      let doc = document;
      let x = clientX;
      let y = clientY;
      let offsetX = 0;
      let offsetY = 0;
      let hit = null;
      for (let depth = 0; depth < 8; depth++) {
        let cur = null;
        try { cur = doc.elementFromPoint(x, y); } catch { break; }
        if (!cur || cur === host || cur.id === HOST_ID) break;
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
      return { hit, offsetX, offsetY };
    }

    function buildPickSelector(node) {
      if (!node || node.nodeType !== 1) return '';
      const esc = (s) => String(s || '').replace(/\\/g, '\\\\').replace(/"/g, '\\"');
      const id = node.id && /^[a-zA-Z_][a-zA-Z0-9_-]{0,48}$/.test(node.id) ? node.id : '';
      if (id) return `#${id}`;
      const tid = node.getAttribute && (node.getAttribute('data-testid') || node.getAttribute('data-test'));
      if (tid && tid.length <= 64) return `[data-testid="${esc(tid)}"]`;
      const nTag = String(node.tagName || '').toLowerCase();
      const aria = node.getAttribute && node.getAttribute('aria-label');
      if (aria && aria.length <= 48) return `${nTag}[aria-label="${esc(aria)}"]`;
      const parts = [];
      let cur = node;
      for (let i = 0; i < 4 && cur && cur.nodeType === 1; i++) {
        const t = String(cur.tagName || '').toLowerCase();
        if (t === 'html' || t === 'body') { parts.unshift(t); break; }
        const cid = cur.id && /^[a-zA-Z_][a-zA-Z0-9_-]{0,48}$/.test(cur.id) ? cur.id : '';
        if (cid) { parts.unshift(`#${cid}`); break; }
        const parent = cur.parentElement;
        if (parent) {
          const siblings = Array.from(parent.children).filter((c) => c.tagName === cur.tagName);
          if (siblings.length > 1) parts.unshift(`${t}:nth-of-type(${siblings.indexOf(cur) + 1})`);
          else parts.unshift(t);
        } else {
          parts.unshift(t);
        }
        cur = parent;
      }
      return parts.join(' > ');
    }

    function cancelPicker() {
      if (!picking) return false;
      picking = false;
      root.setAttribute('data-picking', '0');
      pickBox.style.display = 'none';
      pickTip.style.display = 'none';
      try { rootEl.style.cursor = prevRootCursor; } catch (_) {}
      if (onPickMove) window.removeEventListener('mousemove', onPickMove, true);
      if (onPickClick) window.removeEventListener('click', onPickClick, true);
      if (onPickKey) window.removeEventListener('keydown', onPickKey, true);
      onPickMove = onPickClick = onPickKey = null;
      if (root.getAttribute('data-takeover') === '1') {
        statusLabel.textContent = 'Take Over';
      } else {
        statusLabel.textContent = 'Modex in control';
      }
      return true;
    }

    function startPicker(token) {
      if (!mounted) return false;
      if (typeof token === 'string' && token) activeToken = token;
      lastPing = Date.now();
      cancelPicker();
      picking = true;
      root.setAttribute('data-picking', '1');
      statusLabel.textContent = 'Click an element (Esc to cancel)';
      try {
        prevRootCursor = rootEl.style.cursor || '';
        rootEl.style.cursor = 'crosshair';
      } catch (_) {}
      onPickMove = (ev) => {
        if (!picking) return;
        lastPing = Date.now();
        const found = resolvePickTarget(ev.clientX, ev.clientY);
        const el = found.hit;
        if (!el || !el.getBoundingClientRect) {
          pickBox.style.display = 'none';
          pickTip.style.display = 'none';
          return;
        }
        const rect = el.getBoundingClientRect();
        const left = Math.round((rect.left || 0) + found.offsetX);
        const top = Math.round((rect.top || 0) + found.offsetY);
        const width = Math.max(1, Math.round(rect.width || 1));
        const height = Math.max(1, Math.round(rect.height || 1));
        pickBox.style.display = 'block';
        pickBox.style.left = `${left}px`;
        pickBox.style.top = `${top}px`;
        pickBox.style.width = `${width}px`;
        pickBox.style.height = `${height}px`;
        const sel = buildPickSelector(el) || String(el.tagName || '').toLowerCase();
        pickTip.style.display = 'block';
        pickTip.textContent = `${sel.slice(0, 40)} · ${width}×${height}`;
        const tipTop = top >= 30 ? top - 26 : Math.min((window.innerHeight || 720) - 28, top + height + 6);
        const tipLeft = Math.max(8, Math.min((window.innerWidth || 1280) - 220, left));
        pickTip.style.left = `${tipLeft}px`;
        pickTip.style.top = `${tipTop}px`;
      };
      onPickKey = (ev) => {
        if (!picking) return;
        if (ev.key === 'Escape') {
          ev.preventDefault();
          ev.stopPropagation();
          cancelPicker();
        }
      };
      onPickClick = (ev) => {
        if (!picking) return;
        if (ev.target === host || (host.contains && host.contains(ev.target))) {
          return;
        }
        ev.preventDefault();
        ev.stopPropagation();
        if (typeof ev.stopImmediatePropagation === 'function') ev.stopImmediatePropagation();
        const found = resolvePickTarget(ev.clientX, ev.clientY);
        const el = found.hit;
        const tokenToSend = activeToken;
        cancelPicker();
        if (!el || el.nodeType !== 1) return;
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
        const rect = el.getBoundingClientRect ? el.getBoundingClientRect() : { left: ev.clientX, top: ev.clientY, width: 1, height: 1 };
        const rawName = (el.getAttribute && (el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('title') || el.getAttribute('alt') || el.getAttribute('name'))) || '';
        const textSrc = isSensitive ? '' : String(el.innerText || el.textContent || (tag === 'input' ? (el.value || '') : '')).replace(/\s+/g, ' ').trim();
        const payload = {
          token: tokenToSend,
          tag,
          role,
          name: (isSensitive ? String(rawName || el.id || '') : String(rawName || textSrc || el.id || '')).replace(/\s+/g, ' ').trim().slice(0, 120),
          selector: String(buildPickSelector(el) || tag).slice(0, 240),
          text_excerpt: isSensitive ? '' : textSrc.slice(0, 160),
          px: Math.max(0, Math.round((rect.left || 0) + found.offsetX)),
          py: Math.max(0, Math.round((rect.top || 0) + found.offsetY)),
          pw: Math.max(1, Math.round(rect.width || 1)),
          ph: Math.max(1, Math.round(rect.height || 1)),
          vw: Math.max(1, Math.round(window.innerWidth || document.documentElement.clientWidth || 1280)),
          vh: Math.max(1, Math.round(window.innerHeight || document.documentElement.clientHeight || 720)),
        };
        try {
          const fn = globalScope[PICK_BINDING];
          if (typeof fn === 'function') fn(JSON.stringify(payload));
        } catch (_) {}
      };
      window.addEventListener('mousemove', onPickMove, true);
      window.addEventListener('click', onPickClick, true);
      window.addEventListener('keydown', onPickKey, true);
      return true;
    }

    function unmount() {
      if (!mounted) return;
      cancelPicker();
      mounted = false;
      if (busyTimer) clearTimeout(busyTimer);
      if (tagTimer) clearTimeout(tagTimer);
      if (cursorTimer) clearTimeout(cursorTimer);
      if (dockShiftTimer) clearTimeout(dockShiftTimer);
      if (passThroughTimer) clearTimeout(passThroughTimer);
      if (watchdogTimer) clearInterval(watchdogTimer);
      busyTimer = tagTimer = cursorTimer = dockShiftTimer = passThroughTimer = watchdogTimer = null;
      if (globalScope[GLOBAL_KEY] === api) {
        try { delete globalScope[GLOBAL_KEY]; } catch (_) { globalScope[GLOBAL_KEY] = undefined; }
      }
      if (host.parentNode) {
        host.parentNode.removeChild(host);
      }
    }

    stopBtn.addEventListener('click', (ev) => {
      ev.preventDefault();
      ev.stopPropagation();
      const tokenToSend = activeToken;
      unmount();
      try {
        const fn = globalScope[STOP_BINDING];
        if (typeof fn === 'function') {
          fn(tokenToSend);
        }
      } catch (_) {}
    });

    watchdogTimer = setInterval(() => {
      if (!mounted) return;
      if (Date.now() - lastPing > WATCHDOG_MS) {
        root.classList.add('mx-leaving');
        setTimeout(() => unmount(), 190);
      }
    }, WATCHDOG_TICK_MS);

    const api = { version: OVERLAY_VERSION, handle, ping, unmount, updateToken, prepareInput, setCaptureHidden, setTakeover, startPicker, cancelPicker };
    globalScope[GLOBAL_KEY] = api;
  }

  const RUNTIME_SRC = mountOverlayRuntime.toString();

  function buildOverlayMountScript(token) {
    return `(${RUNTIME_SRC})(${JSON.stringify(String(token || ''))});`;
  }

  function buildOverlayEventScript(evt) {
    return `window.__modexOverlay&&window.__modexOverlay.handle(${JSON.stringify(evt || {})});`;
  }

  function buildOverlayPingScript() {
    return 'window.__modexOverlay&&window.__modexOverlay.ping();';
  }

  function buildOverlayUnmountScript() {
    return 'window.__modexOverlay&&window.__modexOverlay.unmount();';
  }

  function buildOverlayPrepareInputScript(x, y) {
    return `window.__modexOverlay&&window.__modexOverlay.prepareInput(${JSON.stringify(x)},${JSON.stringify(y)});`;
  }

  function buildOverlayCaptureHideScript(hidden) {
    return `window.__modexOverlay?window.__modexOverlay.setCaptureHidden(${hidden ? 'true' : 'false'}):true;`;
  }

  function buildOverlayTakeoverScript(active, reason) {
    return `window.__modexOverlay&&window.__modexOverlay.setTakeover(${active ? 'true' : 'false'},${JSON.stringify(String(reason || ''))});`;
  }

  function buildOverlayStartPickerScript(token) {
    return `window.__modexOverlay&&window.__modexOverlay.startPicker(${JSON.stringify(String(token || ''))});`;
  }

  function buildOverlayCancelPickerScript() {
    return 'window.__modexOverlay&&window.__modexOverlay.cancelPicker();';
  }

  globalScope.buildOverlayMountScript = buildOverlayMountScript;
  globalScope.buildOverlayEventScript = buildOverlayEventScript;
  globalScope.buildOverlayPingScript = buildOverlayPingScript;
  globalScope.buildOverlayUnmountScript = buildOverlayUnmountScript;
  globalScope.buildOverlayPrepareInputScript = buildOverlayPrepareInputScript;
  globalScope.buildOverlayCaptureHideScript = buildOverlayCaptureHideScript;
  globalScope.buildOverlayTakeoverScript = buildOverlayTakeoverScript;
  globalScope.buildOverlayStartPickerScript = buildOverlayStartPickerScript;
  globalScope.buildOverlayCancelPickerScript = buildOverlayCancelPickerScript;

  if (typeof module !== 'undefined' && module.exports) {
    module.exports = {
      buildOverlayMountScript,
      buildOverlayEventScript,
      buildOverlayPingScript,
      buildOverlayUnmountScript,
      buildOverlayPrepareInputScript,
      buildOverlayCaptureHideScript,
      buildOverlayTakeoverScript,
      buildOverlayStartPickerScript,
      buildOverlayCancelPickerScript,
    };
  }
})(typeof self !== 'undefined' ? self : globalThis);
