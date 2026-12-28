package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class V126FeaturesTest {
    @Test
    fun safeSharedContentUriFilteringAllowsOnlyContentSchemeWithAuthority() {
        assertTrue(isSafeSharedContentUriScheme("content"))
        assertTrue(isSafeSharedContentUriScheme("CONTENT"))
        assertFalse(isSafeSharedContentUriScheme("file"))
        assertFalse(isSafeSharedContentUriScheme("http"))
        assertFalse(isSafeSharedContentUriScheme("https"))
        assertFalse(isSafeSharedContentUriScheme(null))

        assertTrue(isSafeSharedContentUriString("content://media/external/images/media/42"))
        assertTrue(isSafeSharedContentUriString("CONTENT://com.example.provider/doc/1"))
        assertFalse(isSafeSharedContentUriString("file:///etc/passwd"))
        assertFalse(isSafeSharedContentUriString("http://example.com/image.png"))
        assertFalse(isSafeSharedContentUriString("https://example.com/image.png"))
        assertFalse(isSafeSharedContentUriString("android.resource://dev.modex/drawable/icon"))
        assertFalse(isSafeSharedContentUriString("content://"))
        assertFalse(isSafeSharedContentUriString("content:opaque"))
        assertFalse(isSafeSharedContentUriString("content://bad host/file"))
        assertFalse(isSafeSharedContentUriString("content://user@host/file"))
        assertFalse(isSafeSharedContentUriString("content://host/file\nline"))
        assertFalse(isSafeSharedContentUriString(null))
        assertFalse(isSafeSharedContentUriString("   "))

        assertTrue(isOwnAppContentAuthority("dev.modex.attachments", "dev.modex"))
        assertTrue(isOwnAppContentAuthority("DEV.MODEX.ATTACHMENTS", "dev.modex"))
        assertTrue(isOwnAppContentAuthority("dev.modex", "dev.modex"))
        assertFalse(isOwnAppContentAuthority("com.google.android.apps.photos.contentprovider", "dev.modex"))
        assertFalse(isOwnAppContentAuthority("dev.modex.other", "dev.modex"))
        assertEquals(
            listOf("content://media/external/images/1"),
            filterSafeSharedUriStringsForPackage(
                listOf(
                    "content://dev.modex.attachments/attachment-preview/secret.png",
                    "content://dev.modex/internal/file",
                    "content://user@media/external/images/2",
                    "content://media/external/images/1",
                ),
                ownPackageName = "dev.modex",
            ),
        )
    }

    @Test
    fun parseSharePayloadStringsFiltersDeduplicatesAndCapsTextAndUris() {
        assertNull(parseSharePayloadStrings("android.intent.action.MAIN", "Sub", "Text", emptyList()))
        assertNull(parseSharePayloadStrings(ACTION_SEND_WIRE, "   ", "\n ", listOf("file:///a", "http://b")))

        val manyUris = buildList {
            add("file:///secret")
            add("https://evil.example/a")
            add("content://p/1")
            add("content://p/1")
            for (i in 2..12) add("content://p/$i")
        }
        val parsed = parseSharePayloadStrings(
            action = ACTION_SEND_MULTIPLE_WIRE,
            subject = "Ignored for SEND_MULTIPLE",
            text = "  Shared gallery  ",
            uriStrings = manyUris,
        )
        assertNotNull(parsed)
        assertEquals("Shared gallery", parsed!!.text)
        assertEquals(MAX_SHARED_URIS, parsed.uriStrings.size)
        assertEquals((1..8).map { "content://p/$it" }, parsed.uriStrings)

        val subjectMerged = parseSharePayloadStrings(
            action = ACTION_SEND_WIRE,
            subject = "Issue report",
            text = "Steps to reproduce",
            uriStrings = emptyList(),
        )
        assertEquals("Issue report\nSteps to reproduce", subjectMerged!!.text)

        val subjectDeduped = parseSharePayloadStrings(
            action = ACTION_SEND_WIRE,
            subject = "Issue",
            text = "Issue in login flow",
            uriStrings = emptyList(),
        )
        assertEquals("Issue in login flow", subjectDeduped!!.text)

        val oversized = combineSharedText(null, "a".repeat(MAX_SHARED_TEXT_CHARS + 500))
        assertEquals(MAX_SHARED_TEXT_CHARS, oversized.length)
        assertEquals(
            "Only subject",
            combineSharedText("  Only subject  ", "   "),
        )
    }

    @Test
    fun mergeSharedTextIntoDraftNeverOverwritesExistingDraft() {
        assertEquals("shared snippet", mergeSharedTextIntoDraft("", "  shared snippet  "))
        assertEquals("shared snippet", mergeSharedTextIntoDraft("   \n ", "shared snippet"))
        assertEquals("existing\n\nshared", mergeSharedTextIntoDraft("existing   ", "  shared  "))
        assertEquals("existing", mergeSharedTextIntoDraft("existing", "   "))
        assertEquals("", mergeSharedTextIntoDraft("", ""))
    }

    @Test
    fun buildDiffLineCommentDraftUsesDynamicBacktickFenceAndFileLine() {
        val simple = buildDiffLineCommentDraft(
            path = "android/app/App.kt",
            lineNumber = 42,
            kind = DiffRowKind.ADD,
            lineText = "+val count = 1",
        )
        assertTrue(simple.contains("`android/app/App.kt:42`"))
        assertTrue(simple.contains("(added line)"))
        assertTrue(simple.contains("```\n+val count = 1\n```"))
        assertTrue(simple.endsWith("Comment: "))

        val nestedTriple = buildDiffLineCommentDraft(
            path = "README.md",
            lineNumber = 7,
            kind = DiffRowKind.DEL,
            lineText = "-```kotlin",
        )
        assertTrue(nestedTriple.contains("`README.md:7`"))
        assertTrue(nestedTriple.contains("(removed line)"))
        assertTrue(nestedTriple.contains("````\n-```kotlin\n````"))

        val nestedQuad = buildDiffLineCommentDraft(
            path = " ",
            lineNumber = null,
            kind = DiffRowKind.CONTEXT,
            lineText = " ````md",
        )
        assertTrue(nestedQuad.contains("`file`"))
        assertTrue(nestedQuad.contains("(context line)"))
        assertTrue(nestedQuad.contains("`````\n ````md\n`````"))

        val backtickPath = buildDiffLineCommentDraft(
            path = "src/`weird`\nfile.kt",
            lineNumber = 12,
            kind = DiffRowKind.ADD,
            lineText = "+val ok = true",
        )
        assertTrue(backtickPath.contains("Review ``src/`weird` file.kt:12`` (added line):"))
    }

    @Test
    fun orchestratorPresetsCoverFourWorkflowsWithExpectedFlagsAndBilingualCopy() {
        assertEquals(4, ORCHESTRATOR_PRESETS.size)
        assertEquals(
            listOf(
                OrchestratorPresetId.BUGFIX,
                OrchestratorPresetId.AUDIT,
                OrchestratorPresetId.REFACTOR,
                OrchestratorPresetId.RELEASE,
            ),
            ORCHESTRATOR_PRESETS.map { it.id },
        )

        val byId = ORCHESTRATOR_PRESETS.associateBy { it.id }
        assertTrue(byId.getValue(OrchestratorPresetId.BUGFIX).includePlanner)
        assertFalse(byId.getValue(OrchestratorPresetId.BUGFIX).includeDeployer)
        assertTrue(byId.getValue(OrchestratorPresetId.AUDIT).includePlanner)
        assertFalse(byId.getValue(OrchestratorPresetId.AUDIT).includeDeployer)
        assertTrue(byId.getValue(OrchestratorPresetId.REFACTOR).includePlanner)
        assertFalse(byId.getValue(OrchestratorPresetId.REFACTOR).includeDeployer)
        assertTrue(byId.getValue(OrchestratorPresetId.RELEASE).includePlanner)
        assertTrue(byId.getValue(OrchestratorPresetId.RELEASE).includeDeployer)

        for (preset in ORCHESTRATOR_PRESETS) {
            assertTrue(preset.label(isVietnamese = false).isNotBlank())
            assertTrue(preset.label(isVietnamese = true).isNotBlank())
            assertTrue(preset.goal(isVietnamese = false).isNotBlank())
            assertTrue(preset.goal(isVietnamese = true).isNotBlank())
        }
    }

    @Test
    fun parseHostSnippetsResponseHandlesValidMalformedAndEmptyPayloads() {
        assertTrue(parseHostSnippetsResponse(JSONObject()).isEmpty())
        assertTrue(parseHostSnippetsResponse(JSONObject().put("snippets", "not-an-array")).isEmpty())
        assertTrue(parseHostSnippetsResponse(JSONObject().put("snippets", JSONArray())).isEmpty())

        val payload = JSONObject().put(
            "snippets",
            JSONArray()
                .put("malformed-string")
                .put(JSONObject().put("name", "missing-body"))
                .put(JSONObject().put("name", "blank-body").put("body", "   "))
                .put(JSONObject().put("name", "///").put("body", "Invalid slug"))
                .put(JSONObject().put("name", 123).put("body", "Numeric name"))
                .put(JSONObject().put("name", "null-body").put("body", JSONObject.NULL))
                .put(
                    JSONObject()
                        .put("name", "/Review_PR")
                        .put("title", "  PR Review  ")
                        .put("description", "  Check regressions  ")
                        .put("body", "Review {{input}}")
                        .put("tags", JSONArray().put("#Code").put("code").put(42).put("  ").put("git"))
                        .put("updated_at", "2026-12-27T09:57:44Z"),
                )
                .put(
                    JSONObject()
                        .put("name", "review_pr")
                        .put("body", "Duplicate slug should be ignored"),
                )
                .put(
                    JSONObject()
                        .put("name", "audit")
                        .put("body", "Audit diff")
                        .put("updated_at", "not-a-timestamp")
                        .put("updated_at_ms", 12345L),
                ),
        )
        val parsed = parseHostSnippetsResponse(payload)
        assertEquals(2, parsed.size)

        val first = parsed[0]
        assertEquals("review_pr", first.name)
        assertEquals("PR Review", first.title)
        assertEquals("Check regressions", first.description)
        assertEquals("Review {{input}}", first.body)
        assertEquals(listOf("code", "git"), first.tags)
        assertTrue(first.updatedAtMs > 0L)
        assertFalse(first.pinned)

        val second = parsed[1]
        assertEquals("audit", second.name)
        assertEquals("Audit diff", second.body)
        assertEquals(12345L, second.updatedAtMs)
    }

    @Test
    fun mergeHostSnippetsWithLocalPreservesPinOrderLocalOnlyAndLongSlugs() {
        val longSlug = "s".repeat(64)
        val local = listOf(
            PromptSnippet(name = "beta", title = "Old Beta", body = "old-beta", updatedAtMs = 100L, pinned = true),
            PromptSnippet(name = "local-only", title = "Keep Me", body = "keep-me", updatedAtMs = 200L, pinned = true),
            PromptSnippet(name = "gamma", title = "Newer Local Gamma", body = "local-gamma", updatedAtMs = 500L, pinned = false),
            PromptSnippet(name = "alpha", title = "Old Alpha", body = "old-alpha", updatedAtMs = 0L, pinned = false),
        )
        val host = listOf(
            PromptSnippet(name = "alpha", title = "New Alpha", body = "new-alpha", tags = listOf("a"), description = "desc-a", updatedAtMs = 150L),
            PromptSnippet(name = "delta", title = "New Delta", body = "new-delta", tags = listOf("new"), updatedAtMs = 100L),
            PromptSnippet(name = "beta", title = "New Beta", body = "new-beta", tags = listOf("b"), description = "desc-b", updatedAtMs = 200L),
            PromptSnippet(name = "gamma", title = "Older Host Gamma", body = "host-gamma", updatedAtMs = 300L),
            PromptSnippet(name = longSlug, title = "Long", body = "long-slug-body", updatedAtMs = 50L),
        )

        val merged = mergeHostSnippetsWithLocal(host, local)
        assertEquals(listOf("beta", "local-only", "gamma", "alpha", "delta", longSlug), merged.map { it.name })
        assertTrue(merged[0].pinned)
        assertEquals("New Beta", merged[0].title)
        assertEquals("desc-b", merged[0].description)
        assertEquals("new-beta", merged[0].body)
        assertEquals(listOf("b"), merged[0].tags)

        assertTrue(merged[1].pinned)
        assertEquals("keep-me", merged[1].body)

        // Newer local entry is preserved over older host timestamp.
        assertFalse(merged[2].pinned)
        assertEquals("local-gamma", merged[2].body)

        // Older/unset local timestamp adopts host entry.
        assertFalse(merged[3].pinned)
        assertEquals("new-alpha", merged[3].body)
        assertEquals("desc-a", merged[3].description)
        assertFalse(merged[4].pinned)
        assertEquals("new-delta", merged[4].body)
        assertEquals(64, merged[5].name.length)

        // Empty host list must NEVER wipe local snippets.
        assertEquals(local, mergeHostSnippetsWithLocal(emptyList(), local))
    }

    @Test
    fun computeHunkIndexByRowAssignsZeroBasedIndicesAcrossMultipleHunks() {
        val rows = listOf(
            DiffRow(null, DiffRowKind.HUNK, "@@ -1,3 +1,4 @@ header"),
            DiffRow(1, DiffRowKind.CONTEXT, " a"),
            DiffRow(2, DiffRowKind.ADD, "+b"),
            DiffRow(null, DiffRowKind.HUNK, "@@ -10,2 +11,3 @@ mid"),
            DiffRow(10, DiffRowKind.DEL, "-c"),
            DiffRow(11, DiffRowKind.ADD, "+d"),
            DiffRow(null, DiffRowKind.HUNK, "@@ -25,1 +26,2 @@ tail"),
            DiffRow(26, DiffRowKind.ADD, "+e"),
        )
        val indexMap = computeHunkIndexByRow(rows)
        assertEquals(mapOf(0 to 0, 3 to 1, 6 to 2), indexMap)
        assertTrue(computeHunkIndexByRow(emptyList()).isEmpty())
        assertTrue(
            computeHunkIndexByRow(
                listOf(DiffRow(1, DiffRowKind.CONTEXT, " line")),
            ).isEmpty(),
        )
    }

    @Test
    fun shouldShowEmptyChatAgentsSkeletonCoversConnectDiscoveryAndCachedStates() {
        // Connecting / reconnecting on empty chat with <=1 ready agent shows skeleton.
        assertTrue(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = true,
                readyAgentCount = 1,
                connecting = true,
                reconnecting = false,
                agentDiscovery = false,
                agentsLoading = false,
                agentsDiscoverAttempted = false,
            ),
        )
        assertTrue(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = true,
                readyAgentCount = 0,
                connecting = false,
                reconnecting = true,
                agentDiscovery = false,
                agentsLoading = false,
                agentsDiscoverAttempted = true,
            ),
        )
        // agentDiscovery pending or loading shows skeleton until attempted finishes.
        assertTrue(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = true,
                readyAgentCount = 1,
                connecting = false,
                reconnecting = false,
                agentDiscovery = true,
                agentsLoading = false,
                agentsDiscoverAttempted = false,
            ),
        )
        assertTrue(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = true,
                readyAgentCount = 1,
                connecting = false,
                reconnecting = false,
                agentDiscovery = true,
                agentsLoading = true,
                agentsDiscoverAttempted = true,
            ),
        )
        // Single-agent Codex host after discovery completed hides skeleton.
        assertFalse(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = true,
                readyAgentCount = 1,
                connecting = false,
                reconnecting = false,
                agentDiscovery = true,
                agentsLoading = false,
                agentsDiscoverAttempted = true,
            ),
        )
        // Cached multi-agent list stays mounted (muted) instead of swapping back to skeleton.
        assertFalse(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = true,
                readyAgentCount = 4,
                connecting = true,
                reconnecting = true,
                agentDiscovery = true,
                agentsLoading = true,
                agentsDiscoverAttempted = false,
            ),
        )
        // Active chat never shows empty-chat agent skeleton.
        assertFalse(
            shouldShowEmptyChatAgentsSkeleton(
                selectedBlank = false,
                readyAgentCount = 1,
                connecting = true,
                reconnecting = true,
                agentDiscovery = true,
                agentsLoading = true,
                agentsDiscoverAttempted = false,
            ),
        )
    }

    @Test
    fun shouldShowComposerModelSkeletonPreventsFallbackFlashAcrossStates() {
        fun call(
            connecting: Boolean = false,
            reconnecting: Boolean = false,
            historyLoading: Boolean = false,
            isEmptyChat: Boolean = true,
            emptyChatAgentsLoading: Boolean = false,
            emptyChatUsesStartModels: Boolean = true,
            emptyChatModelsLoading: Boolean = false,
            emptyChatScopeMatches: Boolean = true,
            emptyChatModelsEmpty: Boolean = true,
            usesOptionsModel: Boolean = false,
            agyOptionsLoading: Boolean = false,
            hasAgyModelOption: Boolean = false,
            sessionModelsLoading: Boolean = false,
            sessionModelsEmpty: Boolean = true,
        ) = shouldShowComposerModelSkeleton(
            connecting = connecting,
            reconnecting = reconnecting,
            historyLoading = historyLoading,
            isEmptyChat = isEmptyChat,
            emptyChatAgentsLoading = emptyChatAgentsLoading,
            emptyChatUsesStartModels = emptyChatUsesStartModels,
            emptyChatModelsLoading = emptyChatModelsLoading,
            emptyChatScopeMatches = emptyChatScopeMatches,
            emptyChatModelsEmpty = emptyChatModelsEmpty,
            usesOptionsModel = usesOptionsModel,
            agyOptionsLoading = agyOptionsLoading,
            hasAgyModelOption = hasAgyModelOption,
            sessionModelsLoading = sessionModelsLoading,
            sessionModelsEmpty = sessionModelsEmpty,
        )

        assertTrue(call(connecting = true))
        assertTrue(call(reconnecting = true))
        assertTrue(call(historyLoading = true))
        assertTrue(call(isEmptyChat = true, emptyChatAgentsLoading = true))
        assertTrue(call(isEmptyChat = true, emptyChatModelsLoading = true, emptyChatModelsEmpty = true))
        assertTrue(call(isEmptyChat = true, emptyChatScopeMatches = false, emptyChatModelsEmpty = true))
        assertFalse(call(isEmptyChat = true, emptyChatModelsLoading = true, emptyChatModelsEmpty = false))
        assertFalse(call(isEmptyChat = true, emptyChatUsesStartModels = false, emptyChatModelsLoading = true))

        // Antigravity options loading with vs without model option.
        assertTrue(call(isEmptyChat = false, usesOptionsModel = true, agyOptionsLoading = true, hasAgyModelOption = false))
        assertFalse(call(isEmptyChat = false, usesOptionsModel = true, agyOptionsLoading = true, hasAgyModelOption = true))

        // Codex/OpenCode session model list loading with vs without cached models.
        assertTrue(call(isEmptyChat = false, usesOptionsModel = false, sessionModelsLoading = true, sessionModelsEmpty = true))
        assertFalse(call(isEmptyChat = false, usesOptionsModel = false, sessionModelsLoading = true, sessionModelsEmpty = false))
        assertFalse(call(isEmptyChat = false, usesOptionsModel = false, sessionModelsLoading = false, sessionModelsEmpty = true))
    }
}
