package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.util.Locale

class ModexI18nTest {
    @Test fun resolvesSystemExplicitVietnameseAndEnglishCleanly() {
        val viLocale = Locale.forLanguageTag("vi-VN")
        assertEquals(ResolvedLanguage.VI, resolveAppLanguage(AppLanguage.SYSTEM, viLocale))
        assertEquals(ResolvedLanguage.EN, resolveAppLanguage(AppLanguage.SYSTEM, Locale.US))
        assertEquals(ResolvedLanguage.VI, resolveAppLanguage(AppLanguage.VI, Locale.US))
        assertEquals(ResolvedLanguage.EN, resolveAppLanguage(AppLanguage.EN, viLocale))
    }

    @Test fun fromCodeFallsBackToSystemForUnknownValues() {
        assertEquals(AppLanguage.VI, AppLanguage.fromCode("vi"))
        assertEquals(AppLanguage.EN, AppLanguage.fromCode("EN"))
        assertEquals(AppLanguage.SYSTEM, AppLanguage.fromCode("system"))
        assertEquals(AppLanguage.SYSTEM, AppLanguage.fromCode("fr"))
        assertEquals(AppLanguage.SYSTEM, AppLanguage.fromCode(null))
    }

    @Test fun trNowRespectsExplicitLanguage() {
        assertEquals("Settings", trNow("Settings", "Cài đặt", ResolvedLanguage.EN))
        assertEquals("Cài đặt", trNow("Settings", "Cài đặt", ResolvedLanguage.VI))
    }

    @Test fun initialThemePrefsMigrateLegacyUsersWithoutLosingThemeChoice() {
        val fresh = resolveInitialThemePrefs(
            hasThemeMode = false,
            storedModeCode = null,
            storedLegacyThemeId = null,
            storedDarkId = null,
            storedLightId = null,
            hasLegacyPrefs = false,
        )
        assertEquals(InitialThemePrefs(ThemeMode.SYSTEM, "catppuccin-mocha", "catppuccin-latte"), fresh)

        val legacyDark = resolveInitialThemePrefs(
            hasThemeMode = false,
            storedModeCode = null,
            storedLegacyThemeId = "tokyo-night",
            storedDarkId = null,
            storedLightId = null,
            hasLegacyPrefs = true,
        )
        assertEquals(InitialThemePrefs(ThemeMode.DARK, "tokyo-night", "catppuccin-latte"), legacyDark)

        val legacyLight = resolveInitialThemePrefs(
            hasThemeMode = false,
            storedModeCode = null,
            storedLegacyThemeId = "github-light",
            storedDarkId = null,
            storedLightId = null,
            hasLegacyPrefs = true,
        )
        assertEquals(InitialThemePrefs(ThemeMode.LIGHT, "catppuccin-mocha", "github-light"), legacyLight)

        val legacyPreTheme = resolveInitialThemePrefs(
            hasThemeMode = false,
            storedModeCode = null,
            storedLegacyThemeId = null,
            storedDarkId = null,
            storedLightId = null,
            hasLegacyPrefs = true,
        )
        assertEquals(InitialThemePrefs(ThemeMode.DARK, "catppuccin-mocha", "catppuccin-latte"), legacyPreTheme)

        val explicitSystem = resolveInitialThemePrefs(
            hasThemeMode = true,
            storedModeCode = "system",
            storedLegacyThemeId = "catppuccin-mocha",
            storedDarkId = "oled-black",
            storedLightId = "gruvbox-light",
            hasLegacyPrefs = true,
        )
        assertEquals(InitialThemePrefs(ThemeMode.SYSTEM, "oled-black", "gruvbox-light"), explicitSystem)
    }
}
