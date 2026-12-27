import { act, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { GitPanel } from '../components/GitPanel';
import { GlobalSearchModal } from '../components/GlobalSearchModal';
import { SessionInsightsCard } from '../components/SessionInsightsCard';
import { SessionInspector } from '../components/SessionInspector';
import { stringsFor } from '../i18n/strings';
import { scanRemoteThreads, searchAcrossSessions } from '../lib/globalSearch';
import { computeSessionInsights } from '../lib/sessionInsights';
import { parseSideBySideDiff } from '../lib/sideBySideDiff';
import type { ChatMessage, SessionItem, SessionUsage } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';
import {
  BOOKMARKS_STORAGE_KEY,
  MAX_BOOKMARKS_PER_HOST,
  isBookmarked,
  listThreadBookmarks,
  loadBookmarks,
  pruneThreadBookmarks,
  removeBookmark,
  saveBookmarks,
  toggleBookmark,
} from '../state/bookmarks';

const EN = stringsFor('en');
const VI = stringsFor('vi');

function makeMockClient(callImpl?: (method: string, params: Record<string, unknown>) => Promise<unknown>) {
  const call = vi.fn(callImpl ?? (async () => ({})));
  return { call } as unknown as ModexWSClient & { call: ReturnType<typeof vi.fn> };
}

describe('sideBySideDiff', () => {
  it('pairs consecutive deletions and additions, tracks line numbers across hunks, and tokenizes code', () => {
    const diff = [
      'diff --git a/src/demo.ts b/src/demo.ts',
      'index 111..222 100644',
      '--- a/src/demo.ts',
      '+++ b/src/demo.ts',
      '@@ -10,4 +10,5 @@',
      ' const keep = 1;',
      '-const oldVal = 2;',
      '+const newVal = 3;',
      '+const extra = 4;',
      ' export { keep };',
      '\\ No newline at end of file',
      '@@ -25,2 +26,1 @@',
      '-removeMe();',
      ' stay();',
    ].join('\n');

    const rows = parseSideBySideDiff(diff, 'src/demo.ts');
    const headers = rows.filter((r) => r.type === 'header');
    const hunks = rows.filter((r) => r.type === 'hunk');
    const changes = rows.filter((r) => r.type === 'change');

    expect(headers).toHaveLength(5);
    expect(hunks).toHaveLength(2);

    // First hunk context + paired mod + pure add + context
    expect(rows[5].type).toBe('context');
    expect(rows[5].left?.lineNo).toBe(10);
    expect(rows[5].right?.lineNo).toBe(10);
    expect(rows[5].left?.tokens?.some((t) => t.role === 'keyword' && t.text === 'const')).toBe(true);

    expect(changes[0].left?.lineNo).toBe(11);
    expect(changes[0].left?.text).toBe('const oldVal = 2;');
    expect(changes[0].left?.sourceIndex).toBe(6);
    expect(changes[0].right?.lineNo).toBe(11);
    expect(changes[0].right?.text).toBe('const newVal = 3;');
    expect(changes[0].right?.sourceIndex).toBe(7);

    // Unequal add count leaves left side undefined
    expect(changes[1].left).toBeUndefined();
    expect(changes[1].right?.lineNo).toBe(12);
    expect(changes[1].right?.text).toBe('const extra = 4;');
    expect(changes[1].right?.sourceIndex).toBe(8);

    // Second hunk pure deletion leaves right side undefined
    expect(changes[2].left?.lineNo).toBe(25);
    expect(changes[2].left?.text).toBe('removeMe();');
    expect(changes[2].right).toBeUndefined();

    // Context line after deletion preserves shifted old/new line numbers
    const lastRow = rows[rows.length - 1];
    expect(lastRow.type).toBe('context');
    expect(lastRow.left?.lineNo).toBe(26);
    expect(lastRow.right?.lineNo).toBe(26);
  });

  it('handles empty, CRLF, and non-diff status text cleanly', () => {
    expect(parseSideBySideDiff('')).toEqual([]);
    expect(parseSideBySideDiff('(binary file)', 'img.png')).toEqual([
      { type: 'header', raw: '(binary file)', sourceIndex: 0 },
    ]);
    const crlf = '@@ -1,1 +1,1 @@\r\n-a\r\n+b\r\n';
    const rows = parseSideBySideDiff(crlf, 'file.txt');
    expect(rows).toHaveLength(2);
    expect(rows[1].type).toBe('change');
    expect(rows[1].left?.text).toBe('a');
    expect(rows[1].right?.text).toBe('b');
    expect(rows[1].left?.tokens).toBeNull();
  });

  it('classifies ---foo, +++count, and ---- inside active hunks as del/add using hunk counts', () => {
    const diff = [
      'diff --git a/src/counter.ts b/src/counter.ts',
      'index aaa..bbb 100644',
      '--- a/src/counter.ts',
      '+++ b/src/counter.ts',
      '@@ -10,3 +10,3 @@',
      '---foo',
      '----',
      '+++count',
      '+++bar',
      ' keep();',
      '--- a/src/next.ts',
      '+++ b/src/next.ts',
    ].join('\n');

    const rows = parseSideBySideDiff(diff, 'src/counter.ts');
    const changes = rows.filter((r) => r.type === 'change');
    const headers = rows.filter((r) => r.type === 'header');

    expect(changes).toHaveLength(2);
    expect(changes[0].left?.kind).toBe('del');
    expect(changes[0].left?.lineNo).toBe(10);
    expect(changes[0].left?.text).toBe('--foo');
    expect(changes[0].right?.kind).toBe('add');
    expect(changes[0].right?.lineNo).toBe(10);
    expect(changes[0].right?.text).toBe('++count');

    expect(changes[1].left?.kind).toBe('del');
    expect(changes[1].left?.lineNo).toBe(11);
    expect(changes[1].left?.text).toBe('---');
    expect(changes[1].right?.kind).toBe('add');
    expect(changes[1].right?.lineNo).toBe(11);
    expect(changes[1].right?.text).toBe('++bar');

    const lastCtx = rows.find((r) => r.type === 'context');
    expect(lastCtx?.left?.lineNo).toBe(12);
    expect(lastCtx?.right?.lineNo).toBe(12);

    // File headers outside the completed hunk stay classified as header rows.
    expect(headers.map((h) => h.raw)).toEqual([
      'diff --git a/src/counter.ts b/src/counter.ts',
      'index aaa..bbb 100644',
      '--- a/src/counter.ts',
      '+++ b/src/counter.ts',
      '--- a/src/next.ts',
      '+++ b/src/next.ts',
    ]);
  });
});

describe('GitPanel split diff & agent commit', () => {
  it('toggles between Unified and Split diff views, keeps quoting working, and fires Draft commit with Agent', async () => {
    const client = makeMockClient(async (method) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          repo_root: '/repo',
          branch: 'feat/v124',
          staged_files: [{ path: 'src/index.ts', status: 'M', staged: true }],
          unstaged_files: [],
          total_files: 1,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'feat/v124', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      if (method === 'git/diff') {
        return { diff: '@@ -1,2 +1,3 @@\n keep();\n-oldCall();\n+newCall();\n+extraCall();' };
      }
      return {};
    });

    const onQuote = vi.fn();
    const onAskAgentCommit = vi.fn();

    render(
      <GitPanel
        t={EN}
        client={client}
        activeThreadId="t-1"
        workspace="/repo"
        onQuoteToComposer={onQuote}
        onAskAgentCommit={onAskAgentCommit}
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByText('src/index.ts')).toBeTruthy());

    // Agent commit button is shown because stagedFiles.length > 0
    fireEvent.click(screen.getByRole('button', { name: /Draft commit with Agent/i }));
    expect(onAskAgentCommit).toHaveBeenCalledTimes(1);
    expect(onAskAgentCommit.mock.calls[0][0]).toContain('src/index.ts');
    expect(onAskAgentCommit.mock.calls[0][0]).toContain('feat/v124');
    expect(onAskAgentCommit.mock.calls[0][0]).toMatch(/Conventional Commit/i);

    // Open diff (defaults to Unified)
    fireEvent.click(screen.getByText('src/index.ts'));
    await waitFor(() => expect(screen.getByRole('button', { name: 'Split' })).toBeTruthy());
    expect(screen.getByRole('button', { name: 'Unified' }).getAttribute('aria-pressed')).toBe('true');

    // Switch to Split
    fireEvent.click(screen.getByRole('button', { name: 'Split' }));
    expect(screen.getByTestId('mx-diff-split-grid')).toBeTruthy();
    expect(screen.getByRole('button', { name: 'Split' }).getAttribute('aria-pressed')).toBe('true');

    // Quote works in Split mode using original diff line indices
    const splitGrid = screen.getByTestId('mx-diff-split-grid');
    const delCell = splitGrid.querySelector('.mx-diff-line.del') as HTMLElement;
    const addCells = splitGrid.querySelectorAll('.mx-diff-line.add');
    expect(delCell).toBeTruthy();
    expect(addCells.length).toBe(2);

    fireEvent.click(delCell);
    fireEvent.click(addCells[0], { shiftKey: true });
    fireEvent.click(screen.getByRole('button', { name: EN.askAboutDiff }));

    expect(onQuote).toHaveBeenCalledWith(
      '@src/index.ts (diff, staged)\n```diff\n-oldCall();\n+newCall();\n```',
    );
  });

  it('keeps Draft commit with Agent mounted and disabled when nothing is staged and falls back to onQuoteToComposer when staged', async () => {
    const client = makeMockClient(async (method) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          branch: 'main',
          staged_files: [],
          unstaged_files: [{ path: 'README.md', status: 'M', staged: false }],
          total_files: 1,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'main', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      return {};
    });

    const onQuoteEmpty = vi.fn();
    const { unmount } = render(
      <GitPanel
        t={EN}
        client={client}
        activeThreadId="t-empty"
        workspace="/repo"
        onQuoteToComposer={onQuoteEmpty}
        onToast={vi.fn()}
      />,
    );
    await waitFor(() => expect(screen.getByText('README.md')).toBeTruthy());
    const disabledDraftBtn = screen.getByRole('button', { name: /Draft commit with Agent/i }) as HTMLButtonElement;
    expect(disabledDraftBtn.disabled).toBe(true);
    fireEvent.click(disabledDraftBtn);
    expect(onQuoteEmpty).not.toHaveBeenCalled();
    unmount();

    const stagedClient = makeMockClient(async (method) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          branch: 'main',
          staged_files: [{ path: 'a.go', status: 'A', staged: true }],
          unstaged_files: [],
          total_files: 1,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'main', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      return {};
    });
    const onQuoteFallback = vi.fn();
    render(
      <GitPanel
        t={EN}
        client={stagedClient}
        activeThreadId="t-staged"
        workspace="/repo"
        onQuoteToComposer={onQuoteFallback}
        onToast={vi.fn()}
      />,
    );
    await waitFor(() => expect(screen.getByRole('button', { name: /Draft commit with Agent/i })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: /Draft commit with Agent/i }));
    expect(onQuoteFallback).toHaveBeenCalledTimes(1);
    expect(onQuoteFallback.mock.calls[0][0]).toContain('a.go');
  });
});

