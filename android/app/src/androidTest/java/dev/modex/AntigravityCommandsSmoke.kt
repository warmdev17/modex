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
            drafts.update("agy:commands", PromptDraft("Keep this draft"))
            activity.setContent { ModexTheme { Surface { ChatWorkspace(
                host = "Commands fixture", connected = true, connecting = false, selected = "agy:commands",
                threads = listOf("agy:commands"), titles = mapOf("agy:commands" to "Commands fixture"), messages = emptyList(),
                busy = false, historyLoading = false, hasMore = false, error = "", sessionSettings = "", sessionModel = "fixture-model",
                decisions = emptyList(), answeringDecisionIds = emptySet(), onSelect = {}, onRefresh = {}, onMore = {}, onCreate = { _, _, _ -> },
                onSend = { text, _, _, _ -> sent += text; false }, onAnswer = { _, _ -> }, onConnection = {}, onDisconnect = {},
                sessionAgent = runtime, backendCapabilities = host,
                sessionCapabilities = runtimeCapabilities(host, emptyList(), runtime), promptDrafts = drafts,
                nativeCommands = listOf(NativeCommand("plan", "Plan first"), NativeCommand("skill:review", "Review changes")),
                onRefreshCommands = { refreshes++ }
            ) } } }
        }
        fun nodes(): List<AccessibilityNodeInfo> {
            val result = mutableListOf<AccessibilityNodeInfo>()
            fun visit(node: AccessibilityNodeInfo?) { if (node == null) return; result += node; for (i in 0 until node.childCount) visit(node.getChild(i)) }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            visit(uiAutomation.rootInActiveWindow); return result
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
        click("Attach files")
        click("Commands & skills")
        await("Search commands")
        File(targetContext.getExternalFilesDir(null), "agy-commands-preview.png").outputStream().use {
            check(uiAutomation.takeScreenshot().compress(Bitmap.CompressFormat.PNG, 100, it))
        }
        click("Select command plan")
        runOnMainSync { check(refreshes == 1 && sent.isEmpty()); check(drafts["agy:commands"]?.text == "/plan Keep this draft") }
        click("Attach files")
        click("Commands & skills")
        click("Select command skill:review")
        runOnMainSync { check(sent.isEmpty()); check(drafts["agy:commands"]?.text == "/skill:review Keep this draft") }
        click("Send message")
        runOnMainSync { check(sent == listOf("/skill:review Keep this draft")) }
        runOnMainSync { runtime = CODEX_AGENT }
        click("Attach files")
        await("From this phone")
        check(nodes().none { it.text?.toString() == "Commands & skills" }) { "AGY commands leaked into Codex menu" }
        report.putString("preview", "PASS: native commands stage text, preserve draft, and send only on explicit Send")
        sendStatus(0, report); finish(-1, report)
    } catch (failure: Throwable) {
        report.putString("preview", "FAIL: ${failure.javaClass.simpleName}: ${failure.message}")
        sendStatus(0, report); finish(0, report)
    } finally { scope.cancel(); store.clear() }
}
