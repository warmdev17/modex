package dev.modex

import android.os.Build
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.Stable
import androidx.compose.runtime.derivedStateOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.Saver
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.SnapshotStateMap
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import java.time.Instant
import org.json.JSONObject

private val StringListStateSaver: Saver<List<String>, ArrayList<String>> = Saver(
    save = { ArrayList(it) },
    restore = { it.toList() },
)

@Stable
internal class WorkspaceUiState(
    val deletingProjectState: MutableState<RemoteProject?>,
    val deletingThreadState: MutableState<String>,
    val renamingThreadState: MutableState<String>,
    val renameInputState: MutableState<String>,
    val showTakeoverState: MutableState<Boolean>,
    val previewAttachmentState: MutableState<Attachment?>,
    val sessionsOpenState: MutableState<Boolean>,
    val showSessionSheetState: MutableState<Boolean>,
    val expandSessionStatusOnOpenState: MutableState<Boolean>,
    val sessionDrawerOpenNonceState: MutableState<Int>,
    val localExpandedProjectsState: MutableState<List<String>>,
    val localProjectsCollapsedState: MutableState<Boolean>,
    val searchState: MutableState<String>,
    val agentFilterState: MutableState<String>,
    val editingPromptTextState: MutableState<String?>,
    val newChatState: MutableState<Boolean>,
    val newWorkspaceState: MutableState<String>,
    val newProjectIdState: MutableState<String>,
    val newAgentState: MutableState<String>,
    val permissionModeState: MutableState<String>,
    val agyStartModeState: MutableState<String>,
    val showSettingsState: MutableState<Boolean>,
    val effortInputState: MutableState<String>,
    val newChatChoices: SnapshotStateMap<String, Pair<String, String>>,
    val emptyChatChoices: SnapshotStateMap<String, Pair<String, String>>,
    val emptyChatPlanModeState: MutableState<Boolean>,
    val showModelState: MutableState<Boolean>,
    val showAgyModeState: MutableState<Boolean>,
    val modelInputState: MutableState<String>,
    val currentPaneState: MutableState<WorkspacePane>,
    val previewOriginPaneState: MutableState<WorkspacePane>,
    val showGoalState: MutableState<Boolean>,
    val showCheckpointsState: MutableState<Boolean>,
    val showGitState: MutableState<Boolean>,
    val showSavedMessagesState: MutableState<Boolean>,
    val previewingCheckpointIdState: MutableState<String>,
    val showAgentsOrchestratorState: MutableState<Boolean>,
    val agentsOrchestratorInitialTabState: MutableState<Int>,
    val agentsOrchestratorInitialRoleState: MutableState<String>,
    val handoffSheetArgsState: MutableState<Pair<String, String>?>,
    val showAgentActivityState: MutableState<Boolean>,
    val showOpenCodeModeState: MutableState<Boolean>,
    val showAddSheetState: MutableState<Boolean>,
    val openTurnActivityTargetState: MutableState<TurnActivityTarget?>,
    val previewGalleryState: MutableState<List<Attachment>>,
    val restoreComposerKeyboardState: MutableState<Boolean>,
) {
    var deletingProject by deletingProjectState
    var deleting by deletingThreadState
    var renaming by renamingThreadState
    var renameInput by renameInputState
    var showTakeover by showTakeoverState
    var preview by previewAttachmentState
    var previewGallery by previewGalleryState
    var restoreComposerKeyboard by restoreComposerKeyboardState
    var sessionsOpen by sessionsOpenState
    var showSessionSheet by showSessionSheetState
    var expandSessionStatusOnOpen by expandSessionStatusOnOpenState
    var sessionDrawerOpenNonce by sessionDrawerOpenNonceState
    var localExpandedProjects by localExpandedProjectsState
    var localProjectsCollapsed by localProjectsCollapsedState
    var search by searchState
    var agentFilter by agentFilterState
    var editing by editingPromptTextState
    var newChat by newChatState
    var newWorkspace by newWorkspaceState
    var newProjectId by newProjectIdState
    var newAgent by newAgentState
    var permissionMode by permissionModeState
    var agyStartMode by agyStartModeState
    var showSettings by showSettingsState
    var effortInput by effortInputState
    var emptyChatPlanMode by emptyChatPlanModeState
    var showModel by showModelState
    var showAgyMode by showAgyModeState
    var modelInput by modelInputState
    var currentPane by currentPaneState
    var previewOriginPane by previewOriginPaneState
    var showGoal by showGoalState
    var showCheckpoints by showCheckpointsState
    var showGit by showGitState
    var showSavedMessages by showSavedMessagesState
    var previewingCheckpointId by previewingCheckpointIdState
    var showAgentsOrchestrator by showAgentsOrchestratorState
    var agentsOrchestratorInitialTab by agentsOrchestratorInitialTabState
    var agentsOrchestratorInitialRole by agentsOrchestratorInitialRoleState
    var handoffSheetArgs by handoffSheetArgsState
    var showAgentActivity by showAgentActivityState
    var showOpenCodeMode by showOpenCodeModeState
    var showAddSheet by showAddSheetState
    var openTurnActivityTarget by openTurnActivityTargetState

    fun openAgentsOrchestrator(
        tab: Int,
        roleKey: String = "",
        backendCapabilities: BackendCapabilities,
        agentOrchestratorBindings: AgentOrchestratorBindings,
    ) {
        agentsOrchestratorInitialTab = tab
        agentsOrchestratorInitialRole = roleKey
        showAgentsOrchestrator = true
        if (backendCapabilities.agentAccounts) agentOrchestratorBindings.onRefreshAgentAccounts(false)
        if (backendCapabilities.orchestratorConfig) agentOrchestratorBindings.onRefreshOrchestratorConfig()
    }
}

