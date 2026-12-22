package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test

class OrchestratorRunModelTest {
    @Test
    fun parsesOrchestratorRunsCapabilityAndSupportsMethods() {
        val frame = JSONObject()
            .put("backend", "codex")
            .put("capabilities", JSONArray(listOf("agent_accounts", "orchestrator_config", "orchestrator_runs")))
        val caps = BackendCapabilities.fromReady(frame)
        assertTrue(caps.orchestratorRuns)
        assertTrue(caps.supports("orchestrator/run/start"))
        assertTrue(caps.supports("orchestrator/run/list"))
        assertTrue(caps.supports("orchestrator/run/get"))
        assertTrue(caps.supports("orchestrator/run/approve"))
        assertTrue(caps.supports("orchestrator/run/cancel"))
        assertTrue(caps.supports("orchestrator/run/retry"))
        assertTrue(caps.supports("orchestrator/run/followup"))
        assertTrue(caps.supports("orchestrator/run/cleanup"))
        assertTrue(caps.supports("orchestrator/run/delete"))

        val oldCaps = BackendCapabilities.fromReady(
            JSONObject().put("backend", "codex").put("capabilities", JSONArray(listOf("agent_accounts"))),
        )
        assertFalse(oldCaps.orchestratorRuns)
        assertFalse(oldCaps.supports("orchestrator/run/start"))
    }

    @Test
    fun parsesDoor1AndDoor2RunWithStepsGatesAndEncoders() {
        val raw = JSONObject()
            .put("id", "orch_1122334455667788")
            .put("conversation_id", "conv_abc")
            .put("source_thread_id", "agy:src-1")
            .put("source_agent", "antigravity")
            .put("entry_mode", "handoff")
            .put("workspace", "/work/modex")
            .put("title", "Phase 4B workflow")
            .put("goal", "Ship multi-agent runner")
            .put("status", "awaiting_deploy_approval")
            .put("review_round", 2)
            .put("max_review_rounds", 3)
            .put("worktree_path", "/state/orchestrator-worktrees/orch_1122334455667788")
            .put("worktree_branch", "modex/orch-11223344")
            .put(
                "pending_gate",
                JSONObject()
                    .put("gate", "deploy_approval")
                    .put("step_id", "step-3")
                    .put("title", "Deploy approval")
                    .put("summary", "All tests green")
                    .put("prompted_at", 123456L),
            )
            .put(
                "steps",
                JSONArray(
                    listOf(
                        JSONObject()
                            .put("id", "step-1")
                            .put("role", "implementer")
                            .put("round", 1)
                            .put("agent", "codex")
                            .put("agent_label", "Codex")
                            .put("thread_id", "thr_impl_1")
                            .put("status", "completed")
                            .put("output", "Done"),
                        JSONObject()
                            .put("id", "step-2")
                            .put("role", "reviewer")
                            .put("round", 1)
                            .put("agent", "claude")
                            .put("agent_label", "Claude Code")
                            .put("thread_id", "cc:rev-1")
                            .put("status", "completed")
                            .put("verdict", "approved"),
                    ),
                ),
            )

        val run = readOrchestratorRun(raw)
        assertNotNull(run)
        assertEquals(OrchestratorRunStatus.AWAITING_DEPLOY_APPROVAL, run!!.status)
        assertTrue(run.isAwaitingApproval)
        assertFalse(run.isActive)
        assertEquals("deploy_approval", run.pendingGate?.gate)
        assertEquals(setOf("thr_impl_1", "cc:rev-1"), run.stepThreadIds)
        assertEquals("approved", run.steps[1].verdict)

        val listResult = JSONObject().put("data", JSONArray().put(raw))
        val runs = readOrchestratorRuns(listResult)
        assertEquals(1, runs.size)

        val startJson = encodeOrchestratorStartParams(
            goal = "  Build it  ",
            workspace = "/work/modex",
            sourceThreadId = "agy:src-1",
            planSummary = "1. Step A",
            skipPlanner = true,
            skipDeployer = true,
            maxReviewRounds = 3,
        )
        assertEquals("Build it", startJson.getString("goal"))
        assertTrue(startJson.getBoolean("skip_planner"))
        assertTrue(startJson.getBoolean("skip_deployer"))

        val approveJson = encodeOrchestratorApproveParams("orch_1122334455667788", "REVISE", "Fix edge case")
        assertEquals("revise", approveJson.getString("action"))
        assertEquals("Fix edge case", approveJson.getString("feedback"))
    }

