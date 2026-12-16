package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import android.app.Application
import android.content.Intent
import android.util.Base64
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.flow.first

private data class SteeringDraft(val thread: String, val draft: PromptDraft?, val expectedTurn: String = "")

private sealed class StreamSignal {
    data class Hello(val capabilities: BackendCapabilities, val journal: JournalState, val recovering: Boolean) : StreamSignal()
    data class Frame(val frame: JSONObject, val journal: JournalState) : StreamSignal()
}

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

internal fun shouldSelectSession(
    connected: Boolean,
    targetId: String,
    activeLoadId: String,
    historyLoading: Boolean,
    switching: Boolean,
): Boolean {
    if (!connected || targetId.isBlank()) return false
    if ((historyLoading || switching) && targetId == activeLoadId) return false
    return true
}

// State survives rotations, but not process death. No automatic command retries.
class ModexViewModel(application: Application, private val storageName: String = "host") : AndroidViewModel(application) {
    private val saved = SavedHost(application, storageName)
    private val sessions = SessionState()
    private val historyCache = HistoryCache()
    private val draftCache = lazy { PromptDrafts(SavedHost(application, "$storageName-prompts"), viewModelScope) }
    internal val promptDrafts by draftCache
    internal fun flushDrafts() { if (draftCache.isInitialized()) promptDrafts.flush() }
    private enum class HistoryMode { LATEST, OLDER, JUMP, JUMP_OLDER }
    private data class HistoryRequest(
        val thread: String,
        val cursor: String,
        val activity: Long,
        val before: List<ChatEntry>,
        val mode: HistoryMode = if (cursor.isBlank()) HistoryMode.LATEST else HistoryMode.OLDER,
        val jumpGeneration: Long = 0L,
        val jumpTargetId: String = "",
    )
    private val historyRequests = mutableMapOf<Long, HistoryRequest>()
    private data class LifecycleRequest(val target: String, val generation: Long, val selection: Long, val activity: Long)
    private data class SessionRequest(val thread: String, val generation: Long, val settingsRevision: Long, val quotaRevision: Long = 0, val contextRevision: Long = 0, val modelRevision: Long = 0, val silent: Boolean = false)
    private data class GoalRequest(val thread: String, val generation: Long, val revision: Long, val mutation: Boolean)
    private var listGeneration = 0L
    private var selectionGeneration = 0L
    private val listRequests = mutableMapOf<Long, Long>()
    private val sharedThreadPages = RuntimeThreadPages(LEGACY_ROUTED_AGENTS)
    private var lastThreadsRefreshedAtMs = 0L
    private var pendingProjects: MutableList<RemoteProject>? = null
    private val lifecycleRequests = mutableMapOf<Long, LifecycleRequest>()
    private val sessionRequests = mutableMapOf<Long, SessionRequest>()
    private val goalRequests = mutableMapOf<Long, GoalRequest>()
    private var settingsRevision = 0L
    private var quotaRevision = 0L
    private var contextRevision = 0L
    private var modelRevision = 0L
    private var goalRevision = 0L
    private var quotaSnapshot by mutableStateOf<JSONObject?>(null)
    private var quotaFailure by mutableStateOf("")
    val usageWarning: String get() = usageLimitWarning(quotaSnapshot).ifBlank { quotaFailure }
    private val observationRequests = mutableMapOf<Long, Pair<String, Long>>()
    private val observationAgain = mutableSetOf<String>()
    var archived by mutableStateOf(false); private set
    internal var backendCapabilities by mutableStateOf(BackendCapabilities.LegacyCodex); private set
    var actionThreads by mutableStateOf(emptySet<String>()); private set
    var actionProjects by mutableStateOf(emptySet<String>()); private set
    private val selectionRequests = mutableSetOf<Long>()
    private var lastThread = ""
    private var ownedThread = ""
    private var visibleHistory: CachedHistory? = null
    private var jumpedHistory by mutableStateOf<CachedHistory?>(null)
    private var latestPromptAnchor by mutableStateOf<PromptAnchor?>(null)
    private var historyJumpLoading by mutableStateOf(false)
    private var jumpedScrollGeneration by mutableIntStateOf(0)
    private var jumpedScrollTargetId by mutableStateOf("")
    private var jumpGeneration = 0L
    internal val promptJumpState: PromptJumpState
        get() = PromptJumpState(
            anchor = resolveActivePromptAnchor(jumpedHistory, latestPromptAnchor),
            jumpedMessages = jumpedHistory?.entries,
            jumpedHasOlderHistory = jumpedHistory?.cursor?.isNotBlank() == true,
            loading = historyJumpLoading,
            scrollGeneration = jumpedScrollGeneration,
            scrollTargetId = jumpedScrollTargetId,
            onJump = ::jumpToPrompt,
            onReturnToLatest = ::returnToLatestHistory,
        )
    var olderHistoryLoading by mutableStateOf(false); private set
    var hasOlderHistory by mutableStateOf(false); private set
    var savedConnection by mutableStateOf<Connection?>(null); private set
    private var reconnectAllowed = true
    private var attachSynced = false
    internal var manualDisconnect by mutableStateOf(false); private set
    internal var reconnectThread by mutableStateOf(""); private set
    internal data class CreatedProjectEvent(val nonce: Long, val project: RemoteProject, val openNewChat: Boolean)
    private data class ProjectCreateMeta(val openNewChat: Boolean, val rememberParent: String)
    internal var projects by mutableStateOf(emptyList<RemoteProject>()); private set
    var projectCreating by mutableStateOf(false); private set
    var projectCreateError by mutableStateOf(""); private set
    var defaultProjectsDir by mutableStateOf(""); private set
    var lastProjectParent by mutableStateOf(""); private set
    var expandedProjects by mutableStateOf<List<String>>(emptyList()); private set
    internal var createdProjectEvent by mutableStateOf<CreatedProjectEvent?>(null); private set
    private val projectCreateRequests = mutableMapOf<Long, ProjectCreateMeta>()
    private var createdProjectNonce = 0L
    var projectMembership by mutableStateOf(mapOf<String,String>()); private set
    var projectStatus by mutableStateOf(""); private set
    private val projectCursors = mutableSetOf<String>()
    var threadWorkspaces by mutableStateOf(mapOf<String,String>()); private set
    var selectedWorkspace by mutableStateOf(""); private set
    private val threadCursors = mutableSetOf<String>()
    var threadListLoading by mutableStateOf(false); private set
    var threadListStatus by mutableStateOf(""); private set
    var titles by mutableStateOf(mapOf<String, String>()); private set
    private val antigravityTitleEventRequests = mutableMapOf<String, Long>()
    var historyLoading by mutableStateOf(false); private set
    var takeoverThread by mutableStateOf(""); private set
    private var saveJob: kotlinx.coroutines.Job? = null
    var connected by mutableStateOf(false); private set
    var usingRelay by mutableStateOf(false); private set
    var connecting by mutableStateOf(false); private set
    var reconnecting by mutableStateOf(false); private set
    private var autoReconnectJob: kotlinx.coroutines.Job? = null
    private var autoReconnectAttempts = 0
    private var threadsUpdatedRefreshJob: kotlinx.coroutines.Job? = null
    private var pendingThreadsUpdatedRefresh = false
    private var hadUnexpectedDrop = false
    internal var connectFailure by mutableStateOf(""); private set
    var error by mutableStateOf(""); private set
    var threads by mutableStateOf(listOf<String>()); private set
    val selected: String get() = sessions.selected
    internal val messages: List<ChatEntry> get() = sessions.messages
    internal val displayedMessages: List<ChatEntry>
        get() = if (selected.isNotBlank() || messages.isNotEmpty()) messages
        else reconnectThread.takeIf(String::isNotBlank)?.let { historyCache.get(it)?.entries }.orEmpty()
    val runningThreads: Set<String> get() = sessions.runningThreads
    var decisions by mutableStateOf(listOf<JSONObject>()); private set
    var handledPlans by mutableStateOf(setOf<String>()); private set
    val planResponding: Boolean get() = planSending
    private var planSending by mutableStateOf(false)
    var answeringDecisionIds by mutableStateOf(setOf<String>()); private set
    private val queuedAnswerRequests = mutableMapOf<Long, String>()
    private val knownSubagentIds = LinkedHashSet<String>()
    val stopping: Boolean get() = sessions.stopping
    val busy: Boolean get() = sessions.busy
    val activeTurnId: String get() = sessions.activeTurnId
    val activeTurnStartedAtMs: Long? get() = sessions.activeTurnStartedAtMs
    internal val executionPhase: ExecutionPhase get() = sessions.executionPhase
    val activeSubagentsCount: Int get() = sessions.activeSubagentsCount
    val steerSending: Boolean get() = steeringDrafts.values.any { it.thread == selected }
    private val steeringDrafts = androidx.compose.runtime.mutableStateMapOf<Long, SteeringDraft>()
    var nextCursor by mutableStateOf<String?>(null); private set
    internal var sessionStatus by mutableStateOf<SessionStatus?>(null); private set
    var sessionStatusLoading by mutableStateOf(false); private set
    var sessionStatusError by mutableStateOf(""); private set
    var modeChanging by mutableStateOf(false); private set
    internal var permissionProfiles by mutableStateOf(emptyList<SessionPermissionProfile>()); private set
    var permissionsWorking by mutableStateOf(false); private set
    var permissionsMessage by mutableStateOf(""); private set
    var modeUncertain by mutableStateOf(false); private set
    internal var goal by mutableStateOf<Goal?>(null); private set
    var goalLoading by mutableStateOf(false); private set
    var goalWorking by mutableStateOf(false); private set
    var goalUncertain by mutableStateOf(false); private set
    var goalError by mutableStateOf(""); private set

    private val hostOps: HostOpsHolder = HostOpsHolder(
        scope = viewModelScope,
        isConnected = { connected },
        activeTransport = { transport },
        activeConfig = { config ?: savedConnection },
        onRequest = { method, params, tag -> request(method, params, tag) },
        onClearDrainingBannerError = { if (isHostDrainingError(error)) error = "" },
    )
    private val orchestratorState: OrchestratorStateHolder = OrchestratorStateHolder(
        isConnected = { connected },
        backendCapabilities = { backendCapabilities },
        selectedThread = { selected },
        selectedWorkspace = { selectedWorkspace },
        sessionAgent = { sessionAgent },
        onRequest = { method, params, tag -> request(method, params, tag) },
        onPruneSessionThreads = { stepIds -> sessions.pruneThreadIds(stepIds) },
        onLeaveSessionOnAccountSwitch = {
            leaveSession()
            lastThread = ""
        },
        onRefreshThreadsAfterAccountSwitch = { refreshThreads(clearExisting = true) },
        onResetCatalogueCache = { clearVisible -> resetCatalogueCache(clearVisible = clearVisible) },
        onRefreshAgentsCatalogue = { refreshAgentsCatalogue() },
        onLoadRoleModels = { agent, workspace -> loadCatalogue("orch-role-models", agent, workspace) },
        onBindOrchestratorScope = ::bindOrchestratorScope,
        onClearPreviewRunId = { previewState.orchestratorRunId = "" },
        onClearCheckpointRunId = { checkpointState.orchestratorRunId = ""; gitState.orchestratorRunId = "" },
        onFailPreviewAnnotation = { msg -> previewState.failAnnotationFollowUp(msg) },
        onMarkPreviewAnnotationSent = { previewState.markAnnotationFollowUpDone() },
        onOrchestratorRunUpdatedEvent = ::handleOrchestratorRunUpdatedEvent,
    )
    private val checkpointState: CheckpointStateHolder = CheckpointStateHolder(
        isConnected = { connected },
        selectedThread = { selected },
        selectedWorkspace = { selectedWorkspace },
        threadWorkspaces = { threadWorkspaces },
        backendCapabilities = { backendCapabilities },
        sessionCapabilities = { sessionCapabilities },
        selectionGeneration = { selectionGeneration },
        connectionGeneration = { orchestratorState.connectionGeneration },
        isSwitching = { switching() },
        isSessionBusy = { busy },
        hasPendingSessionDecision = { decisions.any { it.optString("thread_id") == selected } },
        orchestratorRuns = { orchestratorState.orchestratorRuns },
        isOrchestratorActionBusy = { orchestratorState.orchestratorRunActionBusy },
        onRequest = { method, params, tag -> request(method, params, tag) },
        onCheckpointRestored = { outcome, isOrchThread ->
            if (shouldMarkPreviewUpdatedAfterRestore(outcome, previewState.activeTunnel != null)) {
                previewState.codeUpdated = true
            }
            if (!isOrchThread) {
                refreshSessionStatus()
            }
            if (gitState.status != null) {
                gitState.onWorkspaceMutatedExternally()
            }
        },
    )
    private val gitState: GitStateHolder = GitStateHolder(
        isConnected = { connected },
        selectedThread = { selected },
        selectedWorkspace = { selectedWorkspace },
        threadWorkspaces = { threadWorkspaces },
        backendCapabilities = { backendCapabilities },
        sessionCapabilities = { sessionCapabilities },
        selectionGeneration = { selectionGeneration },
        connectionGeneration = { orchestratorState.connectionGeneration },
        isSwitching = { switching() },
        isSessionBusy = { busy },
        hasPendingSessionDecision = { decisions.any { it.optString("thread_id") == selected } },
        orchestratorRuns = { orchestratorState.orchestratorRuns },
        isOrchestratorActionBusy = { orchestratorState.orchestratorRunActionBusy },
        onRequest = { method, params, tag -> request(method, params, tag) },
    )
    private val previewState: PreviewStateHolder = PreviewStateHolder(
        PreviewHostBridge(
            scope = viewModelScope,
            isConnected = { connected },
            activeTransport = { transport },
            activeConfig = { config },
            selectedThread = { selected },
            ownedThread = { ownedThread },
            selectedWorkspace = { selectedWorkspace },
            selectionGeneration = { selectionGeneration },
            connectionGeneration = { orchestratorState.connectionGeneration },
            isSwitching = { switching() },
            isBusy = { busy },
            isStopping = { stopping },
            isSteerSending = { steerSending },
            isHistoryLoading = { historyLoading },
            isModeChanging = { modeChanging },
            isPermissionsWorking = { permissionsWorking },
            isPlanResponding = { planResponding },
            isAttachmentWorking = { attachments.working },
            activeTurnId = { activeTurnId },
            messages = { messages },
            decisions = { decisions },
            backendCapabilities = { backendCapabilities },
            sessionCapabilities = { sessionCapabilities },
            sessionAgent = { sessionAgent },
            sessionModel = { sessionModel },
            sessionEffort = { sessionEffort },
            models = { models },
            runtimeDefaultModel = ::runtimeDefaultModel,
            agyOptionsUncertain = { agyOptionsUncertain },
            agyModeRestoreRequired = { agyModeRestoreRequired },
            agyOptionsLoading = { agyOptionsLoading },
            hasJumpedHistory = { jumpedHistory != null },
            returnToLatestHistory = ::returnToLatestHistory,
            onRequest = { method, params, tag -> request(method, params, tag) },
            onRecordLocalPromptAndSteering = { reqId, steerTurnId, displayText, uploadedAttachments ->
                if (!steerTurnId.isNullOrEmpty()) {
                    steeringDrafts[reqId] = SteeringDraft(selected, null, steerTurnId)
                } else {
                    sessions.sent(ChatEntry(role = "You", text = displayText, attachments = uploadedAttachments))
                    if (steerTurnId != null) {
                        steeringDrafts[reqId] = SteeringDraft(selected, null)
                    }
                    cacheVisibleHistory()
                    persist()
                }
            },
            onSetMainError = { msg -> error = msg },
            orchestratorRuns = { orchestratorState.orchestratorRuns },
            isOrchestratorRunActionBusy = { orchestratorState.orchestratorRunActionBusy },
            sendOrchestratorFollowUp = { runId, message, replan ->
                orchestratorState.sendFollowUp(runId = runId, message = message, replan = replan)
            },
            sendOrchestratorAnnotationFollowUp = { params ->
                orchestratorState.enqueuePreviewAnnotationFollowUp(params)
            },
            onSetOrchestratorActionBusy = { value -> orchestratorState.orchestratorRunActionBusy = value },
            onSetOrchestratorRunError = { msg -> orchestratorState.orchestratorRunError = msg },
        ),
    )
    private val notificationRouter: ViewModelNotificationRouter = ViewModelNotificationRouter(
        appProvider = { getApplication<ModexApplication>() },
        storageName = storageName,
        isConnected = { connected },
        savedConnection = { savedConnection },
        selectedThread = { selected },
        selectedWorkspace = { selectedWorkspace },
        attachSynced = { attachSynced },
        backendCapabilities = { backendCapabilities },
        chatAgents = { chatAgents },
        sessionAgent = { sessionAgent },
        sessionModel = { sessionModel },
        sessionEffort = { sessionEffort },
        ownedThread = { ownedThread },
        isBusy = { busy },
        isStopping = { stopping },
        activeTurnId = { activeTurnId },
        runningThreads = { runningThreads },
        threadAgents = { threadAgents },
        threadWorkspaces = { threadWorkspaces },
        titles = { titles },
        modelChoices = { modelChoices },
        handledPlans = { handledPlans },
        answeringDecisionIds = { answeringDecisionIds },
        onAddAnsweringDecisionId = { id -> answeringDecisionIds += id },
        hasPendingDecisionRequest = { id -> pending.values.any { it.first == "decision/respond" && it.second == id } },
        sessionExecutionFor = { id -> sessions.executionFor(id) },
        markSessionSent = { entry -> sessions.sent(entry) },
        setPlanSending = { value -> planSending = value },
        queueAnswerRequest = { reqId, decId -> queuedAnswerRequests[reqId] = decId },
        knownSubagentIds = { knownSubagentIds },
        orchestratorState = { orchestratorState },
        onRequest = { method, params, tag, caps -> request(method, params, tag, caps) },
    )

