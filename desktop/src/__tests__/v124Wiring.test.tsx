import { act, fireEvent, render, renderHook, screen, waitFor } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { CommandPalette } from '../components/CommandPalette';
import { ComposerAttachmentsBar, ComposerUploadProgressRow } from '../components/ComposerAttachmentsBar';
import { GlobalSearchModal } from '../components/GlobalSearchModal';
import { InspectorPane } from '../components/InspectorPane';
import { MarkdownText } from '../components/MarkdownView';
import { MessageBubble } from '../components/MessageBubble';
import { Sidebar } from '../components/Sidebar';
import { TopBar } from '../components/TopBar';
import { useDesktopShortcuts } from '../hooks/useDesktopShortcuts';
import { stringsFor } from '../i18n/strings';
import { DEFAULT_DESKTOP_KEYBINDINGS } from '../lib/keybindings';
import type { ChatMessage, SessionItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';
import { BOOKMARKS_STORAGE_KEY, loadBookmarks } from '../state/bookmarks';
import {
  ATTACHMENTS_STORAGE_KEY,
  DRAFTS_STORAGE_KEY,
  useHostBookmarks,
  useMessagesSearchCache,
  useSessionPersistence,
} from '../state/useSessionPersistence';

const EN = stringsFor('en');
const VI = stringsFor('vi');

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

function ShortcutHarness(props: Partial<Parameters<typeof useDesktopShortcuts>[0]>) {
  useDesktopShortcuts({
    keybindings: DEFAULT_DESKTOP_KEYBINDINGS,
    previewSupported: true,
    paletteOpen: false,
    globalSearchOpen: false,
    projectModalOpen: false,
    orchModalOpen: false,
    settingsOpen: false,
    takeoverConfirmOpen: false,
    lightboxOpen: false,
    activeThreadId: 'th-1',
    activeOrchRunId: '',
    activeTurnId: '',
    pendingTurn: false,
    cycleModeListLength: 0,
    cycleMode: vi.fn(),
    setPaletteOpen: vi.fn(),
    setPreviewOpen: vi.fn(),
    onToggleTerminal: vi.fn(),
    onToggleSidebar: vi.fn(),
    onToggleInspector: vi.fn(),
    onAdjustZoom: vi.fn(),
    onResetZoom: vi.fn(),
    onResetToHome: vi.fn(),
    onInterruptTurn: vi.fn(),
    ...props,
  });
  return null;
}

describe('v124 Wave 2 wiring', () => {
  beforeEach(() => {
    vi.stubGlobal('localStorage', createMemoryStorage());
  });

  afterEach(() => {
    vi.unstubAllGlobals();
  });

  it('triggers Global Search on Ctrl/Cmd+Shift+F with terminal and modal guards', () => {
    const onOpenGlobalSearch = vi.fn();
    const onOpenTranscriptSearch = vi.fn();

    const { container, rerender } = render(
      <div>
        <div className="xterm">
          <textarea data-testid="term-area" />
        </div>
        <button type="button" data-testid="outside">Outside</button>
        <ShortcutHarness
          onOpenGlobalSearch={onOpenGlobalSearch}
          onOpenTranscriptSearch={onOpenTranscriptSearch}
        />
      </div>,
    );

    const termArea = container.querySelector('[data-testid="term-area"]') as HTMLTextAreaElement;
    termArea.focus();
    fireEvent.keyDown(termArea, { key: 'F', ctrlKey: true, shiftKey: true });
    expect(onOpenGlobalSearch).not.toHaveBeenCalled();

    const outside = container.querySelector('[data-testid="outside"]') as HTMLButtonElement;
    outside.focus();
    fireEvent.keyDown(outside, { key: 'F', ctrlKey: true, shiftKey: true });
    fireEvent.keyDown(outside, { key: 'F', metaKey: true, shiftKey: true });
    expect(onOpenGlobalSearch).toHaveBeenCalledTimes(2);
    expect(onOpenTranscriptSearch).not.toHaveBeenCalled();

    rerender(
      <div>
        <button type="button" data-testid="outside">Outside</button>
        <ShortcutHarness
          globalSearchOpen
          onOpenGlobalSearch={onOpenGlobalSearch}
          onOpenTranscriptSearch={onOpenTranscriptSearch}
        />
      </div>,
    );
    fireEvent.keyDown(outside, { key: 'F', ctrlKey: true, shiftKey: true });
    expect(onOpenGlobalSearch).toHaveBeenCalledTimes(2);
  });

  it('exposes Global Search in Sidebar, CommandPalette, and forwards query from GlobalSearchModal', () => {
    const onOpenGlobalSearch = vi.fn();
    const { unmount: unmountSidebar } = render(
      <Sidebar
        t={EN}
        client={null}
        projects={[]}
        sessions={[]}
        activeThreadId=""
        showArchived={false}
        expandedProjects={[]}
        hostname="host"
        versionStr="v1"
        onSetShowArchived={vi.fn()}
        onToggleProject={vi.fn()}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onOpenGlobalSearch={onOpenGlobalSearch}
        onRefresh={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: EN.globalSearchTitle }));
    expect(onOpenGlobalSearch).toHaveBeenCalledTimes(1);
    unmountSidebar();

    const onClosePalette = vi.fn();
    const { unmount: unmountPalette } = render(
      <CommandPalette
        t={EN}
        open
        agents={[]}
        sessions={[]}
        onClose={onClosePalette}
        onNewChat={vi.fn()}
        onNewProject={vi.fn()}
        onSelectSession={vi.fn()}
        onOpenGlobalSearch={onOpenGlobalSearch}
        onToggleTerminal={vi.fn()}
        onToggleThemeMode={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: new RegExp(EN.globalSearchTitle) }));
    expect(onOpenGlobalSearch).toHaveBeenCalledTimes(2);
    expect(onClosePalette).toHaveBeenCalledTimes(1);
    unmountPalette();

    const onSelect = vi.fn();
    const threads: SessionItem[] = [
      { id: 't1', agent: 'codex', title: 'Search target', workspace: '/repo', projectId: '', updatedAt: 10 },
    ];
    const messagesByThread: Record<string, ChatMessage[]> = {
      t1: [{ id: 'm1', role: 'assistant', text: 'Found special needle', attachments: [], tools: [], createdAt: 11 }],
    };
    render(
      <GlobalSearchModal
        open
        threads={threads}
        messagesByThread={messagesByThread}
        onSelect={onSelect}
        onClose={vi.fn()}
      />,
    );
    fireEvent.change(screen.getByRole('textbox'), { target: { value: 'needle' } });
    fireEvent.click(screen.getByRole('option', { name: /Search target/i }));
    expect(onSelect).toHaveBeenCalledWith(expect.objectContaining({ threadId: 't1', messageId: 'm1' }), 'needle');
  });

  it('toggles bookmarks on MessageBubble and manages Saved messages popover in TopBar', () => {
    const onToggleBookmark = vi.fn();
    const assistantMsg: ChatMessage = {
      id: 'a1',
      role: 'assistant',
      text: 'Important insight',
      attachments: [],
      tools: [],
      createdAt: 1,
    };
    const { rerender, unmount } = render(
      <MessageBubble
        t={EN}
        msg={assistantMsg}
        client={null}
        bookmarked={false}
        onToggleBookmark={onToggleBookmark}
        onPreviewImage={vi.fn()}
      />,
    );
    const saveBtn = screen.getByRole('button', { name: EN.bookmarkAdd });
    expect(saveBtn.getAttribute('aria-pressed')).toBe('false');
    fireEvent.click(saveBtn);
    expect(onToggleBookmark).toHaveBeenCalledWith(assistantMsg);

    rerender(
      <MessageBubble
        t={EN}
        msg={assistantMsg}
        client={null}
        bookmarked
        onToggleBookmark={onToggleBookmark}
        onPreviewImage={vi.fn()}
      />,
    );
    const removeBtn = screen.getByRole('button', { name: EN.bookmarkRemove });
    expect(removeBtn.getAttribute('aria-pressed')).toBe('true');
    unmount();

    const onSelectBookmark = vi.fn();
    const onRemoveBookmark = vi.fn();
    render(
      <TopBar
        t={EN}
        sidebarOpen={false}
        onToggleSidebar={vi.fn()}
        inspectorOpen={false}
        onToggleInspector={vi.fn()}
        terminalOpen={false}
        onToggleTerminal={vi.fn()}
        activeThreadId="th-1"
        sessionTitle="Chat"
        activeAgent="codex"
        workspacePath="/repo"
        usage={null}
        onRefreshUsage={vi.fn()}
        hasMessages
        threadBookmarks={[
          { id: 'th-1:a1', threadId: 'th-1', messageId: 'a1', snippet: 'Important insight', createdAt: 10 },
        ]}
        onSelectBookmark={onSelectBookmark}
        onRemoveBookmark={onRemoveBookmark}
        hubStatus={{ connected: true, reconnecting: false }}
        onRetryHub={vi.fn()}
        onOpenPalette={vi.fn()}
        onOpenSettings={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: EN.bookmarksTitle }));
    expect(screen.getByRole('dialog', { name: EN.bookmarksTitle })).toBeTruthy();
    expect(screen.getByRole('list', { name: EN.bookmarksTitle })).toBeTruthy();
    expect(screen.getAllByRole('listitem')).toHaveLength(1);

    fireEvent.click(screen.getByRole('button', { name: EN.bookmarkRemove }));
    expect(onRemoveBookmark).toHaveBeenCalledWith('th-1', 'a1');

    fireEvent.click(screen.getByRole('button', { name: 'Important insight' }));
    expect(onSelectBookmark).toHaveBeenCalledWith('a1');
    expect(screen.queryByRole('dialog', { name: EN.bookmarksTitle })).toBeNull();
  });

  it('forwards messages and onAskAgentCommit through InspectorPane with VI localization', async () => {
    const client = {
      call: vi.fn(async (method: string) => {
        if (method === 'git/status') {
          return {
            is_repo: true,
            branch: 'feat/v124',
            staged_files: [{ path: 'src/a.ts', status: 'M', staged: true }],
            unstaged_files: [],
            total_files: 1,
            stash_count: 0,
          };
        }
        if (method === 'git/branches') return { branches: [{ name: 'feat/v124', current: true }] };
        if (method === 'git/stashes') return { stashes: [] };
        return {};
      }),
    } as unknown as ModexWSClient;

    const msgs: ChatMessage[] = [
      { id: 'u1', role: 'user', text: 'Check', attachments: [], tools: [], createdAt: 1 },
      { id: 'a1', role: 'assistant', text: 'OK', attachments: [], durationMs: 1500, tools: [], createdAt: 2 },
    ];
    const onAskAgentCommit = vi.fn();

    const { rerender } = render(
      <InspectorPane
        t={VI}
        tab="session"
        onChangeTab={vi.fn()}
        onClose={vi.fn()}
        client={client}
        activeThreadId="th-1"
        activeAgent="codex"
        activeWorkspace="/repo"
        homeWorkspace="/repo"
        activeModel="gpt-test"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        messages={msgs}
        usage={{ contextTokens: 5000, contextWindow: 10000, groups: [] }}
        goal={null}
        onAskAgentCommit={onAskAgentCommit}
        onGoalChanged={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(screen.getByText(VI.sessionInsightsTitle)).toBeTruthy();
    expect(screen.getByText('50%')).toBeTruthy();

    rerender(
      <InspectorPane
        t={VI}
        tab="git"
        onChangeTab={vi.fn()}
        onClose={vi.fn()}
        client={client}
        activeThreadId="th-1"
        activeAgent="codex"
        activeWorkspace="/repo"
        homeWorkspace="/repo"
        activeModel="gpt-test"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        messages={msgs}
        usage={null}
        goal={null}
        onAskAgentCommit={onAskAgentCommit}
        onGoalChanged={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    await waitFor(() => expect(screen.getByRole('button', { name: VI.gitDraftCommitWithAgent })).toBeTruthy());
    fireEvent.click(screen.getByRole('button', { name: VI.gitDraftCommitWithAgent }));
    expect(onAskAgentCommit).toHaveBeenCalledTimes(1);
    expect(onAskAgentCommit.mock.calls[0][0]).toContain('src/a.ts');
  });

  it('localizes Markdown table header controls in VI', () => {
    render(<MarkdownText t={VI} text={'| A | B |\n| --- | --- |\n| 1 | 2 |'} />);
    expect(screen.getByText(VI.markdownTable)).toBeTruthy();
    expect(screen.getByRole('button', { name: VI.markdownCopyMdAria })).toBeTruthy();
    expect(screen.getByRole('button', { name: VI.markdownCopyCsvAria })).toBeTruthy();
  });

  it('persists drafts/attachments, isolates/prunes host bookmarks, and caches messages per host', () => {
    const onUnmount = vi.fn();
    const { result: persistResult, unmount: unmountPersist } = renderHook(() => useSessionPersistence(onUnmount));
    act(() => {
      persistResult.current.setDrafts({ t1: 'saved draft' });
      persistResult.current.setAttachmentsByThread({
        t1: [{ path: '/tmp/a.txt', name: 'a.txt', kind: 'file' }],
      });
    });
    unmountPersist();
    expect(onUnmount).toHaveBeenCalledTimes(1);
    expect(JSON.parse(globalThis.localStorage.getItem(DRAFTS_STORAGE_KEY) ?? '{}')).toEqual({ t1: 'saved draft' });
    expect(JSON.parse(globalThis.localStorage.getItem(ATTACHMENTS_STORAGE_KEY) ?? '{}').t1).toHaveLength(1);

    const { result: bmResult, rerender: rerenderBm } = renderHook(({ host }) => useHostBookmarks(host), {
      initialProps: { host: 'host-1' },
    });
    act(() => {
      expect(bmResult.current.toggleMessageBookmark({ threadId: 't1', messageId: 'm1', snippet: 'Keep' })).toBe(true);
      expect(bmResult.current.toggleMessageBookmark({ threadId: 't2', messageId: 'm2', snippet: 'Drop' })).toBe(true);
    });
    expect(loadBookmarks('host-1')).toHaveLength(2);
    expect(globalThis.localStorage.getItem(BOOKMARKS_STORAGE_KEY)).toBeTruthy();

    rerenderBm({ host: 'host-2' });
    expect(bmResult.current.bookmarks).toHaveLength(0);

    rerenderBm({ host: 'host-1' });
    act(() => {
      bmResult.current.pruneBookmarksForRemovedThreads(['t2']);
    });
    expect(bmResult.current.bookmarks.map((b) => b.threadId)).toEqual(['t1']);

    const { result: cacheResult, rerender: rerenderCache } = renderHook(
      ({ host, tid, msgs }: { host: string; tid: string; msgs: ChatMessage[] }) =>
        useMessagesSearchCache(host, tid, msgs),
      {
        initialProps: {
          host: 'host-1',
          tid: 't1',
          msgs: [{ id: 'm1', role: 'user' as const, text: 'alpha', attachments: [], tools: [], createdAt: 1 }],
        },
      },
    );
    expect(cacheResult.current.getMessagesSnapshot().t1?.[0].text).toBe('alpha');
    rerenderCache({ host: 'host-2', tid: '', msgs: [] });
    expect(cacheResult.current.getMessagesSnapshot()).toEqual({});
  });

  it('renders ComposerAttachmentsBar and ComposerUploadProgressRow cleanly', () => {
    const onChangeAttachments = vi.fn();
    const onOpenAttachment = vi.fn();
    const onCancel = vi.fn();

    render(
      <div>
        <ComposerUploadProgressRow
          t={EN}
          progress={{ uploading: true, activeFileName: 'spec.md', completedCount: 0, totalCount: 2 }}
          onCancel={onCancel}
        />
        <ComposerAttachmentsBar
          attachments={[{ path: '/tmp/spec.md', name: 'spec.md', kind: 'file' }]}
          client={null}
          onChangeAttachments={onChangeAttachments}
          onPreviewImage={vi.fn()}
          onOpenAttachment={onOpenAttachment}
        />
      </div>,
    );
    expect(screen.getByText('Uploading spec.md (1/2)')).toBeTruthy();
    fireEvent.click(screen.getByRole('button', { name: EN.cancel }));
    expect(onCancel).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: 'spec.md' }));
    expect(onOpenAttachment).toHaveBeenCalledWith({ path: '/tmp/spec.md', name: 'spec.md', kind: 'file' });

    fireEvent.click(screen.getByRole('button', { name: 'Remove attachment' }));
    expect(onChangeAttachments).toHaveBeenCalledTimes(1);
  });
});