describe('globalSearch', () => {
  const threads: SessionItem[] = [
    { id: 't1', agent: 'codex', title: 'Alpha release', workspace: '/ws', projectId: 'p1', updatedAt: 100 },
    { id: 't2', agent: 'claude', title: 'Fix layout', workspace: '/ws', projectId: 'p2', updatedAt: 200 },
    { id: 't3', agent: 'codex', title: 'Release', workspace: '/ws', projectId: 'p1', updatedAt: 50 },
  ];
  const projectNameById = {
    p1: 'Modex Core',
    p2: 'Hòa Bình UI',
  };
  const messagesByThread: Record<string, ChatMessage[]> = {
    t2: [
      {
        id: 'm1',
        role: 'assistant',
        text: 'Prefix text '.repeat(18) + 'hoà bình tone normalization works cleanly ' + 'trailing '.repeat(12),
        attachments: [],
        tools: [],
        createdAt: 250,
      },
      {
        id: 'm2',
        role: 'user',
        text: 'Let us prepare the release notes soon',
        attachments: [],
        tools: [],
        createdAt: 260,
      },
    ],
  };

  it('ranks title exact > title substring > project > message hits and normalizes Vietnamese NFC/NFD tone placement', () => {
    const releaseHits = searchAcrossSessions({
      query: 'release',
      threads,
      messagesByThread,
      projectNameById,
    });
    expect(releaseHits[0].threadId).toBe('t3');
    expect(releaseHits[0].source).toBe('title');
    expect(releaseHits[1].threadId).toBe('t1');
    expect(releaseHits[1].source).toBe('title');
    expect(releaseHits[2].threadId).toBe('t2');
    expect(releaseHits[2].source).toBe('message');

    // Query with NFD decomposed Vietnamese and alternate tone placement ("hoà" vs "hòa")
    const nfdQuery = 'ho\u0061\u0300 bi\u0300nh';
    const viHits = searchAcrossSessions({
      query: nfdQuery,
      threads,
      messagesByThread,
      projectNameById,
    });
    expect(viHits.length).toBeGreaterThanOrEqual(2);
    expect(viHits[0].source).toBe('project');
    expect(viHits[0].threadId).toBe('t2');
    expect(viHits[1].source).toBe('message');
    expect(viHits[1].snippet).toContain('hoà bình');
  });

  it('scans remote threads with bounded concurrency, error resilience, and abort cancellation', async () => {
    let active = 0;
    let maxActive = 0;
    const called: string[] = [];
    const client = makeMockClient(async (method, params) => {
      expect(method).toBe('threads/read');
      const id = String(params.thread_id);
      called.push(id);
      active += 1;
      maxActive = Math.max(maxActive, active);
      await new Promise((r) => setTimeout(r, 15));
      active -= 1;
      if (id === 'r2') throw new Error('rpc boom');
      return {
        messages: [
          { id: `${id}-m1`, role: 'assistant', text: id === 'r1' || id === 'r4' ? 'needle in remote' : 'unrelated' },
        ],
      };
    });

    const ids = ['r1', 'r2', 'r3', 'r4', 'r5'];
    const res = await scanRemoteThreads({
      client,
      threadIds: ids,
      query: 'needle',
      concurrency: 3,
      limit: 4,
    });

    expect(called).toHaveLength(4);
    expect(maxActive).toBeLessThanOrEqual(3);
    expect(res.errors).toBe(1);
    expect(res.scanned).toBe(4);
    expect(res.aborted).toBe(false);
    expect(res.hits.map((h) => h.threadId).sort()).toEqual(['r1', 'r4']);
    expect(res.hits.every((h) => h.remote)).toBe(true);

    // Abort mid-scan returns promptly with partial results
    const ctrl = new AbortController();
    const slowClient = makeMockClient(async (_method, params) => {
      const id = String(params.thread_id);
      if (id === 'fast') {
        return { messages: [{ id: 'fm1', role: 'user', text: 'partial needle match' }] };
      }
      await new Promise((r) => setTimeout(r, 200));
      return { messages: [{ id: 'sm1', role: 'user', text: 'late needle match' }] };
    });

    const partial = await scanRemoteThreads({
      client: slowClient,
      threadIds: ['fast', 'slow'],
      query: 'needle',
      concurrency: 1,
      signal: ctrl.signal,
      onProgress: ({ scanned }) => {
        if (scanned === 1) ctrl.abort();
      },
    });
    expect(partial.aborted).toBe(true);
    expect(partial.hits).toHaveLength(1);
    expect(partial.hits[0].threadId).toBe('fast');
  });
});

