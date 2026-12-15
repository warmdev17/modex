package dev.modex

import java.util.Locale
import kotlin.math.roundToInt
import org.json.JSONObject

internal data class HostAttachmentsStorage(
    val bytes: Long = 0L,
    val count: Int = 0,
    val inFlightCount: Int = 0,
    val stalePartialCount: Int = 0,
    val oldestAgeDays: Int = 0,
)

internal data class HostCheckpointsStorage(
    val available: Boolean = false,
    val bytes: Long = 0L,
    val checkpointCount: Int = 0,
    val workspaceCount: Int = 0,
    val orphanRepoCount: Int = 0,
    val orphanRepoBytes: Long = 0L,
    val missingWorkspaceCount: Int = 0,
    val missingWorkspaceBytes: Long = 0L,
) {
    val reclaimableOrphanAndMissingCount: Int get() = orphanRepoCount + missingWorkspaceCount
}

internal data class HostStorageStatus(
    val stateDir: String = "",
    val totalBytes: Long = 0L,
    val attachments: HostAttachmentsStorage = HostAttachmentsStorage(),
    val checkpoints: HostCheckpointsStorage = HostCheckpointsStorage(),
    val opencodeBytes: Long = 0L,
    val otherBytes: Long = 0L,
)

internal data class HostStorageCleanupOptions(
    val attachmentsMaxAgeDays: Int = 30, // -1 off, 0 all completed/stale, >0 days
    val pruneOrphanCheckpoints: Boolean = true,
    val checkpointsKeepPerWorkspace: Int = -1, // -1 all, >=0 keep cap
    val runCheckpointGC: Boolean = true,
) {
    fun hasAnyAction(): Boolean =
        attachmentsMaxAgeDays >= 0 || pruneOrphanCheckpoints || checkpointsKeepPerWorkspace >= 0 || runCheckpointGC
}

internal data class HostStorageCleanupResult(
    val dryRun: Boolean = true,
    val attachmentsRemoved: Int = 0,
    val attachmentsBytesFreed: Long = 0L,
    val attachmentsSkippedInFlight: Int = 0,
    val checkpointsRemoved: Int = 0,
    val orphanReposRemoved: Int = 0,
    val missingWorkspacesRemoved: Int = 0,
    val checkpointsBytesFreed: Long = 0L,
    val gcReposRun: Int = 0,
    val skippedBusyWorkspaces: Int = 0,
    val totalBytesFreed: Long = 0L,
    val gcNotesEstimated: Boolean = false,
    val after: HostStorageStatus? = null,
) {
    fun hasPreviewChanges(): Boolean =
        attachmentsRemoved > 0 ||
            checkpointsRemoved > 0 ||
            orphanReposRemoved > 0 ||
            missingWorkspacesRemoved > 0 ||
            totalBytesFreed > 0L ||
            gcNotesEstimated
}

internal data class HostStorageUiState(
    val status: HostStorageStatus? = null,
    val loading: Boolean = false,
    val previewing: Boolean = false,
    val cleaning: Boolean = false,
    val unsupported: Boolean = false,
    val preview: HostStorageCleanupResult? = null,
    val lastResult: HostStorageCleanupResult? = null,
    val error: String = "",
    val previewError: String = "",
)

internal fun isHostStorageUnsupportedError(detail: String): Boolean {
    val clean = detail.trim().lowercase(Locale.ROOT)
    if (clean.isEmpty()) return false
    return clean.contains("unsupported modex command") ||
        clean.contains("unsupported storage command") ||
        clean.contains("supervisor storage is unsupported") ||
        clean.contains("host state directory is unavailable")
}

internal fun canConfirmHostStorageCleanup(
    options: HostStorageCleanupOptions,
    state: HostStorageUiState,
): Boolean =
    options.hasAnyAction() &&
        !state.previewing &&
        !state.cleaning &&
        state.previewError.isBlank() &&
        state.preview != null &&
        state.preview.hasPreviewChanges()

internal class HostStorageStateController {
    private data class PendingRequest(
        val method: String,
        val generation: Long,
        val revision: Long,
        val dryRun: Boolean,
    )

    var state: HostStorageUiState = HostStorageUiState()
        private set

    private val pending = mutableMapOf<Long, PendingRequest>()
    private var generation = 0L
    private var statusRevision = 0L
    private var cleanupRevision = 0L

    fun reset() {
        generation++
        statusRevision++
        cleanupRevision++
        pending.clear()
        state = HostStorageUiState()
    }

    fun beginStatusRefresh(connected: Boolean, send: () -> Long?) {
        if (!connected || state.cleaning) return
        val rev = ++statusRevision
        val gen = generation
        state = state.copy(loading = true, error = "")
        val id = send()
        if (id != null) {
            pending[id] = PendingRequest("storage/status", gen, rev, dryRun = false)
        } else {
            state = state.copy(loading = false)
        }
    }

