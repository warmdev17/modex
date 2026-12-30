package dev.modex

import androidx.compose.runtime.Immutable
import org.json.JSONArray
import org.json.JSONObject
import kotlin.math.roundToInt

internal val COMPUTER_RPC_METHODS: Set<String> = setOf(
    "computer/status",
    "computer/config/set",
    "computer/session/start",
    "computer/session/stop",
    "computer/session/launch",
    "computer/frame",
    "computer/stream/set",
    "computer/input",
    "computer/takeover/set",
    "computer/panic_stop",
    "computer/clipboard/get",
    "computer/clipboard/set",
    "computer/tabs/list",
    "computer/browser/start",
    "computer/browser/stop",
    "computer/browser/open",
    "computer/browser/select",
    "computer/browser/navigate",
    "computer/browser/close_tab",
    "computer/browser/clear_profile",
    "computer/browser/connect",
    "computer/browser/reload_extension",
    "computer/browser/pick",
    "computer/mcp/register",
    "computer/view/source",
)

internal const val MAX_COMPUTER_ACTIONS = 30

@Immutable
internal data class ComputerConfig(
    val enabled: Boolean = false,
    val width: Int = 1280,
    val height: Int = 720,
    val idleTimeoutSec: Int = 900,
    val maxStepsPerTurn: Int = 60,
    val rateLimitPerSec: Int = 6,
    val useWindowManager: Boolean = true,
    val streamMaxFps: Int = 6,
    val streamIdleFps: Int = 1,
    val streamJpegQuality: Int = 68,
    val maxFrameBytes: Int = 153600,
    val persistentBrowserProfile: Boolean = true,
    val browserExtensionEnabled: Boolean = true,
    val domainDenylist: List<String> = emptyList(),
    val domainAllowlist: List<String> = emptyList(),
    val autoTakeoverSensitive: Boolean = true,
    val extensionTabCloseAction: String = "detach",
)

internal fun normalizeExtensionTabCloseAction(raw: String?): String =
    if (raw.orEmpty().trim().lowercase() == "close") "close" else "detach"

internal fun shouldShowBrowserTabCloseButton(
    tab: BrowserTab,
    extensionTabCloseAction: String,
): Boolean {
    if (tab.source != "extension") return true
    if (normalizeExtensionTabCloseAction(extensionTabCloseAction) == "close") return true
    return tab.shared || tab.attached
}

@Immutable
internal data class InstalledBrowser(
    val id: String,
    val name: String,
    val binary: String = "",
    val manifestInstalled: Boolean = false,
    val connected: Boolean = false,
    val tabCount: Int = 0,
)

@Immutable
internal data class BrowserTab(
    val id: String,
    val source: String = "internal",
    val brand: String = "",
    val slug: String,
    val marker: String = "@tab:$slug",
    val title: String = "",
    val url: String = "",
    val shared: Boolean = false,
    val attached: Boolean = false,
    val active: Boolean = false,
) {
    val isStreamable: Boolean
        get() = source == "internal" || shared || attached
}

@Immutable
internal data class TaggedBrowserTab(
    val tabId: String,
    val source: String = "extension",
    val brand: String = "chrome",
    val title: String = "",
    val url: String = "",
    val marker: String = "",
)

@Immutable
internal data class PickedBrowserElement(
    val id: String,
    val tabId: String,
    val tabTitle: String = "",
    val tabUrl: String = "",
    val brand: String = "",
    val tag: String,
    val role: String = "",
    val name: String = "",
    val selector: String,
    val textExcerpt: String = "",
    val x: Int = 0,
    val y: Int = 0,
    val width: Int = 0,
    val height: Int = 0,
    val thumbnailBase64: String = "",
    val timestampMs: Long = 0L,
) {
    val displayLabel: String
        get() {
            val cleanName = name.trim()
            if (cleanName.isNotEmpty()) return "<$tag> $cleanName"
            val cleanSel = selector.trim()
            return if (cleanSel.isNotEmpty()) "<$tag> $cleanSel" else "<$tag>"
        }
}

internal fun parsePickedBrowserElement(obj: JSONObject?): PickedBrowserElement? {
    if (obj == null) return null
    val selector = obj.optString("selector").trim()
    val tag = obj.optString("tag").trim().lowercase()
    if (selector.isEmpty() && tag.isEmpty()) return null
    val tabId = obj.optString("tab_id").trim()
    val id = obj.optString("id").trim().ifEmpty { "pick-${tabId.hashCode()}-${selector.hashCode()}" }
    return PickedBrowserElement(
        id = id,
        tabId = tabId,
        tabTitle = obj.optString("tab_title").trim(),
        tabUrl = obj.optString("tab_url").trim(),
        brand = obj.optString("brand").trim(),
        tag = tag.ifEmpty { "el" },
        role = obj.optString("role").trim(),
        name = obj.optString("name").trim(),
        selector = selector.ifEmpty { tag.ifEmpty { "el" } },
        textExcerpt = obj.optString("text_excerpt").trim(),
        x = obj.optInt("x", 0),
        y = obj.optInt("y", 0),
        width = obj.optInt("width", 0),
        height = obj.optInt("height", 0),
        thumbnailBase64 = obj.optString("thumbnail_base64").trim(),
        timestampMs = obj.optLong("timestamp_ms", 0L),
    )
}

