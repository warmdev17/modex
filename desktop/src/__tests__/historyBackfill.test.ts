import { describe, expect, it } from 'vitest';
import { hasVisibleConversationMessages, mergeOlderHistoryMessages } from '../lib/parsers';
import type { ChatMessage } from '../lib/types';

function makeMsg(overrides: Partial<ChatMessage> & Pick<ChatMessage, 'id' | 'role'>): ChatMessage {
  return {
    text: '',
    attachments: [],
    tools: [],
    createdAt: 0,
    ...overrides,
  };
}

describe('hasVisibleConversationMessages and pure-activity backfill', () => {
  it('returns false for empty or tool-only assistant entries', () => {
    expect(hasVisibleConversationMessages([])).toBe(false);
    expect(
      hasVisibleConversationMessages([
        makeMsg({
          id: 'turn-1',
          role: 'assistant',
          text: '   ',
          tools: [{ id: 't1', kind: 'command', title: 'ls', status: 'running' }],
        }),
      ]),
    ).toBe(false);
  });

  it('returns true as soon as any user, system, error, text, or attachment message exists', () => {
    expect(hasVisibleConversationMessages([makeMsg({ id: 'u1', role: 'user', text: 'hi' })])).toBe(true);
    expect(hasVisibleConversationMessages([makeMsg({ id: 's1', role: 'system', text: 'info' })])).toBe(true);
    expect(hasVisibleConversationMessages([makeMsg({ id: 'e1', role: 'error', text: 'boom' })])).toBe(true);
    expect(hasVisibleConversationMessages([makeMsg({ id: 'a1', role: 'assistant', text: 'done' })])).toBe(true);
    expect(
      hasVisibleConversationMessages([
        makeMsg({
          id: 'a2',
          role: 'assistant',
          attachments: [{ path: '/tmp/shot.png', name: 'shot.png', kind: 'image', size: 100 }],
        }),
      ]),
    ).toBe(true);
  });

  it('merges older conversation page ahead of pure-activity tail page without dropping either', () => {
    const activityOnly = [
      makeMsg({
        id: 'live-1',
        role: 'assistant',
        tools: [{ id: 'cmd-1', kind: 'command', title: 'grep', status: 'running' }],
      }),
    ];
    const olderPage = [makeMsg({ id: 'u1', role: 'user', text: 'previous prompt' })];
    const merged = mergeOlderHistoryMessages(olderPage, activityOnly);
    expect(merged.map((m) => m.id)).toEqual(['u1', 'live-1']);
    expect(hasVisibleConversationMessages(merged)).toBe(true);
  });
});
