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

    @Test fun filterSidebarProjectsHidesEmptyProjectsUnderFacetFiltersAndMatchesSearch() {
        val projects = listOf(
            RemoteProject(id = "p-modex", name = "Modex", roots = listOf("/work/modex")),
            RemoteProject(id = "p-idle", name = "IdleApp", roots = listOf("/work/idle")),
            RemoteProject(id = "p-empty", name = "EmptyProj", roots = listOf("/work/empty")),
        )
        val byProject = mapOf(
            "p-modex" to listOf("s1"),
            "p-idle" to emptyList(),
            "p-empty" to emptyList(),
        )

        // No filter keeps every project including empty ones.
        assertEquals(
            listOf("p-modex", "p-idle", "p-empty"),
            filterSidebarProjects(projects, byProject, search = "", hasFacetFilter = false).map { it.id },
        )

        // Facet filter (runningOnly or agentFilter) keeps only projects with matching sessions.
        assertEquals(
            listOf("p-modex"),
            filterSidebarProjects(projects, byProject, search = "", hasFacetFilter = true).map { it.id },
        )

        // Search-only matches by project name, root path, or matching session.
        val noMatchingSessions = mapOf(
            "p-modex" to emptyList<String>(),
            "p-idle" to emptyList<String>(),
            "p-empty" to emptyList<String>(),
        )
        assertEquals(
            listOf("p-idle"),
            filterSidebarProjects(projects, noMatchingSessions, search = "idle", hasFacetFilter = false).map { it.id },
        )
        assertEquals(
            listOf("p-empty"),
            filterSidebarProjects(projects, noMatchingSessions, search = "/work/empty", hasFacetFilter = false).map { it.id },
        )
        assertEquals(
            listOf("p-modex", "p-idle"),
            filterSidebarProjects(projects, byProject, search = "idle", hasFacetFilter = false).map { it.id },
        )

        // Combined facet + search still hides projects with zero matching sessions even if name matches.
        assertTrue(
            filterSidebarProjects(projects, noMatchingSessions, search = "idle", hasFacetFilter = true).isEmpty(),
        )
    }

    @Test fun visitedThreadHistoryPreviousJumpAndUnreadPruningWork() {
        var visited = emptyList<String>()
        visited = recordVisitedThread(visited, "s1", cap = 3)
        visited = recordVisitedThread(visited, "s2", cap = 3)
        visited = recordVisitedThread(visited, "s3", cap = 3)
        visited = recordVisitedThread(visited, "s1", cap = 3)
        assertEquals(listOf("s1", "s3", "s2"), visited)

        visited = recordVisitedThread(visited, "s4", cap = 3)
        assertEquals(listOf("s4", "s1", "s3"), visited)

        assertEquals("s1", previousVisitedThread(visited, currentThreadId = "s4", availableThreads = setOf("s4", "s1", "s3")))
        assertEquals("s3", previousVisitedThread(visited, currentThreadId = "s4", availableThreads = setOf("s4", "s3")))
        assertEquals(null, previousVisitedThread(visited, currentThreadId = "s4", availableThreads = setOf("s4")))

        assertEquals(setOf("s2"), pruneUnreadThreads(setOf("s1", "s2"), setOf("s1", "s9")))
    }
}
