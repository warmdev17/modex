import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import { ActivitySteps } from '../components/ActivitySteps';
import { SessionInspector } from '../components/SessionInspector';
import { stringsFor } from '../i18n/strings';
import {
  applySubagentConnectionState,
  capSubagentsList,
  decodeHistoryMessages,
  extractSubagentsFromHistory,
  mergeOlderSubagents,
  normalizeAgentActivityId,
  partitionSubagents,
  resolveAgentActivityStatus,
  upsertSubagentActivity,
} from '../lib/parsers';
import type { SubagentItem, ToolEvent } from '../lib/types';

afterEach(cleanup);

describe('subagent activity helpers and UI', () => {
  const t = stringsFor('en');

  it('drops :summary: agent_activity from inline chat while capturing it in timeline', () => {
    const raw = [
      { id: 'u1', role: 'user', text: 'check agents' },
      {
        id: 'sub-live:summary:running',
        role: 'agent_activity',
        turn_id: 'turn-1',
        activity_item: {
          action: 'started',
          live: true,
          targets: [{ id: 'sub-live', label: 'Live Reviewer', status: 'running' }],
        },
      },
      {
        id: 'sub-old:summary:completed',
        role: 'agent_activity',
        activity_item: {
          action: 'completed',
          targets: [{ id: 'sub-old', label: 'Old Helper', status: 'completed' }],
        },
      },
      {
        id: 'sub-stale:summary:running',
        role: 'agent_activity',
        activity_item: {
          action: 'started',
          live: false,
          targets: [{ id: 'sub-stale', label: 'Stale Agent', status: 'in_progress' }],
        },
      },
      { id: 'a1', role: 'assistant', text: 'all checked' },
    ];

    const msgs = decodeHistoryMessages(raw);
    expect(msgs).toHaveLength(2);
    expect(msgs.every((m) => m.tools.length === 0)).toBe(true);

    const timeline = extractSubagentsFromHistory(raw, '', true);
    expect(timeline).toHaveLength(3);
    expect(timeline[0]).toMatchObject({ id: 'sub-live', status: 'running', live: true, hasLabel: true });
    expect(timeline[1]).toMatchObject({ id: 'sub-old', status: 'completed', hasLabel: true });
    expect(timeline[2]).toMatchObject({ id: 'sub-stale', status: 'unknown', hasLabel: true });

    expect(normalizeAgentActivityId('agy-sub:1:summary:completed')).toBe('agy-sub:1');
    expect(normalizeAgentActivityId('oc-sub:2:summary:activity')).toBe('oc-sub:2');
  });

  it('handles merge backfill, partial targets, aggregate error override, disconnect downgrade, and caps', () => {
    const merged = mergeOlderSubagents(
      [{ id: 'sub-x', label: 'Named Reviewer', hasLabel: true, status: 'completed', action: 'completed', openable: true }],
      [{ id: 'sub-x', label: 'Agent sub-x', hasLabel: false, status: 'unknown' }],
    );
    expect(merged[0]).toMatchObject({
      label: 'Named Reviewer',
      hasLabel: true,
      status: 'completed',
      action: 'completed',
      openable: true,
    });

    expect(resolveAgentActivityStatus('completed', 'completed', [{ status: 'errored' }])).toBe('failed');

    const partial = upsertSubagentActivity(
      [],
      {
        action: 'waited',
        targets: [
          { id: 'a', label: 'A', status: 'completed' },
          { id: 'b', label: 'B', status: '' },
        ],
      },
      false,
    );
    expect(partial.find((x) => x.id === 'a')?.status).toBe('completed');
    expect(partial.find((x) => x.id === 'b')?.status).toBe('unknown');

    const offline = applySubagentConnectionState(
      [{ id: 'r1', label: 'Run', status: 'running', live: true }],
      false,
    );
    expect(offline[0]).toMatchObject({ status: 'unknown', live: false });

    const many = Array.from({ length: 260 }, (_, i) => ({
      id: `d-${i}`,
      label: `Done ${i}`,
      status: i === 259 ? 'running' : 'completed',
    }));
    const capped = capSubagentsList(many, 256);
    expect(capped).toHaveLength(256);
    expect(capped.some((x) => x.id === 'd-259')).toBe(true);
    expect(capped.some((x) => x.id === 'd-0')).toBe(false);
  });

  it('partitions running newest-first and collapses completed past 5', () => {
    const items: SubagentItem[] = [
      ...Array.from({ length: 7 }, (_, i) => ({
        id: `d${i + 1}`,
        label: `Done ${i + 1}`,
        status: 'completed',
      })),
      { id: 'r1', label: 'Run 1', status: 'running', live: true },
      { id: 'p1', label: 'Pending 1', status: 'pendingInit', live: true },
    ];

    const all = partitionSubagents(items, 'all', false);
    expect(all.totalCount).toBe(9);
    expect(all.runningCount).toBe(2);
    expect(all.doneCount).toBe(7);
    expect(all.hiddenCount).toBe(2);
    expect(all.canCollapse).toBe(false);
    expect(all.visible.map((x) => x.id)).toEqual(['p1', 'r1', 'd7', 'd6', 'd5', 'd4', 'd3']);

    const expanded = partitionSubagents(items, 'all', true);
    expect(expanded.visible).toHaveLength(9);
    expect(expanded.hiddenCount).toBe(0);
    expect(expanded.canCollapse).toBe(true);

    const runningOnly = partitionSubagents(items, 'running', false);
    expect(runningOnly.visible.map((x) => x.id)).toEqual(['p1', 'r1']);

    const doneCollapsed = partitionSubagents(items, 'done', false);
    expect(doneCollapsed.visible.map((x) => x.id)).toEqual(['d7', 'd6', 'd5', 'd4', 'd3']);
    expect(doneCollapsed.hiddenCount).toBe(2);
  });

  it('folds completed agent steps by index even with empty/duplicate IDs', () => {
    const tools: ToolEvent[] = [
      { id: 'cmd-1', kind: 'command', title: 'vitest run', status: 'completed' },
      ...Array.from({ length: 7 }, (_, i) => ({
        id: '',
        kind: 'agent' as const,
        title: `completed: Worker ${i + 1}`,
        status: 'completed' as const,
      })),
      { id: 'ag-err', kind: 'agent', title: 'errored: Broken', status: 'failed' },
      { id: 'ag-run', kind: 'agent', title: 'started: Active', status: 'running' },
    ];

    render(<ActivitySteps t={t} tools={tools} detail="tech" />);
    fireEvent.click(screen.getByRole('button', { expanded: false }));

    expect(screen.getByText('vitest run')).toBeTruthy();
    expect(screen.getByText('errored: Broken')).toBeTruthy();
    expect(screen.getByText('started: Active')).toBeTruthy();
    expect(screen.getByText('completed: Worker 7')).toBeTruthy();
    expect(screen.getByText('completed: Worker 3')).toBeTruthy();
    expect(screen.queryByText('completed: Worker 1')).toBeNull();
    expect(screen.queryByText('completed: Worker 2')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Show 2 more completed' }));
    expect(screen.getByText('completed: Worker 1')).toBeTruthy();
    expect(screen.getByText('completed: Worker 2')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Hide older completed' }));
    expect(screen.queryByText('completed: Worker 1')).toBeNull();
  });

  it('renders localized VI statuses and downgrade on disconnect in SessionInspector', () => {
    const vi = stringsFor('vi');
    const subagents: SubagentItem[] = [
      ...Array.from({ length: 7 }, (_, i) => ({
        id: `d${i + 1}`,
        label: `Done Agent ${i + 1}`,
        status: 'completed',
      })),
      { id: 'r1', label: 'Running Reviewer', status: 'running', live: true },
    ];

    const { rerender } = render(
      <SessionInspector
        t={vi}
        client={null}
        connected={true}
        activeThreadId="thr-1"
        activeAgent="antigravity"
        activeWorkspace="/repo/modex"
        activeModel="model-x"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        subagents={subagents}
        usage={null}
        goal={null}
        onGoalChanged={() => {}}
        onToast={() => {}}
      />,
    );

    expect(screen.getByText('Hoạt động subagent')).toBeTruthy();
    expect(screen.getByText('Đang chạy')).toBeTruthy();
    expect(screen.getAllByText('Hoàn tất').length).toBe(5);
    expect(screen.queryByText('Done Agent 1')).toBeNull();

    fireEvent.click(screen.getByRole('button', { name: 'Hiện thêm 2 đã xong' }));
    expect(screen.getByText('Done Agent 1')).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: 'Ẩn bớt đã xong' }));
    expect(screen.queryByText('Done Agent 1')).toBeNull();

    fireEvent.click(screen.getByRole('tab', { name: 'Đang chạy (1)' }));
    expect(screen.getByText('Running Reviewer')).toBeTruthy();
    expect(screen.queryByText('Done Agent 7')).toBeNull();

    // Disconnecting downgrades active running agent to unknown.
    rerender(
      <SessionInspector
        t={vi}
        client={null}
        connected={false}
        activeThreadId="thr-1"
        activeAgent="antigravity"
        activeWorkspace="/repo/modex"
        activeModel="model-x"
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        subagents={subagents}
        usage={null}
        goal={null}
        onGoalChanged={() => {}}
        onToast={() => {}}
      />,
    );
    expect(screen.getByText('Không có agent nào đang chạy')).toBeTruthy();
  });

  it('renders vertical timeline rail without dangling fold stubs and handles Copy failure cleanly', async () => {
    const tools: ToolEvent[] = [
      {
        id: 'thought-1',
        kind: 'thought',
        title: 'Inspect network',
        detail: 'Checking private sandbox subnet 192.168.0.2/30',
        status: 'completed',
        durationMs: 4000,
      },
      ...Array.from({ length: 6 }, (_, i) => ({
        id: `ag-${i}`,
        kind: 'agent' as const,
        title: `completed: Worker ${i}`,
        status: 'completed' as const,
      })),
    ];
    const origClipboard = navigator.clipboard;
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: () => Promise.reject(new Error('denied')) },
    });
    try {
      const { container } = render(<ActivitySteps t={t} tools={tools} detail="tech" />);
      fireEvent.click(screen.getByRole('button', { expanded: false }));
      expect(container.querySelectorAll('.mx-step-rail').length).toBe(6);
      expect(container.querySelectorAll('.mx-step-thought-dot').length).toBe(1);
      // Fold row breaks the rail cleanly: thought (index 0) hides its bottom segment.
      const rails = container.querySelectorAll('.mx-step-rail');
      expect(rails[0].querySelector('.mx-step-rail-seg.bottom')?.classList.contains('hidden')).toBe(true);
      expect(rails[1].querySelector('.mx-step-rail-seg.top')?.classList.contains('hidden')).toBe(true);

      fireEvent.click(screen.getByRole('button', { name: /Inspect network/ }));
      expect(screen.getByText('Checking private sandbox subnet 192.168.0.2/30')).toBeTruthy();
      fireEvent.click(screen.getByRole('button', { name: 'Copy' }));
      expect(await screen.findByRole('button', { name: t.copyFailed })).toBeTruthy();
    } finally {
      Object.defineProperty(navigator, 'clipboard', { configurable: true, value: origClipboard });
    }
  });
});
