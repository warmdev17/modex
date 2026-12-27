package dev.modex

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun PromptSnippetsSheet(
    snippets: List<PromptSnippet>,
    onInsert: ((PromptSnippet) -> Unit)? = null,
    onCopy: ((PromptSnippet) -> Unit)? = null,
    onSave: (name: String, title: String, body: String, tags: String) -> Result<PromptSnippet>,
    onDelete: (String) -> Unit,
    onTogglePin: ((String) -> Unit)? = null,
    onMove: ((name: String, delta: Int) -> Unit)? = null,
    hostSynced: Boolean = false,
    syncError: String = "",
    onClearSyncError: (() -> Unit)? = null,
    onRefreshHost: (() -> Unit)? = null,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val latestOnRefreshHost by rememberUpdatedState(onRefreshHost)
    LaunchedEffect(Unit) {
        latestOnRefreshHost?.invoke()
    }
    var search by remember { mutableStateOf("") }
    var editing by remember { mutableStateOf(false) }
    var slugInput by remember { mutableStateOf("") }
    var titleInput by remember { mutableStateOf("") }
    var tagsInput by remember { mutableStateOf("") }
    var bodyInput by remember { mutableStateOf("") }
    var errorMsg by remember { mutableStateOf("") }

    fun openEditor(item: PromptSnippet? = null) {
        slugInput = item?.name.orEmpty()
        titleInput = item?.title.orEmpty()
        tagsInput = item?.tags?.joinToString(", ").orEmpty()
        bodyInput = item?.body.orEmpty()
        errorMsg = ""
        editing = true
    }

    val filtered = remember(snippets, search) { filterPromptSnippets(snippets, search) }

    ModexBottomSheet(
        title = if (editing) {
            if (slugInput.isBlank()) tr("New snippet", "Tạo mẫu prompt") else tr("Edit snippet", "Sửa mẫu prompt")
        } else {
            tr("Prompt snippets", "Mẫu prompt")
        },
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier
                .fillMaxWidth()
                .heightIn(max = 460.dp)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Text(
                if (editing) {
                    if (hostSynced) {
                        tr("Saved on device and synced with host", "Lưu trên thiết bị và đồng bộ với host")
                    } else {
                        tr("Save reusable prompts on this device", "Lưu mẫu prompt dùng lại trên thiết bị này")
                    }
                } else {
                    tr(
                        if (onInsert != null) "Tap a snippet to insert into your draft" else "Tap a snippet to copy",
                        if (onInsert != null) "Chạm vào mẫu để chèn vào ô nhập" else "Chạm vào mẫu để sao chép",
                    )
                },
                style = MaterialTheme.typography.bodySmall,
                color = palette.subtext,
            )

            if (syncError.isNotBlank()) {
                SheetGroupCard {
                    Row(
                        Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 6.dp, bottom = 6.dp),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            syncError,
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.danger,
                            modifier = Modifier.weight(1f),
                        )
                        if (onClearSyncError != null) {
                            TextButton(
                                onClick = onClearSyncError,
                                modifier = Modifier.heightIn(min = 48.dp),
                            ) {
                                Text(tr("Dismiss", "Đóng"), color = palette.subtext)
                            }
                        }
                    }
                }
            }

            if (editing) {
                ModexTextField(
                    label = tr("Name (slug)", "Tên ngắn (slug)"),
                    value = slugInput,
                    onValueChange = { slugInput = it; errorMsg = "" },
                    placeholder = "code-review",
                    singleLine = true,
                    monospace = true,
                )
                ModexTextField(
                    label = tr("Title (optional)", "Tiêu đề (tùy chọn)"),
                    value = titleInput,
                    onValueChange = { titleInput = it },
                    placeholder = tr("Quick code review", "Rà soát code nhanh"),
                    singleLine = true,
                )
                ModexTextField(
                    label = tr("Tags (comma-separated)", "Nhãn (cách nhau bằng dấu phẩy)"),
                    value = tagsInput,
                    onValueChange = { tagsInput = it },
                    placeholder = "review, debug",
                    singleLine = true,
                )
                ModexTextField(
                    label = tr("Prompt text", "Nội dung prompt"),
                    value = bodyInput,
                    onValueChange = { bodyInput = it; errorMsg = "" },
                    placeholder = tr("Write the reusable prompt…", "Nhập nội dung mẫu prompt…"),
                    singleLine = false,
                    maxLines = 8,
                    supportingText = tr(
                        "Variables: {{branch}}, {{workspace}}, {{agent}}",
                        "Biến hỗ trợ: {{branch}}, {{workspace}}, {{agent}}",
                    ),
                    modifier = Modifier.heightIn(min = 120.dp),
                )
                if (errorMsg.isNotBlank()) {
                    Text(
                        errorMsg,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                    )
                }
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    OutlinedButton(
                        onClick = { editing = false; errorMsg = "" },
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) {
                        Text(tr("Cancel", "Hủy"))
                    }
                    Button(
                        onClick = {
                            onSave(slugInput, titleInput, bodyInput, tagsInput)
                                .onSuccess {
                                    editing = false
                                    errorMsg = ""
                                }
                                .onFailure { err ->
                                    errorMsg = err.message ?: trNow("Could not save snippet", "Không lưu được mẫu", ModexI18n.current())
                                }
                        },
                        modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                    ) {
                        Text(tr("Save", "Lưu"))
                    }
                }
            } else {
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text(
                        tr("${snippets.size} saved", "Đã lưu ${snippets.size} mẫu"),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.subtext,
                    )
                    Button(
                        onClick = { openEditor(null) },
                        contentPadding = PaddingValues(horizontal = 14.dp, vertical = 8.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        ChatGlyph(ChatIcon.Attach, glyphSize = 15.dp)
                        Spacer(Modifier.size(6.dp))
                        Text(tr("New snippet", "Tạo mẫu"))
                    }
                }

                if (snippets.isNotEmpty()) {
                    ModexTextField(
                        label = tr("Search snippets", "Tìm mẫu prompt"),
                        value = search,
                        onValueChange = { search = it },
                        placeholder = tr("Search by name, title, text, or tag", "Tìm theo tên, tiêu đề, nội dung hoặc nhãn"),
                        singleLine = true,
                        showLabel = false,
                        labelAction = if (search.isNotEmpty()) ({
                            TextButton(onClick = { search = "" }) {
                                Text(tr("Clear", "Xóa"), style = MaterialTheme.typography.labelSmall)
                            }
                        }) else null,
                    )
                }

                if (filtered.isEmpty()) {
                    SheetGroupCard {
                        Column(
                            Modifier.fillMaxWidth().padding(16.dp),
                            verticalArrangement = Arrangement.spacedBy(8.dp),
                            horizontalAlignment = Alignment.CenterHorizontally,
                        ) {
                            Text(
                                if (snippets.isEmpty()) tr("No snippets saved yet", "Chưa có mẫu prompt nào")
                                else tr("No matching snippets", "Không tìm thấy mẫu phù hợp"),
                                style = MaterialTheme.typography.bodyMedium,
                                color = palette.subtext,
                            )
                            if (snippets.isEmpty()) {
                                OutlinedButton(
                                    onClick = { openEditor(null) },
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Create your first snippet", "Tạo mẫu đầu tiên"))
                                }
                            }
                        }
                    }
                } else {
                    val pinnedGroupCount = filtered.count { it.pinned }
                    val canReorder = onMove != null && search.isBlank()
                    SheetGroupCard {
                        filtered.forEachIndexed { idx, item ->
                            if (idx > 0) {
                                HorizontalDivider(thickness = 0.5.dp, color = softHairline(palette))
                            }
                            val groupStart = if (item.pinned) 0 else pinnedGroupCount
                            val groupEnd = if (item.pinned) pinnedGroupCount - 1 else filtered.lastIndex
                            val canMoveUp = canReorder && idx > groupStart
                            val canMoveDown = canReorder && idx < groupEnd
                            Column(Modifier.fillMaxWidth()) {
                                Row(
                                    Modifier
                                        .fillMaxWidth()
                                        .clickable {
                                            if (onInsert != null) onInsert(item)
                                            else onCopy?.invoke(item)
                                        }
                                        .padding(start = 14.dp, end = 4.dp, top = 10.dp, bottom = 2.dp),
                                    verticalAlignment = Alignment.CenterVertically,
                                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                                ) {
                                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                        Row(
                                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                                            verticalAlignment = Alignment.CenterVertically,
                                        ) {
                                            if (item.pinned) {
                                                ChatGlyph(
                                                    ChatIcon.Pin,
                                                    tr("Pinned", "Đã ghim"),
                                                    color = palette.accent,
                                                    glyphSize = 12.dp,
                                                )
                                            }
                                            Text(
                                                "/${item.name}",
                                                style = MaterialTheme.typography.labelMedium,
                                                fontFamily = FontFamily.Monospace,
                                                fontWeight = FontWeight.SemiBold,
                                                color = palette.accent,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                            if (item.title.isNotBlank() || item.description.isNotBlank()) {
                                                Text(
                                                    item.title.ifBlank { item.description },
                                                    style = MaterialTheme.typography.bodySmall,
                                                    fontWeight = FontWeight.Medium,
                                                    color = palette.text,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
                                        Text(
                                            item.body,
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.subtext,
                                            maxLines = 2,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                        if (item.tags.isNotEmpty()) {
                                            Text(
                                                item.tags.joinToString(" · ") { "#$it" },
                                                style = MaterialTheme.typography.labelSmall,
                                                color = palette.subtext.copy(alpha = 0.8f),
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                            )
                                        }
                                    }
                                    if (onTogglePin != null) {
                                        IconButton(
                                            onClick = { onTogglePin(item.name) },
                                            modifier = Modifier.size(48.dp),
                                        ) {
                                            ChatGlyph(
                                                ChatIcon.Pin,
                                                if (item.pinned) tr("Unpin ${item.name}", "Bỏ ghim ${item.name}")
                                                else tr("Pin ${item.name}", "Ghim ${item.name}"),
                                                color = if (item.pinned) palette.accent else palette.subtext,
                                                glyphSize = 16.dp,
                                            )
                                        }
                                    }
                                }
                                Row(
                                    Modifier.fillMaxWidth().padding(start = 6.dp, end = 4.dp, bottom = 2.dp),
                                    horizontalArrangement = Arrangement.End,
                                    verticalAlignment = Alignment.CenterVertically,
                                ) {
                                    if (onMove != null) {
                                        IconButton(
                                            onClick = { onMove(item.name, -1) },
                                            enabled = canMoveUp,
                                            modifier = Modifier.size(48.dp),
                                        ) {
                                            ChatGlyph(
                                                ChatIcon.ChevronUp,
                                                tr("Move ${item.name} up", "Đưa ${item.name} lên"),
                                                color = if (canMoveUp) palette.subtext else palette.subtext.copy(alpha = 0.32f),
                                                glyphSize = 16.dp,
                                            )
                                        }
                                        IconButton(
                                            onClick = { onMove(item.name, +1) },
                                            enabled = canMoveDown,
                                            modifier = Modifier.size(48.dp),
                                        ) {
                                            ChatGlyph(
                                                ChatIcon.ChevronDown,
                                                tr("Move ${item.name} down", "Đưa ${item.name} xuống"),
                                                color = if (canMoveDown) palette.subtext else palette.subtext.copy(alpha = 0.32f),
                                                glyphSize = 16.dp,
                                            )
                                        }
                                    }
                                    IconButton(
                                        onClick = { openEditor(item) },
                                        modifier = Modifier.size(48.dp),
                                    ) {
                                        ChatGlyph(
                                            ChatIcon.Edit,
                                            tr("Edit ${item.name}", "Sửa ${item.name}"),
                                            color = palette.subtext,
                                            glyphSize = 16.dp,
                                        )
                                    }
                                    IconButton(
                                        onClick = { onDelete(item.name) },
                                        modifier = Modifier.size(48.dp),
                                    ) {
                                        ChatGlyph(
                                            ChatIcon.Delete,
                                            tr("Delete ${item.name}", "Xóa ${item.name}"),
                                            color = palette.danger,
                                            glyphSize = 16.dp,
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
