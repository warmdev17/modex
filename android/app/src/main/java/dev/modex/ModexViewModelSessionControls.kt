package dev.modex

import org.json.JSONObject

internal data class SteeringDraft(val thread: String, val draft: PromptDraft?, val expectedTurn: String = "")

internal fun canChangeAntigravityOption(
    id: String,
    busy: Boolean,
    historyLoading: Boolean,
    uncertain: Boolean,
    hasPendingDecision: Boolean,
    modeRestoreRequired: Boolean,
): Boolean {
    if (historyLoading || uncertain || hasPendingDecision) return false
    if (busy && (id == "mode" || id == "orchestrator_planner" || id == "orchestrator_executor")) return false
    if (modeRestoreRequired && id != "mode") return false
    return true
}

internal data class SessionRequest(
    val thread: String,
    val generation: Long,
    val settingsRevision: Long,
    val quotaRevision: Long = 0,
    val contextRevision: Long = 0,
    val modelRevision: Long = 0,
    val silent: Boolean = false,
)

internal data class GoalRequest(val thread: String, val generation: Long, val revision: Long, val mutation: Boolean)

internal data class AgyOptionRequest(val id: Long, val revision: Long, val option: String, val value: String)

internal fun ModexViewModel.runtimeDefaultModelImpl(agent: String): ModelChoice {
    val userDef = runCatching { getApplication<ModexApplication>().appPrefs.defaultModelFor(agent) }.getOrNull()
    if (userDef != null && userDef.model.isNotBlank()) return userDef
    return hostChoice.takeIf { agent == backendCapabilities.backend } ?: ModelChoice()
}

internal fun ModexViewModel.choiceForImpl(id: String = selected) =
    resolveModelChoice(modelChoices[id], null, runtimeDefaultModelImpl(threadAgents[id] ?: sessionAgent), models)

internal fun ModexViewModel.chooseModelImpl(model: String, effort: String) {
    if (!sessionCapabilities.turnModelOverride || selected.isBlank() || model.isBlank() || !validModelId(model) || !validEffort(effort)) return
    modelChoices = putBoundedMap(modelChoices, selected, resolveModelChoice(ModelChoice(model.trim(), effort), null, runtimeDefaultModelImpl(sessionAgent), models))
    modelRevision++
    schedulePersistImpl(urgent = true)
}

internal fun ModexViewModel.syncReportedRuntimeModelImpl(id: String, agent: String, model: String, effort: String) {
    val trimmed = model.trim()
    if (id.isBlank() || trimmed.isBlank() || !validModelId(trimmed)) return
    val safeEffort = effort.trim().takeIf { it.isNotEmpty() && validEffort(it) }.orEmpty()
    val next = resolveModelChoice(ModelChoice(trimmed, safeEffort), null, runtimeDefaultModelImpl(agent), models)
    if (modelChoices[id] != next) {
        modelChoices = putBoundedMap(modelChoices, id, next)
        schedulePersistImpl(urgent = true)
    }
}

internal fun ModexViewModel.rememberChoiceImpl(id: String, reported: ModelChoice? = null) {
    val choice = resolveModelChoice(modelChoices[id], reported, runtimeDefaultModelImpl(threadAgents[id] ?: sessionAgent), models)
    if (choice.model.isNotBlank()) modelChoices = putBoundedMap(modelChoices, id, choice)
}

internal fun ModexViewModel.refreshNativeCommandsImpl() {
    if (!sessionCapabilities.supportsCommands || !connected || selected.isBlank() ||
        (sessionCapabilities.sessionOptions && selectedWorkspace.isBlank())) return
    val thread = selected
    request("threads/commands", withWorkspace(JSONObject().put("thread_id", thread), selectedWorkspace), thread)?.let {
        nativeCommands.begin(it, thread, selectedWorkspace)
    }
}

internal fun ModexViewModel.refreshReferencesImpl(force: Boolean = true) {
    if (!sessionCapabilities.references || !connected || selected.isBlank() || selectedWorkspace.isBlank()) return
    if (references.loading && !force) return
    val workspace = selectedWorkspace
    request("references/list", JSONObject().put("workspace", workspace).put("force_reload", force), workspace)?.let { references.begin(it, workspace) }
}

internal fun ModexViewModel.queryWorkspaceFilesImpl(query: String = "") {
    if (!connected || selected.isBlank()) return
    val workspace = selectedWorkspace
    if (workspace.isBlank() || !sessionCapabilities.workspaceFiles) return
    request(
        "workspace/files",
        JSONObject().put("workspace", workspace).put("query", query.trim()).put("limit", 50),
        workspace,
    )?.let { workspaceFiles.begin(it, workspace) }
}

