package dev.modex

import java.util.Locale
import org.json.JSONObject

internal data class HostUpdateCheckResult(
    val currentVersion: String = "",
    val latestVersion: String = "",
    val updateAvailable: Boolean = false,
    val isDevBuild: Boolean = false,
    val prerelease: Boolean = false,
    val releaseUrl: String = "",
    val publishedAt: String = "",
    val releaseNotes: String = "",
    val assetName: String = "",
    val assetSize: Long = 0L,
    val reloadSupported: Boolean = true,
)

internal data class HostUpdateApplyResult(
    val updated: Boolean = false,
    val currentVersion: String = "",
    val targetVersion: String = "",
    val installDir: String = "",
    val assetName: String = "",
    val sha256: String = "",
    val prerelease: Boolean = false,
    val releaseUrl: String = "",
    val reloadSupported: Boolean = true,
    val reloadArmed: Boolean = false,
    val reloadNote: String = "",
)

internal data class HostUpdateUiState(
    val checkResult: HostUpdateCheckResult? = null,
    val lastResult: HostUpdateApplyResult? = null,
    val checking: Boolean = false,
    val updating: Boolean = false,
    val unsupported: Boolean = false,
    val error: String = "",
)

internal fun isHostUpdateUnsupportedError(detail: String): Boolean {
    val clean = detail.trim().lowercase(Locale.ROOT)
    if (clean.isEmpty()) return false
    return clean.contains("unsupported modex command") ||
        clean.contains("unsupported host update command") ||
        clean.contains("unknown method")
}

internal fun parseHostUpdateCheckResult(obj: JSONObject): HostUpdateCheckResult =
    HostUpdateCheckResult(
        currentVersion = obj.optCleanString("current_version"),
        latestVersion = obj.optCleanString("latest_version"),
        updateAvailable = obj.optBoolean("update_available", false),
        isDevBuild = obj.optBoolean("is_dev_build", false),
        prerelease = obj.optBoolean("prerelease", false),
        releaseUrl = obj.optCleanString("release_url").takeIf { it.startsWith("https://", ignoreCase = true) }.orEmpty(),
        publishedAt = obj.optCleanString("published_at"),
        releaseNotes = obj.optCleanString("release_notes"),
        assetName = obj.optCleanString("asset_name"),
        assetSize = obj.optLong("asset_size", 0L).coerceAtLeast(0L),
        reloadSupported = obj.optBoolean("reload_supported", false),
    )

internal fun parseHostUpdateApplyResult(obj: JSONObject): HostUpdateApplyResult =
    HostUpdateApplyResult(
        updated = obj.optBoolean("updated", false),
        currentVersion = obj.optCleanString("current_version"),
        targetVersion = obj.optCleanString("target_version"),
        installDir = obj.optCleanString("install_dir"),
        assetName = obj.optCleanString("asset_name"),
        sha256 = obj.optCleanString("sha256"),
        prerelease = obj.optBoolean("prerelease", false),
        releaseUrl = obj.optCleanString("release_url").takeIf { it.startsWith("https://", ignoreCase = true) }.orEmpty(),
        reloadSupported = obj.optBoolean("reload_supported", false),
        reloadArmed = obj.optBoolean("reload_armed", false),
        reloadNote = obj.optCleanString("reload_note"),
    )

internal fun buildHostUpdateApplyParams(version: String = "", reload: Boolean = true): JSONObject {
    val obj = JSONObject().put("reload", reload)
    val cleanVer = version.trim()
    if (cleanVer.isNotEmpty()) {
        obj.put("version", cleanVer)
    }
    return obj
}

internal fun explainHostUpdateError(raw: String, applying: Boolean): String {
    val clean = raw.lineSequence()
        .map { it.filterNot(Char::isISOControl).trim() }
        .firstOrNull { it.isNotEmpty() }
        .orEmpty()
    if (clean.isBlank()) {
        return if (applying) "Could not update host binary." else "Could not check host updates."
    }
    if (isHostDrainingError(clean)) {
        return "Host reload is already draining. Wait for reconnect before updating again."
    }
    if (clean.contains("already in progress", ignoreCase = true)) {
        return "Another host upgrade is already in progress."
    }
    return clean.take(180)
}

