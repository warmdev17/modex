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
import androidx.compose.material3.Surface
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.unit.Density
import java.io.File

internal fun Instrumentation.workspaceGitSmoke() {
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
        val dir = File(targetContext.filesDir, "git-panel-shots").apply { mkdirs() }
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

    fun waitNode(desc: String, timeoutMs: Long = 6_500L, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo {
        val deadline = SystemClock.uptimeMillis() + timeoutMs
        while (SystemClock.uptimeMillis() < deadline) {
            findNode(match)?.let { return it }
            SystemClock.sleep(100)
        }
        error("Timed out waiting for $desc at stage=$stage")
    }

    fun clickableOf(node: AccessibilityNodeInfo): AccessibilityNodeInfo? {
        var cur: AccessibilityNodeInfo? = node
        while (cur != null && !cur.isClickable) cur = cur.parent
        return cur
    }

    fun tapText(label: String, timeoutMs: Long = 6_500L) {
        val deadline = SystemClock.uptimeMillis() + timeoutMs
        while (SystemClock.uptimeMillis() < deadline) {
            findNode { it.text?.toString() == label || it.contentDescription?.toString() == label }?.let { node ->
                val target = clickableOf(node)
                if (target != null && target.isEnabled) {
                    check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
                        "ACTION_CLICK failed for '$label' at stage=$stage"
                    }
                    waitForIdleSync()
                    SystemClock.sleep(250)
                    return
                }
            }
            SystemClock.sleep(100)
        }
        error("Timed out tapping '$label' at stage=$stage")
    }

    fun findDescendantEditable(node: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
        if (node == null) return null
        if (node.isEditable && node.isVisibleToUser) return node
        for (i in 0 until node.childCount) {
            findDescendantEditable(node.getChild(i))?.let { return it }
        }
        return null
    }

    fun setFieldText(descOrLabel: String, value: String) {
        val deadline = SystemClock.uptimeMillis() + 6_500L
        var field: AccessibilityNodeInfo? = null
        while (SystemClock.uptimeMillis() < deadline && field == null) {
            val anchor = findNode {
                it.contentDescription?.toString() == descOrLabel ||
                    it.hintText?.toString() == descOrLabel ||
                    it.text?.toString() == descOrLabel
            }
            if (anchor != null) {
                var scope: AccessibilityNodeInfo? = anchor
                var found = findDescendantEditable(scope)
                var hops = 0
                while (found == null && scope?.parent != null && hops < 4) {
                    scope = scope.parent
                    found = findDescendantEditable(scope)
                    hops++
                }
                field = found
            }
            if (field == null) SystemClock.sleep(100)
        }
        val target = field ?: error("Timed out waiting for Editable field '$descOrLabel' at stage=$stage")
        val args = Bundle().apply {
            putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, value)
        }
        check(target.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, args)) {
            "ACTION_SET_TEXT failed for '$descOrLabel' at stage=$stage"
        }
        waitForIdleSync()
        SystemClock.sleep(200)
    }

    fun clickDialogButton(dialogTitle: String, buttonLabel: String) {
        fun walk(n: AccessibilityNodeInfo?, match: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            if (n == null) return null
            if (n.isVisibleToUser && match(n)) return n
            for (i in 0 until n.childCount) walk(n.getChild(i), match)?.let { return it }
            return null
        }
        val deadline = SystemClock.uptimeMillis() + 6_500L
        while (SystemClock.uptimeMillis() < deadline) {
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            val roots = uiAutomation.windows.reversed().mapNotNull { it.root } + listOfNotNull(uiAutomation.rootInActiveWindow)
            for (root in roots) {
                if (walk(root) { it.text?.toString() == dialogTitle } != null) {
                    val btn = walk(root) { it.text?.toString() == buttonLabel && clickableOf(it) != null }
                    if (btn != null) {
                        val target = clickableOf(btn)!!
                        check(target.performAction(AccessibilityNodeInfo.ACTION_CLICK)) {
                            "Dialog click failed for '$buttonLabel' under '$dialogTitle'"
                        }
                        waitForIdleSync()
                        SystemClock.sleep(250)
                        return
                    }
                }
            }
            SystemClock.sleep(100)
        }
        error("Timed out clicking dialog button '$buttonLabel' under '$dialogTitle' at stage=$stage")
    }

    val kotlinDiffText = """
        --- a/src/AuthMiddleware.kt
        +++ b/src/AuthMiddleware.kt
        @@ -14,9 +14,12 @@ package dev.modex.auth
         internal class AuthMiddleware(private val verifier: TokenVerifier) {
        -    fun verify(header: String?): Boolean {
        -        if (header.isNullOrBlank()) return false
        -        return verifier.check(header)
        +    fun verify(header: String?, allowGrace: Boolean = false): Boolean {
        +        val token = header?.trim().orEmpty()
        +        if (token.isEmpty()) return false
        +        // Guard against clock skew on mobile reconnects
        +        return verifier.check(token, graceWindow = allowGrace)
             }
         }
    """.trimIndent()

    val sampleStatus = WorkspaceGitStatus(
        isRepo = true,
        repoRoot = "/home/warmdev/Workspace/modex",
        branch = "feat/quick-git-panel",
        headOid = "43cfdae",
        upstream = "origin/feat/quick-git-panel",
        ahead = 2,
        behind = 1,
        stagedFiles = listOf(
            GitFileEntry("internal/gitpanel/status.go", status = "M", staged = true, added = 24, removed = 6),
        ),
        unstagedFiles = listOf(
            GitFileEntry("src/AuthMiddleware.kt", status = "M", staged = false, added = 5, removed = 3),
            GitFileEntry("docs/git-notes.md", status = "?", staged = false, untracked = true, added = 18, removed = 0),
        ),
        totalFiles = 3,
        stashCount = 1,
    )
    val sampleBranches = WorkspaceGitBranchesResult(
        current = "feat/quick-git-panel",
        branches = listOf(
            GitBranchItem(
                name = "feat/quick-git-panel",
                current = true,
                upstream = "origin/feat/quick-git-panel",
                ahead = 2,
                behind = 1,
                commitSha = "43cfdae",
                subject = "feat(host): add zero-token workspace Git engine",
            ),
            GitBranchItem(
                name = "main",
                current = false,
                upstream = "origin/main",
                commitSha = "1dc0fb4",
                subject = "Merge refactor/android-viewmodel-shell (#157)",
            ),
            GitBranchItem(
                name = "fix/reconnect-race",
                current = false,
                behind = 1,
                commitSha = "9a2b1c0",
                subject = "fix(relay): guard cursor reset on wake",
            ),
        ),
    )
    val sampleStashes = WorkspaceGitStashesResult(
        stashes = listOf(
            GitStashItem(ref = "stash@{0}", message = "WIP: diff syntax tokens tweak", createdAt = "5m ago"),
            GitStashItem(ref = "stash@{1}", message = "Before testing clean branch switch", createdAt = "2h ago"),
        ),
    )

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

        val statusState = mutableStateOf<WorkspaceGitStatus?>(sampleStatus)
        val activeDiffState = mutableStateOf<WorkspaceGitDiff?>(null)
        val branchesState = mutableStateOf<WorkspaceGitBranchesResult?>(null)
        val stashesState = mutableStateOf<WorkspaceGitStashesResult?>(null)
        val actionErrorState = mutableStateOf("")
        val actionSuccessState = mutableStateOf("")
        var pushCalled = false
        var dropConfirmedRef = ""
        var createdBranchName = ""

        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            ChatWorkspace(
                                host = "Git Panel fixture",
                                connected = true,
                                connecting = false,
                                selected = "codex-git-1",
                                threads = listOf("codex-git-1"),
                                titles = mapOf("codex-git-1" to "Workspace Git UI"),
                                messages = listOf(ChatEntry(id = "m1", role = "You", text = "Review pending changes in workspace")),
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
                                sessionAgent = CODEX_AGENT,
                                chatAgents = listOf(ChatAgent(CODEX_AGENT, "Codex", true)),
                                backendCapabilities = BackendCapabilities.LegacyCodex.copy(workspaceGit = true),
                                sessionCapabilities = BackendCapabilities.LegacyCodex.copy(workspaceGit = true),
                                git = WorkspaceGitBindings(
                                    status = statusState.value,
                                    activeDiff = activeDiffState.value,
                                    branchesResult = branchesState.value,
                                    stashesResult = stashesState.value,
                                    actionError = actionErrorState.value,
                                    actionSuccess = actionSuccessState.value,
                                    onRefreshStatus = {},
                                    onLoadFileDiff = { path, staged ->
                                        activeDiffState.value = WorkspaceGitDiff(
                                            path = path,
                                            staged = staged,
                                            untracked = path.endsWith(".md"),
                                            diff = kotlinDiffText,
                                            added = 5,
                                            removed = 3,
                                        )
                                    },
                                    onClearActiveDiff = { activeDiffState.value = null },
                                    onRefreshBranches = { branchesState.value = sampleBranches },
                                    onRefreshStashes = { stashesState.value = sampleStashes },
                                    onStageFiles = { paths, _, unstage ->
                                        actionSuccessState.value = if (unstage) "Unstaged changes" else "Staged ${paths.joinToString()}"
                                        activeDiffState.value = null
                                    },
                                    onDiscardFile = { path, _ ->
                                        actionSuccessState.value = "Discarded changes in $path"
                                        activeDiffState.value = null
                                    },
                                    onCheckoutBranch = { branch, create ->
                                        if (create) createdBranchName = branch
                                        actionSuccessState.value = "Switched to branch $branch"
                                    },
                                    onStashAction = { action, _, ref, _, confirm ->
                                        if (action == "drop" && confirm) dropConfirmedRef = ref
                                        actionSuccessState.value = "Updated stash ($action)"
                                    },
                                    onCommitStaged = { _, _ ->
                                        actionSuccessState.value = "Committed 7f8e9a0"
                                    },
                                    onPush = { _ ->
                                        pushCalled = true
                                        actionSuccessState.value = "Pushed feat/quick-git-panel to origin"
                                        statusState.value = statusState.value?.copy(ahead = 0)
                                    },
                                    onClearFeedback = {
                                        actionErrorState.value = ""
                                        actionSuccessState.value = ""
                                    },
                                ),
                            )
                        }
                    }
                }
            }
        }

        stage = "git-changes-dark-en"
        tapText("Connection menu")
        waitNode("Git drawer row") { it.text?.toString() == "Git" }
        waitNode("Git drawer badge") { it.text?.toString() == "feat/quick-git-panel · 3" }
        tapText("Git")
        waitNode("Changes tab") { it.text?.toString() == "Changes (3)" }
        waitNode("Staged header") { it.text?.toString() == "Staged (1)" }
        waitNode("Changes header") { it.text?.toString() == "Changes (2)" }
        waitNode("Kotlin file") { it.text?.toString() == "AuthMiddleware.kt" }
        waitNode("Sign-off row") { it.text?.toString() == "Sign-off (-s)" }
        setFieldText("Commit message", "feat(auth): handle clock skew grace")
        SystemClock.sleep(250)
        saveShot("git-changes-dark-en")

        stage = "git-diff-dark-en"
        tapText("AuthMiddleware.kt")
        waitNode("Copy diff button") { it.text?.toString() == "Copy diff" }
        waitNode("Stage button") { it.text?.toString() == "Stage" }
        waitNode("Discard button") { it.text?.toString() == "Discard" }
        SystemClock.sleep(250)
        saveShot("git-diff-dark-en")

        tapText("Discard")
        waitNode("Discard confirm dialog") { it.text?.toString() == "Discard file changes?" }
        clickDialogButton("Discard file changes?", "Cancel")
        tapText("Done")
        waitNode("Commit button back") { it.text?.toString() == "Commit" }

        stage = "git-push-confirm-en"
        tapText("Push")
        waitNode("Push dialog title") { it.text?.toString() == "Push branch to remote?" }
        SystemClock.sleep(250)
        saveShot("git-push-confirm-en")
        clickDialogButton("Push branch to remote?", "Push")
        waitNode("Push success banner") { it.text?.toString() == "Pushed feat/quick-git-panel to origin" }
        check(pushCalled) { "onPush did not fire after confirming push dialog" }

        stage = "git-branches-dark-en"
        tapText("Branches")
        waitNode("Main branch row") { it.text?.toString() == "main" }
        tapText("New branch…")
        waitNode("New branch title") { it.text?.toString() == "Create & switch branch" }
        setFieldText("Branch name", "bad..name")
        waitNode("Invalid branch helper") { it.text?.toString()?.contains("Invalid branch name") == true }
        val disabledCreate = waitNode("Disabled Create button") { it.text?.toString() == "Create" }
        check(!(clickableOf(disabledCreate)?.isEnabled ?: disabledCreate.isEnabled)) {
            "Create branch button should remain disabled for invalid name"
        }
        setFieldText("Branch name", "feat/syntax-diff")
        val enabledCreate = waitNode("Enabled Create button") { it.text?.toString() == "Create" }
        check(clickableOf(enabledCreate)?.isEnabled ?: enabledCreate.isEnabled) {
            "Create branch button should enable for valid name"
        }
        SystemClock.sleep(250)
        saveShot("git-branches-dark-en")
        clickDialogButton("Create & switch branch", "Create")
        check(createdBranchName == "feat/syntax-diff") { "Expected createdBranchName=feat/syntax-diff, got=$createdBranchName" }

        stage = "git-diff-light-vi-360"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("github-light", "theme")
                val baseDensity = LocalDensity.current
                CompositionLocalProvider(
                    LocalDensity provides Density(baseDensity.density, fontScale = 1.3f),
                    LocalAppLanguage provides ResolvedLanguage.VI,
                ) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            GitFileDiffSheet(
                                targetPath = "src/AuthMiddleware.kt",
                                targetStaged = false,
                                diff = WorkspaceGitDiff(
                                    path = "src/AuthMiddleware.kt",
                                    staged = false,
                                    diff = kotlinDiffText,
                                    added = 5,
                                    removed = 3,
                                ),
                                loading = false,
                                error = "",
                                connected = true,
                                sessionBusy = false,
                                hasPendingDecision = false,
                                mutating = false,
                                status = sampleStatus,
                                onStageFiles = { _, _, _ -> },
                                onDiscardFile = { _, _ -> },
                                onDismiss = {},
                            )
                        }
                    }
                }
            }
        }
        val screenW = activity.resources.displayMetrics.widthPixels
        val viCopy = waitNode("VI copy diff") { it.text?.toString() == "Chép diff" }
        val viDiscard = waitNode("VI discard") { it.text?.toString() == "Hủy sửa" }
        val copyBounds = Rect().also(viCopy::getBoundsInScreen)
        val discardBounds = Rect().also(viDiscard::getBoundsInScreen)
        check(copyBounds.right <= screenW && discardBounds.right <= screenW) {
            "Diff action buttons clipped at VI 1.3x: copy=$copyBounds discard=$discardBounds w=$screenW"
        }
        SystemClock.sleep(250)
        saveShot("git-diff-light-vi-360")

        stage = "git-stashes-busy-vi-360"
        val busyToggle = mutableStateOf(true)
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
                            WorkspaceGitSheet(
                                connected = true,
                                sessionBusy = busyToggle.value,
                                hasPendingDecision = false,
                                git = WorkspaceGitBindings(
                                    status = sampleStatus,
                                    stashesResult = sampleStashes,
                                    onStashAction = { action, _, ref, _, confirm ->
                                        if (action == "drop" && confirm) dropConfirmedRef = ref
                                    },
                                ),
                                onDismiss = {},
                                initialTab = WorkspaceGitTab.STASHES,
                            )
                        }
                    }
                }
            }
        }
        waitNode("Busy read-only banner") { it.text?.toString() == "Chế độ chỉ đọc" }
        waitNode("Stash ref 0") { it.text?.toString() == "stash@{0}" }
        val saveBtnNode = waitNode("VI Save stash disabled") { it.text?.toString() == "Lưu stash…" }
        val dropBtnNode = waitNode("VI Drop stash disabled") { it.text?.toString() == "Xóa" }
        check(!(clickableOf(saveBtnNode)?.isEnabled ?: saveBtnNode.isEnabled)) { "Save stash must be disabled when session busy" }
        check(!(clickableOf(dropBtnNode)?.isEnabled ?: dropBtnNode.isEnabled)) { "Drop stash must be disabled when session busy" }
        val dropBounds = Rect().also(dropBtnNode::getBoundsInScreen)
        check(dropBounds.right <= screenW) { "Stash action row clipped at VI 1.3x: $dropBounds w=$screenW" }
        SystemClock.sleep(250)
        saveShot("git-stashes-busy-vi-360")

        runOnMainSync { busyToggle.value = false }
        waitForIdleSync()
        tapText("Xóa")
        waitNode("Drop confirm dialog") { it.text?.toString() == "Xóa vĩnh viễn stash này?" }
        clickDialogButton("Xóa vĩnh viễn stash này?", "Xóa stash")
        check(dropConfirmedRef == "stash@{0}") { "Expected dropConfirmedRef=stash@{0}, got=$dropConfirmedRef" }

        stage = "cached-status-error-visible"
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            WorkspaceGitSheet(
                                connected = true,
                                sessionBusy = false,
                                hasPendingDecision = false,
                                git = WorkspaceGitBindings(
                                    status = sampleStatus,
                                    statusError = "Host timed out refreshing git/status",
                                ),
                                onDismiss = {},
                            )
                        }
                    }
                }
            }
        }
        waitNode("Cached status error box") { it.text?.toString() == "Host timed out refreshing git/status" }
        waitNode("Cached status still visible") { it.text?.toString() == "AuthMiddleware.kt" }

        stage = "git-orch-quick-dark-en"
        var orchGitOpened = false
        val sampleOrchRun = OrchestratorRun(
            id = "orch_git_panel_1",
            conversationId = "conv_git_panel_1",
            status = OrchestratorRunStatus.COMPLETED,
            workspace = "/home/warmdev/Workspace/modex",
            worktreePath = "/home/warmdev/.local/state/modex/wt/orch_git_panel_1",
            worktreeBranch = "feat/quick-git-panel",
            title = "Refactor Auth & Git",
            goal = "Add zero-token Git controls and syntax-highlighted diffs",
        )
        runOnMainSync {
            activity.setContent {
                val (palette, syntax) = resolveThemeAndSyntax("catppuccin-mocha", "theme")
                CompositionLocalProvider(LocalAppLanguage provides ResolvedLanguage.EN) {
                    ModexTheme(palette = palette, syntax = syntax) {
                        Surface(Modifier.fillMaxSize()) {
                            OrchestratorPane(
                                run = sampleOrchRun,
                                loading = false,
                                actionBusy = false,
                                error = "",
                                connected = true,
                                decisions = emptyList(),
                                answeringDecisionIds = emptySet(),
                                onAnswerDecision = { _, _ -> },
                                onOpenSessions = {},
                                onRefresh = {},
                                onOpenConfig = {},
                                onBackToSourceChat = {},
                                onApproveGate = { _, _ -> },
                                onCancelRun = {},
                                onRetryRun = {},
                                onCleanupWorktree = {},
                                supportsPreview = true,
                                supportsCheckpoints = true,
                                supportsGit = true,
                                previewBadge = "3000",
                                checkpointsCount = 4,
                                gitBadge = "feat/quick-git-panel · 3",
                                onOpenGit = { orchGitOpened = true },
                            )
                        }
                    }
                }
            }
        }
        waitNode("Orch Git quick button") { it.text?.toString() == "Git" }
        waitNode("Orch Git badge") { it.text?.toString() == "feat/quick-git-panel · 3" }
        SystemClock.sleep(250)
        saveShot("git-orch-quick-dark-en")
        tapText("Git")
        check(orchGitOpened) { "Clicking Orchestrator Git quick action did not fire onOpenGit" }

        result.putString("result", "PASS: git panel changes, syntax-highlighted diff (dark EN + light VI 1.3x), push/branch/drop confirmations, cached error visibility, Orchestrator Git entry, and busy guard verified")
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
