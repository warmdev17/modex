package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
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
        title = { Text("Delete project?") },
        text = { Text("Remove project “$label”$detail and permanently delete all conversations in this project? This cannot be undone. Files on disk are kept.") },
        confirmButton = {
            TextButton(
                enabled = connected && target.id !in actionProjects,
                onClick = { onConfirm(target.id); onDismiss() },
            ) { Text("Delete project", color = palette.danger) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel", color = palette.subtext) } },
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
        title = { Text("Delete conversation?") },
        text = { Text("Permanently delete “$title” and its history? This cannot be undone. Conversations required by a fork cannot be deleted.") },
        confirmButton = {
            TextButton(
                enabled = connected && threadId !in actionThreads,
                onClick = { onConfirm(threadId); onDismiss() },
            ) { Text("Delete permanently", color = palette.danger) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel", color = palette.subtext) } },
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
        title = { Text("Rename conversation") },
        text = {
            OutlinedTextField(
                value = renameInput,
                onValueChange = { value -> onRenameInputChange(value.replace('\n', ' ').replace('\r', ' ')) },
                singleLine = true,
                placeholder = { Text("Conversation title") },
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
            ) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel", color = palette.subtext) } },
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
        title = { Text("Take over on phone?") },
        text = { Text("Close the registered CLI for “$title” on your computer. Running work can be interrupted; background commands may continue. Modex reopens the same session without resending prompts.") },
        confirmButton = { TextButton(onClick = { onDismiss(); onConfirm() }) { Text("Close CLI and take over") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel", color = palette.subtext) } },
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
        title = { Text("Replace draft?") },
        text = { Text("Your current draft will be replaced. Press Send when you’re ready.") },
        confirmButton = { TextButton(onClick = { onConfirm(); onDismiss() }) { Text("Replace") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel", color = palette.subtext) } },
    )
}

@Composable
internal fun NewConversationDialog(
    backendCapabilities: BackendCapabilities,
    newChatCapabilities: BackendCapabilities,
    chatAgents: List<ChatAgent>,
    agentChoicesAvailable: Boolean,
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
) {
    val palette = LocalModexPalette.current
    var projectMenu by remember { mutableStateOf(false) }
    val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
    val showStartOptions = optionsOnlyNew && newChatCapabilities.startOptions
    val canCreate = canSwitch &&
        (!backendCapabilities.agentDiscovery || chatAgents.any { it.id == newChatAgent && it.ready }) &&
        (optionsOnlyNew || (model.isNotBlank() && validModelId(model)))

    ModexBottomSheet(
        title = "New conversation",
        leading = { ChatGlyph(ChatIcon.New, color = palette.accent) },
        trailing = {
            TextButton(onClick = onDismiss) { Text("Cancel", color = palette.subtext) }
        },
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier.fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (agentChoicesAvailable) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    SheetGroupCard(label = "Agent") {
                        chatAgents.forEachIndexed { idx, agent ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val isSelected = newAgent == agent.id
                            SheetActionRow(
                                leading = {
                                    AgentLogo(
                                        agent.id,
                                        size = 18.dp,
                                        tint = if (agent.ready) palette.text else palette.subtext.copy(alpha = 0.55f),
                                    )
                                },
                                title = agent.label,
                                subtitle = if (!agent.ready && agent.reason.isNotBlank()) agent.reason else null,
                                enabled = agent.ready,
                                selected = isSelected,
                                onClick = { onAgentSelected(agent.id) },
                            )
                        }
                    }
                    Text(
                        when {
                            optionsOnlyNew -> if (showStartOptions) "Uses your host’s ${newChatCapabilities.label} CLI." else "Uses ${newChatCapabilities.label}’s default model on your host."
                            newChatCapabilities.requiresStartModel -> "Uses ${newChatCapabilities.label} models available in the selected workspace."
                            else -> "Uses your host’s ${newChatCapabilities.label} provider."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        modifier = Modifier.padding(horizontal = 4.dp),
                    )
                }
            } else {
                Text(
                    when {
                        optionsOnlyNew -> if (showStartOptions) "Uses your host’s ${newChatCapabilities.label} CLI." else "Uses ${newChatCapabilities.label}’s default model on your host."
                        newChatCapabilities.requiresStartModel -> "Uses ${newChatCapabilities.label} models available in the selected workspace."
                        else -> "Uses your host’s ${newChatCapabilities.label} provider."
                    },
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }

            if (backendCapabilities.projects) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        "Project",
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                        modifier = Modifier.padding(horizontal = 2.dp),
                    )
                    Box {
                        val projectSelected = newProjectId.isNotBlank() || newWorkspace.isNotBlank()
                        ModexPickerButton(
                            text = registeredProjects.firstOrNull { it.id == newProjectId }?.name
                                ?: newWorkspace.ifBlank { "Outside projects" },
                            leading = {
                                ChatGlyph(
                                    ChatIcon.Folder,
                                    color = if (projectSelected) palette.accent else palette.subtext,
                                )
                            },
                            onClick = { projectMenu = true },
                        )
                        ModexDropdownMenu(expanded = projectMenu, onDismissRequest = { projectMenu = false }) {
                            DropdownMenuItem(
                                text = { Text("Outside projects") },
                                leadingIcon = { ChatGlyph(ChatIcon.Folder, color = palette.subtext) },
                                trailingIcon = if (!projectSelected) ({ ChatGlyph(ChatIcon.Check, color = palette.accent) }) else null,
                                onClick = { onWorkspaceSelected("", ""); projectMenu = false },
                            )
                            registeredProjects.forEach { project ->
                                project.roots.forEach { root ->
                                    val isChosen = newProjectId == project.id && newWorkspace == root
                                    DropdownMenuItem(
                                        text = {
                                            Column {
                                                Text(project.name)
                                                Text(
                                                    root,
                                                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                                    color = palette.subtext,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        },
                                        leadingIcon = { ChatGlyph(ChatIcon.Folder, color = if (isChosen) palette.accent else palette.subtext) },
                                        trailingIcon = if (isChosen) ({ ChatGlyph(ChatIcon.Check, color = palette.accent) }) else null,
                                        onClick = { onWorkspaceSelected(root, project.id); projectMenu = false },
                                    )
                                }
                            }
                            if (backendCapabilities.projectCreation && onNewProject != null) {
                                HorizontalDivider(color = palette.hairline)
                                DropdownMenuItem(
                                    text = { Text("New project…", color = palette.accent, fontWeight = FontWeight.Medium) },
                                    leadingIcon = { ChatGlyph(ChatIcon.FolderPlus, color = palette.accent) },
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

            if (!optionsOnlyNew || showStartOptions) {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        "Model",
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
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(12.dp),
                        border = BorderStroke(0.5.dp, palette.hairline),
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
                        SheetGroupCard(label = "Permissions") {
                            permissionModes.entries.forEachIndexed { idx, (mode, label) ->
                                if (idx > 0) HorizontalDivider(color = palette.hairline)
                                SheetActionRow(
                                    title = label,
                                    selected = permissionMode == mode,
                                    accentColor = if (mode == "full-access" && permissionMode == mode) palette.danger else null,
                                    onClick = { onPermissionModeSelected(mode) },
                                )
                            }
                        }
                        Text(
                            when (permissionMode) {
                                "full-access" -> "Unrestricted access with no command approval prompts."
                                "host-default" -> "Inherits your host configuration, which may allow full access."
                                else -> "Requests user approval when sandbox restrictions need to be lifted. Host policy may restrict this mode."
                            },
                            style = MaterialTheme.typography.bodySmall,
                            color = if (permissionMode == "full-access") palette.danger else palette.subtext,
                            modifier = Modifier.padding(horizontal = 4.dp),
                        )
                    }
                }
                if (showStartOptions && newChatCapabilities.sessionModes) {
                    SheetGroupCard(label = "Execution mode") {
                        antigravityStartModes.entries.forEachIndexed { idx, (mode, meta) ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val (title, description) = meta
                            val selectedMode = agyStartMode == mode
                            SheetActionRow(
                                title = title,
                                subtitle = description,
                                selected = selectedMode,
                                accentColor = if (mode == "plan") palette.planAccent else palette.accent,
                                onClick = { onAgyStartModeSelected(mode) },
                            )
                        }
                    }
                }
            }
        }

        Button(
            enabled = canCreate,
            onClick = onCreate,
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            Text("Create chat")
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
    ModexBottomSheet(title = "Primary agent", onDismiss = onDismiss) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetGroupCard {
                if (sessionStatusError.isNotBlank()) {
                    Text(sessionStatusError, Modifier.padding(14.dp), style = MaterialTheme.typography.bodySmall, color = palette.danger)
                }
                if (sessionStatusLoading) {
                    LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.base)
                }
                if (modes.isEmpty()) {
                    if (!sessionStatusLoading) {
                        Text(
                            "No primary agents reported for this workspace yet.",
                            Modifier.padding(14.dp),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                } else {
                    modes.forEachIndexed { idx, option ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        val isSelected = currentMode == option.id
                        val canSelect = modeActionEnabled && !isSelected
                        SheetActionRow(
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
                        title = "Refresh agents",
                        enabled = connected && !sessionStatusLoading,
                        onClick = onRefreshStatus,
                    )
                }
            }
        }
    }
}
