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

internal fun Instrumentation.agentOrchestratorSmoke(args: Bundle = Bundle()) {
    val result = Bundle()
    val captureShots = args.getString("capture_screenshots") == "true"
    var stage = "setup"

    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = File(targetContext.cacheDir, "agent-orchestrator-shots").apply { mkdirs() }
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

        val initialSummaries = listOf(
            AgentAccountSummary(
                agent = CODEX_AGENT,
                label = "Codex",
                multiAccount = true,
                installed = true,
                ready = true,
                authStatus = "authenticated",
                authSummary = "ChatGPT",
                activeAccountId = "default",
                activeAccountLabel = "Host default",
                note = "Profiles use isolated host directories.",
                accounts = listOf(
                    AgentAccountOption("default", "Host default", active = true, ready = true, authStatus = "authenticated", authSummary = "ChatGPT"),
                    AgentAccountOption("second-seat", "Second Seat", active = false, ready = true, authStatus = "authenticated", authSummary = "ChatGPT", removable = true),
                ),
            ),
            AgentAccountSummary(
                agent = CLAUDE_AGENT,
                label = "Claude Code",
                multiAccount = true,
                installed = true,
                ready = true,
                authStatus = "authenticated",
                authSummary = "Claude Max",
                activeAccountId = "default",
                activeAccountLabel = "Host default",
                accounts = listOf(
                    AgentAccountOption("default", "Host default", active = true, ready = true, authStatus = "authenticated", authSummary = "Claude Max"),
                ),
            ),
            AgentAccountSummary(
                agent = OPENCODE_AGENT,
                label = "OpenCode",
                multiAccount = false,
                installed = true,
                ready = true,
                authStatus = "authenticated",
                authSummary = "2 integration(s)",
                activeAccountId = "cred_main",
                activeAccountLabel = "OpenCode: Main",
                accounts = listOf(
                    AgentAccountOption("cred_main", "OpenCode: Main", active = true, ready = true, authStatus = "authenticated", authSummary = "oauth"),
                ),
            ),
            AgentAccountSummary(
                agent = ANTIGRAVITY_AGENT,
                label = "Antigravity",
                multiAccount = false,
                installed = false,
                ready = false,
                authStatus = "unavailable",
                reason = "Install agy and sign in",
                activeAccountId = "default",
                activeAccountLabel = "Host Google login",
            ),
        )

        val summariesState = mutableStateOf(initialSummaries)
        val orchState = mutableStateOf(
            OrchestratorConfigState(
                version = 1,
                roles = listOf(
                    OrchestratorRoleConfig("planner", CODEX_AGENT, "Codex", "default", "Host default", ready = true, isDefault = true),
                    OrchestratorRoleConfig("implementer", CODEX_AGENT, "Codex", "default", "Host default", ready = true, isDefault = true),
                    OrchestratorRoleConfig("reviewer", CLAUDE_AGENT, "Claude Code", "default", "Host default", ready = true, isDefault = true),
                    OrchestratorRoleConfig("deployer", OPENCODE_AGENT, "OpenCode", "cred_main", "OpenCode: Main", ready = true, isDefault = true),
                ),
                worktreeIsolation = true,
                requirePlanApproval = true,
                requireDeployApproval = true,
            ),
        )
        val switchedCalls = mutableListOf<String>()
        val savedConfigs = mutableListOf<Pair<Map<String, OrchestratorRoleDraft>, Boolean>>()
        val savedReusePolicies = mutableListOf<Pair<Boolean, Long>>()

        val caps = BackendCapabilities.LegacyCodex.copy(
            agentDiscovery = true,
            runtimeRouting = true,
            agentAccounts = true,
            orchestratorConfig = true,
            runtimes = listOf(CODEX_AGENT, ANTIGRAVITY_AGENT, OPENCODE_AGENT, CLAUDE_AGENT),
        )
        val chatAgents = listOf(
            ChatAgent(CODEX_AGENT, "Codex", true, authStatus = "authenticated", authSummary = "ChatGPT", activeAccountId = "default", activeAccountLabel = "Host default", multiAccount = true),
            ChatAgent(CLAUDE_AGENT, "Claude Code", true, authStatus = "authenticated", authSummary = "Claude Max", activeAccountId = "default", activeAccountLabel = "Host default", multiAccount = true),
            ChatAgent(OPENCODE_AGENT, "OpenCode", true, authStatus = "authenticated", authSummary = "2 integration(s)", activeAccountId = "cred_main", activeAccountLabel = "OpenCode: Main", multiAccount = false),
            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", false, reason = "Install agy and sign in", authStatus = "unavailable", activeAccountId = "default", activeAccountLabel = "Host Google login"),
        )

        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        ChatWorkspace(
                            host = "Orchestrator fixture",
                            connected = true,
                            connecting = false,
                            selected = "t1",
                            threads = listOf("t1"),
                            titles = mapOf("t1" to "Phase 4 setup"),
                            messages = listOf(ChatEntry(id = "m1", role = "You", text = "Configure providers")),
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
                            chatAgents = chatAgents,
                            sessionAgent = CODEX_AGENT,
                            backendCapabilities = caps,
                            sessionCapabilities = caps,
                            agentOrchestratorBindings = AgentOrchestratorBindings(
                                agentAccounts = summariesState.value,
                                orchestratorConfig = orchState.value,
                                onSwitchAgentAccount = { agent, accountId, _ ->
                                    switchedCalls += "$agent:$accountId"
                                    summariesState.value = summariesState.value.map { s ->
                                        if (s.agent != agent) s else s.copy(
                                            activeAccountId = accountId,
                                            activeAccountLabel = s.accounts.firstOrNull { it.id == accountId }?.label.orEmpty(),
                                            accounts = s.accounts.map { opt -> opt.copy(active = opt.id == accountId) },
                                        )
                                    }
                                },
                                onSaveOrchestratorConfig = { roles, worktrees, planApp, deployApp, reuseThreads, softBudget ->
                                    savedConfigs += (roles to worktrees)
                                    savedReusePolicies += (reuseThreads to softBudget)
                                    orchState.value = orchState.value.copy(
                                        roles = OrchestratorRoleId.entries.map { r ->
                                            val draft = roles[r.wireKey] ?: OrchestratorRoleDraft(CODEX_AGENT, "default")
                                            OrchestratorRoleConfig(
                                                role = r.wireKey,
                                                agent = draft.agent,
                                                agentLabel = formatRuntimeLabel(draft.agent),
                                                accountId = draft.accountId,
                                                accountLabel = "Host default",
                                                model = draft.model,
                                                effort = draft.effort,
                                                ready = true,
                                            )
                                        },
                                        worktreeIsolation = worktrees,
                                        requirePlanApproval = planApp,
                                        requireDeployApproval = deployApp,
                                        reuseRoleThreads = reuseThreads,
                                        softTokenBudget = softBudget,
                                    )
                                },
                            ),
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

        fun clickableOf(info: AccessibilityNodeInfo): AccessibilityNodeInfo? {
            var cur: AccessibilityNodeInfo? = info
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

        fun scrollDown() {
            fun findScrollable(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser && info.isScrollable) return info
                for (index in 0 until info.childCount) findScrollable(info.getChild(index))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            var target: AccessibilityNodeInfo? = null
            for (window in uiAutomation.windows.reversed()) {
                val hit = findScrollable(window.root)
                if (hit != null) {
                    target = hit
                    break
                }
            }
            if (target == null) {
                target = findScrollable(uiAutomation.rootInActiveWindow)
            }
            val scrolled = target?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD) == true
            if (!scrolled) {
                val dm = targetContext.resources.displayMetrics
                val pfd = uiAutomation.executeShellCommand("input swipe ${dm.widthPixels / 2} ${(dm.heightPixels * 0.72f).toInt()} ${dm.widthPixels / 2} ${(dm.heightPixels * 0.28f).toInt()} 350")
                android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes() }
            }
            SystemClock.sleep(250)
        }

        fun scrollUp() {
            fun findScrollable(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser && info.isScrollable) return info
                for (index in 0 until info.childCount) findScrollable(info.getChild(index))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            var target: AccessibilityNodeInfo? = null
            for (window in uiAutomation.windows.reversed()) {
                val hit = findScrollable(window.root)
                if (hit != null) {
                    target = hit
                    break
                }
            }
            if (target == null) {
                target = findScrollable(uiAutomation.rootInActiveWindow)
            }
            val scrolled = target?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD) == true
            if (!scrolled) {
                val dm = targetContext.resources.displayMetrics
                val pfd = uiAutomation.executeShellCommand("input swipe ${dm.widthPixels / 2} ${(dm.heightPixels * 0.28f).toInt()} ${dm.widthPixels / 2} ${(dm.heightPixels * 0.72f).toInt()} 350")
                android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes() }
            }
            SystemClock.sleep(250)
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

        stage = "open Agents & Orchestrator sheet"
        tap("Connection menu")
        await("Agents & Orchestrator")
        await("3/4")
        tap("Agents & Orchestrator")
        await("Codex")
        await("Claude Code")
        await("OpenCode")
        repeat(4) { if (node("Install agy and sign in") == null) scrollDown() }
        await("Antigravity")
        await("Install agy and sign in")
        await("Unavailable")
        SystemClock.sleep(300)
        saveShot("agent-orchestrator-agents")

        stage = "switch Codex account"
        repeat(4) { if (node("Manage accounts") == null) scrollUp() }
        tap("Manage accounts")
        await("Host default")
        await("Second Seat")
        tap("Second Seat")
        check(switchedCalls == listOf("codex:second-seat")) { "Expected switch callback, got $switchedCalls" }
        tap("Done")

        stage = "switch to Orchestrator tab and verify roles"
        tap("Orchestrator")
        await("Planner / Orchestrator")
        await("Implementer")
        await("Reviewer")
        await("Deployer")
        repeat(4) { if (node("Isolated git worktrees") == null) scrollDown() }
        await("Isolated git worktrees")
        SystemClock.sleep(300)
        saveShot("agent-orchestrator-roles")

        stage = "role picker disables unavailable Antigravity and saves Claude for Planner"
        repeat(4) { if (node("Planner / Orchestrator") == null) scrollUp() }
        tap("Planner / Orchestrator")
        repeat(4) { if (node("Install agy and sign in") == null) scrollDown() }
        await("Install agy and sign in")
        repeat(4) { if (node("Antigravity") == null) scrollUp() }
        val agyNode = await("Antigravity")
        val agyClickable = clickableOf(agyNode)
        check(!(agyClickable?.isEnabled ?: agyNode.isEnabled)) { "Unready Antigravity must remain disabled in role picker" }
        repeat(4) { if (node("Claude Code") == null) scrollUp() }
        tap("Claude Code")
        repeat(4) { if (node("Apply") == null) scrollDown() }
        tap("Apply")
        await("Save configuration")
        repeat(4) { if (node("Isolated git worktrees") == null) scrollDown() }
        tap("Isolated git worktrees")
        repeat(4) {
            if (node("Reuse role threads") == null) scrollDown()
        }
        await("Reuse role threads")
        tap("Reuse role threads")
        repeat(4) {
            if (node("500k") == null) scrollDown()
        }
        await("Soft token budget")
        tap("500k")
        SystemClock.sleep(250)
        saveShot("agent-orchestrator-budget")
        tap("Save configuration")
        check(savedConfigs.isNotEmpty()) { "Expected onSaveOrchestratorConfig callback" }
        val (savedRoles, savedWorktrees) = savedConfigs.last()
        check(savedRoles["planner"]?.agent == CLAUDE_AGENT) { "Expected planner=claude, got $savedRoles" }
        check(!savedWorktrees) { "Expected worktreeIsolation toggled false" }
        check(savedReusePolicies.last() == (false to 500_000L)) {
            "Expected reuseRoleThreads=false and softTokenBudget=500000, got ${savedReusePolicies.last()}"
        }

        result.putString("result", "PASS: Agents & Orchestrator UI, account switch, unavailable agent guard, and role save verified")
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL ($stage): ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, result)
    }
}
