package dev.modex

import org.json.JSONArray
import org.json.JSONObject

internal data class AgentTarget(
    val id: String,
    val label: String,
    val status: String,
    val openable: Boolean? = null,
)

internal data class AgentActivity(val action: String, val targets: List<AgentTarget>, val live: Boolean = false) {
    fun toJson() = JSONObject().put("action", action).put("targets", JSONArray().apply {
        targets.forEach { target ->
            put(JSONObject().put("id", target.id).put("label", target.label).put("status", target.status).apply {
                target.openable?.let { put("openable", it) }
            })
        }
    })

    companion object {
        fun read(item: JSONObject?): AgentActivity? {
            val action = item?.optString("action") ?: return null
            if (action !in setOf("started", "assigned", "interacted", "resumed", "waited", "stopRequested", "completed", "interrupted")) return null
            val targets = item.optJSONArray("targets") ?: return null
            val agents = (0 until minOf(targets.length(), 64)).mapNotNull { index ->
                val target = targets.optJSONObject(index) ?: return@mapNotNull null
                val id = (target.opt("id") as? String)?.takeIf { it.isNotBlank() && it.length <= 128 } ?: return@mapNotNull null
                val label = (target.opt("label") as? String).orEmpty().take(96)
                val status = (target.opt("status") as? String).orEmpty()
                val openable = target.opt("openable") as? Boolean
                AgentTarget(
                    id = id,
                    label = label,
                    status = status.takeIf { it in setOf("unknown", "pendingInit", "running", "completed", "invocationCompleted", "errored", "interrupted", "shutdown", "notFound") }.orEmpty(),
                    openable = openable,
                )
            }.distinctBy { it.id }
            return agents.takeIf { it.isNotEmpty() }?.let { AgentActivity(action, it, live = item.optBoolean("live", false)) }
        }
    }
}

internal data class AgentTimeline(
    val id: String,
    val label: String,
    val status: String,
    val milestones: List<String>,
    val openable: Boolean? = null,
)

internal fun agentTimeline(
    entries: List<ChatEntry>,
    activeTurn: String,
    connected: Boolean,
    lang: ResolvedLanguage = ModexI18n.current(),
): List<AgentTimeline> {
    data class Progress(
        var name: String = "", var status: String = "unknown", var observedTurn: String = "", var observedLive: Boolean = false,
        var openable: Boolean? = null,
        val milestones: MutableList<String> = mutableListOf(),
    )
    val agents = linkedMapOf<String, Progress>()
    entries.forEach { entry ->
        val activity = entry.agentActivity ?: return@forEach
        val isSummary = ":summary:" in entry.id || entry.id.trim().endsWith(":summary")
        activity.targets.forEach { target ->
            val agent = agents.getOrPut(target.id) { Progress() }
            if (target.label.isNotBlank()) agent.name = target.label
            if (target.openable != null) agent.openable = target.openable
            val status = target.status.ifBlank {
                if (activity.action in setOf("assigned", "resumed")) "unknown" else ""
            }
            val milestone = when (activity.action) {
                "started" -> trNow("Started", "Bắt đầu", lang)
                "assigned" -> trNow("Received a task", "Đã nhận nhiệm vụ", lang)
                "interacted" -> trNow("Interaction", "Tương tác", lang)
                "resumed" -> trNow("Resumed", "Đã tiếp tục", lang)
                "stopRequested" -> trNow("Stop requested", "Đã yêu cầu dừng", lang)
                else -> null
            }
            fun add(label: String) {
                if (agent.milestones.lastOrNull() != label) agent.milestones.add(label)
            }
            if (!isSummary || agent.milestones.isEmpty()) {
                milestone?.let(::add)
            }
            if (status.isNotEmpty()) {
                if (status != agent.status && status !in setOf("unknown", "pendingInit") &&
                    !(status == "running" && activity.action == "started")) {
                    add(agentStatusLabel(status, lang))
                }
                agent.status = status
                agent.observedTurn = entry.turnId
                agent.observedLive = activity.live
            }
        }
    }
    return agents.map { (id, agent) ->
        val fresh = connected && (agent.observedLive || (activeTurn.isNotBlank() && agent.observedTurn == activeTurn))
        val status = if (!fresh && agent.status in setOf("running", "pendingInit")) "unknown" else agent.status
        AgentTimeline(id, agent.name.ifBlank { "Agent ${id.takeLast(8)}" }, status, agent.milestones, agent.openable)
    }
}

