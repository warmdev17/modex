# Curated Dev Themes, Accent Override, Chat Experience Modes & First-Run Onboarding Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Ship a unified 19-theme developer catalog + 8 dual-mode accent overrides across all Android surfaces and highlighters, non-destructive Vibe Code vs Developer chat log/diff filtering, and a single-screen first-run onboarding flow without disrupting existing users or Go backends.

**Architecture:** Extend `ModexTheme.kt` via a static `ThemeCatalog.kt` registry pairing each UI `ModexPalette` (adding contrast-verified `onAccent`) and `SyntaxPalette`, backed by reactive keys in `AppPreferences` (`ModexI18n.kt`) that drive dynamic `SystemBarStyle` edge-to-edge updates in `MainActivity.kt` and complete elimination of hardcoded `Mocha.*`/hex colors. Layer non-destructive `AgentLogMode` and `DiffDisplayMode` projection inside `TranscriptDisplay.kt` (`ActivityGroup` rollup + configurable `TurnDiffSummaryCard` initial expansion), paired with a `ThemePickerSheet` + Chat Experience Settings card and first-run `WelcomeSetup` screen inside `ConnectionHome.kt`.

**Tech Stack:** Kotlin, Jetpack Compose Material 3, Android `SharedPreferences`, Gradle 8.14 / AGP 8.10.1, JUnit 4, Android Instrumentation (`Pixel_4_XL`).

**Spec:** [`docs/superpowers/specs/2026-12-14-themes-chat-experience-onboarding-design.md`](../specs/2026-12-14-themes-chat-experience-onboarding-design.md)

---

## Global Constraints

- Curated catalog of **19 themes** (**12 Dark**: `catppuccin-mocha` default, `github-dark`, `vscode-dark-plus`, `solarized-dark`, `solarized-osaka-dark`, `gruvbox-dark`, `tokyo-night`, `one-dark-pro`, `dracula`, `nord`, `rose-pine`, `oled-black`; **7 Light**: `catppuccin-latte`, `github-light`, `vscode-light-plus`, `solarized-light`, `solarized-osaka-light`, `gruvbox-light`, `rose-pine-dawn`), each synchronously providing UI palette, syntax palette, and Dark/Light system-bar polarity.
- **9 accent choices** (`theme` default + `blue`, `cyan`, `green`, `amber`, `orange`, `pink`, `purple`, `red`) with dark/light calibrated values, automatic **Plan-mode collision guard** shifting `planAccent` away from pink/magenta when accent is near pink, and WCAG `>= 4.5:1` legibility for `onAccent` (`onPrimary`).
- Zero remaining `Mocha.*` or raw non-brand UI hex colors outside `ModexTheme.kt` and `ThemeCatalog.kt`; update `DESIGN.md` to reflect the unified curated theme system while keeping flat `0dp` tonal elevation, `0.5dp` hairlines, compact `52–56dp` headers, and corner geometry intact.
- Pure view-layer `AgentLogMode` (`GROUPED` / `DETAILED` / `HIDDEN`) and `DiffDisplayMode` (`COMPACT` / `EXPANDED` / `HIDDEN`) projection in `ChatPane`; NEVER mutate canonical `ChatEntry` data and NEVER hide pending `InlineDecisionCard` approvals/questions, `PlanReviewCard`, or turn error notices. `AgentConversationScreen` (Orchestrator step drill-down) keeps full `DETAILED` traces.
- Silent upgrade bypass: existing users (with saved hosts, Cloud session, or pre-existing `"modex-app-prefs"` keys) auto-complete `onboardingCompleted = true` with `DEVELOPER` (`DETAILED` + `COMPACT`) defaults; only brand-new installs see 1-screen `WelcomeSetup`.
- Full EN + VI localization parity, `>= 48dp` touch targets, verified on `Pixel_4_XL` standard display AND `360x640dp @ 1.3x` font scale (Dark & Light).
- Every task ends with a DCO-signed commit (`git commit -s`); NEVER commit `android/app/google-services.json`. Android-only scope: zero Go (`modex-host` / `modex-cloud`) modifications.

---

## Review Focus

1. **OLED `#000000` & Light `#FFFFFF` pressed-state / `hairline` contrast:** Ensuring `pressedContainerColor` shifts smoothly without crushing OLED dark buttons to invisible black or darkening white Light cards harshly, and `hairline` differs from every tonal container (`crust`, `mantle`, `base`, `surface`) across all 19 themes — pinned by matrix tests in `ModexThemeTest` (Task 1).
2. **Plan-mode hue collision on `pink` accent & rosy themes (`rose-pine`, `dracula`):** Ensuring selecting `pink` accent (or themes with pink-leaning primary accent) automatically shifts `planAccent` to a distinct contrasting cool indigo/blue so Plan mode never blends into regular Send/active buttons — pinned in `ModexThemeTest` (Task 1).
3. **Live Light-theme switch re-tinting monochrome logos & expanded highlighters:** Ensuring `OpenAI` / `OpenCode` marks flip ink cleanly on Light themes and expanded `CommandCard` (`ToolCallText`), `AttachmentViewer` JSON (`JsonPreview`), and `PromptComposer` `reasoningColor` recompute immediately when palette/syntax changes — pinned in `ModelBrandTest`, `ToolCallTextTest`, `JsonPreviewTest` (Task 3) & Light-theme live-switch smoke (Task 7).
4. **Interleaved `command`/`web`/`file_change` streaming & safety gates in `GROUPED`/`HIDDEN`:** Ensuring work spans coalesce `command`+`web` into one `ActivityGroup` even across interleaved `file_change` items, propagate `running` and `hasError` accurately, preserve stable `rememberSaveable` expansion keys, and keep `InlineDecisionCard`/`PlanReviewCard` visible when both logs & diffs are `HIDDEN` — pinned in `TranscriptDisplayTest` (Task 4) & UI smoke (Task 7).
5. **Corrupt/unknown pref fallback & upgrade migration safety:** Ensuring unknown `theme_id`/`accent_id`/mode strings fall back safely without crashing, legacy `"language"`/`"auto_suggest_preview"`/`"send_original_media"` prefs auto-bypass onboarding with `DEVELOPER` defaults, and existing blank/seeded smokes (`UiPolishAndI18nSmoke`, `UpgradeSmoke`, `AddHostSmoke`) stay unblocked — pinned in `ModexI18nTest` (Task 2) & `UpgradeSmoke` / `ThemeAndExperienceSmoke` (Task 7).

---

## File Map

