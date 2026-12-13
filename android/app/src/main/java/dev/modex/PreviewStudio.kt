package dev.modex

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Canvas as AndroidCanvas
import android.graphics.Rect as AndroidRect
import android.os.Handler
import android.os.Looper
import android.speech.RecognizerIntent
import android.view.PixelCopy
import android.view.View
import android.view.ViewGroup
import android.webkit.ConsoleMessage
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.compose.BackHandler
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectDragGestures
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.clipToBounds
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.ContentScale
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import java.io.ByteArrayInputStream
import kotlin.math.min

private const val DESKTOP_PREVIEW_USER_AGENT =
    "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}

private fun captureWebViewBitmap(webView: WebView, onCaptured: (Bitmap?) -> Unit) {
    val width = webView.width
    val height = webView.height
    if (width <= 0 || height <= 0) {
        onCaptured(null)
        return
    }
    fun fallbackDraw(): Bitmap? = runCatching {
        Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888).also { bmp ->
            val canvas = AndroidCanvas(bmp)
            webView.draw(canvas)
        }
    }.getOrNull()

    val window = webView.context.findActivity()?.window
    if (window == null || !webView.isAttachedToWindow) {
        onCaptured(fallbackDraw())
        return
    }
    val location = IntArray(2)
    webView.getLocationInWindow(location)
    val rect = AndroidRect(location[0], location[1], location[0] + width, location[1] + height)
    val bitmap = runCatching { Bitmap.createBitmap(width, height, Bitmap.Config.ARGB_8888) }.getOrNull()
    if (bitmap == null) {
        onCaptured(null)
        return
    }
    try {
        PixelCopy.request(
            window,
            rect,
            bitmap,
            { result ->
                if (result == PixelCopy.SUCCESS) {
                    onCaptured(bitmap)
                } else {
                    bitmap.recycle()
                    onCaptured(fallbackDraw())
                }
            },
            Handler(Looper.getMainLooper()),
        )
    } catch (_: Exception) {
        bitmap.recycle()
        onCaptured(fallbackDraw())
    }
}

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

