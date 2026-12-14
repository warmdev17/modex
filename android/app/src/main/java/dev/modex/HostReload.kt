package dev.modex

import org.json.JSONObject

internal enum class HostReloadAction(val flag: String) {
    STATUS("--reload-status"),
    START("--reload"),
    CANCEL("--cancel-reload"),
}

internal data class HostReloadStatus(
    val draining: Boolean = false,
    val committing: Boolean = false,
    val activeCount: Int = 0,
    val reasons: List<String> = emptyList(),
    val instance: String = "",
    val version: String = "",
    val lastError: String = "",
    val updatedAtMs: Long = 0L,
)

internal data class HostReloadUiState(
    val status: HostReloadStatus? = null,
    val loading: Boolean = false,
    val acting: Boolean = false,
    val unsupported: Boolean = false,
    val error: String = "",
    val notice: String = "",
)

internal data class HostReloadFailure(
    val unsupported: Boolean,
    val message: String,
)

internal fun isHostDrainingError(detail: String): Boolean =
    detail.contains("host_draining", ignoreCase = true)

internal fun parseHostReloadStatus(
    rawStdout: String,
    nowMs: Long = System.currentTimeMillis(),
): HostReloadStatus {
    val jsonLine = rawStdout
        .lineSequence()
        .map(String::trim)
        .filter { it.startsWith("{") && it.endsWith("}") }
        .lastOrNull()
        ?: throw IllegalArgumentException("Missing host reload status JSON")
    val obj = JSONObject(jsonLine)
    val rawReasons = obj.optJSONArray("reasons")
    val reasons = if (rawReasons == null) emptyList() else {
        (0 until minOf(rawReasons.length(), 16)).mapNotNull { idx ->
            rawReasons.optString(idx)
                .filterNot { it.isISOControl() }
                .trim()
                .takeIf { it.isNotEmpty() }
        }
    }
    return HostReloadStatus(
        draining = obj.optBoolean("draining", false),
        committing = obj.optBoolean("committing", false),
        activeCount = obj.optInt("active", 0).coerceAtLeast(0),
        reasons = reasons,
        instance = obj.optCleanString("instance"),
        version = obj.optCleanString("version"),
        lastError = obj.optCleanString("last_error"),
        updatedAtMs = nowMs,
    )
}

internal fun classifyHostReloadFailure(
    exitCode: Int,
    stderr: String,
    stdout: String,
): HostReloadFailure {
    val cleanErr = stderr.lineSequence()
        .map { it.filterNot(Char::isISOControl).trim() }
        .firstOrNull { it.isNotEmpty() }
        .orEmpty()
    val cleanOut = stdout.lineSequence()
        .map { it.filterNot(Char::isISOControl).trim() }
        .firstOrNull { it.isNotEmpty() }
        .orEmpty()
    val combined = listOf(stderr, stdout).joinToString("\n").trim()

    if (
        combined.contains("flag provided but not defined", ignoreCase = true) ||
        combined.contains("does not support zero-downtime reload", ignoreCase = true) ||
        combined.contains("host reload is unsupported", ignoreCase = true) ||
        combined.contains("unknown flag", ignoreCase = true)
    ) {
        return HostReloadFailure(
            unsupported = true,
            message = "This host does not support zero-downtime reload yet. Update modex-host and run a one-time modex service restart.",
        )
    }
    if (
        combined.contains("cannot cancel reload while committing", ignoreCase = true) ||
        combined.contains("reload already committing", ignoreCase = true)
    ) {
        return HostReloadFailure(
            unsupported = false,
            message = "Host reload is already committing replacement. Wait for Modex to reconnect.",
        )
    }
    if (
        combined.contains("supervisor is unavailable", ignoreCase = true) ||
        combined.contains("supervisor handshake failed", ignoreCase = true) ||
        combined.contains("connection refused", ignoreCase = true) ||
        combined.contains("cannot read supervisor endpoint", ignoreCase = true) ||
        combined.contains("no such file", ignoreCase = true)
    ) {
        return HostReloadFailure(
            unsupported = false,
            message = "Supervisor is restarting or unavailable. Wait a moment and refresh.",
        )
    }
    val detail = cleanErr.ifBlank { cleanOut }.take(180)
    val msg = detail.ifBlank { "Host reload command failed (exit $exitCode)." }
    return HostReloadFailure(unsupported = false, message = msg)
}

internal fun mergeHostReloadStatus(
    previous: HostReloadStatus?,
    incoming: HostReloadStatus,
): HostReloadStatus =
    if (incoming.version.isBlank() && !previous?.version.isNullOrBlank()) {
        incoming.copy(version = previous!!.version)
    } else {
        incoming
    }

internal fun shouldRetryWindowsPowerShellReload(
    exitCode: Int,
    stdout: String,
    stderr: String,
): Boolean {
    if (exitCode == 0 || stdout.isNotBlank()) return false
    val markers = listOf(
        "modex-host:",
        "flag provided",
        "unknown flag",
        "supervisor",
        "cannot cancel reload",
        "reload already committing",
        "zero-downtime reload",
        "state-dir",
    )
    return markers.none { stderr.contains(it, ignoreCase = true) }
}

internal fun chooseWindowsReloadResult(
    first: RemoteExecResult,
    retry: RemoteExecResult,
): RemoteExecResult {
    val cmdSyntaxError = retry.stderr.contains("was unexpected at this time", ignoreCase = true) ||
        retry.stderr.contains("not recognized as an internal or external command", ignoreCase = true)
    return if (retry.exitCode != 0 && retry.stdout.isBlank() && first.stderr.isNotBlank() && cmdSyntaxError) {
        first
    } else {
        retry
    }
}

internal fun formatDrainReasonLabel(reason: String, vi: Boolean): String = when (reason.trim().lowercase()) {
    "active_turns" -> if (vi) "Lượt agent đang chạy" else "Active agent turn"
    "pending_decision" -> if (vi) "Đang chờ duyệt hoặc trả lời" else "Pending approval or question"
    "checkpoint_restore" -> if (vi) "Đang khôi phục checkpoint" else "Checkpoint restore in progress"
    "orchestrator_run" -> if (vi) "Luồng orchestrator đang chạy" else "Active orchestrator run"
    "native_cli_active" -> if (vi) "Phiên terminal desktop đang mở" else "Active desktop terminal session"
    "admission_in_flight" -> if (vi) "Đang tiếp nhận yêu cầu mới" else "Starting host request"
    else -> reason.filterNot { it.isISOControl() }.replace('_', ' ').trim().ifBlank {
        if (vi) "Tác vụ đang hoạt động" else "Active host operation"
    }
}
