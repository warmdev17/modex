package dev.modex

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.text.SpanStyle
import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

private class InMemoryKeyValueStorage : KeyValueStorage {
    val values = linkedMapOf<String, String>()

    override fun getString(key: String, defaultValue: String?): String? =
        values[key] ?: defaultValue

    override fun putString(key: String, value: String) {
        values[key] = value
    }

    override fun remove(key: String) {
        values.remove(key)
    }
}

class V124FeaturesTest {
    @Test
    fun globalSearchHandlesBlankAndEmptyInputs() {
        val threads = listOf(GlobalSearchThread("t1", "Alpha chat", "p1"))
        val msgs = mapOf("t1" to listOf(ChatEntry(id = "m1", role = "You", text = "Hello alpha")))

        assertTrue(searchAcrossSessions("", threads, msgs).isEmpty())
        assertTrue(searchAcrossSessions("   ", threads, msgs).isEmpty())
        assertTrue(searchAcrossSessions("alpha", emptyList(), msgs).isEmpty())
        assertTrue(searchAcrossSessions("missing", threads, msgs).isEmpty())
    }

    @Test
    fun globalSearchNormalizesVietnameseToneOrderAndNfdVariants() {
        val decomposed = "ho\u0300a"
        val threads = listOf(
            GlobalSearchThread("t1", "Bàn về chữ hòa", "p-vi"),
            GlobalSearchThread("t2", "Debug API", "p-api"),
            GlobalSearchThread("t3", "Ghi chú khác", "p-vi"),
        )
        val messages = mapOf(
            "t1" to listOf(
                ChatEntry(id = "m1", role = "Codex", text = "Chuẩn $decomposed và thuỷ tinh"),
            ),
            "t2" to listOf(
                ChatEntry(id = "m2", role = "You", text = "Kiểm tra khoẻ không và HÒA bình"),
            ),
            "t3" to listOf(
                ChatEntry(id = "m3", role = "command", command = "echo thuỷ lợi"),
            ),
        )

        val hoaHits = searchAcrossSessions("hoà", threads, messages, mapOf("p-vi" to "Tiếng Việt"))
        assertEquals(listOf("t1", "t2"), hoaHits.map { it.threadId })
        assertTrue(hoaHits.first().matchedInTitle)
        assertFalse(hoaHits[1].matchedInTitle)
        assertEquals("m1", hoaHits.first().messageId)

        val hl = SpanStyle(background = Color.Yellow)
        val snippetHighlighted = highlightPlainText(hoaHits.first().snippet, "hoà", hl)
        assertTrue(snippetHighlighted.spanStyles.isNotEmpty())
        val firstSpan = snippetHighlighted.spanStyles.first()
        assertEquals(decomposed, snippetHighlighted.text.substring(firstSpan.start, firstSpan.end))

        val khoeHits = searchAcrossSessions("khỏe", threads, messages)
        assertEquals(listOf("t2"), khoeHits.map { it.threadId })

        val thuyHits = searchAcrossSessions("thủy", threads, messages)
        assertEquals(listOf("t1", "t3"), thuyHits.map { it.threadId })
        assertEquals("command", thuyHits[1].role)
    }

    @Test
    fun globalSearchRanksTitleMatchesHigherMatchCountAndConversationRoles() {
        val threads = listOf(
            GlobalSearchThread("cmd-only", "Logs", "p1"),
            GlobalSearchThread("msg-many", "Notes", "p1"),
            GlobalSearchThread("title-match", "Relay handshake fix", "p2"),
            GlobalSearchThread("title-only", "Relay overview", "p2"),
            GlobalSearchThread("project-only", "Misc", "p-relay"),
        )
        val messages = mapOf(
            "cmd-only" to listOf(
                ChatEntry(id = "c1", role = "command", command = "grep relay log.txt", text = "relay failed"),
            ),
            "msg-many" to listOf(
                ChatEntry(id = "m1", role = "Codex", text = "relay one relay two relay three"),
                ChatEntry(id = "m2", role = "You", text = "check relay"),
            ),
            "title-match" to listOf(
                ChatEntry(id = "m3", role = "Codex", text = "Patched relay reconnect loop"),
            ),
            "title-only" to emptyList(),
            "project-only" to listOf(
                ChatEntry(id = "m4", role = "You", text = "Nothing matches here"),
            ),
        )
        val projects = mapOf("p1" to "App", "p2" to "Core", "p-relay" to "Relay Infra")

        val hits = searchAcrossSessions("relay", threads, messages, projects)
        val threadOrder = hits.map { it.threadId }.distinct()
        assertEquals(listOf("title-match", "title-only", "msg-many", "cmd-only", "project-only"), threadOrder)

        val titleOnlyHit = hits.first { it.threadId == "title-only" }
        assertTrue(titleOnlyHit.matchedInTitle)
        assertEquals("", titleOnlyHit.messageId)
        assertEquals("", titleOnlyHit.snippet)

        val projectOnlyHit = hits.first { it.threadId == "project-only" }
        assertFalse(projectOnlyHit.matchedInTitle)
        assertEquals("Relay Infra", projectOnlyHit.projectName)

        // Within msg-many, higher match count m1 comes before m2.
        val msgManyHits = hits.filter { it.threadId == "msg-many" }
        assertEquals(listOf("m1", "m2"), msgManyHits.map { it.messageId })
        assertEquals(3, msgManyHits.first().matchCount)
    }

