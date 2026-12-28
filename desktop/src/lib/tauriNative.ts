import { invoke } from '@tauri-apps/api/core';
import { listen } from '@tauri-apps/api/event';
import { open as openDialog } from '@tauri-apps/plugin-dialog';
import { isTauriRuntime } from './bridgeConfig';
import type { NotificationClickPayload } from './notifications';

const DEEP_LINK_EVENT = 'modex://deep-link';
const WINDOW_VISIBILITY_EVENT = 'modex://window-visibility';

export function subscribeWindowVisibility(handler: (hidden: boolean) => void): () => void {
  let disposed = false;
  const onDocVisibility = () => {
    if (!disposed) handler(document.hidden);
  };
  document.addEventListener('visibilitychange', onDocVisibility);

  let unlisten: (() => void) | null = null;
  if (isTauriRuntime()) {
    void listen<{ hidden?: boolean } | boolean>(WINDOW_VISIBILITY_EVENT, (ev) => {
      if (disposed) return;
      const payload = ev.payload;
      handler(Boolean(typeof payload === 'boolean' ? payload : payload?.hidden));
    })
      .then((fn) => {
        if (disposed) {
          fn();
        } else {
          unlisten = fn;
        }
      })
      .catch(() => undefined);
  }

  return () => {
    disposed = true;
    document.removeEventListener('visibilitychange', onDocVisibility);
    if (unlisten) {
      unlisten();
      unlisten = null;
    }
  };
}

export async function pickNativeDirectory(opts?: {
  title?: string;
  defaultPath?: string;
}): Promise<string | null> {
  if (!isTauriRuntime()) return null;
  const selected = await openDialog({
    directory: true,
    multiple: false,
    title: opts?.title,
    defaultPath: opts?.defaultPath || undefined,
  });
  return typeof selected === 'string' && selected.trim() ? selected : null;
}

export async function pickNativeFile(opts?: {
  title?: string;
  defaultPath?: string;
  filters?: Array<{ name: string; extensions: string[] }>;
}): Promise<string | null> {
  if (!isTauriRuntime()) return null;
  const selected = await openDialog({
    directory: false,
    multiple: false,
    title: opts?.title,
    defaultPath: opts?.defaultPath || undefined,
    filters: opts?.filters,
  });
  return typeof selected === 'string' && selected.trim() ? selected : null;
}

export function isExternalHttpUrl(rawUrl: string): boolean {
  try {
    const parsed = new URL(rawUrl);
    return parsed.protocol === 'http:' || parsed.protocol === 'https:';
  } catch {
    return false;
  }
}

export function safeBrowserUrl(raw?: string): string | undefined {
  const trimmed = (raw ?? '').trim();
  if (!trimmed) return undefined;
  try {
    const u = new URL(trimmed);
    if (u.username || u.password) return undefined;
    const host = u.hostname.toLowerCase().replace(/^\[|\]$/g, '');
    if (u.protocol === 'https:') return u.toString();
    if (u.protocol === 'http:' && (host === '127.0.0.1' || host === 'localhost' || host === '::1')) {
      return u.toString();
    }
    return undefined;
  } catch {
    return undefined;
  }
}

export async function openExternalUrl(rawUrl: string): Promise<boolean> {
  if (!isExternalHttpUrl(rawUrl)) {
    return false;
  }
  const safe = new URL(rawUrl).toString();
  if (isTauriRuntime()) {
    await invoke('open_external_url', { url: safe });
    return true;
  }
  if (typeof window !== 'undefined' && typeof window.open === 'function') {
    window.open(safe, '_blank', 'noopener,noreferrer');
    return true;
  }
  return false;
}

export interface TrayRecentChat {
  host_id: string;
  host_name: string;
  thread_id: string;
  title: string;
  agent: string;
  workspace: string;
  updated_at: number;
  running: boolean;
  unread: boolean;
}

export interface TrayStatePayload {
  recent_chats: TrayRecentChat[];
  unread_count: number;
  waiting_count: number;
  running_count: number;
}

export async function setTauriCloseToTray(enabled: boolean): Promise<void> {
  if (!isTauriRuntime()) return;
  try {
    await invoke('set_close_to_tray', { enabled });
  } catch {
    // Ignore on platforms/builds without tray support
  }
}

export async function updateTauriTrayState(payload: TrayStatePayload): Promise<void> {
  if (!isTauriRuntime()) return;
  try {
    await invoke('update_tray_state', { payload });
  } catch {
    // Safe no-op on builds/platforms without tray state command
  }
}

export async function openDownloadedInstaller(path: string, revealOnly = false): Promise<boolean> {
  if (!isTauriRuntime() || !path.trim()) return false;
  await invoke('open_downloaded_installer', { path, revealOnly });
  return true;
}

export function subscribeDeepLinks(handler: (uri: string) => void): () => void {
  if (!isTauriRuntime()) return () => {};
  let disposed = false;
  const seen = new Set<string>();
  const dispatch = (raw: unknown) => {
    if (disposed || typeof raw !== 'string') return;
    const trimmed = raw.trim();
    if (!trimmed || !/^modex:\/\//i.test(trimmed)) return;
    if (seen.has(trimmed)) return;
    seen.add(trimmed);
    handler(trimmed);
    window.setTimeout(() => seen.delete(trimmed), 2_000);
  };

  let unlisten: (() => void) | null = null;
  void listen<string>(DEEP_LINK_EVENT, (ev) => {
    dispatch(ev.payload);
  })
    .then((fn) => {
      if (disposed) {
        fn();
      } else {
        unlisten = fn;
      }
    })
    .catch(() => undefined);

  void invoke<string[]>('take_pending_deep_links')
    .then((pending) => {
      if (!Array.isArray(pending)) return;
      for (const uri of pending) {
        dispatch(uri);
      }
    })
    .catch(() => undefined);

  return () => {
    disposed = true;
    if (unlisten) {
      unlisten();
      unlisten = null;
    }
  };
}

export function parseNotificationOpenUri(rawUri: string): NotificationClickPayload | null {
  const trimmed = rawUri.trim();
  if (!trimmed || trimmed.length > 512) return null;
  if (!/^modex:\/\/open\?/i.test(trimmed)) return null;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return null;
  }
  const host_id = parsed.searchParams.get('host')?.trim() || undefined;
  const thread_id = parsed.searchParams.get('thread')?.trim() || undefined;
  const orch_run_id = parsed.searchParams.get('orch_run')?.trim() || undefined;
  const decision_id = parsed.searchParams.get('decision')?.trim() || undefined;
  if (!host_id && !thread_id && !orch_run_id && !decision_id) {
    return null;
  }
  return { host_id, thread_id, orch_run_id, decision_id };
}

function hasControlChar(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code < 0x20 || code === 0x7f) return true;
  }
  return false;
}

export function isNewChatDeepLink(uri: string): boolean {
  const trimmed = uri.trim();
  if (!trimmed || trimmed.length > 512) return false;
  if (hasControlChar(trimmed)) return false;
  if (!/^modex:\/\//i.test(trimmed)) return false;
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return false;
  }
  return (
    parsed.protocol === 'modex:' &&
    parsed.hostname.toLowerCase() === 'new-chat' &&
    !parsed.port &&
    !parsed.username &&
    !parsed.password &&
    (parsed.pathname === '' || parsed.pathname === '/')
  );
}
