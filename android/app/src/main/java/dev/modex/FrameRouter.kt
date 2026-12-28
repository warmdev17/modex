package dev.modex

import org.json.JSONArray
import org.json.JSONObject

internal const val CHOOSE_OPENCODE_PROVIDER = "Multiple OpenCode providers offer this model. Choose the provider in the model picker."

internal fun takeoverTarget(method: String, detail: String, target: String): String =
    if (method == "threads/resume" && detail.contains("active_writer", true)) target else ""

internal fun validTurnAcknowledgement(result: JSONObject): Boolean =
    (result.optJSONObject("turn")?.opt("id") as? String)?.isNotBlank() == true

internal fun validSteerAcknowledgement(result: JSONObject, expectedTurn: String): Boolean =
    expectedTurn.isNotBlank() && result.opt("turnId") == expectedTurn

internal fun isTurnSteerAcknowledged(result: JSONObject, expectedTurn: String, strictSessionOptions: Boolean): Boolean =
    if (expectedTurn.isNotBlank() && strictSessionOptions) {
        validSteerAcknowledgement(result, expectedTurn)
    } else {
        result.optString("turnId").isNotBlank() || !result.optJSONObject("turn")?.optString("id").isNullOrBlank()
    }

internal fun explainHostRejection(method: String, detail: String, agent: String = CODEX_AGENT): String {
    return when {
        isHostDrainingError(detail) ->
            "Host reload is draining active work. Wait for reconnect to complete, or cancel reload in Host settings."
        method == "projects/create" -> when {
            detail.contains("permission denied", ignoreCase = true) ->
                "Permission denied. Choose a folder your host user can write to without sudo."
            detail.contains("folder already exists", ignoreCase = true) ->
                "Folder already exists. Pick a different folder name or switch to Existing folder."
            detail.contains("project already exists", ignoreCase = true) ->
                "A project is already registered for this folder."
            detail.contains("git is not installed", ignoreCase = true) ->
                "Git is not installed on the host. Turn off Initialize Git or install git."
            detail.contains("git init", ignoreCase = true) ->
                "Could not initialize Git in this folder. Check folder permissions and git on the host."
            detail.contains("standalone", ignoreCase = true) ->
                "Standalone chat folders cannot be registered as projects."
            detail.contains("home directory", ignoreCase = true) ->
                "Home directory cannot be created or initialized as a Git project."
            detail.contains("filesystem root", ignoreCase = true) ->
                "Filesystem root cannot be used as a project."
            detail.contains("not a directory", ignoreCase = true) ->
                "The selected path is blocked by a file instead of a folder."
            detail.contains("unavailable", ignoreCase = true) ->
                "Folder is unavailable on the host. Check the path and try again."
            else ->
                "Project creation was not confirmed. Check the folder and refresh projects before retrying."
        }
        detail.contains("external OpenCode service is unavailable", ignoreCase = true) ->
            "This OpenCode session comes from OpenCode CLI/Desktop (opencode serve --service), which is not running on the host."
        method == "projects/delete" -> when {
            detail.contains("active", ignoreCase = true) || detail.contains("busy", ignoreCase = true) ->
                "Stop active conversations in this project before deleting it."
            detail.contains("thread_has_dependents", ignoreCase = true) ->
                "A conversation in this project is needed by a fork outside it. Delete the dependent fork first."
            else ->
                "Project deletion was not confirmed. Refresh projects and inspect before retrying."
        }
        detail.contains("thread_has_dependents") -> "This conversation is needed by a fork. Delete dependent conversations first; nothing was deleted."
        method == "threads/fork" && detail.contains("empty", ignoreCase = true) -> "Cannot fork an empty conversation. Send a message first."
        method in listOf("threads/archive", "threads/unarchive", "threads/delete", "threads/fork", "threads/rename") -> "Session action was not confirmed. Refresh sessions and inspect before trying again. Update modex-host if needed."
        detail.contains("response_too_large", ignoreCase = true) -> "This session exceeds the history transfer limit. Open it on your computer; the host is still available."
        detail.contains("takeover_unmanaged") -> "This CLI was not started with the Modex launcher. Close it on your computer, or use make cli THREAD=<session-id> next time."
        detail.contains("takeover_mismatch") -> "The registered CLI has changed sessions or loaded multiple sessions. Nothing was taken over. Close it on your computer."
        detail.contains("takeover_unavailable") -> "The registered CLI is no longer available. Refresh the session before retrying."
        detail.contains("takeover_uncertain") -> "Takeover result is uncertain. Do not retry takeover; refresh and inspect the session first."
        detail == "model is offered by multiple OpenCode providers; select a provider-qualified model" -> CHOOSE_OPENCODE_PROVIDER
        (method == "turn/start" || method == "turn/steer") && detail.startsWith("opencode_command_rejected:") ->
            detail.removePrefix("opencode_command_rejected:").trim().take(200).ifBlank { "OpenCode rejected that command." }
        method == "turn/start" && detail.contains("reference", true) -> "A selected skill or plugin is unavailable. Refresh references and review the prompt before sending a new turn."
        method == "turn/start" && detail.contains("usage_limit_exceeded") -> "Codex usage limit reached. Open Session Status to check reset times."
        agent == ANTIGRAVITY_AGENT && (method == "turn/start" || method == "turn/steer") && (detail.contains("select a PNG or JPEG image") || detail.contains("select a UTF-8 text file")) -> "Antigravity supports PNG, JPEG, GIF, and WebP images (up to 20 MiB) as well as text and media files up to 100 MiB."
        agent == ANTIGRAVITY_AGENT && (method == "turn/start" || method == "turn/steer") && detail.contains("attachment is empty or exceeds the size limit") -> "Antigravity attachments must be non-empty, up to 20 MiB per image (8 MiB embedded total) and 100 MiB per file."
        agent == ANTIGRAVITY_AGENT && (method == "turn/start" || method == "turn/steer") && detail.contains("select up to 8 attachments") -> "Attach up to 8 files per message."
        agent == ANTIGRAVITY_AGENT && (method == "turn/start" || method == "turn/steer") && detail.contains("Antigravity does not support", true) -> "This Antigravity session cannot accept that attachment type. Update Antigravity or choose a supported file."
        agent == ANTIGRAVITY_AGENT && (method == "turn/start" || method == "turn/steer") && (detail.contains("attachment is unavailable") || detail.contains("attachment is not readable")) -> "Antigravity could not read an attachment. Check that it still exists and the host account can read it."
        agent == CLAUDE_AGENT && detail.contains("native terminal is attached", ignoreCase = true) -> "Claude Code native terminal is attached on the host. Close it before continuing from mobile."
        agent == CLAUDE_AGENT && method == "turn/steer" && detail.contains("turn is no longer active", ignoreCase = true) -> "That Claude Code turn already finished. Send a normal message instead."
        agent == CLAUDE_AGENT && method == "turn/steer" && detail.contains("worker unavailable", ignoreCase = true) -> "Claude Code worker stopped. Send a new message to resume."
        agent == CLAUDE_AGENT && detail.contains("claude binary unavailable", ignoreCase = true) -> "Claude Code CLI is unavailable on the host. Install 'claude' and verify 'claude auth status'."
        (method == "turn/start" || method == "turn/steer") && (detail.contains("attachment", true) || detail.contains("select PNG") || detail.contains("select a PNG")) -> "An attachment could not be read. Check the file still exists, is at most 100 MiB (20 MiB for images), and images are PNG, JPEG, GIF or WebP."
        detail.contains("active_writer", ignoreCase = true) -> "This session is active in Codex Desktop or another client. Close it there, then reconnect and retry."
        detail.contains("thread_not_found", ignoreCase = true) -> "This session is no longer available in the target Codex history. Refresh sessions."
        detail.contains("model_provider_mismatch", ignoreCase = true) -> "This session belongs to a different Codex provider or model configuration."
        else -> "Host rejected $method (request_rejected). Review session state before retrying."
    }
}

