package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject

internal fun shouldClearInactiveTurnOnInterruptError(detail: String): Boolean =
    detail.trim().equals("turn is no longer active", ignoreCase = true)

internal enum class ExecutionPhase {
    IDLE,
    WORKING,
    WAITING_SUBAGENTS,
    WAITING_DECISION;

    companion object {
        fun fromWire(raw: String?): ExecutionPhase = when (raw?.trim()?.lowercase()) {
            null, "", "idle" -> IDLE
            "working" -> WORKING
            "waiting_subagents" -> WAITING_SUBAGENTS
            "waiting_decision" -> WAITING_DECISION
            else -> WORKING
        }
    }
}

internal data class ThreadExecution(
    val turnId: String,
    val phase: ExecutionPhase = ExecutionPhase.WORKING,
    val startedAtMs: Long? = null,
    val activeSubagents: Int = 0,
)

/** Keep navigation separate from worker activity; history stays authoritative on the host. */
internal class SessionState(private val now: () -> Long = System::currentTimeMillis) {
    var selected by mutableStateOf(""); private set
    var messages by mutableStateOf(emptyList<ChatEntry>()); private set
    private var executions by mutableStateOf(emptyMap<String, ThreadExecution>())
    private var stoppingTurns by mutableStateOf(emptyMap<String, String>())
    val stopping: Boolean get() = selected in stoppingTurns
    private val activityVersions = LinkedHashMap<String, Long>()
    val runningThreads: Set<String> get() = executions.keys
    val activeTurnId: String get() = executions[selected]?.turnId.orEmpty()
    val activeTurnStartedAtMs: Long? get() = executions[selected]?.startedAtMs
    val executionPhase: ExecutionPhase get() = executions[selected]?.phase ?: ExecutionPhase.IDLE
    val activeSubagentsCount: Int get() = executions[selected]?.activeSubagents ?: 0
    val busy: Boolean get() = selected in executions

    fun executionFor(id: String): ThreadExecution? = executions[id]

    fun clearSelection() { selected = ""; messages = emptyList() }
    fun open(id: String) { clearSelection(); selected = id }
    fun reset() { clearSelection(); executions = emptyMap(); stoppingTurns = emptyMap(); activityVersions.clear() }
    fun activityVersion(id: String): Long = activityVersions[id] ?: 0
    private fun changed(id: String) {
        val next = (activityVersions.remove(id) ?: 0L) + 1L
        activityVersions[id] = next
        if (activityVersions.size > MAX_TRACKED_ACTIVITY_VERSIONS) {
            val iter = activityVersions.entries.iterator()
            while (iter.hasNext() && activityVersions.size > MAX_TRACKED_ACTIVITY_VERSIONS) {
                val entry = iter.next()
                if (entry.key != selected && entry.key !in executions && entry.key !in stoppingTurns) {
                    iter.remove()
                }
            }
        }
    }

    private fun resolveActiveStart(id: String, effectiveTurn: String, elapsedMs: Long?, entries: List<ChatEntry>): Long? {
        if (elapsedMs != null && elapsedMs > 0) return (now() - elapsedMs).coerceAtLeast(0)
        val fromEntries = entries.firstOrNull {
            it.role == "You" && it.startedAtMs != null &&
                ((effectiveTurn.isNotBlank() && it.turnId == effectiveTurn) || it.status == "inProgress")
        }?.startedAtMs ?: entries.lastOrNull {
            it.startedAtMs != null &&
                ((effectiveTurn.isNotBlank() && it.turnId == effectiveTurn) || it.status == "inProgress")
        }?.startedAtMs
        if (fromEntries != null) return fromEntries
        val prev = executions[id]
        if (prev != null && (prev.turnId == effectiveTurn || prev.turnId.isBlank() || effectiveTurn.isBlank())) {
            return prev.startedAtMs
        }
        if (elapsedMs != null && elapsedMs == 0L) return now().coerceAtLeast(0)
        return null
    }

