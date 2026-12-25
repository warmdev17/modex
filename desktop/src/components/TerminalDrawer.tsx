import { useCallback, useEffect, useRef, useState } from 'react';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import '@xterm/xterm/css/xterm.css';
import { ChatGlyph } from './icons/ChatGlyph';
import { Skeleton } from './Skeleton';
import { buildXtermTheme, resolveMonoFontStack } from '../theme/applyTheme';
import type { ModexPalette, SyntaxPalette } from '../theme/catalog';
import type { Dict } from '../i18n/strings';
import type { TermSession } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface TerminalDrawerProps {
  t: Dict;
  open: boolean;
  client: ModexWSClient | null;
  workspace: string;
  palette: ModexPalette;
  syntax: SyntaxPalette;
  fontSize?: number;
  fontFamily?: string;
  onClose: () => void;
  onToast: (msg: string, isError?: boolean) => void;
}

function decodeBase64Bytes(b64: string): Uint8Array {
  try {
    const bin = atob(b64);
    const out = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) {
      out[i] = bin.charCodeAt(i);
    }
    return out;
  } catch {
    return new Uint8Array(0);
  }
}

function encodeBase64Utf8(str: string): string {
  const bytes = new TextEncoder().encode(str);
  let bin = '';
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin);
}

export function TerminalDrawer({
  t,
  open,
  client,
  workspace,
  palette,
  syntax,
  fontSize = 13,
  fontFamily = resolveMonoFontStack('jetbrains-mono'),
  onClose,
  onToast,
}: TerminalDrawerProps) {
  const [terms, setTerms] = useState<TermSession[]>([]);
  const [activeTermId, setActiveTermId] = useState('');
  const [height, setHeight] = useState(250);
  const [loadingList, setLoadingList] = useState(false);
  const [creating, setCreating] = useState(false);

  const containerRef = useRef<HTMLDivElement | null>(null);
  const xtermRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const offsetsRef = useRef<Record<string, number>>({});
  const hydratingRef = useRef<Record<string, boolean>>({});
  const queuedChunksRef = useRef<Record<string, Array<{ b64: string; nextOff?: number }>>>({});
  const dragCleanupRef = useRef<(() => void) | null>(null);
  const activeIdRef = useRef('');
  activeIdRef.current = activeTermId;

  useEffect(() => {
    return () => {
      dragCleanupRef.current?.();
    };
  }, []);

  const paletteRef = useRef(palette);
  const syntaxRef = useRef(syntax);
  const fontSizeRef = useRef(fontSize);
  const fontFamilyRef = useRef(fontFamily);
  paletteRef.current = palette;
  syntaxRef.current = syntax;
  fontSizeRef.current = fontSize;
  fontFamilyRef.current = fontFamily;

  const refreshList = useCallback(async () => {
    if (!client || !open) return;
    setLoadingList(true);
    try {
      const res = await client.call<Record<string, unknown>>('term/list', workspace ? { workspace } : {});
      const list = Array.isArray(res.terms) ? (res.terms as TermSession[]) : [];
      setTerms(list);
      setActiveTermId((cur) => (cur && list.some((x) => x.term_id === cur) ? cur : list[0]?.term_id ?? ''));
    } catch {
      // Ignore transient offline error
    } finally {
      setLoadingList(false);
    }
  }, [client, open, workspace]);

  useEffect(() => {
    if (open) void refreshList();
  }, [open, refreshList]);

  // Listen for live ephemeral term/output & term/exited events
  useEffect(() => {
    if (!client || !open) return;
    return client.onEvent((ev) => {
      if (ev.event === 'term/output') {
        const tid = String(ev.params.term_id ?? '');
        const b64 = String(ev.params.data_b64 ?? '');
        const nextOff = typeof ev.params.next_offset === 'number' ? ev.params.next_offset : undefined;
        if (!tid || !b64) return;
        if (hydratingRef.current[tid]) {
          const q = queuedChunksRef.current[tid] ?? (queuedChunksRef.current[tid] = []);
          q.push({ b64, nextOff });
          return;
        }
        const prevOff = offsetsRef.current[tid] ?? 0;
        if (nextOff !== undefined) {
          if (nextOff <= prevOff) return;
          offsetsRef.current[tid] = nextOff;
        }
        if (tid === activeIdRef.current && xtermRef.current) {
          const bytes = decodeBase64Bytes(b64);
          if (bytes.length > 0) xtermRef.current.write(bytes);
        }
      } else if (ev.event === 'term/exited') {
        const tid = String(ev.params.term_id ?? '');
        const code = typeof ev.params.exit_code === 'number' ? ev.params.exit_code : null;
        setTerms((prev) => prev.map((x) => (x.term_id === tid ? { ...x, status: 'exited', exit_code: code } : x)));
      }
    });
  }, [client, open]);

  // Create/destroy xterm instance when drawer opens or activeTermId changes
  useEffect(() => {
    if (!open || !activeTermId || !client || !containerRef.current) return;

    const term = new Terminal({
      cursorBlink: true,
      fontSize: fontSizeRef.current,
      fontFamily: fontFamilyRef.current,
      theme: buildXtermTheme(paletteRef.current, syntaxRef.current),
      convertEol: false,
      scrollback: 5000,
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(containerRef.current);
    fit.fit();
    xtermRef.current = term;
    fitRef.current = fit;

    const sendResize = () => {
      if (!client || !activeTermId) return;
      const cols = Math.max(20, term.cols);
      const rows = Math.max(5, term.rows);
      void client.call('term/resize', { term_id: activeTermId, cols, rows }).catch(() => undefined);
    };

    // Hydrate buffer from offset 0
    let disposed = false;
    hydratingRef.current[activeTermId] = true;
    queuedChunksRef.current[activeTermId] = [];
    offsetsRef.current[activeTermId] = 0;
    void client
      .call<Record<string, unknown>>('term/read', { term_id: activeTermId, offset: 0, limit: 262144 })
      .then((res) => {
        if (disposed || activeIdRef.current !== activeTermId) return;
        const b64 = typeof res.data_b64 === 'string' ? res.data_b64 : '';
        if (b64) {
          const bytes = decodeBase64Bytes(b64);
          if (bytes.length > 0) term.write(bytes);
        }
        let curOff = typeof res.next_offset === 'number' ? res.next_offset : 0;
        const queued = queuedChunksRef.current[activeTermId] ?? [];
        for (const chunk of queued) {
          if (chunk.nextOff !== undefined && chunk.nextOff <= curOff) continue;
          if (chunk.nextOff !== undefined) curOff = chunk.nextOff;
          const bytes = decodeBase64Bytes(chunk.b64);
          if (bytes.length > 0) term.write(bytes);
        }
        offsetsRef.current[activeTermId] = Math.max(offsetsRef.current[activeTermId] ?? 0, curOff);
        sendResize();
      })
      .catch(() => undefined)
      .finally(() => {
        if (!disposed) {
          hydratingRef.current[activeTermId] = false;
          queuedChunksRef.current[activeTermId] = [];
        }
      });

    const dataDisp = term.onData((data) => {
      if (!client || !activeTermId) return;
      void client
        .call('term/write', { term_id: activeTermId, data_b64: encodeBase64Utf8(data) })
        .catch(() => undefined);
    });

    const ro =
      typeof ResizeObserver !== 'undefined'
        ? new ResizeObserver(() => {
            try {
              fit.fit();
              sendResize();
            } catch {
              // Ignore teardown race
            }
          })
        : null;
    ro?.observe(containerRef.current);

    return () => {
      disposed = true;
      ro?.disconnect();
      dataDisp.dispose();
      xtermRef.current = null;
      fitRef.current = null;
      term.dispose();
    };
  }, [activeTermId, client, open]);

  // Live theme sync without tearing down PTY session
  useEffect(() => {
    if (xtermRef.current) {
      xtermRef.current.options.theme = buildXtermTheme(palette, syntax);
    }
  }, [palette, syntax]);

  // Live font family & size sync without tearing down PTY session
  useEffect(() => {
    const term = xtermRef.current;
    if (!term) return;
    term.options.fontSize = fontSize;
    term.options.fontFamily = fontFamily;
    try {
      fitRef.current?.fit();
      if (client && activeIdRef.current) {
        void client
          .call('term/resize', {
            term_id: activeIdRef.current,
            cols: Math.max(20, term.cols),
            rows: Math.max(5, term.rows),
          })
          .catch(() => undefined);
      }
    } catch {
      // Ignore fit race during teardown
    }
  }, [client, fontFamily, fontSize]);

  const createTerminal = async () => {
    if (!client || !workspace || creating) return;
    setCreating(true);
    try {
      const cols = Math.max(40, xtermRef.current?.cols ?? 100);
      const rows = Math.max(8, xtermRef.current?.rows ?? 16);
      const res = await client.call<Record<string, unknown>>('term/create', {
        cwd: workspace,
        cols,
        rows,
      });
      const created = res.term as TermSession | undefined;
      if (created?.term_id) {
        setTerms((prev) => [...prev, created]);
        setActiveTermId(created.term_id);
      } else {
        await refreshList();
      }
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed creating terminal', true);
    } finally {
      setCreating(false);
    }
  };

  const closeTerminal = async (termId: string) => {
    if (!client) return;
    try {
      await client.call('term/close', { term_id: termId });
      delete offsetsRef.current[termId];
      setTerms((prev) => {
        const next = prev.filter((x) => x.term_id !== termId);
        if (activeTermId === termId) {
          setActiveTermId(next[0]?.term_id ?? '');
        }
        return next;
      });
    } catch (err) {
      onToast(err instanceof Error ? err.message : 'Failed closing terminal', true);
    }
  };

  if (!open) return null;

  return (
    <section className="mx-term-drawer" style={{ height }} aria-label={t.terminal}>
      <div
        className="mx-term-resizer"
        onMouseDown={(e) => {
          e.preventDefault();
          dragCleanupRef.current?.();
          const startY = e.clientY;
          const startH = height;
          const onMove = (mv: MouseEvent) => {
            const delta = startY - mv.clientY;
            setHeight(Math.max(150, Math.min(540, startH + delta)));
          };
          const cleanup = () => {
            window.removeEventListener('mousemove', onMove);
            window.removeEventListener('mouseup', onUp);
            if (dragCleanupRef.current === cleanup) {
              dragCleanupRef.current = null;
            }
          };
          const onUp = () => {
            cleanup();
            fitRef.current?.fit();
          };
          dragCleanupRef.current = cleanup;
          window.addEventListener('mousemove', onMove);
          window.addEventListener('mouseup', onUp);
        }}
      />

      <div className="mx-term-bar">
        <div className="mx-term-tabs">
          <ChatGlyph name="terminal" size={14} style={{ color: 'var(--mx-accent)', marginRight: 4 }} />
          {loadingList && terms.length === 0 ? (
            <div aria-busy="true" aria-label="Loading terminals" style={{ display: 'inline-flex', alignItems: 'center', gap: 6 }}>
              <Skeleton width={76} height={22} radius={999} />
              <Skeleton width={64} height={22} radius={999} />
            </div>
          ) : terms.map((tm, idx) => (
            <div
              key={tm.term_id}
              className={`mx-term-tab ${tm.term_id === activeTermId ? 'active' : ''}`}
              role="tab"
              tabIndex={0}
              onClick={() => setActiveTermId(tm.term_id)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') setActiveTermId(tm.term_id);
              }}
            >
              <span className={`mx-dot ${tm.status === 'running' ? 'ok' : 'err'}`} />
              <span>{tm.title || `Shell ${idx + 1}`}</span>
              <button
                type="button"
                className="mx-btn mx-btn-icon"
                style={{ width: 16, height: 16 }}
                aria-label="Close shell"
                title="Close shell"
                onClick={(e) => {
                  e.stopPropagation();
                  void closeTerminal(tm.term_id);
                }}
              >
                <ChatGlyph name="delete" size={10} />
              </button>
            </div>
          ))}
          <button
            type="button"
            className="mx-btn mx-btn-sm"
            style={{ height: 24, padding: '0 7px', fontSize: 11.5 }}
            disabled={creating || !workspace}
            onClick={createTerminal}
          >
            <ChatGlyph name="attach" size={12} />
            <span>{t.newTerminal}</span>
          </button>
        </div>

        <button type="button" className="mx-btn mx-btn-icon" style={{ width: 26, height: 26 }} onClick={onClose} title={t.close} aria-label={t.close}>
          <ChatGlyph name="close" size={14} />
        </button>
      </div>

      {activeTermId ? (
        <div className="mx-term-viewport" ref={containerRef} />
      ) : loadingList ? (
        <div
          aria-busy="true"
          aria-label="Loading terminals"
          style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center', gap: 10 }}
        >
          <Skeleton width={220} height={14} radius={999} />
          <Skeleton width={120} height={28} radius={999} />
        </div>
      ) : (
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', justifyContent: 'center', gap: 10, color: 'var(--mx-subtext)', fontSize: 13 }}>
          <span>{t.noTerminals}</span>
          <button type="button" className="mx-btn mx-btn-sm mx-btn-primary" disabled={creating || !workspace} onClick={createTerminal}>
            <ChatGlyph name="attach" size={13} />
            <span>{t.newTerminal}</span>
          </button>
        </div>
      )}
    </section>
  );
}