internal fun isHistoryReadErrorBanner(error: String): Boolean {
    val trimmed = error.trim()
    if (trimmed.isEmpty()) return false
    return trimmed.contains("threads/read", ignoreCase = true) ||
        trimmed.contains("response_too_large", ignoreCase = true) ||
        trimmed.contains("history transfer limit", ignoreCase = true) ||
        trimmed.contains("exceeds host transfer limit", ignoreCase = true) ||
        trimmed.contains("session read queue full", ignoreCase = true)
}

internal sealed class IncomingFrame {
    data class Response(
        val id: Long,
        val result: JSONObject?,
        val hasError: Boolean,
        val errorMessage: String,
    ) : IncomingFrame()

    data class Event(
        val name: String,
        val params: JSONObject?,
    ) : IncomingFrame()
}

internal fun decodeIncomingFrame(frame: JSONObject): IncomingFrame? = when {
    frame.has("id") -> {
        val rawId = frame.opt("id")
        val id = when (rawId) {
            is Number -> rawId.toLong()
            is String -> rawId.toLongOrNull()
            else -> null
        } ?: return null
        IncomingFrame.Response(
            id = id,
            result = frame.optJSONObject("result"),
            hasError = frame.has("error"),
            errorMessage = frame.optJSONObject("error")?.optString("message").orEmpty(),
        )
    }
    else -> {
        val eventName = frame.optCleanString("event", trim = false)
        if (eventName.isNotBlank()) IncomingFrame.Event(
            name = eventName,
            params = frame.optJSONObject("params"),
        ) else null
    }
}

