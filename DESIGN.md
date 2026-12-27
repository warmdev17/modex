---
name: Modex Android
description: Quiet multi-theme developer mobile cockpit (default Catppuccin Mocha) for remote multi-agent coding sessions.
colors:
  mocha-blue: "#89B4FA"
  mocha-pink: "#F5C2E7"
  mocha-green: "#A6E3A1"
  mocha-yellow: "#F9E2AF"
  mocha-peach: "#FAB387"
  mocha-mauve: "#CBA6F7"
  mocha-red: "#F38BA8"
  mocha-crust: "#11111B"
  mocha-mantle: "#181825"
  mocha-base: "#1E1E2E"
  mocha-surface: "#313244"
  mocha-surface1: "#45475A"
  mocha-overlay: "#585B70"
  mocha-text: "#CDD6F4"
  mocha-subtext: "#BAC2DE"
  primary-container: "#28384F"
  error-container: "#402C3C"
typography:
  title-medium:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "16sp"
    fontWeight: 600
    lineHeight: "24sp"
  title-small:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "14sp"
    fontWeight: 600
    lineHeight: "20sp"
  body-medium:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "14sp"
    fontWeight: 400
    lineHeight: "20sp"
  body-small:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "12sp"
    fontWeight: 400
    lineHeight: "16sp"
  label-large:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "14sp"
    fontWeight: 500
    lineHeight: "20sp"
  label-medium:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "12sp"
    fontWeight: 500
    lineHeight: "16sp"
  label-small:
    fontFamily: "Roboto, system-ui, sans-serif"
    fontSize: "11sp"
    fontWeight: 600
    lineHeight: "16sp"
    letterSpacing: "0.04em"
  code-small:
    fontFamily: "monospace"
    fontSize: "12sp"
    fontWeight: 400
    lineHeight: "16sp"
rounded:
  sm: "10dp"
  md: "14dp"
  card: "16dp"
  dialog: "20dp"
  sheet: "22dp"
  pill: "full"
spacing:
  xs: "4dp"
  sm: "8dp"
  md: "12dp"
  lg: "16dp"
  xl: "20dp"
components:
  button-primary:
    backgroundColor: "{colors.mocha-blue}"
    textColor: "{colors.mocha-base}"
    typography: "{typography.label-large}"
    rounded: "{rounded.pill}"
    height: "48dp"
    padding: "0dp 16dp"
  button-outlined:
    textColor: "{colors.mocha-blue}"
    typography: "{typography.label-large}"
    rounded: "{rounded.pill}"
    height: "48dp"
    padding: "0dp 14dp"
  picker-button:
    backgroundColor: "{colors.mocha-mantle}"
    textColor: "{colors.mocha-text}"
    typography: "{typography.body-medium}"
    rounded: "{rounded.pill}"
    height: "48dp"
    padding: "10dp 16dp"
  button-text:
    textColor: "{colors.mocha-blue}"
    typography: "{typography.label-large}"
    height: "48dp"
    padding: "0dp 12dp"
  segmented-track:
    backgroundColor: "{colors.mocha-mantle}"
    rounded: "{rounded.pill}"
    padding: "4dp"
    height: "48dp"
  segmented-active:
    backgroundColor: "{colors.mocha-surface}"
    textColor: "{colors.mocha-text}"
    typography: "{typography.label-large}"
    rounded: "{rounded.pill}"
    height: "40dp"
  input-field:
    backgroundColor: "{colors.mocha-mantle}"
    textColor: "{colors.mocha-text}"
    typography: "{typography.body-medium}"
    rounded: "{rounded.md}"
    height: "48dp"
  sheet-group-card:
    backgroundColor: "card-group (mantle in Light, mocha-surface in Dark)"
    textColor: "{colors.mocha-text}"
    rounded: "{rounded.card}"
  home-card:
    backgroundColor: "{colors.mocha-mantle}"
    textColor: "{colors.mocha-text}"
    rounded: "{rounded.card}"
    padding: "16dp"
  bottom-sheet:
    backgroundColor: "{colors.mocha-base}"
    textColor: "{colors.mocha-text}"
    rounded: "{rounded.sheet}"
    padding: "0dp 16dp 20dp"
  alert-dialog:
    backgroundColor: "{colors.mocha-base}"
    textColor: "{colors.mocha-text}"
    rounded: "{rounded.dialog}"
---

# Design System: Modex Android

## Overview

**Creative North Star: "The Quiet Cockpit"**

