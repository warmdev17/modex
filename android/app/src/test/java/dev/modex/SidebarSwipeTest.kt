package dev.modex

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
}