    internal val checkpoints: List<CheckpointItem> get() = checkpointState.checkpoints
    val currentCheckpointId: String get() = checkpointState.currentCheckpointId
    val checkpointsLoading: Boolean get() = checkpointState.checkpointsLoading
    val checkpointsError: String get() = checkpointState.checkpointsError
    val checkpointsUnsupportedReason: String get() = checkpointState.checkpointsUnsupportedReason
    internal val checkpointPreview: CheckpointPreview? get() = checkpointState.checkpointPreview
    val checkpointPreviewLoading: Boolean get() = checkpointState.checkpointPreviewLoading
    val checkpointPreviewError: String get() = checkpointState.checkpointPreviewError
    val checkpointRestoring: Boolean get() = checkpointState.checkpointRestoring
    internal val restoredBanner: RestoredBanner? get() = checkpointState.restoredBanner
    internal val gitStatus: WorkspaceGitStatus? get() = gitState.status
    val gitStatusLoading: Boolean get() = gitState.statusLoading
    val gitStatusError: String get() = gitState.statusError
    internal val gitActiveDiff: WorkspaceGitDiff? get() = gitState.activeDiff
    val gitDiffLoading: Boolean get() = gitState.diffLoading
    val gitDiffError: String get() = gitState.diffError
    val gitDiffTargetPath: String get() = gitState.diffTargetPath
    val gitDiffTargetStaged: Boolean get() = gitState.diffTargetStaged
    internal val gitBranchesResult: WorkspaceGitBranchesResult? get() = gitState.branchesResult
    val gitBranchesLoading: Boolean get() = gitState.branchesLoading
    val gitBranchesError: String get() = gitState.branchesError
    internal val gitStashesResult: WorkspaceGitStashesResult? get() = gitState.stashesResult
    val gitStashesLoading: Boolean get() = gitState.stashesLoading
    val gitStashesError: String get() = gitState.stashesError
    val gitMutating: Boolean get() = gitState.mutating
    val gitMutatingAction: String get() = gitState.mutatingAction
    val gitActionError: String get() = gitState.actionError
    val gitActionSuccess: String get() = gitState.actionSuccess
    val gitCommitSuccessNonce: Int get() = gitState.commitSuccessNonce
    internal val previewTargets: List<PreviewTarget> get() = previewState.targets
    val previewTargetsLoading: Boolean get() = previewState.targetsLoading
    val previewTargetsError: String get() = previewState.targetsError
    internal val activePreviewTunnel: PreviewTunnel? get() = previewState.activeTunnel
    val previewTunnelConnecting: Boolean get() = previewState.tunnelConnecting
    val previewTunnelError: String get() = previewState.tunnelError
    val previewAnnotationSending: Boolean get() = previewState.annotationSending
    val previewAnnotationError: String get() = previewState.annotationError
    val previewAnnotationSentNonce: Int get() = previewState.annotationSentNonce
    val previewCodeUpdated: Boolean get() = previewState.codeUpdated
    val previewDismissedPorts: Set<Int> get() = previewState.dismissedPorts
    val previewOpenPaneNonce: Int get() = previewState.openPaneNonce
    internal val agentAccounts: List<AgentAccountSummary> get() = orchestratorState.agentAccounts
    val agentAccountsLoading: Boolean get() = orchestratorState.agentAccountsLoading
    val agentAccountsError: String get() = orchestratorState.agentAccountsError
    val accountMutatingAgent: String get() = orchestratorState.accountMutatingAgent
    internal val accountLoginPrompt: AccountLoginPrompt? get() = orchestratorState.accountLoginPrompt
    internal val orchestratorConfig: OrchestratorConfigState? get() = orchestratorState.orchestratorConfig
    val orchestratorLoading: Boolean get() = orchestratorState.orchestratorLoading
    val orchestratorSaving: Boolean get() = orchestratorState.orchestratorSaving
    internal val hostReloadState: HostReloadUiState get() = hostOps.hostReloadState
    internal val hostStorageState: HostStorageUiState get() = hostOps.hostStorageState
    internal val hostUpdateState: HostUpdateUiState get() = hostOps.hostUpdateState
    internal val hostDoctorState: HostDoctorUiState get() = hostOps.hostDoctorState
    val orchestratorError: String get() = orchestratorState.orchestratorError
    internal val orchestratorRuns: List<OrchestratorRun> get() = orchestratorState.orchestratorRuns
    val activeOrchestratorRunId: String get() = orchestratorState.activeOrchestratorRunId
    val orchestratorRunLoading: Boolean get() = orchestratorState.orchestratorRunLoading
    val orchestratorRunActionBusy: Boolean get() = orchestratorState.orchestratorRunActionBusy
    val orchestratorRunError: String get() = orchestratorState.orchestratorRunError
    val openOrchestratorPaneNonce: Int get() = orchestratorState.openOrchestratorPaneNonce
    val pendingOrchestratorPaneOpen: Boolean get() = orchestratorState.pendingOrchestratorPaneOpen
    val orchestratorPaneVisible: Boolean get() = orchestratorState.orchestratorPaneVisible
    val previewOrchestratorRunId: String get() = previewState.orchestratorRunId
    val checkpointOrchestratorRunId: String get() = checkpointState.orchestratorRunId
    internal var hostChoice by mutableStateOf(ModelChoice()); private set
    internal var modelChoices by mutableStateOf(emptyMap<String,ModelChoice>()); private set
    internal var chatAgents by mutableStateOf(listOf(ChatAgent(CODEX_AGENT, "Codex", true))); private set
    private var agentsLoading = false
    private var agentsDiscovered = false
    internal var threadAgents by mutableStateOf(emptyMap<String,String>()); private set
    internal var agyOptions by mutableStateOf(emptyList<AntigravityOption>()); private set
    var agyOptionsError by mutableStateOf(""); private set
    private data class AgyOptionRequest(val id: Long, val revision: Long, val option: String, val value: String)
    private var agyOptionRequest by mutableStateOf<AgyOptionRequest?>(null)
    private var agyOptionsRevision = 0L
    val agyOptionsLoading: Boolean get() = agyOptionRequest != null
    val agyModeChanging: Boolean get() = agyOptionRequest?.option == "mode"
    val agyPendingModel: String get() = agyOptionRequest?.takeIf { it.option == "model" }?.value.orEmpty()
    val agyPendingMode: String get() = agyOptionRequest?.takeIf { it.option == "mode" }?.value.orEmpty()
    var agyOptionsUncertain by mutableStateOf(false); private set
    var agyModeRestoreRequired by mutableStateOf(false); private set
    val sessionAgent: String get() = threadAgents[selected] ?: legacyInferAgentFromThreadId(selected, defaultChatAgent(backendCapabilities))
    internal val sessionCapabilities: BackendCapabilities get() = runtimeCapabilities(backendCapabilities, chatAgents, sessionAgent)
    private fun runtimeDefaultModel(agent: String) = hostChoice.takeIf { agent == backendCapabilities.backend } ?: ModelChoice()
    private fun choiceFor(id: String = selected) = resolveModelChoice(modelChoices[id], null, runtimeDefaultModel(threadAgents[id] ?: sessionAgent), models)
    val sessionModel: String get() = choiceFor().model
    val sessionEffort: String get() = choiceFor().effort
    fun chooseModel(model: String, effort: String) {
        if (!sessionCapabilities.turnModelOverride || selected.isBlank() || model.isBlank() || !validModelId(model) || !validEffort(effort)) return
        modelChoices = modelChoices + (selected to resolveModelChoice(ModelChoice(model.trim(), effort), null, runtimeDefaultModel(sessionAgent), models))
        modelRevision++
        persist()
    }
    private fun syncReportedRuntimeModel(id: String, agent: String, model: String, effort: String) {
        val trimmed = model.trim()
        if (id.isBlank() || trimmed.isBlank() || !validModelId(trimmed)) return
        val safeEffort = effort.trim().takeIf { it.isNotEmpty() && validEffort(it) }.orEmpty()
        val next = resolveModelChoice(ModelChoice(trimmed, safeEffort), null, runtimeDefaultModel(agent), models)
        if (modelChoices[id] != next) {
            modelChoices = modelChoices + (id to next)
            persist()
        }
    }
    private fun rememberChoice(id: String, reported: ModelChoice? = null) {
        val choice = resolveModelChoice(modelChoices[id], reported, runtimeDefaultModel(threadAgents[id] ?: sessionAgent), models)
        if (choice.model.isNotBlank()) modelChoices = modelChoices + (id to choice)
    }
    private fun rememberThreadTitle(id: String, value: Any?, requestId: Long? = null) {
        val name = sessionTitle(value) ?: return
        if (id.isBlank()) return
        val agent = threadAgents[id] ?: return
        if (agent == ANTIGRAVITY_AGENT) {
            val eventRequest = antigravityTitleEventRequests[id]
            if (requestId != null && eventRequest != null && requestId <= eventRequest) return
            titles = titles + (id to name)
            if (requestId == null) antigravityTitleEventRequests[id] = sequence - 1
            return
        }
        if (requestId == null && !runtimeCapabilities(backendCapabilities, chatAgents, agent).sessionRename) return
        titles = titles + (id to name)
    }
    private fun rememberAntigravityTitle(id: String, value: Any?, requestId: Long? = null) {
        if (threadAgents[id] != ANTIGRAVITY_AGENT) return
        rememberThreadTitle(id, value, requestId)
    }
    internal val nativeCommands = NativeCommandsState()
    fun refreshNativeCommands() {
        if (!sessionCapabilities.supportsCommands || !connected || selected.isBlank() ||
            (sessionCapabilities.sessionOptions && selectedWorkspace.isBlank())) return
        val thread = selected
        request("threads/commands", withWorkspace(JSONObject().put("thread_id", thread), selectedWorkspace), thread)?.let {
            nativeCommands.begin(it, thread, selectedWorkspace)
        }
    }
    internal val references = ReferenceCatalogState()
    fun refreshReferences(force: Boolean = true) {
        if (!sessionCapabilities.references || !connected || selected.isBlank() || selectedWorkspace.isBlank()) return
        if (references.loading && !force) return
        val workspace = selectedWorkspace
        request("references/list", JSONObject().put("workspace", workspace).put("force_reload", force), workspace)?.let { references.begin(it, workspace) }
    }
    internal val workspaceFiles = WorkspaceFilesState()
    fun queryWorkspaceFiles(query: String = "") {
        if (!connected || selected.isBlank()) return
        val workspace = selectedWorkspace
        if (workspace.isBlank() || !sessionCapabilities.workspaceFiles) return
        request(
            "workspace/files",
            JSONObject().put("workspace", workspace).put("query", query.trim()).put("limit", 50),
            workspace,
        )?.let { workspaceFiles.begin(it, workspace) }
    }
    internal var models by mutableStateOf(emptyList<ModelOption>()); private set
    var modelCatalogStatus by mutableStateOf(""); private set
    internal var newChatModels by mutableStateOf(emptyList<ModelOption>()); private set
    var newChatModelCatalogStatus by mutableStateOf(""); private set
    internal var newChatModelsScope by mutableStateOf<RuntimeScope?>(null); private set
    var newChatModelsLoading by mutableStateOf(false); private set
    internal val orchestratorRoleModels: List<ModelOption> get() = orchestratorState.orchestratorRoleModels
    val orchestratorRoleModelsStatus: String get() = orchestratorState.orchestratorRoleModelsStatus
    internal val orchestratorRoleModelsScope: RuntimeScope? get() = orchestratorState.orchestratorRoleModelsScope
    val orchestratorRoleModelsLoading: Boolean get() = orchestratorState.orchestratorRoleModelsLoading
    private val catalogueRequests = ScopedRuntimeRequests()
    private val catalogueCursors = mutableMapOf<String, MutableSet<String>>()
    private val modelCatalogueCache = ModelCatalogueCache()
    private val pendingCatalogueEntries = mutableMapOf<String, List<ModelOption>>()
    private val catalogueBackgroundRefresh = mutableSetOf<String>()
    var keyLoaded by mutableStateOf(false); private set
    private var key: ByteArray? = null
    private var config: Connection? = null
    private var journal = JournalState()
    private var clientId: String = generateClientId()
    private val probedTransport = java.util.concurrent.atomic.AtomicReference<SshTransport?>(null)
    private val probeNeedsRefresh = java.util.concurrent.atomic.AtomicBoolean(false)
    @Volatile private var transport: SshTransport? = null
    internal val attachments = AttachmentState(viewModelScope, { transport }, { config }, { persist() })
    // Avoid matching responses retained from an earlier app process.
    private var sequence = java.security.SecureRandom().nextLong().ushr(12) + 1
    private val pending = mutableMapOf<Long, Pair<String, String>>()
    private val sentAttachmentPaths = mutableMapOf<Long, Pair<String, Set<String>>>()

