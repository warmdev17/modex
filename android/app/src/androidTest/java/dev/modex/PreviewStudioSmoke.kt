package dev.modex

import android.app.Activity
import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.InputDevice
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import java.net.InetAddress
import java.net.ServerSocket
import java.text.SimpleDateFormat
import java.util.Date
import java.util.Locale
import java.util.TimeZone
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
    data class ProbeSnapshot(val seq: Int, val cw: Int, val vv: Int, val ver: String)
    val running = java.util.concurrent.atomic.AtomicBoolean(true)
    val aboutServed = java.util.concurrent.atomic.AtomicInteger(0)
    val cssVersion = java.util.concurrent.atomic.AtomicInteger(1)
    val probeSeq = java.util.concurrent.atomic.AtomicInteger(0)
    val latestProbe = java.util.concurrent.atomic.AtomicReference(ProbeSnapshot(0, 0, 0, ""))
    val serverThread = thread(isDaemon = true, name = "preview-smoke-http") {
        fun httpDate(ms: Long): String = SimpleDateFormat("EEE, dd MMM yyyy HH:mm:ss 'GMT'", Locale.US).apply {
            timeZone = TimeZone.getTimeZone("GMT")
        }.format(Date(ms))

        val homeHtml = """
            <!doctype html>
            <html>
            <head><meta name="viewport" content="width=device-width,initial-scale=1">
            <link rel="stylesheet" href="/styles.css">
            <style>body{margin:0;padding:20px;font-family:sans-serif;background:#1e1e2e;color:#cdd6f4}
            .hdr{display:flex;justify-content:space-between;align-items:center;margin-bottom:14px}
            .grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:16px}
            .card{background:#313244;border-radius:12px;padding:24px;min-height:160px;border:1px solid #45475a}
            button{margin-top:12px;padding:10px 16px;border-radius:10px;border:0;background:var(--cta-bg,#89b4fa);color:#1e1e2e;font-weight:600}</style></head>
            <body>
            <div class="hdr"><h1>Vibe Studio Live</h1><strong id="vw"></strong></div>
            <div class="grid">
              <div class="card" data-testid="product-card-1"><h3>Card 1</h3><p>Loopback preview</p><button>Buy</button></div>
              <div class="card" data-testid="product-card-2"><h3>Card 2</h3><p>Responsive grid</p><button>Buy</button></div>
              <div class="card" data-testid="product-card-3"><h3>Card 3</h3><p>Desktop columns</p><button>Buy</button></div>
              <div class="card" data-testid="product-card-4"><h3>Card 4</h3><p>Four across at 1280px</p><button>Buy</button></div>
            </div>
            <script>
            function ProductCard() {}
            function reportState(){
              var cw = document.documentElement.clientWidth || 0;
              var vv = window.visualViewport ? Math.round(window.visualViewport.width) : cw;
              var ver = (getComputedStyle(document.documentElement).getPropertyValue('--smoke-ver') || '').replace(/["'\s]/g, '');
              document.getElementById('vw').textContent = 'CSS ' + cw + 'px · VV ' + vv + 'px · ' + ver;
              fetch('/__probe?cw=' + cw + '&vv=' + vv + '&ver=' + encodeURIComponent(ver)).catch(function(){});
            }
            window.addEventListener('load', reportState);
            window.addEventListener('resize', reportState);
            if (window.visualViewport) window.visualViewport.addEventListener('resize', reportState);
            setTimeout(reportState, 220);
            var fiber = {
              type: ProductCard,
              _debugSource: { fileName: '/tmp/demo-web/src/components/ProductCard.tsx', lineNumber: 42 },
              return: null
            };
            document.querySelectorAll('.card, .card *').forEach(function(el){
              el.__reactFiber${'$'}smoke = fiber;
            });
            console.error("Preview smoke error");
            fetch('/api/checkout?token=supersecret').catch(function(){});
            fetch('/favicon.ico').catch(function(){});
            </script></body></html>
        """.trimIndent().toByteArray(Charsets.UTF_8)
        val cssV1 = ":root{--smoke-ver:\"v1\";--cta-bg:#89b4fa;}\n".toByteArray(Charsets.UTF_8)
        val cssV2 = ":root{--smoke-ver:\"v2\";--cta-bg:#a6e3a1;}\n".toByteArray(Charsets.UTF_8)
        val aboutHtml = """
            <!doctype html>
            <html>
            <head><meta name="viewport" content="width=device-width,initial-scale=1">
            <link rel="stylesheet" href="/styles.css">
            <style>body{margin:0;padding:24px;font-family:sans-serif;background:#1e1e2e;color:#cdd6f4}
            .badge{display:inline-block;margin-top:12px;padding:8px 14px;border-radius:10px;background:var(--cta-bg,#89b4fa);color:#1e1e2e;font-weight:700}</style></head>
            <body><h1>About Vibe Studio</h1><p>Route navigation verified.</p><div id="ver-badge" class="badge"></div>
            <script>
            function reportAbout(){
              var cw = document.documentElement.clientWidth || 0;
              var vv = window.visualViewport ? Math.round(window.visualViewport.width) : cw;
              var ver = (getComputedStyle(document.documentElement).getPropertyValue('--smoke-ver') || '').replace(/["'\s]/g, '');
              document.getElementById('ver-badge').textContent = 'styles.css ' + ver;
              fetch('/__probe?cw=' + cw + '&vv=' + vv + '&ver=' + encodeURIComponent(ver)).catch(function(){});
            }
            window.addEventListener('load', reportAbout);
            setTimeout(reportAbout, 200);
            </script></body></html>
        """.trimIndent().toByteArray(Charsets.UTF_8)
        val errBody = """{"error":"checkout unavailable"}""".toByteArray(Charsets.UTF_8)
        val spaHtml = """
            <!doctype html>
            <html><head><meta name="viewport" content="width=device-width,initial-scale=1"></head>
            <body style="margin:0;padding:24px;background:#1e1e2e;color:#cdd6f4;font-family:sans-serif">
            <h1>SPA Route</h1>
            <button id="spa-btn" style="padding:16px 24px;font-size:18px" onclick="history.pushState({}, '', '/spa/step2')">Next SPA step</button>
            </body></html>
        """.trimIndent().toByteArray(Charsets.UTF_8)
        val notFoundBody = "not found".toByteArray(Charsets.UTF_8)

        fun httpReply(status: String, contentType: String, body: ByteArray, extraHeaders: String = ""): ByteArray = (
            "HTTP/1.1 $status\r\n" +
                "Content-Type: $contentType\r\n" +
                "Content-Length: ${body.size}\r\n" +
                extraHeaders +
                "Connection: close\r\n\r\n"
            ).toByteArray(Charsets.UTF_8) + body

        while (running.get()) {
            try {
                val sock = server.accept()
                thread(isDaemon = true) {
                    sock.use { s ->
                        s.soTimeout = 2000
                        val reader = s.getInputStream().bufferedReader()
                        val requestLine = reader.readLine().orEmpty()
                        while (true) {
                            val line = reader.readLine() ?: break
                            if (line.isEmpty()) break
                        }
                        val path = requestLine.split(" ").getOrNull(1).orEmpty()
                        val reply = when {
                            path.startsWith("/__probe") -> {
                                val query = path.substringAfter("?", "")
                                var cw = 0
                                var vv = 0
                                var ver = ""
                                query.split("&").forEach { kv ->
                                    val k = kv.substringBefore("=", "")
                                    val v = kv.substringAfter("=", "")
                                    when (k) {
                                        "cw" -> v.toIntOrNull()?.let { cw = it }
                                        "vv" -> v.toIntOrNull()?.let { vv = it }
                                        "ver" -> ver = v
                                    }
                                }
                                val seq = probeSeq.incrementAndGet()
                                latestProbe.set(ProbeSnapshot(seq, cw, vv, ver))
                                httpReply("204 No Content", "text/plain", ByteArray(0))
                            }
                            path.startsWith("/styles.css") -> {
                                // Emit Date + old Last-Modified with NO Cache-Control (same RFC 9111 heuristic
                                // caching headers as python3 -m http.server) so LOAD_NO_CACHE is genuinely tested.
                                val ver = cssVersion.get()
                                val nowMs = System.currentTimeMillis()
                                val lastModMs = if (ver == 2) nowMs - 20 * 60_000L else nowMs - 40 * 60_000L
                                val cacheableHeaders = "Date: ${httpDate(nowMs)}\r\nLast-Modified: ${httpDate(lastModMs)}\r\n"
                                httpReply("200 OK", "text/css; charset=utf-8", if (ver == 2) cssV2 else cssV1, cacheableHeaders)
                            }
                            path.startsWith("/api/checkout") -> httpReply("500 Internal Server Error", "application/json", errBody)
                            path.startsWith("/favicon.ico") -> httpReply("404 Not Found", "text/plain", notFoundBody)
                            path.startsWith("/spa") -> httpReply("200 OK", "text/html; charset=utf-8", spaHtml)
                            path.startsWith("/about") -> {
                                aboutServed.incrementAndGet()
                                httpReply("200 OK", "text/html; charset=utf-8", aboutHtml)
                            }
                            else -> httpReply("200 OK", "text/html; charset=utf-8", homeHtml)
                        }
                        s.getOutputStream().write(reply)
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
        val openPaneNonce = mutableIntStateOf(0)
        val codeUpdated = mutableStateOf(false)
        var capturedPageUrl = ""
        var capturedViewport = ""
        var capturedComment = ""
        var capturedBitmapSize = 0
        var capturedConsoleCount = 0
        var capturedNetworkErrors = emptyList<String>()
        var capturedElementComponent = ""
        var capturedElementSource = ""
        var capturedStrokePoints = 0
        var openedChatLinkPort = 0
        var openedChatLinkPath = ""
        var askAgentTriggered = false

        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        ChatWorkspace(
                            host = "Preview Studio fixture",
                            connected = true,
                            connecting = false,
                            selected = "cc:preview-1",
                            selectedWorkspace = "/tmp/demo-web",
                            threads = listOf("cc:preview-1"),
                            titles = mapOf("cc:preview-1" to "Landing page polish"),
                            messages = listOf(
                                ChatEntry(id = "m1", role = "You", text = "Start Vite dev server"),
                                ChatEntry(id = "m2", role = "Assistant", text = "Server ready at [http://127.0.0.1:5173/about](http://127.0.0.1:5173/about)"),
                            ),
                            busy = false,
                            historyLoading = false,
                            hasMore = false,
                            error = "",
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
                            previewBindings = PreviewWorkspaceBindings(
                                targets = targets.value,
                                activeTunnel = activeTunnel.value,
                                annotationSentNonce = sentNonce.intValue,
                                codeUpdated = codeUpdated.value,
                                openPaneNonce = openPaneNonce.intValue,
                                onRefreshTargets = {},
                                onOpenTarget = { picked ->
                                    activeTunnel.value = PreviewTunnel(picked, localPort)
                                },
                                onOpenRoute = { picked, path ->
                                    activeTunnel.value = PreviewTunnel(picked, localPort, initialPath = path)
                                    openPaneNonce.intValue += 1
                                },
                                onOpenLocalUrl = { link ->
                                    openedChatLinkPort = link.port
                                    openedChatLinkPath = link.path
                                    val existing = activeTunnel.value
                                    activeTunnel.value = if (existing != null) {
                                        existing.copy(initialPath = link.path, navigationNonce = existing.navigationNonce + 1)
                                    } else {
                                        PreviewTunnel(demoTarget, localPort, initialPath = link.path)
                                    }
                                    openPaneNonce.intValue += 1
                                },
                                onMarkReloaded = { codeUpdated.value = false },
                                onAskAgentToStartApp = {
                                    askAgentTriggered = true
                                    true
                                },
                                onRegisterPort = { port, label ->
                                    val next = PreviewTarget(
                                        id = "prev_reg_$port",
                                        url = "http://127.0.0.1:$port",
                                        host = "127.0.0.1",
                                        port = port,
                                        label = label.ifBlank { "localhost:$port" },
                                        source = "registered",
                                        listening = true,
                                        workspaceMatch = true,
                                    )
                                    targets.value = listOf(next) + targets.value
                                    activeTunnel.value = PreviewTunnel(next, localPort)
                                },
                                onCloseTunnel = { activeTunnel.value = null },
                                onSendAnnotation = { sub ->
                                    capturedBitmapSize = sub.bitmap.width * sub.bitmap.height
                                    capturedViewport = sub.viewport
                                    capturedPageUrl = sub.pageUrl
                                    capturedComment = sub.comment
                                    capturedConsoleCount = sub.consoleErrors.size
                                    capturedNetworkErrors = sub.networkErrors
                                    capturedElementComponent = sub.inspectedElement?.component.orEmpty()
                                    capturedElementSource = sub.inspectedElement?.source.orEmpty()
                                    capturedStrokePoints = sub.strokes.sumOf { it.points.size }
                                    sentNonce.intValue += 1
                                },
                            ),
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

        fun findClickableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? {
            var cur: AccessibilityNodeInfo? = node
            while (cur != null && !(cur.isClickable && cur.isEnabled)) cur = cur.parent
            return cur
        }

        fun clickTextOrDesc(label: String) {
            val node = waitNode(label) { n ->
                (n.text?.toString() == label || n.contentDescription?.toString() == label) &&
                    findClickableAncestor(n) != null
            }
            val cur = findClickableAncestor(node)
            require(cur != null && cur.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
                "Cannot click $label at stage=$stage"
            }
        }

        fun tapScreen(x: Float, y: Float) {
            val now = SystemClock.uptimeMillis()
            val down = MotionEvent.obtain(now, now, MotionEvent.ACTION_DOWN, x, y, 0).apply {
                source = InputDevice.SOURCE_TOUCHSCREEN
            }
            val up = MotionEvent.obtain(now, now + 45L, MotionEvent.ACTION_UP, x, y, 0).apply {
                source = InputDevice.SOURCE_TOUCHSCREEN
            }
            uiAutomation.injectInputEvent(down, true)
            SystemClock.sleep(45)
            uiAutomation.injectInputEvent(up, true)
            down.recycle()
            up.recycle()
        }

        fun dragScreen(startX: Float, startY: Float, endX: Float, endY: Float, steps: Int = 6) {
            val downTime = SystemClock.uptimeMillis()
            val down = MotionEvent.obtain(downTime, downTime, MotionEvent.ACTION_DOWN, startX, startY, 0).apply {
                source = InputDevice.SOURCE_TOUCHSCREEN
            }
            uiAutomation.injectInputEvent(down, true)
            down.recycle()
            for (i in 1..steps) {
                SystemClock.sleep(10)
                val t = downTime + i * 10L
                val x = startX + (endX - startX) * (i / steps.toFloat())
                val y = startY + (endY - startY) * (i / steps.toFloat())
                val move = MotionEvent.obtain(downTime, t, MotionEvent.ACTION_MOVE, x, y, 0).apply {
                    source = InputDevice.SOURCE_TOUCHSCREEN
                }
                uiAutomation.injectInputEvent(move, true)
                move.recycle()
            }
            SystemClock.sleep(10)
            val upTime = downTime + (steps + 1) * 10L
            val up = MotionEvent.obtain(downTime, upTime, MotionEvent.ACTION_UP, endX, endY, 0).apply {
                source = InputDevice.SOURCE_TOUCHSCREEN
            }
            uiAutomation.injectInputEvent(up, true)
            up.recycle()
        }

        // 1. Auto-surfaced Live preview ready card in Chat (carries /about route from assistant reply) -> tap link in Chat!
        stage = "verify-auto-ready-card"
        waitNode("Live preview ready card") {
            it.contentDescription?.toString() == "Live preview ready card" ||
                it.text?.toString()?.contains("Live app · Vite · :5173") == true
        }
        SystemClock.sleep(350)
        saveShot("preview_chat_card")

        // 1b. Tap the localhost link inside the Chat Markdown message -> opens Preview directly on /about.
        stage = "tap-chat-localhost-link"
        val chatLinkNode = waitNode("Chat localhost link") { n ->
            n.text?.toString()?.contains("http://127.0.0.1:5173/about") == true
        }
        val chatLinkRect = Rect().also { chatLinkNode.getBoundsInScreen(it) }
        tapScreen(chatLinkRect.left + chatLinkRect.width() * 0.72f, chatLinkRect.centerY().toFloat())
        waitNode("Header at :5173/about from chat link") { it.text?.toString()?.contains(":5173/about") == true }
        require(openedChatLinkPort == 5173 && openedChatLinkPath == "/about") {
            "Expected chat link tap to dispatch (5173, /about), got ($openedChatLinkPort, $openedChatLinkPath)"
        }
        clickTextOrDesc("Back to chat")
        runOnMainSync { activeTunnel.value = null }

        stage = "open-from-ready-card"
        val aboutCountBeforeOpen = aboutServed.get()
        clickTextOrDesc("Open live preview")
        waitNode("Header at :5173/about from ready card") { it.text?.toString()?.contains(":5173/about") == true }
        val aboutDeadline = SystemClock.uptimeMillis() + 10_000L
        while (aboutServed.get() <= aboutCountBeforeOpen && SystemClock.uptimeMillis() < aboutDeadline) {
            SystemClock.sleep(50)
        }
        require(aboutServed.get() > aboutCountBeforeOpen) { "Timed out waiting for WebView to load /about" }
        // Wait for Chromium NavigationController to commit /about before pushing / onto back-forward history.
        SystemClock.sleep(600)

        // 2. Navigate via Route bar to / so console + network 500 errors fire, then verify Unified Issues dialog + secret redaction.
        stage = "open-route-bar"
        clickTextOrDesc("Toggle route bar")
        val routeField = waitNode("Preview route input") { n ->
            n.contentDescription?.toString() == "Preview route input" || n.isEditable
        }
        val editableRoute = if (routeField.isEditable) routeField else waitNode("Editable route field") { it.isEditable }
        require(
            editableRoute.performAction(
                AccessibilityNodeInfo.ACTION_SET_TEXT,
                Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "/") },
            ),
        ) { "Failed to type / into route input" }
        clickTextOrDesc("Go")
        waitNode("Header updated to :5173") { it.text?.toString() == ":5173" }
        SystemClock.sleep(400)
        saveShot("preview_route_bar")

        stage = "wait-unified-issues"
        waitNode("Unified issues badge", timeoutMs = 15_000L) { n ->
            n.text?.toString()?.contains("2 issues (1 console · 1 network)") == true
        }
        clickTextOrDesc("View preview issues")
        waitNode("Issues dialog title") { it.text?.toString() == "Preview issues (2)" }
        waitNode("Redacted 500 error in dialog") { it.text?.toString()?.contains("GET /api/checkout -> 500") == true }
        require(findNode { it.text?.toString()?.contains("supersecret") == true } == null) {
            "Secret query token leaked into Preview issues dialog"
        }
        clickTextOrDesc("Clear")
        SystemClock.sleep(250)
        require(findNode { it.contentDescription?.toString() == "View preview issues" } == null) {
            "Expected issues pill to disappear after Clear"
        }
        clickTextOrDesc("Reload preview")
        waitNode("Unified issues restored after reload", timeoutMs = 15_000L) { n ->
            n.text?.toString()?.contains("2 issues (1 console · 1 network)") == true
        }
        clickTextOrDesc("Toggle route bar")
        SystemClock.sleep(350)
        saveShot("preview_mobile")

        // 3. Test Back / Forward route navigation & SPA history.pushState sync.
        stage = "navigate-back-and-forward"
        clickTextOrDesc("Toggle route bar")
        clickTextOrDesc("Preview back")
        waitNode("Header back at :5173/about") { it.text?.toString()?.contains(":5173/about") == true }
        clickTextOrDesc("Preview forward")
        waitNode("Header forward to :5173") { it.text?.toString() == ":5173" }
        stage = "spa-history-pushstate"
        val spaRouteField = waitNode("Preview route input (SPA)") { n ->
            n.contentDescription?.toString() == "Preview route input" || n.isEditable
        }
        val editableSpaRoute = if (spaRouteField.isEditable) spaRouteField else waitNode("Editable SPA route field") { it.isEditable }
        require(
            editableSpaRoute.performAction(
                AccessibilityNodeInfo.ACTION_SET_TEXT,
                Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "/spa") },
            ),
        ) { "Failed to type /spa into route input" }
        clickTextOrDesc("Go")
        waitNode("Header navigated to :5173/spa") { it.text?.toString()?.endsWith(":5173/spa") == true }
        clickTextOrDesc("Toggle route bar")
        val spaBtn = waitNode("Next SPA step button") {
            it.text?.toString() == "Next SPA step" || it.contentDescription?.toString() == "Next SPA step"
        }
        val spaBtnRect = Rect().also { spaBtn.getBoundsInScreen(it) }
        tapScreen(spaBtnRect.centerX().toFloat(), spaBtnRect.centerY().toFloat())
        waitNode("Header updated via pushState to :5173/spa/step2") { it.text?.toString()?.contains(":5173/spa/step2") == true }
        clickTextOrDesc("Toggle route bar")
        clickTextOrDesc("Preview back")
        waitNode("Header back to :5173/spa") { it.text?.toString()?.endsWith(":5173/spa") == true }
        clickTextOrDesc("Preview forward")
        waitNode("Header forward to :5173/spa/step2") { it.text?.toString()?.contains(":5173/spa/step2") == true }
        clickTextOrDesc("Preview back")
        waitNode("Header back again to :5173/spa") { it.text?.toString()?.endsWith(":5173/spa") == true }
        clickTextOrDesc("Preview back")
        waitNode("Header back from SPA to :5173") { it.text?.toString() == ":5173" }
        SystemClock.sleep(400)
        clickTextOrDesc("Toggle route bar")

        // 4. Tap-to-Inspect in Mobile mode.
        stage = "inspect-mobile"
        clickTextOrDesc("Inspect element")
        val mobileOverlay = waitNode("Element inspect overlay") { it.contentDescription?.toString() == "Element inspect overlay" }
        val mobileRect = Rect().also { mobileOverlay.getBoundsInScreen(it) }
        SystemClock.sleep(250)
        val mobileCardYFactor = if (targetContext.resources.configuration.fontScale > 1.15f || mobileRect.height() < 750) 0.78f else 0.25f
        tapScreen(mobileRect.left + mobileRect.width() * 0.45f, mobileRect.top + mobileRect.height() * mobileCardYFactor)
        waitNode("Inspected element bar (mobile)") { n ->
            n.text?.toString()?.contains("<ProductCard />") == true
        }
        SystemClock.sleep(300)
        saveShot("preview_inspect_mobile")

        fun waitProbe(desc: String, afterSeq: Int, timeoutMs: Long = 10_000L, match: (ProbeSnapshot) -> Boolean): ProbeSnapshot {
            val deadline = SystemClock.uptimeMillis() + timeoutMs
            while (SystemClock.uptimeMillis() < deadline) {
                val snap = latestProbe.get()
                if (snap.seq > afterSeq && match(snap)) return snap
                SystemClock.sleep(80)
            }
            val snap = latestProbe.get()
            error(
                "Timed out waiting for probe $desc at stage=$stage " +
                    "(seq=${snap.seq} cw=${snap.cw} vv=${snap.vv} ver=${snap.ver})",
            )
        }

        // 5. Switch to Desktop 1280px and verify BOTH layout width and visualViewport fit 1280px cleanly,
        // including after the 120ms clamp-then-relax timer releases pinch-zoom constraints.
        stage = "inspect-desktop"
        val seqBeforeDesktop = probeSeq.get()
        clickTextOrDesc("Desktop")
        waitProbe("desktop 1280px full horizontal fit", seqBeforeDesktop, timeoutMs = 12_000L) { snap ->
            snap.cw >= 1270 && snap.vv >= 1260 && snap.ver == "v1"
        }
        SystemClock.sleep(220)
        val settledDesktop = latestProbe.get()
        require(settledDesktop.cw >= 1270 && settledDesktop.vv >= 1260) {
            "Expected Desktop 1280px fit to stay settled after relax, got cw=${settledDesktop.cw} vv=${settledDesktop.vv}"
        }
        val desktopCw = settledDesktop.cw
        val desktopVv = settledDesktop.vv
        val desktopOverlay = waitNode("Desktop inspect overlay") { it.contentDescription?.toString() == "Element inspect overlay" }
        val desktopRect = Rect().also { desktopOverlay.getBoundsInScreen(it) }
        val desktopCardYFactor = if (targetContext.resources.configuration.fontScale > 1.15f || desktopRect.height() < 750) 0.19f else 0.10f
        tapScreen(desktopRect.left + desktopRect.width() * 0.16f, desktopRect.top + desktopRect.height() * desktopCardYFactor)
        waitNode("Inspected element bar (desktop)") { n ->
            n.text?.toString()?.contains("<ProductCard />") == true
        }
        SystemClock.sleep(300)
        saveShot("preview_inspect_desktop")

        // 6. Annotate straight from Inspected element bar -> verify attached element chip + issues chip -> Send.
        stage = "open-annotate-from-inspect"
        clickTextOrDesc("Annotate inspected element")
        waitNode("Annotation overlay") { it.contentDescription?.toString() == "Preview annotation overlay" }
        waitNode("Attached inspected element chip") { it.contentDescription?.toString() == "Attached inspected element" }

        stage = "drag-annotation-stroke"
        val frameNode = waitNode("Captured preview frame") { it.contentDescription?.toString() == "Captured preview frame" }
        val frameRect = Rect().also { frameNode.getBoundsInScreen(it) }
        dragScreen(
            startX = frameRect.left + frameRect.width() * 0.30f,
            startY = frameRect.top + frameRect.height() * 0.40f,
            endX = frameRect.left + frameRect.width() * 0.70f,
            endY = frameRect.top + frameRect.height() * 0.55f,
            steps = 6,
        )
        SystemClock.sleep(150)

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

        // 7. Verify return to Chat + Active preview bar + full Phase 2 payload + Code updated reload cue.
        stage = "verify-return-to-chat-and-active-bar"
        waitNode("Active preview bar", timeoutMs = 10_000L) {
            it.contentDescription?.toString() == "Active preview bar"
        }
        require(capturedBitmapSize > 0) { "Expected non-empty captured bitmap" }
        require(capturedPageUrl == "http://127.0.0.1:5173") { "Expected rewritten remote URL, got $capturedPageUrl" }
        require(capturedViewport.startsWith("1280x") && capturedViewport.contains("(desktop)")) {
            "Expected 1280px desktop CSS viewport tag, got $capturedViewport"
        }
        require(capturedComment == "Move CTA button up 12dp") { "Unexpected comment: $capturedComment" }
        require(capturedConsoleCount >= 1) { "Expected captured console error included, got $capturedConsoleCount" }
        require(capturedNetworkErrors.any { it.contains("GET /api/checkout -> 500") }) {
            "Expected redacted 500 network error, got $capturedNetworkErrors"
        }
        require(capturedNetworkErrors.none { it.contains("supersecret") || it.contains("favicon") }) {
            "Secret or favicon leaked into network errors: $capturedNetworkErrors"
        }
        require(capturedElementComponent == "ProductCard") {
            "Expected inspected component ProductCard, got $capturedElementComponent"
        }
        require(capturedElementSource.contains("ProductCard.tsx:42")) {
            "Expected inspected source ProductCard.tsx:42, got $capturedElementSource"
        }
        require(capturedStrokePoints >= 3) {
            "Expected freehand drag stroke with >= 3 points, got $capturedStrokePoints"
        }

        stage = "verify-code-updated-banner"
        runOnMainSync { codeUpdated.value = true }
        waitNode("Updated active bar subtitle") { it.text?.toString()?.contains("Updated") == true }
        SystemClock.sleep(400)
        saveShot("preview_active_bar")
        val seqBeforeOpenV1 = probeSeq.get()
        clickTextOrDesc("Open")
        // Opening from Active preview bar mounts a fresh WebView and clears stale codeUpdated;
        // wait for v1 to settle, then simulate an edit to cacheable /styles.css (v1 -> v2).
        waitNode("Preview studio open") { it.contentDescription?.toString() == "Preview studio" }
        require(!codeUpdated.value) { "Expected PreviewActiveBar Open to mark fresh WebView as reloaded" }
        waitProbe("initial styles.css v1 before edit", seqBeforeOpenV1, timeoutMs = 12_000L) { snap ->
            snap.ver == "v1"
        }
        cssVersion.set(2)
        runOnMainSync { codeUpdated.value = true }
        waitNode("Code updated banner") { it.contentDescription?.toString() == "Code updated banner" }
        SystemClock.sleep(400)
        saveShot("preview_code_updated")
        val seqBeforeV2Reload = probeSeq.get()
        clickTextOrDesc("Reload")
        waitProbe("reloaded styles.css v2", seqBeforeV2Reload, timeoutMs = 12_000L) { snap ->
            snap.ver == "v2"
        }
        require(!codeUpdated.value) { "Expected codeUpdated cleared after Reload" }

        // 7b. Simulate Chat -> Restore Checkpoint (reverts cacheable /styles.css v2 -> v1 with older Last-Modified)
        // -> PreviewActiveBar lights up Updated -> tap Open -> fresh WebView MUST render v1 (zero stale disk cache!).
        stage = "verify-restore-checkpoint-no-stale-cache"
        clickTextOrDesc("Back to chat")
        waitNode("Active preview bar before restore") { it.contentDescription?.toString() == "Active preview bar" }
        cssVersion.set(1)
        val restoreOutcome = CheckpointRestoreOutcome(
            restoredId = "cp_before_edit",
            safetyCheckpoint = null,
            filesAdded = 0,
            filesModified = 1,
            filesDeleted = 0,
        )
        runOnMainSync {
            if (shouldMarkPreviewUpdatedAfterRestore(restoreOutcome, activeTunnel.value != null)) {
                codeUpdated.value = true
            }
        }
        waitNode("Updated active bar after checkpoint restore") { it.text?.toString()?.contains("Updated") == true }
        val seqBeforeRestoreOpen = probeSeq.get()
        clickTextOrDesc("Open")
        waitNode("Preview studio reopened after restore") { it.contentDescription?.toString() == "Preview studio" }
        val restoredSnap = waitProbe("restored styles.css v1 without stale cache", seqBeforeRestoreOpen, timeoutMs = 12_000L) { snap ->
            snap.ver == "v1"
        }
        SystemClock.sleep(350)
        saveShot("preview_restored_v1")

        // 8. Empty state -> 1-tap Ask agent to start app.
        stage = "verify-ask-agent-start-app"
        runOnMainSync {
            activeTunnel.value = null
            targets.value = emptyList()
        }
        clickTextOrDesc("Ask agent to start app")
        SystemClock.sleep(200)
        require(askAgentTriggered) { "Expected Ask agent to start app callback to trigger" }

        result.putString("status", "ok")
        result.putString("page_url", capturedPageUrl)
        result.putString("viewport", capturedViewport)
        result.putInt("desktop_cw", desktopCw)
        result.putInt("desktop_vv", desktopVv)
        result.putString("restored_css_ver", restoredSnap.ver)
        result.putInt("console_errors", capturedConsoleCount)
        result.putInt("network_errors", capturedNetworkErrors.size)
        result.putString("inspected_component", capturedElementComponent)
        result.putInt("stroke_points", capturedStrokePoints)
        finish(Activity.RESULT_OK, result)
    } catch (failure: Throwable) {
        saveShot("failure_$stage")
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
