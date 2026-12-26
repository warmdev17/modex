package dev.modex

import java.util.UUID
import org.json.JSONArray
import org.json.JSONObject

internal const val MAX_FOLLOW_UP_QUEUE = 10
internal const val MAX_PERSISTED_FOLLOW_UP_THREADS = 50
internal const val MAX_FOLLOW_UP_ITEM_CHARS = 8_000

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

internal fun toggleQueuePaused(queue: ThreadFollowUpQueue): ThreadFollowUpQueue =
    setQueuePaused(queue, !queue.paused)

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

private fun sanitizeFollowUpText(raw: String): String {
    val trimmed = raw.trim()
    if (trimmed.isEmpty()) return ""
    if (trimmed.length <= MAX_FOLLOW_UP_ITEM_CHARS) return trimmed
    var end = MAX_FOLLOW_UP_ITEM_CHARS
    if (Character.isHighSurrogate(trimmed[end - 1])) {
        end -= 1
    }
    return trimmed.substring(0, end).trimEnd()
}

private fun sanitizeFollowUpItems(items: List<QueuedFollowUp>): List<QueuedFollowUp> {
    if (items.isEmpty()) return emptyList()
    val seenIds = HashSet<String>()
    val clean = mutableListOf<QueuedFollowUp>()
    for (item in items) {
        if (clean.size >= MAX_FOLLOW_UP_QUEUE) break
        val id = item.id.trim()
        val text = sanitizeFollowUpText(item.text)
        if (id.isEmpty() || text.isEmpty() || !seenIds.add(id)) continue
        clean += QueuedFollowUp(id = id, text = text, createdAtMs = item.createdAtMs.coerceAtLeast(0L))
    }
    return clean
}

private fun capFollowUpQueuesByRecency(
    queues: Map<String, ThreadFollowUpQueue>,
): Map<String, ThreadFollowUpQueue> {
    if (queues.isEmpty()) return emptyMap()
    val entries = queues.entries
        .mapNotNull { (rawThreadId, queue) ->
            val threadId = rawThreadId.trim()
            if (threadId.isEmpty()) return@mapNotNull null
            val cleanItems = sanitizeFollowUpItems(queue.items)
            if (cleanItems.isEmpty()) return@mapNotNull null
            threadId to ThreadFollowUpQueue(items = cleanItems, paused = queue.paused)
        }
        .sortedByDescending { (_, queue) -> queue.items.maxOfOrNull { it.createdAtMs } ?: 0L }
        .take(MAX_PERSISTED_FOLLOW_UP_THREADS)
    return LinkedHashMap<String, ThreadFollowUpQueue>(entries.size).apply {
        for ((threadId, queue) in entries) put(threadId, queue)
    }
}

internal fun encodeFollowUpQueuesJson(queues: Map<String, ThreadFollowUpQueue>): String {
    val bounded = capFollowUpQueuesByRecency(queues)
    if (bounded.isEmpty()) return "{}"
    val root = JSONObject()
    for ((threadId, queue) in bounded) {
        val arr = JSONArray()
        for (item in queue.items) {
            arr.put(
                JSONObject()
                    .put("id", item.id)
                    .put("text", item.text)
                    .put("createdAtMs", item.createdAtMs),
            )
        }
        root.put(
            threadId,
            JSONObject()
                .put("paused", queue.paused)
                .put("items", arr),
        )
    }
    return root.toString()
}

internal fun decodeFollowUpQueuesJson(raw: String?): Map<String, ThreadFollowUpQueue> {
    if (raw.isNullOrBlank()) return emptyMap()
    val root = try {
        JSONObject(raw)
    } catch (_: Exception) {
        return emptyMap()
    }
    val parsed = LinkedHashMap<String, ThreadFollowUpQueue>()
    val keys = root.keys()
    while (keys.hasNext()) {
        val rawThreadId = keys.next() ?: continue
        val threadId = rawThreadId.trim()
        if (threadId.isEmpty()) continue
        val queueObj = root.optJSONObject(rawThreadId) ?: continue
        val arr = queueObj.optJSONArray("items") ?: continue
        val paused = queueObj.opt("paused") as? Boolean ?: false
        val items = mutableListOf<QueuedFollowUp>()
        val seenIds = HashSet<String>()
        for (i in 0 until arr.length()) {
            if (items.size >= MAX_FOLLOW_UP_QUEUE) break
            val itemObj = arr.optJSONObject(i) ?: continue
            val rawId = itemObj.opt("id") as? String ?: continue
            val rawText = itemObj.opt("text") as? String ?: continue
            val id = rawId.trim()
            val text = sanitizeFollowUpText(rawText)
            if (id.isEmpty() || text.isEmpty() || !seenIds.add(id)) continue
            val createdAt = (itemObj.opt("createdAtMs") as? Number)?.toLong()?.coerceAtLeast(0L) ?: 0L
            items += QueuedFollowUp(id = id, text = text, createdAtMs = createdAt)
        }
        if (items.isNotEmpty()) {
            parsed[threadId] = ThreadFollowUpQueue(items = items, paused = paused)
        }
    }
    return capFollowUpQueuesByRecency(parsed)
}
