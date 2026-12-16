package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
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

internal fun Instrumentation.hostDoctorSmoke() {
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
        val dir = File(targetContext.filesDir, "p10m3-shots").apply { mkdirs() }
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

    fun findScrollable(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
        if (n == null) return null
        if (n.isVisibleToUser && n.isScrollable) return n
        for (i in 0 until n.childCount) {
            findScrollable(n.getChild(i))?.let { return it }
        }
        return null
    }

    fun waitNode(
        desc: String,
        timeoutMs: Long = 6_000L,
        scrollIfNeeded: Boolean = false,
        match: (AccessibilityNodeInfo) -> Boolean,
    ): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + timeoutMs
        while (SystemClock.uptimeMillis() < deadline) {
            findNode(match)?.let { return it }
            if (scrollIfNeeded) {
                uiAutomation.serviceInfo = uiAutomation.serviceInfo
                val roots = uiAutomation.windows.reversed().mapNotNull { it.root } + listOfNotNull(uiAutomation.rootInActiveWindow)
                for (root in roots) {
                    val sc = findScrollable(root)
                    if (sc != null) {
                        sc.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
                        break
                    }
                }
            }
            SystemClock.sleep(150)
        }
        error("Timed out waiting for $desc at stage=$stage")
    }

    fun findClickableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? {
        var cur: AccessibilityNodeInfo? = node
        while (cur != null && !(cur.isClickable && cur.isEnabled)) cur = cur.parent
        return cur
    }

    fun clickText(label: String, scrollIfNeeded: Boolean = false) {
        val node = waitNode(label, scrollIfNeeded = scrollIfNeeded) {
            it.text?.toString() == label || it.contentDescription?.toString() == label
        }
        val target = findClickableAncestor(node) ?: error("No clickable ancestor for $label at stage=$stage")
        check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "ACTION_CLICK failed for $label at stage=$stage" }
        waitForIdleSync()
        SystemClock.sleep(250)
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

        val sampleReport = HostDoctorReport(
            modexVersion = "modex 0.1.0-dev.96 (c1638a0)",
            hostVersion = "modex-host 0.1.0-dev.96 (c1638a0)",
            os = "linux",
            arch = "amd64",
            generatedAt = "2026-12-16T02:30:00Z",
            summary = HostDoctorSummary(
                passed = 3,
                warnings = 1,
                failed = 1,
                skipped = 1,
                readyAgents = 2,
                totalAgents = 4,
            ),
            checks = listOf(
                HostDoctorCheck(
                    id = "binaries",
                    category = "host",
                    name = "Modex binaries",
                    status = HostDoctorStatus.OK,
                    summary = "modex and modex-host match",
                    detail = "modex-host 0.1.0-dev.96 · /home/warmdev/.local/bin/modex-host",
                ),
                HostDoctorCheck(
                    id = "ssh",
                    category = "network",
                    name = "Local SSH server & keys",
                    status = HostDoctorStatus.FAIL,
                    summary = "SSH authorized_keys permissions unsafe",
                    detail = "/home/warmdev/.ssh/authorized_keys mode 0644 (must be 0600)",
                    fix = "chmod 700 ~/.ssh && chmod 600 ~/.ssh/authorized_keys",
                ),
                HostDoctorCheck(
                    id = "service",
                    category = "host",
                    name = "Background host service",
                    status = HostDoctorStatus.WARN,
                    summary = "Running supervisor lags behind installed modex-host",
                    detail = "running=0.1.0-dev.95, installed=0.1.0-dev.96",
                    fix = "modex service reload",
                ),
                HostDoctorCheck(
                    id = "cloud_relay",
                    category = "network",
                    name = "Modex Cloud Relay",
                    status = HostDoctorStatus.SKIP,
                    summary = "Not linked (Direct SSH works standalone)",
                    fix = "modex-host --login",
                ),
            ),
            agents = listOf(
                HostDoctorAgent(
                    id = "codex",
                    label = "Codex",
                    installed = true,
                    ready = true,
                    authStatus = "authenticated",
                    authSummary = "ChatGPT",
                    version = "codex-cli 0.177.4",
                ),
                HostDoctorAgent(
                    id = "claude",
                    label = "Claude Code",
                    installed = true,
                    ready = true,
                    authStatus = "authenticated",
                    authSummary = "API key",
                    version = "2.1.332",
                ),
                HostDoctorAgent(
                    id = "opencode",
                    label = "OpenCode",
                    installed = true,
                    ready = false,
                    authStatus = "signed_out",
                    version = "opencode v2.5.1",
                    reason = "No OpenCode provider credential configured.",
                    fix = "opencode auth login",
                ),
                HostDoctorAgent(
                    id = "antigravity",
                    label = "Antigravity",
                    installed = false,
                    ready = false,
                    authStatus = "unavailable",
                    reason = "Install Antigravity CLI ('agy') and sign in.",
                    fix = "agy acp --login",
                ),
            ),
        )

        val doctorState = mutableStateOf(HostDoctorUiState())
        val runCalls = mutableListOf<Boolean>()
        val fixtureConn = Connection(
            host = "192.168.1.50",
            port = 22,
            user = "warmdev",
            pin = "SHA256:" + "A".repeat(43),
            binary = "~/.local/bin/modex-host",
            state = "~/.local/state/modex-phone",
        )

        stage = "host-doctor-idle-en"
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
                                    status = HostReloadStatus(version = "modex-host 0.1.0-dev.96"),
                                ),
                                onRefreshHostReload = {},
                                onStartHostReload = {},
                                onCancelHostReload = {},
                                hostDoctorState = doctorState.value,
                                onRunHostDoctor = { noNet ->
                                    runCalls += noNet
                                    doctorState.value = HostDoctorUiState(
                                        report = sampleReport,
                                        noNetwork = noNet,
                                    )
                                },
                            )
                        }
                    }
                }
            }
        }
        waitNode("Host health title", scrollIfNeeded = true) { it.text?.toString() == "Host health" }
        waitNode("Run Host Doctor CTA", scrollIfNeeded = true) { it.text?.toString() == "Run Host Doctor" }
        SystemClock.sleep(250)
        saveShot("host-doctor-idle-en")

        stage = "host-doctor-card-en"
        clickText("Run Host Doctor", scrollIfNeeded = true)
        check(runCalls == listOf(false)) { "Expected initial run(noNetwork=false), got $runCalls" }
        waitNode("1 failed pill", scrollIfNeeded = true) { it.text?.toString() == "1 failed" }
        waitNode("View diagnostic report button", scrollIfNeeded = true) { it.text?.toString() == "View diagnostic report" }
        SystemClock.sleep(250)
        saveShot("host-doctor-card-en")

        stage = "host-doctor-sheet-en"
        clickText("View diagnostic report", scrollIfNeeded = true)
        waitNode("Sheet title Host Doctor") { it.text?.toString() == "Host Doctor" }
        waitNode("System checks header") { it.text?.toString() == "System checks" }
        waitNode("Fix command box") { it.text?.toString()?.contains("chmod 700 ~/.ssh") == true }
        SystemClock.sleep(250)
        saveShot("host-doctor-sheet-en")

        stage = "host-doctor-sheet-toggle-rerun-copy"
        clickText("Skip network check")
        clickText("Re-run")
        check(runCalls == listOf(false, true)) { "Expected Re-run(noNetwork=true), got $runCalls" }
        clickText("Copy report")
        waitNode("Copied confirmation") { it.text?.toString() == "Copied" }

        stage = "host-doctor-sheet-agents-en"
        waitNode("Agent runtimes section", scrollIfNeeded = true) { it.text?.toString() == "Agent runtimes" }
        waitNode("Antigravity fix", scrollIfNeeded = true) { it.text?.toString()?.contains("agy acp --login") == true }
        SystemClock.sleep(250)
        saveShot("host-doctor-sheet-agents-en")

        stage = "host-doctor-compact-vi"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-latte", "theme")
                val baseDensity = LocalDensity.current
                CompositionLocalProvider(
                    LocalDensity provides Density(baseDensity.density, fontScale = 1.3f),
                    LocalAppLanguage provides ResolvedLanguage.VI,
                ) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            HostDoctorSheet(
                                state = HostDoctorUiState(report = sampleReport, noNetwork = true),
                                onRun = {},
                                onDismiss = {},
                            )
                        }
                    }
                }
            }
        }
        val rerunBtn = waitNode("VI Re-run button") { it.text?.toString() == "Chạy lại" }
        val copyBtn = waitNode("VI Copy report button") { it.text?.toString() == "Chép báo cáo" }
        val doneBtn = waitNode("VI Done button") { it.text?.toString() == "Xong" }
        val metricsWidth = activity.resources.displayMetrics.widthPixels
        for (node in listOf(rerunBtn, copyBtn, doneBtn)) {
            val b = Rect().also(node::getBoundsInScreen)
            check(b.width() > 20 && b.right <= metricsWidth) {
                "Compact VI 1.3x button clipped: ${node.text} -> $b (screenW=$metricsWidth)"
            }
        }
        SystemClock.sleep(250)
        saveShot("host-doctor-compact-vi")

        stage = "host-doctor-unsupported-en"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            androidx.compose.foundation.layout.Box(
                                Modifier.padding(horizontal = 16.dp, vertical = 48.dp),
                            ) {
                                HostDoctorCard(
                                    state = HostDoctorUiState(unsupported = true),
                                    onRun = {},
                                )
                            }
                        }
                    }
                }
            }
        }
        waitNode("Update required badge") { it.text?.toString() == "Update required" }
        waitNode("Upgrade guidance") { it.text?.toString()?.contains("predates remote Host Doctor") == true }
        SystemClock.sleep(250)
        saveShot("host-doctor-unsupported-en")

        result.putString(
            "result",
            "PASS: host-doctor idle/populated cards, sheet checks/agents, Skip network re-run, clipboard copy, compact Latte VI 1.3x, and unsupported state verified",
        )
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
