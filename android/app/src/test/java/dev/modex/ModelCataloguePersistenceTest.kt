package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelCataloguePersistenceTest {
    @Test fun modelCatalogueCachePersistsAndRetainsStaleEntriesViaLru() {
        val cache = ModelCatalogueCache(freshTtlMs = 900_000L, maxEntries = 2)
        val agyScope = RuntimeScope("antigravity", "")
        val codexScope = RuntimeScope("codex", "")
        val claudeScope = RuntimeScope("claude", "")
        val agyModels = listOf(
            ModelOption("gemini-2.5-pro", "Gemini 2.5 Pro", "high", listOf("low" to "Low", "high" to "High"), isDefault = true),
        )
        val codexModels = listOf(
            ModelOption("gpt-5.4", "GPT-5.4", "medium", listOf("medium" to "Medium")),
        )
        val claudeModels = listOf(
            ModelOption("claude-sonnet-4-6", "Claude Sonnet 4.6", "", emptyList()),
        )

        // Old timestamp is stale (> 15 min), yet put() for another scope MUST retain it for SWR display.
        cache.put(agyScope, agyModels, "", nowMs = 1_000L)
        assertFalse(cache.isFresh(agyScope, nowMs = 1_000_000L))
        cache.put(codexScope, codexModels, "", nowMs = 1_000_000L)
        assertNotNull(cache.get(agyScope))
        assertTrue(cache.isFresh(codexScope, nowMs = 1_000_000L))

        // Inserting a 3rd entry evicts the oldest LRU entry (agyScope).
        cache.put(claudeScope, claudeModels, "ok", nowMs = 1_000_500L)
        assertNull(cache.get(agyScope))
        assertNotNull(cache.get(codexScope))
        assertNotNull(cache.get(claudeScope))

        // JSON round-trip restores scopes, efforts, default flag, status, and fetchedAtMs.
        val raw = cache.toJson()
        val restored = ModelCatalogueCache(freshTtlMs = 900_000L, maxEntries = 4)
        restored.restore(raw)
        assertEquals(codexModels, restored.get(codexScope)?.models)
        assertEquals(1_000_000L, restored.get(codexScope)?.fetchedAtMs)
        assertEquals(claudeModels, restored.get(claudeScope)?.models)
        assertEquals("ok", restored.get(claudeScope)?.status)
    }

    @Test fun modelCatalogueRestoreIgnoresCorruptEntries() {
        val raw = JSONArray()
            .put(JSONObject().put("agent", "INVALID ID!!").put("data", JSONArray()))
            .put(JSONObject().put("agent", "codex").put("data", JSONArray()))
            .put(
                JSONObject()
                    .put("agent", "antigravity")
                    .put("workspace", "")
                    .put("status", "")
                    .put("fetched_at_ms", 42_000L)
                    .put("data", JSONArray().put(JSONObject().put("model", "gemini-2.5-pro").put("displayName", "Gemini 2.5 Pro"))),
            )
        val cache = ModelCatalogueCache()
        cache.restore(raw)
        assertNull(cache.get(RuntimeScope("codex", "")))
        assertEquals("Gemini 2.5 Pro", cache.get(RuntimeScope("antigravity", ""))?.models?.single()?.name)
    }

    @Test fun chatAgentsJsonRoundTripPreservesReadyCapabilitiesAndAccounts() {
        val agents = listOf(
            ChatAgent("codex", "Codex", ready = true, capabilities = setOf("turn_model_override", "plan_mode")),
            ChatAgent(
                id = "antigravity",
                label = "Antigravity",
                ready = true,
                authStatus = "ok",
                authSummary = "Signed in",
                activeAccountId = "acc-1",
                activeAccountLabel = "main@example.com",
                multiAccount = true,
            ),
        )
        val restored = readChatAgents(chatAgentsToJson(agents))
        assertEquals(agents, restored)
    }
}
