import { useEffect, useMemo, useState } from 'react';
import { setTauriCloseToTray, updateTauriTrayState, type TrayRecentChat } from '../lib/tauriNative';
import type { SessionItem } from '../lib/types';

export const RECENT_CHATS_STORAGE_KEY = 'modex.desktop.recentChats.v1';
const MAX_STORED_RECENT_CHATS = 8;

export function loadStoredRecentChats(): TrayRecentChat[] {
  try {
    const raw = localStorage.getItem(RECENT_CHATS_STORAGE_KEY);
    if (!raw) return [];
    const parsed = JSON.parse(raw);
    if (!Array.isArray(parsed)) return [];
    const out: TrayRecentChat[] = [];
    for (const item of parsed.slice(0, MAX_STORED_RECENT_CHATS)) {
      if (!item || typeof item !== 'object') continue;
      const r = item as Record<string, unknown>;
      if (typeof r.thread_id !== 'string' || !r.thread_id.trim()) continue;
      out.push({
        host_id: typeof r.host_id === 'string' && r.host_id.trim() ? r.host_id : 'local',
        host_name: typeof r.host_name === 'string' && r.host_name.trim() ? r.host_name : 'This computer',
        thread_id: r.thread_id,
        title: typeof r.title === 'string' ? r.title : r.thread_id,
        agent: typeof r.agent === 'string' ? r.agent : '',
        workspace: typeof r.workspace === 'string' ? r.workspace : '',
        updated_at: typeof r.updated_at === 'number' ? r.updated_at : 0,
        running: false,
        unread: false,
      });
    }
    return out;
  } catch {
    return [];
  }
}

export function saveStoredRecentChats(items: TrayRecentChat[]): void {
  try {
    const bounded = items.slice(0, MAX_STORED_RECENT_CHATS).map((it) => ({
      ...it,
      running: false,
      unread: false,
    }));
    localStorage.setItem(RECENT_CHATS_STORAGE_KEY, JSON.stringify(bounded));
  } catch {
    // Ignore storage quota/unavailable errors.
  }
}

export function mergeTrayRecentChats(
  existing: TrayRecentChat[],
  hostId: string,
  hostName: string,
  unarchivedSessions: SessionItem[],
): TrayRecentChat[] {
  const cleanHost = (hostId || 'local').trim();
  const cleanHostName = (hostName || (cleanHost === 'local' ? 'This computer' : cleanHost)).trim();
  const byKey = new Map<string, TrayRecentChat>();
  for (const prev of existing) {
    if (!prev.thread_id) continue;
    byKey.set(`${prev.host_id}:${prev.thread_id}`, {
      ...prev,
      running: false,
      unread: false,
    });
  }
  for (const s of unarchivedSessions) {
    if (s.archived || !s.id) continue;
    byKey.set(`${cleanHost}:${s.id}`, {
      host_id: cleanHost,
      host_name: cleanHostName,
      thread_id: s.id,
      title: s.title || s.id,
      agent: s.agent || '',
      workspace: s.workspace || '',
      updated_at: s.updatedAt || 0,
      running: false,
      unread: false,
    });
  }
  return Array.from(byKey.values())
    .sort((a, b) => {
      if (b.updated_at !== a.updated_at) return b.updated_at - a.updated_at;
      return a.thread_id.localeCompare(b.thread_id);
    })
    .slice(0, MAX_STORED_RECENT_CHATS);
}

export { mergeTrayRecentChats as mergeRecentChatsCache };

export interface UseTrayRecentChatsDeps {
  activeHostId: string;
  activeHostName: string;
  sessions: SessionItem[];
  showArchived: boolean;
  bootstrapSyncedRef: React.MutableRefObject<boolean>;
  runningThreadIds: Set<string>;
  unreadThreadIds: Set<string>;
  waitingCount: number;
  closeToTray: boolean;
}

export function useTrayRecentChats({
  activeHostId,
  activeHostName,
  sessions,
  showArchived,
  bootstrapSyncedRef,
  runningThreadIds,
  unreadThreadIds,
  waitingCount,
  closeToTray,
}: UseTrayRecentChatsDeps) {
  const [recentChatsCache, setRecentChatsCache] = useState<TrayRecentChat[]>(loadStoredRecentChats);

  useEffect(() => {
    if (showArchived || !bootstrapSyncedRef.current) return;
    setRecentChatsCache((prev) => {
      const next = mergeTrayRecentChats(prev, activeHostId, activeHostName, sessions);
      saveStoredRecentChats(next);
      return next;
    });
  }, [activeHostId, activeHostName, bootstrapSyncedRef, sessions, showArchived]);

  const recentChats = useMemo<TrayRecentChat[]>(() => {
    return recentChatsCache.map((item) => ({
      ...item,
      running: item.host_id === activeHostId && runningThreadIds.has(item.thread_id),
      unread: item.host_id === activeHostId && unreadThreadIds.has(item.thread_id),
    }));
  }, [activeHostId, recentChatsCache, runningThreadIds, unreadThreadIds]);

  useEffect(() => {
    void setTauriCloseToTray(closeToTray);
  }, [closeToTray]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void updateTauriTrayState({
        recent_chats: recentChats.slice(0, 3),
        unread_count: unreadThreadIds.size,
        waiting_count: waitingCount,
        running_count: runningThreadIds.size,
      });
    }, 200);
    return () => window.clearTimeout(timer);
  }, [recentChats, runningThreadIds.size, unreadThreadIds.size, waitingCount]);

  return { recentChats };
}
