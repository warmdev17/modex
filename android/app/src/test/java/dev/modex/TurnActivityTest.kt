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
        val display = buildTranscriptDisplayItems(baseEntries, AgentLogMode.GROUPED, DiffDisplayMode.COMPACT)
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
        val grouped = buildTranscriptDisplayItems(entries, AgentLogMode.GROUPED, DiffDisplayMode.COMPACT)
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
}
