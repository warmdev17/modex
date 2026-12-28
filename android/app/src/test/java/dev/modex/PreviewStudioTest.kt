package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PreviewStudioTest {

    @Test
    fun backendCapabilitiesGatesPreviewRpcMethods() {
        val withoutPreview = BackendCapabilities.fromReady(
            JSONObject()
                .put("backend", "codex")
                .put("capabilities", JSONArray().put("session_status")),
        )
        assertFalse(withoutPreview.previewTunnel)
        assertFalse(withoutPreview.supports("preview/list"))
        assertFalse(withoutPreview.supports("preview/register"))
        assertFalse(withoutPreview.supports("preview/unregister"))

        val withPreview = BackendCapabilities.fromReady(
            JSONObject()
                .put("backend", "codex")
                .put("capabilities", JSONArray().put("session_status").put("preview_tunnel")),
        )
        assertTrue(withPreview.previewTunnel)
        assertTrue(withPreview.supports("preview/list"))
        assertTrue(withPreview.supports("preview/register"))
        assertTrue(withPreview.supports("preview/unregister"))
    }

    @Test
    fun parsePreviewPortInputAcceptsLoopbackFormsAndRejectsNonLoopback() {
        assertEquals(5173, parsePreviewPortInput("5173"))
        assertEquals(3000, parsePreviewPortInput(":3000"))
        assertEquals(8080, parsePreviewPortInput("localhost:8080"))
        assertEquals(4173, parsePreviewPortInput("127.0.0.1:4173"))
        assertEquals(5173, parsePreviewPortInput("http://127.0.0.1:5173/"))
        assertEquals(3001, parsePreviewPortInput("http://[::1]:3001"))
        assertEquals(8000, parsePreviewPortInput("  http://LOCALHOST:8000  "))

        for (bad in listOf(
            "",
            "0",
            "-1",
            "65536",
            "abc",
            "192.168.1.10:3000",
            "http://192.168.1.10:3000",
            "https://127.0.0.1:3000",
            "http://evil.example:5173",
            "http://user:pass@127.0.0.1:5173",
            "file:///etc/passwd",
        )) {
            assertNull("Expected rejection for $bad", parsePreviewPortInput(bad))
        }
    }

    @Test
    fun readPreviewTargetsFiltersUnsafeHostsAndParsesMetadata() {
        val result = JSONObject().put(
            "targets",
            JSONArray()
                .put(
                    JSONObject()
                        .put("id", "prev_1")
                        .put("url", "http://127.0.0.1:5173")
                        .put("host", "127.0.0.1")
                        .put("port", 5173)
                        .put("label", "Vite Dev")
                        .put("source", "registered")
                        .put("listening", true)
                        .put("workspace_match", true)
                        .put("process", "vite"),
                )
                .put(
                    JSONObject()
                        .put("id", "bad_ssrf")
                        .put("url", "http://10.0.0.5:8080")
                        .put("host", "10.0.0.5")
                        .put("port", 8080)
                        .put("source", "detected")
                        .put("listening", true),
                )
                .put(
                    JSONObject()
                        .put("id", "det_3000")
                        .put("url", "http://[::1]:3000")
                        .put("host", "::1")
                        .put("port", 3000)
                        .put("source", "detected")
                        .put("listening", true)
                        .put("process", "next-server"),
                ),
        )
        val targets = readPreviewTargets(result)
        assertEquals(2, targets.size)
        assertEquals("prev_1", targets[0].id)
        assertTrue(targets[0].isRegistered)
        assertEquals("Vite Dev", targets[0].displayLabel)
        assertEquals("::1", targets[1].host)
        assertEquals(3000, targets[1].port)
        assertEquals("next-server · :3000", targets[1].displayLabel)
    }

    @Test
    fun navigationAllowlistLocksWebViewToActiveLoopbackTunnelOrigin() {
        assertTrue(isAllowedPreviewNavigation("http://127.0.0.1:43210/", 43210))
        assertTrue(isAllowedPreviewNavigation("http://127.0.0.1:43210/dashboard?tab=1#top", 43210))
        assertTrue(isAllowedPreviewNavigation("http://localhost:43210/login", 43210))

        for (blocked in listOf(
            null,
            "",
            "about:blank",
            "file:///data/data/dev.modex/shared_prefs/host.xml",
            "content://dev.modex.attachments/foo",
            "javascript:alert(1)",
            "intent://scan/#Intent;scheme=zxing;end",
            "https://127.0.0.1:43210/",
            "http://127.0.0.1:43211/",
            "http://192.168.1.5:43210/",
            "https://example.com/",
            "http://127.0.0.1:43210@evil.com/",
        )) {
            assertFalse("Expected blocked navigation: $blocked", isAllowedPreviewNavigation(blocked, 43210))
        }

        assertTrue(isBlockedPreviewSubresourceScheme("file:///etc/hosts"))
        assertTrue(isBlockedPreviewSubresourceScheme("content://media/external/images/1"))
        assertFalse(isBlockedPreviewSubresourceScheme("https://fonts.googleapis.com/css2"))
        assertFalse(isBlockedPreviewSubresourceScheme("http://127.0.0.1:43210/app.js"))
    }

    @Test
    fun coordinateMappingAndNormalizedBoundsHandleLetterboxedImage() {
        // Image displayed inside [100..500] x [200..400] (400x200 rect).
        val p1 = mapPointToNormalizedImage(140f, 220f, 100f, 200f, 400f, 200f)
        val p2 = mapPointToNormalizedImage(300f, 350f, 100f, 200f, 400f, 200f)
        assertNotNull(p1)
        assertNotNull(p2)
        assertEquals(0.10f, p1!!.x, 0.001f)
        assertEquals(0.10f, p1.y, 0.001f)
        assertEquals(0.50f, p2!!.x, 0.001f)
        assertEquals(0.75f, p2.y, 0.001f)

        // Outside letterbox area returns null when clamp=false, clamped when clamp=true.
        assertNull(mapPointToNormalizedImage(50f, 220f, 100f, 200f, 400f, 200f, clamp = false))
        val clamped = mapPointToNormalizedImage(50f, 500f, 100f, 200f, 400f, 200f, clamp = true)
        assertEquals(0f, clamped!!.x, 0.001f)
        assertEquals(1f, clamped.y, 0.001f)

        val bounds = computeAnnotationBounds(
            listOf(PreviewAnnotationStroke(listOf(p1, p2), colorArgb = 0xFFF38BA8L)),
            padding = 0.02f,
        )
        assertNotNull(bounds)
        assertEquals(0.08f, bounds!!.x, 0.001f)
        assertEquals(0.08f, bounds.y, 0.001f)
        assertEquals(0.44f, bounds.w, 0.001f)
        assertEquals(0.69f, bounds.h, 0.001f)
        assertTrue(bounds.x + bounds.w <= 1.0f)
        assertTrue(bounds.y + bounds.h <= 1.0f)

        // Single tap point still produces a valid non-zero box inside [0, 1].
        val pointBounds = computeAnnotationBounds(
            listOf(PreviewAnnotationStroke(listOf(NormalizedPoint(0.99f, 0.99f)), colorArgb = 0xFFF38BA8L)),
            padding = 0.02f,
        )
        assertNotNull(pointBounds)
        assertTrue(pointBounds!!.w > 0f && pointBounds.h > 0f)
        assertTrue(pointBounds.x >= 0f && pointBounds.y >= 0f)
        assertTrue(pointBounds.x + pointBounds.w <= 1.0f && pointBounds.y + pointBounds.h <= 1.0f)
    }

    @Test
    fun rewriteUrlAndStructuredPartsLowerCleanly() {
        val target = PreviewTarget(
            id = "prev_1",
            url = "http://127.0.0.1:5173",
            host = "127.0.0.1",
            port = 5173,
            label = "Vite",
            source = "registered",
            listening = true,
        )
        assertEquals(
            "http://127.0.0.1:5173/pricing?plan=pro",
            rewritePreviewUrlToRemote("http://127.0.0.1:44123/pricing?plan=pro", 44123, target),
        )
        assertEquals(
            "http://127.0.0.1:5173",
            rewritePreviewUrlToRemote("about:blank", 44123, target),
        )

        val payload = PreviewAnnotationPayload(
            uploadedPath = "/home/user/.local/state/modex-phone/attachments/abc/preview.png",
            pageUrl = "http://127.0.0.1:5173/pricing",
            viewport = "390x844 (mobile)",
            bounds = NormalizedBounds(0.10f, 0.20f, 0.40f, 0.15f),
            comment = "Fix button padding",
            voiceTranscript = "Make it align with the header",
            consoleErrors = listOf("TypeError: Cannot read properties of undefined (reading 'map')"),
        )
        val parts = buildPreviewAnnotationParts(payload)
        assertEquals(3, parts.length())
        val leadText = parts.getJSONObject(0)
        assertEquals("text", leadText.getString("type"))
        assertEquals("Fix button padding", leadText.getString("text"))

        val ann = parts.getJSONObject(1)
        assertEquals("annotation", ann.getString("type"))
        assertEquals(payload.uploadedPath, ann.getString("path"))
        assertEquals("http://127.0.0.1:5173/pricing", ann.getString("url"))
        assertEquals("390x844 (mobile)", ann.getString("viewport"))
        assertFalse(ann.getString("text").contains("Fix button padding"))
        assertTrue(ann.getString("text").contains("Console errors:"))
        assertEquals(0.10, ann.getJSONObject("bounds").getDouble("x"), 0.001)

        val voice = parts.getJSONObject(2)
        assertEquals("voice_note", voice.getString("type"))
        assertEquals("Make it align with the header", voice.getString("transcript"))

        val display = formatLocalPreviewDisplayText(payload)
        assertTrue(display.startsWith("Fix button padding\n\n"))
        assertEquals(1, Regex("Fix button padding").findAll(display).count())
        assertTrue(display.contains("http://127.0.0.1:5173/pricing"))
        assertTrue(display.contains("Make it align with the header"))
    }

    @Test
    fun consoleErrorBufferDeduplicatesAndCapsAtTen() {
        var list = emptyList<PreviewConsoleError>()
        repeat(15) { i ->
            list = appendConsoleError(list, "Error #$i\nline2", "app.js", i + 1, nowMs = i.toLong())
        }
        assertEquals(10, list.size)
        assertEquals("Error #5 line2", list.first().message)
        assertEquals("Error #14 line2", list.last().message)

        // Consecutive duplicate ignored.
        val afterDup = appendConsoleError(list, "Error #14 line2", "app.js", 15, nowMs = 99L)
        assertEquals(10, afterDup.size)
    }

    @Test
    fun readPreviewTargetCanonicalizesUntrustedWireUrl() {
        val spoofed = JSONObject()
            .put("id", "prev_spoof")
            .put("url", "https://evil.example/phish")
            .put("host", "127.0.0.1")
            .put("port", 5173)
            .put("source", "registered")
            .put("listening", true)
        val parsed = readPreviewTarget(spoofed)
        assertNotNull(parsed)
        assertEquals("http://127.0.0.1:5173", parsed!!.url)

        val ipv6 = JSONObject()
            .put("id", "prev_v6")
            .put("url", "javascript:alert(1)")
            .put("host", "[::1]")
            .put("port", 3000)
            .put("source", "detected")
            .put("listening", true)
        val parsedV6 = readPreviewTarget(ipv6)
        assertNotNull(parsedV6)
        assertEquals("::1", parsedV6!!.host)
        assertEquals("http://[::1]:3000", parsedV6.url)
    }

    @Test
    fun subresourceFilterBlocksCrossPortLoopbackAndCleartextExternal() {
        assertTrue(isAllowedPreviewSubresource("http://127.0.0.1:43210/assets/app.js", isForMainFrame = false, activeLocalPort = 43210))
        assertTrue(isAllowedPreviewSubresource("http://localhost:43210/api/items", isForMainFrame = false, activeLocalPort = 43210))
        assertTrue(isAllowedPreviewSubresource("ws://127.0.0.1:43210/__vite_hmr", isForMainFrame = false, activeLocalPort = 43210))
        assertTrue(isAllowedPreviewSubresource("https://cdn.jsdelivr.net/npm/react.js", isForMainFrame = false, activeLocalPort = 43210))
        assertTrue(isAllowedPreviewSubresource("data:image/png;base64,AAAA", isForMainFrame = false, activeLocalPort = 43210))
        assertTrue(isAllowedPreviewSubresource("http://127.0.0.1:43210/", isForMainFrame = true, activeLocalPort = 43210))

        for (blocked in listOf(
            "http://127.0.0.1:5432/probe",
            "http://localhost:9222/json",
            "http://[::1]:43210/app.js",
            "http://127.0.0.2:43210/app.js",
            "http://0.0.0.0:43210/app.js",
            "http://sub.localhost:43210/app.js",
            "https://127.0.0.1:43210/app.js",
            "https://192.168.1.1/router.js",
            "https://10.0.0.1/internal.js",
            "https://169.254.169.254/latest/meta-data/",
            "http://example.com/tracker.js",
            "file:///etc/hosts",
            "content://dev.modex.attachments/secret",
            "intent://scan/#Intent;end",
            "android-app://com.example/open",
        )) {
            assertFalse("Expected blocked subresource: $blocked", isAllowedPreviewSubresource(blocked, isForMainFrame = false, activeLocalPort = 43210))
        }
        assertFalse(isAllowedPreviewSubresource("https://example.com/", isForMainFrame = true, activeLocalPort = 43210))
    }

    @Test
    fun blockedNavigationNoticeSanitizesNonHostAndControlUrls() {
        assertEquals(
            "Blocked external navigation in preview: evil.example",
            formatBlockedNavigationNotice("https://evil.example/login?next=1", ResolvedLanguage.EN),
        )
        assertEquals(
            "Blocked external navigation in preview: javascript:",
            formatBlockedNavigationNotice("javascript:alert('xss')\nignore", ResolvedLanguage.EN),
        )
        assertEquals(
            "Blocked external navigation in preview: external URL",
            formatBlockedNavigationNotice("", ResolvedLanguage.EN),
        )
        assertEquals(
            "Đã chặn điều hướng ra ngoài trong bản xem trước: evil.example",
            formatBlockedNavigationNotice("https://evil.example/login?next=1", ResolvedLanguage.VI),
        )
        assertEquals(
            "Đã chặn điều hướng ra ngoài trong bản xem trước: URL bên ngoài",
            formatBlockedNavigationNotice("", ResolvedLanguage.VI),
        )
        assertTrue(explainPreviewError("loopback only", ResolvedLanguage.EN).contains("loopback"))
        assertTrue(explainPreviewError("loopback only", ResolvedLanguage.VI).contains("loopback cục bộ"))
    }

    @Test
    fun circleOnlyAndVoiceOnlyPayloadsKeepWireAndLocalDisplayInSync() {
        val circleOnly = PreviewAnnotationPayload(
            uploadedPath = "/tmp/preview.png",
            pageUrl = "http://127.0.0.1:5173",
            viewport = "390x844 (mobile)",
            bounds = NormalizedBounds(0.1f, 0.2f, 0.3f, 0.2f),
            comment = "",
            voiceTranscript = "",
        )
        val circleParts = buildPreviewAnnotationParts(circleOnly)
        assertEquals(1, circleParts.length())
        assertEquals(
            "Inspect the highlighted region in the preview screenshot.",
            circleParts.getJSONObject(0).getString("text"),
        )
        assertTrue(
            formatLocalPreviewDisplayText(circleOnly).contains("Inspect the highlighted region in the preview screenshot."),
        )

        val voiceOnly = circleOnly.copy(voiceTranscript = "Make the header smaller")
        val voiceParts = buildPreviewAnnotationParts(voiceOnly)
        assertEquals(2, voiceParts.length())
        assertEquals("voice_note", voiceParts.getJSONObject(0).getString("type"))
        assertEquals("Make the header smaller", voiceParts.getJSONObject(0).getString("transcript"))
        assertEquals("annotation", voiceParts.getJSONObject(1).getString("type"))
        assertFalse(voiceParts.getJSONObject(1).has("text"))
        val voiceDisplay = formatLocalPreviewDisplayText(voiceOnly)
        assertTrue(voiceDisplay.startsWith("[Voice note] Make the header smaller\n\n"))
        assertEquals(1, Regex("Make the header smaller").findAll(voiceDisplay).count())
        assertFalse(voiceDisplay.contains("Inspect the highlighted region"))

        val commentOnly = circleOnly.copy(comment = "Make hero CTA green")
        val commentParts = buildPreviewAnnotationParts(commentOnly)
        assertEquals(2, commentParts.length())
        assertEquals("text", commentParts.getJSONObject(0).getString("type"))
        assertEquals("Make hero CTA green", commentParts.getJSONObject(0).getString("text"))
        assertEquals("annotation", commentParts.getJSONObject(1).getString("type"))
        assertFalse(commentParts.getJSONObject(1).has("text"))
        val commentDisplay = formatLocalPreviewDisplayText(commentOnly)
        assertTrue(commentDisplay.startsWith("Make hero CTA green\n\n[Visual annotation"))
        assertEquals(1, Regex("Make hero CTA green").findAll(commentDisplay).count())
    }

    @Test
    fun desktopViewportScaleScriptAndCssTagEnforceDesktopWidth() {
        val phoneScale = computeDesktopInitialScale(viewWidthPx = 1240, density = 3.0f)
        assertEquals(413.33f / 1280f, phoneScale, 0.01f)
        assertEquals(1.0f, computeDesktopInitialScale(viewWidthPx = 3600, density = 2.0f), 0.001f)
        assertEquals(0.2f, computeDesktopInitialScale(viewWidthPx = 100, density = 3.0f), 0.001f)

        val script = buildDesktopViewportScript(widthPx = DESKTOP_VIEWPORT_WIDTH_CSS, initialScale = 0.323f)
        assertTrue(script.contains("width=1280"))
        assertTrue(script.contains("initial-scale=0.323"))
        assertTrue(script.contains("maximum-scale=0.323"))
        assertTrue(script.contains("maximum-scale=5.0"))
        assertTrue(script.contains("requestAnimationFrame"))
        assertTrue(script.contains("__modexUserInteracted"))
        assertTrue(script.contains("MutationObserver"))
        assertTrue(script.contains("dispatchEvent(new Event('resize'))"))

        assertEquals(
            "413x728 (mobile)",
            formatPreviewViewportTag(1240, 2184, 3.0f, PreviewViewportPreset.MOBILE),
        )
        assertEquals(
            "1280x2256 (desktop)",
            formatPreviewViewportTag(1240, 2184, 3.0f, PreviewViewportPreset.DESKTOP),
        )
    }

    @Test
    fun parseLocalPreviewUrlAcceptsLoopbackRoutesAndRejectsExcludedOrExternal() {
        assertEquals(
            PreviewLoopbackLink("localhost", 3001, "/checkout?step=2#pay"),
            parseLocalPreviewUrl("http://localhost:3001/checkout?step=2#pay"),
        )
        assertEquals(
            PreviewLoopbackLink("127.0.0.1", 5173, "/"),
            parseLocalPreviewUrl("http://127.0.0.1:5173"),
        )
        assertEquals(
            PreviewLoopbackLink("::1", 4321, "/docs"),
            parseLocalPreviewUrl("http://[::1]:4321/docs"),
        )
        assertEquals(
            PreviewLoopbackLink("localhost", 3000, "/login"),
            parseLocalPreviewUrl("localhost:3000/login"),
        )

        for (rejected in listOf(
            "",
            "https://localhost:3001/secure",
            "http://example.com:3001/",
            "http://192.168.1.5:3001/",
            "http://user:pass@localhost:3001/",
            "http://127.0.0.1:5432/postgres",
            "http://localhost:6379/",
            "http://127.0.0.1:5037/",
            "http://127.0.0.1:49374/api",
            "http://127.0.0.1:9222/json",
            "http://localhost:0/",
            "http://localhost:70000/",
            "http://localhost:3001/bad\nline",
        )) {
            assertNull("Expected rejection for $rejected", parseLocalPreviewUrl(rejected))
        }
    }

    @Test
    fun extractLoopbackLinksFromTextFindsUrlsAndStripsPunctuation() {
        val reply = """
            Dev server is ready!
            - Home: http://localhost:3001/
            - Checkout page: `http://127.0.0.1:3001/checkout?tab=card`.
            Ignore DB at http://127.0.0.1:5432 and prod https://example.com:3001/app.
            Also see (http://localhost:5173/admin)!
        """.trimIndent()

        val links = extractLoopbackLinksFromText(reply)
        assertEquals(3, links.size)
        assertEquals(PreviewLoopbackLink("localhost", 3001, "/"), links[0])
        assertEquals(PreviewLoopbackLink("127.0.0.1", 3001, "/checkout?tab=card"), links[1])
        assertEquals(PreviewLoopbackLink("localhost", 5173, "/admin"), links[2])
    }

    @Test
    fun resolveAutoPreviewSuggestionPrioritizesWorkspaceAndAgentMentionedPath() {
        val wsTarget = PreviewTarget(
            id = "det_3001",
            url = "http://127.0.0.1:3001",
            host = "127.0.0.1",
            port = 3001,
            label = "next-server · :3001",
            source = "detected",
            listening = true,
            workspaceMatch = true,
            process = "next-server",
        )
        val otherTarget = PreviewTarget(
            id = "det_8080",
            url = "http://127.0.0.1:8080",
            host = "127.0.0.1",
            port = 8080,
            label = "python · :8080",
            source = "detected",
            listening = true,
            workspaceMatch = false,
            process = "python",
        )
        val offlineWs = wsTarget.copy(id = "reg_3000", port = 3000, listening = false, source = "registered")

        // No tunnel, no links -> picks listening workspace target, ignores non-workspace & offline.
        val first = resolveAutoPreviewSuggestion(
            targets = listOf(offlineWs, otherTarget, wsTarget),
            activeTunnel = null,
            dismissedPorts = emptySet(),
            recentLinks = emptyList(),
        )
        assertEquals(PreviewSuggestion(wsTarget, "/", mentionedByAgent = false), first)

        // Agent explicitly mentioned /checkout on :3001 -> carries route path.
        val withLink = resolveAutoPreviewSuggestion(
            targets = listOf(wsTarget, otherTarget),
            activeTunnel = null,
            dismissedPorts = emptySet(),
            recentLinks = listOf(PreviewLoopbackLink("localhost", 3001, "/checkout")),
        )
        assertEquals(PreviewSuggestion(wsTarget, "/checkout", mentionedByAgent = true), withLink)

        // Agent mentioned non-workspace listening port (e.g. Docker container on :8080) -> allowed!
        val mentionedExternal = resolveAutoPreviewSuggestion(
            targets = listOf(otherTarget),
            activeTunnel = null,
            dismissedPorts = emptySet(),
            recentLinks = listOf(PreviewLoopbackLink("localhost", 8080, "/docs")),
        )
        assertEquals(PreviewSuggestion(otherTarget, "/docs", mentionedByAgent = true), mentionedExternal)

        // Dismissed port is suppressed.
        assertNull(
            resolveAutoPreviewSuggestion(
                targets = listOf(wsTarget),
                activeTunnel = null,
                dismissedPorts = setOf(3001),
                recentLinks = emptyList(),
            ),
        )

        // Active tunnel suppresses suggestion card (PreviewActiveBar is shown instead).
        assertNull(
            resolveAutoPreviewSuggestion(
                targets = listOf(wsTarget),
                activeTunnel = PreviewTunnel(wsTarget, 41234),
                dismissedPorts = emptySet(),
                recentLinks = emptyList(),
            ),
        )

        // Auto-detected emulator/build/ephemeral noise targets must NOT pop up PreviewReadyCard
        // unless explicitly registered or mentioned by the assistant.
        val qemuTarget = wsTarget.copy(id = "det_8554", port = 8554, url = "http://127.0.0.1:8554", process = "qemu-system-x86", label = "qemu-system-x86 · :8554")
        val netsimTarget = wsTarget.copy(id = "det_37123", port = 37123, url = "http://127.0.0.1:37123", process = "netsimd", label = "netsimd · :37123")
        val gradleTarget = wsTarget.copy(id = "det_39167", port = 39167, url = "http://127.0.0.1:39167", process = "java", label = "java · :39167")
        assertNull(
            resolveAutoPreviewSuggestion(
                targets = listOf(qemuTarget, netsimTarget, gradleTarget),
                activeTunnel = null,
                dismissedPorts = emptySet(),
                recentLinks = emptyList(),
            ),
        )
        // Explicit agent mention overrides the ephemeral guard.
        assertEquals(
            PreviewSuggestion(gradleTarget, "/status", mentionedByAgent = true),
            resolveAutoPreviewSuggestion(
                targets = listOf(gradleTarget),
                activeTunnel = null,
                dismissedPorts = emptySet(),
                recentLinks = listOf(PreviewLoopbackLink("127.0.0.1", 39167, "/status")),
            ),
        )
        // Explicitly registered custom port is always eligible.
        val regEphemeral = gradleTarget.copy(id = "prev_39167", source = "registered")
        assertEquals(
            PreviewSuggestion(regEphemeral, "/", mentionedByAgent = false),
            resolveAutoPreviewSuggestion(
                targets = listOf(regEphemeral),
                activeTunnel = null,
                dismissedPorts = emptySet(),
                recentLinks = emptyList(),
            ),
        )
    }

    @Test
    fun normalizePreviewRouteInputAndCompactPathEnforceSameOrigin() {
        assertEquals("http://127.0.0.1:43210/", normalizePreviewRouteInput("", 43210))
        assertEquals("http://127.0.0.1:43210/checkout", normalizePreviewRouteInput("/checkout", 43210))
        assertEquals("http://127.0.0.1:43210/checkout?tab=1", normalizePreviewRouteInput("checkout?tab=1", 43210))
        assertEquals("http://127.0.0.1:43210/about#team", normalizePreviewRouteInput("http://localhost:3001/about#team", 43210))
        assertEquals("http://127.0.0.1:43210/about", normalizePreviewRouteInput("127.0.0.1:3001/about", 43210))
        assertEquals("http://127.0.0.1:43210/docs", normalizePreviewRouteInput("[::1]:3001/docs", 43210))
        assertEquals(
            listOf(PreviewLoopbackLink("localhost", 3001, "/?tab=2")),
            extractLoopbackLinksFromText("Check http://localhost:3001?tab=2 now"),
        )
        assertNull(normalizePreviewRouteInput("https://evil.example/phish", 43210))
        assertNull(normalizePreviewRouteInput("javascript:alert(1)", 43210))
        assertNull(normalizePreviewRouteInput("file:///etc/passwd", 43210))
        assertNull(normalizePreviewRouteInput("/bad\npath", 43210))

        val target = PreviewTarget("det_3001", "http://127.0.0.1:3001", "127.0.0.1", 3001, "next-server · :3001", "detected", true)
        assertEquals(":3001", formatCompactPreviewPath("http://127.0.0.1:3001", target))
        assertEquals(":3001/checkout?tab=1", formatCompactPreviewPath("http://127.0.0.1:3001/checkout?tab=1", target))
        assertEquals(
            "http://127.0.0.1:43210/checkout",
            PreviewTunnel(target, 43210, "/checkout").initialUrl,
        )
    }

    @Test
    fun inspectScriptAndParserSanitizeElementMetadataAndShortenWorkspacePaths() {
        val script = buildElementInspectScript(0.5f, 0.25f)
        assertTrue(script.contains("visualViewport"))
        assertTrue(script.contains("elementFromPoint"))
        assertTrue(script.contains("__reactFiber$"))
        assertTrue(script.contains("_debugSource"))

        val inner = JSONObject()
            .put("tag", "button")
            .put("selector", "main > div.grid > button.cta\n")
            .put("component", "ProductCard")
            .put("source", "/home/warmdev/Workspace/app/src/components/ProductCard.tsx:42")
            .put("textSnippet", "Add to\tcart   now")
            .put("bounds", JSONObject().put("x", 0.1).put("y", 0.2).put("w", 0.4).put("h", 0.12))
        val doubleEncoded = JSONObject.quote(inner.toString())

        val parsed = parseInspectedElementJson(doubleEncoded)
        assertNotNull(parsed)
        assertEquals("button", parsed!!.tag)
        assertEquals("main > div.grid > button.cta", parsed.selector)
        assertEquals("ProductCard", parsed.component)
        assertEquals("<ProductCard />", parsed.displayTitle)
        assertEquals("Add to cart now", parsed.textSnippet)
        assertEquals(
            "src/components/ProductCard.tsx:42",
            shortenInspectSource(parsed.source, "/home/warmdev/Workspace/app"),
        )
        assertNull(parseInspectedElementJson("null"))
        assertNull(parseInspectedElementJson(""))
    }

    @Test
    fun appendNetworkErrorStripsSecretsSkipsFaviconAndCapsRingBuffer() {
        val start = appendNetworkError(
            existing = emptyList(),
            method = "POST",
            rawUrl = "http://127.0.0.1:43210/api/checkout?token=secret123&api_key=abc#frag",
            activeLocalPort = 43210,
            statusCode = 500,
            reason = "Internal Server Error",
            nowMs = 1000L,
        )
        assertEquals(1, start.size)
        assertEquals("/api/checkout", start[0].path)
        assertEquals("POST /api/checkout -> 500 Internal Server Error", start[0].formatSummary(ResolvedLanguage.EN))
        assertEquals(
            "GET /api/ping -> Lỗi mạng (timeout)",
            PreviewNetworkError("GET", "/api/ping", 0, "timeout").formatSummary(ResolvedLanguage.VI),
        )
        assertFalse(start[0].formatSummary().contains("secret123"))

        // Cross-origin strips query & userinfo too, even on non-RFC3986 URLs with unescaped braces.
        val cross = appendNetworkError(
            existing = start,
            method = "GET",
            rawUrl = "https://user:pw@api.example.com/v1/items?secret=1",
            activeLocalPort = 43210,
            statusCode = 403,
            reason = "Forbidden",
            nowMs = 2000L,
        )
        assertEquals(2, cross.size)
        assertEquals("https://api.example.com/v1/items", cross[1].path)
        assertFalse(cross[1].formatSummary().contains("user:pw"))
        assertFalse(cross[1].formatSummary().contains("secret=1"))

        val malformed = sanitizeNetworkErrorPath(
            """https://alice:topsecret@api.example.com:8443/v1/search?filter={"a":1}&token=xyz#frag""",
            activeLocalPort = 43210,
        )
        assertEquals("https://api.example.com:8443/v1/search", malformed)
        assertFalse(malformed.contains("alice"))
        assertFalse(malformed.contains("topsecret"))
        assertFalse(malformed.contains("xyz"))
        assertEquals("data:", sanitizeNetworkErrorPath("data:text/plain;base64,SGVsbG8=", activeLocalPort = 43210))

        // /favicon.ico 404 spam is ignored.
        val afterFavicon = appendNetworkError(
            existing = cross,
            method = "GET",
            rawUrl = "http://127.0.0.1:43210/favicon.ico",
            activeLocalPort = 43210,
            statusCode = 404,
            reason = "Not Found",
            nowMs = 3000L,
        )
        assertEquals(2, afterFavicon.size)

        // Ring buffer capped at 10 entries.
        var ring = emptyList<PreviewNetworkError>()
        for (i in 1..15) {
            ring = appendNetworkError(ring, "GET", "http://127.0.0.1:43210/api/item/$i", 43210, 502, "Bad Gateway", i.toLong())
        }
        assertEquals(10, ring.size)
        assertEquals("/api/item/6", ring.first().path)
        assertEquals("/api/item/15", ring.last().path)
    }

    @Test
    fun annotationPayloadIncludesInspectedElementAndNetworkErrorsWithFallbackBounds() {
        val inspected = PreviewInspectedElement(
            tag = "button",
            selector = "article.card > button.buy",
            component = "ProductCard",
            source = "src/components/ProductCard.tsx:42",
            textSnippet = "Add to cart",
            bounds = NormalizedBounds(0.2f, 0.3f, 0.25f, 0.08f),
        )
        val payload = PreviewAnnotationPayload(
            uploadedPath = "/tmp/preview.png",
            pageUrl = "http://127.0.0.1:3001/shop",
            viewport = "1280x2256 (desktop)",
            bounds = null,
            comment = "Fix text overflow",
            voiceTranscript = "",
            consoleErrors = listOf("TypeError: undefined is not a function"),
            networkErrors = listOf("POST /api/cart -> 500 Internal Server Error"),
            inspectedElement = inspected,
        )
        val parts = buildPreviewAnnotationParts(payload)
        assertEquals(2, parts.length())
        assertEquals("text", parts.getJSONObject(0).getString("type"))
        assertEquals("Fix text overflow", parts.getJSONObject(0).getString("text"))
        val ann = parts.getJSONObject(1)
        assertEquals("annotation", ann.getString("type"))
        assertTrue(ann.has("bounds"))
        assertEquals(0.2, ann.getJSONObject("bounds").getDouble("x"), 0.001)
        val text = ann.getString("text")
        assertTrue(text.contains("Target element: <ProductCard /> (src/components/ProductCard.tsx:42)"))
        assertTrue(text.contains("selector: article.card > button.buy"))
        assertFalse(text.contains("Fix text overflow"))
        assertTrue(text.contains("Console errors:"))
        assertTrue(text.contains("Network errors:"))
        assertTrue(text.contains("POST /api/cart -> 500 Internal Server Error"))

        val localDisplay = formatLocalPreviewDisplayText(payload)
        assertTrue(localDisplay.startsWith("Fix text overflow\n\n"))
        assertEquals(1, Regex("Fix text overflow").findAll(localDisplay).count())
        assertTrue(localDisplay.contains("region=(0.20,0.30,0.25,0.08)"))
        assertTrue(localDisplay.contains("Target element: <ProductCard />"))
        assertTrue(localDisplay.contains("Network errors:"))
    }

    @Test
    fun shouldMarkPreviewUpdatedAfterRestoreRequiresActiveTunnelAndFileChanges() {
        val modified = CheckpointRestoreOutcome(
            restoredId = "cp_1",
            safetyCheckpoint = null,
            filesAdded = 0,
            filesModified = 1,
            filesDeleted = 0,
        )
        val added = modified.copy(filesAdded = 1, filesModified = 0)
        val deleted = modified.copy(filesModified = 0, filesDeleted = 1)
        val noOp = modified.copy(filesModified = 0)

        assertTrue(shouldMarkPreviewUpdatedAfterRestore(modified, hasActiveTunnel = true))
        assertTrue(shouldMarkPreviewUpdatedAfterRestore(added, hasActiveTunnel = true))
        assertTrue(shouldMarkPreviewUpdatedAfterRestore(deleted, hasActiveTunnel = true))
        assertFalse(shouldMarkPreviewUpdatedAfterRestore(noOp, hasActiveTunnel = true))
        assertFalse(shouldMarkPreviewUpdatedAfterRestore(modified, hasActiveTunnel = false))
    }

    @Test
    fun latestAssistantPreviewLinksReadsOnlyMostRecentAssistantMessage() {
        val entries = listOf(
            ChatEntry(id = "1", role = "Assistant", text = "Old server http://localhost:3000/old"),
            ChatEntry(id = "2", role = "You", text = "Run on 3001 instead http://localhost:9999"),
            ChatEntry(id = "3", role = "Assistant", text = "Ready at http://localhost:3001/dashboard"),
            ChatEntry(id = "4", role = "command", text = "npm run dev http://localhost:4000"),
            ChatEntry(id = "5", role = "reasoning", text = "checking http://localhost:5000"),
        )
        assertEquals(
            listOf(PreviewLoopbackLink("localhost", 3001, "/dashboard")),
            latestAssistantPreviewLinks(entries),
        )
        assertEquals(emptyList<PreviewLoopbackLink>(), latestAssistantPreviewLinks(listOf(ChatEntry(id = "1", role = "You", text = "http://localhost:3001"))))
    }

    @Test
    fun closingActivePreviewTunnelWithDismissPreventsImmediateSuggestionReappearance() {
        val target = PreviewTarget(
            id = "prev_4173",
            url = "http://127.0.0.1:4173",
            host = "127.0.0.1",
            port = 4173,
            label = "python3 · :4173",
            source = "detected",
            listening = true,
            workspaceMatch = true,
            process = "python3",
        )
        val tunnel = PreviewTunnel(target = target, localPort = 43210)
        // Internal reset (dismissPort = false) keeps suggestions eligible.
        val internalDismissed = dismissPortOnTunnelClose(emptySet(), tunnel, dismissPort = false)
        assertEquals(emptySet<Int>(), internalDismissed)
        assertNotNull(resolveAutoPreviewSuggestion(listOf(target), null, internalDismissed, emptyList()))

        // Explicit user close (dismissPort = true) suppresses the same port in one tap.
        val userDismissed = dismissPortOnTunnelClose(emptySet(), tunnel, dismissPort = true)
        assertEquals(setOf(4173), userDismissed)
        assertNull(resolveAutoPreviewSuggestion(listOf(target), null, userDismissed, emptyList()))
    }

    @Test
    fun latestOrchestratorPreviewLinksExtractsFromFinalSummaryAndLatestAgentStep() {
        val run = OrchestratorRun(
            id = "orch_prev_1",
            conversationId = "",
            workspace = "/work/app",
            finalSummary = "Deployed preview at http://127.0.0.1:4173/cosmic",
            steps = listOf(
                OrchestratorRunStep(
                    id = "step-1",
                    role = "planner",
                    round = 1,
                    agent = "antigravity",
                    output = "Plan mentions http://localhost:9999/old",
                ),
                OrchestratorRunStep(
                    id = "step-2",
                    role = "implementer",
                    round = 1,
                    agent = "codex",
                    output = "Running at http://localhost:4173/cosmic and http://localhost:5173/admin",
                ),
                OrchestratorRunStep(
                    id = "step-3",
                    role = "user",
                    round = 0,
                    agent = "",
                    output = "Please ignore http://localhost:8080/user-only",
                ),
            ),
        )
        val links = latestOrchestratorPreviewLinks(run)
        assertEquals(
            listOf(
                PreviewLoopbackLink("127.0.0.1", 4173, "/cosmic"),
                PreviewLoopbackLink("localhost", 5173, "/admin"),
            ),
            links,
        )
        assertEquals(emptyList<PreviewLoopbackLink>(), latestOrchestratorPreviewLinks(null))
    }

    @Test
    fun referenceUrlValidationAndSubresourceGuardBlockUnsafeHosts() {
        assertEquals("https://linear.app/features", normalizeReferenceUrlInput("linear.app/features#hero"))
        assertEquals("https://stripe.com/pricing?plan=pro", normalizeReferenceUrlInput("HTTPS://Stripe.com:443/pricing?plan=pro"))
        assertTrue(isAllowedReferenceNavigation("https://linear.app/features"))
        assertTrue(isAllowedReferenceSubresource("https://cdn.linear.app/app.css", isForMainFrame = false))
        assertTrue(isAllowedReferenceSubresource("data:image/png;base64,abc", isForMainFrame = false))

        for (bad in listOf(
            "",
            "http://linear.app",
            "file:///etc/passwd",
            "javascript:alert(1)",
            "data:text/html,hi",
            "https://user:pass@linear.app/",
            "https://localhost/",
            "https://foo.localhost/",
            "https://printer.local/",
            "https://meta.internal/",
            "https://router.home.arpa/",
            "https://nas.lan/",
            "https://intranet/",
            "https://127.0.0.1/",
            "https://10.0.0.5/",
            "https://172.16.1.2/",
            "https://192.168.1.1/",
            "https://169.254.169.254/latest/meta-data/",
            "https://100.64.0.1/",
            "https://0.0.0.0/",
            "https://0177.0.0.1/",
            "https://0x7f000001/",
            "https://2130706433/",
            "https://[::1]/",
            "https://[::ffff:127.0.0.1]/",
            "https://linear.app:8443/",
            "//evil.example/path",
        )) {
            assertNull("Expected rejected reference URL: $bad", normalizeReferenceUrlInput(bad))
            assertFalse("Expected blocked reference nav: $bad", isAllowedReferenceNavigation(bad))
        }

        // External reference pages must never reach local tunnel or non-HTTPS subresources.
        assertFalse(isAllowedReferenceSubresource("http://127.0.0.1:43210/secret", isForMainFrame = false))
        assertFalse(isAllowedReferenceSubresource("https://127.0.0.1:43210/secret", isForMainFrame = false))
        assertFalse(isAllowedReferenceSubresource("http://cdn.linear.app/insecure.js", isForMainFrame = false))
        assertFalse(isAllowedReferenceSubresource("file:///etc/hosts", isForMainFrame = false))
        assertFalse(isAllowedReferenceSubresource("content://dev.modex.attachments/x", isForMainFrame = false))
    }

    @Test
    fun parseCssColorAndReferenceAnnotationPartsFrameExternalInspiration() {
        assertEquals(0xFF5E6AD2L, parseCssColorArgb("#5E6AD2"))
        assertEquals(0xFFFFFFFFL, parseCssColorArgb("#fff"))
        assertEquals(0xFF0A0B0CL, parseCssColorArgb("rgb(10, 11, 12)"))
        assertNull(parseCssColorArgb("rgba(0, 0, 0, 0)"))
        assertNull(parseCssColorArgb("transparent"))

        val rawJson = JSONObject.quote(
            JSONObject()
                .put("tag", "button")
                .put("selector", "button.cta")
                .put("textSnippet", "Get started")
                .put("isReference", true)
                .put("bounds", JSONObject().put("x", 0.1).put("y", 0.2).put("w", 0.3).put("h", 0.08))
                .put(
                    "styles",
                    JSONObject()
                        .put("widthPx", 148)
                        .put("heightPx", 40)
                        .put("backgroundColor", "#5E6AD2")
                        .put("color", "#FFFFFF")
                        .put("fontFamily", "Inter, sans-serif")
                        .put("fontSize", "14px")
                        .put("borderRadius", "8px"),
                )
                .toString(),
        )
        val el = parseInspectedElementJson(rawJson)
        assertNotNull(el)
        assertTrue(el!!.isReference)
        assertEquals("<button>", el.displayTitle)
        assertEquals("#5E6AD2", el.styles?.backgroundColor)
        assertTrue(el.styles?.formatSummary()?.contains("148x40px") == true)

        val payload = PreviewAnnotationPayload(
            uploadedPath = "/ws/.local/ref-shot.png",
            pageUrl = "https://linear.app/features",
            viewport = "1280x800 (desktop)",
            bounds = el.bounds,
            comment = "Borrow this pill button style",
            consoleErrors = listOf("SHOULD_NOT_LEAK_CONSOLE"),
            networkErrors = listOf("SHOULD_NOT_LEAK_NET"),
            inspectedElement = el,
            isReference = true,
        )
        val parts = buildPreviewAnnotationParts(payload)
        val ann = parts.getJSONObject(1)
        assertEquals("annotation", ann.getString("type"))
        assertEquals("reference", ann.getString("kind"))
        val annText = ann.getString("text")
        assertTrue(annText.contains("External UI design reference"))
        assertTrue(annText.contains("Computed styles:"))
        assertTrue(annText.contains("#5E6AD2"))
        assertFalse(annText.contains("SHOULD_NOT_LEAK"))

        val display = formatLocalPreviewDisplayText(payload)
        assertTrue(display.contains("[UI Reference annotation url=https://linear.app/features"))
        assertFalse(display.contains("SHOULD_NOT_LEAK"))
    }
}