Modex is an Operate-mode native Android cockpit for driving remote coding agents over SSH and Cloud Relay from one hand. Every screen favors calm density, immediate scannability, and earned Material 3 familiarity over decoration. The tool should disappear into the engineering task: a developer opening Sessions, creating a project, starting a chat, or reviewing a checkpoint diff should never hesitate over what a control does or why two screens look like different apps.

Modex builds on Catppuccin Mocha dark tonal layering with crisp hairline boundaries, compact 52–56 dp toolbars, thumb-reachable bottom sheets for multi-step creation and configuration, compact dialogs strictly for brief interruptions, and flat instant press feedback with zero Material ripple flash.

**Key Characteristics:**
- Dark-first curated theme system defaulting to Catppuccin Mocha (`19` Dark & Light developer themes plus dual-mode Accent override via `ThemeCatalog.kt`, with `System` / `Dark` / `Light` polarity pairing in `AppPreferences`, paired with unified UI + `SyntaxPalette` + dynamic `SystemBarStyle` and `WindowInsetsControllerCompat` edge-to-edge dialog/sheet bars and accessible `onAccent` contrast ink).
- Compact 52–56 dp app bars with zero hero headlines, zero duplicate brand blocks, and zero hidden mystery icons.
- Unified bottom-sheet grammar (`ModexBottomSheet`) for creation and configuration vs. compact `ModexAlertDialog` strictly for confirmations, alerts, and single-field prompts.
- Consistent Full-Pill buttons, chips, pickers, and concentric segmented controls, 14 dp inputs/callouts, 16 dp grouped cards, 20 dp dialogs, and 22 dp bottom sheets across every screen.
- Flat, shape-bounded press feedback (`ModexButtons` + `ModexPressIndication`) with zero flashing ripple halos.

## Colors

Catppuccin Mocha is the default flagship palette (`ModexTheme.kt` is the normative source of truth via `LocalModexPalette.current` & `LocalSyntaxPalette.current`), alongside 18 additional curated Dark and Light developer themes and an optional dual-mode **Accent** override in `ThemeCatalog.kt`. Both `dark` and `light` modes maintain WCAG-readable `onAccent` ink, safe Light-mode neutral/brand ink, and automatic collision avoidance when Plan mode requires a distinct pink/magenta-safe accent.

### Primary
- **Mocha Blue** (`mocha-blue`): Primary call-to-action buttons, active selections, connected status badges, focused input borders, and inline links. Used sparingly so primary actions stand out immediately.
- **Deep Slate Tint** (`primary-container`): Selected container highlight for Material primary-container slots.

### Secondary
- **Mocha Pink** (`mocha-pink`): Reserved strictly for Plan execution mode indicators, Plan mode selections, and the Plan-mode Send button accent. Never used as a generic secondary accent.

### Semantic Status
- **Mocha Green** (`mocha-green`): Diff additions (`+`), low reasoning effort, and positive confirmation states.
- **Mocha Yellow** (`mocha-yellow`): Warnings, modified diff entries (`~`), skipped-file notices, and high reasoning effort.
- **Mocha Peach** (`mocha-peach`): Extra-high reasoning effort and numeric syntax highlights.
- **Mocha Mauve** (`mocha-mauve`): Maximum reasoning effort and code keyword / diff hunk accents.
- **Mocha Red** (`mocha-red`): Destructive actions (`Delete`, `Disconnect`, `Sign out`, `Full access` warning), validation errors, inline error banners, and active Stop controls.
- **Plum Error Surface** (`error-container`): Full-width top-level error banners when paired with `mocha-text`.

### Neutral
- **Mocha Crust** (`mocha-crust`): Deepest recessed surface (code blocks, lowest tonal floor, pressed-color darken target).
- **Mocha Mantle** (`mocha-mantle`): Recessed chrome — bottom navigation bars, bottom thumb toolbars, Home/Account/Settings cards, Light-mode `SheetGroupCard` panels, segmented control tracks, text field backgrounds, picker trigger surfaces, and project row containers.
- **Mocha Base** (`mocha-base`): Primary screen background, `ModexBottomSheet` & `SessionConfigDrawer` canvas, and `ModexAlertDialog` container.
- **Mocha Surface** (`mocha-surface`): Raised Dark-mode grouped cards inside sheets (`SheetGroupCard`), selected session rows, active segmented pills, and navigation bar indicator.
- **Mocha Surface 1** (`mocha-surface1`): Subtle `0.5dp` hairline borders and row dividers (`hairline`, crisp on `crust`, `mantle`, `base`, and `surface` alike) plus elevated pressed surfaces.
- **Mocha Overlay** (`mocha-overlay`): Bottom-sheet drag handles, muted borders, disabled icon states, and code comments.
- **Mocha Text** (`mocha-text`): Primary body text, headings, active labels, and input values.
- **Mocha Subtext** (`mocha-subtext`): Secondary captions, section headers, subtitles, placeholders, and inactive navigation icons.

