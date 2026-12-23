package dev.modex

import java.util.Locale
import org.json.JSONArray
import org.json.JSONObject

internal data class HostMcpServer(
    val id: String = "",
    val runtime: String = "",
    val name: String = "",
    val scope: String = "",
    val transport: String = "",
    val summary: String = "",
    val enabled: Boolean = true,
    val mutable: Boolean = false,
    val immutableReason: String = "",
    val source: String = "",
    val hasEnv: Boolean = false,
)

internal data class HostSkillItem(
    val id: String = "",
    val name: String = "",
    val dirName: String = "",
    val description: String = "",
    val scope: String = "",
    val scopes: List<String> = emptyList(),
    val enabled: Boolean = true,
    val mutable: Boolean = false,
    val immutableReason: String = "",
    val symlink: Boolean = false,
    val source: String = "",
)

internal fun HostSkillItem.effectiveScopes(): List<String> =
    if (scopes.isNotEmpty()) scopes else listOfNotNull(scope.takeIf { it.isNotBlank() })

internal data class HostExtensionsSnapshot(
    val workspace: String = "",
    val mcpServers: List<HostMcpServer> = emptyList(),
    val skills: List<HostSkillItem> = emptyList(),
    val warnings: List<String> = emptyList(),
)

internal data class HostExtensionsUiState(
    val snapshot: HostExtensionsSnapshot? = null,
    val loadedWorkspace: String = "",
    val loading: Boolean = false,
    val togglingIds: Set<String> = emptySet(),
    val unsupported: Boolean = false,
    val error: String = "",
    val notice: String = "",
)

internal fun isHostExtensionsUnsupportedError(detail: String): Boolean {
    val clean = detail.trim().lowercase(Locale.ROOT)
    if (clean.isEmpty()) return false
    return clean.contains("unsupported modex command") ||
        clean.contains("unsupported extensions command") ||
        clean.contains("unknown method")
}

private fun sanitizeExtensionField(raw: String, maxLen: Int = 256): String =
    raw.replace('\r', ' ').replace('\n', ' ').replace('\t', ' ')
        .filterNot(Char::isISOControl)
        .replace(Regex("\\s+"), " ")
        .trim()
        .take(maxLen)

private fun JSONObject.optExtString(key: String, maxLen: Int = 256): String =
    sanitizeExtensionField(optCleanString(key), maxLen)

internal fun parseHostMcpServer(obj: JSONObject): HostMcpServer? {
    val id = obj.optExtString("id", 256)
    val name = obj.optExtString("name", 128)
    if (id.isEmpty() || name.isEmpty()) return null
    return HostMcpServer(
        id = id,
        runtime = obj.optExtString("runtime", 32).lowercase(Locale.ROOT),
        name = name,
        scope = obj.optExtString("scope", 32).lowercase(Locale.ROOT),
        transport = obj.optExtString("transport", 24).lowercase(Locale.ROOT),
        summary = obj.optExtString("summary", 128),
        enabled = obj.optBoolean("enabled", true),
        mutable = obj.optBoolean("mutable", false),
        immutableReason = obj.optExtString("immutable_reason", 200),
        source = obj.optExtString("source", 200),
        hasEnv = obj.optBoolean("has_env", false),
    )
}

internal fun parseHostSkillItem(obj: JSONObject): HostSkillItem? {
    val id = obj.optExtString("id", 256)
    val name = obj.optExtString("name", 128)
    if (id.isEmpty() || name.isEmpty()) return null
    val scope = obj.optExtString("scope", 32).lowercase(Locale.ROOT)
    val scopesArr = obj.optJSONArray("scopes")
    val parsedScopes = buildList {
        if (scopesArr != null) {
            val seen = LinkedHashSet<String>()
            for (i in 0 until scopesArr.length()) {
                val sc = sanitizeExtensionField(scopesArr.optString(i, ""), 32).lowercase(Locale.ROOT)
                if (sc.isNotEmpty() && seen.add(sc)) add(sc)
            }
        }
    }
    return HostSkillItem(
        id = id,
        name = name,
        dirName = obj.optExtString("dir_name", 128),
        description = obj.optExtString("description", 256),
        scope = scope,
        scopes = parsedScopes,
        enabled = obj.optBoolean("enabled", true),
        mutable = obj.optBoolean("mutable", false),
        immutableReason = obj.optExtString("immutable_reason", 200),
        symlink = obj.optBoolean("symlink", false),
        source = obj.optExtString("source", 200),
    )
}

