package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun DeleteProjectDialog(
    target: RemoteProject,
    connected: Boolean,
    actionProjects: Set<String>,
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val label = target.name.ifBlank { projectName(target.roots.firstOrNull().orEmpty()) }
    val root = target.roots.firstOrNull().orEmpty()
    val detail = if (root.isNotBlank()) " ($root)" else ""
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Delete project?", "Xóa dự án?")) },
        text = { Text(tr("Remove project “$label”$detail and permanently delete all conversations in this project? This cannot be undone. Files on disk are kept.", "Gỡ dự án “$label”$detail và xóa vĩnh viễn mọi cuộc trò chuyện trong dự án này? Không thể hoàn tác. Các tệp trên máy vẫn được giữ nguyên.")) },
        confirmButton = {
            TextButton(
                enabled = connected && target.id !in actionProjects,
                onClick = { onConfirm(target.id); onDismiss() },
            ) { Text(tr("Delete project", "Xóa dự án"), color = palette.danger) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(tr("Cancel", "Hủy"), color = palette.subtext) } },
    )
}

@Composable
internal fun DeleteConversationDialog(
    threadId: String,
    title: String,
    connected: Boolean,
    actionThreads: Set<String>,
    onConfirm: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Delete conversation?", "Xóa cuộc trò chuyện?")) },
        text = { Text(tr("Permanently delete “$title” and its history? This cannot be undone. Conversations required by a fork cannot be deleted.", "Xóa vĩnh viễn “$title” và toàn bộ lịch sử? Không thể hoàn tác. Các cuộc trò chuyện đang làm gốc cho nhánh không thể bị xóa.")) },
        confirmButton = {
            TextButton(
                enabled = connected && threadId !in actionThreads,
                onClick = { onConfirm(threadId); onDismiss() },
            ) { Text(tr("Delete permanently", "Xóa vĩnh viễn"), color = palette.danger) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(tr("Cancel", "Hủy"), color = palette.subtext) } },
    )
}

@Composable
internal fun RenameConversationDialog(
    threadId: String,
    renameInput: String,
    onRenameInputChange: (String) -> Unit,
    connected: Boolean,
    actionThreads: Set<String>,
    onConfirm: (String, String) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val trimmedRename = renameInput.trim()
    val renameValid = trimmedRename.isNotEmpty() && trimmedRename.toByteArray(Charsets.UTF_8).size <= 256 && trimmedRename.none { it.isISOControl() }
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Rename conversation", "Đổi tên cuộc trò chuyện")) },
        text = {
            OutlinedTextField(
                value = renameInput,
                onValueChange = { value -> onRenameInputChange(value.replace('\n', ' ').replace('\r', ' ')) },
                singleLine = true,
                placeholder = { Text(tr("Conversation title", "Tên cuộc trò chuyện")) },
                isError = renameInput.isNotEmpty() && !renameValid,
                shape = RoundedCornerShape(10.dp),
                colors = modexOutlinedTextFieldColors(),
                modifier = Modifier.fillMaxWidth(),
            )
        },
        confirmButton = {
            TextButton(
                enabled = connected && renameValid && threadId !in actionThreads,
                onClick = { onConfirm(threadId, trimmedRename); onDismiss() },
            ) { Text(tr("Save", "Lưu")) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text(tr("Cancel", "Hủy"), color = palette.subtext) } },
    )
}

@Composable
internal fun TakeoverDialog(
    title: String,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Take over on phone?", "Tiếp quản trên điện thoại?")) },
        text = { Text(tr("Close the registered CLI for “$title” on your computer. Running work can be interrupted; background commands may continue. Modex reopens the same session without resending prompts.", "Đóng CLI đã đăng ký cho “$title” trên máy tính của bạn. Tác vụ đang chạy có thể bị gián đoạn; lệnh nền vẫn có thể tiếp tục. Modex mở lại đúng phiên này mà không gửi lại lời nhắc.")) },
        confirmButton = { TextButton(onClick = { onDismiss(); onConfirm() }) { Text(tr("Close CLI and take over", "Đóng CLI và tiếp quản")) } },
        dismissButton = { TextButton(onClick = onDismiss) { Text(tr("Cancel", "Hủy"), color = palette.subtext) } },
    )
}

