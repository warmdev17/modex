import { useRef, useState } from 'react';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { Composer } from '../components/Composer';
import { buildUnifiedDiffRows, findHunkLineIndices, isEditableKeyboardTarget, stepHunkIndex } from '../components/GitDiffBody';
import { GitPanel } from '../components/GitPanel';
import { SessionInsightsCard } from '../components/SessionInsightsCard';
import { SettingsModal } from '../components/SettingsModal';
import { filterSidebarProjects } from '../components/Sidebar';
import { formatRelTime, shortPath } from '../components/SidebarHelpers';
import { ShortcutsTab } from '../components/settings/ShortcutsTab';
import { SnippetsTab } from '../components/settings/SnippetsTab';
import { stringsFor } from '../i18n/strings';
import * as bridgeConfig from '../lib/bridgeConfig';
import { DEFAULT_DESKTOP_KEYBINDINGS } from '../lib/keybindings';
import {
  classifyToolCategory,
  computeSessionInsights,
  formatSessionInsightsMarkdown,
} from '../lib/sessionInsights';
import { parseSideBySideDiff } from '../lib/sideBySideDiff';
import {
  SNIPPET_META_STORAGE_KEY,
  expandSnippet,
  loadSnippetMeta,
  moveSnippetInMeta,
  saveSnippetMeta,
  sortSnippetsByMeta,
  togglePinnedInMeta,
} from '../lib/snippets';
import { tokenizeCodeLine } from '../lib/syntax';
import type { ChatMessage, PromptSnippet, SessionUsage } from '../lib/types';
import {
  MAX_WORD_DIFF_LINE_CHARS,
  computeWordDiff,
  overlayWordDiffOnTokens,
} from '../lib/wordDiff';
import type { ModexWSClient } from '../lib/wsClient';
import { useModexStore } from '../state/useModexStore';
import { useSnippetsController } from '../state/useSnippetsController';

const EN = stringsFor('en');
const VI = stringsFor('vi');

function createMemoryStorage(): Storage {
  const data = new Map<string, string>();
  return {
    get length() {
      return data.size;
    },
    clear: () => data.clear(),
    getItem: (k: string) => data.get(k) ?? null,
    key: (i: number) => Array.from(data.keys())[i] ?? null,
    removeItem: (k: string) => {
      data.delete(k);
    },
    setItem: (k: string, v: string) => {
      data.set(k, String(v));
    },
  };
}

function makeMockClient(callImpl?: (method: string, params: Record<string, unknown>) => Promise<unknown>) {
  const call = vi.fn(callImpl ?? (async () => ({})));
  return { call } as unknown as ModexWSClient & { call: ReturnType<typeof vi.fn> };
}

