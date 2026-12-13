# Curated Dev Themes, Accent Override, Chat Experience Modes & First-Run Onboarding

- **Date:** 2026-12-14
- **Status:** Draft for Builder Check & User Approval (Approach A: Quiet Cockpit)
- **Target Scope:** Android client (`dev.modex`) + `DESIGN.md` update (zero `modex-host` / `modex-cloud` protocol changes)

---

## 1. Intent & Why

Modex serves two distinct workflows on the same mobile screen:

1. **Vibe Coders** want to stay at outcome altitude — prompt, check compact results, inspect Live Preview, and approve critical gates — without scrolling through walls of `Ran …`, `Explored · Read …`, `exit 0` command cards and auto-expanded diff hunks after every turn.
2. **Developers / Technical Users** rely on full tool execution traces, live command logs, and inline code diffs to verify what the coding agent actually ran and changed.
3. **Visual Comfort & Personalization:** Coders live in iconic editor themes across dark rooms and bright daylight. Modex already isolates surfaces (`LocalModexPalette`) and code tokens (`LocalSyntaxPalette`), but still ships only Catppuccin Mocha while 16+ files hardcode `Mocha.*` and hex literals.

Choosing a preset during first-run onboarding configures sane defaults immediately without locking anyone in, while a unified **Theme + Accent** library lets users re-skin the entire cockpit (UI surfaces, syntax highlighting, diffs, JSON previews, tool cards, and Android system bars) in one tap.

---

## 2. Goals, Non-Goals & Anti-Goals

### Goals
- **Unified Curated Dev Theme Catalog (19 themes: 12 Dark + 7 Light):** Picking one theme updates UI chrome (`ModexPalette`), code/diff/tool highlighting (`SyntaxPalette`), brand-monochrome ink adaptation (`ModelBrand`), and Android edge-to-edge status/navigation bars (`SystemBarStyle`) together.
- **Optional Accent Override:** Let users keep the selected theme's signature accent (`Theme default`) or override it with one of 8 curated accents while automatically preserving WCAG text contrast and distinctness from **Plan mode** (`planAccent`).
- **Complete Token Cleanup:** Eliminate all remaining hardcoded `Mocha.*` references and inline color hexes outside `ThemeCatalog` / brand logos so Light and alternate Dark themes render cleanly without dark patches or invisible text. Update `DESIGN.md` to match.
- **Non-Destructive Chat Experience Modes:** Provide `ExperienceProfile` (`Vibe Code` / `Developer` / `Custom`), `AgentLogMode` (`GROUPED` / `DETAILED` / `HIDDEN`), and `DiffDisplayMode` (`COMPACT` / `EXPANDED` / `HIDDEN`) in `AppPreferences` and `TranscriptDisplay` without modifying stored conversation transcripts.
- **Single-Screen First-Run Onboarding (`WelcomeSetup`):** Ask new installs (*Vibe Code* vs *Developer*) once on launch before connecting a host, silently bypassing upgraded installs and existing seeded-host fixtures.
- **Bilingual & Narrow-Phone Quality:** Full EN + VI localization parity and `>= 48 dp` touch targets verified at both standard density and `360x640dp @ 1.3x` font scale.

### Non-Goals
- Arbitrary RGB/HSL/hex custom color pickers or user-editable JSON theme import/export.
- Separate syntax-highlighting theme selector (UI + syntax remain unified per user decision).
- Per-session chat visibility toggles inside `SessionConfigSheet` (Approach B rejected).
- Code font-size sliders or diff line-number visibility toggles (Approach C rejected).
- Any Go backend (`modex-host`, `modex-cloud`), protocol, or CLI changes.

