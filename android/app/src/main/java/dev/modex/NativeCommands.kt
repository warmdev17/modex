package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject

internal data class NativeCommand(
    val name: String,
    val description: String,
    val kind: String = "command",
    val builtin: Boolean = false,
)

internal enum class SlashPickerMode { NONE, COMMANDS_ONLY, SKILLS_ONLY }

internal fun filterNativeCommands(
    commands: List<NativeCommand>,
    mode: SlashPickerMode,
    query: String,
): List<NativeCommand> = commands.filter { cmd ->
    val matchesKind = when (mode) {
        SlashPickerMode.SKILLS_ONLY -> cmd.kind == "skill"
        SlashPickerMode.COMMANDS_ONLY -> cmd.kind != "skill"
        SlashPickerMode.NONE -> false
    }
    matchesKind && (query.isBlank() || cmd.name.contains(query, true) || cmd.description.contains(query, true))
}

internal fun nativeCommandQuery(text: String, cursor: Int, selectionEnd: Int = cursor): String? {
    if (cursor != selectionEnd || cursor !in 1..text.length || !text.startsWith('/')) return null
    val token = text.substring(1, cursor)
    if (token.any { it.isWhitespace() || it.isISOControl() }) return null
    val end = text.indexOfFirst { it.isWhitespace() }.let { if (it < 0) text.length else it }
    if (cursor > end) return null
    return token
}

internal fun insertNativeCommand(text: String, name: String): String {
    val prefix = "/$name"
    if (!text.startsWith('/')) return "$prefix $text"
    val end = text.indexOfFirst { it.isWhitespace() }.let { if (it < 0) text.length else it }
    return prefix + if (end == text.length) " " else text.substring(end)
}

/** Spawns a clean leading `/` when launching Commands or Skills from the `+` sheet, replacing any existing `/token` while preserving draft text. */
internal fun spawnLeadingSlash(text: String): Pair<String, Int> {
    if (text.startsWith('/')) {
        val end = text.indexOfFirst { it.isWhitespace() }.let { if (it < 0) text.length else it }
        val tail = text.substring(end)
        return ("/$tail") to 1
    }
    if (text.isBlank()) return "/" to 1
    return "/ $text" to 1
}

internal class NativeCommandsState {
    var commands by mutableStateOf(emptyList<NativeCommand>()); private set
    var loading by mutableStateOf(false); private set
    var status by mutableStateOf(""); private set
    private data class Request(val id: Long, val thread: String, val workspace: String)
    private var active: Request? = null
    fun begin(id: Long, thread: String, workspace: String) {
        active = Request(id, thread, workspace)
        commands = emptyList(); loading = true; status = ""
    }
    fun accept(id: Long, thread: String, workspace: String, result: JSONObject): Boolean {
        if (active != Request(id, thread, workspace)) return false
        loading = false; commands = emptyList()
        return try {
            require(result.optString("thread_id") == thread)
            require(result.toString().toByteArray(Charsets.UTF_8).size <= 129 * 1024)
            if (!result.getBoolean("available")) {
                status = "Commands are not available for this chat. Refresh to try again."
                true
            } else {
                val rows = result.getJSONArray("commands")
                require(rows.length() <= 512)
                val values = (0 until rows.length()).map { index ->
                    val row = rows.getJSONObject(index)
                    require(row.opt("name") is String && row.opt("description") is String)
                    val name = row.getString("name"); val description = row.getString("description")
                    require(name.isNotBlank() && !name.startsWith('/') && name.toByteArray(Charsets.UTF_8).size <= 128 && name.none { it.isWhitespace() || it.isISOControl() })
                    require(description.toByteArray(Charsets.UTF_8).size <= 4096 && '\u0000' !in description)
                    val kind = row.optString("kind").takeIf { it == "skill" || it == "command" } ?: "command"
                    val builtin = row.optBoolean("builtin", false)
                    NativeCommand(name, description, kind, builtin)
                }
                require(values.distinctBy { it.name }.size == values.size)
                commands = values; status = ""; true
            }
        } catch (_: Exception) {
            status = "Commands could not be loaded. Refresh to try again."; false
        }
    }
    fun fail(id: Long, thread: String, workspace: String) {
        if (active != Request(id, thread, workspace)) return
        loading = false; commands = emptyList()
        status = "Commands could not be loaded. Refresh to try again."
    }
    fun clear() { active = null; commands = emptyList(); loading = false; status = "" }
}
