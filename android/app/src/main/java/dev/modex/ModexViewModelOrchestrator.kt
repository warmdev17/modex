package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject

internal data class AccountOrchestratorRequest(
    val method: String,
    val connectionGeneration: Long,
    val revision: Long,
    val agent: String = "",
    val accountId: String = "",
    val runId: String = "",
    val onSuccess: (() -> Unit)? = null,
    val fromPreviewAnnotation: Boolean = false,
)

internal class OrchestratorStateHolder(
    private val isConnected: () -> Boolean,
    private val backendCapabilities: () -> BackendCapabilities,
    private val selectedThread: () -> String,
    private val selectedWorkspace: () -> String,
    private val sessionAgent: () -> String,
    private val onRequest: (method: String, params: JSONObject, tag: String) -> Long?,
    private val onPruneSessionThreads: (Set<String>) -> Unit,
    private val onLeaveSessionOnAccountSwitch: () -> Unit,
    private val onRefreshThreadsAfterAccountSwitch: () -> Unit,
    private val onResetCatalogueCache: (clearVisible: Boolean) -> Unit,
    private val onRefreshAgentsCatalogue: () -> Unit,
    private val onLoadRoleModels: (agent: String, workspace: String) -> Unit,
    private val onBindOrchestratorScope: (runId: String) -> Unit,
    private val onClearPreviewRunId: () -> Unit,
    private val onClearCheckpointRunId: () -> Unit,
    private val onFailPreviewAnnotation: (String) -> Unit,
    private val onMarkPreviewAnnotationSent: () -> Unit,
    private val onOrchestratorRunUpdatedEvent: (updated: OrchestratorRun, prevRun: OrchestratorRun?) -> Unit,
) {
    var connectionGeneration = 0L
        private set
    private var accountsRevision = 0L
    private var orchestratorRevision = 0L
    private var orchestratorRunRevision = 0L
    private val requests = mutableMapOf<Long, AccountOrchestratorRequest>()
    private val knownOrchStepThreadIds = LinkedHashSet<String>()

    var agentAccounts by mutableStateOf<List<AgentAccountSummary>>(emptyList())
        private set
    var agentAccountsLoading by mutableStateOf(false)
        private set
    var agentAccountsError by mutableStateOf("")
        private set
    var accountMutatingAgent by mutableStateOf("")
        private set
    var accountLoginPrompt by mutableStateOf<AccountLoginPrompt?>(null)
        private set
    var orchestratorConfig by mutableStateOf<OrchestratorConfigState?>(null)
        private set
    var orchestratorLoading by mutableStateOf(false)
        private set
    var orchestratorSaving by mutableStateOf(false)
        private set
    var orchestratorError by mutableStateOf("")
        private set
    var orchestratorRuns by mutableStateOf<List<OrchestratorRun>>(emptyList())
        private set
    var activeOrchestratorRunId by mutableStateOf("")
        private set
    var orchestratorRunLoading by mutableStateOf(false)
        private set
    var orchestratorRunActionBusy by mutableStateOf(false)
    var orchestratorRunError by mutableStateOf("")
    var openOrchestratorPaneNonce by mutableIntStateOf(0)
        private set
    var pendingOrchestratorPaneOpen by mutableStateOf(false)
        private set
    var orchestratorPaneVisible by mutableStateOf(false)
        private set
    var orchestratorRoleModels by mutableStateOf(emptyList<ModelOption>())
    var orchestratorRoleModelsStatus by mutableStateOf("")
    var orchestratorRoleModelsScope by mutableStateOf<RuntimeScope?>(null)
    var orchestratorRoleModelsLoading by mutableStateOf(false)

    fun takeRequest(id: Long): AccountOrchestratorRequest? = requests.remove(id)

    fun clearKnownStepIds() {
        knownOrchStepThreadIds.clear()
    }

    fun rememberStepThreadId(id: String) {
        val clean = id.trim()
        if (clean.isEmpty()) return
        if (clean in knownOrchStepThreadIds) {
            knownOrchStepThreadIds.remove(clean)
        } else if (knownOrchStepThreadIds.size >= 512) {
            val it = knownOrchStepThreadIds.iterator()
            if (it.hasNext()) {
                it.next()
                it.remove()
            }
        }
        knownOrchStepThreadIds.add(clean)
    }

    fun recordRunStepThreadIds(runs: List<OrchestratorRun>) {
        val stepIds = runs.flatMap { it.stepThreadIds }.toSet()
        if (stepIds.isEmpty()) return
        stepIds.forEach(::rememberStepThreadId)
        onPruneSessionThreads(stepIds)
    }

    fun isStepThread(threadId: String, explicitFlag: Boolean = false): Boolean =
        isOrchestratorStepThread(threadId, knownOrchStepThreadIds, orchestratorRuns, explicitFlag)

    fun allKnownStepThreadIds(): Set<String> =
        knownOrchStepThreadIds + orchestratorRuns.flatMap { it.stepThreadIds }

    fun navTargetForStepThread(threadId: String): Pair<String, String>? {
        val run = orchestratorRunForStepThread(orchestratorRuns, threadId) ?: return null
        return orchestratorRunNavThreadId(run.id) to run.title.ifBlank { run.goal }
    }

    fun invalidatePendingRequests() {
        requests.clear()
        agentAccountsLoading = false
        accountMutatingAgent = ""
        orchestratorLoading = false
        orchestratorSaving = false
        orchestratorRunLoading = false
        orchestratorRunActionBusy = false
    }

    fun resetState(preserveActiveRun: Boolean = false) {
        connectionGeneration++
        accountsRevision++
        orchestratorRevision++
        orchestratorRunRevision++
        requests.clear()
        agentAccounts = emptyList()
        agentAccountsLoading = false
        agentAccountsError = ""
        accountMutatingAgent = ""
        accountLoginPrompt = null
        orchestratorConfig = null
        orchestratorLoading = false
        orchestratorSaving = false
        orchestratorError = ""
        if (!preserveActiveRun) {
            orchestratorRuns = emptyList()
            activeOrchestratorRunId = ""
            onClearPreviewRunId()
            onClearCheckpointRunId()
            pendingOrchestratorPaneOpen = false
            knownOrchStepThreadIds.clear()
        } else {
            val retainedSteps = orchestratorRuns.flatMap { it.stepThreadIds }.toSet()
            knownOrchStepThreadIds.clear()
            retainedSteps.forEach(::rememberStepThreadId)
        }
        orchestratorRunLoading = false
        orchestratorRunActionBusy = false
        orchestratorRunError = ""
    }

    fun refreshAgentAccounts(refresh: Boolean = false) {
        if (!isConnected() || !backendCapabilities().agentAccounts) return
        val rev = ++accountsRevision
        agentAccountsLoading = true
        agentAccountsError = ""
        val params = JSONObject().put("refresh", refresh)
        val ws = selectedWorkspace()
        if (ws.isNotBlank()) params.put("workspace", ws)
        onRequest("accounts/list", params, "")?.let {
            requests[it] = AccountOrchestratorRequest("accounts/list", connectionGeneration, rev)
        } ?: run { agentAccountsLoading = false }
    }

    fun createAgentAccount(agent: String, label: String) {
        val cleanAgent = agent.trim()
        val cleanLabel = label.trim()
        if (!isConnected() || !backendCapabilities().agentAccounts || !validRuntimeId(cleanAgent) ||
            cleanLabel.isEmpty() || accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent).put("label", cleanLabel)
        onRequest("accounts/create", params, cleanAgent)?.let {
            requests[it] = AccountOrchestratorRequest("accounts/create", connectionGeneration, rev, agent = cleanAgent)
        } ?: run { accountMutatingAgent = "" }
    }

    fun switchAgentAccount(agent: String, accountId: String, integration: String = "") {
        val cleanAgent = agent.trim()
        val cleanAccount = accountId.trim()
        if (!isConnected() || !backendCapabilities().agentAccounts || !validRuntimeId(cleanAgent) ||
            accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent).put("account_id", cleanAccount)
        if (integration.isNotBlank()) params.put("integration", integration.trim())
        onRequest("accounts/switch", params, cleanAgent)?.let {
            requests[it] = AccountOrchestratorRequest("accounts/switch", connectionGeneration, rev, agent = cleanAgent, accountId = cleanAccount)
        } ?: run { accountMutatingAgent = "" }
    }

    fun deleteAgentAccount(agent: String, accountId: String) {
        val cleanAgent = agent.trim()
        val cleanAccount = accountId.trim()
        if (!isConnected() || !backendCapabilities().agentAccounts || !validRuntimeId(cleanAgent) ||
            cleanAccount.isEmpty() || accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent).put("account_id", cleanAccount)
        onRequest("accounts/delete", params, cleanAgent)?.let {
            requests[it] = AccountOrchestratorRequest("accounts/delete", connectionGeneration, rev, agent = cleanAgent, accountId = cleanAccount)
        } ?: run { accountMutatingAgent = "" }
    }

    fun startAgentAccountLogin(agent: String, accountId: String = "") {
        val cleanAgent = agent.trim()
        if (!isConnected() || !backendCapabilities().agentAccounts || !validRuntimeId(cleanAgent) ||
            accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent)
        if (accountId.isNotBlank()) params.put("account_id", accountId.trim())
        onRequest("accounts/login/start", params, cleanAgent)?.let {
            requests[it] = AccountOrchestratorRequest("accounts/login/start", connectionGeneration, rev, agent = cleanAgent, accountId = accountId.trim())
        } ?: run { accountMutatingAgent = "" }
    }

    fun cancelAgentAccountLogin() {
        val current = accountLoginPrompt
        accountLoginPrompt = null
        val loginId = current?.loginId.orEmpty().trim()
        if (!isConnected() || !backendCapabilities().agentAccounts || loginId.isEmpty() || current?.status != "pending") return
        val rev = accountsRevision
        onRequest("accounts/login/cancel", JSONObject().put("login_id", loginId), "")?.let {
            requests[it] = AccountOrchestratorRequest("accounts/login/cancel", connectionGeneration, rev)
        }
    }

    fun dismissAgentAccountLogin() {
        accountLoginPrompt = null
    }

    fun refreshConfig() {
        if (!isConnected() || !backendCapabilities().orchestratorConfig) return
        val rev = ++orchestratorRevision
        orchestratorLoading = true
        orchestratorError = ""
        val params = JSONObject()
        val ws = selectedWorkspace()
        if (ws.isNotBlank()) params.put("workspace", ws)
        onRequest("orchestrator/config/get", params, "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/config/get", connectionGeneration, rev)
        } ?: run { orchestratorLoading = false }
    }

    fun loadRoleModels(agent: String, workspace: String = selectedWorkspace()) {
        if (!isConnected()) return
        val caps = backendCapabilities()
        val fallback = defaultChatAgent(caps)
        val runtime = if (caps.agentDiscovery) agent.takeIf(::validRuntimeId) ?: fallback else fallback
        onLoadRoleModels(runtime, workspace)
    }

    fun saveConfig(
        roles: Map<String, OrchestratorRoleDraft>,
        worktreeIsolation: Boolean,
        requirePlanApproval: Boolean,
        requireDeployApproval: Boolean,
        reuseRoleThreads: Boolean = true,
        softTokenBudget: Long = 0L,
    ) {
        if (!isConnected() || !backendCapabilities().orchestratorConfig || orchestratorSaving) return
        val rev = ++orchestratorRevision
        orchestratorSaving = true
        orchestratorError = ""
        val params = encodeOrchestratorConfigSetParams(
            roles = roles,
            worktreeIsolation = worktreeIsolation,
            requirePlanApproval = requirePlanApproval,
            requireDeployApproval = requireDeployApproval,
            reuseRoleThreads = reuseRoleThreads,
            softTokenBudget = softTokenBudget,
            workspace = selectedWorkspace(),
        )
        onRequest("orchestrator/config/set", params, "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/config/set", connectionGeneration, rev)
        } ?: run { orchestratorSaving = false }
    }

    fun setViewingPane(visible: Boolean) {
        orchestratorPaneVisible = visible
    }

    fun consumePaneOpen() {
        pendingOrchestratorPaneOpen = false
    }

    fun clearRunError() {
        orchestratorRunError = ""
    }

    fun refreshRuns(workspace: String = "") {
        if (!isConnected() || !backendCapabilities().orchestratorRuns) return
        val rev = ++orchestratorRunRevision
        orchestratorRunLoading = true
        orchestratorRunError = ""
        val params = JSONObject()
        if (workspace.isNotBlank()) params.put("workspace", workspace.trim())
        onRequest("orchestrator/run/list", params, "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/list", connectionGeneration, rev)
        } ?: run { orchestratorRunLoading = false }
    }

    fun refreshRun(runId: String) {
        val cleanId = runId.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank()) return
        val rev = ++orchestratorRunRevision
        orchestratorRunLoading = true
        onRequest("orchestrator/run/get", JSONObject().put("run_id", cleanId), "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/get", connectionGeneration, rev)
        } ?: run { orchestratorRunLoading = false }
    }

    fun openRun(runId: String) {
        val cleanId = runId.trim()
        if (cleanId.isBlank()) return
        activeOrchestratorRunId = cleanId
        orchestratorRunError = ""
        onBindOrchestratorScope(cleanId)
        pendingOrchestratorPaneOpen = true
        openOrchestratorPaneNonce++
        if (isConnected() && backendCapabilities().orchestratorRuns) {
            refreshRun(cleanId)
        }
    }

    fun startRun(
        goal: String,
        workspace: String = "",
        projectId: String = "",
        sourceThreadId: String = "",
        planSummary: String = "",
        skipPlanner: Boolean = false,
        skipDeployer: Boolean = false,
        maxReviewRounds: Int = 3,
        onSuccess: () -> Unit = {},
    ) {
        if (!isConnected() || !backendCapabilities().orchestratorRuns || orchestratorRunActionBusy) return
        val cleanGoal = goal.trim()
        if (cleanGoal.isEmpty() && planSummary.isBlank()) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        val params = encodeOrchestratorStartParams(
            goal = cleanGoal,
            workspace = workspace,
            projectId = projectId,
            sourceThreadId = sourceThreadId,
            planSummary = planSummary,
            skipPlanner = skipPlanner,
            skipDeployer = skipDeployer,
            maxReviewRounds = maxReviewRounds,
        )
        onRequest("orchestrator/run/start", params, "")?.let {
            requests[it] = AccountOrchestratorRequest(
                method = "orchestrator/run/start",
                connectionGeneration = connectionGeneration,
                revision = rev,
                onSuccess = onSuccess,
            )
        } ?: run {
            orchestratorRunActionBusy = false
            orchestratorRunError = "Host disconnected. Reconnect and try again."
        }
    }

    fun approveGate(runId: String, action: String, feedback: String = "") {
        val cleanId = runId.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        val params = encodeOrchestratorApproveParams(cleanId, action, feedback)
        onRequest("orchestrator/run/approve", params, "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/approve", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun cancelRun(runId: String) {
        val cleanId = runId.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        onRequest("orchestrator/run/cancel", JSONObject().put("run_id", cleanId), "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/cancel", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun retryRun(runId: String) {
        val cleanId = runId.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        onRequest("orchestrator/run/retry", JSONObject().put("run_id", cleanId), "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/retry", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun sendFollowUp(
        runId: String,
        message: String,
        replan: Boolean = false,
        onSuccess: () -> Unit = {},
    ) {
        val cleanId = runId.trim()
        val cleanMessage = message.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank() || cleanMessage.isEmpty() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        val params = encodeOrchestratorFollowUpParams(cleanId, cleanMessage, replan)
        onRequest("orchestrator/run/followup", params, "")?.let {
            requests[it] = AccountOrchestratorRequest(
                method = "orchestrator/run/followup",
                connectionGeneration = connectionGeneration,
                revision = rev,
                onSuccess = onSuccess,
            )
        } ?: run {
            orchestratorRunActionBusy = false
            orchestratorRunError = "Host disconnected. Reconnect and try again."
        }
    }

    fun enqueuePreviewAnnotationFollowUp(params: JSONObject): Long? {
        val rev = ++orchestratorRunRevision
        val reqId = onRequest("orchestrator/run/followup", params, "") ?: return null
        requests[reqId] = AccountOrchestratorRequest(
            method = "orchestrator/run/followup",
            connectionGeneration = connectionGeneration,
            revision = rev,
            fromPreviewAnnotation = true,
        )
        return reqId
    }

    fun cleanupWorktree(runId: String) {
        val cleanId = runId.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        onRequest("orchestrator/run/cleanup", JSONObject().put("run_id", cleanId), "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/cleanup", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun deleteRun(runId: String) {
        val cleanId = runId.trim()
        if (!isConnected() || !backendCapabilities().orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        onRequest("orchestrator/run/delete", JSONObject().put("run_id", cleanId), "")?.let {
            requests[it] = AccountOrchestratorRequest("orchestrator/run/delete", connectionGeneration, rev, runId = cleanId)
        } ?: run { orchestratorRunActionBusy = false }
    }

    private fun removeDeletedRun(runId: String) {
        val cleanId = runId.trim()
        if (cleanId.isEmpty()) return
        orchestratorRuns = orchestratorRuns.filterNot { it.id == cleanId }
        if (activeOrchestratorRunId == cleanId) {
            activeOrchestratorRunId = ""
            orchestratorRunLoading = false
            onClearPreviewRunId()
            onClearCheckpointRunId()
        }
    }

    private fun upsertRun(run: OrchestratorRun) {
        val next = orchestratorRuns.toMutableList()
        val idx = next.indexOfFirst { it.id == run.id }
        if (idx >= 0) next[idx] = run else next.add(run)
        next.sortWith(compareByDescending<OrchestratorRun> { it.updatedAt }.thenByDescending { it.id })
        orchestratorRuns = next
        recordRunStepThreadIds(listOf(run))
    }

    private fun upsertAccountSummary(summary: AgentAccountSummary) {
        val existing = agentAccounts.indexOfFirst { it.agent == summary.agent }
        agentAccounts = if (existing >= 0) {
            agentAccounts.toMutableList().apply { set(existing, summary) }
        } else {
            agentAccounts + summary
        }
    }

    fun applyResponse(method: String, req: AccountOrchestratorRequest?, frame: JSONObject) {
        val active = req != null && isConnected() && req.connectionGeneration == connectionGeneration
        agentAccountsLoading = requests.values.any {
            it.connectionGeneration == connectionGeneration && it.method == "accounts/list" && it.revision == accountsRevision
        }
        accountMutatingAgent = requests.values.firstOrNull {
            it.connectionGeneration == connectionGeneration &&
                it.method in setOf("accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start")
        }?.agent.orEmpty()
        orchestratorLoading = requests.values.any {
            it.connectionGeneration == connectionGeneration && it.method == "orchestrator/config/get" && it.revision == orchestratorRevision
        }
        orchestratorSaving = requests.values.any {
            it.connectionGeneration == connectionGeneration && it.method == "orchestrator/config/set"
        }
        orchestratorRunLoading = requests.values.any {
            it.connectionGeneration == connectionGeneration &&
                it.method in setOf("orchestrator/run/list", "orchestrator/run/get") &&
                it.revision == orchestratorRunRevision
        }
        orchestratorRunActionBusy = requests.values.any {
            it.connectionGeneration == connectionGeneration &&
                it.method in setOf(
                    "orchestrator/run/start",
                    "orchestrator/run/approve",
                    "orchestrator/run/cancel",
                    "orchestrator/run/retry",
                    "orchestrator/run/followup",
                    "orchestrator/run/cleanup",
                    "orchestrator/run/delete",
                )
        }
        if (!active) return
        val rawErr = frame.optJSONObject("error")?.optString("message").orEmpty()
            .lineSequence().firstOrNull().orEmpty().trim().take(240)
        if (frame.has("error")) {
            val msg = if (isHostDrainingError(rawErr)) {
                explainHostRejection(method, rawErr)
            } else {
                rawErr.ifBlank { "Request could not be completed. Refresh and try again." }
            }
            if (req!!.fromPreviewAnnotation) {
                onFailPreviewAnnotation(msg)
                return
            }
            when {
                method.startsWith("orchestrator/run/") -> orchestratorRunError = msg
                method.startsWith("orchestrator/") -> orchestratorError = msg
                else -> agentAccountsError = msg
            }
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            val msg = "Host returned an empty response. Refresh and try again."
            if (req!!.fromPreviewAnnotation) {
                onFailPreviewAnnotation(msg)
                return
            }
            when {
                method.startsWith("orchestrator/run/") -> orchestratorRunError = msg
                method.startsWith("orchestrator/") -> orchestratorError = msg
                else -> agentAccountsError = msg
            }
            return
        }
        when (method) {
            "accounts/list" -> {
                if (req!!.revision != accountsRevision) return
                agentAccounts = readAgentAccountSummaries(result)
                agentAccountsError = ""
            }
            "accounts/create" -> {
                readAgentAccountSummary(result.optJSONObject("summary"))?.let(::upsertAccountSummary)
                agentAccountsError = ""
                refreshAgentAccounts(refresh = false)
            }
            "accounts/switch" -> {
                readAgentAccountSummary(result.optJSONObject("summary"))?.let(::upsertAccountSummary)
                agentAccountsError = ""
                val switchedAgent = req!!.agent.ifBlank { result.optString("agent").trim() }
                if (switchedAgent == CODEX_AGENT || switchedAgent == CLAUDE_AGENT) {
                    if (selectedThread().isNotBlank() && sessionAgent() == switchedAgent) {
                        onLeaveSessionOnAccountSwitch()
                    }
                    onRefreshThreadsAfterAccountSwitch()
                }
                onResetCatalogueCache(false)
                onRefreshAgentsCatalogue()
                refreshAgentAccounts(refresh = false)
                refreshConfig()
            }
            "accounts/delete" -> {
                readAgentAccountSummary(result.optJSONObject("summary"))?.let(::upsertAccountSummary)
                agentAccountsError = ""
                refreshAgentAccounts(refresh = false)
                refreshConfig()
            }
            "accounts/login/start" -> {
                readAccountLoginPrompt(result)?.let { accountLoginPrompt = it }
                agentAccountsError = ""
            }
            "accounts/login/cancel" -> {
                accountLoginPrompt = null
            }
            "orchestrator/config/get" -> {
                if (req!!.revision != orchestratorRevision) return
                readOrchestratorConfig(result)?.let { orchestratorConfig = it }
                orchestratorError = ""
            }
            "orchestrator/config/set" -> {
                readOrchestratorConfig(result)?.let { orchestratorConfig = it }
                orchestratorError = ""
            }
            "orchestrator/run/list" -> {
                if (req!!.revision != orchestratorRunRevision) return
                val loaded = readOrchestratorRuns(result)
                    .sortedWith(compareByDescending<OrchestratorRun> { it.updatedAt }.thenByDescending { it.id })
                orchestratorRuns = loaded
                recordRunStepThreadIds(loaded)
                if (activeOrchestratorRunId.isNotBlank() && loaded.none { it.id == activeOrchestratorRunId }) {
                    activeOrchestratorRunId = ""
                }
                orchestratorRunError = ""
            }
            "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel",
            "orchestrator/run/retry", "orchestrator/run/cleanup" -> {
                readOrchestratorRun(result.optJSONObject("run"))?.let(::upsertRun)
                orchestratorRunError = ""
            }
            "orchestrator/run/delete" -> {
                val deletedId = result.optString("run_id").trim().ifBlank { req!!.runId }
                removeDeletedRun(deletedId)
                orchestratorRunError = ""
            }
            "orchestrator/run/start", "orchestrator/run/followup" -> {
                val updated = readOrchestratorRun(result.optJSONObject("run"))
                if (updated != null) {
                    upsertRun(updated)
                    activeOrchestratorRunId = updated.id
                    if (method == "orchestrator/run/start") {
                        pendingOrchestratorPaneOpen = true
                        openOrchestratorPaneNonce++
                    }
                    orchestratorRunError = ""
                    if (req!!.fromPreviewAnnotation) {
                        onMarkPreviewAnnotationSent()
                    }
                    req.onSuccess?.invoke()
                } else {
                    val invalidMsg = "Host returned an invalid run response. Refresh and try again."
                    if (req!!.fromPreviewAnnotation) {
                        onFailPreviewAnnotation(invalidMsg)
                    } else {
                        orchestratorRunError = invalidMsg
                    }
                }
            }
        }
    }

    fun onEvent(event: String, params: JSONObject) {
        val caps = backendCapabilities()
        if (event == "accounts/updated" && caps.agentAccounts) {
            val updated = readAgentAccountSummaries(params)
            if (updated.isNotEmpty()) {
                accountsRevision++
                agentAccounts = updated
                agentAccountsError = ""
            }
            onRefreshAgentsCatalogue()
        }
        if (event == "accounts/login/updated" && caps.agentAccounts) {
            val updated = applyAccountLoginUpdate(accountLoginPrompt, params)
            accountLoginPrompt = updated
            if (updated?.status == "completed") {
                onResetCatalogueCache(false)
                onRefreshAgentsCatalogue()
                refreshAgentAccounts(refresh = false)
                refreshConfig()
            }
        }
        if (event == "orchestrator/config/updated" && caps.orchestratorConfig) {
            readOrchestratorConfig(params)?.let {
                orchestratorRevision++
                orchestratorConfig = it
                orchestratorError = ""
            }
        }
        if (event == "orchestrator/run/updated" && caps.orchestratorRuns) {
            readOrchestratorRun(params.optJSONObject("run"))?.let { updated ->
                val prevRun = orchestratorRuns.firstOrNull { it.id == updated.id }
                upsertRun(updated)
                onOrchestratorRunUpdatedEvent(updated, prevRun)
            }
        }
        if (event == "orchestrator/run/deleted" && caps.orchestratorRuns) {
            val deletedId = params.optString("run_id").trim().ifBlank { params.optString("runId").trim() }
            if (deletedId.isNotEmpty()) {
                removeDeletedRun(deletedId)
            }
        }
    }
}
