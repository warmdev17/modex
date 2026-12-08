package dev.modex

import android.app.Activity
import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import java.net.InetAddress
import java.net.ServerSocket
import kotlin.concurrent.thread

internal fun Instrumentation.previewStudioSmoke(smokeArgs: Bundle = Bundle()) {
    val result = Bundle()
    var stage = "setup"
    val captureShots = smokeArgs.getString("capture_screenshots") == "true"
    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = java.io.File(targetContext.cacheDir, "preview-shots").apply { mkdirs() }
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(dir, "$name.png").outputStream().use { out ->
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
            bmp.recycle()
        }
    }
    val server = ServerSocket(0, 8, InetAddress.getByName("127.0.0.1"))
    val localPort = server.localPort
    val running = java.util.concurrent.atomic.AtomicBoolean(true)
    val serverThread = thread(isDaemon = true, name = "preview-smoke-http") {
        val html = """
            <!doctype html>
            <html>
            <head><meta name="viewport" content="width=device-width,initial-scale=1">
            <style>body{margin:0;padding:24px;font-family:sans-serif;background:#1e1e2e;color:#cdd6f4}
            .hdr{display:flex;justify-content:space-between;align-items:center;margin-bottom:16px}
            .grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:16px}
            .card{background:#313244;border-radius:12px;padding:20px;border:1px solid #45475a}
            button{margin-top:12px;padding:10px 16px;border-radius:10px;border:0;background:#89b4fa;color:#1e1e2e;font-weight:600}</style></head>
            <body>
            <div class="hdr"><h1>Vibe Studio Live</h1><strong id="vw"></strong></div>
            <div class="grid">
              <div class="card"><h3>Card 1</h3><p>Loopback preview</p><button>Buy</button></div>
              <div class="card"><h3>Card 2</h3><p>Responsive grid</p><button>Buy</button></div>
              <div class="card"><h3>Card 3</h3><p>Desktop columns</p><button>Buy</button></div>
              <div class="card"><h3>Card 4</h3><p>Four across at 1280px</p><button>Buy</button></div>
            </div>
            <script>
            function showW(){document.getElementById('vw').textContent='CSS '+document.documentElement.clientWidth+'px';}
            showW(); window.addEventListener('resize', showW);
            console.error("Preview smoke error");
            </script></body></html>
        """.trimIndent().toByteArray(Charsets.UTF_8)
        val response = (
            "HTTP/1.1 200 OK\r\n" +
                "Content-Type: text/html; charset=utf-8\r\n" +
                "Content-Length: ${html.size}\r\n" +
                "Connection: close\r\n\r\n"
            ).toByteArray(Charsets.UTF_8) + html
        while (running.get()) {
            try {
                val sock = server.accept()
                thread(isDaemon = true) {
                    sock.use { s ->
                        s.soTimeout = 2000
                        val reader = s.getInputStream().bufferedReader()
                        while (true) {
                            val line = reader.readLine() ?: break
                            if (line.isEmpty()) break
                        }
                        s.getOutputStream().write(response)
                        s.getOutputStream().flush()
                    }
                }
            } catch (_: Exception) {
                if (!running.get()) break
            }
        }
    }

    try {
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity

        val demoTarget = PreviewTarget(
            id = "prev_smoke_1",
            url = "http://127.0.0.1:5173",
            host = "127.0.0.1",
            port = 5173,
            label = "Vite · :5173",
            source = "registered",
            listening = true,
            workspaceMatch = true,
            process = "vite",
            workspace = "/tmp/demo-web",
        )
        val targets = mutableStateOf(listOf(demoTarget))
        val activeTunnel = mutableStateOf<PreviewTunnel?>(null)
        val sentNonce = mutableIntStateOf(0)
        var capturedPageUrl = ""
        var capturedViewport = ""
        var capturedComment = ""
        var capturedBitmapSize = 0
        var capturedErrorCount = 0

        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        ChatWorkspace(
                            host = "Preview Studio fixture",
                            connected = true,
                            connecting = false,
                            selected = "cc:preview-1",
                            threads = listOf("cc:preview-1"),
                            titles = mapOf("cc:preview-1" to "Landing page polish"),
                            messages = listOf(ChatEntry(id = "m1", role = "You", text = "Start Vite dev server")),
                            busy = false,
                            historyLoading = false,
                            hasMore = false,
                            error = "",
                            sessionSettings = "",
                            sessionModel = "claude-sonnet-4-6",
                            decisions = emptyList(),
                            answeringDecisionIds = emptySet(),
                            onSelect = {},
                            onRefresh = {},
                            onMore = {},
                            onCreate = { _, _, _ -> },
                            onSend = { _, _, _, _ -> false },
                            onAnswer = { _, _ -> },
                            onConnection = {},
                            onDisconnect = {},
                            sessionAgent = CLAUDE_AGENT,
                            chatAgents = listOf(ChatAgent(CLAUDE_AGENT, "Claude Code", true)),
                            backendCapabilities = BackendCapabilities.LegacyCodex.copy(previewTunnel = true, attachments = true),
                            sessionCapabilities = BackendCapabilities.LegacyCodex.copy(previewTunnel = true, attachments = true),
                            previewTargets = targets.value,
                            activePreviewTunnel = activeTunnel.value,
                            previewAnnotationSentNonce = sentNonce.intValue,
                            onRefreshPreviewTargets = {},
                            onOpenPreviewTarget = { picked ->
                                activeTunnel.value = PreviewTunnel(picked, localPort)
                            },
                            onRegisterPreviewPort = { port, label ->
                                val next = PreviewTarget(
                                    id = "prev_reg_$port",
                                    url = "http://127.0.0.1:$port",
                                    host = "127.0.0.1",
                                    port = port,
                                    label = label.ifBlank { "localhost:$port" },
                                    source = "registered",
                                    listening = true,
                                )
                                targets.value = listOf(next) + targets.value
                                activeTunnel.value = PreviewTunnel(next, localPort)
                            },
                            onClosePreviewTunnel = { activeTunnel.value = null },
                            onSendPreviewAnnotation = { bmp, _, viewport, pageUrl, comment, _, errors ->
                                capturedBitmapSize = bmp.width * bmp.height
                                capturedViewport = viewport
                                capturedPageUrl = pageUrl
                                capturedComment = comment
                                capturedErrorCount = errors.size
                                sentNonce.intValue += 1
                            },
                        )
                    }
                }
            }
        }

        fun findNode(match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            fun search(root: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (root == null) return null
                if (root.isVisibleToUser && match(root)) return root
                for (i in 0 until root.childCount) {
                    search(root.getChild(i))?.let { return it }
                }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            search(uiAutomation.rootInActiveWindow)?.let { return it }
            for (window in uiAutomation.windows.reversed()) {
                search(window.root)?.let { return it }
            }
            return null
        }

        fun waitNode(desc: String, timeoutMs: Long = 10_000L, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo {
            val deadline = SystemClock.uptimeMillis() + timeoutMs
            while (SystemClock.uptimeMillis() < deadline) {
                findNode(match)?.let { return it }
                SystemClock.sleep(100)
            }
            error("Timed out waiting for $desc at stage=$stage")
        }

        fun clickTextOrDesc(label: String) {
            val node = waitNode(label) { n ->
                (n.text?.toString() == label || n.contentDescription?.toString() == label)
            }
            var cur: AccessibilityNodeInfo? = node
            while (cur != null && !cur.isClickable) cur = cur.parent
            require(cur != null && cur.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
                "Cannot click $label at stage=$stage"
            }
        }

        stage = "open-session-sheet"
        clickTextOrDesc("Connection menu")
        stage = "open-preview-entry"
        clickTextOrDesc("Preview")

        stage = "select-server-sheet"
        clickTextOrDesc("Select server")
        waitNode("Vite target row") { it.text?.toString() == "Vite · :5173" }
        clickTextOrDesc("Vite · :5173")

        stage = "wait-webview-and-console-error"
        waitNode("Console error badge", timeoutMs = 15_000L) { n ->
            n.contentDescription?.toString() == "View console errors" ||
                n.text?.toString()?.contains("1 console error") == true
        }
        SystemClock.sleep(600)
        saveShot("preview_mobile")

        stage = "switch-desktop-viewport"
        clickTextOrDesc("Desktop")
        SystemClock.sleep(1500)
        saveShot("preview_desktop")

        stage = "open-annotate"
        clickTextOrDesc("Annotate preview")
        waitNode("Annotation overlay") { it.contentDescription?.toString() == "Preview annotation overlay" }

        stage = "type-feedback"
        val feedbackNode = waitNode("Annotation feedback input") { n ->
            n.contentDescription?.toString() == "Annotation feedback" || n.isEditable
        }
        val editable = if (feedbackNode.isEditable) feedbackNode else waitNode("Editable field") { it.isEditable }
        val args = Bundle().apply {
            putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "Move CTA button up 12dp")
        }
        require(editable.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) { "Failed to enter annotation text" }
        SystemClock.sleep(350)
        saveShot("preview_annotate")

        stage = "send-annotation"
        clickTextOrDesc("Send to agent")

        stage = "verify-return-to-chat-and-active-bar"
        waitNode("Active preview bar", timeoutMs = 10_000L) {
            it.contentDescription?.toString() == "Active preview bar"
        }
        SystemClock.sleep(300)
        saveShot("preview_active_bar")
        require(capturedBitmapSize > 0) { "Expected non-empty captured bitmap" }
        require(capturedPageUrl == "http://127.0.0.1:5173") { "Expected rewritten remote URL, got $capturedPageUrl" }
        require(capturedViewport.startsWith("1280x") && capturedViewport.contains("(desktop)")) {
            "Expected 1280px desktop CSS viewport tag, got $capturedViewport"
        }
        require(capturedComment == "Move CTA button up 12dp") { "Unexpected comment: $capturedComment" }
        require(capturedErrorCount >= 1) { "Expected captured console error included, got $capturedErrorCount" }

        result.putString("status", "ok")
        result.putString("page_url", capturedPageUrl)
        result.putString("viewport", capturedViewport)
        result.putInt("console_errors", capturedErrorCount)
        finish(Activity.RESULT_OK, result)
    } catch (failure: Throwable) {
        result.putString("status", "failed")
        result.putString("stage", stage)
        result.putString("error", failure.message ?: failure.javaClass.simpleName)
        finish(Activity.RESULT_CANCELED, result)
    } finally {
        running.set(false)
        runCatching { server.close() }
        runCatching { serverThread.interrupt() }
    }
}