    @Test
    fun globalSearchSnippetCentersMatchCollapsesWhitespaceAndCapsHits() {
        val longText = "prefix ".repeat(25) + "\n\tTARGET_TOKEN\t\n" + "suffix ".repeat(25)
        val snippet = buildGlobalSearchSnippet(longText, "target_token", maxChars = 64)
        assertTrue(snippet.startsWith("…"))
        assertTrue(snippet.endsWith("…"))
        assertTrue(snippet.contains("TARGET_TOKEN"))
        assertFalse(snippet.contains("\n"))

        val emojiText = "a".repeat(60) + "🚀🚀🚀" + "b".repeat(60)
        val emojiSnippet = buildGlobalSearchSnippet(emojiText, "🚀", maxChars = 40)
        assertFalse(Character.isHighSurrogate(emojiSnippet.last()))
        assertFalse(Character.isLowSurrogate(emojiSnippet.first()))

        val manyMsgs = (1..10).map { i ->
            ChatEntry(id = "m$i", role = "You", text = "keyword item $i")
        }
        val cappedPerThread = searchAcrossSessions(
            query = "keyword",
            threads = listOf(GlobalSearchThread("t1", "Chat 1")),
            messagesByThread = mapOf("t1" to manyMsgs),
            maxHitsPerThread = 3,
        )
        assertEquals(3, cappedPerThread.size)
        // Equal matchCount ties break newest-first (higher message index).
        assertEquals(listOf("m10", "m9", "m8"), cappedPerThread.map { it.messageId })

        val cappedTotal = searchAcrossSessions(
            query = "keyword",
            threads = listOf(
                GlobalSearchThread("t1", "Chat 1"),
                GlobalSearchThread("t2", "Chat 2"),
            ),
            messagesByThread = mapOf("t1" to manyMsgs, "t2" to manyMsgs),
            maxHitsPerThread = 5,
            maxTotalHits = 4,
        )
        assertEquals(4, cappedTotal.size)
    }

    @Test
    fun bookmarkStoreToggleRemovePruneAndHostIsolationWork() {
        val storage = InMemoryKeyValueStorage()
        val store = MessageBookmarkStore(storage)

        assertFalse(store.toggle(" ", "t1", "m1", "You", "invalid", 10L))
        assertFalse(store.toggle("hostA", "", "m1", "You", "invalid", 10L))
        assertFalse(store.toggle("hostA", "t1", " ", "You", "invalid", 10L))

        assertTrue(store.toggle("hostA", "t1", "m1", "You", "  hello\n  world ", 100L))
        assertTrue(store.toggle("hostA", "t1", "m2", "Codex", "answer", 200L))
        assertTrue(store.toggle("hostA", "t2", "m3", "You", "other thread", 300L))
        assertTrue(store.toggle("hostB", "t1", "m1", "You", "other host", 400L))

        assertTrue(store.isBookmarked("hostA", "t1", "m1"))
        assertTrue(store.isBookmarked("hostB", "t1", "m1"))
        assertEquals(listOf("m2", "m1"), store.listForThread("hostA", "t1").map { it.messageId })
        assertEquals("hello world", store.listForThread("hostA", "t1").last().preview)
        assertEquals(listOf("m3", "m2", "m1"), store.listForHost("hostA").map { it.messageId })

        // Toggle existing off removes it.
        assertFalse(store.toggle("hostA", "t1", "m1", "You", "hello", 500L))
        assertFalse(store.isBookmarked("hostA", "t1", "m1"))
        assertTrue(store.isBookmarked("hostB", "t1", "m1"))

        // Reloading from the same storage preserves persisted state.
        val reloaded = MessageBookmarkStore(storage)
        assertEquals(listOf("m3", "m2"), reloaded.listForHost("hostA").map { it.messageId })
        assertEquals(listOf("m1"), reloaded.listForHost("hostB").map { it.messageId })

        assertTrue(reloaded.remove("hostA", "t2", "m3"))
        assertFalse(reloaded.remove("hostA", "t2", "m3"))
        assertEquals(1, reloaded.pruneThread("hostA", "t1"))
        assertEquals(0, reloaded.pruneThread("hostA", "t1"))
        assertTrue(reloaded.listForHost("hostA").isEmpty())
        assertEquals(1, reloaded.listForHost("hostB").size)
    }

