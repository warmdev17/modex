package dev.modex

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import org.json.JSONObject

internal class ComputerUseController(
    private val isConnected: () -> Boolean,
    private val isSupported: () -> Boolean,
    private val onRequest: (method: String, params: JSONObject, tag: String) -> Long?,
) {
    var uiState by mutableStateOf(ComputerUseUiState())
        private set

    private val pending = mutableMapOf<Long, String>()

    fun resetOnDisconnect() {
        pending.clear()
        uiState = ComputerUseUiState()
    }

    fun refreshStatus() {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/status", JSONObject(), "computer") ?: return
        pending[id] = "computer/status"
        uiState = uiState.copy(loading = true)
    }

    fun updateConfig(patch: JSONObject) {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/config/set", patch, "computer") ?: return
        pending[id] = "computer/config/set"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun startSandbox() {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/session/start", JSONObject(), "computer") ?: return
        pending[id] = "computer/session/start"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun stopSandbox(reason: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().apply {
            if (reason.isNotBlank()) put("reason", reason)
        }
        val id = onRequest("computer/session/stop", params, "computer") ?: return
        pending[id] = "computer/session/stop"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun launchApp(preset: String, url: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().put("preset", preset.ifBlank { "browser" }).apply {
            if (url.isNotBlank()) put("url", url.trim())
        }
        val id = onRequest("computer/session/launch", params, "computer") ?: return
        pending[id] = "computer/session/launch"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun fetchFrame(force: Boolean = false) {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().put("force", force)
        val id = onRequest("computer/frame", params, "computer") ?: return
        pending[id] = "computer/frame"
    }

    fun setWatching(watching: Boolean, paused: Boolean = !watching) {
        val nextWatching = watching && !paused
        uiState = uiState.copy(watching = nextWatching)
        if (!isConnected() || !isSupported()) return
        val params = JSONObject()
            .put("watching", watching)
            .put("paused", paused)
        val id = onRequest("computer/stream/set", params, "computer") ?: return
        pending[id] = "computer/stream/set"
        if (nextWatching) {
            fetchFrame(force = true)
        }
    }

    fun sendInput(params: JSONObject) {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/input", params, "computer") ?: return
        pending[id] = "computer/input"
    }

    fun setTakeover(active: Boolean, reason: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().put("active", active).apply {
            if (reason.isNotBlank()) put("reason", reason)
        }
        val id = onRequest("computer/takeover/set", params, "computer") ?: return
        pending[id] = "computer/takeover/set"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun panicStop(terminate: Boolean = false) {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().put("terminate", terminate)
        val id = onRequest("computer/panic_stop", params, "computer") ?: return
        pending[id] = "computer/panic_stop"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun clipboardGet() {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/clipboard/get", JSONObject(), "computer") ?: return
        pending[id] = "computer/clipboard/get"
    }

    fun clipboardSet(text: String) {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/clipboard/set", JSONObject().put("text", text), "computer") ?: return
        pending[id] = "computer/clipboard/set"
        uiState = uiState.copy(lastClipboardText = text)
    }

    fun dismissTakeoverAlert() {
        uiState = uiState.copy(takeoverAlert = null)
    }

    fun applyResponse(id: Long, method: String, frame: JSONObject) {
        pending.remove(id)
        if (frame.has("error")) {
            val msg = frame.optJSONObject("error")?.optString("message").orEmpty().ifBlank { "Request failed" }
            uiState = uiState.copy(loading = false, busy = false, error = msg)
            return
        }
        val res = frame.optJSONObject("result")
        when (method) {
            "computer/status" -> {
                val parsed = parseComputerStatus(res)
                if (parsed != null) {
                    uiState = parsed.copy(
                        loading = false,
                        busy = false,
                        watching = uiState.watching && parsed.session != null,
                        frame = if (parsed.session != null) uiState.frame else null,
                        takeoverAlert = if (parsed.session != null) uiState.takeoverAlert else null,
                        lastClipboardText = uiState.lastClipboardText,
                    )
                } else {
                    uiState = uiState.copy(loading = false, busy = false)
                }
            }
            "computer/config/set" -> {
                val cfg = parseComputerConfig(res?.optJSONObject("config"))
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    config = cfg,
                    configWarning = "",
                    session = if (cfg.enabled) uiState.session else null,
                    frame = if (cfg.enabled) uiState.frame else null,
                    takeoverAlert = if (cfg.enabled) uiState.takeoverAlert else null,
                )
            }
            "computer/session/start" -> {
                val sess = parseComputerSession(res?.optJSONObject("session"))
                uiState = uiState.copy(busy = false, error = "", session = sess)
                if (sess != null && uiState.watching) {
                    fetchFrame(force = true)
                }
            }
            "computer/session/stop" -> {
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    session = null,
                    frame = null,
                    takeoverAlert = null,
                    watching = false,
                )
            }
            "computer/session/launch" -> {
                uiState = uiState.copy(busy = false, error = "")
                if (uiState.watching) {
                    fetchFrame(force = true)
                }
            }
            "computer/frame" -> {
                val fr = parseComputerFrame(res?.optJSONObject("frame"))
                if (fr != null) {
                    uiState = uiState.copy(frame = fr)
                }
            }
            "computer/takeover/set" -> {
                val sess = parseComputerSession(res?.optJSONObject("session"))
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    session = sess ?: uiState.session,
                    takeoverAlert = if (sess?.isTakeover == true) uiState.takeoverAlert else null,
                )
            }
            "computer/panic_stop" -> {
                val sess = parseComputerSession(res?.optJSONObject("session"))
                val stopped = sess == null || !sess.isLive
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    session = if (stopped) null else sess,
                    frame = if (stopped) null else uiState.frame,
                    takeoverAlert = null,
                    watching = if (stopped) false else uiState.watching,
                )
            }
            "computer/clipboard/get" -> {
                val txt = res?.optString("text").orEmpty()
                uiState = uiState.copy(lastClipboardText = txt)
            }
            else -> {
                uiState = uiState.copy(loading = false, busy = false)
            }
        }
    }

    fun applyEvent(eventName: String, params: JSONObject) {
        when (eventName) {
            "computer/session/updated" -> {
                val sess = parseComputerSession(params) ?: return
                val live = sess.isLive
                uiState = uiState.copy(
                    session = if (live) sess else null,
                    frame = if (live) uiState.frame else null,
                    takeoverAlert = if (live && sess.isTakeover) uiState.takeoverAlert else null,
                    watching = if (live) uiState.watching else false,
                )
            }
            "computer/action" -> {
                val evt = parseComputerActionEvent(params) ?: return
                if (uiState.recentActions.any { it.seq == evt.seq }) return
                val next = (uiState.recentActions + evt).takeLast(MAX_COMPUTER_ACTIONS)
                uiState = uiState.copy(recentActions = next)
            }
            "computer/frame" -> {
                if (!uiState.watching) return
                val fr = parseComputerFrame(params) ?: return
                uiState = uiState.copy(frame = fr)
            }
            "computer/takeover_required" -> {
                val alert = parseComputerTakeoverAlert(params) ?: return
                uiState = uiState.copy(takeoverAlert = alert)
            }
        }
    }
}
