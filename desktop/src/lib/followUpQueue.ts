import type { AttachmentItem } from './types';

export const MAX_FOLLOW_UP_QUEUE = 10;
export const MAX_FOLLOW_UP_ATTACHMENTS = 8;

export interface QueuedFollowUp {
  id: string;
  text: string;
  createdAt: number;
  attachments?: AttachmentItem[];
}

export interface ThreadFollowUpQueue {
  items: QueuedFollowUp[];
  paused: boolean;
}

export const EMPTY_FOLLOW_UP_QUEUE: ThreadFollowUpQueue = {
  items: [],
  paused: false,
};

function sanitizeAttachments(raw?: AttachmentItem[]): AttachmentItem[] {
  if (!raw || raw.length === 0) return [];
  const seen = new Set<string>();
  const out: AttachmentItem[] = [];
  for (const item of raw) {
    if (out.length >= MAX_FOLLOW_UP_ATTACHMENTS) break;
    const path = (item.path ?? '').trim();
    if (!path || seen.has(path)) continue;
    seen.add(path);
    out.push({
      path,
      name: (item.name ?? '').trim() || path.split(/[\\/]/).pop() || 'attachment',
      kind: item.kind === 'image' ? 'image' : 'file',
      ...(typeof item.size === 'number' && item.size >= 0 ? { size: item.size } : {}),
    });
  }
  return out;
}

export function enqueueFollowUp(
  queue: ThreadFollowUpQueue | undefined,
  text: string,
  opts?: { id?: string; now?: number; maxEntries?: number; attachments?: AttachmentItem[] },
): { queue: ThreadFollowUpQueue; added: QueuedFollowUp | null } {
  const trimmed = text.trim();
  const cleanAttachments = sanitizeAttachments(opts?.attachments);
  const base: ThreadFollowUpQueue = queue
    ? { items: [...queue.items], paused: queue.paused }
    : { items: [], paused: false };
  const cap = Math.max(1, opts?.maxEntries ?? MAX_FOLLOW_UP_QUEUE);
  if ((!trimmed && cleanAttachments.length === 0) || base.items.length >= cap) {
    return { queue: base, added: null };
  }
  const now = opts?.now ?? Date.now();
  const id = opts?.id ?? `fq-${now}-${Math.random().toString(36).slice(2, 8)}`;
  const item: QueuedFollowUp = {
    id,
    text: trimmed,
    createdAt: now,
    ...(cleanAttachments.length > 0 ? { attachments: cleanAttachments } : {}),
  };
  return {
    queue: { items: [...base.items, item], paused: base.paused },
    added: item,
  };
}

export function dequeueFollowUp(
  queue: ThreadFollowUpQueue | undefined,
): { queue: ThreadFollowUpQueue | undefined; item: QueuedFollowUp | null } {
  if (!queue || queue.items.length === 0) {
    return { queue, item: null };
  }
  const [head, ...rest] = queue.items;
  return {
    queue: rest.length > 0 ? { items: rest, paused: queue.paused } : undefined,
    item: head,
  };
}

export function removeFollowUp(
  queue: ThreadFollowUpQueue | undefined,
  id: string,
): ThreadFollowUpQueue | undefined {
  if (!queue || queue.items.length === 0) return undefined;
  const rest = queue.items.filter((item) => item.id !== id);
  return rest.length > 0 ? { items: rest, paused: queue.paused } : undefined;
}

export function moveFollowUp(
  queue: ThreadFollowUpQueue | undefined,
  id: string,
  direction: 'up' | 'down',
): ThreadFollowUpQueue | undefined {
  if (!queue || queue.items.length < 2) return queue;
  const idx = queue.items.findIndex((item) => item.id === id);
  if (idx < 0) return queue;
  const nextIdx = direction === 'up' ? idx - 1 : idx + 1;
  if (nextIdx < 0 || nextIdx >= queue.items.length) return queue;
  const items = [...queue.items];
  const [moved] = items.splice(idx, 1);
  items.splice(nextIdx, 0, moved);
  return { items, paused: queue.paused };
}

export function clearFollowUpQueue(): undefined {
  return undefined;
}

export function setFollowUpQueuePaused(
  queue: ThreadFollowUpQueue | undefined,
  paused: boolean,
): ThreadFollowUpQueue | undefined {
  if (!queue || queue.items.length === 0) return undefined;
  if (queue.paused === paused) return queue;
  return { items: queue.items, paused };
}

export function toggleFollowUpQueuePaused(
  queue: ThreadFollowUpQueue | undefined,
): ThreadFollowUpQueue | undefined {
  if (!queue || queue.items.length === 0) return undefined;
  return setFollowUpQueuePaused(queue, !queue.paused);
}

export function pruneFollowUpQueues(
  queues: Record<string, ThreadFollowUpQueue>,
  removedThreadIds: Iterable<string>,
): Record<string, ThreadFollowUpQueue> {
  const removed = new Set(removedThreadIds);
  if (removed.size === 0) return queues;
  let changed = false;
  const next: Record<string, ThreadFollowUpQueue> = {};
  for (const [tid, q] of Object.entries(queues)) {
    if (removed.has(tid)) {
      changed = true;
    } else {
      next[tid] = q;
    }
  }
  return changed ? next : queues;
}

export function shouldAutoDispatchFollowUp(state: {
  connected: boolean;
  busy: boolean;
  hasPendingDecision: boolean;
  hasPendingPlan: boolean;
  paused: boolean;
  queueLength: number;
}): boolean {
  return (
    state.connected &&
    !state.busy &&
    !state.hasPendingDecision &&
    !state.hasPendingPlan &&
    !state.paused &&
    state.queueLength > 0
  );
}
