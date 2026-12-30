package dev.modex

import org.json.JSONArray
import org.junit.Assert.assertEquals
import org.junit.Test

class ExpandedProjectsTest {
    @Test
    fun toggleExpandsCollapsesAndIgnoresBlankIds() {
        val empty = emptyList<String>()
        assertEquals(empty, toggleExpandedProject(empty, ""))
        assertEquals(empty, toggleExpandedProject(empty, "   "))

        val expanded = toggleExpandedProject(empty, "proj_a")
        assertEquals(listOf("proj_a"), expanded)

        val two = toggleExpandedProject(expanded, "proj_b")
        assertEquals(listOf("proj_a", "proj_b"), two)

        val collapsed = toggleExpandedProject(two, "proj_a")
        assertEquals(listOf("proj_b"), collapsed)
    }

    @Test
    fun toggleEnforcesLruCapEvictingOldest() {
        var state = emptyList<String>()
        for (i in 1..MAX_EXPANDED_PROJECTS) {
            state = toggleExpandedProject(state, "proj_$i")
        }
        assertEquals(MAX_EXPANDED_PROJECTS, state.size)
        assertEquals("proj_1", state.first())

        val afterOverflow = toggleExpandedProject(state, "proj_extra")
        assertEquals(MAX_EXPANDED_PROJECTS, afterOverflow.size)
        assertEquals("proj_2", afterOverflow.first())
        assertEquals("proj_extra", afterOverflow.last())
    }

    @Test
    fun markProjectExpandedPromotesRecencyAndRespectsCap() {
        val initial = listOf("p1", "p2", "p3")
        val promoted = markProjectExpanded(initial, "p1", maxEntries = 3)
        assertEquals(listOf("p2", "p3", "p1"), promoted)

        val evicted = markProjectExpanded(promoted, "p4", maxEntries = 3)
        assertEquals(listOf("p3", "p1", "p4"), evicted)
        assertEquals(evicted, markProjectExpanded(evicted, "  ", maxEntries = 3))
    }

    @Test
    fun pruneRemovesDeletedProjectsWhileKeepingLruOrder() {
        val current = listOf("p1", "p2", "p3", "p4")
        val pruned = pruneExpandedProjects(current, setOf("p2", "p4", "p99"))
        assertEquals(listOf("p2", "p4"), pruned)
        assertEquals(emptyList<String>(), pruneExpandedProjects(current, emptySet()))
    }

    @Test
    fun readExpandedProjectsSanitizesNullsBlanksDuplicatesAndOversizedArrays() {
        assertEquals(emptyList<String>(), readExpandedProjects(null))

        val raw = JSONArray()
            .put("p1")
            .put("")
            .put(org.json.JSONObject.NULL)
            .put("p2")
            .put("p1") // duplicate promotes p1 after p2
            .put("p3")
            .put("p4")
        assertEquals(listOf("p1", "p3", "p4"), readExpandedProjects(raw, maxEntries = 3))
    }

    @Test
    fun projectsSectionCollapseRespectsFilterAndEmptyList() {
        assertEquals(true, isProjectsSectionCollapsed(collapsed = true, hasActiveFilter = false, visibleProjectCount = 3))
        assertEquals(false, isProjectsSectionCollapsed(collapsed = true, hasActiveFilter = true, visibleProjectCount = 3))
        assertEquals(false, isProjectsSectionCollapsed(collapsed = true, hasActiveFilter = false, visibleProjectCount = 0))
        assertEquals(false, isProjectsSectionCollapsed(collapsed = false, hasActiveFilter = false, visibleProjectCount = 3))
        assertEquals(emptyList<String>(), collapseAllExpandedProjects())
    }
}