@Composable
internal fun ReplaceDraftDialog(
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Replace draft?", "Thay thế bản nháp?")) },
        text = { Text(tr("Your current draft will be replaced. Press Send when you’re ready.", "Bản nháp hiện tại sẽ bị thay thế. Nhấn Gửi khi bạn sẵn sàng.")) },
        confirmButton = { TextButton(onClick = { onConfirm(); onDismiss() }) { Text(tr("Replace", "Thay thế")) } },
        dismissButton = { TextButton(onClick = onDismiss) { Text(tr("Cancel", "Hủy"), color = palette.subtext) } },
    )
}

@Composable
internal fun NewConversationDialog(
    backendCapabilities: BackendCapabilities,
    newChatCapabilities: BackendCapabilities,
    chatAgents: List<ChatAgent>,
    agentChoicesAvailable: Boolean,
    agentsLoading: Boolean = false,
    newAgent: String,
    newChatAgent: String,
    onAgentSelected: (String) -> Unit,
    registeredProjects: List<RemoteProject>,
    newWorkspace: String,
    newProjectId: String,
    onWorkspaceSelected: (String, String) -> Unit,
    newChatModels: List<ModelOption>,
    newChatModelCatalogStatus: String,
    newChatModelsLoading: Boolean = false,
    model: String,
    newEffort: String,
    onModelSelected: (String) -> Unit,
    onEffortSelected: (String) -> Unit,
    permissionMode: String,
    onPermissionModeSelected: (String) -> Unit,
    agyStartMode: String,
    onAgyStartModeSelected: (String) -> Unit,
    canSwitch: Boolean,
    onCreate: () -> Unit,
    onDismiss: () -> Unit,
    onNewProject: (() -> Unit)? = null,
    supportsOrchestratorRuns: Boolean = false,
    orchestratorConfig: OrchestratorConfigState? = null,
    orchestratorLoading: Boolean = false,
    orchestratorRunBusy: Boolean = false,
    orchestratorRunError: String = "",
    onClearOrchestratorRunError: () -> Unit = {},
    onConfigureOrchestratorRoles: () -> Unit = {},
    onConfigureOrchestratorRole: ((String) -> Unit)? = null,
    onStartOrchestratorRun: (goal: String, workspace: String, projectId: String, skipDeployer: Boolean) -> Unit = { _, _, _, _ -> },
    defaultAgent: String = "",
    onSetDefaultAgent: ((String) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    var entryTab by remember { mutableIntStateOf(0) }
    var orchGoal by remember { mutableStateOf("") }
    var orchIncludeDeployer by remember { mutableStateOf(true) }
    var projectMenu by remember { mutableStateOf(false) }
    val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
    val showStartOptions = optionsOnlyNew && newChatCapabilities.startOptions
    val isOrchTab = supportsOrchestratorRuns && entryTab == 1
    val launchingOrch = isOrchTab && orchestratorRunBusy
    val orchBlocking = if (isOrchTab) {
        orchestratorBlockingReason(
            config = orchestratorConfig,
            loading = orchestratorLoading,
            includePlanner = true,
            includeDeployer = orchIncludeDeployer,
        )
    } else ""
    val canCreate = if (isOrchTab) {
        canSwitch && !orchestratorRunBusy && orchBlocking.isBlank() && orchGoal.isNotBlank()
    } else {
        canSwitch &&
            (!backendCapabilities.agentDiscovery || chatAgents.any { it.id == newChatAgent && it.ready }) &&
            (optionsOnlyNew || (model.isNotBlank() && validModelId(model)))
    }

    val providerSummary = when {
        optionsOnlyNew -> if (showStartOptions) {
            tr("Uses your host’s ${newChatCapabilities.label} CLI.", "Dùng CLI ${newChatCapabilities.label} trên máy chủ của bạn.")
        } else {
            tr("Uses ${newChatCapabilities.label}’s default model on your host.", "Dùng mô hình mặc định của ${newChatCapabilities.label} trên máy chủ.")
        }
        newChatCapabilities.requiresStartModel -> tr(
            "Uses ${newChatCapabilities.label} models available in the selected workspace.",
            "Dùng các mô hình ${newChatCapabilities.label} khả dụng trong thư mục làm việc đã chọn.",
        )
        else -> tr(
            "Uses your host’s ${newChatCapabilities.label} provider.",
            "Dùng nhà cung cấp ${newChatCapabilities.label} trên máy chủ của bạn.",
        )
    }

    ModexBottomSheet(
        title = tr("New conversation", "Cuộc trò chuyện mới"),
        leading = { ChatGlyph(ChatIcon.New, color = palette.accent) },
        trailing = {
            TextButton(onClick = { if (!launchingOrch) onDismiss() }, enabled = !launchingOrch) {
                Text(tr("Cancel", "Hủy"), color = palette.subtext)
            }
        },
        onDismiss = { if (!launchingOrch) onDismiss() },
    ) {
        if (supportsOrchestratorRuns) {
            ModexSegmentedControl(
                options = listOf(
                    0 to tr("Single agent", "Chat đơn"),
                    1 to tr("Orchestrator", "Điều phối"),
                ),
                selected = entryTab,
                enabled = !launchingOrch,
                onSelect = {
                    if (orchestratorRunError.isNotBlank()) onClearOrchestratorRunError()
                    entryTab = it
                },
            )
        }
        Column(
            Modifier.fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (!isOrchTab && agentChoicesAvailable) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    SheetGroupCard(label = tr("Agent", "Tác nhân")) {
                        chatAgents.forEachIndexed { idx, agent ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val isSelected = newAgent == agent.id
                            val isDefAgent = defaultAgent.isNotBlank() && agent.id == defaultAgent
                            SheetActionRow(
                                leading = {
                                    AgentLogo(
                                        agent.id,
                                        size = 18.dp,
                                        tint = if (agent.ready) palette.text else palette.subtext.copy(alpha = 0.55f),
                                    )
                                },
                                title = agent.label,
                                subtitle = when {
                                    !agent.ready && agent.reason.isNotBlank() -> agent.reason
                                    isDefAgent -> tr("Default agent", "Tác nhân mặc định")
                                    else -> null
                                },
                                enabled = agent.ready,
                                selected = isSelected,
                                onClick = { onAgentSelected(agent.id) },
                            )
                        }
                    }
                    if (onSetDefaultAgent != null && chatAgents.any { it.id == newChatAgent && it.ready }) {
                        val isCurrentDefault = defaultAgent == newChatAgent
                        DefaultModelControlRow(
                            agentLabel = newChatCapabilities.label,
                            isDefault = isCurrentDefault,
                            enabled = !launchingOrch,
                            setLabel = tr("Set ${newChatCapabilities.label} as default agent", "Đặt ${newChatCapabilities.label} làm tác nhân mặc định"),
                            defaultLabel = tr("Default agent: ${newChatCapabilities.label}", "Tác nhân mặc định: ${newChatCapabilities.label}"),
                            onSetDefault = { onSetDefaultAgent(newChatAgent) },
                            onClearDefault = { onSetDefaultAgent("") },
                        )
                    }
                    Text(
                        providerSummary,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        modifier = Modifier.padding(horizontal = 4.dp),
                    )
                }
            } else if (!isOrchTab && agentsLoading) {
                val pulse = rememberSkeletonPulse("newChatAgentsSkeleton")
                SheetGroupCard(label = tr("Agent", "Tác nhân")) {
                    repeat(2) { idx ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        SkeletonListRow(leadingSize = 18.dp, pulseAlpha = pulse.value)
                    }
                }
            } else if (!isOrchTab) {
                Text(
                    providerSummary,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }

            if (backendCapabilities.projects) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        tr("Project", "Dự án"),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                        modifier = Modifier.padding(horizontal = 2.dp),
                    )
                    Box {
                        val projectSelected = newProjectId.isNotBlank() || newWorkspace.isNotBlank()
                        val outsideProjectsLabel = tr("Outside projects", "Ngoài dự án")
                        ModexPickerButton(
                            text = registeredProjects.firstOrNull { it.id == newProjectId }?.name
                                ?: newWorkspace.ifBlank { outsideProjectsLabel },
                            leading = {
                                ChatGlyph(
                                    ChatIcon.Folder,
                                    color = if (projectSelected) palette.accent else palette.subtext,
                                )
                            },
                            enabled = !launchingOrch,
                            onClick = { projectMenu = true },
                        )
                        ModexFloatingMenu(expanded = projectMenu, onDismissRequest = { projectMenu = false }, modifier = Modifier.widthIn(min = 240.dp, max = 320.dp)) {
                            ModexPopoverActionRow(
                                icon = ChatIcon.Folder,
                                title = outsideProjectsLabel,
                                selected = !projectSelected,
                                trailing = if (!projectSelected) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                                onClick = {
                                    if (orchestratorRunError.isNotBlank()) onClearOrchestratorRunError()
                                    onWorkspaceSelected("", "")
                                    projectMenu = false
                                },
                            )
                            registeredProjects.forEach { project ->
                                project.roots.forEach { root ->
                                    val isChosen = newProjectId == project.id && newWorkspace == root
                                    ModexPopoverActionRow(
                                        icon = ChatIcon.Folder,
                                        title = project.name,
                                        subtitle = root,
                                        selected = isChosen,
                                        trailing = if (isChosen) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                                        onClick = {
                                            if (orchestratorRunError.isNotBlank()) onClearOrchestratorRunError()
                                            onWorkspaceSelected(root, project.id)
                                            projectMenu = false
                                        },
                                    )
                                }
                            }
                            if (backendCapabilities.projectCreation && onNewProject != null) {
                                ModexPopoverDivider()
                                ModexPopoverActionRow(
                                    icon = ChatIcon.FolderPlus,
                                    title = tr("New project…", "Dự án mới…"),
                                    selected = true,
                                    onClick = { projectMenu = false; onNewProject() },
                                )
                            }
                        }
                    }
                    if (newWorkspace.isNotBlank()) {
                        Text(
                            newWorkspace,
                            style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                            color = palette.subtext,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.padding(horizontal = 2.dp),
                        )
                    }
                }
            }

            if (isOrchTab) {
                ModexTextField(
                    label = tr("Task goal", "Mục tiêu tác vụ"),
                    value = orchGoal,
                    onValueChange = {
                        orchGoal = it
                        if (orchestratorRunError.isNotBlank()) onClearOrchestratorRunError()
                    },
                    placeholder = tr("Describe what the 4 agents should plan, build, review & verify…", "Mô tả việc 4 agent cần lập kế hoạch, code, review & kiểm tra…"),
                    enabled = !launchingOrch,
                    singleLine = false,
                    maxLines = 4,
                )
                SheetGroupCard {
                    SheetSwitchRow(
                        title = tr("Include Deployer", "Chạy thêm bước Deployer"),
                        subtitle = tr(
                            "Run final verification/delivery step after Reviewer sign-off",
                            "Chạy bước kiểm tra/đóng gói cuối sau khi Reviewer đồng ý",
                        ),
                        checked = orchIncludeDeployer,
                        enabled = !launchingOrch,
                        onCheckedChange = {
                            orchIncludeDeployer = it
                            if (orchestratorRunError.isNotBlank()) onClearOrchestratorRunError()
                        },
                    )
                }
                OrchestratorRolesPreviewCard(
                    config = orchestratorConfig,
                    loading = orchestratorLoading,
                    includePlanner = true,
                    includeDeployer = orchIncludeDeployer,
                    enabled = !launchingOrch,
                    onConfigureRoles = onConfigureOrchestratorRoles,
                    onConfigureRole = onConfigureOrchestratorRole,
                )
                if (orchBlocking.isNotBlank()) {
                    Text(orchBlocking, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                }
            } else if (!optionsOnlyNew || showStartOptions) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        tr("Model", "Mô hình"),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                        modifier = Modifier.padding(horizontal = 2.dp),
                    )
                    key(newChatAgent) {
                        ModelPicker(
                            newChatModels,
                            newChatModelCatalogStatus,
                            model,
                            allowCustom = !optionsOnlyNew && newChatCapabilities.customModelInput,
                            loading = newChatModelsLoading,
                            onChange = onModelSelected,
                        )
                    }
                }
                if (!optionsOnlyNew || model.isNotBlank() || newChatModels.isNotEmpty() || newChatModelsLoading) {
                    ModexGlassCard(
                        shape = RoundedCornerShape(12.dp),
                        baseColor = palette.mantle,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Box(Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp)) {
                            ReasoningControl(
                                model = newChatModels.firstOrNull { it.model == model },
                                value = newEffort,
                                loading = newChatModelsLoading,
                                onChange = onEffortSelected,
                            )
                        }
                    }
                }
                if (newChatCapabilities.permissionProfiles) {
                    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                        SheetGroupCard(label = tr("Permissions", "Quyền hạn")) {
                            permissionModes.entries.forEachIndexed { idx, (mode, label) ->
                                if (idx > 0) HorizontalDivider(color = palette.hairline)
                                val displayLabel = when (mode) {
                                    "host-default" -> tr(label, "Mặc định máy chủ")
                                    "read-only" -> tr(label, "Chỉ đọc")
                                    "workspace-write" -> tr(label, "Ghi trong workspace")
                                    "full-access" -> tr(label, "Toàn quyền")
                                    else -> label
                                }
                                SheetActionRow(
                                    title = displayLabel,
                                    selected = permissionMode == mode,
                                    accentColor = if (mode == "full-access" && permissionMode == mode) palette.danger else null,
                                    onClick = { onPermissionModeSelected(mode) },
                                )
                            }
                        }
                        Text(
                            when (permissionMode) {
                                "full-access" -> tr(
                                    "Unrestricted access with no command approval prompts.",
                                    "Quyền truy cập không giới hạn, không hỏi duyệt lệnh.",
                                )
                                "host-default" -> tr(
                                    "Inherits your host configuration, which may allow full access.",
                                    "Kế thừa cấu hình máy chủ của bạn, có thể cho phép toàn quyền.",
                                )
                                else -> tr(
                                    "Requests user approval when sandbox restrictions need to be lifted. Host policy may restrict this mode.",
                                    "Hỏi duyệt khi cần nới lỏng giới hạn sandbox. Chính sách máy chủ có thể giới hạn chế độ này.",
                                )
                            },
                            style = MaterialTheme.typography.bodySmall,
                            color = if (permissionMode == "full-access") palette.danger else palette.subtext,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                    }
                }
                if (showStartOptions && newChatCapabilities.sessionModes) {
                    SheetGroupCard(label = tr("Execution mode", "Chế độ thực thi")) {
                        antigravityStartModes.entries.forEachIndexed { idx, (mode, meta) ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val (title, description) = meta
                            val displayTitle = when (mode) {
                                "default" -> tr(title, "Mặc định")
                                "accept-edits" -> tr(title, "Tự duyệt sửa tệp")
                                "auto" -> tr(title, "Tự động")
                                "plan" -> tr(title, "Chế độ Plan")
                                else -> title
                            }
                            val displayDescription = when (mode) {
                                "default" -> tr(description, "Hỏi trước khi sửa tệp và chạy lệnh, theo cài đặt quyền hạn của bạn.")
                                "accept-edits" -> tr(description, "Duyệt sửa tệp trong workspace mà không cần hỏi.")
                                "auto" -> tr(description, "Tự duyệt sửa tệp và lệnh an toàn; hỏi trước các thao tác không thể hoàn tác.")
                                "plan" -> tr(description, "Lập kế hoạch cẩn thận trước khi thực thi tác vụ.")
                                else -> description
                            }
                            val selectedMode = agyStartMode == mode
                            SheetActionRow(
                                title = displayTitle,
                                subtitle = displayDescription,
                                selected = selectedMode,
                                accentColor = if (mode == "plan") palette.planAccent else palette.accent,
                                onClick = { onAgyStartModeSelected(mode) },
                            )
                        }
                    }
                }
            }
        }

        if (isOrchTab && orchestratorRunError.isNotBlank()) {
            SheetErrorBox(orchestratorRunError)
        }

        Button(
            enabled = canCreate,
            onClick = {
                if (isOrchTab) {
                    onStartOrchestratorRun(
                        orchGoal.trim(),
                        if (backendCapabilities.projects) newWorkspace else "",
                        if (backendCapabilities.projects) newProjectId else "",
                        !orchIncludeDeployer,
                    )
                } else {
                    onCreate()
                }
            },
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            if (launchingOrch) {
                CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.onAccent)
                Spacer(Modifier.width(8.dp))
                Text(tr("Starting…", "Đang bắt đầu…"))
            } else {
                Text(if (isOrchTab) tr("Start Orchestrator", "Bắt đầu Điều phối") else tr("Create chat", "Tạo cuộc trò chuyện"))
            }
        }
    }
}