internal fun formatPickedElementsBlock(elements: List<PickedBrowserElement>): String {
    if (elements.isEmpty()) return ""
    val sb = StringBuilder()
    sb.append("[Modex Picked Element]\n")
    sb.append("The user picked these DOM element(s) from the live browser tab(s). Target the exact selector(s) below:\n")
    elements.forEach { el ->
        val quotedSel = JSONObject.quote(el.selector)
        val quotedName = JSONObject.quote(el.name)
        val quotedText = JSONObject.quote(el.textExcerpt.take(120))
        sb.append("- tab_id=").append(el.tabId.ifBlank { "unknown" })
            .append(" tag=").append(el.tag.ifBlank { "el" })
        if (el.role.isNotBlank()) sb.append(" role=").append(el.role)
        sb.append(" selector=").append(quotedSel)
            .append(" name=").append(quotedName)
            .append(" coords=").append(el.x).append(",").append(el.y)
            .append(" size=").append(el.width).append("x").append(el.height)
        if (el.textExcerpt.isNotBlank()) sb.append(" text=").append(quotedText)
        sb.append('\n')
    }
    return sb.toString().trimEnd()
}

internal fun appendPickedElementsBlock(text: String, elements: List<PickedBrowserElement>): String {
    if (elements.isEmpty()) return text
    val block = formatPickedElementsBlock(elements)
    val trimmed = text.trimEnd()
    return if (trimmed.isEmpty()) block else "$trimmed\n\n$block"
}

internal data class ParsedBrowserTargetPrompt(
    val cleanText: String,
    val tabs: List<TaggedBrowserTab>,
    val pickedElements: List<PickedBrowserElement> = emptyList(),
)

internal fun compactBrowserHost(url: String): String {
    val raw = url.trim()
    if (raw.isEmpty()) return ""
    return runCatching {
        java.net.URI(raw).host?.removePrefix("www.")?.removePrefix("WWW.").orEmpty()
    }.getOrDefault("")
}

internal fun browserTabDisplayName(title: String, url: String = "", fallback: String = ""): String {
    val cleanTitle = title.trim()
    if (cleanTitle.isNotEmpty()) return cleanTitle
    val host = compactBrowserHost(url)
    if (host.isNotEmpty()) return host
    return fallback.trim().ifEmpty { "Browser tab" }
}

internal fun compactBrowserTabSubtitle(scope: String, url: String): String =
    listOf(scope.trim(), compactBrowserHost(url)).filter { it.isNotEmpty() }.joinToString(" · ")

private val browserTargetBlockRegex = Regex("""\r?\n*\[Modex Browser Target\]\r?\n([\s\S]*?)(?=\r?\n*\[Modex Picked Element\]\r?\n|$)""")
private val pickedElementBlockRegex = Regex("""\r?\n*\[Modex Picked Element\]\r?\n([\s\S]*?)(?=\r?\n*\[Modex Browser Target\]\r?\n|$)""")
private val browserTargetLineRegex = Regex(
    """^- (@tab:[^\s]+)\s*->\s*tab_id=([^\s]+)\s+source=([^\s]+)(?:\s+brand=([^\s]+))?\s+title=("(?:\\.|[^"\\])*")\s+url=(\S*)""",
    RegexOption.MULTILINE,
)
private val pickedElementLineRegex = Regex(
    """^- tab_id=([^\s]+)\s+tag=([^\s]+)(?:\s+role=([^\s]+))?\s+selector=("(?:\\.|[^"\\])*")\s+name=("(?:\\.|[^"\\])*")\s+coords=(-?\d+),(-?\d+)\s+size=(\d+)x(\d+)(?:\s+text=("(?:\\.|[^"\\])*"))?""",
    RegexOption.MULTILINE,
)

private fun unquoteTargetTitle(rawQuoted: String): String {
    val s = rawQuoted.trim()
    if (s.length < 2 || !s.startsWith('"') || !s.endsWith('"')) return s
    return runCatching {
        JSONObject("""{"t":$s}""").getString("t")
    }.getOrElse {
        s.substring(1, s.length - 1).replace("\\\"", "\"").replace("\\\\", "\\")
    }
}

