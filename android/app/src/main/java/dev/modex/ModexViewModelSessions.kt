package dev.modex

import org.json.JSONObject
import java.util.UUID

internal fun shouldSelectSession(
    connected: Boolean,
    targetId: String,
    activeLoadId: String,
    historyLoading: Boolean,
    switching: Boolean,
    allowOfflineCached: Boolean = false,
): Boolean {
    if (targetId.isBlank()) return false
    if (!connected) return allowOfflineCached
    if ((historyLoading || switching) && targetId == activeLoadId) return false
    return true
}

internal enum class HistoryMode { LATEST, OLDER, JUMP, JUMP_OLDER, JUMP_NEWER }

internal data class HistoryRequest(
    val thread: String,
    val cursor: String,
    val activity: Long,
    val before: List<ChatEntry>,
    val mode: HistoryMode = if (cursor.isBlank()) HistoryMode.LATEST else HistoryMode.OLDER,
    val jumpGeneration: Long = 0L,
    val jumpTargetId: String = "",
    val backfillRemaining: Int = 0,
)

internal data class LifecycleRequest(val target: String, val generation: Long, val selection: Long, val activity: Long)

internal data class PendingAutoSend(
    val requestId: Long,
    val text: String,
    val model: String,
    val effort: String,
    val agent: String,
    val mode: String,
    val awaitingModeSwitch: Boolean = false,
    val threadId: String = "",
    val references: List<PromptReference> = emptyList(),
)

internal data class ProjectCreateMeta(val openNewChat: Boolean, val rememberParent: String)

internal fun ModexViewModel.rememberThreadTitleImpl(id: String, value: Any?, requestId: Long? = null) {
    val name = sessionTitle(value) ?: return
    if (id.isBlank()) return
    val agent = threadAgents[id] ?: return
    if (agent == ANTIGRAVITY_AGENT) {
        val eventRequest = antigravityTitleEventRequests[id]
        if (requestId != null && eventRequest != null && requestId <= eventRequest) return
        titles = titles + (id to name)
        if (requestId == null) putBoundedMutableMap(antigravityTitleEventRequests, id, sequence - 1)
        return
    }
    if (requestId == null && !runtimeCapabilities(backendCapabilities, chatAgents, agent).sessionRename) return
    titles = titles + (id to name)
}

internal fun ModexViewModel.rememberAntigravityTitleImpl(id: String, value: Any?, requestId: Long? = null) {
    if (threadAgents[id] != ANTIGRAVITY_AGENT) return
    rememberThreadTitleImpl(id, value, requestId)
}

internal fun ModexViewModel.syncHistoryLoadingFlagsImpl() {
    historyLoading = selectionRequests.isNotEmpty() || historyRequests.values.any { it.mode == HistoryMode.LATEST }
    olderHistoryLoading = historyRequests.values.any {
        it.mode == HistoryMode.OLDER || (it.mode == HistoryMode.JUMP_OLDER && it.jumpGeneration == jumpGeneration)
    }
    newerHistoryLoading = historyRequests.values.any {
        it.mode == HistoryMode.JUMP_NEWER && it.jumpGeneration == jumpGeneration
    }
    historyJumpLoading = historyRequests.values.any { it.mode == HistoryMode.JUMP && it.jumpGeneration == jumpGeneration }
}