    @Test
    fun bookmarkStoreCapsAt200PerHostEvictingOldest() {
        val storage = InMemoryKeyValueStorage()
        val store = MessageBookmarkStore(storage)

        for (i in 1..225) {
            assertTrue(
                store.toggle(
                    hostKey = "hostA",
                    threadId = "t1",
                    messageId = "m$i",
                    role = "Codex",
                    preview = "message $i",
                    nowMs = i.toLong(),
                ),
            )
        }
        val listA = store.listForHost("hostA")
        assertEquals(MAX_BOOKMARKS_PER_HOST, listA.size)
        assertEquals("m225", listA.first().messageId)
        assertEquals("m26", listA.last().messageId)
        assertFalse(store.isBookmarked("hostA", "t1", "m1"))
        assertTrue(store.isBookmarked("hostA", "t1", "m26"))

        // Equal timestamps still evict earliest inserted first.
        for (i in 1..205) {
            store.toggle("hostTie", "t1", "eq$i", "You", "same time", nowMs = 999L)
        }
        val listTie = store.listForHost("hostTie")
        assertEquals(MAX_BOOKMARKS_PER_HOST, listTie.size)
        assertEquals("eq205", listTie.first().messageId)
        assertEquals("eq6", listTie.last().messageId)

        // Separate hosts have independent 200-entry caps.
        assertEquals(MAX_BOOKMARKS_PER_HOST, store.listForHost("hostA").size)
    }

    @Test
    fun bookmarkStoreRecoversFromCorruptAndPartialJsonAndTruncatesSafely() {
        val corruptStorage = InMemoryKeyValueStorage()
        corruptStorage.putString(BOOKMARKS_PREFS_KEY, "{not valid json!!!")
        assertTrue(MessageBookmarkStore(corruptStorage).listForHost("hostA").isEmpty())

        corruptStorage.putString(BOOKMARKS_PREFS_KEY, "[]")
        assertTrue(MessageBookmarkStore(corruptStorage).listForHost("hostA").isEmpty())

        val mixedRoot = JSONObject()
            .put("   ", JSONArray().put(JSONObject().put("threadId", "t").put("messageId", "m")))
            .put("bad-host", "not-an-array")
            .put(
                "hostA",
                JSONArray()
                    .put("string-entry")
                    .put(JSONObject().put("threadId", "").put("messageId", "m1"))
                    .put(JSONObject().put("threadId", "t1").put("messageId", 123))
                    .put(
                        JSONObject()
                            .put("threadId", "t1")
                            .put("messageId", "ok1")
                            .put("role", "Codex")
                            .put("preview", "valid older")
                            .put("createdAtMs", -50L),
                    )
                    .put(
                        JSONObject()
                            .put("threadId", "t1")
                            .put("messageId", "ok1")
                            .put("role", "Codex")
                            .put("preview", "valid newer dup")
                            .put("createdAtMs", 500L),
                    )
                    .put(
                        JSONObject()
                            .put("threadId", "t1")
                            .put("messageId", "emoji")
                            .put("role", "You")
                            .put("preview", "a".repeat(MAX_BOOKMARK_PREVIEW_CHARS - 2) + "🚀tail")
                            .put("createdAtMs", 200L),
                    ),
            )
        corruptStorage.putString(BOOKMARKS_PREFS_KEY, mixedRoot.toString())
        val recovered = MessageBookmarkStore(corruptStorage).listForHost("hostA")
        assertEquals(2, recovered.size)
        assertEquals("ok1", recovered[0].messageId)
        assertEquals("valid newer dup", recovered[0].preview)
        assertEquals(500L, recovered[0].createdAtMs)
        assertEquals("emoji", recovered[1].messageId)
        assertTrue(recovered[1].preview.endsWith("…"))
        assertFalse(Character.isHighSurrogate(recovered[1].preview.dropLast(1).last()))

        val now = 10 * 86_400_000L
        assertEquals("Just now", formatBookmarkTimestamp(now - 20_000L, now, ResolvedLanguage.EN))
        assertEquals("5 phút trước", formatBookmarkTimestamp(now - 5 * 60_000L, now, ResolvedLanguage.VI))
        assertEquals("2h ago", formatBookmarkTimestamp(now - 2 * 3_600_000L, now, ResolvedLanguage.EN))
        assertEquals("Hôm qua", formatBookmarkTimestamp(now - 26 * 3_600_000L, now, ResolvedLanguage.VI))
        assertEquals("", formatBookmarkTimestamp(0L, now, ResolvedLanguage.EN))
    }