@Composable
internal fun NamedModesSheet(
    sessionStatus: SessionStatus?,
    sessionStatusLoading: Boolean,
    sessionStatusError: String,
    modeActionEnabled: Boolean,
    modeUncertain: Boolean,
    connected: Boolean,
    onSelectMode: (String) -> Unit,
    onRefreshStatus: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val modes = sessionStatus?.availableModes.orEmpty()
    val currentMode = sessionStatus?.mode.orEmpty()
    ModexBottomSheet(
        title = tr("Primary agent", "Tác nhân chính"),
        leading = {
            ChatGlyph(
                executionModeIcon(currentMode),
                color = if (currentMode == "plan") palette.planAccent else palette.accent,
            )
        },
        trailing = {
            TextButton(onClick = onDismiss) { Text(tr("Close", "Đóng"), color = palette.subtext) }
        },
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier.fillMaxWidth().weight(1f, fill = false).verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (sessionStatusError.isNotBlank()) {
                SheetErrorBox(sessionStatusError)
            }
            if (sessionStatusLoading && modes.isEmpty()) {
                val loadingDesc = tr("Loading primary agents", "Đang tải tác nhân chính")
                val pulse = rememberSkeletonPulse("namedModesSkeleton")
                SheetGroupCard {
                    Column(Modifier.fillMaxWidth().semantics { contentDescription = loadingDesc }) {
                        repeat(3) { idx ->
                            if (idx > 0) HorizontalDivider(color = softHairline(palette))
                            SkeletonListRow(leadingSize = 20.dp, pulseAlpha = pulse.value)
                        }
                    }
                }
            } else {
                SheetGroupCard {
                    if (sessionStatusLoading) {
                        val loadingDesc = tr("Loading primary agents", "Đang tải tác nhân chính")
                        LinearProgressIndicator(
                            modifier = Modifier.fillMaxWidth().height(2.dp).semantics { contentDescription = loadingDesc },
                            color = palette.accent,
                            trackColor = palette.base,
                        )
                    }
                    if (modes.isEmpty()) {
                        Text(
                            tr("No primary agents reported for this workspace yet.", "Chưa có tác nhân chính nào được báo cáo cho workspace này."),
                            Modifier.padding(14.dp),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    } else {
                        modes.forEachIndexed { idx, option ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val isSelected = currentMode == option.id
                            val canSelect = modeActionEnabled && !isSelected
                            SheetActionRow(
                                icon = executionModeIcon(option.id),
                                title = option.label,
                                subtitle = option.subtitleText(),
                                enabled = canSelect,
                                selected = isSelected,
                                accentColor = if (option.id == "plan") palette.planAccent else palette.accent,
                                onClick = {
                                    onSelectMode(option.id)
                                    onDismiss()
                                },
                            )
                        }
                    }
                    if (modes.isEmpty() || sessionStatusError.isNotBlank() || modeUncertain) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Refresh,
                            title = tr("Refresh agents", "Làm mới tác nhân"),
                            enabled = connected && !sessionStatusLoading,
                            onClick = onRefreshStatus,
                        )
                    }
                }
            }
        }
    }
}
