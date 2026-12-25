import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { DecisionPanel } from '../components/DecisionPanel';
import { InspectorPane } from '../components/InspectorPane';
import { NewOrchestratorModal } from '../components/NewOrchestratorModal';
import { OrchestratorView } from '../components/OrchestratorView';
import { PreviewStudioPane } from '../components/PreviewStudioPane';
import { Sidebar } from '../components/Sidebar';
import { stringsFor } from '../i18n/strings';
import { dispatchHubEvent, type HubEventDeps } from '../state/hubEventReducer';
import type { DecisionItem, OrchestratorRun, PendingPlanItem, SessionItem } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

function sampleRun(overrides: Partial<OrchestratorRun> = {}): OrchestratorRun {
  return {
    id: 'run-1',
    title: 'Pipeline Audit',
    goal: 'Audit first-class orchestrator flows',
    status: 'running',
    workspace: '/repo/modex',
    currentStepId: 'step-impl',
    reviewRound: 1,
    maxReviewRounds: 3,
    worktreeBranch: 'orch/audit',
    worktreePath: '/repo/modex/.worktrees/orch-audit',
    sourceThreadId: 'cx-source',
    sourceAgent: 'codex',
    entryMode: 'handoff',
    tokenUsage: { inputTokens: 1200, outputTokens: 800, totalTokens: 2000, estimated: true },
    softTokenBudget: 50000,
    createdAt: Date.now() - 12_000,
    updatedAt: Date.now() - 2_000,
    steps: [
      {
        id: 'step-plan',
        role: 'planner',
        round: 1,
        agent: 'claude',
        agentLabel: 'Claude',
        model: 'sonnet',
        status: 'completed',
        threadId: 'cl-step-plan',
        output: 'Plan completed cleanly.',
      },
      {
        id: 'step-impl',
        role: 'implementer',
        round: 1,
        agent: 'opencode',
        agentLabel: 'OpenCode',
        model: 'gpt-5',
        effort: 'high',
        status: 'running',
        threadId: 'oc-step-impl',
        output: 'Writing full-pane Orchestrator view.',
        usage: { totalTokens: 1400 },
        startedAt: Date.now() - 5_000,
      },
    ],
    ...overrides,
  };
}

