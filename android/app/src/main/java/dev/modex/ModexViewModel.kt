package dev.modex

import androidx.core.content.edit

import android.app.Application
import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Job
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.security.MessageDigest
import java.security.SecureRandom
import java.util.UUID
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

internal fun followUpQueuesPrefsName(storageName: String): String {
    val digest = MessageDigest.getInstance("SHA-256")
        .digest(storageName.toByteArray(Charsets.UTF_8))
        .take(12)
        .joinToString("") { "%02x".format(it) }
    return "modex-followup-queues-$digest"
}

private const val FOLLOW_UP_QUEUES_KEY = "queues_json"

internal val SNIPPET_RPC_METHODS = setOf(
    "snippets/list",
    "snippets/upsert",
    "snippets/delete",
)

// State survives rotations, but not process death. No automatic command retries.
class ModexViewModel(application: Application, internal val storageName: String = "host") : AndroidViewModel(application) {
    internal val saved = SavedHost(application, storageName)
    internal val sessions = SessionState()
    internal val historyCache = HistoryCache()
    private val draftCache = lazy { PromptDrafts(SavedHost(application, "$storageName-prompts"), viewModelScope) }
    internal val promptDrafts by draftCache
    internal fun flushDrafts() { if (draftCache.isInitialized()) promptDrafts.flush() }
    internal fun flushDraftsAsync() { if (draftCache.isInitialized()) promptDrafts.flushAsync() }
    private val followUpPrefs by lazy {
        getApplication<Application>().getSharedPreferences(followUpQueuesPrefsName(storageName), Context.MODE_PRIVATE)
    }
    internal var followUpQueues by mutableStateOf<Map<String, ThreadFollowUpQueue>>(emptyMap()); private set

