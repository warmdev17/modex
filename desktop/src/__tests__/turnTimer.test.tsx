import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen } from '@testing-library/react';
import { ActivitySteps, LiveTurnActivity } from '../components/ActivitySteps';
import { stringsFor } from '../i18n/strings';
import {
  formatWorkDuration,
  resolveActiveTurnStartedAt,
  resolveTurnStartedAtFromEvent,
} from '../lib/parsers';
import type { ToolEvent } from '../lib/types';

describe('Active Turn Timer Parity with Android', () => {
  const t = stringsFor('en');

  it('formats seconds and minute-second intervals cleanly matching Android', () => {
    expect(formatWorkDuration(0)).toBe('0s');
    expect(formatWorkDuration(42_900)).toBe('42s');
    expect(formatWorkDuration(60_000)).toBe('1m 0s');
    expect(formatWorkDuration(125_000)).toBe('2m 5s');
    expect(formatWorkDuration(7_676_000)).toBe('127m 56s');
  });

  it('resolves authoritative active turn start timestamp from threads/read', () => {
    const now = 1_700_000_000_000;
    expect(resolveActiveTurnStartedAt({}, now)).toBe(0);
    expect(
      resolveActiveTurnStartedAt({ active_turn_id: 'turn-1', active_turn_elapsed_ms: 7_676_000 }, now),
    ).toBe(now - 7_676_000);
    expect(
      resolveActiveTurnStartedAt(
        {
          active_turn: true,
          messages: [
            { role: 'user', status: 'inProgress', elapsed_ms: 95_000 },
            { role: 'assistant', status: 'inProgress', elapsed_ms: 10_000 },
          ],
        },
        now,
      ),
    ).toBe(now - 95_000);
    expect(
      resolveActiveTurnStartedAt(
        {
          active_turn_id: 'turn-2',
          messages: [{ role: 'user', turn_id: 'turn-2', started_at_ms: 1_699_999_800 }],
        },
        now,
      ),
    ).toBe(1_699_999_800 * 1000);
    expect(resolveActiveTurnStartedAt({ active_turn_id: 'turn-3' }, now)).toBe(now);
  });

  it('extracts optional turn start timestamp from turn/started event payload', () => {
    const now = 1_700_000_000_000;
    expect(resolveTurnStartedAtFromEvent({ elapsed_ms: 15_000 }, now)).toBe(now - 15_000);
    expect(resolveTurnStartedAtFromEvent({ turn: { startedAt: 1_699_999_900 } }, now)).toBe(1_699_999_900 * 1000);
    expect(resolveTurnStartedAtFromEvent({ turn: { id: 't1' } }, now)).toBe(0);
  });

  it('renders LiveTurnActivity elapsed timer in Xm Ys format from turnStartedAt instead of raw seconds', () => {
    const now = 1_700_000_000_000;
    const dateSpy = vi.spyOn(Date, 'now').mockReturnValue(now);
    try {
      render(
        <LiveTurnActivity
          t={t}
          tools={[]}
          turnStartedAt={now - 125_000}
          stoppingTurn={false}
          turnKey="turn-1"
        />,
      );
      expect(screen.getByText('Working…')).toBeTruthy();
      expect(screen.getByText('2m 5s')).toBeTruthy();
    } finally {
      dateSpy.mockRestore();
    }
  });

  it('formats long tool step durations >= 60s as Xm Ys in ActivitySteps', () => {
    const tools: ToolEvent[] = [{ id: 'c1', kind: 'command', title: 'go test', status: 'completed', durationMs: 125_000 }];
    render(<ActivitySteps t={t} tools={tools} detail="tech" streaming={false} />);
    fireEvent.click(screen.getByRole('button'));
    expect(screen.getByText(/2m 5s/)).toBeTruthy();
  });
});