internal fun parseBrowserTargetBlock(rawText: String): ParsedBrowserTargetPrompt {
    val hasTarget = rawText.contains("[Modex Browser Target]")
    val hasPicked = rawText.contains("[Modex Picked Element]")
    if (rawText.isEmpty() || (!hasTarget && !hasPicked)) {
        return ParsedBrowserTargetPrompt(rawText, emptyList(), emptyList())
    }
    var working = rawText
    val tabs = mutableListOf<TaggedBrowserTab>()
    val picked = mutableListOf<PickedBrowserElement>()
    if (hasTarget) {
        browserTargetBlockRegex.findAll(working).toList().forEach { blockMatch ->
            val blockTabs = browserTargetLineRegex.findAll(blockMatch.groupValues[1]).map { m ->
                val marker = m.groupValues[1]
                val tabId = m.groupValues[2]
                val source = m.groupValues[3]
                val explicitBrand = m.groupValues[4].trim().lowercase()
                val brand = explicitBrand.ifEmpty { if (source == "extension") "chrome" else "internal" }
                val title = unquoteTargetTitle(m.groupValues[5])
                val url = m.groupValues[6]
                TaggedBrowserTab(tabId = tabId, source = source, brand = brand, title = title, url = url, marker = marker)
            }.toList()
            if (blockTabs.isNotEmpty()) {
                tabs.addAll(blockTabs)
            }
        }
        if (tabs.isNotEmpty()) {
            working = browserTargetBlockRegex.replace(working, "")
        }
    }
    if (hasPicked) {
        pickedElementBlockRegex.findAll(working).toList().forEachIndexed { bIdx, blockMatch ->
            val blockPicked = pickedElementLineRegex.findAll(blockMatch.groupValues[1]).mapIndexed { idx, m ->
                val tabId = m.groupValues[1]
                val tag = m.groupValues[2]
                val role = m.groupValues[3]
                val selector = unquoteTargetTitle(m.groupValues[4])
                val name = unquoteTargetTitle(m.groupValues[5])
                val x = m.groupValues[6].toIntOrNull() ?: 0
                val y = m.groupValues[7].toIntOrNull() ?: 0
                val w = m.groupValues[8].toIntOrNull() ?: 0
                val h = m.groupValues[9].toIntOrNull() ?: 0
                val textExcerpt = m.groupValues[10].takeIf { it.isNotEmpty() }?.let(::unquoteTargetTitle).orEmpty()
                PickedBrowserElement(
                    id = "parsed-$bIdx-$idx-${selector.hashCode()}",
                    tabId = tabId,
                    tag = tag,
                    role = role,
                    name = name,
                    selector = selector,
                    textExcerpt = textExcerpt,
                    x = x,
                    y = y,
                    width = w,
                    height = h,
                )
            }.toList()
            if (blockPicked.isNotEmpty()) {
                picked.addAll(blockPicked)
            }
        }
        if (picked.isNotEmpty()) {
            working = pickedElementBlockRegex.replace(working, "")
        }
    }
    if (tabs.isEmpty() && picked.isEmpty()) {
        return ParsedBrowserTargetPrompt(rawText, emptyList(), emptyList())
    }
    var clean = working
    for (tab in tabs) {
        if (tab.marker.isNotEmpty()) {
            val markerRegex = Regex("""(^|\s)${Regex.escape(tab.marker)}(?=\s|$)""")
            clean = markerRegex.replace(clean, "$1")
        }
    }
    clean = clean
        .replace(Regex("""(?m)^[ \t]+"""), "")
        .replace(Regex(""" {2,}"""), " ")
        .trim()
    return ParsedBrowserTargetPrompt(clean, tabs, picked)
}

@Immutable
internal data class BrowserStatus(
    val internalRunning: Boolean = false,
    val extensionConnected: Boolean = false,
    val extensionClients: Int = 0,
    val activeTabId: String = "",
    val viewSource: String = "sandbox",
    val frozen: Boolean = false,
    val tabs: List<BrowserTab> = emptyList(),
    val persistentProfile: Boolean = true,
    val profileExists: Boolean = false,
    val extensionPath: String = "",
    val extensionInstallCmd: String = "modex browser install-extension",
    val installedBrowsers: List<InstalledBrowser> = emptyList(),
    val chromeWebStoreUrl: String = "",
    val extensionVersion: String = "",
    val expectedExtensionVersion: String = "",
    val extensionVersionMismatch: Boolean = false,
) {
    val isLiveBrowser: Boolean
        get() = internalRunning || (extensionConnected && tabs.isNotEmpty())
    val activeTab: BrowserTab?
        get() = tabs.firstOrNull { it.id == activeTabId } ?: tabs.firstOrNull()
    val isActiveTabStreamable: Boolean
        get() = !frozen && (activeTab?.isStreamable ?: internalRunning)
}

internal fun browserBrandLabel(brand: String, source: String): String =
    when (brand.trim().lowercase()) {
        "chrome", "google-chrome" -> "Chrome"
        "brave" -> "Brave"
        "chromium" -> "Chromium"
        "edge", "msedge" -> "Edge"
        "vivaldi" -> "Vivaldi"
        "opera" -> "Opera"
        "internal" -> "Internal"
        else -> if (source == "extension") "Chrome" else "Internal"
    }

@Immutable
internal data class ComputerToolCheck(
    val name: String,
    val available: Boolean,
    val path: String = "",
    val required: Boolean = false,
    val installHint: String = "",
)

@Immutable
internal data class ComputerDiagnostics(
    val os: String = "",
    val ready: Boolean = false,
    val reason: String = "",
    val tools: List<ComputerToolCheck> = emptyList(),
)

@Immutable
internal data class ComputerAppInfo(
    val id: String,
    val preset: String,
    val executable: String,
    val label: String,
    val pid: Int = 0,
    val url: String = "",
)

@Immutable
internal data class ComputerSessionInfo(
    val id: String,
    val mode: String = "virtual_sandbox",
    val state: String = "stopped",
    val display: String = "",
    val width: Int = 1280,
    val height: Int = 720,
    val leaseOwner: String = "none",
    val windowManager: String = "",
    val actionCount: Int = 0,
    val stepCount: Int = 0,
    val viewerCount: Int = 0,
    val streamPaused: Boolean = true,
    val takeoverReason: String = "",
    val apps: List<ComputerAppInfo> = emptyList(),
) {
    val isLive: Boolean get() = state.isNotBlank() && state != "stopped"
    val isTakeover: Boolean get() = state == "takeover"
    val isFrozen: Boolean get() = state == "frozen"
}

@Immutable
internal data class ComputerFrame(
    val seq: Long,
    val sessionId: String,
    val mimeType: String = "image/jpeg",
    val width: Int = 1280,
    val height: Int = 720,
    val dataBase64: String,
    val byteSize: Int = 0,
    val timestampMs: Long = 0L,
)

