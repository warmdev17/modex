import { render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { MessageBubble } from '../components/MessageBubble';
import { stringsFor } from '../i18n/strings';
import type { ChatMessage } from '../lib/types';

describe('offline & empty reply UX', () => {
  it('provides bilingual offline and restart strings', () => {
    const en = stringsFor('en');
    const viDict = stringsFor('vi');
    expect(en.clientOfflineBanner).toBeTruthy();
    expect(viDict.clientOfflineBanner).toBeTruthy();
    expect(en.hostRestartedInterruptedTurn).toBeTruthy();
    expect(viDict.hostRestartedInterruptedTurn).toBeTruthy();
  });

  it('does not render an empty-reply note for settled assistant turns without text', () => {
    const t = stringsFor('en');
    const emptySettled: ChatMessage = {
      id: 'm-empty',
      role: 'assistant',
      text: '   \n',
      attachments: [],
      tools: [{ id: 'tl-1', kind: 'read', title: 'Read hoststate.go', status: 'completed' }],
      streaming: false,
      createdAt: 1,
    };

    const { rerender } = render(
      <MessageBubble t={t} msg={emptySettled} client={null} onPreviewImage={vi.fn()} />,
    );
    expect(screen.queryByRole('note')).toBeNull();

    rerender(
      <MessageBubble
        t={t}
        msg={{ ...emptySettled, streaming: true }}
        client={null}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(screen.queryByRole('note')).toBeNull();

    rerender(
      <MessageBubble
        t={t}
        msg={{ ...emptySettled, text: 'Here is the answer' }}
        client={null}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(screen.queryByRole('note')).toBeNull();

    rerender(
      <MessageBubble
        t={t}
        msg={{
          ...emptySettled,
          tools: [{ id: 'ag-1', kind: 'agent', title: 'completed: Reviewer', status: 'completed' }],
        }}
        client={null}
        onPreviewImage={vi.fn()}
      />,
    );
    expect(screen.queryByRole('note')).toBeNull();
  });
});
