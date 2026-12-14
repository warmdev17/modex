package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import java.time.Instant

internal data class CheckpointItem(
    val id: String,
    val threadId: String = "",
    val runtime: String = "",
    val workspace: String = "",
    val kind: String = "before_turn",
    val createdAtMs: Long = 0L,
    val summary: String = "",
    val skippedLargeFiles: Int = 0,
) {
    val isInitial: Boolean get() = kind == "initial"
    val isBeforeTurn: Boolean get() = kind == "before_turn"
    val isAfterTurn: Boolean get() = kind == "after_turn"
    val isSafetyBackup: Boolean get() = kind == "pre_restore"
    val displayTitle: String
        get() = localizedTitle(ResolvedLanguage.EN)

    fun localizedTitle(lang: ResolvedLanguage = ModexI18n.current()): String =
        summary.ifBlank {
            when {
                isSafetyBackup -> trNow("Safety backup before restore", "Bản sao lưu trước khi khôi phục", lang)
                isInitial -> trNow("Initial workspace state", "Trạng thái ban đầu", lang)
                isAfterTurn -> trNow("Workspace updated", "Đã cập nhật workspace", lang)
                else -> trNow("Unsaved workspace state", "Trạng thái chưa lưu", lang)
            }
        }
}

internal data class CheckpointDisplayMeta(
    val title: String,
    val roleLabel: String = "",
)

private val ORCH_SUFFIX_IMPL_REGEX = Regex("^(.*)\\s+·\\s+Implementer\\s+R(\\d+)$")
private val ORCH_LEGACY_IMPL_REGEX = Regex("^Implementer\\s+R(\\d+)(?:\\s+·\\s+.+)?$")
private val ORCH_LEGACY_DEPLOY_REGEX = Regex("^Deployer(?:\\s+·\\s+.+)?$")

internal fun resolveCheckpointDisplayMeta(
    item: CheckpointItem,
    lang: ResolvedLanguage = ModexI18n.current(),
): CheckpointDisplayMeta {
    val trimmed = item.summary.trim()
    if (!item.threadId.startsWith("orch:") || item.isInitial || item.isSafetyBackup || trimmed.isBlank()) {
        return CheckpointDisplayMeta(title = item.localizedTitle(lang))
    }
    ORCH_LEGACY_IMPL_REGEX.matchEntire(trimmed)?.let { match ->
        val round = match.groupValues[1].toIntOrNull()?.coerceAtLeast(1) ?: 1
        return CheckpointDisplayMeta(title = trNow("Implementer R$round", "Thực thi R$round", lang))
    }
    if (ORCH_LEGACY_DEPLOY_REGEX.matches(trimmed)) {
        return CheckpointDisplayMeta(title = trNow("Deployer", "Triển khai", lang))
    }
    ORCH_SUFFIX_IMPL_REGEX.matchEntire(trimmed)?.let { match ->
        val goal = match.groupValues[1].trim()
        val round = match.groupValues[2].toIntOrNull()?.coerceAtLeast(1) ?: 1
        if (goal.isNotEmpty()) {
            return CheckpointDisplayMeta(
                title = goal,
                roleLabel = trNow("Implementer R$round", "Thực thi R$round", lang),
            )
        }
    }
    if (trimmed.endsWith(" · Deployer")) {
        val goal = trimmed.removeSuffix(" · Deployer").trim()
        if (goal.isNotEmpty()) {
            return CheckpointDisplayMeta(
                title = goal,
                roleLabel = trNow("Deployer", "Triển khai", lang),
            )
        }
    }
    return CheckpointDisplayMeta(title = item.localizedTitle(lang))
}

internal fun shouldUpdateCurrentCheckpointOnCreate(item: CheckpointItem): Boolean =
    item.isAfterTurn || item.isInitial || item.isBeforeTurn

internal data class CheckpointListSyncResult(
    val items: List<CheckpointItem>,
    val currentCheckpointId: String,
    val listRevision: Long,
)

internal fun applyCheckpointCreatedToState(
    items: List<CheckpointItem>,
    currentCheckpointId: String,
    listRevision: Long,
    created: CheckpointItem,
): CheckpointListSyncResult = CheckpointListSyncResult(
    items = prependCheckpoint(items, created),
    currentCheckpointId = if (shouldUpdateCurrentCheckpointOnCreate(created)) created.id else currentCheckpointId,
    listRevision = listRevision + 1L,
)