    fun beginPreview(
        options: HostStorageCleanupOptions,
        connected: Boolean,
        send: (JSONObject) -> Long?,
    ) {
        if (!options.hasAnyAction()) {
            clearPreview()
            return
        }
        if (!connected || state.unsupported) return
        val rev = ++cleanupRevision
        val gen = generation
        state = state.copy(preview = null, previewing = true, previewError = "")
        val id = send(buildHostStorageCleanupParams(options, dryRun = true))
        if (id != null) {
            pending[id] = PendingRequest("storage/cleanup", gen, rev, dryRun = true)
        } else {
            state = state.copy(preview = null, previewing = false)
        }
    }

    fun beginCleanup(
        options: HostStorageCleanupOptions,
        connected: Boolean,
        send: (JSONObject) -> Long?,
    ) {
        if (!connected || state.cleaning || state.unsupported || !options.hasAnyAction()) return
        val rev = ++cleanupRevision
        val gen = generation
        state = state.copy(cleaning = true, error = "", previewError = "", lastResult = null)
        val id = send(buildHostStorageCleanupParams(options, dryRun = false))
        if (id != null) {
            pending[id] = PendingRequest("storage/cleanup", gen, rev, dryRun = false)
        } else {
            state = state.copy(cleaning = false)
        }
    }

    fun clearPreview() {
        cleanupRevision++
        state = state.copy(preview = null, previewing = false, previewError = "")
    }

    /** Returns true when a live cleanup succeeded without an `after` snapshot so caller refreshes status. */
    fun onResponse(id: Long, method: String, connected: Boolean, frame: JSONObject): Boolean {
        val req = pending.remove(id)
        val stillLoading = pending.values.any {
            it.method == "storage/status" && it.generation == generation && it.revision == statusRevision
        }
        val stillPreviewing = pending.values.any {
            it.method == "storage/cleanup" && it.dryRun && it.generation == generation && it.revision == cleanupRevision
        }
        val stillCleaning = pending.values.any {
            it.method == "storage/cleanup" && !it.dryRun && it.generation == generation
        }
        if (req == null || !connected || req.generation != generation) {
            state = state.copy(
                loading = stillLoading,
                previewing = stillPreviewing,
                cleaning = stillCleaning,
            )
            return false
        }
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            if (isHostStorageUnsupportedError(errMsg)) {
                state = state.copy(
                    loading = stillLoading,
                    previewing = stillPreviewing,
                    cleaning = stillCleaning,
                    unsupported = true,
                    preview = null,
                    error = "",
                    previewError = "",
                )
                return false
            }
            val msg = explainHostStorageError(errMsg, cleanup = method == "storage/cleanup")
            state = when {
                method == "storage/status" && req.revision == statusRevision ->
                    state.copy(loading = stillLoading, error = msg)
                method == "storage/cleanup" && req.dryRun && req.revision == cleanupRevision ->
                    state.copy(preview = null, previewing = stillPreviewing, previewError = msg)
                method == "storage/cleanup" && !req.dryRun ->
                    state.copy(cleaning = stillCleaning, error = msg)
                else ->
                    state.copy(loading = stillLoading, previewing = stillPreviewing, cleaning = stillCleaning)
            }
            return false
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            val fallback = explainHostStorageError("", cleanup = method == "storage/cleanup")
            state = when {
                method == "storage/status" && req.revision == statusRevision ->
                    state.copy(loading = stillLoading, error = fallback)
                method == "storage/cleanup" && req.dryRun && req.revision == cleanupRevision ->
                    state.copy(preview = null, previewing = stillPreviewing, previewError = fallback)
                method == "storage/cleanup" && !req.dryRun ->
                    state.copy(cleaning = stillCleaning, error = fallback)
                else ->
                    state.copy(loading = stillLoading, previewing = stillPreviewing, cleaning = stillCleaning)
            }
            return false
        }
        return when {
            method == "storage/status" && req.revision == statusRevision -> {
                state = state.copy(
                    status = parseHostStorageStatus(result),
                    loading = stillLoading,
                    unsupported = false,
                    error = "",
                )
                false
            }
            method == "storage/cleanup" && req.dryRun && req.revision == cleanupRevision -> {
                state = state.copy(
                    preview = parseHostStorageCleanupResult(result),
                    previewing = stillPreviewing,
                    unsupported = false,
                    previewError = "",
                )
                false
            }
            method == "storage/cleanup" && !req.dryRun -> {
                val parsed = parseHostStorageCleanupResult(result)
                state = state.copy(
                    status = parsed.after ?: state.status,
                    cleaning = stillCleaning,
                    unsupported = false,
                    preview = null,
                    lastResult = parsed,
                    error = "",
                    previewError = "",
                )
                parsed.after == null
            }
            else -> {
                state = state.copy(
                    loading = stillLoading,
                    previewing = stillPreviewing,
                    cleaning = stillCleaning,
                )
                false
            }
        }
    }
}

