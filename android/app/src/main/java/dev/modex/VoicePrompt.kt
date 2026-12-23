package dev.modex

import android.content.Intent
import android.speech.RecognizerIntent
import java.util.Locale

internal enum class VoiceLanguage(val code: String) {
    AUTO("auto"),
    VI("vi-VN"),
    EN("en-US");

    fun next(): VoiceLanguage = when (this) {
        AUTO -> VI
        VI -> EN
        EN -> AUTO
    }

    fun displayLabel(appLang: ResolvedLanguage): String = when (this) {
        AUTO -> trNow("Auto (follow app / device)", "Tự động (theo app / máy)", appLang)
        VI -> "Tiếng Việt (vi-VN)"
        EN -> "English (en-US)"
    }

    fun shortLabel(appLang: ResolvedLanguage): String = when (this) {
        AUTO -> trNow("Auto", "Tự động", appLang)
        VI -> "VI"
        EN -> "EN"
    }

    companion object {
        fun fromCode(raw: String?): VoiceLanguage {
            val cleaned = raw?.trim()?.lowercase(Locale.ROOT).orEmpty()
            return entries.firstOrNull { it.code.lowercase(Locale.ROOT) == cleaned } ?: AUTO
        }
    }
}

internal fun resolveVoiceLanguageTag(
    voiceLanguage: VoiceLanguage,
    appLang: ResolvedLanguage,
): String? = when (voiceLanguage) {
    VoiceLanguage.VI -> "vi-VN"
    VoiceLanguage.EN -> "en-US"
    VoiceLanguage.AUTO -> if (appLang == ResolvedLanguage.VI) "vi-VN" else null
}

internal fun appendVoiceTranscript(current: String, spoken: String): String {
    val cleanSpoken = spoken.trim()
    if (cleanSpoken.isEmpty()) return current
    if (current.isBlank()) return cleanSpoken
    return if (current.last().isWhitespace()) current + cleanSpoken else "$current $cleanSpoken"
}

internal fun buildVoiceRecognizerIntent(
    promptText: String,
    voiceLanguage: VoiceLanguage,
    appLang: ResolvedLanguage,
): Intent = Intent(RecognizerIntent.ACTION_RECOGNIZE_SPEECH).apply {
    putExtra(RecognizerIntent.EXTRA_LANGUAGE_MODEL, RecognizerIntent.LANGUAGE_MODEL_FREE_FORM)
    putExtra(RecognizerIntent.EXTRA_PROMPT, promptText)
    putExtra(RecognizerIntent.EXTRA_MAX_RESULTS, 1)
    resolveVoiceLanguageTag(voiceLanguage, appLang)?.let { tag ->
        putExtra(RecognizerIntent.EXTRA_LANGUAGE, tag)
    }
}