| File | Responsibility | Task |
| --- | --- | --- |
| `android/app/src/main/java/dev/modex/ThemeCatalog.kt` *(New)* | Static definitions for 19 curated Dark/Light themes, 9 dual-mode `ACCENT_PRESETS`, `resolveThemeAndSyntax()`, WCAG contrast helpers, Plan-mode hue guard | 1 |
| `android/app/src/main/java/dev/modex/ModexTheme.kt` | Add `onAccent` to `ModexPalette`, expose `LocalThemeSpec`/active `ModexTheme`, dynamic `primaryContainer`/`errorContainer`, calibrated light/dark `pressedContainerColor` | 1 |
| `android/app/src/main/java/dev/modex/ModexI18n.kt` | Add `AgentLogMode`, `DiffDisplayMode`, `ExperienceProfile` enums + `AppPreferences` fields (`themeId`, `accentId`, `agentLogMode`, `diffDisplayMode`, `onboardingCompleted`) + legacy upgrade bypass | 2 |
| `android/app/src/main/java/dev/modex/ModelBrand.kt`, `ModelPicker.kt`, `ToolCallText.kt`, `JsonPreview.kt`, `CommandCard.kt`, `MainActivity.kt`, `ModexNotifier.kt`, `AttachmentPreview.kt`, `WorkspaceShell.kt`, `ConnectionHome.kt` + 10 other `Mocha.*` files + `DESIGN.md` | Remove all hardcoded `Mocha.*`/hex colors, parameterize highlighters & `reasoningColor`, adapt `OpenAI`/`OpenCode` marks for Light mode, bind `MainActivity` `ModexTheme` + dynamic `SystemBarStyle`, sync `ModexNotifier` color, update `DESIGN.md` | 3 |
| `android/app/src/main/java/dev/modex/TranscriptDisplay.kt`, `CommandCard.kt`, `TurnDiffSummary.kt`, `ChatPane.kt`, `WorkspaceShell.kt` | Add `TranscriptDisplayItem.ActivityGroup`, mode-aware `buildTranscriptDisplayItems()`, expandable `ActivityGroupCard` pill, and `TurnDiffSummaryCard(defaultExpanded)` wiring | 4 |
| `android/app/src/main/java/dev/modex/ThemePickerSheet.kt` *(New)*, `ModexSheets.kt`, `SettingsScreen.kt` | Nullable `selected: T?` on `ModexSegmentedControl`; build `ThemePickerSheet` (live snippet preview + Dark/Light filter + 8 Accent swatches + 19 theme rows); add Appearance & Chat Experience cards to `SettingsContent` | 5 |
| `android/app/src/main/java/dev/modex/WelcomeSetup.kt` *(New)*, `ConnectionHome.kt` | Single-screen first-run onboarding (*Vibe Code* vs *Developer* cards with miniature mock previews + primary CTA) gated safely behind `!onboardingCompleted && manager.profiles.isEmpty() && cloud.session == null` | 6 |
| `android/app/src/androidTest/java/dev/modex/ThemeAndExperienceSmoke.kt` *(New)*, `TransportSmoke.kt`, `UiPolishAndI18nSmoke.kt` | End-to-end onboarding -> Vibe Code -> Light/Accent switch -> Grouped/Expanded/Hidden diff + safety gate smoke across `Pixel_4_XL` standard & `360x640dp @ 1.3x` EN/VI + screenshot inspection | 7 |

---

### Task 1: Curated Theme Catalog (19 Themes), Accent Presets & Contrast-Safe Resolution

**Files:**
- Create: `android/app/src/main/java/dev/modex/ThemeCatalog.kt`
- Modify: `android/app/src/main/java/dev/modex/ModexTheme.kt`
- Test: `android/app/src/test/java/dev/modex/ModexThemeTest.kt`

**Interfaces:**
- Produces in `ModexTheme.kt`:
  - `ModexPalette`: add `val onAccent: Color` (default computed via `contrastInkFor(accent)`), add `diffAddBg`/`diffDelBg` derived helpers.
  - `internal fun contrastRatio(a: Color, b: Color): Float`
  - `internal fun contrastInkFor(background: Color, darkCandidate: Color = Color(0xFF11111B), lightCandidate: Color = Color(0xFFFFFFFF)): Color`
- Produces in `ThemeCatalog.kt`:
  - `internal data class ModexThemeSpec(val id: String, val nameEn: String, val nameVi: String, val subtitleEn: String, val subtitleVi: String, val palette: ModexPalette, val syntax: SyntaxPalette)`
  - `internal data class AccentPreset(val id: String, val nameEn: String, val nameVi: String, val darkColor: Color, val lightColor: Color)`
  - `internal val MODEX_THEMES: List<ModexThemeSpec>` (19 entries matching spec Section 4.1.1 IDs)
  - `internal val ACCENT_PRESETS: List<AccentPreset>` (9 entries: `"theme"` + 8 colors)
  - `internal fun resolveThemeAndSyntax(themeId: String, accentId: String = "theme"): Pair<ModexPalette, SyntaxPalette>`
  - `internal fun themeSpecById(themeId: String): ModexThemeSpec`

- [ ] **Step 1: Add failing matrix & contrast tests to `android/app/src/test/java/dev/modex/ModexThemeTest.kt`**

```kotlin
@Test fun catalogCoversExactNineteenThemesAndNineAccents() {
    assertEquals(19, MODEX_THEMES.size)
    assertEquals(12, MODEX_THEMES.count { it.palette.isDark })
    assertEquals(7, MODEX_THEMES.count { !it.palette.isDark })
    assertEquals(
        listOf("theme", "blue", "cyan", "green", "amber", "orange", "pink", "purple", "red"),
        ACCENT_PRESETS.map { it.id },
    )
}

@Test fun everyThemeAndAccentPairMaintainsContrastHairlinePressedAndPlanDistinctness() {
    for (spec in MODEX_THEMES) {
        for (preset in ACCENT_PRESETS) {
            val (p, _) = resolveThemeAndSyntax(spec.id, preset.id)
            assertTrue("${spec.id}/${preset.id} onAccent", contrastRatio(p.onAccent, p.accent) >= 4.5f)
            assertTrue("${spec.id}/${preset.id} text", contrastRatio(p.text, p.base) >= 7.0f)
            assertTrue("${spec.id}/${preset.id} subtext", contrastRatio(p.subtext, p.base) >= 4.0f)
            for (c in listOf(p.crust, p.mantle, p.base, p.surface)) assertNotEquals(c, p.hairline)
            assertNotEquals(p.accent, pressedContainerColor(p.accent, p))
            assertNotEquals(p.surface, pressedContainerColor(p.surface, p))
            assertNotEquals(p.accent, p.planAccent)
            val dist = kotlin.math.abs(p.planAccent.red - p.accent.red) +
                kotlin.math.abs(p.planAccent.green - p.accent.green) +
                kotlin.math.abs(p.planAccent.blue - p.accent.blue)
            assertTrue("${spec.id}/${preset.id} plan guard dist=$dist", dist >= 0.45f)
        }
    }
    assertEquals(resolveThemeAndSyntax("catppuccin-mocha", "theme"), resolveThemeAndSyntax("missing", "bad"))
}
```

