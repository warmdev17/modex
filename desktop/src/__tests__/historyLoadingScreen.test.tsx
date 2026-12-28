import { act, render, renderHook, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ChatTranscript } from '../components/ChatTranscript';
import { stringsFor } from '../i18n/strings';
import type { ChatMessage } from '../lib/types';
import { useMessagesSearchCache } from '../state/useSessionPersistence';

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
});
