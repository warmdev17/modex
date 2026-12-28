import { act, render, renderHook, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ChatTranscript } from '../components/ChatTranscript';
import { stringsFor } from '../i18n/strings';
import type { ChatMessage } from '../lib/types';
import { MAX_CACHED_MESSAGE_BYTES, useMessagesSearchCache } from '../state/useSessionPersistence';

function makeMessage(id: string, text: string): ChatMessage {
  return {
    id,
    role: 'user',
    text,
    attachments: [],
    tools: [],
    createdAt: 1700000000000,
  };
}

describe('Uncached conversation loading screen', () => {
  const t = stringsFor('en');

  it('overlays full-pane branded loading screen with skeletons when history is uncached', () => {
    const { container } = render(
      <ChatTranscript
        t={t}
        threadId="thread-uncached"
        messages={[]}
        loadingThread={true}
        historyCursor={null}
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    const overlay = screen.getByRole('status', { name: 'Loading conversation…' });
    expect(overlay.classList.contains('mx-transcript-loading-screen')).toBe(true);
    expect(overlay.getAttribute('aria-busy')).toBe('true');
    expect(overlay.querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);
    expect(overlay.querySelector('.mx-transcript-loading-stage')).toBeTruthy();
    expect(container.querySelector('.mx-transcript-loading-sub')?.textContent).toBe(t.loadingHistorySubtitle);
  });

  it('keeps cached messages visible without loading screen while syncing in background', () => {
    const { container } = render(
      <ChatTranscript
        t={t}
        threadId="thread-cached"
        messages={[makeMessage('m-1', 'Cached hello from disk')]}
        loadingThread={true}
        historyCursor={null}
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    expect(screen.getByText('Cached hello from disk')).toBeTruthy();
    expect(container.querySelector('.mx-transcript-loading-screen')).toBeNull();
  });

  it('returns cached thread messages on revisit and clears on host switch or prune', () => {
    const msgsA = [makeMessage('a1', 'Thread A message')];
    const msgsB = [makeMessage('b1', 'Thread B message')];
    const { result, rerender } = renderHook(
      ({ hostId, threadId, messages }) => useMessagesSearchCache(hostId, threadId, messages),
      { initialProps: { hostId: 'host-1', threadId: 't-a', messages: msgsA } },
    );

    expect(result.current.getCachedMessages('t-a')).toEqual(msgsA);
    expect(result.current.getCachedMessages('t-missing')).toBeUndefined();

    rerender({ hostId: 'host-1', threadId: 't-b', messages: msgsB });
    expect(result.current.getCachedMessages('t-a')).toEqual(msgsA);
    expect(result.current.getCachedMessages('t-b')).toEqual(msgsB);

    act(() => {
      result.current.pruneCachedMessages(['t-a']);
    });
    expect(result.current.getCachedMessages('t-a')).toBeUndefined();
    expect(result.current.getCachedMessages('t-b')).toEqual(msgsB);

    rerender({ hostId: 'host-2', threadId: 't-c', messages: [] });
    expect(result.current.getCachedMessages('t-b')).toBeUndefined();
  });

  it('evicts oldest threads when exceeding byte cap and trims inactive threads on request', () => {
    const bigText = 'x'.repeat(Math.floor(MAX_CACHED_MESSAGE_BYTES / 3));
    const t1 = [makeMessage('m1', bigText)];
    const t2 = [makeMessage('m2', bigText)];
    const t3 = [makeMessage('m3', 'small active')];

    const { result, rerender } = renderHook(
      ({ hostId, threadId, messages }) => useMessagesSearchCache(hostId, threadId, messages),
      { initialProps: { hostId: 'host-1', threadId: 't-1', messages: t1 } },
    );
    rerender({ hostId: 'host-1', threadId: 't-2', messages: t2 });
    rerender({ hostId: 'host-1', threadId: 't-3', messages: t3 });

    // t1 + t2 (~16 MiB UTF-16) exceed 12 MiB cap, so t1 is evicted while t2 and t3 remain.
    expect(result.current.getCachedMessages('t-1')).toBeUndefined();
    expect(result.current.getCachedMessages('t-2')).toEqual(t2);
    expect(result.current.getCachedMessages('t-3')).toEqual(t3);

    act(() => {
      result.current.trimCachedMessages('t-3');
    });
    expect(result.current.getCachedMessages('t-2')).toBeUndefined();
    expect(result.current.getCachedMessages('t-3')).toEqual(t3);
  });
});
