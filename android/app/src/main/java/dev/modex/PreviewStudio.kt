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
import android.webkit.ConsoleMessage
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
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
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
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import java.io.ByteArrayInputStream
import kotlin.math.min
import kotlin.math.roundToInt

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
internal fun PreviewActiveBar(
    tunnel: PreviewTunnel,
    onOpen: () -> Unit,
    onClose: () -> Unit,
) {
    val palette = LocalModexPalette.current
    Surface(
        color = palette.mantle,
        shape = RoundedCornerShape(10.dp),
        border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.5f)),
        modifier = Modifier
            .fillMaxWidth()
            .padding(horizontal = 12.dp, vertical = 6.dp)
            .semantics { contentDescription = "Active preview bar" },
    ) {
        Row(
            Modifier.fillMaxWidth().padding(start = 12.dp, end = 4.dp, top = 4.dp, bottom = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Box(
                Modifier.size(8.dp).clip(CircleShape).background(palette.success),
            )
            ChatGlyph(ChatIcon.Preview, color = palette.accent, glyphSize = 18.dp)
            Text(
                "Preview · ${tunnel.target.displayLabel}",
                style = MaterialTheme.typography.bodySmall,
                fontWeight = FontWeight.Medium,
                color = palette.text,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f),
            )
            TextButton(
                onClick = onOpen,
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 4.dp),
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text("Open", color = palette.accent)
            }
            IconButton(
                onClick = onClose,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Close,
                    description = "Stop preview tunnel",
                    color = palette.subtext,
                    glyphSize = 18.dp,
                )
            }
        }
    }
}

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
    onRefreshTargets: () -> Unit,
    onSelectTarget: (PreviewTarget) -> Unit,
    onRegisterPort: (Int, String) -> Unit,
    onUnregisterTarget: (String) -> Unit,
    onCloseTunnel: () -> Unit,
    onClearAnnotationError: () -> Unit,
    onSendAnnotation: (PreviewAnnotationSubmission) -> Unit,
    onBackToChat: () -> Unit,
) {
    val palette = LocalModexPalette.current
    var showTargetSheet by remember { mutableStateOf(false) }
    var viewportPreset by remember { mutableStateOf(PreviewViewportPreset.MOBILE) }
    var currentLocalUrl by remember(activeTunnel?.localPort) { mutableStateOf(activeTunnel?.baseUrl.orEmpty()) }
    var loadProgress by remember(activeTunnel?.localPort) { mutableIntStateOf(0) }
    var pageError by remember(activeTunnel?.localPort) { mutableStateOf("") }
    var blockedNotice by remember(activeTunnel?.localPort) { mutableStateOf("") }
    var consoleErrors by remember(activeTunnel?.localPort) { mutableStateOf(emptyList<PreviewConsoleError>()) }
    var showConsoleDialog by remember { mutableStateOf(false) }
    var webViewRef by remember { mutableStateOf<WebView?>(null) }
    var defaultUserAgent by remember { mutableStateOf("") }
    var capturing by remember { mutableStateOf(false) }
    var capturedBitmap by remember { mutableStateOf<Bitmap?>(null) }
    var capturedPageUrl by remember { mutableStateOf("") }
    var capturedViewport by remember { mutableStateOf("") }
    var paneDisposed by remember { mutableStateOf(false) }

    fun dismissAnnotation() {
        if (annotationSending) return
        capturedBitmap = null
        onClearAnnotationError()
    }

    DisposableEffect(Unit) {
        onDispose {
            paneDisposed = true
            capturedBitmap = null
        }
    }

    BackHandler(enabled = true) {
        when {
            capturedBitmap != null -> if (!annotationSending) dismissAnnotation()
            webViewRef?.canGoBack() == true -> webViewRef?.goBack()
            else -> onBackToChat()
        }
    }

    val activeAnnotateBitmap = capturedBitmap
    val latestViewportPreset by rememberUpdatedState(viewportPreset)
    val remoteDisplayUrl = activeTunnel?.let { tunnel ->
        rewritePreviewUrlToRemote(currentLocalUrl, tunnel.localPort, tunnel.target)
    }.orEmpty()

    Box(Modifier.fillMaxSize()) {
    Column(
        Modifier.fillMaxSize().background(palette.base).semantics { contentDescription = "Preview studio" },
    ) {
        // Compact 52dp header matching DESIGN.md.
        Row(
            Modifier
                .fillMaxWidth()
                .heightIn(min = 52.dp)
                .padding(horizontal = 8.dp, vertical = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Surface(
                onClick = onBackToChat,
                color = palette.surface,
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(0.5.dp, palette.hairline),
                modifier = Modifier.heightIn(min = 48.dp).semantics { contentDescription = "Back to chat" },
            ) {
                Row(
                    Modifier.padding(horizontal = 10.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp),
                ) {
                    ChatGlyph(ChatIcon.Back, color = palette.text, glyphSize = 18.dp)
                    Text(
                        "Chat",
                        style = MaterialTheme.typography.labelLarge,
                        color = palette.text,
                    )
                }
            }

            Column(
                Modifier.weight(1f).padding(horizontal = 4.dp),
                verticalArrangement = Arrangement.spacedBy(1.dp),
            ) {
                Text(
                    activeTunnel?.target?.displayLabel ?: "Preview Studio",
                    style = MaterialTheme.typography.titleSmall,
                    fontWeight = FontWeight.SemiBold,
                    color = palette.text,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
                Text(
                    remoteDisplayUrl.ifBlank { "Loopback tunnel over SSH" },
                    style = MaterialTheme.typography.labelSmall.copy(fontFamily = FontFamily.Monospace),
                    color = if (activeTunnel != null) palette.accent else palette.subtext,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                )
            }

            if (activeTunnel != null) {
                IconButton(
                    onClick = {
                        pageError = ""
                        blockedNotice = ""
                        webViewRef?.reload()
                    },
                    modifier = Modifier.size(48.dp),
                ) {
                    ChatGlyph(ChatIcon.Refresh, description = "Reload preview", color = palette.text)
                }
            }

            TextButton(
                onClick = {
                    showTargetSheet = true
                    if (connected) onRefreshTargets()
                },
                modifier = Modifier.heightIn(min = 48.dp),
                contentPadding = PaddingValues(horizontal = 10.dp, vertical = 8.dp),
            ) {
                Text("Servers", color = palette.accent)
            }
        }
        HorizontalDivider(color = palette.hairline)

        if (loadProgress in 1..99 || tunnelConnecting) {
            LinearProgressIndicator(
                progress = { if (tunnelConnecting) 0.35f else loadProgress / 100f },
                modifier = Modifier.fillMaxWidth(),
                color = palette.accent,
                trackColor = palette.surface,
            )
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
                    IconButton(onClick = { blockedNotice = "" }, modifier = Modifier.size(48.dp)) {
                        ChatGlyph(ChatIcon.Close, description = "Dismiss notice", color = palette.subtext, glyphSize = 18.dp)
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
                Row(
                    Modifier.fillMaxWidth().padding(start = 12.dp, end = 8.dp, top = 8.dp, bottom = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    Text(
                        pageError,
                        style = MaterialTheme.typography.bodySmall,
                        color = palette.danger,
                        modifier = Modifier.weight(1f),
                    )
                    TextButton(
                        onClick = {
                            pageError = ""
                            webViewRef?.reload()
                        },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text("Retry", color = palette.accent)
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
                        onClick = {
                            showTargetSheet = true
                            if (connected) onRefreshTargets()
                        },
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Text("Servers", color = palette.accent)
                    }
                }
            }
        }

        if (activeTunnel != null && consoleErrors.isNotEmpty()) {
            Surface(
                onClick = { showConsoleDialog = true },
                color = palette.mantle,
                shape = RoundedCornerShape(10.dp),
                border = BorderStroke(0.5.dp, palette.danger.copy(alpha = 0.55f)),
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 6.dp)
                    .heightIn(min = 48.dp)
                    .semantics { contentDescription = "View console errors" },
            ) {
                Row(
                    Modifier.fillMaxWidth().padding(horizontal = 12.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    ChatGlyph(ChatIcon.Error, color = palette.danger, glyphSize = 16.dp)
                    Text(
                        "${consoleErrors.size} console ${if (consoleErrors.size == 1) "error" else "errors"}",
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.danger,
                        modifier = Modifier.weight(1f),
                    )
                    Text("Inspect", style = MaterialTheme.typography.labelSmall, color = palette.accent)
                }
            }
        }

        Box(Modifier.weight(1f).fillMaxWidth().background(palette.crust)) {
            when {
                tunnelConnecting -> {
                    Column(
                        Modifier.align(Alignment.Center).padding(24.dp),
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(12.dp),
                    ) {
                        CircularProgressIndicator(color = palette.accent, strokeWidth = 2.5.dp)
                        Text(
                            "Opening encrypted preview tunnel…",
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
                            Text("Preview tunnel error", style = MaterialTheme.typography.titleSmall, color = palette.danger)
                            Text(tunnelError, style = MaterialTheme.typography.bodySmall, color = palette.text)
                            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Button(
                                    onClick = {
                                        showTargetSheet = true
                                        if (connected) onRefreshTargets()
                                    },
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text("Choose server")
                                }
                                OutlinedButton(
                                    onClick = onBackToChat,
                                    modifier = Modifier.heightIn(min = 48.dp),
                                ) {
                                    Text("Back to chat")
                                }
                            }
                        }
                    }
                }
                activeTunnel == null -> {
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
                                    "Connect a local dev server",
                                    style = MaterialTheme.typography.titleSmall,
                                    color = palette.text,
                                )
                            }
                            Text(
                                "Start your app on the connected computer (for example Vite on 5173 or Next.js on 3000), then pick it or enter a localhost port. Traffic stays inside your encrypted SSH tunnel.",
                                style = MaterialTheme.typography.bodySmall,
                                color = palette.subtext,
                            )
                            Button(
                                onClick = {
                                    showTargetSheet = true
                                    if (connected) onRefreshTargets()
                                },
                                enabled = connected,
                                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                            ) {
                                Text("Select server")
                            }
                        }
                    }
                }
                else -> {
                    val activePort = activeTunnel.localPort
                    val baseUrl = activeTunnel.baseUrl
                    key(activePort) {
                        val holder = remember(activePort) { arrayOfNulls<WebView>(1) }
                        var appliedPreset by remember(activePort) { mutableStateOf(viewportPreset) }
                        DisposableEffect(activePort) {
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
                                            blockedNotice = formatBlockedNavigationNotice(targetUrl)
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
                                        }

                                        override fun onPageCommitVisible(view: WebView?, url: String?) {
                                            if (latestViewportPreset == PreviewViewportPreset.DESKTOP &&
                                                view != null &&
                                                isAllowedPreviewNavigation(url, activePort)
                                            ) {
                                                val scale = computeDesktopInitialScale(view.width, view.resources.displayMetrics.density)
                                                view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                            }
                                        }

                                        override fun onPageFinished(view: WebView?, url: String?) {
                                            if (url != null && isAllowedPreviewNavigation(url, activePort)) {
                                                currentLocalUrl = url
                                                if (latestViewportPreset == PreviewViewportPreset.DESKTOP && view != null) {
                                                    val scale = computeDesktopInitialScale(view.width, view.resources.displayMetrics.density)
                                                    view.evaluateJavascript(buildDesktopViewportScript(DESKTOP_VIEWPORT_WIDTH_CSS, scale), null)
                                                }
                                            }
                                            loadProgress = 100
                                        }

                                        override fun onReceivedError(
                                            view: WebView?,
                                            request: WebResourceRequest?,
                                            error: WebResourceError?,
                                        ) {
                                            if (request?.isForMainFrame == true) {
                                                val desc = error?.description?.toString().orEmpty()
                                                pageError = if (desc.isNotBlank()) {
                                                    "Could not load preview ($desc). Check that the dev server is running on ${activeTunnel.target.shortPort}."
                                                } else {
                                                    "Could not load preview on ${activeTunnel.target.shortPort}."
                                                }
                                            }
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
                                    loadUrl(baseUrl)
                                }
                            },
                            update = { view ->
                                val desiredVisibility = if (activeAnnotateBitmap != null) View.INVISIBLE else View.VISIBLE
                                if (view.visibility != desiredVisibility) {
                                    view.visibility = desiredVisibility
                                }
                                if (appliedPreset != viewportPreset) {
                                    appliedPreset = viewportPreset
                                    applyViewportPreset(view, viewportPreset, defaultUserAgent)
                                    view.reload()
                                }
                            },
                        )
                    }
                }
            }
        }

        // Bottom Studio Bar (viewport toggle + Annotate CTA).
        HorizontalDivider(color = palette.hairline)
        Row(
            Modifier
                .fillMaxWidth()
                .background(palette.mantle)
                .padding(horizontal = 12.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            ModexSegmentedControl(
                options = listOf(
                    PreviewViewportPreset.MOBILE to PreviewViewportPreset.MOBILE.label,
                    PreviewViewportPreset.DESKTOP to PreviewViewportPreset.DESKTOP.label,
                ),
                selected = viewportPreset,
                onSelect = { viewportPreset = it },
                enabled = activeTunnel != null && !tunnelConnecting,
                modifier = Modifier.weight(1f),
            )
            Button(
                onClick = {
                    val view = webViewRef ?: return@Button
                    val tunnel = activeTunnel ?: return@Button
                    if (capturing) return@Button
                    capturing = true
                    capturedPageUrl = rewritePreviewUrlToRemote(currentLocalUrl, tunnel.localPort, tunnel.target)
                    capturedViewport = formatPreviewViewportTag(
                        viewWidthPx = view.width,
                        viewHeightPx = view.height,
                        density = view.resources.displayMetrics.density,
                        preset = viewportPreset,
                    )
                    captureWebViewBitmap(view) { bmp ->
                        if (paneDisposed) return@captureWebViewBitmap
                        capturing = false
                        if (bmp != null) {
                            capturedBitmap = bmp
                            onClearAnnotationError()
                        } else {
                            pageError = "Could not capture the preview frame. Wait for the page to render and try again."
                        }
                    }
                },
                enabled = activeTunnel != null && connected && !tunnelConnecting && !capturing && !annotationSending,
                modifier = Modifier.heightIn(min = 48.dp).semantics { contentDescription = "Annotate preview" },
                contentPadding = PaddingValues(horizontal = 16.dp, vertical = 10.dp),
            ) {
                if (capturing) {
                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.base)
                    Spacer(Modifier.width(8.dp))
                    Text("Capturing…")
                } else {
                    ChatGlyph(ChatIcon.Annotate, color = palette.base, glyphSize = 18.dp)
                    Spacer(Modifier.width(6.dp))
                    Text("Annotate")
                }
            }
        }
    }

    if (activeAnnotateBitmap != null) {
        PreviewAnnotationOverlay(
            bitmap = activeAnnotateBitmap,
            pageUrl = capturedPageUrl,
            viewport = capturedViewport,
            consoleErrors = consoleErrors,
            connected = connected,
            sending = annotationSending,
            error = annotationError,
            onCancel = ::dismissAnnotation,
            onSend = { strokes, comment, voiceTranscript, includedErrors ->
                onSendAnnotation(
                    PreviewAnnotationSubmission(
                        bitmap = activeAnnotateBitmap,
                        strokes = strokes,
                        viewport = capturedViewport,
                        pageUrl = capturedPageUrl,
                        comment = comment,
                        voiceTranscript = voiceTranscript,
                        consoleErrors = includedErrors,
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

    if (showConsoleDialog) {
        ModexAlertDialog(
            onDismissRequest = { showConsoleDialog = false },
            title = { Text("Console errors (${consoleErrors.size})") },
            text = {
                Column(
                    Modifier.fillMaxWidth().heightIn(max = 320.dp).verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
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
            },
            confirmButton = {
                TextButton(onClick = { showConsoleDialog = false }) { Text("Close") }
            },
            dismissButton = {
                TextButton(onClick = { consoleErrors = emptyList(); showConsoleDialog = false }) {
                    Text("Clear", color = palette.subtext)
                }
            },
        )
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
            val scalePercent = (computeDesktopInitialScale(view.width, view.resources.displayMetrics.density) * 100f)
                .roundToInt()
                .coerceIn(20, 100)
            view.setInitialScale(scalePercent)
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

    ModexBottomSheet(
        title = "Preview servers",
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
                        description = "Refresh preview servers",
                        color = if (connected && !loading) palette.text else palette.subtext.copy(alpha = 0.5f),
                    )
                }
                TextButton(onClick = onDismiss) { Text("Done", color = palette.accent) }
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

            SheetGroupCard(label = "Running & saved") {
                if (targets.isEmpty() && !loading) {
                    Text(
                        "No local web servers detected yet. Start a dev server on your host or enter a port below.",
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
                            if (target.workspaceMatch) add("This workspace")
                            if (!target.listening) add("Offline")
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
                                        description = "Remove ${target.displayLabel}",
                                        color = palette.subtext,
                                        glyphSize = 18.dp,
                                    )
                                }
                            }
                        }
                    }
                }
            }

            SheetGroupCard(label = "Connect custom port") {
                Column(Modifier.fillMaxWidth().padding(14.dp), verticalArrangement = Arrangement.spacedBy(10.dp)) {
                    ModexTextField(
                        label = "Localhost port or URL",
                        value = portInput,
                        onValueChange = { portInput = it },
                        placeholder = "5173 or http://127.0.0.1:5173",
                        monospace = true,
                        isError = portHasError,
                        supportingText = if (portHasError) "Enter a valid loopback port (1–65535) or http://127.0.0.1:<port>." else null,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Uri),
                    )
                    ModexTextField(
                        label = "Label (optional)",
                        value = labelInput,
                        onValueChange = { labelInput = it.take(80) },
                        placeholder = "Vite dev server",
                    )
                    Button(
                        onClick = {
                            val port = parsedPort ?: return@Button
                            onRegisterPort(port, labelInput.trim())
                        },
                        enabled = connected && parsedPort != null && !loading,
                        modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                    ) {
                        Text("Connect port")
                    }
                }
            }

            if (hasActiveTunnel) {
                OutlinedButton(
                    onClick = onDisconnectTunnel,
                    modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
                ) {
                    Text("Stop active preview tunnel", color = palette.danger)
                }
            }
        }
    }
}

