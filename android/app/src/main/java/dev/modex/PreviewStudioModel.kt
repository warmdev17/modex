package dev.modex

import android.graphics.Bitmap
import android.graphics.Canvas as AndroidCanvas
import android.graphics.Paint
import android.graphics.Path as AndroidPath
import java.io.ByteArrayOutputStream
import java.net.URI
import java.util.Locale
import kotlin.math.max
import kotlin.math.min
import kotlin.math.roundToInt
import org.json.JSONArray
import org.json.JSONObject
import org.json.JSONTokener

internal data class PreviewTarget(
    val id: String,
    val url: String,
    val host: String,
    val port: Int,
    val label: String,
    val source: String,
    val listening: Boolean,
    val workspaceMatch: Boolean = false,
    val process: String = "",
    val workspace: String = "",
) {
    val isRegistered: Boolean get() = source == "registered"
    val shortPort: String get() = ":$port"
    val displayLabel: String
        get() = label.trim().ifBlank {
            process.trim().takeIf { it.isNotBlank() }?.let { "$it · :$port" } ?: "localhost:$port"
        }
}

internal enum class PreviewViewportPreset(val label: String, val wireTag: String) {
    MOBILE("Mobile", "mobile"),
    DESKTOP("Desktop", "desktop"),
}

internal data class PreviewTunnel(
    val target: PreviewTarget,
    val localPort: Int,
    val initialPath: String = "/",
    val navigationNonce: Int = 0,
) {
    val baseUrl: String get() = "http://127.0.0.1:$localPort/"
    val initialUrl: String get() = buildLocalPreviewUrl(localPort, initialPath)
}

internal data class PreviewLoopbackLink(
    val host: String,
    val port: Int,
    val path: String = "/",
)

internal data class PreviewSuggestion(
    val target: PreviewTarget,
    val initialPath: String = "/",
    val mentionedByAgent: Boolean = false,
)

internal data class PreviewConsoleError(
    val message: String,
    val source: String = "",
    val line: Int = 0,
    val timestampMs: Long = 0L,
)

internal data class PreviewNetworkError(
    val method: String,
    val path: String,
    val statusCode: Int,
    val reason: String = "",
    val timestampMs: Long = 0L,
) {
    fun formatSummary(lang: ResolvedLanguage = ModexI18n.current()): String {
        val cleanMethod = method.ifBlank { "GET" }
        return if (statusCode > 0) {
            val suffix = reason.trim().takeIf { it.isNotEmpty() }?.let { " $it" }.orEmpty()
            "$cleanMethod $path -> $statusCode$suffix"
        } else {
            val suffix = reason.trim().takeIf { it.isNotEmpty() }?.let { " ($it)" }.orEmpty()
            "$cleanMethod $path -> ${trNow("Network error", "Lỗi mạng", lang)}$suffix"
        }
    }
}

internal data class NormalizedPoint(val x: Float, val y: Float)

internal data class NormalizedBounds(
    val x: Float,
    val y: Float,
    val w: Float,
    val h: Float,
)

internal data class PreviewInspectedElement(
    val tag: String,
    val selector: String,
    val component: String = "",
    val source: String = "",
    val textSnippet: String = "",
    val bounds: NormalizedBounds,
) {
    val displayTitle: String
        get() = when {
            component.isNotBlank() -> "<$component />"
            selector.isNotBlank() -> selector
            tag.isNotBlank() -> "<$tag>"
            else -> "Selected element"
        }
}

internal data class PreviewAnnotationStroke(
    val points: List<NormalizedPoint>,
    val colorArgb: Long,
    val strokeWidthFraction: Float = 0.008f,
)

internal data class PreviewAnnotationPayload(
    val uploadedPath: String,
    val pageUrl: String,
    val viewport: String,
    val bounds: NormalizedBounds?,
    val comment: String,
    val voiceTranscript: String = "",
    val consoleErrors: List<String> = emptyList(),
    val networkErrors: List<String> = emptyList(),
    val inspectedElement: PreviewInspectedElement? = null,
)

internal data class PreviewAnnotationSubmission(
    val bitmap: Bitmap,
    val strokes: List<PreviewAnnotationStroke>,
    val viewport: String,
    val pageUrl: String,
    val comment: String,
    val voiceTranscript: String = "",
    val consoleErrors: List<String> = emptyList(),
    val networkErrors: List<String> = emptyList(),
    val inspectedElement: PreviewInspectedElement? = null,
)

private const val MAX_CONSOLE_ERRORS = 10
private const val MAX_CONSOLE_ERROR_CHARS = 240
private const val MAX_NETWORK_ERRORS = 10
private const val MAX_NETWORK_ERROR_CHARS = 240
private const val MAX_PREVIEW_PATH_CHARS = 384
private const val MAX_ANNOTATION_EDGE_PX = 1440
private const val MAX_PNG_BYTES = 2 * 1024 * 1024
private const val DEFAULT_ANNOTATION_FALLBACK = "Inspect the highlighted region in the preview screenshot."
internal const val DESKTOP_VIEWPORT_WIDTH_CSS = 1280
internal const val ASK_AGENT_START_APP_PROMPT =
    "Start the local dev server for this project in the background on a localhost port and tell me the URL when it is ready."

private val EXCLUDED_PREVIEW_PORTS = setOf(5037, 5432, 6379, 3306, 27017, 11434, 9222, 49374)
internal val LOOPBACK_URL_EXTRACT_REGEX = Regex(
    """(?i)\bhttp://(?:localhost|127\.0\.0\.1|\[::1\]):\d{1,5}(?:[/?#][^\s`'"<>)\]]*)?""",
)
private val BARE_LOOPBACK_PREFIX_REGEX = Regex("""(?i)^(?:localhost|127\.0\.0\.1|\[::1\]):\d{1,5}(?:[/?#].*)?$""")
private val CONTROL_CHARS_REGEX = Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+")
private val MULTI_SPACE_REGEX = Regex("\\s+")

internal fun computeDesktopInitialScale(viewWidthPx: Int, density: Float): Float {
    val d = if (density > 0f) density else 1f
    val viewDp = if (viewWidthPx > 0) viewWidthPx / d else 412f
    return (viewDp / DESKTOP_VIEWPORT_WIDTH_CSS.toFloat()).coerceIn(0.2f, 1.0f)
}

