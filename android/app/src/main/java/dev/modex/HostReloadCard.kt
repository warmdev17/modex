package dev.modex

import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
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
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostReloadCard(
    state: HostReloadUiState,
    onRefresh: () -> Unit,
    onStartReload: () -> Unit,
    onCancelReload: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val vi = LocalAppLanguage.current == ResolvedLanguage.VI
    val cardShape = RoundedCornerShape(16.dp)
    var lastStatus by remember { mutableStateOf(state.status) }
    LaunchedEffect(state.status, state.unsupported) {
        if (state.unsupported) lastStatus = null
        else if (state.status != null) lastStatus = state.status
    }
    val status = state.status ?: if (state.loading || state.acting) lastStatus else null
    val isRefreshing = state.loading || state.acting
    var confirmReload by rememberSaveable { mutableStateOf(false) }

    if (confirmReload) {
        ModexAlertDialog(
            onDismissRequest = { confirmReload = false },
            title = { Text(tr("Reload host?", "Tải lại máy chủ?")) },
            text = {
                Text(
                    tr(
                        "Active turns, approvals, and native terminals will finish before modex-host swaps binaries. New turns are paused until reconnect.",
                        "Các lượt đang chạy, phê duyệt và terminal sẽ chạy xong trước khi modex-host tráo binary. Lượt mới tạm hoãn tới khi kết nối lại.",
                    ),
                )
            },
            confirmButton = {
                TextButton(onClick = {
                    confirmReload = false
                    onStartReload()
                }) {
                    Text(tr("Reload host", "Tải lại máy chủ"))
                }
            },
            dismissButton = {
                TextButton(onClick = { confirmReload = false }) {
                    Text(tr("Cancel", "Hủy"), color = palette.subtext)
                }
            },
        )
    }

    val badgeLabel: String
    val badgeColor = when {
        state.unsupported -> {
            badgeLabel = tr("Update required", "Cần cập nhật")
            palette.danger
        }
        status?.committing == true -> {
            badgeLabel = tr("Reloading…", "Đang tải lại…")
            palette.accent
        }
        status?.draining == true -> {
            badgeLabel = if (status.activeCount > 0) {
                tr("Draining · ${status.activeCount}", "Đang xả · ${status.activeCount}")
            } else {
                tr("Draining", "Đang xả")
            }
            palette.warning
        }
        status != null -> {
            badgeLabel = tr("Ready", "Sẵn sàng")
            palette.success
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
                            tr("Host reload", "Tải lại máy chủ"),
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
                            ChatGlyph(ChatIcon.Refresh, tr("Refresh reload status", "Làm mới trạng thái tải lại"), color = palette.accent)
                        }
                    }
                }

                if (status == null && state.loading) {
                    SkeletonLine(0.58f, height = 11.dp)
                    SkeletonLine(0.86f, height = 11.dp)
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .graphicsLayer { alpha = if (isRefreshing && status != null) 0.55f else 1f },
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    if (status != null && status.version.isNotBlank()) {
                        Text(
                            status.version,
                            style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                            color = palette.subtext,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                    }

                    val summary = when {
                        state.unsupported -> tr(
                            "This host binary predates zero-downtime reload. Update modex-host and run a one-time modex service restart.",
                            "Bản modex-host này cũ hơn tính năng tải lại không gián đoạn. Hãy cập nhật rồi khởi động lại dịch vụ một lần.",
                        )
                        status?.committing == true -> tr(
                            "Swapping modex-host cleanly. Android will reconnect automatically in a moment.",
                            "Đang tráo binary modex-host. Ứng dụng sẽ tự kết nối lại sau giây lát.",
                        )
                        status?.draining == true && status.activeCount > 0 -> tr(
                            "Waiting for ${status.activeCount} active item(s) to finish before swapping binaries. New turns are paused.",
                            "Đang đợi ${status.activeCount} tác vụ hoàn tất trước khi tráo binary. Lượt mới đang tạm hoãn.",
                        )
                        status?.draining == true -> tr(
                            "Active work finished. Completing settle check before swap…",
                            "Tác vụ đã xong. Đang kiểm tra lần cuối trước khi tráo…",
                        )
                        else -> tr(
                            "Drains active turns, approvals, and desktop CLIs before swapping an updated modex-host binary.",
                            "Đợi lượt chạy, phê duyệt và CLI hoàn tất rồi mới tráo bản modex-host mới.",
                        )
                    }
                    Text(
                        summary,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        modifier = Modifier.heightIn(min = 34.dp),
                    )

                    val blockers = status?.reasons.orEmpty()
                    if (blockers.isNotEmpty()) {
                        FlowRow(
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                            verticalArrangement = Arrangement.spacedBy(6.dp),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            blockers.forEach { reason ->
                                val chipShape = RoundedCornerShape(8.dp)
                                Surface(
                                    shape = chipShape,
                                    color = modexGlassSurfaceColor(palette.surface, palette),
                                    border = modexGlassBorder(palette),
                                ) {
                                    Text(
                                        formatDrainReasonLabel(reason, vi = vi),
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.text,
                                        modifier = Modifier
                                            .modexGlassSheen(chipShape, palette)
                                            .padding(horizontal = 8.dp, vertical = 4.dp),
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }

                    if (state.notice.isNotBlank()) {
                        Text(
                            localizeHostReloadText(state.notice),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.accent,
                        )
                    }
                    if (state.error.isNotBlank()) {
                        Text(
                            localizeHostReloadText(state.error),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.danger,
                        )
                    }

                    when {
                        status?.committing == true -> {
                            OutlinedButton(
                                onClick = {},
                                enabled = false,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Text(tr("Reloading…", "Đang tải lại…"))
                            }
                        }
                        status?.draining == true -> {
                            OutlinedButton(
                                onClick = onCancelReload,
                                enabled = !isRefreshing,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Text(tr("Cancel reload", "Hủy tải lại"), color = palette.danger)
                            }
                        }
                        !state.unsupported -> {
                            OutlinedButton(
                                onClick = { confirmReload = true },
                                enabled = !isRefreshing,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Text(tr("Reload host", "Tải lại máy chủ"))
                            }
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
internal fun HostReloadBanner(
    state: HostReloadUiState,
    onManage: () -> Unit,
    onCancelReload: () -> Unit,
    modifier: Modifier = Modifier,
) {
    val status = state.status ?: return
    if (!status.draining && !status.committing) return
    val palette = LocalModexPalette.current
    val vi = LocalAppLanguage.current == ResolvedLanguage.VI

    val headline = when {
        status.committing -> tr("Reloading host…", "Đang tải lại máy chủ…")
        status.activeCount > 0 -> tr(
            "Host draining · ${status.activeCount} active",
            "Đang xả máy chủ · ${status.activeCount} tác vụ",
        )
        else -> tr("Host draining · finishing…", "Đang xả máy chủ · sắp xong…")
    }
    val detail = if (status.committing) {
        tr("Reconnecting shortly.", "Sẽ tự kết nối lại ngay.")
    } else {
        val blocker = status.reasons.firstOrNull()?.let { formatDrainReasonLabel(it, vi = vi) }
        if (blocker != null) {
            tr("Paused new turns · $blocker", "Hoãn lượt mới · $blocker")
        } else {
            tr("New turns paused until reconnect.", "Tạm hoãn lượt mới tới khi kết nối lại.")
        }
    }

    val bannerShape = RoundedCornerShape(10.dp)
    val bannerAccent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) {
        (if (status.committing) palette.accent else palette.warning).copy(alpha = 0.45f)
    } else null
    Surface(
        color = modexGlassSurfaceColor(palette.mantle, palette, strong = true),
        shape = bannerShape,
        border = modexGlassBorder(palette, accent = bannerAccent),
        modifier = modifier
            .fillMaxWidth()
            .padding(horizontal = 16.dp, vertical = 4.dp),
    ) {
        Row(
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            modifier = Modifier
                .fillMaxWidth()
                .modexGlassSheen(bannerShape, palette, strong = true)
                .padding(start = 12.dp, end = 6.dp, top = 4.dp, bottom = 4.dp),
        ) {
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(
                    headline,
                    style = MaterialTheme.typography.labelMedium,
                    fontWeight = FontWeight.SemiBold,
                    color = if (status.committing) palette.accent else palette.warning,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    detail,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }
            TextButton(
                onClick = onManage,
                modifier = Modifier.heightIn(min = 48.dp),
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(tr("Manage", "Quản lý"), softWrap = false)
            }
            if (status.draining && !status.committing) {
                TextButton(
                    onClick = onCancelReload,
                    enabled = !state.acting,
                    modifier = Modifier.heightIn(min = 48.dp),
                    contentPadding = PaddingValues(horizontal = 8.dp),
                ) {
                    Text(tr("Cancel", "Hủy"), color = palette.danger, softWrap = false)
                }
            }
        }
    }
}

@Composable
private fun localizeHostReloadText(raw: String): String = when (raw) {
    "Drain armed. Waiting for active work to finish…" ->
        tr(raw, "Đã bật chế độ xả phiên. Đang đợi tác vụ hoàn tất…")
    "Host ready to reload. Finishing flush…" ->
        tr(raw, "Máy chủ đã sẵn sàng tải lại. Đang hoàn tất dọn phiên…")
    "Host reload cancelled." ->
        tr(raw, "Đã hủy tải lại máy chủ.")
    "This host does not support zero-downtime reload yet. Update modex-host and run a one-time modex service restart." ->
        tr(raw, "Bản modex-host trên máy này chưa hỗ trợ tải lại không gián đoạn. Hãy cập nhật rồi chạy modex service restart một lần.")
    "Host reload is already committing replacement. Wait for Modex to reconnect." ->
        tr(raw, "Máy chủ đang thực hiện tráo binary. Hãy đợi Modex tự kết nối lại.")
    "Supervisor is restarting or unavailable. Wait a moment and refresh." ->
        tr(raw, "Supervisor đang khởi động lại hoặc chưa sẵn sàng. Đợi một chút rồi bấm Làm mới.")
    "Supervisor returned an invalid reload status." ->
        tr(raw, "Supervisor trả về dữ liệu trạng thái reload không hợp lệ.")
    "Could not query host reload status." ->
        tr(raw, "Không thể kiểm tra trạng thái tải lại của máy chủ.")
    "Host reload command failed." ->
        tr(raw, "Lệnh tải lại máy chủ thất bại.")
    else -> {
        val exitMatch = HOST_RELOAD_EXIT_REGEX.matchEntire(raw)
        if (exitMatch != null) {
            val code = exitMatch.groupValues[1]
            tr(raw, "Lệnh tải lại máy chủ thất bại (mã thoát $code).")
        } else {
            raw
        }
    }
}

private val HOST_RELOAD_EXIT_REGEX = Regex("""^Host reload command failed \(exit (-?\d+)\)\.$""")
