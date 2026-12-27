package dev.modex

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONArray
import org.json.JSONObject

internal const val MAX_PROMPT_SNIPPETS = 64
internal const val MAX_SNIPPET_BODY_CHARS = 8_000

internal data class PromptSnippet(
    val name: String,
    val title: String = "",
    val body: String,
    val tags: List<String> = emptyList(),
    val updatedAtMs: Long = 0L,
    val pinned: Boolean = false,
)

private val snippetVariableRegex = Regex("""\{\{\s*(branch|workspace|agent)\s*\}\}""")

internal fun expandPromptSnippet(
    body: String,
    branch: String = "",
    workspace: String = "",
    agent: String = "",
): String {
    if (!body.contains("{{")) return body
    val values = mapOf(
        "branch" to branch.trim(),
        "workspace" to workspace.trim(),
        "agent" to agent.trim(),
    )
    return snippetVariableRegex.replace(body) { match ->
        val replacement = values[match.groupValues[1]].orEmpty()
        replacement.ifEmpty { match.value }
    }
}

internal fun sortPromptSnippets(snippets: List<PromptSnippet>): List<PromptSnippet> {
    if (snippets.size <= 1) return snippets
    val pinned = snippets.filter { it.pinned }
    val unpinned = snippets.filterNot { it.pinned }
    return pinned + unpinned
}

internal fun togglePromptSnippetPin(snippets: List<PromptSnippet>, name: String): List<PromptSnippet> {
    val key = normalizeSnippetName(name)
    if (key.isEmpty() || snippets.none { it.name == key }) return snippets
    val updated = snippets.map { if (it.name == key) it.copy(pinned = !it.pinned) else it }
    return sortPromptSnippets(updated)
}

internal fun movePromptSnippet(snippets: List<PromptSnippet>, name: String, delta: Int): List<PromptSnippet> {
    val key = normalizeSnippetName(name)
    if (key.isEmpty() || delta == 0) return snippets
    val target = snippets.firstOrNull { it.name == key } ?: return snippets
    val pinned = snippets.filter { it.pinned }.toMutableList()
    val unpinned = snippets.filterNot { it.pinned }.toMutableList()
    val group = if (target.pinned) pinned else unpinned
    val idx = group.indexOfFirst { it.name == key }
    if (idx < 0) return snippets
    val nextIdx = (idx + delta).coerceIn(0, group.lastIndex)
    if (nextIdx == idx) return snippets
    val item = group.removeAt(idx)
    group.add(nextIdx, item)
    return pinned + unpinned
}

internal fun normalizeSnippetName(raw: String): String {
    val cleaned = raw.trim()
        .removePrefix("/")
        .lowercase()
        .replace(Regex("[\\s/\\\\]+"), "-")
        .replace(Regex("[^a-z0-9._-]"), "")
        .replace(Regex("-+"), "-")
        .trim('.', '-', '_')
    return cleaned.take(48).trimEnd('.', '-', '_')
}

internal fun normalizeSnippetTags(raw: String): List<String> {
    if (raw.isBlank()) return emptyList()
    val out = LinkedHashSet<String>()
    raw.split(Regex("[,\\s]+")).forEach { token ->
        val clean = token.trim().removePrefix("#").lowercase()
            .replace(Regex("[^a-z0-9._-]"), "")
            .take(24)
        if (clean.isNotEmpty()) out.add(clean)
        if (out.size >= 8) return out.toList()
    }
    return out.toList()
}

internal fun filterPromptSnippets(snippets: List<PromptSnippet>, query: String): List<PromptSnippet> {
    val needle = query.trim().lowercase()
    if (needle.isEmpty()) return snippets
    return snippets.filter { item ->
        item.name.contains(needle, ignoreCase = true) ||
            item.title.contains(needle, ignoreCase = true) ||
            item.body.contains(needle, ignoreCase = true) ||
            item.tags.any { it.contains(needle, ignoreCase = true) }
    }
}

internal fun serializePromptSnippets(snippets: List<PromptSnippet>): String {
    val arr = JSONArray()
    snippets.take(MAX_PROMPT_SNIPPETS).forEach { s ->
        arr.put(
            JSONObject()
                .put("name", s.name)
                .put("title", s.title)
                .put("body", s.body)
                .put("tags", JSONArray(s.tags))
                .put("updated_at_ms", s.updatedAtMs)
                .put("pinned", s.pinned),
        )
    }
    return arr.toString()
}

