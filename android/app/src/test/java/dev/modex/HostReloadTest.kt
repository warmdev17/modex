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
        val invalidBinaries = listOf(
            "relative/modex-host" to HostPlatform.POSIX,
            "   " to HostPlatform.POSIX,
            "~/.local/bin/\nmodex-host" to HostPlatform.POSIX,
            "/opt/modex-host\r" to HostPlatform.POSIX,
            "/opt/modex-host\u0000" to HostPlatform.POSIX,
            " /opt/modex-host" to HostPlatform.POSIX,
            "\\\\server\\share\\modex-host.exe" to HostPlatform.WINDOWS,
            "C:\\bin\\modex-host.exe;calc" to HostPlatform.WINDOWS,
            "C:\\bin\\modex-host.exe|dir" to HostPlatform.WINDOWS,
            "C:\\bin\\modex-host.exe&calc" to HostPlatform.WINDOWS,
            "C:\\bin\\\$env:TEMP\\modex-host.exe" to HostPlatform.WINDOWS,
            "C:\\bin\\`modex-host.exe" to HostPlatform.WINDOWS,
        )
        for ((binary, platform) in invalidBinaries) {
            val rejected = try {
                remoteReloadCommand(binary, "", HostReloadAction.STATUS, platform = platform)
                false
            } catch (_: IllegalArgumentException) {
                true
            }
            assertTrue("Expected rejection for $binary on $platform", rejected)
        }

        // POSIX single-quoting neutralizes command substitution, backticks, variables, and embedded quotes.
        val metacharCases = listOf(
            "/tmp/\$(id)/modex-host" to "exec '/tmp/\$(id)/modex-host' --reload-status --state-dir \"\$HOME\"/.local/state/modex-phone",
            "/tmp/`id`/modex-host" to "exec '/tmp/`id`/modex-host' --reload-status --state-dir \"\$HOME\"/.local/state/modex-phone",
            "/tmp/\$HOME/modex-host" to "exec '/tmp/\$HOME/modex-host' --reload-status --state-dir \"\$HOME\"/.local/state/modex-phone",
        )
        for ((binary, expected) in metacharCases) {
            assertEquals(expected, remoteReloadCommand(binary, "", HostReloadAction.STATUS))
        }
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

    @Test fun parseHostReloadStatusHandlesNullReasonsAndNegativeActive() {
        val parsed = parseHostReloadStatus(
            rawStdout = """{"active":-3,"committing":false,"draining":false,"reasons":null}""",
        )
        assertEquals(0, parsed.activeCount)
        assertTrue(parsed.reasons.isEmpty())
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

        val handshake = classifyHostReloadFailure(1, "modex-host: supervisor handshake failed: EOF", "")
        assertFalse(handshake.unsupported)
        assertTrue(handshake.message.contains("restarting or unavailable"))

        val blankFallback = classifyHostReloadFailure(7, "", "")
        assertFalse(blankFallback.unsupported)
        assertEquals("Host reload command failed (exit 7).", blankFallback.message)
    }

    @Test fun windowsPowerShellFallbackPreservesCmdExeDiagnostics() {
        assertFalse(shouldRetryWindowsPowerShellReload(1, "", "modex-host: supervisor is unavailable"))
        assertFalse(shouldRetryWindowsPowerShellReload(2, "", "flag provided but not defined: -reload-status"))
        assertTrue(shouldRetryWindowsPowerShellReload(1, "", "The term 'C:\\Program Files\\Modex\\modex-host.exe' is not recognized"))

        val first = RemoteExecResult(exitCode = 1, stdout = "", stderr = "modex-host: reload failed")
        val cmdErr = RemoteExecResult(exitCode = 1, stdout = "", stderr = "'&' is not recognized as an internal or external command")
        assertEquals(first, chooseWindowsReloadResult(first, cmdErr))

        val psOk = RemoteExecResult(exitCode = 0, stdout = """{"draining":false,"active":0}""", stderr = "")
        assertEquals(psOk, chooseWindowsReloadResult(RemoteExecResult(1, "", "bad parser"), psOk))
    }

    @Test fun explainHostRejectionPrioritizesHostDrainingAndFormatsReasons() {
        assertTrue(isHostDrainingError("host_draining: host reload in progress; retry after reconnect completes"))
        val explained = explainHostRejection("turn/start", "host_draining: host reload in progress")
        assertTrue(explained.contains("Host reload is draining", ignoreCase = true))

        val cpDraining = explainCheckpointError("host_draining: host reload in progress", restoring = true)
        assertTrue(cpDraining.contains("Host reload is draining", ignoreCase = true))

        val enLabels = mapOf(
            "active_turns" to "Active agent turn",
            "pending_decision" to "Pending approval or question",
            "checkpoint_restore" to "Checkpoint restore in progress",
            "orchestrator_run" to "Active orchestrator run",
            "native_cli_active" to "Active desktop terminal session",
            "admission_in_flight" to "Starting host request",
        )
        val viLabels = mapOf(
            "active_turns" to "Lượt agent đang chạy",
            "pending_decision" to "Đang chờ duyệt hoặc trả lời",
            "checkpoint_restore" to "Đang khôi phục checkpoint",
            "orchestrator_run" to "Luồng orchestrator đang chạy",
            "native_cli_active" to "Phiên terminal desktop đang mở",
            "admission_in_flight" to "Đang tiếp nhận yêu cầu mới",
        )
        enLabels.forEach { (key, expected) -> assertEquals(expected, formatDrainReasonLabel(key, vi = false)) }
        viLabels.forEach { (key, expected) -> assertEquals(expected, formatDrainReasonLabel(key, vi = true)) }
        assertEquals("custom stage", formatDrainReasonLabel("custom_\u0007stage", vi = false))

        val prev = HostReloadStatus(draining = true, version = "modex-host 0.1.0-dev.90")
        val cancelled = mergeHostReloadStatus(prev, HostReloadStatus(draining = false, version = ""))
        assertEquals("modex-host 0.1.0-dev.90", cancelled.version)
    }
}