    private fun resolveActivePhase(id: String, effectiveTurn: String, rawPhase: String): ExecutionPhase {
        val parsed = ExecutionPhase.fromWire(rawPhase)
        if (parsed != ExecutionPhase.IDLE) return parsed
        val prev = executions[id]
        if (prev != null && prev.phase != ExecutionPhase.IDLE &&
            (prev.turnId == effectiveTurn || prev.turnId.isBlank() || effectiveTurn.isBlank())) {
            return prev.phase
        }
        return ExecutionPhase.WORKING
    }

    private fun resolveActiveSubagents(
        prev: ThreadExecution?,
        resolvedPhase: ExecutionPhase,
        timelineSource: List<ChatEntry>,
        effectiveTurn: String,
    ): Int {
        val liveSubagents = countRunningAgents(timelineSource, effectiveTurn, connected = true)
        return when {
            resolvedPhase == ExecutionPhase.WAITING_SUBAGENTS ->
                maxOf(prev?.activeSubagents?.takeIf { it > 0 } ?: 1, liveSubagents)
            liveSubagents > 0 -> liveSubagents
            timelineSource.any { it.agentActivity != null } -> 0
            else -> prev?.activeSubagents ?: 0
        }
    }

    fun reconcileActivity(
        id: String,
        active: Boolean,
        turn: String,
        expected: Long,
        activeTurnElapsedMs: Long? = null,
        entries: List<ChatEntry> = emptyList(),
        executionPhaseRaw: String = "",
    ) {
        if (expected != activityVersion(id)) return
        val prev = executions[id]
        val effectiveTurn = turn.ifBlank { prev?.turnId.orEmpty() }
        if (active) {
            val timelineSource = if (entries.isNotEmpty()) {
                if (id == selected) preserveLiveSubagents(entries, messages, effectiveTurn, busy = true) else entries
            } else if (id == selected) {
                messages
            } else {
                emptyList()
            }
            val resolvedStart = resolveActiveStart(id, effectiveTurn, activeTurnElapsedMs, timelineSource)
            val resolvedPhase = resolveActivePhase(id, effectiveTurn, executionPhaseRaw)
            val subagents = resolveActiveSubagents(prev, resolvedPhase, timelineSource, effectiveTurn)
            executions = executions + (id to ThreadExecution(effectiveTurn, resolvedPhase, resolvedStart, subagents))
        } else {
            executions = executions - id
        }
        if (!active || stoppingTurns[id] != effectiveTurn) stoppingTurns = stoppingTurns - id
        changed(id)
    }

    fun remove(id: String) {
        executions = executions - id; stoppingTurns = stoppingTurns - id
        activityVersions.remove(id)
        if (selected == id) clearSelection()
    }

    fun pruneThreadIds(ids: Set<String>) {
        if (ids.isEmpty()) return
        ids.forEach { activityVersions.remove(it) }
        val matched = ids.filter { it in executions || it in stoppingTurns }.toSet()
        if (matched.isEmpty()) return
        executions = executions - matched
        stoppingTurns = stoppingTurns - matched
    }

    fun loadHistory(
        id: String,
        entries: List<ChatEntry>,
        active: Boolean,
        expectedActivityVersion: Long? = null,
        activeTurnId: String = "",
        activeTurnElapsedMs: Long? = null,
        executionPhaseRaw: String = "",
    ) {
        if (id != selected) return
        val prev = executions[id]
        val versionMatches = expectedActivityVersion == null || expectedActivityVersion == activityVersion(id)
        val effectiveActive = if (versionMatches) active else prev != null
        val effectiveTurn = activeTurnId.ifBlank { prev?.turnId.orEmpty() }
        val mergedEntries = preserveLiveSubagents(
            incoming = entries,
            existing = messages,
            activeTurn = effectiveTurn,
            busy = effectiveActive,
        )
        messages = mergedEntries
        // An older history response cannot undo a newer live turn event.
        if (versionMatches) {
            if (!active || (activeTurnId.isNotBlank() && stoppingTurns[id] != activeTurnId)) stoppingTurns = stoppingTurns - id
            if (active) {
                val resolvedStart = resolveActiveStart(id, effectiveTurn, activeTurnElapsedMs, mergedEntries)
                val resolvedPhase = resolveActivePhase(id, effectiveTurn, executionPhaseRaw)
                val subagents = resolveActiveSubagents(prev, resolvedPhase, mergedEntries, effectiveTurn)
                executions = executions + (id to ThreadExecution(effectiveTurn, resolvedPhase, resolvedStart, subagents))
            } else {
                executions = executions - id
            }
        }
    }

