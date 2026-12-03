package dev.modex

import androidx.compose.foundation.BorderStroke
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
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun CheckpointsSheet(
    checkpoints: List<CheckpointItem>,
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
        title = "Checkpoints",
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
                        description = "Refresh checkpoints",
                        color = if (connected && !loading) palette.text else palette.subtext.copy(alpha = 0.5f),
                    )
                }
                TextButton(onClick = onDismiss) { Text("Done", color = palette.accent) }
            }
        },
        onDismiss = onDismiss,
    ) {
        Text(
            "Restores workspace files only; chat history stays intact.",
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
        )
        if (loading) {
            LinearProgressIndicator(
                Modifier.fillMaxWidth(),
                color = palette.accent,
                trackColor = palette.surface,
            )
        }
        if (error.isNotBlank()) {
            Surface(
                color = palette.mantle,
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.5f)),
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
        when {
            !connected -> {
                SheetGroupCard {
                    Text(
                        "Reconnect to inspect or restore workspace checkpoints.",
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
                            "Unavailable for standalone chats",
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Text(
                            "Checkpoints are only saved inside project workspaces. Open a project chat to capture and restore files.",
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.subtext,
                        )
                    }
                }
            }
            checkpoints.isEmpty() && !loading && error.isBlank() -> {
                SheetGroupCard {
                    Text(
                        "No checkpoints yet. Modex saves one automatically before each agent turn in a project workspace.",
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
private fun CheckpointRowCard(
    item: CheckpointItem,
    enabled: Boolean,
    onClick: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val relativeTime = formatCheckpointRelativeTime(item.createdAtMs)
    Surface(
        onClick = onClick,
        enabled = enabled,
        color = palette.surface,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(0.5.dp, palette.hairline),
        modifier = Modifier.fillMaxWidth().heightIn(min = 56.dp),
    ) {
        Row(
            Modifier.fillMaxWidth().padding(horizontal = 14.dp, vertical = 10.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                Text(
                    item.displayTitle,
                    style = MaterialTheme.typography.bodyMedium,
                    fontWeight = FontWeight.Medium,
                    color = if (enabled) palette.text else palette.subtext,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                )
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (item.isSafetyBackup) {
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(6.dp),
                            border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.5f)),
                        ) {
                            Text(
                                "Safety backup",
                                Modifier.padding(horizontal = 6.dp, vertical = 2.dp),
                                style = MaterialTheme.typography.labelSmall,
                                color = palette.accent,
                            )
                        }
                    } else if (item.runtime.isNotBlank()) {
                        Text(
                            formatRuntimeLabel(item.runtime),
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                        )
                    }
                    if (relativeTime.isNotBlank()) {
                        Text(
                            relativeTime,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.subtext,
                        )
                    }
                }
                if (item.skippedLargeFiles > 0) {
                    Text(
                        "${item.skippedLargeFiles} large file${if (item.skippedLargeFiles == 1) "" else "s"} (>10 MiB) skipped",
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
        !connected -> "Reconnect to restore workspace files."
        preview?.conflictPath?.isNotBlank() == true ->
            "Cannot overwrite large file (>10 MiB): ${preview.conflictPath}. Move or remove it first."
        preview?.busy == true ->
            preview.busyReason.ifBlank { "Wait for the active turn in this workspace to finish before restoring." }
        busy -> "Wait for the active turn to finish before restoring."
        hasPendingDecisions -> "Resolve pending approvals or questions before restoring."
        preview != null && preview.totalChanges == 0 -> "Workspace already matches this checkpoint."
        else -> ""
    }
    val canConfirm = connected && !loading && !restoring && !busy && !hasPendingDecisions &&
        error.isBlank() && preview != null && preview.canRestore

    AlertDialog(
        onDismissRequest = { if (!restoring) onDismiss() },
        containerColor = palette.base,
        titleContentColor = palette.text,
        textContentColor = palette.text,
        title = {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                if (loading || restoring) {
                    CircularProgressIndicator(
                        Modifier.size(18.dp).semantics {
                            contentDescription = if (restoring) "Restoring checkpoint" else "Loading checkpoint preview"
                        },
                        strokeWidth = 2.dp,
                        color = palette.accent,
                    )
                }
                Text(
                    "Restore workspace files?",
                    style = MaterialTheme.typography.titleMedium,
                    fontWeight = FontWeight.SemiBold,
                )
            }
        },
        text = {
            Column(
                Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Text(
                    checkpoint?.displayTitle ?: "Selected checkpoint",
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
                    Text("Calculating file changes…", style = MaterialTheme.typography.bodySmall, color = palette.subtext)
                }
                if (preview != null) {
                    Text(
                        formatCheckpointCounts(preview.filesAdded, preview.filesModified, preview.filesDeleted),
                        style = MaterialTheme.typography.labelLarge,
                        fontWeight = FontWeight.SemiBold,
                        color = if (preview.totalChanges > 0) palette.accent else palette.subtext,
                    )
                    if (blockedReason.isNotBlank()) {
                        val isError = preview.conflictPath.isNotBlank()
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(
                                0.5.dp,
                                if (isError) palette.danger.copy(alpha = 0.5f) else palette.hairline,
                            ),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                blockedReason,
                                Modifier.padding(10.dp),
                                style = MaterialTheme.typography.bodySmall,
                                color = if (isError) palette.danger else palette.subtext,
                            )
                        }
                    }
                    if (preview.paths.isNotEmpty()) {
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(10.dp),
                            border = BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                Modifier.fillMaxWidth().padding(10.dp),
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
                                        "and more…",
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
                    "A safety backup is saved automatically first. Chat history stays intact.",
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                )
            }
        },
        confirmButton = {
            Button(
                enabled = canConfirm,
                onClick = onConfirmRestore,
                shape = RoundedCornerShape(10.dp),
                colors = ButtonDefaults.buttonColors(
                    containerColor = palette.accent,
                    contentColor = palette.base,
                ),
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(if (restoring) "Restoring…" else "Restore files")
            }
        },
        dismissButton = {
            Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                if (error.isNotBlank() && !loading && !restoring && connected) {
                    TextButton(
                        onClick = onRetryPreview,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) { Text("Retry", color = palette.accent) }
                }
                TextButton(
                    enabled = !restoring,
                    onClick = onDismiss,
                    modifier = Modifier.heightIn(min = 48.dp),
                ) { Text("Cancel", color = palette.subtext) }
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
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(10.dp),
        border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.5f)),
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 6.dp)
            .semantics { contentDescription = "Checkpoint restored banner" },
    ) {
        Row(
            Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            ChatGlyph(ChatIcon.Restore, color = palette.accent, glyphSize = 18.dp)
            Text(
                "Restored files (${formatCheckpointCounts(banner.filesAdded, banner.filesModified, banner.filesDeleted)})",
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
                    modifier = Modifier.heightIn(min = 44.dp),
                ) {
                    Text("Undo", color = if (canUndo) palette.accent else palette.subtext)
                }
            }
            IconButton(
                onClick = onDismiss,
                modifier = Modifier.size(44.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Close,
                    description = "Dismiss restore banner",
                    color = palette.subtext,
                    glyphSize = 18.dp,
                )
            }
        }
    }
}
