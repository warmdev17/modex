package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.os.Bundle
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import java.io.File

fun Instrumentation.markdownTableSmoke() {
    val output = Bundle()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        runOnMainSync { activity.setContent {
            ModexTheme {
                Surface {
                    Column(Modifier.padding(16.dp).width(280.dp)) {
                        MarkdownMessage("""
                            | Việc cần làm | Trạng thái |
                            | --- | --- |
                            | Theo dõi | Mở rộng để xem chi tiết, tiến độ và toàn bộ nội dung mà Codex trả về. |
                            | Quyền | Phiên đang chạy |
                        """.trimIndent())
                    }
                }
            }
        } }
        fun find(node: AccessibilityNodeInfo?, label: String): AccessibilityNodeInfo? {
            if (node == null || node.text?.toString() == label) return node
            for (i in 0 until node.childCount) find(node.getChild(i), label)?.let { return it }
            return null
        }
        waitForIdleSync()
        val deadline = System.currentTimeMillis() + 5000
        var right = find(uiAutomation.rootInActiveWindow, "Trạng thái")
        while (right == null && System.currentTimeMillis() < deadline) {
            Thread.sleep(100)
            right = find(uiAutomation.rootInActiveWindow, "Trạng thái")
        }
        val root = uiAutomation.rootInActiveWindow
        val leftBounds = android.graphics.Rect().also { checkNotNull(find(root, "Việc cần làm")).getBoundsInScreen(it) }
        val rightBounds = android.graphics.Rect().also { checkNotNull(right).getBoundsInScreen(it) }
        val density = activity.resources.displayMetrics.density
        check(rightBounds.left - leftBounds.left <= 150 * density) { "Second column is pushed outside its share of the viewport" }
        val screenshot = checkNotNull(uiAutomation.takeScreenshot())
        File(targetContext.filesDir, "markdown-table-narrow.png").outputStream().use {
            screenshot.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
        }
        screenshot.recycle()
        output.putString("result", "PASS: narrow Markdown table")
        finish(-1, output)
    } catch (e: Throwable) {
        output.putString("result", "FAIL: ${e.message}")
        finish(0, output)
    }
}

