package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun PreviewIssuesDialog(
    consoleErrors: List<PreviewConsoleError>,
    networkErrors: List<PreviewNetworkError>,
    onClear: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val totalIssues = consoleErrors.size + networkErrors.size
    ModexAlertDialog(
        onDismissRequest = onDismiss,
        title = { Text(tr("Preview issues ($totalIssues)", "Sự cố bản xem trước ($totalIssues)")) },
        text = {
            Column(
                Modifier.fillMaxWidth().heightIn(max = 340.dp).verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                if (networkErrors.isNotEmpty()) {
                    Text(
                        tr("NETWORK (${networkErrors.size})", "MẠNG (${networkErrors.size})"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                    )
                    networkErrors.forEach { entry ->
                        val rowShape = RoundedCornerShape(8.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = rowShape,
                            border = modexGlassBorder(
                                palette,
                                accent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) palette.warning.copy(alpha = 0.35f) else null,
                            ),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                entry.formatSummary(lang),
                                Modifier
                                    .modexGlassSheen(rowShape, palette)
                                    .padding(10.dp),
                                style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.warning,
                            )
                        }
                    }
                }
                if (consoleErrors.isNotEmpty()) {
                    Text(
                        tr("CONSOLE (${consoleErrors.size})", "BẢNG ĐIỀU KHIỂN (${consoleErrors.size})"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.subtext,
                    )
                    consoleErrors.forEach { entry ->
                        val rowShape = RoundedCornerShape(8.dp)
                        Surface(
                            color = modexGlassSurfaceColor(palette.mantle, palette),
                            shape = rowShape,
                            border = modexGlassBorder(
                                palette,
                                accent = if (LocalModexUiStyle.current == ModexUiStyle.GLASSY) palette.danger.copy(alpha = 0.35f) else null,
                            ),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(
                                Modifier
                                    .modexGlassSheen(rowShape, palette)
                                    .padding(10.dp),
                                verticalArrangement = Arrangement.spacedBy(2.dp),
                            ) {
                                Text(
                                    entry.message,
                                    style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                                    color = palette.danger,
                                )
                                if (entry.source.isNotBlank()) {
                                    Text(
                                        if (entry.line > 0) "${entry.source}:${entry.line}" else entry.source,
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.subtext,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                        }
                    }
                }
            }
        },
        confirmButton = {
            TextButton(onClick = onDismiss) { Text(tr("Close", "Đóng")) }
        },
        dismissButton = {
            TextButton(onClick = onClear) {
                Text(tr("Clear", "Xóa"), color = palette.subtext)
            }
        },
    )
}

@Composable
internal fun PreviewTargetSheet(
    targets: List<PreviewTarget>,
    activeTargetId: String,
    loading: Boolean,
    error: String,
    connected: Boolean,
    hasActiveTunnel: Boolean,
    onRefresh: () -> Unit,
    onSelectTarget: (PreviewTarget) -> Unit,
    onRegisterPort: (Int, String) -> Unit,
    onUnregisterTarget: (String) -> Unit,
    onDisconnectTunnel: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var portInput by remember { mutableStateOf("") }
    var labelInput by remember { mutableStateOf("") }
    val parsedPort = parsePreviewPortInput(portInput)
    val portHasError = portInput.isNotBlank() && parsedPort == null

    val thisWorkspaceLabel = tr("This workspace", "Workspace này")
    val offlineLabel = tr("Offline", "Ngoại tuyến")
    ModexBottomSheet(
        title = tr("Preview servers", "Máy chủ xem trước"),
        leading = { ChatGlyph(ChatIcon.Preview, color = palette.accent) },
        trailing = {
            val isRefreshingTargets = loading && targets.isNotEmpty()
            Row(verticalAlignment = Alignment.CenterVertically) {
                IconButton(
                    onClick = onRefresh,
                    enabled = connected && !loading,
                    modifier = Modifier.size(48.dp),
                ) {
                    if (isRefreshingTargets) {
                        val refreshingDesc = tr("Refreshing preview servers", "Đang làm mới máy chủ xem trước")
                        CircularProgressIndicator(
                            modifier = Modifier
                                .size(18.dp)
                                .semantics { contentDescription = refreshingDesc },
                            strokeWidth = 2.dp,
                            color = palette.accent,
                        )
                    } else {
                        ChatGlyph(
                            ChatIcon.Refresh,
                            description = tr("Refresh preview servers", "Làm mới máy chủ xem trước"),
                            color = if (connected && !loading) palette.text else palette.subtext.copy(alpha = 0.5f),
                        )
                    }
                }
                TextButton(onClick = onDismiss) { Text(tr("Done", "Xong"), color = palette.accent) }
            }
        },
        onDismiss = onDismiss,
    ) {
        val showInlineProgress = loading && targets.isNotEmpty()
        Box(
            Modifier
                .fillMaxWidth()
                .weight(1f, fill = false),
        ) {
            Column(
                Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                if (error.isNotBlank()) {
                    SheetErrorBox(error)
                }

            SheetGroupCard(label = tr("Running & saved", "Đang chạy & đã lưu")) {
                if (targets.isEmpty() && loading) {
                    val pulse = rememberSkeletonPulse("previewTargetsSkeleton")
                    val loadingDesc = tr("Loading preview servers", "Đang tải danh sách máy chủ xem trước")
                    Column(
                        Modifier
                            .fillMaxWidth()
                            .semantics { contentDescription = loadingDesc },
                    ) {
                        repeat(3) { idx ->
                            if (idx > 0) HorizontalDivider(color = palette.hairline)
                            SkeletonListRow(leadingSize = 10.dp, showTrailing = true, pulseAlpha = pulse.value)
                        }
                    }
                } else if (targets.isEmpty()) {
                    Text(
                        tr(
                            "No local web servers detected yet. Start a dev server on your host or enter a port below.",
                            "Chưa phát hiện web server cục bộ nào. Hãy khởi chạy dev server trên máy chủ hoặc nhập cổng bên dưới.",
                        ),
                        Modifier.padding(14.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                    )
                } else {
                    targets.forEachIndexed { idx, target ->
                        if (idx > 0) HorizontalDivider(color = palette.hairline)
                        val isSelected = target.id == activeTargetId
                        val subtitleParts = buildList {
                            add(target.url)
                            if (target.workspaceMatch) add(thisWorkspaceLabel)
                            if (!target.listening) add(offlineLabel)
                        }.joinToString(" · ")
                        Row(
                            Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                        ) {
                            Box(Modifier.weight(1f)) {
                                SheetActionRow(
                                    leading = {
                                        Box(
                                            Modifier.size(8.dp).clip(CircleShape).background(
                                                if (target.listening) palette.success else palette.overlay,
                                            ),
                                        )
                                    },
                                    title = target.displayLabel,
                                    subtitle = subtitleParts,
                                    selected = isSelected,
                                    enabled = connected,
                                    showChevron = !isSelected,
                                    onClick = { onSelectTarget(target) },
                                )
                            }
                            if (target.isRegistered) {
                                IconButton(
                                    onClick = { onUnregisterTarget(target.id) },
                                    enabled = connected,
                                    modifier = Modifier.size(48.dp),
                                ) {
                                    ChatGlyph(
                                        ChatIcon.Delete,
                                        description = tr("Remove ${target.displayLabel}", "Xóa ${target.displayLabel}"),
                                        color = palette.subtext,
                                        glyphSize = 18.dp,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            SheetGroupCard(label = tr("Connect custom port", "Kết nối cổng tùy chỉnh")) {
                Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    ModexTextField(
                        label = tr("Localhost port or URL", "Cổng hoặc URL localhost"),
                        value = portInput,
                        onValueChange = { portInput = it },
                        placeholder = tr("5173 or http://127.0.0.1:5173", "5173 hoặc http://127.0.0.1:5173"),
                        monospace = true,
                        isError = portHasError,
                        supportingText = if (portHasError) tr(
                            "Enter a valid loopback port (1–65535) or http://127.0.0.1:<port>.",
                            "Nhập cổng loopback hợp lệ (1–65535) hoặc http://127.0.0.1:<port>.",
                        ) else null,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                    )
                    ModexTextField(
                        label = tr("Label (optional)", "Nhãn (tùy chọn)"),
                        value = labelInput,
                        onValueChange = { labelInput = it.take(80) },
                        placeholder = tr("Vite dev server", "Máy chủ Vite"),
                    )
                    Button(
                        onClick = {
                            val port = parsedPort ?: return@Button
                            onRegisterPort(port, labelInput.trim())
                        },
                        enabled = connected && parsedPort != null && !loading,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text(tr("Connect port", "Kết nối cổng"))
                    }
                }
            }

            if (hasActiveTunnel) {
                OutlinedButton(
                    onClick = onDisconnectTunnel,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(tr("Stop active preview tunnel", "Dừng đường hầm xem trước"), color = palette.danger)
                }
            }
            }
            if (showInlineProgress) {
                LinearProgressIndicator(
                    Modifier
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