internal fun ModexViewModel.loadHistoryImpl(older: Boolean = false, backfillRemaining: Int? = null) {
    if (!connected || selected.isBlank() || ownedThread != selected) return
    val activeJump = if (older) jumpedHistory else null
    val mode = when {
        !older -> HistoryMode.LATEST
        activeJump != null -> HistoryMode.JUMP_OLDER
        else -> HistoryMode.OLDER
    }
    val cursor = when (mode) {
        HistoryMode.LATEST -> ""
        HistoryMode.JUMP_OLDER -> activeJump?.cursor.orEmpty()
        HistoryMode.OLDER -> visibleHistory?.cursor.orEmpty()
        HistoryMode.JUMP, HistoryMode.JUMP_NEWER -> ""
    }
    if (older && (cursor.isBlank() || olderHistoryLoading || historyLoading || historyJumpLoading)) return
    if (older) { olderHistoryLoading = true; error = "" } else historyLoading = true
    val gen = if (mode == HistoryMode.JUMP_OLDER) jumpGeneration else 0L
    val useCompact = backendCapabilities.compactHistory
    val limit = when {
        useCompact -> 25
        mode == HistoryMode.OLDER || mode == HistoryMode.JUMP_OLDER -> 50
        else -> 30
    }
    val nextBackfill = (backfillRemaining ?: if (older) MAX_HISTORY_BACKFILL_PAGES - 1 else MAX_HISTORY_BACKFILL_PAGES).coerceAtLeast(0)
    val params = withWorkspace(JSONObject().put("thread_id", selected).put("include_turns", true).put("limit", limit), selectedWorkspace)
    if (useCompact) {
        params.put("view", "compact")
        if (mode == HistoryMode.LATEST) params.put("include_prompt_index", true)
    }
    if (cursor.isNotBlank()) params.put("cursor", cursor)
    request("threads/read", params, selected)?.let {
        historyRequests[it] = HistoryRequest(
            thread = selected,
            cursor = cursor,
            activity = sessions.activityVersion(selected),
            before = if (mode == HistoryMode.LATEST) messages else emptyList(),
            mode = mode,
            jumpGeneration = gen,
            backfillRemaining = nextBackfill,
        )
    } ?: syncHistoryLoadingFlagsImpl()
}

internal fun ModexViewModel.loadNewerHistoryImpl() {
    val activeJump = jumpedHistory ?: return
    val afterCursor = activeJump.afterCursor
    if (!connected || selected.isBlank() || ownedThread != selected || afterCursor.isBlank() ||
        newerHistoryLoading || historyLoading || historyJumpLoading) return
    val gen = jumpGeneration
    newerHistoryLoading = true
    error = ""
    val params = withWorkspace(
        JSONObject()
            .put("thread_id", selected)
            .put("include_turns", true)
            .put("limit", 25)
            .put("view", "compact")
            .put("after_cursor", afterCursor),
        selectedWorkspace,
    )
    request("threads/read", params, selected)?.let {
        historyRequests[it] = HistoryRequest(
            thread = selected,
            cursor = afterCursor,
            activity = sessions.activityVersion(selected),
            before = emptyList(),
            mode = HistoryMode.JUMP_NEWER,
            jumpGeneration = gen,
        )
    } ?: syncHistoryLoadingFlagsImpl()
}

internal fun ModexViewModel.loadTurnActivityImpl(turnId: String) {
    val cleanTurnId = turnId.trim()
    if (!connected || selected.isBlank() || ownedThread != selected || cleanTurnId.isBlank() || !backendCapabilities.compactHistory) return
    val cacheKey = "$selected\u0000$cleanTurnId"
    if (cacheKey in loadedTurnActivities || cacheKey in loadingTurnActivityKeys) return
    loadingTurnActivityKeys = loadingTurnActivityKeys + cacheKey
    turnActivityErrors = turnActivityErrors - cacheKey
    val params = withWorkspace(
        JSONObject().put("thread_id", selected).put("turn_id", cleanTurnId),
        selectedWorkspace,
    )
    val reqId = request("threads/turn_activity", params, selected)
    if (reqId != null) {
        turnActivityRequests[reqId] = selected to cleanTurnId
    } else {
        loadingTurnActivityKeys = loadingTurnActivityKeys - cacheKey
    }
}

internal fun ModexViewModel.jumpToPromptImpl(anchor: PromptAnchor) {
    if (!connected || selected.isBlank() || ownedThread != selected ||
        historyLoading || historyJumpLoading ||
        anchor.cursor.isBlank()) return
    val gen = ++jumpGeneration
    historyJumpLoading = true
    error = ""
    val useCompact = backendCapabilities.compactHistory
    val params = withWorkspace(
        JSONObject().put("thread_id", selected).put("include_turns", true).put("limit", if (useCompact) 25 else 15).put("cursor", anchor.cursor),
        selectedWorkspace,
    )
    if (useCompact) params.put("view", "compact")
    request("threads/read", params, selected)?.let {
        historyRequests[it] = HistoryRequest(
            thread = selected,
            cursor = anchor.cursor,
            activity = sessions.activityVersion(selected),
            before = emptyList(),
            mode = HistoryMode.JUMP,
            jumpGeneration = gen,
            jumpTargetId = anchor.id,
            backfillRemaining = MAX_HISTORY_BACKFILL_PAGES,
        )
    } ?: syncHistoryLoadingFlagsImpl()
}

