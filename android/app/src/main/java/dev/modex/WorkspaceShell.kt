package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.animation.core.Animatable
import androidx.compose.animation.core.Spring
import androidx.compose.animation.core.spring
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.input.pointer.positionChange
import androidx.compose.ui.input.pointer.util.VelocityTracker
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalFocusManager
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
import androidx.lifecycle.compose.LocalLifecycleOwner
import kotlin.math.abs
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineStart
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject

internal fun shouldShowEmptyChatAgentsSkeleton(
    selectedBlank: Boolean,
    readyAgentCount: Int,
    connecting: Boolean,
    reconnecting: Boolean,
    agentDiscovery: Boolean,
    agentsLoading: Boolean,
    agentsDiscoverAttempted: Boolean,
): Boolean =
    selectedBlank &&
        readyAgentCount <= 1 &&
        (connecting || reconnecting || (agentDiscovery && (agentsLoading || !agentsDiscoverAttempted)))

internal fun shouldShowComposerModelSkeleton(
    connecting: Boolean,
    reconnecting: Boolean,
    historyLoading: Boolean,
    isEmptyChat: Boolean,
    emptyChatAgentsLoading: Boolean,
    emptyChatUsesStartModels: Boolean,
    emptyChatModelsLoading: Boolean,
    emptyChatScopeMatches: Boolean,
    emptyChatModelsEmpty: Boolean,
    usesOptionsModel: Boolean,
    agyOptionsLoading: Boolean,
    hasAgyModelOption: Boolean,
    sessionModelsLoading: Boolean,
    sessionModelsEmpty: Boolean,
): Boolean {
    if (connecting || reconnecting || historyLoading) return true
    if (isEmptyChat) {
        return emptyChatAgentsLoading ||
            (emptyChatUsesStartModels && (emptyChatModelsLoading || !emptyChatScopeMatches) && emptyChatModelsEmpty)
    }
    if (usesOptionsModel) {
        return agyOptionsLoading && !hasAgyModelOption
    }
    return sessionModelsLoading && sessionModelsEmpty
}