internal fun showAgentActivityButton(sessionAgent: String, agents: List<AgentTimeline>): Boolean =
    validRuntimeId(sessionAgent) && agents.isNotEmpty()

internal fun showAgentActivityButton(capabilities: BackendCapabilities, agents: List<AgentTimeline>): Boolean =
    capabilities.subagents && agents.isNotEmpty()

internal fun canOpenAgentConversation(sessionAgent: String, agentId: String, openable: Boolean? = null): Boolean =
    openable ?: legacyCanOpenSubagent(sessionAgent, agentId)

internal fun canOpenAgentConversation(sessionAgent: String, target: AgentTimeline): Boolean =
    canOpenAgentConversation(sessionAgent, target.id, target.openable)

internal enum class AgentActivityFilter { ALL, RUNNING, DONE }

internal const val DEFAULT_VISIBLE_FINISHED_AGENTS = 5

internal fun AgentTimeline.isActiveAgent(): Boolean = status in setOf("running", "pendingInit")

internal data class AgentActivityPartition(
    val totalCount: Int,
    val runningCount: Int,
    val doneCount: Int,
    val visibleAgents: List<AgentTimeline>,
    val hiddenCount: Int,
    val canCollapse: Boolean,
)

internal fun partitionAgentActivity(
    agents: List<AgentTimeline>,
    filter: AgentActivityFilter,
    showAllFinished: Boolean,
    collapsedLimit: Int = DEFAULT_VISIBLE_FINISHED_AGENTS,
): AgentActivityPartition {
    val running = agents.asReversed().filter { it.isActiveAgent() }
    val done = agents.asReversed().filterNot { it.isActiveAgent() }
    val limit = collapsedLimit.coerceAtLeast(1)
    val (visibleAgents, hiddenCount, canCollapse) = when (filter) {
        AgentActivityFilter.RUNNING -> Triple(running, 0, false)
        AgentActivityFilter.DONE -> {
            val visibleDone = if (showAllFinished || done.size <= limit) done else done.take(limit)
            Triple(visibleDone, done.size - visibleDone.size, showAllFinished && done.size > limit)
        }
        AgentActivityFilter.ALL -> {
            val visibleDone = if (showAllFinished || done.size <= limit) done else done.take(limit)
            Triple(running + visibleDone, done.size - visibleDone.size, showAllFinished && done.size > limit)
        }
    }
    return AgentActivityPartition(
        totalCount = agents.size,
        runningCount = running.size,
        doneCount = done.size,
        visibleAgents = visibleAgents,
        hiddenCount = hiddenCount,
        canCollapse = canCollapse,
    )
}

internal fun agentStatusLabel(status: String, lang: ResolvedLanguage = ModexI18n.current()): String = when (status) {
    "pendingInit" -> trNow("Starting", "Đang khởi động", lang)
    "running" -> trNow("Running", "Đang chạy", lang)
    "completed" -> trNow("Completed", "Hoàn tất", lang)
    "invocationCompleted" -> trNow("Invocation completed", "Đã xong lượt gọi", lang)
    "errored" -> trNow("Error", "Lỗi", lang)
    "interrupted" -> trNow("Interrupted", "Đã dừng", lang)
    "shutdown" -> trNow("Stopped", "Đã tắt", lang)
    "notFound" -> trNow("Unavailable", "Không khả dụng", lang)
    else -> trNow("Status unknown", "Chưa rõ trạng thái", lang)
}
