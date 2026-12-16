package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class SharedAgentChatsTest {
    @Test fun nativeDiscoveryWarningOnlyDisplaysTheKnownSafeCode() {
        assertEquals("Antigravity discovery unavailable. Showing saved conversations; refresh to retry.",
            threadDiscoveryWarning(JSONObject().put("discovery_warning", "antigravity_unavailable")))
        assertEquals("OpenCode discovery unavailable. Showing saved conversations; refresh to retry.",
            threadDiscoveryWarning(JSONObject().put("discovery_warning", "opencode_unavailable")))
        for (value in listOf<Any>(true, 42, "provider token=private", JSONObject.NULL)) {
            assertEquals("", threadDiscoveryWarning(JSONObject().put("discovery_warning", value)))
        }
        assertEquals("", threadDiscoveryWarning(JSONObject()))
    }
    private fun JSONObject.keysSet() = keys().asSequence().toSet()

    @Test fun runtimeRoutingParsesAllAgentsAndTheirCapabilities() {
        val ready = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"shared","backend":"codex",
            "capabilities":["agent_discovery","runtime_routing","projects","session_lifecycle"]
        }"""))
        val agents = readChatAgents(JSONObject("""{"data":[
            {"id":"codex","label":"Codex","ready":true,"capabilities":["plan_mode","permission_profiles"]},
            {"id":"opencode","label":"OpenCode","ready":true,"capabilities":["attachments"]},
            {"id":"antigravity","label":"Antigravity","ready":false,"reason":"Sign in"},
            {"id":"future","label":"Future","ready":true},
            {"id":"bad\nid","label":"Bad","ready":true}
        ]}"""))

        assertTrue(ready.runtimeRouting)
        assertEquals(listOf(CODEX_AGENT, OPENCODE_AGENT, ANTIGRAVITY_AGENT, "future"), agents.map { it.id })
        assertEquals(setOf("plan_mode", "permission_profiles"), agents.first().capabilities)
        assertEquals(setOf("attachments"), agents[1].capabilities)
        assertNull(agents[2].capabilities)
        assertEquals("Sign in", agents[2].reason)
        assertTrue(agents[3].ready)
    }

    @Test fun legacyConnectionsKeepTheirExistingDefaultAndPicker() {
        val codex = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"legacy","backend":"codex","capabilities":["agent_discovery"]
        }"""))
        val openCode = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"open","backend":"opencode","capabilities":[]
        }"""))

        assertFalse(codex.runtimeRouting)
        assertTrue(codex.agentDiscovery)
        assertEquals(CODEX_AGENT, defaultChatAgent(codex))
        assertFalse(openCode.runtimeRouting)
        assertEquals(OPENCODE_AGENT, defaultChatAgent(openCode))
        assertEquals(OPENCODE_AGENT, connectionThreadAgent(openCode, JSONObject("""{"id":"native-session"}""")))
        assertEquals(CODEX_AGENT, connectionThreadAgent(openCode, JSONObject("""{"id":"native-session","agent":"codex"}""")))
    }

    @Test fun threadAgentPrefersMetadataThenRecognizesAllPrefixes() {
        assertEquals(CODEX_AGENT, threadAgent(JSONObject("""{"id":"oc:legacy","agent":"codex"}""")))
        assertEquals(OPENCODE_AGENT, threadAgent(JSONObject("""{"id":"oc:restored"}""")))
        assertEquals(ANTIGRAVITY_AGENT, threadAgent(JSONObject("""{"id":"agy:restored"}""")))
        assertEquals(CODEX_AGENT, threadAgent(JSONObject("""{"id":"ordinary"}""")))
    }

    @Test fun routedRequestsCarryAgentAndWorkspaceWithoutChangingLegacyRequests() {
        val agents = agentsListParams("/work/project")
        val models = modelsListParams(OPENCODE_AGENT, "/work/project", "model-next", routed = true)
        val threads = threadsListParams(ANTIGRAVITY_AGENT, archived = false, cursor = "thread-next", routed = true)
        val legacyModels = modelsListParams(OPENCODE_AGENT, "/work/project", routed = false)
        val legacyThreads = threadsListParams(CODEX_AGENT, archived = true, routed = false)

        assertEquals(setOf("workspace"), agents.keysSet())
        assertEquals(setOf("agent", "workspace", "limit", "cursor"), models.keysSet())
        assertEquals(OPENCODE_AGENT, models.getString("agent"))
        assertEquals(setOf("agent", "all_workspaces", "archived", "limit", "cursor"), threads.keysSet())
        assertFalse(legacyModels.has("agent"))
        assertFalse(legacyThreads.has("agent"))
        assertTrue(legacyThreads.getBoolean("archived"))
    }

    @Test fun routedCreationUsesExplicitRuntimeAndOnlyCodexPermissionMode() {
        val codex = newThreadParams("gpt-test", "workspace-write", "/work", "project", agent = CODEX_AGENT, explicitAgent = true)
        val openCode = newThreadParams("provider/model", "full-access", "/work", "project", agent = OPENCODE_AGENT, explicitAgent = true)

        assertEquals(CODEX_AGENT, codex.getString("agent"))
        assertEquals("gpt-test", codex.getString("model"))
        assertEquals("workspace-write", codex.getString("permission_mode"))
        assertEquals(OPENCODE_AGENT, openCode.getString("agent"))
        assertEquals("provider/model", openCode.getString("model"))
        assertFalse(openCode.has("permission_mode"))
    }

    @Test fun selectedThreadUsesItsRuntimeCapabilitiesInsteadOfCodexHostControls() {
        val host = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"shared","backend":"codex",
            "capabilities":["runtime_routing","projects","session_status","plan_mode","permission_profiles","session_lifecycle","references","takeover"]
        }"""))
        val agents = listOf(
            ChatAgent(CODEX_AGENT, "Codex", true),
            ChatAgent(OPENCODE_AGENT, "OpenCode", true, capabilities = setOf("references")),
            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", true, capabilities = emptySet()),
        )

        assertTrue(runtimeCapabilities(host, agents, CODEX_AGENT).planMode)
        val openCode = runtimeCapabilities(host, agents, OPENCODE_AGENT)
        assertEquals("OpenCode", openCode.label)
        assertTrue(openCode.references)
        assertFalse(openCode.planMode || openCode.permissionProfiles || openCode.sessionLifecycle || openCode.takeover)
        val antigravity = runtimeCapabilities(host, agents, ANTIGRAVITY_AGENT)
        assertEquals("Antigravity", antigravity.label)
        assertFalse(antigravity.sessionStatus || antigravity.references)

        val multiHost = BackendCapabilities.fromReady(JSONObject("""{
            "ready":true,"instance":"shared","backend":"codex",
            "capabilities":["runtime_routing","session_lifecycle","session_rename"]
        }"""))
        val multiAgents = listOf(
            ChatAgent(CODEX_AGENT, "Codex", true),
            ChatAgent(OPENCODE_AGENT, "OpenCode", true, capabilities = setOf("session_lifecycle", "session_rename", "session_status", "plan_mode")),
            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", true, capabilities = setOf("session_lifecycle", "session_rename")),
        )
        for (id in LEGACY_ROUTED_AGENTS) {
            val caps = runtimeCapabilities(multiHost, multiAgents, id)
            assertTrue("lifecycle for $id", caps.sessionLifecycle)
            assertTrue("rename for $id", caps.sessionRename)
        }
        val ocCaps = runtimeCapabilities(multiHost, multiAgents, OPENCODE_AGENT)
        assertTrue(ocCaps.sessionStatus)
        assertTrue(ocCaps.planMode)
        val pages = RuntimeThreadPages(LEGACY_ROUTED_AGENTS)
        assertEquals(
            LEGACY_ROUTED_AGENTS.map { it to "" },
            pages.initialTargets(archived = true, archivedAgents = LEGACY_ROUTED_AGENTS.toSet()),
        )
    }

    @Test fun lateCatalogueResultCannotCrossAgentWorkspaceOrHostGeneration() {
        val requests = ScopedRuntimeRequests()
        requests.select("new", RuntimeScope(OPENCODE_AGENT, "/one"))
        requests.begin(1, "new", "cursor")
        requests.select("new", RuntimeScope(CODEX_AGENT, "/one"))
        assertNull(requests.take(1))

        requests.begin(2, "new")
        requests.select("session", RuntimeScope(OPENCODE_AGENT, "/two"))
        requests.begin(3, "session")
        assertNotNull(requests.take(2))
        requests.invalidate()
        assertNull(requests.take(3))
    }

    @Test fun unavailableSelectedAgentStaysSelectedUntilTheUserChangesIt() {
        val agents = listOf(
            ChatAgent(CODEX_AGENT, "Codex", true),
            ChatAgent(OPENCODE_AGENT, "OpenCode", false, "No model"),
            ChatAgent(ANTIGRAVITY_AGENT, "Antigravity", true),
        )

        assertEquals(OPENCODE_AGENT, safeChatAgent(OPENCODE_AGENT, CODEX_AGENT, agents))
        assertEquals(ANTIGRAVITY_AGENT, safeChatAgent(ANTIGRAVITY_AGENT, CODEX_AGENT, agents))
        assertEquals(CODEX_AGENT, safeChatAgent("future", CODEX_AGENT, agents))
        assertEquals(OPENCODE_AGENT, safeChatAgent(OPENCODE_AGENT, OPENCODE_AGENT, emptyList()))
    }

    @Test fun switchingNewChatAgentOrWorkspaceKeepsHostDiscoveryAndSurfacesUnavailableReasons() {
        val requests = ScopedRuntimeRequests()
        requests.select("new-agents", RuntimeScope(CODEX_AGENT, ""))
        requests.begin(1, "new-agents")

        // Switching agent and workspace re-scopes models without invalidating host-level agent discovery.
        requests.select("new-models", RuntimeScope(CODEX_AGENT, "/work/one"))
        requests.begin(2, "new-models")
        requests.select("new-models", RuntimeScope(ANTIGRAVITY_AGENT, "/work/one"))
        requests.begin(3, "new-models")
        requests.select("new-models", RuntimeScope(OPENCODE_AGENT, "/work/two"))
        requests.begin(4, "new-models")

        assertNotNull(requests.take(1))
        assertNull(requests.take(2))
        assertNull(requests.take(3))
        assertNotNull(requests.take(4))
        assertTrue(agentsListParams("").keysSet().isEmpty())

        val agents = readChatAgents(JSONObject("""{"data":[
            {"id":"codex","label":"Codex","ready":true},
            {"id":"opencode","label":"OpenCode","ready":false,"reason":"Sign in to OpenCode"},
            {"id":"antigravity","label":"Antigravity","ready":true,"capabilities":["session_status"]}
        ]}"""))
        assertTrue(agents.first { it.id == CODEX_AGENT }.ready)
        assertTrue(agents.first { it.id == ANTIGRAVITY_AGENT }.ready)
        val openCode = agents.first { it.id == OPENCODE_AGENT }
        assertFalse(openCode.ready)
        assertEquals("Sign in to OpenCode", openCode.reason)
        assertEquals(ANTIGRAVITY_AGENT, safeChatAgent(ANTIGRAVITY_AGENT, CODEX_AGENT, agents))
    }

    @Test fun sharedPagesKeepSuccessfulAgentsIndependentAndDeduplicateIds() {
        val pages = RuntimeThreadPages(listOf(CODEX_AGENT, OPENCODE_AGENT, ANTIGRAVITY_AGENT))
        assertEquals(listOf(CODEX_AGENT to ""), pages.initialTargets(archived = true))
        pages.begin(1, CODEX_AGENT)
        pages.begin(2, OPENCODE_AGENT)
        pages.begin(3, ANTIGRAVITY_AGENT)
        assertTrue(pages.accept(1, listOf("codex", "same"), "codex-next"))
        assertTrue(pages.accept(2, listOf("open", "same"), "open-next"))
        assertTrue(pages.fail(3))

        assertEquals(listOf("codex", "same", "open"), pages.ids)
        assertFalse(pages.loading)
        assertEquals(
            listOf(CODEX_AGENT to "codex-next", OPENCODE_AGENT to "open-next"),
            pages.moreTargets(),
        )
    }

    @Test fun runtimeFilterAndSearchComposeWithoutDuplicatingProjectRows() {
        val threads = listOf("codex", "open", "agy")
        val agents = mapOf("codex" to CODEX_AGENT, "open" to OPENCODE_AGENT, "agy" to ANTIGRAVITY_AGENT)
        val titles = mapOf("codex" to "Fix checkout", "open" to "Fix search", "agy" to "Review checkout")
        val workspaces = threads.associateWith { "/work/modex" }

        assertEquals(listOf("open"), visibleThreads(threads, OPENCODE_AGENT, "fix", agents, titles, workspaces))
        assertEquals(listOf("codex", "agy"), visibleThreads(threads, ALL_AGENTS, "checkout", agents, titles, workspaces))
    }

    @Test fun cancelPendingPreservesAntigravityRowsAcrossReconnectAndTracksPartialFailure() {
        val pages = RuntimeThreadPages(listOf(CODEX_AGENT, OPENCODE_AGENT, ANTIGRAVITY_AGENT))
        pages.begin(1, CODEX_AGENT)
        pages.begin(2, OPENCODE_AGENT)
        pages.begin(3, ANTIGRAVITY_AGENT)
        assertTrue(pages.accept(1, listOf("c1", "c2"), ""))
        assertTrue(pages.accept(2, emptyList(), ""))
        assertTrue(pages.accept(3, listOf("agy:1", "agy:2"), ""))
        assertFalse(pages.hadFailure)

        // Reconnect cancels in-flight requests without wiping loaded agent pages.
        pages.cancelPending()
        pages.beginRefresh()
        pages.begin(10, CODEX_AGENT)
        pages.begin(11, OPENCODE_AGENT)
        pages.begin(12, ANTIGRAVITY_AGENT)

        // Codex finishing first must NOT erase cached Antigravity sessions.
        assertTrue(pages.accept(10, listOf("c1", "c3"), ""))
        assertEquals(listOf("c1", "c3", "agy:1", "agy:2"), pages.ids)

        // Partial failure marks hadFailure so stale-check retries instead of caching a broken refresh.
        assertTrue(pages.fail(12))
        assertTrue(pages.hadFailure)
        assertEquals(listOf("c1", "c3", "agy:1", "agy:2"), pages.ids)
    }

    @Test fun ensurePresentPreservesOrderWhilePrependAddsNewSessions() {
        val pages = RuntimeThreadPages(listOf(CODEX_AGENT, ANTIGRAVITY_AGENT))
        pages.seed(CODEX_AGENT, listOf("c1", "c2", "c3"))
        pages.seed(ANTIGRAVITY_AGENT, listOf("agy:1", "agy:2"))

        // Opening an existing session must not jump it to the front.
        pages.ensurePresent(CODEX_AGENT, "c3")
        pages.ensurePresent(ANTIGRAVITY_AGENT, "agy:2")
        assertEquals(listOf("c1", "c2", "c3", "agy:1", "agy:2"), pages.ids)

        // Starting a new session prepends within its agent slice; remove drops cleanly.
        pages.prepend(CODEX_AGENT, "c-new")
        assertEquals(listOf("c-new", "c1", "c2", "c3", "agy:1", "agy:2"), pages.ids)
        pages.remove("c2")
        assertEquals(listOf("c-new", "c1", "c3", "agy:1", "agy:2"), pages.ids)
    }

    @Test fun sidebarCacheRoundTripPreservesProjectsAndRuntimeSessions() {
        val projects = listOf(RemoteProject("p1", "Modex", listOf("/work/modex")))
        val threads = listOf("c1", "agy:1")
        val titles = mapOf("c1" to "Codex chat", "agy:1" to "AGY chat", "dropped" to "Ignored")
        val workspaces = mapOf("c1" to "/work/modex", "agy:1" to "/work/modex")
        val agents = mapOf("c1" to CODEX_AGENT, "agy:1" to ANTIGRAVITY_AGENT)
        val membership = mapOf("c1" to "p1")

        val json = sidebarCacheToJson(projects, threads, titles, workspaces, agents, membership)
        val restored = readSidebarCache(json)
        assertEquals(projects, restored?.projects)
        assertEquals(threads, restored?.threads)
        assertEquals(mapOf("c1" to "Codex chat", "agy:1" to "AGY chat"), restored?.titles)
        assertEquals(workspaces, restored?.workspaces)
        assertEquals(agents, restored?.agents)
        assertEquals(membership, restored?.membership)
    }

    @Test fun modelCatalogueCacheReusesFreshScopeAndSeparatesWorkspaceScopedRuntimes() {
        val cache = ModelCatalogueCache(freshTtlMs = 120_000L)
        val codexCaps = BackendCapabilities.LegacyCodex
        val openCodeCaps = BackendCapabilities.LegacyCodex.copy(
            backend = OPENCODE_AGENT,
            requiresStartModel = true,
        )

        // Codex/Claude/Antigravity share one host-wide scope regardless of workspace path.
        val codexA = modelCatalogueCacheScope(CODEX_AGENT, "/work/a", codexCaps)
        val codexB = modelCatalogueCacheScope(CODEX_AGENT, "/work/b", codexCaps)
        assertEquals(RuntimeScope(CODEX_AGENT, ""), codexA)
        assertEquals(codexA, codexB)

        // OpenCode keeps workspace-scoped cache keys.
        val ocA = modelCatalogueCacheScope(OPENCODE_AGENT, "/work/a", openCodeCaps)
        val ocB = modelCatalogueCacheScope(OPENCODE_AGENT, "/work/b", openCodeCaps)
        assertEquals(RuntimeScope(OPENCODE_AGENT, "/work/a"), ocA)
        assertEquals(RuntimeScope(OPENCODE_AGENT, "/work/b"), ocB)

        val codexModels = listOf(ModelOption("gpt-5", "GPT-5", "high", listOf("high" to "High")))
        cache.put(codexA, codexModels, "", nowMs = 1_000L)
        assertTrue(cache.isFresh(codexB, nowMs = 60_000L))
        assertEquals(codexModels, cache.get(codexB)?.models)

        // Past TTL: entry remains available for stale-while-revalidate while isFresh becomes false.
        assertFalse(cache.isFresh(codexB, nowMs = 125_000L))
        assertEquals(codexModels, cache.get(codexB)?.models)

        // Clear wipes all cached entries on disconnect/host switch.
        cache.clear()
        assertNull(cache.get(codexA))
        assertFalse(cache.isFresh(codexA, nowMs = 2_000L))
    }

    @Test fun runtimeThreadPagesSortGloballyByUpdatedAtDescAndPromoteActiveThread() {
        val page = parseThreadListPage(
            result = JSONObject("""{"data":[
                {"id":"c1","cwd":"/work","updatedAt":1700000100},
                {"id":"c2","cwd":"/work","updated_at":1700000050}
            ]}"""),
            backendCapabilities = BackendCapabilities.LegacyCodex.copy(runtimeRouting = true),
            existingTitles = emptyMap(),
            antigravityTitleEventRequests = emptyMap(),
            requestId = 1L,
        )
        assertEquals(mapOf("c1" to 1_700_000_100_000L, "c2" to 1_700_000_050_000L), page.updatedAtMs)

        val pages = RuntimeThreadPages(listOf(CODEX_AGENT, ANTIGRAVITY_AGENT, OPENCODE_AGENT))
        pages.begin(1, CODEX_AGENT)
        pages.begin(2, ANTIGRAVITY_AGENT)
        pages.begin(3, OPENCODE_AGENT)
        assertTrue(pages.accept(1, page.ids, "", page.updatedAtMs))
        // Antigravity thread is newer than both Codex threads; OpenCode thread sits in between.
        assertTrue(pages.accept(2, listOf("agy:newest"), "", mapOf("agy:newest" to 1_700_000_300_000L)))
        assertTrue(pages.accept(3, listOf("oc:mid"), "", mapOf("oc:mid" to 1_700_000_200_000L)))
        assertEquals(listOf("agy:newest", "oc:mid", "c1", "c2"), pages.ids)

        // Touching c2 on turn start promotes it ahead of Antigravity.
        pages.touch("c2", 1_700_000_400_000L)
        assertEquals(listOf("c2", "agy:newest", "oc:mid", "c1"), pages.ids)

        // Sidebar cache preserves updatedAtMs across round-trip.
        val cacheJson = sidebarCacheToJson(
            projects = emptyList(),
            threads = pages.ids,
            titles = mapOf("c2" to "C2"),
            workspaces = mapOf("c2" to "/work"),
            agents = mapOf("c2" to CODEX_AGENT, "agy:newest" to ANTIGRAVITY_AGENT),
            membership = emptyMap(),
            updatedAtMs = pages.timestampsSnapshot(),
        )
        val restored = readSidebarCache(cacheJson)
        assertEquals(pages.timestampsSnapshot(), restored?.updatedAtMs)
    }
}
