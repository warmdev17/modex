package dev.modex

import android.net.Uri
import androidx.compose.runtime.Immutable
import androidx.compose.runtime.Stable
import org.json.JSONObject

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

@Immutable
internal data class WorkspaceConnectionBindings(
    val host: String = "",
    val connected: Boolean = false,
    val connecting: Boolean = false,
    val reconnecting: Boolean = false,
    val usingRelay: Boolean = false,
    val error: String = "",
    val takeoverSession: String = "",
    val onConnection: () -> Unit = {},
    val onDisconnect: () -> Unit = {},
    val onHome: (() -> Unit)? = null,
    val onAppSettings: (() -> Unit)? = null,
    val onReconnect: (() -> Unit)? = null,
    val onTakeover: () -> Unit = {},
)

@Immutable
internal data class WorkspaceSessionListBindings(
    val selected: String = "",
    val draftThread: String = selected,
    val threads: List<String> = emptyList(),
    val titles: Map<String, String> = emptyMap(),
    val runningThreads: Set<String> = emptySet(),
    val archived: Boolean = false,
    val actionThreads: Set<String> = emptySet(),
    val threadAgents: Map<String, String> = emptyMap(),
    val threadWorkspaces: Map<String, String> = emptyMap(),
    val threadListLoading: Boolean = false,
    val threadListStatus: String = "",
    val registeredProjects: List<RemoteProject> = emptyList(),
    val projectMembership: Map<String, String> = emptyMap(),
    val projectStatus: String = "",
    val actionProjects: Set<String> = emptySet(),
    val expandedProjects: List<String>? = null,
    val openNewChatProject: Pair<Long, RemoteProject>? = null,
    val hasMore: Boolean = false,
    val onSelect: (String) -> Unit = {},
    val onRefresh: () -> Unit = {},
    val onOpenSessions: () -> Unit = onRefresh,
    val onMore: () -> Unit = {},
    val onArchived: (Boolean) -> Unit = {},
    val onSessionAction: (String, String, Boolean) -> Unit = { _, _, _ -> },
    val onRenameSession: (String, String) -> Unit = { _, _ -> },
    val onNewProject: () -> Unit = {},
    val onDeleteProject: (String) -> Unit = {},
    val onToggleProjectExpanded: ((String) -> Unit)? = null,
    val onConsumeOpenNewChatProject: (Long) -> Unit = {},
)

@Stable
internal data class WorkspaceChatFeedBindings(
    val messages: List<ChatEntry> = emptyList(),
    val busy: Boolean = false,
    val stopping: Boolean = false,
    val historyLoading: Boolean = false,
    val hasOlderHistory: Boolean = false,
    val olderHistoryLoading: Boolean = false,
    val decisions: List<JSONObject> = emptyList(),
    val answeringDecisionIds: Set<String> = emptySet(),
    val handledPlans: Set<String> = emptySet(),
    val planResponding: Boolean = false,
    val activeTurnId: String = "",
    val activeTurnStartedAtMs: Long? = null,
    val steerSending: Boolean = false,
    val executionPhase: ExecutionPhase = if (busy) ExecutionPhase.WORKING else ExecutionPhase.IDLE,
    val activeSubagentsCount: Int = 0,
    val agentConversation: AgentConversation? = null,
    val promptJump: PromptJumpState = PromptJumpState(),
    val onOlderHistory: () -> Unit = {},
    val onAnswer: (JSONObject, JSONObject) -> Unit = { _, _ -> },
    val onPlanAction: (ChatEntry, String) -> Unit = { _, _ -> },
    val onStop: () -> Unit = {},
    val onForkFromMessage: (String, String) -> Unit = { _, _ -> },
    val onOpenAgent: (AgentTimeline) -> Unit = {},
    val onAgentHistory: (Boolean) -> Unit = {},
)