internal fun isStreamingDeltaFrame(envelope: JSONObject): Boolean {
    val msg = envelope.optJSONObject("message") ?: return false
    val event = msg.optCleanString("event", trim = false)
    return event.endsWith("Delta") || event.endsWith("/delta")
}

internal fun extractEventThreadId(params: JSONObject): String =
    params.optString("threadId").ifBlank { params.optString("thread_id") }

internal data class ParsedThreadListPage(
    val ids: List<String>,
    val runtimes: Map<String, String>,
    val titles: Map<String, String>,
    val workspaces: Map<String, String>,
    val membership: Map<String, String>,
    val nextCursor: String,
    val warning: String,
    val updatedAtMs: Map<String, Long> = emptyMap(),
    val activeIds: Set<String> = emptySet(),
    val idleIds: Set<String> = emptySet(),
)

internal fun parseThreadListActiveStatus(thread: JSONObject): Boolean? {
    val rawType = thread.optJSONObject("status")?.optCleanString("type")
        ?.takeIf { it.isNotBlank() }
        ?: thread.optCleanString("status")
    when (rawType.lowercase(java.util.Locale.ROOT)) {
        "active", "running", "inprogress", "in_progress" -> return true
        "idle", "completed", "failed", "interrupted", "notloaded", "not_loaded", "systemerror", "system_error" -> return false
    }
    if (thread.has("active") && thread.opt("active") is Boolean) return thread.optBoolean("active")
    if (thread.has("running") && thread.opt("running") is Boolean) return thread.optBoolean("running")
    val activeTurnObj = thread.optJSONObject("active_turn")
    if (activeTurnObj != null) return true
    if (thread.optCleanString("active_turn").isNotBlank()) return true
    return null
}

internal fun parseThreadUpdatedAtMs(thread: JSONObject): Long {
    for (key in listOf("updated_at_ms", "updated_at", "updatedAt")) {
        if (!thread.has(key) || thread.isNull(key)) continue
        val raw = thread.optDouble(key, 0.0)
        if (!raw.isFinite() || raw <= 0.0) continue
        val value = raw.toLong()
        if (value <= 0L) continue
        return if (value < 1_000_000_000_000L) value * 1000L else value
    }
    return 0L
}

internal fun parseThreadListPage(
    result: JSONObject,
    backendCapabilities: BackendCapabilities,
    existingTitles: Map<String, String>,
    antigravityTitleEventRequests: Map<String, Long>,
    requestId: Long,
): ParsedThreadListPage {
    val list = result.optJSONArray("data") ?: JSONArray()
    val validThreads = (0 until list.length()).mapNotNull { i ->
        val thread = list.optJSONObject(i) ?: return@mapNotNull null
        val threadId = thread.optCleanString("id").takeIf { it.isNotBlank() } ?: return@mapNotNull null
        threadId to thread
    }
    val runtimes = validThreads.associate { (threadId, thread) ->
        threadId to connectionThreadAgent(backendCapabilities, thread)
    }
    val titles = validThreads.associate { (threadId, thread) ->
        val name = sessionTitle(thread.opt("name"))
        val eventRequest = antigravityTitleEventRequests[threadId]
        threadId to if (runtimes[threadId] == ANTIGRAVITY_AGENT && (name == null || eventRequest != null && requestId <= eventRequest)) {
            existingTitles[threadId] ?: sessionLabel(thread, "")
        } else {
            name ?: sessionLabel(thread)
        }
    }
    val workspaces = validThreads.associate { (threadId, thread) ->
        threadId to thread.optString("cwd")
    }
    val updatedAtMs = buildMap {
        validThreads.forEach { (threadId, thread) ->
            val ts = parseThreadUpdatedAtMs(thread)
            if (ts > 0L) put(threadId, ts)
        }
    }
    val activeIds = LinkedHashSet<String>()
    val idleIds = LinkedHashSet<String>()
    validThreads.forEach { (threadId, thread) ->
        when (parseThreadListActiveStatus(thread)) {
            true -> activeIds += threadId
            false -> idleIds += threadId
            null -> Unit
        }
    }
    val ids = validThreads.map { it.first }
    val cursor = result.optCleanString("next_cursor", trim = false)
    return ParsedThreadListPage(
        ids = ids,
        runtimes = runtimes,
        titles = titles,
        workspaces = workspaces,
        membership = readProjectMembership(list),
        nextCursor = cursor,
        warning = threadDiscoveryWarning(result),
        updatedAtMs = updatedAtMs,
        activeIds = activeIds,
        idleIds = idleIds,
    )
}

