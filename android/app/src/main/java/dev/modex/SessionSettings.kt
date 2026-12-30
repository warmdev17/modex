package dev.modex

import org.json.JSONArray
import org.json.JSONObject

// Built-in runtime identifiers retained solely for legacy-host compatibility and brand icons.
internal const val CODEX_AGENT = "codex"
internal const val OPENCODE_AGENT = "opencode"
internal const val ANTIGRAVITY_AGENT = "antigravity"
internal const val CLAUDE_AGENT = "claude"
internal const val ALL_AGENTS = "all"
internal val LEGACY_ROUTED_AGENTS = listOf(CODEX_AGENT, OPENCODE_AGENT, ANTIGRAVITY_AGENT, CLAUDE_AGENT)

private val SAFE_DISCOVERY_WARNING_RE = Regex("^[a-z0-9_-]{1,32}_unavailable$")
private val VALID_RUNTIME_ID_RE = Regex("^[a-z0-9][a-z0-9._-]{0,63}$")

internal fun validRuntimeId(id: String): Boolean =
    id != ALL_AGENTS && VALID_RUNTIME_ID_RE.matches(id)

internal fun formatRuntimeLabel(id: String): String = when (id.trim().lowercase()) {
    CODEX_AGENT -> "Codex"
    OPENCODE_AGENT -> "OpenCode"
    ANTIGRAVITY_AGENT -> "Antigravity"
    CLAUDE_AGENT -> "Claude Code"
    "" -> "Agent"
    else -> id.trim().split('-', '_').filter { it.isNotBlank() }
        .joinToString(" ") { part -> part.replaceFirstChar { it.uppercaseChar() } }
        .ifBlank { "Agent" }
}

internal fun legacyInferAgentFromThreadId(threadId: String, fallback: String = CODEX_AGENT): String = when {
    threadId.startsWith("oc:") || threadId.startsWith("oc-sub:") -> OPENCODE_AGENT
    threadId.startsWith("agy:") || threadId.startsWith("agy-sub:") -> ANTIGRAVITY_AGENT
    threadId.startsWith("cc:") || threadId.startsWith("cc-sub:") -> CLAUDE_AGENT
    fallback.isNotBlank() -> fallback.lowercase()
    else -> CODEX_AGENT
}

internal fun legacyIsSubagentThreadId(threadId: String): Boolean =
    threadId.startsWith("agy-sub:") || threadId.startsWith("oc-sub:") || threadId.startsWith("cc-sub:")

internal fun legacyCanOpenSubagent(sessionAgent: String, targetId: String): Boolean = when (sessionAgent) {
    ANTIGRAVITY_AGENT -> targetId.startsWith("agy-sub:")
    OPENCODE_AGENT -> targetId.startsWith("oc-sub:")
    CLAUDE_AGENT -> targetId.startsWith("cc-sub:")
    else -> true
}

internal data class ChatAgent(
    val id: String,
    val label: String,
    val ready: Boolean,
    val reason: String = "",
    val capabilities: Set<String>? = null,
    val authStatus: String = "",
    val authSummary: String = "",
    val activeAccountId: String = "",
    val activeAccountLabel: String = "",
    val multiAccount: Boolean = false,
)

internal fun ChatAgent.toJson(): JSONObject = JSONObject()
    .put("id", id)
    .put("label", label)
    .put("ready", ready)
    .put("reason", reason)
    .apply {
        capabilities?.let { caps -> put("capabilities", JSONArray(caps.toList())) }
    }
    .put("auth_status", authStatus)
    .put("auth_summary", authSummary)
    .put("active_account_id", activeAccountId)
    .put("active_account_label", activeAccountLabel)
    .put("multi_account", multiAccount)

internal fun chatAgentsToJson(agents: List<ChatAgent>): JSONObject =
    JSONObject().put("data", JSONArray().apply { agents.forEach { put(it.toJson()) } })

internal fun readChatAgents(result: JSONObject): List<ChatAgent> {
    val data = result.optJSONArray("data") ?: return emptyList()
    return (0 until data.length()).mapNotNull { index ->
        val item = data.optJSONObject(index) ?: return@mapNotNull null
        val id = item.optCleanString("id")
        if (!validRuntimeId(id)) return@mapNotNull null
        val raw = item.optJSONArray("capabilities")
        val capabilities = raw?.takeIf { array -> (0 until array.length()).all { array.opt(it) is String } }
            ?.let { array -> (0 until array.length()).map(array::getString).toSet() }
        ChatAgent(
            id = id,
            label = item.optCleanString("label").ifBlank { formatRuntimeLabel(id) },
            ready = item.optBoolean("ready"),
            reason = item.optCleanString("reason"),
            capabilities = capabilities,
            authStatus = item.optCleanString("auth_status"),
            authSummary = item.optCleanString("auth_summary"),
            activeAccountId = item.optCleanString("active_account_id"),
            activeAccountLabel = item.optCleanString("active_account_label"),
            multiAccount = item.optBoolean("multi_account", false),
        )
    }.distinctBy { it.id }
}

internal fun threadAgent(thread: JSONObject): String =
    thread.optString("agent").trim().takeIf(::validRuntimeId)
        ?: legacyInferAgentFromThreadId(thread.optString("id"), CODEX_AGENT)

internal fun connectionThreadAgent(capabilities: BackendCapabilities, thread: JSONObject): String =
    thread.optString("agent").trim().takeIf(::validRuntimeId)
        ?: if (!capabilities.runtimeRouting && validRuntimeId(capabilities.backend)) capabilities.backend else threadAgent(thread)

