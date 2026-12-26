package dev.modex

import java.util.UUID

internal const val MAX_FOLLOW_UP_QUEUE = 10

internal data class QueuedFollowUp(
    val id: String,
    val text: String,
    val createdAtMs: Long,
)

internal data class ThreadFollowUpQueue(
    val items: List<QueuedFollowUp> = emptyList(),
    val paused: Boolean = false,
)

internal data class FollowUpQueueStatus(
    val busy: Boolean,
    val stopping: Boolean,
    val error: String,
    val hasPendingDecision: Boolean,
    val hasActivePlan: Boolean,
    val connected: Boolean,
    val historyLoading: Boolean,
    val steerSending: Boolean,
    val modeChanging: Boolean,
    val permissionsWorking: Boolean,
    val planResponding: Boolean,
    val optionsBlocked: Boolean = false,
)

internal fun enqueueFollowUp(
    queue: ThreadFollowUpQueue,
    rawText: String,
    nowMs: Long = System.currentTimeMillis(),
    id: String = UUID.randomUUID().toString(),
): ThreadFollowUpQueue? {
    val text = rawText.trim()
    if (text.isEmpty() || queue.items.size >= MAX_FOLLOW_UP_QUEUE) return null
    return queue.copy(items = queue.items + QueuedFollowUp(id = id, text = text, createdAtMs = nowMs))
}

internal fun dequeueFollowUp(queue: ThreadFollowUpQueue): Pair<QueuedFollowUp?, ThreadFollowUpQueue> {
    val head = queue.items.firstOrNull() ?: return null to queue
    return head to queue.copy(items = queue.items.drop(1))
}

internal fun removeFollowUp(queue: ThreadFollowUpQueue, id: String): ThreadFollowUpQueue =
    queue.copy(items = queue.items.filterNot { it.id == id })

internal fun moveFollowUp(queue: ThreadFollowUpQueue, id: String, delta: Int): ThreadFollowUpQueue {
    if (delta == 0 || queue.items.size < 2) return queue
    val idx = queue.items.indexOfFirst { it.id == id }
    if (idx < 0) return queue
    val nextIdx = idx + delta
    if (nextIdx !in queue.items.indices) return queue
    val mutable = queue.items.toMutableList()
    val moved = mutable.removeAt(idx)
    mutable.add(nextIdx, moved)
    return queue.copy(items = mutable)
}

internal fun clearFollowUpQueue(queue: ThreadFollowUpQueue): ThreadFollowUpQueue =
    queue.copy(items = emptyList(), paused = false)

internal fun setQueuePaused(queue: ThreadFollowUpQueue, paused: Boolean): ThreadFollowUpQueue =
    if (queue.items.isEmpty()) queue.copy(paused = false) else queue.copy(paused = paused)

internal fun shouldPauseFollowUpQueueOnStatus(status: FollowUpQueueStatus): Boolean =
    status.stopping || status.error.isNotBlank() || status.hasPendingDecision || status.hasActivePlan

internal fun canAutoDispatchFollowUp(queue: ThreadFollowUpQueue, status: FollowUpQueueStatus): Boolean =
    queue.items.isNotEmpty() &&
        !queue.paused &&
        status.connected &&
        !status.busy &&
        !status.stopping &&
        status.error.isBlank() &&
        !status.hasPendingDecision &&
        !status.hasActivePlan &&
        !status.historyLoading &&
        !status.steerSending &&
        !status.modeChanging &&
        !status.permissionsWorking &&
        !status.planResponding &&
        !status.optionsBlocked
