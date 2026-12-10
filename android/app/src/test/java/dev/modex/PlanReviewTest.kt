package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class PlanReviewTest {
    @Test fun streamsPlanAndFinalItemIsAuthoritative() {
        var entries = updateChat(emptyList(), "item/plan/delta", JSONObject("""{"itemId":"plan","turnId":"turn","delta":"Draft"}"""))
        assertEquals("plan", entries.single().role)
        entries = updateChat(entries, "item/completed", JSONObject("""{"turnId":"turn","item":{"id":"plan","type":"plan","text":"Final plan"}}"""))
        assertEquals("Final plan",entries.single().text)
        assertEquals("plan",readChat(org.json.JSONArray().put(entries.single().toJson())).single().role)
    }
    @Test fun onlyLatestCompletedTurnOffersPlanActions() {
        val plan=ChatEntry("plan","plan","Implement feature",status="completed",turnId="turn")
        assertEquals("plan",pendingPlan(listOf(plan),false,emptySet())?.id)
        assertNull(pendingPlan(listOf(plan),true,emptySet()))
        assertNull(pendingPlan(listOf(plan,ChatEntry("user","You","Change this",turnId="next")),false,emptySet()))
        assertNull(pendingPlan(listOf(plan),false,setOf(planKey(plan))))
        assertNull(pendingPlan(listOf(plan.copy(status="interrupted")),false,emptySet()))
    }
    @Test fun nativePlanDeltaReachesSelectedSessionAndDoesNotCreateFakeBusyTurn() {
        val state=SessionState(); state.open("source")
        state.event("item/plan/delta",JSONObject("""{"threadId":"source","turnId":"turn","itemId":"plan","delta":"Plan"}"""))
        assertEquals("Plan",state.messages.single().text)
        assertFalse(state.busy)
        state.event("item/plan/delta",JSONObject("""{"threadId":"other","turnId":"turn","itemId":"plan","delta":"Hidden"}"""))
        assertEquals(1,state.messages.size)
    }
    @Test fun handledPlanSurvivesJsonAndFailedTurnDoesNotOfferImplementation() {
        val plan = ChatEntry("plan", "plan", "Plan", status = "completed", turnId = "turn", planHandled = true)
        val restored = readChat(org.json.JSONArray().put(plan.toJson()))
        assertTrue(restored.single().planHandled)
        assertNull(pendingPlan(restored, false, emptySet()))
        val state = SessionState(); state.open("source")
        state.event("turn/started", JSONObject("""{"threadId":"source","turn":{"id":"turn"}}"""))
        state.event("item/completed", JSONObject("""{"threadId":"source","turnId":"turn","item":{"id":"plan","type":"plan","text":"Plan"}}"""))
        state.event("turn/completed", JSONObject("""{"threadId":"source","turn":{"id":"turn","status":"interrupted"}}"""))
        assertFalse(state.busy)
        assertNull(pendingPlan(state.messages, false, emptySet()))
    }

    @Test fun antigravityPlanCardAppearsOnlyWhenIdleInPlanMode() {
        val user = ChatEntry("u1", "You", "Plan the redesign", status = "completed", turnId = "t1")
        val reply = ChatEntry("a1", "Codex", "## Plan\n1. Do step one.", status = "completed", turnId = "t1", planProposal = true)
        assertEquals("a1", pendingAntigravityPlan(listOf(user, reply), busy = false, handled = emptySet(), inPlanMode = true)?.id)
        assertNull(pendingAntigravityPlan(listOf(user, reply), busy = false, handled = emptySet(), inPlanMode = false))
        assertNull(pendingAntigravityPlan(listOf(user, reply), busy = true, handled = emptySet(), inPlanMode = true))
        assertNull(pendingAntigravityPlan(listOf(user, reply), busy = false, handled = setOf(planKey(reply)), inPlanMode = true))
        assertNull(pendingAntigravityPlan(listOf(user.copy(status = "inProgress"), reply), busy = false, handled = emptySet(), inPlanMode = true))
        assertNull(pendingAntigravityPlan(listOf(user, reply, ChatEntry("u2", "You", "Wait")), busy = false, handled = emptySet(), inPlanMode = true))

        val host = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_session_modes","workspace_files"]}"""))
        assertTrue(host.supports("plans/respond"))
        assertTrue(host.supports("workspace/files"))
    }

    @Test fun antigravityDefaultReplyNeverShowsPlanCardWhenTogglingToPlanMode() {
        val user = ChatEntry("u1", "You", "Hi", status = "completed", turnId = "t1")
        val defaultReply = ChatEntry("a1", "Codex", "Hello!", status = "completed", turnId = "t1", planProposal = false)
        assertNull(pendingAntigravityPlan(listOf(user, defaultReply), busy = false, handled = emptySet(), inPlanMode = true))

        // Streaming a Plan-mode turn marks planProposal = true on turn/completed when notification_context.pending_plan is present.
        val state = SessionState().apply { open("agy:1") }
        state.event("turn/started", JSONObject("""{"threadId":"agy:1","turn":{"id":"t2"}}"""))
        state.event("item/completed", JSONObject("""{"threadId":"agy:1","turnId":"t2","item":{"id":"u2","type":"userMessage","text":"Plan this"}}"""))
        state.event("item/completed", JSONObject("""{"threadId":"agy:1","turnId":"t2","item":{"id":"a2","type":"agentMessage","text":"Step 1\nStep 2"}}"""))
        state.event("turn/completed", JSONObject("""{"threadId":"agy:1","turn":{"id":"t2","status":"completed"},"notification_context":{"pending_plan":{"turn_id":"t2","item_id":"a2"}}}"""))
        assertEquals("a2", pendingAntigravityPlan(state.messages, busy = false, handled = emptySet(), inPlanMode = true)?.id)

        // Serialization round-trip preserves planProposal.
        val restored = readChat(org.json.JSONArray().put(defaultReply.toJson()).put(state.messages.last().toJson()))
        assertFalse(restored[0].planProposal)
        assertTrue(restored[1].planProposal)
    }
}
