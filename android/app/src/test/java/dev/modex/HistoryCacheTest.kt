package dev.modex

import org.junit.Assert.*
import org.junit.Test

class HistoryCacheTest {
    private fun entry(id: String) = ChatEntry(id, "Codex", id, turnId = id)
    @Test fun unchangedNewestPageKeepsOlderCacheButChangedHistoryInvalidatesIt() {
        val cache = HistoryCache()
        cache.latest("a", listOf(entry("new")), "older", "r1")
        cache.remember("a", cache.get("a")!!.copy(entries = listOf(entry("old"), entry("new")), cursor = ""))
        assertEquals(listOf("old", "new"), cache.latest("a", listOf(entry("new")), "older", "r1").entries.map { it.id })
        assertEquals(listOf("replacement"), cache.latest("a", listOf(entry("replacement")), "next", "r2").entries.map { it.id })
        val restored = HistoryCache().apply { restore(cache.toJson()) }
        assertEquals("replacement", restored.get("a")!!.entries.single().id)
        assertNull(restored.get("b"))
    }
    @Test fun cacheBoundsEvictOldSessionsAndOversizedSnapshots() {
        val cache = HistoryCache(maxSessions = 2, maxBytes = 10000)
        cache.latest("a", listOf(entry("a")), "next", "r")
        cache.latest("b", listOf(entry("b")), "", "r")
        cache.latest("c", listOf(entry("c")), "", "r")
        assertNull(cache.get("a"))
        cache.latest("huge", listOf(entry("huge").copy(text = "x".repeat(20000))), "", "r")
        assertNotNull(cache.get("b"))
        assertNull(cache.get("huge"))
        val small = HistoryCache(maxBytes = 10)
        small.latest("a", listOf(entry("a")), "", "r")
        assertNull(small.get("a"))
    }
    @Test fun streamedChangesInvalidateCachedFingerprintWithoutLosingOlderPage() {
        val cache = HistoryCache()
        cache.remember("stream", CachedHistory(listOf(entry("older"), entry("partial")), "cursor", "same"))
        cache.invalidateRevision("stream")
        assertEquals(listOf("older", "partial"), cache.get("stream")!!.entries.map { it.id })
        assertEquals("cursor", cache.get("stream")!!.cursor)
        assertEquals("", cache.get("stream")!!.revision)
        assertEquals(listOf("fresh"), cache.latest("stream", listOf(entry("fresh")), "cursor", "same").entries.map { it.id })
    }
    @Test fun overlappingPagesPreferNewerStreamedContent() {
        val old = entry("a").copy(text = "partial")
        val new = old.copy(text = "complete")
        assertEquals(listOf(entry("before"), new), mergeHistoryEntries(listOf(entry("before"), old), listOf(new)))
        val state = SessionState()
        state.open("a")
        val version = state.activityVersion("a")
        state.event("item/agentMessage/delta", org.json.JSONObject().put("threadId", "a").put("itemId", "answer").put("delta", "new"))
        assertTrue(state.activityVersion("a") > version)
    }
    @Test fun disconnectHidesMessagesButKeepsRunningTurnForOtherClients() {
        val state = SessionState()
        state.open("a")
        state.loadHistory("a", listOf(entry("message")), true, activeTurnId = "running")
        state.clearSelection()
        assertEquals("", state.selected)
        assertTrue(state.messages.isEmpty())
        assertTrue("a" in state.runningThreads)
        state.loadHistory("a", listOf(entry("late")), false)
        assertTrue(state.messages.isEmpty())
    }
    @Test fun latestPreservesLoadedOlderPagesWhenNewestPageOverlaps() {
        val cache = HistoryCache()
        val older = listOf(entry("m1"), entry("m2"), entry("m3"))
        cache.remember("a", CachedHistory(older + entry("m4"), "cursor-before-m1", "r1"))

        // Foreground observe() returns only the newest page overlapping at m3..m4 plus new m5.
        val updatedM4 = entry("m4").copy(text = "updated-m4")
        val merged = cache.latest("a", listOf(entry("m3"), updatedM4, entry("m5")), "cursor-before-m3", "r2")
        assertEquals(listOf("m1", "m2", "m3", "m4", "m5"), merged.entries.map { it.id })
        assertEquals("updated-m4", merged.entries[3].text)
        assertEquals("cursor-before-m1", merged.cursor)
        assertEquals("r2", merged.revision)

        // When host reports cursor == "" (entire thread fits in newest page), do not retain old prefix.
        val full = cache.latest("a", listOf(entry("m3"), entry("m5")), "", "r3")
        assertEquals(listOf("m3", "m5"), full.entries.map { it.id })
        assertEquals("", full.cursor)

        // When merged multi-page snapshot exceeds maxBytes, fall back cleanly to newest page.
        val tight = HistoryCache(maxSessions = 2, maxBytes = 1200)
        tight.remember("b", CachedHistory(listOf(entry("old").copy(text = "a".repeat(350)), entry("mid")), "c-old", "r1"))
        val bigNew = listOf(entry("mid"), entry("new").copy(text = "b".repeat(350)))
        val bounded = tight.latest("b", bigNew, "c-new", "r2")
        assertEquals(listOf("mid", "new"), bounded.entries.map { it.id })
        assertEquals("c-new", bounded.cursor)
    }

