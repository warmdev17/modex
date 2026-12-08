package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.role
import androidx.compose.ui.semantics.selected
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun modexOutlinedTextFieldColors(): TextFieldColors {
    val palette = LocalModexPalette.current
    return OutlinedTextFieldDefaults.colors(
        focusedContainerColor = palette.mantle,
        unfocusedContainerColor = palette.mantle,
        disabledContainerColor = palette.mantle.copy(alpha = 0.6f),
        errorContainerColor = palette.mantle,
        focusedBorderColor = palette.accent,
        unfocusedBorderColor = palette.hairline,
        disabledBorderColor = palette.hairline.copy(alpha = 0.5f),
        errorBorderColor = palette.danger,
        focusedTextColor = palette.text,
        unfocusedTextColor = palette.text,
        disabledTextColor = palette.subtext,
        errorTextColor = palette.text,
        focusedPlaceholderColor = palette.subtext.copy(alpha = 0.7f),
        unfocusedPlaceholderColor = palette.subtext.copy(alpha = 0.7f),
        disabledPlaceholderColor = palette.subtext.copy(alpha = 0.45f),
        focusedLabelColor = palette.accent,
        unfocusedLabelColor = palette.subtext,
        disabledLabelColor = palette.subtext.copy(alpha = 0.5f),
        errorLabelColor = palette.danger,
        cursorColor = palette.accent,
        errorCursorColor = palette.danger,
    )
}

@Composable
internal fun ModexAlertDialog(
    onDismissRequest: () -> Unit,
    title: @Composable () -> Unit,
    text: (@Composable () -> Unit)? = null,
    confirmButton: @Composable () -> Unit,
    dismissButton: (@Composable () -> Unit)? = null,
    icon: (@Composable () -> Unit)? = null,
    titleContentColor: Color = LocalModexPalette.current.text,
) {
    val palette = LocalModexPalette.current
    AlertDialog(
        onDismissRequest = onDismissRequest,
        containerColor = palette.base,
        titleContentColor = titleContentColor,
        textContentColor = palette.text,
        tonalElevation = 0.dp,
        shape = RoundedCornerShape(14.dp),
        icon = icon,
        title = {
            ProvideTextStyle(MaterialTheme.typography.titleMedium.copy(fontWeight = FontWeight.SemiBold)) {
                title()
            }
        },
        text = text,
        confirmButton = confirmButton,
        dismissButton = dismissButton,
    )
}

@Composable
internal fun <T> ModexSegmentedControl(
    options: List<Pair<T, String>>,
    selected: T,
    onSelect: (T) -> Unit,
    modifier: Modifier = Modifier,
    enabled: Boolean = true,
) {
    val palette = LocalModexPalette.current
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(10.dp),
        border = BorderStroke(0.5.dp, palette.hairline),
        modifier = modifier.fillMaxWidth(),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(3.dp).selectableGroup(),
            horizontalArrangement = Arrangement.spacedBy(3.dp),
        ) {
            options.forEach { (value, label) ->
                val isSelected = value == selected
                Surface(
                    onClick = { if (enabled && !isSelected) onSelect(value) },
                    enabled = enabled,
                    color = if (isSelected) palette.surface else Color.Transparent,
                    shape = RoundedCornerShape(8.dp),
                    modifier = Modifier
                        .weight(1f)
                        .heightIn(min = 40.dp)
                        .semantics {
                            this.selected = isSelected
                            this.role = Role.Tab
                        },
                ) {
                    Box(
                        contentAlignment = Alignment.Center,
                        modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                    ) {
                        Text(
                            label,
                            style = MaterialTheme.typography.labelLarge,
                            fontWeight = if (isSelected) FontWeight.SemiBold else FontWeight.Medium,
                            color = when {
                                !enabled -> palette.subtext.copy(alpha = 0.5f)
                                isSelected -> palette.text
                                else -> palette.subtext
                            },
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }
                }
            }
        }
    }
}

