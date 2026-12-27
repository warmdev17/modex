package dev.modex

import android.annotation.SuppressLint
import android.content.Context
import androidx.compose.runtime.Composable
import androidx.compose.runtime.compositionLocalOf
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.io.File
import java.util.Locale
import org.json.JSONArray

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

internal val LocalVoiceLanguage = compositionLocalOf { VoiceLanguage.AUTO }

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

internal data class InitialThemePrefs(
    val mode: ThemeMode,
    val darkThemeId: String,
    val lightThemeId: String,
)

internal fun resolveInitialThemePrefs(
    hasThemeMode: Boolean,
    storedModeCode: String?,
    storedLegacyThemeId: String?,
    storedDarkId: String?,
    storedLightId: String?,
    hasLegacyPrefs: Boolean,
): InitialThemePrefs = when {
    hasThemeMode -> InitialThemePrefs(
        mode = ThemeMode.fromCode(storedModeCode, ThemeMode.DARK),
        darkThemeId = darkThemeSpecById(storedDarkId.orEmpty()).id,
        lightThemeId = lightThemeSpecById(storedLightId.orEmpty()).id,
    )
    !storedLegacyThemeId.isNullOrBlank() -> {
        val legacy = themeSpecById(storedLegacyThemeId)
        if (legacy.palette.isDark) {
            InitialThemePrefs(ThemeMode.DARK, legacy.id, "catppuccin-latte")
        } else {
            InitialThemePrefs(ThemeMode.LIGHT, "catppuccin-mocha", legacy.id)
        }
    }
    hasLegacyPrefs -> InitialThemePrefs(ThemeMode.DARK, "catppuccin-mocha", "catppuccin-latte")
    else -> InitialThemePrefs(ThemeMode.SYSTEM, "catppuccin-mocha", "catppuccin-latte")
}

internal const val UI_STYLE_GLASSY = "glassy"
internal const val UI_STYLE_BASIC = "basic"
internal const val BACKDROP_INTENSITY_OFF = "off"
internal const val BACKDROP_INTENSITY_SUBTLE = "subtle"
internal const val BACKDROP_INTENSITY_VIVID = "vivid"
internal const val MAX_USER_GOALS = 12
internal const val MAX_USER_GOAL_CHARS = 64

internal fun normalizeUiStyle(raw: String?): String =
    if (raw?.trim()?.lowercase(Locale.ROOT) == UI_STYLE_BASIC) UI_STYLE_BASIC else UI_STYLE_GLASSY

internal fun uiStyleToEnum(raw: String?): ModexUiStyle =
    if (normalizeUiStyle(raw) == UI_STYLE_BASIC) ModexUiStyle.BASIC else ModexUiStyle.GLASSY

internal fun normalizeBackdropIntensity(raw: String?): String = when (raw?.trim()?.lowercase(Locale.ROOT)) {
    BACKDROP_INTENSITY_OFF -> BACKDROP_INTENSITY_OFF
    BACKDROP_INTENSITY_SUBTLE -> BACKDROP_INTENSITY_SUBTLE
    BACKDROP_INTENSITY_VIVID -> BACKDROP_INTENSITY_VIVID
    else -> BACKDROP_INTENSITY_VIVID
}

internal fun backdropIntensityToEnum(raw: String?): ModexBackdropIntensity = when (normalizeBackdropIntensity(raw)) {
    BACKDROP_INTENSITY_OFF -> ModexBackdropIntensity.OFF
    BACKDROP_INTENSITY_SUBTLE -> ModexBackdropIntensity.SUBTLE
    else -> ModexBackdropIntensity.VIVID
}

internal fun truncateCodePoints(value: String, maxCodePoints: Int): String {
    if (maxCodePoints <= 0 || value.isEmpty()) return ""
    val count = value.codePointCount(0, value.length)
    if (count <= maxCodePoints) return value
    return value.substring(0, value.offsetByCodePoints(0, maxCodePoints))
}

internal fun normalizeUserGoal(raw: String): String =
    truncateCodePoints(raw.trim().replace(Regex("[\\r\\n\\t]+"), " "), MAX_USER_GOAL_CHARS).trim()