internal fun ModexViewModel.updateCatalogueImpl(
    key: String,
    value: List<ModelOption>,
    status: String,
    cacheScope: RuntimeScope? = null,
    loading: Boolean? = null,
) {
    when (key) {
        "session-models" -> {
            models = value
            modelCatalogStatus = status
            if (loading != null) modelsLoading = loading
        }
        "orch-role-models" -> {
            orchestratorState.orchestratorRoleModels = value
            orchestratorState.orchestratorRoleModelsStatus = status
            if (cacheScope != null) orchestratorState.orchestratorRoleModelsScope = cacheScope
            if (loading != null) orchestratorState.orchestratorRoleModelsLoading = loading
        }
        else -> {
            newChatModels = value
            newChatModelCatalogStatus = status
            if (cacheScope != null) newChatModelsScope = cacheScope
            if (loading != null) newChatModelsLoading = loading
        }
    }
}

internal fun ModexViewModel.invalidateCatalogueRequestsImpl() {
    catalogueRequests.invalidate()
    catalogueCursors.clear()
    pendingCatalogueEntries.clear()
    catalogueBackgroundRefresh.clear()
    modelsLoading = false
    newChatModelsLoading = false
    orchestratorState.orchestratorRoleModelsLoading = false
}

internal fun ModexViewModel.resetCatalogueCacheImpl(clearVisible: Boolean) {
    invalidateCatalogueRequestsImpl()
    modelCatalogueCache.clear()
    if (clearVisible) {
        models = emptyList(); modelCatalogStatus = ""
        newChatModels = emptyList(); newChatModelCatalogStatus = ""; newChatModelsScope = null
        orchestratorState.orchestratorRoleModels = emptyList()
        orchestratorState.orchestratorRoleModelsStatus = ""
        orchestratorState.orchestratorRoleModelsScope = null
    }
}

internal fun ModexViewModel.catalogueImpl(key: String): List<ModelOption> = when (key) {
    "session-models" -> models
    "orch-role-models" -> orchestratorState.orchestratorRoleModels
    else -> newChatModels
}

internal fun ModexViewModel.clearCatalogueLoadingFlagImpl(key: String) {
    when (key) {
        "session-models" -> modelsLoading = false
        "new-models" -> newChatModelsLoading = false
        "orch-role-models" -> orchestratorState.orchestratorRoleModelsLoading = false
    }
}

internal fun ModexViewModel.loadCatalogueImpl(key: String, agent: String, workspace: String) {
    val targetCaps = runtimeCapabilities(backendCapabilities, chatAgents, agent)
    val optionsOnlyRuntime = targetCaps.sessionOptions && !targetCaps.turnModelOverride
    val supportsStartModels = key in setOf("new-models", "orch-role-models") && targetCaps.startOptions
    val skipCatalogue = optionsOnlyRuntime && !supportsStartModels
    val scope = RuntimeScope(agent, workspace)
    val cacheScope = modelCatalogueCacheScope(agent, workspace, targetCaps)
    val changed = catalogueRequests.select(key, scope)
    if (skipCatalogue) {
        catalogueCursors.remove(key)
        pendingCatalogueEntries.remove(key)
        catalogueBackgroundRefresh.remove(key)
        updateCatalogueImpl(key, emptyList(), "", cacheScope = cacheScope, loading = false)
        return
    }
    val nowMs = System.currentTimeMillis()
    val cached = modelCatalogueCache.get(cacheScope)
    if (cached != null) {
        val scopeMismatch = (key == "new-models" && newChatModelsScope != cacheScope) ||
            (key == "orch-role-models" && orchestratorState.orchestratorRoleModelsScope != cacheScope)
        if (changed || catalogueImpl(key) != cached.models || scopeMismatch) {
            updateCatalogueImpl(key, cached.models, cached.status, cacheScope = cacheScope, loading = false)
        }
        if (modelCatalogueCache.isFresh(cacheScope, nowMs)) {
            catalogueCursors.remove(key)
            pendingCatalogueEntries.remove(key)
            catalogueBackgroundRefresh.remove(key)
            return
        }
        if (!changed && catalogueRequests.isPending(key)) return
        catalogueCursors.remove(key)
        pendingCatalogueEntries[key] = emptyList()
        catalogueBackgroundRefresh += key
        request("models/list", modelsListParams(agent, workspace, routed = backendCapabilities.runtimeRouting), key)?.let {
            catalogueRequests.begin(it, key)
        } ?: run {
            pendingCatalogueEntries.remove(key)
            catalogueBackgroundRefresh.remove(key)
        }
        return
    }
    if (!changed && catalogueRequests.isPending(key)) return
    catalogueCursors.remove(key)
    pendingCatalogueEntries[key] = emptyList()
    catalogueBackgroundRefresh.remove(key)
    updateCatalogueImpl(key, emptyList(), "Loading models…", cacheScope = cacheScope, loading = true)
    request("models/list", modelsListParams(agent, workspace, routed = backendCapabilities.runtimeRouting), key)?.let {
        catalogueRequests.begin(it, key)
    } ?: run {
        pendingCatalogueEntries.remove(key)
        clearCatalogueLoadingFlagImpl(key)
    }
}