@Composable
internal fun ModexTextField(
    label: String,
    value: String,
    onValueChange: (String) -> Unit,
    modifier: Modifier = Modifier,
    placeholder: String = "",
    enabled: Boolean = true,
    isError: Boolean = false,
    singleLine: Boolean = true,
    monospace: Boolean = false,
    supportingText: String? = null,
    labelAction: (@Composable () -> Unit)? = null,
    keyboardOptions: KeyboardOptions = KeyboardOptions.Default,
) {
    val palette = LocalModexPalette.current
    val baseStyle: TextStyle = if (monospace) {
        MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace)
    } else {
        MaterialTheme.typography.bodyMedium
    }
    Column(modifier = modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(6.dp)) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 2.dp),
            verticalAlignment = Alignment.Bottom,
            horizontalArrangement = Arrangement.SpaceBetween,
        ) {
            Text(
                label,
                style = MaterialTheme.typography.labelMedium,
                color = if (isError) palette.danger else palette.subtext,
                modifier = if (labelAction != null) Modifier.padding(bottom = 4.dp) else Modifier,
            )
            labelAction?.invoke()
        }
        OutlinedTextField(
            value = value,
            onValueChange = onValueChange,
            placeholder = if (placeholder.isNotBlank()) ({
                Text(
                    placeholder,
                    style = baseStyle,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }) else null,
            textStyle = baseStyle,
            singleLine = singleLine,
            enabled = enabled,
            isError = isError,
            shape = RoundedCornerShape(10.dp),
            colors = modexOutlinedTextFieldColors(),
            keyboardOptions = keyboardOptions,
            modifier = Modifier.fillMaxWidth().semantics { contentDescription = label },
        )
        if (!supportingText.isNullOrBlank()) {
            Text(
                supportingText,
                style = MaterialTheme.typography.bodySmall,
                color = if (isError) palette.danger else palette.subtext,
                modifier = Modifier.padding(horizontal = 2.dp),
            )
        }
    }
}

@Composable
internal fun ModexPickerButton(
    text: String,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    leading: (@Composable () -> Unit)? = null,
    enabled: Boolean = true,
    keepVisualEnabled: Boolean = false,
    maxLines: Int = 1,
) {
    val palette = LocalModexPalette.current
    val visuallyEnabled = enabled || keepVisualEnabled
    Surface(
        onClick = onClick,
        enabled = enabled,
        color = palette.mantle,
        contentColor = if (visuallyEnabled) palette.text else palette.subtext,
        shape = RoundedCornerShape(10.dp),
        border = BorderStroke(0.5.dp, if (visuallyEnabled) palette.hairline else palette.hairline.copy(alpha = 0.5f)),
        modifier = modifier.fillMaxWidth().heightIn(min = 48.dp),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            leading?.invoke()
            Text(
                text,
                style = MaterialTheme.typography.bodyMedium,
                color = if (visuallyEnabled) palette.text else palette.subtext,
                maxLines = maxLines,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            ChatGlyph(
                ChatIcon.ChevronDown,
                color = if (visuallyEnabled) palette.subtext else palette.subtext.copy(alpha = 0.5f),
            )
        }
    }
}