internal fun parseHostMcpList(arr: JSONArray?): List<HostMcpServer> {
    if (arr == null) return emptyList()
    val out = ArrayList<HostMcpServer>(arr.length())
    for (i in 0 until arr.length()) {
        val obj = arr.optJSONObject(i) ?: continue
        parseHostMcpServer(obj)?.let(out::add)
    }
    return out
}

internal fun parseHostSkillList(arr: JSONArray?): List<HostSkillItem> {
    if (arr == null) return emptyList()
    val out = ArrayList<HostSkillItem>(arr.length())
    for (i in 0 until arr.length()) {
        val obj = arr.optJSONObject(i) ?: continue
        parseHostSkillItem(obj)?.let(out::add)
    }
    return out
}

internal fun parseHostExtensionsSnapshot(obj: JSONObject): HostExtensionsSnapshot {
    val warnings = buildList {
        val wArr = obj.optJSONArray("warnings")
        if (wArr != null) {
            for (i in 0 until wArr.length()) {
                val w = sanitizeExtensionField(wArr.optString(i, ""), 160)
                if (w.isNotEmpty()) add(w)
            }
        }
    }
    return HostExtensionsSnapshot(
        workspace = obj.optExtString("workspace", 512),
        mcpServers = parseHostMcpList(obj.optJSONArray("mcp_servers")),
        skills = parseHostSkillList(obj.optJSONArray("skills")),
        warnings = warnings,
    )
}

internal fun extensionScopeSortOrder(scope: String): Int = when (scope) {
    "workspace" -> 0
    "workspace-codex" -> 1
    "workspace-claude" -> 2
    "shared" -> 3
    "codex" -> 4
    "claude" -> 5
    "opencode" -> 6
    "antigravity" -> 7
    else -> 99
}

internal fun formatSkillMetadata(item: HostSkillItem, lang: ResolvedLanguage): String = buildList {
    val allScopes = item.effectiveScopes()
    if (allScopes.size > 1) {
        add(allScopes.joinToString(" · ") { formatExtensionScopeLabel(it, lang) })
    }
    val reason = item.immutableReason.trim()
    val reasonMentionsSymlink = reason.contains("symlink", ignoreCase = true)
    if (item.symlink && !reasonMentionsSymlink) {
        add("symlink")
    }
    if (!item.mutable && reason.isNotEmpty()) {
        add(reason)
    }
}.joinToString(" · ")

internal fun formatSkillSubtitle(item: HostSkillItem, lang: ResolvedLanguage): String = buildList {
    val desc = item.description.trim()
    if (desc.isNotEmpty()) add(desc)
    val meta = formatSkillMetadata(item, lang)
    if (meta.isNotEmpty()) add(meta)
}.joinToString(" · ")

internal fun formatExtensionScopeLabel(scope: String, lang: ResolvedLanguage): String = when (scope) {
    "workspace" -> trNow("Workspace", "Workspace", lang)
    "workspace-codex" -> trNow("Workspace · Codex", "Workspace · Codex", lang)
    "workspace-claude" -> trNow("Workspace · Claude", "Workspace · Claude", lang)
    "shared" -> trNow("Shared", "Dùng chung", lang)
    "codex" -> "Codex"
    "claude" -> "Claude"
    "opencode" -> "OpenCode"
    "antigravity" -> "Antigravity"
    else -> scope
}

internal class HostExtensionsStateController {
    private data class PendingToggle(
        val generation: Long,
        val listRevision: Long,
        val itemId: String,
    )

    var state: HostExtensionsUiState = HostExtensionsUiState()
        private set

    private var generation = 0L
    private var listRevision = 0L
    private var listRequestId: Long? = null
    private var listRequestGen = -1L
    private var listRequestRev = -1L
    private val pendingToggles = mutableMapOf<Long, PendingToggle>()

    fun reset() {
        generation++
        listRevision++
        listRequestId = null
        pendingToggles.clear()
        state = HostExtensionsUiState()
    }

    fun beginList(workspace: String, connected: Boolean, send: (JSONObject) -> Long?) {
        if (!connected || state.unsupported) return
        val clean = workspace.trim()
        val workspaceChanged = clean != state.loadedWorkspace && state.snapshot != null
        val rev = ++listRevision
        val gen = generation
        state = state.copy(
            snapshot = if (workspaceChanged) null else state.snapshot,
            loadedWorkspace = clean,
            togglingIds = if (workspaceChanged) emptySet() else state.togglingIds,
            loading = true,
            error = "",
            notice = "",
        )
        val params = JSONObject().apply {
            if (clean.isNotEmpty()) put("workspace", clean)
        }
        val id = send(params)
        if (id != null) {
            listRequestId = id
            listRequestGen = gen
            listRequestRev = rev
        } else {
            state = state.copy(loading = false)
        }
    }