/** Render-only fixture. No host connection, credentials, or prompt is submitted. */
fun Instrumentation.chatUiSmoke() {
    val output = Bundle()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        var markdown by mutableStateOf("## Ready to build\n\nUse **native Android** with `Jetpack Compose`.\n\n- Keep the session ID\n- Render Markdown cleanly\n\n```kotlin\nval message = \"Hello, Modex\"\nprintln(message)\n```")
        var selected = "fixture-one"
        var attachmentFiles by mutableStateOf(listOf(Attachment("/fixture/reference.png", "reference.png", "image")))
        var phoneChosen = false
        var remoteChosen = false
        var chosenModel by mutableStateOf("gpt-5.6-sol")
        var chosenEffort by mutableStateOf("medium")
        var attempted = ""
        var attemptedModel = ""
        var attemptedEffort = ""
        runOnMainSync { activity.setContent {
            var current by remember { mutableStateOf(selected) }
            ModexTheme { Surface { ChatWorkspace(
                "laptop.local", true, false, current,
                listOf("fixture-one","fixture-two","standalone"), mapOf("standalone" to "Standalone chat", "fixture-one" to "Modex mobile redesign", "fixture-two" to "SSH approval flow"),
                listOf(ChatEntry(role = "You", text = "Make this easier to use on my phone.", status = "interrupted", durationMs = 1200), ChatEntry(role = "Codex", text = markdown)), false, false, false, "", "",
                chosenModel, emptyList(), emptySet(),
                { current = it; selected = it }, {}, {}, { _, _, _ -> }, { text, model, effort, _ -> attempted = text; attemptedModel = model; attemptedEffort = effort; false }, { _, _ -> }, {}, {}, registeredProjects = listOf(RemoteProject("p1", "modex", listOf("/work/modex")), RemoteProject("p2", "other", listOf("/work/other"))), projectMembership = mapOf("fixture-one" to "p1", "fixture-two" to "p2"), threadWorkspaces = mapOf("fixture-one" to "/work/modex", "fixture-two" to "/work/other", "standalone" to "/generated/ssh-x20"), attachments = attachmentFiles, onPhoneFiles = { phoneChosen = true }, onRemoteFiles = { remoteChosen = true }, onRemoveAttachment = { path -> attachmentFiles = attachmentFiles.filter { it.path != path } }, sessionEffort = chosenEffort, onModelChoice = { m, e -> chosenModel = m; chosenEffort = e }, models = listOf(ModelOption("fixture-custom", "Fixture custom", "medium", listOf("low" to "Fast", "medium" to "Balanced", "high" to "Deep")))
            ) } }
        } }
        fun node(label: String): AccessibilityNodeInfo? {
            fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (n == null) return null
                if (n.text?.toString() == label || n.contentDescription?.toString() == label) return n
                for (i in 0 until n.childCount) walk(n.getChild(i))?.let { return it }
                return null
            }
            return walk(uiAutomation.rootInActiveWindow)
        }
        waitForIdleSync()
        val modelDeadline = System.currentTimeMillis() + 5000
        while (node("Choose model") == null && System.currentTimeMillis() < modelDeadline) Thread.sleep(100)
        check(node("Choose model") != null) { "Composer has no model control" }
        fun click(label: String) {
            val deadline = System.currentTimeMillis()+5000
            var n: AccessibilityNodeInfo? = null
            while (n == null && System.currentTimeMillis()<deadline) { n = node(label); if(n == null) Thread.sleep(100) }
            check(n != null) { "Missing $label" }
            while (n != null && !n.isClickable) n = n.parent
            check(n?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) { "Cannot click $label" }
            Thread.sleep(500)
        }
        fun shot(name: String) {
            waitForIdleSync(); Thread.sleep(500)
            val bmp = uiAutomation.takeScreenshot() ?: error("No screenshot")
            File(targetContext.filesDir,name).outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG,100,it) }; bmp.recycle()
        }
        check(node("Interrupted · 1s") != null) { "Interrupted turn displayed as completed" }
        var userMessage = node("Make this easier to use on my phone.")
        while (userMessage != null && !userMessage.isLongClickable) userMessage = userMessage.parent
        check(userMessage?.performAction(AccessibilityNodeInfo.ACTION_LONG_CLICK) == true)
        Thread.sleep(500)
        check(node("Edit") != null && node("Copy") != null && node("Select text") != null)
        android.os.ParcelFileDescriptor.AutoCloseInputStream(uiAutomation.executeShellCommand("input keyevent 4")).use { it.readBytes() }
        Thread.sleep(500)
        check(node("reference.png") != null) { "Attachment chip missing" }
        click("Attach files")
        check(node("From this phone") != null && node("From connected computer") != null) { "Attachment sources missing" }
        shot("attachment-sources.png")
        click("From this phone")
        check(phoneChosen)
        click("Attach files"); click("From connected computer"); check(remoteChosen)
        click("Remove reference.png")
        check(attachmentFiles.isEmpty()) { "Attachment removal failed" }
        shot("chat-mocha.png")
        click("Copy code")
        check(node("Copied") != null)
        Thread.sleep(3500)
        click("Open sessions")
        shot("drawer-mocha.png")
        val projectsDeadline = System.currentTimeMillis() + 5000
        while (node("Projects") == null && System.currentTimeMillis() < projectsDeadline) Thread.sleep(100)
        check(node("Projects") != null) { "Project section missing" }
        check(node("/work/modex") != null) { "Project path missing" }
        check(node("/work/other") != null) { "Second project missing" }
        check(node("ssh-x20") == null && node("/generated/ssh-x20") == null) { "Standalone chat generated a project" }
        shot("drawer-mocha.png")
        click("SSH approval flow")
        runOnMainSync { check(selected == "fixture-two") }
        click("Choose model")
        click("gpt-5.6-sol")
        click("Fixture custom")
        shot("model-reasoning.png")
        val sliderDeadline = System.currentTimeMillis() + 5000
        while (node("Effort") == null && System.currentTimeMillis() < sliderDeadline) Thread.sleep(100)
        val slider = node("Effort") ?: error("Effort slider missing")
        val initialConfirmBounds = android.graphics.Rect().also { node("Use model")!!.getBoundsInScreen(it) }
        val sliderArgs = Bundle().apply { putFloat(AccessibilityNodeInfo.ACTION_ARGUMENT_PROGRESS_VALUE, 2f) }
        check(slider.performAction(AccessibilityNodeInfo.AccessibilityAction.ACTION_SET_PROGRESS.id, sliderArgs))
        waitForIdleSync(); Thread.sleep(500)
        val changedConfirmBounds = android.graphics.Rect().also { node("Use model")!!.getBoundsInScreen(it) }
        check(initialConfirmBounds == changedConfirmBounds) { "Effort description resized modal: $initialConfirmBounds -> $changedConfirmBounds" }
        click("Use model")
        check(node("Fixture custom · High") != null) { "Queued model is not shown in composer" }
        fun shell(command: String) {
            android.os.ParcelFileDescriptor.AutoCloseInputStream(uiAutomation.executeShellCommand(command)).use { it.readBytes() }
        }
        runOnMainSync { chosenModel = "m"; chosenEffort = "low" }
        waitForIdleSync(); Thread.sleep(500)
        val modelBounds = android.graphics.Rect().also { node("Choose model")!!.getBoundsInScreen(it) }
        val sendBounds = android.graphics.Rect().also { node("Send message")!!.getBoundsInScreen(it) }
        check(modelBounds.right < sendBounds.left - 20) { "Model button fills unused composer space" }
        click("Choose model")
        shell("input keyevent 4")
        Thread.sleep(500)
        check(node("Use model") == null && node("Choose model") != null) { "Back did not dismiss model dialog" }
        runOnMainSync { chosenModel = "fixture-custom"; chosenEffort = "high" }
        runOnMainSync { attachmentFiles = listOf(Attachment("/fixture/retry.txt", "retry.txt", "file")) }
        click("Message Codex")
        val field = node("Message Codex") ?: error("Composer inaccessible after focus")
        val bounds = android.graphics.Rect(); field.getBoundsInScreen(bounds)
        shell("input tap ${bounds.centerX()} ${bounds.centerY()}")
        Thread.sleep(500)
        shell("input text Keep%sthis%sdraft")
        Thread.sleep(500)
        click("Send message")
        runOnMainSync {
            check(attempted == "Keep this draft") { "Fixture did not type draft" }
            check(attemptedModel == "fixture-custom")
            check(attemptedEffort == "high") { "Queued reasoning did not reach send" }
            attempted = ""
        }
        click("Send message")
        runOnMainSync { check(attempted == "Keep this draft") { "Rejected send lost draft" }; check(attachmentFiles.single().name == "retry.txt") { "Rejected send lost attachment" } }
        Thread.sleep(700)
        shot("composer-keyboard.png")
        shell("input keyevent 4")
        runOnMainSync { markdown = "## Structured output\n\n| File | Status |\n| --- | --- |\n| MainActivity.kt | Updated |\n\n> Keep the existing session ID.\n\n1. Read **history**\n2. Resume safely\n\n[Documentation](https://example.com)" }
        shot("markdown-table.png")
        check(File(targetContext.filesDir, "markdown-table.png").length() > 0) { "Table screenshot missing" }
        output.putString("result", "PASS: Mocha chat, model control, code copy, drawer selection, rejected-send draft retained, composer focus")
        finish(-1,output)
    } catch (e: Throwable) { output.putString("result","FAIL: ${e.javaClass.simpleName}: ${e.message} at ${e.stackTrace.firstOrNull { it.fileName == "ChatUiSmoke.kt" }}"); finish(0,output) }
}

