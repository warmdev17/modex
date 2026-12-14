package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.mutableStateOf
import java.io.File

internal fun Instrumentation.antigravityOptionsSmoke() {
    val result = Bundle()
    var stage = "open model picker"
    val requests = mutableListOf<Pair<String, String>>()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val opus = "Claude Opus 4.6"
        val gemini = "Gemini 3 Pro · Extended context preview model"
        val modeOption = AntigravityOption("mode", "default", linkedMapOf("default" to "Auto", "plan" to "Plan"))
        val options = mutableStateOf(listOf(
            AntigravityOption("model", "a", mapOf("a" to opus, "b" to gemini)),
            AntigravityOption("thought_level", "high", mapOf("low" to "Low", "medium" to "Medium", "high" to "High")),
            modeOption,
        ))
        val settingsLoading = mutableStateOf(false)
        val settingsError = mutableStateOf("")
        val chat = "agy:fixture"
        val invocation = AgentActivity("completed", listOf(AgentTarget("agy-call:one", "Reviewer", "invocationCompleted")))
        runOnMainSync {
            activity.setContent { ModexTheme { Surface {
                ChatWorkspace(
                    host = "fixture", connected = true, connecting = false, selected = chat,
                    threads = listOf(chat), titles = emptyMap(),
                    messages = listOf(ChatEntry(id = "call-fixture", role = "agent_activity", agentActivity = invocation)),
                    busy = false, historyLoading = false, hasMore = false, error = "",
                    sessionModel = "", decisions = emptyList(), answeringDecisionIds = emptySet(),
                    onSelect = {}, onRefresh = {}, onMore = {}, onCreate = { _, _, _ -> },
                    onSend = { _, _, _, _ -> false }, onAnswer = { _, _ -> }, onConnection = {}, onDisconnect = {},
                    sessionAgent = ANTIGRAVITY_AGENT,
                    backendCapabilities = BackendCapabilities.LegacyCodex.copy(sessionOptions = true, sessionModes = true, turnModelOverride = false),
                    agyOptions = options.value,
                    agyOptionsLoading = settingsLoading.value,
                    agyOptionsUncertain = settingsLoading.value || settingsError.value.isNotEmpty(),
                    agyOptionsError = settingsError.value,
                    onRefreshAgyOptions = { settingsError.value = "" },
                    onSetAgyOption = { id, value ->
                        requests += id to value
                        if (id == "model") settingsLoading.value = true
                        else if (value == "medium") settingsError.value = "Settings change unconfirmed. Refresh before sending."
                        else options.value = options.value.map { if (it.id == id) it.copy(current = value) else it }
                    },
                    agentConversation = AgentConversation(),
                    onOpenAgent = { error("Invocations have no child conversation") },
                )
            } } }
        }
        fun node(label: String): AccessibilityNodeInfo? {
            fun walk(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser && (info.text?.toString() == label || info.contentDescription?.toString() == label)) return info
                for (index in 0 until info.childCount) walk(info.getChild(index))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }
        fun await(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 6500
            while (SystemClock.elapsedRealtime() < deadline) {
                node(label)?.let { return it }
                SystemClock.sleep(100)
            }
            error("Missing $label")
        }
        fun awaitSlider(label: String): AccessibilityNodeInfo {
            var target: AccessibilityNodeInfo? = await(label)
            while (target != null && target.rangeInfo == null) target = target.parent
            return target ?: await(label)
        }
        fun tap(label: String) {
            var target = await(label)
            while (!target.isClickable) target = target.parent ?: error("Cannot click $label")
            check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            waitForIdleSync()
        }
        tap("Ask anything")
        tap("Choose model")
        val doneBoundsBefore = Rect().also(await("Done")::getBoundsInScreen)
        val sliderBoundsBefore = Rect().also(await("Effort")::getBoundsInScreen)
        tap(opus)
        await(gemini)
        uiAutomation.takeScreenshot()?.let { image ->
            File(targetContext.filesDir, "model-picker.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        tap(gemini)
        stage = "pending model acknowledgement"
        await("Syncing session settings")
        check(node("Checking session settings…") == null) { "Checking session settings banner should not appear" }
        uiAutomation.takeScreenshot()?.let { image ->
            File(targetContext.filesDir, "model-dialog-no-jump.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        val doneBoundsLoading = Rect().also(await("Done")::getBoundsInScreen)
        val sliderBoundsLoading = Rect().also(await("Effort")::getBoundsInScreen)
        check(doneBoundsLoading.top == doneBoundsBefore.top && doneBoundsLoading.bottom == doneBoundsBefore.bottom) {
            "Modal height jumped while syncing: before=$doneBoundsBefore loading=$doneBoundsLoading"
        }
        check(sliderBoundsLoading.top == sliderBoundsBefore.top && sliderBoundsLoading.bottom == sliderBoundsBefore.bottom) {
            "Slider position jumped while syncing: before=$sliderBoundsBefore loading=$sliderBoundsLoading"
        }
        check(node(gemini) == null)
        check(!awaitSlider("Effort").isEnabled)
        runOnMainSync {
            check(requests == listOf("model" to "b"))
            options.value = listOf(
                options.value.first().copy(current = "b"),
                AntigravityOption("thought_level", "high", mapOf("low" to "Low", "medium" to "Medium", "high" to "Extended")),
                modeOption,
            )
            settingsLoading.value = false
        }
        await("Effort · Extended")
        await(defaultEffortDescription("high"))
        waitForIdleSync()
        val slider = awaitSlider("Effort")
        val bounds = Rect().also(slider::getBoundsInScreen)
        stage = "drag thinking slider at $bounds"
        uiAutomation.takeScreenshot()?.let { image ->
            File(targetContext.filesDir, "model-level.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        val y = bounds.centerY()
        val inset = bounds.width() / 8
        val drag = uiAutomation.executeShellCommand("input swipe ${bounds.right - inset} $y ${bounds.left + inset} $y 750")
        android.os.ParcelFileDescriptor.AutoCloseInputStream(drag).use { it.readBytes() }
        await("Effort · Low")
        await(defaultEffortDescription("low"))
        runOnMainSync { check(requests == listOf("model" to "b", "thought_level" to "low")) }
        stage = "refresh after unconfirmed thinking change"
        check(awaitSlider("Effort").performAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_SET_PROGRESS.id,
            Bundle().apply { putFloat(AccessibilityNodeInfo.ACTION_ARGUMENT_PROGRESS_VALUE, 1f) }))
        await("Settings change unconfirmed. Refresh before sending.")
        tap("Refresh")
        await("Effort · Low")
        stage = "recover an unlisted thinking level"
        runOnMainSync {
            options.value = options.value.map { if (it.id == "thought_level") it.copy(current = "auto") else it }
        }
        tap("Effort · Auto")
        tap("Low")
        await("Effort · Low")
        stage = "close model settings and verify sheet stays open"
        tap("Done")
        tap("Ask anything")
        await("$gemini · Low")
        tap("$gemini · Low")
        await(gemini)
        check(awaitSlider("Effort").isEnabled)
        tap("Done")
        stage = "verify SessionConfigSheet stays open and never jumps during option sync"
        tap("Connection menu")
        await("Connection settings")
        await("Effort")
        await("Mode")
        check(node("Plan") == null) { "Mode section should default collapsed in SessionConfigDrawer" }
        tap("Mode")
        await("Plan")
        val sheetConnBefore = Rect().also(await("Connection settings")::getBoundsInScreen)
        runOnMainSync { settingsLoading.value = true }
        waitForIdleSync()
        check(node("Refresh modes") == null) { "Refresh modes row must not pop in while syncing" }
        val sheetConnLoading = Rect().also(await("Connection settings")::getBoundsInScreen)
        check(sheetConnLoading.top == sheetConnBefore.top && sheetConnLoading.bottom == sheetConnBefore.bottom) {
            "SessionConfigSheet jumped while syncing: before=$sheetConnBefore loading=$sheetConnLoading"
        }
        check(await("Plan").isEnabled) { "Plan row dimmed during normal option sync" }
        runOnMainSync { settingsLoading.value = false }
        waitForIdleSync()
        tap("Model")
        await("Effort · Low")
        tap("Done")
        await("Connection settings")
        uiAutomation.takeScreenshot()?.let { image ->
            File(targetContext.filesDir, "session-sheet-kept-open.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        tap("Done")
        stage = "verify Antigravity orchestrator planner and executor pickers"
        runOnMainSync {
            settingsLoading.value = false
            settingsError.value = ""
            options.value = listOf(
                AntigravityOption(
                    "model",
                    "gemini-pro-orchestrator",
                    linkedMapOf(
                        "gemini-4-neon" to "Gemini 4 Neon",
                        "gemini-pro-orchestrator" to "Orchestrator",
                    ),
                ),
                AntigravityOption(
                    "orchestrator_planner",
                    "Gemini 4 Neon (High)",
                    linkedMapOf(
                        "Gemini 4 Neon (High)" to "Gemini 4 Neon (High)",
                        "Gemini 4 Neon (XHigh)" to "Gemini 4 Neon (XHigh)",
                        "Claude Opus 5.5 (High)" to "Claude Opus 5.5 (High)",
                    ),
                    descriptions = mapOf(
                        "Gemini 4 Neon (High)" to "high",
                        "Gemini 4 Neon (XHigh)" to "xhigh",
                        "Claude Opus 5.5 (High)" to "high",
                    ),
                    groups = mapOf(
                        "Gemini 4 Neon (High)" to "Gemini 4 Neon",
                        "Gemini 4 Neon (XHigh)" to "Gemini 4 Neon",
                        "Claude Opus 5.5 (High)" to "Claude Opus 5.5",
                    ),
                ),
                AntigravityOption(
                    "orchestrator_executor",
                    "Gemini 4 Hydrogen (High)",
                    linkedMapOf(
                        "Gemini 4 Hydrogen (High)" to "Gemini 4 Hydrogen (High)",
                        "Gemini 4 Hydrogen (Low)" to "Gemini 4 Hydrogen (Low)",
                    ),
                    descriptions = mapOf(
                        "Gemini 4 Hydrogen (High)" to "high",
                        "Gemini 4 Hydrogen (Low)" to "low",
                    ),
                    groups = mapOf(
                        "Gemini 4 Hydrogen (High)" to "Gemini 4 Hydrogen",
                        "Gemini 4 Hydrogen (Low)" to "Gemini 4 Hydrogen",
                    ),
                ),
                modeOption,
            )
        }
        waitForIdleSync()
        tap("Ask anything")
        await("Orchestrator · Gemini 4 Neon")
        tap("Orchestrator · Gemini 4 Neon")
        await("Orchestrator")
        await("Planner")
        await("Executor")
        check(node("Orchestrator (Neon)") == null) { "Raw preset label should be collapsed to Orchestrator" }
        check(node("Effort · Unavailable for this model") == null) {
            "Orchestrator model should hide top-level Effort unavailable placeholder"
        }
        uiAutomation.takeScreenshot()?.let { image ->
            File(targetContext.filesDir, "agy-orchestrator-options.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        tap("Gemini 4 Neon")
        tap("Claude Opus 5.5")
        await("Claude Opus 5.5")
        check(requests.lastOrNull() == ("orchestrator_planner" to "Claude Opus 5.5 (High)")) {
            "Planner switch did not emit orchestrator_planner: ${requests.toList()}"
        }
        tap("Done")
        tap("Ask anything")
        await("Orchestrator · Claude Opus 5.5")
        stage = "verify SessionConfigSheet shows Orchestrator planner subtitle under Model and hides Effort"
        tap("Connection menu")
        await("Connection settings")
        await("Orchestrator · Claude Opus 5.5")
        check(node("Effort") == null) { "SessionConfigSheet should hide Effort row when Orchestrator is active" }
        tap("Done")
        stage = "open agent activity"
        tap("Agents")
        await("Reviewer")
        await("Invocation completed")
        check(node("Open agent conversation") == null)
        result.putString("result", "PASS: Antigravity acknowledged model and thinking choices, read-only invocation status")
        finish(-1, result)
    } catch (failure: Throwable) {
        val calls = requests.toList()
        result.putString("result", "FAIL ($stage, requests=$calls): ${failure.message}")
        finish(0, result)
    }
}
