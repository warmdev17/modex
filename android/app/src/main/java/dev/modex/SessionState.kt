package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject

internal fun shouldClearInactiveTurnOnInterruptError(detail: String): Boolean =
    detail.trim().equals("turn is no longer active", ignoreCase = true)

/** Keep navigation separate from worker activity; history stays authoritative on the host. */
internal class SessionState(private val now: () -> Long = System::currentTimeMillis) {
    var selected by mutableStateOf(""); private set
    var messages by mutableStateOf(emptyList<ChatEntry>()); private set
    private var activeTurns by mutableStateOf(emptyMap<String, String>())
    private var activeTurnStarts by mutableStateOf(emptyMap<String, Long>())
    private var stoppingTurns by mutableStateOf(emptyMap<String, String>())
    val stopping: Boolean get() = selected in stoppingTurns
    private val activityVersions = mutableMapOf<String, Long>()
    val runningThreads: Set<String> get() = activeTurns.keys
    val activeTurnId: String get() = activeTurns[selected].orEmpty()
    val activeTurnStartedAtMs: Long? get() = activeTurnStarts[selected]
    val busy: Boolean get() = selected in activeTurns

    fun clearSelection() { selected = ""; messages = emptyList() }
    fun open(id: String) { clearSelection(); selected = id }
    fun reset() { clearSelection(); activeTurns = emptyMap(); activeTurnStarts = emptyMap(); stoppingTurns = emptyMap(); activityVersions.clear() }
    fun activityVersion(id: String): Long = activityVersions[id] ?: 0
    private fun changed(id: String) { activityVersions[id] = activityVersion(id) + 1 }

    private fun resolveActiveStart(id: String, effectiveTurn: String, elapsedMs: Long?, entries: List<ChatEntry>): Long? {
        if (elapsedMs != null && elapsedMs >= 0) return (now() - elapsedMs).coerceAtLeast(0)
        val fromEntries = entries.firstOrNull {
            it.role == "You" && it.startedAtMs != null &&
                ((effectiveTurn.isNotBlank() && it.turnId == effectiveTurn) || it.status == "inProgress")
        }?.startedAtMs ?: entries.lastOrNull {
            it.startedAtMs != null &&
                ((effectiveTurn.isNotBlank() && it.turnId == effectiveTurn) || it.status == "inProgress")
        }?.startedAtMs
        if (fromEntries != null) return fromEntries
        val prevTurn = activeTurns[id]
        if (prevTurn != null && (prevTurn == effectiveTurn || prevTurn.isBlank() || effectiveTurn.isBlank())) {
            return activeTurnStarts[id]
        }
        return null
    }

    private fun setActiveStart(id: String, startedAtMs: Long?) {
        activeTurnStarts = if (startedAtMs != null) activeTurnStarts + (id to startedAtMs) else activeTurnStarts - id
    }

    fun reconcileActivity(
        id: String,
        active: Boolean,
        turn: String,
        expected: Long,
        activeTurnElapsedMs: Long? = null,
        entries: List<ChatEntry> = emptyList(),
    ) {
        if (expected != activityVersion(id)) return
        val effectiveTurn = turn.ifBlank { activeTurns[id].orEmpty() }
        val resolvedStart = if (active) resolveActiveStart(id, effectiveTurn, activeTurnElapsedMs, entries) else null
        activeTurns = if (active) activeTurns + (id to effectiveTurn) else activeTurns - id
        setActiveStart(id, resolvedStart)
        if (!active || stoppingTurns[id] != effectiveTurn) stoppingTurns = stoppingTurns - id
        changed(id)
    }

    fun remove(id: String) {
        activeTurns = activeTurns - id; activeTurnStarts = activeTurnStarts - id; stoppingTurns = stoppingTurns - id; changed(id)
        if (selected == id) clearSelection()
    }

    fun loadHistory(
        id: String,
        entries: List<ChatEntry>,
        active: Boolean,
        expectedActivityVersion: Long? = null,
        activeTurnId: String = "",
        activeTurnElapsedMs: Long? = null,
    ) {
        if (id != selected) return
        messages = entries
        // An older history response cannot undo a newer live turn event.
        if (expectedActivityVersion == null || expectedActivityVersion == activityVersion(id)) {
            val effectiveTurn = activeTurnId.ifBlank { activeTurns[id].orEmpty() }
            val resolvedStart = if (active) resolveActiveStart(id, effectiveTurn, activeTurnElapsedMs, entries) else null
            if (!active || (activeTurnId.isNotBlank() && stoppingTurns[id] != activeTurnId)) stoppingTurns = stoppingTurns - id
            activeTurns = if (active) activeTurns + (id to effectiveTurn) else activeTurns - id
            setActiveStart(id, resolvedStart)
        }
    }

    fun sent(entry: ChatEntry) {
        check(selected.isNotBlank() && !busy)
        val started = now()
        messages = messages + entry.copy(id = entry.id.ifBlank { "local-${java.util.UUID.randomUUID()}" }, status = "inProgress", startedAtMs = started)
        activeTurns = activeTurns + (selected to "")
        activeTurnStarts = activeTurnStarts + (selected to started)
        changed(selected)
    }

    fun rejectTurn(id: String) {
        if (activeTurns[id] == "") {
            activeTurns = activeTurns - id; activeTurnStarts = activeTurnStarts - id; changed(id)
            if (id == selected) messages = messages.map { if (it.role == "You" && it.status == "inProgress" && it.turnId.isBlank()) it.copy(status = "failed", durationMs = it.startedAtMs?.let { start -> (now() - start).coerceAtLeast(0) }) else it }
        }
    }