/** Regression: history arrives after the list has already laid out at its beginning. */
fun Instrumentation.historyScrollSmoke() {
    val output = Bundle()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        var loading by mutableStateOf(false)
        var messages by mutableStateOf(listOf(ChatEntry(role = "You", text = "Old message")))
        var paged by mutableStateOf(false)
        var olderLoading by mutableStateOf(false)
        var olderRequests = 0
        runOnMainSync { activity.setContent { ModexTheme { Surface { ChatWorkspace(
            "fixture", true, false, "history", listOf("history"), emptyMap(),
            messages, false, loading, false, "", "", "fixture-model", emptyList(), emptySet(), {}, {}, {}, { _, _, _ -> }, { _, _, _, _ -> false }, { _, _ -> }, {}, {},
            hasOlderHistory = paged, olderHistoryLoading = olderLoading, onOlderHistory = { olderRequests++; olderLoading = true }
        ) } } } }
        waitForIdleSync(); Thread.sleep(700)
        runOnMainSync { loading = true }
        waitForIdleSync(); Thread.sleep(500)
        runOnMainSync {
            val duplicateId = "assistant-d7601680-3791-4654-b9fd-ac0d77ed8941-11"
            messages = (0..196).map { ChatEntry(id = "history-$it", role = "You", text = "Earlier message $it") } + listOf(
                ChatEntry(duplicateId, "Codex", "Xin chao", turnId = "d7601680-3791-4654-b9fd-ac0d77ed8941"),
                ChatEntry(duplicateId, "Codex", "Toi co the giup gi?", turnId = "d7601680-3791-4654-b9fd-ac0d77ed8941"),
                ChatEntry(id = "history-199", role = "You", text = "LATEST_HISTORY_MARKER"),
            )
            loading = false
        }
        fun visibleMarker(n: AccessibilityNodeInfo?): Boolean {
            if (n == null) return false
            if (n.isVisibleToUser && n.text?.toString()?.endsWith("LATEST_HISTORY_MARKER") == true) return true
            return (0 until n.childCount).any { visibleMarker(n.getChild(it)) }
        }
        val deadline = System.currentTimeMillis() + 5000
        while (!visibleMarker(uiAutomation.rootInActiveWindow) && System.currentTimeMillis() < deadline) Thread.sleep(100)
        check(visibleMarker(uiAutomation.rootInActiveWindow)) {
            fun labels(n: AccessibilityNodeInfo?): String = if (n == null) "null" else "[${n.text}|${n.contentDescription}]" + (0 until n.childCount).joinToString { labels(n.getChild(it)) }
            "History opened at the beginning: ${labels(uiAutomation.rootInActiveWindow)}"
        }
        fun scrollable(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            if (n == null) return null
            if (n.isScrollable) return n
            for (i in 0 until n.childCount) scrollable(n.getChild(i))?.let { return it }
            return null
        }
        repeat(1) {
            check(scrollable(uiAutomation.rootInActiveWindow)?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD) == true) { "Cannot scroll history" }
            Thread.sleep(700)
        }
        check(!visibleMarker(uiAutomation.rootInActiveWindow)) { "Fixture did not scroll to older messages" }
        fun earlierMessage(n: AccessibilityNodeInfo?): String? {
            if (n == null) return null
            if (n.isVisibleToUser && n.text?.toString()?.contains("Earlier message") == true) return n.text.toString()
            for (i in 0 until n.childCount) earlierMessage(n.getChild(i))?.let { return it }
            return null
        }
        val reading = earlierMessage(uiAutomation.rootInActiveWindow) ?: error("No older message visible")
        runOnMainSync { messages = messages + ChatEntry(role = "You", text = "New streaming message") }
        waitForIdleSync(); Thread.sleep(700)
        check(earlierMessage(uiAutomation.rootInActiveWindow) == reading) { "New message stole the older-history position" }
        runOnMainSync { loading = true }
        waitForIdleSync(); Thread.sleep(500)
        runOnMainSync {
            messages = messages.dropLast(1) + ChatEntry(role = "You", text = ("Tall final message\n".repeat(100) + "LATEST_HISTORY_MARKER"))
            loading = false
        }
        val tallDeadline = System.currentTimeMillis() + 5000
        while (!visibleMarker(uiAutomation.rootInActiveWindow) && System.currentTimeMillis() < tallDeadline) Thread.sleep(100)
        check(visibleMarker(uiAutomation.rootInActiveWindow)) { "Reload did not reach tall final message" }
        runOnMainSync { loading = true }
        waitForIdleSync(); Thread.sleep(500)
        runOnMainSync { messages = (0..29).map { ChatEntry(id = "history-$it", role = "You", text = "Earlier message $it") }; paged = true; loading = false }
        waitForIdleSync(); Thread.sleep(700)
        fun freshRoot(): AccessibilityNodeInfo? {
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return uiAutomation.rootInActiveWindow
        }
        runOnMainSync { check(olderRequests == 0) { "History loaded before scrolling near the beginning" } }
        repeat(14) {
            var requested = false
            runOnMainSync { requested = olderRequests > 0 }
            if (!requested) {
                scrollable(freshRoot())?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
                Thread.sleep(700)
            }
        }
        runOnMainSync { check(olderRequests == 1 && olderLoading) { "Expected one automatic request near the top, got $olderRequests" } }
        Thread.sleep(700)
        runOnMainSync { check(olderRequests == 1) { "Duplicate automatic history request" } }
        val anchor = earlierMessage(freshRoot()) ?: error("No reading anchor before prepend")
        runOnMainSync {
            messages = (-10..-1).map { ChatEntry(id = "older-$it", role = "You", text = "Older page $it") } + messages
            olderLoading = false; paged = false
        }
        waitForIdleSync(); Thread.sleep(700)
        check(earlierMessage(freshRoot()) == anchor) { "Automatic prepend lost the reading anchor" }
        output.putString("result", "PASS: async duplicate-ID history, append, tall final message, automatic older loading, duplicate guard and prepend anchor")
        finish(-1, output)
    } catch (e: Throwable) { output.putString("result", "FAIL: ${e.message} at ${e.stackTrace.firstOrNull { it.fileName == "ChatUiSmoke.kt" }}"); finish(0, output) }
}