internal fun defaultChatAgent(capabilities: BackendCapabilities): String =
    capabilities.backend.takeIf(::validRuntimeId) ?: CODEX_AGENT

internal fun safeChatAgent(preferred: String, fallback: String, agents: List<ChatAgent>): String =
    agents.firstOrNull { it.id == preferred }?.id
        ?: agents.firstOrNull { it.id == fallback && it.ready }?.id
        ?: fallback

internal fun runtimeCapabilities(host: BackendCapabilities, agents: List<ChatAgent>, agent: String): BackendCapabilities {
    val entry = agents.firstOrNull { it.id == agent }
    val resolvedLabel = entry?.label?.ifBlank { formatRuntimeLabel(agent) } ?: formatRuntimeLabel(agent)
    val explicit = entry?.capabilities
    if (agent == host.backend && explicit == null) {
        return host.copy(backendLabel = resolvedLabel)
    }
    val keys = explicit.orEmpty()
    val legacyAgy = host.legacyHostCapabilities
    val isLegacyAgy = agent == ANTIGRAVITY_AGENT
    val isLegacyOpenCode = agent == OPENCODE_AGENT
    // Legacy v0.1.0-dev.58 hosts omitted extended generic capabilities on OpenCode and reported
    // Antigravity flags as antigravity_* on the Codex ready frame.
    val legacyOpenCodeMissingGeneric = isLegacyOpenCode && (explicit == null || ("attachments" !in keys && "steer" !in keys && "slash_commands" !in keys))
    val fallbackLifecycle = explicit == null && host.sessionRename
    val resolvedSessionOptions = "session_options" in keys || (isLegacyAgy && ("antigravity_session_options" in legacyAgy || host.sessionOptions))
    val resolvedSessionModes = "session_modes" in keys ||
        (isLegacyAgy && ("antigravity_session_modes" in legacyAgy || host.sessionModes)) ||
        (legacyOpenCodeMissingGeneric && "plan_mode" in keys)
    val resolvedAttachments = "attachments" in keys ||
        (isLegacyAgy && "antigravity_attachments" in legacyAgy) ||
        legacyOpenCodeMissingGeneric ||
        (agent == host.backend && host.attachments)
    val resolvedSteer = "steer" in keys ||
        (isLegacyAgy && "antigravity_steer" in legacyAgy) ||
        legacyOpenCodeMissingGeneric ||
        (agent == host.backend && host.steer)
    val resolvedSteerAttachments = "steer_attachments" in keys ||
        (isLegacyAgy && "antigravity_steer_attachments" in legacyAgy) ||
        legacyOpenCodeMissingGeneric ||
        (agent == host.backend && host.steerAttachments)
    val resolvedStartOptions = "start_options" in keys || (isLegacyAgy && "antigravity_start_options" in legacyAgy)
    val resolvedContextUsage = "context_usage" in keys ||
        (isLegacyAgy && "antigravity_context_usage" in legacyAgy) ||
        (legacyOpenCodeMissingGeneric && "session_status" in keys)
    val resolvedSlashCommands = "slash_commands" in keys ||
        "native_commands" in keys ||
        (isLegacyAgy && "antigravity_commands" in legacyAgy)
    val resolvedSessionStatus = "session_status" in keys || resolvedContextUsage
    val resolvedPlanMode = "plan_mode" in keys || (agent == host.backend && host.planMode)
    val resolvedGoals = host.goals && "goals" in keys
    val resolvedWorkspaceFiles = "workspace_files" in keys || host.workspaceFiles
    return BackendCapabilities(
        backend = agent,
        sessionStatus = resolvedSessionStatus,
        planMode = resolvedPlanMode,
        permissionProfiles = "permission_profiles" in keys,
        sessionLifecycle = "session_lifecycle" in keys || (fallbackLifecycle && host.sessionLifecycle),
        projects = host.projects,
        projectCreation = host.projectCreation,
        references = "references" in keys,
        takeover = "takeover" in keys,
        goals = resolvedGoals,
        agentDiscovery = host.agentDiscovery,
        runtimeRouting = host.runtimeRouting,
        workspaceFiles = resolvedWorkspaceFiles,
        sessionRename = "session_rename" in keys || fallbackLifecycle,
        projectDeletion = host.projectDeletion,
        sessionOptions = resolvedSessionOptions,
        sessionModes = resolvedSessionModes,
        attachments = resolvedAttachments,
        steer = resolvedSteer,
        startOptions = resolvedStartOptions,
        steerAttachments = resolvedSteerAttachments,
        contextUsage = resolvedContextUsage,
        liveTokenUsage = "live_token_usage" in keys || (legacyOpenCodeMissingGeneric && "session_status" in keys) || (agent == host.backend && host.liveTokenUsage),
        slashCommands = resolvedSlashCommands,
        queuedQuestions = "queued_questions" in keys || isLegacyAgy,
        replyAsPlan = "reply_as_plan" in keys || (isLegacyAgy && resolvedSessionModes),
        turnModelOverride = "turn_model_override" in keys || legacyOpenCodeMissingGeneric || (agent == host.backend && host.turnModelOverride),
        customModelInput = "custom_model_input" in keys || (agent == host.backend && host.customModelInput),
        requiresStartModel = "requires_start_model" in keys || legacyOpenCodeMissingGeneric,
        providerModelDisambiguation = "provider_model_disambiguation" in keys || legacyOpenCodeMissingGeneric,
        archivedList = "archived_list" in keys || (legacyOpenCodeMissingGeneric && "session_lifecycle" in keys) || (agent == host.backend && host.archivedList),
        subagents = "subagents" in keys || isLegacyAgy || legacyOpenCodeMissingGeneric || (agent == host.backend && host.subagents),
        checkpoints = "checkpoints" in keys || host.checkpoints,
        workspaceGit = "workspace_git" in keys || host.workspaceGit,
        previewTunnel = "preview_tunnel" in keys || host.previewTunnel,
        computerUse = "computer_use" in keys || host.computerUse,
        agentAccounts = host.agentAccounts,
        orchestratorConfig = host.orchestratorConfig,
        orchestratorRuns = host.orchestratorRuns,
        compactHistory = "compact_history" in keys || host.compactHistory,
        runtimes = host.runtimes,
        backendLabel = resolvedLabel,
        legacyHostCapabilities = legacyAgy,
    )
}