@Composable
internal fun SheetSwitchRow(
    title: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit,
    subtitle: String? = null,
    enabled: Boolean = true,
) {
    val palette = LocalModexPalette.current
    Row(
        Modifier.fillMaxWidth()
            .heightIn(min = 52.dp)
            .clickable(enabled = enabled) { onCheckedChange(!checked) }
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                title,
                style = MaterialTheme.typography.bodyMedium,
                color = if (enabled) palette.text else palette.subtext.copy(alpha = 0.6f),
            )
            if (!subtitle.isNullOrBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
        }
        Switch(
            checked = checked,
            onCheckedChange = onCheckedChange,
            enabled = enabled,
            colors = SwitchDefaults.colors(
                checkedThumbColor = palette.base,
                checkedTrackColor = palette.accent,
                uncheckedThumbColor = palette.subtext,
                uncheckedTrackColor = palette.mantle,
                uncheckedBorderColor = palette.overlay,
            ),
            modifier = Modifier.semantics { contentDescription = title },
        )
    }
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun ModexBottomSheet(
    title: String,
    onDismiss: () -> Unit,
    leading: (@Composable () -> Unit)? = null,
    trailing: (@Composable () -> Unit)? = {
        TextButton(onClick = onDismiss) { Text("Done", color = LocalModexPalette.current.accent) }
    },
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    val sheetState = rememberModalBottomSheetState(skipPartiallyExpanded = true)
    ModalBottomSheet(
        onDismissRequest = onDismiss,
        sheetState = sheetState,
        containerColor = palette.base,
        contentColor = palette.text,
        tonalElevation = 0.dp,
        shape = RoundedCornerShape(topStart = 18.dp, topEnd = 18.dp),
        dragHandle = {
            BottomSheetDefaults.DragHandle(color = palette.overlay, width = 36.dp, height = 4.dp)
        },
    ) {
        Column(
            Modifier.fillMaxWidth()
                .navigationBarsPadding()
                .imePadding()
                .padding(horizontal = 16.dp)
                .padding(bottom = 20.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(
                Modifier.fillMaxWidth().heightIn(min = 44.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                leading?.invoke()
                Text(
                    title,
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f).semantics { heading() },
                )
                trailing?.invoke()
            }
            content()
        }
    }
}

@Composable
internal fun SheetGroupCard(
    label: String? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    val palette = LocalModexPalette.current
    Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
        if (!label.isNullOrBlank()) {
            Text(
                label,
                style = MaterialTheme.typography.labelMedium,
                color = palette.subtext,
                modifier = Modifier.padding(horizontal = 4.dp),
            )
        }
        Surface(
            color = palette.surface,
            shape = RoundedCornerShape(12.dp),
            border = BorderStroke(0.5.dp, palette.hairline),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Column(Modifier.fillMaxWidth(), content = content)
        }
    }
}