    private fun updateCatalogue(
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

    private fun resetCatalogueCache(clearVisible: Boolean) {
        catalogueRequests.invalidate()
        catalogueCursors.clear()
        pendingCatalogueEntries.clear()
        catalogueBackgroundRefresh.clear()
        modelCatalogueCache.clear()
        newChatModelsLoading = false
        orchestratorState.orchestratorRoleModelsLoading = false
        if (clearVisible) {
            models = emptyList(); modelCatalogStatus = ""
            newChatModels = emptyList(); newChatModelCatalogStatus = ""; newChatModelsScope = null
            orchestratorState.orchestratorRoleModels = emptyList()
            orchestratorState.orchestratorRoleModelsStatus = ""
            orchestratorState.orchestratorRoleModelsScope = null
        }
    }

    private fun catalogue(key: String): List<ModelOption> = when (key) {
        "session-models" -> models
        "orch-role-models" -> orchestratorState.orchestratorRoleModels
        else -> newChatModels
    }

    private fun clearCatalogueLoadingFlag(key: String) {
        when (key) {
            "new-models" -> newChatModelsLoading = false
            "orch-role-models" -> orchestratorState.orchestratorRoleModelsLoading = false
        }
    }

    private fun loadCatalogue(key: String, agent: String, workspace: String) {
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
            updateCatalogue(key, emptyList(), "", cacheScope = cacheScope, loading = false)
            return
        }
        val nowMs = System.currentTimeMillis()
        val cached = modelCatalogueCache.get(cacheScope)
        if (cached != null) {
            val scopeMismatch = (key == "new-models" && newChatModelsScope != cacheScope) ||
                (key == "orch-role-models" && orchestratorState.orchestratorRoleModelsScope != cacheScope)
            if (changed || catalogue(key) != cached.models || scopeMismatch) {
                updateCatalogue(key, cached.models, cached.status, cacheScope = cacheScope, loading = false)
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
        updateCatalogue(key, emptyList(), "Loading models…", cacheScope = cacheScope, loading = true)
        request("models/list", modelsListParams(agent, workspace, routed = backendCapabilities.runtimeRouting), key)?.let {
            catalogueRequests.begin(it, key)
        } ?: run {
            pendingCatalogueEntries.remove(key)
            clearCatalogueLoadingFlag(key)
        }
    }

    internal fun scopeNewChat(agent: String, workspace: String) {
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
        loadCatalogue("new-models", runtime, workspace)
    }

    private fun loadSessionCatalogue(agent: String, workspace: String) {
        loadCatalogue("session-models", agent, workspace)
    }

    init {
        (application as ModexApplication).apply { sessions[storageName] = this@ModexViewModel; if (storageName == "host") session = this@ModexViewModel }
        try {
            saved.load()?.let { data ->
                val c = data.getJSONObject("connection")
                config = connectionFromJson(c)
                savedConnection = config
                (application as ModexApplication).connections.updateHostMeta(storageName, connection = config)
                key = Base64.decode(data.getString("key"), Base64.NO_WRAP); keyLoaded = true
                journal = JournalState(data.optString("instance").ifEmpty { null }, data.optLong("cursor"))
                clientId = data.optString("client_id").takeIf(::validClientId) ?: generateClientId()
                handledPlans = data.optJSONArray("handled_plans")?.let { a -> (0 until a.length()).map { a.getString(it) }.toSet() }.orEmpty()
                modelChoices = readModelChoices(data.optJSONObject("model_choices"))
                hostChoice = readModelChoice(data.optJSONObject("host_choice")) ?: ModelChoice()
                lastThread = data.optString("last_thread").ifBlank { data.optString("selected") }
                lastProjectParent = data.optString("last_project_parent")
                expandedProjects = readExpandedProjects(data.optJSONArray("expanded_projects"))
                historyCache.restore(data.optJSONObject("history_cache"))
                readSidebarCache(data.optJSONObject("sidebar_cache"))?.let { sidebar ->
                    projects = sidebar.projects
                    threads = sidebar.threads
                    titles = sidebar.titles
                    threadWorkspaces = sidebar.workspaces
                    threadAgents = sidebar.agents
                    projectMembership = sidebar.membership
                    val seedAgents = (sidebar.agents.values + LEGACY_ROUTED_AGENTS).filter(::validRuntimeId).distinct()
                    seedAgents.forEach { agentId ->
                        val grouped = sidebar.threads.filter { id ->
                            (sidebar.agents[id] ?: threadAgent(JSONObject().put("id", id))) == agentId
                        }
                        if (grouped.isNotEmpty()) sharedThreadPages.seed(agentId, grouped, sidebar.updatedAtMs)
                    }
                    if (sidebar.updatedAtMs.isNotEmpty()) threads = sharedThreadPages.ids
                }
                // A stored selection is display data, not a remote writer lease.
                sessions.clearSelection()
                sessions.restoreActivity(data.optJSONObject("active_turns"), data.optJSONObject("active_turn_starts"))
                selectedWorkspace = data.optString("selected_workspace")
                attachments.restoreDirectories(data.optJSONObject("attachment_directories"))

                decisions = data.optJSONArray("decisions")?.let { list ->
                    (0 until list.length()).mapNotNull { i ->
                        list.optJSONObject(i)?.takeIf { d -> !d.isNull("decision_id") && d.optString("decision_id").isNotBlank() }
                    }
                } ?: emptyList()
                val requests = data.optJSONArray("pending") ?: JSONArray()
                for (i in 0 until requests.length()) {
                    val r = requests.getJSONObject(i); pending[r.getLong("id")] = r.getString("method") to r.getString("tag")
                    val storedDraft = r.optJSONObject("steering_draft")
                    if (r.getString("method") == "turn/steer" || (r.getString("method") == "turn/start" && storedDraft != null)) {
                        val draft = storedDraft?.let { PromptDraft(it.getString("text"), readReferenceDraft(it.optString("references"))) }
                        steeringDrafts[r.getLong("id")] = SteeringDraft(r.getString("tag"), draft, r.optString("expected_turn_id"))
                    }
                    if (r.getString("method") == "plans/respond") handledPlans += r.getString("tag")
                    if (r.getString("method") == "decision/respond") answeringDecisionIds += r.getString("tag")
                    if (r.getString("method") == "threads/mode") modeChanging = true
                    if (r.getString("method") in setOf("threads/goal/set", "threads/goal/clear")) goalUncertain = true
                }
            }
        } catch (_: Exception) { error = "Saved host could not be unlocked. Open Edit host to enter the details and import the SSH key again." }
    }
    private var saveDirty = false
    private var saveUrgent = false
    private fun persist() = schedulePersist(urgent = true)
    private fun schedulePersist(urgent: Boolean) {
        if (config == null || key == null) return
        if (urgent) saveUrgent = true
        if (saveJob?.isActive == true) {
            saveDirty = true
            return
        }
        saveJob = viewModelScope.launch {
            var nextDelay = if (saveUrgent) 150L else 300L
            do {
                kotlinx.coroutines.delay(nextDelay)
                saveDirty = false
                saveUrgent = false
                val c = config ?: return@launch
                val privateKey = key?.copyOf() ?: return@launch
                val revision = saved.revision()
                // Capture cheap immutable references on Main, then run heavy JSON/Base64 serialization on IO.
                val cachedPages = historyCache.pages().toMutableList()
                val selectedSnap = selected
                val messagesSnap = messages
                val visibleSnap = visibleHistory
                val archivedSnap = archived
                val projectsSnap = projects
                val threadsSnap = threads
                val titlesSnap = titles
                val workspacesSnap = threadWorkspaces
                val agentsSnap = threadAgents
                val membershipSnap = projectMembership
                val updatedAtMsSnap = sharedThreadPages.timestampsSnapshot()
                val instanceSnap = journal.instance.orEmpty()
                val cursorSnap = journal.cursor
                val clientIdSnap = clientId
                val modelChoicesSnap = modelChoices
                val hostChoiceSnap = hostChoice
                val selectedWorkspaceSnap = selectedWorkspace
                val attachmentDirsJson = attachments.directoriesJson()
                val activeTurnsJson = sessions.activityJson()
                val activeTurnStartsJson = sessions.activityStartsJson()
                val lastThreadSnap = lastThread
                val lastProjectParentSnap = lastProjectParent
                val expandedProjectsSnap = expandedProjects
                val handledPlansSnap = handledPlans.toList()
                val decisionsSnap = decisions
                val pendingSnap = pending.entries.map { (id, op) ->
                    Triple(id, op, steeringDrafts[id])
                }
                withContext(Dispatchers.IO) {
                    try {
                        if (selectedSnap.isNotBlank()) {
                            cachedPages.removeAll { it.first == selectedSnap }
                            cachedPages += selectedSnap to (visibleSnap ?: CachedHistory(emptyList(), "", "")).copy(entries = messagesSnap, revision = "")
                        }
                        val sidebarJson = if (!archivedSnap && (projectsSnap.isNotEmpty() || threadsSnap.isNotEmpty())) {
                            sidebarCacheToJson(projectsSnap, threadsSnap, titlesSnap, workspacesSnap, agentsSnap, membershipSnap, updatedAtMsSnap)
                        } else null
                        val snapshot = JSONObject().put("connection", c.toJson())
                            .put("key", Base64.encodeToString(privateKey, Base64.NO_WRAP)).put("instance", instanceSnap).put("cursor", cursorSnap).put("client_id", clientIdSnap).put("selected", selectedSnap)
                            .put("model_choices", modelChoicesJson(modelChoicesSnap)).put("host_choice", hostChoiceSnap.toJson()).put("selected_workspace", selectedWorkspaceSnap).put("attachment_directories", attachmentDirsJson)
                            .put("active_turns", activeTurnsJson).put("active_turn_starts", activeTurnStartsJson).put("last_thread", lastThreadSnap).put("last_project_parent", lastProjectParentSnap).put("expanded_projects", JSONArray(expandedProjectsSnap))
                            .apply { if (sidebarJson != null) put("sidebar_cache", sidebarJson) }
                            .put("handled_plans", JSONArray(handledPlansSnap)).put("decisions", JSONArray(decisionsSnap))
                            .put("pending", JSONArray().apply {
                                pendingSnap.forEach { (id, op, steerMeta) ->
                                    val entry = JSONObject().put("id", id).put("method", op.first).put("tag", op.second)
                                    steerMeta?.draft?.let { draft ->
                                        entry.put("steering_draft", JSONObject().put("text", draft.text).put("references", referenceDraftJson(draft.references)))
                                    }
                                    steerMeta?.expectedTurn?.takeIf(String::isNotBlank)?.let { entry.put("expected_turn_id", it) }
                                    put(entry)
                                }
                            })
                        val bounded = HistoryCache()
                        for ((id, page) in cachedPages) {
                            currentCoroutineContext().ensureActive()
                            bounded.remember(id, page)
                        }
                        snapshot.put("history_cache", bounded.toJson())
                        currentCoroutineContext().ensureActive()
                        saved.save(snapshot, revision)
                    } catch (cancelled: kotlinx.coroutines.CancellationException) { throw cancelled }
                    catch (_: Exception) { withContext(Dispatchers.Main) { error = "Could not save connection securely. Keep the app open or import again next time." } }
                    finally { privateKey.fill(0) }
                }
                nextDelay = if (saveUrgent) 150L else 250L
            } while (saveDirty)
        }
    }
    private fun cacheVisibleHistory() {
        if (selected.isNotBlank()) {
            val page = visibleHistory ?: CachedHistory(emptyList(), "", "")
            historyCache.remember(selected, page.copy(entries = messages, revision = ""))
        }
    }

    internal suspend fun attachmentFile(file: Attachment): java.io.File = withContext(Dispatchers.IO) {
        if (connecting) kotlinx.coroutines.withTimeout(20000) {
            androidx.compose.runtime.snapshotFlow { connected || !connecting }.first { it }
        }
        check(connected) { "Reconnect to open this attachment." }
        val host = config ?: error("Reconnect to open this attachment.")
        val cache = java.io.File(getApplication<Application>().cacheDir, "attachment-preview")
        transport?.downloadAttachment(file, cache, host.toString(), currentCoroutineContext().let { job -> { job.ensureActive() } }) ?: error("Reconnect to open this attachment.")
    }
    private fun cancelAutoReconnect() {
        autoReconnectJob?.cancel()
        autoReconnectJob = null
        autoReconnectAttempts = 0
        reconnecting = false
        getApplication<ModexApplication>().stopConnectionServiceIfIdle()
    }
    internal val shouldRecoverOnForeground: Boolean
        get() = shouldRecoverSessionOnForeground(
            reconnectAllowed = reconnectAllowed,
            manualDisconnect = manualDisconnect,
            hadUnexpectedDrop = hadUnexpectedDrop,
            reconnecting = reconnecting,
        )

    private fun probeActiveTransport(timeoutMs: Long, refreshAfter: Boolean) {
        val active = transport ?: return
        if (refreshAfter) probeNeedsRefresh.set(true)
        if (!probedTransport.compareAndSet(null, active)) return
        viewModelScope.launch(Dispatchers.IO) {
            var alive = false
            try {
                alive = active.probeAlive(timeoutMs)
                if (alive && probeNeedsRefresh.getAndSet(false)) {
                    withContext(Dispatchers.Main) {
                        if (transport === active && connected) {
                            (runningThreads + selected).filter { it.isNotBlank() }.take(32).forEach(::observe)
                            if (selected.isNotBlank() && ownedThread == selected && sessionCapabilities.sessionStatus) {
                                refreshSessionStatus(force = false, silent = true)
                            }
                        }
                    }
                }
            } finally {
                if (!alive) probeNeedsRefresh.set(false)
                probedTransport.compareAndSet(active, null)
            }
        }
    }

    internal fun onNetworkChanged() {
        if (!getApplication<ModexApplication>().appInForeground) return
        if (connected) {
            probeActiveTransport(timeoutMs = 4_000L, refreshAfter = false)
            return
        }
        if (!connecting && shouldRecoverOnForeground) {
            savedConnection?.let { saved ->
                cancelAutoReconnect()
                reconnecting = true
                connectInternal(saved, fromAutoReconnect = true)
            }
        }
    }

    fun foreground() {
        if (connected) {
            // Actively probe half-open sockets before firing observe() so blackholed tunnels recover fast.
            probeActiveTransport(timeoutMs = 3_500L, refreshAfter = true)
            return
        }
        if (reconnectAllowed && !connected && !connecting) {
            savedConnection?.let { saved ->
                val recoveringDrop = reconnecting || hadUnexpectedDrop
                cancelAutoReconnect()
                if (recoveringDrop) reconnecting = true
                connectInternal(saved, fromAutoReconnect = recoveringDrop)
            }
        }
    }
    fun forget() {
        hadUnexpectedDrop = false
        cancelAutoReconnect()
        clientId = generateClientId()
        promptDrafts.clear()
        attachments.clear(); sentAttachmentPaths.clear(); steeringDrafts.clear(); modelChoices = emptyMap(); hostChoice = ModelChoice()
        disconnect(); transport = null; connected = false; connecting = false; projectCreating = false; reconnectAllowed = false; saveDirty = false; saveUrgent = false; saveJob?.cancel()
        historyCache.clear(); lastThread = ""; ownedThread = ""
        saved.clear(); key?.fill(0); key = null; keyLoaded = false; savedConnection = null
        attachSynced = false
        threadWorkspaces = emptyMap(); selectedWorkspace = ""; titles = emptyMap(); antigravityTitleEventRequests.clear(); projects = emptyList(); projectMembership = emptyMap(); projectStatus = ""; defaultProjectsDir = ""; lastProjectParent = ""; expandedProjects = emptyList(); projectCreateError = ""; createdProjectEvent = null; projectCreateRequests.clear()
        sharedThreadPages.reset(); lastThreadsRefreshedAtMs = 0L; threadAgents = emptyMap()
        resetCatalogueCache(clearVisible = true)
        journal = JournalState(); config = null; savedConnection = null; pending.clear(); handledPlans = emptySet(); planSending = false; sessions.reset(); decisions = emptyList(); answeringDecisionIds = emptySet(); threads = emptyList()
    }
    private fun syncHistoryLoadingFlags() {
        historyLoading = selectionRequests.isNotEmpty() || historyRequests.values.any { it.mode == HistoryMode.LATEST }
        olderHistoryLoading = historyRequests.values.any {
            it.mode == HistoryMode.OLDER || (it.mode == HistoryMode.JUMP_OLDER && it.jumpGeneration == jumpGeneration)
        }
        historyJumpLoading = historyRequests.values.any { it.mode == HistoryMode.JUMP && it.jumpGeneration == jumpGeneration }
    }
    private fun loadHistory(older: Boolean = false) {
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
            HistoryMode.JUMP -> ""
        }
        if (older && (cursor.isBlank() || olderHistoryLoading || historyLoading || historyJumpLoading)) return
        if (older) { olderHistoryLoading = true; error = "" } else historyLoading = true
        val gen = if (mode == HistoryMode.JUMP_OLDER) jumpGeneration else 0L
        val params = withWorkspace(JSONObject().put("thread_id", selected).put("include_turns", true).put("limit", 10), selectedWorkspace)
        if (cursor.isNotBlank()) params.put("cursor", cursor)
        request("threads/read", params, selected)?.let {
            historyRequests[it] = HistoryRequest(
                thread = selected,
                cursor = cursor,
                activity = sessions.activityVersion(selected),
                before = if (mode == HistoryMode.LATEST) messages else emptyList(),
                mode = mode,
                jumpGeneration = gen,
            )
        } ?: syncHistoryLoadingFlags()
    }
    fun loadOlderHistory() = loadHistory(true)
    internal fun jumpToPrompt(anchor: PromptAnchor) {
        if (!connected || selected.isBlank() || ownedThread != selected ||
            historyLoading || olderHistoryLoading || historyJumpLoading ||
            anchor.cursor.isBlank()) return
        val gen = ++jumpGeneration
        historyJumpLoading = true
        error = ""
        val params = withWorkspace(
            JSONObject().put("thread_id", selected).put("include_turns", true).put("limit", 10).put("cursor", anchor.cursor),
            selectedWorkspace,
        )
        request("threads/read", params, selected)?.let {
            historyRequests[it] = HistoryRequest(
                thread = selected,
                cursor = anchor.cursor,
                activity = sessions.activityVersion(selected),
                before = emptyList(),
                mode = HistoryMode.JUMP,
                jumpGeneration = gen,
                jumpTargetId = anchor.id,
            )
        } ?: syncHistoryLoadingFlags()
    }
    internal fun returnToLatestHistory() {
        jumpGeneration++
        jumpedHistory = null
        jumpedScrollTargetId = ""
        syncHistoryLoadingFlags()
    }
    internal val agentConversation = AgentConversation()

    internal fun openAgent(agent: AgentTimeline) {
        if (!connected || selected.isBlank() || !canOpenAgentConversation(sessionAgent, agent) ||
            messages.none { entry -> entry.agentActivity?.targets?.any { it.id == agent.id } == true }) return
        agentConversation.open(agent)
        loadAgentHistory()
    }

    internal fun openOrchestratorStep(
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
        loadAgentHistory()
    }

    internal fun loadAgentHistory(older: Boolean = false) {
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

    private fun leaveSession() {
        agentConversation.close()
        cacheVisibleHistory()
        selectionGeneration++
        settingsRevision++
        modelRevision++
        handledPlans += pending.values.filter { it.first == "plans/respond" }.map { it.second }
        planSending = false
        references.clear()
        nativeCommands.clear()
        workspaceFiles.clear()
        if (selected.isNotBlank()) lastThread = selected
        ownedThread = ""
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
        jumpGeneration++; jumpedHistory = null; latestPromptAnchor = null; historyJumpLoading = false; jumpedScrollTargetId = ""
    }
    fun importKey(bytes: ByteArray) {
        require(!connected && !connecting && bytes.size in 1..(256 * 1024))
        key?.fill(0); key = bytes; keyLoaded = true
    }
    private fun failPendingNotificationCallbacks(reason: String = "Connection closed") {
        notificationRouter.failAll(reason)
    }
    private fun clearJournalState(replacement: JournalState = JournalState()) {
        failPendingNotificationCallbacks("Connection reset")
        cancelExternalThreadsRefresh()
        leaveSession()
        reconnectThread = ""
        hadUnexpectedDrop = false
        journal = replacement
        pending.clear()
        queuedAnswerRequests.clear()
        sentAttachmentPaths.clear(); steeringDrafts.clear()
        threadListLoading = false
        threadListStatus = ""
        lastThreadsRefreshedAtMs = 0L
        pendingProjects = null
        sharedThreadPages.reset()
        resetCatalogueCache(clearVisible = true)
        agentsLoading = false
        agentsDiscovered = false
        titles = emptyMap()
        threads = emptyList()
        sessions.reset()
        selectedWorkspace = ""
        threadWorkspaces = emptyMap()
        decisions = emptyList()
        answeringDecisionIds = emptySet()
        error = ""
    }
    fun configure(value: Connection): Boolean {
        if (!value.isValid()) { error = INVALID_CONNECTION; return false }
        if (!keyLoaded) { error = "Import an unencrypted SSH private key first."; return false }
        val previous = config
        if (previous != value) {
            cancelAutoReconnect()
            if (connected || connecting) disconnect()
        }
        if (previous != null && (previous.pin != value.pin || previous.user != value.user || previous.state != value.state)) {
            clearJournalState(); handledPlans = emptySet(); planSending = false; historyCache.clear(); lastThread = ""; modelChoices = emptyMap(); hostChoice = ModelChoice()
            promptDrafts.clear()
            attachments.clear(); projects = emptyList(); projectMembership = emptyMap(); threadAgents = emptyMap(); defaultProjectsDir = ""; lastProjectParent = ""; expandedProjects = emptyList(); projectCreateError = ""; createdProjectEvent = null; projectCreateRequests.clear()
            orchestratorState.resetState()
            hostOps.resetHostReloadState()
            hostOps.resetHostStorageState()
            hostOps.resetHostUpdateState()
            hostOps.resetHostDoctorState()
        }
        config = value; savedConnection = value; error = ""; persist()
        getApplication<ModexApplication>().apply {
            connections.updateHostMeta(storageName, connection = value)
            pushManager.sync()
        }
        return true
    }
    fun connect(value: Connection) {
        cancelAutoReconnect()
        connectInternal(value, fromAutoReconnect = false)
    }
    private fun connectInternal(value: Connection, fromAutoReconnect: Boolean) {
        if (connected || connecting) return
        connectFailure = ""
        if (key == null) {
            reconnecting = false
            error = "Import an unencrypted SSH private key first."
            connectFailure = error
            return
        }
        if (!configure(value)) { reconnecting = false; connectFailure = error; return }
        invalidateSessionRequests()
        leaveSession()
        config = value; savedConnection = value; reconnectAllowed = true; manualDisconnect = false; error = ""; connecting = true
        if (fromAutoReconnect) reconnecting = true
        backendCapabilities = BackendCapabilities.LegacyCodex
        try { getApplication<Application>().startForegroundService(Intent(getApplication(), ConnectionService::class.java)) }
        catch (_: Exception) {
            error = "Android could not start the connection service. Open Modex and connect again."
            connectFailure = error; connecting = false; reconnecting = false
            return
        }
        persist()
        val current = SshTransport(); transport = current
        val copy = key!!.copyOf()
        val originalJournal = journal
        val attachClientId = clientId
        viewModelScope.launch(Dispatchers.IO) {
            var everConnected = false
            var retryableFailure = false
            var pendingError = ""
            val signalChannel = kotlinx.coroutines.channels.Channel<StreamSignal>(capacity = 256)
            val consumerError = java.util.concurrent.atomic.AtomicReference<Exception?>(null)
            val consumerJob = viewModelScope.launch(Dispatchers.Main.immediate) {
                try {
                    for (signal in signalChannel) {
                        if (transport !== current) break
                        when (signal) {
                            is StreamSignal.Hello -> {
                                val capabilities = signal.capabilities
                                val recovering = signal.recovering
                                everConnected = true
                                hadUnexpectedDrop = false
                                autoReconnectJob?.cancel()
                                autoReconnectJob = null
                                autoReconnectAttempts = 0
                                reconnecting = false
                                attachSynced = false
                                backendCapabilities = capabilities
                                if (capabilities.runtimes.isNotEmpty()) sharedThreadPages.setAgents(capabilities.runtimes)
                                if (!capabilities.sessionLifecycle) archived = false
                                if (recovering) {
                                    val uncertain = pending.values.any {
                                        it.first in setOf(
                                            "turn/start", "turn/steer", "turn/interrupt",
                                            "decision/respond", "plans/respond", "threads/permissions",
                                            "threads/goal/set", "threads/goal/clear", "checkpoints/restore",
                                            "git/stage", "git/discard", "git/checkout", "git/stash", "git/commit", "git/push",
                                            "accounts/switch", "accounts/create", "accounts/delete", "orchestrator/config/set",
                                            "orchestrator/run/start", "orchestrator/run/approve", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup",
                                        )
                                    }
                                    val uncertainOrch = pending.values.any { it.first.startsWith("orchestrator/run/") }
                                    invalidateSessionRequests()
                                    clearJournalState(signal.journal)
                                    if (uncertain) error = "Session reconnected. Review the conversation before repeating any action whose result was unclear."
                                    persist()
                                    orchestratorState.resetState(preserveActiveRun = capabilities.orchestratorRuns)
                                    if (uncertainOrch) {
                                        orchestratorState.orchestratorRunError = "Session reconnected. Refresh the Orchestrator run before repeating an action whose result was unclear."
                                    }
                                } else {
                                    orchestratorState.resetState(preserveActiveRun = false)
                                }
                                hostOps.resetHostReloadState()
                                hostOps.resetHostStorageState()
                                hostOps.resetHostUpdateState()
                                hostOps.resetHostDoctorState()
                                if (isHostDrainingError(error)) error = ""
                                val resumeThread = if (recovering) "" else reconnectThread
                                if (recovering) reconnectThread = ""
                                connecting = false; connected = true; usingRelay = current.usingRelay; threadListLoading = false
                                resetCatalogueCache(clearVisible = true)
                                val defaultAgent = defaultChatAgent(capabilities)
                                chatAgents = listOf(ChatAgent(defaultAgent, capabilities.label, true))
                                agentsLoading = false
                                agentsDiscovered = false
                                // Prioritize project and session lists ahead of slower readiness probes.
                                refreshThreads()
                                if (capabilities.orchestratorRuns) orchestratorState.refreshRuns()
                                request("status", JSONObject())
                                scopeNewChat(defaultAgent, "")
                                runningThreads.filterNot { orchestratorState.isStepThread(it) }.take(32).forEach(::observe)
                                if (resumeThread.isNotBlank()) {
                                    select(resumeThread)
                                    reconnectThread = resumeThread
                                }
                            }
                            is StreamSignal.Frame -> {
                                signal.journal.frame(signal.frame) { apply(it) }
                                schedulePersist(urgent = !isStreamingDeltaFrame(signal.frame))
                            }
                        }
                    }
                } catch (cancelled: kotlinx.coroutines.CancellationException) {
                    throw cancelled
                } catch (err: Exception) {
                    consumerError.compareAndSet(null, err)
                    signalChannel.close(err)
                    current.close()
                } finally {
                    signalChannel.close()
                }
            }
            fun enqueueSignal(signal: StreamSignal) {
                while (true) {
                    if (!isActive || current.isClosed) {
                        throw (consumerError.get() ?: java.io.IOException("Stream closed"))
                    }
                    val sent = signalChannel.trySend(signal)
                    if (sent.isSuccess) return
                    if (sent.isClosed) {
                        throw (consumerError.get() ?: java.io.IOException("Stream consumer stopped"))
                    }
                    if (Thread.currentThread().isInterrupted) throw InterruptedException("Stream interrupted")
                    Thread.sleep(5)
                }
            }
            try {
                fun attach(targetJournal: JournalState, recovering: Boolean) = current.open(
                    value,
                    copy,
                    targetJournal,
                    onHello = { capabilities ->
                        enqueueSignal(StreamSignal.Hello(capabilities, targetJournal, recovering))
                    },
                    onFrame = { frame ->
                        enqueueSignal(StreamSignal.Frame(frame, targetJournal))
                    },
                    clientId = attachClientId,
                )
                try {
                    try {
                        attach(originalJournal, recovering = false)
                    } catch (rejected: ConnectionFailure) {
                        if (!rejected.recoverJournal || originalJournal.instance == null) throw rejected
                        withContext(Dispatchers.Main) { check(transport === current && connecting) }
                        attach(JournalState(), recovering = true)
                    }
                } finally {
                    signalChannel.close()
                    consumerJob.join()
                }
                consumerError.get()?.let { throw it }
            } catch (cancelled: kotlinx.coroutines.CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                val effective = consumerError.get() ?: failure
                val classified = effective as? ConnectionFailure
                retryableFailure = classified?.retryable == true
                pendingError = classified?.message ?: "Connection stopped while applying session data. Reconnect to observe; do not resend uncertain prompts."
            } finally {
                copy.fill(0)
                withContext(Dispatchers.Main) { if (transport === current) {
                    val wasConnecting = connecting
                    val wasConnectedOrRetrying = everConnected || fromAutoReconnect
                    val droppedThread = if ((connected || wasConnectedOrRetrying) && reconnectAllowed) selected.ifBlank { reconnectThread } else ""
                    val app = getApplication<ModexApplication>()
                    val willRetry = pendingError.isNotBlank() && shouldAutoReconnect(
                        appInForeground = app.appInForeground,
                        reconnectAllowed = reconnectAllowed,
                        manualDisconnect = manualDisconnect,
                        wasConnectedOrRetrying = wasConnectedOrRetrying,
                        retryable = retryableFailure,
                        attempt = autoReconnectAttempts,
                    )
                    val wasProjectCreating = projectCreating
                    connected = false; usingRelay = false; connecting = false; transport = null; threadListLoading = false; projectCreating = false; agentsLoading = false; agentsDiscovered = false; attachSynced = false
                    projectCreateRequests.clear()
                    if (wasProjectCreating) {
                        projectCreateError = "Connection dropped before creation was confirmed. Reconnect and tap Create project again to safely retry."
                    }
                    invalidateSessionRequests(); failPendingNotificationCallbacks("Connection dropped"); leaveSession()
                    hostOps.resetHostReloadState()
                    hostOps.resetHostStorageState()
                    hostOps.resetHostUpdateState()
                    hostOps.resetHostDoctorState()
                    if (droppedThread.isNotBlank()) reconnectThread = droppedThread
                    hadUnexpectedDrop = nextUnexpectedDropState(
                        wasConnectedOrRetrying = wasConnectedOrRetrying,
                        reconnectAllowed = reconnectAllowed,
                        manualDisconnect = manualDisconnect,
                        retryable = retryableFailure,
                        pendingError = pendingError,
                    )
                    if (willRetry) {
                        val delayMs = nextAutoReconnectDelayMs(autoReconnectAttempts)!!
                        autoReconnectAttempts++
                        reconnecting = true
                        error = ""
                        autoReconnectJob?.cancel()
                        autoReconnectJob = viewModelScope.launch {
                            kotlinx.coroutines.delay(delayMs)
                            if (!connected && !connecting && reconnectAllowed && !manualDisconnect && app.appInForeground) {
                                savedConnection?.let { connectInternal(it, fromAutoReconnect = true) }
                            } else if (!connected && !connecting) {
                                reconnecting = false
                                app.stopConnectionServiceIfIdle()
                            }
                        }
                    } else {
                        reconnecting = false
                        autoReconnectAttempts = 0
                        if (pendingError.isNotBlank() && reconnectAllowed) {
                            error = pendingError
                            if (wasConnecting && !fromAutoReconnect) connectFailure = pendingError
                        }
                    }
                    persist()
                    app.stopConnectionServiceIfIdle()
                } }
            }
        }
    }
    fun prepareKeyImport() {
        cancelAutoReconnect()
        if (connected || connecting) disconnect()
        else reconnectAllowed = false
    }
    fun disconnect() {
        hadUnexpectedDrop = false
        cancelAutoReconnect()
        reconnectAllowed = false
        attachSynced = false
        manualDisconnect = true
        reconnectThread = ""
        connectFailure = ""
        knownSubagentIds.clear()
        orchestratorState.clearKnownStepIds()
        val current = transport; transport = null; connected = false; usingRelay = false; connecting = false; projectCreating = false; agentsLoading = false; agentsDiscovered = false
        orchestratorState.resetState()
        hostOps.resetHostReloadState()
        hostOps.resetHostStorageState()
        hostOps.resetHostUpdateState()
        hostOps.resetHostDoctorState()
        invalidateSessionRequests(); failPendingNotificationCallbacks("Disconnected"); leaveSession(); current?.close(); persist()
        getApplication<ModexApplication>().stopConnectionServiceIfIdle()
    }
    fun create(model: String, mode: String, effort: String = "", workspace: String = "", projectId: String = "", agent: String = "") {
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
        clearSelection()
        lastThread = ""
        val runtimeDefault = runtimeDefaultModel(runtime)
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
    fun clearProjectCreateError() {
        projectCreateError = ""
    }
    fun consumeCreatedProjectEvent(nonce: Long) {
        if (createdProjectEvent?.nonce == nonce) createdProjectEvent = null
    }
    fun refreshProjects() {
        if (!connected || !backendCapabilities.projects) return
        projectCursors.clear()
        pendingProjects = mutableListOf()
        request("projects/list", JSONObject().put("limit", 100))
    }
    fun createProject(
        name: String,
        workspace: String,
        createDir: Boolean = false,
        initGit: Boolean = false,
        openNewChat: Boolean = false,
        idempotencyKey: String = java.util.UUID.randomUUID().toString(),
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
    fun toggleProjectExpanded(projectId: String) {
        val next = toggleExpandedProject(expandedProjects, projectId)
        if (next == expandedProjects) return
        expandedProjects = next
        schedulePersist(urgent = false)
    }
    fun deleteProject(projectId: String, confirmed: Boolean = false) {
        if (!backendCapabilities.projectDeletion || !connected || !confirmed || projectId.isBlank() || projectId in actionProjects) return
        if (projects.none { it.id == projectId }) return
        error = ""
        request("projects/delete", JSONObject().put("project_id", projectId).put("confirm", true), projectId)?.let {
            actionProjects += projectId
        }
    }
    fun select(id: String) {
        if (!shouldSelectSession(connected, id, lastThread, historyLoading, switching())) return
        clearSelection()
        lastThread = id
        request("threads/resume", withWorkspace(JSONObject().put("thread_id", id), threadWorkspaces[id].orEmpty()), id)
            ?.let { selectionRequests += it }
            ?: run { historyLoading = false }
    }
    private fun clearSelection() {
        leaveSession()
        attachments.clearError()
        promptDrafts.clearError()
        reconnectThread = ""
        selectedWorkspace = ""
        takeoverThread = ""
        error = ""
        historyLoading = true
    }
    fun takeOver() {
        val target = takeoverThread
        if (!backendCapabilities.takeover || !connected || target.isBlank() || busy || historyLoading || switching()) return
        takeoverThread = ""
        error = ""
        historyLoading = true
        request("threads/takeover", withWorkspace(JSONObject().put("thread_id", target).put("confirm", true), threadWorkspaces[target].orEmpty()), target)?.let { selectionRequests += it }
            ?: run { historyLoading = false }
    }
    private fun invalidateSessionRequests() {
        cancelExternalThreadsRefresh()
        listGeneration++; listRequests.clear(); lifecycleRequests.clear(); actionThreads = emptySet(); actionProjects = emptySet()
        sharedThreadPages.cancelPending(); catalogueRequests.invalidate(); pendingProjects = null
        catalogueCursors.clear(); pendingCatalogueEntries.clear(); catalogueBackgroundRefresh.clear(); newChatModelsLoading = false
        observationRequests.clear(); observationAgain.clear(); threadListLoading = false
        orchestratorState.invalidatePendingRequests()
    }
    fun showArchived(value: Boolean) {
        val archivedSupported = backendCapabilities.sessionLifecycle ||
            chatAgents.any { runtimeCapabilities(backendCapabilities, chatAgents, it.id).archivedList }
        if (!archivedSupported) return
        if (archived == value) return
        archived = value; listGeneration++; threadListLoading = false; lastThreadsRefreshedAtMs = 0L
        threads = emptyList(); nextCursor = null; error = ""
        refreshThreads(clearExisting = true)
    }
    internal fun rename(target: String, newName: String) {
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
    internal fun lifecycle(action: String, target: String, confirmed: Boolean = false, messageId: String = "") {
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

    internal fun forkFromMessage(target: String, messageId: String) {
        val cleanMessageId = messageId.trim()
        if (cleanMessageId.isEmpty()) return
        lifecycle("fork", target, messageId = cleanMessageId)
    }
    private fun observe(target: String) {
        if (!connected || target.isBlank() || legacyIsSubagentThreadId(target) || target in knownSubagentIds || orchestratorState.isStepThread(target)) return
        if (observationRequests.values.any { it.first == target }) { observationAgain += target; return }
        if (observationRequests.size >= 32) return
        val params = withWorkspace(JSONObject().put("thread_id", target).put("include_turns", true).put("limit", 10), threadWorkspaces[target].orEmpty())
        request("threads/read", params, target)?.let { observationRequests[it] = target to sessions.activityVersion(target) }
    }
    fun refreshThreadsIfStale(maxAgeMs: Long = 45_000L) {
        if (!connected || threadListLoading) return
        val hasCached = threads.isNotEmpty() || projects.isNotEmpty()
        if (hasCached && lastThreadsRefreshedAtMs > 0L && (System.currentTimeMillis() - lastThreadsRefreshedAtMs) < maxAgeMs) return
        refreshThreads(clearExisting = false)
    }
    fun refreshThreads() = refreshThreads(clearExisting = false)
    private fun refreshThreads(clearExisting: Boolean) {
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
            request("projects/list", JSONObject().put("limit", 100))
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
    fun more() {
        if (!connected || threadListLoading) return
        if (backendCapabilities.runtimeRouting) {
            sharedThreadPages.moreTargets().forEach { (agent, cursor) ->
                request("threads/list", threadsListParams(agent, archived, cursor, routed = true), agent)?.let { sharedThreadPages.begin(it, agent, cursor) }
            }
            threadListLoading = sharedThreadPages.loading
        } else nextCursor?.let { threadListLoading = true; request("threads/list", threadsListParams(defaultChatAgent(backendCapabilities), archived, it, routed = false), "more")?.let { request -> listRequests[request] = listGeneration } }
    }
    internal fun send(text: String, model: String, effort: String = "", references: List<PromptReference> = emptyList()): Boolean {
        val agent = sessionAgent
        val capabilities = sessionCapabilities
        val usesSessionOptions = capabilities.sessionOptions
        val selectedReferences = if (capabilities.references) referencesInText(text, references) else emptyList()
        if (selectedReferences.size > 8) return false
        val files = attachments.drafts[selected].orEmpty()
        val choice = resolveModelChoice(ModelChoice(model.ifBlank { sessionModel }, effort.ifBlank { if (model.isBlank() || model == sessionModel) sessionEffort else "" }), null, runtimeDefaultModel(agent), models)
        val target = activeTurnId
        if (!connected || steerSending || (busy && (activeTurnId.isBlank() || stopping || !capabilities.steer)) || modeChanging || permissionsWorking || planResponding || attachments.working || historyLoading || switching() || selected.isEmpty() || ownedThread != selected || (text.isBlank() && files.isEmpty()) || !validModelId(model) || !validEffort(effort)) return false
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
            turnSteerParams(selected, target, text, selectedWorkspace, if (capabilities.steerAttachments) files else emptyList())
        } else withWorkspace(capabilities.supportedTurnStartParams(selected, text, choice.model, choice.effort, files, selectedReferences), selectedWorkspace)
        if (target.isNotEmpty()) {
            val steerParams = if (!capabilities.turnModelOverride) params else params.put("turn_id", target)
            val id = request("turn/steer", steerParams, selected) ?: return false
            attachments.clearError()
            promptDrafts.clearError()
            if (jumpedHistory != null) returnToLatestHistory()
            steeringDrafts[id] = SteeringDraft(selected, promptDrafts[selected], target)
            sentAttachmentPaths[id] = selected to files.map { it.path }.toSet()
            return false // Clear the draft only after the host confirms receipt.
        }
        val id = request("turn/start", params, selected) ?: return false
        if (backendCapabilities.runtimeRouting && selected in threads) {
            sharedThreadPages.touch(selected, System.currentTimeMillis())
            threads = sharedThreadPages.ids
        }
        attachments.clearError()
        promptDrafts.clearError()
        if (jumpedHistory != null) returnToLatestHistory()
        sessions.sent(ChatEntry(role = "You", text = text, attachments = files))
        sentAttachmentPaths[id] = selected to files.map { it.path }.toSet()
        if (usesSessionOptions) {
            steeringDrafts[id] = SteeringDraft(selected, promptDrafts[selected])
            return false
        }
        return true
    }
    fun stop() {
        if (!connected || historyLoading || switching()) return
        val target = sessions.requestStop() ?: return
        request("turn/interrupt", withWorkspace(target, selectedWorkspace), target.toString())
    }
    private fun hasInFlightSessionStatus(): Boolean = sessionRequests.any { (request, value) ->
        pending[request]?.first == "threads/status" && value.thread == selected && value.generation == selectionGeneration
    }
    private fun hasVisibleSessionStatusLoading(): Boolean = sessionRequests.any { (request, value) ->
        pending[request]?.first == "threads/status" && value.thread == selected && value.generation == selectionGeneration && !value.silent
    }
    fun refreshSessionStatus(force: Boolean = false, silent: Boolean = false) {
        if (!sessionCapabilities.sessionStatus || !connected || selected.isBlank() || ownedThread != selected || hasInFlightSessionStatus() || modeChanging) return
        val effectiveSilent = silent && sessionStatus != null
        if (!effectiveSilent) {
            sessionStatusLoading = true
            sessionStatusError = ""
        }
        val params = withWorkspace(JSONObject().put("thread_id", selected), selectedWorkspace)
        if (force) params.put("force_reload", true)
        request("threads/status", params, selected)?.let {
            sessionRequests[it] = SessionRequest(selected, selectionGeneration, settingsRevision, quotaRevision, contextRevision, silent = effectiveSilent)
        } ?: run { sessionStatusLoading = hasVisibleSessionStatusLoading() }
    }
    fun refreshGoal() {
        if (!sessionCapabilities.goals || !connected || selected.isBlank() ||
            ownedThread != selected || goalLoading || goalWorking || switching()) return
        goalLoading = true; goalError = ""
        request("threads/goal/get", goalThreadParams(selected, selectedWorkspace), selected)?.let {
            goalRequests[it] = GoalRequest(selected, selectionGeneration, goalRevision, mutation = false)
        } ?: run { goalLoading = false }
    }

    fun setGoal(objective: String = "", budget: String = "", status: String = "") {
        if (!sessionCapabilities.goals || !connected || selected.isBlank() ||
            ownedThread != selected || goalLoading || goalWorking || goalUncertain || historyLoading || switching()) return
        val params = runCatching { goalSetParams(selected, selectedWorkspace, objective, budget, status) }.getOrNull() ?: return
        goalWorking = true; goalError = ""
        request("threads/goal/set", params, selected)?.let {
            goalRequests[it] = GoalRequest(selected, selectionGeneration, goalRevision, mutation = true)
        } ?: run { goalWorking = false }
    }

    fun clearGoal() {
        if (!sessionCapabilities.goals || !connected || selected.isBlank() ||
            ownedThread != selected || goal == null || goalLoading || goalWorking || goalUncertain || historyLoading || switching()) return
        goalWorking = true; goalError = ""
        request("threads/goal/clear", goalThreadParams(selected, selectedWorkspace), selected)?.let {
            goalRequests[it] = GoalRequest(selected, selectionGeneration, goalRevision, mutation = true)
        } ?: run { goalWorking = false }
    }

    private fun applyGoalResponse(method: String, request: GoalRequest?, frame: JSONObject) {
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
    fun refreshAntigravityOptions() = requestAntigravityOptions()

    fun bindOrchestratorScope(runId: String) {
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
            previewState.resetTransientState(closeTunnel = hadPreviousScope && previewState.activeTunnel != null)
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

    fun clearOrchestratorScopes() {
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
            previewState.resetTransientState(closeTunnel = previewState.activeTunnel != null)
            if (connected && selected.isNotBlank() && sessionCapabilities.previewTunnel) {
                previewState.refreshTargets(silent = true)
            }
        }
    }

    private fun handleOrchestratorRunUpdatedEvent(updated: OrchestratorRun, prevRun: OrchestratorRun?) {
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
            getApplication<ModexApplication>().notifier.onLocalOrchestratorRunEvent(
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
                    bindOrchestratorScope(updated.id)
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

    fun refreshCheckpoints() = checkpointState.refreshCheckpoints()
    fun previewCheckpoint(checkpointId: String) = checkpointState.previewCheckpoint(checkpointId)
    fun clearCheckpointPreview() = checkpointState.clearCheckpointPreview()
    fun restoreCheckpoint(checkpointId: String) = checkpointState.restoreCheckpoint(checkpointId)
    fun dismissRestoredBanner() = checkpointState.dismissRestoredBanner()

    fun refreshGitStatus(silent: Boolean = false) = gitState.refreshStatus(silent)
    fun loadGitFileDiff(path: String, staged: Boolean) = gitState.loadFileDiff(path, staged)
    fun clearGitActiveDiff() = gitState.clearActiveDiff()
    fun refreshGitBranches(silent: Boolean = false) = gitState.refreshBranches(silent)
    fun refreshGitStashes(silent: Boolean = false) = gitState.refreshStashes(silent)
    fun stageGitFiles(paths: List<String> = emptyList(), all: Boolean = false, unstage: Boolean = false) =
        gitState.stageFiles(paths, all, unstage)
    fun discardGitFile(path: String, untracked: Boolean) = gitState.discardFile(path, untracked)
    fun checkoutGitBranch(branch: String, create: Boolean = false) = gitState.checkoutBranch(branch, create)
    fun stashGitAction(
        action: String,
        message: String = "",
        ref: String = "",
        includeUntracked: Boolean = false,
        confirm: Boolean = false,
    ) = gitState.stashAction(action, message, ref, includeUntracked, confirm)
    fun commitGitStaged(message: String, signoff: Boolean = false) = gitState.commitStaged(message, signoff)
    fun pushGitBranch(setUpstream: Boolean = false) = gitState.pushCurrentBranch(setUpstream)
    fun clearGitFeedback() = gitState.clearFeedback()

    fun refreshPreviewTargets(silent: Boolean = false) = previewState.refreshTargets(silent)
    fun registerPreviewPort(
        port: Int,
        label: String = "",
        autoOpen: Boolean = true,
        initialPath: String = "/",
        switchToPane: Boolean = false,
    ) = previewState.registerPort(port, label, autoOpen, initialPath, switchToPane)
    fun unregisterPreviewTarget(targetId: String) = previewState.unregisterTarget(targetId)
    internal fun openPreviewTarget(
        target: PreviewTarget,
        initialPath: String = "/",
        switchToPane: Boolean = false,
    ) = previewState.openTarget(target, initialPath, switchToPane)
    internal fun openLocalPreviewUrl(link: PreviewLoopbackLink) = previewState.openLocalUrl(link)
    fun dismissPreviewSuggestion(port: Int) = previewState.dismissSuggestion(port)
    fun markPreviewReloaded() = previewState.markReloaded()
    fun askAgentToStartApp(): Boolean = previewState.askAgentToStartApp()
    fun closePreviewTunnel(dismissPort: Boolean = false) = previewState.closeTunnel(dismissPort)
    fun clearPreviewAnnotationError() = previewState.clearAnnotationError()
    internal fun sendPreviewAnnotation(submission: PreviewAnnotationSubmission) = previewState.sendAnnotation(submission)

    fun setAntigravityOption(id: String, value: String) = requestAntigravityOptions(id, value)

    fun allKnownOrchStepThreadIds(): Set<String> = orchestratorState.allKnownStepThreadIds()
    fun orchestratorRunNavTargetForStepThread(threadId: String): Pair<String, String>? =
        orchestratorState.navTargetForStepThread(threadId)

    fun refreshHostReloadStatus(silent: Boolean = false, forceCancelInFlight: Boolean = false) =
        hostOps.refreshHostReloadStatus(silent, forceCancelInFlight)
    fun startHostReload() = hostOps.startHostReload()
    fun cancelHostReload() = hostOps.cancelHostReload()
    fun refreshHostStorage() = hostOps.refreshHostStorage()
    internal fun previewHostStorageCleanup(options: HostStorageCleanupOptions) = hostOps.previewHostStorageCleanup(options)
    internal fun runHostStorageCleanup(options: HostStorageCleanupOptions) = hostOps.runHostStorageCleanup(options)
    fun clearHostStoragePreview() = hostOps.clearHostStoragePreview()
    fun checkHostUpdate() = hostOps.checkHostUpdate()
    internal fun applyHostUpdate(version: String = "", reload: Boolean = true) = hostOps.applyHostUpdate(version, reload)
    fun runHostDoctor(noNetwork: Boolean = false) = hostOps.runHostDoctor(noNetwork)

    private fun refreshAgentsCatalogue() {
        if (!connected || !backendCapabilities.agentDiscovery) return
        val fallback = defaultChatAgent(backendCapabilities)
        val key = "new-agents"
        catalogueRequests.select(key, RuntimeScope(fallback, ""))
        agentsLoading = true
        request("agents/list", agentsListParams(""), key)?.let { catalogueRequests.begin(it, key) }
            ?: run { agentsLoading = false }
    }

    fun refreshAgentAccounts(refresh: Boolean = false) = orchestratorState.refreshAgentAccounts(refresh)
    fun createAgentAccount(agent: String, label: String) = orchestratorState.createAgentAccount(agent, label)
    fun switchAgentAccount(agent: String, accountId: String, integration: String = "") =
        orchestratorState.switchAgentAccount(agent, accountId, integration)
    fun deleteAgentAccount(agent: String, accountId: String) = orchestratorState.deleteAgentAccount(agent, accountId)
    fun startAgentAccountLogin(agent: String, accountId: String = "") =
        orchestratorState.startAgentAccountLogin(agent, accountId)
    fun cancelAgentAccountLogin() = orchestratorState.cancelAgentAccountLogin()
    fun dismissAgentAccountLogin() = orchestratorState.dismissAgentAccountLogin()
    fun refreshOrchestratorConfig() = orchestratorState.refreshConfig()
    fun loadOrchestratorRoleModels(agent: String, workspace: String = selectedWorkspace) =
        orchestratorState.loadRoleModels(agent, workspace)
    internal fun saveOrchestratorConfig(
        roles: Map<String, OrchestratorRoleDraft>,
        worktreeIsolation: Boolean,
        requirePlanApproval: Boolean,
        requireDeployApproval: Boolean,
        reuseRoleThreads: Boolean = true,
        softTokenBudget: Long = 0L,
    ) = orchestratorState.saveConfig(
        roles = roles,
        worktreeIsolation = worktreeIsolation,
        requirePlanApproval = requirePlanApproval,
        requireDeployApproval = requireDeployApproval,
        reuseRoleThreads = reuseRoleThreads,
        softTokenBudget = softTokenBudget,
    )
    fun setViewingOrchestratorPane(visible: Boolean) = orchestratorState.setViewingPane(visible)
    fun consumeOrchestratorPaneOpen() = orchestratorState.consumePaneOpen()
    fun clearOrchestratorRunError() = orchestratorState.clearRunError()
    fun refreshOrchestratorRuns(workspace: String = "") = orchestratorState.refreshRuns(workspace)
    fun refreshOrchestratorRun(runId: String) = orchestratorState.refreshRun(runId)
    fun openOrchestratorRun(runId: String) = orchestratorState.openRun(runId)
    fun startOrchestratorRun(
        goal: String,
        workspace: String = "",
        projectId: String = "",
        sourceThreadId: String = "",
        planSummary: String = "",
        skipPlanner: Boolean = false,
        skipDeployer: Boolean = false,
        maxReviewRounds: Int = 3,
        onSuccess: () -> Unit = {},
    ) = orchestratorState.startRun(
        goal = goal,
        workspace = workspace,
        projectId = projectId,
        sourceThreadId = sourceThreadId,
        planSummary = planSummary,
        skipPlanner = skipPlanner,
        skipDeployer = skipDeployer,
        maxReviewRounds = maxReviewRounds,
        onSuccess = onSuccess,
    )
    fun approveOrchestratorGate(runId: String, action: String, feedback: String = "") =
        orchestratorState.approveGate(runId, action, feedback)
    fun cancelOrchestratorRun(runId: String) = orchestratorState.cancelRun(runId)
    fun retryOrchestratorRun(runId: String) = orchestratorState.retryRun(runId)
    fun sendOrchestratorFollowUp(
        runId: String,
        message: String,
        replan: Boolean = false,
        onSuccess: () -> Unit = {},
    ) = orchestratorState.sendFollowUp(runId, message, replan, onSuccess)
    fun cleanupOrchestratorWorktree(runId: String) = orchestratorState.cleanupWorktree(runId)

    private fun ownsAntigravityOptions(thread: String): Boolean =
        sessionCapabilities.sessionOptions && connected && thread.isNotBlank() && thread == selected &&
            ownedThread == thread && !switching()

    private fun requestAntigravityOptions(id: String = "", value: String = "") {
        if (!ownsAntigravityOptions(selected) || agyOptionsLoading) return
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

    private fun applyAntigravityOptions(id: Long, target: String, result: JSONObject?) {
        val request = agyOptionRequest ?: return
        if (id != request.id || !ownsAntigravityOptions(target)) return
        agyOptionRequest = null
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
        if (!newerEvent) applyAntigravityOptionsSnapshot(snapshot)
        agyOptionsUncertain = false
        agyOptionsError = ""
        if (request.option == "model" && sessionCapabilities.sessionStatus) {
            refreshSessionStatus(force = false, silent = true)
        }
    }

    private fun applyAntigravityOptionsSnapshot(snapshot: AntigravityOptionsSnapshot) {
        // Native updates can precede the host saving a mode change.
        agyOptions = if (agyModeChanging && snapshot.modeRestoreRequired) {
            snapshot.options.filterNot { it.id == "mode" } + agyOptions.filter { it.id == "mode" }
        } else snapshot.options
        agyModeRestoreRequired = snapshot.modeRestoreRequired
        agyOptionsRevision++
    }
    fun sessionPermissions(profile: String = "") {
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
    fun changeSessionMode(mode: String) {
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
    internal fun respondPlan(plan: ChatEntry, action: String) {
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
    fun answer(decision: JSONObject, result: JSONObject) {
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

    internal fun dispatchNotificationDecision(
        decisionId: String,
        result: JSONObject,
        callback: (Boolean, String) -> Unit,
    ) = notificationRouter.dispatchDecision(decisionId, result, callback)

    internal fun dispatchNotificationPlan(
        threadId: String,
        turnId: String,
        itemId: String,
        workspace: String,
        action: String,
        agent: String,
        callback: (Boolean, String) -> Unit,
    ) = notificationRouter.dispatchPlan(threadId, turnId, itemId, workspace, action, agent, callback)

    internal fun dispatchNotificationReply(
        threadId: String,
        text: String,
        workspace: String,
        agent: String,
        queuedCardJson: String?,
        queuedQuestionId: String,
        callback: (Boolean, String) -> Unit,
    ) = notificationRouter.dispatchReply(threadId, text, workspace, agent, queuedCardJson, queuedQuestionId, callback)
    private fun switching() = selectionRequests.isNotEmpty()
    private fun clearAcknowledgedDraft(steering: SteeringDraft?) {
        val (thread, submitted) = steering ?: return
        if (submitted != null && promptDrafts[thread] == submitted) {
            promptDrafts.update(thread, PromptDraft())
            promptDrafts.flush()
        }
    }

    private fun request(method: String, params: JSONObject, tag: String = "", capabilities: BackendCapabilities? = null): Long? {
        if (!connected || (!backendCapabilities.supports(method) && !sessionCapabilities.supports(method) && capabilities?.supports(method) != true)) return null
        val id = sequence++; pending[id] = method to tag
        persist()
        val command = JSONObject().put("id", id).put("method", method).put("params", params)
        val destination = transport
        viewModelScope.launch(Dispatchers.IO) {
            try { destination?.send(command) ?: error("Disconnected") }
            catch (_: Exception) {
                withContext(Dispatchers.Main) {
                    if (transport === destination) {
                        if (method == "threads/read" && tag == "agent-history") {
                            pending.remove(id)
                            agentConversation.result(id, null)
                        } else if (method == "threads/read" && observationRequests.remove(id) != null) {
                            pending.remove(id)
                        } else if (method == "threads/commands") {
                            pending.remove(id)
                            nativeCommands.fail(id, selected, selectedWorkspace)
                        } else if (method == "workspace/files") {
                            pending.remove(id)
                            workspaceFiles.fail(id, tag)
                        } else if (method == "threads/options" || method == "threads/options/set") {
                            pending.remove(id)
                            applyAntigravityOptions(id, tag, null)
                        } else if (method in setOf("threads/goal/get", "threads/goal/set", "threads/goal/clear")) {
                            pending.remove(id)
                            applyGoalResponse(method, goalRequests.remove(id), JSONObject())
                        } else if (method in setOf("checkpoints/list", "checkpoints/preview", "checkpoints/restore")) {
                            pending.remove(id)
                            checkpointState.applyResponse(method, checkpointState.takeRequest(id), JSONObject())
                        } else if (method in GIT_RPC_METHODS) {
                            pending.remove(id)
                            gitState.applyResponse(
                                method,
                                gitState.takeRequest(id),
                                JSONObject().put("error", JSONObject().put("message", "Request could not be sent.")),
                            )
                        } else if (method in setOf("storage/status", "storage/cleanup")) {
                            pending.remove(id)
                            hostOps.applyHostStorageResponse(id, method, JSONObject().put("error", JSONObject().put("message", "Request could not be sent.")))
                        } else if (method in setOf("host/update/check", "host/update/apply")) {
                            pending.remove(id)
                            hostOps.applyHostUpdateResponse(id, method, JSONObject().put("error", JSONObject().put("message", "Request could not be sent.")))
                        } else if (method == "host/doctor") {
                            pending.remove(id)
                            hostOps.applyHostDoctorResponse(id, JSONObject().put("error", JSONObject().put("message", "Request could not be sent.")))
                        } else if (method in setOf("preview/list", "preview/register", "preview/unregister")) {
                            pending.remove(id)
                            previewState.applyResponse(method, previewState.takeRequest(id), JSONObject())
                        } else if (method in setOf("accounts/list", "accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start", "accounts/login/cancel", "orchestrator/config/get", "orchestrator/config/set", "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup")) {
                            pending.remove(id)
                            orchestratorState.applyResponse(
                                method,
                                orchestratorState.takeRequest(id),
                                JSONObject().put("error", JSONObject().put("message", "Request could not be sent.")),
                            )
                        } else if (method == "projects/create") {
                            pending.remove(id)
                            projectCreateRequests.remove(id)
                            projectCreating = false
                            val msg = "Could not send project creation request. Reconnect and tap Create project again to safely retry."
                            projectCreateError = msg
                            if (!backendCapabilities.projectInit) error = msg
                        } else {
                            pending.remove(id)
                            queuedAnswerRequests.remove(id)?.let { answeringDecisionIds -= it }
                            if (method == "decision/respond" && tag.isNotBlank()) answeringDecisionIds -= tag
                            if (method == "plans/respond") {
                                planSending = pending.values.any { it.first == "plans/respond" && it.second !in handledPlans }
                            }
                            if (selectionRequests.remove(id) || historyRequests.remove(id) != null) {
                                syncHistoryLoadingFlags()
                            }
                            if (!notificationRouter.callbacks.fail(id, "Delivery uncertain")) {
                                error = "Delivery uncertain. Reconnect and observe before retrying."
                            }
                        }
                    }
                }
            }
        }
        return id
    }
    private fun apply(frame: JSONObject) {
        try {
            when (val decoded = decodeIncomingFrame(frame)) {
                is IncomingFrame.Response -> applyResponse(frame, decoded)
                is IncomingFrame.Event -> applyEvent(decoded)
                null -> return
            }
        } catch (err: Exception) {
            if (err is kotlinx.coroutines.CancellationException) throw err
            if (err !is org.json.JSONException && err !is IllegalArgumentException && err !is ClassCastException) throw err
            // Isolate malformed application frames from a semi-trusted host so one bad payload
            // cannot tear down the SSH transport or stall journal cursor progression.
        }
    }

    private fun applyResponse(frame: JSONObject, response: IncomingFrame.Response) {
        val id = response.id
        queuedAnswerRequests.remove(id)?.let { answeringDecisionIds -= it }
        val sentAttachments = sentAttachmentPaths.remove(id)
        val steeringDraft = steeringDrafts.remove(id)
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
            applyAntigravityOptions(id, operation.second, response.result.takeUnless { response.hasError })
            return
        }
        if (operation.first in setOf("threads/goal/get", "threads/goal/set", "threads/goal/clear")) {
            applyGoalResponse(operation.first, goalRequests.remove(id), frame)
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
        if (operation.first in setOf("preview/list", "preview/register", "preview/unregister")) {
            previewState.applyResponse(operation.first, previewState.takeRequest(id), frame)
            return
        }
        if (operation.first in setOf("accounts/list", "accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start", "accounts/login/cancel", "orchestrator/config/get", "orchestrator/config/set", "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup")) {
            orchestratorState.applyResponse(operation.first, orchestratorState.takeRequest(id), frame)
            return
        }
        val catalogueRequest = if (operation.first in listOf("agents/list", "models/list")) catalogueRequests.take(id) else null
        if (operation.first in listOf("agents/list", "models/list") && catalogueRequest == null) return
        if (operation.first == "threads/read" && operation.second == "agent-history") {
            agentConversation.result(id, response.result)
            return
        }
        if (operation.first == "threads/list" && !backendCapabilities.runtimeRouting && (listRequests.remove(id) != listGeneration || !connected)) return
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
                entries.forEach { entry -> entry.agentActivity?.targets?.forEach { rememberSubagentId(it.id) } }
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
                }
            }
            if (observationAgain.remove(target)) observe(target)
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
            refreshSessionStatus()
            return
        }
        if (operation.first in listOf("threads/mode", "threads/status") &&
            (sessionRequest == null || !connected || sessionRequest.thread != selected || sessionRequest.generation != selectionGeneration || ownedThread != selected)) {
            modeChanging = sessionRequests.any { (request, value) -> pending[request]?.first == "threads/mode" && value.thread == selected && value.generation == selectionGeneration }
            sessionStatusLoading = hasVisibleSessionStatusLoading()
            return
        }
        if (operation.first in listOf("threads/start", "threads/resume", "threads/takeover") && (!selectionRequests.remove(id) || !connected)) return
        if (operation.first == "threads/read" && (historyRequest == null || !connected || historyRequest.thread != selected || ownedThread != selected)) return
        if (operation.first == "plans/respond") planSending = pending.values.any { it.first == "plans/respond" && it.second !in handledPlans }
        if (response.hasError) {
            notifCb?.invoke(false, response.errorMessage)
            if (operation.first == "status") attachSynced = true
            if (operation.first == "threads/list" && backendCapabilities.runtimeRouting) {
                if (!sharedThreadPages.fail(id)) return
                threadListLoading = sharedThreadPages.loading
                threads = sharedThreadPages.ids
                nextCursor = "shared".takeIf { sharedThreadPages.hasMore }
                val label = chatAgents.firstOrNull { it.id == operation.second }?.label ?: formatRuntimeLabel(operation.second)
                threadListStatus = listOf(threadListStatus, "$label conversations unavailable.").filter(String::isNotBlank).joinToString(" ")
                consumePendingExternalThreadsRefresh()
                return
            }
            if (operation.first == "threads/mode") {
                modeChanging = false
                modeUncertain = true
                sessionStatus = sessionStatus?.copy(mode = "")
                sessionStatusError = "Mode change was not confirmed. Reload status before trying again."
                return
            }
            if (operation.first == "threads/status") {
                sessionStatusLoading = hasVisibleSessionStatusLoading()
                if (sessionRequest?.silent != true || sessionStatus == null) {
                    sessionStatusError = "Session status is unavailable. Check the connection and update modex-host if needed."
                }
                return
            }
            if (operation.first == "plans/respond") {
                if (isHostDrainingError(response.errorMessage)) {
                    if (notifCb == null) {
                        error = explainHostRejection("plans/respond", response.errorMessage, operationAgent)
                    }
                    return
                }
                handledPlans += operation.second
                if (notifCb == null) {
                    error = "Plan action was not confirmed. Refresh the session and inspect it before continuing; do not resend an uncertain action. Update modex-host if needed."
                }
                return
            }
            if (operation.first == "projects/list") { pendingProjects = null; projectStatus = "Project list unavailable. Check the host connection; chats remain in Recents."; return }
            if (operation.first == "projects/create") {
                projectCreateRequests.remove(id)
                val explained = explainHostRejection("projects/create", response.errorMessage, operationAgent)
                projectCreateError = explained
                if (!backendCapabilities.projectInit) error = explained
                return
            }
            if (operation.first == "models/list") {
                val scoped = catalogueRequest!!
                val background = catalogueBackgroundRefresh.remove(scoped.key)
                pendingCatalogueEntries.remove(scoped.key)
                if (background && catalogue(scoped.key).isNotEmpty()) {
                    clearCatalogueLoadingFlag(scoped.key)
                    return
                }
                val scopeCaps = runtimeCapabilities(backendCapabilities, chatAgents, scoped.scope.agent)
                val cacheScope = modelCatalogueCacheScope(scoped.scope.agent, scoped.scope.workspace, scopeCaps)
                updateCatalogue(
                    scoped.key,
                    catalogue(scoped.key),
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
            if (operation.first == "agents/list") { agentsLoading = false; return }
            if (operation.first == "turn/interrupt") {
                val target = runCatching { JSONObject(operation.second) }.getOrNull()
                val threadId = target?.optString("thread_id").orEmpty()
                val turnId = target?.optString("turn_id").orEmpty()
                if (threadId.isBlank() || turnId.isBlank()) return
                if (shouldClearInactiveTurnOnInterruptError(response.errorMessage)) {
                    val cleared = sessions.clearInactiveTurn(threadId, turnId)
                    if (cleared && threadId == selected) loadHistory()
                    return
                }
                sessions.interruptRejected(threadId, turnId)
                if (threadId != selected) return
            }
            if (operation.first == "turn/steer") {
                if (operation.second == selected) {
                    val explained = explainHostRejection(operation.first, response.errorMessage, operationAgent)
                    error = if (explained.startsWith("Host rejected ")) {
                        "Follow-up was not confirmed. Check the conversation before sending it again. Update modex-host if needed."
                    } else explained
                }
                return
            }
            if (operation.first == "turn/start") {
                sessions.rejectTurn(operation.second)
                if (operation.second != selected) return
            }
            if (operation.first == "threads/read") {
                val staleJump = historyRequest != null &&
                    (historyRequest.mode == HistoryMode.JUMP || historyRequest.mode == HistoryMode.JUMP_OLDER) &&
                    historyRequest.jumpGeneration != jumpGeneration
                syncHistoryLoadingFlags()
                if (staleJump) return
            }
            if (operation.first in listOf("threads/resume", "threads/start", "threads/takeover")) syncHistoryLoadingFlags()
            if (operation.first in listOf("threads/resume", "threads/start", "threads/takeover") && operation.second == reconnectThread) reconnectThread = ""
            if (operation.first == "threads/list") {
                threadListLoading = false
                consumePendingExternalThreadsRefresh()
            }
            if (operation.first == "decision/respond") answeringDecisionIds -= operation.second
            val detail = response.errorMessage
            if (operation.first == "turn/start" && detail.contains("usage_limit_exceeded")) {
                quotaFailure = explainHostRejection(operation.first, detail)
                refreshSessionStatus()
                return
            }
            if (operation.first == "threads/resume" || operation.first == "threads/takeover")
                takeoverThread = takeoverTarget(operation.first, detail, operation.second)
            if (operation.first == "projects/delete") {
                threadListLoading = false; listGeneration++
                refreshThreads(clearExisting = false)
            }
            if (notifCb == null) {
                error = explainHostRejection(operation.first, detail, operationAgent)
            }
            return
        }
        val result = response.result
        val opCapabilities = runtimeCapabilities(backendCapabilities, chatAgents, operationAgent)
        if (operation.first == "turn/start" && opCapabilities.sessionOptions &&
            (result == null || !validTurnAcknowledgement(result))) {
            sessions.rejectTurn(operation.second)
            if (operation.second == selected && notifCb == null) error = "${opCapabilities.label} did not confirm this turn. Your draft and selected files are still here. Review the conversation before retrying."
            notifCb?.invoke(false, "${opCapabilities.label} did not confirm this turn.")
            return
        }
        if (result == null) {
            notifCb?.invoke(false, "Empty response")
            return
        }
        when (operation.first) {
            "threads/rename" -> {
                val target = lifecycle?.target ?: return
                val thread = result.optJSONObject("thread")
                val renamed = sessionTitle(thread?.opt("name"))
                if (renamed != null) {
                    titles = titles + (target to renamed)
                    if ((threadAgents[target] ?: threadAgent(JSONObject().put("id", target))) == ANTIGRAVITY_AGENT) {
                        antigravityTitleEventRequests[target] = sequence - 1
                    }
                }
                error = ""
            }
            "threads/archive", "threads/unarchive", "threads/delete" -> {
                val target = lifecycle?.target ?: return
                if (lifecycle.generation == listGeneration) {
                    sharedThreadPages.remove(target)
                    threads = threads - target
                }
                if (operation.first != "threads/unarchive" && target == selected) leaveSession()
                if (operation.first == "threads/delete") {
                    historyCache.remove(target); sessions.remove(target)
                    promptDrafts.update(target, PromptDraft())
                    decisions = decisions.filterNot { it.optString("thread_id") == target }
                    modelChoices -= target; threadWorkspaces -= target; threadAgents -= target; titles -= target; antigravityTitleEventRequests.remove(target); projectMembership -= target
                }
                threadListLoading = false; listGeneration++
                refreshThreads()
            }
            "status" -> {
                attachSynced = true
                hostChoice = readModelChoice(result.optJSONObject("config")) ?: ModelChoice()
            }
            "agents/list" -> {
                agentsLoading = false
                val reported = readChatAgents(result)
                agentsDiscovered = reported.isNotEmpty() && reported.all { it.ready }
                val default = defaultChatAgent(backendCapabilities)
                val reportedById = reported.associateBy { it.id }
                val defaultEntry = reportedById[default] ?: ChatAgent(default, backendCapabilities.label, true)
                chatAgents = (listOf(defaultEntry) + reported).distinctBy { it.id }
                sharedThreadPages.ensureAgents(chatAgents.map { it.id })
            }
            "threads/status" -> {
                sessionStatusLoading = hasVisibleSessionStatusLoading(); sessionStatusError = ""; modeUncertain = false
                val reportedThreadId = result.optJSONObject("session")?.optJSONObject("thread")?.optString("id").orEmpty()
                if (reportedThreadId.isNotBlank() && reportedThreadId != selected) return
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
                    syncReportedRuntimeModel(selected, sessionAgent, reported.model, reported.effort)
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
                    if (shouldPersist) persist()
                    createdProjectEvent = CreatedProjectEvent(++createdProjectNonce, parsed, meta?.openNewChat == true)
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
                pruneDeletedThreadsLocally(deletedThreads, deletedProjectId = targetId, notifyIfSelected = null)
                error = ""
                threadListLoading = false; listGeneration++
                refreshThreads(clearExisting = false)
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
                    request("projects/list", JSONObject().put("limit", 100).put("cursor", cursor))
                } else {
                    if (buffer != null) {
                        projects = buffer.distinctBy { it.id }
                        pendingProjects = null
                        if (cursor.isEmpty()) {
                            val validIds = projects.mapTo(HashSet()) { it.id }
                            val pruned = pruneExpandedProjects(expandedProjects, validIds)
                            if (pruned != expandedProjects) {
                                expandedProjects = pruned
                                schedulePersist(urgent = false)
                            }
                        }
                    }
                    projectStatus = if (cursor.isNotEmpty()) "Project listing stopped: repeated cursor." else ""
                }
            }
            "models/list" -> {
                val scoped = catalogueRequest ?: return
                val accumulated = (pendingCatalogueEntries[scoped.key].orEmpty() + readModels(result)).distinctBy { it.model }
                val cursor = result.optCleanString("next_cursor", trim = false)
                val seen = catalogueCursors.getOrPut(scoped.key, ::mutableSetOf)
                val background = scoped.key in catalogueBackgroundRefresh
                val scopeCaps = runtimeCapabilities(backendCapabilities, chatAgents, scoped.scope.agent)
                val cacheScope = modelCatalogueCacheScope(scoped.scope.agent, scoped.scope.workspace, scopeCaps)
                if (cursor.isNotEmpty() && seen.add(cursor) && seen.size <= 100) {
                    pendingCatalogueEntries[scoped.key] = accumulated
                    if (!background) {
                        updateCatalogue(scoped.key, accumulated, "Loading models…", cacheScope = cacheScope, loading = true)
                    }
                    request("models/list", modelsListParams(scoped.scope.agent, scoped.scope.workspace, cursor, backendCapabilities.runtimeRouting), scoped.key)?.let {
                        catalogueRequests.begin(it, scoped.key, cursor)
                    } ?: run {
                        pendingCatalogueEntries.remove(scoped.key)
                        catalogueBackgroundRefresh.remove(scoped.key)
                        clearCatalogueLoadingFlag(scoped.key)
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
                    modelCatalogueCache.put(cacheScope, accumulated, finalStatus, System.currentTimeMillis())
                    updateCatalogue(scoped.key, accumulated, finalStatus, cacheScope = cacheScope, loading = false)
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
                    if (!sharedThreadPages.accept(id, page.ids, page.nextCursor, page.updatedAtMs)) return
                    threads = sharedThreadPages.ids
                    threadListLoading = sharedThreadPages.loading
                    nextCursor = "shared".takeIf { sharedThreadPages.hasMore }
                    if (!threadListLoading && !sharedThreadPages.hadFailure) lastThreadsRefreshedAtMs = System.currentTimeMillis()
                    consumePendingExternalThreadsRefresh()
                } else {
                    threads = if (operation.second == "more") (threads + page.ids).distinct() else page.ids
                    nextCursor = page.nextCursor.ifEmpty { null }
                    threadListLoading = false
                    lastThreadsRefreshedAtMs = System.currentTimeMillis()
                    nextCursor?.let { next ->
                        if (!threadCursors.add(next)) { nextCursor = null; error = "Session listing stopped because the host repeated a page cursor. Refresh to retry." }
                    }
                    consumePendingExternalThreadsRefresh()
                }
                page.warning.takeIf(String::isNotBlank)?.let { warning ->
                    if (!threadListStatus.contains(warning)) {
                        threadListStatus = listOf(threadListStatus, warning).filter(String::isNotBlank).joinToString(" ")
                    }
                }
            }
            "threads/start", "threads/resume", "threads/takeover", "threads/fork" -> {
                if (operation.first == "threads/fork") {
                    if (lifecycle == null || lifecycle.generation != listGeneration || selectionGeneration != lifecycle.selection || sessions.activityVersion(lifecycle.target) != lifecycle.activity || historyLoading || switching()) return
                    val thread = result.optJSONObject("thread")
                    if (thread?.optString("id").isNullOrBlank() || thread?.optString("id") == lifecycle.target || thread?.optString("cwd") != threadWorkspaces[lifecycle.target]) {
                        error = "Fork was not confirmed. Refresh sessions and inspect before trying again."; return
                    }
                    leaveSession()
                }
                takeoverThread = ""
                error = ""
                sessionStatus = readSessionStatus(result)
                modeUncertain = false
                val openedThread = result.optJSONObject("thread") ?: run { historyLoading = false; return }
                val openedId = openedThread.optString("id").takeIf { it.isNotBlank() } ?: run { historyLoading = false; return }
                sessions.open(openedId)
                reconnectThread = ""
                ownedThread = selected; lastThread = selected
                val openedAgent = connectionThreadAgent(backendCapabilities, openedThread)
                threadAgents = threadAgents + (selected to openedAgent)
                rememberThreadTitle(openedThread.optString("id"), openedThread.opt("name"), id)
                visibleHistory = historyCache.get(selected)
                visibleHistory?.let {
                    sessions.loadHistory(selected, it.entries, selected in runningThreads)
                    hasOlderHistory = it.cursor.isNotBlank()
                    latestPromptAnchor = it.promptAnchor
                }
                val reported = ModelChoice(result.optString("model"), result.optString("effort"))
                if (operation.first == "threads/start") {
                    val chosen = runCatching { readModelChoice(JSONObject(operation.second)) }.getOrNull()
                    if (chosen != null) modelChoices = modelChoices + (selected to chosen)
                }
                rememberChoice(selected, reported)
                selectedWorkspace = openedThread.optString("cwd")
                loadSessionCatalogue(sessionAgent, selectedWorkspace)
                refreshAntigravityOptions()
                refreshReferences(false)
                refreshGoal()
                projectMembership = projectMembership + readProjectMembership(JSONArray().put(openedThread))
                threadWorkspaces = threadWorkspaces + (selected to selectedWorkspace)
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
                if (operation.first == "threads/start") {
                    // Codex cannot read persisted turns until a new thread has its first turn.
                    historyLoading = false
                } else loadHistory()
                refreshSessionStatus()
                if (sessionCapabilities.previewTunnel && selectedWorkspace.isNotBlank()) {
                    refreshPreviewTargets(silent = true)
                }
            }
            "threads/read" -> {
                val request = historyRequest ?: return
                syncHistoryLoadingFlags()
                if ((request.mode == HistoryMode.JUMP || request.mode == HistoryMode.JUMP_OLDER) && request.jumpGeneration != jumpGeneration) {
                    return
                }
                if (!result.has("history_revision")) {
                    error = "Update modex-host and Codex to load paged history."
                    return
                }
                val thread = result.optJSONObject("thread")
                rememberChoice(selected, thread?.let { ModelChoice(it.optString("model"), it.optString("reasoningEffort")) })
                if (thread != null) {
                    val tid = thread.optString("id").trim()
                    val cwd = thread.optString("cwd").trim()
                    if (tid == selected) rememberAntigravityTitle(selected, thread.opt("name"), id)
                    if (tid.isNotBlank() && cwd.isNotBlank() && tid !in threadWorkspaces) {
                        threadWorkspaces = threadWorkspaces + (tid to cwd)
                    }
                }
                val entries = readChat(result.optJSONArray("messages") ?: JSONArray())
                entries.forEach { entry -> entry.agentActivity?.targets?.forEach { rememberSubagentId(it.id) } }
                val cursor = result.optCleanString("next_cursor", trim = false)
                val historyRevision = result.optCleanString("history_revision", trim = false)
                val incomingAnchor = readPromptAnchor(result.optJSONObject("prompt_anchor"))
                when (request.mode) {
                    HistoryMode.JUMP -> {
                        jumpedHistory = CachedHistory(entries, cursor, historyRevision, incomingAnchor)
                        jumpedScrollTargetId = request.jumpTargetId
                        jumpedScrollGeneration++
                        error = ""
                        return
                    }
                    HistoryMode.JUMP_OLDER -> {
                        val currentJump = jumpedHistory ?: return
                        if (currentJump.cursor != request.cursor || cursor == request.cursor) {
                            error = "History cursor did not advance. Reopen this session."
                            return
                        }
                        jumpedHistory = currentJump.copy(
                            entries = mergeHistoryEntries(entries, currentJump.entries),
                            cursor = cursor,
                            promptAnchor = incomingAnchor,
                        )
                        error = ""
                        return
                    }
                    HistoryMode.LATEST, HistoryMode.OLDER -> {
                        // Do not replace newer streamed items with an older history snapshot.
                        val changed = request.activity != sessions.activityVersion(selected)
                        val page = if (request.mode == HistoryMode.LATEST) {
                            val base = historyCache.latest(selected, entries, cursor, if (changed) "" else historyRevision, incomingAnchor)
                            if (changed) {
                                val delta = messages.filterNot(request.before.toSet()::contains)
                                base.copy(entries = mergeHistoryEntries(base.entries, delta), revision = "").also { historyCache.remember(selected, it) }
                            } else base
                        } else {
                            val previous = visibleHistory ?: return
                            if (previous.cursor != request.cursor || cursor == request.cursor) { error = "History cursor did not advance. Reopen this session."; return }
                            previous.copy(entries = mergeHistoryEntries(entries, messages), cursor = cursor, promptAnchor = incomingAnchor).also { historyCache.remember(selected, it) }
                        }
                        visibleHistory = page; hasOlderHistory = page.cursor.isNotBlank(); latestPromptAnchor = page.promptAnchor
                        if (isHistoryReadErrorBanner(error)) error = ""
                        val active = if (request.mode == HistoryMode.LATEST) result.optBoolean("active_turn") else busy
                        val activeElapsedMs = if (request.mode == HistoryMode.LATEST) result.takeUnless { it.isNull("active_turn_elapsed_ms") }?.optLong("active_turn_elapsed_ms")?.takeIf { it >= 0 } else null
                        val executionPhaseRaw = if (request.mode == HistoryMode.LATEST) result.optString("execution_phase") else ""
                        sessions.loadHistory(selected, page.entries, active, if (request.mode == HistoryMode.LATEST) request.activity else -1, result.optString("active_turn_id"), activeElapsedMs, executionPhaseRaw)
                    }
                }
            }
            "plans/respond" -> {
                handledPlans += operation.second
                val target = result.optString("thread_id")
                val session = result.optJSONObject("session")
                if (session != null) {
                    val source = result.optString("source_thread_id")
                    modelChoices = modelChoices + (target to resolveModelChoice(readModelChoice(session) ?: choiceFor(source), null, hostChoice, models))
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
                        if (sessionCapabilities.sessionOptions) refreshAntigravityOptions()
                        loadHistory()
                    } else select(target)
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
                    return
                }
                clearAcknowledgedDraft(steeringDraft)
                sentAttachments?.let { attachments.sent(it.first, it.second) }
            }
            "turn/start" -> {
                result.optJSONObject("turn")?.let {
                    if (it.optString("status") != "completed") {
                        sessions.acknowledgeTurn(operation.second, it)
                    }
                    if (opCapabilities.sessionOptions) clearAcknowledgedDraft(steeringDraft)
                }
                sentAttachments?.let { attachments.sent(it.first, it.second) }
            }
        }
        notifCb?.invoke(true, "")
    }

    private fun rememberSubagentId(id: String) {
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

    private fun isSubagentThreadMetadata(params: JSONObject): Boolean {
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

    private fun recordSubagentIdsFromItem(item: JSONObject?) {
        if (item == null) return
        val type = item.optString("type")
        if (type.isNotBlank() && type !in listOf("agentActivity", "subAgentActivity", "collabAgentToolCall")) return
        item.optJSONArray("targets")?.let { arr ->
            for (i in 0 until arr.length()) arr.optJSONObject(i)?.optString("id")?.let(::rememberSubagentId)
        }
        item.optJSONObject("activity_item")?.optJSONArray("targets")?.let { arr ->
            for (i in 0 until arr.length()) arr.optJSONObject(i)?.optString("id")?.let(::rememberSubagentId)
        }
        item.optString("agentThreadId").takeIf { it.isNotBlank() }?.let(::rememberSubagentId)
        item.optJSONArray("receiverThreadIds")?.let { arr ->
            for (i in 0 until arr.length()) arr.optString(i).takeIf { it.isNotBlank() }?.let(::rememberSubagentId)
        }
    }

    private fun applyEvent(incoming: IncomingFrame.Event) {
        val event = incoming.name
        if (event == "skills/changed") { refreshReferences(); return }
        val params = incoming.params ?: return
        if (event == "threads/updated") {
            handleThreadsUpdatedEvent(params)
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
                if (isSubagentThreadMetadata(params) || tid in knownSubagentIds) {
                    rememberSubagentId(tid)
                } else if (!isOrchStep) {
                    val cwd = thread?.optString("cwd").orEmpty().ifBlank { params.optString("cwd") }.trim()
                    if (cwd.isNotBlank() && tid !in threadWorkspaces) {
                        threadWorkspaces = threadWorkspaces + (tid to cwd)
                    }
                }
            }
        }
        if (event == "item/started" || event == "item/completed") {
            recordSubagentIdsFromItem(params.optJSONObject("item"))
        }
        if (params.optBoolean("is_subagent", false) || params.optBoolean("subagent", false)) {
            extractEventThreadId(params).takeIf { it.isNotBlank() }?.let(::rememberSubagentId)
        }
        if (event == "plan/resolved") {
            params.optString("plan_key").takeIf { it.isNotBlank() }?.let { handledPlans += it }
        }
        if (event == "thread/options/updated") {
            if ((sessionCapabilities.sessionOptions || sessionCapabilities.sessionModes) && ownsAntigravityOptions(params.optString("thread_id"))) {
                readAntigravityOptionsSnapshot(params)?.let(::applyAntigravityOptionsSnapshot)
            }
            return
        }
        if (event == "thread/name/updated" && !isOrchStep) {
            rememberThreadTitle(params.optString("threadId"), params.opt("threadName"))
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
                loadAgentHistory()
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
                    syncReportedRuntimeModel(selected, sessionAgent, update.reportedModel, if (update.hasEffort) update.nextEffort else "")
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
                else cacheVisibleHistory()
            }
            if (event in listOf("thread/status/changed", "thread/closed")) {
                val obsId = extractEventThreadId(params)
                if (obsId !in knownSubagentIds && !isSubagentThreadMetadata(params)) observe(obsId)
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
        if (event == "turn/completed") {
            if (!isOrchStep) {
                val turnWs = params.optJSONObject("notification_context")?.optString("workspace").orEmpty().trim()
                if (turnCompletedThread.isNotBlank() && turnCompletedThread !in knownSubagentIds && turnWs.isNotBlank() && turnCompletedThread !in threadWorkspaces) {
                    threadWorkspaces = threadWorkspaces + (turnCompletedThread to turnWs)
                }
                if (turnCompletedThread != selected) {
                    if (turnCompletedThread !in knownSubagentIds && !isSubagentThreadMetadata(params)) {
                        observe(turnCompletedThread)
                    }
                } else {
                    refreshSessionStatus(force = false, silent = true)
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
    }

    private fun cancelExternalThreadsRefresh() {
        threadsUpdatedRefreshJob?.cancel()
        threadsUpdatedRefreshJob = null
        pendingThreadsUpdatedRefresh = false
    }

    private fun scheduleExternalThreadsRefresh() {
        if (!connected) return
        threadsUpdatedRefreshJob?.cancel()
        threadsUpdatedRefreshJob = viewModelScope.launch {
            kotlinx.coroutines.delay(250L)
            if (!connected) return@launch
            if (threadListLoading) {
                pendingThreadsUpdatedRefresh = true
                return@launch
            }
            refreshThreads(clearExisting = false)
        }
    }

    private fun consumePendingExternalThreadsRefresh() {
        if (pendingThreadsUpdatedRefresh && connected && !threadListLoading) {
            pendingThreadsUpdatedRefresh = false
            refreshThreads(clearExisting = false)
        }
    }

    private fun pruneDeletedThreadsLocally(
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
                schedulePersist(urgent = false)
            }
        }
        if (deletedThreads.isEmpty()) return
        val wasSelected = selected in deletedThreads
        // Leave the active session BEFORE sessions.remove(tid) clears `selected`,
        // otherwise ownedThread/sessionStatus/goal/checkpoints/references leak.
        if (wasSelected) leaveSession()
        if (wasSelected && !notifyIfSelected.isNullOrBlank()) {
            error = notifyIfSelected
        }
        deletedThreads.forEach { tid ->
            sharedThreadPages.remove(tid)
            historyCache.remove(tid)
            sessions.remove(tid)
            promptDrafts.update(tid, PromptDraft())
            attachments.clearThread(tid)
            antigravityTitleEventRequests.remove(tid)
        }
        threads = threads.filterNot { it in deletedThreads }
        if (lastThread in deletedThreads) lastThread = ""
        if (reconnectThread in deletedThreads) reconnectThread = ""
        if (takeoverThread in deletedThreads) takeoverThread = ""
        decisions = decisions.filterNot { it.optString("thread_id") in deletedThreads }
        modelChoices = modelChoices - deletedThreads
        threadWorkspaces = threadWorkspaces - deletedThreads
        threadAgents = threadAgents - deletedThreads
        titles = titles - deletedThreads
        projectMembership = projectMembership - deletedThreads
        schedulePersist(urgent = false)
    }

    private fun handleThreadsUpdatedEvent(params: JSONObject) {
        val ev = parseThreadsUpdatedEvent(params) ?: return
        when (ev.action) {
            "renamed" -> {
                if (ev.threadId.isNotBlank() && ev.title.isNotBlank()) {
                    if (ev.threadId !in threadAgents && ev.agent.isNotBlank()) {
                        threadAgents = threadAgents + (ev.threadId to ev.agent)
                    }
                    rememberThreadTitle(ev.threadId, ev.title)
                }
                if (ev.threadId.isNotBlank() && ev.threadId !in threads && !archived) {
                    scheduleExternalThreadsRefresh()
                }
            }
            "deleted" -> {
                if (ev.threadId.isNotBlank()) {
                    val localOp = ev.threadId in actionThreads
                    pruneDeletedThreadsLocally(
                        setOf(ev.threadId),
                        notifyIfSelected = if (!localOp) "This conversation was deleted from another client." else null,
                    )
                }
                scheduleExternalThreadsRefresh()
            }
            "archived" -> {
                if (ev.threadId.isNotBlank()) {
                    val localOp = ev.threadId in actionThreads
                    if (!archived) {
                        sharedThreadPages.remove(ev.threadId)
                        threads = threads - ev.threadId
                    }
                    if (ev.threadId == selected && !localOp) {
                        leaveSession()
                        error = "This conversation was archived from another client."
                    }
                }
                scheduleExternalThreadsRefresh()
            }
            "project_deleted" -> {
                val localOp = ev.projectId.isNotBlank() && ev.projectId in actionProjects
                pruneDeletedThreadsLocally(
                    ev.deletedThreads,
                    deletedProjectId = ev.projectId,
                    notifyIfSelected = if (!localOp) "This project was deleted from another client." else null,
                )
                scheduleExternalThreadsRefresh()
            }
            "started", "forked" -> {
                if (ev.threadId.isNotBlank() && ev.threadId !in knownSubagentIds &&
                    !legacyIsSubagentThreadId(ev.threadId) &&
                    !isSubagentThreadMetadata(params) && !orchestratorState.isStepThread(ev.threadId, false)) {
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
                scheduleExternalThreadsRefresh()
            }
            else -> scheduleExternalThreadsRefresh()
        }
    }

    override fun onCleared() {
        cancelExternalThreadsRefresh()
        hostOps.resetHostReloadState()
        previewState.clearJobs()
        failPendingNotificationCallbacks("ViewModel cleared")
        transport?.close()
        key?.fill(0)
    }
}