internal fun permissionProfileLabel(id: String): String = when (id) {
    ":default" -> "Default (ask)"
    ":read-only" -> "Read-only"
    ":workspace" -> "Workspace write"
    ":danger-full-access" -> "Full access"
    else -> id
}

internal data class SessionPermissionProfile(val id: String, val description: String, val allowed: Boolean) {
    val label get() = permissionProfileLabel(id)
}

internal val permissionModes = linkedMapOf(
    "host-default" to "Host default",
    "read-only" to "Read-only",
    "workspace-write" to "Workspace write",
    "full-access" to "Full access"
)

internal val antigravityStartModes = linkedMapOf(
    "default" to ("Default" to "Ask before edits and commands, per your permission settings."),
    "accept-edits" to ("Accept edits" to "Approve file edits in the workspace without asking."),
    "auto" to ("Auto" to "Approve edits and safe commands; ask before irreversible actions."),
    "plan" to ("Plan" to "Plan carefully before executing a task."),
)

internal fun newThreadParams(
    model: String,
    mode: String,
    workspace: String = "",
    projectId: String = "",
    standalone: Boolean = false,
    agent: String = CODEX_AGENT,
    explicitAgent: Boolean = false,
    effort: String = "",
    includeAntigravityOptions: Boolean = false,
    supportsStartOptions: Boolean = includeAntigravityOptions,
    supportsSessionOptions: Boolean = (agent == ANTIGRAVITY_AGENT),
    supportsPermissionMode: Boolean = (agent == CODEX_AGENT),
): JSONObject {
    require(validRuntimeId(agent))
    require(if (supportsSessionOptions) mode in permissionModes || mode in antigravityStartModes else mode in permissionModes)
    require(!standalone || (workspace.isBlank() && projectId.isBlank()))
    if (supportsStartOptions && supportsSessionOptions) {
        require(validModelId(model) && validEffort(effort))
    }
    return JSONObject().apply {
        if (explicitAgent || supportsSessionOptions) put("agent", agent)
        if (standalone) put("standalone", true)
        if (workspace.isNotBlank()) put("workspace", workspace)
        if (projectId.isNotBlank()) put("project_id", projectId)
        if (supportsSessionOptions) {
            if (supportsStartOptions) {
                if (model.isNotBlank()) put("model", model.trim())
                if (effort.isNotBlank()) put("effort", effort)
                if (mode in antigravityStartModes) put("mode", mode)
            }
        } else if (model.isNotBlank()) {
            put("model", model)
        }
        if (supportsPermissionMode && mode != "host-default") put("permission_mode", mode)
    }
}

internal fun turnStartParams(
    thread: String,
    text: String,
    model: String,
    effort: String = "",
    attachments: List<Attachment> = emptyList(),
    references: List<PromptReference> = emptyList(),
    agent: String = CODEX_AGENT,
    supportsTurnModelOverride: Boolean = (agent != ANTIGRAVITY_AGENT),
): JSONObject =
    JSONObject().put("thread_id", thread).put("text", text).apply {
        require(validRuntimeId(agent))
        if (!supportsTurnModelOverride) {
            val tabRefs = references.filter { it.kind == "browser_tab" }
            if (tabRefs.isNotEmpty()) put("references", org.json.JSONArray().apply { tabRefs.forEach { put(it.selectionJson()) } })
            if (attachments.isNotEmpty()) put("attachments", org.json.JSONArray().apply { attachments.forEach { put(it.toJson()) } })
            return@apply
        }
        if (references.isNotEmpty()) put("references", org.json.JSONArray().apply { references.forEach { put(it.selectionJson()) } })
        require(validModelId(model) && validEffort(effort))
        if (attachments.isNotEmpty()) put("attachments", org.json.JSONArray().apply { attachments.forEach { put(it.toJson()) } })
        if (model.isNotBlank()) put("model", model.trim())
        if (effort.isNotBlank()) put("effort", effort)
    }

internal fun turnSteerParams(
    thread: String,
    turn: String,
    text: String,
    workspace: String,
    attachments: List<Attachment> = emptyList(),
    references: List<PromptReference> = emptyList(),
): JSONObject =
    JSONObject().put("thread_id", thread).put("turn_id", turn).put("text", text).apply {
        if (workspace.isNotBlank()) put("workspace", workspace)
        if (attachments.isNotEmpty()) put("attachments", org.json.JSONArray().apply { attachments.forEach { put(it.toJson()) } })
        if (references.isNotEmpty()) put("references", org.json.JSONArray().apply { references.forEach { put(it.selectionJson()) } })
    }