### Anti-Goals
- **Never hide safety/interactive gates:** Pending approvals (`InlineDecisionCard`), queued questions, `PlanReviewCard`, and explicit turn error banners must remain 100% visible under every `AgentLogMode` and `DiffDisplayMode` setting (including `HIDDEN`).
- **Never mutate canonical chat data:** Hiding or grouping work entries is strictly a pure view-layer projection; switching back to `DETAILED` restores full history immediately.
- **Never nag upgrading users:** Existing installs with saved hosts or pre-existing preferences must never be ambushed with onboarding.
- **Never produce unreadable contrast:** Automated unit tests must verify every `(19 themes × 9 accent choices)` combination for readable `onAccent`, container surfaces, diffs, and pressed states.

---

## 3. Approaches Considered & Selected

| Approach | Summary | Tradeoff | Decision |
| --- | --- | --- | --- |
| **A. Quiet Cockpit** | 1-screen onboarding (*Vibe Code* vs *Developer*), unified 19-theme + Accent bottom sheet & 3-nấc Chat Experience card in Settings, in-place expandable `ActivityGroup` pill in chat. | Fastest first-run setup; keeps `SessionConfigSheet` clean; zero modal bloat. | **Selected** |
| **B. 2-Step Onboarding + In-Chat Toggle** | Adds Theme step to onboarding and display-mode switch to per-session sheet. | Slower onboarding before connecting host; duplicates Settings inside chat sheet. | Rejected |
| **C. Appearance Studio** | Adds font-size slider, diff line-number toggle, and decoupled syntax-theme picker. | Unwanted UI surface area and layout complexity on `320–360dp` screens. | Rejected |

---

## 4. Technical Design & Architecture

### 4.1 Unified Theme & Accent System

#### 4.1.1 Curated Catalog (19 Themes)
`ModexTheme.kt` (optionally split into `ThemeCatalog.kt` if file size warrants) defines a typed catalog `MODEX_THEMES: List<ModexThemeSpec>` pairing a `ModexPalette` and matching `SyntaxPalette` under one `id`, plus `isDark` and localized metadata (`nameEn`/`nameVi`, short descriptor or category Dark/Light). Default remains `catppuccin-mocha`.

- **Dark Themes (12):**
  1. `catppuccin-mocha` — **Catppuccin Mocha** *(default)*
  2. `github-dark` — **GitHub Dark** (Default dark dimmed/canvas slate + `#58A6FF` blue)
  3. `vscode-dark-plus` — **VS Code Dark+** (`#1E1E1E` base, `#252526` mantle, `#007ACC` / `#569CD6` blue)
  4. `solarized-dark` — **Solarized Dark** (`#002B36` base, `#073642` surface, `#268BD2` blue)
  5. `solarized-osaka-dark` — **Solarized Osaka Dark** (deep oceanic slate `#00141A` / `#002B36` with crisp `#268BD2` / `#2AA198` craft)
  6. `gruvbox-dark` — **Gruvbox Dark** (`#282828` base, `#1D2021` crust, `#83A598` / `#FABD2F` warm retro)
  7. `tokyo-night` — **Tokyo Night** (`#1A1B26` base, `#16161E` mantle, `#7AA2F7` blue)
  8. `one-dark-pro` — **One Dark Pro** (`#282C34` base, `#21252B` mantle, `#61AFEF` blue)
  9. `dracula` — **Dracula** (`#282A36` base, `#21222C` mantle, `#BD93F9` purple)
  10. `nord` — **Nord** (`#2E3440` base, `#3B4252` surface, `#88C0D0` frost)
  11. `rose-pine` — **Rosé Pine** (`#191724` base, `#1F1D2E` surface, `#C4A7E7` / `#EBBCBA` rose-iris)
  12. `oled-black` — **OLED Pure Black** (`#000000` base/crust, `#0B0B0F` mantle, `#16161D` surface, `0.5dp` `#262632` hairline so flat tonal borders stay sharp on AMOLED displays)