    fun beginToggleMcp(
        itemId: String,
        enabled: Boolean,
        workspace: String,
        connected: Boolean,
        send: (JSONObject) -> Long?,
    ) = beginToggle(itemId, enabled, workspace, connected, send)

    fun beginToggleSkill(
        itemId: String,
        enabled: Boolean,
        workspace: String,
        connected: Boolean,
        send: (JSONObject) -> Long?,
    ) = beginToggle(itemId, enabled, workspace, connected, send)

    private fun beginToggle(
        itemId: String,
        enabled: Boolean,
        workspace: String,
        connected: Boolean,
        send: (JSONObject) -> Long?,
    ) {
        if (!connected || state.unsupported || itemId in state.togglingIds) return
        val gen = generation
        val rev = listRevision
        state = state.copy(togglingIds = state.togglingIds + itemId, error = "", notice = "")
        val params = JSONObject().apply {
            put("id", itemId)
            put("enabled", enabled)
            val clean = workspace.trim()
            if (clean.isNotEmpty()) put("workspace", clean)
        }
        val id = send(params)
        if (id != null) {
            pendingToggles[id] = PendingToggle(gen, rev, itemId)
        } else {
            state = state.copy(togglingIds = state.togglingIds - itemId)
        }
    }

    fun onResponse(id: Long, method: String, connected: Boolean, frame: JSONObject) {
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (method == "extensions/list") {
            val matches = id == listRequestId && listRequestGen == generation && listRequestRev == listRevision
            if (!matches) return
            listRequestId = null
            if (!connected) {
                state = state.copy(loading = false)
                return
            }
            if (frame.has("error")) {
                if (isHostExtensionsUnsupportedError(errMsg)) {
                    state = state.copy(loading = false, unsupported = true, error = "")
                } else {
                    state = state.copy(loading = false, error = errMsg.ifBlank { trNow("Failed loading Skills & MCP.", "Không thể tải Kỹ năng & MCP.") })
                }
                return
            }
            val result = frame.optJSONObject("result")
            if (result == null) {
                state = state.copy(loading = false, error = trNow("Invalid Skills & MCP response.", "Phản hồi Kỹ năng & MCP không hợp lệ."))
                return
            }
            state = state.copy(
                snapshot = parseHostExtensionsSnapshot(result),
                loading = false,
                unsupported = false,
                error = "",
            )
            return
        }

        val toggle = pendingToggles.remove(id) ?: return
        val sameRevision = toggle.generation == generation && toggle.listRevision == listRevision
        val nextToggling = if (sameRevision) state.togglingIds - toggle.itemId else state.togglingIds
        if (!connected || !sameRevision) {
            state = state.copy(togglingIds = nextToggling)
            return
        }
        if (frame.has("error")) {
            if (isHostExtensionsUnsupportedError(errMsg)) {
                state = state.copy(togglingIds = nextToggling, unsupported = true, error = "")
            } else {
                state = state.copy(
                    togglingIds = nextToggling,
                    error = errMsg.ifBlank { trNow("Failed updating extension state.", "Không thể cập nhật trạng thái.") },
                )
            }
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            state = state.copy(togglingIds = nextToggling, error = trNow("Invalid update response.", "Phản hồi cập nhật không hợp lệ."))
            return
        }
        val cur = state.snapshot ?: HostExtensionsSnapshot()
        val note = result.optExtString("note", 160)
        val updated = when (method) {
            "extensions/mcp/toggle" -> {
                val arr = result.optJSONArray("mcp_servers")
                if (arr == null) {
                    state = state.copy(togglingIds = nextToggling, error = trNow("Invalid update response.", "Phản hồi cập nhật không hợp lệ."))
                    return
                }
                cur.copy(mcpServers = parseHostMcpList(arr))
            }
            "extensions/skill/toggle" -> {
                val arr = result.optJSONArray("skills")
                if (arr == null) {
                    state = state.copy(togglingIds = nextToggling, error = trNow("Invalid update response.", "Phản hồi cập nhật không hợp lệ."))
                    return
                }
                cur.copy(skills = parseHostSkillList(arr))
            }
            else -> {
                state = state.copy(togglingIds = nextToggling, error = trNow("Invalid update response.", "Phản hồi cập nhật không hợp lệ."))
                return
            }
        }
        state = state.copy(
            snapshot = updated,
            togglingIds = nextToggling,
            error = "",
            notice = note,
        )
    }
}