internal fun ModexViewModel.scopeNewChatImpl(agent: String, workspace: String) {
    if (!connected) return
    val fallback = defaultChatAgent(backendCapabilities)
    val runtime = if (backendCapabilities.agentDiscovery) agent.takeIf(::validRuntimeId) ?: fallback else fallback
    if (backendCapabilities.agentDiscovery && !agentsDiscovered && !agentsLoading) {
        val key = "new-agents"
        catalogueRequests.select(key, RuntimeScope(fallback, ""))
        agentsLoading = true
        request("agents/list", agentsListParams(""), key)?.let { catalogueRequests.begin(it, key) }
            ?: run { agentsLoading = false }
    }
    loadCatalogueImpl("new-models", runtime, workspace)
}

internal fun ModexViewModel.loadSessionCatalogueImpl(agent: String, workspace: String) {
    loadCatalogueImpl("session-models", agent, workspace)
}

internal fun ModexViewModel.refreshAgentsCatalogueImpl() {
    if (!connected || !backendCapabilities.agentDiscovery) return
    val fallback = defaultChatAgent(backendCapabilities)
    val key = "new-agents"
    catalogueRequests.select(key, RuntimeScope(fallback, ""))
    agentsLoading = true
    request("agents/list", agentsListParams(""), key)?.let { catalogueRequests.begin(it, key) }
        ?: run { agentsLoading = false }
}

internal fun ModexViewModel.sendImpl(
    text: String,
    model: String,
    effort: String = "",
    references: List<PromptReference> = emptyList(),
    explicitAttachments: List<Attachment>? = null,
    returnTrueOnSent: Boolean = false,
): Boolean {
    val agent = sessionAgent
    val capabilities = sessionCapabilities
    val usesSessionOptions = capabilities.sessionOptions
    val picked = computerState.uiState.pickedElements
    val baseSelectedReferences = if (capabilities.references) {
        referencesInText(text, references)
    } else {
        references.filter { it.kind == "browser_tab" }
    }
    val selectedReferences = if (picked.isEmpty()) {
        baseSelectedReferences
    } else {
        val existingTabIds = baseSelectedReferences.filter { it.kind == "browser_tab" }.map { it.path.removePrefix("tab://") }.toSet()
        val liveTabRefs = browserTabsToPromptReferences(computerState.uiState.browser.tabs)
        val extra = picked.mapNotNull { el ->
            if (el.tabId.isBlank() || el.tabId in existingTabIds) null
            else liveTabRefs.firstOrNull { it.path.removePrefix("tab://") == el.tabId }
        }.distinctBy { it.path }
        (baseSelectedReferences + extra).take(8)
    }
    if (selectedReferences.size > 8) return false
    val outgoingText = appendPickedElementsBlock(text, picked)
    val files = explicitAttachments ?: attachments.drafts[selected].orEmpty()
    val choice = resolveModelChoice(ModelChoice(model.ifBlank { sessionModel }, effort.ifBlank { if (model.isBlank() || model == sessionModel) sessionEffort else "" }), null, runtimeDefaultModelImpl(agent), models)
    val target = activeTurnId
    if (!connected || steerSending || (busy && (activeTurnId.isBlank() || stopping || !capabilities.steer)) || modeChanging || permissionsWorking || planResponding || attachments.working || historyLoading || switching() || selected.isEmpty() || ownedThread != selected || (text.isBlank() && files.isEmpty() && selectedReferences.none { it.kind == "browser_tab" } && picked.isEmpty()) || !validModelId(model) || !validEffort(effort)) return false
    if (files.isNotEmpty() && !capabilities.attachments) return false
    if (busy && files.isNotEmpty() && !capabilities.steerAttachments) return false
    if (usesSessionOptions &&
        (agyOptionsUncertain || agyModeRestoreRequired || (capabilities.sessionModes && agyOptionsLoading) ||
            antigravityAttachmentError(files, capabilities.attachments).isNotEmpty())) return false
    if (capabilities.providerModelDisambiguation && ambiguousOpenCodeModel(choice.model, models)) {
        error = CHOOSE_OPENCODE_PROVIDER
        return false
    }
    val params = if (!capabilities.turnModelOverride && busy) {
        turnSteerParams(selected, target, outgoingText, selectedWorkspace, if (capabilities.steerAttachments) files else emptyList(), selectedReferences)
    } else withWorkspace(capabilities.supportedTurnStartParams(selected, outgoingText, choice.model, choice.effort, files, selectedReferences), selectedWorkspace)
    val submittedDraft = if (explicitAttachments == null) {
        promptDrafts[selected]?.takeIf { it.text.isNotEmpty() || it.references.isNotEmpty() }
            ?: PromptDraft(text, selectedReferences).takeIf { it.text.isNotEmpty() || it.references.isNotEmpty() }
    } else null
    if (target.isNotEmpty()) {
        val steerParams = if (!capabilities.turnModelOverride) params else params.put("turn_id", target)
        val id = request("turn/steer", steerParams, selected) ?: return false
        if (picked.isNotEmpty()) {
            computerState.clearPickedElements()
        }
        attachments.clearError()
        promptDrafts.clearError()
        if (jumpedHistory != null) returnToLatestHistoryImpl()
        if (explicitAttachments == null) {
            steeringDrafts[id] = SteeringDraft(selected, submittedDraft, target)
            sentAttachmentPaths[id] = selected to files.map { it.path }.toSet()
            return false // Clear the draft only after the host confirms receipt.
        }
        steeringDrafts[id] = SteeringDraft(selected, null, target)
        return returnTrueOnSent
    }
    val id = request("turn/start", params, selected) ?: return false
    if (backendCapabilities.runtimeRouting && selected in threads) {
        sharedThreadPages.touch(selected, System.currentTimeMillis())
        threads = sharedThreadPages.ids
    }
    attachments.clearError()
    promptDrafts.clearError()
    if (jumpedHistory != null) returnToLatestHistoryImpl()
    val optimisticTabs = selectedReferences.filter { it.kind == "browser_tab" }.map {
        TaggedBrowserTab(
            tabId = it.path.removePrefix("tab://"),
            source = if (it.path.contains("ext:")) "extension" else "internal",
            brand = it.pluginId.ifBlank { if (it.path.contains("ext:")) "chrome" else "internal" },
            title = it.title,
            url = it.description,
            marker = it.marker,
        )
    }
    sessions.sent(ChatEntry(role = "You", text = outgoingText, attachments = files, browserTabs = optimisticTabs))
    if (picked.isNotEmpty()) {
        computerState.clearPickedElements()
    }
    if (explicitAttachments == null) {
        sentAttachmentPaths[id] = selected to files.map { it.path }.toSet()
        if (submittedDraft != null) {
            turnStartDrafts[id] = SteeringDraft(selected, submittedDraft)
        }
    }
    return true
}

