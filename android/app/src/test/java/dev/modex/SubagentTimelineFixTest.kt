package dev.modex

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class SubagentTimelineFixTest {
    private fun activity(
        id: String,
        action: String,
        status: String,
        live: Boolean = false,
        targetId: String = "agy-sub:11111111-1111-4111-8111-111111111111",
        label: String = "CLI & TUI UX & Feature Auditor",
    ) = JSONObject(
        """{"threadId":"agy:parent","turnId":"turn-1","item":{"id":"$id","type":"agentActivity","action":"$action","live":$live,"targets":[{"id":"$targetId","label":"$label","status":"$status","openable":true}]}}""",
    )

    @Test
    fun disambiguatedSelfHealRunningReopensTimelineWhileExactReplayStaysDeduped() {
        val subId = "agy-sub:11111111-1111-4111-8111-111111111111"
        val initialStart = activity("$subId:running", "started", "running", live = true, targetId = subId)
        val completed = activity("$subId:completed", "completed", "completed", live = false, targetId = subId)
        val healedStart = activity("$subId:running:2", "started", "running", live = true, targetId = subId)

        var entries = updateChat(emptyList(), "item/started", initialStart)
        assertEquals("running", agentTimeline(entries, "turn-1", true).single().status)

        entries = updateChat(entries, "item/completed", completed)
        assertEquals("completed", agentTimeline(entries, "turn-1", true).single().status)

        // Exact wire replay of initialStart must remain deduplicated and NOT revert completed.
        val afterReplay = updateChat(entries, "item/started", initialStart)
        assertEquals("completed", agentTimeline(afterReplay, "turn-1", true).single().status)

        // Distinct disambiguated item ID from host self-heal transitions cleanly back to running.
        val afterHeal = updateChat(afterReplay, "item/started", healedStart)
        val healed = agentTimeline(afterHeal, "", true).single()
        assertEquals("running", healed.status)
        assertTrue(healed.milestones.contains("Started"))
    }

    @Test
    fun liveAgentActivityWithBlankTurnIdDuringWorkingShowsRunningImmediatelyWithoutOpeningChild() {
        val state = SessionState().apply { open("agy:parent") }
        state.event("turn/started", JSONObject("""{"threadId":"agy:parent","turn":{"id":"turn-1"}}"""))
        assertEquals(ExecutionPhase.WORKING, state.executionPhase)

        // Blank turnId + item/updated must still normalize turnId & live=true instead of being dropped.
        val subId = "agy-sub:22222222-2222-4222-8222-222222222222"
        val blankTurnStart = JSONObject(
            """{"threadId":"agy:parent","turnId":"","item":{"id":"$subId:running","type":"agentActivity","action":"started","targets":[{"id":"$subId","label":"Subagent B1","status":"running","openable":true}]}}""",
        )
        state.event("item/started", blankTurnStart)

        assertEquals(1, agentTimeline(state.messages, state.activeTurnId, true).count { it.isActiveAgent() })
        assertEquals(1, state.activeSubagentsCount)
        assertTrue(state.messages.last().agentActivity?.live == true)
        assertEquals("turn-1", state.messages.last().turnId)

        // Even before turn/started gives a turnId (local optimistic WORKING turn), blank turnId falls back to "live".
        val noTurnState = SessionState().apply { open("agy:parent-2") }
        noTurnState.sent(ChatEntry(id = "u1", role = "You", text = "Run subagent"))
        val blankTurnUpdate = JSONObject(
            """{"threadId":"agy:parent-2","item":{"id":"$subId:upd","type":"agentActivity","action":"started","targets":[{"id":"$subId","label":"Subagent B1","status":"running","openable":true}]}}""",
        )
        noTurnState.event("item/updated", blankTurnUpdate)

        assertEquals(1, agentTimeline(noTurnState.messages, noTurnState.activeTurnId, true).count { it.isActiveAgent() })
        assertEquals(1, noTurnState.activeSubagentsCount)
        assertEquals("live", noTurnState.messages.last().turnId)
        assertTrue(noTurnState.messages.last().agentActivity?.live == true)
    }

    @Test
    fun reconcileActivityAndLoadHistoryDuringWorkingNeverFlickerRunningSubagentToZero() {
        val state = SessionState().apply { open("agy:parent") }
        state.event("turn/started", JSONObject("""{"threadId":"agy:parent","turn":{"id":"turn-1"}}"""))
        val subId = "agy-sub:33333333-3333-4333-8333-333333333333"
        state.event("item/started", activity("$subId:running", "started", "running", live = true, targetId = subId))
        assertEquals(1, state.activeSubagentsCount)
        assertEquals(1, agentTimeline(state.messages, state.activeTurnId, true).count { it.isActiveAgent() })

        // Simulate observe() snapshot returning aged entries (live=false, different/blank turnId) while WORKING.
        val agedSnapshot = listOf(
            ChatEntry(id = "u1", role = "You", text = "Go", status = "inProgress", turnId = "turn-1"),
            ChatEntry(
                id = "$subId:running",
                role = "agent_activity",
                turnId = "older-turn",
                agentActivity = AgentActivity(
                    action = "started",
                    targets = listOf(AgentTarget(subId, "Subagent", "running", openable = true)),
                    live = false,
                ),
            ),
        )
        val ver = state.activityVersion("agy:parent")
        state.reconcileActivity(
            id = "agy:parent",
            active = true,
            turn = "turn-1",
            expected = ver,
            entries = agedSnapshot,
            executionPhaseRaw = "working",
        )
        assertEquals(1, state.activeSubagentsCount)

        // loadHistory called with the same observe() version (reconcile already bumped activityVersion)
        // must still preserve live=true on the active subagent in messages!
        state.loadHistory(
            id = "agy:parent",
            entries = agedSnapshot,
            active = true,
            expectedActivityVersion = ver,
            activeTurnId = "turn-1",
            executionPhaseRaw = "working",
        )
        assertEquals(1, state.activeSubagentsCount)
        assertEquals("running", agentTimeline(state.messages, state.activeTurnId, true).single().status)
        assertTrue(state.messages.last().agentActivity?.live == true)

        // loadHistory with matching version during WORKING also keeps running=1 and preserves live=true.
        val freshVer = state.activityVersion("agy:parent")
        state.loadHistory(
            id = "agy:parent",
            entries = agedSnapshot,
            active = true,
            expectedActivityVersion = freshVer,
            activeTurnId = "turn-1",
            executionPhaseRaw = "working",
        )
        assertEquals(1, state.activeSubagentsCount)
        assertEquals("running", agentTimeline(state.messages, state.activeTurnId, true).single().status)
        assertTrue(state.messages.last().agentActivity?.live == true)

        // HistoryCache.latest while busy preserves live=true on active/blank-turn entries on the returned snapshot
        // while keeping the stored cache entry aged ("unknown").
        val activeTurnSnapshot = listOf(
            ChatEntry(id = "u1", role = "You", text = "Go", status = "inProgress", turnId = "turn-1"),
            ChatEntry(
                id = "$subId:running",
                role = "agent_activity",
                turnId = "turn-1",
                agentActivity = AgentActivity(
                    action = "started",
                    targets = listOf(AgentTarget(subId, "Subagent", "running", openable = true)),
                    live = false,
                ),
            ),
        )
        val cache = HistoryCache()
        val cachedLive = cache.latest("agy:parent", activeTurnSnapshot, "", "rev-1", activeTurnId = "turn-1", busy = true)
        assertEquals("running", agentTimeline(cachedLive.entries, "turn-1", true).single().status)
        assertEquals("unknown", agentTimeline(cache.get("agy:parent")!!.entries, "", true).single().status)

        // Once the snapshot actually reports completed, it settles cleanly to 0 without staying stuck at 1.
        val completedSnapshot = agedSnapshot.dropLast(1) + ChatEntry(
            id = "$subId:completed",
            role = "agent_activity",
            turnId = "turn-1",
            agentActivity = AgentActivity(
                action = "completed",
                targets = listOf(AgentTarget(subId, "Subagent", "completed", openable = true)),
                live = false,
            ),
        )
        state.loadHistory(
            id = "agy:parent",
            entries = completedSnapshot,
            active = true,
            expectedActivityVersion = state.activityVersion("agy:parent"),
            activeTurnId = "turn-1",
            executionPhaseRaw = "working",
        )
        assertEquals(0, state.activeSubagentsCount)
        assertEquals("completed", agentTimeline(state.messages, state.activeTurnId, true).single().status)
    }
}
