package dev.modex

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HostComputerTest {

    @Test
    fun capabilitiesParseComputerUseAndGateRPCs() {
        val ready = JSONObject()
            .put("backend", "codex")
            .put("capabilities", JSONArray().put("computer_use").put("preview_tunnel"))
        val caps = BackendCapabilities.fromReady(ready)
        assertTrue(caps.computerUse)
        COMPUTER_RPC_METHODS.forEach { method ->
            assertTrue("expected $method allowed", caps.supports(method))
        }

        val legacy = BackendCapabilities.fromReady(
            JSONObject().put("backend", "codex").put("capabilities", JSONArray().put("preview_tunnel")),
        )
        assertFalse(legacy.computerUse)
        assertFalse(legacy.supports("computer/status"))
        assertFalse(legacy.supports("computer/input"))
    }

    @Test
    fun viewportTapMapsFitCoordinatesAndRejectsLetterbox() {
        // 16:9 frame fitted inside 1000x1000 portrait/square box -> image occupies y in [218.75, 781.25].
        val center = mapViewportTapToNorm(500f, 500f, 1000f, 1000f, 1280, 720)
        assertEquals(500 to 500, center)
        assertNull(mapViewportTapToNorm(500f, 50f, 1000f, 1000f, 1280, 720))
        assertNull(mapViewportTapToNorm(500f, 950f, 1000f, 1000f, 1280, 720))
        assertNull(mapViewportTapToNorm(10f, 10f, 0f, 1000f, 1280, 720))
    }

    @Test
    fun controllerParsesStatusEventsAndResetsOnDisconnect() {
        var reqSeq = 1L
        val sent = mutableListOf<String>()
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { method, _, _ ->
                sent.add(method)
                reqSeq++
            },
        )
        ctrl.refreshStatus()
        assertEquals(listOf("computer/status"), sent)

        val statusRes = JSONObject()
            .put("id", 1)
            .put(
                "result",
                JSONObject()
                    .put("config", JSONObject().put("enabled", true).put("use_window_manager", true))
                    .put(
                        "diagnostics",
                        JSONObject()
                            .put("os", "linux")
                            .put("ready", true)
                            .put("tools", JSONArray().put(JSONObject().put("name", "Xvfb").put("available", true).put("required", true))),
                    )
                    .put("session", JSONObject().put("id", "cu-1").put("state", "running").put("display", ":99"))
                    .put("recent_actions", JSONArray()),
            )
        ctrl.applyResponse(1L, "computer/status", statusRes)
        assertTrue(ctrl.uiState.config.enabled)
        assertTrue(ctrl.uiState.diagnostics.ready)
        assertEquals("cu-1", ctrl.uiState.session?.id)

        // Actions bounded at MAX_COMPUTER_ACTIONS.
        repeat(MAX_COMPUTER_ACTIONS + 5) { idx ->
            ctrl.applyEvent(
                "computer/action",
                JSONObject().put("seq", idx.toLong()).put("session_id", "cu-1").put("actor", "agent").put("kind", "click").put("summary", "tap $idx"),
            )
        }
        assertEquals(MAX_COMPUTER_ACTIONS, ctrl.uiState.recentActions.size)

        // Takeover alert lifecycle.
        ctrl.applyEvent("computer/takeover_required", JSONObject().put("session_id", "cu-1").put("reason", "2FA"))
        assertNotNull(ctrl.uiState.takeoverAlert)
        assertEquals("2FA", ctrl.uiState.takeoverAlert?.reason)

        ctrl.resetOnDisconnect()
        assertNull(ctrl.uiState.session)
        assertNull(ctrl.uiState.takeoverAlert)
        assertTrue(ctrl.uiState.recentActions.isEmpty())
    }

    @Test
    fun browserStatusAndTabMentionsMapAndInsertCleanly() {
        val rawBrowser = JSONObject()
            .put("internal_running", true)
            .put("extension_connected", true)
            .put("extension_clients", 1)
            .put("active_tab_id", "ext:42")
            .put("view_source", "browser")
            .put("persistent_profile", true)
            .put("profile_exists", true)
            .put(
                "tabs",
                JSONArray().put(
                    JSONObject()
                        .put("id", "ext:42")
                        .put("source", "extension")
                        .put("slug", "ext-42-github-com")
                        .put("marker", "@tab:ext-42-github-com")
                        .put("title", "GitHub PR")
                        .put("url", "https://github.com/warmdev/modex")
                        .put("shared", true)
                        .put("attached", true)
                        .put("active", true),
                ),
            )
        val br = parseBrowserStatus(rawBrowser)
        assertTrue(br.internalRunning)
        assertTrue(br.extensionConnected)
        assertTrue(br.isLiveBrowser)
        assertEquals("browser", br.viewSource)
        assertEquals(1, br.tabs.size)

        val refs = browserTabsToPromptReferences(br.tabs)
        assertEquals(1, refs.size)
        assertEquals("browser_tab", refs[0].kind)
        assertEquals("@tab:ext-42-github-com", refs[0].marker)
        assertEquals("Chrome", refs[0].scope)

        val q = referenceQuery("Check @tab", 10)
        assertNotNull(q)
        val (inserted, _) = insertReference("Check @tab", q!!, refs[0])
        assertEquals("Check @tab:ext-42-github-com ", inserted)
    }

    @Test
    fun matchesPromptReferenceQueryHandlesTabPrefixesAndTitles() {
        val tabRef = PromptReference(
            kind = "browser_tab",
            name = "ext-7-watch",
            path = "tab://ext:7",
            title = "YouTube Music",
            description = "https://music.youtube.com/watch?v=123",
            scope = "Chrome",
            enabled = true,
            marker = "@tab:ext-7-watch",
        )
        val skillRef = PromptReference(
            kind = "skill",
            name = "deploy",
            path = "skill://deploy",
            title = "Deploy App",
            description = "Runs release pipeline",
            scope = "project",
            enabled = true,
            marker = "@deploy",
        )

        assertTrue(matchesPromptReferenceQuery(tabRef, ""))
        assertTrue(matchesPromptReferenceQuery(tabRef, "tab"))
        assertTrue(matchesPromptReferenceQuery(tabRef, "tab:"))
        assertTrue(matchesPromptReferenceQuery(tabRef, "tab:youtube"))
        assertTrue(matchesPromptReferenceQuery(tabRef, "youtube"))
        assertTrue(!matchesPromptReferenceQuery(tabRef, "tab:github"))

        assertTrue(matchesPromptReferenceQuery(skillRef, "deploy"))
        assertTrue(!matchesPromptReferenceQuery(skillRef, "tab:youtube"))
    }

    @Test
    fun parseBrowserStatusPreservesBrandsAndInstalledBrowsers() {
        val raw = JSONObject()
            .put("internal_running", false)
            .put("extension_connected", true)
            .put("extension_clients", 1)
            .put("view_source", "browser")
            .put(
                "tabs",
                JSONArray().put(
                    JSONObject()
                        .put("id", "ext:9")
                        .put("source", "extension")
                        .put("brand", "brave")
                        .put("slug", "ext-9-github-com")
                        .put("marker", "@tab:ext-9-github-com")
                        .put("title", "PR")
                        .put("url", "https://github.com")
                        .put("shared", true)
                        .put("attached", true)
                        .put("active", true),
                ),
            )
            .put(
                "installed_browsers",
                JSONArray()
                    .put(JSONObject().put("id", "chrome").put("name", "Google Chrome").put("manifest_installed", true).put("connected", false).put("tab_count", 0))
                    .put(JSONObject().put("id", "brave").put("name", "Brave").put("manifest_installed", true).put("connected", true).put("tab_count", 1)),
            )

        val br = parseBrowserStatus(raw)
        assertEquals("brave", br.tabs[0].brand)
        assertEquals(2, br.installedBrowsers.size)
        assertEquals("Brave", br.installedBrowsers[1].name)
        assertEquals("Brave", browserBrandLabel("brave", "extension"))
        assertEquals("Internal", browserBrandLabel("", "internal"))

        val refs = browserTabsToPromptReferences(br.tabs)
        assertEquals("brave", refs[0].pluginId)
        assertEquals("Brave", refs[0].scope)
    }

    @Test
    fun mcpAgentsParseAndRegisterUpdatesControllerState() {
        val agentsArr = JSONArray()
            .put(
                JSONObject()
                    .put("agent", "antigravity")
                    .put("label", "Antigravity")
                    .put("installed", true)
                    .put("registered", false)
                    .put("config_path", "~/.gemini/antigravity/mcp_config.json"),
            )
            .put(
                JSONObject()
                    .put("agent", "codex")
                    .put("label", "Codex")
                    .put("installed", true)
                    .put("registered", true)
                    .put("needs_update", true)
                    .put("config_path", "~/.codex/config.toml"),
            )
        val parsed = parseComputerStatus(
            JSONObject()
                .put("config", JSONObject().put("enabled", true))
                .put("diagnostics", JSONObject().put("os", "linux").put("ready", true))
                .put("mcp_agents", agentsArr),
        )
        assertNotNull(parsed)
        assertEquals(2, parsed!!.mcpAgents.size)
        assertTrue(parsed.mcpAgents[1].needsUpdate)

        val sent = mutableListOf<Pair<String, JSONObject>>()
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { method, params, _ ->
                sent.add(method to params)
                sent.size.toLong()
            },
        )
        ctrl.registerMcp("all", true)
        assertEquals("computer/mcp/register", sent[0].first)
        assertEquals("all", sent[0].second.getString("agent"))
        assertTrue(sent[0].second.getBoolean("enabled"))

        ctrl.applyResponse(
            1L,
            "computer/mcp/register",
            JSONObject().put(
                "result",
                JSONObject()
                    .put("ok", true)
                    .put("agent", "all")
                    .put("enabled", true)
                    .put(
                        "agents",
                        JSONArray().put(
                            JSONObject()
                                .put("agent", "codex")
                                .put("label", "Codex")
                                .put("installed", true)
                                .put("registered", true)
                                .put("needs_update", false),
                        ),
                    ),
            ),
        )
        assertEquals(1, ctrl.uiState.mcpAgents.size)
        assertFalse(ctrl.uiState.mcpAgents[0].needsUpdate)
        assertTrue(ctrl.uiState.mcpRegisterNotice.contains("modex-computer"))
    }

    @Test
    fun browserTargetBlockParsesAndHidesCleanlyAndTabChipsWorkWithoutMarkerText() {
        val legacy = """
            @tab:ext-116862-facebook-com xem bài viết này

            [Modex Browser Target]
            The user tagged these live browser tab(s). Use Modex browser MCP tools targeting the exact tab_id below:
            - @tab:ext-116862-facebook-com -> tab_id=ext:1168621563 source=extension title="1. (1) \"Facebook\"" url=https://www.facebook.com/story.php?story_fbid=2978599795829994
        """.trimIndent()
        val parsedLegacy = parseBrowserTargetBlock(legacy)
        assertEquals("xem bài viết này", parsedLegacy.cleanText)
        assertEquals(1, parsedLegacy.tabs.size)
        assertEquals("chrome", parsedLegacy.tabs[0].brand)
        assertEquals("""1. (1) "Facebook"""", parsedLegacy.tabs[0].title)

        val withBrand = """
            Check page

            [Modex Browser Target]
            Hint:
            - @tab:ext-9-google-com -> tab_id=ext:9 source=extension brand=brave title="Google" url=https://www.google.com/
        """.trimIndent()
        val parsedBrand = parseBrowserTargetBlock(withBrand)
        assertEquals("Check page", parsedBrand.cleanText)
        assertEquals("brave", parsedBrand.tabs[0].brand)
        assertEquals("google.com", browserTabDisplayName("", "https://www.google.com/search?q=hi", "ext-9-google-com"))
        assertEquals("Brave · google.com", compactBrowserTabSubtitle("Brave", "https://www.google.com/"))

        val q = referenceQuery("Check @tab", 10)!!
        val (stripped, cursor) = stripReferenceQuery("Check @tab", q)
        assertEquals("Check", stripped)
        assertEquals(5, cursor)

        val tabRef = PromptReference(
            kind = "browser_tab",
            name = "ext-9-google-com",
            path = "tab://ext:9",
            title = "Google",
            description = "https://www.google.com/",
            scope = "Brave",
            enabled = true,
            marker = "@tab:ext-9-google-com",
            pluginId = "brave",
        )
        assertEquals(1, referencesInText("Check", listOf(tabRef)).size)

        // Antigravity (supportsTurnModelOverride=false, references=false) still forwards browser_tab refs.
        val agCaps = BackendCapabilities.LegacyCodex.copy(
            backend = ANTIGRAVITY_AGENT,
            references = false,
            turnModelOverride = false,
        )
        val agParams = agCaps.supportedTurnStartParams("t1", "Check", "", "", emptyList(), listOf(tabRef))
        assertEquals(1, agParams.getJSONArray("references").length())
        assertEquals("browser_tab", agParams.getJSONArray("references").getJSONObject(0).getString("kind"))
    }

    @Test
    fun promptDraftsPreserveBrowserTabWithEmptyTextAndClearWhenEmpty() {
        var persisted: JSONObject? = null
        val scope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val reloadScope = CoroutineScope(SupervisorJob() + Dispatchers.Default)
        val tabRef = PromptReference(
            kind = "browser_tab",
            name = "ext-9-google-com",
            path = "tab://ext:9",
            title = "Google",
            description = "https://www.google.com/",
            scope = "Brave",
            enabled = true,
            marker = "@tab:ext-9-google-com",
            pluginId = "brave",
        )
        try {
            val drafts = PromptDrafts(
                loadFn = { persisted },
                saveFn = { persisted = JSONObject(it.toString()) },
                clearFn = { persisted = null },
                scope = scope,
            )
            drafts.update("t1", PromptDraft("", listOf(tabRef)))
            assertNotNull("draft with browser_tab and empty text must be kept", drafts["t1"])
            assertEquals("", drafts["t1"]?.text)
            assertEquals(listOf(tabRef), drafts["t1"]?.references)

            drafts.flush()
            val reloaded = PromptDrafts(
                loadFn = { persisted },
                saveFn = { persisted = JSONObject(it.toString()) },
                clearFn = { persisted = null },
                scope = reloadScope,
            )
            assertEquals(PromptDraft("", listOf(tabRef)), reloaded["t1"])

            val withText = PromptDraft("xem trang nay", referencesInText("xem trang nay", listOf(tabRef)))
            drafts.update("t1", withText)
            assertEquals("xem trang nay", drafts["t1"]?.text)
            assertEquals(listOf(tabRef), drafts["t1"]?.references)

            drafts.update("t1", PromptDraft())
            assertNull("empty text and empty references must clear the draft", drafts["t1"])
        } finally {
            scope.cancel()
            reloadScope.cancel()
        }
    }

    @Test
    fun followUpQueuePreservesBrowserTabReferencesAndBlankUrlTargetParses() {
        val tabRef = PromptReference(
            kind = "browser_tab",
            name = "ext-9-new-tab",
            path = "tab://ext:9",
            title = "New Tab",
            description = "",
            scope = "Chrome",
            enabled = true,
            marker = "@tab:ext-9-new-tab",
            pluginId = "chrome",
        )
        assertNull(enqueueFollowUp(ThreadFollowUpQueue(), "", attachments = emptyList(), references = emptyList()))
        val queued = enqueueFollowUp(ThreadFollowUpQueue(), "", references = listOf(tabRef))
        assertNotNull("tab-only follow-up should enqueue", queued)
        val encoded = encodeFollowUpQueuesJson(mapOf("t1" to queued!!))
        val decoded = decodeFollowUpQueuesJson(encoded)
        assertEquals(listOf(tabRef), decoded["t1"]?.items?.single()?.references)

        val blankUrl = """
            Check this

            [Modex Browser Target]
            Hint:
            - @tab:ext-9-new-tab -> tab_id=ext:9 source=extension brand=chrome title="New Tab" url=
        """.trimIndent()
        val parsed = parseBrowserTargetBlock(blankUrl)
        assertEquals("Check this", parsed.cleanText)
        assertEquals(1, parsed.tabs.size)
        assertEquals("New Tab", parsed.tabs[0].title)
        assertEquals("", parsed.tabs[0].url)
    }

    @Test
    fun computerViewChromeCollapseHelper() {
        assertTrue(shouldCollapseComputerViewChrome(true))
        assertFalse(shouldCollapseComputerViewChrome(false))
    }

    @Test
    fun closedTabEventClearsStaleFrameResetsTakeoverAndFetchesReplacement() {
        val sent = mutableListOf<String>()
        var reqSeq = 1L
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { method, _, _ ->
                sent.add(method)
                reqSeq++
            },
        )
        ctrl.refreshStatus()
        ctrl.applyResponse(
            1L,
            "computer/status",
            JSONObject().put(
                "result",
                JSONObject()
                    .put("config", JSONObject().put("enabled", true))
                    .put("diagnostics", JSONObject().put("os", "linux").put("ready", true))
                    .put(
                        "browser",
                        JSONObject()
                            .put("extension_connected", true)
                            .put("active_tab_id", "ext:20")
                            .put("view_source", "browser")
                            .put(
                                "tabs",
                                JSONArray()
                                    .put(JSONObject().put("id", "ext:10").put("source", "extension").put("slug", "ext-10-a").put("title", "A").put("shared", true).put("attached", true))
                                    .put(JSONObject().put("id", "ext:20").put("source", "extension").put("slug", "ext-20-b").put("title", "B").put("shared", true).put("attached", true)),
                            ),
                    ),
            ),
        )
        ctrl.setWatching(true, false)
        ctrl.setTakeover(true, "")
        ctrl.applyResponse(
            sent.size.toLong(),
            "computer/takeover/set",
            JSONObject().put("result", JSONObject().put("session", JSONObject().put("id", "ext:20").put("mode", "browser").put("state", "takeover"))),
        )
        ctrl.applyEvent(
            "computer/frame",
            JSONObject().put("seq", 1L).put("session_id", "ext:20").put("data_base64", "AAAA"),
        )
        assertNotNull(ctrl.uiState.frame)
        assertTrue(ctrl.uiState.browserTakeover)
        sent.clear()

        // Closing ext:20 rotates to ext:10, clears stale ext:20 frame, and requests a fresh frame.
        ctrl.applyEvent(
            "computer/tabs/updated",
            JSONObject()
                .put("extension_connected", true)
                .put("active_tab_id", "ext:10")
                .put("view_source", "browser")
                .put(
                    "tabs",
                    JSONArray().put(
                        JSONObject().put("id", "ext:10").put("source", "extension").put("slug", "ext-10-a").put("title", "A").put("shared", true).put("attached", true),
                    ),
                ),
        )
        assertNull(ctrl.uiState.frame)
        assertEquals("ext:10", ctrl.uiState.browser.activeTabId)
        assertTrue(ctrl.uiState.browserTakeover)
        assertEquals(listOf("computer/frame"), sent)

        // Closing the final tab clears frame and resets browserTakeover.
        ctrl.applyEvent(
            "computer/frame",
            JSONObject().put("seq", 2L).put("session_id", "ext:10").put("data_base64", "BBBB"),
        )
        assertNotNull(ctrl.uiState.frame)
        sent.clear()
        ctrl.applyEvent(
            "computer/tabs/updated",
            JSONObject()
                .put("extension_connected", true)
                .put("active_tab_id", "")
                .put("view_source", "browser")
                .put("tabs", JSONArray()),
        )
        assertNull(ctrl.uiState.frame)
        assertFalse(ctrl.uiState.browserTakeover)
        assertTrue(sent.isEmpty())
    }

    @Test
    fun actionEventParsesMetadataFilmstripAndTurnPreviews() {
        val evt = parseComputerActionEvent(
            JSONObject()
                .put("seq", 10L)
                .put("session_id", "ext:42")
                .put("actor", "agent")
                .put("kind", "click")
                .put("summary", "click @e1")
                .put("thumbnail_base64", "AQID")
                .put("timestamp_ms", 1_000L)
                .put("opened_tab_id", "ext:99")
                .put("tab_url", "https://example.test/page")
                .put("tab_title", "Example Page")
                .put("brand", "brave"),
        )
        assertNotNull(evt)
        assertEquals("ext:99", evt!!.openedTabId)
        assertEquals("https://example.test/page", evt.tabUrl)
        assertEquals("Example Page", evt.tabTitle)
        assertEquals("brave", evt.brand)

        // Filmstrip deduplicates consecutive identical snapshots and samples max 4 chronologically.
        val dup = evt.copy(seq = 11L, timestampMs = 1_100L)
        val many = listOf(
            evt,
            dup,
            evt.copy(seq = 12L, kind = "navigate", summary = "nav 2", thumbnailBase64 = "B", timestampMs = 1_500L),
            evt.copy(seq = 13L, kind = "type", summary = "type 3", thumbnailBase64 = "C", timestampMs = 2_000L),
            evt.copy(seq = 14L, kind = "select", summary = "sel 4", thumbnailBase64 = "D", timestampMs = 2_500L),
            evt.copy(seq = 15L, kind = "fill_form", summary = "form 5", thumbnailBase64 = "E", timestampMs = 3_000L),
            evt.copy(seq = 16L, kind = "observe", summary = "obs 6", thumbnailBase64 = "F", timestampMs = 3_500L),
        )
        val strip = selectBrowserPreviewFilmstrip(many, maxSteps = 4)
        assertEquals(4, strip.size)
        assertEquals(10L, strip.first().seq)
        assertEquals(16L, strip.last().seq)
        assertTrue(strip.zipWithNext().all { (a, b) -> a.timestampMs < b.timestampMs })

        // Turn preview resolution partitions browser actions strictly by turn windows and browser usage.
        val t1Prompt = ChatEntry(id = "p1", role = "You", text = "Open @tab:ext-42", status = "completed", startedAtMs = 1_000L, durationMs = 2_000L)
        val t2Prompt = ChatEntry(id = "p2", role = "You", text = "Click on @tab:ext-42", status = "completed", startedAtMs = 10_000L, durationMs = 3_000L)
        val b1 = TurnActivityBundle("t1", t1Prompt, emptyList(), 0, 0, 0, 0, running = false, hasError = false)
        val b2 = TurnActivityBundle("t2", t2Prompt, emptyList(), 0, 0, 0, 0, running = false, hasError = false)
        val a1 = evt.copy(seq = 1L, timestampMs = 1_500L, thumbnailBase64 = "T1")
        val a2 = evt.copy(seq = 2L, timestampMs = 11_000L, thumbnailBase64 = "T2", tabTitle = "Turn 2 Tab")
        val previews = resolveTurnBrowserPreviews(listOf(b1, b2), listOf(a1, a2), BrowserStatus())
        assertEquals(2, previews.size)
        assertEquals(1L, previews["t1"]?.latestAction?.seq)
        assertEquals(2L, previews["t2"]?.latestAction?.seq)
        assertEquals("Turn 2 Tab", previews["t2"]?.title)
        assertEquals("example.test", previews["t2"]?.host)
    }

    @Test
    fun parsesDomainGuardAutoTakeoverAndVersionMismatch() {
        val status = parseComputerStatus(
            JSONObject()
                .put(
                    "config",
                    JSONObject()
                        .put("enabled", true)
                        .put("auto_takeover_sensitive", false)
                        .put("domain_denylist", JSONArray().put("*.chase.com").put("vault.bitwarden.com"))
                        .put("domain_allowlist", JSONArray().put("github.com")),
                )
                .put("diagnostics", JSONObject().put("os", "linux").put("ready", true))
                .put(
                    "browser",
                    JSONObject()
                        .put("extension_connected", true)
                        .put("extension_version", "0.1.0")
                        .put("expected_extension_version", "0.2.0")
                        .put("extension_version_mismatch", true),
                ),
        )
        assertNotNull(status)
        assertFalse(status!!.config.autoTakeoverSensitive)
        assertEquals(listOf("*.chase.com", "vault.bitwarden.com"), status.config.domainDenylist)
        assertEquals(listOf("github.com"), status.config.domainAllowlist)
        assertEquals("0.1.0", status.browser.extensionVersion)
        assertEquals("0.2.0", status.browser.expectedExtensionVersion)
        assertTrue(status.browser.extensionVersionMismatch)
    }

    @Test
    fun parsesAndFormatsPickedElementsAlongsideBrowserTarget() {
        val el = parsePickedBrowserElement(
            JSONObject()
                .put("id", "pick-7")
                .put("tab_id", "ext:55")
                .put("tag", "button")
                .put("role", "button")
                .put("name", "Deploy now")
                .put("selector", "#deploy-btn")
                .put("text_excerpt", "Deploy now")
                .put("x", 240)
                .put("y", 180)
                .put("width", 120)
                .put("height", 44)
                .put("thumbnail_base64", "AQID"),
        )
        assertNotNull(el)
        assertEquals("<button> Deploy now", el!!.displayLabel)

        val combined = appendPickedElementsBlock(
            "Make this green @tab:ext-55-app",
            listOf(el),
        ) + "\n\n[Modex Browser Target]\n- @tab:ext-55-app -> tab_id=ext:55 source=extension brand=chrome title=\"App\" url=https://app.test"
        val parsed = parseBrowserTargetBlock(combined)
        assertEquals("Make this green", parsed.cleanText)
        assertEquals(1, parsed.tabs.size)
        assertEquals(1, parsed.pickedElements.size)
        assertEquals("#deploy-btn", parsed.pickedElements[0].selector)
        assertEquals("button", parsed.pickedElements[0].tag)

        val onlyPicked = parseBrowserTargetBlock(appendPickedElementsBlock("Fix spacing", listOf(el)))
        assertEquals("Fix spacing", onlyPicked.cleanText)
        assertTrue(onlyPicked.tabs.isEmpty())
        assertEquals(1, onlyPicked.pickedElements.size)

        val sent = mutableListOf<Pair<String, JSONObject>>()
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { m, p, _ -> sent.add(m to p); sent.size.toLong() },
        )
        ctrl.pickBrowserElement(250, 300, "ext:55")
        assertTrue(ctrl.uiState.pickingElement)
        assertEquals("computer/browser/pick", sent.single().first)
        ctrl.applyResponse(
            1L,
            "computer/browser/pick",
            JSONObject().put("result", JSONObject().put("element", JSONObject().put("id", "pick-7").put("tab_id", "ext:55").put("tag", "button").put("selector", "#deploy-btn"))),
        )
        assertFalse(ctrl.uiState.pickingElement)
        assertEquals(1, ctrl.uiState.pickedElements.size)
        ctrl.removePickedElement("pick-7")
        assertTrue(ctrl.uiState.pickedElements.isEmpty())
    }

    @Test
    fun unsharedExtensionTabSkipsFrameFetchAndAttachSendsAttachFlag() {
        val unsharedTab = BrowserTab(
            id = "ext:10",
            source = "extension",
            brand = "chrome",
            slug = "ext-10-new-tab",
            title = "New Tab",
            url = "https://example.test",
            shared = false,
            attached = false,
            active = true,
        )
        val unsharedBrowser = BrowserStatus(
            extensionConnected = true,
            extensionClients = 1,
            activeTabId = "ext:10",
            viewSource = "browser",
            tabs = listOf(unsharedTab),
        )
        val prev = ComputerUseUiState(watching = true, browser = unsharedBrowser)
        val (stUnshared, fetchUnshared) = reconcileBrowserStatusUpdate(prev, unsharedBrowser)
        assertFalse(fetchUnshared)
        assertFalse(stUnshared.browser.isActiveTabStreamable)

        val sharedBrowser = unsharedBrowser.copy(
            tabs = listOf(unsharedTab.copy(shared = true, attached = true)),
        )
        val (stShared, fetchShared) = reconcileBrowserStatusUpdate(prev, sharedBrowser)
        assertTrue(fetchShared)
        assertTrue(stShared.browser.isActiveTabStreamable)

        val sent = mutableListOf<Pair<String, JSONObject>>()
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { m, p, _ -> sent.add(m to p); sent.size.toLong() },
        )
        ctrl.applyResponse(
            99L,
            "computer/tabs/list",
            JSONObject().put(
                "result",
                JSONObject()
                    .put("extension_connected", true)
                    .put("extension_clients", 1)
                    .put("active_tab_id", "ext:10")
                    .put("view_source", "browser")
                    .put(
                        "tabs",
                        org.json.JSONArray().put(
                            JSONObject()
                                .put("id", "ext:10")
                                .put("source", "extension")
                                .put("slug", "ext-10-new-tab")
                                .put("url", "https://example.test")
                                .put("shared", false)
                                .put("attached", false)
                                .put("active", true),
                        ),
                    ),
            ),
        )
        ctrl.setWatching(true, false)
        assertEquals(listOf("computer/stream/set"), sent.map { it.first })
        ctrl.attachBrowserTab("ext:10")
        assertEquals("computer/browser/select", sent.last().first)
        assertEquals("ext:10", sent.last().second.getString("tab_id"))
        assertTrue(sent.last().second.getBoolean("attach"))
    }

    @Test
    fun liveBrowserPreviewScopesToActiveTurnAndDismissesOnStopOrDetach() {
        val streamableTab = BrowserTab(
            id = "ext:10",
            source = "extension",
            brand = "chrome",
            slug = "ext-10-yt",
            title = "YouTube",
            url = "https://youtube.com",
            shared = true,
            attached = true,
            active = true,
        )
        val action = ComputerActionEvent(
            seq = 1L,
            sessionId = "ext:10",
            actor = "agent",
            kind = "observe",
            summary = "observe YouTube",
            thumbnailBase64 = "AQID",
            timestampMs = 5_000L,
        )
        val work = ChatEntry(id = "w1", role = "command", startedAtMs = 1_000L, activity = "mcp__modex-computer__browser_observe")
        val baseState = ComputerUseUiState(
            browser = BrowserStatus(extensionConnected = true, activeTabId = "ext:10", viewSource = "browser", tabs = listOf(streamableTab)),
            recentActions = listOf(action),
        )

        // Unrelated session (turnUsesBrowser = false) must never show live preview.
        assertNull(resolveLiveBrowserPreview(baseState, work, turnUsesBrowser = false, {}, {}, {}))
        // Browser-using turn with live streamable tab shows card.
        assertNotNull(resolveLiveBrowserPreview(baseState, work, turnUsesBrowser = true, {}, {}, {}))
        // Frozen browser dismisses card.
        assertNull(resolveLiveBrowserPreview(baseState.copy(browser = baseState.browser.copy(frozen = true)), work, turnUsesBrowser = true, {}, {}, {}))
        // Detached tab dismisses card.
        val detached = baseState.browser.copy(tabs = listOf(streamableTab.copy(shared = false, attached = false)))
        assertNull(resolveLiveBrowserPreview(baseState.copy(browser = detached), work, turnUsesBrowser = true, {}, {}, {}))
        // panic_stop recorded after latest action dismisses card.
        val stopped = action.copy(seq = 2L, kind = "panic_stop", summary = "stopped", timestampMs = 6_000L)
        assertNull(resolveLiveBrowserPreview(baseState.copy(recentActions = listOf(action, stopped)), work, turnUsesBrowser = true, {}, {}, {}))

        // computer/panic_stop clears frame, and computer/frame panic_stop_active suppresses red error.
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { _, _, _ -> 1L },
        )
        ctrl.applyEvent("computer/frame", JSONObject().put("seq", 9L).put("session_id", "ext:10").put("data_base64", "AAAA"))
        assertEquals("", ctrl.uiState.error)
        ctrl.applyResponse(1L, "computer/panic_stop", JSONObject().put("result", JSONObject().put("session", JSONObject().put("id", "browser").put("mode", "browser").put("state", "frozen"))))
        assertNull(ctrl.uiState.frame)
        assertEquals("", ctrl.uiState.error)
        ctrl.applyResponse(2L, "computer/frame", JSONObject().put("error", JSONObject().put("message", "panic_stop_active: sandbox input is frozen")))
        assertNull(ctrl.uiState.frame)
        assertEquals("", ctrl.uiState.error)
    }

    @Test
    fun extensionTabCloseActionConfigAndVisibility() {
        assertEquals("detach", parseComputerConfig(JSONObject()).extensionTabCloseAction)
        assertEquals("close", parseComputerConfig(JSONObject().put("extension_tab_close_action", " CLOSE ")).extensionTabCloseAction)
        assertEquals("detach", parseComputerConfig(JSONObject().put("extension_tab_close_action", "unknown")).extensionTabCloseAction)

        val unsharedExt = BrowserTab(id = "ext:1", source = "extension", slug = "ext-1", shared = false, attached = false)
        val sharedExt = BrowserTab(id = "ext:2", source = "extension", slug = "ext-2", shared = true, attached = false)
        val attachedExt = BrowserTab(id = "ext:3", source = "extension", slug = "ext-3", shared = false, attached = true)
        val internalTab = BrowserTab(id = "int:1", source = "internal", slug = "int-1", shared = false, attached = false)

        assertFalse(shouldShowBrowserTabCloseButton(unsharedExt, "detach"))
        assertTrue(shouldShowBrowserTabCloseButton(sharedExt, "detach"))
        assertTrue(shouldShowBrowserTabCloseButton(attachedExt, "detach"))
        assertTrue(shouldShowBrowserTabCloseButton(internalTab, "detach"))

        assertTrue(shouldShowBrowserTabCloseButton(unsharedExt, "close"))
        assertTrue(shouldShowBrowserTabCloseButton(sharedExt, "close"))
        assertTrue(shouldShowBrowserTabCloseButton(internalTab, "close"))
    }

    @Test
    fun browserBatchKeywordAndReloadExtensionRpc() {
        assertTrue(isComputerUseToolText("mcp__modex-computer__browser_batch"))
        assertTrue("computer/browser/reload_extension" in COMPUTER_RPC_METHODS)

        val requests = mutableListOf<String>()
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { method, _, _ ->
                requests.add(method)
                42L
            },
        )
        ctrl.reloadBrowserExtension()
        assertEquals(listOf("computer/browser/reload_extension"), requests)
        ctrl.applyResponse(42L, "computer/browser/reload_extension", JSONObject().put("result", JSONObject().put("ok", true)))
        assertFalse(ctrl.uiState.busy)
        assertEquals("", ctrl.uiState.error)
        assertTrue(ctrl.uiState.browserConnectNotice.isNotBlank())
    }
}
