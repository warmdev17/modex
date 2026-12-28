package dev.modex

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.delay

@Composable
internal fun WorkspaceHeaderBarRow(
    compactLandscape: Boolean,
    headerTitle: String,
    subtitle: String,
    subtitleColor: Color,
    activeDraftThread: String,
    activeHeaderAgent: String,
    selected: String,
    sessionStatusEnabled: Boolean,
    hasStatusSummary: Boolean,
    statusSummaryText: String,
    runningAgents: Int,
    showSearchToggle: Boolean,
    onOpenSessions: () -> Unit,
    onOpenSessionSheet: (Boolean) -> Unit,
    onToggleSearch: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val openSessionsDesc = tr("Open sessions", "Mở danh sách phiên")
    val openSessionStatusDesc = tr("Open session status", "Mở trạng thái phiên")
    val searchTranscriptDesc = tr("Search transcript", "Tìm trong hội thoại")
    val connectionMenuDesc = tr("Connection menu", "Menu kết nối")

    if (compactLandscape) {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 48.dp).padding(horizontal = 12.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            ModexHeaderCircleButton(
                icon = ChatIcon.Back,
                description = openSessionsDesc,
                onClick = onOpenSessions,
                buttonSize = 48.dp,
                circleSize = 34.dp,
                glyphSize = 18.dp,
            )
            Row(
                Modifier.weight(1f)
                    .heightIn(min = 48.dp)
                    .clip(RoundedCornerShape(8.dp))
                    .clickable(enabled = selected.isNotBlank()) { onOpenSessionSheet(true) }
                    .padding(horizontal = 4.dp)
                    .semantics { if (sessionStatusEnabled && selected.isNotBlank()) contentDescription = openSessionStatusDesc },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                if (activeDraftThread.isNotBlank()) AgentLogo(activeHeaderAgent, size = 15.dp)
                Text(
                    headerTitle,
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.widthIn(max = 260.dp),
                )
                if (subtitle.isNotBlank()) {
                    Text(
                        "· $subtitle",
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall,
                        color = subtitleColor,
                        modifier = Modifier.weight(1f, fill = false),
                    )
                }
            }
            if (hasStatusSummary) {
                val summaryInteraction = remember { MutableInteractionSource() }
                val summaryPressed by summaryInteraction.collectModexPressedAsState()
                val summaryBaseBg = modexGlassInnerControlColor(palette.surface, palette)
                val summaryBg = if (summaryPressed) pressedContainerColor(summaryBaseBg, palette) else summaryBaseBg
                Box(
                    Modifier
                        .heightIn(min = 48.dp)
                        .clickable(
                            interactionSource = summaryInteraction,
                            indication = null,
                            role = Role.Button,
                            onClick = { onOpenSessionSheet(true) },
                        )
                        .padding(horizontal = 2.dp)
                        .semantics { contentDescription = openSessionStatusDesc },
                    contentAlignment = Alignment.Center,
                ) {
                    Box(
                        modifier = Modifier
                            .clip(CircleShape)
                            .background(summaryBg, CircleShape)
                            .modexGlassSheen(CircleShape, palette, strong = false)
                            .border(modexGlassBorder(palette), CircleShape)
                            .padding(horizontal = 8.dp, vertical = 4.dp),
                        contentAlignment = Alignment.Center,
                    ) {
                        Text(
                            statusSummaryText,
                            maxLines = 1,
                            softWrap = false,
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.accent,
                        )
                    }
                }
            }
            if (showSearchToggle) {
                ModexHeaderCircleButton(
                    icon = ChatIcon.Search,
                    description = searchTranscriptDesc,
                    onClick = onToggleSearch,
                    buttonSize = 48.dp,
                    circleSize = 34.dp,
                    glyphSize = 18.dp,
                )
            }
            ModexHeaderCircleButton(
                icon = ChatIcon.More,
                description = connectionMenuDesc,
                onClick = { onOpenSessionSheet(false) },
                buttonSize = 48.dp,
                circleSize = 34.dp,
                glyphSize = 18.dp,
                showActivityDot = runningAgents > 0,
            )
        }
    } else {
        Row(
            Modifier.fillMaxWidth().heightIn(min = 56.dp).padding(horizontal = 10.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(4.dp),
        ) {
            ModexHeaderCircleButton(icon = ChatIcon.Back, description = openSessionsDesc, onClick = onOpenSessions)
            Column(
                Modifier.weight(1f)
                    .padding(horizontal = 8.dp)
                    .clip(RoundedCornerShape(8.dp))
                    .clickable(enabled = selected.isNotBlank()) { onOpenSessionSheet(true) }
                    .semantics { if (sessionStatusEnabled && selected.isNotBlank()) contentDescription = openSessionStatusDesc },
                horizontalAlignment = Alignment.CenterHorizontally,
            ) {
                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (activeDraftThread.isNotBlank()) AgentLogo(activeHeaderAgent, size = 16.dp)
                    Text(
                        headerTitle,
                        style = MaterialTheme.typography.titleMedium,
                        fontWeight = FontWeight.SemiBold,
                        color = palette.text,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Text(
                    subtitle,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    style = MaterialTheme.typography.labelSmall,
                    color = subtitleColor,
                )
                if (hasStatusSummary) {
                    Text(
                        statusSummaryText,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.accent,
                    )
                }
            }
            Row(verticalAlignment = Alignment.CenterVertically) {
                if (showSearchToggle) {
                    ModexHeaderCircleButton(
                        icon = ChatIcon.Search,
                        description = searchTranscriptDesc,
                        onClick = onToggleSearch,
                        buttonSize = 48.dp,
                        circleSize = 36.dp,
                        glyphSize = 18.dp,
                    )
                }
                ModexHeaderCircleButton(
                    icon = ChatIcon.More,
                    description = connectionMenuDesc,
                    onClick = { onOpenSessionSheet(false) },
                    buttonSize = 48.dp,
                    circleSize = if (showSearchToggle) 36.dp else 40.dp,
                    glyphSize = if (showSearchToggle) 18.dp else 20.dp,
                    showActivityDot = runningAgents > 0,
                )
            }
        }
    }
}

@Composable
internal fun WorkspaceChatBanners(
    ui: WorkspaceUiState,
    connection: WorkspaceConnectionBindings,
    sessions: WorkspaceSessionListBindings,
    chat: WorkspaceChatFeedBindings,
    runtime: WorkspaceRuntimeControlsBindings,
    hostReloadBindings: HostReloadBindings,
    usesSessionOptions: Boolean,
    onOpenSessionSheet: (Boolean) -> Unit,
) {
    val palette = LocalModexPalette.current
    val selected = sessions.selected
    val connected = connection.connected
    val sessionCapabilities = runtime.sessionCapabilities

    Box(Modifier.fillMaxWidth()) {
        if (LocalModexUiStyle.current == ModexUiStyle.BASIC) {
            ModexGlassTopBarDivider()
        }
        if (chat.historyLoading || connection.connecting || connection.reconnecting) {
            LinearProgressIndicator(
                Modifier.fillMaxWidth().height(2.dp).align(Alignment.TopCenter),
                color = palette.accent,
                trackColor = palette.surface.copy(alpha = 0.35f),
            )
        }
    }
    Column(Modifier.fillMaxWidth().modexSymmetricCutoutHorizontalPadding()) {
        val networkStatus = (LocalContext.current.applicationContext as? ModexApplication)?.networkStatus
            ?: DeviceNetworkStatus.ONLINE
        val hasInternet = networkStatus.hasValidatedInternet
        if (!connected && !hasInternet) {
            val offlineShape = RoundedCornerShape(14.dp)
            val offlineMsg = when (networkStatus) {
                DeviceNetworkStatus.CAPTIVE_PORTAL -> tr("Network login required. Mobile data may be out or Wi-Fi needs sign-in.", "Mạng cần đăng nhập. Gói 4G/5G có thể đã hết hoặc Wi-Fi cần đăng nhập.")
                DeviceNetworkStatus.NO_NETWORK -> tr("No network connection. Showing cached history.", "Không có kết nối mạng. Đang hiển thị bản lưu chỉ đọc.")
                DeviceNetworkStatus.NO_INTERNET, DeviceNetworkStatus.ONLINE -> tr("No internet access. Check your data plan or Wi-Fi.", "Không có truy cập Internet. Kiểm tra gói 4G/5G hoặc Wi-Fi.")
            }
            Surface(
                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                contentColor = palette.text,
                shape = offlineShape,
                border = modexGlassBorder(palette, accent = palette.warning.copy(alpha = 0.5f)),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
            ) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .modexGlassSheen(offlineShape, palette, strong = true)
                        .padding(start = 12.dp, end = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        offlineMsg,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.warning,
                        modifier = Modifier.weight(1f).padding(vertical = 10.dp),
                    )
                    connection.onReconnect?.let { onRetry ->
                        TextButton(onClick = onRetry, modifier = Modifier.heightIn(min = 48.dp)) {
                            Text(tr("Retry", "Thử lại"), color = palette.accent)
                        }
                    }
                }
            }
        }
        if (connection.hostRestartNotice.isNotBlank()) {
            val restartShape = RoundedCornerShape(14.dp)
            Surface(
                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                contentColor = palette.text,
                shape = restartShape,
                border = modexGlassBorder(palette, accent = palette.warning.copy(alpha = 0.5f)),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
            ) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .modexGlassSheen(restartShape, palette, strong = true)
                        .padding(start = 12.dp, end = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        connection.hostRestartNotice,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.text,
                        modifier = Modifier.weight(1f).padding(vertical = 10.dp),
                    )
                    TextButton(
                        onClick = connection.onDismissHostRestartNotice,
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Dismiss", "Đóng"), color = palette.accent)
                    }
                }
            }
        }
        if (connection.error.isNotBlank()) {
            val errorBannerShape = RoundedCornerShape(14.dp)
            Surface(
                color = modexFloatingGlassOverlayColor(MaterialTheme.colorScheme.errorContainer, palette),
                contentColor = palette.text,
                shape = errorBannerShape,
                border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.45f)),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
            ) {
                Column(
                    Modifier
                        .modexGlassSheen(errorBannerShape, palette, strong = true)
                        .padding(12.dp),
                ) {
                    SelectionContainer { Text(connection.error, style = MaterialTheme.typography.bodySmall) }
                    val onRec = connection.onReconnect
                    if (!connected && !connection.connecting && !connection.reconnecting && onRec != null) {
                        TextButton(onClick = onRec) { Text(tr("Reconnect", "Kết nối lại")) }
                    }
                    if (sessionCapabilities.takeover && connection.takeoverSession.isNotBlank()) {
                        TextButton(onClick = { ui.showTakeover = true }, enabled = connected && !chat.historyLoading) {
                            Text(tr("Take over on phone", "Tiếp quản trên điện thoại"))
                        }
                    }
                }
            }
        }
        var slowReconnect by remember { mutableStateOf(false) }
        LaunchedEffect(connected, connection.connecting, connection.reconnecting, connection.connectAttemptSeq) {
            if (connected || (!connection.connecting && !connection.reconnecting)) {
                slowReconnect = false
            } else {
                slowReconnect = false
                delay(4_000L)
                slowReconnect = true
            }
        }
        val onRetryNow = connection.onReconnect
        if (hasInternet && shouldShowReconnectNowBanner(
                connected = connected,
                connecting = connection.connecting,
                reconnecting = connection.reconnecting,
                errorBlank = connection.error.isBlank(),
                slowElapsed = slowReconnect,
            ) && onRetryNow != null
        ) {
            val reconnectShape = RoundedCornerShape(14.dp)
            Surface(
                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                contentColor = palette.text,
                shape = reconnectShape,
                border = modexGlassBorder(palette),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 6.dp),
            ) {
                Row(
                    Modifier
                        .fillMaxWidth()
                        .modexGlassSheen(reconnectShape, palette, strong = true)
                        .padding(start = 12.dp, end = 4.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        if (connection.reconnecting && !connection.connecting) {
                            tr("Waiting to reconnect…", "Đang chờ kết nối lại…")
                        } else {
                            tr("Taking longer than usual to connect…", "Kết nối lâu hơn bình thường…")
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.subtext,
                        modifier = Modifier.weight(1f).padding(vertical = 10.dp),
                    )
                    TextButton(onClick = onRetryNow, modifier = Modifier.heightIn(min = 48.dp)) {
                        Text(tr("Retry now", "Thử lại ngay"), color = palette.accent)
                    }
                }
            }
        }
        val isAntigravitySession = usesSessionOptions || runtime.sessionAgent == ANTIGRAVITY_AGENT
        val showUsageWarning = sessionCapabilities.sessionStatus && runtime.usageWarning.isNotBlank() && selected.isNotBlank() &&
            if (isAntigravitySession) runtime.usageWarning.startsWith("Antigravity") else !runtime.usageWarning.startsWith("Antigravity")
        if (showUsageWarning) {
            val usageShape = RoundedCornerShape(14.dp)
            Surface(
                onClick = { onOpenSessionSheet(true) },
                color = modexFloatingGlassOverlayColor(palette.mantle, palette),
                contentColor = palette.text,
                shape = usageShape,
                border = modexGlassBorder(palette, accent = palette.danger.copy(alpha = 0.45f)),
                modifier = Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 4.dp),
            ) {
                Text(
                    runtime.usageWarning,
                    Modifier
                        .modexGlassSheen(usageShape, palette, strong = true)
                        .padding(12.dp),
                    color = palette.danger,
                    style = MaterialTheme.typography.bodyMedium,
                )
            }
        }
        if (hostReloadBindings.state.status?.draining == true || hostReloadBindings.state.status?.committing == true) {
            HostReloadBanner(state = hostReloadBindings.state, onManage = connection.onConnection, onCancelReload = hostReloadBindings.onCancel)
        }
    }
}
