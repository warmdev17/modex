package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class TurnActivityTest {
    @Test fun updateChatStampsStartedAtAndComputesDurationWhenClockProvided() {
        val started = updateChat(
            emptyList(),
            "item/started",
            JSONObject("""{"turnId":"t1","item":{"id":"cmd-1","type":"commandExecution","command":"bash -lc 'ip -brief addr'","status":"inProgress"}}"""),
            nowMs = 10_000L,
        )
        assertEquals(10_000L, started.single().startedAtMs)
        assertNull(started.single().durationMs)

        val completed = updateChat(
            started,
            "item/completed",
            JSONObject("""{"turnId":"t1","item":{"id":"cmd-1","type":"commandExecution","command":"bash -lc 'ip -brief addr'","status":"completed","exitCode":0,"aggregatedOutput":"lo UP"}}"""),
            nowMs = 14_250L,
        )
        assertEquals(10_000L, completed.single().startedAtMs)
        assertEquals(4_250L, completed.single().durationMs)

        // Completion without prior start must NOT fabricate 0s duration or coerce non-numeric durationMs to 0L.
        val orphanCompleted = updateChat(
            emptyList(),
            "item/completed",
            JSONObject("""{"turnId":"t1","item":{"id":"cmd-2","type":"commandExecution","command":"ls","status":"completed","durationMs":"bad"}}"""),
            nowMs = 20_000L,
        )
        assertNull(orphanCompleted.single().startedAtMs)
        assertNull(orphanCompleted.single().durationMs)

        val deterministic = updateChat(
            emptyList(),
            "item/started",
            JSONObject("""{"turnId":"t1","item":{"id":"r-1","type":"reasoning","summary":["Thinking"]}}"""),
        )
        assertNull(deterministic.single().startedAtMs)
        assertNull(deterministic.single().durationMs)
    }

    @Test fun extractTurnActivitiesPreservesChronologicalInterleavingAndUnwrapsShell() {
        val entries = listOf(
            ChatEntry(id = "orphan-cmd", role = "command", command = "echo hi", status = "completed", turnId = "t0", durationMs = 1_000L),
            ChatEntry(id = "u1", role = "You", text = "Check network", status = "completed", turnId = "t1", durationMs = 20_000L),
            ChatEntry(id = "r1", role = "reasoning", text = "**Initial check**\n\nInspecting interfaces", status = "completed", turnId = "t1", durationMs = 4_000L),
            ChatEntry(id = "r-blank", role = "reasoning", text = "   ", status = "completed", turnId = "t1"),
            ChatEntry(id = "act-1", role = "agent_activity", turnId = "t1"),
            ChatEntry(id = "c1", role = "command", command = "bash -lc 'ip -brief addr'", activity = "Network interface check", text = "lo UNKNOWN 127.0.0.1/8", status = "completed", exitCode = 0, turnId = "t1", durationMs = 500L),
            ChatEntry(id = "r2", role = "reasoning", text = "No public IP found", status = "completed", turnId = "t1", durationMs = 1_000L),
            ChatEntry(id = "f1", role = "file_change", command = "notes.md", text = "+sandbox", status = "completed", turnId = "t1"),
            ChatEntry(id = "w1", role = "web", command = "Searched the web for IP", status = "inProgress", turnId = "t1"),
            ChatEntry(id = "a1", role = "Codex", text = "No public IP.", status = "completed", turnId = "t1"),
        )

        val index = extractTurnActivities(entries, ResolvedLanguage.EN)
        val orphan = index.byTurnId["t0"]
        assertNotNull(orphan)
        assertEquals(1, orphan!!.steps.size)

        val bundle = index.forPrompt(entries[1])
        assertNotNull(bundle)
        assertEquals(5, bundle!!.steps.size)
        assertEquals(
            listOf(TurnStepKind.THOUGHT, TurnStepKind.COMMAND, TurnStepKind.THOUGHT, TurnStepKind.FILE_CHANGE, TurnStepKind.WEB),
            bundle.steps.map { it.kind },
        )
        assertEquals(2, bundle.thoughtCount)
        assertEquals(1, bundle.commandCount)
        assertEquals(1, bundle.fileCount)
        assertEquals(1, bundle.webCount)
        assertTrue(bundle.running)
        assertFalse(bundle.hasError)

        val cmd = bundle.steps[1]
        assertEquals("Network interface check", cmd.title)
        assertEquals("ip -brief addr", cmd.subtitle)
        assertEquals("ip -brief addr", cmd.commandText)
        assertEquals("sh", cmd.codeLangLabel)
        assertEquals("2 thoughts · 1 command · 1 edit · 1 search", formatTurnActivitySummaryCounts(bundle, ResolvedLanguage.EN))
        assertEquals("2 suy nghĩ · 1 lệnh · 1 sửa đổi · 1 tìm kiếm", formatTurnActivitySummaryCounts(bundle, ResolvedLanguage.VI))
    }

    @Test fun duplicatePromptsAndBlankTurnIdsResolveDistinctBundlesAndStableStepKeys() {
        val u1 = ChatEntry(id = "", role = "You", text = "continue", status = "completed", turnId = "")
        val c1 = ChatEntry(id = "c1", role = "command", command = "echo first", status = "completed", turnId = "")
        val u2 = ChatEntry(id = "", role = "You", text = "continue", status = "completed", turnId = "")
        val c2 = ChatEntry(id = "c2", role = "command", command = "echo second", status = "completed", turnId = "")

        val baseEntries = listOf(u1, c1, u2, c2)
        val index = extractTurnActivities(baseEntries, ResolvedLanguage.EN)
        val display = buildTranscriptDisplayItems(baseEntries)
        val resolved = resolveDisplayTurnBundles(display, index)

        val firstPromptBundle = resolved[display[0].key]
        val firstGroupBundle = resolved[display[1].key]
        val secondPromptBundle = resolved[display[2].key]
        val secondGroupBundle = resolved[display[3].key]

        assertNotNull(firstPromptBundle)
        assertNotNull(secondPromptBundle)
        assertNotEquals(firstPromptBundle!!.turnKey, secondPromptBundle!!.turnKey)
        assertEquals(firstPromptBundle.turnKey, firstGroupBundle?.turnKey)
        assertEquals(secondPromptBundle.turnKey, secondGroupBundle?.turnKey)
        assertEquals("echo first", firstGroupBundle?.steps?.single()?.commandText)
        assertEquals("echo second", secondGroupBundle?.steps?.single()?.commandText)

        // Prepending an older turn must NOT shift step keys for existing distinct entries.
        val prepended = listOf(
            ChatEntry(id = "old-u", role = "You", text = "earlier", status = "completed", turnId = "old"),
            ChatEntry(id = "old-c", role = "command", command = "ls", status = "completed", turnId = "old"),
            ChatEntry(id = "u-cur", role = "You", text = "now", status = "completed", turnId = "cur"),
            ChatEntry(id = "c-cur", role = "command", command = "pwd", status = "completed", turnId = "cur"),
        )
        val curOnly = extractTurnActivities(prepended.drop(2), ResolvedLanguage.EN)
        val withOlder = extractTurnActivities(prepended, ResolvedLanguage.EN)
        assertEquals(
            curOnly.byPromptKey["prompt:u-cur"]!!.steps.single().key,
            withOlder.byPromptKey["prompt:u-cur"]!!.steps.single().key,
        )
    }

    @Test fun historyCachePreservesPerStepTimingsOnExactKeyRefresh() {
        val cache = HistoryCache()
        val live = listOf(
            ChatEntry(id = "u1", role = "You", text = "run", status = "completed", turnId = "t1", startedAtMs = 1_000L, durationMs = 5_000L),
            ChatEntry(id = "r1", role = "reasoning", text = "think", status = "completed", turnId = "t1", startedAtMs = 1_100L, durationMs = 1_200L),
            ChatEntry(id = "c1", role = "command", command = "ls", status = "completed", turnId = "t1", startedAtMs = 2_400L, durationMs = 800L),
        )
        cache.remember("chat", CachedHistory(live, "", "rev-1"))

        val incomingWithoutStepTimes = listOf(
            ChatEntry(id = "u1", role = "You", text = "run", status = "completed", turnId = "t1"),
            ChatEntry(id = "r1", role = "reasoning", text = "think", status = "completed", turnId = "t1"),
            ChatEntry(id = "c1", role = "command", command = "ls", status = "completed", turnId = "t1"),
        )
        val merged = cache.latest("chat", incomingWithoutStepTimes, "", "rev-2")
        assertEquals(1_200L, merged.entries[1].durationMs)
        assertEquals(1_100L, merged.entries[1].startedAtMs)
        assertEquals(800L, merged.entries[2].durationMs)
        assertEquals(2_400L, merged.entries[2].startedAtMs)
    }

    @Test fun resolveDisplayTurnTargetsDeepLinksCommandsGroupsAndDiffSummaries() {
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Fix it", status = "completed", turnId = "t1"),
            ChatEntry(id = "r1", role = "reasoning", text = "Inspecting", status = "completed", turnId = "t1"),
            ChatEntry(id = "c1", role = "command", command = "ls -la", status = "completed", turnId = "t1"),
            ChatEntry(id = "c2", role = "command", command = "go test ./...", status = "failed", exitCode = 1, turnId = "t1"),
            ChatEntry(id = "f1", role = "file_change", command = "main.go", text = "+ok", status = "completed", turnId = "t1"),
            ChatEntry(id = "c3", role = "command", command = "go vet ./...", status = "completed", turnId = "t1"),
        )
        val index = extractTurnActivities(entries, ResolvedLanguage.EN)
        val grouped = buildTranscriptDisplayItems(entries)
        val targets = resolveDisplayTurnTargets(grouped, index)

        val promptTarget = targets[grouped[0].key]
        val group1Target = targets[grouped[2].key]
        val diffTarget = targets[grouped[3].key]
        val group2Target = targets[grouped[4].key]

        assertNotNull(promptTarget)
        assertNull(promptTarget!!.focusStepKey)
        assertEquals(promptTarget.turnKey, group1Target?.turnKey)
        // Group 1 contains completed c1 + failed c2 -> focus step prefers failed c2!
        assertEquals(index.byPromptKey["prompt:u1"]!!.steps[2].key, group1Target?.focusStepKey)
        // DiffSummary maps directly to the file_change step f1!
        assertEquals(index.byPromptKey["prompt:u1"]!!.steps[3].key, diffTarget?.focusStepKey)
        // Group 2 maps to c3!
        assertEquals(index.byPromptKey["prompt:u1"]!!.steps[4].key, group2Target?.focusStepKey)
    }

    @Test fun consolidatedTranscriptItemsDeduplicateActiveTurnAndEmitSingleCompletedSummary() {
        val u1 = ChatEntry(id = "u1", role = "You", text = "Fix bug", status = "completed", turnId = "t1", durationMs = 15_000L)
        val r1 = ChatEntry(id = "r1", role = "reasoning", text = "Analyzing failure", status = "completed", turnId = "t1")
        val c1 = ChatEntry(id = "c1", role = "command", command = "ls", status = "completed", turnId = "t1")
        val f1 = ChatEntry(id = "f1", role = "file_change", command = "a.kt", text = "+line1\n+line2\n-old", status = "completed", turnId = "t1")
        val a1 = ChatEntry(id = "a1", role = "Codex", text = "Fixed.", status = "completed", turnId = "t1")

        val u2 = ChatEntry(id = "u2", role = "You", text = "Run checks", status = "inProgress", turnId = "t2")
        val r2 = ChatEntry(id = "r2", role = "reasoning", text = "Running unit tests", status = "inProgress", turnId = "t2")
        val c2 = ChatEntry(id = "c2", role = "command", command = "gradlew test", activity = "Unit tests", status = "inProgress", turnId = "t2")
        val a2 = ChatEntry(id = "a2", role = "Codex", text = "Checking…", status = "inProgress", turnId = "t2")

        val entries = listOf(u1, r1, c1, f1, a1, u2, r2, c2, a2)
        val index = extractTurnActivities(entries, ResolvedLanguage.EN)
        val consolidated = buildConsolidatedTranscriptItems(entries, index, activeTurnId = "t2", busy = true)

        // Completed turn t1 -> You, ONE TurnSummary (top), Assistant. Active turn t2 -> You, Assistant, ONE LiveTurn (bottom tail).
        assertEquals(6, consolidated.size)
        assertEquals("u1", (consolidated[0] as TranscriptDisplayItem.Entry).entry.id)
        val summary = consolidated[1] as TranscriptDisplayItem.TurnSummary
        assertTrue(summary.showPromptWorkTimer)
        assertEquals(2, summary.diffAdded)
        assertEquals(1, summary.diffRemoved)
        assertEquals(3, summary.bundle.steps.size)
        assertEquals("a1", (consolidated[2] as TranscriptDisplayItem.Entry).entry.id)
        assertEquals("u2", (consolidated[3] as TranscriptDisplayItem.Entry).entry.id)
        assertEquals("a2", (consolidated[4] as TranscriptDisplayItem.Entry).entry.id)
        val liveItem = consolidated[5] as TranscriptDisplayItem.LiveTurn
        assertEquals("t2", liveItem.turnId)
        assertTrue(liveItem.hasSteps)

        // Once t2 completes, its TurnSummary jumps to the top above a2.
        val doneEntries = entries.map { if (it.turnId == "t2") it.copy(status = "completed") else it }
        val doneIndex = extractTurnActivities(doneEntries, ResolvedLanguage.EN)
        val doneItems = buildConsolidatedTranscriptItems(doneEntries, doneIndex, activeTurnId = "", busy = false)
        assertEquals(6, doneItems.size)
        assertEquals("u2", (doneItems[3] as TranscriptDisplayItem.Entry).entry.id)
        assertEquals("t2", (doneItems[4] as TranscriptDisplayItem.TurnSummary).turnId)
        assertEquals("a2", (doneItems[5] as TranscriptDisplayItem.Entry).entry.id)

        // Busy with empty entries falls back to a single LiveTurn; idle emits zero items.
        val busyFallback = buildConsolidatedTranscriptItems(emptyList(), TurnActivityIndex.EMPTY, activeTurnId = "tf", busy = true)
        assertEquals(1, busyFallback.size)
        assertEquals("tf", (busyFallback[0] as TranscriptDisplayItem.LiveTurn).turnId)
        assertFalse((busyFallback[0] as TranscriptDisplayItem.LiveTurn).hasSteps)
        assertTrue(buildConsolidatedTranscriptItems(emptyList(), TurnActivityIndex.EMPTY, activeTurnId = "", busy = false).isEmpty())

        // Thoughts-only completed turn emits ONE TurnSummary with THOUGHT headline.
        val thoughtEntries = listOf(
            ChatEntry(id = "ut", role = "You", text = "Explain", status = "completed", turnId = "tt"),
            ChatEntry(id = "rt", role = "reasoning", text = "Weighing options carefully", status = "completed", turnId = "tt"),
            ChatEntry(id = "at", role = "Codex", text = "Here you go.", status = "completed", turnId = "tt"),
        )
        val tIndex = extractTurnActivities(thoughtEntries, ResolvedLanguage.EN)
        val tItems = buildConsolidatedTranscriptItems(thoughtEntries, tIndex, "", false)
        assertEquals(3, tItems.size)
        val tSummary = tItems[1] as TranscriptDisplayItem.TurnSummary
        val (kind, title) = formatTurnActivityRowHeadline(tSummary.bundle, ResolvedLanguage.EN)
        assertEquals(TurnStepKind.THOUGHT, kind)
        assertEquals("Weighing options carefully", title)

        // Zero-step turn emits NO TurnSummary.
        val plain = listOf(
            ChatEntry(id = "up", role = "You", text = "Hi", status = "completed", turnId = "tp"),
            ChatEntry(id = "ap", role = "Codex", text = "Hello", status = "completed", turnId = "tp"),
        )
        val pIndex = extractTurnActivities(plain, ResolvedLanguage.EN)
        val pItems = buildConsolidatedTranscriptItems(plain, pIndex, "", false)
        assertEquals(2, pItems.size)

        // Prepending an older turn keeps TurnSummary key for u1 stable.
        val older = listOf(
            ChatEntry(id = "u0", role = "You", text = "Old", status = "completed", turnId = "t0"),
            ChatEntry(id = "c0", role = "command", command = "pwd", status = "completed", turnId = "t0"),
        ) + entries
        val olderIdx = extractTurnActivities(older, ResolvedLanguage.EN)
        val olderItems = buildConsolidatedTranscriptItems(older, olderIdx, activeTurnId = "t2", busy = true)
        val t1SummaryAfter = olderItems.filterIsInstance<TranscriptDisplayItem.TurnSummary>().first { it.turnId == "t1" }
        assertEquals(summary.key, t1SummaryAfter.key)
    }

    @Test fun formatHeadlineAndResolveLiveWorkActionPrioritizeFailuresAndRunningSteps() {
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Check", status = "completed", turnId = "t1"),
            ChatEntry(id = "c1", role = "command", command = "ls", activity = "List files", status = "completed", turnId = "t1"),
            ChatEntry(id = "c2", role = "command", command = "go test", activity = "Run tests", status = "failed", exitCode = 1, turnId = "t1"),
            ChatEntry(id = "f1", role = "file_change", command = "main.go", text = "+ok", status = "completed", turnId = "t1"),
        )
        val bundle = extractTurnActivities(entries, ResolvedLanguage.EN).forPrompt(entries[0])!!
        val (leadKind, headline) = formatTurnActivityRowHeadline(bundle, ResolvedLanguage.EN)
        assertEquals(TurnStepKind.COMMAND, leadKind)
        assertEquals("Run tests · +2", headline)

        val liveEntries = listOf(
            ChatEntry(id = "ul", role = "You", text = "Build", status = "inProgress", turnId = "tl"),
            ChatEntry(id = "rl", role = "reasoning", text = "Checking gradle", status = "completed", turnId = "tl"),
            ChatEntry(id = "cl", role = "command", command = "./gradlew build", activity = "Build APK", status = "inProgress", turnId = "tl"),
        )
        val liveBundle = extractTurnActivities(liveEntries, ResolvedLanguage.EN).forPrompt(liveEntries[0])!!
        assertEquals(
            "Build APK",
            resolveLiveWorkAction(liveBundle, liveEntries, 0, liveEntries[0], "tl", false, ExecutionPhase.WORKING, 0, ResolvedLanguage.EN),
        )
        assertEquals(
            "Đang dừng",
            resolveLiveWorkAction(liveBundle, liveEntries, 0, liveEntries[0], "tl", true, ExecutionPhase.WORKING, 0, ResolvedLanguage.VI),
        )
        assertEquals(
            "Waiting for 2 subagents",
            resolveLiveWorkAction(liveBundle, liveEntries, 0, liveEntries[0], "tl", false, ExecutionPhase.WAITING_SUBAGENTS, 2, ResolvedLanguage.EN),
        )
        assertEquals(
            "Waiting for approval",
            resolveLiveWorkAction(liveBundle, liveEntries, 0, liveEntries[0], "tl", false, ExecutionPhase.WAITING_DECISION, 0, ResolvedLanguage.EN),
        )
        assertEquals(
            "Working",
            resolveLiveWorkAction(null, emptyList(), -1, null, "", false, ExecutionPhase.IDLE, 0, ResolvedLanguage.EN),
        )
    }

    @Test fun resolveAutoExpandStepKeyRespectsOptInSetting() {
        val singleEntries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Hi", status = "inProgress", turnId = "t1"),
            ChatEntry(id = "r1", role = "reasoning", text = "Thinking", status = "inProgress", turnId = "t1"),
        )
        val singleBundle = extractTurnActivities(singleEntries, ResolvedLanguage.EN).forPrompt(singleEntries[0])!!
        val singleKey = singleBundle.steps.single().key

        assertNull(resolveAutoExpandStepKey(singleBundle, singleKey, autoExpandSteps = false))
        assertNull(resolveAutoExpandStepKey(singleBundle, null, autoExpandSteps = false))
        assertEquals(singleKey, resolveAutoExpandStepKey(singleBundle, null, autoExpandSteps = true))

        val multiEntries = listOf(
            ChatEntry(id = "u2", role = "You", text = "Go", status = "inProgress", turnId = "t2"),
            ChatEntry(id = "r2", role = "reasoning", text = "Step 1", status = "completed", turnId = "t2"),
            ChatEntry(id = "c2", role = "command", command = "ls", status = "inProgress", turnId = "t2"),
            ChatEntry(id = "c3", role = "command", command = "pwd", status = "inProgress", turnId = "t2"),
        )
        val multiBundle = extractTurnActivities(multiEntries, ResolvedLanguage.EN).forPrompt(multiEntries[0])!!
        assertNull(resolveAutoExpandStepKey(multiBundle, multiBundle.steps[0].key, autoExpandSteps = false))
        assertEquals(multiBundle.steps[0].key, resolveAutoExpandStepKey(multiBundle, multiBundle.steps[0].key, autoExpandSteps = true))
        assertEquals(multiBundle.steps[2].key, resolveAutoExpandStepKey(multiBundle, null, autoExpandSteps = true))

        val doneEntries = multiEntries.map { it.copy(status = "completed") }
        val doneBundle = extractTurnActivities(doneEntries, ResolvedLanguage.EN).forPrompt(doneEntries[0])!!
        assertNull(resolveAutoExpandStepKey(doneBundle, null, autoExpandSteps = true))
    }
}
