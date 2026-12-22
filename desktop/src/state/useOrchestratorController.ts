import type React from 'react';
import { useCallback, useRef, useState } from 'react';
import { parseOrchestratorRun, parseOrchestratorRuns, upsertOrchestratorRun } from '../lib/parsers';
import type { InputPart, OrchestratorRun, PendingPlanItem, TakeoverPrompt } from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';

export interface UseOrchestratorControllerDeps {
  clientRef: React.MutableRefObject<ModexWSClient | null>;
  openGenRef: React.MutableRefObject<number>;
  loadingThreadRef: React.MutableRefObject<string>;
  pendingInterruptRef: React.MutableRefObject<boolean>;
  setLoadingThread: React.Dispatch<React.SetStateAction<boolean>>;
  setLoadingUsage: React.Dispatch<React.SetStateAction<boolean>>;
  setActiveThreadId: React.Dispatch<React.SetStateAction<string>>;
  setPendingPlan: React.Dispatch<React.SetStateAction<PendingPlanItem | null>>;
  setTakeoverPrompt: React.Dispatch<React.SetStateAction<TakeoverPrompt | null>>;
  setActiveWorkspace: React.Dispatch<React.SetStateAction<string>>;
  dismissNotificationsForTarget: (threadId?: string, orchRunId?: string, decisionId?: string) => void;
  pushToast: (text: string, isError?: boolean) => void;
}