    @Test
    fun computeSessionInsightsHandlesEmptySession() {
        val insights = computeSessionInsights(emptyList(), sessionStatus = null)
        assertTrue(insights.isEmpty)
        assertNull(insights.contextUsagePercent)
        assertNull(insights.avgTurnDurationMs)
        assertEquals(0, insights.turnCount)
        assertEquals(0, insights.totalToolCalls)
        assertEquals(0, insights.diffFilesCount)

        val invalidWindow = computeSessionInsights(
            emptyList(),
            SessionStatus(contextTokens = 500L, contextWindow = 0L),
        )
        assertNull(invalidWindow.contextUsagePercent)
        assertTrue(invalidWindow.isEmpty)
    }

    @Test
    fun computeSessionInsightsAggregatesTurnsToolsContextAndDiffs() {
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Fix bug", status = "completed", turnId = "t1", durationMs = 12_000L),
            ChatEntry(id = "r1", role = "reasoning", text = "Checking files", status = "completed", turnId = "t1", durationMs = 2_000L),
            ChatEntry(id = "c1", role = "command", command = "pytest", status = "completed", exitCode = 0, turnId = "t1", durationMs = 3_000L),
            ChatEntry(id = "c2", role = "command", command = "go test", status = "completed", exitCode = 1, turnId = "t1", durationMs = 4_000L),
            ChatEntry(
                id = "f1",
                role = "file_change",
                command = "src/a.kt",
                text = "@@ -1,2 +1,3 @@\n-old\n+new1\n+new2\n same",
                status = "completed",
                turnId = "t1",
                durationMs = 1_000L,
            ),
            ChatEntry(id = "a1", role = "Codex", text = "First update", status = "completed", turnId = "t1"),
            ChatEntry(id = "u2", role = "You", text = "Follow up", status = "completed", turnId = "t2"),
            ChatEntry(id = "w1", role = "web", command = "Search docs", status = "failed", turnId = "t2", durationMs = 5_000L),
            ChatEntry(id = "c3", role = "command", command = "build", status = "interrupted", turnId = "t2", durationMs = 3_000L),
            ChatEntry(
                id = "f2",
                role = "file_change",
                command = "src/a.kt\nsrc/b.kt",
                text = "diff -- src/a.kt\n@@ -1,1 +1,2 @@\n+extra\n\ndiff -- src/b.kt\n@@ -1,2 +1,1 @@\n-drop\n+keep",
                status = "completed",
                turnId = "t2",
                durationMs = 2_000L,
            ),
            ChatEntry(
                id = "f3",
                role = "file_change",
                command = "src/wip.kt",
                text = "@@ -1 +1,2 @@\n+ignored",
                status = "inProgress",
                turnId = "t2",
            ),
            ChatEntry(id = "c4", role = "command", command = "watch", status = "inProgress", turnId = "t2"),
            ChatEntry(id = "p2", role = "plan", text = "Next step", status = "completed", turnId = "t2"),
        )
        val status = SessionStatus(
            contextTokens = 150_000L,
            totalTokens = 320_000L,
            contextWindow = 200_000L,
        )