    @Test fun sameRevisionLatestRefreshesInMemorySettledEntriesWhileAgingLiveAgents() {
        val cache = HistoryCache()
        val runningCmd = ChatEntry(id = "cmd-1", role = "command", text = "", status = "inProgress", turnId = "t1")
        cache.latest("s1", listOf(runningCmd), "", "rev-1")
        assertEquals("inProgress", cache.get("s1")!!.entries.single().status)

        val settledCmd = runningCmd.copy(status = "completed")
        val returned = cache.latest("s1", listOf(settledCmd), "", "rev-1")
        assertEquals("completed", returned.entries.single().status)
        assertEquals("completed", cache.get("s1")!!.entries.single().status)

        // When same-revision merged snapshot exceeds maxBytes, fall back to the newest page cleanly instead of evicting.
        val tight = HistoryCache(maxSessions = 2, maxBytes = 1200)
        tight.remember("s2", CachedHistory(listOf(entry("old").copy(text = "a".repeat(380)), entry("mid")), "c-old", "rev-same"))
        val newest = listOf(entry("mid"), entry("new").copy(text = "b".repeat(380)))
        val bounded = tight.latest("s2", newest, "c-new", "rev-same")
        assertEquals(listOf("mid", "new"), bounded.entries.map { it.id })
        assertEquals("c-new", bounded.cursor)
        assertNotNull(tight.get("s2"))
        assertEquals(listOf("mid", "new"), tight.get("s2")!!.entries.map { it.id })
    }

    @Test fun latestIgnoresAgentActivityEntriesWhenComputingOverlap() {
        val cache = HistoryCache()
        val activity = ChatEntry(
            id = "agy-sub:1:completed",
            role = "agent_activity",
            text = "",
            agentActivity = AgentActivity("completed", listOf(AgentTarget("agy-sub:1", "Reviewer", "completed", openable = true))),
        )
        cache.remember("agy:1", CachedHistory(listOf(activity, entry("m1"), entry("m2"), entry("m3"), entry("m4")), "c-old", "r1"))

        val merged = cache.latest("agy:1", listOf(entry("m3"), entry("m4"), entry("m5"), activity), "c-new", "r2")
        assertEquals(listOf("m1", "m2", "m3", "m4", "m5"), merged.entries.filter { it.role != "agent_activity" }.map { it.id })
        assertEquals("c-old", merged.cursor)
    }

    @Test fun latestPreservesCachedDurationWhenHostReplayOmitsDuration() {
        val cache = HistoryCache()
        val cachedPrompt = ChatEntry(
            id = "user-turn-1",
            role = "You",
            text = "fix the timer",
            turnId = "turn-1",
            startedAtMs = 1_796_000_000_000L,
            durationMs = 42_000L,
        )
        val cachedReply = ChatEntry(id = "reply-1", role = "Antigravity", text = "done", turnId = "turn-1")
        cache.remember("agy:1", CachedHistory(listOf(cachedPrompt, cachedReply), "", ""))

        // After host restart, ACP replay assigns fresh history-* IDs and omits durationMs.
        val replayedPrompt = ChatEntry(id = "history-0", role = "You", text = "fix the timer")
        val replayedReply = ChatEntry(id = "history-1", role = "Antigravity", text = "done")
        val afterRestart = cache.latest("agy:1", listOf(replayedPrompt, replayedReply), "", "rev-after-restart")
        assertEquals(42_000L, afterRestart.entries.first().durationMs)
        assertEquals(1_796_000_000_000L, afterRestart.entries.first().startedAtMs)
    }

    @Test fun latestAlignsDuplicatePromptsFromTailAcrossMultiPageCache() {
        val cache = HistoryCache()
        // Previous cache holds two identical "continue" prompts from earlier + newer pages.
        val oldFirst = ChatEntry(id = "u1", role = "You", text = "continue", turnId = "t1", startedAtMs = 1_000L, durationMs = 5_000L)
        val oldReply1 = ChatEntry(id = "a1", role = "Antigravity", text = "part 1", turnId = "t1")
        val oldSecond = ChatEntry(id = "u2", role = "You", text = "continue", turnId = "t2", startedAtMs = 2_000L, durationMs = 19_000L)
        val oldReply2 = ChatEntry(id = "a2", role = "Antigravity", text = "part 2", turnId = "t2")
        cache.remember("agy:dup", CachedHistory(listOf(oldFirst, oldReply1, oldSecond, oldReply2), "", ""))

        // After host restart, newest page returns only the second "continue" with fresh history-* IDs.
        val replayed = listOf(
            ChatEntry(id = "history-2", role = "You", text = "continue"),
            ChatEntry(id = "history-3", role = "Antigravity", text = "part 2"),
        )
        val merged = cache.latest("agy:dup", replayed, "c-page-1", "rev-after-restart")
        assertEquals(19_000L, merged.entries.first().durationMs)
        assertEquals(2_000L, merged.entries.first().startedAtMs)
    }
}
