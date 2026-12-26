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
    fun `alert notification groups stay isolated from ongoing foreground service`() {
        val decGroup = alertNotificationGroupKey("modex:dec:host:1")
        val turnGroup = alertNotificationGroupKey("modex:turn:host:t1")
        assertTrue(decGroup != CONNECTION_NOTIFICATION_GROUP)
        assertTrue(turnGroup != CONNECTION_NOTIFICATION_GROUP)
        assertTrue(decGroup != turnGroup)
        assertTrue(alertNotificationGroupKey("   ") != CONNECTION_NOTIFICATION_GROUP)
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
        assertEquals("modex_turn_updates_v3", TURN_UPDATES_CHANNEL_ID)
        assertEquals("modex_turn_updates_v2", LEGACY_TURN_UPDATES_V2_CHANNEL_ID)
        assertNotEquals(LEGACY_TURN_UPDATES_CHANNEL_ID, TURN_UPDATES_CHANNEL_ID)
        assertNotEquals(LEGACY_TURN_UPDATES_V2_CHANNEL_ID, TURN_UPDATES_CHANNEL_ID)
        assertEquals("modex_action_required_v2", ACTION_REQUIRED_CHANNEL_ID)
        assertEquals("modex_action_required", LEGACY_ACTION_REQUIRED_CHANNEL_ID)
        assertTrue(NotificationPrefs().sound)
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

    @Test
    fun `notification context parsing and OS action planning cover plan, question, approval, queued, and privacy`() {
        val turnParams = JSONObject(
            """
            {
              "threadId":"thr-1",
              "turn":{"id":"turn-1","status":"completed"},
              "notification_context":{
                "workspace":"/repo/app",
                "reply_supported":true,
                "preview":"Line1\nLine2",
                "pending_plan":{"turn_id":"turn-1","item_id":"plan-9"},
                "queued_questions":{
                  "item_id":"msg-8",
                  "questions":[{"title":"Pick target","options":["Android","Go"]}]
                }
              }
            }
            """.trimIndent(),
        )
        val parsed = parseNotificationContext(turnParams)
        assertEquals("/repo/app", parsed.workspace)
        assertTrue(parsed.replySupported)
        assertEquals("Line1 Line2", parsed.preview)
        assertEquals(PendingPlanMeta("turn-1", "plan-9"), parsed.pendingPlan)
        assertEquals("msg-8", parsed.queuedItemId)
        assertEquals(1, parsed.queuedQuestions.size)

        val completedEv = PushNotificationEvent("e1", "h1", "arch", "thr-1", CODEX_AGENT, PUSH_KIND_TURN_COMPLETED, turnId = "turn-1")

        // 1. Remote push MUST emit 0 OS actions.
        assertEquals(emptyList<OsNotificationAction>(), planOsNotificationActions(completedEv, null, parsed, isRemotePush = true, lang = ResolvedLanguage.VI))

        // 2. Plan turns get exact 3 localized pills (Implement / New chat / Stay in Plan).
        val planActions = planOsNotificationActions(completedEv, null, parsed, isRemotePush = false, lang = ResolvedLanguage.VI)
        assertEquals(listOf("Thực thi", "Phiên mới", "Giữ Plan"), planActions.map { it.label })
        assertTrue(planActions.all { !it.isReply })

        // 3. Queued question with 2 options -> 2 pills + 1 Direct Reply ("Trả lời…").
        val queuedOnly = parsed.copy(pendingPlan = null)
        val queuedActions = planOsNotificationActions(completedEv, null, queuedOnly, isRemotePush = false, lang = ResolvedLanguage.VI)
        assertEquals(3, queuedActions.size)
        assertEquals(listOf("Android", "Go", "Trả lời…"), queuedActions.map { it.label })
        assertTrue(queuedActions[2].isReply)
        assertEquals(listOf("Android", "Go"), queuedActions[2].replyChoices)

        // 4. Plain completed turn -> 1 Direct Reply ("Nhắn tiếp").
        val replyOnly = NotificationContextMeta(workspace = "/repo/app", replySupported = true, preview = "Done editing.")
        val replyActions = planOsNotificationActions(completedEv, null, replyOnly, isRemotePush = false, lang = ResolvedLanguage.VI)
        assertEquals(1, replyActions.size)
        assertTrue(replyActions[0].isReply)
        assertEquals("Nhắn tiếp", replyActions[0].label)

        // 5. Blocking question (free text) -> 1 Direct Reply; multi-question -> 0 actions.
        val freeQuestionEv = PushNotificationEvent("e2", "h1", "arch", "thr-1", CODEX_AGENT, PUSH_KIND_DECISION_REQUIRED, decisionId = "dec-q", decisionKind = "question")
        val freeQParams = JSONObject("""{"decision_id":"dec-q","thread_id":"thr-1","method":"item/tool/requestUserInput","context":{"questions":[{"id":"q1","question":"Which port?"}]}}""")
        val freeQActions = planOsNotificationActions(freeQuestionEv, freeQParams, NotificationContextMeta(), isRemotePush = false, lang = ResolvedLanguage.EN)
        assertEquals(1, freeQActions.size)
        assertEquals("Reply", freeQActions[0].label)
        assertTrue(freeQActions[0].isReply)

        val multiQParams = JSONObject("""{"decision_id":"dec-q2","thread_id":"thr-1","method":"item/tool/requestUserInput","context":{"questions":[{"id":"q1","question":"A?"},{"id":"q2","question":"B?"}]}}""")
        assertEquals(emptyList<OsNotificationAction>(), planOsNotificationActions(freeQuestionEv, multiQParams, NotificationContextMeta(), isRemotePush = false, lang = ResolvedLanguage.EN))

        // 6. Shell approval -> Allow once + Decline + body command; File change approval -> NEVER offers Allow!
        val approvalEv = PushNotificationEvent("e3", "h1", "arch", "thr-1", CODEX_AGENT, PUSH_KIND_DECISION_REQUIRED, decisionId = "dec-cmd", decisionKind = "approval")
        val shellParams = JSONObject("""{"decision_id":"dec-cmd","thread_id":"thr-1","method":"item/commandExecution/requestApproval","context":{"command":"git status","availableDecisions":["accept","decline","cancel"]}}""")
        val shellActions = planOsNotificationActions(approvalEv, shellParams, NotificationContextMeta(), isRemotePush = false, lang = ResolvedLanguage.VI)
        assertEquals(listOf("Cho phép", "Từ chối", "Hủy"), shellActions.map { it.label })
        assertTrue(notificationBodyDetail(approvalEv, shellParams, NotificationContextMeta(), ResolvedLanguage.VI).contains("git status"))

        val fileParams = JSONObject("""{"decision_id":"dec-file","thread_id":"thr-1","method":"item/fileChange/requestApproval","context":{"reason":"Write build.gradle","availableDecisions":["accept","decline"]}}""")
        val fileActions = planOsNotificationActions(approvalEv.copy(decisionId = "dec-file"), fileParams, NotificationContextMeta(), isRemotePush = false, lang = ResolvedLanguage.VI)
        assertEquals(listOf("Từ chối"), fileActions.map { it.label })

        // 7. Lock-screen hideTitle keeps heading generic and hides preview/command.
        val (_, hiddenBody) = formatNotificationContent(approvalEv, "arch", hideTitle = true, lang = ResolvedLanguage.VI, decParams = shellParams)
        assertFalse(hiddenBody.contains("git status"))

        // 8. Pending action store: single-use consume invalidates sibling buttons on the same tag.
        val store = PendingNotificationActionStore(maxEntries = 10)
        val a1 = RegisteredNotificationAction("tok-1", "modex:turn:h1:thr-1", 10, ACTION_REQUIRED_CHANNEL_ID, null, "H", "p1", "", "h1", "thr-1", CODEX_AGENT, "", ResolvedLanguage.VI, planActions[0])
        val a2 = a1.copy(token = "tok-2", osAction = planActions[1])
        store.register(listOf(a1, a2))
        assertEquals(a1, store.consume("tok-1"))
        assertNull(store.consume("tok-1"))
        assertNull(store.consume("tok-2"))

        // 9. Blocking question Direct Reply: exact option label uses questionId + option.value, custom text uses otherId.
        val nativeQContext = JSONObject(
            """
            {
              "availableDecisions":["cancel"],
              "questions":[
                {
                  "id":"choice_key",
                  "otherId":"custom_key",
                  "question":"Choose?",
                  "options":[{"label":"Fast mode","value":"fast_v1"}]
                }
              ]
            }
            """.trimIndent(),
        )
        val nativeForm = parseQuestionForm(nativeQContext)!!
        val replyPayload = NotificationActionPayload.Decision(
            decisionId = "dec-native",
            questionForm = nativeForm,
            questionId = "choice_key",
            questionOtherId = "custom_key",
        )
        val matchedJson = buildDecisionReplyResultJson(replyPayload, "fast mode")!!
        assertEquals("fast_v1", matchedJson.getJSONObject("answers").getJSONObject("choice_key").getJSONArray("answers").getString(0))
        val customJson = buildDecisionReplyResultJson(replyPayload, "something else")!!
        assertEquals("something else", customJson.getJSONObject("answers").getJSONObject("custom_key").getJSONArray("answers").getString(0))

        // 10. JSON null guard in parseNotificationContext does not turn literal "null" into preview/workspace.
        val nullJsonParams = JSONObject("""{"notification_context":{"workspace":null,"preview":null,"reply_supported":true,"pending_plan":{"turn_id":null,"item_id":"p1"}}}""")
        val nullCtx = parseNotificationContext(nullJsonParams)
        assertEquals("", nullCtx.workspace)
        assertEquals("", nullCtx.preview)
        assertEquals(PendingPlanMeta("", "p1"), nullCtx.pendingPlan)
    }

    @Test
    fun `notification reply dispatch plan handles busy steer fallback, idle turn start with modelChoices, and callback tracker`() {
        val codexCaps = BackendCapabilities.LegacyCodex
        val noSteerCaps = BackendCapabilities.LegacyCodex.copy(steer = false)
        val choice = ModelChoice("gpt-5.4", "high")

        // 1. Selected busy thread without steer OR with blank turnId OR stopping MUST reject cleanly (no SessionState.sent crash).
        val busyNoSteer = planNotificationReplyDispatch(
            threadId = "thr-1",
            text = "Continue",
            queuedCardJson = null,
            queuedQuestionId = "",
            caps = noSteerCaps,
            isTargetBusy = true,
            isTargetStopping = false,
            targetActiveTurnId = "turn-1",
            isForegroundOwned = true,
            modelChoice = choice,
        )
        assertTrue(busyNoSteer is NotificationReplyPlanResult.Rejected)

        val busyBlankTurn = planNotificationReplyDispatch(
            threadId = "thr-1",
            text = "Continue",
            queuedCardJson = null,
            queuedQuestionId = "",
            caps = codexCaps,
            isTargetBusy = true,
            isTargetStopping = false,
            targetActiveTurnId = "",
            isForegroundOwned = true,
            modelChoice = choice,
        )
        assertTrue(busyBlankTurn is NotificationReplyPlanResult.Rejected)

        // 2. Active thread with steer + non-blank turnId uses turn/steer and does NOT append foreground sent bubble.
        val steerPlan = (planNotificationReplyDispatch(
            threadId = "thr-1",
            text = "Adjust test",
            queuedCardJson = null,
            queuedQuestionId = "",
            caps = codexCaps,
            isTargetBusy = true,
            isTargetStopping = false,
            targetActiveTurnId = "turn-9",
            isForegroundOwned = true,
            modelChoice = choice,
        ) as NotificationReplyPlanResult.Ready).plan
        assertEquals("turn/steer", steerPlan.method)
        assertEquals("turn-9", steerPlan.params.getString("turn_id"))
        assertFalse(steerPlan.shouldMarkForegroundSent)

        // 3. Idle background thread uses turn/start with thread modelChoices and does NOT mutate foreground UI state.
        val bgPlan = (planNotificationReplyDispatch(
            threadId = "thr-bg",
            text = "Run tests",
            queuedCardJson = null,
            queuedQuestionId = "",
            caps = codexCaps,
            isTargetBusy = false,
            isTargetStopping = false,
            targetActiveTurnId = "",
            isForegroundOwned = false,
            modelChoice = choice,
        ) as NotificationReplyPlanResult.Ready).plan
        assertEquals("turn/start", bgPlan.method)
        assertEquals("gpt-5.4", bgPlan.params.getString("model"))
        assertEquals("high", bgPlan.params.getString("effort"))
        assertFalse(bgPlan.shouldMarkForegroundSent)

        // 4. NotificationCallbackTracker invokes single-shot and failAll cleanly.
        val tracker = NotificationCallbackTracker()
        val outcomes = mutableListOf<Pair<Boolean, String>>()
        tracker.register(1L) { ok, msg -> outcomes += ok to msg }
        tracker.register(2L) { ok, msg -> outcomes += ok to msg }
        tracker.take(1L)?.invoke(true, "")
        assertFalse(tracker.fail(1L, "duplicate"))
        tracker.failAll("Disconnected")
        assertEquals(listOf(true to "", false to "Disconnected"), outcomes)
    }

    @Test fun subagentEventsWithExplicitIsSubagentFlagAreSuppressedAcrossDecisionsTurnsAndErrors() {
        val rawSubUuid = "01a25e59-7fe1-7b81-a174-cdb836c2b721"
        assertNull(
            parseTurnCompletedEvent(
                hostKey = "h1",
                hostName = "arch",
                params = JSONObject("""{"threadId":"$rawSubUuid","is_subagent":true,"turn":{"id":"t1","status":"completed"}}"""),
                agent = CODEX_AGENT,
                title = "Laplace",
                timestampMs = 1_000L,
            ),
        )
        assertNull(
            parseDecisionRequiredEvent(
                hostKey = "h1",
                hostName = "arch",
                params = JSONObject("""{"decision_id":"d1","thread_id":"$rawSubUuid","is_subagent":true,"method":"item/commandExecution/requestApproval"}"""),
                agent = CODEX_AGENT,
                title = "Laplace",
                timestampMs = 1_000L,
            ),
        )
        assertNull(
            parseTurnFailedErrorEvent(
                hostKey = "h1",
                hostName = "arch",
                params = JSONObject("""{"threadId":"$rawSubUuid","turnId":"t1","is_subagent":true,"error":{"message":"failed"}}"""),
                agent = CODEX_AGENT,
                title = "Laplace",
                timestampMs = 1_000L,
            ),
        )
    }

    @Test fun orchestratorNavigationTargetCancelTagAndBannerDismissalWorkTogether() {
        assertEquals("orch:run_1", orchestratorRunNavThreadId("  run_1 "))
        assertEquals("", orchestratorRunNavThreadId("   "))
        assertEquals("modex:orch:h1:run_1", orchestratorRunNotificationTag("h1", "run_1"))
        assertEquals("modex:orch:h1:run_1", threadNotificationTagToCancel("h1", "orch:run_1"))
        assertEquals("modex:turn:h1:thr_1", threadNotificationTagToCancel("h1", "thr_1"))

        assertEquals(
            NotificationDelivery.SUPPRESS,
            resolveNotificationDelivery(
                isActivityResumed = true,
                foregroundHostId = "prof-1",
                foregroundThreadId = "chat-unrelated",
                targetHostId = "prof-1",
                targetThreadId = "orch:run_1",
                inAppBannersEnabled = true,
                suppressIfForeground = true,
            ),
        )

        val queue = InAppBannerQueue(maxQueued = 4)
        val orchRunBanner = InAppNotification(10L, "h1", "p1", "", "orch:run_1", "", "", CODEX_AGENT, PUSH_KIND_DECISION_REQUIRED, "", "Orchestrator plan ready", "Build checkout")
        val stepDecisionBanner = InAppNotification(11L, "h1", "p1", "", "orch:run_1", "dec_step_1", "turn_step_1", CLAUDE_AGENT, PUSH_KIND_DECISION_REQUIRED, "approval", "Claude Code needs approval", "Build checkout", trackingThreadId = "step_thr_1")
        queue.enqueue(orchRunBanner)
        queue.enqueue(stepDecisionBanner)

        // Step turn completion cancels only the step decision banner via trackingThreadId without killing the run banner.
        assertEquals(orchRunBanner, queue.dismissDecisionsForTurn("h1", "step_thr_1", "turn_step_1"))
        // Opening orch:run_1 clears the run banner cleanly.
        assertNull(queue.dismissForThread("h1", "orch:run_1"))
    }

    @Test fun orchestratorBudgetAlertKeysDeduplicatePerPauseAndAdvanceAcrossMultiples() {
        val dedup = NotificationDeduplicator()
        val firstPauseKey = orchestratorRunAlertKey("h1", "orch_1", "awaiting_budget_approval", alertSeq = 1_000L)
        val secondPauseKey = orchestratorRunAlertKey("h1", "orch_1", "awaiting_budget_approval", alertSeq = 2_000L)
        assertTrue(dedup.shouldAlert(firstPauseKey))
        assertFalse(dedup.shouldAlert(firstPauseKey))
        assertTrue(dedup.shouldAlert(secondPauseKey))
        assertFalse(dedup.shouldAlert(secondPauseKey))
    }

    @Test fun `cross-transport aliases, 5s bucket boundary, and blank turnId deduplicate cleanly`() {
        val dedup = NotificationDeduplicator()

        // 1. Decision required via Direct SSH ("default") suppresses FCM push ("hst_abc") for same decisionId.
        val decLocal = PushNotificationEvent(
            eventId = "local:default:dec_7",
            hostId = "default",
            hostName = "arch",
            threadId = "thr_10",
            agent = CODEX_AGENT,
            kind = PUSH_KIND_DECISION_REQUIRED,
            decisionId = "dec_7",
            decisionKind = "approval",
            turnId = "turn_a",
            timestampMs = 1_000L,
        )
        val decRemote = decLocal.copy(eventId = "hst_abc:inst:9", hostId = "hst_abc", timestampMs = 4_000L)
        assertTrue(dedup.shouldAlertEvent("default", decLocal, nowMs = 1_000L))
        assertFalse(dedup.shouldAlertEvent("hst_abc", decRemote, nowMs = 2_500L))

        // 2. Turn completed across 5s wall-clock boundary and blank vs non-blank turnId within 15s window.
        val turnLocal = PushNotificationEvent(
            eventId = "",
            hostId = "default",
            hostName = "arch",
            threadId = "thr_10",
            agent = CODEX_AGENT,
            kind = PUSH_KIND_TURN_COMPLETED,
            turnId = "turn_1",
            timestampMs = 4_990L,
        )
        val turnRemoteBlank = turnLocal.copy(hostId = "hst_abc", turnId = "", timestampMs = 5_020L)
        assertTrue(dedup.shouldAlertEvent("default", turnLocal, nowMs = 5_000L))
        assertFalse(dedup.shouldAlertEvent("hst_abc", turnRemoteBlank, nowMs = 6_200L))

        // 3. A genuinely distinct subsequent turn_2 still alerts.
        val turn2 = turnLocal.copy(turnId = "turn_2", timestampMs = 9_000L)
        assertTrue(dedup.shouldAlertEvent("default", turn2, nowMs = 9_000L))

        // 4. Blank first, then non-blank turnId within 15s also deduplicates.
        val blankFirst = turnLocal.copy(threadId = "thr_11", turnId = "", timestampMs = 10_000L)
        val nonBlankSecond = blankFirst.copy(hostId = "hst_abc", turnId = "turn_x", timestampMs = 12_000L)
        assertTrue(dedup.shouldAlertEvent("default", blankFirst, nowMs = 10_000L))
        assertFalse(dedup.shouldAlertEvent("hst_abc", nonBlankSecond, nowMs = 12_000L))
    }

    @Test fun `markDecisionResolved tombstones across hostKey aliases`() {
        val dedup = NotificationDeduplicator()
        dedup.markDecisionResolved("hst_abc", "thr_42", "dec_99", nowMs = 5_000L)
        val delayedDirect = PushNotificationEvent(
            eventId = "local:default:dec_99",
            hostId = "default",
            hostName = "arch",
            threadId = "thr_42",
            agent = CLAUDE_AGENT,
            kind = PUSH_KIND_DECISION_REQUIRED,
            decisionId = "dec_99",
            decisionKind = "approval",
            timestampMs = 5_000L,
        )
        assertFalse(dedup.shouldAlertEvent("default", delayedDirect, nowMs = 5_000L))
    }

    @Test fun `foreground suppression suppresses unresolved FCM push on exact active thread`() {
        assertTrue(shouldSuppressNotification(true, "prof-direct", "ag:uuid-1", "", "ag:uuid-1"))
        assertFalse(shouldSuppressNotification(true, "prof-direct", "ag:uuid-1", "", "ag:uuid-2"))
        assertFalse(shouldSuppressNotification(true, "prof-2", "thr-1", "prof-1", "thr-1"))
        // Dual-transport / alias profile suppresses same thread cleanly.
        assertTrue(
            shouldSuppressNotification(
                isActivityResumed = true,
                foregroundHostId = "prof-direct",
                foregroundThreadId = "thr-1",
                targetHostId = "prof-cloud",
                targetThreadId = "thr-1",
                sameHostAlias = true,
            ),
        )
        // Globally unique UUID or runtime-scoped IDs suppress across profiles without matching synthetic short IDs.
        assertTrue(isGloballyUniqueThreadId("agy:12345678-1234-1234-1234-123456789abc"))
        assertTrue(isGloballyUniqueThreadId("cc:abcdef12345678"))
        assertTrue(isGloballyUniqueThreadId("oc:ses_1234567890"))
        assertFalse(isGloballyUniqueThreadId("thr-1"))
        assertTrue(
            shouldSuppressNotification(
                isActivityResumed = true,
                foregroundHostId = "prof-direct",
                foregroundThreadId = "agy:12345678-1234-1234-1234-123456789abc",
                targetHostId = "prof-cloud",
                targetThreadId = "agy:12345678-1234-1234-1234-123456789abc",
                sameHostAlias = false,
            ),
        )
    }

    @Test fun `custom sound channel rotation and filename validation work cleanly`() {
        assertEquals(ACTION_REQUIRED_CHANNEL_ID, actionChannelIdForVersion(0))
        assertEquals(TURN_UPDATES_CHANNEL_ID, turnChannelIdForVersion(0))
        assertEquals("${ACTION_REQUIRED_CHANNEL_ID}_c1", actionChannelIdForVersion(1))
        assertEquals("${TURN_UPDATES_CHANNEL_ID}_c2", turnChannelIdForVersion(2))

        assertTrue(isSupportedCustomSoundExtension("wav"))
        assertTrue(isSupportedCustomSoundExtension(".MP3"))
        assertFalse(isSupportedCustomSoundExtension("sh"))

        assertEquals("wav", extractCustomSoundExtension("noti.WAV", null))
        assertEquals("mp3", extractCustomSoundExtension("noext", "audio/mpeg"))
        assertEquals("ogg", extractCustomSoundExtension("alert", "audio/ogg; codecs=opus"))
        assertNull(extractCustomSoundExtension("evil.sh", "text/plain"))

        assertEquals("noti.wav", sanitizeCustomSoundName("/home/user/Music/noti.wav", "wav"))
        assertEquals("clip.mp3", sanitizeCustomSoundName("..\\foo\\clip\n.mp3", "mp3"))
        assertEquals("custom.wav", sanitizeCustomSoundName("..", "wav"))
    }

    @Test fun `deduplicator persists snapshot across restarts and enforces 24h ttl and 256 cap`() {
        var persisted = ""
        val t0 = 1_700_000_000_000L
        val first = NotificationDeduplicator(onPersist = { persisted = it })
        val dec = PushNotificationEvent(
            eventId = "local:h1:dec_snap",
            hostId = "h1",
            hostName = "arch",
            threadId = "thr_snap",
            agent = CODEX_AGENT,
            kind = PUSH_KIND_DECISION_REQUIRED,
            decisionId = "dec_snap",
            decisionKind = "approval",
            timestampMs = t0,
        )
        // Snapshot/attach-suppressed event records without un-tombstoning or alerting.
        first.recordSeenEvent("h1", dec, nowMs = t0)
        first.recordSeen(orchestratorRunAlertKey("h1", "run_7", "awaiting_plan_approval", 500L), nowMs = t0)
        first.markDecisionResolved("h1", "thr_done", "dec_done", nowMs = t0)
        assertTrue(persisted.isNotBlank())

        // Simulated process restart loads persisted snapshot.
        val restarted = NotificationDeduplicator()
        restarted.loadSnapshot(persisted, nowMs = t0 + 60_000L)
        assertFalse(restarted.shouldAlertEvent("h1", dec, nowMs = t0 + 60_000L))
        assertFalse(restarted.shouldAlertEvent("hst_alias", dec.copy(hostId = "hst_alias"), nowMs = t0 + 60_000L))
        assertFalse(restarted.shouldAlert(orchestratorRunAlertKey("h1", "run_7", "awaiting_plan_approval", 500L), nowMs = t0 + 60_000L))
        assertFalse(
            restarted.shouldAlertEvent(
                "h1",
                dec.copy(threadId = "thr_done", decisionId = "dec_done"),
                nowMs = t0 + 60_000L,
            ),
        )

        // After 24h TTL expires, the old decision key is pruned cleanly.
        val afterTtl = NotificationDeduplicator()
        afterTtl.loadSnapshot(persisted, nowMs = t0 + DEDUP_TTL_MS + 1L)
        assertTrue(afterTtl.shouldAlertEvent("h1", dec, nowMs = t0 + DEDUP_TTL_MS + 1L))

        // Cap at 256 entries evicts oldest.
        val capped = NotificationDeduplicator(maxEntries = DEDUP_MAX_ENTRIES)
        for (i in 0 until (DEDUP_MAX_ENTRIES + 10)) {
            assertTrue(capped.shouldAlert("k:$i", nowMs = t0 + i))
        }
        val reloaded = NotificationDeduplicator(maxEntries = DEDUP_MAX_ENTRIES)
        reloaded.loadSnapshot(capped.exportSnapshot(nowMs = t0 + 500L), nowMs = t0 + 500L)
        assertTrue(reloaded.shouldAlert("k:0", nowMs = t0 + 501L))
        assertFalse(reloaded.shouldAlert("k:${DEDUP_MAX_ENTRIES + 9}", nowMs = t0 + 501L))
    }

    @Test fun `recordSeenEvent for turn does not block subsequent real turn via recent slot`() {
        val t0 = 1_700_000_000_000L
        val dedup = NotificationDeduplicator()
        val oldTurn = PushNotificationEvent(
            eventId = "",
            hostId = "h1",
            hostName = "arch",
            threadId = "thr_turn",
            agent = CLAUDE_AGENT,
            kind = PUSH_KIND_TURN_COMPLETED,
            turnId = "turn_old",
            timestampMs = t0,
        )
        dedup.recordSeenEvent("h1", oldTurn, nowMs = t0)
        assertFalse(dedup.shouldAlertEvent("h1", oldTurn, nowMs = t0 + 1_000L))
        val newTurnNoId = oldTurn.copy(turnId = "", timestampMs = t0 + 2_000L)
        assertTrue(dedup.shouldAlertEvent("h1", newTurnNoId, nowMs = t0 + 2_000L))
    }

    @Test fun `resolveLastPushEventId prevents cross-endpoint replay and honors newer global id on single endpoint`() {
        assertEquals(
            "ep-1",
            resolveLastPushEventId(
                endpointEventId = "ep-1",
                endpointEventTs = 100L,
                globalEventId = "global-new",
                globalEventTs = 200L,
                allowGlobalFallback = false,
            ),
        )
        assertEquals(
            "global-new",
            resolveLastPushEventId(
                endpointEventId = "ep-1",
                endpointEventTs = 100L,
                globalEventId = "global-new",
                globalEventTs = 200L,
                allowGlobalFallback = true,
            ),
        )
        assertEquals(
            "ep-newer",
            resolveLastPushEventId(
                endpointEventId = "ep-newer",
                endpointEventTs = 300L,
                globalEventId = "global-old",
                globalEventTs = 200L,
                allowGlobalFallback = true,
            ),
        )
        assertEquals(
            "",
            resolveLastPushEventId(
                endpointEventId = "",
                endpointEventTs = 0L,
                globalEventId = "other-endpoint-id",
                globalEventTs = 200L,
                allowGlobalFallback = false,
            ),
        )
        assertEquals("https://relay.example.com", normalizePushEventBaseUrl("WSS://Relay.Example.com/"))
    }

    @Test fun `hub journal preserves _modex_snapshot flag on cloned message and params`() {
        val journal = JournalState()
        journal.hello(JSONObject("""{"ready":true,"hub":true,"instance":"hub-snap","resynced":true,"cursor":0}"""))
        val rawMessage = JSONObject("""{"event":"decision/required","params":{"decision_id":"d_snap","thread_id":"t1"}}""")
        val envelope = JSONObject().put("snapshot", true).put("message", rawMessage)
        var captured: JSONObject? = null
        val returned = journal.frame(envelope) { captured = it }
        assertNotNull(returned)
        assertTrue(captured!!.optBoolean("_modex_snapshot", false))
        assertTrue(captured!!.getJSONObject("params").optBoolean("_modex_snapshot", false))
        assertFalse(rawMessage.optBoolean("_modex_snapshot", false))
        assertFalse(rawMessage.getJSONObject("params").optBoolean("_modex_snapshot", false))
    }

    @Test fun `backward clock jump expires dedup entries instead of pinning indefinitely`() {
        val t0 = 1_700_000_000_000L
        var snapshot = ""
        val writer = NotificationDeduplicator(onPersist = { snapshot = it })
        assertTrue(writer.shouldAlert("dec:h1:t1:d1", nowMs = t0))
        writer.markResolved("dec:h1:t2:d2", nowMs = t0)
        assertTrue(snapshot.isNotBlank())

        // Small backward skew within 60s remains fresh.
        val slightSkew = NotificationDeduplicator()
        slightSkew.loadSnapshot(snapshot, nowMs = t0 - 30_000L)
        assertFalse(slightSkew.shouldAlert("dec:h1:t1:d1", nowMs = t0 - 30_000L))
        assertFalse(slightSkew.shouldAlert("dec:h1:t2:d2", nowMs = t0 - 30_000L))

        // Backward jump beyond 60s prunes stale future-dated entries cleanly.
        val largeJump = NotificationDeduplicator()
        largeJump.loadSnapshot(snapshot, nowMs = t0 - DEDUP_FUTURE_SKEW_MS - 1L)
        assertTrue(largeJump.shouldAlert("dec:h1:t1:d1", nowMs = t0 - DEDUP_FUTURE_SKEW_MS - 1L))
        assertTrue(largeJump.shouldAlert("dec:h1:t2:d2", nowMs = t0 - DEDUP_FUTURE_SKEW_MS - 1L))
    }

    @Test fun `markDecisionResolved with extraKey persists once and tombstones all keys`() {
        var persistCount = 0
        val t0 = 1_700_000_000_000L
        val dedup = NotificationDeduplicator(onPersist = { persistCount++ })
        dedup.markDecisionResolved(
            hostKey = "hst_alias",
            threadId = "thr_99",
            decisionId = "dec_99",
            nowMs = t0,
            extraKey = "dec:legacy:thr_99:dec_99",
        )
        assertEquals(1, persistCount)
        assertFalse(dedup.shouldAlert("dec:hst_alias:thr_99:dec_99", nowMs = t0 + 1_000L))
        assertFalse(dedup.shouldAlert("dec-any:thr_99:dec_99", nowMs = t0 + 1_000L))
        assertFalse(dedup.shouldAlert("dec:legacy:thr_99:dec_99", nowMs = t0 + 1_000L))
    }

    @Test fun `cold multi-endpoint push wakeup never reads or writes global cursor`() {
        val single = normalizeKnownPushBaseUrls(listOf("WSS://Relay-A.Example/", "https://relay-a.example"))
        assertEquals(setOf("https://relay-a.example"), single)
        assertTrue(shouldUseLegacyGlobalPushCursor(single))
        assertTrue(shouldWriteGlobalPushEventCursor("", single))
        assertFalse(shouldWriteGlobalPushEventCursor("https://relay-a.example", single))

        val multi = normalizeKnownPushBaseUrls(listOf("https://relay-a.example", "wss://relay-b.example/"))
        assertEquals(setOf("https://relay-a.example", "https://relay-b.example"), multi)
        assertFalse(shouldUseLegacyGlobalPushCursor(multi))
        assertFalse(shouldWriteGlobalPushEventCursor("", multi))
        assertFalse(shouldWriteGlobalPushEventCursor("https://relay-a.example", multi))
        assertEquals(
            "",
            resolveLastPushEventId(
                endpointEventId = "",
                endpointEventTs = 0L,
                globalEventId = "global-from-a",
                globalEventTs = 999L,
                allowGlobalFallback = shouldUseLegacyGlobalPushCursor(multi),
            ),
        )
    }
}
