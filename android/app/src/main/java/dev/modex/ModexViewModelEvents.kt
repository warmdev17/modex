package dev.modex

import android.app.Application
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject

internal fun ModexViewModel.rememberSubagentIdImpl(id: String) {
    val clean = id.trim()
    if (clean.isEmpty()) return
    if (clean in knownSubagentIds) {
        knownSubagentIds.remove(clean)
    } else if (knownSubagentIds.size >= 512) {
        val it = knownSubagentIds.iterator()
        if (it.hasNext()) {
            it.next()
            it.remove()
        }
    }
    knownSubagentIds.add(clean)
}

internal fun ModexViewModel.isSubagentThreadMetadataImpl(params: JSONObject): Boolean {
    val thread = params.optJSONObject("thread")
    fun hasSubagentSource(obj: JSONObject?): Boolean {
        if (obj == null) return false
        if (obj.optString("thread_source").equals("subagent", ignoreCase = true)) return true
        if (obj.optString("parent_thread_id").isNotBlank() || obj.optString("parentThreadId").isNotBlank()) return true
        val src = obj.opt("source")
        return (src as? String)?.equals("subagent", ignoreCase = true) == true ||
            ((src as? JSONObject)?.let { it.has("subagent") && !it.isNull("subagent") } == true)
    }
    return params.optBoolean("is_subagent", false) || params.optBoolean("subagent", false) ||
        hasSubagentSource(params) || hasSubagentSource(thread)
}

internal fun ModexViewModel.recordSubagentIdsFromItemImpl(item: JSONObject?) {
    if (item == null) return
    val type = item.optString("type")
    if (type.isNotBlank() && type !in listOf("agentActivity", "subAgentActivity", "collabAgentToolCall")) return
    item.optJSONArray("targets")?.let { arr ->
        for (i in 0 until arr.length()) arr.optJSONObject(i)?.optString("id")?.let(::rememberSubagentIdImpl)
    }
    item.optJSONObject("activity_item")?.optJSONArray("targets")?.let { arr ->
        for (i in 0 until arr.length()) arr.optJSONObject(i)?.optString("id")?.let(::rememberSubagentIdImpl)
    }
    item.optString("agentThreadId").takeIf { it.isNotBlank() }?.let(::rememberSubagentIdImpl)
    item.optJSONArray("receiverThreadIds")?.let { arr ->
        for (i in 0 until arr.length()) arr.optString(i).takeIf { it.isNotBlank() }?.let(::rememberSubagentIdImpl)
    }
}