internal fun ModexViewModel.stopImpl() {
    if (!connected || historyLoading || switching()) return
    val target = sessions.requestStop() ?: return
    refreshLiveConnectionNotification()
    request("turn/interrupt", withWorkspace(target, selectedWorkspace), target.toString())
}

internal fun ModexViewModel.hasInFlightSessionStatusImpl(): Boolean = sessionRequests.any { (request, value) ->
    pending[request]?.first == "threads/status" && value.thread == selected && value.generation == selectionGeneration
}

internal fun ModexViewModel.hasVisibleSessionStatusLoadingImpl(): Boolean = sessionRequests.any { (request, value) ->
    pending[request]?.first == "threads/status" && value.thread == selected && value.generation == selectionGeneration && !value.silent
}

internal fun ModexViewModel.refreshSessionStatusImpl(force: Boolean = false, silent: Boolean = false) {
    if (!sessionCapabilities.sessionStatus || !connected || selected.isBlank() || ownedThread != selected || hasInFlightSessionStatusImpl() || modeChanging) return
    val effectiveSilent = silent && sessionStatus != null
    if (!effectiveSilent) {
        sessionStatusLoading = true
        sessionStatusError = ""
    }
    val params = withWorkspace(JSONObject().put("thread_id", selected), selectedWorkspace)
    if (force) params.put("force_reload", true)
    request("threads/status", params, selected)?.let {
        sessionRequests[it] = SessionRequest(selected, selectionGeneration, settingsRevision, quotaRevision, contextRevision, silent = effectiveSilent)
    } ?: run { sessionStatusLoading = hasVisibleSessionStatusLoadingImpl() }
}

internal fun ModexViewModel.refreshGoalImpl() {
    if (!sessionCapabilities.goals || !connected || selected.isBlank() ||
        ownedThread != selected || goalLoading || goalWorking || switching()) return
    goalLoading = true; goalError = ""
    request("threads/goal/get", goalThreadParams(selected, selectedWorkspace), selected)?.let {
        goalRequests[it] = GoalRequest(selected, selectionGeneration, goalRevision, mutation = false)
    } ?: run { goalLoading = false }
}

