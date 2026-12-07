package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.os.Bundle
import android.os.SystemClock
import android.view.InputDevice
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.mutableStateOf

internal fun Instrumentation.createProjectSmoke() {
    val result = Bundle()
    var stage = "setup"
    try {
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity

        val sheetOpen = mutableStateOf(false)
        val connectedState = mutableStateOf(true)
        val reconnectingState = mutableStateOf(false)
        val projectInitState = mutableStateOf(true)
        val createError = mutableStateOf("")
        val projects = mutableStateOf(listOf(RemoteProject("proj_old", "Existing App", listOf("/home/dev/Workspace/existing-app"))))
        val openNewChat = mutableStateOf<Pair<Long, RemoteProject>?>(null)
        val submitted = mutableListOf<List<Any>>()
        val submittedKeys = mutableListOf<String>()

        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        ChatWorkspace(
                            host = "CreateProject fixture",
                            connected = connectedState.value,
                            connecting = reconnectingState.value,
                            reconnecting = reconnectingState.value,
                            selected = "",
                            threads = emptyList(),
                            titles = emptyMap(),
                            messages = emptyList(),
                            busy = false,
                            historyLoading = false,
                            hasMore = false,
                            error = "",
                            sessionSettings = "",
                            sessionModel = "fixture",
                            decisions = emptyList(),
                            answeringDecisionIds = emptySet(),
                            onSelect = {},
                            onRefresh = {},
                            onMore = {},
                            onCreate = { _, _, _ -> },
                            onSend = { _, _, _, _ -> false },
                            onAnswer = { _, _ -> },
                            onConnection = {},
                            onDisconnect = {},
                            chatAgents = listOf(
                                ChatAgent(CODEX_AGENT, "Codex", true),
                                ChatAgent(OPENCODE_AGENT, "OpenCode", true),
                            ),
                            registeredProjects = projects.value,
                            backendCapabilities = BackendCapabilities.LegacyCodex.copy(
                                projectDeletion = true,
                                projectInit = projectInitState.value,
                                agentDiscovery = true,
                                runtimeRouting = true,
                            ),
                            onNewProject = {
                                createError.value = ""
                                sheetOpen.value = true
                            },
                            openNewChatProject = openNewChat.value,
                            onConsumeOpenNewChatProject = { nonce ->
                                if (openNewChat.value?.first == nonce) openNewChat.value = null
                            },
                        )
                        if (shouldKeepCreateProjectSheetOpen(
                                sheetOpen = sheetOpen.value,
                                connected = connectedState.value,
                                connecting = reconnectingState.value,
                                reconnecting = reconnectingState.value,
                                projectInit = projectInitState.value,
                            )
                        ) {
                            CreateProjectSheet(
                                connected = connectedState.value,
                                creating = false,
                                error = createError.value,
                                defaultParentDir = "/home/dev/Workspace",
                                lastParentDir = "",
                                pickedFolder = "",
                                pickedFolderToken = 0L,
                                onClearError = { createError.value = "" },
                                onRefreshDefaults = {},
                                onBrowseFolder = {},
                                onCreate = { name, workspace, createDir, initGit, openChat, key, rememberParent ->
                                    submitted += listOf(name, workspace, createDir, initGit, openChat, rememberParent)
                                    submittedKeys += key
                                    if (workspace.startsWith("/opt/")) {
                                        createError.value = "Permission denied. Choose a folder your host user can write to without sudo."
                                    } else {
                                        val created = RemoteProject("proj_new_1", name, listOf(workspace))
                                        projects.value = projects.value + created
                                        createError.value = ""
                                        sheetOpen.value = false
                                        if (openChat) openNewChat.value = 1L to created
                                    }
                                },
                                onDismiss = { sheetOpen.value = false },
                            )
                        }
                    }
                }
            }
        }

        fun findNode(match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (n == null) return null
                if (match(n)) return n
                for (i in 0 until n.childCount) walk(n.getChild(i))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return walk(uiAutomation.rootInActiveWindow)
        }

        fun awaitText(text: String, contains: Boolean = false): AccessibilityNodeInfo {
            val deadline = System.currentTimeMillis() + 6000
            while (System.currentTimeMillis() < deadline) {
                findNode { n ->
                    val t = n.text?.toString().orEmpty()
                    val d = n.contentDescription?.toString().orEmpty()
                    if (contains) t.contains(text) || d.contains(text) else t == text || d == text
                }?.let { return it }
                Thread.sleep(100)
            }
            error("Missing node '$text' at stage=$stage")
        }

        fun clickText(text: String) {
            var n: AccessibilityNodeInfo? = awaitText(text)
            while (n != null && !n.isClickable) n = n.parent
            check(n?.performAction(AccessibilityNodeInfo.ACTION_CLICK) == true) { "Cannot click $text at stage=$stage" }
            waitForIdleSync()
            Thread.sleep(300)
        }

        fun editables(): List<AccessibilityNodeInfo> {
            val out = mutableListOf<AccessibilityNodeInfo>()
            fun walk(n: AccessibilityNodeInfo?) {
                if (n == null) return
                if (n.isEditable) out += n
                for (i in 0 until n.childCount) walk(n.getChild(i))
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            walk(uiAutomation.rootInActiveWindow)
            return out
        }

        fun setEditable(index: Int, value: String) {
            val fields = editables()
            check(index < fields.size) { "Missing editable[$index], found ${fields.size} at stage=$stage" }
            check(
                fields[index].performAction(
                    AccessibilityNodeInfo.ACTION_SET_TEXT,
                    Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value) },
                ),
            ) { "Cannot set editable[$index] at stage=$stage" }
            waitForIdleSync()
            Thread.sleep(200)
        }

        fun nodeHasLabel(n: AccessibilityNodeInfo?, label: String): Boolean {
            if (n == null) return false
            if (n.contentDescription?.toString() == label || n.text?.toString() == label) return true
            for (i in 0 until n.childCount) {
                val c = n.getChild(i)
                if (c?.contentDescription?.toString() == label || c?.text?.toString() == label) return true
            }
            return false
        }

        fun awaitSwitch(label: String): AccessibilityNodeInfo {
            val deadline = System.currentTimeMillis() + 6000
            while (System.currentTimeMillis() < deadline) {
                findNode { n ->
                    n.isCheckable && nodeHasLabel(n, label)
                }?.let { return it }
                Thread.sleep(100)
            }
            error("Missing switch '$label' at stage=$stage")
        }

        fun swipeHorizontal(startFraction: Float, endFraction: Float, yFraction: Float = 0.5f) {
            val metrics = activity.resources.displayMetrics
            val startX = metrics.widthPixels * startFraction
            val endX = metrics.widthPixels * endFraction
            val y = metrics.heightPixels * yFraction
            val downTime = SystemClock.uptimeMillis()
            val steps = 12
            fun inject(action: Int, x: Float, eventTime: Long) {
                val event = MotionEvent.obtain(downTime, eventTime, action, x, y, 0)
                event.source = InputDevice.SOURCE_TOUCHSCREEN
                try {
                    check(uiAutomation.injectInputEvent(event, true)) { "Swipe inject failed at stage=$stage" }
                } finally {
                    event.recycle()
                }
            }
            inject(MotionEvent.ACTION_DOWN, startX, downTime)
            for (i in 1..steps) {
                val t = i.toFloat() / steps
                SystemClock.sleep(16)
                inject(MotionEvent.ACTION_MOVE, startX + (endX - startX) * t, SystemClock.uptimeMillis())
            }
            SystemClock.sleep(16)
            inject(MotionEvent.ACTION_UP, endX, SystemClock.uptimeMillis())
            waitForIdleSync()
            Thread.sleep(350)
        }

        stage = "swipe-open-and-close-sidebar"
        awaitText("Open sessions")
        swipeHorizontal(0.20f, 0.80f)
        awaitText("Sessions")
        awaitText("PROJECTS")
        awaitText("Expand project Existing App")
        check(findNode { it.text?.toString() == "New project" || it.contentDescription?.toString() == "New project" } == null) {
            "Unexpected duplicate 'New project' button on PROJECTS header"
        }
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(targetContext.filesDir, "ui-sessions.png").outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }
        swipeHorizontal(0.80f, 0.20f)
        awaitText("Open sessions")
        check(findNode { it.text?.toString() == "Sessions" } == null) {
            "Sidebar did not close after left swipe"
        }

        stage = "open-sheet-via-new-chat-picker"
        clickText("Open sessions")
        clickText("Create")
        clickText("New chat")
        awaitText("New conversation")
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(targetContext.filesDir, "ui-new-chat.png").outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }
        clickText("Outside projects")
        clickText("New project…")
        awaitText("Create new")
        awaitText("Existing folder")
        clickText("Cancel")

        stage = "open-sheet-via-plus-menu"
        clickText("Open sessions")
        clickText("Create")
        awaitText("New chat")
        awaitText("New project")
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(targetContext.filesDir, "ui-plus-menu.png").outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }
        clickText("New project")
        awaitText("Create new")
        awaitText("Existing folder")
        val density = activity.resources.displayMetrics.density
        val minTouchPx = (48 * density).toInt() - 1
        val browseNode = awaitText("Browse…").let { n ->
            var cur: AccessibilityNodeInfo? = n
            while (cur != null && !cur.isClickable) cur = cur.parent
            checkNotNull(cur) { "Browse… has no clickable ancestor" }
        }
        val browseBounds = android.graphics.Rect().also(browseNode::getBoundsInScreen)
        check(browseBounds.height() >= minTouchPx && browseBounds.width() >= minTouchPx) {
            "Browse… touch target too small: $browseBounds (min=$minTouchPx)"
        }
        val fieldNodes = editables()
        val parentField = fieldNodes.getOrNull(1)
        check(nodeHasLabel(parentField, "Parent folder")) {
            "Parent folder EditText missing accessibility label: ${parentField?.contentDescription}"
        }
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(targetContext.filesDir, "ui-create-project.png").outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }

        stage = "existing-folder-git-default-off"
        clickText("Existing folder")
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(targetContext.filesDir, "ui-create-project-existing.png").outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }
        val existingGitSwitch = awaitSwitch("Initialize Git")
        check(!existingGitSwitch.isChecked) { "Existing folder mode must default Initialize Git OFF" }
        clickText("Create new")
        val createGitSwitch = awaitSwitch("Initialize Git")
        check(createGitSwitch.isChecked) { "Create new mode must default Initialize Git ON" }

        stage = "type-name-and-preview"
        setEditable(0, "Checkpoint Demo")
        awaitText("/home/dev/Workspace/checkpoint-demo")
        uiAutomation.takeScreenshot()?.let { bmp ->
            java.io.File(targetContext.filesDir, "ui-create-project-filled.png").outputStream().use { bmp.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
            bmp.recycle()
        }

        stage = "permission-denied-inline-preserves-inputs-across-reconnect"
        setEditable(1, "/opt/locked")
        awaitText("/opt/locked/checkpoint-demo")
        clickText("Create project")
        awaitText("Permission denied", contains = true)
        check(sheetOpen.value) { "Sheet closed on permission denied" }
        // Simulate auto-reconnect temporarily resetting backendCapabilities to LegacyCodex (projectInit=false).
        runOnMainSync {
            connectedState.value = false
            reconnectingState.value = true
            projectInitState.value = false
        }
        waitForIdleSync()
        Thread.sleep(200)
        runOnMainSync {
            connectedState.value = true
            reconnectingState.value = false
            projectInitState.value = true
        }
        waitForIdleSync()
        Thread.sleep(200)
        awaitText("/opt/locked/checkpoint-demo")
        // Retrying without editing must reuse the exact same idempotency_key even after reconnect!
        clickText("Create project")
        check(submittedKeys.size == 2 && submittedKeys[0] == submittedKeys[1]) { "Retry after reconnect rotated idempotency key: $submittedKeys" }

        stage = "edit-parent-and-succeed-with-chat-handoff"
        setEditable(1, "/home/dev/Workspace")
        awaitText("/home/dev/Workspace/checkpoint-demo")
        clickText("Create project")
        check(submittedKeys.size == 3 && submittedKeys[2] != submittedKeys[1]) { "Editing input did not rotate idempotency key" }
        val last = submitted.last()
        check(last[0] == "Checkpoint Demo" && last[1] == "/home/dev/Workspace/checkpoint-demo" && last[2] == true && last[3] == true && last[4] == true) {
            "Unexpected create payload: $last"
        }

        stage = "new-chat-handoff"
        awaitText("New conversation")
        awaitText("/home/dev/Workspace/checkpoint-demo", contains = true)

        result.putString("result", "PASS: CreateProjectSheet slug preview, inline permission denied + idempotent retry, create_dir/init_git submission, and New conversation handoff")
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL ($stage): ${failure.message}")
        finish(0, result)
    }
}
