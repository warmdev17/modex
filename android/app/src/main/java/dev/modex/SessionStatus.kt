package dev.modex

import org.json.JSONObject
import kotlin.math.roundToInt

internal data class RateLimitWindow(val usedPercent: Double?, val windowDurationMins: Long?, val resetsAt: Long?)

internal data class QuotaGroup(val name: String, val primary: RateLimitWindow?, val secondary: RateLimitWindow?)

internal fun usageLimitWarning(limits: JSONObject?, nowSeconds: Long = System.currentTimeMillis() / 1000): String {
    if (limits == null) return ""
    val provider = when (limits.optString("limitId")) {
        "antigravity" -> "Antigravity"
        "opencode" -> "OpenCode"
        "claude" -> "Claude Code"
        else -> "Codex"
    }
    val reached = limits.optString("rateLimitReachedType")
    when (reached) {
        "workspace_owner_credits_depleted", "workspace_member_credits_depleted" -> return "$provider workspace credits are depleted."
        "workspace_owner_usage_limit_reached", "workspace_member_usage_limit_reached" -> return "$provider workspace usage limit reached."
    }
    val windows = listOfNotNull(limits.optJSONObject("primary"), limits.optJSONObject("secondary"))
    val exhausted = windows.filter {
        (it.opt("usedPercent") as? Number)?.toDouble()?.let { percent -> percent.isFinite() && percent >= 100 } == true &&
            ((it.opt("resetsAt") as? Number)?.toLong()?.takeIf { reset -> reset > 0 }?.let { reset -> reset > nowSeconds } ?: true)
    }
    if (exhausted.isEmpty()) {
        return if (reached == "rate_limit_reached" && windows.isEmpty()) "$provider usage limit reached." else ""
    }
    val label = if (exhausted.size > 1) "$provider usage limits reached." else when (exhausted.single().optInt("windowDurationMins")) {
        300 -> "$provider 5-hour usage limit reached."
        10080 -> "$provider weekly usage limit reached."
        else -> "$provider usage limit reached."
    }
    val resets = exhausted.mapNotNull { (it.opt("resetsAt") as? Number)?.toLong()?.takeIf { reset -> reset in 1..Long.MAX_VALUE / 1000 } }
    if (resets.size != exhausted.size) return label
    val formatted = java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.SHORT, java.text.DateFormat.SHORT)
        .format(java.util.Date(resets.max() * 1000))
    return "$label Resets $formatted."
}

internal data class SessionModeOption(val id: String, val label: String, val description: String = "", val model: String = "")

internal fun SessionModeOption.subtitleText(): String? =
    listOf(description, model).filter { it.isNotBlank() }.joinToString(" · ").ifBlank { null }

internal fun validPrimaryAgentMode(mode: String): Boolean {
    val trimmed = mode.trim()
    return trimmed.isNotEmpty() && trimmed.length <= 128 && trimmed.none { it == '\r' || it == '\n' || it == '\u0000' }
}

internal data class SessionStatus(
    val mode: String = "",
    val availableModes: List<SessionModeOption> = emptyList(),
    val model: String = "",
    val effort: String = "",
    val workspace: String = "",
    val provider: String = "",
    val sandbox: String = "",
    val approvalPolicy: String = "",
    val approvalsReviewer: String = "",
    val permissionProfile: String = "",
    val contextTokens: Long? = null,
    val totalTokens: Long? = null,
    val contextWindow: Long? = null,
    val limitId: String = "",
    val limitName: String = "",
    val planType: String = "",
    val primaryLimit: RateLimitWindow? = null,
    val secondaryLimit: RateLimitWindow? = null,
    val quotaGroups: List<QuotaGroup> = emptyList(),
    val creditsRemaining: Double? = null,
)

internal fun maxOfNullableLong(a: Long?, b: Long?): Long? = when {
    a == null -> b
    b == null -> a
    else -> maxOf(a, b)
}

internal fun primaryAgentLabel(status: SessionStatus?, mode: String = status?.mode.orEmpty()): String {
    val active = mode.trim()
    if (active.isEmpty()) return status?.availableModes?.firstOrNull()?.label ?: "Agent"
    return status?.availableModes?.firstOrNull { it.id == active }?.label?.ifBlank { active } ?: active
}

