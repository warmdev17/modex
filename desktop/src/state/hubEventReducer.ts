import type React from 'react';
import { parseBrowserTargetBlock } from '../lib/computerUse';
import { canonicalDedupKey, type InAppNotificationItem, type NotificationDeduplicator } from '../lib/notifications';
import {
  classifyCommandTool,
  isSubagentOrInternalEvent,
  isSummaryAgentActivityId,
  normalizeAgentActivityId,
  normalizeToolStatus,
  parseAttachments,
  parseDecisionEvent,
  parseGoal,
  parseOrchestratorRun,
  parseRateLimits,
  parseSessionOptions,
  parseThreadStatus,
  parseThreadsUpdated,
  resolveAgentActivityStatus,
  resolveTurnStartedAtFromEvent,
  sanitizeSingleLine,
  sanitizeUiText,
  upsertOrchestratorRun,
  upsertSubagentActivity,
} from '../lib/parsers';
import type {
  AttachmentItem,
  ChatMessage,
  DecisionItem,
  OrchestratorRun,
  PendingPlanItem,
  SessionGoal,
  SessionItem,
  SessionPermissionState,
  SessionUsage,
  SubagentItem,
  ToolEvent,
} from '../lib/types';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';
import {
  addThreadId,
  applyThreadsUpdatedToSessionList,
  bumpThreadTurnEpoch,
  removeThreadId,
  removeThreadIds,
} from './storeHelpers';

const LIVE_TURN_ACTIVITY_EVENTS = new Set([
  'turn/started',
  'item/started',
  'item/agentMessage/delta',
  'item/reasoning/summaryTextDelta',
  'item/reasoning/summaryPartAdded',
  'item/commandExecution/outputDelta',
  'item/fileChange/outputDelta',
  'item/fileChange/patchUpdated',
  'item/plan/delta',
]);

function extractNativeMessageId(obj: Record<string, unknown>): string {
  const raw = obj.nativeMessageId ?? obj.native_message_id;
  return typeof raw === 'string' ? raw.trim() : '';
}

export interface HubEventDeps {
  activeThreadRef: React.MutableRefObject<string>;
  loadingThreadRef: React.MutableRefObject<string>;
  activeOrchRunRef: React.MutableRefObject<string>;
  activeHostRef: React.MutableRefObject<string>;
  activeTurnIdRef: React.MutableRefObject<string>;
  activeWorkspaceRef: React.MutableRefObject<string>;
  showArchivedRef: React.MutableRefObject<boolean>;
  pendingInterruptRef: React.MutableRefObject<boolean>;
  messagesRef: React.MutableRefObject<ChatMessage[]>;
  openGenRef: React.MutableRefObject<number>;
  knownDecisionThreadsRef: React.MutableRefObject<Map<string, string>>;
  threadTurnEpochRef?: React.MutableRefObject<Map<string, number>>;
  notifDedupRef: React.MutableRefObject<NotificationDeduplicator>;
  pushToastRef: React.MutableRefObject<(text: string, isError?: boolean) => void>;

  setSessions: React.Dispatch<React.SetStateAction<SessionItem[]>>;
  setRunningThreadIds: React.Dispatch<React.SetStateAction<Set<string>>>;
  setDecisions: React.Dispatch<React.SetStateAction<DecisionItem[]>>;
  setInAppNotifications: React.Dispatch<React.SetStateAction<InAppNotificationItem[]>>;
  setPendingPlan: React.Dispatch<React.SetStateAction<PendingPlanItem | null>>;
  setUsage: React.Dispatch<React.SetStateAction<SessionUsage | null>>;
  setOrchestratorRuns: React.Dispatch<React.SetStateAction<OrchestratorRun[]>>;
  setActiveOrchRunId?: React.Dispatch<React.SetStateAction<string>>;
  setLoadingOrchRun?: React.Dispatch<React.SetStateAction<boolean>>;
  setActiveWorkspace: React.Dispatch<React.SetStateAction<string>>;
  setActiveModel: React.Dispatch<React.SetStateAction<string>>;
  setActiveEffort: React.Dispatch<React.SetStateAction<string>>;
  setActiveMode: React.Dispatch<React.SetStateAction<string>>;
  setPermissionState: React.Dispatch<React.SetStateAction<SessionPermissionState | null>>;
  setGoal: React.Dispatch<React.SetStateAction<SessionGoal | null>>;
  setActiveTurnId: React.Dispatch<React.SetStateAction<string>>;
  setPendingTurn: React.Dispatch<React.SetStateAction<boolean>>;
  setStoppingTurn: React.Dispatch<React.SetStateAction<boolean>>;
  setTurnStartedAt: React.Dispatch<React.SetStateAction<number>>;
  setMessages: React.Dispatch<React.SetStateAction<ChatMessage[]>>;
  setSubagents?: React.Dispatch<React.SetStateAction<SubagentItem[]>>;
  setPreviewCodeUpdatedNonce: React.Dispatch<React.SetStateAction<number>>;
  setPreviewTurnCompletedNonce: React.Dispatch<React.SetStateAction<number>>;

