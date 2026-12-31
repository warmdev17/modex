import { useEffect, useRef, useState } from 'react';
import {
  Clipboard,
  Crosshair,
  Globe,
  Hand,
  Keyboard,
  Maximize2,
  Minimize2,
  Monitor,
  OctagonX,
  Play,
  Plus,
  Power,
  Send,
  Settings,
  Square,
  Terminal,
  X,
} from 'lucide-react';
import type { Dict } from '../i18n/strings';
import { BrowserBrandIcon } from './icons/BrandIcons';
import {
  browserBrandLabel,
  COMPUTER_QUICK_KEYS,
  isBrowserTabStreamable,
  mapClientPointToNorm,
  normalizeExtensionTabCloseAction,
  shouldShowBrowserTabCloseButton,
  type ComputerUseAction,
  type ComputerUseFrame,
  type ComputerUseInputRequest,
  type ComputerUseStatus,
  type ComputerViewSource,
} from '../lib/computerUse';

interface ComputerViewPaneProps {
  t: Dict;
  open: boolean;
  connected: boolean;
  widthPct: number;
  maximized: boolean;
  status: ComputerUseStatus | null;
  frame: ComputerUseFrame | null;
  recentActions?: ComputerUseAction[];
  busy: boolean;
  error: string;
  browserTakeover?: boolean;
  pickingElement?: boolean;
  onStartSandbox: () => Promise<unknown>;
  onStopSandbox: () => Promise<unknown>;
  onLaunchApp: (req: { preset: 'browser' | 'terminal'; url?: string }) => Promise<unknown>;
  onSetTakeover: (active: boolean) => Promise<unknown>;
  onPanicStop: (terminate: boolean) => Promise<unknown>;
  onSendInput: (req: ComputerUseInputRequest) => Promise<unknown>;
  onClipboardGet: () => Promise<string>;
  onClipboardSet: (text: string) => Promise<boolean>;
  onStartInternalBrowser?: (url?: string) => Promise<unknown>;
  onStopInternalBrowser?: () => Promise<unknown>;
  onOpenBrowserTab?: (source: 'extension' | 'internal' | '', url?: string) => Promise<unknown>;
  onSelectBrowserTab?: (tabId: string) => Promise<unknown>;
  onAttachBrowserTab?: (tabId: string) => Promise<unknown>;
  onNavigateBrowserTab?: (url: string, tabId?: string) => Promise<unknown>;
  onCloseBrowserTab?: (tabId: string) => Promise<unknown>;
  onSetViewSource?: (source: ComputerViewSource, tabId?: string) => Promise<unknown>;
  onPickElement?: (nx: number, ny: number, tabId?: string) => Promise<unknown>;
  onOpenSettings: () => void;
  onToggleMaximize: () => void;
  onClosePane: () => void;
}

