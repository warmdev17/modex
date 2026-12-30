import { useCallback, useEffect, useRef, useState } from 'react';
import {
  classifyCommandTool,
  decodeHistoryMessages,
  hasVisibleConversationMessages,
  isSubagentOrInternalEvent,
  isSummaryAgentActivityId,
  mergeOlderHistoryMessages,
  normalizeAgentActivityId,
  normalizeToolStatus,
  parseAttachments,
  resolveAgentActivityStatus,
  sanitizeSingleLine,
  sanitizeUiText,
  settleHistoricalRunningTools,
} from '../lib/parsers';
import type {
  AgentInfo,
  AttachmentItem,
  ChatMessage,
  SessionItem,
  ToolEvent,
} from '../lib/types';
import type { HubEventMsg, ModexWSClient } from '../lib/wsClient';
import { isThreadNotLoaded, isThreadUnloadedError } from './storeHelpers';

export const SPLIT_PANE_RATIO_STORAGE_KEY = 'modex.desktop.splitPane.ratio.v1';
export const SPLIT_RATIO_KEY = SPLIT_PANE_RATIO_STORAGE_KEY;
export const SPLIT_PANE_MIN_RATIO = 0.3;
export const SPLIT_PANE_MAX_RATIO = 0.7;
const DEFAULT_SPLIT_RATIO = 0.5;
const MAX_BACKFILL_PAGES = 7;

export function clampSplitRatio(val: number): number {
  if (!Number.isFinite(val)) return DEFAULT_SPLIT_RATIO;
  return Math.max(SPLIT_PANE_MIN_RATIO, Math.min(SPLIT_PANE_MAX_RATIO, val));
}

export function loadSplitRatio(): number {
  try {
    const raw = localStorage.getItem(SPLIT_PANE_RATIO_STORAGE_KEY);
    if (!raw) return DEFAULT_SPLIT_RATIO;
    return clampSplitRatio(Number.parseFloat(raw));
  } catch {
    return DEFAULT_SPLIT_RATIO;
  }
}