@Composable
internal fun SheetActionRow(
    icon: ChatIcon? = null,
    leading: (@Composable () -> Unit)? = null,
    title: String,
    subtitle: String? = null,
    value: String? = null,
    enabled: Boolean = true,
    selected: Boolean = false,
    showChevron: Boolean = false,
    destructive: Boolean = false,
    accentColor: Color? = null,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val titleColor = when {
        !enabled && !selected -> palette.subtext.copy(alpha = 0.6f)
        destructive -> palette.danger
        selected -> accentColor ?: palette.accent
        else -> palette.text
    }
    Row(
        Modifier.fillMaxWidth()
            .heightIn(min = 50.dp)
            .clickable(enabled = enabled, role = Role.Button, onClick = onClick)
            .semantics { if (selected) stateDescription = "Selected" }
            .padding(horizontal = 14.dp, vertical = 10.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        when {
            leading != null -> leading()
            icon != null -> ChatGlyph(icon, color = if (destructive) palette.danger else if (selected) (accentColor ?: palette.accent) else if (enabled) palette.subtext else palette.subtext.copy(alpha = 0.5f))
        }
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
            Text(
                title,
                style = MaterialTheme.typography.bodyMedium,
                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Normal,
                color = titleColor,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            if (!subtitle.isNullOrBlank()) {
                Text(
                    subtitle,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        if (!value.isNullOrBlank()) {
            Text(
                value,
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.widthIn(max = 150.dp),
            )
        }
        if (selected) ChatGlyph(ChatIcon.Check, color = accentColor ?: palette.accent)
        else if (showChevron) ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
    }
}

@Composable
internal fun AddToMessageSheet(
    attachEnabled: Boolean,
    workspaceFilesEnabled: Boolean,
    commandsAvailable: Boolean,
    commandsEnabled: Boolean,
    referencesAvailable: Boolean,
    referenceEnabled: Boolean,
    clipboardHasImage: Boolean = false,
    onPasteClipboard: () -> Unit = {},
    onPhotos: () -> Unit,
    onPhoneFiles: () -> Unit,
    onRemoteFiles: () -> Unit,
    onWorkspaceFile: () -> Unit,
    onSkills: () -> Unit,
    onCommands: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexBottomSheet(title = "Add to message", onDismiss = onDismiss) {
        SheetGroupCard(label = "Attach") {
            if (clipboardHasImage) {
                SheetActionRow(
                    icon = ChatIcon.Image,
                    title = "Paste image",
                    subtitle = "From clipboard",
                    enabled = attachEnabled,
                    onClick = { onDismiss(); onPasteClipboard() },
                )
                HorizontalDivider(color = palette.hairline)
            }
            SheetActionRow(
                icon = ChatIcon.Image,
                title = "Photos & videos",
                subtitle = "Images or videos from this phone",
                enabled = attachEnabled,
                onClick = { onDismiss(); onPhotos() },
            )
            HorizontalDivider(color = palette.hairline)
            SheetActionRow(
                icon = ChatIcon.Phone,
                title = "From this phone",
                subtitle = "Documents or files",
                enabled = attachEnabled,
                onClick = { onDismiss(); onPhoneFiles() },
            )
            HorizontalDivider(color = palette.hairline)
            SheetActionRow(
                icon = ChatIcon.Computer,
                title = "From connected computer",
                subtitle = "Browse remote folders over SFTP",
                enabled = attachEnabled,
                onClick = { onDismiss(); onRemoteFiles() },
            )
        }
        if (workspaceFilesEnabled || commandsAvailable || referencesAvailable) {
            SheetGroupCard(label = "Insert") {
                var added = false
                if (workspaceFilesEnabled) {
                    SheetActionRow(
                        icon = ChatIcon.At,
                        title = "Workspace file",
                        subtitle = "Search and attach a project file with @",
                        enabled = attachEnabled,
                        showChevron = true,
                        onClick = { onDismiss(); onWorkspaceFile() },
                    )
                    added = true
                }
                if (commandsAvailable || referencesAvailable) {
                    if (added) HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = ChatIcon.Skill,
                        title = "Skills",
                        subtitle = if (commandsAvailable) "Spawns / to pick a skill" else "Insert skills & plugins",
                        enabled = if (commandsAvailable) commandsEnabled else referenceEnabled,
                        showChevron = true,
                        onClick = { onDismiss(); onSkills() },
                    )
                    added = true
                }
                if (commandsAvailable) {
                    if (added) HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = ChatIcon.Terminal,
                        title = "Commands",
                        subtitle = "Slash commands for this session",
                        enabled = commandsEnabled,
                        showChevron = true,
                        onClick = { onDismiss(); onCommands() },
                    )
                }
            }
        }
    }
}

@Composable
internal fun WorkspaceFilePicker(
    files: List<WorkspaceFile>,
    loading: Boolean,
    status: String,
    query: String,
    references: List<PromptReference> = emptyList(),
    onRefresh: () -> Unit,
    onDismiss: () -> Unit,
    onSelectFile: (WorkspaceFile) -> Unit,
    onSelectReference: ((PromptReference) -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val filteredRefs = if (onSelectReference != null) {
        references.filter { ref ->
            query.isBlank() || ref.name.contains(query, true) || ref.title.contains(query, true)
        }.take(6)
    } else emptyList()
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(14.dp),
        border = BorderStroke(1.dp, palette.hairline),
        modifier = Modifier.fillMaxWidth().padding(bottom = 8.dp).semantics { contentDescription = "Workspace file picker" },
    ) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp)) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                Text(
                    "WORKSPACE FILES",
                    Modifier.weight(1f),
                    style = MaterialTheme.typography.labelSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.subtext,
                )
                TextButton(onClick = onRefresh, enabled = !loading, contentPadding = PaddingValues(horizontal = 8.dp, vertical = 2.dp)) {
                    Text("Refresh", style = MaterialTheme.typography.labelSmall)
                }
                IconButton(onClick = onDismiss, modifier = Modifier.size(36.dp)) {
                    ChatGlyph(ChatIcon.Close, "Close workspace files", color = palette.subtext)
                }
            }
            if (loading) LinearProgressIndicator(Modifier.fillMaxWidth().padding(vertical = 4.dp), color = palette.accent, trackColor = palette.surface)
            if (status.isNotEmpty()) Text(status, Modifier.padding(vertical = 6.dp), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
            if (files.isEmpty() && filteredRefs.isEmpty() && !loading && status.isEmpty()) {
                Text(
                    if (query.isBlank()) "No workspace files found." else "No files matching “$query”.",
                    Modifier.padding(vertical = 10.dp),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
            }
            LazyColumn(Modifier.fillMaxWidth().weight(1f, fill = false).heightIn(max = 200.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                items(files, key = { it.path }) { file ->
                    Surface(
                        onClick = { onSelectFile(file) },
                        color = palette.mantle,
                        shape = RoundedCornerShape(8.dp),
                        modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Attach workspace file ${file.relative}" },
                    ) {
                        Row(
                            Modifier.padding(horizontal = 6.dp, vertical = 8.dp).heightIn(min = 44.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            ChatGlyph(ChatIcon.File, color = palette.accent)
                            Column(Modifier.weight(1f)) {
                                Text(
                                    file.relative,
                                    fontFamily = FontFamily.Monospace,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.text,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            if (file.size > 0L) {
                                Text(formatCompactFileSize(file.size), style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                            }
                        }
                    }
                }
                if (filteredRefs.isNotEmpty() && onSelectReference != null) {
                    item(key = "refs-header") {
                        Text(
                            "SKILLS & PLUGINS",
                            style = MaterialTheme.typography.labelSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.subtext,
                            modifier = Modifier.padding(top = 8.dp, bottom = 4.dp, start = 4.dp),
                        )
                    }
                    items(filteredRefs, key = { "${it.kind}:${it.path}" }) { ref ->
                        Surface(
                            onClick = { onSelectReference(ref) },
                            color = palette.mantle,
                            shape = RoundedCornerShape(8.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Row(
                                Modifier.padding(horizontal = 6.dp, vertical = 8.dp).heightIn(min = 44.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                ChatGlyph(if (ref.kind == "plugin") ChatIcon.Plugin else ChatIcon.Skill, color = palette.subtext)
                                Column(Modifier.weight(1f)) {
                                    Text(ref.marker, fontFamily = FontFamily.Monospace, style = MaterialTheme.typography.bodySmall, color = palette.accent, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    if (ref.description.isNotBlank()) Text(ref.description, style = MaterialTheme.typography.bodySmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun SessionConfigSheet(
    agentId: String,
    agentLabel: String,
    host: String,
    connected: Boolean,
    connecting: Boolean,
    selected: String,
    modelLabel: String,
    effortLabel: String,
    modelEnabled: Boolean,
    onOpenModel: () -> Unit,
    antigravity: Boolean,
    agyMode: AntigravityOption?,
    agyPendingMode: String = "",
    agyOptionsLoading: Boolean,
    agyOptionsError: String,
    agyOptionsUncertain: Boolean,
    agyModeRestoreRequired: Boolean,
    agyCanChange: Boolean,
    onSelectAgyMode: (String) -> Unit,
    onRefreshAgyOptions: () -> Unit,
    showCodexMode: Boolean,
    namedModes: Boolean = false,
    codexMode: String,
    codexModeEnabled: Boolean,
    codexModeUncertain: Boolean = false,
    onCodexMode: (String) -> Unit,
    showPermissions: Boolean,
    onOpenPermissions: () -> Unit,
    showGoal: Boolean,
    onOpenGoal: () -> Unit,
    showCheckpoints: Boolean = false,
    checkpointsCount: Int = 0,
    onOpenCheckpoints: () -> Unit = {},
    showPreview: Boolean = false,
    previewBadge: String? = null,
    onOpenPreview: () -> Unit = {},
    showSessionStatus: Boolean,
    status: SessionStatus?,
    statusLoading: Boolean,
    statusError: String,
    onRefreshStatus: () -> Unit,
    onHome: (() -> Unit)?,
    onConnection: () -> Unit,
    onDisconnect: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val context = LocalContext.current
    var crashLog by remember { mutableStateOf(CrashLog.read(context)) }
    var showCrashLog by remember { mutableStateOf(false) }
    fun number(value: Long?) = value?.let(java.text.NumberFormat.getIntegerInstance()::format) ?: "Unavailable"
    ModexBottomSheet(
        title = agentLabel,
        leading = { AgentLogo(agentId, size = 20.dp) },
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (selected.isNotBlank()) {
                SheetGroupCard {
                    SheetActionRow(
                        icon = ChatIcon.ModelChoice,
                        title = "Model",
                        value = modelLabel.ifBlank { "Default" },
                        enabled = modelEnabled,
                        showChevron = true,
                        onClick = onOpenModel,
                    )
                    if (effortLabel.isNotBlank()) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Activity,
                            title = "Effort",
                            value = effortLabel,
                            enabled = modelEnabled,
                            showChevron = true,
                            onClick = onOpenModel,
                        )
                    }
                    if (showPermissions) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Settings,
                            title = "Session settings",
                            value = status?.permissionProfile?.ifBlank { null }?.let(::permissionProfileLabel),
                            enabled = selected.isNotBlank(),
                            showChevron = true,
                            onClick = { onDismiss(); onOpenPermissions() },
                        )
                    }
                    if (showGoal) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Activity,
                            title = "Goal",
                            enabled = selected.isNotBlank(),
                            showChevron = true,
                            onClick = { onDismiss(); onOpenGoal() },
                        )
                    }
                    if (showCheckpoints) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Restore,
                            title = "Checkpoints",
                            value = if (checkpointsCount > 0) "$checkpointsCount saved" else null,
                            enabled = selected.isNotBlank(),
                            showChevron = true,
                            onClick = { onDismiss(); onOpenCheckpoints() },
                        )
                    }
                    if (showPreview) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Preview,
                            title = "Preview",
                            subtitle = "Live localhost preview & annotate",
                            value = previewBadge,
                            enabled = selected.isNotBlank(),
                            showChevron = true,
                            onClick = { onDismiss(); onOpenPreview() },
                        )
                    }
                }
            }

            if (antigravity && selected.isNotBlank() && (agyMode != null || agyOptionsError.isNotBlank() || agyModeRestoreRequired)) {
                SheetGroupCard(label = "Mode") {
                    if (agyOptionsError.isNotBlank()) {
                        Text(agyOptionsError, Modifier.padding(14.dp), style = MaterialTheme.typography.bodySmall, color = palette.danger)
                    }
                    if (agyModeRestoreRequired) {
                        Text(
                            "Choose an execution mode to resume sending.",
                            Modifier.padding(horizontal = 14.dp, vertical = 8.dp),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                    agyMode?.values?.entries?.forEachIndexed { idx, (value, label) ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        val isSelected = if (agyPendingMode.isNotBlank() && agyOptionsLoading && agyOptionsError.isBlank()) {
                            value == agyPendingMode
                        } else {
                            value == agyMode.current
                        }
                        val canTap = agyCanChange && !agyOptionsLoading && !agyOptionsUncertain && (value != agyMode.current || agyModeRestoreRequired)
                        SheetActionRow(
                            title = label,
                            subtitle = agyMode.descriptions[value],
                            enabled = if (agyOptionsLoading && agyOptionsError.isBlank()) true else (canTap || isSelected),
                            selected = isSelected,
                            accentColor = if (value == "plan") palette.planAccent else palette.accent,
                            onClick = { if (canTap) onSelectAgyMode(value) },
                        )
                    }
                    if (agyOptionsError.isNotBlank() || (!agyOptionsLoading && (agyMode == null || agyOptionsUncertain))) {
                        HorizontalDivider(color = palette.hairline)
                        SheetActionRow(
                            icon = ChatIcon.Refresh,
                            title = "Refresh modes",
                            enabled = connected && !agyOptionsLoading,
                            onClick = onRefreshAgyOptions,
                        )
                    }
                }
            } else if (showCodexMode && selected.isNotBlank()) {
                val effectiveModeEnabled = codexModeEnabled && !codexModeUncertain
                val modes = status?.availableModes.orEmpty()
                if (namedModes || modes.isNotEmpty() || agentId == OPENCODE_AGENT) {
                    SheetGroupCard(label = "Primary agent") {
                        if (modes.isEmpty()) {
                            Text(
                                "No primary agents reported yet. Refresh status below.",
                                Modifier.padding(14.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        } else {
                            modes.forEachIndexed { idx, option ->
                                if (idx > 0) HorizontalDivider(color = palette.hairline)
                                val isSelected = codexMode == option.id
                                SheetActionRow(
                                    title = option.label,
                                    subtitle = option.subtitleText(),
                                    enabled = effectiveModeEnabled && !isSelected,
                                    selected = isSelected,
                                    accentColor = if (option.id == "plan") palette.planAccent else palette.accent,
                                    onClick = { onCodexMode(option.id) },
                                )
                            }
                        }
                        if (codexModeUncertain) {
                            HorizontalDivider(color = palette.hairline)
                            SheetActionRow(
                                icon = ChatIcon.Refresh,
                                title = "Refresh primary agent",
                                enabled = connected && !statusLoading,
                                onClick = onRefreshStatus,
                            )
                        }
                    }
                } else {
                    SheetGroupCard(label = "Mode") {
                        listOf("default" to "Default", "plan" to "Plan").forEachIndexed { idx, (modeId, label) ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            val isSelected = codexMode == modeId
                            SheetActionRow(
                                title = label,
                                enabled = effectiveModeEnabled && !isSelected,
                                selected = isSelected,
                                accentColor = if (modeId == "plan") palette.planAccent else palette.accent,
                                onClick = { onCodexMode(modeId) },
                            )
                        }
                        if (codexModeUncertain) {
                            HorizontalDivider(color = palette.hairline)
                            SheetActionRow(
                                icon = ChatIcon.Refresh,
                                title = "Refresh mode",
                                enabled = connected && !statusLoading,
                                onClick = onRefreshStatus,
                            )
                        }
                    }
                }
            }

            if (showSessionStatus && selected.isNotBlank()) {
                SheetGroupCard(label = "Context & Quota") {
                    Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                        if (statusError.isNotBlank()) {
                            Text(statusError, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                        }
                        if (statusLoading) {
                            LinearProgressIndicator(Modifier.fillMaxWidth(), color = palette.accent, trackColor = palette.base)
                        }
                        val used = status?.contextTokens
                        val window = status?.contextWindow
                        val remainingPct = status?.let(::contextRemaining)
                        val usedPct = if (used != null && window != null && window > 0) ((used * 100L) / window).toInt().coerceIn(0, 100) else null
                        Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                Text("Context window", style = MaterialTheme.typography.labelLarge)
                                Text(
                                    remainingPct?.let { "$it% left" } ?: "Unavailable",
                                    style = MaterialTheme.typography.labelLarge,
                                    color = if (remainingPct != null) palette.accent else palette.subtext,
                                )
                            }
                            if (usedPct != null) {
                                LinearProgressIndicator(
                                    progress = { usedPct / 100f },
                                    modifier = Modifier.fillMaxWidth(),
                                    color = palette.accent,
                                    trackColor = palette.base,
                                    gapSize = 0.dp,
                                    drawStopIndicator = {},
                                )
                                Text(
                                    "${number(used)} used / ${number(window)} tokens",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.subtext,
                                )
                            }
                        }
                        if (status != null) {
                            if (status.quotaGroups.isNotEmpty()) {
                                status.quotaGroups.forEach { group ->
                                    HorizontalDivider(color = palette.hairline)
                                    Text(group.name, style = MaterialTheme.typography.labelMedium, color = palette.subtext)
                                    SheetQuotaBar("5h limit", group.primary)
                                    SheetQuotaBar("Weekly limit", group.secondary)
                                }
                            } else if (!antigravity || status.primaryLimit != null || status.secondaryLimit != null) {
                                val fiveHour = status.usageWindow(5 * 60L)
                                val weekly = status.usageWindow(7 * 24 * 60L)
                                if (fiveHour != null || weekly != null) {
                                    HorizontalDivider(color = palette.hairline)
                                    SheetQuotaBar("5h limit", fiveHour)
                                    SheetQuotaBar("Weekly limit", weekly)
                                }
                            }
                            if (status.planType.isNotBlank()) {
                                HorizontalDivider(color = palette.hairline)
                                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                    Text("Plan", style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                    Text(status.planType, style = MaterialTheme.typography.bodySmall, color = palette.text)
                                }
                            }
                            status.creditsRemaining?.let { credits ->
                                HorizontalDivider(color = palette.hairline)
                                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
                                    Text("AI credits", style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                                    Text("${number(credits.toLong())} left", style = MaterialTheme.typography.bodySmall, color = palette.text)
                                }
                            }
                            if (status.workspace.isNotBlank()) {
                                HorizontalDivider(color = palette.hairline)
                                Text("Workspace: ${status.workspace}", style = MaterialTheme.typography.labelSmall, color = palette.subtext, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                    }
                    HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = ChatIcon.Refresh,
                        title = "Refresh status",
                        enabled = connected && !statusLoading,
                        onClick = onRefreshStatus,
                    )
                }
            }

            SheetGroupCard(label = host.ifBlank { "Host" }) {
                if (onHome != null) {
                    SheetActionRow(
                        icon = ChatIcon.Computer,
                        title = "All hosts",
                        showChevron = true,
                        onClick = { onDismiss(); onHome() },
                    )
                    HorizontalDivider(color = palette.hairline)
                }
                SheetActionRow(
                    icon = ChatIcon.Settings,
                    title = "Connection settings",
                    showChevron = true,
                    onClick = { onDismiss(); onConnection() },
                )
                if (crashLog != null) {
                    HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = ChatIcon.Error,
                        title = "Last crash log",
                        showChevron = true,
                        onClick = { showCrashLog = true },
                    )
                }
                if (connected || connecting) {
                    HorizontalDivider(color = palette.hairline)
                    SheetActionRow(
                        icon = ChatIcon.Disconnect,
                        title = "Disconnect",
                        destructive = true,
                        onClick = { onDismiss(); onDisconnect() },
                    )
                }
            }
        }
    }
    val savedCrashLog = crashLog
    if (showCrashLog && savedCrashLog != null) {
        CrashLogDialog(
            log = savedCrashLog,
            onCopy = { copyCrashLog(context, savedCrashLog) },
            onClear = {
                CrashLog.clear(context)
                crashLog = null
                showCrashLog = false
            },
            onDismiss = { showCrashLog = false },
        )
    }
}

@Composable
private fun SheetQuotaBar(label: String, window: RateLimitWindow?) {
    val palette = LocalModexPalette.current
    val remaining = window?.remainingPercent()
    val reset = window?.resetsAt?.takeIf { it in 1..Long.MAX_VALUE / 1000 }?.let {
        java.text.DateFormat.getDateTimeInstance(java.text.DateFormat.SHORT, java.text.DateFormat.SHORT)
            .format(java.util.Date(it * 1000))
    }
    Column(verticalArrangement = Arrangement.spacedBy(3.dp)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
            Text(label, style = MaterialTheme.typography.bodySmall, color = palette.text)
            Text(
                remaining?.let { "$it% left" } ?: "Unavailable",
                style = MaterialTheme.typography.bodySmall,
                color = if (remaining != null) palette.accent else palette.subtext,
            )
        }
        if (remaining != null) {
            LinearProgressIndicator(
                progress = { remaining / 100f },
                modifier = Modifier.fillMaxWidth(),
                color = if (remaining <= 15) palette.danger else palette.accent,
                trackColor = palette.base,
                gapSize = 0.dp,
                drawStopIndicator = {},
            )
        }
        if (reset != null) {
            Text("Resets $reset", style = MaterialTheme.typography.labelSmall, color = palette.subtext)
        }
    }
}
