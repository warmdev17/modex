package dev.modex

import androidx.activity.compose.BackHandler
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp

@Composable
internal fun PreviewReadyCard(
    suggestion: PreviewSuggestion,
    onOpen: () -> Unit,
    onDismiss: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val routeSubtitle = suggestion.initialPath.takeIf { it.isNotBlank() && it != "/" }.orEmpty()
    val readyCardDesc = tr("Live preview ready card", "Thẻ bản xem trước sẵn sàng")
    val openPreviewDesc = tr("Open live preview", "Mở bản xem trước")
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(0.5.dp, palette.hairline),
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 6.dp)
            .semantics { contentDescription = readyCardDesc },
    ) {
        Row(
            Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(Modifier.size(8.dp).clip(CircleShape).background(palette.success))
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                Text(
                    tr("Live app · ${suggestion.target.displayLabel}", "Ứng dụng đang chạy · ${suggestion.target.displayLabel}"),
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.Medium,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (routeSubtitle.isNotEmpty()) {
                    Text(
                        routeSubtitle,
                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                        color = palette.subtext,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            FilledTonalButton(
                onClick = onOpen,
                shape = RoundedCornerShape(10.dp),
                colors = ButtonDefaults.filledTonalButtonColors(
                    containerColor = palette.surface,
                    contentColor = palette.accent,
                ),
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                modifier = Modifier.heightIn(min = 48.dp).semantics { contentDescription = openPreviewDesc },
            ) {
                Text(tr("Open", "Mở"), maxLines = 1, softWrap = false)
            }
            IconButton(
                onClick = onDismiss,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Close,
                    description = tr("Dismiss live preview card", "Ẩn thẻ bản xem trước"),
                    color = palette.subtext,
                    glyphSize = 18.dp,
                )
            }
        }
    }
}

@Composable
internal fun PreviewActiveBar(
    tunnel: PreviewTunnel,
    codeUpdated: Boolean = false,
    onOpen: () -> Unit,
    onClose: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val activeBarDesc = tr("Active preview bar", "Thanh bản xem trước đang chạy")
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(12.dp),
        border = BorderStroke(
            0.5.dp,
            if (codeUpdated) palette.success.copy(alpha = 0.65f) else palette.hairline,
        ),
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 6.dp)
            .semantics { contentDescription = activeBarDesc },
    ) {
        Row(
            Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(
                Modifier.size(8.dp).clip(CircleShape).background(palette.success),
            )
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                Text(
                    tr("Preview · ${tunnel.target.displayLabel}", "Bản xem trước · ${tunnel.target.displayLabel}"),
                    style = MaterialTheme.typography.bodySmall,
                    fontWeight = FontWeight.Medium,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                if (codeUpdated) {
                    Text(
                        tr("Updated · Tap Open to review", "Đã cập nhật · Chạm Mở để xem lại"),
                        style = MaterialTheme.typography.labelSmall,
                        color = palette.success,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
            FilledTonalButton(
                onClick = onOpen,
                shape = RoundedCornerShape(10.dp),
                colors = ButtonDefaults.filledTonalButtonColors(
                    containerColor = palette.surface,
                    contentColor = if (codeUpdated) palette.success else palette.accent,
                ),
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 6.dp),
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(tr("Open", "Mở"), maxLines = 1, softWrap = false)
            }
            IconButton(
                onClick = onClose,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Close,
                    description = tr("Stop preview tunnel", "Dừng đường hầm xem trước"),
                    color = palette.subtext,
                    glyphSize = 18.dp,
                )
            }
        }
    }
}

