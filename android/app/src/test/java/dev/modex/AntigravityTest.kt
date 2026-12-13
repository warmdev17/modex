package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class AntigravityTest {
    private fun JSONObject.keysSet() = keys().asSequence().toSet()

    @Test fun agentCatalogKeepsValidRuntimesAndReadinessReason() {
        val agents = readChatAgents(JSONObject("""{"data":[
            {"id":"codex","label":"Codex","ready":true},
            {"id":"antigravity","label":"Antigravity","ready":false,"reason":"Sign in to Antigravity"},
            {"id":"future","label":"Future","ready":true},
            {"id":"../bad","label":"Invalid","ready":true},
            {"id":"UPPER","label":"BadCase","ready":true}
        ]}"""))

        assertEquals(listOf("codex", "antigravity", "future"), agents.map { it.id })
        assertTrue(agents.first().ready)
        assertEquals("Sign in to Antigravity", agents[1].reason)
        assertTrue(agents.last().ready)
    }

    @Test fun antigravityChatCreationOmitsCodexSettings() {
        val params = newThreadParams(
            model = "gpt-test",
            mode = "full-access",
            workspace = "/work/project",
            projectId = "project-1",
            agent = "antigravity",
        )

        assertEquals(setOf("agent", "workspace", "project_id"), params.keysSet())
        assertEquals("antigravity", params.getString("agent"))
    }

    @Test fun standaloneAntigravityChatKeepsStandaloneContract() {
        val params = newThreadParams("gpt-test", "read-only", standalone = true, agent = "antigravity")

        assertEquals(setOf("agent", "standalone"), params.keysSet())
        assertTrue(params.getBoolean("standalone"))
    }

    @Test fun antigravityAttachmentTurnsOmitCodexOnlyFields() {
        val reference = PromptReference("skill", "review", "/work/SKILL.md", "Review", "", "review", true, "@review")
        val params = turnStartParams(
            "agy:thread",
            "hello @review",
            "gpt-test",
            "high",
            attachments = listOf(Attachment("/tmp/a.txt", "a.txt", "file", 1)),
            references = listOf(reference),
            agent = "antigravity",
        )

        assertEquals(setOf("thread_id", "text", "attachments"), params.keysSet())
        assertEquals("/tmp/a.txt", params.getJSONArray("attachments").getJSONObject(0).getString("path"))
        assertFalse(params.has("model"))
        assertFalse(params.has("effort"))
        assertFalse(params.has("references"))
    }

    @Test fun antigravityFollowUpContainsOnlyTheExactTurnTextAndWorkspace() {
        val params = turnSteerParams("agy:thread", "exact-turn", "continue", "/work/project")

        assertEquals(setOf("thread_id", "turn_id", "text", "workspace"), params.keysSet())
        assertEquals("agy:thread", params.getString("thread_id"))
        assertEquals("exact-turn", params.getString("turn_id"))
        assertEquals("continue", params.getString("text"))
        assertEquals("/work/project", params.getString("workspace"))
    }

    @Test fun antigravityFollowUpAcknowledgementRequiresTheCapturedTurn() {
        assertTrue(validSteerAcknowledgement(JSONObject("""{"turnId":"exact-turn"}"""), "exact-turn"))
        assertFalse(validSteerAcknowledgement(JSONObject("""{"turnId":"other-turn"}"""), "exact-turn"))
        assertFalse(validSteerAcknowledgement(JSONObject("""{"turn":{"id":"exact-turn"}}"""), "exact-turn"))
        assertFalse(validSteerAcknowledgement(JSONObject(), "exact-turn"))
    }

    @Test fun threadMetadataWinsBeforeAntigravityPrefixFallback() {
        assertEquals("codex", threadAgent(JSONObject("""{"id":"agy:legacy","agent":"codex"}""")))
        assertEquals("antigravity", threadAgent(JSONObject("""{"id":"agy:restored"}""")))
        assertEquals("codex", threadAgent(JSONObject("""{"id":"ordinary"}""")))
    }

    @Test fun nativeSessionOptionsUseAcknowledgedChoicesAndLabels() {
        val options = readAntigravityOptions(JSONObject("""{"options":[
            {"id":"model","currentValue":"fixture-alt","options":[
                {"value":"fixture-default","name":"Default"},{"value":"fixture-alt","name":"Alternate"}]},
            {"id":"thought_level","currentValue":"high","options":[{"value":"high","name":"High"}]},
            {"id":"unsupported","currentValue":"a","options":[{"value":"a","name":"Private"}]}
        ]}"""))

        assertEquals(listOf("model", "thought_level"), options.map { it.id })
        assertEquals(listOf("Alternate", "High"), options.map { it.currentLabel })
        assertEquals(setOf("fixture-default", "fixture-alt"), options.first().values.keys)
        assertTrue(readAntigravityOptions(JSONObject("""{"options":[]}""")).isEmpty())
    }

    @Test fun nativeModeUsesTheRuntimeCatalogWithoutInventingChoices() {
        val options = readAntigravityOptions(JSONObject("""{"options":[
            {"id":"mode","currentValue":"review-first","options":[
                {"value":"review-first","name":"Review first","description":"Plan before editing"},
                {"value":"ship-it","name":"Ship it","description":"Apply changes directly"}]}
        ]}"""))

        assertEquals(listOf("mode"), options.map { it.id })
        assertEquals("Review first", options.single().currentLabel)
        assertEquals(setOf("review-first", "ship-it"), options.single().values.keys)
        assertEquals("Plan before editing", options.single().descriptions["review-first"])
    }

    @Test fun nativeChoiceDescriptionsArePlainTextAndBounded() {
        val option = readAntigravityOptions(JSONObject().put("options", org.json.JSONArray().put(
            JSONObject().put("id", "mode").put("currentValue", "default").put("options", org.json.JSONArray().put(
                JSONObject().put("value", "default").put("name", "Default").put("description", "x".repeat(600))
            ))
        ))).single()

        assertEquals(512, option.descriptions.getValue("default").length)
        assertTrue(AntigravityOption("model", "a", mapOf("a" to "A")).descriptions.isEmpty())
    }

    @Test fun malformedNativeModeCurrentValueIsNotUsable() {
        for (current in listOf("", "removed")) {
            val options = readAntigravityOptions(JSONObject("""{"options":[
                {"id":"mode","currentValue":"$current","options":[{"value":"default","name":"Default"}]}
            ]}"""))
            assertTrue("current=$current", options.isEmpty())
        }
    }

    @Test fun modeRecoveryFlagDefaultsFalseAndRejectsMalformedValues() {
        val options = """"options":[{"id":"mode","currentValue":"default","options":[{"value":"default","name":"Default"}]}]"""

        assertFalse(readAntigravityOptionsSnapshot(JSONObject("{$options}"))!!.modeRestoreRequired)
        assertTrue(readAntigravityOptionsSnapshot(JSONObject("{$options,\"mode_restore_required\":true}"))!!.modeRestoreRequired)
        assertNull(readAntigravityOptionsSnapshot(JSONObject("{$options,\"mode_restore_required\":\"true\"}")))
        assertNull(readAntigravityOptionsSnapshot(JSONObject("{$options,\"mode_restore_required\":null}")))
    }

    @Test fun antigravityChatCreationIncludesStartOptionsWhenEnabled() {
        val params = newThreadParams(
            model = "gemini-4-neon",
            mode = "plan",
            workspace = "/work/project",
            projectId = "project-1",
            agent = "antigravity",
            effort = "xhigh",
            includeAntigravityOptions = true,
        )

        assertEquals(setOf("agent", "workspace", "project_id", "model", "effort", "mode"), params.keysSet())
        assertEquals("gemini-4-neon", params.getString("model"))
        assertEquals("xhigh", params.getString("effort"))
        assertEquals("plan", params.getString("mode"))
        assertFalse(params.has("permission_mode"))
    }

    @Test fun antigravityFollowUpIncludesAttachmentsWhenEnabled() {
        val params = turnSteerParams(
            "agy:thread",
            "exact-turn",
            "continue",
            "/work/project",
            attachments = listOf(Attachment("/tmp/a.png", "a.png", "image", 42)),
        )

        assertEquals(setOf("thread_id", "turn_id", "text", "workspace", "attachments"), params.keysSet())
        assertEquals("/tmp/a.png", params.getJSONArray("attachments").getJSONObject(0).getString("path"))
    }

    @Test fun legacyAgentHostCanAdvertiseOptionsWithoutEnablingSharedRouting() {
        val host = BackendCapabilities.fromReady(JSONObject("""{
            "backend":"codex","capabilities":["agent_discovery","antigravity_session_options","plan_mode"]
        }"""))
        val agy = runtimeCapabilities(host, emptyList(), ANTIGRAVITY_AGENT)
        assertTrue(agy.supports("threads/options"))
        assertFalse(agy.planMode)
        assertFalse(host.runtimeRouting)
    }

    @Test fun antigravityAllowsLiveModelAndThinkingChangesDuringBusyTurnWhileBlockingMode() {
        assertTrue(canChangeAntigravityOption("model", busy = true, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        assertTrue(canChangeAntigravityOption("thought_level", busy = true, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        assertFalse(canChangeAntigravityOption("mode", busy = true, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        // Pending decision, uncertain options, or mode-restore-required still block model changes.
        assertFalse(canChangeAntigravityOption("model", busy = true, historyLoading = false, uncertain = false, hasPendingDecision = true, modeRestoreRequired = false))
        assertFalse(canChangeAntigravityOption("model", busy = false, historyLoading = false, uncertain = true, hasPendingDecision = false, modeRestoreRequired = false))
        assertFalse(canChangeAntigravityOption("model", busy = false, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = true))
        assertTrue(canChangeAntigravityOption("mode", busy = false, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = true))
    }

    @Test fun orchestratorRoleOptionsParseGroupsAndGateBusyTurns() {
        val options = readAntigravityOptions(JSONObject("""{
            "thread_id":"agy-1",
            "options":[
                {"id":"model","currentValue":"gemini-pro-orchestrator-neon","options":[{"value":"gemini-pro-orchestrator-neon","name":"Orchestrator (Neon)"}]},
                {"id":"orchestrator_planner","currentValue":"Gemini 4 Neon (High)","options":[
                    {"value":"Gemini 4 Neon (High)","name":"Gemini 4 Neon (High)","group":"Gemini 4 Neon","description":"high"},
                    {"value":"Gemini 4 Neon (XHigh)","name":"Gemini 4 Neon (XHigh)","group":"Gemini 4 Neon","description":"xhigh"},
                    {"value":"Claude Opus 5.5 (High)","name":"Claude Opus 5.5 (High)","group":"Claude Opus 5.5","description":"high"}
                ]},
                {"id":"orchestrator_executor","currentValue":"Gemini 4 Hydrogen (Low)","options":[
                    {"value":"Gemini 4 Hydrogen (Low)","name":"Gemini 4 Hydrogen (Low)","group":"Gemini 4 Hydrogen","description":"low"},
                    {"value":"Gemini 4 Hydrogen (High)","name":"Gemini 4 Hydrogen (High)","group":"Gemini 4 Hydrogen","description":"high"},
                    {"value":"Legacy Custom","name":"Legacy Custom","group":"Legacy Custom","description":"default"}
                ]}
            ]
        }"""))
        val planner = options.first { it.id == "orchestrator_planner" }
        val executor = options.first { it.id == "orchestrator_executor" }
        assertEquals("Gemini 4 Neon", planner.groups["Gemini 4 Neon (High)"])
        assertEquals("Claude Opus 5.5", planner.groups["Claude Opus 5.5 (High)"])

        assertFalse(canChangeAntigravityOption("orchestrator_planner", busy = true, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        assertFalse(canChangeAntigravityOption("orchestrator_executor", busy = true, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        assertTrue(canChangeAntigravityOption("orchestrator_planner", busy = false, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        assertTrue(canChangeAntigravityOption("orchestrator_executor", busy = false, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = false))
        assertFalse(canChangeAntigravityOption("orchestrator_planner", busy = false, historyLoading = false, uncertain = false, hasPendingDecision = false, modeRestoreRequired = true))

        val (plannerFamilies, plannerCurrent) = orchestratorRolePickerModel(planner)
        assertEquals("Gemini 4 Neon" to "high", plannerCurrent)
        assertEquals(listOf("Gemini 4 Neon", "Claude Opus 5.5"), plannerFamilies.map { it.family })
        assertEquals("Claude Opus 5.5 (High)", pickOrchestratorFamilyValue(plannerFamilies[1], "xhigh"))

        val (execFamilies, execCurrent) = orchestratorRolePickerModel(executor)
        assertEquals("Gemini 4 Hydrogen" to "low", execCurrent)
        assertEquals("Legacy Custom", pickOrchestratorFamilyValue(execFamilies[1], "low"))
        assertEquals("Gemini 4 Hydrogen (High)", pickOrchestratorFamilyValue(execFamilies[0], "medium"))

        val canonicalOptions = readAntigravityOptions(JSONObject("""{
            "thread_id":"agy-2",
            "options":[
                {"id":"model","currentValue":"gemini-pro-orchestrator","options":[
                    {"value":"gemini-4-neon","name":"Gemini 4 Neon"},
                    {"value":"gemini-pro-orchestrator","name":"Orchestrator"}
                ]},
                {"id":"orchestrator_planner","currentValue":"Gemini 4 Carbon (High)","options":[
                    {"value":"Gemini 4 Carbon (High)","name":"Gemini 4 Carbon (High)","group":"Gemini 4 Carbon","description":"high"}
                ]}
            ]
        }"""))
        assertEquals("Gemini 4 Carbon", antigravitySecondaryModelLabel(canonicalOptions, "gemini-pro-orchestrator", ResolvedLanguage.EN))
        assertEquals("Orchestrator · Gemini 4 Carbon" to "", antigravitySheetModelAndEffortLabels(canonicalOptions, "gemini-pro-orchestrator", "Orchestrator", "Default", ResolvedLanguage.EN))
        assertEquals("", antigravitySecondaryModelLabel(canonicalOptions, "gemini-4-neon", ResolvedLanguage.EN))
        val regularOptions = listOf(
            AntigravityOption("model", "gemini-4-neon", mapOf("gemini-4-neon" to "Gemini 4 Neon")),
            AntigravityOption("thought_level", "high", mapOf("high" to "High")),
        )
        assertEquals("High", antigravitySecondaryModelLabel(regularOptions, "gemini-4-neon", ResolvedLanguage.EN))
        assertEquals("Gemini 4 Neon" to "High", antigravitySheetModelAndEffortLabels(regularOptions, "gemini-4-neon", "Gemini 4 Neon", "Default", ResolvedLanguage.EN))
        assertEquals("", antigravitySecondaryModelLabel(regularOptions, "gemini-pro-orchestrator", ResolvedLanguage.EN))
    }
}
