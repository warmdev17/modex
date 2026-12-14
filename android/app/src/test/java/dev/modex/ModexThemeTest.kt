package dev.modex

import androidx.compose.foundation.interaction.PressInteraction
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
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

    @Test fun hairlineRemainsDistinctFromEveryTonalContainerSurface() {
        val palette = CatppuccinMochaPalette
        for (container in listOf(palette.crust, palette.mantle, palette.base, palette.surface)) {
            assertNotEquals("hairline must remain visible on $container", container, palette.hairline)
        }
    }

    @Test fun catalogCoversExactNineteenThemesAndNineAccents() {
        assertEquals(19, MODEX_THEMES.size)
        assertEquals(12, MODEX_THEMES.count { it.palette.isDark })
        assertEquals(7, MODEX_THEMES.count { !it.palette.isDark })
        assertEquals(MODEX_THEMES.size, MODEX_THEMES.map { it.id }.toSet().size)
        assertEquals(
            listOf("theme", "blue", "cyan", "green", "amber", "orange", "pink", "purple", "red"),
            ACCENT_PRESETS.map { it.id },
        )
    }

    @Test fun everyThemeAndAccentPairMaintainsContrastHairlinePressedAndPlanDistinctness() {
        for (spec in MODEX_THEMES) {
            for (preset in ACCENT_PRESETS) {
                val (p, _) = resolveThemeAndSyntax(spec.id, preset.id)
                assertTrue("${spec.id}/${preset.id} onAccent", contrastRatio(p.onAccent, p.accent) >= 4.5f)
                assertTrue("${spec.id}/${preset.id} text", contrastRatio(p.text, p.base) >= 7.0f)
                assertTrue("${spec.id}/${preset.id} subtext", contrastRatio(p.subtext, p.base) >= 4.0f)
                assertTrue("${spec.id}/${preset.id} danger on base", contrastRatio(p.danger, p.base) >= 4.5f)
                assertTrue("${spec.id}/${preset.id} onError", contrastRatio(contrastInkFor(p.danger), p.danger) >= 4.5f)
                assertTrue("${spec.id}/${preset.id} planAccent on base", contrastRatio(p.planAccent, p.base) >= 4.5f)
                assertTrue("${spec.id}/${preset.id} planAccent on mantle", contrastRatio(p.planAccent, p.mantle) >= 4.2f)
                val primaryContainerBg = androidx.compose.ui.graphics.lerp(p.base, p.accent, if (p.isDark) 0.22f else 0.14f)
                assertTrue("${spec.id}/${preset.id} text on primaryContainer", contrastRatio(p.text, primaryContainerBg) >= 6.0f)
                for (c in listOf(p.crust, p.mantle, p.base, p.surface)) {
                    assertNotEquals("${spec.id} hairline == $c", c, p.hairline)
                }
                assertNotEquals("${spec.id}/${preset.id} pressed accent", p.accent, pressedContainerColor(p.accent, p))
                assertNotEquals("${spec.id}/${preset.id} pressed surface", p.surface, pressedContainerColor(p.surface, p))
                assertNotEquals("${spec.id}/${preset.id} pressed base", p.base, pressedContainerColor(p.base, p))
                assertNotEquals("${spec.id}/${preset.id} planAccent", p.accent, p.planAccent)
                val dist = kotlin.math.abs(p.planAccent.red - p.accent.red) +
                    kotlin.math.abs(p.planAccent.green - p.accent.green) +
                    kotlin.math.abs(p.planAccent.blue - p.accent.blue)
                assertTrue("${spec.id}/${preset.id} plan guard dist=$dist", dist >= 0.45f)
                val hueDelta = hueDeltaDegrees(p.planAccent, p.accent)
                assertTrue("${spec.id}/${preset.id} plan guard hueDelta=$hueDelta", hueDelta >= 50f)
                if (preset.id == "pink") {
                    val planHue = colorHueDegrees(p.planAccent)
                    assertTrue("${spec.id}/pink shifted away from pink/rose, got hue=$planHue", planHue in 150f..260f)
                }
            }
        }
        assertEquals(resolveThemeAndSyntax("catppuccin-mocha", "theme"), resolveThemeAndSyntax("missing", "bad"))
    }

    @Test fun filterThemesPartitionsDarkAndLightCatalogAccurately() {
        assertEquals(19, filterThemes(ThemePickerFilter.ALL).size)
        assertEquals(12, filterThemes(ThemePickerFilter.DARK).size)
        assertEquals(7, filterThemes(ThemePickerFilter.LIGHT).size)
        assertTrue(filterThemes(ThemePickerFilter.DARK).all { it.palette.isDark })
        assertTrue(filterThemes(ThemePickerFilter.LIGHT).none { it.palette.isDark })
    }

    @Test fun lightSystemBarsFollowsThemePolarity() {
        for (spec in MODEX_THEMES) {
            assertEquals(!spec.palette.isDark, shouldUseLightSystemBars(spec.palette))
        }
    }

    @Test fun systemThemeModeResolvesPairedDarkAndLightWithPolarityFallback() {
        assertEquals("oled-black", resolveActiveThemeId(ThemeMode.SYSTEM, "oled-black", "github-light", systemIsDark = true))
        assertEquals("github-light", resolveActiveThemeId(ThemeMode.SYSTEM, "oled-black", "github-light", systemIsDark = false))
        assertEquals("tokyo-night", resolveActiveThemeId(ThemeMode.DARK, "tokyo-night", "gruvbox-light", systemIsDark = false))
        assertEquals("gruvbox-light", resolveActiveThemeId(ThemeMode.LIGHT, "tokyo-night", "gruvbox-light", systemIsDark = true))
        // Cross-polarity / invalid IDs fall back safely to polarity defaults.
        assertEquals("catppuccin-mocha", darkThemeSpecById("github-light").id)
        assertEquals("catppuccin-mocha", darkThemeSpecById("missing").id)
        assertEquals("catppuccin-latte", lightThemeSpecById("tokyo-night").id)
        assertEquals("catppuccin-latte", lightThemeSpecById("missing").id)
        assertEquals(ThemeMode.DARK, ThemeMode.fromCode("unknown"))
        assertEquals(ThemeMode.SYSTEM, ThemeMode.fromCode("SYSTEM"))
        assertEquals(ThemeMode.LIGHT, ThemeMode.fromCode("light"))
    }

    @Test fun controlSurfaceHelpersMaintainStepSeparationAndContrastAcrossCatalog() {
        for (spec in MODEX_THEMES) {
            val p = spec.palette
            val track = controlTrackColor(p)
            val thumb = controlThumbColor(p)
            val cardBtn = cardControlSurfaceColor(p)
            val hair = softHairline(p)
            assertNotEquals("${spec.id} thumb vs track", thumb, track)
            assertNotEquals("${spec.id} cardBtn vs mantle", cardBtn, p.mantle)
            assertTrue("${spec.id} text on thumb", contrastRatio(p.text, thumb) >= 5.5f)
            assertTrue("${spec.id} text on cardBtn", contrastRatio(p.text, cardBtn) >= 5.5f)
            assertTrue("${spec.id} subtext on track", contrastRatio(p.subtext, track) >= 3.5f)
            assertTrue("${spec.id} soft hairline alpha", hair.alpha in 0.6f..0.85f)
            if (!p.isDark) {
                assertEquals("${spec.id} light card button is base", p.base, cardBtn)
                assertEquals("${spec.id} light thumb is base", p.base, thumb)
                assertEquals("${spec.id} light track is crust", p.crust, track)
            } else {
                assertEquals("${spec.id} dark card button is surface", p.surface, cardBtn)
                assertEquals("${spec.id} dark thumb is surface", p.surface, thumb)
            }
        }
    }

    @Test fun collectModexPressedClearsPressedStateOnReleaseCancelAndCoroutineCancellation() = runBlocking {
        val interactions = MutableSharedFlow<androidx.compose.foundation.interaction.Interaction>(extraBufferCapacity = 8)
        var currentPressed = true
        val job = launch(kotlinx.coroutines.Dispatchers.Unconfined) {
            collectModexPressed(interactions) { currentPressed = it }
        }
        assertFalse(currentPressed)

        val press = PressInteraction.Press(Offset.Zero)
        assertTrue(interactions.tryEmit(press))
        assertTrue(currentPressed)

        // Simulating LazyColumn reuse / window loss cancelling collection mid-press must clear pressed!
        job.cancelAndJoin()
        assertFalse(currentPressed)

        // Release and Cancel also clear pressed cleanly during active collection.
        val job2 = launch(kotlinx.coroutines.Dispatchers.Unconfined) {
            collectModexPressed(interactions) { currentPressed = it }
        }
        val press2 = PressInteraction.Press(Offset(5f, 5f))
        assertTrue(interactions.tryEmit(press2))
        assertTrue(currentPressed)
        assertTrue(interactions.tryEmit(PressInteraction.Release(press2)))
        assertFalse(currentPressed)

        val press3 = PressInteraction.Press(Offset(8f, 8f))
        assertTrue(interactions.tryEmit(press3))
        assertTrue(currentPressed)
        assertTrue(interactions.tryEmit(PressInteraction.Cancel(press3)))
        assertFalse(currentPressed)
        job2.cancelAndJoin()
    }
}