    internal val historyRequests = mutableMapOf<Long, HistoryRequest>()
    internal var listGeneration = 0L
    internal var selectionGeneration = 0L
    internal val listRequests = mutableMapOf<Long, Long>()
    internal var projectsListGeneration = 0L
    internal val projectListRequests = mutableMapOf<Long, Long>()
    internal val sharedThreadPages = RuntimeThreadPages(LEGACY_ROUTED_AGENTS)
    internal var lastThreadsRefreshedAtMs = 0L
    internal var pendingProjects: MutableList<RemoteProject>? = null
    internal val lifecycleRequests = mutableMapOf<Long, LifecycleRequest>()
    internal val sessionRequests = mutableMapOf<Long, SessionRequest>()
    internal val goalRequests = mutableMapOf<Long, GoalRequest>()
    internal var settingsRevision = 0L
    internal var quotaRevision = 0L
    internal var contextRevision = 0L
    internal var modelRevision = 0L
    internal var goalRevision = 0L
    internal var quotaSnapshot by mutableStateOf<JSONObject?>(null)
    internal var quotaFailure by mutableStateOf("")
    val usageWarning: String get() = usageLimitWarning(quotaSnapshot).ifBlank { quotaFailure }
    internal val observationRequests = mutableMapOf<Long, Pair<String, Long>>()
    internal val observationAgain = mutableSetOf<String>()
    var archived by mutableStateOf(false); internal set
    internal var backendCapabilities by mutableStateOf(BackendCapabilities.LegacyCodex); internal set
    var actionThreads by mutableStateOf(emptySet<String>()); internal set
    var actionProjects by mutableStateOf(emptySet<String>()); internal set
    internal val selectionRequests = mutableSetOf<Long>()
    internal var lastThread = ""
    internal var ownedThread = ""
    internal var visibleHistory: CachedHistory? = null
    internal var jumpedHistory by mutableStateOf<CachedHistory?>(null)
    internal var latestPromptAnchor by mutableStateOf<PromptAnchor?>(null)
    internal var historyJumpLoading by mutableStateOf(false)
    internal var newerHistoryLoading by mutableStateOf(false)
    internal var jumpedScrollGeneration by mutableIntStateOf(0)
    internal var jumpedScrollTargetId by mutableStateOf("")
    internal var jumpGeneration = 0L
    internal var sessionPromptIndex by mutableStateOf<List<PromptIndexEntry>>(emptyList())
    internal var loadedTurnActivities by mutableStateOf<Map<String, List<ChatEntry>>>(emptyMap())
    internal var loadingTurnActivityKeys by mutableStateOf<Set<String>>(emptySet())
    internal var turnActivityErrors by mutableStateOf<Map<String, String>>(emptyMap())
    internal val turnActivityRequests = mutableMapOf<Long, Pair<String, String>>()
    internal val promptJumpState: PromptJumpState
        get() = PromptJumpState(
            anchor = resolveActivePromptAnchor(jumpedHistory, latestPromptAnchor),
            jumpedMessages = jumpedHistory?.entries,
            jumpedHasOlderHistory = jumpedHistory?.cursor?.isNotBlank() == true,
            hasNewerHistory = jumpedHistory?.afterCursor?.isNotBlank() == true,
            loading = historyJumpLoading,
            loadingNewer = newerHistoryLoading,
            scrollGeneration = jumpedScrollGeneration,
            scrollTargetId = jumpedScrollTargetId,
            promptIndex = sessionPromptIndex,
            onJump = ::jumpToPrompt,
            onLoadNewer = ::loadNewerHistory,
            onReturnToLatest = ::returnToLatestHistory,
        )
    var olderHistoryLoading by mutableStateOf(false); internal set
    var hasOlderHistory by mutableStateOf(false); internal set
    var savedConnection by mutableStateOf<Connection?>(null); internal set
    internal var reconnectAllowed = true
    internal var attachSynced = false
    internal var manualDisconnect by mutableStateOf(false); internal set
    internal var reconnectThread by mutableStateOf(""); internal set
    internal var pendingSelectedThread by mutableStateOf(""); internal set
    var offlineViewingThread by mutableStateOf(""); internal set
    internal fun hasCachedHistory(id: String): Boolean =
        id.isNotBlank() && historyCache.get(id)?.entries?.isNotEmpty() == true
    internal data class CreatedProjectEvent(val nonce: Long, val project: RemoteProject, val openNewChat: Boolean)
    internal var projects by mutableStateOf(emptyList<RemoteProject>()); internal set
    var projectCreating by mutableStateOf(false); internal set
    var projectCreateError by mutableStateOf(""); internal set
    var defaultProjectsDir by mutableStateOf(""); internal set
    var lastProjectParent by mutableStateOf(""); internal set
    var expandedProjects by mutableStateOf<List<String>>(emptyList()); internal set
    var projectsCollapsed by mutableStateOf(false); internal set
    var pinnedThreads by mutableStateOf<List<String>>(emptyList()); internal set
    var unreadThreads by mutableStateOf<Set<String>>(emptySet()); internal set
    var recentVisitedThreads by mutableStateOf<List<String>>(emptyList()); internal set
    val previousThreadId: String?
        get() = previousVisitedThread(recentVisitedThreads, selected, threads.toSet())
    internal var createdProjectEvent by mutableStateOf<CreatedProjectEvent?>(null); internal set
    internal val projectCreateRequests = mutableMapOf<Long, ProjectCreateMeta>()
    internal var createdProjectNonce = 0L
    var projectMembership by mutableStateOf(mapOf<String, String>()); internal set
    var projectStatus by mutableStateOf(""); internal set
    internal val projectCursors = mutableSetOf<String>()
    var threadWorkspaces by mutableStateOf(mapOf<String, String>()); internal set
    var selectedWorkspace by mutableStateOf(""); internal set
    internal val threadCursors = mutableSetOf<String>()
    var threadListLoading by mutableStateOf(false); internal set
    var threadListStatus by mutableStateOf(""); internal set
    var titles by mutableStateOf(mapOf<String, String>()); internal set
    internal val antigravityTitleEventRequests = LinkedHashMap<String, Long>()
    var historyLoading by mutableStateOf(false); internal set
    var takeoverThread by mutableStateOf(""); internal set
    internal var saveJob: Job? = null
    internal var connectJob: Job? = null
    var connected by mutableStateOf(false); internal set
    var usingRelay by mutableStateOf(false); internal set
    var connecting by mutableStateOf(false); internal set
    var reconnecting by mutableStateOf(false); internal set
    internal var autoReconnectJob: Job? = null
    internal var autoReconnectAttempts = 0
    var connectAttemptSeq by mutableIntStateOf(0); internal set
    internal var lastNetworkRestartAtNs: Long? = null
    internal var threadsUpdatedRefreshJob: Job? = null
    internal var pendingThreadsUpdatedRefresh = false
    internal var hadUnexpectedDrop = false
    internal var sleptForBackgroundIdle = false
    internal var backgroundSleepJob: Job? = null
    internal var connectFailure by mutableStateOf(""); internal set
    var error by mutableStateOf(""); internal set
    var hostRestartNotice by mutableStateOf(""); internal set
    internal var hadActiveTurnBeforeDrop = false
    internal fun dismissHostRestartNotice() { hostRestartNotice = "" }
    var threads by mutableStateOf(listOf<String>()); internal set
    val selected: String get() = sessions.selected
    internal val messages: List<ChatEntry> get() = sessions.messages
    internal val displayedMessages: List<ChatEntry>
        get() = if (selected.isNotBlank() || messages.isNotEmpty()) messages
        else (
            pendingSelectedThread.takeIf { connected && it.isNotBlank() }
                ?: offlineViewingThread.takeIf { !connected && it.isNotBlank() }
                ?: reconnectThread.takeIf(String::isNotBlank)
            )?.let { historyCache.get(it)?.entries }.orEmpty()
    val runningThreads: Set<String> get() = sessions.runningThreads
    var decisions by mutableStateOf(listOf<JSONObject>()); internal set
    var handledPlans by mutableStateOf(setOf<String>()); internal set
    val planResponding: Boolean get() = planSending
    internal var planSending by mutableStateOf(false)
    var answeringDecisionIds by mutableStateOf(setOf<String>()); internal set
    internal val queuedAnswerRequests = mutableMapOf<Long, String>()
    internal val knownSubagentIds = LinkedHashSet<String>()
    val stopping: Boolean get() = sessions.stopping
    val busy: Boolean get() = sessions.busy
    val activeTurnId: String get() = sessions.activeTurnId
    val activeTurnStartedAtMs: Long? get() = sessions.activeTurnStartedAtMs
    internal val executionPhase: ExecutionPhase get() = sessions.executionPhase
    val activeSubagentsCount: Int get() = sessions.activeSubagentsCount
    val steerSending: Boolean get() = steeringDrafts.values.any { it.thread == selected }
    internal val steeringDrafts = mutableStateMapOf<Long, SteeringDraft>()
    internal val turnStartDrafts = mutableMapOf<Long, SteeringDraft>()
    var nextCursor by mutableStateOf<String?>(null); internal set
    internal var sessionStatus by mutableStateOf<SessionStatus?>(null); internal set
    var sessionStatusLoading by mutableStateOf(false); internal set
    var sessionStatusError by mutableStateOf(""); internal set
    var modeChanging by mutableStateOf(false); internal set
    internal var permissionProfiles by mutableStateOf(emptyList<SessionPermissionProfile>()); internal set
    var permissionsWorking by mutableStateOf(false); internal set
    var permissionsMessage by mutableStateOf(""); internal set
    var modeUncertain by mutableStateOf(false); internal set
    internal var goal by mutableStateOf<Goal?>(null); internal set
    var goalLoading by mutableStateOf(false); internal set
    var goalWorking by mutableStateOf(false); internal set
    var goalUncertain by mutableStateOf(false); internal set
    var goalError by mutableStateOf(""); internal set

