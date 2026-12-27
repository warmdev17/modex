import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { FileViewerModal } from '../components/FileViewerModal';
import { GitPanel } from '../components/GitPanel';
import { ModexSelect } from '../components/ModexSelect';
import { SplitChatPane, SplitChatPaneHost } from '../components/SplitChatPane';
import { stringsFor } from '../i18n/strings';
import {
  MAX_QUOTE_CHARS,
  MAX_QUOTE_LINES,
  appendQuoteToDraft,
  formatCodeQuote,
  formatDiffQuote,
} from '../lib/codeQuote';
import type { SessionItem } from '../lib/types';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';
import {
  SPLIT_PANE_RATIO_STORAGE_KEY,
  SPLIT_RATIO_KEY,
  clampSplitRatio,
  loadSplitRatio,
  useSecondaryPane,
} from '../state/useSecondaryPane';

const EN = stringsFor('en');
const VI = stringsFor('vi');

function makeMockClient(callImpl?: (method: string, params: Record<string, unknown>) => Promise<unknown>) {
  const listeners = new Set<(ev: HubEventMsg) => void>();
  const call = vi.fn(callImpl ?? (async () => ({})));
  const client = {
    call,
    onEvent: vi.fn((fn: (ev: HubEventMsg) => void) => {
      listeners.add(fn);
      return () => {
        listeners.delete(fn);
      };
    }),
    emit: (ev: HubEventMsg) => {
      for (const fn of listeners) fn(ev);
    },
    listenerCount: () => listeners.size,
  };
  return client as unknown as ModexWSClient & {
    call: ReturnType<typeof vi.fn>;
    emit: (ev: HubEventMsg) => void;
    listenerCount: () => number;
  };
}

const SAMPLE_SESSIONS: SessionItem[] = [
  {
    id: 't-primary',
    agent: 'codex',
    title: 'Primary Chat',
    workspace: '/repo/modex',
    projectId: 'p1',
    updatedAt: 2000,
  },
  {
    id: 't-secondary',
    agent: 'claude',
    title: 'Secondary Chat',
    workspace: '/repo/modex',
    projectId: 'p1',
    updatedAt: 1000,
  },
];

describe('codeQuote helpers', () => {
  it('formats single-line, multi-line, and reversed-range code quotes', () => {
    const single = formatCodeQuote({
      path: 'src\\main.ts',
      startLine: 12,
      text: 'const x = 1;',
      language: 'ts',
    });
    expect(single).toBe('@src/main.ts#L12\n```ts\nconst x = 1;\n```');

    const range = formatCodeQuote({
      path: 'src/app.tsx',
      startLine: 20,
      endLine: 15,
      text: 'a\nb',
      language: 'tsx',
    });
    expect(range).toBe('@src/app.tsx#L15-L20\n```tsx\na\nb\n```');
  });

  it('expands markdown fence length when snippet contains triple backticks', () => {
    const quoted = formatCodeQuote({
      path: 'README.md',
      startLine: 1,
      endLine: 3,
      text: '```ts\nconsole.log(1)\n```',
      language: 'markdown',
    });
    expect(quoted.startsWith('@README.md#L1-L3\n````markdown\n')).toBe(true);
    expect(quoted.endsWith('\n````')).toBe(true);
  });

  it('clamps code quotes exceeding MAX_QUOTE_LINES and MAX_QUOTE_CHARS', () => {
    const manyLines = Array.from({ length: 65 }, (_, i) => `line ${i + 1}`).join('\n');
    const qLines = formatCodeQuote({ path: 'big.txt', startLine: 1, endLine: 65, text: manyLines });
    const innerMatch = qLines.match(/```\n([\s\S]*?)\n```/);
    expect(innerMatch).toBeTruthy();
    expect(innerMatch![1].split('\n').length).toBe(MAX_QUOTE_LINES);
    expect(qLines).toContain('truncated — 25 more lines');

    const hugeLine = 'x'.repeat(MAX_QUOTE_CHARS + 500);
    const qChars = formatCodeQuote({ path: 'wide.txt', startLine: 1, text: hugeLine });
    const innerChars = qChars.match(/```\n([\s\S]*?)\n```/);
    expect(innerChars).toBeTruthy();
    expect(innerChars![1].length).toBe(MAX_QUOTE_CHARS);
    expect(qChars).toContain('truncated');
  });

  it('formats diff quotes with optional staged tag and line slicing', () => {
    const diff = '@@ -1,3 +1,3 @@\n ctx\n-old\n+new';
    const slice = formatDiffQuote({
      path: 'src/a.go',
      staged: true,
      text: diff,
      startIdx: 3,
      endIdx: 2,
    });
    expect(slice).toBe('@src/a.go (diff, staged)\n```diff\n-old\n+new\n```');

    const unstaged = formatDiffQuote({
      path: 'src/b.go',
      text: '-foo\n+bar',
    });
    expect(unstaged).toBe('@src/b.go (diff)\n```diff\n-foo\n+bar\n```');
  });

  it('appends quotes cleanly to empty and existing drafts', () => {
    expect(appendQuoteToDraft('', '@a.ts#L1\n```ts\nx\n```')).toBe('@a.ts#L1\n```ts\nx\n```\n\n');
    expect(appendQuoteToDraft('Check this   \n', '@a.ts#L1\n```ts\nx\n```')).toBe(
      'Check this\n\n@a.ts#L1\n```ts\nx\n```\n\n',
    );
    expect(appendQuoteToDraft('keep me', '   ')).toBe('keep me');
  });
});

