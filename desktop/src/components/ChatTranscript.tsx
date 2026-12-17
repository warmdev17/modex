import { useEffect, useRef, useState } from 'react';
import { ArrowDown, ArrowUp, Loader2 } from 'lucide-react';
import { MessageBubble } from './MessageBubble';
import type { Dict } from '../i18n/strings';
import type { ChatMessage, DetailLevel } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

interface ChatTranscriptProps {
  t: Dict;
  threadId: string;
  messages: ChatMessage[];
  loadingThread: boolean;
  historyCursor: string | null;
  detail: DetailLevel;
  client: ModexWSClient | null;
  onLoadOlder: () => void;
  onPreviewImage: (src: string, alt: string) => void;
}

export function ChatTranscript({
  t,
  threadId,
  messages,
  loadingThread,
  historyCursor,
  detail,
  client,
  onLoadOlder,
  onPreviewImage,
}: ChatTranscriptProps) {
  const scrollRef = useRef<HTMLDivElement | null>(null);
  const pinnedRef = useRef(true);
  const prevThreadRef = useRef('');
  const [showJump, setShowJump] = useState(false);

  const handleScroll = () => {
    const el = scrollRef.current;
    if (!el) return;
    const distance = el.scrollHeight - el.scrollTop - el.clientHeight;
    const isNearBottom = distance < 72;
    pinnedRef.current = isNearBottom;
    setShowJump(!isNearBottom && el.scrollHeight > el.clientHeight + 120);
  };

  useEffect(() => {
    if (threadId !== prevThreadRef.current) {
      prevThreadRef.current = threadId;
      pinnedRef.current = true;
      setShowJump(false);
    }
  }, [threadId]);

  useEffect(() => {
    const el = scrollRef.current;
    if (!el || !pinnedRef.current) return;
    el.scrollTop = el.scrollHeight;
  }, [messages, loadingThread]);

  const jumpToBottom = () => {
    const el = scrollRef.current;
    if (!el) return;
    pinnedRef.current = true;
    setShowJump(false);
    el.scrollTo({ top: el.scrollHeight, behavior: 'smooth' });
  };

  return (
    <div style={{ flex: 1, minHeight: 0, position: 'relative', display: 'flex', flexDirection: 'column' }}>
      <div className="mx-transcript-scroll" ref={scrollRef} onScroll={handleScroll}>
        <div className="mx-transcript-inner">
          {historyCursor && (
            <div style={{ display: 'flex', justifyContent: 'center' }}>
              <button type="button" className="mx-btn mx-btn-sm mx-btn-outlined" onClick={onLoadOlder}>
                <ArrowUp size={13} />
                <span>{t.loadOlder}</span>
              </button>
            </div>
          )}

          {loadingThread && messages.length === 0 ? (
            <div style={{ display: 'flex', alignItems: 'center', justifyContent: 'center', padding: '48px 0', gap: 10, color: 'var(--mx-subtext)' }}>
              <Loader2 size={16} className="mx-spin" style={{ color: 'var(--mx-accent)' }} />
              <span>Loading conversation…</span>
            </div>
          ) : (
            messages.map((m) => (
              <MessageBubble
                key={m.id}
                t={t}
                msg={m}
                detail={detail}
                client={client}
                onPreviewImage={onPreviewImage}
              />
            ))
          )}
        </div>
      </div>

      {showJump && (
        <button
          type="button"
          className="mx-btn mx-btn-sm mx-btn-outlined"
          onClick={jumpToBottom}
          style={{
            position: 'absolute',
            bottom: 12,
            right: 24,
            zIndex: 15,
            background: 'var(--mx-surface)',
          }}
        >
          <ArrowDown size={13} />
          <span>{t.jumpToBottom}</span>
        </button>
      )}
    </div>
  );
}