internal fun ModexViewModel.setGoalImpl(objective: String = "", budget: String = "", status: String = "") {
    if (!sessionCapabilities.goals || !connected || selected.isBlank() ||
        ownedThread != selected || goalLoading || goalWorking || goalUncertain || historyLoading || switching()) return
    val params = runCatching { goalSetParams(selected, selectedWorkspace, objective, budget, status) }.getOrNull() ?: return
    goalWorking = true; goalError = ""
    request("threads/goal/set", params, selected)?.let {
        goalRequests[it] = GoalRequest(selected, selectionGeneration, goalRevision, mutation = true)
    } ?: run { goalWorking = false }
}

internal fun ModexViewModel.clearGoalImpl() {
    if (!sessionCapabilities.goals || !connected || selected.isBlank() ||
        ownedThread != selected || goal == null || goalLoading || goalWorking || goalUncertain || historyLoading || switching()) return
    goalWorking = true; goalError = ""
    request("threads/goal/clear", goalThreadParams(selected, selectedWorkspace), selected)?.let {
        goalRequests[it] = GoalRequest(selected, selectionGeneration, goalRevision, mutation = true)
    } ?: run { goalWorking = false }
}

internal fun ModexViewModel.applyGoalResponseImpl(method: String, request: GoalRequest?, frame: JSONObject) {
    if (request == null || !connected || request.thread != selected || request.generation != selectionGeneration || ownedThread != selected) {
        goalLoading = goalRequests.values.any { !it.mutation && it.thread == selected && it.generation == selectionGeneration }
        goalWorking = goalRequests.values.any { it.mutation && it.thread == selected && it.generation == selectionGeneration }
        return
    }
    if (request.mutation) goalWorking = false else goalLoading = false
    if (frame.has("error")) {
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (isHostDrainingError(errMsg)) {
            goalError = explainHostRejection(method, errMsg)
            return
        }
        goalError = if (request.mutation) "Goal change was not confirmed. Refresh before trying another change."
        else "Goal status is unavailable. Check the connection and update modex-host if needed."
        goalUncertain = true
        return
    }
    val result = frame.optJSONObject("result")
    if (result == null) {
        goalError = if (request.mutation) "Goal change was not confirmed. Refresh before trying another change."
        else "Goal status is unavailable. Refresh to try again."
        goalUncertain = true
        return
    }
    try {
        when (method) {
            "threads/goal/get", "threads/goal/set" -> {
                val reported = readGoalResult(result, request.thread)
                if (method == "threads/goal/set" && reported == null) throw IllegalArgumentException("Missing goal")
                if (request.revision == goalRevision) {
                    goal = reported
                    goalRevision++
                }
            }
            "threads/goal/clear" -> {
                require(result.opt("cleared") is Boolean)
                if (request.revision == goalRevision) { goal = null; goalRevision++ }
            }
        }
        goalUncertain = false
        goalError = ""
    } catch (_: Exception) {
        goalError = if (request.mutation) "Goal change was not confirmed. Refresh before trying another change."
        else "Goal status is unavailable. Refresh to try again."
        goalUncertain = true
    }
}

internal fun ModexViewModel.bindOrchestratorScopeImpl(runId: String) {
    val cleanId = runId.trim()
    if (cleanId.isBlank()) return
    val cpChanged = checkpointState.orchestratorRunId != cleanId
    if (cpChanged) {
        checkpointState.orchestratorRunId = cleanId
        checkpointState.resetTransientState()
    }
    if (connected && backendCapabilities.checkpoints &&
        (cpChanged || (checkpointState.checkpoints.isEmpty() && checkpointState.checkpointsUnsupportedReason.isEmpty() && checkpointState.checkpointsError.isEmpty() && !checkpointState.checkpointsLoading))
    ) {
        checkpointState.refreshCheckpoints()
    }
    if (previewState.orchestratorRunId != cleanId) {
        val hadPreviousScope = previewState.orchestratorRunId.isNotBlank() || selected.isNotBlank()
        previewState.orchestratorRunId = cleanId
        previewState.resetTransientState(closeTunnel = hadPreviousScope && (previewState.activeTunnel != null || previewState.tunnelConnecting))
        if (connected && backendCapabilities.previewTunnel) {
            previewState.refreshTargets(silent = true)
        }
    } else if (connected && backendCapabilities.previewTunnel && previewState.targets.isEmpty() && !previewState.targetsLoading) {
        previewState.refreshTargets(silent = true)
    }
    val gitChanged = gitState.orchestratorRunId != cleanId
    if (gitChanged) {
        val hadGitStatus = gitState.status != null
        gitState.orchestratorRunId = cleanId
        gitState.resetTransientState()
        if (connected && backendCapabilities.workspaceGit && hadGitStatus) {
            gitState.refreshStatus(silent = true)
        }
    }
}