const memoryStorage = new Map<string, string>();
const localStorageMock: Storage = {
  get length() {
    return memoryStorage.size;
  },
  clear() {
    memoryStorage.clear();
  },
  getItem(key: string) {
    return memoryStorage.get(key) ?? null;
  },
  key(index: number) {
    return Array.from(memoryStorage.keys())[index] ?? null;
  },
  removeItem(key: string) {
    memoryStorage.delete(key);
  },
  setItem(key: string, value: string) {
    memoryStorage.set(key, String(value));
  },
};
Object.defineProperty(globalThis, 'localStorage', {
  value: localStorageMock,
  configurable: true,
});

describe('useSecondaryPane', () => {
  beforeEach(() => {
    localStorage.clear();
  });

  it('filters events strictly by secondary thread_id and cleans up listeners on unmount', async () => {
    const client = makeMockClient(async (method) => {
      if (method === 'threads/read') {
        return {
          messages: [{ id: 'm1', role: 'user', text: 'hello secondary' }],
          next_cursor: null,
          thread: { id: 't-secondary', agent: 'claude', workspace: '/repo/modex' },
        };
      }
      return {};
    });

    const { result, unmount } = renderHook(() => useSecondaryPane(client, SAMPLE_SESSIONS));
    expect(client.listenerCount()).toBe(1);

    await act(async () => {
      await result.current.openThread('t-secondary');
    });
    expect(result.current.threadId).toBe('t-secondary');
    expect(result.current.messages).toHaveLength(1);

    act(() => {
      client.emit({
        seq: 1,
        event: 'turn/started',
        params: { thread_id: 't-primary', turn: { id: 'turn-primary' } },
      });
      client.emit({
        seq: 2,
        event: 'item/agentMessage/delta',
        params: { thread_id: 't-primary', itemId: 'p-1', delta: 'PRIMARY LEAK' },
      });
      client.emit({
        seq: 3,
        event: 'item/agentMessage/delta',
        params: { itemId: 'no-tid', delta: 'GLOBAL LEAK' },
      });
      client.emit({
        seq: 4,
        event: 'item/agentMessage/delta',
        params: { thread_id: 't-secondary', is_subagent: true, itemId: 'sub-1', delta: 'SUBAGENT LEAK' },
      });
    });

    expect(result.current.activeTurnId).toBe('');
    expect(result.current.messages).toHaveLength(1);
    expect(result.current.messages.some((m) => m.text.includes('LEAK'))).toBe(false);

    act(() => {
      client.emit({
        seq: 5,
        event: 'turn/started',
        params: { thread_id: 't-secondary', turn: { id: 'turn-sec' } },
      });
      client.emit({
        seq: 6,
        event: 'item/agentMessage/delta',
        params: { thread_id: 't-secondary', itemId: 's-1', delta: 'sec reply' },
      });
      client.emit({
        seq: 7,
        event: 'turn/completed',
        params: { thread_id: 't-secondary', turn: { id: 'turn-sec', status: 'completed' } },
      });
    });

    expect(result.current.activeTurnId).toBe('');
    expect(result.current.messages).toHaveLength(2);
    expect(result.current.messages[1].text).toBe('sec reply');
    expect(result.current.messages[1].streaming).toBe(false);

    unmount();
    expect(client.listenerCount()).toBe(0);
  });

  it('fences stale openThread responses using generation counters', async () => {
    let resolveOld!: (v: unknown) => void;
    let resolveNew!: (v: unknown) => void;
    const client = makeMockClient((method, params) => {
      if (method === 'threads/read' && params.thread_id === 't-old') {
        return new Promise((r) => {
          resolveOld = r;
        });
      }
      if (method === 'threads/read' && params.thread_id === 't-new') {
        return new Promise((r) => {
          resolveNew = r;
        });
      }
      return Promise.resolve({});
    });

    const { result } = renderHook(() => useSecondaryPane(client, SAMPLE_SESSIONS));

    let pOld!: Promise<void>;
    let pNew!: Promise<void>;
    act(() => {
      pOld = result.current.openThread('t-old', { agent: 'codex', workspace: '/repo' });
      pNew = result.current.openThread('t-new', { agent: 'claude', workspace: '/repo' });
    });

    await act(async () => {
      resolveNew({
        messages: [{ id: 'new-1', role: 'user', text: 'fresh session' }],
        next_cursor: null,
        thread: { id: 't-new', agent: 'claude', workspace: '/repo' },
      });
      await pNew;
    });

    await act(async () => {
      resolveOld({
        messages: [{ id: 'old-1', role: 'user', text: 'stale session' }],
        next_cursor: null,
        thread: { id: 't-old', agent: 'codex', workspace: '/repo' },
      });
      await pOld;
    });

    expect(result.current.threadId).toBe('t-new');
    expect(result.current.messages.map((m) => m.text)).toEqual(['fresh session']);
  });

  it('auto-backfills pure-activity pages up to 7 extra pages with duplicate-cursor guard', async () => {
    const requestedCursors: Array<string | undefined> = [];
    const client = makeMockClient(async (method, params) => {
      if (method !== 'threads/read') return {};
      const cur = typeof params.cursor === 'string' ? params.cursor : undefined;
      requestedCursors.push(cur);
      if (!cur) {
        return {
          messages: [{ id: 'cmd-0', role: 'tool', command: 'ls', status: 'completed' }],
          next_cursor: 'c1',
          thread: { id: 't-secondary', agent: 'claude', workspace: '/repo/modex' },
        };
      }
      if (cur === 'c1') {
        return {
          messages: [{ id: 'cmd-1', role: 'tool', command: 'pwd', status: 'completed' }],
          next_cursor: 'c2',
        };
      }
      return {
        messages: [{ id: 'u1', role: 'user', text: 'real user prompt' }],
        next_cursor: 'c2',
      };
    });

    const { result } = renderHook(() => useSecondaryPane(client, SAMPLE_SESSIONS));
    await act(async () => {
      await result.current.openThread('t-secondary');
    });

    expect(requestedCursors).toEqual([undefined, 'c1', 'c2']);
    expect(result.current.messages.some((m) => m.text === 'real user prompt')).toBe(true);
    expect(result.current.historyCursor).toBeNull();
  });

  it('stops pure-activity backfill when cursor repeats or hits 7 extra pages', async () => {
    let calls = 0;
    const client = makeMockClient(async () => {
      calls += 1;
      return {
        messages: [{ id: `tool-${calls}`, role: 'tool', command: 'echo', status: 'completed' }],
        next_cursor: `page-${calls}`,
        thread: { id: 't-secondary', agent: 'claude', workspace: '/repo/modex' },
      };
    });

    const { result } = renderHook(() => useSecondaryPane(client, SAMPLE_SESSIONS));
    await act(async () => {
      await result.current.openThread('t-secondary');
    });
    expect(calls).toBe(8);
  });

  it('clamps and persists split ratio and supports swapWithPrimary', async () => {
    const client = makeMockClient(async (method, params) => {
      if (method === 'threads/read') {
        const tid = String(params.thread_id);
        return {
          messages: [{ id: `m-${tid}`, role: 'user', text: tid }],
          next_cursor: null,
          thread: { id: tid, agent: tid === 't-secondary' ? 'claude' : 'codex', workspace: '/repo/modex' },
        };
      }
      return {};
    });

    const { result } = renderHook(() => useSecondaryPane(client, SAMPLE_SESSIONS));
    act(() => {
      result.current.setRatio(0.95);
    });
    expect(result.current.ratio).toBe(0.7);
    expect(Number.parseFloat(localStorage.getItem(SPLIT_PANE_RATIO_STORAGE_KEY) || '0')).toBeCloseTo(0.7, 3);

    act(() => {
      result.current.setRatio(0.05);
    });
    expect(result.current.ratio).toBe(0.3);

    await act(async () => {
      await result.current.openThread('t-secondary', { agent: 'claude', workspace: '/repo/modex' });
    });

    const openPrimary = vi.fn();
    await act(async () => {
      await result.current.swapWithPrimary('t-primary', openPrimary, {
        agent: 'codex',
        workspace: '/repo/modex',
      });
    });

    expect(openPrimary).toHaveBeenCalledWith('t-secondary', { agent: 'claude', workspace: '/repo/modex' });
    expect(result.current.threadId).toBe('t-primary');
    expect(SPLIT_RATIO_KEY).toBe(SPLIT_PANE_RATIO_STORAGE_KEY);
    expect(clampSplitRatio(0.95)).toBe(0.7);
    expect(loadSplitRatio()).toBeCloseTo(0.3, 3);
  });

  it('resets pendingTurn when turn/start ack returns neither completed status nor a non-empty turn id', async () => {
    const client = makeMockClient(async (method) => {
      if (method === 'threads/read') {
        return {
          messages: [],
          next_cursor: null,
          thread: { id: 't-secondary', agent: 'claude', workspace: '/repo/modex' },
        };
      }
      if (method === 'turn/start') {
        return { turn: { id: '   ', status: 'in_progress' } };
      }
      return {};
    });

    const { result } = renderHook(() => useSecondaryPane(client, SAMPLE_SESSIONS));
    await act(async () => {
      await result.current.openThread('t-secondary');
    });

    let ok = false;
    await act(async () => {
      ok = await result.current.send('hello');
    });
    expect(ok).toBe(true);
    expect(result.current.pendingTurn).toBe(false);
    expect(result.current.stopping).toBe(false);
    expect(result.current.activeTurnId).toBe('');
  });
});