internal fun BackendCapabilities.supportedNewThreadParams(model: String, mode: String, workspace: String = "", projectId: String = ""): JSONObject =
    newThreadParams(
        model = model,
        mode = if (permissionProfiles) mode else "host-default",
        workspace = if (projects) workspace else "",
        projectId = if (projects) projectId else "",
        standalone = !projects || (workspace.isBlank() && projectId.isBlank()),
        agent = backend.takeIf(::validRuntimeId) ?: CODEX_AGENT,
        supportsStartOptions = startOptions,
        supportsSessionOptions = sessionOptions,
        supportsPermissionMode = permissionProfiles,
    )

internal fun BackendCapabilities.supportedTurnStartParams(
    thread: String,
    text: String,
    model: String,
    effort: String = "",
    files: List<Attachment> = emptyList(),
    references: List<PromptReference> = emptyList(),
): JSONObject = turnStartParams(
    thread = thread,
    text = text,
    model = model,
    effort = effort,
    attachments = files,
    references = if (this.references) references else references.filter { it.kind == "browser_tab" },
    agent = backend.takeIf(::validRuntimeId) ?: CODEX_AGENT,
    supportsTurnModelOverride = turnModelOverride,
)

internal fun validModelId(value: String): Boolean = value.isEmpty() ||
    (value.isNotBlank() && value.toByteArray(Charsets.UTF_8).size <= 256 && value.none { it == '\r' || it == '\n' || it == '\u0000' })

internal fun validEffort(value: String): Boolean = value.isEmpty() ||
    (value.isNotBlank() && value.toByteArray(Charsets.UTF_8).size <= 64 && value.none { it == '\r' || it == '\n' || it == '\u0000' })

internal data class ModelOption(
    val model: String,
    val name: String,
    val defaultEffort: String,
    val efforts: List<Pair<String, String>>,
    val isDefault: Boolean = false,
)

internal fun ModelOption.toJson(): JSONObject = JSONObject()
    .put("model", model)
    .put("displayName", name)
    .put("defaultReasoningEffort", defaultEffort)
    .put("isDefault", isDefault)
    .put(
        "supportedReasoningEfforts",
        JSONArray().apply {
            efforts.forEach { (effort, desc) ->
                put(JSONObject().put("reasoningEffort", effort).put("description", desc))
            }
        },
    )

internal fun readModelOption(entry: JSONObject): ModelOption? {
    val model = entry.optString("model")
    if (model.isBlank() || !validModelId(model)) return null
    val raw = entry.optJSONArray("supportedReasoningEfforts")
    val efforts = (0 until (raw?.length() ?: 0)).mapNotNull effort@{ j ->
        val item = raw?.optJSONObject(j) ?: return@effort null
        val effort = item.optString("reasoningEffort")
        if (effort.isBlank() || !validEffort(effort)) null else effort to item.optString("description")
    }.distinctBy { it.first }
    return ModelOption(
        model = model,
        name = entry.optString("displayName").ifBlank { model },
        defaultEffort = entry.optString("defaultReasoningEffort"),
        efforts = efforts,
        isDefault = entry.optBoolean("isDefault", entry.optBoolean("is_default", false)),
    )
}

internal fun readModels(result: JSONObject): List<ModelOption> {
    val data = result.optJSONArray("data") ?: return emptyList()
    return (0 until data.length()).mapNotNull { i ->
        data.optJSONObject(i)?.let(::readModelOption)
    }
}

internal fun withWorkspace(params: JSONObject, workspace: String): JSONObject = params.apply {
    if (workspace.isNotEmpty()) put("workspace", workspace)
}

internal fun agentsListParams(workspace: String): JSONObject = JSONObject().apply {
    if (workspace.isNotBlank()) put("workspace", workspace)
}

internal fun modelsListParams(agent: String, workspace: String, cursor: String = "", routed: Boolean): JSONObject =
    JSONObject().put("limit", 100).apply {
        require(validRuntimeId(agent))
        if (routed) put("agent", agent)
        if (workspace.isNotBlank()) put("workspace", workspace)
        if (cursor.isNotBlank()) put("cursor", cursor)
    }

internal fun threadsListParams(agent: String, archived: Boolean, cursor: String = "", routed: Boolean): JSONObject =
    JSONObject().put("limit", 100).put("all_workspaces", true).put("archived", archived).apply {
        require(validRuntimeId(agent))
        if (routed) put("agent", agent)
        if (cursor.isNotBlank()) put("cursor", cursor)
    }

internal fun threadDiscoveryWarning(result: JSONObject): String {
    val raw = result.opt("discovery_warning") as? String ?: return ""
    return when {
        raw == "antigravity_unavailable" -> "Antigravity discovery unavailable. Showing saved conversations; refresh to retry."
        raw == "opencode_unavailable" -> "OpenCode discovery unavailable. Showing saved conversations; refresh to retry."
        SAFE_DISCOVERY_WARNING_RE.matches(raw) ->
            "${formatRuntimeLabel(raw.removeSuffix("_unavailable"))} discovery unavailable. Showing saved conversations; refresh to retry."
        else -> ""
    }
}

internal data class RuntimeScope(val agent: String, val workspace: String) {
    init { require(validRuntimeId(agent)) }
}

internal const val MODEL_CATALOGUE_FRESH_TTL_MS = 900_000L

internal const val MODEL_CATALOGUE_PERSIST_MAX_SCOPES = 16

