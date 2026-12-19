import type { AgentInfo, ModelInfo, SessionItem } from '../lib/types';

export function isTakeoverError(msg: string): boolean {
  return /active_writer|session_not_owned|session_busy/i.test(msg);
}

export function isThreadUnloadedError(msg: string): boolean {
  return /session_not_owned|thread_not_found/i.test(msg);
}

export function isThreadNotLoaded(threadObj: Record<string, unknown>): boolean {
  const st = threadObj.status;
  if (st === 'notLoaded') return true;
  return Boolean(st) && typeof st === 'object' && (st as Record<string, unknown>).type === 'notLoaded';
}

export function agentSupportsTakeover(agentsList: AgentInfo[], agentId: string): boolean {
  const ag = agentsList.find((a) => a.id === agentId);
  if (!ag) return agentId === 'codex';
  return ag.capabilities.includes('takeover');
}

export function applyThreadsUpdatedToSessionList(
  prev: SessionItem[],
  ev: { action: string; threadId: string; title: string; deletedThreads: string[] },
  showingArchived: boolean,
): SessionItem[] {
  if (ev.action === 'renamed' && ev.threadId && ev.title) {
    return prev.map((s) => (s.id === ev.threadId ? { ...s, title: ev.title } : s));
  }
  if (ev.action === 'deleted') {
    return prev.filter((s) => s.id !== ev.threadId);
  }
  if (ev.action === 'archived' && !showingArchived) {
    return prev.filter((s) => s.id !== ev.threadId);
  }
  if (ev.action === 'unarchived' && showingArchived) {
    return prev.filter((s) => s.id !== ev.threadId);
  }
  if (ev.action === 'project_deleted' && ev.deletedThreads.length > 0) {
    const doomed = new Set(ev.deletedThreads);
    return prev.filter((s) => !doomed.has(s.id));
  }
  return prev;
}

export function mergeModelMetadata(primary: ModelInfo[], fallback: ModelInfo[]): ModelInfo[] {
  if (primary.length === 0) return fallback;
  if (fallback.length === 0) return primary;
  const byId = new Map(fallback.map((m) => [m.id, m]));
  return primary.map((m) => {
    const fb = byId.get(m.id);
    if (!fb) return m;
    return {
      ...m,
      defaultEffort: m.defaultEffort || fb.defaultEffort,
      supportedEfforts: m.supportedEfforts && m.supportedEfforts.length > 0 ? m.supportedEfforts : fb.supportedEfforts,
    };
  });
}
