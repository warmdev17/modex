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

internal enum class AgentLogMode(val code: String) {
    GROUPED("grouped"),
    DETAILED("detailed"),
    HIDDEN("hidden");

    companion object {
        fun fromCode(raw: String?): AgentLogMode =
            entries.firstOrNull { it.code == raw?.trim()?.lowercase(Locale.ROOT) } ?: DETAILED
    }
}

internal enum class DiffDisplayMode(val code: String) {
    COMPACT("compact"),
    EXPANDED("expanded"),
    HIDDEN("hidden");

    companion object {
        fun fromCode(raw: String?): DiffDisplayMode =
            entries.firstOrNull { it.code == raw?.trim()?.lowercase(Locale.ROOT) } ?: COMPACT
    }
}

internal enum class ExperienceProfile(val code: String) {
    VIBE_CODE("vibe_code"),
    DEVELOPER("developer"),
    CUSTOM("custom"),
}

internal fun deriveExperienceProfile(
    logMode: AgentLogMode,
    diffMode: DiffDisplayMode,
): ExperienceProfile = when {
    logMode == AgentLogMode.GROUPED && diffMode == DiffDisplayMode.COMPACT -> ExperienceProfile.VIBE_CODE
    logMode == AgentLogMode.DETAILED && diffMode == DiffDisplayMode.COMPACT -> ExperienceProfile.DEVELOPER
    else -> ExperienceProfile.CUSTOM
}

internal data class InitialExperienceBootstrap(
    val onboardingCompleted: Boolean,
    val logMode: AgentLogMode,
    val diffMode: DiffDisplayMode,
)

internal fun resolveInitialExperienceBootstrap(
    hasOnboardingFlag: Boolean,
    storedOnboardingCompleted: Boolean,
    hasLegacyPrefs: Boolean,
    storedLogCode: String?,
    storedDiffCode: String?,
): InitialExperienceBootstrap {
    val completed = when {
        hasOnboardingFlag -> storedOnboardingCompleted
        hasLegacyPrefs -> true
        else -> false
    }
    return InitialExperienceBootstrap(
        onboardingCompleted = completed,
        logMode = AgentLogMode.fromCode(storedLogCode),
        diffMode = DiffDisplayMode.fromCode(storedDiffCode),
    )
}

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

internal class AppPreferences(app: Context) {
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
    var accentId by mutableStateOf(accentPresetById(store.getString("accent_id", "theme").orEmpty()).id)
        private set

    private val hasOnboardingFlag = store.contains("onboarding_completed")
    private val initialBootstrap = resolveInitialExperienceBootstrap(
        hasOnboardingFlag = hasOnboardingFlag,
        storedOnboardingCompleted = store.getBoolean("onboarding_completed", false),
        hasLegacyPrefs = hasLegacyPrefs,
        storedLogCode = store.getString("agent_log_mode", null),
        storedDiffCode = store.getString("diff_display_mode", null),
    )

    var onboardingCompleted by mutableStateOf(initialBootstrap.onboardingCompleted)
        private set
    var agentLogMode by mutableStateOf(initialBootstrap.logMode)
        private set
    var diffDisplayMode by mutableStateOf(initialBootstrap.diffMode)
        private set

    var defaultAgent by mutableStateOf(
        store.getString("default_agent", "").orEmpty().trim().lowercase().takeIf { it.isNotEmpty() && validRuntimeId(it) }.orEmpty(),
    )
        private set
    var defaultModels by mutableStateOf(readDefaultModelsPref(store.getString("default_models_json", null)))
        private set

    val experienceProfile: ExperienceProfile
        get() = deriveExperienceProfile(agentLogMode, diffDisplayMode)

    init {
        ModexI18n.setPreference(language)
        if (!hasOnboardingFlag && hasLegacyPrefs) {
            store.edit().putBoolean("onboarding_completed", true).apply()
        }
    }

    fun activeThemeId(systemIsDark: Boolean): String =
        resolveActiveThemeId(themeMode, darkThemeId, lightThemeId, systemIsDark)

