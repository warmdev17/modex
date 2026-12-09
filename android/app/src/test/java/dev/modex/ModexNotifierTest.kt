package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ModexNotifierTest {
    @Test
    fun `cross-path SSH then Cloud Push deduplicates cleanly`() {
        val dedup = NotificationDeduplicator()
        val evSsh = PushNotificationEvent(
            eventId = "local:h_1:d1",
            hostId = "h_1",
            hostName = "arch",
            threadId = "thr_1",
            agent = "codex",
            kind = PUSH_KIND_DECISION_REQUIRED,
            decisionId = "d1",
            decisionKind = "approval",
            turnId = "turn_1",
            title = "Fix auth",
            timestampMs = 1700000001000L,
        )
        val evCloud = evSsh.copy(eventId = "h_1:inst:42")
        val key1 = canonicalDedupKey("h_1", evSsh)
        val key2 = canonicalDedupKey("h_1", evCloud)
        assertEquals(key1, key2)
        assertTrue(dedup.shouldAlert(key1))
        assertFalse(dedup.shouldAlert(key2))
    }

    @Test
    fun `resolved tombstone blocks delayed push resurrection`() {
        val dedup = NotificationDeduplicator()
        val key = canonicalDedupKey(
            "h_1",
            PushNotificationEvent("", "h_1", "arch", "thr_2", "antigravity", PUSH_KIND_DECISION_REQUIRED, decisionId = "dec_99"),
        )
        dedup.markResolved(key)
        assertTrue(dedup.isResolved(key))
        assertFalse(dedup.shouldAlert(key))
    }

    @Test
    fun `foreground suppression applies only when resumed on exact active thread`() {
        assertTrue(shouldSuppressNotification(true, "prof-1", "thr-1", "prof-1", "thr-1"))
        assertFalse(shouldSuppressNotification(false, "prof-1", "thr-1", "prof-1", "thr-1"))
        assertFalse(shouldSuppressNotification(true, "prof-1", "thr-2", "prof-1", "thr-1"))
        assertFalse(shouldSuppressNotification(true, "prof-2", "thr-1", "prof-1", "thr-1"))
        assertFalse(shouldSuppressNotification(true, "", "", "prof-1", "thr-1"))
    }

    @Test
    fun `lock screen formatting redacts chat title and sanitizes control characters`() {
        val ev = PushNotificationEvent(
            eventId = "e1",
            hostId = "h_1",
            hostName = "Work\nPC",
            threadId = "oc:ses_1",
            agent = "opencode",
            kind = PUSH_KIND_DECISION_REQUIRED,
            decisionId = "d1",
            decisionKind = "question",
            title = "Debug\u0000\tsecret auth flow",
            timestampMs = 1000L,
        )
        val (titleVisible, bodyVisible) = formatNotificationContent(ev, "Work\nPC", hideTitle = false)
        assertEquals("OpenCode needs an answer", titleVisible)
        assertEquals("Work PC · Debug secret auth flow", bodyVisible)

        val (titleHidden, bodyHidden) = formatNotificationContent(ev, "Work\nPC", hideTitle = true)
        assertEquals("OpenCode needs an answer", titleHidden)
        assertEquals("Work PC", bodyHidden)
        assertFalse(bodyHidden.contains("Debug"))
    }

    @Test
    fun `notificationIdForTag never collides with foreground service id 1`() {
        for (i in 0..500) {
            val id = notificationIdForTag("modex:dec:host:$i")
            assertTrue(id >= 1000 && id != 1)
        }
    }

    @Test
    fun `parse helpers filter interrupted subagents retrying errors and allow metadata events`() {
        assertNull(
            parseTurnCompletedEvent(
                "h_1",
                "arch",
                JSONObject("""{"threadId":"codex-1","turn":{"id":"t1","status":"interrupted"}}"""),
                "codex",
                "Title",
                1000L,
            ),
        )
        assertNull(
            parseTurnCompletedEvent(
                "h_1",
                "arch",
                JSONObject("""{"threadId":"agy-sub:123","turn":{"id":"t1","status":"completed"}}"""),
                "antigravity",
                "Title",
                1000L,
            ),
        )
        assertNull(
            parseTurnCompletedEvent(
                "h_1",
                "arch",
                JSONObject("""{"threadId":"oc-sub:ses_child","turn":{"id":"subagent","status":"completed"}}"""),
                "opencode",
                "Title",
                1000L,
            ),
        )
        assertNull(
            parsePushNotificationMap(
                mapOf(
                    "kind" to PUSH_KIND_TURN_COMPLETED,
                    "thread_id" to "oc-sub:ses_child",
                    "agent" to "opencode",
                ),
            ),
        )
        assertEquals(OPENCODE_AGENT, inferAgentFromThreadId("oc-sub:ses_child", "codex"))
        assertEquals(CLAUDE_AGENT, inferAgentFromThreadId("cc-sub:11111111-2222-4333-8444-555555555555:tu_1", "codex"))
        assertNull(
            parseTurnCompletedEvent(
                "h_1",
                "arch",
                JSONObject("""{"threadId":"cc-sub:11111111-2222-4333-8444-555555555555:tu_1","turn":{"id":"subagent","status":"completed"}}"""),
                "claude",
                "Explore subagent",
                1000L,
            ),
        )
        assertNull(
            parsePushNotificationMap(
                mapOf(
                    "kind" to PUSH_KIND_TURN_COMPLETED,
                    "thread_id" to "cc-sub:11111111-2222-4333-8444-555555555555:tu_1",
                    "agent" to "claude",
                ),
            ),
        )
        assertNull(
            parseTurnCompletedEvent(
                "h_1",
                "arch",
                JSONObject("""{"threadId":"cc-worker-1","is_subagent":true,"agent":"claude-code","turn":{"id":"t1","status":"completed"}}"""),
                "claude-code",
                "Subtask",
                1000L,
            ),
        )
        assertNull(
            parsePushNotificationMap(
                mapOf(
                    "kind" to PUSH_KIND_TURN_COMPLETED,
                    "thread_id" to "cc-worker-1",
                    "is_subagent" to "true",
                    "agent" to "claude-code",
                ),
            ),
        )
        val futureEv = parseTurnCompletedEvent(
            "h_1",
            "arch",
            JSONObject("""{"threadId":"cc:main","agent":"claude-code","turn":{"id":"t2","status":"completed"}}"""),
            "codex",
            "Refactor",
            1000L,
        )
        assertNotNull(futureEv)
        assertEquals("claude-code", futureEv!!.agent)
        assertEquals("Claude Code finished", formatNotificationContent(futureEv, "arch", hideTitle = false).first)
        assertNull(
            parseTurnFailedErrorEvent(
                "h_1",
                "arch",
                JSONObject("""{"threadId":"codex-1","turnId":"t1","willRetry":true,"error":{"message":"SECRET"}}"""),
                "codex",
                "Title",
                1000L,
            ),
        )
        val errEv = parseTurnFailedErrorEvent(
            "h_1",
            "arch",
            JSONObject("""{"threadId":"codex-1","turnId":"t1","willRetry":false,"error":{"message":"SECRET_API_KEY"}}"""),
            "codex",
            "My Chat",
            2000L,
        )
        assertNotNull(errEv)
        assertEquals(PUSH_KIND_TURN_FAILED, errEv!!.kind)
        assertFalse(errEv.title.contains("SECRET"))

        val mapEv = parsePushNotificationMap(
            mapOf(
                "event_id" to "h_1:inst:7",
                "host_id" to "h_1",
                "host_name" to "arch",
                "thread_id" to "agy:abc",
                "agent" to "antigravity",
                "kind" to PUSH_KIND_DECISION_REQUIRED,
                "decision_id" to "dec-7",
                "decision_kind" to "question",
                "title" to "Review " + "x".repeat(100),
                "timestamp_ms" to "1700000000000",
            ),
        )
        assertNotNull(mapEv)
        assertEquals(80, mapEv!!.title.length)
        assertEquals("question", mapEv.decisionKind)

        // Unscoped cc: event without an explicit "agent" field infers CLAUDE_AGENT from threadId prefix.
        val inferredCc = parseTurnCompletedEvent(
            "h_1",
            "arch",
            JSONObject("""{"threadId":"cc:11111111-2222-4333-8444-555555555555","turn":{"id":"t3","status":"completed"}}"""),
            "codex",
            "Claude session",
            3000L,
        )
        assertNotNull(inferredCc)
        assertEquals(CLAUDE_AGENT, inferredCc!!.agent)
        assertEquals("Claude Code finished", formatNotificationContent(inferredCc, "arch", hideTitle = false, lang = ResolvedLanguage.EN).first)
        assertEquals("Claude Code đã chạy xong", formatNotificationContent(inferredCc, "arch", hideTitle = false, lang = ResolvedLanguage.VI).first)
    }

    @Test
    fun `foreground other-session events route to in-app banner while background routes to heads-up`() {
        assertEquals(
            NotificationDelivery.SUPPRESS,
            resolveNotificationDelivery(true, "prof-1", "thr-1", "prof-1", "thr-1", inAppBannersEnabled = true),
        )
        assertEquals(
            NotificationDelivery.IN_APP_BANNER,
            resolveNotificationDelivery(true, "prof-1", "thr-1", "prof-1", "thr-2", inAppBannersEnabled = true),
        )
        assertEquals(
            NotificationDelivery.IN_APP_BANNER,
            resolveNotificationDelivery(true, "", "", "prof-1", "thr-2", inAppBannersEnabled = true),
        )
        assertEquals(
            NotificationDelivery.SYSTEM_HEADS_UP,
            resolveNotificationDelivery(true, "prof-1", "thr-1", "prof-1", "thr-2", inAppBannersEnabled = false),
        )
        assertEquals(
            NotificationDelivery.SYSTEM_HEADS_UP,
            resolveNotificationDelivery(false, "prof-1", "thr-1", "prof-1", "thr-2", inAppBannersEnabled = true),
        )
        assertEquals("modex_turn_updates_v2", TURN_UPDATES_CHANNEL_ID)
        assertNotEquals(LEGACY_TURN_UPDATES_CHANNEL_ID, TURN_UPDATES_CHANNEL_ID)
    }

    @Test
    fun `in-app banner queue deduplicates bounds and dismisses by thread or decision`() {
        val queue = InAppBannerQueue(maxQueued = 2)
        val b1 = InAppNotification(1L, "h1", "p1", "", "thr-a", "", "", CLAUDE_AGENT, PUSH_KIND_TURN_COMPLETED, "", "Claude finished", "arch · A")
        val b2 = InAppNotification(2L, "h1", "p1", "", "thr-b", "dec-1", "", CODEX_AGENT, PUSH_KIND_DECISION_REQUIRED, "approval", "Codex needs approval", "arch · B")
        val b3 = InAppNotification(3L, "h1", "p1", "", "thr-c", "", "", OPENCODE_AGENT, PUSH_KIND_TURN_FAILED, "", "OpenCode failed", "arch · C")

        assertEquals(b1, queue.enqueue(b1))
        assertEquals(b1, queue.enqueue(b2))
        // Exceeding maxQueued drops oldest (b1) and promotes b2.
        assertEquals(b2, queue.enqueue(b3))
        // Resolving dec-1 clears b2 and promotes b3.
        assertEquals(b3, queue.dismissForDecision("h1", "dec-1"))
        // Opening thr-c clears b3.
        assertNull(queue.dismissForThread("h1", "thr-c"))

        // Foreground decision banner is cleared when its turn completes via dismissDecisionsForTurn.
        val turnDec = InAppNotification(4L, "h1", "p1", "", "thr-d", "dec-2", turnId = "turn-9", agent = CODEX_AGENT, kind = PUSH_KIND_DECISION_REQUIRED, decisionKind = "approval", heading = "Codex needs approval", body = "arch · D")
        val otherTurn = InAppNotification(5L, "h1", "p1", "", "thr-d", "", turnId = "turn-9", agent = CODEX_AGENT, kind = PUSH_KIND_TURN_COMPLETED, decisionKind = "", heading = "Codex finished", body = "arch · D")
        assertEquals(turnDec, queue.enqueue(turnDec))
        assertEquals(turnDec, queue.enqueue(otherTurn))
        assertEquals(otherTurn, queue.dismissDecisionsForTurn("h1", "thr-d", "turn-9"))
    }
}
