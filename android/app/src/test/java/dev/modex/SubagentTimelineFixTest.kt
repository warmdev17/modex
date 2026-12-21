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
}
