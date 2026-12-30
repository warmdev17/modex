package dev.modex

import java.security.MessageDigest
import java.util.Base64
import org.json.JSONObject

internal data class BackendCapabilities(
    val backend: String,
    val sessionStatus: Boolean,
    val planMode: Boolean,
    val permissionProfiles: Boolean,
    val sessionLifecycle: Boolean,
    val projects: Boolean,
    val projectCreation: Boolean,
    val references: Boolean,
    val takeover: Boolean,
    val goals: Boolean = false,
    val agentDiscovery: Boolean = false,
    val runtimeRouting: Boolean = false,
    val workspaceFiles: Boolean = false,
    val sessionRename: Boolean = false,
    val projectDeletion: Boolean = false,
    val projectInit: Boolean = false,
    val sessionOptions: Boolean = false,
    val sessionModes: Boolean = false,
    val attachments: Boolean = true,
    val steer: Boolean = true,
    val startOptions: Boolean = false,
    val steerAttachments: Boolean = true,
    val contextUsage: Boolean = false,
    val liveTokenUsage: Boolean = false,
    val slashCommands: Boolean = false,
    val queuedQuestions: Boolean = false,
    val replyAsPlan: Boolean = false,
    val turnModelOverride: Boolean = true,
    val customModelInput: Boolean = true,
    val requiresStartModel: Boolean = false,
    val providerModelDisambiguation: Boolean = false,
    val archivedList: Boolean = false,
    val subagents: Boolean = false,
    val checkpoints: Boolean = false,
    val workspaceGit: Boolean = false,
    val previewTunnel: Boolean = false,
    val computerUse: Boolean = false,
    val agentAccounts: Boolean = false,
    val orchestratorConfig: Boolean = false,
    val orchestratorRuns: Boolean = false,
    val compactHistory: Boolean = false,
    val runtimes: List<String> = emptyList(),
    val backendLabel: String = "",
    internal val legacyHostCapabilities: Set<String> = emptySet(),
) {
    val label: String get() = backendLabel.ifBlank { formatRuntimeLabel(backend) }
    val supportsCommands: Boolean get() = slashCommands
    fun supports(method: String): Boolean = when (method) {
        "threads/commands" -> supportsCommands || "antigravity_commands" in legacyHostCapabilities
        "agents/list" -> agentDiscovery
        "threads/options", "threads/options/set" -> sessionOptions || "antigravity_session_options" in legacyHostCapabilities
        "threads/status" -> sessionStatus || contextUsage || "antigravity_context_usage" in legacyHostCapabilities
        "threads/mode" -> planMode
        "plans/respond" -> planMode || sessionModes || "antigravity_session_modes" in legacyHostCapabilities
        "workspace/files" -> workspaceFiles
        "threads/permissions" -> permissionProfiles
        "threads/archive", "threads/unarchive", "threads/delete", "threads/fork" -> sessionLifecycle
        "threads/rename" -> sessionRename
        "projects/list" -> projects
        "projects/create" -> projectCreation
        "projects/delete" -> projectDeletion
        "references/list" -> references
        "threads/takeover" -> takeover
        "threads/goal/get", "threads/goal/set", "threads/goal/clear" -> goals
        "checkpoints/list", "checkpoints/preview", "checkpoints/restore" -> checkpoints
        "git/status", "git/diff", "git/branches", "git/stashes",
        "git/stage", "git/stage_hunk", "git/discard", "git/discard_hunk",
        "git/checkout", "git/stash", "git/commit", "git/push" -> workspaceGit
        "snippets/list", "snippets/upsert", "snippets/delete" -> true
        "preview/list", "preview/register", "preview/unregister" -> previewTunnel
        "computer/status", "computer/config/set", "computer/session/start",
        "computer/session/stop", "computer/session/launch", "computer/frame",
        "computer/stream/set", "computer/input", "computer/takeover/set",
        "computer/panic_stop", "computer/clipboard/get", "computer/clipboard/set",
        "computer/tabs/list", "computer/browser/start", "computer/browser/stop",
        "computer/browser/open", "computer/browser/select", "computer/browser/navigate",
        "computer/browser/close_tab", "computer/browser/clear_profile",
        "computer/browser/connect", "computer/browser/pick", "computer/mcp/register", "computer/view/source" -> computerUse
        "accounts/list", "accounts/create", "accounts/switch", "accounts/delete",
        "accounts/login/start", "accounts/login/cancel" -> agentAccounts
        "orchestrator/config/get", "orchestrator/config/set" -> orchestratorConfig
        "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get",
        "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry",
        "orchestrator/run/followup", "orchestrator/run/cleanup", "orchestrator/run/delete" -> orchestratorRuns
        "threads/turn_activity" -> compactHistory
        else -> true
    }

    companion object {
        val LegacyCodex = BackendCapabilities(
            backend = CODEX_AGENT,
            sessionStatus = true,
            planMode = true,
            permissionProfiles = true,
            sessionLifecycle = true,
            projects = true,
            projectCreation = true,
            references = true,
            takeover = true,
            attachments = true,
            steer = true,
            steerAttachments = true,
            liveTokenUsage = true,
            turnModelOverride = true,
            customModelInput = true,
            archivedList = true,
            subagents = true,
            runtimes = listOf(CODEX_AGENT),
        )

        fun fromReady(frame: JSONObject): BackendCapabilities {
            if (!frame.has("backend") && !frame.has("capabilities")) return LegacyCodex
            val backend = frame.optCleanString("backend")
            val raw = frame.optJSONArray("capabilities")
            val valid = validRuntimeId(backend) && raw != null &&
                (0 until raw.length()).all { raw.opt(it) is String }
            val keys = if (valid) (0 until raw!!.length()).map { raw.getString(it) }.toSet() else emptySet()
            val routing = "runtime_routing" in keys
            val rawRuntimes = frame.optJSONArray("runtimes")
            val parsedRuntimes = if (rawRuntimes != null && (0 until rawRuntimes.length()).all { rawRuntimes.opt(it) is String }) {
                (0 until rawRuntimes.length()).map { rawRuntimes.getString(it).trim() }.filter(::validRuntimeId).distinct()
            } else emptyList()
            val runtimes = when {
                parsedRuntimes.isNotEmpty() -> parsedRuntimes
                routing -> LEGACY_ROUTED_AGENTS
                validRuntimeId(backend) -> listOf(backend)
                else -> listOf(CODEX_AGENT)
            }
            val legacyAgyKeys = if (backend == CODEX_AGENT) {
                keys.filter { it.startsWith("antigravity_") }.toSet()
            } else emptySet()
            val isCodex = backend == CODEX_AGENT
            val isOpenCode = backend == OPENCODE_AGENT
            return BackendCapabilities(
                backend = backend,
                sessionStatus = "session_status" in keys,
                planMode = "plan_mode" in keys,
                permissionProfiles = "permission_profiles" in keys,
                sessionLifecycle = "session_lifecycle" in keys,
                projects = "projects" in keys || "projects_read" in keys,
                projectCreation = "projects" in keys,
                references = "references" in keys,
                takeover = "takeover" in keys,
                goals = "goals" in keys,
                agentDiscovery = "agent_discovery" in keys || routing,
                runtimeRouting = routing,
                workspaceFiles = "workspace_files" in keys,
                sessionRename = "session_rename" in keys,
                projectDeletion = "project_deletion" in keys,
                projectInit = "project_init" in keys,
                sessionOptions = "session_options" in keys,
                sessionModes = "session_modes" in keys || (isOpenCode && "plan_mode" in keys && "attachments" !in keys),
                attachments = "attachments" in keys || (valid && (isCodex || isOpenCode)),
                steer = "steer" in keys || (valid && (isCodex || isOpenCode)),
                startOptions = "start_options" in keys,
                steerAttachments = "steer_attachments" in keys || (valid && (isCodex || isOpenCode)),
                contextUsage = "context_usage" in keys || (isOpenCode && "session_status" in keys),
                liveTokenUsage = "live_token_usage" in keys || (valid && isCodex) || (isOpenCode && "session_status" in keys),
                slashCommands = "slash_commands" in keys || "native_commands" in keys,
                queuedQuestions = "queued_questions" in keys,
                replyAsPlan = "reply_as_plan" in keys,
                turnModelOverride = "turn_model_override" in keys || (valid && (isCodex || isOpenCode)),
                customModelInput = "custom_model_input" in keys || (valid && isCodex),
                requiresStartModel = "requires_start_model" in keys || (valid && isOpenCode),
                providerModelDisambiguation = "provider_model_disambiguation" in keys || (valid && isOpenCode),
                archivedList = "archived_list" in keys || (valid && isCodex),
                subagents = "subagents" in keys || (valid && (isCodex || isOpenCode)),
                checkpoints = "checkpoints" in keys,
                workspaceGit = "workspace_git" in keys,
                previewTunnel = "preview_tunnel" in keys,
                computerUse = "computer_use" in keys,
                agentAccounts = "agent_accounts" in keys,
                orchestratorConfig = "orchestrator_config" in keys,
                orchestratorRuns = "orchestrator_runs" in keys,
                compactHistory = "compact_history" in keys,
                runtimes = runtimes,
                backendLabel = frame.optCleanString("backend_label"),
                legacyHostCapabilities = legacyAgyKeys,
            )
        }
    }
}

