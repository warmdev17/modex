package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HostComputerTest {

    @Test
    fun capabilitiesParseComputerUseAndGateRPCs() {
        val ready = JSONObject()
            .put("backend", "codex")
            .put("capabilities", JSONArray().put("computer_use").put("preview_tunnel"))
        val caps = BackendCapabilities.fromReady(ready)
        assertTrue(caps.computerUse)
        COMPUTER_RPC_METHODS.forEach { method ->
            assertTrue("expected $method allowed", caps.supports(method))
        }

        val legacy = BackendCapabilities.fromReady(
            JSONObject().put("backend", "codex").put("capabilities", JSONArray().put("preview_tunnel")),
        )
        assertFalse(legacy.computerUse)
        assertFalse(legacy.supports("computer/status"))
        assertFalse(legacy.supports("computer/input"))
    }

    @Test
    fun viewportTapMapsFitCoordinatesAndRejectsLetterbox() {
        // 16:9 frame fitted inside 1000x1000 portrait/square box -> image occupies y in [218.75, 781.25].
        val center = mapViewportTapToNorm(500f, 500f, 1000f, 1000f, 1280, 720)
        assertEquals(500 to 500, center)
        assertNull(mapViewportTapToNorm(500f, 50f, 1000f, 1000f, 1280, 720))
        assertNull(mapViewportTapToNorm(500f, 950f, 1000f, 1000f, 1280, 720))
        assertNull(mapViewportTapToNorm(10f, 10f, 0f, 1000f, 1280, 720))
    }

    @Test
    fun controllerParsesStatusEventsAndResetsOnDisconnect() {
        var reqSeq = 1L
        val sent = mutableListOf<String>()
        val ctrl = ComputerUseController(
            isConnected = { true },
            isSupported = { true },
            onRequest = { method, _, _ ->
                sent.add(method)
                reqSeq++
            },
        )
        ctrl.refreshStatus()
        assertEquals(listOf("computer/status"), sent)

        val statusRes = JSONObject()
            .put("id", 1)
            .put(
                "result",
                JSONObject()
                    .put("config", JSONObject().put("enabled", true).put("use_window_manager", true))
                    .put(
                        "diagnostics",
                        JSONObject()
                            .put("os", "linux")
                            .put("ready", true)
                            .put("tools", JSONArray().put(JSONObject().put("name", "Xvfb").put("available", true).put("required", true))),
                    )
                    .put("session", JSONObject().put("id", "cu-1").put("state", "running").put("display", ":99"))
                    .put("recent_actions", JSONArray()),
            )
        ctrl.applyResponse(1L, "computer/status", statusRes)
        assertTrue(ctrl.uiState.config.enabled)
        assertTrue(ctrl.uiState.diagnostics.ready)
        assertEquals("cu-1", ctrl.uiState.session?.id)

        // Actions bounded at MAX_COMPUTER_ACTIONS.
        repeat(MAX_COMPUTER_ACTIONS + 5) { idx ->
            ctrl.applyEvent(
                "computer/action",
                JSONObject().put("seq", idx.toLong()).put("session_id", "cu-1").put("actor", "agent").put("kind", "click").put("summary", "tap $idx"),
            )
        }
        assertEquals(MAX_COMPUTER_ACTIONS, ctrl.uiState.recentActions.size)

        // Takeover alert lifecycle.
        ctrl.applyEvent("computer/takeover_required", JSONObject().put("session_id", "cu-1").put("reason", "2FA"))
        assertNotNull(ctrl.uiState.takeoverAlert)
        assertEquals("2FA", ctrl.uiState.takeoverAlert?.reason)

        ctrl.resetOnDisconnect()
        assertNull(ctrl.uiState.session)
        assertNull(ctrl.uiState.takeoverAlert)
        assertTrue(ctrl.uiState.recentActions.isEmpty())
    }
}
