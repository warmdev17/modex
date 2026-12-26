package dev.modex

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class GlassyPressAndContrastTest {
    private fun rgbDistance(a: Color, b: Color): Float =
        abs(a.red - b.red) + abs(a.green - b.green) + abs(a.blue - b.blue)

    @Test
    fun pressedContainerColorShiftsVisiblyAndNeverClampsTranslucentAlphaDown() {
        assertEquals(19, MODEX_THEMES.size)
        assertEquals(12, MODEX_THEMES.count { it.palette.isDark })
        assertEquals(7, MODEX_THEMES.count { !it.palette.isDark })

        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            val p = spec.palette
            for ((role, resting) in listOf(
                "base" to p.base,
                "mantle" to p.mantle,
                "surface" to p.surface,
                "accent" to p.accent,
            )) {
                val pressed = pressedContainerColor(resting, p)
                val dist = rgbDistance(pressed, resting)
                if (dist < 0.12f) {
                    failures += "${spec.id} $role weak press shift dist=%.3f".format(dist)
                }
                if (role != "accent") {
                    val textContrast = contrastRatio(p.text, pressed)
                    if (textContrast < 4.5f) {
                        failures += "${spec.id} $role text contrast on pressed=%.2f".format(textContrast)
                    }
                }
            }
            for (alpha in listOf(0.30f, 0.50f, 0.72f, 0.80f)) {
                val translucent = p.surface.copy(alpha = alpha)
                val pressed = pressedContainerColor(translucent, p)
                if (pressed.alpha < alpha) {
                    failures += "${spec.id} translucent alpha=$alpha clamped down to ${pressed.alpha}"
                }
                if (pressed.alpha > 0.96f) {
                    failures += "${spec.id} translucent alpha=$alpha exceeded 0.96 -> ${pressed.alpha}"
                }
                val dist = rgbDistance(pressed.copy(alpha = 1f), translucent.copy(alpha = 1f))
                if (dist < 0.10f) {
                    failures += "${spec.id} translucent alpha=$alpha weak rgb shift dist=%.3f".format(dist)
                }
            }
        }
        assertTrue("pressedContainerColor failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun inAppNotificationBannerPassesContrastAcrossAll19Themes() {
        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            val p = spec.palette
            val expectedBase = if (p.isDark) p.mantle else p.base
            val bannerBase = inAppBannerBaseSurfaceColor(p)
            assertEquals("${spec.id} banner base", expectedBase, bannerBase)

            for ((statusName, statusColor) in listOf(
                "warning" to p.warning,
                "danger" to p.danger,
                "success" to p.success,
            )) {
                val border = inAppBannerBorderColor(statusColor, p)
                if (border.alpha != 1f) {
                    failures += "${spec.id} $statusName border not opaque alpha=${border.alpha}"
                }
                for ((bgName, bg) in listOf("banner" to bannerBase, "base" to p.base, "mantle" to p.mantle)) {
                    val ratio = contrastRatio(border, bg)
                    if (ratio < 3.0f) {
                        failures += "${spec.id} $statusName border vs $bgName=%.2f".format(ratio)
                    }
                }
            }

            // Basic opaque banner surface.
            val basicText = contrastRatio(p.text, bannerBase)
            val basicSubtext = contrastRatio(p.subtext, bannerBase)
            if (basicText < 4.5f) failures += "${spec.id} basic text=%.2f".format(basicText)
            if (basicSubtext < 4.5f) failures += "${spec.id} basic subtext=%.2f".format(basicSubtext)

            // Glassy strong banner composited over base, mantle, and crust (both enhanced modes).
            for (enhanced in listOf(true, false)) {
                val glassBg = modexGlassSurfaceColor(bannerBase, p, ModexUiStyle.GLASSY, strong = true, enhancedEffects = enhanced)
                for ((underName, under) in listOf("base" to p.base, "mantle" to p.mantle, "crust" to p.crust)) {
                    val effective = glassBg.compositeOver(under)
                    val textRatio = contrastRatio(p.text, effective)
                    val subRatio = contrastRatio(p.subtext, effective)
                    if (textRatio < 4.5f) {
                        failures += "${spec.id} glassy(enh=$enhanced) over $underName text=%.2f".format(textRatio)
                    }
                    if (subRatio < 4.5f) {
                        failures += "${spec.id} glassy(enh=$enhanced) over $underName subtext=%.2f".format(subRatio)
                    }
                }
            }
        }
        assertTrue("InAppNotificationBanner contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun appPreferencesOnboardingUpgradeUiStyleAndUserGoalsBehavePerContract() {
        // Fresh empty install shows onboarding.
        assertFalse(
            resolveInitialOnboardingCompleted(
                hasOnboardingKey = false,
                storedValue = false,
                hasExistingPrefs = false,
                hasExistingHosts = false,
            ),
        )
        // Upgrade with saved prefs or saved hosts skips onboarding.
        assertTrue(
            resolveInitialOnboardingCompleted(
                hasOnboardingKey = false,
                storedValue = false,
                hasExistingPrefs = true,
                hasExistingHosts = false,
            ),
        )
        assertTrue(
            resolveInitialOnboardingCompleted(
                hasOnboardingKey = false,
                storedValue = false,
                hasExistingPrefs = false,
                hasExistingHosts = true,
            ),
        )
        // Explicit stored flag wins.
        assertFalse(
            resolveInitialOnboardingCompleted(
                hasOnboardingKey = true,
                storedValue = false,
                hasExistingPrefs = true,
                hasExistingHosts = true,
            ),
        )
        assertTrue(
            resolveInitialOnboardingCompleted(
                hasOnboardingKey = true,
                storedValue = true,
                hasExistingPrefs = false,
                hasExistingHosts = false,
            ),
        )

        assertEquals(UI_STYLE_GLASSY, normalizeUiStyle(null))
        assertEquals(UI_STYLE_GLASSY, normalizeUiStyle("unknown"))
        assertEquals(UI_STYLE_BASIC, normalizeUiStyle(" BASIC "))
        assertEquals(ModexUiStyle.GLASSY, uiStyleToEnum("glassy"))
        assertEquals(ModexUiStyle.BASIC, uiStyleToEnum("basic"))

        val rawGoals = (1..15).map { idx ->
            if (idx == 1) "  Ship\nfeature\t$idx  "
            else if (idx == 2) "x".repeat(80)
            else if (idx == 3) "   "
            else if (idx == 4) "Ship feature 1" // duplicate
            else "Goal $idx"
        }
        val sanitized = sanitizeUserGoals(rawGoals)
        assertEquals(12, sanitized.size)
        assertEquals("Ship feature 1", sanitized[0])
        assertEquals(64, sanitized[1].length)
        assertTrue(sanitized.all { it.isNotBlank() && it.length <= 64 && !it.contains('\n') })

        val roundTrip = decodeUserGoalsJson(encodeUserGoalsJson(sanitized))
        assertEquals(sanitized, roundTrip)
        assertEquals(emptyList<String>(), decodeUserGoalsJson("{not json"))
    }

    @Test
    fun modexUiStyleAndGlassHelpersReflectGlassyVsBasicAndEnhancedEffects() {
        val p = CatppuccinMochaPalette
        assertEquals(p.mantle, modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.BASIC))
        val glassy = modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = false, enhancedEffects = true)
        val glassyReduced = modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = false, enhancedEffects = false)
        assertTrue(glassy.alpha < 1f)
        assertTrue(glassyReduced.alpha > glassy.alpha)
        assertEquals(0.5.dp, modexGlassBorder(p, ModexUiStyle.BASIC).width)
        assertEquals(0.75.dp, modexGlassBorder(p, ModexUiStyle.GLASSY).width)
    }

    @Test
    fun scrollToLatestVisibilityUsesHysteresisAndGuards() {
        val showPx = 360
        val hidePx = 72
        // Hidden at bottom
        assertFalse(
            computeScrollToLatestVisible(
                currentlyVisible = false,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = false,
                firstVisibleItemIndex = 0,
                firstVisibleItemScrollOffset = 0,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        // Inside deadband (between 24dp and 120dp) stays hidden when previously hidden
        assertFalse(
            computeScrollToLatestVisible(
                currentlyVisible = false,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = false,
                firstVisibleItemIndex = 0,
                firstVisibleItemScrollOffset = 200,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        // Crossing above 120dp shows pill
        assertTrue(
            computeScrollToLatestVisible(
                currentlyVisible = false,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = false,
                firstVisibleItemIndex = 0,
                firstVisibleItemScrollOffset = showPx + 1,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        // Inside deadband stays visible when previously visible (hysteresis)
        assertTrue(
            computeScrollToLatestVisible(
                currentlyVisible = true,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = false,
                firstVisibleItemIndex = 0,
                firstVisibleItemScrollOffset = hidePx + 1,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        // Dropping to/below 24dp hides pill
        assertFalse(
            computeScrollToLatestVisible(
                currentlyVisible = true,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = false,
                firstVisibleItemIndex = 0,
                firstVisibleItemScrollOffset = hidePx,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        // First visible item index > 0 always shows
        assertTrue(
            computeScrollToLatestVisible(
                currentlyVisible = false,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = false,
                firstVisibleItemIndex = 1,
                firstVisibleItemScrollOffset = 0,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        // Prompt jump shows even at index 0 unless loading/auto-scrolling
        assertTrue(
            computeScrollToLatestVisible(
                currentlyVisible = false,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = true,
                openAtLatest = true,
                firstVisibleItemIndex = 0,
                firstVisibleItemScrollOffset = 0,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        assertFalse(
            computeScrollToLatestVisible(
                currentlyVisible = true,
                historyLoading = true,
                autoScrolling = false,
                promptJumpActive = true,
                openAtLatest = false,
                firstVisibleItemIndex = 2,
                firstVisibleItemScrollOffset = 400,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        assertFalse(
            computeScrollToLatestVisible(
                currentlyVisible = true,
                historyLoading = false,
                autoScrolling = true,
                promptJumpActive = true,
                openAtLatest = false,
                firstVisibleItemIndex = 2,
                firstVisibleItemScrollOffset = 400,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
        assertFalse(
            computeScrollToLatestVisible(
                currentlyVisible = true,
                historyLoading = false,
                autoScrolling = false,
                promptJumpActive = false,
                openAtLatest = true,
                firstVisibleItemIndex = 1,
                firstVisibleItemScrollOffset = 500,
                showThresholdPx = showPx,
                hideThresholdPx = hidePx,
            ),
        )
    }

    @Test
    fun onboardingGoalsStepsAgentsAndStartersBehaveCleanly() {
        assertEquals(0, stepOnboarding(0, -1))
        assertEquals(1, stepOnboarding(0, 1))
        assertEquals(2, stepOnboarding(1, 1))
        assertEquals(2, stepOnboarding(2, 1))

        val codingPreset = ONBOARDING_GOAL_PRESETS.first { it.key == OnboardingGoalKey.CODING }
        val opsPreset = ONBOARDING_GOAL_PRESETS.first { it.key == OnboardingGoalKey.OPS }

        // Toggle on EN, verify toggling off from VI matches alias without duplicating.
        val addedEn = toggleOnboardingGoal(emptyList(), codingPreset, ResolvedLanguage.EN)
        assertEquals(listOf(codingPreset.labelEn), addedEn)
        assertEquals(setOf(OnboardingGoalKey.CODING), selectedOnboardingGoalKeys(addedEn))
        assertEquals(emptyList<String>(), toggleOnboardingGoal(addedEn, codingPreset, ResolvedLanguage.VI))

        // Custom goals deduplicate case-insensitively, strip whitespace/newlines, trim to 64 chars, cap at 12.
        var goals = addCustomOnboardingGoal(emptyList(), "  Deploy\nAndroid  ")
        assertEquals(listOf("Deploy Android"), goals)
        assertEquals(goals, addCustomOnboardingGoal(goals, "deploy android"))
        goals = addCustomOnboardingGoal(goals, "   ")
        assertEquals(1, goals.size)
        val longGoal = "z".repeat(80)
        goals = addCustomOnboardingGoal(goals, longGoal)
        assertEquals(64, goals.last().length)
        repeat(15) { i -> goals = addCustomOnboardingGoal(goals, "Extra goal $i") }
        assertEquals(MAX_USER_GOALS, goals.size)
        // Preset toggle cannot exceed cap.
        assertEquals(MAX_USER_GOALS, toggleOnboardingGoal(goals, opsPreset, ResolvedLanguage.EN).size)

        // Agent & starter ordering respond to selected goals.
        val reviewHints = orderedOnboardingAgentHints(setOf(OnboardingGoalKey.REVIEW))
        assertTrue(OnboardingGoalKey.REVIEW in reviewHints.first().goals)
        val opsStarters = orderedOnboardingStarters(setOf(OnboardingGoalKey.OPS))
        assertEquals(3, opsStarters.size)
        assertEquals("ops", opsStarters.first().id)
        val reviewStarters = orderedOnboardingStarters(setOf(OnboardingGoalKey.REVIEW))
        assertEquals("review", reviewStarters.first().id)
    }

    @Test
    fun freshInstallPersistsOnboardingPendingAcrossLivePreviewMutation() {
        // Fresh install must explicitly write onboarding_completed = false on init.
        assertTrue(
            shouldPersistInitialOnboardingPending(
                hasOnboardingKey = false,
                hasExistingPrefs = false,
                hasExistingHosts = false,
            ),
        )
        // Legacy upgrades and already-persisted states must not overwrite the flag.
        assertFalse(
            shouldPersistInitialOnboardingPending(
                hasOnboardingKey = false,
                hasExistingPrefs = true,
                hasExistingHosts = false,
            ),
        )
        assertFalse(
            shouldPersistInitialOnboardingPending(
                hasOnboardingKey = false,
                hasExistingPrefs = false,
                hasExistingHosts = true,
            ),
        )
        assertFalse(
            shouldPersistInitialOnboardingPending(
                hasOnboardingKey = true,
                hasExistingPrefs = false,
                hasExistingHosts = false,
            ),
        )
        // After Step 2 live preview persists ui_style/theme_mode and OS kills app,
        // the explicit stored onboarding_completed = false keeps onboarding active.
        assertFalse(
            resolveInitialOnboardingCompleted(
                hasOnboardingKey = true,
                storedValue = false,
                hasExistingPrefs = true,
                hasExistingHosts = false,
            ),
        )
    }

    @Test
    fun userGoalTruncationUsesCodePointsWithoutSplittingSurrogatePairs() {
        fun hasLoneSurrogate(s: String): Boolean {
            var i = 0
            while (i < s.length) {
                val ch = s[i]
                if (Character.isHighSurrogate(ch)) {
                    if (i + 1 >= s.length || !Character.isLowSurrogate(s[i + 1])) return true
                    i += 2
                } else if (Character.isLowSurrogate(ch)) {
                    return true
                } else {
                    i += 1
                }
            }
            return false
        }

        val boundaryExact = "a".repeat(63) + "🚀"
        assertEquals(65, boundaryExact.length)
        assertEquals(64, boundaryExact.codePointCount(0, boundaryExact.length))
        assertEquals(boundaryExact, truncateCodePoints(boundaryExact, MAX_USER_GOAL_CHARS))
        assertFalse(hasLoneSurrogate(truncateCodePoints(boundaryExact, MAX_USER_GOAL_CHARS)))

        val boundaryOver = boundaryExact + "!"
        assertEquals(boundaryExact, truncateCodePoints(boundaryOver, MAX_USER_GOAL_CHARS))
        assertFalse(hasLoneSurrogate(truncateCodePoints(boundaryOver, MAX_USER_GOAL_CHARS)))

        val cutBeforeEmoji = "a".repeat(64) + "🚀"
        val cutResult = truncateCodePoints(cutBeforeEmoji, MAX_USER_GOAL_CHARS)
        assertEquals("a".repeat(64), cutResult)
        assertFalse(hasLoneSurrogate(cutResult))

        val allEmoji = "🚀".repeat(70)
        val emojiSanitized = sanitizeUserGoals(listOf(allEmoji))
        assertEquals(1, emojiSanitized.size)
        assertEquals(64, emojiSanitized[0].codePointCount(0, emojiSanitized[0].length))
        assertFalse(hasLoneSurrogate(emojiSanitized[0]))

        val customEmoji = addCustomOnboardingGoal(emptyList(), boundaryOver)
        assertEquals(listOf(boundaryExact), customEmoji)
        assertFalse(hasLoneSurrogate(customEmoji[0]))
    }
}
