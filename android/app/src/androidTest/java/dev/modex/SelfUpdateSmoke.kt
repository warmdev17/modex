package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import java.io.File

internal fun Instrumentation.selfUpdateSmoke() {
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
        val dir = File(targetContext.filesDir, "p9m3-shots").apply { mkdirs() }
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

        val sampleRelease = AppReleaseInfo(
            tagName = "v0.1.0-dev.95",
            versionName = "0.1.0-dev.95",
            prerelease = true,
            htmlUrl = "https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.95",
            publishedAt = "2026-12-15T14:00:00Z",
            releaseNotes = "1-tap Android APK updater, modex upgrade CLI, and remote Host update over SSH & Relay.",
            apkAssetName = "modex-0.1.0-dev.95.apk",
            apkSizeBytes = 15L * 1024L * 1024L,
            apkDownloadUrl = "https://github.com/warmdev17/modex/releases/download/v0.1.0-dev.95/modex-0.1.0-dev.95.apk",
            checksumUrl = "https://github.com/warmdev17/modex/releases/download/v0.1.0-dev.95/checksums.txt",
        )

        // 1. AppUpdateCard states (Available, Downloading, Ready to install)
        stage = "app-update-en"
        val appState = mutableStateOf(
            AppUpdateUiState(
                installedVersion = "0.1.0-dev.94",
                installedVersionCode = 1004L,
                phase = AppUpdatePhase.AVAILABLE,
                release = sampleRelease,
                totalBytes = sampleRelease.apkSizeBytes,
            ),
        )
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            Column(
                                Modifier.padding(16.dp).verticalScroll(rememberScrollState()),
                                verticalArrangement = Arrangement.spacedBy(12.dp),
                            ) {
                                AppUpdateCard(
                                    state = appState.value,
                                    onCheck = {},
                                    onDownload = {
                                        appState.value = appState.value.copy(
                                            phase = AppUpdatePhase.READY_TO_INSTALL,
                                            verifiedSha256 = "a".repeat(64),
                                            downloadedFilePath = "/cache/modex-0.1.0-dev.95.apk",
                                        )
                                    },
                                    onCancelDownload = {},
                                    onInstall = {},
                                    onOpenReleasePage = {},
                                )
                                AppUpdateCard(
                                    state = AppUpdateUiState(
                                        installedVersion = "0.1.0-dev.94",
                                        installedVersionCode = 1004L,
                                        phase = AppUpdatePhase.DOWNLOADING,
                                        release = sampleRelease,
                                        downloadedBytes = 9L * 1024L * 1024L,
                                        totalBytes = 15L * 1024L * 1024L,
                                    ),
                                    onCheck = {},
                                    onDownload = {},
                                    onCancelDownload = {},
                                    onInstall = {},
                                    onOpenReleasePage = {},
                                )
                            }
                        }
                    }
                }
            }
        }
        waitNode("App update title") { it.text?.toString() == "App update" }
        waitNode("Download CTA") { it.text?.toString() == "Download & verify" }
        SystemClock.sleep(250)
        saveShot("app-update-en")

        stage = "app-update-ready-en"
        clickText("Download & verify")
        waitNode("Ready Install CTA") { it.text?.toString() == "Install update" }
        SystemClock.sleep(250)
        saveShot("app-update-ready-en")

        // 2. HostSettings HostUpdateCard -> Confirm Dialog -> Updated Banner
        stage = "host-update-en"
        val hostCheck = HostUpdateCheckResult(
            currentVersion = "v0.1.0-dev.94",
            latestVersion = "v0.1.0-dev.95",
            updateAvailable = true,
            prerelease = true,
            releaseNotes = "1-tap self-update CLI + Android Host update controls.",
            reloadSupported = true,
        )
        val hostUpdateState = mutableStateOf(HostUpdateUiState(checkResult = hostCheck))
        val applyCalled = mutableStateOf(false)
        val fixtureConn = Connection(
            host = "192.168.1.50",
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
                                hostReloadState = HostReloadUiState(
                                    status = HostReloadStatus(version = "modex-host 0.1.0-dev.94"),
                                ),
                                onRefreshHostReload = {},
                                onStartHostReload = {},
                                onCancelHostReload = {},
                                hostUpdateState = hostUpdateState.value,
                                onCheckHostUpdate = {},
                                onApplyHostUpdate = { ver, _ ->
                                    applyCalled.value = true
                                    hostUpdateState.value = HostUpdateUiState(
                                        checkResult = hostCheck.copy(currentVersion = ver, updateAvailable = false),
                                        lastResult = HostUpdateApplyResult(
                                            updated = true,
                                            currentVersion = "v0.1.0-dev.94",
                                            targetVersion = ver,
                                            reloadSupported = true,
                                            reloadArmed = true,
                                            reloadNote = "Host reload armed.",
                                        ),
                                    )
                                },
                            )
                        }
                    }
                }
            }
        }
        waitNode("Host update title") { it.text?.toString() == "Host update" }
        waitNode("Update host CTA") { it.text?.toString() == "Update host to v0.1.0-dev.95" }
        SystemClock.sleep(250)
        saveShot("host-update-card-en")

        stage = "host-update-confirm-en"
        clickText("Update host to v0.1.0-dev.95")
        waitNode("Confirm title") { it.text?.toString() == "Update host to v0.1.0-dev.95?" }
        SystemClock.sleep(250)
        saveShot("host-update-confirm-en")

        stage = "host-update-applied-en"
        clickDialogButton("Update host to v0.1.0-dev.95?", "Update host")
        waitNode("Updated notice") { it.text?.toString()?.contains("Updated to v0.1.0-dev.95") == true }
        check(applyCalled.value) { "onApplyHostUpdate callback did not fire" }
        SystemClock.sleep(250)
        saveShot("host-update-after-en")

        // 3. Compact 360dp @ 1.3x VI overflow check on both cards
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
                            Box(Modifier.padding(horizontal = 16.dp, vertical = 24.dp).width(328.dp)) {
                                Column(
                                    Modifier.verticalScroll(rememberScrollState()),
                                    verticalArrangement = Arrangement.spacedBy(12.dp),
                                ) {
                                    AppUpdateCard(
                                        state = AppUpdateUiState(
                                            installedVersion = "0.1.0-dev.94",
                                            installedVersionCode = 1004L,
                                            phase = AppUpdatePhase.PERMISSION_REQUIRED,
                                            release = sampleRelease,
                                        ),
                                        onCheck = {},
                                        onDownload = {},
                                        onCancelDownload = {},
                                        onInstall = {},
                                        onOpenReleasePage = {},
                                    )
                                    HostUpdateCard(
                                        state = HostUpdateUiState(checkResult = hostCheck),
                                        onCheck = {},
                                        onApply = { _, _ -> },
                                    )
                                }
                            }
                        }
                    }
                }
            }
        }
        val viAllowBtn = waitNode("VI Allow CTA") { it.text?.toString() == "Cấp quyền & cài" }
        val viHostBtn = waitNode("VI Host CTA") { it.text?.toString() == "Cập nhật host lên v0.1.0-dev.95" }
        val allowBounds = Rect().also(viAllowBtn::getBoundsInScreen)
        val hostBounds = Rect().also(viHostBtn::getBoundsInScreen)
        val maxW = activity.resources.displayMetrics.widthPixels
        check(allowBounds.width() > 20 && allowBounds.right <= maxW && hostBounds.width() > 20 && hostBounds.right <= maxW) {
            "Button clipped in compact VI 1.3x: allow=$allowBounds host=$hostBounds maxW=$maxW"
        }
        SystemClock.sleep(250)
        saveShot("self-update-compact-vi")

        result.putString("result", "PASS: self-update AppUpdateCard, HostUpdateCard, confirm dialog, post-apply reload banner, and compact VI 1.3x verified")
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