internal class HostUpdateStateController {
    private data class PendingRequest(
        val method: String,
        val generation: Long,
        val revision: Long,
    )

    var state: HostUpdateUiState = HostUpdateUiState()
        private set

    private val pending = mutableMapOf<Long, PendingRequest>()
    private var generation = 0L
    private var checkRevision = 0L
    private var applyRevision = 0L

    fun reset() {
        generation++
        checkRevision++
        applyRevision++
        pending.clear()
        state = HostUpdateUiState()
    }

    fun beginCheck(connected: Boolean, send: () -> Long?) {
        if (!connected || state.updating) return
        val rev = ++checkRevision
        val gen = generation
        state = state.copy(checking = true, error = "")
        val id = send()
        if (id != null) {
            pending[id] = PendingRequest("host/update/check", gen, rev)
        } else {
            state = state.copy(checking = false)
        }
    }

    fun beginApply(version: String, reload: Boolean, connected: Boolean, send: (JSONObject) -> Long?) {
        if (!connected || state.updating || state.unsupported) return
        val rev = ++applyRevision
        val gen = generation
        state = state.copy(updating = true, error = "", lastResult = null)
        val id = send(buildHostUpdateApplyParams(version, reload))
        if (id != null) {
            pending[id] = PendingRequest("host/update/apply", gen, rev)
        } else {
            state = state.copy(updating = false)
        }
    }

    fun onResponse(id: Long, method: String, connected: Boolean, frame: JSONObject) {
        val req = pending.remove(id)
        val stillChecking = pending.values.any {
            it.method == "host/update/check" && it.generation == generation && it.revision == checkRevision
        }
        val stillUpdating = pending.values.any {
            it.method == "host/update/apply" && it.generation == generation && it.revision == applyRevision
        }
        if (req == null || !connected || req.generation != generation) {
            state = state.copy(checking = stillChecking, updating = stillUpdating)
            return
        }
        val errMsg = frame.optJSONObject("error")?.optString("message").orEmpty()
        if (frame.has("error")) {
            if (isHostUpdateUnsupportedError(errMsg)) {
                state = state.copy(
                    checking = stillChecking,
                    updating = stillUpdating,
                    unsupported = true,
                    error = "",
                )
                return
            }
            val msg = explainHostUpdateError(errMsg, applying = method == "host/update/apply")
            state = when {
                method == "host/update/check" && req.revision == checkRevision ->
                    state.copy(checking = stillChecking, error = msg)
                method == "host/update/apply" && req.revision == applyRevision ->
                    state.copy(updating = stillUpdating, error = msg)
                else ->
                    state.copy(checking = stillChecking, updating = stillUpdating)
            }
            return
        }
        val result = frame.optJSONObject("result")
        if (result == null) {
            val fallback = explainHostUpdateError("", applying = method == "host/update/apply")
            state = when {
                method == "host/update/check" && req.revision == checkRevision ->
                    state.copy(checking = stillChecking, error = fallback)
                method == "host/update/apply" && req.revision == applyRevision ->
                    state.copy(updating = stillUpdating, error = fallback)
                else ->
                    state.copy(checking = stillChecking, updating = stillUpdating)
            }
            return
        }
        when {
            method == "host/update/check" && req.revision == checkRevision -> {
                val parsed = parseHostUpdateCheckResult(result)
                state = state.copy(
                    checkResult = parsed,
                    checking = stillChecking,
                    unsupported = false,
                    error = "",
                )
            }
            method == "host/update/apply" && req.revision == applyRevision -> {
                val parsed = parseHostUpdateApplyResult(result)
                val updatedCheck = state.checkResult?.let { prev ->
                    if (parsed.updated && parsed.targetVersion.isNotBlank()) {
                        prev.copy(
                            currentVersion = parsed.targetVersion,
                            updateAvailable = compareModexVersions(prev.latestVersion, parsed.targetVersion) > 0,
                        )
                    } else prev
                }
                state = state.copy(
                    checkResult = updatedCheck,
                    lastResult = parsed,
                    updating = stillUpdating,
                    unsupported = false,
                    error = "",
                )
            }
            else -> {
                state = state.copy(checking = stillChecking, updating = stillUpdating)
            }
        }
    }
}