        val insights = computeSessionInsights(entries, status)
        assertFalse(insights.isEmpty)
        assertEquals(75f, insights.contextUsagePercent!!, 0.01f)
        assertEquals(150_000L, insights.contextUsedTokens)
        assertEquals(200_000L, insights.contextWindowTokens)
        assertEquals(320_000L, insights.totalTokens)
        assertEquals(2, insights.turnCount)
        assertEquals(4, insights.messageCount)
        // t1 uses prompt durationMs (12s); t2 sums step durations (5s + 3s + 2s = 10s).
        assertEquals(listOf(12_000L, 10_000L), insights.turnDurationsMs)
        assertEquals(11_000L, insights.avgTurnDurationMs)
        // Tools: c1 ok, f1 ok, f2 ok (3); c2 exitCode=1, w1 failed (2); c3 interrupted, f3 inProgress, c4 inProgress (3).
        assertEquals(3, insights.toolSuccessCount)
        assertEquals(2, insights.toolFailedCount)
        assertEquals(3, insights.toolOtherCount)
        assertEquals(8, insights.totalToolCalls)
        // Diffs: src/a.kt (+2/-1 from f1 + +1/-0 from f2), src/b.kt (+1/-1 from f2); src/wip.kt skipped (inProgress).
        assertEquals(2, insights.diffFilesCount)
        assertEquals(4, insights.diffAddedLines)
        assertEquals(2, insights.diffDeletedLines)