/**
 * Applies a live `thread/tokenUsage/updated` event onto [previous] and reports whether
 * context-window occupancy itself was updated (i.e. compaction reset or both `last` and
 * `modelContextWindow` are known). Total-only updates keep `contextRevision` unchanged so
 * an in-flight `threads/status` snapshot still populates `contextTokens` and `contextWindow`.
 */
internal fun applyTokenUsageUpdate(previous: SessionStatus, params: JSONObject): Pair<SessionStatus, Boolean>? {
    if (!params.has("tokenUsage")) return null
    if (params.isNull("tokenUsage")) {
        return previous.copy(contextTokens = null, contextWindow = null) to true
    }
    val usage = params.optJSONObject("tokenUsage") ?: return null
    val used = (usage.optJSONObject("last")?.opt("totalTokens") as? Number)?.toLong()?.takeIf { it >= 0 }
    val total = (usage.optJSONObject("total")?.opt("totalTokens") as? Number)?.toLong()?.takeIf { it >= 0 }
    val window = (usage.opt("modelContextWindow") as? Number)?.toLong()?.takeIf { it > 0 } ?: previous.contextWindow
    val hasContext = used != null && window != null && window > 0
    if (!hasContext && total == null) return null
    val updated = previous.copy(
        contextTokens = if (hasContext) used else previous.contextTokens,
        totalTokens = total ?: previous.totalTokens,
        contextWindow = if (hasContext) window else previous.contextWindow,
    )
    return updated to hasContext
}

internal data class ModeControl(val label: String, val target: String, val refresh: Boolean, val accented: Boolean, val enabled: Boolean)

internal fun modeControl(mode: String, uncertain: Boolean, changing: Boolean): ModeControl = when {
    changing -> ModeControl("Changing mode…", "", refresh = false, accented = false, enabled = false)
    uncertain -> ModeControl("Mode unknown · Refresh", "", refresh = true, accented = false, enabled = true)
    mode == "plan" -> ModeControl("Plan", "default", refresh = false, accented = true, enabled = true)
    mode == "default" -> ModeControl("Default", "plan", refresh = false, accented = false, enabled = true)
    else -> ModeControl("Enable Plan", "plan", refresh = false, accented = false, enabled = true)
}

internal fun contextSummary(status: SessionStatus?): String {
    val used = status?.contextTokens
    val window = status?.contextWindow
    if (used == null || window == null || window <= 0) return "Context unavailable"
    val format = java.text.NumberFormat.getIntegerInstance(java.util.Locale.US)
    val percent = ((used.toDouble() / window) * 100).coerceIn(0.0, 100.0).toInt()
    return "Context $percent% · ${format.format(used)} / ${format.format(window)}"
}

internal const val IDLE_SESSION_STATUS_POLL_MS = 60_000L
internal const val BUSY_SESSION_STATUS_POLL_MS = 5_000L
internal const val BUSY_ANTIGRAVITY_STATUS_POLL_MS = 15_000L
internal const val SHEET_SESSION_STATUS_POLL_MS = 10_000L
internal const val EXPIRED_WINDOW_RETRY_COOLDOWN_MS = 30_000L

internal fun soonestActiveQuotaResetMs(status: SessionStatus?): Long? {
    if (status == null) return null
    return listOfNotNull(status.primaryLimit, status.secondaryLimit)
        .filter { (it.usedPercent ?: 0.0).let { used -> used.isFinite() && used > 0.0 } }
        .mapNotNull { it.resetsAt?.takeIf { reset -> reset in 1L..(Long.MAX_VALUE / 1000L) } }
        .minOrNull()
        ?.times(1000L)
}