internal fun ModexViewModel.returnToLatestHistoryImpl() {
    jumpGeneration++
    jumpedHistory = null
    jumpedScrollTargetId = ""
    syncHistoryLoadingFlagsImpl()
}

internal fun ModexViewModel.openAgentImpl(agent: AgentTimeline) {
    if (!connected || selected.isBlank() || !canOpenAgentConversation(sessionAgent, agent) ||
        messages.none { entry -> entry.agentActivity?.targets?.any { it.id == agent.id } == true }) return
    agentConversation.open(agent)
    loadAgentHistoryImpl()
}

internal fun ModexViewModel.openOrchestratorStepImpl(
    step: OrchestratorRunStep,
    runWorkspace: String,
    fileWorkspace: String = runWorkspace,
) {
    val threadId = step.threadId.trim()
    if (!connected || threadId.isBlank()) return
    val statusString = when (step.status) {
        OrchestratorStepStatus.RUNNING, OrchestratorStepStatus.WAITING_DECISION -> "running"
        OrchestratorStepStatus.COMPLETED -> "completed"
        OrchestratorStepStatus.FAILED -> "errored"
        OrchestratorStepStatus.CANCELLED -> "interrupted"
        else -> "pendingInit"
    }
    val roleTitle = when (step.role) {
        OrchestratorRoleId.PLANNER.wireKey -> trNow("Planner", "Lập kế hoạch")
        OrchestratorRoleId.IMPLEMENTER.wireKey -> trNow("Implementer", "Triển khai")
        OrchestratorRoleId.REVIEWER.wireKey -> trNow("Reviewer", "Đánh giá")
        OrchestratorRoleId.DEPLOYER.wireKey -> trNow("Deployer", "Phát hành")
        else -> step.role.replaceFirstChar { it.uppercaseChar() }
    }
    val roundSuffix = if (step.round > 1 || step.role == OrchestratorRoleId.IMPLEMENTER.wireKey || step.role == OrchestratorRoleId.REVIEWER.wireKey) {
        " R${step.round}"
    } else ""
    val runtimeTitle = step.agentLabel.ifBlank { formatRuntimeLabel(step.agent) }
    val stepReadWorkspace = step.worktreePath.ifBlank { runWorkspace }.ifBlank { selectedWorkspace }
    val stepFileWorkspace = fileWorkspace.ifBlank { runWorkspace }.ifBlank { selectedWorkspace }
    agentConversation.open(
        target = AgentTimeline(
            id = threadId,
            label = "$roleTitle$roundSuffix · $runtimeTitle",
            status = statusString,
            milestones = emptyList(),
            openable = true,
        ),
        workspace = stepReadWorkspace,
        isOrchestratorStep = true,
        agentRuntimeId = step.agent,
        fileWorkspace = stepFileWorkspace,
    )
    loadAgentHistoryImpl()
}

internal fun ModexViewModel.loadAgentHistoryImpl(older: Boolean = false) {
    val agent = agentConversation.agent ?: return
    if (agentConversation.loading || !connected || (!agentConversation.isOrchestratorStep && selected.isBlank())) return
    val targetWorkspace = agentConversation.workspace.ifBlank { selectedWorkspace }
    val params = withWorkspace(JSONObject().put("thread_id", agent.id).put("include_turns", true).put("limit", 10), targetWorkspace)
    if (older) {
        if (agentConversation.cursor.isBlank()) return
        params.put("cursor", agentConversation.cursor)
    }
    request("threads/read", params, tag = "agent-history")?.let { agentConversation.begin(it, older) }
}