describe('First-class Orchestrator UI components', () => {
  const t = stringsFor('en');

  it('Sidebar renders ORCHESTRATOR section with New run, 5-run cap, Show all, and active highlight', () => {
    const runs: OrchestratorRun[] = Array.from({ length: 6 }, (_, i) =>
      sampleRun({
        id: `run-${i + 1}`,
        title: `Run ${i + 1}`,
        status: i === 0 ? 'running' : 'completed',
        updatedAt: 1000 - i,
      }),
    );
    const sessions: SessionItem[] = [
      { id: 'cx-normal', agent: 'codex', title: 'Regular chat', workspace: '/repo/modex', projectId: 'p1', updatedAt: 500, archived: false },
    ];
    const onSelectRun = vi.fn();
    const onNewRun = vi.fn();

    render(
      <Sidebar
        t={t}
        client={null}
        projects={[{ id: 'p1', name: 'modex', root: '/repo/modex', roots: ['/repo/modex'] }]}
        sessions={sessions}
        orchestratorRuns={runs}
        orchestratorSupported
        activeThreadId=""
        activeOrchRunId="run-1"
        showArchived={false}
        expandedProjects={['p1']}
        hostname="devbox"
        versionStr="0.1.0-test"
        onSetShowArchived={() => undefined}
        onToggleProject={() => undefined}
        onNewChat={() => undefined}
        onNewProject={() => undefined}
        onSelectSession={() => undefined}
        onSelectOrchestratorRun={onSelectRun}
        onNewOrchestratorRun={onNewRun}
        onRefresh={() => undefined}
        onToast={() => undefined}
      />,
    );

    expect(screen.getByText(t.orchestratorSection)).toBeTruthy();
    expect(screen.getByText('Run 1')).toBeTruthy();
    expect(screen.queryByText('Run 6')).toBeNull();
    expect(screen.getByText(`${t.showAllRuns} (6)`)).toBeTruthy();

    fireEvent.click(screen.getByRole('button', { name: t.newOrchRun }));
    expect(onNewRun).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByText(`${t.showAllRuns} (6)`));
    expect(screen.getByText('Run 6')).toBeTruthy();

    fireEvent.click(screen.getByText('Run 2'));
    expect(onSelectRun).toHaveBeenCalledWith('run-2');

    const activeRow = screen.getByText('Run 1').closest('.mx-orch-row');
    expect(activeRow?.className).toContain('active');
  });

  it('OrchestratorView renders loading skeleton, error banner, active stop confirm, and gate actions', async () => {
    const onApproveGate = vi.fn();
    const onCancelRun = vi.fn();
    const onOpenStepThread = vi.fn();

    const { rerender } = render(
      <OrchestratorView
        t={t}
        client={null}
        run={null}
        loading
        actionBusy={false}
        connected
        decisions={[]}
        onRefresh={() => undefined}
        onOpenRoles={() => undefined}
        onOpenStepThread={onOpenStepThread}
        onApproveGate={onApproveGate}
        onCancelRun={onCancelRun}
        onRetryRun={() => undefined}
        onSendFollowUp={async () => true}
        onCleanupWorktree={() => undefined}
        onDecisionResolved={() => undefined}
        onToast={() => undefined}
      />,
    );

    expect(screen.getByLabelText('Loading orchestrator run').getAttribute('aria-busy')).toBe('true');

    const gateRun = sampleRun({
      status: 'awaiting_plan_approval',
      error: 'Reviewer warning detected',
      planText: '## Plan\n- Wire sidebar\n- Add tests',
      pendingGate: {
        gate: 'plan_approval',
        stepId: 'step-plan',
        title: 'Approve Execution Plan',
        summary: 'Ready to execute',
      },
    });

    rerender(
      <OrchestratorView
        t={t}
        client={null}
        run={gateRun}
        loading={false}
        actionBusy={false}
        connected
        decisions={[]}
        onRefresh={() => undefined}
        onOpenRoles={() => undefined}
        onOpenStepThread={onOpenStepThread}
        onApproveGate={onApproveGate}
        onCancelRun={onCancelRun}
        onRetryRun={() => undefined}
        onSendFollowUp={async () => true}
        onCleanupWorktree={() => undefined}
        onDecisionResolved={() => undefined}
        onToast={() => undefined}
      />,
    );

    expect(screen.getByText('Reviewer warning detected')).toBeTruthy();
    expect(screen.getByText('Approve Execution Plan')).toBeTruthy();

    fireEvent.change(screen.getByPlaceholderText(t.orchRevisionPlaceholder), {
      target: { value: 'Add negative test cases' },
    });
    fireEvent.click(screen.getByRole('button', { name: t.orchRequestRevision }));
    expect(onApproveGate).toHaveBeenCalledWith('revise', 'Add negative test cases');

    fireEvent.click(screen.getByRole('button', { name: t.orchApproveContinue }));
    expect(onApproveGate).toHaveBeenCalledWith('approve', 'Add negative test cases');

    // Reject opens confirmation dialog before dispatching reject.
    fireEvent.click(screen.getByRole('button', { name: t.orchStopRun }));
    expect(screen.getByText(t.orchStopConfirmTitle)).toBeTruthy();
    const confirmBtns = screen.getAllByRole('button', { name: t.orchStopRun });
    fireEvent.click(confirmBtns[confirmBtns.length - 1]);
    expect(onApproveGate).toHaveBeenCalledWith('reject', 'Add negative test cases');

    // Current running step starts expanded and Inspect conversation opens child thread.
    fireEvent.click(screen.getByRole('button', { name: t.orchInspectStep }));
    expect(onOpenStepThread).toHaveBeenCalledWith('oc-step-impl', 'opencode', '/repo/modex/.worktrees/orch-audit');

    // Active non-gate run shows Stop footer and confirms cancellation.
    rerender(
      <OrchestratorView
        t={t}
        client={null}
        run={sampleRun({ status: 'running', pendingGate: undefined })}
        loading={false}
        actionBusy={false}
        connected
        decisions={[]}
        onRefresh={() => undefined}
        onOpenRoles={() => undefined}
        onOpenStepThread={onOpenStepThread}
        onApproveGate={onApproveGate}
        onCancelRun={onCancelRun}
        onRetryRun={() => undefined}
        onSendFollowUp={async () => true}
        onCleanupWorktree={() => undefined}
        onDecisionResolved={() => undefined}
        onToast={() => undefined}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: t.stop }));
    const stopConfirmBtns = screen.getAllByRole('button', { name: t.orchStopRun });
    fireEvent.click(stopConfirmBtns[stopConfirmBtns.length - 1]);
    expect(onCancelRun).toHaveBeenCalledTimes(1);
  });

  it('OrchestratorView renders Delivery Summary, Direct/Re-plan follow-up draft behavior, Retry, Cleanup, and inline step Decisions', async () => {
    const call = vi.fn().mockResolvedValue({ ok: true });
    const mockClient = { call } as unknown as ModexWSClient;
    const onSendFollowUp = vi.fn().mockResolvedValueOnce(false).mockResolvedValueOnce(true);
    const onRetryRun = vi.fn();
    const onCleanupWorktree = vi.fn();
    const onResolved = vi.fn();

    const termRun = sampleRun({
      id: 'run-term',
      status: 'completed',
      finalSummary: 'All tasks implemented and verified.',
      currentStepId: '',
      steps: [
        {
          id: 'step-impl',
          role: 'implementer',
          round: 1,
          agent: 'opencode',
          status: 'completed',
          threadId: 'oc-step-impl',
          output: 'Done',
        },
        { id: 'u1', role: 'user', agent: 'user', status: 'completed', output: 'Run linter too' },
      ],
    });
    const dec: DecisionItem = {
      id: 'dec-step-1',
      method: 'item/commandExecution/requestApproval',
      threadId: 'oc-step-impl',
      command: 'pnpm test',
      reason: 'Run tests in isolated worktree',
      choices: ['accept', 'decline'],
      questions: [],
    };

    const { rerender } = render(
      <OrchestratorView
        t={t}
        client={mockClient}
        run={termRun}
        loading={false}
        actionBusy={false}
        connected
        decisions={[dec]}
        onRefresh={() => undefined}
        onOpenRoles={() => undefined}
        onOpenStepThread={() => undefined}
        onApproveGate={() => undefined}
        onCancelRun={() => undefined}
        onRetryRun={onRetryRun}
        onSendFollowUp={onSendFollowUp}
        onCleanupWorktree={onCleanupWorktree}
        onDecisionResolved={onResolved}
        onToast={() => undefined}
      />,
    );

    expect(screen.getByText('All tasks implemented and verified.')).toBeTruthy();
    expect(screen.getByText('Run linter too')).toBeTruthy();
    expect(screen.getByText(/pnpm test/)).toBeTruthy();

    // Collapse Delivery Summary.
    fireEvent.click(screen.getByRole('button', { name: new RegExp(t.orchDeliverySummary) }));
    expect(screen.queryByText('All tasks implemented and verified.')).toBeNull();

    // Follow-up failure preserves draft; Re-plan success clears draft.
    const input = screen.getByPlaceholderText(t.orchFollowUpPlaceholder) as HTMLTextAreaElement;
    fireEvent.change(input, { target: { value: 'Check edge case' } });
    fireEvent.click(screen.getByRole('button', { name: t.orchReplanMode }));
    fireEvent.click(screen.getByRole('button', { name: t.orchSendFollowUp }));

    await waitFor(() => expect(onSendFollowUp).toHaveBeenCalledWith('Check edge case', true));
    expect(input.value).toBe('Check edge case');

    fireEvent.click(screen.getByRole('button', { name: t.orchSendFollowUp }));
    await waitFor(() => expect(input.value).toBe(''));

    // Cleanup worktree confirmation.
    fireEvent.click(screen.getByRole('button', { name: t.orchCleanupWorktree }));
    const cleanupConfirmBtns = screen.getAllByRole('button', { name: t.orchCleanupWorktree });
    fireEvent.click(cleanupConfirmBtns[cleanupConfirmBtns.length - 1]);
    expect(onCleanupWorktree).toHaveBeenCalledTimes(1);

    // Failed run exposes Retry and Delete run buttons.
    const onDeleteRun = vi.fn().mockResolvedValue(true);
    rerender(
      <OrchestratorView
        t={t}
        client={mockClient}
        run={{ ...termRun, status: 'failed' }}
        loading={false}
        actionBusy={false}
        connected
        decisions={[]}
        onRefresh={() => undefined}
        onOpenRoles={() => undefined}
        onOpenStepThread={() => undefined}
        onApproveGate={() => undefined}
        onCancelRun={() => undefined}
        onRetryRun={onRetryRun}
        onSendFollowUp={onSendFollowUp}
        onCleanupWorktree={onCleanupWorktree}
        onDeleteRun={onDeleteRun}
        onDecisionResolved={onResolved}
        onToast={() => undefined}
      />,
    );
    fireEvent.click(screen.getByRole('button', { name: t.orchRetryRun }));
    expect(onRetryRun).toHaveBeenCalledTimes(1);

    fireEvent.click(screen.getByRole('button', { name: t.orchDeleteRun }));
    const deleteConfirmBtns = screen.getAllByRole('button', { name: t.orchDeleteRun });
    fireEvent.click(deleteConfirmBtns[deleteConfirmBtns.length - 1]);
    expect(onDeleteRun).toHaveBeenCalledTimes(1);
  });

  it('NewOrchestratorModal submits skip flags and DecisionPanel shows Run with Orchestrator conditionally', async () => {
    const onStart = vi.fn().mockResolvedValue({ id: 'run-new' });
    const onClose = vi.fn();

    render(
      <NewOrchestratorModal
        t={t}
        open
        projects={[{ id: 'p1', name: 'modex', root: '/repo/modex', roots: ['/repo/modex'] }]}
        defaultWorkspace="/repo/modex"
        onClose={onClose}
        onStart={onStart}
      />,
    );

    fireEvent.change(screen.getByPlaceholderText('Multi-agent pipeline goal…'), {
      target: { value: 'Upgrade CI pipeline' },
    });
    fireEvent.click(screen.getByLabelText(t.orchSkipPlanner));
    fireEvent.click(screen.getByLabelText(t.orchSkipDeployer));
    fireEvent.click(screen.getByRole('button', { name: t.startOrchRun }));

    await waitFor(() =>
      expect(onStart).toHaveBeenCalledWith({
        goal: 'Upgrade CI pipeline',
        workspace: '/repo/modex',
        projectId: 'p1',
        skipPlanner: true,
        skipDeployer: true,
      }),
    );
    expect(onClose).toHaveBeenCalledTimes(1);

    const pendingPlan: PendingPlanItem = { threadId: 'cx-1', planKey: 'plan-1', text: 'Proposed plan body' };
    const onRunWithOrch = vi.fn();

    const { rerender } = render(
      <DecisionPanel
        t={t}
        client={null}
        activeThreadId="cx-1"
        activeWorkspace="/repo/modex"
        decisions={[]}
        pendingPlan={pendingPlan}
        orchestratorSupported={false}
        onRunPlanWithOrchestrator={onRunWithOrch}
        onDecisionResolved={() => undefined}
        onPlanResolved={() => undefined}
        onToast={() => undefined}
      />,
    );
    expect(screen.queryByRole('button', { name: t.orchRunWithOrchestrator })).toBeNull();

    rerender(
      <DecisionPanel
        t={t}
        client={null}
        activeThreadId="cx-1"
        activeWorkspace="/repo/modex"
        decisions={[]}
        pendingPlan={pendingPlan}
        orchestratorSupported
        onRunPlanWithOrchestrator={onRunWithOrch}
        onDecisionResolved={() => undefined}
        onPlanResolved={() => undefined}
        onToast={() => undefined}
      />,
    );

    fireEvent.click(screen.getByRole('button', { name: t.orchRunWithOrchestrator }));
    expect(onRunWithOrch).toHaveBeenCalledWith('Proposed plan body');
  });

  it('InspectorPane and PreviewStudioPane pass orch:runId + worktree action workspace while isolating Session and Orch repoWorkspace', async () => {
    const call = vi.fn().mockResolvedValue({ data: [], targets: [], clean: true, branch: 'orch/audit' });
    const mockClient = { call, onEvent: vi.fn(() => () => undefined) } as unknown as ModexWSClient;

    const { rerender } = render(
      <InspectorPane
        t={t}
        tab="session"
        onChangeTab={() => undefined}
        onClose={() => undefined}
        client={mockClient}
        activeThreadId="orch:run-1"
        activeAgent="codex"
        activeWorkspace="/repo/modex/.worktrees/w1"
        repoWorkspace="/repo/modex"
        homeWorkspace="/repo/modex"
        activeModel=""
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        usage={null}
        goal={null}
        activeOrchRunId="run-1"
        onGoalChanged={() => undefined}
        onToast={() => undefined}
      />,
    );

    // Session tab ignores synthetic "orch:" thread ID instead of showing bogus session metadata.
    expect(screen.queryByText('orch:run-1')).toBeNull();
    expect(screen.getByText(/Select or start a session/i)).toBeTruthy();

    rerender(
      <InspectorPane
        t={t}
        tab="git"
        onChangeTab={() => undefined}
        onClose={() => undefined}
        client={mockClient}
        activeThreadId="orch:run-1"
        activeAgent="codex"
        activeWorkspace="/repo/modex/.worktrees/w1"
        repoWorkspace="/repo/modex"
        homeWorkspace="/repo/modex"
        activeModel=""
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        usage={null}
        goal={null}
        activeOrchRunId="run-1"
        onGoalChanged={() => undefined}
        onToast={() => undefined}
      />,
    );
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('git/status', {
        workspace: '/repo/modex/.worktrees/w1',
        thread_id: 'orch:run-1',
      }),
    );

    rerender(
      <InspectorPane
        t={t}
        tab="checkpoints"
        onChangeTab={() => undefined}
        onClose={() => undefined}
        client={mockClient}
        activeThreadId="orch:run-1"
        activeAgent="codex"
        activeWorkspace="/repo/modex/.worktrees/w1"
        repoWorkspace="/repo/modex"
        homeWorkspace="/repo/modex"
        activeModel=""
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        usage={null}
        goal={null}
        activeOrchRunId="run-1"
        onGoalChanged={() => undefined}
        onToast={() => undefined}
      />,
    );
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('checkpoints/list', {
        workspace: '/repo/modex/.worktrees/w1',
        thread_id: 'orch:run-1',
        limit: 30,
      }),
    );

    call.mockClear();
    rerender(
      <InspectorPane
        t={t}
        tab="orch"
        onChangeTab={() => undefined}
        onClose={() => undefined}
        client={mockClient}
        activeThreadId="orch:run-1"
        activeAgent="codex"
        activeWorkspace="/repo/modex/.worktrees/w1"
        repoWorkspace="/repo/modex"
        homeWorkspace="/repo/modex"
        activeModel=""
        activeEffort=""
        activeMode="default"
        permissionState={null}
        agents={[]}
        usage={null}
        goal={null}
        activeOrchRunId="run-1"
        onGoalChanged={() => undefined}
        onToast={() => undefined}
      />,
    );
    await waitFor(() => expect(call).toHaveBeenCalledWith('orchestrator/run/list', { workspace: '/repo/modex' }));

    call.mockClear();
    render(
      <PreviewStudioPane
        t={t}
        open
        client={mockClient}
        connected
        activeThreadId="orch:run-1"
        workspace="/repo/modex/.worktrees/w1"
        codeUpdatedNonce={0}
        maximized={false}
        onToggleMaximize={() => undefined}
        onClosePane={() => undefined}
        onSendAnnotation={async () => true}
        onSendQuickPrompt={async () => true}
        onToast={() => undefined}
      />,
    );
    await waitFor(() =>
      expect(call).toHaveBeenCalledWith('preview/list', {
        thread_id: 'orch:run-1',
        workspace: '/repo/modex/.worktrees/w1',
      }),
    );
  });

  it('NewOrchestratorModal preserves typed goal across background project refreshes while open', () => {
    const projects = [{ id: 'p1', name: 'modex', root: '/repo/modex', roots: ['/repo/modex'] }];
    const { rerender } = render(
      <NewOrchestratorModal
        t={t}
        open
        projects={projects}
        defaultWorkspace="/repo/modex"
        onClose={() => undefined}
        onStart={async () => null}
      />,
    );

    const textarea = screen.getByPlaceholderText('Multi-agent pipeline goal…') as HTMLTextAreaElement;
    fireEvent.change(textarea, { target: { value: 'Drafted pipeline goal' } });
    expect(textarea.value).toBe('Drafted pipeline goal');

    // Background update to projects/defaultWorkspace while open must NOT wipe the typed goal.
    rerender(
      <NewOrchestratorModal
        t={t}
        open
        projects={[...projects, { id: 'p2', name: 'extra', root: '/repo/extra', roots: ['/repo/extra'] }]}
        defaultWorkspace="/repo/extra"
        onClose={() => undefined}
        onStart={async () => null}
      />,
    );
    expect((screen.getByPlaceholderText('Multi-agent pipeline goal…') as HTMLTextAreaElement).value).toBe(
      'Drafted pipeline goal',
    );

    // Closing and reopening cleanly resets the draft.
    rerender(
      <NewOrchestratorModal
        t={t}
        open={false}
        projects={projects}
        defaultWorkspace="/repo/modex"
        onClose={() => undefined}
        onStart={async () => null}
      />,
    );
    rerender(
      <NewOrchestratorModal
        t={t}
        open
        projects={projects}
        defaultWorkspace="/repo/modex"
        onClose={() => undefined}
        onStart={async () => null}
      />,
    );
    expect((screen.getByPlaceholderText('Multi-agent pipeline goal…') as HTMLTextAreaElement).value).toBe('');
  });

  it('Sidebar shows confirmed delete action only for terminal Orchestrator runs', async () => {
    const onDeleteOrch = vi.fn().mockResolvedValue(true);
    const activeRun = sampleRun({ id: 'run-active', title: 'Running Pipe', status: 'running' });
    const termRun = sampleRun({ id: 'run-done', title: 'Finished Pipe', status: 'failed' });

    render(
      <Sidebar
        t={t}
        client={null}
        projects={[]}
        sessions={[]}
        orchestratorRuns={[activeRun, termRun]}
        orchestratorSupported
        activeThreadId=""
        activeOrchRunId="run-done"
        showArchived={false}
        expandedProjects={[]}
        hostname="host"
        versionStr="0.1.0"
        onSetShowArchived={() => undefined}
        onToggleProject={() => undefined}
        onNewChat={() => undefined}
        onNewProject={() => undefined}
        onSelectSession={() => undefined}
        onDeleteOrchestratorRun={onDeleteOrch}
        onRefresh={() => undefined}
        onToast={() => undefined}
      />,
    );

    expect(screen.queryByRole('button', { name: `${t.orchDeleteRun}: Running Pipe` })).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: `${t.orchDeleteRun}: Finished Pipe` }));
    const confirmBtns = screen.getAllByRole('button', { name: t.orchDeleteRun });
    fireEvent.click(confirmBtns[confirmBtns.length - 1]);
    await waitFor(() => expect(onDeleteOrch).toHaveBeenCalledWith('run-done'));
  });

  it('dispatchHubEvent removes deleted run and clears activeOrchRunId on orchestrator/run/deleted', () => {
    let runs = [sampleRun({ id: 'run-1', status: 'failed' }), sampleRun({ id: 'run-2', status: 'completed' })];
    let activeId = 'run-1';
    let loading = true;
    const activeOrchRunRef = { current: 'run-1' };

    const deps = {
      activeOrchRunRef,
      setOrchestratorRuns: (updater: React.SetStateAction<OrchestratorRun[]>) => {
        runs = typeof updater === 'function' ? updater(runs) : updater;
      },
      setActiveOrchRunId: (updater: React.SetStateAction<string>) => {
        activeId = typeof updater === 'function' ? updater(activeId) : updater;
      },
      setLoadingOrchRun: (updater: React.SetStateAction<boolean>) => {
        loading = typeof updater === 'function' ? updater(loading) : updater;
      },
    } as unknown as HubEventDeps;

    dispatchHubEvent(
      { seq: 1, event: 'orchestrator/run/deleted', params: { run_id: 'run-1', workspace: '/repo/modex' } },
      {} as ModexWSClient,
      deps,
    );

    expect(runs.map((r) => r.id)).toEqual(['run-2']);
    expect(activeOrchRunRef.current).toBe('');
    expect(activeId).toBe('');
    expect(loading).toBe(false);
  });

  it('OrchestratorView renders Reference button when previewSupported and calls onOpenReference', () => {
    const onOpenReference = vi.fn();
    const run: OrchestratorRun = {
      id: 'orch-ref-btn',
      workspace: '/repo/modex',
      title: 'Ref test run',
      goal: 'Test reference button',
      status: 'completed',
      steps: [],
    };
    render(
      <OrchestratorView
        t={t}
        client={null}
        run={run}
        loading={false}
        actionBusy={false}
        connected={true}
        decisions={[]}
        previewSupported={true}
        onRefresh={() => undefined}
        onOpenRoles={() => undefined}
        onOpenPreview={() => undefined}
        onOpenReference={onOpenReference}
        onOpenStepThread={() => undefined}
        onApproveGate={() => undefined}
        onCancelRun={() => undefined}
        onRetryRun={() => undefined}
        onSendFollowUp={async () => true}
        onCleanupWorktree={() => undefined}
        onDecisionResolved={() => undefined}
        onToast={() => undefined}
      />,
    );
    const refBtn = screen.getByRole('button', { name: t.previewModeReference });
    fireEvent.click(refBtn);
    expect(onOpenReference).toHaveBeenCalledTimes(1);
  });
});
