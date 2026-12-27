import { useCallback, useEffect, useRef, useState, type MutableRefObject } from 'react';
import {
  clearFollowUpQueue,
  dequeueFollowUp,
  EMPTY_FOLLOW_UP_QUEUE,
  enqueueFollowUp as enqueueFollowUpItem,
  moveFollowUp as moveFollowUpItem,
  pruneFollowUpQueues,
  removeFollowUp as removeFollowUpItem,
  setFollowUpQueuePaused,
  shouldAutoDispatchFollowUp,
  toggleFollowUpQueuePaused,
  type ThreadFollowUpQueue,
} from '../lib/followUpQueue';
import type { AttachmentItem, DecisionItem, PendingPlanItem } from '../lib/types';

export interface UseFollowUpQueueOptions {
  activeThreadId: string;
  activeThreadRef: MutableRefObject<string>;
  activeTurnIdRef: MutableRefObject<string>;
  pendingTurnRef: MutableRefObject<boolean>;
  hubConnectedRef: MutableRefObject<boolean>;
  decisions: DecisionItem[];
  decisionsRef: MutableRefObject<DecisionItem[]>;
  pendingPlan: PendingPlanItem | null;
  pendingPlanRef: MutableRefObject<PendingPlanItem | null>;
  sendPromptRef: MutableRefObject<(textOverride?: string, attachmentsOverride?: AttachmentItem[]) => Promise<unknown>>;
  pushToastRef: MutableRefObject<(msg: string, isError?: boolean) => void>;
  onRestoreDraft: (threadId: string, text: string, attachments?: AttachmentItem[]) => void;
  queuedToast: string;
  queueFullToast: string;
  settleDelayMs?: number;
}