  resetToHome: () => void;
  scheduleSessionsRefresh: (wsClient: ModexWSClient) => void;
  refreshCatalogueAndSessions: (wsClient: ModexWSClient, archivedFlag?: boolean, includeAgents?: boolean) => Promise<void>;
  dismissNotificationsForTarget: (threadId?: string, orchRunId?: string, decisionId?: string) => void;
  evaluateAndEmitHubNotification: (ev: HubEventMsg) => void;
  onMarkUnread?: (threadId: string) => void;
  onTurnSettled?: (threadId: string, status: string) => void;
  onPrunePinnedThreads?: (threadIds: string[]) => void;
  onRemoveExpandedProject?: (projectId: string) => void;
  applyParsedOptions: (parsed: ReturnType<typeof parseSessionOptions>) => void;
  remoteArchivedToast: string;
  remoteDeletedToast: string;
  remoteProjectDeletedToast: string;
}

export function dispatchHubEvent(ev: HubEventMsg, wsClient: ModexWSClient, deps: HubEventDeps): void {
  const {
    activeThreadRef,
    loadingThreadRef,
    activeOrchRunRef,
    activeHostRef,
    activeTurnIdRef,
    activeWorkspaceRef,
    showArchivedRef,
    pendingInterruptRef,
    messagesRef,
    openGenRef,
    knownDecisionThreadsRef,
    threadTurnEpochRef,
    notifDedupRef,
    pushToastRef,
    setSessions,
    setRunningThreadIds,
    setDecisions,
    setInAppNotifications,
    setPendingPlan,
    setUsage,
    setOrchestratorRuns,
    setActiveOrchRunId,
    setLoadingOrchRun,
    setActiveWorkspace,
    setActiveModel,
    setActiveEffort,
    setActiveMode,
    setPermissionState,
    setGoal,
    setActiveTurnId,
    setPendingTurn,
    setStoppingTurn,
    setTurnStartedAt,
    setMessages,
    setSubagents,
    setPreviewCodeUpdatedNonce,
    setPreviewTurnCompletedNonce,
    resetToHome,
    scheduleSessionsRefresh,
    refreshCatalogueAndSessions,
    dismissNotificationsForTarget,
    evaluateAndEmitHubNotification,
    onMarkUnread,
    onTurnSettled,
    onPrunePinnedThreads,
    onRemoveExpandedProject,
    applyParsedOptions,
    remoteArchivedToast,
    remoteDeletedToast,
    remoteProjectDeletedToast,
  } = deps;

  const p = ev.params;
  const evThread = String(p.threadId ?? p.thread_id ?? '').trim();

  if (ev.event === 'threads/updated') {
    const upd = parseThreadsUpdated(p);
    if (!upd) return;
    setSessions((prev) => applyThreadsUpdatedToSessionList(prev, upd, showArchivedRef.current));
    if ((upd.action === 'deleted' || upd.action === 'archived') && upd.threadId) {
      threadTurnEpochRef && bumpThreadTurnEpoch(threadTurnEpochRef.current, upd.threadId);
      setRunningThreadIds((prev) => removeThreadId(prev, upd.threadId));
      if (upd.action === 'deleted') {
        onPrunePinnedThreads?.([upd.threadId]);
      }
    } else if (upd.action === 'project_deleted') {
      if (upd.deletedThreads.length > 0) {
        if (threadTurnEpochRef) {
          for (const tid of upd.deletedThreads) bumpThreadTurnEpoch(threadTurnEpochRef.current, tid);
        }
        setRunningThreadIds((prev) => removeThreadIds(prev, upd.deletedThreads));
        onPrunePinnedThreads?.(upd.deletedThreads);
      }
      if (upd.projectId) {
        onRemoveExpandedProject?.(upd.projectId);
      }
    }
    const curActive = activeThreadRef.current;
    const curLoading = loadingThreadRef.current;
    if (
      (upd.action === 'deleted' || upd.action === 'archived') &&
      upd.threadId &&
      (curActive === upd.threadId || curLoading === upd.threadId)
    ) {
      resetToHome();
      pushToastRef.current(upd.action === 'archived' ? remoteArchivedToast : remoteDeletedToast, true);
    } else if (
      upd.action === 'project_deleted' &&
      upd.deletedThreads.some((id) => id === curActive || id === curLoading)
    ) {
      resetToHome();
      pushToastRef.current(remoteProjectDeletedToast, true);
    }
    if (upd.action !== 'renamed') {
      scheduleSessionsRefresh(wsClient);
    }
    return;
  }

  if (ev.event === 'thread/name/updated') {
    const name = sanitizeSingleLine(String(p.threadName ?? ''));
    if (evThread && name) {
      setSessions((prev) => prev.map((s) => (s.id === evThread ? { ...s, title: name } : s)));
    }
    return;
  }

  if (ev.event === 'decision/required') {
    const dec = parseDecisionEvent(p);
    if (dec) {
      if (dec.threadId) {
        knownDecisionThreadsRef.current.set(dec.id, dec.threadId);
      }
      setDecisions((prev) => (prev.some((d) => d.id === dec.id) ? prev : [...prev, dec]));
      if (!ev.snapshot && dec.threadId) {
        onMarkUnread?.(dec.threadId);
      }
    } else if (!ev.snapshot && evThread && !isSubagentOrInternalEvent(evThread, p)) {
      onMarkUnread?.(evThread);
    }
    evaluateAndEmitHubNotification(ev);
    return;
  }

  if (ev.event === 'decision/resolved') {
    const decId = String(p.decision_id ?? '').trim();
    if (decId) {
      const decTid = evThread || knownDecisionThreadsRef.current.get(decId) || '';
      knownDecisionThreadsRef.current.delete(decId);
      notifDedupRef.current.markResolved(
        canonicalDedupKey(activeHostRef.current, 'decision_required', decTid, decId),
      );
      dismissNotificationsForTarget(undefined, undefined, decId);
      setDecisions((prev) => prev.filter((d) => d.id !== decId));
    }
    return;
  }

  if (ev.event === 'decision/reset') {
    knownDecisionThreadsRef.current.clear();
    setDecisions([]);
    setInAppNotifications((prev) => prev.filter((item) => item.isTest || item.kind !== 'decision_required'));
    return;
  }

  if (ev.event === 'plan/resolved') {
    const pk = String(p.plan_key ?? '').trim();
    const planTid = String(p.source_thread_id ?? p.thread_id ?? p.threadId ?? '').trim();
    if (planTid) dismissNotificationsForTarget(planTid);
    setPendingPlan((cur) => (cur && (!pk || cur.planKey === pk) ? null : cur));
    return;
  }

  if (ev.event === 'account/rateLimits/updated') {
    const rl = parseRateLimits(p.rateLimits ?? p.rate_limits);
    if (rl) {
      setUsage((prev) => ({ ...(prev ?? { groups: [] }), ...rl }));
    }
    return;
  }

  if (ev.event === 'accounts/updated') {
    void refreshCatalogueAndSessions(wsClient, showArchivedRef.current, true);
    return;
  }

  if (ev.event === 'orchestrator/run/updated') {
    const upd = parseOrchestratorRun(p);
    if (upd) {
      setOrchestratorRuns((prev) => upsertOrchestratorRun(prev, upd));
      if (activeOrchRunRef.current === upd.id) {
        const nextWs = upd.worktreePath || upd.workspace;
        if (nextWs) setActiveWorkspace(nextWs);
      }
      evaluateAndEmitHubNotification(ev);
    }
    return;
  }

  if (ev.event === 'orchestrator/run/deleted') {
    const deletedId = sanitizeSingleLine(String(p.run_id ?? p.runId ?? ''));
    if (deletedId) {
      setOrchestratorRuns((prev) => prev.filter((r) => r.id !== deletedId));
      if (activeOrchRunRef.current === deletedId) {
        activeOrchRunRef.current = '';
        setActiveOrchRunId?.((cur) => (cur === deletedId ? '' : cur));
        setLoadingOrchRun?.(false);
      }
    }
    return;
  }

  if (ev.event === 'thread/closed' && evThread) {
    threadTurnEpochRef && bumpThreadTurnEpoch(threadTurnEpochRef.current, evThread);
    setRunningThreadIds((prev) => removeThreadId(prev, evThread));
  }

  if (!ev.snapshot && evThread && !isSubagentOrInternalEvent(evThread, p)) {
    if (LIVE_TURN_ACTIVITY_EVENTS.has(ev.event)) {
      if (ev.event === 'turn/started' && threadTurnEpochRef) {
        bumpThreadTurnEpoch(threadTurnEpochRef.current, evThread);
      }
      setRunningThreadIds((prev) => addThreadId(prev, evThread));
    } else if (ev.event === 'turn/completed') {
      threadTurnEpochRef && bumpThreadTurnEpoch(threadTurnEpochRef.current, evThread);
      setRunningThreadIds((prev) => removeThreadId(prev, evThread));
    } else if (ev.event === 'error' && p.willRetry === false) {
      threadTurnEpochRef && bumpThreadTurnEpoch(threadTurnEpochRef.current, evThread);
      setRunningThreadIds((prev) => removeThreadId(prev, evThread));
    }
  }

  if ((ev.event === 'turn/started' || ev.event === 'turn/completed') && evThread && !isSubagentOrInternalEvent(evThread, p)) {
    setSessions((prev) => {
      const idx = prev.findIndex((s) => s.id === evThread);
      if (idx <= 0) return prev;
      const next = [...prev];
      const [item] = next.splice(idx, 1);
      next.unshift({ ...item, updatedAt: Date.now() });
      return next;
    });
  }

  if (ev.event === 'turn/completed' || ev.event === 'turn/failed' || ev.event === 'error') {
    if (!ev.snapshot && evThread && !isSubagentOrInternalEvent(evThread, p)) {
      if (ev.event === 'turn/completed' || ev.event === 'turn/failed' || p.willRetry === false) {
        onMarkUnread?.(evThread);
      }
      if (ev.event === 'turn/completed') {
        const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
        onTurnSettled?.(evThread, String(turnObj.status ?? 'completed') || 'completed');
      } else if (ev.event === 'turn/failed') {
        onTurnSettled?.(evThread, 'failed');
      } else if (ev.event === 'error' && p.willRetry === false) {
        onTurnSettled?.(evThread, 'failed');
      }
    }
    if (ev.event === 'turn/failed' && evThread && !isSubagentOrInternalEvent(evThread, p)) {
      threadTurnEpochRef && bumpThreadTurnEpoch(threadTurnEpochRef.current, evThread);
      setRunningThreadIds((prev) => removeThreadId(prev, evThread));
    }
    if (ev.event === 'turn/completed' && evThread) {
      for (const [dId, mappedTid] of knownDecisionThreadsRef.current.entries()) {
        if (mappedTid === evThread) {
          knownDecisionThreadsRef.current.delete(dId);
          notifDedupRef.current.markResolved(
            canonicalDedupKey(activeHostRef.current, 'decision_required', evThread, dId),
          );
          dismissNotificationsForTarget(undefined, undefined, dId);
        }
      }
    }
    evaluateAndEmitHubNotification(ev);
  }

  if (!activeThreadRef.current || (evThread && evThread !== activeThreadRef.current)) {
    return;
  }

  switch (ev.event) {
    case 'thread/options/updated': {
      applyParsedOptions(parseSessionOptions(p));
      break;
    }
    case 'thread/settings/updated': {
      const ts = (p.threadSettings && typeof p.threadSettings === 'object' ? p.threadSettings : {}) as Record<string, unknown>;
      if (typeof ts.model === 'string' && ts.model) setActiveModel(ts.model);
      if (typeof ts.effort === 'string') setActiveEffort(ts.effort);
      const cm = (ts.collaborationMode && typeof ts.collaborationMode === 'object' ? ts.collaborationMode : {}) as Record<string, unknown>;
      if (typeof cm.mode === 'string' && cm.mode) setActiveMode(cm.mode);
      const permProf = typeof ts.permission_profile === 'string' ? ts.permission_profile : '';
      const permSb = typeof ts.sandbox === 'string' ? ts.sandbox : '';
      const permPol = typeof ts.approval_policy === 'string' ? ts.approval_policy : '';
      const permRev = typeof ts.approvals_reviewer === 'string' ? ts.approvals_reviewer : '';
      if (permProf || permSb || permPol || permRev) {
        setPermissionState((prev) => ({
          ...(prev ?? { profiles: [] }),
          profile: permProf || prev?.profile,
          sandbox: permSb || prev?.sandbox,
          approvalPolicy: permPol || prev?.approvalPolicy,
          approvalsReviewer: permRev || prev?.approvalsReviewer,
        }));
      }
      break;
    }
    case 'thread/tokenUsage/updated': {
      const tu = (p.tokenUsage && typeof p.tokenUsage === 'object' ? p.tokenUsage : null) as Record<string, unknown> | null;
      setUsage((prev) => {
        if (!tu) {
          return prev ? { ...prev, contextTokens: undefined, contextWindow: undefined } : prev;
        }
        const last = (tu.last && typeof tu.last === 'object' ? tu.last : {}) as Record<string, unknown>;
        const total = (tu.total && typeof tu.total === 'object' ? tu.total : {}) as Record<string, unknown>;
        return {
          ...(prev ?? { groups: [] }),
          contextTokens: typeof last.totalTokens === 'number' ? last.totalTokens : prev?.contextTokens,
          contextWindow: typeof tu.modelContextWindow === 'number' ? tu.modelContextWindow : prev?.contextWindow,
          totalTokens: typeof total.totalTokens === 'number' ? total.totalTokens : prev?.totalTokens,
        };
      });
      break;
    }
    case 'thread/goal/updated': {
      const g = parseGoal(p);
      if (g) setGoal(g);
      break;
    }
    case 'thread/goal/cleared':
      setGoal(null);
      break;
    case 'turn/started': {
      const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
      const tid = String(turnObj.id ?? p.turnId ?? '').trim();
      const evStartedAt = resolveTurnStartedAtFromEvent(p);
      setPendingTurn(false);
      setActiveTurnId(tid || 'active');
      setTurnStartedAt((prev) => evStartedAt || prev || Date.now());
      if (pendingInterruptRef.current && tid && activeThreadRef.current) {
        pendingInterruptRef.current = false;
        setStoppingTurn(true);
        void wsClient
          .call('turn/interrupt', {
            thread_id: activeThreadRef.current,
            workspace: activeWorkspaceRef.current,
            turn_id: tid,
          })
          .catch(() => setStoppingTurn(false));
      } else {
        setStoppingTurn(false);
      }
      break;
    }
    case 'item/agentMessage/delta': {
      const delta = sanitizeUiText(String(p.delta ?? ''));
      const itemId = String(p.itemId ?? 'stream');
      const nativeMessageId = extractNativeMessageId(p);
      if (!delta) break;
      setMessages((prev) => {
        const last = prev[prev.length - 1];
        if (last && last.role === 'assistant' && last.streaming) {
          return [
            ...prev.slice(0, -1),
            {
              ...last,
              text: last.text + delta,
              ...(nativeMessageId ? { nativeMessageId } : {}),
            },
          ];
        }
        return [
          ...prev,
          {
            id: itemId,
            role: 'assistant',
            text: delta,
            attachments: [],
            tools: [],
            streaming: true,
            ...(nativeMessageId ? { nativeMessageId } : {}),
            createdAt: Date.now(),
          },
        ];
      });
      break;
    }
    case 'item/reasoning/summaryTextDelta': {
      const delta = sanitizeUiText(String(p.delta ?? ''));
      const itemId = String(p.itemId ?? 'thought');
      if (!delta) break;
      setMessages((prev) => {
        const last = prev[prev.length - 1];
        const updateThought = (tools: ToolEvent[]): ToolEvent[] => {
          const idx = tools.findIndex((x) => x.kind === 'thought' && x.id === itemId);
          if (idx >= 0) {
            const nextDetail = (tools[idx].detail ?? '') + delta;
            const updated = [...tools];
            updated[idx] = { ...tools[idx], detail: nextDetail, title: sanitizeSingleLine(nextDetail).slice(0, 240) };
            return updated;
          }
          return [
            ...tools,
            { id: itemId, kind: 'thought', title: sanitizeSingleLine(delta).slice(0, 240), detail: delta, status: 'running', startedAt: Date.now() },
          ];
        };
        if (last && last.role === 'assistant' && last.streaming) {
          return [...prev.slice(0, -1), { ...last, tools: updateThought(last.tools) }];
        }
        return [
          ...prev,
          {
            id: `turn-${Date.now()}`,
            role: 'assistant',
            text: '',
            attachments: [],
            tools: updateThought([]),
            streaming: true,
            createdAt: Date.now(),
          },
        ];
      });
      break;
    }
    case 'item/started': {
      const item = (p.item && typeof p.item === 'object' ? p.item : {}) as Record<string, unknown>;
      const itemType = String(item.type ?? '');
      let normId = String(item.id ?? `tool-${Date.now()}`);
      let tool: ToolEvent | null = null;
      if (itemType === 'reasoning') {
        tool = { id: normId, kind: 'thought', title: 'Thinking…', status: 'running', startedAt: Date.now() };
      } else if (itemType === 'commandExecution') {
        const { kind, title } = classifyCommandTool(String(item.command ?? ''), Array.isArray(item.commandActions) ? item.commandActions : []);
        tool = { id: normId, kind, title, status: 'running', startedAt: Date.now() };
      } else if (itemType === 'fileChange') {
        const ch = Array.isArray(item.changes) ? item.changes : [];
        const title = ch.map((c) => String((c as Record<string, unknown>).path ?? '')).filter(Boolean).join(', ') || 'file change';
        tool = { id: normId, kind: 'file', title: sanitizeSingleLine(title), status: 'running', startedAt: Date.now() };
      } else if (itemType === 'webSearch') {
        tool = { id: normId, kind: 'search', title: sanitizeSingleLine(String(item.query ?? 'web search')), status: 'running', startedAt: Date.now() };
      } else if (itemType === 'agentActivity') {
        setSubagents?.((prev) => upsertSubagentActivity(prev, item, true));
        if (isSummaryAgentActivityId(normId)) break;
        const targets = Array.isArray(item.targets) ? (item.targets as Array<{ id?: string; label?: string }>) : [];
        normId = normalizeAgentActivityId(normId, targets);
        const labels = targets.map((tg) => sanitizeSingleLine(tg.label || tg.id || '')).filter(Boolean);
        const actionName = typeof item.action === 'string' ? item.action.trim() : '';
        const title = labels.length > 0 ? (actionName ? `${actionName}: ${labels.join(', ')}` : labels.join(', ')) : actionName || 'agent activity';
        tool = { id: normId, kind: 'agent', title, status: 'running', startedAt: Date.now() };
      }
      if (!tool) break;
      setMessages((prev) => {
        const last = prev[prev.length - 1];
        if (last && last.role === 'assistant' && last.streaming) {
          if (last.tools.some((x) => x.id === tool!.id)) return prev;
          return [...prev.slice(0, -1), { ...last, tools: [...last.tools, tool!] }];
        }
        return [
          ...prev,
          { id: `turn-${Date.now()}`, role: 'assistant', text: '', attachments: [], tools: [tool!], streaming: true, createdAt: Date.now() },
        ];
      });
      break;
    }
    case 'item/completed': {
      const item = (p.item && typeof p.item === 'object' ? p.item : {}) as Record<string, unknown>;
      const itemType = String(item.type ?? '');
      const rawId = String(item.id ?? '');
      if (itemType === 'userMessage') {
        const parts = Array.isArray(item.content) ? (item.content as Array<Record<string, unknown>>) : [];
        const textParts: string[] = [];
        const partAtts: AttachmentItem[] = [];
        for (const part of parts) {
          if (!part || typeof part !== 'object') continue;
          const pType = String(part.type ?? 'text');
          if (pType === 'text' && typeof part.text === 'string') {
            textParts.push(part.text);
          } else if (pType === 'localImage' && typeof part.path === 'string' && part.path.trim()) {
            const pth = part.path.trim();
            partAtts.push({ path: pth, name: pth.split(/[\\/]/).pop() ?? pth, kind: 'image' });
          }
        }
        const msgAtts = [...parseAttachments(item.attachments), ...partAtts];
        const userText = sanitizeUiText(textParts.join('\n')).trim();
        const userClean = parseBrowserTargetBlock(userText).cleanText;
        if (userText || msgAtts.length > 0) {
          setMessages((prev) => {
            const last = prev[prev.length - 1];
            if (last && last.role === 'user' && parseBrowserTargetBlock(last.text).cleanText.trim() === userClean && (userClean !== '' || last.attachments.length === msgAtts.length)) {
              return prev;
            }
            if (prev.length >= 2) {
              const prevUser = prev[prev.length - 2];
              if (prevUser && prevUser.role === 'user' && parseBrowserTargetBlock(prevUser.text).cleanText.trim() === userClean && (userClean !== '' || prevUser.attachments.length === msgAtts.length)) {
                return prev;
              }
            }
            return [
              ...prev,
              {
                id: rawId || `user-${Date.now()}`,
                role: 'user',
                text: userText,
                attachments: msgAtts,
                tools: [],
                createdAt: Date.now(),
              },
            ];
          });
        }
        break;
      }
      if (itemType === 'plan') {
        const planText = sanitizeUiText(String(item.text ?? ''));
        const turnId = String(p.turnId ?? activeTurnIdRef.current);
        if (planText.trim()) {
          setPendingPlan({
            threadId: activeThreadRef.current,
            turnId,
            itemId: rawId,
            planKey: `${turnId}:${rawId}`,
            text: planText,
          });
        }
      }
      if (itemType === 'agentMessage') {
        const fullText = sanitizeUiText(String(item.text ?? ''));
        const nativeMessageId = extractNativeMessageId(item) || extractNativeMessageId(p);
        if (fullText) {
          setMessages((prev) => {
            const last = prev[prev.length - 1];
            if (last && last.role === 'assistant' && last.streaming) {
              return [
                ...prev.slice(0, -1),
                {
                  ...last,
                  id: rawId || last.id,
                  text: fullText.length >= last.text.length ? fullText : last.text,
                  ...(nativeMessageId ? { nativeMessageId } : {}),
                },
              ];
            }
            return [
              ...prev,
              {
                id: rawId || `msg-${Date.now()}`,
                role: 'assistant',
                text: fullText,
                attachments: [],
                tools: [],
                ...(nativeMessageId ? { nativeMessageId } : {}),
                createdAt: Date.now(),
              },
            ];
          });
        }
        break;
      }
      const targets = Array.isArray(item.targets) ? (item.targets as Array<{ id?: string; label?: string; status?: unknown }>) : undefined;
      const normId = itemType === 'agentActivity' ? normalizeAgentActivityId(rawId, targets) : rawId;
      const ec = typeof item.exitCode === 'number' ? item.exitCode : null;
      const resolvedStatus =
        itemType === 'agentActivity'
          ? resolveAgentActivityStatus(item.status, item.action, targets ?? [])
          : normalizeToolStatus(item.status, ec);
      const status = resolvedStatus === 'failed' ? 'failed' : 'completed';
      let nextAgentTitle = '';
      if (itemType === 'agentActivity') {
        setSubagents?.((prev) => upsertSubagentActivity(prev, item, false));
        if (isSummaryAgentActivityId(rawId)) break;
        const labels = (targets ?? []).map((tg) => sanitizeSingleLine(tg.label || tg.id || '')).filter(Boolean);
        const actionName = typeof item.action === 'string' ? item.action.trim() : '';
        nextAgentTitle = labels.length > 0 ? (actionName ? `${actionName}: ${labels.join(', ')}` : labels.join(', ')) : actionName;
      }
      setMessages((prev) =>
        prev.map((m) => {
          if (!m.tools.some((tool) => tool.id === normId)) return m;
          return {
            ...m,
            tools: m.tools.map((tool) =>
              tool.id === normId
                ? {
                    ...tool,
                    title: nextAgentTitle || tool.title,
                    status,
                    exitCode: ec,
                    durationMs: tool.startedAt ? Date.now() - tool.startedAt : tool.durationMs,
                  }
                : tool,
            ),
          };
        }),
      );
      if (itemType === 'fileChange' && status === 'completed') {
        setPreviewCodeUpdatedNonce((n) => n + 1);
      }
      break;
    }
    case 'turn/completed': {
      const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
      const turnStatus = String(turnObj.status ?? '');
      pendingInterruptRef.current = false;
      setActiveTurnId('');
      setPendingTurn(false);
      setStoppingTurn(false);
      setTurnStartedAt(0);
      setPreviewTurnCompletedNonce((n) => n + 1);
      setMessages((prev) =>
        prev.map((m) => {
          if (m.role !== 'assistant' || !m.streaming) return m;
          const nowMs = Date.now();
          const evDuration =
            typeof turnObj.durationMs === 'number'
              ? turnObj.durationMs
              : typeof p.duration_ms === 'number'
                ? p.duration_ms
                : undefined;
          const earliestToolStart = m.tools.reduce<number>(
            (acc, tl) => (tl.startedAt && (!acc || tl.startedAt < acc) ? tl.startedAt : acc),
            0,
          );
          const derivedStart = earliestToolStart || m.createdAt;
          const durationMs =
            evDuration !== undefined && evDuration >= 0
              ? evDuration
              : m.durationMs ?? (derivedStart > 0 ? Math.max(0, nowMs - derivedStart) : undefined);
          return {
            ...m,
            streaming: false,
            durationMs,
            tools: m.tools.map((tl) =>
              tl.status === 'running'
                ? {
                    ...tl,
                    status: turnStatus === 'failed' ? 'failed' : 'completed',
                    durationMs: tl.startedAt ? nowMs - tl.startedAt : tl.durationMs,
                  }
                : tl,
            ),
          };
        }),
      );
      const notifCtx = (p.notification_context && typeof p.notification_context === 'object' ? p.notification_context : {}) as Record<string, unknown>;
      const pp = (notifCtx.pending_plan && typeof notifCtx.pending_plan === 'object' ? notifCtx.pending_plan : {}) as Record<string, unknown>;
      const ppItemId = String(pp.item_id ?? '').trim();
      if (ppItemId) {
        const ppTurnId = String(pp.turn_id ?? turnObj.id ?? '').trim();
        const lastAssistant = [...messagesRef.current].reverse().find((m) => m.role === 'assistant' && m.text.trim());
        const planText = sanitizeUiText(String(pp.text ?? lastAssistant?.text ?? notifCtx.preview ?? '')).trim();
        if (planText) {
          setPendingPlan({
            threadId: activeThreadRef.current,
            turnId: ppTurnId || undefined,
            itemId: ppItemId,
            planKey: `${ppTurnId}:${ppItemId}`,
            text: planText,
          });
        }
      }
      if (activeThreadRef.current) {
        const gen = openGenRef.current;
        const reqThread = activeThreadRef.current;
        void wsClient
          .call<Record<string, unknown>>('threads/status', {
            thread_id: reqThread,
            workspace: activeWorkspaceRef.current,
          })
          .then((st) => {
            if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
            const parsed = parseThreadStatus(st);
            if (parsed.usage) setUsage(parsed.usage);
          })
          .catch(() => undefined);
      }
      break;
    }
    case 'error':
      if (p.willRetry === false && (!evThread || !isSubagentOrInternalEvent(evThread, p))) {
        pendingInterruptRef.current = false;
        setActiveTurnId('');
        setPendingTurn(false);
        setStoppingTurn(false);
        setTurnStartedAt(0);
      }
      pushToastRef.current(sanitizeSingleLine(String(p.message ?? 'Runtime error')), true);
      break;
  }
}
