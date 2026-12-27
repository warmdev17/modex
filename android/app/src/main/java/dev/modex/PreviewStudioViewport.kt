package dev.modex

import android.annotation.SuppressLint
import android.app.Activity
import android.content.Context
import android.content.ContextWrapper
import android.graphics.Bitmap
import android.graphics.Canvas as AndroidCanvas
import android.graphics.Rect as AndroidRect
import android.os.Handler
import android.os.Looper
import android.view.PixelCopy
import android.view.View
import android.view.ViewGroup
import android.webkit.ConsoleMessage
import android.webkit.CookieManager
import android.webkit.RenderProcessGoneDetail
import android.webkit.WebChromeClient
import android.webkit.WebResourceError
import android.webkit.WebResourceRequest
import android.webkit.WebResourceResponse
import android.webkit.WebSettings
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.Stable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.graphicsLayer
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import java.io.ByteArrayInputStream

private const val DESKTOP_PREVIEW_USER_AGENT =
    "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

private tailrec fun Context.findActivity(): Activity? = when (this) {
    is Activity -> this
    is ContextWrapper -> baseContext.findActivity()
    else -> null
}

internal fun captureWebViewBitmap(webView: WebView, onCaptured: (Bitmap?) -> Unit) {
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

internal fun reloadFreshPreview(view: WebView?) {
    view?.apply {
        clearCache(true)
        reload()
    }
}

internal fun applyViewportPreset(view: WebView, preset: PreviewViewportPreset, defaultUserAgent: String) {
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

@Stable
internal class PreviewWebViewHostState {
    var webViewRef by mutableStateOf<WebView?>(null)
    var defaultUserAgent by mutableStateOf("")
    var webViewportSize by mutableStateOf(IntSize.Zero)
    var paneDisposed by mutableStateOf(false)
}

@Stable
internal class PreviewTunnelUiState(
    initialUrl: String,
    initialPath: String,
    initialNavNonce: Int,
) {
    var currentLocalUrl by mutableStateOf(initialUrl)
    var loadProgress by mutableIntStateOf(0)
    var pageCommitted by mutableStateOf(false)
    var pageTimedOut by mutableStateOf(false)
    var loadAttemptGen by mutableIntStateOf(0)
    var webViewRecreateNonce by mutableIntStateOf(0)
    var consecutiveRenderCrashes by mutableIntStateOf(0)
    var pageError by mutableStateOf("")
    var blockedNotice by mutableStateOf("")
    var consoleErrors by mutableStateOf(emptyList<PreviewConsoleError>())
    var networkErrors by mutableStateOf(emptyList<PreviewNetworkError>())
    var showIssuesDialog by mutableStateOf(false)
    var showRouteBar by mutableStateOf(false)
    var routeInput by mutableStateOf(initialPath)
    var routeError by mutableStateOf("")
    var canGoBack by mutableStateOf(false)
    var canGoForward by mutableStateOf(false)
    var inspectMode by mutableStateOf(false)
    var inspectedElement by mutableStateOf<PreviewInspectedElement?>(null)
    var inspectNotice by mutableStateOf("")
    var capturing by mutableStateOf(false)
    var captureGen by mutableIntStateOf(0)
    var capturedBitmap by mutableStateOf<Bitmap?>(null)
    var capturedPageUrl by mutableStateOf("")
    var capturedViewport by mutableStateOf("")
    var capturedInspectedElement by mutableStateOf<PreviewInspectedElement?>(null)
    var lastHandledNavNonce by mutableIntStateOf(initialNavNonce)
    var startAppError by mutableStateOf("")
}

@Stable
internal class PreviewReferenceUiState {
    var activeUrl by mutableStateOf("")
    var currentUrl by mutableStateOf("")
    var urlInput by mutableStateOf("")
    var urlError by mutableStateOf("")
    var showUrlBar by mutableStateOf(false)
    var sessionNonce by mutableIntStateOf(0)
    var webViewRecreateNonce by mutableIntStateOf(0)
    var consecutiveRenderCrashes by mutableIntStateOf(0)
    var loadProgress by mutableIntStateOf(0)
    var pageCommitted by mutableStateOf(false)
    var pageError by mutableStateOf("")
    var blockedNotice by mutableStateOf("")
    var canGoBack by mutableStateOf(false)
    var canGoForward by mutableStateOf(false)
    var inspectMode by mutableStateOf(false)
    var inspectedElement by mutableStateOf<PreviewInspectedElement?>(null)
    var inspectNotice by mutableStateOf("")
    var capturing by mutableStateOf(false)
    var captureGen by mutableIntStateOf(0)
    var capturedBitmap by mutableStateOf<Bitmap?>(null)
    var capturedPageUrl by mutableStateOf("")
    var capturedViewport by mutableStateOf("")
    var capturedInspectedElement by mutableStateOf<PreviewInspectedElement?>(null)
    var recentUrls by mutableStateOf(emptyList<String>())
}

@Composable
private fun PreviewViewportSkeleton(
    label: String,
    modifier: Modifier = Modifier,
    contentDesc: String = label,
) {
    val palette = LocalModexPalette.current
    val pulse = rememberSkeletonPulse("previewViewportSkeleton")
    Column(
        modifier
            .fillMaxSize()
            .padding(16.dp)
            .semantics { contentDescription = contentDesc },
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        val skeletonShape = RoundedCornerShape(14.dp)
        Surface(
            color = modexGlassSurfaceColor(palette.mantle, palette),
            shape = skeletonShape,
            border = modexGlassBorder(palette),
            modifier = Modifier.fillMaxWidth(),
        ) {
            Row(
                Modifier
                    .fillMaxWidth()
                    .modexGlassSheen(skeletonShape, palette)
                    .padding(14.dp)
                    .graphicsLayer { alpha = pulse.value },
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                SkeletonBox(Modifier.size(36.dp), height = 36.dp, shape = RoundedCornerShape(10.dp))
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    SkeletonLine(0.52f, height = 13.dp)
                    SkeletonLine(0.80f, height = 10.dp)
                }
            }
        }
        Text(
            label,
            style = MaterialTheme.typography.bodySmall,
            color = palette.subtext,
            maxLines = 1,
            overflow = TextOverflow.Ellipsis,
            modifier = Modifier.padding(horizontal = 4.dp),
        )
        Surface(
            color = modexGlassSurfaceColor(palette.mantle, palette),
            shape = skeletonShape,
            border = modexGlassBorder(palette),
            modifier = Modifier.fillMaxWidth().weight(1f),
        ) {
            Column(
                Modifier
                    .fillMaxSize()
                    .modexGlassSheen(skeletonShape, palette)
                    .padding(16.dp)
                    .graphicsLayer { alpha = pulse.value },
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                SkeletonLine(0.42f, height = 16.dp)
                Box(
                    Modifier
                        .fillMaxWidth()
                        .height(124.dp)
                        .clip(RoundedCornerShape(10.dp))
                        .background(palette.surface),
                )
                SkeletonLine(0.92f, height = 12.dp)
                SkeletonLine(0.86f, height = 12.dp)
                SkeletonLine(0.64f, height = 12.dp)
                Spacer(Modifier.height(4.dp))
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp)) {
                    SkeletonBox(Modifier.weight(1f), height = 64.dp, shape = RoundedCornerShape(10.dp))
                    SkeletonBox(Modifier.weight(1f), height = 64.dp, shape = RoundedCornerShape(10.dp))
                }
            }
        }
    }
}

