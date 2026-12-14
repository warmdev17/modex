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
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import java.io.File

internal fun Instrumentation.hostReloadSmoke() {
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
        val dir = File(targetContext.filesDir, "phase8-shots").apply { mkdirs() }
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
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity

        val drainingState = HostReloadUiState(
            status = HostReloadStatus(
                draining = true,
                committing = false,
                activeCount = 2,
                reasons = listOf("active_turns", "pending_decision"),
                instance = "inst-live",
                version = "modex-host 0.1.0-dev.90",
            ),
            notice = "Drain armed. Waiting for active work to finish…",
        )
        val reloadState = mutableStateOf(drainingState)
        val cancelledCalled = mutableStateOf(false)
        val startedCalled = mutableStateOf(false)

        // 1. Verify HostReloadBanner rendering inside real ChatWorkspace (catches DEX arg/Verifier issues too)
        stage = "banner"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            ChatWorkspace(
                                host = "arch",
                                connected = true,
                                connecting = false,
                                selected = "t-reload",
                                threads = listOf("t-reload"),
                                titles = mapOf("t-reload" to "Host reload smoke"),
                                messages = listOf(ChatEntry(id = "m1", role = "You", text = "Trigger host reload")),
                                busy = false,
                                historyLoading = false,
                                hasMore = false,
                                error = "",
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
                                hostReloadBindings = HostReloadBindings(
                                    state = reloadState.value,
                                    onCancel = {},
                                ),
                            )
                        }
                    }
                }
            }
        }
        waitNode("banner headline") { it.text?.toString()?.contains("Host draining · 2 active") == true }
        waitNode("banner Manage button") { it.text?.toString() == "Manage" }
        waitNode("banner Cancel button") { it.text?.toString() == "Cancel" }
        SystemClock.sleep(250)
        saveShot("host-reload-banner")

        // 2. Verify HostSettings HostReloadCard draining -> Cancel -> Reload confirm dialog -> Confirm
        stage = "settings-draining"
        val fixtureConn = Connection(
            host = "127.0.0.1",
            port = 22,
            user = "warmdev",
            pin = "SHA256:" + "A".repeat(43),
            binary = "~/.local/bin/modex-host",
            state = "~/.local/state/modex-phone",
        )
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
                                hostReloadState = reloadState.value,
                                onRefreshHostReload = {},
                                onStartHostReload = {
                                    startedCalled.value = true
                                    reloadState.value = reloadState.value.copy(
                                        status = HostReloadStatus(draining = true, activeCount = 0, version = "modex-host 0.1.0-dev.90"),
                                        notice = "Host ready to reload. Finishing flush…",
                                    )
                                },
                                onCancelHostReload = {
                                    cancelledCalled.value = true
                                    reloadState.value = HostReloadUiState(
                                        status = HostReloadStatus(draining = false, activeCount = 0, version = "modex-host 0.1.0-dev.90"),
                                        notice = "Host reload cancelled.",
                                    )
                                },
                            )
                        }
                    }
                }
            }
        }
        waitNode("Host reload title") { it.text?.toString() == "Host reload" }
        waitNode("Draining badge") { it.text?.toString() == "Draining · 2" }
        waitNode("Active blocker label") { it.text?.toString() == "Pending approval or question" }
        SystemClock.sleep(250)
        saveShot("host-settings-draining")

        stage = "cancel-reload"
        clickText("Cancel reload")
        waitNode("Ready badge") { it.text?.toString() == "Ready" }
        check(cancelledCalled.value) { "Cancel reload callback did not fire" }

        stage = "confirm-dialog"
        clickText("Reload host")
        waitNode("Dialog title") { it.text?.toString() == "Reload host?" }
        SystemClock.sleep(250)
        saveShot("host-reload-confirm")

        stage = "confirm-reload"
        clickDialogButton("Reload host?", "Reload host")
        waitNode("Draining after confirm") { it.text?.toString() == "Draining" }
        check(startedCalled.value) { "Start reload callback did not fire" }

        // 5. Verify compact 360dp @ 1.3x font scale in VI does not clip Refresh ("Làm mới") button
        stage = "compact-vi"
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
                                HostReloadCard(
                                    state = HostReloadUiState(
                                        status = HostReloadStatus(version = "modex-host 0.1.0-dev.90"),
                                        unsupported = true,
                                    ),
                                    onRefresh = {},
                                    onStartReload = {},
                                    onCancelReload = {},
                                )
                            }
                        }
                    }
                }
            }
        }
        waitNode("VI unsupported badge") { it.text?.toString() == "Cần cập nhật" }
        val refreshText = waitNode("VI Refresh button") { it.text?.toString() == "Làm mới" }
        val bounds = Rect().also(refreshText::getBoundsInScreen)
        check(bounds.width() > 20 && bounds.height() > 10 && bounds.right <= activity.resources.displayMetrics.widthPixels) {
            "Refresh button clipped in compact VI 1.3x layout: $bounds"
        }
        SystemClock.sleep(250)
        saveShot("host-settings-compact-vi")

        result.putString("result", "PASS: host-reload ChatWorkspace banner, draining blockers, cancel, confirm, and compact VI 1.3x verified")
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