@Composable
internal fun rememberWorkspaceUiState(
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    activeDraftThread: String,
): WorkspaceUiState {
    val host = connection.host
    val selected = sessions.selected
    val archived = sessions.archived
    val renamingState = remember(host, archived) { mutableStateOf("") }
    val newChatState = rememberSaveable { mutableStateOf(false) }
    val defaultAgent = defaultChatAgent(runtime.backendCapabilities)
    val deletingProjectState = remember(host, archived) { mutableStateOf<RemoteProject?>(null) }
    val deletingThreadState = remember(host, archived) { mutableStateOf("") }
    val renameInputState = remember(renamingState.value) { mutableStateOf(sessions.titles[renamingState.value].orEmpty()) }
    val showTakeoverState = remember(connection.takeoverSession) { mutableStateOf(false) }
    val previewAttachmentState = rememberSaveable(host, activeDraftThread, saver = AttachmentPreviewStateSaver) { mutableStateOf<Attachment?>(null) }
    val sessionsOpenState = rememberSaveable { mutableStateOf(false) }
    val showSessionSheetState = remember(host) { mutableStateOf(false) }
    val expandSessionStatusOnOpenState = remember(host) { mutableStateOf(false) }
    val sessionDrawerOpenNonceState = remember(host) { mutableIntStateOf(0) }
    val localExpandedProjectsState = rememberSaveable(stateSaver = StringListStateSaver) {
        mutableStateOf<List<String>>(emptyList())
    }
    val localProjectsCollapsedState = rememberSaveable {
        mutableStateOf(false)
    }
    val searchState = rememberSaveable { mutableStateOf("") }
    val agentFilterState = rememberSaveable { mutableStateOf(ALL_AGENTS) }
    val editingPromptTextState = remember(activeDraftThread) { mutableStateOf<String?>(null) }
    val newWorkspaceState = rememberSaveable { mutableStateOf("") }
    val newProjectIdState = rememberSaveable { mutableStateOf("") }
    val newAgentState = rememberSaveable { mutableStateOf(defaultAgent) }
    val permissionModeState = rememberSaveable { mutableStateOf("host-default") }
    val agyStartModeState = rememberSaveable { mutableStateOf("default") }
    val showSettingsState = rememberSaveable { mutableStateOf(false) }
    val effortInputState = rememberSaveable { mutableStateOf("") }
    val newChatChoices = remember(newChatState.value) { mutableStateMapOf<String, Pair<String, String>>() }
    val emptyChatChoices = remember(host) { mutableStateMapOf<String, Pair<String, String>>() }
    val emptyChatPlanModeState = remember(host) { mutableStateOf(false) }
    val showModelState = rememberSaveable(host, selected) { mutableStateOf(false) }
    val showAgyModeState = remember(host, selected, runtime.sessionAgent, connection.connected) { mutableStateOf(false) }
    val modelInputState = rememberSaveable { mutableStateOf("") }
    val currentPaneState = rememberSaveable(host) { mutableStateOf(WorkspacePane.CHAT) }
    val previewOriginPaneState = rememberSaveable(host) { mutableStateOf(WorkspacePane.CHAT) }
    val showGoalState = remember(host, selected) { mutableStateOf(false) }
    val showCheckpointsState = remember(host) { mutableStateOf(false) }
    val showGitState = remember(host) { mutableStateOf(false) }
    val showSavedMessagesState = remember(host) { mutableStateOf(false) }
    val previewingCheckpointIdState = remember(host) { mutableStateOf("") }
    val showAgentsOrchestratorState = remember(host) { mutableStateOf(false) }
    val agentsOrchestratorInitialTabState = remember(host) { mutableIntStateOf(0) }
    val agentsOrchestratorInitialRoleState = remember(host) { mutableStateOf("") }
    val handoffSheetArgsState = remember(host, selected) { mutableStateOf<Pair<String, String>?>(null) }
    val showAgentActivityState = remember(host, selected) { mutableStateOf(false) }
    val showOpenCodeModeState = remember(selected) { mutableStateOf(false) }
    val showAddSheetState = remember(host, selected) { mutableStateOf(false) }
    val openTurnActivityTargetState = remember(host, selected) { mutableStateOf<TurnActivityTarget?>(null) }
    val previewGalleryState = remember(host, activeDraftThread) { mutableStateOf<List<Attachment>>(emptyList()) }
    val restoreComposerKeyboardState = remember(host, selected) { mutableStateOf(false) }

    return remember(
        host,
        selected,
        archived,
        renamingState.value,
        connection.takeoverSession,
        activeDraftThread,
        newChatState.value,
        runtime.sessionAgent,
        connection.connected,
    ) {
        WorkspaceUiState(
            deletingProjectState = deletingProjectState,
            deletingThreadState = deletingThreadState,
            renamingThreadState = renamingState,
            renameInputState = renameInputState,
            showTakeoverState = showTakeoverState,
            previewAttachmentState = previewAttachmentState,
            sessionsOpenState = sessionsOpenState,
            showSessionSheetState = showSessionSheetState,
            expandSessionStatusOnOpenState = expandSessionStatusOnOpenState,
            sessionDrawerOpenNonceState = sessionDrawerOpenNonceState,
            localExpandedProjectsState = localExpandedProjectsState,
            localProjectsCollapsedState = localProjectsCollapsedState,
            searchState = searchState,
            agentFilterState = agentFilterState,
            editingPromptTextState = editingPromptTextState,
            newChatState = newChatState,
            newWorkspaceState = newWorkspaceState,
            newProjectIdState = newProjectIdState,
            newAgentState = newAgentState,
            permissionModeState = permissionModeState,
            agyStartModeState = agyStartModeState,
            showSettingsState = showSettingsState,
            effortInputState = effortInputState,
            newChatChoices = newChatChoices,
            emptyChatChoices = emptyChatChoices,
            emptyChatPlanModeState = emptyChatPlanModeState,
            showModelState = showModelState,
            showAgyModeState = showAgyModeState,
            modelInputState = modelInputState,
            currentPaneState = currentPaneState,
            previewOriginPaneState = previewOriginPaneState,
            showGoalState = showGoalState,
            showCheckpointsState = showCheckpointsState,
            showGitState = showGitState,
            showSavedMessagesState = showSavedMessagesState,
            previewingCheckpointIdState = previewingCheckpointIdState,
            showAgentsOrchestratorState = showAgentsOrchestratorState,
            agentsOrchestratorInitialTabState = agentsOrchestratorInitialTabState,
            agentsOrchestratorInitialRoleState = agentsOrchestratorInitialRoleState,
            handoffSheetArgsState = handoffSheetArgsState,
            showAgentActivityState = showAgentActivityState,
            showOpenCodeModeState = showOpenCodeModeState,
            showAddSheetState = showAddSheetState,
            openTurnActivityTargetState = openTurnActivityTargetState,
            previewGalleryState = previewGalleryState,
            restoreComposerKeyboardState = restoreComposerKeyboardState,
        )
    }
}

@Composable
internal fun WorkspaceInlineDialogsOverlay(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    composer: WorkspaceComposerBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    targetCapabilities: (String) -> BackendCapabilities,
    onApplyEdit: (String) -> Unit,
    onQuoteToComposer: ((String) -> Unit)? = null,
) {
    ui.deletingProject?.let { target ->
        if (runtime.backendCapabilities.projectDeletion) {
            DeleteProjectDialog(target, connection.connected, sessions.actionProjects, sessions.onDeleteProject) { ui.deletingProject = null }
        }
    }
    if (ui.deleting.isNotBlank() && targetCapabilities(ui.deleting).sessionLifecycle) {
        DeleteConversationDialog(
            threadId = ui.deleting,
            title = sessions.titles[ui.deleting] ?: ui.deleting,
            connected = connection.connected,
            actionThreads = sessions.actionThreads,
            onConfirm = { id -> sessions.onSessionAction("delete", id, true) },
            onDismiss = { ui.deleting = "" },
        )
    }
    if (ui.renaming.isNotBlank() && targetCapabilities(ui.renaming).sessionRename) {
        RenameConversationDialog(
            threadId = ui.renaming,
            renameInput = ui.renameInput,
            onRenameInputChange = { ui.renameInput = it },
            connected = connection.connected,
            actionThreads = sessions.actionThreads,
            onConfirm = sessions.onRenameSession,
            onDismiss = { ui.renaming = "" },
        )
    }
    if (runtime.sessionCapabilities.takeover && ui.showTakeover && connection.takeoverSession.isNotBlank()) {
        TakeoverDialog(sessions.titles[connection.takeoverSession] ?: connection.takeoverSession, connection.onTakeover) { ui.showTakeover = false }
    }
    ui.preview?.let { file ->
        AttachmentViewer(
            file = file,
            load = composer.loadAttachment,
            host = connection.host,
            gallery = ui.previewGallery,
            onQuoteToComposer = onQuoteToComposer?.let { quote ->
                { formatted ->
                    ui.preview = null
                    ui.previewGallery = emptyList()
                    quote(formatted)
                }
            },
        ) {
            ui.preview = null
            ui.previewGallery = emptyList()
        }
    }
    ui.editing?.let { text ->
        ReplaceDraftDialog(onConfirm = { onApplyEdit(text) }, onDismiss = { ui.editing = null })
    }
}