### Named Rules
**The Palette-Token Rule.** Screens, sheets, dialogs, and syntax highlighters read colors from `LocalModexPalette.current` and `LocalSyntaxPalette.current` rather than hardcoding raw hex values or `Mocha.*` tokens. `MainActivity` synchronizes edge-to-edge `SystemBarStyle` (`dark`/`light`) to the active theme polarity on every theme change.

**The Restrained Accent Rule.** `mocha-blue` is reserved for primary actions, active selections, and live connection state (roughly <=10% of any viewport). Inactive tabs, unselected cards, and static labels stay neutral.

## Typography

**Body & UI Font:** Roboto (Android system sans-serif via Material 3 `Typography`, always in `sp` units so Android system font scaling works cleanly).
**Mono Font:** System monospace (`FontFamily.Monospace`), strictly for filesystem paths, fingerprints, slash commands, model IDs, code blocks, and diff paths — never as decorative styling for regular UI copy.

**Character:** Compact, workmanlike, and clear. One sans family carries every heading, label, button, and prose line with disciplined weight contrast (`SemiBold` for titles and section headers, `Medium` for interactive labels, `Normal` for body copy).

### Hierarchy
- **Title Medium** (`title-medium`): Compact app-bar titles, `ModexBottomSheet` titles, and `ModexAlertDialog` titles. Never use oversized Display or Headline roles for screen headers.
- **Title Small** (`title-small`): Card headings, empty-state titles, and sub-panel titles.
- **Body Medium** (`body-medium`): Primary list row titles, form field input values, and dialog prose.
- **Body Small** (`body-small`): Row subtitles, helper descriptions, validation messages, and inline status banners.
- **Label Large** (`label-large`): Primary/secondary buttons, segmented control options, picker triggers, and highlighted status values.
- **Label Medium** (`label-medium`): External field labels above inputs, `SheetGroupCard` section labels, and metadata badges.
- **Label Small** (`label-small`): Uppercase section dividers (`PROJECTS`, `RECENTS`, `ARCHIVED`, `WORKSPACE FILES`), path captions, timestamps, and badges.

### Named Rules
**The Compact Header Rule.** App bars and modals top out at `title-medium` (`16sp` SemiBold). Never add oversized hero headlines, eyebrow kickers, or repeated brand subtitles above content.

## Layout

Modex runs edge-to-edge on Android phones with `safeDrawingPadding()`, `navigationBarsPadding()`, and `imePadding()` so keyboards and gesture bars never obscure primary actions or text fields.

- **Screen & Sheet Gutters:** `16dp` (`lg`) horizontal outer padding on Home tabs, settings screens, and bottom sheets; `12dp` (`md`) on list viewports whose items provide `12dp` internal horizontal padding.
- **Vertical Rhythm:** `12dp` (`md`) between distinct sections and cards; `6dp–8dp` (`sm`) inside tightly related label + control groups; `4dp` (`xs`) between tightly stacked list rows. Always leave more space above a section heading than below it.
- **Compact App Bars:** `52dp–56dp` fixed height with a single left navigation/close affordance, `title-medium` title (plus at most one single-line host/status subtitle where context requires it), right-aligned icon/labeled actions, and a `hairline` bottom divider.
- **Touch Targets:** Every interactive control (`Button`, `OutlinedButton`, `TextButton`, `IconButton`, `SheetActionRow`, `SheetSwitchRow`, selectable row, pill bar item) maintains at least `48dp` height/hit area with `8dp` minimum spacing between adjacent controls.
- **Full-Width Paths:** Remote filesystem path inputs occupy the full available width. Pair them with a header-row `Browse…` action (`label` on the left, `Browse…` `TextButton` on the right) instead of cramming a side-by-side button that clips paths or misaligns baselines.