@Immutable
internal data class ComputerActionEvent(
    val seq: Long,
    val sessionId: String,
    val actor: String,
    val kind: String,
    val x: Int = -1,
    val y: Int = -1,
    val summary: String,
    val thumbnailBase64: String = "",
    val timestampMs: Long = 0L,
    val openedTabId: String = "",
    val tabUrl: String = "",
    val tabTitle: String = "",
    val brand: String = "",
)

@Immutable
internal data class TurnBrowserPreviewState(
    val latestAction: ComputerActionEvent,
    val steps: List<ComputerActionEvent>,
    val liveFrame: ComputerFrame? = null,
    val isLive: Boolean = false,
    val isTakeover: Boolean = false,
    val isFrozen: Boolean = false,
    val title: String = "",
    val host: String = "",
    val brand: String = "chrome",
    val summary: String = "",
    val onOpenComputerView: (() -> Unit)? = null,
    val onTakeOver: (() -> Unit)? = null,
    val onPanicStop: (() -> Unit)? = null,
)

internal fun isBrowserPreviewAction(event: ComputerActionEvent): Boolean =
    event.sessionId.startsWith("ext:") ||
        event.sessionId.startsWith("int:") ||
        event.tabUrl.isNotEmpty() ||
        event.tabTitle.isNotEmpty() ||
        event.brand.isNotEmpty()

internal fun selectBrowserPreviewFilmstrip(
    actions: List<ComputerActionEvent>,
    maxSteps: Int = 4,
): List<ComputerActionEvent> {
    if (maxSteps <= 0) return emptyList()
    val withThumbs = actions
        .filter { isBrowserPreviewAction(it) && it.thumbnailBase64.isNotBlank() }
        .sortedBy { it.timestampMs }
    if (withThumbs.isEmpty()) return emptyList()
    val deduped = mutableListOf<ComputerActionEvent>()
    for (act in withThumbs) {
        val prev = deduped.lastOrNull()
        if (prev != null &&
            prev.sessionId == act.sessionId &&
            prev.kind == act.kind &&
            prev.tabUrl == act.tabUrl &&
            prev.summary == act.summary &&
            prev.thumbnailBase64 == act.thumbnailBase64
        ) {
            continue
        }
        deduped.add(act)
    }
    if (deduped.size <= maxSteps) return deduped
    if (maxSteps == 1) return listOf(deduped.last())
    val lastIdx = deduped.size - 1
    return (0 until maxSteps).map { i ->
        val idx = ((i.toFloat() * lastIdx) / (maxSteps - 1)).roundToInt().coerceIn(0, lastIdx)
        deduped[idx]
    }.distinctBy { it.seq }
}

private fun buildBrowserPreviewState(
    matched: List<ComputerActionEvent>,
    browser: BrowserStatus,
    liveFrame: ComputerFrame? = null,
    isLive: Boolean = false,
    isTakeover: Boolean = false,
    isFrozen: Boolean = false,
): TurnBrowserPreviewState? {
    val filmstrip = selectBrowserPreviewFilmstrip(matched, maxSteps = 4)
    val latest = matched.lastOrNull() ?: return null
    val tab = browser.tabs.firstOrNull { it.id == latest.sessionId }
    val rawUrl = latest.tabUrl.ifBlank { tab?.url.orEmpty() }
    val title = browserTabDisplayName(
        title = latest.tabTitle.ifBlank { tab?.title.orEmpty() },
        url = rawUrl,
        fallback = latest.sessionId,
    )
    val brand = latest.brand.ifBlank {
        tab?.brand.orEmpty().ifBlank {
            if (latest.sessionId.startsWith("ext:")) "chrome" else "internal"
        }
    }
    return TurnBrowserPreviewState(
        latestAction = latest,
        steps = filmstrip,
        liveFrame = liveFrame,
        isLive = isLive,
        isTakeover = isTakeover,
        isFrozen = isFrozen,
        title = title,
        host = compactBrowserHost(rawUrl),
        brand = brand,
        summary = latest.summary,
    )
}

private val COMPUTER_USE_TOOL_KEYWORDS = listOf(
    "modex-computer",
    "[modex browser target]",
    "[modex picked element]",
    "@tab:",
    "browser_observe",
    "browser_click",
    "browser_type",
    "browser_batch",
    "browser_key",
    "browser_scroll",
    "browser_navigate",
    "browser_wait",
    "browser_select",
    "browser_fill_form",
    "browser_upload",
    "browser_console",
    "browser_network",
    "browser_tabs",
    "browser_open",
    "computer_observe",
    "computer_click",
    "computer_type",
    "computer_key",
    "computer_scroll",
    "computer_start_sandbox",
    "computer_launch_app",
    "computer_request_takeover",
)

internal fun isComputerUseToolText(text: String): Boolean {
    if (text.isBlank()) return false
    val low = text.lowercase()
    return COMPUTER_USE_TOOL_KEYWORDS.any { it in low }
}

internal fun turnBundleUsesComputer(bundle: TurnActivityBundle): Boolean {
    if (isComputerUseToolText(bundle.promptEntry?.text.orEmpty())) return true
    return bundle.steps.any { step ->
        isComputerUseToolText(step.title) ||
            isComputerUseToolText(step.commandText) ||
            isComputerUseToolText(step.entry.activity)
    }
}