function createMemoryStorage(): Storage {
  const store = new Map<string, string>();
  return {
    get length() {
      return store.size;
    },
    clear: () => store.clear(),
    getItem: (key: string) => store.get(key) ?? null,
    key: (idx: number) => Array.from(store.keys())[idx] ?? null,
    removeItem: (key: string) => {
      store.delete(key);
    },
    setItem: (key: string, value: string) => {
      store.set(key, String(value));
    },
  };
}

describe('GlobalSearchModal', () => {
  const threads: SessionItem[] = [
    { id: 's1', agent: 'codex', title: 'Auth refactor', workspace: '/repo', projectId: 'p1', updatedAt: 10 },
    { id: 's2', agent: 'claude', title: 'Older thread', workspace: '/repo', projectId: 'p1', updatedAt: 5 },
  ];
  const projectNameById = { p1: 'Modex' };
  const messagesByThread: Record<string, ChatMessage[]> = {
    s1: [
      { id: 'm1', role: 'assistant', text: 'Updated jwt verification flow', attachments: [], tools: [], createdAt: 12 },
    ],
  };

  it('supports keyboard navigation, highlighting, selection, Escape close, and remote scan merge', async () => {
    const client = makeMockClient(async () => ({
      messages: [{ id: 'rm1', role: 'assistant', text: 'Need jwt refresh rotation in older session' }],
    }));
    const onSelect = vi.fn();
    const onClose = vi.fn();

    render(
      <GlobalSearchModal
        open
        threads={threads}
        messagesByThread={messagesByThread}
        projectNameById={projectNameById}
        client={client}
        onSelect={onSelect}
        onClose={onClose}
      />,
    );

    const dialog = screen.getByRole('dialog');
    expect(dialog.getAttribute('aria-modal')).toBe('true');

    const input = screen.getByRole('textbox');
    fireEvent.change(input, { target: { value: 'jwt' } });

    const marks = dialog.querySelectorAll('mark.mx-search-hl');
    expect(marks.length).toBeGreaterThanOrEqual(1);

    // Trigger remote scan for uncached thread s2
    fireEvent.click(screen.getByRole('button', { name: /Scan uncached sessions/i }));
    await waitFor(() => expect(screen.getByRole('option', { name: /Older thread/i })).toBeTruthy());

    // Keyboard down + Enter selects second hit (s2 is older than s1 with equal score)
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    fireEvent.keyDown(input, { key: 'Enter' });

    expect(onSelect).toHaveBeenCalledTimes(1);
    expect(onSelect.mock.calls[0][0].threadId).toBe('s2');
    expect(onSelect.mock.calls[0][0].remote).toBe(true);
    expect(onClose).toHaveBeenCalledTimes(1);
  });

  it('closes cleanly on Escape and shows empty state', () => {
    const onClose = vi.fn();
    render(<GlobalSearchModal open threads={threads} onSelect={vi.fn()} onClose={onClose} />);
    const input = screen.getByRole('textbox');
    expect(screen.getByText(/Type to search session titles/i)).toBeTruthy();
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
  });
});

