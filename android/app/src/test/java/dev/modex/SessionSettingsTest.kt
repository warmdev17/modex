package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class SessionSettingsTest {
    @Test fun unsupportedOptionalFieldsAreOmittedWithoutChangingTextFilesOrDraftReferences() {
        val skill = PromptReference("skill", "review", "/skill", "Review", "", "user", true, "\$review")
        val file = Attachment("/tmp/report.txt", "report.txt", "file", 12)
        val capabilities = BackendCapabilities.fromReady(JSONObject("""{"ready":true,"instance":"open","backend":"opencode","capabilities":[]}"""))

        val start = capabilities.supportedNewThreadParams("open-model", "full-access", "/cached/project", "cached-project")
        assertEquals("open-model", start.getString("model"))
        assertTrue(start.getBoolean("standalone"))
        assertFalse(start.has("permission_mode"))
        assertFalse(start.has("workspace"))
        assertFalse(start.has("project_id"))

        val turn = capabilities.supportedTurnStartParams("thread", "Use \$review as ordinary text", "open-model", files = listOf(file), references = listOf(skill))
        assertEquals("Use \$review as ordinary text", turn.getString("text"))
        assertEquals("/tmp/report.txt", turn.getJSONArray("attachments").getJSONObject(0).getString("path"))
        assertFalse(turn.has("references"))
    }

    @Test fun defaultInheritsHostWithoutPermissionOverride() {
        val params = newThreadParams("", "host-default")
        assertEquals(0, params.length())
    }
    @Test fun explicitModeAndModelAreSerialized() {
        val params = newThreadParams("custom-model", "read-only")
        assertEquals("read-only", params.getString("permission_mode"))
        assertEquals("custom-model", params.getString("model"))
    }
    @Test fun turnModelIsOptionalAndValidatedBySharedBuilder() {
        assertFalse(turnStartParams("thread", "hello", "").has("model"))
        assertEquals("gpt-5.6-sol", turnStartParams("thread", "hello", "gpt-5.6-sol").getString("model"))
        assertEquals("custom-model", turnStartParams("thread", "hello", " custom-model ").getString("model"))
    }
    @Test fun composerRejectsInvalidModelIds() {
        assertTrue(validModelId(""))
        assertTrue(validModelId("gpt-5.6-sol"))
        assertFalse(validModelId("   "))
        assertFalse(validModelId("bad\nmodel"))
        assertFalse(validModelId("m".repeat(257)))
        assertFalse(validModelId("é".repeat(129)))
    }
    @Test fun catalogUsesModelIdAndOnlyAdvertisedEfforts() {
        val models = readModels(JSONObject("""{"data":[{"id":"picker-id","model":"custom","displayName":"Custom","defaultReasoningEffort":"medium","supportedReasoningEfforts":[{"reasoningEffort":"low","description":"Fast"},{"reasoningEffort":"medium","description":"Balanced"}]}]}"""))
        assertEquals("custom", models.single().model)
        assertEquals(listOf("low", "medium"), models.single().efforts.map { it.first })
        assertEquals("medium", models.single().defaultEffort)
        assertEquals("high", turnStartParams("t", "hello", "custom", "high").getString("effort"))
        assertFalse(turnStartParams("t", "hello", "custom", "").has("effort"))
        assertFalse(validEffort("bad\neffort"))
    }
    @Test fun openCodeCataloguePreservesProviderWhenModelsShareAName() {
        val models = readModels(JSONObject("""{"data":[
            {"id":"p1/m1","model":"p1/m1","displayName":"m1"},
            {"id":"p2/m1","model":"p2/m1","displayName":"m1"}
        ]}""")).distinctBy { it.model }
        assertEquals(listOf("p1/m1", "p2/m1"), models.map { it.model })
        val picked = models[1].model
        assertTrue(ambiguousOpenCodeModel("m1", models))
        assertFalse(ambiguousOpenCodeModel("m1", models.take(1)))
        assertFalse(ambiguousOpenCodeModel(picked, models))
        assertEquals("p2/m1", newThreadParams(picked, "host-default").getString("model"))
        assertEquals("p2/m1", turnStartParams("thread", "hello", picked).getString("model"))
    }
    @Test fun projectsKeepSameNamedFoldersSeparateAcrossPlatforms() {
        assertEquals("modex", projectName("/home/me/modex"))
        assertEquals("modex", projectName("C:\\Work\\modex"))
        assertEquals("/", projectName("/"))
        val result = withWorkspace(turnStartParams("t", "hi", ""), "/other")
        assertEquals("/other", result.getString("workspace"))
        assertFalse(withWorkspace(JSONObject(), "").has("workspace"))
    }
    @Test fun standaloneChatNeverBecomesAProjectFromItsFolder() {
        val projects = listOf(RemoteProject("real", "Modex", listOf("/work/modex")), RemoteProject("empty", "Empty", listOf("/work/empty")))
        val groups = projectSessions(projects, listOf("member", "standalone"), mapOf("member" to "real"))
        assertEquals(listOf("member"), groups["real"])
        assertEquals(emptyList<String>(), groups["empty"])
        assertFalse(groups.values.flatten().contains("standalone"))
    }
    @Test fun projectlessAndCanonicalMembershipRemainDistinctFromUnassigned() {
        val data = org.json.JSONArray("""[{"id":"standalone","projectId":null,"projectless":true},{"id":"native","projectId":null},{"id":"empty","projectId":""},{"id":"canonical","projectId":"real","projectless":true}]""")
        val membership = readProjectMembership(data)
        assertEquals(mapOf("standalone" to "", "canonical" to "real"), membership)
    }
    @Test fun nativeSessionsJoinExistingProjectsByRootWithoutInventingProjects() {
        val projects = listOf(RemoteProject("modex", "Modex", listOf("/work/modex")), RemoteProject("nested", "Nested", listOf("/work/modex/tools")))
        val threads = listOf("current", "hello", "child", "outside", "standalone", "explicit", "other")
        val paths = mapOf("current" to "/work/modex", "hello" to "/work/modex/", "child" to "/work/modex/tools/src", "outside" to "/work/modex-other", "standalone" to "/work/modex", "explicit" to "/work/modex/tools", "other" to "/tmp/new-chat")
        val groups = projectSessions(projects, threads, mapOf("standalone" to "", "explicit" to "modex"), paths)
        assertEquals(listOf("current", "hello", "explicit"), groups["modex"])
        assertEquals(listOf("child"), groups["nested"])
        assertEquals(2, groups.size)
    }
    @Test fun projectGroupingHandlesWindowsAndAmbiguousRoots() {
        val projects = listOf(RemoteProject("windows", "Windows", listOf("C:\\Work\\Modex")), RemoteProject("a", "A", listOf("/same")), RemoteProject("b", "B", listOf("/same")))
        val groups = projectSessions(projects, listOf("windows", "ambiguous"), emptyMap(), mapOf("windows" to "c:/work/modex/src", "ambiguous" to "/same"))
        assertEquals(listOf("windows"), groups["windows"])
        assertTrue(groups["a"].isNullOrEmpty())
        assertTrue(groups["b"].isNullOrEmpty())
    }
    @Test fun missingSettingsAreUnknown() {
        val label = sessionSettingsLabel(JSONObject())
        assertTrue(label.contains("Sandbox: Unknown"))
        assertTrue(label.contains("Approvals: Unknown"))
    }
    @Test fun usesReturnedSettingsRatherThanRequestedMode() {
        val label = sessionSettingsLabel(JSONObject("""{"thread":{"modelProvider":"third-party"},"model":"custom-model","sandbox":"readOnly","approval_policy":"on-request","approvals_reviewer":"user"}"""))
        assertTrue(label.contains("third-party"))
        assertTrue(label.contains("Read-only"))
        assertTrue(label.contains("on-request"))
    }
    @Test fun unifiedEffortLabelsDescriptionsAndPermissionProfileLabels() {
        assertEquals("Low", effortDisplayLabel("low"))
        assertEquals("Medium", effortDisplayLabel("medium"))
        assertEquals("High", effortDisplayLabel("high"))
        assertEquals("Extra high", effortDisplayLabel("xhigh"))
        assertEquals("Extended", effortDisplayLabel("high", "Extended"))
        assertEquals("Auto", effortDisplayLabel("auto"))
        assertTrue(defaultEffortDescription("low").isNotBlank())
        assertTrue(defaultEffortDescription("medium").isNotBlank())
        assertTrue(defaultEffortDescription("high").isNotBlank())
        assertTrue(defaultEffortDescription("xhigh").isNotBlank())
        assertEquals("Default (ask)", permissionProfileLabel(":default"))
        assertEquals("Full access", permissionProfileLabel(":danger-full-access"))
        assertEquals("Workspace write", permissionProfileLabel(":workspace"))
        assertEquals("Read-only", permissionProfileLabel(":read-only"))
        assertEquals("Claude Code", formatRuntimeLabel(CLAUDE_AGENT))
        assertEquals(CLAUDE_AGENT, legacyInferAgentFromThreadId("cc:1400bbcc-ce04-49b9-af6a-d0e02b2b4c11"))
        val ccSub = "cc-sub:1400bbcc-ce04-49b9-af6a-d0e02b2b4c11:tu_1"
        assertEquals(CLAUDE_AGENT, legacyInferAgentFromThreadId(ccSub))
        assertTrue(legacyIsSubagentThreadId(ccSub))
        assertTrue(legacyCanOpenSubagent(CLAUDE_AGENT, ccSub))

        val hostCaps = BackendCapabilities.fromReady(
            JSONObject("""{"ready":true,"instance":"h1","backend":"codex","capabilities":["goals","runtime_routing","session_status","plan_mode","permission_profiles","subagents"]}"""),
        )
        val claudeAgent = ChatAgent(
            id = CLAUDE_AGENT,
            label = "Claude Code",
            ready = true,
            capabilities = setOf("goals", "steer", "steer_attachments", "subagents", "plan_mode", "permission_profiles", "context_usage", "live_token_usage"),
        )
        val claudeCaps = runtimeCapabilities(hostCaps, listOf(claudeAgent), CLAUDE_AGENT)
        assertTrue(claudeCaps.goals)
        assertTrue(claudeCaps.steer)
        assertTrue(claudeCaps.steerAttachments)
        assertTrue(claudeCaps.subagents)
        assertTrue(claudeCaps.planMode)
        assertTrue(claudeCaps.permissionProfiles)
    }
}