internal fun resolveTurnBrowserPreviews(
    bundles: Collection<TurnActivityBundle>,
    actions: List<ComputerActionEvent>,
    browser: BrowserStatus,
): Map<String, TurnBrowserPreviewState> {
    if (bundles.isEmpty() || actions.isEmpty()) return emptyMap()
    val browserActions = actions.filter { isBrowserPreviewAction(it) && it.thumbnailBase64.isNotBlank() }
        .sortedBy { it.timestampMs }
    if (browserActions.isEmpty()) return emptyMap()

    val ordered = bundles.mapNotNull { b ->
        val startMs = b.promptEntry?.startedAtMs ?: b.steps.mapNotNull { it.startedAtMs }.minOrNull()
        if (startMs == null || startMs <= 0L) null else b to startMs
    }.sortedBy { it.second }
    if (ordered.isEmpty()) return emptyMap()

    val out = linkedMapOf<String, TurnBrowserPreviewState>()
    for (i in ordered.indices) {
        val (bundle, startMs) = ordered[i]
        if (!turnBundleUsesComputer(bundle)) continue
        val nextStartMs = ordered.getOrNull(i + 1)?.second
        val upperMs = when {
            nextStartMs != null -> nextStartMs - 1L
            bundle.running -> Long.MAX_VALUE
            bundle.promptEntry?.durationMs != null -> startMs + bundle.promptEntry.durationMs + 5_000L
            else -> bundle.steps.mapNotNull { s ->
                val st = s.startedAtMs ?: return@mapNotNull null
                st + (s.durationMs ?: 0L)
            }.maxOrNull()?.plus(5_000L) ?: (startMs + 60_000L)
        }
        val matched = browserActions.filter { it.timestampMs in startMs..upperMs }
        buildBrowserPreviewState(matched, browser)?.let { out[bundle.turnKey] = it }
    }
    return out
}

internal fun resolveLiveBrowserPreview(
    state: ComputerUseUiState,
    liveWork: ChatEntry?,
    turnUsesBrowser: Boolean = true,
    onOpenComputerView: () -> Unit,
    onTakeOver: () -> Unit,
    onPanicStop: () -> Unit,
): TurnBrowserPreviewState? {
    if (!turnUsesBrowser || state.browser.frozen || state.session?.isFrozen == true) return null
    val startMs = liveWork?.startedAtMs ?: return null
    if (startMs <= 0L) return null
    val matched = state.recentActions
        .filter { isBrowserPreviewAction(it) && it.timestampMs >= startMs }
        .sortedBy { it.timestampMs }
    val latest = matched.lastOrNull() ?: return null
    val stoppedAfter = state.recentActions.any {
        it.kind == "panic_stop" && it.timestampMs >= latest.timestampMs
    }
    if (stoppedAfter) return null
    if (latest.sessionId.startsWith("ext:")) {
        val tab = state.browser.tabs.firstOrNull { it.id == latest.sessionId }
        if (tab == null || !tab.isStreamable) return null
    } else if (latest.sessionId.startsWith("int:")) {
        if (!state.browser.internalRunning) return null
    }
    val activeFrame = state.frame?.takeIf {
        it.sessionId.startsWith("ext:") || it.sessionId.startsWith("int:")
    }
    val base = buildBrowserPreviewState(
        matched = matched,
        browser = state.browser,
        liveFrame = activeFrame?.takeIf { it.sessionId == latest.sessionId } ?: activeFrame,
        isLive = true,
        isTakeover = state.browserTakeover || state.session?.isTakeover == true,
        isFrozen = false,
    )
    return base?.copy(
        onOpenComputerView = onOpenComputerView,
        onTakeOver = onTakeOver,
        onPanicStop = onPanicStop,
    )
}

@Immutable
internal data class ComputerTakeoverAlert(
    val sessionId: String,
    val reason: String,
    val timestampMs: Long = 0L,
)

@Immutable
internal data class ComputerMcpAgentStatus(
    val agent: String,
    val label: String,
    val installed: Boolean = false,
    val registered: Boolean = false,
    val disabled: Boolean = false,
    val needsUpdate: Boolean = false,
    val configPath: String = "",
    val error: String = "",
)

@Immutable
internal data class ComputerUseUiState(
    val loading: Boolean = false,
    val busy: Boolean = false,
    val error: String = "",
    val configWarning: String = "",
    val config: ComputerConfig = ComputerConfig(),
    val diagnostics: ComputerDiagnostics = ComputerDiagnostics(),
    val session: ComputerSessionInfo? = null,
    val browser: BrowserStatus = BrowserStatus(),
    val browserTakeover: Boolean = false,
    val mcpCommand: String = "",
    val mcpAgents: List<ComputerMcpAgentStatus> = emptyList(),
    val frame: ComputerFrame? = null,
    val recentActions: List<ComputerActionEvent> = emptyList(),
    val takeoverAlert: ComputerTakeoverAlert? = null,
    val watching: Boolean = false,
    val lastClipboardText: String = "",
    val browserConnectNotice: String = "",
    val mcpRegisterNotice: String = "",
    val hasLoadedStatus: Boolean = false,
    val pickedElements: List<PickedBrowserElement> = emptyList(),
    val pickingElement: Boolean = false,
)