fun fingerprint(key: ByteArray): String = "SHA256:" + Base64.getEncoder().withoutPadding().encodeToString(MessageDigest.getInstance("SHA-256").digest(key))

internal fun validClientId(value: String): Boolean =
    value.length in 16..64 && value.all {
        it in '0'..'9' || it in 'a'..'f' || it in 'A'..'F' || it == '-' || it == '_'
    }

internal fun generateClientId(): String {
    val bytes = ByteArray(16)
    java.security.SecureRandom().nextBytes(bytes)
    return bytes.joinToString("") { "%02x".format(it) }
}

private fun resolveRemotePlatform(binary: String, state: String, platform: HostPlatform): HostPlatform =
    if (platform == HostPlatform.WINDOWS || isWindowsHostTarget(binary, state)) HostPlatform.WINDOWS else HostPlatform.POSIX

private fun validateRemoteCommandInputs(binary: String, state: String, platform: HostPlatform) {
    require((binary.isEmpty() || isSafeRemotePath(binary, platform)) && (state.isEmpty() || isSafeRemotePath(state, platform)))
    require(listOf(binary, state).none { value -> value.any { it == '\n' || it == '\r' || it == '\u0000' } })
}

private fun formatRemoteExecutable(binary: String, platform: HostPlatform, powerShellCallOperator: Boolean): String =
    if (platform == HostPlatform.WINDOWS) {
        when {
            binary.isEmpty() -> "modex-host.exe"
            windowsBinaryNeedsQuote(binary) -> {
                val quoted = "\"$binary\""
                if (powerShellCallOperator) "& $quoted" else quoted
            }
            else -> binary
        }
    } else {
        if (binary.isEmpty()) "\"\$HOME\"/.local/bin/modex-host" else quotePosixArg(binary)
    }

