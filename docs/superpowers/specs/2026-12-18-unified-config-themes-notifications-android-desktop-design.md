# Design Spec: Unified Config (`~/.config/modex/`), Multi-Theme TUI, Cross-Client Notifications & Android-Twin Desktop

**Date:** 2026-12-18
**Base Revision:** `main @ 8c62f84` (`v0.1.0-dev.101`)
**Status:** Approved by `bradar` (Wave 1 active; Waves 2 & 3 follow in dedicated PRs)

---

## 1. Goals & Scope

Bring Modex's Desktop (`modex ui` / `modex-desktop`) and Horizon Surface TUI (`modex`) into 100% design, personalization, configuration, and notification harmony with Modex Android ([DESIGN.md](../../../DESIGN.md)):

1. **Real Persistent Config Directory (`~/.config/modex/`, Wave 1):** Replace Desktop's WebView-only `localStorage` isolation and TUI's 1-field `tui.json` with a clean split disk configuration shared across `modex` TUI, `modex ui` browser cockpit, and `modex-desktop` Tauri v2.
2. **TUI Full 19 Themes, 9 Accents & Rich Personalization (Wave 1):** Bring all 19 curated Dark/Light palettes + 9 accent presets (with Plan-mode hue collision avoidance and zero-background terminal glass preservation) to `internal/tui`, plus transparent prompt slab option, left/right/auto/width sidebar controls, info-element toggles, compact message density, and customizable keybindings.
3. **OS & In-App Notifications across TUI + Desktop (Wave 2):** Unify Android's subagent-quiet, `notification_context`-powered notification routing (`ModexViewModelNotifications.kt`) across TUI and Desktop/Web UI, using a shared Go `internal/notify` dispatcher (`notify-send`/D-Bus, `osascript`, Windows Toast) plus SSH-friendly `OSC 9`/`OSC 777` terminal escapes in TUI and interactive clickable in-app banners + focus-aware OS alerts on Desktop.
4. **Desktop "Android Enlarged" 3-Column Redesign & Rich Settings (Wave 3):** Retain Desktop's 3-column layout (toggleable Left Sidebar + widened toggleable Chat + toggleable Right Inspector/Preview) while porting Android's 45 geometric strokes ([ChatIcons.kt](../../../android/app/src/main/java/dev/modex/ChatIcons.kt)), Roboto/mono typography hierarchy, `0.5px` flat tonal surfaces (`10/12/14/18px`), circular `+`/`Send`/`Stop` controls, `Standard`/`Wide`/`Full` chat widths, and rich Desktop Settings (Zoom, UI/Mono/Terminal fonts & sizes, density, `SendOnEnter`, info visibility, custom keybindings, quick open `~/.config/modex/`).

---

## 2. Architecture Decisions & Trade-offs

