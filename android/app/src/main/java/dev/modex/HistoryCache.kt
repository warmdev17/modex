package dev.modex

import org.json.JSONArray
import org.json.JSONObject

internal data class PromptAnchor(
    val id: String,
    val preview: String,
    val cursor: String,
)

internal fun readPromptAnchor(raw: JSONObject?): PromptAnchor? {
    if (raw == null) return null
    val cursorRaw = raw.opt("cursor") as? String ?: return null
    if (cursorRaw.any { it.isISOControl() }) return null
    val cursor = cursorRaw.trim()
    if (cursor.isBlank() || cursor.length > 8192) return null
    val idRaw = raw.opt("id")
    val id = if (idRaw == null || idRaw === JSONObject.NULL) {
        ""
    } else {
        val rawStr = idRaw as? String ?: return null
        if (rawStr.any { it.isISOControl() }) return null
        rawStr.trim()
    }
    if (id.length > 512) return null
    val previewRaw = raw.opt("preview")
    val preview = if (previewRaw == null || previewRaw === JSONObject.NULL) "" else (previewRaw as? String)?.trim() ?: return null
    return PromptAnchor(id = id, preview = preview.take(512), cursor = cursor)
}

internal fun resolveActivePromptAnchor(
    jumpedHistory: CachedHistory?,
    latestPromptAnchor: PromptAnchor?,
): PromptAnchor? = if (jumpedHistory != null) jumpedHistory.promptAnchor else latestPromptAnchor

internal fun resolveOlderPromptAnchor(
    incoming: PromptAnchor?,
    previous: PromptAnchor?,
    nextCursor: String,
    mergedEntries: List<ChatEntry>,
): PromptAnchor? = incoming ?: previous?.takeIf { anchor ->
    nextCursor.isNotBlank() && (anchor.id.isBlank() || mergedEntries.none { it.id == anchor.id })
}

internal data class PromptIndexEntry(
    val id: String,
    val turnId: String,
    val preview: String,
    val cursor: String,
)

internal fun readPromptIndex(raw: JSONArray?): List<PromptIndexEntry> {
    if (raw == null || raw.length() == 0) return emptyList()
    val limit = minOf(raw.length(), 500)
    val out = ArrayList<PromptIndexEntry>(limit)
    for (i in 0 until limit) {
        val obj = raw.optJSONObject(i) ?: continue
        val cursorRaw = obj.opt("cursor") as? String ?: ""
        val cursor = if (cursorRaw.any { it.isISOControl() }) "" else cursorRaw.trim().take(8192)
        val idRaw = obj.opt("id") as? String ?: ""
        val id = if (idRaw.any { it.isISOControl() }) "" else idRaw.trim().take(512)
        val turnRaw = obj.opt("turn_id") as? String ?: ""
        val turnId = if (turnRaw.any { it.isISOControl() }) "" else turnRaw.trim().take(512)
        val preview = (obj.opt("preview") as? String)?.trim().orEmpty().take(512)
        if (id.isBlank() && turnId.isBlank() && preview.isBlank()) continue
        out += PromptIndexEntry(id = id, turnId = turnId, preview = preview, cursor = cursor)
    }
    return out
}

internal data class PromptJumpState(
    val anchor: PromptAnchor? = null,
    val jumpedMessages: List<ChatEntry>? = null,
    val jumpedHasOlderHistory: Boolean = false,
    val hasNewerHistory: Boolean = false,
    val loading: Boolean = false,
    val loadingNewer: Boolean = false,
    val scrollGeneration: Int = 0,
    val scrollTargetId: String = "",
    val promptIndex: List<PromptIndexEntry> = emptyList(),
    val onJump: (PromptAnchor) -> Unit = {},
    val onLoadNewer: () -> Unit = {},
    val onReturnToLatest: () -> Unit = {},
) {
    val active: Boolean get() = jumpedMessages != null
}

internal data class CachedHistory(
    val entries: List<ChatEntry>,
    val cursor: String,
    val revision: String,
    val promptAnchor: PromptAnchor? = null,
    val afterCursor: String = "",
    val promptIndex: List<PromptIndexEntry> = emptyList(),
) {
    fun toJson() = JSONObject()
        .put("messages", JSONArray().apply { entries.forEach { put(it.toJson()) } })
        .put("cursor", cursor)
        .put("revision", revision)
        .put("after_cursor", afterCursor)
}

internal const val MAX_HISTORY_BACKFILL_PAGES = 8

private val COLLAPSED_ACTIVITY_HISTORY_ROLES = setOf("reasoning", "command", "web", "file_change", "agent_activity", "turn_summary")

internal fun countVisibleConversationEntries(entries: List<ChatEntry>): Int =
    entries.count { it.role !in COLLAPSED_ACTIVITY_HISTORY_ROLES }