private fun quoteWindowsDirArg(raw: String): String {
    val cleaned = if (raw.length <= 3) raw else raw.trimEnd('\\', '/')
    val safe = if (cleaned.endsWith('\\')) cleaned + "\\" else cleaned
    return "\"$safe\""
}

private fun quotePosixArg(value: String): String = "'" + value.replace("'", "'\"'\"'") + "'"

internal fun remoteReloadCommand(
    binary: String,
    state: String,
    action: HostReloadAction,
    platform: HostPlatform = HostPlatform.POSIX,
    powerShellCallOperator: Boolean = false,
): String {
    val resolvedPlatform = resolveRemotePlatform(binary, state, platform)
    validateRemoteCommandInputs(binary, state, resolvedPlatform)
    val executable = formatRemoteExecutable(binary, resolvedPlatform, powerShellCallOperator)
    if (resolvedPlatform == HostPlatform.WINDOWS) {
        return buildString {
            append(executable)
            append(' ').append(action.flag)
            if (state.isNotEmpty()) append(" --state-dir ").append(quoteWindowsDirArg(state))
        }
    }
    val stateDirectory = if (state.isEmpty()) "\"\$HOME\"/.local/state/modex-phone" else quotePosixArg(state)
    return "exec $executable ${action.flag} --state-dir $stateDirectory"
}

internal fun shouldRetryLegacyAttach(stderr: String, errorMessage: String = ""): Boolean {
    val detail = (stderr + "\n" + errorMessage).lowercase()
    if (
        "not found" in detail ||
        "no such file" in detail ||
        "unknown command:" in detail ||
        "is not recognized" in detail ||
        "permission denied" in detail
    ) {
        return false
    }
    return "flag provided but not defined" in detail ||
        ("unknown flag" in detail && ("hub" in detail || "client-kind" in detail))
}