### 2.1 Configuration Storage (Approach 1A)
- **Chosen:** Split into **three files** inside `MODEX_CONFIG_DIR` or `os.UserConfigDir()/modex` (`~/.config/modex/` on Linux, `~/Library/Application Support/modex/` on macOS, `%AppData%\modex\` on Windows):
  - `config.json`: cross-client shared preferences (`theme_mode`, `dark_theme`, `light_theme`, `accent`, `lang`, `detail_mode`, `notifications`).
  - `tui.json`: TUI-specific layout, prompt transparency, chrome visibility, OSC notifications, and `keybindings` (backward compatible with existing `show_home_recent`).
  - `desktop.json`: Desktop/Web UI zoom, typography, chat width, density, sidebar/inspector/terminal layout, composer behavior, and `keybindings`.
- **Rejected alternative (1B):** Single monolithic `config.json` containing `shared`, `desktop`, and `tui` trees — rejected because running TUI and Desktop concurrently would increase lost-update overwrite risk across unrelated keys without file-level isolation.
- **Safety & compatibility:** Partial JSON always merges onto defaults so existing `{"show_home_recent": true}` files preserve all new defaults cleanly; writes use `0o700` dir / `0o600` temp-file + `Sync` + atomic `Rename`.

### 2.2 OS & In-App Notifications (Approach 2A)
- **Chosen:** Shared Go `internal/notify` service invoked by TUI directly (plus `OSC 9`/`777` fallback when enabled/SSH) and by `internal/webui` via loopback `/api/notify` + WebSocket click-to-focus callbacks in Tauri v2, paired with Android-style interactive in-app banners on Desktop and top-right glass toasts in TUI.
- **Rejected alternative (2B):** Tauri notification plugin only — rejected because Linux WebKitGTK blocks Web Notification API reliably and `modex ui` browser sessions plus `modex` TUI would lack OS alerts.

### 2.3 Desktop UI Parity & Layout (Approach 3A)
- **Chosen:** Keep Desktop's 3-column desktop ergonomics (each side pane independently toggleable via compact toolbar buttons/shortcuts, widened scrollable chat viewport defaulting to `wide` `1120px` + `standard`/`full` modes) while replacing chrome icons with SVG ports of Android `ChatIcons.kt`, defaulting UI typography to Roboto, tightening controls to [DESIGN.md](../../../DESIGN.md) flat tonal metrics, and adding rich Desktop settings.
- **Rejected alternative (3B):** Keep Lucide icons and CSS tweaks only — rejected because icons, strokes, and composer silhouettes still diverged visually from Modex Android.

---

## 3. Exact Config Schemas & HTTP Contract

### `config.json` (`SharedConfig`)
```json
{
  "version": 1,
  "theme_mode": "dark",
  "dark_theme": "catppuccin-mocha",
  "light_theme": "catppuccin-latte",
  "accent": "theme",
  "lang": "en",
  "detail_mode": "vibe",
  "notifications": {
    "in_app": true,
    "os": true,
    "on_turn_completed": true,
    "on_turn_failed": true,
    "on_decision_required": true,
    "sound": false,
    "when_unfocused_only": true
  }
}
```

### `tui.json` (`TUIConfig`)
```json
{
  "show_home_recent": false,
  "transparent_prompt": false,
  "sidebar_position": "left",
  "sidebar_default": "auto",
  "sidebar_width": 32,
  "show_header_meta": true,
  "show_footer_hints": true,
  "show_workspace_path": true,
  "show_quota_in_sidebar": true,
  "compact_messages": false,
  "osc_notifications": true,
  "keybindings": {
    "palette": "ctrl+p",
    "toggle_sidebar": "ctrl+b",
    "toggle_detail": "ctrl+d",
    "toggle_expand_step": "ctrl+o",
    "copy_last": "ctrl+y",
    "paste_clipboard": "ctrl+v",
    "switch_mode": "shift+tab",
    "newline": "alt+enter"
  }
}
```

### `desktop.json` (`DesktopConfig`)
```json
{
  "zoom": 100,
  "ui_font": "roboto",
  "ui_font_size": 14,
  "mono_font": "jetbrains-mono",
  "mono_font_size": 13,
  "terminal_font_size": 13,
  "chat_width": "wide",
  "density": "comfortable",
  "sidebar_position": "left",
  "sidebar_open": true,
  "inspector_open": false,
  "inspector_tab": "session",
  "terminal_open": false,
  "transparent_composer": false,
  "send_on_enter": true,
  "show_topbar_usage": true,
  "show_topbar_path": true,
  "show_composer_hints": true,
  "expanded_projects": [],
  "keybindings": {
    "palette": "ctrl+k",
    "toggle_sidebar": "ctrl+b",
    "toggle_inspector": "ctrl+i",
    "toggle_terminal": "ctrl+`",
    "toggle_preview": "ctrl+shift+l",
    "toggle_mode": "ctrl+m",
    "toggle_detail": "ctrl+d",
    "zoom_in": "ctrl+=",
    "zoom_out": "ctrl+-",
    "zoom_reset": "ctrl+0"
  }
}
```

### `internal/webui` Config Endpoints
- `GET /api/config` (`Authorization: Bearer <token>`): returns `clientconfig.Bundle` `{ config_dir, shared_exists, desktop_exists, tui_exists, shared, desktop, tui }`.
- `PUT /api/config` (`Authorization: Bearer <token>`, `64 KiB` body cap): accepts partial `{ "shared"?: {...}, "desktop"?: {...} }`, merges onto existing persisted values without clobbering unmentioned keys, normalizes/clamps bounds, atomically saves changed file(s), and returns updated `Bundle`.
- `POST /api/config/reset` (`Authorization: Bearer <token>`): resets `"shared"`, `"desktop"`, or `"all"` back to defaults and returns updated `Bundle`.

---

## 4. Phased Delivery Plan

- **Wave 1 (Current PR — `feat/unified-config-and-tui-themes`):**
  - `internal/theme`: exact Go port of all 19 themes + 9 accents & Plan-collision resolver (`desktop/src/theme/catalog.ts`).
  - `internal/clientconfig`: `~/.config/modex/{config.json, tui.json, desktop.json}` store, normalization, keybinding validator, unit tests.
  - `internal/tui` + `cmd/modex/tui.go`: race-free `tuiPalette`, `/theme`, `/accent`, `/keys`, upgraded scrollable `/settings`, transparent prompt box, left/right sidebar + width + default state, chrome toggles, compact spacing, configurable keybindings.
  - `internal/webui` `/api/config*` + `desktop/` store migration (`localStorage` initial-paint cache -> `/api/config` disk sync) + config directory display in `SettingsModal`.
  - Local `modex` (`-tags embed_webui`) preview install, leaving `cmd/modex-host/` and live `modex-host` untouched.
- **Wave 2 (Next PR):** `internal/notify`, TUI `In-App` + `OS`/`OSC` background turn/decision alerts, Desktop clickable `InAppNotification` banner stack + OS alert dispatch + Tauri focus/click routing + notification toggles in Settings across TUI & Desktop.
- **Wave 3 (Final PR):** Desktop Android-twin visual overhaul (`ChatIcons.kt` SVGs, Roboto default, widened `1120px`/`full` chat stage, `52px` compact TopBar, `18px` rounded composer & circular buttons, `SheetGroupCard` settings/inspector surfaces) + full Desktop Appearance/Typography/Layout/Keybindings Settings controls + desktop screenshot & Tauri bundle verification.