internal fun buildDesktopViewportScript(
    widthPx: Int = DESKTOP_VIEWPORT_WIDTH_CSS,
    initialScale: Float,
): String {
    val clampedWidth = widthPx.coerceIn(768, 2560)
    val scaleStr = String.format(Locale.US, "%.3f", initialScale.coerceIn(0.1f, 1.0f))
    val relaxed = "width=$clampedWidth, initial-scale=$scaleStr, minimum-scale=0.1, maximum-scale=5.0, user-scalable=yes"
    val locked = "width=$clampedWidth, initial-scale=$scaleStr, minimum-scale=$scaleStr, maximum-scale=$scaleStr, user-scalable=yes"
    return """
        (function(){
          var relaxed = "$relaxed";
          var locked = "$locked";
          var targetW = $clampedWidth;
          if (!window.__modexTouchHooked) {
            window.__modexTouchHooked = true;
            var markInteracted = function(){ window.__modexUserInteracted = true; };
            window.addEventListener('touchstart', markInteracted, { passive: true, once: true });
            window.addEventListener('pointerdown', markInteracted, { passive: true, once: true });
          }
          function setViewport(content){
            var head = document.head || document.getElementsByTagName('head')[0] || document.documentElement;
            if (!head) return;
            var metas = document.querySelectorAll('meta[name="viewport"], meta[name="VIEWPORT"]');
            if (metas.length === 0) {
              var m = document.createElement('meta');
              m.setAttribute('name', 'viewport');
              m.setAttribute('content', content);
              head.appendChild(m);
            } else {
              for (var i = 0; i < metas.length; i++) {
                if (metas[i].getAttribute('content') !== content) {
                  metas[i].setAttribute('content', content);
                }
              }
            }
          }
          function attachObserver(){
            if (window.__modexDesktopViewportObserver) {
              try { window.__modexDesktopViewportObserver.disconnect(); } catch (e) {}
            }
            var head = document.head || document.documentElement;
            if (head && typeof MutationObserver !== 'undefined') {
              var obs = new MutationObserver(function(){ setViewport(relaxed); });
              obs.observe(head, { childList: true, subtree: true, attributes: true, attributeFilter: ['content'] });
              window.__modexDesktopViewportObserver = obs;
            }
          }
          var vvW = window.visualViewport ? window.visualViewport.width : 0;
          var needsClamp = !window.__modexUserInteracted && (!window.__modexDesktopFitApplied || (vvW > 0 && vvW < targetW - 16));
          if (needsClamp) {
            window.__modexDesktopFitApplied = true;
            window.__modexFitPending = true;
            var gen = (window.__modexFitGen || 0) + 1;
            window.__modexFitGen = gen;
            if (window.__modexRelaxTimer) {
              try { clearTimeout(window.__modexRelaxTimer); } catch (e) {}
              window.__modexRelaxTimer = 0;
            }
            if (window.__modexDesktopViewportObserver) {
              try { window.__modexDesktopViewportObserver.disconnect(); } catch (e) {}
            }
            setViewport(locked);
            var relaxedDone = false;
            var finishRelax = function(){
              if (relaxedDone || window.__modexFitGen !== gen) return;
              relaxedDone = true;
              window.__modexFitPending = false;
              setViewport(relaxed);
              attachObserver();
              try { window.dispatchEvent(new Event('resize')); } catch (e) {}
            };
            if (typeof requestAnimationFrame === 'function') {
              requestAnimationFrame(function(){ requestAnimationFrame(finishRelax); });
            }
            window.__modexRelaxTimer = setTimeout(finishRelax, 120);
          } else if (!window.__modexFitPending) {
            setViewport(relaxed);
            attachObserver();
            try { window.dispatchEvent(new Event('resize')); } catch (e) {}
          }
        })();
    """.trimIndent()
}

internal fun formatPreviewViewportTag(
    viewWidthPx: Int,
    viewHeightPx: Int,
    density: Float,
    preset: PreviewViewportPreset,
): String {
    val d = if (density > 0f) density else 1f
    val dpW = (viewWidthPx / d).roundToInt().coerceAtLeast(1)
    val dpH = (viewHeightPx / d).roundToInt().coerceAtLeast(1)
    return when (preset) {
        PreviewViewportPreset.MOBILE -> "${dpW}x${dpH} (${preset.wireTag})"
        PreviewViewportPreset.DESKTOP -> {
            val cssH = (DESKTOP_VIEWPORT_WIDTH_CSS.toDouble() * dpH / dpW).roundToInt().coerceAtLeast(1)
            "${DESKTOP_VIEWPORT_WIDTH_CSS}x${cssH} (${preset.wireTag})"
        }
    }
}

internal fun isValidLoopbackHost(host: String): Boolean =
    host.trim().lowercase(Locale.ROOT) in setOf("127.0.0.1", "localhost", "::1")

internal fun isLocalDeviceHost(host: String): Boolean {
    val clean = host.trim().removePrefix("[").removeSuffix("]").lowercase(Locale.ROOT)
    return clean in setOf("127.0.0.1", "localhost", "::1", "0.0.0.0", "::") ||
        clean.startsWith("127.") ||
        clean.endsWith(".localhost")
}

internal fun parsePreviewPortInput(raw: String): Int? {
    val trimmed = raw.trim()
    if (trimmed.isEmpty() || trimmed.length > 256 || trimmed.any { it.isISOControl() || it.isWhitespace() }) return null
    if (trimmed.all(Char::isDigit)) {
        return trimmed.toIntOrNull()?.takeIf { it in 1..65535 }
    }
    if (trimmed.startsWith(":") && trimmed.length > 1 && trimmed.drop(1).all(Char::isDigit)) {
        return trimmed.drop(1).toIntOrNull()?.takeIf { it in 1..65535 }
    }
    val candidate = if ("://" in trimmed) trimmed else "http://$trimmed"
    return try {
        val uri = URI(candidate)
        val scheme = uri.scheme?.lowercase(Locale.ROOT) ?: return null
        if (scheme != "http" || uri.userInfo != null || !uri.rawQuery.isNullOrEmpty() || !uri.rawFragment.isNullOrEmpty()) return null
        val path = uri.rawPath.orEmpty()
        if (path.isNotEmpty() && path != "/") return null
        val rawHost = uri.host.orEmpty().removePrefix("[").removeSuffix("]")
        if (!isValidLoopbackHost(rawHost)) return null
        uri.port.takeIf { it in 1..65535 }
    } catch (_: Exception) {
        null
    }
}

internal fun readPreviewTarget(item: JSONObject?): PreviewTarget? {
    if (item == null) return null
    val id = item.optCleanString("id")
    val host = item.optCleanString("host").removePrefix("[").removeSuffix("]").lowercase(Locale.ROOT)
    val port = item.optInt("port", -1)
    if (id.isEmpty() || !isValidLoopbackHost(host) || port !in 1..65535) return null
    // Always reconstruct a canonical loopback URL from validated host & port rather than trusting raw wire strings.
    val canonicalUrl = if (host == "::1") "http://[::1]:$port" else "http://$host:$port"
    return PreviewTarget(
        id = id,
        url = canonicalUrl,
        host = host,
        port = port,
        label = item.optCleanString("label", trim = false).replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), " ").trim().take(80),
        source = item.optCleanString("source").ifBlank { "detected" },
        listening = item.optBoolean("listening", false),
        workspaceMatch = item.optBoolean("workspace_match", false),
        process = item.optCleanString("process", trim = false).replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), " ").trim().take(64),
        workspace = item.optCleanString("workspace"),
    )
}

