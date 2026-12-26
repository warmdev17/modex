package dev.modex

import org.json.JSONObject

internal class ViewModelNotificationRouter(
    private val appProvider: () -> ModexApplication,
    private val storageName: String,
    private val isConnected: () -> Boolean,
    private val savedConnection: () -> Connection?,
    private val selectedThread: () -> String,
    private val selectedWorkspace: () -> String,
    private val attachSynced: () -> Boolean,
    private val backendCapabilities: () -> BackendCapabilities,
    private val chatAgents: () -> List<ChatAgent>,
    private val sessionAgent: () -> String,
    private val sessionModel: () -> String,
    private val sessionEffort: () -> String,
    private val ownedThread: () -> String,
    private val isBusy: () -> Boolean,
    private val isStopping: () -> Boolean,
    private val activeTurnId: () -> String,
    private val runningThreads: () -> Set<String>,
    private val threadAgents: () -> Map<String, String>,
    private val threadWorkspaces: () -> Map<String, String>,
    private val titles: () -> Map<String, String>,
    private val modelChoices: () -> Map<String, ModelChoice>,
    private val handledPlans: () -> Set<String>,
    private val answeringDecisionIds: () -> Set<String>,
    private val onAddAnsweringDecisionId: (String) -> Unit,
    private val hasPendingDecisionRequest: (String) -> Boolean,
    private val sessionExecutionFor: (String) -> ThreadExecution?,
    private val markSessionSent: (ChatEntry) -> Unit,
    private val setPlanSending: (Boolean) -> Unit,
    private val queueAnswerRequest: (Long, String) -> Unit,
    private val knownSubagentIds: () -> Set<String>,
    private val orchestratorState: () -> OrchestratorStateHolder,
    private val onRequest: (method: String, params: JSONObject, tag: String, capabilities: BackendCapabilities?) -> Long?,
) {
    val callbacks = NotificationCallbackTracker()

    fun failAll(reason: String = "Connection closed") {
        callbacks.failAll(reason)
    }

    fun hostKey(): String = savedConnection()?.relayHostId?.takeIf { it.isNotBlank() } ?: storageName

    fun hostDisplayName(): String {
        val conn = savedConnection()
        return appProvider().connections.hostDisplayName(storageName, conn?.relayHostId.orEmpty(), conn?.host.orEmpty())
    }

    fun dispatchDecision(decisionId: String, result: JSONObject, callback: (Boolean, String) -> Unit) {
        val id = decisionId.trim()
        if (!isConnected() || id.isBlank() || id in answeringDecisionIds() || hasPendingDecisionRequest(id)) {
            callback(false, "Unavailable")
            return
        }
        val reqId = onRequest("decision/respond", JSONObject().put("decision_id", id).put("result", result), id, null)
        if (reqId == null) {
            callback(false, "Unsupported")
            return
        }
        onAddAnsweringDecisionId(id)
        callbacks.register(reqId, callback)
    }

    fun dispatchPlan(
        threadId: String,
        turnId: String,
        itemId: String,
        workspace: String,
        action: String,
        agent: String,
        callback: (Boolean, String) -> Unit,
    ) {
        val cleanThread = threadId.trim()
        val cleanItem = itemId.trim()
        val planKeyStr = "$turnId:$cleanItem"
        if (!isConnected() || cleanThread.isBlank() || cleanItem.isBlank() ||
            action !in setOf("implement", "fresh", "stay") || planKeyStr in handledPlans()
        ) {
            callback(false, "Unavailable")
            return
        }
        val capsBackend = backendCapabilities()
        val selected = selectedThread()
        val targetAgent = agent.ifBlank {
            threadAgents()[cleanThread] ?: if (cleanThread == selected) sessionAgent() else threadAgent(JSONObject().put("id", cleanThread))
        }
        val caps = runtimeCapabilities(capsBackend, chatAgents(), targetAgent)
        if (!caps.planMode && !caps.sessionModes) {
            callback(false, "Plan unsupported")
            return
        }
        val resolvedWs = workspace.ifBlank { threadWorkspaces()[cleanThread].orEmpty() }
            .ifBlank { if (cleanThread == selected) selectedWorkspace() else "" }
        val params = JSONObject()
            .put("thread_id", cleanThread)
            .put("turn_id", turnId)
            .put("item_id", cleanItem)
            .put("action", action)
        if (cleanThread == selected && caps.turnModelOverride && sessionModel().isNotBlank()) {
            params.put("model", sessionModel())
        }
        if (cleanThread == selected && caps.turnModelOverride && sessionEffort().isNotBlank()) {
            params.put("effort", sessionEffort())
        }
        val reqId = onRequest("plans/respond", withWorkspace(params, resolvedWs), planKeyStr, caps)
        if (reqId == null) {
            callback(false, "Unsupported")
            return
        }
        if (cleanThread == selected) setPlanSending(true)
        callbacks.register(reqId, callback)
    }

    fun dispatchReply(
        threadId: String,
        text: String,
        workspace: String,
        agent: String,
        queuedCardJson: String?,
        queuedQuestionId: String,
        callback: (Boolean, String) -> Unit,
    ) {
        val cleanThread = threadId.trim()
        if (!isConnected() || cleanThread.isBlank()) {
            callback(false, "Unavailable")
            return
        }
        val selected = selectedThread()
        val targetAgent = agent.ifBlank {
            threadAgents()[cleanThread] ?: if (cleanThread == selected) sessionAgent() else threadAgent(JSONObject().put("id", cleanThread))
        }
        val caps = runtimeCapabilities(backendCapabilities(), chatAgents(), targetAgent)
        val exec = sessionExecutionFor(cleanThread)
        val isTargetBusy = (cleanThread == selected && isBusy()) || exec != null || cleanThread in runningThreads()
        val isTargetStopping = cleanThread == selected && isStopping()
        val targetTurnId = if (cleanThread == selected) activeTurnId() else exec?.turnId.orEmpty()
        val planResult = planNotificationReplyDispatch(
            threadId = cleanThread,
            text = text,
            queuedCardJson = queuedCardJson,
            queuedQuestionId = queuedQuestionId,
            caps = caps,
            isTargetBusy = isTargetBusy,
            isTargetStopping = isTargetStopping,
            targetActiveTurnId = targetTurnId,
            isForegroundOwned = cleanThread == selected && ownedThread() == cleanThread,
            modelChoice = modelChoices()[cleanThread],
        )
        val plan = when (planResult) {
            is NotificationReplyPlanResult.Rejected -> {
                callback(false, planResult.reason)
                return
            }
            is NotificationReplyPlanResult.Ready -> planResult.plan
        }
        val resolvedWs = workspace.ifBlank { threadWorkspaces()[cleanThread].orEmpty() }
            .ifBlank { if (cleanThread == selected) selectedWorkspace() else "" }
        val reqId = onRequest(plan.method, withWorkspace(plan.params, resolvedWs), cleanThread, caps)
        if (reqId == null) {
            callback(false, "Send failed")
            return
        }
        if (plan.queuedDecisionId.isNotBlank()) {
            queueAnswerRequest(reqId, plan.queuedDecisionId)
            onAddAnsweringDecisionId(plan.queuedDecisionId)
        } else if (plan.shouldMarkForegroundSent) {
            markSessionSent(ChatEntry(role = "You", text = plan.outboundText))
        }
        callbacks.register(reqId, callback)
    }

    fun routeLocalNotifications(
        event: String,
        params: JSONObject,
        turnCompletedThread: String,
        turnCompletedTurnId: String,
        resolvedDecisionId: String,
        resolvedDecisionThread: String,
        isOrchStep: Boolean = false,
    ) {
        val app = appProvider()
        val key = hostKey()
        val display = hostDisplayName()
        val subagents = knownSubagentIds()
        val orch = orchestratorState()
        val runs = orch.orchestratorRuns
        val backend = backendCapabilities().backend
        val tAgents = threadAgents()
        val tTitles = titles()
        val tWorkspaces = threadWorkspaces()

        when (event) {
            "decision/required" -> {
                val threadId = params.optString("thread_id").ifBlank { params.optString("threadId") }.trim()
                if (threadId in subagents) return
                val suppressReplay = params.optBoolean("_modex_snapshot", false) || !attachSynced()
                val orchRun = orchestratorRunForStepThread(runs, threadId)
                val stepFlag = isOrchStep || orch.isStepThread(threadId, params.optBoolean("is_orch_step", false))
                if (orchRun != null) {
                    val stepAgent = orchRun.steps.firstOrNull { it.threadId == threadId }?.agent.orEmpty()
                    val agent = stepAgent.ifBlank { tAgents[threadId] ?: inferAgentFromThreadId(threadId, backend) }
                    val suppress = orch.orchestratorPaneVisible &&
                        orch.activeOrchestratorRunId == orchRun.id &&
                        app.foregroundActivityResumed &&
                        app.currentForegroundHostId == storageName
                    app.notifier.onLocalDecisionRequired(
                        profileId = storageName,
                        hostKey = key,
                        hostName = display,
                        params = params,
                        agent = agent,
                        title = tTitles[threadId].orEmpty(),
                        navThreadId = orchestratorRunNavThreadId(orchRun.id),
                        navTitle = orchRun.title.ifBlank { orchRun.goal },
                        suppressIfForeground = suppress,
                        suppressReplay = suppressReplay,
                    )
                } else if (stepFlag) {
                    val fallbackRun = runs.firstOrNull { it.id == orch.activeOrchestratorRunId && !it.isTerminal }
                        ?: runs.singleOrNull { !it.isTerminal }
                        ?: return
                    val agent = tAgents[threadId] ?: inferAgentFromThreadId(threadId, backend)
                    val suppress = orch.orchestratorPaneVisible &&
                        orch.activeOrchestratorRunId == fallbackRun.id &&
                        app.foregroundActivityResumed &&
                        app.currentForegroundHostId == storageName
                    app.notifier.onLocalDecisionRequired(
                        profileId = storageName,
                        hostKey = key,
                        hostName = display,
                        params = params,
                        agent = agent,
                        title = tTitles[threadId].orEmpty(),
                        navThreadId = orchestratorRunNavThreadId(fallbackRun.id),
                        navTitle = fallbackRun.title.ifBlank { fallbackRun.goal },
                        suppressIfForeground = suppress,
                        suppressReplay = suppressReplay,
                    )
                } else {
                    val agent = tAgents[threadId] ?: inferAgentFromThreadId(threadId, backend)
                    app.notifier.onLocalDecisionRequired(
                        profileId = storageName,
                        hostKey = key,
                        hostName = display,
                        params = params,
                        agent = agent,
                        title = tTitles[threadId].orEmpty(),
                        suppressReplay = suppressReplay,
                    )
                }
            }
            "decision/resolved" -> {
                app.notifier.onLocalDecisionResolved(key, resolvedDecisionId, resolvedDecisionThread)
            }
            "plan/resolved" -> {
                val planThread = params.optString("source_thread_id")
                    .ifBlank { params.optString("thread_id") }
                    .ifBlank { params.optString("threadId") }
                app.notifier.onLocalPlanResolved(key, planThread)
            }
            "turn/completed" -> {
                app.notifier.cancelTurnDecisions(key, turnCompletedThread, turnCompletedTurnId)
                if (turnCompletedThread in subagents || isOrchStep || orch.isStepThread(turnCompletedThread)) return
                if (attachSynced()) {
                    val agent = tAgents[turnCompletedThread] ?: inferAgentFromThreadId(turnCompletedThread, backend)
                    app.notifier.onLocalTurnCompleted(
                        storageName, key, display, params, agent,
                        tTitles[turnCompletedThread].orEmpty(),
                        fallbackWorkspace = tWorkspaces[turnCompletedThread].orEmpty(),
                    )
                }
            }
            "error" -> if (attachSynced()) {
                val threadId = extractEventThreadId(params)
                if (threadId in subagents || isOrchStep || orch.isStepThread(threadId)) return
                val agent = tAgents[threadId] ?: inferAgentFromThreadId(threadId, backend)
                app.notifier.onLocalTurnError(storageName, key, display, params, agent, tTitles[threadId].orEmpty())
            }
        }
    }
}