@Immutable
internal data class ComputerUseBindings(
    val supported: Boolean = false,
    val connected: Boolean = false,
    val state: ComputerUseUiState = ComputerUseUiState(),
    val onRefreshStatus: () -> Unit = {},
    val onUpdateConfig: (JSONObject) -> Unit = {},
    val onStartSandbox: () -> Unit = {},
    val onStopSandbox: (String) -> Unit = {},
    val onLaunchApp: (String, String) -> Unit = { _, _ -> },
    val onFetchFrame: (Boolean) -> Unit = {},
    val onSetWatching: (Boolean, Boolean) -> Unit = { _, _ -> },
    val onSendInput: (JSONObject) -> Unit = {},
    val onSetTakeover: (Boolean, String) -> Unit = { _, _ -> },
    val onPanicStop: (Boolean) -> Unit = {},
    val onClipboardGet: () -> Unit = {},
    val onClipboardSet: (String) -> Unit = {},
    val onStartInternalBrowser: (String) -> Unit = {},
    val onStopInternalBrowser: () -> Unit = {},
    val onOpenBrowserTab: (String, String) -> Unit = { _, _ -> },
    val onSelectBrowserTab: (String) -> Unit = {},
    val onAttachBrowserTab: (String) -> Unit = {},
    val onNavigateBrowserTab: (String, String) -> Unit = { _, _ -> },
    val onCloseBrowserTab: (String) -> Unit = {},
    val onClearBrowserProfile: () -> Unit = {},
    val onSetViewSource: (String, String) -> Unit = { _, _ -> },
    val onPickBrowserElement: (Int, Int, String) -> Unit = { _, _, _ -> },
    val onRemovePickedElement: (String) -> Unit = {},
    val onClearPickedElements: () -> Unit = {},
    val onDismissTakeoverAlert: () -> Unit = {},
    val onOpenComputerView: () -> Unit = {},
    val onOpenHostSettings: () -> Unit = {},
    val openPaneNonce: Int = 0,
)

internal fun parseComputerConfig(obj: JSONObject?): ComputerConfig {
    if (obj == null) return ComputerConfig()
    return ComputerConfig(
        enabled = obj.optBoolean("enabled", false),
        width = obj.optInt("width", 1280),
        height = obj.optInt("height", 720),
        idleTimeoutSec = obj.optInt("idle_timeout_sec", 900),
        maxStepsPerTurn = obj.optInt("max_steps_per_turn", 60),
        rateLimitPerSec = obj.optInt("rate_limit_per_sec", 6),
        useWindowManager = obj.optBoolean("use_window_manager", true),
        streamMaxFps = obj.optInt("stream_max_fps", 6),
        streamIdleFps = obj.optInt("stream_idle_fps", 1),
        streamJpegQuality = obj.optInt("stream_jpeg_quality", 68),
        maxFrameBytes = obj.optInt("max_frame_bytes", 153600),
        persistentBrowserProfile = obj.optBoolean("persistent_browser_profile", true),
        browserExtensionEnabled = obj.optBoolean("browser_extension_enabled", true),
        domainDenylist = parseStringList(obj.optJSONArray("domain_denylist")),
        domainAllowlist = parseStringList(obj.optJSONArray("domain_allowlist")),
        autoTakeoverSensitive = obj.optBoolean("auto_takeover_sensitive", true),
        extensionTabCloseAction = normalizeExtensionTabCloseAction(obj.optString("extension_tab_close_action")),
    )
}

private fun parseStringList(arr: JSONArray?): List<String> {
    if (arr == null) return emptyList()
    return buildList {
        for (i in 0 until arr.length()) {
            val s = arr.optString(i).trim()
            if (s.isNotEmpty()) add(s)
        }
    }
}

internal fun parseBrowserStatus(obj: JSONObject?): BrowserStatus {
    if (obj == null) return BrowserStatus()
    val arr = obj.optJSONArray("tabs") ?: JSONArray()
    val tabs = buildList {
        for (i in 0 until arr.length()) {
            val t = arr.optJSONObject(i) ?: continue
            val id = t.optString("id").trim()
            val slug = t.optString("slug").trim()
            if (id.isEmpty() || slug.isEmpty()) continue
            val source = if (t.optString("source") == "extension") "extension" else "internal"
            val rawBrand = t.optString("brand").trim().lowercase()
            add(
                BrowserTab(
                    id = id,
                    source = source,
                    brand = rawBrand.ifEmpty { if (source == "extension") "chrome" else "internal" },
                    slug = slug,
                    marker = t.optString("marker").trim().ifEmpty { "@tab:$slug" },
                    title = t.optString("title").trim(),
                    url = t.optString("url").trim(),
                    shared = t.optBoolean("shared", false),
                    attached = t.optBoolean("attached", false),
                    active = t.optBoolean("active", false),
                ),
            )
        }
    }
    val browsersArr = obj.optJSONArray("installed_browsers") ?: JSONArray()
    val installedBrowsers = buildList {
        for (i in 0 until browsersArr.length()) {
            val b = browsersArr.optJSONObject(i) ?: continue
            val bid = b.optString("id").trim()
            val bname = b.optString("name").trim()
            if (bid.isEmpty() || bname.isEmpty()) continue
            add(
                InstalledBrowser(
                    id = bid,
                    name = bname,
                    binary = b.optString("binary").trim(),
                    manifestInstalled = b.optBoolean("manifest_installed", false),
                    connected = b.optBoolean("connected", false),
                    tabCount = b.optInt("tab_count", 0),
                ),
            )
        }
    }
    return BrowserStatus(
        internalRunning = obj.optBoolean("internal_running", false),
        extensionConnected = obj.optBoolean("extension_connected", false),
        extensionClients = obj.optInt("extension_clients", 0),
        activeTabId = obj.optString("active_tab_id").trim(),
        viewSource = if (obj.optString("view_source") == "browser") "browser" else "sandbox",
        frozen = obj.optBoolean("frozen", false),
        tabs = tabs,
        persistentProfile = obj.optBoolean("persistent_profile", true),
        profileExists = obj.optBoolean("profile_exists", false),
        extensionPath = obj.optString("extension_path").trim(),
        extensionInstallCmd = obj.optString("extension_install_cmd").trim().ifEmpty { "modex browser install-extension" },
        installedBrowsers = installedBrowsers,
        chromeWebStoreUrl = obj.optString("chrome_web_store_url").trim(),
        extensionVersion = obj.optString("extension_version").trim(),
        expectedExtensionVersion = obj.optString("expected_extension_version").trim(),
        extensionVersionMismatch = obj.optBoolean("extension_version_mismatch", false),
    )
}