internal fun ModexViewModel.applyEventFrame(incoming: IncomingFrame.Event) {
    val event = incoming.name
    if (event == "skills/changed") { refreshReferencesImpl(); return }
    val params = incoming.params ?: return
    if (event.startsWith("computer/")) {
        computerState.applyEvent(event, params)
        return
    }
    val prevBusy = busy
    val prevStopping = stopping
    val prevPhase = executionPhase
    val prevSubagents = activeSubagentsCount
    val prevSelected = selected
    val prevTitle = titles[prevSelected]
    val prevRunning = runningThreads
    val prevHistoryLoading = historyLoading
    if (event == "threads/updated") {
        handleThreadsUpdatedEventImpl(params)
        if (busy != prevBusy || stopping != prevStopping || executionPhase != prevPhase ||
            activeSubagentsCount != prevSubagents || selected != prevSelected ||
            titles[selected] != prevTitle || runningThreads !== prevRunning || historyLoading != prevHistoryLoading
        ) {
            refreshLiveConnectionNotification()
        }
        return
    }
    val eventThread = extractEventThreadId(params).ifBlank {
        params.optJSONObject("thread")?.optString("id").orEmpty()
    }.trim()
    val explicitOrchStep = params.optBoolean("is_orch_step", false)
    if (explicitOrchStep && eventThread.isNotBlank()) {
        orchestratorState.rememberStepThreadId(eventThread)
        sessions.pruneThreadIds(setOf(eventThread))
    }
    val isOrchStep = eventThread.isNotBlank() && orchestratorState.isStepThread(eventThread, explicitOrchStep)
    if (event == "thread/started" || event == "thread/updated") {
        val thread = params.optJSONObject("thread")
        val tid = eventThread
        if (tid.isNotBlank()) {
            if (isSubagentThreadMetadataImpl(params) || tid in knownSubagentIds) {
                rememberSubagentIdImpl(tid)
            } else if (!isOrchStep) {
                val cwd = thread?.optString("cwd").orEmpty().ifBlank { params.optString("cwd") }.trim()
                if (cwd.isNotBlank() && tid !in threadWorkspaces) {
                    threadWorkspaces = threadWorkspaces + (tid to cwd)
                }
            }
        }
    }
    if (event == "item/started" || event == "item/completed") {
        recordSubagentIdsFromItemImpl(params.optJSONObject("item"))
    }
    if (params.optBoolean("is_subagent", false) || params.optBoolean("subagent", false)) {
        extractEventThreadId(params).takeIf { it.isNotBlank() }?.let(::rememberSubagentIdImpl)
    }
    if (event == "plan/resolved") {
        params.optString("plan_key").takeIf { it.isNotBlank() }?.let { handledPlans = appendBoundedSet(handledPlans, it) }
    }
    if (event == "thread/options/updated") {
        if ((sessionCapabilities.sessionOptions || sessionCapabilities.sessionModes) && ownsAntigravityOptionsImpl(params.optString("thread_id"))) {
            readAntigravityOptionsSnapshot(params)?.let(::applyAntigravityOptionsSnapshotImpl)
        }
        return
    }
    if (event == "thread/name/updated" && !isOrchStep) {
        rememberThreadTitleImpl(params.optString("threadId"), params.opt("threadName"))
    }
    orchestratorState.onEvent(event, params)
    checkpointState.onEvent(event, params)
    if (sessionCapabilities.goals && params.optString("threadId") == selected && ownedThread == selected) {
        when (event) {
            "thread/goal/updated" -> runCatching { readNativeGoal(params) }.getOrNull()?.let {
                goal = it; goalRevision++; goalUncertain = false; goalError = ""
            }
            "thread/goal/cleared" -> {
                goal = null; goalRevision++; goalUncertain = false; goalError = ""
            }
        }
    }
    val liveContextSupported = sessionCapabilities.contextUsage || sessionCapabilities.liveTokenUsage
    if (event == "thread/tokenUsage/updated" && liveContextSupported &&
        params.optString("threadId") == selected && ownedThread == selected &&
        params.has("tokenUsage")) {
        val previous = sessionStatus ?: SessionStatus(workspace = selectedWorkspace)
        applyTokenUsageUpdate(previous, params)?.let { (updated, bumpsContext) ->
            sessionStatus = updated
            if (bumpsContext) contextRevision++
        }
    }
    val agentEventThread = extractEventThreadId(params)
    if (agentEventThread.isNotBlank() && agentEventThread == agentConversation.agent?.id) {
        agentConversation.event(event, params)
        val agentId = agentConversation.agent?.id.orEmpty()
        if ((event == "turn/started" || event == "turn/completed") &&
            (agentConversation.error || agentConversation.messages.isEmpty() ||
                (event == "turn/completed" && (agentConversation.agent?.openable == true || legacyIsSubagentThreadId(agentId))))) {
            loadAgentHistoryImpl()
        }
    }
    if ((backendCapabilities.sessionStatus || sessionCapabilities.sessionStatus) && event == "account/rateLimits/updated") {
        params.optJSONObject("rateLimits")?.let { limits ->
            val limitId = limits.optString("limitId")
            val matchesActive = limitId == sessionAgent || (sessionAgent == CODEX_AGENT && limitId.isBlank())
            if (matchesActive || usageLimitWarning(limits).isNotBlank()) {
                quotaRevision++
                quotaSnapshot = if (matchesActive) mergeRateLimitSnapshot(quotaSnapshot, limits) else limits
            }
            if (matchesActive && selected.isNotBlank() && ownedThread == selected) {
                sessionStatus = (sessionStatus ?: SessionStatus(workspace = selectedWorkspace)).mergeRateLimits(limits)
            }
        }
    }
    if (!isOrchStep && (event == "error" || event == "turn/completed") &&
        (params.optString("threadId") == selected || (event == "error" && params.optString("threadId").isBlank()))) {
        val notice = eventTurnNotice(params)
        if (notice != null && !notice.retrying && notice.category in listOf("usage_limit_exceeded", "rate_limit_exceeded", "session_budget_exceeded")) {
            quotaFailure = notice.message
        } else if (event == "turn/completed" && params.optJSONObject("turn")?.optString("status") == "completed") {
            quotaFailure = ""
        }
    }
    if ((backendCapabilities.sessionStatus || backendCapabilities.planMode || backendCapabilities.permissionProfiles ||
            sessionCapabilities.sessionStatus || sessionCapabilities.planMode) &&
        event == "thread/settings/updated" && params.optString("threadId") == selected && ownedThread == selected) {
        val previous = sessionStatus ?: SessionStatus(workspace = selectedWorkspace)
        val update = parseThreadSettingsEvent(params, previous, sessionCapabilities) ?: return
        sessionStatus = update.status
        settingsRevision++
        if (update.reportedModel.isNotBlank()) {
            modelRevision++
            if (sessionCapabilities.turnModelOverride && sessionCapabilities.providerModelDisambiguation) {
                syncReportedRuntimeModelImpl(selected, sessionAgent, update.reportedModel, if (update.hasEffort) update.nextEffort else "")
            }
        }
        if (update.validReportedMode) modeUncertain = false
        sessionStatusError = ""
    }
    if (!isOrchStep) {
        val before = messages
        sessions.event(event, params)
        // Streaming prefixes stay in SessionState; only snapshot/terminal/navigation boundaries encode history.
        if (messages !== before) {
            if (event.endsWith("Delta") || event.endsWith("/delta")) historyCache.invalidateRevision(selected)
            else cacheVisibleHistoryImpl()
        }
        if (event in listOf("thread/status/changed", "thread/closed")) {
            val obsId = extractEventThreadId(params)
            if (obsId !in knownSubagentIds && !isSubagentThreadMetadataImpl(params)) observeImpl(obsId)
        }
    }
    val eventThreadId = extractEventThreadId(params)
    if (!isOrchStep && (event == "turn/started" || event == "turn/completed") &&
        eventThreadId.isNotBlank() && eventThreadId !in knownSubagentIds &&
        backendCapabilities.runtimeRouting && eventThreadId in threads) {
        sharedThreadPages.touch(eventThreadId, System.currentTimeMillis())
        threads = sharedThreadPages.ids
    }
    val turnCompletedThread = eventThreadId
    val turnCompletedTurnId = params.optJSONObject("turn")?.optString("id").orEmpty()
    val resolvedDecisionId = if (event == "decision/resolved") params.optString("decision_id") else ""
    val resolvedDecisionThread = if (resolvedDecisionId.isNotBlank()) {
        params.optString("thread_id").ifBlank { params.optString("threadId") }
            .ifBlank { decisions.firstOrNull { it.optString("decision_id") == resolvedDecisionId }?.optString("thread_id").orEmpty() }
    } else ""
    decisions = updatePendingDecisions(decisions, event, params)
    if (event == "decision/requested" &&
        !isOrchStep &&
        eventThreadId.isNotBlank() &&
        eventThreadId !in knownSubagentIds &&
        !isSubagentThreadMetadataImpl(params) &&
        !legacyIsSubagentThreadId(eventThreadId) &&
        eventThreadId != selected &&
        eventThreadId != pendingSelectedThread
    ) {
        unreadThreads = unreadThreads + eventThreadId
    }
    if (event == "turn/completed") {
        if (!isOrchStep) {
            val turnWs = params.optJSONObject("notification_context")?.optString("workspace").orEmpty().trim()
            if (turnCompletedThread.isNotBlank() && turnCompletedThread !in knownSubagentIds && turnWs.isNotBlank() && turnCompletedThread !in threadWorkspaces) {
                threadWorkspaces = threadWorkspaces + (turnCompletedThread to turnWs)
            }
            if (turnCompletedThread != selected) {
                if (turnCompletedThread.isNotBlank() &&
                    turnCompletedThread !in knownSubagentIds &&
                    !isSubagentThreadMetadataImpl(params) &&
                    !legacyIsSubagentThreadId(turnCompletedThread)
                ) {
                    if (turnCompletedThread != pendingSelectedThread) {
                        unreadThreads = unreadThreads + turnCompletedThread
                    }
                    observeImpl(turnCompletedThread)
                }
            } else {
                refreshSessionStatusImpl(force = false, silent = true)
                if (sessionCapabilities.workspaceGit && gitState.status != null) {
                    gitState.onWorkspaceMutatedExternally()
                }
                val turnStatus = params.optJSONObject("turn")?.optString("status").orEmpty()
                if (sessionCapabilities.previewTunnel && (turnStatus.isEmpty() || turnStatus == "completed")) {
                    if (previewState.activeTunnel != null) {
                        previewState.codeUpdated = true
                    }
                    previewState.schedulePostTurnProbe()
                }
            }
        }
        decisions = decisions.filterNot {
            turnCompletedThread.isNotBlank() &&
                it.optString("thread_id") == turnCompletedThread &&
                it.optString("turn_id") == turnCompletedTurnId
        }
    }
    notificationRouter.routeLocalNotifications(
        event = event,
        params = params,
        turnCompletedThread = turnCompletedThread,
        turnCompletedTurnId = turnCompletedTurnId,
        resolvedDecisionId = resolvedDecisionId,
        resolvedDecisionThread = resolvedDecisionThread,
        isOrchStep = isOrchStep,
    )
    if (event in setOf(
            "turn/started",
            "turn/completed",
            "thread/name/updated",
            "thread/status/changed",
            "thread/closed",
            "decision/requested",
            "decision/resolved",
        ) ||
        busy != prevBusy ||
        stopping != prevStopping ||
        executionPhase != prevPhase ||
        activeSubagentsCount != prevSubagents ||
        selected != prevSelected ||
        titles[selected] != prevTitle ||
        runningThreads !== prevRunning ||
        historyLoading != prevHistoryLoading
    ) {
        refreshLiveConnectionNotification()
    }
    if (!getApplication<ModexApplication>().appInForeground && connected &&
        event in setOf("turn/started", "turn/completed", "decision/requested", "decision/resolved", "orchestrator/run/updated")
    ) {
        scheduleBackgroundIdleSleepImpl()
    }
}