    @Test
    fun extractsLatestAssistantSummaryForHandoff() {
        val entries = listOf(
            ChatEntry(id = "u1", role = "You", text = "Plan please"),
            ChatEntry(id = "a1", role = "Codex", text = "Draft response"),
            ChatEntry(id = "p1", role = "plan", text = "1. Edit A\n2. Test A"),
        )
        assertEquals("1. Edit A\n2. Test A", latestAssistantSummaryForHandoff(entries))
    }

    @Test
    fun door2SeparatesActiveFromTerminalRunsAndIdentifiesOrchestratorSteps() {
        val completedRun = OrchestratorRun(
            id = "orch_done",
            conversationId = "conv_1",
            sourceThreadId = "thr_chat_1",
            status = OrchestratorRunStatus.COMPLETED,
            steps = listOf(OrchestratorRunStep(id = "s1", role = "implementer", round = 1, agent = CODEX_AGENT, threadId = "step_done_1")),
        )
        val failedRun = completedRun.copy(id = "orch_fail", status = OrchestratorRunStatus.FAILED)
        val cancelledRun = completedRun.copy(id = "orch_cancel", status = OrchestratorRunStatus.CANCELLED)
        assertEquals(null, activeOrchestratorRunForThread(listOf(completedRun, failedRun, cancelledRun), "thr_chat_1"))
        assertEquals(null, activeOrchestratorRunForThread(listOf(completedRun, failedRun, cancelledRun), "conv_1"))

        val awaitingRun = OrchestratorRun(
            id = "orch_live",
            conversationId = "conv_1",
            sourceThreadId = "thr_chat_1",
            status = OrchestratorRunStatus.AWAITING_PLAN_APPROVAL,
            steps = listOf(OrchestratorRunStep(id = "s2", role = "planner", round = 1, agent = CODEX_AGENT, threadId = "step_live_1")),
        )
        assertEquals(awaitingRun, activeOrchestratorRunForThread(listOf(completedRun, awaitingRun), "thr_chat_1"))
        assertEquals(awaitingRun, activeOrchestratorRunForThread(listOf(completedRun, awaitingRun), "conv_1"))
        assertEquals(null, activeOrchestratorRunForThread(listOf(completedRun, awaitingRun), "thr_other"))

        assertTrue(isOrchestratorStepThread("step_live_1", emptySet(), listOf(awaitingRun)))
        assertTrue(isOrchestratorStepThread("step_known", setOf("step_known"), emptyList()))
        assertTrue(isOrchestratorStepThread("step_flag", emptySet(), emptyList(), explicitFlag = true))
        assertFalse(isOrchestratorStepThread("thr_chat_1", setOf("step_known"), listOf(awaitingRun)))
        assertEquals(awaitingRun, orchestratorRunForStepThread(listOf(completedRun, awaitingRun), "step_live_1"))
    }