### Named Rules
**The No-Mystery-Icon Rule.** Never hide a primary creation or destructive action behind a bare, unlabeled generic icon (such as a plain folder icon in a top bar). Primary creation actions carry explicit labels in thumb-reachable creation menus (bottom-bar `(+)` menu with `New chat` and `New project`), empty states, contextual headers where needed (`+ Add host`), and inside related picker menus (`New project…`).

**The Zero-Layout-Shift Rule (No UI Jitter / Reflow).** Transient state transitions (refreshing, checking for updates, uploading files, loading status/quota/options, copying, reconnecting, toggling notices, mounting active badges) MUST NOT shift sibling cards, inputs, buttons, or scroll viewports vertically or horizontally:
- Keep prior content mounted (muted at `alpha ≈ 0.55f`) during refreshes instead of collapsing multi-line blocks into a shorter skeleton or unmounting CTA rows.
- Place refresh/busy spinners inside fixed-size `48dp` icon buttons or zero-flow overlaid `2dp` progress bars inside a `Box` (never mount `LinearProgressIndicator` as a child inside `Column(spacedBy(...))`).
- Render file uploads in-place inside the attachment chip strip (or as a non-layout-measured floating pill) — never insert an extra row between attachments and the text field.
- Reserve stable `minWidth`/`minHeight` slots for status/button text swaps (`Checking…` ↔ `Up to date`, `Copy` ↔ `Copied`, `Checking…` ↔ `Online`, row trailing indicators) and keep active subagent badges out of compact app-bar title rows.

## Elevation & Depth

Modex is a flat tonal-layering system (`tonalElevation = 0dp`, `shadowElevation = 0dp` across sheets, dialogs, cards, and toolbars). Depth and grouping come exclusively from stepping across the Mocha neutral ladder (`crust` -> `mantle` -> `base` -> `surface`) paired with crisp `0.5dp` `hairline` strokes.

### Named Rules
**The Flat-Tonal Rule.** Declare containment once with tonal fill plus an optional `0.5dp` `hairline` border. Never stack Material drop shadows, colored glow halos, or nested cards inside cards.

**Borderless Soft-Tonal Buttons.** Interactive buttons (`Button`, `FilledTonalButton`, `IconButton`, `FilledIconButton`), circular header/composer controls (`ModexHeaderCircleButton`, attach/model/mode/mic/queue/send/stop), floating FABs (`↓`), floating `Previous prompt` pill, and dock action pills (`Hosts`, `Filter`, `Search`) use soft tonal surface fills with **zero stroke border** across both Glassy and Basic styles (Dark and Light). Reserve `0.5dp` `hairline` borders strictly for structural containers (cards, modals, sheets, dialogs, text fields, the outer composer capsule, and explicit `OutlinedButton` secondary controls).

## Shapes

Harmonious soft rounded geometry (`ModexTheme.kt` `Shapes`) scaled strictly by container role to stay concentric with Modex's circular action icons and Full-Pill controls:
- **Small (`10dp`)**: Rectangular metadata blocks and compact list rows.
- **Medium (`14dp`)**: Default shape for `ModexTextField`, inline error/status callouts (`SheetErrorBox`), and selectable multi-line rows.
- **Card (`16dp`)**: `SheetGroupCard`, Home/Account/Settings/Host cards, project container rows, and checkpoint row cards.
- **Dialog (`20dp`)**: Compact `ModexAlertDialog` containers.
- **Sheet (`22dp`)**: Top corners (`topStart`/`topEnd`) of `ModexBottomSheet`.
- **Full-Pill / Circle (`CircleShape`)**: Default shape for **every** `Button`, `FilledTonalButton`, `OutlinedButton`, `TextButton`, `FilterChip`, `InputChip` in `ModexButtons.kt`, `ModexPickerButton`, concentric `ModexSegmentedControl` (`48dp` outer track / `40dp` inner active thumb with uniform `4dp` inset on all four sides), circular primary action buttons (bottom-bar `Create` (`+`) FAB, `Send`/`Stop` button, chat top-bar `Back`/`More` circles), compact composer pills, inline pill badges (`PlanBadge`, `Custom`, accent badge), and bottom-bar `Filter`/`Search` capsules.

## Components

Every interactive component uses Modex's flat press system (`ModexButtons.kt` + `ModexTheme.kt` `LocalRippleConfiguration provides null` + `ModexPressIndication`) and defines resting, pressed, disabled, loading, empty, and error states.