internal fun ModexViewModel.cancelExternalThreadsRefreshImpl() {
    threadsUpdatedRefreshJob?.cancel()
    threadsUpdatedRefreshJob = null
    pendingThreadsUpdatedRefresh = false
}

internal fun ModexViewModel.scheduleExternalThreadsRefreshImpl() {
    if (!connected) return
    threadsUpdatedRefreshJob?.cancel()
    threadsUpdatedRefreshJob = viewModelScope.launch {
        delay(250L)
        if (!connected) return@launch
        if (threadListLoading) {
            pendingThreadsUpdatedRefresh = true
            return@launch
        }
        refreshThreadsImpl(clearExisting = false)
    }
}

internal fun ModexViewModel.consumePendingExternalThreadsRefreshImpl() {
    if (pendingThreadsUpdatedRefresh && connected && !threadListLoading) {
        pendingThreadsUpdatedRefresh = false
        refreshThreadsImpl(clearExisting = false)
    }
}

internal fun ModexViewModel.pruneDeletedThreadsLocallyImpl(
    deletedThreads: Set<String>,
    deletedProjectId: String? = null,
    notifyIfSelected: String? = null,
) {
    val pid = deletedProjectId?.trim().orEmpty()
    if (pid.isNotEmpty()) {
        projects = projects.filterNot { it.id == pid }
        projectMembership = projectMembership.filterValues { it != pid }
        val prunedExpanded = expandedProjects.filterNot { it == pid }
        if (prunedExpanded != expandedProjects) {
            expandedProjects = prunedExpanded
            schedulePersistImpl(urgent = false)
        }
    }
    if (deletedThreads.isEmpty()) return
    val wasSelected = selected in deletedThreads
    // Leave the active session BEFORE sessions.remove(tid) clears `selected`,
    // otherwise ownedThread/sessionStatus/goal/checkpoints/references leak.
    if (wasSelected) leaveSessionImpl()
    if (wasSelected && !notifyIfSelected.isNullOrBlank()) {
        error = notifyIfSelected
    }
    val bookmarks = (getApplication<Application>() as? ModexApplication)?.messageBookmarks
    deletedThreads.forEach { tid ->
        sharedThreadPages.remove(tid)
        historyCache.remove(tid)
        sessions.remove(tid)
        bookmarks?.pruneThread(storageName, tid)
        promptDrafts.update(tid, PromptDraft())
        attachments.clearThread(tid)
        antigravityTitleEventRequests.remove(tid)
    }
    clearFollowUpsFor(deletedThreads)
    threads = threads.filterNot { it in deletedThreads }
    pinnedThreads = prunePinnedThreads(pinnedThreads, deletedThreads)
    unreadThreads = pruneUnreadThreads(unreadThreads, deletedThreads)
    recentVisitedThreads = recentVisitedThreads.filterNot { it in deletedThreads }
    if (lastThread in deletedThreads) lastThread = ""
    if (reconnectThread in deletedThreads) reconnectThread = ""
    if (pendingSelectedThread in deletedThreads) pendingSelectedThread = ""
    if (takeoverThread in deletedThreads) takeoverThread = ""
    decisions = decisions.filterNot { it.optString("thread_id") in deletedThreads }
    modelChoices = modelChoices - deletedThreads
    threadWorkspaces = threadWorkspaces - deletedThreads
    threadAgents = threadAgents - deletedThreads
    titles = titles - deletedThreads
    projectMembership = projectMembership - deletedThreads
    schedulePersistImpl(urgent = false)
    refreshLiveConnectionNotification()
}