internal fun shouldRetryWindowsPowerShellAttach(stderr: String): Boolean {
    if (!shouldRetryWindowsPowerShellReload(exitCode = 1, stdout = "", stderr = stderr)) return false
    val markers = listOf(
        "another client is attached",
        "too many clients attached",
        "previous client did not disconnect in time",
        "pending decisions exceed relay limit",
        "replay gap:",
        "cursor ahead of supervisor journal",
    )
    return markers.none { stderr.contains(it, ignoreCase = true) }
}

internal fun shouldKeepFirstWindowsAttachError(firstStderr: String, retryStderr: String): Boolean {
    if (firstStderr.isBlank()) return false
    return retryStderr.contains("was unexpected at this time", ignoreCase = true) ||
        retryStderr.contains("not recognized as an internal or external command", ignoreCase = true)
}

fun remoteCommand(
    binary: String,
    state: String,
    cursor: Long,
    instance: String?,
    clientId: String = "",
    platform: HostPlatform = HostPlatform.POSIX,
    powerShellCallOperator: Boolean = false,
    useHub: Boolean = true,
): String {
    val resolvedPlatform = resolveRemotePlatform(binary, state, platform)
    validateRemoteCommandInputs(binary, state, resolvedPlatform)
    require(listOf(instance.orEmpty()).none { value -> value.any { it == '\n' || it == '\r' || it == '\u0000' } })
    require(cursor >= 0 && (cursor == 0L || !instance.isNullOrBlank()))
    require(clientId.isEmpty() || validClientId(clientId))
    val executable = formatRemoteExecutable(binary, resolvedPlatform, powerShellCallOperator)
    val hubFlags = if (useHub) " --hub --client-kind android" else ""
    if (resolvedPlatform == HostPlatform.WINDOWS) {
        require(instance.orEmpty().all { it.isLetterOrDigit() || it in "-_.:" })
        fun quoteWinArg(raw: String): String = "\"$raw\""
        return buildString {
            append(executable)
            append(" --attach").append(hubFlags).append(" --heartbeat")
            if (state.isNotEmpty()) append(" --state-dir ").append(quoteWindowsDirArg(state))
            append(" --cursor ").append(cursor)
            if (!instance.isNullOrBlank()) append(" --instance ").append(quoteWinArg(instance))
            if (clientId.isNotEmpty()) append(" --client-id ").append(clientId)
        }
    }
    val stateDirectory = if (state.isEmpty()) "\"\$HOME\"/.local/state/modex-phone" else quotePosixArg(state)
    val envPrefix = if (clientId.isEmpty()) "" else "env MODEX_CLIENT_ID=$clientId "
    return "exec $envPrefix$executable --attach$hubFlags --heartbeat --state-dir $stateDirectory --cursor $cursor" + (instance?.let { " --instance ${quotePosixArg(it)}" } ?: "")
}

class JournalState(instance: String? = null, cursor: Long = 0) {
    init { require(cursor >= 0 && (cursor == 0L || !instance.isNullOrBlank())) }
    @Volatile var instance: String? = instance
        private set
    @Volatile var cursor = cursor
        private set
    @Volatile var hubMode: Boolean = false
        private set
    @Volatile var lastHelloResynced: Boolean = false
        private set
    internal var backendCapabilities = BackendCapabilities.LegacyCodex
        private set
    fun hello(frame: JSONObject) {
        require(frame.optBoolean("ready") && frame.optString("instance").isNotBlank()) { "Supervisor did not acknowledge attach" }
        val incoming = frame.getString("instance")
        require(instance == null || instance == incoming) { "Supervisor identity changed in the attach reply." }
        val isHub = frame.optBoolean("hub")
        val resynced = frame.optBoolean("resynced")
        val checkpoint = if (resynced && isHub) {
            require(cursor == 0L) { "Checkpoint requires a fresh journal." }
            val value = frame.opt("cursor")
            require(value is Number && value.toString().toLongOrNull()?.let { it >= 0L } == true) { "Invalid journal checkpoint" }
            value.toLong()
        } else if (resynced) {
            require(instance == null && cursor == 0L) { "Checkpoint requires a fresh journal." }
            val value = frame.get("cursor")
            require(value is Number && value.toString().toLongOrNull()?.let { it > 0L } == true) { "Invalid journal checkpoint" }
            value.toLong()
        } else cursor
        instance = incoming
        cursor = checkpoint
        hubMode = isHub
        lastHelloResynced = resynced
        backendCapabilities = BackendCapabilities.fromReady(frame)
    }
    fun frame(frame: JSONObject, apply: (JSONObject) -> Unit = {}): JSONObject? {
        if (hubMode && frame.has("id") && !frame.has("seq") && !frame.optBoolean("snapshot") && !frame.optBoolean("ephemeral")) {
            val rawId = frame.opt("id")
            require(rawId is Number && rawId.toString().toLongOrNull()?.let { it > 0L } == true) { "Invalid Hub response id" }
            apply(frame)
            return frame
        }
        require(!frame.has("error")) { "Replay unavailable. Reset connection after reviewing session state." }
        if (hubMode && frame.optBoolean("ephemeral")) return null
        if (hubMode && frame.optBoolean("snapshot")) {
            val message = frame.optJSONObject("message") ?: return null
            val taggedMessage = JSONObject(message.toString()).put("_modex_snapshot", true)
            taggedMessage.optJSONObject("params")?.put("_modex_snapshot", true)
            apply(taggedMessage)
            return taggedMessage
        }
        val next = frame.getLong("seq")
        if (next <= cursor) return null
        if (!hubMode) {
            require(next == cursor + 1) { "Journal gap. Do not resend the previous prompt." }
        }
        val message = frame.optJSONObject("message")
        if (message == null) {
            cursor = next
            return null
        }
        apply(message)
        cursor = next
        return message
    }
}