- [ ] **Step 2: Run unit test to confirm failure**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModexThemeTest --no-daemon`
Expected: FAIL (`Unresolved reference: MODEX_THEMES`, `resolveThemeAndSyntax`, etc.).

- [ ] **Step 3: Implement `ModexTheme.kt` updates & `ThemeCatalog.kt`**

1. In `ModexTheme.kt`:
   - Add `val onAccent: Color = contrastInkFor(accent)` to `ModexPalette`.
   - Implement `contrastRatio(a, b)` (WCAG 2.x relative luminance ratio `(max + 0.05f) / (min + 0.05f)`) and `contrastInkFor(background, darkCandidate, lightCandidate)`.
   - Calibrate `pressedContainerColor(color, palette)` for both Dark and Light themes so Dark accents darken, Light saturated buttons darken slightly, Dark surfaces lighten cleanly (`> surface.luminance()` per existing test), and `#FFFFFF`/Light surfaces darken smoothly (`lerp(color, palette.hairline, 0.32f)` or `lerp(color, palette.crust, 0.14f)`) without flashing black. Ensure OLED `crust = #000000` still yields a visible press shift on `crust`/`base` buttons (`if (palette.isDark && palette.base == Color.Black && color == Color.Black) lerp(color, palette.overlay, 0.28f)` etc.).
   - In `ModexTheme(...)`, derive `primaryContainer = lerp(palette.base, palette.accent, if (palette.isDark) 0.22f else 0.14f)`, `onPrimary = palette.onAccent`, `onPrimaryContainer = if (palette.isDark) palette.accent else palette.text`, `errorContainer = lerp(palette.base, palette.danger, if (palette.isDark) 0.22f else 0.14f)`, `onError = contrastInkFor(palette.danger)`, `onErrorContainer = palette.text` for both dark and light `ColorScheme`s (zero hardcoded `0xFF28384F` / `0xFF402C3C`).
2. Create `ThemeCatalog.kt`:
   - Define authentic palettes for all 19 curated themes (12 Dark + 7 Light from spec Section 4.1.1) and 9 `ACCENT_PRESETS` whose dark/light swatch colors hit `>= 4.5:1` contrast against `contrastInkFor(...)` (`light` variants sufficiently rich/deep like `#1E66F5`, `#0284C7`, `#15803D`, `#B45309`, `#C2410C`, `#BE185D`, `#7E22CE`, `#B91C1C`; `dark` variants crisp pastel/vivid like `#89B4FA`, `#38BDF8`, `#4ADE80`, `#FBBF24`, `#FB923C`, `#F472B6`, `#C084FC`, `#F87171`).
   - Tune `resolveThemeAndSyntax(themeId, accentId)`: overrides `accent`, recomputes `onAccent`, adjusts `diffAddBg`/`diffDelBg` subtly for dark vs light (`alpha = if (isDark) 0.16f else 0.14f`), and guards `planAccent` (when effective accent has high red+blue low green magenta/pink warmth — i.e., `accentId == "pink"` or theme native pink accent — set `planAccent` to a cool contrasting indigo/blue `#7AA2F7` dark / `#1D4ED8` light; otherwise use distinct magenta-pink `#F5C2E7` dark / `#BE185D` light). Update `SyntaxPalette.function` subtly only if untouched by accent? Keep `SyntaxPalette` authentic per theme!

- [ ] **Step 4: Run tests to verify PASS**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModexThemeTest --no-daemon`
Expected: PASS (`3+` tests passing, 0 failed).

- [ ] **Step 5: Commit**

```bash
git add -- android/app/src/main/java/dev/modex/ModexTheme.kt android/app/src/main/java/dev/modex/ThemeCatalog.kt android/app/src/test/java/dev/modex/ModexThemeTest.kt
git commit -s -m "feat(android): add curated 19-theme catalog, dual-mode accents, and contrast guards"
```

---

### Task 2: Appearance & Chat Experience Preferences + Legacy Upgrade Bypass

**Files:**
- Modify: `android/app/src/main/java/dev/modex/ModexI18n.kt:57-85`
- Test: `android/app/src/test/java/dev/modex/ModexI18nTest.kt`

**Interfaces:**
- Consumes from Task 1: `ThemeCatalog` IDs (`"catppuccin-mocha"`, `"theme"`), `resolveThemeAndSyntax`.
- Produces in `ModexI18n.kt`:
  - `internal enum class AgentLogMode(val code: String) { GROUPED("grouped"), DETAILED("detailed"), HIDDEN("hidden"); companion object { fun fromCode(raw: String?): AgentLogMode } }`
  - `internal enum class DiffDisplayMode(val code: String) { COMPACT("compact"), EXPANDED("expanded"), HIDDEN("hidden"); companion object { fun fromCode(raw: String?): DiffDisplayMode } }`
  - `internal enum class ExperienceProfile(val code: String) { VIBE_CODE("vibe_code"), DEVELOPER("developer"), CUSTOM("custom") }`
  - `internal fun deriveExperienceProfile(logMode: AgentLogMode, diffMode: DiffDisplayMode): ExperienceProfile`
  - `internal data class InitialExperienceBootstrap(val onboardingCompleted: Boolean, val logMode: AgentLogMode, val diffMode: DiffDisplayMode)`
  - `internal fun resolveInitialExperienceBootstrap(hasOnboardingFlag: Boolean, storedOnboardingCompleted: Boolean, hasLegacyPrefs: Boolean, storedLogCode: String?, storedDiffCode: String?): InitialExperienceBootstrap`
  - On `AppPreferences(app: Context)`:
    - Reactive Compose states: `themeId`, `accentId`, `agentLogMode`, `diffDisplayMode`, `onboardingCompleted`
    - Derived getter: `val experienceProfile: ExperienceProfile`
    - Mutators: `updateThemeId(String)`, `updateAccentId(String)`, `updateAgentLogMode(AgentLogMode)`, `updateDiffDisplayMode(DiffDisplayMode)`, `applyExperienceProfile(ExperienceProfile)`, `completeOnboarding(ExperienceProfile)` (sets `.commit()`/`apply()` cleanly; note synchronous helper or `.apply()` cleanly — provide optional `commitSync: Boolean = false` parameter on test/onboarding methods where deterministic restart matters!).
    - Note: add `fun markOnboardingCompletedIfNeeded()` called silently by `ConnectionHome` if `manager.profiles.isNotEmpty() || cloud.session != null`.

- [ ] **Step 1: Add failing preference & bootstrap tests to `android/app/src/test/java/dev/modex/ModexI18nTest.kt`**

```kotlin
@Test fun deriveExperienceProfileAndEnumFallbacks() {
    assertEquals(ExperienceProfile.VIBE_CODE, deriveExperienceProfile(AgentLogMode.GROUPED, DiffDisplayMode.COMPACT))
    assertEquals(ExperienceProfile.DEVELOPER, deriveExperienceProfile(AgentLogMode.DETAILED, DiffDisplayMode.COMPACT))
    assertEquals(ExperienceProfile.CUSTOM, deriveExperienceProfile(AgentLogMode.GROUPED, DiffDisplayMode.EXPANDED))
    assertEquals(ExperienceProfile.CUSTOM, deriveExperienceProfile(AgentLogMode.HIDDEN, DiffDisplayMode.HIDDEN))
    assertEquals(AgentLogMode.DETAILED, AgentLogMode.fromCode("unknown"))
    assertEquals(DiffDisplayMode.COMPACT, DiffDisplayMode.fromCode(null))
}

