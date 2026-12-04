package dev.modex

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import org.junit.Assert.*
import org.junit.Test

class ModexThemeTest {
    @Test fun pressedContainerColorShiftsFilledButtonsWithoutPaintingTransparent() {
        val palette = CatppuccinMochaPalette

        // Accent buttons (Send blue, Plan pink, Stop red) darken smoothly on press.
        for (accent in listOf(palette.accent, palette.planAccent, palette.danger)) {
            val pressed = pressedContainerColor(accent, palette)
            assertNotEquals(accent, pressed)
            assertTrue("accent $accent should darken on press, got $pressed", pressed.luminance() < accent.luminance())
        }

        // Dark surfaces (Surface, Mantle, Base) lighten subtly on press.
        for (surface in listOf(palette.surface, palette.mantle, palette.base)) {
            val pressed = pressedContainerColor(surface, palette)
            assertNotEquals(surface, pressed)
            assertTrue("dark surface $surface should lighten subtly on press, got $pressed", pressed.luminance() > surface.luminance())
        }

        // Translucent accent chips boost tint alpha gently without muddying toward crust.
        val translucent = palette.accent.copy(alpha = 0.16f)
        val pressedTranslucent = pressedContainerColor(translucent, palette)
        assertEquals(palette.accent.red, pressedTranslucent.red, 0.001f)
        assertTrue("translucent tint alpha should increase cleanly, got ${pressedTranslucent.alpha}", pressedTranslucent.alpha in 0.25f..0.45f)

        // Transparent/unspecified containers never sprout a background fill on press.
        assertEquals(Color.Transparent, pressedContainerColor(Color.Transparent, palette))
        assertEquals(Color.Unspecified, pressedContainerColor(Color.Unspecified, palette))
    }

    @Test fun pressedContentColorDimsVisibleTextAndIconsWithoutVanishing() {
        val pressedAccent = pressedContentColor(Mocha.Blue)
        assertTrue(pressedAccent.alpha in 0.4f..0.7f)
        assertEquals(Mocha.Blue.red, pressedAccent.red, 0.001f)
        assertEquals(Color.Transparent, pressedContentColor(Color.Transparent))
        assertEquals(Color.Unspecified, pressedContentColor(Color.Unspecified))
    }

    @Test fun hairlineRemainsDistinctFromEveryTonalContainerSurface() {
        val palette = CatppuccinMochaPalette
        for (container in listOf(palette.crust, palette.mantle, palette.base, palette.surface)) {
            assertNotEquals("hairline must remain visible on $container", container, palette.hairline)
        }
    }
}
