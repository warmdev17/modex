package dev.modex

import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties

@Composable
internal fun RemoteFilePicker(
    initialPath: String,
    directory: RemoteDirectory?,
    working: Boolean,
    error: String,
    connected: Boolean,
    remaining: Int,
    onBrowse: (String) -> Unit,
    onAttach: (List<RemoteFile>) -> Unit,
    onDismiss: () -> Unit,
    onChooseDirectory: ((String) -> Unit)? = null,
    onCreateDirectory: ((String) -> Unit)? = null,
    retryPath: String = initialPath,
    onPreview: ((RemoteFile) -> Unit)? = null,
) {
    val folderMode = onChooseDirectory != null
    var newFolder by rememberSaveable { mutableStateOf(false) }
    var folderName by rememberSaveable { mutableStateOf("") }
    var editingPath by rememberSaveable(initialPath) { mutableStateOf(false) }
    var path by rememberSaveable(initialPath) { mutableStateOf(initialPath) }
    var search by rememberSaveable(initialPath) { mutableStateOf("") }
    var sortName by rememberSaveable { mutableStateOf(RemoteFileSort.NAME_ASC.name) }
    val sort = RemoteFileSort.entries.firstOrNull { it.name == sortName } ?: RemoteFileSort.NAME_ASC
    var sortMenu by remember { mutableStateOf(false) }
    var chosen by remember(initialPath) { mutableStateOf(emptyList<RemoteFile>()) }
    val listState = rememberLazyListState()
    val files = remember(directory?.files, folderMode, search, sort) {
        visibleRemoteFiles(directory?.files.orEmpty(), folderMode, search, sort)
    }
    val palette = LocalModexPalette.current
    LaunchedEffect(directory?.path) {
        directory?.let {
            path = it.path
            search = ""
        }
    }
    LaunchedEffect(directory?.path, sort, search) {
        listState.scrollToItem(0)
    }
    Dialog(onDismissRequest = onDismiss, properties = DialogProperties(usePlatformDefaultWidth = false, decorFitsSystemWindows = false)) {
        SyncDialogSystemBars(palette, clearDimBehind = true)
        val glassy = LocalModexUiStyle.current == ModexUiStyle.GLASSY
        Box(Modifier.fillMaxSize().modexAmbientGlassBackdrop()) {
        Surface(
            Modifier.fillMaxSize(),
            color = if (glassy) Color.Transparent else palette.base,
            contentColor = palette.text,
        ) {
            Column(Modifier.fillMaxSize().safeDrawingPadding().padding(horizontal = 20.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Row(Modifier.fillMaxWidth().height(56.dp), verticalAlignment = Alignment.CenterVertically) {
                    IconButton(onClick = onDismiss) { ChatGlyph(ChatIcon.Close, tr("Close file browser", "Đóng trình duyệt tệp")) }
                    Text(
                        if (folderMode) tr("Project folder", "Thư mục dự án") else tr("Connected computer", "Máy tính đang kết nối"),
                        Modifier.weight(1f),
                        style = MaterialTheme.typography.titleMedium,
                    )
                }
                val crumbShape = RoundedCornerShape(10.dp)
                Surface(
                    color = modexGlassSurfaceColor(palette.mantle, palette),
                    shape = crumbShape,
                    border = modexGlassBorder(palette),
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    val currentPath = directory?.path ?: initialPath
                    val crumbs = currentPath.trim('/').split('/').filter(String::isNotEmpty)
                    val breadcrumbScroll = rememberScrollState()
                    LaunchedEffect(currentPath) { breadcrumbScroll.scrollTo(breadcrumbScroll.maxValue) }
                    Row(Modifier.modexGlassSheen(crumbShape, palette).padding(start = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                        Row(Modifier.weight(1f).horizontalScroll(breadcrumbScroll), verticalAlignment = Alignment.CenterVertically) {
                            if (directory != null && isWindowsDrivePath(currentPath)) {
                                val normalized = currentPath.replace('\\', '/')
                                val driveRoot = normalized.substring(0, 3)
                                val winCrumbs = normalized.substring(3).trim('/').split('/').filter(String::isNotEmpty)
                                TextButton(onClick = { onBrowse(driveRoot) }, enabled = connected && !working && winCrumbs.isNotEmpty()) { Text(driveRoot) }
                                var parentPath = driveRoot.trimEnd('/')
                                winCrumbs.forEachIndexed { index, name ->
                                    parentPath += "/$name"
                                    val destination = parentPath
                                    ChatGlyph(ChatIcon.ChevronRight)
                                    TextButton(onClick = { onBrowse(destination) }, enabled = connected && !working && index < winCrumbs.lastIndex,
                                        modifier = Modifier.widthIn(max = 160.dp)) {
                                        Text(name, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            } else if (directory != null && currentPath.startsWith('/')) {
                                TextButton(onClick = { onBrowse("/") }, enabled = connected && !working && crumbs.isNotEmpty()) { Text("/") }
                                var parentPath = ""
                                crumbs.forEachIndexed { index, name ->
                                    parentPath += "/$name"
                                    val destination = parentPath
                                    if (index > 0) ChatGlyph(ChatIcon.ChevronRight)
                                    TextButton(onClick = { onBrowse(destination) }, enabled = connected && !working && index < crumbs.lastIndex,
                                        modifier = Modifier.widthIn(max = 160.dp)) {
                                        Text(name, maxLines = 1, overflow = TextOverflow.Ellipsis)
                                    }
                                }
                            } else Text(currentPath, Modifier.padding(horizontal = 12.dp), maxLines = 1)
                        }
                        IconButton(onClick = { editingPath = true }, enabled = connected && !working) {
                            ChatGlyph(ChatIcon.Edit, tr("Edit path $currentPath", "Sửa đường dẫn $currentPath"))
                        }
                    }
                }
                if (editingPath) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        OutlinedTextField(path, { path = it }, label = { Text(tr("Folder path", "Đường dẫn thư mục")) }, singleLine = true, shape = RoundedCornerShape(10.dp), colors = modexOutlinedTextFieldColors(), modifier = Modifier.weight(1f), enabled = connected && !working)
                        TextButton(onClick = { editingPath = false; onBrowse(path) }, enabled = connected && !working, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Go", "Đi tới")) }
                    }
                }
                OutlinedTextField(
                    value = search,
                    onValueChange = { search = it },
                    placeholder = { Text(if (folderMode) tr("Search folders", "Tìm thư mục") else tr("Search in folder", "Tìm trong thư mục")) },
                    singleLine = true,
                    shape = RoundedCornerShape(10.dp),
                    colors = modexOutlinedTextFieldColors(),
                    trailingIcon = if (search.isNotEmpty()) ({
                        IconButton(onClick = { search = "" }) { ChatGlyph(ChatIcon.Close, tr("Clear search", "Xóa tìm kiếm")) }
                    }) else null,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                    TextButton(onClick = { directory?.parent?.let(onBrowse) }, enabled = connected && !working && directory?.parent != null, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Up", "Lên")) }
                    if (folderMode && onCreateDirectory != null) TextButton(onClick = { folderName = ""; newFolder = true }, enabled = connected && !working && directory != null, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("New folder", "Thư mục mới")) }
                    Spacer(Modifier.weight(1f))
                    Box {
                        val sortMenuLabel = sort.localizedMenuLabel()
                        val sortContentDesc = tr("Sort: ${sort.menuLabel}", "Sắp xếp: $sortMenuLabel")
                        TextButton(
                            onClick = { sortMenu = true },
                            modifier = Modifier.heightIn(min = 48.dp).semantics { contentDescription = sortContentDesc },
                        ) { Text(sort.localizedShortLabel()) }
                        ModexFloatingMenu(expanded = sortMenu, onDismissRequest = { sortMenu = false }) {
                            RemoteFileSort.entries.forEach { option ->
                                ModexPopoverActionRow(
                                    title = option.localizedMenuLabel(),
                                    selected = option == sort,
                                    trailing = if (option == sort) ({ ChatGlyph(ChatIcon.Check, color = palette.accent, glyphSize = 16.dp) }) else null,
                                    onClick = {
                                        sortName = option.name
                                        sortMenu = false
                                        listState.requestScrollToItem(0)
                                    },
                                )
                            }
                        }
                    }
                }
                if (error.isNotEmpty() || !connected) {
                    when {
                        error.isNotEmpty() -> Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Text(error, Modifier.weight(1f), color = palette.danger, style = MaterialTheme.typography.bodySmall)
                            TextButton(onClick = { onBrowse(retryPath) }, enabled = connected, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Retry", "Thử lại")) }
                        }
                        !connected -> Text(tr("Reconnect to browse files.", "Kết nối lại để duyệt tệp."), color = palette.danger, style = MaterialTheme.typography.bodySmall)
                    }
                }
                LazyColumn(state = listState, modifier = Modifier.fillMaxWidth().weight(1f)) {
                    if (working && files.isEmpty()) item(key = "remote-files-skeleton") {
                        val pulse = rememberSkeletonPulse("remoteFilesSkeleton")
                        Column(Modifier.fillMaxWidth().padding(vertical = 4.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            repeat(6) { SkeletonListRow(leadingSize = 20.dp, pulseAlpha = pulse.value) }
                        }
                    } else if (directory != null && files.isEmpty()) item {
                        if (search.isNotBlank()) Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Text(tr("No matching items.", "Không có mục phù hợp."), style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                            TextButton(onClick = { search = "" }, modifier = Modifier.heightIn(min = 48.dp)) { Text(tr("Clear search", "Xóa tìm kiếm")) }
                        } else Text(
                            if (folderMode) tr("No folders here.", "Không có thư mục nào ở đây.")
                            else tr("No regular files or folders here.", "Không có tệp hoặc thư mục nào ở đây."),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                    items(files, key = { it.path }) { file ->
                        val selected = chosen.any { it.path == file.path }
                        val kind = attachmentKind(file.name)
                        val limit = maxAttachmentBytesFor(kind)
                        val selectEnabled = connected && !working && (file.directory || file.size <= limit && (selected || chosen.size < remaining))
                        val previewEnabled = connected && !working && !file.directory && file.size <= MAX_PREVIEW_DOWNLOAD_BYTES
                        val modified = remember(file.modifiedAt) { formatRemoteModified(file.modifiedAt) }
                        val itemAction = if (file.directory) {
                            Modifier.clickable(enabled = selectEnabled, role = Role.Button) { onBrowse(file.path) }
                        } else {
                            Modifier.toggleable(selected, enabled = selectEnabled, role = Role.Checkbox) { checked ->
                                chosen = if (checked) chosen + file else chosen.filter { it.path != file.path }
                            }
                        }
                        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                            Row(Modifier.weight(1f).heightIn(min = 48.dp).clip(RoundedCornerShape(8.dp)).then(itemAction).padding(start = 8.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                ChatGlyph(if (file.directory) ChatIcon.Folder else if (kind == "image") ChatIcon.Image else ChatIcon.File)
                                Column(Modifier.weight(1f).padding(start = 10.dp)) {
                                    Text(file.name, maxLines = 1, overflow = TextOverflow.Ellipsis, color = if (selectEnabled || previewEnabled) palette.text else palette.overlay)
                                    val subtitle = when {
                                        file.directory -> modified
                                        file.size > limit -> if (kind == "image") tr("Over 20 MiB limit", "Vượt giới hạn 20 MiB") else tr("Over 100 MiB limit", "Vượt giới hạn 100 MiB")
                                        modified.isNotEmpty() -> "${file.size / 1024} KiB · $modified"
                                        else -> "${file.size / 1024} KiB"
                                    }
                                    if (subtitle.isNotEmpty()) {
                                        Text(subtitle, style = MaterialTheme.typography.labelSmall, color = palette.subtext)
                                    }
                                }
                                if (!file.directory) Checkbox(selected, onCheckedChange = null, enabled = selectEnabled)
                            }
                            if (!file.directory && onPreview != null) {
                                IconButton(onClick = { onPreview(file) }, enabled = previewEnabled, modifier = Modifier.size(48.dp)) {
                                    ChatGlyph(if (kind == "image") ChatIcon.Image else ChatIcon.SelectText, tr("Preview ${file.name}", "Xem trước ${file.name}"))
                                }
                            }
                        }
                    }
                }
                if (directory?.truncated == true) {
                    Text(tr("Showing the first 500 entries. Open a narrower folder.", "Đang hiển thị 500 mục đầu tiên. Hãy mở thư mục cụ thể hơn."), color = palette.subtext, style = MaterialTheme.typography.bodySmall)
                }
                if (!folderMode) {
                    Text(
                        tr("${chosen.size} of $remaining selected · 100 MiB/file (20 MiB/image)", "Đã chọn ${chosen.size}/$remaining · tối đa 100 MiB/tệp (20 MiB/ảnh)"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                    )
                }
                Button(
                    onClick = { if (folderMode) directory?.path?.let { onChooseDirectory?.invoke(it) } else onAttach(chosen) },
                    enabled = connected && !working && !editingPath && (if (folderMode) directory != null else chosen.isNotEmpty()),
                    modifier = Modifier.fillMaxWidth(),
                ) { Text(if (folderMode) tr("Use this folder", "Chọn thư mục này") else tr("Attach (${chosen.size})", "Đính kèm (${chosen.size})")) }
            }
        }
        }
    }
    if (newFolder) ModexAlertDialog(
        onDismissRequest = { newFolder = false }, title = { Text(tr("New folder", "Thư mục mới")) },
        text = { OutlinedTextField(folderName, { folderName = it }, label = { Text(tr("Folder name", "Tên thư mục")) }, singleLine = true, shape = RoundedCornerShape(10.dp), colors = modexOutlinedTextFieldColors()) },
        confirmButton = { TextButton(enabled = connected && !working && validDirectoryName(folderName), onClick = { onCreateDirectory?.invoke(folderName); newFolder = false }) { Text(tr("Create folder", "Tạo thư mục")) } },
        dismissButton = { TextButton(onClick = { newFolder = false }) { Text(tr("Cancel", "Hủy"), color = LocalModexPalette.current.subtext) } },
    )
}

@Composable
private fun RemoteFileSort.localizedShortLabel(): String = when (this) {
    RemoteFileSort.NAME_ASC -> tr(shortLabel, "Tên ↑")
    RemoteFileSort.NAME_DESC -> tr(shortLabel, "Tên ↓")
    RemoteFileSort.MODIFIED_DESC -> tr(shortLabel, "Mới nhất ↓")
    RemoteFileSort.MODIFIED_ASC -> tr(shortLabel, "Cũ nhất ↑")
}

@Composable
private fun RemoteFileSort.localizedMenuLabel(): String = when (this) {
    RemoteFileSort.NAME_ASC -> tr(menuLabel, "Tên (A–Z)")
    RemoteFileSort.NAME_DESC -> tr(menuLabel, "Tên (Z–A)")
    RemoteFileSort.MODIFIED_DESC -> tr(menuLabel, "Sửa đổi (mới nhất)")
    RemoteFileSort.MODIFIED_ASC -> tr(menuLabel, "Sửa đổi (cũ nhất)")
}
