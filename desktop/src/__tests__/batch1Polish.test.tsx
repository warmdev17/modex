import { afterEach, describe, expect, it, vi } from 'vitest';
import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { ChatTranscript } from '../components/ChatTranscript';
import { Composer } from '../components/Composer';
import { DecisionPanel } from '../components/DecisionPanel';
import { ErrorBoundary } from '../components/ErrorBoundary';
import { FileViewerModal } from '../components/FileViewerModal';
import { HomeLaunchView } from '../components/HomeLaunchView';
import { ProjectModal } from '../components/ProjectModal';
import { ToastBanner } from '../components/ToastBanner';
import { stringsFor } from '../i18n/strings';
import { formatKeySpecLabel } from '../lib/keybindings';
import {
  ATTACHMENTS_STORAGE_KEY,
  DRAFTS_STORAGE_KEY,
  loadStoredAttachments,
  loadStoredDrafts,
  saveStoredAttachments,
  saveStoredDrafts,
} from '../state/useModexStore';
import type { ModexWSClient } from '../lib/wsClient';

const t = stringsFor('en');

function Boom(): React.ReactElement {
  throw new Error('render exploded');
}

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  window.localStorage?.removeItem?.(DRAFTS_STORAGE_KEY);
  window.localStorage?.removeItem?.(ATTACHMENTS_STORAGE_KEY);
});