internal fun mergeThreadStatusResponse(
    result: JSONObject,
    current: SessionStatus?,
    incomingLimits: JSONObject?,
    settingsFresh: Boolean,
    contextFresh: Boolean,
    quotaFresh: Boolean,
    silent: Boolean,
): SessionStatus {
    val reported = readSessionStatus(result)
    val settingsMerged = if (settingsFresh || current == null) reported
    else reported.copy(
        mode = current.mode,
        availableModes = reported.availableModes.ifEmpty { current.availableModes },
        model = current.model,
        effort = current.effort,
        permissionProfile = current.permissionProfile,
        sandbox = current.sandbox,
        approvalPolicy = current.approvalPolicy,
        approvalsReviewer = current.approvalsReviewer,
    )
    val contextMerged = if (contextFresh || current == null) {
        val mergedTotal = maxOfNullableLong(current?.totalTokens, settingsMerged.totalTokens)
        if (mergedTotal != settingsMerged.totalTokens) settingsMerged.copy(totalTokens = mergedTotal) else settingsMerged
    } else {
        settingsMerged.copy(
            contextTokens = current.contextTokens,
            contextWindow = current.contextWindow,
            totalTokens = maxOfNullableLong(current.totalTokens, settingsMerged.totalTokens),
        )
    }
    return when {
        current == null -> contextMerged
        !quotaFresh || (silent && incomingLimits == null) -> contextMerged.copy(
            limitId = current.limitId,
            limitName = current.limitName,
            planType = current.planType,
            primaryLimit = current.primaryLimit,
            secondaryLimit = current.secondaryLimit,
            quotaGroups = current.quotaGroups,
            creditsRemaining = current.creditsRemaining,
        )
        silent -> mergeSessionRateLimits(current, contextMerged)
        else -> contextMerged
    }
}

internal data class ThreadSettingsUpdate(
    val status: SessionStatus,
    val reportedModel: String,
    val hasEffort: Boolean,
    val nextEffort: String,
    val validReportedMode: Boolean,
)

internal fun parseThreadSettingsEvent(
    params: JSONObject,
    previous: SessionStatus,
    sessionCapabilities: BackendCapabilities,
): ThreadSettingsUpdate? {
    val settings = params.optJSONObject("threadSettings") ?: return null
    val reportedMode = settings.optJSONObject("collaborationMode")?.optCleanString("mode").orEmpty()
    val validReportedMode = reportedMode == "default" || reportedMode == "plan" ||
        ((sessionCapabilities.sessionModes || previous.availableModes.isNotEmpty()) && validPrimaryAgentMode(reportedMode))
    val reportedModel = settings.optCleanString("model")
    val hasEffort = settings.has("effort")
    val nextEffort = if (hasEffort) settings.optCleanString("effort", trim = false) else previous.effort
    val updated = previous.copy(
        mode = reportedMode.takeIf { validReportedMode } ?: previous.mode,
        model = reportedModel.ifBlank { previous.model },
        effort = nextEffort,
        permissionProfile = settings.optString("permission_profile", previous.permissionProfile),
        sandbox = settings.optString("sandbox", previous.sandbox),
        approvalPolicy = settings.optString("approval_policy", previous.approvalPolicy),
        approvalsReviewer = settings.optString("approvals_reviewer", previous.approvalsReviewer),
    )
    return ThreadSettingsUpdate(
        status = updated,
        reportedModel = reportedModel,
        hasEffort = hasEffort,
        nextEffort = nextEffort,
        validReportedMode = validReportedMode,
    )
}

internal data class ThreadsUpdatedEvent(
    val action: String,
    val agent: String,
    val threadId: String,
    val title: String,
    val workspace: String,
    val projectId: String,
    val deletedThreads: Set<String>,
)

private fun sanitizeThreadsEventTitle(raw: String): String {
    if (raw.isEmpty()) return ""
    val sb = StringBuilder(raw.length)
    for (ch in raw) {
        when {
            ch == '\t' || ch == '\r' || ch == '\n' -> sb.append(' ')
            ch.isISOControl() || Character.getType(ch) == Character.FORMAT.toInt() -> Unit
            else -> sb.append(ch)
        }
    }
    return sb.toString().trim().replace(Regex("\\s+"), " ").take(512)
}

internal fun parseThreadsUpdatedEvent(params: JSONObject): ThreadsUpdatedEvent? {
    val action = params.optCleanString("action")
    if (action.isEmpty()) return null
    val deletedSet = buildSet {
        params.optJSONArray("deleted_threads")?.let { arr ->
            for (i in 0 until arr.length()) {
                if (!arr.isNull(i)) {
                    val tid = arr.optString(i).trim()
                    if (tid.isNotEmpty()) add(tid)
                }
            }
        }
    }
    return ThreadsUpdatedEvent(
        action = action,
        agent = params.optCleanString("agent"),
        threadId = params.optCleanString("thread_id"),
        title = sanitizeThreadsEventTitle(params.optCleanString("title")),
        workspace = params.optCleanString("workspace"),
        projectId = params.optCleanString("project_id"),
        deletedThreads = deletedSet,
    )
}
