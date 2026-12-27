package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.Composable
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun CheckpointsSheet(
    checkpoints: List<CheckpointItem>,
    currentCheckpointId: String = "",
    loading: Boolean,
    error: String,
    unsupportedReason: String,
    connected: Boolean,
    onRefresh: () -> Unit,
    onSelectCheckpoint: (CheckpointItem) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    ModexBottomSheet(
        title = tr("Checkpoints", "Điểm khôi phục"),
        leading = { ChatGlyph(ChatIcon.Restore, color = palette.accent) },
        trailing = {
            Row(verticalAlignment = Alignment.CenterVertically) {
                IconButton(
                    onClick = onRefresh,
                    enabled = connected && !loading,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Refresh,
                        description = tr("Refresh checkpoints", "Làm mới điểm khôi phục"),
                        color = if (connected && !loading) palette.text else palette.subtext.copy(alpha = 0.5f),
                    )
                }
                TextButton(onClick = onDismiss) { Text(tr("Done", "Xong"), color = palette.accent) }
            }
        },
        onDismiss = onDismiss,
    ) {
        Text(
            tr("Restores workspace files only; chat history stays intact.", "Chỉ khôi phục tệp trong workspace; lịch sử trò chuyện vẫn được giữ nguyên."),
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
        if (error.isNotBlank()) {
            SheetErrorBox(error)
        }
        when {
            loading && checkpoints.isEmpty() -> {
                Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    repeat(3) {
                        SkeletonCard(lines = listOf(0.55f, 0.35f), contentDesc = tr("Loading checkpoints", "Đang tải điểm khôi phục"))
                    }
                }
            }
            !connected -> {
                SheetGroupCard {
                    Text(
                        tr("Reconnect to inspect or restore workspace checkpoints.", "Kết nối lại để xem hoặc khôi phục điểm khôi phục của workspace."),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }
            unsupportedReason == "standalone_workspace" -> {
                SheetGroupCard {
                    Column(
                        Modifier.fillMaxWidth().padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Text(
                            tr("Unavailable for standalone chats", "Không khả dụng cho phiên chat độc lập"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Text(
                            tr(
                                "Checkpoints are only saved inside project workspaces. Open a project chat to capture and restore files.",
                                "Điểm khôi phục chỉ được lưu trong workspace của dự án. Hãy mở một cuộc trò chuyện thuộc dự án để lưu và khôi phục tệp.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                }
            }
            unsupportedReason == "worktree_cleaned" -> {
                SheetGroupCard {
                    Column(
                        Modifier.fillMaxWidth().padding(14.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        Text(
                            tr("Worktree cleaned up", "Worktree đã được dọn"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Text(
                            tr(
                                "This run's isolated Git worktree was cleaned up, so its workspace checkpoints can no longer be restored.",
                                "Git worktree tách biệt của phiên này đã được dọn, nên không còn khôi phục được các điểm lưu của phiên.",
                            ),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                }
            }
            checkpoints.isEmpty() && !loading && error.isBlank() -> {
                SheetGroupCard {
                    Text(
                        tr(
                            "No checkpoints yet. Modex saves workspace snapshots automatically when turns change files.",
                            "Chưa có điểm khôi phục nào. Modex tự động lưu lịch sử phiên bản mỗi khi lượt chạy làm thay đổi tệp.",
                        ),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }
            checkpoints.isNotEmpty() -> {
                LazyColumn(
                    Modifier.fillMaxWidth().heightIn(max = 420.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    items(checkpoints, key = { it.id }) { item ->
                        CheckpointRowCard(
                            item = item,
                            isCurrent = currentCheckpointId.isNotBlank() && item.id == currentCheckpointId,
                            enabled = connected,
                            onClick = { onSelectCheckpoint(item) },
                        )
                    }
                }
            }
        }
    }
}

@Composable
private fun CheckpointBadgePill(
    label: String,
    color: androidx.compose.ui.graphics.Color,
    palette: ModexPalette,
    modifier: Modifier = Modifier,
) {
    val badgeShape = RoundedCornerShape(8.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette),
        shape = badgeShape,
        border = modexGlassBorder(palette, accent = color.copy(alpha = 0.55f)),
        modifier = modifier,
    ) {
        Text(
            label,
            Modifier
                .modexGlassSheen(badgeShape, palette)
                .padding(horizontal = 6.dp, vertical = 2.dp),
            style = MaterialTheme.typography.labelSmall,
            color = color,
            maxLines = 1,
            softWrap = false,
        )
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun CheckpointRowCard(
    item: CheckpointItem,
    isCurrent: Boolean = false,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val appLang = LocalAppLanguage.current
    val display = resolveCheckpointDisplayMeta(item, appLang)
    val relativeTime = formatCheckpointRelativeTime(item.createdAtMs, lang = appLang)
    val rowShape = RoundedCornerShape(12.dp)
    val rowAccent = if (isCurrent) palette.success.copy(alpha = 0.6f) else null
    Surface(
        onClick = onClick,
        enabled = enabled,
        color = modexGlassSurfaceColor(palette.surface, palette),
        shape = rowShape,
        border = modexGlassBorder(palette, accent = rowAccent),
        modifier = Modifier.fillMaxWidth().heightIn(min = 56.dp),
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(rowShape, palette)
                .padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    display.title,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = if (enabled) palette.text else palette.subtext,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                FlowRow(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    if (isCurrent) {
                        CheckpointBadgePill(
                            label = tr("Current", "Đang ở đây"),
                            color = palette.success,
                            palette = palette,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                    when {
                        item.isSafetyBackup -> CheckpointBadgePill(
                            label = tr("Safety backup", "Bản sao lưu"),
                            color = palette.accent,
                            palette = palette,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                        item.isInitial -> CheckpointBadgePill(
                            label = tr("Initial", "Ban đầu"),
                            color = palette.subtext,
                            palette = palette,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                        item.isBeforeTurn -> CheckpointBadgePill(
                            label = tr("Before turn", "Trước lượt"),
                            color = palette.subtext,
                            palette = palette,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                    if (display.roleLabel.isNotBlank()) {
                        CheckpointBadgePill(
                            label = display.roleLabel,
                            color = palette.accent,
                            palette = palette,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                    if (!item.isSafetyBackup && !item.isInitial && !item.isBeforeTurn && item.runtime.isNotBlank()) {
                        Text(
                            formatRuntimeLabel(item.runtime),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                    if (relativeTime.isNotBlank()) {
                        Text(
                            relativeTime,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                            maxLines = 1,
                            softWrap = false,
                            overflow = TextOverflow.Ellipsis,
                            modifier = Modifier.align(Alignment.CenterVertically),
                        )
                    }
                }
                if (item.skippedLargeFiles > 0) {
                    Text(
                        tr(
                            "${item.skippedLargeFiles} large file${if (item.skippedLargeFiles == 1) "" else "s"} (>10 MiB) skipped",
                            "Đã bỏ qua ${item.skippedLargeFiles} tệp lớn (>10 MiB)",
                        ),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.warning,
                    )
                }
            }
            ChatGlyph(ChatIcon.ChevronRight, color = palette.subtext)
        }
    }
}

@Composable
internal fun CheckpointPreviewDialog(
    checkpoint: CheckpointItem?,
    preview: CheckpointPreview?,
    loading: Boolean,
    error: String,
    restoring: Boolean,
    connected: Boolean,
    busy: Boolean,
    hasPendingDecisions: Boolean,
    onRetryPreview: () -> Unit,
    onConfirmRestore: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val blockedReason = when {
        !connected -> tr("Reconnect to restore workspace files.", "Kết nối lại để khôi phục tệp workspace.")
        preview?.conflictPath?.isNotBlank() == true -> tr(
            "Cannot overwrite large file (>10 MiB): ${preview.conflictPath}. Move or remove it first.",
            "Không thể ghi đè tệp lớn (>10 MiB): ${preview.conflictPath}. Hãy di chuyển hoặc xóa tệp này trước.",
        )
        preview?.busy == true ->
            preview.busyReason.ifBlank { tr("Wait for the active turn in this workspace to finish before restoring.", "Đợi lượt chạy hiện tại trong workspace này hoàn tất trước khi khôi phục.") }
        busy -> tr("Wait for the active turn to finish before restoring.", "Đợi lượt chạy hiện tại hoàn tất trước khi khôi phục.")
        hasPendingDecisions -> tr("Resolve pending approvals or questions before restoring.", "Xử lý các yêu cầu duyệt hoặc câu hỏi đang chờ trước khi khôi phục.")
        preview != null && preview.totalChanges == 0 -> tr("Workspace already matches this checkpoint.", "Workspace hiện đã khớp với điểm khôi phục này.")
        else -> ""
    }
    val canConfirm = connected && !loading && !restoring && !busy && !hasPendingDecisions &&
        error.isBlank() && preview != null && preview.canRestore

    ModexAlertDialog(
        onDismissRequest = { if (!restoring) onDismiss() },
        title = {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (restoring || (loading && preview != null)) {
                    val progressDesc = if (restoring) tr("Restoring checkpoint", "Đang khôi phục điểm khôi phục") else tr("Loading checkpoint preview", "Đang tải bản xem trước khôi phục")
                    CircularProgressIndicator(
                        Modifier.size(18.dp).semantics {
                            contentDescription = progressDesc
                        },
                        strokeWidth = 2.dp,
                        color = palette.accent,
                    )
                }
                Text(tr("Restore workspace files?", "Khôi phục tệp workspace?"))
            }
        },
        text = {
            Column(
                Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    checkpoint?.let { resolveCheckpointDisplayMeta(it, LocalAppLanguage.current).title }
                        ?: tr("Selected checkpoint", "Điểm khôi phục đã chọn"),
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = palette.text,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                if (error.isNotBlank()) {
                    Text(error, style = MaterialTheme.typography.bodySmall, color = palette.danger)
                }
                if (loading && preview == null) {
                    val pulse = rememberSkeletonPulse("checkpointPreviewSkeleton")
                    val loadingDesc = tr("Loading checkpoint preview", "Đang tải bản xem trước khôi phục")
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .graphicsLayer { alpha = pulse.value }
                            .semantics { contentDescription = loadingDesc },
                        verticalArrangement = Arrangement.spacedBy(10.dp),
                    ) {
                        SkeletonLine(0.46f, height = 14.dp)
                        val previewBoxShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = previewBoxShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .modexGlassSheen(previewBoxShape, palette)
                                    .padding(10.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                SkeletonLine(0.76f, height = 12.dp)
                                SkeletonLine(0.62f, height = 12.dp)
                                SkeletonLine(0.84f, height = 12.dp)
                            }
                        }
                    }
                }
                if (preview != null) {
                    Text(
                        formatCheckpointCounts(preview.filesAdded, preview.filesModified, preview.filesDeleted, lang = LocalAppLanguage.current),
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.SemiBold,
                        color = if (preview.totalChanges > 0) palette.accent else palette.subtext,
                    )
                    if (blockedReason.isNotBlank()) {
                        val isError = preview.conflictPath.isNotBlank()
                        val boxShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = boxShape,
                            border = modexGlassBorder(
                                palette,
                                accent = if (isError) palette.danger.copy(alpha = 0.5f) else null,
                            ),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                blockedReason,
                                Modifier
                                    .modexGlassSheen(boxShape, palette)
                                    .padding(10.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = if (isError) palette.danger else palette.subtext,
                            )
                        }
                    }
                    if (preview.paths.isNotEmpty()) {
                        val pathsShape = RoundedCornerShape(10.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = pathsShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                Modifier
                                    .fillMaxWidth()
                                    .modexGlassSheen(pathsShape, palette)
                                    .padding(10.dp),
                                verticalArrangement = Arrangement.spacedBy(4.dp),
                            ) {
                                preview.paths.forEach { entry ->
                                    val (marker, color) = when (entry.status) {
                                        "added" -> "+" to palette.success
                                        "deleted" -> "-" to palette.danger
                                        else -> "~" to palette.warning
                                    }
                                    Row(
                                        Modifier.fillMaxWidth(),
                                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                                        verticalAlignment = Alignment.CenterVertically,
                                    ) {
                                        Text(
                                            marker,
                                            fontFamily = FontFamily.Monospace,
                                            style = MaterialTheme.typography.bodySmall,
                                            fontWeight = FontWeight.SemiBold,
                                            color = color,
                                        )
                                        Text(
                                            entry.path,
                                            fontFamily = FontFamily.Monospace,
                                            style = MaterialTheme.typography.bodySmall,
                                            color = palette.text,
                                            maxLines = 1,
                                            overflow = TextOverflow.Ellipsis,
                                        )
                                    }
                                }
                                if (preview.truncated) {
                                    Text(
                                        tr("and more…", "và nhiều tệp khác…"),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.subtext,
                                        modifier = Modifier.padding(top = 2.dp),
                                    )
                                }
                            }
                        }
                    }
                }
                Text(
                    tr("Saves a safety backup only if you have unsaved edits. Chat history stays intact.", "Chỉ tự tạo bản sao lưu nếu có thay đổi chưa lưu. Lịch sử trò chuyện vẫn giữ nguyên."),
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                )
            }
        },
        confirmButton = {
            Button(
                enabled = canConfirm,
                onClick = onConfirmRestore,
                colors = ButtonDefaults.buttonColors(
                    containerColor = palette.accent,
                    contentColor = palette.onAccent,
                ),
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(if (restoring) tr("Restoring…", "Đang khôi phục…") else tr("Restore files", "Khôi phục tệp"))
            }
        },
        dismissButton = {
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                if (error.isNotBlank() && !loading && !restoring && connected) {
                    TextButton(
                        onClick = onRetryPreview,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) { Text(tr("Retry", "Thử lại"), color = palette.accent) }
                }
                TextButton(
                    enabled = !restoring,
                    onClick = onDismiss,
                    modifier = Modifier.heightIn(min = 48.dp),
                ) { Text(tr("Cancel", "Hủy"), color = palette.subtext) }
            }
        },
    )
}

@Composable
internal fun CheckpointRestoredBanner(
    banner: RestoredBanner,
    canUndo: Boolean,
    onUndo: (String) -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val bannerDesc = tr("Checkpoint restored banner", "Thông báo đã khôi phục điểm khôi phục")
    val counts = formatCheckpointCounts(banner.filesAdded, banner.filesModified, banner.filesDeleted, lang = LocalAppLanguage.current)
    val bannerShape = RoundedCornerShape(10.dp)
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
        shape = bannerShape,
        border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.5f)),
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 6.dp)
            .semantics { contentDescription = bannerDesc },
    ) {
        Row(
            Modifier
                .fillMaxWidth()
                .modexGlassSheen(bannerShape, palette, strong = true)
                .padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            ChatGlyph(ChatIcon.Restore, color = palette.accent, glyphSize = 18.dp)
            Text(
                tr("Restored files ($counts)", "Đã khôi phục tệp ($counts)"),
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Medium,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            if (banner.safetyCheckpointId.isNotBlank()) {
                TextButton(
                    enabled = canUndo,
                    onClick = { onUndo(banner.safetyCheckpointId) },
                    contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(tr("Undo", "Hoàn tác"), color = if (canUndo) palette.accent else palette.subtext, maxLines = 1, softWrap = false)
                }
            }
            IconButton(
                onClick = onDismiss,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Close,
                    description = tr("Dismiss restore banner", "Ẩn thông báo khôi phục"),
                    color = palette.subtext,
                    glyphSize = 18.dp,
                )
            }
        }
    }
}