internal data class CachedModelCatalogue(
    val models: List<ModelOption>,
    val status: String,
    val fetchedAtMs: Long,
)

internal fun modelCatalogueCacheScope(
    agent: String,
    workspace: String,
    capabilities: BackendCapabilities,
): RuntimeScope = RuntimeScope(
    agent = agent,
    workspace = if (capabilities.requiresStartModel) workspace else "",
)

internal fun modelCatalogueCacheSnapshotToJson(
    snapshot: List<Pair<RuntimeScope, CachedModelCatalogue>>,
    maxScopes: Int = MODEL_CATALOGUE_PERSIST_MAX_SCOPES,
): JSONArray = JSONArray().apply {
    snapshot.takeLast(maxScopes).forEach { (scope, entry) ->
        put(
            JSONObject()
                .put("agent", scope.agent)
                .put("workspace", scope.workspace)
                .put("status", entry.status)
                .put("fetched_at_ms", entry.fetchedAtMs)
                .put("data", JSONArray().apply { entry.models.forEach { put(it.toJson()) } }),
        )
    }
}

internal class ModelCatalogueCache(
    private val freshTtlMs: Long = MODEL_CATALOGUE_FRESH_TTL_MS,
    private val maxEntries: Int = 32,
) {
    private val entries = LinkedHashMap<RuntimeScope, CachedModelCatalogue>()

    fun get(scope: RuntimeScope): CachedModelCatalogue? = entries[scope]

    fun entriesSnapshot(): List<Pair<RuntimeScope, CachedModelCatalogue>> = entries.toList()

    fun isFresh(scope: RuntimeScope, nowMs: Long): Boolean {
        val entry = entries[scope] ?: return false
        return nowMs >= entry.fetchedAtMs && (nowMs - entry.fetchedAtMs) < freshTtlMs
    }

    fun put(scope: RuntimeScope, models: List<ModelOption>, status: String, nowMs: Long) {
        entries.remove(scope)
        entries[scope] = CachedModelCatalogue(models, status, nowMs)
        while (entries.size > maxEntries) {
            val oldest = entries.entries.iterator()
            if (!oldest.hasNext()) break
            oldest.next()
            oldest.remove()
        }
    }

    fun toJson(maxScopes: Int = MODEL_CATALOGUE_PERSIST_MAX_SCOPES): JSONArray =
        modelCatalogueCacheSnapshotToJson(entriesSnapshot(), maxScopes)

    fun restore(data: JSONArray?) {
        entries.clear()
        if (data == null) return
        val start = (data.length() - maxEntries).coerceAtLeast(0)
        for (i in start until data.length()) {
            val item = data.optJSONObject(i) ?: continue
            val agent = item.optCleanString("agent")
            if (!validRuntimeId(agent)) continue
            val workspace = item.optCleanString("workspace", trim = false)
            val status = item.optCleanString("status")
            val fetchedAtMs = (item.opt("fetched_at_ms") as? Number)?.toLong()?.takeIf { it >= 0L } ?: 0L
            val modelsArray = item.optJSONArray("data") ?: continue
            val models = (0 until modelsArray.length()).mapNotNull { j ->
                modelsArray.optJSONObject(j)?.let(::readModelOption)
            }.distinctBy { it.model }
            if (models.isEmpty() && status.isBlank()) continue
            val scope = RuntimeScope(agent, workspace)
            entries.remove(scope)
            entries[scope] = CachedModelCatalogue(models, status, fetchedAtMs)
        }
    }

    fun clear() {
        entries.clear()
    }
}

internal class ScopedRuntimeRequests {
    internal data class Request(val key: String, val scope: RuntimeScope, val cursor: String, val generation: Long)
    private val scopes = mutableMapOf<String, RuntimeScope>()
    private val generations = mutableMapOf<String, Long>()
    private val pending = mutableMapOf<Long, Request>()

    fun select(key: String, scope: RuntimeScope): Boolean {
        if (scopes[key] == scope) return false
        scopes[key] = scope
        generations[key] = generations.getOrDefault(key, 0) + 1
        pending.entries.removeAll { it.value.key == key }
        return true
    }

    fun scope(key: String): RuntimeScope? = scopes[key]

    fun isPending(key: String): Boolean {
        val gen = generations.getOrDefault(key, 0)
        return pending.values.any { it.key == key && it.generation == gen }
    }

    fun begin(id: Long, key: String, cursor: String = "") {
        val scope = scopes.getValue(key)
        pending[id] = Request(key, scope, cursor, generations.getOrDefault(key, 0))
    }

    fun take(id: Long): Request? = pending.remove(id)?.takeIf {
        scopes[it.key] == it.scope && generations[it.key] == it.generation
    }

    fun invalidate() {
        scopes.keys.forEach { generations[it] = generations.getOrDefault(it, 0) + 1 }
        pending.clear()
    }
}

internal class RuntimeThreadPages(initialAgents: List<String>) {
    private data class Request(val agent: String, val cursor: String, val generation: Long)
    private val agents = initialAgents.toMutableList()
    private var generation = 0L
    private val pages = mutableMapOf<String, List<String>>()
    private val cursors = mutableMapOf<String, String>()
    private val seen = mutableMapOf<String, MutableSet<String>>()
    private val pending = mutableMapOf<Long, Request>()
    private val updatedAt = mutableMapOf<String, Long>()
    var hadFailure: Boolean = false; private set

    init { require(agents.isNotEmpty() && agents.distinct().size == agents.size && agents.all(::validRuntimeId)) }

