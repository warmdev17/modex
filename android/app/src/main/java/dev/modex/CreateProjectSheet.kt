package dev.modex

import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.Role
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
    val cleanFolder = folder.trim().trim('/', '\\')
    if (cleanParent.isEmpty()) return cleanFolder
    if (cleanFolder.isEmpty()) return cleanParent
    if (cleanParent == "/") return "/$cleanFolder"
    if (isWindowsDrivePath(cleanParent)) {
        val sep = if (cleanParent.contains('\\') && !cleanParent.contains('/')) '\\' else '/'
        return "${cleanParent.trimEnd('\\', '/')}$sep$cleanFolder"
    }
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
    if (trimmed.isEmpty() || trimmed.length > 32768 || trimmed.any { it.isISOControl() } || trimmed.startsWith("\\\\")) return false
    val validPrefix = when {
        trimmed == "/" || trimmed == "~" || trimmed == "~/" -> false
        trimmed.startsWith("/") -> true
        trimmed.startsWith("~/") -> trimmed.length > 2
        isWindowsDrivePath(trimmed) -> trimmed.substring(3).trim('/', '\\').isNotEmpty()
        else -> false
    }
    if (!validPrefix) return false
    val segments = trimmed.split('/', '\\')
    if (segments.any { it == ".." }) return false
    return trimmed.trimEnd('/', '\\').let { it.isNotEmpty() && it != "~" }
}

