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
)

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
                .put("updated_at_ms", s.updatedAtMs),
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

    private fun load(): List<PromptSnippet> = parsePromptSnippets(prefs.getString("items", null))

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
        val item = PromptSnippet(
            name = name,
            title = rawTitle.trim().take(80),
            body = body,
            tags = normalizeSnippetTags(rawTags),
            updatedAtMs = nowMs,
        )
        val next = (listOf(item) + snippets.filterNot { it.name == name }).take(MAX_PROMPT_SNIPPETS)
        persist(next)
        item
    }

    fun delete(name: String): Boolean {
        val key = normalizeSnippetName(name)
        val next = snippets.filterNot { it.name == key }
        if (next.size == snippets.size) return false
        persist(next)
        return true
    }
}