internal fun browserTabsToPromptReferences(tabs: List<BrowserTab>): List<PromptReference> =
    tabs.map { tab ->
        val resolvedBrand = tab.brand.trim().lowercase().ifEmpty {
            if (tab.source == "extension") "chrome" else "internal"
        }
        PromptReference(
            kind = "browser_tab",
            name = tab.slug,
            path = "tab://${tab.id}",
            title = tab.title.ifBlank { tab.url.ifBlank { tab.slug } },
            description = tab.url,
            scope = browserBrandLabel(resolvedBrand, tab.source),
            pluginId = resolvedBrand,
            enabled = true,
            marker = tab.marker,
        )
    }

internal fun matchesPromptReferenceQuery(ref: PromptReference, query: String): Boolean {
    if (query.isBlank()) return true
    if (ref.kind == "browser_tab") {
        val trimmed = query.trim()
        if (trimmed.equals("tab", ignoreCase = true) || trimmed.equals("tab:", ignoreCase = true)) {
            return true
        }
        val clean = if (trimmed.startsWith("tab:", ignoreCase = true)) trimmed.substring(4) else trimmed
        return clean.isEmpty() ||
            listOf(ref.name, ref.title, ref.description, ref.scope, ref.marker).any { it.contains(clean, ignoreCase = true) } ||
            ref.marker.contains(trimmed, ignoreCase = true)
    }
    return listOf(ref.name, ref.title, ref.description, ref.scope, ref.pluginId, ref.marker).any {
        it.contains(query, ignoreCase = true)
    }
}

internal fun parseComputerDiagnostics(obj: JSONObject?): ComputerDiagnostics {
    if (obj == null) return ComputerDiagnostics()
    val arr = obj.optJSONArray("tools") ?: JSONArray()
    val tools = buildList {
        for (i in 0 until arr.length()) {
            val t = arr.optJSONObject(i) ?: continue
            val name = t.optString("name").trim()
            if (name.isEmpty()) continue
            add(
                ComputerToolCheck(
                    name = name,
                    available = t.optBoolean("available", false),
                    path = t.optString("path").trim(),
                    required = t.optBoolean("required", false),
                    installHint = t.optString("install_hint").trim(),
                ),
            )
        }
    }
    return ComputerDiagnostics(
        os = obj.optString("os").trim(),
        ready = obj.optBoolean("ready", false),
        reason = obj.optString("reason").trim(),
        tools = tools,
    )
}

internal fun parseComputerSession(obj: JSONObject?): ComputerSessionInfo? {
    if (obj == null) return null
    val id = obj.optString("id").trim()
    if (id.isEmpty()) return null
    val state = obj.optString("state").trim().ifEmpty { "stopped" }
    val appsArr = obj.optJSONArray("apps") ?: JSONArray()
    val apps = buildList {
        for (i in 0 until appsArr.length()) {
            val a = appsArr.optJSONObject(i) ?: continue
            val aid = a.optString("id").trim()
            if (aid.isEmpty()) continue
            add(
                ComputerAppInfo(
                    id = aid,
                    preset = a.optString("preset").trim(),
                    executable = a.optString("executable").trim(),
                    label = a.optString("label").trim(),
                    pid = a.optInt("pid", 0),
                    url = a.optString("url").trim(),
                ),
            )
        }
    }
    return ComputerSessionInfo(
        id = id,
        mode = obj.optString("mode", "virtual_sandbox").trim(),
        state = state,
        display = obj.optString("display").trim(),
        width = obj.optInt("width", 1280),
        height = obj.optInt("height", 720),
        leaseOwner = obj.optString("lease_owner", "none").trim(),
        windowManager = obj.optString("window_manager").trim(),
        actionCount = obj.optInt("action_count", 0),
        stepCount = obj.optInt("step_count", 0),
        viewerCount = obj.optInt("viewer_count", 0),
        streamPaused = obj.optBoolean("stream_paused", true),
        takeoverReason = obj.optString("takeover_reason").trim(),
        apps = apps,
    )
}

internal fun parseComputerFrame(obj: JSONObject?): ComputerFrame? {
    if (obj == null) return null
    val b64 = obj.optString("data_base64").trim()
    if (b64.isEmpty()) return null
    return ComputerFrame(
        seq = obj.optLong("seq", 0L),
        sessionId = obj.optString("session_id").trim(),
        mimeType = obj.optString("mime_type", "image/jpeg").trim().ifEmpty { "image/jpeg" },
        width = obj.optInt("width", 1280),
        height = obj.optInt("height", 720),
        dataBase64 = b64,
        byteSize = obj.optInt("byte_size", 0),
        timestampMs = obj.optLong("timestamp_ms", 0L),
    )
}

