package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.foundation.ScrollState
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.platform.LocalLifecycleOwner
import androidx.compose.ui.platform.LocalSoftwareKeyboardController
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import kotlin.math.abs
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject

internal fun sidebarSwipeDirectionMatches(sessionsOpen: Boolean, dx: Float): Boolean =
    if (sessionsOpen) dx < 0f else dx > 0f

internal fun isSidebarSwipeGesture(
    sessionsOpen: Boolean,
    totalDx: Float,
    totalDy: Float,
    touchSlop: Float,
): Boolean {
    val absX = abs(totalDx)
    if (absX <= touchSlop) return false
    if (!sidebarSwipeDirectionMatches(sessionsOpen, totalDx)) return false
    return absX > abs(totalDy) * 1.25f
}

internal fun sidebarSwipeInitialDragOffset(totalDx: Float, touchSlop: Float): Float {
    val absX = abs(totalDx)
    if (absX <= touchSlop) return 0f
    val overflow = absX - touchSlop
    return if (totalDx > 0f) overflow else -overflow
}

internal fun sidebarSwipeYieldsToChild(
    blocked: Boolean,
    canScrollBackward: Boolean,
    canScrollForward: Boolean,
    dx: Float,
): Boolean {
    if (blocked) return true
    return when {
        dx > 0f -> canScrollBackward
        dx < 0f -> canScrollForward
        else -> false
    }
}

internal fun sidebarSettleVelocity(velocityPxPerSec: Float, widthPx: Float): Float {
    if (!velocityPxPerSec.isFinite() || !widthPx.isFinite() || widthPx <= 0f) return 0f
    return (velocityPxPerSec / widthPx).coerceIn(-6f, 6f)
}

internal enum class WorkspaceDrawer {
    NONE,
    SESSIONS,
    SESSION_MENU,
}

internal const val RIGHT_EDGE_BACK_EXCLUSION_DP = 28f

internal fun isInRightEdgeBackExclusion(
    downX: Float,
    widthPx: Float,
    edgeExclusionPx: Float,
): Boolean = widthPx > 0f && edgeExclusionPx > 0f && downX >= (widthPx - edgeExclusionPx)

internal fun resolveWorkspaceSwipeDrawer(
    activeDrawer: WorkspaceDrawer,
    totalDx: Float,
    totalDy: Float,
    touchSlop: Float,
    downX: Float,
    widthPx: Float,
    rightEdgeExclusionPx: Float,
    allowSessionMenu: Boolean,
): Pair<WorkspaceDrawer, Boolean>? {
    val absX = abs(totalDx)
    if (absX <= touchSlop) return null
    if (absX <= abs(totalDy) * 1.25f) return null
    return when (activeDrawer) {
        WorkspaceDrawer.SESSIONS -> if (totalDx < 0f) WorkspaceDrawer.SESSIONS to false else null
        WorkspaceDrawer.SESSION_MENU -> if (totalDx > 0f) WorkspaceDrawer.SESSION_MENU to false else null
        WorkspaceDrawer.NONE -> when {
            totalDx > 0f -> WorkspaceDrawer.SESSIONS to true
            totalDx < 0f && allowSessionMenu && !isInRightEdgeBackExclusion(downX, widthPx, rightEdgeExclusionPx) ->
                WorkspaceDrawer.SESSION_MENU to true
            else -> null
        }
    }
}

internal fun shouldCommitRightDrawerSwipe(
    opening: Boolean,
    progress: Float,
    velocityPxPerSec: Float,
    flingThresholdPxPerSec: Float,
): Boolean = shouldCommitSidebarSwipe(
    opening = opening,
    progress = progress,
    velocityPxPerSec = -velocityPxPerSec,
    flingThresholdPxPerSec = flingThresholdPxPerSec,
)

internal class SidebarSwipeGuard {
    var blocked: Boolean = false
    var horizontalScroll: ScrollState? = null

    fun reset() {
        blocked = false
        horizontalScroll = null
    }

    fun shouldYield(dx: Float): Boolean {
        val scroll = horizontalScroll
        return sidebarSwipeYieldsToChild(
            blocked = blocked,
            canScrollBackward = scroll?.canScrollBackward == true,
            canScrollForward = scroll?.canScrollForward == true,
            dx = dx,
        )
    }
}

internal val LocalSidebarSwipeGuard = staticCompositionLocalOf<SidebarSwipeGuard?> { null }

@Composable
internal fun Modifier.blockSidebarSwipe(): Modifier {
    val guard = LocalSidebarSwipeGuard.current ?: return this
    return pointerInput(guard) {
        awaitEachGesture {
            awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Main)
            guard.blocked = true
        }
    }
}

@Composable
internal fun Modifier.yieldSidebarSwipe(scrollState: ScrollState): Modifier {
    val guard = LocalSidebarSwipeGuard.current ?: return this
    return pointerInput(guard, scrollState) {
        awaitEachGesture {
            awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Main)
            guard.horizontalScroll = scrollState
        }
    }
}

internal fun shouldCommitSidebarSwipe(
    opening: Boolean,
    progress: Float,
    velocityPxPerSec: Float,
    flingThresholdPxPerSec: Float,
): Boolean = if (opening) {
    when {
        velocityPxPerSec <= -flingThresholdPxPerSec -> false
        velocityPxPerSec >= flingThresholdPxPerSec -> true
        else -> progress >= 0.25f
    }
} else {
    when {
        velocityPxPerSec >= flingThresholdPxPerSec -> false
        velocityPxPerSec <= -flingThresholdPxPerSec -> true
        else -> progress <= 0.75f
    }
}

/**
 * Active pane hosted inside [ChatWorkspace]. Future product pillars (e.g. live Preview
 * for Vibe Code Studio and Orchestrator DAG view) plug in here as additional panes without
 * rewriting chat, header, or session lifecycle state.
 */
internal enum class WorkspacePane {
    CHAT,
    PREVIEW,
    ORCHESTRATOR,
}

@androidx.compose.runtime.Immutable
internal data class PreviewWorkspaceBindings(
    val targets: List<PreviewTarget> = emptyList(),
    val targetsLoading: Boolean = false,
    val targetsError: String = "",
    val activeTunnel: PreviewTunnel? = null,
    val tunnelConnecting: Boolean = false,
    val tunnelError: String = "",
    val annotationSending: Boolean = false,
    val annotationError: String = "",
    val annotationSentNonce: Int = 0,
    val codeUpdated: Boolean = false,
    val autoSuggest: Boolean = true,
    val dismissedPorts: Set<Int> = emptySet(),
    val openPaneNonce: Int = 0,
    val onRefreshTargets: () -> Unit = {},
    val onOpenTarget: (PreviewTarget) -> Unit = {},
    val onOpenRoute: ((PreviewTarget, String) -> Unit)? = null,
    val onOpenLocalUrl: (PreviewLoopbackLink) -> Unit = {},
    val onDismissSuggestion: (Int) -> Unit = {},
    val onMarkReloaded: () -> Unit = {},
    val onAskAgentToStartApp: () -> Boolean = { false },
    val onRegisterPort: (Int, String) -> Unit = { _, _ -> },
    val onUnregisterTarget: (String) -> Unit = {},
    val onCloseTunnel: () -> Unit = {},
    val onClearAnnotationError: () -> Unit = {},
    val onSendAnnotation: (PreviewAnnotationSubmission) -> Unit = {},
) {
    fun openRoute(target: PreviewTarget, path: String) {
        val route = onOpenRoute
        if (route != null) route(target, path) else onOpenTarget(target)
    }
}

@androidx.compose.runtime.Immutable
internal data class AgentOrchestratorBindings(
    val agentAccounts: List<AgentAccountSummary> = emptyList(),
    val agentAccountsLoading: Boolean = false,
    val agentAccountsError: String = "",
    val accountMutatingAgent: String = "",
    val accountLoginPrompt: AccountLoginPrompt? = null,
    val orchestratorConfig: OrchestratorConfigState? = null,
    val orchestratorLoading: Boolean = false,
    val orchestratorSaving: Boolean = false,
    val orchestratorError: String = "",
    val onRefreshAgentAccounts: (Boolean) -> Unit = {},
    val onCreateAgentAccount: (String, String) -> Unit = { _, _ -> },
    val onSwitchAgentAccount: (String, String, String) -> Unit = { _, _, _ -> },
    val onDeleteAgentAccount: (String, String) -> Unit = { _, _ -> },
    val onStartAgentAccountLogin: (String, String) -> Unit = { _, _ -> },
    val onCancelAgentAccountLogin: () -> Unit = {},
    val onDismissAgentAccountLogin: () -> Unit = {},
    val onRefreshOrchestratorConfig: () -> Unit = {},
    val onSaveOrchestratorConfig: (Map<String, OrchestratorRoleDraft>, Boolean, Boolean, Boolean, Boolean, Long) -> Unit = { _, _, _, _, _, _ -> },
    val orchestratorRoleModels: List<ModelOption> = emptyList(),
    val orchestratorRoleModelsStatus: String = "",
    val orchestratorRoleModelsLoading: Boolean = false,
    val orchestratorRoleModelsScope: RuntimeScope? = null,
    val onLoadOrchestratorRoleModels: (String, String) -> Unit = { _, _ -> },
)

@androidx.compose.runtime.Immutable
internal data class HostReloadBindings(
    val state: HostReloadUiState = HostReloadUiState(),
    val onCancel: () -> Unit = {},
)

