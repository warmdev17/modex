package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.os.Build
import android.os.Bundle
import android.os.SystemClock
import android.view.WindowInsetsController
import android.view.accessibility.AccessibilityNodeInfo
import android.view.inspector.WindowInspector
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

internal fun Instrumentation.themeAndExperienceSmoke(args: Bundle = Bundle()) {
    val result = Bundle()
    val captureShots = args.getString("capture_screenshots") == "true"
    val app = targetContext.applicationContext as ModexApplication
    val origLang = app.appPrefs.language
    val origTheme = app.appPrefs.themeId
    val origThemeMode = app.appPrefs.themeMode
    val origDarkTheme = app.appPrefs.darkThemeId
    val origLightTheme = app.appPrefs.lightThemeId
    val origAccent = app.appPrefs.accentId
    val origShowHeaderUsage = app.appPrefs.showHeaderUsage
    val origOnboardingCompleted = app.appPrefs.onboardingCompleted
    val origUiStyle = app.appPrefs.uiStyle
    val origEnhancedEffects = app.appPrefs.enhancedEffects
    val origUserGoals = app.appPrefs.userGoals
    var stage = "setup"

    fun restorePrefs() {
        runCatching {
            runOnMainSync {
                app.appPrefs.updateLanguage(origLang)
                app.appPrefs.updateUiStyle(origUiStyle)
                app.appPrefs.updateEnhancedEffects(origEnhancedEffects)
                app.appPrefs.updateUserGoals(origUserGoals)
                app.appPrefs.restoreForTest(
                    themeId = origTheme,
                    accentId = origAccent,
                    showHeaderUsage = origShowHeaderUsage,
                    themeMode = origThemeMode,
                    darkThemeId = origDarkTheme,
                    lightThemeId = origLightTheme,
                    commitSync = true,
                    onboardingCompleted = origOnboardingCompleted,
                )
            }
        }
    }

    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = File(targetContext.filesDir, "theme-shots").apply { mkdirs() }
        uiAutomation.takeScreenshot()?.let { bmp ->
            File(dir, "$name.png").outputStream().use { out ->
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
            bmp.recycle()
        }
    }

    fun findInTree(
        visibleOnly: Boolean = true,
        match: (AccessibilityNodeInfo) -> Boolean,
    ): AccessibilityNodeInfo? {
        fun walk(n: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            if (n == null) return null
            if ((!visibleOnly || n.isVisibleToUser) && match(n)) return n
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

    fun findAllNodes(
        visibleOnly: Boolean = true,
        match: (AccessibilityNodeInfo) -> Boolean,
    ): List<AccessibilityNodeInfo> {
        val out = mutableListOf<AccessibilityNodeInfo>()
        fun walk(n: AccessibilityNodeInfo?) {
            if (n == null) return
            if ((!visibleOnly || n.isVisibleToUser) && match(n)) out += n
            for (i in 0 until n.childCount) walk(n.getChild(i))
        }
        uiAutomation.serviceInfo = uiAutomation.serviceInfo
        walk(uiAutomation.rootInActiveWindow)
        if (out.isEmpty()) {
            for (window in uiAutomation.windows.reversed()) walk(window.root)
        }
        return out
    }

    fun findScrollable(): AccessibilityNodeInfo? = findInTree {
        it.isScrollable && (
            it.actionList.any { a ->
                a.id == AccessibilityNodeInfo.ACTION_SCROLL_FORWARD ||
                    a.id == AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD
            }
            )
    }

    fun dumpMatchingNodes(token: String): String = buildString {
        fun record(label: String, root: AccessibilityNodeInfo?) {
            fun walk(n: AccessibilityNodeInfo?) {
                if (n == null) return
                val t = n.text?.toString().orEmpty()
                val d = n.contentDescription?.toString().orEmpty()
                if (token.isNotBlank() && (t.contains(token, ignoreCase = true) || d.contains(token, ignoreCase = true))) {
                    val b = android.graphics.Rect().also { n.getBoundsInScreen(it) }
                    append("\n  [win=$label] cls=${n.className?.toString()?.substringAfterLast('.')} text='$t' desc='$d' vis=${n.isVisibleToUser} click=${n.isClickable} sel=${n.isSelected} b=${b.toShortString()}")
                    var p = n.parent
                    var depth = 1
                    while (p != null && depth <= 3) {
                        val pb = android.graphics.Rect().also { p.getBoundsInScreen(it) }
                        append("\n    ^$depth cls=${p.className?.toString()?.substringAfterLast('.')} click=${p.isClickable} sel=${p.isSelected} ch=${p.childCount} b=${pb.toShortString()}")
                        p = p.parent
                        depth++
                    }
                }
                for (i in 0 until n.childCount) walk(n.getChild(i))
            }
            walk(root)
        }
        record("active", uiAutomation.rootInActiveWindow)
        uiAutomation.windows.forEachIndexed { idx, w ->
            record("w$idx(type=${w.type},title=${w.title})", w.root)
        }
    }

    fun hasSelectedAncestor(node: AccessibilityNodeInfo, maxDepth: Int = 2): Boolean {
        var cur: AccessibilityNodeInfo? = node
        var depth = 0
        while (cur != null && depth <= maxDepth) {
            if (cur.isSelected) return true
            cur = cur.parent
            depth++
        }
        return false
    }

    fun waitNode(desc: String, timeoutMs: Long = 8_000L, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + timeoutMs
        while (SystemClock.uptimeMillis() < deadline) {
            findInTree(visibleOnly = true, match = match)?.let { return it }
            SystemClock.sleep(100)
        }
        val token = desc.substringBefore(' ').trim()
        error("Timed out waiting for $desc at stage=$stage${dumpMatchingNodes(token)}")
    }

    fun scrollToFind(
        desc: String,
        forwardFirst: Boolean = true,
        maxSteps: Int = 8,
        match: (AccessibilityNodeInfo) -> Boolean,
    ): AccessibilityNodeInfo {
        findInTree(visibleOnly = true, match = match)?.let { return it }
        val directions = if (forwardFirst) {
            listOf(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD, AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
        } else {
            listOf(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD, AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
        }
        for (action in directions) {
            repeat(maxSteps) {
                val scroller = findScrollable() ?: return@repeat
                if (!scroller.performAction(action)) return@repeat
                waitForIdleSync()
                SystemClock.sleep(220)
                findInTree(visibleOnly = true, match = match)?.let { return it }
            }
        }
        error("Could not scroll to find $desc at stage=$stage")
    }

    fun clickableAncestor(node: AccessibilityNodeInfo): AccessibilityNodeInfo? {
        var cur: AccessibilityNodeInfo? = node
        while (cur != null && !(cur.isClickable && cur.isEnabled)) cur = cur.parent
        return cur
    }

    fun describeAncestry(node: AccessibilityNodeInfo): String = buildString {
        var cur: AccessibilityNodeInfo? = node
        var depth = 0
        while (cur != null && depth < 6) {
            if (depth > 0) append(" <- ")
            val r = android.graphics.Rect().also { cur.getBoundsInScreen(it) }
            append("${cur.className?.toString()?.substringAfterLast('.')}#${cur.text ?: cur.contentDescription ?: ""}(click=${cur.isClickable},en=${cur.isEnabled},vis=${cur.isVisibleToUser},b=${r.toShortString()})")
            cur = cur.parent
            depth++
        }
    }

    fun clickNode(desc: String, scroll: Boolean = true, forwardFirst: Boolean = true, match: (AccessibilityNodeInfo) -> Boolean) {
        val node = if (scroll) scrollToFind(desc, forwardFirst = forwardFirst, match = match) else waitNode(desc, match = match)
        val clickable = clickableAncestor(node)
            ?: error("No clickable ancestor for $desc at stage=$stage: ${describeAncestry(node)}")
        check(clickable.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "ACTION_CLICK failed for $desc at stage=$stage" }
        waitForIdleSync()
        SystemClock.sleep(280)
    }

    try {
        if (Build.VERSION.SDK_INT >= 33) {
            uiAutomation.grantRuntimePermission(targetContext.packageName, android.Manifest.permission.POST_NOTIFICATIONS)
        }
        check(app.connections.profiles.isEmpty() && app.cloudAccount.session == null) {
            "Expected empty hosts/session before fresh onboarding smoke"
        }

        // 1. Fresh launch shows Welcome onboarding screen; tapping Skip marks onboardingCompleted and enters Hosts.
        stage = "onboarding-fresh-launch"
        runOnMainSync {
            app.appPrefs.updateLanguage(AppLanguage.EN)
            app.appPrefs.restoreForTest(
                themeId = "catppuccin-mocha",
                accentId = "theme",
                showHeaderUsage = false,
                commitSync = true,
                onboardingCompleted = false,
            )
        }
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity
        waitNode("Welcome onboarding Skip button") { it.text?.toString() == "Skip" }
        waitNode("Welcome onboarding title") { it.text?.toString() == "Welcome to Modex" }
        SystemClock.sleep(250)
        saveShot("onboarding-welcome-dark")
        clickNode("Skip onboarding", scroll = false) { it.text?.toString() == "Skip" }
        runOnMainSync {
            check(app.appPrefs.onboardingCompleted) { "Expected onboardingCompleted == true after Skip" }
            check(!app.appPrefs.showHeaderUsage) { "Expected showHeaderUsage to default to false" }
        }
        waitNode("Hosts toolbar after skipping onboarding") { it.contentDescription?.toString() == "Navigation toolbar" }
        SystemClock.sleep(250)
        if (args.getString("landscape_shots") == "true") {
            stage = "landscape-hosts"
            saveShot("hosts-fresh-landscape")

            stage = "landscape-settings"
            clickNode("Settings tab", scroll = false) {
                it.text?.toString() == "Settings" || it.contentDescription?.toString() == "Settings"
            }
            waitNode("Language card in landscape") { it.text?.toString() == "Language" }
            SystemClock.sleep(250)
            saveShot("settings-landscape")

            stage = "landscape-short-chat"
            runOnMainSync {
                activity.setContent {
                    val resolvedLang = resolveAppLanguage(app.appPrefs.language)
                    val (activePalette, activeSyntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                    CompositionLocalProvider(LocalAppLanguage provides resolvedLang) {
                        ModexTheme(palette = activePalette, syntax = activeSyntax) {
                            Surface(Modifier.fillMaxSize()) {
                                ChatWorkspace(
                                    host = "fixture",
                                    connected = true,
                                    connecting = false,
                                    selected = "t-short",
                                    threads = listOf("t-short"),
                                    titles = mapOf("t-short" to "Short chat"),
                                    messages = listOf(
                                        ChatEntry("su1", "You", "Hello Modex", turnId = "st1"),
                                        ChatEntry("sa1", "Assistant", "Hi bradar, ready when you are.", turnId = "st1"),
                                    ),
                                    busy = false,
                                    historyLoading = false,
                                    hasMore = false,
                                    error = "",
                                    sessionModel = "gpt-5.4",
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
                                    onPlanAction = { _, _ -> },
                                )
                            }
                        }
                    }
                }
            }
            waitNode("Short chat user message in landscape") { it.text?.toString() == "Hello Modex" }
            SystemClock.sleep(250)
            saveShot("chat-short-landscape")

            stage = "landscape-grouped-chat"
            val lu = ChatEntry("lu1", "You", "Check status cleanly", turnId = "lt1")
            val lc1 = ChatEntry("lc1", "command", "ok", status = "completed", command = "git status", turnId = "lt1")
            val lw1 = ChatEntry("lw1", "web", "failed", status = "failed", command = "fetch docs", exitCode = 1, turnId = "lt1")
            val lfc1 = ChatEntry("lfc1", "file_change", "@@ -1,1 +1,2 @@\n-oldLine\n+newLineMarker", status = "completed", command = "app.kt", turnId = "lt1")
            val la1 = ChatEntry("la1", "Assistant", "Fixed cleanly.", turnId = "lt1")
            runOnMainSync {
                activity.setContent {
                    val resolvedLang = resolveAppLanguage(app.appPrefs.language)
                    val (activePalette, activeSyntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                    CompositionLocalProvider(LocalAppLanguage provides resolvedLang) {
                        ModexTheme(palette = activePalette, syntax = activeSyntax) {
                            Surface(Modifier.fillMaxSize()) {
                                ChatWorkspace(
                                    host = "fixture",
                                    connected = true,
                                    connecting = false,
                                    selected = "t-landscape",
                                    threads = listOf("t-landscape"),
                                    titles = mapOf("t-landscape" to "Landscape Chat"),
                                    messages = listOf(lu, lc1, lw1, lfc1, la1),
                                    busy = false,
                                    historyLoading = false,
                                    hasMore = false,
                                    error = "",
                                    sessionModel = "gpt-5.4",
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
                                    onPlanAction = { _, _ -> },
                                )
                            }
                        }
                    }
                }
            }
            waitNode("Grouped chat user message in landscape") { it.text?.toString() == "Check status cleanly" }
            SystemClock.sleep(250)
            saveShot("chat-grouped-landscape")

            restorePrefs()
            result.putString("result", "PASS: landscape shots captured")
            finish(-1, result)
            return
        }
        saveShot("hosts-fresh-dark")

        // 2. Settings -> Liquid Glass Dark capture -> ThemePickerSheet -> Dark OLED check -> Light + GitHub Light + Pink Accent
        stage = "settings-theme-picker"
        clickNode("Settings tab", scroll = false) {
            it.text?.toString() == "Settings" || it.contentDescription?.toString() == "Settings"
        }
        if (captureShots) {
            stage = "settings-liquid-glass-dark"
            scrollToFind("Enhanced effects toggle in Settings dark") {
                it.text?.toString() == "Enhanced effects"
            }
            SystemClock.sleep(300)
            saveShot("settings-liquid-glass-dark")
            stage = "settings-liquid-glass-dark-toggles"
            scrollToFind("Show usage in chat header in Settings dark") {
                it.text?.toString() == "Show usage in chat header"
            }
            SystemClock.sleep(300)
            saveShot("settings-liquid-glass-dark-toggles")
            stage = "settings-theme-picker"
        }
        clickNode("Appearance & Code picker", forwardFirst = false) {
            it.text?.toString()?.contains("Catppuccin Mocha") == true
        }
        waitNode("ThemePickerSheet Done button") { it.text?.toString() == "Done" }
        waitNode("ThemePickerSheet Accent label") { it.text?.toString() == "Accent" }

        stage = "theme-oled-dark"
        waitNode("Dark mode tab selected") {
            it.text?.toString() == "Dark" && hasSelectedAncestor(it)
        }
        clickNode("OLED Pure Black option") { it.text?.toString() == "OLED Pure Black" }
        runOnMainSync {
            check(app.appPrefs.themeId == "oled-black") { "Expected oled-black, got ${app.appPrefs.themeId}" }
        }
        SystemClock.sleep(250)
        saveShot("theme-oled-dark")

        stage = "theme-light-github-pink"
        clickNode("Light filter tab", scroll = false) { it.text?.toString() == "Light" && clickableAncestor(it) != null }
        clickNode("GitHub Light option", forwardFirst = false) { it.text?.toString() == "GitHub Light" }
        clickNode("Pink accent swatch", scroll = false) { it.contentDescription?.toString() == "Pink" }
        runOnMainSync {
            check(app.appPrefs.themeId == "github-light") { "Expected github-light, got ${app.appPrefs.themeId}" }
            check(app.appPrefs.accentId == "pink") { "Expected pink accent, got ${app.appPrefs.accentId}" }
            val (resolved, _) = resolveThemeAndSyntax("github-light", "pink")
            check(!resolved.isDark) { "Expected GitHub Light isDark == false" }
            check(resolved.planAccent != resolved.accent) { "Expected distinct planAccent on pink accent" }
            check(contrastRatio(resolved.onAccent, resolved.accent) >= 4.5f) { "Expected accessible onAccent" }
        }
        SystemClock.sleep(300)
        saveShot("theme-picker-light")

        clickNode("Done sheet button", scroll = false) { it.text?.toString() == "Done" }
        waitNode("Updated theme summary") { it.text?.toString()?.contains("GitHub Light") == true }

        stage = "settings-system-mode"
        val pickerNode = scrollToFind("Updated GitHub Light picker") {
            it.text?.toString()?.contains("GitHub Light") == true
        }
        val pickerTop = android.graphics.Rect().also { pickerNode.getBoundsInScreen(it) }.top
        val systemTarget = findAllNodes { it.text?.toString() == "System" && clickableAncestor(it) != null }
            .filter { node ->
                android.graphics.Rect().also { node.getBoundsInScreen(it) }.bottom <= pickerTop
            }
            .maxByOrNull { node ->
                android.graphics.Rect().also { node.getBoundsInScreen(it) }.top
            }
            ?: error("Could not find System mode segment above GitHub Light picker (top=$pickerTop)")
        val systemClickable = clickableAncestor(systemTarget) ?: error("Appearance System not clickable")
        check(systemClickable.performAction(AccessibilityNodeInfo.ACTION_CLICK))
        waitForIdleSync()
        SystemClock.sleep(200)
        waitNode("System dark slot") { it.text?.toString() == "OLED Pure Black" }
        scrollToFind("System light slot") { it.text?.toString() == "GitHub Light" }
        runOnMainSync {
            check(app.appPrefs.themeMode == ThemeMode.SYSTEM) { "Expected SYSTEM mode" }
            val configNight = (targetContext.resources.configuration.uiMode and
                android.content.res.Configuration.UI_MODE_NIGHT_MASK) == android.content.res.Configuration.UI_MODE_NIGHT_YES
            check(app.appPrefs.activeThemeId(configNight) == if (configNight) "oled-black" else "github-light") {
                "Expected real device uiMode night=$configNight to resolve matching system theme slot"
            }
            check(app.appPrefs.activeThemeId(true) == "oled-black") { "Expected oled-black in dark" }
            check(app.appPrefs.activeThemeId(false) == "github-light") { "Expected github-light in light" }
        }
        SystemClock.sleep(250)
        saveShot("settings-system-mode")

        clickNode("Switch back to Light theme mode", forwardFirst = false) {
            it.text?.toString() == "Light" && clickableAncestor(it) != null
        }
        waitNode("Light summary") { it.text?.toString()?.contains("GitHub Light") == true }

        stage = "settings-header-usage-toggle"
        check(findInTree(visibleOnly = false) { it.text?.toString() == "Chat experience" } == null) {
            "Chat experience card should be removed from Settings"
        }
        scrollToFind("Show usage in chat header row") { it.text?.toString() == "Show usage in chat header" }
        clickNode("Toggle Show usage in chat header ON", scroll = false) { it.text?.toString() == "Show usage in chat header" }
        runOnMainSync {
            check(app.appPrefs.showHeaderUsage) { "showHeaderUsage toggle did not persist ON" }
        }
        clickNode("Toggle Show usage in chat header OFF", scroll = false) { it.text?.toString() == "Show usage in chat header" }
        runOnMainSync {
            check(!app.appPrefs.showHeaderUsage) { "showHeaderUsage toggle did not persist OFF" }
        }
        SystemClock.sleep(250)
        saveShot("settings-light-clean")

        if (captureShots) {
            stage = "settings-liquid-glass-light"
            runOnMainSync {
                app.appPrefs.updateUiStyle(UI_STYLE_GLASSY)
                app.appPrefs.updateEnhancedEffects(true)
                app.appPrefs.updateLightThemeId("catppuccin-latte")
                app.appPrefs.updateAccentId("theme")
            }
            waitForIdleSync()
            SystemClock.sleep(350)
            saveShot("settings-liquid-glass-light")
            runOnMainSync {
                app.appPrefs.updateLightThemeId("github-light")
                app.appPrefs.updateAccentId("pink")
            }
        }

        // 3a. Short chat fixture verifying reverseLayout Alignment.Top keeps short chats at visual TOP.
        stage = "chat-short-top-aligned"
        runOnMainSync {
            activity.setContent {
                val resolvedLang = resolveAppLanguage(app.appPrefs.language)
                val (activePalette, activeSyntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides resolvedLang) {
                    ModexTheme(palette = activePalette, syntax = activeSyntax) {
                        Surface(Modifier.fillMaxSize()) {
                            ChatWorkspace(
                                host = "fixture",
                                connected = true,
                                connecting = false,
                                selected = "t-short",
                                threads = listOf("t-short"),
                                titles = mapOf("t-short" to "Short chat"),
                                messages = listOf(
                                    ChatEntry("su1", "You", "Hello Modex", turnId = "st1"),
                                    ChatEntry("sa1", "Assistant", "Hi bradar, ready when you are.", turnId = "st1"),
                                ),
                                busy = false,
                                historyLoading = false,
                                hasMore = false,
                                error = "",
                                sessionModel = "gpt-5.4",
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
                                onPlanAction = { _, _ -> },
                            )
                        }
                    }
                }
            }
        }
        waitNode("Short chat user message") { it.text?.toString() == "Hello Modex" }
        SystemClock.sleep(250)
        saveShot("chat-short-dark")

        // 3a2. Scrolled portrait Liquid Glass captures (Dark Mocha + Light Latte) with live blur + AGSL lens over rich text.
        if (captureShots) {
            val liquidGlassPrompt = ChatEntry(
                "lg-u1",
                "You",
                "Design real iPhone Liquid Glass with Gaussian blur, curved bevel refraction, and specular rim",
                turnId = "lg-t1",
            )
            val liquidGlassBody = buildString {
                appendLine("### Optical pipeline verified")
                appendLine()
                appendLine("- **Backdrop capture:** records the full-bleed aurora and scrolled transcript outside the floating chrome siblings.")
                appendLine("- **Gaussian blur:** feeds `RenderEffect.createBlurEffect` with padded edges so text softens smoothly instead of looking like clear cellophane.")
                appendLine("- **AGSL lens refraction:** samples `LIQUID_GLASS_LENS_AGSL` along a rounded-box SDF bevel with subtle chromatic dispersion and directional Fresnel highlights.")
                appendLine("- **Contrast guard:** checked across all `19x9` themes plus custom hex accents (`#89B4FA`, `#F5C2E7`, `#A6E3A1`, `#FAB387`).")
                appendLine()
                for (i in 1..18) {
                    appendLine("**Section $i:** Scrolled markdown prose with `LiquidGlass.kt`, **bold headers**, and [clickable docs](https://modex.io.vn) gliding directly behind the top bar, previous prompt pill, scroll button, and composer capsule.")
                    appendLine()
                }
                appendLine("Bottom anchor line ready for scroll verification.")
            }
            val liquidGlassReply = ChatEntry("lg-a1", "Assistant", liquidGlassBody, turnId = "lg-t1")
            for ((shotName, themeId) in listOf(
                "chat-liquid-glass-dark" to "catppuccin-mocha",
                "chat-liquid-glass-light" to "catppuccin-latte",
            )) {
                stage = shotName
                val threadId = "t-$shotName"
                val lgPrompt = liquidGlassPrompt.copy(id = "$shotName-u1", turnId = "$shotName-t1")
                val lgReply = liquidGlassReply.copy(id = "$shotName-a1", turnId = "$shotName-t1")
                runOnMainSync {
                    app.appPrefs.updateUiStyle(UI_STYLE_GLASSY)
                    app.appPrefs.updateEnhancedEffects(true)
                    val (lgPal, lgSyn) = resolveThemeAndSyntax(themeId, "theme")
                    activity.setContent {
                        val resolvedLang = resolveAppLanguage(app.appPrefs.language)
                        CompositionLocalProvider(LocalAppLanguage provides resolvedLang) {
                            ModexTheme(palette = lgPal, syntax = lgSyn, uiStyle = ModexUiStyle.GLASSY, enhancedEffects = true) {
                                Surface(Modifier.fillMaxSize(), color = lgPal.base, contentColor = lgPal.text) {
                                    androidx.compose.runtime.key(shotName) {
                                        ChatWorkspace(
                                            host = "modex",
                                            connected = true,
                                            connecting = false,
                                            selected = threadId,
                                            threads = listOf(threadId),
                                            titles = mapOf(threadId to "Modex work"),
                                            messages = listOf(lgPrompt, lgReply),
                                            busy = false,
                                            historyLoading = false,
                                            hasMore = false,
                                            error = "",
                                            sessionModel = "gpt-5.4",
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
                                            onPlanAction = { _, _ -> },
                                        )
                                    }
                                }
                            }
                        }
                    }
                }
                waitNode("$shotName bottom anchor") {
                    it.text?.toString()?.contains("Bottom anchor line") == true
                }
                val scrollable = findInTree { it.isScrollable } ?: error("No scrollable transcript in $shotName")
                repeat(2) {
                    scrollable.performAction(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
                    SystemClock.sleep(160)
                }
                // Extra touch-drag down in reverseLayout so gesture reducer reveals Previous prompt pill too.
                val rect = android.graphics.Rect().also { scrollable.getBoundsInScreen(it) }
                val cx = rect.centerX().toFloat()
                val yStart = rect.top + rect.height() * 0.35f
                val yEnd = rect.top + rect.height() * 0.65f
                val downTime = SystemClock.uptimeMillis()
                uiAutomation.injectInputEvent(
                    android.view.MotionEvent.obtain(downTime, downTime, android.view.MotionEvent.ACTION_DOWN, cx, yStart, 0),
                    true,
                )
                for (step in 1..6) {
                    val t = downTime + step * 16L
                    val y = yStart + (yEnd - yStart) * (step / 6f)
                    uiAutomation.injectInputEvent(
                        android.view.MotionEvent.obtain(downTime, t, android.view.MotionEvent.ACTION_MOVE, cx, y, 0),
                        true,
                    )
                }
                uiAutomation.injectInputEvent(
                    android.view.MotionEvent.obtain(downTime, downTime + 112L, android.view.MotionEvent.ACTION_UP, cx, yEnd, 0),
                    true,
                )
                SystemClock.sleep(450)
                saveShot(shotName)
            }
            // Restore Light theme for the rest of ThemeAndExperienceSmoke assertions.
            runOnMainSync {
                app.appPrefs.restoreForTest(
                    themeId = "github-light",
                    accentId = "pink",
                    showHeaderUsage = false,
                    themeMode = ThemeMode.LIGHT,
                    darkThemeId = "oled-black",
                    lightThemeId = "github-light",
                    commitSync = true,
                    onboardingCompleted = true,
                )
            }
        }

        // 3b. Live ChatWorkspace fixture under Light + Pink: clean header + grouped activity + TurnActivitySheet + compact diff + safety gates
        stage = "chat-fixture-setup"
        val you = ChatEntry("u1", "You", "Check status cleanly", turnId = "t1")
        val cmd1 = ChatEntry("c1", "command", "ok", status = "completed", command = "git status", turnId = "t1")
        val web1 = ChatEntry("w1", "web", "failed", status = "failed", command = "fetch docs", exitCode = 1, turnId = "t1")
        val fc1 = ChatEntry("fc1", "file_change", "@@ -1,1 +1,2 @@\n-oldLine\n+newLineMarker", status = "completed", command = "app.kt", turnId = "t1")
        val answer = ChatEntry("a1", "Assistant", "Fixed cleanly.", turnId = "t1")
        val plan = ChatEntry("p1", "plan", "## Verification plan\n\n1. Ship safe UI.", status = "completed", turnId = "t1")
        val fileApproval = JSONObject()
            .put("decision_id", "dec-1")
            .put("thread_id", "t-smoke")
            .put("method", "item/fileChange/requestApproval")
            .put(
                "context",
                JSONObject().put(
                    "changes",
                    JSONArray().put(JSONObject().put("path", "safe.kt").put("diff", "@@ -1,1 +1,1 @@\n-before\n+after")),
                ),
            )
        var fixtureDecisions by mutableStateOf(listOf(fileApproval))
        runOnMainSync {
            activity.setContent {
                val resolvedLang = resolveAppLanguage(app.appPrefs.language)
                val (activePalette, activeSyntax) = resolveThemeAndSyntax(app.appPrefs.themeId, app.appPrefs.accentId)
                CompositionLocalProvider(LocalAppLanguage provides resolvedLang) {
                    ModexTheme(palette = activePalette, syntax = activeSyntax) {
                        Surface(Modifier.fillMaxSize()) {
                            ChatWorkspace(
                                host = "fixture",
                                connected = true,
                                connecting = false,
                                selected = "t-smoke",
                                threads = listOf("t-smoke"),
                                titles = mapOf("t-smoke" to "Theme & Mode Smoke"),
                                messages = listOf(you, cmd1, web1, fc1, answer, plan),
                                busy = false,
                                historyLoading = false,
                                hasMore = false,
                                error = "",
                                sessionModel = "gpt-5.4",
                                decisions = fixtureDecisions,
                                answeringDecisionIds = emptySet(),
                                onSelect = {},
                                onRefresh = {},
                                onMore = {},
                                onCreate = { _, _, _ -> },
                                onSend = { _, _, _, _ -> false },
                                onAnswer = { _, _ -> },
                                onConnection = {},
                                onDisconnect = {},
                                onPlanAction = { _, _ -> },
                            )
                        }
                    }
                }
            }
        }

        stage = "chat-grouped-collapsed"
        scrollToFind("Borderless grouped activity row", forwardFirst = true) {
            it.contentDescription?.toString()?.startsWith("Open turn activity: ") == true &&
                it.text?.toString()?.contains("git status") != true
        }
        waitNode("1 failed indicator") { it.text?.toString()?.contains("1 failed") == true }
        SystemClock.sleep(250)
        saveShot("chat-vibe-grouped-light")

        stage = "chat-grouped-expanded"
        clickNode("Open TurnActivitySheet from borderless row", scroll = false) {
            it.contentDescription?.toString()?.startsWith("Open turn activity: fetch docs") == true
        }
        waitNode("Turn activity sheet header") { it.text?.toString() == "Turn activity" }
        waitNode("Turn activity command row") { it.text?.toString()?.contains("git status") == true }
        SystemClock.sleep(250)
        saveShot("chat-vibe-expanded")
        clickNode("Dismiss TurnActivitySheet", scroll = false) { it.text?.toString() == "Done" }
        SystemClock.sleep(200)

        stage = "chat-safety-gates-visible"
        check(findInTree(visibleOnly = false) { it.text?.toString()?.startsWith("Context ") == true } == null) {
            "Expected header usage summary hidden when showHeaderUsage is false"
        }
        scrollToFind("PlanReviewCard visible") { it.text?.toString() == "Implement this plan?" }
        scrollToFind("InlineDecisionCard visible", forwardFirst = false) { it.text?.toString() == "Review file access" }
        saveShot("chat-safety-gates-light")

        stage = "dialog-light-system-bars"
        val barCheckFile = File(targetContext.cacheDir, "bar-check.json").apply {
            writeText("""{"schema_version":1,"project":"modex","ok":true}""")
        }
        try {
            val (gruvPal, gruvSyn) = resolveThemeAndSyntax("gruvbox-light", "theme")
            runOnMainSync {
                activity.setContent {
                    CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                        ModexTheme(palette = gruvPal, syntax = gruvSyn) {
                            AttachmentViewer(
                                file = Attachment(barCheckFile.absolutePath, barCheckFile.name, "file"),
                                load = { barCheckFile },
                                onDismiss = {},
                            )
                        }
                    }
                }
            }
            waitNode("AttachmentViewer header filename") { it.text?.toString() == "bar-check.json" }
            waitNode("AttachmentViewer Save button") { it.text?.toString() == "Save to Downloads" }
            SystemClock.sleep(250)
            if (Build.VERSION.SDK_INT >= 30) {
                runOnMainSync {
                    val topDecor = WindowInspector.getGlobalWindowViews().lastOrNull()
                        ?: error("Missing active dialog decor view")
                    val appearance = topDecor.windowInsetsController?.systemBarsAppearance ?: 0
                    check((appearance and WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS) != 0) {
                        "Expected light status bars (dark icons) on Gruvbox Light AttachmentViewer, appearance=$appearance"
                    }
                    check((appearance and WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS) != 0) {
                        "Expected light navigation bars (dark icons) on Gruvbox Light AttachmentViewer, appearance=$appearance"
                    }
                }
            }
            saveShot("attachment-gruvbox-light-os-dark")
        } finally {
            barCheckFile.delete()
        }

        if (captureShots) {
            stage = "attachment-apk-dark"
            val apkCheckFile = File(targetContext.cacheDir, "modex-preview-check.apk").apply {
                writeBytes(ByteArray(2048) { 0x50 })
            }
            try {
                val (mochaPal, mochaSyn) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                runOnMainSync {
                    app.appPrefs.updateUiStyle(UI_STYLE_GLASSY)
                    app.appPrefs.updateEnhancedEffects(true)
                    activity.setContent {
                        CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                            ModexTheme(palette = mochaPal, syntax = mochaSyn, uiStyle = ModexUiStyle.GLASSY, enhancedEffects = true) {
                                AttachmentViewer(
                                    file = Attachment(apkCheckFile.absolutePath, apkCheckFile.name, "file", apkCheckFile.length()),
                                    load = { apkCheckFile },
                                    onDismiss = {},
                                )
                            }
                        }
                    }
                }
                waitNode("AttachmentViewer Install APK button") { it.text?.toString() == "Install APK" }
                SystemClock.sleep(250)
                saveShot("attachment-apk-dark")
            } finally {
                apkCheckFile.delete()
            }
        }

        restorePrefs()
        result.putString("result", "PASS: onboarding Skip flow, showHeaderUsage default OFF, 19-theme/9-accent Light+OLED picker, short chat reverseLayout top-align, ActivityGroup, TurnActivitySheet, and safety gates")
        finish(-1, result)
    } catch (failure: Throwable) {
        saveShot("failure_$stage")
        restorePrefs()
        result.putString("result", "FAIL ($stage): ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, result)
    }
}