@Composable
internal fun ChatWorkspace(
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings = WorkspaceSessionListBindings(),
    chat: WorkspaceChatFeedBindings = WorkspaceChatFeedBindings(),
    composer: WorkspaceComposerBindings = WorkspaceComposerBindings(),
    runtime: WorkspaceRuntimeControlsBindings = WorkspaceRuntimeControlsBindings(),
    checkpoints: WorkspaceCheckpointsBindings = WorkspaceCheckpointsBindings(),
    git: WorkspaceGitBindings = WorkspaceGitBindings(),
    previewBindings: PreviewWorkspaceBindings = PreviewWorkspaceBindings(),
    computerBindings: ComputerUseBindings = ComputerUseBindings(),
    agentOrchestratorBindings: AgentOrchestratorBindings = AgentOrchestratorBindings(),
    hostReloadBindings: HostReloadBindings = HostReloadBindings(),
    orchestratorWorkspace: OrchestratorWorkspaceState = OrchestratorWorkspaceState(),
    activeHostVm: ModexViewModel? = null,
) {
    val host = connection.host
    val connected = connection.connected
    val selected = sessions.selected
    val activeDraftThread = sessions.draftThread.ifBlank { selected }
    val activeHeaderAgent = if (selected.isNotBlank()) runtime.sessionAgent else sessions.threadAgents[activeDraftThread] ?: runtime.sessionAgent
    val backendCapabilities = runtime.backendCapabilities
    val sessionCapabilities = runtime.sessionCapabilities
    val usesSessionOptions = sessionCapabilities.sessionOptions
    val usesOptionsModel = usesSessionOptions && !sessionCapabilities.turnModelOverride
    val usesNamedModes = !usesSessionOptions && sessionCapabilities.planMode &&
        (sessionCapabilities.sessionModes || runtime.sessionStatus?.availableModes.orEmpty().isNotEmpty())
    val agyModel = runtime.agyOptions.firstOrNull { it.id == "model" }
    val appContext = LocalContext.current.applicationContext as? ModexApplication
    val appPrefsEarly = appContext?.appPrefs
    val queuedCountsByThread = remember(activeHostVm?.followUpQueues) {
        activeHostVm?.followUpQueues
            ?.mapValues { it.value.items.size }
            ?.filterValues { it > 0 }
            .orEmpty()
    }
    val agyDisplayedModelId = when {
        runtime.agyOptionsLoading && runtime.agyOptionsError.isBlank() && runtime.agyPendingModel.isNotBlank() ->
            runtime.agyPendingModel
        !agyModel?.current.isNullOrBlank() -> agyModel!!.current
        usesOptionsModel && runtime.sessionModel.isNotBlank() -> runtime.sessionModel
        usesOptionsModel -> appPrefsEarly?.defaultModelFor(activeHeaderAgent)?.model.orEmpty()
        else -> ""
    }
    val agyModelLabel = agyModel?.values?.get(agyDisplayedModelId)?.takeIf(String::isNotBlank)
        ?: agyModel?.currentLabel?.takeIf(String::isNotBlank)
        ?: runtime.models.firstOrNull { it.model == agyDisplayedModelId }?.name?.takeIf(String::isNotBlank)
        ?: runtime.newChatModels.firstOrNull { it.model == agyDisplayedModelId }?.name?.takeIf(String::isNotBlank)
        ?: ""
    val agyModesSupported = usesSessionOptions && sessionCapabilities.sessionModes
    val agyMode = runtime.agyOptions.firstOrNull { agyModesSupported && it.id == "mode" }
    val agentLabel = runtime.chatAgents.firstOrNull { it.id == activeHeaderAgent }?.label
        ?: runtimeCapabilities(backendCapabilities, runtime.chatAgents, activeHeaderAgent).label
    val activeWorkspace = composer.selectedWorkspace.ifBlank { sessions.threadWorkspaces[activeDraftThread].orEmpty() }
        .ifBlank { runtime.sessionStatus?.workspace.orEmpty() }
        .ifBlank {
            sessions.projectMembership[activeDraftThread]?.let { pid ->
                sessions.registeredProjects.firstOrNull { it.id == pid }?.roots?.firstOrNull().orEmpty()
            }.orEmpty()
        }
    val activeProjectName = remember(activeWorkspace, sessions.registeredProjects, sessions.projectMembership, activeDraftThread) {
        val memberId = sessions.projectMembership[activeDraftThread]
        sessions.registeredProjects.firstOrNull { it.id == memberId }?.name
            ?: activeWorkspace.takeIf { it.isNotBlank() }?.let(::projectName)
            ?: ""
    }
    fun targetCapabilities(threadId: String): BackendCapabilities {
        val threadRuntime = sessions.threadAgents[threadId] ?: connectionThreadAgent(backendCapabilities, JSONObject().put("id", threadId))
        return runtimeCapabilities(backendCapabilities, runtime.chatAgents, threadRuntime)
    }

    val ui = rememberWorkspaceUiState(connection, sessions, runtime, activeDraftThread)
    val scope = rememberCoroutineScope()
    val focus = remember { FocusRequester() }
    val focusManager = LocalFocusManager.current
    val keyboard = LocalSoftwareKeyboardController.current
    val imeInsets = WindowInsets.ime
    val imeDensity = LocalDensity.current
    val localDrafts = remember(host) { mutableStateMapOf<String, PromptDraft>() }

    fun dismissComposerFocus() {
        ui.restoreComposerKeyboard = false
        focusManager.clearFocus()
        keyboard?.hide()
    }
    fun hideKeyboardForComposerPicker() {
        if (!ui.sessionsOpen && !ui.showSessionSheet && imeInsets.getBottom(imeDensity) > 0) {
            ui.restoreComposerKeyboard = true
        }
        focusManager.clearFocus()
        keyboard?.hide()
    }
    LaunchedEffect(
        ui.showAgyMode,
        ui.showOpenCodeMode,
        ui.showModel,
        ui.showAddSheet,
        ui.sessionsOpen,
        ui.showSessionSheet,
        ui.currentPane,
    ) {
        if (ui.sessionsOpen || ui.showSessionSheet || ui.currentPane != WorkspacePane.CHAT) {
            ui.restoreComposerKeyboard = false
            return@LaunchedEffect
        }
        if (!ui.showAgyMode && !ui.showOpenCodeMode && !ui.showModel && !ui.showAddSheet && ui.restoreComposerKeyboard) {
            ui.restoreComposerKeyboard = false
            withFrameNanos { }
            if (!ui.sessionsOpen && !ui.showSessionSheet && ui.currentPane == WorkspacePane.CHAT) {
                runCatching { focus.requestFocus() }
                keyboard?.show()
            }
        }
    }
    fun openSessions() {
        dismissComposerFocus()
        ui.showSessionSheet = false
        ui.sessionsOpen = true
        if (connected) {
            sessions.onOpenSessions()
            if (backendCapabilities.orchestratorRuns) orchestratorWorkspace.onRefreshRuns()
        }
    }
    fun sessionAction(action: String, id: String) {
        when (action) {
            "delete" -> ui.deleting = id
            "rename" -> { ui.renaming = id; ui.renameInput = sessions.titles[id].orEmpty() }
            else -> sessions.onSessionAction(action, id, false)
        }
    }
    val draft = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread]) ?: PromptDraft()
    val prompt = draft.text
    fun updatePrompt(text: String, added: PromptReference? = null) {
        if (text != prompt) composer.onClearAttachmentError()
        val current = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread])?.references.orEmpty()
        val references = if (added == null) current else {
            current.filterNot { it.kind == added.kind && it.name == added.name } + added
        }
        val next = PromptDraft(text, referencesInText(text, references.take(8)))
        if (composer.promptDrafts != null) composer.promptDrafts.update(activeDraftThread, next)
        else if (next.text.isEmpty() && next.references.isEmpty()) localDrafts.remove(activeDraftThread)
        else localDrafts[activeDraftThread] = next
    }
    fun removeReference(target: PromptReference) {
        val currentDraft = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread]) ?: PromptDraft()
        val nextRefs = currentDraft.references.filterNot { it.kind == target.kind && it.path == target.path }
        val next = PromptDraft(currentDraft.text, nextRefs)
        if (composer.promptDrafts != null) composer.promptDrafts.update(activeDraftThread, next)
        else if (next.text.isEmpty() && next.references.isEmpty()) localDrafts.remove(activeDraftThread)
        else localDrafts[activeDraftThread] = next
    }
    fun clearBrowserTabs() {
        val currentDraft = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread]) ?: return
        val nextRefs = currentDraft.references.filterNot { it.kind == "browser_tab" }
        if (nextRefs.size == currentDraft.references.size) return
        val next = PromptDraft(currentDraft.text, nextRefs)
        if (composer.promptDrafts != null) composer.promptDrafts.update(activeDraftThread, next)
        else if (next.text.isEmpty() && next.references.isEmpty()) localDrafts.remove(activeDraftThread)
        else localDrafts[activeDraftThread] = next
    }
    fun restoreBrowserTabs(tabs: List<PromptReference>) {
        val tabRefs = tabs.filter { it.kind == "browser_tab" }
        if (tabRefs.isEmpty()) return
        val currentDraft = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread]) ?: PromptDraft()
        val mergedRefs = (currentDraft.references + tabRefs).distinctBy { it.kind to it.path }.take(8)
        val next = PromptDraft(currentDraft.text, mergedRefs)
        if (composer.promptDrafts != null) composer.promptDrafts.update(activeDraftThread, next)
        else localDrafts[activeDraftThread] = next
    }
    fun applyEdit(text: String) {
        updatePrompt(text)
        scope.launch { focus.requestFocus(); keyboard?.show() }
    }
    fun quoteToComposer(quote: String) {
        if (quote.isBlank()) return
        val currentText = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread])?.text.orEmpty()
        updatePrompt(appendQuoteToDraft(currentText, quote))
        ui.restoreComposerKeyboard = false
        scope.launch {
            withFrameNanos { }
            withFrameNanos { }
            runCatching { focus.requestFocus() }
            keyboard?.show()
        }
    }
    fun draftCommitToComposer(stagedPaths: List<String>) {
        val snippet = buildDraftCommitPrompt(stagedPaths)
        val currentText = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread])?.text.orEmpty()
        val nextText = if (currentText.isBlank()) snippet else "${currentText.trimEnd()}\n\n$snippet"
        updatePrompt(nextText)
        ui.restoreComposerKeyboard = false
        scope.launch {
            withFrameNanos { }
            withFrameNanos { }
            runCatching { focus.requestFocus() }
            keyboard?.show()
        }
    }
    fun draftReviewToComposer(reviewPrompt: String) {
        val trimmed = reviewPrompt.trim()
        if (trimmed.isEmpty()) return
        val currentText = (composer.promptDrafts?.get(activeDraftThread) ?: localDrafts[activeDraftThread])?.text.orEmpty()
        val nextText = if (currentText.isBlank()) trimmed else "${currentText.trimEnd()}\n\n$trimmed"
        updatePrompt(nextText)
        ui.showGit = false
        git.onClearActiveDiff()
        git.onClearFeedback()
        ui.restoreComposerKeyboard = false
        scope.launch {
            withFrameNanos { }
            withFrameNanos { }
            runCatching { focus.requestFocus() }
            keyboard?.show()
        }
    }
    val rawContext = LocalContext.current
    val bookmarkStore = remember(appContext, rawContext) {
        appContext?.messageBookmarks ?: MessageBookmarkStore(rawContext.applicationContext)
    }
    val bookmarkHostKey = activeHostVm?.storageName?.takeIf(String::isNotBlank) ?: connection.host.trim()
    val bookmarkVersion = bookmarkStore.version
    val threadBookmarks = remember(bookmarkStore, bookmarkVersion, bookmarkHostKey, selected) {
        if (selected.isNotBlank()) bookmarkStore.listForThread(bookmarkHostKey, selected) else emptyList()
    }
    val bookmarkedIds = remember(threadBookmarks) {
        threadBookmarks.mapTo(HashSet(threadBookmarks.size)) { it.messageId }
    }
    var pendingMessageJump by remember(connection.host) { mutableStateOf<Triple<String, String, String>?>(null) }

    WorkspaceInlineDialogsOverlay(
        ui = ui,
        connection = connection,
        sessions = sessions,
        composer = composer,
        runtime = runtime,
        targetCapabilities = { targetCapabilities(it) },
        onApplyEdit = { applyEdit(it) },
        onQuoteToComposer = { quoteToComposer(it) },
    )

    val appPrefs = (LocalContext.current.applicationContext as? ModexApplication)?.appPrefs
    val defaultAgent = defaultChatAgent(backendCapabilities)
    val preferredDefaultAgent = appPrefs?.defaultAgent.orEmpty()
        .takeIf { id -> id.isNotBlank() && runtime.chatAgents.any { it.id == id && it.ready } }
        ?: defaultAgent.takeIf { id -> !backendCapabilities.agentDiscovery || runtime.chatAgents.any { it.id == id && it.ready } }
        ?: runtime.chatAgents.firstOrNull { it.ready }?.id
        ?: defaultAgent
    val agentChoicesAvailable = backendCapabilities.agentDiscovery && runtime.chatAgents.map { it.id }.distinct().size > 1
    val newChatAgent = if (agentChoicesAvailable) safeChatAgent(ui.newAgent, preferredDefaultAgent, runtime.chatAgents) else preferredDefaultAgent
    val newChatCapabilities = runtimeCapabilities(backendCapabilities, runtime.chatAgents, newChatAgent)
    val emptyChatAgent = preferredDefaultAgent
    val emptyChatCapabilities = runtimeCapabilities(backendCapabilities, runtime.chatAgents, emptyChatAgent)
    val emptyChatReady = !backendCapabilities.agentDiscovery || runtime.chatAgents.any { it.id == emptyChatAgent && it.ready }
    val emptyChatOptionsOnly = emptyChatCapabilities.sessionOptions && !emptyChatCapabilities.turnModelOverride
    val emptyChatUsesStartModels = !emptyChatOptionsOnly || emptyChatCapabilities.startOptions
    val expectedEmptyChatScope = modelCatalogueCacheScope(emptyChatAgent, activeWorkspace, emptyChatCapabilities)
    val emptyChatScopeMatches = runtime.newChatModelsScope == null || runtime.newChatModelsScope == expectedEmptyChatScope
    val emptyChatModels = if (emptyChatUsesStartModels && emptyChatScopeMatches) runtime.newChatModels else emptyList()
    val emptyChatModelCatalogStatus = if (!emptyChatUsesStartModels) "" else if (!emptyChatScopeMatches) tr("Loading models…", "Đang tải danh sách mô hình…") else runtime.newChatModelCatalogStatus
    val effectiveEmptyChatAgents = if (
        backendCapabilities.agentDiscovery ||
        ((connection.connecting || connection.reconnecting) && runtime.chatAgents.count { it.ready } > 1)
    ) runtime.chatAgents else emptyList()
    val emptyChatAgentsLoading = shouldShowEmptyChatAgentsSkeleton(
        selectedBlank = selected.isBlank(),
        readyAgentCount = effectiveEmptyChatAgents.count { it.ready },
        connecting = connection.connecting,
        reconnecting = connection.reconnecting,
        agentDiscovery = backendCapabilities.agentDiscovery,
        agentsLoading = runtime.agentsLoading,
        agentsDiscoverAttempted = runtime.agentsDiscoverAttempted,
    )
    val emptyChatAgentsRefreshing = selected.isBlank() &&
        effectiveEmptyChatAgents.count { it.ready } > 1 &&
        (connection.connecting || connection.reconnecting || runtime.agentsLoading)
    val emptyChatHostDefault = if (emptyChatAgent == backendCapabilities.backend && runtime.hostModel.isNotBlank()) {
        ModelChoice(runtime.hostModel, runtime.hostEffort)
    } else null
    val emptyChatChoicePending = connection.connecting ||
        connection.reconnecting ||
        emptyChatAgentsLoading ||
        (emptyChatUsesStartModels && (runtime.newChatModelsLoading || !emptyChatScopeMatches) && emptyChatModels.isEmpty())
    val emptyChatChoice = if (emptyChatChoicePending) {
        ModelChoice()
    } else {
        resolvePreferredModelForAgent(
            explicit = ui.emptyChatChoices[emptyChatAgent]?.let { ModelChoice(it.first, it.second) },
            savedDefault = appPrefs?.defaultModelFor(emptyChatAgent),
            hostChoice = emptyChatHostDefault,
            models = emptyChatModels,
            allowCustom = !emptyChatOptionsOnly && emptyChatCapabilities.customModelInput,
        )
    }
    val isEmptyChatTop = selected.isBlank() && !connection.reconnecting && !(connection.connecting && activeDraftThread.isNotBlank())
    val composerModelLoading = shouldShowComposerModelSkeleton(
        connecting = connection.connecting,
        reconnecting = connection.reconnecting,
        historyLoading = chat.historyLoading,
        isEmptyChat = isEmptyChatTop,
        emptyChatAgentsLoading = emptyChatAgentsLoading,
        emptyChatUsesStartModels = emptyChatUsesStartModels,
        emptyChatModelsLoading = runtime.newChatModelsLoading,
        emptyChatScopeMatches = emptyChatScopeMatches,
        emptyChatModelsEmpty = emptyChatModels.isEmpty(),
        usesOptionsModel = usesOptionsModel,
        agyOptionsLoading = runtime.agyOptionsLoading,
        hasAgyModelOption = agyModel != null,
        sessionModelsLoading = runtime.modelsLoading,
        sessionModelsEmpty = runtime.models.isEmpty(),
    )
    LaunchedEffect(connected, selected, emptyChatAgent, activeWorkspace, emptyChatReady) {
        if (connected && selected.isBlank() && emptyChatReady) {
            composer.onNewChatScope(emptyChatAgent, activeWorkspace)
        }
    }
    LaunchedEffect(selected) {
        if (selected.isNotBlank()) {
            ui.emptyChatPlanMode = false
        }
    }
    fun openNewChat(workspace: String = "", projectId: String = "") {
        orchestratorWorkspace.onClearRunError()
        ui.newWorkspace = workspace; ui.newProjectId = projectId; ui.newChat = true
        if (backendCapabilities.orchestratorConfig && agentOrchestratorBindings.orchestratorConfig == null && !agentOrchestratorBindings.orchestratorLoading) {
            agentOrchestratorBindings.onRefreshOrchestratorConfig()
        }
    }
    LaunchedEffect(sessions.openNewChatProject?.first) {
        val pending = sessions.openNewChatProject ?: return@LaunchedEffect
        val project = pending.second
        openNewChat(workspace = project.roots.firstOrNull().orEmpty(), projectId = project.id)
        sessions.onConsumeOpenNewChatProject(pending.first)
    }
    LaunchedEffect(ui.newChat) {
        if (ui.newChat) {
            ui.permissionMode = "host-default"
            ui.agyStartMode = "default"
            ui.newAgent = preferredDefaultAgent
        }
    }
    LaunchedEffect(ui.newChat, runtime.chatAgents, newChatAgent) {
        if (ui.newChat && ui.newAgent != newChatAgent) ui.newAgent = newChatAgent
    }
    LaunchedEffect(ui.newChat, newChatAgent, ui.newWorkspace, newChatCapabilities.startOptions, newChatCapabilities.requiresStartModel) {
        if (ui.newChat) composer.onNewChatScope(newChatAgent, ui.newWorkspace)
    }
    fun defaultEffort(id: String, catalogue: List<ModelOption> = runtime.models) =
        if (id == runtime.hostModel && runtime.hostEffort.isNotBlank()) runtime.hostEffort
        else catalogue.firstOrNull { it.model == id }?.defaultEffort.orEmpty()
    fun openModel() {
        if (selected.isBlank()) {
            if (!emptyChatUsesStartModels) return
            hideKeyboardForComposerPicker()
            ui.modelInput = emptyChatChoice.model
            ui.effortInput = emptyChatChoice.effort
            ui.showModel = true
            return
        }
        if (usesOptionsModel) {
            if (sessionCapabilities.sessionOptions) {
                hideKeyboardForComposerPicker()
                if (runtime.agyOptions.isEmpty() || runtime.agyOptionsUncertain || runtime.agyOptionsError.isNotBlank()) {
                    runtime.onRefreshAgyOptions()
                }
                ui.showModel = true
            }
            return
        }
        hideKeyboardForComposerPicker()
        ui.modelInput = runtime.sessionModel
        ui.effortInput = runtime.sessionEffort.ifBlank { defaultEffort(runtime.sessionModel) }
        ui.showModel = true
    }

    val activeOrchRunNow = orchestratorWorkspace.runs.firstOrNull { it.id == orchestratorWorkspace.activeRunId }
        ?: orchestratorWorkspace.runs.firstOrNull()
    WorkspaceNavigationEffects(
        ui = ui,
        connection = connection,
        sessions = sessions,
        chat = chat,
        runtime = runtime,
        previewBindings = previewBindings,
        computerBindings = computerBindings,
        orchestratorWorkspace = orchestratorWorkspace,
        activeOrchRunNow = activeOrchRunNow,
        onDismissFocus = { dismissComposerFocus() },
    )

    val appLang = LocalAppLanguage.current
    val agents = remember(chat.messages, chat.activeTurnId, connected, chat.historyLoading, appLang) {
        agentTimeline(chat.messages, chat.activeTurnId, connected && !chat.historyLoading, appLang)
    }
    WorkspaceAgentActivityOverlay(
        ui = ui,
        connection = connection,
        sessions = sessions,
        chat = chat,
        composer = composer,
        runtime = runtime,
        previewBindings = previewBindings,
        orchestratorWorkspace = orchestratorWorkspace,
        agents = agents,
        activeOrchRunNow = activeOrchRunNow,
        onDismissFocus = { dismissComposerFocus() },
    )

    val selectedDecisions = chat.decisions.filter { selected.isNotBlank() && it.optString("thread_id") == selected }
    val handoffEnabled = connected && !chat.busy && !chat.stopping && selectedDecisions.isEmpty() && !chat.historyLoading && !chat.planResponding
    val canOperateSession = connected && !chat.historyLoading
    val modeActionEnabled = canOperateSession && selected.isNotBlank() && selectedDecisions.isEmpty() &&
        !runtime.modeChanging && !runtime.sessionStatusLoading && (!chat.busy || runtime.modeUncertain)
    val agyModelCanChange = canOperateSession && selected.isNotBlank() && selectedDecisions.isEmpty() && !runtime.agyOptionsUncertain
    val agyOptionsCanChange = agyModelCanChange && !chat.busy
    fun openSessionSheet(expandStatus: Boolean = false, resetNonce: Boolean = true) {
        dismissComposerFocus()
        ui.sessionsOpen = false
        if (resetNonce) {
            ui.expandSessionStatusOnOpen = expandStatus
            ui.sessionDrawerOpenNonce += 1
        }
        ui.showSessionSheet = true
        if (selected.isNotBlank() && sessionCapabilities.sessionStatus) {
            if (runtime.sessionStatus == null) runtime.onSessionStatus() else runtime.onSilentSessionStatus()
        }
        if (selected.isNotBlank() && usesSessionOptions && runtime.agyOptions.isEmpty()) runtime.onRefreshAgyOptions()
    }
    WorkspaceStatusPollingEffect(ui = ui, connection = connection, sessions = sessions, chat = chat, runtime = runtime, usesSessionOptions = usesSessionOptions)

    val runningSubagents = remember(agents) { agents.count { it.status in setOf("running", "pendingInit") } }
    val effectiveSubagents = maxOf(chat.activeSubagentsCount, runningSubagents)
    val networkStatus = appContext?.networkStatus ?: DeviceNetworkStatus.ONLINE
    val connectionStatus = when {
        !connected && !networkStatus.hasValidatedInternet -> tr("No internet", "Không có Internet")
        connection.reconnecting -> tr("Reconnecting…", "Đang kết nối lại…")
        connection.connecting -> tr("Connecting…", "Đang kết nối…")
        !connected -> tr("Disconnected", "Đã ngắt kết nối")
        connection.usingRelay -> tr("Connected · Relay", "Đã kết nối · Relay")
        else -> tr("Connected · SSH", "Đã kết nối · SSH")
    }
    val status = when {
        !connected && sessions.offlineViewingThread.isNotBlank() ->
            tr("Offline · Cached (read-only)", "Ngoại tuyến · Bản lưu (chỉ đọc)")
        connection.reconnecting || connection.connecting || !connected -> connectionStatus
        chat.historyLoading -> tr("Loading history…", "Đang tải lịch sử…")
        chat.busy && chat.executionPhase == ExecutionPhase.WAITING_SUBAGENTS ->
            if (effectiveSubagents <= 1) tr("Waiting for subagent…", "Đang chờ tác nhân phụ…")
            else tr("Waiting for $effectiveSubagents subagents…", "Đang chờ $effectiveSubagents tác nhân phụ…")
        chat.busy && chat.executionPhase == ExecutionPhase.WAITING_DECISION -> tr("Waiting for approval…", "Đang chờ duyệt…")
        chat.busy -> tr("Working…", "Đang làm việc…")
        else -> connectionStatus
    }

    val sidebarProgress = remember { Animatable(if (ui.sessionsOpen) 1f else 0f, visibilityThreshold = 0.0005f) }
    var draggingSidebar by remember { mutableStateOf(false) }
    val sessionDrawerProgress = remember { Animatable(if (ui.showSessionSheet) 1f else 0f, visibilityThreshold = 0.0005f) }
    var draggingSessionDrawer by remember { mutableStateOf(false) }
    var containerWidthPx by remember { mutableFloatStateOf(0f) }
    val swipeGuard = remember { SidebarSwipeGuard() }
    var activeSettleJob by remember { mutableStateOf<Job?>(null) }
    var settledTarget by remember { mutableStateOf<Float?>(null) }
    var activeSessionDrawerSettleJob by remember { mutableStateOf<Job?>(null) }
    var settledSessionDrawerTarget by remember { mutableStateOf<Float?>(null) }
    val density = LocalDensity.current
    val flingThresholdPx = remember(density) { with(density) { 420.dp.toPx() } }
    val rightEdgeExclusionPx = remember(density) { with(density) { RIGHT_EDGE_BACK_EXCLUSION_DP.dp.toPx() } }
    val sidebarSpring = remember { spring<Float>(dampingRatio = Spring.DampingRatioNoBouncy, stiffness = Spring.StiffnessMediumLow) }

    fun settleSidebar(target: Float, initialVelocity: Float = 0f) {
        activeSettleJob?.cancel()
        if (sidebarProgress.value == target && !sidebarProgress.isRunning) {
            activeSettleJob = null; settledTarget = target; return
        }
        settledTarget = target
        activeSettleJob = scope.launch(start = CoroutineStart.UNDISPATCHED) {
            sidebarProgress.animateTo(targetValue = target, animationSpec = sidebarSpring, initialVelocity = initialVelocity)
        }
    }
    fun settleSessionDrawer(target: Float, initialVelocity: Float = 0f) {
        activeSessionDrawerSettleJob?.cancel()
        if (sessionDrawerProgress.value == target && !sessionDrawerProgress.isRunning) {
            activeSessionDrawerSettleJob = null; settledSessionDrawerTarget = target; return
        }
        settledSessionDrawerTarget = target
        activeSessionDrawerSettleJob = scope.launch(start = CoroutineStart.UNDISPATCHED) {
            sessionDrawerProgress.animateTo(targetValue = target, animationSpec = sidebarSpring, initialVelocity = initialVelocity)
        }
    }
    LaunchedEffect(ui.sessionsOpen, draggingSidebar) {
        if (!draggingSidebar) {
            val target = if (ui.sessionsOpen) 1f else 0f
            if (settledTarget != target || (!sidebarProgress.isRunning && sidebarProgress.value != target)) settleSidebar(target)
        }
    }
    LaunchedEffect(ui.showSessionSheet, ui.sessionDrawerOpenNonce, draggingSessionDrawer) {
        if (!draggingSessionDrawer) {
            val target = if (ui.showSessionSheet) 1f else 0f
            if (settledSessionDrawerTarget != target || (!sessionDrawerProgress.isRunning && sessionDrawerProgress.value != target)) settleSessionDrawer(target)
        }
    }

    val latestSessionsOpen by rememberUpdatedState(ui.sessionsOpen)
    val latestSessionMenuOpen by rememberUpdatedState(ui.showSessionSheet)
    val latestCurrentPane by rememberUpdatedState(ui.currentPane)
    val latestAgentConvOpen by rememberUpdatedState(chat.agentConversation?.agent != null)
    val latestOpenSessions by rememberUpdatedState { openSessions() }
    val latestCloseSessions by rememberUpdatedState { dismissComposerFocus(); ui.sessionsOpen = false }
    val latestStartSessionMenuSwipe by rememberUpdatedState { ui.expandSessionStatusOnOpen = false; ui.sessionDrawerOpenNonce += 1 }
    val latestOpenSessionMenuFromSwipe by rememberUpdatedState { openSessionSheet(expandStatus = false, resetNonce = false) }
    val latestCloseSessionMenu by rememberUpdatedState { dismissComposerFocus(); ui.showSessionSheet = false }
    val latestDismissFocus by rememberUpdatedState { dismissComposerFocus() }

    val activeTitle = sessions.titles[selected]
    LaunchedEffect(
        appContext,
        connected,
        selected,
        activeTitle,
        chat.busy,
        chat.stopping,
        chat.executionPhase,
        chat.activeSubagentsCount,
        chat.historyLoading,
    ) {
        appContext?.refreshConnectionNotification()
    }
    val activeIsPlanMode = when {
        selected.isBlank() -> emptyChatCapabilities.planMode && ui.emptyChatPlanMode
        usesSessionOptions -> agyModesSupported && agyMode?.current.equals("plan", ignoreCase = true)
        else -> runtime.sessionStatus?.mode.equals("plan", ignoreCase = true)
    }
    val palette = LocalModexPalette.current
    val chatBackdrop = rememberLiquidGlassBackdropState()

    CompositionLocalProvider(LocalSidebarSwipeGuard provides swipeGuard) {
        Box(
            Modifier.fillMaxSize()
                .then(
                    if (ui.currentPane == WorkspacePane.CHAT && chatBackdrop.active) {
                        Modifier.background(palette.base)
                    } else {
                        Modifier.modexAmbientGlassBackdrop(
                            sessionKey = selected,
                            isPlanMode = activeIsPlanMode,
                            isWorking = chat.busy,
                        )
                    },
                )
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
                        var totalDx = 0f; var totalDy = 0f; var dragOffsetPx = 0f
                        var lockedDrawer = WorkspaceDrawer.NONE; var opening = false; var cancelled = false
                        var startProgress = 0f; var draggedProgress = 0f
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
                                    totalDx += delta.x; totalDy += delta.y
                                    velocityTracker.addPosition(change.uptimeMillis, change.position)
                                    val absX = abs(totalDx); val absY = abs(totalDy)
                                    if (absY > touchSlop && absY >= absX) break
                                    if (absX > touchSlop) {
                                        val activeDrawer = when {
                                            latestSessionsOpen -> WorkspaceDrawer.SESSIONS
                                            latestSessionMenuOpen -> WorkspaceDrawer.SESSION_MENU
                                            else -> WorkspaceDrawer.NONE
                                        }
                                        if (activeDrawer == WorkspaceDrawer.NONE && (latestCurrentPane == WorkspacePane.PREVIEW || latestCurrentPane == WorkspacePane.COMPUTER || latestAgentConvOpen)) break
                                        if (activeDrawer != WorkspaceDrawer.SESSION_MENU && swipeGuard.shouldYield(totalDx)) break
                                        val resolved = resolveWorkspaceSwipeDrawer(
                                            activeDrawer = activeDrawer, totalDx = totalDx, totalDy = totalDy, touchSlop = touchSlop,
                                            downX = downX, widthPx = widthPx, rightEdgeExclusionPx = rightEdgeExclusionPx,
                                            allowSessionMenu = latestCurrentPane == WorkspacePane.CHAT && !latestAgentConvOpen,
                                        ) ?: break
                                        lockedDrawer = resolved.first; opening = resolved.second
                                        dragOffsetPx = sidebarSwipeInitialDragOffset(totalDx, touchSlop)
                                        latestDismissFocus(); change.consume()
                                        if (lockedDrawer == WorkspaceDrawer.SESSIONS) {
                                            draggingSidebar = true; activeSettleJob?.cancel(); activeSettleJob = null; settledTarget = null
                                            startProgress = sidebarProgress.value
                                            draggedProgress = (startProgress + dragOffsetPx / widthPx).coerceIn(0f, 1f)
                                            val initialNext = draggedProgress
                                            scope.launch(start = CoroutineStart.UNDISPATCHED) { sidebarProgress.snapTo(initialNext) }
                                        } else {
                                            if (opening) latestStartSessionMenuSwipe()
                                            draggingSessionDrawer = true; activeSessionDrawerSettleJob?.cancel()
                                            activeSessionDrawerSettleJob = null; settledSessionDrawerTarget = null
                                            startProgress = sessionDrawerProgress.value
                                            draggedProgress = (startProgress - dragOffsetPx / widthPx).coerceIn(0f, 1f)
                                            val initialNext = draggedProgress
                                            scope.launch(start = CoroutineStart.UNDISPATCHED) { sessionDrawerProgress.snapTo(initialNext) }
                                        }
                                    }
                                } else {
                                    if (change.isConsumed) { cancelled = true; break }
                                    val delta = change.positionChange(); dragOffsetPx += delta.x
                                    velocityTracker.addPosition(change.uptimeMillis, change.position); change.consume()
                                    if (lockedDrawer == WorkspaceDrawer.SESSIONS) {
                                        draggedProgress = (startProgress + dragOffsetPx / widthPx).coerceIn(0f, 1f)
                                        val next = draggedProgress
                                        scope.launch(start = CoroutineStart.UNDISPATCHED) { sidebarProgress.snapTo(next) }
                                    } else {
                                        draggedProgress = (startProgress - dragOffsetPx / widthPx).coerceIn(0f, 1f)
                                        val next = draggedProgress
                                        scope.launch(start = CoroutineStart.UNDISPATCHED) { sessionDrawerProgress.snapTo(next) }
                                    }
                                }
                            }
                        } catch (e: CancellationException) {
                            cancelled = true; throw e
                        } finally {
                            if (lockedDrawer == WorkspaceDrawer.SESSIONS) {
                                val vx = velocityTracker.calculateVelocity().x
                                val commit = !cancelled && shouldCommitSidebarSwipe(opening, draggedProgress, vx, flingThresholdPx)
                                val targetOpen = when { opening && commit -> true; !opening && commit -> false; else -> latestSessionsOpen }
                                draggingSidebar = false
                                settleSidebar(if (targetOpen) 1f else 0f, if (cancelled) 0f else sidebarSettleVelocity(vx, widthPx))
                                if (opening && commit) latestOpenSessions() else if (!opening && commit) latestCloseSessions()
                            } else if (lockedDrawer == WorkspaceDrawer.SESSION_MENU) {
                                val vx = velocityTracker.calculateVelocity().x
                                val commit = !cancelled && shouldCommitRightDrawerSwipe(opening, draggedProgress, vx, flingThresholdPx)
                                val targetOpen = when { opening && commit -> true; !opening && commit -> false; else -> latestSessionMenuOpen }
                                draggingSessionDrawer = false
                                settleSessionDrawer(if (targetOpen) 1f else 0f, if (cancelled) 0f else sidebarSettleVelocity(-vx, widthPx))
                                if (opening && commit) latestOpenSessionMenuFromSwipe() else if (!opening && commit) latestCloseSessionMenu()
                            }
                        }
                    }
                },
        ) {
            WorkspaceMainScaffold(
                ui = ui,
                connection = connection,
                sessions = sessions,
                chat = chat,
                composer = composer,
                runtime = runtime,
                checkpoints = checkpoints,
                git = git,
                previewBindings = previewBindings,
                computerBindings = computerBindings,
                agentOrchestratorBindings = agentOrchestratorBindings,
                hostReloadBindings = hostReloadBindings,
                orchestratorWorkspace = orchestratorWorkspace,
                activeDraftThread = activeDraftThread,
                activeHeaderAgent = activeHeaderAgent,
                activeWorkspace = activeWorkspace,
                activeProjectName = activeProjectName,
                agentLabel = agentLabel,
                status = status,
                usesSessionOptions = usesSessionOptions,
                usesOptionsModel = usesOptionsModel,
                usesNamedModes = usesNamedModes,
                agyDisplayedModelId = agyDisplayedModelId,
                agyModelLabel = agyModelLabel,
                agyModesSupported = agyModesSupported,
                agyMode = agyMode,
                agyOptionsCanChange = agyOptionsCanChange,
                agents = agents,
                effectiveSubagents = effectiveSubagents,
                selectedDecisions = selectedDecisions,
                handoffEnabled = handoffEnabled,
                canOperateSession = canOperateSession,
                modeActionEnabled = modeActionEnabled,
                activeOrchRunNow = activeOrchRunNow,
                appPrefs = appPrefs,
                focus = focus,
                prompt = prompt,
                chosenReferences = draft.references,
                promptActions = WorkspacePromptActions(
                    onDismissFocus = { dismissComposerFocus() },
                    onPrepareComposerPicker = { hideKeyboardForComposerPicker() },
                    onOpenSessions = { openSessions() },
                    onOpenSessionSheet = { expandStatus -> openSessionSheet(expandStatus = expandStatus) },
                    onOpenNewChat = { openNewChat() },
                    onOpenModel = { openModel() },
                    onUpdatePrompt = { text, ref -> updatePrompt(text, ref) },
                    onRemoveReference = { target -> removeReference(target) },
                    onClearBrowserTabs = { clearBrowserTabs() },
                    onRestoreBrowserTabs = { tabs -> restoreBrowserTabs(tabs) },
                    onApplyEdit = { applyEdit(it) },
                    defaultEffort = { id -> defaultEffort(id) },
                ),
                emptyChat = WorkspaceEmptyChatState(
                    agent = emptyChatAgent,
                    capabilities = emptyChatCapabilities,
                    ready = emptyChatReady,
                    usesStartModels = emptyChatUsesStartModels,
                    models = emptyChatModels,
                    choice = emptyChatChoice,
                    agents = effectiveEmptyChatAgents,
                    agentsLoading = emptyChatAgentsLoading,
                    agentsRefreshing = emptyChatAgentsRefreshing,
                ),
                composerModelLoading = composerModelLoading,
                chatBackdrop = chatBackdrop,
                activeIsPlanMode = activeIsPlanMode,
                activeHostVm = activeHostVm,
                bookmarkedIds = bookmarkedIds,
                onToggleBookmark = { entry ->
                    val messageId = entry.id.ifBlank { entry.nativeMessageId }
                    if (selected.isNotBlank() && messageId.isNotBlank()) {
                        val previewSource = entry.text.ifBlank { entry.command.ifBlank { entry.activity } }
                        bookmarkStore.toggle(
                            hostKey = bookmarkHostKey,
                            threadId = selected,
                            messageId = messageId,
                            role = entry.role,
                            preview = previewSource,
                        )
                    }
                },
                pendingMessageJump = pendingMessageJump,
                onClearPendingMessageJump = { pendingMessageJump = null },
            )
            val activeExpandedProjects = sessions.expandedProjects ?: ui.localExpandedProjects
            val activeProjectsCollapsed = sessions.projectsCollapsed ?: ui.localProjectsCollapsed
            WorkspaceSidebarDrawerOverlay(
                ui = ui,
                draggingSidebar = { draggingSidebar },
                sidebarProgressValue = { sidebarProgress.value },
                containerWidthPx = containerWidthPx,
                connection = connection,
                connectionStatus = connectionStatus,
                sessions = sessions,
                chat = chat,
                composer = composer,
                runtime = runtime,
                orchestratorWorkspace = orchestratorWorkspace,
                activeExpandedProjects = activeExpandedProjects,
                activeProjectsCollapsed = activeProjectsCollapsed,
                queuedCountsByThread = queuedCountsByThread,
                onDismissFocus = { dismissComposerFocus() },
                onOpenNewChat = { ws, pid -> openNewChat(ws, pid) },
                onSessionAction = { act, id -> sessionAction(act, id) },
                activeHostVm = activeHostVm,
                onOpenSearchHit = { hit ->
                    if (hit.messageId.isNotBlank()) {
                        pendingMessageJump = Triple(hit.threadId, hit.messageId, hit.snippet)
                    }
                    if (hit.threadId != selected) {
                        sessions.onSelect(hit.threadId)
                    }
                },
            )
            WorkspaceSessionDrawerOverlay(
                ui = ui,
                draggingSessionDrawer = { draggingSessionDrawer },
                sessionDrawerProgressValue = { sessionDrawerProgress.value },
                containerWidthPx = containerWidthPx,
                connection = connection,
                sessions = sessions,
                chat = chat,
                runtime = runtime,
                agents = agents,
                checkpoints = checkpoints,
                git = git,
                previewBindings = previewBindings,
                computerBindings = computerBindings,
                agentOrchestratorBindings = agentOrchestratorBindings,
                orchestratorWorkspace = orchestratorWorkspace,
                agentLabel = agentLabel,
                activeWorkspace = activeWorkspace,
                usesOptionsModel = usesOptionsModel,
                usesSessionOptions = usesSessionOptions,
                usesNamedModes = usesNamedModes,
                agyDisplayedModelId = agyDisplayedModelId,
                agyModelLabel = agyModelLabel,
                agyMode = agyMode,
                agyOptionsCanChange = agyOptionsCanChange,
                modeActionEnabled = modeActionEnabled,
                handoffEnabled = handoffEnabled,
                onDismissFocus = { dismissComposerFocus() },
                onOpenModel = { openModel() },
                defaultEffort = { id -> defaultEffort(id) },
                composerModelLoading = composerModelLoading,
                savedMessagesCount = threadBookmarks.size,
                onOpenSavedMessages = if (selected.isNotBlank()) ({ ui.showSavedMessages = true }) else null,
            )
        }
    }

    WorkspaceOrchestrationSheets(
        ui = ui,
        connection = connection,
        sessions = sessions,
        runtime = runtime,
        agentOrchestratorBindings = agentOrchestratorBindings,
        orchestratorWorkspace = orchestratorWorkspace,
        activeWorkspace = activeWorkspace,
    )
    CompositionLocalProvider(
        LocalGitDraftReviewHandler provides if (ui.currentPane == WorkspacePane.CHAT) ({ draftReviewToComposer(it) }) else null,
    ) {
        WorkspaceGitOverlay(
            ui = ui,
            connection = connection,
            sessions = sessions,
            chat = chat,
            runtime = runtime,
            orchestratorWorkspace = orchestratorWorkspace,
            selectedDecisions = selectedDecisions,
            git = git,
            onStageHunk = activeHostVm?.let { vm -> vm::stageGitHunk },
            onDiscardHunk = activeHostVm?.let { vm -> vm::discardGitHunk },
            onQuoteToComposer = if (ui.currentPane == WorkspacePane.CHAT) ({ quoteToComposer(it) }) else null,
            onDraftCommitWithAgent = if (ui.currentPane == WorkspacePane.CHAT) ({ draftCommitToComposer(it) }) else null,
            onDraftReview = if (ui.currentPane == WorkspacePane.CHAT) ({ draftReviewToComposer(it) }) else null,
        )
    }
    if (ui.showSavedMessages && selected.isNotBlank()) {
        SavedMessagesSheet(
            bookmarks = threadBookmarks,
            threadTitle = sessions.titles[selected].orEmpty(),
            onJump = { bookmark ->
                ui.showSavedMessages = false
                dismissComposerFocus()
                ui.currentPane = WorkspacePane.CHAT
                ui.sessionsOpen = false
                pendingMessageJump = Triple(bookmark.threadId, bookmark.messageId, bookmark.preview)
                if (bookmark.threadId != selected) {
                    sessions.onSelect(bookmark.threadId)
                }
            },
            onRemove = { bookmark ->
                bookmarkStore.remove(bookmarkHostKey, bookmark.threadId, bookmark.messageId)
            },
            onDismiss = { ui.showSavedMessages = false },
        )
    }
    WorkspaceCheckpointsAndNewChatOverlay(
        ui = ui,
        connection = connection,
        sessions = sessions,
        chat = chat,
        composer = composer,
        runtime = runtime,
        checkpoints = checkpoints,
        agentOrchestratorBindings = agentOrchestratorBindings,
        orchestratorWorkspace = orchestratorWorkspace,
        newChatAgent = newChatAgent,
        newChatCapabilities = newChatCapabilities,
        agentChoicesAvailable = agentChoicesAvailable,
        selectedDecisions = selectedDecisions,
        usesOptionsModel = usesOptionsModel,
        usesNamedModes = usesNamedModes,
        agyMode = agyMode,
        agyModesSupported = agyModesSupported,
        agyModelCanChange = agyModelCanChange,
        agyOptionsCanChange = agyOptionsCanChange,
        modeActionEnabled = modeActionEnabled,
        defaultEffort = { id, catalogue -> defaultEffort(id, catalogue) },
        emptyChatAgent = emptyChatAgent,
        emptyChatModels = emptyChatModels,
        emptyChatModelCatalogStatus = emptyChatModelCatalogStatus,
        emptyChatScopeMatches = emptyChatScopeMatches,
        appPrefs = appPrefs,
    )
}