export function ComputerViewPane({
  t,
  open,
  connected,
  widthPct,
  maximized,
  status,
  frame,
  busy,
  error,
  browserTakeover = false,
  pickingElement = false,
  onStartSandbox,
  onStopSandbox,
  onLaunchApp,
  onSetTakeover,
  onPanicStop,
  onSendInput,
  onClipboardGet,
  onClipboardSet,
  onStartInternalBrowser,
  onStopInternalBrowser,
  onOpenBrowserTab,
  onSelectBrowserTab,
  onAttachBrowserTab,
  onNavigateBrowserTab,
  onCloseBrowserTab,
  onSetViewSource,
  onPickElement,
  onOpenSettings,
  onToggleMaximize,
  onClosePane,
}: ComputerViewPaneProps) {
  const [url, setUrl] = useState('');
  const [zoom, setZoom] = useState<'fit' | '100' | '150'>('fit');
  const [showKeyboard, setShowKeyboard] = useState(false);
  const [showClipboard, setShowClipboard] = useState(false);
  const [typeText, setTypeText] = useState('');
  const [clipText, setClipText] = useState('');
  const [clickRing, setClickRing] = useState<{ x: number; y: number; key: number } | null>(null);
  const [hint, setHint] = useState('');
  const [pickMode, setPickMode] = useState(false);
  const imgRef = useRef<HTMLImageElement | null>(null);
  const ringSeqRef = useRef(1);

  const browser = status?.browser;
  const viewSource: ComputerViewSource = browser?.view_source === 'browser' ? 'browser' : 'sandbox';
  const tabs = browser?.tabs ?? [];
  const activeTab = tabs.find((tb) => tb.id === browser?.active_tab_id) ?? tabs[0] ?? null;

  useEffect(() => {
    if (viewSource === 'browser' && activeTab?.url) {
      setUrl(activeTab.url);
    }
    setPickMode(false);
  }, [viewSource, activeTab?.id, activeTab?.url, open]);

  useEffect(() => {
    if (!clickRing) return;
    const id = window.setTimeout(() => setClickRing(null), 500);
    return () => window.clearTimeout(id);
  }, [clickRing]);

  useEffect(() => {
    if (!hint) return;
    const id = window.setTimeout(() => setHint(''), 2000);
    return () => window.clearTimeout(id);
  }, [hint]);

  if (!open) return null;

  const enabled = Boolean(status?.config.enabled);
  const session = status?.session;
  const sessionState = session?.state ?? 'stopped';
  const isBrowserMode = viewSource === 'browser';
  const extTabCloseAction = normalizeExtensionTabCloseAction(status?.config.extension_tab_close_action);
  const hasBrowserLive = Boolean(browser?.internal_running || (browser?.extension_connected && tabs.length > 0));
  const isLive = isBrowserMode ? hasBrowserLive : Boolean(session && sessionState !== 'stopped');
  const isTakeover = isBrowserMode ? Boolean(browserTakeover || sessionState === 'takeover') : sessionState === 'takeover';
  const isFrozen = isBrowserMode ? Boolean(browser?.frozen) : sessionState === 'frozen';

  const stateLabel = isBrowserMode
    ? isTakeover
      ? t.computerStateTakeover
      : hasBrowserLive
        ? t.computerStateRunning
        : t.computerStateStopped
    : sessionState === 'running'
      ? t.computerStateRunning
      : sessionState === 'takeover'
        ? t.computerStateTakeover
        : sessionState === 'frozen'
          ? t.computerStateFrozen
          : t.computerStateStopped;

  const sendPointer = (
    e: React.MouseEvent<HTMLImageElement>,
    kind: 'click' | 'double_click' | 'right_click',
  ) => {
    const img = imgRef.current;
    if (!img) return;
    if (kind === 'click' && pickMode && isBrowserMode && onPickElement) {
      const rect = img.getBoundingClientRect();
      const norm = mapClientPointToNorm(e.clientX - rect.left, e.clientY - rect.top, rect.width, rect.height);
      if (!norm) return;
      setClickRing({ x: norm.x / 10, y: norm.y / 10, key: ringSeqRef.current++ });
      setPickMode(false);
      void onPickElement(norm.x, norm.y, activeTab?.id);
      return;
    }
    if (!isTakeover) {
      setHint(t.computerTakeOverHint);
      return;
    }
    const rect = img.getBoundingClientRect();
    const norm = mapClientPointToNorm(e.clientX - rect.left, e.clientY - rect.top, rect.width, rect.height);
    if (!norm) return;
    setClickRing({ x: norm.x / 10, y: norm.y / 10, key: ringSeqRef.current++ });
    void onSendInput({
      kind,
      x: norm.x,
      y: norm.y,
      button: kind === 'right_click' ? 'right' : 'left',
      count: kind === 'double_click' ? 2 : 1,
    });
  };

  const handleWheel = (e: React.WheelEvent<HTMLImageElement>) => {
    if (!isTakeover) return;
    const img = imgRef.current;
    if (!img) return;
    const rect = img.getBoundingClientRect();
    const norm = mapClientPointToNorm(e.clientX - rect.left, e.clientY - rect.top, rect.width, rect.height);
    if (!norm) return;
    const dy = e.deltaY === 0 ? 0 : e.deltaY > 0 ? 3 : -3;
    const dx = e.deltaX === 0 ? 0 : e.deltaX > 0 ? 2 : -2;
    void onSendInput({ kind: 'scroll', x: norm.x, y: norm.y, delta_x: dx, delta_y: dy });
  };

  const submitText = () => {
    if (!typeText || !isTakeover) return;
    const txt = typeText;
    setTypeText('');
    void onSendInput({ kind: 'type', text: txt });
  };

  const submitUrl = () => {
    const target = url.trim();
    if (!target) return;
    if (isBrowserMode) {
      if (activeTab && onNavigateBrowserTab) {
        void onNavigateBrowserTab(target, activeTab.id);
      } else if (onStartInternalBrowser) {
        void onStartInternalBrowser(target);
      }
      return;
    }
    void onLaunchApp({ preset: 'browser', url: target });
  };

  const zoomClass = zoom === 'fit' ? 'fit' : zoom === '100' ? 'z100' : 'z150';

  return (
    <section
      className={`mx-computer-pane${maximized ? ' maximized' : ''}`}
      style={maximized ? undefined : { width: `${widthPct}%`, flex: `0 0 ${widthPct}%` }}
      aria-label={t.computerViewTitle}
    >
      <header className="mx-computer-head">
        <div className="mx-computer-head-left">
          {isBrowserMode ? (
            <Globe size={16} style={{ color: isTakeover ? 'var(--mx-warn)' : isLive ? 'var(--mx-accent)' : 'var(--mx-subtext)' }} />
          ) : (
            <Monitor size={16} style={{ color: isTakeover ? 'var(--mx-warn)' : isLive ? 'var(--mx-accent)' : 'var(--mx-subtext)' }} />
          )}
          <span style={{ fontWeight: 600, fontSize: 13.5 }}>{t.computerViewTitle}</span>
          <span className={`mx-pill mx-computer-state state-${isTakeover ? 'takeover' : isFrozen ? 'frozen' : isLive ? 'running' : 'stopped'}`}>
            {stateLabel}
          </span>
          {onSetViewSource && (
            <div className="mx-computer-source-switch" role="tablist" aria-label="View source">
              <button
                type="button"
                role="tab"
                aria-selected={isBrowserMode}
                className={`mx-computer-source-btn${isBrowserMode ? ' active' : ''}`}
                onClick={() => void onSetViewSource('browser', activeTab?.id)}
              >
                {t.computerSourceBrowser}
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={!isBrowserMode}
                className={`mx-computer-source-btn${!isBrowserMode ? ' active' : ''}`}
                onClick={() => void onSetViewSource('sandbox')}
              >
                {t.computerSourceDesktop}
              </button>
            </div>
          )}
        </div>
        <div className="mx-computer-head-actions">
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onOpenSettings}
            title={t.settings}
            aria-label={t.computerUseTab}
          >
            <Settings size={15} />
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onToggleMaximize}
            title={maximized ? t.close : 'Maximize'}
            aria-label={maximized ? 'Restore computer view' : 'Maximize computer view'}
          >
            {maximized ? <Minimize2 size={15} /> : <Maximize2 size={15} />}
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            onClick={onClosePane}
            title={t.close}
            aria-label={t.close}
          >
            <X size={15} />
          </button>
        </div>
      </header>

      {enabled && isBrowserMode && tabs.length > 0 && (
        <div className="mx-computer-tabstrip" role="tablist" aria-label={t.computerBrowserTabGroup}>
          {tabs.map((tab) => {
            const isSel = tab.id === activeTab?.id;
            return (
              <div
                key={tab.id}
                role="tab"
                aria-selected={isSel}
                className={`mx-computer-tab${isSel ? ' active' : ''}`}
                onClick={() => onSelectBrowserTab && void onSelectBrowserTab(tab.id)}
                title={`${tab.marker} · ${tab.url}`}
              >
                <BrowserBrandIcon
                  brand={tab.brand || (tab.source === 'extension' ? 'chrome' : 'internal')}
                  size={13}
                />
                <span className="mx-computer-tab-title" aria-label={`${browserBrandLabel(tab.brand, tab.source)}: ${tab.title || tab.url || tab.slug}`}>
                  {tab.title || tab.url || tab.slug}
                </span>
                {onCloseBrowserTab && shouldShowBrowserTabCloseButton(tab, extTabCloseAction) && (() => {
                  const isDetach = tab.source === 'extension' && extTabCloseAction === 'detach';
                  const closeLabel = `${isDetach ? t.computerTabStopSharing : t.computerTabClose} ${tab.slug}`;
                  return (
                    <button
                      type="button"
                      className="mx-computer-tab-close"
                      aria-label={closeLabel}
                      title={closeLabel}
                      onClick={(e) => {
                        e.stopPropagation();
                        void onCloseBrowserTab(tab.id);
                      }}
                    >
                      <X size={11} />
                    </button>
                  );
                })()}
              </div>
            );
          })}
          {onOpenBrowserTab && (
            <button
              type="button"
              className="mx-btn mx-btn-icon"
              style={{ width: 26, height: 26 }}
              aria-label={t.computerBrowserNewTab}
              title={t.computerBrowserNewTab}
              onClick={() => void onOpenBrowserTab('', 'about:blank')}
            >
              <Plus size={13} />
            </button>
          )}
        </div>
      )}

      {enabled && isLive && (
        <div className="mx-computer-launchbar">
          <input
            type="text"
            className="mx-input"
            placeholder={t.computerLaunchUrlPlaceholder}
            aria-label={t.computerLaunchUrlPlaceholder}
            value={url}
            onChange={(e) => setUrl(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter') submitUrl();
            }}
          />
          {isBrowserMode ? (
            <button
              type="button"
              className="mx-btn mx-btn-sm"
              disabled={busy || !connected || !url.trim()}
              onClick={submitUrl}
            >
              <Globe size={13} />
              <span>{t.computerBrowserGo}</span>
            </button>
          ) : (
            <>
              <button
                type="button"
                className="mx-btn mx-btn-sm"
                disabled={busy || !connected || isFrozen}
                onClick={() => void onLaunchApp({ preset: 'browser', url: url.trim() || undefined })}
              >
                <Globe size={13} />
                <span>{t.computerLaunchBrowser}</span>
              </button>
              <button
                type="button"
                className="mx-btn mx-btn-sm"
                disabled={busy || !connected || isFrozen}
                onClick={() => void onLaunchApp({ preset: 'terminal' })}
              >
                <Terminal size={13} />
                <span>{t.computerLaunchTerminal}</span>
              </button>
            </>
          )}
          <select
            className="mx-input"
            style={{ width: 78 }}
            aria-label="Zoom"
            value={zoom}
            onChange={(e) => setZoom(e.target.value as 'fit' | '100' | '150')}
          >
            <option value="fit">Fit</option>
            <option value="100">100%</option>
            <option value="150">150%</option>
          </select>
        </div>
      )}

      {error && (
        <div className="mx-callout err" style={{ margin: '0 12px 6px', fontSize: 12 }}>
          {error}
        </div>
      )}

      <div className="mx-computer-stage">
        {!enabled ? (
          <div className="mx-computer-empty">
            <Monitor size={34} style={{ color: 'var(--mx-subtext)', opacity: 0.6 }} />
            <div style={{ fontWeight: 600 }}>{t.computerUseDisabledTitle}</div>
            <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)', maxWidth: 340, textAlign: 'center' }}>
              {t.computerUseDisabledDesc}
            </div>
            <button type="button" className="mx-btn mx-btn-primary" onClick={onOpenSettings}>
              <Settings size={14} />
              <span>{t.computerUseTab}</span>
            </button>
          </div>
        ) : !isLive ? (
          <div className="mx-computer-empty">
            {isBrowserMode ? (
              <>
                <Globe size={34} style={{ color: 'var(--mx-accent)', opacity: 0.85 }} />
                <div style={{ fontWeight: 600 }}>{t.computerBrowserNoTabs}</div>
                <div style={{ fontSize: 12, color: 'var(--mx-subtext)', maxWidth: 360, textAlign: 'center' }}>
                  {t.computerBrowserExtHint}
                </div>
                {onStartInternalBrowser && (
                  <button
                    type="button"
                    className="mx-btn mx-btn-primary"
                    disabled={busy || !connected}
                    onClick={() => void onStartInternalBrowser(url.trim() || undefined)}
                  >
                    <Play size={14} />
                    <span>{t.computerBrowserStart}</span>
                  </button>
                )}
              </>
            ) : (
              <>
                <Monitor size={34} style={{ color: 'var(--mx-accent)', opacity: 0.85 }} />
                <div style={{ fontWeight: 600 }}>{t.computerStateStopped}</div>
                <button
                  type="button"
                  className="mx-btn mx-btn-primary"
                  disabled={busy || !connected}
                  onClick={() => void onStartSandbox()}
                >
                  <Play size={14} />
                  <span>{t.computerStartSandbox}</span>
                </button>
              </>
            )}
          </div>
        ) : isBrowserMode && activeTab && (!isBrowserTabStreamable(activeTab) || Boolean(browser?.frozen)) && !frame?.data_base64 ? (
          <div className="mx-computer-empty">
            <Globe size={34} style={{ color: 'var(--mx-accent)', opacity: 0.85 }} />
            <div style={{ fontWeight: 600 }}>{t.computerBrowserTabNotSharedTitle}</div>
            <div style={{ fontSize: 12, color: 'var(--mx-subtext)', maxWidth: 360, textAlign: 'center' }}>
              {t.computerBrowserTabNotSharedDesc}
            </div>
            {onAttachBrowserTab && (
              <button
                type="button"
                className="mx-btn mx-btn-primary"
                disabled={busy || !connected}
                onClick={() => void onAttachBrowserTab(activeTab.id)}
              >
                <Play size={14} />
                <span>{t.computerBrowserShareAndView}</span>
              </button>
            )}
          </div>
        ) : frame?.data_base64 ? (
          <div className={`mx-computer-canvas-scroll ${zoomClass}`}>
            <div className="mx-computer-canvas-wrap">
              <img
                ref={imgRef}
                src={`data:${frame.mime_type || 'image/jpeg'};base64,${frame.data_base64}`}
                alt={t.computerViewTitle}
                className={`mx-computer-img ${isTakeover ? 'is-interactive' : ''} ${pickMode && isBrowserMode ? 'is-picking' : ''}`}
                draggable={false}
                onClick={(e) => sendPointer(e, 'click')}
                onDoubleClick={(e) => sendPointer(e, 'double_click')}
                onContextMenu={(e) => {
                  e.preventDefault();
                  sendPointer(e, 'right_click');
                }}
                onWheel={handleWheel}
              />
              {clickRing && (
                <span
                  key={clickRing.key}
                  className="mx-computer-click-ring"
                  style={{ left: `${clickRing.x}%`, top: `${clickRing.y}%` }}
                  aria-hidden="true"
                />
              )}
              {(pickMode && isBrowserMode) || pickingElement ? (
                <div className="mx-computer-hint">
                  {pickingElement ? t.computerPickingElement : t.computerPickElementHint}
                </div>
              ) : hint ? (
                <div className="mx-computer-hint">{hint}</div>
              ) : null}
              {!hint && !isBrowserMode && isLive && !isFrozen && (!session?.apps || session.apps.length === 0) && (
                <div className="mx-computer-hint">
                  Sandbox ready — click {t.computerLaunchBrowser} or {t.computerLaunchTerminal} above
                </div>
              )}
            </div>
          </div>
        ) : (
          <div className="mx-computer-empty">
            <Monitor size={30} style={{ color: 'var(--mx-subtext)', opacity: 0.65 }} />
            <span style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.computerWatching}…</span>
          </div>
        )}
      </div>

      {isLive && showKeyboard && (
        <div className="mx-computer-subbar">
          <div className="mx-computer-key-row">
            {COMPUTER_QUICK_KEYS.map((k) => (
              <button
                key={k.keys}
                type="button"
                className="mx-btn mx-btn-sm"
                disabled={!isTakeover}
                onClick={() => void onSendInput({ kind: 'key', keys: k.keys })}
              >
                {k.label}
              </button>
            ))}
          </div>
          <div style={{ display: 'flex', gap: 6 }}>
            <input
              type="text"
              className="mx-input"
              placeholder={t.computerTypePlaceholder}
              aria-label={t.computerTypePlaceholder}
              value={typeText}
              disabled={!isTakeover}
              onChange={(e) => setTypeText(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') submitText();
              }}
            />
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              disabled={!isTakeover || !typeText}
              aria-label={t.send}
              onClick={submitText}
            >
              <Send size={13} />
            </button>
          </div>
        </div>
      )}

      {isLive && !isBrowserMode && showClipboard && (
        <div className="mx-computer-subbar">
          <div style={{ display: 'flex', gap: 6, alignItems: 'center' }}>
            <input
              type="text"
              className="mx-input"
              placeholder={t.computerClipboard}
              aria-label={t.computerClipboard}
              value={clipText}
              onChange={(e) => setClipText(e.target.value)}
            />
            <button
              type="button"
              className="mx-btn mx-btn-sm"
              onClick={() => {
                void onClipboardGet().then((txt) => setClipText(txt));
              }}
            >
              {t.computerClipboardCopy}
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-primary"
              onClick={() => void onClipboardSet(clipText)}
            >
              {t.computerClipboardPaste}
            </button>
          </div>
        </div>
      )}

      {isLive && (
        <footer className="mx-computer-dock">
          <button
            type="button"
            className={`mx-btn mx-btn-sm ${isTakeover ? 'mx-btn-primary' : ''}`}
            disabled={busy || !connected || isFrozen}
            onClick={() => void onSetTakeover(!isTakeover)}
          >
            <Hand size={13} />
            <span>{isTakeover ? t.computerHandBack : t.computerTakeOver}</span>
          </button>
          {isBrowserMode && onPickElement && (
            <button
              type="button"
              className={`mx-btn mx-btn-sm ${pickMode ? 'mx-btn-primary' : ''}`}
              aria-pressed={pickMode}
              disabled={!connected || pickingElement || !isLive}
              onClick={() => setPickMode((v) => !v)}
            >
              <Crosshair size={13} />
              <span>{pickingElement ? t.computerPickingElement : t.computerPickElement}</span>
            </button>
          )}
          <button
            type="button"
            className={`mx-btn mx-btn-sm ${showKeyboard ? 'mx-btn-outlined' : ''}`}
            aria-pressed={showKeyboard}
            onClick={() => setShowKeyboard((v) => !v)}
          >
            <Keyboard size={13} />
            <span>{t.computerKeyboard}</span>
          </button>
          {!isBrowserMode && (
            <button
              type="button"
              className={`mx-btn mx-btn-sm ${showClipboard ? 'mx-btn-outlined' : ''}`}
              aria-pressed={showClipboard}
              onClick={() => setShowClipboard((v) => !v)}
            >
              <Clipboard size={13} />
              <span>{t.computerClipboard}</span>
            </button>
          )}
          <div style={{ marginLeft: 'auto', display: 'flex', gap: 6 }}>
            <button
              type="button"
              className="mx-btn mx-btn-sm mx-btn-danger"
              disabled={busy || !connected}
              onClick={() => void onPanicStop(isBrowserMode && !session)}
            >
              <OctagonX size={13} />
              <span>{t.computerPanicStop}</span>
            </button>
            <button
              type="button"
              className="mx-btn mx-btn-sm"
              disabled={busy || !connected}
              aria-label={isBrowserMode ? t.computerBrowserStop : t.computerPanicTerminate}
              title={isBrowserMode ? t.computerBrowserStop : t.computerPanicTerminate}
              onClick={() => {
                if (isBrowserMode && onStopInternalBrowser) {
                  void onStopInternalBrowser();
                } else {
                  void onStopSandbox();
                }
              }}
            >
              {isFrozen ? <Power size={13} /> : <Square size={13} />}
              <span>{isBrowserMode ? t.computerBrowserStop : t.computerPanicTerminate}</span>
            </button>
          </div>
        </footer>
      )}
    </section>
  );
}
