package dev.modex

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class LandscapeAndComposerLayoutTest {
    @Test
    fun detectsCompactLandscapePhoneHeightsOnly() {
        // Typical Android phone in landscape (~395 x 850 dp)
        assertTrue(isCompactLandscapeHeight(screenHeightDp = 395, screenWidthDp = 850))
        assertTrue(isCompactLandscapeHeight(screenHeightDp = 499, screenWidthDp = 900))
        // Portrait phone (~850 x 395 dp)
        assertFalse(isCompactLandscapeHeight(screenHeightDp = 850, screenWidthDp = 395))
        // Tablet in landscape (~800 x 1280 dp)
        assertFalse(isCompactLandscapeHeight(screenHeightDp = 800, screenWidthDp = 1280))
        // Square or invalid bounds
        assertFalse(isCompactLandscapeHeight(screenHeightDp = 400, screenWidthDp = 400))
        assertFalse(isCompactLandscapeHeight(screenHeightDp = 0, screenWidthDp = 800))
    }

    @Test
    fun collapsedStatusStripHidesWhenIdleDefaultAndShowsWhenActive() {
        assertFalse(shouldShowCollapsedComposerStatusBar(workActive = false, runningAgents = 0, modeNeedsSurface = false))
        assertTrue(shouldShowCollapsedComposerStatusBar(workActive = true, runningAgents = 0, modeNeedsSurface = false))
        assertTrue(shouldShowCollapsedComposerStatusBar(workActive = false, runningAgents = 2, modeNeedsSurface = false))
        assertTrue(shouldShowCollapsedComposerStatusBar(workActive = false, runningAgents = 0, modeNeedsSurface = true))
    }
}