@Composable
private fun WorkspaceNavigationEffects(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    previewBindings: PreviewWorkspaceBindings,
    computerBindings: ComputerUseBindings = ComputerUseBindings(),
    orchestratorWorkspace: OrchestratorWorkspaceState,
    activeOrchRunNow: OrchestratorRun?,
    onDismissFocus: () -> Unit,
) {
    val host = connection.host
    val selected = sessions.selected
    val backendCapabilities = runtime.backendCapabilities
    val sessionCapabilities = runtime.sessionCapabilities
    var lastHandledPreviewSentNonce by remember(host) { mutableIntStateOf(previewBindings.annotationSentNonce) }
    var lastHandledPreviewOpenNonce by remember(host) { mutableIntStateOf(previewBindings.openPaneNonce) }
    var lastHandledOrchOpenNonce by remember(host) { mutableIntStateOf(orchestratorWorkspace.openPaneNonce) }
    var lastHandledComputerOpenNonce by remember(host) { mutableIntStateOf(computerBindings.openPaneNonce) }
    val previewAllowedNow = (selected.isNotBlank() && sessionCapabilities.previewTunnel) ||
        (ui.previewOriginPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.previewTunnel && activeOrchRunNow != null)

    LaunchedEffect(computerBindings.openPaneNonce, backendCapabilities.computerUse) {
        if (computerBindings.openPaneNonce != lastHandledComputerOpenNonce) {
            lastHandledComputerOpenNonce = computerBindings.openPaneNonce
            if (backendCapabilities.computerUse) {
                onDismissFocus()
                ui.currentPane = WorkspacePane.COMPUTER
            }
        }
    }
    LaunchedEffect(selected, sessionCapabilities.previewTunnel, ui.previewOriginPane, backendCapabilities.previewTunnel, activeOrchRunNow?.id, backendCapabilities.computerUse) {
        if (ui.currentPane == WorkspacePane.PREVIEW && !previewAllowedNow) ui.currentPane = WorkspacePane.CHAT
        if (ui.currentPane == WorkspacePane.COMPUTER && !backendCapabilities.computerUse) ui.currentPane = WorkspacePane.CHAT
    }
    LaunchedEffect(ui.currentPane, activeOrchRunNow?.id, ui.previewOriginPane, connection.connected, orchestratorWorkspace.pendingOpenPane) {
        when (ui.currentPane) {
            WorkspacePane.ORCHESTRATOR -> if (activeOrchRunNow != null) orchestratorWorkspace.onBindRunScope(activeOrchRunNow.id)
            WorkspacePane.PREVIEW -> if (ui.previewOriginPane == WorkspacePane.ORCHESTRATOR && activeOrchRunNow != null) orchestratorWorkspace.onBindRunScope(activeOrchRunNow.id)
            WorkspacePane.COMPUTER -> Unit
            WorkspacePane.CHAT -> if (!orchestratorWorkspace.pendingOpenPane) {
                ui.previewOriginPane = WorkspacePane.CHAT
                orchestratorWorkspace.onClearScopes()
            }
        }
    }
    DisposableEffect(ui.currentPane) {
        val viewing = ui.currentPane == WorkspacePane.ORCHESTRATOR
        orchestratorWorkspace.onSetViewingPane(viewing)
        onDispose { if (viewing) orchestratorWorkspace.onSetViewingPane(false) }
    }
    LaunchedEffect(orchestratorWorkspace.pendingOpenPane, orchestratorWorkspace.openPaneNonce, backendCapabilities.orchestratorRuns, selected) {
        val fromPending = orchestratorWorkspace.pendingOpenPane && backendCapabilities.orchestratorRuns
        val fromNonce = orchestratorWorkspace.openPaneNonce > lastHandledOrchOpenNonce
        if (fromNonce) lastHandledOrchOpenNonce = orchestratorWorkspace.openPaneNonce
        if (fromPending || (fromNonce && backendCapabilities.orchestratorRuns)) {
            if (orchestratorWorkspace.pendingOpenPane) orchestratorWorkspace.onConsumeOpenPane()
            onDismissFocus(); ui.sessionsOpen = false; ui.currentPane = WorkspacePane.ORCHESTRATOR
        }
    }
    LaunchedEffect(previewBindings.annotationSentNonce) {
        if (previewBindings.annotationSentNonce > lastHandledPreviewSentNonce) {
            lastHandledPreviewSentNonce = previewBindings.annotationSentNonce
            ui.currentPane = if (ui.previewOriginPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.orchestratorRuns) WorkspacePane.ORCHESTRATOR else WorkspacePane.CHAT
        }
    }
    LaunchedEffect(previewBindings.openPaneNonce) {
        if (previewBindings.openPaneNonce > lastHandledPreviewOpenNonce) {
            lastHandledPreviewOpenNonce = previewBindings.openPaneNonce
            if (ui.currentPane == WorkspacePane.PREVIEW) return@LaunchedEffect
            val canOpenOrch = ui.currentPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.previewTunnel && activeOrchRunNow != null
            val canOpenChat = sessionCapabilities.previewTunnel && selected.isNotBlank()
            if (canOpenOrch || canOpenChat) {
                ui.previewOriginPane = if (ui.currentPane == WorkspacePane.ORCHESTRATOR) WorkspacePane.ORCHESTRATOR else WorkspacePane.CHAT
                onDismissFocus(); ui.currentPane = WorkspacePane.PREVIEW
            }
        }
    }
    val latestCurrentPane by rememberUpdatedState(ui.currentPane)
    var prevActiveOrchRunId by remember(host) { mutableStateOf(orchestratorWorkspace.activeRunId) }
    LaunchedEffect(orchestratorWorkspace.activeRunId) {
        val clearedActiveRun = prevActiveOrchRunId.isNotBlank() && orchestratorWorkspace.activeRunId.isBlank()
        prevActiveOrchRunId = orchestratorWorkspace.activeRunId
        val inOrchScope = latestCurrentPane == WorkspacePane.ORCHESTRATOR || (latestCurrentPane == WorkspacePane.PREVIEW && ui.previewOriginPane == WorkspacePane.ORCHESTRATOR)
        if (inOrchScope) {
            ui.showCheckpoints = false; ui.previewingCheckpointId = ""; ui.showGit = false
            if (clearedActiveRun) {
                ui.previewOriginPane = WorkspacePane.CHAT
                ui.currentPane = WorkspacePane.CHAT
            }
        }
    }
    var lastSelectedForNav by remember(host) { mutableStateOf(selected) }
    LaunchedEffect(selected) {
        val switchedChat = lastSelectedForNav.isNotBlank() && selected.isNotBlank() && selected != lastSelectedForNav
        if (switchedChat) { ui.sessionsOpen = false; ui.showSessionSheet = false; ui.showOpenCodeMode = false; ui.previewOriginPane = WorkspacePane.CHAT; ui.currentPane = WorkspacePane.CHAT }
        val inOrchScope = !switchedChat && (latestCurrentPane == WorkspacePane.ORCHESTRATOR || (latestCurrentPane == WorkspacePane.PREVIEW && ui.previewOriginPane == WorkspacePane.ORCHESTRATOR))
        if (selected != lastSelectedForNav && !inOrchScope) { ui.showCheckpoints = false; ui.previewingCheckpointId = ""; ui.showGit = false }
        if (selected.isBlank()) {
            ui.showSettings = false; ui.showModel = false; ui.showGoal = false
            if (!inOrchScope) { ui.showCheckpoints = false; ui.previewingCheckpointId = ""; ui.showGit = false }
            ui.showSessionSheet = false; ui.showOpenCodeMode = false
        }
        lastSelectedForNav = selected
    }
    BackHandler(
        enabled = ui.currentPane == WorkspacePane.ORCHESTRATOR && !ui.sessionsOpen && !ui.showAgentsOrchestrator &&
            ui.handoffSheetArgs == null && !ui.newChat && chat.agentConversation?.agent == null && backendCapabilities.orchestratorRuns,
    ) {
        ui.currentPane = WorkspacePane.CHAT
    }
    LaunchedEffect(connection.connected) {
        if (!connection.connected) { ui.showAgentsOrchestrator = false; ui.agentsOrchestratorInitialRole = ""; ui.handoffSheetArgs = null }
    }
}