@Test fun bootstrapBypassRulesSeparateFreshInstallsFromUpgradingUsers() {
    val fresh = resolveInitialExperienceBootstrap(
        hasOnboardingFlag = false,
        storedOnboardingCompleted = false,
        hasLegacyPrefs = false,
        storedLogCode = null,
        storedDiffCode = null,
    )
    assertEquals(InitialExperienceBootstrap(onboardingCompleted = false, AgentLogMode.DETAILED, DiffDisplayMode.COMPACT), fresh)

    val upgrade = resolveInitialExperienceBootstrap(
        hasOnboardingFlag = false,
        storedOnboardingCompleted = false,
        hasLegacyPrefs = true,
        storedLogCode = null,
        storedDiffCode = null,
    )
    assertEquals(InitialExperienceBootstrap(onboardingCompleted = true, AgentLogMode.DETAILED, DiffDisplayMode.COMPACT), upgrade)

    val restored = resolveInitialExperienceBootstrap(
        hasOnboardingFlag = true,
        storedOnboardingCompleted = true,
        hasLegacyPrefs = true,
        storedLogCode = "grouped",
        storedDiffCode = "hidden",
    )
    assertEquals(InitialExperienceBootstrap(onboardingCompleted = true, AgentLogMode.GROUPED, DiffDisplayMode.HIDDEN), restored)
}
```

- [ ] **Step 2: Run test to verify failure**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModexI18nTest --no-daemon`
Expected: FAIL (`Unresolved reference: AgentLogMode`, `resolveInitialExperienceBootstrap`, etc.).

- [ ] **Step 3: Implement enums, bootstrap resolver, and `AppPreferences` persistence in `ModexI18n.kt`**

Ensure legacy key check inspects `store.contains("language") || store.contains("auto_suggest_preview") || store.contains("send_original_media")`, and on `hasLegacyPrefs && !store.contains("onboarding_completed")`, persists `"onboarding_completed" = true` immediately so deleting hosts later never replays onboarding. Also normalize `themeId` / `accentId` cleanly through `themeSpecById(raw).id` / valid preset ID fallback.

- [ ] **Step 4: Run test to verify PASS**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModexI18nTest --no-daemon`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- android/app/src/main/java/dev/modex/ModexI18n.kt android/app/src/test/java/dev/modex/ModexI18nTest.kt
git commit -s -m "feat(android): add theme/chat-experience AppPreferences and legacy upgrade guard"
```

---

### Task 3: Full Token Migration, Light-Safe Brands/Highlighters, Dynamic System Bars & `DESIGN.md` Update

**Files:**
- Modify: `ModelBrand.kt`, `ModelPicker.kt`, `ToolCallText.kt`, `JsonPreview.kt`, `CommandCard.kt`, `AttachmentPreview.kt`, `WorkspaceShell.kt`, `MainActivity.kt`, `ModexNotifier.kt`, `ConnectionHome.kt`, `ReferencePicker.kt`, `RemoteFilePicker.kt`, `InlineDecisionCard.kt`, `AntigravityOptions.kt`, `AgentActivitySheet.kt`, `ActivityList.kt`, `Goal.kt`, `AccountScreen.kt`, `TranscriptScrollControls.kt`, `PopupMenu.kt`, `DESIGN.md`
- Test: `android/app/src/test/java/dev/modex/ModelBrandTest.kt`, `android/app/src/test/java/dev/modex/ToolCallTextTest.kt`, `android/app/src/test/java/dev/modex/JsonPreviewTest.kt`

**Interfaces:**
- Consumes from Tasks 1–2: `resolveThemeAndSyntax(themeId, accentId)`, `ACCENT_PRESETS`, `AppPreferences.themeId`, `AppPreferences.accentId`, `LocalModexPalette`, `LocalSyntaxPalette`.
- Produces / Updates:
  - `ModelBrand.kt`: `modelLogoTint(brand: ModelBrand, fallback: Color, isDark: Boolean = true): Color`, `agentLogoTint(agent: String, requested: Color?, fallback: Color, isDark: Boolean = true): Color` — passes `LocalModexPalette.current.isDark` inside `ModelLogo` and `AgentBadge` composables; returns light-safe dark ink (`Color(0xFF1F2328)` / `Color(0xFF1E293B)`) when `!isDark` for `OpenAI` and `OPENCODE_AGENT`.
  - `ModelPicker.kt`: `reasoningColor(effort: String, palette: ModexPalette = CatppuccinMochaPalette, syntax: SyntaxPalette = CatppuccinMochaSyntax): Color` — pass `LocalModexPalette.current` & `LocalSyntaxPalette.current` at `ModelPicker.kt:238` and `WorkspaceShell.kt:1401`.
  - `ToolCallText.kt`: `commandSummary(command: String, running: Boolean, palette: ModexPalette = CatppuccinMochaPalette, syntax: SyntaxPalette = CatppuccinMochaSyntax)`, `styledToolCommand(command: String, palette: ModexPalette = CatppuccinMochaPalette, syntax: SyntaxPalette = CatppuccinMochaSyntax)`, `styledFileDiff(diff: String, palette: ModexPalette = CatppuccinMochaPalette, syntax: SyntaxPalette = CatppuccinMochaSyntax)`, `styledToolOutput(output: String, palette: ModexPalette = CatppuccinMochaPalette, syntax: SyntaxPalette = CatppuccinMochaSyntax)` reading `syntax.function`, `syntax.string`, `syntax.number`, `syntax.keyword`, `syntax.diffAdd`, `syntax.diffDel`, `syntax.diffHunk`, `palette.subtext` instead of `green`/`peach`/`mauve`/`Mocha.*`. Wire `CommandCard.kt` `remember`/`LaunchedEffect` keys to `(entry..., palette, syntax)`!
  - `JsonPreview.kt`: `jsonPreview(source: String, palette: ModexPalette = CatppuccinMochaPalette, syntax: SyntaxPalette = CatppuccinMochaSyntax)` wired in `AttachmentPreview.kt:162` (under `LaunchedEffect(file.path, revision, palette, syntax)`).
  - `MainActivity.kt`: compute `(activePalette, activeSyntax) = resolveThemeAndSyntax(app.appPrefs.themeId, app.appPrefs.accentId)`; apply `SideEffect` calling `enableEdgeToEdge(...)` with `SystemBarStyle.dark(activePalette.base.toArgb())` when `activePalette.isDark` else `SystemBarStyle.light(activePalette.base.toArgb(), activePalette.mantle.toArgb())`; pass `ModexTheme(palette = activePalette, syntax = activeSyntax)`.
  - `ModexNotifier.kt`: read effective `accent.toArgb()` via `resolveThemeAndSyntax(appPrefs.themeId, appPrefs.accentId).first.accent.toArgb()` instead of hardcoded `0xFF89B4FA.toInt()` (keep `appPrefs` lazy-safe in constructor/notifier helper!).

