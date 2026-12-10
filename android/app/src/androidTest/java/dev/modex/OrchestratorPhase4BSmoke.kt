package dev.modex

import android.app.Instrumentation
import android.content.Intent
import android.graphics.Bitmap
import android.os.Bundle
import android.os.SystemClock
import android.view.accessibility.AccessibilityNodeInfo
import androidx.activity.compose.setContent
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.material3.Surface
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.ui.Modifier
import java.io.File

internal fun Instrumentation.orchestratorPhase4BSmoke(args: Bundle = Bundle()) {
    val result = Bundle()
    val captureShots = args.getString("capture_screenshots") == "true"
    var stage = "setup"

    fun saveShot(name: String) {
        if (!captureShots) return
        val dir = File(targetContext.cacheDir, "orchestrator-4b-shots").apply { mkdirs() }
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

        val caps = BackendCapabilities.LegacyCodex.copy(
            agentDiscovery = true,
            runtimeRouting = true,
            agentAccounts = true,
            orchestratorConfig = true,
            orchestratorRuns = true,
            projects = true,
            projectCreation = true,
            runtimes = listOf(CODEX_AGENT, CLAUDE_AGENT, OPENCODE_AGENT, ANTIGRAVITY_AGENT),
        )
        val chatAgents = listOf(
            ChatAgent(CODEX_AGENT, "Codex", true, authStatus = "authenticated", authSummary = "ChatGPT", activeAccountId = "default", activeAccountLabel = "Host default", multiAccount = true),
            ChatAgent(CLAUDE_AGENT, "Claude Code", true, authStatus = "authenticated", authSummary = "Claude Max", activeAccountId = "default", activeAccountLabel = "Host default", multiAccount = true),
            ChatAgent(OPENCODE_AGENT, "OpenCode", true, authStatus = "authenticated", authSummary = "Main", activeAccountId = "cred_main", activeAccountLabel = "OpenCode: Main"),
            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", false, reason = "Install agy and sign in", authStatus = "unavailable"),
        )
        val summaries = listOf(
            AgentAccountSummary(CODEX_AGENT, "Codex", true, true, true, "authenticated", "ChatGPT", "", "default", "Host default"),
            AgentAccountSummary(CLAUDE_AGENT, "Claude Code", true, true, true, "authenticated", "Claude Max", "", "default", "Host default"),
            AgentAccountSummary(OPENCODE_AGENT, "OpenCode", false, true, true, "authenticated", "Main", "", "cred_main", "OpenCode: Main"),
            AgentAccountSummary(ANTIGRAVITY_AGENT, "Antigravity", false, false, false, "unavailable", "", "Install agy and sign in", "default", "Host Google login"),
        )
        val orchConfigState = mutableStateOf(
            OrchestratorConfigState(
                version = 1,
                roles = listOf(
                    OrchestratorRoleConfig("planner", CODEX_AGENT, "Codex", "default", "Host default", ready = true, isDefault = true),
                    OrchestratorRoleConfig("implementer", CLAUDE_AGENT, "Claude Code", "default", "Host default", ready = true, isDefault = true),
                    OrchestratorRoleConfig("reviewer", CODEX_AGENT, "Codex", "default", "Host default", ready = true, isDefault = true),
                    OrchestratorRoleConfig("deployer", OPENCODE_AGENT, "OpenCode", "cred_main", "OpenCode: Main", ready = true, isDefault = true),
                ),
                worktreeIsolation = true,
                requirePlanApproval = true,
                requireDeployApproval = true,
            ),
        )

        val runsState = mutableStateOf<List<OrchestratorRun>>(emptyList())
        val activeRunIdState = mutableStateOf("")
        val openOrchNonce = mutableIntStateOf(0)
        val pendingOpenPaneState = mutableStateOf(false)
        val runActionBusyState = mutableStateOf(false)
        val runErrorState = mutableStateOf("")
        var simulatedStartError = "Simulated start failure"
        val selectedThreadState = mutableStateOf("t-plan")
        val showSettingsOverlay = mutableStateOf(true)
        val showSettingsOrchSheet = mutableStateOf(false)

        val planEntry = ChatEntry(
            id = "p-1",
            role = "plan",
            text = "1. Add OrchestratorPane\n2. Wire Door 1 & Door 2 flows\n3. Run Android smokes",
            status = "completed",
            turnId = "turn-plan-1",
        )
        val messagesByThread = mapOf(
            "t-plan" to listOf(
                ChatEntry(id = "u-1", role = "You", text = "Design Phase 4B", turnId = "turn-plan-1"),
                planEntry,
            ),
        )

        fun buildDoor1PlanGate(goalText: String) = OrchestratorRun(
            id = "orch_door1_0001",
            conversationId = "conv_door1_1",
            entryMode = "new",
            workspace = "/work/modex",
            title = goalText,
            goal = goalText,
            status = OrchestratorRunStatus.AWAITING_PLAN_APPROVAL,
            worktreeIsolation = true,
            worktreeBranch = "modex/orch-door1001",
            requirePlanApproval = true,
            requireDeployApproval = true,
            pendingGate = OrchestratorPendingGate(
                gate = "plan_approval",
                stepId = "step-1",
                title = "Plan approval required",
                summary = "1. Build checkout route\n2. Add payment verification test",
                promptedAt = 100L,
            ),
            steps = listOf(
                OrchestratorRunStep(
                    id = "step-1",
                    role = "planner",
                    round = 1,
                    agent = CODEX_AGENT,
                    agentLabel = "Codex",
                    accountId = "default",
                    accountLabel = "Host default",
                    status = OrchestratorStepStatus.COMPLETED,
                    summary = "1. Build checkout route · 2. Verify",
                    output = "1. Build checkout route\n2. Add payment verification test",
                ),
            ),
            planText = "1. Build checkout route\n2. Add payment verification test",
            createdAt = 100L,
            updatedAt = 200L,
        )

        fun buildDoor1DeployGate(base: OrchestratorRun) = base.copy(
            status = OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL,
            reviewRound = 2,
            pendingGate = OrchestratorPendingGate(
                gate = "deploy_approval",
                stepId = "step-5",
                title = "Deploy & verification approval",
                summary = "Round 2 approved by Codex after fixing validation edge case.",
                promptedAt = 300L,
            ),
            steps = base.steps + listOf(
                OrchestratorRunStep("step-2", "implementer", 1, CLAUDE_AGENT, "Claude Code", "default", "Host default", status = OrchestratorStepStatus.COMPLETED, summary = "Initial implementation"),
                OrchestratorRunStep("step-3", "reviewer", 1, CODEX_AGENT, "Codex", "default", "Host default", status = OrchestratorStepStatus.COMPLETED, verdict = "changes_requested", summary = "Missing validation guard"),
                OrchestratorRunStep("step-4", "implementer", 2, CLAUDE_AGENT, "Claude Code", "default", "Host default", status = OrchestratorStepStatus.COMPLETED, summary = "Added validation + tests"),
                OrchestratorRunStep("step-5", "reviewer", 2, CODEX_AGENT, "Codex", "default", "Host default", status = OrchestratorStepStatus.COMPLETED, verdict = "approved", summary = "VERDICT: APPROVED"),
            ),
            updatedAt = 300L,
        )

        fun buildDoor1Completed(base: OrchestratorRun) = base.copy(
            status = OrchestratorRunStatus.COMPLETED,
            pendingGate = null,
            worktreePath = "/state/orchestrator-worktrees/${base.id}",
            steps = base.steps + listOf(
                OrchestratorRunStep("step-6", "deployer", 2, OPENCODE_AGENT, "OpenCode", "cred_main", "OpenCode: Main", status = OrchestratorStepStatus.COMPLETED, summary = "Build & smoke suite verified"),
            ),
            finalSummary = "All unit and integration checks passed.",
            updatedAt = 400L,
            finishedAt = 400L,
        )

        runOnMainSync {
            activity.setContent {
                ModexTheme {
                    Surface {
                        Box(Modifier.fillMaxSize()) {
                            ChatWorkspace(
                                host = "Dev Workstation",
                                connected = true,
                                connecting = false,
                                selected = selectedThreadState.value,
                                threads = listOf("t-plan"),
                                titles = mapOf("t-plan" to "Billing Plan"),
                                messages = messagesByThread[selectedThreadState.value].orEmpty(),
                                busy = false,
                                historyLoading = false,
                                hasMore = false,
                                error = "",
                                sessionSettings = "",
                                sessionModel = "gpt-5.4",
                                decisions = emptyList(),
                                answeringDecisionIds = emptySet(),
                                onSelect = { selectedThreadState.value = it },
                                onRefresh = {},
                                onMore = {},
                                onCreate = { _, _, _ -> },
                                onSend = { _, _, _, _ -> false },
                                onAnswer = { _, _ -> },
                                onConnection = {},
                                onDisconnect = {},
                                chatAgents = chatAgents,
                                sessionAgent = CODEX_AGENT,
                                registeredProjects = listOf(RemoteProject("proj_1", "modex", listOf("/work/modex"))),
                                expandedProjects = listOf("proj_1"),
                                threadWorkspaces = mapOf("t-plan" to "/work/modex"),
                                selectedWorkspace = "/work/modex",
                                backendCapabilities = caps,
                                sessionCapabilities = caps,
                                agentAccounts = summaries,
                                orchestratorConfig = orchConfigState.value,
                                orchestratorWorkspace = OrchestratorWorkspaceState(
                                    runs = runsState.value,
                                    activeRunId = activeRunIdState.value,
                                    runActionBusy = runActionBusyState.value,
                                    runError = runErrorState.value,
                                    openPaneNonce = openOrchNonce.intValue,
                                    pendingOpenPane = pendingOpenPaneState.value,
                                    onConsumeOpenPane = { pendingOpenPaneState.value = false },
                                    onClearRunError = { runErrorState.value = "" },
                                    onOpenRun = { rid ->
                                        activeRunIdState.value = rid
                                        pendingOpenPaneState.value = true
                                        openOrchNonce.intValue++
                                    },
                                    onStartRun = { goalText, ws, proj, srcThread, planSummary, skipPlanner, skipDeployer, onSuccess ->
                                        if (simulatedStartError.isNotBlank()) {
                                            runErrorState.value = simulatedStartError
                                            simulatedStartError = ""
                                            return@OrchestratorWorkspaceState
                                        }
                                        val newRun = if (srcThread.isNotBlank()) {
                                            OrchestratorRun(
                                                id = "orch_door2_0002",
                                                conversationId = "conv_t_plan",
                                                sourceThreadId = srcThread,
                                                sourceAgent = CODEX_AGENT,
                                                entryMode = "handoff",
                                                workspace = ws.ifBlank { "/work/modex" },
                                                projectId = proj,
                                                title = goalText.ifBlank { "Billing Plan" },
                                                goal = goalText.ifBlank { "Billing Plan" },
                                                status = OrchestratorRunStatus.WAITING_DECISION,
                                                reviewRound = 1,
                                                maxReviewRounds = 3,
                                                worktreeBranch = "modex/orch-door2002",
                                                skipDeployer = skipDeployer,
                                                brief = OrchestratorHandoffBrief(
                                                    sourceThreadId = srcThread,
                                                    sourceAgent = CODEX_AGENT,
                                                    planSummary = planSummary,
                                                    skipPlanner = skipPlanner,
                                                ),
                                                steps = listOf(
                                                    OrchestratorRunStep("step-1", "implementer", 1, CLAUDE_AGENT, "Claude Code", "default", "Host default", status = OrchestratorStepStatus.WAITING_DECISION, summary = "Awaiting tool approval…"),
                                                ),
                                                createdAt = 500L,
                                                updatedAt = 500L,
                                            )
                                        } else {
                                            buildDoor1PlanGate(goalText)
                                        }
                                        runErrorState.value = ""
                                        runsState.value = listOf(newRun) + runsState.value.filterNot { it.id == newRun.id }
                                        activeRunIdState.value = newRun.id
                                        pendingOpenPaneState.value = true
                                        openOrchNonce.intValue++
                                        onSuccess()
                                    },
                                    onApproveGate = { runId, action, _ ->
                                        val cur = runsState.value.firstOrNull { it.id == runId } ?: return@OrchestratorWorkspaceState
                                        val next = when {
                                            action == "approve" && cur.status == OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> buildDoor1DeployGate(cur)
                                            action == "approve" && cur.status == OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL -> buildDoor1Completed(cur)
                                            else -> cur
                                        }
                                        runsState.value = runsState.value.map { if (it.id == runId) next else it }
                                    },
                                ),
                            )
                            if (showSettingsOverlay.value) {
                                SettingsOverlayScreen(
                                    notificationAllowed = true,
                                    notificationEnabled = true,
                                    notificationRequested = true,
                                    connectedHosts = listOf(
                                        ConnectedHostSettingsItem(
                                            hostId = "h1",
                                            hostName = "Dev Workstation",
                                            readyCount = 3,
                                            totalCount = 4,
                                            supported = true,
                                            onOpenAgentsOrchestrator = { showSettingsOrchSheet.value = true },
                                        ),
                                    ),
                                    onRequestNotificationPermission = {},
                                    onOpenNotificationSettings = {},
                                    onBack = { showSettingsOverlay.value = false },
                                )
                            }
                            if (showSettingsOrchSheet.value) {
                                AgentOrchestratorSheet(
                                    connected = true,
                                    chatAgents = chatAgents,
                                    agentAccounts = summaries,
                                    agentAccountsLoading = false,
                                    agentAccountsError = "",
                                    accountMutatingAgent = "",
                                    accountLoginPrompt = null,
                                    orchestratorConfig = orchConfigState.value,
                                    orchestratorLoading = false,
                                    orchestratorSaving = false,
                                    orchestratorError = "",
                                    supportsAccounts = true,
                                    supportsOrchestrator = true,
                                    onRefreshAccounts = {},
                                    onCreateAccount = { _, _ -> },
                                    onSwitchAccount = { _, _, _ -> },
                                    onDeleteAccount = { _, _ -> },
                                    onStartLogin = { _, _ -> },
                                    onCancelLogin = {},
                                    onDismissLogin = {},
                                    onRefreshOrchestrator = {},
                                    onSaveOrchestrator = { _, _, _, _ -> },
                                    onDismiss = { showSettingsOrchSheet.value = false },
                                )
                            }
                        }
                    }
                }
            }
        }

        fun findNode(pred: (AccessibilityNodeInfo) -> Boolean): AccessibilityNodeInfo? {
            fun walk(info: AccessibilityNodeInfo?): AccessibilityNodeInfo? {
                if (info == null) return null
                if (info.isVisibleToUser && pred(info)) return info
                for (i in 0 until info.childCount) walk(info.getChild(i))?.let { return it }
                return null
            }
            uiAutomation.serviceInfo = uiAutomation.serviceInfo
            walk(uiAutomation.rootInActiveWindow)?.let { return it }
            for (w in uiAutomation.windows.reversed()) walk(w.root)?.let { return it }
            return null
        }

        fun node(label: String): AccessibilityNodeInfo? =
            findNode { it.text?.toString() == label || it.contentDescription?.toString() == label }

        fun await(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 7000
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

        fun tap(label: String) {
            val deadline = SystemClock.elapsedRealtime() + 7000
            var target: AccessibilityNodeInfo? = null
            while (SystemClock.elapsedRealtime() < deadline) {
                val n = findNode {
                    (it.text?.toString() == label || it.contentDescription?.toString() == label) &&
                        clickableOf(it)?.isEnabled == true
                }
                if (n != null) {
                    target = clickableOf(n)
                    break
                }
                SystemClock.sleep(100)
            }
            val resolved = target ?: error("Cannot tap '$label' at stage=$stage")
            check(resolved.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Click failed for '$label' at stage=$stage" }
            waitForIdleSync()
        }

        fun setEditableText(text: String) {
            val deadline = SystemClock.elapsedRealtime() + 5000
            var field: AccessibilityNodeInfo? = null
            while (SystemClock.elapsedRealtime() < deadline) {
                field = findNode { it.isEditable && it.isEnabled }
                if (field != null) break
                SystemClock.sleep(100)
            }
            val target = field ?: error("No editable field found at stage=$stage")
            val argsBundle = Bundle().apply {
                putCharSequence(AccessibilityNodeInfo.ACTION_ARGUMENT_SET_TEXT_CHARSEQUENCE, text)
            }
            check(target.performAction(AccessibilityNodeInfo.ACTION_SET_TEXT, argsBundle)) { "SET_TEXT failed at stage=$stage" }
            waitForIdleSync()
        }

        // 1. Global Settings Connected-Host section
        stage = "global settings connected host"
        await("Connected host · Dev Workstation")
        await("3/4 ready · Accounts & 4 roles")
        SystemClock.sleep(250)
        saveShot("settings-connected-host")
        tap("Agents & Orchestrator")
        await("Codex")
        await("Claude Code")
        tap("Done")
        tap("Back")

        // 2. Door 1: New conversation -> Orchestrator (including error retention)
        stage = "door 1 new chat -> orchestrator"
        await("Implement this plan?")
        tap("Open sessions")
        tap("Create")
        tap("New chat")
        await("Single agent")
        tap("Orchestrator")
        await("Role pipeline")
        setEditableText("Build checkout page")
        tap("Start Orchestrator")
        await("Simulated start failure")
        await("Start Orchestrator")
        tap("Start Orchestrator")

        stage = "door 1 plan approval gate"
        await("Plan approval required")
        await("Build checkout page")
        await("modex/orch-door1001")
        SystemClock.sleep(250)
        saveShot("orchestrator-plan-gate")
        tap("Approve & continue")

        stage = "door 1 deploy gate and completed timeline"
        await("Deploy & verification approval")
        tap("Approve & continue")
        await("Delivery Summary")
        await("All unit and integration checks passed.")
        await("Clean up worktree")
        SystemClock.sleep(250)
        saveShot("orchestrator-completed")

        // 3. Door 2: PlanReviewCard -> OrchestratorHandoffSheet (error retention + FlowRow + WAITING_DECISION + Chat flip)
        stage = "door 2 sidebar and handoff"
        tap("Open sessions")
        await("ORCHESTRATOR")
        tap("Billing Plan")
        await("Implement this plan?")
        await("Run with Orchestrator")
        tap("Run with Orchestrator")
        await("Hand off to Orchestrator")
        await("Keeping conversation intact")
        simulatedStartError = "Handoff validation error"
        tap("Launch Orchestrator")
        await("Handoff validation error")
        await("Launch Orchestrator")
        tap("Launch Orchestrator")
        await("From Codex")
        await("Waiting input")
        await("Chat")
        tap("Chat")
        await("Implement this plan?")

        result.putString("result", "PASS: Settings Connected Host, Door 1 approval gates + review rounds, and Door 2 handoff + Chat flip verified")
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL ($stage): ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, result)
    }
}
