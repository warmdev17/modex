package dev.modex

import android.app.Application
import kotlinx.coroutines.CancellationException
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject

internal fun shouldMarkSessionSettingUncertain(sendFailure: Boolean): Boolean = !sendFailure

internal fun ModexViewModel.applyIncomingFrame(frame: JSONObject) {
    try {
        when (val decoded = decodeIncomingFrame(frame)) {
            is IncomingFrame.Response -> applyResponseFrame(frame, decoded)
            is IncomingFrame.Event -> applyEventFrame(decoded)
            null -> return
        }
    } catch (err: Exception) {
        if (err is CancellationException) throw err
        if (err !is JSONException && err !is IllegalArgumentException && err !is ClassCastException) throw err
        // Isolate malformed application frames from a semi-trusted host so one bad payload
        // cannot tear down the SSH transport or stall journal cursor progression.
    }
}

internal fun ModexViewModel.applyResponseFrame(
    frame: JSONObject,
    response: IncomingFrame.Response,
    sendFailure: Boolean = false,
) {
    val id = response.id
    queuedAnswerRequests.remove(id)?.let { answeringDecisionIds -= it }
    val sentAttachments = sentAttachmentPaths.remove(id)
    val steeringDraft = steeringDrafts.remove(id)
    val turnStartDraft = turnStartDrafts.remove(id)
    val notifCb = notificationRouter.callbacks.take(id)
    val operation = pending.remove(id) ?: run {
        notifCb?.invoke(false, "Stale")
        return
    }
    if (response.hasError && isHostDrainingError(response.errorMessage)) {
        hostOps.onHostDrainingObserved()
    }
    val operationAgent = threadAgents[operation.second] ?: if (operation.second == selected) sessionAgent else threadAgent(JSONObject().put("id", operation.second))
    if (operation.first == "threads/options" || operation.first == "threads/options/set") {
        applyAntigravityOptionsImpl(id, operation.second, response.result.takeUnless { response.hasError }, sendFailure)
        return
    }
    if (operation.first in setOf("threads/goal/get", "threads/goal/set", "threads/goal/clear")) {
        applyGoalResponseImpl(operation.first, goalRequests.remove(id), frame)
        return
    }
    if (operation.first in setOf("checkpoints/list", "checkpoints/preview", "checkpoints/restore")) {
        checkpointState.applyResponse(operation.first, checkpointState.takeRequest(id), frame)
        return
    }
    if (operation.first in GIT_RPC_METHODS) {
        gitState.applyResponse(operation.first, gitState.takeRequest(id), frame)
        return
    }
    if (operation.first in SNIPPET_RPC_METHODS) {
        applyHostSnippetResponse(id, operation.first, frame)
        return
    }
    if (operation.first in setOf("storage/status", "storage/cleanup")) {
        hostOps.applyHostStorageResponse(id, operation.first, frame)
        return
    }
    if (operation.first in setOf("host/update/check", "host/update/apply")) {
        hostOps.applyHostUpdateResponse(id, operation.first, frame)
        return
    }
    if (operation.first == "host/doctor") {
        hostOps.applyHostDoctorResponse(id, frame)
        return
    }
    if (operation.first in setOf("extensions/list", "extensions/mcp/toggle", "extensions/skill/toggle")) {
        hostOps.applyHostExtensionsResponse(id, operation.first, frame)
        return
    }
    if (operation.first in setOf("preview/list", "preview/register", "preview/unregister")) {
        previewState.applyResponse(operation.first, previewState.takeRequest(id), frame)
        return
    }
    if (operation.first in COMPUTER_RPC_METHODS) {
        computerState.applyResponse(id, operation.first, frame)
        return
    }
    if (operation.first in setOf("accounts/list", "accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start", "accounts/login/cancel", "orchestrator/config/get", "orchestrator/config/set", "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup", "orchestrator/run/delete")) {
        orchestratorState.applyResponse(operation.first, orchestratorState.takeRequest(id), frame)
        return
    }
    val catalogueRequest = if (operation.first in listOf("agents/list", "models/list")) catalogueRequests.take(id) else null
    if (operation.first in listOf("agents/list", "models/list") && catalogueRequest == null) return
    if (operation.first == "threads/read" && operation.second == "agent-history") {
        agentConversation.result(id, response.result)
        return
    }
    if (operation.first == "threads/turn_activity") {
        val req = turnActivityRequests.remove(id) ?: return
        val cacheKey = "${req.first}\u0000${req.second}"
        loadingTurnActivityKeys = loadingTurnActivityKeys - cacheKey
        if (!connected || req.first != selected || ownedThread != selected) return
        if (response.hasError || response.result == null) {
            turnActivityErrors = turnActivityErrors + (cacheKey to response.errorMessage.ifBlank { trNow("Failed to load turn activity", "Không tải được hoạt động lượt chạy") })
            return
        }
        val entries = readChat(response.result.optJSONArray("messages") ?: JSONArray())
        val updated = LinkedHashMap<String, List<ChatEntry>>(loadedTurnActivities)
        updated.remove(cacheKey)
        updated[cacheKey] = entries
        while (updated.size > 40) {
            val oldest = updated.keys.firstOrNull() ?: break
            updated.remove(oldest)
        }
        loadedTurnActivities = updated
        turnActivityErrors = turnActivityErrors - cacheKey
        return
    }
    if (operation.first == "threads/list" && !backendCapabilities.runtimeRouting && (listRequests.remove(id) != listGeneration || !connected)) return
    val projListGen = if (operation.first == "projects/list") projectListRequests.remove(id) else null
    if (operation.first == "projects/list" && (projListGen != projectsListGeneration || !connected)) return
    val lifecycle = lifecycleRequests.remove(id)
    if (operation.first in listOf("threads/archive", "threads/unarchive", "threads/delete", "threads/fork", "threads/rename")) {
        if (lifecycle == null) return
        actionThreads -= lifecycle.target
        if (!connected) return
    }
    val observation = observationRequests.remove(id)
    if (observation != null) {
        val (target, version) = observation
        if (!connected) return
        val result = response.result
        val obsThread = result?.optJSONObject("thread")
        if (result != null && obsThread?.optString("id") == target && result.has("history_revision") && version == sessions.activityVersion(target)) {
            val entries = readChat(result.optJSONArray("messages") ?: JSONArray())
            entries.forEach { entry -> entry.agentActivity?.targets?.forEach { rememberSubagentIdImpl(it.id) } }
            val obsCwd = obsThread.optString("cwd").trim()
            if (obsCwd.isNotBlank() && target !in knownSubagentIds && target !in threadWorkspaces) {
                threadWorkspaces = threadWorkspaces + (target to obsCwd)
            }
            val activeElapsedMs = result.takeUnless { it.isNull("active_turn_elapsed_ms") }?.optLong("active_turn_elapsed_ms")?.takeIf { it >= 0 }
            val executionPhaseRaw = result.optString("execution_phase")
            val historyRevision = result.optCleanString("history_revision", trim = false)
            val incomingAnchor = readPromptAnchor(result.optJSONObject("prompt_anchor"))
            val page = historyCache.latest(target, entries, result.optCleanString("next_cursor", trim = false), historyRevision, incomingAnchor)
            sessions.reconcileActivity(target, result.optBoolean("active_turn"), result.optString("active_turn_id"), version, activeElapsedMs, page.entries, executionPhaseRaw)
            if (target == selected && !historyLoading && !olderHistoryLoading) {
                visibleHistory = page; hasOlderHistory = page.cursor.isNotBlank(); latestPromptAnchor = page.promptAnchor
                if (isHistoryReadErrorBanner(error)) error = ""
                sessions.loadHistory(target, page.entries, result.optBoolean("active_turn"), version, result.optString("active_turn_id"), activeElapsedMs, executionPhaseRaw)
                if (ownedThread == selected && shouldAutoBackfillHistory(page.entries, page.cursor, MAX_HISTORY_BACKFILL_PAGES - 1)) {
                    loadHistoryImpl(older = true, backfillRemaining = MAX_HISTORY_BACKFILL_PAGES - 1)
                }
            }
            refreshLiveConnectionNotification()
        }
        if (observationAgain.remove(target)) observeImpl(target)
        return
    }
    if (operation.first == "projects/create") projectCreating = false
    if (operation.first == "projects/delete") {
        actionProjects -= operation.second
        if (!connected) return
    }
    if (operation.first == "threads/commands") {
        val result = response.result
        if (result == null || operation.second != selected) nativeCommands.fail(id, selected, selectedWorkspace)
        else nativeCommands.accept(id, selected, selectedWorkspace, result)
        return
    }
    if (operation.first == "references/list") {
        val result = response.result
        if (result == null) references.fail(id, operation.second, selectedWorkspace)
        else references.accept(id, operation.second, selectedWorkspace, result)
        return
    }
    if (operation.first == "workspace/files") {
        val result = response.result
        if (result == null || response.hasError) workspaceFiles.fail(id, operation.second)
        else workspaceFiles.accept(id, operation.second, result)
        return
    }
    val historyRequest = historyRequests.remove(id)
    val sessionRequest = sessionRequests.remove(id)
    if (operation.first == "threads/permissions") {
        if (sessionRequest == null || !connected || sessionRequest.thread != selected ||
            sessionRequest.generation != selectionGeneration || ownedThread != selected) return
        permissionsWorking = false
        if (!shouldMarkSessionSettingUncertain(sendFailure)) {
            notifCb?.invoke(false, "Delivery uncertain")
            if (notifCb == null) error = "Delivery uncertain. Reconnect and observe before retrying."
            return
        }
        val result = response.result
        if (result == null) {
            permissionProfiles = emptyList()
            permissionsMessage = if (operation.second.isEmpty()) "Permissions unavailable. Check host support and reload."
            else "Change not confirmed. Reload permissions to check the active profile."
        } else if (operation.second.isEmpty()) {
            val entries = result.optJSONArray("profiles") ?: JSONArray()
            permissionProfiles = (0 until entries.length()).mapNotNull { index ->
                val item = entries.optJSONObject(index) ?: return@mapNotNull null
                val profile = item.optString("id")
                if (profile.isBlank()) null else SessionPermissionProfile(profile, item.optString("description"), item.optBoolean("allowed"))
            }
            if (permissionProfiles.isEmpty()) permissionsMessage = "No profiles reported by ${sessionCapabilities.backendLabel}."
        }
        refreshSessionStatusImpl()
        return
    }
    if (operation.first in listOf("threads/mode", "threads/status") &&
        (sessionRequest == null || !connected || sessionRequest.thread != selected || sessionRequest.generation != selectionGeneration || ownedThread != selected)) {
        if (operation.first == "threads/mode" && pendingAutoSend?.requestId == id) pendingAutoSend = null
        modeChanging = sessionRequests.any { (request, value) -> pending[request]?.first == "threads/mode" && value.thread == selected && value.generation == selectionGeneration }
        sessionStatusLoading = hasVisibleSessionStatusLoadingImpl()
        return
    }
    if (operation.first in listOf("threads/start", "threads/resume", "threads/takeover") && (!selectionRequests.remove(id) || !connected)) {
        if (operation.first == "threads/start" && pendingAutoSend?.requestId == id) pendingAutoSend = null
        syncHistoryLoadingFlagsImpl()
        return
    }
    if (operation.first == "threads/read" && (historyRequest == null || !connected || historyRequest.thread != selected || ownedThread != selected)) {
        syncHistoryLoadingFlagsImpl()
        return
    }
    if (operation.first == "plans/respond") planSending = pending.values.any { it.first == "plans/respond" && it.second !in handledPlans }
    if (response.hasError) {
        applyResponseError(
            id = id,
            response = response,
            operation = operation,
            operationAgent = operationAgent,
            catalogueRequest = catalogueRequest,
            historyRequest = historyRequest,
            sessionRequest = sessionRequest,
            notifCb = notifCb,
            sendFailure = sendFailure,
            turnStartDraft = turnStartDraft,
        )
        if (operation.first in setOf(
                "turn/interrupt",
                "turn/start",
                "threads/read",
                "threads/resume",
                "threads/start",
                "threads/takeover",
            )
        ) {
            refreshLiveConnectionNotification()
        }
        return
    }
    val result = response.result
    val opCapabilities = runtimeCapabilities(backendCapabilities, chatAgents, operationAgent)
    if (operation.first == "turn/start" && opCapabilities.sessionOptions &&
        (result == null || !validTurnAcknowledgement(result))) {
        sessions.rejectTurn(operation.second)
        restoreRejectedDraftImpl(turnStartDraft)
        refreshLiveConnectionNotification()
        if (operation.second == selected && notifCb == null) error = "${opCapabilities.label} did not confirm this turn. Your draft and selected files are still here. Review the conversation before retrying."
        notifCb?.invoke(false, "${opCapabilities.label} did not confirm this turn.")
        return
    }
    if (result == null) {
        notifCb?.invoke(false, "Empty response")
        return
    }
    val applied = applyResponseSuccess(
        id = id,
        result = result,
        operation = operation,
        opCapabilities = opCapabilities,
        catalogueRequest = catalogueRequest,
        lifecycle = lifecycle,
        historyRequest = historyRequest,
        sessionRequest = sessionRequest,
        sentAttachments = sentAttachments,
        steeringDraft = steeringDraft,
        notifCb = notifCb,
        projListGen = projListGen,
    )
    if (operation.first in setOf(
            "threads/rename",
            "threads/archive",
            "threads/unarchive",
            "threads/delete",
            "threads/start",
            "threads/resume",
            "threads/takeover",
            "threads/fork",
            "threads/read",
            "turn/start",
            "plans/respond",
        )
    ) {
        refreshLiveConnectionNotification()
    }
    if (applied) notifCb?.invoke(true, "")
}

