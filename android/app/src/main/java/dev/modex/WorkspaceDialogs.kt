package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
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
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Delete project?") },
        text = { Text("Remove project “$label”$detail from Modex? Files on disk are kept, and conversations in this project move to Recents.") },
        confirmButton = {
            TextButton(
                enabled = connected && target.id !in actionProjects,
                onClick = { onConfirm(target.id); onDismiss() },
            ) { Text("Delete project", color = palette.danger) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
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
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Delete conversation?") },
        text = { Text("Permanently delete “$title” and its history? This cannot be undone. Conversations required by a fork cannot be deleted.") },
        confirmButton = {
            TextButton(
                enabled = connected && threadId !in actionThreads,
                onClick = { onConfirm(threadId); onDismiss() },
            ) { Text("Delete permanently", color = palette.danger) }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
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
    val trimmedRename = renameInput.trim()
    val renameValid = trimmedRename.isNotEmpty() && trimmedRename.toByteArray(Charsets.UTF_8).size <= 256 && trimmedRename.none { it.isISOControl() }
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Rename conversation") },
        text = {
            OutlinedTextField(
                value = renameInput,
                onValueChange = { value -> onRenameInputChange(value.replace('\n', ' ').replace('\r', ' ')) },
                singleLine = true,
                placeholder = { Text("Conversation title") },
                isError = renameInput.isNotEmpty() && !renameValid,
                modifier = Modifier.fillMaxWidth(),
            )
        },
        confirmButton = {
            TextButton(
                enabled = connected && renameValid && threadId !in actionThreads,
                onClick = { onConfirm(threadId, trimmedRename); onDismiss() },
            ) { Text("Save") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

@Composable
internal fun TakeoverDialog(
    title: String,
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Take over on phone?") },
        text = { Text("Close the registered CLI for “$title” on your computer. Running work can be interrupted; background commands may continue. Modex reopens the same session without resending prompts.") },
        confirmButton = { TextButton(onClick = { onDismiss(); onConfirm() }) { Text("Close CLI and take over") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
}

@Composable
internal fun ReplaceDraftDialog(
    onConfirm: () -> Unit,
    onDismiss: () -> Unit,
) {
    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("Replace draft?") },
        text = { Text("Your current draft will be replaced. Press Send when you’re ready.") },
        confirmButton = { TextButton(onClick = { onConfirm(); onDismiss() }) { Text("Replace") } },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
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
) {
    val palette = LocalModexPalette.current
    var projectMenu by remember { mutableStateOf(false) }
    val optionsOnlyNew = newChatCapabilities.sessionOptions && !newChatCapabilities.turnModelOverride
    val showStartOptions = optionsOnlyNew && newChatCapabilities.startOptions

    AlertDialog(
        onDismissRequest = onDismiss,
        title = { Text("New conversation") },
        text = {
            Column(Modifier.verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(12.dp)) {
                if (agentChoicesAvailable) {
                    Text("Agent", style = MaterialTheme.typography.labelLarge, color = palette.subtext)
                    Column(Modifier.selectableGroup()) {
                        chatAgents.forEach { agent ->
                            Row(
                                Modifier.fillMaxWidth().selectable(
                                    selected = newAgent == agent.id,
                                    enabled = agent.ready,
                                    role = Role.RadioButton,
                                    onClick = { onAgentSelected(agent.id) },
                                ).heightIn(min = 48.dp),
                                verticalAlignment = Alignment.CenterVertically,
                            ) {
                                RadioButton(selected = newAgent == agent.id, onClick = null, enabled = agent.ready)
                                Spacer(Modifier.width(8.dp))
                                AgentLogo(agent.id, size = 18.dp, tint = if (agent.ready) palette.text else palette.subtext)
                                Spacer(Modifier.width(10.dp))
                                Column(Modifier.weight(1f)) {
                                    Text(agent.label, color = if (agent.ready) palette.text else palette.subtext)
                                    if (!agent.ready && agent.reason.isNotBlank()) Text(agent.reason, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                }
                            }
                        }
                    }
                }
                Text(
                    when {
                        optionsOnlyNew -> if (showStartOptions) "Uses your host’s ${newChatCapabilities.label} CLI." else "Uses ${newChatCapabilities.label}’s default model on your host."
                        newChatCapabilities.requiresStartModel -> "Uses ${newChatCapabilities.label} models available in the selected workspace."
                        else -> "Uses your host’s ${newChatCapabilities.label} provider."
                    },
                    color = palette.subtext,
                )
                if (backendCapabilities.projects) Box {
                    OutlinedButton(onClick = { projectMenu = true }, modifier = Modifier.fillMaxWidth(), shape = RoundedCornerShape(10.dp)) {
                        ChatGlyph(ChatIcon.Folder)
                        Text(registeredProjects.firstOrNull { it.id == newProjectId }?.name ?: newWorkspace.ifBlank { "Outside projects" }, Modifier.weight(1f).padding(horizontal = 8.dp), maxLines = 1, overflow = TextOverflow.Ellipsis)
                        ChatGlyph(ChatIcon.ChevronDown)
                    }
                    ModexDropdownMenu(expanded = projectMenu, onDismissRequest = { projectMenu = false }) {
                        DropdownMenuItem(text = { Text("Outside projects") }, leadingIcon = { ChatGlyph(ChatIcon.Folder) }, onClick = { onWorkspaceSelected("", ""); projectMenu = false })
                        registeredProjects.forEach { project ->
                            project.roots.forEach { root ->
                                DropdownMenuItem(
                                    text = { Column { Text(project.name); Text(root, style = MaterialTheme.typography.labelSmall, color = palette.subtext) } },
                                    leadingIcon = { ChatGlyph(ChatIcon.Folder) },
                                    onClick = { onWorkspaceSelected(root, project.id); projectMenu = false },
                                )
                            }
                        }
                    }
                }
                if (backendCapabilities.projects) Text(newWorkspace.ifBlank { "Outside projects" }, style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                if (!optionsOnlyNew || showStartOptions) {
                    ModelPicker(newChatModels, newChatModelCatalogStatus, model, allowCustom = !optionsOnlyNew && newChatCapabilities.customModelInput, onChange = onModelSelected)
                    if (!optionsOnlyNew || model.isNotBlank() || newChatModels.isNotEmpty()) {
                        ReasoningControl(newChatModels.firstOrNull { it.model == model }, newEffort, onEffortSelected)
                    }
                    if (newChatCapabilities.permissionProfiles) Column(Modifier.selectableGroup()) {
                        permissionModes.forEach { (mode, label) ->
                            Row(Modifier.fillMaxWidth().selectable(selected = permissionMode == mode, role = Role.RadioButton, onClick = { onPermissionModeSelected(mode) }).heightIn(min = 48.dp), verticalAlignment = Alignment.CenterVertically) {
                                RadioButton(selected = permissionMode == mode, onClick = null)
                                Spacer(Modifier.width(12.dp))
                                Text(label)
                            }
                        }
                    }
                    if (newChatCapabilities.permissionProfiles) Text(
                        when (permissionMode) {
                            "full-access" -> "Unrestricted access with no command approval prompts."
                            "host-default" -> "Inherits your host configuration, which may allow full access."
                            else -> "Requests user approval when sandbox restrictions need to be lifted. Host policy may restrict this mode."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = if (permissionMode == "full-access") MaterialTheme.colorScheme.error else palette.subtext,
                    )
                    if (showStartOptions && newChatCapabilities.sessionModes) {
                        Text("Execution mode", style = MaterialTheme.typography.labelLarge, color = palette.subtext)
                        Column(Modifier.selectableGroup()) {
                            antigravityStartModes.forEach { (mode, meta) ->
                                val (title, description) = meta
                                val selectedMode = agyStartMode == mode
                                Row(
                                    Modifier.fillMaxWidth().selectable(selected = selectedMode, role = Role.RadioButton, onClick = { onAgyStartModeSelected(mode) }).padding(vertical = 6.dp).heightIn(min = 48.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    RadioButton(selected = selectedMode, onClick = null)
                                    Spacer(Modifier.width(12.dp))
                                    Column {
                                        Text(title, color = if (selectedMode && mode == "plan") Mocha.Pink else palette.text)
                                        Text(description, style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            TextButton(
                enabled = canSwitch && (!backendCapabilities.agentDiscovery || chatAgents.any { it.id == newChatAgent && it.ready }) && (optionsOnlyNew || (model.isNotBlank() && validModelId(model))),
                onClick = onCreate,
            ) { Text("Create chat") }
        },
        dismissButton = { TextButton(onClick = onDismiss) { Text("Cancel") } },
    )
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
                            enabled = canSelect || isSelected,
                            selected = isSelected,
                            accentColor = if (option.id == "plan") palette.planAccent else palette.accent,
                            onClick = {
                                if (canSelect) {
                                    onSelectMode(option.id)
                                    onDismiss()
                                }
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