internal fun ModexViewModel.clearOrchestratorScopesImpl() {
    if (checkpointState.orchestratorRunId.isNotBlank()) {
        checkpointState.orchestratorRunId = ""
        checkpointState.resetTransientState()
    }
    if (gitState.orchestratorRunId.isNotBlank()) {
        val hadGitStatus = gitState.status != null
        gitState.orchestratorRunId = ""
        gitState.resetTransientState()
        if (connected && selected.isNotBlank() && sessionCapabilities.workspaceGit && hadGitStatus) {
            gitState.refreshStatus(silent = true)
        }
    }
    if (previewState.orchestratorRunId.isNotBlank()) {
        previewState.orchestratorRunId = ""
        previewState.resetTransientState(closeTunnel = previewState.activeTunnel != null || previewState.tunnelConnecting)
        if (connected && selected.isNotBlank() && sessionCapabilities.previewTunnel) {
            previewState.refreshTargets(silent = true)
        }
    }
}

internal fun ModexViewModel.handleOrchestratorRunUpdatedEventImpl(updated: OrchestratorRun, prevRun: OrchestratorRun?) {
    val prevStatus = prevRun?.status
    val prevStepById = prevRun?.steps?.associateBy { it.id }.orEmpty()
    val mutatingStepJustCompleted = updated.steps.any { st ->
        (st.role == OrchestratorRoleId.IMPLEMENTER.wireKey || st.role == OrchestratorRoleId.DEPLOYER.wireKey) &&
            st.status == OrchestratorStepStatus.COMPLETED &&
            prevStepById[st.id]?.status != OrchestratorStepStatus.COMPLETED
    }
    val reachedDeliveryStage = prevStatus != updated.status &&
        (updated.status == OrchestratorRunStatus.COMPLETED || updated.status == OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL)
    if (prevStatus?.isAwaitingApproval == true &&
        (updated.status == OrchestratorRunStatus.RUNNING || updated.status == OrchestratorRunStatus.CANCELLED)
    ) {
        getApplication<ModexApplication>().notifier.cancelThreadNotifications(
            notificationRouter.hostKey(),
            orchestratorRunNavThreadId(updated.id),
        )
    }
    if (prevStatus != updated.status && updated.status in setOf(
            OrchestratorRunStatus.AWAITING_PLAN_APPROVAL,
            OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL,
            OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL,
            OrchestratorRunStatus.COMPLETED,
            OrchestratorRunStatus.FAILED,
        )
    ) {
        val stepAgent = updated.steps.lastOrNull()?.agent.orEmpty()
        val alertSeq = updated.pendingGate?.promptedAt?.takeIf { it > 0L }
            ?: updated.updatedAt.takeIf { it > 0L }
            ?: if (updated.status == OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL) updated.budgetAlertCount.toLong() + 1L else updated.steps.size.toLong()
        val notifier = getApplication<ModexApplication>().notifier
        if (attachSynced) {
            notifier.onLocalOrchestratorRunEvent(
                profileId = storageName,
                hostKey = notificationRouter.hostKey(),
                hostName = notificationRouter.hostDisplayName(),
                runId = updated.id,
                title = updated.title.ifBlank { updated.goal },
                status = updated.status.wire,
                agent = stepAgent,
                viewingRun = orchestratorState.orchestratorPaneVisible && orchestratorState.activeOrchestratorRunId == updated.id,
                alertSeq = alertSeq,
            )
        } else {
            notifier.recordOrchestratorRunEventSeen(
                hostKey = notificationRouter.hostKey(),
                runId = updated.id,
                status = updated.status.wire,
                alertSeq = alertSeq,
            )
        }
    }
    if (mutatingStepJustCompleted || reachedDeliveryStage) {
        if (previewState.activeTunnel != null && previewState.orchestratorRunId == updated.id) {
            previewState.codeUpdated = true
        }
        if (gitState.orchestratorRunId == updated.id) {
            gitState.onWorkspaceMutatedExternally()
        }
        if (backendCapabilities.previewTunnel &&
            orchestratorState.orchestratorPaneVisible &&
            orchestratorState.activeOrchestratorRunId == updated.id &&
            getApplication<ModexApplication>().appPrefs.autoSuggestPreview
        ) {
            if (previewState.orchestratorRunId != updated.id) {
                bindOrchestratorScopeImpl(updated.id)
            }
            previewState.schedulePostTurnProbe()
        }
    }
    if (checkpointState.orchestratorRunId == updated.id && prevRun != null && prevRun.worktreePath != updated.worktreePath) {
        checkpointState.refreshCheckpoints()
    }
    if (gitState.orchestratorRunId == updated.id && gitState.status != null && prevRun != null && prevRun.worktreePath != updated.worktreePath) {
        gitState.onWorkspaceMutatedExternally()
    }
}