    @Test
    fun stripsMarkdownFormatsDurationsComputesStagesAndFiltersSidebar() {
        val rawMd = "### Heading\n- **Updated** [index.html](file:///work/index.html) & `app.js`"
        assertEquals("Heading Updated index.html & app.js", stripMarkdownForPreview(rawMd))

        assertEquals("", formatElapsedDuration(0L))
        assertEquals("42s", formatElapsedDuration(42_500L))
        assertEquals("2m 05s", formatElapsedDuration(125_000L))
        assertEquals("1h 02m", formatElapsedDuration(3_720_000L))

        val (shortTrunc, shortHasMore) = truncateMarkdownPreview("Short line", maxChars = 50)
        assertEquals("Short line", shortTrunc)
        assertFalse(shortHasMore)

        val longText = "Line one\n[file.kt](file:///a/file.kt)\n" + "x".repeat(400)
        val (previewMd, hasMore) = truncateMarkdownPreview(longText, maxChars = 60)
        assertTrue(hasMore)
        assertTrue(previewMd.contains("[file.kt](file:///a/file.kt)"))

        // Fix 5 regression: single-line link crossing maxChars & open code fence must never leak raw links or leave unclosed ```.
        val singleLongLinkLine = "Introductory text followed by [checkout-route-index.html](file:///home/warmdev/Workspace/test-vibe-cp/index.html) and trailing explanation."
        val (safeSingle, singleTruncated) = truncateMarkdownPreview(singleLongLinkLine, maxChars = 42)
        assertTrue(singleTruncated)
        assertFalse("Must not leak raw unclosed markdown link: $safeSingle", safeSingle.contains("file:///") && !safeSingle.contains(")"))

        val fencedText = "```kotlin\nval a = 1\n" + "val b = 2\n".repeat(40)
        val (safeFence, fenceTruncated) = truncateMarkdownPreview(fencedText, maxChars = 30)
        assertTrue(fenceTruncated)
        val fenceCount = Regex("```").findAll(safeFence).count()
        assertEquals("Open code fence must be closed cleanly: $safeFence", 0, fenceCount % 2)

        // Fix 1 regression: after cleanup clears run.worktreePath, step file workspace falls back to parent repo workspace.
        val cleanedRun = OrchestratorRun(
            id = "orch_cleaned",
            conversationId = "conv_c",
            workspace = "/work/repo",
            worktreePath = "",
        )
        val wtStep = OrchestratorRunStep("s1", "implementer", 1, CODEX_AGENT, worktreePath = "/state/wt/orch_cleaned")
        assertEquals("/work/repo", orchestratorStepFileWorkspace(cleanedRun, wtStep))
        assertEquals("/state/wt/orch_cleaned", orchestratorStepFileWorkspace(cleanedRun.copy(worktreePath = "/state/wt/orch_cleaned"), wtStep))

        val runningRun = OrchestratorRun(
            id = "orch_stages",
            conversationId = "conv_1",
            sourceThreadId = "user-src-thread",
            status = OrchestratorRunStatus.RUNNING,
            skipDeployer = false,
            steps = listOf(
                OrchestratorRunStep("s1", "planner", 1, CODEX_AGENT, threadId = "step-t-1", status = OrchestratorStepStatus.COMPLETED),
                OrchestratorRunStep("s2", "implementer", 1, CLAUDE_AGENT, threadId = "step-t-2", status = OrchestratorStepStatus.RUNNING),
            ),
        )
        val stages = computePipelineStageStates(runningRun)
        assertEquals(
            listOf(
                "planner" to OrchestratorStageState.DONE,
                "implementer" to OrchestratorStageState.ACTIVE,
                "reviewer" to OrchestratorStageState.PENDING,
                "deployer" to OrchestratorStageState.PENDING,
            ),
            stages,
        )

        val filtered = filterSidebarThreads(
            threads = listOf("user-normal", "user-src-thread", "step-t-1", "step-t-2", "cached-step-3"),
            runs = listOf(runningRun),
            extraHiddenIds = setOf("cached-step-3", "user-src-thread"),
        )
        assertEquals(listOf("user-normal", "user-src-thread"), filtered)

        // Follow-up params encoding
        val directParams = encodeOrchestratorFollowUpParams("orch_1", "  fix spacing  ", replan = false)
        assertEquals("orch_1", directParams.getString("run_id"))
        assertEquals("fix spacing", directParams.getString("message"))
        assertFalse(directParams.has("replan"))

        val replanParams = encodeOrchestratorFollowUpParams("orch_1", "redesign card", replan = true)
        assertEquals("orch_1", replanParams.getString("run_id"))
        assertEquals("redesign card", replanParams.getString("message"))
        assertTrue(replanParams.getBoolean("replan"))

        // computePipelineStageStates slices only steps after the latest "user" follow-up step
        val followUpDirectRun = OrchestratorRun(
            id = "orch_fu_direct",
            conversationId = "conv_1",
            status = OrchestratorRunStatus.RUNNING,
            skipDeployer = false,
            brief = OrchestratorHandoffBrief(skipPlanner = true),
            steps = listOf(
                OrchestratorRunStep("step-1", "planner", 1, CODEX_AGENT, status = OrchestratorStepStatus.COMPLETED),
                OrchestratorRunStep("step-2", "implementer", 1, CLAUDE_AGENT, status = OrchestratorStepStatus.COMPLETED),
                OrchestratorRunStep("step-3", "reviewer", 1, CODEX_AGENT, status = OrchestratorStepStatus.COMPLETED, verdict = "approved"),
                OrchestratorRunStep("step-4", "deployer", 1, OPENCODE_AGENT, status = OrchestratorStepStatus.COMPLETED),
                OrchestratorRunStep("step-5", "user", 0, agent = "", output = "Make padding tighter", status = OrchestratorStepStatus.COMPLETED),
                OrchestratorRunStep("step-6", "implementer", 1, CLAUDE_AGENT, status = OrchestratorStepStatus.RUNNING),
            ),
        )
        assertEquals(
            listOf(
                "planner" to OrchestratorStageState.DONE,
                "implementer" to OrchestratorStageState.ACTIVE,
                "reviewer" to OrchestratorStageState.PENDING,
                "deployer" to OrchestratorStageState.PENDING,
            ),
            computePipelineStageStates(followUpDirectRun),
        )

        val followUpReplanGateRun = followUpDirectRun.copy(
            status = OrchestratorRunStatus.AWAITING_PLAN_APPROVAL,
            brief = OrchestratorHandoffBrief(skipPlanner = false),
            steps = followUpDirectRun.steps.dropLast(1) + listOf(
                OrchestratorRunStep("step-6", "planner", 1, CODEX_AGENT, status = OrchestratorStepStatus.COMPLETED),
            ),
        )
        assertEquals(
            listOf(
                "planner" to OrchestratorStageState.GATE,
                "implementer" to OrchestratorStageState.PENDING,
                "reviewer" to OrchestratorStageState.PENDING,
                "deployer" to OrchestratorStageState.PENDING,
            ),
            computePipelineStageStates(followUpReplanGateRun),
        )
    }