internal fun readPreviewTargets(result: JSONObject): List<PreviewTarget> {
    val array = result.optJSONArray("targets") ?: return emptyList()
    return (0 until array.length()).mapNotNull { idx ->
        readPreviewTarget(array.optJSONObject(idx))
    }
}

internal fun isAllowedPreviewNavigation(url: String?, activeLocalPort: Int): Boolean {
    if (activeLocalPort !in 1..65535 || url.isNullOrBlank()) return false
    if (url.length > 4096 || url.any { it.isISOControl() }) return false
    return try {
        val uri = URI(url)
        val scheme = uri.scheme?.lowercase(Locale.ROOT) ?: return false
        if (scheme != "http" || uri.userInfo != null) return false
        val host = uri.host?.lowercase(Locale.ROOT) ?: return false
        (host == "127.0.0.1" || host == "localhost") && uri.port == activeLocalPort
    } catch (_: Exception) {
        false
    }
}

internal fun isBlockedPreviewSubresourceScheme(url: String?): Boolean {
    if (url.isNullOrBlank()) return false
    val scheme = url.substringBefore(':', missingDelimiterValue = "").trim().lowercase(Locale.ROOT)
    return scheme in setOf("file", "content", "intent", "android-app")
}

/**
 * Defense-in-depth filter for WebViewClient.shouldInterceptRequest:
 * - Always rejects file://, content://, intent://, and android-app:// schemes.
 * - Locks main-frame requests strictly to the active tunnel origin.
 * - Blocks subresource requests targeting any other local loopback host/port (preventing
 *   cross-port loopback probing or CSRF against other services on the phone).
 */
internal fun isAllowedPreviewSubresource(
    url: String?,
    isForMainFrame: Boolean,
    activeLocalPort: Int,
): Boolean {
    if (url.isNullOrBlank() || url.any { it.isISOControl() }) return false
    if (isBlockedPreviewSubresourceScheme(url)) return false
    if (isForMainFrame) return isAllowedPreviewNavigation(url, activeLocalPort)
    return try {
        val uri = URI(url)
        val scheme = uri.scheme?.lowercase(Locale.ROOT).orEmpty()
        if (scheme != "http" && scheme != "https" && scheme != "ws" && scheme != "wss") {
            return scheme in setOf("data", "blob")
        }
        val host = uri.host.orEmpty()
        if (host.isBlank()) return false
        if (isLocalDeviceHost(host)) {
            if (uri.userInfo != null) return false
            val normalizedHost = host.removePrefix("[").removeSuffix("]").lowercase(Locale.ROOT)
            return (scheme == "http" || scheme == "ws") &&
                (normalizedHost == "127.0.0.1" || normalizedHost == "localhost") &&
                uri.port == activeLocalPort
        }
        scheme == "https" || scheme == "wss"
    } catch (_: Exception) {
        false
    }
}

internal fun formatBlockedNavigationNotice(
    rawUrl: String?,
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    val clean = rawUrl.orEmpty().replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), "").trim()
    val fallbackTarget = trNow("external URL", "URL bên ngoài", lang)
    val target = try {
        val uri = URI(clean)
        val host = uri.host?.trim()?.take(60)
        val scheme = uri.scheme?.lowercase(Locale.ROOT)?.take(24)
        when {
            !host.isNullOrBlank() -> host
            !scheme.isNullOrBlank() -> "$scheme:"
            else -> fallbackTarget
        }
    } catch (_: Exception) {
        val scheme = clean.substringBefore(':', missingDelimiterValue = "").lowercase(Locale.ROOT).filter { it.isLetterOrDigit() || it == '-' }.take(24)
        if (scheme.isNotEmpty()) "$scheme:" else fallbackTarget
    }
    return trNow(
        "Blocked external navigation in preview: $target",
        "Đã chặn điều hướng ra ngoài trong bản xem trước: $target",
        lang,
    )
}

internal fun rewritePreviewUrlToRemote(localUrl: String?, activeLocalPort: Int, remoteTarget: PreviewTarget): String {
    val fallback = remoteTarget.url.trimEnd('/')
    if (localUrl.isNullOrBlank() || !isAllowedPreviewNavigation(localUrl, activeLocalPort)) return fallback
    return try {
        val uri = URI(localUrl)
        val path = uri.rawPath.orEmpty()
        val query = uri.rawQuery?.takeIf { it.isNotEmpty() }?.let { "?$it" }.orEmpty()
        val fragment = uri.rawFragment?.takeIf { it.isNotEmpty() }?.let { "#$it" }.orEmpty()
        val suffix = when {
            path == "/" && query.isEmpty() && fragment.isEmpty() -> ""
            else -> "$path$query$fragment"
        }
        val combined = "$fallback$suffix".filter { !it.isISOControl() }
        if (combined.length > 512) combined.take(512) else combined
    } catch (_: Exception) {
        fallback
    }
}

internal fun mapPointToNormalizedImage(
    xPx: Float,
    yPx: Float,
    imageLeft: Float,
    imageTop: Float,
    imageWidth: Float,
    imageHeight: Float,
    clamp: Boolean = false,
): NormalizedPoint? {
    if (imageWidth <= 0f || imageHeight <= 0f) return null
    val nx = (xPx - imageLeft) / imageWidth
    val ny = (yPx - imageTop) / imageHeight
    if (!clamp && (nx < 0f || nx > 1f || ny < 0f || ny > 1f)) return null
    return NormalizedPoint(nx.coerceIn(0f, 1f), ny.coerceIn(0f, 1f))
}

internal fun computeAnnotationBounds(
    strokes: List<PreviewAnnotationStroke>,
    padding: Float = 0.015f,
): NormalizedBounds? {
    var minX = Float.POSITIVE_INFINITY
    var minY = Float.POSITIVE_INFINITY
    var maxX = Float.NEGATIVE_INFINITY
    var maxY = Float.NEGATIVE_INFINITY
    var count = 0
    for (stroke in strokes) {
        for (pt in stroke.points) {
            if (pt.x.isNaN() || pt.y.isNaN() || pt.x.isInfinite() || pt.y.isInfinite()) continue
            minX = min(minX, pt.x.coerceIn(0f, 1f))
            minY = min(minY, pt.y.coerceIn(0f, 1f))
            maxX = max(maxX, pt.x.coerceIn(0f, 1f))
            maxY = max(maxY, pt.y.coerceIn(0f, 1f))
            count++
        }
    }
    if (count == 0) return null
    val pad = padding.coerceIn(0f, 0.1f)
    val left = (minX - pad).coerceIn(0f, 0.99f)
    val top = (minY - pad).coerceIn(0f, 0.99f)
    val right = (maxX + pad).coerceIn((left + 0.01f).coerceAtMost(1f), 1f)
    val bottom = (maxY + pad).coerceIn((top + 0.01f).coerceAtMost(1f), 1f)
    val w = (right - left).coerceIn(0.01f, 1f - left)
    val h = (bottom - top).coerceIn(0.01f, 1f - top)
    return NormalizedBounds(left, top, w, h)
}