export function useFollowUpQueue({
  activeThreadId,
  activeThreadRef,
  activeTurnIdRef,
  pendingTurnRef,
  hubConnectedRef,
  decisions,
  decisionsRef,
  pendingPlan,
  pendingPlanRef,
  sendPromptRef,
  pushToastRef,
  onRestoreDraft,
  queuedToast,
  queueFullToast,
  settleDelayMs = 60,
}: UseFollowUpQueueOptions) {
  const [followUpQueues, setFollowUpQueues] = useState<Record<string, ThreadFollowUpQueue>>({});
  const followUpQueuesRef = useRef<Record<string, ThreadFollowUpQueue>>(followUpQueues);
  followUpQueuesRef.current = followUpQueues;

  const autoDispatchTimerRef = useRef<number | null>(null);
  const autoDispatchingRef = useRef(false);

  useEffect(() => {
    return () => {
      if (autoDispatchTimerRef.current !== null) {
        window.clearTimeout(autoDispatchTimerRef.current);
        autoDispatchTimerRef.current = null;
      }
    };
  }, []);

  const activeFollowUpQueue = activeThreadId
    ? (followUpQueues[activeThreadId] ?? EMPTY_FOLLOW_UP_QUEUE)
    : EMPTY_FOLLOW_UP_QUEUE;

  const enqueueFollowUp = useCallback(
    (text: string, attachments?: AttachmentItem[]): boolean => {
      const tid = activeThreadRef.current;
      if (!tid) return false;
      const cur = followUpQueuesRef.current;
      const res = enqueueFollowUpItem(cur[tid], text, { attachments });
      if (!res.added) {
        if (text.trim() || (attachments && attachments.length > 0)) {
          pushToastRef.current(queueFullToast, true);
        }
        return false;
      }
      const next = { ...cur, [tid]: res.queue };
      followUpQueuesRef.current = next;
      setFollowUpQueues(next);
      pushToastRef.current(queuedToast);
      return true;
    },
    [activeThreadRef, pushToastRef, queueFullToast, queuedToast],
  );

  const toggleFollowUpPaused = useCallback(() => {
    const tid = activeThreadRef.current;
    if (!tid) return;
    const prev = followUpQueuesRef.current;
    const curQueue = prev[tid];
    const nextQueue = toggleFollowUpQueuePaused(curQueue);
    if (!nextQueue || nextQueue === curQueue) return;
    const next = { ...prev, [tid]: nextQueue };
    followUpQueuesRef.current = next;
    setFollowUpQueues(next);
  }, [activeThreadRef]);

  const removeQueuedFollowUp = useCallback(
    (id: string) => {
      const tid = activeThreadRef.current;
      if (!tid) return;
      const prev = followUpQueuesRef.current;
      const nextQueue = removeFollowUpItem(prev[tid], id);
      let next = prev;
      if (nextQueue) {
        next = { ...prev, [tid]: nextQueue };
      } else if (tid in prev) {
        const copy = { ...prev };
        delete copy[tid];
        next = copy;
      } else {
        return;
      }
      followUpQueuesRef.current = next;
      setFollowUpQueues(next);
    },
    [activeThreadRef],
  );

  const moveQueuedFollowUp = useCallback(
    (id: string, direction: 'up' | 'down') => {
      const tid = activeThreadRef.current;
      if (!tid) return;
      const prev = followUpQueuesRef.current;
      const curQueue = prev[tid];
      const nextQueue = moveFollowUpItem(curQueue, id, direction);
      if (!nextQueue || nextQueue === curQueue) return;
      const next = { ...prev, [tid]: nextQueue };
      followUpQueuesRef.current = next;
      setFollowUpQueues(next);
    },
    [activeThreadRef],
  );

  const clearQueuedFollowUps = useCallback(() => {
    const tid = activeThreadRef.current;
    if (!tid) return;
    const prev = followUpQueuesRef.current;
    if (tid in prev) {
      const copy = { ...prev };
      delete copy[tid];
      followUpQueuesRef.current = copy;
      setFollowUpQueues(copy);
    }
    clearFollowUpQueue();
  }, [activeThreadRef]);

  const editQueuedFollowUp = useCallback(
    (id: string) => {
      const tid = activeThreadRef.current;
      if (!tid) return;
      const curQueue = followUpQueuesRef.current[tid];
      const item = curQueue?.items.find((x) => x.id === id);
      if (!item) return;
      removeQueuedFollowUp(id);
      onRestoreDraft(tid, item.text, item.attachments);
    },
    [activeThreadRef, onRestoreDraft, removeQueuedFollowUp],
  );

  const dispatchNextFollowUp = useCallback(
    (targetThreadId?: string) => {
      const tid = targetThreadId || activeThreadRef.current;
      if (!tid || tid !== activeThreadRef.current || autoDispatchingRef.current) return;
      const cur = followUpQueuesRef.current;
      const curQueue = cur[tid];
      if (!curQueue || curQueue.items.length === 0) return;
      const busy = Boolean(activeTurnIdRef.current) || pendingTurnRef.current;
      const hasPendingDecision = decisionsRef.current.some((d) => !d.threadId || d.threadId === tid);
      const hasPendingPlan = Boolean(pendingPlanRef.current && (!pendingPlanRef.current.threadId || pendingPlanRef.current.threadId === tid));
      if (!hubConnectedRef.current || busy || hasPendingDecision || hasPendingPlan) return;
      const dequeued = dequeueFollowUp(curQueue);
      if (!dequeued.item) return;
      autoDispatchingRef.current = true;
      let next: Record<string, ThreadFollowUpQueue>;
      if (dequeued.queue) {
        next = { ...cur, [tid]: { ...dequeued.queue, paused: false } };
      } else {
        const copy = { ...cur };
        delete copy[tid];
        next = copy;
      }
      followUpQueuesRef.current = next;
      setFollowUpQueues(next);
      void Promise.resolve(sendPromptRef.current(dequeued.item.text, dequeued.item.attachments ?? [])).finally(() => {
        autoDispatchingRef.current = false;
      });
    },
    [activeThreadRef, activeTurnIdRef, decisionsRef, hubConnectedRef, pendingPlanRef, pendingTurnRef, sendPromptRef],
  );

  // Automatically pause a thread's follow-up queue when a decision or plan approval blocks it.
  useEffect(() => {
    const prev = followUpQueuesRef.current;
    let changed = false;
    const next: Record<string, ThreadFollowUpQueue> = { ...prev };
    for (const [tid, q] of Object.entries(prev)) {
      if (q.items.length === 0 || q.paused) continue;
      const blockedByDecision = decisions.some((d) => !d.threadId || d.threadId === tid);
      const blockedByPlan = Boolean(pendingPlan && (!pendingPlan.threadId || pendingPlan.threadId === tid));
      if (blockedByDecision || blockedByPlan) {
        const paused = setFollowUpQueuePaused(q, true);
        if (paused) {
          next[tid] = paused;
          changed = true;
        }
      }
    }
    if (changed) {
      followUpQueuesRef.current = next;
      setFollowUpQueues(next);
    }
  }, [decisions, pendingPlan]);

  const handleTurnSettled = useCallback(
    (evThread: string, status: string) => {
      const prev = followUpQueuesRef.current;
      const curQueue = prev[evThread];
      if (!curQueue || curQueue.items.length === 0) return;
      if (status !== 'completed') {
        const paused = setFollowUpQueuePaused(curQueue, true);
        if (paused && paused !== curQueue) {
          const next = { ...prev, [evThread]: paused };
          followUpQueuesRef.current = next;
          setFollowUpQueues(next);
        }
        return;
      }
      if (evThread !== activeThreadRef.current) return;
      if (autoDispatchTimerRef.current !== null) {
        window.clearTimeout(autoDispatchTimerRef.current);
      }
      autoDispatchTimerRef.current = window.setTimeout(() => {
        autoDispatchTimerRef.current = null;
        const qNow = followUpQueuesRef.current[evThread];
        const hasPendingDecision = decisionsRef.current.some((d) => !d.threadId || d.threadId === evThread);
        const hasPendingPlan = Boolean(
          pendingPlanRef.current && (!pendingPlanRef.current.threadId || pendingPlanRef.current.threadId === evThread),
        );
        if (
          evThread === activeThreadRef.current &&
          shouldAutoDispatchFollowUp({
            connected: hubConnectedRef.current,
            busy: Boolean(activeTurnIdRef.current) || pendingTurnRef.current,
            hasPendingDecision,
            hasPendingPlan,
            paused: Boolean(qNow?.paused),
            queueLength: qNow?.items.length ?? 0,
          })
        ) {
          dispatchNextFollowUp(evThread);
        }
      }, settleDelayMs);
    },
    [activeThreadRef, activeTurnIdRef, decisionsRef, dispatchNextFollowUp, hubConnectedRef, pendingPlanRef, pendingTurnRef, settleDelayMs],
  );

  const pruneQueues = useCallback((removedIds: string[]) => {
    const prev = followUpQueuesRef.current;
    const next = pruneFollowUpQueues(prev, removedIds);
    if (next !== prev) {
      followUpQueuesRef.current = next;
      setFollowUpQueues(next);
    }
  }, []);

  const resetQueues = useCallback(() => {
    if (autoDispatchTimerRef.current !== null) {
      window.clearTimeout(autoDispatchTimerRef.current);
      autoDispatchTimerRef.current = null;
    }
    autoDispatchingRef.current = false;
    followUpQueuesRef.current = {};
    setFollowUpQueues({});
  }, []);

  return {
    activeFollowUpQueue,
    enqueueFollowUp,
    removeQueuedFollowUp,
    moveQueuedFollowUp,
    clearQueuedFollowUps,
    editQueuedFollowUp,
    toggleFollowUpPaused,
    dispatchNextFollowUp,
    handleTurnSettled,
    pruneQueues,
    resetQueues,
  };
}