internal fun ModexViewModel.leaveSessionImpl() {
    agentConversation.close()
    cacheVisibleHistoryImpl()
    selectionGeneration++
    settingsRevision++
    modelRevision++
    var nextHandledPlans = handledPlans
    pending.values.forEach { (method, tag) ->
        if (method == "plans/respond") nextHandledPlans = appendBoundedSet(nextHandledPlans, tag)
    }
    handledPlans = nextHandledPlans
    planSending = false
    references.clear()
    nativeCommands.clear()
    workspaceFiles.clear()
    if (selected.isNotBlank()) lastThread = selected
    ownedThread = ""
    pendingAutoSend = null
    sessions.clearSelection()
    sessionStatus = null; sessionStatusLoading = false; sessionStatusError = ""; modeChanging = false; modeUncertain = false; takeoverThread = ""
    sessionRequests.clear()
    goal = null; goalLoading = false; goalWorking = false; goalUncertain = false; goalError = ""; goalRevision++
    goalRequests.clear()
    checkpointState.resetTransientState(clearScopeRunId = true)
    gitState.resetTransientState(clearScopeRunId = true)
    previewState.resetTransientState(closeTunnel = true, clearScopeRunId = true)
    agyOptions = emptyList(); agyOptionRequest = null; agyOptionsError = ""; agyOptionsUncertain = false
    agyModeRestoreRequired = false; agyOptionsRevision++
    permissionProfiles = emptyList()
    permissionsWorking = false
    permissionsMessage = ""
    quotaSnapshot = null
    quotaFailure = ""
    quotaRevision++
    historyLoading = false; olderHistoryLoading = false; hasOlderHistory = false
    visibleHistory = null; selectionRequests.clear(); historyRequests.clear()
    jumpGeneration++; jumpedHistory = null; latestPromptAnchor = null; historyJumpLoading = false; newerHistoryLoading = false; jumpedScrollTargetId = ""; sessionPromptIndex = emptyList(); turnActivityRequests.clear(); loadingTurnActivityKeys = emptySet(); turnActivityErrors = emptyMap()
}

internal fun ModexViewModel.createImpl(model: String, mode: String, effort: String = "", workspace: String = "", projectId: String = "", agent: String = "") {
    if (!connected) return
    val runtime = agent.ifBlank { defaultChatAgent(backendCapabilities) }
    if (!validRuntimeId(runtime)) return
    val runtimeCaps = runtimeCapabilities(backendCapabilities, chatAgents, runtime)
    val advertised = chatAgents.firstOrNull { it.id == runtime }
    if ((backendCapabilities.runtimeRouting || runtime != backendCapabilities.backend) && advertised?.ready != true) {
        error = advertised?.reason.orEmpty().ifBlank { "${advertised?.label ?: formatRuntimeLabel(runtime)} is unavailable on this host." }
        return
    }
    if (runtimeCaps.providerModelDisambiguation && ambiguousOpenCodeModel(model, newChatModels)) {
        error = CHOOSE_OPENCODE_PROVIDER
        return
    }
    clearSelectionImpl()
    lastThread = ""
    val runtimeDefault = runtimeDefaultModelImpl(runtime)
    val optionsOnlyRuntime = runtimeCaps.sessionOptions && !runtimeCaps.turnModelOverride
    val includeStartOptions = optionsOnlyRuntime && runtimeCaps.startOptions
    val choice = when {
        !optionsOnlyRuntime -> resolveModelChoice(ModelChoice(model.ifBlank { runtimeDefault.model }, effort), null, runtimeDefault, newChatModels).toJson().toString()
        includeStartOptions && (model.isNotBlank() || effort.isNotBlank()) -> ModelChoice(model.trim(), effort).toJson().toString()
        else -> ""
    }
    val params = if (backendCapabilities.runtimeRouting || runtime != backendCapabilities.backend) {
        newThreadParams(
            model = model,
            mode = mode,
            workspace = workspace,
            projectId = projectId,
            standalone = workspace.isBlank() && projectId.isBlank(),
            agent = runtime,
            explicitAgent = backendCapabilities.runtimeRouting || runtime != backendCapabilities.backend,
            effort = effort,
            supportsStartOptions = includeStartOptions,
            supportsSessionOptions = optionsOnlyRuntime,
            supportsPermissionMode = runtimeCaps.permissionProfiles,
        )
    } else backendCapabilities.supportedNewThreadParams(model, mode, workspace, projectId)
    request("threads/start", params, choice)?.let { selectionRequests += it } ?: run { historyLoading = false }
}