    val registeredAgents: List<String> get() = agents.toList()
    val ids: List<String>
        get() {
            val merged = agents.flatMap { pages[it].orEmpty() }.distinct()
            return if (updatedAt.isEmpty()) merged else merged.sortedWith(compareByDescending<String> { updatedAt[it] ?: 0L })
        }
    val loading: Boolean get() = pending.values.any { it.generation == generation }
    val hasMore: Boolean get() = cursors.values.any(String::isNotBlank)

    fun timestampsSnapshot(): Map<String, Long> = updatedAt.toMap()

    /** Dynamically registers newly discovered host runtimes without discarding loaded pages. */
    fun ensureAgents(next: List<String>) {
        next.filter(::validRuntimeId).forEach { id ->
            if (id !in agents) agents.add(id)
        }
    }

    fun setAgents(next: List<String>) {
        val cleaned = next.filter(::validRuntimeId).distinct()
        if (cleaned.isEmpty()) return
        agents.clear()
        agents.addAll(cleaned)
        pages.keys.retainAll(cleaned.toSet())
        cursors.keys.retainAll(cleaned.toSet())
        seen.keys.retainAll(cleaned.toSet())
        val activeIds = pages.values.flatten().toSet()
        updatedAt.keys.retainAll(activeIds)
    }

    fun reset() {
        generation++
        pages.clear(); cursors.clear(); seen.clear(); pending.clear(); updatedAt.clear(); hadFailure = false
    }

    /** Cancels in-flight requests on disconnect/reconnect while preserving loaded agent pages. */
    fun cancelPending() {
        generation++
        cursors.clear(); seen.clear(); pending.clear(); hadFailure = false
    }

    /** Starts a fresh list generation while keeping previously loaded rows visible until replaced. */
    fun beginRefresh() {
        generation++
        cursors.clear(); seen.clear(); pending.clear(); hadFailure = false
    }

    fun seed(agent: String, ids: List<String>, timestamps: Map<String, Long> = emptyMap()) {
        if (validRuntimeId(agent)) {
            if (agent !in agents) agents.add(agent)
            pages[agent] = ids.distinct()
            timestamps.forEach { (id, ts) ->
                if (ts > 0L) updatedAt[id] = maxOf(updatedAt[id] ?: 0L, ts)
            }
        }
    }

    fun prepend(agent: String, id: String, updatedAtMs: Long = 0L) {
        if (validRuntimeId(agent) && id.isNotBlank()) {
            if (agent !in agents) agents.add(agent)
            pages[agent] = (listOf(id) + pages[agent].orEmpty()).distinct()
            if (updatedAtMs > 0L) {
                updatedAt[id] = maxOf(updatedAt[id] ?: 0L, updatedAtMs)
            }
        }
    }

    fun touch(id: String, updatedAtMs: Long) {
        if (id.isNotBlank() && updatedAtMs > 0L) {
            updatedAt[id] = maxOf(updatedAt[id] ?: 0L, updatedAtMs)
        }
    }

    fun ensurePresent(agent: String, id: String) {
        if (validRuntimeId(agent) && id.isNotBlank()) {
            if (agent !in agents) agents.add(agent)
            if (id !in pages[agent].orEmpty()) {
                pages[agent] = listOf(id) + pages[agent].orEmpty()
            }
        }
    }

    fun remove(id: String) {
        pages.keys.toList().forEach { agent ->
            pages[agent]?.let { list -> if (id in list) pages[agent] = list - id }
        }
        updatedAt.remove(id)
    }

    fun begin(id: Long, agent: String, cursor: String = "") {
        require(agent in agents)
        pending[id] = Request(agent, cursor, generation)
    }

    fun accept(id: Long, ids: List<String>, nextCursor: String, timestamps: Map<String, Long> = emptyMap()): Boolean {
        val request = pending.remove(id)?.takeIf { it.generation == generation } ?: return false
        pages[request.agent] = if (request.cursor.isBlank()) ids.distinct() else (pages[request.agent].orEmpty() + ids).distinct()
        timestamps.forEach { (tid, ts) ->
            if (ts > 0L) updatedAt[tid] = ts
        }
        val repeated = nextCursor.isNotBlank() && (nextCursor == request.cursor || !seen.getOrPut(request.agent, ::mutableSetOf).add(nextCursor))
        cursors[request.agent] = nextCursor.takeUnless { repeated }.orEmpty()
        return true
    }

    fun fail(id: Long): Boolean {
        val matched = pending.remove(id)?.generation == generation
        if (matched) hadFailure = true
        return matched
    }

    fun initialTargets(archived: Boolean = false, archivedAgents: Set<String> = setOf(CODEX_AGENT)): List<Pair<String, String>> =
        agents.filter { !archived || it in archivedAgents }.map { it to "" }
    fun moreTargets(): List<Pair<String, String>> = agents.mapNotNull { agent -> cursors[agent]?.takeIf(String::isNotBlank)?.let { agent to it } }
}

internal data class SidebarCacheSnapshot(
    val projects: List<RemoteProject>,
    val threads: List<String>,
    val titles: Map<String, String>,
    val workspaces: Map<String, String>,
    val agents: Map<String, String>,
    val membership: Map<String, String>,
    val updatedAtMs: Map<String, Long> = emptyMap(),
)

