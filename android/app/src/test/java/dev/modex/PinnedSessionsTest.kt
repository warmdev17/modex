package dev.modex

import org.json.JSONArray
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class PinnedSessionsTest {
    @Test fun togglePinnedThreadPrependsUnpinsDedupsAndCaps() {
        var pins = emptyList<String>()
        pins = togglePinnedThread(pins, "  ")
        assertTrue(pins.isEmpty())

        pins = togglePinnedThread(pins, "t-1")
        pins = togglePinnedThread(pins, " t-2 ")
        assertEquals(listOf("t-2", "t-1"), pins)

        pins = togglePinnedThread(pins, "t-1")
        assertEquals(listOf("t-2"), pins)

        var capped = emptyList<String>()
        for (i in 1..60) {
            capped = togglePinnedThread(capped, "th-$i", maxEntries = 50)
        }
        assertEquals(50, capped.size)
        assertEquals("th-60", capped.first())
        assertEquals("th-11", capped.last())
    }

    @Test fun pruneRetainAndReadPinnedThreadsPreserveOrderAndIgnoreBlanks() {
        val current = listOf("a", "b", "c", "d")
        assertEquals(listOf("a", "c"), prunePinnedThreads(current, setOf("b", "d")))
        assertEquals(listOf("b", "d"), retainPinnedThreads(current, setOf("d", "b", "z")))

        val json = JSONArray().put("  x ").put("").put("y").put("x").put("z")
        assertEquals(listOf("x", "y", "z"), readPinnedThreads(json, maxEntries = 5))
        assertEquals(listOf("x", "y"), readPinnedThreads(json, maxEntries = 2))
        assertTrue(readPinnedThreads(null).isEmpty())
    }
}