    @Test
    fun parsesTokenUsageFormatsCompactCountersAndBudgetApprovalStatus() {
        assertEquals("0", formatCompactTokens(0L))
        assertEquals("850", formatCompactTokens(850L))
        assertEquals("48.2k", formatCompactTokens(48_200L))
        assertEquals("250k", formatCompactTokens(250_000L))
        assertEquals("1M", formatCompactTokens(999_999L))
        assertEquals("1.2M", formatCompactTokens(1_200_000L))
        assertEquals("~18.4k", formatCompactTokens(18_400L, estimated = true))

        val exactUsage = OrchestratorTokenUsage(
            inputTokens = 18_000L,
            cachedInputTokens = 30_000L,
            cacheWriteTokens = 2_000L,
            outputTokens = 4_000L,
            totalTokens = 54_000L,
        )
        assertEquals(60, exactUsage.cacheHitPercent)
        assertEquals(null, exactUsage.copy(estimated = true).cacheHitPercent)

        val raw = JSONObject()
            .put("id", "orch_budget_1")
            .put("conversation_id", "conv_b")
            .put("status", "awaiting_budget_approval")
            .put("reuse_role_threads", true)
            .put("soft_token_budget", 250_000L)
            .put("budget_alert_count", 1)
            .put(
                "token_usage",
                JSONObject()
                    .put("input_tokens", 100_000L)
                    .put("cached_input_tokens", 150_000L)
                    .put("output_tokens", 12_000L)
                    .put("total_tokens", 262_000L),
            )
            .put(
                "pending_gate",
                JSONObject()
                    .put("gate", "budget_approval")
                    .put("title", "Token budget threshold reached")
                    .put("summary", "Spent 262k tokens"),
            )
            .put(
                "steps",
                JSONArray().put(
                    JSONObject()
                        .put("id", "step-2")
                        .put("role", "implementer")
                        .put("round", 2)
                        .put("agent", "codex")
                        .put("reused_thread", true)
                        .put("status", "completed")
                        .put(
                            "usage",
                            JSONObject()
                                .put("input_tokens", 8_100L)
                                .put("cached_input_tokens", 5_200L)
                                .put("output_tokens", 920L)
                                .put("total_tokens", 14_220L),
                        ),
                ),
            )

        val run = readOrchestratorRun(raw)!!
        assertEquals(OrchestratorRunStatus.AWAITING_BUDGET_APPROVAL, run.status)
        assertTrue(run.isAwaitingApproval)
        assertFalse(run.isTerminal)
        assertTrue(run.reuseRoleThreads)
        assertEquals(250_000L, run.softTokenBudget)
        assertEquals(1, run.budgetAlertCount)
        assertEquals(262_000L, run.tokenUsage.totalTokens)
        assertEquals(60, run.tokenUsage.cacheHitPercent)
        assertTrue(run.steps[0].reusedThread)
        assertEquals(14_220L, run.steps[0].usage?.totalTokens)
    }