@Composable
internal fun ChatWorkspace(
    host: String, connected: Boolean, connecting: Boolean, selected: String,
    threads: List<String>, titles: Map<String, String>, messages: List<ChatEntry>,
    busy: Boolean, historyLoading: Boolean, hasMore: Boolean, error: String,
    sessionModel: String, decisions: List<JSONObject>, answeringDecisionIds: Set<String>,
    onSelect: (String) -> Unit, onRefresh: () -> Unit, onMore: () -> Unit,
    onCreate: (String, String, String) -> Unit, onSend: (String, String, String, List<PromptReference>) -> Boolean, onAnswer: (JSONObject, JSONObject) -> Unit,
    onConnection: () -> Unit, onDisconnect: () -> Unit, onHome: (() -> Unit)? = null,
    onAppSettings: (() -> Unit)? = null,
    hasOlderHistory: Boolean = false, olderHistoryLoading: Boolean = false, onOlderHistory: () -> Unit = {},
    handledPlans: Set<String> = emptySet(), planResponding: Boolean = false, onPlanAction: (ChatEntry, String) -> Unit = { _, _ -> },
    stopping: Boolean = false, onStop: () -> Unit = {},
    runningThreads: Set<String> = emptySet(),
    archived: Boolean = false, onArchived: (Boolean) -> Unit = {}, actionThreads: Set<String> = emptySet(),
    onSessionAction: (String, String, Boolean) -> Unit = { _, _, _ -> },
    onForkFromMessage: (String, String) -> Unit = { _, _ -> },
    takeoverSession: String = "", onTakeover: () -> Unit = {},
    models: List<ModelOption> = emptyList(), modelCatalogStatus: String = "",
    newChatModels: List<ModelOption> = models, newChatModelCatalogStatus: String = modelCatalogStatus,
    newChatModelsScope: RuntimeScope? = null, newChatModelsLoading: Boolean = false,
    chatAgents: List<ChatAgent> = listOf(ChatAgent(CODEX_AGENT, "Codex", true)),
    sessionAgent: String = CODEX_AGENT, threadAgents: Map<String, String> = emptyMap(),
    nativeCommands: List<NativeCommand> = emptyList(), commandsLoading: Boolean = false,
    commandsStatus: String = "", onRefreshCommands: () -> Unit = {},
    referenceCatalog: ReferenceCatalog = ReferenceCatalog(), referencesLoading: Boolean = false,
    referenceStatus: String = "", onRefreshReferences: () -> Unit = {},
    sessionEffort: String = "", hostModel: String = "", hostEffort: String = "", onModelChoice: (String, String) -> Unit = { _, _ -> },
    sessionStatus: SessionStatus? = null, sessionStatusLoading: Boolean = false, sessionStatusError: String = "", modeChanging: Boolean = false, modeUncertain: Boolean = false,
    onSessionStatus: () -> Unit = {}, onSessionMode: (String) -> Unit = {},
    permissionProfiles: List<SessionPermissionProfile> = emptyList(), permissionsWorking: Boolean = false,
    permissionsMessage: String = "", onSessionPermissions: (String) -> Unit = {},
    usageWarning: String = "",
    threadWorkspaces: Map<String, String> = emptyMap(), threadListLoading: Boolean = false, threadListStatus: String = "",
    registeredProjects: List<RemoteProject> = emptyList(), projectMembership: Map<String, String> = emptyMap(), projectStatus: String = "",
    attachments: List<Attachment> = emptyList(), attachmentWorking: Boolean = false,
    attachmentProgress: String = "", attachmentError: String = "",
    loadAttachment: suspend (Attachment) -> java.io.File = { error(trNow("Reconnect to open attachment", "Kết nối lại để mở tệp đính kèm")) },
    onNewProject: () -> Unit = {},
    actionProjects: Set<String> = emptySet(),
    onDeleteProject: (String) -> Unit = {},
    onCreateInProject: (String, String, String, String, String) -> Unit = { model, mode, effort, _, _ -> onCreate(model, mode, effort) },
    onCreateWithAgent: (String, String, String, String, String, String) -> Unit = { _, model, mode, effort, workspace, project -> onCreateInProject(model, mode, effort, workspace, project) },
    onNewChatScope: (String, String) -> Unit = { _, _ -> },
    onPhoneFiles: () -> Unit = {}, onPhotos: () -> Unit = onPhoneFiles, onRemoteFiles: () -> Unit = {}, onPasteImages: (List<android.net.Uri>, String?, Any?) -> Unit = { _, _, _ -> }, onRemoveAttachment: (String) -> Unit = {},
    onClearAttachmentError: () -> Unit = {},
    sendOriginalMedia: Boolean = false,
    onToggleSendOriginalMedia: (Boolean) -> Unit = {},
    promptDrafts: PromptDrafts? = null, activeTurnId: String = "", activeTurnStartedAtMs: Long? = null, steerSending: Boolean = false,
    executionPhase: ExecutionPhase = if (busy) ExecutionPhase.WORKING else ExecutionPhase.IDLE,
    activeSubagentsCount: Int = 0,
    agentConversation: AgentConversation? = null, onOpenAgent: (AgentTimeline) -> Unit = {},
    onAgentHistory: (Boolean) -> Unit = {},
    backendCapabilities: BackendCapabilities = BackendCapabilities.LegacyCodex,
    agyOptions: List<AntigravityOption> = emptyList(), agyOptionsLoading: Boolean = false,
    agyOptionsError: String = "", agyOptionsUncertain: Boolean = false,
    agyModeChanging: Boolean = false, agyModeRestoreRequired: Boolean = false,
    agyPendingModel: String = "", agyPendingMode: String = "",
    onRefreshAgyOptions: () -> Unit = {}, onSetAgyOption: (String, String) -> Unit = { _, _ -> },
    sessionCapabilities: BackendCapabilities = backendCapabilities,
    goal: Goal? = null, goalLoading: Boolean = false, goalWorking: Boolean = false,
    goalUncertain: Boolean = false, goalError: String = "",
    onGoalRefresh: () -> Unit = {}, onGoalSet: (String, String, String) -> Unit = { _, _, _ -> }, onGoalClear: () -> Unit = {},
    onOpenSessions: () -> Unit = onRefresh,
    onRefreshSessionStatus: () -> Unit = onSessionStatus,
    onSilentSessionStatus: () -> Unit = onSessionStatus,
    selectedWorkspace: String = "",
    workspaceFiles: List<WorkspaceFile> = emptyList(),
    workspaceFilesLoading: Boolean = false,
    workspaceFilesStatus: String = "",
    onQueryWorkspaceFiles: (String) -> Unit = {},
    onAttachWorkspaceFile: (WorkspaceFile) -> Unit = {},
    onRenameSession: (String, String) -> Unit = { _, _ -> },
    draftThread: String = selected,
    onReconnect: (() -> Unit)? = null,
    reconnecting: Boolean = false,
    checkpoints: List<CheckpointItem> = emptyList(),
    currentCheckpointId: String = "",
    checkpointsLoading: Boolean = false,
    checkpointsError: String = "",
    checkpointsUnsupportedReason: String = "",
    checkpointPreview: CheckpointPreview? = null,
    checkpointPreviewLoading: Boolean = false,
    checkpointPreviewError: String = "",
    checkpointRestoring: Boolean = false,
    restoredBanner: RestoredBanner? = null,
    onRefreshCheckpoints: () -> Unit = {},
    onPreviewCheckpoint: (String) -> Unit = {},
    onClearCheckpointPreview: () -> Unit = {},
    onRestoreCheckpoint: (String) -> Unit = {},
    onDismissRestoredBanner: () -> Unit = {},
    openNewChatProject: Pair<Long, RemoteProject>? = null,
    onConsumeOpenNewChatProject: (Long) -> Unit = {},
    expandedProjects: List<String>? = null,
    onToggleProjectExpanded: ((String) -> Unit)? = null,
    usingRelay: Boolean = false,
    promptJump: PromptJumpState = PromptJumpState(),
    previewBindings: PreviewWorkspaceBindings = PreviewWorkspaceBindings(),
    agentOrchestratorBindings: AgentOrchestratorBindings = AgentOrchestratorBindings(),
    hostReloadBindings: HostReloadBindings = HostReloadBindings(),
    orchestratorWorkspace: OrchestratorWorkspaceState = OrchestratorWorkspaceState(),
) {
    val palette = LocalModexPalette.current
    val syntax = LocalSyntaxPalette.current
    val activeDraftThread = draftThread.ifBlank { selected }
    val activeHeaderAgent = if (selected.isNotBlank()) sessionAgent else threadAgents[activeDraftThread] ?: sessionAgent
    val usesSessionOptions = sessionCapabilities.sessionOptions
    val usesOptionsModel = usesSessionOptions && !sessionCapabilities.turnModelOverride
    val usesNamedModes = !usesSessionOptions && sessionCapabilities.planMode &&
        (sessionCapabilities.sessionModes || sessionStatus?.availableModes.orEmpty().isNotEmpty())
    val attachmentsEnabled = sessionCapabilities.attachments
    val attachmentsVisible = attachmentsEnabled || attachments.isNotEmpty()
    val agyAttachmentWarning = if (usesSessionOptions || sessionAgent == ANTIGRAVITY_AGENT) antigravityAttachmentError(attachments, attachmentsEnabled) else ""
    val waitingToSendFiles = busy && attachments.isNotEmpty() && !sessionCapabilities.steerAttachments
    val agyModel = agyOptions.firstOrNull { it.id == "model" }
    val agyDisplayedModelId = if (agyOptionsLoading && agyOptionsError.isBlank() && agyPendingModel.isNotBlank()) agyPendingModel else agyModel?.current.orEmpty()
    val agyModelLabel = agyModel?.values?.get(agyDisplayedModelId) ?: agyModel?.currentLabel.orEmpty()
    val agyThinking = agyOptions.firstOrNull { it.id == "thought_level" }
    val agyModesSupported = usesSessionOptions && sessionCapabilities.sessionModes
    val agyMode = agyOptions.firstOrNull { agyModesSupported && it.id == "mode" }
    val agyModeNeedsAttention = agyModeRestoreRequired || agyOptionsUncertain || agyOptionsError.isNotBlank()
    val showAgyModeControl = agyModesSupported && (agyMode != null || agyModeNeedsAttention)
    val agentLabel = chatAgents.firstOrNull { it.id == activeHeaderAgent }?.label ?: runtimeCapabilities(backendCapabilities, chatAgents, activeHeaderAgent).label
    val activeWorkspace = selectedWorkspace.ifBlank { threadWorkspaces[activeDraftThread].orEmpty() }.ifBlank { sessionStatus?.workspace.orEmpty() }
    val activeProjectName = remember(activeWorkspace, registeredProjects, projectMembership, activeDraftThread) {
        val memberId = projectMembership[activeDraftThread]
        registeredProjects.firstOrNull { it.id == memberId }?.name
            ?: activeWorkspace.takeIf { it.isNotBlank() }?.let(::projectName)
            ?: ""
    }

    fun targetCapabilities(threadId: String): BackendCapabilities {
        val runtime = threadAgents[threadId] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", threadId))
        return runtimeCapabilities(backendCapabilities, chatAgents, runtime)
    }

    var deletingProject by remember(host, archived) { mutableStateOf<RemoteProject?>(null) }
    deletingProject?.let { target ->
        if (backendCapabilities.projectDeletion) {
            DeleteProjectDialog(target, connected, actionProjects, onDeleteProject) { deletingProject = null }
        }
    }
    var deleting by remember(host, archived) { mutableStateOf("") }
    if (deleting.isNotBlank() && targetCapabilities(deleting).sessionLifecycle) {
        DeleteConversationDialog(
            threadId = deleting,
            title = titles[deleting] ?: deleting,
            connected = connected,
            actionThreads = actionThreads,
            onConfirm = { id -> onSessionAction("delete", id, true) },
            onDismiss = { deleting = "" },
        )
    }
    var renaming by remember(host, archived) { mutableStateOf("") }
    var renameInput by remember(renaming) { mutableStateOf(titles[renaming].orEmpty()) }
    if (renaming.isNotBlank() && targetCapabilities(renaming).sessionRename) {
        RenameConversationDialog(
            threadId = renaming,
            renameInput = renameInput,
            onRenameInputChange = { renameInput = it },
            connected = connected,
            actionThreads = actionThreads,
            onConfirm = onRenameSession,
            onDismiss = { renaming = "" },
        )
    }
    fun sessionAction(action: String, id: String) {
        when (action) {
            "delete" -> deleting = id
            "rename" -> { renaming = id; renameInput = titles[id].orEmpty() }
            else -> onSessionAction(action, id, false)
        }
    }
    var showTakeover by remember(takeoverSession) { mutableStateOf(false) }
    if (sessionCapabilities.takeover && showTakeover && takeoverSession.isNotBlank()) {
        TakeoverDialog(titles[takeoverSession] ?: takeoverSession, onTakeover) { showTakeover = false }
    }
    var preview by rememberSaveable(host, selected, saver = AttachmentPreviewStateSaver) { mutableStateOf<Attachment?>(null) }
    preview?.let { file -> AttachmentViewer(file, loadAttachment, host) { preview = null } }
    fun openRemoteFile(path: String) {
        if (path.isBlank()) return
        preview = Attachment(path, attachmentName(path), attachmentKind(path), 0L)
    }

    var sessionsOpen by rememberSaveable { mutableStateOf(false) }
    var showSessionSheet by remember(selected) { mutableStateOf(false) }
    var expandSessionStatusOnOpen by remember(selected) { mutableStateOf(false) }
    var sessionDrawerOpenNonce by remember(selected) { mutableIntStateOf(0) }
    val scope = rememberCoroutineScope()
    var localExpandedProjects by rememberSaveable { mutableStateOf(arrayListOf<String>()) }
    val activeExpandedProjects = expandedProjects ?: localExpandedProjects
    var search by rememberSaveable { mutableStateOf("") }
    var agentFilter by rememberSaveable { mutableStateOf(ALL_AGENTS) }
    val localDrafts = remember(host) { mutableStateMapOf<String, PromptDraft>() }
    val focus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    fun dismissComposerFocus() {
        focusManager.clearFocus()
        keyboard?.hide()
    }
    fun openSessions() {
        dismissComposerFocus()
        showSessionSheet = false
        sessionsOpen = true
        if (connected) {
            onOpenSessions()
            if (backendCapabilities.orchestratorRuns) orchestratorWorkspace.onRefreshRuns()
        }
    }
    var editing by remember(activeDraftThread) { mutableStateOf<String?>(null) }
    val draft = (promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread]) ?: PromptDraft()
    val prompt = draft.text
    val chosenReferences = draft.references
    fun updatePrompt(text: String, added: PromptReference? = null) {
        if (text != prompt) onClearAttachmentError()
        val current = (promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread])?.references.orEmpty()
        val references = if (added == null) current else {
            current.filterNot { it.kind == added.kind && it.name == added.name } + added
        }
        val next = PromptDraft(text, referencesInText(text, references.take(8)))
        if (promptDrafts != null) promptDrafts.update(activeDraftThread, next)
        else if (text.isEmpty()) localDrafts.remove(activeDraftThread) else localDrafts[activeDraftThread] = next
    }
    fun applyEdit(text: String) { updatePrompt(text); scope.launch { focus.requestFocus(); keyboard?.show() } }
    editing?.let { text ->
        ReplaceDraftDialog(onConfirm = { applyEdit(text) }, onDismiss = { editing = null })
    }
    var newChat by rememberSaveable { mutableStateOf(false) }
    var newWorkspace by rememberSaveable { mutableStateOf("") }
    var newProjectId by rememberSaveable { mutableStateOf("") }
    val defaultAgent = defaultChatAgent(backendCapabilities)
    var newAgent by rememberSaveable { mutableStateOf(defaultAgent) }
    val agentChoicesAvailable = backendCapabilities.agentDiscovery && chatAgents.map { it.id }.distinct().size > 1
    val newChatAgent = if (agentChoicesAvailable) safeChatAgent(newAgent, defaultAgent, chatAgents) else defaultAgent
    val newChatCapabilities = runtimeCapabilities(backendCapabilities, chatAgents, newChatAgent)
    fun openNewChat(workspace: String = "", projectId: String = "") {
        orchestratorWorkspace.onClearRunError()
        newWorkspace = workspace; newProjectId = projectId; newChat = true
        if (backendCapabilities.orchestratorConfig && agentOrchestratorBindings.orchestratorConfig == null && !agentOrchestratorBindings.orchestratorLoading) {
            agentOrchestratorBindings.onRefreshOrchestratorConfig()
        }
    }
    LaunchedEffect(openNewChatProject?.first) {
        val pending = openNewChatProject ?: return@LaunchedEffect
        val project = pending.second
        openNewChat(workspace = project.roots.firstOrNull().orEmpty(), projectId = project.id)
        onConsumeOpenNewChatProject(pending.first)
    }
    var permissionMode by rememberSaveable { mutableStateOf("host-default") }
    var agyStartMode by rememberSaveable { mutableStateOf("default") }
    LaunchedEffect(newChat) {
        if (newChat) {
            permissionMode = "host-default"
            agyStartMode = "default"
            newAgent = defaultAgent
        }
    }
    LaunchedEffect(newChat, chatAgents, newChatAgent) {
        if (newChat && newAgent != newChatAgent) newAgent = newChatAgent
    }
    LaunchedEffect(
        newChat,
        newChatAgent,
        newWorkspace,
        newChatCapabilities.startOptions,
        newChatCapabilities.requiresStartModel,
    ) {
        if (newChat) onNewChatScope(newChatAgent, newWorkspace)
    }
    var showSettings by rememberSaveable { mutableStateOf(false) }
    var effortInput by rememberSaveable { mutableStateOf("") }
    val newChatChoices = remember(newChat) { mutableStateMapOf<String, Pair<String, String>>() }
    fun defaultEffort(id: String, catalogue: List<ModelOption> = models) =
        if (id == hostModel && hostEffort.isNotBlank()) hostEffort else catalogue.firstOrNull { it.model == id }?.defaultEffort.orEmpty()
    var showModel by rememberSaveable(host, selected) { mutableStateOf(false) }
    var showAgyMode by remember(host, selected, sessionAgent, connected) { mutableStateOf(false) }
    var modelInput by rememberSaveable { mutableStateOf("") }
    fun openModel() {
        keyboard?.hide()
        if (usesOptionsModel) {
            if (sessionCapabilities.sessionOptions) {
                if (agyOptions.isEmpty() || agyOptionsUncertain || agyOptionsError.isNotBlank()) {
                    onRefreshAgyOptions()
                }
                showModel = true
            }
            return
        }
        modelInput = sessionModel; effortInput = sessionEffort.ifBlank { defaultEffort(sessionModel) }; showModel = true
    }
    var currentPane by rememberSaveable(host) { mutableStateOf(WorkspacePane.CHAT) }
    var previewOriginPane by rememberSaveable(host) { mutableStateOf(WorkspacePane.CHAT) }
    var lastHandledPreviewSentNonce by remember(host) { mutableIntStateOf(previewBindings.annotationSentNonce) }
    var lastHandledPreviewOpenNonce by remember(host) { mutableIntStateOf(previewBindings.openPaneNonce) }
    var lastHandledOrchOpenNonce by remember(host) { mutableIntStateOf(orchestratorWorkspace.openPaneNonce) }
    val activeOrchRunNow = orchestratorWorkspace.runs.firstOrNull { it.id == orchestratorWorkspace.activeRunId }
        ?: orchestratorWorkspace.runs.firstOrNull()
    val previewAllowedNow = (selected.isNotBlank() && sessionCapabilities.previewTunnel) ||
        (previewOriginPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.previewTunnel && activeOrchRunNow != null)
    LaunchedEffect(selected, sessionCapabilities.previewTunnel, previewOriginPane, backendCapabilities.previewTunnel, activeOrchRunNow?.id) {
        if (currentPane == WorkspacePane.PREVIEW && !previewAllowedNow) {
            currentPane = WorkspacePane.CHAT
        }
    }
    LaunchedEffect(
        currentPane,
        activeOrchRunNow?.id,
        previewOriginPane,
        connected,
        orchestratorWorkspace.pendingOpenPane,
    ) {
        when (currentPane) {
            WorkspacePane.ORCHESTRATOR -> {
                if (activeOrchRunNow != null) {
                    orchestratorWorkspace.onBindRunScope(activeOrchRunNow.id)
                }
            }
            WorkspacePane.PREVIEW -> {
                if (previewOriginPane == WorkspacePane.ORCHESTRATOR && activeOrchRunNow != null) {
                    orchestratorWorkspace.onBindRunScope(activeOrchRunNow.id)
                }
            }
            WorkspacePane.CHAT -> {
                if (!orchestratorWorkspace.pendingOpenPane) {
                    previewOriginPane = WorkspacePane.CHAT
                    orchestratorWorkspace.onClearScopes()
                }
            }
        }
    }
    DisposableEffect(currentPane) {
        val viewing = currentPane == WorkspacePane.ORCHESTRATOR
        orchestratorWorkspace.onSetViewingPane(viewing)
        onDispose {
            if (viewing) orchestratorWorkspace.onSetViewingPane(false)
        }
    }
    LaunchedEffect(
        orchestratorWorkspace.pendingOpenPane,
        orchestratorWorkspace.openPaneNonce,
        backendCapabilities.orchestratorRuns,
        selected,
    ) {
        val fromPending = orchestratorWorkspace.pendingOpenPane && backendCapabilities.orchestratorRuns
        val fromNonce = orchestratorWorkspace.openPaneNonce > lastHandledOrchOpenNonce
        if (fromNonce) {
            lastHandledOrchOpenNonce = orchestratorWorkspace.openPaneNonce
        }
        if (fromPending || (fromNonce && backendCapabilities.orchestratorRuns)) {
            if (orchestratorWorkspace.pendingOpenPane) {
                orchestratorWorkspace.onConsumeOpenPane()
            }
            dismissComposerFocus()
            sessionsOpen = false
            currentPane = WorkspacePane.ORCHESTRATOR
        }
    }
    LaunchedEffect(previewBindings.annotationSentNonce) {
        if (previewBindings.annotationSentNonce > lastHandledPreviewSentNonce) {
            lastHandledPreviewSentNonce = previewBindings.annotationSentNonce
            currentPane = if (previewOriginPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.orchestratorRuns) {
                WorkspacePane.ORCHESTRATOR
            } else {
                WorkspacePane.CHAT
            }
        }
    }
    LaunchedEffect(previewBindings.openPaneNonce) {
        if (previewBindings.openPaneNonce > lastHandledPreviewOpenNonce) {
            lastHandledPreviewOpenNonce = previewBindings.openPaneNonce
            if (currentPane == WorkspacePane.PREVIEW) return@LaunchedEffect
            val canOpenOrch = currentPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.previewTunnel && activeOrchRunNow != null
            val canOpenChat = sessionCapabilities.previewTunnel && selected.isNotBlank()
            if (canOpenOrch || canOpenChat) {
                previewOriginPane = if (currentPane == WorkspacePane.ORCHESTRATOR) WorkspacePane.ORCHESTRATOR else WorkspacePane.CHAT
                dismissComposerFocus()
                currentPane = WorkspacePane.PREVIEW
            }
        }
    }
    val latestCurrentPane by rememberUpdatedState(currentPane)
    var showGoal by remember(host, selected) { mutableStateOf(false) }
    var showCheckpoints by remember(host) { mutableStateOf(false) }
    var previewingCheckpointId by remember(host) { mutableStateOf("") }
    LaunchedEffect(orchestratorWorkspace.activeRunId) {
        val inOrchScope = latestCurrentPane == WorkspacePane.ORCHESTRATOR ||
            (latestCurrentPane == WorkspacePane.PREVIEW && previewOriginPane == WorkspacePane.ORCHESTRATOR)
        if (inOrchScope) {
            showCheckpoints = false
            previewingCheckpointId = ""
        }
    }
    var lastSelectedForNav by remember(host) { mutableStateOf(selected) }
    LaunchedEffect(selected) {
        val switchedChat = lastSelectedForNav.isNotBlank() && selected.isNotBlank() && selected != lastSelectedForNav
        if (switchedChat) {
            sessionsOpen = false
            previewOriginPane = WorkspacePane.CHAT
            currentPane = WorkspacePane.CHAT
        }
        val inOrchScope = !switchedChat && (
            latestCurrentPane == WorkspacePane.ORCHESTRATOR ||
                (latestCurrentPane == WorkspacePane.PREVIEW && previewOriginPane == WorkspacePane.ORCHESTRATOR)
            )
        if (selected != lastSelectedForNav && !inOrchScope) {
            showCheckpoints = false
            previewingCheckpointId = ""
        }
        lastSelectedForNav = selected
    }
    var showAgentsOrchestrator by remember(host) { mutableStateOf(false) }
    var agentsOrchestratorInitialTab by remember(host) { mutableIntStateOf(0) }
    var agentsOrchestratorInitialRole by remember(host) { mutableStateOf("") }
    fun openAgentsOrchestrator(tab: Int, roleKey: String = "") {
        agentsOrchestratorInitialTab = tab
        agentsOrchestratorInitialRole = roleKey
        showAgentsOrchestrator = true
        if (backendCapabilities.agentAccounts) agentOrchestratorBindings.onRefreshAgentAccounts(false)
        if (backendCapabilities.orchestratorConfig) agentOrchestratorBindings.onRefreshOrchestratorConfig()
    }
    var handoffSheetArgs by remember(host, selected) { mutableStateOf<Pair<String, String>?>(null) }
    val openedAgent = agentConversation?.agent
    BackHandler(
        enabled = currentPane == WorkspacePane.ORCHESTRATOR &&
            !sessionsOpen &&
            !showAgentsOrchestrator &&
            handoffSheetArgs == null &&
            !newChat &&
            openedAgent == null &&
            backendCapabilities.orchestratorRuns,
    ) {
        currentPane = WorkspacePane.CHAT
    }
    LaunchedEffect(connected) {
        if (!connected) {
            showAgentsOrchestrator = false
            agentsOrchestratorInitialRole = ""
            handoffSheetArgs = null
        }
    }
    LaunchedEffect(restoredBanner) {
        if (restoredBanner != null && restoredBanner.restoredId == previewingCheckpointId) {
            previewingCheckpointId = ""
            showCheckpoints = false
        }
    }
    val appPrefs = (LocalContext.current.applicationContext as? ModexApplication)?.appPrefs
    val agentLogMode = appPrefs?.agentLogMode ?: AgentLogMode.DETAILED
    val diffDisplayMode = appPrefs?.diffDisplayMode ?: DiffDisplayMode.COMPACT
    val reasoningTimeline = remember(messages) { thinkingTimeline(messages) }
    val timeline = remember(reasoningTimeline) { reasoningTimeline.filterNot { it.role == "reasoning" || it.role == "agent_activity" } }
    val displayItems = remember(timeline, agentLogMode, diffDisplayMode) {
        buildTranscriptDisplayItems(timeline, agentLogMode = agentLogMode, diffDisplayMode = diffDisplayMode)
    }
    val jumpedMessages = promptJump.jumpedMessages
    val jumpedDisplayItems = remember(jumpedMessages, agentLogMode, diffDisplayMode) {
        jumpedMessages?.let { entries ->
            val jumpedTimeline = thinkingTimeline(entries).filterNot { it.role == "reasoning" || it.role == "agent_activity" }
            buildTranscriptDisplayItems(jumpedTimeline, agentLogMode = agentLogMode, diffDisplayMode = diffDisplayMode)
        }
    }
    val chatDisplayItems = jumpedDisplayItems ?: displayItems
    val chatHasOlderHistory = if (promptJump.active) promptJump.jumpedHasOlderHistory else hasOlderHistory
    val appLang = LocalAppLanguage.current
    val agents = remember(messages, activeTurnId, connected, historyLoading, appLang) {
        agentTimeline(messages, activeTurnId, connected && !historyLoading, appLang)
    }
    val runningSubagents = remember(agents) { agents.count { it.status in setOf("running", "pendingInit") } }
    val effectiveSubagents = maxOf(activeSubagentsCount, runningSubagents)
    var showAgentActivity by remember(host, selected) { mutableStateOf(false) }
    if (openedAgent != null) {
        val liveAgent = if (agentConversation.isOrchestratorStep) {
            val liveStep = orchestratorWorkspace.runs.asSequence()
                .flatMap { it.steps.asSequence() }
                .firstOrNull { it.threadId == openedAgent.id }
            val mappedStatus = when (liveStep?.status) {
                OrchestratorStepStatus.RUNNING, OrchestratorStepStatus.WAITING_DECISION -> "running"
                OrchestratorStepStatus.COMPLETED -> "completed"
                OrchestratorStepStatus.FAILED -> "errored"
                OrchestratorStepStatus.CANCELLED -> "interrupted"
                else -> openedAgent.status
            }
            openedAgent.copy(status = mappedStatus)
        } else {
            agents.firstOrNull { it.id == openedAgent.id } ?: openedAgent
        }
        val previewOpener: ((PreviewLoopbackLink) -> Unit)? = if (
            connected && (
                (agentConversation.isOrchestratorStep && backendCapabilities.previewTunnel && activeOrchRunNow != null) ||
                    (!agentConversation.isOrchestratorStep && sessionCapabilities.previewTunnel && selected.isNotBlank())
                )
        ) {
            { link ->
                dismissComposerFocus()
                val fromOrchStep = agentConversation.isOrchestratorStep && activeOrchRunNow != null
                agentConversation.close()
                if (fromOrchStep) {
                    orchestratorWorkspace.onBindRunScope(activeOrchRunNow!!.id)
                    previewOriginPane = WorkspacePane.ORCHESTRATOR
                } else {
                    previewOriginPane = WorkspacePane.CHAT
                }
                currentPane = WorkspacePane.PREVIEW
                previewBindings.onOpenLocalUrl(link)
            }
        } else null
        AgentConversationScreen(
            host = host,
            conversation = agentConversation,
            agent = liveAgent,
            onHistory = onAgentHistory,
            loadAttachment = loadAttachment,
            onOpenLocalPreviewUrl = previewOpener,
        )
    } else if (showAgentActivity && agents.isNotEmpty()) {
        AgentActivitySheet(
            agents, !promptJump.active && hasOlderHistory, olderHistoryLoading, onOlderHistory,
            onOpenAgent.takeIf { agentConversation != null },
            canOpenAgent = { canOpenAgentConversation(sessionAgent, it) },
        ) { showAgentActivity = false }
    }
    val latestPromptIndex = remember(reasoningTimeline) { reasoningTimeline.indexOfLast { it.role == "You" } }
    val latestPrompt = reasoningTimeline.getOrNull(latestPromptIndex)
    val showWorkStatus = !historyLoading && selected.isNotBlank()
    val completedWork = latestPrompt?.takeIf { showWorkStatus && !busy && it.status != "inProgress" }
    val selectedDecisions = decisions.filter { selected.isNotBlank() && it.optString("thread_id") == selected }
    val handoffEnabled = connected && !busy && !stopping && selectedDecisions.isEmpty() && !historyLoading && !planResponding
    val queuedQuestions = remember(messages, sessionAgent, backendCapabilities.backend) {
        if (sessionAgent == CODEX_AGENT && backendCapabilities.backend == "codex") queuedQuestionCards(messages) else emptyList()
    }
    val agyInPlanMode = sessionCapabilities.replyAsPlan && agyModesSupported && agyMode?.current == "plan"
    val activePlan = remember(messages, busy, handledPlans, agyInPlanMode, sessionCapabilities.planMode, sessionCapabilities.sessionModes) {
        when {
            agyInPlanMode -> pendingAntigravityPlan(messages, busy, handledPlans, inPlanMode = true)
            sessionCapabilities.planMode && !sessionCapabilities.sessionModes -> pendingPlan(messages, busy, handledPlans)
            else -> null
        }
    }
    var showOpenCodeMode by remember(selected) { mutableStateOf(false) }
    LaunchedEffect(selected) {
        if (selected.isBlank()) {
            showSettings = false
            showModel = false
            showGoal = false
            val inOrchScope = latestCurrentPane == WorkspacePane.ORCHESTRATOR ||
                (latestCurrentPane == WorkspacePane.PREVIEW && previewOriginPane == WorkspacePane.ORCHESTRATOR)
            if (!inOrchScope) {
                showCheckpoints = false
                previewingCheckpointId = ""
            }
            showSessionSheet = false
            showOpenCodeMode = false
        }
    }
    val canSwitch = connected
    val canOperateSession = connected && !historyLoading
    val modeActionEnabled = canOperateSession && selected.isNotBlank() && selectedDecisions.isEmpty() && !modeChanging && !sessionStatusLoading && (!busy || modeUncertain)
    val agyModelCanChange = canOperateSession && selected.isNotBlank() && selectedDecisions.isEmpty() && !agyOptionsUncertain
    val agyOptionsCanChange = agyModelCanChange && !busy
    fun openSessionSheet(expandStatus: Boolean = false, resetNonce: Boolean = true) {
        dismissComposerFocus()
        sessionsOpen = false
        if (resetNonce) {
            expandSessionStatusOnOpen = expandStatus
            sessionDrawerOpenNonce += 1
        }
        showSessionSheet = true
        if (selected.isNotBlank() && sessionCapabilities.sessionStatus) {
            if (sessionStatus == null) onSessionStatus() else onSilentSessionStatus()
        }
        if (selected.isNotBlank() && usesSessionOptions && agyOptions.isEmpty()) onRefreshAgyOptions()
    }
    @Suppress("DEPRECATION")
    val lifecycleOwner = LocalLifecycleOwner.current
    var lifecycleStarted by remember(lifecycleOwner) {
        mutableStateOf(lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED))
    }
    DisposableEffect(lifecycleOwner) {
        val observer = LifecycleEventObserver { _, _ ->
            lifecycleStarted = lifecycleOwner.lifecycle.currentState.isAtLeast(Lifecycle.State.STARTED)
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose { lifecycleOwner.lifecycle.removeObserver(observer) }
    }
    val pollSessionStatus = lifecycleStarted && connected && selected.isNotBlank() && sessionCapabilities.sessionStatus
    val activeQuotaResetMs = soonestActiveQuotaResetMs(sessionStatus)
    var lastExpiredStatusPollMs by remember(selected, activeQuotaResetMs) { mutableLongStateOf(0L) }
    val latestSessionStatus by rememberUpdatedState(sessionStatus)
    val latestSilentSessionStatus by rememberUpdatedState(onSilentSessionStatus)
    LaunchedEffect(
        pollSessionStatus,
        selected,
        busy,
        showSessionSheet,
        usesSessionOptions,
        sessionStatus?.primaryLimit?.resetsAt,
        sessionStatus?.secondaryLimit?.resetsAt,
        sessionStatus?.primaryLimit?.usedPercent,
        sessionStatus?.secondaryLimit?.usedPercent,
    ) {
        if (!pollSessionStatus) return@LaunchedEffect
        while (true) {
            val nowMs = System.currentTimeMillis()
            val statusSnap = latestSessionStatus
            val delayMs = nextSessionStatusPollDelayMs(
                busy = busy,
                showSessionSheet = showSessionSheet,
                antigravity = usesSessionOptions,
                status = statusSnap,
                nowMs = nowMs,
                lastExpiredPollMs = lastExpiredStatusPollMs,
            )
            delay(delayMs)
            val afterMs = System.currentTimeMillis()
            val nextResetMs = soonestActiveQuotaResetMs(latestSessionStatus)
            if (nextResetMs != null && nextResetMs <= afterMs) {
                lastExpiredStatusPollMs = afterMs
            }
            latestSilentSessionStatus()
        }
    }
    val connectionStatus = when {
        reconnecting -> tr("Reconnecting…", "Đang kết nối lại…")
        connecting -> tr("Connecting…", "Đang kết nối…")
        !connected -> tr("Disconnected", "Đã ngắt kết nối")
        usingRelay -> tr("Connected · Relay", "Đã kết nối · Relay")
        else -> tr("Connected · SSH", "Đã kết nối · SSH")
    }
    val status = when {
        reconnecting || connecting || !connected -> connectionStatus
        historyLoading -> tr("Loading history…", "Đang tải lịch sử…")
        busy && executionPhase == ExecutionPhase.WAITING_SUBAGENTS ->
            if (effectiveSubagents <= 1) tr("Waiting for subagent…", "Đang chờ tác nhân phụ…")
            else tr("Waiting for $effectiveSubagents subagents…", "Đang chờ $effectiveSubagents tác nhân phụ…")
        busy && executionPhase == ExecutionPhase.WAITING_DECISION -> tr("Waiting for approval…", "Đang chờ duyệt…")
        busy -> tr("Working…", "Đang làm việc…")
        else -> connectionStatus
    }

    val sidebarProgress = remember { Animatable(if (sessionsOpen) 1f else 0f, visibilityThreshold = 0.0005f) }
    var draggingSidebar by remember { mutableStateOf(false) }
    val sessionDrawerProgress = remember { Animatable(if (showSessionSheet) 1f else 0f, visibilityThreshold = 0.0005f) }
    var draggingSessionDrawer by remember { mutableStateOf(false) }
    var containerWidthPx by remember { mutableFloatStateOf(0f) }
    val swipeGuard = remember { SidebarSwipeGuard() }
    var activeSettleJob by remember { mutableStateOf<Job?>(null) }
    var settledTarget by remember { mutableStateOf<Float?>(null) }
    var activeSessionDrawerSettleJob by remember { mutableStateOf<Job?>(null) }
    var settledSessionDrawerTarget by remember { mutableStateOf<Float?>(null) }
    val latestSessionsOpen by rememberUpdatedState(sessionsOpen)
    val latestSessionMenuOpen by rememberUpdatedState(showSessionSheet)
    val latestAgentConvOpen by rememberUpdatedState(openedAgent != null)
    val latestOpenSessions by rememberUpdatedState(::openSessions)
    val latestCloseSessions by rememberUpdatedState {
        dismissComposerFocus()
        sessionsOpen = false
    }
    val latestStartSessionMenuSwipe by rememberUpdatedState {
        expandSessionStatusOnOpen = false
        sessionDrawerOpenNonce += 1
    }
    val latestOpenSessionMenuFromSwipe by rememberUpdatedState { openSessionSheet(expandStatus = false, resetNonce = false) }
    val latestCloseSessionMenu by rememberUpdatedState {
        dismissComposerFocus()
        showSessionSheet = false
    }
    val latestDismissFocus by rememberUpdatedState(::dismissComposerFocus)
    val density = LocalDensity.current
    val flingThresholdPx = remember(density) { with(density) { 420.dp.toPx() } }
    val rightEdgeExclusionPx = remember(density) { with(density) { RIGHT_EDGE_BACK_EXCLUSION_DP.dp.toPx() } }
    val sidebarSpring = remember {
        spring<Float>(
            dampingRatio = Spring.DampingRatioNoBouncy,
            stiffness = Spring.StiffnessMediumLow,
        )
    }

    fun settleSidebar(target: Float, initialVelocity: Float = 0f) {
        activeSettleJob?.cancel()
        if (sidebarProgress.value == target && !sidebarProgress.isRunning) {
            activeSettleJob = null
            settledTarget = target
            return
        }
        settledTarget = target
        activeSettleJob = scope.launch(start = CoroutineStart.UNDISPATCHED) {
            sidebarProgress.animateTo(
                targetValue = target,
                animationSpec = sidebarSpring,
                initialVelocity = initialVelocity,
            )
        }
    }

    fun settleSessionDrawer(target: Float, initialVelocity: Float = 0f) {
        activeSessionDrawerSettleJob?.cancel()
        if (sessionDrawerProgress.value == target && !sessionDrawerProgress.isRunning) {
            activeSessionDrawerSettleJob = null
            settledSessionDrawerTarget = target
            return
        }
        settledSessionDrawerTarget = target
        activeSessionDrawerSettleJob = scope.launch(start = CoroutineStart.UNDISPATCHED) {
            sessionDrawerProgress.animateTo(
                targetValue = target,
                animationSpec = sidebarSpring,
                initialVelocity = initialVelocity,
            )
        }
    }

    LaunchedEffect(sessionsOpen) {
        if (!draggingSidebar) {
            val target = if (sessionsOpen) 1f else 0f
            if (settledTarget != target || (!sidebarProgress.isRunning && sidebarProgress.value != target)) {
                settleSidebar(target)
            }
        }
    }

    LaunchedEffect(showSessionSheet) {
        if (!draggingSessionDrawer) {
            val target = if (showSessionSheet) 1f else 0f
            if (settledSessionDrawerTarget != target || (!sessionDrawerProgress.isRunning && sessionDrawerProgress.value != target)) {
                settleSessionDrawer(target)
            }
        }
    }

    CompositionLocalProvider(LocalSidebarSwipeGuard provides swipeGuard) {
    Box(
        Modifier.fillMaxSize()
            .onSizeChanged { containerWidthPx = it.width.toFloat() }
            .pointerInput(Unit) {
                val touchSlop = viewConfiguration.touchSlop
                awaitEachGesture {
                    val down = awaitFirstDown(requireUnconsumed = false, pass = PointerEventPass.Initial)
                    swipeGuard.reset()
                    val pointerId = down.id
                    val downX = down.position.x
                    val widthPx = containerWidthPx
                    if (widthPx <= 0f) return@awaitEachGesture
                    val rightDrawerWidthPx = widthPx

                    var totalDx = 0f
                    var totalDy = 0f
                    var dragOffsetPx = 0f
                    var lockedDrawer = WorkspaceDrawer.NONE
                    var opening = false
                    var cancelled = false
                    var startProgress = 0f
                    var draggedProgress = 0f
                    val velocityTracker = VelocityTracker()
                    velocityTracker.addPosition(down.uptimeMillis, down.position)

                    try {
                        while (true) {
                            val event = awaitPointerEvent(PointerEventPass.Initial)
                            if (lockedDrawer == WorkspaceDrawer.NONE && event.changes.size > 1) break
                            val change = event.changes.firstOrNull { it.id == pointerId }
                            if (change == null) {
                                cancelled = true
                                break
                            }
                            if (!change.pressed) break

                            if (lockedDrawer == WorkspaceDrawer.NONE) {
                                if (change.isConsumed) break
                                val delta = change.positionChange()
                                totalDx += delta.x
                                totalDy += delta.y
                                velocityTracker.addPosition(change.uptimeMillis, change.position)

                                val absX = abs(totalDx)
                                val absY = abs(totalDy)
                                if (absY > touchSlop && absY >= absX) break
                                if (absX > touchSlop) {
                                    val activeDrawer = when {
                                        latestSessionsOpen -> WorkspaceDrawer.SESSIONS
                                        latestSessionMenuOpen -> WorkspaceDrawer.SESSION_MENU
                                        else -> WorkspaceDrawer.NONE
                                    }
                                    if (activeDrawer == WorkspaceDrawer.NONE && (latestCurrentPane == WorkspacePane.PREVIEW || latestAgentConvOpen)) {
                                        break
                                    }
                                    if (activeDrawer != WorkspaceDrawer.SESSION_MENU && swipeGuard.shouldYield(totalDx)) {
                                        break
                                    }
                                    val resolved = resolveWorkspaceSwipeDrawer(
                                        activeDrawer = activeDrawer,
                                        totalDx = totalDx,
                                        totalDy = totalDy,
                                        touchSlop = touchSlop,
                                        downX = downX,
                                        widthPx = widthPx,
                                        rightEdgeExclusionPx = rightEdgeExclusionPx,
                                        allowSessionMenu = latestCurrentPane == WorkspacePane.CHAT && !latestAgentConvOpen,
                                    ) ?: break
                                    lockedDrawer = resolved.first
                                    opening = resolved.second
                                    dragOffsetPx = sidebarSwipeInitialDragOffset(totalDx, touchSlop)
                                    latestDismissFocus()
                                    change.consume()
                                    if (lockedDrawer == WorkspaceDrawer.SESSIONS) {
                                        draggingSidebar = true
                                        activeSettleJob?.cancel()
                                        activeSettleJob = null
                                        settledTarget = null
                                        startProgress = sidebarProgress.value
                                        draggedProgress = (startProgress + dragOffsetPx / widthPx).coerceIn(0f, 1f)
                                        val initialNext = draggedProgress
                                        scope.launch(start = CoroutineStart.UNDISPATCHED) {
                                            sidebarProgress.snapTo(initialNext)
                                        }
                                    } else {
                                        if (opening) {
                                            latestStartSessionMenuSwipe()
                                        }
                                        draggingSessionDrawer = true
                                        activeSessionDrawerSettleJob?.cancel()
                                        activeSessionDrawerSettleJob = null
                                        settledSessionDrawerTarget = null
                                        startProgress = sessionDrawerProgress.value
                                        draggedProgress = (startProgress - dragOffsetPx / rightDrawerWidthPx).coerceIn(0f, 1f)
                                        val initialNext = draggedProgress
                                        scope.launch(start = CoroutineStart.UNDISPATCHED) {
                                            sessionDrawerProgress.snapTo(initialNext)
                                        }
                                    }
                                }
                            } else {
                                if (change.isConsumed) {
                                    cancelled = true
                                    break
                                }
                                val delta = change.positionChange()
                                dragOffsetPx += delta.x
                                velocityTracker.addPosition(change.uptimeMillis, change.position)
                                change.consume()
                                if (lockedDrawer == WorkspaceDrawer.SESSIONS) {
                                    draggedProgress = (startProgress + dragOffsetPx / widthPx).coerceIn(0f, 1f)
                                    val next = draggedProgress
                                    scope.launch(start = CoroutineStart.UNDISPATCHED) {
                                        sidebarProgress.snapTo(next)
                                    }
                                } else {
                                    draggedProgress = (startProgress - dragOffsetPx / rightDrawerWidthPx).coerceIn(0f, 1f)
                                    val next = draggedProgress
                                    scope.launch(start = CoroutineStart.UNDISPATCHED) {
                                        sessionDrawerProgress.snapTo(next)
                                    }
                                }
                            }
                        }
                    } catch (e: CancellationException) {
                        cancelled = true
                        throw e
                    } finally {
                        if (lockedDrawer == WorkspaceDrawer.SESSIONS) {
                            val vx = velocityTracker.calculateVelocity().x
                            val commit = !cancelled && shouldCommitSidebarSwipe(
                                opening = opening,
                                progress = draggedProgress,
                                velocityPxPerSec = vx,
                                flingThresholdPxPerSec = flingThresholdPx,
                            )
                            val targetOpen = when {
                                opening && commit -> true
                                !opening && commit -> false
                                else -> latestSessionsOpen
                            }
                            draggingSidebar = false
                            settleSidebar(
                                target = if (targetOpen) 1f else 0f,
                                initialVelocity = if (cancelled) 0f else sidebarSettleVelocity(vx, widthPx),
                            )
                            if (opening && commit) {
                                latestOpenSessions()
                            } else if (!opening && commit) {
                                latestCloseSessions()
                            }
                        } else if (lockedDrawer == WorkspaceDrawer.SESSION_MENU) {
                            val vx = velocityTracker.calculateVelocity().x
                            val commit = !cancelled && shouldCommitRightDrawerSwipe(
                                opening = opening,
                                progress = draggedProgress,
                                velocityPxPerSec = vx,
                                flingThresholdPxPerSec = flingThresholdPx,
                            )
                            val targetOpen = when {
                                opening && commit -> true
                                !opening && commit -> false
                                else -> latestSessionMenuOpen
                            }
                            draggingSessionDrawer = false
                            settleSessionDrawer(
                                target = if (targetOpen) 1f else 0f,
                                initialVelocity = if (cancelled) 0f else sidebarSettleVelocity(-vx, rightDrawerWidthPx),
                            )
                            if (opening && commit) {
                                latestOpenSessionMenuFromSwipe()
                            } else if (!opening && commit) {
                                latestCloseSessionMenu()
                            }
                        }
                    }
                }
            },
    ) {
        Column(Modifier.fillMaxSize().safeDrawingPadding().imePadding()) {
            val inOrchPreview = previewOriginPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.previewTunnel && activeOrchRunNow != null
            val inChatPreview = sessionCapabilities.previewTunnel && selected.isNotBlank()
            if (currentPane == WorkspacePane.PREVIEW && (inOrchPreview || inChatPreview)) {
                val previewWorkspace = if (inOrchPreview) {
                    activeOrchRunNow!!.worktreePath.ifBlank { activeOrchRunNow.workspace }
                } else activeWorkspace
                val canAskStartInPreview = if (inOrchPreview) {
                    connected && activeOrchRunNow!!.isTerminal && !orchestratorWorkspace.runActionBusy
                } else {
                    connected && !busy && !stopping && !steerSending &&
                        !modeChanging && !permissionsWorking && !planResponding && !attachmentWorking &&
                        !historyLoading && selectedDecisions.isEmpty() &&
                        (!usesSessionOptions || !(agyOptionsUncertain || agyModeRestoreRequired || (sessionCapabilities.sessionModes && agyOptionsLoading)))
                }
                PreviewStudioPane(
                    connected = connected,
                    targets = previewBindings.targets,
                    targetsLoading = previewBindings.targetsLoading,
                    targetsError = previewBindings.targetsError,
                    activeTunnel = previewBindings.activeTunnel,
                    tunnelConnecting = previewBindings.tunnelConnecting,
                    tunnelError = previewBindings.tunnelError,
                    annotationSending = previewBindings.annotationSending,
                    annotationError = previewBindings.annotationError,
                    codeUpdated = previewBindings.codeUpdated,
                    workspace = previewWorkspace,
                    canAskAgentToStart = canAskStartInPreview,
                    onRefreshTargets = previewBindings.onRefreshTargets,
                    onSelectTarget = previewBindings.onOpenTarget,
                    onRegisterPort = previewBindings.onRegisterPort,
                    onUnregisterTarget = previewBindings.onUnregisterTarget,
                    onCloseTunnel = previewBindings.onCloseTunnel,
                    onMarkReloaded = previewBindings.onMarkReloaded,
                    onAskAgentToStartApp = {
                        val sent = previewBindings.onAskAgentToStartApp()
                        if (sent) currentPane = previewOriginPane
                        sent
                    },
                    sessionError = error,
                    onClearAnnotationError = previewBindings.onClearAnnotationError,
                    onSendAnnotation = previewBindings.onSendAnnotation,
                    onBackToChat = { currentPane = previewOriginPane },
                )
            } else if (currentPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.orchestratorRuns) {
                WorkspaceOrchestratorPaneHost(
                    orchestratorWorkspace = orchestratorWorkspace,
                    connected = connected,
                    decisions = decisions,
                    answeringDecisionIds = answeringDecisionIds,
                    previewTunnelSupported = backendCapabilities.previewTunnel,
                    checkpointsSupported = backendCapabilities.checkpoints,
                    checkpointsCount = checkpoints.size,
                    checkpointRestoring = checkpointRestoring,
                    restoredBanner = restoredBanner,
                    previewTargets = previewBindings.targets,
                    activePreviewTunnel = previewBindings.activeTunnel,
                    previewCodeUpdated = previewBindings.codeUpdated,
                    previewAutoSuggest = previewBindings.autoSuggest,
                    previewDismissedPorts = previewBindings.dismissedPorts,
                    onAnswerDecision = onAnswer,
                    onOpenSessions = ::openSessions,
                    onOpenConfig = { openAgentsOrchestrator(tab = 1) },
                    onBackToSourceChat = { sourceId ->
                        if (sourceId.isNotBlank()) {
                            previewOriginPane = WorkspacePane.CHAT
                            currentPane = WorkspacePane.CHAT
                            if (selected != sourceId) onSelect(sourceId)
                        }
                    },
                    onOpenFile = ::openRemoteFile,
                    onOpenPreviewPane = {
                        dismissComposerFocus()
                        previewOriginPane = WorkspacePane.ORCHESTRATOR
                        currentPane = WorkspacePane.PREVIEW
                    },
                    onOpenPreviewRoute = { target, path ->
                        dismissComposerFocus()
                        previewOriginPane = WorkspacePane.ORCHESTRATOR
                        currentPane = WorkspacePane.PREVIEW
                        previewBindings.openRoute(target, path)
                    },
                    onOpenLocalPreviewUrl = { link ->
                        dismissComposerFocus()
                        previewOriginPane = WorkspacePane.ORCHESTRATOR
                        currentPane = WorkspacePane.PREVIEW
                        previewBindings.onOpenLocalUrl(link)
                    },
                    onRefreshPreviewTargets = previewBindings.onRefreshTargets,
                    onClosePreviewTunnel = previewBindings.onCloseTunnel,
                    onDismissPreviewSuggestion = previewBindings.onDismissSuggestion,
                    onMarkPreviewReloaded = previewBindings.onMarkReloaded,
                    onOpenCheckpoints = {
                        showCheckpoints = true
                        onRefreshCheckpoints()
                    },
                    onUndoRestore = { safetyId ->
                        previewingCheckpointId = safetyId
                        onPreviewCheckpoint(safetyId)
                    },
                    onDismissRestoredBanner = onDismissRestoredBanner,
                )
            } else {
            // Compact centered chat header (52–56dp high, AGENTS.md compliant).
            val openSessionsDesc = tr("Open sessions", "Mở danh sách phiên")
            val openSessionStatusDesc = tr("Open session status", "Mở trạng thái phiên")
            val connectionMenuDesc = tr("Connection menu", "Menu kết nối")
            Row(
                Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 8.dp, vertical = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                ModexHeaderCircleButton(
                    icon = ChatIcon.Back,
                    description = openSessionsDesc,
                    onClick = ::openSessions,
                )
                Column(
                    Modifier.weight(1f)
                        .padding(horizontal = 8.dp)
                        .clip(RoundedCornerShape(8.dp))
                        .clickable(enabled = selected.isNotBlank()) { openSessionSheet(expandStatus = true) }
                        .semantics { if (sessionCapabilities.sessionStatus && selected.isNotBlank()) contentDescription = openSessionStatusDesc },
                    horizontalAlignment = Alignment.CenterHorizontally,
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        if (activeDraftThread.isNotBlank()) AgentLogo(activeHeaderAgent, size = 16.dp)
                        Text(
                            if (activeDraftThread.isBlank()) "modex" else titles[activeDraftThread] ?: tr("Conversation", "Cuộc trò chuyện"),
                            style = MaterialTheme.typography.titleMedium,
                            fontWeight = FontWeight.SemiBold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                    val subtitle = buildList {
                        if (activeProjectName.isNotBlank()) add(activeProjectName)
                        else if (onHome != null && host.isNotBlank()) add(host)
                        if (!connected || connecting || reconnecting || historyLoading || busy) add(status)
                    }.joinToString(" · ").ifBlank { if (onHome != null) "$host · $agentLabel" else agentLabel }
                    Text(
                        subtitle,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall,
                        color = when {
                            connected -> palette.subtext
                            connecting || reconnecting -> palette.accent
                            else -> palette.danger
                        },
                    )
                    if (sessionCapabilities.sessionStatus && selected.isNotBlank() && (sessionStatus?.contextTokens != null || sessionStatus?.primaryLimit != null)) {
                        Text(
                            headerStatusSummary(sessionStatus),
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.accent,
                        )
                    }
                }
                ModexHeaderCircleButton(
                    icon = ChatIcon.More,
                    description = connectionMenuDesc,
                    onClick = { openSessionSheet(expandStatus = false) },
                )
            }
            HorizontalDivider(color = palette.hairline)
            if (error.isNotBlank()) Surface(color = MaterialTheme.colorScheme.errorContainer, shape = RoundedCornerShape(10.dp), modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp)) {
                Column(Modifier.padding(12.dp)) {
                    SelectionContainer { Text(error, style = MaterialTheme.typography.bodySmall) }
                    if (!connected && !connecting && !reconnecting && onReconnect != null) TextButton(onClick = onReconnect) { Text(tr("Reconnect", "Kết nối lại")) }
                    if (sessionCapabilities.takeover && takeoverSession.isNotBlank()) TextButton(onClick = { showTakeover = true }, enabled = connected && !historyLoading) { Text(tr("Take over on phone", "Tiếp quản trên điện thoại")) }
                }
            }
            val isAntigravitySession = usesSessionOptions || sessionAgent == ANTIGRAVITY_AGENT
            val showUsageWarning = sessionCapabilities.sessionStatus && usageWarning.isNotBlank() && selected.isNotBlank() &&
                if (isAntigravitySession) usageWarning.startsWith("Antigravity") else !usageWarning.startsWith("Antigravity")
            if (showUsageWarning) {
                Surface(
                    onClick = { openSessionSheet(expandStatus = true) },
                    color = palette.mantle,
                    shape = RoundedCornerShape(10.dp),
                    modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
                ) {
                    Text(usageWarning, Modifier.padding(12.dp), color = palette.danger, style = MaterialTheme.typography.bodyMedium)
                }
            }
            if (connected && (hostReloadBindings.state.status?.draining == true || hostReloadBindings.state.status?.committing == true)) {
                HostReloadBanner(
                    state = hostReloadBindings.state,
                    onManage = onConnection,
                    onCancelReload = hostReloadBindings.onCancel,
                )
            }
            if (historyLoading || connecting || reconnecting) LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.surface)

            val recentAssistantPreviewLinks = remember(messages) { latestAssistantPreviewLinks(messages) }
            val previewSuggestion = remember(
                previewBindings.targets,
                previewBindings.activeTunnel,
                previewBindings.dismissedPorts,
                recentAssistantPreviewLinks,
            ) {
                resolveAutoPreviewSuggestion(
                    targets = previewBindings.targets,
                    activeTunnel = previewBindings.activeTunnel,
                    dismissedPorts = previewBindings.dismissedPorts,
                    recentLinks = recentAssistantPreviewLinks,
                )
            }
            val hasCheckpointBanner = restoredBanner != null && sessionCapabilities.checkpoints && selected.isNotBlank()
            val hasPreviewBar = previewBindings.activeTunnel != null && sessionCapabilities.previewTunnel && selected.isNotBlank()
            val hasPreviewSuggestion = previewBindings.autoSuggest && !hasPreviewBar && previewSuggestion != null &&
                sessionCapabilities.previewTunnel && selected.isNotBlank() && connected
            val effectiveCheckpointSlot: (@Composable () -> Unit)? = if (hasCheckpointBanner || hasPreviewBar || hasPreviewSuggestion) {
                {
                    Column(Modifier.fillMaxWidth()) {
                        if (hasPreviewBar) {
                            PreviewActiveBar(
                                tunnel = previewBindings.activeTunnel!!,
                                codeUpdated = previewBindings.codeUpdated,
                                onOpen = {
                                    dismissComposerFocus()
                                    if (previewBindings.codeUpdated) previewBindings.onMarkReloaded()
                                    previewOriginPane = WorkspacePane.CHAT
                                    currentPane = WorkspacePane.PREVIEW
                                },
                                onClose = previewBindings.onCloseTunnel,
                            )
                        } else if (hasPreviewSuggestion) {
                            val suggestion = previewSuggestion!!
                            PreviewReadyCard(
                                suggestion = suggestion,
                                onOpen = {
                                    dismissComposerFocus()
                                    previewOriginPane = WorkspacePane.CHAT
                                    currentPane = WorkspacePane.PREVIEW
                                    previewBindings.openRoute(suggestion.target, suggestion.initialPath)
                                },
                                onDismiss = { previewBindings.onDismissSuggestion(suggestion.target.port) },
                            )
                        }
                        restoredBanner?.takeIf { sessionCapabilities.checkpoints && selected.isNotBlank() }?.let { banner ->
                            CheckpointRestoredBanner(
                                banner = banner,
                                canUndo = connected && !busy && selectedDecisions.isEmpty() && !checkpointRestoring && !historyLoading,
                                onUndo = { safetyId ->
                                    previewingCheckpointId = safetyId
                                    onPreviewCheckpoint(safetyId)
                                },
                                onDismiss = onDismissRestoredBanner,
                            )
                        }
                    }
                }
            } else null
            when (currentPane) {
                WorkspacePane.CHAT, WorkspacePane.PREVIEW, WorkspacePane.ORCHESTRATOR -> {
                    ChatPane(
                        modifier = Modifier.weight(1f).fillMaxWidth(),
                        selected = selected,
                        activeDraftThread = activeDraftThread,
                        connected = connected,
                        canSwitch = canOperateSession,
                        historyLoading = historyLoading,
                        olderHistoryLoading = olderHistoryLoading,
                        hasOlderHistory = chatHasOlderHistory,
                        error = error,
                        busy = busy,
                        stopping = stopping,
                        steerSending = steerSending,
                        activeTurnId = activeTurnId,
                        agentLabel = agentLabel,
                        activeWorkspace = activeWorkspace,
                        displayItems = chatDisplayItems,
                        completedWork = completedWork,
                        selectedDecisions = selectedDecisions,
                        queuedQuestions = queuedQuestions,
                        answeringDecisionIds = answeringDecisionIds,
                        activePlan = activePlan,
                        planResponding = planResponding,
                        replyAsPlan = sessionCapabilities.replyAsPlan,
                        loadAttachment = loadAttachment,
                        onOlderHistory = onOlderHistory,
                        onPreview = { preview = it },
                        onOpenFile = ::openRemoteFile,
                        onEditPrompt = { text ->
                            if (prompt.isNotBlank() && prompt != text) editing = text else applyEdit(text)
                        },
                        onAnswer = onAnswer,
                        onPlanAction = onPlanAction,
                        onNewChat = { openNewChat() },
                        onDismissFocus = ::dismissComposerFocus,
                        checkpointSlot = effectiveCheckpointSlot,
                        promptJump = promptJump,
                        onOpenLocalPreviewUrl = if (sessionCapabilities.previewTunnel && connected && selected.isNotBlank()) {
                            { link ->
                                dismissComposerFocus()
                                previewOriginPane = WorkspacePane.CHAT
                                currentPane = WorkspacePane.PREVIEW
                                previewBindings.onOpenLocalUrl(link)
                            }
                        } else null,
                        onForkFromMessage = if (
                            sessionCapabilities.sessionLifecycle &&
                            selected.isNotBlank() &&
                            !archived &&
                            selected !in actionThreads &&
                            selectedDecisions.isEmpty()
                        ) {
                            { messageId -> onForkFromMessage(selected, messageId) }
                        } else null,
                        orchestratorHandoffEnabled = handoffEnabled,
                        onRunPlanWithOrchestrator = if (backendCapabilities.orchestratorRuns && selected.isNotBlank()) {
                            { planEntry ->
                                if (handoffEnabled) {
                                    dismissComposerFocus()
                                    orchestratorWorkspace.onClearRunError()
                                    val firstLine = planEntry.text.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty().take(160)
                                    val goalDefault = firstLine.ifBlank { titles[selected].orEmpty() }
                                    handoffSheetArgs = goalDefault to planEntry.text.trim()
                                    if (agentOrchestratorBindings.orchestratorConfig == null && !agentOrchestratorBindings.orchestratorLoading) agentOrchestratorBindings.onRefreshOrchestratorConfig()
                                }
                            }
                        } else null,
                        diffDisplayMode = diffDisplayMode,
                    )
                }
            }

            val running = busy && showWorkStatus
            val activeWork = latestPrompt?.takeIf { running && (it.status == "inProgress" || (activeTurnId.isNotBlank() && it.turnId == activeTurnId)) }
            val workAction = when {
                running && stopping -> tr("Stopping", "Đang dừng")
                running && executionPhase == ExecutionPhase.WAITING_SUBAGENTS ->
                    if (effectiveSubagents <= 1) tr("Waiting for subagent", "Đang chờ tác nhân phụ")
                    else tr("Waiting for $effectiveSubagents subagents", "Đang chờ $effectiveSubagents tác nhân phụ")
                running && executionPhase == ExecutionPhase.WAITING_DECISION -> tr("Waiting for approval", "Đang chờ duyệt")
                running -> {
                    val reasoning = if (activeWork != null) {
                        reasoningTimeline.drop(latestPromptIndex + 1).lastOrNull { it.role == "reasoning" }
                    } else {
                        activeTurnId.takeIf(String::isNotBlank)?.let { turnId ->
                            reasoningTimeline.lastOrNull { it.role == "reasoning" && it.turnId == turnId }
                        } ?: reasoningTimeline.lastOrNull {
                            it.role == "reasoning" && it.status == "inProgress" && (activeTurnId.isBlank() || it.turnId.isBlank() || it.turnId == activeTurnId)
                        }
                    }
                    val workingFallback = tr("Working", "Đang làm việc")
                    reasoning?.let { reasoningLabel(it.summaryParts.lastOrNull { part -> part.isNotBlank() }.orEmpty().ifBlank { it.text }) }
                        .orEmpty().ifBlank { workingFallback }
                }
                else -> null
            }
            val work = when {
                running -> {
                    val promptWork = activeWork?.let { promptEntry ->
                        reasoningTimeline.firstOrNull { it.role == "You" && it.turnId == promptEntry.turnId && it.startedAtMs != null } ?: promptEntry
                    }
                    val resolvedStart = activeTurnStartedAtMs ?: promptWork?.startedAtMs
                    (promptWork ?: ChatEntry(id = activeTurnId.ifBlank { "active-$selected" }, role = "You", status = "inProgress", turnId = activeTurnId))
                        .copy(status = "inProgress", startedAtMs = resolvedStart)
                }
                else -> completedWork
            }

            val codexModelLabel = models.firstOrNull { it.model == sessionModel }?.name?.ifBlank { null } ?: sessionModel
            val codexEffortLabel = effortDisplayLabel(sessionEffort.ifBlank { defaultEffort(sessionModel) }, lang = appLang)
            val agySecondaryLabel = antigravitySecondaryModelLabel(agyOptions, agyDisplayedModelId, appLang)
            val defaultModelLabel = tr("Default model", "Mô hình mặc định")
            val modelFallbackLabel = tr("Model", "Mô hình")

            PromptComposer(
                prompt = prompt,
                onChange = { text, added -> updatePrompt(text, added) },
                busy = busy,
                model = if (usesOptionsModel) listOfNotNull(agyModelLabel.ifBlank { defaultModelLabel }, agySecondaryLabel.takeIf { it.isNotBlank() }).joinToString(" · ")
                else listOfNotNull(codexModelLabel.ifBlank { modelFallbackLabel }, codexEffortLabel.takeIf { it.isNotBlank() }).joinToString(" · "),
                modelEnabled = connected && selected.isNotBlank() && (!usesOptionsModel || sessionCapabilities.sessionOptions),
                onModel = ::openModel,
                enabled = connected && !historyLoading && selected.isNotBlank() && (!busy || (activeTurnId.isNotBlank() && !stopping && sessionCapabilities.steer)) &&
                    !waitingToSendFiles && agyAttachmentWarning.isEmpty() &&
                    !steerSending && !attachmentWorking && !modeChanging && !permissionsWorking && !planResponding &&
                    (!usesSessionOptions || !(agyOptionsUncertain || agyModeRestoreRequired || (agyModesSupported && agyOptionsLoading))),
                attachments = if (attachmentsVisible) attachments else emptyList(),
                attachmentWorking = attachmentsEnabled && attachmentWorking,
                attachmentProgress = attachmentProgress,
                attachmentError = agyAttachmentWarning.ifEmpty { if (attachmentsVisible) attachmentError else "" },
                showDismissAttachmentError = agyAttachmentWarning.isEmpty(),
                onClearAttachmentError = onClearAttachmentError,
                sendOriginalMedia = sendOriginalMedia,
                onToggleSendOriginalMedia = onToggleSendOriginalMedia,
                attachEnabled = attachmentsEnabled && connected && selected.isNotBlank() && !steerSending && !attachmentWorking,
                removeEnabled = connected && selected.isNotBlank() && !steerSending && !attachmentWorking,
                onPhotos = onPhotos,
                onPhoneFiles = onPhoneFiles,
                onRemoteFiles = onRemoteFiles,
                onPasteImages = onPasteImages,
                onRemove = onRemoveAttachment,
                loadAttachment = loadAttachment,
                onPreview = { preview = it },
                modelBrand = if (usesOptionsModel) modelBrand(agyDisplayedModelId, agyModelLabel)
                else modelBrand(sessionModel, models.firstOrNull { it.model == sessionModel }?.name.orEmpty()),
                modelColor = reasoningColor(if (usesOptionsModel) agyThinking?.current.orEmpty() else sessionEffort.ifBlank { defaultEffort(sessionModel) }, palette, syntax),
                focus = focus,
                steerSending = steerSending,
                stopping = stopping,
                stopEnabled = connected && !historyLoading && busy,
                onStop = onStop,
                nativeCommands = nativeCommands,
                commandsLoading = commandsLoading,
                commandsStatus = commandsStatus,
                onRefreshCommands = onRefreshCommands,
                commandsAvailable = sessionCapabilities.supportsCommands,
                commandsEnabled = sessionCapabilities.supportsCommands && connected && selected.isNotBlank() && !historyLoading,
                draftKey = activeDraftThread,
                referenceCatalog = referenceCatalog,
                referencesLoading = referencesLoading,
                referenceStatus = referenceStatus,
                referencesAvailable = sessionCapabilities.references,
                referenceEnabled = sessionCapabilities.references && connected && selected.isNotBlank() && !historyLoading,
                chosenReferences = if (sessionCapabilities.references) chosenReferences else emptyList(),
                onRefreshReferences = onRefreshReferences,
                workspaceFilesAvailable = sessionCapabilities.workspaceFiles && activeWorkspace.isNotBlank() && attachmentsEnabled,
                workspaceFiles = workspaceFiles,
                workspaceFilesLoading = workspaceFilesLoading,
                workspaceFilesStatus = workspaceFilesStatus,
                onQueryWorkspaceFiles = onQueryWorkspaceFiles,
                onAttachWorkspaceFile = onAttachWorkspaceFile,
                suggestionsEnabled = !sessionsOpen,
                mode = if (usesSessionOptions) agyMode?.current.orEmpty() else sessionStatus?.mode.orEmpty(),
                modeChanging = modeChanging,
                modeUncertain = modeUncertain,
                showMode = !usesSessionOptions && !usesNamedModes && sessionCapabilities.planMode,
                modeEnabled = sessionCapabilities.planMode && modeActionEnabled,
                agyModeControl = when {
                    showAgyModeControl -> ({
                        AntigravityModeButton(agyMode, agyOptionsLoading, agyModeChanging, agyModeNeedsAttention, connected) {
                            keyboard?.hide()
                            showAgyMode = true
                        }
                    })
                    usesNamedModes && selected.isNotBlank() -> ({
                        val activeModeId = sessionStatus?.mode.orEmpty()
                        val label = when {
                            modeChanging -> tr("Changing agent…", "Đang đổi tác nhân…")
                            modeUncertain -> tr("Agent unknown · Refresh", "Chưa rõ tác nhân · Làm mới")
                            activeModeId.isBlank() && sessionStatus?.availableModes.isNullOrEmpty() -> tr("Agent", "Tác nhân")
                            else -> primaryAgentLabel(sessionStatus, activeModeId)
                        }
                        val available = modeActionEnabled && !modeChanging
                        val modeInteraction = remember { MutableInteractionSource() }
                        val modePressed by modeInteraction.collectModexPressedAsState(available)
                        val modeStateDesc = when {
                            modeChanging -> tr("Changing primary agent", "Đang đổi tác nhân chính")
                            modeUncertain -> tr("Primary agent unknown", "Chưa rõ tác nhân chính")
                            activeModeId.isNotBlank() -> tr("Primary agent $label", "Tác nhân chính $label")
                            else -> tr("Primary agent unavailable", "Tác nhân chính không khả dụng")
                        }
                        Row(
                            Modifier.sizeIn(minWidth = 48.dp, minHeight = 48.dp)
                                .clickable(
                                    interactionSource = modeInteraction, indication = null, enabled = available, role = Role.Button,
                                    onClick = {
                                        if (modeUncertain) {
                                            onSessionStatus()
                                        } else {
                                            keyboard?.hide()
                                            if (sessionStatus == null || sessionStatus.availableModes.isEmpty()) {
                                                onSessionStatus()
                                            }
                                            showOpenCodeMode = true
                                        }
                                    },
                                )
                                .alpha(if (modePressed && available) 0.52f else 1f)
                                .padding(horizontal = 8.dp)
                                .semantics { stateDescription = modeStateDesc },
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(4.dp),
                        ) {
                            if (modeChanging) CircularProgressIndicator(Modifier.size(12.dp), strokeWidth = 1.5.dp, color = palette.subtext)
                            Text(
                                label,
                                style = MaterialTheme.typography.labelSmall,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                                color = when {
                                    !available -> palette.subtext
                                    modeUncertain -> palette.danger
                                    activeModeId == "plan" -> palette.planAccent
                                    else -> palette.accent
                                },
                            )
                        }
                    })
                    else -> null
                },
                onMode = onSessionMode,
                onModeRefresh = onSessionStatus,
                work = work,
                workAction = workAction,
                agentCount = agents.takeIf { showAgentActivityButton(sessionCapabilities, it) }?.count { it.status in setOf("running", "pendingInit") },
                onAgentActivity = { keyboard?.hide(); showAgentActivity = true },
                agentLabel = agentLabel,
            ) { liveText ->
                val activeRefs = if (!sessionCapabilities.references) emptyList() else referencesInText(liveText, chosenReferences)
                onSend(
                    liveText,
                    if (!sessionCapabilities.turnModelOverride) "" else sessionModel,
                    if (!sessionCapabilities.turnModelOverride) "" else sessionEffort.ifBlank { defaultEffort(sessionModel) },
                    activeRefs,
                )
            }
            }
        }

        val sidebarRendered by remember {
            derivedStateOf { sessionsOpen || draggingSidebar || sidebarProgress.value > 0.001f }
        }
        if (sidebarRendered) {
            Box(
                Modifier.fillMaxSize()
                    .drawBehind {
                        val alpha = (0.36f * sidebarProgress.value).coerceIn(0f, 0.36f)
                        if (alpha > 0f) drawRect(Color.Black.copy(alpha = alpha))
                    },
            )
            Box(
                Modifier.fillMaxSize()
                    .graphicsLayer {
                        val width = containerWidthPx
                        translationX = if (width > 0f) -((1f - sidebarProgress.value) * width) else 0f
                    },
            ) {
                SessionsScreen(
                    host = host,
                    status = connectionStatus,
                    connected = connected,
                    canSwitch = canSwitch,
                    selected = selected,
                    threads = threads,
                    titles = titles,
                    runningThreads = runningThreads,
                    actionThreads = actionThreads,
                    decisions = decisions,
                    archived = archived,
                    onArchived = onArchived,
                    hasMore = hasMore,
                    error = error,
                    threadListLoading = threadListLoading,
                    threadListStatus = threadListStatus,
                    threadWorkspaces = threadWorkspaces,
                    threadAgents = threadAgents,
                    chatAgents = chatAgents,
                    registeredProjects = registeredProjects,
                    projectMembership = projectMembership,
                    projectStatus = projectStatus,
                    backendCapabilities = backendCapabilities,
                    attachmentWorking = attachmentWorking,
                    search = search,
                    onSearch = { search = it },
                    agentFilter = agentFilter,
                    onAgentFilter = { agentFilter = it },
                    expandedProjects = activeExpandedProjects,
                    onToggleProject = { path ->
                        if (onToggleProjectExpanded != null) onToggleProjectExpanded(path)
                        else localExpandedProjects = ArrayList(toggleExpandedProject(localExpandedProjects, path))
                    },
                    onSelect = { id ->
                        dismissComposerFocus()
                        currentPane = WorkspacePane.CHAT
                        sessionsOpen = false
                        onSelect(id)
                    },
                    onRefresh = onRefresh,
                    onMore = onMore,
                    onNewChat = ::openNewChat,
                    onNewProject = onNewProject,
                    actionProjects = actionProjects,
                    onDeleteProject = { deletingProject = it },
                    onSessionAction = ::sessionAction,
                    onHome = onHome,
                    onConnection = onConnection,
                    onAppSettings = onAppSettings,
                    connecting = connecting,
                    onDisconnect = onDisconnect,
                    onClose = {
                        dismissComposerFocus()
                        sessionsOpen = false
                    },
                    backEnabled = sessionsOpen,
                    orchestratorRuns = orchestratorWorkspace.runs,
                    activeOrchestratorRunId = orchestratorWorkspace.activeRunId,
                    viewingOrchestratorPane = currentPane == WorkspacePane.ORCHESTRATOR,
                    hiddenThreadIds = orchestratorWorkspace.hiddenStepThreadIds,
                    onOpenOrchestratorRun = { runId ->
                        dismissComposerFocus()
                        sessionsOpen = false
                        currentPane = WorkspacePane.ORCHESTRATOR
                        orchestratorWorkspace.onOpenRun(runId)
                    },
                )
            }
        }

        val sessionDrawerRendered by remember {
            derivedStateOf { showSessionSheet || draggingSessionDrawer || sessionDrawerProgress.value > 0.001f }
        }
        if (sessionDrawerRendered) {
            val defaultModelShortLabel = tr("Default", "Mặc định")
            val activeRunForThread = remember(orchestratorWorkspace.runs, selected) {
                activeOrchestratorRunForThread(orchestratorWorkspace.runs, selected)
            }
            val (agySheetModelLabel, agySheetEffortLabel) = remember(
                agyOptions,
                agyDisplayedModelId,
                agyModelLabel,
                defaultModelShortLabel,
                appLang,
            ) {
                antigravitySheetModelAndEffortLabels(agyOptions, agyDisplayedModelId, agyModelLabel, defaultModelShortLabel, appLang)
            }
            Box(
                Modifier.fillMaxSize()
                    .drawBehind {
                        val alpha = (0.36f * sessionDrawerProgress.value).coerceIn(0f, 0.36f)
                        if (alpha > 0f) drawRect(Color.Black.copy(alpha = alpha))
                    },
            )
            Box(
                Modifier.fillMaxSize()
                    .graphicsLayer {
                        val width = containerWidthPx
                        translationX = if (width > 0f) (1f - sessionDrawerProgress.value) * width else 0f
                    }
                    .pointerInput(Unit) { detectTapGestures {} },
            ) {
                SessionConfigDrawer(
                            agentId = sessionAgent,
                            agentLabel = agentLabel,
                            host = host,
                            connected = connected,
                            connecting = connecting,
                            selected = selected,
                            modelLabel = if (usesOptionsModel) agySheetModelLabel else (models.firstOrNull { it.model == sessionModel }?.name?.ifBlank { null } ?: sessionModel),
                            effortLabel = if (usesOptionsModel) agySheetEffortLabel else effortDisplayLabel(sessionEffort.ifBlank { defaultEffort(sessionModel) }, lang = appLang),
                            modelEnabled = connected && selected.isNotBlank() && (!usesOptionsModel || sessionCapabilities.sessionOptions),
                            onOpenModel = ::openModel,
                            antigravity = usesSessionOptions,
                            agyMode = agyMode,
                            agyPendingMode = agyPendingMode,
                            agyOptionsLoading = agyOptionsLoading,
                            agyOptionsError = agyOptionsError,
                            agyOptionsUncertain = agyOptionsUncertain,
                            agyModeRestoreRequired = agyModeRestoreRequired,
                            agyCanChange = agyOptionsCanChange,
                            onSelectAgyMode = { value -> onSetAgyOption("mode", value) },
                            onRefreshAgyOptions = onRefreshAgyOptions,
                            showCodexMode = !usesSessionOptions && sessionCapabilities.planMode,
                            namedModes = usesNamedModes,
                            codexMode = sessionStatus?.mode.orEmpty(),
                            codexModeEnabled = sessionCapabilities.planMode && modeActionEnabled,
                            codexModeUncertain = modeUncertain,
                            onCodexMode = onSessionMode,
                            showPermissions = sessionCapabilities.permissionProfiles,
                            onOpenPermissions = { showSettings = true; onSessionPermissions("") },
                            showGoal = sessionCapabilities.goals,
                            onOpenGoal = { showGoal = true; onGoalRefresh() },
                            showCheckpoints = sessionCapabilities.checkpoints,
                            checkpointsCount = checkpoints.size,
                            onOpenCheckpoints = { showCheckpoints = true; onRefreshCheckpoints() },
                            showPreview = sessionCapabilities.previewTunnel,
                            previewBadge = previewBindings.activeTunnel?.target?.shortPort
                                ?: previewBindings.targets.firstOrNull { it.workspaceMatch && it.listening }?.shortPort,
                            onOpenPreview = {
                                dismissComposerFocus()
                                if (previewBindings.activeTunnel != null && previewBindings.codeUpdated) previewBindings.onMarkReloaded()
                                previewOriginPane = WorkspacePane.CHAT
                                currentPane = WorkspacePane.PREVIEW
                                if (connected) {
                                    if (previewBindings.activeTunnel == null) {
                                        val quickTarget = resolveAutoPreviewSuggestion(
                                            targets = previewBindings.targets,
                                            activeTunnel = null,
                                            dismissedPorts = emptySet(),
                                            recentLinks = latestAssistantPreviewLinks(messages),
                                        )
                                        if (quickTarget != null) {
                                            previewBindings.openRoute(quickTarget.target, quickTarget.initialPath)
                                        } else {
                                            previewBindings.onRefreshTargets()
                                        }
                                    } else {
                                        previewBindings.onRefreshTargets()
                                    }
                                }
                            },
                            showHandoffOrchestrator = connected && backendCapabilities.orchestratorRuns && selected.isNotBlank(),
                            handoffEnabled = handoffEnabled,
                            handoffActiveRun = activeRunForThread,
                            onOpenHandoffOrchestrator = {
                                dismissComposerFocus()
                                if (activeRunForThread != null) {
                                    currentPane = WorkspacePane.ORCHESTRATOR
                                    orchestratorWorkspace.onOpenRun(activeRunForThread.id)
                                } else if (handoffEnabled) {
                                    orchestratorWorkspace.onClearRunError()
                                    val goalDefault = titles[selected].orEmpty()
                                    val summaryDefault = latestAssistantSummaryForHandoff(messages)
                                    handoffSheetArgs = goalDefault to summaryDefault
                                    if (agentOrchestratorBindings.orchestratorConfig == null && !agentOrchestratorBindings.orchestratorLoading) agentOrchestratorBindings.onRefreshOrchestratorConfig()
                                }
                            },
                            showSessionStatus = sessionCapabilities.sessionStatus,
                            status = sessionStatus,
                            statusLoading = sessionStatusLoading,
                            statusError = sessionStatusError,
                            onRefreshStatus = onRefreshSessionStatus,
                            showAgentsOrchestrator = connected && (backendCapabilities.agentAccounts || backendCapabilities.orchestratorConfig),
                            agentsOrchestratorBadge = when {
                                agentOrchestratorBindings.agentAccounts.isNotEmpty() -> "${agentOrchestratorBindings.agentAccounts.count { it.ready }}/${agentOrchestratorBindings.agentAccounts.size}"
                                chatAgents.isNotEmpty() -> "${chatAgents.count { it.ready }}/${chatAgents.size}"
                                else -> null
                            },
                            onOpenAgentsOrchestrator = {
                                dismissComposerFocus()
                                openAgentsOrchestrator(tab = 0)
                            },
                            onHome = onHome,
                            onConnection = onConnection,
                            onAppSettings = onAppSettings,
                            onDisconnect = onDisconnect,
                            initialExpandStatus = expandSessionStatusOnOpen,
                            openNonce = sessionDrawerOpenNonce,
                            backEnabled = showSessionSheet && !sessionsOpen && !showModel && !showSettings,
                            onDismiss = { showSessionSheet = false },
                        )
            }
        }
    }
    }

    WorkspaceSheetHost {

    if (sessionCapabilities.goals && showGoal) GoalDialog(
        goal, goalLoading, goalWorking, goalUncertain, goalError, connected,
        onGoalRefresh, onGoalSet, onGoalClear,
    ) { showGoal = false }

    if (showAgentsOrchestrator && (backendCapabilities.agentAccounts || backendCapabilities.orchestratorConfig)) {
        AgentOrchestratorSheet(
            connected = connected,
            chatAgents = chatAgents,
            agentAccounts = agentOrchestratorBindings.agentAccounts,
            agentAccountsLoading = agentOrchestratorBindings.agentAccountsLoading,
            agentAccountsError = agentOrchestratorBindings.agentAccountsError,
            accountMutatingAgent = agentOrchestratorBindings.accountMutatingAgent,
            accountLoginPrompt = agentOrchestratorBindings.accountLoginPrompt,
            orchestratorConfig = agentOrchestratorBindings.orchestratorConfig,
            orchestratorLoading = agentOrchestratorBindings.orchestratorLoading,
            orchestratorSaving = agentOrchestratorBindings.orchestratorSaving,
            orchestratorError = agentOrchestratorBindings.orchestratorError,
            supportsAccounts = backendCapabilities.agentAccounts,
            supportsOrchestrator = backendCapabilities.orchestratorConfig,
            onRefreshAccounts = agentOrchestratorBindings.onRefreshAgentAccounts,
            onCreateAccount = agentOrchestratorBindings.onCreateAgentAccount,
            onSwitchAccount = agentOrchestratorBindings.onSwitchAgentAccount,
            onDeleteAccount = agentOrchestratorBindings.onDeleteAgentAccount,
            onStartLogin = agentOrchestratorBindings.onStartAgentAccountLogin,
            onCancelLogin = agentOrchestratorBindings.onCancelAgentAccountLogin,
            onDismissLogin = agentOrchestratorBindings.onDismissAgentAccountLogin,
            onRefreshOrchestrator = agentOrchestratorBindings.onRefreshOrchestratorConfig,
            onSaveOrchestrator = agentOrchestratorBindings.onSaveOrchestratorConfig,
            onDismiss = {
                showAgentsOrchestrator = false
                agentsOrchestratorInitialRole = ""
            },
            initialTab = agentsOrchestratorInitialTab,
            initialPickingRoleKey = agentsOrchestratorInitialRole,
            backendCapabilities = backendCapabilities,
            roleModels = agentOrchestratorBindings.orchestratorRoleModels,
            roleModelsStatus = agentOrchestratorBindings.orchestratorRoleModelsStatus,
            roleModelsLoading = agentOrchestratorBindings.orchestratorRoleModelsLoading,
            roleModelsScope = agentOrchestratorBindings.orchestratorRoleModelsScope,
            workspace = activeWorkspace,
            onLoadRoleModels = agentOrchestratorBindings.onLoadOrchestratorRoleModels,
        )
    }

    handoffSheetArgs?.takeIf { backendCapabilities.orchestratorRuns && selected.isNotBlank() }?.let { (initGoal, initSummary) ->
        OrchestratorHandoffSheet(
            sourceAgent = sessionAgent,
            sourceTitle = titles[selected].orEmpty(),
            initialGoal = initGoal,
            initialPlanSummary = initSummary,
            workspace = activeWorkspace,
            orchestratorConfig = agentOrchestratorBindings.orchestratorConfig,
            orchestratorLoading = agentOrchestratorBindings.orchestratorLoading,
            launching = orchestratorWorkspace.runActionBusy,
            error = orchestratorWorkspace.runError,
            onClearError = orchestratorWorkspace.onClearRunError,
            onConfigureRoles = { openAgentsOrchestrator(tab = 1) },
            onConfigureRole = { roleKey -> openAgentsOrchestrator(tab = 1, roleKey = roleKey) },
            onLaunch = { goalText, planSummary, skipPlanner, skipDeployer ->
                orchestratorWorkspace.onStartRun(
                    goalText,
                    activeWorkspace,
                    projectMembership[selected].orEmpty(),
                    selected,
                    planSummary,
                    skipPlanner,
                    skipDeployer,
                ) {
                    handoffSheetArgs = null
                }
            },
            onDismiss = {
                orchestratorWorkspace.onClearRunError()
                handoffSheetArgs = null
            },
        )
    }
    }

    WorkspaceSheetHost {
    val activeOrchForSheet = orchestratorWorkspace.runs.firstOrNull { it.id == orchestratorWorkspace.activeRunId }
        ?: orchestratorWorkspace.runs.firstOrNull()
    val inOrchSheetScope = currentPane == WorkspacePane.ORCHESTRATOR ||
        (currentPane == WorkspacePane.PREVIEW && previewOriginPane == WorkspacePane.ORCHESTRATOR)
    val checkpointsAvailableHere = if (inOrchSheetScope) {
        backendCapabilities.checkpoints && activeOrchForSheet != null
    } else {
        sessionCapabilities.checkpoints && selected.isNotBlank()
    }
    if (checkpointsAvailableHere && showCheckpoints) {
        CheckpointsSheet(
            checkpoints = checkpoints,
            currentCheckpointId = currentCheckpointId,
            loading = checkpointsLoading,
            error = checkpointsError,
            unsupportedReason = checkpointsUnsupportedReason,
            connected = connected,
            onRefresh = onRefreshCheckpoints,
            onSelectCheckpoint = { item ->
                previewingCheckpointId = item.id
                onPreviewCheckpoint(item.id)
            },
            onDismiss = { showCheckpoints = false },
        )
    }

    if (checkpointsAvailableHere && previewingCheckpointId.isNotBlank()) {
        val targetId = previewingCheckpointId
        val targetItem = checkpoints.firstOrNull { it.id == targetId }
        val activePreview = checkpointPreview?.takeIf { it.checkpointId == targetId }
        val checkpointsBusyHere = if (inOrchSheetScope) {
            activeOrchForSheet?.isActive == true || orchestratorWorkspace.runActionBusy
        } else busy
        val checkpointsPendingHere = if (inOrchSheetScope) {
            decisions.any { d ->
                val dt = d.optString("thread_id")
                activeOrchForSheet != null && (dt == orchestratorRunNavThreadId(activeOrchForSheet.id) || dt in activeOrchForSheet.stepThreadIds)
            }
        } else selectedDecisions.isNotEmpty()
        CheckpointPreviewDialog(
            checkpoint = targetItem,
            preview = activePreview,
            loading = checkpointPreviewLoading,
            error = checkpointPreviewError,
            restoring = checkpointRestoring,
            connected = connected,
            busy = checkpointsBusyHere,
            hasPendingDecisions = checkpointsPendingHere,
            onRetryPreview = { onPreviewCheckpoint(targetId) },
            onConfirmRestore = { onRestoreCheckpoint(targetId) },
            onDismiss = {
                previewingCheckpointId = ""
                onClearCheckpointPreview()
            },
        )
    }

    if (newChat) {
        val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
        val useStartOptions = optionsOnlyNew && newChatCapabilities.startOptions
        val expectsModels = !optionsOnlyNew || useStartOptions
        val expectedNewChatScope = modelCatalogueCacheScope(newChatAgent, newWorkspace, newChatCapabilities)
        val newChatScopeMatches = newChatModelsScope == null || newChatModelsScope == expectedNewChatScope
        val effectiveNewChatModels = if (expectsModels && newChatScopeMatches) newChatModels else emptyList()
        val effectiveNewChatLoading = expectsModels && (newChatModelsLoading || !newChatScopeMatches)
        val effectiveNewChatStatus = when {
            !expectsModels -> ""
            !newChatScopeMatches -> tr("Loading models…", "Đang tải danh sách mô hình…")
            else -> newChatModelCatalogStatus
        }
        val savedChoice = newChatChoices[newChatAgent]
        val allowCustomModel = !optionsOnlyNew && newChatCapabilities.customModelInput
        val selectedNewChatModel = when {
            !expectsModels || effectiveNewChatLoading -> ""
            savedChoice != null && (effectiveNewChatModels.any { it.model == savedChoice.first } || allowCustomModel) -> savedChoice.first
            newChatAgent == backendCapabilities.backend && hostModel.isNotBlank() && effectiveNewChatModels.any { it.model == hostModel } -> hostModel
            else -> effectiveNewChatModels.firstOrNull()?.model.orEmpty()
        }
        val selectedNewChatEffort = when {
            !expectsModels || effectiveNewChatLoading || selectedNewChatModel.isBlank() -> ""
            savedChoice != null && savedChoice.first == selectedNewChatModel &&
                effectiveNewChatModels.firstOrNull { it.model == selectedNewChatModel }?.efforts?.any { it.first == savedChoice.second } == true -> savedChoice.second
            else -> defaultEffort(selectedNewChatModel, effectiveNewChatModels)
        }
        NewConversationDialog(
            backendCapabilities = backendCapabilities,
            newChatCapabilities = newChatCapabilities,
            chatAgents = chatAgents,
            agentChoicesAvailable = agentChoicesAvailable,
            newAgent = newAgent,
            newChatAgent = newChatAgent,
            onAgentSelected = { chosenAgent ->
                newAgent = chosenAgent
                onNewChatScope(chosenAgent, newWorkspace)
            },
            registeredProjects = registeredProjects,
            newWorkspace = newWorkspace,
            newProjectId = newProjectId,
            onWorkspaceSelected = { ws, proj ->
                newWorkspace = ws
                newProjectId = proj
                onNewChatScope(newChatAgent, ws)
            },
            newChatModels = effectiveNewChatModels,
            newChatModelCatalogStatus = effectiveNewChatStatus,
            newChatModelsLoading = effectiveNewChatLoading,
            model = selectedNewChatModel,
            newEffort = selectedNewChatEffort,
            onModelSelected = { chosen ->
                newChatChoices[newChatAgent] = chosen to defaultEffort(chosen, effectiveNewChatModels)
            },
            onEffortSelected = { chosenEffort ->
                newChatChoices[newChatAgent] = selectedNewChatModel to chosenEffort
            },
            permissionMode = permissionMode,
            onPermissionModeSelected = { permissionMode = it },
            agyStartMode = agyStartMode,
            onAgyStartModeSelected = { agyStartMode = it },
            canSwitch = canSwitch,
            onCreate = {
                onCreateWithAgent(
                    newChatAgent,
                    if (optionsOnlyNew && !useStartOptions) "" else selectedNewChatModel.trim(),
                    when {
                        useStartOptions && newChatCapabilities.sessionModes -> agyStartMode
                        newChatCapabilities.permissionProfiles -> permissionMode
                        else -> "host-default"
                    },
                    if (optionsOnlyNew && !useStartOptions) "" else selectedNewChatEffort,
                    if (backendCapabilities.projects) newWorkspace else "",
                    if (backendCapabilities.projects) newProjectId else "",
                )
                newChat = false; sessionsOpen = false
                previewOriginPane = WorkspacePane.CHAT
                currentPane = WorkspacePane.CHAT
            },
            onDismiss = {
                orchestratorWorkspace.onClearRunError()
                newChat = false
            },
            onNewProject = if (backendCapabilities.projectCreation) ({
                orchestratorWorkspace.onClearRunError()
                newChat = false
                sessionsOpen = false
                onNewProject()
            }) else null,
            supportsOrchestratorRuns = backendCapabilities.orchestratorRuns,
            orchestratorConfig = agentOrchestratorBindings.orchestratorConfig,
            orchestratorLoading = agentOrchestratorBindings.orchestratorLoading,
            orchestratorRunBusy = orchestratorWorkspace.runActionBusy,
            orchestratorRunError = orchestratorWorkspace.runError,
            onClearOrchestratorRunError = orchestratorWorkspace.onClearRunError,
            onConfigureOrchestratorRoles = { openAgentsOrchestrator(tab = 1) },
            onConfigureOrchestratorRole = { roleKey -> openAgentsOrchestrator(tab = 1, roleKey = roleKey) },
            onStartOrchestratorRun = { goalText, ws, proj, skipDeployer ->
                orchestratorWorkspace.onStartRun(
                    goalText,
                    ws,
                    proj,
                    "",
                    "",
                    false,
                    skipDeployer,
                ) {
                    newChat = false
                    sessionsOpen = false
                }
            },
        )
    }

    if (sessionCapabilities.permissionProfiles && showSettings) SessionPermissionsDialog(
        status = sessionStatus,
        profiles = permissionProfiles,
        working = permissionsWorking,
        message = permissionsMessage,
        canApply = connected && !busy && !historyLoading && !modeChanging && selectedDecisions.isEmpty() && !planResponding,
        onRequest = onSessionPermissions,
        onClose = { showSettings = false },
    )
    val agyBlockedReason = when {
        agyModeRestoreRequired -> tr(
            "Choose an execution mode first before changing model or effort.",
            "Chọn chế độ thực thi trước khi đổi mô hình hoặc mức suy luận.",
        )
        historyLoading -> tr(
            "Wait for session history to finish loading.",
            "Chờ tải xong lịch sử phiên.",
        )
        selectedDecisions.isNotEmpty() -> tr(
            "Answer the pending request before changing model.",
            "Phản hồi yêu cầu đang chờ trước khi đổi mô hình.",
        )
        agyOptionsUncertain -> tr(
            "Session settings need refresh before changing.",
            "Cần làm mới cài đặt phiên trước khi thay đổi.",
        )
        else -> ""
    }
    if (showModel && usesOptionsModel && sessionCapabilities.sessionOptions) AntigravityOptionsDialog(
        agyOptions, agyOptionsLoading, agyOptionsError, agyModelCanChange && !agyModeRestoreRequired,
        onSetAgyOption, onRefreshAgyOptions, onClose = { showModel = false },
        blockedReason = agyBlockedReason,
        canRefresh = connected,
        showRefreshWhenBlocked = agyOptionsUncertain && !agyModeRestoreRequired && selectedDecisions.isEmpty(),
        pendingModel = agyPendingModel,
        canChangeOrchestratorRoles = agyOptionsCanChange && !agyModeRestoreRequired,
    )
    if (showAgyMode && agyModesSupported) AntigravityModeDialog(
        agyMode, agyOptionsLoading, agyOptionsError, agyOptionsUncertain, agyModeRestoreRequired,
        canChange = agyOptionsCanChange, canRefresh = connected,
        onSelect = { value -> onSetAgyOption("mode", value); showAgyMode = false },
        onRefresh = onRefreshAgyOptions, onClose = { showAgyMode = false },
    )
    if (showOpenCodeMode && usesNamedModes) {
        NamedModesSheet(
            sessionStatus = sessionStatus,
            sessionStatusLoading = sessionStatusLoading,
            sessionStatusError = sessionStatusError,
            modeActionEnabled = modeActionEnabled,
            modeUncertain = modeUncertain,
            connected = connected,
            onSelectMode = onSessionMode,
            onRefreshStatus = onRefreshSessionStatus,
            onDismiss = { showOpenCodeMode = false },
        )
    }
    if (showModel && !usesOptionsModel) ModelSettingsDialog(
        onClose = { showModel = false },
        actions = {
            TextButton(
                enabled = modelInput.isNotBlank() && validModelId(modelInput),
                onClick = {
                    onModelChoice(modelInput.trim(), effortInput)
                    showModel = false
                },
            ) { Text(tr("Use model", "Dùng mô hình")) }
        },
        dismiss = { TextButton(onClick = { showModel = false }) { Text(tr("Cancel", "Hủy")) } },
    ) {
        if (busy && sessionAgent == CODEX_AGENT) {
            Text(
                tr("Applies to the next prompt after this turn finishes.", "Áp dụng cho lời nhắc tiếp theo sau khi lượt này hoàn tất."),
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
            )
        }
        ModelPicker(models, modelCatalogStatus, modelInput) { modelInput = it; effortInput = defaultEffort(it) }
        ReasoningControl(models.firstOrNull { it.model == modelInput.trim() }, effortInput) { effortInput = it }
    }
    }
}