private fun ModexViewModel.applyResponseError(
    id: Long,
    response: IncomingFrame.Response,
    operation: Pair<String, String>,
    operationAgent: String,
    catalogueRequest: ScopedRuntimeRequests.Request?,
    historyRequest: HistoryRequest?,
    sessionRequest: SessionRequest?,
    notifCb: ((Boolean, String) -> Unit)?,
    sendFailure: Boolean,
    turnStartDraft: SteeringDraft? = null,
) {
    notifCb?.invoke(false, if (sendFailure) "Delivery uncertain" else response.errorMessage)
    if (pendingAutoSend?.requestId == id) pendingAutoSend = null
    if (operation.first == "status") attachSynced = true
    if (operation.first == "threads/list" && backendCapabilities.runtimeRouting) {
        if (!sharedThreadPages.fail(id)) return
        threadListLoading = sharedThreadPages.loading
        threads = sharedThreadPages.ids
        nextCursor = "shared".takeIf { sharedThreadPages.hasMore }
        val label = chatAgents.firstOrNull { it.id == operation.second }?.label ?: formatRuntimeLabel(operation.second)
        threadListStatus = listOf(threadListStatus, "$label conversations unavailable.").filter(String::isNotBlank).joinToString(" ")
        consumePendingExternalThreadsRefreshImpl()
        return
    }
    if (operation.first == "threads/mode") {
        modeChanging = false
        if (!shouldMarkSessionSettingUncertain(sendFailure)) {
            if (notifCb == null) error = "Delivery uncertain. Reconnect and observe before retrying."
            return
        }
        modeUncertain = true
        sessionStatus = sessionStatus?.copy(mode = "")
        sessionStatusError = "Mode change was not confirmed. Reload status before trying again."
        return
    }
    if (operation.first == "threads/status") {
        sessionStatusLoading = hasVisibleSessionStatusLoadingImpl()
        if (!shouldMarkSessionSettingUncertain(sendFailure)) {
            if (notifCb == null) error = "Delivery uncertain. Reconnect and observe before retrying."
            return
        }
        if (sessionRequest?.silent != true || sessionStatus == null) {
            sessionStatusError = "Session status is unavailable. Check the connection and update modex-host if needed."
        }
        return
    }
    if (operation.first == "plans/respond") {
        if (sendFailure) {
            if (notifCb == null) {
                error = "Delivery uncertain. Reconnect and observe before retrying."
            }
            return
        }
        if (isHostDrainingError(response.errorMessage)) {
            if (notifCb == null) {
                error = explainHostRejection("plans/respond", response.errorMessage, operationAgent)
            }
            return
        }
        handledPlans = appendBoundedSet(handledPlans, operation.second)
        if (notifCb == null) {
            error = "Plan action was not confirmed. Refresh the session and inspect it before continuing; do not resend an uncertain action. Update modex-host if needed."
        }
        return
    }
    if (operation.first == "projects/list") {
        pendingProjects = null
        projectStatus = "Project list unavailable. Check the host connection; chats remain in Recents."
        if (sendFailure && notifCb == null) error = "Delivery uncertain. Reconnect and observe before retrying."
        return
    }
    if (operation.first == "projects/create") {
        projectCreateRequests.remove(id)
        val explained = if (sendFailure) {
            "Could not send project creation request. Reconnect and tap Create project again to safely retry."
        } else {
            explainHostRejection("projects/create", response.errorMessage, operationAgent)
        }
        projectCreateError = explained
        if (!backendCapabilities.projectInit) error = explained
        return
    }
    if (operation.first == "models/list") {
        val scoped = catalogueRequest!!
        val background = catalogueBackgroundRefresh.remove(scoped.key)
        pendingCatalogueEntries.remove(scoped.key)
        if (background && catalogueImpl(scoped.key).isNotEmpty()) {
            clearCatalogueLoadingFlagImpl(scoped.key)
            return
        }
        val scopeCaps = runtimeCapabilities(backendCapabilities, chatAgents, scoped.scope.agent)
        val cacheScope = modelCatalogueCacheScope(scoped.scope.agent, scoped.scope.workspace, scopeCaps)
        updateCatalogueImpl(
            scoped.key,
            catalogueImpl(scoped.key),
            when {
                scopeCaps.sessionOptions && !scopeCaps.turnModelOverride -> "Model list unavailable. Uses ${scopeCaps.label}’s default model."
                scopeCaps.customModelInput -> "Model list unavailable. You can enter a custom model ID."
                else -> "Model list unavailable."
            },
            cacheScope = cacheScope,
            loading = false,
        )
        return
    }
    if (operation.first == "agents/list") { agentsLoading = false; agentsDiscoverAttempted = true; return }
    if (operation.first == "turn/interrupt") {
        val target = runCatching { JSONObject(operation.second) }.getOrNull()
        val threadId = target?.optString("thread_id").orEmpty()
        val turnId = target?.optString("turn_id").orEmpty()
        if (threadId.isBlank() || turnId.isBlank()) return
        if (shouldClearInactiveTurnOnInterruptError(response.errorMessage)) {
            val cleared = sessions.clearInactiveTurn(threadId, turnId)
            if (cleared && threadId == selected) loadHistoryImpl()
            return
        }
        sessions.interruptRejected(threadId, turnId)
        if (threadId != selected) return
    }
    if (operation.first == "turn/steer") {
        if (operation.second == selected && notifCb == null) {
            if (sendFailure) {
                error = "Delivery uncertain. Reconnect and observe before retrying."
            } else {
                val explained = explainHostRejection(operation.first, response.errorMessage, operationAgent)
                error = if (explained.startsWith("Host rejected ")) {
                    "Follow-up was not confirmed. Check the conversation before sending it again. Update modex-host if needed."
                } else explained
            }
        }
        return
    }
    if (operation.first == "turn/start") {
        sessions.rejectTurn(operation.second)
        restoreRejectedDraftImpl(turnStartDraft)
        if (operation.second != selected) return
    }
    if (operation.first == "threads/read") {
        val staleJump = historyRequest != null &&
            (historyRequest.mode == HistoryMode.JUMP || historyRequest.mode == HistoryMode.JUMP_OLDER || historyRequest.mode == HistoryMode.JUMP_NEWER) &&
            historyRequest.jumpGeneration != jumpGeneration
        syncHistoryLoadingFlagsImpl()
        if (staleJump) return
    }
    if (operation.first in listOf("threads/resume", "threads/start", "threads/takeover")) syncHistoryLoadingFlagsImpl()
    if (operation.first in listOf("threads/resume", "threads/start", "threads/takeover") && operation.second == reconnectThread) reconnectThread = ""
    if (operation.first in listOf("threads/resume", "threads/start", "threads/takeover") && operation.second == pendingSelectedThread) pendingSelectedThread = ""
    if (operation.first == "threads/list") {
        threadListLoading = false
        consumePendingExternalThreadsRefreshImpl()
    }
    if (operation.first == "decision/respond") answeringDecisionIds -= operation.second
    val detail = response.errorMessage
    if (operation.first == "turn/start" && detail.contains("usage_limit_exceeded")) {
        quotaFailure = explainHostRejection(operation.first, detail)
        refreshSessionStatusImpl()
        return
    }
    if (operation.first == "threads/resume" || operation.first == "threads/takeover") {
        takeoverThread = takeoverTarget(operation.first, detail, operation.second)
    }
    if (operation.first == "projects/delete") {
        threadListLoading = false; listGeneration++
        refreshThreadsImpl(clearExisting = false)
    }
    if (notifCb == null) {
        error = if (sendFailure) "Delivery uncertain. Reconnect and observe before retrying."
        else explainHostRejection(operation.first, detail, operationAgent)
    }
}