private fun formatIssuesSummary(
    consoleCount: Int,
    networkCount: Int,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when {
    consoleCount > 0 && networkCount > 0 -> trNow(
        "${consoleCount + networkCount} issues ($consoleCount console · $networkCount network)",
        "${consoleCount + networkCount} sự cố ($consoleCount console · $networkCount mạng)",
        lang,
    )
    consoleCount > 0 -> trNow(
        "$consoleCount console ${if (consoleCount == 1) "error" else "errors"}",
        "$consoleCount lỗi console",
        lang,
    )
    networkCount > 0 -> trNow(
        "$networkCount network ${if (networkCount == 1) "error" else "errors"}",
        "$networkCount lỗi mạng",
        lang,
    )
    else -> ""
}

private fun formatIssuesChipLabel(
    consoleCount: Int,
    networkCount: Int,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when {
    consoleCount > 0 && networkCount > 0 -> trNow(
        "+ ${consoleCount + networkCount} issues",
        "+ ${consoleCount + networkCount} sự cố",
        lang,
    )
    consoleCount > 0 -> trNow(
        "+ $consoleCount console ${if (consoleCount == 1) "error" else "errors"}",
        "+ $consoleCount lỗi console",
        lang,
    )
    networkCount > 0 -> trNow(
        "+ $networkCount network ${if (networkCount == 1) "error" else "errors"}",
        "+ $networkCount lỗi mạng",
        lang,
    )
    else -> ""
}

@OptIn(ExperimentalLayoutApi::class)
@SuppressLint("SetJavaScriptEnabled")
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
    val lang = LocalAppLanguage.current
    val tunnelPortKey = activeTunnel?.localPort
    var showTargetSheet by remember { mutableStateOf(false) }
    var viewportPreset by remember { mutableStateOf(PreviewViewportPreset.MOBILE) }
    var currentLocalUrl by remember(tunnelPortKey) { mutableStateOf(activeTunnel?.initialUrl.orEmpty()) }
    var loadProgress by remember(tunnelPortKey) { mutableIntStateOf(0) }
    var pageCommitted by remember(tunnelPortKey) { mutableStateOf(false) }
    var pageTimedOut by remember(tunnelPortKey) { mutableStateOf(false) }
    var loadAttemptGen by remember(tunnelPortKey) { mutableIntStateOf(0) }
    var webViewRecreateNonce by remember(tunnelPortKey) { mutableIntStateOf(0) }
    var consecutiveRenderCrashes by remember(tunnelPortKey) { mutableIntStateOf(0) }
    var pageError by remember(tunnelPortKey) { mutableStateOf("") }
    var blockedNotice by remember(tunnelPortKey) { mutableStateOf("") }
    var consoleErrors by remember(tunnelPortKey) { mutableStateOf(emptyList<PreviewConsoleError>()) }
    var networkErrors by remember(tunnelPortKey) { mutableStateOf(emptyList<PreviewNetworkError>()) }
    var showIssuesDialog by remember(tunnelPortKey) { mutableStateOf(false) }
    var showRouteBar by remember(tunnelPortKey) { mutableStateOf(false) }
    var routeInput by remember(tunnelPortKey) { mutableStateOf(activeTunnel?.initialPath ?: "/") }
    var routeError by remember(tunnelPortKey) { mutableStateOf("") }
    var canGoBack by remember(tunnelPortKey) { mutableStateOf(false) }
    var canGoForward by remember(tunnelPortKey) { mutableStateOf(false) }
    var inspectMode by remember(tunnelPortKey) { mutableStateOf(false) }
    var inspectedElement by remember(tunnelPortKey) { mutableStateOf<PreviewInspectedElement?>(null) }
    var inspectNotice by remember(tunnelPortKey) { mutableStateOf("") }
    var webViewportSize by remember { mutableStateOf(IntSize.Zero) }
    var webViewRef by remember { mutableStateOf<WebView?>(null) }
    var defaultUserAgent by remember { mutableStateOf("") }
    var capturing by remember(tunnelPortKey) { mutableStateOf(false) }
    var captureGen by remember(tunnelPortKey) { mutableIntStateOf(0) }
    var capturedBitmap by remember(tunnelPortKey) { mutableStateOf<Bitmap?>(null) }
    var capturedPageUrl by remember(tunnelPortKey) { mutableStateOf("") }
    var capturedViewport by remember(tunnelPortKey) { mutableStateOf("") }
    var capturedInspectedElement by remember(tunnelPortKey) { mutableStateOf<PreviewInspectedElement?>(null) }
    var lastHandledNavNonce by remember(tunnelPortKey) { mutableIntStateOf(activeTunnel?.navigationNonce ?: 0) }
    var startAppError by remember(tunnelPortKey) { mutableStateOf("") }
    var paneDisposed by remember { mutableStateOf(false) }
    val latestTunnelPortKey by rememberUpdatedState(tunnelPortKey)

    fun dismissAnnotation() {
        if (annotationSending) return
        capturedBitmap = null
        capturedInspectedElement = null
        onClearAnnotationError()
    }

    fun startCapture(elementToAttach: PreviewInspectedElement?) {
        val view = webViewRef ?: return
        val tunnel = activeTunnel ?: return
        if (capturing) return
        val expectedPort = tunnel.localPort
        val gen = ++captureGen
        capturing = true
        capturedPageUrl = rewritePreviewUrlToRemote(currentLocalUrl, tunnel.localPort, tunnel.target)
        capturedViewport = formatPreviewViewportTag(
            viewWidthPx = view.width,
            viewHeightPx = view.height,
            density = view.resources.displayMetrics.density,
            preset = viewportPreset,
        )
        capturedInspectedElement = elementToAttach
        // Wait for Compose to hide any active Inspect overlay before PixelCopy snapshots the window.
        view.postOnAnimation {
            if (paneDisposed || latestTunnelPortKey != expectedPort || captureGen != gen) return@postOnAnimation
            view.post {
                if (paneDisposed || latestTunnelPortKey != expectedPort || captureGen != gen) return@post
                captureWebViewBitmap(view) { bmp ->
                    if (paneDisposed || latestTunnelPortKey != expectedPort || captureGen != gen) {
                        bmp?.recycle()
                        return@captureWebViewBitmap
                    }
                    capturing = false
                    if (bmp != null) {
                        inspectMode = false
                        capturedBitmap = bmp
                        onClearAnnotationError()
                    } else {
                        capturedInspectedElement = null
                        pageError = trNow(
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
        val targetUrl = normalizePreviewRouteInput(routeInput, tunnel.localPort)
        if (targetUrl == null) {
            routeError = trNow(
                "Enter a local route like /checkout or /login.",
                "Nhập đường dẫn cục bộ như /checkout hoặc /login.",
            )
            return
        }
        routeError = ""
        pageError = ""
        blockedNotice = ""
        inspectedElement = null
        inspectNotice = ""
        webViewRef?.loadUrl(targetUrl)
    }

    fun triggerFreshReload() {
        pageError = ""
        pageTimedOut = false
        blockedNotice = ""
        inspectedElement = null
        inspectNotice = ""
        pageCommitted = false
        consecutiveRenderCrashes = 0
        loadProgress = 0
        loadAttemptGen++
        val view = webViewRef
        if (view != null) {
            reloadFreshPreview(view)
        } else {
            webViewRecreateNonce++
        }
    }

    LaunchedEffect(tunnelPortKey, loadAttemptGen, pageCommitted, pageError, tunnelConnecting) {
        val tunnel = activeTunnel ?: return@LaunchedEffect
        if (pageCommitted || pageError.isNotBlank() || tunnelConnecting) return@LaunchedEffect
        kotlinx.coroutines.delay(12_000L)
        if (!pageCommitted && pageError.isBlank()) {
            pageTimedOut = true
            pageError = trNow(
                "Preview on ${tunnel.target.shortPort} did not respond in time. Tap Retry or choose another server.",
                "Bản xem trước trên ${tunnel.target.shortPort} không phản hồi kịp. Chạm Thử lại hoặc chọn máy chủ khác.",
            )
        }
    }

    DisposableEffect(Unit) {
        onDispose {
            paneDisposed = true
            capturedBitmap = null
            capturedInspectedElement = null
        }
    }

    LaunchedEffect(activeTunnel?.localPort, activeTunnel?.navigationNonce) {
        val tunnel = activeTunnel ?: return@LaunchedEffect
        if (tunnel.navigationNonce > lastHandledNavNonce) {
            lastHandledNavNonce = tunnel.navigationNonce
            pageError = ""
            blockedNotice = ""
            inspectedElement = null
            inspectNotice = ""
            currentLocalUrl = tunnel.initialUrl
            routeInput = tunnel.initialPath
            webViewRef?.loadUrl(tunnel.initialUrl)
        }
    }

    BackHandler(enabled = true) {
        when {
            capturedBitmap != null -> if (!annotationSending) dismissAnnotation()
            inspectMode -> {
                inspectMode = false
                inspectedElement = null
                inspectNotice = ""
            }
            showRouteBar -> {
                showRouteBar = false
                routeError = ""
            }
            webViewRef?.canGoBack() == true -> webViewRef?.goBack()
            else -> onBackToChat()
        }
    }

    val activeAnnotateBitmap = capturedBitmap
    val latestViewportPreset by rememberUpdatedState(viewportPreset)
    val remoteDisplayUrl = activeTunnel?.let { tunnel ->
        rewritePreviewUrlToRemote(currentLocalUrl, tunnel.localPort, tunnel.target)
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
                val nextOpen = !showRouteBar
                showRouteBar = nextOpen
                routeError = ""
                if (nextOpen && activeTunnel != null) {
                    inspectMode = false
                    routeInput = runCatching {
                        val u = java.net.URI(currentLocalUrl)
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

        if (showRouteBar && activeTunnel != null) {
            PreviewStudioRouteBar(
                canGoBack = canGoBack,
                canGoForward = canGoForward,
                routeInput = routeInput,
                routeError = routeError,
                onGoBack = {
                    if (webViewRef?.canGoBack() == true) {
                        inspectedElement = null
                        webViewRef?.goBack()
                    }
                },
                onGoForward = {
                    if (webViewRef?.canGoForward() == true) {
                        inspectedElement = null
                        webViewRef?.goForward()
                    }
                },
                onRouteInputChange = {
                    routeInput = it
                    if (routeError.isNotEmpty()) routeError = ""
                },
                onSubmitRoute = ::navigateRouteInput,
            )
        }

        PreviewStudioStatusBanners(
            activeTunnel = activeTunnel,
            loadProgress = loadProgress,
            tunnelConnecting = tunnelConnecting,
            codeUpdated = codeUpdated,
            blockedNotice = blockedNotice,
            pageError = pageError,
            targetsError = targetsError,
            showTargetSheet = showTargetSheet,
            consoleErrorCount = consoleErrors.size,
            networkErrorCount = networkErrors.size,
            onReloadUpdated = {
                onMarkReloaded()
                triggerFreshReload()
            },
            onDismissCodeUpdated = onMarkReloaded,
            onDismissBlockedNotice = { blockedNotice = "" },
            onRetryPage = { triggerFreshReload() },
            onOpenTargets = {
                showTargetSheet = true
                if (connected) onRefreshTargets()
            },
            onOpenIssues = { showIssuesDialog = true },
        )

        Box(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .clipToBounds()
                .background(palette.crust)
                .onSizeChanged { webViewportSize = it },
        ) {
            when {
                tunnelConnecting || (targetsLoading && activeTunnel == null) -> {
                    Column(
                        Modifier.align(Alignment.Center).padding(24.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        CircularProgressIndicator(color = palette.accent, strokeWidth = 2.5.dp)
                        Text(
                            if (tunnelConnecting) tr("Opening encrypted preview tunnel…", "Đang mở đường hầm xem trước mã hóa…")
                            else tr("Checking local preview servers…", "Đang kiểm tra máy chủ xem trước cục bộ…"),
                            style = MaterialTheme.typography.bodyMedium,
                            color = palette.subtext,
                        )
                    }
                }
                tunnelError.isNotBlank() -> {
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(12.dp),
                        border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.5f)),
                        modifier = Modifier.align(Alignment.Center).padding(20.dp).fillMaxWidth(),
                    ) {
                        Column(
                            Modifier.padding(16.dp),
                            verticalArrangement = Arrangement.spacedBy(12.dp),
                        ) {
                            Text(tr("Preview tunnel error", "Lỗi đường hầm xem trước"), style = MaterialTheme.typography.titleSmall, color = palette.danger)
                            Text(tunnelError, style = MaterialTheme.typography.bodySmall, color = palette.text)
                            FlowRow(
                                Modifier.fillMaxWidth(),
                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalArrangement = Arrangement.spacedBy(8.dp),
                            ) {
                                Button(
                                    onClick = {
                                        showTargetSheet = true
                                        if (connected) onRefreshTargets()
                                    },
                                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 10.dp),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Choose server", "Chọn máy chủ"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                                OutlinedButton(
                                    onClick = onBackToChat,
                                    contentPadding = PaddingValues(horizontal = 14.dp, vertical = 10.dp),
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text(tr("Back to chat", "Quay lại chat"), maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
                                }
                            }
                        }
                    }
                }
                activeTunnel == null -> {
                    val askStartAppDesc = tr("Ask agent to start app", "Nhờ agent khởi chạy ứng dụng")
                    Surface(
                        color = palette.mantle,
                        shape = RoundedCornerShape(12.dp),
                        border = BorderStroke(0.5.dp, palette.hairline),
                        modifier = Modifier.align(Alignment.Center).padding(20.dp).fillMaxWidth(),
                    ) {
                        Column(
                            Modifier.padding(18.dp),
                            verticalArrangement = Arrangement.spacedBy(10.dp),
                        ) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(10.dp),
                            ) {
                                ChatGlyph(ChatIcon.Preview, color = palette.accent, glyphSize = 22.dp)
                                Text(
                                    tr("No live app running yet", "Chưa có ứng dụng nào đang chạy"),
                                    style = MaterialTheme.typography.titleSmall,
                                    color = palette.text,
                                )
                            }
                            Text(
                                tr(
                                    "Ask your agent to start this project's dev server, or choose an existing localhost server. Traffic stays inside your encrypted SSH tunnel.",
                                    "Nhờ agent khởi chạy dev server của dự án này, hoặc chọn máy chủ localhost đang chạy. Lưu lượng được giữ trong đường hầm SSH mã hóa.",
                                ),
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                            if (startAppError.isNotBlank()) {
                                Text(
                                    startAppError,
                                    style = MaterialTheme.typography.bodySmall,
                                    color = palette.danger,
                                )
                            }
                            Button(
                                onClick = {
                                    val sent = onAskAgentToStartApp()
                                    startAppError = if (sent) {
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
                                enabled = connected && canAskAgentToStart,
                                modifier = Modifier
                                    .fillMaxWidth()
                                    .heightIn(min = 48.dp)
                                    .semantics { contentDescription = askStartAppDesc },
                            ) {
                                Text(tr("Ask agent to start app", "Nhờ agent khởi chạy ứng dụng"))
                            }
                            OutlinedButton(
                                onClick = {
                                    showTargetSheet = true
                                    if (connected) onRefreshTargets()
                                },
                                enabled = connected,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Text(tr("Choose server / port", "Chọn máy chủ / cổng"))
                            }
                        }
                    }
                }
                else -> {
                    val activePort = activeTunnel.localPort
                    val initialUrl = activeTunnel.initialUrl
                    val crustArgb = palette.crust.toArgb()
                    key(activePort, webViewRecreateNonce) {
                        val holder = remember(activePort, webViewRecreateNonce) { arrayOfNulls<WebView>(1) }
                        var appliedPreset by remember(activePort, webViewRecreateNonce) { mutableStateOf(viewportPreset) }
                        DisposableEffect(activePort, webViewRecreateNonce) {
                            onDispose {
                                val view = holder[0]
                                holder[0] = null
                                if (webViewRef === view) webViewRef = null
                                view?.apply {
                                    stopLoading()
                                    loadUrl("about:blank")
                                    clearHistory()
                                    removeAllViews()
                                    destroy()
                                }
                            }
                        }
                        AndroidView(
                            modifier = Modifier.fillMaxSize(),
                            factory = { ctx ->
                                WebView(ctx).apply {
                                    setBackgroundColor(crustArgb)
                                    defaultUserAgent = settings.userAgentString
                                    settings.javaScriptEnabled = true
                                    settings.domStorageEnabled = true
                                    settings.allowFileAccess = false
                                    settings.allowContentAccess = false
                                    settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                                    settings.setSupportMultipleWindows(false)
                                    settings.safeBrowsingEnabled = true
                                    settings.builtInZoomControls = true
                                    settings.displayZoomControls = false
                                    settings.cacheMode = WebSettings.LOAD_NO_CACHE
                                    applyViewportPreset(this, viewportPreset, defaultUserAgent)

                                    webViewClient = object : WebViewClient() {
                                        override fun shouldOverrideUrlLoading(
                                            view: WebView?,
                                            request: WebResourceRequest?,
                                        ): Boolean {
                                            val targetUrl = request?.url?.toString()
                                            if (isAllowedPreviewNavigation(targetUrl, activePort)) {
                                                blockedNotice = ""
                                                return false
                                            }
                                            blockedNotice = formatBlockedNavigationNotice(targetUrl, lang)
                                            return true
                                        }

                                        override fun shouldInterceptRequest(
                                            view: WebView?,
                                            request: WebResourceRequest?,
                                        ): WebResourceResponse? {
                                            val url = request?.url?.toString()
                                            if (!isAllowedPreviewSubresource(url, request?.isForMainFrame == true, activePort)) {
                                                return WebResourceResponse(
                                                    "text/plain",
                                                    "utf-8",
                                                    403,
                                                    "Forbidden",
                                                    emptyMap(),
                                                    ByteArrayInputStream(ByteArray(0)),
                                                )
                                            }
                                            return super.shouldInterceptRequest(view, request)
                                        }

                                        override fun onPageStarted(view: WebView?, url: String?, favicon: Bitmap?) {
                                            if (url != null && isAllowedPreviewNavigation(url, activePort)) {
                                                currentLocalUrl = url
                                            }
                                            pageError = ""
                                            pageTimedOut = false
                                            inspectedElement = null
                                            inspectNotice = ""
                                            if (!pageCommitted) loadAttemptGen++
                                            canGoBack = view?.canGoBack() == true
                                            canGoForward = view?.canGoForward() == true
                                        }

                                        override fun doUpdateVisitedHistory(view: WebView?, url: String?, isReload: Boolean) {
                                            if (url != null && isAllowedPreviewNavigation(url, activePort)) {
                                                currentLocalUrl = url
                                            }
                                            canGoBack = view?.canGoBack() == true
                                            canGoForward = view?.canGoForward() == true
                                        }

                                        override fun onPageCommitVisible(view: WebView?, url: String?) {
                                            if (isAllowedPreviewNavigation(url, activePort)) {
                                                pageCommitted = true
                                                consecutiveRenderCrashes = 0
                                                if (pageTimedOut) {
                                                    pageTimedOut = false
                                                    pageError = ""
                                                }
                                            }
                                            if (latestViewportPreset == PreviewViewportPreset.DESKTOP &&
                                                view != null &&
                                                isAllowedPreviewNavigation(url, activePort)
                                            ) {
                                                val widthPx = if (view.width > 0) view.width else view.resources.displayMetrics.widthPixels
                                                val scale = computeDesktopInitialScale(widthPx, view.resources.displayMetrics.density)
                                                view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                            }
                                        }

                                        override fun onPageFinished(view: WebView?, url: String?) {
                                            if (url != null && isAllowedPreviewNavigation(url, activePort)) {
                                                currentLocalUrl = url
                                                pageCommitted = true
                                                consecutiveRenderCrashes = 0
                                                if (pageTimedOut) {
                                                    pageTimedOut = false
                                                    pageError = ""
                                                }
                                                if (latestViewportPreset == PreviewViewportPreset.DESKTOP && view != null) {
                                                    val widthPx = if (view.width > 0) view.width else view.resources.displayMetrics.widthPixels
                                                    val scale = computeDesktopInitialScale(widthPx, view.resources.displayMetrics.density)
                                                    view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                                }
                                            }
                                            canGoBack = view?.canGoBack() == true
                                            canGoForward = view?.canGoForward() == true
                                            loadProgress = 100
                                        }

                                        override fun onReceivedHttpError(
                                            view: WebView?,
                                            request: WebResourceRequest?,
                                            errorResponse: WebResourceResponse?,
                                        ) {
                                            val status = errorResponse?.statusCode ?: return
                                            if (status < 400) return
                                            networkErrors = appendNetworkError(
                                                existing = networkErrors,
                                                method = request?.method.orEmpty(),
                                                rawUrl = request?.url?.toString(),
                                                activeLocalPort = activePort,
                                                statusCode = status,
                                                reason = errorResponse.reasonPhrase.orEmpty(),
                                            )
                                        }

                                        override fun onReceivedError(
                                            view: WebView?,
                                            request: WebResourceRequest?,
                                            error: WebResourceError?,
                                        ) {
                                            val desc = error?.description?.toString().orEmpty()
                                            if (request?.isForMainFrame == true) {
                                                pageTimedOut = false
                                                pageCommitted = true
                                                pageError = if (desc.isNotBlank()) {
                                                    trNow(
                                                        "Could not load preview ($desc). Check that the dev server is running on ${activeTunnel.target.shortPort}.",
                                                        "Không thể tải bản xem trước ($desc). Kiểm tra xem dev server có đang chạy trên ${activeTunnel.target.shortPort} không.",
                                                    )
                                                } else {
                                                    trNow(
                                                        "Could not load preview on ${activeTunnel.target.shortPort}.",
                                                        "Không thể tải bản xem trước trên ${activeTunnel.target.shortPort}.",
                                                    )
                                                }
                                            } else if (request != null) {
                                                networkErrors = appendNetworkError(
                                                    existing = networkErrors,
                                                    method = request.method.orEmpty(),
                                                    rawUrl = request.url?.toString(),
                                                    activeLocalPort = activePort,
                                                    statusCode = 0,
                                                    reason = desc,
                                                )
                                            }
                                        }

                                        override fun onRenderProcessGone(
                                            view: WebView?,
                                            detail: RenderProcessGoneDetail?,
                                        ): Boolean {
                                            if (view != null && holder[0] === view) {
                                                holder[0] = null
                                                if (webViewRef === view) webViewRef = null
                                                (view.parent as? ViewGroup)?.removeView(view)
                                                view.destroy()
                                            }
                                            captureGen++
                                            capturing = false
                                            inspectMode = false
                                            inspectedElement = null
                                            inspectNotice = ""
                                            canGoBack = false
                                            canGoForward = false
                                            pageTimedOut = false
                                            loadProgress = 0
                                            consecutiveRenderCrashes++
                                            if (consecutiveRenderCrashes <= 2) {
                                                pageCommitted = false
                                                pageError = ""
                                                loadAttemptGen++
                                                webViewRecreateNonce++
                                            } else {
                                                pageCommitted = true
                                                pageError = trNow(
                                                    "Preview renderer crashed repeatedly on ${activeTunnel.target.shortPort}. Tap Retry or choose another server.",
                                                    "Trình hiển thị bản xem trước liên tục gặp lỗi trên ${activeTunnel.target.shortPort}. Chạm Thử lại hoặc chọn máy chủ khác.",
                                                )
                                            }
                                            return true
                                        }
                                    }

                                    webChromeClient = object : WebChromeClient() {
                                        override fun onProgressChanged(view: WebView?, newProgress: Int) {
                                            loadProgress = newProgress
                                        }

                                        override fun onConsoleMessage(consoleMessage: ConsoleMessage?): Boolean {
                                            if (consoleMessage?.messageLevel() == ConsoleMessage.MessageLevel.ERROR) {
                                                consoleErrors = appendConsoleError(
                                                    existing = consoleErrors,
                                                    message = consoleMessage.message().orEmpty(),
                                                    source = consoleMessage.sourceId().orEmpty(),
                                                    line = consoleMessage.lineNumber(),
                                                )
                                            }
                                            return false
                                        }
                                    }

                                    holder[0] = this
                                    webViewRef = this
                                    loadUrl(initialUrl)
                                }
                            },
                            update = { view ->
                                val desiredVisibility = if (activeAnnotateBitmap != null) View.INVISIBLE else View.VISIBLE
                                if (view.visibility != desiredVisibility) {
                                    view.visibility = desiredVisibility
                                }
                                if (appliedPreset != viewportPreset) {
                                    appliedPreset = viewportPreset
                                    inspectedElement = null
                                    inspectNotice = ""
                                    applyViewportPreset(view, viewportPreset, defaultUserAgent)
                                    view.reload()
                                }
                            },
                        )
                    }

                    if (!pageCommitted && pageError.isBlank() && activeAnnotateBitmap == null) {
                        val loadingPreviewDesc = tr("Loading preview", "Đang tải bản xem trước")
                        Box(
                            Modifier
                                .fillMaxSize()
                                .background(palette.crust)
                                .semantics { contentDescription = loadingPreviewDesc },
                            contentAlignment = Alignment.Center,
                        ) {
                            Column(
                                horizontalAlignment = Alignment.CenterHorizontally,
                                verticalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                CircularProgressIndicator(color = palette.accent, strokeWidth = 2.5.dp)
                                Text(
                                    tr("Loading preview…", "Đang tải bản xem trước…"),
                                    style = MaterialTheme.typography.bodyMedium,
                                    color = palette.subtext,
                                )
                            }
                        }
                    }

                    // Tap-to-Inspect hit layer (hidden during PixelCopy capture so screenshots stay clean).
                    if (inspectMode && activeAnnotateBitmap == null && !capturing) {
                        val latestViewportSize by rememberUpdatedState(webViewportSize)
                        val inspectOverlayDesc = tr("Element inspect overlay", "Lớp soi phần tử")
                        Box(
                            Modifier
                                .fillMaxSize()
                                .pointerInput(activePort, viewportPreset) {
                                    detectTapGestures { offset ->
                                        val view = webViewRef ?: return@detectTapGestures
                                        val sz = latestViewportSize
                                        if (sz.width <= 0 || sz.height <= 0) return@detectTapGestures
                                        val nx = (offset.x / sz.width.toFloat()).coerceIn(0f, 1f)
                                        val ny = (offset.y / sz.height.toFloat()).coerceIn(0f, 1f)
                                        view.evaluateJavascript(buildElementInspectScript(nx, ny)) { raw ->
                                            if (paneDisposed) return@evaluateJavascript
                                            val parsed = parseInspectedElementJson(raw)
                                            if (parsed != null) {
                                                inspectedElement = parsed
                                                inspectNotice = ""
                                            } else {
                                                inspectedElement = null
                                                inspectNotice = trNow(
                                                    "No UI element found there. Tap directly on a component or control.",
                                                    "Không tìm thấy phần tử giao diện ở vị trí đó. Hãy chạm trực tiếp vào thành phần cần soi.",
                                                )
                                            }
                                        }
                                    }
                                }
                                .semantics { contentDescription = inspectOverlayDesc },
                        ) {
                            inspectedElement?.let { el ->
                                Canvas(Modifier.fillMaxSize()) {
                                    val bx = el.bounds.x * size.width
                                    val by = el.bounds.y * size.height
                                    val bw = el.bounds.w * size.width
                                    val bh = el.bounds.h * size.height
                                    val radius = CornerRadius(4.dp.toPx(), 4.dp.toPx())
                                    drawRoundRect(
                                        color = palette.accent.copy(alpha = 0.16f),
                                        topLeft = Offset(bx, by),
                                        size = Size(bw, bh),
                                        cornerRadius = radius,
                                    )
                                    drawRoundRect(
                                        color = palette.accent,
                                        topLeft = Offset(bx, by),
                                        size = Size(bw, bh),
                                        cornerRadius = radius,
                                        style = Stroke(width = 2.dp.toPx()),
                                    )
                                }
                            }

                            if (inspectedElement == null) {
                                Surface(
                                    color = palette.base.copy(alpha = 0.92f),
                                    shape = RoundedCornerShape(10.dp),
                                    border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f)),
                                    modifier = Modifier
                                        .align(Alignment.TopCenter)
                                        .padding(top = 10.dp, start = 12.dp, end = 12.dp),
                                ) {
                                    Text(
                                        inspectNotice.ifBlank { tr("Tap any element to inspect its component & source", "Chạm phần tử bất kỳ để xem thành phần và mã nguồn") },
                                        Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                                        style = MaterialTheme.typography.labelMedium,
                                        color = palette.text,
                                    )
                                }
                            } else {
                                val selectedEl = inspectedElement!!
                                val shortSource = shortenInspectSource(selectedEl.source, workspace)
                                val detailSubtitle = listOfNotNull(
                                    shortSource.takeIf { it.isNotEmpty() },
                                    selectedEl.selector.takeIf { it.isNotEmpty() && it != selectedEl.displayTitle },
                                ).joinToString(" · ")
                                val inspectedBarDesc = tr("Inspected element bar", "Thanh phần tử đang soi")
                                val annotateInspectedDesc = tr("Annotate inspected element", "Khoanh sửa phần tử đã soi")
                                Surface(
                                    color = palette.base.copy(alpha = 0.96f),
                                    shape = RoundedCornerShape(12.dp),
                                    border = BorderStroke(0.5.dp, palette.accent),
                                    modifier = Modifier
                                        .align(Alignment.BottomCenter)
                                        .fillMaxWidth()
                                        .padding(12.dp)
                                        .semantics { contentDescription = inspectedBarDesc },
                                ) {
                                    val fontScale = LocalDensity.current.fontScale
                                    BoxWithConstraints(Modifier.fillMaxWidth()) {
                                        val stackInspectActions = maxWidth < 380.dp || fontScale > 1.15f
                                        @Composable
                                        fun elementInfo(infoModifier: Modifier) {
                                            Column(infoModifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                                                Text(
                                                    selectedEl.displayTitle,
                                                    style = MaterialTheme.typography.labelLarge.copy(fontFamily = FontFamily.Monospace),
                                                    color = palette.accent,
                                                    maxLines = 1,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                                if (detailSubtitle.isNotEmpty()) {
                                                    Text(
                                                        detailSubtitle,
                                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                                        color = palette.subtext,
                                                        maxLines = 2,
                                                        overflow = TextOverflow.Ellipsis,
                                                    )
                                                }
                                            }
                                        }
                                        @Composable
                                        fun annotateElBtn(btnModifier: Modifier) {
                                            Button(
                                                onClick = { startCapture(selectedEl) },
                                                enabled = connected && !capturing && !annotationSending,
                                                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                                                modifier = btnModifier
                                                    .heightIn(min = 48.dp)
                                                    .semantics { contentDescription = annotateInspectedDesc },
                                            ) {
                                                Text(
                                                    tr("Annotate", "Khoanh sửa"),
                                                    maxLines = 1,
                                                    softWrap = false,
                                                    overflow = TextOverflow.Ellipsis,
                                                )
                                            }
                                        }
                                        @Composable
                                        fun clearElBtn() {
                                            IconButton(
                                                onClick = { inspectedElement = null },
                                                modifier = Modifier.size(48.dp),
                                            ) {
                                                ChatGlyph(
                                                    ChatIcon.Close,
                                                    description = tr("Clear inspected element", "Bỏ chọn phần tử đang soi"),
                                                    color = palette.subtext,
                                                    glyphSize = 18.dp,
                                                )
                                            }
                                        }
                                        if (stackInspectActions) {
                                            Column(
                                                Modifier.fillMaxWidth().padding(start = 12.dp, end = 6.dp, top = 6.dp, bottom = 10.dp),
                                                verticalArrangement = Arrangement.spacedBy(8.dp),
                                            ) {
                                                Row(
                                                    Modifier.fillMaxWidth(),
                                                    verticalAlignment = Alignment.CenterVertically,
                                                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                                                ) {
                                                    elementInfo(Modifier.weight(1f))
                                                    clearElBtn()
                                                }
                                                annotateElBtn(Modifier.fillMaxWidth().padding(end = 6.dp))
                                            }
                                        } else {
                                            Row(
                                                Modifier.fillMaxWidth().padding(start = 12.dp, end = 6.dp, top = 6.dp, bottom = 6.dp),
                                                verticalAlignment = Alignment.CenterVertically,
                                                horizontalArrangement = Arrangement.spacedBy(8.dp),
                                            ) {
                                                elementInfo(Modifier.weight(1f))
                                                annotateElBtn(Modifier)
                                                clearElBtn()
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

        PreviewStudioBottomBar(
            viewportPreset = viewportPreset,
            tunnelActive = activeTunnel != null,
            tunnelConnecting = tunnelConnecting,
            connected = connected,
            inspectMode = inspectMode,
            capturing = capturing,
            annotationSending = annotationSending,
            onSelectViewport = { viewportPreset = it },
            onToggleInspect = {
                val next = !inspectMode
                inspectMode = next
                if (next) {
                    showRouteBar = false
                    routeError = ""
                } else {
                    inspectedElement = null
                    inspectNotice = ""
                }
            },
            onAnnotate = { startCapture(inspectedElement) },
        )
    }

    if (activeAnnotateBitmap != null) {
        PreviewAnnotationOverlay(
            bitmap = activeAnnotateBitmap,
            pageUrl = capturedPageUrl,
            viewport = capturedViewport,
            workspace = workspace,
            inspectedElement = capturedInspectedElement,
            consoleErrors = consoleErrors,
            networkErrors = networkErrors,
            connected = connected,
            sending = annotationSending,
            error = annotationError,
            onCancel = ::dismissAnnotation,
            onSend = { strokes, comment, voiceTranscript, includedConsole, includedNetwork, attachedElement ->
                onSendAnnotation(
                    PreviewAnnotationSubmission(
                        bitmap = activeAnnotateBitmap,
                        strokes = strokes,
                        viewport = capturedViewport,
                        pageUrl = capturedPageUrl,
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

    if (showIssuesDialog) {
        PreviewIssuesDialog(
            consoleErrors = consoleErrors,
            networkErrors = networkErrors,
            onClear = {
                consoleErrors = emptyList()
                networkErrors = emptyList()
                showIssuesDialog = false
            },
            onDismiss = { showIssuesDialog = false },
        )
    }
}

@Composable
private fun PreviewStudioHeaderBar(
    activeTunnel: PreviewTunnel?,
    compactHeaderPath: String,
    codeUpdated: Boolean,
    onBack: () -> Unit,
    onToggleRouteBar: () -> Unit,
    onReload: () -> Unit,
    onOpenTargets: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val backToChatDesc = tr("Back to chat", "Quay lại cuộc trò chuyện")
    val toggleRouteBarDesc = tr("Toggle route bar", "Ẩn/hiện thanh đường dẫn")
    // Compact 56dp header matching ChatHeader & DESIGN.md.
    Row(
        Modifier
            .fillMaxWidth()
            .heightIn(min = 56.dp)
            .padding(horizontal = 8.dp, vertical = 4.dp),
        verticalAlignment = Alignment.CenterVertically,
        horizontalArrangement = Arrangement.spacedBy(6.dp),
    ) {
        ModexHeaderCircleButton(
            icon = ChatIcon.Back,
            description = backToChatDesc,
            onClick = onBack,
        )

        Column(
            Modifier
                .weight(1f)
                .heightIn(min = 48.dp)
                .clip(RoundedCornerShape(8.dp))
                .clickable(enabled = activeTunnel != null, onClick = onToggleRouteBar)
                .padding(horizontal = 6.dp, vertical = 4.dp)
                .semantics {
                    if (activeTunnel != null) contentDescription = toggleRouteBarDesc
                },
            verticalArrangement = Arrangement.Center,
        ) {
            Text(
                activeTunnel?.target?.displayLabel ?: tr("Preview Studio", "Bản xem trước"),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
            )
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    compactHeaderPath.ifBlank { tr("Loopback tunnel over SSH", "Đường hầm cục bộ qua SSH") },
                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                    color = if (activeTunnel != null) palette.accent else palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false),
                )
                if (activeTunnel != null) {
                    ChatGlyph(ChatIcon.ChevronDown, color = palette.subtext, glyphSize = 12.dp)
                }
            }
        }

        if (activeTunnel != null) {
            IconButton(
                onClick = onReload,
                modifier = Modifier.size(48.dp),
            ) {
                Box {
                    ChatGlyph(
                        ChatIcon.Refresh,
                        description = tr("Reload preview", "Tải lại bản xem trước"),
                        color = if (codeUpdated) palette.success else palette.text,
                    )
                    if (codeUpdated) {
                        Box(
                            Modifier
                                .size(7.dp)
                                .align(Alignment.TopEnd)
                                .clip(CircleShape)
                                .background(palette.success),
                        )
                    }
                }
            }
        }

        FilledTonalButton(
            onClick = onOpenTargets,
            shape = RoundedCornerShape(10.dp),
            colors = ButtonDefaults.filledTonalButtonColors(
                containerColor = palette.surface,
                contentColor = palette.accent,
            ),
            modifier = Modifier.heightIn(min = 48.dp),
            contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
        ) {
            Text(
                tr("Servers", "Máy chủ"),
                maxLines = 1,
                softWrap = false,
                overflow = TextOverflow.Ellipsis,
            )
        }
    }
    HorizontalDivider(color = palette.hairline)
}

@Composable
private fun PreviewStudioRouteBar(
    canGoBack: Boolean,
    canGoForward: Boolean,
    routeInput: String,
    routeError: String,
    onGoBack: () -> Unit,
    onGoForward: () -> Unit,
    onRouteInputChange: (String) -> Unit,
    onSubmitRoute: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val routeBarDesc = tr("Preview route bar", "Thanh đường dẫn xem trước")
    val routeInputDesc = tr("Preview route input", "Ô nhập đường dẫn xem trước")
    Column(
        Modifier
            .fillMaxWidth()
            .background(palette.mantle)
            .padding(horizontal = 8.dp, vertical = 6.dp)
            .semantics { contentDescription = routeBarDesc },
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        val fontScale = LocalDensity.current.fontScale
        BoxWithConstraints(Modifier.fillMaxWidth()) {
            val splitRouteRow = maxWidth < 380.dp || fontScale > 1.15f
            @Composable
            fun backBtn() {
                IconButton(
                    onClick = onGoBack,
                    enabled = canGoBack,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Back,
                        description = tr("Preview back", "Quay lại"),
                        color = if (canGoBack) palette.text else palette.subtext.copy(alpha = 0.4f),
                        glyphSize = 18.dp,
                    )
                }
            }
            @Composable
            fun forwardBtn() {
                IconButton(
                    onClick = onGoForward,
                    enabled = canGoForward,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Forward,
                        description = tr("Preview forward", "Tiến tới"),
                        color = if (canGoForward) palette.text else palette.subtext.copy(alpha = 0.4f),
                        glyphSize = 18.dp,
                    )
                }
            }
            @Composable
            fun routeField(fieldModifier: Modifier) {
                OutlinedTextField(
                    value = routeInput,
                    onValueChange = onRouteInputChange,
                    singleLine = true,
                    placeholder = {
                        Text(
                            "/route",
                            style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                        )
                    },
                    textStyle = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    isError = routeError.isNotEmpty(),
                    shape = RoundedCornerShape(10.dp),
                    colors = modexOutlinedTextFieldColors(),
                    keyboardOptions = KeyboardOptions(
                        keyboardType = KeyboardType.Uri,
                        imeAction = ImeAction.Go,
                    ),
                    keyboardActions = KeyboardActions(onGo = { onSubmitRoute() }),
                    modifier = fieldModifier.semantics { contentDescription = routeInputDesc },
                )
            }
            @Composable
            fun goBtn() {
                FilledIconButton(
                    onClick = onSubmitRoute,
                    shape = RoundedCornerShape(10.dp),
                    colors = IconButtonDefaults.filledIconButtonColors(
                        containerColor = palette.surface,
                        contentColor = palette.accent,
                    ),
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Check,
                        description = tr("Go", "Đi tới"),
                        color = palette.accent,
                        glyphSize = 18.dp,
                    )
                }
            }
            if (splitRouteRow) {
                Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        routeField(Modifier.weight(1f))
                        goBtn()
                    }
                    Row(
                        Modifier.fillMaxWidth(),
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        backBtn()
                        forwardBtn()
                    }
                }
            } else {
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    backBtn()
                    forwardBtn()
                    routeField(Modifier.weight(1f))
                    goBtn()
                }
            }
        }
        if (routeError.isNotEmpty()) {
            Text(
                routeError,
                style = MaterialTheme.typography.labelSmall,
                color = palette.danger,
                modifier = Modifier.padding(start = 12.dp),
            )
        }
    }
    HorizontalDivider(color = palette.hairline)
}

@Composable
private fun PreviewStudioStatusBanners(
    activeTunnel: PreviewTunnel?,
    loadProgress: Int,
    tunnelConnecting: Boolean,
    codeUpdated: Boolean,
    blockedNotice: String,
    pageError: String,
    targetsError: String,
    showTargetSheet: Boolean,
    consoleErrorCount: Int,
    networkErrorCount: Int,
    onReloadUpdated: () -> Unit,
    onDismissCodeUpdated: () -> Unit,
    onDismissBlockedNotice: () -> Unit,
    onRetryPage: () -> Unit,
    onOpenTargets: () -> Unit,
    onOpenIssues: () -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val totalIssues = consoleErrorCount + networkErrorCount

    if (loadProgress in 1..99 || tunnelConnecting) {
        LinearProgressIndicator(
            progress = { if (tunnelConnecting) 0.35f else loadProgress / 100f },
            modifier = Modifier.fillMaxWidth(),
            color = palette.accent,
            trackColor = palette.surface,
        )
    }

    if (activeTunnel != null && codeUpdated) {
        val codeUpdatedDesc = tr("Code updated banner", "Thông báo mã đã cập nhật")
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(10.dp),
            border = BorderStroke(0.5.dp, palette.success.copy(alpha = 0.6f)),
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 12.dp, vertical = 6.dp)
                .semantics { contentDescription = codeUpdatedDesc },
        ) {
            Row(
                Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 2.dp, bottom = 2.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Box(Modifier.size(8.dp).clip(CircleShape).background(palette.success))
                Text(
                    tr("Code updated · Reload to see changes", "Mã đã cập nhật · Tải lại để xem thay đổi"),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.text,
                    maxLines = 2,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f).padding(vertical = 4.dp),
                )
                TextButton(
                    onClick = onReloadUpdated,
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(tr("Reload", "Tải lại"), color = palette.success)
                }
                IconButton(onClick = onDismissCodeUpdated, modifier = Modifier.size(48.dp)) {
                    ChatGlyph(ChatIcon.Close, description = tr("Dismiss reload banner", "Ẩn thông báo tải lại"), color = palette.subtext, glyphSize = 18.dp)
                }
            }
        }
    }

    if (blockedNotice.isNotBlank()) {
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(10.dp),
            border = BorderStroke(0.5.dp, palette.warning.copy(alpha = 0.6f)),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
        ) {
            Row(
                Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    blockedNotice,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.warning,
                    modifier = Modifier.weight(1f),
                )
                IconButton(onClick = onDismissBlockedNotice, modifier = Modifier.size(48.dp)) {
                    ChatGlyph(ChatIcon.Close, description = tr("Dismiss notice", "Ẩn thông báo"), color = palette.subtext, glyphSize = 18.dp)
                }
            }
        }
    }

    if (pageError.isNotBlank()) {
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(10.dp),
            border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.5f)),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
        ) {
            Column(
                Modifier.fillMaxWidth().padding(start = 12.dp, end = 8.dp, top = 10.dp, bottom = 4.dp),
                verticalArrangement = Arrangement.spacedBy(4.dp),
            ) {
                Text(
                    pageError,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                    modifier = Modifier.fillMaxWidth(),
                )
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    TextButton(
                        onClick = onRetryPage,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Retry", "Thử lại"), color = palette.accent, maxLines = 1, softWrap = false)
                    }
                    TextButton(
                        onClick = onOpenTargets,
                        contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text(tr("Servers", "Máy chủ"), color = palette.subtext, maxLines = 1, softWrap = false)
                    }
                }
            }
        }
    }

    if (targetsError.isNotBlank() && !showTargetSheet) {
        Surface(
            color = palette.mantle,
            shape = RoundedCornerShape(10.dp),
            border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.5f)),
            modifier = Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 6.dp),
        ) {
            Row(
                Modifier.fillMaxWidth().padding(start = 12.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                Text(
                    targetsError,
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.danger,
                    modifier = Modifier.weight(1f),
                )
                TextButton(
                    onClick = onOpenTargets,
                    modifier = Modifier.heightIn(min = 48.dp),
                ) {
                    Text(tr("Servers", "Máy chủ"), color = palette.accent)
                }
            }
        }
    }

    if (activeTunnel != null && totalIssues > 0) {
        val viewIssuesDesc = tr("View preview issues", "Xem sự cố bản xem trước")
        Surface(
            onClick = onOpenIssues,
            color = palette.mantle,
            shape = RoundedCornerShape(10.dp),
            border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.55f)),
            modifier = Modifier
                .fillMaxWidth()
                .padding(horizontal = 12.dp, vertical = 6.dp)
                .heightIn(min = 48.dp)
                .semantics { contentDescription = viewIssuesDesc },
        ) {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                ChatGlyph(ChatIcon.Error, color = palette.danger, glyphSize = 16.dp)
                Text(
                    formatIssuesSummary(consoleErrorCount, networkErrorCount, lang),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.danger,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f),
                )
                Text(tr("View", "Xem"), style = MaterialTheme.typography.labelSmall, color = palette.accent)
            }
        }
    }
}