internal fun sidebarCacheToJson(
    projects: List<RemoteProject>,
    threads: List<String>,
    titles: Map<String, String>,
    workspaces: Map<String, String>,
    agents: Map<String, String>,
    membership: Map<String, String>,
    updatedAtMs: Map<String, Long> = emptyMap(),
): JSONObject {
    val boundedThreads = threads.distinct().take(300)
    val allowed = boundedThreads.toSet()
    val projectArray = org.json.JSONArray().apply {
        projects.take(100).forEach { p ->
            put(JSONObject().put("id", p.id).put("name", p.name).put("roots", org.json.JSONArray(p.roots.take(16))))
        }
    }
    fun mapJson(source: Map<String, String>) = JSONObject().apply {
        source.forEach { (k, v) -> if (k in allowed) put(k, v) }
    }
    val json = JSONObject()
        .put("projects", projectArray)
        .put("threads", org.json.JSONArray(boundedThreads))
        .put("titles", mapJson(titles))
        .put("workspaces", mapJson(workspaces))
        .put("agents", mapJson(agents))
        .put("membership", mapJson(membership))
    if (updatedAtMs.isNotEmpty()) {
        val tsObj = JSONObject().apply {
            updatedAtMs.forEach { (k, v) -> if (k in allowed && v > 0L) put(k, v) }
        }
        if (tsObj.length() > 0) json.put("updated_at_ms", tsObj)
    }
    return json
}

internal fun readSidebarCache(json: JSONObject?): SidebarCacheSnapshot? {
    if (json == null) return null
    val rawProjects = json.optJSONArray("projects")
    val projects = (0 until (rawProjects?.length() ?: 0)).mapNotNull { i ->
        val p = rawProjects?.optJSONObject(i) ?: return@mapNotNull null
        val id = p.optString("id")
        if (id.isBlank()) return@mapNotNull null
        val rawRoots = p.optJSONArray("roots")
        val roots = (0 until (rawRoots?.length() ?: 0)).mapNotNull { j ->
            rawRoots?.optString(j)?.takeIf { it.isNotBlank() }
        }
        RemoteProject(id, p.optString("name"), roots)
    }.distinctBy { it.id }.take(100)
    val rawThreads = json.optJSONArray("threads")
    val threads = (0 until (rawThreads?.length() ?: 0)).mapNotNull { i ->
        rawThreads?.optString(i)?.takeIf { it.isNotBlank() }
    }.distinct().take(300)
    fun readMap(key: String): Map<String, String> {
        val obj = json.optJSONObject(key) ?: return emptyMap()
        val out = mutableMapOf<String, String>()
        obj.keys().forEach { k -> out[k] = obj.optString(k) }
        return out
    }
    val tsMap = buildMap {
        val obj = json.optJSONObject("updated_at_ms")
        obj?.keys()?.forEach { k ->
            val v = obj.optLong(k, 0L)
            if (v > 0L) put(k, v)
        }
    }
    if (projects.isEmpty() && threads.isEmpty()) return null
    return SidebarCacheSnapshot(
        projects = projects,
        threads = threads,
        titles = readMap("titles"),
        workspaces = readMap("workspaces"),
        agents = readMap("agents"),
        membership = readMap("membership"),
        updatedAtMs = tsMap,
    )
}

internal fun visibleThreads(
    threads: List<String>,
    agent: String,
    search: String,
    agents: Map<String, String>,
    titles: Map<String, String>,
    workspaces: Map<String, String>,
): List<String> = threads.distinct().filter { id ->
    (agent == ALL_AGENTS || agents[id] == agent) &&
        (search.isBlank() || (titles[id] ?: id).contains(search, true) || id.contains(search, true) || workspaces[id].orEmpty().contains(search, true))
}

internal fun projectName(path: String): String = path.trimEnd('/', '\\').substringAfterLast('/').substringAfterLast('\\').ifBlank { path.ifBlank { "Other sessions" } }

internal data class RemoteProject(val id: String, val name: String, val roots: List<String>)

internal fun readProjects(result: JSONObject): List<RemoteProject> {
    val data = result.optJSONArray("data") ?: return emptyList()
    return (0 until data.length()).mapNotNull { i ->
        val p = data.optJSONObject(i) ?: return@mapNotNull null
        val id = p.optString("id")
        if (id.isBlank()) return@mapNotNull null
        val roots = p.optJSONArray("roots")
        RemoteProject(id, p.optString("name"), (0 until (roots?.length() ?: 0)).mapNotNull { j -> roots?.optJSONObject(j)?.optString("path")?.takeIf { it.isNotBlank() } })
    }
}

// Empty membership marks a deliberate Desktop projectless assignment; absent membership can use roots.
internal fun readProjectMembership(data: org.json.JSONArray): Map<String, String> =
    (0 until data.length()).mapNotNull { i ->
        val thread = data.optJSONObject(i) ?: return@mapNotNull null
        val id = thread.optCleanString("id").takeIf { it.isNotBlank() } ?: return@mapNotNull null
        val project = thread.optCleanString("projectId", trim = false).takeIf { it.isNotBlank() }
        when {
            project != null -> id to project
            thread.optBoolean("projectless") -> id to ""
            else -> null
        }
    }.toMap()