internal fun nextSessionStatusPollDelayMs(
    busy: Boolean,
    showSessionSheet: Boolean,
    antigravity: Boolean,
    status: SessionStatus?,
    nowMs: Long,
    lastExpiredPollMs: Long = 0L,
): Long {
    val baseDelay = when {
        busy && !antigravity -> BUSY_SESSION_STATUS_POLL_MS
        showSessionSheet -> if (antigravity) SHEET_SESSION_STATUS_POLL_MS else BUSY_SESSION_STATUS_POLL_MS
        busy -> BUSY_ANTIGRAVITY_STATUS_POLL_MS
        else -> IDLE_SESSION_STATUS_POLL_MS
    }
    val nextResetMs = soonestActiveQuotaResetMs(status) ?: return baseDelay
    val untilResetMs = nextResetMs - nowMs
    return when {
        untilResetMs <= 0L -> {
            val elapsedSinceRetry = if (lastExpiredPollMs > 0L) (nowMs - lastExpiredPollMs).coerceAtLeast(0L) else EXPIRED_WINDOW_RETRY_COOLDOWN_MS
            val expiredDelay = if (elapsedSinceRetry >= EXPIRED_WINDOW_RETRY_COOLDOWN_MS) 1_000L
            else (EXPIRED_WINDOW_RETRY_COOLDOWN_MS - elapsedSinceRetry).coerceAtLeast(1_000L)
            minOf(baseDelay, expiredDelay)
        }
        else -> minOf(baseDelay, untilResetMs.coerceAtMost(baseDelay) + 2_000L)
    }
}

internal fun headerStatusSummary(status: SessionStatus?): String {
    if (status == null) return "Context unavailable"
    val fiveH = status.usageWindow(5 * 60L)?.remainingPercent()
    val weekly = status.usageWindow(7 * 24 * 60L)?.remainingPercent()
    if (fiveH == null && weekly == null) return contextSummary(status)
    val parts = mutableListOf<String>()
    val used = status.contextTokens
    val window = status.contextWindow
    if (used != null && window != null && window > 0) {
        val percent = ((used.toDouble() / window) * 100).coerceIn(0.0, 100.0).toInt()
        parts += "Context $percent%"
    }
    fiveH?.let { parts += "5h $it%" }
    weekly?.let { parts += "7d $it%" }
    return parts.joinToString(" · ")
}

internal fun contextRemaining(status: SessionStatus): Int? {
    val used = status.contextTokens?.takeIf { it >= 0 } ?: return null
    val window = status.contextWindow?.takeIf { it > 0 } ?: return null
    return ((1.0 - used.toDouble() / window).coerceIn(0.0, 1.0) * 100).roundToInt()
}

internal fun SessionStatus.usageWindow(durationMins: Long): RateLimitWindow? =
    listOfNotNull(primaryLimit, secondaryLimit).firstOrNull { it.windowDurationMins == durationMins }

internal fun RateLimitWindow.remainingPercent(): Int? =
    usedPercent?.takeIf { it.isFinite() }?.let { (100.0 - it.coerceIn(0.0, 100.0)).roundToInt() }

private fun parseLong(value: JSONObject?, key: String): Long? = (value?.opt(key) as? Number)?.toLong()

private fun parseRateLimitWindow(value: JSONObject?): RateLimitWindow? = value?.let {
    RateLimitWindow((it.opt("usedPercent") as? Number)?.toDouble(), parseLong(it, "windowDurationMins"), parseLong(it, "resetsAt"))
}

private fun parseQuotaGroups(limits: JSONObject?): List<QuotaGroup> =
    limits?.optJSONArray("groups")?.let { arr ->
        (0 until arr.length()).mapNotNull { i ->
            val g = arr.optJSONObject(i) ?: return@mapNotNull null
            val name = g.optString("name").trim()
            if (name.isEmpty()) return@mapNotNull null
            val p = parseRateLimitWindow(g.optJSONObject("primary"))
            val s = parseRateLimitWindow(g.optJSONObject("secondary"))
            if (p == null && s == null) null else QuotaGroup(name, p, s)
        }
    }.orEmpty()

private fun parseCreditsRemaining(limits: JSONObject?): Double? =
    (limits?.optJSONObject("credits")?.opt("remaining") as? Number)?.toDouble()?.takeIf { it.isFinite() && it >= 0.0 }