@Composable
private fun WorkspaceStatusPollingEffect(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    usesSessionOptions: Boolean,
) {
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
    val pollSessionStatus = lifecycleStarted && connection.connected && sessions.selected.isNotBlank() && runtime.sessionCapabilities.sessionStatus
    val activeQuotaResetMs = soonestActiveQuotaResetMs(runtime.sessionStatus)
    var lastExpiredStatusPollMs by remember(sessions.selected, activeQuotaResetMs) { mutableLongStateOf(0L) }
    val latestSessionStatus by rememberUpdatedState(runtime.sessionStatus)
    val latestSilentSessionStatus by rememberUpdatedState(runtime.onSilentSessionStatus)
    LaunchedEffect(
        pollSessionStatus, sessions.selected, chat.busy, ui.showSessionSheet, usesSessionOptions,
        runtime.sessionStatus?.primaryLimit?.resetsAt, runtime.sessionStatus?.secondaryLimit?.resetsAt,
        runtime.sessionStatus?.primaryLimit?.usedPercent, runtime.sessionStatus?.secondaryLimit?.usedPercent,
    ) {
        if (!pollSessionStatus) return@LaunchedEffect
        while (true) {
            val nowMs = System.currentTimeMillis()
            val delayMs = nextSessionStatusPollDelayMs(
                busy = chat.busy, showSessionSheet = ui.showSessionSheet, antigravity = usesSessionOptions,
                status = latestSessionStatus, nowMs = nowMs, lastExpiredPollMs = lastExpiredStatusPollMs,
            )
            delay(delayMs)
            val afterMs = System.currentTimeMillis()
            val nextResetMs = soonestActiveQuotaResetMs(latestSessionStatus)
            if (nextResetMs != null && nextResetMs <= afterMs) lastExpiredStatusPollMs = afterMs
            latestSilentSessionStatus()
        }
    }
}