internal fun parsePromptSnippets(raw: String?): List<PromptSnippet> {
    if (raw.isNullOrBlank()) return emptyList()
    return runCatching {
        val arr = JSONArray(raw)
        val out = mutableListOf<PromptSnippet>()
        val seen = HashSet<String>()
        for (i in 0 until arr.length()) {
            val obj = arr.optJSONObject(i) ?: continue
            val name = normalizeSnippetName(obj.optString("name"))
            val body = obj.optString("body").take(MAX_SNIPPET_BODY_CHARS)
            if (name.isEmpty() || body.isBlank() || !seen.add(name)) continue
            val tagsArr = obj.optJSONArray("tags")
            val tags = buildList {
                if (tagsArr != null) {
                    for (j in 0 until tagsArr.length()) {
                        val tag = tagsArr.optString(j).trim().lowercase()
                        if (tag.isNotEmpty()) add(tag)
                        if (size >= 8) break
                    }
                }
            }
            out += PromptSnippet(
                name = name,
                title = obj.optString("title").trim().take(80),
                body = body,
                tags = tags,
                updatedAtMs = obj.optLong("updated_at_ms", 0L),
                pinned = obj.optBoolean("pinned", false),
            )
            if (out.size >= MAX_PROMPT_SNIPPETS) break
        }
        out
    }.getOrDefault(emptyList())
}

internal fun insertSnippetIntoDraft(draft: String, snippetBody: String): String {
    val body = snippetBody.trimEnd()
    if (body.isEmpty()) return draft
    return if (draft.isBlank()) body else "${draft.trimEnd()}\n\n$body"
}

internal class PromptSnippetStore(context: Context) {
    private val prefs = context.getSharedPreferences("modex-prompt-snippets", Context.MODE_PRIVATE)
    var snippets by mutableStateOf(load()); private set

    private fun load(): List<PromptSnippet> = sortPromptSnippets(parsePromptSnippets(prefs.getString("items", null)))

    private fun persist(next: List<PromptSnippet>) {
        snippets = next
        prefs.edit().putString("items", serializePromptSnippets(next)).apply()
    }

    fun upsert(
        rawName: String,
        rawTitle: String,
        rawBody: String,
        rawTags: String = "",
        nowMs: Long = System.currentTimeMillis(),
    ): Result<PromptSnippet> = runCatching {
        val name = normalizeSnippetName(rawName)
        require(name.isNotEmpty()) {
            trNow("Enter a valid snippet slug (letters, digits, dashes)", "Nhập tên định danh hợp lệ (chữ, số, gạch nối)", ModexI18n.current())
        }
        val body = rawBody.trim().take(MAX_SNIPPET_BODY_CHARS)
        require(body.isNotEmpty()) {
            trNow("Snippet prompt body cannot be empty", "Nội dung mẫu prompt không được để trống", ModexI18n.current())
        }
        val existingPinned = snippets.firstOrNull { it.name == name }?.pinned ?: false
        val item = PromptSnippet(
            name = name,
            title = rawTitle.trim().take(80),
            body = body,
            tags = normalizeSnippetTags(rawTags),
            updatedAtMs = nowMs,
            pinned = existingPinned,
        )
        val combined = sortPromptSnippets(listOf(item) + snippets.filterNot { it.name == name })
        val next = if (combined.size <= MAX_PROMPT_SNIPPETS) {
            combined
        } else {
            // Preserve all pinned snippets first; evict oldest unpinned entries beyond cap.
            val pinned = combined.filter { it.pinned }
            val unpinned = combined.filterNot { it.pinned }
            if (pinned.size >= MAX_PROMPT_SNIPPETS) {
                pinned.take(MAX_PROMPT_SNIPPETS)
            } else {
                pinned + unpinned.take(MAX_PROMPT_SNIPPETS - pinned.size)
            }
        }
        persist(next)
        item
    }

    fun togglePin(name: String): Boolean {
        val next = togglePromptSnippetPin(snippets, name)
        if (next == snippets) return false
        persist(next)
        return true
    }

    fun move(name: String, delta: Int): Boolean {
        val next = movePromptSnippet(snippets, name, delta)
        if (next == snippets) return false
        persist(next)
        return true
    }

    fun delete(name: String): Boolean {
        val key = normalizeSnippetName(name)
        val next = snippets.filterNot { it.name == key }
        if (next.size == snippets.size) return false
        persist(next)
        return true
    }
}
