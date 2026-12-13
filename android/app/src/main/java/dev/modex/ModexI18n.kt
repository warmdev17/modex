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

internal class AppPreferences(app: Context) {
    private val store = app.getSharedPreferences("modex-app-prefs", Context.MODE_PRIVATE)
    var language by mutableStateOf(AppLanguage.fromCode(store.getString("language", AppLanguage.SYSTEM.code)))
        private set
    var autoSuggestPreview by mutableStateOf(store.getBoolean("auto_suggest_preview", true))
        private set
    var sendOriginalMedia by mutableStateOf(store.getBoolean("send_original_media", false))
        private set
    var themeId by mutableStateOf(themeSpecById(store.getString("theme_id", "catppuccin-mocha").orEmpty()).id)
        private set
    var accentId by mutableStateOf(accentPresetById(store.getString("accent_id", "theme").orEmpty()).id)
        private set

    private val hasOnboardingFlag = store.contains("onboarding_completed")
    private val hasLegacyPrefs = store.contains("language") ||
        store.contains("auto_suggest_preview") ||
        store.contains("send_original_media")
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

    val experienceProfile: ExperienceProfile
        get() = deriveExperienceProfile(agentLogMode, diffDisplayMode)

    init {
        ModexI18n.setPreference(language)
        if (!hasOnboardingFlag && hasLegacyPrefs) {
            store.edit().putBoolean("onboarding_completed", true).apply()
        }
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

    fun updateThemeId(next: String) {
        val resolved = themeSpecById(next).id
        themeId = resolved
        store.edit().putString("theme_id", resolved).apply()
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
        commitSync: Boolean = true,
    ) {
        val resolvedTheme = themeSpecById(themeId).id
        val resolvedAccent = accentPresetById(accentId).id
        this.themeId = resolvedTheme
        this.accentId = resolvedAccent
        this.agentLogMode = agentLogMode
        this.diffDisplayMode = diffDisplayMode
        this.onboardingCompleted = onboardingCompleted
        val editor = store.edit()
            .putString("theme_id", resolvedTheme)
            .putString("accent_id", resolvedAccent)
            .putString("agent_log_mode", agentLogMode.code)
            .putString("diff_display_mode", diffDisplayMode.code)
            .putBoolean("onboarding_completed", onboardingCompleted)
        if (commitSync) editor.commit() else editor.apply()
    }
}