describe('wordDiff & Git diff enhancements', () => {
  it('highlights exact changed tokens, handles Unicode/whitespace, and falls back gracefully on long minified lines', () => {
    const pair = computeWordDiff('const oldValue = 42;', 'const newValue = 42;');
    expect(pair).not.toBeNull();
    expect(pair!.left.filter((s) => s.changed).map((s) => s.text)).toEqual(['oldValue']);
    expect(pair!.right.filter((s) => s.changed).map((s) => s.text)).toEqual(['newValue']);
    expect(pair!.left.map((s) => s.text).join('')).toBe('const oldValue = 42;');
    expect(pair!.right.map((s) => s.text).join('')).toBe('const newValue = 42;');

    // Vietnamese Unicode word tokens stay intact.
    const viPair = computeWordDiff('xin chào bạn cũ', 'xin chào bạn mới');
    expect(viPair!.left.filter((s) => s.changed).map((s) => s.text)).toEqual(['cũ']);
    expect(viPair!.right.filter((s) => s.changed).map((s) => s.text)).toEqual(['mới']);

    // Identical and empty pairs.
    expect(computeWordDiff('same', 'same')).toEqual({
      left: [{ text: 'same', changed: false }],
      right: [{ text: 'same', changed: false }],
    });
    expect(computeWordDiff('', 'added')).toEqual({
      left: [],
      right: [{ text: 'added', changed: true }],
    });

    // Bounded line length guard prevents O(N*M) slowdown on minified lines.
    const longA = 'a'.repeat(MAX_WORD_DIFF_LINE_CHARS + 1);
    const longB = 'b'.repeat(MAX_WORD_DIFF_LINE_CHARS + 1);
    expect(computeWordDiff(longA, longB)).toBeNull();

    // Dense punctuation line under 600 chars exceeding token-product guard also falls back.
    const denseA = Array.from({ length: 240 }, (_, i) => (i % 2 === 0 ? '(' : ')')).join('');
    const denseB = Array.from({ length: 240 }, (_, i) => (i % 2 === 0 ? '[' : ']')).join('');
    expect(computeWordDiff(denseA, denseB)).toBeNull();

    // overlayWordDiffOnTokens preserves both syntax roles and word-diff marks with zero dropped chars.
    const code = 'const oldVal = 1;';
    const tokens = tokenizeCodeLine(code, 'ts');
    const spans = computeWordDiff(code, 'const newVal = 1;')!.left;
    const overlaid = overlayWordDiffOnTokens(tokens, spans, code);
    expect(overlaid.map((s) => s.text).join('')).toBe(code);
    expect(overlaid.some((s) => s.role === 'keyword' && s.text === 'const' && !s.changed)).toBe(true);
    expect(overlaid.some((s) => s.changed && s.text === 'oldVal')).toBe(true);
  });

  it('attaches wordDiff to paired lines in both buildUnifiedDiffRows and parseSideBySideDiff, including ---foo/+++bar inside hunks', () => {
    const diff = [
      '@@ -1,3 +1,3 @@',
      '---oldFlag',
      '+++newFlag',
      ' keep();',
      '@@ -10,1 +10,1 @@',
      `-const a = "${'x'.repeat(MAX_WORD_DIFF_LINE_CHARS + 5)}";`,
      `+const b = "${'y'.repeat(MAX_WORD_DIFF_LINE_CHARS + 5)}";`,
    ].join('\n');

    const unified = buildUnifiedDiffRows(diff, 'src/flags.ts');
    expect(unified[1].cls).toBe('del');
    expect(unified[1].wordDiff?.filter((s) => s.changed).map((s) => s.text)).toEqual(['--oldFlag']);
    expect(unified[2].cls).toBe('add');
    expect(unified[2].wordDiff?.filter((s) => s.changed).map((s) => s.text)).toEqual(['++newFlag']);
    // Long lines fall back cleanly without wordDiff.
    expect(unified[5].wordDiff).toBeNull();
    expect(unified[6].wordDiff).toBeNull();

    const split = parseSideBySideDiff(diff, 'src/flags.ts');
    const changes = split.filter((r) => r.type === 'change');
    expect(changes[0].left?.wordDiff?.filter((s) => s.changed).map((s) => s.text)).toEqual(['--oldFlag']);
    expect(changes[0].right?.wordDiff?.filter((s) => s.changed).map((s) => s.text)).toEqual(['++newFlag']);
    expect(changes[1].left?.wordDiff).toBeUndefined();
    expect(changes[1].right?.wordDiff).toBeUndefined();

    expect(findHunkLineIndices(diff)).toEqual([0, 4]);
    expect(stepHunkIndex(2, null, 1)).toBe(0);
    expect(stepHunkIndex(2, 0, 1)).toBe(1);
    expect(stepHunkIndex(2, 1, 1)).toBe(1);
    expect(stepHunkIndex(2, 1, -1)).toBe(0);
    expect(stepHunkIndex(2, 0, -1)).toBe(0);
    expect(stepHunkIndex(0, null, 1)).toBeNull();
  });

  it('renders inline word-diff marks in Unified & Split views and handles j/k/[/] shortcuts while ignoring editable & modified events', async () => {
    const diffByPath: Record<string, string> = {
      'src/first.ts': [
        '@@ -1,2 +1,2 @@',
        '-const alpha = 1;',
        '+const beta = 1;',
        '@@ -10,2 +10,2 @@',
        '-return oldRes;',
        '+return newRes;',
      ].join('\n'),
      'src/second.ts': '@@ -1,1 +1,1 @@\n-export const v = 1;\n+export const v = 2;',
    };
    const client = makeMockClient(async (method, params) => {
      if (method === 'git/status') {
        return {
          is_repo: true,
          branch: 'feat/v125',
          staged_files: [{ path: 'src/first.ts', status: 'M', staged: true }],
          unstaged_files: [{ path: 'src/second.ts', status: 'M', staged: false }],
          total_files: 2,
          stash_count: 0,
        };
      }
      if (method === 'git/branches') return { branches: [{ name: 'feat/v125', current: true }] };
      if (method === 'git/stashes') return { stashes: [] };
      if (method === 'git/diff') return { diff: diffByPath[String(params.path)] ?? '' };
      return {};
    });

    render(
      <GitPanel
        t={EN}
        client={client}
        activeThreadId="t-git-keys"
        workspace="/repo"
        onToast={vi.fn()}
      />,
    );

    await waitFor(() => expect(screen.getByText('src/first.ts')).toBeTruthy());
    const panel = screen.getByTestId('mx-git-panel');

    // Focus inside commit textarea must ignore j/k/[/].
    const commitBox = screen.getByPlaceholderText(EN.gitCommitPlaceholder);
    expect(isEditableKeyboardTarget(commitBox)).toBe(true);
    fireEvent.keyDown(commitBox, { key: 'j' });
    expect(client.call).not.toHaveBeenCalledWith('git/diff', expect.anything());

    // contentEditable & select targets are ignored too.
    const ce = document.createElement('div');
    ce.setAttribute('contenteditable', 'true');
    panel.appendChild(ce);
    fireEvent.keyDown(ce, { key: 'j' });
    expect(client.call).not.toHaveBeenCalledWith('git/diff', expect.anything());
    panel.removeChild(ce);

    // Modifier keys must be ignored.
    fireEvent.keyDown(panel, { key: 'j', ctrlKey: true });
    fireEvent.keyDown(panel, { key: 'j', metaKey: true });
    fireEvent.keyDown(panel, { key: 'j', altKey: true });
    fireEvent.keyDown(panel, { key: 'j', shiftKey: true });
    expect(client.call).not.toHaveBeenCalledWith('git/diff', expect.anything());

    // Pressing `j` opens first file with inline word-diff marks in Unified mode.
    fireEvent.keyDown(panel, { key: 'j' });
    await waitFor(() => expect(document.querySelectorAll('.mx-diff-word-del').length).toBeGreaterThan(0));
    expect(Array.from(document.querySelectorAll('.mx-diff-word-del')).map((el) => el.textContent)).toEqual([
      'alpha',
      'oldRes',
    ]);
    expect(Array.from(document.querySelectorAll('.mx-diff-word-add')).map((el) => el.textContent)).toEqual([
      'beta',
      'newRes',
    ]);

    // `]` advances active hunk 0 -> 1, `[` moves back 1 -> 0.
    fireEvent.keyDown(panel, { key: ']' });
    expect(document.querySelector('[data-diff-hunk-order="0"]')?.getAttribute('data-hunk-active')).toBe('true');
    fireEvent.keyDown(panel, { key: ']' });
    expect(document.querySelector('[data-diff-hunk-order="1"]')?.getAttribute('data-hunk-active')).toBe('true');
    fireEvent.keyDown(panel, { key: '[' });
    expect(document.querySelector('[data-diff-hunk-order="0"]')?.getAttribute('data-hunk-active')).toBe('true');

    // Switch to Split view -> word-diff marks stay rendered inside paired cells.
    fireEvent.click(screen.getByRole('button', { name: EN.gitDiffSplit }));
    const splitGrid = screen.getByTestId('mx-diff-split-grid');
    expect(Array.from(splitGrid.querySelectorAll('.mx-diff-word-del')).map((el) => el.textContent)).toEqual([
      'alpha',
      'oldRes',
    ]);
    expect(Array.from(splitGrid.querySelectorAll('.mx-diff-word-add')).map((el) => el.textContent)).toEqual([
      'beta',
      'newRes',
    ]);

    // Pressing `j` moves to second file; pressing `k` returns to first file.
    fireEvent.keyDown(panel, { key: 'j' });
    await waitFor(() =>
      expect(client.call).toHaveBeenCalledWith(
        'git/diff',
        expect.objectContaining({ path: 'src/second.ts', staged: false }),
      ),
    );
    fireEvent.keyDown(panel, { key: 'k' });
    await waitFor(() =>
      expect(client.call).toHaveBeenLastCalledWith(
        'git/diff',
        expect.objectContaining({ path: 'src/first.ts', staged: true }),
      ),
    );
  });
});