    fun sent(entry: ChatEntry) {
        check(selected.isNotBlank() && !busy)
        val started = now()
        messages = messages + entry.copy(id = entry.id.ifBlank { "local-${java.util.UUID.randomUUID()}" }, status = "inProgress", startedAtMs = started)
        executions = executions + (selected to ThreadExecution(turnId = "", phase = ExecutionPhase.WORKING, startedAtMs = started))
        changed(selected)
    }

    fun rejectTurn(id: String) {
        if (executions[id]?.turnId == "") {
            executions = executions - id; changed(id)
            if (id == selected) messages = messages.map { if (it.role == "You" && it.status == "inProgress" && it.turnId.isBlank()) it.copy(status = "failed", durationMs = it.startedAtMs?.let { start -> (now() - start).coerceAtLeast(0) }) else it }
        }
    }

    fun requestStop(): JSONObject? {
        val turn = executions[selected]?.turnId.orEmpty()
        if (turn.isBlank() || stopping) return null
        stoppingTurns = stoppingTurns + (selected to turn)
        return JSONObject().put("thread_id", selected).put("turn_id", turn)
    }

    fun interruptRejected(id: String, turn: String) {
        if (stoppingTurns[id] == turn) stoppingTurns = stoppingTurns - id
    }

    fun clearInactiveTurn(id: String, turn: String): Boolean {
        interruptRejected(id, turn)
        if (turn.isNotBlank() && executions[id]?.turnId == turn) {
            executions = executions - id
            changed(id)
            return true
        }
        return false
    }

    fun acknowledgeTurn(id: String, turn: JSONObject) {
        if (executions[id]?.turnId == "") event("turn/started", JSONObject().put("threadId", id).put("turn", turn))
    }

    fun updateExecution(
        id: String,
        turnId: String,
        phaseRaw: String,
        activeSubagents: Int = 0,
        elapsedMs: Long? = null,
    ) {
        if (id.isBlank()) return
        val phase = ExecutionPhase.fromWire(phaseRaw)
        val prev = executions[id]
        val effectiveTurn = turnId.ifBlank { prev?.turnId.orEmpty() }
        if (phase == ExecutionPhase.IDLE) {
            if (prev != null && (effectiveTurn.isBlank() || prev.turnId == effectiveTurn)) {
                executions = executions - id
                interruptRejected(id, prev.turnId)
                changed(id)
            }
            return
        }
        val startedAt = when {
            prev != null && (prev.turnId == effectiveTurn || prev.turnId.isBlank() || effectiveTurn.isBlank()) && prev.startedAtMs != null ->
                prev.startedAtMs
            elapsedMs != null && elapsedMs >= 0 -> (now() - elapsedMs).coerceAtLeast(0)
            else -> now()
        }
        executions = executions + (id to ThreadExecution(effectiveTurn, phase, startedAt, activeSubagents.coerceAtLeast(0)))
        changed(id)
    }