internal fun ModexViewModel.createAndSendImpl(
    text: String,
    agent: String = "",
    model: String = "",
    effort: String = "",
    mode: String = "default",
    workspace: String = "",
    references: List<PromptReference> = emptyList(),
): Boolean {
    val trimmedText = text.trim()
    val tabRefs = references.filter { it.kind == "browser_tab" }
    if (!connected || (trimmedText.isEmpty() && tabRefs.isEmpty()) || pendingAutoSend != null || historyLoading || switching()) return false
    val savedDefaultAgent = runCatching { getApplication<ModexApplication>().appPrefs.defaultAgent }.getOrDefault("")
    val runtime = agent.ifBlank {
        savedDefaultAgent.takeIf { id -> id.isNotBlank() && chatAgents.any { it.id == id && it.ready } }
            ?: defaultChatAgent(backendCapabilities)
    }
    if (!validRuntimeId(runtime) || !validModelId(model) || !validEffort(effort)) return false
    val runtimeCaps = runtimeCapabilities(backendCapabilities, chatAgents, runtime)
    val advertised = chatAgents.firstOrNull { it.id == runtime }
    if ((backendCapabilities.runtimeRouting || runtime != backendCapabilities.backend) && advertised?.ready != true) {
        error = advertised?.reason.orEmpty().ifBlank { "${advertised?.label ?: formatRuntimeLabel(runtime)} is unavailable on this host." }
        return false
    }
    if (runtimeCaps.providerModelDisambiguation && ambiguousOpenCodeModel(model, newChatModels)) {
        error = CHOOSE_OPENCODE_PROVIDER
        return false
    }
    val resolvedMode = if (runtimeCaps.planMode && mode == "plan") "plan" else "default"
    val runtimeDefault = runtimeDefaultModelImpl(runtime)
    val optionsOnlyRuntime = runtimeCaps.sessionOptions && !runtimeCaps.turnModelOverride
    val includeStartOptions = optionsOnlyRuntime && runtimeCaps.startOptions
    val resolvedModel = when {
        optionsOnlyRuntime && !includeStartOptions -> ""
        model.isNotBlank() -> model.trim()
        runtimeDefault.model.isNotBlank() -> runtimeDefault.model
        else -> ""
    }
    val resolvedEffort = when {
        optionsOnlyRuntime && !includeStartOptions -> ""
        effort.isNotBlank() -> effort.trim()
        resolvedModel.isNotBlank() && resolvedModel == runtimeDefault.model -> runtimeDefault.effort
        else -> ""
    }
    val startMode = if (includeStartOptions && runtimeCaps.sessionModes) resolvedMode else "host-default"
    val choice = when {
        !optionsOnlyRuntime -> resolveModelChoice(ModelChoice(resolvedModel, resolvedEffort), null, runtimeDefault, newChatModels).toJson().toString()
        includeStartOptions && (resolvedModel.isNotBlank() || resolvedEffort.isNotBlank()) -> ModelChoice(resolvedModel, resolvedEffort).toJson().toString()
        else -> ""
    }
    val params = if (backendCapabilities.runtimeRouting || runtime != backendCapabilities.backend) {
        newThreadParams(
            model = resolvedModel,
            mode = startMode,
            workspace = workspace,
            projectId = "",
            standalone = workspace.isBlank(),
            agent = runtime,
            explicitAgent = backendCapabilities.runtimeRouting || runtime != backendCapabilities.backend,
            effort = resolvedEffort,
            supportsStartOptions = includeStartOptions,
            supportsSessionOptions = optionsOnlyRuntime,
            supportsPermissionMode = runtimeCaps.permissionProfiles,
        )
    } else backendCapabilities.supportedNewThreadParams(resolvedModel, startMode, workspace, "")

    clearSelectionImpl()
    lastThread = ""
    val reqId = request("threads/start", params, choice) ?: run {
        historyLoading = false
        return false
    }
    selectionRequests += reqId
    pendingAutoSend = PendingAutoSend(
        requestId = reqId,
        text = text,
        model = resolvedModel,
        effort = resolvedEffort,
        agent = runtime,
        mode = resolvedMode,
        references = tabRefs,
    )
    // Keep the draft visible while threads/start is in flight; responses will clear it after send.
    return false
}