@Composable
internal fun WorkspaceAgentActivityOverlay(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    composer: WorkspaceComposerBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    previewBindings: PreviewWorkspaceBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    agents: List<AgentTimeline>,
    activeOrchRunNow: OrchestratorRun?,
    onDismissFocus: () -> Unit,
) {
    val openedAgent = chat.agentConversation?.agent
    if (openedAgent != null) {
        val conv = chat.agentConversation
        val liveAgent = if (conv.isOrchestratorStep) {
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
            connection.connected && (
                (conv.isOrchestratorStep && runtime.backendCapabilities.previewTunnel && activeOrchRunNow != null) ||
                    (!conv.isOrchestratorStep && runtime.sessionCapabilities.previewTunnel && sessions.selected.isNotBlank())
                )
        ) {
            { link ->
                onDismissFocus()
                val fromOrchStep = conv.isOrchestratorStep && activeOrchRunNow != null
                conv.close()
                if (fromOrchStep) {
                    orchestratorWorkspace.onBindRunScope(activeOrchRunNow!!.id)
                    ui.previewOriginPane = WorkspacePane.ORCHESTRATOR
                } else {
                    ui.previewOriginPane = WorkspacePane.CHAT
                }
                ui.currentPane = WorkspacePane.PREVIEW
                previewBindings.onOpenLocalUrl(link)
            }
        } else null
        AgentConversationScreen(
            host = connection.host,
            conversation = conv,
            agent = liveAgent,
            onHistory = chat.onAgentHistory,
            loadAttachment = composer.loadAttachment,
            onOpenLocalPreviewUrl = previewOpener,
        )
    } else if (ui.showAgentActivity && agents.isNotEmpty()) {
        AgentActivitySheet(
            agents = agents,
            hasOlder = !chat.promptJump.active && chat.hasOlderHistory,
            loading = chat.olderHistoryLoading,
            onLoadOlder = chat.onOlderHistory,
            onOpenAgent = chat.onOpenAgent.takeIf { chat.agentConversation != null },
            canOpenAgent = { canOpenAgentConversation(runtime.sessionAgent, it) },
        ) { ui.showAgentActivity = false }
    }
}

@Composable
internal fun WorkspaceSidebarDrawerOverlay(
    ui: WorkspaceUiState,
    draggingSidebar: () -> Boolean,
    sidebarProgressValue: () -> Float,
    containerWidthPx: Float,
    connection: WorkspaceConnectionBindings,
    connectionStatus: String,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    composer: WorkspaceComposerBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    activeExpandedProjects: List<String>,
    activeProjectsCollapsed: Boolean = false,
    queuedCountsByThread: Map<String, Int> = emptyMap(),
    onDismissFocus: () -> Unit,
    onOpenNewChat: (String, String) -> Unit,
    onSessionAction: (String, String) -> Unit,
    activeHostVm: ModexViewModel? = null,
    onOpenSearchHit: ((GlobalSearchHit) -> Unit)? = null,
) {
    val currentDraggingSidebar by rememberUpdatedState(draggingSidebar)
    val currentSidebarProgress by rememberUpdatedState(sidebarProgressValue)
    val sidebarAnimating by remember {
        derivedStateOf { currentDraggingSidebar() || currentSidebarProgress() > 0.001f }
    }
    var globalSearchOpen by remember(connection.host) { mutableStateOf(false) }
    var globalSearchQuery by remember(connection.host) { mutableStateOf("") }
    val sidebarRendered = ui.sessionsOpen || sidebarAnimating
    if (!sidebarRendered && !globalSearchOpen) return
    if (sidebarRendered) {
    Box(
        Modifier.fillMaxSize()
            .drawBehind {
                val alpha = (0.36f * sidebarProgressValue()).coerceIn(0f, 0.36f)
                if (alpha > 0f) drawRect(Color.Black.copy(alpha = alpha))
            },
    )
    Box(
        Modifier.fillMaxSize()
            .graphicsLayer {
                translationX = if (containerWidthPx > 0f) -((1f - sidebarProgressValue()) * containerWidthPx) else 0f
            },
    ) {
        SessionsScreen(
            host = connection.host,
            status = connectionStatus,
            connected = connection.connected,
            canSwitch = connection.connected,
            cachedThreadIds = sessions.cachedThreadIds,
            offlineViewingThread = sessions.offlineViewingThread,
            selected = sessions.selected,
            threads = sessions.threads,
            titles = sessions.titles,
            runningThreads = sessions.runningThreads,
            actionThreads = sessions.actionThreads,
            decisions = chat.decisions,
            archived = sessions.archived,
            onArchived = sessions.onArchived,
            hasMore = sessions.hasMore,
            error = connection.error,
            threadListLoading = sessions.threadListLoading,
            threadListStatus = sessions.threadListStatus,
            threadWorkspaces = sessions.threadWorkspaces,
            threadAgents = sessions.threadAgents,
            chatAgents = runtime.chatAgents,
            registeredProjects = sessions.registeredProjects,
            projectMembership = sessions.projectMembership,
            projectStatus = sessions.projectStatus,
            backendCapabilities = runtime.backendCapabilities,
            attachmentWorking = composer.attachmentWorking,
            search = ui.search,
            onSearch = { ui.search = it },
            agentFilter = ui.agentFilter,
            onAgentFilter = { ui.agentFilter = it },
            expandedProjects = activeExpandedProjects,
            projectsCollapsed = activeProjectsCollapsed,
            onToggleProjectsCollapsed = {
                val external = sessions.onToggleProjectsCollapsed
                if (external != null) external()
                else ui.localProjectsCollapsed = !ui.localProjectsCollapsed
            },
            onCollapseAllProjects = {
                val external = sessions.onCollapseAllProjects
                if (external != null) external()
                else ui.localExpandedProjects = collapseAllExpandedProjects()
            },
            pinnedThreads = sessions.pinnedThreads,
            unreadThreads = sessions.unreadThreads,
            queuedCountsByThread = queuedCountsByThread,
            previousThreadId = sessions.previousThreadId,
            onTogglePinThread = sessions.onTogglePinThread,
            onMarkAllRead = sessions.onMarkAllRead,
            onSwitchToPreviousThread = sessions.onSwitchToPreviousThread,
            onToggleProject = { path ->
                val external = sessions.onToggleProjectExpanded
                if (external != null) external(path)
                else ui.localExpandedProjects = toggleExpandedProject(ui.localExpandedProjects, path)
            },
            onSelect = { id ->
                onDismissFocus()
                ui.currentPane = WorkspacePane.CHAT
                ui.sessionsOpen = false
                sessions.onSelect(id)
            },
            onRefresh = sessions.onRefresh,
            onMore = sessions.onMore,
            onNewChat = onOpenNewChat,
            onNewProject = sessions.onNewProject,
            actionProjects = sessions.actionProjects,
            onDeleteProject = { ui.deletingProject = it },
            onSessionAction = onSessionAction,
            onHome = connection.onHome,
            onConnection = connection.onConnection,
            onAppSettings = connection.onAppSettings,
            onOpenGlobalSearch = {
                onDismissFocus()
                globalSearchOpen = true
            },
            connecting = connection.connecting,
            onDisconnect = connection.onDisconnect,
            onClose = {
                onDismissFocus()
                ui.sessionsOpen = false
            },
            backEnabled = ui.sessionsOpen && !globalSearchOpen,
            orchestratorRuns = orchestratorWorkspace.runs,
            activeOrchestratorRunId = orchestratorWorkspace.activeRunId,
            viewingOrchestratorPane = ui.currentPane == WorkspacePane.ORCHESTRATOR,
            hiddenThreadIds = orchestratorWorkspace.hiddenStepThreadIds,
            onOpenOrchestratorRun = { runId ->
                onDismissFocus()
                ui.sessionsOpen = false
                ui.currentPane = WorkspacePane.ORCHESTRATOR
                orchestratorWorkspace.onOpenRun(runId)
            },
            onDeleteOrchestratorRun = orchestratorWorkspace.onDeleteRun,
        )
    }
    }
    if (globalSearchOpen) {
        val searchThreads = remember(sessions.threads, sessions.titles, sessions.projectMembership, sessions.selected) {
            val base = sessions.threads.map { tid ->
                GlobalSearchThread(
                    id = tid,
                    title = sessions.titles[tid].orEmpty(),
                    projectId = sessions.projectMembership[tid].orEmpty(),
                )
            }
            if (sessions.selected.isNotBlank() && base.none { it.id == sessions.selected }) {
                listOf(
                    GlobalSearchThread(
                        id = sessions.selected,
                        title = sessions.titles[sessions.selected].orEmpty(),
                        projectId = sessions.projectMembership[sessions.selected].orEmpty(),
                    ),
                ) + base
            } else {
                base
            }
        }
        val messagesByThread = remember(activeHostVm, sessions.selected, chat.messages) {
            val cached = activeHostVm?.historyCache?.pages()
                ?.associate { (tid, page) -> tid to page.entries }
                .orEmpty()
            if (sessions.selected.isNotBlank() && chat.messages.isNotEmpty()) {
                cached + (sessions.selected to chat.messages)
            } else {
                cached
            }
        }
        val projectNameById = remember(sessions.registeredProjects) {
            sessions.registeredProjects.associate { it.id to it.name }
        }
        GlobalSearchSheet(
            query = globalSearchQuery,
            onQueryChange = { globalSearchQuery = it },
            threads = searchThreads,
            messagesByThread = messagesByThread,
            projectNameById = projectNameById,
            onOpenHit = { hit ->
                globalSearchOpen = false
                onDismissFocus()
                ui.currentPane = WorkspacePane.CHAT
                ui.sessionsOpen = false
                if (onOpenSearchHit != null) {
                    onOpenSearchHit(hit)
                } else if (hit.threadId != sessions.selected) {
                    sessions.onSelect(hit.threadId)
                }
            },
            onDismiss = { globalSearchOpen = false },
        )
    }
}