    fun requestStop(): JSONObject? {
        val turn = activeTurns[selected].orEmpty()
        if (turn.isBlank() || stopping) return null
        stoppingTurns = stoppingTurns + (selected to turn)
        return JSONObject().put("thread_id", selected).put("turn_id", turn)
    }

    fun interruptRejected(id: String, turn: String) {
        if (stoppingTurns[id] == turn) stoppingTurns = stoppingTurns - id
    }

    fun clearInactiveTurn(id: String, turn: String): Boolean {
        interruptRejected(id, turn)
        if (turn.isNotBlank() && activeTurns[id] == turn) {
            activeTurns = activeTurns - id
            activeTurnStarts = activeTurnStarts - id
            changed(id)
            return true
        }
        return false
    }

    fun acknowledgeTurn(id: String, turn: JSONObject) {
        if (activeTurns[id] == "") event("turn/started", JSONObject().put("threadId", id).put("turn", turn))
    }

    fun event(method: String, params: JSONObject) {
        val id = params.optString("threadId")
        if (id.isBlank()) return
        val turn = params.optJSONObject("turn")?.optString("id").orEmpty()
        if ((method == "item/started" || method == "item/completed") &&
            params.optJSONObject("item")?.optString("type") == "agentActivity") {
            // A child can finish after the parent turn or while the next parent turn is active.
            if (id == selected) {
                val updated = updateChat(messages, method, params)
                if (updated != messages) {
                    messages = updated
                    changed(id)
                }
            }
            return
        }
        when (method) {
            "turn/started" -> {
                if (turn.isBlank()) return
                val prevTurn = activeTurns[id]
                val keepStart = (prevTurn == "" || prevTurn == turn) && id in activeTurnStarts
                activeTurns = activeTurns + (id to turn)
                if (!keepStart) activeTurnStarts = activeTurnStarts + (id to now())
                if (id == selected) {
                    val index = messages.indexOfLast { it.role == "You" && it.status == "inProgress" && it.turnId.isBlank() }
                    if (index >= 0) messages = messages.toMutableList().apply { this[index] = this[index].copy(turnId = turn) }
                }
                changed(id)
            }
            "turn/completed" -> {
                if (turn.isBlank()) return
                if (id !in activeTurns || activeTurns[id] == turn) {
                    activeTurns = activeTurns - id
                    activeTurnStarts = activeTurnStarts - id
                    interruptRejected(id, turn)
                    if (id == selected) {
                        val status = params.optJSONObject("turn")?.optString("status").orEmpty().ifBlank { "completed" }
                        val reported = params.optJSONObject("turn")?.takeUnless { it.isNull("durationMs") }?.optLong("durationMs")?.takeIf { it >= 0 }
                        messages = messages.map { entry ->
                            if (entry.turnId == turn) entry.copy(status = if (entry.role in listOf("You", "plan") || entry.status == "inProgress") status else entry.status,
                                notice = if (entry.role == "You") {
                                    val terminal = eventTurnNotice(params)
                                    if (status != "completed" && terminal?.category in listOf(null, "turn_failed") &&
                                        entry.notice?.retrying == false) entry.notice else terminal
                                } else entry.notice,
                                durationMs = if (entry.role == "You") reported ?: entry.startedAtMs?.let { (now() - it).coerceAtLeast(0) } else entry.durationMs)
                            else if (entry.turnId.isBlank() && entry.role == "command" && entry.status == "inProgress") entry.copy(status = status)
                            else entry
                        }
                    }
                    changed(id)
                }
            }
            "error" -> {
                val target = params.optString("turnId")
                if (id == selected && target.isNotBlank() && activeTurns[id] == target) {
                    val notice = eventTurnNotice(params) ?: return
                    messages = messages.map { if (it.role == "You" && it.turnId == target) it.copy(notice = notice) else it }
                    changed(id)
                }
            }
            "item/started", "item/completed", "item/plan/delta", "item/agentMessage/delta", "item/commandExecution/outputDelta", "item/fileChange/patchUpdated", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded" ->
                if (id == selected) {
                    val target = params.optString("turnId").ifBlank { activeTurns[id].orEmpty() }
                    if (target.isNotBlank() && id in activeTurns && activeTurns[id] != target) return
                    // A terminal turn stays terminal even when its late item arrives after activity was cleared.
                    if (target.isNotBlank() && id !in activeTurns && messages.any { it.turnId == target && it.status in listOf("completed", "interrupted", "failed") }) return
                    messages = messages.map { if (it.turnId == target && it.notice?.retrying == true) it.copy(notice = null) else it }
                    messages = updateChat(messages, method, params.apply { if (optString("turnId").isBlank()) put("turnId", activeTurns[id].orEmpty()) })
                        .map { if (it.role == "You" && it.status == "inProgress" && it.startedAtMs == null) it.copy(startedAtMs = now()) else it }
                    changed(id)
                }
        }
    }

    fun activityJson(): JSONObject = JSONObject().apply { activeTurns.forEach { (id, turn) -> put(id, turn) } }
    fun activityStartsJson(): JSONObject = JSONObject().apply { activeTurnStarts.forEach { (id, startedAt) -> if (id in activeTurns) put(id, startedAt) } }
    fun restoreActivity(data: JSONObject?, starts: JSONObject? = null) {
        activeTurns = data?.keys()?.asSequence()?.filter { it.isNotBlank() }?.mapNotNull { id ->
            (data.opt(id) as? String)?.let { id to it }
        }?.toMap().orEmpty()
        activeTurnStarts = starts?.keys()?.asSequence()?.filter { it in activeTurns }?.mapNotNull { id ->
            val value = starts.opt(id) as? Number ?: return@mapNotNull null
            value.toLong().takeIf { it >= 0 }?.let { id to it }
        }?.toMap().orEmpty()
        stoppingTurns = emptyMap()
        activityVersions.clear()
    }
}
