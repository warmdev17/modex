package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class HostDoctorTest {
    @Test
    fun parsesRealisticDoctorReportAndClassifiesErrors() {
        val raw = JSONObject(
            """
            {
              "modex_version": "modex 0.1.0-dev.96 (c1638a0)",
              "host_version": "modex-host 0.1.0-dev.96 (c1638a0)",
              "os": "linux",
              "arch": "amd64",
              "generated_at": "2026-12-16T02:16:02Z",
              "summary": {
                "passed": 4,
                "warnings": 1,
                "failed": 0,
                "skipped": 1,
                "ready_agents": 3,
                "total_agents": 4
              },
              "checks": [
                {
                  "id": "binaries",
                  "category": "host",
                  "name": "Modex binaries",
                  "status": "ok",
                  "summary": "modex and modex-host match",
                  "detail": "modex-host 0.1.0-dev.96 · /home/warmdev/.local/bin/modex-host"
                },
                {
                  "id": "cloud_relay",
                  "category": "network",
                  "name": "Modex Cloud Relay",
                  "status": "skip",
                  "summary": "Not linked (Direct SSH works standalone)",
                  "fix": "Optional: run 'modex-host --login'"
                },
                {
                  "id": "ssh",
                  "category": "network",
                  "name": "Local SSH server & keys",
                  "status": "warn",
                  "summary": "No keys in authorized_keys yet",
                  "fix": "Add your Modex mobile SSH public key."
                }
              ],
              "agents": [
                {
                  "id": "codex",
                  "label": "Codex",
                  "installed": true,
                  "ready": true,
                  "auth_status": "authenticated",
                  "auth_summary": "ChatGPT",
                  "version": "codex-cli 0.177.4"
                },
                {
                  "id": "claude",
                  "label": "Claude Code",
                  "installed": true,
                  "ready": false,
                  "auth_status": "signed_out",
                  "version": "2.1.332",
                  "reason": "Run 'claude auth login' on the host",
                  "fix": "Run 'claude auth login'"
                }
              ]
            }
            """.trimIndent(),
        )

        val rep = parseHostDoctorReport(raw)
        assertEquals("linux", rep.os)
        assertEquals("amd64", rep.arch)
        assertEquals(4, rep.summary.passed)
        assertEquals(1, rep.summary.warnings)
        assertEquals(0, rep.summary.failed)
        assertEquals(1, rep.summary.skipped)
        assertEquals(3, rep.summary.readyAgents)
        assertEquals(4, rep.summary.totalAgents)
        assertEquals(3, rep.checks.size)
        assertEquals(HostDoctorStatus.OK, rep.checks[0].status)
        assertEquals(HostDoctorStatus.SKIP, rep.checks[1].status)
        assertEquals(HostDoctorStatus.WARN, rep.checks[2].status)
        assertEquals(2, rep.agents.size)
        assertTrue(rep.agents[0].ready)
        assertFalse(rep.agents[1].ready)
        assertEquals("Run 'claude auth login'", rep.agents[1].fix)

        assertTrue(isHostDoctorUnsupportedError("unsupported Modex command"))
        assertTrue(isHostDoctorUnsupportedError("unsupported host doctor command"))
        assertTrue(isHostDoctorUnsupportedError("unknown method: host/doctor"))
        assertFalse(isHostDoctorUnsupportedError("host doctor check is already in progress"))
        assertEquals(
            "A Host Doctor check is already running on this host.",
            explainHostDoctorError("host doctor check is already in progress\nextra line"),
        )
        assertTrue(buildHostDoctorParams(true).optBoolean("no_network"))
        assertFalse(buildHostDoctorParams(false).has("no_network"))
    }

    @Test
    fun defensiveParsingSanitizesClampsBoundsAndComputesFallbackSummary() {
        val checks = JSONArray()
        for (i in 0 until 70) {
            checks.put(
                JSONObject()
                    .put("id", "c$i")
                    .put("name", "Check\u0007 $i")
                    .put("status", if (i == 0) "fail" else if (i == 1) "weird_status" else "ok")
                    .put("summary", "Sum\u001b[31m $i"),
            )
        }
        val agents = JSONArray()
        for (i in 0 until 40) {
            agents.put(
                JSONObject()
                    .put("id", "a$i")
                    .put("label", "Agent $i")
                    .put("installed", true)
                    .put("ready", i % 2 == 0),
            )
        }
        val rep = parseHostDoctorReport(
            JSONObject()
                .put("modex_version", "modex\u0000 1.0")
                .put("os", "windows")
                .put("arch", "amd64")
                .put("checks", checks)
                .put("agents", agents),
        )
        assertEquals("modex 1.0", rep.modexVersion)
        assertEquals(64, rep.checks.size)
        assertEquals(32, rep.agents.size)
        assertEquals(HostDoctorStatus.FAIL, rep.checks[0].status)
        assertEquals(HostDoctorStatus.UNKNOWN, rep.checks[1].status)
        assertEquals("Check 0", rep.checks[0].name)
        assertEquals(62, rep.summary.passed)
        assertEquals(1, rep.summary.failed)
        assertEquals(16, rep.summary.readyAgents)
        assertEquals(32, rep.summary.totalAgents)

        val negativeSummary = parseHostDoctorReport(
            JSONObject().put(
                "summary",
                JSONObject().put("passed", -5).put("warnings", -1).put("failed", -2),
            ),
        )
        assertEquals(0, negativeSummary.summary.passed)
        assertEquals(0, negativeSummary.summary.warnings)
        assertEquals(0, negativeSummary.summary.failed)
    }

    @Test
    fun controllerFencesRevisionsGenerationsAndFormatsTextReport() {
        val ctrl = HostDoctorStateController()
        var nextId = 10L
        var sentNoNet = false

        ctrl.beginRun(noNetwork = false, connected = true) { params ->
            sentNoNet = params.optBoolean("no_network", false)
            ++nextId // 11
        }
        assertFalse(sentNoNet)
        ctrl.beginRun(noNetwork = true, connected = true) { params ->
            sentNoNet = params.optBoolean("no_network", false)
            ++nextId // 12
        }
        assertTrue(sentNoNet)
        assertTrue(ctrl.state.loading)

        // Stale r1 reply (id 11) must be ignored while id 12 remains active.
        ctrl.onResponse(
            id = 11L,
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("os", "stale")),
        )
        assertNull(ctrl.state.report)
        assertTrue(ctrl.state.loading)

        ctrl.onResponse(
            id = 12L,
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject()
                    .put("modex_version", "modex 0.1.0-dev.96")
                    .put("os", "linux")
                    .put("arch", "amd64")
                    .put("summary", JSONObject().put("passed", 5).put("warnings", 1).put("failed", 0).put("skipped", 0).put("ready_agents", 3).put("total_agents", 4))
                    .put(
                        "checks",
                        JSONArray().put(
                            JSONObject()
                                .put("id", "ssh")
                                .put("name", "Local SSH server")
                                .put("status", "warn")
                                .put("summary", "Host key needs pin")
                                .put("detail", "127.0.0.1:22")
                                .put("fix", "Run ssh-keyscan"),
                        ),
                    )
                    .put(
                        "agents",
                        JSONArray()
                            .put(JSONObject().put("id", "codex").put("label", "Codex").put("installed", true).put("ready", true).put("auth_summary", "ChatGPT").put("version", "0.177.4"))
                            .put(JSONObject().put("id", "agy").put("label", "Antigravity").put("installed", false).put("ready", false).put("reason", "Install agy").put("fix", "Run agy acp --login")),
                    ),
            ),
        )
        assertFalse(ctrl.state.loading)
        assertTrue(ctrl.state.noNetwork)
        val rep = ctrl.state.report
        assertNotNull(rep)
        val txt = formatHostDoctorReportText(rep!!)
        assertTrue(txt.contains("Modex Doctor (modex 0.1.0-dev.96 linux/amd64)"))
        assertTrue(txt.contains("Summary: 5 ok, 1 warn, 0 fail, 0 skip · 3/4 agents ready"))
        assertTrue(txt.contains("[WARN] Local SSH server — Host key needs pin"))
        assertTrue(txt.contains("Fix: Run ssh-keyscan"))
        assertTrue(txt.contains("[OK  ] Codex (0.177.4) — ChatGPT"))
        assertTrue(txt.contains("[MISS] Antigravity — Install agy"))
        assertTrue(txt.contains("Fix: Run agy acp --login"))

        // Unsupported error marks unsupported and reset bumps generation.
        ctrl.beginRun(noNetwork = false, connected = true) { ++nextId } // 13
        ctrl.onResponse(
            id = 13L,
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "unsupported Modex command")),
        )
        assertTrue(ctrl.state.unsupported)

        ctrl.reset()
        assertFalse(ctrl.state.unsupported)
        ctrl.beginRun(noNetwork = false, connected = true) { ++nextId } // 14
        ctrl.reset()
        ctrl.onResponse(
            id = 14L,
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "unsupported Modex command")),
        )
        assertFalse(ctrl.state.unsupported)

        // Newer-first response clears loading, and late stale reply does not overwrite it.
        ctrl.beginRun(noNetwork = false, connected = true) { ++nextId } // 15
        ctrl.beginRun(noNetwork = true, connected = true) { ++nextId } // 16
        assertTrue(ctrl.state.loading)
        ctrl.onResponse(
            id = 16L,
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("os", "darwin").put("arch", "arm64")),
        )
        assertFalse(ctrl.state.loading)
        assertEquals("darwin", ctrl.state.report?.os)
        ctrl.onResponse(
            id = 15L,
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("os", "stale").put("arch", "amd64")),
        )
        assertFalse(ctrl.state.loading)
        assertEquals("darwin", ctrl.state.report?.os)

        // Failed send (null ID) resets loading immediately; disconnected response stays ignored; draining error is localized cleanly.
        ctrl.beginRun(noNetwork = false, connected = true) { null }
        assertFalse(ctrl.state.loading)

        ctrl.beginRun(noNetwork = false, connected = true) { ++nextId } // 17
        ctrl.onResponse(
            id = 17L,
            connected = false,
            frame = JSONObject().put("error", JSONObject().put("message", "unsupported Modex command")),
        )
        assertFalse(ctrl.state.unsupported)
        assertFalse(ctrl.state.loading)

        ctrl.beginRun(noNetwork = false, connected = true) { ++nextId } // 18
        ctrl.onResponse(
            id = 18L,
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "host_draining: host reload in progress")),
        )
        assertFalse(ctrl.state.loading)
        assertEquals(
            "Host reload is in progress. Wait for reconnect before running diagnostics.",
            ctrl.state.error,
        )
    }
}
