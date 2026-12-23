package dev.modex

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class VoicePromptTest {
    @Test
    fun appendVoiceTranscriptHandlesWhitespaceAndNewlines() {
        assertEquals("xin chào", appendVoiceTranscript("", "xin chào"))
        assertEquals("xin chào", appendVoiceTranscript("   ", "  xin chào  "))
        assertEquals("fix bug login page", appendVoiceTranscript("fix bug", "login page"))
        assertEquals("fix bug login page", appendVoiceTranscript("fix bug ", "login page"))
        assertEquals("line 1\nline 2", appendVoiceTranscript("line 1\n", "line 2"))
        assertEquals("keep me", appendVoiceTranscript("keep me", "   "))
    }

    @Test
    fun voiceLanguageFromCodeAndCycle() {
        assertEquals(VoiceLanguage.AUTO, VoiceLanguage.fromCode(null))
        assertEquals(VoiceLanguage.AUTO, VoiceLanguage.fromCode("unknown"))
        assertEquals(VoiceLanguage.VI, VoiceLanguage.fromCode("vi-vn"))
        assertEquals(VoiceLanguage.EN, VoiceLanguage.fromCode(" EN-US "))

        assertEquals(VoiceLanguage.VI, VoiceLanguage.AUTO.next())
        assertEquals(VoiceLanguage.EN, VoiceLanguage.VI.next())
        assertEquals(VoiceLanguage.AUTO, VoiceLanguage.EN.next())
    }

    @Test
    fun resolveVoiceLanguageTagCoversAllCombinations() {
        assertNull(resolveVoiceLanguageTag(VoiceLanguage.AUTO, ResolvedLanguage.EN))
        assertEquals("vi-VN", resolveVoiceLanguageTag(VoiceLanguage.AUTO, ResolvedLanguage.VI))
        assertEquals("vi-VN", resolveVoiceLanguageTag(VoiceLanguage.VI, ResolvedLanguage.EN))
        assertEquals("vi-VN", resolveVoiceLanguageTag(VoiceLanguage.VI, ResolvedLanguage.VI))
        assertEquals("en-US", resolveVoiceLanguageTag(VoiceLanguage.EN, ResolvedLanguage.EN))
        assertEquals("en-US", resolveVoiceLanguageTag(VoiceLanguage.EN, ResolvedLanguage.VI))
    }
}
