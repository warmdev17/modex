package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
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
}
