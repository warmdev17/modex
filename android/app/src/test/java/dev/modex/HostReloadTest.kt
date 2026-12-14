package dev.modex

import org.junit.Assert.*
import org.junit.Test

class HostReloadTest {
    @Test fun remoteReloadCommandBuildsSafePosixAndWindowsCommands() {
        assertEquals(
            "exec \"\$HOME\"/.local/bin/modex-host --reload-status --state-dir \"\$HOME\"/.local/state/modex-phone",
            remoteReloadCommand("", "", HostReloadAction.STATUS),
        )
        assertEquals(
            "exec '/opt/o'\"'\"'hare/modex-host' --reload --state-dir '/srv/modex state'",
            remoteReloadCommand("/opt/o'hare/modex-host", "/srv/modex state", HostReloadAction.START),
        )
        assertEquals(
            "modex-host.exe --cancel-reload",
            remoteReloadCommand("", "", HostReloadAction.CANCEL, platform = HostPlatform.WINDOWS),
        )
        assertEquals(
            "\"C:\\Program Files\\Modex\\modex-host.exe\" --reload --state-dir \"D:\\Modex State\"",
            remoteReloadCommand(
                "C:\\Program Files\\Modex\\modex-host.exe",
                "D:\\Modex State\\",
                HostReloadAction.START,
                platform = HostPlatform.WINDOWS,
            ),
        )
        assertEquals(
            "& \"C:\\Program Files\\Modex\\modex-host.exe\" --reload-status --state-dir \"C:\\\\\"",
            remoteReloadCommand(
                "C:\\Program Files\\Modex\\modex-host.exe",
                "C:\\",
                HostReloadAction.STATUS,
                platform = HostPlatform.WINDOWS,
                powerShellCallOperator = true,
            ),
        )
    }

    @Test fun remoteReloadCommandRejectsUnsafePathsAndControlChars() {
        val badBinary = try {
            remoteReloadCommand("relative/modex-host", "", HostReloadAction.STATUS)
            false
        } catch (_: IllegalArgumentException) {
            true
        }
        assertTrue(badBinary)

        val badWinInjection = try {
            remoteReloadCommand("C:\\bin\\modex-host.exe;calc", "", HostReloadAction.START, platform = HostPlatform.WINDOWS)
            false
        } catch (_: IllegalArgumentException) {
            true
        }
        assertTrue(badWinInjection)
    }

    @Test fun parseHostReloadStatusExtractsTelemetryAndIgnoresBannerLines() {
        val parsed = parseHostReloadStatus(
            rawStdout = """
                Notice: checking supervisor endpoint
                {"active":2,"committing":false,"draining":true,"instance":"inst-abc","last_error":"prior warn","reasons":["active_turns","pending_decision"],"version":"modex-host 0.1.0-dev.90"}
            """.trimIndent(),
            nowMs = 12345L,
        )
        assertTrue(parsed.draining)
        assertFalse(parsed.committing)
        assertEquals(2, parsed.activeCount)
        assertEquals(listOf("active_turns", "pending_decision"), parsed.reasons)
        assertEquals("inst-abc", parsed.instance)
        assertEquals("modex-host 0.1.0-dev.90", parsed.version)
        assertEquals("prior warn", parsed.lastError)
        assertEquals(12345L, parsed.updatedAtMs)
    }

    @Test fun parseHostReloadStatusRejectsMissingJson() {
        val rejected = try {
            parseHostReloadStatus("not json output")
            false
        } catch (_: IllegalArgumentException) {
            true
        }
        assertTrue(rejected)
    }

    @Test fun classifyHostReloadFailureIdentifiesUnsupportedAndCommittingStates() {
        val legacyFlag = classifyHostReloadFailure(2, "flag provided but not defined: -reload-status", "")
        assertTrue(legacyFlag.unsupported)
        assertTrue(legacyFlag.message.contains("modex service restart"))

        val legacyProto = classifyHostReloadFailure(1, "running supervisor does not support zero-downtime reload yet", "")
        assertTrue(legacyProto.unsupported)

        val committing = classifyHostReloadFailure(1, "cannot cancel reload while committing replacement", "")
        assertFalse(committing.unsupported)
        assertTrue(committing.message.contains("committing", ignoreCase = true))

        val transient = classifyHostReloadFailure(1, "dial tcp4 127.0.0.1:4312: connect: connection refused", "")
        assertFalse(transient.unsupported)
        assertTrue(transient.message.contains("restarting or unavailable"))
    }

    @Test fun explainHostRejectionPrioritizesHostDrainingAndFormatsReasons() {
        assertTrue(isHostDrainingError("host_draining: host reload in progress; retry after reconnect completes"))
        val explained = explainHostRejection("turn/start", "host_draining: host reload in progress")
        assertTrue(explained.contains("Host reload is draining", ignoreCase = true))
        assertEquals("Pending approval or question", formatDrainReasonLabel("pending_decision", vi = false))
        assertEquals("Phiên terminal desktop đang mở", formatDrainReasonLabel("native_cli_active", vi = true))
    }
}