### Buttons
- **Shape:** Full-Pill (`CircleShape` default across `Button`, `FilledTonalButton`, and `OutlinedButton` in `ModexButtons.kt`). Raw `androidx.compose.material3.{Button,OutlinedButton,FilledTonalButton,TextButton,IconButton,FilterChip}` imports are forbidden outside `ModexButtons.kt` (enforced by `ModexDesignSystemGuardTest`).
- **Primary (`Button`):** `mocha-blue` container with `mocha-base` text, borderless (`border = null`), `48dp` minimum height, full-width at the bottom of creation/configuration sheets. Shifts smoothly darker on press; dims to `mocha-surface` / `mocha-subtext` when disabled; displays an inline `16dp` spinner + gerund label (`Creating…`, `Restoring…`) while loading.
- **Secondary (`OutlinedButton`):** Tonal elevated fill via `cardControlSurfaceColor` (`base` in Light, `surface` in Dark) with `0.5dp` `softHairline` border and `mocha-blue` label (`CircleShape` Full-Pill, `48dp` minimum height). Shifts cleanly on press (`pressedContainerColor`).
- **Picker Trigger (`ModexPickerButton`):** `mocha-mantle` fill on `base` sheets (or `cardControlSurfaceColor` inside `mantle` Settings cards) with `0.5dp` `softHairline` border and `mocha-text` label (`CircleShape` Full-Pill, `48dp` minimum height, `16dp` horizontal padding).
- **Tertiary / Inline (`TextButton`, `IconButton`):** Transparent background; dims content alpha to `0.52f` on press with zero square flash. Destructive inline actions use `mocha-red`.

