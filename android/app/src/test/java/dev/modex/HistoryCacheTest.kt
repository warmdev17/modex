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

    @Test fun readPromptAnchorRejectsMalformedTypesControlCharsAndBoundsLength() {
        assertNull(readPromptAnchor(null))
        assertNull(readPromptAnchor(org.json.JSONObject().put("id", "u1").put("preview", "hello")))
        assertNull(readPromptAnchor(org.json.JSONObject().put("id", "u1").put("cursor", "   ")))
        // Non-string JSON types must be rejected instead of coerced via optString.
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", 14)))
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", "14").put("id", 42)))
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", "14").put("preview", org.json.JSONObject().put("k", "v"))))
        // Control characters and oversized cursor/id must be rejected.
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", "14\r\n")))
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", "c".repeat(8193))))
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", "14").put("id", "u\u00001")))
        assertNull(readPromptAnchor(org.json.JSONObject().put("cursor", "14").put("id", "i".repeat(513))))

        // Oversized preview is safely clamped to 512 chars; explicit JSON null id/preview become empty string.
        val clamped = readPromptAnchor(
            org.json.JSONObject()
                .put("id", org.json.JSONObject.NULL)
                .put("preview", "p".repeat(1000))
                .put("cursor", " 14 "),
        )
        assertEquals(PromptAnchor(id = "", preview = "p".repeat(512), cursor = "14"), clamped)

        val parsed = readPromptAnchor(
            org.json.JSONObject()
                .put("id", " u4 ")
                .put("preview", " Fix O(1) prompt jump ")
                .put("cursor", " 14 "),
        )
        assertEquals(PromptAnchor(id = "u4", preview = "Fix O(1) prompt jump", cursor = "14"), parsed)
    }

    @Test fun resolveActivePromptAnchorNeverFallsBackToNewerLatestAnchorWhileJumped() {
        val latest = PromptAnchor(id = "u3", preview = "Newer turn 3", cursor = "30")
        val jumpedOlder = PromptAnchor(id = "u1", preview = "Older turn 1", cursor = "10")

        // When not jumped, use latestPromptAnchor.
        assertEquals(latest, resolveActivePromptAnchor(jumpedHistory = null, latestPromptAnchor = latest))

        // When jumped and jumpedHistory has its own older anchor, use jumpedHistory.promptAnchor.
        val jumpedWithAnchor = CachedHistory(listOf(entry("u2")), "c-2", "r2", jumpedOlder)
        assertEquals(jumpedOlder, resolveActivePromptAnchor(jumpedHistory = jumpedWithAnchor, latestPromptAnchor = latest))

        // Critical regression: when jumpedHistory has NO older anchor (e.g. OpenCode page containing u2
        // or Antigravity start of history), NEVER fall back to newer latestPromptAnchor (would jump forward!).
        val jumpedWithoutAnchor = CachedHistory(listOf(entry("u2")), "c-2", "r2", null)
        assertNull(resolveActivePromptAnchor(jumpedHistory = jumpedWithoutAnchor, latestPromptAnchor = latest))
    }

    @Test fun latestPreservesPromptAnchorAtTrueOlderBoundaryWithoutPersistingToDisk() {
        val cache = HistoryCache()
        val anchorOld = PromptAnchor(id = "u0", preview = "Old prompt", cursor = "10")
        val anchorMid = PromptAnchor(id = "u4", preview = "Mid prompt", cursor = "20")

        // Multi-page cached session with older boundary at c-old / anchorOld.
        cache.remember("agy:1", CachedHistory(listOf(entry("m1"), entry("m2"), entry("m3"), entry("m4")), "c-old", "r1", anchorOld))

        // Foreground overlap merge keeps old.cursor and old.promptAnchor instead of page-0 anchorMid.
        val merged = cache.latest("agy:1", listOf(entry("m3"), entry("m4"), entry("m5")), "c-page0", "r2", anchorMid)
        assertEquals("c-old", merged.cursor)
        assertEquals(anchorOld, merged.promptAnchor)

        // Disk restore drops in-memory promptAnchor; same-revision multi-page refresh must NOT adopt page-0 anchorMid
        // when old.cursor != incoming cursor (avoiding forward jump into already-loaded history).
        val restored = HistoryCache().apply { restore(cache.toJson()) }
        assertNull(restored.get("agy:1")!!.promptAnchor)
        val sameRevMulti = restored.latest("agy:1", listOf(entry("m3"), entry("m4"), entry("m5")), "c-page0", "r2", anchorMid)
        assertNull(sameRevMulti.promptAnchor)

        // Single-page disk restore (old.cursor == incoming cursor) safely adopts incoming anchor on same revision.
        val single = HistoryCache()
        single.remember("agy:single", CachedHistory(listOf(entry("m4"), entry("m5")), "c-page0", "r1", null))
        val sameRevSingle = single.latest("agy:single", listOf(entry("m4"), entry("m5")), "c-page0", "r1", anchorMid)
        assertEquals(anchorMid, sameRevSingle.promptAnchor)

        // Fresh replacement page adopts incoming anchor.
        val replaced = cache.latest("agy:1", listOf(entry("m10")), "c-new", "r3", anchorMid)
        assertEquals(anchorMid, replaced.promptAnchor)
    }

    @Test fun resolvePreviousPromptTargetPrefersLocalThenRemoteAndHidesWhenTopIsUser() {
        val u1 = ChatEntry(id = "u1", role = "You", text = "Local prompt")
        val a1 = ChatEntry(id = "a1", role = "Antigravity", text = "Step 1")
        val a2 = ChatEntry(id = "a2", role = "Antigravity", text = "Step 2")
        val remote = PromptAnchor(id = "u0", preview = "Earlier remote prompt", cursor = "10")

        // Long turn with no local "You" falls back to remote anchor when hasOlderHistory is true.
        val onlyReplies = buildTranscriptDisplayItems(listOf(a1, a2))
        assertEquals(
            PreviousPromptTarget.Remote(remote),
            resolvePreviousPromptTarget(onlyReplies, firstVisibleItemIndex = 2, headerOffset = 1, remoteAnchor = remote, hasOlderHistory = true),
        )
        assertNull(
            resolvePreviousPromptTarget(onlyReplies, firstVisibleItemIndex = 2, headerOffset = 1, remoteAnchor = remote, hasOlderHistory = false),
        )

        // Mixed list: local "You" above firstVisibleItemIndex wins over remote anchor.
        val mixed = buildTranscriptDisplayItems(listOf(a1, u1, a2))
        assertEquals(
            PreviousPromptTarget.Local(1, u1),
            resolvePreviousPromptTarget(mixed, firstVisibleItemIndex = 3, headerOffset = 1, remoteAnchor = remote, hasOlderHistory = true),
        )

        // When top visible item IS "You", hide the pill (AutoFollowSmoke contract).
        assertNull(
            resolvePreviousPromptTarget(mixed, firstVisibleItemIndex = 2, headerOffset = 1, remoteAnchor = remote, hasOlderHistory = true),
        )

        // Above the local "You" (index 0 = a1), falls back to remote u0.
        assertEquals(
            PreviousPromptTarget.Remote(remote),
            resolvePreviousPromptTarget(mixed, firstVisibleItemIndex = 1, headerOffset = 1, remoteAnchor = remote, hasOlderHistory = true),
        )

        // Defensive guard: never offer a remote anchor whose id is already loaded in displayItems.
        val alreadyLoadedAnchor = PromptAnchor(id = "u1", preview = "Local prompt", cursor = "10")
        assertNull(
            resolvePreviousPromptTarget(mixed, firstVisibleItemIndex = 1, headerOffset = 1, remoteAnchor = alreadyLoadedAnchor, hasOlderHistory = true),
        )
    }

    @Test fun transcriptScrollStateSuppressesPreviousPromptOnDiffExpandAndLatchesFlingBottom() {
        val initial = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false)

        // 1. Expanding diff from live bottom detaches auto-follow without showing previous prompt,
        // and subsequent layout growth (canScrollForward = true while not scrolling) keeps it hidden.
        val afterExpand = onTranscriptDiffExpanded(initial)
        assertEquals(TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false), afterExpand)
        val afterLayoutGrow = reduceTranscriptScrollState(
            state = afterExpand,
            inProgress = false,
            wasInProgress = false,
            canScrollForward = true,
            scrolledUp = false,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = false,
        )
        assertEquals(afterExpand, afterLayoutGrow)

        // 2. Active user upward scroll reveals previous prompt when content lies below.
        val scrolledUp = reduceTranscriptScrollState(
            state = afterLayoutGrow,
            inProgress = true,
            wasInProgress = false,
            canScrollForward = true,
            scrolledUp = true,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = false,
        )
        assertEquals(TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = true, showPreviousPrompt = true), scrolledUp)

        // 3. Expanding a diff while previous prompt is shown dismisses the pill so it doesn't cover the diff.
        assertEquals(
            TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = true, showPreviousPrompt = false),
            onTranscriptDiffExpanded(scrolledUp),
        )

        // 4. Active user downward scroll hides previous prompt while dragging toward bottom.
        val scrolledDown = reduceTranscriptScrollState(
            state = scrolledUp,
            inProgress = true,
            wasInProgress = true,
            canScrollForward = true,
            scrolledUp = false,
            scrolledDown = true,
            atTop = false,
            promptJumpActive = false,
        )
        assertEquals(TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = true, showPreviousPrompt = false), scrolledDown)

        // 5. Fling settle at bottom re-latches followLatest cleanly so later diff expands don't think we're mid-history.
        val settledAtBottom = reduceTranscriptScrollState(
            state = scrolledUp,
            inProgress = false,
            wasInProgress = true,
            canScrollForward = false,
            scrolledUp = false,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = false,
        )
        assertEquals(TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false), settledAtBottom)

        // 6. Pure layout change with showPreviousPrompt = false never flips it true.
        val layoutOnly = reduceTranscriptScrollState(
            state = TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false),
            inProgress = false,
            wasInProgress = false,
            canScrollForward = true,
            scrolledUp = false,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = false,
        )
        assertFalse(layoutOnly.showPreviousPrompt)

        // 7. Single-frame accessibility/short settle (inProgress true->false on the same snapshot as scrolledUp) reveals pill.
        val singleFrameSettle = reduceTranscriptScrollState(
            state = TranscriptScrollOverlayState(followLatest = true, allowAutoLoadEarlier = false, showPreviousPrompt = false),
            inProgress = false,
            wasInProgress = true,
            canScrollForward = true,
            scrolledUp = true,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = false,
        )
        assertEquals(TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = true, showPreviousPrompt = true), singleFrameSettle)

        val jumpedSingleFrameSettle = reduceTranscriptScrollState(
            state = TranscriptScrollOverlayState(followLatest = false, allowAutoLoadEarlier = false, showPreviousPrompt = false),
            inProgress = false,
            wasInProgress = true,
            canScrollForward = true,
            scrolledUp = true,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = true,
        )
        assertTrue(jumpedSingleFrameSettle.allowAutoLoadEarlier)
        assertTrue(jumpedSingleFrameSettle.showPreviousPrompt)

        // 8. Downward scroll or !canScrollForward settle also dismisses pill while in promptJumpActive.
        val jumpedScrollDown = reduceTranscriptScrollState(
            state = jumpedSingleFrameSettle,
            inProgress = true,
            wasInProgress = false,
            canScrollForward = true,
            scrolledUp = false,
            scrolledDown = true,
            atTop = false,
            promptJumpActive = true,
        )
        assertFalse(jumpedScrollDown.showPreviousPrompt)

        val jumpedIdleBottom = reduceTranscriptScrollState(
            state = jumpedSingleFrameSettle,
            inProgress = false,
            wasInProgress = false,
            canScrollForward = false,
            scrolledUp = false,
            scrolledDown = false,
            atTop = false,
            promptJumpActive = true,
        )
        assertFalse(jumpedIdleBottom.showPreviousPrompt)
    }

    @Test fun previousPromptScrollHysteresisIgnoresJitterAndRequiresSustainedTravel() {
        val showThreshold = 64
        val hideThreshold = 48

        // 1. Small upward scroll < 64px does not reveal the pill.
        var decision = advancePreviousPromptScrollHysteresis(false, 0, 20, showThreshold, hideThreshold)
        assertFalse(decision.scrolledUp)
        assertFalse(decision.scrolledDown)
        assertEquals(20, decision.accumulatedPx)

        // 2. Sustained upward scroll with interleaved small downward tremors still reaches 64px cleanly.
        var acc = 0
        var shown = false
        for (delta in listOf(30, -8, 25, -5, 30)) {
            val step = advancePreviousPromptScrollHysteresis(shown, acc, delta, showThreshold, hideThreshold)
            acc = step.accumulatedPx
            if (step.scrolledUp) shown = true
        }
        assertTrue("Expected sustained noisy upward drag to reveal pill", shown)
        assertEquals(0, acc)

        // 3. Once shown, repeated small downward jitters never flicker the pill off.
        for (delta in listOf(-10, 5, -15, 20, -20)) {
            decision = advancePreviousPromptScrollHysteresis(true, acc, delta, showThreshold, hideThreshold)
            acc = decision.accumulatedPx
            assertFalse("Expected jitter delta=$delta NOT to hide pill (acc=$acc)", decision.scrolledDown)
        }

        // 4. Deliberate downward travel >= 48px hides the pill cleanly and resets accumulator.
        acc = 0
        var hidden = false
        for (delta in listOf(-24, -24)) {
            decision = advancePreviousPromptScrollHysteresis(true, acc, delta, showThreshold, hideThreshold)
            acc = decision.accumulatedPx
            if (decision.scrolledDown) hidden = true
        }
        assertTrue("Expected deliberate downward drag to hide pill", hidden)
        assertEquals(0, acc)

        // 5. Item boundary crossings in reverseLayout yield signed pixel deltas.
        assertEquals(
            45,
            computeReversedScrollDeltaPx(prevIndex = 2, prevOffset = 80, prevItemSize = 100, curIndex = 3, curOffset = 25, curItemSize = 120, fallbackJumpPx = 64),
        )
        assertEquals(
            -45,
            computeReversedScrollDeltaPx(prevIndex = 3, prevOffset = 25, prevItemSize = 120, curIndex = 2, curOffset = 80, curItemSize = 100, fallbackJumpPx = 64),
        )
    }

    @Test fun autoBackfillTriggersOnlyForPureActivityPagesWithCursorAndBudget() {
        val pureActivity = listOf(
            ChatEntry(id = "r1", role = "reasoning", text = "thinking..."),
            ChatEntry(id = "c1", role = "command", text = "ls", status = "completed"),
            ChatEntry(id = "w1", role = "web", text = "search", status = "completed"),
            ChatEntry(id = "f1", role = "file_change", text = "edit", status = "completed"),
            ChatEntry(id = "a1", role = "agent_activity", text = ""),
        )
        assertEquals(0, countVisibleConversationEntries(pureActivity))
        assertTrue(shouldAutoBackfillHistory(pureActivity, nextCursor = "200", remainingPages = 3))
        assertFalse(shouldAutoBackfillHistory(pureActivity, nextCursor = "", remainingPages = 3))
        assertFalse(shouldAutoBackfillHistory(pureActivity, nextCursor = "200", remainingPages = 0))

        for (role in listOf("You", "Codex", "Assistant", "plan")) {
            val mixed = pureActivity + ChatEntry(id = "vis-$role", role = role, text = "hello")
            assertEquals(1, countVisibleConversationEntries(mixed))
            assertFalse(shouldAutoBackfillHistory(mixed, nextCursor = "200", remainingPages = 3))
        }
    }

    @Test fun incrementalByteAccountingMatchesFullJsonSerialization() {
        val cache = HistoryCache(maxSessions = 10, maxBytes = 2000)
        fun actualBytes() = cache.toJson().toString().toByteArray(Charsets.UTF_8).size

        cache.remember("s1", CachedHistory(listOf(entry("m1").copy(text = "héllo ".repeat(60))), "c1", "rev-1"))
        assertTrue(actualBytes() <= 2000)
        cache.remember("s2", CachedHistory(listOf(entry("m2").copy(text = "world ".repeat(60))), "c2", "rev-2"))
        assertTrue(actualBytes() <= 2000)
        cache.remember("s3", CachedHistory(listOf(entry("m3").copy(text = "third ".repeat(60))), "c3", "rev-3"))
        assertTrue(actualBytes() <= 2000)
        cache.invalidateRevision("s3")
        assertEquals("", cache.get("s3")!!.revision)
        assertTrue(actualBytes() <= 2000)
        cache.remember("s3", CachedHistory(listOf(entry("m3").copy(text = "updated")), "c3", "rev-3b"))
        assertTrue(actualBytes() <= 2000)
        cache.remember("s4", CachedHistory(listOf(entry("m4").copy(text = "fourth ".repeat(55))), "c4", "rev-4"))
        assertTrue(actualBytes() <= 2000)
        // Re-inserting an existing session with large payload forces eviction of oldest while staying <= maxBytes.
        cache.remember("s5", CachedHistory(listOf(entry("m5").copy(text = "z".repeat(800))), "c5", "rev-5"))
        assertTrue(actualBytes() <= 2000)
        assertNotNull(cache.get("s5"))
        cache.remove("s5")
        assertTrue(actualBytes() <= 2000)
        cache.clear()
        assertEquals(2, actualBytes())
    }
}