/** Native command disclosure, driven by the same reducer as live Codex events. */
fun Instrumentation.commandTimelineSmoke() {
    val output = Bundle()
    try {
        val command = "/usr/sbin/bash -lc date"
        val jsonOutput = "{\"ok\": true, \"count\": 42}"
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        var messages by mutableStateOf(listOf(ChatEntry("a", "Codex", "Checking the workspace.")))
        runOnMainSync {
            messages = updateChat(messages, "item/started", org.json.JSONObject().put("item",
                org.json.JSONObject().put("id", "c").put("type", "commandExecution").put("command", command)
                    .put("cwd", "/work").put("status", "inProgress")))
            messages = updateChat(messages, "item/commandExecution/outputDelta", org.json.JSONObject("""{"itemId":"c","delta":"TOOL_OUTPUT_MARKER"}"""))
            activity.setContent { ModexTheme { Surface { ChatWorkspace(
                "fixture", true, false, "tools", listOf("tools"), emptyMap(), messages,
                false, false, false, "", "", "fixture-model", emptyList(), emptySet(), {}, {}, {}, { _, _, _ -> }, { _, _, _, _ -> false }, { _, _ -> }, {}, {}
            ) } } }
        }
        fun node(label: String, n: AccessibilityNodeInfo? = uiAutomation.rootInActiveWindow): AccessibilityNodeInfo? {
            if (n == null) return null
            if (n.isVisibleToUser && (n.text?.toString() == label || n.contentDescription?.toString() == label)) return n
            for (i in 0 until n.childCount) node(label, n.getChild(i))?.let { return it }
            return null
        }
        fun await(label: String): AccessibilityNodeInfo {
            val deadline = System.currentTimeMillis() + 5000
            while (System.currentTimeMillis() < deadline) { node(label)?.let { return it }; Thread.sleep(100) }
            error("Missing $label")
        }
        fun click(label: String) {
            var n: AccessibilityNodeInfo? = await(label)
            while (n != null && !n.isClickable) n = n.parent
            check(n?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) { "Could not toggle $label" }
            Thread.sleep(500)
        }
        fun shot(name: String) {
            val bmp = uiAutomation.takeScreenshot() ?: error("No screenshot")
            File(targetContext.filesDir, name).outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }
        await("Running"); await("Running date…")
        check(node("TOOL_OUTPUT_MARKER") == null) { "Output exposed while collapsed" }
        shot("command-collapsed.png")
        click("Expand command")
        await(command)
        await("TOOL_OUTPUT_MARKER")
        shot("command-expanded.png")
        click("Collapse command")
        val collapseDeadline = System.currentTimeMillis() + 5000
        while (node("TOOL_OUTPUT_MARKER") != null && System.currentTimeMillis() < collapseDeadline) Thread.sleep(100)
        shot("command-recollapsed.png")
        check(node("TOOL_OUTPUT_MARKER") == null) { "Output still exposed after collapse" }
        runOnMainSync { messages = listOf(messages.last().copy(status = "completed", exitCode = 0, text = jsonOutput)) }
        await("Ran date")
        await("Completed · exit 0")
        shot("command-ran.png")
        click("Expand command"); await(jsonOutput)
        shot("command-highlighted.png")
        click("Collapse command")
        runOnMainSync { messages = listOf(messages.last().copy(status = "failed", exitCode = 1)) }
        await("Failed · exit 1")
        runOnMainSync { messages = listOf(messages.last().copy(status = "interrupted", exitCode = 130)) }
        await("Interrupted · exit 130")
        click("Expand command"); await(jsonOutput)
        runOnMainSync {
            val fixtures = listOf(
                """{"id":"read","type":"commandExecution","command":"sed -n 1p Main.kt","status":"completed","commandActions":[{"type":"read","name":"Main.kt"}]}""",
                """{"id":"web","type":"webSearch","query":"Compose documentation"}""",
                """{"id":"edited","type":"fileChange","status":"completed","changes":[{"path":"Main.kt","diff":"@@ -1 +1 @@\n-old\n+new"}]}""",
            )
            messages = fixtures.fold(emptyList()) { timeline, item ->
                updateChat(timeline, "item/completed", org.json.JSONObject("""{"turnId":"fixture","item":$item}"""))
            }
        }
        await("Explored · Read Main.kt")
        await("Searched the web for Compose documentation")
        await("Edited Main.kt")
        click("Expand file diff"); await("@@ -1 +1 @@\n-old\n+new")
        shot("tool-activity-diff.png")
        output.putString("result", "PASS: command lifecycle, exploration, web search and expanded edited file diff")
        finish(-1, output)
    } catch (e: Throwable) { output.putString("result", "FAIL: ${e.message} at ${e.stackTrace.firstOrNull { it.fileName == "ChatUiSmoke.kt" }}"); finish(0, output) }
}