internal fun parseHostStorageStatus(obj: JSONObject): HostStorageStatus {
    val attObj = obj.optJSONObject("attachments")
    val cpObj = obj.optJSONObject("checkpoints")
    val attachments = if (attObj != null) {
        HostAttachmentsStorage(
            bytes = attObj.optLong("bytes", 0L).coerceAtLeast(0L),
            count = attObj.optInt("count", 0).coerceAtLeast(0),
            inFlightCount = attObj.optInt("in_flight_count", 0).coerceAtLeast(0),
            stalePartialCount = attObj.optInt("stale_partial_count", 0).coerceAtLeast(0),
            oldestAgeDays = attObj.optInt("oldest_age_days", 0).coerceAtLeast(0),
        )
    } else {
        HostAttachmentsStorage()
    }
    val checkpoints = if (cpObj != null) {
        HostCheckpointsStorage(
            available = cpObj.optBoolean("available", false),
            bytes = cpObj.optLong("bytes", 0L).coerceAtLeast(0L),
            checkpointCount = cpObj.optInt("checkpoint_count", 0).coerceAtLeast(0),
            workspaceCount = cpObj.optInt("workspace_count", 0).coerceAtLeast(0),
            orphanRepoCount = cpObj.optInt("orphan_repo_count", 0).coerceAtLeast(0),
            orphanRepoBytes = cpObj.optLong("orphan_repo_bytes", 0L).coerceAtLeast(0L),
            missingWorkspaceCount = cpObj.optInt("missing_workspace_count", 0).coerceAtLeast(0),
            missingWorkspaceBytes = cpObj.optLong("missing_workspace_bytes", 0L).coerceAtLeast(0L),
        )
    } else {
        HostCheckpointsStorage()
    }
    return HostStorageStatus(
        stateDir = obj.optCleanString("state_dir"),
        totalBytes = obj.optLong("total_bytes", 0L).coerceAtLeast(0L),
        attachments = attachments,
        checkpoints = checkpoints,
        opencodeBytes = obj.optLong("opencode_bytes", 0L).coerceAtLeast(0L),
        otherBytes = obj.optLong("other_bytes", 0L).coerceAtLeast(0L),
    )
}

internal fun parseHostStorageCleanupResult(obj: JSONObject): HostStorageCleanupResult {
    val afterObj = obj.optJSONObject("after")
    return HostStorageCleanupResult(
        dryRun = obj.optBoolean("dry_run", true),
        attachmentsRemoved = obj.optInt("attachments_removed", 0).coerceAtLeast(0),
        attachmentsBytesFreed = obj.optLong("attachments_bytes_freed", 0L).coerceAtLeast(0L),
        attachmentsSkippedInFlight = obj.optInt("attachments_skipped_in_flight", 0).coerceAtLeast(0),
        checkpointsRemoved = obj.optInt("checkpoints_removed", 0).coerceAtLeast(0),
        orphanReposRemoved = obj.optInt("orphan_repos_removed", 0).coerceAtLeast(0),
        missingWorkspacesRemoved = obj.optInt("missing_workspaces_removed", 0).coerceAtLeast(0),
        checkpointsBytesFreed = obj.optLong("checkpoints_bytes_freed", 0L).coerceAtLeast(0L),
        gcReposRun = obj.optInt("gc_repos_run", 0).coerceAtLeast(0),
        skippedBusyWorkspaces = obj.optInt("skipped_busy_workspaces", 0).coerceAtLeast(0),
        totalBytesFreed = obj.optLong("total_bytes_freed", 0L).coerceAtLeast(0L),
        gcNotesEstimated = obj.optBoolean("gc_notes_estimated", false),
        after = afterObj?.let(::parseHostStorageStatus),
    )
}

internal fun buildHostStorageCleanupParams(
    options: HostStorageCleanupOptions,
    dryRun: Boolean,
): JSONObject = JSONObject()
    .put("dry_run", dryRun)
    .put("attachments_max_age_days", options.attachmentsMaxAgeDays.coerceIn(-1, 3650))
    .put("prune_orphan_checkpoints", options.pruneOrphanCheckpoints)
    .put("checkpoints_max_age_days", -1)
    .put("checkpoints_keep_per_workspace", options.checkpointsKeepPerWorkspace.coerceIn(-1, 1000))
    .put("run_checkpoint_gc", options.runCheckpointGC)

internal fun formatStorageBytes(bytes: Long): String {
    if (bytes <= 0L) return "0 B"
    val units = arrayOf("B", "KB", "MB", "GB", "TB")
    var value = bytes.toDouble()
    var idx = 0
    while (value >= 1024.0 && idx < units.lastIndex) {
        value /= 1024.0
        idx++
    }
    if (idx == 0) return "$bytes B"
    val rounded = (value * 10.0).roundToInt() / 10.0
    return String.format(Locale.US, "%.1f %s", rounded, units[idx])
}

internal fun explainHostStorageError(raw: String, cleanup: Boolean): String {
    val clean = raw.lineSequence()
        .map { it.filterNot(Char::isISOControl).trim() }
        .firstOrNull { it.isNotEmpty() }
        .orEmpty()
    if (clean.isBlank()) {
        return if (cleanup) "Could not clean host storage." else "Could not inspect host storage."
    }
    if (isHostDrainingError(clean)) {
        return "Host reload is draining. Wait for reconnect before cleaning storage."
    }
    return clean.take(180)
}
