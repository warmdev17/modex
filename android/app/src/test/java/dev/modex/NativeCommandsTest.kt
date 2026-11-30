package dev.modex

import org.json.JSONObject
import org.junit.Assert.*
import org.junit.Test

class NativeCommandsTest {
    private fun catalog(thread: String = "a", name: String = "plan") = JSONObject("""{"thread_id":"$thread","available":true,"commands":[{"name":"$name","description":"Plan first"}]}""")

    @Test fun selectionStagesCommandPreservingDraftAndArguments() {
        assertEquals("/plan fix bug", insertNativeCommand("fix bug", "plan"))
        assertEquals("/plan fix bug", insertNativeCommand("/old fix bug", "plan"))
        assertEquals("/plan\nfix bug", insertNativeCommand("/old\nfix bug", "plan"))
        assertEquals("/plan ", insertNativeCommand("", "plan"))
        assertEquals("/plan ", insertNativeCommand("/old", "plan"))
    }

    @Test fun staleRepliesNeverPopulateAnotherChatOrWorkspace() {
        val state = NativeCommandsState()
        state.begin(1, "a", "/work")
        assertFalse(state.accept(1, "b", "/work", catalog()))
        assertFalse(state.accept(1, "a", "/else", catalog()))
        assertFalse(state.accept(1, "a", "/work", catalog("b")))
        state.begin(2, "a", "/work")
        assertFalse(state.accept(1, "a", "/work", catalog()))
        assertTrue(state.accept(2, "a", "/work", catalog()))
        assertEquals("plan", state.commands.single().name)
        state.clear()
        assertFalse(state.accept(2, "a", "/work", catalog()))
        assertTrue(state.commands.isEmpty())
    }

    @Test fun malformedAndUnavailableCatalogsRemovePreviousCommands() {
        val state = NativeCommandsState()
        state.begin(1,"a","/work"); assertTrue(state.accept(1,"a","/work",catalog()))
        state.begin(2,"a","/work")
        assertFalse(state.accept(2,"a","/work",catalog(name="/bad")))
        assertTrue(state.commands.isEmpty()); assertTrue(state.status.isNotBlank())
        state.begin(3,"a","/work")
        assertTrue(state.accept(3,"a","/work",JSONObject("""{"thread_id":"a","available":false,"commands":[]}""")))
        assertTrue(state.commands.isEmpty()); assertTrue(state.status.isNotBlank())
        state.begin(4,"a","/work")
        assertTrue(state.accept(4,"a","/work",JSONObject("""{"thread_id":"a","available":true,"commands":[]}""")))
        assertTrue(state.status.isBlank())
    }

    @Test fun commandSupportIsGatedAndScopedToAgy() {
        val host = BackendCapabilities.fromReady(JSONObject("""{"backend":"codex","capabilities":["antigravity_commands"]}"""))
        assertTrue(runtimeCapabilities(host,emptyList(),ANTIGRAVITY_AGENT).agyCommands)
        assertFalse(runtimeCapabilities(host,emptyList(),OPENCODE_AGENT).agyCommands)
        assertFalse(runtimeCapabilities(host,emptyList(),CODEX_AGENT).agyCommands)
        assertFalse(BackendCapabilities.LegacyCodex.agyCommands)
        assertTrue(host.supports("threads/commands"))
    }

    @Test fun parsesSkillKindBuiltinAndInlineSlashQuery() {
        val state = NativeCommandsState()
        state.begin(1, "agy:1", "/work")
        val payload = JSONObject(
            """{"thread_id":"agy:1","available":true,"commands":[
              {"name":"plan","description":"Plan first","kind":"command"},
              {"name":"brainstorming","description":"Design first","kind":"skill","builtin":false},
              {"name":"agy-customizations","description":"Built-in guide","kind":"skill","builtin":true}
            ]}""",
        )
        assertTrue(state.accept(1, "agy:1", "/work", payload))
        assertEquals(3, state.commands.size)
        assertEquals("command", state.commands[0].kind)
        assertEquals("skill", state.commands[1].kind)
        assertFalse(state.commands[1].builtin)
        assertEquals("skill", state.commands[2].kind)
        assertTrue(state.commands[2].builtin)

        assertEquals("", nativeCommandQuery("/", 1))
        assertEquals("bra", nativeCommandQuery("/bra", 4))
        assertEquals("plan", nativeCommandQuery("/plan fix", 5))
        assertNull(nativeCommandQuery("/plan fix", 7))
        assertNull(nativeCommandQuery("hello /plan", 11))
        assertNull(nativeCommandQuery("", 0))
    }

    @Test fun slashPickerSeparatesCommandsFromSkillsAndSpawnsSlash() {
        val items = listOf(
            NativeCommand("plan", "Plan first", kind = "command"),
            NativeCommand("compact", "Compact history", kind = "command"),
            NativeCommand("brainstorming", "Design first", kind = "skill"),
            NativeCommand("archify", "Draw diagrams", kind = "skill"),
        )
        // Typing `/` directly (COMMANDS_ONLY) never exposes skills.
        val commandsOnly = filterNativeCommands(items, SlashPickerMode.COMMANDS_ONLY, "")
        assertEquals(listOf("plan", "compact"), commandsOnly.map { it.name })
        // Launching via `+ -> Skills` (SKILLS_ONLY) exposes ONLY skills.
        val skillsOnly = filterNativeCommands(items, SlashPickerMode.SKILLS_ONLY, "")
        assertEquals(listOf("brainstorming", "archify"), skillsOnly.map { it.name })
        assertEquals(listOf("archify"), filterNativeCommands(items, SlashPickerMode.SKILLS_ONLY, "arch").map { it.name })
        assertTrue(filterNativeCommands(items, SlashPickerMode.NONE, "").isEmpty())

        assertEquals("/" to 1, spawnLeadingSlash(""))
        assertEquals("/ keep draft" to 1, spawnLeadingSlash("keep draft"))
        assertEquals("/ fix" to 1, spawnLeadingSlash("/plan fix"))
    }

    @Test fun workspaceFileMentionReplacesAtTokenCleanly() {
        val text = "check @chatw please"
        val query = referenceQuery(text, 12)!!
        assertEquals("chatw", query.query)
        val (updated, cursor) = insertWorkspaceFileMention(text, query, "android/ChatWorkspace.kt")
        assertEquals("check @android/ChatWorkspace.kt please", updated)
        assertTrue(cursor in 1..updated.length)
    }
}
