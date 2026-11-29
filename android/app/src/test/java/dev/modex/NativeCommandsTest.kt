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
}
