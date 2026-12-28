import { act, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { stringsFor } from '../i18n/strings';
import {
  advanceStreamingReveal,
  splitStreamingMarkdown,
  splitStreamingMarkdownIncremental,
  type IncrementalStreamingMarkdownState,
} from '../lib/streamingPacer';

const markdownCalls: string[] = [];

vi.mock('react-markdown', () => ({
  default: ({ children }: { children: string }) => {
    markdownCalls.push(String(children ?? ''));
    return <div data-testid="mock-md">{children}</div>;
  },
}));

import { ChatTranscript } from '../components/ChatTranscript';
import { MessageBubble } from '../components/MessageBubble';
import type { ChatMessage } from '../lib/types';

describe('streamingPacer', () => {
  const t = stringsFor('en');
  let origRaf: typeof window.requestAnimationFrame;
  let origCancelRaf: typeof window.cancelAnimationFrame;
  let rafQueue: Array<{ id: number; cb: FrameRequestCallback }>;
  let nextRafId: number;

  beforeEach(() => {
    markdownCalls.length = 0;
    rafQueue = [];
    nextRafId = 1;
    origRaf = window.requestAnimationFrame;
    origCancelRaf = window.cancelAnimationFrame;
    window.requestAnimationFrame = vi.fn((cb: FrameRequestCallback) => {
      const id = nextRafId++;
      rafQueue.push({ id, cb });
      return id;
    });
    window.cancelAnimationFrame = vi.fn((id: number) => {
      rafQueue = rafQueue.filter((item) => item.id !== id);
    });
  });

  afterEach(() => {
    window.requestAnimationFrame = origRaf;
    window.cancelAnimationFrame = origCancelRaf;
  });

  const flushNextFrame = (ts: number) => {
    const batch = rafQueue.splice(0, rafQueue.length);
    for (const item of batch) {
      item.cb(ts);
    }
  };

  it('advanceStreamingReveal converges cleanly and respects UTF-16 surrogate pairs and combining marks', () => {
    expect(advanceStreamingReveal('', 0, 16)).toBe(0);
    expect(advanceStreamingReveal('hello', 5, 16)).toBe(5);

    const burst = 'word '.repeat(2400);
    let cur = 0;
    let frames = 0;
    while (cur < burst.length && frames < 500) {
      const backlog = burst.length - cur;
      const next = advanceStreamingReveal(burst, cur, 16);
      expect(next).toBeGreaterThan(cur);
      const maxExpected = backlog <= 1200 ? 52 : Math.ceil(backlog / 10) + 4;
      expect(next - cur).toBeLessThanOrEqual(maxExpected);
      cur = next;
      frames++;
    }
    expect(cur).toBe(burst.length);
    expect(frames).toBeGreaterThanOrEqual(20);
    expect(frames).toBeLessThanOrEqual(120);

    const text = 'ab \uD83D\uDE80 e\u0301 \uD83D\uDC68\u200D\uD83D\uDC69\u200D\uD83D\uDC67\uFE0F \uD83D\uDC4B\uD83C\uDFFD \uD83C\uDDFB\uD83C\uDDF3 ok';
    let pos = 0;
    while (pos < text.length) {
      const next = advanceStreamingReveal(text, pos, 1);
      expect(next).toBeGreaterThan(pos);
      if (next < text.length) {
        const prevCode = text.charCodeAt(next - 1);
        expect(prevCode >= 0xd800 && prevCode <= 0xdbff).toBe(false);
        expect(prevCode).not.toBe(0x200d);
        expect(text.charCodeAt(next)).not.toBe(0x200d);
        const nextCp = text.codePointAt(next)!;
        expect(/\p{M}/u.test(String.fromCodePoint(nextCp))).toBe(false);
        expect(nextCp >= 0x1f3fb && nextCp <= 0x1f3ff).toBe(false);
      }
      pos = next;
    }
    expect(pos).toBe(text.length);
  });

  it('splitStreamingMarkdown preserves fences, tables, and bounds giant unbroken logs', () => {
    const md = [
      '## Heading',
      '',
      'First paragraph.',
      '',
      '```ts',
      'const a = 1;',
      '',
      'const b = 2;',
      '```',
      '',
      'Streaming tail...',
    ].join('\n');

    const split = splitStreamingMarkdown(md);
    expect(split.stableBlocks).toEqual([
      '## Heading',
      'First paragraph.',
      '```ts\nconst a = 1;\n\nconst b = 2;\n```',
    ]);
    expect(split.activeTail).toBe('Streaming tail...');

    const tilde = '~~~\na\n\nb\n~~~\n\nAfter';
    expect(splitStreamingMarkdown(tilde)).toEqual({
      stableBlocks: ['~~~\na\n\nb\n~~~'],
      activeTail: 'After',
    });

    const cargo = Array.from({ length: 260 }, (_, i) => `   Compiling crate_${i + 1} v0.1.${i}`).join('\n');
    const cargoSplit = splitStreamingMarkdown(cargo);
    expect(cargoSplit.stableBlocks.length).toBeGreaterThanOrEqual(4);
    expect(cargoSplit.activeTail.length).toBeLessThanOrEqual(2048);
    expect([...cargoSplit.stableBlocks, cargoSplit.activeTail].join('\n')).toBe(cargo);

    const rows = Array.from({ length: 75 }, (_, i) => `| row_${i} | val_a_${i} | val_b_${i} |`).join('\n');
    const tableMd = `Intro\n\n| H1 | H2 | H3 |\n| --- | --- | --- |\n${rows}\n\nOutro`;
    const tableSplit = splitStreamingMarkdown(tableMd);
    expect(tableSplit.stableBlocks[0]).toBe('Intro');
    expect(tableSplit.stableBlocks.some((b) => b.includes('row_0') && b.includes('row_74'))).toBe(true);
    expect(tableSplit.activeTail).toBe('Outro');
  });

  it('splitStreamingMarkdownIncremental matches full split across incremental chunks and reuses stableBlocks ref', () => {
    const samples = [
      [
        '# Title',
        '',
        'Paragraph one with **bold** text.',
        '',
        '- item 1',
        '    continuation line',
        '',
        '    indented paragraph still in item 1',
        '',
        'Next top-level paragraph.',
        '',
        '```ts',
        'const x = 1;',
        '',
        'const y = 2;',
        '```',
        '',
        '~~~md',
        'nested',
        '',
        'fence',
        '~~~',
        '',
        '| A | B |',
        '| --- | --- |',
        '| 1 | 2 |',
        '| 3 | 4 |',
        '',
        'Final trailing words.',
      ].join('\n'),
      Array.from({ length: 240 }, (_, i) => `   Building step_${i} bytes=${i * 17}`).join('\n'),
    ];

    for (const full of samples) {
      let state: IncrementalStreamingMarkdownState | null = null;
      let prevStableRef: string[] | null = null;
      let sawRefReuse = false;
      for (let len = 1; len <= full.length; len += 7) {
        const prefix = full.slice(0, len);
        state = splitStreamingMarkdownIncremental(prefix, state);
        const expected = splitStreamingMarkdown(prefix);
        expect(state.stableBlocks).toEqual(expected.stableBlocks);
        expect(state.activeTail).toBe(expected.activeTail);
        if (prevStableRef && prevStableRef === state.stableBlocks && state.stableBlocks.length > 0) {
          sawRefReuse = true;
        }
        prevStableRef = state.stableBlocks;
      }
      state = splitStreamingMarkdownIncremental(full, state);
      expect(state.stableBlocks).toEqual(splitStreamingMarkdown(full).stableBlocks);
      expect(state.activeTail).toBe(splitStreamingMarkdown(full).activeTail);
      expect(sawRefReuse).toBe(true);
    }
  });

  it('memoizes historical MessageBubbles and stable blocks when trailing streaming delta arrives', () => {
    const onPreview = vi.fn();
    const onLoadOlder = vi.fn();
    const hist1: ChatMessage = {
      id: 'h1',
      role: 'assistant',
      text: 'Historical **first** reply.',
      attachments: [],
      tools: [],
      streaming: false,
      createdAt: 1,
    };
    const hist2: ChatMessage = {
      id: 'h2',
      role: 'assistant',
      text: 'Historical **second** reply.',
      attachments: [],
      tools: [],
      streaming: false,
      createdAt: 2,
    };
    const liveInitial: ChatMessage = {
      id: 'live-1',
      role: 'assistant',
      text: 'Done block.\n\nStart',
      attachments: [],
      tools: [],
      streaming: true,
      createdAt: 3,
    };

    const { rerender } = render(
      <ChatTranscript
        t={t}
        threadId="th-1"
        messages={[hist1, hist2, liveInitial]}
        loadingThread={false}
        historyCursor={null}
        detail="vibe"
        client={null}
        onLoadOlder={onLoadOlder}
        onPreviewImage={onPreview}
      />,
    );

    expect(markdownCalls).toEqual([
      'Historical **first** reply.',
      'Historical **second** reply.',
      'Done block.',
      'Start',
    ]);
    markdownCalls.length = 0;

    // Appending delta to trailing message triggers pacer rAF; historical bubbles & 'Done block.' stay memoized!
    const liveNext: ChatMessage = {
      ...liveInitial,
      text: 'Done block.\n\nStart plus more streamed content arriving quickly.',
    };
    rerender(
      <ChatTranscript
        t={t}
        threadId="th-1"
        messages={[hist1, hist2, liveNext]}
        loadingThread={false}
        historyCursor={null}
        detail="vibe"
        client={null}
        onLoadOlder={onLoadOlder}
        onPreviewImage={onPreview}
      />,
    );

    expect(markdownCalls).toEqual([]);

    act(() => {
      flushNextFrame(16);
    });

    // Only activeTail re-rendered; historical bubbles & 'Done block.' skipped completely.
    expect(markdownCalls.some((c) => c.includes('Historical'))).toBe(false);
    expect(markdownCalls).not.toContain('Done block.');
    expect(markdownCalls.length).toBe(1);
    expect(markdownCalls[0].startsWith('Start')).toBe(true);
    expect(markdownCalls[0].length).toBeLessThan(liveNext.text.slice('Done block.\n\n'.length).length);
  });

  it('paces newly streamed burst over rAF ticks and snaps immediately on completion or messageKey switch', () => {
    const onPreview = vi.fn();
    const baseMsg: ChatMessage = {
      id: 'm-stream',
      role: 'assistant',
      text: 'Hi ',
      attachments: [],
      tools: [],
      streaming: true,
      createdAt: 10,
    };

    const { container, rerender } = render(
      <MessageBubble t={t} msg={baseMsg} detail="vibe" client={null} onPreviewImage={onPreview} />,
    );
    expect(container.textContent).toContain('Hi ');

    const burstText = 'Hi ' + 'chunk '.repeat(40);
    rerender(
      <MessageBubble
        t={t}
        msg={{ ...baseMsg, text: burstText }}
        detail="vibe"
        client={null}
        onPreviewImage={onPreview}
      />,
    );
    expect(rafQueue.length).toBe(1);

    act(() => {
      flushNextFrame(100);
    });
    const step1 = container.querySelector('.mx-markdown')?.textContent ?? '';
    expect(step1.length).toBeGreaterThan(3);
    expect(step1.length).toBeLessThan(burstText.length);

    act(() => {
      flushNextFrame(116);
    });
    const step2 = container.querySelector('.mx-markdown')?.textContent ?? '';
    expect(step2.length).toBeGreaterThan(step1.length);

    // Completion snaps synchronously to full text without waiting for remaining frames.
    rerender(
      <MessageBubble
        t={t}
        msg={{ ...baseMsg, text: burstText, streaming: false }}
        detail="vibe"
        client={null}
        onPreviewImage={onPreview}
      />,
    );
    expect(container.querySelector('.mx-markdown')?.textContent).toBe(burstText);
    expect(rafQueue.length).toBe(0);

    // Switching messageKey snaps immediately to the new message text (zero bleed/replay).
    rerender(
      <MessageBubble
        t={t}
        msg={{ ...baseMsg, id: 'm-other', text: 'Brand new reply ready', streaming: true }}
        detail="vibe"
        client={null}
        onPreviewImage={onPreview}
      />,
    );
    expect(container.querySelector('.mx-markdown')?.textContent).toBe('Brand new reply ready');
  });

  it('pins scroll to bottom during streaming advance frames when pinned and respects manual scroll up', () => {
    const msg: ChatMessage = {
      id: 'm-scroll',
      role: 'assistant',
      text: 'Hello ',
      attachments: [],
      tools: [],
      streaming: true,
      createdAt: 1,
    };

    const { container, rerender } = render(
      <ChatTranscript
        t={t}
        threadId="th-scroll"
        messages={[msg]}
        loadingThread={false}
        historyCursor={null}
        detail="vibe"
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    const scroller = container.querySelector('.mx-transcript-scroll') as HTMLDivElement;
    let fakeScrollHeight = 500;
    let currentScrollTop = 0;
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 300 });
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, get: () => fakeScrollHeight });
    Object.defineProperty(scroller, 'scrollTop', {
      configurable: true,
      get: () => currentScrollTop,
      set: (v: number) => {
        currentScrollTop = v;
      },
    });

    // Simulate scrolling near bottom first (pinned = true).
    currentScrollTop = 190;
    fireEvent.scroll(scroller);

    fakeScrollHeight = 700;
    rerender(
      <ChatTranscript
        t={t}
        threadId="th-scroll"
        messages={[{ ...msg, text: 'Hello ' + 'world '.repeat(25) }]}
        loadingThread={false}
        historyCursor={null}
        detail="vibe"
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    act(() => {
      fakeScrollHeight = 820;
      flushNextFrame(16);
    });
    expect(currentScrollTop).toBe(820);

    // User scrolls up away from bottom (distance = 820 - 10 - 300 = 510 >= 72 -> unpinned).
    currentScrollTop = 10;
    fireEvent.scroll(scroller);

    fakeScrollHeight = 960;
    act(() => {
      flushNextFrame(32);
    });
    expect(currentScrollTop).toBe(10);
  });

  it('copies full authoritative text even while streaming helper is mounted', () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.assign(navigator, { clipboard: { writeText } });
    const full = 'Complete markdown body';
    render(
      <MessageBubble
        t={t}
        msg={{ id: 'copy-1', role: 'assistant', text: full, attachments: [], tools: [], streaming: false, createdAt: 1 }}
        detail="vibe"
        client={null}
        onPreviewImage={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.copy }));
    expect(writeText).toHaveBeenCalledWith(full);
  });
});
