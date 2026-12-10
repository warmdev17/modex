package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class HostActivityTest {
    @Test fun oneRowPerConversationWithWaitingFirst() {
        val decisions = listOf(JSONObject().put("thread_id", "review"), JSONObject().put("thread_id", "review"))
        val rows = hostActivity("laptop", setOf("working", "review"), decisions, mapOf("review" to "Fix login"))
        assertEquals(listOf("review", "working"), rows.map { it.threadId })
        assertEquals(2, rows.first().waiting)
        assertTrue(rows.first().running)
        assertEquals("Fix login", rows.first().title)
    }
    @Test fun idleHostHasNoActivityRows() {
        assertTrue(hostActivity("host", emptySet(), emptyList(), emptyMap()).isEmpty())
    }
    @Test fun sameThreadIdOnDifferentRemotesIsStillDistinct() {
        val a=hostActivity("a", setOf("thread"), emptyList(), emptyMap()).single()
        val b=hostActivity("b", setOf("thread"), emptyList(), emptyMap()).single()
        assertNotEquals(a.key, b.key)
        assertEquals("a", a.hostId)
        assertEquals("thread", a.threadId)
    }
    @Test fun unscopedQuestionIsNotAssignedToAnArbitraryConversation() {
        val rows=hostActivity("host", setOf("running"), listOf(JSONObject().put("decision_id", "question")), emptyMap())
        assertEquals("",rows.first().threadId)
        assertEquals(1,rows.first().waiting)
        assertEquals("running",rows.last().threadId)
    }

    @Test fun excludedThreadsHidesOrchestratorStepThreadsFromHostActivity() {
        val decisions = listOf(
            JSONObject().put("thread_id", "step-1").put("decision_id", "d1"),
            JSONObject().put("thread_id", "chat-1").put("decision_id", "d2"),
        )
        val rows = hostActivity(
            hostId = "host",
            running = setOf("step-1", "chat-1", "step-2"),
            decisions = decisions,
            titles = mapOf("chat-1" to "Main Chat"),
            excludedThreads = setOf("step-1", "step-2"),
        )
        assertEquals(listOf("chat-1"), rows.map { it.threadId })
        assertEquals(1, rows.single().waiting)
        assertTrue(rows.single().running)
    }
}
