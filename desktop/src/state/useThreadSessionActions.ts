import type React from 'react';
import { useCallback, useRef } from 'react';
import type { Dict } from '../i18n/strings';
import {
  decodeHistoryMessages,
  extractSubagentsFromHistory,
  hasVisibleConversationMessages,
  mergeOlderHistoryMessages,
  mergeOlderSubagents,
  parseSessionOptions,
  parseSessionPermissions,
  parseThreadStatus,
  settleHistoricalRunningTools,
} from '../lib/parsers';
import type { BrowserTab, TaggedBrowserTab } from '../lib/computerUse';
import type {
  AgentInfo,
  AttachmentItem,
  ChatMessage,
  DefaultModelChoice,
  InputPart,
  ModeOption,
  ModelInfo,
  SessionPermissionState,
  SessionUsage,
  SubagentItem,
  TakeoverPrompt,
} from '../lib/types';
import type { ModexWSClient } from '../lib/wsClient';
import { addThreadId, agentSupportsTakeover, isTakeoverError, isThreadUnloadedError, removeThreadId } from './storeHelpers';

export interface UseThreadSessionActionsDeps {
  t: Dict;
  clientRef: React.MutableRefObject<ModexWSClient | null>;
  openGenRef: React.MutableRefObject<number>;
  activeThreadRef: React.MutableRefObject<string>;
  pendingInterruptRef: React.MutableRefObject<boolean>;

  agents: AgentInfo[];
  models: ModelInfo[];
  defaultWorkspace: string;
  homeAgent: string;
  homeWorkspace: string;
  homeProjectId: string;
  homeModel: string;
  homeEffort: string;
  homeMode: string;
  homePermissionMode: string;
  defaultModels?: Record<string, DefaultModelChoice>;

  activeThreadId: string;
  activeAgent: string;
  activeWorkspace: string;
  activeModel: string;
  activeEffort: string;
  activeMode: string;
  activeTurnId: string;
  historyCursor: string | null;
  pendingTurn: boolean;
  stoppingTurn: boolean;
  draftText: string;
  attachments: AttachmentItem[];

  setHomeModel: React.Dispatch<React.SetStateAction<string>>;
  setHomeEffort: React.Dispatch<React.SetStateAction<string>>;
  setHomeMode: React.Dispatch<React.SetStateAction<string>>;
  setActiveThreadId: React.Dispatch<React.SetStateAction<string>>;
  setActiveAgent: React.Dispatch<React.SetStateAction<string>>;
  setActiveWorkspace: React.Dispatch<React.SetStateAction<string>>;
  setActiveModel: React.Dispatch<React.SetStateAction<string>>;
  setActiveEffort: React.Dispatch<React.SetStateAction<string>>;
  setActiveMode: React.Dispatch<React.SetStateAction<string>>;
  setModeOptions: React.Dispatch<React.SetStateAction<ModeOption[]>>;
  setPermissionState: React.Dispatch<React.SetStateAction<SessionPermissionState | null>>;
  setDrafts: React.Dispatch<React.SetStateAction<Record<string, string>>>;
  setAttachments: React.Dispatch<React.SetStateAction<AttachmentItem[]>>;
  setPendingTurn: React.Dispatch<React.SetStateAction<boolean>>;
  setStoppingTurn: React.Dispatch<React.SetStateAction<boolean>>;
  setTurnStartedAt: React.Dispatch<React.SetStateAction<number>>;
  setActiveTurnId: React.Dispatch<React.SetStateAction<string>>;
  setRunningThreadIds: React.Dispatch<React.SetStateAction<Set<string>>>;
  setMessages: React.Dispatch<React.SetStateAction<ChatMessage[]>>;
  setSubagents?: React.Dispatch<React.SetStateAction<SubagentItem[]>>;
  setHistoryCursor: React.Dispatch<React.SetStateAction<string | null>>;
  loadingOlderRef?: React.MutableRefObject<boolean>;
  compactHistoryRef?: React.MutableRefObject<boolean>;
  setLoadingOlder?: React.Dispatch<React.SetStateAction<boolean>>;
  setUsage: React.Dispatch<React.SetStateAction<SessionUsage | null>>;
  setLoadingUsage: React.Dispatch<React.SetStateAction<boolean>>;
  setTakeoverPrompt: React.Dispatch<React.SetStateAction<TakeoverPrompt | null>>;

  selectHomeModel: (nextModel: string) => void;
  selectHomeModelAndEffort?: (nextModel: string, nextEffort: string) => void;
  applyParsedOptions: (parsed: ReturnType<typeof parseSessionOptions>) => void;
  scheduleSessionsRefresh: (wsClient: ModexWSClient) => void;
  pushToast: (text: string, isError?: boolean) => void;
  connected?: boolean;
  loadingThread?: boolean;
  refreshCatalogueAndSessions?: (wsClient: ModexWSClient) => Promise<void>;
  openThread?: (threadId: string, opts?: { agent?: string; workspace?: string }) => Promise<void>;
}

