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
import kotlinx.coroutines.sync.withLock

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
    private data class CheckpointRequest(val thread: String, val generation: Long, val revision: Long, val checkpointId: String = "", val method: String)
    private data class PreviewRequest(
        val thread: String,
        val generation: Long,
        val revision: Long,
        val method: String,
        val targetId: String = "",
        val autoOpen: Boolean = false,
        val silent: Boolean = false,
        val initialPath: String = "/",
        val switchToPane: Boolean = false,
    )
    private var listGeneration = 0L
    private var selectionGeneration = 0L
    private val listRequests = mutableMapOf<Long, Long>()
    private val sharedThreadPages = RuntimeThreadPages(LEGACY_ROUTED_AGENTS)
    private var lastThreadsRefreshedAtMs = 0L
    private var pendingProjects: MutableList<RemoteProject>? = null
    private val lifecycleRequests = mutableMapOf<Long, LifecycleRequest>()
    private val sessionRequests = mutableMapOf<Long, SessionRequest>()
    private val goalRequests = mutableMapOf<Long, GoalRequest>()
    private val checkpointRequests = mutableMapOf<Long, CheckpointRequest>()
    private val previewRequests = mutableMapOf<Long, PreviewRequest>()
    private data class AccountOrchestratorRequest(
        val method: String,
        val connectionGeneration: Long,
        val revision: Long,
        val agent: String = "",
        val accountId: String = "",
        val onSuccess: (() -> Unit)? = null,
        val fromPreviewAnnotation: Boolean = false,
    )
    private var connectionGeneration = 0L
    private var accountsRevision = 0L
    private var orchestratorRevision = 0L
    private var orchestratorRunRevision = 0L
    private val accountOrchestratorRequests = mutableMapOf<Long, AccountOrchestratorRequest>()
    private var settingsRevision = 0L
    private var quotaRevision = 0L
    private var contextRevision = 0L
    private var modelRevision = 0L
    private var goalRevision = 0L
    private var checkpointListRevision = 0L
    private var checkpointPreviewRevision = 0L
    private var previewListRevision = 0L
    private var previewTunnelGeneration = 0L
    private var previewAnnotationGeneration = 0L
    private var previewAutoProbeJob: kotlinx.coroutines.Job? = null
    private var pendingPreviewListRetry = false
    private val previewTunnelMutex = kotlinx.coroutines.sync.Mutex()
    private var quotaSnapshot by mutableStateOf<JSONObject?>(null)
    private var quotaFailure by mutableStateOf("")
    val usageWarning: String get() = usageLimitWarning(quotaSnapshot).ifBlank { quotaFailure }
    private val observationRequests = mutableMapOf<Long, Pair<String, Long>>()
    private val notificationCallbacks = NotificationCallbackTracker()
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
    private val knownOrchStepThreadIds = LinkedHashSet<String>()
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
    internal var checkpoints by mutableStateOf(emptyList<CheckpointItem>()); private set
    var currentCheckpointId by mutableStateOf(""); private set
    var checkpointsLoading by mutableStateOf(false); private set
    var checkpointsError by mutableStateOf(""); private set
    var checkpointsUnsupportedReason by mutableStateOf(""); private set
    internal var checkpointPreview by mutableStateOf<CheckpointPreview?>(null); private set
    var checkpointPreviewLoading by mutableStateOf(false); private set
    var checkpointPreviewError by mutableStateOf(""); private set
    var checkpointRestoring by mutableStateOf(false); private set
    internal var restoredBanner by mutableStateOf<RestoredBanner?>(null); private set
    internal var previewTargets by mutableStateOf(emptyList<PreviewTarget>()); private set
    var previewTargetsLoading by mutableStateOf(false); private set
    var previewTargetsError by mutableStateOf(""); private set
    internal var activePreviewTunnel by mutableStateOf<PreviewTunnel?>(null); private set
    var previewTunnelConnecting by mutableStateOf(false); private set
    var previewTunnelError by mutableStateOf(""); private set
    var previewAnnotationSending by mutableStateOf(false); private set
    var previewAnnotationError by mutableStateOf(""); private set
    var previewAnnotationSentNonce by mutableIntStateOf(0); private set
    var previewCodeUpdated by mutableStateOf(false); private set
    var previewDismissedPorts by mutableStateOf(emptySet<Int>()); private set
    var previewOpenPaneNonce by mutableIntStateOf(0); private set
    internal var agentAccounts by mutableStateOf<List<AgentAccountSummary>>(emptyList()); private set
    var agentAccountsLoading by mutableStateOf(false); private set
    var agentAccountsError by mutableStateOf(""); private set
    var accountMutatingAgent by mutableStateOf(""); private set
    internal var accountLoginPrompt by mutableStateOf<AccountLoginPrompt?>(null); private set
    internal var orchestratorConfig by mutableStateOf<OrchestratorConfigState?>(null); private set
    var orchestratorLoading by mutableStateOf(false); private set
    var orchestratorSaving by mutableStateOf(false); private set
    internal var hostReloadState by mutableStateOf(HostReloadUiState()); private set
    private var hostReloadJob: kotlinx.coroutines.Job? = null
    private var hostReloadPollJob: kotlinx.coroutines.Job? = null
    private var hostReloadGeneration = 0L
    internal var hostStorageState by mutableStateOf(HostStorageUiState()); private set
    private data class StorageRequest(val method: String, val generation: Long, val revision: Long, val dryRun: Boolean)
    private val storageRequests = mutableMapOf<Long, StorageRequest>()
    private var hostStorageGeneration = 0L
    private var storageStatusRevision = 0L
    private var storageCleanupRevision = 0L
    var orchestratorError by mutableStateOf(""); private set
    internal var orchestratorRuns by mutableStateOf<List<OrchestratorRun>>(emptyList()); private set
    var activeOrchestratorRunId by mutableStateOf(""); private set
    var orchestratorRunLoading by mutableStateOf(false); private set
    var orchestratorRunActionBusy by mutableStateOf(false); private set
    var orchestratorRunError by mutableStateOf(""); private set
    var openOrchestratorPaneNonce by mutableIntStateOf(0); private set
    var pendingOrchestratorPaneOpen by mutableStateOf(false); private set
    var orchestratorPaneVisible by mutableStateOf(false); private set
    var previewOrchestratorRunId by mutableStateOf(""); private set
    var checkpointOrchestratorRunId by mutableStateOf(""); private set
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
    internal var orchestratorRoleModels by mutableStateOf(emptyList<ModelOption>()); private set
    var orchestratorRoleModelsStatus by mutableStateOf(""); private set
    internal var orchestratorRoleModelsScope by mutableStateOf<RuntimeScope?>(null); private set
    var orchestratorRoleModelsLoading by mutableStateOf(false); private set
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
                orchestratorRoleModels = value
                orchestratorRoleModelsStatus = status
                if (cacheScope != null) orchestratorRoleModelsScope = cacheScope
                if (loading != null) orchestratorRoleModelsLoading = loading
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
        orchestratorRoleModelsLoading = false
        if (clearVisible) {
            models = emptyList(); modelCatalogStatus = ""
            newChatModels = emptyList(); newChatModelCatalogStatus = ""; newChatModelsScope = null
            orchestratorRoleModels = emptyList(); orchestratorRoleModelsStatus = ""; orchestratorRoleModelsScope = null
        }
    }

    private fun catalogue(key: String): List<ModelOption> = when (key) {
        "session-models" -> models
        "orch-role-models" -> orchestratorRoleModels
        else -> newChatModels
    }

    private fun clearCatalogueLoadingFlag(key: String) {
        when (key) {
            "new-models" -> newChatModelsLoading = false
            "orch-role-models" -> orchestratorRoleModelsLoading = false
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
                (key == "orch-role-models" && orchestratorRoleModelsScope != cacheScope)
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
                        if (grouped.isNotEmpty()) sharedThreadPages.seed(agentId, grouped)
                    }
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
                            sidebarCacheToJson(projectsSnap, threadsSnap, titlesSnap, workspacesSnap, agentsSnap, membershipSnap)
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
        checkpoints = emptyList(); currentCheckpointId = ""; checkpointsLoading = false; checkpointsError = ""; checkpointsUnsupportedReason = ""
        checkpointPreview = null; checkpointPreviewLoading = false; checkpointPreviewError = ""; checkpointRestoring = false
        restoredBanner = null
        checkpointOrchestratorRunId = ""
        checkpointListRevision++; checkpointPreviewRevision++
        checkpointRequests.clear()
        closePreviewTunnel()
        previewAutoProbeJob?.cancel()
        previewAutoProbeJob = null
        pendingPreviewListRetry = false
        previewOrchestratorRunId = ""
        previewCodeUpdated = false
        previewDismissedPorts = emptySet()
        previewTargets = emptyList(); previewTargetsLoading = false; previewTargetsError = ""
        previewAnnotationGeneration++
        previewAnnotationSending = false; previewAnnotationError = ""
        previewListRevision++
        previewRequests.clear()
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
        notificationCallbacks.failAll(reason)
    }
    private fun clearJournalState(replacement: JournalState = JournalState()) {
        failPendingNotificationCallbacks("Connection reset")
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
            resetHostAccountsAndOrchestratorState()
            resetHostReloadState()
            resetHostStorageState()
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
                                            "accounts/switch", "accounts/create", "accounts/delete", "orchestrator/config/set",
                                            "orchestrator/run/start", "orchestrator/run/approve", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup",
                                        )
                                    }
                                    val uncertainOrch = pending.values.any { it.first.startsWith("orchestrator/run/") }
                                    invalidateSessionRequests()
                                    clearJournalState(signal.journal)
                                    if (uncertain) error = "Session reconnected. Review the conversation before repeating any action whose result was unclear."
                                    persist()
                                    resetHostAccountsAndOrchestratorState(preserveActiveRun = capabilities.orchestratorRuns)
                                    if (uncertainOrch) {
                                        orchestratorRunError = "Session reconnected. Refresh the Orchestrator run before repeating an action whose result was unclear."
                                    }
                                } else {
                                    resetHostAccountsAndOrchestratorState(preserveActiveRun = false)
                                }
                                resetHostReloadState()
                                resetHostStorageState()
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
                                if (capabilities.orchestratorRuns) refreshOrchestratorRuns()
                                request("status", JSONObject())
                                scopeNewChat(defaultAgent, "")
                                runningThreads.filterNot { isOrchStepThread(it) }.take(32).forEach(::observe)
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
                    resetHostReloadState()
                    resetHostStorageState()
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
        knownOrchStepThreadIds.clear()
        val current = transport; transport = null; connected = false; usingRelay = false; connecting = false; projectCreating = false; agentsLoading = false; agentsDiscovered = false
        resetHostAccountsAndOrchestratorState()
        resetHostReloadState()
        resetHostStorageState()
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
        listGeneration++; listRequests.clear(); lifecycleRequests.clear(); actionThreads = emptySet(); actionProjects = emptySet()
        sharedThreadPages.cancelPending(); catalogueRequests.invalidate(); pendingProjects = null
        catalogueCursors.clear(); pendingCatalogueEntries.clear(); catalogueBackgroundRefresh.clear(); newChatModelsLoading = false
        observationRequests.clear(); observationAgain.clear(); threadListLoading = false
        accountOrchestratorRequests.clear()
        agentAccountsLoading = false
        accountMutatingAgent = ""
        orchestratorLoading = false
        orchestratorSaving = false
        orchestratorRunLoading = false
        orchestratorRunActionBusy = false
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
        if (!connected || target.isBlank() || legacyIsSubagentThreadId(target) || target in knownSubagentIds || isOrchStepThread(target)) return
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

    private fun currentCheckpointScopeThread(): String =
        checkpointOrchestratorRunId.trim().takeIf { it.isNotBlank() }?.let(::orchestratorRunNavThreadId) ?: selected

    private fun currentCheckpointScopeWorkspace(): String {
        val runId = checkpointOrchestratorRunId.trim()
        if (runId.isNotBlank()) {
            return orchestratorRuns.firstOrNull { it.id == runId }?.workspace.orEmpty()
        }
        return selectedWorkspace.ifBlank { threadWorkspaces[selected].orEmpty() }
    }

    private fun currentCheckpointGeneration(): Long =
        if (checkpointOrchestratorRunId.isNotBlank()) connectionGeneration else selectionGeneration

    private fun checkpointsSupportedForScope(scopeThread: String): Boolean =
        if (scopeThread.startsWith("orch:")) backendCapabilities.checkpoints else sessionCapabilities.checkpoints

    private fun checkpointBusyForScope(scopeThread: String): Boolean {
        if (scopeThread.startsWith("orch:")) {
            val runId = scopeThread.removePrefix("orch:").trim()
            val run = orchestratorRuns.firstOrNull { it.id == runId }
            return run == null || run.isActive || orchestratorRunActionBusy
        }
        return switching() || busy || decisions.any { it.optString("thread_id") == selected }
    }

    private fun resetCheckpointTransientState() {
        checkpoints = emptyList()
        currentCheckpointId = ""
        checkpointsLoading = false
        checkpointsError = ""
        checkpointsUnsupportedReason = ""
        checkpointPreview = null
        checkpointPreviewLoading = false
        checkpointPreviewError = ""
        checkpointRestoring = false
        restoredBanner = null
        checkpointListRevision++
        checkpointPreviewRevision++
        checkpointRequests.clear()
    }

    private fun currentPreviewScopeThread(): String =
        previewOrchestratorRunId.trim().takeIf { it.isNotBlank() }?.let(::orchestratorRunNavThreadId) ?: selected

    private fun currentPreviewRpcWorkspace(): String {
        val runId = previewOrchestratorRunId.trim()
        if (runId.isNotBlank()) {
            return orchestratorRuns.firstOrNull { it.id == runId }?.workspace.orEmpty()
        }
        return selectedWorkspace
    }

    private fun currentPreviewGeneration(): Long =
        if (previewOrchestratorRunId.isNotBlank()) connectionGeneration else selectionGeneration

    private fun previewSupportedForScope(scopeThread: String): Boolean =
        if (scopeThread.startsWith("orch:")) backendCapabilities.previewTunnel else sessionCapabilities.previewTunnel

    private fun resetPreviewTransientState(closeTunnel: Boolean) {
        if (closeTunnel) {
            closePreviewTunnel()
        }
        previewAutoProbeJob?.cancel()
        previewAutoProbeJob = null
        pendingPreviewListRetry = false
        previewTargets = emptyList()
        previewTargetsLoading = false
        previewTargetsError = ""
        previewDismissedPorts = emptySet()
        previewListRevision++
        previewAnnotationGeneration++
        previewAnnotationSending = false
        previewAnnotationError = ""
        previewRequests.clear()
    }

    fun bindOrchestratorScope(runId: String) {
        val cleanId = runId.trim()
        if (cleanId.isBlank()) return
        val cpChanged = checkpointOrchestratorRunId != cleanId
        if (cpChanged) {
            checkpointOrchestratorRunId = cleanId
            resetCheckpointTransientState()
        }
        if (connected && backendCapabilities.checkpoints &&
            (cpChanged || (checkpoints.isEmpty() && checkpointsUnsupportedReason.isEmpty() && checkpointsError.isEmpty() && !checkpointsLoading))
        ) {
            refreshCheckpoints()
        }
        if (previewOrchestratorRunId != cleanId) {
            val hadPreviousScope = previewOrchestratorRunId.isNotBlank() || selected.isNotBlank()
            previewOrchestratorRunId = cleanId
            resetPreviewTransientState(closeTunnel = hadPreviousScope && activePreviewTunnel != null)
            if (connected && backendCapabilities.previewTunnel) {
                refreshPreviewTargets(silent = true)
            }
        } else if (connected && backendCapabilities.previewTunnel && previewTargets.isEmpty() && !previewTargetsLoading) {
            refreshPreviewTargets(silent = true)
        }
    }

    fun clearOrchestratorScopes() {
        if (checkpointOrchestratorRunId.isNotBlank()) {
            checkpointOrchestratorRunId = ""
            resetCheckpointTransientState()
        }
        if (previewOrchestratorRunId.isNotBlank()) {
            previewOrchestratorRunId = ""
            resetPreviewTransientState(closeTunnel = activePreviewTunnel != null)
            if (connected && selected.isNotBlank() && sessionCapabilities.previewTunnel) {
                refreshPreviewTargets(silent = true)
            }
        }
    }

    fun refreshCheckpoints() {
        val scopeThread = currentCheckpointScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!checkpointsSupportedForScope(scopeThread) || !connected || scopeThread.isBlank() || (!isOrch && switching())) return
        val rev = ++checkpointListRevision
        val gen = currentCheckpointGeneration()
        checkpointsLoading = true
        checkpointsError = ""
        val workspace = currentCheckpointScopeWorkspace()
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("limit", 30), workspace)
        request("checkpoints/list", params, scopeThread)?.let {
            checkpointRequests[it] = CheckpointRequest(scopeThread, gen, revision = rev, method = "checkpoints/list")
        } ?: run { checkpointsLoading = false }
    }

    fun previewCheckpoint(checkpointId: String) {
        val scopeThread = currentCheckpointScopeThread()
        val isOrch = scopeThread.startsWith("orch:")
        if (!checkpointsSupportedForScope(scopeThread) || !connected || scopeThread.isBlank() || checkpointId.isBlank() || (!isOrch && switching())) return
        val rev = ++checkpointPreviewRevision
        val gen = currentCheckpointGeneration()
        checkpointPreview = null
        checkpointPreviewLoading = true
        checkpointPreviewError = ""
        val workspace = currentCheckpointScopeWorkspace()
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("checkpoint_id", checkpointId), workspace)
        request("checkpoints/preview", params, scopeThread)?.let {
            checkpointRequests[it] = CheckpointRequest(scopeThread, gen, revision = rev, checkpointId = checkpointId, method = "checkpoints/preview")
        } ?: run { checkpointPreviewLoading = false }
    }

    fun clearCheckpointPreview() {
        checkpointPreviewRevision++
        checkpointPreview = null
        checkpointPreviewLoading = false
        checkpointPreviewError = ""
    }

    fun restoreCheckpoint(checkpointId: String) {
        val scopeThread = currentCheckpointScopeThread()
        if (!checkpointsSupportedForScope(scopeThread) || !connected || scopeThread.isBlank() || checkpointId.isBlank() ||
            checkpointRestoring || checkpointBusyForScope(scopeThread)) return
        val rev = checkpointPreviewRevision
        val gen = currentCheckpointGeneration()
        checkpointRestoring = true
        checkpointPreviewError = ""
        val workspace = currentCheckpointScopeWorkspace()
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("checkpoint_id", checkpointId), workspace)
        request("checkpoints/restore", params, scopeThread)?.let {
            checkpointRequests[it] = CheckpointRequest(scopeThread, gen, revision = rev, checkpointId = checkpointId, method = "checkpoints/restore")
        } ?: run { checkpointRestoring = false }
    }

    fun dismissRestoredBanner() {
        restoredBanner = null
    }

    private fun applyCheckpointResponse(method: String, req: CheckpointRequest?, frame: JSONObject) {
        val scopeThread = currentCheckpointScopeThread()
        val scopeGen = currentCheckpointGeneration()
        val active = req != null && connected && req.thread == scopeThread && req.generation == scopeGen
        fun syncFlags() {
            checkpointsLoading = checkpointRequests.values.any {
                it.method == "checkpoints/list" && it.thread == scopeThread && it.generation == scopeGen && it.revision == checkpointListRevision
            }
            checkpointPreviewLoading = checkpointRequests.values.any {
                it.method == "checkpoints/preview" && it.thread == scopeThread && it.generation == scopeGen && it.revision == checkpointPreviewRevision
            }
            checkpointRestoring = checkpointRequests.values.any {
                it.method == "checkpoints/restore" && it.thread == scopeThread && it.generation == scopeGen
            }
        }
        syncFlags()
        if (!active) return
        if (method == "checkpoints/list" && !shouldApplyCheckpointListResponse(
                connected = connected,
                requestThread = req!!.thread,
                selectedThread = scopeThread,
                requestGeneration = req.generation,
                currentGeneration = scopeGen,
                requestRevision = req.revision,
                currentListRevision = checkpointListRevision,
            )
        ) return
        if (method == "checkpoints/preview" && req!!.revision != checkpointPreviewRevision) return
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            when (method) {
                "checkpoints/list" -> checkpointsError = explainCheckpointError(errMsg, restoring = false)
                "checkpoints/preview" -> checkpointPreviewError = explainCheckpointError(errMsg, restoring = false)
                "checkpoints/restore" -> checkpointPreviewError = explainCheckpointError(errMsg, restoring = true)
            }
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            when (method) {
                "checkpoints/list" -> checkpointsError = explainCheckpointError("", restoring = false)
                "checkpoints/preview" -> checkpointPreviewError = explainCheckpointError("", restoring = false)
                "checkpoints/restore" -> checkpointPreviewError = explainCheckpointError("", restoring = true)
            }
            return
        }
        when (method) {
            "checkpoints/list" -> {
                val parsed = readCheckpointsList(result)
                checkpoints = parsed.items
                checkpointsUnsupportedReason = parsed.unsupportedReason
                currentCheckpointId = parsed.currentCheckpointId
                checkpointsError = ""
            }
            "checkpoints/preview" -> {
                val parsed = readCheckpointPreview(result)
                if (parsed == null) {
                    checkpointPreviewError = explainCheckpointError("", restoring = false)
                } else {
                    checkpointPreview = parsed
                    checkpointPreviewError = ""
                }
            }
            "checkpoints/restore" -> {
                val outcome = readCheckpointRestoreOutcome(result)
                if (outcome == null) {
                    checkpointPreviewError = explainCheckpointError("", restoring = true)
                } else {
                    val targetTitle = checkpoints.firstOrNull { it.id == outcome.restoredId }?.localizedTitle() ?: "checkpoint"
                    val synced = applyCheckpointRestoredToState(
                        items = checkpoints,
                        currentCheckpointId = currentCheckpointId,
                        listRevision = checkpointListRevision,
                        restoredId = outcome.restoredId,
                        safetyCheckpoint = outcome.safetyCheckpoint,
                    )
                    checkpoints = synced.items
                    currentCheckpointId = synced.currentCheckpointId
                    checkpointListRevision = synced.listRevision
                    syncFlags()
                    checkpointPreviewRevision++
                    checkpointPreview = null
                    checkpointPreviewError = ""
                    restoredBanner = RestoredBanner(
                        restoredId = outcome.restoredId,
                        restoredTitle = targetTitle,
                        safetyCheckpointId = outcome.undoCheckpointId,
                        filesAdded = outcome.filesAdded,
                        filesModified = outcome.filesModified,
                        filesDeleted = outcome.filesDeleted,
                        restoredAtMs = System.currentTimeMillis(),
                    )
                    if (shouldMarkPreviewUpdatedAfterRestore(outcome, activePreviewTunnel != null)) {
                        previewCodeUpdated = true
                    }
                    if (!req.thread.startsWith("orch:")) {
                        refreshSessionStatus()
                    }
                }
            }
        }
    }

    fun refreshPreviewTargets(silent: Boolean = false) {
        val scopeThread = currentPreviewScopeThread()
        val scopeGen = currentPreviewGeneration()
        if (!previewSupportedForScope(scopeThread) || !connected || scopeThread.isBlank()) return
        val inFlight = previewRequests.values.any {
            it.method == "preview/list" && it.thread == scopeThread && it.generation == scopeGen
        }
        if (inFlight) {
            if (!silent) {
                previewTargetsLoading = true
                previewTargetsError = ""
                pendingPreviewListRetry = true
            }
            return
        }
        previewListRevision++
        val rev = previewListRevision
        if (!silent) {
            previewTargetsLoading = true
            previewTargetsError = ""
        }
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread), currentPreviewRpcWorkspace())
        request("preview/list", params, scopeThread)?.let {
            previewRequests[it] = PreviewRequest(
                thread = scopeThread,
                generation = scopeGen,
                revision = rev,
                method = "preview/list",
                silent = silent,
            )
        } ?: run {
            if (!silent) previewTargetsLoading = false
        }
    }

    private fun schedulePostTurnPreviewProbe() {
        val originThread = currentPreviewScopeThread()
        if (!previewSupportedForScope(originThread) || !connected || originThread.isBlank()) return
        previewAutoProbeJob?.cancel()
        refreshPreviewTargets(silent = true)
        val originGen = currentPreviewGeneration()
        previewAutoProbeJob = viewModelScope.launch {
            kotlinx.coroutines.delay(2000L)
            if (!connected || currentPreviewScopeThread() != originThread || currentPreviewGeneration() != originGen || activePreviewTunnel != null) {
                return@launch
            }
            val recentLinks = if (originThread.startsWith("orch:")) {
                val runId = originThread.removePrefix("orch:").trim()
                latestOrchestratorPreviewLinks(orchestratorRuns.firstOrNull { it.id == runId })
            } else {
                latestAssistantPreviewLinks(messages)
            }
            if (resolveAutoPreviewSuggestion(previewTargets, activePreviewTunnel, previewDismissedPorts, recentLinks) == null) {
                refreshPreviewTargets(silent = true)
            }
        }
    }

    fun registerPreviewPort(
        port: Int,
        label: String = "",
        autoOpen: Boolean = true,
        initialPath: String = "/",
        switchToPane: Boolean = false,
    ) {
        val scopeThread = currentPreviewScopeThread()
        val scopeGen = currentPreviewGeneration()
        if (!previewSupportedForScope(scopeThread) || !connected || scopeThread.isBlank() || port !in 1..65535) return
        if (switchToPane) previewOpenPaneNonce++
        previewTargetsLoading = true
        previewTargetsError = ""
        val params = withWorkspace(JSONObject().put("thread_id", scopeThread).put("port", port), currentPreviewRpcWorkspace()).apply {
            val cleanLabel = label.trim().take(80)
            if (cleanLabel.isNotEmpty()) put("label", cleanLabel)
        }
        request("preview/register", params, scopeThread)?.let {
            previewRequests[it] = PreviewRequest(
                thread = scopeThread,
                generation = scopeGen,
                revision = previewListRevision,
                method = "preview/register",
                autoOpen = autoOpen,
                initialPath = sanitizePreviewPath(initialPath),
                switchToPane = switchToPane,
            )
        } ?: run {
            previewTargetsLoading = false
        }
    }

    fun unregisterPreviewTarget(targetId: String) {
        val cleanId = targetId.trim()
        val scopeThread = currentPreviewScopeThread()
        val scopeGen = currentPreviewGeneration()
        if (!previewSupportedForScope(scopeThread) || !connected || scopeThread.isBlank() || cleanId.isEmpty()) return
        if (activePreviewTunnel?.target?.id == cleanId) {
            closePreviewTunnel()
        }
        previewTargetsError = ""
        request("preview/unregister", JSONObject().put("id", cleanId), scopeThread)?.let {
            previewRequests[it] = PreviewRequest(scopeThread, scopeGen, previewListRevision, "preview/unregister", targetId = cleanId)
        }
    }

    internal fun openPreviewTarget(
        target: PreviewTarget,
        initialPath: String = "/",
        switchToPane: Boolean = false,
    ) {
        val originThread = currentPreviewScopeThread()
        if (!previewSupportedForScope(originThread) || !connected || originThread.isBlank()) return
        if (target.port in 1..65535 && target.port in previewDismissedPorts) {
            previewDismissedPorts = previewDismissedPorts - target.port
        }
        val safePath = sanitizePreviewPath(initialPath)
        if (switchToPane) previewOpenPaneNonce++
        val existing = activePreviewTunnel
        if (existing != null && !previewTunnelConnecting &&
            existing.target.port == target.port && existing.target.host == target.host
        ) {
            activePreviewTunnel = existing.copy(
                target = target,
                initialPath = safePath,
                navigationNonce = existing.navigationNonce + 1,
            )
            previewTunnelError = ""
            previewCodeUpdated = false
            return
        }
        val currentTransport = transport ?: return
        val gen = ++previewTunnelGeneration
        val originGen = currentPreviewGeneration()
        previewTunnelConnecting = true
        previewTunnelError = ""
        previewCodeUpdated = false
        viewModelScope.launch {
            previewTunnelMutex.withLock {
                if (previewTunnelGeneration != gen || transport !== currentTransport || !connected ||
                    currentPreviewScopeThread() != originThread || currentPreviewGeneration() != originGen
                ) {
                    return@withLock
                }
                val result = withContext(Dispatchers.IO) {
                    runCatching { currentTransport.openPreviewTunnel(target.host, target.port) }
                }
                if (previewTunnelGeneration != gen || transport !== currentTransport || !connected ||
                    currentPreviewScopeThread() != originThread || currentPreviewGeneration() != originGen
                ) {
                    if (result.isSuccess && transport === currentTransport) {
                        withContext(Dispatchers.IO) { runCatching { currentTransport.closePreviewTunnel() } }
                    }
                    return@withLock
                }
                previewTunnelConnecting = false
                result.onSuccess { localPort ->
                    activePreviewTunnel = PreviewTunnel(
                        target = target,
                        localPort = localPort,
                        initialPath = safePath,
                    )
                    previewTunnelError = ""
                    previewCodeUpdated = false
                }.onFailure { failure ->
                    activePreviewTunnel = null
                    previewTunnelError = explainPreviewError(failure.message.orEmpty())
                }
            }
        }
    }

    internal fun openLocalPreviewUrl(link: PreviewLoopbackLink) {
        val scopeThread = currentPreviewScopeThread()
        if (!previewSupportedForScope(scopeThread) || !connected || scopeThread.isBlank()) return
        val existing = previewTargets.firstOrNull { it.port == link.port }
        if (existing != null) {
            openPreviewTarget(existing, initialPath = link.path, switchToPane = true)
        } else {
            registerPreviewPort(
                port = link.port,
                label = "",
                autoOpen = true,
                initialPath = link.path,
                switchToPane = true,
            )
        }
    }

    fun dismissPreviewSuggestion(port: Int) {
        if (port in 1..65535) {
            previewDismissedPorts = previewDismissedPorts + port
        }
    }

    fun markPreviewReloaded() {
        previewCodeUpdated = false
    }

    fun askAgentToStartApp(): Boolean {
        val orchRunId = previewOrchestratorRunId.trim()
        if (orchRunId.isNotEmpty()) {
            if (!backendCapabilities.previewTunnel || !backendCapabilities.orchestratorRuns || !connected || orchestratorRunActionBusy) {
                return false
            }
            val run = orchestratorRuns.firstOrNull { it.id == orchRunId } ?: return false
            if (!run.isTerminal) return false
            sendOrchestratorFollowUp(runId = run.id, message = ASK_AGENT_START_APP_PROMPT, replan = false)
            return true
        }
        val capabilities = sessionCapabilities
        if (!capabilities.previewTunnel || !connected || busy || stopping || steerSending ||
            modeChanging || permissionsWorking || planResponding || attachments.working ||
            historyLoading || switching() || selected.isBlank() || ownedThread != selected
        ) {
            return false
        }
        if (decisions.any { it.optString("thread_id") == selected }) return false
        if (capabilities.sessionOptions &&
            (agyOptionsUncertain || agyModeRestoreRequired || (capabilities.sessionModes && agyOptionsLoading))
        ) {
            return false
        }
        val agent = sessionAgent
        val choice = resolveModelChoice(ModelChoice(sessionModel, sessionEffort), null, runtimeDefaultModel(agent), models)
        if (capabilities.providerModelDisambiguation && ambiguousOpenCodeModel(choice.model, models)) {
            error = CHOOSE_OPENCODE_PROVIDER
            return false
        }
        val params = withWorkspace(
            capabilities.supportedTurnStartParams(selected, ASK_AGENT_START_APP_PROMPT, choice.model, choice.effort, emptyList(), emptyList()),
            selectedWorkspace,
        )
        val reqId = request("turn/start", params, selected) ?: return false
        if (jumpedHistory != null) returnToLatestHistory()
        sessions.sent(ChatEntry(role = "You", text = ASK_AGENT_START_APP_PROMPT))
        if (capabilities.sessionOptions) {
            steeringDrafts[reqId] = SteeringDraft(selected, null)
        }
        cacheVisibleHistory()
        persist()
        return true
    }

    fun closePreviewTunnel(dismissPort: Boolean = false) {
        val gen = ++previewTunnelGeneration
        val previous = activePreviewTunnel
        previewDismissedPorts = dismissPortOnTunnelClose(previewDismissedPorts, previous, dismissPort)
        activePreviewTunnel = null
        previewTunnelConnecting = false
        previewTunnelError = ""
        previewCodeUpdated = false
        val currentTransport = transport ?: return
        viewModelScope.launch {
            previewTunnelMutex.withLock {
                if (previewTunnelGeneration != gen) return@withLock
                withContext(Dispatchers.IO) {
                    runCatching { currentTransport.closePreviewTunnel() }
                }
            }
        }
    }

    fun clearPreviewAnnotationError() {
        previewAnnotationError = ""
    }

    internal fun sendPreviewAnnotation(submission: PreviewAnnotationSubmission) {
        val orchRunId = previewOrchestratorRunId.trim()
        if (orchRunId.isNotEmpty()) {
            if (!backendCapabilities.previewTunnel || !backendCapabilities.orchestratorRuns || previewAnnotationSending) return
            if (!connected) {
                previewAnnotationError = "Reconnect to the host before sending visual feedback."
                return
            }
            val run = orchestratorRuns.firstOrNull { it.id == orchRunId }
            if (run == null) {
                previewAnnotationError = "Orchestrator run not found. Refresh and try again."
                return
            }
            if (!run.isTerminal || orchestratorRunActionBusy) {
                previewAnnotationError = if (run.isAwaitingApproval) {
                    "Resolve the pending Orchestrator approval gate before sending a visual annotation."
                } else {
                    "Wait for the current Orchestrator step to finish before sending a visual annotation."
                }
                return
            }
            val currentTransport = transport ?: return
            val currentConn = config ?: return
            val originWorkspace = run.worktreePath.ifBlank { run.workspace }
            val sendGen = ++previewAnnotationGeneration
            val originConnGen = connectionGeneration
            val bounds = computeAnnotationBounds(submission.strokes)
            val normalizedElement = submission.inspectedElement?.let { el ->
                el.copy(source = shortenInspectSource(el.source, originWorkspace))
            }
            previewAnnotationSending = true
            previewAnnotationError = ""
            viewModelScope.launch {
                try {
                    val (bytes, fileName) = withContext(Dispatchers.Default) {
                        composeAnnotatedBitmapBytes(submission.bitmap, submission.strokes)
                    }
                    val uploaded = withContext(Dispatchers.IO) {
                        currentTransport.uploadAttachment(currentConn.state, fileName, java.io.ByteArrayInputStream(bytes)) {}
                    }
                    if (previewAnnotationGeneration != sendGen || transport !== currentTransport || !connected ||
                        connectionGeneration != originConnGen || previewOrchestratorRunId != orchRunId
                    ) {
                        if (previewAnnotationGeneration == sendGen) {
                            previewAnnotationSending = false
                        }
                        return@launch
                    }
                    val liveRun = orchestratorRuns.firstOrNull { it.id == orchRunId }
                    if (liveRun == null || !liveRun.isTerminal || orchestratorRunActionBusy) {
                        previewAnnotationSending = false
                        previewAnnotationError = if (liveRun?.isAwaitingApproval == true) {
                            "Resolve the pending Orchestrator approval gate before sending a visual annotation."
                        } else {
                            "Orchestrator run state changed while uploading. Try sending again."
                        }
                        return@launch
                    }
                    val payload = PreviewAnnotationPayload(
                        uploadedPath = uploaded.path,
                        pageUrl = submission.pageUrl,
                        viewport = submission.viewport,
                        bounds = bounds,
                        comment = submission.comment,
                        voiceTranscript = submission.voiceTranscript,
                        consoleErrors = submission.consoleErrors,
                        networkErrors = submission.networkErrors,
                        inspectedElement = normalizedElement,
                    )
                    val parts = buildPreviewAnnotationParts(payload)
                    val rev = ++orchestratorRunRevision
                    orchestratorRunActionBusy = true
                    orchestratorRunError = ""
                    val params = JSONObject()
                        .put("run_id", orchRunId)
                        .put("replan", false)
                        .put("parts", parts)
                    val reqId = request("orchestrator/run/followup", params)
                    if (reqId == null) {
                        orchestratorRunActionBusy = false
                        previewAnnotationSending = false
                        previewAnnotationError = "Could not send visual feedback. Reconnect and try again."
                        return@launch
                    }
                    accountOrchestratorRequests[reqId] = AccountOrchestratorRequest(
                        method = "orchestrator/run/followup",
                        connectionGeneration = connectionGeneration,
                        revision = rev,
                        fromPreviewAnnotation = true,
                    )
                } catch (cancelled: kotlinx.coroutines.CancellationException) {
                    throw cancelled
                } catch (_: Exception) {
                    if (previewAnnotationGeneration == sendGen && connectionGeneration == originConnGen && previewOrchestratorRunId == orchRunId) {
                        previewAnnotationSending = false
                        previewAnnotationError = "Could not upload annotated screenshot. Check SFTP access and try again."
                    }
                }
            }
            return
        }
        val capabilities = sessionCapabilities
        if (!capabilities.previewTunnel || selected.isBlank() || previewAnnotationSending) return
        if (!connected) {
            previewAnnotationError = "Reconnect to the host before sending visual feedback."
            return
        }
        if (ownedThread != selected || historyLoading || switching()) {
            previewAnnotationError = "Wait for this conversation to finish loading before sending."
            return
        }
        if (modeChanging || permissionsWorking || planResponding) {
            previewAnnotationError = "Wait for the current session change to finish before sending."
            return
        }
        if (!capabilities.attachments) {
            previewAnnotationError = "This agent does not accept image attachments on this host."
            return
        }
        if (busy && (activeTurnId.isBlank() || stopping || !capabilities.steer || !capabilities.steerAttachments)) {
            previewAnnotationError = "Wait for the current turn to finish before sending a visual annotation."
            return
        }
        if (capabilities.sessionOptions &&
            (agyOptionsUncertain || agyModeRestoreRequired || (capabilities.sessionModes && agyOptionsLoading))
        ) {
            previewAnnotationError = "Refresh session settings before sending."
            return
        }
        val agent = sessionAgent
        val choice = resolveModelChoice(ModelChoice(sessionModel, sessionEffort), null, runtimeDefaultModel(agent), models)
        if (capabilities.providerModelDisambiguation && ambiguousOpenCodeModel(choice.model, models)) {
            previewAnnotationError = CHOOSE_OPENCODE_PROVIDER
            return
        }
        val currentTransport = transport ?: return
        val currentConn = config ?: return
        val originThread = selected
        val originWorkspace = selectedWorkspace
        val originSelection = selectionGeneration
        val sendGen = ++previewAnnotationGeneration
        val bounds = computeAnnotationBounds(submission.strokes)
        val normalizedElement = submission.inspectedElement?.let { el ->
            el.copy(source = shortenInspectSource(el.source, originWorkspace))
        }
        previewAnnotationSending = true
        previewAnnotationError = ""
        viewModelScope.launch {
            try {
                val (bytes, fileName) = withContext(Dispatchers.Default) {
                    composeAnnotatedBitmapBytes(submission.bitmap, submission.strokes)
                }
                val uploaded = withContext(Dispatchers.IO) {
                    currentTransport.uploadAttachment(currentConn.state, fileName, java.io.ByteArrayInputStream(bytes)) {}
                }
                if (previewAnnotationGeneration != sendGen || transport !== currentTransport || !connected ||
                    selected != originThread || ownedThread != originThread || selectionGeneration != originSelection || switching()
                ) {
                    if (previewAnnotationGeneration == sendGen) {
                        previewAnnotationSending = false
                    }
                    return@launch
                }
                val liveCapabilities = sessionCapabilities
                val liveTurnId = activeTurnId
                if (busy && (liveTurnId.isBlank() || stopping || !liveCapabilities.steer || !liveCapabilities.steerAttachments)) {
                    previewAnnotationSending = false
                    previewAnnotationError = "Turn state changed while uploading. Try sending again."
                    return@launch
                }
                val payload = PreviewAnnotationPayload(
                    uploadedPath = uploaded.path,
                    pageUrl = submission.pageUrl,
                    viewport = submission.viewport,
                    bounds = bounds,
                    comment = submission.comment,
                    voiceTranscript = submission.voiceTranscript,
                    consoleErrors = submission.consoleErrors,
                    networkErrors = submission.networkErrors,
                    inspectedElement = normalizedElement,
                )
                val parts = buildPreviewAnnotationParts(payload)
                val displayText = formatLocalPreviewDisplayText(payload)
                val params = withWorkspace(JSONObject().put("thread_id", originThread).put("parts", parts), originWorkspace).apply {
                    if (liveCapabilities.turnModelOverride) {
                        if (choice.model.isNotBlank()) put("model", choice.model.trim())
                        if (choice.effort.isNotBlank()) put("effort", choice.effort)
                    }
                }
                val method = if (liveTurnId.isNotEmpty()) {
                    params.put("turn_id", liveTurnId)
                    "turn/steer"
                } else {
                    "turn/start"
                }
                val reqId = request(method, params, originThread)
                if (reqId == null) {
                    previewAnnotationSending = false
                    previewAnnotationError = "Could not send visual feedback. Reconnect and try again."
                    return@launch
                }
                if (jumpedHistory != null) returnToLatestHistory()
                if (method == "turn/steer") {
                    steeringDrafts[reqId] = SteeringDraft(originThread, null, liveTurnId)
                } else {
                    sessions.sent(ChatEntry(role = "You", text = displayText, attachments = listOf(uploaded)))
                    if (liveCapabilities.sessionOptions) {
                        steeringDrafts[reqId] = SteeringDraft(originThread, null)
                    }
                    cacheVisibleHistory()
                    persist()
                }
                previewAnnotationSending = false
                previewAnnotationError = ""
                previewAnnotationSentNonce++
            } catch (cancelled: kotlinx.coroutines.CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                if (previewAnnotationGeneration == sendGen && selected == originThread && selectionGeneration == originSelection) {
                    previewAnnotationSending = false
                    previewAnnotationError = "Could not upload annotated screenshot. Check SFTP access and try again."
                }
            }
        }
    }

    private fun applyPreviewResponse(method: String, req: PreviewRequest?, frame: JSONObject) {
        val scopeThread = currentPreviewScopeThread()
        val scopeGen = currentPreviewGeneration()
        val active = req != null && connected && req.thread == scopeThread && req.generation == scopeGen
        val retryAfterList = active && method == "preview/list" && pendingPreviewListRetry
        if (retryAfterList) pendingPreviewListRetry = false
        previewTargetsLoading = pendingPreviewListRetry || previewRequests.values.any {
            it.thread == scopeThread && it.generation == scopeGen && !it.silent &&
                (it.method == "preview/list" && it.revision == previewListRevision || it.method == "preview/register")
        }
        if (!active) return
        if (method == "preview/list" && req!!.revision != previewListRevision) {
            if (retryAfterList) refreshPreviewTargets(silent = false)
            return
        }
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            if (!req!!.silent) {
                previewTargetsError = explainPreviewError(errMsg)
            }
            if (retryAfterList) refreshPreviewTargets(silent = false)
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            if (!req!!.silent) {
                previewTargetsError = explainPreviewError("")
            }
            if (retryAfterList) refreshPreviewTargets(silent = false)
            return
        }
        when (method) {
            "preview/list" -> {
                previewTargets = readPreviewTargets(result)
                if (!req!!.silent) previewTargetsError = ""
                if (retryAfterList) refreshPreviewTargets(silent = false)
            }
            "preview/register" -> {
                val created = readPreviewTarget(result.optJSONObject("target"))
                if (created == null) {
                    previewTargetsError = explainPreviewError("")
                    return
                }
                previewTargets = listOf(created) + previewTargets.filterNot { it.id == created.id || it.port == created.port }
                previewTargetsError = ""
                if (req!!.autoOpen) {
                    openPreviewTarget(created, initialPath = req.initialPath, switchToPane = req.switchToPane)
                }
            }
            "preview/unregister" -> {
                val removedId = req!!.targetId
                previewTargets = previewTargets.filterNot { it.id == removedId }
                previewTargetsError = ""
            }
        }
    }

    fun setAntigravityOption(id: String, value: String) = requestAntigravityOptions(id, value)

    private fun rememberOrchStepThreadId(id: String) {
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

    private fun recordRunStepThreadIds(runs: List<OrchestratorRun>) {
        val stepIds = runs.flatMap { it.stepThreadIds }.toSet()
        if (stepIds.isEmpty()) return
        stepIds.forEach(::rememberOrchStepThreadId)
        sessions.pruneThreadIds(stepIds)
    }

    private fun isOrchStepThread(threadId: String, explicitFlag: Boolean = false): Boolean =
        isOrchestratorStepThread(threadId, knownOrchStepThreadIds, orchestratorRuns, explicitFlag)

    fun allKnownOrchStepThreadIds(): Set<String> =
        knownOrchStepThreadIds + orchestratorRuns.flatMap { it.stepThreadIds }

    fun orchestratorRunNavTargetForStepThread(threadId: String): Pair<String, String>? {
        val run = orchestratorRunForStepThread(orchestratorRuns, threadId) ?: return null
        return orchestratorRunNavThreadId(run.id) to run.title.ifBlank { run.goal }
    }

    private fun resetHostAccountsAndOrchestratorState(preserveActiveRun: Boolean = false) {
        connectionGeneration++
        accountsRevision++
        orchestratorRevision++
        orchestratorRunRevision++
        accountOrchestratorRequests.clear()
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
            previewOrchestratorRunId = ""
            checkpointOrchestratorRunId = ""
            pendingOrchestratorPaneOpen = false
            knownOrchStepThreadIds.clear()
        } else {
            val retainedSteps = orchestratorRuns.flatMap { it.stepThreadIds }.toSet()
            knownOrchStepThreadIds.clear()
            retainedSteps.forEach(::rememberOrchStepThreadId)
        }
        orchestratorRunLoading = false
        orchestratorRunActionBusy = false
        orchestratorRunError = ""
    }

    private fun resetHostReloadState() {
        hostReloadJob?.cancel()
        hostReloadJob = null
        hostReloadPollJob?.cancel()
        hostReloadPollJob = null
        hostReloadGeneration++
        hostReloadState = HostReloadUiState()
    }

    private fun resetHostStorageState() {
        hostStorageGeneration++
        storageStatusRevision++
        storageCleanupRevision++
        storageRequests.clear()
        hostStorageState = HostStorageUiState()
    }

    private fun onHostDrainingObserved() {
        if (!connected) return
        val cur = hostReloadState
        if (cur.status?.draining != true && cur.status?.committing != true) {
            hostReloadState = cur.copy(
                status = (cur.status ?: HostReloadStatus()).copy(draining = true),
            )
            if (!cur.acting) {
                refreshHostReloadStatus(silent = true, forceCancelInFlight = true)
            }
            ensureHostReloadPolling()
        }
    }

    fun refreshHostReloadStatus(silent: Boolean = false, forceCancelInFlight: Boolean = false) {
        val activeTransport = transport
        val activeConfig = config ?: savedConnection
        if (!connected || activeTransport == null || activeConfig == null) return
        if (hostReloadState.acting) return
        if (silent && hostReloadState.loading && !forceCancelInFlight) return
        val gen = hostReloadGeneration
        hostReloadJob?.cancel()
        if (!silent) {
            hostReloadState = hostReloadState.copy(loading = true, error = "")
        } else if (forceCancelInFlight && hostReloadState.loading) {
            hostReloadState = hostReloadState.copy(loading = false)
        }
        hostReloadJob = viewModelScope.launch {
            try {
                val res = withContext(Dispatchers.IO) {
                    activeTransport.execHostReload(activeConfig, HostReloadAction.STATUS, timeoutMs = 10_000L)
                }
                if (gen != hostReloadGeneration || !connected || transport !== activeTransport) return@launch
                if (res.exitCode == 0) {
                    val parsed = runCatching { parseHostReloadStatus(res.stdout) }.getOrNull()
                    if (parsed != null) {
                        val merged = mergeHostReloadStatus(hostReloadState.status, parsed)
                        val nextError = if (merged.lastError.isNotBlank() && !merged.draining && !merged.committing) {
                            merged.lastError
                        } else ""
                        val nextNotice = if (!merged.draining && !merged.committing || merged.lastError.isNotBlank()) {
                            ""
                        } else {
                            hostReloadState.notice
                        }
                        hostReloadState = hostReloadState.copy(
                            status = merged,
                            loading = false,
                            unsupported = false,
                            error = nextError,
                            notice = nextNotice,
                        )
                        if (merged.draining || merged.committing) {
                            ensureHostReloadPolling()
                        } else {
                            hostReloadPollJob?.cancel()
                            hostReloadPollJob = null
                        }
                    } else if (!silent) {
                        hostReloadState = hostReloadState.copy(
                            loading = false,
                            error = "Supervisor returned an invalid reload status.",
                        )
                    } else {
                        hostReloadState = hostReloadState.copy(loading = false)
                    }
                } else {
                    val failure = classifyHostReloadFailure(res.exitCode, res.stderr, res.stdout)
                    hostReloadState = hostReloadState.copy(
                        loading = false,
                        unsupported = hostReloadState.unsupported || failure.unsupported,
                        error = if (silent) hostReloadState.error else failure.message,
                    )
                    if (failure.unsupported) {
                        hostReloadPollJob?.cancel()
                        hostReloadPollJob = null
                    }
                }
            } catch (cancelled: kotlinx.coroutines.CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                if (gen != hostReloadGeneration || !connected || transport !== activeTransport) return@launch
                hostReloadState = hostReloadState.copy(
                    loading = false,
                    error = if (silent) hostReloadState.error else (failure.message?.take(180).orEmpty().ifBlank { "Could not query host reload status." }),
                )
            }
        }
    }

    fun startHostReload() {
        runHostReloadMutation(HostReloadAction.START)
    }

    fun cancelHostReload() {
        runHostReloadMutation(HostReloadAction.CANCEL)
    }

    private fun runHostReloadMutation(action: HostReloadAction) {
        val activeTransport = transport
        val activeConfig = config ?: savedConnection
        if (!connected || activeTransport == null || activeConfig == null || hostReloadState.acting) return
        if (action == HostReloadAction.START && hostReloadState.unsupported) return
        val gen = hostReloadGeneration
        hostReloadJob?.cancel()
        hostReloadState = hostReloadState.copy(loading = false, acting = true, error = "", notice = "")
        hostReloadJob = viewModelScope.launch {
            try {
                val res = withContext(Dispatchers.IO) {
                    activeTransport.execHostReload(activeConfig, action, timeoutMs = 12_000L)
                }
                if (gen != hostReloadGeneration || !connected || transport !== activeTransport) return@launch
                if (res.exitCode == 0) {
                    val parsed = runCatching { parseHostReloadStatus(res.stdout) }.getOrNull()
                    if (action == HostReloadAction.START) {
                        val next = parsed ?: (hostReloadState.status ?: HostReloadStatus()).copy(draining = true)
                        hostReloadState = hostReloadState.copy(
                            status = next,
                            acting = false,
                            unsupported = false,
                            error = "",
                            notice = if (next.activeCount == 0 && !next.committing) {
                                "Host ready to reload. Finishing flush…"
                            } else {
                                "Drain armed. Waiting for active work to finish…"
                            },
                        )
                        ensureHostReloadPolling()
                    } else {
                        hostReloadPollJob?.cancel()
                        hostReloadPollJob = null
                        if (isHostDrainingError(error)) error = ""
                        val next = mergeHostReloadStatus(
                            hostReloadState.status,
                            parsed ?: hostReloadState.status ?: HostReloadStatus(),
                        ).copy(
                            draining = false,
                            committing = false,
                        )
                        hostReloadState = hostReloadState.copy(
                            status = next,
                            acting = false,
                            error = "",
                            notice = "Host reload cancelled.",
                        )
                    }
                } else {
                    val failure = classifyHostReloadFailure(res.exitCode, res.stderr, res.stdout)
                    val committingHint = failure.message.contains("already committing", ignoreCase = true)
                    val nextStatus = if (committingHint) {
                        (hostReloadState.status ?: HostReloadStatus()).copy(committing = true, draining = false)
                    } else {
                        hostReloadState.status
                    }
                    hostReloadState = hostReloadState.copy(
                        status = nextStatus,
                        acting = false,
                        unsupported = hostReloadState.unsupported || failure.unsupported,
                        error = failure.message,
                    )
                    if (committingHint) ensureHostReloadPolling()
                }
            } catch (cancelled: kotlinx.coroutines.CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                if (gen != hostReloadGeneration || !connected || transport !== activeTransport) return@launch
                hostReloadState = hostReloadState.copy(
                    acting = false,
                    error = failure.message?.take(180).orEmpty().ifBlank { "Host reload command failed." },
                )
            }
        }
    }

    private fun ensureHostReloadPolling() {
        if (hostReloadPollJob?.isActive == true) return
        val gen = hostReloadGeneration
        hostReloadPollJob = viewModelScope.launch {
            repeat(90) {
                kotlinx.coroutines.delay(2_000L)
                val activeTransport = transport
                val activeConfig = config ?: savedConnection
                val cur = hostReloadState
                if (
                    gen != hostReloadGeneration ||
                    !connected ||
                    activeTransport == null ||
                    activeConfig == null ||
                    cur.unsupported ||
                    (cur.status?.draining != true && cur.status?.committing != true)
                ) {
                    return@launch
                }
                if (cur.acting || cur.loading) return@repeat
                val res = runCatching {
                    withContext(Dispatchers.IO) {
                        activeTransport.execHostReload(activeConfig, HostReloadAction.STATUS, timeoutMs = 8_000L)
                    }
                }.getOrNull() ?: return@repeat
                if (gen != hostReloadGeneration || !connected || transport !== activeTransport) return@launch
                if (res.exitCode == 0) {
                    val parsed = runCatching { parseHostReloadStatus(res.stdout) }.getOrNull() ?: return@repeat
                    val merged = mergeHostReloadStatus(hostReloadState.status, parsed)
                    val clearNotice = !merged.draining && !merged.committing || merged.lastError.isNotBlank()
                    hostReloadState = hostReloadState.copy(
                        status = merged,
                        error = merged.lastError.takeIf { it.isNotBlank() && !merged.draining && !merged.committing }
                            ?: hostReloadState.error.takeUnless { merged.draining || merged.committing }.orEmpty(),
                        notice = if (clearNotice) "" else hostReloadState.notice,
                    )
                    if (!merged.draining && !merged.committing) return@launch
                    } else {
                        val failure = classifyHostReloadFailure(res.exitCode, res.stderr, res.stdout)
                        if (failure.unsupported) {
                            hostReloadState = hostReloadState.copy(unsupported = true, error = failure.message)
                            return@launch
                        }
                    }
                }
            }
        }

    fun refreshHostStorage() {
        if (!connected || hostStorageState.cleaning) return
        val rev = ++storageStatusRevision
        val gen = hostStorageGeneration
        hostStorageState = hostStorageState.copy(loading = true, error = "")
        request("storage/status", JSONObject(), "host-storage")?.let { id ->
            storageRequests[id] = StorageRequest("storage/status", gen, rev, dryRun = false)
        } ?: run {
            hostStorageState = hostStorageState.copy(loading = false)
        }
    }

    internal fun previewHostStorageCleanup(options: HostStorageCleanupOptions) {
        if (!connected || !options.hasAnyAction() || hostStorageState.unsupported) return
        val rev = ++storageCleanupRevision
        val gen = hostStorageGeneration
        hostStorageState = hostStorageState.copy(previewing = true, previewError = "")
        request("storage/cleanup", buildHostStorageCleanupParams(options, dryRun = true), "host-storage")?.let { id ->
            storageRequests[id] = StorageRequest("storage/cleanup", gen, rev, dryRun = true)
        } ?: run {
            hostStorageState = hostStorageState.copy(previewing = false)
        }
    }

    internal fun runHostStorageCleanup(options: HostStorageCleanupOptions) {
        if (!connected || hostStorageState.cleaning || hostStorageState.unsupported || !options.hasAnyAction()) return
        val rev = ++storageCleanupRevision
        val gen = hostStorageGeneration
        hostStorageState = hostStorageState.copy(cleaning = true, error = "", previewError = "")
        request("storage/cleanup", buildHostStorageCleanupParams(options, dryRun = false), "host-storage")?.let { id ->
            storageRequests[id] = StorageRequest("storage/cleanup", gen, rev, dryRun = false)
        } ?: run {
            hostStorageState = hostStorageState.copy(cleaning = false)
        }
    }

    fun clearHostStoragePreview() {
        storageCleanupRevision++
        hostStorageState = hostStorageState.copy(preview = null, previewing = false, previewError = "")
    }

    private fun applyHostStorageResponse(method: String, req: StorageRequest?, frame: JSONObject) {
        val stillLoading = storageRequests.values.any {
            it.method == "storage/status" && it.generation == hostStorageGeneration && it.revision == storageStatusRevision
        }
        val stillPreviewing = storageRequests.values.any {
            it.method == "storage/cleanup" && it.dryRun && it.generation == hostStorageGeneration && it.revision == storageCleanupRevision
        }
        val stillCleaning = storageRequests.values.any {
            it.method == "storage/cleanup" && !it.dryRun && it.generation == hostStorageGeneration
        }
        if (req == null || !connected || req.generation != hostStorageGeneration) {
            hostStorageState = hostStorageState.copy(
                loading = stillLoading,
                previewing = stillPreviewing,
                cleaning = stillCleaning,
            )
            return
        }
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            if (isHostStorageUnsupportedError(errMsg)) {
                hostStorageState = hostStorageState.copy(
                    loading = stillLoading,
                    previewing = stillPreviewing,
                    cleaning = stillCleaning,
                    unsupported = true,
                    error = "",
                    previewError = "",
                )
                return
            }
            val msg = explainHostStorageError(errMsg, cleanup = method == "storage/cleanup")
            hostStorageState = when {
                method == "storage/status" && req.revision == storageStatusRevision ->
                    hostStorageState.copy(loading = stillLoading, error = msg)
                method == "storage/cleanup" && req.dryRun && req.revision == storageCleanupRevision ->
                    hostStorageState.copy(previewing = stillPreviewing, previewError = msg)
                method == "storage/cleanup" && !req.dryRun ->
                    hostStorageState.copy(cleaning = stillCleaning, error = msg)
                else ->
                    hostStorageState.copy(loading = stillLoading, previewing = stillPreviewing, cleaning = stillCleaning)
            }
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            val fallback = explainHostStorageError("", cleanup = method == "storage/cleanup")
            hostStorageState = when {
                method == "storage/status" && req.revision == storageStatusRevision ->
                    hostStorageState.copy(loading = stillLoading, error = fallback)
                method == "storage/cleanup" && req.dryRun && req.revision == storageCleanupRevision ->
                    hostStorageState.copy(previewing = stillPreviewing, previewError = fallback)
                method == "storage/cleanup" && !req.dryRun ->
                    hostStorageState.copy(cleaning = stillCleaning, error = fallback)
                else ->
                    hostStorageState.copy(loading = stillLoading, previewing = stillPreviewing, cleaning = stillCleaning)
            }
            return
        }
        when {
            method == "storage/status" && req.revision == storageStatusRevision -> {
                val parsed = parseHostStorageStatus(result)
                hostStorageState = hostStorageState.copy(
                    status = parsed,
                    loading = stillLoading,
                    unsupported = false,
                    error = "",
                )
            }
            method == "storage/cleanup" && req.dryRun && req.revision == storageCleanupRevision -> {
                val parsed = parseHostStorageCleanupResult(result)
                hostStorageState = hostStorageState.copy(
                    preview = parsed,
                    previewing = stillPreviewing,
                    unsupported = false,
                    previewError = "",
                )
            }
            method == "storage/cleanup" && !req.dryRun -> {
                val parsed = parseHostStorageCleanupResult(result)
                hostStorageState = hostStorageState.copy(
                    status = parsed.after ?: hostStorageState.status,
                    cleaning = stillCleaning,
                    unsupported = false,
                    preview = null,
                    lastResult = parsed,
                    error = "",
                    previewError = "",
                )
                if (parsed.after == null) {
                    refreshHostStorage()
                }
            }
            else -> {
                hostStorageState = hostStorageState.copy(
                    loading = stillLoading,
                    previewing = stillPreviewing,
                    cleaning = stillCleaning,
                )
            }
        }
    }

    private fun refreshAgentsCatalogue() {
        if (!connected || !backendCapabilities.agentDiscovery) return
        val fallback = defaultChatAgent(backendCapabilities)
        val key = "new-agents"
        catalogueRequests.select(key, RuntimeScope(fallback, ""))
        agentsLoading = true
        request("agents/list", agentsListParams(""), key)?.let { catalogueRequests.begin(it, key) }
            ?: run { agentsLoading = false }
    }

    fun refreshAgentAccounts(refresh: Boolean = false) {
        if (!connected || !backendCapabilities.agentAccounts) return
        val rev = ++accountsRevision
        agentAccountsLoading = true
        agentAccountsError = ""
        val params = JSONObject().put("refresh", refresh)
        if (selectedWorkspace.isNotBlank()) params.put("workspace", selectedWorkspace)
        request("accounts/list", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("accounts/list", connectionGeneration, rev)
        } ?: run { agentAccountsLoading = false }
    }

    fun createAgentAccount(agent: String, label: String) {
        val cleanAgent = agent.trim()
        val cleanLabel = label.trim()
        if (!connected || !backendCapabilities.agentAccounts || !validRuntimeId(cleanAgent) ||
            cleanLabel.isEmpty() || accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent).put("label", cleanLabel)
        request("accounts/create", params, cleanAgent)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("accounts/create", connectionGeneration, rev, agent = cleanAgent)
        } ?: run { accountMutatingAgent = "" }
    }

    fun switchAgentAccount(agent: String, accountId: String, integration: String = "") {
        val cleanAgent = agent.trim()
        val cleanAccount = accountId.trim()
        if (!connected || !backendCapabilities.agentAccounts || !validRuntimeId(cleanAgent) ||
            accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent).put("account_id", cleanAccount)
        if (integration.isNotBlank()) params.put("integration", integration.trim())
        request("accounts/switch", params, cleanAgent)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("accounts/switch", connectionGeneration, rev, agent = cleanAgent, accountId = cleanAccount)
        } ?: run { accountMutatingAgent = "" }
    }

    fun deleteAgentAccount(agent: String, accountId: String) {
        val cleanAgent = agent.trim()
        val cleanAccount = accountId.trim()
        if (!connected || !backendCapabilities.agentAccounts || !validRuntimeId(cleanAgent) ||
            cleanAccount.isEmpty() || accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent).put("account_id", cleanAccount)
        request("accounts/delete", params, cleanAgent)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("accounts/delete", connectionGeneration, rev, agent = cleanAgent, accountId = cleanAccount)
        } ?: run { accountMutatingAgent = "" }
    }

    fun startAgentAccountLogin(agent: String, accountId: String = "") {
        val cleanAgent = agent.trim()
        if (!connected || !backendCapabilities.agentAccounts || !validRuntimeId(cleanAgent) ||
            accountMutatingAgent.isNotBlank()) return
        val rev = ++accountsRevision
        accountMutatingAgent = cleanAgent
        agentAccountsError = ""
        val params = JSONObject().put("agent", cleanAgent)
        if (accountId.isNotBlank()) params.put("account_id", accountId.trim())
        request("accounts/login/start", params, cleanAgent)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("accounts/login/start", connectionGeneration, rev, agent = cleanAgent, accountId = accountId.trim())
        } ?: run { accountMutatingAgent = "" }
    }

    fun cancelAgentAccountLogin() {
        val current = accountLoginPrompt
        accountLoginPrompt = null
        val loginId = current?.loginId.orEmpty().trim()
        if (!connected || !backendCapabilities.agentAccounts || loginId.isEmpty() || current?.status != "pending") return
        val rev = accountsRevision
        request("accounts/login/cancel", JSONObject().put("login_id", loginId))?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("accounts/login/cancel", connectionGeneration, rev)
        }
    }

    fun dismissAgentAccountLogin() {
        accountLoginPrompt = null
    }

    fun refreshOrchestratorConfig() {
        if (!connected || !backendCapabilities.orchestratorConfig) return
        val rev = ++orchestratorRevision
        orchestratorLoading = true
        orchestratorError = ""
        val params = JSONObject()
        if (selectedWorkspace.isNotBlank()) params.put("workspace", selectedWorkspace)
        request("orchestrator/config/get", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/config/get", connectionGeneration, rev)
        } ?: run { orchestratorLoading = false }
    }

    fun loadOrchestratorRoleModels(agent: String, workspace: String = selectedWorkspace) {
        if (!connected) return
        val fallback = defaultChatAgent(backendCapabilities)
        val runtime = if (backendCapabilities.agentDiscovery) agent.takeIf(::validRuntimeId) ?: fallback else fallback
        loadCatalogue("orch-role-models", runtime, workspace)
    }

    internal fun saveOrchestratorConfig(
        roles: Map<String, OrchestratorRoleDraft>,
        worktreeIsolation: Boolean,
        requirePlanApproval: Boolean,
        requireDeployApproval: Boolean,
        reuseRoleThreads: Boolean = true,
        softTokenBudget: Long = 0L,
    ) {
        if (!connected || !backendCapabilities.orchestratorConfig || orchestratorSaving) return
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
            workspace = selectedWorkspace,
        )
        request("orchestrator/config/set", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/config/set", connectionGeneration, rev)
        } ?: run { orchestratorSaving = false }
    }

    fun setViewingOrchestratorPane(visible: Boolean) {
        orchestratorPaneVisible = visible
    }

    fun consumeOrchestratorPaneOpen() {
        pendingOrchestratorPaneOpen = false
    }

    fun clearOrchestratorRunError() {
        orchestratorRunError = ""
    }

    fun refreshOrchestratorRuns(workspace: String = "") {
        if (!connected || !backendCapabilities.orchestratorRuns) return
        val rev = ++orchestratorRunRevision
        orchestratorRunLoading = true
        orchestratorRunError = ""
        val params = JSONObject()
        if (workspace.isNotBlank()) params.put("workspace", workspace.trim())
        request("orchestrator/run/list", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/run/list", connectionGeneration, rev)
        } ?: run { orchestratorRunLoading = false }
    }

    fun refreshOrchestratorRun(runId: String) {
        val cleanId = runId.trim()
        if (!connected || !backendCapabilities.orchestratorRuns || cleanId.isBlank()) return
        val rev = ++orchestratorRunRevision
        orchestratorRunLoading = true
        request("orchestrator/run/get", JSONObject().put("run_id", cleanId))?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/run/get", connectionGeneration, rev)
        } ?: run { orchestratorRunLoading = false }
    }

    fun openOrchestratorRun(runId: String) {
        val cleanId = runId.trim()
        if (cleanId.isBlank()) return
        activeOrchestratorRunId = cleanId
        orchestratorRunError = ""
        bindOrchestratorScope(cleanId)
        pendingOrchestratorPaneOpen = true
        openOrchestratorPaneNonce++
        if (connected && backendCapabilities.orchestratorRuns) {
            refreshOrchestratorRun(cleanId)
        }
    }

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
    ) {
        if (!connected || !backendCapabilities.orchestratorRuns || orchestratorRunActionBusy) return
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
        request("orchestrator/run/start", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest(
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

    fun approveOrchestratorGate(runId: String, action: String, feedback: String = "") {
        val cleanId = runId.trim()
        if (!connected || !backendCapabilities.orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        val params = encodeOrchestratorApproveParams(cleanId, action, feedback)
        request("orchestrator/run/approve", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/run/approve", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun cancelOrchestratorRun(runId: String) {
        val cleanId = runId.trim()
        if (!connected || !backendCapabilities.orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        request("orchestrator/run/cancel", JSONObject().put("run_id", cleanId))?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/run/cancel", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun retryOrchestratorRun(runId: String) {
        val cleanId = runId.trim()
        if (!connected || !backendCapabilities.orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        request("orchestrator/run/retry", JSONObject().put("run_id", cleanId))?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/run/retry", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    fun sendOrchestratorFollowUp(
        runId: String,
        message: String,
        replan: Boolean = false,
        onSuccess: () -> Unit = {},
    ) {
        val cleanId = runId.trim()
        val cleanMessage = message.trim()
        if (!connected || !backendCapabilities.orchestratorRuns || cleanId.isBlank() || cleanMessage.isEmpty() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        val params = encodeOrchestratorFollowUpParams(cleanId, cleanMessage, replan)
        request("orchestrator/run/followup", params)?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest(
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

    fun cleanupOrchestratorWorktree(runId: String) {
        val cleanId = runId.trim()
        if (!connected || !backendCapabilities.orchestratorRuns || cleanId.isBlank() || orchestratorRunActionBusy) return
        val rev = ++orchestratorRunRevision
        orchestratorRunActionBusy = true
        orchestratorRunError = ""
        request("orchestrator/run/cleanup", JSONObject().put("run_id", cleanId))?.let {
            accountOrchestratorRequests[it] = AccountOrchestratorRequest("orchestrator/run/cleanup", connectionGeneration, rev)
        } ?: run { orchestratorRunActionBusy = false }
    }

    private fun upsertOrchestratorRun(run: OrchestratorRun) {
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

    private fun applyAccountOrchestratorResponse(method: String, req: AccountOrchestratorRequest?, frame: JSONObject) {
        val active = req != null && connected && req.connectionGeneration == connectionGeneration
        agentAccountsLoading = accountOrchestratorRequests.values.any {
            it.connectionGeneration == connectionGeneration && it.method == "accounts/list" && it.revision == accountsRevision
        }
        accountMutatingAgent = accountOrchestratorRequests.values.firstOrNull {
            it.connectionGeneration == connectionGeneration &&
                it.method in setOf("accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start")
        }?.agent.orEmpty()
        orchestratorLoading = accountOrchestratorRequests.values.any {
            it.connectionGeneration == connectionGeneration && it.method == "orchestrator/config/get" && it.revision == orchestratorRevision
        }
        orchestratorSaving = accountOrchestratorRequests.values.any {
            it.connectionGeneration == connectionGeneration && it.method == "orchestrator/config/set"
        }
        orchestratorRunLoading = accountOrchestratorRequests.values.any {
            it.connectionGeneration == connectionGeneration &&
                it.method in setOf("orchestrator/run/list", "orchestrator/run/get") &&
                it.revision == orchestratorRunRevision
        }
        orchestratorRunActionBusy = accountOrchestratorRequests.values.any {
            it.connectionGeneration == connectionGeneration &&
                it.method in setOf(
                    "orchestrator/run/start",
                    "orchestrator/run/approve",
                    "orchestrator/run/cancel",
                    "orchestrator/run/retry",
                    "orchestrator/run/followup",
                    "orchestrator/run/cleanup",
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
                previewAnnotationSending = false
                previewAnnotationError = msg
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
                previewAnnotationSending = false
                previewAnnotationError = msg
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
                    if (selected.isNotBlank() && sessionAgent == switchedAgent) {
                        leaveSession()
                        lastThread = ""
                    }
                    refreshThreads(clearExisting = true)
                }
                resetCatalogueCache(clearVisible = false)
                refreshAgentsCatalogue()
                refreshAgentAccounts(refresh = false)
                refreshOrchestratorConfig()
            }
            "accounts/delete" -> {
                readAgentAccountSummary(result.optJSONObject("summary"))?.let(::upsertAccountSummary)
                agentAccountsError = ""
                refreshAgentAccounts(refresh = false)
                refreshOrchestratorConfig()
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
                readOrchestratorRun(result.optJSONObject("run"))?.let(::upsertOrchestratorRun)
                orchestratorRunError = ""
            }
            "orchestrator/run/start", "orchestrator/run/followup" -> {
                val updated = readOrchestratorRun(result.optJSONObject("run"))
                if (updated != null) {
                    upsertOrchestratorRun(updated)
                    activeOrchestratorRunId = updated.id
                    if (method == "orchestrator/run/start") {
                        pendingOrchestratorPaneOpen = true
                        openOrchestratorPaneNonce++
                    }
                    orchestratorRunError = ""
                    if (req!!.fromPreviewAnnotation) {
                        previewAnnotationSending = false
                        previewAnnotationError = ""
                        previewAnnotationSentNonce++
                    }
                    req.onSuccess?.invoke()
                } else {
                    val invalidMsg = "Host returned an invalid run response. Refresh and try again."
                    if (req!!.fromPreviewAnnotation) {
                        previewAnnotationSending = false
                        previewAnnotationError = invalidMsg
                    } else {
                        orchestratorRunError = invalidMsg
                    }
                }
            }
        }
    }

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
    ) {
        val id = decisionId.trim()
        if (!connected || id.isBlank() || id in answeringDecisionIds ||
            pending.values.any { it.first == "decision/respond" && it.second == id }
        ) {
            callback(false, "Unavailable")
            return
        }
        val reqId = request("decision/respond", JSONObject().put("decision_id", id).put("result", result), id)
        if (reqId == null) {
            callback(false, "Unsupported")
            return
        }
        answeringDecisionIds += id
        notificationCallbacks.register(reqId, callback)
    }

    internal fun dispatchNotificationPlan(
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
        if (!connected || cleanThread.isBlank() || cleanItem.isBlank() ||
            action !in setOf("implement", "fresh", "stay") ||
            planKeyStr in handledPlans
        ) {
            callback(false, "Unavailable")
            return
        }
        val targetAgent = agent.ifBlank {
            threadAgents[cleanThread] ?: if (cleanThread == selected) sessionAgent else threadAgent(JSONObject().put("id", cleanThread))
        }
        val caps = runtimeCapabilities(backendCapabilities, chatAgents, targetAgent)
        if (!caps.planMode && !caps.sessionModes) {
            callback(false, "Plan unsupported")
            return
        }
        val resolvedWs = workspace.ifBlank { threadWorkspaces[cleanThread].orEmpty() }
            .ifBlank { if (cleanThread == selected) selectedWorkspace else "" }
        val params = JSONObject()
            .put("thread_id", cleanThread)
            .put("turn_id", turnId)
            .put("item_id", cleanItem)
            .put("action", action)
        if (cleanThread == selected && caps.turnModelOverride && sessionModel.isNotBlank()) {
            params.put("model", sessionModel)
        }
        if (cleanThread == selected && caps.turnModelOverride && sessionEffort.isNotBlank()) {
            params.put("effort", sessionEffort)
        }
        val reqId = request("plans/respond", withWorkspace(params, resolvedWs), planKeyStr, caps)
        if (reqId == null) {
            callback(false, "Unsupported")
            return
        }
        if (cleanThread == selected) planSending = true
        notificationCallbacks.register(reqId, callback)
    }

    internal fun dispatchNotificationReply(
        threadId: String,
        text: String,
        workspace: String,
        agent: String,
        queuedCardJson: String?,
        queuedQuestionId: String,
        callback: (Boolean, String) -> Unit,
    ) {
        val cleanThread = threadId.trim()
        if (!connected || cleanThread.isBlank()) {
            callback(false, "Unavailable")
            return
        }
        val targetAgent = agent.ifBlank {
            threadAgents[cleanThread] ?: if (cleanThread == selected) sessionAgent else threadAgent(JSONObject().put("id", cleanThread))
        }
        val caps = runtimeCapabilities(backendCapabilities, chatAgents, targetAgent)
        val exec = sessions.executionFor(cleanThread)
        val isTargetBusy = (cleanThread == selected && busy) || exec != null || cleanThread in runningThreads
        val isTargetStopping = cleanThread == selected && stopping
        val targetTurnId = if (cleanThread == selected) activeTurnId else exec?.turnId.orEmpty()
        val planResult = planNotificationReplyDispatch(
            threadId = cleanThread,
            text = text,
            queuedCardJson = queuedCardJson,
            queuedQuestionId = queuedQuestionId,
            caps = caps,
            isTargetBusy = isTargetBusy,
            isTargetStopping = isTargetStopping,
            targetActiveTurnId = targetTurnId,
            isForegroundOwned = cleanThread == selected && ownedThread == cleanThread,
            modelChoice = modelChoices[cleanThread],
        )
        val plan = when (planResult) {
            is NotificationReplyPlanResult.Rejected -> {
                callback(false, planResult.reason)
                return
            }
            is NotificationReplyPlanResult.Ready -> planResult.plan
        }
        val resolvedWs = workspace.ifBlank { threadWorkspaces[cleanThread].orEmpty() }
            .ifBlank { if (cleanThread == selected) selectedWorkspace else "" }
        val reqId = request(plan.method, withWorkspace(plan.params, resolvedWs), cleanThread, caps)
        if (reqId == null) {
            callback(false, "Send failed")
            return
        }
        if (plan.queuedDecisionId.isNotBlank()) {
            queuedAnswerRequests[reqId] = plan.queuedDecisionId
            answeringDecisionIds += plan.queuedDecisionId
        } else if (plan.shouldMarkForegroundSent) {
            sessions.sent(ChatEntry(role = "You", text = plan.outboundText))
        }
        notificationCallbacks.register(reqId, callback)
    }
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
                            applyCheckpointResponse(method, checkpointRequests.remove(id), JSONObject())
                        } else if (method in setOf("storage/status", "storage/cleanup")) {
                            pending.remove(id)
                            applyHostStorageResponse(method, storageRequests.remove(id), JSONObject().put("error", JSONObject().put("message", "Request could not be sent.")))
                        } else if (method in setOf("preview/list", "preview/register", "preview/unregister")) {
                            pending.remove(id)
                            applyPreviewResponse(method, previewRequests.remove(id), JSONObject())
                        } else if (method in setOf("accounts/list", "accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start", "accounts/login/cancel", "orchestrator/config/get", "orchestrator/config/set", "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup")) {
                            pending.remove(id)
                            applyAccountOrchestratorResponse(
                                method,
                                accountOrchestratorRequests.remove(id),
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
                            if (!notificationCallbacks.fail(id, "Delivery uncertain")) {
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
        val notifCb = notificationCallbacks.take(id)
        val operation = pending.remove(id) ?: run {
            notifCb?.invoke(false, "Stale")
            return
        }
        if (response.hasError && isHostDrainingError(response.errorMessage)) {
            onHostDrainingObserved()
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
            applyCheckpointResponse(operation.first, checkpointRequests.remove(id), frame)
            return
        }
        if (operation.first in setOf("storage/status", "storage/cleanup")) {
            applyHostStorageResponse(operation.first, storageRequests.remove(id), frame)
            return
        }
        if (operation.first in setOf("preview/list", "preview/register", "preview/unregister")) {
            applyPreviewResponse(operation.first, previewRequests.remove(id), frame)
            return
        }
        if (operation.first in setOf("accounts/list", "accounts/create", "accounts/switch", "accounts/delete", "accounts/login/start", "accounts/login/cancel", "orchestrator/config/get", "orchestrator/config/set", "orchestrator/run/start", "orchestrator/run/list", "orchestrator/run/get", "orchestrator/run/approve", "orchestrator/run/cancel", "orchestrator/run/retry", "orchestrator/run/followup", "orchestrator/run/cleanup")) {
            applyAccountOrchestratorResponse(operation.first, accountOrchestratorRequests.remove(id), frame)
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
            if (operation.first == "threads/list") threadListLoading = false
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
                projects = projects.filterNot { it.id == targetId }
                projectMembership = projectMembership.filterValues { it != targetId }
                if (deletedThreads.isNotEmpty()) {
                    // Leave the active session BEFORE sessions.remove(tid) clears `selected`,
                    // otherwise ownedThread/sessionStatus/goal/checkpoints/references leak.
                    if (selected in deletedThreads) leaveSession()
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
                val prunedExpanded = expandedProjects.filterNot { it == targetId }
                if (prunedExpanded != expandedProjects) {
                    expandedProjects = prunedExpanded
                    schedulePersist(urgent = false)
                }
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
                    if (!sharedThreadPages.accept(id, page.ids, page.nextCursor)) return
                    threads = sharedThreadPages.ids
                    threadListLoading = sharedThreadPages.loading
                    nextCursor = "shared".takeIf { sharedThreadPages.hasMore }
                    if (!threadListLoading && !sharedThreadPages.hadFailure) lastThreadsRefreshedAtMs = System.currentTimeMillis()
                } else {
                    threads = if (operation.second == "more") (threads + page.ids).distinct() else page.ids
                    nextCursor = page.nextCursor.ifEmpty { null }
                    threadListLoading = false
                    lastThreadsRefreshedAtMs = System.currentTimeMillis()
                    nextCursor?.let { next ->
                        if (!threadCursors.add(next)) { nextCursor = null; error = "Session listing stopped because the host repeated a page cursor. Refresh to retry." }
                    }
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
                        sharedThreadPages.prepend(openedAgent, selected)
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
                            sharedThreadPages.prepend(targetAgent, target)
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
                getApplication<ModexApplication>().notifier.onLocalDecisionResolved(notificationHostKey(), operation.second, resolvedThread)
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
        val eventThread = extractEventThreadId(params).ifBlank {
            params.optJSONObject("thread")?.optString("id").orEmpty()
        }.trim()
        val explicitOrchStep = params.optBoolean("is_orch_step", false)
        if (explicitOrchStep && eventThread.isNotBlank()) {
            rememberOrchStepThreadId(eventThread)
            sessions.pruneThreadIds(setOf(eventThread))
        }
        val isOrchStep = eventThread.isNotBlank() && isOrchStepThread(eventThread, explicitOrchStep)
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
        if (event == "accounts/updated" && backendCapabilities.agentAccounts) {
            val updated = readAgentAccountSummaries(params)
            if (updated.isNotEmpty()) {
                accountsRevision++
                agentAccounts = updated
                agentAccountsError = ""
            }
            refreshAgentsCatalogue()
        }
        if (event == "accounts/login/updated" && backendCapabilities.agentAccounts) {
            val updated = applyAccountLoginUpdate(accountLoginPrompt, params)
            accountLoginPrompt = updated
            if (updated?.status == "completed") {
                resetCatalogueCache(clearVisible = false)
                refreshAgentsCatalogue()
                refreshAgentAccounts(refresh = false)
                refreshOrchestratorConfig()
            }
        }
        if (event == "orchestrator/config/updated" && backendCapabilities.orchestratorConfig) {
            readOrchestratorConfig(params)?.let {
                orchestratorRevision++
                orchestratorConfig = it
                orchestratorError = ""
            }
        }
        if (event == "orchestrator/run/updated" && backendCapabilities.orchestratorRuns) {
            readOrchestratorRun(params.optJSONObject("run"))?.let { updated ->
                val prevRun = orchestratorRuns.firstOrNull { it.id == updated.id }
                val prevStatus = prevRun?.status
                val prevStepById = prevRun?.steps?.associateBy { it.id }.orEmpty()
                val mutatingStepJustCompleted = updated.steps.any { st ->
                    (st.role == OrchestratorRoleId.IMPLEMENTER.wireKey || st.role == OrchestratorRoleId.DEPLOYER.wireKey) &&
                        st.status == OrchestratorStepStatus.COMPLETED &&
                        prevStepById[st.id]?.status != OrchestratorStepStatus.COMPLETED
                }
                val reachedDeliveryStage = prevStatus != updated.status &&
                    (updated.status == OrchestratorRunStatus.COMPLETED || updated.status == OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL)
                upsertOrchestratorRun(updated)
                if (prevStatus?.isAwaitingApproval == true &&
                    (updated.status == OrchestratorRunStatus.RUNNING || updated.status == OrchestratorRunStatus.CANCELLED)
                ) {
                    getApplication<ModexApplication>().notifier.cancelThreadNotifications(
                        notificationHostKey(),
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
                        hostKey = notificationHostKey(),
                        hostName = notificationHostName(),
                        runId = updated.id,
                        title = updated.title.ifBlank { updated.goal },
                        status = updated.status.wire,
                        agent = stepAgent,
                        viewingRun = orchestratorPaneVisible && activeOrchestratorRunId == updated.id,
                        alertSeq = alertSeq,
                    )
                }
                if (mutatingStepJustCompleted || reachedDeliveryStage) {
                    if (activePreviewTunnel != null && previewOrchestratorRunId == updated.id) {
                        previewCodeUpdated = true
                    }
                    if (backendCapabilities.previewTunnel &&
                        orchestratorPaneVisible &&
                        activeOrchestratorRunId == updated.id &&
                        getApplication<ModexApplication>().appPrefs.autoSuggestPreview
                    ) {
                        if (previewOrchestratorRunId != updated.id) {
                            bindOrchestratorScope(updated.id)
                        }
                        schedulePostTurnPreviewProbe()
                    }
                }
                if (checkpointOrchestratorRunId == updated.id && prevRun != null && prevRun.worktreePath != updated.worktreePath) {
                    refreshCheckpoints()
                }
            }
        }
        val cpEventScopeThread = currentCheckpointScopeThread()
        val cpEventScopeGen = currentCheckpointGeneration()
        if (checkpointsSupportedForScope(cpEventScopeThread) && extractEventThreadId(params) == cpEventScopeThread && cpEventScopeThread.isNotBlank()) {
            when (event) {
                "thread/checkpoint/created" -> {
                    readCheckpointItem(params.optJSONObject("checkpoint"))?.let { created ->
                        val synced = applyCheckpointCreatedToState(
                            items = checkpoints,
                            currentCheckpointId = currentCheckpointId,
                            listRevision = checkpointListRevision,
                            created = created,
                        )
                        checkpoints = synced.items
                        currentCheckpointId = synced.currentCheckpointId
                        checkpointListRevision = synced.listRevision
                        checkpointsLoading = checkpointRequests.values.any {
                            it.method == "checkpoints/list" && it.thread == cpEventScopeThread && it.generation == cpEventScopeGen && it.revision == checkpointListRevision
                        }
                        checkpointsUnsupportedReason = ""
                    }
                }
                "thread/checkpoint/restored" -> {
                    val safety = readCheckpointItem(params.optJSONObject("safety_checkpoint"))
                    val restoredId = params.optString("restored_id").trim()
                    val synced = applyCheckpointRestoredToState(
                        items = checkpoints,
                        currentCheckpointId = currentCheckpointId,
                        listRevision = checkpointListRevision,
                        restoredId = restoredId,
                        safetyCheckpoint = safety,
                    )
                    checkpoints = synced.items
                    currentCheckpointId = synced.currentCheckpointId
                    checkpointListRevision = synced.listRevision
                    checkpointsLoading = checkpointRequests.values.any {
                        it.method == "checkpoints/list" && it.thread == cpEventScopeThread && it.generation == cpEventScopeGen && it.revision == checkpointListRevision
                    }
                }
            }
        }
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
        val turnCompletedThread = extractEventThreadId(params)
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
                    val turnStatus = params.optJSONObject("turn")?.optString("status").orEmpty()
                    if (sessionCapabilities.previewTunnel && (turnStatus.isEmpty() || turnStatus == "completed")) {
                        if (activePreviewTunnel != null) {
                            previewCodeUpdated = true
                        }
                        schedulePostTurnPreviewProbe()
                    }
                }
            }
            decisions = decisions.filterNot {
                turnCompletedThread.isNotBlank() &&
                    it.optString("thread_id") == turnCompletedThread &&
                    it.optString("turn_id") == turnCompletedTurnId
            }
        }
        routeLocalNotifications(
            event = event,
            params = params,
            turnCompletedThread = turnCompletedThread,
            turnCompletedTurnId = turnCompletedTurnId,
            resolvedDecisionId = resolvedDecisionId,
            resolvedDecisionThread = resolvedDecisionThread,
            isOrchStep = isOrchStep,
        )
    }

    private fun routeLocalNotifications(
        event: String,
        params: JSONObject,
        turnCompletedThread: String,
        turnCompletedTurnId: String,
        resolvedDecisionId: String,
        resolvedDecisionThread: String,
        isOrchStep: Boolean = false,
    ) {
        val app = getApplication<ModexApplication>()
        val hostKey = notificationHostKey()
        val hostDisplay = notificationHostName()
        when (event) {
            "decision/required" -> {
                val threadId = params.optString("thread_id").ifBlank { params.optString("threadId") }.trim()
                if (threadId in knownSubagentIds) return
                val orchRun = orchestratorRunForStepThread(orchestratorRuns, threadId)
                val stepFlag = isOrchStep || isOrchStepThread(threadId, params.optBoolean("is_orch_step", false))
                if (orchRun != null) {
                    val stepAgent = orchRun.steps.firstOrNull { it.threadId == threadId }?.agent.orEmpty()
                    val agent = stepAgent.ifBlank { threadAgents[threadId] ?: inferAgentFromThreadId(threadId, backendCapabilities.backend) }
                    val suppress = orchestratorPaneVisible &&
                        activeOrchestratorRunId == orchRun.id &&
                        app.foregroundActivityResumed &&
                        app.currentForegroundHostId == storageName
                    app.notifier.onLocalDecisionRequired(
                        profileId = storageName,
                        hostKey = hostKey,
                        hostName = hostDisplay,
                        params = params,
                        agent = agent,
                        title = titles[threadId].orEmpty(),
                        navThreadId = orchestratorRunNavThreadId(orchRun.id),
                        navTitle = orchRun.title.ifBlank { orchRun.goal },
                        suppressIfForeground = suppress,
                    )
                } else if (stepFlag) {
                    val fallbackRun = orchestratorRuns.firstOrNull { it.id == activeOrchestratorRunId && !it.isTerminal }
                        ?: orchestratorRuns.singleOrNull { !it.isTerminal }
                        ?: return
                    val agent = threadAgents[threadId] ?: inferAgentFromThreadId(threadId, backendCapabilities.backend)
                    val suppress = orchestratorPaneVisible &&
                        activeOrchestratorRunId == fallbackRun.id &&
                        app.foregroundActivityResumed &&
                        app.currentForegroundHostId == storageName
                    app.notifier.onLocalDecisionRequired(
                        profileId = storageName,
                        hostKey = hostKey,
                        hostName = hostDisplay,
                        params = params,
                        agent = agent,
                        title = titles[threadId].orEmpty(),
                        navThreadId = orchestratorRunNavThreadId(fallbackRun.id),
                        navTitle = fallbackRun.title.ifBlank { fallbackRun.goal },
                        suppressIfForeground = suppress,
                    )
                } else {
                    val agent = threadAgents[threadId] ?: inferAgentFromThreadId(threadId, backendCapabilities.backend)
                    app.notifier.onLocalDecisionRequired(storageName, hostKey, hostDisplay, params, agent, titles[threadId].orEmpty())
                }
            }
            "decision/resolved" -> {
                app.notifier.onLocalDecisionResolved(hostKey, resolvedDecisionId, resolvedDecisionThread)
            }
            "plan/resolved" -> {
                val planThread = params.optString("source_thread_id")
                    .ifBlank { params.optString("thread_id") }
                    .ifBlank { params.optString("threadId") }
                app.notifier.onLocalPlanResolved(hostKey, planThread)
            }
            "turn/completed" -> {
                app.notifier.cancelTurnDecisions(hostKey, turnCompletedThread, turnCompletedTurnId)
                if (turnCompletedThread in knownSubagentIds || isOrchStep || isOrchStepThread(turnCompletedThread)) return
                if (attachSynced) {
                    val agent = threadAgents[turnCompletedThread] ?: inferAgentFromThreadId(turnCompletedThread, backendCapabilities.backend)
                    app.notifier.onLocalTurnCompleted(
                        storageName,
                        hostKey,
                        hostDisplay,
                        params,
                        agent,
                        titles[turnCompletedThread].orEmpty(),
                        fallbackWorkspace = threadWorkspaces[turnCompletedThread].orEmpty(),
                    )
                }
            }
            "error" -> if (attachSynced) {
                val threadId = extractEventThreadId(params)
                if (threadId in knownSubagentIds || isOrchStep || isOrchStepThread(threadId)) return
                val agent = threadAgents[threadId] ?: inferAgentFromThreadId(threadId, backendCapabilities.backend)
                app.notifier.onLocalTurnError(storageName, hostKey, hostDisplay, params, agent, titles[threadId].orEmpty())
            }
        }
    }

    private fun notificationHostKey(): String = savedConnection?.relayHostId?.takeIf { it.isNotBlank() } ?: storageName

    private fun notificationHostName(): String =
        getApplication<ModexApplication>().connections.hostDisplayName(storageName, savedConnection?.relayHostId.orEmpty(), savedConnection?.host.orEmpty())

    override fun onCleared() {
        failPendingNotificationCallbacks("ViewModel cleared")
        transport?.close()
        key?.fill(0)
    }
}