internal fun ModexViewModel.ownsAntigravityOptionsImpl(thread: String): Boolean =
    sessionCapabilities.sessionOptions && connected && thread.isNotBlank() && thread == selected &&
        ownedThread == thread && !switching()

internal fun ModexViewModel.requestAntigravityOptionsImpl(id: String = "", value: String = "") {
    if (!ownsAntigravityOptionsImpl(selected) || agyOptionsLoading) return
    val setting = id.isNotEmpty()
    if (setting && (!canChangeAntigravityOption(
            id = id,
            busy = busy,
            historyLoading = historyLoading,
            uncertain = agyOptionsUncertain,
            hasPendingDecision = decisions.any { it.optString("thread_id") == selected },
            modeRestoreRequired = agyModeRestoreRequired,
        ) ||
            (id == "mode" && !sessionCapabilities.sessionModes) ||
            agyOptions.none { it.id == id && value in it.values && (it.current != value || id == "mode" && agyModeRestoreRequired) })) return
    val params = withWorkspace(JSONObject().put("thread_id", selected), selectedWorkspace)
    if (setting) params.put("id", id).put("value", value)
    val method = if (setting) "threads/options/set" else "threads/options"
    request(method, params, selected)?.let {
        agyOptionRequest = AgyOptionRequest(it, agyOptionsRevision, id, value)
        agyOptionsError = ""
        agyOptionsUncertain = agyOptionsUncertain || setting
    }
}

internal fun ModexViewModel.applyAntigravityOptionsImpl(
    id: Long,
    target: String,
    result: JSONObject?,
    sendFailure: Boolean = false,
) {
    val request = agyOptionRequest ?: return
    if (id != request.id || !ownsAntigravityOptionsImpl(target)) return
    agyOptionRequest = null
    if (!shouldMarkSessionSettingUncertain(sendFailure)) {
        if (request.option.isNotEmpty()) agyOptionsUncertain = false
        agyOptionsError = "Delivery uncertain. Reconnect and observe before retrying."
        return
    }
    val newerEvent = request.revision != agyOptionsRevision
    val snapshot = result?.takeIf { it.opt("thread_id") == target }?.let(::readAntigravityOptionsSnapshot)
    if (snapshot == null || request.option.isNotEmpty() &&
        (snapshot.options.none { it.id == request.option && it.current == request.value } ||
            request.option == "mode" && snapshot.modeRestoreRequired)) {
        if (agyOptionsUncertain || !newerEvent) {
            agyOptionsError = if (agyOptionsUncertain) "Settings change unconfirmed. Refresh before sending."
            else "Session settings unavailable. Refresh to try again."
            if (sessionCapabilities.sessionModes) agyOptionsUncertain = true
        }
        return
    }
    if (!newerEvent) applyAntigravityOptionsSnapshotImpl(snapshot)
    agyOptionsUncertain = false
    agyOptionsError = ""
    if (request.option == "model" && sessionCapabilities.sessionStatus) {
        refreshSessionStatusImpl(force = false, silent = true)
    }
}

internal fun ModexViewModel.applyAntigravityOptionsSnapshotImpl(snapshot: AntigravityOptionsSnapshot) {
    // Native updates can precede the host saving a mode change.
    agyOptions = if (agyModeChanging && snapshot.modeRestoreRequired) {
        snapshot.options.filterNot { it.id == "mode" } + agyOptions.filter { it.id == "mode" }
    } else snapshot.options
    agyModeRestoreRequired = snapshot.modeRestoreRequired
    agyOptionsRevision++
    val activeModel = agyOptions.firstOrNull { it.id == "model" }?.current.orEmpty().trim()
    val activeThinking = agyOptions.firstOrNull { it.id == "thought_level" }?.current.orEmpty().trim()
    if (selected.isNotBlank() && activeModel.isNotBlank()) {
        syncReportedRuntimeModelImpl(selected, ANTIGRAVITY_AGENT, activeModel, activeThinking)
    }
}

internal fun ModexViewModel.sessionPermissionsImpl(profile: String = "") {
    if (!sessionCapabilities.permissionProfiles || !connected || selected.isBlank() || ownedThread != selected || permissionsWorking || historyLoading || switching()) return
    if (profile.isNotEmpty() && (busy || modeChanging || planResponding ||
            decisions.any { it.optString("thread_id") == selected } ||
            permissionProfiles.none { it.id == profile && it.allowed })) return
    val params = withWorkspace(JSONObject().put("thread_id", selected), selectedWorkspace)
    if (profile.isNotEmpty()) params.put("profile", profile)
    permissionsMessage = ""
    permissionsWorking = true
    request("threads/permissions", params, profile)?.let { sessionRequests[it] = SessionRequest(selected, selectionGeneration, settingsRevision) }
        ?: run { permissionsWorking = false }
}

