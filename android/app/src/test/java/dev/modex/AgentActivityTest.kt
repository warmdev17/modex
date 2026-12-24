package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class AgentActivityTest {
    private fun activity(id: String, action: String, targets: String, thread: String = "chat", turn: String = "turn") =
        JSONObject("""{"threadId":"$thread","turnId":"$turn","item":{"id":"$id","type":"agentActivity","action":"$action","targets":$targets}}""")

    @Test fun invocationCompletionDoesNotClaimSubagentCompleted() {
        val frame = activity("invoke", "completed", """[{"id":"agy-call:one","label":"Reviewer","status":"invocationCompleted"}]""")
        val timeline = agentTimeline(updateChat(emptyList(), "item/completed", frame), "", true).single()
        assertEquals("invocationCompleted", timeline.status)
        assertEquals(listOf("Invocation completed"), timeline.milestones)
    }

    @Test fun antigravityAndOpenCodeOpenTranscriptBackedSubagentsOnly() {
        assertTrue(canOpenAgentConversation(ANTIGRAVITY_AGENT, "agy-sub:cd110583-6297-4ec0-a4d2-5a86b1bbec72"))
        assertFalse(canOpenAgentConversation(ANTIGRAVITY_AGENT, "agy-call:deadbeef"))
        assertTrue(canOpenAgentConversation(OPENCODE_AGENT, "oc-sub:ses_child_1"))
        assertFalse(canOpenAgentConversation(OPENCODE_AGENT, "oc-call:tool_1"))
        assertFalse(canOpenAgentConversation(OPENCODE_AGENT, "raw-child"))
        assertTrue(canOpenAgentConversation(CODEX_AGENT, "child-thread"))
        val sample = listOf(AgentTimeline("oc-sub:ses_child_1", "explore", "running", listOf("Started")))
        assertTrue(showAgentActivityButton(OPENCODE_AGENT, sample))
        assertTrue(showAgentActivityButton(ANTIGRAVITY_AGENT, sample))
        assertTrue(showAgentActivityButton(CODEX_AGENT, sample))
        assertFalse(showAgentActivityButton(OPENCODE_AGENT, emptyList()))
    }

    @Test fun liveAndHistoryShareAnIsolatedTimelineWithoutDoubleCounting() {
        val state = SessionState().apply { open("chat") }
        val start = activity("spawn", "started", """[{"id":"one","label":"reviewer","status":"running"},{"id":"two","status":"running"}]""")
        state.event("turn/started", JSONObject("""{"threadId":"chat","turn":{"id":"turn"}}"""))
        state.event("item/started", start)
        state.event("item/completed", start)
        state.event("item/completed", activity("elsewhere", "started", """[{"id":"foreign","status":"running"}]""", thread = "other"))
        assertEquals(2, agentTimeline(state.messages, "turn", true).count { it.status == "running" })
        state.event("item/completed", activity("follow", "interacted", """[{"id":"one"}]"""))
        state.event("turn/completed", JSONObject("""{"threadId":"chat","turn":{"id":"turn","status":"completed"}}"""))
        state.event("item/completed", activity("done", "completed", """[{"id":"one","status":"completed"}]"""))
        state.event("item/completed", activity("wait", "waited", """[{"id":"two","status":"errored"}]"""))
        state.event("item/started", start)
        val completed = agentTimeline(state.messages, "", true)
        assertEquals(listOf("reviewer", "Agent two"), completed.map { it.label })
        assertEquals(listOf("completed", "errored"), completed.map { it.status })
        assertEquals(listOf("Started", "Interaction", "Completed"), completed[0].milestones)
        assertEquals(listOf("Started", "Error"), completed[1].milestones)

        val history = readChat(JSONArray().apply { state.messages.forEach { put(it.toJson()) } })
        assertEquals(completed, agentTimeline(mergeHistoryEntries(history, state.messages), "", true))
        state.open("other")
        assertTrue(agentTimeline(state.messages, "", true).isEmpty())
        state.reset()
        assertTrue(state.messages.isEmpty())
    }

    @Test fun loadingEarlierHistoryDoesNotRenameAnUnnamedAgent() {
        val older = updateChat(emptyList(), "item/completed", activity("old", "started", """[{"id":"older","status":"running"}]"""))
        val recent = updateChat(emptyList(), "item/completed", activity("new", "started", """[{"id":"recent","status":"running"}]"""))
        assertEquals(agentTimeline(recent, "turn", true).single().label,
            agentTimeline(mergeHistoryEntries(older, recent), "turn", true).last().label)
    }

    @Test fun unfinishedCachedObservationsAreUnknownUntilAnActiveTurnIsConfirmed() {
        val frame = activity("spawn", "started", """[{"id":"one","status":"running"}]""")
        val live = updateChat(emptyList(), "item/completed", frame)
        assertEquals("running", agentTimeline(live, "", true).single().status)
        val cache = HistoryCache()
        cache.remember("chat", CachedHistory(live, "", ""))
        assertEquals("unknown", agentTimeline(cache.get("chat")!!.entries, "", true).single().status)
        val history = readChat(JSONArray().put(JSONObject().put("id", "spawn").put("role", "agent_activity")
            .put("turn_id", "turn").put("activity_item", frame.getJSONObject("item"))))
        assertEquals("running", agentTimeline(history, "turn", true).single().status)
        assertEquals("unknown", agentTimeline(history, "", true).single().status)
        assertEquals("unknown", agentTimeline(history, "turn", false).single().status)
    }

    @Test fun liveVerifiedHistorySubagentShowsRunningWhileParentIsIdleUntilCachedOrDisconnected() {
        val item = JSONObject("""{"action":"started","live":true,"targets":[{"id":"oc-sub:ses_child","label":"reviewer · Deep review","status":"running"}]}""")
        val entries = readChat(JSONArray().put(JSONObject().put("id", "oc-sub:ses_child:activity").put("role", "agent_activity").put("activity_item", item)))
        // Fresh threads/read with live=true keeps status running even when parent activeTurn is empty.
        assertEquals("running", agentTimeline(entries, "", true).single().status)
        // Disconnected still downgrades to unknown.
        assertEquals("unknown", agentTimeline(entries, "", false).single().status)
        // Serializing for disk cache or storing in HistoryCache drops live=true so stale cached state stays unknown.
        assertFalse(entries.single().agentActivity!!.toJson().has("live"))
        val cache = HistoryCache()
        val returned = cache.latest("parent", entries, "", "rev-1")
        assertEquals("running", agentTimeline(returned.entries, "", true).single().status)
        assertEquals("unknown", agentTimeline(cache.get("parent")!!.entries, "", true).single().status)
        // Repeating threads/read with the same revision preserves live=true on returned snapshot while keeping cache aged.
        val refreshed = cache.latest("parent", entries, "", "rev-1")
        assertEquals("running", agentTimeline(refreshed.entries, "", true).single().status)
        assertEquals("unknown", agentTimeline(cache.get("parent")!!.entries, "", true).single().status)
    }

    @Test fun agentTargetHonorsExplicitOpenableWithoutPrefixSniffing() {
        val item = JSONObject("""{"action":"started","live":true,"targets":[
            {"id":"cc-worker:1","label":"Claude worker","status":"running","openable":true},
            {"id":"oc-sub:blocked","label":"Blocked","status":"running","openable":false}
        ]}""")
        val entries = readChat(JSONArray().put(JSONObject().put("id", "act-1").put("role", "agent_activity").put("activity_item", item)))
        val timeline = agentTimeline(entries, "turn-1", true)
        assertEquals(2, timeline.size)
        assertTrue(canOpenAgentConversation("claude-code", timeline[0]))
        assertFalse(canOpenAgentConversation(OPENCODE_AGENT, timeline[1]))
    }

    @Test fun summaryEntryReconcilesStateWithoutAppendingDuplicateStartedMilestone() {
        val chronological = listOf(
            ChatEntry(
                id = "agy-sub:1:running",
                role = "agent_activity",
                text = "",
                agentActivity = AgentActivity("started", listOf(AgentTarget("agy-sub:1", "Reviewer", "running", openable = true))),
            ),
            ChatEntry(
                id = "agy-sub:1:completed",
                role = "agent_activity",
                text = "",
                agentActivity = AgentActivity("completed", listOf(AgentTarget("agy-sub:1", "Reviewer", "completed", openable = true))),
            ),
            // Trailing carried-over summary from latest page even if action says "started".
            ChatEntry(
                id = "agy-sub:1:summary:completed",
                role = "agent_activity",
                text = "",
                agentActivity = AgentActivity("started", listOf(AgentTarget("agy-sub:1", "Reviewer", "completed", openable = true))),
            ),
        )
        val merged = agentTimeline(chronological, "", true).single()
        assertEquals("completed", merged.status)
        assertEquals(listOf("Started", "Completed"), merged.milestones)

        // When only a carried-over summary exists (older page not yet loaded), milestones still populate cleanly.
        val summaryOnly = agentTimeline(
            listOf(
                ChatEntry(
                    id = "agy-sub:2:summary:running",
                    role = "agent_activity",
                    text = "",
                    agentActivity = AgentActivity("started", listOf(AgentTarget("agy-sub:2", "Worker", "running", openable = true)), live = true),
                ),
            ),
            "",
            true,
        ).single()
        assertEquals("running", summaryOnly.status)
        assertEquals(listOf("Started"), summaryOnly.milestones)
    }

    @Test fun partitionAgentActivityPinsRunningNewestFirstAndFoldsOlderFinished() {
        val agents = listOf(
            AgentTimeline("d1", "Done 1", "completed", listOf("Completed")),
            AgentTimeline("r1", "Run 1", "running", listOf("Started")),
            AgentTimeline("d2", "Done 2", "errored", listOf("Error")),
            AgentTimeline("d3", "Done 3", "invocationCompleted", listOf("Invocation completed")),
            AgentTimeline("d4", "Done 4", "completed", listOf("Completed")),
            AgentTimeline("p1", "Pending 1", "pendingInit", listOf("Starting")),
            AgentTimeline("d5", "Done 5", "unknown", listOf("Status unknown")),
            AgentTimeline("d6", "Done 6", "completed", listOf("Completed")),
            AgentTimeline("d7", "Done 7", "completed", listOf("Completed")),
        )

        val allCollapsed = partitionAgentActivity(agents, AgentActivityFilter.ALL, showAllFinished = false)
        assertEquals(9, allCollapsed.totalCount)
        assertEquals(2, allCollapsed.runningCount)
        assertEquals(7, allCollapsed.doneCount)
        assertEquals(listOf("p1", "r1", "d7", "d6", "d5", "d4", "d3"), allCollapsed.visibleAgents.map { it.id })
        assertEquals(2, allCollapsed.hiddenCount)
        assertFalse(allCollapsed.canCollapse)

        val allExpanded = partitionAgentActivity(agents, AgentActivityFilter.ALL, showAllFinished = true)
        assertEquals(listOf("p1", "r1", "d7", "d6", "d5", "d4", "d3", "d2", "d1"), allExpanded.visibleAgents.map { it.id })
        assertEquals(0, allExpanded.hiddenCount)
        assertTrue(allExpanded.canCollapse)

        val runningOnly = partitionAgentActivity(agents, AgentActivityFilter.RUNNING, showAllFinished = false)
        assertEquals(listOf("p1", "r1"), runningOnly.visibleAgents.map { it.id })
        assertEquals(0, runningOnly.hiddenCount)
        assertFalse(runningOnly.canCollapse)

        val doneCollapsed = partitionAgentActivity(agents, AgentActivityFilter.DONE, showAllFinished = false)
        assertEquals(listOf("d7", "d6", "d5", "d4", "d3"), doneCollapsed.visibleAgents.map { it.id })
        assertEquals(2, doneCollapsed.hiddenCount)
        assertFalse(doneCollapsed.canCollapse)

        val doneExpanded = partitionAgentActivity(agents, AgentActivityFilter.DONE, showAllFinished = true)
        assertEquals(listOf("d7", "d6", "d5", "d4", "d3", "d2", "d1"), doneExpanded.visibleAgents.map { it.id })
        assertEquals(0, doneExpanded.hiddenCount)
        assertTrue(doneExpanded.canCollapse)
    }
}
