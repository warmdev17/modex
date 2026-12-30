package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class CompactHistoryTest {
    @Test
    fun readChatAndHistoryCacheRoundTripTurnSummaryAndPromptIndex() {
        val raw = JSONArray()
            .put(JSONObject().put("id", "u1").put("role", "user").put("turn_id", "t1").put("text", "first"))
            .put(
                JSONObject()
                    .put("id", "turn-summary:t1")
                    .put("role", "turn_summary")
                    .put("turn_id", "t1")
                    .put("status", "completed")
                    .put(
                        "turn_summary",
                        JSONObject()
                            .put("headline", "Read foo.go · +3")
                            .put("lead_kind", "read")
                            .put("total_steps", 4)
                            .put("thought_count", 1)
                            .put("command_count", 2)
                            .put("web_count", 0)
                            .put("file_count", 1)
                            .put("failed_count", 1)
                            .put("diff_added", 12)
                            .put("diff_removed", 5)
                            .put("duration_ms", 4200L)
                            .put("has_computer_use", true),
                    ),
            )
            .put(JSONObject().put("id", "a1").put("role", "assistant").put("turn_id", "t1").put("text", "done"))

        val parsed = readChat(raw)
        assertEquals(3, parsed.size)
        val meta = parsed[1].turnSummary
        assertNotNull(meta)
        assertEquals("Read foo.go · +3", meta!!.headline)
        assertEquals("read", meta.leadKind)
        assertEquals(4, meta.totalSteps)
        assertEquals(1, meta.failedCount)
        assertEquals(12, meta.diffAdded)
        assertEquals(5, meta.diffRemoved)
        assertTrue(meta.hasComputerUse)

        // Round-trip through toJson()
        val roundTripped = readChat(JSONArray().put(parsed[1].toJson()))
        assertEquals(meta, roundTripped[0].turnSummary)

        // prompt_index parsing
        val pidx = readPromptIndex(
            JSONArray()
                .put(JSONObject().put("id", "u1").put("turn_id", "t1").put("preview", "first").put("cursor", "turn:0"))
                .put(JSONObject().put("id", "u2").put("turn_id", "t2").put("preview", "second").put("cursor", "turn:4")),
        )
        assertEquals(2, pidx.size)
        assertEquals("turn:0", pidx[0].cursor)
        assertEquals("u2", pidx[1].id)
        assertEquals(1, countVisibleConversationEntries(parsed.dropLast(1)))
    }

    @Test
    fun extractTurnActivitiesSupportsCompactSummaryAndHydration() {
        val summaryMeta = TurnSummaryMeta(
            headline = "cat main.go · +1",
            leadKind = "read",
            totalSteps = 2,
            thoughtCount = 1,
            commandCount = 1,
            webCount = 0,
            fileCount = 0,
            failedCount = 0,
            diffAdded = 7,
            diffRemoved = 2,
        )
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "check main", turnId = "t1"),
            ChatEntry(id = "turn-summary:t1", role = "turn_summary", turnId = "t1", status = "completed", turnSummary = summaryMeta),
            ChatEntry(id = "a1", role = "Codex", text = "all good", turnId = "t1", status = "completed"),
        )

        val compactIdx = extractTurnActivities(entries)
        val displayCompact = buildConsolidatedTranscriptItems(entries, compactIdx, "", false)
        assertEquals(3, displayCompact.size)
        val summaryItem = displayCompact[1] as TranscriptDisplayItem.TurnSummary
        assertFalse(summaryItem.bundle.detailLoaded)
        assertFalse(summaryItem.emptyReply)
        assertEquals(7, summaryItem.diffAdded)
        assertEquals(2, summaryItem.diffRemoved)
        assertEquals("cat main.go · +1", formatTurnActivityRowHeadline(summaryItem.bundle).second)

        // Hydrating loadedTurnEntries fills real steps and marks detailLoaded = true.
        val hydratedEntries = listOf(
            ChatEntry(id = "r1", role = "reasoning", text = "plan", turnId = "t1", status = "completed"),
            ChatEntry(id = "c1", role = "command", command = "cat main.go", text = "pkg", turnId = "t1", status = "completed", exitCode = 0),
        )
        val hydratedIdx = extractTurnActivities(entries, loadedTurnEntries = mapOf("t1" to hydratedEntries))
        val hydratedBundle = hydratedIdx.byTurnId["t1"]!!
        assertTrue(hydratedBundle.detailLoaded)
        assertEquals(2, hydratedBundle.steps.size)
    }

    @Test
    fun resolvePreviousPromptTargetFallsBackToPromptIndex() {
        val loadedPrompt = ChatEntry(id = "u3", role = "You", text = "third", turnId = "t3")
        val reply = ChatEntry(id = "a3", role = "Codex", text = "ok", turnId = "t3")
        val index = listOf(
            PromptIndexEntry(id = "u1", turnId = "t1", preview = "first", cursor = "turn:0"),
            PromptIndexEntry(id = "u2", turnId = "t2", preview = "second", cursor = "turn:4"),
            PromptIndexEntry(id = "u3", turnId = "t3", preview = "third", cursor = "turn:8"),
        )
        // Non-You item at index 0 followed by u3 -> no local prompt above firstVisibleItemIndex=0, falls back to u2 in promptIndex.
        val display = listOf(
            TranscriptDisplayItem.Entry("m0", reply),
            TranscriptDisplayItem.Entry("m1", loadedPrompt),
        )
        val target = resolvePreviousPromptTarget(
            displayItems = display,
            firstVisibleItemIndex = 0,
            headerOffset = 0,
            remoteAnchor = null,
            hasOlderHistory = false,
            promptIndex = index,
        )
        assertTrue(target is PreviousPromptTarget.Remote)
        val remote = target as PreviousPromptTarget.Remote
        assertEquals("u2", remote.anchor.id)
        assertEquals("turn:4", remote.anchor.cursor)

        // When at the very first prompt in index (firstLoadedIdx == 0), returns null.
        val noTarget = resolvePreviousPromptTarget(
            displayItems = listOf(
                TranscriptDisplayItem.Entry("m0", ChatEntry(id = "a1", role = "Codex", text = "ok", turnId = "t1")),
                TranscriptDisplayItem.Entry("m1", ChatEntry(id = "u1", role = "You", text = "first", turnId = "t1")),
            ),
            firstVisibleItemIndex = 0,
            headerOffset = 0,
            remoteAnchor = null,
            hasOlderHistory = false,
            promptIndex = index,
        )
        assertNull(noTarget)
    }

    @Test
    fun resolveMergedJumpCursorClearsCursorWhenJumpCoversTurnZero() {
        val vis = listOf(
            ChatEntry(id = "u2", role = "You", text = "second", turnId = "t2"),
            ChatEntry(id = "u3", role = "You", text = "third", turnId = "t3"),
        )
        val jumpCoveringStart = listOf(
            ChatEntry(id = "u1", role = "You", text = "first", turnId = "t1"),
            ChatEntry(id = "u2", role = "You", text = "second", turnId = "t2"),
        )
        assertEquals(
            "",
            resolveMergedJumpCursor(
                jumpEntries = jumpCoveringStart,
                jumpCursor = "",
                jumpAfterCursor = "10",
                visibleEntries = vis,
                visibleCursor = "4",
            ),
        )
        // When jump only overlaps later turns and does not cover vis start, keep vis cursor.
        val jumpOnlyMiddle = listOf(
            ChatEntry(id = "u3", role = "You", text = "third", turnId = "t3"),
        )
        assertEquals(
            "4",
            resolveMergedJumpCursor(
                jumpEntries = jumpOnlyMiddle,
                jumpCursor = "8",
                jumpAfterCursor = "12",
                visibleEntries = vis,
                visibleCursor = "4",
            ),
        )
    }
}
