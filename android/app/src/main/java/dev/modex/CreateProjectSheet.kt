package dev.modex

import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import java.text.Normalizer
import java.util.Locale
import java.util.UUID
import org.json.JSONObject

internal fun slugifyFolderName(name: String): String {
    val replaced = name.trim().replace('đ', 'd').replace('Đ', 'D')
    val normalized = Normalizer.normalize(replaced, Normalizer.Form.NFD)
        .replace(Regex("\\p{InCombiningDiacriticalMarks}+"), "")
        .lowercase(Locale.ROOT)
    val collapsed = normalized.replace(Regex("[^a-z0-9]+"), "-")
    val trimmed = collapsed.trim('-', '.')
    return trimmed.take(100).trimEnd('-', '.')
}

internal fun joinRemotePath(parent: String, folder: String): String {
    val cleanParent = parent.trim()
    val cleanFolder = folder.trim().trim('/')
    if (cleanParent.isEmpty()) return cleanFolder
    if (cleanFolder.isEmpty()) return cleanParent
    if (cleanParent == "/") return "/$cleanFolder"
    return "${cleanParent.trimEnd('/')}/$cleanFolder"
}

internal fun validRemoteFolderSegment(folder: String): Boolean {
    val trimmed = folder.trim()
    if (trimmed.isEmpty() || trimmed == "." || trimmed == "..") return false
    if (trimmed.length > 128) return false
    return !trimmed.any { it == '/' || it == '\\' || it.isISOControl() }
}

internal fun validRemoteProjectPath(path: String): Boolean {
    val trimmed = path.trim()
    if (trimmed.isEmpty() || trimmed.length > 32768 || trimmed.any { it.isISOControl() }) return false
    val validPrefix = when {
        trimmed == "/" || trimmed == "~" || trimmed == "~/" -> false
        trimmed.startsWith("/") -> true
        trimmed.startsWith("~/") -> trimmed.length > 2
        else -> false
    }
    if (!validPrefix) return false
    val segments = trimmed.split('/', '\\')
    if (segments.any { it == ".." }) return false
    return trimmed.trimEnd('/').let { it.isNotEmpty() && it != "~" }
}

internal fun validRemoteParentPath(path: String): Boolean {
    val trimmed = path.trim()
    if (trimmed.isEmpty() || trimmed.length > 32768 || trimmed.any { it.isISOControl() }) return false
    val validPrefix = trimmed == "/" || trimmed == "~" || trimmed.startsWith("/") || trimmed.startsWith("~/")
    if (!validPrefix) return false
    return trimmed.split('/', '\\').none { it == ".." }
}

internal fun validProjectDisplayName(name: String): Boolean {
    val trimmed = name.trim()
    return trimmed.isNotEmpty() && trimmed.toByteArray(Charsets.UTF_8).size <= 256 && trimmed.none { it.isISOControl() }
}

internal fun shouldKeepCreateProjectSheetOpen(
    sheetOpen: Boolean,
    connected: Boolean,
    connecting: Boolean,
    reconnecting: Boolean,
    projectInit: Boolean,
): Boolean = sheetOpen && (projectInit || !connected || connecting || reconnecting)

internal fun createProjectParams(
    name: String,
    workspace: String,
    idempotencyKey: String,
    createDir: Boolean,
    initGit: Boolean,
    supportsProjectInit: Boolean,
): JSONObject = JSONObject()
    .put("name", name.trim())
    .put("workspace", workspace.trim())
    .put("idempotency_key", idempotencyKey)
    .apply {
        if (supportsProjectInit) {
            put("create_dir", createDir)
            put("init_git", initGit)
        }
    }

