import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { ArrowUp, Loader2 } from 'lucide-react';
import { LiveTurnActivity } from './ActivitySteps';
import { ModexMark } from './icons/BrandIcons';
import { ChatGlyph } from './icons/ChatGlyph';
import { MessageBubble } from './MessageBubble';
import { Skeleton, SkeletonLines } from './Skeleton';
import type { Dict } from '../i18n/strings';
import type { TurnBrowserPreviewState } from '../lib/computerUse';
import type { ParsedFileLink } from '../lib/fileLinks';
import type { AttachmentItem, ChatMessage, DetailLevel, ToolEvent } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface ChatTranscriptProps {
  t: Dict;
  threadId: string;
  messages: ChatMessage[];
  loadingThread: boolean;
  loadingOlder?: boolean;
  historyCursor: string | null;
  newerHistoryCursor?: string | null;
  loadingNewer?: boolean;
  onLoadNewer?: () => void;
  onReturnToLatest?: () => void;
  onLoadTurnActivity?: (turnId: string) => void;
  detail?: DetailLevel;
  connected?: boolean;
  activeTurnMessageIds?: Set<string>;
  isTurnBusy?: boolean;
  activeTurnId?: string;
  turnStartedAt?: number;
  stoppingTurn?: boolean;
  activeTurnTools?: ToolEvent[];
  activeTurnLiveTitle?: string;
  browserPreview?: TurnBrowserPreviewState | null;
  turnBrowserPreviews?: ReadonlyMap<string, TurnBrowserPreviewState>;
  onOpenComputerView?: () => void;
  onTakeOverComputer?: () => void;
  onPanicStopComputer?: () => void;
  matchingMessageIds?: Set<string>;
  activeSearchMessageId?: string;
  searchQuery?: string;
  searchJumpNonce?: number;
  jumpTargetMessageId?: string;
  jumpTargetNonce?: number;
  topOverlay?: ReactNode;
  client: ModexWSClient | null;
  onLoadOlder: () => void;
  onPreviewImage: (src: string, alt: string) => void;
  onOpenAttachment?: (att: AttachmentItem) => void;
  onOpenPreviewLink?: (link: { host: string; port: number; path: string }) => void;
  onOpenFileLink?: (link: ParsedFileLink) => void;
  onEditAndResend?: (text: string) => void;
  onForkFromMessage?: (nativeMessageId: string) => void;
  bookmarkedMessageIds?: ReadonlySet<string>;
  onToggleBookmark?: (msg: ChatMessage) => void;
  onToast?: (text: string, isError?: boolean) => void;
}