@Composable
private fun PreviewStudioBottomBar(
    viewportPreset: PreviewViewportPreset,
    tunnelActive: Boolean,
    tunnelConnecting: Boolean,
    connected: Boolean,
    inspectMode: Boolean,
    capturing: Boolean,
    annotationSending: Boolean,
    onSelectViewport: (PreviewViewportPreset) -> Unit,
    onToggleInspect: () -> Unit,
    onAnnotate: () -> Unit,
) {
    val palette = LocalModexPalette.current
    // Bottom Studio Bar (viewport toggle + Inspect toggle + Annotate CTA) on base surface so mantle controls pop cleanly.
    HorizontalDivider(color = palette.hairline)
    val inspectElementDesc = tr("Inspect element", "Soi phần tử")
    val inspectStateDesc = if (inspectMode) tr("On", "Bật") else tr("Off", "Tắt")
    val annotatePreviewDesc = tr("Annotate preview", "Khoanh sửa bản xem trước")
    val fontScale = LocalDensity.current.fontScale
    BoxWithConstraints(
        Modifier
            .fillMaxWidth()
            .background(palette.base),
    ) {
        val stackRows = maxWidth < 380.dp || fontScale > 1.15f
        @Composable
        fun viewportToggle(toggleModifier: Modifier) {
            ModexSegmentedControl(
                options = listOf(
                    PreviewViewportPreset.MOBILE to tr(PreviewViewportPreset.MOBILE.label, "Di động"),
                    PreviewViewportPreset.DESKTOP to tr(PreviewViewportPreset.DESKTOP.label, "Máy tính"),
                ),
                selected = viewportPreset,
                onSelect = onSelectViewport,
                enabled = tunnelActive && !tunnelConnecting,
                modifier = toggleModifier,
                compact = true,
            )
        }
        @Composable
        fun inspectBtn(btnModifier: Modifier) {
            Surface(
                onClick = onToggleInspect,
                enabled = tunnelActive && !tunnelConnecting && !capturing && !annotationSending,
                color = if (inspectMode) palette.surface else palette.mantle,
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(
                    if (inspectMode) 1.dp else 0.5.dp,
                    if (inspectMode) palette.accent else palette.hairline,
                ),
                modifier = btnModifier
                    .heightIn(min = 48.dp)
                    .semantics {
                        contentDescription = inspectElementDesc
                        stateDescription = inspectStateDesc
                    },
            ) {
                Row(
                    Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp, Alignment.CenterHorizontally),
                ) {
                    ChatGlyph(
                        ChatIcon.Inspect,
                        color = if (inspectMode) palette.accent else palette.text,
                        glyphSize = 16.dp,
                    )
                    Text(
                        tr("Inspect", "Soi"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.Medium,
                        color = if (inspectMode) palette.accent else palette.text,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        @Composable
        fun annotateBtn(btnModifier: Modifier) {
            Button(
                onClick = onAnnotate,
                enabled = tunnelActive && connected && !tunnelConnecting && !capturing && !annotationSending,
                modifier = btnModifier.heightIn(min = 48.dp).semantics { contentDescription = annotatePreviewDesc },
                contentPadding = PaddingValues(horizontal = 12.dp, vertical = 10.dp),
            ) {
                if (capturing) {
                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.base)
                    Spacer(Modifier.width(6.dp))
                    Text(
                        tr("Capturing…", "Đang chụp…"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                } else {
                    ChatGlyph(ChatIcon.Annotate, color = palette.base, glyphSize = 16.dp)
                    Spacer(Modifier.width(4.dp))
                    Text(
                        tr("Annotate", "Khoanh sửa"),
                        style = MaterialTheme.typography.labelMedium,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        softWrap = false,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
            }
        }
        if (stackRows) {
            Column(
                Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                viewportToggle(Modifier.fillMaxWidth())
                Row(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    inspectBtn(Modifier.weight(1f))
                    annotateBtn(Modifier.weight(1f))
                }
            }
        } else {
            Row(
                Modifier.fillMaxWidth().padding(horizontal = 10.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                viewportToggle(Modifier.weight(1f))
                inspectBtn(Modifier)
                annotateBtn(Modifier)
            }
        }
    }
}

@Composable
private fun PreviewIssuesDialog(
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
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Text(
                                entry.formatSummary(lang),
                                Modifier.padding(10.dp),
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
                        Surface(
                            color = palette.mantle,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(0.5.dp, palette.hairline),
                            modifier = Modifier.fillMaxWidth(),
                        ) {
                            Column(Modifier.padding(10.dp), verticalArrangement = Arrangement.spacedBy(2.dp)) {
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

private fun reloadFreshPreview(view: WebView?) {
    view?.apply {
        clearCache(true)
        reload()
    }
}

private fun applyViewportPreset(view: WebView, preset: PreviewViewportPreset, defaultUserAgent: String) {
    when (preset) {
        PreviewViewportPreset.MOBILE -> {
            view.settings.useWideViewPort = false
            view.settings.loadWithOverviewMode = false
            view.setInitialScale(0)
            if (defaultUserAgent.isNotBlank()) view.settings.userAgentString = defaultUserAgent
        }
        PreviewViewportPreset.DESKTOP -> {
            view.settings.useWideViewPort = true
            view.settings.loadWithOverviewMode = true
            view.setInitialScale(0)
            view.settings.userAgentString = DESKTOP_PREVIEW_USER_AGENT
        }
    }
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
            Row(verticalAlignment = Alignment.CenterVertically) {
                IconButton(
                    onClick = onRefresh,
                    enabled = connected && !loading,
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(
                        ChatIcon.Refresh,
                        description = tr("Refresh preview servers", "Làm mới máy chủ xem trước"),
                        color = if (connected && !loading) palette.text else palette.subtext.copy(alpha = 0.5f),
                    )
                }
                TextButton(onClick = onDismiss) { Text(tr("Done", "Xong"), color = palette.accent) }
            }
        },
        onDismiss = onDismiss,
    ) {
        Column(
            Modifier.fillMaxWidth().verticalScroll(rememberScrollState()),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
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
                    Text(error, Modifier.padding(12.dp), style = MaterialTheme.typography.bodySmall, color = palette.danger)
                }
            }

            SheetGroupCard(label = tr("Running & saved", "Đang chạy & đã lưu")) {
                if (targets.isEmpty() && !loading) {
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
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PreviewAnnotationOverlay(
    bitmap: Bitmap,
    pageUrl: String,
    viewport: String,
    workspace: String = "",
    inspectedElement: PreviewInspectedElement? = null,
    consoleErrors: List<PreviewConsoleError>,
    networkErrors: List<PreviewNetworkError> = emptyList(),
    connected: Boolean,
    sending: Boolean,
    error: String,
    onCancel: () -> Unit,
    onSend: (List<PreviewAnnotationStroke>, String, String, List<String>, List<String>, PreviewInspectedElement?) -> Unit,
) {
    val palette = LocalModexPalette.current
    val lang = LocalAppLanguage.current
    val strokePalette = remember(palette, lang) {
        listOf(
            palette.danger to trNow("Red", "Đỏ", lang),
            palette.accent to trNow("Blue", "Xanh dương", lang),
            palette.warning to trNow("Yellow", "Vàng", lang),
            palette.success to trNow("Green", "Xanh lá", lang),
        )
    }
    var selectedColor by remember(palette) { mutableStateOf(palette.danger) }
    val strokes = remember { mutableStateListOf<PreviewAnnotationStroke>() }
    var activeStrokePoints by remember { mutableStateOf<List<NormalizedPoint>>(emptyList()) }
    var comment by remember { mutableStateOf("") }
    var voiceTranscript by remember { mutableStateOf("") }
    var voiceNotice by remember { mutableStateOf("") }
    var attachedElement by remember(inspectedElement) { mutableStateOf(inspectedElement) }
    val totalIssues = consoleErrors.size + networkErrors.size
    var includeIssues by remember { mutableStateOf(totalIssues > 0) }
    var userToggledIssues by remember { mutableStateOf(false) }
    LaunchedEffect(totalIssues) {
        if (!userToggledIssues && totalIssues > 0) includeIssues = true
    }
    var canvasSize by remember { mutableStateOf(IntSize.Zero) }
    val imageBitmap = remember(bitmap) { bitmap.asImageBitmap() }

    val voiceLauncher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == Activity.RESULT_OK) {
            val spoken = result.data?.getStringArrayListExtra(RecognizerIntent.EXTRA_RESULTS)?.firstOrNull()?.trim().orEmpty()
            if (spoken.isNotBlank()) {
                voiceNotice = ""
                voiceTranscript = if (voiceTranscript.isBlank()) spoken else "$voiceTranscript $spoken"
            }
        }
    }

    // Compute exact ContentScale.Fit display rectangle inside canvasSize so strokes map 1:1.
    val imageRect = remember(canvasSize, bitmap.width, bitmap.height) {
        val cw = canvasSize.width.toFloat()
        val ch = canvasSize.height.toFloat()
        val bw = bitmap.width.coerceAtLeast(1).toFloat()
        val bh = bitmap.height.coerceAtLeast(1).toFloat()
        if (cw <= 0f || ch <= 0f) {
            FloatArray(4)
        } else {
            val scale = min(cw / bw, ch / bh)
            val dw = bw * scale
            val dh = bh * scale
            val left = (cw - dw) / 2f
            val top = (ch - dh) / 2f
            floatArrayOf(left, top, dw, dh)
        }
    }
    val latestRect by rememberUpdatedState(imageRect)
    val latestColor by rememberUpdatedState(selectedColor)

    val annotationOverlayDesc = tr("Preview annotation overlay", "Lớp khoanh sửa bản xem trước")
    Column(
        Modifier
            .fillMaxSize()
            .background(palette.crust)
            .pointerInput(Unit) {
                awaitPointerEventScope {
                    while (true) {
                        awaitPointerEvent().changes.forEach { it.consume() }
                    }
                }
            }
            .semantics { contentDescription = annotationOverlayDesc },
    ) {
        // Compact 52dp top bar.
        Row(
            Modifier
                .fillMaxWidth()
                .background(palette.base)
                .heightIn(min = 52.dp)
                .padding(horizontal = 8.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            TextButton(
                onClick = onCancel,
                enabled = !sending,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(tr("Cancel", "Hủy"), color = palette.subtext, maxLines = 1, softWrap = false, overflow = TextOverflow.Ellipsis)
            }
            Text(
                tr("Annotate", "Khoanh sửa"),
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f).padding(horizontal = 8.dp),
            )
            IconButton(
                onClick = { if (strokes.isNotEmpty()) strokes.removeAt(strokes.lastIndex) },
                enabled = strokes.isNotEmpty() && !sending,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Undo,
                    description = tr("Undo stroke", "Hoàn tác"),
                    color = if (strokes.isNotEmpty() && !sending) palette.text else palette.subtext.copy(alpha = 0.45f),
                )
            }
            TextButton(
                onClick = { strokes.clear() },
                enabled = strokes.isNotEmpty() && !sending,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(
                    tr("Clear", "Xóa nét"),
                    color = if (strokes.isNotEmpty() && !sending) palette.danger else palette.subtext.copy(alpha = 0.45f),
                    maxLines = 1,
                    softWrap = false,
                    overflow = TextOverflow.Ellipsis,
                )
            }
        }
        HorizontalDivider(color = palette.hairline)

        BoxWithConstraints(Modifier.weight(1f).fillMaxWidth()) {
        val maxDockHeight = (maxHeight * 0.58f).coerceAtLeast(180.dp)
        Column(Modifier.fillMaxSize()) {
        // Interactive screenshot + freehand circle canvas.
        Box(
            Modifier
                .weight(1f)
                .fillMaxWidth()
                .padding(8.dp)
                .onSizeChanged { canvasSize = it }
                .pointerInput(sending) {
                    if (sending) return@pointerInput
                    detectTapGestures { offset ->
                        val r = latestRect
                        val pt = mapPointToNormalizedImage(offset.x, offset.y, r[0], r[1], r[2], r[3], clamp = false)
                        if (pt != null) {
                            strokes.add(
                                PreviewAnnotationStroke(
                                    points = listOf(pt),
                                    colorArgb = latestColor.toArgb().toLong() and 0xFFFFFFFFL,
                                ),
                            )
                        }
                    }
                }
                .pointerInput(sending) {
                    if (sending) return@pointerInput
                    detectDragGestures(
                        onDragStart = { offset ->
                            val r = latestRect
                            val pt = mapPointToNormalizedImage(offset.x, offset.y, r[0], r[1], r[2], r[3], clamp = true)
                            activeStrokePoints = if (pt != null) listOf(pt) else emptyList()
                        },
                        onDrag = { change, _ ->
                            change.consume()
                            val r = latestRect
                            val pt = mapPointToNormalizedImage(change.position.x, change.position.y, r[0], r[1], r[2], r[3], clamp = true)
                            if (pt != null) {
                                activeStrokePoints = activeStrokePoints + pt
                            }
                        },
                        onDragEnd = {
                            if (activeStrokePoints.isNotEmpty()) {
                                strokes.add(
                                    PreviewAnnotationStroke(
                                        points = activeStrokePoints,
                                        colorArgb = latestColor.toArgb().toLong() and 0xFFFFFFFFL,
                                    ),
                                )
                            }
                            activeStrokePoints = emptyList()
                        },
                        onDragCancel = {
                            activeStrokePoints = emptyList()
                        },
                    )
                },
            contentAlignment = Alignment.Center,
        ) {
            Image(
                bitmap = imageBitmap,
                contentDescription = tr("Captured preview frame", "Khung hình xem trước đã chụp"),
                contentScale = ContentScale.Fit,
                modifier = Modifier.fillMaxSize(),
            )
            val haloColor = palette.crust.copy(alpha = 0.8f)
            Canvas(Modifier.fillMaxSize()) {
                val left = imageRect[0]
                val top = imageRect[1]
                val dw = imageRect[2]
                val dh = imageRect[3]
                if (dw <= 0f || dh <= 0f) return@Canvas
                val refDim = maxOf(dw, dh)

                fun drawStrokeList(points: List<NormalizedPoint>, color: Color, widthFraction: Float) {
                    if (points.isEmpty()) return
                    val widthPx = (widthFraction * refDim).coerceIn(4f, 16f)
                    if (points.size == 1) {
                        val c = Offset(left + points[0].x * dw, top + points[0].y * dh)
                        drawCircle(haloColor, radius = widthPx * 0.85f + 2.5f, center = c)
                        drawCircle(color, radius = widthPx * 0.85f, center = c)
                        return
                    }
                    val path = Path().apply {
                        points.forEachIndexed { idx, pt ->
                            val px = left + pt.x * dw
                            val py = top + pt.y * dh
                            if (idx == 0) moveTo(px, py) else lineTo(px, py)
                        }
                    }
                    drawPath(
                        path = path,
                        color = haloColor,
                        style = Stroke(width = widthPx + 5f, cap = StrokeCap.Round, join = StrokeJoin.Round),
                    )
                    drawPath(
                        path = path,
                        color = color,
                        style = Stroke(width = widthPx, cap = StrokeCap.Round, join = StrokeJoin.Round),
                    )
                }

                attachedElement?.let { el ->
                    val bx = left + el.bounds.x * dw
                    val by = top + el.bounds.y * dh
                    val bw = el.bounds.w * dw
                    val bh = el.bounds.h * dh
                    val r = CornerRadius(4.dp.toPx(), 4.dp.toPx())
                    drawRoundRect(
                        color = palette.accent.copy(alpha = 0.14f),
                        topLeft = Offset(bx, by),
                        size = Size(bw, bh),
                        cornerRadius = r,
                    )
                    drawRoundRect(
                        color = palette.accent,
                        topLeft = Offset(bx, by),
                        size = Size(bw, bh),
                        cornerRadius = r,
                        style = Stroke(width = 2.dp.toPx()),
                    )
                }

                strokes.forEach { stroke ->
                    drawStrokeList(stroke.points, Color(stroke.colorArgb.toInt()), stroke.strokeWidthFraction)
                }
                if (activeStrokePoints.isNotEmpty()) {
                    drawStrokeList(activeStrokePoints, selectedColor, 0.008f)
                }
            }

            if (strokes.isEmpty() && activeStrokePoints.isEmpty() && attachedElement == null) {
                Surface(
                    color = palette.base.copy(alpha = 0.88f),
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.hairline),
                    modifier = Modifier.align(Alignment.TopCenter).padding(top = 8.dp),
                ) {
                    Text(
                        tr("Circle or mark the area to change", "Khoanh tròn hoặc đánh dấu vùng cần sửa"),
                        Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.text,
                    )
                }
            }
        }

        // Bottom feedback controls & voice dictation matching PromptComposer mantle dock.
        HorizontalDivider(color = palette.hairline)
        Column(
            Modifier
                .fillMaxWidth()
                .heightIn(max = maxDockHeight)
                .background(palette.mantle)
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Column(
                Modifier
                    .fillMaxWidth()
                    .weight(1f, fill = false)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                    itemVerticalAlignment = Alignment.CenterVertically,
                ) {
                    Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                        strokePalette.forEach { (swatchColor, swatchName) ->
                            val isPicked = swatchColor == selectedColor
                            val inkColorDesc = tr("Ink color $swatchName", "Màu nét $swatchName")
                            val inkColorState = if (isPicked) tr("Selected", "Đã chọn") else tr("Not selected", "Chưa chọn")
                            Box(
                                Modifier
                                    .size(48.dp)
                                    .clip(CircleShape)
                                    .clickable(enabled = !sending, role = Role.RadioButton) { selectedColor = swatchColor }
                                    .semantics {
                                        contentDescription = inkColorDesc
                                        stateDescription = inkColorState
                                    },
                                contentAlignment = Alignment.Center,
                            ) {
                                Box(
                                    Modifier
                                        .size(if (isPicked) 26.dp else 22.dp)
                                        .clip(CircleShape)
                                        .background(swatchColor)
                                        .then(
                                            if (isPicked) Modifier.border(2.dp, palette.text, CircleShape)
                                            else Modifier.border(1.dp, palette.hairline, CircleShape),
                                        ),
                                )
                            }
                        }
                    }
                    if (totalIssues > 0) {
                        Surface(
                            onClick = {
                                userToggledIssues = true
                                includeIssues = !includeIssues
                            },
                            enabled = !sending,
                            color = if (includeIssues) palette.surface else palette.mantle,
                            shape = RoundedCornerShape(8.dp),
                            border = BorderStroke(0.5.dp, if (includeIssues) palette.danger else palette.hairline),
                            modifier = Modifier.heightIn(min = 48.dp),
                        ) {
                            Row(
                                Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                if (includeIssues) ChatGlyph(ChatIcon.Check, color = palette.danger, glyphSize = 14.dp)
                                Text(
                                    formatIssuesChipLabel(consoleErrors.size, networkErrors.size, lang),
                                    style = MaterialTheme.typography.labelSmall,
                                    color = if (includeIssues) palette.danger else palette.subtext,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
                        }
                    }
                }

                if (error.isNotBlank() || voiceNotice.isNotBlank()) {
                    Text(
                        error.ifBlank { voiceNotice },
                        style = MaterialTheme.typography.bodySmall,
                        color = if (error.isNotBlank()) palette.danger else palette.subtext,
                    )
                }

                attachedElement?.let { el ->
                    val shortSource = shortenInspectSource(el.source, workspace)
                    val chipSub = shortSource.ifBlank { el.selector.takeIf { it != el.displayTitle }.orEmpty() }
                    val attachedElementDesc = tr("Attached inspected element", "Phần tử đã đính kèm")
                    Surface(
                        color = palette.surface,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f)),
                        modifier = Modifier.fillMaxWidth().semantics { contentDescription = attachedElementDesc },
                    ) {
                        Row(
                            Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Inspect, color = palette.accent, glyphSize = 16.dp)
                            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(1.dp)) {
                                Text(
                                    el.displayTitle,
                                    style = MaterialTheme.typography.labelMedium.copy(fontFamily = FontFamily.Monospace),
                                    color = palette.accent,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                                if (chipSub.isNotEmpty()) {
                                    Text(
                                        chipSub,
                                        style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                        color = palette.subtext,
                                        maxLines = 1,
                                        overflow = TextOverflow.Ellipsis,
                                    )
                                }
                            }
                            IconButton(
                                onClick = { attachedElement = null },
                                enabled = !sending,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.Close,
                                    description = tr("Remove inspected element", "Gỡ phần tử đã soi"),
                                    color = palette.subtext,
                                    glyphSize = 18.dp,
                                )
                            }
                        }
                    }
                }

                if (voiceTranscript.isNotBlank()) {
                    val attachedVoiceDesc = tr("Attached voice note", "Ghi chú giọng nói đã đính kèm")
                    Surface(
                        color = palette.surface,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f)),
                        modifier = Modifier.fillMaxWidth().semantics { contentDescription = attachedVoiceDesc },
                    ) {
                        Row(
                            Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(8.dp),
                        ) {
                            ChatGlyph(ChatIcon.Mic, color = palette.accent, glyphSize = 16.dp)
                            Text(
                                voiceTranscript,
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.text,
                                maxLines = 2,
                                overflow = TextOverflow.Ellipsis,
                                modifier = Modifier.weight(1f),
                            )
                            IconButton(
                                onClick = { voiceTranscript = "" },
                                enabled = !sending,
                                modifier = Modifier.size(48.dp),
                            ) {
                                ChatGlyph(
                                    ChatIcon.Close,
                                    description = tr("Clear voice note", "Xóa ghi chú giọng nói"),
                                    color = palette.subtext,
                                    glyphSize = 18.dp,
                                )
                            }
                        }
                    }
                }

                val annotationFeedbackDesc = tr("Annotation feedback", "Ghi chú khoanh sửa")
                val voiceFeedbackDesc = tr("Voice feedback", "Góp ý bằng giọng nói")
                Row(
                    Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    OutlinedTextField(
                        value = comment,
                        onValueChange = { comment = it },
                        placeholder = { Text(tr("Describe what to change…", "Mô tả điều cần sửa…"), style = MaterialTheme.typography.bodyMedium) },
                        enabled = !sending,
                        maxLines = 3,
                        shape = RoundedCornerShape(10.dp),
                        colors = modexOutlinedTextFieldColors(),
                        modifier = Modifier.weight(1f).semantics { contentDescription = annotationFeedbackDesc },
                    )
                    Surface(
                        onClick = {
                            voiceNotice = ""
                            val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                                putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                                putExtra(RecognizerIntent.EXTRA_PROMPT, trNow("Describe the visual change", "Mô tả thay đổi giao diện"))
                            }
                            runCatching { voiceLauncher.launch(intent) }.onFailure {
                                voiceNotice = trNow("Voice dictation is unavailable on this device.", "Thiết bị này không hỗ trợ nhập giọng nói.")
                            }
                        },
                        enabled = !sending,
                        color = palette.mantle,
                        shape = RoundedCornerShape(10.dp),
                        border = BorderStroke(0.5.dp, if (voiceTranscript.isNotBlank()) palette.accent else palette.hairline),
                        modifier = Modifier.size(48.dp).semantics { contentDescription = voiceFeedbackDesc },
                    ) {
                        Box(contentAlignment = Alignment.Center) {
                            ChatGlyph(
                                ChatIcon.Mic,
                                color = if (voiceTranscript.isNotBlank()) palette.accent else palette.text,
                            )
                        }
                    }
                }
            }

            val canSend = connected && !sending &&
                (attachedElement != null || strokes.isNotEmpty() || comment.isNotBlank() || voiceTranscript.isNotBlank())
            Button(
                onClick = {
                    val consoleToSend = if (includeIssues) consoleErrors.map { it.message } else emptyList()
                    val networkToSend = if (includeIssues) networkErrors.map { it.formatSummary(ResolvedLanguage.EN) } else emptyList()
                    onSend(strokes.toList(), comment.trim(), voiceTranscript.trim(), consoleToSend, networkToSend, attachedElement)
                },
                enabled = canSend,
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                if (sending) {
                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.base)
                    Spacer(Modifier.width(8.dp))
                    Text(tr("Sending…", "Đang gửi…"))
                } else {
                    Text(tr("Send to agent", "Gửi cho agent"))
                }
            }
        }
        }
        }
    }
}