describe('Desktop Batch 1 polish', () => {
  it('ErrorBoundary catches render errors and exposes Reload button', () => {
    const spy = vi.spyOn(console, 'error').mockImplementation(() => {});
    render(
      <ErrorBoundary>
        <Boom />
      </ErrorBoundary>,
    );
    expect(screen.getByRole('alert').textContent).toContain('render exploded');
    expect(screen.getByRole('button', { name: 'Reload' })).toBeTruthy();
    spy.mockRestore();
  });

  it('ToastBanner dismiss button invokes onDismiss with toast id', () => {
    const onDismiss = vi.fn();
    render(
      <ToastBanner
        toasts={[{ id: 7, text: 'Saved', isError: false }]}
        onDismiss={onDismiss}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: 'Dismiss notification' }));
    expect(onDismiss).toHaveBeenCalledWith(7);
  });

  it('ProjectModal closes on Escape and docked FileViewerModal closes on Escape only when focused', () => {
    const closeProject = vi.fn();
    const proj = render(
      <ProjectModal
        t={t}
        open
        client={null}
        defaultWorkspace="/tmp/ws"
        onClose={closeProject}
        onCreated={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(closeProject).toHaveBeenCalledTimes(1);
    proj.unmount();

    const closeViewer = vi.fn();
    const { container } = render(
      <FileViewerModal
        t={t}
        target={{ source: 'image-url', src: 'blob:demo', name: 'shot.png' }}
        client={null}
        variant="pane"
        onClose={closeViewer}
      />,
    );
    // Unfocused global Escape leaves docked pane open.
    fireEvent.keyDown(window, { key: 'Escape' });
    expect(closeViewer).not.toHaveBeenCalled();

    // Focused inside docked pane closes cleanly.
    const pane = container.querySelector('.mx-file-viewer-pane') as HTMLElement;
    pane.focus();
    fireEvent.keyDown(pane, { key: 'Escape' });
    expect(closeViewer).toHaveBeenCalledTimes(1);
  });

  it('Composer Escape dismisses slash autocomplete popup without clearing draft', () => {
    const onChangeDraft = vi.fn();
    render(
      <Composer
        t={t}
        client={null}
        activeThreadId="t1"
        activeAgent="codex"
        agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
        workspace="/ws"
        models={[]}
        activeModel=""
        activeEffort=""
        activeMode="default"
        availableModes={['default']}
        modeOptions={[]}
        thoughtOptions={[]}
        plannerOption={null}
        executorOption={null}
        permissionState={null}
        activeTurnId=""
        turnStartedAt={0}
        pendingTurn={false}
        stoppingTurn={false}
        draftText="/pl"
        attachments={[]}
        slashCommands={[]}
        snippets={[]}
        onChangeDraft={onChangeDraft}
        onChangeAttachments={vi.fn()}
        onSend={vi.fn()}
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
      />,
    );
    expect(screen.getByText('/plan')).toBeTruthy();
    const textarea = screen.getByRole('textbox') as HTMLTextAreaElement;
    fireEvent.keyDown(textarea, { key: 'Escape' });
    expect(screen.queryByText('/plan')).toBeNull();
    expect(textarea.value).toBe('/pl');
  });

  it('ChatTranscript smooth jumpToBottom ignores mid-flight scroll events', () => {
    const { container } = render(
      <ChatTranscript
        t={t}
        threadId="thr-1"
        messages={[{ id: 'm1', role: 'assistant', text: 'hello', attachments: [], tools: [], createdAt: 1 }]}
        loadingThread={false}
        historyCursor={null}
        detail="tech"
        client={null}
        onLoadOlder={vi.fn()}
        onPreviewImage={vi.fn()}
      />,
    );
    const scroller = container.querySelector('.mx-transcript-scroll') as HTMLDivElement;
    Object.defineProperty(scroller, 'scrollHeight', { configurable: true, value: 1000 });
    Object.defineProperty(scroller, 'clientHeight', { configurable: true, value: 400 });
    Object.defineProperty(scroller, 'scrollTop', { configurable: true, writable: true, value: 100 });
    scroller.scrollTo = vi.fn();

    fireEvent.scroll(scroller);
    const jumpBtn = screen.getByRole('button', { name: t.jumpToBottom });
    fireEvent.click(jumpBtn);
    expect(screen.queryByRole('button', { name: t.jumpToBottom })).toBeNull();

    // Simulate mid-flight smooth scroll position still far from bottom.
    scroller.scrollTop = 300;
    fireEvent.scroll(scroller);
    expect(screen.queryByRole('button', { name: t.jumpToBottom })).toBeNull();
  });

  it('DecisionPanel renders proposed plans via MarkdownText with code copy controls', () => {
    render(
      <DecisionPanel
        t={t}
        client={null as unknown as ModexWSClient}
        activeThreadId="t1"
        activeWorkspace="/ws"
        decisions={[]}
        pendingPlan={{
          threadId: 't1',
          turnId: 'turn-1',
          itemId: 'plan-1',
          planKey: 'turn-1:plan-1',
          text: '```ts\nconst x = 1;\n```',
        }}
        onDecisionResolved={vi.fn()}
        onPlanResolved={vi.fn()}
        onToast={vi.fn()}
      />,
    );
    expect(screen.getByRole('button', { name: t.copy })).toBeTruthy();
  });

  it('HomeLaunchView exposes Refresh agents button and invokes callback', () => {
    const onRefreshAgents = vi.fn();
    render(
      <HomeLaunchView
        t={t}
        agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: [] }]}
        projects={[]}
        connected
        homeAgent="codex"
        homeWorkspace="/ws"
        homeProjectId=""
        homePermissionMode="host-default"
        defaultWorkspace="/ws"
        onSelectAgent={vi.fn()}
        onSelectProject={vi.fn()}
        onChangeWorkspace={vi.fn()}
        onSelectPermissionMode={vi.fn()}
        onNewProject={vi.fn()}
        onRefreshAgents={onRefreshAgents}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.refreshAgents }));
    expect(onRefreshAgents).toHaveBeenCalledTimes(1);
  });

  it('persists per-thread drafts and attachments safely across reloads', () => {
    const store = new Map<string, string>();
    vi.stubGlobal('localStorage', {
      getItem: (k: string) => store.get(k) ?? null,
      setItem: (k: string, v: string) => {
        store.set(k, v);
      },
      removeItem: (k: string) => {
        store.delete(k);
      },
      clear: () => store.clear(),
    });
    saveStoredDrafts({ thrA: 'draft A', empty: '' });
    expect(loadStoredDrafts()).toEqual({ thrA: 'draft A' });

    saveStoredAttachments({
      thrA: [{ path: '/tmp/a.png', name: 'a.png', kind: 'image', size: 12 }],
      thrB: [{ path: '/tmp/b.txt', name: 'b.txt', kind: 'file' }],
    });
    expect(loadStoredAttachments()).toEqual({
      thrA: [{ path: '/tmp/a.png', name: 'a.png', kind: 'image', size: 12 }],
      thrB: [{ path: '/tmp/b.txt', name: 'b.txt', kind: 'file' }],
    });
  });

  it('formatKeySpecLabel uses Cmd on macOS and Ctrl elsewhere', () => {
    expect(formatKeySpecLabel('ctrl+shift+l', true)).toBe('Cmd+Shift+L');
    expect(formatKeySpecLabel('ctrl+shift+l', false)).toBe('Ctrl+Shift+L');
  });
});