export function useThreadSessionActions({
  t,
  clientRef,
  openGenRef,
  activeThreadRef,
  pendingInterruptRef,
  agents,
  models,
  defaultWorkspace,
  homeAgent,
  homeWorkspace,
  homeProjectId,
  homeModel,
  homeEffort,
  homeMode,
  homePermissionMode,
  defaultModels,
  activeThreadId,
  activeAgent,
  activeWorkspace,
  activeModel,
  activeEffort,
  activeMode,
  activeTurnId,
  historyCursor,
  pendingTurn,
  stoppingTurn,
  draftText,
  attachments,
  setHomeModel,
  setHomeEffort,
  setHomeMode,
  setActiveThreadId,
  setActiveAgent,
  setActiveWorkspace,
  setActiveModel,
  setActiveEffort,
  setActiveMode,
  setModeOptions,
  setPermissionState,
  setDrafts,
  setAttachments,
  setPendingTurn,
  setStoppingTurn,
  setTurnStartedAt,
  setActiveTurnId,
  setRunningThreadIds,
  setMessages,
  setSubagents,
  setHistoryCursor,
  loadingOlderRef,
  compactHistoryRef,
  setLoadingOlder,
  setUsage,
  setLoadingUsage,
  setTakeoverPrompt,
  selectHomeModel,
  selectHomeModelAndEffort,
  applyParsedOptions,
  scheduleSessionsRefresh,
  pushToast,
  connected = false,
  loadingThread = false,
  refreshCatalogueAndSessions,
  openThread,
}: UseThreadSessionActionsDeps) {
  const forkingRef = useRef(false);
  const sendTurnPayload = useCallback(
    async (opts: {
      text?: string;
      parts?: InputPart[];
      displayText: string;
      attachments?: AttachmentItem[];
      taggedTabs?: BrowserTab[];
      clearComposer?: boolean;
    }): Promise<boolean> => {
      const c = clientRef.current;
      const text = (opts.text ?? '').trim();
      const parts = opts.parts ?? [];
      const hasParts = parts.length > 0;
      const attList = [...(opts.attachments ?? [])];
      const taggedTabs = opts.taggedTabs ?? [];
      const clearComposer = Boolean(opts.clearComposer);
      if (!c || (!text && !hasParts && attList.length === 0 && taggedTabs.length === 0) || stoppingTurn || pendingTurn) {
        return false;
      }

      const currentAg = agents.find((a) => a.id === (activeThreadId ? activeAgent : homeAgent));
      if (activeTurnId && !currentAg?.capabilities.includes('steer')) {
        pushToast(`${currentAg?.label || activeAgent || 'Agent'} turn is unavailable for steering`, true);
        return false;
      }
      if (activeTurnId && (hasParts || attList.length > 0) && !currentAg?.capabilities.includes('steer_attachments')) {
        pushToast(`${currentAg?.label || activeAgent || 'Agent'} does not support visual/file attachments while steering`, true);
        return false;
      }

      const isExistingThread = Boolean(activeThreadId);
      let targetThread = activeThreadId;
      let targetAgent = activeAgent;
      let targetWs = activeWorkspace;
      let startedModel = '';
      let startedEffort = '';

      if (!targetThread) {
        targetAgent = homeAgent;
        targetWs = homeWorkspace || defaultWorkspace;
        if (!targetAgent) {
          pushToast('No ready agent available', true);
          return false;
        }
        const ag = agents.find((a) => a.id === targetAgent);
        const userDef = defaultModels?.[targetAgent];
        let startModel = homeModel;
        if (!startModel && userDef?.model && (models.length === 0 || models.some((m) => m.id === userDef.model))) {
          startModel = userDef.model;
        }
        if (!startModel && ag?.capabilities.includes('requires_start_model') && models.length > 0) {
          startModel = models.find((m) => m.isDefault)?.id || models[0].id;
        }
        const effectiveStartEffort =
          homeEffort || (userDef?.model === startModel && userDef?.effort ? userDef.effort : '');
        const startParams: Record<string, unknown> = { agent: targetAgent, workspace: targetWs };
        if (startModel) startParams.model = startModel;
        if (homeProjectId) startParams.project_id = homeProjectId;
        const supportsStartOptions =
          Boolean(ag?.capabilities.includes('start_options')) && Boolean(ag?.capabilities.includes('session_options'));
        if (supportsStartOptions) {
          if (effectiveStartEffort) startParams.effort = effectiveStartEffort;
          if (homeMode) startParams.mode = homeMode;
        } else {
          if (homePermissionMode && homePermissionMode !== 'host-default' && ag?.capabilities.includes('permission_profiles')) {
            startParams.permission_mode = homePermissionMode;
          }
        }

        try {
          const res = await c.call<Record<string, unknown>>('threads/start', startParams);
          const th = (res.thread && typeof res.thread === 'object' ? res.thread : {}) as Record<string, unknown>;
          const newId = String(th.id ?? '').trim();
          if (!newId) throw new Error('Agent returned empty session ID');
          const effModel =
            (typeof res.model === 'string' && res.model) ||
            (typeof th.model === 'string' && th.model) ||
            startModel;
          startedModel = effModel;
          startedEffort = (typeof res.effort === 'string' && res.effort) || effectiveStartEffort;
          let effMode =
            (typeof res.collaboration_mode === 'string' && res.collaboration_mode) ||
            (typeof th.collaboration_mode === 'string' && th.collaboration_mode) ||
            (typeof th.mode === 'string' && th.mode) ||
            (supportsStartOptions ? homeMode || 'default' : 'default');
          if (homeMode === 'plan' && !ag?.capabilities.includes('session_options')) {
            const modeModel = effModel || models.find((m) => m.isDefault)?.id || models[0]?.id || '';
            const abortBeforeTurn = (errText: string) => {
              pushToast(errText, true);
              setActiveThreadId(newId);
              setActiveAgent(targetAgent);
              setActiveWorkspace(targetWs);
              setActiveModel(effModel);
              setActiveEffort(startedEffort);
              setActiveMode('default');
              if (clearComposer) {
                setDrafts((prev) => ({ ...prev, __home__: '', [newId]: text }));
              }
              scheduleSessionsRefresh(c);
            };
            if (!modeModel) {
              abortBeforeTurn('Model unavailable for switching to Plan mode');
              return false;
            }
            try {
              await c.call('threads/mode', {
                thread_id: newId,
                workspace: targetWs,
                mode: 'plan',
                model: modeModel,
                ...(startedEffort ? { effort: startedEffort } : {}),
              });
              effMode = 'plan';
            } catch (modeErr) {
              abortBeforeTurn(modeErr instanceof Error ? modeErr.message : 'Failed enabling Plan mode');
              return false;
            }
          } else if (homeMode === 'plan' && ag?.capabilities.includes('session_options')) {
            effMode = (typeof res.collaboration_mode === 'string' && res.collaboration_mode) || 'plan';
          }
          targetThread = newId;
          setActiveThreadId(newId);
          setActiveAgent(targetAgent);
          setActiveWorkspace(targetWs);
          setActiveModel(effModel);
          setActiveEffort(startedEffort);
          setActiveMode(effMode);
          if (
            typeof res.permission_profile === 'string' ||
            typeof res.sandbox === 'string' ||
            typeof res.approval_policy === 'string' ||
            typeof res.approvals_reviewer === 'string'
          ) {
            setPermissionState({
              profile: typeof res.permission_profile === 'string' ? res.permission_profile : undefined,
              sandbox: typeof res.sandbox === 'string' ? res.sandbox : undefined,
              approvalPolicy: typeof res.approval_policy === 'string' ? res.approval_policy : undefined,
              approvalsReviewer: typeof res.approvals_reviewer === 'string' ? res.approvals_reviewer : undefined,
              profiles: [],
            });
          }
          if (ag?.capabilities.includes('session_options')) {
            void c
              .call<Record<string, unknown>>('threads/options', { thread_id: newId, workspace: targetWs })
              .then((optsRes) => {
                if (activeThreadRef.current === newId) applyParsedOptions(parseSessionOptions(optsRes));
              })
              .catch(() => undefined);
          }
          if (ag?.capabilities.includes('permission_profiles')) {
            void c
              .call<Record<string, unknown>>('threads/permissions', { thread_id: newId, workspace: targetWs })
              .then((permRes) => {
                if (activeThreadRef.current !== newId) return;
                const parsedPerm = parseSessionPermissions(permRes);
                setPermissionState((prev) => ({
                  profile: parsedPerm.profile || prev?.profile,
                  sandbox: parsedPerm.sandbox || prev?.sandbox,
                  approvalPolicy: parsedPerm.approvalPolicy || prev?.approvalPolicy,
                  approvalsReviewer: parsedPerm.approvalsReviewer || prev?.approvalsReviewer,
                  profiles: parsedPerm.profiles.length > 0 ? parsedPerm.profiles : (prev?.profiles ?? []),
                }));
              })
              .catch(() => undefined);
          }
          if (clearComposer) {
            setDrafts((prev) => ({ ...prev, __home__: '', [newId]: '' }));
          }
          scheduleSessionsRefresh(c);
        } catch (err) {
          pushToast(err instanceof Error ? err.message : 'Failed to start session', true);
          return false;
        }
      }

      const params: Record<string, unknown> = {
        thread_id: targetThread,
        workspace: targetWs,
      };
      if (hasParts) {
        params.parts = parts;
      } else {
        params.text = text;
        if (attList.length > 0) {
          params.attachments = attList.map((a) => ({ path: a.path, kind: a.kind }));
        }
      }
      if (taggedTabs.length > 0) {
        params.references = taggedTabs.map((tab) => ({
          kind: 'browser_tab',
          name: tab.slug,
          path: `tab://${tab.id}`,
        }));
      }

      const agInfo = agents.find((a) => a.id === targetAgent);
      const isSteering = Boolean(activeTurnId);
      if (isSteering) {
        if (!agInfo?.capabilities.includes('steer')) {
          pushToast(`${agInfo?.label || targetAgent} turn is unavailable for steering`, true);
          return false;
        }
        params.turn_id = activeTurnId;
        try {
          await c.call('turn/steer', params);
          if (clearComposer) {
            setDrafts((prev) => ({ ...prev, [targetThread]: '' }));
            setAttachments([]);
          }
          return true;
        } catch (err) {
          const errMsg = err instanceof Error ? err.message : 'Steer failed';
          if (isTakeoverError(errMsg) && agentSupportsTakeover(agents, targetAgent)) {
            setTakeoverPrompt({ threadId: targetThread, agent: targetAgent, workspace: targetWs, reason: errMsg });
          }
          pushToast(errMsg, true);
          return false;
        }
      }

      const sendModel = activeThreadId ? activeModel : (startedModel || homeModel);
      const sendEffort = activeThreadId ? activeEffort : (startedEffort || homeEffort);
      if (sendModel && targetAgent !== 'antigravity') {
        params.model = sendModel;
      }
      if (sendEffort && targetAgent !== 'antigravity') {
        params.effort = sendEffort;
      }

      const optMsgId = `user-${Date.now()}`;
      pendingInterruptRef.current = false;
      setPendingTurn(true);
      setRunningThreadIds((prev) => addThreadId(prev, targetThread));
      setTurnStartedAt((prev) => prev || Date.now());
      if (clearComposer) {
        setDrafts((prev) => ({ ...prev, [targetThread]: '' }));
        setAttachments([]);
      }
      const optBrowserTabs: TaggedBrowserTab[] = taggedTabs.map((tab) => ({
        tabId: tab.id,
        source: tab.source,
        brand: tab.brand || (tab.source === 'extension' ? 'chrome' : 'internal'),
        title: tab.title,
        url: tab.url,
        marker: tab.marker,
      }));
      setMessages((prev) => [
        ...prev,
        {
          id: optMsgId,
          role: 'user',
          text: opts.displayText,
          attachments: attList,
          browserTabs: optBrowserTabs.length > 0 ? optBrowserTabs : undefined,
          tools: [],
          createdAt: Date.now(),
        },
      ]);

      let cancelledDuringResume = false;
      try {
        let startTurnRes: Record<string, unknown>;
        try {
          startTurnRes = await c.call<Record<string, unknown>>('turn/start', params);
        } catch (firstErr) {
          const firstMsg = firstErr instanceof Error ? firstErr.message : '';
          if (!isExistingThread || !isThreadUnloadedError(firstMsg)) {
            throw firstErr;
          }
          await c.call('threads/resume', { thread_id: targetThread, workspace: targetWs });
          if (pendingInterruptRef.current) {
            cancelledDuringResume = true;
            throw new Error('cancelled');
          }
          startTurnRes = await c.call<Record<string, unknown>>('turn/start', params);
        }
        const tObj = (startTurnRes.turn && typeof startTurnRes.turn === 'object' ? startTurnRes.turn : {}) as Record<string, unknown>;
        if (tObj.status === 'completed') {
          setRunningThreadIds((prev) => removeThreadId(prev, targetThread));
          if (activeThreadRef.current === targetThread) {
            pendingInterruptRef.current = false;
            setActiveTurnId('');
            setPendingTurn(false);
            setStoppingTurn(false);
            setTurnStartedAt(0);
          }
        }
        if (typeof tObj.id === 'string' && tObj.id && tObj.status !== 'completed') {
          setActiveTurnId(tObj.id);
          if (pendingInterruptRef.current) {
            pendingInterruptRef.current = false;
            setStoppingTurn(true);
            void c
              .call('turn/interrupt', {
                thread_id: targetThread,
                workspace: targetWs,
                turn_id: tObj.id,
              })
              .catch(() => setStoppingTurn(false));
          }
        }
        return true;
      } catch (err) {
        pendingInterruptRef.current = false;
        setPendingTurn(false);
        setRunningThreadIds((prev) => removeThreadId(prev, targetThread));
        setStoppingTurn(false);
        setTurnStartedAt(0);
        setMessages((prev) => prev.filter((m) => m.id !== optMsgId));
        if (clearComposer) {
          setDrafts((prev) => ({ ...prev, [targetThread]: text }));
          setAttachments(attList);
        }
        if (!cancelledDuringResume) {
          const errMsg = err instanceof Error ? err.message : 'Failed to start turn';
          if (isTakeoverError(errMsg) && agentSupportsTakeover(agents, targetAgent)) {
            setTakeoverPrompt({ threadId: targetThread, agent: targetAgent, workspace: targetWs, reason: errMsg });
          }
          pushToast(errMsg, true);
        }
        return false;
      }
    },
    [
      activeAgent,
      activeEffort,
      activeModel,
      activeThreadId,
      activeThreadRef,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      clientRef,
      defaultWorkspace,
      homeAgent,
      defaultModels,
      homeEffort,
      homeMode,
      homeModel,
      homePermissionMode,
      homeProjectId,
      homeWorkspace,
      models,
      pendingInterruptRef,
      pendingTurn,
      pushToast,
      scheduleSessionsRefresh,
      setActiveAgent,
      setActiveEffort,
      setActiveMode,
      setActiveModel,
      setActiveThreadId,
      setActiveTurnId,
      setActiveWorkspace,
      setAttachments,
      setDrafts,
      setMessages,
      setPendingTurn,
      setPermissionState,
      setRunningThreadIds,
      setStoppingTurn,
      setTakeoverPrompt,
      setTurnStartedAt,
      stoppingTurn,
    ],
  );

  const sendPrompt = useCallback(async (overrideText?: string, attachmentsOverride?: AttachmentItem[], taggedTabs?: BrowserTab[]) => {
    const raw = overrideText !== undefined ? overrideText : draftText;
    const trimmed = raw.trim();
    const isQueuedSend = attachmentsOverride !== undefined;
    const effectiveAttachments = isQueuedSend ? attachmentsOverride : attachments;
    const effectiveTabs = taggedTabs ?? [];
    if (!trimmed && effectiveAttachments.length === 0 && effectiveTabs.length === 0) return false;
    return sendTurnPayload({
      text: trimmed,
      displayText: trimmed,
      attachments: effectiveAttachments,
      taggedTabs: effectiveTabs,
      clearComposer: !isQueuedSend,
    });
  }, [attachments, draftText, sendTurnPayload]);

  const sendStructuredParts = useCallback(
    async (opts: { parts: InputPart[]; displayText: string; attachments?: AttachmentItem[] }) => {
      return sendTurnPayload({
        parts: opts.parts,
        displayText: opts.displayText,
        attachments: opts.attachments ?? [],
        clearComposer: false,
      });
    },
    [sendTurnPayload],
  );

  const sendQuickPrompt = useCallback(
    async (promptText: string) => {
      const clean = promptText.trim();
      if (!clean) return false;
      return sendTurnPayload({
        text: clean,
        displayText: clean,
        attachments: [],
        clearComposer: false,
      });
    },
    [sendTurnPayload],
  );

  const interruptTurn = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !activeThreadId || (!activeTurnId && !pendingTurn) || stoppingTurn) return;
    setStoppingTurn(true);
    if (!activeTurnId && pendingTurn) {
      pendingInterruptRef.current = true;
      return;
    }
    try {
      await c.call('turn/interrupt', {
        thread_id: activeThreadId,
        workspace: activeWorkspace,
        turn_id: activeTurnId,
      });
    } catch (err) {
      setStoppingTurn(false);
      const msg = err instanceof Error ? err.message : 'Failed stopping turn';
      if (msg.toLowerCase().includes('no longer active') || msg.toLowerCase().includes('unavailable')) {
        setActiveTurnId('');
        setPendingTurn(false);
        setTurnStartedAt(0);
        setRunningThreadIds((prev) => removeThreadId(prev, activeThreadId));
      } else {
        pushToast(msg, true);
      }
    }
  }, [
    activeThreadId,
    activeTurnId,
    activeWorkspace,
    clientRef,
    pendingInterruptRef,
    pendingTurn,
    pushToast,
    setActiveTurnId,
    setPendingTurn,
    setRunningThreadIds,
    setStoppingTurn,
    setTurnStartedAt,
    stoppingTurn,
  ]);

  const changeMode = useCallback(
    async (nextMode: string) => {
      if (activeThreadId && (activeTurnId || pendingTurn)) {
        pushToast(t.midTurnModeGuard, true);
        return;
      }
      if (!activeThreadId) {
        setHomeMode(nextMode);
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const ag = agents.find((a) => a.id === activeAgent);
      const modeModel = activeModel || models.find((m) => m.isDefault)?.id || models[0]?.id || '';
      if (!ag?.capabilities.includes('session_options') && !modeModel) {
        pushToast('Model must be loaded before switching mode', true);
        return;
      }
      const prevMode = activeMode;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      setActiveMode(nextMode);
      try {
        if (ag?.capabilities.includes('session_options')) {
          const res = await c.call<Record<string, unknown>>('threads/options/set', {
            thread_id: reqThread,
            workspace: activeWorkspace,
            id: 'mode',
            value: nextMode,
          });
          if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
          applyParsedOptions(parseSessionOptions(res));
        } else {
          const modeParams = {
            thread_id: reqThread,
            workspace: activeWorkspace,
            mode: nextMode,
            model: modeModel,
            ...(activeEffort ? { effort: activeEffort } : {}),
          };
          try {
            await c.call('threads/mode', modeParams);
          } catch (firstErr) {
            const firstMsg = firstErr instanceof Error ? firstErr.message : '';
            if (!isThreadUnloadedError(firstMsg)) throw firstErr;
            await c.call('threads/resume', { thread_id: reqThread, workspace: activeWorkspace });
            if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
            await c.call('threads/mode', modeParams);
          }
        }
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        setActiveMode(prevMode);
        const errMsg = err instanceof Error ? err.message : 'Failed changing mode';
        if (isTakeoverError(errMsg) && agentSupportsTakeover(agents, activeAgent)) {
          setTakeoverPrompt({ threadId: reqThread, agent: activeAgent, workspace: activeWorkspace, reason: errMsg });
        }
        pushToast(errMsg, true);
      }
    },
    [
      activeAgent,
      activeEffort,
      activeMode,
      activeModel,
      activeThreadId,
      activeThreadRef,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      clientRef,
      models,
      openGenRef,
      pendingTurn,
      pushToast,
      setActiveMode,
      setHomeMode,
      setTakeoverPrompt,
      t.midTurnModeGuard,
    ],
  );

  const changeModel = useCallback(
    async (nextModel: string) => {
      if (!activeThreadId) {
        selectHomeModel(nextModel);
        return;
      }
      const ag = agents.find((a) => a.id === activeAgent);
      const supportsSessionOpts = ag?.capabilities.includes('session_options') ?? false;
      if (!supportsSessionOpts && (activeTurnId || pendingTurn) && !ag?.capabilities.includes('turn_model_override')) {
        pushToast(t.midTurnModeGuard, true);
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const prevModel = activeModel;
      setActiveModel(nextModel);
      if (!supportsSessionOpts) {
        const modelObj = models.find((m) => m.id === nextModel);
        const supp = modelObj?.supportedEfforts ?? [];
        setActiveEffort((cur) => {
          if (supp.length === 0) return '';
          if (cur && supp.some((e) => e.value === cur)) return cur;
          return modelObj?.defaultEffort || supp[0]?.value || '';
        });
        return;
      }
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: 'model',
          value: nextModel,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        applyParsedOptions(parseSessionOptions(res));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        setActiveModel(prevModel);
        pushToast(err instanceof Error ? err.message : 'Failed changing model', true);
      }
    },
    [
      activeAgent,
      activeModel,
      activeThreadId,
      activeThreadRef,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      clientRef,
      models,
      openGenRef,
      pendingTurn,
      pushToast,
      selectHomeModel,
      setActiveEffort,
      setActiveModel,
      t.midTurnModeGuard,
    ],
  );

  const changeEffort = useCallback(
    async (nextEffort: string) => {
      if (!activeThreadId) {
        setHomeEffort(nextEffort);
        return;
      }
      const ag = agents.find((a) => a.id === activeAgent);
      const supportsSessionOpts = ag?.capabilities.includes('session_options') ?? false;
      const prevEffort = activeEffort;
      setActiveEffort(nextEffort);
      if (!supportsSessionOpts) {
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: 'thought_level',
          value: nextEffort,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        applyParsedOptions(parseSessionOptions(res));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        setActiveEffort(prevEffort);
        pushToast(err instanceof Error ? err.message : 'Failed changing thinking effort', true);
      }
    },
    [
      activeAgent,
      activeEffort,
      activeThreadId,
      activeThreadRef,
      activeWorkspace,
      agents,
      applyParsedOptions,
      clientRef,
      openGenRef,
      pushToast,
      setActiveEffort,
      setHomeEffort,
    ],
  );

  const changeModelAndEffort = useCallback(
    async (nextModel: string, nextEffort: string) => {
      if (!activeThreadId) {
        if (selectHomeModelAndEffort) {
          selectHomeModelAndEffort(nextModel, nextEffort);
        } else {
          setHomeModel(nextModel);
          setHomeEffort(nextEffort);
        }
        return;
      }
      const ag = agents.find((a) => a.id === activeAgent);
      const supportsSessionOpts = ag?.capabilities.includes('session_options') ?? false;
      if (!supportsSessionOpts) {
        if ((activeTurnId || pendingTurn) && !ag?.capabilities.includes('turn_model_override')) {
          pushToast(t.midTurnModeGuard, true);
          return;
        }
        setActiveModel(nextModel);
        setActiveEffort(nextEffort);
        return;
      }
      if (nextModel === activeModel) {
        await changeEffort(nextEffort);
        return;
      }
      const c = clientRef.current;
      if (!c) return;
      const prevModel = activeModel;
      const prevEffort = activeEffort;
      setActiveModel(nextModel);
      if (nextEffort) {
        setActiveEffort(nextEffort);
      }
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      let modelApplied = false;
      let postModelEffort = prevEffort;
      try {
        const modelRes = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: 'model',
          value: nextModel,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        const parsedAfterModel = parseSessionOptions(modelRes);
        applyParsedOptions(parsedAfterModel);
        modelApplied = true;
        postModelEffort = parsedAfterModel.sessionOptions.length > 0 ? parsedAfterModel.thoughtLevel : prevEffort;

        if (
          nextEffort &&
          parsedAfterModel.thoughtOptions.some((o) => o.value === nextEffort) &&
          parsedAfterModel.thoughtLevel !== nextEffort
        ) {
          const effRes = await c.call<Record<string, unknown>>('threads/options/set', {
            thread_id: reqThread,
            workspace: activeWorkspace,
            id: 'thought_level',
            value: nextEffort,
          });
          if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
          applyParsedOptions(parseSessionOptions(effRes));
        }
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        if (!modelApplied) {
          setActiveModel(prevModel);
          setActiveEffort(prevEffort);
        } else {
          setActiveEffort(postModelEffort);
        }
        pushToast(err instanceof Error ? err.message : 'Failed updating model & effort', true);
      }
    },
    [
      activeAgent,
      activeEffort,
      activeModel,
      activeThreadId,
      activeThreadRef,
      activeTurnId,
      activeWorkspace,
      agents,
      applyParsedOptions,
      changeEffort,
      clientRef,
      openGenRef,
      pendingTurn,
      pushToast,
      setActiveEffort,
      setActiveModel,
      setHomeEffort,
      setHomeModel,
      selectHomeModelAndEffort,
      t.midTurnModeGuard,
    ],
  );

  const changeOption = useCallback(
    async (optionId: string, value: string) => {
      const c = clientRef.current;
      if (!c || !activeThreadId) return;
      if ((activeTurnId || pendingTurn) && optionId !== 'model' && optionId !== 'thought_level') {
        pushToast(t.midTurnModeGuard, true);
        return;
      }
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const res = await c.call<Record<string, unknown>>('threads/options/set', {
          thread_id: reqThread,
          workspace: activeWorkspace,
          id: optionId,
          value,
        });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        applyParsedOptions(parseSessionOptions(res));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        pushToast(err instanceof Error ? err.message : `Failed setting ${optionId}`, true);
      }
    },
    [
      activeThreadId,
      activeThreadRef,
      activeTurnId,
      activeWorkspace,
      applyParsedOptions,
      clientRef,
      openGenRef,
      pendingTurn,
      pushToast,
      t.midTurnModeGuard,
    ],
  );

  const loadPermissionProfiles = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !activeThreadId) return;
    const gen = openGenRef.current;
    const reqThread = activeThreadId;
    try {
      const permParams = {
        thread_id: reqThread,
        workspace: activeWorkspace,
      };
      let res: Record<string, unknown>;
      try {
        res = await c.call<Record<string, unknown>>('threads/permissions', permParams);
      } catch (firstErr) {
        const firstMsg = firstErr instanceof Error ? firstErr.message : '';
        if (!isThreadUnloadedError(firstMsg)) throw firstErr;
        await c.call('threads/resume', { thread_id: reqThread, workspace: activeWorkspace });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        res = await c.call<Record<string, unknown>>('threads/permissions', permParams);
      }
      if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
      const parsed = parseSessionPermissions(res);
      setPermissionState((prev) => ({
        profile: parsed.profile || prev?.profile,
        sandbox: parsed.sandbox || prev?.sandbox,
        approvalPolicy: parsed.approvalPolicy || prev?.approvalPolicy,
        approvalsReviewer: parsed.approvalsReviewer || prev?.approvalsReviewer,
        profiles: parsed.profiles.length > 0 ? parsed.profiles : (prev?.profiles ?? []),
      }));
    } catch (err) {
      if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
      pushToast(err instanceof Error ? err.message : 'Failed loading permissions', true);
    }
  }, [activeThreadId, activeThreadRef, activeWorkspace, clientRef, openGenRef, pushToast, setPermissionState]);

  const changePermissionProfile = useCallback(
    async (profileId: string) => {
      const c = clientRef.current;
      if (!c || !activeThreadId) return;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      try {
        const permParams = {
          thread_id: reqThread,
          workspace: activeWorkspace,
          profile: profileId,
        };
        let res: Record<string, unknown>;
        try {
          res = await c.call<Record<string, unknown>>('threads/permissions', permParams);
        } catch (firstErr) {
          const firstMsg = firstErr instanceof Error ? firstErr.message : '';
          if (!isThreadUnloadedError(firstMsg)) throw firstErr;
          await c.call('threads/resume', { thread_id: reqThread, workspace: activeWorkspace });
          if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
          res = await c.call<Record<string, unknown>>('threads/permissions', permParams);
        }
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        const parsed = parseSessionPermissions(res);
        setPermissionState((prev) => ({
          profile: parsed.profile || profileId,
          sandbox: parsed.sandbox || prev?.sandbox,
          approvalPolicy: parsed.approvalPolicy || prev?.approvalPolicy,
          approvalsReviewer: parsed.approvalsReviewer || prev?.approvalsReviewer,
          profiles: parsed.profiles.length > 0 ? parsed.profiles : (prev?.profiles ?? []),
        }));
      } catch (err) {
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        pushToast(err instanceof Error ? err.message : 'Failed applying permission profile', true);
      }
    },
    [activeThreadId, activeThreadRef, activeWorkspace, clientRef, openGenRef, pushToast, setPermissionState],
  );

  const refreshUsage = useCallback(async () => {
    const c = clientRef.current;
    if (!c || !activeThreadId) return;
    const gen = openGenRef.current;
    const reqThread = activeThreadId;
    setLoadingUsage(true);
    try {
      const statusParams = {
        thread_id: reqThread,
        workspace: activeWorkspace,
      };
      let st: Record<string, unknown>;
      try {
        st = await c.call<Record<string, unknown>>('threads/status', statusParams);
      } catch (firstErr) {
        const firstMsg = firstErr instanceof Error ? firstErr.message : '';
        if (!isThreadUnloadedError(firstMsg)) throw firstErr;
        await c.call('threads/resume', { thread_id: reqThread, workspace: activeWorkspace });
        if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
        st = await c.call<Record<string, unknown>>('threads/status', statusParams);
      }
      if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return;
      const parsed = parseThreadStatus(st);
      if (parsed.usage) setUsage(parsed.usage);
      if (parsed.effort) setActiveEffort(parsed.effort);
      if (parsed.modeOptions.length > 0) setModeOptions(parsed.modeOptions);
    } catch {
      // Non-fatal
    } finally {
      if (gen === openGenRef.current && reqThread === activeThreadRef.current) {
        setLoadingUsage(false);
      }
    }
  }, [activeThreadId, activeThreadRef, activeWorkspace, clientRef, openGenRef, setActiveEffort, setLoadingUsage, setModeOptions, setUsage]);

  const loadOlderHistory = useCallback(
    async (cursorOverride?: string): Promise<{ messages: ChatMessage[]; nextCursor: string | null } | null> => {
      const c = clientRef.current;
      const cursor = cursorOverride ?? historyCursor;
      if (!c || !activeThreadId || !cursor || loadingOlderRef?.current) return null;
      const gen = openGenRef.current;
      const reqThread = activeThreadId;
      if (loadingOlderRef) loadingOlderRef.current = true;
      setLoadingOlder?.(true);
      try {
        const maxPages = cursorOverride ? 1 : 8;
        const seenCursors = new Set<string>();
        let nextCursor: string | null = cursor;
        let accumulatedOlder: ChatMessage[] = [];
        let accumulatedSubagents: SubagentItem[] = [];
        for (let page = 0; page < maxPages && nextCursor && !seenCursors.has(nextCursor); page += 1) {
          const reqCursor: string = nextCursor;
          seenCursors.add(reqCursor);
          const useCompact = Boolean(compactHistoryRef?.current);
          const readParams: Record<string, unknown> = {
            thread_id: reqThread,
            workspace: activeWorkspace,
            include_turns: true,
            cursor: reqCursor,
            limit: useCompact ? 25 : 50,
          };
          if (useCompact) readParams.view = 'compact';
          const res: Record<string, unknown> = await c.call<Record<string, unknown>>('threads/read', readParams);
          if (gen !== openGenRef.current || reqThread !== activeThreadRef.current) return null;
          const older = settleHistoricalRunningTools(decodeHistoryMessages(res.messages), false);
          if (older.length > 0) {
            accumulatedOlder = mergeOlderHistoryMessages(older, accumulatedOlder);
          }
          const olderSubagents = extractSubagentsFromHistory(res.messages, '', true);
          if (olderSubagents.length > 0) {
            accumulatedSubagents = mergeOlderSubagents(olderSubagents, accumulatedSubagents);
          }
          const candidateCursor: string | null =
            typeof res.next_cursor === 'string' && res.next_cursor ? res.next_cursor : null;
          nextCursor = candidateCursor && candidateCursor !== reqCursor ? candidateCursor : null;
          if (cursorOverride || hasVisibleConversationMessages(accumulatedOlder)) break;
        }
        if (accumulatedOlder.length > 0) {
          setMessages((prev) => mergeOlderHistoryMessages(accumulatedOlder, prev));
        }
        if (accumulatedSubagents.length > 0) {
          setSubagents?.((prev) => mergeOlderSubagents(accumulatedSubagents, prev));
        }
        setHistoryCursor(nextCursor);
        return { messages: accumulatedOlder, nextCursor };
      } catch (err) {
        if (gen === openGenRef.current && reqThread === activeThreadRef.current) {
          pushToast(err instanceof Error ? err.message : 'Failed loading older messages', true);
        }
        return null;
      } finally {
        if (gen === openGenRef.current && reqThread === activeThreadRef.current) {
          if (loadingOlderRef) loadingOlderRef.current = false;
          setLoadingOlder?.(false);
        }
      }
    },
    [
    activeThreadId,
    activeThreadRef,
    activeWorkspace,
    clientRef,
    historyCursor,
    loadingOlderRef,
    openGenRef,
    pushToast,
    setHistoryCursor,
    setLoadingOlder,
    setMessages,
    setSubagents,
  ]);

  const forkFromMessage = useCallback(
    async (messageId: string): Promise<string> => {
      const cleanMessageId = messageId.trim();
      const c = clientRef.current;
      if (
        !c ||
        !connected ||
        !activeThreadId ||
        !cleanMessageId ||
        loadingThread ||
        pendingTurn ||
        stoppingTurn ||
        Boolean(activeTurnId) ||
        forkingRef.current
      ) {
        return '';
      }
      forkingRef.current = true;
      try {
        const params: Record<string, unknown> = {
          thread_id: activeThreadId,
          ...(activeWorkspace ? { workspace: activeWorkspace } : {}),
          message_id: cleanMessageId,
        };
        const res = await c.call<Record<string, unknown>>('threads/fork', params);
        const th = (res?.thread && typeof res.thread === 'object' ? res.thread : {}) as Record<string, unknown>;
        const forkedId = String(th.id || res?.id || '').trim();
        if (!forkedId) {
          pushToast(t.forkFailed, true);
          return '';
        }
        const forkedWorkspace = (typeof th.workspace === 'string' && th.workspace.trim()) || activeWorkspace;
        if (refreshCatalogueAndSessions) {
          void refreshCatalogueAndSessions(c);
        } else {
          scheduleSessionsRefresh(c);
        }
        if (openThread) {
          await openThread(forkedId, { agent: activeAgent, workspace: forkedWorkspace });
        }
        pushToast(t.forkedConversationToast);
        return forkedId;
      } catch (err) {
        pushToast(err instanceof Error ? err.message : t.forkFailed, true);
        return '';
      } finally {
        forkingRef.current = false;
      }
    },
    [
      activeAgent,
      activeThreadId,
      activeTurnId,
      activeWorkspace,
      clientRef,
      connected,
      loadingThread,
      openThread,
      pendingTurn,
      pushToast,
      refreshCatalogueAndSessions,
      scheduleSessionsRefresh,
      stoppingTurn,
      t.forkFailed,
      t.forkedConversationToast,
    ],
  );

  return {
    sendTurnPayload,
    sendPrompt,
    sendStructuredParts,
    sendQuickPrompt,
    interruptTurn,
    changeMode,
    changeModel,
    changeEffort,
    changeModelAndEffort,
    changeOption,
    loadPermissionProfiles,
    changePermissionProfile,
    refreshUsage,
    loadOlderHistory,
    forkFromMessage,
  };
}
