import { memo, useEffect, useLayoutEffect, useMemo, useRef } from 'react';
import { ArrowLeftRight, Columns2, Loader2, X } from 'lucide-react';
import { AgentIcon } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { ChatTranscript } from './ChatTranscript';
import { ModexSelect } from './ModexSelect';
import type { Dict } from '../i18n/strings';
import type { ParsedFileLink } from '../lib/fileLinks';
import type { AgentInfo, AttachmentItem, ChatMessage, DetailLevel, SessionItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';
import { useSecondaryPane, type SecondaryPaneOpenOpts } from '../state/useSecondaryPane';

export interface SplitChatPaneProps {
  t: Dict;
  client: ModexWSClient | null;
  connected?: boolean;
  detail?: DetailLevel;
  sessions: SessionItem[];
  primaryThreadId: string;
  threadId: string;
  agent: string;
  model?: string;
  messages: ChatMessage[];
  loading: boolean;
  loadingOlder: boolean;
  historyCursor: string | null;
  activeTurnId: string;
  pendingTurn: boolean;
  stopping: boolean;
  draft: string;
  error: string;
  sendOnEnter?: boolean;
  transparentComposer?: boolean;
  widthStyle?: React.CSSProperties;
  onChangeDraft: (next: string) => void;
  onSelectSession: (session: SessionItem) => void;
  onSwap: () => void;
  onClose: () => void;
  onSend: () => void;
  onInterrupt: () => void;
  onLoadOlder: () => void;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onToast?: (msg: string, isError?: boolean) => void;
}

export interface SplitChatPaneHostProps {
  t: Dict;
  client: ModexWSClient | null;
  connected?: boolean;
  compactHistory?: boolean;
  detail?: DetailLevel;
  agents: AgentInfo[];
  sessions: SessionItem[];
  primaryThreadId: string;
  primaryAgent: string;
  primaryWorkspace: string;
  requestedTarget: { threadId: string; agent?: string; workspace?: string; nonce: number } | null;
  sendOnEnter?: boolean;
  transparentComposer?: boolean;
  widthStyle?: React.CSSProperties;
  onOpenPrimary: (id: string, opts?: SecondaryPaneOpenOpts) => Promise<void> | void;
  onClose: () => void;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onToast?: (msg: string, isError?: boolean) => void;
}

export function SplitChatPaneHost({
  t,
  client,
  connected = false,
  compactHistory = false,
  detail,
  agents,
  sessions,
  primaryThreadId,
  primaryAgent,
  primaryWorkspace,
  requestedTarget,
  sendOnEnter = true,
  transparentComposer = false,
  widthStyle,
  onOpenPrimary,
  onClose,
  onPreviewImage,
  onOpenAttachment,
  onOpenPreviewLink,
  onOpenFileLink,
  onToast,
}: SplitChatPaneHostProps) {
  const pane = useSecondaryPane(client, sessions, { agents, compactHistory, onToast });
  const { openEmpty: openSecondaryEmpty, openThread: openSecondaryThread } = pane;
  const lastNonceRef = useRef(-1);

  useEffect(() => {
    if (!requestedTarget) return;
    if (lastNonceRef.current === requestedTarget.nonce) return;
    lastNonceRef.current = requestedTarget.nonce;
    if (requestedTarget.threadId) {
      void openSecondaryThread(requestedTarget.threadId, {
        agent: requestedTarget.agent,
        workspace: requestedTarget.workspace,
      });
    } else {
      openSecondaryEmpty();
    }
  }, [openSecondaryEmpty, openSecondaryThread, requestedTarget]);

  return (
    <SplitChatPane
      t={t}
      client={client}
      connected={connected}
      detail={detail}
      sessions={sessions}
      primaryThreadId={primaryThreadId}
      threadId={pane.threadId}
      agent={pane.agent}
      model={pane.model}
      messages={pane.messages}
      loading={pane.loading}
      loadingOlder={pane.loadingOlder}
      historyCursor={pane.historyCursor}
      activeTurnId={pane.activeTurnId}
      pendingTurn={pane.pendingTurn}
      stopping={pane.stopping}
      draft={pane.draft}
      error={pane.error}
      sendOnEnter={sendOnEnter}
      transparentComposer={transparentComposer}
      widthStyle={widthStyle}
      onChangeDraft={pane.setDraft}
      onSelectSession={(s) => void pane.openThread(s.id, { agent: s.agent, workspace: s.workspace })}
      onSwap={() =>
        void pane.swapWithPrimary(primaryThreadId, onOpenPrimary, {
          agent: primaryAgent,
          workspace: primaryWorkspace,
        })
      }
      onClose={() => {
        pane.close();
        onClose();
      }}
      onSend={() => void pane.send()}
      onInterrupt={() => void pane.interrupt()}
      onLoadOlder={() => void pane.loadOlder()}
      onPreviewImage={onPreviewImage}
      onOpenAttachment={onOpenAttachment}
      onOpenPreviewLink={onOpenPreviewLink}
      onOpenFileLink={onOpenFileLink}
      onToast={onToast}
    />
  );
}

function shortPath(p: string): string {
  if (!p) return '';
  const parts = p.replace(/\\/g, '/').split('/').filter(Boolean);
  return parts.length <= 2 ? p : `…/${parts.slice(-2).join('/')}`;
}

export const SplitChatPane = memo(function SplitChatPane({
  t,
  client,
  connected = false,
  detail,
  sessions,
  primaryThreadId,
  threadId,
  agent,
  model = '',
  messages,
  loading,
  loadingOlder,
  historyCursor,
  activeTurnId,
  pendingTurn,
  stopping,
  draft,
  error,
  sendOnEnter = true,
  transparentComposer = false,
  widthStyle,
  onChangeDraft,
  onSelectSession,
  onSwap,
  onClose,
  onSend,
  onInterrupt,
  onLoadOlder,
  onPreviewImage,
  onOpenAttachment,
  onOpenPreviewLink,
  onOpenFileLink,
  onToast,
}: SplitChatPaneProps) {
  const paneRef = useRef<HTMLElement | null>(null);
  const composerRef = useRef<HTMLDivElement | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);

  useEffect(() => {
    const paneEl = paneRef.current;
    const composerEl = composerRef.current;
    if (!paneEl || !composerEl || typeof ResizeObserver === 'undefined') {
      paneEl?.style.removeProperty('--mx-split-composer-height');
      return;
    }
    let lastH = 0;
    const updateHeight = () => {
      const h = Math.ceil(composerEl.getBoundingClientRect().height);
      if (h > 0 && h !== lastH) {
        lastH = h;
        paneEl.style.setProperty('--mx-split-composer-height', `${h}px`);
      }
    };
    updateHeight();
    const observer = new ResizeObserver(updateHeight);
    observer.observe(composerEl);
    return () => observer.disconnect();
  }, [threadId]);

  useLayoutEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(140, Math.max(32, el.scrollHeight))}px`;
  }, [draft, threadId]);

  const activeSession = useMemo(
    () => sessions.find((s) => s.id === threadId) ?? null,
    [sessions, threadId],
  );
  const resolvedAgent = agent || activeSession?.agent || '';
  const isTurnBusy = Boolean(activeTurnId) || pendingTurn;

  const pickerOptions = useMemo(
    () =>
      sessions.map((s) => ({
        value: s.id,
        label: s.title || s.id,
        description: shortPath(s.workspace) || undefined,
        badge: s.id === primaryThreadId ? t.splitPanePrimaryBadge : s.agent || undefined,
      })),
    [primaryThreadId, sessions, t.splitPanePrimaryBadge],
  );

  const handleSelectById = (id: string) => {
    const target = sessions.find((s) => s.id === id);
    if (target) onSelectSession(target);
  };

  const handleComposerKeyDown = (e: React.KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.nativeEvent.isComposing) return;
    if (e.key !== 'Enter') return;
    const shouldSend = sendOnEnter ? !e.shiftKey && !e.ctrlKey && !e.metaKey : e.ctrlKey || e.metaKey;
    if (!shouldSend) return;
    e.preventDefault();
    if (!isTurnBusy && draft.trim()) {
      onSend();
    }
  };

  return (
    <section
      ref={paneRef}
      className="mx-split-pane"
      style={widthStyle}
      aria-label={activeSession?.title ? `${t.splitPane}: ${activeSession.title}` : t.splitPane}
    >
      <header className="mx-split-pane-head">
        <div className="mx-split-pane-title-wrap">
          {resolvedAgent ? (
            <span className="mx-split-pane-agent" title={resolvedAgent}>
              <AgentIcon agent={resolvedAgent} size={14} />
            </span>
          ) : (
            <Columns2 size={14} style={{ color: 'var(--mx-accent)', flexShrink: 0 }} aria-hidden="true" />
          )}
          <div className="mx-split-pane-picker">
            <ModexSelect
              compact
              quiet
              hideDot
              value={threadId}
              options={pickerOptions}
              placeholder={t.splitPaneSelectSession}
              ariaLabel={t.splitPaneSelectSession}
              placement="down"
              align="left"
              minMenuWidth={240}
              className="mx-split-session-select"
              onChange={handleSelectById}
            />
          </div>
        </div>

        <div className="mx-split-pane-actions">
          {isTurnBusy && (
            <span
              className="mx-split-pane-busy-dot"
              title={t.interruptHint}
              aria-hidden="true"
            />
          )}
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            style={{ width: 28, height: 28 }}
            disabled={!threadId}
            onClick={onSwap}
            title={t.splitPaneSwap}
            aria-label={t.splitPaneSwap}
          >
            <ArrowLeftRight size={14} />
          </button>
          <button
            type="button"
            className="mx-btn mx-btn-icon"
            style={{ width: 28, height: 28 }}
            onClick={onClose}
            title={t.close}
            aria-label={t.close}
          >
            <X size={14} />
          </button>
        </div>
      </header>

      {error && (
        <div className="mx-split-pane-error" role="alert">
          {error}
        </div>
      )}

      {!threadId ? (
        <div className="mx-split-pane-empty">
          <div className="mx-split-pane-empty-card mx-card">
            <div className="mx-split-pane-empty-head">
              <Columns2 size={18} style={{ color: 'var(--mx-accent)' }} aria-hidden="true" />
              <div style={{ fontWeight: 600, fontSize: 14 }}>{t.splitPaneEmptyTitle}</div>
            </div>
            <p className="mx-split-pane-empty-desc">{t.splitPaneEmptyDesc}</p>
            {sessions.length === 0 ? (
              <div style={{ fontSize: 12.5, color: 'var(--mx-subtext)' }}>{t.noSessions}</div>
            ) : (
              <div className="mx-split-pane-picker-list" role="list" aria-label={t.splitPaneSelectSession}>
                {sessions.map((s) => (
                  <div key={s.id} role="listitem">
                    <button
                      type="button"
                      className="mx-split-pane-picker-row"
                      onClick={() => onSelectSession(s)}
                    >
                      <AgentIcon agent={s.agent} size={15} />
                      <div className="mx-split-pane-picker-meta">
                        <span className="mx-split-pane-picker-title">{s.title || s.id}</span>
                        {s.workspace && (
                          <span className="mx-split-pane-picker-sub mono">{shortPath(s.workspace)}</span>
                        )}
                      </div>
                      {s.id === primaryThreadId && (
                        <span className="mx-pill" style={{ height: 20, fontSize: 10.5, flexShrink: 0 }}>
                          {t.splitPanePrimaryBadge}
                        </span>
                      )}
                    </button>
                  </div>
                ))}
              </div>
            )}
          </div>
        </div>
      ) : (
        <>
          <div className="mx-split-pane-transcript">
            <ChatTranscript
              t={t}
              threadId={threadId}
              messages={messages}
              loadingThread={loading}
              loadingOlder={loadingOlder}
              historyCursor={historyCursor}
              detail={detail}
              connected={connected}
              isTurnBusy={isTurnBusy}
              activeTurnId={activeTurnId}
              stoppingTurn={stopping}
              client={client}
              onLoadOlder={onLoadOlder}
              onPreviewImage={onPreviewImage}
              onOpenAttachment={onOpenAttachment}
              onOpenPreviewLink={onOpenPreviewLink}
              onOpenFileLink={onOpenFileLink}
              onToast={onToast}
            />
          </div>

          <div className="mx-split-composer-outer" ref={composerRef}>
            <div className={`mx-split-composer-card${transparentComposer ? ' transparent' : ''}`}>
              <textarea
                ref={textareaRef}
                className="mx-split-pane-textarea"
                rows={1}
                value={draft}
                onChange={(e) => onChangeDraft(e.target.value)}
                onKeyDown={handleComposerKeyDown}
                placeholder={t.splitPanePlaceholder}
                aria-label={t.splitPanePlaceholder}
                disabled={!connected || stopping}
              />
              <div className="mx-split-composer-bar">
                <span className="mx-split-composer-meta">
                  {resolvedAgent && <AgentIcon agent={resolvedAgent} size={13} />}
                  <span className="mx-split-composer-meta-text">
                    {model || activeSession?.agent || resolvedAgent}
                  </span>
                </span>
                {isTurnBusy ? (
                  <button
                    type="button"
                    className="mx-send-icon-btn stop-btn"
                    disabled={stopping}
                    onClick={onInterrupt}
                    title={t.stop}
                    aria-label={t.stop}
                  >
                    {stopping ? <Loader2 size={14} className="mx-spin" /> : <ChatGlyph name="stop" size={15} />}
                  </button>
                ) : (
                  <button
                    type="button"
                    className="mx-send-icon-btn send-default"
                    disabled={!connected || !draft.trim()}
                    onClick={onSend}
                    title={t.send}
                    aria-label={t.send}
                  >
                    <ChatGlyph name="send" size={18} />
                  </button>
                )}
              </div>
            </div>
          </div>
        </>
      )}
    </section>
  );
});
