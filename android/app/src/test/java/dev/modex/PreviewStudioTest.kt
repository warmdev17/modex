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
        assertEquals(2, parts.length())
        val ann = parts.getJSONObject(0)
        assertEquals("annotation", ann.getString("type"))
        assertEquals(payload.uploadedPath, ann.getString("path"))
        assertEquals("http://127.0.0.1:5173/pricing", ann.getString("url"))
        assertEquals("390x844 (mobile)", ann.getString("viewport"))
        assertTrue(ann.getString("text").contains("Fix button padding"))
        assertTrue(ann.getString("text").contains("Console errors:"))
        assertEquals(0.10, ann.getJSONObject("bounds").getDouble("x"), 0.001)

        val voice = parts.getJSONObject(1)
        assertEquals("voice_note", voice.getString("type"))
        assertEquals("Make it align with the header", voice.getString("transcript"))

        val display = formatLocalPreviewDisplayText(payload)
        assertTrue(display.contains("Fix button padding"))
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
            formatBlockedNavigationNotice("https://evil.example/login?next=1"),
        )
        assertEquals(
            "Blocked external navigation in preview: javascript:",
            formatBlockedNavigationNotice("javascript:alert('xss')\nignore"),
        )
        assertEquals(
            "Blocked external navigation in preview: external URL",
            formatBlockedNavigationNotice(""),
        )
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
        assertFalse(voiceParts.getJSONObject(0).has("text"))
        assertEquals("Make the header smaller", voiceParts.getJSONObject(1).getString("transcript"))
        val voiceDisplay = formatLocalPreviewDisplayText(voiceOnly)
        assertEquals(1, Regex("Make the header smaller").findAll(voiceDisplay).count())
        assertFalse(voiceDisplay.contains("Inspect the highlighted region"))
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
}