export function useOrchestratorController({
  clientRef,
  openGenRef,
  loadingThreadRef,
  pendingInterruptRef,
  setLoadingThread,
  setLoadingUsage,
  setActiveThreadId,
  setPendingPlan,
  setTakeoverPrompt,
  setActiveWorkspace,
  dismissNotificationsForTarget,
  pushToast,
}: UseOrchestratorControllerDeps) {
  const [orchestratorRuns, setOrchestratorRuns] = useState<OrchestratorRun[]>([]);
  const [activeOrchRunId, setActiveOrchRunId] = useState<string>('');
  const [loadingOrchRun, setLoadingOrchRun] = useState<boolean>(false);
  const [orchActionBusy, setOrchActionBusy] = useState<boolean>(false);

  const orchOpenGenRef = useRef(1);
  const orchActionGenRef = useRef(1);
  const activeOrchRunRef = useRef('');
  const orchestratorRunsRef = useRef<OrchestratorRun[]>([]);
  activeOrchRunRef.current = activeOrchRunId;
  orchestratorRunsRef.current = orchestratorRuns;

  const openOrchRunRef = useRef<((runId: string) => Promise<void>) | null>(null);

  const refreshOrchestratorRuns = useCallback(async () => {
    const c = clientRef.current;
    if (!c) return;
    const gen = orchOpenGenRef.current;
    try {
      const res = await c.call('orchestrator/run/list', {});
      if (gen !== orchOpenGenRef.current) return;
      setOrchestratorRuns(parseOrchestratorRuns(res));
    } catch (err) {
      if (gen === orchOpenGenRef.current) {
        pushToast(err instanceof Error ? err.message : 'Failed loading orchestrator runs', true);
      }
    }
  }, [clientRef, pushToast]);

  const openOrchestratorRun = useCallback(
    async (runId: string) => {
      const cleanId = runId.trim();
      const c = clientRef.current;
      if (!cleanId) return;
      openGenRef.current++;
      const gen = ++orchOpenGenRef.current;
      loadingThreadRef.current = '';
      pendingInterruptRef.current = false;
      setLoadingThread(false);
      setLoadingUsage(false);
      setActiveThreadId('');
      setPendingPlan(null);
      setTakeoverPrompt(null);
      setActiveOrchRunId(cleanId);
      dismissNotificationsForTarget(undefined, cleanId);
      const cached = orchestratorRunsRef.current.find((r) => r.id === cleanId);
      if (cached) {
        const ws = cached.worktreePath || cached.workspace;
        if (ws) setActiveWorkspace(ws);
      }
      if (!c) {
        setLoadingOrchRun(false);
        return;
      }
      setLoadingOrchRun(true);
      try {
        const res = await c.call('orchestrator/run/get', { run_id: cleanId });
        if (gen !== orchOpenGenRef.current || activeOrchRunRef.current !== cleanId) return;
        const parsed = parseOrchestratorRun(res);
        if (parsed) {
          setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, parsed));
          const ws = parsed.worktreePath || parsed.workspace;
          if (ws) setActiveWorkspace(ws);
        }
      } catch (err) {
        if (gen === orchOpenGenRef.current && activeOrchRunRef.current === cleanId) {
          pushToast(err instanceof Error ? err.message : 'Failed loading orchestrator run', true);
        }
      } finally {
        if (gen === orchOpenGenRef.current) {
          setLoadingOrchRun(false);
        }
      }
    },
    [
      clientRef,
      dismissNotificationsForTarget,
      loadingThreadRef,
      openGenRef,
      pendingInterruptRef,
      pushToast,
      setActiveThreadId,
      setActiveWorkspace,
      setLoadingThread,
      setLoadingUsage,
      setPendingPlan,
      setTakeoverPrompt,
    ],
  );
  openOrchRunRef.current = openOrchestratorRun;

  const startOrchestratorRun = useCallback(
    async (opts: {
      goal: string;
      workspace: string;
      projectId?: string;
      sourceThreadId?: string;
      planSummary?: string;
      skipPlanner?: boolean;
      skipDeployer?: boolean;
    }): Promise<OrchestratorRun | null> => {
      const c = clientRef.current;
      const cleanGoal = opts.goal.trim();
      const cleanWs = opts.workspace.trim();
      if (!c || !cleanGoal || !cleanWs) return null;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const params: Record<string, unknown> = {
          goal: cleanGoal,
          workspace: cleanWs,
        };
        if (opts.projectId?.trim()) params.project_id = opts.projectId.trim();
        if (opts.sourceThreadId?.trim()) params.source_thread_id = opts.sourceThreadId.trim();
        if (opts.planSummary?.trim()) params.plan_summary = opts.planSummary.trim();
        if (opts.skipPlanner) params.skip_planner = true;
        if (opts.skipDeployer) params.skip_deployer = true;
        const res = await c.call('orchestrator/run/start', params);
        if (gen !== orchActionGenRef.current) return null;
        const started = parseOrchestratorRun(res);
        if (started) {
          setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, started));
          void openOrchestratorRun(started.id);
        }
        return started;
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Failed starting orchestrator run', true);
        }
        return null;
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, openOrchestratorRun, pushToast],
  );

  const approveOrchestratorGate = useCallback(
    async (runId: string, action: 'approve' | 'revise' | 'reject', feedback?: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const params: Record<string, unknown> = { run_id: runId, action };
        if (feedback?.trim()) params.feedback = feedback.trim();
        const res = await c.call('orchestrator/run/approve', params);
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Approval action failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, pushToast],
  );

  const cancelOrchestratorRun = useCallback(
    async (runId: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const res = await c.call('orchestrator/run/cancel', { run_id: runId });
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Cancel run failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, pushToast],
  );

  const retryOrchestratorRun = useCallback(
    async (runId: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const res = await c.call('orchestrator/run/retry', { run_id: runId });
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Retry run failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, pushToast],
  );

  const sendOrchestratorFollowUp = useCallback(
    async (runId: string, message: string, replan: boolean, parts?: InputPart[]): Promise<boolean> => {
      const c = clientRef.current;
      const cleanMsg = message.trim();
      if (!c || !runId || (!cleanMsg && (!parts || parts.length === 0))) return false;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const params: Record<string, unknown> = {
          run_id: runId,
          message: cleanMsg,
          replan,
        };
        if (parts && parts.length > 0) params.parts = parts;
        const res = await c.call('orchestrator/run/followup', params);
        if (gen !== orchActionGenRef.current) return false;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
        return true;
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Follow-up failed', true);
        }
        return false;
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, pushToast],
  );

  const cleanupOrchestratorWorktree = useCallback(
    async (runId: string) => {
      const c = clientRef.current;
      if (!c || !runId) return;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        const res = await c.call('orchestrator/run/cleanup', { run_id: runId });
        if (gen !== orchActionGenRef.current) return;
        const upd = parseOrchestratorRun(res);
        if (upd) setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
        pushToast('Cleaned orchestrator worktree');
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Worktree cleanup failed', true);
        }
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, pushToast],
  );

  const deleteOrchestratorRun = useCallback(
    async (runId: string): Promise<boolean> => {
      const c = clientRef.current;
      if (!c || !runId) return false;
      const gen = ++orchActionGenRef.current;
      setOrchActionBusy(true);
      try {
        await c.call('orchestrator/run/delete', { run_id: runId });
        if (gen !== orchActionGenRef.current) return false;
        setOrchestratorRuns((prev) => prev.filter((r) => r.id !== runId));
        setActiveOrchRunId((cur) => (cur === runId ? '' : cur));
        if (activeOrchRunRef.current === runId) {
          activeOrchRunRef.current = '';
          setLoadingOrchRun(false);
        }
        pushToast('Orchestrator run deleted');
        return true;
      } catch (err) {
        if (gen === orchActionGenRef.current) {
          pushToast(err instanceof Error ? err.message : 'Delete orchestrator run failed', true);
        }
        return false;
      } finally {
        if (gen === orchActionGenRef.current) setOrchActionBusy(false);
      }
    },
    [clientRef, pushToast],
  );

  return {
    orchestratorRuns,
    setOrchestratorRuns,
    orchestratorRunsRef,
    activeOrchRunId,
    setActiveOrchRunId,
    activeOrchRunRef,
    loadingOrchRun,
    setLoadingOrchRun,
    orchActionBusy,
    setOrchActionBusy,
    orchOpenGenRef,
    orchActionGenRef,
    openOrchRunRef,
    refreshOrchestratorRuns,
    openOrchestratorRun,
    startOrchestratorRun,
    approveOrchestratorGate,
    cancelOrchestratorRun,
    retryOrchestratorRun,
    sendOrchestratorFollowUp,
    cleanupOrchestratorWorktree,
    deleteOrchestratorRun,
  };
}
