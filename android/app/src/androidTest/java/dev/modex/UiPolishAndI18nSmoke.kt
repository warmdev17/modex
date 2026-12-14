package dev.modex

import android.app.Activity
import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.graphics.Rect
import android.os.Bundle
import android.os.SystemClock
import android.view.InputDevice
import android.view.MotionEvent
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import java.io.File

internal fun Instrumentation.uiPolishAndI18nSmoke(args: Bundle = Bundle()) {
    val result = Bundle()
    val captureShots = args.getString("capture_screenshots") == "true"
    var stage = "setup"
    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = File(targetContext.cacheDir, "ui-polish-shots").apply { mkdirs() }
        uiAutomation.takeScreenshot()?.let { bmp ->
            File(dir, "$name.png").outputStream().use { out ->
                bmp.compress(Bitmap.CompressFormat.PNG, 100, out)
            }
            bmp.recycle()
        }
    }

    fun findNode(match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
        fun search(root: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
            if (root == null) return null
            if (root.isVisibleToUser && match(root)) return root
            for (i in 0 until root.childCount) {
                search(root.getChild(i))?.let { return it }
            }
            return null
        }
        uiAutomation.serviceInfo = uiAutomation.serviceInfo
        search(uiAutomation.rootInActiveWindow)?.let { return it }
        for (window in uiAutomation.windows.reversed()) {
            search(window.root)?.let { return it }
        }
        return null
    }

    fun waitNode(desc: String, timeoutMs: Long = 8_000L, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo {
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

    fun clickTextOrDesc(label: String) {
        val node = waitNode(label) { n ->
            (n.text?.toString() == label || n.contentDescription?.toString() == label) &&
                findClickableAncestor(n) != null
        }
        val target = findClickableAncestor(node)
        require(target != null && target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
            "Cannot click $label at stage=$stage"
        }
    }

    val app = targetContext.applicationContext as ModexApplication
    val originalLang = app.appPrefs.language
    val origThemeId = app.appPrefs.themeId
    val origThemeMode = app.appPrefs.themeMode
    val origDarkThemeId = app.appPrefs.darkThemeId
    val origLightThemeId = app.appPrefs.lightThemeId
    val origAccentId = app.appPrefs.accentId
    val origAgentLogMode = app.appPrefs.agentLogMode
    val origDiffDisplayMode = app.appPrefs.diffDisplayMode
    val origOnboardingCompleted = app.appPrefs.onboardingCompleted
    fun restorePrefs() {
        runCatching {
            runOnMainSync {
                app.appPrefs.updateLanguage(originalLang)
                app.appPrefs.restoreForTest(
                    themeId = origThemeId,
                    accentId = origAccentId,
                    agentLogMode = origAgentLogMode,
                    diffDisplayMode = origDiffDisplayMode,
                    onboardingCompleted = origOnboardingCompleted,
                    themeMode = origThemeMode,
                    darkThemeId = origDarkThemeId,
                    lightThemeId = origLightThemeId,
                    commitSync = true,
                )
                app.updateForegroundPresence(resumed = false, hostId = "", threadId = "")
            }
        }
        targetContext.getSharedPreferences("modex-app-prefs", android.content.Context.MODE_PRIVATE)
            .edit()
            .putString("language", originalLang.code)
            .commit()
    }
    fun findSettingsScroller(): AccessibilityNodeInfo? = findNode {
        it.isScrollable && it.actionList.any { a ->
            a.id == AccessibilityNodeInfo.ACTION_SCROLL_FORWARD || a.id == AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD
        }
    }
    fun scrollToNode(desc: String, forwardFirst: Boolean = true, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo {
        findNode(match)?.let { return it }
        val dirs = if (forwardFirst) {
            listOf(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD, AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD)
        } else {
            listOf(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD, AccessibilityNodeInfo.ACTION_SCROLL_FORWARD)
        }
        for (dir in dirs) {
            repeat(6) {
                val scroller = findSettingsScroller() ?: return@repeat
                if (!scroller.performAction(dir)) return@repeat
                waitForIdleSync()
                SystemClock.sleep(200)
                findNode(match)?.let { return it }
            }
        }
        return waitNode(desc, match = match)
    }
    try {
        val activity = startActivitySync(
            Intent(targetContext, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK),
        ) as MainActivity

        val mode = mutableStateOf("settings")
        val target4173 = PreviewTarget(
            id = "prev_4173",
            url = "http://127.0.0.1:4173",
            host = "127.0.0.1",
            port = 4173,
            label = "python3 · :4173",
            source = "detected",
            listening = true,
            workspaceMatch = true,
            process = "python3",
        )
        val activeTunnel = mutableStateOf<PreviewTunnel?>(PreviewTunnel(target4173, 4173))
        val dismissedPorts = mutableStateOf(emptySet<Int>())
        val selectedThread = mutableStateOf("thr-codex")
        val jumpedThread = mutableStateOf("")

        val showcaseModels = listOf(
            ModelOption("google/gemini-2.5-pro", "Gemini 2.5 Pro", "medium", emptyList()),
            ModelOption("anthropic/claude-sonnet-4-6", "Claude Sonnet 4.6", "medium", emptyList()),
            ModelOption("openai/gpt-5.4", "GPT-5.4", "medium", emptyList()),
            ModelOption("deepseek/deepseek-r1", "DeepSeek R1", "medium", emptyList()),
            ModelOption("qwen/qwen3-coder", "Qwen3 Coder", "medium", emptyList()),
            ModelOption("moonshotai/kimi-k2", "Kimi K2", "medium", emptyList()),
            ModelOption("z-ai/glm-5", "GLM-5", "medium", emptyList()),
            ModelOption("meta-llama/llama-4-maverick", "Llama 4 Maverick", "medium", emptyList()),
            ModelOption("mistral/devstral-medium", "Devstral Medium", "medium", emptyList()),
        )

        runOnMainSync {
            app.appPrefs.updateLanguage(AppLanguage.EN)
            activity.setContent {
                val resolvedLang = resolveAppLanguage(app.appPrefs.language)
                CompositionLocalProvider(LocalAppLanguage provides resolvedLang) {
                    ModexTheme {
                        Surface(Modifier.fillMaxSize()) {
                            Box(Modifier.fillMaxSize()) {
                                when (mode.value) {
                                    "settings" -> SettingsOverlayScreen(
                                        notificationAllowed = true,
                                        notificationEnabled = true,
                                        notificationRequested = true,
                                        onRequestNotificationPermission = {},
                                        onOpenNotificationSettings = {},
                                        onBack = {},
                                    )
                                    "workspace" -> ChatWorkspace(
                                        host = "dev-workstation",
                                        connected = true,
                                        connecting = false,
                                        selected = selectedThread.value,
                                        threads = listOf("thr-codex", "thr-opencode", "thr-claude", "thr-agy"),
                                        titles = mapOf(
                                            "thr-codex" to "Fix preview filter & model cache",
                                            "thr-opencode" to "Audit relay websocket frames",
                                            "thr-claude" to "Polish Vietnamese UI strings",
                                            "thr-agy" to "Verify notifications on Android",
                                        ),
                                        messages = listOf(
                                            ChatEntry(id = "m1", role = "You", text = "Kiểm tra giao diện tiếng Việt và thông báo"),
                                            ChatEntry(id = "m2", role = "Assistant", text = "Đã sẵn sàng."),
                                        ),
                                        busy = false,
                                        historyLoading = false,
                                        hasMore = false,
                                        error = "",
                                        sessionModel = "google/gemini-2.5-pro",
                                        decisions = emptyList(),
                                        answeringDecisionIds = emptySet(),
                                        onSelect = { selectedThread.value = it },
                                        onRefresh = {},
                                        onMore = {},
                                        onCreate = { _, _, _ -> },
                                        onSend = { _, _, _, _ -> false },
                                        onAnswer = { _, _ -> },
                                        onConnection = {},
                                        onDisconnect = {},
                                        onAppSettings = { mode.value = "settings" },
                                        sessionAgent = CODEX_AGENT,
                                        threadAgents = mapOf(
                                            "thr-codex" to CODEX_AGENT,
                                            "thr-opencode" to OPENCODE_AGENT,
                                            "thr-claude" to CLAUDE_AGENT,
                                            "thr-agy" to ANTIGRAVITY_AGENT,
                                        ),
                                        chatAgents = listOf(
                                            ChatAgent(CODEX_AGENT, "Codex", true),
                                            ChatAgent(OPENCODE_AGENT, "OpenCode", true),
                                            ChatAgent(CLAUDE_AGENT, "Claude Code", true),
                                            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", true),
                                        ),
                                        models = showcaseModels,
                                        backendCapabilities = BackendCapabilities.LegacyCodex.copy(
                                            runtimeRouting = true,
                                            previewTunnel = true,
                                            checkpoints = true,
                                        ),
                                        sessionCapabilities = BackendCapabilities.LegacyCodex.copy(
                                            runtimeRouting = true,
                                            previewTunnel = true,
                                            checkpoints = true,
                                        ),
                                        previewBindings = PreviewWorkspaceBindings(
                                            targets = listOf(target4173),
                                            activeTunnel = activeTunnel.value,
                                            dismissedPorts = dismissedPorts.value,
                                            onCloseTunnel = {
                                                dismissedPorts.value = dismissPortOnTunnelClose(
                                                    dismissedPorts.value,
                                                    activeTunnel.value,
                                                    dismissPort = true,
                                                )
                                                activeTunnel.value = null
                                            },
                                        ),
                                    )
                                }
                                InAppNotificationOverlay(
                                    banner = app.notifier.activeInAppBanner,
                                    onOpen = { item ->
                                        app.notifier.dismissInAppBanner(item.id)
                                        if (!item.isTest && item.threadId.isNotBlank()) {
                                            jumpedThread.value = item.threadId
                                            selectedThread.value = item.threadId
                                        }
                                    },
                                    onDismiss = app.notifier::dismissInAppBanner,
                                    modifier = Modifier.align(Alignment.TopCenter),
                                )
                            }
                        }
                    }
                }
            }
        }

        // 1. Verify English Settings -> live switch to Vietnamese -> trigger In-App Banner!
        stage = "settings-en"
        waitNode("Language card in English") { it.text?.toString() == "Language" }
        scrollToNode("Test in-app button in English") { it.text?.toString() == "Test in-app" }

        stage = "switch-to-vi"
        scrollToNode("Tiếng Việt option", forwardFirst = false) { it.text?.toString() == "Tiếng Việt" }
        clickTextOrDesc("Tiếng Việt")
        waitNode("Language card in Vietnamese") { it.text?.toString() == "Ngôn ngữ" }
        scrollToNode("Notifications card in Vietnamese") { it.text?.toString() == "Thông báo" }
        scrollToNode("Test in-app button in Vietnamese") { it.text?.toString() == "Thử trong app" }

        stage = "trigger-in-app-banner"
        clickTextOrDesc("Thử trong app")
        waitNode("In-app notification banner") {
            it.contentDescription?.toString() == "In-app notification banner" ||
                it.text?.toString()?.contains("Claude Code đã chạy xong") == true
        }
        SystemClock.sleep(450)
        saveShot("settings_vi_with_banner")
        clickTextOrDesc("Đóng thông báo")
        SystemClock.sleep(300)
        require(findNode { it.contentDescription?.toString() == "In-app notification banner" } == null) {
            "Expected in-app banner to dismiss cleanly"
        }

        // 1b. Verify REAL touchscreen drag-scrolling works inside SettingsOverlayScreen!
        stage = "settings-touch-scroll"
        val settingsRoot = waitNode("App settings screen") { it.contentDescription?.toString() == "App settings screen" }
        val r = Rect().also { settingsRoot.getBoundsInScreen(it) }
        val cx = r.exactCenterX()
        val startY = r.top + r.height() * 0.78f
        val endY = r.top + r.height() * 0.20f
        repeat(4) {
            if (findNode { n -> n.text?.toString() == "Quyền riêng tư" } != null) return@repeat
            val downAt = SystemClock.uptimeMillis()
            uiAutomation.injectInputEvent(
                MotionEvent.obtain(downAt, downAt, MotionEvent.ACTION_DOWN, cx, startY, 0).apply { source = InputDevice.SOURCE_TOUCHSCREEN },
                true,
            )
            for (step in 1..10) {
                val t = downAt + step * 18L
                val y = startY + (endY - startY) * (step / 10f)
                uiAutomation.injectInputEvent(
                    MotionEvent.obtain(downAt, t, MotionEvent.ACTION_MOVE, cx, y, 0).apply { source = InputDevice.SOURCE_TOUCHSCREEN },
                    true,
                )
                SystemClock.sleep(16)
            }
            val upAt = downAt + 200L
            uiAutomation.injectInputEvent(
                MotionEvent.obtain(downAt, upAt, MotionEvent.ACTION_UP, cx, endY, 0).apply { source = InputDevice.SOURCE_TOUCHSCREEN },
                true,
            )
            waitForIdleSync()
            SystemClock.sleep(180)
        }
        waitNode("Privacy card revealed after touch scroll") { it.text?.toString() == "Quyền riêng tư" }
        SystemClock.sleep(250)
        saveShot("settings_vi_scrolled_bottom")

        // 2. Switch to Workspace in Vietnamese: verify 1-tap Preview X close (zero second tap!) + In-app jump!
        stage = "workspace-preview-1-tap-close"
        runOnMainSync { mode.value = "workspace" }
        waitNode("Active preview bar in Vietnamese") {
            it.contentDescription?.toString() == "Thanh bản xem trước đang chạy" ||
                it.text?.toString()?.contains("python3 · :4173") == true
        }
        clickTextOrDesc("Dừng đường hầm xem trước")
        SystemClock.sleep(350)
        require(findNode { it.contentDescription?.toString() == "Thanh bản xem trước đang chạy" } == null) {
            "Expected Active preview bar to close on first X tap"
        }
        require(findNode { it.contentDescription?.toString() == "Thẻ bản xem trước sẵn sàng" } == null) {
            "Expected Live preview ready card NOT to reappear after closing active preview tunnel"
        }

        // 3. Trigger real cross-session in-app notification while on thr-codex -> tap banner surface -> jumps to thr-claude!
        stage = "cross-session-in-app-jump"
        runOnMainSync {
            app.updateForegroundPresence(resumed = true, hostId = "prof-smoke", threadId = "thr-codex")
            app.notifier.onLocalTurnCompleted(
                profileId = "prof-smoke",
                hostKey = "prof-smoke",
                hostName = "dev-workstation",
                params = org.json.JSONObject("""{"threadId":"thr-claude","agent":"claude","turn":{"id":"t-smoke-1","status":"completed"}}"""),
                agent = CLAUDE_AGENT,
                title = "Polish Vietnamese UI strings",
            )
        }
        waitNode("Cross-session banner in Vietnamese") {
            it.text?.toString()?.contains("Claude Code đã chạy xong") == true
        }
        SystemClock.sleep(400)
        saveShot("workspace_vi_cross_session_banner")
        require(findNode { it.text?.toString() == "Xem" || it.text?.toString() == "Open" } == null) {
            "Expected no Open/Xem button on in-app notification banner"
        }
        clickTextOrDesc("Claude Code đã chạy xong")
        SystemClock.sleep(350)
        require(jumpedThread.value == "thr-claude") {
            "Expected tapping Xem on in-app banner to jump to thr-claude, got '${jumpedThread.value}'"
        }

        // 4. Open Sessions sidebar (selected Codex & OpenCode icons stay crisp white!) + Model Picker (all 9 true-color logos!).
        stage = "capture-sessions-and-model-logos"
        runOnMainSync { selectedThread.value = "thr-codex" }
        clickTextOrDesc("Mở danh sách phiên")
        waitNode("Sessions screen") { it.contentDescription?.toString() == "Màn hình phiên trò chuyện" }
        SystemClock.sleep(450)
        saveShot("sessions_vi_agent_icons")
        clickTextOrDesc("Đóng danh sách phiên")
        SystemClock.sleep(350)

        clickTextOrDesc("Menu kết nối")
        waitNode("Model row in Vietnamese") { it.text?.toString() == "Mô hình" }
        clickTextOrDesc("Mô hình")
        waitNode("Model picker button showing Gemini") { it.text?.toString()?.contains("Gemini 2.5 Pro") == true }
        clickTextOrDesc("Gemini 2.5 Pro")
        waitNode("Expanded model menu showing Claude & DeepSeek") { it.text?.toString()?.contains("Claude Sonnet 4.6") == true }
        SystemClock.sleep(450)
        saveShot("model_picker_brand_logos_vi")

        // 5. Verify posted OS notification actions & RemoteInput via NotificationManager.activeNotifications.
        stage = "os-notification-actions-and-remote-input"
        runCatching { uiAutomation.grantRuntimePermission(targetContext.packageName, android.Manifest.permission.POST_NOTIFICATIONS) }
        val nm = targetContext.getSystemService(android.app.NotificationManager::class.java)
        require(app.notifier.sendTestSystemNotification()) { "Expected test OS notification to post" }
        SystemClock.sleep(250)
        val testNotif = nm.activeNotifications.firstOrNull { it.tag == "modex:test:heads_up" }?.notification
        require(testNotif != null && testNotif.actions != null && testNotif.actions.size == 2) {
            "Expected test OS notification to have 2 actions (pill + RemoteInput), got ${testNotif?.actions?.size}"
        }
        require(testNotif.actions[1].remoteInputs?.isNotEmpty() == true) {
            "Expected test OS notification second action to carry RemoteInput"
        }

        runOnMainSync { app.updateForegroundPresence(resumed = false, hostId = "", threadId = "") }
        runOnMainSync {
            app.notifier.onLocalTurnCompleted(
                profileId = "prof-smoke",
                hostKey = "prof-smoke",
                hostName = "arch",
                params = org.json.JSONObject("""{"threadId":"thr-plan","turn":{"id":"t-p","status":"completed"},"notification_context":{"workspace":"/repo","reply_supported":true,"pending_plan":{"turn_id":"t-p","item_id":"p-1"},"preview":"Refactor?"}}"""),
                agent = CODEX_AGENT,
                title = "OS Action Plan",
            )
            app.notifier.onLocalDecisionRequired(
                profileId = "prof-smoke",
                hostKey = "prof-smoke",
                hostName = "arch",
                params = org.json.JSONObject("""{"decision_id":"dec-smoke-q","thread_id":"thr-q","method":"item/tool/requestUserInput","context":{"questions":[{"id":"q1","question":"Which mode?"}]}}"""),
                agent = CLAUDE_AGENT,
                title = "OS Action Question",
            )
            app.notifier.onLocalTurnCompleted(
                profileId = "prof-smoke",
                hostKey = "prof-smoke",
                hostName = "arch",
                params = org.json.JSONObject("""{"threadId":"thr-reply","turn":{"id":"t-r","status":"completed"},"notification_context":{"workspace":"/repo","reply_supported":true,"preview":"Should I deploy?"}}"""),
                agent = CODEX_AGENT,
                title = "OS Action Reply",
            )
        }
        val active = run {
            SystemClock.sleep(250)
            nm.activeNotifications
        }
        val planNotif = active.firstOrNull { it.tag == "modex:turn:prof-smoke:thr-plan" }?.notification
        require(planNotif?.actions?.map { it.title?.toString() } == listOf("Thực thi", "Phiên mới", "Giữ Plan")) {
            "Expected 3 localized plan pills, got ${planNotif?.actions?.map { it.title?.toString() }}"
        }
        val qNotif = active.firstOrNull { it.tag == "modex:dec:prof-smoke:thr-q:dec-smoke-q" }?.notification
        require(qNotif?.actions?.size == 1 && qNotif.actions[0].remoteInputs?.size == 1) {
            "Expected question notification to have 1 RemoteInput action, got ${qNotif?.actions?.size}"
        }
        val replyNotif = active.firstOrNull { it.tag == "modex:turn:prof-smoke:thr-reply" }?.notification
        require(replyNotif?.actions?.size == 1 && replyNotif.actions[0].title?.toString() == "Nhắn tiếp" && replyNotif.actions[0].remoteInputs?.size == 1) {
            "Expected completed turn to have Nhắn tiếp RemoteInput action"
        }

        // Exercise real NotificationActionReceiver paths: test pill tap AND disconnected host failure notice.
        testNotif?.actions?.get(0)?.actionIntent?.send()
        SystemClock.sleep(300)
        val updatedTestNotif = nm.activeNotifications.firstOrNull { it.tag == "modex:test:heads_up" }?.notification
        require(updatedTestNotif?.extras?.getCharSequence(android.app.Notification.EXTRA_TEXT)?.toString()?.contains("Thực thi") == true) {
            "Expected test action tap to update notification status text"
        }
        planNotif?.actions?.get(0)?.actionIntent?.send()
        SystemClock.sleep(350)
        val disconnectedPlanNotif = nm.activeNotifications.firstOrNull { it.tag == "modex:turn:prof-smoke:thr-plan" }?.notification
        require(disconnectedPlanNotif?.extras?.getCharSequence(android.app.Notification.EXTRA_TEXT)?.toString()?.contains("Mất kết nối") == true) {
            "Expected disconnected real host action to show explicit reconnect notice"
        }

        runOnMainSync {
            app.notifier.cancelNotificationTag("modex:test:heads_up", notificationIdForTag("modex:test:heads_up"))
            app.notifier.cancelThreadNotifications("prof-smoke", "thr-plan")
            app.notifier.cancelThreadNotifications("prof-smoke", "thr-q")
            app.notifier.cancelThreadNotifications("prof-smoke", "thr-reply")
        }

        restorePrefs()
        result.putString("status", "ok")
        result.putString("jumped_thread", jumpedThread.value)
        finish(Activity.RESULT_OK, result)
    } catch (failure: Throwable) {
        saveShot("failure_$stage")
        restorePrefs()
        result.putString("status", "failed")
        result.putString("stage", stage)
        result.putString("error", failure.message ?: failure.javaClass.simpleName)
        finish(Activity.RESULT_CANCELED, result)
    }
}