describe('SplitChatPane', () => {
  it('renders empty state session picker and fires onSelectSession / onClose', () => {
    const onSelectSession = vi.fn();
    const onClose = vi.fn();
    render(
      <SplitChatPane
        t={EN}
        client={null}
        connected={false}
        sessions={SAMPLE_SESSIONS}
        primaryThreadId="t-primary"
        threadId=""
        agent=""
        messages={[]}
        loading={false}
        loadingOlder={false}
        historyCursor={null}
        activeTurnId=""
        pendingTurn={false}
        stopping={false}
        draft=""
        error=""
        onChangeDraft={vi.fn()}
        onSelectSession={onSelectSession}
        onSwap={vi.fn()}
        onClose={onClose}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    expect(screen.getByText(EN.splitPaneEmptyTitle)).toBeTruthy();
    expect(screen.getByText(EN.splitPanePrimaryBadge)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: /Secondary Chat/i }));
    expect(onSelectSession).toHaveBeenCalledWith(SAMPLE_SESSIONS[1]);
    fireEvent.click(screen.getByRole('button', { name: EN.close }));
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('invokes onSwap, onSend on Enter, and onInterrupt when busy', () => {
    const onSwap = vi.fn();
    const onSend = vi.fn();
    const onInterrupt = vi.fn();
    const { rerender } = render(
      <SplitChatPane
        t={EN}
        client={null}
        connected={true}
        sessions={SAMPLE_SESSIONS}
        primaryThreadId="t-primary"
        threadId="t-secondary"
        agent="claude"
        messages={[{ id: 'm1', role: 'user', text: 'hi', attachments: [], tools: [], createdAt: 1 }]}
        loading={false}
        loadingOlder={false}
        historyCursor={null}
        activeTurnId=""
        pendingTurn={false}
        stopping={false}
        draft="follow up"
        error=""
        onChangeDraft={vi.fn()}
        onSelectSession={vi.fn()}
        onSwap={onSwap}
        onClose={vi.fn()}
        onSend={onSend}
        onInterrupt={onInterrupt}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: EN.splitPaneSwap }));
    expect(onSwap).toHaveBeenCalledTimes(1);

    const textarea = screen.getByLabelText(EN.splitPanePlaceholder);
    fireEvent.keyDown(textarea, { key: 'Enter', shiftKey: true });
    expect(onSend).not.toHaveBeenCalled();
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSend).toHaveBeenCalledTimes(1);

    rerender(
      <SplitChatPane
        t={EN}
        client={null}
        connected={true}
        sessions={SAMPLE_SESSIONS}
        primaryThreadId="t-primary"
        threadId="t-secondary"
        agent="claude"
        messages={[]}
        loading={false}
        loadingOlder={false}
        historyCursor={null}
        activeTurnId="turn-1"
        pendingTurn={false}
        stopping={false}
        draft=""
        error="rate limited"
        onChangeDraft={vi.fn()}
        onSelectSession={vi.fn()}
        onSwap={onSwap}
        onClose={vi.fn()}
        onSend={onSend}
        onInterrupt={onInterrupt}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    expect(screen.getByRole('alert').textContent).toBe('rate limited');
    fireEvent.click(screen.getByRole('button', { name: EN.stop }));
    expect(onInterrupt).toHaveBeenCalledTimes(1);
  });

  it('preserves secondary thread, messages, and draft when hidden with display: none for maximize', async () => {
    const client = makeMockClient(async (method) => {
      if (method === 'threads/read') {
        return {
          messages: [{ id: 'm1', role: 'user', text: 'kept message' }],
          next_cursor: null,
          thread: { id: 't-secondary', agent: 'claude', workspace: '/repo/modex' },
        };
      }
      return {};
    });

    const req = { threadId: 't-secondary', agent: 'claude', workspace: '/repo/modex', nonce: 1 };
    const renderWrapper = (hidden: boolean) => (
      <div style={hidden ? { display: 'none' } : undefined}>
        <SplitChatPaneHost
          t={EN}
          client={client}
          connected
          agents={[]}
          sessions={SAMPLE_SESSIONS}
          primaryThreadId="t-primary"
          primaryAgent="codex"
          primaryWorkspace="/repo/modex"
          requestedTarget={req}
          onOpenPrimary={vi.fn()}
          onClose={vi.fn()}
          onPreviewImage={vi.fn()}
        />
      </div>
    );

    const { rerender } = render(renderWrapper(false));
    await waitFor(() => expect(screen.getByText('kept message')).toBeTruthy());
    const textarea = screen.getByLabelText(EN.splitPanePlaceholder) as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'unsent secondary draft' } });

    rerender(renderWrapper(true));
    rerender(renderWrapper(false));

    expect(screen.getByText('kept message')).toBeTruthy();
    expect((screen.getByLabelText(EN.splitPanePlaceholder) as HTMLTextAreaElement).value).toBe(
      'unsent secondary draft',
    );
    expect(client.call.mock.calls.filter(([m]) => m === 'threads/read')).toHaveLength(1);
  });

  it('uses floating composer card without stray mode dot in SplitChatPane header', () => {
    const { container } = render(
      <SplitChatPane
        t={EN}
        client={null}
        connected={true}
        sessions={SAMPLE_SESSIONS}
        primaryThreadId="t-primary"
        threadId="t-secondary"
        agent="claude"
        model="claude-sonnet-4"
        messages={[]}
        loading={false}
        loadingOlder={false}
        historyCursor={null}
        activeTurnId=""
        pendingTurn={false}
        stopping={false}
        draft=""
        error=""
        onChangeDraft={vi.fn()}
        onSelectSession={vi.fn()}
        onSwap={vi.fn()}
        onClose={vi.fn()}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );

    expect(container.querySelector('.mx-split-composer-card')).not.toBeNull();
    expect(container.querySelector('.mx-split-pane-head .mx-mode-dot')).toBeNull();
    expect(container.querySelector('.mx-split-composer-meta-text')?.textContent).toBe('claude-sonnet-4');
  });

  it('renders mode dot on quiet ModexSelect unless hideDot is set', () => {
    const { container, rerender } = render(
      <ModexSelect
        quiet
        value="auto"
        options={[{ value: 'auto', label: 'Auto' }]}
        onChange={vi.fn()}
      />,
    );
    expect(container.querySelector('.mx-mode-dot')).not.toBeNull();

    rerender(
      <ModexSelect
        quiet
        hideDot
        value="auto"
        options={[{ value: 'auto', label: 'Auto' }]}
        onChange={vi.fn()}
      />,
    );
    expect(container.querySelector('.mx-mode-dot')).toBeNull();
  });

  it('preserves compact mode pill and single-divider split-pane CSS invariants', async () => {
    const readSrc = async (relPath: string): Promise<string> => {
      const fsSpec = 'node:fs';
      const fsMod = (await import(/* @vite-ignore */ fsSpec)) as {
        readFileSync: (path: URL, encoding: 'utf8') => string;
      };
      return fsMod.readFileSync(new URL(relPath, import.meta.url), 'utf8');
    };
    const [controlsCss, glassyCss, splitCss] = await Promise.all([
      readSrc('../styles/controls.css'),
      readSrc('../styles/glassy.css'),
      readSrc('../styles/splitAndQuote.css'),
    ]);
    const modeBlock = controlsCss.match(/\.mx-mode-select\s*\{[^}]*\}/)?.[0] ?? '';
    const modeTriggerBlock = controlsCss.match(/\.mx-mode-select\s+\.mx-select-trigger\s*\{[^}]*\}/)?.[0] ?? '';
    expect(modeBlock).not.toContain('min-width: 112px');
    expect(modeTriggerBlock).toContain('width: auto');
    expect(modeTriggerBlock).not.toContain('justify-content: space-between');

    const pulseBlock = glassyCss.match(/:root\[data-ui-style='glassy'\]\s+\.mx-composer-pulse\s*\{[^}]*\}/)?.[0] ?? '';
    expect(pulseBlock).toContain('background: transparent');
    expect(pulseBlock).toContain('border: none');

    const splitPaneBlock = splitCss.match(/^\.mx-split-pane\s*\{[^}]*\}/m)?.[0] ?? '';
    expect(splitPaneBlock).not.toContain('border-left:');
  });
});

