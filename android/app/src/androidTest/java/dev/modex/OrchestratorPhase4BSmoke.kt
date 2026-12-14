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
import org.json.JSONArray
import org.json.JSONObject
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
            checkpoints = true,
            previewTunnel = true,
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
        val roleModelsByAgent = mapOf(
            CODEX_AGENT to listOf(
                ModelOption(
                    model = "gpt-5.4",
                    name = "GPT-5.4",
                    defaultEffort = "medium",
                    efforts = listOf("low" to "Low", "medium" to "Medium", "high" to "High"),
                ),
            ),
            CLAUDE_AGENT to listOf(
                ModelOption(
                    model = "claude-sonnet-4-6",
                    name = "Claude Sonnet 4.6",
                    defaultEffort = "high",
                    efforts = listOf("medium" to "Medium", "high" to "High"),
                ),
            ),
            OPENCODE_AGENT to listOf(ModelOption(model = "opencode/big-pickle", name = "Big Pickle", defaultEffort = "", efforts = emptyList())),
        )
        val loadedRoleModels = mutableStateOf<List<ModelOption>>(emptyList())
        val loadedRoleModelsScope = mutableStateOf<RuntimeScope?>(null)

        fun loadSmokeRoleModels(agentId: String) {
            val agentCaps = runtimeCapabilities(caps, chatAgents, agentId)
            loadedRoleModels.value = roleModelsByAgent[agentId].orEmpty()
            loadedRoleModelsScope.value = modelCatalogueCacheScope(agentId, "/work/modex", agentCaps)
        }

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
        var simulatedFollowUpError = "Simulated follow-up failure"
        val selectedThreadState = mutableStateOf("t-plan")
        val showSettingsOverlay = mutableStateOf(true)
        val showSettingsOrchSheet = mutableStateOf(false)
        val smokeAgentConv = AgentConversation()
        val checkpointsState = mutableStateOf<List<CheckpointItem>>(emptyList())
        val currentCheckpointIdState = mutableStateOf("")
        val checkpointUnsupportedState = mutableStateOf("")
        val checkpointPreviewState = mutableStateOf<CheckpointPreview?>(null)
        val restoredBannerState = mutableStateOf<RestoredBanner?>(null)
        val previewTargetsState = mutableStateOf<List<PreviewTarget>>(emptyList())
        val previewDismissedPortsState = mutableStateOf<Set<Int>>(emptySet())
        val previewAnnotationSentNonceState = mutableIntStateOf(0)
        val previewOpenPaneNonceState = mutableIntStateOf(0)
        val boundScopeRunIdState = mutableStateOf("")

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

        val fullPlanMarkdown = "### Cosmic Checkout Plan\n1. Update **checkout route** in [checkout.html](file:///work/modex/checkout.html)\n2. Add payment verification test suite and verify responsive spacing across compact mobile viewports.\n3. Confirm zero regressions before review handoff and deploy check."

        fun buildDoor1PlanGate(goalText: String): OrchestratorRun {
            val baseNow = System.currentTimeMillis()
            return OrchestratorRun(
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
                    summary = "Truncated summary only",
                    promptedAt = baseNow - 12_000L,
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
                        model = "gpt-5.4",
                        effort = "high",
                        threadId = "codex-step-hidden-1",
                        status = OrchestratorStepStatus.COMPLETED,
                        summary = "Built **checkout route** in [checkout.html](file:///work/modex/checkout.html)",
                        output = fullPlanMarkdown,
                        startedAt = baseNow - 36_000L,
                        finishedAt = baseNow - 12_000L,
                    ),
                ),
                planText = fullPlanMarkdown,
                createdAt = baseNow - 36_000L,
                updatedAt = baseNow - 12_000L,
            )
        }

        fun buildDoor1Running(base: OrchestratorRun) = base.copy(
            status = OrchestratorRunStatus.RUNNING,
            currentStepId = "step-2",
            reviewRound = 1,
            pendingGate = null,
            steps = base.steps + listOf(
                OrchestratorRunStep(
                    id = "step-2",
                    role = "implementer",
                    round = 1,
                    agent = CLAUDE_AGENT,
                    agentLabel = "Claude Code",
                    accountId = "default",
                    accountLabel = "Host default",
                    model = "claude-sonnet-4-6",
                    effort = "high",
                    threadId = "cc:step-hidden-2",
                    status = OrchestratorStepStatus.RUNNING,
                    summary = "Editing **checkout.html**",
                    startedAt = System.currentTimeMillis() - 12_000L,
                ),
            ),
            updatedAt = System.currentTimeMillis(),
        )

        fun buildDoor1Completed(base: OrchestratorRun): OrchestratorRun {
            val baseNow = System.currentTimeMillis()
            val step2Usage = OrchestratorTokenUsage(inputTokens = 18_000L, cachedInputTokens = 12_000L, outputTokens = 2_400L, totalTokens = 32_400L)
            val step3Usage = OrchestratorTokenUsage(inputTokens = 14_000L, cachedInputTokens = 8_000L, outputTokens = 1_800L, totalTokens = 23_800L)
            val step4Usage = OrchestratorTokenUsage(inputTokens = 6_000L, cachedInputTokens = 18_000L, outputTokens = 1_500L, totalTokens = 25_500L)
            val step5Usage = OrchestratorTokenUsage(inputTokens = 4_200L, cachedInputTokens = 11_000L, outputTokens = 1_000L, totalTokens = 16_200L)
            val step6Usage = OrchestratorTokenUsage(inputTokens = 2_000L, cachedInputTokens = 1_000L, outputTokens = 600L, totalTokens = 3_600L)
            val aggUsage = OrchestratorTokenUsage(
                inputTokens = 44_200L,
                cachedInputTokens = 50_000L,
                outputTokens = 7_300L,
                totalTokens = 101_500L,
            )
            return base.copy(
                status = OrchestratorRunStatus.COMPLETED,
                currentStepId = "",
                reviewRound = 2,
                pendingGate = null,
                worktreePath = "/state/orchestrator-worktrees/${base.id}",
                softTokenBudget = 500_000L,
                tokenUsage = aggUsage,
                steps = listOf(
                    base.steps.first(),
                    OrchestratorRunStep("step-2", "implementer", 1, CLAUDE_AGENT, "Claude Code", "default", "Host default", model = "claude-sonnet-4-6", effort = "high", threadId = "cc:step-hidden-2", status = OrchestratorStepStatus.COMPLETED, summary = "Initial implementation", usage = step2Usage, startedAt = baseNow - 59_000L, finishedAt = baseNow - 45_000L),
                    OrchestratorRunStep("step-3", "reviewer", 1, CODEX_AGENT, "Codex", "default", "Host default", model = "gpt-5.4", effort = "medium", threadId = "codex-step-hidden-3", status = OrchestratorStepStatus.COMPLETED, verdict = "changes_requested", summary = "Missing validation guard", usage = step3Usage, startedAt = baseNow - 44_000L, finishedAt = baseNow - 35_000L),
                    OrchestratorRunStep("step-4", "implementer", 2, CLAUDE_AGENT, "Claude Code", "default", "Host default", model = "claude-sonnet-4-6", effort = "high", threadId = "cc:step-hidden-2", reusedThread = true, status = OrchestratorStepStatus.COMPLETED, summary = "Added validation + tests", usage = step4Usage, startedAt = baseNow - 34_000L, finishedAt = baseNow - 19_000L),
                    OrchestratorRunStep("step-5", "reviewer", 2, CODEX_AGENT, "Codex", "default", "Host default", model = "gpt-5.4", effort = "high", threadId = "codex-step-hidden-3", reusedThread = true, status = OrchestratorStepStatus.COMPLETED, verdict = "approved", summary = "VERDICT: APPROVED", usage = step5Usage, startedAt = baseNow - 18_000L, finishedAt = baseNow - 9_000L),
                    OrchestratorRunStep("step-6", "deployer", 2, OPENCODE_AGENT, "OpenCode", "cred_main", "OpenCode: Main", model = "opencode/big-pickle", threadId = "oc:step-hidden-6", status = OrchestratorStepStatus.COMPLETED, summary = "Build & smoke suite verified", usage = step6Usage, startedAt = baseNow - 8_000L, finishedAt = baseNow),
                ),
                finalSummary = "**All unit and integration checks passed** for `index.html` and `styles/main.css`.\n\n```css\n:root {\n  --bg: #050816;\n  --accent: #22d3ee;\n}\n```\n\n- Updated [checkout.html](file:///work/modex/checkout.html)",
                createdAt = baseNow - 60_000L,
                updatedAt = baseNow,
                finishedAt = baseNow,
            )
        }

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
                                threads = listOf("t-plan", "cc:step-hidden-2"),
                                titles = mapOf(
                                    "t-plan" to "Billing Plan",
                                    "cc:step-hidden-2" to "You are the IMPLEMENTER role (round 1/3)",
                                ),
                                messages = messagesByThread[selectedThreadState.value].orEmpty(),
                                busy = false,
                                historyLoading = false,
                                hasMore = false,
                                error = "",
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
                                threadWorkspaces = mapOf(
                                    "t-plan" to "/work/modex",
                                    "cc:step-hidden-2" to "/work/modex",
                                ),
                                selectedWorkspace = "/work/modex",
                                agentConversation = smokeAgentConv,
                                checkpoints = checkpointsState.value,
                                currentCheckpointId = currentCheckpointIdState.value,
                                checkpointsUnsupportedReason = checkpointUnsupportedState.value,
                                checkpointPreview = checkpointPreviewState.value,
                                restoredBanner = restoredBannerState.value,
                                onPreviewCheckpoint = { cpId ->
                                    checkpointPreviewState.value = CheckpointPreview(
                                        checkpointId = cpId,
                                        filesAdded = 0,
                                        filesModified = 1,
                                        filesDeleted = 0,
                                        paths = listOf(CheckpointDiffEntry("checkout.html", "modified")),
                                    )
                                },
                                onClearCheckpointPreview = { checkpointPreviewState.value = null },
                                onRestoreCheckpoint = { cpId ->
                                    checkpointPreviewState.value = null
                                    currentCheckpointIdState.value = cpId
                                    restoredBannerState.value = RestoredBanner(
                                        restoredId = cpId,
                                        restoredTitle = "Build checkout page",
                                        safetyCheckpointId = "chk_safety_1",
                                        filesAdded = 0,
                                        filesModified = 1,
                                        filesDeleted = 0,
                                    )
                                },
                                onDismissRestoredBanner = { restoredBannerState.value = null },
                                previewBindings = PreviewWorkspaceBindings(
                                    targets = previewTargetsState.value,
                                    annotationSentNonce = previewAnnotationSentNonceState.intValue,
                                    autoSuggest = true,
                                    dismissedPorts = previewDismissedPortsState.value,
                                    openPaneNonce = previewOpenPaneNonceState.intValue,
                                    onOpenRoute = { _, _ -> previewOpenPaneNonceState.intValue++ },
                                    onOpenLocalUrl = { _ -> previewOpenPaneNonceState.intValue++ },
                                    onDismissSuggestion = { p -> previewDismissedPortsState.value += p },
                                ),
                                backendCapabilities = caps,
                                sessionCapabilities = caps,
                                agentOrchestratorBindings = AgentOrchestratorBindings(
                                    agentAccounts = summaries,
                                    orchestratorConfig = orchConfigState.value,
                                    orchestratorRoleModels = loadedRoleModels.value,
                                    orchestratorRoleModelsScope = loadedRoleModelsScope.value,
                                    onLoadOrchestratorRoleModels = { agentId, _ -> loadSmokeRoleModels(agentId) },
                                    onSaveOrchestratorConfig = { drafts, worktrees, planGate, deployGate, reuseThreads, softBudget ->
                                        orchConfigState.value = OrchestratorConfigState(
                                            version = 1,
                                            roles = OrchestratorRoleId.entries.map { rId ->
                                                val d = drafts[rId.wireKey] ?: OrchestratorRoleDraft(CODEX_AGENT)
                                                OrchestratorRoleConfig(
                                                    role = rId.wireKey,
                                                    agent = d.agent,
                                                    agentLabel = formatRuntimeLabel(d.agent),
                                                    accountId = d.accountId,
                                                    accountLabel = "Host default",
                                                    model = d.model,
                                                    effort = d.effort,
                                                    ready = true,
                                                )
                                            },
                                            worktreeIsolation = worktrees,
                                            requirePlanApproval = planGate,
                                            requireDeployApproval = deployGate,
                                            reuseRoleThreads = reuseThreads,
                                            softTokenBudget = softBudget,
                                        )
                                    },
                                ),
                                orchestratorWorkspace = OrchestratorWorkspaceState(
                                    runs = runsState.value,
                                    activeRunId = activeRunIdState.value,
                                    runActionBusy = runActionBusyState.value,
                                    runError = runErrorState.value,
                                    openPaneNonce = openOrchNonce.intValue,
                                    pendingOpenPane = pendingOpenPaneState.value,
                                    hiddenStepThreadIds = setOf("cc:step-hidden-2"),
                                    onConsumeOpenPane = { pendingOpenPaneState.value = false },
                                    onClearRunError = { runErrorState.value = "" },
                                    onOpenRun = { rid ->
                                        activeRunIdState.value = rid
                                        pendingOpenPaneState.value = true
                                        openOrchNonce.intValue++
                                    },
                                    onOpenStepConversation = { step, ws, fileWs ->
                                        smokeAgentConv.open(
                                            target = AgentTimeline(
                                                id = step.threadId,
                                                label = "Implementer R${step.round} · ${step.agentLabel}",
                                                status = if (step.status == OrchestratorStepStatus.RUNNING) "running" else "completed",
                                                milestones = emptyList(),
                                                openable = true,
                                            ),
                                            workspace = ws.ifBlank { "/work/modex" },
                                            isOrchestratorStep = true,
                                            agentRuntimeId = step.agent,
                                            fileWorkspace = fileWs.ifBlank { "/work/modex" },
                                        )
                                        smokeAgentConv.begin(1L, false)
                                        smokeAgentConv.result(
                                            1L,
                                            JSONObject()
                                                .put("thread", JSONObject().put("id", step.threadId))
                                                .put(
                                                    "messages",
                                                    JSONArray().put(
                                                        JSONObject()
                                                            .put("id", "m1")
                                                            .put("role", "Claude Code")
                                                            .put("text", "Applied checkout route in checkout.html."),
                                                    ),
                                                )
                                                .put("active_turn", false),
                                        )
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
                                                createdAt = System.currentTimeMillis() - 4_000L,
                                                updatedAt = System.currentTimeMillis(),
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
                                            action == "approve" && cur.status == OrchestratorRunStatus.AWAITING_PLAN_APPROVAL -> buildDoor1Running(cur)
                                            else -> cur
                                        }
                                        runsState.value = runsState.value.map { if (it.id == runId) next else it }
                                    },
                                    onSendFollowUp = { runId, message, replan, onSuccess ->
                                        if (simulatedFollowUpError.isNotBlank()) {
                                            runErrorState.value = simulatedFollowUpError
                                            simulatedFollowUpError = ""
                                            return@OrchestratorWorkspaceState
                                        }
                                        val cur = runsState.value.firstOrNull { it.id == runId } ?: return@OrchestratorWorkspaceState
                                        val now = System.currentTimeMillis()
                                        val userStep = OrchestratorRunStep(
                                            id = "step-${cur.steps.size + 1}",
                                            role = "user",
                                            round = 0,
                                            agent = "",
                                            status = OrchestratorStepStatus.COMPLETED,
                                            summary = message,
                                            output = message,
                                            startedAt = now,
                                            finishedAt = now,
                                        )
                                        val nextRole = if (replan) "planner" else "implementer"
                                        val nextAgent = if (replan) CODEX_AGENT else CLAUDE_AGENT
                                        val nextStep = OrchestratorRunStep(
                                            id = "step-${cur.steps.size + 2}",
                                            role = nextRole,
                                            round = 1,
                                            agent = nextAgent,
                                            agentLabel = formatRuntimeLabel(nextAgent),
                                            accountId = "default",
                                            accountLabel = "Host default",
                                            model = if (replan) "gpt-5.4" else "claude-sonnet-4-6",
                                            status = OrchestratorStepStatus.RUNNING,
                                            summary = "Working on follow-up…",
                                            startedAt = now,
                                        )
                                        val updated = cur.copy(
                                            goal = message,
                                            status = OrchestratorRunStatus.RUNNING,
                                            currentStepId = nextStep.id,
                                            finalSummary = "",
                                            brief = cur.brief.copy(skipPlanner = !replan),
                                            steps = cur.steps + listOf(userStep, nextStep),
                                            finishedAt = 0L,
                                            updatedAt = now,
                                        )
                                        runsState.value = runsState.value.map { if (it.id == runId) updated else it }
                                        onSuccess()
                                    },
                                    onBindRunScope = { rid -> boundScopeRunIdState.value = rid },
                                    onClearScopes = { boundScopeRunIdState.value = "" },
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
                                    onSaveOrchestrator = { drafts, worktrees, planGate, deployGate, reuseThreads, softBudget ->
                                        orchConfigState.value = OrchestratorConfigState(
                                            version = 1,
                                            roles = OrchestratorRoleId.entries.map { rId ->
                                                val d = drafts[rId.wireKey] ?: OrchestratorRoleDraft(CODEX_AGENT)
                                                OrchestratorRoleConfig(
                                                    role = rId.wireKey,
                                                    agent = d.agent,
                                                    agentLabel = formatRuntimeLabel(d.agent),
                                                    accountId = d.accountId,
                                                    accountLabel = "Host default",
                                                    model = d.model,
                                                    effort = d.effort,
                                                    ready = true,
                                                )
                                            },
                                            worktreeIsolation = worktrees,
                                            requirePlanApproval = planGate,
                                            requireDeployApproval = deployGate,
                                            reuseRoleThreads = reuseThreads,
                                            softTokenBudget = softBudget,
                                        )
                                    },
                                    onDismiss = { showSettingsOrchSheet.value = false },
                                    backendCapabilities = caps,
                                    roleModels = loadedRoleModels.value,
                                    roleModelsScope = loadedRoleModelsScope.value,
                                    workspace = "/work/modex",
                                    onLoadRoleModels = { agentId, _ -> loadSmokeRoleModels(agentId) },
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

        fun nodeContaining(substr: String): AccessibilityNodeInfo? =
            findNode {
                it.text?.toString()?.contains(substr) == true ||
                    it.contentDescription?.toString()?.contains(substr) == true
            }

        fun await(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 7000
            while (SystemClock.elapsedRealtime() < deadline) {
                node(label)?.let { return it }
                SystemClock.sleep(100)
            }
            error("Missing '$label' at stage=$stage")
        }

        fun awaitContains(substr: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 7000
            while (SystemClock.elapsedRealtime() < deadline) {
                nodeContaining(substr)?.let { return it }
                SystemClock.sleep(100)
            }
            error("Missing substring '$substr' at stage=$stage")
        }

        fun awaitSlider(label: String): AccessibilityNodeInfo {
            val deadline = SystemClock.elapsedRealtime() + 7000
            while (SystemClock.elapsedRealtime() < deadline) {
                var target: AccessibilityNodeInfo? = node(label)
                while (target != null && target.rangeInfo == null) target = target.parent
                if (target != null) return target
                SystemClock.sleep(100)
            }
            return await(label)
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
            SystemClock.sleep(200)
        }

        fun tapContaining(substr: String) {
            val deadline = SystemClock.elapsedRealtime() + 7000
            var target: AccessibilityNodeInfo? = null
            while (SystemClock.elapsedRealtime() < deadline) {
                val n = findNode {
                    (it.text?.toString()?.contains(substr) == true ||
                        it.contentDescription?.toString()?.contains(substr) == true) &&
                        clickableOf(it)?.isEnabled == true
                }
                if (n != null) {
                    target = clickableOf(n)
                    break
                }
                SystemClock.sleep(100)
            }
            val resolved = target ?: error("Cannot tap substring '$substr' at stage=$stage")
            check(resolved.performAction(AccessibilityNodeInfo.ACTION_CLICK)) { "Click failed for '$substr' at stage=$stage" }
            SystemClock.sleep(200)
        }

        fun scrollDown() {
            val scrolled = findNode { it.isScrollable }?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_FORWARD) == true
            if (!scrolled) {
                val dm = targetContext.resources.displayMetrics
                val pfd = uiAutomation.executeShellCommand("input swipe ${dm.widthPixels / 2} ${(dm.heightPixels * 0.72f).toInt()} ${dm.widthPixels / 2} ${(dm.heightPixels * 0.28f).toInt()} 350")
                android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes() }
            }
            SystemClock.sleep(250)
        }

        fun scrollUp() {
            val scrolled = findNode { it.isScrollable }?.performAction(AccessibilityNodeInfo.ACTION_SCROLL_BACKWARD) == true
            if (!scrolled) {
                val dm = targetContext.resources.displayMetrics
                val pfd = uiAutomation.executeShellCommand("input swipe ${dm.widthPixels / 2} ${(dm.heightPixels * 0.28f).toInt()} ${dm.widthPixels / 2} ${(dm.heightPixels * 0.72f).toInt()} 350")
                android.os.ParcelFileDescriptor.AutoCloseInputStream(pfd).use { it.readBytes() }
            }
            SystemClock.sleep(250)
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
            SystemClock.sleep(200)
        }

        // 1. Global Settings + Role Model/Effort picker
        stage = "global settings & role model/effort picker"
        await("Connected host · Dev Workstation")
        await("3/4 ready · Accounts & 4 roles")
        SystemClock.sleep(250)
        saveShot("settings-connected-host")
        tap("Agents & Orchestrator")
        await("Codex")
        await("Claude Code")
        tap("Orchestrator")
        await("Planner / Orchestrator")
        tap("Implementer")
        await("Agent")
        // Both Agent chips AND Model & Reasoning must be visible above the fold without scrolling
        await("Model & Reasoning")
        await("Host default")
        await("Choose model")
        tap("Choose model")
        await("Claude Sonnet 4.6")
        tap("Claude Sonnet 4.6")
        await("Reasoning: model default")
        await("Effort · High")
        SystemClock.sleep(350)
        val effortSlider = awaitSlider("Effort")
        val setProg = effortSlider.performAction(
            AccessibilityNodeInfo.AccessibilityAction.ACTION_SET_PROGRESS.id,
            Bundle().apply { putFloat(AccessibilityNodeInfo.ACTION_ARGUMENT_PROGRESS_VALUE, 0f) },
        )
        if (!setProg) {
            val bounds = android.graphics.Rect().also(effortSlider::getBoundsInScreen)
            val y = bounds.centerY()
            val inset = (bounds.width() / 8).coerceAtLeast(12)
            val drag = uiAutomation.executeShellCommand("input swipe ${bounds.right - inset} $y ${bounds.left + inset} $y 400")
            android.os.ParcelFileDescriptor.AutoCloseInputStream(drag).use { it.readBytes() }
        }
        await("Reasoning override")
        await("Effort · Medium")
        SystemClock.sleep(350)
        saveShot("role-model-effort")
        tap("Apply")
        awaitContains("claude-sonnet-4-6")
        awaitContains("Medium")
        tap("Save configuration")
        tap("Done")
        tap("Back")

        // 2. Door 1: New conversation -> Orchestrator & direct role tap-to-edit
        stage = "door 1 new chat -> orchestrator"
        await("Implement this plan?")
        tap("Open sessions")
        tap("Create")
        tap("New chat")
        await("Single agent")
        tap("Orchestrator")
        repeat(3) { if (node("Role pipeline") == null) scrollDown() }
        await("Role pipeline")
        repeat(3) { if (nodeContaining("claude-sonnet-4-6 · Medium") == null) scrollDown() }
        awaitContains("claude-sonnet-4-6 · Medium")
        tap("Planner")
        await("Planner / Orchestrator")
        await("Host default")
        tap("Apply")
        tap("Done")
        repeat(3) { if (node("Role pipeline") == null) scrollUp() }
        await("Role pipeline")
        repeat(3) { if (findNode { it.isEditable && it.isEnabled } == null) scrollUp() }
        setEditableText("Build checkout page")
        tap("Start Orchestrator")
        await("Simulated start failure")
        await("Start Orchestrator")
        tap("Start Orchestrator")

        // 3. Plan approval gate with full Markdown planText
        stage = "door 1 plan approval gate markdown"
        await("Plan approval required")
        awaitContains("Update checkout route")
        check(findNode { it.text?.toString()?.contains("file:///") == true } == null) {
            "Raw file:/// markdown link leaked into plan approval gate"
        }
        await("modex/orch-door1001")
        SystemClock.sleep(250)
        saveShot("orchestrator-plan-gate")
        repeat(3) { if (node("Approve & continue") == null) scrollDown() }
        tap("Approve & continue")

        // 4. Running vertical timeline, Stop confirm dialog & step conversation drill-down
        stage = "running timeline, stop dialog & step conversation"
        repeat(3) { if (node("Live view") == null) scrollDown() }
        await("Live view")
        awaitContains("claude-sonnet-4-6")
        SystemClock.sleep(250)
        saveShot("orchestrator-running-timeline")

        tap("Stop")
        await("Stop Orchestrator run?")
        SystemClock.sleep(200)
        saveShot("orchestrator-stop-confirm")
        tap("Keep running")
        await("Live view")

        tap("Live view")
        await("Back to Orchestrator")
        awaitContains("Applied checkout route in checkout.html")
        SystemClock.sleep(200)
        saveShot("orchestrator-step-conversation")
        tap("Back to Orchestrator")
        await("Live view")

        // 5. Completed run with Markdown Delivery Summary + Verdict chips + Step drill-down
        stage = "door 1 completed markdown delivery summary"
        runOnMainSync {
            val cur = runsState.value.firstOrNull { it.id == "orch_door1_0001" }
            if (cur != null) {
                runsState.value = runsState.value.map { if (it.id == cur.id) buildDoor1Completed(cur) else it }
            }
        }
        repeat(5) { if (node("Delivery Summary") == null) scrollUp() }
        await("Delivery Summary")
        awaitContains("101.5k / 500k tok")
        repeat(3) { if (nodeContaining("All unit and integration checks passed") == null) scrollDown() }
        awaitContains("All unit and integration checks passed")
        check(findNode { it.text?.toString()?.contains("**All unit") == true } == null) {
            "Raw markdown syntax leaked into Delivery Summary"
        }
        repeat(3) { if (nodeContaining("index.html") == null) scrollDown() }
        awaitContains("index.html")
        repeat(3) { if (nodeContaining("--bg: #050816") == null) scrollDown() }
        awaitContains("--bg: #050816")
        repeat(3) { if (node("Clean up worktree") == null) scrollDown() }
        await("Clean up worktree")
        await("Direct")
        await("Re-plan")
        await("Send follow-up to Orchestrator…")
        SystemClock.sleep(250)
        saveShot("orchestrator-completed")
        tap("Re-plan")
        await("Ask Orchestrator (with Planner)…")
        tap("Direct")
        await("Send follow-up to Orchestrator…")

        repeat(5) {
            if (node("Changes requested") == null) scrollDown()
        }
        await("Changes requested")
        repeat(5) {
            if (node("Approved") == null) scrollDown()
        }
        await("Approved")
        await("Warm")
        tap("Approved")
        repeat(3) {
            if (nodeContaining("In 4.2k · Cached 11k") == null) scrollDown()
        }
        awaitContains("In 4.2k · Cached 11k")
        SystemClock.sleep(250)
        saveShot("orchestrator-completed-timeline")

        // 5a-budget. Soft token budget gate UI check
        stage = "budget approval gate card"
        runOnMainSync {
            val cur = runsState.value.firstOrNull { it.id == "orch_door1_0001" }
            if (cur != null) {
                runsState.value = runsState.value.map {
                    if (it.id != cur.id) it
                    else cur.copy(
                        status = OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL,
                        softTokenBudget = 250_000L,
                        tokenUsage = OrchestratorTokenUsage(inputTokens = 100_000L, cachedInputTokens = 150_000L, outputTokens = 12_000L, totalTokens = 262_000L),
                        pendingGate = OrchestratorPendingGate(
                            gate = "budget_approval",
                            title = "Token budget threshold reached",
                            summary = "Spent 262k tokens (soft budget threshold: 250k; 60% cached).",
                            promptedAt = System.currentTimeMillis(),
                        ),
                    )
                }
            }
        }
        await("Budget check")
        repeat(5) { if (node("Token budget check") == null) scrollUp() }
        await("Token budget check")
        repeat(3) { if (node("Continue (limit 500k)") == null) scrollDown() }
        await("Continue (limit 500k)")
        repeat(3) { if (node("Stop run") == null) scrollDown() }
        await("Stop run")
        SystemClock.sleep(200)
        saveShot("orchestrator-budget-gate")
        runOnMainSync {
            val cur = runsState.value.firstOrNull { it.id == "orch_door1_0001" }
            if (cur != null) {
                runsState.value = runsState.value.map { if (it.id == cur.id) buildDoor1Completed(cur) else it }
            }
        }
        await("Completed")

        // 5c. Orchestrator Live Preview + Annotation Follow-up + Checkpoints (Genuine Door 1, selected = "")
        stage = "orchestrator live preview and checkpoints"
        runOnMainSync {
            selectedThreadState.value = ""
            previewTargetsState.value = listOf(
                PreviewTarget(
                    id = "prev_4173",
                    url = "http://127.0.0.1:4173",
                    host = "127.0.0.1",
                    port = 4173,
                    label = "python3 · :4173",
                    source = "detected",
                    listening = true,
                    workspaceMatch = true,
                    process = "python3",
                ),
            )
            checkpointsState.value = listOf(
                CheckpointItem(
                    id = "chk_impl_1",
                    threadId = "orch:orch_door1_0001",
                    runtime = CLAUDE_AGENT,
                    workspace = "/state/orchestrator-worktrees/orch_door1_0001",
                    kind = "after_turn",
                    createdAtMs = System.currentTimeMillis() - 15_000L,
                    summary = "Build checkout page · Implementer R1",
                ),
            )
            currentCheckpointIdState.value = "chk_impl_1"
        }
        repeat(5) { if (node("Open Live Preview") == null) scrollUp() }
        await("Open Live Preview")
        await("Open Checkpoints")
        awaitContains("Preview")
        awaitContains("Checkpoints")
        repeat(3) { if (nodeContaining("Live app · python3 · :4173") == null) scrollDown() }
        awaitContains("Live app · python3 · :4173")
        check(boundScopeRunIdState.value == "orch_door1_0001") {
            "Expected bound orchestrator scope orch_door1_0001, got ${boundScopeRunIdState.value}"
        }
        SystemClock.sleep(200)
        saveShot("orchestrator-preview-ready")

        // Open Preview Studio from PreviewReadyCard while selected == "", then navigate back to OrchestratorPane
        repeat(3) { if (node("Open") == null) scrollDown() }
        tap("Open")
        await("Preview studio")
        tap("Back to chat")
        await("Completed")

        // Background-chat Back-from-Preview regression check: opening Preview from Orchestrator while a background
        // chat is selected must still return to OrchestratorPane after previewOpenPaneNonce increments.
        runOnMainSync { selectedThreadState.value = "t-plan" }
        await("Open")
        tap("Open")
        await("Preview studio")
        SystemClock.sleep(250)
        tap("Back to chat")
        repeat(3) { if (node("Open Live Preview") == null) scrollUp() }
        await("Open Live Preview")
        await("Completed")
        runOnMainSync { selectedThreadState.value = "" }

        // Open Preview Studio from header card button, simulate annotation followup returning to OrchestratorPane
        repeat(3) { if (node("Open Live Preview") == null) scrollUp() }
        tap("Open Live Preview")
        await("Preview studio")
        runOnMainSync {
            val cur = runsState.value.firstOrNull { it.id == "orch_door1_0001" }
            if (cur != null) {
                val now = System.currentTimeMillis()
                val userStep = OrchestratorRunStep(
                    id = "step-ann-u",
                    role = "user",
                    round = 0,
                    agent = "",
                    status = OrchestratorStepStatus.COMPLETED,
                    summary = "Fix contrast",
                    output = "Fix contrast\n\n[Visual annotation url=http://127.0.0.1:4173 region=(0.10,0.20,0.30,0.20)]",
                    attachments = listOf(OrchestratorStepAttachment(path = "/tmp/shot-123.png", kind = "image")),
                    startedAt = now,
                    finishedAt = now,
                )
                runsState.value = runsState.value.map {
                    if (it.id == cur.id) it.copy(steps = it.steps + userStep) else it
                }
            }
            previewAnnotationSentNonceState.intValue++
        }
        await("Completed")
        repeat(6) {
            if (node("shot-123.png") == null) scrollDown()
        }
        await("shot-123.png")
        SystemClock.sleep(200)
        saveShot("orchestrator-annotation-followup")
        repeat(6) {
            if (node("Open Checkpoints") == null) scrollUp()
        }

        // Open CheckpointsSheet, inspect diff, restore -> banner, then verify worktree_cleaned empty state
        tap("Open Checkpoints")
        awaitContains("Build checkout page")
        awaitContains("Implementer R1")
        SystemClock.sleep(200)
        saveShot("orchestrator-checkpoints-sheet")
        tapContaining("Build checkout page")
        await("Restore workspace files?")
        tap("Restore files")
        awaitContains("Restored files")
        SystemClock.sleep(200)
        saveShot("orchestrator-checkpoint-restored")

        runOnMainSync {
            restoredBannerState.value = null
            checkpointsState.value = emptyList()
            checkpointUnsupportedState.value = "worktree_cleaned"
        }
        tap("Open Checkpoints")
        await("Worktree cleaned up")
        SystemClock.sleep(200)
        saveShot("orchestrator-checkpoints-worktree-cleaned")
        tap("Done")

        runOnMainSync {
            previewTargetsState.value = emptyList()
            checkpointsState.value = emptyList()
            checkpointUnsupportedState.value = ""
            selectedThreadState.value = "t-plan"
        }

        // 5b. Follow-up turn directly from OrchestratorPane (preserves draft on error, then sends cleanly)
        stage = "orchestrator follow-up turn"
        setEditableText("Tighten card horizontal padding")
        tap("Send follow-up")
        await("Simulated follow-up failure")
        awaitContains("Tighten card horizontal padding")
        tap("Send follow-up")
        awaitContains("Tighten card horizontal padding")
        repeat(5) { if (node("Working on follow-up…") == null) scrollDown() }
        await("Working on follow-up…")
        await("Stop")
        SystemClock.sleep(250)
        saveShot("orchestrator-followup-running")

        // 6. Right-swipe sidebar gesture & hygiene while viewing OrchestratorPane
        stage = "sidebar right-swipe & child-thread hiding"
        val screenW = activity.window.decorView.width.takeIf { it > 0 } ?: 1080
        val screenH = activity.window.decorView.height.takeIf { it > 0 } ?: 1920
        val startX = (screenW * 0.22f).toInt()
        val endX = (screenW * 0.85f).toInt()
        val swipeY = (screenH * 0.45f).toInt()
        val swipePfd = uiAutomation.executeShellCommand("input swipe $startX $swipeY $endX $swipeY 320")
        android.os.ParcelFileDescriptor.AutoCloseInputStream(swipePfd).use { it.readBytes() }
        await("ORCHESTRATOR")
        val billingNode = await("Billing Plan")
        check(clickableOf(billingNode)?.isSelected != true) {
            "Single-chat row stayed selected while viewing OrchestratorPane"
        }
        check(nodeContaining("You are the IMPLEMENTER role") == null) {
            "Orchestrator child step thread leaked into Sidebar"
        }
        SystemClock.sleep(200)
        saveShot("orchestrator-sidebar-clean")

        // 7. Door 2 handoff + Chat flip
        stage = "door 2 handoff"
        tap("Billing Plan")
        await("Implement this plan?")
        await("Run with Orchestrator")
        tap("Run with Orchestrator")
        await("Hand off to Orchestrator")
        await("Keeping conversation intact")
        simulatedStartError = "Handoff validation error"
        repeat(4) { if (node("Launch Orchestrator") == null) scrollDown() }
        tap("Launch Orchestrator")
        await("Handoff validation error")
        await("Launch Orchestrator")
        tap("Launch Orchestrator")
        await("From Codex")
        repeat(3) { if (node("Waiting input") == null) scrollDown() }
        await("Waiting input")
        repeat(3) { if (node("Source chat") == null) scrollUp() }
        await("Source chat")
        tap("Source chat")
        await("Implement this plan?")

        result.putString(
            "result",
            "PASS: Role Model/Effort, Markdown Gates/Summary, Running Timeline, Stop Confirm Dialog, Step Drill-Down, Orchestrator Live Preview + Annotation Follow-Up + Checkpoints, Sidebar Hygiene, and Door 2 Handoff verified",
        )
        finish(-1, result)
    } catch (failure: Throwable) {
        result.putString("result", "FAIL ($stage): ${failure.javaClass.simpleName}: ${failure.message}")
        finish(0, result)
    }
}