        // Passing precomputed turnActivities directly produces identical insights.
        val activities = extractTurnActivities(entries, ResolvedLanguage.EN)
        val withIndex = computeSessionInsights(entries, status, activities)
        assertEquals(insights, withIndex)
        assertNotNull(withIndex.contextUsagePercent)
    }

    @Test
    fun computeSessionInsightsClampsOverfullContextAndRespectsDeclinedTools() {
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Run dangerous cmd", status = "completed", turnId = "t1"),
            ChatEntry(id = "c1", role = "command", command = "rm -rf /", status = "declined", turnId = "t1"),
            ChatEntry(id = "c2", role = "command", command = "echo ok", status = "cancelled", turnId = "t1"),
        )
        val insights = computeSessionInsights(
            entries,
            SessionStatus(contextTokens = 250_000L, contextWindow = 200_000L),
        )
        assertEquals(100f, insights.contextUsagePercent!!, 0.001f)
        assertEquals(0, insights.toolSuccessCount)
        assertEquals(1, insights.toolFailedCount)
        assertEquals(1, insights.toolOtherCount)
        assertTrue(insights.turnDurationsMs.isEmpty())
        assertNull(insights.avgTurnDurationMs)
    }

    @Test
    fun computeSessionInsightsIgnoresZeroDurationTurns() {
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Instant turn", status = "completed", turnId = "t1", durationMs = 0L),
            ChatEntry(id = "c1", role = "command", command = "true", status = "completed", turnId = "t1", durationMs = 0L),
            ChatEntry(id = "u2", role = "You", text = "Prompt zero with step", status = "completed", turnId = "t2", durationMs = 0L),
            ChatEntry(id = "c2", role = "command", command = "sleep 3", status = "completed", turnId = "t2", durationMs = 3_000L),
            ChatEntry(id = "c3", role = "command", command = "noop", status = "completed", turnId = "t2", durationMs = 0L),
            ChatEntry(id = "u3", role = "You", text = "Normal turn", status = "completed", turnId = "t3", durationMs = 9_000L),
        )
        val insights = computeSessionInsights(entries, sessionStatus = null)
        assertEquals(3, insights.turnCount)
        assertEquals(listOf(3_000L, 9_000L), insights.turnDurationsMs)
        assertEquals(6_000L, insights.avgTurnDurationMs)

        val allZero = computeSessionInsights(
            listOf(
                ChatEntry(id = "u1", role = "You", text = "Zero prompt", status = "completed", turnId = "t1", durationMs = 0L),
                ChatEntry(id = "c1", role = "command", command = "noop", status = "completed", turnId = "t1", durationMs = 0L),
            ),
            sessionStatus = null,
        )
        assertEquals(1, allZero.turnCount)
        assertTrue(allZero.turnDurationsMs.isEmpty())
        assertNull(allZero.avgTurnDurationMs)
    }

    @Test
    fun computeReverseLayoutAnchorOffsetKeepsReadingPositionStableWhenStreamingGrows() {
        assertEquals(
            2900,
            computeReverseLayoutAnchorOffset(
                prevKey = "stream",
                prevIndex = 0,
                prevSize = 3200,
                curKey = "stream",
                curIndex = 0,
                curSize = 4600,
                curOffset = 1500,
                followLatest = false,
                openAtLatest = false,
                isScrollInProgress = false,
                autoScrolling = false,
            ),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("stream", 0, 3200, "stream", 0, 4600, 1500, true, false, false, false),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("stream", 0, 3200, "stream", 0, 4600, 1500, false, true, false, false),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("stream", 0, 3200, "stream", 0, 4600, 1500, false, false, true, false),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("stream", 0, 3200, "stream", 0, 4600, 1500, false, false, false, true),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("stream", 0, 3200, "stream", 0, 4600, 0, false, false, false, false),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("stream", 0, 3200, "stream", 1, 4600, 1500, false, false, false, false),
        )
        assertNull(
            computeReverseLayoutAnchorOffset("other", 0, 3200, "stream", 0, 4600, 1500, false, false, false, false),
        )
        assertEquals(
            0,
            computeReverseLayoutAnchorOffset("stream", 0, 4000, "stream", 0, 3750, 100, false, false, false, false),
        )
    }

    @Test
    fun resolveTurnSheetWorkEntryUsesTotalTurnDurationAcrossSteeringPrompts() {
        val t0 = 1_000_000L
        val tSteer = t0 + 3_600_000L
        val origin = ChatEntry(
            id = "p-origin",
            role = "You",
            text = "Start work",
            status = "inProgress",
            turnId = "turn-1",
            startedAtMs = t0,
        )
        val steered = ChatEntry(
            id = "p-steer",
            role = "You",
            text = "Steer mid-turn",
            status = "inProgress",
            turnId = "turn-1",
            startedAtMs = tSteer,
        )
        val liveWork = origin.copy(status = "inProgress", startedAtMs = t0)
        val stepActive = TurnActivityStep(
            key = "s1",
            kind = TurnStepKind.COMMAND,
            entry = ChatEntry(id = "c1", role = "command", status = "inProgress", turnId = "turn-1"),
            title = "run",
            subtitle = "",
            body = "",
            commandText = "run",
            codeLangLabel = "",
            startedAtMs = tSteer,
            durationMs = null,
            running = true,
            failed = false,
        )
        val activeBundle = TurnActivityBundle(
            turnKey = "turn-1-steer",
            promptEntry = steered,
            steps = listOf(stepActive),
            thoughtCount = 0,
            commandCount = 1,
            webCount = 0,
            fileCount = 0,
            running = true,
            hasError = false,
        )
        val resolvedActive = resolveTurnSheetWorkEntry(
            bundle = activeBundle,
            allEntries = listOf(origin, steered),
            liveWork = liveWork,
            activeTurnId = "turn-1",
        )
        assertEquals(liveWork, resolvedActive)
        assertEquals(t0, resolvedActive?.startedAtMs)

        // Past completed turn opened while another turn is live must keep the past turn's duration.
        val pastPrompt = ChatEntry(
            id = "p-old",
            role = "You",
            text = "Old task",
            status = "completed",
            turnId = "turn-old",
            startedAtMs = 500_000L,
            durationMs = 15_000L,
        )
        val pastBundle = activeBundle.copy(
            turnKey = "turn-old",
            promptEntry = pastPrompt,
            steps = listOf(stepActive.copy(running = false, entry = ChatEntry(id = "c-old", role = "command", status = "completed", turnId = "turn-old"))),
            running = false,
        )
        val resolvedPast = resolveTurnSheetWorkEntry(
            bundle = pastBundle,
            allEntries = listOf(pastPrompt, origin, steered),
            liveWork = liveWork,
            activeTurnId = "turn-1",
        )
        assertEquals(pastPrompt, resolvedPast)
        assertEquals(15_000L, resolvedPast?.durationMs)

        // Completed steered turn merges earliest startedAtMs and max non-zero durationMs from origin prompt.
        val doneOrigin = origin.copy(status = "completed", startedAtMs = t0, durationMs = 4_800_000L)
        val doneSteer = steered.copy(status = "completed", startedAtMs = tSteer, durationMs = 1_200_000L)
        val doneBundle = pastBundle.copy(
            turnKey = "turn-1-done",
            promptEntry = doneSteer,
            steps = listOf(stepActive.copy(running = false, entry = ChatEntry(id = "c-done", role = "command", status = "completed", turnId = "turn-1"))),
            running = false,
        )
        val resolvedDone = resolveTurnSheetWorkEntry(
            bundle = doneBundle,
            allEntries = listOf(doneOrigin, doneSteer),
            liveWork = null,
            activeTurnId = "",
        )
        assertEquals(t0, resolvedDone?.startedAtMs)
        assertEquals(4_800_000L, resolvedDone?.durationMs)
    }
}
