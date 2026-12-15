package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HostStorageTest {
    @Test
    fun parseHostStorageStatusReadsBreakdownAndClampsNegativeNumbers() {
        val raw = JSONObject(
            """
            {
              "state_dir": "/home/warmdev/.local/state/modex-phone",
              "total_bytes": 623000000,
              "attachments": {
                "bytes": 234000000,
                "count": 48,
                "in_flight_count": 1,
                "stale_partial_count": 2,
                "oldest_age_days": 45
              },
              "checkpoints": {
                "available": true,
                "bytes": 344000000,
                "checkpoint_count": 103,
                "workspace_count": 11,
                "orphan_repo_count": 1,
                "orphan_repo_bytes": 12000000,
                "missing_workspace_count": 2,
                "missing_workspace_bytes": 8000000
              },
              "opencode_bytes": 45000000,
              "other_bytes": -5
            }
            """.trimIndent(),
        )
        val parsed = parseHostStorageStatus(raw)
        assertEquals("/home/warmdev/.local/state/modex-phone", parsed.stateDir)
        assertEquals(623000000L, parsed.totalBytes)
        assertEquals(48, parsed.attachments.count)
        assertEquals(1, parsed.attachments.inFlightCount)
        assertEquals(45, parsed.attachments.oldestAgeDays)
        assertTrue(parsed.checkpoints.available)
        assertEquals(103, parsed.checkpoints.checkpointCount)
        assertEquals(3, parsed.checkpoints.reclaimableOrphanAndMissingCount)
        assertEquals(45000000L, parsed.opencodeBytes)
        assertEquals(0L, parsed.otherBytes)
    }

    @Test
    fun parseHostStorageCleanupResultWithNestedAfterReport() {
        val raw = JSONObject(
            """
            {
              "dry_run": false,
              "attachments_removed": 5,
              "attachments_bytes_freed": 5242880,
              "attachments_skipped_in_flight": 1,
              "checkpoints_removed": 12,
              "orphan_repos_removed": 1,
              "missing_workspaces_removed": 1,
              "checkpoints_bytes_freed": 10485760,
              "gc_repos_run": 3,
              "skipped_busy_workspaces": 1,
              "total_bytes_freed": 15728640,
              "after": {
                "state_dir": "/tmp/state",
                "total_bytes": 1048576,
                "attachments": {"bytes": 0, "count": 1, "in_flight_count": 1},
                "checkpoints": {"available": true, "bytes": 1048576, "checkpoint_count": 4, "workspace_count": 1}
              }
            }
            """.trimIndent(),
        )
        val parsed = parseHostStorageCleanupResult(raw)
        assertFalse(parsed.dryRun)
        assertEquals(5, parsed.attachmentsRemoved)
        assertEquals(1, parsed.attachmentsSkippedInFlight)
        assertEquals(12, parsed.checkpointsRemoved)
        assertEquals(3, parsed.gcReposRun)
        assertEquals(1, parsed.skippedBusyWorkspaces)
        assertEquals(15728640L, parsed.totalBytesFreed)
        assertNotNull(parsed.after)
        assertEquals(1048576L, parsed.after!!.totalBytes)
        assertTrue(parsed.hasPreviewChanges())
    }

    @Test
    fun buildCleanupParamsAndUnsupportedErrorClassification() {
        val opts = HostStorageCleanupOptions(
            attachmentsMaxAgeDays = 7,
            pruneOrphanCheckpoints = true,
            checkpointsKeepPerWorkspace = 10,
            runCheckpointGC = false,
        )
        val dry = buildHostStorageCleanupParams(opts, dryRun = true)
        assertTrue(dry.getBoolean("dry_run"))
        assertEquals(7, dry.getInt("attachments_max_age_days"))
        assertEquals(10, dry.getInt("checkpoints_keep_per_workspace"))
        assertTrue(dry.getBoolean("prune_orphan_checkpoints"))
        assertFalse(dry.getBoolean("run_checkpoint_gc"))

        assertTrue(isHostStorageUnsupportedError("unsupported Modex command"))
        assertTrue(isHostStorageUnsupportedError("supervisor storage is unsupported"))
        assertFalse(isHostStorageUnsupportedError("host_draining: host reload in progress"))
        assertFalse(HostStorageCleanupOptions(-1, false, -1, false).hasAnyAction())
        assertFalse(HostStorageCleanupResult(dryRun = true).hasPreviewChanges())

        assertEquals("0 B", formatStorageBytes(0L))
        assertEquals("512 B", formatStorageBytes(512L))
        assertEquals("1.5 KB", formatStorageBytes(1536L))
        assertEquals("234.0 MB", formatStorageBytes(234L * 1024L * 1024L))
    }

    @Test
    fun controllerInvalidatesStalePreviewAcrossOptionChangesAndErrors() {
        val ctrl = HostStorageStateController()
        val opts30d = HostStorageCleanupOptions(attachmentsMaxAgeDays = 30)
        val optsAll = HostStorageCleanupOptions(attachmentsMaxAgeDays = 0)
        var nextId = 10L

        ctrl.beginPreview(opts30d, connected = true) { ++nextId }
        assertTrue(ctrl.state.previewing)
        assertNull(ctrl.state.preview)

        ctrl.onResponse(
            id = 11L,
            method = "storage/cleanup",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject().put("dry_run", true).put("attachments_removed", 3).put("total_bytes_freed", 4096),
            ),
        )
        assertNotNull(ctrl.state.preview)
        assertTrue(canConfirmHostStorageCleanup(opts30d, ctrl.state))

        // Switching to stricter rule clears old preview immediately; if second preview errors, confirm stays blocked.
        ctrl.beginPreview(optsAll, connected = true) { ++nextId }
        assertNull(ctrl.state.preview)
        assertFalse(canConfirmHostStorageCleanup(optsAll, ctrl.state))

        ctrl.onResponse(
            id = 12L,
            method = "storage/cleanup",
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "storage request queue full")),
        )
        assertNull(ctrl.state.preview)
        assertTrue(ctrl.state.previewError.isNotBlank())
        assertFalse(canConfirmHostStorageCleanup(optsAll, ctrl.state))

        // Clearing options also clears preview/previewError immediately, and send failure leaves clean non-confirmable state.
        ctrl.beginPreview(HostStorageCleanupOptions(-1, false, -1, false), connected = true) { ++nextId }
        assertNull(ctrl.state.preview)
        assertEquals("", ctrl.state.previewError)

        ctrl.beginPreview(opts30d, connected = true) { null }
        assertNull(ctrl.state.preview)
        assertFalse(ctrl.state.previewing)
        assertFalse(canConfirmHostStorageCleanup(opts30d, ctrl.state))
    }

    @Test
    fun controllerFencesOutOfOrderRevisionsGenerationsAndClearsLastResult() {
        val ctrl = HostStorageStateController()
        val opts30d = HostStorageCleanupOptions(attachmentsMaxAgeDays = 30)
        val opts7d = HostStorageCleanupOptions(attachmentsMaxAgeDays = 7)
        var nextId = 20L

        // Out-of-order preview revisions: reply for r1 arrives after r2 started and must not overwrite or stop previewing.
        ctrl.beginPreview(opts30d, connected = true) { ++nextId } // id 21
        ctrl.beginPreview(opts7d, connected = true) { ++nextId } // id 22
        ctrl.onResponse(
            id = 21L,
            method = "storage/cleanup",
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("dry_run", true).put("attachments_removed", 1).put("total_bytes_freed", 1024)),
        )
        assertNull(ctrl.state.preview)
        assertTrue(ctrl.state.previewing)

        ctrl.onResponse(
            id = 22L,
            method = "storage/cleanup",
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("dry_run", true).put("attachments_removed", 5).put("total_bytes_freed", 8192)),
        )
        assertFalse(ctrl.state.previewing)
        assertEquals(5, ctrl.state.preview?.attachmentsRemoved)

        // Reset bumps generation so prior generation live cleanup replies are ignored.
        ctrl.beginCleanup(opts7d, connected = true) { ++nextId } // id 23
        ctrl.reset()
        ctrl.onResponse(
            id = 23L,
            method = "storage/cleanup",
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("dry_run", false).put("attachments_removed", 5)),
        )
        assertNull(ctrl.state.lastResult)
        assertFalse(ctrl.state.cleaning)

        // Successful live run without `after` requests status refresh (returns true), and starting a second run clears lastResult.
        val needsRefresh = run {
            ctrl.beginCleanup(opts7d, connected = true) { ++nextId } // id 24
            ctrl.onResponse(
                id = 24L,
                method = "storage/cleanup",
                connected = true,
                frame = JSONObject().put("result", JSONObject().put("dry_run", false).put("attachments_removed", 2).put("total_bytes_freed", 2048)),
            )
        }
        assertTrue(needsRefresh)
        assertNotNull(ctrl.state.lastResult)

        ctrl.beginCleanup(opts7d, connected = true) { ++nextId } // id 25
        assertNull(ctrl.state.lastResult)
        ctrl.onResponse(
            id = 25L,
            method = "storage/cleanup",
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "unsupported Modex command")),
        )
        assertTrue(ctrl.state.unsupported)
        assertNull(ctrl.state.preview)
        assertNull(ctrl.state.lastResult)
    }
}
