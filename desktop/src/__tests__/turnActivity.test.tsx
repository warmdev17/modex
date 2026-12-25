import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { ActivitySteps } from '../components/ActivitySteps';
import { ChatTranscript } from '../components/ChatTranscript';
import { Composer } from '../components/Composer';
import { stringsFor } from '../i18n/strings';
import { decodeHistoryMessages, settleHistoricalRunningTools } from '../lib/parsers';
import { extractActiveTurnState, formatTurnActivityHeadline } from '../lib/turnActivity';
import type { ChatMessage, ToolEvent } from '../lib/types';

const t = stringsFor('en');

describe('Unified Antigravity Turn Activity', () => {
  it('extracts active turn messages and tools only while busy and prioritizes failed/running headlines', () => {
    const messages: ChatMessage[] = [
      { id: 'u1', role: 'user', text: 'First', attachments: [], tools: [], createdAt: 1 },
      {
        id: 'a1',
        role: 'assistant',
        text: 'Done',
        attachments: [],
        tools: [{ id: 'c1', kind: 'command', title: 'git status', status: 'completed' }],
        createdAt: 2,
      },
      { id: 'u2', role: 'user', text: 'Second', attachments: [], tools: [], createdAt: 3 },
      {
        id: 'a2',
        role: 'assistant',
        text: '',
        attachments: [],
        tools: [
          { id: 'r2', kind: 'thought', title: 'Planning tests', status: 'completed' },
          { id: 'c2', kind: 'command', title: 'pnpm test', status: 'running' },
        ],
        streaming: true,
        createdAt: 4,
      },
    ];

    const idle = extractActiveTurnState(messages, false);
    expect(idle.activeMessageIds.size).toBe(0);
    expect(idle.activeTools).toHaveLength(0);

    const active = extractActiveTurnState(messages, true);
    expect(active.activeMessageIds.has('a1')).toBe(false);
    expect(active.activeMessageIds.has('a2')).toBe(true);
    expect(active.activeTools.map((x) => x.id)).toEqual(['r2', 'c2']);
    expect(active.liveTitle).toBe('pnpm test');

    const failHeadline = formatTurnActivityHeadline(
      [
        { id: 't1', kind: 'thought', title: 'Thinking', status: 'completed' },
        { id: 'c1', kind: 'command', title: 'ls', status: 'completed' },
        { id: 'c2', kind: 'command', title: 'go test', status: 'failed' },
      ],
      t,
    );
    expect(failHeadline).toEqual({ leadKind: 'command', headline: 'go test · +1', failedCount: 1 });

    const thoughtOnly = formatTurnActivityHeadline(
      [{ id: 't1', kind: 'thought', title: 'Weighing tradeoffs', status: 'completed' }],
      t,
    );
    expect(thoughtOnly).toEqual({ leadKind: 'thought', headline: 'Weighing tradeoffs', failedCount: 0 });
  });

  it('anchors live Turn Activity inside ChatTranscript under active user message and keeps Composer clean', () => {
    const activeTools: ToolEvent[] = [
      { id: 'th-1', kind: 'thought', title: 'Checking repo', detail: 'Full reasoning text here', status: 'completed' },
      { id: 'cmd-1', kind: 'command', title: 'git status', detail: 'On branch main', status: 'running' },
    ];
    const userMsg: ChatMessage = {
      id: 'u-live',
      role: 'user',
      text: 'Inspect repo',
      attachments: [],
      tools: [],
      createdAt: Date.now() - 4000,
    };
    const streamingMsg: ChatMessage = {
      id: 'a-live',
      role: 'assistant',
      text: '',
      attachments: [],
      tools: activeTools,
      streaming: true,
      createdAt: Date.now() - 3000,
    };

    const { container } = render(
      <>
        <ChatTranscript
          t={t}
          threadId="th-1"
          messages={[userMsg, streamingMsg]}
          loadingThread={false}
          historyCursor={null}
          activeTurnMessageIds={new Set(['a-live'])}
          isTurnBusy
          activeTurnId="turn-live"
          turnStartedAt={Date.now() - 3000}
          stoppingTurn={false}
          activeTurnTools={activeTools}
          activeTurnLiveTitle="git status"
          client={null}
          onLoadOlder={vi.fn()}
          onPreviewImage={vi.fn()}
        />
        <Composer
          t={t}
          client={null}
          activeThreadId="th-1"
          activeAgent="codex"
          agents={[{ id: 'codex', label: 'Codex', ready: true, capabilities: ['plan_mode', 'steer'] }]}
          workspace="/repo"
          models={[]}
          activeModel="m"
          activeEffort=""
          activeMode="default"
          availableModes={['default', 'plan']}
          modeOptions={[]}
          thoughtOptions={[]}
          plannerOption={null}
          executorOption={null}
          permissionState={null}
          activeTurnId="turn-live"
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
          onToggleTerminal={vi.fn()}
          onToggleInspector={vi.fn()}
          onOpenSettings={vi.fn()}
          onPreviewImage={vi.fn()}
          onToast={vi.fn()}
        />
      </>,
    );

    // No blank message row or duplicate ActivitySteps inside transcript
    expect(container.querySelector('.mx-msg-assistant')).toBeNull();
    // No duplicate spinner in composer pulse footer and no live bar sticky in composer
    expect(container.querySelector('.mx-composer-pulse .mx-spin')).toBeNull();
    expect(container.querySelector('.mx-composer-outer .mx-live-activity-bar')).toBeNull();
    // Single clickable live bar inside transcript expands inline Turn activity region
    const liveBar = screen.getByRole('button', { name: /Turn activity: git status/i });
    expect(container.querySelector('.mx-transcript-inner')?.contains(liveBar)).toBe(true);
    expect(liveBar.getAttribute('aria-expanded')).toBe('false');
    fireEvent.click(liveBar);
    expect(liveBar.getAttribute('aria-expanded')).toBe('true');
    expect(screen.getByRole('region', { name: t.turnActivity })).toBeTruthy();

    // Expanding thought renders with unconstrained `.thought` class
    fireEvent.click(screen.getByRole('button', { name: /Checking repo/i }));
    expect(container.querySelector('.mx-step-detail-content.thought')).toBeTruthy();
  });

  it('decodes duration_ms for completed history turns and marks reopened active assistant streaming', () => {
    const msgs = decodeHistoryMessages([
      { id: 'u1', role: 'user', text: 'Check', duration_ms: 8500 },
      { id: 'c1', role: 'command', command: 'ls', status: 'completed', duration_ms: 1200 },
      { id: 'a1', role: 'assistant', text: 'All good.' },
    ]);
    expect(msgs[1].durationMs).toBe(8500);
    expect(msgs[1].tools[0].durationMs).toBe(1200);

    const active = settleHistoricalRunningTools(
      decodeHistoryMessages([
        { id: 'u2', role: 'user', text: 'Run' },
        { id: 'c2', role: 'command', command: 'pnpm test', status: 'inProgress' },
      ]),
      true,
    );
    expect(active[1].streaming).toBe(true);

    render(<ActivitySteps t={t} tools={msgs[1].tools} durationMs={msgs[1].durationMs} />);
    expect(screen.getByText(/Worked 8s/i)).toBeTruthy();
  });
});