@Composable
internal fun CreateProjectSheet(
    connected: Boolean,
    creating: Boolean,
    error: String,
    defaultParentDir: String,
    lastParentDir: String,
    pickedFolder: String,
    pickedFolderToken: Long,
    onClearError: () -> Unit,
    onRefreshDefaults: () -> Unit,
    onBrowseFolder: (initialPath: String) -> Unit,
    onCreate: (
        name: String,
        workspace: String,
        createDir: Boolean,
        initGit: Boolean,
        openNewChat: Boolean,
        idempotencyKey: String,
        rememberParent: String,
    ) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var createNewMode by rememberSaveable { mutableStateOf(true) }
    var projectName by rememberSaveable { mutableStateOf("") }
    var parentDir by rememberSaveable { mutableStateOf(lastParentDir.ifBlank { defaultParentDir }.ifBlank { "~" }) }
    var parentManuallyEdited by rememberSaveable { mutableStateOf(false) }
    var folderName by rememberSaveable { mutableStateOf("") }
    var folderManuallyEdited by rememberSaveable { mutableStateOf(false) }
    var existingFolder by rememberSaveable { mutableStateOf("") }
    var existingAutoName by rememberSaveable { mutableStateOf("") }
    var initGitNew by rememberSaveable { mutableStateOf(true) }
    var initGitExisting by rememberSaveable { mutableStateOf(false) }
    var openNewChat by rememberSaveable { mutableStateOf(true) }
    var idempotencyKey by rememberSaveable { mutableStateOf(UUID.randomUUID().toString()) }
    var hasSubmitted by rememberSaveable { mutableStateOf(false) }
    var lastConsumedPickToken by rememberSaveable { mutableStateOf(pickedFolderToken) }

    fun rotateSubmissionKey() {
        idempotencyKey = UUID.randomUUID().toString()
        hasSubmitted = false
        if (error.isNotBlank()) onClearError()
    }

    LaunchedEffect(Unit) {
        if (lastParentDir.isBlank() && defaultParentDir.isBlank() && connected) {
            onRefreshDefaults()
        }
    }
    LaunchedEffect(defaultParentDir, lastParentDir) {
        val suggested = lastParentDir.ifBlank { defaultParentDir }
        if (!parentManuallyEdited && !hasSubmitted && suggested.isNotBlank() && (parentDir.isBlank() || parentDir == "~")) {
            parentDir = suggested
            rotateSubmissionKey()
        }
    }
    LaunchedEffect(pickedFolderToken) {
        if (pickedFolderToken != lastConsumedPickToken && pickedFolder.isNotBlank()) {
            lastConsumedPickToken = pickedFolderToken
            if (createNewMode) {
                parentDir = pickedFolder
                parentManuallyEdited = true
            } else {
                existingFolder = pickedFolder
                val inferred = projectName(pickedFolder)
                if (projectName.isBlank() || projectName == existingAutoName) {
                    projectName = inferred
                    existingAutoName = inferred
                }
            }
            rotateSubmissionKey()
        }
    }

    val targetWorkspace = if (createNewMode) {
        joinRemotePath(parentDir, folderName)
    } else {
        existingFolder.trim()
    }
    val activeInitGit = if (createNewMode) initGitNew else initGitExisting
    val canSubmit = connected && !creating && validProjectDisplayName(projectName) &&
        if (createNewMode) {
            validRemoteParentPath(parentDir) && validRemoteFolderSegment(folderName) && validRemoteProjectPath(targetWorkspace)
        } else {
            validRemoteProjectPath(targetWorkspace)
        }

    ModexBottomSheet(
        title = "New project",
        leading = { ChatGlyph(ChatIcon.Folder, color = palette.accent) },
        trailing = {
            TextButton(onClick = { if (!creating) onDismiss() }, enabled = !creating) {
                Text("Cancel", color = palette.subtext)
            }
        },
        onDismiss = { if (!creating) onDismiss() },
    ) {
        Column(
            Modifier.fillMaxWidth()
                .imePadding()
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            // Mode selector: Create new (default) | Existing folder
            Row(
                Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                val modes = listOf(true to "Create new", false to "Existing folder")
                modes.forEach { (isNew, label) ->
                    val selected = createNewMode == isNew
                    Surface(
                        onClick = {
                            if (!creating && createNewMode != isNew) {
                                createNewMode = isNew
                                rotateSubmissionKey()
                            }
                        },
                        color = if (selected) palette.accent.copy(alpha = 0.16f) else palette.mantle,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(1.dp, if (selected) palette.accent else palette.hairline),
                        modifier = Modifier.weight(1f).heightIn(min = 40.dp),
                    ) {
                        Box(contentAlignment = Alignment.Center, modifier = Modifier.padding(horizontal = 10.dp, vertical = 8.dp)) {
                            Text(
                                label,
                                style = MaterialTheme.typography.labelLarge,
                                fontWeight = if (selected) FontWeight.SemiBold else FontWeight.Medium,
                                color = if (selected) palette.accent else palette.subtext,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }

            if (createNewMode) {
                OutlinedTextField(
                    value = projectName,
                    onValueChange = { raw ->
                        val clean = raw.replace('\n', ' ').replace('\r', ' ')
                        projectName = clean
                        if (!folderManuallyEdited) {
                            folderName = slugifyFolderName(clean)
                        }
                        rotateSubmissionKey()
                    },
                    label = { Text("Project name") },
                    placeholder = { Text("e.g. checkpoint-demo") },
                    singleLine = true,
                    enabled = !creating,
                    modifier = Modifier.fillMaxWidth(),
                )

                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedTextField(
                        value = parentDir,
                        onValueChange = { raw ->
                            parentDir = raw.replace('\n', ' ').replace('\r', ' ')
                            parentManuallyEdited = true
                            rotateSubmissionKey()
                        },
                        label = { Text("Parent folder") },
                        placeholder = { Text("~/Workspace") },
                        singleLine = true,
                        enabled = !creating,
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedButton(
                        onClick = {
                            val start = parentDir.trim().takeIf { it.startsWith("/") || it.startsWith("~") }.orEmpty().ifBlank { "~" }
                            onBrowseFolder(start)
                        },
                        enabled = connected && !creating,
                        shape = RoundedCornerShape(10.dp),
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 14.dp),
                    ) {
                        Text("Browse…")
                    }
                }

                OutlinedTextField(
                    value = folderName,
                    onValueChange = { raw ->
                        val clean = raw.replace('\n', ' ').replace('\r', ' ')
                        folderName = clean
                        folderManuallyEdited = clean.isNotBlank()
                        rotateSubmissionKey()
                    },
                    label = { Text("Folder name") },
                    placeholder = { Text("checkpoint-demo") },
                    singleLine = true,
                    enabled = !creating,
                    modifier = Modifier.fillMaxWidth(),
                )

                if (targetWorkspace.isNotBlank()) {
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(0.5.dp, palette.hairline),
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Column(
                            Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Text(
                                "Path preview",
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                            )
                            Text(
                                targetWorkspace,
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.text,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            } else {
                Surface(
                    color = palette.mantle,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.hairline),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 10.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Text("Folder", style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                            Text(
                                existingFolder.ifBlank { "Choose an existing folder on host…" },
                                style = MaterialTheme.typography.bodySmall.copy(
                                    fontFamily = if (existingFolder.isNotBlank()) FontFamily.Monospace else FontFamily.Default,
                                ),
                                color = if (existingFolder.isNotBlank()) palette.text else palette.subtext,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                        TextButton(
                            onClick = { onBrowseFolder(existingFolder.ifBlank { defaultParentDir.ifBlank { "~" } }) },
                            enabled = connected && !creating,
                        ) {
                            Text("Browse…", color = palette.accent)
                        }
                    }
                }

                OutlinedTextField(
                    value = projectName,
                    onValueChange = { raw ->
                        projectName = raw.replace('\n', ' ').replace('\r', ' ')
                        rotateSubmissionKey()
                    },
                    label = { Text("Project name") },
                    placeholder = { Text("Project display name") },
                    singleLine = true,
                    enabled = !creating,
                    modifier = Modifier.fillMaxWidth(),
                )
            }

            SheetGroupCard {
                Column(Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 4.dp)) {
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f).padding(end = 8.dp)) {
                            Text("Initialize Git", style = MaterialTheme.typography.bodyMedium, color = palette.text)
                            Text(
                                if (createNewMode) "Run git init in the new folder" else "Run git init if not already a Git repo",
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                            )
                        }
                        Switch(
                            checked = activeInitGit,
                            onCheckedChange = { checked ->
                                if (createNewMode) initGitNew = checked else initGitExisting = checked
                                rotateSubmissionKey()
                            },
                            enabled = !creating,
                            modifier = Modifier.semantics { contentDescription = "Initialize Git" },
                        )
                    }
                    HorizontalDivider(color = palette.hairline)
                    Row(
                        Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        Column(Modifier.weight(1f).padding(end = 8.dp)) {
                            Text("Open new chat", style = MaterialTheme.typography.bodyMedium, color = palette.text)
                            Text(
                                "Start a conversation in this project right away",
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                            )
                        }
                        Switch(
                            checked = openNewChat,
                            onCheckedChange = { openNewChat = it },
                            enabled = !creating,
                            modifier = Modifier.semantics { contentDescription = "Open new chat" },
                        )
                    }
                }
            }

            if (!connected) {
                Text(
                    "Host disconnected. Reconnect to create this project.",
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                )
            }

            if (error.isNotBlank()) {
                Surface(
                    color = palette.mantle,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.6f)),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        error,
                        Modifier.padding(12.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
            }

            Button(
                onClick = {
                    hasSubmitted = true
                    parentManuallyEdited = true
                    val rememberParent = if (createNewMode) parentDir.trim() else ""
                    onCreate(
                        projectName.trim(),
                        targetWorkspace,
                        createNewMode,
                        activeInitGit,
                        openNewChat,
                        idempotencyKey,
                        rememberParent,
                    )
                },
                enabled = canSubmit,
                shape = RoundedCornerShape(10.dp),
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                if (creating) {
                    CircularProgressIndicator(
                        Modifier.size(16.dp),
                        strokeWidth = 2.dp,
                        color = palette.base,
                    )
                    Spacer(Modifier.width(8.dp))
                    Text("Creating…")
                } else {
                    Text("Create project")
                }
            }
        }
    }
}
