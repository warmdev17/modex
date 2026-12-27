package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class FrameRouterTest {
    @Test fun decodeIncomingFrameDistinguishesResponsesAndEvents() {
        val resp = decodeIncomingFrame(JSONObject("""{"id":42,"result":{"ok":true}}"""))
        assertTrue(resp is IncomingFrame.Response)
        resp as IncomingFrame.Response
        assertEquals(42L, resp.id)
        assertFalse(resp.hasError)
        assertEquals(true, resp.result?.optBoolean("ok"))

        val errResp = decodeIncomingFrame(JSONObject("""{"id":7,"error":{"message":"boom"}}""")) as IncomingFrame.Response
        assertTrue(errResp.hasError)
        assertEquals("boom", errResp.errorMessage)

        val ev = decodeIncomingFrame(JSONObject("""{"event":"thread/execution/updated","params":{"threadId":"oc:1"}}"""))
        assertTrue(ev is IncomingFrame.Event)
        ev as IncomingFrame.Event
        assertEquals("thread/execution/updated", ev.name)
        assertEquals("oc:1", extractEventThreadId(ev.params!!))

        assertNull(decodeIncomingFrame(JSONObject()))
    }

    @Test fun turnSteerAcknowledgementHonorsStrictSessionOptionsVsGenericRuntimes() {
        val nestedOnly = JSONObject("""{"turn":{"id":"turn-1"}}""")
        val flatTurnId = JSONObject("""{"turnId":"turn-1"}""")
        assertFalse(isTurnSteerAcknowledged(nestedOnly, "turn-1", strictSessionOptions = true))
        assertTrue(isTurnSteerAcknowledged(flatTurnId, "turn-1", strictSessionOptions = true))
        assertTrue(isTurnSteerAcknowledged(nestedOnly, "turn-1", strictSessionOptions = false))
        assertFalse(isTurnSteerAcknowledged(JSONObject(), "turn-1", strictSessionOptions = false))
    }

    @Test fun parseThreadListPageHandlesDynamicRuntimesAndDiscoveryWarnings() {
        val hostCaps = BackendCapabilities.fromReady(JSONObject("""{
            "backend":"codex",
            "capabilities":["runtime_routing","session_lifecycle"],
            "runtimes":["codex","claude-code"]
        }"""))
        val page = parseThreadListPage(
            result = JSONObject()
                .put("data", JSONArray()
                    .put(JSONObject().put("id", "cc:1").put("agent", "claude-code").put("name", "Review PR").put("cwd", "/repo"))
                    .put(JSONObject().put("id", "codex-1").put("cwd", "/repo")))
                .put("next_cursor", "c2")
                .put("discovery_warning", "claude-code_unavailable"),
            backendCapabilities = hostCaps,
            existingTitles = emptyMap(),
            antigravityTitleEventRequests = emptyMap(),
            requestId = 10L,
        )

        assertEquals(listOf("cc:1", "codex-1"), page.ids)
        assertEquals("claude-code", page.runtimes["cc:1"])
        assertEquals("codex", page.runtimes["codex-1"])
        assertEquals("Review PR", page.titles["cc:1"])
        assertEquals("c2", page.nextCursor)
        assertEquals("Claude Code discovery unavailable. Showing saved conversations; refresh to retry.", page.warning)
    }

    @Test fun parseThreadSettingsEventAcceptsNamedModesWhenSessionModesSupported() {
        val caps = BackendCapabilities.LegacyCodex.copy(sessionModes = true)
        val previous = SessionStatus(workspace = "/repo", mode = "build")
        val update = parseThreadSettingsEvent(
            params = JSONObject("""{
                "threadId":"oc:1",
                "threadSettings":{
                    "collaborationMode":{"mode":"architect"},
                    "model":"anthropic/claude-sonnet-4",
                    "effort":"high"
                }
            }"""),
            previous = previous,
            sessionCapabilities = caps,
        )

        assertNotNull(update)
        assertTrue(update!!.validReportedMode)
        assertEquals("architect", update.status.mode)
        assertEquals("anthropic/claude-sonnet-4", update.reportedModel)
        assertEquals("high", update.nextEffort)
    }

    @Test fun threadModeParamsSupportsNonOpenCodeNamedModesRuntime() {
        val params = threadModeParams(
            thread = "cc:1",
            workspace = "/repo",
            mode = "architect",
            model = "",
            effort = "",
            agent = "claude-code",
            namedModes = true,
        )
        assertEquals("cc:1", params.getString("thread_id"))
        assertEquals("/repo", params.getString("workspace"))
        assertEquals("architect", params.getString("mode"))
        assertFalse(params.has("model"))
        assertFalse(params.has("effort"))
    }

    @Test fun canOpenAgentConversationHonorsExplicitOpenableOverLegacyPrefix() {
        val openableChild = AgentTimeline(
            id = "cc-child-1",
            label = "Worker",
            status = "running",
            milestones = emptyList(),
            openable = true,
        )
        assertTrue(canOpenAgentConversation(OPENCODE_AGENT, openableChild))
        assertTrue(canOpenAgentConversation("claude-code", openableChild))

        val closedLegacyChild = openableChild.copy(id = "oc-sub:child-2", openable = false)
        assertFalse(canOpenAgentConversation(OPENCODE_AGENT, closedLegacyChild))
    }

    @Test fun malformedFramesAndThreadListItemsNeverThrowJsonExceptions() {
        // Non-numeric / null response id must return null cleanly instead of throwing JSONException.
        assertNull(decodeIncomingFrame(JSONObject("""{"id":"not-a-number","result":{}}""")))
        assertNull(decodeIncomingFrame(JSONObject().put("id", JSONObject.NULL).put("result", JSONObject())))
        assertEquals(99L, (decodeIncomingFrame(JSONObject("""{"id":"99","result":{}}""")) as IncomingFrame.Response).id)

        // Malformed elements in threads/list (non-object, missing id, blank id) must be skipped cleanly.
        val hostCaps = BackendCapabilities.LegacyCodex
        val badArray = JSONArray()
            .put("corrupt-string")
            .put(JSONObject().put("cwd", "/repo"))
            .put(JSONObject().put("id", "   ").put("cwd", "/repo"))
            .put(JSONObject().put("id", "good-1").put("name", "Healthy").put("cwd", "/repo").put("projectId", "p1"))
        val page = parseThreadListPage(
            result = JSONObject().put("data", badArray),
            backendCapabilities = hostCaps,
            existingTitles = emptyMap(),
            antigravityTitleEventRequests = emptyMap(),
            requestId = 1L,
        )
        assertEquals(listOf("good-1"), page.ids)
        assertEquals("Healthy", page.titles["good-1"])
        assertEquals(mapOf("good-1" to "p1"), page.membership)

        assertTrue(isStreamingDeltaFrame(JSONObject("""{"seq":1,"message":{"event":"item/agentMessage/delta"}}""")))
        assertTrue(isStreamingDeltaFrame(JSONObject("""{"seq":2,"message":{"event":"item/commandExecution/outputDelta"}}""")))
        assertFalse(isStreamingDeltaFrame(JSONObject("""{"seq":3,"message":{"event":"turn/completed"}}""")))
        assertFalse(isStreamingDeltaFrame(JSONObject().put("seq", 4).put("message", JSONObject().put("event", JSONObject.NULL))))
        assertNull(decodeIncomingFrame(JSONObject().put("event", JSONObject.NULL)))

        // Malformed decision/required payloads missing decision_id must be ignored so Compose keys never collide.
        val decisions0 = updatePendingDecisions(emptyList(), "decision/required", JSONObject().put("method", "item/commandExecution/requestApproval"))
        val decisions1 = updatePendingDecisions(decisions0, "decision/required", JSONObject().put("decision_id", JSONObject.NULL))
        val decisions2 = updatePendingDecisions(decisions1, "decision/required", JSONObject().put("decision_id", "   "))
        assertTrue(decisions2.isEmpty())
        val decisions3 = updatePendingDecisions(decisions2, "decision/required", JSONObject().put("decision_id", "dec-1").put("method", "item/commandExecution/requestApproval"))
        assertEquals(1, decisions3.size)
        assertEquals("dec-1", decisions3.single().getString("decision_id"))

        // Malformed items inside readChat must be skipped or safely defaulted rather than aborting the whole snapshot.
        val mixedMessages = JSONArray()
            .put("corrupt-entry")
            .put(JSONObject().put("id", "m1").put("role", "assistant").put("display_text", JSONObject.NULL).put("text", "fallback"))
            .put(JSONObject().put("id", "m2").put("role", "user").put("text", JSONObject.NULL))
        val entries = readChat(mixedMessages)
        assertEquals(2, entries.size)
        assertEquals("fallback", entries[0].text)
        assertEquals("", entries[1].text)
    }

    @Test fun explainHostRejectionSurfacesClaudeCodeMessagesCleanly() {
        assertTrue(
            explainHostRejection("turn/steer", "turn is no longer active", CLAUDE_AGENT)
                .contains("already finished"),
        )
        assertTrue(
            explainHostRejection("turn/steer", "Claude Code native terminal is attached", CLAUDE_AGENT)
                .contains("native terminal"),
        )
        assertTrue(
            explainHostRejection("turn/start", "Claude Code native terminal is attached", CLAUDE_AGENT)
                .contains("native terminal"),
        )
        assertTrue(
            explainHostRejection("turn/steer", "select a PNG, JPEG, GIF, or WebP image", CLAUDE_AGENT)
                .contains("20 MiB"),
        )
        assertTrue(
            explainHostRejection("turn/start", "select a PNG, JPEG, GIF, or WebP image", CLAUDE_AGENT)
                .contains("20 MiB"),
        )
    }

    @Test fun parseThreadSettingsEventUpdatesClaudePlanModeAndPermissionProfile() {
        val caps = BackendCapabilities.fromReady(
            JSONObject("""{"backend":"claude","capabilities":["session_status","plan_mode","permission_profiles"]}"""),
        )
        val initial = SessionStatus(
            mode = "default",
            model = "default",
            effort = "medium",
            permissionProfile = ":default",
            sandbox = "workspaceWrite",
            approvalPolicy = "on-request",
            approvalsReviewer = "user",
        )
        val payload = JSONObject(
            """{
              "threadId":"cc:11111111-2222-4333-8444-555555555555",
              "threadSettings":{
                "collaborationMode":{"mode":"plan"},
                "model":"claude-sonnet-4-6",
                "effort":"high",
                "permission_profile":":workspace",
                "sandbox":"workspaceWrite",
                "approval_policy":"on-request",
                "approvals_reviewer":"user"
              }
            }""",
        )
        val parsed = parseThreadSettingsEvent(payload, initial, caps)
        assertNotNull(parsed)
        assertEquals("plan", parsed!!.status.mode)
        assertEquals("claude-sonnet-4-6", parsed.status.model)
        assertEquals("high", parsed.status.effort)
        assertEquals(":workspace", parsed.status.permissionProfile)
        assertEquals("workspaceWrite", parsed.status.sandbox)
        assertEquals("on-request", parsed.status.approvalPolicy)
        assertEquals("user", parsed.status.approvalsReviewer)
    }

    @Test fun explainHostRejectionAndHistoryReadBannerHandleResponseTooLarge() {
        val msg = explainHostRejection(
            "threads/read",
            "response_too_large: history exceeds host transfer limit; open this session on the computer",
            CODEX_AGENT,
        )
        assertTrue(msg.contains("history transfer limit"))
        assertTrue(isHistoryReadErrorBanner(msg))
        assertTrue(isHistoryReadErrorBanner("Host rejected threads/read (request_rejected). Review session state before retrying."))
        assertTrue(isHistoryReadErrorBanner("response_too_large: history exceeds host transfer limit"))
        assertFalse(isHistoryReadErrorBanner("Could not upload attachment"))
    }

    @Test fun parseThreadsUpdatedEventParsesLifecycleAndProjectDeletions() {
        val started = parseThreadsUpdatedEvent(
            JSONObject("""{"action":"started","agent":"antigravity","thread_id":"agy:1","workspace":" /repo/app ","project_id":"proj_a"}"""),
        )
        assertNotNull(started)
        assertEquals("started", started!!.action)
        assertEquals("antigravity", started.agent)
        assertEquals("agy:1", started.threadId)
        assertEquals("/repo/app", started.workspace)
        assertEquals("proj_a", started.projectId)
        assertTrue(started.deletedThreads.isEmpty())

        val projDeleted = parseThreadsUpdatedEvent(
            JSONObject("""{"action":"project_deleted","project_id":"proj_a","deleted_threads":["t1"," t2 ","",null]}"""),
        )
        assertNotNull(projDeleted)
        assertEquals("project_deleted", projDeleted!!.action)
        assertEquals("proj_a", projDeleted.projectId)
        assertEquals(setOf("t1", "t2"), projDeleted.deletedThreads)

        val renamed = parseThreadsUpdatedEvent(
            JSONObject("{\"action\":\"renamed\",\"agent\":\"claude-code\",\"thread_id\":\"cc:1\",\"title\":\"  Clean\\tTitle\\n\\u202E  \"}"),
        )
        assertNotNull(renamed)
        assertEquals("Clean Title", renamed!!.title)

        assertNull(parseThreadsUpdatedEvent(JSONObject("""{"thread_id":"agy:1"}""")))
        assertNull(parseThreadsUpdatedEvent(JSONObject("""{"action":"   "}""")))
    }

    @Test fun parseThreadListActiveStatusAndPagePopulateActiveAndIdleSets() {
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"active"}}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"running"}}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"inProgress"}}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"in_progress"}}""")))
        assertEquals(false, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"idle"}}""")))
        assertEquals(false, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"completed"}}""")))
        assertEquals(false, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"notLoaded"}}""")))
        assertEquals(false, parseThreadListActiveStatus(JSONObject("""{"status":{"type":"systemError"}}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"status":"running"}""")))
        assertEquals(false, parseThreadListActiveStatus(JSONObject("""{"status":"idle"}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"active":true}""")))
        assertEquals(false, parseThreadListActiveStatus(JSONObject("""{"running":false}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"active_turn":{"id":"turn-1"}}""")))
        assertEquals(true, parseThreadListActiveStatus(JSONObject("""{"active_turn":"turn-1"}""")))
        assertNull(parseThreadListActiveStatus(JSONObject("""{"id":"oc:no-status"}""")))

        val caps = BackendCapabilities.fromReady(
            JSONObject("""{"backend":"codex","capabilities":["runtime_routing"],"runtimes":["antigravity","claude-code","opencode"]}"""),
        )
        val page = parseThreadListPage(
            result = JSONObject().put(
                "data",
                JSONArray()
                    .put(JSONObject().put("id", "agy:1").put("agent", "antigravity").put("status", JSONObject().put("type", "active")))
                    .put(JSONObject().put("id", "cc:1").put("agent", "claude-code").put("status", JSONObject().put("type", "idle")))
                    .put(JSONObject().put("id", "oc:1").put("agent", "opencode")),
            ),
            backendCapabilities = caps,
            existingTitles = emptyMap(),
            antigravityTitleEventRequests = emptyMap(),
            requestId = 1L,
        )
        assertEquals(setOf("agy:1"), page.activeIds)
        assertEquals(setOf("cc:1"), page.idleIds)
    }
}