    fun updateLanguage(next: AppLanguage) {
        ModexI18n.setPreference(next)
        language = next
        store.edit().putString("language", next.code).apply()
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
        val resolved = accentPresetById(next).id
        accentId = resolved
        store.edit().putString("accent_id", resolved).apply()
    }

    fun updateAgentLogMode(next: AgentLogMode) {
        agentLogMode = next
        store.edit().putString("agent_log_mode", next.code).apply()
    }

    fun updateDiffDisplayMode(next: DiffDisplayMode) {
        diffDisplayMode = next
        store.edit().putString("diff_display_mode", next.code).apply()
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

    fun applyExperienceProfile(profile: ExperienceProfile, commitSync: Boolean = false) {
        val (nextLog, nextDiff) = when (profile) {
            ExperienceProfile.VIBE_CODE -> AgentLogMode.GROUPED to DiffDisplayMode.COMPACT
            ExperienceProfile.DEVELOPER -> AgentLogMode.DETAILED to DiffDisplayMode.COMPACT
            ExperienceProfile.CUSTOM -> return
        }
        agentLogMode = nextLog
        diffDisplayMode = nextDiff
        val editor = store.edit()
            .putString("agent_log_mode", nextLog.code)
            .putString("diff_display_mode", nextDiff.code)
        if (commitSync) editor.commit() else editor.apply()
    }

    fun completeOnboarding(profile: ExperienceProfile, commitSync: Boolean = false) {
        val target = if (profile == ExperienceProfile.CUSTOM) ExperienceProfile.VIBE_CODE else profile
        val (nextLog, nextDiff) = when (target) {
            ExperienceProfile.VIBE_CODE -> AgentLogMode.GROUPED to DiffDisplayMode.COMPACT
            ExperienceProfile.DEVELOPER, ExperienceProfile.CUSTOM -> AgentLogMode.DETAILED to DiffDisplayMode.COMPACT
        }
        agentLogMode = nextLog
        diffDisplayMode = nextDiff
        onboardingCompleted = true
        val editor = store.edit()
            .putString("agent_log_mode", nextLog.code)
            .putString("diff_display_mode", nextDiff.code)
            .putBoolean("onboarding_completed", true)
        if (commitSync) editor.commit() else editor.apply()
    }

    fun markOnboardingCompletedIfNeeded() {
        if (onboardingCompleted) return
        onboardingCompleted = true
        store.edit().putBoolean("onboarding_completed", true).apply()
    }

    internal fun restoreForTest(
        themeId: String,
        accentId: String,
        agentLogMode: AgentLogMode,
        diffDisplayMode: DiffDisplayMode,
        onboardingCompleted: Boolean,
        themeMode: ThemeMode = if (themeSpecById(themeId).palette.isDark) ThemeMode.DARK else ThemeMode.LIGHT,
        darkThemeId: String = if (themeSpecById(themeId).palette.isDark) themeSpecById(themeId).id else "catppuccin-mocha",
        lightThemeId: String = if (!themeSpecById(themeId).palette.isDark) themeSpecById(themeId).id else "catppuccin-latte",
        commitSync: Boolean = true,
    ) {
        val resolvedDark = darkThemeSpecById(darkThemeId).id
        val resolvedLight = lightThemeSpecById(lightThemeId).id
        val resolvedTheme = resolveActiveThemeId(themeMode, resolvedDark, resolvedLight, systemIsDark = true)
        val resolvedAccent = accentPresetById(accentId).id
        this.themeMode = themeMode
        this.darkThemeId = resolvedDark
        this.lightThemeId = resolvedLight
        this.accentId = resolvedAccent
        this.agentLogMode = agentLogMode
        this.diffDisplayMode = diffDisplayMode
        this.onboardingCompleted = onboardingCompleted
        val editor = store.edit()
            .putString("theme_mode", themeMode.code)
            .putString("dark_theme_id", resolvedDark)
            .putString("light_theme_id", resolvedLight)
            .putString("theme_id", resolvedTheme)
            .putString("accent_id", resolvedAccent)
            .putString("agent_log_mode", agentLogMode.code)
            .putString("diff_display_mode", diffDisplayMode.code)
            .putBoolean("onboarding_completed", onboardingCompleted)
        if (commitSync) editor.commit() else editor.apply()
    }
}
