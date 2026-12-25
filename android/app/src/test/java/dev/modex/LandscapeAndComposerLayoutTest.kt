package dev.modex

import org.junit.Assert.assertEquals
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
    fun collapsedStatusStripHidesWhenIdleDefaultAndShowsOnlyForModeSurface() {
        assertFalse(shouldShowCollapsedComposerStatusBar(runningAgents = 0, modeNeedsSurface = false))
        assertFalse(shouldShowCollapsedComposerStatusBar(runningAgents = 2, modeNeedsSurface = false))
        assertTrue(shouldShowCollapsedComposerStatusBar(runningAgents = 0, modeNeedsSurface = true))
    }

    @Test
    fun symmetricHorizontalInsetsBalanceCutoutsInLandscapeOnly() {
        // Landscape punch-hole on left (96px) vs none on right (0px) balances both sides + extraPx.
        assertEquals(112 to 112, computeSymmetricHorizontalInsetPx(left = 96, right = 0, isLandscape = true, extraPx = 16))
        assertEquals(80 to 80, computeSymmetricHorizontalInsetPx(left = 12, right = 80, isLandscape = true, extraPx = 0))
        // Portrait preserves asymmetric left/right insets while adding extraPx to each side.
        assertEquals(48 to 16, computeSymmetricHorizontalInsetPx(left = 32, right = 0, isLandscape = false, extraPx = 16))
        assertEquals(10 to 24, computeSymmetricHorizontalInsetPx(left = 10, right = 24, isLandscape = false, extraPx = 0))
    }

    @Test
    fun executionModeIconMapsKnownModesAndFallsBackToShield() {
        assertEquals(ChatIcon.ModeShield, executionModeIcon("default"))
        assertEquals(ChatIcon.Edit, executionModeIcon("accept_edits"))
        assertEquals(ChatIcon.Edit, executionModeIcon("accept-edits"))
        assertEquals(ChatIcon.ModeBolt, executionModeIcon("auto"))
        assertEquals(ChatIcon.ModeBolt, executionModeIcon("bypassPermissions"))
        assertEquals(ChatIcon.ModePlan, executionModeIcon("plan"))
        assertEquals(ChatIcon.Terminal, executionModeIcon("build"))
        assertEquals(ChatIcon.ModeShield, executionModeIcon("custom-unknown"))
    }

    @Test
    fun composerExpandedCollapsesImmediatelyWhenImeTargetTurnsFalse() {
        // When IME animation target is supported, collapse starts on frame 0 even while keyboard is still sliding out.
        assertFalse(
            computeComposerExpanded(
                fieldFocused = true,
                hadKeyboard = true,
                keyboardVisible = true,
                imeTargetVisible = false,
                sawImeTarget = true,
                keepExpandedForPicker = false,
                hasExtraPanels = false,
            ),
        )
        // Picker open keeps composer expanded even after focus is cleared and IME closes.
        assertTrue(
            computeComposerExpanded(
                fieldFocused = false,
                hadKeyboard = false,
                keyboardVisible = false,
                imeTargetVisible = false,
                sawImeTarget = true,
                keepExpandedForPicker = true,
                hasExtraPanels = false,
            ),
        )
        // Before any imeAnimationTarget event is seen, fall back to keyboardVisible.
        assertTrue(
            computeComposerExpanded(
                fieldFocused = false,
                hadKeyboard = true,
                keyboardVisible = true,
                imeTargetVisible = false,
                sawImeTarget = false,
                keepExpandedForPicker = false,
                hasExtraPanels = false,
            ),
        )
    }
}