@Composable
internal fun WorkspaceSessionDrawerOverlay(
    ui: WorkspaceUiState,
    draggingSessionDrawer: () -> Boolean,
    sessionDrawerProgressValue: () -> Float,
    containerWidthPx: Float,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    checkpoints: WorkspaceCheckpointsBindings,
    git: WorkspaceGitBindings,
    previewBindings: PreviewWorkspaceBindings,
    agentOrchestratorBindings: AgentOrchestratorBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    agents: List<AgentTimeline> = emptyList(),
    agentLabel: String,
    activeWorkspace: String = "",
    usesOptionsModel: Boolean,
    usesSessionOptions: Boolean,
    usesNamedModes: Boolean,
    agyDisplayedModelId: String,
    agyModelLabel: String,
    agyMode: AntigravityOption?,
    agyOptionsCanChange: Boolean,
    modeActionEnabled: Boolean,
    handoffEnabled: Boolean,
    onDismissFocus: () -> Unit,
    onOpenModel: () -> Unit,
    defaultEffort: (String) -> String,
    composerModelLoading: Boolean = false,
    savedMessagesCount: Int = 0,
    onOpenSavedMessages: (() -> Unit)? = null,
    computerBindings: ComputerUseBindings = ComputerUseBindings(),
) {
    val currentDraggingSessionDrawer by rememberUpdatedState(draggingSessionDrawer)
    val currentSessionDrawerProgress by rememberUpdatedState(sessionDrawerProgressValue)
    val sessionDrawerAnimating by remember {
        derivedStateOf { currentDraggingSessionDrawer() || currentSessionDrawerProgress() > 0.001f }
    }
    val sessionDrawerRendered = ui.showSessionSheet || sessionDrawerAnimating
    if (!sessionDrawerRendered) return
    val appLang = LocalAppLanguage.current
    val context = LocalContext.current
    val hasExportableTranscript = remember(chat.messages, sessions.selected) {
        sessions.selected.isNotBlank() && hasExportableTranscriptEntries(chat.messages)
    }
    val sessionInsights = remember(chat.messages, runtime.sessionStatus, sessions.selected, appLang) {
        if (sessions.selected.isNotBlank()) {
            computeSessionInsights(
                messages = chat.messages,
                sessionStatus = runtime.sessionStatus,
                turnActivities = extractTurnActivities(chat.messages, appLang),
            )
        } else {
            null
        }
    }
    val transcriptTitle = sessions.titles[sessions.selected].orEmpty().ifBlank { sessions.selected }
    val defaultModelShortLabel = tr("Default", "Mặc định")
    val activeRunForThread = remember(orchestratorWorkspace.runs, sessions.selected) {
        activeOrchestratorRunForThread(orchestratorWorkspace.runs, sessions.selected)
    }
    val (agySheetModelLabel, agySheetEffortLabel) = remember(
        runtime.agyOptions,
        agyDisplayedModelId,
        agyModelLabel,
        defaultModelShortLabel,
        appLang,
    ) {
        antigravitySheetModelAndEffortLabels(runtime.agyOptions, agyDisplayedModelId, agyModelLabel, defaultModelShortLabel, appLang)
    }
    Box(
        Modifier.fillMaxSize()
            .drawBehind {
                val alpha = (0.36f * sessionDrawerProgressValue()).coerceIn(0f, 0.36f)
                if (alpha > 0f) drawRect(Color.Black.copy(alpha = alpha))
            },
    )
    Box(
        Modifier.fillMaxSize()
            .graphicsLayer {
                translationX = if (containerWidthPx > 0f) (1f - sessionDrawerProgressValue()) * containerWidthPx else 0f
            }
            .pointerInput(Unit) { detectTapGestures {} },
    ) {
        SessionConfigDrawer(
            agentId = runtime.sessionAgent,
            agentLabel = agentLabel,
            host = connection.host,
            connected = connection.connected,
            connecting = connection.connecting,
            selected = sessions.selected,
            modelLabel = if (usesOptionsModel) agySheetModelLabel else (runtime.models.firstOrNull { it.model == runtime.sessionModel }?.name?.ifBlank { null } ?: runtime.sessionModel),
            effortLabel = if (usesOptionsModel) agySheetEffortLabel else effortDisplayLabel(runtime.sessionEffort.ifBlank { defaultEffort(runtime.sessionModel) }, lang = appLang),
            modelEnabled = connection.connected && sessions.selected.isNotBlank() && (!usesOptionsModel || runtime.sessionCapabilities.sessionOptions) && !composerModelLoading,
            modelLoading = composerModelLoading,
            onOpenModel = onOpenModel,
            antigravity = usesSessionOptions,
            agyMode = agyMode,
            agyPendingMode = runtime.agyPendingMode,
            agyOptionsLoading = runtime.agyOptionsLoading,
            agyOptionsError = runtime.agyOptionsError,
            agyOptionsUncertain = runtime.agyOptionsUncertain,
            agyModeRestoreRequired = runtime.agyModeRestoreRequired,
            agyCanChange = agyOptionsCanChange,
            onSelectAgyMode = { value -> runtime.onSetAgyOption("mode", value) },
            onRefreshAgyOptions = runtime.onRefreshAgyOptions,
            showCodexMode = !usesSessionOptions && runtime.sessionCapabilities.planMode,
            namedModes = usesNamedModes,
            codexMode = runtime.sessionStatus?.mode.orEmpty(),
            codexModeEnabled = runtime.sessionCapabilities.planMode && modeActionEnabled,
            codexModeUncertain = runtime.modeUncertain,
            onCodexMode = runtime.onSessionMode,
            showPermissions = runtime.sessionCapabilities.permissionProfiles,
            onOpenPermissions = { ui.showSettings = true; runtime.onSessionPermissions("") },
            showGoal = runtime.sessionCapabilities.goals,
            onOpenGoal = { ui.showGoal = true; runtime.onGoalRefresh() },
            showCheckpoints = runtime.sessionCapabilities.checkpoints,
            checkpointsCount = checkpoints.checkpoints.size,
            onOpenCheckpoints = { ui.showCheckpoints = true; checkpoints.onRefreshCheckpoints() },
            showGit = runtime.sessionCapabilities.workspaceGit,
            gitBadge = formatWorkspaceGitBadge(git.status),
            onOpenGit = { ui.showGit = true; git.onRefreshStatus() },
            showPreview = runtime.sessionCapabilities.previewTunnel,
            previewBadge = previewBindings.activeTunnel?.target?.shortPort
                ?: previewBindings.targets.firstOrNull { it.workspaceMatch && it.listening }?.shortPort,
            onOpenPreview = {
                onDismissFocus()
                if (previewBindings.activeTunnel != null && previewBindings.codeUpdated) previewBindings.onMarkReloaded()
                ui.previewOriginPane = WorkspacePane.CHAT
                ui.currentPane = WorkspacePane.PREVIEW
                if (connection.connected) {
                    if (previewBindings.activeTunnel == null) {
                        val quickTarget = resolveAutoPreviewSuggestion(
                            targets = previewBindings.targets,
                            activeTunnel = null,
                            dismissedPorts = emptySet(),
                            recentLinks = latestAssistantPreviewLinks(chat.messages),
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
            showComputerUse = computerBindings.supported,
            computerBadge = computerBindings.state.session?.takeIf { it.isLive }?.state,
            onOpenComputerUse = {
                onDismissFocus()
                ui.currentPane = WorkspacePane.COMPUTER
                if (computerBindings.connected && !computerBindings.state.hasLoadedStatus) {
                    computerBindings.onRefreshStatus()
                }
            },
            showHandoffOrchestrator = connection.connected && runtime.backendCapabilities.orchestratorRuns && sessions.selected.isNotBlank(),
            handoffEnabled = handoffEnabled,
            handoffActiveRun = activeRunForThread,
            showExportTranscript = hasExportableTranscript,
            exportTranscriptFilename = { buildTranscriptFilename(transcriptTitle) },
            onShareTranscript = if (hasExportableTranscript) {
                {
                    val nowIso = Instant.now().toString()
                    val content = formatTranscriptMarkdown(
                        title = transcriptTitle,
                        agent = runtime.sessionAgent,
                        workspace = activeWorkspace,
                        exportedAt = nowIso,
                        entries = chat.messages,
                    )
                    shareTranscriptMarkdown(context, buildTranscriptFilename(transcriptTitle, nowIso), content)
                }
            } else null,
            onSaveTranscript = if (hasExportableTranscript && Build.VERSION.SDK_INT >= Build.VERSION_CODES.Q) {
                {
                    val nowIso = Instant.now().toString()
                    val content = formatTranscriptMarkdown(
                        title = transcriptTitle,
                        agent = runtime.sessionAgent,
                        workspace = activeWorkspace,
                        exportedAt = nowIso,
                        entries = chat.messages,
                    )
                    saveTranscriptMarkdownToDownloads(context, buildTranscriptFilename(transcriptTitle, nowIso), content)
                }
            } else null,
            savedMessagesCount = savedMessagesCount,
            onOpenSavedMessages = onOpenSavedMessages,
            sessionInsights = sessionInsights,
            onOpenHandoffOrchestrator = {
                onDismissFocus()
                if (activeRunForThread != null) {
                    ui.currentPane = WorkspacePane.ORCHESTRATOR
                    orchestratorWorkspace.onOpenRun(activeRunForThread.id)
                } else if (handoffEnabled) {
                    orchestratorWorkspace.onClearRunError()
                    val goalDefault = sessions.titles[sessions.selected].orEmpty()
                    val summaryDefault = latestAssistantSummaryForHandoff(chat.messages)
                    ui.handoffSheetArgs = goalDefault to summaryDefault
                    if (agentOrchestratorBindings.orchestratorConfig == null && !agentOrchestratorBindings.orchestratorLoading) {
                        agentOrchestratorBindings.onRefreshOrchestratorConfig()
                    }
                }
            },
            showSessionStatus = runtime.sessionCapabilities.sessionStatus,
            status = runtime.sessionStatus,
            statusLoading = runtime.sessionStatusLoading,
            statusError = runtime.sessionStatusError,
            onRefreshStatus = runtime.onRefreshSessionStatus,
            showSubagentsRow = runtime.sessionCapabilities.subagents && agents.isNotEmpty(),
            subagentsBadge = run {
                val running = agents.count { it.isActiveAgent() }
                val done = agents.size - running
                when {
                    running > 0 && done > 0 -> tr("$running running · $done done", "$running chạy · $done xong")
                    running > 0 -> tr("$running running", "$running chạy")
                    done > 0 -> tr("$done done", "$done xong")
                    else -> null
                }
            },
            onOpenSubagents = {
                onDismissFocus()
                ui.showAgentActivity = true
            },
            showAgentsOrchestrator = connection.connected && (runtime.backendCapabilities.agentAccounts || runtime.backendCapabilities.orchestratorConfig),
            agentsOrchestratorBadge = when {
                agentOrchestratorBindings.agentAccounts.isNotEmpty() -> "${agentOrchestratorBindings.agentAccounts.count { it.ready }}/${agentOrchestratorBindings.agentAccounts.size}"
                runtime.chatAgents.isNotEmpty() -> "${runtime.chatAgents.count { it.ready }}/${runtime.chatAgents.size}"
                else -> null
            },
            onOpenAgentsOrchestrator = {
                onDismissFocus()
                ui.openAgentsOrchestrator(0, "", runtime.backendCapabilities, agentOrchestratorBindings)
            },
            onHome = connection.onHome,
            onConnection = connection.onConnection,
            onAppSettings = connection.onAppSettings,
            onDisconnect = connection.onDisconnect,
            initialExpandStatus = ui.expandSessionStatusOnOpen,
            openNonce = ui.sessionDrawerOpenNonce,
            backEnabled = ui.showSessionSheet && !ui.sessionsOpen && !ui.showModel && !ui.showSettings,
            onDismiss = { ui.showSessionSheet = false },
        )
    }
}

@Composable
internal fun WorkspaceOrchestrationSheets(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    agentOrchestratorBindings: AgentOrchestratorBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    activeWorkspace: String,
) {
    if (runtime.sessionCapabilities.goals && ui.showGoal) {
        GoalDialog(
            runtime.goal, runtime.goalLoading, runtime.goalWorking, runtime.goalUncertain, runtime.goalError, connection.connected,
            runtime.onGoalRefresh, runtime.onGoalSet, runtime.onGoalClear,
        ) { ui.showGoal = false }
    }
    if (ui.showAgentsOrchestrator && (runtime.backendCapabilities.agentAccounts || runtime.backendCapabilities.orchestratorConfig)) {
        AgentOrchestratorSheet(
            connected = connection.connected,
            chatAgents = runtime.chatAgents,
            agentAccounts = agentOrchestratorBindings.agentAccounts,
            agentAccountsLoading = agentOrchestratorBindings.agentAccountsLoading,
            agentAccountsError = agentOrchestratorBindings.agentAccountsError,
            accountMutatingAgent = agentOrchestratorBindings.accountMutatingAgent,
            accountLoginPrompt = agentOrchestratorBindings.accountLoginPrompt,
            orchestratorConfig = agentOrchestratorBindings.orchestratorConfig,
            orchestratorLoading = agentOrchestratorBindings.orchestratorLoading,
            orchestratorSaving = agentOrchestratorBindings.orchestratorSaving,
            orchestratorError = agentOrchestratorBindings.orchestratorError,
            supportsAccounts = runtime.backendCapabilities.agentAccounts,
            supportsOrchestrator = runtime.backendCapabilities.orchestratorConfig,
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
                ui.showAgentsOrchestrator = false
                ui.agentsOrchestratorInitialRole = ""
            },
            initialTab = ui.agentsOrchestratorInitialTab,
            initialPickingRoleKey = ui.agentsOrchestratorInitialRole,
            backendCapabilities = runtime.backendCapabilities,
            roleModels = agentOrchestratorBindings.orchestratorRoleModels,
            roleModelsStatus = agentOrchestratorBindings.orchestratorRoleModelsStatus,
            roleModelsLoading = agentOrchestratorBindings.orchestratorRoleModelsLoading,
            roleModelsScope = agentOrchestratorBindings.orchestratorRoleModelsScope,
            workspace = activeWorkspace,
            onLoadRoleModels = agentOrchestratorBindings.onLoadOrchestratorRoleModels,
        )
    }
    ui.handoffSheetArgs?.takeIf { runtime.backendCapabilities.orchestratorRuns && sessions.selected.isNotBlank() }?.let { (initGoal, initSummary) ->
        OrchestratorHandoffSheet(
            sourceAgent = runtime.sessionAgent,
            sourceTitle = sessions.titles[sessions.selected].orEmpty(),
            initialGoal = initGoal,
            initialPlanSummary = initSummary,
            workspace = activeWorkspace,
            orchestratorConfig = agentOrchestratorBindings.orchestratorConfig,
            orchestratorLoading = agentOrchestratorBindings.orchestratorLoading,
            launching = orchestratorWorkspace.runActionBusy,
            error = orchestratorWorkspace.runError,
            onClearError = orchestratorWorkspace.onClearRunError,
            onConfigureRoles = { ui.openAgentsOrchestrator(1, "", runtime.backendCapabilities, agentOrchestratorBindings) },
            onConfigureRole = { roleKey -> ui.openAgentsOrchestrator(1, roleKey, runtime.backendCapabilities, agentOrchestratorBindings) },
            onLaunch = { goalText, planSummary, skipPlanner, skipDeployer ->
                orchestratorWorkspace.onStartRun(
                    goalText,
                    activeWorkspace,
                    sessions.projectMembership[sessions.selected].orEmpty(),
                    sessions.selected,
                    planSummary,
                    skipPlanner,
                    skipDeployer,
                ) {
                    ui.handoffSheetArgs = null
                }
            },
            onDismiss = {
                orchestratorWorkspace.onClearRunError()
                ui.handoffSheetArgs = null
            },
        )
    }
}

@Composable
internal fun WorkspaceGitOverlay(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    selectedDecisions: List<JSONObject>,
    git: WorkspaceGitBindings,
    onStageHunk: ((path: String, hunkIndex: Int, unstage: Boolean) -> Unit)? = null,
    onDiscardHunk: ((path: String, hunkIndex: Int) -> Unit)? = null,
    onQuoteToComposer: ((String) -> Unit)? = null,
    onDraftCommitWithAgent: ((List<String>) -> Unit)? = null,
    onDraftReview: ((String) -> Unit)? = null,
) {
    val activeOrchForSheet = orchestratorWorkspace.runs.firstOrNull { it.id == orchestratorWorkspace.activeRunId }
        ?: orchestratorWorkspace.runs.firstOrNull()
    val inOrchSheetScope = ui.currentPane == WorkspacePane.ORCHESTRATOR ||
        (ui.currentPane == WorkspacePane.PREVIEW && ui.previewOriginPane == WorkspacePane.ORCHESTRATOR)
    val gitAvailableHere = if (inOrchSheetScope) {
        runtime.backendCapabilities.workspaceGit && activeOrchForSheet != null
    } else {
        runtime.sessionCapabilities.workspaceGit && sessions.selected.isNotBlank()
    }
    val gitBusyHere = if (inOrchSheetScope) {
        activeOrchForSheet?.isActive == true || orchestratorWorkspace.runActionBusy
    } else chat.busy
    val gitPendingHere = if (inOrchSheetScope) {
        chat.decisions.any { d ->
            val dt = d.optString("thread_id")
            activeOrchForSheet != null && (dt == orchestratorRunNavThreadId(activeOrchForSheet.id) || dt in activeOrchForSheet.stepThreadIds)
        }
    } else selectedDecisions.isNotEmpty()
    val effectiveDraftReview = onDraftReview ?: LocalGitDraftReviewHandler.current
    val resolvedDraftReview: ((String) -> Unit)? = if (!inOrchSheetScope && effectiveDraftReview != null) {
        { reviewPrompt ->
            ui.showGit = false
            git.onClearActiveDiff()
            git.onClearFeedback()
            effectiveDraftReview(reviewPrompt)
        }
    } else null
    if (gitAvailableHere && ui.showGit) {
        WorkspaceGitSheet(
            connected = connection.connected,
            sessionBusy = gitBusyHere,
            hasPendingDecision = gitPendingHere,
            git = git,
            onDraftCommitWithAgent = if (!inOrchSheetScope && onDraftCommitWithAgent != null) {
                { stagedPaths ->
                    ui.showGit = false
                    git.onClearActiveDiff()
                    git.onClearFeedback()
                    onDraftCommitWithAgent(stagedPaths)
                }
            } else null,
            onDraftReview = resolvedDraftReview,
            onDismiss = {
                ui.showGit = false
                git.onClearActiveDiff()
                git.onClearFeedback()
            },
        )
        if (git.activeDiff != null || git.diffLoading || git.diffError.isNotBlank()) {
            GitFileDiffSheet(
                targetPath = git.diffTargetPath,
                targetStaged = git.diffTargetStaged,
                diff = git.activeDiff,
                loading = git.diffLoading,
                error = git.diffError,
                actionError = git.actionError,
                connected = connection.connected,
                sessionBusy = gitBusyHere,
                hasPendingDecision = gitPendingHere,
                mutating = git.mutating,
                status = git.status,
                onStageFiles = git.onStageFiles,
                onDiscardFile = git.onDiscardFile,
                onStageHunk = onStageHunk,
                onDiscardHunk = onDiscardHunk,
                onQuoteToComposer = if (!inOrchSheetScope && onQuoteToComposer != null) {
                    { formatted ->
                        git.onClearActiveDiff()
                        ui.showGit = false
                        git.onClearFeedback()
                        onQuoteToComposer(formatted)
                    }
                } else null,
                onDraftReview = resolvedDraftReview,
                onDismiss = git.onClearActiveDiff,
            )
        }
    }
}

@Composable
internal fun WorkspaceCheckpointsAndNewChatOverlay(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    composer: WorkspaceComposerBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    checkpoints: WorkspaceCheckpointsBindings,
    agentOrchestratorBindings: AgentOrchestratorBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    newChatAgent: String,
    newChatCapabilities: BackendCapabilities,
    agentChoicesAvailable: Boolean,
    selectedDecisions: List<JSONObject>,
    usesOptionsModel: Boolean,
    usesNamedModes: Boolean,
    agyMode: AntigravityOption?,
    agyModesSupported: Boolean,
    agyModelCanChange: Boolean,
    agyOptionsCanChange: Boolean,
    modeActionEnabled: Boolean,
    defaultEffort: (String, List<ModelOption>) -> String,
    emptyChatAgent: String = newChatAgent,
    emptyChatModels: List<ModelOption> = runtime.newChatModels,
    emptyChatModelCatalogStatus: String = runtime.newChatModelCatalogStatus,
    emptyChatScopeMatches: Boolean = true,
    appPrefs: AppPreferences? = null,
) {
    val activeOrchForSheet = orchestratorWorkspace.runs.firstOrNull { it.id == orchestratorWorkspace.activeRunId }
        ?: orchestratorWorkspace.runs.firstOrNull()
    val inOrchSheetScope = ui.currentPane == WorkspacePane.ORCHESTRATOR ||
        (ui.currentPane == WorkspacePane.PREVIEW && ui.previewOriginPane == WorkspacePane.ORCHESTRATOR)
    val checkpointsAvailableHere = if (inOrchSheetScope) {
        runtime.backendCapabilities.checkpoints && activeOrchForSheet != null
    } else {
        runtime.sessionCapabilities.checkpoints && sessions.selected.isNotBlank()
    }
    if (checkpointsAvailableHere && ui.showCheckpoints) {
        CheckpointsSheet(
            checkpoints = checkpoints.checkpoints,
            currentCheckpointId = checkpoints.currentCheckpointId,
            loading = checkpoints.checkpointsLoading,
            error = checkpoints.checkpointsError,
            unsupportedReason = checkpoints.checkpointsUnsupportedReason,
            connected = connection.connected,
            onRefresh = checkpoints.onRefreshCheckpoints,
            onSelectCheckpoint = { item ->
                ui.previewingCheckpointId = item.id
                checkpoints.onPreviewCheckpoint(item.id)
            },
            onDismiss = { ui.showCheckpoints = false },
        )
    }
    if (checkpointsAvailableHere && ui.previewingCheckpointId.isNotBlank()) {
        val targetId = ui.previewingCheckpointId
        val targetItem = checkpoints.checkpoints.firstOrNull { it.id == targetId }
        val activePreview = checkpoints.checkpointPreview?.takeIf { it.checkpointId == targetId }
        val checkpointsBusyHere = if (inOrchSheetScope) {
            activeOrchForSheet?.isActive == true || orchestratorWorkspace.runActionBusy
        } else chat.busy
        val checkpointsPendingHere = if (inOrchSheetScope) {
            chat.decisions.any { d ->
                val dt = d.optString("thread_id")
                activeOrchForSheet != null && (dt == orchestratorRunNavThreadId(activeOrchForSheet.id) || dt in activeOrchForSheet.stepThreadIds)
            }
        } else selectedDecisions.isNotEmpty()
        CheckpointPreviewDialog(
            checkpoint = targetItem,
            preview = activePreview,
            loading = checkpoints.checkpointPreviewLoading,
            error = checkpoints.checkpointPreviewError,
            restoring = checkpoints.checkpointRestoring,
            connected = connection.connected,
            busy = checkpointsBusyHere,
            hasPendingDecisions = checkpointsPendingHere,
            onRetryPreview = { checkpoints.onPreviewCheckpoint(targetId) },
            onConfirmRestore = { checkpoints.onRestoreCheckpoint(targetId) },
            onDismiss = {
                ui.previewingCheckpointId = ""
                checkpoints.onClearCheckpointPreview()
            },
        )
    }
    if (ui.newChat) {
        val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
        val useStartOptions = optionsOnlyNew && newChatCapabilities.startOptions
        val expectsModels = !optionsOnlyNew || useStartOptions
        val expectedNewChatScope = modelCatalogueCacheScope(newChatAgent, ui.newWorkspace, newChatCapabilities)
        val newChatScopeMatches = runtime.newChatModelsScope == null || runtime.newChatModelsScope == expectedNewChatScope
        val effectiveNewChatModels = if (expectsModels && newChatScopeMatches) runtime.newChatModels else emptyList()
        val effectiveNewChatLoading = expectsModels && (runtime.newChatModelsLoading || !newChatScopeMatches)
        val effectiveNewChatStatus = when {
            !expectsModels -> ""
            !newChatScopeMatches -> tr("Loading models…", "Đang tải danh sách mô hình…")
            else -> runtime.newChatModelCatalogStatus
        }
        val savedChoice = ui.newChatChoices[newChatAgent]
        val allowCustomModel = !optionsOnlyNew && newChatCapabilities.customModelInput
        val savedDefaultForNewAgent = appPrefs?.defaultModelFor(newChatAgent)
        val hostDefaultForNewAgent = if (newChatAgent == runtime.backendCapabilities.backend && runtime.hostModel.isNotBlank()) {
            ModelChoice(runtime.hostModel, runtime.hostEffort)
        } else null
        val resolvedNewChatChoice = if (!expectsModels || effectiveNewChatLoading) {
            ModelChoice()
        } else {
            resolvePreferredModelForAgent(
                explicit = savedChoice?.let { ModelChoice(it.first, it.second) },
                savedDefault = savedDefaultForNewAgent,
                hostChoice = hostDefaultForNewAgent,
                models = effectiveNewChatModels,
                allowCustom = allowCustomModel,
            )
        }
        val selectedNewChatModel = resolvedNewChatChoice.model
        val selectedNewChatEffort = resolvedNewChatChoice.effort
        val newChatAgentsLoading = connection.connecting ||
            connection.reconnecting ||
            (runtime.backendCapabilities.agentDiscovery && (runtime.agentsLoading || !runtime.agentsDiscoverAttempted))
        NewConversationDialog(
            backendCapabilities = runtime.backendCapabilities,
            newChatCapabilities = newChatCapabilities,
            chatAgents = runtime.chatAgents,
            agentChoicesAvailable = agentChoicesAvailable,
            agentsLoading = newChatAgentsLoading,
            newAgent = ui.newAgent,
            newChatAgent = newChatAgent,
            onAgentSelected = { chosenAgent ->
                ui.newAgent = chosenAgent
                composer.onNewChatScope(chosenAgent, ui.newWorkspace)
            },
            registeredProjects = sessions.registeredProjects,
            newWorkspace = ui.newWorkspace,
            newProjectId = ui.newProjectId,
            onWorkspaceSelected = { ws, proj ->
                ui.newWorkspace = ws
                ui.newProjectId = proj
                composer.onNewChatScope(newChatAgent, ws)
            },
            newChatModels = effectiveNewChatModels,
            newChatModelCatalogStatus = effectiveNewChatStatus,
            newChatModelsLoading = effectiveNewChatLoading,
            model = selectedNewChatModel,
            newEffort = selectedNewChatEffort,
            onModelSelected = { chosen ->
                ui.newChatChoices[newChatAgent] = chosen to defaultEffort(chosen, effectiveNewChatModels)
            },
            onEffortSelected = { chosenEffort ->
                ui.newChatChoices[newChatAgent] = selectedNewChatModel to chosenEffort
            },
            permissionMode = ui.permissionMode,
            onPermissionModeSelected = { ui.permissionMode = it },
            agyStartMode = ui.agyStartMode,
            onAgyStartModeSelected = { ui.agyStartMode = it },
            canSwitch = connection.connected,
            onCreate = {
                composer.onCreateWithAgent(
                    newChatAgent,
                    if (optionsOnlyNew && !useStartOptions) "" else selectedNewChatModel.trim(),
                    when {
                        useStartOptions && newChatCapabilities.sessionModes -> ui.agyStartMode
                        newChatCapabilities.permissionProfiles -> ui.permissionMode
                        else -> "host-default"
                    },
                    if (optionsOnlyNew && !useStartOptions) "" else selectedNewChatEffort,
                    if (runtime.backendCapabilities.projects) ui.newWorkspace else "",
                    if (runtime.backendCapabilities.projects) ui.newProjectId else "",
                )
                ui.newChat = false; ui.sessionsOpen = false
                ui.previewOriginPane = WorkspacePane.CHAT
                ui.currentPane = WorkspacePane.CHAT
            },
            onDismiss = {
                orchestratorWorkspace.onClearRunError()
                ui.newChat = false
            },
            onNewProject = if (runtime.backendCapabilities.projectCreation) ({
                orchestratorWorkspace.onClearRunError()
                ui.newChat = false
                ui.sessionsOpen = false
                sessions.onNewProject()
            }) else null,
            supportsOrchestratorRuns = runtime.backendCapabilities.orchestratorRuns,
            orchestratorConfig = agentOrchestratorBindings.orchestratorConfig,
            orchestratorLoading = agentOrchestratorBindings.orchestratorLoading,
            orchestratorRunBusy = orchestratorWorkspace.runActionBusy,
            orchestratorRunError = orchestratorWorkspace.runError,
            onClearOrchestratorRunError = orchestratorWorkspace.onClearRunError,
            onConfigureOrchestratorRoles = { ui.openAgentsOrchestrator(1, "", runtime.backendCapabilities, agentOrchestratorBindings) },
            onConfigureOrchestratorRole = { roleKey -> ui.openAgentsOrchestrator(1, roleKey, runtime.backendCapabilities, agentOrchestratorBindings) },
            onStartOrchestratorRun = { goalText, ws, proj, skipDeployer ->
                orchestratorWorkspace.onStartRun(goalText, ws, proj, "", "", false, skipDeployer) {
                    ui.newChat = false
                    ui.sessionsOpen = false
                }
            },
            defaultAgent = appPrefs?.defaultAgent.orEmpty(),
            onSetDefaultAgent = if (appPrefs != null) ({ nextAgent -> appPrefs.updateDefaultAgent(nextAgent) }) else null,
        )
    }
    WorkspaceSessionSettingsDialogs(
        ui = ui,
        selected = sessions.selected,
        connection = connection,
        chat = chat,
        runtime = runtime,
        selectedDecisions = selectedDecisions,
        usesOptionsModel = usesOptionsModel,
        usesNamedModes = usesNamedModes,
        agyMode = agyMode,
        agyModesSupported = agyModesSupported,
        agyModelCanChange = agyModelCanChange,
        agyOptionsCanChange = agyOptionsCanChange,
        modeActionEnabled = modeActionEnabled,
        defaultEffort = { id -> defaultEffort(id, runtime.models) },
        emptyChatAgent = emptyChatAgent,
        emptyChatModels = emptyChatModels,
        emptyChatModelCatalogStatus = emptyChatModelCatalogStatus,
        emptyChatScopeMatches = emptyChatScopeMatches,
        appPrefs = appPrefs,
    )
}

@Composable
private fun WorkspaceSessionSettingsDialogs(
    ui: WorkspaceUiState,
    selected: String,
    connection: WorkspaceConnectionBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    selectedDecisions: List<JSONObject>,
    usesOptionsModel: Boolean,
    usesNamedModes: Boolean,
    agyMode: AntigravityOption?,
    agyModesSupported: Boolean,
    agyModelCanChange: Boolean,
    agyOptionsCanChange: Boolean,
    modeActionEnabled: Boolean,
    defaultEffort: (String) -> String,
    emptyChatAgent: String,
    emptyChatModels: List<ModelOption>,
    emptyChatModelCatalogStatus: String,
    emptyChatScopeMatches: Boolean = true,
    appPrefs: AppPreferences?,
) {
    val palette = LocalModexPalette.current
    if (runtime.sessionCapabilities.permissionProfiles && ui.showSettings) SessionPermissionsDialog(
        status = runtime.sessionStatus,
        profiles = runtime.permissionProfiles,
        working = runtime.permissionsWorking,
        message = runtime.permissionsMessage,
        canApply = connection.connected && !chat.busy && !chat.historyLoading && !runtime.modeChanging && selectedDecisions.isEmpty() && !chat.planResponding,
        onRequest = runtime.onSessionPermissions,
        onClose = { ui.showSettings = false },
    )
    val agyBlockedReason = when {
        runtime.agyModeRestoreRequired -> tr(
            "Choose an execution mode first before changing model or effort.",
            "Chọn chế độ thực thi trước khi đổi mô hình hoặc mức suy luận.",
        )
        chat.historyLoading -> tr(
            "Wait for session history to finish loading.",
            "Chờ tải xong lịch sử phiên.",
        )
        selectedDecisions.isNotEmpty() -> tr(
            "Answer the pending request before changing model.",
            "Phản hồi yêu cầu đang chờ trước khi đổi mô hình.",
        )
        runtime.agyOptionsUncertain -> tr(
            "Session settings need refresh before changing.",
            "Cần làm mới cài đặt phiên trước khi thay đổi.",
        )
        else -> ""
    }
    if (ui.showModel && selected.isNotBlank() && usesOptionsModel && runtime.sessionCapabilities.sessionOptions) AntigravityOptionsDialog(
        runtime.agyOptions, runtime.agyOptionsLoading, runtime.agyOptionsError, agyModelCanChange && !runtime.agyModeRestoreRequired,
        runtime.onSetAgyOption, runtime.onRefreshAgyOptions, onClose = { ui.showModel = false },
        blockedReason = agyBlockedReason,
        canRefresh = connection.connected,
        showRefreshWhenBlocked = runtime.agyOptionsUncertain && !runtime.agyModeRestoreRequired && selectedDecisions.isEmpty(),
        pendingModel = runtime.agyPendingModel,
        canChangeOrchestratorRoles = agyOptionsCanChange && !runtime.agyModeRestoreRequired,
    )
    if (ui.showModel && (selected.isBlank() || !usesOptionsModel)) {
        val isEmpty = selected.isBlank()
        val targetAgent = if (isEmpty) emptyChatAgent else runtime.sessionAgent
        val targetCaps = runtimeCapabilities(runtime.backendCapabilities, runtime.chatAgents, targetAgent)
        val targetModels = if (isEmpty) emptyChatModels else runtime.models
        val targetStatus = if (isEmpty) emptyChatModelCatalogStatus else runtime.modelCatalogStatus
        val targetModelsLoading = connection.connecting ||
            connection.reconnecting ||
            (if (isEmpty) (runtime.newChatModelsLoading || !emptyChatScopeMatches) else runtime.modelsLoading)
        val savedDefault = appPrefs?.defaultModelFor(targetAgent)
        val allowCustom = !(targetCaps.sessionOptions && !targetCaps.turnModelOverride) && targetCaps.customModelInput
        val pickedModelMeta = targetModels.firstOrNull { it.model == ui.modelInput.trim() }
        val resolveTargetEffort: (String) -> String = { modelId ->
            if (isEmpty) {
                resolvePreferredModelForAgent(
                    explicit = null,
                    savedDefault = savedDefault,
                    hostChoice = if (targetAgent == runtime.backendCapabilities.backend && runtime.hostModel.isNotBlank()) {
                        ModelChoice(runtime.hostModel, runtime.hostEffort)
                    } else null,
                    models = targetModels,
                    allowCustom = allowCustom,
                ).let { if (it.model == modelId) it.effort else targetModels.firstOrNull { m -> m.model == modelId }?.defaultEffort.orEmpty() }
            } else defaultEffort(modelId)
        }
        LaunchedEffect(ui.showModel, targetModels, targetModelsLoading) {
            if (ui.showModel && !targetModelsLoading && ui.modelInput.isBlank() && targetModels.isNotEmpty()) {
                val resolved = resolvePreferredModelForAgent(
                    explicit = null,
                    savedDefault = savedDefault,
                    hostChoice = if (targetAgent == runtime.backendCapabilities.backend && runtime.hostModel.isNotBlank()) {
                        ModelChoice(runtime.hostModel, runtime.hostEffort)
                    } else null,
                    models = targetModels,
                    allowCustom = allowCustom,
                )
                if (resolved.model.isNotBlank()) {
                    ui.modelInput = resolved.model
                    ui.effortInput = resolved.effort
                }
            }
        }
        ModelSettingsDialog(
            onClose = { ui.showModel = false },
            actions = {
                TextButton(
                    enabled = ui.modelInput.isNotBlank() && validModelId(ui.modelInput),
                    onClick = {
                        val clean = ui.modelInput.trim()
                        if (isEmpty) {
                            ui.emptyChatChoices[targetAgent] = clean to ui.effortInput
                            appPrefs?.setDefaultModel(targetAgent, ModelChoice(clean, ui.effortInput))
                        } else {
                            runtime.onModelChoice(clean, ui.effortInput)
                        }
                        ui.showModel = false
                    },
                ) { Text(tr("Use model", "Dùng mô hình")) }
            },
            dismiss = { TextButton(onClick = { ui.showModel = false }) { Text(tr("Cancel", "Hủy")) } },
        ) {
            if (!isEmpty && chat.busy && runtime.sessionAgent == CODEX_AGENT) {
                Text(
                    tr("Applies to the next prompt after this turn finishes.", "Áp dụng cho lời nhắc tiếp theo sau khi lượt này hoàn tất."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
            ModelPicker(
                targetModels,
                targetStatus,
                ui.modelInput,
                allowCustom = allowCustom,
                loading = targetModelsLoading,
            ) {
                ui.modelInput = it
                ui.effortInput = resolveTargetEffort(it)
            }
            ReasoningControl(
                pickedModelMeta,
                ui.effortInput,
                loading = targetModelsLoading,
            ) { ui.effortInput = it }
        }
    }
}

@Composable
internal fun WorkspaceOrchestratorPaneHost(
    orchestratorWorkspace: OrchestratorWorkspaceState,
    connected: Boolean,
    decisions: List<JSONObject>,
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
    onAnswerDecision: (JSONObject, JSONObject) -> Unit,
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
    gitSupported: Boolean = false,
    gitBadge: String? = null,
    onOpenGit: () -> Unit = {},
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
        onDeleteRun = { if (activeRun != null) orchestratorWorkspace.onDeleteRun(activeRun.id) },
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
        supportsGit = gitSupported,
        previewBadge = previewBadge,
        checkpointsCount = checkpointsCount,
        gitBadge = gitBadge,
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
        onOpenGit = {
            if (activeRun != null) {
                orchestratorWorkspace.onBindRunScope(activeRun.id)
                onOpenGit()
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