internal fun appendConsoleError(
    existing: List<PreviewConsoleError>,
    message: String,
    source: String = "",
    line: Int = 0,
    nowMs: Long = System.currentTimeMillis(),
): List<PreviewConsoleError> {
    val cleanMsg = message.replace(CONTROL_CHARS_REGEX, " ").trim().take(MAX_CONSOLE_ERROR_CHARS)
    if (cleanMsg.isEmpty()) return existing
    val cleanSource = source.replace(CONTROL_CHARS_REGEX, "").trim().take(120)
    if (existing.lastOrNull()?.let { it.message == cleanMsg && it.source == cleanSource } == true) return existing
    val next = existing + PreviewConsoleError(cleanMsg, cleanSource, line.coerceAtLeast(0), nowMs)
    return if (next.size > MAX_CONSOLE_ERRORS) next.takeLast(MAX_CONSOLE_ERRORS) else next
}

internal fun sanitizePreviewPath(rawPath: String?): String {
    val clean = rawPath.orEmpty().replace(CONTROL_CHARS_REGEX, "").trim()
    if (clean.isEmpty()) return "/"
    val withSlash = when {
        clean.startsWith("/") -> clean
        clean.startsWith("?") || clean.startsWith("#") -> "/$clean"
        else -> "/$clean"
    }
    return withSlash.take(MAX_PREVIEW_PATH_CHARS)
}

internal fun buildLocalPreviewUrl(localPort: Int, path: String = "/"): String {
    val safePath = sanitizePreviewPath(path)
    return "http://127.0.0.1:$localPort$safePath"
}

internal fun parseLocalPreviewUrl(raw: String): PreviewLoopbackLink? {
    val trimmed = raw.trim()
    if (trimmed.isEmpty() || trimmed.length > 512 || trimmed.any { it.isISOControl() || it.isWhitespace() }) return null
    val candidate = when {
        "://" in trimmed -> trimmed
        BARE_LOOPBACK_PREFIX_REGEX.matches(trimmed) -> "http://$trimmed"
        else -> return null
    }
    return try {
        val uri = URI(candidate)
        val scheme = uri.scheme?.lowercase(Locale.ROOT) ?: return null
        if (scheme != "http" || uri.userInfo != null) return null
        val host = uri.host.orEmpty().removePrefix("[").removeSuffix("]").lowercase(Locale.ROOT)
        if (!isValidLoopbackHost(host)) return null
        val port = uri.port
        if (port !in 1..65535 || port in EXCLUDED_PREVIEW_PORTS) return null
        val pathPart = uri.rawPath.orEmpty().ifEmpty { "/" }
        val queryPart = uri.rawQuery?.takeIf { it.isNotEmpty() }?.let { "?$it" }.orEmpty()
        val fragmentPart = uri.rawFragment?.takeIf { it.isNotEmpty() }?.let { "#$it" }.orEmpty()
        val fullPath = sanitizePreviewPath("$pathPart$queryPart$fragmentPart")
        PreviewLoopbackLink(host = host, port = port, path = fullPath)
    } catch (_: Exception) {
        null
    }
}

internal fun extractLoopbackLinksFromText(text: String): List<PreviewLoopbackLink> {
    if (text.isBlank()) return emptyList()
    val tail = if (text.length > 8192) text.takeLast(8192) else text
    val seen = LinkedHashSet<Pair<Int, String>>()
    val out = mutableListOf<PreviewLoopbackLink>()
    for (match in LOOPBACK_URL_EXTRACT_REGEX.findAll(tail)) {
        val cleaned = match.value.trimEnd('.', ',', ';', ':', '!', '?', ')', ']', '`')
        val parsed = parseLocalPreviewUrl(cleaned) ?: continue
        if (seen.add(parsed.port to parsed.path)) {
            out += parsed
        }
    }
    return out
}

private val NON_ASSISTANT_ROLES = setOf("You", "command", "web", "file_change", "reasoning", "agent_activity")

internal fun latestAssistantPreviewLinks(messages: List<ChatEntry>): List<PreviewLoopbackLink> {
    val latest = messages.lastOrNull { entry ->
        entry.role !in NON_ASSISTANT_ROLES && entry.text.isNotBlank()
    } ?: return emptyList()
    return extractLoopbackLinksFromText(latest.text)
}

internal fun latestOrchestratorPreviewLinks(run: OrchestratorRun?): List<PreviewLoopbackLink> {
    if (run == null) return emptyList()
    val seen = LinkedHashMap<Pair<Int, String>, PreviewLoopbackLink>()
    fun collect(raw: String) {
        if (raw.isBlank()) return
        for (link in extractLoopbackLinksFromText(raw)) {
            seen.putIfAbsent(link.port to link.path, link)
        }
    }
    collect(run.finalSummary)
    val latestAgentStep = run.steps.lastOrNull { step ->
        step.role != "user" && step.output.isNotBlank()
    }
    if (latestAgentStep != null) {
        collect(latestAgentStep.output)
    }
    return seen.values.toList()
}

private const val EPHEMERAL_PREVIEW_PORT_START = 32768

private val AUTO_PREVIEW_NOISE_PROCESSES = setOf(
    "netsimd",
    "emulator",
    "emulator-check",
    "crashpad_handler",
    "crashpad_handle",
    "adb",
    "sshd",
    "sshd-session",
    "ssh",
    "socat",
    "gradle",
    "kotlinc",
    "javac",
    "cloudflared",
    "kdeconnectd",
    "prettierd",
    "eslint_d",
    "tsserver",
    "gopls",
    "rust-analyzer",
)

internal fun isAutoPreviewNoiseTarget(target: PreviewTarget): Boolean {
    if (target.isRegistered) return false
    if (target.port >= EPHEMERAL_PREVIEW_PORT_START) return true
    val proc = target.process.trim().lowercase(Locale.ROOT)
    if (proc.isEmpty()) return false
    return proc in AUTO_PREVIEW_NOISE_PROCESSES ||
        proc.startsWith("qemu-system") ||
        proc.startsWith("emulator") ||
        proc.startsWith("language_server")
}

internal fun dismissPortOnTunnelClose(
    dismissedPorts: Set<Int>,
    tunnel: PreviewTunnel?,
    dismissPort: Boolean,
): Set<Int> {
    if (!dismissPort) return dismissedPorts
    val port = tunnel?.target?.port ?: return dismissedPorts
    return if (port in 1..65535) dismissedPorts + port else dismissedPorts
}

