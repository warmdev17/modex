package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class DefaultModelAndAutoSessionTest {
    @Test
    fun readModelsParsesIsDefaultFlagInCamelAndSnakeCase() {
        val raw = JSONObject().put(
            "data",
            JSONArray()
                .put(JSONObject().put("model", "m1").put("displayName", "Model 1").put("isDefault", true))
                .put(JSONObject().put("model", "m2").put("displayName", "Model 2").put("is_default", true))
                .put(JSONObject().put("model", "m3").put("displayName", "Model 3")),
        )
        val parsed = readModels(raw)
        assertEquals(3, parsed.size)
        assertTrue(parsed[0].isDefault)
        assertTrue(parsed[1].isDefault)
        assertFalse(parsed[2].isDefault)
    }

    @Test
    fun resolvePreferredModelForAgentHonorsPriorityAndFallback() {
        val models = listOf(
            ModelOption(
                model = "gpt-5.3",
                name = "GPT 5.3",
                defaultEffort = "low",
                efforts = listOf("low" to "", "high" to ""),
                isDefault = true,
            ),
            ModelOption(
                model = "gpt-5.4",
                name = "GPT 5.4",
                defaultEffort = "medium",
                efforts = listOf("medium" to "", "high" to ""),
                isDefault = false,
            ),
        )

        // 1. Explicit pick beats saved default.
        assertEquals(
            ModelChoice("gpt-5.3", "high"),
            resolvePreferredModelForAgent(
                explicit = ModelChoice("gpt-5.3", "high"),
                savedDefault = ModelChoice("gpt-5.4", "medium"),
                hostChoice = ModelChoice("gpt-5.4", "medium"),
                models = models,
            ),
        )

        // 2. Saved default beats hostChoice and backend isDefault.
        assertEquals(
            ModelChoice("gpt-5.4", "high"),
            resolvePreferredModelForAgent(
                explicit = null,
                savedDefault = ModelChoice("gpt-5.4", "high"),
                hostChoice = ModelChoice("gpt-5.3", "low"),
                models = models,
            ),
        )

        // 3. Stale saved default falls back to hostChoice, then backend isDefault.
        assertEquals(
            ModelChoice("gpt-5.3", "low"),
            resolvePreferredModelForAgent(
                explicit = null,
                savedDefault = ModelChoice("removed-model", "high"),
                hostChoice = null,
                models = models,
            ),
        )
    }

    @Test
    fun readDefaultModelsPrefNormalizesKeysAndDropsInvalidEntries() {
        val raw = JSONObject()
            .put("CODEX", JSONObject().put("model", "gpt-5.4").put("effort", "high"))
            .put("invalid!", JSONObject().put("model", "bad"))
            .put("claude", JSONObject().put("model", ""))
            .toString()

        val parsed = readDefaultModelsPref(raw)
        assertEquals(mapOf("codex" to ModelChoice("gpt-5.4", "high")), parsed)
    }

    @Test
    fun pendingAutoSendTracksModeSwitchStateCleanly() {
        val initial = PendingAutoSend(
            requestId = 10L,
            text = "hello",
            model = "gpt-5.4",
            effort = "high",
            agent = "codex",
            mode = "plan",
        )
        assertFalse(initial.awaitingModeSwitch)
        val afterStart = initial.copy(requestId = 11L, awaitingModeSwitch = true, threadId = "t-1")
        assertTrue(afterStart.awaitingModeSwitch)
        assertEquals("t-1", afterStart.threadId)
        assertEquals(11L, afterStart.requestId)
    }
}
