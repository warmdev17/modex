package dev.modex

import androidx.core.content.edit

import android.content.Context
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.time.Instant
import java.time.OffsetDateTime
import java.util.Locale
import org.json.JSONArray
import org.json.JSONObject

internal const val MAX_PROMPT_SNIPPETS = 200
internal const val MAX_SNIPPET_BODY_CHARS = 32_000
internal const val MAX_SNIPPET_DESCRIPTION_CHARS = 200

internal data class PromptSnippet(
    val name: String,
    val title: String = "",
    val body: String,
    val tags: List<String> = emptyList(),
    val updatedAtMs: Long = 0L,
    val pinned: Boolean = false,
    val description: String = "",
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
    return cleaned.take(64).trimEnd('.', '-', '_')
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
    val needle = query.trim().lowercase(Locale.ROOT)
    if (needle.isEmpty()) return snippets
    return snippets.filter { item ->
        item.name.contains(needle, ignoreCase = true) ||
            item.title.contains(needle, ignoreCase = true) ||
            item.description.contains(needle, ignoreCase = true) ||
            item.body.contains(needle, ignoreCase = true) ||
            item.tags.any { it.contains(needle, ignoreCase = true) }
    }
}

internal fun isHostSnippetsUnsupportedError(detail: String): Boolean {
    val clean = detail.trim().lowercase(Locale.ROOT)
    if (clean.isEmpty()) return false
    return clean.contains("unsupported modex command") ||
        clean.contains("unsupported snippet") ||
        clean.contains("unknown method") ||
        clean.contains("method not found")
}

private fun parseSnippetUpdatedAtMs(obj: JSONObject): Long {
    val raw = (obj.opt("updated_at") as? String)?.trim().orEmpty()
    if (raw.isNotEmpty()) {
        val parsed = runCatching { Instant.parse(raw).toEpochMilli() }
            .getOrElse {
                runCatching { OffsetDateTime.parse(raw).toInstant().toEpochMilli() }.getOrDefault(0L)
            }
        if (parsed > 0L) return parsed
    }
    return obj.optLong("updated_at_ms", 0L).coerceAtLeast(0L)
}

internal fun parseHostSnippetsResponse(result: JSONObject): List<PromptSnippet> {
    val arr = result.optJSONArray("snippets") ?: return emptyList()
    val out = mutableListOf<PromptSnippet>()
    val seen = HashSet<String>()
    for (i in 0 until arr.length()) {
        val obj = arr.optJSONObject(i) ?: continue
        val rawName = obj.opt("name") as? String ?: continue
        val rawBody = obj.opt("body") as? String ?: continue
        val name = normalizeSnippetName(rawName)
        val body = rawBody.take(MAX_SNIPPET_BODY_CHARS)
        if (name.isEmpty() || body.isBlank() || !seen.add(name)) continue
        val title = (obj.opt("title") as? String)?.trim()?.take(80).orEmpty()
        val description = (obj.opt("description") as? String)?.trim()?.take(MAX_SNIPPET_DESCRIPTION_CHARS).orEmpty()
        val tagsArr = obj.optJSONArray("tags")
        val tags = buildList {
            if (tagsArr != null) {
                val seenTags = HashSet<String>()
                for (j in 0 until tagsArr.length()) {
                    val rawTag = tagsArr.opt(j) as? String ?: continue
                    val tag = rawTag.trim().removePrefix("#").lowercase(Locale.ROOT)
                        .replace(Regex("[^a-z0-9._-]"), "")
                        .take(24)
                    if (tag.isNotEmpty() && seenTags.add(tag)) add(tag)
                    if (size >= 8) break
                }
            }
        }
        out += PromptSnippet(
            name = name,
            title = title,
            body = body,
            tags = tags,
            updatedAtMs = parseSnippetUpdatedAtMs(obj),
            pinned = false,
            description = description,
        )
        if (out.size >= MAX_PROMPT_SNIPPETS) break
    }
    return out
}