internal fun ModexViewModel.refreshProjectsImpl() {
    if (!connected || !backendCapabilities.projects) return
    projectCursors.clear()
    pendingProjects = mutableListOf()
    val projGen = ++projectsListGeneration
    projectListRequests.clear()
    request("projects/list", JSONObject().put("limit", 100))?.let { projectListRequests[it] = projGen }
}

internal fun ModexViewModel.createProjectImpl(
    name: String,
    workspace: String,
    createDir: Boolean = false,
    initGit: Boolean = false,
    openNewChat: Boolean = false,
    idempotencyKey: String = UUID.randomUUID().toString(),
    rememberParent: String = "",
) {
    if (!backendCapabilities.projectCreation || !connected || projectCreating || name.isBlank() || workspace.isBlank()) return
    projectCreating = true
    projectCreateError = ""
    error = ""
    val params = createProjectParams(
        name = name,
        workspace = workspace,
        idempotencyKey = idempotencyKey,
        createDir = createDir,
        initGit = initGit,
        supportsProjectInit = backendCapabilities.projectInit,
    )
    request("projects/create", params)?.let { reqId ->
        projectCreateRequests[reqId] = ProjectCreateMeta(openNewChat = openNewChat, rememberParent = rememberParent)
    } ?: run { projectCreating = false }
}

internal fun ModexViewModel.toggleProjectExpandedImpl(projectId: String) {
    val next = toggleExpandedProject(expandedProjects, projectId)
    if (next == expandedProjects) return
    expandedProjects = next
    schedulePersistImpl(urgent = false)
}

internal fun ModexViewModel.toggleProjectsCollapsedImpl() {
    projectsCollapsed = !projectsCollapsed
    schedulePersistImpl(urgent = false)
}

internal fun ModexViewModel.collapseAllProjectsImpl() {
    if (expandedProjects.isEmpty()) return
    expandedProjects = collapseAllExpandedProjects()
    schedulePersistImpl(urgent = false)
}

internal fun ModexViewModel.togglePinThreadImpl(threadId: String) {
    val next = togglePinnedThread(pinnedThreads, threadId)
    if (next == pinnedThreads) return
    pinnedThreads = next
    schedulePersistImpl(urgent = false)
}

internal fun ModexViewModel.deleteProjectImpl(projectId: String, confirmed: Boolean = false) {
    if (!backendCapabilities.projectDeletion || !connected || !confirmed || projectId.isBlank() || projectId in actionProjects) return
    if (projects.none { it.id == projectId }) return
    error = ""
    request("projects/delete", JSONObject().put("project_id", projectId).put("confirm", true), projectId)?.let {
        actionProjects += projectId
    }
}

internal fun ModexViewModel.selectImpl(id: String) {
    val cachedAvailable = hasCachedHistory(id)
    if (!shouldSelectSession(connected, id, lastThread, historyLoading, switching(), allowOfflineCached = cachedAvailable)) return
    if (!connected) {
        if (!cachedAvailable) return
        offlineViewingThread = id
        lastThread = id
        reconnectThread = id
        unreadThreads = unreadThreads - id
        recentVisitedThreads = recordVisitedThread(recentVisitedThreads, id)
        selectedWorkspace = threadWorkspaces[id].orEmpty()
        historyLoading = false
        error = ""
        return
    }
    offlineViewingThread = ""
    clearSelectionImpl()
    pendingSelectedThread = id
    lastThread = id
    unreadThreads = unreadThreads - id
    recentVisitedThreads = recordVisitedThread(recentVisitedThreads, id)
    request("threads/resume", withWorkspace(JSONObject().put("thread_id", id), threadWorkspaces[id].orEmpty()), id)
        ?.let { selectionRequests += it }
        ?: run { pendingSelectedThread = ""; historyLoading = false }
}