internal fun resolveAutoPreviewSuggestion(
    targets: List<PreviewTarget>,
    activeTunnel: PreviewTunnel?,
    dismissedPorts: Set<Int>,
    recentLinks: List<PreviewLoopbackLink>,
): PreviewSuggestion? {
    if (activeTunnel != null || targets.isEmpty()) return null
    val mentionedPaths = linkedMapOf<Int, String>()
    val mentionOrder = mutableListOf<Int>()
    for (link in recentLinks) {
        mentionedPaths[link.port] = link.path
        mentionOrder.remove(link.port)
        mentionOrder += link.port
    }
    val eligible = targets.filter { target ->
        val mentioned = target.port in mentionedPaths
        target.listening &&
            target.port !in dismissedPorts &&
            (target.workspaceMatch || mentioned) &&
            (mentioned || !isAutoPreviewNoiseTarget(target))
    }
    if (eligible.isEmpty()) return null
    val chosen = mentionOrder.asReversed().firstNotNullOfOrNull { port ->
        eligible.firstOrNull { it.port == port }
    } ?: eligible.first()
    val mentioned = chosen.port in mentionedPaths
    return PreviewSuggestion(
        target = chosen,
        initialPath = mentionedPaths[chosen.port] ?: "/",
        mentionedByAgent = mentioned,
    )
}

internal fun normalizePreviewRouteInput(raw: String, activeLocalPort: Int): String? {
    if (activeLocalPort !in 1..65535) return null
    val trimmed = raw.trim()
    if (trimmed.any { it.isISOControl() }) return null
    if (trimmed.isEmpty()) return "http://127.0.0.1:$activeLocalPort/"
    val candidate = when {
        "://" in trimmed || BARE_LOOPBACK_PREFIX_REGEX.matches(trimmed) -> {
            val parsed = parseLocalPreviewUrl(trimmed) ?: return null
            buildLocalPreviewUrl(activeLocalPort, parsed.path)
        }
        trimmed.startsWith("//") -> return null
        Regex("^[A-Za-z][A-Za-z0-9+.-]*:").containsMatchIn(trimmed) -> return null
        else -> buildLocalPreviewUrl(activeLocalPort, trimmed)
    }
    return candidate.takeIf { isAllowedPreviewNavigation(it, activeLocalPort) }
}

internal fun formatCompactPreviewPath(remoteUrl: String, target: PreviewTarget): String {
    val fallback = ":${target.port}"
    if (remoteUrl.isBlank()) return fallback
    return try {
        val uri = URI(remoteUrl)
        val path = uri.rawPath.orEmpty()
        val query = uri.rawQuery?.takeIf { it.isNotEmpty() }?.let { "?$it" }.orEmpty()
        val fragment = uri.rawFragment?.takeIf { it.isNotEmpty() }?.let { "#$it" }.orEmpty()
        val suffix = when {
            (path.isEmpty() || path == "/") && query.isEmpty() && fragment.isEmpty() -> ""
            else -> "$path$query$fragment"
        }
        "$fallback$suffix"
    } catch (_: Exception) {
        fallback
    }
}

internal fun buildElementInspectScript(normX: Float, normY: Float): String {
    val nx = String.format(Locale.US, "%.4f", normX.coerceIn(0f, 1f))
    val ny = String.format(Locale.US, "%.4f", normY.coerceIn(0f, 1f))
    return """
        (function(){
          try {
            var vv = window.visualViewport;
            var vw = (vv && vv.width > 0) ? vv.width : (window.innerWidth || document.documentElement.clientWidth || 1);
            var vh = (vv && vv.height > 0) ? vv.height : (window.innerHeight || document.documentElement.clientHeight || 1);
            var ox = (vv && typeof vv.offsetLeft === 'number') ? vv.offsetLeft : 0;
            var oy = (vv && typeof vv.offsetTop === 'number') ? vv.offsetTop : 0;
            var cx = ox + ($nx) * vw;
            var cy = oy + ($ny) * vh;
            var el = document.elementFromPoint(cx, cy);
            if (!el || el === document.documentElement || el === document.body) return null;
            var rect = el.getBoundingClientRect();
            if (!rect || rect.width <= 0 || rect.height <= 0) return null;

            function cleanText(s, maxLen) {
              return String(s || '').replace(/[\r\n\t\x00-\x1f\x7f]+/g, ' ').replace(/\s+/g, ' ').trim().slice(0, maxLen);
            }

            function buildSelector(node) {
              var parts = [];
              var cur = node;
              for (var depth = 0; depth < 4 && cur && cur.nodeType === 1 && cur !== document.body && cur !== document.documentElement; depth++) {
                var tag = (cur.tagName || '').toLowerCase();
                if (!tag) break;
                if (cur.id && /^[A-Za-z_][A-Za-z0-9_:-]{0,40}$/.test(cur.id)) {
                  parts.unshift(tag + '#' + cur.id);
                  break;
                }
                var tid = cur.getAttribute && cur.getAttribute('data-testid');
                if (tid && tid.length <= 48 && !/["\\\r\n]/.test(tid)) {
                  parts.unshift(tag + '[data-testid="' + tid + '"]');
                  break;
                }
                var seg = tag;
                if (typeof cur.className === 'string' && cur.className.trim()) {
                  var cls = cur.className.trim().split(/\s+/).filter(function(c){
                    return c.length > 0 && c.length <= 32 && /^[A-Za-z_-][A-Za-z0-9_-]*$/.test(c);
                  }).slice(0, 2);
                  if (cls.length) seg += '.' + cls.join('.');
                }
                if (cur.parentElement) {
                  var same = 0, idx = 1;
                  var sibs = cur.parentElement.children;
                  for (var i = 0; i < sibs.length; i++) {
                    if (sibs[i].tagName === cur.tagName) {
                      same++;
                      if (sibs[i] === cur) idx = same;
                    }
                  }
                  if (same > 1) seg += ':nth-of-type(' + idx + ')';
                }
                parts.unshift(seg);
                cur = cur.parentElement;
              }
              return parts.join(' > ');
            }

            var skipNames = {
              InnerLayoutRouter:1, OuterLayoutRouter:1, RenderFromTemplateContext:1,
              ScrollAndFocusHandler:1, ErrorBoundary:1, ErrorBoundaryHandler:1,
              LoadingBoundary:1, NotFoundBoundary:1, RedirectBoundary:1, HotReload:1,
              AppRouter:1, Router:1, Suspense:1, Fragment:1, Provider:1, Consumer:1,
              ServerRoot:1, RootErrorBoundary:1, TemplateContext:1
            };

            function parseDebugStack(stack) {
              if (typeof stack !== 'string') return '';
              var lines = stack.split('\n');
              for (var i = 0; i < lines.length; i++) {
                var line = lines[i];
                if (!line || line.indexOf('node_modules') >= 0) continue;
                var m = line.match(/(?:webpack-internal:\/\/\/[^/]*\/|\(?https?:\/\/[^/]+\/|file:\/\/)?([A-Za-z0-9_./@-]+\.(?:tsx|ts|jsx|js|vue|svelte|astro)):(\d+)/);
                if (m && m[1]) return m[1] + ':' + m[2];
              }
              return '';
            }

            var component = '';
            var source = '';
            var probe = el;
            for (var hop = 0; hop < 8 && probe && (!component || !source); hop++) {
              var keys = Object.keys(probe);
              for (var k = 0; k < keys.length; k++) {
                var key = keys[k];
                if (key.indexOf('__reactFiber$') === 0 || key.indexOf('__reactInternalInstance$') === 0) {
                  var fiber = probe[key];
                  for (var f = 0; f < 24 && fiber; f++) {
                    if (!source && fiber._debugSource && fiber._debugSource.fileName) {
                      source = fiber._debugSource.fileName + (fiber._debugSource.lineNumber ? ':' + fiber._debugSource.lineNumber : '');
                    }
                    if (!source && fiber._debugStack) {
                      source = parseDebugStack(typeof fiber._debugStack === 'string' ? fiber._debugStack : fiber._debugStack.stack);
                    }
                    var t = fiber.type;
                    var nm = '';
                    if (typeof t === 'function') nm = t.displayName || t.name || '';
                    else if (t && typeof t === 'object') nm = t.displayName || (t.render && (t.render.displayName || t.render.name)) || (t.type && (t.type.displayName || t.type.name)) || '';
                    if (!component && nm && nm.length <= 64 && !skipNames[nm] && /^[A-Z]/.test(nm)) {
                      component = nm;
                    }
                    if (component && source) break;
                    fiber = fiber.return;
                  }
                  break;
                }
              }
              if (!component && probe.__vueParentComponent && probe.__vueParentComponent.type) {
                var vt = probe.__vueParentComponent.type;
                component = vt.__name || vt.name || '';
                if (!source && vt.__file) source = vt.__file;
              }
              if (!source && probe.__svelte_meta && probe.__svelte_meta.loc && probe.__svelte_meta.loc.file) {
                var loc = probe.__svelte_meta.loc;
                source = loc.file + (loc.line ? ':' + (loc.line + 1) : '');
              }
              if (!source && probe.getAttribute) {
                source = probe.getAttribute('data-source') || probe.getAttribute('data-loc') || probe.getAttribute('data-astro-source-file') || '';
              }
              probe = probe.parentElement;
            }

            var bx = Math.max(0, Math.min(0.99, (rect.left - ox) / vw));
            var by = Math.max(0, Math.min(0.99, (rect.top - oy) / vh));
            var br = Math.max(bx + 0.01, Math.min(1, (rect.right - ox) / vw));
            var bb = Math.max(by + 0.01, Math.min(1, (rect.bottom - oy) / vh));
            var snippet = cleanText(el.innerText || el.getAttribute('aria-label') || el.getAttribute('placeholder') || el.getAttribute('alt') || '', 80);

            return JSON.stringify({
              tag: cleanText((el.tagName || '').toLowerCase(), 24),
              selector: cleanText(buildSelector(el), 180),
              component: cleanText(component, 80),
              source: cleanText(source, 200),
              textSnippet: snippet,
              bounds: { x: bx, y: by, w: Math.max(0.01, br - bx), h: Math.max(0.01, bb - by) }
            });
          } catch (e) {
            return null;
          }
        })();
    """.trimIndent()
}