@Composable
internal fun PreviewAnnotationOverlay(
    bitmap: Bitmap,
    pageUrl: String,
    viewport: String,
    consoleErrors: List<PreviewConsoleError>,
    connected: Boolean,
    sending: Boolean,
    error: String,
    onCancel: () -> Unit,
    onSend: (List<PreviewAnnotationStroke>, String, String, List<String>) -> Unit,
) {
    val palette = LocalModexPalette.current
    val strokePalette = remember(palette) {
        listOf(
            palette.danger to "Red",
            palette.accent to "Blue",
            palette.warning to "Yellow",
            palette.success to "Green",
        )
    }
    var selectedColor by remember(palette) { mutableStateOf(palette.danger) }
    val strokes = remember { mutableStateListOf<PreviewAnnotationStroke>() }
    var activeStrokePoints by remember { mutableStateOf<List<NormalizedPoint>>(emptyList()) }
    var comment by remember { mutableStateOf("") }
    var voiceTranscript by remember { mutableStateOf("") }
    var voiceNotice by remember { mutableStateOf("") }
    var includeConsoleErrors by remember(consoleErrors.size) { mutableStateOf(consoleErrors.isNotEmpty()) }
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
            .semantics { contentDescription = "Preview annotation overlay" },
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
                Text("Cancel", color = palette.subtext)
            }
            Text(
                "Annotate",
                style = MaterialTheme.typography.titleMedium,
                fontWeight = FontWeight.SemiBold,
                color = palette.text,
                modifier = Modifier.weight(1f).padding(horizontal = 8.dp),
            )
            IconButton(
                onClick = { if (strokes.isNotEmpty()) strokes.removeAt(strokes.lastIndex) },
                enabled = strokes.isNotEmpty() && !sending,
                modifier = Modifier.size(48.dp),
            ) {
                ChatGlyph(
                    ChatIcon.Undo,
                    description = "Undo stroke",
                    color = if (strokes.isNotEmpty() && !sending) palette.text else palette.subtext.copy(alpha = 0.45f),
                )
            }
            TextButton(
                onClick = { strokes.clear() },
                enabled = strokes.isNotEmpty() && !sending,
                modifier = Modifier.heightIn(min = 48.dp),
            ) {
                Text(
                    "Clear",
                    color = if (strokes.isNotEmpty() && !sending) palette.danger else palette.subtext.copy(alpha = 0.45f),
                )
            }
        }
        HorizontalDivider(color = palette.hairline)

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
                contentDescription = "Captured preview frame",
                contentScale = ContentScale.Fit,
                modifier = Modifier.fillMaxSize(),
            )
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
                        drawCircle(Color(0xCC11111B), radius = widthPx * 0.85f + 2.5f, center = c)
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
                        color = Color(0xCC11111B),
                        style = Stroke(width = widthPx + 5f, cap = StrokeCap.Round, join = StrokeJoin.Round),
                    )
                    drawPath(
                        path = path,
                        color = color,
                        style = Stroke(width = widthPx, cap = StrokeCap.Round, join = StrokeJoin.Round),
                    )
                }

                strokes.forEach { stroke ->
                    drawStrokeList(stroke.points, Color(stroke.colorArgb.toInt()), stroke.strokeWidthFraction)
                }
                if (activeStrokePoints.isNotEmpty()) {
                    drawStrokeList(activeStrokePoints, selectedColor, 0.008f)
                }
            }

            if (strokes.isEmpty() && activeStrokePoints.isEmpty()) {
                Surface(
                    color = palette.base.copy(alpha = 0.88f),
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.hairline),
                    modifier = Modifier.align(Alignment.TopCenter).padding(top = 8.dp),
                ) {
                    Text(
                        "Circle or mark the area to change",
                        Modifier.padding(horizontal = 12.dp, vertical = 6.dp),
                        style = MaterialTheme.typography.labelMedium,
                        color = palette.text,
                    )
                }
            }
        }

        // Bottom feedback controls & voice dictation.
        HorizontalDivider(color = palette.hairline)
        Column(
            Modifier
                .fillMaxWidth()
                .background(palette.base)
                .padding(horizontal = 16.dp, vertical = 10.dp),
            verticalArrangement = Arrangement.spacedBy(10.dp),
        ) {
            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp), verticalAlignment = Alignment.CenterVertically) {
                    strokePalette.forEach { (swatchColor, swatchName) ->
                        val isPicked = swatchColor == selectedColor
                        Box(
                            Modifier
                                .size(48.dp)
                                .clip(CircleShape)
                                .clickable(enabled = !sending, role = Role.RadioButton) { selectedColor = swatchColor }
                                .semantics {
                                    contentDescription = "Ink color $swatchName"
                                    stateDescription = if (isPicked) "Selected" else "Not selected"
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
                if (consoleErrors.isNotEmpty()) {
                    Surface(
                        onClick = { includeConsoleErrors = !includeConsoleErrors },
                        enabled = !sending,
                        color = if (includeConsoleErrors) palette.surface else palette.mantle,
                        shape = RoundedCornerShape(8.dp),
                        border = BorderStroke(0.5.dp, if (includeConsoleErrors) palette.danger else palette.hairline),
                        modifier = Modifier.heightIn(min = 48.dp),
                    ) {
                        Row(
                            Modifier.padding(horizontal = 10.dp, vertical = 6.dp),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            if (includeConsoleErrors) ChatGlyph(ChatIcon.Check, color = palette.danger, glyphSize = 14.dp)
                            Text(
                                "+ ${consoleErrors.size} console ${if (consoleErrors.size == 1) "error" else "errors"}",
                                style = MaterialTheme.typography.labelSmall,
                                color = if (includeConsoleErrors) palette.danger else palette.subtext,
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

            if (voiceTranscript.isNotBlank()) {
                Surface(
                    color = palette.surface,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, palette.accent.copy(alpha = 0.6f)),
                    modifier = Modifier.fillMaxWidth().semantics { contentDescription = "Attached voice note" },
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
                                description = "Clear voice note",
                                color = palette.subtext,
                                glyphSize = 18.dp,
                            )
                        }
                    }
                }
            }

            Row(
                Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
            ) {
                OutlinedTextField(
                    value = comment,
                    onValueChange = { comment = it },
                    placeholder = { Text("Describe what to change…", style = MaterialTheme.typography.bodyMedium) },
                    enabled = !sending,
                    maxLines = 3,
                    shape = RoundedCornerShape(10.dp),
                    colors = modexOutlinedTextFieldColors(),
                    modifier = Modifier.weight(1f).semantics { contentDescription = "Annotation feedback" },
                )
                Surface(
                    onClick = {
                        voiceNotice = ""
                        val intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
                            putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
                            putExtra(RecognizerIntent.EXTRA_PROMPT, "Describe the visual change")
                        }
                        runCatching { voiceLauncher.launch(intent) }.onFailure {
                            voiceNotice = "Voice dictation is unavailable on this device."
                        }
                    },
                    enabled = !sending,
                    color = palette.mantle,
                    shape = RoundedCornerShape(10.dp),
                    border = BorderStroke(0.5.dp, if (voiceTranscript.isNotBlank()) palette.accent else palette.hairline),
                    modifier = Modifier.size(48.dp).semantics { contentDescription = "Voice feedback" },
                ) {
                    Box(contentAlignment = Alignment.Center) {
                        ChatGlyph(
                            ChatIcon.Mic,
                            color = if (voiceTranscript.isNotBlank()) palette.accent else palette.text,
                        )
                    }
                }
            }

            val canSend = connected && !sending && (strokes.isNotEmpty() || comment.isNotBlank() || voiceTranscript.isNotBlank())
            Button(
                onClick = {
                    val errorsToSend = if (includeConsoleErrors) consoleErrors.map { it.message } else emptyList()
                    onSend(strokes.toList(), comment.trim(), voiceTranscript.trim(), errorsToSend)
                },
                enabled = canSend,
                modifier = Modifier.fillMaxWidth().heightIn(min = 48.dp),
            ) {
                if (sending) {
                    CircularProgressIndicator(Modifier.size(16.dp), strokeWidth = 2.dp, color = palette.base)
                    Spacer(Modifier.width(8.dp))
                    Text("Sending…")
                } else {
                    Text("Send to agent")
                }
            }
        }
    }
}