- [ ] **Step 1: Add failing light-theme & custom-palette tests to `ModelBrandTest.kt`, `ToolCallTextTest.kt`, and `JsonPreviewTest.kt`**

```kotlin
// ModelBrandTest.kt
@Test fun monochromeBrandLogosAdaptInkForLightThemes() {
    val lightOpenAi = modelLogoTint(ModelBrand.OpenAI, Color.Black, isDark = false)
    val lightCodex = agentLogoTint(CODEX_AGENT, Color.Black, Color.Black, isDark = false)
    val lightOpenCode = agentLogoTint(OPENCODE_AGENT, Color.Black, Color.Black, isDark = false)
    assertTrue(lightOpenAi.luminance() < 0.15f)
    assertTrue(lightCodex.luminance() < 0.15f)
    assertTrue(lightOpenCode.luminance() < 0.15f)
    assertEquals(lightCodex.copy(alpha = 0.5f), agentLogoTint(CODEX_AGENT, Color.Black.copy(alpha = 0.5f), Color.Black, isDark = false))
}

// ToolCallTextTest.kt / JsonPreviewTest.kt
val (lightPal, lightSyn) = resolveThemeAndSyntax("github-light")
assertTrue(styledFileDiff("-old\n+new", lightPal, lightSyn).spanStyles.any { it.item.color == lightSyn.diffAdd })
assertTrue(jsonPreview("{\"a\":1}", lightPal, lightSyn).spanStyles.any { it.item.color == lightSyn.number })
```

- [ ] **Step 2: Run targeted unit tests to confirm failure**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModelBrandTest --tests dev.modex.ToolCallTextTest --tests dev.modex.JsonPreviewTest --no-daemon`
Expected: FAIL (`Too many arguments` for `isDark`, `palette`, `syntax`).

- [ ] **Step 3: Parameterize utilities, migrate all 16 `Mocha.*` files, update `MainActivity`, `ModexNotifier`, and `DESIGN.md`**

1. Update `ModelBrand.kt`, `ModelPicker.kt`, `ToolCallText.kt`, `JsonPreview.kt`, `CommandCard.kt`, `AttachmentPreview.kt`, `WorkspaceShell.kt`, `ModexNotifier.kt`, `MainActivity.kt`.
2. Migrate every `Mocha.*` reference in the remaining files (`ConnectionHome.kt`, `ReferencePicker.kt`, `RemoteFilePicker.kt`, `InlineDecisionCard.kt`, `AntigravityOptions.kt`, `AgentActivitySheet.kt`, `ActivityList.kt`, `Goal.kt`, `AccountScreen.kt`, `TranscriptScrollControls.kt`, `PopupMenu.kt`, `CommandCard.kt`, etc.) to `LocalModexPalette.current` / `LocalSyntaxPalette.current`. Note anywhere solid `ButtonDefaults.buttonColors(containerColor = palette.accent)` had `contentColor = Mocha.Base` / `palette.base` (e.g. `ConnectionHome.kt` `Add host`, `ChatPane.kt` `New chat`, etc.), use `palette.onAccent` so custom accents and Light themes stay accessible!
3. Update `DESIGN.md`: document Catppuccin Mocha as default alongside the 19-theme Dark/Light catalog & dual-mode Accent override + dynamic `SystemBarStyle` rule while preserving flat `0dp` tonal layering and layout invariants.

- [ ] **Step 4: Run unit tests, lint, AND source grep regression check**

Run:
```bash
! grep -rn "Mocha\." android/app/src/main/java/dev/modex/ --exclude="ModexTheme.kt" --exclude="ThemeCatalog.kt"
./gradlew :app:testDebugUnitTest --tests dev.modex.ModelBrandTest --tests dev.modex.ToolCallTextTest --tests dev.modex.JsonPreviewTest --tests dev.modex.ModexThemeTest --no-daemon
./gradlew :app:lintDebug --no-daemon
```
Expected: grep outputs NOTHING (`exit 0`), all unit tests PASS, `lintDebug` 0 errors.

- [ ] **Step 5: Commit**

```bash
git add -- DESIGN.md android/app/src/main/java/dev/modex/ android/app/src/test/java/dev/modex/ModelBrandTest.kt android/app/src/test/java/dev/modex/ToolCallTextTest.kt android/app/src/test/java/dev/modex/JsonPreviewTest.kt
git commit -s -m "refactor(android): migrate hardcoded Mocha tokens to dynamic palettes and update DESIGN.md"
```

---

### Task 4: Non-Destructive Chat Experience Projection (`ActivityGroup` Rollup & `DiffDisplayMode`)

**Files:**
- Modify: `android/app/src/main/java/dev/modex/TranscriptDisplay.kt`
- Modify: `android/app/src/main/java/dev/modex/CommandCard.kt`
- Modify: `android/app/src/main/java/dev/modex/TurnDiffSummary.kt:199-307`
- Modify: `android/app/src/main/java/dev/modex/ChatPane.kt:54-368`
- Modify: `android/app/src/main/java/dev/modex/WorkspaceShell.kt:657-670`
- Test: `android/app/src/test/java/dev/modex/TranscriptDisplayTest.kt`

**Interfaces:**
- Consumes from Task 2: `AgentLogMode`, `DiffDisplayMode`, `AppPreferences.agentLogMode`, `AppPreferences.diffDisplayMode`.
- Produces in `TranscriptDisplay.kt`:
  - `TranscriptDisplayItem.ActivityGroup(override val key: String, val entries: List<ChatEntry>, val running: Boolean, val hasError: Boolean) : TranscriptDisplayItem()` (with `val errorCount: Int` helper)
  - `internal fun buildTranscriptDisplayItems(timeline: List<ChatEntry>, agentLogMode: AgentLogMode = AgentLogMode.DETAILED, diffDisplayMode: DiffDisplayMode = DiffDisplayMode.COMPACT): List<TranscriptDisplayItem>`
- Produces in `CommandCard.kt` & `TurnDiffSummary.kt`:
  - `@Composable internal fun ActivityGroupCard(group: TranscriptDisplayItem.ActivityGroup)` (expands in-place via `rememberSaveable(group.key)` showing underlying `CommandCard` items)
  - `TurnDiffSummaryCard(..., defaultExpanded: Boolean = false)` (keys BOTH `expanded` via `rememberSaveable(summary.key, defaultExpanded) { mutableStateOf(defaultExpanded) }` and `fileExpanded` via `rememberSaveable(summary.key, file.path, defaultExpanded) { mutableStateOf(defaultExpanded || summary.files.size == 1) }` so switching `DiffDisplayMode` to `EXPANDED` opens multi-file diffs cleanly)

- [ ] **Step 1: Add failing grouping & visibility tests to `android/app/src/test/java/dev/modex/TranscriptDisplayTest.kt`**

```kotlin
@Test fun groupedModeCoalescesWorkSpanAcrossInterleavedEditsAndPropagatesErrors() {
    val you = ChatEntry("u1", "You", "Fix bug", turnId = "t1")
    val cmd1 = ChatEntry("c1", "command", "", status = "completed", command = "Read a.kt", turnId = "t1")
    val fc1 = ChatEntry("fc1", "file_change", "+a", status = "completed", command = "a.kt", turnId = "t1")
    val cmd2 = ChatEntry("c2", "command", "", status = "failed", command = "gradle test", exitCode = 1, turnId = "t1")
    val fc2 = ChatEntry("fc2", "file_change", "+b", status = "completed", command = "b.kt", turnId = "t1")
    val answer = ChatEntry("a1", "Assistant", "Done.", turnId = "t1")

    val grouped = buildTranscriptDisplayItems(listOf(you, cmd1, fc1, cmd2, fc2, answer), AgentLogMode.GROUPED, DiffDisplayMode.COMPACT)
    assertEquals(4, grouped.size)
    val grp = grouped[1] as TranscriptDisplayItem.ActivityGroup
    assertEquals(listOf("c1", "c2"), grp.entries.map { it.id })
    assertFalse(grp.running)
    assertTrue(grp.hasError)
    assertEquals(1, grp.errorCount)
    assertTrue(grouped[2] is TranscriptDisplayItem.DiffSummary)
    assertEquals(2, (grouped[2] as TranscriptDisplayItem.DiffSummary).summary.files.size)
}

