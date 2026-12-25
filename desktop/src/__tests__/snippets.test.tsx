import { useRef, useState } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { Composer } from '../components/Composer';
import { SettingsModal } from '../components/SettingsModal';
import { stringsFor } from '../i18n/strings';
import * as bridgeConfig from '../lib/bridgeConfig';
import { expandSnippet, MAX_SNIPPET_BODY_BYTES, normalizeSnippetName, parseSnippetTagsCsv } from '../lib/snippets';
import { useModexStore } from '../state/useModexStore';
import { useSnippetsController } from '../state/useSnippetsController';
import type { ModexWSClient } from '../lib/wsClient';
import type { PromptSnippet } from '../lib/types';

const t = stringsFor('en');

const SAMPLE_SNIPPETS: PromptSnippet[] = [
  {
    name: 'review-pr',
    title: 'PR Review',
    description: 'Security and concurrency audit',
    body: 'Audit {{input}} and check {{args}} regressions.',
    tags: ['code', 'review'],
  },
  {
    name: 'bug-hunt',
    title: 'Bug Hunt',
    description: 'Trace failure root cause',
    body: 'Inspect logs step by step.',
    tags: ['debug'],
  },
];

describe('Prompt Snippets helpers, Composer, SettingsModal, and Store sync', () => {
  it('normalizes snippet names, expands {{input}}/{{args}} safely with $ characters, and parses CSV tags', () => {
    expect(normalizeSnippetName(' /Review_PR-1.0 ')).toBe('review_pr-1.0');
    expect(normalizeSnippetName('')).toBeNull();
    expect(normalizeSnippetName('bad space')).toBeNull();
    expect(normalizeSnippetName('-leading')).toBeNull();

    // $1 / $& in args must remain literal (matching Go strings.ReplaceAll).
    expect(expandSnippet('Check {{input}} vs {{args}}', '  price=$1$&test  ')).toBe(
      'Check price=$1$&test vs price=$1$&test',
    );
    expect(expandSnippet('Plain body', 'extra context')).toBe('Plain body\n\nextra context');
    expect(expandSnippet('Plain body', '   ')).toBe('Plain body');

    expect(parseSnippetTagsCsv('Ops, ops, Release, , a, b, c, d, e, f, g')).toEqual([
      'ops',
      'release',
      'a',
      'b',
      'c',
      'd',
      'e',
      'f',
    ]);
  });

  it('supports /snip autocomplete, /snip <name> [args] Enter expansion without sending, and bare /snip launch in Composer', () => {
    const onSend = vi.fn();
    const onOpenSnippets = vi.fn();
    const onToast = vi.fn();

    function ComposerHarness() {
      const [draftText, setDraftText] = useState('');
      return (
        <Composer
          t={t}
          client={null}
          activeThreadId=""
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
          workspace="/repo/modex"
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
          turnStartedAt={0}
          pendingTurn={false}
          stoppingTurn={false}
          draftText={draftText}
          attachments={[]}
          slashCommands={[]}
          snippets={SAMPLE_SNIPPETS}
          onChangeDraft={setDraftText}
          onChangeAttachments={vi.fn()}
          onSend={onSend}
          onInterrupt={vi.fn()}
          onChangeModel={vi.fn()}
          onChangeEffort={vi.fn()}
          onChangeMode={vi.fn()}
          onChangeOption={vi.fn()}
          onLoadPermissions={vi.fn()}
          onChangePermissionProfile={vi.fn()}
          onChangeDetail={vi.fn()}
          onToggleTerminal={vi.fn()}
          onToggleInspector={vi.fn()}
          onOpenSettings={vi.fn()}
          onOpenSnippets={onOpenSnippets}
          onPreviewImage={vi.fn()}
          onToast={onToast}
        />
      );
    }

    render(<ComposerHarness />);
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;

    // 1. Typing `/snip bug` shows filtered autocomplete row and Enter expands into draft without calling onSend.
    fireEvent.change(textarea, { target: { value: '/snip bug' } });
    expect(screen.getByText('/snip bug-hunt')).toBeTruthy();
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(textarea.value).toBe('Inspect logs step by step.');
    expect(onSend).not.toHaveBeenCalled();

    // 2. Typing `/snip review-pr auth-guard` + Enter interpolates args cleanly without calling onSend.
    fireEvent.change(textarea, { target: { value: '/snip review-pr auth-guard' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(textarea.value).toBe('Audit auth-guard and check auth-guard regressions.');
    expect(onSend).not.toHaveBeenCalled();

    // 3. Unknown snippet displays error toast and does NOT send `/snip missing` to agent.
    fireEvent.change(textarea, { target: { value: '/snip missing' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onSend).not.toHaveBeenCalled();
    expect(onToast).toHaveBeenCalledWith(expect.stringContaining('missing'), true);

    // 4. Multiline `/snip <name> <multiline args>` expands locally instead of sending raw command.
    fireEvent.change(textarea, { target: { value: '/snip review-pr focus on:\n- locking' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(textarea.value).toBe('Audit focus on:\n- locking and check focus on:\n- locking regressions.');
    expect(onSend).not.toHaveBeenCalled();

    // 5. Exact slug ranks before earlier substring matches, and args are not swallowed by another snippet description.
    fireEvent.change(textarea, { target: { value: '' } });
  });

  it('ranks exact /snip slug matches ahead of substring matches and closes popup once args start after space', () => {
    const onSend = vi.fn();
    const collisionSnippets: PromptSnippet[] = [
      {
        name: 'alpha',
        description: 'check auth flow',
        body: 'Wrong snippet',
      },
      {
        name: 'api-review',
        description: 'Substring before exact',
        body: 'API review body',
      },
      {
        name: 'check',
        description: 'Run check',
        body: 'Inspect {{input}} cleanly',
      },
      {
        name: 'review',
        description: 'Exact slug target',
        body: 'Exact review body',
      },
    ];

    function CollisionHarness() {
      const [draftText, setDraftText] = useState('');
      return (
        <Composer
          t={t}
          client={null}
          activeThreadId=""
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
          workspace="/repo/modex"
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
          turnStartedAt={0}
          pendingTurn={false}
          stoppingTurn={false}
          draftText={draftText}
          attachments={[]}
          slashCommands={[]}
          snippets={collisionSnippets}
          onChangeDraft={setDraftText}
          onChangeAttachments={vi.fn()}
          onSend={onSend}
          onInterrupt={vi.fn()}
          onChangeModel={vi.fn()}
          onChangeEffort={vi.fn()}
          onChangeMode={vi.fn()}
          onChangeOption={vi.fn()}
          onLoadPermissions={vi.fn()}
          onChangePermissionProfile={vi.fn()}
          onChangeDetail={vi.fn()}
          onToggleTerminal={vi.fn()}
          onToggleInspector={vi.fn()}
          onOpenSettings={vi.fn()}
          onPreviewImage={vi.fn()}
          onToast={vi.fn()}
        />
      );
    }

    render(<CollisionHarness />);
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;

    // Exact slug `review` wins over alphabetically earlier substring `api-review`.
    fireEvent.change(textarea, { target: { value: '/snip review' } });
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(textarea.value).toBe('Exact review body');
    expect(onSend).not.toHaveBeenCalled();

    // Typing `/snip check auth` closes autocomplete once space follows slug so `auth` expands `check` instead of inserting `alpha`.
    fireEvent.change(textarea, { target: { value: '/snip check auth' } });
    expect(screen.queryByText('/snip alpha')).toBeNull();
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(textarea.value).toBe('Inspect auth cleanly');
    expect(onSend).not.toHaveBeenCalled();
  });

  it('prevents bare /snip from regressing and validates snippet byte limits locally in SettingsModal', async () => {
    const onSend = vi.fn();
    const onOpenSnippets = vi.fn();
    const onSaveSnippet = vi.fn(async (input) => input);

    function BareHarness() {
      const [draftText, setDraftText] = useState('/snip');
      return (
        <Composer
          t={t}
          client={null}
          activeThreadId=""
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
          workspace="/repo/modex"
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
          turnStartedAt={0}
          pendingTurn={false}
          stoppingTurn={false}
          draftText={draftText}
          attachments={[]}
          slashCommands={[]}
          snippets={SAMPLE_SNIPPETS}
          onChangeDraft={setDraftText}
          onChangeAttachments={vi.fn()}
          onSend={onSend}
          onInterrupt={vi.fn()}
          onChangeModel={vi.fn()}
          onChangeEffort={vi.fn()}
          onChangeMode={vi.fn()}
          onChangeOption={vi.fn()}
          onLoadPermissions={vi.fn()}
          onChangePermissionProfile={vi.fn()}
          onChangeDetail={vi.fn()}
          onToggleTerminal={vi.fn()}
          onToggleInspector={vi.fn()}
          onOpenSettings={vi.fn()}
          onOpenSnippets={onOpenSnippets}
          onPreviewImage={vi.fn()}
          onToast={vi.fn()}
        />
      );
    }

    render(<BareHarness />);
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;
    // Bare `/snip` + Enter opens Snippets tab and clears draft.
    fireEvent.keyDown(textarea, { key: 'Enter' });
    expect(onOpenSnippets).toHaveBeenCalledTimes(1);
    expect(textarea.value).toBe('');
    expect(onSend).not.toHaveBeenCalled();

    // Oversized body (> MAX_SNIPPET_BODY_BYTES) fails immediately on client without invoking onSaveSnippet.
    render(
      <SettingsModal
        t={t}
        open={true}
        initialTab="snippets"
        client={null}
        snippets={SAMPLE_SNIPPETS}
        onSaveSnippet={onSaveSnippet}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onClose={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.newSnippet }));
    fireEvent.change(screen.getByPlaceholderText(t.snippetNamePlaceholder), { target: { value: 'too-big' } });
    fireEvent.change(screen.getByPlaceholderText(t.snippetBodyPlaceholder), {
      target: { value: 'x'.repeat(MAX_SNIPPET_BODY_BYTES + 1) },
    });
    fireEvent.click(screen.getByRole('button', { name: t.snippetSave }));
    expect(onSaveSnippet).not.toHaveBeenCalled();
    expect(screen.getByText(/exceeds/i)).toBeTruthy();
  });

  it('supports create, immutable-name edit, insert, and Escape-safe confirm delete in SettingsModal Snippets tab', async () => {
    const onSaveSnippet = vi.fn(async (input) => ({
      name: input.name,
      title: input.title,
      description: input.description,
      body: input.body,
      tags: input.tags,
    }));
    const onDeleteSnippet = vi.fn(async () => true);
    const onInsertSnippet = vi.fn();
    const onClose = vi.fn();

    render(
      <SettingsModal
        t={t}
        open={true}
        initialTab="snippets"
        client={null}
        snippets={SAMPLE_SNIPPETS}
        onSaveSnippet={onSaveSnippet}
        onDeleteSnippet={onDeleteSnippet}
        onInsertSnippet={onInsertSnippet}
        themeMode="dark"
        darkThemeId="catppuccin-mocha"
        lightThemeId="catppuccin-latte"
        accentId="theme"
        lang="en"
        onChangeThemeMode={vi.fn()}
        onSelectTheme={vi.fn()}
        onSelectAccent={vi.fn()}
        onChangeLang={vi.fn()}
        onClose={onClose}
        onToast={vi.fn()}
      />,
    );

    // Search filters list.
    const search = screen.getByPlaceholderText(t.snippetsSearchPlaceholder);
    fireEvent.change(search, { target: { value: 'bug' } });
    expect(screen.getByText('/bug-hunt')).toBeTruthy();
    expect(screen.queryByText('/review-pr')).toBeNull();
    fireEvent.change(search, { target: { value: '' } });

    // Create new snippet via inline form.
    fireEvent.click(screen.getByRole('button', { name: t.newSnippet }));
    fireEvent.change(screen.getByPlaceholderText(t.snippetNamePlaceholder), { target: { value: '/New-Check' } });
    fireEvent.change(screen.getByPlaceholderText(t.snippetBodyPlaceholder), { target: { value: 'Run all tests cleanly' } });
    fireEvent.click(screen.getByRole('button', { name: t.snippetSave }));
    await waitFor(() =>
      expect(onSaveSnippet).toHaveBeenCalledWith(
        expect.objectContaining({ name: 'new-check', body: 'Run all tests cleanly' }),
      ),
    );

    // Edit existing snippet keeps Slug input disabled (immutable).
    const editButtons = screen.getAllByRole('button', { name: new RegExp(`^${t.editSnippet}\\b`) });
    fireEvent.click(editButtons[0]);
    const slugInput = screen.getByLabelText(t.snippetNameLabel) as HTMLInputElement;
    expect(slugInput.disabled).toBe(true);
    fireEvent.click(screen.getByRole('button', { name: t.cancel }));

    // Insert button passes expanded body and closes SettingsModal.
    const insertButtons = screen.getAllByRole('button', { name: t.snippetInsert });
    fireEvent.click(insertButtons[0]);
    expect(onInsertSnippet).toHaveBeenCalledWith('Audit  and check  regressions.', 'review-pr');
    expect(onClose).toHaveBeenCalledTimes(1);
    onClose.mockClear();

    // Confirmed delete opens ConfirmDialog and Escape closes only ConfirmDialog.
    fireEvent.click(screen.getByRole('button', { name: `${t.deleteAction} /bug-hunt` }));
    expect(screen.getByText(t.snippetDeleteConfirmTitle)).toBeTruthy();
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(onClose).not.toHaveBeenCalled();
    expect(screen.queryByText(t.snippetDeleteConfirmTitle)).toBeNull();

    // Re-open ConfirmDialog and confirm delete.
    fireEvent.click(screen.getByRole('button', { name: `${t.deleteAction} /bug-hunt` }));
    expect(screen.getByText(t.snippetDeleteConfirmTitle)).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: t.deleteAction }));
    await waitFor(() => expect(onDeleteSnippet).toHaveBeenCalledWith('bug-hunt'));
  });

  it('swallows initial GET /api/snippets failures silently without surfacing error toasts in useModexStore', async () => {
    const origWS = globalThis.WebSocket;
    const origFetch = globalThis.fetch;
    const origMatchMedia = window.matchMedia;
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

    class QuietWebSocket {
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
        const msg = JSON.parse(raw) as { type: string; id?: number };
        if (msg.type === 'auth') {
          queueMicrotask(() => {
            this.onmessage?.({
              data: JSON.stringify({ type: 'auth_ok', connected: true, workspace: '/ws' }),
            });
          });
        } else if (msg.type === 'rpc' && typeof msg.id === 'number') {
          queueMicrotask(() => {
            this.onmessage?.({
              data: JSON.stringify({ type: 'rpc_res', id: msg.id, result: { data: [] } }),
            });
          });
        }
      });
      close = vi.fn();
      constructor() {
        queueMicrotask(() => this.onopen?.());
      }
    }

    vi.stubGlobal('WebSocket', QuietWebSocket as unknown as typeof WebSocket);
    vi.stubGlobal(
      'fetch',
      vi.fn(async (input: string) => {
        if (input.endsWith('/api/snippets')) {
          return new Response(JSON.stringify({ error: 'simulated server error' }), { status: 500 });
        }
        return new Response(JSON.stringify({ ok: true }), { status: 200 });
      }),
    );
    const spyCfg = vi.spyOn(bridgeConfig, 'resolveBridgeConfig').mockResolvedValue({
      url: 'http://127.0.0.1:41998',
      ws_url: 'ws://127.0.0.1:41998/ws',
      token: 'tok-test',
      version: '0.1.0-test',
    });

    try {
      const { result, unmount } = renderHook(() => useModexStore());
      await waitFor(() => expect(result.current.hubStatus.connected).toBe(true));
      await new Promise((r) => setTimeout(r, 30));
      expect(result.current.snippets).toEqual([]);
      expect(result.current.toasts).toEqual([]);
      unmount();
    } finally {
      spyCfg.mockRestore();
      vi.unstubAllGlobals();
      globalThis.WebSocket = origWS;
      globalThis.fetch = origFetch;
      Object.defineProperty(window, 'matchMedia', {
        configurable: true,
        writable: true,
        value: origMatchMedia,
      });
    }
  });

  it('drops stale in-flight silent GET /api/snippets responses that settle after saveSnippet', async () => {
    let resolveStaleGet!: (v: { version: number; snippets: PromptSnippet[] }) => void;
    const staleGetPromise = new Promise<{ version: number; snippets: PromptSnippet[] }>((res) => {
      resolveStaleGet = res;
    });
    const fakeClient = {
      getSnippets: vi.fn(() => staleGetPromise),
      saveSnippet: vi.fn(async (input: { name: string; body: string }) => ({
        snippet: { name: input.name, body: input.body },
        snippets: [{ name: input.name, body: input.body }],
      })),
      deleteSnippet: vi.fn(),
    } as unknown as ModexWSClient;

    const { result, unmount } = renderHook(() => {
      const clientRef = useRef<ModexWSClient | null>(fakeClient);
      return useSnippetsController({ client: fakeClient, clientRef });
    });

    const staleRefresh = result.current.refreshSnippets({ silent: true });
    await act(async () => {
      await result.current.saveSnippet({ name: 'fresh', body: 'Fresh body' });
    });
    expect(result.current.snippets).toEqual([{ name: 'fresh', body: 'Fresh body' }]);

    await act(async () => {
      resolveStaleGet({ version: 1, snippets: [{ name: 'stale', body: 'Old body' }] });
      await staleRefresh;
    });
    expect(result.current.snippets).toEqual([{ name: 'fresh', body: 'Fresh body' }]);
    unmount();
  });
});
