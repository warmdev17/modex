package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostStorageCard(
    state: HostStorageUiState,
    onRefresh: () -> Unit,
    onPreviewCleanup: (HostStorageCleanupOptions) -> Unit,
    onRunCleanup: (HostStorageCleanupOptions) -> Unit,
    onClearPreview: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val cardShape = RoundedCornerShape(16.dp)
    var lastStatus by remember { mutableStateOf(state.status) }
    LaunchedEffect(state.status, state.unsupported) {
        if (state.unsupported) lastStatus = null
        else if (state.status != null) lastStatus = state.status
    }
    val status = state.status ?: if (state.loading || state.cleaning) lastStatus else null
    val isRefreshing = state.loading || state.cleaning
    var showCleanupSheet by rememberSaveable { mutableStateOf(false) }

    if (showCleanupSheet) {
        HostStorageCleanupSheet(
            state = state,
            onPreview = onPreviewCleanup,
            onRun = onRunCleanup,
            onClearPreview = onClearPreview,
            onDismiss = {
                showCleanupSheet = false
                onClearPreview()
            },
        )
    }

    val badgeLabel: String
    val badgeColor = when {
        state.unsupported -> {
            badgeLabel = tr("Update required", "Cần cập nhật")
            palette.danger
        }
        state.cleaning -> {
            badgeLabel = tr("Cleaning…", "Đang dọn…")
            palette.accent
        }
        status != null -> {
            badgeLabel = formatStorageBytes(status.totalBytes)
            if (status.checkpoints.reclaimableOrphanAndMissingCount > 0) palette.warning else palette.accent
        }
        state.loading -> {
            badgeLabel = tr("Checking…", "Đang kiểm tra…")
            palette.subtext
        }
        else -> {
            badgeLabel = tr("Unavailable", "Chưa rõ")
            palette.subtext
        }
    }

    ModexGlassCard(
        shape = cardShape,
        baseColor = palette.mantle,
        modifier = modifier.fillMaxWidth(),
    ) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .clip(cardShape),
        ) {
            Column(
                modifier = Modifier.padding(16.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    FlowRow(
                        modifier = Modifier.weight(1f),
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                        itemVerticalAlignment = Alignment.CenterVertically,
                    ) {
                        Text(
                            tr("Host storage", "Dung lượng máy chủ"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        Surface(
                            shape = CircleShape,
                            color = modexGlassSurfaceColor(palette.surface, palette),
                            border = modexGlassBorder(palette),
                        ) {
                            Text(
                                badgeLabel,
                                style = MaterialTheme.typography.labelSmall,
                                color = badgeColor,
                                modifier = Modifier
                                    .modexGlassSheen(CircleShape, palette)
                                    .padding(horizontal = 10.dp, vertical = 3.dp),
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    IconButton(
                        onClick = onRefresh,
                        enabled = !isRefreshing,
                        modifier = Modifier.size(48.dp),
                    ) {
                        if (isRefreshing) {
                            CircularProgressIndicator(
                                modifier = Modifier
                                    .size(18.dp)
                                    .semantics { contentDescription = badgeLabel },
                                strokeWidth = 2.dp,
                                color = palette.accent,
                            )
                        } else {
                            ChatGlyph(ChatIcon.Refresh, tr("Refresh host storage", "Làm mới dung lượng máy chủ"), color = palette.accent)
                        }
                    }
                }

                if (status == null && isRefreshing) {
                    SkeletonLine(0.75f, height = 11.dp)
                    SkeletonLine(0.62f, height = 11.dp)
                    SkeletonLine(0.50f, height = 11.dp)
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .graphicsLayer { alpha = if (isRefreshing && status != null) 0.55f else 1f },
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    when {
                        state.unsupported -> {
                            Text(
                                tr(
                                    "This host binary predates storage cleanup controls. Update modex-host and reload or restart the service.",
                                    "Bản modex-host trên máy này cũ hơn tính năng dọn dung lượng. Hãy cập nhật rồi tải lại hoặc khởi động lại dịch vụ.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                        status != null -> {
                            Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                val attDetail = buildString {
                                    append(tr("${status.attachments.count} item(s)", "${status.attachments.count} mục"))
                                    if (status.attachments.inFlightCount > 0) {
                                        append(" · ")
                                        append(tr("${status.attachments.inFlightCount} active", "${status.attachments.inFlightCount} đang tải"))
                                    } else if (status.attachments.oldestAgeDays > 0) {
                                        append(" · ")
                                        append(tr("oldest ${status.attachments.oldestAgeDays}d", "cũ nhất ${status.attachments.oldestAgeDays}n"))
                                    }
                                }
                                HostStorageMetricRow(
                                    label = tr("Attachments", "Tệp đính kèm"),
                                    detail = attDetail,
                                    sizeText = formatStorageBytes(status.attachments.bytes),
                                )

                                val orphanTotal = status.checkpoints.reclaimableOrphanAndMissingCount
                                val cpDetail = buildString {
                                    append(
                                        tr(
                                            "${status.checkpoints.checkpointCount} snapshots · ${status.checkpoints.workspaceCount} ws",
                                            "${status.checkpoints.checkpointCount} mốc · ${status.checkpoints.workspaceCount} thư mục",
                                        ),
                                    )
                                    if (orphanTotal > 0) {
                                        append(" · ")
                                        append(tr("$orphanTotal orphan", "$orphanTotal mồ côi"))
                                    }
                                }
                                HostStorageMetricRow(
                                    label = tr("Checkpoints", "Điểm khôi phục"),
                                    detail = cpDetail,
                                    sizeText = formatStorageBytes(status.checkpoints.bytes),
                                    highlightDetail = orphanTotal > 0,
                                )

                                if (status.opencodeBytes > 0L) {
                                    HostStorageMetricRow(
                                        label = tr("OpenCode data", "Dữ liệu OpenCode"),
                                        detail = tr("Managed by OpenCode (read-only)", "Do OpenCode quản lý (chỉ xem)"),
                                        sizeText = formatStorageBytes(status.opencodeBytes),
                                    )
                                }
                                if (status.otherBytes > 0L) {
                                    HostStorageMetricRow(
                                        label = tr("Other state", "Trạng thái khác"),
                                        detail = "",
                                        sizeText = formatStorageBytes(status.otherBytes),
                                    )
                                }
                            }
                        }
                        !state.loading -> {
                            Text(
                                tr(
                                    "Inspect host attachments and shadow Git checkpoint storage.",
                                    "Kiểm tra dung lượng tệp đính kèm và kho điểm khôi phục shadow Git trên máy chủ.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    }

                    if (state.lastResult != null && !state.lastResult.dryRun) {
                        Text(
                            formatAppliedStorageNotice(state.lastResult),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.accent,
                        )
                    }
                    if (state.error.isNotBlank()) {
                        Text(
                            localizeHostStorageError(state.error),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.danger,
                        )
                    }

                    if (!state.unsupported) {
                        OutlinedButton(
                            onClick = { showCleanupSheet = true },
                            enabled = !isRefreshing,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) {
                            Text(tr("Clean up…", "Dọn dẹp…"), softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
                        }
                    }
                }
            }
            if (isRefreshing && status != null) {
                LinearProgressIndicator(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .semantics { contentDescription = badgeLabel },
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.35f),
                )
            }
        }
    }
}

@Composable
private fun HostStorageMetricRow(
    label: String,
    detail: String,
    sizeText: String,
    highlightDetail: Boolean = false,
) {
    val palette = LocalModexPalette.current
    Row(
        modifier = Modifier.fillMaxWidth(),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(8.dp),
    ) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
            Text(
                label,
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Medium,
                color = palette.text,
            )
            if (detail.isNotBlank()) {
                Text(
                    detail,
                    style = MaterialTheme.typography.labelSmall,
                    color = if (highlightDetail) palette.warning else palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        Text(
            sizeText,
            style = MaterialTheme.typography.bodySmall,
            fontWeight = FontWeight.Medium,
            color = palette.text,
            softWrap = false,
        )
    }
}

@Composable
internal fun HostStorageCleanupSheet(
    state: HostStorageUiState,
    onPreview: (HostStorageCleanupOptions) -> Unit,
    onRun: (HostStorageCleanupOptions) -> Unit,
    onDismiss: () -> Unit,
    onClearPreview: () -> Unit = {},
) {
    val palette = LocalModexPalette.current
    var attDays by rememberSaveable { mutableIntStateOf(30) }
    var pruneOrphans by rememberSaveable { mutableStateOf(true) }
    var cpKeep by rememberSaveable { mutableIntStateOf(-1) }
    var runGC by rememberSaveable { mutableStateOf(true) }
    var confirmRun by rememberSaveable { mutableStateOf(false) }

    val options = HostStorageCleanupOptions(
        attachmentsMaxAgeDays = attDays,
        pruneOrphanCheckpoints = pruneOrphans,
        checkpointsKeepPerWorkspace = cpKeep,
        runCheckpointGC = runGC,
    )

    LaunchedEffect(attDays, pruneOrphans, cpKeep, runGC) {
        if (options.hasAnyAction()) {
            onPreview(options)
        } else {
            onClearPreview()
        }
    }

    val preview = state.preview
    var lastPreview by remember { mutableStateOf(state.preview) }
    var lastPreviewError by remember { mutableStateOf(state.previewError) }
    LaunchedEffect(state.previewing, state.preview, state.previewError, attDays, pruneOrphans, cpKeep, runGC) {
        if (!options.hasAnyAction()) {
            lastPreview = null
            lastPreviewError = ""
        } else if (!state.previewing) {
            lastPreview = state.preview
            lastPreviewError = state.previewError
        }
    }
    val displayPreview = if (state.previewing) (lastPreview ?: state.preview) else state.preview
    val displayPreviewError = if (state.previewing) lastPreviewError else state.previewError
    val canClean = canConfirmHostStorageCleanup(options, state)

    if (confirmRun && canClean && preview != null) {
        ModexAlertDialog(
            onDismissRequest = { confirmRun = false },
            title = { Text(tr("Clean up host storage?", "Dọn dung lượng máy chủ?")) },
            text = { Text(formatCleanupConfirmBody(preview)) },
            confirmButton = {
                TextButton(
                    onClick = {
                        confirmRun = false
                        onRun(options)
                        onDismiss()
                    },
                ) {
                    Text(tr("Clean up now", "Dọn ngay"), color = palette.danger)
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmRun = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    ModexBottomSheet(
        title = tr("Clean up host storage", "Dọn dung lượng máy chủ"),
        onDismiss = onDismiss,
    ) {
        Column(
            modifier = Modifier
                .fillMaxWidth()
                .weight(1f, fill = false)
                .verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            SheetGroupCard(label = tr("Attachments retention", "Giữ tệp đính kèm")) {
                Column(
                    Modifier.padding(horizontal = 12.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    ModexSegmentedControl(
                        options = listOf(
                            -1 to tr("Off", "Tắt"),
                            30 to "30d",
                            7 to "7d",
                            0 to tr("All", "Hết"),
                        ),
                        selected = attDays,
                        onSelect = { attDays = it },
                        compact = true,
                    )
                    Text(
                        tr(
                            "Removes uploaded attachment folders matching the selected age. Active uploads from the last hour are always kept.",
                            "Xóa thư mục tệp đã tải lên cũ hơn mức chọn. Tệp đang tải trong 1 giờ qua luôn được giữ lại.",
                        ),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                }
            }

            SheetGroupCard(label = tr("Shadow Git checkpoints", "Điểm khôi phục Shadow Git")) {
                SheetSwitchRow(
                    title = tr("Prune orphan & deleted workspaces", "Xóa kho mồ côi & thư mục đã xóa"),
                    subtitle = tr(
                        "Removes snapshots for deleted project folders and unreferenced repos.",
                        "Xóa các mốc của thư mục dự án đã mất và kho không còn liên kết.",
                    ),
                    checked = pruneOrphans,
                    onCheckedChange = { pruneOrphans = it },
                )
                HorizontalDivider(color = softHairline(palette), thickness = 0.5.dp)
                Column(
                    Modifier.padding(horizontal = 14.dp, vertical = 10.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Text(
                        tr("Keep per workspace", "Giữ tối đa mỗi thư mục"),
                        style = MaterialTheme.typography.bodyMedium,
                        color = palette.text,
                    )
                    ModexSegmentedControl(
                        options = listOf(
                            -1 to tr("All", "Hết"),
                            20 to "20",
                            10 to "10",
                            5 to "5",
                        ),
                        selected = cpKeep,
                        onSelect = { cpKeep = it },
                        compact = true,
                    )
                }
                HorizontalDivider(color = softHairline(palette), thickness = 0.5.dp)
                SheetSwitchRow(
                    title = tr("Compact shadow Git repos", "Nén kho shadow Git"),
                    subtitle = tr(
                        "Runs bounded git gc on retained checkpoint repos while skipping busy turns.",
                        "Chạy git gc có giới hạn thời gian và tự bỏ qua workspace đang có lượt chạy.",
                    ),
                    checked = runGC,
                    onCheckedChange = { runGC = it },
                )
            }

            ModexGlassCard(
                baseColor = if (palette.isDark) palette.surface else palette.mantle,
                modifier = Modifier.fillMaxWidth(),
            ) {
                Column(
                    Modifier
                        .fillMaxWidth()
                        .heightIn(min = 72.dp)
                        .padding(12.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                    ) {
                        Text(
                            tr("Dry-run preview", "Xem trước kết quả"),
                            style = MaterialTheme.typography.labelMedium,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                            modifier = Modifier.weight(1f),
                        )
                        Box(
                            modifier = Modifier.size(16.dp),
                            contentAlignment = Alignment.Center,
                        ) {
                            if (state.previewing && options.hasAnyAction()) {
                                val calculatingDesc = tr("Calculating reclaimable host storage…", "Đang tính toán dung lượng có thể thu hồi…")
                                CircularProgressIndicator(
                                    modifier = Modifier
                                        .size(14.dp)
                                        .semantics { contentDescription = calculatingDesc },
                                    strokeWidth = 2.dp,
                                    color = palette.accent,
                                )
                            }
                        }
                    }
                    Box(
                        modifier = Modifier
                            .fillMaxWidth()
                            .graphicsLayer { alpha = if (state.previewing && options.hasAnyAction()) 0.55f else 1f },
                    ) {
                        when {
                            !options.hasAnyAction() -> {
                                Text(
                                    tr("Enable at least one cleanup rule above.", "Hãy bật ít nhất một mục dọn dẹp phía trên."),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.subtext,
                                )
                            }
                            displayPreviewError.isNotBlank() -> {
                                Text(
                                    localizeHostStorageError(displayPreviewError),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.danger,
                                )
                            }
                            displayPreview != null -> {
                                Text(
                                    formatPreviewSummary(displayPreview),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = if (displayPreview.hasPreviewChanges()) palette.accent else palette.subtext,
                                )
                            }
                            state.previewing -> {
                                Text(
                                    tr("Calculating reclaimable host storage…", "Đang tính toán dung lượng có thể thu hồi…"),
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.subtext,
                                )
                            }
                        }
                    }
                }
            }
        }

        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            OutlinedButton(
                onClick = onDismiss,
                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
            ) {
                Text(tr("Close", "Đóng"), softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
            Button(
                onClick = { confirmRun = true },
                enabled = canClean,
                modifier = Modifier.weight(1f).heightIn(min = 48.dp),
            ) {
                Text(tr("Clean up now", "Dọn ngay"), softWrap = false, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
}

@Composable
private fun formatPreviewSummary(preview: HostStorageCleanupResult): String {
    if (!preview.hasPreviewChanges()) {
        return if (preview.skippedBusyWorkspaces > 0) {
            tr(
                "Nothing to clean outside ${preview.skippedBusyWorkspaces} busy workspace(s).",
                "Không có mục nào cần dọn (đã bỏ qua ${preview.skippedBusyWorkspaces} workspace đang chạy).",
            )
        } else {
            tr("Nothing to clean up right now.", "Hiện chưa có dữ liệu thừa nào cần dọn.")
        }
    }
    val freed = formatStorageBytes(preview.totalBytesFreed)
    val gcNote = if (preview.gcNotesEstimated) tr(" (+ git gc savings)", " (+ thêm phần git gc nén được)") else ""
    val parts = buildList {
        if (preview.attachmentsRemoved > 0) {
            add(tr("${preview.attachmentsRemoved} attachment(s)", "${preview.attachmentsRemoved} tệp đính kèm"))
        }
        val cpExtra = preview.orphanReposRemoved + preview.missingWorkspacesRemoved
        if (preview.checkpointsRemoved > 0) {
            add(tr("${preview.checkpointsRemoved} snapshot(s)", "${preview.checkpointsRemoved} mốc khôi phục"))
        }
        if (cpExtra > 0) {
            add(tr("$cpExtra orphan/missing repo(s)", "$cpExtra kho mồ côi/đã xóa"))
        }
        if (isEmpty() && preview.gcNotesEstimated) {
            add(tr("checkpoint compaction", "nén kho checkpoint"))
        }
    }.joinToString(", ")
    val tail = buildList {
        if (preview.attachmentsSkippedInFlight > 0) {
            add(tr("${preview.attachmentsSkippedInFlight} active upload(s) kept", "giữ ${preview.attachmentsSkippedInFlight} tệp đang tải"))
        }
        if (preview.skippedBusyWorkspaces > 0) {
            add(tr("${preview.skippedBusyWorkspaces} busy ws skipped", "bỏ qua ${preview.skippedBusyWorkspaces} ws đang bận"))
        }
    }.joinToString(" · ")
    return buildString {
        append(tr("Would free $freed$gcNote ($parts).", "Dự kiến giải phóng $freed$gcNote ($parts)."))
        if (tail.isNotBlank()) {
            append(" ")
            append(tail)
            append(".")
        }
    }
}

@Composable
private fun formatCleanupConfirmBody(preview: HostStorageCleanupResult): String {
    val freed = formatStorageBytes(preview.totalBytesFreed)
    val gcNote = if (preview.gcNotesEstimated) tr(" (+ git gc compaction)", " (+ phần nén git gc)") else ""
    return tr(
        "Delete matching items to reclaim ~$freed$gcNote? Active uploads (<1h) and busy workspaces are untouched.",
        "Xóa các mục phù hợp để giải phóng ~$freed$gcNote? Tệp đang tải (<1 giờ) và workspace đang có lượt chạy sẽ được giữ nguyên.",
    )
}

@Composable
private fun formatAppliedStorageNotice(res: HostStorageCleanupResult): String {
    val freed = formatStorageBytes(res.totalBytesFreed)
    val removedCount = res.attachmentsRemoved + res.checkpointsRemoved + res.orphanReposRemoved + res.missingWorkspacesRemoved
    val gcSuffix = if (res.gcReposRun > 0) tr(" · compacted ${res.gcReposRun} repo(s)", " · nén ${res.gcReposRun} kho") else ""
    val busySuffix = if (res.skippedBusyWorkspaces > 0) tr(" · ${res.skippedBusyWorkspaces} busy skipped", " · bỏ qua ${res.skippedBusyWorkspaces} đang bận") else ""
    return tr(
        "Freed $freed ($removedCount items cleaned)$gcSuffix$busySuffix.",
        "Đã giải phóng $freed ($removedCount mục)$gcSuffix$busySuffix.",
    )
}

@Composable
private fun localizeHostStorageError(raw: String): String = when (raw) {
    "Could not inspect host storage." -> tr(raw, "Không thể kiểm tra dung lượng máy chủ.")
    "Could not clean host storage." -> tr(raw, "Không thể dọn dung lượng máy chủ.")
    "Host reload is draining. Wait for reconnect before cleaning storage." ->
        tr(raw, "Máy chủ đang xả phiên để tải lại. Hãy đợi kết nối lại rồi dọn dung lượng.")
    else -> raw
}
