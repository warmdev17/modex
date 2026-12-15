package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HostUpdateTest {
    @Test
    fun parsersAndUnsupportedClassificationWorkCleanly() {
        val check = parseHostUpdateCheckResult(
            JSONObject(
                """
                {
                  "current_version": "v0.1.0-dev.94",
                  "latest_version": "v0.1.0-dev.95",
                  "update_available": true,
                  "prerelease": true,
                  "release_url": "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.95",
                  "release_notes": "Added 1-tap update",
                  "asset_name": "modex_0.1.0-dev.95_linux_amd64.tar.gz",
                  "asset_size": 12345678,
                  "reload_supported": true
                }
                """.trimIndent(),
            ),
        )
        assertTrue(check.updateAvailable)
        assertTrue(check.reloadSupported)
        assertEquals("v0.1.0-dev.95", check.latestVersion)

        val apply = parseHostUpdateApplyResult(
            JSONObject(
                """
                {
                  "updated": true,
                  "current_version": "v0.1.0-dev.94",
                  "target_version": "v0.1.0-dev.95",
                  "install_dir": "/home/warmdev/.local/bin",
                  "sha256": "${"a".repeat(64)}",
                  "reload_supported": true,
                  "reload_armed": true,
                  "reload_note": "Host reload armed."
                }
                """.trimIndent(),
            ),
        )
        assertTrue(apply.updated)
        assertTrue(apply.reloadArmed)
        assertEquals("v0.1.0-dev.95", apply.targetVersion)

        assertTrue(isHostUpdateUnsupportedError("unsupported Modex command"))
        assertTrue(isHostUpdateUnsupportedError("unsupported host update command"))
        assertFalse(isHostUpdateUnsupportedError("host_draining: busy"))
    }

    @Test
    fun controllerFencesRevisionsGenerationsAndUpdatesVersionAfterApply() {
        val ctrl = HostUpdateStateController()
        var nextId = 100L

        ctrl.beginCheck(connected = true) { ++nextId } // id 101
        ctrl.beginCheck(connected = true) { ++nextId } // id 102
        assertTrue(ctrl.state.checking)

        // Stale r1 reply must be ignored while r2 remains in flight.
        ctrl.onResponse(
            id = 101L,
            method = "host/update/check",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject().put("current_version", "v0.1.0-dev.94").put("latest_version", "v0.1.0-dev.94").put("update_available", false),
            ),
        )
        assertNull(ctrl.state.checkResult)
        assertTrue(ctrl.state.checking)

        ctrl.onResponse(
            id = 102L,
            method = "host/update/check",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject()
                    .put("current_version", "v0.1.0-dev.94")
                    .put("latest_version", "v0.1.0-dev.95")
                    .put("update_available", true)
                    .put("reload_supported", true),
            ),
        )
        assertFalse(ctrl.state.checking)
        assertTrue(ctrl.state.checkResult?.updateAvailable == true)

        // Apply clears prior error, succeeds, and updates checkResult.currentVersion -> targetVersion.
        ctrl.beginApply("v0.1.0-dev.95", reload = true, connected = true) { ++nextId } // id 103
        assertTrue(ctrl.state.updating)
        ctrl.onResponse(
            id = 103L,
            method = "host/update/apply",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject()
                    .put("updated", true)
                    .put("current_version", "v0.1.0-dev.94")
                    .put("target_version", "v0.1.0-dev.95")
                    .put("reload_supported", true)
                    .put("reload_armed", true)
                    .put("reload_note", "Reload armed."),
            ),
        )
        assertFalse(ctrl.state.updating)
        assertNotNull(ctrl.state.lastResult)
        assertEquals("v0.1.0-dev.95", ctrl.state.checkResult?.currentVersion)
        assertFalse(ctrl.state.checkResult?.updateAvailable == true)

        // Reset bumps generation and drops any stale response.
        ctrl.beginCheck(connected = true) { ++nextId } // id 104
        ctrl.reset()
        ctrl.onResponse(
            id = 104L,
            method = "host/update/check",
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "unsupported Modex command")),
        )
        assertFalse(ctrl.state.unsupported)
        assertFalse(ctrl.state.checking)
    }
}
