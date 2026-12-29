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
    val attachments: List<Attachment> = emptyList(),
    val references: List<PromptReference> = emptyList(),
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

internal fun sanitizeFollowUpAttachments(items: List<Attachment>): List<Attachment> {
    if (items.isEmpty()) return emptyList()
    val seenPaths = HashSet<String>()
    val clean = mutableListOf<Attachment>()
    for (raw in items) {
        if (clean.size >= MAX_ATTACHMENTS) break
        val path = raw.path.trim()
        if (path.isEmpty() || !seenPaths.add(path)) continue
        val name = attachmentName(raw.name.ifBlank { path })
        val kind = if (raw.kind == "image" || raw.kind == "file") raw.kind else attachmentKind(name)
        clean += Attachment(
            path = path,
            name = name,
            kind = kind,
            size = raw.size.coerceAtLeast(0L),
            lineStart = raw.lineStart?.takeIf { it > 0 },
            lineEnd = raw.lineEnd?.takeIf { it > 0 },
        )
    }
    return clean
}

internal fun sanitizeFollowUpReferences(items: List<PromptReference>): List<PromptReference> {
    if (items.isEmpty()) return emptyList()
    return items
        .filter { it.kind == "browser_tab" && it.path.isNotBlank() && it.name.isNotBlank() }
        .distinctBy { it.kind to it.path }
        .take(8)
}

internal fun enqueueFollowUp(
    queue: ThreadFollowUpQueue,
    rawText: String,
    nowMs: Long = System.currentTimeMillis(),
    id: String = UUID.randomUUID().toString(),
    attachments: List<Attachment> = emptyList(),
    references: List<PromptReference> = emptyList(),
): ThreadFollowUpQueue? {
    val text = rawText.trim()
    val cleanAttachments = sanitizeFollowUpAttachments(attachments)
    val cleanReferences = sanitizeFollowUpReferences(references)
    if ((text.isEmpty() && cleanAttachments.isEmpty() && cleanReferences.isEmpty()) || queue.items.size >= MAX_FOLLOW_UP_QUEUE) return null
    return queue.copy(
        items = queue.items + QueuedFollowUp(
            id = id,
            text = text,
            createdAtMs = nowMs,
            attachments = cleanAttachments,
            references = cleanReferences,
        ),
    )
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
        val attachments = sanitizeFollowUpAttachments(item.attachments)
        val references = sanitizeFollowUpReferences(item.references)
        if (id.isEmpty() || (text.isEmpty() && attachments.isEmpty() && references.isEmpty()) || !seenIds.add(id)) continue
        clean += QueuedFollowUp(
            id = id,
            text = text,
            createdAtMs = item.createdAtMs.coerceAtLeast(0L),
            attachments = attachments,
            references = references,
        )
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

private fun encodeFollowUpAttachments(attachments: List<Attachment>): JSONArray = JSONArray().apply {
    attachments.forEach { file ->
        put(
            JSONObject()
                .put("path", file.path)
                .put("name", file.name)
                .put("kind", file.kind)
                .put("size", file.size.coerceAtLeast(0L))
                .apply {
                    file.lineStart?.takeIf { it > 0 }?.let { put("lineStart", it) }
                    file.lineEnd?.takeIf { it > 0 }?.let { put("lineEnd", it) }
                },
        )
    }
}

private fun decodeFollowUpAttachments(arr: JSONArray?): List<Attachment> {
    if (arr == null || arr.length() == 0) return emptyList()
    val parsed = mutableListOf<Attachment>()
    for (i in 0 until arr.length()) {
        val obj = arr.optJSONObject(i) ?: continue
        val path = obj.opt("path") as? String ?: continue
        if (path.isBlank()) continue
        val rawName = (obj.opt("name") as? String).orEmpty()
        val rawKind = (obj.opt("kind") as? String).orEmpty()
        val size = (obj.opt("size") as? Number)?.toLong()?.coerceAtLeast(0L) ?: 0L
        val lineStart = (obj.opt("lineStart") as? Number)?.toInt()?.takeIf { it > 0 }
        val lineEnd = (obj.opt("lineEnd") as? Number)?.toInt()?.takeIf { it > 0 }
        parsed += Attachment(
            path = path,
            name = rawName,
            kind = rawKind,
            size = size,
            lineStart = lineStart,
            lineEnd = lineEnd,
        )
    }
    return sanitizeFollowUpAttachments(parsed)
}

internal fun encodeFollowUpQueuesJson(queues: Map<String, ThreadFollowUpQueue>): String {
    val bounded = capFollowUpQueuesByRecency(queues)
    if (bounded.isEmpty()) return "{}"
    val root = JSONObject()
    for ((threadId, queue) in bounded) {
        val arr = JSONArray()
        for (item in queue.items) {
            val itemObj = JSONObject()
                .put("id", item.id)
                .put("text", item.text)
                .put("createdAtMs", item.createdAtMs)
            if (item.attachments.isNotEmpty()) {
                itemObj.put("attachments", encodeFollowUpAttachments(item.attachments))
            }
            if (item.references.isNotEmpty()) {
                itemObj.put("references", referenceDraftJson(item.references))
            }
            arr.put(itemObj)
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
            val rawText = if (!itemObj.has("text") || itemObj.isNull("text")) "" else (itemObj.opt("text") as? String ?: continue)
            val id = rawId.trim()
            val text = sanitizeFollowUpText(rawText)
            val attachments = decodeFollowUpAttachments(itemObj.optJSONArray("attachments"))
            val references = sanitizeFollowUpReferences(readReferenceDraft(itemObj.optString("references")))
            if (id.isEmpty() || (text.isEmpty() && attachments.isEmpty() && references.isEmpty()) || !seenIds.add(id)) continue
            val createdAt = (itemObj.opt("createdAtMs") as? Number)?.toLong()?.coerceAtLeast(0L) ?: 0L
            items += QueuedFollowUp(id = id, text = text, createdAtMs = createdAt, attachments = attachments, references = references)
        }
        if (items.isNotEmpty()) {
            parsed[threadId] = ThreadFollowUpQueue(items = items, paused = paused)
        }
    }
    return capFollowUpQueuesByRecency(parsed)
}