internal fun projectSessions(projects: List<RemoteProject>, threads: List<String>, membership: Map<String,String>, workspaces: Map<String,String> = emptyMap()): Map<String,List<String>> {
    fun path(value: String): String {
        val normalized = value.replace('\\', '/').trimEnd('/')
        return if (normalized.length >= 2 && normalized[1] == ':') normalized.lowercase(java.util.Locale.ROOT) else normalized
    }
    val roots = projects.flatMap { p -> p.roots.filter { it.isNotBlank() }.map { path(it) to p.id } }
    val assignments = threads.associateWith { id ->
        if (membership.containsKey(id)) membership[id]
        else workspaces[id]?.takeIf { it.isNotBlank() }?.let { cwd ->
            val directory = path(cwd)
            val matches = roots.filter { (root, _) -> directory == root || directory.startsWith("$root/") }
            val longest = matches.maxOfOrNull { it.first.length }
            matches.filter { it.first.length == longest }.map { it.second }.distinct().singleOrNull()
        }
    }
    return projects.associate { project -> project.id to threads.filter { assignments[it] == project.id } }
}

internal fun filterSidebarProjects(
    projects: List<RemoteProject>,
    sessionsByProject: Map<String, List<String>>,
    search: String,
    hasFacetFilter: Boolean,
): List<RemoteProject> {
    val q = search.trim()
    return when {
        hasFacetFilter -> projects.filter { sessionsByProject[it.id].orEmpty().isNotEmpty() }
        q.isNotBlank() -> projects.filter {
            sessionsByProject[it.id].orEmpty().isNotEmpty() ||
                it.name.contains(q, ignoreCase = true) ||
                it.roots.any { root -> root.contains(q, ignoreCase = true) }
        }
        else -> projects
    }
}

internal const val MAX_EXPANDED_PROJECTS = 16

internal fun toggleExpandedProject(
    current: List<String>,
    projectId: String,
    maxEntries: Int = MAX_EXPANDED_PROJECTS,
): List<String> {
    val id = projectId.trim()
    if (id.isEmpty()) return current
    return if (id in current) current.filterNot { it == id }
    else (current + id).takeLast(maxEntries.coerceAtLeast(1))
}

internal fun markProjectExpanded(
    current: List<String>,
    projectId: String,
    maxEntries: Int = MAX_EXPANDED_PROJECTS,
): List<String> {
    val id = projectId.trim()
    if (id.isEmpty()) return current
    return (current.filterNot { it == id } + id).takeLast(maxEntries.coerceAtLeast(1))
}

internal fun isProjectsSectionCollapsed(
    collapsed: Boolean,
    hasActiveFilter: Boolean,
    visibleProjectCount: Int,
): Boolean = collapsed && !hasActiveFilter && visibleProjectCount > 0

internal fun collapseAllExpandedProjects(): List<String> = emptyList()

internal const val MAX_VISITED_THREADS = 24

internal fun recordVisitedThread(
    history: List<String>,
    threadId: String,
    cap: Int = MAX_VISITED_THREADS,
): List<String> {
    val id = threadId.trim()
    if (id.isEmpty()) return history
    return (listOf(id) + history.filterNot { it == id }).take(cap.coerceAtLeast(1))
}

internal fun previousVisitedThread(
    history: List<String>,
    currentThreadId: String,
    availableThreads: Set<String>,
): String? = history.firstOrNull { it != currentThreadId && it in availableThreads }

internal fun pruneUnreadThreads(
    unread: Set<String>,
    deleted: Set<String>,
): Set<String> = if (deleted.isEmpty() || unread.isEmpty()) unread else unread - deleted

internal fun pruneExpandedProjects(
    current: List<String>,
    validIds: Set<String>,
): List<String> {
    if (current.isEmpty()) return emptyList()
    val kept = LinkedHashSet<String>()
    for (id in current) {
        if (id in validIds) {
            kept.remove(id)
            kept.add(id)
        }
    }
    return kept.toList()
}

internal fun readExpandedProjects(
    array: org.json.JSONArray?,
    maxEntries: Int = MAX_EXPANDED_PROJECTS,
): List<String> {
    if (array == null || array.length() == 0) return emptyList()
    val ordered = LinkedHashSet<String>()
    for (i in 0 until array.length()) {
        if (array.isNull(i)) continue
        val id = array.optString(i).trim()
        if (id.isEmpty()) continue
        ordered.remove(id)
        ordered.add(id)
    }
    return ordered.toList().takeLast(maxEntries.coerceAtLeast(1))
}

internal const val MAX_PINNED_THREADS = 50

internal fun togglePinnedThread(
    current: List<String>,
    threadId: String,
    maxEntries: Int = MAX_PINNED_THREADS,
): List<String> {
    val id = threadId.trim()
    if (id.isEmpty()) return current
    return if (id in current) {
        current.filterNot { it == id }
    } else {
        (listOf(id) + current.filterNot { it == id }).take(maxEntries.coerceAtLeast(1))
    }
}

internal fun prunePinnedThreads(
    current: List<String>,
    removeIds: Set<String>,
): List<String> {
    if (current.isEmpty() || removeIds.isEmpty()) return current
    return current.filterNot { it in removeIds }
}

internal fun retainPinnedThreads(
    current: List<String>,
    validIds: Set<String>,
): List<String> {
    if (current.isEmpty()) return emptyList()
    return current.filter { it in validIds }
}

internal fun readPinnedThreads(
    array: org.json.JSONArray?,
    maxEntries: Int = MAX_PINNED_THREADS,
): List<String> {
    if (array == null || array.length() == 0) return emptyList()
    val ordered = LinkedHashSet<String>()
    for (i in 0 until array.length()) {
        if (array.isNull(i)) continue
        val id = array.optString(i).trim()
        if (id.isEmpty()) continue
        ordered.add(id)
        if (ordered.size >= maxEntries.coerceAtLeast(1)) break
    }
    return ordered.toList()
}