internal fun ModexViewModel.handleThreadsUpdatedEventImpl(params: JSONObject) {
    val ev = parseThreadsUpdatedEvent(params) ?: return
    when (ev.action) {
        "renamed" -> {
            if (ev.threadId.isNotBlank() && ev.title.isNotBlank()) {
                if (ev.threadId !in threadAgents && ev.agent.isNotBlank()) {
                    threadAgents = threadAgents + (ev.threadId to ev.agent)
                }
                rememberThreadTitleImpl(ev.threadId, ev.title)
                if (ev.threadId == selected) refreshLiveConnectionNotification()
            }
            if (ev.threadId.isNotBlank() && ev.threadId !in threads && !archived) {
                scheduleExternalThreadsRefreshImpl()
            }
        }
        "deleted" -> {
            if (ev.threadId.isNotBlank()) {
                val localOp = ev.threadId in actionThreads
                pruneDeletedThreadsLocallyImpl(
                    setOf(ev.threadId),
                    notifyIfSelected = if (!localOp) "This conversation was deleted from another client." else null,
                )
            }
            scheduleExternalThreadsRefreshImpl()
        }
        "archived" -> {
            if (ev.threadId.isNotBlank()) {
                val localOp = ev.threadId in actionThreads
                if (!archived) {
                    sharedThreadPages.remove(ev.threadId)
                    threads = threads - ev.threadId
                }
                if (ev.threadId == selected && !localOp) {
                    leaveSessionImpl()
                    error = "This conversation was archived from another client."
                }
            }
            scheduleExternalThreadsRefreshImpl()
        }
        "project_deleted" -> {
            val localOp = ev.projectId.isNotBlank() && ev.projectId in actionProjects
            pruneDeletedThreadsLocallyImpl(
                ev.deletedThreads,
                deletedProjectId = ev.projectId,
                notifyIfSelected = if (!localOp) "This project was deleted from another client." else null,
            )
            scheduleExternalThreadsRefreshImpl()
        }
        "started", "forked" -> {
            if (ev.threadId.isNotBlank() && ev.threadId !in knownSubagentIds &&
                !legacyIsSubagentThreadId(ev.threadId) &&
                !isSubagentThreadMetadataImpl(params) && !orchestratorState.isStepThread(ev.threadId, false)) {
                val resolvedAgent = ev.agent.ifBlank { threadAgents[ev.threadId] ?: threadAgent(JSONObject().put("id", ev.threadId)) }
                if (ev.workspace.isNotBlank()) threadWorkspaces = threadWorkspaces + (ev.threadId to ev.workspace)
                if (ev.projectId.isNotBlank()) projectMembership = projectMembership + (ev.threadId to ev.projectId)
                if (resolvedAgent.isNotBlank()) threadAgents = threadAgents + (ev.threadId to resolvedAgent)
                if (!archived) {
                    if (backendCapabilities.runtimeRouting) {
                        sharedThreadPages.prepend(resolvedAgent, ev.threadId, System.currentTimeMillis())
                        threads = sharedThreadPages.ids
                    } else {
                        threads = (listOf(ev.threadId) + threads).distinct()
                    }
                }
            }
            scheduleExternalThreadsRefreshImpl()
        }
        else -> scheduleExternalThreadsRefreshImpl()
    }
}