function saveSplitRatio(ratio: number): void {
  try {
    localStorage.setItem(SPLIT_PANE_RATIO_STORAGE_KEY, clampSplitRatio(ratio).toFixed(4));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export interface SecondaryPaneOpenOpts {
  agent?: string;
  workspace?: string;
}

export interface UseSecondaryPaneOptions {
  agents?: AgentInfo[];
  compactHistory?: boolean;
  onToast?: (msg: string, isError?: boolean) => void;
}

export interface SecondaryPaneState {
  open: boolean;
  threadId: string;
  agent: string;
  workspace: string;
  model: string;
  effort: string;
  ratio: number;
  setRatio: (next: number) => void;
  messages: ChatMessage[];
  loading: boolean;
  loadingOlder: boolean;
  historyCursor: string | null;
  activeTurnId: string;
  pendingTurn: boolean;
  stopping: boolean;
  draft: string;
  setDraft: (next: string | ((prev: string) => string)) => void;
  error: string;
  openEmpty: () => void;
  toggleOpen: (fallbackThreadId?: string) => void;
  openThread: (id: string, opts?: SecondaryPaneOpenOpts) => Promise<void>;
  close: () => void;
  swapWithPrimary: (
    primaryId: string,
    openPrimary: (id: string, opts?: SecondaryPaneOpenOpts) => Promise<void> | void,
    primaryMeta?: SecondaryPaneOpenOpts,
  ) => Promise<void>;
  send: (textOverride?: string) => Promise<boolean>;
  interrupt: () => Promise<void>;
  loadOlder: () => Promise<void>;
}

function extractNativeMessageId(obj: Record<string, unknown>): string {
  const raw = obj.nativeMessageId ?? obj.native_message_id;
  return typeof raw === 'string' ? raw.trim() : '';
}

export function useSecondaryPane(
  client: ModexWSClient | null,
  sessions: SessionItem[],
  options?: UseSecondaryPaneOptions,
): SecondaryPaneState {
  const compactHistoryRef = useRef(Boolean(options?.compactHistory));
  compactHistoryRef.current = Boolean(options?.compactHistory);
  const [open, setOpen] = useState(false);
  const [threadId, setThreadId] = useState('');
  const [agent, setAgent] = useState('');
  const [workspace, setWorkspace] = useState('');
  const [model, setModel] = useState('');
  const [effort, setEffort] = useState('');
  const [ratio, setRatioState] = useState<number>(loadSplitRatio);
  const [messages, setMessages] = useState<ChatMessage[]>([]);
  const [loading, setLoading] = useState(false);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [historyCursor, setHistoryCursor] = useState<string | null>(null);
  const [activeTurnId, setActiveTurnId] = useState('');
  const [pendingTurn, setPendingTurn] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [draft, setDraftState] = useState('');
  const [error, setError] = useState('');

  const clientRef = useRef<ModexWSClient | null>(client);
  clientRef.current = client;
  const sessionsRef = useRef<SessionItem[]>(sessions);
  sessionsRef.current = sessions;
  const agentsRef = useRef<AgentInfo[]>(options?.agents ?? []);
  agentsRef.current = options?.agents ?? [];
  const onToastRef = useRef(options?.onToast);
  onToastRef.current = options?.onToast;

  const secondaryThreadIdRef = useRef('');
  secondaryThreadIdRef.current = threadId;
  const agentRef = useRef('');
  agentRef.current = agent;
  const workspaceRef = useRef('');
  workspaceRef.current = workspace;
  const modelRef = useRef('');
  modelRef.current = model;
  const effortRef = useRef('');
  effortRef.current = effort;
  const activeTurnIdRef = useRef('');
  activeTurnIdRef.current = activeTurnId;
  const pendingTurnRef = useRef(false);
  pendingTurnRef.current = pendingTurn;
  const stoppingRef = useRef(false);
  stoppingRef.current = stopping;
  const draftRef = useRef('');
  draftRef.current = draft;
  const historyCursorRef = useRef<string | null>(null);
  historyCursorRef.current = historyCursor;

  const genRef = useRef(0);
  const loadingOlderRef = useRef(false);
  const pendingInterruptRef = useRef(false);

  const setRatio = useCallback((next: number) => {
    const clamped = clampSplitRatio(next);
    setRatioState(clamped);
    saveSplitRatio(clamped);
  }, []);

  const setDraft = useCallback((next: string | ((prev: string) => string)) => {
    setDraftState((prev) => (typeof next === 'function' ? next(prev) : next));
  }, []);

  const clearThreadState = useCallback(() => {
    secondaryThreadIdRef.current = '';
    loadingOlderRef.current = false;
    pendingInterruptRef.current = false;
    setThreadId('');
    setAgent('');
    setWorkspace('');
    setModel('');
    setEffort('');
    setMessages([]);
    setLoading(false);
    setLoadingOlder(false);
    setHistoryCursor(null);
    setActiveTurnId('');
    setPendingTurn(false);
    setStopping(false);
    setDraftState('');
    setError('');
  }, []);

  const close = useCallback(() => {
    genRef.current += 1;
    setOpen(false);
    clearThreadState();
  }, [clearThreadState]);

  const openEmpty = useCallback(() => {
    genRef.current += 1;
    clearThreadState();
    setOpen(true);
  }, [clearThreadState]);

  const openThread = useCallback(async (id: string, opts?: SecondaryPaneOpenOpts) => {
    const cleanId = id.trim();
    const gen = ++genRef.current;
    setOpen(true);

    if (!cleanId) {
      clearThreadState();
      return;
    }

    const c = clientRef.current;
    const sess = sessionsRef.current.find((s) => s.id === cleanId);
    const nextAgent = opts?.agent || sess?.agent || '';
    const nextWs = opts?.workspace || sess?.workspace || '';

    secondaryThreadIdRef.current = cleanId;
    loadingOlderRef.current = false;
    pendingInterruptRef.current = false;

    setThreadId(cleanId);
    setAgent(nextAgent);
    setWorkspace(nextWs);
    setModel('');
    setEffort('');
    setMessages([]);
    setHistoryCursor(null);
    setActiveTurnId('');
    setPendingTurn(false);
    setStopping(false);
    setDraftState('');
    setError('');

    if (!c) {
      setLoading(false);
      setError('Not connected to Modex bridge');
      return;
    }

    setLoading(true);
    try {
      const useCompact = compactHistoryRef.current;
      const readParams: Record<string, unknown> = {
        thread_id: cleanId,
        workspace: nextWs,
        include_turns: true,
        limit: useCompact ? 25 : 50,
      };
      if (useCompact) readParams.view = 'compact';
      const readRes = await c.call<Record<string, unknown>>('threads/read', readParams);
      if (gen !== genRef.current || secondaryThreadIdRef.current !== cleanId) return;

      const rawTurnId = typeof readRes.active_turn_id === 'string' ? readRes.active_turn_id.trim() : '';
      const isActiveTurn = Boolean(rawTurnId) || readRes.active_turn === true;
      const turnId = rawTurnId || (isActiveTurn ? 'active' : '');

      let decoded = settleHistoricalRunningTools(decodeHistoryMessages(readRes.messages), isActiveTurn);
      let nextCursor = typeof readRes.next_cursor === 'string' && readRes.next_cursor ? readRes.next_cursor : null;

      if (!hasVisibleConversationMessages(decoded) && nextCursor) {
        const seenCursors = new Set<string>();
        for (let page = 0; page < MAX_BACKFILL_PAGES && nextCursor && !seenCursors.has(nextCursor); page += 1) {
          const reqCursor: string = nextCursor;
          seenCursors.add(reqCursor);
          const olderParams: Record<string, unknown> = {
            thread_id: cleanId,
            workspace: nextWs,
            include_turns: true,
            cursor: reqCursor,
            limit: useCompact ? 25 : 50,
          };
          if (useCompact) olderParams.view = 'compact';
          const olderRes: Record<string, unknown> | null = await c
            .call<Record<string, unknown>>('threads/read', olderParams)
            .catch(() => null);
          if (!olderRes || gen !== genRef.current || secondaryThreadIdRef.current !== cleanId) return;
          const older = settleHistoricalRunningTools(decodeHistoryMessages(olderRes.messages), false);
          if (older.length > 0) {
            decoded = mergeOlderHistoryMessages(older, decoded);
          }
          const candidateCursor: string | null =
            typeof olderRes.next_cursor === 'string' && olderRes.next_cursor ? olderRes.next_cursor : null;
          nextCursor = candidateCursor && candidateCursor !== reqCursor ? candidateCursor : null;
          if (hasVisibleConversationMessages(decoded)) break;
        }
      }

      if (gen !== genRef.current || secondaryThreadIdRef.current !== cleanId) return;

      const threadObj = (readRes.thread && typeof readRes.thread === 'object'
        ? readRes.thread
        : {}) as Record<string, unknown>;
      const resolvedAgent = (typeof threadObj.agent === 'string' && threadObj.agent) || nextAgent;
      const resolvedWs = (typeof threadObj.workspace === 'string' && threadObj.workspace) || nextWs;
      const resolvedModel =
        (typeof readRes.model === 'string' && readRes.model) ||
        (typeof threadObj.model === 'string' ? threadObj.model : '');
      const resolvedEffort =
        (typeof readRes.effort === 'string' && readRes.effort) ||
        (typeof threadObj.effort === 'string' ? threadObj.effort : '');

      setAgent(resolvedAgent);
      setWorkspace(resolvedWs);
      setModel(resolvedModel);
      setEffort(resolvedEffort);
      setMessages(decoded);
      setHistoryCursor(nextCursor);
      setActiveTurnId(turnId);
      setLoading(false);

      if (isThreadNotLoaded(threadObj)) {
        void c
          .call<Record<string, unknown>>('threads/resume', {
            thread_id: cleanId,
            workspace: resolvedWs,
          })
          .then((res) => {
            if (gen !== genRef.current || secondaryThreadIdRef.current !== cleanId) return;
            if (typeof res.model === 'string' && res.model) setModel(res.model);
            if (typeof res.effort === 'string' && res.effort) setEffort(res.effort);
          })
          .catch(() => undefined);
      }
    } catch (err) {
      if (gen !== genRef.current || secondaryThreadIdRef.current !== cleanId) return;
      const msg = err instanceof Error ? err.message : 'Failed to load session';
      setError(msg);
      setLoading(false);
    }
  }, [clearThreadState]);

  const toggleOpen = useCallback(
    (fallbackThreadId?: string) => {
      if (open) {
        close();
        return;
      }
      const nextId = fallbackThreadId?.trim() ?? '';
      if (nextId) {
        void openThread(nextId);
      } else {
        openEmpty();
      }
    },
    [close, open, openEmpty, openThread],
  );

  const loadOlder = useCallback(async () => {
    const c = clientRef.current;
    const tid = secondaryThreadIdRef.current;
    const cursor = historyCursorRef.current;
    if (!c || !tid || !cursor || loadingOlderRef.current) return;
    const gen = genRef.current;
    loadingOlderRef.current = true;
    setLoadingOlder(true);
    try {
      const useCompact = compactHistoryRef.current;
      const readParams: Record<string, unknown> = {
        thread_id: tid,
        workspace: workspaceRef.current,
        include_turns: true,
        cursor,
        limit: useCompact ? 25 : 50,
      };
      if (useCompact) readParams.view = 'compact';
      const res = await c.call<Record<string, unknown>>('threads/read', readParams);
      if (gen !== genRef.current || secondaryThreadIdRef.current !== tid) return;
      const older = settleHistoricalRunningTools(decodeHistoryMessages(res.messages), false);
      if (older.length > 0) {
        setMessages((prev) => mergeOlderHistoryMessages(older, prev));
      }
      const nextCursor =
        typeof res.next_cursor === 'string' && res.next_cursor && res.next_cursor !== cursor
          ? res.next_cursor
          : null;
      setHistoryCursor(nextCursor);
    } catch (err) {
      if (gen === genRef.current && secondaryThreadIdRef.current === tid) {
        setError(err instanceof Error ? err.message : 'Failed loading older messages');
      }
    } finally {
      if (gen === genRef.current && secondaryThreadIdRef.current === tid) {
        loadingOlderRef.current = false;
        setLoadingOlder(false);
      }
    }
  }, []);

  const send = useCallback(async (textOverride?: string): Promise<boolean> => {
    const c = clientRef.current;
    const tid = secondaryThreadIdRef.current;
    const text = (textOverride !== undefined ? textOverride : draftRef.current).trim();
    if (!c || !tid || !text || stoppingRef.current || pendingTurnRef.current) {
      return false;
    }

    const gen = genRef.current;
    const curAgent = agentRef.current;
    const curWs = workspaceRef.current;
    const curModel = modelRef.current;
    const curEffort = effortRef.current;
    const curTurnId = activeTurnIdRef.current;
    const agInfo = agentsRef.current.find((a) => a.id === curAgent);

    const params: Record<string, unknown> = {
      thread_id: tid,
      workspace: curWs,
      text,
    };

    if (curTurnId) {
      if (agInfo && !agInfo.capabilities.includes('steer')) {
        const msg = `${agInfo.label || curAgent || 'Agent'} turn is unavailable for steering`;
        setError(msg);
        onToastRef.current?.(msg, true);
        return false;
      }
      params.turn_id = curTurnId;
      try {
        await c.call('turn/steer', params);
        if (gen === genRef.current && secondaryThreadIdRef.current === tid) {
          setDraftState('');
          setError('');
        }
        return true;
      } catch (err) {
        if (gen === genRef.current && secondaryThreadIdRef.current === tid) {
          const msg = err instanceof Error ? err.message : 'Steer failed';
          setError(msg);
          onToastRef.current?.(msg, true);
        }
        return false;
      }
    }

    if (curModel && curAgent !== 'antigravity') params.model = curModel;
    if (curEffort && curAgent !== 'antigravity') params.effort = curEffort;

    const optMsgId = `sec-user-${Date.now()}`;
    pendingInterruptRef.current = false;
    setError('');
    setPendingTurn(true);
    setDraftState('');
    setMessages((prev) => [
      ...prev,
      { id: optMsgId, role: 'user', text, attachments: [], tools: [], createdAt: Date.now() },
    ]);

    try {
      let res: Record<string, unknown>;
      try {
        res = await c.call<Record<string, unknown>>('turn/start', params);
      } catch (firstErr) {
        const firstMsg = firstErr instanceof Error ? firstErr.message : '';
        if (!isThreadUnloadedError(firstMsg)) throw firstErr;
        await c.call('threads/resume', { thread_id: tid, workspace: curWs });
        if (gen !== genRef.current || secondaryThreadIdRef.current !== tid) return false;
        if (pendingInterruptRef.current) {
          pendingInterruptRef.current = false;
          setPendingTurn(false);
          setStopping(false);
          setMessages((prev) => prev.filter((m) => m.id !== optMsgId));
          setDraftState(text);
          return false;
        }
        res = await c.call<Record<string, unknown>>('turn/start', params);
      }

      if (gen !== genRef.current || secondaryThreadIdRef.current !== tid) return false;
      const tObj = (res.turn && typeof res.turn === 'object' ? res.turn : {}) as Record<string, unknown>;
      const turnId = typeof tObj.id === 'string' ? tObj.id.trim() : '';
      if (tObj.status === 'completed') {
        pendingInterruptRef.current = false;
        setActiveTurnId('');
        setPendingTurn(false);
        setStopping(false);
      } else if (turnId) {
        setActiveTurnId(turnId);
        setPendingTurn(false);
        if (pendingInterruptRef.current) {
          pendingInterruptRef.current = false;
          setStopping(true);
          void c
            .call('turn/interrupt', {
              thread_id: tid,
              workspace: curWs,
              turn_id: turnId,
            })
            .catch(() => {
              if (gen === genRef.current && secondaryThreadIdRef.current === tid) setStopping(false);
            });
        }
      } else {
        pendingInterruptRef.current = false;
        setPendingTurn(false);
        setStopping(false);
      }
      return true;
    } catch (err) {
      if (gen === genRef.current && secondaryThreadIdRef.current === tid) {
        pendingInterruptRef.current = false;
        setPendingTurn(false);
        setStopping(false);
        setMessages((prev) => prev.filter((m) => m.id !== optMsgId));
        setDraftState(text);
        const msg = err instanceof Error ? err.message : 'Failed to start turn';
        setError(msg);
        onToastRef.current?.(msg, true);
      }
      return false;
    }
  }, []);

  const interrupt = useCallback(async () => {
    const c = clientRef.current;
    const tid = secondaryThreadIdRef.current;
    const turnId = activeTurnIdRef.current;
    if (!c || !tid || (!turnId && !pendingTurnRef.current) || stoppingRef.current) return;
    const gen = genRef.current;
    setStopping(true);
    if (!turnId && pendingTurnRef.current) {
      pendingInterruptRef.current = true;
      return;
    }
    try {
      await c.call('turn/interrupt', {
        thread_id: tid,
        workspace: workspaceRef.current,
        turn_id: turnId,
      });
    } catch (err) {
      if (gen !== genRef.current || secondaryThreadIdRef.current !== tid) return;
      setStopping(false);
      const msg = err instanceof Error ? err.message : 'Failed stopping turn';
      if (msg.toLowerCase().includes('no longer active') || msg.toLowerCase().includes('unavailable')) {
        setActiveTurnId('');
        setPendingTurn(false);
      } else {
        setError(msg);
        onToastRef.current?.(msg, true);
      }
    }
  }, []);

  const swapWithPrimary = useCallback(
    async (
      primaryId: string,
      openPrimary: (id: string, opts?: SecondaryPaneOpenOpts) => Promise<void> | void,
      primaryMeta?: SecondaryPaneOpenOpts,
    ) => {
      const secId = secondaryThreadIdRef.current;
      if (!secId) return;
      const secAgent = agentRef.current;
      const secWs = workspaceRef.current;
      const cleanPrimary = primaryId.trim();

      if (cleanPrimary && cleanPrimary !== secId) {
        void openThread(cleanPrimary, primaryMeta);
      } else if (!cleanPrimary) {
        openEmpty();
      }
      await openPrimary(secId, { agent: secAgent, workspace: secWs });
    },
    [openEmpty, openThread],
  );

  // Strictly filtered event stream scoped solely to secondaryThreadIdRef.current.
  useEffect(() => {
    if (!client) return;
    const handleEvent = (ev: HubEventMsg) => {
      const secId = secondaryThreadIdRef.current;
      if (!secId) return;
      const p = ev.params;
      const evThread = String(p.thread_id ?? p.threadId ?? '').trim();
      if (!evThread || evThread !== secId) return;
      if (isSubagentOrInternalEvent(evThread, p)) return;

      switch (ev.event) {
        case 'turn/started': {
          const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
          const tid = String(turnObj.id ?? p.turnId ?? '').trim();
          setPendingTurn(false);
          setActiveTurnId(tid || 'active');
          if (pendingInterruptRef.current && tid) {
            pendingInterruptRef.current = false;
            setStopping(true);
            void client
              .call('turn/interrupt', {
                thread_id: secId,
                workspace: workspaceRef.current,
                turn_id: tid,
              })
              .catch(() => {
                if (secondaryThreadIdRef.current === secId) setStopping(false);
              });
          } else {
            setStopping(false);
          }
          break;
        }
        case 'thread/settings/updated': {
          const ts = (p.threadSettings && typeof p.threadSettings === 'object'
            ? p.threadSettings
            : {}) as Record<string, unknown>;
          if (typeof ts.model === 'string' && ts.model) setModel(ts.model);
          if (typeof ts.effort === 'string') setEffort(ts.effort);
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
                updated[idx] = {
                  ...tools[idx],
                  detail: nextDetail,
                  title: sanitizeSingleLine(nextDetail).slice(0, 240),
                };
                return updated;
              }
              return [
                ...tools,
                {
                  id: itemId,
                  kind: 'thought',
                  title: sanitizeSingleLine(delta).slice(0, 240),
                  detail: delta,
                  status: 'running',
                  startedAt: Date.now(),
                },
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
            const { kind, title } = classifyCommandTool(
              String(item.command ?? ''),
              Array.isArray(item.commandActions) ? item.commandActions : [],
            );
            tool = { id: normId, kind, title, status: 'running', startedAt: Date.now() };
          } else if (itemType === 'fileChange') {
            const ch = Array.isArray(item.changes) ? item.changes : [];
            const title =
              ch.map((c) => String((c as Record<string, unknown>).path ?? '')).filter(Boolean).join(', ') ||
              'file change';
            tool = { id: normId, kind: 'file', title: sanitizeSingleLine(title), status: 'running', startedAt: Date.now() };
          } else if (itemType === 'webSearch') {
            tool = {
              id: normId,
              kind: 'search',
              title: sanitizeSingleLine(String(item.query ?? 'web search')),
              status: 'running',
              startedAt: Date.now(),
            };
          } else if (itemType === 'agentActivity') {
            if (isSummaryAgentActivityId(normId)) break;
            const targets = Array.isArray(item.targets) ? (item.targets as Array<{ id?: string; label?: string }>) : [];
            normId = normalizeAgentActivityId(normId, targets);
            const labels = targets.map((tg) => sanitizeSingleLine(tg.label || tg.id || '')).filter(Boolean);
            const actionName = typeof item.action === 'string' ? item.action.trim() : '';
            const title =
              labels.length > 0
                ? actionName
                  ? `${actionName}: ${labels.join(', ')}`
                  : labels.join(', ')
                : actionName || 'agent activity';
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
              {
                id: `turn-${Date.now()}`,
                role: 'assistant',
                text: '',
                attachments: [],
                tools: [tool!],
                streaming: true,
                createdAt: Date.now(),
              },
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
            if (userText || msgAtts.length > 0) {
              setMessages((prev) => {
                const last = prev[prev.length - 1];
                if (
                  last &&
                  last.role === 'user' &&
                  last.text.trim() === userText &&
                  (userText !== '' || last.attachments.length === msgAtts.length)
                ) {
                  return prev;
                }
                return [
                  ...prev,
                  {
                    id: rawId || `sec-user-${Date.now()}`,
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
                    id: rawId || `sec-msg-${Date.now()}`,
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
          const targets = Array.isArray(item.targets)
            ? (item.targets as Array<{ id?: string; label?: string; status?: unknown }>)
            : undefined;
          const normId = itemType === 'agentActivity' ? normalizeAgentActivityId(rawId, targets) : rawId;
          if (itemType === 'agentActivity' && isSummaryAgentActivityId(rawId)) break;
          const ec = typeof item.exitCode === 'number' ? item.exitCode : null;
          const resolvedStatus =
            itemType === 'agentActivity'
              ? resolveAgentActivityStatus(item.status, item.action, targets ?? [])
              : normalizeToolStatus(item.status, ec);
          const status = resolvedStatus === 'failed' ? 'failed' : 'completed';
          setMessages((prev) =>
            prev.map((m) => {
              if (!m.tools.some((tool) => tool.id === normId)) return m;
              return {
                ...m,
                tools: m.tools.map((tool) =>
                  tool.id === normId
                    ? {
                        ...tool,
                        status,
                        exitCode: ec,
                        durationMs: tool.startedAt ? Date.now() - tool.startedAt : tool.durationMs,
                      }
                    : tool,
                ),
              };
            }),
          );
          break;
        }
        case 'turn/completed': {
          const turnObj = (p.turn && typeof p.turn === 'object' ? p.turn : {}) as Record<string, unknown>;
          const turnStatus = String(turnObj.status ?? '');
          pendingInterruptRef.current = false;
          setActiveTurnId('');
          setPendingTurn(false);
          setStopping(false);
          setMessages((prev) =>
            prev.map((m) => {
              if (m.role !== 'assistant' || !m.streaming) return m;
              const nowMs = Date.now();
              return {
                ...m,
                streaming: false,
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
          break;
        }
        case 'turn/failed':
        case 'thread/closed': {
          pendingInterruptRef.current = false;
          setActiveTurnId('');
          setPendingTurn(false);
          setStopping(false);
          break;
        }
        case 'error': {
          if (p.willRetry === false) {
            pendingInterruptRef.current = false;
            setActiveTurnId('');
            setPendingTurn(false);
            setStopping(false);
          }
          setError(sanitizeSingleLine(String(p.message ?? 'Runtime error')));
          break;
        }
      }
    };
    const unsubscribe = client.onEvent(handleEvent);
    return () => {
      unsubscribe();
    };
  }, [client]);

  useEffect(() => {
    return () => {
      genRef.current += 1;
    };
  }, []);

  return {
    open,
    threadId,
    agent,
    workspace,
    model,
    effort,
    ratio,
    setRatio,
    messages,
    loading,
    loadingOlder,
    historyCursor,
    activeTurnId,
    pendingTurn,
    stopping,
    draft,
    setDraft,
    error,
    openEmpty,
    toggleOpen,
    openThread,
    close,
    swapWithPrimary,
    send,
    interrupt,
    loadOlder,
  };
}