@Composable
private fun WorkspaceSheetHost(content: @Composable () -> Unit) {
    content()
}

@Composable
private fun WorkspaceOrchestratorPaneHost(
    orchestratorWorkspace: OrchestratorWorkspaceState,
    connected: Boolean,
    decisions: List<org.json.JSONObject>,
    answeringDecisionIds: Set<String>,
    previewTunnelSupported: Boolean,
    checkpointsSupported: Boolean,
    checkpointsCount: Int,
    checkpointRestoring: Boolean,
    restoredBanner: RestoredBanner?,
    previewTargets: List<PreviewTarget>,
    activePreviewTunnel: PreviewTunnel?,
    previewCodeUpdated: Boolean,
    previewAutoSuggest: Boolean,
    previewDismissedPorts: Set<Int>,
    onAnswerDecision: (org.json.JSONObject, org.json.JSONObject) -> Unit,
    onOpenSessions: () -> Unit,
    onOpenConfig: () -> Unit,
    onBackToSourceChat: (String) -> Unit,
    onOpenFile: (String) -> Unit,
    onOpenPreviewPane: () -> Unit,
    onOpenPreviewRoute: (PreviewTarget, String) -> Unit,
    onOpenLocalPreviewUrl: (PreviewLoopbackLink) -> Unit,
    onRefreshPreviewTargets: () -> Unit,
    onClosePreviewTunnel: () -> Unit,
    onDismissPreviewSuggestion: (Int) -> Unit,
    onMarkPreviewReloaded: () -> Unit,
    onOpenCheckpoints: () -> Unit,
    onUndoRestore: (String) -> Unit,
    onDismissRestoredBanner: () -> Unit,
) {
    val activeRun = orchestratorWorkspace.runs.firstOrNull { it.id == orchestratorWorkspace.activeRunId }
        ?: orchestratorWorkspace.runs.firstOrNull()
    val recentLinks = remember(activeRun?.finalSummary, activeRun?.steps) {
        latestOrchestratorPreviewLinks(activeRun)
    }
    val previewSuggestion = remember(
        previewTargets,
        activePreviewTunnel,
        previewDismissedPorts,
        recentLinks,
        previewAutoSuggest,
        previewTunnelSupported,
        connected,
    ) {
        if (previewAutoSuggest && previewTunnelSupported && connected) {
            resolveAutoPreviewSuggestion(
                targets = previewTargets,
                activeTunnel = activePreviewTunnel,
                dismissedPorts = previewDismissedPorts,
                recentLinks = recentLinks,
            )
        } else null
    }
    val previewBadge = activePreviewTunnel?.target?.shortPort
        ?: previewTargets.firstOrNull { it.workspaceMatch && it.listening }?.shortPort
    val hasRunDecisions = decisions.any { d ->
        val dt = d.optString("thread_id")
        activeRun != null && (dt == orchestratorRunNavThreadId(activeRun.id) || dt in activeRun.stepThreadIds)
    }
    OrchestratorPane(
        run = activeRun,
        loading = orchestratorWorkspace.runLoading,
        actionBusy = orchestratorWorkspace.runActionBusy,
        error = orchestratorWorkspace.runError,
        connected = connected,
        decisions = decisions,
        answeringDecisionIds = answeringDecisionIds,
        onAnswerDecision = onAnswerDecision,
        onOpenSessions = onOpenSessions,
        onRefresh = {
            if (activeRun != null) orchestratorWorkspace.onOpenRun(activeRun.id)
            else orchestratorWorkspace.onRefreshRuns()
        },
        onOpenConfig = onOpenConfig,
        onBackToSourceChat = onBackToSourceChat,
        onApproveGate = { action, feedback ->
            if (activeRun != null) orchestratorWorkspace.onApproveGate(activeRun.id, action, feedback)
        },
        onCancelRun = { if (activeRun != null) orchestratorWorkspace.onCancelRun(activeRun.id) },
        onRetryRun = { if (activeRun != null) orchestratorWorkspace.onRetryRun(activeRun.id) },
        onSendFollowUp = { message, replan, onSuccess ->
            if (activeRun != null) orchestratorWorkspace.onSendFollowUp(activeRun.id, message, replan, onSuccess)
        },
        onCleanupWorktree = { if (activeRun != null) orchestratorWorkspace.onCleanupWorktree(activeRun.id) },
        onOpenStepConversation = { step ->
            if (activeRun != null) {
                orchestratorWorkspace.onOpenStepConversation(
                    step,
                    activeRun.workspace,
                    orchestratorStepFileWorkspace(activeRun, step),
                )
            }
        },
        onOpenFile = onOpenFile,
        onOpenLocalPreviewUrl = if (previewTunnelSupported && connected && activeRun != null) ({ link ->
            orchestratorWorkspace.onBindRunScope(activeRun.id)
            onOpenLocalPreviewUrl(link)
        }) else null,
        supportsPreview = previewTunnelSupported,
        supportsCheckpoints = checkpointsSupported,
        previewBadge = previewBadge,
        checkpointsCount = checkpointsCount,
        activePreviewTunnel = activePreviewTunnel,
        previewCodeUpdated = previewCodeUpdated,
        previewSuggestion = previewSuggestion,
        restoredBanner = restoredBanner,
        canUndoRestore = connected && activeRun?.isActive != true && !orchestratorWorkspace.runActionBusy && !checkpointRestoring && !hasRunDecisions,
        onOpenPreview = {
            if (activeRun != null) {
                orchestratorWorkspace.onBindRunScope(activeRun.id)
                if (activePreviewTunnel != null && previewCodeUpdated) onMarkPreviewReloaded()
                if (connected && activePreviewTunnel == null && previewSuggestion != null) {
                    onOpenPreviewRoute(previewSuggestion.target, previewSuggestion.initialPath)
                } else {
                    onOpenPreviewPane()
                    if (connected) onRefreshPreviewTargets()
                }
            }
        },
        onClosePreviewTunnel = onClosePreviewTunnel,
        onOpenPreviewSuggestion = { suggestion ->
            if (activeRun != null) {
                orchestratorWorkspace.onBindRunScope(activeRun.id)
                onOpenPreviewRoute(suggestion.target, suggestion.initialPath)
            }
        },
        onDismissPreviewSuggestion = onDismissPreviewSuggestion,
        onOpenCheckpoints = {
            if (activeRun != null) {
                orchestratorWorkspace.onBindRunScope(activeRun.id)
                onOpenCheckpoints()
            }
        },
        onUndoRestore = { safetyId ->
            if (activeRun != null) {
                orchestratorWorkspace.onBindRunScope(activeRun.id)
                onUndoRestore(safetyId)
            }
        },
        onDismissRestoredBanner = onDismissRestoredBanner,
    )
}