    internal val shouldRecoverOnForeground: Boolean
        get() = shouldRecoverSessionOnForeground(
            reconnectAllowed = reconnectAllowed,
            manualDisconnect = manualDisconnect,
            hadUnexpectedDrop = hadUnexpectedDrop,
            reconnecting = reconnecting,
            sleptForBackgroundIdle = sleptForBackgroundIdle,
        )

    internal val agentConversation = AgentConversation()

    internal val hostOps: HostOpsHolder = HostOpsHolder(
        scope = viewModelScope,
        isConnected = { connected },
        activeTransport = { transport },
        activeConfig = { config ?: savedConnection },
        onRequest = { method, params, tag -> request(method, params, tag) },
        onClearDrainingBannerError = { if (isHostDrainingError(error)) error = "" },
    )
    internal val orchestratorState: OrchestratorStateHolder = OrchestratorStateHolder(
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
    internal val checkpointState: CheckpointStateHolder = CheckpointStateHolder(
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
    internal val gitState: GitStateHolder = GitStateHolder(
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
    internal val computerState: ComputerUseController = ComputerUseController(
        isConnected = { connected },
        isSupported = { backendCapabilities.computerUse },
        onRequest = { method, params, tag -> request(method, params, tag) },
    )
    internal val previewState: PreviewStateHolder = PreviewStateHolder(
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
            previewCacheDir = { java.io.File(getApplication<Application>().cacheDir, "attachment-preview") },
            sendOrchestratorAnnotationFollowUp = { params ->
                orchestratorState.enqueuePreviewAnnotationFollowUp(params)
            },
            onSetOrchestratorActionBusy = { value -> orchestratorState.orchestratorRunActionBusy = value },
            onSetOrchestratorRunError = { msg -> orchestratorState.orchestratorRunError = msg },
        ),
    )
    internal val notificationRouter: ViewModelNotificationRouter = ViewModelNotificationRouter(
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
    internal data class SnippetRequest(val method: String, val seq: Long)
    var hostSnippetsSupported by mutableStateOf(true); internal set
    var hostSnippetsError by mutableStateOf(""); internal set
    internal var snippetSyncSeq: Long = 0L
    internal val snippetRequests = mutableMapOf<Long, SnippetRequest>()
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
    internal val hostExtensionsState: HostExtensionsUiState get() = hostOps.hostExtensionsState
    internal val computerUiState: ComputerUseUiState get() = computerState.uiState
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

    internal var hostChoice by mutableStateOf(ModelChoice()); internal set
    internal var modelChoices by mutableStateOf(emptyMap<String, ModelChoice>()); internal set
    internal var pendingAutoSend by mutableStateOf<PendingAutoSend?>(null); internal set
    val autoStartingSession: Boolean get() = pendingAutoSend != null
    internal var chatAgents by mutableStateOf(listOf(ChatAgent(CODEX_AGENT, "Codex", true))); internal set
    var agentsLoading by mutableStateOf(false); internal set
    internal var agentsDiscovered by mutableStateOf(false)
    internal var agentsDiscoverAttempted by mutableStateOf(false)
    internal var threadAgents by mutableStateOf(emptyMap<String, String>()); internal set
    internal var agyOptions by mutableStateOf(emptyList<AntigravityOption>()); internal set
    var agyOptionsError by mutableStateOf(""); internal set
    internal var agyOptionRequest by mutableStateOf<AgyOptionRequest?>(null)
    internal var agyOptionsRevision = 0L
    val agyOptionsLoading: Boolean get() = agyOptionRequest != null
    val agyModeChanging: Boolean get() = agyOptionRequest?.option == "mode"
    val agyPendingModel: String get() = agyOptionRequest?.takeIf { it.option == "model" }?.value.orEmpty()
    val agyPendingMode: String get() = agyOptionRequest?.takeIf { it.option == "mode" }?.value.orEmpty()
    var agyOptionsUncertain by mutableStateOf(false); internal set
    var agyModeRestoreRequired by mutableStateOf(false); internal set
    internal val effectiveSelectedThread: String get() = selected.ifBlank { if (reconnecting || connecting) reconnectThread else "" }
    val sessionAgent: String get() = threadAgents[effectiveSelectedThread] ?: legacyInferAgentFromThreadId(effectiveSelectedThread, defaultChatAgent(backendCapabilities))
    internal val sessionCapabilities: BackendCapabilities get() = runtimeCapabilities(backendCapabilities, chatAgents, sessionAgent)
    internal fun runtimeDefaultModel(agent: String) = runtimeDefaultModelImpl(agent)
    val sessionModel: String get() = choiceForImpl(effectiveSelectedThread).model
    val sessionEffort: String get() = choiceForImpl(effectiveSelectedThread).effort

    internal val nativeCommands = NativeCommandsState()
    internal val references = ReferenceCatalogState()
    internal val workspaceFiles = WorkspaceFilesState()
    internal var models by mutableStateOf(emptyList<ModelOption>()); internal set
    var modelCatalogStatus by mutableStateOf(""); internal set
    var modelsLoading by mutableStateOf(false); internal set
    internal var newChatModels by mutableStateOf(emptyList<ModelOption>()); internal set
    var newChatModelCatalogStatus by mutableStateOf(""); internal set
    internal var newChatModelsScope by mutableStateOf<RuntimeScope?>(null); internal set
    var newChatModelsLoading by mutableStateOf(false); internal set
    internal val orchestratorRoleModels: List<ModelOption> get() = orchestratorState.orchestratorRoleModels
    val orchestratorRoleModelsStatus: String get() = orchestratorState.orchestratorRoleModelsStatus
    internal val orchestratorRoleModelsScope: RuntimeScope? get() = orchestratorState.orchestratorRoleModelsScope
    val orchestratorRoleModelsLoading: Boolean get() = orchestratorState.orchestratorRoleModelsLoading
    internal val catalogueRequests = ScopedRuntimeRequests()
    internal val catalogueCursors = mutableMapOf<String, MutableSet<String>>()
    internal val modelCatalogueCache = ModelCatalogueCache()
    internal val pendingCatalogueEntries = mutableMapOf<String, List<ModelOption>>()
    internal val catalogueBackgroundRefresh = mutableSetOf<String>()
    var keyLoaded by mutableStateOf(false); internal set
    internal var key: ByteArray? = null
    internal var config: Connection? = null
    internal var journal = JournalState()
    internal var clientId: String = generateClientId()
    internal val probedTransport = AtomicReference<SshTransport?>(null)
    internal val probeNeedsRefresh = AtomicBoolean(false)
    @Volatile internal var transport: SshTransport? = null
    internal var rpcQueue: TransportRpcQueue? = null
    internal val attachments = AttachmentState(viewModelScope, { transport }, { config }, { persist() })
    // Avoid matching responses retained from an earlier app process.
    internal var sequence = SecureRandom().nextLong().ushr(12) + 1
    internal val pending = mutableMapOf<Long, Pair<String, String>>()
    internal val sentAttachmentPaths = mutableMapOf<Long, Pair<String, Set<String>>>()
    internal var saveDirty = false
    internal var saveUrgent = false
    internal var saveJobUrgent = false
    internal var saveWriting = false
    internal var saveJobSeq = 0L

    init {
        (application as ModexApplication).apply { sessions[storageName] = this@ModexViewModel; if (storageName == "host") session = this@ModexViewModel }
        restoreSavedState()
        restoreFollowUpQueues()
    }

    private fun restoreFollowUpQueues() {
        followUpQueues = runCatching {
            decodeFollowUpQueuesJson(followUpPrefs.getString(FOLLOW_UP_QUEUES_KEY, null))
        }.getOrDefault(emptyMap())
    }

    private fun persistFollowUpQueues(next: Map<String, ThreadFollowUpQueue>) {
        followUpQueues = next
        runCatching {
            followUpPrefs.edit { putString(FOLLOW_UP_QUEUES_KEY, encodeFollowUpQueuesJson(next)) }
        }
    }

    internal fun enqueueFollowUpFor(
        threadId: String,
        rawText: String,
        attachments: List<Attachment> = emptyList(),
        references: List<PromptReference> = emptyList(),
    ): Boolean {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty()) return false
        val cur = followUpQueues[cleanId] ?: ThreadFollowUpQueue()
        val next = enqueueFollowUp(cur, rawText, attachments = attachments, references = references) ?: return false
        persistFollowUpQueues(followUpQueues + (cleanId to next))
        return true
    }

    internal fun moveFollowUpFor(threadId: String, id: String, delta: Int) {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty()) return
        val cur = followUpQueues[cleanId] ?: return
        val next = moveFollowUp(cur, id, delta)
        if (next != cur) {
            persistFollowUpQueues(followUpQueues + (cleanId to next))
        }
    }

    internal fun removeFollowUpFor(threadId: String, id: String) {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty()) return
        val cur = followUpQueues[cleanId] ?: return
        val next = removeFollowUp(cur, id)
        if (next != cur) {
            persistFollowUpQueues(if (next.items.isEmpty()) followUpQueues - cleanId else followUpQueues + (cleanId to next))
        }
    }