/** Remote picker selection and path navigation, without reading any remote machine. */
fun Instrumentation.remoteFilePickerSmoke() {
    val result = Bundle()
    try {
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        var attached = emptyList<RemoteFile>()
        var previewed: RemoteFile? = null
        var browsed = ""
        var pickerError by mutableStateOf("Could not open fixture.")
        val fillerFiles = (1..30).map { i ->
            val tag = i.toString().padStart(2, '0')
            RemoteFile("modex-0.1.0-dev.$tag.apk", "/work/modex-0.1.0-dev.$tag.apk", false, 1024L * i, modifiedAt = 1_700_000_000L + i * 10L)
        }
        runOnMainSync { activity.setContent { ModexTheme {
            RemoteFilePicker("/work", RemoteDirectory("/work", "/", listOf(
                RemoteFile("src", "/work/src", true, 0, modifiedAt = 1_700_000_050L),
                RemoteFile("notes.txt", "/work/notes.txt", false, 48, modifiedAt = 1_700_000_400L),
                RemoteFile("photo.png", "/work/photo.png", false, 1024, modifiedAt = 1_700_000_999L),
                RemoteFile("huge.zip", "/work/huge.zip", false, MAX_ATTACHMENT_BYTES + 1, modifiedAt = 1_700_000_350L),
            ) + fillerFiles, false), false, pickerError, true, 8, { browsed = it; pickerError = "" }, { attached = it }, {},
                retryPath = "/work/missing", onPreview = { previewed = it })
        } } }
        fun node(label: String): AccessibilityNodeInfo? {
            fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (n == null) return null
                if (n.text?.toString() == label || n.contentDescription?.toString() == label) return n
                for (i in 0 until n.childCount) walk(n.getChild(i))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }
        fun editableNode(): AccessibilityNodeInfo? {
            fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (n == null) return null
                if (n.isEditable) return n
                for (i in 0 until n.childCount) walk(n.getChild(i))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }
        fun click(label: String) {
            val deadline = System.currentTimeMillis() + 5000
            var n = node(label)
            while (n == null && System.currentTimeMillis() < deadline) { Thread.sleep(100); n = node(label) }
            val rect = android.graphics.Rect().also((n ?: error("Missing $label"))::getBoundsInScreen)
            val time = android.os.SystemClock.uptimeMillis()
            for (action in listOf(android.view.MotionEvent.ACTION_DOWN, android.view.MotionEvent.ACTION_UP)) {
                android.view.MotionEvent.obtain(time, android.os.SystemClock.uptimeMillis(), action,
                    rect.exactCenterX(), rect.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
            }
            waitForIdleSync(); Thread.sleep(400)
        }
        click("Retry"); check(browsed == "/work/missing")
        // Verify no dead loading gap when idle (error cleared after Retry).
        val upRect = android.graphics.Rect().also { (node("Up") ?: error("Missing Up")).getBoundsInScreen(it) }
        val srcRect = android.graphics.Rect().also { (node("src") ?: error("Missing src")).getBoundsInScreen(it) }
        val gapDp = (srcRect.top - upRect.bottom) / targetContext.resources.displayMetrics.density
        check(gapDp <= 40f) { "Unexpected dead gap below Up button: ${gapDp}dp" }
        // Scroll halfway down the 34-item list so src & top files leave the viewport, then switch
        // sort to Modified (newest): list MUST jump back to index 0 showing src + photo.png at the top.
        val screenH = targetContext.resources.displayMetrics.heightPixels.toFloat()
        val screenW = targetContext.resources.displayMetrics.widthPixels.toFloat()
        repeat(3) {
            val t0 = android.os.SystemClock.uptimeMillis()
            val down = android.view.MotionEvent.obtain(t0, t0, android.view.MotionEvent.ACTION_DOWN, screenW * 0.5f, screenH * 0.72f, 0)
            sendPointerSync(down); down.recycle()
            for (step in 1..6) {
                val y = screenH * (0.72f - 0.06f * step)
                val move = android.view.MotionEvent.obtain(t0, t0 + step * 18L, android.view.MotionEvent.ACTION_MOVE, screenW * 0.5f, y, 0)
                sendPointerSync(move); move.recycle()
            }
            val up = android.view.MotionEvent.obtain(t0, t0 + 130L, android.view.MotionEvent.ACTION_UP, screenW * 0.5f, screenH * 0.36f, 0)
            sendPointerSync(up); up.recycle()
            waitForIdleSync(); Thread.sleep(250)
        }
        check(node("src") == null) { "Expected scrolled list to move src off-screen before sort change" }
        click("Sort: Name (A–Z)")
        click("Modified (newest)")
        val srcAfterSort = node("src") ?: error("Modified (newest) did not reset scroll back to top (src missing)")
        val photoAfterSort = node("photo.png") ?: error("Modified (newest) did not bring newest photo.png into view at top")
        val notesAfterSort = node("notes.txt") ?: error("Modified (newest) did not bring notes.txt into view near top")
        val photoRect = android.graphics.Rect().also(photoAfterSort::getBoundsInScreen)
        val notesRect = android.graphics.Rect().also(notesAfterSort::getBoundsInScreen)
        val srcTopRect = android.graphics.Rect().also(srcAfterSort::getBoundsInScreen)
        check(srcTopRect.top < photoRect.top && photoRect.top < notesRect.top) {
            "Modified (newest) did not order src < photo.png < notes.txt at top of viewport"
        }
        click("Preview notes.txt")
        check(previewed?.path == "/work/notes.txt" && attached.isEmpty()) { "Preview changed the draft selection" }
        check(node("Attach (0)") != null)
        // Search filters items and Clear search restores them.
        val searchField = editableNode() ?: error("Missing search field")
        check(searchField.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, Bundle().apply {
            putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, "photo")
        }))
        waitForIdleSync(); Thread.sleep(300)
        check(node("photo.png") != null && node("notes.txt") == null) { "Search did not filter remote files" }
        click("Clear search")
        check(node("notes.txt") != null) { "Clear search did not restore remote files" }
        click("notes.txt")
        check(node("Attach (1)") != null) { "Selecting notes.txt did not select exactly one file" }
        click("photo.png")
        check(node("Attach (2)") != null) { "Selecting photo.png did not select a second file" }
        check(node("Over 100 MiB limit") != null)
        click("src"); check(browsed == "/work/src")
        click("Up"); check(browsed == "/")
        val bitmap = uiAutomation.takeScreenshot() ?: error("No picker screenshot")
        File(targetContext.filesDir,"remote-file-picker.png").outputStream().use { bitmap.compress(android.graphics.Bitmap.CompressFormat.PNG,100,it) }; bitmap.recycle()
        click("Attach (2)")
        check(attached.map { it.name } == listOf("notes.txt","photo.png"))
        result.putString("result","PASS: remote picker sort, search, compact layout, multi-selection, folder navigation, oversized-file state and attachment confirmation")
        finish(-1,result)
    } catch(e: Throwable) { result.putString("result","FAIL: remote picker: ${e.message} at ${e.stackTrace.firstOrNull { it.fileName == "ChatUiSmoke.kt" }}"); finish(0,result) }
}
