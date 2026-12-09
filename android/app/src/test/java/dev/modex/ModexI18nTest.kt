package dev.modex

import org.junit.Assert.assertEquals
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
}
