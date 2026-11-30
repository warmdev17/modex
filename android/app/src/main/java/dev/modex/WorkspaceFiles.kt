package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONArray
import org.json.JSONObject

internal data class WorkspaceFile(
    val path: String,
    val relative: String,
    val size: Long = 0L,
)

internal fun readWorkspaceFiles(result: JSONObject): List<WorkspaceFile> {
    val rows = result.optJSONArray("files") ?: JSONArray()
    return (0 until minOf(rows.length(), 100)).mapNotNull { idx ->
        val item = rows.optJSONObject(idx) ?: return@mapNotNull null
        val path = item.optString("path")
        val relative = item.optString("relative").ifBlank { attachmentName(path) }
        if (path.isBlank() || relative.isBlank()) null
        else WorkspaceFile(path = path, relative = relative, size = item.optLong("size", 0L).coerceAtLeast(0L))
    }
}

internal fun insertWorkspaceFileMention(text: String, query: ReferenceQuery, relativePath: String): Pair<String, Int> {
    val space = if (query.end < text.length && text[query.end].isWhitespace()) "" else " "
    val replacement = "@$relativePath$space"
    val cursor = query.start + replacement.length + if (space.isEmpty()) 1 else 0
    return text.replaceRange(query.start, query.end, replacement) to cursor
}

internal fun formatCompactFileSize(bytes: Long): String = when {
    bytes < 0 -> ""
    bytes < 1024 -> "${bytes} B"
    bytes < 1024 * 1024 -> "${bytes / 1024} KiB"
    else -> String.format(java.util.Locale.US, "%.1f MiB", bytes / (1024.0 * 1024.0))
}

internal class WorkspaceFilesState {
    var files by mutableStateOf(emptyList<WorkspaceFile>()); private set
    var loading by mutableStateOf(false); private set
    var status by mutableStateOf(""); private set
    var truncated by mutableStateOf(false); private set
    private var activeId: Long? = null
    private var activeWorkspace: String = ""

    fun begin(id: Long, workspace: String) {
        if (workspace != activeWorkspace) {
            files = emptyList()
            truncated = false
        }
        activeId = id
        activeWorkspace = workspace
        loading = true
        status = ""
    }

    fun accept(id: Long, workspace: String, result: JSONObject): Boolean {
        if (activeId != id || activeWorkspace != workspace) return false
        loading = false
        return try {
            files = readWorkspaceFiles(result)
            truncated = result.optBoolean("truncated", false)
            status = ""
            true
        } catch (_: Exception) {
            status = "Workspace files could not be loaded."
            false
        }
    }

    fun fail(id: Long, workspace: String, message: String = "Workspace files unavailable.") {
        if (activeId != id || activeWorkspace != workspace) return
        loading = false
        status = message
    }

    fun clear() {
        activeId = null
        activeWorkspace = ""
        files = emptyList()
        loading = false
        status = ""
        truncated = false
    }
}