internal fun applyCheckpointRestoredToState(
    items: List<CheckpointItem>,
    currentCheckpointId: String,
    listRevision: Long,
    restoredId: String,
    safetyCheckpoint: CheckpointItem?,
): CheckpointListSyncResult {
    val updatedItems = safetyCheckpoint?.let { prependCheckpoint(items, it) } ?: items
    return CheckpointListSyncResult(
        items = updatedItems,
        currentCheckpointId = restoredId.trim().ifBlank { currentCheckpointId },
        listRevision = listRevision + 1L,
    )
}

internal fun shouldApplyCheckpointListResponse(
    connected: Boolean,
    requestThread: String,
    selectedThread: String,
    requestGeneration: Long,
    currentGeneration: Long,
    requestRevision: Long,
    currentListRevision: Long,
): Boolean = connected &&
    requestThread == selectedThread &&
    requestGeneration == currentGeneration &&
    requestRevision == currentListRevision

internal data class CheckpointsListResult(
    val items: List<CheckpointItem>,
    val unsupportedReason: String,
    val currentCheckpointId: String = "",
)

internal data class CheckpointDiffEntry(
    val path: String,
    val status: String, // "added" | "modified" | "deleted"
)

internal data class CheckpointPreview(
    val checkpointId: String,
    val filesAdded: Int,
    val filesModified: Int,
    val filesDeleted: Int,
    val paths: List<CheckpointDiffEntry>,
    val truncated: Boolean = false,
    val conflictPath: String = "",
    val busy: Boolean = false,
    val busyReason: String = "",
) {
    val totalChanges: Int get() = filesAdded + filesModified + filesDeleted
    val canRestore: Boolean get() = totalChanges > 0 && !busy && conflictPath.isBlank()
}

internal data class RestoredBanner(
    val restoredId: String,
    val restoredTitle: String,
    val safetyCheckpointId: String = "",
    val filesAdded: Int = 0,
    val filesModified: Int = 0,
    val filesDeleted: Int = 0,
    val restoredAtMs: Long = 0L,
)

internal data class CheckpointRestoreOutcome(
    val restoredId: String,
    val safetyCheckpoint: CheckpointItem?,
    val undoCheckpointId: String = "",
    val filesAdded: Int,
    val filesModified: Int,
    val filesDeleted: Int,
)

private fun parseIsoTimeMs(raw: String): Long {
    if (raw.isBlank()) return 0L
    return runCatching { Instant.parse(raw).toEpochMilli() }.getOrDefault(0L)
}

internal fun readCheckpointItem(obj: JSONObject?): CheckpointItem? {
    if (obj == null) return null
    val id = obj.optCleanString("id")
    if (id.isBlank()) return null
    val createdAtMs = when {
        !obj.isNull("created_at") -> {
            val raw = obj.opt("created_at")
            when (raw) {
                is Number -> raw.toLong().coerceAtLeast(0L)
                is String -> parseIsoTimeMs(raw)
                else -> 0L
            }
        }
        else -> 0L
    }
    return CheckpointItem(
        id = id,
        threadId = obj.optCleanString("thread_id"),
        runtime = obj.optCleanString("runtime"),
        workspace = obj.optCleanString("workspace"),
        kind = obj.optCleanString("kind").ifBlank { "before_turn" },
        createdAtMs = createdAtMs,
        summary = obj.optCleanString("summary"),
        skippedLargeFiles = obj.optInt("skipped_large_files", 0).coerceAtLeast(0),
    )
}

internal fun readCheckpointsList(result: JSONObject): CheckpointsListResult {
    val unsupportedReason = result.optCleanString("unsupported_reason")
    val currentCheckpointId = result.optCleanString("current_checkpoint_id")
    val array = result.optJSONArray("data") ?: JSONArray()
    val items = (0 until minOf(array.length(), 50)).mapNotNull { i ->
        readCheckpointItem(array.optJSONObject(i))
    }
    return CheckpointsListResult(
        items = items,
        unsupportedReason = unsupportedReason,
        currentCheckpointId = currentCheckpointId,
    )
}