function findMessageElement(scroller: HTMLElement, messageId: string): HTMLElement | null {
  const escaped =
    typeof CSS !== 'undefined' && typeof CSS.escape === 'function'
      ? CSS.escape(messageId)
      : messageId.replace(/["\\]/g, '\\$&');
  return scroller.querySelector<HTMLElement>(`[data-message-id="${escaped}"]`);
}

export const ChatTranscript = memo(function ChatTranscript({
  t,
  threadId,
  messages,
  loadingThread,
  loadingOlder = false,
  historyCursor,
  newerHistoryCursor = null,
  loadingNewer = false,
  onLoadNewer,
  onReturnToLatest,
  onLoadTurnActivity,
  detail,
  connected = false,
  activeTurnMessageIds,
  isTurnBusy = false,
  activeTurnId = '',
  turnStartedAt = 0,
  stoppingTurn = false,
  activeTurnTools = [],
  activeTurnLiveTitle = '',
  browserPreview = null,
  turnBrowserPreviews,
  onOpenComputerView,
  onTakeOverComputer,
  onPanicStopComputer,
  matchingMessageIds,
  activeSearchMessageId = '',
  searchQuery = '',
  searchJumpNonce = 0,
  jumpTargetMessageId = '',
  jumpTargetNonce = 0,
  topOverlay,
  client,
  onLoadOlder,
  onPreviewImage,
  onOpenAttachment,
  onOpenPreviewLink,
  onOpenFileLink,
  onEditAndResend,
  onForkFromMessage,
  bookmarkedMessageIds,
  onToggleBookmark,
  onToast,
}: ChatTranscriptProps) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const innerRef = useRef<HTMLDivElement | null>(null);
  const pinnedRef = useRef(true);
  const jumpingRef = useRef(false);
  const jumpTimerRef = useRef<number | null>(null);
  const prevThreadRef = useRef('');
  const anchorRef = useRef<{ prevScrollHeight: number; prevScrollTop: number; prevFirstId: string } | null>(null);
  const lastPrefetchCursorRef = useRef<string | null>(null);
  const lastScrollHeightRef = useRef(0);
  const prevHeadRef = useRef({ threadId: '', firstId: '', firstToolsLen: 0, msgCount: 0 });
  const [showJump, setShowJump] = useState(false);
  const [prevPromptId, setPrevPromptId] = useState<string | null>(null);

  const userMessages = useMemo(
    () => messages.filter((m) => m.role === 'user'),
    [messages],
  );
  const userMessageIds = useMemo(() => userMessages.map((m) => m.id), [userMessages]);
  const prevPromptPreview = useMemo(() => {
    if (!prevPromptId) return '';
    const msg = userMessages.find((m) => m.id === prevPromptId);
    if (!msg) return t.previousPrompt;
    const collapsed = msg.text.replace(/\s+/g, ' ').trim();
    if (collapsed) {
      return collapsed.length > 120 ? `${collapsed.slice(0, 120)}…` : collapsed;
    }
    const firstAtt = msg.attachments.find((a) => a.name || a.path);
    return (firstAtt?.name || firstAtt?.path || t.previousPrompt).trim() || t.previousPrompt;
  }, [prevPromptId, t.previousPrompt, userMessages]);

  const computePrevPromptId = useCallback(
    (el: HTMLDivElement): string | null => {
      if (userMessageIds.length === 0) return null;
      const sRect = el.getBoundingClientRect();
      const useRects = sRect.height > 0;
      let target: string | null = null;
      for (const uid of userMessageIds) {
        const msgEl = findMessageElement(el, uid);
        if (!msgEl) continue;
        const topOffset = useRects
          ? msgEl.getBoundingClientRect().top - sRect.top
          : msgEl.offsetTop - el.scrollTop;
        if (topOffset < -24) {
          target = uid;
        } else {
          break;
        }
      }
      return target;
    },
    [userMessageIds],
  );

  const cancelJump = useCallback(() => {
    jumpingRef.current = false;
    if (jumpTimerRef.current !== null) {
      window.clearTimeout(jumpTimerRef.current);
      jumpTimerRef.current = null;
    }
  }, []);

  useEffect(() => () => cancelJump(), [cancelJump]);

  const requestLoadOlder = useCallback(() => {
    const el = scrollRef.current;
    if (el && messages.length > 0) {
      lastScrollHeightRef.current = el.scrollHeight;
      anchorRef.current = {
        prevScrollHeight: el.scrollHeight,
        prevScrollTop: el.scrollTop,
        prevFirstId: messages[0]?.id ?? '',
      };
    }
    if (historyCursor) {
      lastPrefetchCursorRef.current = historyCursor;
    }
    onLoadOlder();
  }, [historyCursor, messages, onLoadOlder]);

  const handleStreamingAdvance = useCallback(() => {
    const el = scrollRef.current;
    if (el && pinnedRef.current) {
      el.scrollTop = el.scrollHeight;
    }
  }, []);

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    lastScrollHeightRef.current = el.scrollHeight;
    if (
      el.scrollTop < 400 &&
      historyCursor &&
      !loadingOlder &&
      !loadingThread &&
      lastPrefetchCursorRef.current !== historyCursor
    ) {
      requestLoadOlder();
    }
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    if (distance < 240 && newerHistoryCursor && !loadingNewer && !loadingThread && onLoadNewer) {
      onLoadNewer();
    }
    const isNearBottom = distance < 72;
    if (jumpingRef.current) {
      if (isNearBottom) {
        cancelJump();
        pinnedRef.current = true;
        setShowJump(false);
        setPrevPromptId(null);
      }
      return;
    }
    pinnedRef.current = isNearBottom;
    setShowJump(!isNearBottom && el.scrollHeight > el.clientHeight + 120);
    setPrevPromptId(isNearBottom ? null : computePrevPromptId(el));
  };

  useEffect(() => {
    if (threadId !== prevThreadRef.current) {
      prevThreadRef.current = threadId;
      anchorRef.current = null;
      lastPrefetchCursorRef.current = null;
      lastScrollHeightRef.current = 0;
      prevHeadRef.current = { threadId, firstId: '', firstToolsLen: 0, msgCount: 0 };
      cancelJump();
      pinnedRef.current = true;
      setShowJump(false);
      setPrevPromptId(null);
    }
  }, [cancelJump, threadId]);

  useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const anchor = anchorRef.current;
    const firstId = messages[0]?.id ?? '';
    const firstToolsLen = messages[0]?.tools.length ?? 0;
    const msgCount = messages.length;
    const prevHead = prevHeadRef.current;
    if (prevHead.threadId === threadId && !pinnedRef.current) {
      const prependedNewHead = Boolean(
        firstId &&
          prevHead.firstId &&
          firstId !== prevHead.firstId &&
          messages.some((m, i) => i > 0 && m.id === prevHead.firstId),
      );
      const mergedIntoHead = Boolean(
        firstId && firstId === prevHead.firstId && firstToolsLen > prevHead.firstToolsLen,
      );
      const anchoredNewHead = Boolean(anchor && firstId && firstId !== anchor.prevFirstId);
      if (prependedNewHead || mergedIntoHead || anchoredNewHead) {
        const baseHeight = anchor?.prevScrollHeight || lastScrollHeightRef.current;
        if (baseHeight > 0) {
          const delta = el.scrollHeight - baseHeight;
          if (delta !== 0) {
            el.scrollTop = Math.max(0, el.scrollTop + delta);
          }
        }
        anchorRef.current = null;
      } else if (anchor && !loadingOlder) {
        anchorRef.current = null;
      }
    } else if (anchor && !loadingOlder) {
      anchorRef.current = null;
    }
    lastScrollHeightRef.current = el.scrollHeight;
    prevHeadRef.current = { threadId, firstId, firstToolsLen, msgCount };
  }, [historyCursor, loadingOlder, messages, threadId]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el || !pinnedRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [messages, loadingThread]);

  useEffect(() => {
    const inner = innerRef.current;
    if (!inner || typeof ResizeObserver === 'undefined') return;
    const observer = new ResizeObserver(() => {
      const el = scrollRef.current;
      if (!el) return;
      if (pinnedRef.current) {
        el.scrollTop = el.scrollHeight;
      }
      lastScrollHeightRef.current = el.scrollHeight;
    });
    observer.observe(inner);
    return () => observer.disconnect();
  }, [threadId]);

  const scrollToMessageId = useCallback(
    (targetId: string, block: ScrollLogicalPosition = 'center') => {
      const el = scrollRef.current;
      if (!el || !targetId) return;
      const msgEl = findMessageElement(el, targetId);
      if (!msgEl) return;
      cancelJump();
      pinnedRef.current = false;
      if (typeof msgEl.scrollIntoView === 'function') {
        msgEl.scrollIntoView({ behavior: 'smooth', block });
      }
    },
    [cancelJump],
  );

  useEffect(() => {
    if (!activeSearchMessageId) return;
    scrollToMessageId(activeSearchMessageId, 'center');
  }, [activeSearchMessageId, searchJumpNonce, scrollToMessageId]);

  useEffect(() => {
    if (!jumpTargetMessageId || jumpTargetNonce === 0) return;
    scrollToMessageId(jumpTargetMessageId, 'center');
  }, [jumpTargetMessageId, jumpTargetNonce, scrollToMessageId]);

  const jumpToBottom = () => {
    const el = scrollRef.current;
    if (!el) return;
    cancelJump();
    jumpingRef.current = true;
    pinnedRef.current = true;
    setShowJump(false);
    setPrevPromptId(null);
    jumpTimerRef.current = window.setTimeout(() => {
      jumpTimerRef.current = null;
      jumpingRef.current = false;
    }, 650);
    el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' });
  };

  const lastUserIdx = (() => {
    for (let i = messages.length - 1; i >= 0; i -= 1) {
      if (messages[i].role === 'user') return i;
    }
    return -1;
  })();
  const showLiveActivity = isTurnBusy && !loadingThread;
  const liveTurnKey = activeTurnId || (lastUserIdx >= 0 ? messages[lastUserIdx].id : '');

  return (
    <div style={{ flex: 1, minHeight: 0, position: 'relative', display: 'flex', flexDirection: 'column' }}>
      {(topOverlay || prevPromptId) && (
        <div className="mx-transcript-top-stack">
          {topOverlay}
          {prevPromptId && (
            <button
              type="button"
              className="mx-transcript-prev-prompt-btn"
              title={prevPromptPreview}
              aria-label={`${t.previousPrompt}: ${prevPromptPreview}`}
              onClick={() => {
                const targetId = prevPromptId;
                setPrevPromptId(null);
                scrollToMessageId(targetId, 'start');
              }}
            >
              <ArrowUp size={13} aria-hidden="true" style={{ flexShrink: 0, color: 'var(--mx-accent)' }} />
              <span className="mx-transcript-prev-prompt-text">{prevPromptPreview}</span>
            </button>
          )}
        </div>
      )}
      <div
        className="mx-transcript-scroll"
        style={{ overflowAnchor: 'none' }}
        ref={scrollRef}
        onScroll={handleScroll}
        onWheel={cancelJump}
        onTouchStart={cancelJump}
        onPointerDown={cancelJump}
      >
        <div className="mx-transcript-inner" ref={innerRef}>
          {(historyCursor || loadingOlder) && (
            <div
              style={{
                height: 40,
                minHeight: 40,
                flexShrink: 0,
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
              }}
            >
              {loadingOlder ? (
                <div role="status" aria-busy="true" aria-label={t.loadOlder} style={{ display: 'flex', alignItems: 'center', gap: 8 }}>
                  <Skeleton width={120} height={24} radius={999} />
                </div>
              ) : (
                <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={requestLoadOlder}>
                  <ChatGlyph name="send" size={13} />
                  <span>{t.loadOlder}</span>
                </button>
              )}
            </div>
          )}

          {!(loadingThread && messages.length === 0) && (
            <>
              {messages.map((m) => (
                <MessageBubble
                  key={m.id}
                  t={t}
                  msg={m}
                  detail={detail}
                  hideActivity={activeTurnMessageIds?.has(m.id) ?? false}
                  connected={connected}
                  isBusy={isTurnBusy}
                  loadingThread={loadingThread}
                  searchMatch={matchingMessageIds?.has(m.id) ?? false}
                  searchActive={activeSearchMessageId === m.id}
                  searchQuery={
                    (matchingMessageIds?.has(m.id) ?? false) || activeSearchMessageId === m.id
                      ? searchQuery
                      : ''
                  }
                  client={client}
                  onPreviewImage={onPreviewImage}
                  onOpenAttachment={onOpenAttachment}
                  onOpenPreviewLink={onOpenPreviewLink}
                  onOpenFileLink={onOpenFileLink}
                  onStreamingAdvance={m.streaming ? handleStreamingAdvance : undefined}
                  onEditAndResend={onEditAndResend}
                  onForkFromMessage={onForkFromMessage}
                  bookmarked={bookmarkedMessageIds?.has(m.id) ?? false}
                  onToggleBookmark={onToggleBookmark}
                  browserPreview={turnBrowserPreviews?.get(m.id) ?? null}
                  onOpenComputerView={onOpenComputerView}
                  onLoadTurnActivity={onLoadTurnActivity}
                  onToast={onToast}
                />
              ))}
              {newerHistoryCursor && (onLoadNewer || onReturnToLatest) && (
                <div
                  style={{
                    minHeight: 40,
                    display: 'flex',
                    alignItems: 'center',
                    justifyContent: 'center',
                    gap: 8,
                    padding: '6px 0',
                  }}
                >
                  {loadingNewer ? (
                    <div role="status" aria-busy="true" style={{ display: 'flex', alignItems: 'center', gap: 8, color: 'var(--mx-subtext)', fontSize: 12 }}>
                      <Loader2 size={13} className="mx-spin" aria-hidden="true" />
                      <span>{t.loadNewer}</span>
                    </div>
                  ) : (
                    <>
                      {onLoadNewer && (
                        <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onLoadNewer}>
                          <span>{t.loadNewer}</span>
                        </button>
                      )}
                      {onReturnToLatest && (
                        <button type="button" className="mx-btn mx-btn-sm" onClick={onReturnToLatest}>
                          <span>{t.returnToLatest}</span>
                        </button>
                      )}
                    </>
                  )}
                </div>
              )}
              {showLiveActivity && (
                <LiveTurnActivity
                  t={t}
                  tools={activeTurnTools}
                  liveTitle={activeTurnLiveTitle}
                  turnStartedAt={turnStartedAt}
                  stoppingTurn={stoppingTurn}
                  turnKey={liveTurnKey}
                  browserPreview={browserPreview}
                  onOpenComputerView={onOpenComputerView}
                  onTakeOverComputer={onTakeOverComputer}
                  onPanicStopComputer={onPanicStopComputer}
                />
              )}
            </>
          )}
        </div>
      </div>

      {loadingThread && messages.length === 0 && (
        <div
          className="mx-transcript-loading-screen"
          role="status"
          aria-busy="true"
          aria-label={t.loadingConversation}
        >
          <div className="mx-transcript-loading-skeleton" aria-hidden="true">
            <div className="mx-transcript-loading-skeleton-inner">
              <div
                className="mx-skeleton-card mx-skel-bubble"
                style={{
                  alignSelf: 'flex-end',
                  width: '44%',
                  maxWidth: 340,
                  padding: '12px 14px',
                }}
              >
                <SkeletonLines widths={['86%', '58%']} height={12} gap={8} />
              </div>
              <div className="mx-skeleton-card" style={{ width: '92%' }}>
                <SkeletonLines widths={['36%', '94%', '88%', '64%']} height={13} gap={9} />
              </div>
              <div
                className="mx-skeleton-card mx-skel-bubble"
                style={{
                  alignSelf: 'flex-end',
                  width: '36%',
                  maxWidth: 280,
                  padding: '12px 14px',
                }}
              >
                <SkeletonLines widths={['78%']} height={12} gap={8} />
              </div>
              <div className="mx-skeleton-card" style={{ width: '86%' }}>
                <SkeletonLines widths={['48%', '96%', '72%']} height={13} gap={9} />
              </div>
            </div>
          </div>
          <div className="mx-transcript-loading-stage">
            <div className="mx-transcript-loading-emblem" aria-hidden="true">
              <ModexMark size={40} />
            </div>
            <div className="mx-transcript-loading-pill">
              <Loader2 size={15} className="mx-spin" aria-hidden="true" style={{ color: 'var(--mx-accent)', flexShrink: 0 }} />
              <div className="mx-transcript-loading-text">
                <span className="mx-transcript-loading-title">{t.loadingConversation}</span>
                <span className="mx-transcript-loading-sub">{t.loadingHistorySubtitle}</span>
              </div>
            </div>
          </div>
        </div>
      )}

      {showJump && (
        <div className="mx-transcript-floating-actions">
          <button
            type="button"
            className="mx-btn mx-btn-icon mx-btn-outlined mx-jump-latest-btn"
            onClick={jumpToBottom}
            aria-label={t.jumpToBottom}
            title={t.jumpToBottom}
          >
            <ChatGlyph name="down" size={16} />
          </button>
        </div>
      )}
    </div>
  );
});