internal fun ModexViewModel.changeSessionModeImpl(mode: String) {
    val available = sessionStatus?.availableModes.orEmpty()
    val usesNamedModes = sessionCapabilities.sessionModes || available.isNotEmpty()
    val allowedMode = if (usesNamedModes) {
        validPrimaryAgentMode(mode) && (available.isEmpty() || available.any { it.id == mode.trim() })
    } else {
        mode in listOf("default", "plan")
    }
    if (!sessionCapabilities.planMode || !connected || selected.isBlank() || ownedThread != selected || busy || modeChanging || modeUncertain || sessionStatusLoading || historyLoading || switching() ||
        decisions.any { it.optString("thread_id") == selected } || !allowedMode) return
    val params = runCatching {
        threadModeParams(selected, selectedWorkspace, mode, sessionModel, sessionEffort, agent = sessionAgent, namedModes = usesNamedModes)
    }.getOrNull() ?: return
    modeChanging = true; sessionStatusError = ""
    request("threads/mode", params, selected)?.let {
        sessionRequests[it] = SessionRequest(selected, selectionGeneration, settingsRevision, modelRevision = modelRevision)
    } ?: run { modeChanging = false }
}

internal fun ModexViewModel.respondPlanImpl(plan: ChatEntry, action: String) {
    if (!connected || busy || historyLoading || switching() || ownedThread != selected || planResponding ||
        action !in listOf("implement", "fresh", "stay")) return
    val usesOptionsPlan = sessionCapabilities.replyAsPlan
    val allowed = if (usesOptionsPlan) {
        val inPlanMode = agyOptions.firstOrNull { it.id == "mode" }?.current == "plan"
        sessionCapabilities.sessionModes && pendingAntigravityPlan(messages, busy, handledPlans, inPlanMode) == plan
    } else {
        sessionCapabilities.planMode && !sessionCapabilities.sessionModes && pendingPlan(messages, busy, handledPlans) == plan
    }
    if (!allowed) return
    val params = JSONObject().put("thread_id", selected).put("turn_id", plan.turnId).put("item_id", plan.id).put("action", action)
    if (sessionCapabilities.turnModelOverride && sessionModel.isNotBlank()) params.put("model", sessionModel)
    if (sessionCapabilities.turnModelOverride && sessionEffort.isNotBlank()) params.put("effort", sessionEffort)
    planSending = true
    if (request("plans/respond", withWorkspace(params, selectedWorkspace), planKey(plan)) == null) planSending = false
}

internal fun ModexViewModel.answerImpl(decision: JSONObject, result: JSONObject) {
    if (!connected) return
    val id = decision.optString("decision_id").takeUnless { decision.isNull("decision_id") || it.isBlank() } ?: return
    if (id.startsWith("queued:")) {
        if (sessionAgent != CODEX_AGENT || backendCapabilities.backend != "codex" ||
            selected.isBlank() || ownedThread != selected || historyLoading || switching() ||
            id in answeringDecisionIds || stopping || steerSending || busy && activeTurnId.isBlank()
        ) return
        val current = queuedQuestionCards(messages).firstOrNull { it.optString("decision_id") == id } ?: return
        val text = queuedQuestionReply(current, result) ?: return
        val params = JSONObject().put("thread_id", selected).put("text", text)
        val method = if (activeTurnId.isBlank()) "turn/start" else "turn/steer"
        if (method == "turn/steer") params.put("turn_id", activeTurnId)
        request(method, withWorkspace(params, selectedWorkspace), selected)?.let { requestId ->
            queuedAnswerRequests[requestId] = id
            answeringDecisionIds += id
        }
        return
    }
    if (pending.values.any { it.first == "decision/respond" && it.second == id }) return
    answeringDecisionIds += id
    request("decision/respond", JSONObject().put("decision_id", id).put("result", result), id)
}

internal fun ModexViewModel.clearAcknowledgedDraftImpl(steering: SteeringDraft?) {
    val (thread, submitted) = steering ?: return
    if (submitted != null && (promptDrafts[thread] == submitted || promptDrafts[thread] == null)) {
        promptDrafts.clearExternally(thread)
        promptDrafts.flushAsync()
    }
}

internal fun ModexViewModel.restoreRejectedDraftImpl(rejected: SteeringDraft?) {
    val (thread, draft) = rejected ?: return
    if (draft == null || (draft.text.isEmpty() && draft.references.isEmpty())) return
    val current = promptDrafts[thread]
    if (current == null || (current.text.isEmpty() && current.references.isEmpty())) {
        promptDrafts.restoreExternally(thread, draft)
        promptDrafts.flushAsync()
    }
}
