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
        assertTrue(caps.supports("orchestrator/run/cleanup"))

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
}
