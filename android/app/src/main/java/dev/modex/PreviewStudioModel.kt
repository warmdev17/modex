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
) {
    val baseUrl: String get() = "http://127.0.0.1:$localPort/"
}

internal data class PreviewConsoleError(
    val message: String,
    val source: String = "",
    val line: Int = 0,
    val timestampMs: Long = 0L,
)

internal data class NormalizedPoint(val x: Float, val y: Float)

internal data class NormalizedBounds(
    val x: Float,
    val y: Float,
    val w: Float,
    val h: Float,
)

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
)

private const val MAX_CONSOLE_ERRORS = 10
private const val MAX_CONSOLE_ERROR_CHARS = 240
private const val MAX_ANNOTATION_EDGE_PX = 1440
private const val MAX_PNG_BYTES = 2 * 1024 * 1024
private const val DEFAULT_ANNOTATION_FALLBACK = "Inspect the highlighted region in the preview screenshot."
internal const val DESKTOP_VIEWPORT_WIDTH_CSS = 1280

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
    val content = "width=$clampedWidth, initial-scale=$scaleStr, minimum-scale=0.1, maximum-scale=5.0, user-scalable=yes"
    return """
        (function(){
          var target = "$content";
          function applyViewport(){
            var head = document.head || document.getElementsByTagName('head')[0] || document.documentElement;
            if (!head) return;
            var metas = document.querySelectorAll('meta[name="viewport"], meta[name="VIEWPORT"]');
            if (metas.length === 0) {
              var m = document.createElement('meta');
              m.setAttribute('name', 'viewport');
              m.setAttribute('content', target);
              head.appendChild(m);
            } else {
              for (var i = 0; i < metas.length; i++) {
                if (metas[i].getAttribute('content') !== target) {
                  metas[i].setAttribute('content', target);
                }
              }
            }
          }
          applyViewport();
          if (window.__modexDesktopViewportObserver) {
            try { window.__modexDesktopViewportObserver.disconnect(); } catch (e) {}
          }
          var head = document.head || document.documentElement;
          if (head && typeof MutationObserver !== 'undefined') {
            var obs = new MutationObserver(function(){ applyViewport(); });
            obs.observe(head, { childList: true, subtree: true, attributes: true, attributeFilter: ['content'] });
            window.__modexDesktopViewportObserver = obs;
          }
          try { window.dispatchEvent(new Event('resize')); } catch (e) {}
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

private fun isLocalDeviceHost(host: String): Boolean {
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
    val id = item.optString("id").trim()
    val host = item.optString("host").trim().removePrefix("[").removeSuffix("]").lowercase(Locale.ROOT)
    val port = item.optInt("port", -1)
    if (id.isEmpty() || !isValidLoopbackHost(host) || port !in 1..65535) return null
    // Always reconstruct a canonical loopback URL from validated host & port rather than trusting raw wire strings.
    val canonicalUrl = if (host == "::1") "http://[::1]:$port" else "http://$host:$port"
    return PreviewTarget(
        id = id,
        url = canonicalUrl,
        host = host,
        port = port,
        label = item.optString("label").replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), " ").trim().take(80),
        source = item.optString("source").trim().ifBlank { "detected" },
        listening = item.optBoolean("listening", false),
        workspaceMatch = item.optBoolean("workspace_match", false),
        process = item.optString("process").replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), " ").trim().take(64),
        workspace = item.optString("workspace").trim(),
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

internal fun formatBlockedNavigationNotice(rawUrl: String?): String {
    val clean = rawUrl.orEmpty().replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), "").trim()
    val target = try {
        val uri = URI(clean)
        val host = uri.host?.trim()?.take(60)
        val scheme = uri.scheme?.lowercase(Locale.ROOT)?.take(24)
        when {
            !host.isNullOrBlank() -> host
            !scheme.isNullOrBlank() -> "$scheme:"
            else -> "external URL"
        }
    } catch (_: Exception) {
        val scheme = clean.substringBefore(':', missingDelimiterValue = "").lowercase(Locale.ROOT).filter { it.isLetterOrDigit() || it == '-' }.take(24)
        if (scheme.isNotEmpty()) "$scheme:" else "external URL"
    }
    return "Blocked external navigation in preview: $target"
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
    val cleanMsg = message.replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), " ").trim().take(MAX_CONSOLE_ERROR_CHARS)
    if (cleanMsg.isEmpty()) return existing
    val cleanSource = source.replace(Regex("[\\r\\n\\t\\u0000-\\u001F\\u007F]+"), "").trim().take(120)
    if (existing.lastOrNull()?.let { it.message == cleanMsg && it.source == cleanSource } == true) return existing
    val next = existing + PreviewConsoleError(cleanMsg, cleanSource, line.coerceAtLeast(0), nowMs)
    return if (next.size > MAX_CONSOLE_ERRORS) next.takeLast(MAX_CONSOLE_ERRORS) else next
}

private fun annotationBodyText(payload: PreviewAnnotationPayload): String {
    val lines = buildList {
        val trimmedComment = payload.comment.trim()
        if (trimmedComment.isNotEmpty()) add(trimmedComment)
        if (payload.consoleErrors.isNotEmpty()) {
            val formattedErrors = payload.consoleErrors.take(5).joinToString("\n") { "- ${it.trim().take(MAX_CONSOLE_ERROR_CHARS)}" }
            add("Console errors:\n$formattedErrors")
        }
    }
    return if (lines.isNotEmpty()) {
        lines.joinToString("\n\n")
    } else if (payload.voiceTranscript.trim().isEmpty()) {
        DEFAULT_ANNOTATION_FALLBACK
    } else {
        ""
    }
}

internal fun buildPreviewAnnotationParts(payload: PreviewAnnotationPayload): JSONArray {
    val parts = JSONArray()
    val combinedNote = annotationBodyText(payload)
    val annotation = JSONObject()
        .put("type", "annotation")
        .put("path", payload.uploadedPath)
    if (combinedNote.isNotEmpty()) annotation.put("text", combinedNote)
    val cleanUrl = payload.pageUrl.trim().filter { !it.isISOControl() }.take(512)
    if (cleanUrl.isNotEmpty()) annotation.put("url", cleanUrl)
    val cleanViewport = payload.viewport.trim().filter { !it.isISOControl() }.take(64)
    if (cleanViewport.isNotEmpty()) annotation.put("viewport", cleanViewport)
    payload.bounds?.let { b ->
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
    val cleanVoice = payload.voiceTranscript.trim()
    if (cleanVoice.isNotEmpty()) {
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
    val header = buildString {
        append("[Visual annotation")
        val cleanUrl = payload.pageUrl.trim()
        if (cleanUrl.isNotEmpty()) append(" url=$cleanUrl")
        payload.bounds?.let { b ->
            append(String.format(Locale.US, " region=(%.2f,%.2f,%.2f,%.2f)", b.x, b.y, b.w, b.h))
        }
        val cleanViewport = payload.viewport.trim()
        if (cleanViewport.isNotEmpty()) append(" viewport=$cleanViewport")
        append("]")
    }
    val note = annotationBodyText(payload)
    blocks += if (note.isNotEmpty()) "$header $note" else header
    payload.voiceTranscript.trim().takeIf { it.isNotEmpty() }?.let { voice ->
        blocks += "[Voice note] $voice"
    }
    return blocks.joinToString("\n\n")
}

internal fun explainPreviewError(detail: String): String = when {
    detail.contains("reserved by Modex", ignoreCase = true) || detail.contains("system daemons", ignoreCase = true) ->
        "That port is reserved by Modex or local host services. Choose your app's dev-server port instead."
    detail.contains("loopback", ignoreCase = true) ->
        "Preview only supports local host loopback servers (127.0.0.1, localhost, or ::1)."
    detail.contains("registry limit", ignoreCase = true) ->
        "Preview target limit reached (32). Remove an unused server before adding another."
    detail.contains("forwarding", ignoreCase = true) || detail.contains("administratively prohibited", ignoreCase = true) ->
        "SSH local port forwarding was refused by the host. Check AllowTcpForwarding in sshd_config."
    detail.contains("Disconnected", ignoreCase = true) || detail.contains("not ready", ignoreCase = true) ->
        "Reconnect to the host before opening live preview."
    else ->
        "Preview request failed. Check that your dev server is running on the host and try again."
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