internal fun shouldAutoBackfillHistory(
    entries: List<ChatEntry>,
    nextCursor: String,
    remainingPages: Int,
): Boolean = remainingPages > 0 && nextCursor.isNotBlank() && countVisibleConversationEntries(entries) == 0

/** Cached display data never represents an acquired remote writer. */
internal class HistoryCache(private val maxSessions: Int = 10, private val maxBytes: Int = 4 * 1024 * 1024) {
    private val sessions = linkedMapOf<String, CachedHistory>()
    private val sessionBytes = HashMap<String, Int>()
    private var totalPayloadBytes = 0

    private fun entryPayloadBytes(id: String, page: CachedHistory): Int =
        JSONObject.quote(id).toByteArray(Charsets.UTF_8).size + 1 + page.toJson().toString().toByteArray(Charsets.UTF_8).size

    private fun currentTotalJsonBytes(): Int =
        if (sessions.isEmpty()) 2 else 2 + totalPayloadBytes + (sessions.size - 1)

    fun get(id: String): CachedHistory? = sessions[id]
    fun pages(): List<Pair<String, CachedHistory>> = sessions.toList()
    fun invalidateRevision(id: String) {
        sessions[id]?.let {
            if (it.revision.isNotEmpty()) {
                val oldBytes = sessionBytes.remove(id) ?: 0
                val updated = it.copy(revision = "")
                val newBytes = entryPayloadBytes(id, updated)
                sessions[id] = updated
                sessionBytes[id] = newBytes
                totalPayloadBytes = (totalPayloadBytes - oldBytes + newBytes).coerceAtLeast(0)
            }
        }
    }
    fun clear() {
        sessions.clear()
        sessionBytes.clear()
        totalPayloadBytes = 0
    }
    fun remove(id: String) {
        sessions.remove(id)
        sessionBytes.remove(id)?.let { totalPayloadBytes = (totalPayloadBytes - it).coerceAtLeast(0) }
    }
    fun latest(
        id: String,
        entries: List<ChatEntry>,
        cursor: String,
        revision: String,
        promptAnchor: PromptAnchor? = null,
        activeTurnId: String = "",
        busy: Boolean = false,
    ): CachedHistory {
        val old = sessions[id]
        val hydrated = if (old != null) preserveCachedTiming(old.entries, entries) else entries
        if (revision.isNotBlank() && old?.revision == revision) {
            val resolvedAnchor = old.promptAnchor ?: promptAnchor.takeIf { old.cursor == cursor }
            val merged = if (hydrated.isNotEmpty()) {
                old.copy(entries = mergeHistoryEntries(old.entries, hydrated), promptAnchor = resolvedAnchor)
            } else {
                old.copy(promptAnchor = resolvedAnchor)
            }
            remember(id, merged)
            // Keep aged entries inside the cache, while preserving fresh live observations
            // and clock-skew-free elapsed timers on the returned snapshot for immediate display.
            if (sessions[id] != null) {
                return if (busy) {
                    merged.copy(entries = preserveLiveSubagents(merged.entries, old.entries, activeTurnId, busy = true))
                } else merged
            }
            val pageEntries = if (busy) preserveLiveSubagents(hydrated, old.entries, activeTurnId, busy = true) else hydrated
            val page = CachedHistory(hydrated, cursor, revision, promptAnchor)
            remember(id, page)
            return if (busy) page.copy(entries = pageEntries) else page
        }
        // Preserve already-loaded older pages when the newest page overlaps the cached tail
        // so foreground observe() / refresh does not truncate multi-page history back to page 1.
        if (old != null && cursor.isNotBlank() && hydrated.isNotEmpty()) {
            val newKeys = hydrated.mapTo(mutableSetOf(), ::historyEntryKey)
            val firstOverlap = old.entries.indexOfFirst { it.role != "agent_activity" && historyEntryKey(it) in newKeys }
            if (firstOverlap > 0) {
                val merged = mergeHistoryEntries(old.entries.subList(0, firstOverlap), hydrated)
                val candidate = CachedHistory(merged, old.cursor, revision, old.promptAnchor)
                remember(id, candidate)
                if (sessions[id] != null) {
                    return if (busy) {
                        candidate.copy(entries = preserveLiveSubagents(candidate.entries, old.entries, activeTurnId, busy = true))
                    } else candidate
                }
            }
        }
        val page = CachedHistory(hydrated, cursor, revision, promptAnchor)
        remember(id, page)
        return if (busy) {
            page.copy(entries = preserveLiveSubagents(page.entries, old?.entries.orEmpty(), activeTurnId, busy = true))
        } else page
    }
    fun remember(id: String, page: CachedHistory) {
        remove(id)
        // The in-memory cache must age live agent observations like the on-disk cache.
        val entries = page.entries.map { entry ->
            val agent = entry.agentActivity
            if (agent?.live == true) entry.copy(agentActivity = agent.copy(live = false)) else entry
        }
        val aged = page.copy(entries = entries)
        val entryBytes = entryPayloadBytes(id, aged)
        if (2 + entryBytes > maxBytes) return
        sessions[id] = aged
        sessionBytes[id] = entryBytes
        totalPayloadBytes += entryBytes
        while (sessions.isNotEmpty() && (sessions.size > maxSessions || currentTotalJsonBytes() > maxBytes)) {
            remove(sessions.keys.first())
        }
    }
    fun toJson() = JSONObject().apply {
        sessions.forEach { (id, page) -> put(id, page.toJson()) }
    }
    fun restore(data: JSONObject?) {
        clear()
        data?.keys()?.asSequence()?.toList()?.takeLast(maxSessions)?.forEach { id ->
            runCatching {
                val page = data.getJSONObject(id)
                remember(id, CachedHistory(readChat(page.getJSONArray("messages")), page.optString("cursor"), page.optString("revision")))
            }
        }
    }
}