- **Light Themes (7):**
  13. `catppuccin-latte` — **Catppuccin Latte** (`#EFF1F5` base, `#E6E9EF` mantle, `#1E66F5` blue)
  14. `github-light` — **GitHub Light** (`#FFFFFF` base, `#F6F8FA` mantle, `#0969DA` blue)
  15. `vscode-light-plus` — **VS Code Light+** (`#FFFFFF` base, `#F3F3F3` mantle, `#005FB8` blue)
  16. `solarized-light` — **Solarized Light** (`#FDF6E3` base, `#EEE8D5` mantle, `#268BD2` blue)
  17. `solarized-osaka-light` — **Solarized Osaka Light** (warm crisp paper `#FAF4E4` / `#EFE7D1` aligned with Osaka's balanced cyan/blue/amber tokens)
  18. `gruvbox-light` — **Gruvbox Light** (`#FBF1C7` base, `#F2E5BC` mantle, `#076678` blue)
  19. `rose-pine-dawn` — **Rosé Pine Dawn** (`#FAF4ED` base, `#FFFAF3` mantle, `#907AA9` / `#286983` dawn)

#### 4.1.2 Curated Accent Override & Plan-Mode Guard
`ACCENT_PRESETS: List<AccentPreset>` defines:
- `theme` — **Theme default** *(uses the active theme's native `accent`)*
- `blue`, `cyan`, `green`, `amber`, `orange`, `pink`, `purple`, `red`

Each accent preset supplies two contrast-tuned hex variants (`darkValue` tuned for dark bases ~4.5:1+, `lightValue` deeper/richer for light paper bases ~4.5:1+). Resolution logic (`resolveThemeAndSyntax(themeId, accentId)`):
1. Computes `effectiveAccent = if (accentId == "theme") basePalette.accent else if (basePalette.isDark) preset.darkValue else preset.lightValue`.
2. **Plan-Mode Distinctness Guard:** Plan mode (`planAccent`) MUST remain visually distinct from primary Send/active controls (per `DESIGN.md`). If `accentId == "pink"` (or the theme/accent color hue falls within magenta/pink range, e.g., Dracula/Rosé Pine if pink), `resolveThemeAndSyntax` automatically shifts `planAccent` to a distinct non-colliding hue (`#89B4FA`/`#7AA2F7` cool indigo on dark, `#1E66F5`/`#0969DA` cool blue on light when accent is pink; or warm fuchsia/pink `#F5C2E7` / `#D63384` otherwise).
3. **Contrast-Safe Derived Colors (replaces hardcoded hexes in `ModexTheme.kt`):**
   - `onAccent`: pick high-contrast ink (`palette.crust` or `#FFFFFF`) via WCAG luminance ratio (`contrastRatio(accent, darkInk) >= contrastRatio(accent, lightInk)`). Ensures solid `Button`, `FAB`, active status badges, and checked `Switch` thumbs always have legible text/icons.
   - `primaryContainer`: `lerp(palette.base, effectiveAccent, if (palette.isDark) 0.22f else 0.14f)` paired with `onPrimaryContainer = effectiveAccent` (for dark) or contrast-checked darker ink (for light).
   - `errorContainer`: `lerp(palette.base, palette.danger, if (palette.isDark) 0.22f else 0.14f)`.
   - `diffAddBg` / `diffDelBg`: `syntax.diffAdd.copy(alpha = 0.16f)` / `syntax.diffDel.copy(alpha = 0.16f)`.
   - `pressedContainerColor(color, palette)`: calibrate Light-theme press darkening (`0.12f–0.16f` lerp toward `crust`/`overlay`) vs Dark-theme shift so Light surfaces press smoothly without flashing black.

#### 4.1.3 Complete Color Token Migration & Adaptive Components
- **Zero raw `Mocha.*` outside `ThemeCatalog` definitions:** Migrate all 16 files (`ConnectionHome.kt`, `ReferencePicker.kt`, `RemoteFilePicker.kt`, `InlineDecisionCard.kt`, `CommandCard.kt`, `AntigravityOptions.kt`, `AgentActivitySheet.kt`, `ActivityList.kt`, `ModelPicker.kt`, `ToolCallText.kt`, `Goal.kt`, `AccountScreen.kt`, `TranscriptScrollControls.kt`, `JsonPreview.kt`, `PopupMenu.kt`, `AttachmentPreview.kt`) to read `LocalModexPalette.current` and `LocalSyntaxPalette.current`. Keep `CatppuccinMochaPalette` / `CatppuccinMochaSyntax` strictly as default catalog entry + unit-test/preview fallback.
- **Pure Highlighter & Utility Parameterization:**
  - `ToolCallText.kt`: `commandSummary(command, running, palette, syntax)`, `styledToolCommand(command, palette, syntax)`, `styledFileDiff(diff, palette, syntax)`, `styledToolOutput(output, palette, syntax)` (defaulting to Catppuccin Mocha so existing unit tests stay compatible, while `CommandCard` passes `LocalModexPalette.current` and `LocalSyntaxPalette.current` into `remember`/`LaunchedEffect` keys so switching themes updates already-expanded cards immediately).
  - `JsonPreview.kt`: `jsonPreview(source, palette, syntax)` wired from `InlineDecisionCard` / callers with active theme palettes.
  - `ModelPicker.kt`: `reasoningColor(effort, palette)` mapping `"low/none/minimal" -> palette.success`, `"medium" -> palette.accent`, `"high" -> palette.warning`, `"xhigh" -> palette.caution`, `"max" -> syntax.keyword`, `"ultra" -> palette.danger`, `"" -> palette.subtext`.
- **Light-Safe Brand Marks (`ModelBrand.kt`):** Keep recognizable brand colors (`ClaudeBrandOrange`, `DeepSeekBrandBlue`, `QwenBrandViolet`, `GlmBrandBlue`) adjusted slightly for contrast on light backgrounds if needed, and switch monochrome marks (`OpenAI`, `OpenCode`) dynamically using `LocalModexPalette.current.isDark` (`#ECEFF4` / `#E2E8F0` on dark, `#1F2328` / `#1E293B` on light) instead of fixed off-white.
- **Android Edge-to-Edge System Bars (`MainActivity.kt`):** Replace the static dark-only `enableEdgeToEdge(...)` call with a dynamic `SideEffect` / `LaunchedEffect(resolvedPalette.id, resolvedPalette.isDark)` invoking `enableEdgeToEdge` with `SystemBarStyle.dark(baseArgb)` for dark themes and `SystemBarStyle.light(baseArgb, mantleArgb)` for light themes. Keep `ModexNotifier` OS notification small-icon tint synced with the active effective accent (read from `AppPreferences`).
- **Update `DESIGN.md`:** Document the quiet Catppuccin Mocha default + curated Dark/Light theme catalog and Accent override rules while preserving elevation `0dp`, `0.5dp` hairlines, corner radius scale, press indication, and compact headers.

---

### 4.2 Chat Experience Modes & Non-Destructive Transcript Filtering

#### 4.2.1 Preference Model (`AppPreferences` in `ModexI18n.kt`)
- `enum class AgentLogMode(val code: String) { GROUPED("grouped"), DETAILED("detailed"), HIDDEN("hidden") }`
- `enum class DiffDisplayMode(val code: String) { COMPACT("compact"), EXPANDED("expanded"), HIDDEN("hidden") }`
- `enum class ExperienceProfile(val code: String) { VIBE_CODE("vibe_code"), DEVELOPER("developer"), CUSTOM("custom") }`
- Derivation rule:
  - `GROUPED + COMPACT` -> `ExperienceProfile.VIBE_CODE`
  - `DETAILED + COMPACT` -> `ExperienceProfile.DEVELOPER`
  - Any other `(AgentLogMode, DiffDisplayMode)` pair -> `ExperienceProfile.CUSTOM`
- Selecting `ExperienceProfile.VIBE_CODE` sets `(GROUPED, COMPACT)`. Selecting `ExperienceProfile.DEVELOPER` sets `(DETAILED, COMPACT)`. Selecting any individual control in the two segmented pickers immediately updates its preference and automatically reflects the derived `ExperienceProfile`.
- **Upgrading-User Default *(Design Call)*:** Users upgrading from an older version (see §4.3 detection rules) receive **`DEVELOPER` (`DETAILED` + `COMPACT`)** defaults so their existing chat layout does not suddenly change underneath them unless they choose *Vibe Code*. Fresh installs choosing *Vibe Code* on onboarding receive **`GROUPED` + `COMPACT`**.

#### 4.2.2 Pure Display Projection (`TranscriptDisplay.kt` & `ChatPane.kt`)
Extend `TranscriptDisplayItem` with:
- `data class ActivityGroup(override val key: String, val entries: List<ChatEntry>, val running: Boolean, val hasError: Boolean) : TranscriptDisplayItem()`

Update `buildTranscriptDisplayItems(timeline, agentLogMode = AgentLogMode.DETAILED, diffDisplayMode = DiffDisplayMode.COMPACT)`:
1. **Work-Span Segmentation:** A *work span* is a maximal contiguous sequence of `command`, `web`, and `file_change` entries bounded by non-work entries (`You`, `Assistant`/`Codex`, turn notices, etc.) or end of timeline. Note: `file_change` with `status == "inProgress"` remains treated as live work cleanly without breaking diff grouping.
2. **Per-Mode Rules inside each work span:**
   - **`AgentLogMode.DETAILED`:** Preserves current exact ordering (`Entry` for each `command`/`web`, contiguous completed `file_change` entries grouped into `DiffSummary`).
   - **`AgentLogMode.GROUPED`:**
     - Collects all `command` and `web` entries within the span (even if `file_change` entries appeared between them!).
     - If `>= 1` work entries exist, emits ONE `TranscriptDisplayItem.ActivityGroup` (`key = uniqueKey("actgrp:...")`, containing all those `command`/`web` entries in original chronological order; `running = any { status == "inProgress" }`, `hasError = any { status in ("failed","declined") || (exitCode != null && exitCode != 0) }`).
     - Completed `file_change` entries in the same span coalesce into ONE `TranscriptDisplayItem.DiffSummary` immediately below `ActivityGroup` (subject to `diffDisplayMode`). Active `file_change` entries with `status == "inProgress"` remain coalesced or shown as a live indicator without duplicating finished diffs.
   - **`AgentLogMode.HIDDEN`:**
     - Omits `command` and `web` cards from `displayItems`. Pending interactive gates (`InlineDecisionCard`), `PlanReviewCard`, `Assistant` text, and turn error notices stay untouched and visible. (Live running state remains indicated by `PromptComposer`'s work timer/status bar.)
   - **`DiffDisplayMode` (`COMPACT` / `EXPANDED` / `HIDDEN`):**
     - `COMPACT`: emits `TranscriptDisplayItem.DiffSummary` collapsed by default (user taps to expand).
     - `EXPANDED`: emits `TranscriptDisplayItem.DiffSummary` initially expanded (`rememberSaveable(summary.key, defaultExpanded)`), auto-opening per-file `DiffRowsBox` blocks (capped cleanly at existing 400-row diff bound so performance stays smooth).
     - `HIDDEN`: omits `TranscriptDisplayItem.DiffSummary` and non-live `file_change` entries from `ChatPane`. *(Pending `item/fileChange/requestApproval` `InlineDecisionCard` still renders its diff preview unconditionally because approving file edits without seeing the diff violates Modex safety rules.)*

3. **`ActivityGroup` Pill UI (`CommandCard.kt` or `ActivityGroupCard`):**
   - Collapsed (`>= 48 dp` touch target, flat tonal `mantle` surface with `0.5dp` hairline border):
     - Shows status dot/spinner (accent spinner if `running`, `danger` dot if `hasError` and not running, muted `ChatIcon` otherwise), concise bilingual label:
       - Running: `"Working · ${entries.size} steps"` / `"Đang xử lý · ${entries.size} bước"`
       - Done: `"Worked · ${entries.size} steps"` / `"Đã xử lý · ${entries.size} bước"` (singular `"1 step"` / `"1 bước"`)
       - With error: subtle `"· ${errorCount} failed"` / `"· ${errorCount} lỗi"` in `palette.danger`
     - Trailing chevron (`ChevronRight` / `ChevronDown`) to expand/collapse in-place via `rememberSaveable(item.key)`.
   - Expanded: cleanly stacks the original `CommandCard` items (`command` / `web`) inside a subtly indented container so any single step can still be expanded for stdout/command/JSON details.

4. **Scope Clarification *(Design Call)*:**
   - Apply `AgentLogMode` and `DiffDisplayMode` to primary chat transcripts (`ChatPane`, including prompt-jump historical overlay in `WorkspaceShell.kt`).
   - Do **not** hide logs/diffs inside Orchestrator step drill-down (`AgentConversationScreen.kt`), because users open that view explicitly to audit what a sub-agent step executed. (`ModexTheme` / `SyntaxPalette` colors apply everywhere uniformly.)

---

### 4.3 First-Run Onboarding (`WelcomeSetup`) & `SettingsScreen`

#### 4.3.1 First-Run Gate (`ConnectionHome.kt` & `AppPreferences`)
- Persist `onboarding_completed` (`Boolean`) in `"modex-app-prefs"`.
- **Silent Legacy-Upgrade Guard in `AppPreferences.init`:** If `"onboarding_completed"` is NOT present yet, check if `"modex-app-prefs"` already contains ANY legacy preference key (`"language"`, `"auto_suggest_preview"`, `"send_original_media"`). If so, treat this device as an existing user and silently persist `onboarding_completed = true` with `DEVELOPER` defaults (`DETAILED` + `COMPACT`).
- **Additional Saved-Host Guard in `ConnectionHome.kt`:** Also silently call `appPrefs.markOnboardingCompletedIfNeeded()` whenever `manager.profiles.isNotEmpty() || cloud.session != null`.
- Thus `WelcomeSetup` overlays ONLY when `!appPrefs.onboardingCompleted && manager.profiles.isEmpty() && cloud.session == null` — true brand-new installs with zero hosts and zero legacy prefs.

#### 4.3.2 `WelcomeSetup` Single Screen UI
- Full-screen `palette.base` surface with `safeDrawingPadding()`, vertical scroll for `320–360dp @ 1.3x` legibility, `16dp` horizontal gutters, `title-medium` header (`Welcome to Modex` / `Chào mừng đến Modex`) + 1 short subtitle (`Choose how chat activity is shown. You can change this and themes anytime in Settings.` / `Chọn cách hiển thị hoạt động chat. Bạn có thể đổi lại hoặc chọn theme bất kỳ lúc nào trong Cài đặt.`).
- **Two Selectable Cards (`>= 48dp`, flat `mantle` fill + `1.5dp` `palette.accent` border when selected, `0.5dp` `palette.hairline` when unselected):**
  1. **Vibe Code** *(pre-selected default for brand-new users; shows badge `Recommended for fast building` / `Gọn gàng, tập trung kết quả`)*:
     - Bullet summary: hides cluttered command noise into 1 compact summary row; keeps file diff badges quiet until tapped.
     - Miniature mock chat card inside: Prompt -> `[Worked · 4 steps]` compact chip -> `[Changed 2 files +18 -4]` compact pill -> clean Assistant reply.
  2. **Developer / Kỹ thuật** *(badge `Full technical trace` / `Đầy đủ chi tiết kỹ thuật`)*:
     - Bullet summary: shows every shell/read command step inline with expandable outputs and syntax-highlighted diffs.
     - Miniature mock chat card inside: Prompt -> `Ran gradle test (exit 0)` -> `Explored · Read 3 files` -> `[Changed 2 files +18 -4]` -> Assistant reply.
- **Single Primary Action:** Full-width `48dp+` `Button` (`Continue` / `Tiếp tục`) anchored safely below the scroll area (never clipped on `360x640dp @ 1.3x`). Tapping commits the chosen `ExperienceProfile` + `onboardingCompleted = true` and reveals the `Hosts` tab cleanly.

#### 4.3.3 `SettingsScreen` Integration
Place two clean sections in `SettingsContent` (ordered cleanly alongside Connected Host & Language):
1. **Appearance & Code** (`Surface`, `mantle`, `12dp`, `0.5dp` `hairline`):
   - `Theme` picker trigger (`ModexPickerButton` with live color swatch dots + `<Theme Name>` + `Dark`/`Light` tag) opening a `ModexBottomSheet` (**Theme & Accent picker**):
     - Sticky/top **Live Preview Card** showing 3-line syntax-highlighted Kotlin/TS snippet + 2-line `+ / -` diff + tiny `Primary` pill button, updating instantaneously as the user taps themes or accent swatches!
     - `ModexSegmentedControl` filter (`All | Dark | Light`) matching `DESIGN.md`.
     - Compact accent swatch strip (`Accent`: `Auto` + 8 circular `>= 48dp` hit-target swatches showing check ring on selected color, wrapping cleanly on `320–360dp` without clipping).
     - Scrollable list of curated themes rendered as flat `10dp`/`12dp` tonal rows (`4-dot` palette swatch preview `[base, surface, accent, syntax.keyword]` + name + `Dark`/`Light` badge + active outline/check).
2. **Chat Experience** (`Surface`, `mantle`, `12dp`, `0.5dp` `hairline`):
   - **Mode preset** (`ModexSegmentedControl`: `Vibe Code | Developer | Custom` — tapping `Custom` isn't needed if disabled/interactive cleanly; clicking `Vibe Code` sets `(GROUPED, COMPACT)` and `Developer` sets `(DETAILED, COMPACT)`, while `Custom` highlights automatically when user chooses any custom combination below *(Design Call: disable manual click on `Custom` or show it as an indicator pill + 2-option preset segmented control so users aren't confused tapping "Custom" directly!)*). Let's specify: `Mode` row has a 2-option preset segmented control `[Vibe Code | Developer]` when matching one of those presets, or shows a subtle `Custom` badge + active 1-tap reset to either preset! Even clearer and matches `ModexSegmentedControl`: 2-way `ModexSegmentedControl` (`Vibe Code` / `Developer`) where neither pill is highlighted if `CUSTOM` (with small `"Custom"` badge next to the card title)!
   - **Agent logs** (`AgentLogMode`): 3-way `ModexSegmentedControl` (`Grouped` / `Detailed` / `Hidden` — VI: `Gom gọn` / `Đầy đủ` / `Ẩn`).
   - **Code diffs** (`DiffDisplayMode`): 3-way `ModexSegmentedControl` (`Compact` / `Expanded` / `Hidden` — VI: `Thu gọn` / `Mở sẵn` / `Ẩn`).

---

### 4.4 Persistence & Testing Strategy

- **`modex-app-prefs` Keys:**
  - `theme_id` (`String`, default `"catppuccin-mocha"`, unknown falls back to `"catppuccin-mocha"`)
  - `accent_id` (`String`, default `"theme"`, unknown falls back to `"theme"`)
  - `agent_log_mode` (`String`, `"grouped"|"detailed"|"hidden"`, default `"detailed"` on upgrade, set to `"grouped"` if user picks Vibe Code in onboarding)
  - `diff_display_mode` (`String`, `"compact"|"expanded"|"hidden"`, default `"compact"`)
  - `onboarding_completed` (`Boolean`, auto-migrated `true` for existing prefs / saved hosts)
- **Automated Verification Expectations:**
  - **JUnit Unit Tests:**
    - Every `(19 themes × 9 accents)` matrix test verifying non-empty IDs, valid WCAG contrast (`>= 4.5:1` for primary `onAccent`, text-on-base `>= 7:1` where expected, >= 3:1 hairlines/ui controls or minimum readable contrast bounds), and `planAccent != effectiveAccent`.
    - `AppPreferences` upgrade migration test (legacy key `"language"` present -> `onboardingCompleted == true`, `DEVELOPER` defaults; blank prefs -> `onboardingCompleted == false`).
    - `TranscriptDisplayTest` covering `GROUPED` coalescing across interleaved `command`/`web`/`file_change`, `hasError` & `running` propagation on `ActivityGroup`, `DETAILED` backwards-compat, `HIDDEN` omitting commands/diffs while keeping `You`/`Assistant` messages intact.
  - **Android Lint & Release Smoke (`Pixel_4_XL`):**
    - Source audit verifying 0 remaining `Mocha.` references outside `ThemeCatalog` / `ModexTheme.kt`.
    - Dedicated instrumentation smoke verifying: fresh-install `WelcomeSetup` -> Vibe Code selection -> Settings Theme & Accent sheet live switch to a Light theme (e.g. `github-light`) + custom accent -> `AgentLogMode` `GROUPED` expand-in-place -> `DiffDisplayMode` `EXPANDED` & `HIDDEN` safety gate visibility -> legacy upgrade host preservation against the prior release `versionCode`.
    - Visual screenshot verification on both Dark & Light themes at standard AND `360x640dp @ 1.3x` EN+VI.

---

## 5. Ownership of Decisions

### Explicitly Decided by Bradar
- Curated popular dev themes (~18–19 themes including GitHub Dark/Light, VS Code Dark+/Light+, Solarized Dark/Light, Solarized Osaka Dark/Light, Gruvbox Dark/Light, plus popular staples).
- Choosing a theme updates **both** UI theme and syntax highlighting together (not split).
- Include optional **Accent** selection alongside curated themes.
- Approach **A (Quiet Cockpit)**: single-screen onboarding for new users asking *Vibe Code* vs *Developer* + Settings presets/toggles + **grouped expandable summary row** (`gom lại`) for `Vibe Code`.

### Settled Design Calls (Reviewable by Bradar)
1. **Curated 19-theme roster & 8 dual-mode Accent swatches:** Added Catppuccin Mocha/Latte, Tokyo Night, One Dark Pro, Dracula, Nord, Rosé Pine/Dawn, and OLED Pure Black alongside GitHub, VS Code, Solarized, Solarized Osaka, and Gruvbox, plus `Theme default` + 8 contrast-balanced accent options with automatic `planAccent` shift when Pink accent is chosen.
2. **Upgrading-user safety default:** Existing users (with saved hosts or pre-existing preferences) silently skip onboarding and keep `DEVELOPER` (`DETAILED + COMPACT`) so their existing chat experience isn't abruptly altered.
3. **2-pill Preset Switch + `"Custom"` badge in `SettingsScreen`:** Using `[Vibe Code | Developer]` segmented preset + `"Custom"` title badge when individual `Agent logs` / `Code diffs` toggles diverge, instead of a confusing clickable `Custom` tab.
4. **`ChatPane`-only Chat Experience filtering:** `AgentConversationScreen` (Orchestrator step drill-down) continues showing full tool/diff traces because opening a step is an explicit diagnostic inspection action.
5. **Existing `androidTest` Smoke Strategy:** Existing upgrade/host smokes seed hosts or preferences before launching `MainActivity`; any test explicitly testing blank `ConnectionHome` marks `onboardingCompleted = true` unless specifically testing `WelcomeSetup`.