internal fun parseComputerActionEvent(obj: JSONObject?): ComputerActionEvent? {
    if (obj == null) return null
    val seq = obj.optLong("seq", -1L)
    if (seq < 0L) return null
    return ComputerActionEvent(
        seq = seq,
        sessionId = obj.optString("session_id").trim(),
        actor = obj.optString("actor", "agent").trim(),
        kind = obj.optString("kind").trim(),
        x = obj.optInt("x", -1),
        y = obj.optInt("y", -1),
        summary = obj.optString("summary").trim(),
        thumbnailBase64 = obj.optString("thumbnail_base64").trim(),
        timestampMs = obj.optLong("timestamp_ms", 0L),
        openedTabId = obj.optString("opened_tab_id").trim(),
        tabUrl = obj.optString("tab_url").trim(),
        tabTitle = obj.optString("tab_title").trim(),
        brand = obj.optString("brand").trim(),
    )
}

internal fun parseComputerTakeoverAlert(obj: JSONObject?): ComputerTakeoverAlert? {
    if (obj == null) return null
    val reason = obj.optString("reason").trim().ifEmpty { "Human assistance requested" }
    return ComputerTakeoverAlert(
        sessionId = obj.optString("session_id").trim(),
        reason = reason,
        timestampMs = obj.optLong("timestamp_ms", 0L),
    )
}

internal fun parseComputerMcpAgents(arr: JSONArray?): List<ComputerMcpAgentStatus> {
    if (arr == null) return emptyList()
    return buildList {
        for (i in 0 until arr.length()) {
            val a = arr.optJSONObject(i) ?: continue
            val agent = a.optString("agent").trim()
            val label = a.optString("label").trim()
            if (agent.isEmpty() || label.isEmpty()) continue
            add(
                ComputerMcpAgentStatus(
                    agent = agent,
                    label = label,
                    installed = a.optBoolean("installed", false),
                    registered = a.optBoolean("registered", false),
                    disabled = a.optBoolean("disabled", false),
                    needsUpdate = a.optBoolean("needs_update", false),
                    configPath = a.optString("config_path").trim(),
                    error = a.optString("error").trim(),
                ),
            )
        }
    }
}

internal fun parseComputerStatus(obj: JSONObject?): ComputerUseUiState? {
    if (obj == null) return null
    val cfgObj = obj.optJSONObject("config") ?: return null
    val diagObj = obj.optJSONObject("diagnostics") ?: return null
    val actionsArr = obj.optJSONArray("recent_actions") ?: JSONArray()
    val actions = buildList {
        for (i in 0 until actionsArr.length()) {
            parseComputerActionEvent(actionsArr.optJSONObject(i))?.let(::add)
        }
    }.takeLast(MAX_COMPUTER_ACTIONS)
    val mcpObj = obj.optJSONObject("mcp_command")
    val mcpCmd = if (mcpObj != null) {
        val cmd = mcpObj.optString("command").trim()
        val argsArr = mcpObj.optJSONArray("args") ?: JSONArray()
        val args = (0 until argsArr.length()).mapNotNull { argsArr.optString(it).takeIf(String::isNotBlank) }
        if (cmd.isNotEmpty()) (listOf(cmd) + args).joinToString(" ") else ""
    } else ""
    val sess = parseComputerSession(obj.optJSONObject("session"))?.takeIf { it.isLive }
    return ComputerUseUiState(
        config = parseComputerConfig(cfgObj),
        configWarning = obj.optString("config_warning").trim(),
        diagnostics = parseComputerDiagnostics(diagObj),
        session = sess,
        browser = parseBrowserStatus(obj.optJSONObject("browser")),
        mcpCommand = mcpCmd,
        mcpAgents = parseComputerMcpAgents(obj.optJSONArray("mcp_agents")),
        recentActions = actions,
        hasLoadedStatus = true,
    )
}

/**
 * Maps a raw tap coordinate inside a [ContentScale.Fit] viewport into normalized 0..1000
 * coordinates of the underlying frame. Returns null if the tap lands on letterbox bars.
 */
internal fun mapViewportTapToNorm(
    tapX: Float,
    tapY: Float,
    viewWidth: Float,
    viewHeight: Float,
    frameWidth: Int,
    frameHeight: Int,
): Pair<Int, Int>? {
    if (viewWidth <= 0f || viewHeight <= 0f || frameWidth <= 0 || frameHeight <= 0) return null
    val viewAspect = viewWidth / viewHeight
    val frameAspect = frameWidth.toFloat() / frameHeight.toFloat()
    val drawW: Float
    val drawH: Float
    val offsetX: Float
    val offsetY: Float
    if (viewAspect > frameAspect) {
        drawH = viewHeight
        drawW = viewHeight * frameAspect
        offsetX = (viewWidth - drawW) * 0.5f
        offsetY = 0f
    } else {
        drawW = viewWidth
        drawH = viewWidth / frameAspect
        offsetX = 0f
        offsetY = (viewHeight - drawH) * 0.5f
    }
    if (tapX < offsetX || tapX > offsetX + drawW || tapY < offsetY || tapY > offsetY + drawH) {
        return null
    }
    val nx = (((tapX - offsetX) / drawW) * 1000f).roundToInt().coerceIn(0, 1000)
    val ny = (((tapY - offsetY) / drawH) * 1000f).roundToInt().coerceIn(0, 1000)
    return nx to ny
}