private fun cleanInlineField(raw: String, maxLen: Int): String =
    raw.replace(CONTROL_CHARS_REGEX, " ").replace(MULTI_SPACE_REGEX, " ").trim().take(maxLen)

internal fun parseInspectedElementJson(rawEvaluateResult: String?): PreviewInspectedElement? {
    val trimmed = rawEvaluateResult?.trim().orEmpty()
    if (trimmed.isEmpty() || trimmed == "null" || trimmed == "undefined") return null
    return try {
        val unwrapped = JSONTokener(trimmed).nextValue()
        val obj = when (unwrapped) {
            is JSONObject -> unwrapped
            is String -> {
                val inner = unwrapped.trim()
                if (inner.isEmpty() || inner == "null") return null
                JSONObject(inner)
            }
            else -> return null
        }
        val b = obj.optJSONObject("bounds") ?: return null
        val x = b.optDouble("x", Double.NaN).toFloat()
        val y = b.optDouble("y", Double.NaN).toFloat()
        val w = b.optDouble("w", Double.NaN).toFloat()
        val h = b.optDouble("h", Double.NaN).toFloat()
        if (!x.isFinite() || !y.isFinite() || !w.isFinite() || !h.isFinite() || w <= 0f || h <= 0f) return null
        val left = x.coerceIn(0f, 0.99f)
        val top = y.coerceIn(0f, 0.99f)
        val clampedW = w.coerceIn(0.01f, 1f - left)
        val clampedH = h.coerceIn(0.01f, 1f - top)
        val tag = cleanInlineField(obj.optCleanString("tag", trim = false), 24)
        val selector = cleanInlineField(obj.optCleanString("selector", trim = false), 180)
        val component = cleanInlineField(obj.optCleanString("component", trim = false), 80)
        val source = cleanInlineField(obj.optCleanString("source", trim = false), 200)
        val textSnippet = cleanInlineField(obj.optCleanString("textSnippet", trim = false), 80)
        if (tag.isEmpty() && selector.isEmpty() && component.isEmpty()) return null
        PreviewInspectedElement(
            tag = tag,
            selector = selector,
            component = component,
            source = source,
            textSnippet = textSnippet,
            bounds = NormalizedBounds(left, top, clampedW, clampedH),
        )
    } catch (_: Exception) {
        null
    }
}

internal fun shortenInspectSource(source: String, workspace: String = ""): String {
    var clean = cleanInlineField(source, 200)
    if (clean.isEmpty()) return ""
    clean = clean.removePrefix("file://")
    clean = clean.replace(Regex("""^webpack-internal:///[^/]+/\./"""), "")
    clean = clean.replace(Regex("""^\([^)]+\)/\./"""), "")
    val ws = workspace.trim().trimEnd('/')
    if (ws.isNotEmpty() && clean.startsWith("$ws/")) {
        clean = clean.removePrefix("$ws/")
    }
    return clean.removePrefix("./")
}