internal fun validRemoteParentPath(path: String): Boolean {
    val trimmed = path.trim()
    if (trimmed.isEmpty() || trimmed.length > 32768 || trimmed.any { it.isISOControl() } || trimmed.startsWith("\\\\")) return false
    val validPrefix = trimmed == "/" || trimmed == "~" || trimmed.startsWith("/") || trimmed.startsWith("~/") || isWindowsDrivePath(trimmed)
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
    var lastConsumedPickToken by rememberSaveable { mutableLongStateOf(pickedFolderToken) }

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
        title = tr("New project", "Dự án mới"),
        leading = { ChatGlyph(ChatIcon.FolderPlus, color = palette.accent) },
        trailing = {
            TextButton(onClick = { if (!creating) onDismiss() }, enabled = !creating) {
                Text(tr("Cancel", "Hủy"), color = palette.subtext)
            }
        },
        onDismiss = { if (!creating) onDismiss() },
    ) {
        Column(
            Modifier.fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            ModexSegmentedControl(
                options = listOf(
                    true to tr("Create new", "Tạo mới"),
                    false to tr("Existing folder", "Thư mục có sẵn"),
                ),
                selected = createNewMode,
                enabled = !creating,
                onSelect = { isNew ->
                    createNewMode = isNew
                    if (isNew && !folderManuallyEdited) {
                        folderName = slugifyFolderName(projectName)
                    }
                    rotateSubmissionKey()
                },
            )

            if (createNewMode) {
                ModexTextField(
                    label = tr("Project name", "Tên dự án"),
                    value = projectName,
                    onValueChange = { raw ->
                        val clean = raw.replace('\n', ' ').replace('\r', ' ')
                        projectName = clean
                        if (!folderManuallyEdited) {
                            folderName = slugifyFolderName(clean)
                        }
                        rotateSubmissionKey()
                    },
                    placeholder = tr("e.g. checkpoint-demo", "VD: checkpoint-demo"),
                    enabled = !creating,
                )

                ModexTextField(
                    label = tr("Parent folder", "Thư mục cha"),
                    value = parentDir,
                    onValueChange = { raw ->
                        parentDir = raw.replace('\n', ' ').replace('\r', ' ')
                        parentManuallyEdited = true
                        rotateSubmissionKey()
                    },
                    placeholder = "~/Workspace",
                    enabled = !creating,
                    monospace = true,
                    labelAction = {
                        val browseEnabled = connected && !creating
                        val browseInteraction = remember { MutableInteractionSource() }
                        val browsePressed by browseInteraction.collectModexPressedAsState(browseEnabled)
                        Box(
                            Modifier
                                .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .clickable(
                                    interactionSource = browseInteraction,
                                    indication = null,
                                    enabled = browseEnabled,
                                    role = Role.Button,
                                ) {
                                    val start = parentDir.trim().takeIf { it.startsWith("/") || it.startsWith("~") || isWindowsDrivePath(it) }.orEmpty().ifBlank { "~" }
                                    onBrowseFolder(start)
                                }
                                .padding(horizontal = 8.dp, vertical = 4.dp),
                            contentAlignment = Alignment.BottomEnd,
                        ) {
                            Text(
                                tr("Browse…", "Duyệt…"),
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.SemiBold,
                                color = if (browseEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                modifier = Modifier.alpha(if (browsePressed && browseEnabled) 0.52f else 1f),
                            )
                        }
                    },
                )

                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    ModexTextField(
                        label = tr("Folder name", "Tên thư mục"),
                        value = folderName,
                        onValueChange = { raw ->
                            val clean = raw.replace('\n', ' ').replace('\r', ' ')
                            folderName = clean
                            folderManuallyEdited = clean.isNotBlank()
                            rotateSubmissionKey()
                        },
                        placeholder = "checkpoint-demo",
                        enabled = !creating,
                        monospace = true,
                    )
                    if (folderName.isNotBlank() && targetWorkspace.isNotBlank()) {
                        Row(
                            Modifier.fillMaxWidth().padding(horizontal = 2.dp),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalAlignment = Alignment.Top,
                        ) {
                            Text(
                                tr("Path", "Đường dẫn"),
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.subtext,
                            )
                            Text(
                                targetWorkspace,
                                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.text,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }
            } else {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Row(
                        Modifier.fillMaxWidth().padding(horizontal = 2.dp),
                        verticalAlignment = Alignment.Bottom,
                        horizontalArrangement = Arrangement.SpaceBetween,
                    ) {
                        Text(
                            tr("Folder", "Thư mục"),
                            style = MaterialTheme.typography.labelMedium,
                            color = palette.subtext,
                            modifier = Modifier.padding(bottom = 4.dp),
                        )
                        val browseEnabled = connected && !creating
                        val browseInteraction = remember { MutableInteractionSource() }
                        val browsePressed by browseInteraction.collectModexPressedAsState(browseEnabled)
                        Box(
                            Modifier
                                .defaultMinSize(minWidth = 48.dp, minHeight = 48.dp)
                                .clip(RoundedCornerShape(8.dp))
                                .clickable(
                                    interactionSource = browseInteraction,
                                    indication = null,
                                    enabled = browseEnabled,
                                    role = Role.Button,
                                ) {
                                    onBrowseFolder(existingFolder.ifBlank { defaultParentDir.ifBlank { "~" } })
                                }
                                .padding(horizontal = 8.dp, vertical = 4.dp),
                            contentAlignment = Alignment.BottomEnd,
                        ) {
                            Text(
                                tr("Browse…", "Duyệt…"),
                                style = MaterialTheme.typography.labelMedium,
                                fontWeight = FontWeight.SemiBold,
                                color = if (browseEnabled) palette.accent else palette.subtext.copy(alpha = 0.5f),
                                modifier = Modifier.alpha(if (browsePressed && browseEnabled) 0.52f else 1f),
                            )
                        }
                    }
                    Surface(
                        onClick = { onBrowseFolder(existingFolder.ifBlank { defaultParentDir.ifBlank { "~" } }) },
                        enabled = connected && !creating,
                        color = modexGlassSurfaceColor(palette.mantle, palette),
                        shape = CircleShape,
                        border = modexGlassBorder(palette),
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Row(
                            Modifier
                                .fillMaxWidth()
                                .modexGlassSheen(CircleShape, palette)
                                .padding(horizontal = 16.dp, vertical = 12.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            ChatGlyph(
                                ChatIcon.Folder,
                                color = if (existingFolder.isNotBlank()) palette.accent else palette.subtext,
                            )
                            val chooseExistingPlaceholder = tr("Choose an existing folder on host…", "Chọn thư mục có sẵn trên máy chủ…")
                            Text(
                                existingFolder.ifBlank { chooseExistingPlaceholder },
                                style = MaterialTheme.typography.bodyMedium.copy(
                                    fontFamily = if (existingFolder.isNotBlank()) FontFamily.Monospace else FontFamily.Default,
                                ),
                                color = if (existingFolder.isNotBlank()) palette.text else palette.subtext,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                        }
                    }
                }

                ModexTextField(
                    label = tr("Project name", "Tên dự án"),
                    value = projectName,
                    onValueChange = { raw ->
                        projectName = raw.replace('\n', ' ').replace('\r', ' ')
                        rotateSubmissionKey()
                    },
                    placeholder = tr("Project display name", "Tên hiển thị của dự án"),
                    enabled = !creating,
                )
            }

            SheetGroupCard(label = tr("Options", "Tùy chọn")) {
                SheetSwitchRow(
                    title = tr("Initialize Git", "Khởi tạo Git"),
                    subtitle = if (createNewMode) tr("Run git init in the new folder", "Chạy git init trong thư mục mới")
                    else tr("Run git init if not already a Git repo", "Chạy git init nếu chưa phải kho Git"),
                    checked = activeInitGit,
                    enabled = !creating,
                    onCheckedChange = { checked ->
                        if (createNewMode) initGitNew = checked else initGitExisting = checked
                        rotateSubmissionKey()
                    },
                )
                HorizontalDivider(color = palette.hairline)
                SheetSwitchRow(
                    title = tr("Open new chat", "Mở đoạn chat mới"),
                    subtitle = tr("Start a conversation in this project right away", "Bắt đầu cuộc trò chuyện ngay trong dự án này"),
                    checked = openNewChat,
                    enabled = !creating,
                    onCheckedChange = { openNewChat = it },
                )
            }

            if (!connected) {
                Text(
                    tr("Host disconnected. Reconnect to create this project.", "Máy chủ đã ngắt kết nối. Kết nối lại để tạo dự án này."),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                )
            }

            if (error.isNotBlank()) {
                SheetErrorBox(error)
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
            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
        ) {
            if (creating) {
                CircularProgressIndicator(
                    Modifier.size(16.dp),
                    strokeWidth = 2.dp,
                    color = palette.onAccent,
                )
                Spacer(Modifier.width(8.dp))
                Text(tr("Creating…", "Đang tạo…"))
            } else {
                Text(tr("Create project", "Tạo dự án"))
            }
        }
    }
}