@Test fun hiddenModeOmitsWorkLogsAndDiffsWhileKeepingConversationEntries() {
    val timeline = listOf(
        ChatEntry("u1", "You", "Check status", turnId = "t1"),
        ChatEntry("c1", "command", "", status = "completed", command = "git status", turnId = "t1"),
        ChatEntry("fc1", "file_change", "+x", status = "completed", command = "a.kt", turnId = "t1"),
        ChatEntry("a1", "Assistant", "All clean.", turnId = "t1"),
    )
    val bothHidden = buildTranscriptDisplayItems(timeline, AgentLogMode.HIDDEN, DiffDisplayMode.HIDDEN)
    assertEquals(listOf("u1", "a1"), bothHidden.map { (it as TranscriptDisplayItem.Entry).entry.id })

    val logHiddenKeepDiff = buildTranscriptDisplayItems(timeline, AgentLogMode.HIDDEN, DiffDisplayMode.COMPACT)
    assertEquals(3, logHiddenKeepDiff.size)
    assertTrue(logHiddenKeepDiff[1] is TranscriptDisplayItem.DiffSummary)
}
```

- [ ] **Step 2: Run tests to verify failure**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.TranscriptDisplayTest --no-daemon`
Expected: FAIL (`Too many arguments for buildTranscriptDisplayItems` / `Unresolved reference: ActivityGroup`).

- [ ] **Step 3: Implement `ActivityGroup` projection, `ActivityGroupCard`, `TurnDiffSummaryCard(defaultExpanded)`, and wire `WorkspaceShell` + `ChatPane`**

1. `TranscriptDisplay.kt`: preserve exact existing `DETAILED + COMPACT` path so all existing `TranscriptDisplayTest` assertions pass identically; in `GROUPED`, batch each work span's `command`+`web` into one `ActivityGroup` (stable key based on first member entry ID/turn so streaming more steps into the same span preserves key & expansion state!), followed by one `DiffSummary` for completed `file_change` entries (unless `diffDisplayMode == HIDDEN`, while any active `status == "inProgress"` `file_change` stays unhidden or inside live group if running).
2. `CommandCard.kt`: implement `ActivityGroupCard` using `LocalModexPalette.current`, `>= 48dp` row height, concise EN/VI step count & error badge, and in-place expansion listing `CommandCard(entry)` for each member.
3. `TurnDiffSummary.kt` & `ChatPane.kt`: add `diffDisplayMode: DiffDisplayMode = DiffDisplayMode.COMPACT` to `ChatPane` and `defaultExpanded = diffDisplayMode == DiffDisplayMode.EXPANDED` to `TurnDiffSummaryCard`; handle `TranscriptDisplayItem.ActivityGroup` branch cleanly in `ChatPane`'s `LazyColumn`.
4. `WorkspaceShell.kt`: read `(appPrefs?.agentLogMode ?: AgentLogMode.DETAILED)` and `(appPrefs?.diffDisplayMode ?: DiffDisplayMode.COMPACT)` into both `displayItems` and `jumpedDisplayItems`, passing `diffDisplayMode` to `ChatPane`. Leave `AgentConversationScreen` strictly `DETAILED`.

- [ ] **Step 4: Run tests & compile check**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.TranscriptDisplayTest --tests dev.modex.TurnDiffSummaryTest --tests dev.modex.ThinkingTimelineTest --no-daemon`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add -- android/app/src/main/java/dev/modex/TranscriptDisplay.kt android/app/src/main/java/dev/modex/CommandCard.kt android/app/src/main/java/dev/modex/TurnDiffSummary.kt android/app/src/main/java/dev/modex/ChatPane.kt android/app/src/main/java/dev/modex/WorkspaceShell.kt android/app/src/test/java/dev/modex/TranscriptDisplayTest.kt
git commit -s -m "feat(android): add non-destructive ActivityGroup rollup and diff visibility modes"
```

---

### Task 5: `ThemePickerSheet` & Settings Appearance + Chat Experience Cards

**Files:**
- Create: `android/app/src/main/java/dev/modex/ThemePickerSheet.kt`
- Modify: `android/app/src/main/java/dev/modex/ThemeCatalog.kt`, `android/app/src/main/java/dev/modex/ModexSheets.kt:141-208` (`selected: T?` on `ModexSegmentedControl` so `CUSTOM` shows neither preset selected), `android/app/src/main/java/dev/modex/SettingsScreen.kt`
- Test: `android/app/src/test/java/dev/modex/ModexThemeTest.kt`

**Interfaces:**
- Consumes from Tasks 1–2: `MODEX_THEMES`, `ACCENT_PRESETS`, `resolveThemeAndSyntax`, `AppPreferences.themeId`, `accentId`, `agentLogMode`, `diffDisplayMode`, `experienceProfile`, `updateThemeId`, `updateAccentId`, `applyExperienceProfile`, `updateAgentLogMode`, `updateDiffDisplayMode`.
- Produces in `ThemeCatalog.kt`:
  - `internal enum class ThemePickerFilter { ALL, DARK, LIGHT }`
  - `internal fun filterThemes(filter: ThemePickerFilter): List<ModexThemeSpec>`
- Produces in `ThemePickerSheet.kt`:
  - `@Composable internal fun ThemePickerSheet(selectedThemeId: String, selectedAccentId: String, onSelectTheme: (String) -> Unit, onSelectAccent: (String) -> Unit, onDismiss: () -> Unit)`
