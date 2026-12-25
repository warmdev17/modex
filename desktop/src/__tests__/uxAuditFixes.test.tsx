import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { ActivitySteps } from '../components/ActivitySteps';
import { ChatTranscript } from '../components/ChatTranscript';
import { CheckpointsPanel } from '../components/CheckpointsPanel';
import { CommandPalette } from '../components/CommandPalette';
import { Composer } from '../components/Composer';
import { GitPanel } from '../components/GitPanel';
import { MessageBubble } from '../components/MessageBubble';
import { ModexSelect } from '../components/ModexSelect';
import { OrchestratorPanel } from '../components/OrchestratorPanel';
import { SettingsModal } from '../components/SettingsModal';
import { UsagePopover } from '../components/UsagePopover';
import { stringsFor } from '../i18n/strings';
import type { ToolEvent } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

function pendingClient(handlers?: Record<string, (params: unknown) => Promise<unknown>>): ModexWSClient {
  return {
    call: vi.fn((method: string, params?: unknown) => {
      if (handlers && handlers[method]) return handlers[method](params);
      return new Promise(() => {});
    }),
    onEvent: vi.fn(() => () => {}),
    onStatus: vi.fn(() => () => {}),
    connect: vi.fn(),
    close: vi.fn(),
    reconnectNow: vi.fn(),
    updateConfig: vi.fn(),
    fetchAttachmentObjectUrl: vi.fn(),
  } as unknown as ModexWSClient;
}