### Segmented Controls (`ModexSegmentedControl`)
- **Style:** Used for all 2–3 way mode switches (`System | Dark | Light`, `Create new | Existing folder`, `Sign in | Create account`, `Direct SSH | Cloud Relay | Auto`).
- **Structure:** Recessed trough via `controlTrackColor` (`crust` on Light/Dark, `base` + `0.5dp softHairline` border only on OLED `#000000`) (`CircleShape` Full-Pill, `48dp` minimum height, uniform `4dp` inset on all four sides and between segments) using clickable `Box` slots (never clickable `Surface`, preventing Material 3's `minimumInteractiveComponentSize` from injecting asymmetric top/bottom padding) inside `IntrinsicSize.Min`; active segment uses elevated `controlThumbColor` (`base` on Light, `surface` on Dark, `CircleShape` concentric Full-Pill, `>= 40dp` visual height, `0.5dp softHairline`, `mocha-text` SemiBold); inactive segments use transparent fill with `mocha-subtext`.

### Inputs & Pickers (`ModexTextField`, `ModexPickerButton`)
- **Text Fields:** `14dp` radius, `mocha-mantle` fill, `hairline` unfocused border, `mocha-blue` focused border, `mocha-red` error border. In forms with trailing actions (such as `Browse…`), render an external `label-medium` header row above the full-width input so baselines stay exact and long paths never clip.
- **Pickers:** `ModexPickerButton` (`CircleShape` Full-Pill, `mocha-mantle` fill, `0.5dp` `hairline` border, `48dp` minimum height, `16dp` horizontal padding, leading icon/brand logo + truncated value + trailing `ChevronDown`) opening `ModexDropdownMenu`. Every picker in the same flow shares the exact same height, radius, and border.

### Bottom Sheets & Session Drawer (`ModexBottomSheet`, `SessionConfigDrawer`)
- **Role:** `ModexBottomSheet` is the canonical surface for multi-field creation, multi-option configuration, and contextual action menus (`New project`, `New conversation`, `CheckpointsSheet`, `AddToMessageSheet`, `NamedModesSheet`, `AgentActivitySheet`, `Execution mode`, `Session settings`). The chat session menu uses a symmetric 100%-width Right Drawer (`SessionConfigDrawer`, mirroring left-sidebar `SessionsScreen`) opened via interior left-swipe `←` (avoiding the `28dp` right System Back edge) or the top-right `...` / header status tap, with collapsible `Mode` / `Primary agent` and `Context & Quota` summary rows (`Auto`, `80% left · 5h 82%`) so Host controls always sit comfortably above the fold.
- **Structure:** `ModexBottomSheet` uses `mocha-base`, `22dp` top corners, `36×4dp` `mocha-overlay` drag handle, `16dp` horizontal padding, `44dp` header, `12dp` vertical spacing, `navigationBarsPadding()` + `imePadding()`. `SessionConfigDrawer` uses `mocha-base`, `.safeDrawingPadding().imePadding()`, a `52dp` top bar (`Done`), and scrollable `14dp`-padded sections.
- **Grouped Rows:** `SheetGroupCard` (`mantle` in Light, `surface` in Dark, `16dp` radius, `0.5dp softHairline` border) wrapping `SheetActionRow` and `SheetSwitchRow` (`>= 48dp` full-row touch targets, `14dp` horizontal padding, `softHairline` dividers).

### Confirmation Dialogs (`ModexAlertDialog`)
- **Role:** Strictly for brief interruptions, destructive confirmations, error details, single-field quick prompts, and nested dialogs opened on top of an already-open bottom sheet or drawer (`ModelSettingsDialog`).
- **Structure:** `mocha-base` container, `0dp` tonal elevation, `20dp` corners, `title-medium` SemiBold title, `body-medium` text, `TextButton` cancel + `TextButton` (or `Button` for critical primary/restore actions) confirm. Destructive confirms use `mocha-red`.

### Cards & Lists
- **Home / Account / Settings Cards:** `mocha-mantle` fill, `16dp` radius, `0.5dp` `hairline` border, `16dp` internal padding.
- **Sessions List:** Slide-over left sidebar opened/closed via header action or 1-hand horizontal swipe (`→` open from chat, `←` close from sessions, yielding to horizontal scrollables); uppercase `label-small` section headers (`PROJECTS`, `RECENTS`, `ARCHIVED`), actionable empty-state cards when empty, `12dp` `mocha-mantle` collapsible project cards, `10dp` session rows (`mocha-surface` + `1dp` `mocha-blue` 50% border when selected), a thumb-zone Host quick strip (`<host · status>`, `Hosts`, guarded `Disconnect`), and a bottom bar (`Filter`, `Search`, `(+)` menu with `New chat` / `New project`).
- **Attachment Viewer (`AttachmentViewer`):** Floating bottom toast (`Saved to Downloads` / `Already in Downloads` / `Saved` + `Open`) auto-dismissing after ~3.8s above the bottom action bar instead of persistent top strips.

## Do's and Don'ts

### Do:
- **Do** use `ModexBottomSheet` + `SheetGroupCard` + `SheetActionRow`/`SheetSwitchRow` for every creation, configuration, and picker flow.
- **Do** use `ModexAlertDialog` for short confirmations, destructive prompts, errors, and stacked dialogs over an open sheet.
- **Do** put primary creation actions where users look for them with clear text labels without duplicating the same button twice on one screen (e.g., the bottom-bar `(+)` creation menu with `New chat` / `New project`, an actionable empty-projects card when empty, and `New project…` inside the `New conversation` project dropdown).
- **Do** align path fields at full width with `Browse…` on the label row so remote paths never clip or misalign.
- **Do** use `ModexSegmentedControl` (`CircleShape` concentric Full-Pill) for 2–3 way mode toggles and `ModexPickerButton` (`CircleShape` Full-Pill) for dropdown selectors.
- **Do** preserve layout geometry during transient states: keep prior content mounted (`alpha ≈ 0.55f`), reserve fixed `minWidth`/`minHeight` slots for swapping labels/spinners, overlay `2dp` progress bars inside a `Box`, and render uploads in-place inside the attachment chip strip or floating pills outside measured containers.
- **Do** verify rendered Android layouts on the emulator (`adb exec-out screencap -p`) at real phone density and inspect contrast, clipping, and alignment before shipping.

### Don't:
- **Don't** hide creation actions behind bare, unlabeled generic icons (like a plain folder icon in a top bar).
- **Don't** mix raw Material `AlertDialog` defaults (`28dp` radius, `headlineSmall` titles), raw `androidx.compose.material3` button imports, and custom blue-bordered tab boxes on the same flow.
- **Don't** repeat identical helper text right under a dropdown (such as printing `"Outside projects"` directly below an `"Outside projects"` button).
- **Don't** hardcode raw hex or `Mocha.*` colors when `LocalModexPalette.current` provides the semantic role.
- **Don't** introduce Material ripple waves, colored drop shadows, nested cards, or oversized hero app bars.
- **Don't** insert transient `LinearProgressIndicator` rows into `Column(spacedBy(...))`, stack upload/error rows between attachments and the composer input, collapse loaded blocks into shorter skeletons on refresh, or mount active subagent pills inside compact app-bar title rows.
- **Don't** ship touch targets smaller than `48dp` or omit disabled, loading, empty, and error states.
