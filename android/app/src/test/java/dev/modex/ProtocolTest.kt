package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class ProtocolTest {
    @Test fun readOnlyProjectsKeepSelectionWithoutAllowingCreation() {
        val readOnly = BackendCapabilities.fromReady(JSONObject("""{
          "ready":true,"instance":"open","backend":"opencode","capabilities":["projects_read"]
        }"""))
        assertTrue(readOnly.projects)
        assertFalse(readOnly.projectCreation)
        assertTrue(readOnly.supports("projects/list"))
        assertFalse(readOnly.supports("projects/create"))
        val start = readOnly.supportedNewThreadParams("open-model", "host-default", "/work/modex", "project-1")
        assertEquals("/work/modex", start.getString("workspace"))
        assertEquals("project-1", start.getString("project_id"))
        assertFalse(start.has("standalone"))

        val full = BackendCapabilities.fromReady(JSONObject("""{
          "ready":true,"instance":"codex","backend":"codex","capabilities":["projects"]
        }"""))
        assertTrue(full.projects)
        assertTrue(full.projectCreation)
        assertTrue(full.supports("projects/create"))
    }

    @Test fun readyMetadataDefaultsLegacyFramesAndParsesExplicitCapabilities() {
        val legacy = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"legacy"}"""))
        assertEquals("Codex", legacy.label)
        assertTrue(legacy.sessionStatus && legacy.planMode && legacy.permissionProfiles)
        assertTrue(legacy.sessionLifecycle && legacy.projects && legacy.references && legacy.takeover)

        val openCode = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"open","backend":"opencode","capabilities":[]}"""))
        assertEquals("OpenCode", openCode.label)
        assertFalse(openCode.sessionStatus || openCode.planMode || openCode.permissionProfiles)
        assertFalse(openCode.sessionLifecycle || openCode.projects || openCode.references || openCode.takeover)

        val codex = BackendCapabilities.fromReady(JSONObject("""{
          "ready":true,"instance":"codex","backend":"codex",
          "capabilities":["session_status","plan_mode","permission_profiles","session_lifecycle","projects","references","takeover"]
        }"""))
        assertEquals(legacy, codex)
        assertFalse(legacy.supports("agents/list"))
        assertFalse(openCode.supports("agents/list"))
        val discovery = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery"]}"""))
        assertTrue(discovery.supports("agents/list"))
    }

    @Test fun antigravityAttachmentsRequireTheExplicitCodexHostCapability() {
        val legacy = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"legacy"}"""))
        val oldHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery"]}"""))
        val newHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery","antigravity_attachments"]}"""))

        assertFalse(runtimeCapabilities(legacy, emptyList(), ANTIGRAVITY_AGENT).attachments)
        assertFalse(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).attachments)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).attachments)
        assertTrue(newHost.attachments)
    }

    @Test fun antigravitySteeringRequiresTheExplicitCodexHostCapability() {
        val legacy = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"legacy"}"""))
        val oldHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery"]}"""))
        val newHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery","antigravity_steer"]}"""))

        assertFalse(runtimeCapabilities(legacy, emptyList(), ANTIGRAVITY_AGENT).steer)
        assertFalse(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).steer)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).steer)
        assertTrue(newHost.steer)
    }

    @Test fun antigravityContextUsageRequiresTheExplicitCodexHostCapability() {
        val legacy = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"legacy"}"""))
        val oldHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery","session_status"]}"""))
        val newHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery","session_status","antigravity_context_usage"]}"""))

        assertFalse(runtimeCapabilities(legacy, emptyList(), ANTIGRAVITY_AGENT).contextUsage)
        assertFalse(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).sessionStatus)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).contextUsage)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).sessionStatus)
        assertFalse(runtimeCapabilities(newHost, emptyList(), OPENCODE_AGENT).sessionStatus)
        assertTrue(newHost.supports("threads/status"))
    }

    @Test fun antigravityModesRequireTheirOwnHostCapability() {
        val oldHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_session_options"]}"""))
        val newHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_session_options","antigravity_session_modes"]}"""))

        assertFalse(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).sessionModes)
        assertTrue(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).sessionOptions)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).sessionModes)
        assertFalse(runtimeCapabilities(newHost, emptyList(), OPENCODE_AGENT).sessionModes)
    }

    @Test fun antigravityStartOptionsAndSteerAttachmentsRequireCodexHostCapabilities() {
        val oldHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_steer"]}"""))
        val newHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_steer","antigravity_start_options","antigravity_steer_attachments"]}"""))

        assertFalse(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).startOptions)
        assertFalse(runtimeCapabilities(oldHost, emptyList(), ANTIGRAVITY_AGENT).steerAttachments)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).startOptions)
        assertTrue(runtimeCapabilities(newHost, emptyList(), ANTIGRAVITY_AGENT).steerAttachments)
        assertFalse(runtimeCapabilities(newHost, emptyList(), OPENCODE_AGENT).startOptions)
    }

    @Test fun goalsRequireExplicitHostAndRuntimeCapability() {
        val oldHost = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery"]}"""))
        val host = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["agent_discovery","goals"]}"""))
        val agents = listOf(
            ChatAgent(OPENCODE_AGENT, "OpenCode", true, capabilities = setOf("session_lifecycle")),
            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", true, capabilities = setOf("session_lifecycle")),
            ChatAgent("claude-code", "Claude Code", true, capabilities = setOf("goals")),
        )

        assertFalse(oldHost.goals)
        assertTrue(host.goals)
        for (method in listOf("threads/goal/get", "threads/goal/set", "threads/goal/clear")) {
            assertTrue(method, host.supports(method))
            assertFalse(method, runtimeCapabilities(host, agents, OPENCODE_AGENT).supports(method))
            assertFalse(method, runtimeCapabilities(host, agents, ANTIGRAVITY_AGENT).supports(method))
            assertTrue(method, runtimeCapabilities(host, agents, "claude-code").supports(method))
            assertFalse(method, runtimeCapabilities(oldHost, agents, "claude-code").supports(method))
        }
    }

    @Test fun readChatAgentsAcceptsUnknownFutureRuntimeAndLegacyDev58HostSkew() {
        val dev59Ready = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"dev59","backend":"codex",
            "runtimes":["codex","antigravity","opencode","claude-code"],
            "capabilities":["goals","session_status","plan_mode","permission_profiles","session_lifecycle","session_rename","projects","project_deletion","references","takeover","agent_discovery","runtime_routing","antigravity_session_options","antigravity_session_modes","antigravity_attachments","antigravity_steer","antigravity_steer_attachments","antigravity_start_options","antigravity_context_usage","antigravity_commands","workspace_files"]
        }"""))
        assertEquals(listOf("codex", "antigravity", "opencode", "claude-code"), dev59Ready.runtimes)
        val agents = readChatAgents(JSONObject("""{"data":[
            {"id":"codex","label":"Codex","ready":true,"capabilities":["session_lifecycle","goals","plan_mode","permission_profiles"]},
            {"id":"claude-code","label":"Claude Code","ready":true,"capabilities":["session_lifecycle","session_rename","session_status","attachments","steer","slash_commands","subagents"]}
        ]}"""))
        assertEquals(listOf("codex", "claude-code"), agents.map { it.id })
        val ccCaps = runtimeCapabilities(dev59Ready, agents, "claude-code")
        assertEquals("Claude Code", ccCaps.label)
        assertTrue(ccCaps.sessionLifecycle && ccCaps.sessionRename && ccCaps.sessionStatus && ccCaps.attachments && ccCaps.steer && ccCaps.slashCommands && ccCaps.subagents)
        assertFalse(ccCaps.sessionOptions || ccCaps.goals || ccCaps.takeover || ccCaps.permissionProfiles)

        val pages = RuntimeThreadPages(dev59Ready.runtimes)
        assertEquals(4, pages.initialTargets().size)
        assertEquals("claude-code", modelsListParams("claude-code", "/work", routed = true).getString("agent"))
        assertEquals("claude-code", threadsListParams("claude-code", archived = false, routed = true).getString("agent"))
        assertEquals("claude-code", newThreadParams("claude-opus-4-6", "host-default", "/work", agent = "claude-code", explicitAgent = true).getString("agent"))
        assertEquals("Claude Code discovery unavailable. Showing saved conversations; refresh to retry.",
            threadDiscoveryWarning(JSONObject().put("discovery_warning", "claude-code_unavailable")))

        // Exact v0.1.0-dev.58 ready + agents/list skew (no "runtimes", legacy antigravity_* on codex, old opencode caps).
        val dev58Ready = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"dev58","backend":"codex",
            "capabilities":["goals","session_status","plan_mode","permission_profiles","session_lifecycle","session_rename","projects","project_deletion","references","takeover","agent_discovery","runtime_routing","antigravity_session_options","antigravity_session_modes","antigravity_attachments","antigravity_steer","antigravity_steer_attachments","antigravity_start_options","antigravity_context_usage","antigravity_commands","workspace_files"]
        }"""))
        assertEquals(LEGACY_ROUTED_AGENTS, dev58Ready.runtimes)
        val dev58Agents = readChatAgents(JSONObject("""{"data":[
            {"id":"codex","label":"Codex","ready":true},
            {"id":"antigravity","label":"Antigravity","ready":true,"capabilities":["session_lifecycle","session_rename"]},
            {"id":"opencode","label":"OpenCode","ready":true,"capabilities":["session_lifecycle","session_rename","session_status","plan_mode","native_commands"]}
        ]}"""))
        val agy58 = runtimeCapabilities(dev58Ready, dev58Agents, ANTIGRAVITY_AGENT)
        assertTrue(agy58.sessionOptions && agy58.sessionModes && agy58.attachments && agy58.steer && agy58.steerAttachments && agy58.startOptions && agy58.contextUsage && agy58.slashCommands && agy58.subagents)
        val oc58 = runtimeCapabilities(dev58Ready, dev58Agents, OPENCODE_AGENT)
        assertTrue(oc58.sessionLifecycle && oc58.sessionRename && oc58.sessionStatus && oc58.planMode && oc58.sessionModes && oc58.slashCommands && oc58.attachments && oc58.steer && oc58.archivedList && oc58.subagents)

        // Legacy standalone --backend opencode (v0.1.0-dev.58, no runtime_routing, no explicit session_modes).
        val standaloneOc58 = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"oc-only","backend":"opencode",
            "capabilities":["projects_read","session_status","plan_mode","native_commands"]
        }"""))
        assertTrue(standaloneOc58.sessionModes)
        assertTrue(standaloneOc58.planMode)
        assertTrue(standaloneOc58.slashCommands)
        assertTrue(runtimeCapabilities(standaloneOc58, emptyList(), OPENCODE_AGENT).sessionModes)
    }

    @Test fun explicitBackendDisablesMalformedOrMissingOptionalCapabilitiesAndReplacementDoesNotLeak() {
        val journal = JournalState()
        journal.hello(JSONObject("""{"ready":true,"instance":"one","backend":"codex","capabilities":["references","takeover"]}"""))
        var current = journal.backendCapabilities
        assertTrue(current.references && current.takeover)
        assertFalse(current.sessionStatus || current.projects)

        journal.hello(JSONObject("""{"ready":true,"instance":"one","backend":"opencode","capabilities":["references",7]}"""))
        current = journal.backendCapabilities
        assertEquals("OpenCode", current.label)
        assertFalse(current.references || current.takeover || current.projects)

        journal.hello(JSONObject("""{"ready":true,"instance":"one","backend":"opencode"}"""))
        current = journal.backendCapabilities
        assertFalse(current.sessionStatus || current.planMode || current.permissionProfiles || current.sessionLifecycle || current.projects || current.references || current.takeover)
    }

    @Test fun openCodeCapabilitiesKeepCoreChatAndBlockEveryOptionalRequest() {
        val capabilities = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"open","backend":"opencode","capabilities":[]}"""))
        for (method in listOf("threads/list", "threads/read", "threads/start", "turn/start", "turn/steer", "turn/interrupt", "decision/respond", "models/list", "status")) {
            assertTrue(method, capabilities.supports(method))
        }
        for (method in listOf("threads/status", "threads/mode", "threads/permissions", "threads/archive", "threads/unarchive", "threads/delete", "threads/fork", "threads/rename", "threads/takeover", "projects/list", "projects/create", "references/list", "plans/respond")) {
            assertFalse(method, capabilities.supports(method))
        }
        val withRename = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"codex","backend":"codex","capabilities":["session_lifecycle","session_rename"]}"""))
        assertTrue(withRename.sessionRename)
        assertTrue(withRename.supports("threads/rename"))
    }

    @Test fun decisionResetAndReplayReconcilePendingWithoutReanswering() {
        val stale = JSONObject("""{"decision_id":"stale"}""")
        var decisions = updatePendingDecisions(listOf(stale), "decision/reset", JSONObject())
        assertTrue(decisions.isEmpty())
        val approval = JSONObject("""{"decision_id":"approval","context":{"command":"echo fixture","availableDecisions":["accept","decline"]}}""")
        val question = JSONObject("""{"decision_id":"question","context":{"questions":[{"id":"choice","question":"Choose","options":[{"label":"Yes"}]}]}}""")
        decisions = updatePendingDecisions(decisions, "decision/required", approval)
        decisions = updatePendingDecisions(decisions, "decision/required", question)
        decisions = updatePendingDecisions(decisions, "decision/required", approval)
        assertEquals(listOf(approval, question), decisions)
        decisions = updatePendingDecisions(decisions, "decision/resolved", JSONObject("""{"decision_id":"approval"}"""))
        assertEquals(listOf(question), decisions)
        assertSame(decisions, updatePendingDecisions(decisions, "unrelated/event", JSONObject()))
        assertTrue(updatePendingDecisions(decisions, "decision/reset", JSONObject()).isEmpty())
        assertEquals("echo fixture", approval.getJSONObject("context").getString("command"))
    }
    @Test fun freshJournalAcceptsAnExplicitCheckpointAndThenRequiresContiguousFrames() {
        val journal = JournalState()
        journal.hello(JSONObject("""{"ready":true,"instance":"same","resynced":true,"cursor":85}"""))
        assertEquals(85L, journal.cursor)
        assertEquals("same", journal.instance)
        assertNotNull(journal.frame(JSONObject("""{"seq":86,"message":{"event":"decision/snapshot","params":{"data":[]}}}""")))
        assertThrows(IllegalArgumentException::class.java) { journal.frame(JSONObject("""{"seq":88,"message":{}}""")) }
    }

    @Test fun checkpointsCannotSkipSavedEventsOrAcceptInvalidCursors() {
        val saved = JournalState("same", 8)
        assertThrows(IllegalArgumentException::class.java) {
            saved.hello(JSONObject("""{"ready":true,"instance":"same","resynced":true,"cursor":85}"""))
        }
        assertEquals(8L, saved.cursor)
        for (value in listOf("-1", "0", "8.5", "\"85\"", "null", "9223372036854775808")) {
            val fresh = JournalState()
            assertThrows(IllegalArgumentException::class.java) {
                fresh.hello(JSONObject("""{"ready":true,"instance":"same","resynced":true,"cursor":$value}"""))
            }
            assertNull(fresh.instance)
            assertEquals(0L, fresh.cursor)
        }
    }
    @Test fun readsLargeHistoryAndFollowingFrameWithoutLosingBoundaries() {
        val body = "x".repeat(5 * 1024 * 1024)
        val input = ("{\"text\":\"" + body + "\"}\n{\"ready\":true}\n").byteInputStream().buffered()
        assertEquals(body, readFrame(input)!!.getString("text"))
        assertTrue(readFrame(input)!!.getBoolean("ready"))
        assertNull(readFrame(input))
    }

    @Test fun rejectsOversizedAndTruncatedFrames() {
        val huge = ("x".repeat(32 * 1024 * 1024 + 1)).byteInputStream().buffered()
        assertThrows(IllegalArgumentException::class.java) { readFrame(huge) }
        assertThrows(IllegalArgumentException::class.java) { readFrame("{\"text\":\"partial".byteInputStream()) }
        assertTrue(explainHostRejection("threads/read", "response_too_large").contains("host is still available"))
    }

    @Test fun takeoverOnlyTargetsRejectedResumes() {
        assertEquals("target", takeoverTarget("threads/resume", "Codex request failed: active_writer", "target"))
        assertEquals("", takeoverTarget("turn/start", "active_writer", "target"))
        assertEquals("", takeoverTarget("threads/resume", "request_rejected", "target"))
        assertEquals("", takeoverTarget("threads/resume", "active_writer", ""))
        assertTrue(explainHostRejection("threads/takeover", "takeover_unmanaged").contains("launcher"))
        assertTrue(explainHostRejection("threads/takeover", "takeover_uncertain").contains("Do not retry"))
    }

    @Test
    fun activeWriterRejectionExplainsDesktopOwnership() {
        assertEquals(
            "This session is active in Codex Desktop or another client. Close it there, then reconnect and retry.",
            explainHostRejection("threads/resume", "Codex request failed: active_writer")
        )
    }

    @Test
    fun unknownRejectionKeepsSafeCategoryForDiagnostics() {
        assertEquals(
            "Host rejected threads/list (request_rejected). Review session state before retrying.",
            explainHostRejection("threads/list", "request_rejected")
        )
    }

    @Test fun antigravityAttachmentRejectionsAreActionableWithoutEchoingUnknownDetails() {
        assertEquals(
            "Antigravity supports PNG, JPEG, GIF, and WebP images (up to 20 MiB) as well as text and media files up to 100 MiB.",
            explainHostRejection("turn/start", "select a PNG or JPEG image", ANTIGRAVITY_AGENT)
        )
        assertEquals(
            "Antigravity supports PNG, JPEG, GIF, and WebP images (up to 20 MiB) as well as text and media files up to 100 MiB.",
            explainHostRejection("turn/steer", "select a PNG or JPEG image", ANTIGRAVITY_AGENT)
        )
        assertEquals(
            "Antigravity attachments must be non-empty, up to 20 MiB per image (8 MiB embedded total) and 100 MiB per file.",
            explainHostRejection("turn/start", "attachment is empty or exceeds the size limit", ANTIGRAVITY_AGENT)
        )
        assertEquals(
            "Antigravity could not read an attachment. Check that it still exists and the host account can read it.",
            explainHostRejection("turn/steer", "attachment is not readable", ANTIGRAVITY_AGENT)
        )
        assertTrue(explainHostRejection("turn/start", "attachment is not readable", CODEX_AGENT).contains("100 MiB"))
        val unknown = explainHostRejection("turn/start", "private upstream URL with token=secret", ANTIGRAVITY_AGENT)
        assertFalse(unknown.contains("private upstream"))
        assertFalse(unknown.contains("secret"))
    }

    @Test fun externalOpenCodeUnavailableExplainsStoppedService() {
        val resumeMsg = explainHostRejection("threads/resume", "external OpenCode service is unavailable", OPENCODE_AGENT)
        val deleteMsg = explainHostRejection("threads/delete", "external OpenCode service is unavailable", OPENCODE_AGENT)
        val projectDeleteMsg = explainHostRejection(
            "projects/delete",
            "could not delete 1 project conversation(s): external OpenCode service is unavailable",
            OPENCODE_AGENT,
        )
        assertTrue("Expected clear OpenCode service message, got: $resumeMsg", resumeMsg.contains("opencode serve --service"))
        assertEquals(resumeMsg, deleteMsg)
        assertEquals(resumeMsg, projectDeleteMsg)
        assertFalse(resumeMsg.contains("request_rejected"))
        assertFalse(resumeMsg.contains("Update modex-host"))
    }

    @Test fun quotesRemotePaths() {
        assertEquals("exec '/opt/host'\"'\"'s app' --attach --heartbeat --state-dir '/state $(id)' --cursor 0", remoteCommand("/opt/host's app", "/state $(id)", 0, null))
        assertEquals("exec \"\$HOME\"/.local/bin/modex-host --attach --heartbeat --state-dir \"\$HOME\"/.local/state/modex-phone --cursor 0", remoteCommand("", "", 0, null))
        val cid = generateClientId()
        assertTrue(validClientId(cid))
        assertEquals(
            "exec env MODEX_CLIENT_ID=$cid \"\$HOME\"/.local/bin/modex-host --attach --heartbeat --state-dir \"\$HOME\"/.local/state/modex-phone --cursor 0",
            remoteCommand("", "", 0, null, cid),
        )
    }
    @Test fun rejectsInvalidPathAndCursor() {
        for (path in listOf("relative", "/host\ncmd")) {
            assertThrows(IllegalArgumentException::class.java) { remoteCommand(path, "/state", 0, null) }
        }
        assertThrows(IllegalArgumentException::class.java) { remoteCommand("/host", "/state", 1, null) }
        for (badCid in listOf("short", "bad;id0123456789abcdef", "0123456789abcdef\n")) {
            assertThrows(IllegalArgumentException::class.java) { remoteCommand("/host", "/state", 0, null, badCid) }
        }
    }
    @Test fun journalChecksGapsDuplicatesAndInstances() {
        val journal = JournalState()
        journal.hello(JSONObject("""{"ready":true,"instance":"one"}"""))
        assertNotNull(journal.frame(JSONObject("""{"seq":1,"message":{"id":1,"result":{}}}""")))
        assertNull(journal.frame(JSONObject("""{"seq":1,"message":{}}""")))
        assertThrows(IllegalArgumentException::class.java) { journal.frame(JSONObject("""{"seq":3,"message":{}}""")) }
        assertEquals(1L, journal.cursor)
        assertThrows(IllegalArgumentException::class.java) { journal.hello(JSONObject("""{"ready":true,"instance":"two"}""")) }
    }
    @Test fun cursorAdvancesOnlyAfterSuccessfulApply() {
        val journal = JournalState()
        val frame = JSONObject("""{"seq":1,"message":{}}""")
        assertThrows(IllegalStateException::class.java) { journal.frame(frame) { error("Reducer failed") } }
        assertEquals(0L, journal.cursor)
        journal.frame(frame) { assertEquals(0L, journal.cursor) }
        assertEquals(1L, journal.cursor)
    }
    @Test fun reportsFailedTurnsWithoutLeakingRawProviderDetails() {
        val failed = JSONObject("""{"turn":{"status":"failed","error":{"message":"403 Forbidden: secret URL and key","codexErrorInfo":{"httpConnectionFailed":{"httpStatusCode":403}}}}}""")
        assertEquals("Provider rejected this turn (HTTP 403). Check model access and API key permissions; choose an allowed model for a new chat.", turnFailure(failed))
        assertEquals("Turn failed. Check the model/provider on the host before retrying.", turnFailure(JSONObject("""{"turn":{"status":"failed"}}""")))
        assertNull(turnFailure(JSONObject("""{"turn":{"status":"completed"}}""")))
        assertNull(turnFailure(JSONObject("""{"error":{"message":"temporary"},"willRetry":true}""")))
    }
    @Test fun approvalDetailsPreservePermissionContextWithoutJSONEnvelopes() {
        val context = JSONObject("""{"command":"printf MODEX_APPROVAL_OK","cwd":"/work/space","reason":"Harmless test","kind":"exec","additionalPermissions":{"fileSystem":{"write":["/tmp/example"]}},"networkApprovalContext":{"host":"example.com","port":443},"optional":null}""")
        val fields = approvalDetails(context).toMap()
        assertEquals("printf MODEX_APPROVAL_OK", fields["Command"])
        assertEquals("/work/space", fields["Working directory"])
        assertEquals("Harmless test", fields["Why approval is needed"])
        assertTrue(fields.getValue("Additional permissions").contains("/tmp/example"))
        assertTrue(fields.getValue("Network access").contains("example.com"))
        assertFalse(fields.containsKey("optional"))
        assertFalse(fields.getValue("Additional permissions").contains("{"))
        assertEquals(emptyList<Pair<String, String>>(), approvalDetails(JSONObject()))
    }
    @Test fun restoresJournalWithoutReplayingHandledFrames() {
        val journal = JournalState("saved-instance", 8)
        journal.hello(JSONObject("""{"ready":true,"instance":"saved-instance"}"""))
        assertNull(journal.frame(JSONObject("""{"seq":8,"message":{}}""")))
        journal.frame(JSONObject("""{"seq":9,"message":{}}"""))
        assertEquals(9L, journal.cursor)
        assertThrows(IllegalArgumentException::class.java) { JournalState(null, 8) }
    }
    @Test fun computesPinnedSHA256Fingerprint() {
        assertEquals("SHA256:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU", fingerprint(byteArrayOf()))
    }
    @Test fun projectDeletionRequiresExplicitCapability() {
        assertFalse(BackendCapabilities.LegacyCodex.projectDeletion)
        assertFalse(BackendCapabilities.LegacyCodex.supports("projects/delete"))
        val enabled = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"backend":"codex","capabilities":["projects","project_deletion"]}"""))
        assertTrue(enabled.projectDeletion)
        assertTrue(enabled.supports("projects/delete"))
    }

    @Test fun journalAdvancesCursorOnContiguousNonObjectMessageAndFailsClosedOnCorruptSeq() {
        val journal = JournalState()
        journal.hello(JSONObject("""{"ready":true,"instance":"one"}"""))
        var applied = 0
        assertNotNull(journal.frame(JSONObject("""{"seq":1,"message":{"event":"ok"}}""")) { applied++ })
        assertEquals(1L, journal.cursor)
        assertEquals(1, applied)

        // Contiguous seq with null, scalar, or missing message must advance cursor so the next valid frame does not trigger a fake journal gap.
        assertNull(journal.frame(JSONObject().put("seq", 2).put("message", JSONObject.NULL)) { applied++ })
        assertEquals(2L, journal.cursor)
        assertNull(journal.frame(JSONObject().put("seq", 3).put("message", "not-an-object")) { applied++ })
        assertEquals(3L, journal.cursor)
        assertNull(journal.frame(JSONObject().put("seq", 4)) { applied++ })
        assertEquals(4L, journal.cursor)
        assertEquals(1, applied)

        // Next contiguous valid frame applies cleanly.
        assertNotNull(journal.frame(JSONObject("""{"seq":5,"message":{"event":"recovered"}}""")) { applied++ })
        assertEquals(5L, journal.cursor)
        assertEquals(2, applied)

        // Missing or non-numeric seq stays fail-closed (never silently skips framing corruption).
        assertThrows(org.json.JSONException::class.java) { journal.frame(JSONObject("""{"message":{"event":"no-seq"}}""")) }
        assertThrows(org.json.JSONException::class.java) { journal.frame(JSONObject("""{"seq":"bad","message":{"event":"bad-seq"}}""")) }
        assertThrows(IllegalArgumentException::class.java) { journal.frame(JSONObject("""{"seq":7,"message":{"event":"gap"}}""")) }
        assertEquals(5L, journal.cursor)
    }

    @Test fun approvalDetailsAndChangesParseAutoReviewAndUnifiedDiffs() {
        val context = JSONObject("""{
            "autoReview":"sensitive path write",
            "changes":[
                {"path":"src/Main.kt","diff":"@@ -1,2 +1,2 @@\n-val x = 1\n+val x = 2\n"},
                {"path":"","diff":"+ignored"},
                {"path":"missing-diff.kt"},
                "not-an-object"
            ]
        }""")
        val details = approvalDetails(context)
        assertTrue(details.any { it.first == "Auto-review trigger" && it.second == "sensitive path write" })
        assertTrue(details.none { it.first.equals("changes", ignoreCase = true) })

        val changes = parseApprovalChanges(context)
        assertEquals(1, changes.size)
        assertEquals("src/Main.kt", changes.single().path)
        assertEquals("Main.kt", changes.single().name)
        assertEquals(1, changes.single().added)
        assertEquals(1, changes.single().removed)

        val headerOnlyContext = JSONObject("""{
            "changes":[{"path":"src/HeaderOnly.kt","diff":"diff --git a/src/HeaderOnly.kt b/src/HeaderOnly.kt\n--- a/src/HeaderOnly.kt\n+++ b/src/HeaderOnly.kt\n"}]
        }""")
        assertTrue(parseApprovalChanges(headerOnlyContext).isEmpty())
    }

    @Test fun optCleanStringHandlesNullCoercionTypesAndTrimming() {
        val obj = JSONObject(
            """{
            "literalNull":"null",
            "padded":"  hello world  ",
            "whitespaceOnly":"   ",
            "intVal":42,
            "doubleVal":3.5,
            "boolVal":true,
            "nested":{"inner":"x"}
        }"""
        ).put("jsonNull", JSONObject.NULL)

        assertEquals("", obj.optCleanString("jsonNull"))
        assertEquals("", obj.optCleanString("missing"))
        assertEquals("null", obj.optCleanString("literalNull"))
        assertEquals("hello world", obj.optCleanString("padded"))
        assertEquals("  hello world  ", obj.optCleanString("padded", trim = false))
        assertEquals("", obj.optCleanString("whitespaceOnly"))
        assertEquals("   ", obj.optCleanString("whitespaceOnly", trim = false))
        assertEquals("42", obj.optCleanString("intVal"))
        assertEquals("3.5", obj.optCleanString("doubleVal"))
        assertEquals("true", obj.optCleanString("boolVal"))
        assertEquals("", obj.optCleanString("nested"))
    }

    @Test fun buildsWindowsDualShellAttachCommandsAndRejectsInjection() {
        val cid = generateClientId()
        assertEquals(
            "modex-host.exe --attach --heartbeat --cursor 0 --client-id $cid",
            remoteCommand("", "", 0, null, cid, platform = HostPlatform.WINDOWS),
        )
        assertEquals(
            """C:\Users\dev\.local\bin\modex-host.exe --attach --heartbeat --state-dir "C:\Users\My Name\modex-phone" --cursor 42 --instance "inst-1" --client-id $cid""",
            remoteCommand(
                binary = """C:\Users\dev\.local\bin\modex-host.exe""",
                state = """C:\Users\My Name\modex-phone\""",
                cursor = 42,
                instance = "inst-1",
                clientId = cid,
                platform = HostPlatform.WINDOWS,
            ),
        )
        assertEquals(
            """modex-host.exe --attach --heartbeat --state-dir "C:\\" --cursor 1 --instance "inst.2:prod"""",
            remoteCommand(
                binary = "",
                state = """C:\""",
                cursor = 1,
                instance = "inst.2:prod",
                platform = HostPlatform.WINDOWS,
            ),
        )
        assertEquals(
            """"C:\ProgramFiles(x86)\Modex\modex-host.exe" --attach --heartbeat --state-dir "C:\Users\a(b)" --cursor 0""",
            remoteCommand(
                binary = """C:\ProgramFiles(x86)\Modex\modex-host.exe""",
                state = """C:\Users\a(b)""",
                cursor = 0,
                instance = null,
                platform = HostPlatform.WINDOWS,
            ),
        )
        assertEquals(
            """"C:\Program Files\Modex\modex-host.exe" --attach --heartbeat --cursor 0""",
            remoteCommand(
                binary = """C:\Program Files\Modex\modex-host.exe""",
                state = "",
                cursor = 0,
                instance = null,
                platform = HostPlatform.WINDOWS,
            ),
        )
        assertEquals(
            """& "C:\ProgramFiles(x86)\Modex\modex-host.exe" --attach --heartbeat --cursor 0""",
            remoteCommand(
                binary = """C:\ProgramFiles(x86)\Modex\modex-host.exe""",
                state = "",
                cursor = 0,
                instance = null,
                platform = HostPlatform.WINDOWS,
                powerShellCallOperator = true,
            ),
        )
        for (unsafe in listOf(
            """\\server\share\modex-host.exe""",
            """C:\bad&calc.exe""",
            """C:\bad|pipe""",
            """C:\bad${'$'}var""",
            """C:\bad^caret.exe""",
            """C:\bad!bang.exe""",
            """C:\bad{brace}.exe""",
            """C:\bad@splat.exe""",
            """C:\bad#hash.exe""",
        )) {
            assertThrows(IllegalArgumentException::class.java) {
                remoteCommand(unsafe, "", 0, null, platform = HostPlatform.WINDOWS)
            }
        }
        for (badInstance in listOf("bad&inst", "(whoami)", "@{a=1}", "a,b", "inst with space", """inst\slash""")) {
            assertThrows(IllegalArgumentException::class.java) {
                remoteCommand("modex-host.exe", """C:\state""", 0, badInstance, platform = HostPlatform.WINDOWS)
            }
        }
    }
}