internal fun ModexViewModel.clearSelectionImpl() {
    leaveSessionImpl()
    attachments.clearError()
    promptDrafts.clearError()
    reconnectThread = ""
    pendingSelectedThread = ""
    offlineViewingThread = ""
    selectedWorkspace = ""
    takeoverThread = ""
    error = ""
    historyLoading = true
}

internal fun ModexViewModel.takeOverImpl() {
    val target = takeoverThread
    if (!backendCapabilities.takeover || !connected || target.isBlank() || busy || historyLoading || switching()) return
    takeoverThread = ""
    error = ""
    historyLoading = true
    request("threads/takeover", withWorkspace(JSONObject().put("thread_id", target).put("confirm", true), threadWorkspaces[target].orEmpty()), target)?.let { selectionRequests += it }
        ?: run { historyLoading = false }
}

internal fun ModexViewModel.invalidateSessionRequestsImpl() {
    cancelExternalThreadsRefreshImpl()
    listGeneration++; listRequests.clear(); lifecycleRequests.clear(); actionThreads = emptySet(); actionProjects = emptySet()
    projectsListGeneration++; projectListRequests.clear()
    sharedThreadPages.cancelPending(); catalogueRequests.invalidate(); pendingProjects = null
    catalogueCursors.clear(); pendingCatalogueEntries.clear(); catalogueBackgroundRefresh.clear(); modelsLoading = false; newChatModelsLoading = false
    observationRequests.clear(); observationAgain.clear(); threadListLoading = false
    orchestratorState.invalidatePendingRequests()
}

internal fun ModexViewModel.showArchivedImpl(value: Boolean) {
    val archivedSupported = backendCapabilities.sessionLifecycle ||
        chatAgents.any { runtimeCapabilities(backendCapabilities, chatAgents, it.id).archivedList }
    if (!archivedSupported) return
    if (archived == value) return
    archived = value; listGeneration++; threadListLoading = false; lastThreadsRefreshedAtMs = 0L
    threads = emptyList(); nextCursor = null; error = ""
    refreshThreadsImpl(clearExisting = true)
}

internal fun ModexViewModel.renameImpl(target: String, newName: String) {
    val trimmed = newName.trim()
    if (trimmed.isEmpty() || trimmed.toByteArray(Charsets.UTF_8).size > 256 || trimmed.any { it.isISOControl() }) return
    val agent = threadAgents[target] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", target))
    val targetCaps = runtimeCapabilities(backendCapabilities, chatAgents, agent)
    if (!targetCaps.sessionRename || !connected || target !in threads || target in actionThreads) return
    val params = withWorkspace(JSONObject().put("thread_id", target).put("name", trimmed), threadWorkspaces[target].orEmpty())
    request("threads/rename", params, target, targetCaps)?.let {
        lifecycleRequests[it] = LifecycleRequest(target, listGeneration, selectionGeneration, sessions.activityVersion(target))
        actionThreads += target
    }
}