/** Reads a non-null JSON string field without Android's `"null"` coercion. */
internal fun JSONObject.optCleanString(key: String, trim: Boolean = true): String {
    if (isNull(key)) return ""
    val raw = when (val value = opt(key)) {
        is String -> value
        is Number, is Boolean -> value.toString()
        else -> return ""
    }
    return if (trim) raw.trim() else raw
}

internal fun updatePendingDecisions(current: List<JSONObject>, event: String, params: JSONObject): List<JSONObject> {
    val id = params.optCleanString("decision_id")
    return when (event) {
        "decision/reset" -> emptyList()
        "decision/resolved" -> if (id.isEmpty()) current else current.filterNot { it.optString("decision_id") == id }
        "decision/required" -> if (id.isNotEmpty() && current.none { it.optString("decision_id") == id }) current + params else current
        else -> current
    }
}

// Never display raw upstream errors: they can include credential-bearing URLs.
fun turnFailure(params: JSONObject): String? {
    readTurnNotice(params.optJSONObject("notice") ?: params.optJSONObject("turn")?.optJSONObject("notice"))?.let { return it.message }
    if (params.optBoolean("willRetry")) return null
    val turn = params.optJSONObject("turn")
    val failure = turn?.optJSONObject("error") ?: params.optJSONObject("error")
    if (failure == null && turn?.optString("status") != "failed") return null
    val details = failure?.optJSONObject("codexErrorInfo") ?: failure?.optJSONObject("codex_error_info")
    val connection = details?.optJSONObject("httpConnectionFailed") ?: details?.optJSONObject("http_connection_failed")
    val status = connection?.optInt("httpStatusCode", 0)?.takeIf { it != 0 } ?: connection?.optInt("http_status_code", 0)
    if (status == 403 || failure?.optString("message")?.contains("403") == true) {
        return "Provider rejected this turn (HTTP 403). Check model access and API key permissions; choose an allowed model for a new chat."
    }
    return "Turn failed. Check the model/provider on the host before retrying."
}

fun approvalDetails(context: JSONObject): List<Pair<String, String>> {
    fun readable(value: Any): String = when (value) {
        is JSONObject -> value.keys().asSequence().map { key -> "$key: ${readable(value.get(key))}" }.joinToString("\n")
        is org.json.JSONArray -> (0 until value.length()).joinToString("\n") { "• ${readable(value.get(it))}" }
        else -> value.toString()
    }
    val labels = linkedMapOf("command" to "Command", "cwd" to "Working directory", "reason" to "Why approval is needed",
        "kind" to "Action type", "autoReview" to "Auto-review trigger",
        "additionalPermissions" to "Additional permissions", "networkApprovalContext" to "Network access", "grantRoot" to "Requested directory access")
    val keys = (labels.keys + context.keys().asSequence().toList()).distinct()
    return keys.filter { it != "availableDecisions" && it != "changes" && context.has(it) && !context.isNull(it) }
        .map { (labels[it] ?: it) to readable(context.get(it)) }
}
