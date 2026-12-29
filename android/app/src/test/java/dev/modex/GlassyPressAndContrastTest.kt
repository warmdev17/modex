package dev.modex

import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.graphics.compositeOver
import androidx.compose.ui.graphics.lerp
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.unit.dp
import kotlin.math.abs
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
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
        assertEquals(0.72f, modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = true, enhancedEffects = true).alpha, 0.004f)
        assertEquals(0.56f, modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = false, enhancedEffects = true).alpha, 0.004f)
        assertEquals(0.82f, modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = true, enhancedEffects = false).alpha, 0.004f)
        assertEquals(0.72f, modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = false, enhancedEffects = false).alpha, 0.004f)
        val light = MODEX_THEMES.first { !it.palette.isDark }.palette
        assertEquals(0.78f, modexGlassSurfaceColor(light.mantle, light, ModexUiStyle.GLASSY, strong = true, enhancedEffects = true).alpha, 0.004f)
        assertEquals(0.66f, modexGlassSurfaceColor(light.mantle, light, ModexUiStyle.GLASSY, strong = false, enhancedEffects = true).alpha, 0.004f)
        assertEquals(0.86f, modexGlassSurfaceColor(light.mantle, light, ModexUiStyle.GLASSY, strong = true, enhancedEffects = false).alpha, 0.004f)
        assertEquals(0.78f, modexGlassSurfaceColor(light.mantle, light, ModexUiStyle.GLASSY, strong = false, enhancedEffects = false).alpha, 0.004f)
        assertTrue(modexGlassSurfaceColor(light.mantle, light, ModexUiStyle.GLASSY, strong = false, enhancedEffects = false).alpha >
            modexGlassSurfaceColor(light.mantle, light, ModexUiStyle.GLASSY, strong = false, enhancedEffects = true).alpha)
    }

    @Test
    fun glassFillsMaintainContrastOverAmbientBackdropPeakAcrossAll19ThemesAnd9Accents() {
        var minTextStrong = Float.MAX_VALUE
        var minSubtextStrong = Float.MAX_VALUE
        var minTextSoft = Float.MAX_VALUE
        var minSubtextSoft = Float.MAX_VALUE
        var minTextBackdrop = Float.MAX_VALUE
        var minSubtextBackdrop = Float.MAX_VALUE
        var worstTextSoft = ""
        var worstSubtextSoft = ""
        var worstSubtextStrong = ""
        val failures = mutableListOf<String>()

        for (spec in MODEX_THEMES) {
            for (preset in ACCENT_PRESETS) {
                val (p, s) = resolveThemeAndSyntax(spec.id, preset.id)
                for (enhanced in listOf(true, false)) {
                    val peak = ambientBackdropPeakColor(p.base, p, s, enhancedEffects = enhanced)
                    val backdropText = contrastRatio(p.text, peak)
                    val backdropSub = contrastRatio(p.subtext, peak)
                    if (backdropText < minTextBackdrop) minTextBackdrop = backdropText
                    if (backdropSub < minSubtextBackdrop) minSubtextBackdrop = backdropSub
                    if (backdropText < 4.5f) {
                        failures += "${spec.id}/${preset.id} enh=$enhanced backdrop text=%.2f".format(backdropText)
                    }
                    for ((role, baseFill) in listOf(
                        "base" to p.base,
                        "mantle" to p.mantle,
                        "surface" to p.surface,
                        "cardControl" to cardControlSurfaceColor(p),
                        "thumb" to controlThumbColor(p),
                    )) {
                        for (strong in listOf(true, false)) {
                            val glassFill = modexGlassSurfaceColor(
                                base = baseFill,
                                palette = p,
                                uiStyle = ModexUiStyle.GLASSY,
                                strong = strong,
                                enhancedEffects = enhanced,
                            )
                            val effective = glassFill.compositeOver(peak)
                            val textRatio = contrastRatio(p.text, effective)
                            val subRatio = contrastRatio(p.subtext, effective)
                            val key = "${spec.id}/${preset.id} enh=$enhanced strong=$strong $role"
                            if (strong) {
                                if (textRatio < minTextStrong) minTextStrong = textRatio
                                if (subRatio < minSubtextStrong) {
                                    minSubtextStrong = subRatio
                                    worstSubtextStrong = "$key=%.2f".format(subRatio)
                                }
                            } else {
                                if (textRatio < minTextSoft) {
                                    minTextSoft = textRatio
                                    worstTextSoft = "$key=%.2f".format(textRatio)
                                }
                                if (subRatio < minSubtextSoft) {
                                    minSubtextSoft = subRatio
                                    worstSubtextSoft = "$key=%.2f".format(subRatio)
                                }
                            }
                            if (textRatio < 4.5f) failures += "$key text=%.2f".format(textRatio)
                            if (subRatio < 4.5f) failures += "$key subtext=%.2f".format(subRatio)
                        }
                    }
                }
            }
        }
        println(
            "GLASS_CONTRAST_SUMMARY backdropTextMin=%.2f backdropSubMin=%.2f strongTextMin=%.2f strongSubMin=%.2f(%s) softTextMin=%.2f(%s) softSubMin=%.2f(%s)"
                .format(
                    minTextBackdrop,
                    minSubtextBackdrop,
                    minTextStrong,
                    minSubtextStrong,
                    worstSubtextStrong,
                    minTextSoft,
                    worstTextSoft,
                    minSubtextSoft,
                    worstSubtextSoft,
                ),
        )
        assertTrue("19x9 ambient glass contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun basicModeIsolationActionButtonAndAccentGradientBordersMatchSpec() {
        val mocha = CatppuccinMochaPalette
        val mochaSyntax = CatppuccinMochaSyntax
        val oledSpec = MODEX_THEMES.first { it.id == "oled-black" }

        for (spec in MODEX_THEMES) {
            val p = spec.palette
            for (enhanced in listOf(true, false)) {
                for (strong in listOf(true, false)) {
                    for (base in listOf(p.base, p.mantle, p.surface)) {
                        assertEquals(
                            "${spec.id} BASIC fill must remain unchanged",
                            base,
                            modexGlassSurfaceColor(base, p, ModexUiStyle.BASIC, strong = strong, enhancedEffects = enhanced),
                        )
                    }
                }
                val basicBorder = modexGlassBorder(p, ModexUiStyle.BASIC, enhancedEffects = enhanced)
                assertEquals(0.5.dp, basicBorder.width)
                assertTrue("${spec.id} BASIC border must be SolidColor", basicBorder.brush is SolidColor)
                assertEquals(softHairline(p), (basicBorder.brush as SolidColor).value)

                assertEquals(
                    "${spec.id} BASIC action button border must be null",
                    null,
                    modexGlassActionButtonBorder(p, p.accent, ModexUiStyle.BASIC, enhancedEffects = enhanced),
                )
            }

            // Glassy enhanced solid accent CTA border uses vertical specular gradient rim.
            val ctaBorder = modexGlassActionButtonBorder(p, p.accent, ModexUiStyle.GLASSY, enhancedEffects = true)
            assertTrue("${spec.id} glassy CTA border must be non-null", ctaBorder != null)
            assertEquals(0.75.dp, ctaBorder!!.width)
            assertFalse("${spec.id} glassy enhanced CTA border must use gradient brush", ctaBorder.brush is SolidColor)

            // Transparent / unspecified CTA returns null.
            assertEquals(null, modexGlassActionButtonBorder(p, Color.Transparent, ModexUiStyle.GLASSY, enhancedEffects = true))
            assertEquals(null, modexGlassActionButtonBorder(p, Color.Unspecified, ModexUiStyle.GLASSY, enhancedEffects = true))

            // Accent glass border uses gradient rim when GLASSY && enhancedEffects, SolidColor otherwise.
            val accentGrad = modexGlassBorder(p, ModexUiStyle.GLASSY, accent = p.accent, enhancedEffects = true)
            assertEquals(0.75.dp, accentGrad.width)
            assertFalse("${spec.id} glassy enhanced accent border must use gradient", accentGrad.brush is SolidColor)

            val accentReduced = modexGlassBorder(p, ModexUiStyle.GLASSY, accent = p.accent, enhancedEffects = false)
            assertEquals(0.75.dp, accentReduced.width)
            assertTrue("${spec.id} glassy reduced accent border must be SolidColor", accentReduced.brush is SolidColor)
            val expectedReduced = if (p.isDark) lerp(p.base, p.accent, 0.85f) else p.accent
            assertEquals(expectedReduced, (accentReduced.brush as SolidColor).value)

            val accentBasic = modexGlassBorder(p, ModexUiStyle.BASIC, accent = p.accent, enhancedEffects = true)
            assertEquals(0.5.dp, accentBasic.width)
            assertTrue("${spec.id} basic accent border must be SolidColor", accentBasic.brush is SolidColor)
            assertEquals(p.accent, (accentBasic.brush as SolidColor).value)
        }

        // OLED ambient peak uses softer alpha than standard dark themes.
        val mochaShift = abs(
            ambientBackdropPeakColor(mocha.base, mocha, mochaSyntax, enhancedEffects = true).luminance() -
                mocha.base.luminance(),
        )
        val oledShift = abs(
            ambientBackdropPeakColor(oledSpec.palette.base, oledSpec.palette, oledSpec.syntax, enhancedEffects = true).luminance() -
                oledSpec.palette.base.luminance(),
        )
        assertTrue("OLED shift ($oledShift) should be smaller than Mocha shift ($mochaShift)", oledShift < mochaShift)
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

    @Test
    fun modexThemeProvidesLocalContentColorAndRootTransparentContainersSpecifyContentColor() {
        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")

        val themeSource = java.io.File(srcDir, "ModexTheme.kt").readText()
        assertTrue(
            "ModexTheme must provide LocalContentColor provides palette.text",
            themeSource.contains("LocalContentColor provides palette.text"),
        )
        assertTrue(
            "ModexGlassTopBar must exist and set contentColor = palette.text",
            themeSource.contains("internal fun ModexGlassTopBar(") &&
                themeSource.substringAfter("internal fun ModexGlassTopBar(").contains("contentColor = palette.text"),
        )

        for (fileName in listOf("MainActivity.kt", "ConnectionHome.kt", "SessionsScreen.kt", "LiquidGlass.kt", "ModexTheme.kt")) {
            val text = java.io.File(srcDir, fileName).readText()
            val matches = Regex("""\b(Surface|Scaffold)\s*\(""").findAll(text)
            for (m in matches) {
                var depth = 0
                var i = m.range.last
                while (i < text.length) {
                    when (text[i]) {
                        '(' -> depth++
                        ')' -> {
                            depth--
                            if (depth == 0) break
                        }
                    }
                    i++
                }
                val args = text.substring(m.range.last, (i + 1).coerceAtMost(text.length))
                if (args.contains("Color.Transparent")) {
                    val line = text.substring(0, m.range.first).count { it == '\n' } + 1
                    assertTrue(
                        "$fileName:$line uses Color.Transparent on ${m.groupValues[1]} without contentColor =",
                        args.contains("contentColor"),
                    )
                }
            }
        }
    }

    @Test
    fun glassyTopBarMeetsContrastAcrossAll19Themes() {
        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            val p = spec.palette
            val syn = spec.syntax
            for (enhanced in listOf(true, false)) {
                val fill = modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = true, enhancedEffects = enhanced)
                val ambientPeak = ambientBackdropPeakColor(p.base, p, syn, enhancedEffects = enhanced)
                for ((underName, under) in listOf(
                    "base" to p.base,
                    "surface" to p.surface,
                    "ambientPeak" to ambientPeak,
                )) {
                    val effective = fill.compositeOver(under)
                    val textRatio = contrastRatio(p.text, effective)
                    val subRatio = contrastRatio(p.subtext, effective)
                    if (textRatio < 4.5f) {
                        failures += "${spec.id} (enh=$enhanced) over $underName text=%.2f".format(textRatio)
                    }
                    if (subRatio < 4.5f) {
                        failures += "${spec.id} (enh=$enhanced) over $underName subtext=%.2f".format(subRatio)
                    }
                }
            }
        }
        assertTrue("Glassy top bar contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun sheerGlassInnerControlsPassContrastPressAndBasicIsolationAcross19x9Themes() {
        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            for (preset in ACCENT_PRESETS) {
                val (p, s) = resolveThemeAndSyntax(spec.id, preset.id)
                for (enhanced in listOf(true, false)) {
                    assertEquals(
                        "${spec.id}/${preset.id} BASIC neutral must pass through unchanged",
                        p.surface,
                        modexGlassInnerControlColor(p.surface, p, ModexUiStyle.BASIC, enhancedEffects = enhanced),
                    )
                    assertEquals(
                        "${spec.id}/${preset.id} BASIC accent must pass through unchanged",
                        p.accent,
                        modexGlassInnerControlColor(p.accent, p, ModexUiStyle.BASIC, enhancedEffects = enhanced, accent = p.accent),
                    )
                    val chromeFill = modexGlassSurfaceColor(p.mantle, p, ModexUiStyle.GLASSY, strong = true, enhancedEffects = enhanced)
                    val ambientPeak = ambientBackdropPeakColor(p.base, p, s, enhancedEffects = enhanced)
                    val chromeEffective = chromeFill.compositeOver(ambientPeak)
                    for ((kind, accent) in listOf("neutral" to null, "accent" to p.accent)) {
                        val sheer = modexGlassInnerControlColor(
                            basicFallback = if (accent != null) p.accent else p.surface,
                            palette = p,
                            uiStyle = ModexUiStyle.GLASSY,
                            enhancedEffects = enhanced,
                            accent = accent,
                        )
                        if (sheer.alpha >= 0.80f) {
                            failures += "${spec.id}/${preset.id} enh=$enhanced $kind not sheer alpha=${sheer.alpha}"
                        }
                        val effective = sheer.compositeOver(chromeEffective)
                        if (!p.isDark && enhanced && kind == "neutral") {
                            val overBase = sheer.compositeOver(p.base)
                            if (overBase.luminance() >= p.base.luminance() - 0.01f) {
                                failures += "${spec.id}/${preset.id} Light+Glassy neutral control lacks darker tonal separation from base"
                            }
                        }
                        val textRatio = contrastRatio(p.text, effective)
                        val subRatio = contrastRatio(p.subtext, effective)
                        if (textRatio < 4.5f) {
                            failures += "${spec.id}/${preset.id} enh=$enhanced $kind text=%.2f".format(textRatio)
                        }
                        if (subRatio < 4.5f) {
                            failures += "${spec.id}/${preset.id} enh=$enhanced $kind subtext=%.2f".format(subRatio)
                        }
                        val pressed = pressedContainerColor(sheer, p)
                        if (pressed.alpha <= sheer.alpha && rgbDistance(pressed.copy(alpha = 1f), sheer.copy(alpha = 1f)) < 0.08f) {
                            failures += "${spec.id}/${preset.id} enh=$enhanced $kind weak press feedback"
                        }
                    }
                }
            }
        }
        assertTrue("Sheer-glass inner control failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun drawerOverlaysHeaderSwipeBlockAndSessionsFullBleedStructureGuards() {
        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")

        val overlaysText = java.io.File(srcDir, "WorkspaceOverlays.kt").readText()
        assertFalse(
            "WorkspaceOverlays must not capture ui.showSessionSheet inside unkeyed remember { derivedStateOf { ... } }",
            Regex("""remember\s*\{\s*derivedStateOf\s*\{[^}]*ui\.(showSessionSheet|sessionsOpen)""").containsMatchIn(overlaysText),
        )

        val sheetsText = java.io.File(srcDir, "ModexSheets.kt").readText()
        val headerBtnBody = sheetsText
            .substringAfter("internal fun ModexHeaderCircleButton(")
            .substringBefore("internal fun <T> ModexSegmentedControl(")
        assertFalse(
            "ModexHeaderCircleButton must not nest a non-clickable Surface inside clickable Box",
            headerBtnBody.contains("Surface("),
        )

        val shellText = java.io.File(srcDir, "WorkspaceShell.kt").readText()
        val headerFn = shellText.substringAfter("private fun WorkspaceChatHeaderAndBanners(")
        assertTrue(
            "WorkspaceChatHeaderAndBanners must attach .blockSidebarSwipe() to ModexGlassTopBar",
            Regex("""ModexGlassTopBar\([^)]*blockSidebarSwipe\(\)""").containsMatchIn(headerFn),
        )

        val sessionsText = java.io.File(srcDir, "SessionsScreen.kt").readText()
        assertTrue(
            "SessionsScreen must use full-bleed Box with ModexGlassTopBar overlay and measured bottom dock clearance",
            sessionsText.contains("topOverlayHeightPx") &&
                sessionsText.contains("bottomDockHeightPx") &&
                sessionsText.contains("top = topClearance + 10.dp") &&
                sessionsText.contains("bottom = bottomClearance + 10.dp") &&
                sessionsText.contains("ModexGlassTopBar("),
        )

        val chatPaneText = java.io.File(srcDir, "ChatPane.kt").readText()
        assertTrue(
            "ChatPane requestingOlder reset LaunchedEffect must include requestingOlder key",
            chatPaneText.contains("LaunchedEffect(requestingOlder, olderHistoryLoading"),
        )
    }

    @Test
    fun customAccentHexHarmonyAndBackdropIntensityHelpersWorkCleanly() {
        // Canonicalization & strict rejection.
        assertEquals("#FF4D8D", normalizeCustomAccentHex("  #ff4d8d  "))
        assertEquals("#00E5FF", normalizeCustomAccentHex("#00e5ff"))
        assertEquals("#1E3A8A", normalizeCustomAccentHex("#1E3a8A"))
        for (invalid in listOf("", "   ", "FF4D8D", "#FFF", "#FF4D8D80", "#GG4D8D", "#FF4D8D\n", "#FF4D8D\r", "#FF4D8D\u0000", "blue")) {
            assertNull("Expected null for invalid hex '$invalid'", normalizeCustomAccentHex(invalid))
        }

        // Parse & round-trip.
        for (hex in listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A", "#000000", "#FFFFFF")) {
            val color = parseHexColor(hex)
            assertNotNull("Expected color for $hex", color)
            assertEquals(hex, colorToHex(color!!))
        }
        assertNull(parseHexColor("bad"))
        assertEquals("blue", normalizeAccentId("  BLUE "))
        assertEquals("#A855F7", normalizeAccentId(" #a855f7 "))
        assertEquals("theme", normalizeAccentId("not-an-accent"))

        // Harmony hue shifts for chromatic accents (analogous ±28–52°, triadic ~120°).
        for (hex in listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A")) {
            val base = parseHexColor(hex)!!
            for (isDark in listOf(true, false)) {
                val (c1, c2, c3) = deriveAccentHarmony(base, isDark)
                val d1 = hueDeltaDegrees(base, c1)
                val d2 = hueDeltaDegrees(base, c2)
                val d3 = hueDeltaDegrees(base, c3)
                assertTrue("$hex dark=$isDark c1 delta=$d1 outside 28..52", d1 in 28f..52f)
                assertTrue("$hex dark=$isDark c2 delta=$d2 outside 28..52", d2 in 28f..52f)
                assertTrue("$hex dark=$isDark c3 triadic delta=$d3 outside 100..140", d3 in 100f..140f)
                assertNotEquals(c1, c2)
                assertNotEquals(c1, c3)
            }
        }
        // Achromatic gray produces low-chroma calm slate harmony instead of red spikes.
        val (g1, g2, g3) = deriveAccentHarmony(parseHexColor("#808080")!!, isDark = true)
        assertTrue(colorToHsl(g1).saturation <= 0.30f)
        assertTrue(colorToHsl(g2).saturation <= 0.30f)
        assertTrue(colorToHsl(g3).saturation <= 0.30f)

        // Backdrop intensity defaults to vivid.
        assertEquals(BACKDROP_INTENSITY_VIVID, normalizeBackdropIntensity(null))
        assertEquals(BACKDROP_INTENSITY_VIVID, normalizeBackdropIntensity(""))
        assertEquals(BACKDROP_INTENSITY_VIVID, normalizeBackdropIntensity("unknown"))
        assertEquals(BACKDROP_INTENSITY_OFF, normalizeBackdropIntensity(" OFF "))
        assertEquals(BACKDROP_INTENSITY_SUBTLE, normalizeBackdropIntensity("Subtle"))
        assertEquals(BACKDROP_INTENSITY_VIVID, normalizeBackdropIntensity("vivid"))
        assertEquals(ModexBackdropIntensity.OFF, backdropIntensityToEnum("off"))
        assertEquals(ModexBackdropIntensity.SUBTLE, backdropIntensityToEnum("subtle"))
        assertEquals(ModexBackdropIntensity.VIVID, backdropIntensityToEnum(null))

        // Session offset determinism & bounds.
        assertEquals(0f to 0f, sessionAuroraOffset(""))
        assertEquals(sessionAuroraOffset("chat-42"), sessionAuroraOffset("chat-42"))
        val (ox, oy) = sessionAuroraOffset("chat-alpha")
        assertTrue(ox in -0.08f..0.08f && oy in -0.08f..0.08f)
        assertNotEquals(sessionAuroraOffset("chat-alpha"), sessionAuroraOffset("chat-beta"))
    }

    @Test
    fun customHexAccentResolvesThemeAndAvoidsPlanModeCollision() {
        val pinkHex = "#FF4D8D"
        for (spec in MODEX_THEMES) {
            val (resolved, _) = resolveThemeAndSyntax(spec.id, "  #ff4d8d ")
            assertEquals(parseHexColor(pinkHex), resolved.accent)
            assertTrue(
                "${spec.id} pink custom hex must shift planAccent away (>=55°)",
                hueDeltaDegrees(resolved.accent, resolved.planAccent) >= 55f,
            )
            assertTrue(
                "${spec.id} onAccent contrast must be >= 4.5",
                contrastRatio(resolved.accent, resolved.onAccent) >= 4.5f,
            )
        }
        val (invalidResolved, _) = resolveThemeAndSyntax("catppuccin-mocha", "#12345")
        assertEquals(CatppuccinMochaPalette.accent, invalidResolved.accent)
        assertEquals(CatppuccinMochaPalette.planAccent, invalidResolved.planAccent)

        // accentPresetById remains safe for preset callers.
        assertEquals("theme", accentPresetById("#FF4D8D").id)
    }

    @Test
    fun auroraBackdropPeakMaintainsWcagContrastAcrossAllThemesAccentsAndCustomHexes() {
        val customHexes = listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A")
        val accentIds = ACCENT_PRESETS.map { it.id } + customHexes
        val failures = mutableListOf<String>()
        var worstBackdropText = Float.MAX_VALUE
        var worstGlassSubtext = Float.MAX_VALUE
        var worstKey = ""

        for (spec in MODEX_THEMES) {
            for (accentId in accentIds) {
                val (p, s) = resolveThemeAndSyntax(spec.id, accentId)
                for (intensity in ModexBackdropIntensity.entries) {
                    for (enhanced in listOf(true, false)) {
                        val peak = ambientBackdropPeakColor(
                            base = p.base,
                            palette = p,
                            syntax = s,
                            enhancedEffects = enhanced,
                            intensity = intensity,
                        )
                        if (intensity == ModexBackdropIntensity.OFF) {
                            assertEquals(p.base, peak)
                        }
                        val backdropText = contrastRatio(p.text, peak)
                        if (backdropText < worstBackdropText) {
                            worstBackdropText = backdropText
                            worstKey = "${spec.id}/$accentId/$intensity/enh=$enhanced"
                        }
                        if (backdropText < 4.5f) {
                            failures += "${spec.id}/$accentId/$intensity/enh=$enhanced backdrop text=%.2f".format(backdropText)
                        }
                        val softSurface = modexGlassSurfaceColor(
                            base = p.surface,
                            palette = p,
                            uiStyle = ModexUiStyle.GLASSY,
                            strong = false,
                            enhancedEffects = enhanced,
                        )
                        val glassSub = contrastRatio(p.subtext, softSurface.compositeOver(peak))
                        if (glassSub < worstGlassSubtext) worstGlassSubtext = glassSub
                        if (glassSub < 4.5f) {
                            failures += "${spec.id}/$accentId/$intensity/enh=$enhanced soft surface subtext=%.2f".format(glassSub)
                        }
                    }
                }
            }
        }
        println(
            "AURORA_CONTRAST_SUMMARY worstBackdropText=%.2f(%s) worstSoftSurfaceSubtext=%.2f"
                .format(worstBackdropText, worstKey, worstGlassSubtext),
        )
        assertTrue("Aurora backdrop WCAG contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun noStaleLocalFunctionRefsInWorkspaceShellAndChromeEdgeFadeWired() {
        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")

        val shellText = java.io.File(srcDir, "WorkspaceShell.kt").readText()
        val forbiddenRefs = listOf(
            "::openSessionSheet",
            "::openSessions",
            "::openModel",
            "::dismissComposerFocus",
            "::hideKeyboardForComposerPicker",
            "::openNewChat",
            "::sessionAction",
            "::updatePrompt",
            "::applyEdit",
            "::quoteToComposer",
            "::openRemoteFile",
        )
        for (ref in forbiddenRefs) {
            assertFalse(
                "WorkspaceShell.kt must not pass local function reference $ref (stale Strong Skipping capture)",
                shellText.contains(ref),
            )
        }

        val overlaysText = java.io.File(srcDir, "WorkspaceOverlays.kt").readText()
        assertTrue(
            "showSessionSheetState must be keyed on host rather than selected",
            overlaysText.contains("val showSessionSheetState = remember(host) { mutableStateOf(false) }"),
        )

        val chatPaneText = java.io.File(srcDir, "ChatPane.kt").readText()
        assertTrue(
            "ChatPane LazyColumn must apply modexChromeEdgeFade",
            chatPaneText.contains(".modexChromeEdgeFade("),
        )
        val sessionsText = java.io.File(srcDir, "SessionsScreen.kt").readText()
        assertTrue(
            "SessionsScreen LazyColumn must apply modexChromeEdgeFade",
            sessionsText.contains(".modexChromeEdgeFade("),
        )
    }

    @Test
    fun floatingGlassOverlayMaintainsHighOpacityAndWcagContrastAcrossAllThemes() {
        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            for (accentPreset in ACCENT_PRESETS) {
                val (p, _) = resolveThemeAndSyntax(spec.id, accentPreset.id)
                val base = if (p.isDark) p.surface else p.base
                assertEquals(base, modexFloatingGlassOverlayColor(base, p, ModexUiStyle.BASIC))
                for (enhanced in listOf(true, false)) {
                    val overlay = modexFloatingGlassOverlayColor(base, p, ModexUiStyle.GLASSY, enhancedEffects = enhanced)
                    if (overlay.alpha < 0.95f) {
                        failures += "${spec.id}/${accentPreset.id} enh=$enhanced alpha=${overlay.alpha} < 0.95"
                    }
                    val composited = overlay.compositeOver(p.text)
                    val textCr = contrastRatio(p.text, composited)
                    if (textCr < 4.5f) {
                        failures += "${spec.id}/${accentPreset.id} enh=$enhanced textCr=%.2f".format(textCr)
                    }
                }
            }
        }
        assertTrue("Floating glass overlay failures:\n" + failures.joinToString("\n"), failures.isEmpty())
    }

    @Test
    fun auroraBloomPigmentEdgeBarComposerAndActivityCardGuardsHold() {
        // 1. auroraBloomPigment preserves hue & boosts saturation on dark themes, calm slate on achromatic gray.
        for (hex in listOf("#89B4FA", "#00E5FF", "#FF4D8D", "#A855F7")) {
            val base = parseHexColor(hex)!!
            val darkBloom = auroraBloomPigment(base, isDark = true)
            val baseHsl = colorToHsl(base)
            val bloomHsl = colorToHsl(darkBloom)
            assertTrue("Hue drifted for $hex: ${baseHsl.hue} vs ${bloomHsl.hue}", hueDeltaDegrees(base, darkBloom) <= 2.5f)
            assertTrue("Dark bloom saturation too low for $hex: ${bloomHsl.saturation}", bloomHsl.saturation >= 0.75f)
            assertTrue("Dark bloom lightness out of range for $hex: ${bloomHsl.lightness}", bloomHsl.lightness in 0.31f..0.45f)
        }
        val grayDark = auroraBloomPigment(parseHexColor("#808080")!!, isDark = true)
        assertTrue(colorToHsl(grayDark).saturation <= 0.30f)
        val grayLight = auroraBloomPigment(parseHexColor("#808080")!!, isDark = false)
        assertTrue(colorToHsl(grayLight).saturation <= 0.25f)

        // 2. Edge bars & composer capsule maintain WCAG >= 4.5:1 across all 19 themes × 9 accents + custom hexes.
        val customHexes = listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A")
        val accentIds = ACCENT_PRESETS.map { it.id } + customHexes
        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            for (accentId in accentIds) {
                val (p, s) = resolveThemeAndSyntax(spec.id, accentId)
                assertEquals(p.base, modexGlassEdgeBarPeakColor(p, ModexUiStyle.BASIC))
                for (enhanced in listOf(true, false)) {
                    val peak = ambientBackdropPeakColor(p.base, p, s, enhancedEffects = enhanced, intensity = ModexBackdropIntensity.VIVID)
                    val edgeBar = modexGlassEdgeBarPeakColor(p, ModexUiStyle.GLASSY, enhancedEffects = enhanced)
                    val edgeComp = edgeBar.compositeOver(peak)
                    val edgeText = contrastRatio(p.text, edgeComp)
                    val edgeSub = contrastRatio(p.subtext, edgeComp)
                    if (edgeText < 4.5f) failures += "${spec.id}/$accentId enh=$enhanced edgeBar text=%.2f".format(edgeText)
                    if (edgeSub < 4.5f) failures += "${spec.id}/$accentId enh=$enhanced edgeBar subtext=%.2f".format(edgeSub)

                    for (isPlan in listOf(false, true)) {
                        for (expanded in listOf(false, true)) {
                            val composerFill = modexGlassComposerColor(p, ModexUiStyle.GLASSY, isPlanMode = isPlan, expanded = expanded, enhancedEffects = enhanced)
                            val composerComp = composerFill.compositeOver(peak)
                            val cText = contrastRatio(p.text, composerComp)
                            val cSub = contrastRatio(p.subtext, composerComp)
                            if (cText < 4.5f) failures += "${spec.id}/$accentId enh=$enhanced plan=$isPlan exp=$expanded composer text=%.2f".format(cText)
                            if (cSub < 4.5f) failures += "${spec.id}/$accentId enh=$enhanced plan=$isPlan exp=$expanded composer subtext=%.2f".format(cSub)
                        }
                    }
                }
            }
        }
        assertTrue("Edge bar / composer contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())

        // 3. ActivityList must use canonical ModexGlassCard + modexGlassCardBase (no hardcoded dark mantle card fill).
        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")
        val activityText = java.io.File(srcDir, "ActivityList.kt").readText()
        assertTrue("ActivityList must use ModexGlassCard", activityText.contains("ModexGlassCard("))
        assertTrue("ActivityList must use modexGlassCardBase", activityText.contains("modexGlassCardBase("))
        assertFalse(
            "ActivityList must not hardcode palette.mantle card fill",
            activityText.contains("modexGlassSurfaceColor(palette.mantle"),
        )
    }

    @Test
    fun chromeEdgeFadeMaskKeepsZeroScrolledContentBehindTopAndBottomChrome() {
        val h = 2000f
        val both = computeChromeEdgeFadeStops(
            heightPx = h,
            topClearPx = 220f,
            bottomClearPx = 300f,
            topFadeSpanPx = 30f,
            bottomFadeLeadPx = 30f,
            bottomFadeInsetPx = 0f,
        )
        assertTrue("topZero leaked into top bar: ${both.topZeroFrac * h}", both.topZeroFrac * h >= 220f - 0.01f)
        assertTrue("topFull dimmed resting content past 10dp: ${both.topFullFrac * h}", both.topFullFrac * h <= 250.01f)
        assertTrue("botZero leaked into bottom chrome: ${both.botZeroFrac * h}", both.botZeroFrac * h <= 1700f + 0.01f)
        assertTrue("botFull dimmed resting content above 10dp: ${both.botFullFrac * h}", both.botFullFrac * h >= 1670f - 0.01f)
        assertTrue(0f <= both.topZeroFrac && both.topZeroFrac <= both.topFullFrac)
        assertTrue(both.topFullFrac <= both.botFullFrac && both.botFullFrac <= both.botZeroFrac && both.botZeroFrac <= 1f)

        val topOnly = computeChromeEdgeFadeStops(
            heightPx = h,
            topClearPx = 180f,
            bottomClearPx = 0f,
            topFadeSpanPx = 30f,
            bottomFadeLeadPx = 30f,
        )
        assertEquals(180f / h, topOnly.topZeroFrac, 0.0001f)
        assertEquals(210f / h, topOnly.topFullFrac, 0.0001f)
        assertEquals(1f, topOnly.botFullFrac, 0.0001f)
        assertEquals(1f, topOnly.botZeroFrac, 0.0001f)

        val bottomOnly = computeChromeEdgeFadeStops(
            heightPx = h,
            topClearPx = 0f,
            bottomClearPx = 240f,
            topFadeSpanPx = 30f,
            bottomFadeLeadPx = 30f,
        )
        assertEquals(0f, bottomOnly.topZeroFrac, 0.0001f)
        assertEquals(0f, bottomOnly.topFullFrac, 0.0001f)
        assertEquals(1730f / h, bottomOnly.botFullFrac, 0.0001f)
        assertEquals(1760f / h, bottomOnly.botZeroFrac, 0.0001f)

        val tallIme = computeChromeEdgeFadeStops(
            heightPx = 2000f,
            topClearPx = 220f,
            bottomClearPx = 1300f,
            topFadeSpanPx = 30f,
            bottomFadeLeadPx = 30f,
            bottomFadeInsetPx = 0f,
        )
        assertTrue("tall IME botZero clamped too low: ${tallIme.botZeroFrac * 2000f}", tallIme.botZeroFrac * 2000f <= 700.01f)
        assertTrue("tall IME botFull > botZero", tallIme.botFullFrac <= tallIme.botZeroFrac)
    }

    @Test
    fun chromeEdgeFadePeekAlphasProvideSubtleTranslucentScrollThrough() {
        val dark = CatppuccinMochaPalette
        val light = MODEX_THEMES.first { !it.palette.isDark }.palette
        for (p in listOf(dark, light)) {
            for (enhanced in listOf(true, false)) {
                val peek = chromeEdgeFadePeekAlphas(p, enhancedEffects = enhanced)
                assertTrue("outerEdgeAlpha must be > 0 and < innerPeekAlpha", peek.outerEdgeAlpha > 0f && peek.outerEdgeAlpha < peek.innerPeekAlpha)
                assertTrue("innerPeekAlpha=${peek.innerPeekAlpha} outside 0.12..0.35", peek.innerPeekAlpha in 0.12f..0.35f)

                val edgeBarAlpha = modexGlassEdgeBarPeakColor(p, ModexUiStyle.GLASSY, enhancedEffects = enhanced).alpha
                val effectiveEdge = peek.innerPeekAlpha * (1f - edgeBarAlpha)
                assertTrue(
                    "dark=${p.isDark} enh=$enhanced effective edgeBar peek=$effectiveEdge outside 0.05..0.20",
                    effectiveEdge in 0.05f..0.20f,
                )
                if (enhanced) {
                    assertTrue(
                        "dark=${p.isDark} enh=true effective edgeBar peek=$effectiveEdge outside 0.10..0.18",
                        effectiveEdge in 0.10f..0.18f,
                    )
                }

                for (isPlan in listOf(false, true)) {
                    for (expanded in listOf(false, true)) {
                        val composerAlpha = modexGlassComposerColor(
                            palette = p,
                            uiStyle = ModexUiStyle.GLASSY,
                            isPlanMode = isPlan,
                            expanded = expanded,
                            enhancedEffects = enhanced,
                        ).alpha
                        val effectiveComposer = peek.innerPeekAlpha * (1f - composerAlpha)
                        assertTrue(
                            "dark=${p.isDark} enh=$enhanced plan=$isPlan exp=$expanded effective composer peek=$effectiveComposer outside 0.05..0.20",
                            effectiveComposer in 0.05f..0.20f,
                        )
                        if (enhanced) {
                            assertTrue(
                                "dark=${p.isDark} enh=true plan=$isPlan exp=$expanded effective composer peek=$effectiveComposer outside 0.10..0.18",
                                effectiveComposer in 0.10f..0.18f,
                            )
                        }
                    }
                }
            }
        }
    }

    @Test
    fun floatingOverlaysUseOpaqueOverlayFillAndGlassyTopBarsSkipDivider() {
        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")

        val popupMenu = java.io.File(srcDir, "PopupMenu.kt").readText()
        assertTrue(
            "PopupMenu.kt must use modexFloatingGlassOverlayColor",
            popupMenu.contains("modexFloatingGlassOverlayColor("),
        )
        assertFalse(
            "PopupMenu.kt must not fall back to sheer modexGlassSurfaceColor",
            popupMenu.contains("modexGlassSurfaceColor("),
        )

        val modexSheets = java.io.File(srcDir, "ModexSheets.kt").readText()
        val sheetOverlayCount = Regex("""modexFloatingGlassOverlayColor\(""").findAll(modexSheets).count()
        assertTrue(
            "ModexSheets.kt must use modexFloatingGlassOverlayColor for ModexAlertDialog, ModexBottomSheet, and WorkspaceFilePicker (found $sheetOverlayCount)",
            sheetOverlayCount >= 3,
        )

        for (fileName in listOf(
            "NativeCommandPicker.kt",
            "ReferencePicker.kt",
            "ComposerStrips.kt",
            "FollowUpQueueStrip.kt",
            "TranscriptSearch.kt",
            "WorkspaceHeaderBanners.kt",
        )) {
            val text = java.io.File(srcDir, fileName).readText()
            assertTrue(
                "$fileName must use modexFloatingGlassOverlayColor",
                text.contains("modexFloatingGlassOverlayColor("),
            )
            assertFalse(
                "$fileName must not use sheer modexGlassSurfaceColor",
                text.contains("modexGlassSurfaceColor("),
            )
        }
        val hostReload = java.io.File(srcDir, "HostReloadCard.kt").readText()
        assertTrue(
            "HostReloadCard.kt floating banner must use modexFloatingGlassOverlayColor",
            hostReload.contains("modexFloatingGlassOverlayColor("),
        )

        val themeSource = java.io.File(srcDir, "ModexTheme.kt").readText()
        val topBarBody = themeSource.substringAfter("internal fun ModexGlassTopBar(")
            .substringBefore("internal data class ModexPressIndication")
        assertTrue(
            "ModexGlassTopBar must guard its divider with if (showDivider && !glassy)",
            topBarBody.contains("if (showDivider && !glassy)"),
        )
    }

    @Test
    fun liquidGlassLensTintsMaintainWcagContrastAndApiGatesAcross19x9Themes() {
        assertFalse(supportsNativeBackdropBlur(30))
        assertTrue(supportsNativeBackdropBlur(31))
        assertFalse(supportsLiquidGlassShader(32))
        assertTrue(supportsLiquidGlassShader(33))

        // Verify AGSL safety: required uniforms declared and no reversed smoothstep(hi, lo, x) numeric literals.
        for (uniform in listOf(
            "uniform shader content;",
            "uniform float2 size;",
            "uniform float2 pad;",
            "uniform float2 totalSize;",
            "uniform float cornerRadius;",
            "uniform float bevelWidth;",
            "uniform float refractStrength;",
            "uniform float chromaticSpread;",
            "uniform float4 tintColor;",
            "uniform float isDark;",
            "uniform float rimIntensity;",
        )) {
            assertTrue("LIQUID_GLASS_LENS_AGSL missing $uniform", LIQUID_GLASS_LENS_AGSL.contains(uniform))
        }
        assertTrue("LIQUID_GLASS_LENS_AGSL must include light-mode edgeShadow", LIQUID_GLASS_LENS_AGSL.contains("edgeShadow"))
        val smoothstepLiterals = Regex("""smoothstep\s*\(\s*([0-9]+(?:\.[0-9]+)?)\s*,\s*([0-9]+(?:\.[0-9]+)?)\s*,""")
        for (m in smoothstepLiterals.findAll(LIQUID_GLASS_LENS_AGSL)) {
            val lo = m.groupValues[1].toFloat()
            val hi = m.groupValues[2].toFloat()
            assertTrue("Reversed smoothstep($lo, $hi, ...) found in LIQUID_GLASS_LENS_AGSL", lo < hi)
        }

        // Verify two realistic optical layers across all 19 themes x 9 accents + 4 custom hexes:
        // (1) over ambientBackdropPeakColor (full AA >= 4.5 for text & subtext),
        // (2) over blurred scrolled prose (lerp(peak, text, 0.14) for lenses, 0.20 for SHEET).
        val customHexes = listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A")
        val accentIds = ACCENT_PRESETS.map { it.id } + customHexes
        val failures = mutableListOf<String>()
        for (spec in MODEX_THEMES) {
            for (accentId in accentIds) {
                val (p, s) = resolveThemeAndSyntax(spec.id, accentId)
                val peak = ambientBackdropPeakColor(p.base, p, s, enhancedEffects = true, intensity = ModexBackdropIntensity.VIVID)
                val edgeBarPeak = modexGlassEdgeBarPeakColor(p, ModexUiStyle.GLASSY, enhancedEffects = true)
                val headerUnder = edgeBarPeak.compositeOver(peak)
                val scrolledLens = lerp(peak, p.text, 0.14f)
                val scrolledSheet = lerp(peak, p.text, 0.20f)

                for (isPlan in listOf(false, true)) {
                    for (expanded in listOf(false, true)) {
                        val tint = modexLiquidGlassLensTintColor(
                            palette = p,
                            role = LiquidGlassRole.COMPOSER,
                            isPlanMode = isPlan,
                            expanded = expanded,
                        )
                        val peakComp = tint.compositeOver(peak)
                        val peakTextCr = contrastRatio(p.text, peakComp)
                        val peakSubCr = contrastRatio(p.subtext, peakComp)
                        if (peakTextCr < 4.5f) failures += "${spec.id}/$accentId COMPOSER(peak) plan=$isPlan exp=$expanded text=%.2f".format(peakTextCr)
                        if (peakSubCr < 4.5f) failures += "${spec.id}/$accentId COMPOSER(peak) plan=$isPlan exp=$expanded subtext=%.2f".format(peakSubCr)

                        val scrollComp = tint.compositeOver(scrolledLens)
                        val scrollTextCr = contrastRatio(p.text, scrollComp)
                        val scrollSubCr = contrastRatio(p.subtext, scrollComp)
                        if (scrollTextCr < 4.5f) failures += "${spec.id}/$accentId COMPOSER(scroll) plan=$isPlan exp=$expanded text=%.2f".format(scrollTextCr)
                        if (scrollSubCr < 3.8f) failures += "${spec.id}/$accentId COMPOSER(scroll) plan=$isPlan exp=$expanded subtext=%.2f".format(scrollSubCr)
                    }
                }

                val pillTint = modexLiquidGlassLensTintColor(palette = p, role = LiquidGlassRole.FLOATING_PILL)
                val pillPeakComp = pillTint.compositeOver(peak)
                val pillPeakText = contrastRatio(p.text, pillPeakComp)
                val pillPeakSub = contrastRatio(p.subtext, pillPeakComp)
                if (pillPeakText < 4.5f) failures += "${spec.id}/$accentId FLOATING_PILL(peak) text=%.2f".format(pillPeakText)
                if (pillPeakSub < 4.5f) failures += "${spec.id}/$accentId FLOATING_PILL(peak) subtext=%.2f".format(pillPeakSub)
                val pillScrollComp = pillTint.compositeOver(scrolledLens)
                val pillScrollText = contrastRatio(p.text, pillScrollComp)
                val pillScrollSub = contrastRatio(p.subtext, pillScrollComp)
                if (pillScrollText < 4.5f) failures += "${spec.id}/$accentId FLOATING_PILL(scroll) text=%.2f".format(pillScrollText)
                if (pillScrollSub < 3.8f) failures += "${spec.id}/$accentId FLOATING_PILL(scroll) subtext=%.2f".format(pillScrollSub)

                val headerTint = modexLiquidGlassLensTintColor(palette = p, role = LiquidGlassRole.HEADER_CIRCLE)
                val headerPeakComp = headerTint.compositeOver(headerUnder)
                val headerPeakText = contrastRatio(p.text, headerPeakComp)
                val headerPeakSub = contrastRatio(p.subtext, headerPeakComp)
                if (headerPeakText < 4.5f) failures += "${spec.id}/$accentId HEADER_CIRCLE(peak) text=%.2f".format(headerPeakText)
                if (headerPeakSub < 4.5f) failures += "${spec.id}/$accentId HEADER_CIRCLE(peak) subtext=%.2f".format(headerPeakSub)
                val headerScrollComp = headerTint.compositeOver(scrolledLens)
                val headerScrollText = contrastRatio(p.text, headerScrollComp)
                val headerScrollSub = contrastRatio(p.subtext, headerScrollComp)
                if (headerScrollText < 4.5f) failures += "${spec.id}/$accentId HEADER_CIRCLE(scroll) text=%.2f".format(headerScrollText)
                if (headerScrollSub < 3.0f) failures += "${spec.id}/$accentId HEADER_CIRCLE(scroll) subtext=%.2f".format(headerScrollSub)

                if (!p.isDark) {
                    val overBase = headerTint.compositeOver(p.base)
                    if (overBase.luminance() < p.base.luminance() - 0.04f) {
                        failures += "${spec.id}/$accentId Light HEADER_CIRCLE looks too dark/muddy over base"
                    }
                }

                val sheetTint = modexSheetLiquidGlassColor(p)
                val sheetComp = sheetTint.compositeOver(scrolledSheet)
                val sheetTextCr = contrastRatio(p.text, sheetComp)
                val sheetSubCr = contrastRatio(p.subtext, sheetComp)
                if (sheetTextCr < 4.5f) failures += "${spec.id}/$accentId SHEET text=%.2f".format(sheetTextCr)
                if (sheetSubCr < 4.5f) failures += "${spec.id}/$accentId SHEET subtext=%.2f".format(sheetSubCr)
            }
        }
        assertTrue("Liquid Glass contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())

        // Structural guards ensuring Liquid Glass is wired across all target screens and chrome.
        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")

        assertTrue(java.io.File(srcDir, "WorkspaceShell.kt").readText().contains("LocalLiquidGlassBackdrop provides chatBackdrop"))
        assertTrue(java.io.File(srcDir, "ChatPane.kt").readText().contains(".liquidGlassBackdropSource(backdrop)"))
        assertTrue(java.io.File(srcDir, "ChatPane.kt").readText().contains(".modexLiquidGlassLens("))
        assertTrue(java.io.File(srcDir, "PromptComposer.kt").readText().contains(".modexLiquidGlassEdgeCurtain("))
        assertTrue(java.io.File(srcDir, "PromptComposer.kt").readText().contains(".modexLiquidGlassLens("))
        assertTrue(java.io.File(srcDir, "TranscriptScrollControls.kt").readText().contains(".modexLiquidGlassLens("))
        assertTrue(java.io.File(srcDir, "ModexSheets.kt").readText().contains(".modexLiquidGlassLens("))
        val sessionsText = java.io.File(srcDir, "SessionsScreen.kt").readText()
        assertTrue(sessionsText.contains(".liquidGlassBackdropSource(sessionsBackdrop)"))
        assertTrue(sessionsText.contains(".modexLiquidGlassEdgeCurtain("))
        assertTrue(sessionsText.contains(".modexLiquidGlassLens("))
        assertTrue(java.io.File(srcDir, "SessionConfigDrawer.kt").readText().contains(".liquidGlassBackdropSource(drawerBackdrop)"))
        assertTrue(java.io.File(srcDir, "ModexTheme.kt").readText().contains(".modexLiquidGlassEdgeCurtain(fromTop = true)"))
        val sheetsText = java.io.File(srcDir, "ModexSheets.kt").readText()
        assertTrue(sheetsText.contains("rememberCrossWindowBlurEnabled()"))
        assertTrue(sheetsText.contains("modexSheetLiquidGlassColor(palette)"))
        assertTrue(sheetsText.contains("blurBehindRadius ="))
        assertTrue(java.io.File(srcDir, "TurnActivitySheet.kt").readText().contains(".modexScrollEdgeFeather("))
    }

    @Test
    fun liveTurnActionLabelPreservesConcreteTitlesWithoutFakeEllipsis() {
        assertEquals("Read WorkspaceShell.kt", formatLiveTurnActionLabel("Read WorkspaceShell.kt", "Working"))
        assertEquals(
            "Visual inspection of the UI screenshots",
            formatLiveTurnActionLabel("Visual inspection of the UI screenshots", "Working"),
        )
        assertEquals("Working…", formatLiveTurnActionLabel("", "Working"))
        assertEquals("Working…", formatLiveTurnActionLabel("   ", "Working"))
        assertEquals("Working…", formatLiveTurnActionLabel("Working", "Working"))
        assertEquals("Đang làm việc…", formatLiveTurnActionLabel("Đang làm việc", "Đang làm việc"))
        assertEquals("Stopping…", formatLiveTurnActionLabel("Stopping", "Working"))
        assertEquals("Waiting for approval…", formatLiveTurnActionLabel("Waiting for approval", "Working"))
        assertEquals("Đang chờ duyệt…", formatLiveTurnActionLabel("Đang chờ duyệt", "Đang làm việc"))
        assertEquals("Working…", formatLiveTurnActionLabel("Working…", "Working"))

        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")
        val cmdText = java.io.File(srcDir, "CommandCard.kt").readText()
        val liveFn = cmdText
            .substringAfter("internal fun LiveTurnActivityRow(")
            .substringBefore("\n@Composable\ninternal fun ")
            .substringBefore("\ninternal fun ")
        assertFalse(
            "LiveTurnActivityRow must use Modifier.weight(1f) so timer/chevron stay anchored on the right",
            liveFn.contains("Modifier.weight(1f, fill = false)"),
        )
        assertTrue(liveFn.contains("Modifier.weight(1f)"))
    }

    @Test
    fun liquidGlassPrimaryAndSecondaryButtonsPassContrastAcross19x9Themes() {
        val customHexes = listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A")
        val accentIds = ACCENT_PRESETS.map { it.id } + customHexes
        val failures = mutableListOf<String>()

        for (spec in MODEX_THEMES) {
            for (accentId in accentIds) {
                val (p, s) = resolveThemeAndSyntax(spec.id, accentId)
                val peak = ambientBackdropPeakColor(p.base, p, s, enhancedEffects = true, intensity = ModexBackdropIntensity.VIVID)

                for ((name, fill, ink) in listOf(
                    Triple("accent", p.accent, p.onAccent),
                    Triple("danger", p.danger, contrastInkFor(p.danger)),
                )) {
                    val grad = modexLiquidGlassAccentGradient(fill, ink, p)
                    for ((stopName, stopColor) in listOf("top" to grad.top, "mid" to grad.mid, "bottom" to grad.bottom)) {
                        val comp = stopColor.compositeOver(peak)
                        val cr = contrastRatio(ink, comp)
                        if (cr < 4.5f) {
                            failures += "${spec.id}/$accentId $name($stopName) cr=%.2f".format(cr)
                        }
                    }
                }

                for (enhanced in listOf(true, false)) {
                    val secFill = modexLiquidGlassSecondaryFill(p, enhancedEffects = enhanced)
                    for ((underName, under) in listOf("peak" to peak, "mantle" to p.mantle)) {
                        val comp = secFill.compositeOver(under)
                        val textCr = contrastRatio(p.text, comp)
                        if (textCr < 4.5f) {
                            failures += "${spec.id}/$accentId secondary(enh=$enhanced) over $underName text=%.2f".format(textCr)
                        }
                    }
                    if (!p.isDark) {
                        val overBase = secFill.compositeOver(p.base)
                        if (overBase.luminance() >= p.base.luminance() - 0.01f) {
                            failures += "${spec.id}/$accentId Light secondary(enh=$enhanced) lacks darker separation from base"
                        }
                    }
                }
            }
        }
        assertTrue("Liquid Glass button contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())

        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")
        val buttonsText = java.io.File(srcDir, "ModexButtons.kt").readText()
        assertTrue(buttonsText.contains("modexLiquidGlassButtonLook("))
        for (fnName in listOf("internal fun OutlinedButton(", "internal fun FilterChip(", "internal fun InputChip(")) {
            val sig = buttonsText.substringAfter(fnName).substringBefore("interactionSource:")
            assertTrue(
                "$fnName must default border = null when GLASSY",
                sig.contains("LocalModexUiStyle.current == ModexUiStyle.GLASSY) {\n        null"),
            )
        }
    }

    @Test
    fun liquidGlassSwitchPassesContrastAcross19x9ThemesAndWiresAllCallSites() {
        val customHexes = listOf("#FF4D8D", "#00E5FF", "#A855F7", "#1E3A8A")
        val accentIds = ACCENT_PRESETS.map { it.id } + customHexes
        val failures = mutableListOf<String>()

        for (spec in MODEX_THEMES) {
            for (accentId in accentIds) {
                val (p, s) = resolveThemeAndSyntax(spec.id, accentId)
                val peak = ambientBackdropPeakColor(p.base, p, s, enhancedEffects = true, intensity = ModexBackdropIntensity.VIVID)
                val cardRef = if (p.isDark) p.surface else p.mantle

                for (enhanced in listOf(true, false)) {
                    val sw = modexLiquidGlassSwitchColors(p, enhancedEffects = enhanced)
                    if (enhanced) {
                        val grad = modexLiquidGlassAccentGradient(p.accent, p.onAccent, p)
                        if (sw.checkedTrackTop != grad.top || sw.checkedTrackBottom != grad.bottom) {
                            failures += "${spec.id}/$accentId checked track does not match primary accent button gradient"
                        }
                    }
                    for ((stopName, track) in listOf("top" to sw.checkedTrackTop, "bottom" to sw.checkedTrackBottom)) {
                        for ((underName, under) in listOf("card" to cardRef, "peak" to peak)) {
                            val cr = contrastRatio(sw.checkedThumbCenter, track.compositeOver(under))
                            if (cr < 3.0f) {
                                failures += "${spec.id}/$accentId enh=$enhanced checked($stopName) over $underName cr=%.2f".format(cr)
                            }
                        }
                    }
                    for ((stopName, track) in listOf("top" to sw.uncheckedTrackTop, "bottom" to sw.uncheckedTrackBottom)) {
                        for ((underName, under) in listOf("card" to cardRef, "base" to p.base)) {
                            val cr = contrastRatio(sw.uncheckedThumbCenter, track.compositeOver(under))
                            if (cr < 3.0f) {
                                failures += "${spec.id}/$accentId enh=$enhanced unchecked($stopName) over $underName cr=%.2f".format(cr)
                            }
                        }
                    }
                    val onComp = sw.checkedTrackBottom.compositeOver(cardRef)
                    val offComp = sw.uncheckedTrackBottom.compositeOver(cardRef)
                    val lumDelta = kotlin.math.abs(onComp.luminance() - offComp.luminance())
                    val rgbDist = kotlin.math.abs(onComp.red - offComp.red) +
                        kotlin.math.abs(onComp.green - offComp.green) +
                        kotlin.math.abs(onComp.blue - offComp.blue)
                    if (lumDelta < 0.04f && rgbDist < 0.25f) {
                        failures += "${spec.id}/$accentId enh=$enhanced checked/unchecked tracks too similar (lumDelta=%.3f, rgbDist=%.3f)".format(lumDelta, rgbDist)
                    }
                }
            }
        }
        assertTrue("Liquid Glass switch contrast failures:\n" + failures.joinToString("\n"), failures.isEmpty())

        val srcCandidates = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        )
        val srcDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android main sources from cwd=${java.io.File(".").absolutePath}")

        val rawSwitchCall = Regex("""(?<![A-Za-z0-9_])Switch\s*\(""")
        val rawOffenders = mutableListOf<String>()
        for (file in srcDir.listFiles { f -> f.extension == "kt" && f.name != "ModexButtons.kt" }.orEmpty()) {
            file.readLines().forEachIndexed { idx, line ->
                if (rawSwitchCall.containsMatchIn(line)) {
                    rawOffenders += "${file.name}:${idx + 1}: ${line.trim()}"
                }
            }
        }
        assertTrue(
            "Use ModexSwitch instead of raw Material 3 Switch:\n" + rawOffenders.joinToString("\n"),
            rawOffenders.isEmpty(),
        )
        assertTrue(java.io.File(srcDir, "SettingsScreen.kt").readText().contains("ModexSwitch("))
        assertTrue(java.io.File(srcDir, "ModexSheets.kt").readText().contains("ModexSwitch("))
        assertFalse(
            "ModexSwitch thumb gloss must use thumbCorner, not unclipped tHeightPx * 0.56f",
            java.io.File(srcDir, "ModexButtons.kt").readText().contains("tHeightPx * 0.56f"),
        )

        for (fileName in listOf(
            "ConnectionHome.kt",
            "SettingsScreen.kt",
            "HostSettings.kt",
            "OnboardingScreen.kt",
            "AgentConversationScreen.kt",
            "TurnActivitySheet.kt",
            "OrchestratorPane.kt",
            "AttachmentPreview.kt",
        )) {
            val content = java.io.File(srcDir, fileName).readText()
            assertTrue(
                "$fileName must use ModexLiquidGlassScaffold",
                content.contains("ModexLiquidGlassScaffold("),
            )
        }
        for (fileName in listOf("ConnectionHome.kt", "HostSettings.kt", "OnboardingScreen.kt", "OrchestratorPane.kt", "AttachmentPreview.kt")) {
            val content = java.io.File(srcDir, fileName).readText()
            assertTrue(
                "$fileName must use ModexGlassBottomBar",
                content.contains("ModexGlassBottomBar("),
            )
        }
    }

    @Test
    fun liquidGlassEdgeCurtainCoversFullBarHeightBeforeFeathering() {
        val barPx = 300f
        val bleedPx = 60f
        val totalPx = barPx + bleedPx
        val fracs = computeEdgeCurtainHoldFractions(barHeightPx = barPx, bleedPx = bleedPx, innerInsetPx = 6f)
        assertTrue(
            "Top edge curtain must hold full blur across >=95% of bar height (got ${fracs.holdEndTop * totalPx} / $barPx)",
            fracs.holdEndTop * totalPx >= 290f,
        )
        assertTrue(
            "Bottom edge curtain must reach full blur within <=5% into bar (got ${fracs.holdStartBottom * totalPx - bleedPx})",
            (fracs.holdStartBottom * totalPx - bleedPx) <= 10f,
        )
    }

    @Test
    fun launchBackdropAndSkeletonUseAuroraWash() {
        val srcCandidates = listOf(
            java.io.File("src/main"),
            java.io.File("app/src/main"),
            java.io.File("android/app/src/main"),
        )
        val mainDir = srcCandidates.firstOrNull { it.isDirectory }
            ?: error("Could not locate android src/main from cwd=${java.io.File(".").absolutePath}")
        for (rel in listOf("res/drawable/modex_launch_backdrop.xml", "res/drawable-night/modex_launch_backdrop.xml")) {
            val file = java.io.File(mainDir, rel)
            assertTrue("$rel must exist", file.isFile)
            assertTrue("$rel must use radial aurora gradients", file.readText().contains("android:type=\"radial\""))
        }
        for (rel in listOf("res/values/themes.xml", "res/values-night/themes.xml")) {
            val file = java.io.File(mainDir, rel)
            assertTrue(
                "$rel must use @drawable/modex_launch_backdrop",
                file.readText().contains("@drawable/modex_launch_backdrop"),
            )
        }
        val skeletonText = java.io.File(mainDir, "java/dev/modex/ModexSkeleton.kt").readText()
        assertTrue(skeletonText.contains("deriveAccentHarmony"))
        assertTrue(skeletonText.contains("ModexUiStyle.GLASSY"))
    }

    @Test
    fun imageViewerDisablesEdgeFadeAndProtectsAllFourCorners() {
        assertFalse(resolveImageViewerEdgeFade(isImagePreview = true))
        assertTrue(resolveImageViewerEdgeFade(isImagePreview = false))

        val visible = resolveImageViewerInsetsDp(
            chromeVisible = true,
            scaffoldTopDp = 88f,
            scaffoldBottomDp = 96f,
            safeTopDp = 32f,
            safeBottomDp = 24f,
        )
        assertEquals(96f, visible.first, 0.01f)
        assertEquals(104f, visible.second, 0.01f)
        assertEquals(12f, visible.third, 0.01f)

        val visibleFallback = resolveImageViewerInsetsDp(
            chromeVisible = true,
            scaffoldTopDp = 0f,
            scaffoldBottomDp = 0f,
            safeTopDp = 32f,
            safeBottomDp = 24f,
        )
        assertEquals(96f, visibleFallback.first, 0.01f)
        assertEquals(96f, visibleFallback.second, 0.01f)
        assertEquals(12f, visibleFallback.third, 0.01f)

        val immersive = resolveImageViewerInsetsDp(
            chromeVisible = false,
            scaffoldTopDp = 88f,
            scaffoldBottomDp = 96f,
            safeTopDp = 32f,
            safeBottomDp = 24f,
        )
        assertEquals(40f, immersive.first, 0.01f)
        assertEquals(32f, immersive.second, 0.01f)
        assertEquals(8f, immersive.third, 0.01f)
    }

    @Test
    fun allChatIconsBuildValidLucideVectorsAndPopupUsesSingleSurface() {
        assertEquals(55, ChatIcon.entries.size)
        for (icon in ChatIcon.entries) {
            val vec = chatIconVector(icon)
            assertTrue("ChatIcon.$icon must contain vector nodes", vec.root.size > 0)
            assertEquals(24f, vec.viewportWidth, 0.01f)
            assertEquals(24f, vec.viewportHeight, 0.01f)
        }
        val mainDir = listOf(
            java.io.File("src/main/java/dev/modex"),
            java.io.File("app/src/main/java/dev/modex"),
            java.io.File("android/app/src/main/java/dev/modex"),
        ).first { it.isDirectory }
        val popupMenu = java.io.File(mainDir, "PopupMenu.kt").readText()
        assertTrue(
            "DropdownMenu container must be transparent so only inner Surface draws the card",
            popupMenu.contains("containerColor = Color.Transparent"),
        )
        assertTrue(
            "ModexDropdownMenu must wrap content in a single Surface",
            popupMenu.contains("Surface(\n            shape = ModexPopoverShape,"),
        )
        assertFalse(
            "AntigravityOptions mode circle must remain borderless soft-tonal",
            java.io.File(mainDir, "AntigravityOptions.kt").readText().contains(".border(chipBorder, CircleShape)"),
        )
        assertFalse(
            "WorkspaceShell OpenCode mode circle must remain borderless soft-tonal",
            java.io.File(mainDir, "WorkspaceShell.kt").readText().contains(".border(chipBorder, CircleShape)"),
        )
    }
}
