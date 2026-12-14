package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import java.io.File

/**
 * Verifies:
 * 1) Sent user prompt bubbles render Markdown cleanly (headings, bold, inline code, lists, fenced code).
 * 2) PromptComposer renders live inline Markdown syntax highlighting while preserving plain text editing.
 * 3) Hold-1-beat (~180ms) then curved right-swipe on assistant response opens Sessions sidebar cleanly
 *    without triggering Message long-press sheet; left-swipe closes it cleanly.
 * 4) Steady long-press (~650ms) on assistant response still opens Message actions sheet.
 * 5) Horizontal drag inside PromptComposer yields to the editor and does NOT open Sessions sidebar.
 */
internal fun Instrumentation.sidebarAndMarkdownSmoke() {
    val result = Bundle()
    try {
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity

        val userMarkdown = """
            ## Fix sidebar swipe
            Check **bold**, *italic*, and `WorkspaceShell.kt`:
            - Remove press flash on response
            - Render `inline_code` inside bubble
            ```kotlin
            val smooth = true
            ```
        """.trimIndent()
        val assistantText = "All 120Hz sidebar swipe layers are now running in graphicsLayer with zero recomposition during drag. Hold briefly and swipe right from anywhere on this response to open Sessions smoothly without flashing a grey selection box."
        val composerDraft = "## Ship **live** *markdown*\n- [x] Highlight `code` & [link](https://modex.dev)\n> Keep cursor 1:1"

        var homeTapped = false
        var disconnectTapped = false
        runOnMainSync {
            activity.setContent {
                var current by remember { mutableStateOf("t1") }
                ModexTheme {
                    Surface {
                        ChatWorkspace(
                            host = "arch",
                            connected = true,
                            connecting = false,
                            selected = current,
                            threads = listOf("t1", "t2"),
                            titles = mapOf("t1" to "Sidebar & Markdown", "t2" to "Second session"),
                            messages = listOf(
                                ChatEntry(id = "u1", role = "You", text = userMarkdown, status = "completed", durationMs = 2400L),
                                ChatEntry(id = "a1", role = "Codex", text = assistantText),
                            ),
                            busy = false,
                            historyLoading = false,
                            hasMore = false,
                            error = "",
                            sessionModel = "gpt-5.6-sol",
                            sessionStatus = SessionStatus(
                                contextTokens = 20480,
                                contextWindow = 100000,
                                primaryLimit = RateLimitWindow(18.0, 300L, null),
                            ),
                            decisions = emptyList(),
                            answeringDecisionIds = emptySet(),
                            onSelect = { current = it },
                            onRefresh = {},
                            onMore = {},
                            onCreate = { _, _, _ -> },
                            onSend = { _, _, _, _ -> false },
                            onAnswer = { _, _ -> },
                            onConnection = {},
                            onDisconnect = { disconnectTapped = true },
                            onHome = { homeTapped = true },
                            registeredProjects = listOf(RemoteProject("p1", "modex", listOf("/work/modex"))),
                            projectMembership = mapOf("t1" to "p1", "t2" to "p1"),
                            threadWorkspaces = mapOf("t1" to "/work/modex", "t2" to "/work/modex"),
                        )
                    }
                }
            }
        }

        fun findNode(predicate: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (n == null) return null
                if (predicate(n)) return n
                for (i in 0 until n.childCount) walk(n.getChild(i))?.let { return it }
                return null
            }
            return walk(uiAutomation.rootInActiveWindow)
        }

        fun nodeLabel(label: String) = findNode {
            it.text?.toString() == label || it.contentDescription?.toString() == label
        }

        fun nodeContains(substring: String) = findNode {
            it.text?.toString()?.contains(substring) == true
        }

        fun waitFor(timeoutMs: Long = 5000L, query: () -> AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            val deadline = System.currentTimeMillis() + timeoutMs
            while (System.currentTimeMillis() < deadline) {
                query()?.let { return it }
                Thread.sleep(100)
            }
            return query()
        }

        fun shot(name: String) {
            waitForIdleSync()
            Thread.sleep(350)
            val bmp = uiAutomation.takeScreenshot() ?: error("No screenshot for $name")
            File(targetContext.filesDir, name).outputStream().use {
                bmp.compress(Bitmap.CompressFormat.PNG, 100, it)
            }
            bmp.recycle()
        }

        fun swipe(startX: Float, startY: Float, endX: Float, endY: Float, holdBeforeMoveMs: Long = 0L, steps: Int = 14) {
            val downTime = SystemClock.uptimeMillis()
            val down = MotionEvent.obtain(downTime, downTime, MotionEvent.ACTION_DOWN, startX, startY, 0)
            sendPointerSync(down); down.recycle()
            if (holdBeforeMoveMs > 0L) Thread.sleep(holdBeforeMoveMs)
            for (step in 1..steps) {
                val frac = step.toFloat() / steps
                val x = startX + (endX - startX) * frac
                val y = startY + (endY - startY) * frac
                val move = MotionEvent.obtain(downTime, SystemClock.uptimeMillis(), MotionEvent.ACTION_MOVE, x, y, 0)
                sendPointerSync(move); move.recycle()
                Thread.sleep(12)
            }
            val up = MotionEvent.obtain(downTime, SystemClock.uptimeMillis(), MotionEvent.ACTION_UP, endX, endY, 0)
            sendPointerSync(up); up.recycle()
        }

        waitForIdleSync()
        check(waitFor { nodeLabel("Fix sidebar swipe") } != null) { "User prompt heading did not render as parsed Markdown" }
        check(nodeContains("val smooth = true") != null) { "User prompt fenced code block did not render" }
        check(waitFor { nodeContains("All 120Hz sidebar swipe layers") } != null) { "Assistant response missing" }
        val composerNode = checkNotNull(waitFor { nodeLabel("Message Codex") }) { "Prompt composer missing" }
        // Screenshot 1: User Markdown bubble with collapsed composer.
        shot("sidebar-markdown-chat.png")

        // Tap composer and enter rich Markdown via ACTION_SET_TEXT to verify live OutputTransformation.
        var editorNode: AccessibilityNodeInfo? = composerNode
        while (editorNode != null && editorNode.className?.toString() != "android.widget.EditText") editorNode = editorNode.parent
        val editor = checkNotNull(editorNode) { "EditText parent missing for composer" }
        val compBounds = Rect().also(editor::getBoundsInScreen)
        val tapTime = SystemClock.uptimeMillis()
        MotionEvent.obtain(tapTime, tapTime, MotionEvent.ACTION_DOWN, compBounds.exactCenterX(), compBounds.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
        MotionEvent.obtain(tapTime, SystemClock.uptimeMillis(), MotionEvent.ACTION_UP, compBounds.exactCenterX(), compBounds.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
        Thread.sleep(500)
        check(editor.refresh())
        check(
            editor.performAction(
                AccessibilityNodeInfo.ACTION_SET_TEXT,
                Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, composerDraft) },
            ),
        ) { "Could not set Markdown draft text in composer" }
        Thread.sleep(500)
        shot("sidebar-markdown-composer.png")

        // Dragging right inside PromptComposer must NOT open Sessions sidebar.
        val activeCompBounds = Rect().also { checkNotNull(nodeLabel("Message Codex")).getBoundsInScreen(it) }
        swipe(
            startX = activeCompBounds.left + activeCompBounds.width() * 0.2f,
            startY = activeCompBounds.exactCenterY(),
            endX = activeCompBounds.left + activeCompBounds.width() * 0.85f,
            endY = activeCompBounds.exactCenterY(),
            holdBeforeMoveMs = 0L,
        )
        Thread.sleep(400)
        check(nodeLabel("Sessions screen") == null) { "Horizontal drag inside PromptComposer unexpectedly opened Sessions sidebar" }

        // Dismiss keyboard cleanly by tapping response text quickly.
        val respBoundsBefore = Rect().also { checkNotNull(nodeContains("All 120Hz sidebar swipe layers")).getBoundsInScreen(it) }
        val dismissTap = SystemClock.uptimeMillis()
        MotionEvent.obtain(dismissTap, dismissTap, MotionEvent.ACTION_DOWN, respBoundsBefore.exactCenterX(), respBoundsBefore.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
        MotionEvent.obtain(dismissTap, SystemClock.uptimeMillis(), MotionEvent.ACTION_UP, respBoundsBefore.exactCenterX(), respBoundsBefore.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
        Thread.sleep(500)

        // Hold 1 beat (~180ms) on assistant response, then drag right with natural curved thumb arc.
        val respBounds = Rect().also { checkNotNull(nodeContains("All 120Hz sidebar swipe layers")).getBoundsInScreen(it) }
        val screenW = activity.window.decorView.width.toFloat()
        swipe(
            startX = screenW * 0.18f,
            startY = respBounds.exactCenterY(),
            endX = screenW * 0.78f,
            endY = respBounds.exactCenterY() + 40f,
            holdBeforeMoveMs = 180L,
        )
        check(waitFor(3000L) { nodeLabel("Sessions screen") } != null) { "Hold-then-swipe right did not open Sessions sidebar" }
        check(nodeLabel("Message") == null) { "Hold-then-swipe right mistakenly triggered Message actions sheet" }
        check(waitFor { nodeLabel("All hosts") } != null) { "Thumb-zone Hosts button missing in Sessions" }
        check(waitFor { nodeLabel("Disconnect host") } != null) { "Thumb-zone Disconnect button missing in Sessions" }
        shot("sidebar-markdown-sessions.png")

        // Swipe left on Sessions sidebar to close cleanly.
        swipe(
            startX = screenW * 0.82f,
            startY = respBounds.exactCenterY(),
            endX = screenW * 0.16f,
            endY = respBounds.exactCenterY() - 25f,
            holdBeforeMoveMs = 0L,
        )
        val closeDeadline = System.currentTimeMillis() + 3000L
        while (nodeLabel("Sessions screen") != null && System.currentTimeMillis() < closeDeadline) Thread.sleep(100)
        check(nodeLabel("Sessions screen") == null) { "Swipe left did not close Sessions sidebar" }

        // Test guarded Disconnect & 1-tap Hosts from thumb-zone Host strip.
        fun clickLabel(label: String) {
            var n = waitFor { nodeLabel(label) } ?: error("Missing $label")
            while (!n.isClickable) n = n.parent ?: error("Unclickable $label")
            check(n.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            waitForIdleSync(); Thread.sleep(250)
        }
        clickLabel("Open sessions")
        check(waitFor(3000L) { nodeLabel("Sessions screen") } != null)
        clickLabel("Disconnect host")
        check(waitFor { nodeLabel("Disconnect from arch?") } != null) { "Disconnect confirmation dialog missing" }
        clickLabel("Cancel")
        check(nodeLabel("Disconnect from arch?") == null && !disconnectTapped) { "Cancelled disconnect still fired" }
        clickLabel("Disconnect host")
        check(waitFor { nodeLabel("Disconnect from arch?") } != null)
        clickLabel("Disconnect")
        check(disconnectTapped) { "Confirmed disconnect did not fire" }
        val closeAfterConfirm = System.currentTimeMillis() + 3000L
        while (nodeLabel("Sessions screen") != null && System.currentTimeMillis() < closeAfterConfirm) Thread.sleep(100)
        check(nodeLabel("Sessions screen") == null) { "Confirmed disconnect did not close Sessions sidebar" }

        clickLabel("Open sessions")
        check(waitFor(3000L) { nodeLabel("Sessions screen") } != null)
        clickLabel("All hosts")
        check(homeTapped) { "Thumb-zone Hosts button did not invoke onHome" }

        // Right-edge swipe MUST yield to Android System Back and NOT open Session menu.
        swipe(
            startX = screenW * 0.985f,
            startY = respBounds.exactCenterY(),
            endX = screenW * 0.40f,
            endY = respBounds.exactCenterY(),
            holdBeforeMoveMs = 0L,
        )
        Thread.sleep(350)
        check(nodeLabel("Session menu") == null) { "Right-edge swipe unexpectedly opened Session menu" }

        // Interior left-swipe opens symmetric Right Session Drawer with Mode & Context & Quota collapsed.
        swipe(
            startX = screenW * 0.72f,
            startY = respBounds.exactCenterY(),
            endX = screenW * 0.16f,
            endY = respBounds.exactCenterY() + 28f,
            holdBeforeMoveMs = 0L,
        )
        check(waitFor(3000L) { nodeLabel("Session menu") } != null) { "Interior left-swipe did not open Session menu right drawer" }
        check(waitFor { nodeLabel("Mode") } != null) { "Mode summary row missing" }
        check(nodeLabel("Plan") == null) { "Mode section should default collapsed in Right Drawer" }
        check(waitFor { nodeLabel("Context & Quota") } != null) { "Context & Quota summary row missing" }
        check(nodeLabel("Context window") == null) { "Context & Quota should default collapsed in Right Drawer" }
        check(waitFor { nodeLabel("All hosts") } != null) { "All hosts missing above the fold in Right Drawer" }
        shot("sidebar-right-session-drawer.png")
        clickLabel("Mode")
        check(waitFor { nodeLabel("Plan") } != null) { "Expanding Mode did not show Plan option" }
        clickLabel("Context & Quota")
        check(waitFor { nodeLabel("Context window") } != null) { "Expanding Context & Quota did not show Context window" }

        // Swipe right inside Session menu closes Right Drawer cleanly.
        swipe(
            startX = screenW * 0.25f,
            startY = respBounds.exactCenterY(),
            endX = screenW * 0.85f,
            endY = respBounds.exactCenterY() - 20f,
            holdBeforeMoveMs = 0L,
        )
        val drawerCloseDeadline = System.currentTimeMillis() + 3000L
        while (nodeLabel("Session menu") != null && System.currentTimeMillis() < drawerCloseDeadline) Thread.sleep(100)
        check(nodeLabel("Session menu") == null) { "Swipe right did not close Session menu right drawer" }

        // Steady long-press (~650ms) without moving MUST still open Message actions sheet.
        val respSteadyBounds = Rect().also { checkNotNull(nodeContains("All 120Hz sidebar swipe layers")).getBoundsInScreen(it) }
        val lpDown = SystemClock.uptimeMillis()
        MotionEvent.obtain(lpDown, lpDown, MotionEvent.ACTION_DOWN, respSteadyBounds.exactCenterX(), respSteadyBounds.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
        Thread.sleep(650)
        MotionEvent.obtain(lpDown, SystemClock.uptimeMillis(), MotionEvent.ACTION_UP, respSteadyBounds.exactCenterX(), respSteadyBounds.exactCenterY(), 0).also { sendPointerSync(it); it.recycle() }
        check(waitFor(3000L) { nodeLabel("Select text") } != null) { "Steady long-press on assistant response did not open Message actions sheet" }

        result.putString("result", "PASS: Markdown, bidirectional left/right drawers, edge-back guard, thumb Host strip, and long-press all passed")
        finish(-1, result)
    } catch (e: Throwable) {
        result.putString("result", "FAIL: ${e.javaClass.simpleName}: ${e.message}")
        finish(0, result)
    }
}