private class WorkspacePromptActions(
    val onDismissFocus: () -> Unit,
    val onPrepareComposerPicker: () -> Unit,
    val onOpenSessions: () -> Unit,
    val onOpenSessionSheet: (Boolean) -> Unit,
    val onOpenNewChat: () -> Unit,
    val onOpenModel: () -> Unit,
    val onUpdatePrompt: (String, PromptReference?) -> Unit,
    val onRemoveReference: (PromptReference) -> Unit,
    val onClearBrowserTabs: () -> Unit,
    val onRestoreBrowserTabs: (List<PromptReference>) -> Unit,
    val onApplyEdit: (String) -> Unit,
    val defaultEffort: (String) -> String,
)

private data class WorkspaceEmptyChatState(
    val agent: String,
    val capabilities: BackendCapabilities,
    val ready: Boolean,
    val usesStartModels: Boolean,
    val models: List<ModelOption>,
    val choice: ModelChoice,
    val agents: List<ChatAgent> = emptyList(),
    val agentsLoading: Boolean = false,
    val agentsRefreshing: Boolean = false,
)

@Composable
private fun WorkspaceMainScaffold(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    composer: WorkspaceComposerBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    checkpoints: WorkspaceCheckpointsBindings,
    git: WorkspaceGitBindings,
    previewBindings: PreviewWorkspaceBindings,
    agentOrchestratorBindings: AgentOrchestratorBindings,
    hostReloadBindings: HostReloadBindings,
    orchestratorWorkspace: OrchestratorWorkspaceState,
    activeDraftThread: String,
    activeHeaderAgent: String,
    activeWorkspace: String,
    activeProjectName: String,
    agentLabel: String,
    status: String,
    usesSessionOptions: Boolean,
    usesOptionsModel: Boolean,
    usesNamedModes: Boolean,
    agyDisplayedModelId: String,
    agyModelLabel: String,
    agyModesSupported: Boolean,
    agyMode: AntigravityOption?,
    agyOptionsCanChange: Boolean,
    agents: List<AgentTimeline>,
    effectiveSubagents: Int,
    selectedDecisions: List<JSONObject>,
    handoffEnabled: Boolean,
    canOperateSession: Boolean,
    modeActionEnabled: Boolean,
    activeOrchRunNow: OrchestratorRun?,
    appPrefs: AppPreferences?,
    focus: FocusRequester,
    prompt: String,
    chosenReferences: List<PromptReference>,
    promptActions: WorkspacePromptActions,
    emptyChat: WorkspaceEmptyChatState,
    composerModelLoading: Boolean = false,
    chatBackdrop: LiquidGlassBackdropState? = null,
    activeIsPlanMode: Boolean = false,
    activeHostVm: ModexViewModel? = null,
    bookmarkedIds: Set<String> = emptySet(),
    onToggleBookmark: ((ChatEntry) -> Unit)? = null,
    pendingMessageJump: Triple<String, String, String>? = null,
    onClearPendingMessageJump: () -> Unit = {},
    computerBindings: ComputerUseBindings = ComputerUseBindings(),
) {
    LaunchedEffect(checkpoints.restoredBanner) {
        val banner = checkpoints.restoredBanner
        if (banner != null && banner.restoredId == ui.previewingCheckpointId) {
            ui.previewingCheckpointId = ""
            ui.showCheckpoints = false
        }
    }
    fun openRemoteFile(spec: String) {
        if (spec.isBlank()) return
        val (cleanPath, lineStart, lineEnd) = decodeFileOpenSpec(spec)
        if (cleanPath.isBlank()) return
        promptActions.onDismissFocus()
        ui.previewGallery = emptyList()
        ui.preview = Attachment(cleanPath, attachmentName(cleanPath), attachmentKind(cleanPath), 0L, lineStart = lineStart, lineEnd = lineEnd)
    }
    val connected = connection.connected
    val selected = sessions.selected
    val backendCapabilities = runtime.backendCapabilities
    val sessionCapabilities = runtime.sessionCapabilities
    val showHeaderUsage = appPrefs?.showHeaderUsage == true
    val attachmentsEnabled = sessionCapabilities.attachments
    val attachmentsVisible = attachmentsEnabled || composer.attachments.isNotEmpty()
    val agyAttachmentWarning = if (usesSessionOptions || runtime.sessionAgent == ANTIGRAVITY_AGENT) {
        antigravityAttachmentError(composer.attachments, attachmentsEnabled)
    } else ""
    val waitingToSendFiles = chat.busy && composer.attachments.isNotEmpty() && !sessionCapabilities.steerAttachments
    val agyThinking = runtime.agyOptions.firstOrNull { it.id == "thought_level" }
    val agyModeNeedsAttention = runtime.agyModeRestoreRequired || runtime.agyOptionsUncertain || runtime.agyOptionsError.isNotBlank()
    val showAgyModeControl = agyModesSupported && (agyMode != null || agyModeNeedsAttention)

    Box(Modifier.fillMaxSize()) {
        val inOrchPreview = ui.previewOriginPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.previewTunnel && activeOrchRunNow != null
        val inChatPreview = sessionCapabilities.previewTunnel && selected.isNotBlank()
        if (ui.currentPane == WorkspacePane.PREVIEW && (inOrchPreview || inChatPreview)) {
            val previewWorkspace = if (inOrchPreview) activeOrchRunNow!!.worktreePath.ifBlank { activeOrchRunNow.workspace } else activeWorkspace
            val canAskStartInPreview = if (inOrchPreview) {
                connected && activeOrchRunNow!!.isTerminal && !orchestratorWorkspace.runActionBusy
            } else {
                connected && !chat.busy && !chat.stopping && !chat.steerSending &&
                    !runtime.modeChanging && !runtime.permissionsWorking && !chat.planResponding && !composer.attachmentWorking &&
                    !chat.historyLoading && selectedDecisions.isEmpty() &&
                    (!usesSessionOptions || !(runtime.agyOptionsUncertain || runtime.agyModeRestoreRequired || (sessionCapabilities.sessionModes && runtime.agyOptionsLoading)))
            }
            Box(Modifier.fillMaxSize().modexScreenContentInsets()) {
                PreviewStudioPane(
                    connected = connected, targets = previewBindings.targets, targetsLoading = previewBindings.targetsLoading,
                    targetsError = previewBindings.targetsError, activeTunnel = previewBindings.activeTunnel,
                    tunnelConnecting = previewBindings.tunnelConnecting, tunnelError = previewBindings.tunnelError,
                    annotationSending = previewBindings.annotationSending, annotationError = previewBindings.annotationError,
                    codeUpdated = previewBindings.codeUpdated, workspace = previewWorkspace, canAskAgentToStart = canAskStartInPreview,
                    onRefreshTargets = previewBindings.onRefreshTargets, onSelectTarget = previewBindings.onOpenTarget,
                    onRegisterPort = previewBindings.onRegisterPort, onUnregisterTarget = previewBindings.onUnregisterTarget,
                    onCloseTunnel = previewBindings.onCloseTunnel, onMarkReloaded = previewBindings.onMarkReloaded,
                    onAskAgentToStartApp = {
                        val sent = previewBindings.onAskAgentToStartApp()
                        if (sent) ui.currentPane = ui.previewOriginPane
                        sent
                    },
                    sessionError = connection.error, onClearAnnotationError = previewBindings.onClearAnnotationError,
                    onSendAnnotation = previewBindings.onSendAnnotation, onBackToChat = { ui.currentPane = ui.previewOriginPane },
                )
            }
            return@Box
        }
        if (ui.currentPane == WorkspacePane.COMPUTER && backendCapabilities.computerUse) {
            ComputerViewPane(
                bindings = computerBindings,
                onBack = { ui.currentPane = WorkspacePane.CHAT },
            )
            return@Box
        }
        if (ui.currentPane == WorkspacePane.ORCHESTRATOR && backendCapabilities.orchestratorRuns) {
            WorkspaceOrchestratorPaneHost(
                orchestratorWorkspace = orchestratorWorkspace, connected = connected, decisions = chat.decisions,
                answeringDecisionIds = chat.answeringDecisionIds, previewTunnelSupported = backendCapabilities.previewTunnel,
                checkpointsSupported = backendCapabilities.checkpoints, checkpointsCount = checkpoints.checkpoints.size,
                checkpointRestoring = checkpoints.checkpointRestoring, restoredBanner = checkpoints.restoredBanner,
                previewTargets = previewBindings.targets, activePreviewTunnel = previewBindings.activeTunnel,
                previewCodeUpdated = previewBindings.codeUpdated, previewAutoSuggest = previewBindings.autoSuggest,
                previewDismissedPorts = previewBindings.dismissedPorts, onAnswerDecision = chat.onAnswer,
                onOpenSessions = promptActions.onOpenSessions,
                onOpenConfig = { ui.openAgentsOrchestrator(1, "", backendCapabilities, agentOrchestratorBindings) },
                onBackToSourceChat = { sourceId ->
                    if (sourceId.isNotBlank()) {
                        ui.previewOriginPane = WorkspacePane.CHAT; ui.currentPane = WorkspacePane.CHAT
                        if (selected != sourceId) sessions.onSelect(sourceId)
                    }
                },
                onOpenFile = { openRemoteFile(it) },
                onOpenPreviewPane = { promptActions.onDismissFocus(); ui.previewOriginPane = WorkspacePane.ORCHESTRATOR; ui.currentPane = WorkspacePane.PREVIEW },
                onOpenPreviewRoute = { target, path ->
                    promptActions.onDismissFocus(); ui.previewOriginPane = WorkspacePane.ORCHESTRATOR; ui.currentPane = WorkspacePane.PREVIEW
                    previewBindings.openRoute(target, path)
                },
                onOpenLocalPreviewUrl = { link ->
                    promptActions.onDismissFocus(); ui.previewOriginPane = WorkspacePane.ORCHESTRATOR; ui.currentPane = WorkspacePane.PREVIEW
                    previewBindings.onOpenLocalUrl(link)
                },
                onRefreshPreviewTargets = previewBindings.onRefreshTargets, onClosePreviewTunnel = previewBindings.onCloseTunnel,
                onDismissPreviewSuggestion = previewBindings.onDismissSuggestion, onMarkPreviewReloaded = previewBindings.onMarkReloaded,
                onOpenCheckpoints = { ui.showCheckpoints = true; checkpoints.onRefreshCheckpoints() },
                gitSupported = backendCapabilities.workspaceGit,
                gitBadge = formatWorkspaceGitBadge(git.status),
                onOpenGit = { ui.showGit = true; git.onRefreshStatus() },
                onUndoRestore = { safetyId -> ui.previewingCheckpointId = safetyId; checkpoints.onPreviewCheckpoint(safetyId) },
                onDismissRestoredBanner = checkpoints.onDismissRestoredBanner,
            )
            return@Box
        }

        val palette = LocalModexPalette.current
        val syntax = LocalSyntaxPalette.current
        val appLang = LocalAppLanguage.current
        val headerAgentCount = agents.takeIf { showAgentActivityButton(sessionCapabilities, it) }?.count { it.status in setOf("running", "pendingInit") }
        val onOpenAgents = {
            promptActions.onDismissFocus()
            ui.showAgentActivity = true
        }
        var searchOpen by remember(selected) { mutableStateOf(false) }
        var searchQuery by remember(selected) { mutableStateOf("") }
        var activeSearchMatchIndex by remember(selected) { mutableIntStateOf(0) }
        var searchScrollGeneration by remember(selected) { mutableIntStateOf(0) }
        var messageScrollTargetId by remember(selected) { mutableStateOf("") }
        var messageScrollGeneration by remember(selected) { mutableIntStateOf(0) }
        LaunchedEffect(pendingMessageJump, selected, chat.historyLoading) {
            val jump = pendingMessageJump ?: return@LaunchedEffect
            if (jump.first == selected && !chat.historyLoading && selected.isNotBlank()) {
                messageScrollTargetId = jump.second
                messageScrollGeneration++
            }
        }

        val loadedForSession = remember(chat.loadedTurnActivities, selected) {
            val prefix = "$selected\u0000"
            buildMap {
                chat.loadedTurnActivities.forEach { (k, v) ->
                    if (k.startsWith(prefix)) put(k.removePrefix(prefix), v)
                }
            }
        }
        val reasoningTimeline = remember(chat.messages) { thinkingTimeline(chat.messages) }
        val turnActivities = remember(chat.messages, appLang, loadedForSession) { extractTurnActivities(chat.messages, appLang, loadedForSession) }
        val jumpedMessages = chat.promptJump.jumpedMessages
        val jumpedTurnActivities = remember(jumpedMessages, appLang, loadedForSession) { jumpedMessages?.let { extractTurnActivities(it, appLang, loadedForSession) } }
        val activeTurnActivities = jumpedTurnActivities ?: turnActivities
        val chatHasOlderHistory = if (chat.promptJump.active) chat.promptJump.jumpedHasOlderHistory else chat.hasOlderHistory
        val latestPromptIndex = remember(reasoningTimeline) { reasoningTimeline.indexOfLast { it.role == "You" } }
        val latestPrompt = reasoningTimeline.getOrNull(latestPromptIndex)
        val showWorkStatus = !chat.historyLoading && selected.isNotBlank()
        val running = chat.busy && showWorkStatus
        val completedWork = latestPrompt?.takeIf { showWorkStatus && !chat.busy && it.status != "inProgress" }
        val displayItems = remember(reasoningTimeline, turnActivities, chat.activeTurnId, running) {
            buildConsolidatedTranscriptItems(reasoningTimeline, turnActivities, chat.activeTurnId, running)
        }
        val jumpedDisplayItems = remember(jumpedMessages, jumpedTurnActivities) {
            jumpedMessages?.let { entries ->
                val jumpedTimeline = thinkingTimeline(entries)
                buildConsolidatedTranscriptItems(jumpedTimeline, jumpedTurnActivities ?: TurnActivityIndex.EMPTY, "", false)
            }
        }
        val chatDisplayItems = jumpedDisplayItems ?: displayItems
        val searchMatches = remember(chatDisplayItems, searchQuery, searchOpen) {
            if (searchOpen) findTranscriptSearchMatches(chatDisplayItems, searchQuery) else emptyList()
        }
        val searchMatchKeys = remember(searchMatches) {
            searchMatches.mapTo(HashSet(searchMatches.size)) { it.key }
        }
        val safeSearchMatchIndex = if (searchMatches.isEmpty()) 0 else activeSearchMatchIndex.coerceIn(0, searchMatches.lastIndex)
        val activeSearchMatch = searchMatches.getOrNull(safeSearchMatchIndex)
        LaunchedEffect(searchOpen, searchQuery) {
            if (searchOpen && searchQuery.isNotBlank()) {
                activeSearchMatchIndex = 0
                searchScrollGeneration++
            }
        }
        val activeWork = latestPrompt?.takeIf { running && (it.status == "inProgress" || (chat.activeTurnId.isNotBlank() && it.turnId == chat.activeTurnId)) }
        val work = if (running) {
            val promptWork = activeWork?.let { promptEntry ->
                reasoningTimeline.firstOrNull { it.role == "You" && it.turnId == promptEntry.turnId && it.startedAtMs != null } ?: promptEntry
            }
            val resolvedStart = chat.activeTurnStartedAtMs ?: promptWork?.startedAtMs
            (promptWork ?: ChatEntry(id = chat.activeTurnId.ifBlank { "active-$selected" }, role = "You", status = "inProgress", turnId = chat.activeTurnId))
                .copy(status = "inProgress", startedAtMs = resolvedStart)
        } else {
            null
        }
        val liveTurnBundle = if (work != null) {
            activeWork?.let { activeTurnActivities.forPrompt(it) }
                ?: chat.activeTurnId.takeIf(String::isNotBlank)?.let { activeTurnActivities.byTurnId[it] }
                ?: latestPrompt?.let { activeTurnActivities.forPrompt(it) }
        } else {
            null
        }
        val workAction = if (running) {
            resolveLiveWorkAction(
                liveBundle = liveTurnBundle,
                reasoningTimeline = reasoningTimeline,
                latestPromptIndex = latestPromptIndex,
                activeWork = activeWork,
                activeTurnId = chat.activeTurnId,
                stopping = chat.stopping,
                executionPhase = chat.executionPhase,
                effectiveSubagents = effectiveSubagents,
                lang = appLang,
            )
        } else {
            null
        }
        val queuedQuestions = remember(chat.messages, runtime.sessionAgent, backendCapabilities.backend) {
            if (runtime.sessionAgent == CODEX_AGENT && backendCapabilities.backend == "codex") queuedQuestionCards(chat.messages) else emptyList()
        }
        val agyInPlanMode = sessionCapabilities.replyAsPlan && agyModesSupported && agyMode?.current == "plan"
        val activePlan = remember(chat.messages, chat.busy, chat.handledPlans, agyInPlanMode, sessionCapabilities.planMode, sessionCapabilities.sessionModes) {
            when {
                agyInPlanMode -> pendingAntigravityPlan(chat.messages, chat.busy, chat.handledPlans, inPlanMode = true)
                sessionCapabilities.planMode && !sessionCapabilities.sessionModes -> pendingPlan(chat.messages, chat.busy, chat.handledPlans)
                else -> null
            }
        }
        val recentAssistantPreviewLinks = remember(chat.messages) { latestAssistantPreviewLinks(chat.messages) }
        val previewSuggestion = remember(previewBindings.targets, previewBindings.activeTunnel, previewBindings.dismissedPorts, recentAssistantPreviewLinks) {
            resolveAutoPreviewSuggestion(previewBindings.targets, previewBindings.activeTunnel, previewBindings.dismissedPorts, recentAssistantPreviewLinks)
        }
        val hasCheckpointBanner = checkpoints.restoredBanner != null && sessionCapabilities.checkpoints && selected.isNotBlank()
        val hasPreviewBar = previewBindings.activeTunnel != null && sessionCapabilities.previewTunnel && selected.isNotBlank()
        val hasPreviewSuggestion = previewBindings.autoSuggest && !hasPreviewBar && previewSuggestion != null &&
            sessionCapabilities.previewTunnel && selected.isNotBlank() && connected
        val turnBrowserPreviews = remember(activeTurnActivities, computerBindings.state.recentActions, computerBindings.state.browser) {
            resolveTurnBrowserPreviews(
                bundles = activeTurnActivities.byKey.values,
                actions = computerBindings.state.recentActions,
                browser = computerBindings.state.browser,
            )
        }
        val liveTurnUsesBrowser = remember(chat.messages, work) {
            if (work == null) false
            else {
                val lastPromptIdx = chat.messages.indexOfLast { it.role == "You" }
                val promptText = if (lastPromptIdx >= 0) chat.messages[lastPromptIdx].text else ""
                val trailingEntries = if (lastPromptIdx >= 0) chat.messages.subList(lastPromptIdx + 1, chat.messages.size) else chat.messages
                isComputerUseToolText(work.activity) ||
                    isComputerUseToolText(work.text) ||
                    isComputerUseToolText(promptText) ||
                    trailingEntries.any { isComputerUseToolText(it.activity) || isComputerUseToolText(it.text) }
            }
        }
        val liveBrowserPreview = remember(computerBindings.supported, computerBindings.state, work, liveTurnUsesBrowser) {
            if (!computerBindings.supported) null
            else resolveLiveBrowserPreview(
                state = computerBindings.state,
                liveWork = work,
                turnUsesBrowser = liveTurnUsesBrowser,
                onOpenComputerView = {
                    promptActions.onDismissFocus()
                    ui.currentPane = WorkspacePane.COMPUTER
                },
                onTakeOver = {
                    promptActions.onDismissFocus()
                    computerBindings.onSetTakeover(true, "")
                    ui.currentPane = WorkspacePane.COMPUTER
                },
                onPanicStop = {
                    computerBindings.onPanicStop(false)
                },
            )
        }
        val hasComputerBanner = computerBindings.supported && (
            computerBindings.state.takeoverAlert != null ||
                (liveBrowserPreview == null && computerBindings.state.session?.isLive == true && computerBindings.state.recentActions.isNotEmpty())
            )
        val effectiveCheckpointSlot: (@Composable () -> Unit)? = if (hasCheckpointBanner || hasPreviewBar || hasPreviewSuggestion || hasComputerBanner) {
            {
                Column(Modifier.fillMaxWidth()) {
                    if (hasComputerBanner) {
                        ComputerInlineBanner(
                            bindings = computerBindings.copy(
                                onOpenComputerView = {
                                    promptActions.onDismissFocus()
                                    ui.currentPane = WorkspacePane.COMPUTER
                                },
                            ),
                        )
                    }
                    if (hasPreviewBar) {
                        PreviewActiveBar(
                            tunnel = previewBindings.activeTunnel!!,
                            codeUpdated = previewBindings.codeUpdated,
                            onOpen = {
                                promptActions.onDismissFocus()
                                if (previewBindings.codeUpdated) previewBindings.onMarkReloaded()
                                ui.previewOriginPane = WorkspacePane.CHAT; ui.currentPane = WorkspacePane.PREVIEW
                            },
                            onClose = previewBindings.onCloseTunnel,
                        )
                    } else if (hasPreviewSuggestion) {
                        val suggestion = previewSuggestion!!
                        PreviewReadyCard(
                            suggestion = suggestion,
                            onOpen = {
                                promptActions.onDismissFocus()
                                ui.previewOriginPane = WorkspacePane.CHAT; ui.currentPane = WorkspacePane.PREVIEW
                                previewBindings.openRoute(suggestion.target, suggestion.initialPath)
                            },
                            onDismiss = { previewBindings.onDismissSuggestion(suggestion.target.port) },
                        )
                    }
                    checkpoints.restoredBanner?.takeIf { sessionCapabilities.checkpoints && selected.isNotBlank() }?.let { banner ->
                        CheckpointRestoredBanner(
                            banner = banner,
                            canUndo = connected && !chat.busy && selectedDecisions.isEmpty() && !checkpoints.checkpointRestoring && !chat.historyLoading,
                            onUndo = { safetyId -> ui.previewingCheckpointId = safetyId; checkpoints.onPreviewCheckpoint(safetyId) },
                            onDismiss = checkpoints.onDismissRestoredBanner,
                        )
                    }
                }
            }
        } else null

        val isEmptyChat = selected.isBlank() && !connection.reconnecting && !(connection.connecting && activeDraftThread.isNotBlank())
        val emptyChatOptionsOnly = emptyChat.capabilities.sessionOptions && !emptyChat.capabilities.turnModelOverride
        val codexModelLabel = runtime.models.firstOrNull { it.model == runtime.sessionModel }?.name?.ifBlank { null }
            ?: runtime.newChatModels.firstOrNull { it.model == runtime.sessionModel }?.name?.ifBlank { null }
            ?: runtime.sessionModel
        val codexEffortLabel = effortDisplayLabel(runtime.sessionEffort.ifBlank { promptActions.defaultEffort(runtime.sessionModel) }, lang = appLang)
        val emptyModelLabel = emptyChat.models.firstOrNull { it.model == emptyChat.choice.model }?.name?.ifBlank { null } ?: emptyChat.choice.model
        val emptyEffortLabel = effortDisplayLabel(emptyChat.choice.effort, lang = appLang)
        val agySecondaryLabel = antigravitySecondaryModelLabel(runtime.agyOptions, agyDisplayedModelId, appLang)
        val defaultModelLabel = tr("Default model", "Mô hình mặc định")
        val modelFallbackLabel = tr("Model", "Mô hình")
        var snippetsSheetOpen by remember { mutableStateOf(false) }
        val snippetStore = (LocalContext.current.applicationContext as? ModexApplication)?.promptSnippets
        val optionsBlockedNow = usesSessionOptions && (runtime.agyOptionsUncertain || runtime.agyModeRestoreRequired || (agyModesSupported && runtime.agyOptionsLoading))
        val followUpCtrl = rememberWorkspaceFollowUpQueueState(
            host = connection.host,
            selected = selected,
            isEmptyChat = isEmptyChat,
            connected = connected,
            chat = chat,
            composer = composer,
            runtime = runtime,
            connectionError = connection.error,
            selectedDecisionsEmpty = selectedDecisions.isEmpty(),
            hasActivePlan = activePlan != null,
            optionsBlocked = optionsBlockedNow,
            attachmentsVisible = attachmentsVisible,
            agyAttachmentWarning = agyAttachmentWarning,
            turnModelOverride = sessionCapabilities.turnModelOverride,
            defaultEffort = promptActions.defaultEffort,
            prompt = prompt,
            onApplyEdit = promptActions.onApplyEdit,
            viewModel = activeHostVm,
            chosenReferences = chosenReferences,
            onRestoreBrowserTabs = promptActions.onRestoreBrowserTabs,
        )
        val composerDensity = LocalDensity.current
        var topOverlayHeightPx by remember { mutableIntStateOf(0) }
        val topOverlayClearance = if (topOverlayHeightPx > 0) with(composerDensity) { topOverlayHeightPx.toDp() } else 56.dp
        var composerHeightPx by remember { mutableIntStateOf(0) }
        val composerBottomClearance = if (composerHeightPx > 0) with(composerDensity) { composerHeightPx.toDp() } else 68.dp
        val uiStyle = LocalModexUiStyle.current

        CompositionLocalProvider(LocalLiquidGlassBackdrop provides chatBackdrop) {
        Box(Modifier.fillMaxSize()) {
        ChatPane(
            modifier = Modifier.fillMaxSize(),
            selected = selected, activeDraftThread = activeDraftThread, connected = connected,
            canSwitch = canOperateSession, historyLoading = chat.historyLoading,
            olderHistoryLoading = chat.olderHistoryLoading, hasOlderHistory = chatHasOlderHistory,
            error = connection.error, busy = chat.busy, stopping = chat.stopping, steerSending = chat.steerSending,
            activeTurnId = chat.activeTurnId, agentLabel = agentLabel, activeWorkspace = activeWorkspace,
            displayItems = chatDisplayItems, completedWork = completedWork, selectedDecisions = selectedDecisions,
            queuedQuestions = queuedQuestions, answeringDecisionIds = chat.answeringDecisionIds,
            activePlan = activePlan, planResponding = chat.planResponding, replyAsPlan = sessionCapabilities.replyAsPlan,
            loadAttachment = composer.loadAttachment, onOlderHistory = chat.onOlderHistory,
            onPreview = { ui.previewGallery = emptyList(); ui.preview = it },
            onPreviewGallery = { item, items -> ui.previewGallery = items; ui.preview = item },
            onOpenFile = { openRemoteFile(it) },
            onEditPrompt = { text -> if (prompt.isNotBlank() && prompt != text) ui.editing = text else promptActions.onApplyEdit(text) },
            onAnswer = chat.onAnswer, onPlanAction = chat.onPlanAction, onNewChat = promptActions.onOpenNewChat,
            onDismissFocus = promptActions.onDismissFocus, checkpointSlot = null, promptJump = chat.promptJump,
            onOpenLocalPreviewUrl = if (sessionCapabilities.previewTunnel && connected && selected.isNotBlank()) {
                { link ->
                    promptActions.onDismissFocus(); ui.previewOriginPane = WorkspacePane.CHAT; ui.currentPane = WorkspacePane.PREVIEW
                    previewBindings.onOpenLocalUrl(link)
                }
            } else null,
            onForkFromMessage = if (sessionCapabilities.sessionLifecycle && selected.isNotBlank() && !sessions.archived &&
                selected !in sessions.actionThreads && selectedDecisions.isEmpty()
            ) {
                { messageId -> chat.onForkFromMessage(selected, messageId) }
            } else null,
            orchestratorHandoffEnabled = handoffEnabled,
            onRunPlanWithOrchestrator = if (backendCapabilities.orchestratorRuns && selected.isNotBlank()) {
                { planEntry ->
                    if (handoffEnabled) {
                        promptActions.onDismissFocus(); orchestratorWorkspace.onClearRunError()
                        val firstLine = planEntry.text.lineSequence().firstOrNull { it.isNotBlank() }?.trim().orEmpty().take(160)
                        ui.handoffSheetArgs = firstLine.ifBlank { sessions.titles[selected].orEmpty() } to planEntry.text.trim()
                        if (agentOrchestratorBindings.orchestratorConfig == null && !agentOrchestratorBindings.orchestratorLoading) {
                            agentOrchestratorBindings.onRefreshOrchestratorConfig()
                        }
                    }
                }
            } else null,
            emptyAndActivity = ChatPaneEmptyAndActivityConfig(
                emptyChatAgents = emptyChat.agents,
                emptyChatAgentsLoading = emptyChat.agentsLoading,
                emptyChatAgentsRefreshing = emptyChat.agentsRefreshing,
                selectedEmptyAgent = emptyChat.agent,
                onSelectEmptyAgent = if (appPrefs != null) ({ nextAgent ->
                    if (nextAgent != emptyChat.agent) ui.emptyChatPlanMode = false
                    appPrefs.updateDefaultAgent(nextAgent)
                }) else null,
                turnActivities = activeTurnActivities,
                onOpenTurnActivity = { target -> promptActions.onDismissFocus(); ui.openTurnActivityTarget = target },
                runningAgents = headerAgentCount ?: 0,
                onOpenAgentActivity = onOpenAgents,
                liveWork = work,
                liveWorkAction = workAction,
                browserPreview = liveBrowserPreview,
                turnBrowserPreviews = turnBrowserPreviews,
            ),
            searchAndBookmarks = ChatPaneSearchAndBookmarksConfig(
                activeSearchMatch = activeSearchMatch,
                searchQuery = if (searchOpen) searchQuery else "",
                searchMatchKeys = searchMatchKeys,
                searchScrollGeneration = searchScrollGeneration,
                bookmarkedIds = bookmarkedIds,
                onToggleBookmark = onToggleBookmark,
                highlightedMessageId = messageScrollTargetId,
                messageScrollGeneration = messageScrollGeneration,
                onMessageScrollHandled = { found ->
                    val pending = pendingMessageJump
                    if (!found && pending != null && pending.first == selected && pending.third.isNotBlank()) {
                        searchOpen = true
                        searchQuery = pending.third.replace('…', ' ').trim().take(48).trim()
                        activeSearchMatchIndex = 0
                        searchScrollGeneration++
                    }
                    if (pending == null || pending.first == selected) {
                        onClearPendingMessageJump()
                    }
                },
            ),
            chrome = ChatPaneChromeConfig(
                topClearance = topOverlayClearance,
                composerBottomClearance = composerBottomClearance,
                backdropSessionKey = selected,
                backdropIsPlanMode = activeIsPlanMode,
                backdropIsWorking = chat.busy,
                connecting = connection.connecting,
                reconnecting = connection.reconnecting,
                sessionTitle = sessions.titles[activeDraftThread].orEmpty(),
            ),
        )

        Column(
            Modifier
                .align(Alignment.TopCenter)
                .fillMaxWidth()
                .onSizeChanged { topOverlayHeightPx = it.height },
        ) {
            WorkspaceChatHeaderAndBanners(
                ui = ui, connection = connection, sessions = sessions, chat = chat, runtime = runtime,
                hostReloadBindings = hostReloadBindings, activeDraftThread = activeDraftThread,
                activeHeaderAgent = activeHeaderAgent, activeProjectName = activeProjectName,
                agentLabel = agentLabel, status = status, usesSessionOptions = usesSessionOptions,
                showHeaderUsage = showHeaderUsage,
                onOpenSessions = promptActions.onOpenSessions, onOpenSessionSheet = promptActions.onOpenSessionSheet,
                runningAgents = headerAgentCount ?: 0,
                showSearchToggle = selected.isNotBlank(),
                onToggleSearch = {
                    if (searchOpen) {
                        searchOpen = false
                        searchQuery = ""
                        activeSearchMatchIndex = 0
                    } else {
                        promptActions.onDismissFocus()
                        searchOpen = true
                    }
                },
            )
            if (searchOpen && selected.isNotBlank()) {
                Box(Modifier.fillMaxWidth().modexSymmetricCutoutHorizontalPadding()) {
                    TranscriptSearchBar(
                        query = searchQuery,
                        matchCount = searchMatches.size,
                        activeMatchIndex = safeSearchMatchIndex,
                        onQueryChange = { next -> searchQuery = next },
                        onPrevMatch = {
                            if (searchMatches.isNotEmpty()) {
                                activeSearchMatchIndex = stepTranscriptSearchMatch(safeSearchMatchIndex, searchMatches.size, +1)
                                searchScrollGeneration++
                            }
                        },
                        onNextMatch = {
                            if (searchMatches.isNotEmpty()) {
                                activeSearchMatchIndex = stepTranscriptSearchMatch(safeSearchMatchIndex, searchMatches.size, -1)
                                searchScrollGeneration++
                            }
                        },
                        onClose = {
                            searchOpen = false
                            searchQuery = ""
                            activeSearchMatchIndex = 0
                        },
                    )
                }
            }
        }

        PromptComposer(
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .windowInsetsPadding(WindowInsets.safeDrawing.union(WindowInsets.ime).only(WindowInsetsSides.Bottom)),
            onDockedHeightChanged = { composerHeightPx = it },
            dockedBannerSlot = effectiveCheckpointSlot,
            draftExternalRevision = composer.promptDrafts?.externalRevision ?: 0L,
            prompt = prompt,
            onChange = promptActions.onUpdatePrompt,
            busy = chat.busy,
            model = when {
                isEmptyChat && !emptyChat.usesStartModels -> defaultModelLabel
                isEmptyChat -> listOfNotNull(emptyModelLabel.ifBlank { modelFallbackLabel }, emptyEffortLabel.takeIf { it.isNotBlank() }).joinToString(" · ")
                usesOptionsModel -> listOfNotNull(agyModelLabel.ifBlank { defaultModelLabel }, agySecondaryLabel.takeIf { it.isNotBlank() }).joinToString(" · ")
                else -> listOfNotNull(codexModelLabel.ifBlank { modelFallbackLabel }, codexEffortLabel.takeIf { it.isNotBlank() }).joinToString(" · ")
            },
            modelLoading = composerModelLoading,
            modelEnabled = if (isEmptyChat) {
                connected && emptyChat.ready && emptyChat.usesStartModels && !runtime.autoStartingSession && !composerModelLoading
            } else {
                connected && (!usesOptionsModel || sessionCapabilities.sessionOptions) && !composerModelLoading
            },
            onModel = promptActions.onOpenModel,
            enabled = if (isEmptyChat) {
                connected && !chat.historyLoading && emptyChat.ready && !runtime.autoStartingSession
            } else {
                connected && !chat.historyLoading && (!chat.busy || (chat.activeTurnId.isNotBlank() && !chat.stopping && sessionCapabilities.steer)) &&
                    !waitingToSendFiles && agyAttachmentWarning.isEmpty() &&
                    !chat.steerSending && !composer.attachmentWorking && !runtime.modeChanging && !runtime.permissionsWorking && !chat.planResponding &&
                    (!usesSessionOptions || !(runtime.agyOptionsUncertain || runtime.agyModeRestoreRequired || (agyModesSupported && runtime.agyOptionsLoading)))
            },
            attachments = if (attachmentsVisible) composer.attachments else emptyList(),
            attachmentWorking = attachmentsEnabled && composer.attachmentWorking,
            attachmentProgress = composer.attachmentProgress,
            attachmentProgressFraction = composer.attachmentProgressFraction,
            onCancelUpload = if (attachmentsEnabled) composer.onCancelUpload else null,
            attachmentError = agyAttachmentWarning.ifEmpty { if (attachmentsVisible) composer.attachmentError else "" },
            showDismissAttachmentError = agyAttachmentWarning.isEmpty(),
            onClearAttachmentError = composer.onClearAttachmentError,
            sendOriginalMedia = composer.sendOriginalMedia,
            onToggleSendOriginalMedia = composer.onToggleSendOriginalMedia,
            voiceLanguage = composer.voiceLanguage ?: LocalVoiceLanguage.current,
            onChangeVoiceLanguage = composer.onChangeVoiceLanguage,
            attachEnabled = attachmentsEnabled && connected && selected.isNotBlank() && !chat.steerSending,
            removeEnabled = connected && selected.isNotBlank() && !chat.steerSending,
            onPhotos = composer.onPhotos, onPhoneFiles = composer.onPhoneFiles, onRemoteFiles = composer.onRemoteFiles,
            onPasteImages = composer.onPasteImages, onRemove = composer.onRemoveAttachment, loadAttachment = composer.loadAttachment,
            onPreview = { ui.previewGallery = emptyList(); ui.preview = it },
            onPreviewGallery = { item, items -> ui.previewGallery = items; ui.preview = item },
            modelBrand = when {
                isEmptyChat -> modelBrand(emptyChat.choice.model, emptyModelLabel)
                usesOptionsModel -> modelBrand(agyDisplayedModelId, agyModelLabel)
                else -> modelBrand(runtime.sessionModel, runtime.models.firstOrNull { it.model == runtime.sessionModel }?.name.orEmpty())
            },
            modelColor = reasoningColor(
                when {
                    isEmptyChat -> emptyChat.choice.effort
                    usesOptionsModel -> agyThinking?.current.orEmpty()
                    else -> runtime.sessionEffort.ifBlank { promptActions.defaultEffort(runtime.sessionModel) }
                },
                palette,
                syntax,
            ),
            focus = focus, steerSending = chat.steerSending, stopping = chat.stopping,
            stopEnabled = connected && !chat.historyLoading && chat.busy, onStop = chat.onStop,
            nativeCommands = composer.nativeCommands, commandsLoading = composer.commandsLoading,
            commandsStatus = composer.commandsStatus, onRefreshCommands = composer.onRefreshCommands,
            commandsAvailable = sessionCapabilities.supportsCommands,
            commandsEnabled = sessionCapabilities.supportsCommands && connected && selected.isNotBlank() && !chat.historyLoading,
            draftKey = activeDraftThread,
            referenceCatalog = run {
                val tabRefs = remember(computerBindings.state.browser.tabs) {
                    browserTabsToPromptReferences(computerBindings.state.browser.tabs)
                }
                remember(composer.referenceCatalog, tabRefs) {
                    if (tabRefs.isEmpty()) composer.referenceCatalog
                    else ReferenceCatalog(
                        entries = tabRefs + composer.referenceCatalog.entries,
                        supportedKinds = (listOf("browser_tab") + composer.referenceCatalog.supportedKinds).distinct(),
                        issues = composer.referenceCatalog.issues,
                    )
                }
            },
            referencesLoading = composer.referencesLoading,
            referenceStatus = composer.referenceStatus,
            referencesAvailable = sessionCapabilities.references || computerBindings.state.browser.tabs.isNotEmpty(),
            referenceEnabled = (sessionCapabilities.references || computerBindings.state.browser.tabs.isNotEmpty()) && connected && !chat.historyLoading && (selected.isNotBlank() || computerBindings.state.browser.tabs.isNotEmpty()),
            chosenReferences = if (sessionCapabilities.references) chosenReferences else chosenReferences.filter { it.kind == "browser_tab" },
            onRefreshReferences = {
                composer.onRefreshReferences()
                computerBindings.onRefreshStatus()
            },
            onRemoveReference = promptActions.onRemoveReference,
            onClearBrowserTabs = promptActions.onClearBrowserTabs,
            pickedElements = computerBindings.state.pickedElements,
            onRemovePickedElement = computerBindings.onRemovePickedElement,
            workspaceFilesAvailable = sessionCapabilities.workspaceFiles && activeWorkspace.isNotBlank() && attachmentsEnabled,
            workspaceFiles = composer.workspaceFiles, workspaceFilesLoading = composer.workspaceFilesLoading,
            workspaceFilesStatus = composer.workspaceFilesStatus,
            onQueryWorkspaceFiles = { q ->
                if (q.isEmpty() && computerBindings.state.browser.tabs.isEmpty()) {
                    computerBindings.onRefreshStatus()
                }
                composer.onQueryWorkspaceFiles(q)
            },
            onAttachWorkspaceFile = composer.onAttachWorkspaceFile, suggestionsEnabled = !ui.sessionsOpen,
            mode = when {
                isEmptyChat -> if (ui.emptyChatPlanMode) "plan" else "default"
                usesSessionOptions -> agyMode?.current.orEmpty()
                else -> runtime.sessionStatus?.mode.orEmpty()
            },
            modeChanging = !isEmptyChat && runtime.modeChanging,
            modeUncertain = !isEmptyChat && runtime.modeUncertain,
            showMode = if (isEmptyChat) {
                emptyChat.capabilities.planMode
            } else {
                !usesSessionOptions && !usesNamedModes && sessionCapabilities.planMode
            },
            modeEnabled = if (isEmptyChat) {
                connected && !chat.historyLoading && emptyChat.ready && !runtime.autoStartingSession
            } else {
                sessionCapabilities.planMode && modeActionEnabled
            },
            modeNeedsCollapsedSurface = if (isEmptyChat) {
                false
            } else when {
                showAgyModeControl -> agyModeNeedsAttention
                usesNamedModes && selected.isNotBlank() -> runtime.modeUncertain
                !usesSessionOptions && !usesNamedModes && sessionCapabilities.planMode -> runtime.modeUncertain
                else -> false
            },
            pickerOpen = ui.showAgyMode || ui.showOpenCodeMode || ui.showModel,
            addSheetOpen = ui.showAddSheet,
            onAddSheetOpenChange = { ui.showAddSheet = it },
            onPrepareComposerPicker = promptActions.onPrepareComposerPicker,
            onSuppressKeyboardRestore = { ui.restoreComposerKeyboard = false },
            agyModeControl = when {
                isEmptyChat -> null
                showAgyModeControl -> ({ isActive ->
                    Box {
                        AntigravityModeButton(agyMode, runtime.agyOptionsLoading, runtime.agyModeChanging, agyModeNeedsAttention, connected && isActive) {
                            promptActions.onPrepareComposerPicker(); ui.showAgyMode = true
                        }
                        if (ui.showAgyMode && agyModesSupported) {
                            AntigravityModeDialog(
                                mode = agyMode,
                                loading = runtime.agyOptionsLoading,
                                error = runtime.agyOptionsError,
                                uncertain = runtime.agyOptionsUncertain,
                                recovery = runtime.agyModeRestoreRequired,
                                canChange = agyOptionsCanChange,
                                canRefresh = connected,
                                onSelect = { value -> runtime.onSetAgyOption("mode", value); ui.showAgyMode = false },
                                onRefresh = runtime.onRefreshAgyOptions,
                                onClose = { ui.showAgyMode = false },
                            )
                        }
                    }
                })
                usesNamedModes && selected.isNotBlank() -> ({ isActive ->
                    val activeModeId = runtime.sessionStatus?.mode.orEmpty()
                    val label = when {
                        runtime.modeChanging -> tr("Changing agent…", "Đang đổi tác nhân…")
                        runtime.modeUncertain -> tr("Agent unknown · Refresh", "Chưa rõ tác nhân · Làm mới")
                        activeModeId.isBlank() && runtime.sessionStatus?.availableModes.isNullOrEmpty() -> tr("Agent", "Tác nhân")
                        else -> primaryAgentLabel(runtime.sessionStatus, activeModeId)
                    }
                    val available = isActive && modeActionEnabled && !runtime.modeChanging
                    val modeInteraction = remember { MutableInteractionSource() }
                    val modePressed by modeInteraction.collectModexPressedAsState(available)
                    val modeStateDesc = when {
                        runtime.modeChanging -> tr("Changing primary agent", "Đang đổi tác nhân chính")
                        runtime.modeUncertain -> tr("Primary agent unknown", "Chưa rõ tác nhân chính")
                        activeModeId.isNotBlank() -> tr("Primary agent $label", "Tác nhân chính $label")
                        else -> tr("Primary agent unavailable", "Tác nhân chính không khả dụng")
                    }
                    val isPlanNamed = activeModeId == "plan"
                    val isAutoNamed = activeModeId.equals("auto", ignoreCase = true)
                    val namedAccent = when {
                        runtime.modeUncertain -> palette.danger
                        isPlanNamed -> palette.planAccent
                        else -> null
                    }
                    val baseChipBg = if (namedAccent != null) {
                        if (uiStyle == ModexUiStyle.GLASSY) {
                            androidx.compose.ui.graphics.lerp(palette.mantle, namedAccent, if (palette.isDark) 0.16f else 0.12f)
                        } else {
                            namedAccent.copy(alpha = if (palette.isDark) 0.16f else 0.12f)
                        }
                    } else {
                        palette.surface
                    }
                    val chipBg = modexGlassInnerControlColor(baseChipBg, palette, accent = namedAccent)
                    val iconColor = when {
                        !available -> palette.subtext.copy(alpha = 0.65f)
                        runtime.modeUncertain -> palette.danger
                        isPlanNamed -> palette.planAccent
                        isAutoNamed -> palette.accent
                        else -> palette.text
                    }
                    val activeChipBg = if (modePressed && available) pressedContainerColor(chipBg, palette) else chipBg
                    Box {
                        Box(
                            Modifier
                                .size(48.dp)
                                .clickable(
                                    interactionSource = modeInteraction, indication = null, enabled = available, role = Role.Button,
                                    onClick = {
                                        if (runtime.modeUncertain) runtime.onSessionStatus()
                                        else {
                                            promptActions.onPrepareComposerPicker()
                                            if (runtime.sessionStatus == null || runtime.sessionStatus.availableModes.isEmpty()) runtime.onSessionStatus()
                                            ui.showOpenCodeMode = true
                                        }
                                    },
                                )
                                .semantics {
                                    contentDescription = label
                                    stateDescription = modeStateDesc
                                },
                            contentAlignment = Alignment.Center,
                        ) {
                            Box(
                                modifier = Modifier
                                    .size(40.dp)
                                    .clip(CircleShape)
                                    .background(activeChipBg, CircleShape)
                                    .modexGlassSheen(CircleShape, palette, strong = false),
                                contentAlignment = Alignment.Center,
                            ) {
                                when {
                                    runtime.modeChanging -> CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 1.8.dp, color = palette.subtext)
                                    runtime.modeUncertain -> ChatGlyph(ChatIcon.Error, color = palette.danger, glyphSize = 18.dp)
                                    else -> ChatGlyph(executionModeIcon(activeModeId), color = iconColor, glyphSize = 18.dp)
                                }
                            }
                        }
                        if (ui.showOpenCodeMode && usesNamedModes) {
                            NamedModesSheet(
                                sessionStatus = runtime.sessionStatus,
                                sessionStatusLoading = runtime.sessionStatusLoading,
                                sessionStatusError = runtime.sessionStatusError,
                                modeActionEnabled = modeActionEnabled,
                                modeUncertain = runtime.modeUncertain,
                                connected = connected,
                                onSelectMode = { modeId -> runtime.onSessionMode(modeId) },
                                onRefreshStatus = runtime.onRefreshSessionStatus,
                                onDismiss = { ui.showOpenCodeMode = false },
                            )
                        }
                    }
                })
                else -> null
            },
            onMode = { nextMode ->
                if (isEmptyChat) ui.emptyChatPlanMode = (nextMode == "plan")
                else runtime.onSessionMode(nextMode)
            },
            onModeRefresh = runtime.onSessionStatus,
            agentCount = headerAgentCount,
            onAgentActivity = onOpenAgents,
            agentLabel = if (isEmptyChat) emptyChat.capabilities.label else agentLabel,
            onSnippets = if (snippetStore != null) ({ snippetsSheetOpen = true }) else null,
            queuedFollowUps = followUpCtrl.activeQueue.items,
            followUpQueuePaused = followUpCtrl.activeQueue.paused,
            canQueueFollowUp = followUpCtrl.queueAllowedOnThread,
            queueEnabled = followUpCtrl.queueEnabledNow,
            queueCanDispatchNow = followUpCtrl.queueCanDispatchNow,
            onEnqueueFollowUp = followUpCtrl.onEnqueue,
            onMoveQueuedFollowUp = followUpCtrl.onMove,
            onRemoveQueuedFollowUp = followUpCtrl.onRemove,
            onToggleFollowUpQueuePaused = followUpCtrl.onTogglePause,
            onEditQueuedFollowUp = followUpCtrl.onEdit,
            onClearQueuedFollowUps = followUpCtrl.onClear,
            onDispatchNextFollowUp = followUpCtrl.onDispatchNext,
        ) { liveText ->
            if (isEmptyChat) {
                composer.onQuickStartSend(
                    liveText,
                    emptyChat.agent,
                    if (emptyChatOptionsOnly && !emptyChat.capabilities.startOptions) "" else emptyChat.choice.model,
                    if (emptyChatOptionsOnly && !emptyChat.capabilities.startOptions) "" else emptyChat.choice.effort,
                    if (emptyChat.capabilities.planMode && ui.emptyChatPlanMode) "plan" else "default",
                    activeWorkspace,
                    chosenReferences.filter { it.kind == "browser_tab" },
                )
            } else {
                val activeRefs = if (sessionCapabilities.references) {
                    referencesInText(liveText, chosenReferences)
                } else {
                    chosenReferences.filter { it.kind == "browser_tab" }
                }
                composer.onSend(
                    liveText,
                    if (!sessionCapabilities.turnModelOverride) "" else runtime.sessionModel,
                    if (!sessionCapabilities.turnModelOverride) "" else runtime.sessionEffort.ifBlank { promptActions.defaultEffort(runtime.sessionModel) },
                    activeRefs,
                )
            }
        }
        }
        }
        if (snippetsSheetOpen && snippetStore != null) {
            val syncVm = if (connected && activeHostVm?.hostSnippetsSupported == true) activeHostVm else null
            PromptSnippetsSheet(
                snippets = snippetStore.snippets,
                hostSynced = syncVm != null,
                syncError = syncVm?.hostSnippetsError.orEmpty(),
                onClearSyncError = syncVm?.let { vm -> { vm.clearHostSnippetsError() } },
                onRefreshHost = syncVm?.let { vm -> { vm.refreshHostSnippets() } },
                onInsert = { item ->
                    val expanded = expandPromptSnippet(
                        body = item.body,
                        branch = git.status?.branch.orEmpty(),
                        workspace = activeWorkspace,
                        agent = if (isEmptyChat) emptyChat.capabilities.label else agentLabel,
                    )
                    promptActions.onUpdatePrompt(insertSnippetIntoDraft(prompt, expanded), null)
                    snippetsSheetOpen = false
                },
                onSave = { name, title, body, tags ->
                    snippetStore.upsert(name, title, body, tags).onSuccess { saved ->
                        syncVm?.upsertHostSnippet(saved)
                    }
                },
                onDelete = { name ->
                    val deleted = snippetStore.delete(name)
                    if (deleted) {
                        syncVm?.deleteHostSnippet(name)
                    }
                },
                onTogglePin = { name -> snippetStore.togglePin(name) },
                onMove = { name, delta -> snippetStore.move(name, delta) },
                onDismiss = { snippetsSheetOpen = false },
            )
        }
        ui.openTurnActivityTarget?.let { target ->
            val bundle = activeTurnActivities.byKey[target.turnKey]
                ?: target.turnId.takeIf(String::isNotBlank)?.let { activeTurnActivities.byTurnId[it] }
            if (bundle != null && (bundle.steps.isNotEmpty() || bundle.summaryMeta != null)) {
                val resolvedTurnId = target.turnId.ifBlank {
                    bundle.promptEntry?.turnId.orEmpty()
                }
                val cacheKey = if (resolvedTurnId.isNotBlank()) "$selected\u0000$resolvedTurnId" else ""
                val isLoading = cacheKey.isNotEmpty() && cacheKey in chat.loadingTurnActivityKeys
                val loadError = if (cacheKey.isNotEmpty()) chat.turnActivityErrors[cacheKey].orEmpty() else ""
                LaunchedEffect(selected, resolvedTurnId, bundle.detailLoaded) {
                    if (!bundle.detailLoaded && resolvedTurnId.isNotBlank()) {
                        chat.onLoadTurnActivity(resolvedTurnId)
                    }
                }
                TurnActivitySheet(
                    bundle = bundle,
                    workEntry = resolveTurnSheetWorkEntry(bundle, reasoningTimeline, work, chat.activeTurnId),
                    initialStepKey = target.focusStepKey,
                    autoExpandSteps = appPrefs?.autoExpandTurnActivity == true,
                    loading = isLoading,
                    loadError = loadError,
                    onRetryLoad = if (resolvedTurnId.isNotBlank()) ({ chat.onLoadTurnActivity(resolvedTurnId) }) else null,
                    browserPreview = turnBrowserPreviews[bundle.turnKey],
                    onOpenComputerView = if (computerBindings.supported) ({
                        ui.openTurnActivityTarget = null
                        promptActions.onDismissFocus()
                        ui.currentPane = WorkspacePane.COMPUTER
                    }) else null,
                    onOpenFile = { path ->
                        ui.openTurnActivityTarget = null
                        openRemoteFile(resolveMarkdownFileOpenSpec(path, activeWorkspace) ?: path)
                    },
                    onDismiss = { ui.openTurnActivityTarget = null },
                )
            } else {
                LaunchedEffect(target, bundle == null) {
                    ui.openTurnActivityTarget = null
                }
            }
        }
    }
}