private fun ModexViewModel.applyResponseSuccess(
    id: Long,
    result: JSONObject,
    operation: Pair<String, String>,
    opCapabilities: BackendCapabilities,
    catalogueRequest: ScopedRuntimeRequests.Request?,
    lifecycle: LifecycleRequest?,
    historyRequest: HistoryRequest?,
    sessionRequest: SessionRequest?,
    sentAttachments: Pair<String, Set<String>>?,
    steeringDraft: SteeringDraft?,
    notifCb: ((Boolean, String) -> Unit)?,
    projListGen: Long?,
): Boolean {
    when (operation.first) {
        "threads/rename" -> {
            val target = lifecycle?.target ?: return false
            val thread = result.optJSONObject("thread")
            val renamed = sessionTitle(thread?.opt("name"))
            if (renamed != null) {
                titles = titles + (target to renamed)
                if ((threadAgents[target] ?: threadAgent(JSONObject().put("id", target))) == ANTIGRAVITY_AGENT) {
                    putBoundedMutableMap(antigravityTitleEventRequests, target, sequence - 1)
                }
            }
            error = ""
        }
        "threads/archive", "threads/unarchive", "threads/delete" -> {
            val target = lifecycle?.target ?: return false
            if (lifecycle.generation == listGeneration) {
                sharedThreadPages.remove(target)
                threads = threads - target
            }
            if (operation.first != "threads/unarchive" && target == selected) leaveSessionImpl()
            if (operation.first != "threads/unarchive") {
                val prunedPins = prunePinnedThreads(pinnedThreads, setOf(target))
                if (prunedPins != pinnedThreads) {
                    pinnedThreads = prunedPins
                    schedulePersistImpl(urgent = false)
                }
            }
            if (operation.first == "threads/delete") {
                historyCache.remove(target); sessions.remove(target)
                (getApplication<Application>() as? ModexApplication)?.messageBookmarks?.pruneThread(storageName, target)
                clearFollowUpFor(target)
                promptDrafts.update(target, PromptDraft())
                decisions = decisions.filterNot { it.optString("thread_id") == target }
                modelChoices -= target; threadWorkspaces -= target; threadAgents -= target; titles -= target; antigravityTitleEventRequests.remove(target); projectMembership -= target
            }
            threadListLoading = false; listGeneration++
            refreshThreadsImpl()
        }
        "status" -> {
            attachSynced = true
            hostChoice = readModelChoice(result.optJSONObject("config")) ?: ModelChoice()
        }
        "agents/list" -> {
            agentsLoading = false
            agentsDiscoverAttempted = true
            val reported = readChatAgents(result)
            agentsDiscovered = reported.isNotEmpty() && reported.all { it.ready }
            val default = defaultChatAgent(backendCapabilities)
            val reportedById = reported.associateBy { it.id }
            val defaultEntry = reportedById[default] ?: ChatAgent(default, backendCapabilities.label, true)
            val nextAgents = (listOf(defaultEntry) + reported).distinctBy { it.id }
            val agentsChanged = nextAgents != chatAgents
            chatAgents = nextAgents
            sharedThreadPages.ensureAgents(chatAgents.map { it.id })
            if (agentsChanged) schedulePersistImpl(urgent = false)
        }
        "threads/status" -> {
            sessionStatusLoading = hasVisibleSessionStatusLoadingImpl(); sessionStatusError = ""; modeUncertain = false
            val reportedThreadId = result.optJSONObject("session")?.optJSONObject("thread")?.optString("id").orEmpty()
            if (reportedThreadId.isNotBlank() && reportedThreadId != selected) return false
            val incomingLimits = result.optJSONObject("rate_limits")
            val quotaFresh = sessionRequest?.quotaRevision == quotaRevision
            if (quotaFresh) {
                incomingLimits?.let {
                    quotaSnapshot = if (sessionRequest?.silent == true) mergeRateLimitSnapshot(quotaSnapshot, it) else it
                }
            }
            sessionStatus = mergeThreadStatusResponse(
                result = result,
                current = sessionStatus,
                incomingLimits = incomingLimits,
                settingsFresh = sessionRequest?.settingsRevision == settingsRevision,
                contextFresh = sessionRequest?.contextRevision == contextRevision,
                quotaFresh = quotaFresh,
                silent = sessionRequest?.silent == true,
            )
        }
        "threads/mode" -> {
            modeChanging = false; modeUncertain = false; sessionStatusError = ""
            val reported = readSessionStatus(result, sessionStatus)
            val current = sessionStatus
            val modelFresh = sessionRequest?.modelRevision == modelRevision
            sessionStatus = when {
                current == null -> reported
                sessionRequest?.settingsRevision == settingsRevision -> reported
                modelFresh -> reported.copy(mode = current.mode)
                else -> reported.copy(mode = current.mode, model = current.model, effort = current.effort)
            }
            if (sessionCapabilities.turnModelOverride && modelFresh && reported.model.isNotBlank()) {
                syncReportedRuntimeModelImpl(selected, sessionAgent, reported.model, reported.effort)
            }
            val modeAuto = pendingAutoSend?.takeIf { it.requestId == id && it.awaitingModeSwitch && it.threadId == selected }
            if (modeAuto != null) {
                pendingAutoSend = null
                val immediateCleared = sendImpl(
                    modeAuto.text,
                    if (!sessionCapabilities.turnModelOverride) "" else modeAuto.model,
                    if (!sessionCapabilities.turnModelOverride) "" else modeAuto.effort,
                    references = modeAuto.references,
                )
                if (immediateCleared) promptDrafts.update(selected, PromptDraft())
            }
        }
        "projects/create" -> {
            val meta = projectCreateRequests.remove(id)
            val project = result.optJSONObject("project")
            val parsed = if (project != null) readProjects(JSONObject().put("data", JSONArray().put(project))).firstOrNull() else null
            if (parsed != null) {
                projects = (projects + parsed).distinctBy { it.id }
                projectCreateError = ""
                var shouldPersist = false
                val nextExpanded = markProjectExpanded(expandedProjects, parsed.id)
                if (nextExpanded != expandedProjects) {
                    expandedProjects = nextExpanded
                    shouldPersist = true
                }
                if (meta?.rememberParent?.isNotBlank() == true) {
                    val rootPath = parsed.roots.firstOrNull().orEmpty()
                    val canonicalParent = rootPath.substringBeforeLast('/', "").ifBlank { meta.rememberParent }
                    if (canonicalParent.isNotBlank() && canonicalParent != lastProjectParent) {
                        lastProjectParent = canonicalParent
                        shouldPersist = true
                    }
                }
                if (shouldPersist) schedulePersistImpl(urgent = true)
                createdProjectEvent = ModexViewModel.CreatedProjectEvent(++createdProjectNonce, parsed, meta?.openNewChat == true)
            }
        }
        "projects/delete" -> {
            val targetId = result.optString("project_id").ifBlank { operation.second }
            val deletedThreads = buildSet {
                val reported = result.optJSONArray("deleted_threads")
                if (reported != null) {
                    for (i in 0 until reported.length()) {
                        if (!reported.isNull(i)) {
                            val tid = reported.optString(i).trim()
                            if (tid.isNotEmpty()) add(tid)
                        }
                    }
                }
            }
            pruneDeletedThreadsLocallyImpl(deletedThreads, deletedProjectId = targetId, notifyIfSelected = null)
            error = ""
            threadListLoading = false; listGeneration++
            refreshThreadsImpl(clearExisting = false)
        }
        "projects/list" -> {
            val defaultDir = result.optCleanString("default_projects_dir")
            if (defaultDir.isNotBlank()) defaultProjectsDir = defaultDir
            val incoming = readProjects(result)
            val buffer = pendingProjects
            val cursor = result.optCleanString("next_cursor", trim = false)
            if (buffer != null) {
                buffer.addAll(incoming)
                if (projects.isEmpty()) projects = buffer.distinctBy { it.id }
            } else {
                projects = (projects + incoming).distinctBy { it.id }
            }
            if (cursor.isNotEmpty() && projectCursors.add(cursor)) {
                request("projects/list", JSONObject().put("limit", 100).put("cursor", cursor))?.let { nextReqId ->
                    if (projListGen != null) projectListRequests[nextReqId] = projListGen
                }
            } else {
                if (buffer != null) {
                    projects = buffer.distinctBy { it.id }
                    pendingProjects = null
                    if (cursor.isEmpty()) {
                        val validIds = projects.mapTo(HashSet()) { it.id }
                        val pruned = pruneExpandedProjects(expandedProjects, validIds)
                        if (pruned != expandedProjects) {
                            expandedProjects = pruned
                            schedulePersistImpl(urgent = false)
                        }
                    }
                }
                projectStatus = if (cursor.isNotEmpty()) "Project listing stopped: repeated cursor." else ""
            }
        }
        "models/list" -> {
            val scoped = catalogueRequest ?: return false
            val accumulated = (pendingCatalogueEntries[scoped.key].orEmpty() + readModels(result)).distinctBy { it.model }
            val cursor = result.optCleanString("next_cursor", trim = false)
            val seen = catalogueCursors.getOrPut(scoped.key, ::mutableSetOf)
            val background = scoped.key in catalogueBackgroundRefresh
            val scopeCaps = runtimeCapabilities(backendCapabilities, chatAgents, scoped.scope.agent)
            val cacheScope = modelCatalogueCacheScope(scoped.scope.agent, scoped.scope.workspace, scopeCaps)
            if (cursor.isNotEmpty() && seen.add(cursor) && seen.size <= 100) {
                pendingCatalogueEntries[scoped.key] = accumulated
                if (!background) {
                    updateCatalogueImpl(scoped.key, accumulated, "Loading models…", cacheScope = cacheScope, loading = true)
                }
                request("models/list", modelsListParams(scoped.scope.agent, scoped.scope.workspace, cursor, backendCapabilities.runtimeRouting), scoped.key)?.let {
                    catalogueRequests.begin(it, scoped.key, cursor)
                } ?: run {
                    pendingCatalogueEntries.remove(scoped.key)
                    catalogueBackgroundRefresh.remove(scoped.key)
                    clearCatalogueLoadingFlagImpl(scoped.key)
                }
            } else {
                pendingCatalogueEntries.remove(scoped.key)
                catalogueBackgroundRefresh.remove(scoped.key)
                val finalStatus = when {
                    cursor.isNotEmpty() -> "Model list truncated. Custom IDs remain available."
                    accumulated.isEmpty() && scopeCaps.sessionOptions && !scopeCaps.turnModelOverride -> "Using ${scopeCaps.label}’s default model."
                    accumulated.isEmpty() && scopeCaps.customModelInput -> "No models advertised. Enter a custom model ID."
                    accumulated.isEmpty() -> "No models advertised."
                    else -> ""
                }
                val previous = modelCatalogueCache.get(cacheScope)
                val cacheChanged = previous == null || previous.models != accumulated || previous.status != finalStatus
                modelCatalogueCache.put(cacheScope, accumulated, finalStatus, System.currentTimeMillis())
                val scopeMismatch = (scoped.key == "new-models" && newChatModelsScope != cacheScope) ||
                    (scoped.key == "orch-role-models" && orchestratorState.orchestratorRoleModelsScope != cacheScope)
                val visibleStatus = when (scoped.key) {
                    "session-models" -> modelCatalogStatus
                    "orch-role-models" -> orchestratorState.orchestratorRoleModelsStatus
                    else -> newChatModelCatalogStatus
                }
                if (catalogueImpl(scoped.key) != accumulated || visibleStatus != finalStatus || scopeMismatch) {
                    updateCatalogueImpl(scoped.key, accumulated, finalStatus, cacheScope = cacheScope, loading = false)
                } else {
                    clearCatalogueLoadingFlagImpl(scoped.key)
                }
                if (cacheChanged) schedulePersistImpl(urgent = false)
            }
        }
        "threads/list" -> {
            if (error.startsWith("Host rejected threads/list")) error = ""
            val page = parseThreadListPage(result, backendCapabilities, titles, antigravityTitleEventRequests, id)
            titles = titles + page.titles
            projectMembership = projectMembership + page.membership
            threadWorkspaces = threadWorkspaces + page.workspaces
            threadAgents = threadAgents + page.runtimes
            if (backendCapabilities.runtimeRouting) {
                if (!sharedThreadPages.accept(id, page.ids, page.nextCursor, page.updatedAtMs)) return false
                threads = sharedThreadPages.ids
                threadListLoading = sharedThreadPages.loading
                nextCursor = "shared".takeIf { sharedThreadPages.hasMore }
                if (!threadListLoading && !sharedThreadPages.hadFailure) lastThreadsRefreshedAtMs = System.currentTimeMillis()
                consumePendingExternalThreadsRefreshImpl()
            } else {
                threads = if (operation.second == "more") (threads + page.ids).distinct() else page.ids
                nextCursor = page.nextCursor.ifEmpty { null }
                threadListLoading = false
                lastThreadsRefreshedAtMs = System.currentTimeMillis()
                nextCursor?.let { next ->
                    if (!threadCursors.add(next)) { nextCursor = null; error = "Session listing stopped because the host repeated a page cursor. Refresh to retry." }
                }
                consumePendingExternalThreadsRefreshImpl()
            }
            page.warning.takeIf(String::isNotBlank)?.let { warning ->
                if (!threadListStatus.contains(warning)) {
                    threadListStatus = listOf(threadListStatus, warning).filter(String::isNotBlank).joinToString(" ")
                }
            }
            val prevRunning = runningThreads
            page.activeIds.forEach { tid ->
                if (!legacyIsSubagentThreadId(tid) && tid !in knownSubagentIds && !orchestratorState.isStepThread(tid)) {
                    sessions.reconcileActivity(
                        id = tid,
                        active = true,
                        turn = "",
                        expected = sessions.activityVersion(tid),
                    )
                    if (!(tid == selected && historyLoading)) {
                        observeImpl(tid)
                    }
                }
            }
            page.idleIds.forEach { tid ->
                if (tid != selected &&
                    tid in runningThreads &&
                    !legacyIsSubagentThreadId(tid) &&
                    tid !in knownSubagentIds &&
                    !orchestratorState.isStepThread(tid)
                ) {
                    observeImpl(tid)
                }
            }
            if (runningThreads != prevRunning) {
                refreshLiveConnectionNotification()
            }
        }
        "threads/start", "threads/resume", "threads/takeover", "threads/fork" -> {
            if (operation.first == "threads/fork") {
                if (lifecycle == null || lifecycle.generation != listGeneration || selectionGeneration != lifecycle.selection || sessions.activityVersion(lifecycle.target) != lifecycle.activity || historyLoading || switching()) return false
                val thread = result.optJSONObject("thread")
                if (thread?.optString("id").isNullOrBlank() || thread?.optString("id") == lifecycle.target || thread?.optString("cwd") != threadWorkspaces[lifecycle.target]) {
                    error = "Fork was not confirmed. Refresh sessions and inspect before trying again."; return false
                }
                leaveSessionImpl()
            }
            takeoverThread = ""
            error = ""
            sessionStatus = readSessionStatus(result)
            modeUncertain = false
            val openedThread = result.optJSONObject("thread") ?: run {
                if (operation.first == "threads/start" && pendingAutoSend?.requestId == id) pendingAutoSend = null
                historyLoading = false
                return false
            }
            val openedId = openedThread.optString("id").takeIf { it.isNotBlank() } ?: run {
                if (operation.first == "threads/start" && pendingAutoSend?.requestId == id) pendingAutoSend = null
                historyLoading = false
                return false
            }
            val autoSend = if (operation.first == "threads/start") {
                pendingAutoSend?.takeIf { it.requestId == id && !it.awaitingModeSwitch }
            } else null
            sessions.open(openedId)
            reconnectThread = ""
            pendingSelectedThread = ""
            ownedThread = selected; lastThread = selected
            val openedAgent = connectionThreadAgent(backendCapabilities, openedThread)
            threadAgents = threadAgents + (selected to openedAgent)
            rememberThreadTitleImpl(openedThread.optString("id"), openedThread.opt("name"), id)
            visibleHistory = historyCache.get(selected)
            visibleHistory?.let {
                sessions.loadHistory(selected, it.entries, selected in runningThreads)
                hasOlderHistory = it.cursor.isNotBlank()
                latestPromptAnchor = it.promptAnchor
            }
            val reported = ModelChoice(result.optString("model"), result.optString("effort"))
            if (operation.first == "threads/start") {
                val chosen = runCatching { readModelChoice(JSONObject(operation.second)) }.getOrNull()
                if (chosen != null) modelChoices = putBoundedMap(modelChoices, selected, chosen)
            }
            rememberChoiceImpl(selected, reported)
            selectedWorkspace = openedThread.optString("cwd")
            loadSessionCatalogueImpl(sessionAgent, selectedWorkspace)
            if (operation.first == "threads/start") {
                // Codex cannot read persisted turns until a new thread has its first turn.
                // Clear historyLoading and dispatch pendingAutoSend before requestAntigravityOptionsImpl
                // so neither historyLoading nor agyOptionsLoading blocks sendImpl.
                historyLoading = false
                if (autoSend != null) {
                    pendingAutoSend = null
                    promptDrafts.update(selected, PromptDraft(autoSend.text, autoSend.references))
                    promptDrafts.update("", PromptDraft())
                    if (autoSend.mode == "plan" && !sessionCapabilities.sessionOptions && sessionCapabilities.planMode) {
                        val modeModel = sessionModel.ifBlank { autoSend.model }
                        val modeEffort = sessionEffort.ifBlank { autoSend.effort }
                        val modeParams = withWorkspace(
                            JSONObject().put("thread_id", selected).put("mode", "plan"),
                            selectedWorkspace,
                        ).apply {
                            if (modeModel.isNotBlank()) put("model", modeModel)
                            if (modeEffort.isNotBlank()) put("effort", modeEffort)
                        }
                        val modeReqId = request("threads/mode", modeParams, selected)
                        if (modeReqId != null) {
                            sessionRequests[modeReqId] = SessionRequest(selected, selectionGeneration, settingsRevision, modelRevision = modelRevision)
                            modeChanging = true
                            pendingAutoSend = autoSend.copy(requestId = modeReqId, awaitingModeSwitch = true, threadId = selected)
                        }
                    } else {
                        val immediateCleared = sendImpl(
                            autoSend.text,
                            if (!sessionCapabilities.turnModelOverride) "" else autoSend.model,
                            if (!sessionCapabilities.turnModelOverride) "" else autoSend.effort,
                            references = autoSend.references,
                        )
                        if (immediateCleared) promptDrafts.update(selected, PromptDraft())
                    }
                }
            }
            requestAntigravityOptionsImpl()
            refreshReferencesImpl(false)
            refreshGoalImpl()
            projectMembership = projectMembership + readProjectMembership(JSONArray().put(openedThread))
            threadWorkspaces = threadWorkspaces + (selected to selectedWorkspace)
            if (selected.isNotBlank()) {
                unreadThreads = unreadThreads - selected
                recentVisitedThreads = recordVisitedThread(recentVisitedThreads, selected)
            }
            if (operation.first == "threads/start" || operation.first == "threads/fork") {
                if (backendCapabilities.runtimeRouting) {
                    sharedThreadPages.prepend(openedAgent, selected, System.currentTimeMillis())
                    threads = sharedThreadPages.ids
                } else {
                    threads = (listOf(selected) + threads).distinct()
                }
            } else if (selected !in threads) {
                if (backendCapabilities.runtimeRouting) {
                    sharedThreadPages.ensurePresent(openedAgent, selected)
                    threads = sharedThreadPages.ids
                } else {
                    threads = (listOf(selected) + threads).distinct()
                }
            } else if (backendCapabilities.runtimeRouting) {
                sharedThreadPages.ensurePresent(openedAgent, selected)
            }
            if (operation.first != "threads/start") {
                loadHistoryImpl()
            }
            refreshSessionStatusImpl()
            if (sessionCapabilities.previewTunnel && selectedWorkspace.isNotBlank()) {
                previewState.refreshTargets(silent = true)
            }
        }
        "threads/read" -> {
            val request = historyRequest ?: return false
            syncHistoryLoadingFlagsImpl()
            if ((request.mode == HistoryMode.JUMP || request.mode == HistoryMode.JUMP_OLDER || request.mode == HistoryMode.JUMP_NEWER) && request.jumpGeneration != jumpGeneration) {
                return false
            }
            if (!result.has("history_revision")) {
                error = "Update modex-host and Codex to load paged history."
                return false
            }
            val thread = result.optJSONObject("thread")
            rememberChoiceImpl(selected, thread?.let { ModelChoice(it.optString("model"), it.optString("reasoningEffort")) })
            if (thread != null) {
                val tid = thread.optString("id").trim()
                val cwd = thread.optString("cwd").trim()
                if (tid == selected) rememberAntigravityTitleImpl(selected, thread.opt("name"), id)
                if (tid.isNotBlank() && cwd.isNotBlank() && tid !in threadWorkspaces) {
                    threadWorkspaces = threadWorkspaces + (tid to cwd)
                }
            }
            val entries = readChat(result.optJSONArray("messages") ?: JSONArray())
            entries.forEach { entry -> entry.agentActivity?.targets?.forEach { rememberSubagentIdImpl(it.id) } }
            val cursor = result.optCleanString("next_cursor", trim = false)
            val afterCursor = result.optCleanString("after_cursor", trim = false)
            val historyRevision = result.optCleanString("history_revision", trim = false)
            val incomingAnchor = readPromptAnchor(result.optJSONObject("prompt_anchor"))
            val hasPromptIndex = result.has("prompt_index")
            val incomingPromptIndex = if (hasPromptIndex) readPromptIndex(result.optJSONArray("prompt_index")) else emptyList()
            fun historiesOverlap(a: List<ChatEntry>, b: List<ChatEntry>): Boolean {
                if (a.isEmpty() || b.isEmpty()) return false
                val bIds = HashSet<String>(b.size)
                b.forEach { if (it.id.isNotBlank() && it.role != "agent_activity") bIds.add(it.id) }
                return a.any { it.id.isNotBlank() && it.role != "agent_activity" && it.id in bIds }
            }
            when (request.mode) {
                HistoryMode.JUMP -> {
                    val vis = visibleHistory
                    if (backendCapabilities.compactHistory && (afterCursor.isBlank() || (vis != null && historiesOverlap(entries, vis.entries)))) {
                        val merged = mergeHistoryEntries(entries, vis?.entries.orEmpty())
                        val nextVisCursor = resolveMergedJumpCursor(
                            jumpEntries = entries,
                            jumpCursor = cursor,
                            jumpAfterCursor = afterCursor,
                            visibleEntries = vis?.entries.orEmpty(),
                            visibleCursor = vis?.cursor.orEmpty(),
                        )
                        val page = CachedHistory(merged, nextVisCursor, "", resolveOlderPromptAnchor(incomingAnchor, vis?.promptAnchor, nextVisCursor, merged), afterCursor = "", promptIndex = sessionPromptIndex)
                            .also { historyCache.remember(selected, it) }
                        visibleHistory = page
                        hasOlderHistory = page.cursor.isNotBlank()
                        latestPromptAnchor = page.promptAnchor
                        jumpedHistory = null
                        sessions.loadHistory(selected, page.entries, busy, -1, activeTurnId, null, "")
                        jumpedScrollTargetId = request.jumpTargetId
                        jumpedScrollGeneration++
                        error = ""
                        return false
                    }
                    jumpedHistory = CachedHistory(entries, cursor, historyRevision, incomingAnchor, afterCursor = afterCursor)
                    jumpedScrollTargetId = request.jumpTargetId
                    jumpedScrollGeneration++
                    error = ""
                    if (shouldAutoBackfillHistory(entries, cursor, request.backfillRemaining)) {
                        loadHistoryImpl(older = true, backfillRemaining = request.backfillRemaining - 1)
                    }
                    return false
                }
                HistoryMode.JUMP_OLDER -> {
                    val currentJump = jumpedHistory ?: return false
                    if (currentJump.cursor != request.cursor || cursor == request.cursor) {
                        error = "History cursor did not advance. Reopen this session."
                        return false
                    }
                    val mergedJumpEntries = mergeHistoryEntries(entries, currentJump.entries)
                    jumpedHistory = currentJump.copy(
                        entries = mergedJumpEntries,
                        cursor = cursor,
                        promptAnchor = resolveOlderPromptAnchor(incomingAnchor, currentJump.promptAnchor, cursor, mergedJumpEntries),
                    )
                    error = ""
                    if (shouldAutoBackfillHistory(entries, cursor, request.backfillRemaining)) {
                        loadHistoryImpl(older = true, backfillRemaining = request.backfillRemaining - 1)
                    }
                    return false
                }
                HistoryMode.JUMP_NEWER -> {
                    val currentJump = jumpedHistory ?: return false
                    if (currentJump.afterCursor != request.cursor || afterCursor == request.cursor) {
                        return false
                    }
                    val mergedJump = mergeHistoryEntries(currentJump.entries, entries)
                    val vis = visibleHistory
                    if (afterCursor.isBlank() || (vis != null && historiesOverlap(mergedJump, vis.entries))) {
                        val unified = mergeHistoryEntries(mergedJump, vis?.entries.orEmpty())
                        val nextVisCursor = currentJump.cursor
                        val page = CachedHistory(unified, nextVisCursor, "", currentJump.promptAnchor ?: vis?.promptAnchor, afterCursor = "", promptIndex = sessionPromptIndex)
                            .also { historyCache.remember(selected, it) }
                        visibleHistory = page
                        hasOlderHistory = page.cursor.isNotBlank()
                        latestPromptAnchor = page.promptAnchor
                        jumpedHistory = null
                        sessions.loadHistory(selected, page.entries, busy, -1, activeTurnId, null, "")
                    } else {
                        jumpedHistory = currentJump.copy(entries = mergedJump, afterCursor = afterCursor)
                    }
                    error = ""
                    return false
                }
                HistoryMode.LATEST, HistoryMode.OLDER -> {
                    if (request.mode == HistoryMode.LATEST && hasPromptIndex) {
                        sessionPromptIndex = incomingPromptIndex
                    }
                    // Do not replace newer streamed items with an older history snapshot.
                    val changed = request.activity != sessions.activityVersion(selected)
                    val page = if (request.mode == HistoryMode.LATEST) {
                        val base = historyCache.latest(selected, entries, cursor, if (changed) "" else historyRevision, incomingAnchor)
                        if (changed) {
                            val delta = messages.filterNot(request.before.toSet()::contains)
                            base.copy(entries = mergeHistoryEntries(base.entries, delta), revision = "").also { historyCache.remember(selected, it) }
                        } else base
                    } else {
                        val previous = visibleHistory ?: return false
                        if (previous.cursor != request.cursor || cursor == request.cursor) { error = "History cursor did not advance. Reopen this session."; return false }
                        val mergedEntries = mergeHistoryEntries(entries, messages)
                        previous.copy(
                            entries = mergedEntries,
                            cursor = cursor,
                            promptAnchor = resolveOlderPromptAnchor(incomingAnchor, previous.promptAnchor, cursor, mergedEntries),
                        ).also { historyCache.remember(selected, it) }
                    }
                    visibleHistory = page; hasOlderHistory = page.cursor.isNotBlank(); latestPromptAnchor = page.promptAnchor
                    if (isHistoryReadErrorBanner(error)) error = ""
                    val active = if (request.mode == HistoryMode.LATEST) result.optBoolean("active_turn") else busy
                    val activeElapsedMs = if (request.mode == HistoryMode.LATEST) result.takeUnless { it.isNull("active_turn_elapsed_ms") }?.optLong("active_turn_elapsed_ms")?.takeIf { it >= 0 } else null
                    val executionPhaseRaw = if (request.mode == HistoryMode.LATEST) result.optString("execution_phase") else ""
                    sessions.loadHistory(selected, page.entries, active, if (request.mode == HistoryMode.LATEST) request.activity else -1, result.optString("active_turn_id"), activeElapsedMs, executionPhaseRaw)
                    if (request.mode == HistoryMode.LATEST && shouldAutoBackfillHistory(page.entries, page.cursor, request.backfillRemaining)) {
                        loadHistoryImpl(older = true, backfillRemaining = (request.backfillRemaining - 1).coerceAtLeast(0))
                    } else if (request.mode == HistoryMode.OLDER && shouldAutoBackfillHistory(entries, cursor, request.backfillRemaining)) {
                        loadHistoryImpl(older = true, backfillRemaining = request.backfillRemaining - 1)
                    }
                }
            }
        }
        "plans/respond" -> {
            handledPlans = appendBoundedSet(handledPlans, operation.second)
            val target = result.optString("thread_id")
            val session = result.optJSONObject("session")
            if (session != null) {
                val source = result.optString("source_thread_id")
                modelChoices = putBoundedMap(modelChoices, target, resolveModelChoice(readModelChoice(session) ?: choiceForImpl(source), null, hostChoice, models))
                val workspace = session.optJSONObject("thread")?.optString("cwd").orEmpty()
                if (workspace.isNotBlank()) threadWorkspaces = threadWorkspaces + (target to workspace)
                if (target.isNotBlank() && target !in threads) {
                    if (backendCapabilities.runtimeRouting) {
                        val targetAgent = threadAgents[target] ?: threadAgent(JSONObject().put("id", target))
                        sharedThreadPages.prepend(targetAgent, target, System.currentTimeMillis())
                        threads = sharedThreadPages.ids
                    } else {
                        threads = (listOf(target) + threads).distinct()
                    }
                }
            }
            if (connected && selected == result.optString("source_thread_id") && result.optString("action") != "stay" && target.isNotBlank()) {
                if (target == selected) {
                    if (sessionCapabilities.sessionOptions) requestAntigravityOptionsImpl()
                    loadHistoryImpl()
                } else selectImpl(target)
            }
        }
        "decision/respond" -> {
            answeringDecisionIds -= operation.second
            val resolvedThread = decisions.firstOrNull { it.optString("decision_id") == operation.second }?.optString("thread_id").orEmpty()
            decisions = decisions.filterNot { it.optString("decision_id") == operation.second }
            getApplication<ModexApplication>().notifier.onLocalDecisionResolved(notificationRouter.hostKey(), operation.second, resolvedThread)
        }
        "turn/steer" -> {
            val expected = steeringDraft?.expectedTurn.orEmpty()
            if (!isTurnSteerAcknowledged(result, expected, opCapabilities.sessionOptions)) {
                if (operation.second == selected && notifCb == null) error = "Follow-up was not confirmed. Check the conversation before sending it again."
                notifCb?.invoke(false, "Follow-up was not confirmed.")
                return false
            }
            clearAcknowledgedDraftImpl(steeringDraft)
            sentAttachments?.let { attachments.sent(it.first, it.second) }
        }
        "turn/start" -> {
            result.optJSONObject("turn")?.let {
                if (it.optString("status") != "completed") {
                    sessions.acknowledgeTurn(operation.second, it)
                }
                if (opCapabilities.sessionOptions) clearAcknowledgedDraftImpl(steeringDraft)
            }
            sentAttachments?.let { attachments.sent(it.first, it.second) }
        }
    }
    return true
}
