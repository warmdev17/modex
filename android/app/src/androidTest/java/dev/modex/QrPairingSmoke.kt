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
import androidx.compose.foundation.layout.width
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import java.io.File
import java.net.URLEncoder
import java.nio.charset.StandardCharsets

internal fun Instrumentation.qrPairingSmoke() {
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
        val dir = File(targetContext.filesDir, "p11-shots").apply { mkdirs() }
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
            SystemClock.sleep(150)
        }
        error("Timed out waiting for $desc at stage=$stage")
    }

    fun clickText(label: String) {
        val node = waitNode(label) { it.text?.toString() == label || it.contentDescription?.toString() == label }
        var cur: AccessibilityNodeInfo? = node
        while (cur != null && !(cur.isClickable && cur.isEnabled)) cur = cur.parent
        val target = cur ?: error("No clickable ancestor for $label at stage=$stage")
        check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "ACTION_CLICK failed for $label at stage=$stage" }
        waitForIdleSync()
        SystemClock.sleep(250)
    }

    fun setFieldText(label: String, value: String) {
        val node = waitNode("field $label") { it.text?.toString() == label || it.contentDescription?.toString() == label }
        val edit = if (node.isEditable) node else node.parent
        check(
            edit.performAction(
                AccessibilityNodeInfo.ACTION_SET_TEXT,
                Bundle().apply { putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value) },
            ),
        ) { "Cannot edit field $label at stage=$stage" }
        waitForIdleSync()
        SystemClock.sleep(200)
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

        stage = "add-host-with-qr-card"
        clickText("Add host")
        waitNode("Scan QR top bar pill") { it.text?.toString() == "Scan QR" }
        waitNode("Hostname or IP field") { it.text?.toString() == "Hostname or IP" }
        SystemClock.sleep(250)
        saveShot("qr-add-host-dark-en")

        stage = "scanner-to-paste-sheet"
        clickText("Scan QR")
        waitNode("Scanner toolbar title") { it.text?.toString() == "Scan pairing QR" }
        clickText("Paste pairing code")
        waitNode("Paste sheet title") { it.text?.toString() == "Paste pairing code" }

        stage = "invalid-uri-validation"
        setFieldText("Pairing URI", "https://insecure.example/pair")
        clickText("Continue")
        waitNode("Rejected non-modex URI") { it.text?.toString()?.contains("Not a supported Modex") == true }

        val sshPin = "SHA256:" + "A".repeat(43)
        val tlsPin = "SHA256:" + "B".repeat(43)
        fun enc(v: String) = URLEncoder.encode(v, StandardCharsets.UTF_8.name())
        val validUri = "modex://pair/v1?h=100.80.1.2&addrs=192.168.1.50&p=2222&u=warmdev" +
            "&k=${enc(sshPin)}&n=${enc("Studio Linux")}&b=${enc("/usr/local/bin/modex-host")}" +
            "&ep=45678&tp=${enc(tlsPin)}&t=AbCdEfGhIjKlMnOpQrStUvWxYz012345"

        stage = "valid-uri-paste-sheet"
        setFieldText("Pairing URI", validUri)
        SystemClock.sleep(250)
        saveShot("qr-paste-sheet-dark-en")

        stage = "confirm-sheet-en"
        clickText("Continue")
        waitNode("Confirm title") { it.text?.toString() == "Review host pairing" }
        waitNode("Host + fallback") { it.text?.toString()?.contains("100.80.1.2 (+1 fallback)") == true }
        waitNode("SSH target summary") { it.text?.toString()?.contains("warmdev · :2222 · Linux / macOS") == true }
        waitNode("Pair & connect CTA") { it.text?.toString() == "Pair & connect" }
        SystemClock.sleep(250)
        saveShot("qr-confirm-sheet-dark-en")

        stage = "prefilled-host-form"
        clickText("Fill form only")
        waitNode("Prefilled host") { it.text?.toString() == "100.80.1.2" }
        waitNode("Prefilled display name") { it.text?.toString() == "Studio Linux" }
        waitNode("Prefilled port") { it.text?.toString() == "2222" }
        waitNode("Prefilled user") { it.text?.toString() == "warmdev" }
        SystemClock.sleep(250)
        saveShot("qr-prefilled-form-dark-en")

        stage = "confirm-compact-light-vi"
        val samplePayload = parseQrPairingUri(validUri).getOrThrow()
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-latte", "theme")
                val baseDensity = LocalDensity.current
                Box(Modifier.fillMaxSize()) {
                    CompositionLocalProvider(
                        LocalDensity provides Density(baseDensity.density, fontScale = 1.3f),
                        LocalAppLanguage provides ResolvedLanguage.VI,
                    ) {
                        ModexTheme(palette = palette, syntax = syntax) {
                            Surface(Modifier.width(360.dp)) {
                                QrConfirmSheet(
                                    payload = samplePayload,
                                    displayName = "Máy Linux",
                                    busy = false,
                                    error = "",
                                    onDisplayNameChange = {},
                                    onPairAndConnect = {},
                                    onFillOnly = {},
                                    onScanAnother = {},
                                    onDismiss = {},
                                )
                            }
                        }
                    }
                }
            }
        }
        val fillVi = waitNode("VI Fill form only") { it.text?.toString() == "Chỉ điền biểu mẫu" }
        val pairVi = waitNode("VI Pair & connect") { it.text?.toString() == "Ghép nối & kết nối" }
        val cancelVi = waitNode("VI Cancel") { it.text?.toString() == "Hủy" }
        val metricsWidth = activity.resources.displayMetrics.widthPixels
        for (node in listOf(fillVi, pairVi, cancelVi)) {
            val b = Rect().also(node::getBoundsInScreen)
            check(b.width() > 20 && b.right <= metricsWidth) {
                "Compact VI 1.3x control clipped: ${node.text} -> $b (screenW=$metricsWidth)"
            }
        }
        SystemClock.sleep(250)
        saveShot("qr-confirm-compact-light-vi")

        result.putString("result", "PASS: qr-pairing Add host card, paste/invalid/valid flow, confirm sheet, prefill handoff, and compact Latte VI 1.3x verified")
        finish(-1, result)
    } catch (failure: Throwable) {
        saveShot("qr-pairing-failure")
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
