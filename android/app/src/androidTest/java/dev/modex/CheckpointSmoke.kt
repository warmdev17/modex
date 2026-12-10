package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.material3.Surface
import androidx.compose.runtime.mutableStateOf
import java.io.File

internal fun Instrumentation.checkpointSmoke(args: Bundle = Bundle()) {
    val result = Bundle()
    val captureShots = args.getString("capture_screenshots") == "true"
    var stage = "setup"
    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = File(targetContext.cacheDir, "checkpoint-shots").apply { mkdirs() }
        uiAutomation.takeScreenshot()?.let { bmp ->
            File(dir, "$name.png").outputStream().use { out ->
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
            bmp.recycle()
        }
    }
    try {
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity
        val now = System.currentTimeMillis()
        val afterItem = CheckpointItem(
            id = "chk_after_1",
            threadId = "oc:1",
            runtime = OPENCODE_AGENT,
            workspace = "/tmp/demo-project",
            kind = "after_turn",
            createdAtMs = now - 30_000L,
            summary = "Repair auth flow",
        )
        val safetyItem = CheckpointItem(
            id = "chk_safety_1",
            threadId = "oc:1",
            runtime = OPENCODE_AGENT,
            workspace = "/tmp/demo-project",
            kind = "pre_restore",
            createdAtMs = now - 60_000L,
            summary = "Safety backup before restore",
        )
        val turnItem = CheckpointItem(
            id = "chk_turn_1",
            threadId = "oc:1",
            runtime = OPENCODE_AGENT,
            workspace = "/tmp/demo-project",
            kind = "before_turn",
            createdAtMs = now - 300_000L,
            summary = "Fix auth handler",
            skippedLargeFiles = 1,
        )
        val initItem = CheckpointItem(
            id = "chk_init_0",
            threadId = "oc:1",
            runtime = OPENCODE_AGENT,
            workspace = "/tmp/demo-project",
            kind = "initial",
            createdAtMs = now - 600_000L,
            summary = "",
        )
        val checkpoints = mutableStateOf(listOf(afterItem, safetyItem, turnItem, initItem))
        val currentCheckpointId = mutableStateOf(afterItem.id)
        val unsupportedReason = mutableStateOf("")
        val preview = mutableStateOf<CheckpointPreview?>(null)
        val restoredBanner = mutableStateOf<RestoredBanner?>(null)
        val previewRequests = mutableListOf<String>()
        val restoreRequests = mutableListOf<String>()
        var previewMode = "busy"

        val samplePaths = listOf(
            CheckpointDiffEntry("old.go", "added"),
            CheckpointDiffEntry("src/auth.go", "modified"),
            CheckpointDiffEntry("scratch.txt", "deleted"),
        )

        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        ChatWorkspace(
                            host = "Checkpoints fixture",
                            connected = true,
                            connecting = false,
                            selected = "oc:1",
                            threads = listOf("oc:1"),
                            titles = mapOf("oc:1" to "Auth refactor"),
                            messages = listOf(ChatEntry(id = "m1", role = "You", text = "Please repair auth handler")),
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
                            sessionAgent = OPENCODE_AGENT,
                            chatAgents = listOf(ChatAgent(OPENCODE_AGENT, "OpenCode", true)),
                            backendCapabilities = BackendCapabilities.LegacyCodex.copy(checkpoints = true),
                            sessionCapabilities = BackendCapabilities.LegacyCodex.copy(checkpoints = true),
                            checkpoints = checkpoints.value,
                            currentCheckpointId = currentCheckpointId.value,
                            checkpointsUnsupportedReason = unsupportedReason.value,
                            checkpointPreview = preview.value,
                            restoredBanner = restoredBanner.value,
                            onRefreshCheckpoints = {},
                            onPreviewCheckpoint = { id ->
                                previewRequests += id
                                preview.value = when (previewMode) {
                                    "busy" -> CheckpointPreview(
                                        checkpointId = id,
                                        filesAdded = 1,
                                        filesModified = 2,
                                        filesDeleted = 1,
                                        paths = samplePaths,
                                        truncated = true,
                                        busy = true,
                                        busyReason = "Another agent is running in this workspace",
                                    )
                                    "conflict" -> CheckpointPreview(
                                        checkpointId = id,
                                        filesAdded = 1,
                                        filesModified = 2,
                                        filesDeleted = 1,
                                        paths = samplePaths,
                                        conflictPath = "assets/model.bin",
                                    )
                                    else -> CheckpointPreview(
                                        checkpointId = id,
                                        filesAdded = 1,
                                        filesModified = 2,
                                        filesDeleted = 1,
                                        paths = samplePaths,
                                    )
                                }
                            },
                            onClearCheckpointPreview = { preview.value = null },
                            onRestoreCheckpoint = { id ->
                                val prevCurrent = currentCheckpointId.value
                                restoreRequests += id
                                currentCheckpointId.value = id
                                preview.value = null
                                restoredBanner.value = RestoredBanner(
                                    restoredId = id,
                                    restoredTitle = "Fix auth handler",
                                    safetyCheckpointId = prevCurrent,
                                    filesAdded = 1,
                                    filesModified = 2,
                                    filesDeleted = 1,
                                    restoredAtMs = System.currentTimeMillis(),
                                )
                            },
                            onDismissRestoredBanner = { restoredBanner.value = null },
                        )
                    }
                }
            }
        }

        fun node(label: String): AccessibilityNodeInfo? {
            fun walk(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser && (info.text?.toString() == label || info.contentDescription?.toString() == label)) return info
                for (index in 0 until info.childCount) walk(info.getChild(index))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            walk(uiAutomation.rootInActiveWindow)?.let { return it }
            for (window in uiAutomation.windows.reversed()) {
                walk(window.root)?.let { return it }
            }
            return null
        }

        fun await(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 6500
            while (SystemClock.elapsedRealtime() < deadline) {
                node(label)?.let { return it }
                SystemClock.sleep(100)
            }
            error("Missing '$label' at stage=$stage")
        }

        fun clickableOf(node: AccessibilityNodeInfo): AccessibilityNodeInfo? {
            var cur: AccessibilityNodeInfo? = node
            while (cur != null && !cur.isClickable) cur = cur.parent
            return cur
        }

        fun clickableNode(label: String): AccessibilityNodeInfo? {
            fun walk(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser && (info.text?.toString() == label || info.contentDescription?.toString() == label)) {
                    clickableOf(info)?.let { return it }
                }
                for (index in 0 until info.childCount) walk(info.getChild(index))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            walk(uiAutomation.rootInActiveWindow)?.let { return it }
            for (window in uiAutomation.windows.reversed()) {
                walk(window.root)?.let { return it }
            }
            return null
        }

        fun tap(label: String) {
            val deadline = SystemClock.elapsedRealtime() + 6500
            var target: AccessibilityNodeInfo? = null
            while (SystemClock.elapsedRealtime() < deadline) {
                val candidate = clickableNode(label)
                if (candidate != null && candidate.isEnabled) {
                    target = candidate
                    break
                }
                SystemClock.sleep(100)
            }
            val resolved = target ?: error("Cannot click '$label' at stage=$stage")
            check(resolved.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Click failed for '$label' at stage=$stage" }
            waitForIdleSync()
        }

        stage = "open session sheet and checkpoints"
        tap("Connection menu")
        await("Checkpoints")
        await("4 saved")
        tap("Checkpoints")
        await("Restores workspace files only; chat history stays intact.")
        await("Current")
        await("Safety backup")
        await("Before turn")
        await("Initial")
        await("Initial workspace state")
        await("Fix auth handler")
        await("1 large file (>10 MiB) skipped")
        SystemClock.sleep(300)
        saveShot("checkpoints-sheet")

        stage = "busy preview disables restore"
        previewMode = "busy"
        tap("Fix auth handler")
        await("Restore workspace files?")
        await("+1 restored · ~2 reverted · -1 removed")
        await("src/auth.go")
        await("and more…")
        await("Another agent is running in this workspace")
        val busyRestoreNode = await("Restore files")
        check(!(clickableOf(busyRestoreNode)?.isEnabled ?: busyRestoreNode.isEnabled)) { "Restore must be disabled while workspace is busy" }
        tap("Cancel")

        stage = "large file conflict disables restore"
        previewMode = "conflict"
        tap("Fix auth handler")
        await("Cannot overwrite large file (>10 MiB): assets/model.bin. Move or remove it first.")
        val conflictRestoreNode = await("Restore files")
        check(!(clickableOf(conflictRestoreNode)?.isEnabled ?: conflictRestoreNode.isEnabled)) { "Restore must be disabled on large-file conflict" }
        tap("Cancel")

        stage = "clean preview and restore shows undo banner"
        previewMode = "clean"
        tap("Fix auth handler")
        await("Restore workspace files?")
        tap("Restore files")
        await("Checkpoint restored banner")
        await("Restored files (+1 restored · ~2 reverted · -1 removed)")
        check(restoreRequests == listOf("chk_turn_1")) { "Unexpected restoreRequests=$restoreRequests" }

        stage = "undo banner opens preview on reused existing checkpoint"
        tap("Undo")
        await("Restore workspace files?")
        check(previewRequests.lastOrNull() == "chk_after_1") { "Undo should preview reused previous checkpoint, got $previewRequests" }
        tap("Cancel")

        stage = "dismiss restore banner"
        tap("Dismiss restore banner")
        val dismissDeadline = SystemClock.elapsedRealtime() + 3000
        while (node("Checkpoint restored banner") != null && SystemClock.elapsedRealtime() < dismissDeadline) {
            SystemClock.sleep(100)
        }
        check(node("Checkpoint restored banner") == null) { "Restore banner should dismiss cleanly" }

        stage = "standalone workspace unsupported state"
        runOnMainSync {
            checkpoints.value = emptyList()
            unsupportedReason.value = "standalone_workspace"
        }
        tap("Connection menu")
        tap("Checkpoints")
        await("Unavailable for standalone chats")

        result.putString("result", "PASS: CheckpointsSheet, busy/conflict preview guards, restore banner Undo, dismiss, and standalone state")
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL ($stage): ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, result)
    }
}
