package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import java.io.File

internal fun Instrumentation.hostStorageSmoke() {
    val result = Bundle()
    var stage = "setup"
    val app = targetContext.applicationContext as ModexApplication
    val origLang = app.appPrefs.language
    val origTheme = app.appPrefs.themeId
    val origThemeMode = app.appPrefs.themeMode
    val origDarkTheme = app.appPrefs.darkThemeId
    val origLightTheme = app.appPrefs.lightThemeId
    val origAccent = app.appPrefs.accentId
    val origLogMode = app.appPrefs.agentLogMode
    val origDiffMode = app.appPrefs.diffDisplayMode
    val origOnboarded = app.appPrefs.onboardingCompleted

    fun saveShot(name: String) {
        val dir = File(targetContext.filesDir, "p9m2-shots").apply { mkdirs() }
        uiAutomation.takeScreenshot()?.let { bmp ->
            File(dir, "$name.png").outputStream().use { out ->
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
            bmp.recycle()
        }
    }

    fun findNode(match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
        fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            if (n == null) return null
            if (n.isVisibleToUser && match(n)) return n
            for (i in 0 until n.childCount) {
                walk(n.getChild(i))?.let { return it }
            }
            return null
        }
        uiAutomation.serviceInfo = uiAutomation.serviceInfo
        walk(uiAutomation.rootInActiveWindow)?.let { return it }
        for (window in uiAutomation.windows.reversed()) {
            walk(window.root)?.let { return it }
        }
        return null
    }

    fun waitNode(desc: String, timeoutMs: Long = 6_000L, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + timeoutMs
        while (SystemClock.uptimeMillis() < deadline) {
            findNode(match)?.let { return it }
            SystemClock.sleep(100)
        }
        error("Timed out waiting for $desc at stage=$stage")
    }

    fun findClickableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? {
        var cur: AccessibilityNodeInfo? = node
        while (cur != null && !(cur.isClickable && cur.isEnabled)) cur = cur.parent
        return cur
    }

    fun clickText(label: String) {
        val node = waitNode(label) { it.text?.toString() == label || it.contentDescription?.toString() == label }
        val target = findClickableAncestor(node) ?: error("No clickable ancestor for $label at stage=$stage")
        check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "ACTION_CLICK failed for $label at stage=$stage" }
        waitForIdleSync()
        SystemClock.sleep(250)
    }

    fun clickDialogButton(dialogTitle: String, buttonLabel: String) {
        fun walk(n: AccessibilityNodeInfo?, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            if (n == null) return null
            if (n.isVisibleToUser && match(n)) return n
            for (i in 0 until n.childCount) walk(n.getChild(i), match)?.let { return it }
            return null
        }
        val deadline = SystemClock.uptimeMillis() + 6_000L
        while (SystemClock.uptimeMillis() < deadline) {
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            val roots = uiAutomation.windows.reversed().mapNotNull { it.root } + listOfNotNull(uiAutomation.rootInActiveWindow)
            for (root in roots) {
                if (walk(root) { it.text?.toString() == dialogTitle } != null) {
                    val btn = walk(root) { it.text?.toString() == buttonLabel && findClickableAncestor(it) != null }
                    if (btn != null) {
                        val target = findClickableAncestor(btn)!!
                        check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Dialog click failed for $buttonLabel" }
                        waitForIdleSync()
                        SystemClock.sleep(250)
                        return
                    }
                }
            }
            SystemClock.sleep(100)
        }
        error("Timed out clicking dialog button $buttonLabel under $dialogTitle at stage=$stage")
    }

    try {
        runOnMainSync {
            app.appPrefs.updateLanguage(AppLanguage.EN)
            app.appPrefs.restoreForTest(
                themeId = "catppuccin-mocha",
                accentId = "theme",
                agentLogMode = origLogMode,
                diffDisplayMode = origDiffMode,
                onboardingCompleted = true,
                themeMode = ThemeMode.DARK,
                darkThemeId = "catppuccin-mocha",
                lightThemeId = origLightTheme,
                commitSync = true,
            )
        }
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).apply {
                addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TASK)
            },
        ) as MainActivity
        waitForIdleSync()

        val sampleStatus = HostStorageStatus(
            stateDir = "/home/warmdev/.local/state/modex-phone",
            totalBytes = 623L * 1024L * 1024L,
            attachments = HostAttachmentsStorage(
                bytes = 234L * 1024L * 1024L,
                count = 48,
                inFlightCount = 1,
                oldestAgeDays = 42,
            ),
            checkpoints = HostCheckpointsStorage(
                available = true,
                bytes = 344L * 1024L * 1024L,
                checkpointCount = 103,
                workspaceCount = 11,
                orphanRepoCount = 1,
                orphanRepoBytes = 18L * 1024L * 1024L,
            ),
            opencodeBytes = 45L * 1024L * 1024L,
        )
        val storageState = mutableStateOf(HostStorageUiState(status = sampleStatus))
        val previewCalled = mutableStateOf(false)
        val cleanupCalled = mutableStateOf(false)
        val fixtureConn = Connection(
            host = "192.168.1.50",
            port = 22,
            user = "warmdev",
            pin = "SHA256:" + "A".repeat(43),
            binary = "~/.local/bin/modex-host",
            state = "~/.local/state/modex-phone",
        )

        stage = "host-storage-card-en"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            HostSettings(
                                hostName = "arch",
                                saved = fixtureConn,
                                keyLoaded = true,
                                onImportKey = {},
                                onBack = {},
                                onHome = {},
                                onSubmit = { _, _, _ -> null },
                                connected = true,
                                hostReloadState = HostReloadUiState(
                                    status = HostReloadStatus(version = "modex-host 0.1.0-dev.93"),
                                ),
                                onRefreshHostReload = {},
                                onStartHostReload = {},
                                onCancelHostReload = {},
                                hostStorageState = storageState.value,
                                onRefreshHostStorage = {},
                                onPreviewHostStorageCleanup = {
                                    previewCalled.value = true
                                    storageState.value = storageState.value.copy(
                                        preview = HostStorageCleanupResult(
                                            dryRun = true,
                                            attachmentsRemoved = 14,
                                            attachmentsBytesFreed = 124L * 1024L * 1024L,
                                            attachmentsSkippedInFlight = 1,
                                            orphanReposRemoved = 1,
                                            totalBytesFreed = 142L * 1024L * 1024L,
                                            gcNotesEstimated = true,
                                        ),
                                    )
                                },
                                onRunHostStorageCleanup = {
                                    cleanupCalled.value = true
                                    val afterStatus = sampleStatus.copy(
                                        totalBytes = 481L * 1024L * 1024L,
                                        attachments = HostAttachmentsStorage(bytes = 110L * 1024L * 1024L, count = 34, inFlightCount = 1),
                                        checkpoints = HostCheckpointsStorage(available = true, bytes = 326L * 1024L * 1024L, checkpointCount = 103, workspaceCount = 11),
                                    )
                                    storageState.value = storageState.value.copy(
                                        status = afterStatus,
                                        preview = null,
                                        lastResult = HostStorageCleanupResult(
                                            dryRun = false,
                                            attachmentsRemoved = 14,
                                            orphanReposRemoved = 1,
                                            gcReposRun = 4,
                                            totalBytesFreed = 142L * 1024L * 1024L,
                                            after = afterStatus,
                                        ),
                                    )
                                },
                                onClearHostStoragePreview = {
                                    storageState.value = storageState.value.copy(preview = null)
                                },
                            )
                        }
                    }
                }
            }
        }
        waitNode("Host storage title") { it.text?.toString() == "Host storage" }
        waitNode("Total size badge") { it.text?.toString() == "623.0 MB" }
        SystemClock.sleep(250)
        saveShot("host-storage-card-en")

        stage = "open-cleanup-sheet"
        clickText("Clean up…")
        waitNode("Sheet title") { it.text?.toString() == "Clean up host storage" }
        waitNode("Dry-run preview text") { it.text?.toString()?.contains("Would free 142.0 MB") == true }
        check(previewCalled.value) { "Preview callback did not fire on sheet open" }
        SystemClock.sleep(250)
        saveShot("host-storage-sheet-en")

        stage = "confirm-cleanup-dialog"
        clickText("Clean up now")
        waitNode("Confirm dialog title") { it.text?.toString() == "Clean up host storage?" }
        SystemClock.sleep(250)
        saveShot("host-storage-confirm-en")

        stage = "apply-cleanup"
        clickDialogButton("Clean up host storage?", "Clean up now")
        waitNode("Post-cleanup notice") { it.text?.toString()?.contains("Freed 142.0 MB") == true }
        check(cleanupCalled.value) { "Run cleanup callback did not fire after confirm" }
        saveShot("host-storage-after-en")

        stage = "compact-vi-card"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                val baseDensity = LocalDensity.current
                CompositionLocalProvider(
                    LocalDensity provides Density(baseDensity.density, fontScale = 1.3f),
                    LocalAppLanguage provides ResolvedLanguage.VI,
                ) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            Box(Modifier.padding(horizontal = 16.dp, vertical = 48.dp).width(328.dp)) {
                                HostStorageCard(
                                    state = HostStorageUiState(
                                        status = sampleStatus,
                                        unsupported = true,
                                    ),
                                    onRefresh = {},
                                    onPreviewCleanup = {},
                                    onRunCleanup = {},
                                    onClearPreview = {},
                                )
                            }
                        }
                    }
                }
            }
        }
        waitNode("VI unsupported badge") { it.text?.toString() == "Cần cập nhật" }
        val refreshText = waitNode("VI Refresh button") { it.text?.toString() == "Làm mới" }
        val refreshBounds = Rect().also(refreshText::getBoundsInScreen)
        check(refreshBounds.width() > 20 && refreshBounds.right <= activity.resources.displayMetrics.widthPixels) {
            "Refresh button clipped in compact VI 1.3x layout: $refreshBounds"
        }
        SystemClock.sleep(250)
        saveShot("host-storage-compact-vi")

        stage = "compact-vi-sheet"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                val baseDensity = LocalDensity.current
                CompositionLocalProvider(
                    LocalDensity provides Density(baseDensity.density, fontScale = 1.3f),
                    LocalAppLanguage provides ResolvedLanguage.VI,
                ) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            HostStorageCleanupSheet(
                                state = HostStorageUiState(
                                    status = sampleStatus,
                                    preview = HostStorageCleanupResult(
                                        dryRun = true,
                                        attachmentsRemoved = 14,
                                        orphanReposRemoved = 1,
                                        totalBytesFreed = 142L * 1024L * 1024L,
                                        gcNotesEstimated = true,
                                    ),
                                ),
                                onPreview = {},
                                onRun = {},
                                onDismiss = {},
                            )
                        }
                    }
                }
            }
        }
        val closeBtn = waitNode("VI Close button") { it.text?.toString() == "Đóng" }
        val runBtn = waitNode("VI Run button") { it.text?.toString() == "Dọn ngay" }
        val closeBounds = Rect().also(closeBtn::getBoundsInScreen)
        val runBounds = Rect().also(runBtn::getBoundsInScreen)
        check(closeBounds.right <= activity.resources.displayMetrics.widthPixels && runBounds.right <= activity.resources.displayMetrics.widthPixels) {
            "Bottom sheet buttons clipped in compact VI 1.3x: close=$closeBounds run=$runBounds"
        }
        SystemClock.sleep(250)
        saveShot("host-storage-sheet-compact-vi")

        result.putString("result", "PASS: host-storage card, live dry-run preview sheet, confirm dialog, post-cleanup update, and compact VI 1.3x verified")
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL at $stage: ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, result)
    } finally {
        runCatching {
            runOnMainSync {
                app.appPrefs.updateLanguage(origLang)
                app.appPrefs.restoreForTest(
                    themeId = origTheme,
                    accentId = origAccent,
                    agentLogMode = origLogMode,
                    diffDisplayMode = origDiffMode,
                    onboardingCompleted = origOnboarded,
                    themeMode = origThemeMode,
                    darkThemeId = origDarkTheme,
                    lightThemeId = origLightTheme,
                    commitSync = true,
                )
            }
        }
    }
}