    @Test
    fun parsesStepAttachmentsOnUserFollowUpSteps() {
        val raw = JSONObject()
            .put("id", "orch_att_1")
            .put("conversation_id", "")
            .put("workspace", "/work/app")
            .put("status", "running")
            .put(
                "steps",
                JSONArray().put(
                    JSONObject()
                        .put("id", "step-3")
                        .put("role", "user")
                        .put("round", 0)
                        .put("agent", "")
                        .put("status", "completed")
                        .put("output", "Fix button contrast")
                        .put(
                            "attachments",
                            JSONArray()
                                .put(JSONObject().put("path", "/tmp/shot.png").put("kind", "image"))
                                .put(JSONObject().put("path", "/work/app/notes.txt").put("kind", "other")),
                        ),
                ),
            )

        val run = readOrchestratorRun(raw)!!
        assertEquals(2, run.steps[0].attachments.size)
        assertEquals(OrchestratorStepAttachment("/tmp/shot.png", "image"), run.steps[0].attachments[0])
        assertEquals(OrchestratorStepAttachment("/work/app/notes.txt", "file"), run.steps[0].attachments[1])
    }

    @Test
    fun deleteRunResponseAndDeletedEventRemoveRunAndClearActiveScopes() {
        var nextReqId = 1L
        val sent = mutableListOf<Triple<Long, String, JSONObject>>()
        var previewCleared = 0
        var checkpointCleared = 0
        val holder = OrchestratorStateHolder(
            isConnected = { true },
            backendCapabilities = {
                BackendCapabilities.LegacyCodex.copy(orchestratorRuns = true)
            },
            selectedThread = { "" },
            selectedWorkspace = { "/work/repo" },
            sessionAgent = { CODEX_AGENT },
            onRequest = { method, params, _ ->
                val id = nextReqId++
                sent.add(Triple(id, method, params))
                id
            },
            onPruneSessionThreads = {},
            onLeaveSessionOnAccountSwitch = {},
            onRefreshThreadsAfterAccountSwitch = {},
            onResetCatalogueCache = {},
            onRefreshAgentsCatalogue = {},
            onLoadRoleModels = { _, _ -> },
            onBindOrchestratorScope = {},
            onClearPreviewRunId = { previewCleared++ },
            onClearCheckpointRunId = { checkpointCleared++ },
            onFailPreviewAnnotation = {},
            onMarkPreviewAnnotationSent = {},
            onOrchestratorRunUpdatedEvent = { _, _ -> },
        )

        val run1 = JSONObject()
            .put("id", "orch_1111111111111111")
            .put("workspace", "/work/repo")
            .put("status", "failed")
            .put("updated_at", 200L)
        val run2 = JSONObject()
            .put("id", "orch_2222222222222222")
            .put("workspace", "/work/repo")
            .put("status", "completed")
            .put("updated_at", 100L)

        holder.onEvent("orchestrator/run/updated", JSONObject().put("run", run1))
        holder.onEvent("orchestrator/run/updated", JSONObject().put("run", run2))
        holder.openRun("orch_1111111111111111")
        sent.clear()

        holder.deleteRun("orch_1111111111111111")
        assertEquals(1, sent.size)
        assertEquals("orchestrator/run/delete", sent[0].second)
        assertEquals("orch_1111111111111111", sent[0].third.getString("run_id"))
        assertTrue(holder.orchestratorRunActionBusy)

        val req = holder.takeRequest(sent[0].first)
        holder.applyResponse(
            "orchestrator/run/delete",
            req,
            JSONObject().put("result", JSONObject().put("deleted", true).put("run_id", "orch_1111111111111111")),
        )
        assertFalse(holder.orchestratorRunActionBusy)
        assertEquals(listOf("orch_2222222222222222"), holder.orchestratorRuns.map { it.id })
        assertEquals("", holder.activeOrchestratorRunId)
        assertEquals(1, previewCleared)
        assertEquals(1, checkpointCleared)

        // Event-driven deletion removes remaining run even without RPC initiated by this client.
        holder.openRun("orch_2222222222222222")
        holder.onEvent("orchestrator/run/deleted", JSONObject().put("run_id", "orch_2222222222222222"))
        assertTrue(holder.orchestratorRuns.isEmpty())
        assertEquals("", holder.activeOrchestratorRunId)
        assertEquals(2, previewCleared)
        assertEquals(2, checkpointCleared)
    }
}