@Composable
internal fun PreviewStudioConnectingCard(tunnelConnecting: Boolean) {
    val label = if (tunnelConnecting) {
        tr("Opening encrypted preview tunnel…", "Đang mở đường hầm xem trước mã hóa…")
    } else {
        tr("Checking local preview servers…", "Đang kiểm tra máy chủ xem trước cục bộ…")
    }
    PreviewViewportSkeleton(label = label)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PreviewStudioTunnelErrorCard(
    tunnelError: String,
    onChooseServer: () -> Unit,
    onBackToChat: () -> Unit,
) {
    val palette = LocalModexPalette.current
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        ModexGlassCard(
            baseColor = palette.mantle,
            shape = RoundedCornerShape(12.dp),
            accent = palette.danger.copy(alpha = 0.5f),
            modifier = Modifier.padding(20.dp).fillMaxWidth(),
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
                        onClick = onChooseServer,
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
}

@Composable
internal fun PreviewStudioEmptyCard(
    connected: Boolean,
    canAskAgentToStart: Boolean,
    startAppError: String,
    onAskAgentToStart: () -> Unit,
    onChooseServer: () -> Unit,
    onOpenReference: (() -> Unit)? = null,
) {
    val palette = LocalModexPalette.current
    val askStartAppDesc = tr("Ask agent to start app", "Nhờ agent khởi chạy ứng dụng")
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        ModexGlassCard(
            baseColor = palette.mantle,
            shape = RoundedCornerShape(12.dp),
            modifier = Modifier.padding(20.dp).fillMaxWidth(),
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
                    onClick = onAskAgentToStart,
                    enabled = connected && canAskAgentToStart,
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .semantics { contentDescription = askStartAppDesc },
                ) {
                    Text(tr("Ask agent to start app", "Nhờ agent khởi chạy ứng dụng"))
                }
                OutlinedButton(
                    onClick = onChooseServer,
                    enabled = connected,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text(tr("Choose server / port", "Chọn máy chủ / cổng"))
                }
                if (onOpenReference != null) {
                    OutlinedButton(
                        onClick = onOpenReference,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text(tr("Open reference website", "Mở trang web tham khảo"))
                    }
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun PreviewReferenceEmptyCard(
    urlInput: String,
    urlError: String,
    recentUrls: List<String>,
    onUrlInputChange: (String) -> Unit,
    onOpenUrl: (String) -> Unit,
) {
    val palette = LocalModexPalette.current
    val openRefDesc = tr("Open reference URL", "Mở URL tham khảo")
    Box(Modifier.fillMaxSize(), contentAlignment = Alignment.Center) {
        ModexGlassCard(
            baseColor = palette.mantle,
            shape = RoundedCornerShape(12.dp),
            modifier = Modifier.padding(20.dp).fillMaxWidth(),
        ) {
            Column(
                Modifier.padding(18.dp),
                verticalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(10.dp),
                ) {
                    val refShape = RoundedCornerShape(8.dp)
                    Surface(
                        color = modexGlassSurfaceColor(palette.surface, palette),
                        shape = refShape,
                        border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.55f)),
                    ) {
                        Text(
                            "REF",
                            style = MaterialTheme.typography.labelSmall,
                            color = palette.accent,
                            modifier = Modifier
                                .modexGlassSheen(refShape, palette)
                                .padding(horizontal = 6.dp, vertical = 2.dp),
                        )
                    }
                    Text(
                        tr("UI Reference Studio", "UI Reference Studio"),
                        style = MaterialTheme.typography.titleSmall,
                        color = palette.text,
                    )
                }
                Text(
                    tr(
                        "Open any public HTTPS website to inspect colors, typography, spacing, and circle UI details as inspiration for your agent.",
                        "Mở trang web HTTPS công khai để soi màu, font, khoảng cách và khoanh vùng giao diện làm mẫu tham khảo cho agent.",
                    ),
                    style = MaterialTheme.typography.bodySmall,
                    color = palette.subtext,
                )
                ModexTextField(
                    label = tr("Reference HTTPS URL", "URL HTTPS tham khảo"),
                    value = urlInput,
                    onValueChange = onUrlInputChange,
                    placeholder = "https://linear.app",
                    monospace = true,
                    isError = urlError.isNotBlank(),
                    supportingText = urlError.takeIf { it.isNotBlank() },
                    keyboardOptions = KeyboardOptions(
                        keyboardType = KeyboardType.Uri,
                        imeAction = ImeAction.Done,
                    ),
                )
                Button(
                    onClick = { onOpenUrl(urlInput) },
                    enabled = urlInput.isNotBlank(),
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 48.dp)
                        .semantics { contentDescription = openRefDesc },
                ) {
                    Text(tr("Open reference", "Mở tham khảo"))
                }
                FlowRow(
                    Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    REFERENCE_QUICK_SITES.forEach { site ->
                        Surface(
                            onClick = { onOpenUrl(site) },
                            color = modexGlassSurfaceColor(palette.surface, palette),
                            shape = CircleShape,
                            border = modexGlassBorder(palette),
                            modifier = Modifier.heightIn(min = 36.dp),
                        ) {
                            Text(
                                formatCompactReferenceUrl(site),
                                style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                color = palette.text,
                                modifier = Modifier
                                    .modexGlassSheen(CircleShape, palette)
                                    .padding(horizontal = 12.dp, vertical = 8.dp),
                            )
                        }
                    }
                }
                if (recentUrls.isNotEmpty()) {
                    FlowRow(
                        Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        verticalArrangement = Arrangement.spacedBy(6.dp),
                    ) {
                        recentUrls.forEach { site ->
                            Surface(
                                onClick = { onOpenUrl(site) },
                                color = modexGlassSurfaceColor(palette.surface, palette),
                                shape = CircleShape,
                                border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.45f)),
                                modifier = Modifier.heightIn(min = 36.dp),
                            ) {
                                Text(
                                    formatCompactReferenceUrl(site),
                                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                                    color = palette.accent,
                                    modifier = Modifier
                                        .modexGlassSheen(CircleShape, palette)
                                        .padding(horizontal = 12.dp, vertical = 8.dp),
                                )
                            }
                        }
                    }
                }
                Text(
                    tr(
                        "HTTPS only · No third-party cookies saved · Local/private IPs blocked · Zero JS bridges.",
                        "Chỉ HTTPS · Không lưu cookie bên thứ ba · Chặn IP nội bộ/local · Không JS bridge.",
                    ),
                    style = MaterialTheme.typography.labelSmall,
                    color = palette.subtext,
                )
            }
        }
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
internal fun PreviewReferenceWebViewSurface(
    refState: PreviewReferenceUiState,
    hostState: PreviewWebViewHostState,
    viewportPreset: PreviewViewportPreset,
) {
    val palette = LocalModexPalette.current
    val latestViewportPreset by rememberUpdatedState(viewportPreset)
    val latestLang by rememberUpdatedState(LocalAppLanguage.current)
    val crustArgb = palette.crust.toArgb()
    val startUrl = refState.activeUrl

    Box(Modifier.fillMaxSize()) {
        key(refState.sessionNonce, refState.webViewRecreateNonce) {
            val holder = remember(refState.sessionNonce, refState.webViewRecreateNonce) { arrayOfNulls<WebView>(1) }
            var appliedPreset by remember(refState.sessionNonce, refState.webViewRecreateNonce) { mutableStateOf(viewportPreset) }
            DisposableEffect(refState.sessionNonce, refState.webViewRecreateNonce) {
                onDispose {
                    val view = holder[0]
                    holder[0] = null
                    if (hostState.webViewRef === view) hostState.webViewRef = null
                    view?.apply {
                        stopLoading()
                        loadUrl("about:blank")
                        clearHistory()
                        clearFormData()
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
                        hostState.defaultUserAgent = settings.userAgentString
                        settings.javaScriptEnabled = true
                        settings.domStorageEnabled = true
                        settings.allowFileAccess = false
                        settings.allowContentAccess = false
                        settings.setGeolocationEnabled(false)
                        settings.mixedContentMode = WebSettings.MIXED_CONTENT_NEVER_ALLOW
                        settings.setSupportMultipleWindows(false)
                        settings.safeBrowsingEnabled = true
                        settings.builtInZoomControls = true
                        settings.displayZoomControls = false
                        settings.cacheMode = WebSettings.LOAD_NO_CACHE
                        CookieManager.getInstance().setAcceptThirdPartyCookies(this, false)
                        applyViewportPreset(this, latestViewportPreset, hostState.defaultUserAgent)

                        webViewClient = object : WebViewClient() {
                            override fun shouldOverrideUrlLoading(
                                view: WebView?,
                                request: WebResourceRequest?,
                            ): Boolean {
                                val targetUrl = request?.url?.toString()
                                if (isAllowedReferenceNavigation(targetUrl)) {
                                    refState.blockedNotice = ""
                                    return false
                                }
                                refState.blockedNotice = formatBlockedReferenceNotice(targetUrl, latestLang)
                                return true
                            }

                            override fun shouldInterceptRequest(
                                view: WebView?,
                                request: WebResourceRequest?,
                            ): WebResourceResponse? {
                                val url = request?.url?.toString()
                                if (!isAllowedReferenceSubresource(url, request?.isForMainFrame == true)) {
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
                                if (url != null && isAllowedReferenceNavigation(url)) {
                                    refState.currentUrl = url
                                    refState.urlInput = url
                                }
                                refState.pageError = ""
                                refState.inspectedElement = null
                                refState.inspectNotice = ""
                                refState.canGoBack = view?.canGoBack() == true
                                refState.canGoForward = view?.canGoForward() == true
                            }

                            override fun doUpdateVisitedHistory(view: WebView?, url: String?, isReload: Boolean) {
                                if (url != null && isAllowedReferenceNavigation(url)) {
                                    refState.currentUrl = url
                                    refState.urlInput = url
                                }
                                refState.canGoBack = view?.canGoBack() == true
                                refState.canGoForward = view?.canGoForward() == true
                            }

                            override fun onPageCommitVisible(view: WebView?, url: String?) {
                                if (isAllowedReferenceNavigation(url)) {
                                    refState.pageCommitted = true
                                    refState.consecutiveRenderCrashes = 0
                                }
                                if (latestViewportPreset == PreviewViewportPreset.DESKTOP &&
                                    view != null &&
                                    isAllowedReferenceNavigation(url)
                                ) {
                                    val widthPx = if (view.width > 0) view.width else view.resources.displayMetrics.widthPixels
                                    val scale = computeDesktopInitialScale(widthPx, view.resources.displayMetrics.density)
                                    view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                }
                            }

                            override fun onPageFinished(view: WebView?, url: String?) {
                                if (url != null && isAllowedReferenceNavigation(url)) {
                                    refState.currentUrl = url
                                    refState.urlInput = url
                                    refState.pageCommitted = true
                                    refState.consecutiveRenderCrashes = 0
                                    if (latestViewportPreset == PreviewViewportPreset.DESKTOP && view != null) {
                                        val widthPx = if (view.width > 0) view.width else view.resources.displayMetrics.widthPixels
                                        val scale = computeDesktopInitialScale(widthPx, view.resources.displayMetrics.density)
                                        view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                    }
                                }
                                refState.canGoBack = view?.canGoBack() == true
                                refState.canGoForward = view?.canGoForward() == true
                                refState.loadProgress = 100
                            }

                            override fun onReceivedError(
                                view: WebView?,
                                request: WebResourceRequest?,
                                error: WebResourceError?,
                            ) {
                                if (request?.isForMainFrame == true) {
                                    val desc = error?.description?.toString().orEmpty()
                                    refState.pageCommitted = true
                                    refState.pageError = if (desc.isNotBlank()) {
                                        trNow("Could not load reference page ($desc).", "Không thể tải trang tham khảo ($desc).", latestLang)
                                    } else {
                                        trNow("Could not load reference page.", "Không thể tải trang tham khảo.", latestLang)
                                    }
                                }
                            }

                            override fun onRenderProcessGone(
                                view: WebView?,
                                detail: RenderProcessGoneDetail?,
                            ): Boolean {
                                if (view != null && holder[0] === view) {
                                    holder[0] = null
                                    if (hostState.webViewRef === view) hostState.webViewRef = null
                                    (view.parent as? ViewGroup)?.removeView(view)
                                    view.destroy()
                                }
                                refState.captureGen++
                                refState.capturing = false
                                refState.inspectMode = false
                                refState.inspectedElement = null
                                refState.inspectNotice = ""
                                refState.loadProgress = 0
                                refState.consecutiveRenderCrashes++
                                if (refState.consecutiveRenderCrashes <= 2) {
                                    refState.pageCommitted = false
                                    refState.pageError = ""
                                    refState.webViewRecreateNonce++
                                } else {
                                    refState.pageCommitted = true
                                    refState.pageError = trNow(
                                        "Reference renderer crashed repeatedly. Tap Retry or try another URL.",
                                        "Trình hiển thị trang tham khảo liên tục lỗi. Chạm Thử lại hoặc đổi URL khác.",
                                        latestLang,
                                    )
                                }
                                return true
                            }
                        }

                        webChromeClient = object : WebChromeClient() {
                            override fun onProgressChanged(view: WebView?, newProgress: Int) {
                                refState.loadProgress = newProgress
                            }
                        }

                        holder[0] = this
                        hostState.webViewRef = this
                        loadUrl(startUrl)
                    }
                },
                update = { view ->
                    val desiredVisibility = if (refState.capturedBitmap != null) View.INVISIBLE else View.VISIBLE
                    if (view.visibility != desiredVisibility) view.visibility = desiredVisibility
                    if (appliedPreset != viewportPreset) {
                        appliedPreset = viewportPreset
                        refState.inspectedElement = null
                        refState.inspectNotice = ""
                        applyViewportPreset(view, viewportPreset, hostState.defaultUserAgent)
                        view.reload()
                    }
                },
            )
        }

        if (!refState.pageCommitted && refState.pageError.isBlank() && refState.capturedBitmap == null) {
            PreviewViewportSkeleton(
                label = tr("Loading reference page…", "Đang tải trang tham khảo…"),
                modifier = Modifier.background(palette.crust),
            )
        }
    }
}

@SuppressLint("SetJavaScriptEnabled")
@Composable
internal fun PreviewStudioWebViewSurface(
    activeTunnel: PreviewTunnel,
    tunnelState: PreviewTunnelUiState,
    hostState: PreviewWebViewHostState,
    viewportPreset: PreviewViewportPreset,
) {
    val palette = LocalModexPalette.current
    val latestViewportPreset by rememberUpdatedState(viewportPreset)
    val latestLang by rememberUpdatedState(LocalAppLanguage.current)
    val activePort = activeTunnel.localPort
    val initialUrl = activeTunnel.initialUrl
    val crustArgb = palette.crust.toArgb()

    Box(Modifier.fillMaxSize()) {
        key(activePort, tunnelState.webViewRecreateNonce) {
            val holder = remember(activePort, tunnelState.webViewRecreateNonce) { arrayOfNulls<WebView>(1) }
            var appliedPreset by remember(activePort, tunnelState.webViewRecreateNonce) { mutableStateOf(viewportPreset) }
            DisposableEffect(activePort, tunnelState.webViewRecreateNonce) {
                onDispose {
                    val view = holder[0]
                    holder[0] = null
                    if (hostState.webViewRef === view) hostState.webViewRef = null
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
                        hostState.defaultUserAgent = settings.userAgentString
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
                        applyViewportPreset(this, latestViewportPreset, hostState.defaultUserAgent)

                        webViewClient = object : WebViewClient() {
                            override fun shouldOverrideUrlLoading(
                                view: WebView?,
                                request: WebResourceRequest?,
                            ): Boolean {
                                val targetUrl = request?.url?.toString()
                                if (isAllowedPreviewNavigation(targetUrl, activePort)) {
                                    tunnelState.blockedNotice = ""
                                    return false
                                }
                                tunnelState.blockedNotice = formatBlockedNavigationNotice(targetUrl, latestLang)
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
                                    tunnelState.currentLocalUrl = url
                                }
                                tunnelState.pageError = ""
                                tunnelState.pageTimedOut = false
                                tunnelState.inspectedElement = null
                                tunnelState.inspectNotice = ""
                                if (!tunnelState.pageCommitted) tunnelState.loadAttemptGen++
                                tunnelState.canGoBack = view?.canGoBack() == true
                                tunnelState.canGoForward = view?.canGoForward() == true
                            }

                            override fun doUpdateVisitedHistory(view: WebView?, url: String?, isReload: Boolean) {
                                if (url != null && isAllowedPreviewNavigation(url, activePort)) {
                                    tunnelState.currentLocalUrl = url
                                }
                                tunnelState.canGoBack = view?.canGoBack() == true
                                tunnelState.canGoForward = view?.canGoForward() == true
                            }

                            override fun onPageCommitVisible(view: WebView?, url: String?) {
                                if (isAllowedPreviewNavigation(url, activePort)) {
                                    tunnelState.pageCommitted = true
                                    tunnelState.consecutiveRenderCrashes = 0
                                    if (tunnelState.pageTimedOut) {
                                        tunnelState.pageTimedOut = false
                                        tunnelState.pageError = ""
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
                                    tunnelState.currentLocalUrl = url
                                    tunnelState.pageCommitted = true
                                    tunnelState.consecutiveRenderCrashes = 0
                                    if (tunnelState.pageTimedOut) {
                                        tunnelState.pageTimedOut = false
                                        tunnelState.pageError = ""
                                    }
                                    if (latestViewportPreset == PreviewViewportPreset.DESKTOP && view != null) {
                                        val widthPx = if (view.width > 0) view.width else view.resources.displayMetrics.widthPixels
                                        val scale = computeDesktopInitialScale(widthPx, view.resources.displayMetrics.density)
                                        view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                    }
                                }
                                tunnelState.canGoBack = view?.canGoBack() == true
                                tunnelState.canGoForward = view?.canGoForward() == true
                                tunnelState.loadProgress = 100
                            }

                            override fun onReceivedHttpError(
                                view: WebView?,
                                request: WebResourceRequest?,
                                errorResponse: WebResourceResponse?,
                            ) {
                                val status = errorResponse?.statusCode ?: return
                                if (status < 400) return
                                tunnelState.networkErrors = appendNetworkError(
                                    existing = tunnelState.networkErrors,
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
                                    tunnelState.pageTimedOut = false
                                    tunnelState.pageCommitted = true
                                    tunnelState.pageError = if (desc.isNotBlank()) {
                                        trNow(
                                            "Could not load preview ($desc). Check that the dev server is running on ${activeTunnel.target.shortPort}.",
                                            "Không thể tải bản xem trước ($desc). Kiểm tra xem dev server có đang chạy trên ${activeTunnel.target.shortPort} không.",
                                            latestLang,
                                        )
                                    } else {
                                        trNow(
                                            "Could not load preview on ${activeTunnel.target.shortPort}.",
                                            "Không thể tải bản xem trước trên ${activeTunnel.target.shortPort}.",
                                            latestLang,
                                        )
                                    }
                                } else if (request != null) {
                                    tunnelState.networkErrors = appendNetworkError(
                                        existing = tunnelState.networkErrors,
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
                                    if (hostState.webViewRef === view) hostState.webViewRef = null
                                    (view.parent as? ViewGroup)?.removeView(view)
                                    view.destroy()
                                }
                                tunnelState.captureGen++
                                tunnelState.capturing = false
                                tunnelState.inspectMode = false
                                tunnelState.inspectedElement = null
                                tunnelState.inspectNotice = ""
                                tunnelState.canGoBack = false
                                tunnelState.canGoForward = false
                                tunnelState.pageTimedOut = false
                                tunnelState.loadProgress = 0
                                tunnelState.consecutiveRenderCrashes++
                                if (tunnelState.consecutiveRenderCrashes <= 2) {
                                    tunnelState.pageCommitted = false
                                    tunnelState.pageError = ""
                                    tunnelState.loadAttemptGen++
                                    tunnelState.webViewRecreateNonce++
                                } else {
                                    tunnelState.pageCommitted = true
                                    tunnelState.pageError = trNow(
                                        "Preview renderer crashed repeatedly on ${activeTunnel.target.shortPort}. Tap Retry or choose another server.",
                                        "Trình hiển thị bản xem trước liên tục gặp lỗi trên ${activeTunnel.target.shortPort}. Chạm Thử lại hoặc chọn máy chủ khác.",
                                        latestLang,
                                    )
                                }
                                return true
                            }
                        }

                        webChromeClient = object : WebChromeClient() {
                            override fun onProgressChanged(view: WebView?, newProgress: Int) {
                                tunnelState.loadProgress = newProgress
                            }

                            override fun onConsoleMessage(consoleMessage: ConsoleMessage?): Boolean {
                                if (consoleMessage?.messageLevel() == ConsoleMessage.MessageLevel.ERROR) {
                                    tunnelState.consoleErrors = appendConsoleError(
                                        existing = tunnelState.consoleErrors,
                                        message = consoleMessage.message().orEmpty(),
                                        source = consoleMessage.sourceId().orEmpty(),
                                        line = consoleMessage.lineNumber(),
                                    )
                                }
                                return false
                            }
                        }

                        holder[0] = this
                        hostState.webViewRef = this
                        loadUrl(initialUrl)
                    }
                },
                update = { view ->
                    val desiredVisibility = if (tunnelState.capturedBitmap != null) View.INVISIBLE else View.VISIBLE
                    if (view.visibility != desiredVisibility) {
                        view.visibility = desiredVisibility
                    }
                    if (appliedPreset != viewportPreset) {
                        appliedPreset = viewportPreset
                        tunnelState.inspectedElement = null
                        tunnelState.inspectNotice = ""
                        applyViewportPreset(view, viewportPreset, hostState.defaultUserAgent)
                        view.reload()
                    }
                },
            )
        }

        if (!tunnelState.pageCommitted && tunnelState.pageError.isBlank() && tunnelState.capturedBitmap == null) {
            val loadingPreviewDesc = tr("Loading preview", "Đang tải bản xem trước")
            PreviewViewportSkeleton(
                label = tr("Loading preview…", "Đang tải bản xem trước…"),
                modifier = Modifier.background(palette.crust),
                contentDesc = loadingPreviewDesc,
            )
        }
    }
}

@Composable
internal fun PreviewElementInspectOverlay(
    activePort: Int,
    viewportPreset: PreviewViewportPreset,
    workspace: String,
    connected: Boolean,
    tunnelState: PreviewTunnelUiState,
    hostState: PreviewWebViewHostState,
    annotationSending: Boolean,
    onAnnotateElement: (PreviewInspectedElement) -> Unit,
    isReferenceMode: Boolean = false,
    refState: PreviewReferenceUiState? = null,
) {
    val palette = LocalModexPalette.current
    val latestViewportSize by rememberUpdatedState(hostState.webViewportSize)
    val latestLang by rememberUpdatedState(LocalAppLanguage.current)
    val inspectOverlayDesc = tr("Element inspect overlay", "Lớp soi phần tử")
    val currentEl = if (isReferenceMode) refState?.inspectedElement else tunnelState.inspectedElement
    val currentNotice = if (isReferenceMode) refState?.inspectNotice.orEmpty() else tunnelState.inspectNotice
    val isCapturing = if (isReferenceMode) refState?.capturing == true else tunnelState.capturing

    Box(
        Modifier
            .fillMaxSize()
            .pointerInput(activePort, viewportPreset, isReferenceMode) {
                detectTapGestures { offset ->
                    val view = hostState.webViewRef ?: return@detectTapGestures
                    val sz = latestViewportSize
                    if (sz.width <= 0 || sz.height <= 0) return@detectTapGestures
                    val nx = (offset.x / sz.width.toFloat()).coerceIn(0f, 1f)
                    val ny = (offset.y / sz.height.toFloat()).coerceIn(0f, 1f)
                    val script = if (isReferenceMode) buildReferenceElementInspectScript(nx, ny) else buildElementInspectScript(nx, ny)
                    view.evaluateJavascript(script) { raw ->
                        if (hostState.paneDisposed) return@evaluateJavascript
                        val parsed = parseInspectedElementJson(raw)
                        if (parsed != null) {
                            if (isReferenceMode && refState != null) {
                                refState.inspectedElement = parsed.copy(isReference = true)
                                refState.inspectNotice = ""
                            } else {
                                tunnelState.inspectedElement = parsed
                                tunnelState.inspectNotice = ""
                            }
                        } else {
                            val msg = trNow(
                                "No UI element found there. Tap directly on a component or control.",
                                "Không tìm thấy phần tử giao diện ở vị trí đó. Hãy chạm trực tiếp vào thành phần cần soi.",
                                latestLang,
                            )
                            if (isReferenceMode && refState != null) {
                                refState.inspectedElement = null
                                refState.inspectNotice = msg
                            } else {
                                tunnelState.inspectedElement = null
                                tunnelState.inspectNotice = msg
                            }
                        }
                    }
                }
            }
            .semantics { contentDescription = inspectOverlayDesc },
    ) {
        currentEl?.let { el ->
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

        if (currentEl == null) {
            val hintShape = RoundedCornerShape(10.dp)
            Surface(
                color = modexGlassSurfaceColor(palette.base, palette, strong = true),
                shape = hintShape,
                border = modexGlassBorder(palette, accent = palette.accent.copy(alpha = 0.6f)),
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 10.dp, start = 12.dp, end = 12.dp),
            ) {
                Text(
                    currentNotice.ifBlank {
                        if (isReferenceMode) tr("Tap any element to inspect colors, font & spacing", "Chạm phần tử bất kỳ để xem màu, font và khoảng cách")
                        else tr("Tap any element to inspect its component & source", "Chạm phần tử bất kỳ để xem thành phần và mã nguồn")
                    },
                    Modifier
                        .modexGlassSheen(hintShape, palette, strong = true)
                        .padding(horizontal = 12.dp, vertical = 8.dp),
                    style = MaterialTheme.typography.labelMedium,
                    color = palette.text,
                )
            }
        } else {
            val detailSubtitle = if (isReferenceMode) {
                currentEl.styles?.formatSummary().orEmpty()
            } else {
                val shortSource = shortenInspectSource(currentEl.source, workspace)
                listOfNotNull(
                    shortSource.takeIf { it.isNotEmpty() },
                    currentEl.selector.takeIf { it.isNotEmpty() && it != currentEl.displayTitle },
                ).joinToString(" · ")
            }
            val bgSwatchArgb = if (isReferenceMode) currentEl.styles?.backgroundColor?.let(::parseCssColorArgb) else null
            val fgSwatchArgb = if (isReferenceMode) currentEl.styles?.color?.let(::parseCssColorArgb) else null
            val inspectedBarDesc = tr("Inspected element bar", "Thanh phần tử đang soi")
            val annotateInspectedDesc = tr("Annotate inspected element", "Khoanh sửa phần tử đã soi")
            val barShape = RoundedCornerShape(12.dp)
            Surface(
                color = modexGlassSurfaceColor(palette.base, palette, strong = true),
                shape = barShape,
                border = modexGlassBorder(palette, accent = palette.accent),
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .padding(12.dp)
                    .semantics { contentDescription = inspectedBarDesc },
            ) {
                val fontScale = LocalDensity.current.fontScale
                BoxWithConstraints(Modifier.fillMaxWidth().modexGlassSheen(barShape, palette, strong = true)) {
                    val stackInspectActions = maxWidth < 380.dp || fontScale > 1.15f
                    @Composable
                    fun elementInfo(infoModifier: Modifier) {
                        Column(infoModifier, verticalArrangement = Arrangement.spacedBy(2.dp)) {
                            Row(
                                verticalAlignment = Alignment.CenterVertically,
                                horizontalArrangement = Arrangement.spacedBy(6.dp),
                            ) {
                                if (isReferenceMode) {
                                    Text(
                                        "REF",
                                        style = MaterialTheme.typography.labelSmall,
                                        color = palette.accent,
                                    )
                                }
                                if (bgSwatchArgb != null) {
                                    Box(Modifier.size(10.dp).clip(CircleShape).background(Color(bgSwatchArgb.toInt())))
                                }
                                if (fgSwatchArgb != null) {
                                    Box(Modifier.size(10.dp).clip(CircleShape).background(Color(fgSwatchArgb.toInt())))
                                }
                                Text(
                                    currentEl.displayTitle,
                                    style = MaterialTheme.typography.labelLarge.copy(fontFamily = FontFamily.Monospace),
                                    color = palette.accent,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis,
                                )
                            }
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
                            onClick = { onAnnotateElement(currentEl) },
                            enabled = connected && !isCapturing && !annotationSending,
                            contentPadding = PaddingValues(horizontal = 12.dp, vertical = 8.dp),
                            modifier = btnModifier
                                .heightIn(min = 48.dp)
                                .semantics { contentDescription = annotateInspectedDesc },
                        ) {
                            Text(
                                if (isReferenceMode) tr("Use as ref", "Dùng mẫu") else tr("Annotate", "Khoanh sửa"),
                                maxLines = 1,
                                softWrap = false,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    @Composable
                    fun clearElBtn() {
                        IconButton(
                            onClick = {
                                if (isReferenceMode && refState != null) refState.inspectedElement = null
                                else tunnelState.inspectedElement = null
                            },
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
