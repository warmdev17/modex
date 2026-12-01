package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.os.Bundle
import android.graphics.Bitmap
import java.io.File
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import org.json.JSONObject
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel

internal fun Instrumentation.antigravityCommandsSmoke() {
    val report = Bundle()
    val store = SavedHost(targetContext, "commands-smoke-drafts")
    val scope = CoroutineScope(Dispatchers.Main + SupervisorJob())
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val drafts = PromptDrafts(store, scope)
        val sent = mutableListOf<String>()
        var refreshes = 0
        var runtime by mutableStateOf(ANTIGRAVITY_AGENT)
        val host = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_commands"]}"""))
        runOnMainSync {
            drafts.update("agy:commands", PromptDraft(""))
            activity.setContent { ModexTheme { Surface { ChatWorkspace(
                host = "Commands fixture", connected = true, connecting = false, selected = "agy:commands",
                threads = listOf("agy:commands"), titles = mapOf("agy:commands" to "Commands fixture"), messages = emptyList(),
                busy = false, historyLoading = false, hasMore = false, error = "", sessionSettings = "", sessionModel = "fixture-model",
                decisions = emptyList(), answeringDecisionIds = emptySet(), onSelect = {}, onRefresh = {}, onMore = {}, onCreate = { _, _, _ -> },
                onSend = { text, _, _, _ -> sent += text; false }, onAnswer = { _, _ -> }, onConnection = {}, onDisconnect = {},
                sessionAgent = runtime, backendCapabilities = host,
                sessionCapabilities = runtimeCapabilities(host, emptyList(), runtime), promptDrafts = drafts,
                nativeCommands = listOf(
                    NativeCommand("plan", "Switch into structured planning mode with full scope breakdown and risks.", kind = "command"),
                    NativeCommand("compact", "Compact the conversation now (summarize history to free up the context window).", kind = "command"),
                    NativeCommand("schedule", "Run an instruction on a recurring schedule or as a one-time timer.", kind = "command"),
                    NativeCommand("review", "Review recent diffs for correctness, regressions, and edge cases.", kind = "command"),
                    NativeCommand("audit", "Audit repository modules for security, bloat, and missing coverage.", kind = "command"),
                    NativeCommand("deploy", "Run deployment preflight checks and summarize rollout state.", kind = "command"),
                    NativeCommand("archify", "Draw interactive architecture and sequence diagrams grounded in repo evidence.", kind = "skill"),
                    NativeCommand("brainstorming", "Explore intent, tradeoffs, and design approaches before implementation.", kind = "skill"),
                    NativeCommand("verification-before-completion", "Run final verification commands before claiming any task is complete.", kind = "skill"),
                    NativeCommand("ponytail", "Deliver the smallest change that completely solves the user request.", kind = "skill"),
                    NativeCommand("systematic-debugging", "Trace root cause systematically before proposing any code change.", kind = "skill"),
                    NativeCommand("test-driven-development", "Write failing behavioral tests before implementing production logic.", kind = "skill"),
                ),
                onRefreshCommands = { refreshes++ },
            ) } } }
        }
        fun nodes(): List<AccessibilityNodeInfo> {
            val result = mutableListOf<AccessibilityNodeInfo>()
            fun visit(node: AccessibilityNodeInfo?) { if (node == null) return; result += node; for (i in 0 until node.childCount) visit(node.getChild(i)) }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo.apply {
                flags = flags or android.accessibilityservice.AccessibilityServiceInfo.FLAG_RETRIEVE_INTERACTIVE_WINDOWS
            }
            val roots = uiAutomation.windows.mapNotNull { it.root }
            if (roots.isNotEmpty()) roots.forEach(::visit) else visit(uiAutomation.rootInActiveWindow)
            return result
        }
        fun await(label: String): AccessibilityNodeInfo {
            val end = System.currentTimeMillis() + 6000
            while (System.currentTimeMillis() < end) {
                nodes().firstOrNull { it.text?.toString() == label || it.contentDescription?.toString() == label }?.let { return it }
                Thread.sleep(100)
            }
            error("Missing $label")
        }
        fun click(label: String) {
            var node = await(label)
            while (!node.isClickable) node = node.parent ?: error("Not clickable: $label")
            check(node.isEnabled && node.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            waitForIdleSync()
        }
        // 0. Tap idle pill prompt ("Ask anything") -> must keep focus, stay expanded ("Choose model" visible), open IME, and accept input
        await("Voice input")
        var inputNode: AccessibilityNodeInfo? = await("Message Antigravity")
        while (inputNode != null && inputNode.className?.toString() != "android.widget.EditText") inputNode = inputNode.parent
        val idleEditor = inputNode ?: error("Missing EditText for Message Antigravity")
        val inputBounds = android.graphics.Rect().also(idleEditor::getBoundsInScreen)
        val downTime = android.os.SystemClock.uptimeMillis()
        for (action in listOf(android.view.MotionEvent.ACTION_DOWN, android.view.MotionEvent.ACTION_UP)) {
            val ev = android.view.MotionEvent.obtain(downTime, android.os.SystemClock.uptimeMillis(), action, inputBounds.exactCenterX(), inputBounds.exactCenterY(), 0)
            ev.source = android.view.InputDevice.SOURCE_TOUCHSCREEN
            try { check(uiAutomation.injectInputEvent(ev, true)) } finally { ev.recycle() }
        }
        waitForIdleSync()
        Thread.sleep(450)
        await("Choose model")
        var focusedNode: AccessibilityNodeInfo? = await("Message Antigravity")
        while (focusedNode != null && focusedNode.className?.toString() != "android.widget.EditText") focusedNode = focusedNode.parent
        val focusedInput = focusedNode ?: error("Missing expanded EditText")
        check(focusedInput.isFocused) { "Prompt EditText lost focus after expanding from idle pill!" }
        val args = Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "Keep this draft") }
        check(focusedInput.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) { "Could not type into focused prompt" }
        waitForIdleSync()
        runOnMainSync { check(drafts["agy:commands"]?.text == "Keep this draft") { "Draft did not update: ${drafts["agy:commands"]?.text}" } }

        // 0b. Double-tap inside the prompt selects the tapped word quickly
        fun tapAt(x: Float, y: Float) {
            val t = android.os.SystemClock.uptimeMillis()
            for (action in listOf(android.view.MotionEvent.ACTION_DOWN, android.view.MotionEvent.ACTION_UP)) {
                val ev = android.view.MotionEvent.obtain(t, android.os.SystemClock.uptimeMillis(), action, x, y, 0)
                ev.source = android.view.InputDevice.SOURCE_TOUCHSCREEN
                try { check(uiAutomation.injectInputEvent(ev, true)) } finally { ev.recycle() }
            }
        }
        var freshEdit: AccessibilityNodeInfo? = await("Message Antigravity")
        while (freshEdit != null && freshEdit.className?.toString() != "android.widget.EditText") freshEdit = freshEdit.parent
        val editBounds = android.graphics.Rect().also((freshEdit ?: focusedInput)::getBoundsInScreen)
        val wordX = editBounds.left + 48f
        val wordY = editBounds.exactCenterY()
        tapAt(wordX, wordY)
        Thread.sleep(65)
        tapAt(wordX, wordY)
        waitForIdleSync()
        Thread.sleep(250)
        File(targetContext.getExternalFilesDir(null), "double-tap-selection.png").outputStream().use {
            check(uiAutomation.takeScreenshot().compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        // Pressing Backspace once deletes the entire double-tapped word "Keep" (4 chars) -> " this draft".
        sendKeyDownUpSync(android.view.KeyEvent.KEYCODE_DEL)
        waitForIdleSync()
        Thread.sleep(150)
        runOnMainSync { check(drafts["agy:commands"]?.text == " this draft") { "Double-tap + Backspace did not delete the selected word 'Keep': ${drafts["agy:commands"]?.text}" } }
        runOnMainSync { drafts.update("agy:commands", PromptDraft("Keep this draft")) }
        waitForIdleSync()

        // 0c. Tap outside prompt (chat area) -> clears focus and collapses back to compact pill
        val outsideBounds = android.graphics.Rect().also(await("Your workspace.\nWithin reach.")::getBoundsInScreen)
        tapAt(outsideBounds.exactCenterX(), outsideBounds.exactCenterY())
        waitForIdleSync()
        val collapseDeadline = System.currentTimeMillis() + 3000
        while (nodes().any { it.contentDescription?.toString() == "Choose model" } && System.currentTimeMillis() < collapseDeadline) {
            Thread.sleep(100)
        }
        check(nodes().none { it.contentDescription?.toString() == "Choose model" }) { "Prompt did not collapse to compact pill when tapping outside" }
        File(targetContext.getExternalFilesDir(null), "collapsed-after-tap-outside.png").outputStream().use {
            check(uiAutomation.takeScreenshot().compress(Bitmap.CompressFormat.PNG, 100, it))
        }

        fun assertFullComposerBelowPicker(pickerLabel: String) {
            val pickerBounds = android.graphics.Rect().also(await(pickerLabel)::getBoundsInScreen)
            val containerBounds = android.graphics.Rect().also(await("Message input container")::getBoundsInScreen)
            val chooseModelBounds = android.graphics.Rect().also(await("Choose model")::getBoundsInScreen)
            val attachBounds = android.graphics.Rect().also(await("Attach files")::getBoundsInScreen)
            check(containerBounds.top >= pickerBounds.bottom - 2) { "$pickerLabel overlapped composer: picker=$pickerBounds composer=$containerBounds" }
            check(chooseModelBounds.height() > 0 && chooseModelBounds.bottom <= containerBounds.bottom) { "Choose model clipped under $pickerLabel: model=$chooseModelBounds composer=$containerBounds" }
            check(attachBounds.height() > 0 && attachBounds.bottom <= containerBounds.bottom) { "Attach button clipped under $pickerLabel: attach=$attachBounds composer=$containerBounds" }
        }

        // 1. + -> Commands spawns `/` and shows ONLY COMMANDS (hiding skills)
        click("Attach files")
        click("Commands")
        await("COMMANDS")
        check(nodes().none { it.contentDescription?.toString() == "Select command archify" }) { "Skill leaked into Commands picker" }
        assertFullComposerBelowPicker("Commands picker")
        click("Select command plan")
        runOnMainSync { check(refreshes == 1 && sent.isEmpty()); check(drafts["agy:commands"]?.text == "/plan Keep this draft") }

        // 2. + -> Skills spawns `/` and shows ONLY SKILLS (hiding commands)
        click("Attach files")
        click("Skills")
        await("SKILLS")
        check(nodes().none { it.contentDescription?.toString() == "Select command plan" }) { "Command leaked into Skills picker" }
        assertFullComposerBelowPicker("Skills picker")
        File(targetContext.getExternalFilesDir(null), "agy-commands-preview.png").outputStream().use {
            check(uiAutomation.takeScreenshot().compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        click("Select command archify")
        runOnMainSync { check(sent.isEmpty()); check(drafts["agy:commands"]?.text == "/archify Keep this draft") }
        click("Send message")
        runOnMainSync { check(sent == listOf("/archify Keep this draft")) }

        // 3. Codex hides AGY Commands entry
        runOnMainSync { runtime = CODEX_AGENT }
        click("Attach files")
        await("From this phone")
        check(nodes().none { it.text?.toString() == "Commands" }) { "AGY commands leaked into Codex menu" }
        report.putString("preview", "PASS: Commands vs Skills isolation, slash spawn, draft retention, and explicit Send")
        sendStatus(0, report); finish(-1, report)
    } catch (failure: Throwable) {
        report.putString("preview", "FAIL: ${failure.javaClass.simpleName}: ${failure.message}")
        sendStatus(0, report); finish(0, report)
    } finally { scope.cancel(); store.clear() }
}
