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
        val canFetchNow = (uiState.browser.viewSource != "browser" && uiState.session?.isLive == true) ||
            (uiState.browser.viewSource == "browser" && uiState.browser.isActiveTabStreamable)
        if (nextWatching && canFetchNow) {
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

    fun startInternalBrowser(url: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().apply {
            if (url.isNotBlank()) put("url", url.trim())
        }
        val id = onRequest("computer/browser/start", params, "computer") ?: return
        pending[id] = "computer/browser/start"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun stopInternalBrowser() {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/browser/stop", JSONObject(), "computer") ?: return
        pending[id] = "computer/browser/stop"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun openBrowserTab(source: String = "", url: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().apply {
            if (source.isNotBlank()) put("source", source)
            if (url.isNotBlank()) put("url", url.trim())
        }
        val id = onRequest("computer/browser/open", params, "computer") ?: return
        pending[id] = "computer/browser/open"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun selectBrowserTab(tabId: String) {
        if (!isConnected() || !isSupported() || tabId.isBlank()) return
        val id = onRequest("computer/browser/select", JSONObject().put("tab_id", tabId), "computer") ?: return
        pending[id] = "computer/browser/select"
    }

    fun attachBrowserTab(tabId: String) {
        if (!isConnected() || !isSupported() || tabId.isBlank()) return
        val params = JSONObject().put("tab_id", tabId).put("attach", true)
        val id = onRequest("computer/browser/select", params, "computer") ?: return
        pending[id] = "computer/browser/select"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun navigateBrowserTab(url: String, tabId: String = "") {
        if (!isConnected() || !isSupported() || url.isBlank()) return
        val params = JSONObject().put("url", url.trim()).apply {
            if (tabId.isNotBlank()) put("tab_id", tabId)
        }
        val id = onRequest("computer/browser/navigate", params, "computer") ?: return
        pending[id] = "computer/browser/navigate"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun closeBrowserTab(tabId: String) {
        if (!isConnected() || !isSupported() || tabId.isBlank()) return
        val id = onRequest("computer/browser/close_tab", JSONObject().put("tab_id", tabId), "computer") ?: return
        pending[id] = "computer/browser/close_tab"
    }

    fun clearBrowserProfile() {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/browser/clear_profile", JSONObject(), "computer") ?: return
        pending[id] = "computer/browser/clear_profile"
        uiState = uiState.copy(busy = true, error = "")
    }

    fun connectBrowser(browserId: String) {
        if (!isConnected() || !isSupported() || browserId.isBlank()) return
        val id = onRequest("computer/browser/connect", JSONObject().put("browser_id", browserId), "computer") ?: return
        pending[id] = "computer/browser/connect"
        uiState = uiState.copy(busy = true, error = "", browserConnectNotice = "")
    }

    fun registerMcp(agent: String, enabled: Boolean) {
        if (!isConnected() || !isSupported() || agent.isBlank()) return
        val params = JSONObject().put("agent", agent).put("enabled", enabled)
        val id = onRequest("computer/mcp/register", params, "computer") ?: return
        pending[id] = "computer/mcp/register"
        uiState = uiState.copy(busy = true, error = "", mcpRegisterNotice = "")
    }

    fun reloadBrowserExtension() {
        if (!isConnected() || !isSupported()) return
        val id = onRequest("computer/browser/reload_extension", JSONObject(), "computer") ?: return
        pending[id] = "computer/browser/reload_extension"
        uiState = uiState.copy(busy = true, error = "", browserConnectNotice = "")
    }

    fun setViewSource(source: String, tabId: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject().put("source", source).apply {
            if (tabId.isNotBlank()) put("tab_id", tabId)
        }
        val id = onRequest("computer/view/source", params, "computer") ?: return
        pending[id] = "computer/view/source"
        uiState = uiState.copy(frame = null)
    }

    fun pickBrowserElement(nx: Int, ny: Int, tabId: String = "") {
        if (!isConnected() || !isSupported()) return
        val params = JSONObject()
            .put("x", nx.coerceIn(0, 1000))
            .put("y", ny.coerceIn(0, 1000))
            .apply {
                if (tabId.isNotBlank()) put("tab_id", tabId)
            }
        val id = onRequest("computer/browser/pick", params, "computer") ?: return
        pending[id] = "computer/browser/pick"
        uiState = uiState.copy(pickingElement = true, error = "")
    }

    fun removePickedElement(id: String) {
        uiState = uiState.copy(pickedElements = uiState.pickedElements.filterNot { it.id == id })
    }

    fun clearPickedElements() {
        if (uiState.pickedElements.isEmpty()) return
        uiState = uiState.copy(pickedElements = emptyList())
    }

    private fun upsertPickedElement(el: PickedBrowserElement): List<PickedBrowserElement> {
        val filtered = uiState.pickedElements.filterNot { it.id == el.id || (it.tabId == el.tabId && it.selector == el.selector) }
        return (filtered + el).takeLast(4)
    }

    fun dismissTakeoverAlert() {
        uiState = uiState.copy(takeoverAlert = null)
    }

    fun applyResponse(id: Long, method: String, frame: JSONObject) {
        pending.remove(id)
        if (frame.has("error")) {
            val msg = frame.optJSONObject("error")?.optString("message").orEmpty().ifBlank { "Request failed" }
            if (method == "computer/frame" && (msg.contains("panic_stop_active") || msg.contains("tab_not_shared"))) {
                uiState = uiState.copy(loading = false, busy = false, pickingElement = false, frame = null, error = "")
                return
            }
            uiState = uiState.copy(loading = false, busy = false, pickingElement = false, error = msg)
            return
        }
        val res = frame.optJSONObject("result")
        when (method) {
            "computer/status" -> {
                val parsed = parseComputerStatus(res)
                if (parsed != null) {
                    val hasAnyLive = parsed.session != null ||
                        (parsed.browser.viewSource == "browser" && parsed.browser.isLiveBrowser)
                    uiState = parsed.copy(
                        loading = false,
                        busy = false,
                        watching = uiState.watching && hasAnyLive,
                        frame = if (hasAnyLive) uiState.frame else null,
                        takeoverAlert = if (parsed.session != null) uiState.takeoverAlert else null,
                        browserTakeover = uiState.browserTakeover,
                        lastClipboardText = uiState.lastClipboardText,
                        browserConnectNotice = uiState.browserConnectNotice,
                        mcpRegisterNotice = uiState.mcpRegisterNotice,
                        pickedElements = uiState.pickedElements,
                        pickingElement = uiState.pickingElement,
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
                val nextTakeover = sess?.isTakeover == true
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    session = if (sess != null && sess.mode == "virtual_sandbox") sess else uiState.session,
                    browserTakeover = nextTakeover,
                    takeoverAlert = if (nextTakeover) uiState.takeoverAlert else null,
                )
            }
            "computer/panic_stop" -> {
                val sess = parseComputerSession(res?.optJSONObject("session"))
                val stopped = sess == null || !sess.isLive
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    session = if (sess != null && sess.mode == "virtual_sandbox" && !stopped) sess else if (stopped) null else uiState.session,
                    frame = null,
                    takeoverAlert = null,
                    browserTakeover = false,
                    watching = if (stopped) false else uiState.watching,
                )
            }
            "computer/clipboard/get" -> {
                val txt = res?.optString("text").orEmpty()
                uiState = uiState.copy(lastClipboardText = txt)
            }
            "computer/tabs/list",
            "computer/browser/start",
            "computer/browser/stop",
            "computer/browser/select",
            "computer/browser/navigate",
            "computer/browser/close_tab",
            "computer/browser/clear_profile",
            "computer/view/source" -> {
                val br = parseBrowserStatus(res)
                if (method == "computer/tabs/list" || method == "computer/browser/close_tab") {
                    val (nextState, shouldFetch) = reconcileBrowserStatusUpdate(uiState, br)
                    uiState = nextState.copy(busy = false, error = "")
                    if (shouldFetch) {
                        fetchFrame(force = true)
                    }
                } else {
                    uiState = uiState.copy(
                        busy = false,
                        error = "",
                        browser = br,
                        browserTakeover = if (method == "computer/browser/stop" || method == "computer/browser/clear_profile") false else uiState.browserTakeover,
                        frame = if (method == "computer/browser/stop" || method == "computer/browser/clear_profile") null else uiState.frame,
                    )
                    if (method == "computer/browser/start" || method == "computer/browser/select" || method == "computer/view/source") {
                        if (uiState.watching && br.viewSource == "browser" && br.isLiveBrowser && br.isActiveTabStreamable) {
                            fetchFrame(force = true)
                        }
                    }
                }
            }
            "computer/browser/open" -> {
                val brObj = res?.optJSONObject("browser")
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    browser = if (brObj != null) parseBrowserStatus(brObj) else uiState.browser,
                )
                if (uiState.watching) fetchFrame(force = true)
            }
            "computer/browser/connect" -> {
                val brObj = res?.optJSONObject("browser")
                val bName = res?.optString("browser_name").orEmpty().ifBlank { "Browser" }
                val storeUrl = res?.optString("store_url").orEmpty()
                val launched = res?.optBoolean("launched", false) == true
                val notice = when {
                    storeUrl.isNotBlank() && launched -> trNow(
                        "Opened $bName to install the Modex extension.",
                        "Đã mở $bName để cài Modex extension.",
                    )
                    launched -> trNow(
                        "Opened $bName extensions on host · manifest ready.",
                        "Đã mở trang extensions của $bName trên máy chủ · manifest sẵn sàng.",
                    )
                    else -> trNow(
                        "Manifest registered for $bName.",
                        "Đã đăng ký manifest cho $bName.",
                    )
                }
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    browserConnectNotice = notice,
                    browser = if (brObj != null) parseBrowserStatus(brObj) else uiState.browser,
                )
            }
            "computer/browser/pick" -> {
                val el = parsePickedBrowserElement(res?.optJSONObject("element"))
                uiState = uiState.copy(
                    pickingElement = false,
                    error = "",
                    pickedElements = if (el != null) upsertPickedElement(el) else uiState.pickedElements,
                )
            }
            "computer/browser/reload_extension" -> {
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    browserConnectNotice = trNow(
                        "Reloading Chrome Companion extension…",
                        "Đang tải lại extension Chrome Companion…",
                    ),
                )
            }
            "computer/mcp/register" -> {
                val updatedAgents = parseComputerMcpAgents(res?.optJSONArray("agents"))
                val target = res?.optString("agent").orEmpty().ifBlank { "all" }
                val enabled = res?.optBoolean("enabled", true) ?: true
                val label = if (target == "all") {
                    trNow("all installed agents", "tất cả agent đã cài")
                } else {
                    updatedAgents.firstOrNull { it.agent == target }?.label ?: target
                }
                val notice = if (enabled) {
                    trNow(
                        "Registered modex-computer MCP ($label). Applies to new sessions.",
                        "Đã đăng ký MCP modex-computer ($label). Áp dụng cho phiên mới.",
                    )
                } else {
                    trNow(
                        "Removed modex-computer MCP ($label). Applies to new sessions.",
                        "Đã gỡ MCP modex-computer ($label). Áp dụng cho phiên mới.",
                    )
                }
                uiState = uiState.copy(
                    busy = false,
                    error = "",
                    mcpAgents = if (updatedAgents.isNotEmpty()) updatedAgents else uiState.mcpAgents,
                    mcpRegisterNotice = notice,
                )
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
            "computer/element_picked" -> {
                val el = parsePickedBrowserElement(params) ?: return
                uiState = uiState.copy(
                    pickingElement = false,
                    pickedElements = upsertPickedElement(el),
                )
            }
            "computer/tabs/updated" -> {
                val br = parseBrowserStatus(params)
                val (nextState, shouldFetch) = reconcileBrowserStatusUpdate(uiState, br)
                uiState = nextState
                if (shouldFetch) {
                    fetchFrame(force = true)
                }
            }
        }
    }
}

internal fun reconcileBrowserStatusUpdate(
    prev: ComputerUseUiState,
    nextBrowser: BrowserStatus,
): Pair<ComputerUseUiState, Boolean> {
    val liveIds = nextBrowser.tabs.map { it.id }.toSet()
    val prevFrame = prev.frame
    val prevFrameIsBrowser = prevFrame != null && (prevFrame.sessionId.startsWith("ext:") || prevFrame.sessionId.startsWith("int:"))
    val staleBrowserFrame = prevFrameIsBrowser && (
        prevFrame!!.sessionId !in liveIds ||
            (nextBrowser.viewSource == "browser" && nextBrowser.activeTabId.isNotEmpty() && prevFrame.sessionId != nextBrowser.activeTabId)
        )
    val activeChanged = nextBrowser.viewSource == "browser" && nextBrowser.activeTabId != prev.browser.activeTabId
    val activeStreamable = nextBrowser.isActiveTabStreamable
    val prevActiveStreamable = prev.browser.activeTab?.isStreamable == true
    val becameStreamable = nextBrowser.viewSource == "browser" && activeStreamable && !prevActiveStreamable
    val clearFrame = staleBrowserFrame || (nextBrowser.viewSource == "browser" && (!nextBrowser.isLiveBrowser || !activeStreamable))
    val nextState = prev.copy(
        browser = nextBrowser,
        browserTakeover = if (!nextBrowser.isLiveBrowser) false else prev.browserTakeover,
        frame = if (clearFrame) null else prev.frame,
    )
    val shouldFetch = prev.watching && nextBrowser.viewSource == "browser" && nextBrowser.isLiveBrowser && activeStreamable && (staleBrowserFrame || activeChanged || becameStreamable)
    return nextState to shouldFetch
}