- Updates in `ModexSheets.kt`:
  - Change `selected: T` parameter on `ModexSegmentedControl` to `selected: T?` (`val isSelected = selected != null && value == selected`, source-compatible with every existing caller!).

- [ ] **Step 1: Add failing `ThemePickerFilter` test to `android/app/src/test/java/dev/modex/ModexThemeTest.kt`**

```kotlin
@Test fun filterThemesPartitionsDarkAndLightCatalogAccurately() {
    assertEquals(19, filterThemes(ThemePickerFilter.ALL).size)
    assertEquals(12, filterThemes(ThemePickerFilter.DARK).size)
    assertEquals(7, filterThemes(ThemePickerFilter.LIGHT).size)
    assertTrue(filterThemes(ThemePickerFilter.DARK).all { it.palette.isDark })
    assertTrue(filterThemes(ThemePickerFilter.LIGHT).none { it.palette.isDark })
}
```

- [ ] **Step 2: Run test to verify failure**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModexThemeTest --no-daemon`
Expected: FAIL (`Unresolved reference: ThemePickerFilter`).

- [ ] **Step 3: Implement `filterThemes`, `ThemePickerSheet.kt`, nullable `ModexSegmentedControl`, and Settings cards**

1. Add `ThemePickerFilter` + `filterThemes` to `ThemeCatalog.kt`, update `ModexSegmentedControl` (`selected: T?`) in `ModexSheets.kt`, and implement `ThemePickerSheet` inside `ModexBottomSheet`:
   - Live mini preview card at top (`ModexTheme(previewPalette, previewSyntax)` showing syntax-highlighted snippet + `+1 / -1` diff line + small `Primary` pill button updating instantaneously on selection).
   - `ModexSegmentedControl` Dark/Light filter (`All | Dark | Light` / `Tất cả | Tối | Sáng`).
   - `Accent` swatch `FlowRow` (9 items: `Theme` pill + 8 circular `>= 48dp` hit-target dots using `semantics { contentDescription = ...; selected = ... }`).
   - Scrollable `LazyColumn` of theme rows (each `>= 52dp`, showing 4-dot mini swatch `[base, surface, accent, keyword]`, localized name, subtle `Dark`/`Light` tag, and check mark when active).
2. Add two cards in `SettingsContent` (`SettingsScreen.kt`, right after Language card):
   - **Appearance & Code** (`Giao diện & Mã nguồn`): displays current `<Theme Name> · <Accent Name>` via `ModexPickerButton` (`>= 48dp`) with 4-dot live preview badge -> opens `ThemePickerSheet`.
   - **Chat Experience** (`Trải nghiệm chat`): title row with optional `Custom` (`Tùy chỉnh`) badge when `appPrefs.experienceProfile == ExperienceProfile.CUSTOM`; 2-option preset `ModexSegmentedControl` (`Vibe Code` / `Developer` with `selected = profile.takeUnless { it == ExperienceProfile.CUSTOM }`); **Agent logs** (`Log agent`) 3-option `ModexSegmentedControl` (`Grouped` / `Detailed` / `Hidden`); **Code diffs** (`Xem Diff`) 3-option `ModexSegmentedControl` (`Compact` / `Expanded` / `Hidden`). Compact `12dp`–`14sp` labels (`compact = true`) so narrow `320–360dp @ 1.3x` fits every 3-way control without awkward truncation.

- [ ] **Step 4: Run unit tests, compile debug & release Kotlin, and lint**

Run: `./gradlew :app:testDebugUnitTest :app:lintDebug --no-daemon`
Expected: PASS, 0 lint errors.

- [ ] **Step 5: Commit**

```bash
git add -- android/app/src/main/java/dev/modex/ThemePickerSheet.kt android/app/src/main/java/dev/modex/ModexSheets.kt android/app/src/main/java/dev/modex/SettingsScreen.kt android/app/src/main/java/dev/modex/ThemeCatalog.kt android/app/src/test/java/dev/modex/ModexThemeTest.kt
git commit -s -m "feat(android): add ThemePickerSheet with live preview, accent swatches, and Settings Chat Experience card"
```

---

### Task 6: First-Run Onboarding (`WelcomeSetup`) & `ConnectionHome` Integration

**Files:**
- Create: `android/app/src/main/java/dev/modex/WelcomeSetup.kt`
- Modify: `android/app/src/main/java/dev/modex/ConnectionHome.kt`
- Test: unit helper test in `ModexI18nTest.kt` (`shouldShowWelcomeSetup(...)`) + `:app:testDebugUnitTest :app:lintDebug`

**Interfaces:**
- Consumes from Task 2: `AppPreferences.onboardingCompleted`, `AppPreferences.completeOnboarding(ExperienceProfile)`.
- Produces in `WelcomeSetup.kt`:
  - `internal fun shouldShowWelcomeSetup(onboardingCompleted: Boolean, hostCount: Int, hasCloudSession: Boolean): Boolean`
  - `@Composable internal fun WelcomeSetupScreen(initialProfile: ExperienceProfile = ExperienceProfile.VIBE_CODE, onComplete: (ExperienceProfile) -> Unit)`

- [ ] **Step 1: Add failing gate predicate test to `ModexI18nTest.kt`**

```kotlin
@Test fun shouldShowWelcomeSetupOnlyOnGenuineFirstInstallWithNoHostsOrSession() {
    assertTrue(shouldShowWelcomeSetup(onboardingCompleted = false, hostCount = 0, hasCloudSession = false))
    assertFalse(shouldShowWelcomeSetup(onboardingCompleted = true, hostCount = 0, hasCloudSession = false))
    assertFalse(shouldShowWelcomeSetup(onboardingCompleted = false, hostCount = 1, hasCloudSession = false))
    assertFalse(shouldShowWelcomeSetup(onboardingCompleted = false, hostCount = 0, hasCloudSession = true))
}
```

- [ ] **Step 2: Run test to verify failure**

Run: `./gradlew :app:testDebugUnitTest --tests dev.modex.ModexI18nTest --no-daemon`
Expected: FAIL (`Unresolved reference: shouldShowWelcomeSetup`).

- [ ] **Step 3: Implement `WelcomeSetup.kt` & wire into `ConnectionHome.kt`**

1. Implement `WelcomeSetupScreen` in `WelcomeSetup.kt` respecting `DESIGN.md` & `320–360dp @ 1.3x`:
   - `palette.base` full-screen container with `safeDrawingPadding()`, vertically scrollable body + pinned bottom full-width `Button` (`Continue` / `Tiếp tục`, `heightIn(min = 48.dp)`).
   - Compact `titleMedium` greeting (`Choose your chat style` / `Chọn phong cách trò chuyện`) + 1 short bilingual caption explaining settings & themes can be adjusted anytime in Settings.
   - Two flat-tonal `mantle` cards (`12dp` radius, `0.5dp` hairline unselected, `1.5dp` `palette.accent` border + primary-tinted pill when selected, `>= 48dp` clickable):
     - **Vibe Code** *(pre-selected default)*: concise copy + miniature 2-row chat preview card showing compact `Worked · 4 steps` + `Changed 2 files +18 -4` pill + Assistant message.
     - **Developer** (*Kỹ thuật*): concise copy + miniature preview showing `Ran gradle test`, `Explored · Read 3 files`, `Changed 2 files +18 -4` + Assistant message.
2. Wire into `ConnectionHome.kt`:
   - Run `LaunchedEffect(manager.profiles.size, cloud.session)` calling `if (manager.profiles.isNotEmpty() || cloud.session != null) appPrefs.markOnboardingCompletedIfNeeded()`.
   - When `shouldShowWelcomeSetup(appPrefs.onboardingCompleted, manager.profiles.size, cloud.session != null)` and no `profile != null && opened.isNotBlank()`, render `WelcomeSetupScreen` (`onComplete = { chosen -> appPrefs.completeOnboarding(chosen) }`) cleanly before showing the `Scaffold` (`Hosts/Activity/Account/Settings`).

- [ ] **Step 4: Run unit tests, compile & lint**

Run: `./gradlew :app:testDebugUnitTest :app:lintDebug --no-daemon`
Expected: PASS, 0 lint errors.

- [ ] **Step 5: Commit**

```bash
git add -- android/app/src/main/java/dev/modex/WelcomeSetup.kt android/app/src/main/java/dev/modex/ConnectionHome.kt android/app/src/test/java/dev/modex/ModexI18nTest.kt
git commit -s -m "feat(android): add single-screen first-run onboarding for Vibe Code vs Developer setup"
```

---

### Task 7: End-to-End Smoke Suite, Light/Dark + `360x640dp @ 1.3x` Visual Verification & Full Release Gate

**Files:**
- Create: `android/app/src/androidTest/java/dev/modex/ThemeAndExperienceSmoke.kt`
- Modify: `android/app/src/androidTest/java/dev/modex/TransportSmoke.kt` (register `-e preview theme-experience`)
- Modify: `android/app/src/androidTest/java/dev/modex/UiPolishAndI18nSmoke.kt:82-95` (ensure `restorePrefs()` restores `onboardingCompleted`, `themeId`, `accentId`, `agentLogMode`, `diffDisplayMode` cleanly so sibling smokes never leak!)
- Test / Artifact Check: full unit + lint + signed APK verification + `Pixel_4_XL` release & `360x640dp @ 1.3x` smokes + PNG screenshot audit

- [ ] **Step 1: Implement `ThemeAndExperienceSmoke.kt` and wire into `TransportSmoke.kt`**

Smoke covers end-to-end flows with screenshot capture (`-e capture_screenshots true`):
1. Fresh install (`appPrefs` cleared with 0 hosts): launch `WelcomeSetupScreen` -> verify *Vibe Code* selected by default -> toggle to *Developer* and back to *Vibe Code* -> tap `Continue` -> verify `appPrefs.onboardingCompleted == true`, `agentLogMode == GROUPED`, `diffDisplayMode == COMPACT`, and `Hosts` screen is visible (`welcome-onboarding.png`).
2. Open Settings -> tap Appearance `Theme` picker -> filter `Light` -> select **GitHub Light** -> tap **Pink** accent swatch -> verify `resolveThemeAndSyntax("github-light", "pink")` sets `isDark == false`, contrasting `onAccent`, and shifted `planAccent` (`theme-picker-light.png`). Verify Settings reflects updated palette cleanly (`settings-light-experience.png`).
3. Render `ChatPane` fixture containing `[You, command1 (completed), web1 (failed, exitCode=1), file_change1, Assistant, pending InlineDecisionCard (file_change approval), PlanReviewCard]`:
   - In `GROUPED + COMPACT` (`Vibe Code`): assert `Worked · 2 steps` summary pill & `1 failed` indicator exist and `Ran` individual card text is collapsed; tap summary pill -> expands in-place revealing underlying command rows (`chat-vibe-grouped-light.png`, `chat-vibe-expanded.png`).
   - Switch to `EXPANDED` diff -> assert unified diff hunk/lines (`parseUnifiedDiffRows` lines) auto-visible without tapping (`chat-diff-expanded.png`).
   - Switch to `HIDDEN + HIDDEN` -> assert completed command & `Changed 1 file` summary omit while **both** `InlineDecisionCard` and `PlanReviewCard` remain visible and clickable (`chat-hidden-gates-safe.png`).

- [ ] **Step 2: Build Debug & Release APKs + `androidTest` APKs (using ephemeral `.privates/google-services.json` under `EXIT` trap)**

Ensure zero concurrent Gradle processes run against `android/app/build/`, verify `verify_release_apk.py` and `aapt2 dump resources` (`modex-cloud-fcm`), assert `:app:testDebugUnitTest`, `:app:testReleaseUnitTest`, `:app:lintDebug`, and `:app:lintRelease` all pass with 0 skipped/failed/errors, and delete `google-services.json` cleanly via trap.

- [ ] **Step 3: Execute `Pixel_4_XL` Standard Release & `360x640dp @ 1.3x` Narrow-Screen Smokes + Inspect PNGs**

With emulator `EXIT` trap resetting `wm size`/`wm density`/`font_scale 1.0`:
1. Encrypted upgrade (`.modex/previews/modex-0.1.0-dev.89.apk` -> new build, seeding `versionCode 140` encrypted host state and asserting upgraded user skips onboarding and defaults to `DETAILED + COMPACT`) + cold launch (`Status: ok`).
2. Standard display signed release smokes: `theme-experience`, `ui-polish-i18n`, `checkpoints`, `sidebar-markdown`, `orchestrator-phase4b`, `account-tab` -> all `INSTRUMENTATION_CODE: -1`.
3. `360x640dp @ 1.3x` (`wm size 720x1280`, `wm density 320`, `font_scale 1.3`) debug + screenshots (both EN and VI locales as needed, Dark OLED + Light GitHub): pull PNGs via `adb exec-out run-as dev.modex` and visually inspect EVERY captured PNG (`welcome-onboarding.png`, `theme-picker-light.png`, `settings-light-experience.png`, `chat-vibe-grouped-light.png`, `chat-diff-expanded.png`, `chat-hidden-gates-safe.png`) via `read_file` confirming zero text clipping, high contrast, crisp hairlines, and `>= 48dp` controls.

- [ ] **Step 4: Commit smoke tests & clean verify**

```bash
git add -- android/app/src/androidTest/java/dev/modex/ThemeAndExperienceSmoke.kt android/app/src/androidTest/java/dev/modex/TransportSmoke.kt android/app/src/androidTest/java/dev/modex/UiPolishAndI18nSmoke.kt
git commit -s -m "test(android): verify curated themes, chat experience modes, onboarding, and light/dark UI"
```

Verify `git status --short` clean and zero `android/app/google-services.json` anywhere before requesting whole-branch Pro code review.