internal fun readCheckpointPreview(result: JSONObject): CheckpointPreview? {
    val id = result.optCleanString("checkpoint_id")
    if (id.isBlank()) return null
    val rawPaths = result.optJSONArray("paths") ?: JSONArray()
    val paths = (0 until minOf(rawPaths.length(), 100)).mapNotNull { i ->
        val row = rawPaths.optJSONObject(i) ?: return@mapNotNull null
        val path = row.optCleanString("path")
        val status = row.optCleanString("status")
        if (path.isBlank() || status !in setOf("added", "modified", "deleted")) return@mapNotNull null
        CheckpointDiffEntry(path = path, status = status)
    }
    return CheckpointPreview(
        checkpointId = id,
        filesAdded = result.optInt("files_added", 0).coerceAtLeast(0),
        filesModified = result.optInt("files_modified", 0).coerceAtLeast(0),
        filesDeleted = result.optInt("files_deleted", 0).coerceAtLeast(0),
        paths = paths,
        truncated = result.optBoolean("truncated", false),
        conflictPath = result.optCleanString("conflict_path"),
        busy = result.optBoolean("busy", false),
        busyReason = result.optCleanString("busy_reason"),
    )
}

internal fun readCheckpointRestoreOutcome(result: JSONObject): CheckpointRestoreOutcome? {
    val id = result.optCleanString("restored_id")
    if (id.isBlank()) return null
    val safety = readCheckpointItem(result.optJSONObject("safety_checkpoint"))
    val undoId = result.optCleanString("undo_checkpoint_id").ifBlank { safety?.id.orEmpty() }
    return CheckpointRestoreOutcome(
        restoredId = id,
        safetyCheckpoint = safety,
        undoCheckpointId = undoId,
        filesAdded = result.optInt("files_added", 0).coerceAtLeast(0),
        filesModified = result.optInt("files_modified", 0).coerceAtLeast(0),
        filesDeleted = result.optInt("files_deleted", 0).coerceAtLeast(0),
    )
}

internal fun prependCheckpoint(existing: List<CheckpointItem>, added: CheckpointItem, maxItems: Int = 50): List<CheckpointItem> =
    (listOf(added) + existing.filterNot { it.id == added.id }).take(maxItems)

internal fun formatCheckpointCounts(
    added: Int,
    modified: Int,
    deleted: Int,
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    val parts = buildList {
        if (added > 0) add(trNow("+$added restored", "+$added khôi phục", lang))
        if (modified > 0) add(trNow("~$modified reverted", "~$modified hoàn tác", lang))
        if (deleted > 0) add(trNow("-$deleted removed", "-$deleted đã xóa", lang))
    }
    return if (parts.isEmpty()) trNow("No file changes", "Không có tệp thay đổi", lang) else parts.joinToString(" · ")
}

internal fun formatCheckpointRelativeTime(
    createdAtMs: Long,
    nowMs: Long = System.currentTimeMillis(),
    lang: ResolvedLanguage = ModexI18n.current(),
): String {
    if (createdAtMs <= 0L) return ""
    val diffSec = ((nowMs - createdAtMs).coerceAtLeast(0L)) / 1000L
    return when {
        diffSec < 45 -> trNow("Just now", "Vừa xong", lang)
        diffSec < 3600 -> trNow("${diffSec / 60}m ago", "${diffSec / 60} phút trước", lang)
        diffSec < 86400 -> trNow("${diffSec / 3600}h ago", "${diffSec / 3600} giờ trước", lang)
        else -> trNow("${diffSec / 86400}d ago", "${diffSec / 86400} ngày trước", lang)
    }
}

internal fun explainCheckpointError(raw: String, restoring: Boolean): String {
    if (isHostDrainingError(raw)) {
        return explainHostRejection(if (restoring) "checkpoints/restore" else "checkpoints/list", raw)
    }
    val lower = raw.lowercase()
    return when {
        "standalone_workspace" in lower || "project workspaces" in lower ->
            "Checkpoints are only available for project workspaces, not standalone chats."
        "worktree_cleaned" in lower ->
            "Isolated worktree has been cleaned up."
        "workspace_busy" in lower ->
            "Wait for the active turn in this workspace to finish before restoring."
        "large_file_conflict" in lower ->
            "Cannot safely overwrite a file larger than 10 MiB without backup. Move or remove the large file first."
        "not found" in lower ->
            "This checkpoint is no longer available. Refresh the list."
        "subagent" in lower ->
            "Checkpoints are not supported for read-only subagent sessions."
        restoring ->
            "Restore could not be completed. Refresh checkpoints and check workspace state before retrying."
        else ->
            "Checkpoints are unavailable. Check the connection and update modex-host if needed."
    }
}