@Stable
internal data class WorkspaceComposerBindings(
    val promptDrafts: PromptDrafts? = null,
    val attachments: List<Attachment> = emptyList(),
    val attachmentWorking: Boolean = false,
    val attachmentProgress: String = "",
    val attachmentError: String = "",
    val sendOriginalMedia: Boolean = false,
    val workspaceFiles: List<WorkspaceFile> = emptyList(),
    val workspaceFilesLoading: Boolean = false,
    val workspaceFilesStatus: String = "",
    val selectedWorkspace: String = "",
    val nativeCommands: List<NativeCommand> = emptyList(),
    val commandsLoading: Boolean = false,
    val commandsStatus: String = "",
    val referenceCatalog: ReferenceCatalog = ReferenceCatalog(),
    val referencesLoading: Boolean = false,
    val referenceStatus: String = "",
    val onSend: (String, String, String, List<PromptReference>) -> Boolean = { _, _, _, _ -> false },
    val onCreate: (String, String, String) -> Unit = { _, _, _ -> },
    val onCreateInProject: (String, String, String, String, String) -> Unit = { model, mode, effort, _, _ -> onCreate(model, mode, effort) },
    val onCreateWithAgent: (String, String, String, String, String, String) -> Unit = { _, model, mode, effort, workspace, project -> onCreateInProject(model, mode, effort, workspace, project) },
    val onNewChatScope: (String, String) -> Unit = { _, _ -> },
    val onPhoneFiles: () -> Unit = {},
    val onPhotos: () -> Unit = onPhoneFiles,
    val onRemoteFiles: () -> Unit = {},
    val onPasteImages: (List<Uri>, String?, Any?) -> Unit = { _, _, _ -> },
    val onRemoveAttachment: (String) -> Unit = {},
    val onClearAttachmentError: () -> Unit = {},
    val onToggleSendOriginalMedia: (Boolean) -> Unit = {},
    val loadAttachment: suspend (Attachment) -> java.io.File = { error(trNow("Reconnect to open attachment", "Kết nối lại để mở tệp đính kèm")) },
    val onQueryWorkspaceFiles: (String) -> Unit = {},
    val onAttachWorkspaceFile: (WorkspaceFile) -> Unit = {},
    val onRefreshCommands: () -> Unit = {},
    val onRefreshReferences: () -> Unit = {},
)

@Immutable
internal data class WorkspaceRuntimeControlsBindings(
    val sessionModel: String = "",
    val sessionEffort: String = "",
    val hostModel: String = "",
    val hostEffort: String = "",
    val models: List<ModelOption> = emptyList(),
    val modelCatalogStatus: String = "",
    val newChatModels: List<ModelOption> = models,
    val newChatModelCatalogStatus: String = modelCatalogStatus,
    val newChatModelsScope: RuntimeScope? = null,
    val newChatModelsLoading: Boolean = false,
    val chatAgents: List<ChatAgent> = listOf(ChatAgent(CODEX_AGENT, "Codex", true)),
    val sessionAgent: String = CODEX_AGENT,
    val backendCapabilities: BackendCapabilities = BackendCapabilities.LegacyCodex,
    val sessionCapabilities: BackendCapabilities = backendCapabilities,
    val sessionStatus: SessionStatus? = null,
    val sessionStatusLoading: Boolean = false,
    val sessionStatusError: String = "",
    val modeChanging: Boolean = false,
    val modeUncertain: Boolean = false,
    val permissionProfiles: List<SessionPermissionProfile> = emptyList(),
    val permissionsWorking: Boolean = false,
    val permissionsMessage: String = "",
    val usageWarning: String = "",
    val agyOptions: List<AntigravityOption> = emptyList(),
    val agyOptionsLoading: Boolean = false,
    val agyOptionsError: String = "",
    val agyOptionsUncertain: Boolean = false,
    val agyModeChanging: Boolean = false,
    val agyModeRestoreRequired: Boolean = false,
    val agyPendingModel: String = "",
    val agyPendingMode: String = "",
    val goal: Goal? = null,
    val goalLoading: Boolean = false,
    val goalWorking: Boolean = false,
    val goalUncertain: Boolean = false,
    val goalError: String = "",
    val onModelChoice: (String, String) -> Unit = { _, _ -> },
    val onSessionStatus: () -> Unit = {},
    val onRefreshSessionStatus: () -> Unit = onSessionStatus,
    val onSilentSessionStatus: () -> Unit = onSessionStatus,
    val onSessionMode: (String) -> Unit = {},
    val onSessionPermissions: (String) -> Unit = {},
    val onRefreshAgyOptions: () -> Unit = {},
    val onSetAgyOption: (String, String) -> Unit = { _, _ -> },
    val onGoalRefresh: () -> Unit = {},
    val onGoalSet: (String, String, String) -> Unit = { _, _, _ -> },
    val onGoalClear: () -> Unit = {},
)

@Immutable
internal data class WorkspaceCheckpointsBindings(
    val checkpoints: List<CheckpointItem> = emptyList(),
    val currentCheckpointId: String = "",
    val checkpointsLoading: Boolean = false,
    val checkpointsError: String = "",
    val checkpointsUnsupportedReason: String = "",
    val checkpointPreview: CheckpointPreview? = null,
    val checkpointPreviewLoading: Boolean = false,
    val checkpointPreviewError: String = "",
    val checkpointRestoring: Boolean = false,
    val restoredBanner: RestoredBanner? = null,
    val onRefreshCheckpoints: () -> Unit = {},
    val onPreviewCheckpoint: (String) -> Unit = {},
    val onClearCheckpointPreview: () -> Unit = {},
    val onRestoreCheckpoint: (String) -> Unit = {},
    val onDismissRestoredBanner: () -> Unit = {},
)

@Immutable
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

@Immutable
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

@Immutable
internal data class HostReloadBindings(
    val state: HostReloadUiState = HostReloadUiState(),
    val onCancel: () -> Unit = {},
)