describe('Prompt Snippets v2', () => {
  const sampleSnippets: PromptSnippet[] = [
    { name: 'alpha', title: 'Alpha', body: 'On {{branch}} at {{workspace}} using {{agent}}: {{input}}' },
    { name: 'beta', title: 'Beta', body: 'Check {{branch}} carefully.' },
    { name: 'gamma', title: 'Gamma', body: 'Plain instructions.' },
  ];

  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('expands {{branch}}, {{workspace}}, and {{agent}} without double-expanding or losing literal $', () => {
    expect(
      expandSnippet('Branch={{branch}} WS={{workspace}} Agent={{agent}} Arg={{input}}', '$1$&{{branch}}', {
        branch: 'feat/v125',
        workspace: '/repo/modex',
        agent: 'codex',
      }),
    ).toBe('Branch=feat/v125 WS=/repo/modex Agent=codex Arg=$1$&{{branch}}');

    // Missing vars default gracefully to empty strings.
    expect(expandSnippet('[{{branch}}|{{workspace}}|{{agent}}] {{input}}', 'hi')).toBe('[||] hi');
    expect(expandSnippet('Note on {{branch}}', 'extra')).toBe('Note on \n\nextra');
  });

  it('persists pinned names and custom order client-side in useSnippetsController with corrupt storage safety', async () => {
    globalThis.localStorage.setItem(SNIPPET_META_STORAGE_KEY, '{bad-json');
    expect(loadSnippetMeta()).toEqual({ pinned: [], order: [] });

    const fakeClient = {
      getSnippets: vi.fn(async () => ({ version: 1, snippets: sampleSnippets })),
      saveSnippet: vi.fn(async (input: PromptSnippet) => ({
        snippet: input,
        snippets: [...sampleSnippets, input],
      })),
      deleteSnippet: vi.fn(async (name: string) => ({
        ok: true,
        snippets: sampleSnippets.filter((s) => s.name !== name),
      })),
    } as unknown as ModexWSClient;

    const { result, unmount } = renderHook(() => {
      const clientRef = useRef<ModexWSClient | null>(fakeClient);
      return useSnippetsController({ client: fakeClient, clientRef });
    });

    await act(async () => {
      await result.current.refreshSnippets({ silent: false });
    });
    expect(result.current.snippets.map((s) => s.name)).toEqual(['alpha', 'beta', 'gamma']);

    // Pin gamma and beta, then move beta up above gamma.
    act(() => {
      result.current.togglePinSnippet('gamma');
      result.current.togglePinSnippet('beta');
    });
    expect(result.current.snippets.map((s) => s.name)).toEqual(['beta', 'gamma', 'alpha']);
    expect(result.current.pinnedSnippetNames.has('beta')).toBe(true);
    expect(result.current.pinnedSnippetNames.has('gamma')).toBe(true);

    act(() => {
      result.current.moveSnippet('gamma', -1);
    });
    expect(result.current.snippets.map((s) => s.name)).toEqual(['gamma', 'beta', 'alpha']);

    // Persisted in localStorage across reload.
    const saved = JSON.parse(globalThis.localStorage.getItem(SNIPPET_META_STORAGE_KEY) || '{}');
    expect(saved.pinned).toEqual(['gamma', 'beta']);
    expect(sortSnippetsByMeta(sampleSnippets, saved).map((s) => s.name)).toEqual(['gamma', 'beta', 'alpha']);

    // Deleting a pinned snippet prunes it from client-side meta.
    await act(async () => {
      await result.current.deleteSnippet('gamma');
    });
    expect(loadSnippetMeta().pinned).toEqual(['beta']);
    expect(loadSnippetMeta().order).not.toContain('gamma');

    // Pure helpers sanity.
    expect(togglePinnedInMeta({ pinned: ['a'], order: [] }, 'a')).toEqual({ pinned: [], order: [] });
    expect(moveSnippetInMeta({ pinned: [], order: [] }, sampleSnippets, 'alpha', -1)).toEqual({
      pinned: [],
      order: [],
    });
    unmount();
  });

  it('wires pin toggle and up/down reorder in SnippetsTab and reflects order & pin badges in Composer', () => {
    const onInsertSnippet = vi.fn();
    render(
      <SnippetsTab
        t={EN}
        open
        snippets={sampleSnippets}
        loading={false}
        snippetVars={{ branch: 'main', workspace: '/w', agent: 'claude' }}
        onSaveSnippet={vi.fn(async (s) => s)}
        onDeleteSnippet={vi.fn(async () => true)}
        onInsertSnippet={onInsertSnippet}
        onSubDialogOpenChange={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    // Pin gamma -> moves to top; move beta down shouldn't cross into pinned group.
    fireEvent.click(screen.getByRole('button', { name: `${EN.snippetPin} /gamma` }));
    expect(screen.getByRole('button', { name: `${EN.snippetUnpin} /gamma` }).getAttribute('aria-pressed')).toBe('true');

    // Move alpha down inside unpinned group.
    fireEvent.click(screen.getByRole('button', { name: `${EN.snippetMoveDown} /alpha` }));
    const meta = loadSnippetMeta();
    expect(meta.pinned).toEqual(['gamma']);
    expect(meta.order.slice(0, 3)).toEqual(['gamma', 'beta', 'alpha']);

    // While filtering, reorder controls are disabled.
    fireEvent.change(screen.getByPlaceholderText(EN.snippetsSearchPlaceholder), { target: { value: 'alpha' } });
    expect((screen.getByRole('button', { name: `${EN.snippetMoveUp} /alpha` }) as HTMLButtonElement).disabled).toBe(true);
    expect((screen.getByRole('button', { name: `${EN.snippetMoveDown} /alpha` }) as HTMLButtonElement).disabled).toBe(true);

    // Composer picks up pinned order from localStorage and expands vars.
    saveSnippetMeta({ pinned: ['gamma'], order: ['gamma', 'beta', 'alpha'] });
    function ComposerHarness({ activeBranch }: { activeBranch?: string }) {
      const [draft, setDraft] = useState('');
      return (
        <Composer
          t={EN}
          client={null}
          activeThreadId=""
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
          workspace="/repo/modex"
          activeBranch={activeBranch}
          models={[]}
          activeModel=""
          activeEffort=""
          activeMode="default"
          availableModes={['default', 'plan']}
          modeOptions={[]}
          thoughtOptions={[]}
          plannerOption={null}
          executorOption={null}
          permissionState={null}
          activeTurnId=""
          pendingTurn={false}
          stoppingTurn={false}
          draftText={draft}
          attachments={[]}
          slashCommands={[]}
          snippets={sampleSnippets}
          onChangeDraft={setDraft}
          onChangeAttachments={vi.fn()}
          onSend={vi.fn()}
          onInterrupt={vi.fn()}
          onChangeModel={vi.fn()}
          onChangeEffort={vi.fn()}
          onChangeMode={vi.fn()}
          onChangeOption={vi.fn()}
          onLoadPermissions={vi.fn()}
          onChangePermissionProfile={vi.fn()}
          onToggleTerminal={vi.fn()}
          onToggleInspector={vi.fn()}
          onOpenSettings={vi.fn()}
          onPreviewImage={vi.fn()}
          onToast={vi.fn()}
        />
      );
    }

    const { unmount } = render(<ComposerHarness activeBranch="feat/v125" />);
    const textboxes = screen.getAllByRole('textbox');
    const composerBox = textboxes[textboxes.length - 1] as HTMLTextAreaElement;

    fireEvent.change(composerBox, { target: { value: '/snip ' } });
    const rows = Array.from(document.querySelectorAll('.mx-popup-row')).map((r) => r.textContent ?? '');
    expect(rows[0]).toContain('/snip gamma');
    expect(rows[1]).toContain('/snip beta');
    expect(rows[2]).toContain('/snip alpha');
    expect(document.querySelector('.mx-popup-row')?.querySelector('[aria-label="Pinned"]')).toBeTruthy();

    // Slash expand with activeBranch/workspace/agent + arg.
    fireEvent.change(composerBox, { target: { value: '/snip alpha fix-bug' } });
    fireEvent.keyDown(composerBox, { key: 'Enter' });
    expect(composerBox.value).toBe('On feat/v125 at /repo/modex using codex: fix-bug');
    unmount();

    // Graceful empty-string fallback when activeBranch is omitted.
    render(<ComposerHarness />);
    const allBoxes = screen.getAllByRole('textbox');
    const box2 = allBoxes[allBoxes.length - 1] as HTMLTextAreaElement;
    fireEvent.change(box2, { target: { value: '/snip alpha check' } });
    fireEvent.keyDown(box2, { key: 'Enter' });
    expect(box2.value).toBe('On  at /repo/modex using codex: check');
  });
});

describe('Session Insights v2', () => {
  const usage: SessionUsage = {
    contextTokens: 32000,
    contextWindow: 100000,
    totalTokens: 64000,
    groups: [],
  };

  const messages: ChatMessage[] = [
    { id: 'u1', role: 'user', text: 'Ship v125', attachments: [], tools: [], createdAt: 1 },
    {
      id: 'a1',
      role: 'assistant',
      text: 'Done',
      attachments: [],
      durationMs: 2400,
      createdAt: 2,
      tools: [
        { id: 't1', kind: 'read', title: 'src/a.ts', status: 'completed' },
        { id: 't2', kind: 'file', title: 'src/mcp.ts', status: 'completed', detail: '@@ -1,1 +1,2 @@\n-a\n+b\n+c' },
        { id: 't3', kind: 'command', title: 'pnpm test', status: 'completed' },
        { id: 't4', kind: 'search', title: 'rg foo', status: 'completed' },
        { id: 't5', kind: 'tool', title: 'mcp__gitnexus__query', status: 'completed' },
        { id: 't6', kind: 'tool', title: 'custom_step', status: 'failed' },
      ],
    },
  ];

  it('classifies tool categories deterministically without misclassifying file paths named mcp.ts', () => {
    expect(classifyToolCategory({ kind: 'read', title: 'README.md' })).toBe('read');
    expect(classifyToolCategory({ kind: 'file', title: 'src/mcp.ts' })).toBe('edit');
    expect(classifyToolCategory({ kind: 'command', title: 'ls' })).toBe('shell');
    expect(classifyToolCategory({ kind: 'search', title: 'grep foo' })).toBe('search');
    expect(classifyToolCategory({ kind: 'tool', title: 'mcp__server__tool' })).toBe('mcp');
    expect(classifyToolCategory({ kind: 'tool', title: 'edit_file foo' })).toBe('edit');
    expect(classifyToolCategory({ kind: 'tool', title: 'read_file bar' })).toBe('read');
    expect(classifyToolCategory({ kind: 'tool', title: 'grep_search baz' })).toBe('search');
    expect(classifyToolCategory({ kind: 'tool', title: 'bash echo hi' })).toBe('shell');
    expect(classifyToolCategory({ kind: 'agent', title: 'reviewer' })).toBe('other');
  });

  it('computes breakdown counts, formats Markdown summary, and copies via SessionInsightsCard with Copied feedback', async () => {
    const insights = computeSessionInsights(messages, usage);
    expect(insights.toolCategories).toEqual({
      read: 1,
      edit: 1,
      shell: 1,
      search: 1,
      mcp: 1,
      other: 1,
    });

    const md = formatSessionInsightsMarkdown(insights);
    expect(md).toContain('## Session insights');
    expect(md).toContain('- Context: 32% (32k / 100k)');
    expect(md).toContain('- Breakdown: Read 1 · Edit 1 · Shell 1 · Search 1 · MCP 1 · Other 1');
    expect(md).toContain('- Diff: +2 / -1 (1 file)');

    const writeText = vi.fn<(text: string) => Promise<void>>(async () => undefined);
    const origClipboard = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText },
    });

    try {
      render(
        <SessionInsightsCard
          messages={messages}
          usage={usage}
          title={VI.sessionInsightsTitle}
          labels={{
            copySummary: VI.insightsCopySummary,
            copied: VI.copied,
            toolBreakdown: VI.insightsToolBreakdown,
            catRead: VI.insightsCatRead,
            catEdit: VI.insightsCatEdit,
            catShell: VI.insightsCatShell,
            catSearch: VI.insightsCatSearch,
            catMcp: VI.insightsCatMcp,
            catOther: VI.insightsCatOther,
          }}
        />,
      );

      expect(screen.getByTestId('insights-cat-read').textContent).toContain(VI.insightsCatRead);
      expect(screen.getByTestId('insights-cat-mcp').textContent).toContain('MCP');

      const copyBtn = screen.getByRole('button', { name: VI.insightsCopySummary });
      fireEvent.click(copyBtn);
      await waitFor(() => expect(writeText).toHaveBeenCalledTimes(1));
      expect(writeText.mock.calls[0][0]).toContain(`## ${VI.sessionInsightsTitle}`);
      expect(writeText.mock.calls[0][0]).toContain(`${VI.insightsCatRead} 1`);
      await waitFor(() => expect(screen.getByRole('button', { name: VI.copied }).className).toContain('copied'));
    } finally {
      if (origClipboard) {
        Object.defineProperty(navigator, 'clipboard', origClipboard);
      }
    }
  });
});