describe('bookmarks store', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('persists under modex.bookmarks.v1, isolates hosts, toggles, lists, removes, and prunes', () => {
    const added = toggleBookmark('host-a', {
      threadId: 't1',
      messageId: 'm1',
      role: 'assistant',
      snippet: 'Important answer',
      threadTitle: 'Debug run',
      createdAt: 1000,
    });
    expect(added.bookmarked).toBe(true);
    expect(isBookmarked('host-a', 't1', 'm1')).toBe(true);
    expect(isBookmarked('host-b', 't1', 'm1')).toBe(false);

    const raw = globalThis.localStorage.getItem(BOOKMARKS_STORAGE_KEY);
    expect(raw).toBeTruthy();

    toggleBookmark('host-a', {
      threadId: 't2',
      messageId: 'm2',
      role: 'user',
      snippet: 'Second thread note',
      createdAt: 2000,
    });
    expect(listThreadBookmarks('host-a', 't1')).toHaveLength(1);

    const pruned = pruneThreadBookmarks('host-a', ['t1']);
    expect(pruned.map((b) => b.threadId)).toEqual(['t1']);

    removeBookmark('host-a', 't1', 'm1');
    expect(loadBookmarks('host-a')).toEqual([]);

    const toggledBack = toggleBookmark('host-a', {
      threadId: 't3',
      messageId: 'm3',
      snippet: 'Toggle test',
      createdAt: 3000,
    });
    expect(toggledBack.bookmarked).toBe(true);
    const toggledOff = toggleBookmark('host-a', {
      threadId: 't3',
      messageId: 'm3',
      snippet: 'Toggle test',
      createdAt: 3001,
    });
    expect(toggledOff.bookmarked).toBe(false);
  });

  it('caps bookmarks at 200 per host evicting oldest entries', () => {
    const entries = Array.from({ length: MAX_BOOKMARKS_PER_HOST + 15 }, (_, i) => ({
      id: `t1:m-${i}`,
      threadId: 't1',
      messageId: `m-${i}`,
      snippet: `msg ${i}`,
      createdAt: 1000 + i,
    }));
    const saved = saveBookmarks('host-cap', entries);
    expect(saved).toHaveLength(MAX_BOOKMARKS_PER_HOST);
    expect(saved[0].messageId).toBe(`m-${MAX_BOOKMARKS_PER_HOST + 14}`);
    expect(saved.some((b) => b.messageId === 'm-0')).toBe(false);
    expect(saved.some((b) => b.messageId === 'm-14')).toBe(false);
    expect(saved.some((b) => b.messageId === 'm-15')).toBe(true);
  });

  it('handles corrupted JSON and missing localStorage without throwing', () => {
    globalThis.localStorage.setItem(BOOKMARKS_STORAGE_KEY, '{not-valid-json');
    expect(loadBookmarks('host-a')).toEqual([]);

    const original = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
    Object.defineProperty(globalThis, 'localStorage', {
      configurable: true,
      get() {
        throw new Error('storage blocked');
      },
    });
    try {
      expect(loadBookmarks('host-a')).toEqual([]);
      expect(toggleBookmark('host-a', { threadId: 't1', messageId: 'm1', snippet: 'safe' }).bookmarked).toBe(true);
    } finally {
      if (original) Object.defineProperty(globalThis, 'localStorage', original);
    }
  });

  it('prevents delimiter collisions in bookmark IDs and snaps truncated snippets on cluster boundaries', () => {
    toggleBookmark('host-id', {
      threadId: 'a:b',
      messageId: 'c',
      snippet: 'First collision test',
      createdAt: 100,
    });
    toggleBookmark('host-id', {
      threadId: 'a',
      messageId: 'b:c',
      snippet: 'Second collision test',
      createdAt: 200,
    });
    const stored = loadBookmarks('host-id');
    expect(stored).toHaveLength(2);
    expect(stored.map((b) => b.id)).toEqual(['1:a:b:c', '3:a:b:c']);
    expect(isBookmarked('host-id', 'a:b', 'c')).toBe(true);
    expect(isBookmarked('host-id', 'a', 'b:c')).toBe(true);

    // Surrogate-pair emoji sitting right across cut index 239 must not be split
    const emojiSnippet = `${'x'.repeat(238)}🚀tail`;
    toggleBookmark('host-snap', {
      threadId: 't-emoji',
      messageId: 'm-emoji',
      snippet: emojiSnippet,
      createdAt: 10,
    });
    const savedEmoji = listThreadBookmarks('host-snap', 't-emoji')[0].snippet;
    expect(savedEmoji.endsWith('…')).toBe(true);
    const lastEmojiCode = savedEmoji.charCodeAt(savedEmoji.length - 2);
    expect(lastEmojiCode >= 0xd800 && lastEmojiCode <= 0xdbff).toBe(false);

    // Vietnamese NFD combining marks sitting across cut index 239 must not be orphaned/stripped
    const nfdSnippet = `${'y'.repeat(238)}a\u0302\u0300z`;
    toggleBookmark('host-snap', {
      threadId: 't-nfd',
      messageId: 'm-nfd',
      snippet: nfdSnippet,
      createdAt: 20,
    });
    const savedNfd = listThreadBookmarks('host-snap', 't-nfd')[0].snippet;
    expect(savedNfd.endsWith('…')).toBe(true);
    const beforeEllipsis = savedNfd.slice(0, -1);
    expect(beforeEllipsis).toBe('y'.repeat(238));
  });
});