@Composable
private fun WorkspaceChatHeaderAndBanners(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    hostReloadBindings: HostReloadBindings,
    activeDraftThread: String,
    activeHeaderAgent: String,
    activeProjectName: String,
    agentLabel: String,
    status: String,
    usesSessionOptions: Boolean,
    showHeaderUsage: Boolean,
    onOpenSessions: () -> Unit,
    onOpenSessionSheet: (Boolean) -> Unit,
    runningAgents: Int = 0,
    showSearchToggle: Boolean = false,
    onToggleSearch: () -> Unit = {},
) {
    val palette = LocalModexPalette.current
    val containerSize = rememberContainerDpSize()
    val compactLandscape = isCompactLandscapeHeight(containerSize.height.value.toInt(), containerSize.width.value.toInt())
    val selected = sessions.selected
    val connected = connection.connected
    val sessionCapabilities = runtime.sessionCapabilities
    val headerTitle = if (activeDraftThread.isBlank()) "modex" else sessions.titles[activeDraftThread] ?: tr("Conversation", "Cuộc trò chuyện")
    val subtitle = buildList {
        if (activeProjectName.isNotBlank()) add(activeProjectName)
        else if (connection.onHome != null && connection.host.isNotBlank()) add(connection.host)
        if (!connected || connection.connecting || connection.reconnecting || chat.historyLoading || chat.busy) add(status)
    }.joinToString(" · ").ifBlank { if (connection.onHome != null) "${connection.host} · $agentLabel" else agentLabel }
    val subtitleColor = when {
        connected -> palette.subtext
        connection.connecting || connection.reconnecting -> palette.accent
        else -> palette.danger
    }
    val hasStatusSummary = showHeaderUsage && sessionCapabilities.sessionStatus && selected.isNotBlank() &&
        (runtime.sessionStatus?.contextTokens != null || runtime.sessionStatus?.primaryLimit != null)

    ModexGlassTopBar(
        modifier = Modifier.blockSidebarSwipe(),
        applyStatusBarPadding = true,
        applyHorizontalCutoutPadding = true,
        showDivider = false,
    ) {
        WorkspaceHeaderBarRow(
            compactLandscape = compactLandscape,
            headerTitle = headerTitle,
            subtitle = subtitle,
            subtitleColor = subtitleColor,
            activeDraftThread = activeDraftThread,
            activeHeaderAgent = activeHeaderAgent,
            selected = selected,
            sessionStatusEnabled = sessionCapabilities.sessionStatus,
            hasStatusSummary = hasStatusSummary,
            statusSummaryText = headerStatusSummary(runtime.sessionStatus),
            runningAgents = runningAgents,
            showSearchToggle = showSearchToggle,
            onOpenSessions = onOpenSessions,
            onOpenSessionSheet = onOpenSessionSheet,
            onToggleSearch = onToggleSearch,
        )
    }
    WorkspaceChatBanners(
        ui = ui,
        connection = connection,
        sessions = sessions,
        chat = chat,
        runtime = runtime,
        hostReloadBindings = hostReloadBindings,
        usesSessionOptions = usesSessionOptions,
        onOpenSessionSheet = onOpenSessionSheet,
    )
}