    internal fun setFollowUpPausedFor(threadId: String, paused: Boolean) {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty()) return
        val cur = followUpQueues[cleanId] ?: return
        val next = setQueuePaused(cur, paused)
        if (next != cur) {
            persistFollowUpQueues(followUpQueues + (cleanId to next))
        }
    }

    internal fun toggleFollowUpPausedFor(threadId: String) {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty()) return
        val cur = followUpQueues[cleanId] ?: return
        val next = toggleQueuePaused(cur)
        if (next != cur) {
            persistFollowUpQueues(followUpQueues + (cleanId to next))
        }
    }

    internal fun clearFollowUpFor(threadId: String) {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty() || cleanId !in followUpQueues) return
        persistFollowUpQueues(followUpQueues - cleanId)
    }

    internal fun clearFollowUpsFor(threadIds: Set<String>) {
        if (threadIds.isEmpty()) return
        val next = followUpQueues - threadIds
        if (next.size != followUpQueues.size) {
            persistFollowUpQueues(next)
        }
    }

    internal fun dequeueFollowUpFor(threadId: String): QueuedFollowUp? {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty()) return null
        val cur = followUpQueues[cleanId] ?: return null
        val (head, nextQueue) = dequeueFollowUp(cur)
        if (head == null) return null
        val dispatched = if (nextQueue.items.isEmpty()) nextQueue else nextQueue.copy(paused = false)
        persistFollowUpQueues(if (dispatched.items.isEmpty()) followUpQueues - cleanId else followUpQueues + (cleanId to dispatched))
        return head
    }

    internal fun restoreFollowUpQueueFor(threadId: String, queue: ThreadFollowUpQueue) {
        val cleanId = threadId.trim()
        if (cleanId.isEmpty() || queue.items.isEmpty()) return
        persistFollowUpQueues(followUpQueues + (cleanId to queue))
    }

    internal fun refreshLiveConnectionNotification() {
        runCatching {
            (getApplication<Application>() as? ModexApplication)?.refreshConnectionNotification()
        }
    }

    // Keep exact unmangled private JVM method names required by androidTest reflection.
    private fun persist() = schedulePersistImpl(urgent = true)
    private fun invalidateSessionRequests() = invalidateSessionRequestsImpl()
    private fun apply(frame: JSONObject) = applyIncomingFrame(frame)

    internal fun schedulePersist(urgent: Boolean) = schedulePersistImpl(urgent)
    internal fun cacheVisibleHistory() = cacheVisibleHistoryImpl()
    internal suspend fun attachmentFile(file: Attachment): File = attachmentFileImpl(file)
    internal fun onNetworkChanged() = onNetworkChangedImpl()
    internal fun onAppForegrounded() { onAppForegroundedImpl(); refreshLiveConnectionNotification() }
    internal fun onAppBackgrounded() { onAppBackgroundedImpl(); refreshLiveConnectionNotification() }
    fun foreground() = foregroundImpl()
    fun forget() = forgetImpl()
    fun importKey(bytes: ByteArray) = importKeyImpl(bytes)
    fun configure(value: Connection): Boolean = configureImpl(value)
    fun connect(value: Connection) = connectImpl(value)
    fun retryConnectNow(value: Connection? = savedConnection) = retryConnectNowImpl(value)
    fun prepareKeyImport() = prepareKeyImportImpl()
    fun disconnect() { disconnectImpl(); refreshLiveConnectionNotification() }

    internal fun jumpToPrompt(anchor: PromptAnchor) = jumpToPromptImpl(anchor)
    internal fun loadNewerHistory() = loadNewerHistoryImpl()
    internal fun loadTurnActivity(turnId: String) = loadTurnActivityImpl(turnId)
    internal fun returnToLatestHistory() = returnToLatestHistoryImpl()
    fun loadOlderHistory() = loadHistoryImpl(true)
    internal fun openAgent(agent: AgentTimeline) = openAgentImpl(agent)
    internal fun openOrchestratorStep(
        step: OrchestratorRunStep,
        runWorkspace: String,
        fileWorkspace: String = runWorkspace,
    ) = openOrchestratorStepImpl(step, runWorkspace, fileWorkspace)
    internal fun loadAgentHistory(older: Boolean = false) = loadAgentHistoryImpl(older)
    internal fun leaveSession() { leaveSessionImpl(); refreshLiveConnectionNotification() }
    fun create(model: String, mode: String, effort: String = "", workspace: String = "", projectId: String = "", agent: String = "") =
        createImpl(model, mode, effort, workspace, projectId, agent)
    internal fun createAndSend(
        text: String,
        agent: String = "",
        model: String = "",
        effort: String = "",
        mode: String = "default",
        workspace: String = "",
        references: List<PromptReference> = emptyList(),
    ): Boolean = createAndSendImpl(text, agent, model, effort, mode, workspace, references)
    fun clearProjectCreateError() { projectCreateError = "" }
    fun consumeCreatedProjectEvent(nonce: Long) { if (createdProjectEvent?.nonce == nonce) createdProjectEvent = null }
    fun refreshProjects() = refreshProjectsImpl()
    fun createProject(
        name: String,
        workspace: String,
        createDir: Boolean = false,
        initGit: Boolean = false,
        openNewChat: Boolean = false,
        idempotencyKey: String = UUID.randomUUID().toString(),
        rememberParent: String = "",
    ) = createProjectImpl(name, workspace, createDir, initGit, openNewChat, idempotencyKey, rememberParent)
    fun toggleProjectExpanded(projectId: String) = toggleProjectExpandedImpl(projectId)
    fun toggleProjectsCollapsed() = toggleProjectsCollapsedImpl()
    fun collapseAllProjects() = collapseAllProjectsImpl()
    fun togglePinThread(threadId: String) = togglePinThreadImpl(threadId)
    fun markAllRead() { unreadThreads = emptySet() }
    fun switchToPreviousThread() {
        val prev = previousThreadId ?: return
        selectImpl(prev)
        refreshLiveConnectionNotification()
    }
    fun deleteProject(projectId: String, confirmed: Boolean = false) = deleteProjectImpl(projectId, confirmed)
    fun select(id: String) { selectImpl(id); refreshLiveConnectionNotification() }
    fun takeOver() = takeOverImpl()
    fun showArchived(value: Boolean) = showArchivedImpl(value)
    internal fun rename(target: String, newName: String) = renameImpl(target, newName)
    internal fun lifecycle(action: String, target: String, confirmed: Boolean = false, messageId: String = "") =
        lifecycleImpl(action, target, confirmed, messageId)
    internal fun forkFromMessage(target: String, messageId: String) = forkFromMessageImpl(target, messageId)
    internal fun observe(target: String) = observeImpl(target)
    fun refreshThreadsIfStale(maxAgeMs: Long = 45_000L) = refreshThreadsIfStaleImpl(maxAgeMs)
    fun refreshThreads() = refreshThreadsImpl(clearExisting = false)
    internal fun refreshThreads(clearExisting: Boolean) = refreshThreadsImpl(clearExisting)
    fun more() = moreImpl()

    fun chooseModel(model: String, effort: String) = chooseModelImpl(model, effort)
    fun refreshNativeCommands() = refreshNativeCommandsImpl()
    fun refreshReferences(force: Boolean = true) = refreshReferencesImpl(force)
    fun queryWorkspaceFiles(query: String = "") = queryWorkspaceFilesImpl(query)
    internal fun resetCatalogueCache(clearVisible: Boolean) = resetCatalogueCacheImpl(clearVisible)
    internal fun loadCatalogue(key: String, agent: String, workspace: String) = loadCatalogueImpl(key, agent, workspace)
    internal fun scopeNewChat(agent: String, workspace: String) = scopeNewChatImpl(agent, workspace)
    private fun refreshAgentsCatalogue() = refreshAgentsCatalogueImpl()
    internal fun send(text: String, model: String, effort: String = "", references: List<PromptReference> = emptyList()): Boolean =
        sendImpl(text, model, effort, references)
    internal fun sendQueuedFollowUp(item: QueuedFollowUp, model: String, effort: String = ""): Boolean =
        sendImpl(
            text = item.text,
            model = model,
            effort = effort,
            references = item.references,
            explicitAttachments = item.attachments,
            returnTrueOnSent = true,
        )
    fun stop() = stopImpl()
    fun refreshSessionStatus(force: Boolean = false, silent: Boolean = false) = refreshSessionStatusImpl(force, silent)
    fun refreshGoal() = refreshGoalImpl()
    fun setGoal(objective: String = "", budget: String = "", status: String = "") = setGoalImpl(objective, budget, status)
    fun clearGoal() = clearGoalImpl()
    fun refreshAntigravityOptions() = requestAntigravityOptionsImpl()
    fun bindOrchestratorScope(runId: String) = bindOrchestratorScopeImpl(runId)
    fun clearOrchestratorScopes() = clearOrchestratorScopesImpl()
    private fun handleOrchestratorRunUpdatedEvent(updated: OrchestratorRun, prevRun: OrchestratorRun?) =
        handleOrchestratorRunUpdatedEventImpl(updated, prevRun)
    fun sessionPermissions(profile: String = "") = sessionPermissionsImpl(profile)
    fun changeSessionMode(mode: String) = changeSessionModeImpl(mode)
    internal fun respondPlan(plan: ChatEntry, action: String) = respondPlanImpl(plan, action)
    fun answer(decision: JSONObject, result: JSONObject) = answerImpl(decision, result)
    internal fun switching(): Boolean = selectionRequests.isNotEmpty()
    internal fun request(method: String, params: JSONObject, tag: String = "", capabilities: BackendCapabilities? = null): Long? =
        sendRpcRequest(method, params, tag, capabilities)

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
    fun stageGitHunk(path: String, hunkIndex: Int, unstage: Boolean) =
        gitState.stageHunk(path, hunkIndex, unstage)
    fun discardGitHunk(path: String, hunkIndex: Int) =
        gitState.discardHunk(path, hunkIndex)
    fun discardGitFile(path: String, untracked: Boolean) = gitState.discardFile(path, untracked)
    fun clearHostSnippetsError() { hostSnippetsError = "" }
    fun refreshHostSnippets() {
        if (!connected || !hostSnippetsSupported) return
        val seq = snippetSyncSeq
        hostSnippetsError = ""
        request("snippets/list", JSONObject())?.let { id ->
            snippetRequests[id] = SnippetRequest("snippets/list", seq)
        }
    }
    internal fun upsertHostSnippet(snippet: PromptSnippet) {
        if (!connected || !hostSnippetsSupported) return
        val seq = ++snippetSyncSeq
        hostSnippetsError = ""
        val params = JSONObject()
            .put("name", snippet.name)
            .put("body", snippet.body)
            .apply {
                if (snippet.title.isNotEmpty()) put("title", snippet.title)
                if (snippet.description.isNotEmpty()) put("description", snippet.description)
                if (snippet.tags.isNotEmpty()) put("tags", JSONArray(snippet.tags))
            }
        request("snippets/upsert", params, snippet.name)?.let { id ->
            snippetRequests[id] = SnippetRequest("snippets/upsert", seq)
        }
    }
    fun deleteHostSnippet(name: String) {
        val clean = normalizeSnippetName(name)
        if (!connected || !hostSnippetsSupported || clean.isEmpty()) return
        val seq = ++snippetSyncSeq
        hostSnippetsError = ""
        request("snippets/delete", JSONObject().put("name", clean), clean)?.let { id ->
            snippetRequests[id] = SnippetRequest("snippets/delete", seq)
        }
    }
    internal fun applyHostSnippetResponse(id: Long, method: String, frame: JSONObject) {
        val tracked = snippetRequests.remove(id) ?: return
        if (!connected || tracked.method != method || method !in SNIPPET_RPC_METHODS) return
        val errObj = frame.optJSONObject("error")
        if (frame.has("error") || errObj != null) {
            val errMsg = errObj?.optString("message").orEmpty()
            if (isHostSnippetsUnsupportedError(errMsg)) {
                hostSnippetsSupported = false
                hostSnippetsError = ""
            } else {
                val fallback = errMsg.ifBlank { "unknown error" }
                hostSnippetsError = trNow(
                    "Host snippet sync failed: $fallback",
                    "Đồng bộ mẫu prompt với host thất bại: $fallback",
                    ModexI18n.current(),
                )
            }
            return
        }
        if (tracked.seq != snippetSyncSeq) return
        val result = frame.optJSONObject("result") ?: return
        if (result.optJSONArray("snippets") == null) return
        hostSnippetsError = ""
        val hostItems = parseHostSnippetsResponse(result)
        val store = (getApplication<Application>() as? ModexApplication)?.promptSnippets ?: return
        store.replaceAll(mergeHostSnippetsWithLocal(hostItems, store.snippets))
    }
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

    fun setAntigravityOption(id: String, value: String) = requestAntigravityOptionsImpl(id, value)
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
    fun refreshHostExtensions() = hostOps.refreshHostExtensions(selectedWorkspace)
    fun toggleHostMcp(id: String, enabled: Boolean) = hostOps.toggleHostMcp(id, enabled, selectedWorkspace)
    fun toggleHostSkill(id: String, enabled: Boolean) = hostOps.toggleHostSkill(id, enabled, selectedWorkspace)
    fun refreshComputerStatus() = computerState.refreshStatus()
    fun updateComputerConfig(patch: JSONObject) = computerState.updateConfig(patch)
    fun startComputerSandbox() = computerState.startSandbox()
    fun stopComputerSandbox(reason: String = "") = computerState.stopSandbox(reason)
    fun launchComputerApp(preset: String, url: String = "") = computerState.launchApp(preset, url)
    fun fetchComputerFrame(force: Boolean = false) = computerState.fetchFrame(force)
    fun setComputerWatching(watching: Boolean, paused: Boolean = !watching) = computerState.setWatching(watching, paused)
    fun sendComputerInput(params: JSONObject) = computerState.sendInput(params)
    fun setComputerTakeover(active: Boolean, reason: String = "") = computerState.setTakeover(active, reason)
    fun panicStopComputer(terminate: Boolean = false) = computerState.panicStop(terminate)
    fun getComputerClipboard() = computerState.clipboardGet()
    fun setComputerClipboard(text: String) = computerState.clipboardSet(text)
    fun startInternalBrowser(url: String = "") = computerState.startInternalBrowser(url)
    fun stopInternalBrowser() = computerState.stopInternalBrowser()
    fun openBrowserTab(source: String = "", url: String = "") = computerState.openBrowserTab(source, url)
    fun selectBrowserTab(tabId: String) = computerState.selectBrowserTab(tabId)
    fun attachBrowserTab(tabId: String) = computerState.attachBrowserTab(tabId)
    fun navigateBrowserTab(url: String, tabId: String = "") = computerState.navigateBrowserTab(url, tabId)
    fun closeBrowserTab(tabId: String) = computerState.closeBrowserTab(tabId)
    fun clearBrowserProfile() = computerState.clearBrowserProfile()
    fun connectBrowser(browserId: String) = computerState.connectBrowser(browserId)
    fun reloadBrowserExtension() = computerState.reloadBrowserExtension()
    fun registerComputerMcp(agent: String, enabled: Boolean) = computerState.registerMcp(agent, enabled)
    fun setComputerViewSource(source: String, tabId: String = "") = computerState.setViewSource(source, tabId)
    fun pickBrowserElement(nx: Int, ny: Int, tabId: String = "") = computerState.pickBrowserElement(nx, ny, tabId)
    fun removePickedElement(id: String) = computerState.removePickedElement(id)
    fun clearPickedElements() = computerState.clearPickedElements()
    fun dismissComputerTakeoverAlert() = computerState.dismissTakeoverAlert()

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
    fun deleteOrchestratorRun(runId: String) = orchestratorState.deleteRun(runId)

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

    override fun onCleared() {
        cancelBackgroundIdleSleepImpl()
        cancelExternalThreadsRefreshImpl()
        rpcQueue?.close()
        rpcQueue = null
        attachments.cancelActiveOperations()
        hostOps.resetHostReloadState()
        computerState.resetOnDisconnect()
        previewState.clearJobs()
        failPendingNotificationCallbacksImpl("ViewModel cleared")
        transport?.close()
        key?.fill(0)
        val app = getApplication<ModexApplication>()
        app.sessions.remove(storageName, this)
        if (app.session === this) app.session = null
    }
}