internal fun mergeHostSnippetsWithLocal(
    hostSnippets: List<PromptSnippet>,
    localSnippets: List<PromptSnippet>,
): List<PromptSnippet> {
    if (hostSnippets.isEmpty()) return capPromptSnippets(sortPromptSnippets(localSnippets))
    val hostByName = LinkedHashMap<String, PromptSnippet>(hostSnippets.size)
    for (item in hostSnippets) {
        val key = normalizeSnippetName(item.name)
        if (key.isEmpty() || item.body.isBlank() || key in hostByName) continue
        hostByName[key] = item.copy(name = key)
    }
    val merged = mutableListOf<PromptSnippet>()
    val emitted = HashSet<String>()
    for (local in localSnippets) {
        val key = normalizeSnippetName(local.name)
        if (key.isEmpty() || !emitted.add(key)) continue
        val hostItem = hostByName.remove(key)
        if (hostItem == null) {
            merged += local
        } else if (hostItem.updatedAtMs >= local.updatedAtMs || local.updatedAtMs == 0L) {
            merged += hostItem.copy(pinned = local.pinned)
        } else {
            merged += local
        }
    }
    for (remaining in hostByName.values) {
        if (emitted.add(remaining.name)) {
            merged += remaining.copy(pinned = false)
        }
    }
    return capPromptSnippets(sortPromptSnippets(merged))
}

private fun capPromptSnippets(snippets: List<PromptSnippet>): List<PromptSnippet> {
    if (snippets.size <= MAX_PROMPT_SNIPPETS) return snippets
    val pinned = snippets.filter { it.pinned }
    val unpinned = snippets.filterNot { it.pinned }
    return if (pinned.size >= MAX_PROMPT_SNIPPETS) {
        pinned.take(MAX_PROMPT_SNIPPETS)
    } else {
        pinned + unpinned.take(MAX_PROMPT_SNIPPETS - pinned.size)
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
                .put("pinned", s.pinned)
                .apply {
                    if (s.description.isNotEmpty()) put("description", s.description)
                },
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
                        val tag = tagsArr.optString(j).trim().lowercase(Locale.ROOT)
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
                description = obj.optString("description").trim().take(MAX_SNIPPET_DESCRIPTION_CHARS),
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
        prefs.edit { putString("items", serializePromptSnippets(next)) }
    }

    fun replaceAll(next: List<PromptSnippet>) {
        persist(capPromptSnippets(sortPromptSnippets(next)))
    }

    fun upsert(
        rawName: String,
        rawTitle: String,
        rawBody: String,
        rawTags: String = "",
        nowMs: Long = System.currentTimeMillis(),
        rawDescription: String? = null,
    ): Result<PromptSnippet> = runCatching {
        val name = normalizeSnippetName(rawName)
        require(name.isNotEmpty()) {
            trNow("Enter a valid snippet slug (letters, digits, dashes)", "Nhập tên định danh hợp lệ (chữ, số, gạch nối)", ModexI18n.current())
        }
        val body = rawBody.trim().take(MAX_SNIPPET_BODY_CHARS)
        require(body.isNotEmpty()) {
            trNow("Snippet prompt body cannot be empty", "Nội dung mẫu prompt không được để trống", ModexI18n.current())
        }
        val existing = snippets.firstOrNull { it.name == name }
        val description = rawDescription?.trim()?.take(MAX_SNIPPET_DESCRIPTION_CHARS)
            ?: existing?.description.orEmpty()
        val item = PromptSnippet(
            name = name,
            title = rawTitle.trim().take(80),
            body = body,
            tags = normalizeSnippetTags(rawTags),
            updatedAtMs = nowMs,
            pinned = existing?.pinned ?: false,
            description = description,
        )
        val combined = sortPromptSnippets(listOf(item) + snippets.filterNot { it.name == name })
        val next = capPromptSnippets(combined)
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
