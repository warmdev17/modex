package dev.modex

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.rememberScrollState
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
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostDoctorCard(
    state: HostDoctorUiState,
    onRun: (noNetwork: Boolean) -> Unit,
    modifier: Modifier = Modifier,
) {
    val palette = LocalModexPalette.current
    val cardShape = RoundedCornerShape(16.dp)
    var lastReport by remember { mutableStateOf(state.report) }
    LaunchedEffect(state.report, state.unsupported) {
        if (state.unsupported) lastReport = null
        else if (state.report != null) lastReport = state.report
    }
    val report = state.report ?: if (state.loading) lastReport else null
    var showReportSheet by rememberSaveable { mutableStateOf(false) }

    if (showReportSheet && report != null) {
        HostDoctorSheet(
            state = state,
            onRun = onRun,
            onDismiss = { showReportSheet = false },
        )
    }

    val badgeLabel: String
    val badgeColor = when {
        state.unsupported -> {
            badgeLabel = tr("Update required", "Cần cập nhật")
            palette.danger
        }
        state.loading -> {
            badgeLabel = tr("Checking…", "Đang kiểm tra…")
            palette.accent
        }
        report != null && report.summary.failed > 0 -> {
            badgeLabel = tr("${report.summary.failed} failed", "${report.summary.failed} lỗi")
            palette.danger
        }
        report != null && report.summary.warnings > 0 -> {
            badgeLabel = tr("${report.summary.warnings} warn", "${report.summary.warnings} cảnh báo")
            palette.warning
        }
        report != null -> {
            badgeLabel = tr("All OK", "Ổn định")
            palette.success
        }
        else -> {
            badgeLabel = tr("Ready", "Sẵn sàng")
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
                            tr("Host health", "Sức khỏe máy chủ"),
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.SemiBold,
                            color = palette.text,
                        )
                        DoctorTagBadge(label = badgeLabel, accentColor = badgeColor, fillColor = palette.surface)
                    }
                    IconButton(
                        onClick = { onRun(state.noNetwork) },
                        enabled = !state.loading && !state.unsupported,
                        modifier = Modifier.size(48.dp),
                    ) {
                        if (state.loading) {
                            CircularProgressIndicator(
                                modifier = Modifier
                                    .size(18.dp)
                                    .semantics { contentDescription = badgeLabel },
                                strokeWidth = 2.dp,
                                color = palette.accent,
                            )
                        } else {
                            ChatGlyph(
                                ChatIcon.Refresh,
                                if (report == null) tr("Run Host Doctor", "Chạy Host Doctor") else tr("Re-run Host Doctor", "Chạy lại Host Doctor"),
                                color = palette.accent,
                            )
                        }
                    }
                }

                if (report == null && state.loading) {
                    SkeletonLine(0.66f, height = 11.dp)
                    SkeletonLine(0.48f, height = 11.dp)
                }

                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .graphicsLayer { alpha = if (state.loading && report != null) 0.55f else 1f },
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    when {
                        state.unsupported -> {
                            Text(
                                tr(
                                    "This host binary predates remote Host Doctor diagnostics. Upgrade modex-host via modex upgrade or the install script.",
                                    "Bản modex-host trên máy này cũ hơn tính năng Host Doctor từ xa. Hãy chạy modex upgrade hoặc script cài đặt trên máy chủ.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                        report != null -> {
                            val envLine = formatReportEnvLine(report)
                            if (envLine.isNotBlank()) {
                                Text(
                                    envLine,
                                    style = MaterialTheme.typography.bodySmall,
                                    fontFamily = FontFamily.Monospace,
                                    color = palette.subtext,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                            val s = report.summary
                            Text(
                                tr(
                                    "${s.passed} ok · ${s.warnings} warn · ${s.failed} fail · ${s.readyAgents}/${s.totalAgents} agents ready",
                                    "${s.passed} đạt · ${s.warnings} cảnh báo · ${s.failed} lỗi · ${s.readyAgents}/${s.totalAgents} agent sẵn sàng",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.text,
                            )
                            val highlights = report.checks
                                .filter { it.status == HostDoctorStatus.FAIL || it.status == HostDoctorStatus.WARN }
                                .sortedBy { if (it.status == HostDoctorStatus.FAIL) 0 else 1 }
                                .take(2)
                            if (highlights.isNotEmpty()) {
                                Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                                    for (check in highlights) {
                                        val (tag, col) = checkStatusBadge(check.status, palette)
                                        Row(
                                            verticalAlignment = Alignment.CenterVertically,
                                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                                            modifier = Modifier.fillMaxWidth(),
                                        ) {
                                            DoctorTagBadge(label = tag, accentColor = col, fillColor = palette.surface)
                                            Text(
                                                check.summary.ifBlank { check.name },
                                                style = MaterialTheme.typography.bodySmall,
                                                color = palette.text,
                                                maxLines = 1,
                                                overflow = TextOverflow.Ellipsis,
                                                modifier = Modifier.weight(1f),
                                            )
                                        }
                                    }
                                }
                            }
                        }
                        !state.loading -> {
                            Text(
                                tr(
                                    "Verify host binaries, background service, SSH keys, Cloud Relay reachability, and coding agent logins.",
                                    "Kiểm tra binary máy chủ, dịch vụ nền, khóa SSH, kết nối Cloud Relay và trạng thái đăng nhập các agent.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                        }
                    }

                    if (state.error.isNotBlank()) {
                        Text(
                            localizeHostDoctorError(state.error),
                            style = MaterialTheme.typography.bodySmall,
                            color = palette.danger,
                        )
                    }

                    if (!state.unsupported) {
                        OutlinedButton(
                            onClick = {
                                if (report != null) {
                                    showReportSheet = true
                                } else {
                                    onRun(state.noNetwork)
                                }
                            },
                            enabled = report != null || !state.loading,
                            modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                        ) {
                            Text(
                                if (report != null) {
                                    tr("View diagnostic report", "Xem báo cáo chi tiết")
                                } else {
                                    tr("Run Host Doctor", "Chạy Host Doctor")
                                },
                                softWrap = false,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                }
            }
            if (state.loading && report != null) {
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

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun HostDoctorSheet(
    state: HostDoctorUiState,
    onRun: (noNetwork: Boolean) -> Unit,
    onDismiss: () -> Unit,
) {
    val context = LocalContext.current
    val palette = LocalModexPalette.current
    val report = state.report ?: return
    var skipNetwork by rememberSaveable { mutableStateOf(state.noNetwork) }
    var syncedNoNetwork by rememberSaveable { mutableStateOf(state.noNetwork) }
    var copiedTarget by remember { mutableStateOf("") }

    LaunchedEffect(state.noNetwork) {
        if (state.noNetwork != syncedNoNetwork) {
            skipNetwork = state.noNetwork
            syncedNoNetwork = state.noNetwork
        }
    }
    LaunchedEffect(copiedTarget) {
        if (copiedTarget.isNotEmpty()) {
            delay(1_800L)
            copiedTarget = ""
        }
    }

    val nestedSurfaceBg = if (palette.isDark) palette.mantle else palette.base

    ModexBottomSheet(
        title = tr("Host Doctor", "Host Doctor"),
        onDismiss = onDismiss,
    ) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .weight(1f, fill = false),
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                val envLine = formatReportEnvLine(report)
                if (envLine.isNotBlank()) {
                    Text(
                        envLine,
                        style = MaterialTheme.typography.bodySmall,
                        fontFamily = FontFamily.Monospace,
                        color = palette.subtext,
                    )
                }

                if (state.error.isNotBlank()) {
                    SheetErrorBox(localizeHostDoctorError(state.error))
                }

            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Button(
                    onClick = { onRun(skipNetwork) },
                    enabled = !state.loading && !state.unsupported,
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) {
                    Text(
                        tr("Re-run", "Chạy lại"),
                        softWrap = false,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                OutlinedButton(
                    onClick = {
                        val copied = copyToClipboard(
                            context,
                            trNow("Host Doctor report", "Báo cáo Host Doctor"),
                            formatHostDoctorReportText(report),
                        )
                        if (copied) {
                            copiedTarget = "report"
                        } else {
                            notifyCopyFailed(context)
                        }
                    },
                    modifier = Modifier.weight(1f).heightIn(min = 48.dp),
                ) {
                    Text(
                        if (copiedTarget == "report") tr("Copied", "Đã chép") else tr("Copy report", "Chép báo cáo"),
                        softWrap = false,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }

            SheetGroupCard {
                SheetSwitchRow(
                    title = tr("Skip network check", "Bỏ qua kiểm tra mạng"),
                    subtitle = tr(
                        "Skip Relay HTTPS ping when diagnosing offline LAN hosts.",
                        "Bỏ qua ping Cloud Relay HTTPS khi kiểm tra máy LAN ngoại tuyến.",
                    ),
                    checked = skipNetwork,
                    onCheckedChange = { skipNetwork = it },
                    enabled = !state.loading,
                )
            }

            val s = report.summary
            FlowRow(
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                DoctorTagBadge(
                    label = tr("${s.passed} OK", "${s.passed} Đạt"),
                    accentColor = palette.success,
                    fillColor = palette.surface,
                )
                if (s.warnings > 0) {
                    DoctorTagBadge(
                        label = tr("${s.warnings} Warn", "${s.warnings} Cảnh báo"),
                        accentColor = palette.warning,
                        fillColor = palette.surface,
                    )
                }
                if (s.failed > 0) {
                    DoctorTagBadge(
                        label = tr("${s.failed} Fail", "${s.failed} Lỗi"),
                        accentColor = palette.danger,
                        fillColor = palette.surface,
                    )
                }
                if (s.skipped > 0) {
                    DoctorTagBadge(
                        label = tr("${s.skipped} Skip", "${s.skipped} Bỏ qua"),
                        accentColor = palette.subtext,
                        fillColor = palette.surface,
                    )
                }
                DoctorTagBadge(
                    label = tr("${s.readyAgents}/${s.totalAgents} Agents", "${s.readyAgents}/${s.totalAgents} Agent"),
                    accentColor = if (s.readyAgents > 0) palette.accent else palette.warning,
                    fillColor = palette.surface,
                )
            }

            if (report.checks.isNotEmpty()) {
                SheetGroupCard(label = tr("System checks", "Kiểm tra hệ thống")) {
                    report.checks.forEachIndexed { idx, check ->
                        if (idx > 0) {
                            HorizontalDivider(color = softHairline(palette), thickness = 0.5.dp)
                        }
                        val checkCopyKey = "check:$idx:${check.id}"
                        DoctorCheckRow(
                            check = check,
                            fixBoxFill = nestedSurfaceBg,
                            copied = copiedTarget == checkCopyKey,
                            onCopyFix = {
                                val copied = copyToClipboard(
                                    context,
                                    trNow("Host Doctor fix", "Lệnh sửa Host Doctor"),
                                    check.fix,
                                )
                                if (copied) {
                                    copiedTarget = checkCopyKey
                                } else {
                                    notifyCopyFailed(context)
                                }
                            },
                        )
                    }
                }
            }

            if (report.agents.isNotEmpty()) {
                SheetGroupCard(label = tr("Agent runtimes", "Các agent trên máy chủ")) {
                    report.agents.forEachIndexed { idx, agent ->
                        if (idx > 0) {
                            HorizontalDivider(color = softHairline(palette), thickness = 0.5.dp)
                        }
                        val agentCopyKey = "agent:$idx:${agent.id}"
                        DoctorAgentRow(
                            agent = agent,
                            fixBoxFill = nestedSurfaceBg,
                            copied = copiedTarget == agentCopyKey,
                            onCopyFix = {
                                val copied = copyToClipboard(
                                    context,
                                    trNow("Agent fix", "Lệnh sửa agent"),
                                    agent.fix,
                                )
                                if (copied) {
                                    copiedTarget = agentCopyKey
                                } else {
                                    notifyCopyFailed(context)
                                }
                            },
                        )
                    }
                }
            }
            }
            if (state.loading) {
                LinearProgressIndicator(
                    modifier = Modifier
                        .fillMaxWidth()
                        .height(2.dp)
                        .align(Alignment.TopCenter)
                        .offset(y = (-7).dp),
                    color = palette.accent,
                    trackColor = palette.surface.copy(alpha = 0.35f),
                )
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DoctorCheckRow(
    check: HostDoctorCheck,
    fixBoxFill: Color,
    copied: Boolean,
    onCopyFix: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val (tag, color) = checkStatusBadge(check.status, palette)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            DoctorTagBadge(label = tag, accentColor = color, fillColor = fixBoxFill)
            Text(
                check.name.ifBlank { check.id },
                style = MaterialTheme.typography.titleSmall,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
            )
        }
        if (check.summary.isNotBlank()) {
            Text(
                check.summary,
                style = MaterialTheme.typography.bodySmall,
                color = palette.text,
            )
        }
        if (check.detail.isNotBlank()) {
            Text(
                check.detail,
                style = MaterialTheme.typography.bodySmall,
                fontFamily = FontFamily.Monospace,
                color = palette.subtext,
            )
        }
        if (check.fix.isNotBlank()) {
            DoctorFixBox(
                fixText = check.fix,
                fillColor = fixBoxFill,
                copied = copied,
                onCopy = onCopyFix,
            )
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun DoctorAgentRow(
    agent: HostDoctorAgent,
    fixBoxFill: Color,
    copied: Boolean,
    onCopyFix: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val (tag, color) = agentStatusBadge(agent, palette)
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 14.dp, vertical = 12.dp),
        verticalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        FlowRow(
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalArrangement = Arrangement.spacedBy(4.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            DoctorTagBadge(label = tag, accentColor = color, fillColor = fixBoxFill)
            Text(
                agent.label.ifBlank { agent.id },
                style = MaterialTheme.typography.titleSmall,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
            )
            if (agent.version.isNotBlank()) {
                Text(
                    agent.version,
                    style = MaterialTheme.typography.bodySmall,
                    fontFamily = FontFamily.Monospace,
                    color = palette.subtext,
                )
            }
        }
        val stateText = when {
            agent.ready -> agent.authSummary.ifBlank { tr("Ready", "Sẵn sàng") }
            agent.installed -> agent.reason.ifBlank { tr("Needs login or attention", "Cần đăng nhập hoặc kiểm tra") }
            else -> agent.reason.ifBlank { tr("Not installed on host", "Chưa cài đặt trên máy chủ") }
        }
        Text(
            stateText,
            style = MaterialTheme.typography.bodySmall,
            color = if (agent.ready) palette.subtext else palette.text,
        )
        if (!agent.ready && agent.fix.isNotBlank()) {
            DoctorFixBox(
                fixText = agent.fix,
                fillColor = fixBoxFill,
                copied = copied,
                onCopy = onCopyFix,
            )
        }
    }
}

@Composable
private fun DoctorFixBox(
    fixText: String,
    fillColor: Color,
    copied: Boolean,
    onCopy: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val fixShape = RoundedCornerShape(10.dp)
    Surface(
        shape = fixShape,
        color = modexGlassSurfaceColor(fillColor, palette),
        border = modexGlassBorder(palette),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Row(
            modifier = Modifier
                .modexGlassSheen(fixShape, palette)
                .padding(start = 10.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Text(
                tr("Fix: $fixText", "Cách sửa: $fixText"),
                style = MaterialTheme.typography.bodySmall,
                fontFamily = FontFamily.Monospace,
                color = palette.text,
                modifier = Modifier.weight(1f).padding(vertical = 6.dp),
            )
            TextButton(
                onClick = onCopy,
                modifier = Modifier.widthIn(min = 84.dp).heightIn(min = 48.dp),
                contentPadding = PaddingValues(horizontal = 8.dp),
            ) {
                Text(
                    if (copied) tr("Copied", "Đã chép") else tr("Copy fix", "Chép lệnh"),
                    softWrap = false,
                )
            }
        }
    }
}

@Composable
private fun DoctorTagBadge(
    label: String,
    accentColor: Color,
    fillColor: Color,
) {
    val palette = LocalModexPalette.current
    val badgeShape = RoundedCornerShape(8.dp)
    val rimAccent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY && accentColor != palette.subtext) {
        accentColor.copy(alpha = 0.42f)
    } else null
    Surface(
        shape = badgeShape,
        color = modexGlassSurfaceColor(fillColor, palette),
        border = modexGlassBorder(palette, accent = rimAccent),
    ) {
        Text(
            label,
            style = MaterialTheme.typography.labelSmall,
            color = accentColor,
            modifier = Modifier
                .modexGlassSheen(badgeShape, palette)
                .padding(horizontal = 8.dp, vertical = 3.dp),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
        )
    }
}

private fun formatReportEnvLine(report: HostDoctorReport): String {
    val platform = listOf(report.os, report.arch).filter { it.isNotBlank() }.joinToString("/")
    val ver = report.hostVersion.ifBlank { report.modexVersion }
    return listOf(platform, ver).filter { it.isNotBlank() }.joinToString(" · ")
}

private fun checkStatusBadge(status: HostDoctorStatus, palette: ModexPalette): Pair<String, Color> = when (status) {
    HostDoctorStatus.OK -> "OK" to palette.success
    HostDoctorStatus.WARN -> "WARN" to palette.warning
    HostDoctorStatus.FAIL -> "FAIL" to palette.danger
    HostDoctorStatus.SKIP -> "SKIP" to palette.subtext
    HostDoctorStatus.UNKNOWN -> "INFO" to palette.subtext
}

@Composable
private fun agentStatusBadge(agent: HostDoctorAgent, palette: ModexPalette): Pair<String, Color> = when {
    agent.ready -> tr("READY", "SẴN SÀNG") to palette.success
    agent.installed -> tr("WARN", "CẢNH BÁO") to palette.warning
    else -> tr("MISSING", "THIẾU") to palette.subtext
}

@Composable
private fun localizeHostDoctorError(raw: String): String = when (raw) {
    "Could not run Host Doctor diagnostics." ->
        tr(raw, "Không thể chạy kiểm tra Host Doctor.")
    "Host reload is in progress. Wait for reconnect before running diagnostics." ->
        tr(raw, "Máy chủ đang xả phiên để tải lại. Hãy chờ kết nối lại xong rồi kiểm tra.")
    "A Host Doctor check is already running on this host." ->
        tr(raw, "Một lượt kiểm tra Host Doctor khác đang chạy trên máy chủ.")
    else -> raw
}