internal fun sanitizeNetworkErrorPath(rawUrl: String?, activeLocalPort: Int): String {
    val clean = rawUrl.orEmpty().replace(CONTROL_CHARS_REGEX, "").trim()
    if (clean.isEmpty()) return ""
    // Strip query and fragment upfront so malformed query chars (e.g. unescaped JSON braces)
    // never force a fallback that leaks credentials or tokens.
    val withoutQuery = clean.substringBefore('?').substringBefore('#')
    val schemeSep = withoutQuery.indexOf("://")
    if (schemeSep < 0) {
        val colon = withoutQuery.indexOf(':')
        if (colon > 0) {
            val opaqueScheme = withoutQuery.substring(0, colon).lowercase(Locale.ROOT)
            if (opaqueScheme in setOf("data", "blob", "javascript", "file", "content", "about", "mailto")) {
                return "$opaqueScheme:"
            }
        }
        return withoutQuery.take(160)
    }
    val rawScheme = withoutQuery.substring(0, schemeSep).lowercase(Locale.ROOT)
    if (rawScheme !in setOf("http", "https", "ws", "wss")) {
        return "$rawScheme:"
    }
    val afterScheme = withoutQuery.substring(schemeSep + 3)
    val slashIdx = afterScheme.indexOf('/')
    val rawAuthority = if (slashIdx >= 0) afterScheme.substring(0, slashIdx) else afterScheme
    val rawPath = if (slashIdx >= 0) afterScheme.substring(slashIdx).ifBlank { "/" } else "/"
    // Always strip any userinfo (everything up to the last '@' in the authority component).
    val cleanAuthority = rawAuthority.substringAfterLast('@')
    val scrubbed = "$rawScheme://$cleanAuthority$rawPath"
    return try {
        val uri = URI(scrubbed)
        val scheme = uri.scheme?.lowercase(Locale.ROOT).orEmpty()
        val host = uri.host.orEmpty().removePrefix("[").removeSuffix("]").lowercase(Locale.ROOT)
        val path = uri.rawPath.orEmpty().ifBlank { "/" }
        val sameOriginLoopback = scheme == "http" &&
            (host == "127.0.0.1" || host == "localhost") &&
            uri.port == activeLocalPort
        val formatted = if (sameOriginLoopback) {
            path
        } else if (scheme.isNotEmpty() && host.isNotEmpty()) {
            val portSuffix = if (uri.port > 0) ":${uri.port}" else ""
            "$scheme://$host$portSuffix$path"
        } else {
            path
        }
        formatted.take(160)
    } catch (_: Exception) {
        scrubbed.take(160)
    }
}

internal fun appendNetworkError(
    existing: List<PreviewNetworkError>,
    method: String,
    rawUrl: String?,
    activeLocalPort: Int,
    statusCode: Int,
    reason: String = "",
    nowMs: Long = System.currentTimeMillis(),
): List<PreviewNetworkError> {
    val cleanPath = sanitizeNetworkErrorPath(rawUrl, activeLocalPort)
    if (cleanPath.isEmpty()) return existing
    if (statusCode == 404 && cleanPath.equals("/favicon.ico", ignoreCase = true)) return existing
    val cleanMethod = method.trim().uppercase(Locale.ROOT).filter { it.isLetter() }.take(12).ifEmpty { "GET" }
    val cleanReason = cleanInlineField(reason, 80)
    if (existing.lastOrNull()?.let { it.method == cleanMethod && it.path == cleanPath && it.statusCode == statusCode } == true) {
        return existing
    }
    val next = existing + PreviewNetworkError(
        method = cleanMethod,
        path = cleanPath,
        statusCode = statusCode.coerceAtLeast(0),
        reason = cleanReason,
        timestampMs = nowMs,
    )
    return if (next.size > MAX_NETWORK_ERRORS) next.takeLast(MAX_NETWORK_ERRORS) else next
}

internal fun formatInspectedElementLine(element: PreviewInspectedElement, workspace: String = ""): String {
    val shortSource = shortenInspectSource(element.source, workspace)
    val head = buildString {
        append("Target element: ")
        append(element.displayTitle)
        if (shortSource.isNotEmpty()) append(" ($shortSource)")
        if (element.selector.isNotEmpty() && element.selector != element.displayTitle) {
            append(" · selector: ${element.selector}")
        }
        if (element.textSnippet.isNotEmpty()) {
            append(" · text: \"${element.textSnippet}\"")
        }
    }
    return head
}

internal fun shouldMarkPreviewUpdatedAfterRestore(
    outcome: CheckpointRestoreOutcome,
    hasActiveTunnel: Boolean,
): Boolean = hasActiveTunnel && (outcome.filesAdded + outcome.filesModified + outcome.filesDeleted) > 0

private fun annotationContextText(payload: PreviewAnnotationPayload): String {
    val lines = buildList {
        payload.inspectedElement?.let { el ->
            add(formatInspectedElementLine(el))
        }
        if (payload.consoleErrors.isNotEmpty()) {
            val formattedErrors = payload.consoleErrors.take(5).joinToString("\n") { "- ${it.trim().take(MAX_CONSOLE_ERROR_CHARS)}" }
            add("Console errors:\n$formattedErrors")
        }
        if (payload.networkErrors.isNotEmpty()) {
            val formattedNet = payload.networkErrors.take(5).joinToString("\n") { "- ${it.trim().take(MAX_NETWORK_ERROR_CHARS)}" }
            add("Network errors:\n$formattedNet")
        }
    }
    return if (lines.isNotEmpty()) {
        lines.joinToString("\n\n")
    } else if (payload.comment.trim().isEmpty() && payload.voiceTranscript.trim().isEmpty()) {
        DEFAULT_ANNOTATION_FALLBACK
    } else {
        ""
    }
}

internal fun buildPreviewAnnotationParts(payload: PreviewAnnotationPayload): JSONArray {
    val parts = JSONArray()
    val trimmedComment = payload.comment.trim()
    val cleanVoice = payload.voiceTranscript.trim()
    if (trimmedComment.isNotEmpty()) {
        parts.put(
            JSONObject()
                .put("type", "text")
                .put("text", trimmedComment),
        )
    } else if (cleanVoice.isNotEmpty()) {
        parts.put(
            JSONObject()
                .put("type", "voice_note")
                .put("transcript", cleanVoice),
        )
    }
    val contextNote = annotationContextText(payload)
    val effectiveBounds = payload.bounds ?: payload.inspectedElement?.bounds
    val annotation = JSONObject()
        .put("type", "annotation")
        .put("path", payload.uploadedPath)
    if (contextNote.isNotEmpty()) annotation.put("text", contextNote)
    val cleanUrl = payload.pageUrl.trim().filter { !it.isISOControl() }.take(512)
    if (cleanUrl.isNotEmpty()) annotation.put("url", cleanUrl)
    val cleanViewport = payload.viewport.trim().filter { !it.isISOControl() }.take(64)
    if (cleanViewport.isNotEmpty()) annotation.put("viewport", cleanViewport)
    effectiveBounds?.let { b ->
        annotation.put(
            "bounds",
            JSONObject()
                .put("x", b.x.toDouble())
                .put("y", b.y.toDouble())
                .put("w", b.w.toDouble())
                .put("h", b.h.toDouble()),
        )
    }
    parts.put(annotation)
    if (trimmedComment.isNotEmpty() && cleanVoice.isNotEmpty()) {
        parts.put(
            JSONObject()
                .put("type", "voice_note")
                .put("transcript", cleanVoice),
        )
    }
    return parts
}

