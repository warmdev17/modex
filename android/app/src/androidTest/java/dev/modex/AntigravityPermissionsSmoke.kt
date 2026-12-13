package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.os.Bundle
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import org.json.JSONObject

internal fun Instrumentation.antigravityPermissionsSmoke() {
    val output = Bundle()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        val command = "printf 'SYNTHETIC_PERMISSION'\nprintf done"
        val workingDirectory = "/workspace/fixture with spaces"
        var decision by mutableStateOf(JSONObject().put("decision_id", "agy-permission")
            .put("method", "item/commandExecution/requestApproval").put("context", JSONObject()
                .put("command", command).put("cwd", workingDirectory).put("kind", "execute")
                .put("reason", "Run fixture command").put("availableDecisions", org.json.JSONArray(listOf("accept", "decline")))))
        var responding by mutableStateOf(false)
        val replies = mutableListOf<String>()
        runOnMainSync {
            activity.setContent { ModexTheme { Surface {
                Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(16.dp)) {
                    InlineDecisionCard(decision, responding, true) { replies += it.getString("decision"); responding = true }
                }
            } } }
        }
        fun nodes(): List<AccessibilityNodeInfo> {
            val result = mutableListOf<AccessibilityNodeInfo>()
            fun visit(n: AccessibilityNodeInfo?) { if (n == null) return; result += n; for (i in 0 until n.childCount) visit(n.getChild(i)) }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            visit(uiAutomation.rootInActiveWindow); return result
        }
        fun control(label: String, enabled: Boolean): AccessibilityNodeInfo {
            val end = System.currentTimeMillis() + 6000
            while (System.currentTimeMillis() < end) {
                val found = nodes().firstOrNull { it.text?.toString() == label || it.contentDescription?.toString() == label }
                if (found != null) {
                    var node: AccessibilityNodeInfo = found
                    while (!node.isClickable) node = node.parent ?: error("Not clickable: $label")
                    if (node.isEnabled == enabled) return node
                }
                Thread.sleep(100)
            }
            error("Missing $label, enabled=$enabled")
        }
        control("Allow once", true)
        check(nodes().any { it.text?.toString() == command }) { "Full command missing" }
        check(nodes().any { it.text?.toString() == workingDirectory }) { "Base working directory missing" }
        check(nodes().any { it.text?.toString() == "execute" }) { "Native action type missing" }
        check(control("Allow once", true).performAction(AccessibilityNodeInfo.ACTION_CLICK))
        waitForIdleSync()
        control("Allow once", false); control("Decline", false)
        runOnMainSync {
            check(replies == listOf("accept"))
            decision = JSONObject().put("decision_id", "agy-incomplete").put("method", "item/commandExecution/requestApproval")
                .put("context", JSONObject().put("reason", "Review this request in the native terminal.")
                    .put("availableDecisions", org.json.JSONArray(listOf("decline"))))
            responding = false
        }
        control("Decline", true)
        check(nodes().none { it.text?.toString() == "Allow once" }) { "Incomplete command offered Allow once" }
        check(control("Decline", true).performAction(AccessibilityNodeInfo.ACTION_CLICK))
        waitForIdleSync()
        runOnMainSync {
            check(replies == listOf("accept", "decline"))
            decision = JSONObject().put("decision_id", "agy-file-diff").put("method", "item/fileChange/requestApproval")
                .put("context", JSONObject()
                    .put("reason", "Edit source file")
                    .put("autoReview", "Sensitive file edit")
                    .put("changes", org.json.JSONArray().put(
                        JSONObject().put("path", "src/Main.kt").put("diff", "@@ -1,2 +1,2 @@\n-val a = 1\n+val a = 2\n")
                    ))
                    .put("availableDecisions", org.json.JSONArray(listOf("accept", "decline"))))
            responding = false
        }
        control("Allow once", true)
        check(nodes().any { it.text?.toString() == "Sensitive file edit" }) { "Auto-review trigger missing" }
        check(nodes().any { it.text?.toString() == "Main.kt" }) { "File diff card header missing" }
        waitForIdleSync()
        android.os.SystemClock.sleep(250)
        uiAutomation.takeScreenshot()?.let { image ->
            java.io.File(targetContext.filesDir, "agy-approval-diff.png").outputStream().use {
                image.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            image.recycle()
        }
        check(control("Allow once", true).performAction(AccessibilityNodeInfo.ACTION_CLICK))
        waitForIdleSync()
        runOnMainSync { check(replies == listOf("accept", "decline", "accept")) }
        output.putString("result", "PASS: complete native command/file diff/auto-review, pending controls and decline-only incomplete context")
        finish(-1, output)
    } catch (failure: Throwable) {
        output.putString("result", "FAIL: ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, output)
    }
}