internal fun sanitizeUserGoals(raw: Collection<String>): List<String> =
    raw.asSequence()
        .map(::normalizeUserGoal)
        .filter { it.isNotEmpty() }
        .distinct()
        .take(MAX_USER_GOALS)
        .toList()

internal fun encodeUserGoalsJson(goals: List<String>): String =
    JSONArray(sanitizeUserGoals(goals)).toString()

internal fun decodeUserGoalsJson(raw: String?): List<String> {
    if (raw.isNullOrBlank()) return emptyList()
    return runCatching {
        val arr = JSONArray(raw)
        buildList {
            for (i in 0 until arr.length()) {
                val item = arr.optString(i, "")
                if (item.isNotBlank()) add(item)
            }
        }
    }.map(::sanitizeUserGoals).getOrDefault(emptyList())
}

internal fun shouldPersistInitialOnboardingPending(
    hasOnboardingKey: Boolean,
    hasExistingPrefs: Boolean,
    hasExistingHosts: Boolean,
): Boolean = !hasOnboardingKey && !hasExistingPrefs && !hasExistingHosts

internal fun resolveInitialOnboardingCompleted(
    hasOnboardingKey: Boolean,
    storedValue: Boolean,
    hasExistingPrefs: Boolean,
    hasExistingHosts: Boolean,
): Boolean = if (hasOnboardingKey) storedValue else (hasExistingPrefs || hasExistingHosts)

internal class AppPreferences(app: Context) {
    private val modexApp = app.applicationContext as? ModexApplication
    private val store = app.getSharedPreferences("modex-app-prefs", Context.MODE_PRIVATE)
    var language by mutableStateOf(AppLanguage.fromCode(store.getString("language", AppLanguage.SYSTEM.code)))
        private set
    var voiceLanguage by mutableStateOf(VoiceLanguage.fromCode(store.getString("voice_language", VoiceLanguage.AUTO.code)))
        private set
    var autoSuggestPreview by mutableStateOf(store.getBoolean("auto_suggest_preview", true))
        private set
    var sendOriginalMedia by mutableStateOf(store.getBoolean("send_original_media", false))
        private set
    var backgroundIdleSleep by mutableStateOf(store.getBoolean("background_idle_sleep", true))
        private set
    var showHeaderUsage by mutableStateOf(store.getBoolean("show_header_usage", false))
        private set
    var autoExpandTurnActivity by mutableStateOf(store.getBoolean("auto_expand_turn_activity", false))
        private set
    var uiStyle by mutableStateOf(normalizeUiStyle(store.getString("ui_style", UI_STYLE_GLASSY)))
        private set
    var enhancedEffects by mutableStateOf(store.getBoolean("enhanced_effects", true))
        private set
    var backdropIntensity by mutableStateOf(
        normalizeBackdropIntensity(store.getString("backdrop_intensity", BACKDROP_INTENSITY_VIVID)),
    )
        private set

    private val hasExistingAppPrefs = store.all.keys.any { it != "onboarding_completed" }
    private val hasExistingHosts = runCatching {
        val dir = app.noBackupFilesDir
        File(dir, "connections.enc").exists() ||
            File(dir, "host.enc").exists() ||
            File(dir, "cloud_account.enc").exists()
    }.getOrDefault(false)
    private val hasOnboardingKey = store.contains("onboarding_completed")
    var onboardingCompleted by mutableStateOf(
        resolveInitialOnboardingCompleted(
            hasOnboardingKey = hasOnboardingKey,
            storedValue = store.getBoolean("onboarding_completed", false),
            hasExistingPrefs = hasExistingAppPrefs,
            hasExistingHosts = hasExistingHosts,
        ),
    )
        private set
    var userGoals by mutableStateOf(decodeUserGoalsJson(store.getString("user_goals_json", null)))
        private set

    private val hasLegacyPrefs = store.contains("language") ||
        store.contains("auto_suggest_preview") ||
        store.contains("send_original_media") ||
        store.contains("theme_id") ||
        store.contains("accent_id")
    private val initialThemePrefs = resolveInitialThemePrefs(
        hasThemeMode = store.contains("theme_mode"),
        storedModeCode = store.getString("theme_mode", null),
        storedLegacyThemeId = store.getString("theme_id", null),
        storedDarkId = store.getString("dark_theme_id", null),
        storedLightId = store.getString("light_theme_id", null),
        hasLegacyPrefs = hasLegacyPrefs,
    )