describe('SidebarHelpers extraction parity', () => {
  it('re-exports filterSidebarProjects and keeps formatting helpers intact', () => {
    const projects = [{ id: 'p1', name: 'Modex', root: '/home/dev/modex', roots: ['/home/dev/modex'] }];
    const map = new Map([['p1', []]]);
    expect(filterSidebarProjects(projects, map, { query: 'modex', hasFacetFilter: false })).toEqual(projects);
    expect(filterSidebarProjects(projects, map, { query: '', hasFacetFilter: true })).toEqual([]);
    expect(shortPath('/home/dev/workspace/modex')).toBe('…/workspace/modex');
    expect(formatRelTime(Date.now() - 10_000)).toBe('now');
    expect(formatRelTime(0)).toBe('');
  });
});

describe('Wave B.2 Desktop branch wiring, controlled snippet pins & shortcuts reference', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('renders read-only Navigation & Panel Shortcuts reference card in EN and VI', () => {
    const { rerender, container } = render(
      <ShortcutsTab
        t={EN}
        keybindings={DEFAULT_DESKTOP_KEYBINDINGS}
        capturingAction={null}
        shortcutLabel={(action) => action}
        onToggleCapture={vi.fn()}
        onResetAction={vi.fn()}
        onResetAll={vi.fn()}
      />,
    );

    const enRegion = screen.getByRole('region', { name: EN.shortcutsNavSection });
    expect(enRegion.querySelector('.mx-sheet-group')).toBeTruthy();
    for (const label of [
      EN.kbGlobalSearch,
      EN.kbTranscriptSearch,
      EN.kbPromptJump,
      EN.kbGitNextPrevFile,
      EN.kbGitPrevNextHunk,
    ]) {
      expect(enRegion.textContent).toContain(label);
    }
    const enKbds = Array.from(enRegion.querySelectorAll('kbd')).map((el) => el.textContent);
    expect(enKbds).toEqual(['Ctrl+Shift+F', 'Ctrl+F', 'Ctrl+G', 'j', 'k', '[', ']']);
    expect(enRegion.querySelectorAll('button').length).toBe(0);

    rerender(
      <ShortcutsTab
        t={VI}
        keybindings={DEFAULT_DESKTOP_KEYBINDINGS}
        capturingAction={null}
        shortcutLabel={(action) => action}
        onToggleCapture={vi.fn()}
        onResetAction={vi.fn()}
        onResetAll={vi.fn()}
      />,
    );

    const viRegion = screen.getByRole('region', { name: VI.shortcutsNavSection });
    for (const label of [
      VI.kbGlobalSearch,
      VI.kbTranscriptSearch,
      VI.kbPromptJump,
      VI.kbGitNextPrevFile,
      VI.kbGitPrevNextHunk,
    ]) {
      expect(viRegion.textContent).toContain(label);
    }
    expect(container.querySelectorAll('kbd').length).toBe(7);
  });

  it('forwards controlled pin/reorder props from SettingsModal to SnippetsTab without mutating localStorage', () => {
    const sampleSnippets: PromptSnippet[] = [
      { name: 'alpha', title: 'Alpha', body: 'On {{branch}}' },
      { name: 'beta', title: 'Beta', body: 'Body beta' },
      { name: 'gamma', title: 'Gamma', body: 'Body gamma' },
    ];
    const onTogglePinSnippet = vi.fn();
    const onMoveSnippet = vi.fn();

    render(
      <SettingsModal
        t={EN}
        open
        initialTab="snippets"
        client={null}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="blue"
        lang="en"
        snippets={sampleSnippets}
        pinnedSnippetNames={new Set(['gamma'])}
        onTogglePinSnippet={onTogglePinSnippet}
        onMoveSnippet={onMoveSnippet}
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    const rows = Array.from(document.querySelectorAll('.mx-sheet-row')).map((r) => r.textContent ?? '');
    expect(rows[0]).toContain('/gamma');
    expect(screen.getByRole('button', { name: `${EN.snippetUnpin} /gamma` }).getAttribute('aria-pressed')).toBe('true');

    fireEvent.click(screen.getByRole('button', { name: `${EN.snippetPin} /alpha` }));
    expect(onTogglePinSnippet).toHaveBeenCalledWith('alpha');

    fireEvent.click(screen.getByRole('button', { name: `${EN.snippetMoveDown} /alpha` }));
    expect(onMoveSnippet).toHaveBeenCalledWith('alpha', 1);

    expect(loadSnippetMeta()).toEqual({ pinned: [], order: [] });
  });

  it('expands {{branch}} in Composer with live activeBranch and honors controlled pinnedSnippetNames', () => {
    const sampleSnippets: PromptSnippet[] = [
      { name: 'alpha', title: 'Alpha', body: 'Branch is {{branch}} ({{input}})' },
      { name: 'gamma', title: 'Gamma', body: 'Pinned body' },
    ];
    function Harness() {
      const [draft, setDraft] = useState('');
      return (
        <Composer
          t={EN}
          client={null}
          activeThreadId="t-1"
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
          workspace="/repo/modex"
          activeBranch="feat/live-branch"
          models={[]}
          activeModel=""
          activeEffort=""
          activeMode="default"
          availableModes={['default', 'plan']}
          modeOptions={[]}
          thoughtOptions={[]}
          plannerOption={null}
          executorOption={null}
          permissionState={null}
          activeTurnId=""
          pendingTurn={false}
          stoppingTurn={false}
          draftText={draft}
          attachments={[]}
          slashCommands={[]}
          snippets={sampleSnippets}
          pinnedSnippetNames={new Set(['gamma'])}
          onChangeDraft={setDraft}
          onChangeAttachments={vi.fn()}
          onSend={vi.fn()}
          onInterrupt={vi.fn()}
          onChangeModel={vi.fn()}
          onChangeEffort={vi.fn()}
          onChangeMode={vi.fn()}
          onChangeOption={vi.fn()}
          onLoadPermissions={vi.fn()}
          onChangePermissionProfile={vi.fn()}
          onToggleTerminal={vi.fn()}
          onToggleInspector={vi.fn()}
          onOpenSettings={vi.fn()}
          onPreviewImage={vi.fn()}
          onToast={vi.fn()}
        />
      );
    }

    render(<Harness />);
    const box = screen.getByRole('textbox') as HTMLTextAreaElement;
    fireEvent.change(box, { target: { value: '/snip ' } });
    const rows = Array.from(document.querySelectorAll('.mx-popup-row')).map((r) => r.textContent ?? '');
    expect(rows[0]).toContain('/snip gamma');
    expect(document.querySelector('.mx-popup-row')?.querySelector('[aria-label="Pinned"]')).toBeTruthy();

    fireEvent.change(box, { target: { value: '/snip alpha ship' } });
    fireEvent.keyDown(box, { key: 'Enter' });
    expect(box.value).toBe('Branch is feat/live-branch (ship)');
  });

  it('fetches activeBranch via git/status in useModexStore and resets cleanly on non-git, error, and disconnect', async () => {
    const origWS = globalThis.WebSocket;
    const origFetch = globalThis.fetch;
    const origMatchMedia = window.matchMedia;
    let gitResponder: (params: Record<string, unknown>) => { ok: true; result: unknown } | { ok: false; error: string } = () => ({
      ok: true,
      result: { is_repo: true, branch: 'feat/wave-b2' },
    });
    const gitCalls: Array<Record<string, unknown>> = [];
    let lastSocket: MockWS | null = null;

    Object.defineProperty(window, 'matchMedia', {
      configurable: true,
      writable: true,
      value: vi.fn((query: string) => ({
        matches: query.includes('dark'),
        media: query,
        onchange: null,
        addListener: vi.fn(),
        removeListener: vi.fn(),
        addEventListener: vi.fn(),
        removeEventListener: vi.fn(),
        dispatchEvent: vi.fn(),
      })),
    });

    class MockWS {
      static OPEN = 1;
      static CONNECTING = 0;
      static CLOSING = 2;
      static CLOSED = 3;
      onopen: (() => void) | null = null;
      onmessage: ((ev: { data: string }) => void) | null = null;
      onclose: ((ev: { code?: number }) => void) | null = null;
      onerror: (() => void) | null = null;
      readyState = 1;
      send = vi.fn((raw: string) => {
        const msg = JSON.parse(raw) as { type: string; id?: number; method?: string; params?: Record<string, unknown> };
        if (msg.type === 'auth') {
          queueMicrotask(() => {
            this.onmessage?.({
              data: JSON.stringify({ type: 'auth_ok', connected: true, workspace: '/repo' }),
            });
          });
          return;
        }
        if (msg.type === 'rpc' && typeof msg.id === 'number') {
          if (msg.method === 'git/status') {
            gitCalls.push(msg.params ?? {});
            const reply = gitResponder(msg.params ?? {});
            queueMicrotask(() => {
              if (reply.ok) {
                this.onmessage?.({
                  data: JSON.stringify({ type: 'rpc_res', id: msg.id, result: reply.result }),
                });
              } else {
                this.onmessage?.({
                  data: JSON.stringify({ type: 'rpc_err', id: msg.id, error: reply.error }),
                });
              }
            });
            return;
          }
          queueMicrotask(() => {
            const result =
              msg.method === 'threads/read'
                ? { thread: { id: msg.params?.thread_id, agent: 'codex' }, messages: [] }
                : { data: [] };
            this.onmessage?.({
              data: JSON.stringify({ type: 'rpc_res', id: msg.id, result }),
            });
          });
        }
      });
      close = vi.fn();
      constructor() {
        lastSocket = this;
        queueMicrotask(() => this.onopen?.());
      }
    }

    vi.stubGlobal('WebSocket', MockWS as unknown as typeof WebSocket);
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ ok: true, snippets: [] }), { status: 200 })));
    const spyCfg = vi.spyOn(bridgeConfig, 'resolveBridgeConfig').mockResolvedValue({
      url: 'http://127.0.0.1:41999',
      ws_url: 'ws://127.0.0.1:41999/ws',
      token: 'tok-test',
      version: '0.1.0-test',
    });

    try {
      const { result, unmount } = renderHook(() => useModexStore());
      await waitFor(() => expect(result.current.hubStatus.connected).toBe(true));
      expect(result.current.activeBranch).toBe('');
      expect(gitCalls).toHaveLength(0);

      await act(async () => {
        await result.current.openThread('t-git', { agent: 'codex', workspace: '/repo' });
      });
      await waitFor(() => expect(result.current.activeBranch).toBe('feat/wave-b2'));
      expect(gitCalls[0]).toEqual({ workspace: '/repo', thread_id: 't-git' });

      // Non-git workspace resets branch silently with no toast.
      gitResponder = () => ({ ok: true, result: { is_repo: false, branch: '' } });
      await act(async () => {
        await result.current.openThread('t-nongit', { agent: 'codex', workspace: '/plain' });
      });
      await waitFor(() => expect(gitCalls.length).toBe(2));
      expect(result.current.activeBranch).toBe('');
      expect(result.current.toasts).toEqual([]);

      // RPC error resets branch silently with no toast.
      gitResponder = () => ({ ok: false, error: 'git unavailable' });
      await act(async () => {
        await result.current.openThread('t-err', { agent: 'codex', workspace: '/broken' });
      });
      await waitFor(() => expect(gitCalls.length).toBe(3));
      expect(result.current.activeBranch).toBe('');
      expect(result.current.toasts).toEqual([]);

      // Re-fetch valid branch, then disconnect resets activeBranch to ''.
      gitResponder = () => ({ ok: true, result: { is_repo: true, branch: 'main' } });
      await act(async () => {
        await result.current.openThread('t-main', { agent: 'codex', workspace: '/repo-main' });
      });
      await waitFor(() => expect(result.current.activeBranch).toBe('main'));
      act(() => {
        lastSocket?.onmessage?.({
          data: JSON.stringify({ type: 'hub_status', connected: false, reconnecting: true }),
        });
      });
      await waitFor(() => expect(result.current.activeBranch).toBe(''));
      unmount();
    } finally {
      spyCfg.mockRestore();
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: origMatchMedia,
      });
      globalThis.WebSocket = origWS;
      globalThis.fetch = origFetch;
    }
  });
});