describe('ModexSelect Portal, Activity Vibe/Tech, Ctrl+M Shortcut, and Shimmer Skeletons', () => {
  const t = stringsFor('en');

  it('portals ModexSelect popover to document.body and flips up when bottom space is tight', () => {
    const origInnerH = window.innerHeight;
    const origGetRect = HTMLElement.prototype.getBoundingClientRect;
    Object.defineProperty(window, 'innerHeight', { configurable: true, writable: true, value: 800 });
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockImplementation(function (this: HTMLElement) {
      if (this.classList.contains('mx-select-trigger')) {
        return {
          left: 320,
          right: 520,
          top: 720,
          bottom: 754,
          width: 200,
          height: 34,
          x: 320,
          y: 720,
          toJSON: () => ({}),
        } as DOMRect;
      }
      return origGetRect.call(this);
    });

    try {
      const { container } = render(
        <ModexSelect
          value="default"
          placement="down"
          ariaLabel="Permissions"
          options={[
            { value: 'default', label: 'Host default' },
            { value: 'read-only', label: 'Read-only' },
            { value: 'workspace-write', label: 'Workspace write' },
            { value: 'full-access', label: 'Full access' },
          ]}
          onChange={vi.fn()}
        />,
      );

      fireEvent.click(screen.getByRole('button', { name: 'Permissions' }));
      expect(container.querySelector('.mx-popover')).toBeNull();
      const portalMenu = document.body.querySelector('.mx-popover.mx-popover-portal') as HTMLElement | null;
      expect(portalMenu).not.toBeNull();
      expect(portalMenu?.classList.contains('up')).toBe(true);
      expect(portalMenu?.style.position).toBe('fixed');
    } finally {
      vi.restoreAllMocks();
      Object.defineProperty(window, 'innerHeight', { configurable: true, writable: true, value: origInnerH });
    }
  });

  it('renders single borderless Antigravity Turn Activity summary with live thinking dots and inline detail toggles', () => {
    const completedTools: ToolEvent[] = [
      { id: 'cmd-1', kind: 'command', title: 'git status', detail: 'On branch main\nnothing to commit', status: 'completed' },
      { id: 'read-1', kind: 'read', title: 'src/App.tsx', status: 'completed' },
    ];

    const { container, rerender } = render(
      <ActivitySteps t={t} tools={completedTools} durationMs={12_000} streaming={false} />,
    );
    // Completed steps stay visible as a single quiet borderless collapsible summary row.
    const summaryBtn = screen.getByRole('button', { name: /git status · \+1/i });
    expect(summaryBtn.getAttribute('aria-expanded')).toBe('false');
    expect(screen.getByText(/Worked 12s/i)).toBeTruthy();

    // While running, renders flush-left live thinking dots alongside live status.
    const runningTools: ToolEvent[] = [
      { id: 'cmd-run', kind: 'command', title: 'pnpm test', status: 'running' },
    ];
    rerender(<ActivitySteps t={t} tools={runningTools} streaming />);
    expect(container.querySelector('.mx-live-thinking-dots')).toBeTruthy();
    expect(screen.getAllByText(/Working · pnpm test/).length).toBeGreaterThanOrEqual(1);

    // Completed summary expands inline and expands tool detail on demand.
    rerender(<ActivitySteps t={t} tools={completedTools} durationMs={12_000} streaming={false} />);
    const completedSummaryBtn = screen.getByRole('button', { name: /git status · \+1/i });
    expect(completedSummaryBtn.getAttribute('aria-expanded')).toBe('false');

    fireEvent.click(completedSummaryBtn);
    expect(completedSummaryBtn.getAttribute('aria-expanded')).toBe('true');
    const rowToggle = screen.getByRole('button', { name: /^CMD\s+git status/i });
    expect(rowToggle.getAttribute('aria-expanded')).toBe('false');
    expect(screen.queryByText(/On branch main/)).toBeNull();

    fireEvent.click(rowToggle);
    expect(rowToggle.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByText(/On branch main/)).toBeTruthy();
  });

  it('advertises Ctrl+M mode shortcut in Composer footer and CommandPalette', () => {
    const onCycleMode = vi.fn();
    render(
      <>
        <Composer
          t={t}
          client={null}
          activeThreadId="th-1"
          activeAgent="antigravity"
          agents={[{ id: 'antigravity', label: 'Antigravity', ready: true, capabilities: ['plan_mode', 'session_options'] }]}
          workspace="/repo"
          models={[{ id: 'gemini-4-neon', displayName: 'Gemini 4 Neon' }]}
          activeModel="gemini-4-neon"
          activeEffort="high"
          activeMode="default"
          availableModes={['default', 'plan']}
          modeOptions={[
            { id: 'default', label: 'Default' },
            { id: 'plan', label: 'Plan' },
          ]}
          thoughtOptions={[]}
          plannerOption={null}
          executorOption={null}
          permissionState={null}
          activeTurnId=""
          turnStartedAt={0}
          pendingTurn={false}
          stoppingTurn={false}
          draftText=""
          attachments={[]}
          slashCommands={[]}
          onChangeDraft={vi.fn()}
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
        />
        <CommandPalette
          t={t}
          open
          agents={[]}
          sessions={[]}
          onClose={vi.fn()}
          onNewChat={vi.fn()}
          onNewProject={vi.fn()}
          onSelectSession={vi.fn()}
          onToggleTerminal={vi.fn()}
          onCycleMode={onCycleMode}
          onToggleThemeMode={vi.fn()}
          onOpenSettings={vi.fn()}
        />
      </>,
    );

    expect(screen.getByText(/Ctrl\+M mode · Ctrl\+V image/i)).toBeTruthy();
    const switchBtn = screen.getByRole('button', { name: /Switch mode/i });
    fireEvent.click(switchBtn);
    expect(onCycleMode).toHaveBeenCalledTimes(1);
  });

  it('uses fixed height on SettingsModal and renders Skeleton bones across pending views', () => {
    const mock = pendingClient();
    const { container } = render(
      <>
        <SettingsModal
          t={t}
          open
          initialTab="host"
          workspace="/repo"
          client={mock}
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
        />
        <ChatTranscript
          t={t}
          threadId="th-load"
          messages={[]}
          loadingThread
          historyCursor={null}
          detail="vibe"
          client={null}
          onLoadOlder={vi.fn()}
          onPreviewImage={vi.fn()}
        />
        <CheckpointsPanel t={t} client={mock} activeThreadId="th-1" workspace="/repo" onToast={vi.fn()} />
        <OrchestratorPanel t={t} client={mock} activeThreadId="th-1" workspace="/repo" agents={[]} onToast={vi.fn()} />
        <GitPanel t={t} client={mock} activeThreadId="th-1" workspace="/repo" onToast={vi.fn()} />
      </>,
    );

    const modalCard = container.querySelector('.mx-modal-card') as HTMLElement | null;
    expect(modalCard?.style.height).toBe('min(680px, 84vh)');
    expect(modalCard?.style.maxWidth).toBe('860px');
    expect(modalCard?.querySelector('.mx-modal-head .mx-seg')).toBeNull();
    expect(modalCard?.querySelector('.mx-settings-nav')).toBeTruthy();
    expect(screen.getByText(t.settingsGroupApp)).toBeTruthy();
    expect(screen.getByText(t.settingsGroupHost)).toBeTruthy();
    expect(screen.getByLabelText('Loading host storage status').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);
    expect(screen.getByLabelText('Loading conversation…').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);
    expect(screen.getByLabelText('Loading checkpoints').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);
    expect(screen.getByLabelText('Loading orchestrator runs').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);
    expect(screen.getByLabelText('Loading git status').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);

    // Ensure premature empty states are NOT flashed while pending
    expect(screen.queryByText(t.checkpointsEmpty)).toBeNull();
    expect(screen.queryByText(t.orchestratorEmpty)).toBeNull();

    // Switch Settings to Accounts -> renders Accounts skeletons while pending
    fireEvent.click(screen.getByRole('button', { name: t.accountsTab }));
    expect(screen.getByLabelText('Loading accounts').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);
  });

  it('replaces failed ImageAttachmentTile skeleton with static fallback and keeps CheckpointsPanel skeleton across stale thread switch', async () => {
    const failingClient = pendingClient();
    (failingClient.fetchAttachmentObjectUrl as unknown as ReturnType<typeof vi.fn>).mockRejectedValue(
      new Error('not found'),
    );

    const { container } = render(
      <>
        <MessageBubble
          t={t}
          detail="vibe"
          client={failingClient}
          onPreviewImage={vi.fn()}
          msg={{
            id: 'u-img',
            role: 'user',
            text: 'check img',
            tools: [],
            attachments: [{ kind: 'image', path: '/missing/img.png', name: 'shot.png' }],
            createdAt: 1,
          }}
        />
        <UsagePopover t={t} usage={null} loading activeThreadId="th-1" onRefresh={vi.fn()} />
      </>,
    );

    await waitFor(() => {
      expect(container.querySelector('.mx-msg-img-tile .mx-skeleton')).toBeNull();
    });
    expect(screen.getByText('shot.png')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: /Usage/i }));
    expect(screen.getByLabelText('Loading usage').querySelectorAll('.mx-skeleton').length).toBeGreaterThan(0);

    // Rapid thread switch in CheckpointsPanel: stale rejection on th-a must NOT clear th-b's skeleton.
    let rejectA!: (err: Error) => void;
    const staleClient = pendingClient({
      'checkpoints/list': (p) => {
        const tid = (p as { thread_id?: string })?.thread_id;
        if (tid === 'th-a') {
          return new Promise((_, rej) => {
            rejectA = rej;
          });
        }
        return new Promise(() => {});
      },
    });

    const cpView = render(
      <CheckpointsPanel t={t} client={staleClient} activeThreadId="th-a" workspace="/repo" onToast={vi.fn()} />,
    );
    expect(cpView.getByLabelText('Loading checkpoints')).toBeTruthy();

    cpView.rerender(
      <CheckpointsPanel t={t} client={staleClient} activeThreadId="th-b" workspace="/repo" onToast={vi.fn()} />,
    );
    rejectA(new Error('stale thread aborted'));
    await Promise.resolve();
    await Promise.resolve();

    expect(cpView.getByLabelText('Loading checkpoints')).toBeTruthy();
    expect(cpView.queryByText(t.checkpointsEmpty)).toBeNull();
  });

  it('closes ModexSelect portal on modex:close-popovers event and leaves z-index to CSS', () => {
    render(
      <ModexSelect
        value="a"
        ariaLabel="Selector"
        options={[
          { value: 'a', label: 'Alpha' },
          { value: 'b', label: 'Beta' },
        ]}
        onChange={vi.fn()}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: 'Selector' }));
    const portal = document.body.querySelector('.mx-popover.mx-popover-portal') as HTMLElement | null;
    expect(portal).not.toBeNull();
    expect(portal?.style.zIndex).toBe('');

    fireEvent(window, new Event('modex:close-popovers'));
    expect(document.body.querySelector('.mx-popover.mx-popover-portal')).toBeNull();
  });
});