    var themeMode by mutableStateOf(initialThemePrefs.mode)
        private set
    var darkThemeId by mutableStateOf(initialThemePrefs.darkThemeId)
        private set
    var lightThemeId by mutableStateOf(initialThemePrefs.lightThemeId)
        private set
    val themeId: String
        get() = when (themeMode) {
            ThemeMode.DARK -> darkThemeId
            ThemeMode.LIGHT -> lightThemeId
            ThemeMode.SYSTEM -> darkThemeId
        }
    var accentId by mutableStateOf(normalizeAccentId(store.getString("accent_id", "theme")))
        private set

    var defaultAgent by mutableStateOf(
        store.getString("default_agent", "").orEmpty().trim().lowercase().takeIf { it.isNotEmpty() && validRuntimeId(it) }.orEmpty(),
    )
        private set
    var defaultModels by mutableStateOf(readDefaultModelsPref(store.getString("default_models_json", null)))
        private set

    init {
        ModexI18n.setPreference(language)
        if (shouldPersistInitialOnboardingPending(hasOnboardingKey, hasExistingAppPrefs, hasExistingHosts)) {
            store.edit().putBoolean("onboarding_completed", false).apply()
        }
    }

    fun activeThemeId(systemIsDark: Boolean): String =
        resolveActiveThemeId(themeMode, darkThemeId, lightThemeId, systemIsDark)

    fun updateLanguage(next: AppLanguage) {
        ModexI18n.setPreference(next)
        language = next
        store.edit().putString("language", next.code).apply()
        modexApp?.refreshConnectionNotification()
    }

    fun updateVoiceLanguage(next: VoiceLanguage) {
        voiceLanguage = next
        store.edit().putString("voice_language", next.code).apply()
    }

    fun updateAutoSuggestPreview(enabled: Boolean) {
        autoSuggestPreview = enabled
        store.edit().putBoolean("auto_suggest_preview", enabled).apply()
    }

    fun updateSendOriginalMedia(enabled: Boolean) {
        sendOriginalMedia = enabled
        store.edit().putBoolean("send_original_media", enabled).apply()
    }

    fun updateBackgroundIdleSleep(enabled: Boolean) {
        backgroundIdleSleep = enabled
        store.edit().putBoolean("background_idle_sleep", enabled).apply()
    }

    fun updateShowHeaderUsage(enabled: Boolean) {
        showHeaderUsage = enabled
        store.edit().putBoolean("show_header_usage", enabled).apply()
    }

    fun updateAutoExpandTurnActivity(enabled: Boolean) {
        autoExpandTurnActivity = enabled
        store.edit().putBoolean("auto_expand_turn_activity", enabled).apply()
    }

    fun updateUiStyle(next: String) {
        val resolved = normalizeUiStyle(next)
        uiStyle = resolved
        store.edit().putString("ui_style", resolved).apply()
    }

    fun updateEnhancedEffects(enabled: Boolean) {
        enhancedEffects = enabled
        store.edit().putBoolean("enhanced_effects", enabled).apply()
    }

    fun updateBackdropIntensity(next: String) {
        val resolved = normalizeBackdropIntensity(next)
        backdropIntensity = resolved
        store.edit().putString("backdrop_intensity", resolved).apply()
    }

    fun updateOnboardingCompleted(completed: Boolean) {
        onboardingCompleted = completed
        store.edit().putBoolean("onboarding_completed", completed).apply()
    }

    fun updateUserGoals(next: List<String>) {
        val clean = sanitizeUserGoals(next)
        userGoals = clean
        store.edit().putString("user_goals_json", encodeUserGoalsJson(clean)).apply()
    }

    fun updateThemeMode(next: ThemeMode) {
        themeMode = next
        store.edit()
            .putString("theme_mode", next.code)
            .putString("theme_id", when (next) {
                ThemeMode.DARK -> darkThemeId
                ThemeMode.LIGHT -> lightThemeId
                ThemeMode.SYSTEM -> darkThemeId
            })
            .apply()
    }

    fun updateDarkThemeId(next: String) {
        val resolved = darkThemeSpecById(next).id
        darkThemeId = resolved
        val editor = store.edit().putString("dark_theme_id", resolved)
        if (themeMode == ThemeMode.DARK) editor.putString("theme_id", resolved)
        editor.apply()
    }

