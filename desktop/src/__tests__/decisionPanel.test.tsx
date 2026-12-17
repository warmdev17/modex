import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { DecisionPanel } from '../components/DecisionPanel';
import { stringsFor } from '../i18n/strings';
import type { ModexWSClient } from '../lib/wsClient';

describe('DecisionPanel runtime contract compliance', () => {
  const t = stringsFor('en');

  it('hides Cancel on Codex questions without otherId and sends array answer under q.id', async () => {
    const call = vi.fn().mockResolvedValue({ ok: true });
    const mockClient = { call } as unknown as ModexWSClient;
    const onResolved = vi.fn();

    render(
      <DecisionPanel
        t={t}
        client={mockClient}
        activeThreadId="cx-1"
        activeWorkspace="/repo"
        decisions={[
          {
            id: 'd1',
            method: 'item/tool/requestUserInput',
            threadId: 'cx-1',
            reason: '',
            command: '',
            choices: [],
            questions: [
              {
                id: 'q1',
                question: 'Pick scope',
                allowOther: false,
                options: [{ label: 'Backend' }, { label: 'Frontend' }],
              },
            ],
          },
        ]}
        pendingPlan={null}
        onDecisionResolved={onResolved}
        onPlanResolved={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(screen.queryByText(t.cancel)).toBeNull();
    expect(screen.queryByPlaceholderText(/Custom note/i)).toBeNull();

    fireEvent.click(screen.getByText('Backend'));
    fireEvent.click(screen.getByText(t.submitAnswer));

    await waitFor(() => {
      expect(call).toHaveBeenCalledWith('decision/respond', {
        decision_id: 'd1',
        result: { answers: { q1: { answers: ['Backend'] } } },
      });
    });
  });

  it('enforces mutually exclusive option vs otherId input for Antigravity questions and shows Cancel', async () => {
    const call = vi.fn().mockResolvedValue({ ok: true });
    const mockClient = { call } as unknown as ModexWSClient;

    render(
      <DecisionPanel
        t={t}
        client={mockClient}
        activeThreadId="agy:1"
        activeWorkspace="/repo"
        decisions={[
          {
            id: 'd2',
            method: 'item/tool/requestUserInput',
            threadId: 'agy:1',
            reason: '',
            command: '',
            choices: ['cancel'],
            questions: [
              {
                id: 'q1',
                otherId: 'q1_other',
                allowOther: true,
                question: 'Target environment',
                options: [{ label: 'Staging', value: 'staging' }],
              },
            ],
          },
        ]}
        pendingPlan={null}
        onDecisionResolved={vi.fn()}
        onPlanResolved={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(screen.getByText(t.cancel)).toBeTruthy();
    fireEvent.click(screen.getByText('Staging'));
    const input = screen.getByPlaceholderText(/Custom note/i) as HTMLInputElement;
    fireEvent.change(input, { target: { value: 'custom-env' } });
    fireEvent.click(screen.getByText(t.submitAnswer));

    await waitFor(() => {
      expect(call).toHaveBeenCalledWith('decision/respond', {
        decision_id: 'd2',
        result: { answers: { q1_other: { answers: ['custom-env'] } } },
      });
    });
  });

  it('hides Approve once for OpenCode fileChange approvals without accept choice', () => {
    render(
      <DecisionPanel
        t={t}
        client={null}
        activeThreadId="oc:1"
        activeWorkspace="/repo"
        decisions={[
          {
            id: 'd3',
            method: 'item/fileChange/requestApproval',
            threadId: 'oc:1',
            reason: 'Edit config',
            command: '',
            choices: ['decline', 'cancel'],
            questions: [],
          },
        ]}
        pendingPlan={null}
        onDecisionResolved={vi.fn()}
        onPlanResolved={vi.fn()}
        onToast={vi.fn()}
      />,
    );

    expect(screen.queryByText(t.approveOnce)).toBeNull();
    expect(screen.getByText(t.deny)).toBeTruthy();
    expect(screen.getByText(t.cancel)).toBeTruthy();
  });
});
