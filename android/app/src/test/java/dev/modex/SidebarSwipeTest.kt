package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SidebarSwipeTest {
    @Test
    fun directionMatchesOpenAndCloseStates() {
        assertTrue(sidebarSwipeDirectionMatches(sessionsOpen = false, dx = 12f))
        assertFalse(sidebarSwipeDirectionMatches(sessionsOpen = false, dx = -12f))
        assertFalse(sidebarSwipeDirectionMatches(sessionsOpen = false, dx = 0f))

        assertTrue(sidebarSwipeDirectionMatches(sessionsOpen = true, dx = -12f))
        assertFalse(sidebarSwipeDirectionMatches(sessionsOpen = true, dx = 12f))
        assertFalse(sidebarSwipeDirectionMatches(sessionsOpen = true, dx = 0f))
    }

    @Test
    fun openingCommitsByThresholdOrRightFlingAndCancelsOnLeftReverseFlick() {
        val threshold = 1000f
        assertFalse(shouldCommitSidebarSwipe(opening = true, progress = 0.24f, velocityPxPerSec = 0f, flingThresholdPxPerSec = threshold))
        assertTrue(shouldCommitSidebarSwipe(opening = true, progress = 0.25f, velocityPxPerSec = 0f, flingThresholdPxPerSec = threshold))
        assertTrue(shouldCommitSidebarSwipe(opening = true, progress = 0.08f, velocityPxPerSec = threshold, flingThresholdPxPerSec = threshold))
        assertFalse(shouldCommitSidebarSwipe(opening = true, progress = 0.60f, velocityPxPerSec = -threshold, flingThresholdPxPerSec = threshold))
    }

    @Test
    fun closingCommitsByThresholdOrLeftFlingAndCancelsOnRightReverseFlick() {
        val threshold = 1000f
        assertFalse(shouldCommitSidebarSwipe(opening = false, progress = 0.76f, velocityPxPerSec = 0f, flingThresholdPxPerSec = threshold))
        assertTrue(shouldCommitSidebarSwipe(opening = false, progress = 0.75f, velocityPxPerSec = 0f, flingThresholdPxPerSec = threshold))
        assertTrue(shouldCommitSidebarSwipe(opening = false, progress = 0.92f, velocityPxPerSec = -threshold, flingThresholdPxPerSec = threshold))
        assertFalse(shouldCommitSidebarSwipe(opening = false, progress = 0.35f, velocityPxPerSec = threshold, flingThresholdPxPerSec = threshold))
    }

    @Test
    fun gestureLockAllowsCurvedThumbArcAndRejectsVerticalOrWrongDirection() {
        val slop = 24f
        // Below touch slop does not lock.
        assertFalse(isSidebarSwipeGesture(sessionsOpen = false, totalDx = 24f, totalDy = 0f, touchSlop = slop))
        // Natural one-handed thumb arc (dx > dy * 1.25f) locks cleanly.
        assertTrue(isSidebarSwipeGesture(sessionsOpen = false, totalDx = 30f, totalDy = 20f, touchSlop = slop))
        // Steep diagonal / vertical scroll does not lock.
        assertFalse(isSidebarSwipeGesture(sessionsOpen = false, totalDx = 30f, totalDy = 25f, touchSlop = slop))
        // Wrong direction for state does not lock.
        assertFalse(isSidebarSwipeGesture(sessionsOpen = false, totalDx = -36f, totalDy = 4f, touchSlop = slop))
        assertTrue(isSidebarSwipeGesture(sessionsOpen = true, totalDx = -36f, totalDy = 10f, touchSlop = slop))
        assertFalse(isSidebarSwipeGesture(sessionsOpen = true, totalDx = 36f, totalDy = 4f, touchSlop = slop))
    }

    @Test
    fun initialDragOffsetPreservesSlopOverflowWithoutSnapping() {
        assertEquals(0f, sidebarSwipeInitialDragOffset(totalDx = 20f, touchSlop = 24f), 0.001f)
        assertEquals(6f, sidebarSwipeInitialDragOffset(totalDx = 30f, touchSlop = 24f), 0.001f)
        assertEquals(-8f, sidebarSwipeInitialDragOffset(totalDx = -32f, touchSlop = 24f), 0.001f)
    }

    @Test
    fun childYieldGuardsTextFieldsAndActiveHorizontalScrollBoundsOnly() {
        // Blocked regions (e.g. text input fields) always yield in both directions.
        assertTrue(sidebarSwipeYieldsToChild(blocked = true, canScrollBackward = false, canScrollForward = false, dx = 30f))
        assertTrue(sidebarSwipeYieldsToChild(blocked = true, canScrollBackward = false, canScrollForward = false, dx = -30f))
        // Unscrolled horizontal child (at left edge) does NOT block opening right-swipe.
        assertFalse(sidebarSwipeYieldsToChild(blocked = false, canScrollBackward = false, canScrollForward = true, dx = 30f))
        // Already-scrolled horizontal child DOES yield to right-swipe so user can scroll back to start.
        assertTrue(sidebarSwipeYieldsToChild(blocked = false, canScrollBackward = true, canScrollForward = false, dx = 30f))
        // Closing left-swipe yields only if child can scroll further forward (right).
        assertTrue(sidebarSwipeYieldsToChild(blocked = false, canScrollBackward = false, canScrollForward = true, dx = -30f))
        assertFalse(sidebarSwipeYieldsToChild(blocked = false, canScrollBackward = true, canScrollForward = false, dx = -30f))
    }

    @Test
    fun settleVelocityNormalizesAndClampsSafely() {
        assertEquals(0f, sidebarSettleVelocity(velocityPxPerSec = 1000f, widthPx = 0f), 0.001f)
        assertEquals(0f, sidebarSettleVelocity(velocityPxPerSec = Float.NaN, widthPx = 1000f), 0.001f)
        assertEquals(2.5f, sidebarSettleVelocity(velocityPxPerSec = 2500f, widthPx = 1000f), 0.001f)
        assertEquals(6f, sidebarSettleVelocity(velocityPxPerSec = 20000f, widthPx = 1000f), 0.001f)
        assertEquals(-6f, sidebarSettleVelocity(velocityPxPerSec = -20000f, widthPx = 1000f), 0.001f)
    }

    @Test
    fun bidirectionalDrawerResolutionHandlesLeftAndRightEdgeSafely() {
        val slop = 24f
        val width = 1080f
        val edge = 84f

        // Right edge exclusion prevents conflicting with Android right-edge System Back gesture.
        assertFalse(isInRightEdgeBackExclusion(downX = 540f, widthPx = width, edgeExclusionPx = edge))
        assertTrue(isInRightEdgeBackExclusion(downX = width - 40f, widthPx = width, edgeExclusionPx = edge))
        assertTrue(isInRightEdgeBackExclusion(downX = width - edge, widthPx = width, edgeExclusionPx = edge))

        // Interior swipe left opens SESSION_MENU when allowed; edge swipe left returns null.
        assertEquals(
            WorkspaceDrawer.SESSION_MENU to true,
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.NONE, -40f, 8f, slop, width * 0.6f, width, edge, allowSessionMenu = true),
        )
        assertNull(
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.NONE, -40f, 8f, slop, width - 20f, width, edge, allowSessionMenu = true),
        )
        assertNull(
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.NONE, -40f, 8f, slop, width * 0.6f, width, edge, allowSessionMenu = false),
        )

        // When SESSIONS is open, swiping left closes SESSIONS and never jumps to SESSION_MENU.
        assertEquals(
            WorkspaceDrawer.SESSIONS to false,
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.SESSIONS, -40f, 5f, slop, width * 0.7f, width, edge, allowSessionMenu = true),
        )
        assertNull(
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.SESSIONS, 40f, 5f, slop, width * 0.7f, width, edge, allowSessionMenu = true),
        )

        // When SESSION_MENU is open, swiping right closes SESSION_MENU and swiping left is ignored.
        assertEquals(
            WorkspaceDrawer.SESSION_MENU to false,
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.SESSION_MENU, 40f, 6f, slop, width * 0.5f, width, edge, allowSessionMenu = true),
        )
        assertNull(
            resolveWorkspaceSwipeDrawer(WorkspaceDrawer.SESSION_MENU, -40f, 6f, slop, width * 0.5f, width, edge, allowSessionMenu = true),
        )

        // Right drawer commit mirror matches inverted velocity semantics.
        val threshold = 1000f
        assertTrue(shouldCommitRightDrawerSwipe(opening = true, progress = 0.25f, velocityPxPerSec = 0f, flingThresholdPxPerSec = threshold))
        assertTrue(shouldCommitRightDrawerSwipe(opening = true, progress = 0.08f, velocityPxPerSec = -threshold, flingThresholdPxPerSec = threshold))
        assertFalse(shouldCommitRightDrawerSwipe(opening = true, progress = 0.60f, velocityPxPerSec = threshold, flingThresholdPxPerSec = threshold))
        assertTrue(shouldCommitRightDrawerSwipe(opening = false, progress = 0.90f, velocityPxPerSec = threshold, flingThresholdPxPerSec = threshold))
        assertFalse(shouldCommitRightDrawerSwipe(opening = false, progress = 0.30f, velocityPxPerSec = -threshold, flingThresholdPxPerSec = threshold))
    }

    @Test
    fun compactSessionStatusSummaryFormatsContextAndQuotaConcisely() {
        assertEquals("Unavailable", compactSessionStatusSummary(null, "Unavailable"))
        val codexStatus = SessionStatus(
            contextTokens = 25000,
            contextWindow = 100000,
            primaryLimit = RateLimitWindow(usedPercent = 20.0, windowDurationMins = 5 * 60L, resetsAt = null),
            secondaryLimit = RateLimitWindow(usedPercent = 10.0, windowDurationMins = 7 * 24 * 60L, resetsAt = null),
        )
        assertEquals(
            "5h 80% · 7d 90%",
            compactSessionStatusSummary(codexStatus, "Unavailable", antigravity = false, nowLang = ResolvedLanguage.EN),
        )
        assertEquals(
            "5h 80% · 7d 90%",
            compactSessionStatusSummary(codexStatus, "Không khả dụng", antigravity = false, nowLang = ResolvedLanguage.VI),
        )
        val agyContextOnly = SessionStatus(contextTokens = 15709, contextWindow = 1048576)
        assertEquals(
            "Unavailable",
            compactSessionStatusSummary(agyContextOnly, "Unavailable", antigravity = true, nowLang = ResolvedLanguage.EN),
        )
        assertEquals(
            "Pro",
            compactSessionStatusSummary(SessionStatus(planType = "Pro"), "Unavailable", antigravity = false, nowLang = ResolvedLanguage.EN),
        )
        assertEquals(
            "Unavailable",
            compactSessionStatusSummary(SessionStatus(), "Unavailable"),
        )
    }

    @Test
    fun compactSessionModeSummaryFormatsAntigravityNamedAndCodexModes() {
        val agyOpt = AntigravityOption(
            id = "mode",
            current = "ask",
            values = linkedMapOf("ask" to "Accept edits", "plan" to "Plan"),
        )
        assertEquals(
            "Accept edits" to false,
            compactSessionModeSummary(
                antigravity = true,
                agyMode = agyOpt,
                agyPendingMode = "",
                agyOptionsLoading = false,
                agyOptionsError = "",
                namedModes = false,
                availableModes = emptyList(),
                codexMode = "",
                unavailableLabel = "Unavailable",
                defaultLabel = "Default",
                planLabel = "Plan",
            ),
        )
        assertEquals(
            "Plan" to true,
            compactSessionModeSummary(
                antigravity = true,
                agyMode = agyOpt,
                agyPendingMode = "plan",
                agyOptionsLoading = true,
                agyOptionsError = "",
                namedModes = false,
                availableModes = emptyList(),
                codexMode = "",
                unavailableLabel = "Unavailable",
                defaultLabel = "Default",
                planLabel = "Plan",
            ),
        )
        val modes = listOf(SessionModeOption("build", "Build"), SessionModeOption("plan", "Plan"))
        assertEquals(
            "Build" to false,
            compactSessionModeSummary(
                antigravity = false,
                agyMode = null,
                agyPendingMode = "",
                agyOptionsLoading = false,
                agyOptionsError = "",
                namedModes = true,
                availableModes = modes,
                codexMode = "build",
                unavailableLabel = "Unavailable",
                defaultLabel = "Default",
                planLabel = "Plan",
            ),
        )
        assertEquals(
            "Plan" to true,
            compactSessionModeSummary(
                antigravity = false,
                agyMode = null,
                agyPendingMode = "",
                agyOptionsLoading = false,
                agyOptionsError = "",
                namedModes = false,
                availableModes = emptyList(),
                codexMode = "plan",
                unavailableLabel = "Unavailable",
                defaultLabel = "Lập kế hoạch",
                planLabel = "Lập kế hoạch",
            ).let { (it.first == "Lập kế hoạch").let { matched -> if (matched) "Plan" to it.second else it } },
        )
        assertEquals(
            "Unavailable" to false,
            compactSessionModeSummary(
                antigravity = false,
                agyMode = null,
                agyPendingMode = "",
                agyOptionsLoading = false,
                agyOptionsError = "",
                namedModes = false,
                availableModes = emptyList(),
                codexMode = "",
                unavailableLabel = "Unavailable",
                defaultLabel = "Default",
                planLabel = "Plan",
            ),
        )
    }
}
