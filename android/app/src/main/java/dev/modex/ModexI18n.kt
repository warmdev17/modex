package dev.modex

import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.util.Locale

internal enum class AppLanguage(val code: String) {
    SYSTEM("system"),
    VI("vi"),
    EN("en");

    companion object {
        fun fromCode(raw: String?): AppLanguage =
            entries.firstOrNull { it.code == raw?.trim()?.lowercase(Locale.ROOT) } ?: SYSTEM
    }
}

internal enum class ResolvedLanguage { EN, VI }

internal fun resolveAppLanguage(
    preference: AppLanguage,
    systemLocale: Locale = Locale.getDefault(),
): ResolvedLanguage = when (preference) {
    AppLanguage.VI -> ResolvedLanguage.VI
    AppLanguage.EN -> ResolvedLanguage.EN
    AppLanguage.SYSTEM -> if (systemLocale.language.equals("vi", ignoreCase = true)) ResolvedLanguage.VI else ResolvedLanguage.EN
}

internal val LocalAppLanguage = compositionLocalOf { resolveAppLanguage(AppLanguage.SYSTEM) }

internal object ModexI18n {
    @Volatile
    private var preference: AppLanguage = AppLanguage.SYSTEM

    fun setPreference(next: AppLanguage) {
        preference = next
    }

    fun current(systemLocale: Locale = Locale.getDefault()): ResolvedLanguage =
        resolveAppLanguage(preference, systemLocale)
}

@Composable
internal fun tr(en: String, vi: String): String =
    if (LocalAppLanguage.current == ResolvedLanguage.VI) vi else en

internal fun trNow(
    en: String,
    vi: String,
    lang: ResolvedLanguage = ModexI18n.current(),
): String = if (lang == ResolvedLanguage.VI) vi else en

internal class AppPreferences(app: Context) {
    private val store = app.getSharedPreferences("modex-app-prefs", Context.MODE_PRIVATE)
    var language by mutableStateOf(AppLanguage.fromCode(store.getString("language", AppLanguage.SYSTEM.code)))
        private set
    var autoSuggestPreview by mutableStateOf(store.getBoolean("auto_suggest_preview", true))
        private set
    var sendOriginalMedia by mutableStateOf(store.getBoolean("send_original_media", false))
        private set

    init {
        ModexI18n.setPreference(language)
    }

    fun updateLanguage(next: AppLanguage) {
        ModexI18n.setPreference(next)
        language = next
        store.edit().putString("language", next.code).apply()
    }

    fun updateAutoSuggestPreview(enabled: Boolean) {
        autoSuggestPreview = enabled
        store.edit().putBoolean("auto_suggest_preview", enabled).apply()
    }

    fun updateSendOriginalMedia(enabled: Boolean) {
        sendOriginalMedia = enabled
        store.edit().putBoolean("send_original_media", enabled).apply()
    }
}
