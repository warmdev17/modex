import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ActivitySteps } from '../components/ActivitySteps';
import { PromptJumpModal } from '../components/PromptJumpModal';
import { stringsFor } from '../i18n/strings';
import { decodeHistoryMessages, decodePromptIndex, hasVisibleConversationMessages, mergeNewerHistoryMessages } from '../lib/parsers';
import type { ChatMessage, PromptIndexEntry, TurnSummaryMeta } from '../lib/types';

const t = stringsFor('en');

describe('compact turn history on Desktop', () => {
  it('decodes turn_summary and merges with the following assistant reply', () => {
    const msgs = decodeHistoryMessages([
      { id: 'u1', role: 'user', turn_id: 't1', text: 'check repo' },
      {
        id: 'turn-summary:t1',
        role: 'turn_summary',
        turn_id: 't1',
        status: 'completed',
        text: '',
        turn_summary: {
          headline: 'Read a.go · +3',
          lead_kind: 'read',
          total_steps: 4,
          thought_count: 1,
          command_count: 2,
          web_count: 0,
          file_count: 1,
          failed_count: 1,
          diff_added: 10,
          diff_removed: 2,
          duration_ms: 4200,
        },
      },
      { id: 'a1', role: 'assistant', turn_id: 't1', text: 'all clean' },
    ]);

    expect(msgs).toHaveLength(2);
    expect(msgs[0].turnId).toBe('t1');
    expect(msgs[1].id).toBe('a1');
    expect(msgs[1].text).toBe('all clean');
    expect(msgs[1].turnSummary).toMatchObject({
      turnId: 't1',
      headline: 'Read a.go · +3',
      leadKind: 'read',
      totalSteps: 4,
      failedCount: 1,
      loaded: false,
    });
    expect(hasVisibleConversationMessages([msgs[1]])).toBe(true);
    expect(
      hasVisibleConversationMessages([
        {
          id: 'summary-only',
          role: 'assistant',
          text: '',
          attachments: [],
          tools: [],
          turnSummary: msgs[1].turnSummary,
          createdAt: 0,
        },
      ]),
    ).toBe(false);
  });

  it('decodes prompt_index and merges newer history without duplicates', () => {
    const index = decodePromptIndex([
      { id: 'u1', turn_id: 't1', preview: 'first prompt', cursor: 'turn:0' },
      { id: 'u2', turn_id: 't2', preview: 'second prompt', cursor: 'turn:5' },
    ]);
    expect(index).toEqual([
      { id: 'u1', turnId: 't1', preview: 'first prompt', cursor: 'turn:0' },
      { id: 'u2', turnId: 't2', preview: 'second prompt', cursor: 'turn:5' },
    ]);
    const a: ChatMessage = { id: 'u1', role: 'user', text: 'one', attachments: [], tools: [], createdAt: 1 };
    const b: ChatMessage = { id: 'u2', role: 'user', text: 'two', attachments: [], tools: [], createdAt: 2 };
    expect(mergeNewerHistoryMessages([a], [a, b]).map((m) => m.id)).toEqual(['u1', 'u2']);
  });

  it('lazy-loads ActivitySteps on expand, shows loading and retry error states', () => {
    const onLoad = vi.fn();
    const baseSummary: TurnSummaryMeta = {
      turnId: 't1',
      headline: 'rg foo · +2',
      leadKind: 'search',
      totalSteps: 3,
      thoughtCount: 0,
      commandCount: 3,
      webCount: 0,
      fileCount: 0,
      failedCount: 0,
      diffAdded: 0,
      diffRemoved: 0,
      loaded: false,
    };

    const { rerender } = render(<ActivitySteps t={t} tools={[]} turnSummary={baseSummary} onLoadTurnActivity={onLoad} />);
    const toggleBtn = screen.getByRole('button', { expanded: false });
    expect(toggleBtn.textContent).toContain('rg foo · +2');
    expect(toggleBtn.textContent).toContain('3');

    fireEvent.click(toggleBtn);
    expect(onLoad).toHaveBeenCalledWith('t1');

    rerender(
      <ActivitySteps
        t={t}
        tools={[]}
        turnSummary={{ ...baseSummary, loading: true }}
        onLoadTurnActivity={onLoad}
      />,
    );
    expect(screen.getByRole('status').textContent).toContain(t.loadingTurnActivity);

    rerender(
      <ActivitySteps
        t={t}
        tools={[]}
        turnSummary={{ ...baseSummary, loading: false, loadError: 'boom' }}
        onLoadTurnActivity={onLoad}
      />,
    );
    expect(screen.getByText('boom')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.retryTurnActivity }));
    expect(onLoad).toHaveBeenCalledTimes(2);
  });

  it('merges full-session promptIndex into PromptJumpModal and triggers remote jump', () => {
    const onLocal = vi.fn();
    const onRemote = vi.fn();
    const onClose = vi.fn();
    const promptIndex: PromptIndexEntry[] = [
      { id: 'u1', turnId: 't1', preview: 'oldest prompt', cursor: 'turn:0' },
      { id: 'u2', turnId: 't2', preview: 'latest loaded prompt', cursor: 'turn:8' },
    ];
    const loadedMessages: ChatMessage[] = [
      { id: 'u2', role: 'user', text: 'latest loaded prompt', attachments: [], tools: [], createdAt: 2 },
    ];

    render(
      <PromptJumpModal
        t={t}
        open
        messages={loadedMessages}
        promptIndex={promptIndex}
        onSelectPrompt={onLocal}
        onSelectRemotePrompt={onRemote}
        onClose={onClose}
      />,
    );

    fireEvent.click(screen.getByText('oldest prompt'));
    expect(onRemote).toHaveBeenCalledWith(promptIndex[0]);
    expect(onLocal).not.toHaveBeenCalled();
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});