describe('sessionInsights & SessionInsightsCard', () => {
  const sampleUsage: SessionUsage = {
    contextTokens: 42000,
    contextWindow: 100000,
    totalTokens: 84000,
    groups: [],
  };

  const sampleMessages: ChatMessage[] = [
    { id: 'u1', role: 'user', text: 'Update files', attachments: [], tools: [], createdAt: 1 },
    {
      id: 'a1',
      role: 'assistant',
      text: 'Done',
      attachments: [],
      durationMs: 1200,
      createdAt: 2,
      tools: [
        {
          id: 'tl1',
          kind: 'file',
          title: 'src/a.ts, src/b.ts',
          status: 'completed',
          detail: [
            '--- a/src/a.ts',
            '+++ b/src/a.ts',
            '@@ -1,2 +1,3 @@',
            '-old line',
            '+new line 1',
            '+new line 2',
          ].join('\n'),
        },
        { id: 'tl2', kind: 'command', title: 'npm test', status: 'failed', exitCode: 1 },
        { id: 'tl3', kind: 'command', title: 'git status', status: 'running' },
        { id: 'tl4', kind: 'read', title: 'README.md', status: 'completed', detail: '+not a diff line' },
      ],
    },
    { id: 'u2', role: 'user', text: 'Follow up', attachments: [], tools: [], createdAt: 3 },
    {
      id: 'a2',
      role: 'assistant',
      text: 'Checked',
      attachments: [],
      durationMs: 3800,
      createdAt: 4,
      tools: [
        {
          id: 'tl5',
          kind: 'file',
          title: 'src/b.ts',
          status: 'completed',
          detail: 'diff --git a/src/c.ts b/src/c.ts\n+added\n',
        },
      ],
    },
  ];

  it('computes context %, turns, duration series, tool counts, diff churn, and unique touched files', () => {
    const insights = computeSessionInsights(sampleMessages, sampleUsage);
    expect(insights.contextPercent).toBe(42);
    expect(insights.turnCount).toBe(2);
    expect(insights.turnDurationsMs.map((p) => p.durationMs)).toEqual([1200, 3800]);
    expect(insights.avgTurnDurationMs).toBe(2500);
    expect(insights.maxTurnDurationMs).toBe(3800);
    expect(insights.toolTotal).toBe(5);
    expect(insights.toolSucceeded).toBe(3);
    expect(insights.toolFailed).toBe(1);
    expect(insights.toolOther).toBe(1);
    expect(insights.diffAdded).toBe(3);
    expect(insights.diffRemoved).toBe(1);
    expect(insights.touchedFiles.sort()).toEqual(['src/a.ts', 'src/b.ts', 'src/c.ts']);
    expect(insights.touchedFilesCount).toBe(3);
  });

  it('ignores bullet lists in file tool details without diff headers and counts ---foo/+++bar inside active hunks', () => {
    const msgs: ChatMessage[] = [
      {
        id: 'a-file-notes',
        role: 'assistant',
        text: 'Summarized edits',
        attachments: [],
        createdAt: 1,
        tools: [
          {
            id: 'bullet-tool',
            kind: 'file',
            title: 'docs/notes.md',
            status: 'completed',
            detail: ['- removed bullet wording', '+ added bullet wording', '- second bullet'].join('\n'),
          },
          {
            id: 'real-hunk-tool',
            kind: 'file',
            title: 'src/math.ts',
            status: 'completed',
            detail: [
              '--- a/src/math.ts',
              '+++ b/src/math.ts',
              '@@ -1,2 +1,2 @@',
              '---oldVal',
              '+++newVal',
              ' return ok;',
              '--- a/src/other.ts',
              '+++ b/src/other.ts',
            ].join('\n'),
          },
        ],
      },
    ];
    const insights = computeSessionInsights(msgs, null);
    expect(insights.diffAdded).toBe(1);
    expect(insights.diffRemoved).toBe(1);
    expect(insights.touchedFiles.sort()).toEqual(['docs/notes.md', 'src/math.ts', 'src/other.ts']);
  });

  it('renders graceful empty state and SVG bar chart in SessionInsightsCard & SessionInspector (with VI labels)', () => {
    const { rerender } = render(<SessionInsightsCard messages={[]} usage={null} />);
    expect(screen.getByText(/No turn metrics recorded yet/i)).toBeTruthy();

    rerender(<SessionInsightsCard messages={sampleMessages} usage={sampleUsage} />);
    expect(screen.getByText('42%')).toBeTruthy();
    expect(screen.getByText('+3')).toBeTruthy();
    expect(screen.getByText('-1')).toBeTruthy();
    expect(screen.getByText('3 files')).toBeTruthy();
    const chart = screen.getByRole('img', { name: /Turn duration bar chart/i });
    expect(chart.querySelectorAll('rect')).toHaveLength(2);

    act(() => {
      render(
        <SessionInspector
          t={VI}
          client={null}
          activeThreadId="thr-insights"
          activeAgent="codex"
          activeWorkspace="/repo"
          activeModel="gpt-test"
          activeEffort=""
          activeMode="default"
          permissionState={null}
          agents={[]}
          messages={sampleMessages}
          usage={sampleUsage}
          goal={null}
          onGoalChanged={vi.fn()}
          onToast={vi.fn()}
        />,
      );
    });
    expect(screen.getByText(VI.sessionInsightsTitle)).toBeTruthy();
    expect(screen.getByText(VI.insightsTurns)).toBeTruthy();
    expect(screen.getByText(VI.insightsTools)).toBeTruthy();
    expect(screen.getByText(VI.insightsDiffFiles)).toBeTruthy();
    expect(screen.getByText(VI.insightsTurnDurations)).toBeTruthy();
    expect(screen.getByText(`3 ${VI.insightsFilePlural}`)).toBeTruthy();
    expect(screen.getByText(`1 ${VI.insightsFailed} · 1 ${VI.insightsActive}`)).toBeTruthy();
  });
});