describe('FileViewerModal and GitPanel Quote-to-Composer', () => {
  it('supports line click, Shift+click range, Escape clear, and quote emission in FileViewerModal', async () => {
    const client = {
      fetchWorkspaceFile: vi.fn().mockResolvedValue({
        source: 'workspace',
        kind: 'code',
        name: 'demo.ts',
        path: '/repo/src/demo.ts',
        relative_path: 'src/demo.ts',
        size: 40,
        mime: 'text/typescript',
        language: 'typescript',
        content: 'const a = 1;\nconst b = 2;\nconst c = 3;\nconst d = 4;',
      }),
      createMediaTicket: vi.fn(),
    } as unknown as ModexWSClient;
    const onQuote = vi.fn();
    const onClose = vi.fn();

    render(
      <FileViewerModal
        t={EN}
        target={{ source: 'workspace', workspace: '/repo', path: 'src/demo.ts', name: 'demo.ts' }}
        client={client}
        variant="modal"
        onClose={onClose}
        onQuoteToComposer={onQuote}
      />,
    );

    await waitFor(() => expect(screen.getByRole('button', { name: 'Line 1' })).toBeTruthy());

    fireEvent.click(screen.getByRole('button', { name: 'Line 2' }));
    expect(screen.getByRole('button', { name: 'Ask about L2' })).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Line 4' }), { shiftKey: true });
    expect(screen.getByRole('button', { name: 'Ask about L2–L4' })).toBeTruthy();

    fireEvent.keyDown(window, { key: 'Escape' });
    expect(screen.queryByRole('button', { name: /Ask about/i })).toBeNull();
    expect(onClose).not.toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: 'Line 1' }));
    fireEvent.click(screen.getByRole('button', { name: 'Line 2' }), { shiftKey: true });
    fireEvent.click(screen.getByRole('button', { name: 'Ask about L1–L2' }));

    expect(onQuote).toHaveBeenCalledWith('@src/demo.ts#L1-L2\n```typescript\nconst a = 1;\nconst b = 2;\n```');
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('supports clicking diff lines and emitting diff quote in GitPanel (Vietnamese copy)', async () => {
    const client = makeMockClient(async (method) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          repo_root: '/repo',
          branch: 'main',
          staged_files: [],
          unstaged_files: [{ path: 'src/app.ts', status: 'M', staged: false }],
          total_files: 1,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'main', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      if (method === 'git/diff') return { diff: '@@ -1,2 +1,2 @@\n-oldLine()\n+newLine()' };
      return {};
    });
    const onQuote = vi.fn();

    render(
      <GitPanel
        t={VI}
        client={client}
        activeThreadId="t1"
        workspace="/repo"
        onQuoteToComposer={onQuote}
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByText('src/app.ts')).toBeTruthy());
    fireEvent.click(screen.getByText('src/app.ts'));

    await waitFor(() => expect(screen.getByText(/@@ -1,2 \+1,2 @@/)).toBeTruthy());
    const diffRows = document.querySelectorAll('.mx-diff-line');
    expect(diffRows.length).toBe(3);

    fireEvent.click(diffRows[1]);
    await waitFor(() => expect(screen.getByRole('button', { name: VI.askAboutDiff })).toBeTruthy());
    const updatedRows = document.querySelectorAll('.mx-diff-line');
    fireEvent.click(updatedRows[2], { shiftKey: true });

    const askBtn = screen.getByRole('button', { name: VI.askAboutDiff });
    fireEvent.click(askBtn);

    expect(onQuote).toHaveBeenCalledWith('@src/app.ts (diff)\n```diff\n-oldLine()\n+newLine()\n```');
  });
});
