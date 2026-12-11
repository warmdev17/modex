package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class CheckpointTest {
    @Test fun capabilitiesGateCheckpointMethodsAgainstLegacyHosts() {
        val legacyDev60 = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"dev60","backend":"codex",
            "capabilities":["goals","session_status","runtime_routing"]
        }"""))
        assertFalse(legacyDev60.checkpoints)
        for (method in listOf("checkpoints/list", "checkpoints/preview", "checkpoints/restore")) {
            assertFalse(method, legacyDev60.supports(method))
        }

        val withCheckpoints = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"dev61","backend":"codex",
            "capabilities":["goals","session_status","runtime_routing","checkpoints"]
        }"""))
        assertTrue(withCheckpoints.checkpoints)
        for (method in listOf("checkpoints/list", "checkpoints/preview", "checkpoints/restore")) {
            assertTrue(method, withCheckpoints.supports(method))
        }
        // Runtimes inherit host checkpoints capability automatically.
        val agents = listOf(ChatAgent(OPENCODE_AGENT, "OpenCode", true, capabilities = setOf("session_lifecycle")))
        assertTrue(runtimeCapabilities(withCheckpoints, agents, OPENCODE_AGENT).checkpoints)
    }

    @Test fun parsesCheckpointsListSafelyIncludingStandaloneAndMalformedEntries() {
        val standalone = readCheckpointsList(JSONObject("""{
            "data":[],
            "unsupported_reason":"standalone_workspace"
        }"""))
        assertTrue(standalone.items.isEmpty())
        assertEquals("standalone_workspace", standalone.unsupportedReason)
        assertEquals("", standalone.currentCheckpointId)

        val mixed = JSONObject()
            .put("current_checkpoint_id", "chk_100_abcd")
            .put(
                "data",
                JSONArray()
                    .put("corrupt-string")
                    .put(JSONObject().put("id", JSONObject.NULL))
                    .put(
                        JSONObject()
                            .put("id", "chk_100_abcd")
                            .put("thread_id", "oc:1")
                            .put("runtime", "opencode")
                            .put("kind", "after_turn")
                            .put("created_at", "2026-12-03T15:00:00Z")
                            .put("summary", "Fix auth middleware")
                            .put("skipped_large_files", 2),
                    )
                    .put(
                        JSONObject()
                            .put("id", "chk_101_ef01")
                            .put("kind", "pre_restore")
                            .put("summary", JSONObject.NULL),
                    )
                    .put(
                        JSONObject()
                            .put("id", "chk_099_init")
                            .put("kind", "initial")
                            .put("summary", ""),
                    ),
            )
        val parsed = readCheckpointsList(mixed)
        assertEquals("", parsed.unsupportedReason)
        assertEquals("chk_100_abcd", parsed.currentCheckpointId)
        val items = parsed.items
        assertEquals(3, items.size)
        assertEquals("Fix auth middleware", items[0].displayTitle)
        assertEquals(2, items[0].skippedLargeFiles)
        assertTrue(items[0].isAfterTurn)
        assertFalse(items[0].isSafetyBackup)
        assertTrue(items[0].createdAtMs > 0L)
        assertTrue(items[1].isSafetyBackup)
        assertEquals("Safety backup before restore", items[1].displayTitle)
        assertTrue(items[2].isInitial)
        assertEquals("Initial workspace state", items[2].localizedTitle(ResolvedLanguage.EN))
        assertEquals("Trạng thái ban đầu", items[2].localizedTitle(ResolvedLanguage.VI))
    }

    @Test fun parsesRestoreOutcomeWithReusedUndoIdAndOptionalSafetyCheckpoint() {
        val reused = readCheckpointRestoreOutcome(JSONObject("""{
            "restored_id":"chk_initial",
            "undo_checkpoint_id":"chk_v2",
            "files_added":0,
            "files_modified":1,
            "files_deleted":2
        }"""))!!
        assertEquals("chk_initial", reused.restoredId)
        assertNull(reused.safetyCheckpoint)
        assertEquals("chk_v2", reused.undoCheckpointId)

        val withBackup = readCheckpointRestoreOutcome(JSONObject("""{
            "restored_id":"chk_initial",
            "safety_checkpoint":{"id":"chk_safety_1","kind":"pre_restore","summary":"Safety backup before restore"},
            "files_modified":1
        }"""))!!
        assertEquals("chk_safety_1", withBackup.safetyCheckpoint?.id)
        assertEquals("chk_safety_1", withBackup.undoCheckpointId)
    }

    @Test fun parsesPreviewCountsConflictsBusyAndFormatting() {
        val preview = readCheckpointPreview(JSONObject("""{
            "checkpoint_id":"chk_100_abcd",
            "files_added":1,
            "files_modified":2,
            "files_deleted":1,
            "paths":[
                {"path":"a.kt","status":"modified"},
                {"path":"bad","status":"unknown"},
                {"path":"old.kt","status":"added"},
                {"path":"new.kt","status":"deleted"}
            ],
            "truncated":true,
            "conflict_path":"big.bin",
            "busy":true,
            "busy_reason":"Active turn running"
        }"""))
        assertNotNull(preview)
        preview!!
        assertEquals(4, preview.totalChanges)
        assertEquals(3, preview.paths.size)
        assertTrue(preview.truncated)
        assertFalse(preview.canRestore)
        assertEquals("big.bin", preview.conflictPath)
        assertEquals("Active turn running", preview.busyReason)
        assertEquals("+1 restored · ~2 reverted · -1 removed", formatCheckpointCounts(1, 2, 1))
        assertEquals("No file changes", formatCheckpointCounts(0, 0, 0))

        val clean = preview.copy(conflictPath = "", busy = false, busyReason = "")
        assertTrue(clean.canRestore)
        assertFalse(clean.copy(filesAdded = 0, filesModified = 0, filesDeleted = 0).canRestore)
    }

    @Test fun prependCheckpointDedupsCapsAndFormatsRelativeTime() {
        val a = CheckpointItem(id = "chk_1", summary = "one")
        val b = CheckpointItem(id = "chk_2", summary = "two")
        val list = prependCheckpoint(listOf(b, a), a.copy(summary = "one-updated"), maxItems = 2)
        assertEquals(listOf("chk_1", "chk_2"), list.map { it.id })
        assertEquals("one-updated", list[0].summary)

        val now = 1_700_000_000_000L
        assertEquals("Just now", formatCheckpointRelativeTime(now - 10_000L, now))
        assertEquals("5m ago", formatCheckpointRelativeTime(now - 300_000L, now))
        assertEquals("2h ago", formatCheckpointRelativeTime(now - 7_200_000L, now))
        assertEquals("3d ago", formatCheckpointRelativeTime(now - 259_200_000L, now))
    }

    @Test fun displayTitleMatchesLocalizedEnglishAndCreateCurrentRules() {
        val kindsAndExpectedEn = listOf(
            "initial" to "Initial workspace state",
            "before_turn" to "Unsaved workspace state",
            "after_turn" to "Workspace updated",
            "pre_restore" to "Safety backup before restore",
        )
        for ((kind, expected) in kindsAndExpectedEn) {
            val item = CheckpointItem(id = "chk_$kind", kind = kind, summary = "")
            assertEquals(expected, item.displayTitle)
            assertEquals(expected, item.localizedTitle(ResolvedLanguage.EN))
        }
        assertTrue(shouldUpdateCurrentCheckpointOnCreate(CheckpointItem(id = "1", kind = "initial")))
        assertTrue(shouldUpdateCurrentCheckpointOnCreate(CheckpointItem(id = "2", kind = "before_turn")))
        assertTrue(shouldUpdateCurrentCheckpointOnCreate(CheckpointItem(id = "3", kind = "after_turn")))
        assertFalse(shouldUpdateCurrentCheckpointOnCreate(CheckpointItem(id = "4", kind = "pre_restore")))
    }

    @Test fun stateSyncBumpsRevisionToRejectStaleListResponsesAfterCreatedAndRestored() {
        val cp0 = CheckpointItem(id = "chk_0", kind = "initial")
        val cp1 = CheckpointItem(id = "chk_1", kind = "after_turn", summary = "First edit")
        val initialList = listOf(cp1, cp0)

        // Suppose checkpoints/list was sent at revision 5.
        val inflightListRev = 5L
        assertTrue(shouldApplyCheckpointListResponse(true, "t1", "t1", 1L, 1L, inflightListRev, 5L))

        // While list was in flight, a before_turn created event arrives -> updates current + bumps revision.
        val beforeTurn = CheckpointItem(id = "chk_2", kind = "before_turn", summary = "Manual edits")
        val afterCreated = applyCheckpointCreatedToState(initialList, cp1.id, inflightListRev, beforeTurn)
        assertEquals(6L, afterCreated.listRevision)
        assertEquals("chk_2", afterCreated.currentCheckpointId)
        assertEquals(listOf("chk_2", "chk_1", "chk_0"), afterCreated.items.map { it.id })
        assertFalse(shouldApplyCheckpointListResponse(true, "t1", "t1", 1L, 1L, inflightListRev, afterCreated.listRevision))

        // Safety backup event does NOT move currentCheckpointId away from restored target.
        val safety = CheckpointItem(id = "chk_safe", kind = "pre_restore", summary = "Safety backup before restore")
        val afterSafetyCreated = applyCheckpointCreatedToState(afterCreated.items, "chk_2", afterCreated.listRevision, safety)
        assertEquals("chk_2", afterSafetyCreated.currentCheckpointId)
        assertEquals(7L, afterSafetyCreated.listRevision)

        // Restore updates currentCheckpointId and bumps revision again.
        val afterRestored = applyCheckpointRestoredToState(afterCreated.items, afterCreated.currentCheckpointId, afterSafetyCreated.listRevision, "chk_0", safety)
        assertEquals("chk_0", afterRestored.currentCheckpointId)
        assertEquals(8L, afterRestored.listRevision)
        assertFalse(shouldApplyCheckpointListResponse(true, "t1", "t1", 1L, 1L, inflightListRev, afterRestored.listRevision))
    }

    @Test fun parsesWorktreeCleanedUnsupportedReasonAndError() {
        val parsed = readCheckpointsList(
            JSONObject()
                .put("data", JSONArray())
                .put("unsupported_reason", "worktree_cleaned"),
        )
        assertEquals(emptyList<CheckpointItem>(), parsed.items)
        assertEquals("worktree_cleaned", parsed.unsupportedReason)
        assertEquals("Isolated worktree has been cleaned up.", explainCheckpointError("worktree_cleaned: isolated worktree has been cleaned up", restoring = true))
    }

    @Test fun resolvesOrchestratorGoalFirstAndLegacyDeduplicatedCheckpointLabels() {
        val goalImpl = CheckpointItem(
            id = "chk_1",
            threadId = "orch:orch_abc",
            runtime = CODEX_AGENT,
            kind = "after_turn",
            summary = "Sửa web thành phong cách vũ trụ · Implementer R2",
        )
        assertEquals(
            CheckpointDisplayMeta("Sửa web thành phong cách vũ trụ", "Implementer R2"),
            resolveCheckpointDisplayMeta(goalImpl, ResolvedLanguage.EN),
        )
        assertEquals(
            CheckpointDisplayMeta("Sửa web thành phong cách vũ trụ", "Thực thi R2"),
            resolveCheckpointDisplayMeta(goalImpl, ResolvedLanguage.VI),
        )

        val goalDeploy = CheckpointItem(
            id = "chk_2",
            threadId = "orch:orch_abc",
            runtime = OPENCODE_AGENT,
            kind = "after_turn",
            summary = "Start local dev server · Deployer",
        )
        assertEquals(
            CheckpointDisplayMeta("Start local dev server", "Deployer"),
            resolveCheckpointDisplayMeta(goalDeploy, ResolvedLanguage.EN),
        )
        assertEquals(
            CheckpointDisplayMeta("Start local dev server", "Triển khai"),
            resolveCheckpointDisplayMeta(goalDeploy, ResolvedLanguage.VI),
        )

        val legacyImpl = CheckpointItem(
            id = "chk_legacy_1",
            threadId = "orch:orch_abc",
            runtime = CODEX_AGENT,
            kind = "after_turn",
            summary = "Implementer R1 · Codex",
        )
        assertEquals(
            CheckpointDisplayMeta("Implementer R1", ""),
            resolveCheckpointDisplayMeta(legacyImpl, ResolvedLanguage.EN),
        )
        assertEquals(
            CheckpointDisplayMeta("Thực thi R1", ""),
            resolveCheckpointDisplayMeta(legacyImpl, ResolvedLanguage.VI),
        )

        val legacyDeploy = CheckpointItem(
            id = "chk_legacy_2",
            threadId = "orch:orch_abc",
            runtime = OPENCODE_AGENT,
            kind = "after_turn",
            summary = "Deployer · OpenCode",
        )
        assertEquals(
            CheckpointDisplayMeta("Deployer", ""),
            resolveCheckpointDisplayMeta(legacyDeploy, ResolvedLanguage.EN),
        )
        assertEquals(
            CheckpointDisplayMeta("Triển khai", ""),
            resolveCheckpointDisplayMeta(legacyDeploy, ResolvedLanguage.VI),
        )

        val singleChat = CheckpointItem(
            id = "chk_chat",
            threadId = "t-1",
            runtime = CODEX_AGENT,
            kind = "after_turn",
            summary = "Fix bug · Implementer R1",
        )
        assertEquals(
            CheckpointDisplayMeta("Fix bug · Implementer R1", ""),
            resolveCheckpointDisplayMeta(singleChat, ResolvedLanguage.EN),
        )
    }
}