internal fun formatLocalPreviewDisplayText(payload: PreviewAnnotationPayload): String {
    val blocks = mutableListOf<String>()
    val trimmedComment = payload.comment.trim()
    val cleanVoice = payload.voiceTranscript.trim()
    if (trimmedComment.isNotEmpty()) {
        blocks += trimmedComment
    } else if (cleanVoice.isNotEmpty()) {
        blocks += "[Voice note] $cleanVoice"
    }
    val effectiveBounds = payload.bounds ?: payload.inspectedElement?.bounds
    val header = buildString {
        append("[Visual annotation")
        val cleanUrl = payload.pageUrl.trim()
        if (cleanUrl.isNotEmpty()) append(" url=$cleanUrl")
        effectiveBounds?.let { b ->
            append(String.format(Locale.US, " region=(%.2f,%.2f,%.2f,%.2f)", b.x, b.y, b.w, b.h))
        }
        val cleanViewport = payload.viewport.trim()
        if (cleanViewport.isNotEmpty()) append(" viewport=$cleanViewport")
        append("]")
    }
    val note = annotationContextText(payload)
    blocks += if (note.isNotEmpty()) "$header $note" else header
    if (trimmedComment.isNotEmpty() && cleanVoice.isNotEmpty()) {
        blocks += "[Voice note] $cleanVoice"
    }
    return blocks.joinToString("\n\n")
}

internal fun explainPreviewError(
    detail: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = when {
    detail.contains("reserved by Modex", ignoreCase = true) || detail.contains("system daemons", ignoreCase = true) ->
        trNow(
            "That port is reserved by Modex or local host services. Choose your app's dev-server port instead.",
            "Cổng này được Modex hoặc dịch vụ hệ thống dùng riêng. Hãy chọn cổng dev server của ứng dụng.",
            lang,
        )
    detail.contains("loopback", ignoreCase = true) ->
        trNow(
            "Preview only supports local host loopback servers (127.0.0.1, localhost, or ::1).",
            "Bản xem trước chỉ hỗ trợ máy chủ loopback cục bộ (127.0.0.1, localhost hoặc ::1).",
            lang,
        )
    detail.contains("registry limit", ignoreCase = true) ->
        trNow(
            "Preview target limit reached (32). Remove an unused server before adding another.",
            "Đã đạt giới hạn 32 máy chủ xem trước. Hãy xóa bớt máy chủ không dùng trước khi thêm mới.",
            lang,
        )
    detail.contains("forwarding", ignoreCase = true) || detail.contains("administratively prohibited", ignoreCase = true) ->
        trNow(
            "SSH local port forwarding was refused by the host. Check AllowTcpForwarding in sshd_config.",
            "Máy chủ đã từ chối chuyển tiếp cổng SSH cục bộ. Hãy kiểm tra AllowTcpForwarding trong sshd_config.",
            lang,
        )
    detail.contains("Disconnected", ignoreCase = true) || detail.contains("not ready", ignoreCase = true) ->
        trNow(
            "Reconnect to the host before opening live preview.",
            "Hãy kết nối lại máy chủ trước khi mở bản xem trước trực tiếp.",
            lang,
        )
    else ->
        trNow(
            "Preview request failed. Check that your dev server is running on the host and try again.",
            "Yêu cầu xem trước thất bại. Kiểm tra xem dev server có đang chạy trên máy chủ không rồi thử lại.",
            lang,
        )
}

/**
 * Scales the captured WebView bitmap down to <= 1440px max edge, draws crisp haloed Mocha
 * annotation strokes onto a fresh copy, and encodes to PNG (falling back to JPEG 90 if > 2 MiB).
 */
internal fun composeAnnotatedBitmapBytes(
    source: Bitmap,
    strokes: List<PreviewAnnotationStroke>,
): Pair<ByteArray, String> {
    val srcW = source.width.coerceAtLeast(1)
    val srcH = source.height.coerceAtLeast(1)
    val maxEdge = max(srcW, srcH)
    val scale = if (maxEdge > MAX_ANNOTATION_EDGE_PX) MAX_ANNOTATION_EDGE_PX.toFloat() / maxEdge.toFloat() else 1f
    val outW = (srcW * scale).roundToInt().coerceAtLeast(1)
    val outH = (srcH * scale).roundToInt().coerceAtLeast(1)
    val canvasBitmap = if (scale < 1f) {
        Bitmap.createScaledBitmap(source, outW, outH, true).let { scaled ->
            if (scaled.isMutable) scaled else scaled.copy(Bitmap.Config.ARGB_8888, true).also { scaled.recycle() }
        }
    } else {
        source.copy(Bitmap.Config.ARGB_8888, true)
    }
    try {
        val canvas = AndroidCanvas(canvasBitmap)
        val refDim = max(outW, outH).toFloat()
        val haloPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeCap = Paint.Cap.ROUND
            strokeJoin = Paint.Join.ROUND
            color = 0xCC11111B.toInt()
        }
        val strokePaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.STROKE
            strokeCap = Paint.Cap.ROUND
            strokeJoin = Paint.Join.ROUND
        }
        val dotPaint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
            style = Paint.Style.FILL
        }
        for (stroke in strokes) {
            if (stroke.points.isEmpty()) continue
            val widthPx = (stroke.strokeWidthFraction * refDim).coerceIn(4f, 18f)
            haloPaint.strokeWidth = widthPx + 5f
            strokePaint.strokeWidth = widthPx
            strokePaint.color = stroke.colorArgb.toInt()
            if (stroke.points.size == 1) {
                val p = stroke.points[0]
                val cx = p.x.coerceIn(0f, 1f) * outW
                val cy = p.y.coerceIn(0f, 1f) * outH
                dotPaint.color = 0xCC11111B.toInt()
                canvas.drawCircle(cx, cy, widthPx * 0.85f + 2.5f, dotPaint)
                dotPaint.color = stroke.colorArgb.toInt()
                canvas.drawCircle(cx, cy, widthPx * 0.85f, dotPaint)
                continue
            }
            val path = AndroidPath()
            stroke.points.forEachIndexed { idx, pt ->
                val px = pt.x.coerceIn(0f, 1f) * outW
                val py = pt.y.coerceIn(0f, 1f) * outH
                if (idx == 0) path.moveTo(px, py) else path.lineTo(px, py)
            }
            canvas.drawPath(path, haloPaint)
            canvas.drawPath(path, strokePaint)
        }
        val pngOut = ByteArrayOutputStream()
        canvasBitmap.compress(Bitmap.CompressFormat.PNG, 100, pngOut)
        val pngBytes = pngOut.toByteArray()
        if (pngBytes.size <= MAX_PNG_BYTES) {
            return pngBytes to "preview-annotation.png"
        }
        val jpgOut = ByteArrayOutputStream()
        canvasBitmap.compress(Bitmap.CompressFormat.JPEG, 90, jpgOut)
        return jpgOut.toByteArray() to "preview-annotation.jpg"
    } finally {
        canvasBitmap.recycle()
    }
}