internal fun SessionStatus.withRateLimits(limits: JSONObject): SessionStatus = copy(
    limitId = limits.optString("limitId"),
    limitName = limits.optString("limitName"),
    planType = limits.optString("planType"),
    primaryLimit = parseRateLimitWindow(limits.optJSONObject("primary")),
    secondaryLimit = parseRateLimitWindow(limits.optJSONObject("secondary")),
    quotaGroups = parseQuotaGroups(limits),
    creditsRemaining = parseCreditsRemaining(limits),
)

private fun sameLimitBucket(previous: String, incoming: String): Boolean =
    (previous.isBlank() || previous == CODEX_AGENT) && (incoming.isBlank() || incoming == CODEX_AGENT)

internal fun mergeRateLimitWindow(
    previous: RateLimitWindow?,
    incoming: RateLimitWindow?,
    nowSeconds: Long = System.currentTimeMillis() / 1000,
): RateLimitWindow? {
    if (incoming == null || previous == null) return incoming
    val prevUsed = previous.usedPercent?.takeIf { it.isFinite() } ?: return incoming
    val nextUsed = incoming.usedPercent?.takeIf { it.isFinite() } ?: return incoming
    val prevReset = previous.resetsAt?.takeIf { it > 0L } ?: return incoming
    val nextReset = incoming.resetsAt?.takeIf { it > 0L } ?: return incoming
    if (previous.windowDurationMins == null || previous.windowDurationMins != incoming.windowDurationMins) {
        return incoming
    }
    // Same active fixed window (allowing ±60s server skew): keep higher usage against out-of-order subagent events.
    val sameWindow = prevReset > nowSeconds && kotlin.math.abs(nextReset - prevReset) <= 60L
    if (!sameWindow || nextUsed >= prevUsed) return incoming
    return incoming.copy(usedPercent = prevUsed, resetsAt = maxOf(prevReset, nextReset))
}

internal fun mergeSessionRateLimits(
    previous: SessionStatus?,
    incoming: SessionStatus,
    nowSeconds: Long = System.currentTimeMillis() / 1000,
): SessionStatus {
    if (previous == null || !sameLimitBucket(previous.limitId, incoming.limitId)) return incoming
    val samePlan = previous.planType.isBlank() || incoming.planType.isBlank() || previous.planType == incoming.planType
    if (!samePlan) return incoming
    val prevPrimary = incoming.primaryLimit?.windowDurationMins?.let(previous::usageWindow) ?: previous.primaryLimit
    val prevSecondary = incoming.secondaryLimit?.windowDurationMins?.let(previous::usageWindow) ?: previous.secondaryLimit
    return incoming.copy(
        primaryLimit = mergeRateLimitWindow(prevPrimary, incoming.primaryLimit, nowSeconds),
        secondaryLimit = mergeRateLimitWindow(prevSecondary, incoming.secondaryLimit, nowSeconds),
    )
}

internal fun SessionStatus.mergeRateLimits(
    limits: JSONObject,
    nowSeconds: Long = System.currentTimeMillis() / 1000,
): SessionStatus = mergeSessionRateLimits(this, withRateLimits(limits), nowSeconds)

internal fun mergeRateLimitSnapshot(
    previous: JSONObject?,
    incoming: JSONObject,
    nowSeconds: Long = System.currentTimeMillis() / 1000,
): JSONObject {
    if (previous == null) return incoming
    val prevStatus = SessionStatus().withRateLimits(previous)
    val merged = prevStatus.mergeRateLimits(incoming, nowSeconds)
    if (merged.primaryLimit == parseRateLimitWindow(incoming.optJSONObject("primary")) &&
        merged.secondaryLimit == parseRateLimitWindow(incoming.optJSONObject("secondary"))
    ) {
        return incoming
    }
    val copy = JSONObject(incoming.toString())
    fun patch(key: String, window: RateLimitWindow?) {
        val raw = copy.optJSONObject(key) ?: return
        val w = window ?: return
        w.usedPercent?.let { raw.put("usedPercent", it) }
        w.resetsAt?.let { raw.put("resetsAt", it) }
    }
    patch("primary", merged.primaryLimit)
    patch("secondary", merged.secondaryLimit)
    return copy
}

