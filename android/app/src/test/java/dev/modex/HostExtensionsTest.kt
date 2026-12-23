package dev.modex

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class HostExtensionsTest {
    @Test
    fun parsesSanitizedSnapshotAndDetectsUnsupportedErrors() {
        val raw = JSONObject()
            .put("workspace", "/repo")
            .put(
                "mcp_servers",
                JSONArray().put(
                    JSONObject()
                        .put("id", "codex:user:gitnexus")
                        .put("runtime", "codex")
                        .put("name", "gitnexus")
                        .put("scope", "user")
                        .put("transport", "stdio")
                        .put("summary", "gitnexus")
                        .put("enabled", true)
                        .put("mutable", true)
                        .put("source", "~/.codex/config.toml")
                        .put("has_env", true),
                ),
            )
            .put(
                "skills",
                JSONArray().put(
                    JSONObject()
                        .put("id", "claude:alias")
                        .put("name", "Alias\nSkill")
                        .put("dir_name", "alias")
                        .put("description", "Read only")
                        .put("scope", "claude")
                        .put("enabled", true)
                        .put("mutable", false)
                        .put("immutable_reason", "Symlink alias")
                        .put("symlink", true),
                ),
            )

        val snap = parseHostExtensionsSnapshot(raw)
        assertEquals("/repo", snap.workspace)
        assertEquals(1, snap.mcpServers.size)
        assertTrue(snap.mcpServers[0].hasEnv)
        assertEquals("Alias Skill", snap.skills[0].name)
        assertTrue(snap.skills[0].symlink)
        assertFalse(snap.skills[0].mutable)

        assertTrue(isHostExtensionsUnsupportedError("unsupported modex command"))
        assertTrue(isHostExtensionsUnsupportedError("unknown method: extensions/list"))
        assertFalse(isHostExtensionsUnsupportedError("permission denied"))
    }

    @Test
    fun controllerTracksListToggleErrorsAndReset() {
        val ctrl = HostExtensionsStateController()
        var nextId = 10L

        ctrl.beginList("/repo", connected = true) { nextId++ }
        assertTrue(ctrl.state.loading)

        ctrl.onResponse(
            id = 10L,
            method = "extensions/list",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject()
                    .put("workspace", "/repo")
                    .put(
                        "mcp_servers",
                        JSONArray().put(
                            JSONObject()
                                .put("id", "codex:user:gitnexus")
                                .put("runtime", "codex")
                                .put("name", "gitnexus")
                                .put("enabled", true)
                                .put("mutable", true),
                        ),
                    )
                    .put("skills", JSONArray()),
            ),
        )
        assertFalse(ctrl.state.loading)
        assertEquals(1, ctrl.state.snapshot?.mcpServers?.size)

        ctrl.beginToggleMcp("codex:user:gitnexus", false, "/repo", connected = true) { nextId++ }
        assertTrue("codex:user:gitnexus" in ctrl.state.togglingIds)

        // Duplicate toggle while in-flight is ignored.
        var dupSent = false
        ctrl.beginToggleMcp("codex:user:gitnexus", true, "/repo", connected = true) {
            dupSent = true
            nextId++
        }
        assertFalse(dupSent)

        ctrl.onResponse(
            id = 11L,
            method = "extensions/mcp/toggle",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject()
                    .put("note", "Applies to new sessions.")
                    .put(
                        "mcp_servers",
                        JSONArray().put(
                            JSONObject()
                                .put("id", "codex:user:gitnexus")
                                .put("runtime", "codex")
                                .put("name", "gitnexus")
                                .put("enabled", false)
                                .put("mutable", true),
                        ),
                    ),
            ),
        )
        assertTrue(ctrl.state.togglingIds.isEmpty())
        assertFalse(ctrl.state.snapshot!!.mcpServers[0].enabled)

        // Missing mcp_servers array in toggle result surfaces an error instead of silent no-op.
        ctrl.beginToggleMcp("codex:user:gitnexus", true, "/repo", connected = true) { nextId++ }
        ctrl.onResponse(
            id = 12L,
            method = "extensions/mcp/toggle",
            connected = true,
            frame = JSONObject().put("result", JSONObject().put("note", "ok")),
        )
        assertTrue(ctrl.state.error.isNotBlank())
        assertFalse(ctrl.state.snapshot!!.mcpServers[0].enabled)

        // Switching workspace clears stale snapshot and drops in-flight toggle from prior revision.
        ctrl.beginToggleMcp("codex:user:gitnexus", true, "/repo", connected = true) { nextId++ } // id 13
        ctrl.beginList("/other", connected = true) { nextId++ } // id 14
        assertEquals(null, ctrl.state.snapshot)
        assertTrue(ctrl.state.togglingIds.isEmpty())
        ctrl.onResponse(
            id = 13L,
            method = "extensions/mcp/toggle",
            connected = true,
            frame = JSONObject().put(
                "result",
                JSONObject().put("mcp_servers", JSONArray()),
            ),
        )
        assertEquals(null, ctrl.state.snapshot)

        // Unsupported error marks state unsupported cleanly.
        ctrl.onResponse(
            id = 14L,
            method = "extensions/list",
            connected = true,
            frame = JSONObject().put("error", JSONObject().put("message", "unsupported modex command")),
        )
        assertTrue(ctrl.state.unsupported)

        ctrl.reset()
        assertFalse(ctrl.state.unsupported)
        assertEquals(null, ctrl.state.snapshot)
    }

    @Test
    fun skillScopesPriorityAndSubtitleFormattingAvoidDuplicateSymlinkText() {
        val merged = parseHostSkillItem(
            JSONObject()
                .put("id", "shared:my-skill")
                .put("name", "My Skill")
                .put("description", "Drives app windows")
                .put("scope", "shared")
                .put("scopes", JSONArray().put("shared").put("claude").put("SHARED").put("antigravity"))
                .put("enabled", true)
                .put("mutable", true)
                .put("symlink", false),
        )!!
        assertEquals(listOf("shared", "claude", "antigravity"), merged.effectiveScopes())
        assertEquals(
            "Shared · Claude · Antigravity",
            formatSkillMetadata(merged, ResolvedLanguage.EN),
        )
        assertEquals(
            "Drives app windows · Shared · Claude · Antigravity",
            formatSkillSubtitle(merged, ResolvedLanguage.EN),
        )

        val legacy = parseHostSkillItem(
            JSONObject()
                .put("id", "claude:ext")
                .put("name", "Ext")
                .put("description", "External helper")
                .put("scope", "claude")
                .put("enabled", true)
                .put("mutable", false)
                .put("symlink", true)
                .put("immutable_reason", "External symlink — managed outside Modex skill folders"),
        )!!
        assertEquals(listOf("claude"), legacy.effectiveScopes())
        val subtitle = formatSkillSubtitle(legacy, ResolvedLanguage.EN)
        assertEquals("External helper · External symlink — managed outside Modex skill folders", subtitle)
        assertEquals(1, Regex("symlink", RegexOption.IGNORE_CASE).findAll(subtitle).count())

        assertTrue(extensionScopeSortOrder("workspace") < extensionScopeSortOrder("shared"))
        assertTrue(extensionScopeSortOrder("shared") < extensionScopeSortOrder("codex"))
        assertTrue(extensionScopeSortOrder("codex") < extensionScopeSortOrder("claude"))
        assertTrue(extensionScopeSortOrder("claude") < extensionScopeSortOrder("antigravity"))
    }
}
