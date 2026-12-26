package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class PromptSnippetsTest {
    @Test fun normalizeSnippetNameAndTagsFollowSlugRules() {
        assertEquals("quick-review", normalizeSnippetName(" /Quick Review!! "))
        assertEquals("fix-api", normalizeSnippetName("fix\\api/"))
        assertEquals("", normalizeSnippetName("///"))
        assertTrue(normalizeSnippetName("a".repeat(80)).length <= 48)

        assertEquals(listOf("review", "go", "bug"), normalizeSnippetTags("#Review, go  #bug, review"))
        assertEquals(8, normalizeSnippetTags((1..12).joinToString(",") { "t$it" }).size)
    }

    @Test fun filterSerializeParseAndDraftInsertWorkCleanly() {
        val list = listOf(
            PromptSnippet("review", "Code Review", "Check concurrency & locks", listOf("go", "race"), 100L),
            PromptSnippet("perf", "Perf Check", "Inspect memory allocations", listOf("bench"), 200L),
        )
        assertEquals(listOf("review"), filterPromptSnippets(list, "locks").map { it.name })
        assertEquals(listOf("review"), filterPromptSnippets(list, "race").map { it.name })
        assertEquals(listOf("perf"), filterPromptSnippets(list, "PERF").map { it.name })
        assertEquals(2, filterPromptSnippets(list, "   ").size)

        val encoded = serializePromptSnippets(list)
        val decoded = parsePromptSnippets(encoded)
        assertEquals(list, decoded)

        assertTrue(parsePromptSnippets("{corrupt").isEmpty())
        assertTrue(parsePromptSnippets(null).isEmpty())

        assertEquals("Check code", insertSnippetIntoDraft("   ", "Check code"))
        assertEquals("Hello\n\nCheck code", insertSnippetIntoDraft("Hello  ", "Check code"))
    }
}