@Composable
internal fun PreviewStudioPane(
    connected: Boolean,
    targets: List<PreviewTarget>,
    targetsLoading: Boolean,
    targetsError: String,
    activeTunnel: PreviewTunnel?,
    tunnelConnecting: Boolean,
    tunnelError: String,
    annotationSending: Boolean,
    annotationError: String,
    codeUpdated: Boolean = false,
    workspace: String = "",
    canAskAgentToStart: Boolean = connected,
    onRefreshTargets: () -> Unit,
    onSelectTarget: (PreviewTarget) -> Unit,
    onRegisterPort: (Int, String) -> Unit,
    onUnregisterTarget: (String) -> Unit,
    onCloseTunnel: () -> Unit,
    onMarkReloaded: () -> Unit = {},
    onAskAgentToStartApp: () -> Boolean = { false },
    sessionError: String = "",
    onClearAnnotationError: () -> Unit,
    onSendAnnotation: (PreviewAnnotationSubmission) -> Unit,
    onBackToChat: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val tunnelPortKey = activeTunnel?.localPort
    var showTargetSheet by remember { mutableStateOf(false) }
    var viewportPreset by remember { mutableStateOf(PreviewViewportPreset.MOBILE) }
    val hostState = remember { PreviewWebViewHostState() }
    val tunnelState = remember(tunnelPortKey) {
        PreviewTunnelUiState(
            initialUrl = activeTunnel?.initialUrl.orEmpty(),
            initialPath = activeTunnel?.initialPath ?: "/",
            initialNavNonce = activeTunnel?.navigationNonce ?: 0,
        )
    }
    val latestTunnelPortKey by rememberUpdatedState(tunnelPortKey)
    val latestTunnelState by rememberUpdatedState(tunnelState)

    fun dismissAnnotation() {
        if (annotationSending) return
        tunnelState.capturedBitmap = null
        tunnelState.capturedInspectedElement = null
        onClearAnnotationError()
    }

    fun startCapture(elementToAttach: PreviewInspectedElement?) {
        val view = hostState.webViewRef ?: return
        val tunnel = activeTunnel ?: return
        if (tunnelState.capturing) return
        val expectedPort = tunnel.localPort
        val gen = ++tunnelState.captureGen
        tunnelState.capturing = true
        tunnelState.capturedPageUrl = rewritePreviewUrlToRemote(tunnelState.currentLocalUrl, tunnel.localPort, tunnel.target)
        tunnelState.capturedViewport = formatPreviewViewportTag(
            viewWidthPx = view.width,
            viewHeightPx = view.height,
            density = view.resources.displayMetrics.density,
            preset = viewportPreset,
        )
        tunnelState.capturedInspectedElement = elementToAttach
        // Wait for Compose to hide any active Inspect overlay before PixelCopy snapshots the window.
        view.postOnAnimation {
            if (hostState.paneDisposed || latestTunnelPortKey != expectedPort || latestTunnelState.captureGen != gen) return@postOnAnimation
            view.post {
                if (hostState.paneDisposed || latestTunnelPortKey != expectedPort || latestTunnelState.captureGen != gen) return@post
                captureWebViewBitmap(view) { bmp ->
                    if (hostState.paneDisposed || latestTunnelPortKey != expectedPort || latestTunnelState.captureGen != gen) {
                        bmp?.recycle()
                        return@captureWebViewBitmap
                    }
                    tunnelState.capturing = false
                    if (bmp != null) {
                        tunnelState.inspectMode = false
                        tunnelState.capturedBitmap = bmp
                        onClearAnnotationError()
                    } else {
                        tunnelState.capturedInspectedElement = null
                        tunnelState.pageError = trNow(
                            "Could not capture the preview frame. Wait for the page to render and try again.",
                            "Không thể chụp khung hình xem trước. Hãy đợi trang hiển thị rồi thử lại.",
                        )
                    }
                }
            }
        }
    }

    fun navigateRouteInput() {
        val tunnel = activeTunnel ?: return
        val targetUrl = normalizePreviewRouteInput(tunnelState.routeInput, tunnel.localPort)
        if (targetUrl == null) {
            tunnelState.routeError = trNow(
                "Enter a local route like /checkout or /login.",
                "Nhập đường dẫn cục bộ như /checkout hoặc /login.",
            )
            return
        }
        tunnelState.routeError = ""
        tunnelState.pageError = ""
        tunnelState.blockedNotice = ""
        tunnelState.inspectedElement = null
        tunnelState.inspectNotice = ""
        hostState.webViewRef?.loadUrl(targetUrl)
    }

    fun triggerFreshReload() {
        tunnelState.pageError = ""
        tunnelState.pageTimedOut = false
        tunnelState.blockedNotice = ""
        tunnelState.inspectedElement = null
        tunnelState.inspectNotice = ""
        tunnelState.pageCommitted = false
        tunnelState.consecutiveRenderCrashes = 0
        tunnelState.loadProgress = 0
        tunnelState.loadAttemptGen++
        val view = hostState.webViewRef
        if (view != null) {
            reloadFreshPreview(view)
        } else {
            tunnelState.webViewRecreateNonce++
        }
    }

    LaunchedEffect(tunnelPortKey, tunnelState.loadAttemptGen, tunnelState.pageCommitted, tunnelState.pageError, tunnelConnecting) {
        val tunnel = activeTunnel ?: return@LaunchedEffect
        if (tunnelState.pageCommitted || tunnelState.pageError.isNotBlank() || tunnelConnecting) return@LaunchedEffect
        kotlinx.coroutines.delay(12_000L)
        if (!tunnelState.pageCommitted && tunnelState.pageError.isBlank()) {
            tunnelState.pageTimedOut = true
            tunnelState.pageError = trNow(
                "Preview on ${tunnel.target.shortPort} did not respond in time. Tap Retry or choose another server.",
                "Bản xem trước trên ${tunnel.target.shortPort} không phản hồi kịp. Chạm Thử lại hoặc chọn máy chủ khác.",
            )
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            hostState.paneDisposed = true
            latestTunnelState.capturedBitmap = null
            latestTunnelState.capturedInspectedElement = null
        }
    }

    LaunchedEffect(activeTunnel?.localPort, activeTunnel?.navigationNonce) {
        val tunnel = activeTunnel ?: return@LaunchedEffect
        if (tunnel.navigationNonce > tunnelState.lastHandledNavNonce) {
            tunnelState.lastHandledNavNonce = tunnel.navigationNonce
            tunnelState.pageError = ""
            tunnelState.blockedNotice = ""
            tunnelState.inspectedElement = null
            tunnelState.inspectNotice = ""
            tunnelState.currentLocalUrl = tunnel.initialUrl
            tunnelState.routeInput = tunnel.initialPath
            hostState.webViewRef?.loadUrl(tunnel.initialUrl)
        }
    }

    BackHandler(enabled = true) {
        when {
            tunnelState.capturedBitmap != null -> if (!annotationSending) dismissAnnotation()
            tunnelState.inspectMode -> {
                tunnelState.inspectMode = false
                tunnelState.inspectedElement = null
                tunnelState.inspectNotice = ""
            }
            tunnelState.showRouteBar -> {
                tunnelState.showRouteBar = false
                tunnelState.routeError = ""
            }
            hostState.webViewRef?.canGoBack() == true -> hostState.webViewRef?.goBack()
            else -> onBackToChat()
        }
    }

    val activeAnnotateBitmap = tunnelState.capturedBitmap
    val remoteDisplayUrl = activeTunnel?.let { tunnel ->
        rewritePreviewUrlToRemote(tunnelState.currentLocalUrl, tunnel.localPort, tunnel.target)
    }.orEmpty()
    val compactHeaderPath = activeTunnel?.let { tunnel ->
        formatCompactPreviewPath(remoteDisplayUrl, tunnel.target)
    }.orEmpty()
    val studioDesc = tr("Preview studio", "Bản xem trước")

    Box(Modifier.fillMaxSize()) {
        Column(
            Modifier.fillMaxSize().background(palette.base).semantics { contentDescription = studioDesc },
        ) {
            PreviewStudioHeaderBar(
                activeTunnel = activeTunnel,
                compactHeaderPath = compactHeaderPath,
                codeUpdated = codeUpdated,
                onBack = onBackToChat,
                onToggleRouteBar = {
                    val nextOpen = !tunnelState.showRouteBar
                    tunnelState.showRouteBar = nextOpen
                    tunnelState.routeError = ""
                    if (nextOpen && activeTunnel != null) {
                        tunnelState.inspectMode = false
                        tunnelState.routeInput = runCatching {
                            val u = java.net.URI(tunnelState.currentLocalUrl)
                            val p = u.rawPath.orEmpty().ifBlank { "/" }
                            val q = u.rawQuery?.takeIf { it.isNotEmpty() }?.let { "?$it" }.orEmpty()
                            val f = u.rawFragment?.takeIf { it.isNotEmpty() }?.let { "#$it" }.orEmpty()
                            "$p$q$f"
                        }.getOrDefault("/")
                    }
                },
                onReload = {
                    onMarkReloaded()
                    triggerFreshReload()
                },
                onOpenTargets = {
                    showTargetSheet = true
                    if (connected) onRefreshTargets()
                },
            )

            if (tunnelState.showRouteBar && activeTunnel != null) {
                PreviewStudioRouteBar(
                    canGoBack = tunnelState.canGoBack,
                    canGoForward = tunnelState.canGoForward,
                    routeInput = tunnelState.routeInput,
                    routeError = tunnelState.routeError,
                    onGoBack = {
                        if (hostState.webViewRef?.canGoBack() == true) {
                            tunnelState.inspectedElement = null
                            hostState.webViewRef?.goBack()
                        }
                    },
                    onGoForward = {
                        if (hostState.webViewRef?.canGoForward() == true) {
                            tunnelState.inspectedElement = null
                            hostState.webViewRef?.goForward()
                        }
                    },
                    onRouteInputChange = {
                        tunnelState.routeInput = it
                        if (tunnelState.routeError.isNotEmpty()) tunnelState.routeError = ""
                    },
                    onSubmitRoute = ::navigateRouteInput,
                )
            }

            PreviewStudioStatusBanners(
                activeTunnel = activeTunnel,
                loadProgress = tunnelState.loadProgress,
                tunnelConnecting = tunnelConnecting,
                codeUpdated = codeUpdated,
                blockedNotice = tunnelState.blockedNotice,
                pageError = tunnelState.pageError,
                targetsError = targetsError,
                showTargetSheet = showTargetSheet,
                consoleErrorCount = tunnelState.consoleErrors.size,
                networkErrorCount = tunnelState.networkErrors.size,
                onReloadUpdated = {
                    onMarkReloaded()
                    triggerFreshReload()
                },
                onDismissCodeUpdated = onMarkReloaded,
                onDismissBlockedNotice = { tunnelState.blockedNotice = "" },
                onRetryPage = { triggerFreshReload() },
                onOpenTargets = {
                    showTargetSheet = true
                    if (connected) onRefreshTargets()
                },
                onOpenIssues = { tunnelState.showIssuesDialog = true },
            )

            Box(
                Modifier
                    .weight(1f)
                    .fillMaxWidth()
                    .clipToBounds()
                    .background(palette.crust)
                    .onSizeChanged { hostState.webViewportSize = it },
            ) {
                when {
                    tunnelConnecting || (targetsLoading && activeTunnel == null) -> {
                        PreviewStudioConnectingCard(tunnelConnecting = tunnelConnecting)
                    }
                    tunnelError.isNotBlank() -> {
                        PreviewStudioTunnelErrorCard(
                            tunnelError = tunnelError,
                            onChooseServer = {
                                showTargetSheet = true
                                if (connected) onRefreshTargets()
                            },
                            onBackToChat = onBackToChat,
                        )
                    }
                    activeTunnel == null -> {
                        PreviewStudioEmptyCard(
                            connected = connected,
                            canAskAgentToStart = canAskAgentToStart,
                            startAppError = tunnelState.startAppError,
                            onAskAgentToStart = {
                                val sent = onAskAgentToStartApp()
                                tunnelState.startAppError = if (sent) {
                                    ""
                                } else {
                                    sessionError.ifBlank {
                                        trNow(
                                            "Resolve pending session settings or model selection in Chat before starting the app.",
                                            "Hãy hoàn tất cài đặt phiên hoặc chọn mô hình trong Chat trước khi khởi chạy ứng dụng.",
                                        )
                                    }
                                }
                            },
                            onChooseServer = {
                                showTargetSheet = true
                                if (connected) onRefreshTargets()
                            },
                        )
                    }
                    else -> {
                        PreviewStudioWebViewSurface(
                            activeTunnel = activeTunnel,
                            tunnelState = tunnelState,
                            hostState = hostState,
                            viewportPreset = viewportPreset,
                        )
                        // Tap-to-Inspect hit layer (hidden during PixelCopy capture so screenshots stay clean).
                        if (tunnelState.inspectMode && activeAnnotateBitmap == null && !tunnelState.capturing) {
                            PreviewElementInspectOverlay(
                                activePort = activeTunnel.localPort,
                                viewportPreset = viewportPreset,
                                workspace = workspace,
                                connected = connected,
                                tunnelState = tunnelState,
                                hostState = hostState,
                                annotationSending = annotationSending,
                                onAnnotateElement = { el -> startCapture(el) },
                            )
                        }
                    }
                }
            }

            PreviewStudioBottomBar(
                viewportPreset = viewportPreset,
                tunnelActive = activeTunnel != null,
                tunnelConnecting = tunnelConnecting,
                connected = connected,
                inspectMode = tunnelState.inspectMode,
                capturing = tunnelState.capturing,
                annotationSending = annotationSending,
                onSelectViewport = { viewportPreset = it },
                onToggleInspect = {
                    val next = !tunnelState.inspectMode
                    tunnelState.inspectMode = next
                    if (next) {
                        tunnelState.showRouteBar = false
                        tunnelState.routeError = ""
                    } else {
                        tunnelState.inspectedElement = null
                        tunnelState.inspectNotice = ""
                    }
                },
                onAnnotate = { startCapture(tunnelState.inspectedElement) },
            )
        }

        if (activeAnnotateBitmap != null) {
            PreviewAnnotationOverlay(
                bitmap = activeAnnotateBitmap,
                workspace = workspace,
                inspectedElement = tunnelState.capturedInspectedElement,
                consoleErrors = tunnelState.consoleErrors,
                networkErrors = tunnelState.networkErrors,
                connected = connected,
                sending = annotationSending,
                error = annotationError,
                onCancel = ::dismissAnnotation,
                onSend = { strokes, comment, voiceTranscript, includedConsole, includedNetwork, attachedElement ->
                    onSendAnnotation(
                        PreviewAnnotationSubmission(
                            bitmap = activeAnnotateBitmap,
                            strokes = strokes,
                            viewport = tunnelState.capturedViewport,
                            pageUrl = tunnelState.capturedPageUrl,
                            comment = comment,
                            voiceTranscript = voiceTranscript,
                            consoleErrors = includedConsole,
                            networkErrors = includedNetwork,
                            inspectedElement = attachedElement,
                        ),
                    )
                },
            )
        }
    }

    if (showTargetSheet) {
        PreviewTargetSheet(
            targets = targets,
            activeTargetId = activeTunnel?.target?.id.orEmpty(),
            loading = targetsLoading,
            error = targetsError,
            connected = connected,
            hasActiveTunnel = activeTunnel != null,
            onRefresh = onRefreshTargets,
            onSelectTarget = { target ->
                showTargetSheet = false
                onSelectTarget(target)
            },
            onRegisterPort = { port, label ->
                showTargetSheet = false
                onRegisterPort(port, label)
            },
            onUnregisterTarget = onUnregisterTarget,
            onDisconnectTunnel = {
                showTargetSheet = false
                onCloseTunnel()
            },
            onDismiss = { showTargetSheet = false },
        )
    }

    if (tunnelState.showIssuesDialog) {
        PreviewIssuesDialog(
            consoleErrors = tunnelState.consoleErrors,
            networkErrors = tunnelState.networkErrors,
            onClear = {
                tunnelState.consoleErrors = emptyList()
                tunnelState.networkErrors = emptyList()
                tunnelState.showIssuesDialog = false
            },
            onDismiss = { tunnelState.showIssuesDialog = false },
        )
    }
}