internal fun ModexViewModel.lifecycleImpl(action: String, target: String, confirmed: Boolean = false, messageId: String = "") {
    val targetCaps = runtimeCapabilities(backendCapabilities, chatAgents, threadAgents[target] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", target)))
    if (!targetCaps.sessionLifecycle || !connected || target !in threads || target in actionThreads || action !in listOf("archive", "unarchive", "delete", "fork")) return
    if ((action == "unarchive") != archived && action != "delete") return
    if (action == "delete" && !confirmed) return
    if (action == "fork" && (target in runningThreads || decisions.any { it.optString("thread_id") == target } || historyLoading || switching())) return
    val params = withWorkspace(JSONObject().put("thread_id", target), threadWorkspaces[target].orEmpty())
    if (action == "delete") params.put("confirm", true)
    if (action == "fork" && messageId.isNotBlank()) params.put("message_id", messageId.trim())
    request("threads/$action", params, target, targetCaps)?.let {
        lifecycleRequests[it] = LifecycleRequest(target, listGeneration, selectionGeneration, sessions.activityVersion(target))
        actionThreads += target
    }
}

internal fun ModexViewModel.forkFromMessageImpl(target: String, messageId: String) {
    val cleanMessageId = messageId.trim()
    if (cleanMessageId.isEmpty()) return
    lifecycleImpl("fork", target, messageId = cleanMessageId)
}

internal fun ModexViewModel.observeImpl(target: String) {
    if (!connected || target.isBlank() || legacyIsSubagentThreadId(target) || target in knownSubagentIds || orchestratorState.isStepThread(target)) return
    if (observationRequests.values.any { it.first == target }) { observationAgain += target; return }
    if (observationRequests.size >= 32) return
    val params = withWorkspace(JSONObject().put("thread_id", target).put("include_turns", true).put("limit", if (backendCapabilities.compactHistory) 25 else 30), threadWorkspaces[target].orEmpty())
    if (backendCapabilities.compactHistory) params.put("view", "compact")
    request("threads/read", params, target)?.let { observationRequests[it] = target to sessions.activityVersion(target) }
}

internal fun ModexViewModel.refreshThreadsIfStaleImpl(maxAgeMs: Long = 45_000L) {
    if (!connected || threadListLoading) return
    val hasCached = threads.isNotEmpty() || projects.isNotEmpty()
    if (hasCached && lastThreadsRefreshedAtMs > 0L && (System.currentTimeMillis() - lastThreadsRefreshedAtMs) < maxAgeMs) return
    refreshThreadsImpl(clearExisting = false)
}

internal fun ModexViewModel.refreshThreadsImpl(clearExisting: Boolean = false) {
    if (!connected || threadListLoading) return
    projectCursors.clear()
    if (clearExisting) {
        projects = emptyList()
        projectStatus = ""
        pendingProjects = null
    } else {
        pendingProjects = mutableListOf()
    }
    if (backendCapabilities.projects) {
        if (projects.isEmpty()) projectStatus = "Loading projects…"
        val projGen = ++projectsListGeneration
        projectListRequests.clear()
        request("projects/list", JSONObject().put("limit", 100))?.let { projectListRequests[it] = projGen }
    }
    threadCursors.clear(); threadListStatus = ""; threadListLoading = true
    if (backendCapabilities.runtimeRouting) {
        if (clearExisting) {
            sharedThreadPages.reset()
            threads = emptyList(); nextCursor = null
        } else {
            sharedThreadPages.beginRefresh()
        }
        val archivedAgents = sharedThreadPages.registeredAgents.filter { agent ->
            runtimeCapabilities(backendCapabilities, chatAgents, agent).archivedList
        }.toSet().ifEmpty { setOf(defaultChatAgent(backendCapabilities)) }
        sharedThreadPages.initialTargets(archived, archivedAgents).forEach { (agent, cursor) ->
            request("threads/list", threadsListParams(agent, archived, cursor, routed = true), agent)?.let { sharedThreadPages.begin(it, agent, cursor) }
        }
        threadListLoading = sharedThreadPages.loading
    } else {
        if (clearExisting) {
            threads = emptyList(); nextCursor = null
        }
        request("threads/list", threadsListParams(defaultChatAgent(backendCapabilities), archived, routed = false))?.let { listRequests[it] = listGeneration }
    }
}

internal fun ModexViewModel.moreImpl() {
    if (!connected || threadListLoading) return
    if (backendCapabilities.runtimeRouting) {
        sharedThreadPages.moreTargets().forEach { (agent, cursor) ->
            request("threads/list", threadsListParams(agent, archived, cursor, routed = true), agent)?.let { sharedThreadPages.begin(it, agent, cursor) }
        }
        threadListLoading = sharedThreadPages.loading
    } else nextCursor?.let {
        threadListLoading = true
        request("threads/list", threadsListParams(defaultChatAgent(backendCapabilities), archived, it, routed = false), "more")?.let { req -> listRequests[req] = listGeneration }
    }
}