private fun parseAvailableModes(session: JSONObject?): List<SessionModeOption>? {
    if (session == null || !session.has("available_modes")) return null
    val arr = session.optJSONArray("available_modes") ?: return emptyList()
    return (0 until arr.length()).mapNotNull { i ->
        val item = arr.optJSONObject(i) ?: return@mapNotNull null
        val id = item.optString("id").trim()
        if (!validPrimaryAgentMode(id)) return@mapNotNull null
        val label = item.optString("label").trim().ifBlank { id }
        val description = item.optString("description").trim()
        val model = item.optString("model").trim()
        SessionModeOption(id, label, description, model)
    }.distinctBy { it.id }
}

internal fun readSessionStatus(result: JSONObject, previous: SessionStatus? = null): SessionStatus {
    val session = result.optJSONObject("session") ?: result
    val thread = session.optJSONObject("thread")
    val usage = result.optJSONObject("token_usage")
    val limits = result.optJSONObject("rate_limits")
    val preserveMetrics = !result.has("token_usage") && !result.has("rate_limits")
    val parsedModes = parseAvailableModes(session)
    return SessionStatus(
        mode = session.optString("collaboration_mode"),
        availableModes = parsedModes ?: previous?.availableModes.orEmpty(),
        model = session.optString("model"),
        effort = session.optString("effort"),
        workspace = thread?.optString("cwd").orEmpty(),
        provider = thread?.optString("modelProvider").orEmpty(),
        sandbox = session.optString("sandbox"),
        approvalPolicy = session.optString("approval_policy"),
        approvalsReviewer = session.optString("approvals_reviewer"),
        permissionProfile = session.optString("permission_profile"),
        contextTokens = if (preserveMetrics) previous?.contextTokens else parseLong(usage?.optJSONObject("last"), "totalTokens"),
        totalTokens = if (preserveMetrics) previous?.totalTokens else parseLong(usage?.optJSONObject("total"), "totalTokens"),
        contextWindow = if (preserveMetrics) previous?.contextWindow else parseLong(usage, "modelContextWindow"),
        limitId = if (preserveMetrics) previous?.limitId.orEmpty() else limits?.optString("limitId").orEmpty(),
        limitName = if (preserveMetrics) previous?.limitName.orEmpty() else limits?.optString("limitName").orEmpty(),
        planType = if (preserveMetrics) previous?.planType.orEmpty() else limits?.optString("planType").orEmpty(),
        primaryLimit = if (preserveMetrics) previous?.primaryLimit else parseRateLimitWindow(limits?.optJSONObject("primary")),
        secondaryLimit = if (preserveMetrics) previous?.secondaryLimit else parseRateLimitWindow(limits?.optJSONObject("secondary")),
        quotaGroups = if (preserveMetrics) previous?.quotaGroups.orEmpty() else parseQuotaGroups(limits),
        creditsRemaining = if (preserveMetrics) previous?.creditsRemaining else parseCreditsRemaining(limits),
    )
}

internal fun threadModeParams(
    thread: String,
    workspace: String,
    mode: String,
    model: String,
    effort: String,
    agent: String = CODEX_AGENT,
    namedModes: Boolean = (agent == OPENCODE_AGENT),
): JSONObject {
    if (namedModes) {
        require(thread.isNotBlank() && workspace.isNotBlank() && validPrimaryAgentMode(mode))
        return JSONObject().put("thread_id", thread).put("workspace", workspace).put("mode", mode.trim()).apply {
            if (model.isNotBlank() && validModelId(model)) put("model", model.trim())
            if (effort.isNotBlank() && validEffort(effort)) put("effort", effort)
        }
    }
    require(thread.isNotBlank() && workspace.isNotBlank() && mode in listOf("default", "plan") && validModelId(model) && validEffort(effort))
    return JSONObject().put("thread_id", thread).put("workspace", workspace).put("mode", mode).put("model", model).apply {
        if (effort.isNotBlank()) put("effort", effort)
    }
}