    fun updateLightThemeId(next: String) {
        val resolved = lightThemeSpecById(next).id
        lightThemeId = resolved
        val editor = store.edit().putString("light_theme_id", resolved)
        if (themeMode == ThemeMode.LIGHT) editor.putString("theme_id", resolved)
        editor.apply()
    }

    fun updateThemeId(next: String) {
        val spec = themeSpecById(next)
        if (spec.palette.isDark) {
            updateDarkThemeId(spec.id)
            if (themeMode != ThemeMode.SYSTEM) updateThemeMode(ThemeMode.DARK)
        } else {
            updateLightThemeId(spec.id)
            if (themeMode != ThemeMode.SYSTEM) updateThemeMode(ThemeMode.LIGHT)
        }
    }

    fun updateAccentId(next: String) {
        val resolved = normalizeAccentId(next)
        accentId = resolved
        store.edit().putString("accent_id", resolved).apply()
        modexApp?.refreshConnectionNotification()
    }

    fun defaultModelFor(agent: String): ModelChoice? =
        defaultModels[agent.trim().lowercase()]

    fun updateDefaultAgent(agent: String) {
        val clean = agent.trim().lowercase().takeIf { it.isNotEmpty() && validRuntimeId(it) }.orEmpty()
        defaultAgent = clean
        store.edit().putString("default_agent", clean).apply()
    }

    fun setDefaultModel(agent: String, choice: ModelChoice) {
        val cleanAgent = agent.trim().lowercase()
        val cleanModel = choice.model.trim()
        val cleanEffort = choice.effort.trim()
        if (!validRuntimeId(cleanAgent) || cleanModel.isBlank() || !validModelId(cleanModel) || !validEffort(cleanEffort)) return
        val next = defaultModels + (cleanAgent to ModelChoice(cleanModel, cleanEffort))
        defaultModels = next
        store.edit().putString("default_models_json", modelChoicesJson(next).toString()).apply()
    }

    fun clearDefaultModel(agent: String) {
        val cleanAgent = agent.trim().lowercase()
        if (cleanAgent !in defaultModels) return
        val next = defaultModels - cleanAgent
        defaultModels = next
        store.edit().putString("default_models_json", modelChoicesJson(next).toString()).apply()
    }

    @SuppressLint("ApplySharedPref") // Test-only helper: callers explicitly request synchronous flush before exit/relaunch.
    internal fun restoreForTest(
        themeId: String,
        accentId: String,
        showHeaderUsage: Boolean = false,
        themeMode: ThemeMode = if (themeSpecById(themeId).palette.isDark) ThemeMode.DARK else ThemeMode.LIGHT,
        darkThemeId: String = if (themeSpecById(themeId).palette.isDark) themeSpecById(themeId).id else "catppuccin-mocha",
        lightThemeId: String = if (!themeSpecById(themeId).palette.isDark) themeSpecById(themeId).id else "catppuccin-latte",
        commitSync: Boolean = true,
        onboardingCompleted: Boolean? = null,
    ) {
        val resolvedDark = darkThemeSpecById(darkThemeId).id
        val resolvedLight = lightThemeSpecById(lightThemeId).id
        val resolvedTheme = resolveActiveThemeId(themeMode, resolvedDark, resolvedLight, systemIsDark = true)
        val resolvedAccent = normalizeAccentId(accentId)
        this.themeMode = themeMode
        this.darkThemeId = resolvedDark
        this.lightThemeId = resolvedLight
        this.accentId = resolvedAccent
        this.showHeaderUsage = showHeaderUsage
        val editor = store.edit()
            .putString("theme_mode", themeMode.code)
            .putString("dark_theme_id", resolvedDark)
            .putString("light_theme_id", resolvedLight)
            .putString("theme_id", resolvedTheme)
            .putString("accent_id", resolvedAccent)
            .putBoolean("show_header_usage", showHeaderUsage)
        if (onboardingCompleted != null) {
            this.onboardingCompleted = onboardingCompleted
            editor.putBoolean("onboarding_completed", onboardingCompleted)
        }
        if (commitSync) editor.commit() else editor.apply()
    }
}