private fun historyEntryKey(entry: ChatEntry): String =
    if (entry.id.isNotBlank()) "${entry.turnId}/${entry.role}/${entry.id}" else entry.toJson().toString()

private val TIMED_HISTORY_ROLES = setOf("You", "reasoning", "command", "web", "file_change")

private fun preserveCachedTiming(previous: List<ChatEntry>, incoming: List<ChatEntry>): List<ChatEntry> {
    if (previous.isEmpty() || incoming.isEmpty()) return incoming
    val byKey = HashMap<String, Pair<Int, ChatEntry>>()
    for ((index, entry) in previous.withIndex()) {
        if (entry.role !in TIMED_HISTORY_ROLES || (entry.durationMs == null && entry.startedAtMs == null)) continue
        byKey[historyEntryKey(entry)] = index to entry
    }
    if (byKey.isEmpty()) return incoming

    val result = incoming.toMutableList()
    val consumedPrev = BooleanArray(previous.size)
    val unmatchedIncoming = mutableListOf<Int>()
    for ((i, entry) in incoming.withIndex()) {
        if (entry.role !in TIMED_HISTORY_ROLES || entry.status == "inProgress" || (entry.durationMs != null && entry.startedAtMs != null)) {
            continue
        }
        val exact = byKey[historyEntryKey(entry)]
        if (exact != null) {
            consumedPrev[exact.first] = true
            result[i] = entry.copy(
                startedAtMs = entry.startedAtMs ?: exact.second.startedAtMs,
                durationMs = entry.durationMs ?: exact.second.durationMs,
            )
        } else if (entry.role == "You") {
            unmatchedIncoming += i
        }
    }
    if (unmatchedIncoming.isEmpty()) return result

    // Align remaining unkeyed duplicate prompts from the tail backward (keeping null-timed
    // slots in previous so multi-page caches match newest-to-newest without shifting).
    val byPrompt = HashMap<String, ArrayDeque<ChatEntry>>()
    for ((index, entry) in previous.withIndex()) {
        if (consumedPrev[index] || entry.role != "You" || entry.text.isBlank()) continue
        byPrompt.getOrPut(entry.text) { ArrayDeque() }.addLast(entry)
    }
    for (i in unmatchedIncoming.asReversed()) {
        val entry = result[i]
        val match = byPrompt[entry.text]?.takeIf { it.isNotEmpty() }?.removeLast() ?: continue
        if (match.startedAtMs == null && match.durationMs == null) continue
        result[i] = entry.copy(
            startedAtMs = entry.startedAtMs ?: match.startedAtMs,
            durationMs = entry.durationMs ?: match.durationMs,
        )
    }
    return result
}

internal fun resolveMergedJumpCursor(
    jumpEntries: List<ChatEntry>,
    jumpCursor: String,
    jumpAfterCursor: String,
    visibleEntries: List<ChatEntry>,
    visibleCursor: String,
): String {
    if (jumpAfterCursor.isBlank()) return jumpCursor
    val visFirstId = visibleEntries.firstOrNull { it.role != "agent_activity" && it.id.isNotBlank() }?.id
    val jumpCoversVisStart = visFirstId == null || jumpEntries.any { it.id == visFirstId }
    return if (jumpCoversVisStart) jumpCursor else visibleCursor
}

internal fun mergeHistoryEntries(older: List<ChatEntry>, newer: List<ChatEntry>): List<ChatEntry> {
    val hydratedNewer = preserveCachedTiming(older, newer)
    val newest = hydratedNewer.associateBy(::historyEntryKey)
    val seen = mutableSetOf<String>()
    return (older + hydratedNewer).mapNotNull { entry -> val k = historyEntryKey(entry); if (seen.add(k)) newest[k] ?: entry else null }
}
