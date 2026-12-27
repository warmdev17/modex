package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Rect
import android.os.Bundle
import android.os.Build
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.*
import java.io.File

/** Only synthetic messages on a disposable emulator; never sends a host prompt. */
internal fun Instrumentation.autoFollowSmoke() {
    val output = Bundle()
    try {
        if (Build.VERSION.SDK_INT >= 33) uiAutomation.grantRuntimePermission(targetContext.packageName, android.Manifest.permission.POST_NOTIFICATIONS)
        val activity = startActivitySync(Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as MainActivity
        var busy by mutableStateOf(false)
        var historyLoading by mutableStateOf(false)
        var stopping by mutableStateOf(false)
        var stopRequested = false
        var hasOlderHistory by mutableStateOf(false)
        var promptJump by mutableStateOf(PromptJumpState())
        var messages by mutableStateOf((0..29).map { ChatEntry(id = "past-$it", role = "You", text = "Past message $it") } + ChatEntry(id = "stream", role = "Codex", text = "Stream start", status = "inProgress"))
        runOnMainSync { activity.setContent { ModexTheme(backdropIntensity = ModexBackdropIntensity.OFF) { Surface { ChatWorkspace(
            "fixture", true, false, "follow", listOf("follow"), emptyMap(), messages,
            busy, historyLoading, false, "", "fixture-model", emptyList(), emptySet(), {}, {}, {}, { _, _, _ -> }, { _, _, _, _ -> false }, { _, _ -> }, {}, {},
            hasOlderHistory = hasOlderHistory,
            stopping = stopping, onStop = { stopRequested = true; stopping = true },
            promptJump = promptJump,
        ) } } } }
        fun root(): AccessibilityNodeInfo? {
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            return uiAutomation.rootInActiveWindow
        }
        fun find(n: AccessibilityNodeInfo?, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            if (n == null) return null
            if (match(n)) return n
            for (i in 0 until n.childCount) find(n.getChild(i), match)?.let { return it }
            return null
        }
        fun visible(label: String) = find(root()) { it.isVisibleToUser && it.text?.toString()?.contains(label) == true } != null
        fun atBottom(label: String): Boolean {
            val list = find(root()) { it.isScrollable } ?: return false
            return visible(label) && list.actionList.none { it.id == AccessibilityNodeInfo.ACTION_SCROLL_FORWARD }
        }
        fun await(label: String) {
            val end = System.currentTimeMillis() + 8000
            while (System.currentTimeMillis() < end && !atBottom(label)) Thread.sleep(100)
            check(atBottom(label)) {
                fun describe(n: AccessibilityNodeInfo?): String = if (n == null) "null" else
                    "[${n.text?.takeLast(100)}|scroll=${n.isScrollable}|actions=${n.actionList.map { it.id }}]" +
                        (0 until n.childCount).joinToString { describe(n.getChild(it)) }
                "Chat did not follow $label to the bottom: ${describe(root())}"
            }
        }
        fun list() = find(root()) { it.isScrollable } ?: error("History is not scrollable")
        fun scroll(action: Int) {
            check(list().performAction(action)) { "Cannot scroll history" }
            waitForIdleSync(); Thread.sleep(500)
        }
        fun screenshot(name: String) {
            uiAutomation.takeScreenshot()?.let { bitmap ->
                File(targetContext.filesDir, name).outputStream().use { bitmap.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it) }
                bitmap.recycle()
            }
        }
        check(find(root()) { it.contentDescription == "Scroll to latest" } == null) { "Jump button visible at bottom" }
        await("Stream start")
        fun previousPrompt() = find(root()) {
            it.isVisibleToUser && it.contentDescription == "Jump to previous prompt"
        }
        check(previousPrompt() == null) { "Previous prompt visible at latest" }
        val longText = "Stream start\n\n" + (0..39).joinToString("\n\n") { "Stream paragraph $it" } + "\n\nSTREAM_END_FIRST"
        runOnMainSync { messages = messages.dropLast(1) + messages.last().copy(text = longText) }
        await("STREAM_END_FIRST")
        screenshot("auto-follow-stream.png")
        scroll(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
        check(!atBottom("STREAM_END_FIRST")) { "Did not leave the bottom" }
        fun viewport(): android.graphics.Bitmap {
            val bounds = Rect().also { list().getBoundsInScreen(it) }
            val screen = uiAutomation.takeScreenshot() ?: error("No screenshot")
            try {
                val density = targetContext.resources.displayMetrics.density
                val padPx = (8f * density).toInt()
                val maxHeaderExpandPx = (24f * density).toInt()
                val headerNode = find(root()) { it.contentDescription == "Open session status" }
                val headerBottom = headerNode?.let { node ->
                    val rect = Rect().also(node::getBoundsInScreen)
                    val parentBottom = node.parent?.let { Rect().also(it::getBoundsInScreen).bottom }
                    if (parentBottom != null && parentBottom - rect.bottom in 0..maxHeaderExpandPx) parentBottom else rect.bottom
                }
                val composerNode = find(root()) { it.contentDescription == "Message input container" }
                    ?: find(root()) { it.contentDescription == "Message Codex" }
                val composerTop = composerNode?.let { Rect().also(it::getBoundsInScreen).top }
                if (headerBottom != null) bounds.top = maxOf(bounds.top, headerBottom + padPx)
                if (composerTop != null) bounds.bottom = minOf(bounds.bottom, composerTop - padPx)
                val intersects = bounds.width() > 0 && bounds.height() > 0 && bounds.intersect(0, 0, screen.width, screen.height)
                check(intersects && bounds.width() > 0 && bounds.height() > 0) {
                    "Reading viewport crop rect is empty: $bounds (screen=${screen.width}x${screen.height}, headerBottom=$headerBottom, composerTop=$composerTop)"
                }
                val cropped = android.graphics.Bitmap.createBitmap(screen, bounds.left, bounds.top, bounds.width(), bounds.height())
                if (cropped !== screen) screen.recycle()
                return cropped
            } catch (t: Throwable) {
                if (!screen.isRecycled) screen.recycle()
                throw t
            }
        }
        val before = viewport()
        runOnMainSync { messages = messages.dropLast(1) + messages.last().copy(text = longText + "\n\n" + (40..59).joinToString("\n\n") { "Stream paragraph $it" } + "\n\nSTREAM_END_SECOND") }
        Thread.sleep(1800)
        val after = viewport()
        check(before.sameAs(after)) {
            File(targetContext.filesDir, "auto-follow-before.png").outputStream().use {
                before.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            File(targetContext.filesDir, "auto-follow-after.png").outputStream().use {
                after.compress(android.graphics.Bitmap.CompressFormat.PNG, 100, it)
            }
            if (before.width != after.width || before.height != after.height) {
                "Streaming moved the reading viewport (size ${before.width}x${before.height} -> ${after.width}x${after.height})"
            } else {
                var count = 0
                var minX = before.width; var minY = before.height
                var maxX = -1; var maxY = -1
                for (y in 0 until before.height) {
                    for (x in 0 until before.width) {
                        if (before.getPixel(x, y) != after.getPixel(x, y)) {
                            count++
                            if (x < minX) minX = x
                            if (y < minY) minY = y
                            if (x > maxX) maxX = x
                            if (y > maxY) maxY = y
                        }
                    }
                }
                "Streaming moved the reading viewport (diff=$count/${before.width * before.height}, bbox=$minX..$maxX,$minY..$maxY)"
            }
        }
        before.recycle(); after.recycle()
        check(!atBottom("STREAM_END_SECOND")) { "Streaming pulled reader to bottom" }
        val listBoundsWithPreview = Rect().also { list().getBoundsInScreen(it) }
        val header = find(root()) { it.contentDescription == "Open session status" } ?: error("No chat header")
        var previous = previousPrompt() ?: error("No previous prompt below the header while reading")
        while (!previous.isClickable) previous = previous.parent ?: error("Previous prompt is not clickable")
        val previewBounds = Rect().also(previous::getBoundsInScreen)
        check(previewBounds.top >= Rect().also(header::getBoundsInScreen).bottom)
        screenshot("previous-prompt.png")
        check(previous.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Previous prompt rejected click" }
        waitForIdleSync()
        check(visible("Past message 29") && previousPrompt() == null) { "Tap did not reveal the original prompt" }
        val listBoundsWithoutPreview = Rect().also { list().getBoundsInScreen(it) }
        check(listBoundsWithPreview.top == listBoundsWithoutPreview.top && listBoundsWithPreview.bottom == listBoundsWithoutPreview.bottom) {
            "Previous prompt overlay shifted transcript bounds: with=$listBoundsWithPreview without=$listBoundsWithoutPreview"
        }
        fun jumpToLatest(label: String) {
            val deadline = System.currentTimeMillis() + 2000L
            var jump = find(root()) { it.contentDescription == "Scroll to latest" }
            while (jump == null && System.currentTimeMillis() < deadline) {
                Thread.sleep(100)
                jump = find(root()) { it.contentDescription == "Scroll to latest" }
            }
            var target = jump ?: error("No jump button while reading history")
            while (!target.isClickable) target = target.parent ?: error("Jump button is not clickable")
            check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK))
            await(label)
            check(previousPrompt() == null) { "Previous prompt remained visible at the latest message" }
        }
        jumpToLatest("STREAM_END_SECOND")
        val bounds = Rect().also(list()::getBoundsInScreen)
        val swipe = "input swipe ${bounds.centerX()} ${bounds.centerY()} ${bounds.centerX()} ${bounds.centerY() + bounds.height() / 2} 350"
        android.os.ParcelFileDescriptor.AutoCloseInputStream(uiAutomation.executeShellCommand(swipe)).use { it.readBytes() }
        waitForIdleSync()
        if (find(root()) { it.contentDescription == "Scroll to latest" } == null) {
            scroll(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
            waitForIdleSync()
        }
        jumpToLatest("STREAM_END_SECOND")
        runOnMainSync { messages = messages + (0..5).map { ChatEntry(id = "batch-$it", role = "You", text = if (it == 5) "BATCH_END" else "Batch message $it") } }
        await("BATCH_END")
        runOnMainSync { messages = messages + ChatEntry(id = "next", role = "Codex", text = "Next stream", status = "inProgress") }
        await("Next stream")
        runOnMainSync { messages = messages.dropLast(1) + messages.last().copy(text = "Next stream\n\n" + (0..39).joinToString("\n\n") { "Another paragraph $it" } + "\n\nFINAL_STREAM_END") }
        await("FINAL_STREAM_END")
        screenshot("auto-follow-resumed.png")
        check(find(root()) { it.contentDescription == "Scroll to latest" } == null) { "Jump button remained at bottom" }

        // Expanding Changed N files at live bottom must keep viewport at diff without popping Previous prompt pill.
        runOnMainSync {
            messages = messages + listOf(
                ChatEntry(id = "diff-user", role = "You", text = "Show diff without prompt pill", status = "completed", turnId = "diff-turn"),
                ChatEntry(
                    id = "diff-intro",
                    role = "Codex",
                    text = (1..6).joinToString("\n") { "Pre-diff context line $it" },
                    status = "completed",
                    turnId = "diff-turn",
                ),
                ChatEntry(
                    id = "diff-1",
                    role = "file_change",
                    command = "app/Sample.kt",
                    text = "--- a/app/Sample.kt\n+++ b/app/Sample.kt\n@@ -1,1 +1,28 @@\n" +
                        (1..28).joinToString("\n") { "+added line $it" },
                    status = "completed",
                    turnId = "diff-turn",
                ),
                ChatEntry(
                    id = "diff-end",
                    role = "Codex",
                    text = (1..6).joinToString("\n") { "After diff line $it" } + "\nDIFF_FOLLOW_END",
                    status = "completed",
                    turnId = "diff-turn",
                ),
            )
        }
        await("DIFF_FOLLOW_END")
        check(previousPrompt() == null) { "Previous prompt leaked before opening turn activity" }
        var openSummary = find(list()) { it.contentDescription?.toString()?.startsWith("Open turn activity: ") == true }
            ?: error("Missing TurnSummaryRow toggle")
        while (!openSummary.isClickable) openSummary = openSummary.parent ?: error("TurnSummaryRow toggle is not clickable")
        check(openSummary.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "TurnSummaryRow toggle rejected click" }
        val sheetDeadline = System.currentTimeMillis() + 3000L
        while (!(visible("Turn activity") && visible("Sample.kt")) && System.currentTimeMillis() < sheetDeadline) {
            Thread.sleep(100)
        }
        check(visible("Turn activity") && visible("Sample.kt")) { "TurnActivitySheet did not show Sample.kt" }
        var doneBtn = find(root()) { it.text?.toString() == "Done" } ?: error("Missing Done button on TurnActivitySheet")
        while (!doneBtn.isClickable) doneBtn = doneBtn.parent ?: error("Done button is not clickable")
        check(doneBtn.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Done button rejected click" }
        waitForIdleSync(); Thread.sleep(300)
        check(previousPrompt() == null) { "Previous prompt unexpectedly appeared after closing TurnActivitySheet" }
        scroll(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
        check(previousPrompt() != null) { "Upward scroll after closing TurnActivitySheet should reveal Previous prompt" }
        jumpToLatest("DIFF_FOLLOW_END")

        runOnMainSync {
            busy = true
            messages = messages + ChatEntry(id = "active-user", role = "You", text = "Continue profile work", status = "inProgress", turnId = "active", startedAtMs = System.currentTimeMillis() - 9000) +
                ChatEntry(id = "active-reasoning", role = "reasoning", text = "**Continuing profile work**", status = "inProgress", turnId = "active")
        }
        waitForIdleSync(); Thread.sleep(700)
        screenshot("composer-active.png")
        val activityNode = find(list()) { it.contentDescription?.toString()?.startsWith("Turn activity: ") == true } ?: error("No live TurnActivityRow inside transcript")
        val activityText = activityNode.contentDescription.toString()
        check(activityText.contains("Continuing profile work") && Regex("[0-9]+s").containsMatchIn(activityText)) { "Missing thinking action or elapsed time: $activityText" }
        val activityBounds = Rect().also { activityNode.getBoundsInScreen(it) }
        val inputBounds = Rect().also { find(root()) { it.contentDescription == "Message Codex" }!!.getBoundsInScreen(it) }
        check(activityBounds.bottom <= inputBounds.top) { "Live activity is not above prompt input" }
        check(find(root()) { it.text == "working" } == null) { "Duplicate working beside model" }
        check(find(root()) { it.text?.contains("@ for skills") == true } == null) { "Composer has verbose placeholder" }
        var stop = find(root()) { it.contentDescription == "Stop response" } ?: error("No stop button")
        while (!stop.isClickable) stop = stop.parent ?: error("Stop button is not clickable")
        val stopBounds = Rect().also { stop.getBoundsInScreen(it) }
        val screen = uiAutomation.takeScreenshot() ?: error("No screenshot")
        val color = screen.getPixel(stopBounds.left + stopBounds.width() / 4, stopBounds.centerY()) and 0xffffff
        screen.recycle()
        val r = (color shr 16) and 0xff
        val g = (color shr 8) and 0xff
        val b = color and 0xff
        check(
            kotlin.math.abs(r - 0xf3) <= 20 &&
                kotlin.math.abs(g - 0x8b) <= 20 &&
                kotlin.math.abs(b - 0xa8) <= 20,
        ) { "Stop control is not Catppuccin red: ${color.toString(16)}" }
        check(stop.performAction(AccessibilityNodeInfo.ACTION_CLICK))
        waitForIdleSync(); Thread.sleep(500)
        runOnMainSync { check(stopRequested) { "Stop did not reach callback" } }
        check(find(root()) { it.contentDescription == "Stopping" } != null)
        runOnMainSync {
            busy = false; stopping = false
            messages = messages.map { if (it.id in setOf("active-user", "active-reasoning")) it.copy(status = "interrupted", durationMs = 12000) else it }
        }
        waitForIdleSync(); Thread.sleep(500)
        check(find(root()) { it.contentDescription?.toString()?.startsWith("Turn activity: ") == true } == null) { "Live activity remained after interrupt" }
        check(find(list()) { it.text?.toString()?.contains("Interrupted · 12s") == true } != null) { "Interrupted timer missing in transcript summary" }
        check(find(list()) { it.contentDescription?.toString()?.startsWith("Open turn activity: ") == true } != null) { "Completed TurnSummaryRow missing after interrupt" }
        runOnMainSync {
            busy = true
            messages = messages + ChatEntry(id = "next-user", role = "You", text = "Next task", status = "inProgress", turnId = "next")
        }
        waitForIdleSync(); Thread.sleep(500)
        val fallback = find(root()) { it.contentDescription?.toString()?.startsWith("Turn activity: ") == true } ?: error("No fallback activity before reasoning arrives")
        check(fallback.contentDescription.toString().contains("Working") && !fallback.contentDescription.toString().contains("Continuing profile work")) { "Previous turn thinking leaked into new activity" }

        // Verify remote O(1) prompt anchor jump & instant return to live latest on a long turn with no local "You".
        var jumpedCursor = ""
        var returnedToLatest = false
        val remoteAnchor = PromptAnchor(id = "remote-u1", preview = "Investigate O(1) prompt jump", cursor = "20")
        val jumpedSlice = listOf(ChatEntry(id = "remote-u1", role = "You", text = "Investigate O(1) prompt jump")) +
            (1..6).map { ChatEntry(id = "remote-a$it", role = "Antigravity", text = "Earlier jumped reply $it") }
        runOnMainSync {
            busy = false
            hasOlderHistory = true
            messages = (1..12).map {
                ChatEntry(
                    id = "long-a$it",
                    role = "Antigravity",
                    text = "Long turn response block $it\n\n" + "Detail segment ".repeat(20) + if (it == 12) "\n\nREMOTE_LIVE_END" else "",
                )
            }
            promptJump = PromptJumpState(
                anchor = remoteAnchor,
                onJump = { anchor ->
                    jumpedCursor = anchor.cursor
                    promptJump = promptJump.copy(
                        anchor = null,
                        jumpedMessages = jumpedSlice,
                        jumpedHasOlderHistory = true,
                        scrollGeneration = promptJump.scrollGeneration + 1,
                        scrollTargetId = anchor.id,
                    )
                },
                onReturnToLatest = {
                    returnedToLatest = true
                    promptJump = promptJump.copy(
                        anchor = remoteAnchor,
                        jumpedMessages = null,
                        jumpedHasOlderHistory = false,
                        scrollTargetId = "",
                    )
                },
            )
        }
        await("REMOTE_LIVE_END")
        check(previousPrompt() == null) { "Remote previous prompt leaked at live bottom" }
        scroll(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
        var remotePill = previousPrompt() ?: error("Remote previous prompt pill missing on long turn without local You")
        while (!remotePill.isClickable) remotePill = remotePill.parent ?: error("Remote prompt pill is not clickable")
        check(visible("Investigate O(1) prompt jump")) { "Remote prompt preview text missing from pill" }
        screenshot("remote-prompt-jump-pill.png")
        check(remotePill.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Remote prompt pill rejected click" }
        waitForIdleSync(); Thread.sleep(500)
        check(jumpedCursor == "20") { "Expected jump cursor 20, got $jumpedCursor" }
        check(visible("Investigate O(1) prompt jump") && visible("Earlier jumped reply 1")) { "Remote prompt jump did not land on jumped prompt" }
        check(previousPrompt() == null) { "Previous prompt pill stayed visible after landing on remote prompt" }
        screenshot("remote-prompt-jump-landed.png")
        // Verify a background LATEST refresh (historyLoading true -> false) while jumped does NOT lock openAtLatest or hide Scroll to latest.
        runOnMainSync { historyLoading = true }
        waitForIdleSync()
        runOnMainSync { historyLoading = false }
        waitForIdleSync(); Thread.sleep(200)
        check(find(root()) { it.contentDescription == "Scroll to latest" } != null) { "Scroll to latest disappeared after background refresh while jumped" }
        jumpToLatest("REMOTE_LIVE_END")
        check(returnedToLatest) { "Scroll to latest did not trigger returnToLatestHistory" }
        check(find(root()) { it.contentDescription == "Scroll to latest" } == null) { "Scroll to latest button stayed visible after returning to live bottom" }
        output.putString("result", "PASS: animated text growth, tall-message reading anchor, jump to latest, resumed following, activity placement, red stop, interruption, new-turn fallback, and remote O(1) prompt jump")
        finish(-1, output)
    } catch (e: Throwable) {
        output.putString("result", "FAIL: ${e.stackTraceToString()}")
        finish(0, output)
    }
}