    fun event(method: String, params: JSONObject) {
        val id = params.optString("threadId").ifBlank { params.optString("thread_id") }
        if (id.isBlank()) return
        if (method == "thread/execution/updated") {
            val turn = params.optString("turnId").ifBlank { params.optString("turn_id") }
            val phase = params.optString("phase")
            val activeSubagents = params.optInt("activeSubagents", params.optInt("active_subagents", 0))
            val elapsedMs = params.takeUnless { it.isNull("elapsedMs") }?.optLong("elapsedMs")?.takeIf { it >= 0 }
                ?: params.takeUnless { it.isNull("elapsed_ms") }?.optLong("elapsed_ms")?.takeIf { it >= 0 }
            updateExecution(id, turn, phase, activeSubagents, elapsedMs)
            return
        }
        val turn = params.optJSONObject("turn")?.optString("id").orEmpty()
        if ((method == "item/started" || method == "item/updated" || method == "item/completed") &&
            params.optJSONObject("item")?.optString("type") == "agentActivity") {
            // A child can finish after the parent turn or while the next parent turn is active.
            if (id == selected) {
                val rawItem = params.optJSONObject("item") ?: return
                val effectiveTurn = params.optString("turnId")
                    .ifBlank { params.optString("turn_id") }
                    .ifBlank { turn }
                    .ifBlank { executions[id]?.turnId.orEmpty() }
                    .ifBlank { "live" }
                val normalizedItem = JSONObject(rawItem.toString()).put("live", true)
                val normalizedParams = JSONObject(params.toString())
                    .put("turnId", effectiveTurn)
                    .put("item", normalizedItem)
                val updateMethod = if (method == "item/updated") "item/completed" else method
                val updated = updateChat(messages, updateMethod, normalizedParams, nowMs = now())
                if (updated != messages) {
                    messages = updated
                    val prevExec = executions[id]
                    if (prevExec != null) {
                        val liveCount = countRunningAgents(updated, prevExec.turnId, connected = true)
                        executions = executions + (id to prevExec.copy(activeSubagents = liveCount))
                    }
                    changed(id)
                }
            }
            return
        }
        when (method) {
            "turn/started" -> {
                if (turn.isBlank()) return
                val prev = executions[id]
                val keepStart = prev != null && (prev.turnId == "" || prev.turnId == turn) && prev.startedAtMs != null
                val startedAt = if (keepStart) prev!!.startedAtMs else now()
                val keptSubagents = prev?.takeIf { it.turnId == "" || it.turnId == turn }?.activeSubagents ?: 0
                executions = executions + (id to ThreadExecution(turnId = turn, phase = ExecutionPhase.WORKING, startedAtMs = startedAt, activeSubagents = keptSubagents))
                if (id == selected) {
                    val index = messages.indexOfLast { it.role == "You" && it.status == "inProgress" && it.turnId.isBlank() }
                    if (index >= 0) messages = messages.toMutableList().apply { this[index] = this[index].copy(turnId = turn) }
                }
                changed(id)
            }
            "turn/completed" -> {
                if (turn.isBlank()) return
                val prev = executions[id]
                if (prev == null || prev.turnId == turn) {
                    executions = executions - id
                    interruptRejected(id, turn)
                    if (id == selected) {
                        val status = params.optJSONObject("turn")?.optString("status").orEmpty().ifBlank { "completed" }
                        val reported = params.optJSONObject("turn")?.takeUnless { it.isNull("durationMs") }?.optLong("durationMs")?.takeIf { it >= 0 }
                        val planItemId = if (status == "completed") {
                            params.optJSONObject("notification_context")
                                ?.optJSONObject("pending_plan")
                                ?.optString("item_id")
                                .orEmpty()
                        } else ""
                        val hasExactPlanItem = planItemId.isNotBlank() && messages.any { it.turnId == turn && it.id == planItemId }
                        val fallbackPlanAssistantId = if (planItemId.isNotBlank() && !hasExactPlanItem) {
                            messages.lastOrNull { it.turnId == turn && it.role == "Codex" }?.id.orEmpty()
                        } else ""
                        messages = messages.map { entry ->
                            if (entry.turnId == turn) entry.copy(status = if (entry.role in listOf("You", "plan") || entry.status == "inProgress") status else entry.status,
                                notice = if (entry.role == "You") {
                                    val terminal = eventTurnNotice(params)
                                    if (status != "completed" && terminal?.category in listOf(null, "turn_failed") &&
                                        entry.notice?.retrying == false) entry.notice else terminal
                                } else entry.notice,
                                durationMs = when {
                                    entry.role == "You" -> reported ?: entry.startedAtMs?.let { (now() - it).coerceAtLeast(0) }
                                    entry.status == "inProgress" && entry.durationMs == null -> entry.startedAtMs?.let { (now() - it).coerceAtLeast(0) }
                                    else -> entry.durationMs
                                },
                                planProposal = entry.planProposal || (planItemId.isNotBlank() && entry.role == "Codex" && (entry.id == planItemId || (fallbackPlanAssistantId.isNotBlank() && entry.id == fallbackPlanAssistantId))))
                            else if (entry.turnId.isBlank() && entry.role == "command" && entry.status == "inProgress") {
                                entry.copy(
                                    status = status,
                                    durationMs = entry.durationMs ?: entry.startedAtMs?.let { (now() - it).coerceAtLeast(0) },
                                )
                            }
                            else entry
                        }
                    }
                    changed(id)
                }
            }
            "error" -> {
                val target = params.optString("turnId")
                if (id == selected && target.isNotBlank() && executions[id]?.turnId == target) {
                    val notice = eventTurnNotice(params) ?: return
                    messages = messages.map { if (it.role == "You" && it.turnId == target) it.copy(notice = notice) else it }
                    changed(id)
                }
            }
            "item/started", "item/completed", "item/plan/delta", "item/agentMessage/delta", "item/commandExecution/outputDelta", "item/fileChange/patchUpdated", "item/reasoning/summaryTextDelta", "item/reasoning/summaryPartAdded" ->
                if (id == selected) {
                    val currentTurn = executions[id]?.turnId.orEmpty()
                    val target = params.optString("turnId").ifBlank { currentTurn }
                    if (target.isNotBlank() && id in executions && currentTurn != target) return
                    // A terminal turn stays terminal even when its late item arrives after activity was cleared.
                    if (target.isNotBlank() && id !in executions && messages.any { it.turnId == target && it.status in listOf("completed", "interrupted", "failed") }) return
                    val clearedNotice = if (messages.any { it.turnId == target && it.notice?.retrying == true }) {
                        messages.map { if (it.turnId == target && it.notice?.retrying == true) it.copy(notice = null) else it }
                    } else {
                        messages
                    }
                    val updated = updateChat(clearedNotice, method, params.apply { if (optString("turnId").isBlank()) put("turnId", currentTurn) }, nowMs = now())
                    messages = if (updated.any { it.role == "You" && it.status == "inProgress" && it.startedAtMs == null }) {
                        updated.map { if (it.role == "You" && it.status == "inProgress" && it.startedAtMs == null) it.copy(startedAtMs = now()) else it }
                    } else {
                        updated
                    }
                    changed(id)
                }
        }
    }

    fun activityJson(): JSONObject = JSONObject().apply { executions.forEach { (id, exec) -> put(id, exec.turnId) } }
    fun activityStartsJson(): JSONObject = JSONObject().apply {
        executions.forEach { (id, exec) -> exec.startedAtMs?.let { put(id, it) } }
    }
    fun restoreActivity(data: JSONObject?, starts: JSONObject? = null) {
        val turns = data?.keys()?.asSequence()?.filter { it.isNotBlank() }?.mapNotNull { id ->
            (data.opt(id) as? String)?.let { id to it }
        }?.toMap().orEmpty()
        val startMap = starts?.keys()?.asSequence()?.filter { it in turns }?.mapNotNull { id ->
            val value = starts.opt(id) as? Number ?: return@mapNotNull null
            value.toLong().takeIf { it >= 0 }?.let { id to it }
        }?.toMap().orEmpty()
        executions = turns.mapValues { (id, turn) ->
            ThreadExecution(turnId = turn, phase = ExecutionPhase.WORKING, startedAtMs = startMap[id])
        }
        stoppingTurns = emptyMap()
        activityVersions.clear()
    }

    private companion object {
        const val MAX_TRACKED_ACTIVITY_VERSIONS = 512
    }
}
