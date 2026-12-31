# Changelog

All notable changes to Modex are documented in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and releases are published on [GitHub Releases](https://github.com/warmdev17/modex/releases) (now `v0.2.0-beta.*` Public Beta; earlier `v0.1.0-dev.*` development previews are archived on GitHub Releases).

## [Unreleased]

## [v0.2.0-beta.1] - 2026-12-31

### Added
- **Unified Liquid Glass Web Relay & Showcase (`modex.io.vn`):** Redesigned all 4 zero-JS embedded Cloud Relay templates (`login`, `register`, `device`, `account` in `internal/cloud/web.go`) with Catppuccin Mocha Dark / Latte Light frosted glass, fixed 4-stop ambient aura, inline Modex mark, borderless full-pill buttons, and strict CSP. Upgraded `site/` with a Dark/Light Glass theme toggle, 11 fresh privacy-safe `v0.2.0-beta.1` screenshots across Android/Desktop/Horizon TUI/Cloud Relay, and an embedded 1080p EN/VI Remotion product tour (`modex-demo-{en,vi}.mp4` release assets + local posters/WebVTT captions).
- **Horizon TUI full-session `prompt_index` jump & `/computer` slash controls:** Wired full-session `prompt_index` jumping (`Ctrl+G` / `/prompts`) and added `/computer [status|stop|reload-ext]` directly inside `internal/tui` (keeping surface scope clean without unnecessary host device quick controls).
- **Bridge RPC allowlist for remote extension reload:** Explicitly allowlisted `computer/browser/reload_extension` inside `internal/bridge/protocol.go`.

### Changed
- **Public Beta milestone (`v0.2.0-beta.1`) & Android `versionCode` offset bump:** Promoted Modex from `v0.1.0-dev.*` previews to `v0.2.0-beta.1` Public Beta, refreshed bilingual documentation (`README.md`, `README.vi.md`, `docs/`, `docs/vi/`, `deploy/cloud-relay/README.md`), and bumped `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1077 → +1079` so CI run `#40` produces `versionCode 1119` above previous previews (`1117`).

### Fixed
- **CI determinism for discovery & TUI quit tests:** Isolated `HOME`/`CLAUDE_CONFIG_DIR`/`XDG_*` and missing binary paths in `cmd/modex-host/agent_discovery_test.go`, added `Router.HasFreshDiscovery` guard in `internal/antigravity/discovery.go` and `cmd/modex-host/agent_chat.go`, and switched `internal/tui/tui_test.go` quit testing to `io.Pipe()` with `sync.Once` and bounded `Done()` waits.

## [v0.1.0-dev.129] - 2026-12-31

### Added
- **Cross-Platform Computer Use v3 IPC & Zero-UAC Windows Native Messaging:** Replaced OS stubs with cross-platform `AF_UNIX` IPC and browser bridge transports across Linux, macOS, and native Windows 10 1803+/11 (`shortUnixSocketPath` ≤ 95 bytes with deterministic private temp-dir fallback), added zero-UAC Windows `HKCU` Native Messaging registry registration (`browser_registry_windows.go`), and enabled full `modex-computer` MCP/browser tests on macOS and Windows (`f4c69f9`, `d2de9df`). *(Virtual Desktop Sandbox remains Linux-only.)*
- **Chrome tab close action setting (`detach` default vs `close`):** Added `extension_tab_close_action` (`"detach"` | `"close"`) across Go host, Desktop, and Android, synchronously removing closed `ext:<id>` tabs, hiding dead `×` buttons on unshared Chrome tabs, and clearing stale frames cleanly (`35b2fc9`, `af3432b`, `403e7ec`).
- **`browser_batch`, `browser_type(submit)`, & remote **Reload extension** (`v0.3.0`):** Added `browser_batch` (1–8 sequential steps with Domain Guard and Auto-Takeover on every step), `browser_type(submit=true, include_snapshot=true)`, `computer/browser/reload_extension` RPC, and 1-tap **Reload extension** buttons plus `browser_batch` tool scoping on Desktop and Android (`9b1bea7`, `9d17c41`, `37c78fc`).

### Changed
- **Release Android `versionCode` offset bump:** Updated `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1075 → +1077` (`versionCode 1116` at run `#39`, upgrading cleanly over `v0.1.0-dev.128` `1113` and local `preview.2` `1115`).

### Performance
- **CDP `Page.startScreencast` push streaming, zero-redecode JPEG & persistent Linux `ffmpeg` MJPEG grabber (Chrome Companion `v0.3.0`):** Added push-based screencast streaming for both the internal browser and Chrome Companion `v0.3.0` (`DefaultStreamMaxFPS = 10`, clamp `1..15`), zero-redecode CDP JPEG passthrough, a persistent lazy Linux `ffmpeg` MJPEG grabber with `5s` idle reaper, event-driven `Page.loadEventFired` settle, and ref-safe compact DOM deltas (`662ceeb`, `9b1bea7`).

### Fixed
- **SPA `<script>` text leak & restricted-tab `browser_navigate` fallback:** Switched `extractCleanText` / `cdpReadPageState` to `innerText` when hidden tags are present and waited past blank `complete` SPA shells so YouTube no longer leaks inline `window.WIZ_global_data` scripts; added a Domain-Guard-checked `chrome.tabs.update` fallback in Chrome Companion `v0.3.0` so `browser_navigate` works smoothly on restricted-scheme tabs (`chrome-extension://`, `chrome://`) without opening a redundant tab (`8471952`).
- **Android composer stale text / stray spinner on `turn/start` & live timer kerning:** Decoupled `turn/start` from `steeringDrafts` via `turnStartDrafts` so the composer clears immediately (0ms) with no stray spinner on `sessionOptions` runtimes (restoring draft on rejection/invalid ack), added `PromptDrafts.externalRevision` + `clearExternally`/`restoreExternally` + `ComposerTextSync.applyExternal`, locked `BasicTextField(readOnly = steerSending)` during `turn/steer`, and replaced `fontFeatureSettings = "tnum"` with `letterSpacing = 0.sp` on `LiveTurnActivityRow` duration text to fix wide digit spacing on OxygenOS/ColorOS fonts (`46a6d94`, `a15d88a`).

## [v0.1.0-dev.128] - 2026-12-30

### Added
- **3-Tier Compact Turn History, Lazy Turn Activity & Full-Session Prompt Jump (Go Host, Android & Desktop):** Added `internal/historycompact`, the `"compact_history"` capability, and the read-only out-of-band `threads/turn_activity` RPC across Antigravity, Claude Code (+ subagents), Codex, and OpenCode; enabled whole-turn `view="compact"` pagination, bidirectional `turn:<N>` jump & `after_cursor` forward loading, full-session `prompt_index` (cap 500), lazy `TurnActivitySheet` (Android) / `ActivitySteps` (Desktop) with bounded caches and Retry, and 1-tap `Previous prompt` / `Ctrl+G` jumps across long sessions without manual `Load earlier` paging (`7d833ec`, `631a1c1`, `22fa4b9`).
- **Collapsible `PROJECTS` sidebar & `Collapse all` (Android & Desktop):** Added persisted `projects_collapsed` toggling on the `PROJECTS` header (project count, active-turn spinner when hidden, auto-expand on search/filter), a trailing `Collapse all` folders action, and reordered Android `SessionsScreen` so quick-prev-chat and `PINNED` appear above `PROJECTS` for immediate access to `RECENTS` (`be78f5b`).
- **Desktop custom auto-hiding `ModexVideoPlayer`:** Added a Catppuccin video player in `FileViewerModal` that auto-hides controls during playback (`1800ms`) and toggles controls cleanly when clicking empty video stage (`3fe393d`).

### Changed
- **Release Android `versionCode` offset bump:** Updated `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1071 → +1075` (`versionCode 1113` at run `#38`, upgrading cleanly over `v0.1.0-dev.127` `1108` and local `preview.4` `1112`).
- **Desktop composer & Computer Use ergonomics:** Removed accidental `Backspace` attachment deletion (use `×` only), tightened the inline `Take Over` pill (`max-width: 420px`), and added explicit **Share & View** browser tab actions on Android & Desktop (`3fe393d`, `d6449a8`, `9d1960f`, `7bb1bd4`).

### Performance
- **Fast agent web reading (`modex-computer` & Chrome Companion `v0.2.0`):** Switched `browser_observe` to DOM-first (`include_screenshot=false` default, parallel capped JPEG when requested), introduced a zero-reflow fast DOM walk (`maxVisited=4000`, `href`, scroll telemetry, CSS `scopeQuery`) and structured `full_text=true` 14k-char reader skipping boilerplate chrome, enabled auto-snapshots on `browser_navigate`/`browser_click`/`browser_scroll`, tightened action settle waits, and parallelized extension debugger attach/overlay mount skipping redundant `mouseReleased` prepareInput (`b4c8cb1`, `f36f4d1`).
- **Fast structural `history_revision` & compact turn payloads:** Replaced heavy full-payload hashing on Antigravity/Claude with fast structural `history_revision` and shrunk long-session initial loads to compact turn summaries plus lazy step fetching.

### Fixed
- **No auto-attach / `"started debugging"` banner on Chrome launch:** Gated passive `frameLoop` capture on `shared || attached`, honored `auto_attach=false` in Chrome Companion passive CDP, and reset `viewerCount` cleanly on disconnect (`228e297`, `faa8b42`, `9d1960f`, `7bb1bd4`).
- **Computer Use cross-session isolation, reliable Chrome auto-release on turn end & clean Stop:** Scoped live browser preview cards strictly to the turn/thread driving Computer Use, auto-released agent-controlled Chrome tabs immediately when the driving turn finishes or interrupts (with `isThreadBusy`/`activeTurnCount` tracker-poisoning protection, `conv_*` wire-ID resolution, `4s` detach timeout, and `openerByTabId` cleanup), cleanly dismissed live cards on Stop/unfreeze, and suppressed red `panic_stop_active`/`tab_not_shared` frame errors (`9d899aa`, `789b46b`, `d6449a8`, `fbccb91`).
- **Phantom empty-reply notes & Desktop startup reconnect banner flash:** Marked unmatched historical reconciled Antigravity subagents as `:summary:` entries, ignored subagent-only rows in Desktop empty-reply checks, and added a `2500ms` quiet-reconnect grace suppressing transient `"modex-host is unreachable"` startup flashes (`8268a75`, `3fe393d`).

## [v0.1.0-dev.127] - 2026-12-30

### Added
- **Modex Computer Use v1 & v2 (Go Host/MCP, Chrome Companion `v0.2.0`, Android & Desktop):** Added an isolated Linux Xvfb virtual sandbox, persistent internal CDP browser, and Zero-Trust **Chrome Companion MV3 (`v0.2.0`)** extension over Native Messaging (zero open TCP debug ports, deterministic Extension ID `hcigamnkpkhfdhjkeneogiapeobdceip`), complete with 1-click **Connect Browser** discovery and **Register `modex-computer` MCP** across Codex, Claude Code, OpenCode, and Antigravity (`1a3a20d`, `fca4526`, `7c3ddbb`, `4a44938`, `2b73fa8`, `3767443`, `51e5b15`, `38d3c1f`).
- **`@tab:` targeting, inline chat previews & smart browser actions:** Added clean `@tab:` tab chips with hidden `[Modex Browser Target]` metadata blocks, zero-extra-CDP `360px`/16 KiB overview thumbnails, Codex-style inline browser preview cards (`148dp`/`148px` fixed viewport, Zero-Layout-Shift) with `80x45` summary thumbs and 4-step Activity filmstrips on Android & Desktop, `browser_wait` / auto-settle, `browser_select`, `browser_fill_form` (upfront ref validation, child-tab waiter), and workspace-confined `browser_upload` (`53a1486`, `da3dd93`, `07df71b`, `6e035c2`).
- **Open Shadow DOM / iframe snapshots & Zero-Trust `browser_network` inspector:** Extended DOM snapshots through open Shadow DOM (depth 6) and same-origin iframes (depth 3, border+padding offset) with composed-tree modal checks and feed deduplication, plus a header-free, body-free, query-redacted `browser_network` ring buffer (50/tab, 200 total) (`bc1e783`, `1b8a1eb`).
- **Zero-Trust Domain Guard, Auto-Takeover & Point-to-Prompt Element Picker:** Added fail-closed `DomainDenylist`/`DomainAllowlist` (denylist always wins, default banking/vault blocklist), sensitive-action Auto-Takeover (password/OTP/card/payment/delete) with amber Chrome overlay v3 and `v0.2.0` version-mismatch handshake, **Point-to-Prompt Element Picker** (`computer/browser/pick` read-only RPC, cropped highlighted thumbnails, overlay v4 hover picker with token-authenticated `__modexCompanionPick`, fail-closed raw-tab domain guard, sensitive password/OTP/2FA/card/CVV input value redaction, Android & Desktop Pick mode without Take Over, composer element chips, `turn/steer` cleanup, and clean user bubble pills), plus deterministic `scripts/package_extension.py` bundling CWS (`key` stripped) and unpacked (`key` kept) Chrome Companion ZIPs into GitHub releases (`b1c54f5`, `f9f2744`, `cc1f5f2`, `2b60843`, `0b88a12`, `fdd6566`, `a8891c3`, `823e727`, `56cd25b`).

### Changed
- **Release Android `versionCode` offset bump & extension release bundling:** Updated `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1053 → +1071` (`versionCode 1108` at run `#37`, upgrading cleanly over `v0.1.0-dev.126` `1089` and local `preview.18` `1107`) and bundled `modex-browser-companion-v0.2.0-{cws,unpacked}.zip` into `checksums.txt` and release assets.
- **Claude MCP approval ergonomics & Computer View polish:** Added read-only `modex-computer` auto-allow, `Allow session` MCP permission grants, automatic tagged-tab authorization, Light-mode Liquid Glass optics polish, compact landscape Computer View sheet controls, and removed the noisy action log UI (`33535d1`, `7af3de2`, `fec0cda`, `f134a1a`, `f1f8f0a`).

### Performance
- **RAM/GPU streaming diet & zero-extra-CDP previews:** Throttled live thinking dots, offloaded Android code highlighting, optimized history cache eviction, skipped redundant pre-click captures, and reused cached frames for overview/element crop thumbnails (`ecfe168`, `b87fa96`, `da3dd93`).

### Fixed
- **Crash recovery & offline UX:** Recovered corrupt `engine.json` on boot, paused interrupted active goals, preserved cached chat on drops, added offline/host-restarted turn banners across Android & Desktop, and added automatic retry when Relay reconnects (`918eb47`, `6d4d445`, `5da5e30`).
- **OpenCode deadlock, security hardening & cross-OS portability:** Resolved OpenCode deadlock and security findings (`3bf7ad3`), prevented Chrome overlay click/screenshot occlusion with `OVERLAY_VERSION` hot-upgrades (`2ae7032`, `6bf2123`), tracked child tabs & purged closed-tab frames (`b87fa96`), fixed Android landscape composer cutout seams & empty-draft browser tab persistence (`697c2ed`, `fec0cda`), and fixed Windows browser teardown & macOS/Windows CI test portability (`a435572`).

## [v0.1.0-dev.126] - 2026-12-28

### Added
- **Branded uncached-history loading screen & instant cached switching (Android & Desktop):** Switching to a session without cached history now overlays a full-pane Modex loading screen (translucent aurora scrim, dimmed shimmering bubbles, breathing Modex mark, and frosted status capsule with Zero-Layout-Shift) across Android (`ChatPane.kt`, `AgentConversationScreen.kt`, `ModexSkeleton.kt`) and Desktop (`ChatTranscript.tsx`, `SplitChatPane.tsx`, `controls.css`, `glassy.css`); revisiting cached sessions renders history immediately while refreshing in the background (`pendingSelectedThread` on Android, `getCachedMessages` on Desktop).
- **Android Share Target, Quick Settings Tile, diff line comments & orchestrator presets:** Added native Share Target intake, Quick Settings Tile, hunk-level Git stage/unstage/discard controls, diff line comments, orchestrator workflow presets, and host-synced prompt snippets across Android, Desktop, and `modex-host` (`5cea787`, `ccaf44b`, `faad1e7`, `a51afbf`, `f682ddf`).
- **Desktop Liquid Glass, custom checkboxes & Android parity:** Upgraded Desktop to Gaussian frosted Liquid Glass modals (`0.72/0.78`), pearl switches aligned to accent, custom `.mx-checkbox`, aurora `index.html` backdrop, 45 `lucide-react` icons, Onboarding backdrop/custom-hex parity, queued attachments with Pause/Resume, and reconnect running spinners (`33cdf9d`, `d0aeb2e`).
- **Cloud SSH key cleanup on Android:** Added in-app authorized key listing with single/bulk cleanup and reliable SSH device key revocation before endpoint unregister and logout (`456e776`, `9227718`).

### Changed
- **Borderless soft-tonal buttons & unified Liquid Glass UI (`DESIGN.md`):** Adopted borderless soft-tonal buttons, real Android Liquid Glass backdrop blur + AGSL lenses + aurora backdrop capture + aurora launch overlay, single-surface popups, 55 Lucide vector icons, accent-aligned switches without thumb gloss ears, unified composer right-cluster spacing across Codex/Antigravity/OpenCode, and soft edge fade across bars (`96c73e8`, `4affd13`, `4197e9f`, `02afe28`, `d160001`, `6c93f48`, `2ff0e0d`).
- **Android Zero-Trust hardening, memory hygiene & lint cleanup:** Added Android 12+ `data_extraction_rules.xml` (`fullBackupContent="false"`), `onTrimMemory` cache pruning in `ModexApplication`, and cleared 76 Android lint warnings/hints (down to 18 external/logo warnings, **0 code/security warnings, 0 hints, 0 errors**).
- **Release Android `versionCode` offset bump:** Updated `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1036 → +1053` (`versionCode 1089` at run `#36`, upgrading cleanly over `v0.1.0-dev.125` `1071` and local `preview.17` `1088`).

### Performance
- **Desktop hidden-tab timer throttling:** Paused `LiveTurnActivity` and `OrchestratorView` 1s tick intervals while `document.hidden` is true, catching up immediately on `visibilitychange` (`8473e72`).
- **`modex-host` idle agent server reaping & child MCP process-group isolation:** Isolated agent server child processes into dedicated Unix process groups (`internal/procgroup/`, `Setpgid` + `-pgid` + descendant cleanup, avoiding Linux `Pdeathsig` thread-exit kills) across Codex, Antigravity, OpenCode, and Claude Code so orphan MCP servers are reaped together with their agent; added automatic idle reaping (`15m` for workspace Codex/Antigravity/OpenCode servers, `45s` for standalone Antigravity discovery clients with generation-guarded timers and transparent lazy respawn).

### Fixed
- **Android `ChatPane` D8 `>256`-register spiller crash:** Grouped 28 optional `ChatPane` parameters into 3 `@Stable` config data classes and extracted `ChatEmptyStateHero` / `ChatTranscriptFloatingOverlays`, reducing `ChatPane` from 67 → 42 params and `registers` to `241` (`< 256`) so D8 no longer clobbers `promptJump` (`a58daed`).
- **Android launcher icons, skeletons & security/UX hardening:** Restored `mipmap-anydpi-v26` adaptive launcher icons, added empty-chat agent & model skeletons preventing reconnect fallback flashes, hardened share target/non-destructive snippet sync, and improved Light+Glassy contrast (`35de748`, `8515e38`, `4700320`, `14e0ab5`).
- **Host/TUI & Desktop safety fixes:** Hardened git hunk CRLF/typechange handling, snippet locking, cross-thread search jump scrolling, cached bookmarks, and Desktop `GitPanel` synchronous diff selection (`d150b3f`, `ded9aec`, `33cdf9d`).
- **Android offline/captive-portal detection, sign-out guard & error clarity:** Added reactive `DeviceNetworkStatus` detection, hid stale `"Online"` cloud host badges offline, blocked offline Sign out to avoid orphaned Modex Cloud SSH keys, replaced raw `"Read timed out"` / misleading `"Relay TLS verification failed"` messages, and floated offline/Cloud error notices in a swipe-dismissible frosted bottom pill (`HomeFloatingNoticePill` via `ModexLiquidGlassScaffold.floatingOverlay`) so `"Modex Cloud"` and cards never shift (`ConnectionService.kt`, `RelayClient.kt`, `ConnectionFailure.kt`, `CloudAccount.kt`, `AccountScreen.kt`, `ConnectionHome.kt`, `LiquidGlass.kt`, `WorkspaceShell.kt`).
- **Desktop rounded-card scrollbar corner clipping:** Inset `.mx-steps-list-scroll` inside the clipping `.mx-steps-list` card and switched WebKitGTK scrollbars to floating inset pills with rounded-overlay track margins (`ActivitySteps.tsx`, `app.css`).
- **Windows Go test env isolation:** Cleared `APPDATA`/`USERPROFILE` in `TestSnippetsDecodeDrainAndHandlers` unavailable-dir test (`cmd/modex-host/snippets_test.go`, `8ed6987`).
- **`Previous prompt` top-alignment & instant uploaded image preview (Android & Desktop):** Aligned Android `Previous prompt` jumps beneath the app bar in reversed transcripts (`computeReversedTopAlignScrollOffset` / `scrollToItemAtTop`) and seeded local image preview caches on upload (Android disk+8 MiB memory `LruCache` checked before SFTP `lstat`, Desktop bounded Blob LRU cache in `wsClient.ts`) so newly uploaded images open instantaneously without a second fetch or spinner flash.

## [v0.1.0-dev.125] - 2026-12-27

### Added
- **Word-level inline diff (Desktop & Android):** Added bounded LCS word-level inline diff highlights on Desktop (`Unified` and `Split` modes, 600-char/line and 200-pair/diff guards) and Android (`WordDiff.kt`, Unicode `\p{M}` Vietnamese combining-mark support, WCAG contrast verified across all 19 themes).
- **Android Git Diff Pro & Desktop Git shortcuts:** Added `All`/`Staged`/`Modified`/`Untracked` status filters, `Prev`/`Next` hunk navigation, and draft-only `"Ask agent to review diff"` with dynamic Markdown fences on Android; added Git panel keyboard navigation (`j`/`k` files, `[`/`]` hunks) on Desktop.
- **Prompt Snippets v2 (Desktop & Android):** Added `{{branch}}`, `{{workspace}}`, and `{{agent}}` variables plus pin/reorder controls; Android protects pinned snippets from eviction at cap, and Desktop wires live `activeBranch` (`git/status`), controlled pin/vars, and host-switching fences (`useSnippetsController.ts`).
- **Session Insights v2 (Desktop & Android):** Added 6-category tool breakdown and fixed-slot `Copy summary` Markdown export with EN/VI parity across both Desktop and Android.
- **Desktop read-only Shortcuts reference:** Added a read-only keyboard shortcuts reference card in Settings → Shortcuts (`ShortcutsTab.tsx`).
- **Go TUI `/search`, `/bookmark`, and `/insights` parity:** Added `Ctrl+Shift+F` `/search` with Vietnamese normalization, UTF-8-safe byte caps, and synthetic `msg-<idx>` in-thread jump; `/bookmark` (`0600` atomic store, cap 200/host, thread-delete pruning); and `/insights` (context bar, 6-category tool breakdown, real wire `duration_ms` decoding, and copy/export Markdown).

### Changed
- **Monolith slim-down & Android polish:** Slimmed `GitPanel.tsx` and `Sidebar.tsx` on Desktop and `WorkspaceGitSheet.kt` and `SessionsScreen.kt` on Android; switched Android diff quote bar to opaque glass, wired explicit `onDraftReview` callbacks, raised unpinned pin icon contrast, and reached **0 Kotlin deprecation warnings**.
- **Release Android `versionCode` offset bump:** Updated `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1034 → +1036` (`versionCode 1071` at run `#35`, above `v0.1.0-dev.124` `1068` and local `preview.2` `1070`).

### Fixed
- **Desktop `SplitChatPane` suspense stall (`Ctrl+\`):** Converted `SplitChatPaneHost` and `useSecondaryPane` split-ratio helpers to static imports in `App.tsx`, eliminating WebKitGTK React 19 `<Suspense>` `DidCapture`/`RetryLane` stalls under MRU + `Ctrl+F` activity while keeping the entry chunk at `~374 kB` (`0` Vite warnings).
- **Go TUI host-switch & insights edge cases:** Reset overlays when switching hosts, closed `OverlayInsights` on remote thread deletion, ensured fallback directory creation (`os.MkdirAll`), and cleared `lastUserAt` when wire `duration_ms` is present.
- **Test stability:** Fixed the `codeQuoteAndSplitPane.test.tsx` React batching race and hardened `AutoFollowSmoke.kt` guest-GPU swipe and sheet awaits.

## [v0.1.0-dev.124] - 2026-12-27

### Added
- **Global cross-session search (Desktop & Android):** Added `Ctrl+Shift+F` global search (`GlobalSearchModal` with distinct `Clear` text pill vs `Close` `×` button) on Desktop and top-bar Search in Android Sessions, powered by Vietnamese NFC/NFD and tone-order normalization.
- **IDE Markdown upgrades (Desktop & Android):** Added GitHub Callouts, collapsible `<details>` blocks, and table `Copy MD` / RFC 4180 CRLF `Copy CSV` actions across both Desktop and Android.
- **Git panel `Unified | Split` diff & Agent commit draft:** Added `Unified | Split` diff toggle on Desktop and draft-only `"Draft commit with Agent"` on both Desktop and Android.
- **Message Bookmarks & Session Insights (Desktop & Android):** Added per-host message bookmarking (`★`, cap 200/host with thread-delete pruning) and Session Insights analytics charts (zero-dependency SVG on Desktop, Compose `Canvas` on Android).
- **Go fuzz, `-race` & checkpoint stress coverage:** Added Go fuzz/race and checkpoint stress tests to harden host and runtime reliability.

### Changed
- **Glassy UI & opacity polish (Android & Desktop):** Paired sheer Glassy chrome bars, sidebars, titles, prompt capsule, and cards over the Aurora backdrop with opaque modals (`0.95–0.97`) and opaque floating overlays (popovers, dialogs, `/` & `@` pickers, follow-up queue strips, transcript search, banners, and Preview Studio/Mermaid/QR overlays); removed Glassy top-bar hairline dividers; applied a strict outside-chrome edge-fade mask with unclamped IME bottom clearance; and unified the Full-Pill Sessions search bar.
- **Session Insights owns Context usage:** Deduplicated Context usage out of the Quota card so Session Insights is the single owner.
- **Release Android `versionCode` offset bump:** Updated `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1031 → +1034` (`versionCode 1068` at run `34`, above `v0.1.0-dev.123` `1064` and local `preview.3` `1067`).

### Performance
- **Desktop bundle split below `350 kB`:** Lazy-loaded `SplitChatPane`, `InspectorPane`, `GlobalSearchModal`, and other secondary views, reducing the main entry chunk `index-*.js` to `~349.8 kB` (`0` Vite warnings).

### Fixed
- **Android streaming scroll-anchor drift & unified steering timer:** Fixed `LazyColumn(reverseLayout = true)` streaming scroll-anchor drift in `ChatPane.kt`, and unified the `TurnActivitySheet` timer across mid-turn steering prompts (`TurnActivitySheet.kt`, `WorkspaceShell.kt`).
- **Antigravity UTF-8 subagent labels, seen-queue & discovery coalescing:** Fixed UTF-8 short subagent label slicing and duplicate seen-queue pops in `internal/antigravity`, and added bounded single-flight coalescing for concurrent host agent discovery refreshes (eliminating false `"antigravity_unavailable"` warnings).

## [v0.1.0-dev.123] - 2026-12-27

### Added
- **Opt-in 3-tier Glassy UI & first-run Welcome onboarding (Android & Desktop):** Added `Glassy` (default) / `Basic` flat toggle plus `Enhanced effects` setting and a 3-step Welcome guide (goals, theme/font/style picker, starter skill/agent hints) across Android (`OnboardingScreen.kt`, `ModexTheme.kt`), Desktop (`OnboardingModal.tsx`, `glassy.css`), and Go shared config (`internal/clientconfig`).
- **Sculpted Diagonal Twin-Wave accent Aurora backdrop & custom `#RRGGBB` accents:** Added `Off` / `Subtle` / `Vivid` backdrop wash, custom hex accent override with WCAG `>= 4.5:1` multi-pool clamping, Plan-mode pink crossfade, and 16s working breathe across Android (`ModexTheme.kt`), Desktop (`applyTheme.ts`, `catalog.ts`, `glassy.css`), and Go (`internal/theme`, `internal/clientconfig`).
- **Zero-dependency native Mermaid diagram viewers:** Added Desktop SVG rendering with standalone CSS var export and pan/zoom (`MermaidDiagram.tsx`) plus Android Compose `Canvas` diagrams with fullscreen pinch-zoom (`MermaidParser.kt`, `MermaidDiagramView.kt`).
- **Quote-to-Composer & Desktop Split-Pane (`Ctrl+\`):** Added quote-to-composer actions from code viewers and Git diffs on Android (`AttachmentPreview`, `GitFileDiffSheet`) and Desktop (`FileViewerModal`, `GitPanel`), plus lazy-loaded `SplitChatPaneHost` (`Ctrl+\`) with symmetric `40px` glassy headers, single crisp divider, and detached floating secondary composer card.
- **Android persistent follow-up queue & live turn notification:** Persisted per-host FIFO queues across restarts/host switches (`Pause/Resume`, inline Queue button, sidebar badge) and added an ongoing live turn chronometer notification with 200ms coalesced `Stop` action in `ConnectionService` / `ModexNotifier.kt`.
- **Zero-Layout-Shift design rule:** Documented the normative **Zero-Layout-Shift Rule** in `DESIGN.md` and `AGENTS.md` to eliminate transient UI jumps during loading, refreshing, uploading, and status changes.

### Changed
- **Seamless frosted edge bars, lifted composer & unified `ActivityList` cards (Android):** Replaced 89%-opaque dark `mantle` slabs on `ModexGlassTopBar`, Home `NavigationBar`, `SessionsScreen` bottom dock, and `PromptComposer` with feather-soft translucent `base` gradient edge veils and a lifted frosted capsule; added `Modifier.modexChromeEdgeFade` `DstIn` alpha dissolve preventing sharp ghost text behind Glassy bars; unified `ActivityList` onto `ModexGlassCard` + `44.dp` recessed glass icon tile matching `Hosts` / `Account` / `Settings`; softened dark sheen glare and top-bar dividers.
- **Zero-layout-shift sweep & subagent relocation (Android & Desktop):** Moved Android live subagent indicator out of the title bar into inline `LiveTurn` `[~ N]` pill + `7.dp` dot on `...`, replaced `InputChip` with concentric `12.dp` attachment chips and in-place upload chip, tightened Desktop's frosted mode pill (`78×24px`) and unconditionally reserved a `24px` `.mx-composer-pulse` slot, stabilized update/filter/inspector/git button widths across Desktop & Android, and bumped `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1023 → +1031` (`versionCode 1064 > 1063`).

### Fixed
- **Antigravity parallel subagent cross-wire & blinking retention:** Fixed `firstUnclaimed` early-poll cross-wiring in `internal/antigravity/subagents.go` and retained live subagents across `WORKING` states, reconcile passes, and history loads on Android.
- **Android dark-glass black text, bottom-sheet border & dead `...` (`More`) clicks:** Provided `LocalContentColor provides palette.text` in `ModexTheme`, switched `ModexSheets` to a 3-sided top/left/right rim, keyed drawer state on `host`, replaced local `::` function references (Kotlin Strong Skipping `AdaptedFunctionReference` stale capture) with explicit lambdas, and tightened `restoreComposerKeyboard` IME races.
- **Pure-activity history auto-backfill & Desktop E2E hardening:** Added bounded auto-backfill (up to 7–8 pages with `seenCursors` guard) across Android & Desktop so long tool-heavy turns never render blank, switched Desktop `Composer` draft sync to `useLayoutEffect`, persisted in-app notification deduplication across restarts, and hardened `scripts/e2e_desktop.py` for collapsed sidebars and draft cleanup.

## [v0.1.0-dev.122] - 2026-12-26

### Added
- **Cross-platform follow-up prompt queues with safe auto-dispatch & reordering:** Added per-thread FIFO queues (up to 10 prompts) across **Desktop** (`useFollowUpQueue.ts`, `FollowUpQueueStrip.tsx`, Move Up/Down reordering, `Ctrl+Shift+Enter` / `Alt+Enter` shortcut on steer-capable runtimes, Edit/Remove/Clear, synchronous ref updates, and unmocked `renderHook` integration tests), **Android** (`FollowUpQueue.kt`, `FollowUpQueueStrip.kt`, `WorkspaceFollowUpQueue.kt`, `ChatIcon.Queue`, Move Up/Down `48.dp` buttons, `optionsBlocked` guard, `+` menu queue action for steer-capable runtimes), and **Go TUI** (`/queue [add|list|send|pause|resume|clear]`, `queue.go`, palette entry, auto-dispatch on completed turns, auto-pause on failed/interrupted turns, errors, or pending decisions).
- **Desktop System Tray `Restart Modex`:** Added `"restart"` tray menu item and `restart_app` command (`desktop/src-tauri/src/lib.rs`) launching a detached wait-and-exec helper before releasing the bridge or setting `quitting` (supports `APPIMAGE`, Linux `" (deleted)"` binary upgrades, and Windows `Wait-Process`).
- **Desktop & Android quick navigation + unread cleanup:** Added Desktop MRU quick-switch (`Ctrl+Tab`), session history (`Alt+ArrowLeft`/`Alt+ArrowRight`), and 1-click **Mark all read** in Sidebar and Command Palette; added Android `unreadThreads` tracking, `Unread only` facet filter, **Mark all read** top-bar/popover action, unread dot badges, and 1-tap **Previous chat** quick-switch row in Sessions.
- **Go TUI `/pin` synced with Desktop:** Added `/pin` and `pin_session` palette entry (`pin.go`) backed by shared `desktop.json` `pinned_threads`, pinned-first `visibleSessions()` ordering, and `★` markers in both the sidebar and `/sessions` picker.
- **Checked-in non-destructive WebKitGTK WebDriver E2E suite:** Added `scripts/e2e_desktop.py` (with `evaluate_e2e_report` regression tests in `scripts/test_tauri_webdriver.py`) covering session hydration, 2-level sidebar filtering, MRU `Ctrl+Tab`, follow-up queue enqueue/reorder/edit/clear, search/settings/inspector overlays, horizontal overflow, ARIA labels, and JS console errors.

### Changed
- **2-level sidebar project filtering (Desktop & Android):** Under active status or agent facet filters (`Running`, `Unread`, or agent filter), hides empty projects, `RECENTS 0`, and non-matching `ORCHESTRATOR` runs while keeping search-only project name/root matching intact.
- **Modular monolith slim-down & release tooling:** Extracted Desktop `useFollowUpQueue.ts`, `FollowUpQueueStrip.tsx`, and `AppOverlays.tsx`, Android `FollowUpQueueStrip.kt` and `WorkspaceFollowUpQueue.kt`, and Go TUI `pin.go` and `queue.go`; synced `WORKPLAN.json`; bumped `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1021 → +1023` (`versionCode 1055 > 1054`).

### Fixed
- **Desktop follow-up queue false full-queue toast & stuck textarea:** Caught live via WebKitGTK WebDriver E2E — computing `enqueueFollowUp` inside React 18/19's async `setFollowUpQueues` updater caused `wasAdded` to read `false` synchronously, popping *"Queue is full (max 10)"* on item #1. Switched to synchronous evaluation and immediate ref updates in `useFollowUpQueue.ts`.
- **Go `TestUnixPTYCloseUnblocksWhenGrandchildHoldsSlaveFD` CI timing flake:** Added a positional gate file in `internal/ptybroker/pty_unix_test.go` so `b.Resize` runs deterministically while the shell is still alive (100/100 `-race` pass).

## [v0.1.0-dev.121] - 2026-12-26

### Added
- **Custom notification sound picker & playback across Desktop, TUI, and Android:** Added `custom_sound_path` in Go shared client config (`internal/clientconfig`), OS native audio players (`internal/notify`), WebUI `GET`/`POST /api/config/notification-sound`, Desktop Web Audio cache + native file picker + Preview/Reset in Settings → Notifications, Go TUI `/sound [<path>|reset]` + Settings reset row, and Android `FileProvider` `notification-sounds/` import with dynamic channel rotation (`_cN`) and IO/Main-safe persistence.
- **Android pinned chats & running-only session filter:** Added `ChatIcon.Pin`, persisted `PINNED` section (`togglePinnedThread`/archive/delete pruning), `Running only` filter inside the bottom-bar `Filter` popover, and TalkBack stale `touchOffset` cleanup.
- **Android prompt snippets library:** Added `PromptSnippetStore` (`SharedPreferences`) and `PromptSnippetsSheet` (browse/search/create/edit/delete) wired into Composer `+` menu (`insertSnippetIntoDraft`) and Settings (tap-to-copy).
- **Linux Tauri W3C WebDriver Classic smoke harness:** Added `scripts/tauri_webdriver.py` (display auto-detect + `dbus-run-session` isolation) and `scripts/test_tauri_webdriver.py`.

### Changed
- **Desktop UI, i18n, layout, badge & accessibility sweep:** Completed EN/VI dictionary parity across Session Inspector, Command Palette, Checkpoints, Git, Orchestrator, Add Host form, Host Diagnostics, Desktop Update card, Decisions, Composer hints, Model Popover, and Offline Retry; mapped sharp file-type badges in `FilesPanel` (`JS`/`TS`/`MD`/`KT`/`GIT` dotfiles); hid deprecated `Vibe / Tech` (`toggle_detail`) from visible Shortcuts while preserving saved `desktop.json` schema compatibility; fixed Settings tab header wrapping (`Snippets`, `Notifications`, `Shortcuts`, `Host`), left-aligned `Transport mode` segmented control and outlined `Cancel` in Hosts form, formatted MCP runtime display labels (`Antigravity`, `Claude Code`, `Codex`, `OpenCode`), added right-edge scroll fade to sidebar filter chips, and added accessible `aria-label`/`title` to `ProjectModal` and `CommandPalette` close buttons.
- **Export, search snippet & release tooling polish:** Added Go TUI dot-only `/export` stem guard, Desktop cluster-safe `buildHighlightedSnippet` (UTF-16 surrogates/combining marks) + Windows reserved-name guard before 80-char clamp, Android `pruneTranscriptExports` count (`20`) and size (`10 MiB`) caps, and bumped `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1019 → +1021` (`versionCode 1052 > 1051`).

### Fixed
- **Desktop unique single-line checkpoint short IDs:** Replaced prefix-truncating `cp.id.slice(0, 8)` (which rendered identical `chk_1798` across cards) with unique tail-preserving `formatCheckpointShortId` (`chk_…xxxxxx`) locked to 1 line (`nowrap`, `flexShrink: 0`) with full-ID tooltip.
- **Desktop Light-theme attachment remove contrast:** Fixed `.mx-att-tile-remove` to render crisp white glyph (`#f5f7fa`) over dark scrim instead of dark theme text variable in Light mode.
- **Go `TestLocalCLIConcurrentEventsAndCalls` `-race` flake:** Added client EOF wait in `cmd/modex-host/cli_runtime_client_test.go` (50/50 `-race` pass).

## [v0.1.0-dev.120] - 2026-12-26

### Added
- **Go TUI `/export` & `/fork` parity:** Added Desktop-parity Markdown transcript export with safe filename sanitization (including Windows reserved names) and atomic `0600` writes (`/export [path]`), plus guarded `/fork` (`threads/fork`) with slash, help, and command-palette registration.
- **Android Markdown transcript export & native share:** Added `TranscriptExport.kt` with **Export Markdown** via atomic `FileProvider` Share or MediaStore Downloads save (API 29+).
- **Desktop sidebar pinning, filters & tray `New Chat`:** Added `PINNED` threads persisted via `pinned_threads` in `internal/clientconfig` and `desktop.json`, sidebar status/agent filter chips, and tray `New Chat` (`modex://new-chat`) routing straight to the New Chat home while closing open modals/search.
- **Smarter transcript search & inline keyword highlighting:** Added shared Vietnamese NFC/NFD and tone-order normalization (`searchNormalize.ts`, `TranscriptSearch.kt`), inline amber match highlights across Desktop (`PromptJumpModal`, `ChatTranscript`, `MessageBubble`, `MarkdownView`, `CodeBlock`, `ActivitySteps`) and Android (`LocalTranscriptSearchHighlight`), raised initial Desktop `threads/read` limit `25 → 50`, and added bounded older-history search/paging (`Search older` / `Load older`).
- **Antigravity-Remote-style code viewer & line-range jumps:** Upgraded Android `AttachmentViewer` (`<`, filename + `size · Lstart–end`, Copy / Wrap ON by default / Share, `LazyColumn` gutter, `3.dp` accent stripe + soft tint, auto-scroll with 3 lines above), added `#L`/`#C` and trailing `:line`/`:line-end`/`:line:col` parsing across Android (`MarkdownMessage.kt`) and Desktop (`fileLinks.ts`), and made inline-code file references clickable on Desktop (`MarkdownView.tsx`, `controls.css`).
- **Signature Modex notification & in-chat completion sound:** Added original synthesized ascending pop (`modex_notify.wav`, `B5 → E6`, 270 ms) and softer in-chat chime (`modex_chime.wav`, `G5 → B5`, 190 ms) with `400 ms` cooldown via `ModexSound.kt` (Android channels `modex_action_required_v2` / `modex_turn_updates_v3` using `DEFAULT_VIBRATE | DEFAULT_LIGHTS`, Settings toggle) and `notificationSound.ts` (Desktop Web Audio API, skipping OS fallback `canberra-gtk-play` when custom sound played), defaulting `sound: true` across Android, Desktop, and `internal/clientconfig`.

### Changed
- **Desktop UI polish & bundle cleanup:** Added a 2-column `SettingsModal` left rail (`188px`, single-row on `<=640px`), lazy-loaded `InspectorPane`/`PromptJumpModal`/`TranscriptSearchBar` (**0 Vite warnings**), circular icon-only bottom-right `Jump to latest`, top-center `Previous prompt` pill, user bubble Edit/Copy actions moved outside into a hover/focus pill, `min-width: 112px` Mode selector, and enabled cascade delete for all project sources (keeping files on disk).
- **Android floating popovers, icon-circle Mode buttons & composer polish:** Upgraded long-press, Filter, `+ Add`, Mode, Model, and Project pickers to `20.dp` flat-tonal touch-anchored `ModexFloatingMenu` popovers; converted all 3 Mode controls to fixed `40.dp` icon circles (`ModeShield`, `ModeBolt`, `ModePlan`, `Edit`, `Terminal`) inside `48.dp` touch targets to reclaim Model pill width; kept selected popover rows bright with dismiss-on-tap; added opt-in `autoExpandTurnActivity` (default OFF); removed the collapsed idle `Auto` pill and tinted collapsed Plan mode pink; equalized expanded composer action bar spacing.
- **Removed fake append-only subagent delete buttons:** Removed subagent delete actions and `dismissedSubagents` persistence across Android, Desktop, and Go TUI while keeping `All / Running / Done` filters and running-first ordering.
- **Cloud Relay deploy guard & release `versionCode` bump:** Added `ExecStartPre` `MODEX_CLOUD_DOMAIN` guard and Caddy `force-recreate` callout in `deploy/cloud-relay/`, and raised `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset `+1008 → +1019` (`versionCode 1049 > 1048`).

### Fixed
- **Android IME lag, collapse sync & stale-focus guard:** Moved `ModexInsets.kt` to Layout-phase `WindowInsets` with balanced landscape cutouts, kept `LiveThinkingDots` in draw phase, synced prompt collapse on frame 0 via `computeComposerExpanded` / `sawImeTarget`, tightened exit animation (`160ms`/`110ms`), and always cleared focus when opening composer popovers (restoring IME only if previously open) without breaking tap-outside collapse.
- **Android direct Markdown link hit-testing:** Bypassed Compose 1.9.0's `TextLinkScope` nested click handling via `stripLinkAnnotationsForDirectHitTest` and `findNearestLinkHitIndex` (`6.dp`/`10.dp` thumb slop, draw-phase press highlight).
- **Desktop `Load older` duplicate keys & scroll jump:** Replaced index-based `hist-tools-0` IDs with deterministic `hist-tools:<toolId>`, merged seam messages cleanly, preserved live scroll offsets, and guarded whitespace retriggering and stale toast/cursor loops.
- **Same-chat notification suppression:** Suppressed redundant in-app banners inside the active open chat on Desktop (even when unfocused) and Android — including cross-profile Direct SSH/Cloud Relay aliases (`isSameOrAliasForegroundHost`, `isGloballyUniqueThreadId`) and 5G `threads/resume` transitions (`pendingSelectedThread`).
- **Upload epochs & TUI `/fork` state:** Guarded Android `clearThread` against in-flight upload re-appends and cleared Go TUI `m.forking` on disconnect/session changes.

## [v0.1.0-dev.119] - 2026-12-25

### Added
- **Desktop power-user chat (#245):** Added `Ctrl+F`/`Cmd+F` in-transcript search bar (`TranscriptSearchBar.tsx`, `Escape` closes even when unfocused), `Ctrl+G`/`Cmd+G` Prompt Jump modal (`PromptJumpModal.tsx`), floating `Previous prompt` pill alongside `Jump to latest`, message actions (**Copy Markdown**, **Edit & resend**, **Fork from here** via `threads/fork` with decoded/preserved `nativeMessageId`), and Markdown export (`transcriptExport.ts` with deferred Blob URL revocation for WebKitGTK).
- **Android in-transcript search (#245):** Added `TranscriptSearch.kt` (`ModexTextField`, Full-Pill Prev/Next/Close controls, counter, and active match highlight aligned to `reverseLayout = true` indices).
- **Non-blocking Desktop upload queue & Composer undo/redo (#245):** Added `UploadQueue` (`uploadQueue.ts`), `AbortSignal` support in `wsClient.ts`, enabled attaching additional files while earlier uploads run with inline progress/Cancel chip and thread-switch cancel guard, and added `ComposerHistory` (`composerHistory.ts`, `Ctrl+Z`/`Ctrl+Y`/`Ctrl+Shift+Z` with 800 ms coalescing and IME/snippet boundaries).
- **Self-host Cloud Relay 1-command deploy templates (#245):** Added `deploy/cloud-relay/` (`Dockerfile`, `docker-compose.yml` using `network_mode: "service:caddy"` + loopback `--plain-listen 127.0.0.1:8443` + explicit `--listen=` + `/v1/ping` healthcheck, `Caddyfile` with `flush_interval -1` and spoof-header stripping, hardened `modex-cloud.service`, `.env.example`, bilingual `README.md`), EN/VI docs cross-links, and `scripts/test_cloud_relay_deploy.py`.
- **Niri workspace focus on Linux Desktop (#245):** Added `niri msg -j windows` / `focus-window --id` handling in `spawn_linux_wm_focus` so clicking the tray or reopening Modex focuses the existing window on Niri.

### Changed
- **Bottom-anchored snug live Turn Activity & floating transparent `Agents N` pill (#245):** Anchored live Turn Activity at the bottom tail of active streaming responses (jumping to the top on completion), compacted Desktop expanded activity rows into a scrollable card (`max-height: min(42vh, 340px)`), tightened Android live reasoning bottom spacing to ~`12dp`, moved `AgentActivityButton` out of `PromptComposer`'s solid strip into a frosted floating overlay beside `↓` with bottom scroll clearance (`50.dp` when active), and defaulted `closeToTray` / `close_to_tray` to `true` across Tauri Rust, Desktop prefs, and Go `clientconfig` with `RunEvent::ExitRequested` and tray-presence guards.
- **Release Android `versionCode` offset bump (#245):** Raised `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset from `+ 1006` to `+ 1008` so `v0.1.0-dev.119` ships `versionCode 1037` above local preview `1036`.

### Performance
- **Desktop bundle code-splitting & store modularization (#245):** Configured Vite `manualChunks` (`vendor-react`, `vendor-markdown`, `vendor-lucide`, `vendor-tauri`, lazy-only `vendor-xterm` with `xterm.css` moved into `TerminalDrawer.tsx`), converted 8 heavy modals/panes to `React.lazy`/`<Suspense>` (`index-*.js`: `1,409.86 kB` → `507.48 kB`), and extracted `useThemeAndPrefs.ts` and `useTrayRecentChats.ts` from `useModexStore.ts`.
- **Android SFTP upload throughput & media compression (#245):** Preferred `GCM + CTR` SSH ciphers (matching JSch `0.2.24`'s safe default without legacy CBC/3DES), refactored `AttachmentState.kt` to wave-based media preparation **outside `fileLock`** paired with single-`ChannelSftp` wave transfers (`%` + EMA transfer speed + non-destructive Cancel + preserved `failedNames` + per-item reopen), and lowered `VIDEO_COMPRESS_THRESHOLD_BYTES` from `12 MiB` to `4 MiB`.

### Fixed
- **Eliminated `SshTransport` close/open interrupt race & synced `AutoFollowSmoke` (#245):** Synchronized `closed`, `handshakeState`, `openThread`, and `openThread.interrupt()` under `handshakeLock` in `SshTransport.kt`, added an 8-iteration stress test to `ReconnectHardeningTest.kt`, and updated `AutoFollowSmoke.kt` selectors.
- **Upload cancellation & cross-thread guards (#245):** Fixed Desktop `UploadQueue` stalling on non-cancelled `AbortError` timeouts and prevented cross-thread attachment leaks when switching threads mid-upload.

## [v0.1.0-dev.118] - 2026-12-25

### Added
- **Direct 1-tap `.apk` install in Android `AttachmentViewer` (#243):** Added APK classification and launch-strategy helpers (`AttachmentExport.kt`), primary **Install APK** / **Cài đặt APK** button alongside secondary **Save to Downloads** / **Save as…**, `canRequestPackageInstalls()` check with `ON_RESUME` auto-resume into the installer, direct `FileProvider` `ACTION_VIEW` with `FLAG_GRANT_READ_URI_PERMISSION | FLAG_ACTIVITY_NEW_TASK` (also used by the Downloads toast **Open** action), and `.apk` inline-code link detection in chat Markdown.
- **Build-tools `37+` `apksigner` support in `verify_release_apk.py` (#243):** Recognizes both legacy `Signer #N` (build-tools `<= 36`) and `V<scheme> Signer:` output formats while strictly enforcing single-signer certificate identity matching.

### Changed
- **Unified in-transcript live Turn Activity & single completed summary across Android & Desktop (#243):** Consolidated raw running/completed tool and reasoning rows into a single live Turn Activity indicator anchored inside the scrollable transcript right beneath the active prompt (matching Antigravity Remote so scrolling up scrolls it cleanly out of view instead of covering older messages) and a single borderless completed summary row (`TurnSummaryRow` on Android with deduped work timer; `ActivitySteps` on Desktop with `duration_ms` decoding), dynamic `TurnActivitySheet` height and natural-height thought cards on Android, and smooth `grid-template-rows` expansion on Desktop.
- **Release Android `versionCode` offset bump (#243):** Raised `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset from `+ 1003` to `+ 1006` so `v0.1.0-dev.118` ships `versionCode 1034` above local preview `1033`.

### Fixed
- **Markdown link press highlight feedback on Android (#243):** Added `pressedStyle` highlight backgrounds for regular, autolink, and inline-code links in `MarkdownMessage.kt`.

### Performance
- **Android upload/download & Cloud Relay transport optimizations (#243):** Coalesced WebSocket frame header and payload writes into a single contiguous buffer (`ThreadLocalRandom` mask) in `RelayClient.kt`, raised `RelayProxy` outbound chunks `32 KiB -> 64 KiB`, aligned SFTP upload writes to `31 KiB` (eliminating JSch full+runt packet splits per 32 KiB chunk), raised SFTP `bulk_requests` to `64`, cached canonical attachments root per SSH session with safe zero-byte-consumed retry on `sftp.mkdir`, skipped redundant `chmod`/`realpath` round-trips, and lowered initial JPEG compression quality `85 -> 80`.

## [v0.1.0-dev.117] - 2026-12-25

### Added
- **Multi-agent project discovery across Antigravity, Codex CLI, OpenCode & Claude (#241):** Added non-blocking Antigravity (`agy:`) workspace discovery from cached/persisted active chats, Codex CLI (`codex-ws:`) workspace discovery via bounded `threads/list`, OpenCode `project=global` (`opencode-ws:`) non-git workspace discovery, and Claude `DiscoverProjects` active chat merging with deleted/standalone/missing filters.
- **Per-host model & agent catalogue persistence (#241):** Persisted encrypted `chat_agents` and `model_catalogue_cache` per host (`15m` fresh TTL, pure LRU stale-while-revalidate) so idle reconnects no longer flicker or drop back to fallback model labels.
- **Desktop system tray & cross-workspace focus (#241):** Enabled `linux-ksni`, left-click window toggle with `350ms` blur grace, dynamic 3 recent chats context menu, RGBA corner notification badge, and cross-workspace focus across Hyprland, Sway, i3, X11 (`wmctrl`/`xdotool`), and Windows (`SetForegroundWindow`).
- **Shared anti-CLS skeletons & subagent `Clear completed` (#241):** Added shared `ModexSkeleton` primitives across Android (`HostSettings`, `ChatPane`, `SessionsScreen`, `SettingsScreen`, pickers, `ActivityList`, `CheckpointSheet`, `WorkspaceGitSheet`, `HostStorageCard`, `AgentOrchestratorSheet`), Desktop, and Go TUI (7 picker skeletons + stabilized overlay heights), plus `Clear completed` subagent actions across Android, Desktop, and Go TUI (`/agents` `Ctrl+X`).

### Changed
- **Concentric Full-Pill parity across Android & Desktop (#241):** Unified `CircleShape` / `999px` Full-Pill geometry with uniform `4dp` concentric insets (`DESIGN.md` parity), flat tonal layering, and undefined Desktop CSS variable fixes.
- **Google-style borderless activity, live reasoning & swipeable gallery (#241):** Replaced boxed `Worked`/`Changed files` cards on Android & Desktop with borderless chronological 1-line waves deep-linking into `TurnActivitySheet`, flush-left non-clickable animated live reasoning dots, swipeable composer attachment strip, and zoom-locked `HorizontalPager` fullscreen `AttachmentViewer`.
- **Unified calm activity & default-OFF header usage (#241):** Removed Android `WelcomeSetup` and Android/Desktop `Vibe | Tech` toggles (single calm Antigravity activity view; Go TUI `DetailMode` unchanged) and defaulted `showHeaderUsage` / `showTopbarUsage` to `false` (usage remains in the right drawer and toggleable in settings).
- **Smooth `Load earlier` / `Load older` pagination & TUI cockpit pin (#241):** Switched Android chat to `LazyColumn(reverseLayout = true)` with fixed `44dp` loader tail and prefetch, Desktop to synchronous `useLayoutEffect` anchor restore with fixed `40px` slot, balanced Android landscape display-cutout insets & centered `"Ask anything"` composer, icon-ified repeated Desktop/Android utility buttons, and pinned Go TUI cockpit on load/reload.

### Fixed
- **Real `Retry now` active socket abort (#241):** Aborts stalled in-flight Relay/SSH connect sockets, interrupts connect threads, cancels `connectJob`, and refreshes Cloud Relay endpoint/token caches immediately when tapping **Retry now**.
- **Eliminated `Previous prompt` pill flicker during `Load earlier` (#241):** Removed the legacy `!olderHistoryLoading` unmount gate, switched top-item lookup to key-based `resolveTopVisibleDisplayIndex`, retained unloaded anchors across intermediate pages via `resolveOlderPromptAnchor`, and unblocked `jumpToPromptImpl` while loading earlier history.
- **Stopped `$HOME` prefix-matching vacuum & bumped release `versionCode` (#241):** Changed `isHomeDirectory` to exact matching so hiding `$HOME` never hides child projects, hardened `applyProjectAnnotation` (preserving explicit Modex `proj_*` bindings and stripping derived `codex-ws:`/`opencode-ws:` IDs upstream), and bumped `.github/workflows/release.yml` `MODEX_VERSION_CODE` offset from `+ 1000` to `+ 1003` so `v0.1.0-dev.117` ships `versionCode 1030` above local previews `1028`/`1029`.

## [v0.1.0-dev.116] - 2026-12-24

### Added
- **Vertical Turn Activity timeline sheet & `TurnCodeBox` (#239):** Added Android `TurnActivitySheet` (`ModexBottomSheet`) with a vertical timeline rail, chronological `extractTurnActivities` / entry-key-mapped `resolveDisplayTurnBundles`, per-step duration tracking preserved in `HistoryCache.preserveCachedTiming` (no synthetic `0s` on orphan completions), bounded `320dp` scrollable `Thought` blocks, reusable `TurnCodeBox` with `Copy`/`Copied`/failure feedback plus fullscreen `TurnActivityFullscreenDialog`, upgraded inline `CommandCard`/`ActivityGroupCard` vertical rails, clickable `Worked · Xs · counts >` below `"You"` bubbles, and a clickable live composer `WorkTimer` pill (`>= 48dp` hit box). Added matching vertical timeline rail (clean break across `.mx-step-fold-row`) and framed detail box with safe `Copy` action to Desktop `ActivitySteps`.
- **Cross-surface Subagent Activity filtering & collapsing (#239):** Added shared semantics across Android, Desktop, and Go TUI: running/`pendingInit` pinned first (newest-first), `All (N) | Running (R) | Done (D)` filter, auto-fold finished past 5 behind expand/collapse toggle, `:summary:` carry-over excluded from inline chat, alias-aware stale downgrade, disconnect downgrade, target error overriding aggregate `completed`, no sibling status bleed, `hasLabel`/metadata backfill in `mergeOlderSubagents`, and ingest caps (`64` targets/event, `128` ID, `96` label, `256` total). Includes Go TUI `/agents` overlay (`Tab`/`Shift+Tab`/`←`/`→`, `Ctrl+A`) with compact 80-col header badge and Desktop `TopBar` pill / `SessionInspector` card with full EN/VI status localization.

### Changed
- **Full-Pill sweep completion & concentric segmented controls (#239):** Removed all 36 remaining explicit `RoundedCornerShape(10.dp)` overrides on buttons across 11 Android files, aligned `AccountScreen` cards (`16dp`) and inputs (`14dp`) plus `CloudHostSkeletonCard` action skeleton (`CircleShape`), strengthened `ModexDesignSystemGuardTest` with a lexer-aware paren-walker, and updated `ModexSegmentedControl` from pinched `CircleShape` to concentric `14dp` track / `11dp` active thumb (`DESIGN.md`, `AGENTS.md`).
- **360dp portrait composer pills & empty-home defaults (#239):** Removed `.horizontalScroll` in `PromptComposer` middle toolbar row, weighted `[Model ▾]`, tightened chrome, shortened VI `"Chế độ Plan"` → `"Plan"`, capped mode pills at `96dp`, removed redundant `"Set as default model"` rows from Android pickers and Desktop `<Composer />`, auto-saved default model/effort from empty home on Android + Desktop, and added quick-start ready agent pills on Android's empty workspace.

## [v0.1.0-dev.115] - 2026-12-24

### Added
- **Android Full-Pill design system & guard (#237):** Migrated Android buttons and `ModexSegmentedControl` to `CircleShape` Full-Pill controls with soft concentric corners (`10dp` chips/badges, `14dp` inputs/pickers, `16dp` cards, `20dp` dialogs, `22dp` bottom sheets), removed raw Material 3 button/chip imports across 9 files plus explicit `10dp` button overrides, updated `DESIGN.md` and `AGENTS.md`, and enforced compliance with `ModexDesignSystemGuardTest`.
- **Connected-host `HostSettings` 5-mode bottom bar (#237):** Replaced static `Save host` / `Connect` buttons with context-aware modes (`DISCONNECTED`, `CONNECTING`, `CONNECTED_CLEAN`, `CONNECTED_NAME_ONLY`, `CONNECTED_DIRTY_CONN`), hiding `Connect` while connected, pinning `Disconnect`/`Cancel`, shortening Vietnamese `"Lưu & nối lại"` with tighter pill padding, and guarding `Save` / `Save & reconnect` transitions.

### Changed
- **Skills & MCP canonical deduplication & YAML block scalar support (#237):** Deduplicated symlink aliases onto their canonical target directory with merged `scopes` and mutable-first sorting (keeping strict `ToggleSkill` symlink containment), parsed YAML 1.2 block scalars (`>-`, `>`, `|-`, `|`, empty+indented, trailing `#` comments) with word-boundary `…` truncation, added Desktop/Android multi-scope filters and 2-line description clamps separating scope/reason metadata, improved disabled switch contrast, and aligned Android's `Skills & MCP` card with `Host health`.
- **Compact 1-line landscape chat header & clean composer dock (#237):** Returned completed `Worked` durations to the transcript, hid the idle collapsed composer status bar (`0 dp`), moved Mode / custom primary-agent pills into the expanded composer toolbar (`>= 48dp` touch targets, `expanded`-gated), moved idle `Agents` to the portrait header, and added a 1-line landscape header prioritizing title width while deduplicating running `Agents N`.
- **SFTP download & export parity (#237):** Raised `MAX_PREVIEW_DOWNLOAD_BYTES` from `20 MiB` to `100 MiB` (matching upload limit) and `ATTACHMENT_PREVIEW_CACHE_MAX_BYTES` from `50 MiB` to `150 MiB`.

## [v0.1.0-dev.114] - 2026-12-23

### Added
- **Modex Desktop in-app SHA-256 verified updater (#233):** Added authenticated `/api/desktop/update/{check,download}` endpoints (`internal/selfupdate/desktop.go`, `internal/webui/desktop_update.go`) with constant-time SHA-256 verification against `checksums.txt`/`SHA256SUMS.txt`, private `0700` cache directory guards, symlink-safe atomic rename, Tauri `open_downloaded_installer` verifier (including Windows verbatim path normalization), and Settings → Host `DesktopUpdateCard` plus a Sidebar update badge.
- **Voice-to-Prompt dictation with bilingual locale controls (#234):** Added continuous/interim Web Speech API dictation in Desktop `Composer` and `PreviewAnnotationOverlay` (`lib/speech.ts`: `Auto / VI / EN`, IME composition buffering, `resultIndex` deduplication, `Stopping…` timeout guard, abort-on-send/thread-switch) and Android `VoicePrompt.kt` (`LocalVoiceLanguage`, Settings & `AddToMessageSheet` controls, expanded companion Mic button, cross-thread `draftKey` guard, and polite live-region notices).
- **Zero-Trust Skills & MCP Servers Manager (#235):** Added secret-redacting `internal/extensions` discovery and atomic symlink-preserving toggle across Codex (`config.toml`), Claude Code (`.claude.json` per-project `disabledMcpServers` with symlinked workspace matching), OpenCode (`opencode.json`), Antigravity (`mcp_config.json`), and workspace/global `SKILL.md` directories, exposed via OOB `extensions/{list,mcp/toggle,skill/toggle}` RPCs (`IsRegular()` FIFO guards, drain admission) with Desktop Settings **Skills & MCP** tab and Android `HostSettings` **Skills & MCP** bottom sheet.

## [v0.1.0-dev.113] - 2026-12-23

### Fixed
- **Android reconnect hang & silent backoff trap (#231):** Added a synchronized 20s hard handshake deadline (`handshakeLock` state machine in `SshTransport`) so stalled SSH/Relay attaches abort as retryable timeouts even while the Cloud Relay edge answers `OP_PING` with `OP_PONG`, upgraded Relay `probeAlive()` to verify end-to-end `modex-host` liveness within the caller's budget, restarted in-flight `connecting` dials on foreground network handoffs (monotonic 2.5s cooldown without resetting backoff attempts or thrashing `ConnectionService`), tuned backoff delays to 10 steps (`0.5s..10s`, `57.5s` total), added `retryConnectNow()` with a `connectAttemptSeq`-keyed tonal **Retry now** strip in Chat, and let tapping a Cloud host in backoff immediately bypass the wait timer.

## [v0.1.0-dev.112] - 2026-12-22

### Added
- **Vibe Code Studio — Reference Mode & Style Inspect (#228):** Added an SSRF-hardened reference proxy (`internal/webui/preview_reference.go`), Reference Mode switcher, DOM/computed-style inspection, circle-to-annotate capture, and structured `InputPart` payloads across Desktop and Android Preview Studio, plus a 1-click **Reference** shortcut in Desktop Orchestrator mode.
- **End-to-end Orchestrator run deletion (`orchestrator/run/delete`, #229):** Added atomic `RunStore.Delete` with rollback on disk write failure, terminal-only `Runner.Delete` guards with safe isolated worktree cleanup (tolerating already-deleted workspace directories), step-thread hiding preservation, live `orchestrator/run/deleted` event sync, and confirmed delete flows across Desktop (`OrchestratorView`, `Sidebar`, `OrchestratorPanel`), Android (`OrchestratorPane`, `SessionsScreen` terminal rows, auto-exit to chat), and TUI (`/delete`, `/orch delete`, `/orch` overview).

### Fixed
- **Android attachment preview cache cap & update APK pruning (#227):** Added a 50 MiB true-LRU cap on the `RemoteFiles` preview cache, stale/installed update APK and `.part` cleanup in `AppUpdater`, and low-priority startup cache pruning in `ConnectionService`.
- **Desktop duplicate `PreviewStudioPane` zombie leak (#228):** Prefixed sibling keys (`terminal:`, `preview:`, `inspector:`) in `desktop/src/App.tsx` fixing a React 19 `key="local"` collision on splitter toggles, deduplicated Orchestrator annotation text, and guarded double-clicks on **Ask agent to start dev server**.
- **CI flake elimination (#227):** Stabilized Claude subagent wakeup and supervisor heartbeat lease race tests.

## [v0.1.0-dev.111] - 2026-12-22

### Added
- **Android queued multi-batch attachment uploads (#225):** Separated `uploading` and `browsing` states in `AttachmentState`, added a dynamic FIFO phone upload queue with live batch counters, and kept **Add to message** (Photos & videos, phone/remote files, HD toggle, `@Workspace` files), clipboard image paste, and draft chip removal enabled while uploads run — still enforcing the 8-attachment cap across uploaded + queued items and holding **Send** until uploads finish.

### Fixed
- **Android in-app updater detection from `-preview.*` builds (#225):** Updated `compareModexVersions` so local `-preview.*` builds always sort strictly below the matching official release tag (e.g., `0.1.0-dev.110-preview.1` < `v0.1.0-dev.110`) and added best-effort `android-version-code.txt` parsing (`isNewerAndroidRelease`) to detect higher `versionCode` builds and refuse downgrades.

## [v0.1.0-dev.110] - 2026-12-22

### Added
- **Desktop Tauri v2 native shell, local host controls & phone QR pairing (#222):** Added a system tray with persisted `close_to_tray`, single-instance focus handoff, persisted window state, native file/folder/confirm dialogs, OS opener and `modex://` deep links, local host stop/restart/logs controls (`endpoint.json` PID tracking and private `local-host.log`), QR phone pairing modal & `/api/pair/*` endpoints (`pair.RenderSVG`), and cross-OS orchestrator alerts (`ActivationURI` click handling).
- **Cross-client default agent & per-agent default model configuration (#221):** Added `default_agent` and per-agent `default_models` in shared `~/.config/modex/config.json`, TUI `/model default` & `/agent default` commands plus `Ctrl+S`/`Ctrl+X` picker shortcuts, Desktop Home/picker controls with startup race guard, and Android `AppPreferences` persistence plus empty-chat auto-create session on Send (`pendingAutoSend`).
- **Android background idle auto-sleep & power controls (#223):** Added the bilingual *"Sleep idle connections in background"* Settings toggle (enabled by default) that disconnects idle hosts after 3 minutes in the background to stop `ConnectionService` and allow Android Doze while keeping active turns, orchestrator runs, pending decisions, uploads, and host ops alive and silently reconnecting on return.

### Fixed
- **Android background battery drain (#223):** Coalesced activity-aware keepalives (`25s` foreground / `45s` background attach heartbeat, `35s` foreground / `50s` background relay ping with `110s` read timeout, disabled redundant JSch `serverAliveInterval` over Relay, raised Direct SSH `serverAliveInterval` to `45s`), woke keepalives immediately on foreground transitions, and throttled streaming AES-GCM + `fd.sync()` snapshot persistence (`4s` foreground / `10s` background streaming, `200ms` urgent).
- **Antigravity live subagent status (#217):** Added a 30s subagent startup grace preventing premature `ENOENT` → `completed` transitions, preserved `unknown` on unobserved child completions, cached parent transcript scans by `(path, size, modTimeNano)`, and added `SubagentTimelineFixTest`.
- **Cross-client Batch 1 UX polish (#218, #219, #220, #221, #222):** Desktop added `ErrorBoundary`, drag-drop guard, persistent per-thread drafts/attachments, `Escape` shortcuts, `ToastBanner` dismiss, smooth `jumpToBottom`, Home **Refresh agents**, macOS `Cmd+` labels, and default agent badge overflow fix. Android added OS-shade-aware notification tint, ANR-safe Direct Reply timeout, offline read-only cached chat, expanded file link parsing, image pan bounds + double-tap reset, and IME-safe scrollable `New chat` button. CLI/TUI added agent-neutral `modex service install`, removed unchanged-pane Alt+Tab `ClearScreen` flicker, added clickable `http(s)://` links, and added one-shot local host auto-start + `/host start`.
- **Cross-OS CI reliability (#222):** Removed unused `pnpm` cache setup from GoReleaser packaging jobs (`verify.yml`, `release.yml`) and eliminated reload `ECONNRESET`/`EPIPE`/`EOF`, CLI reply race, `relayclient` LIFO teardown hang, and `webui` startup race flakes.

## [v0.1.0-dev.109] - 2026-12-21

### Added
- **Self-contained `modex-desktop` bundling `modex-desktop-host` (#215):** Cross-OS Desktop installers (Linux `.deb`/`.rpm`/`.tar.gz`, macOS `.dmg`, Windows NSIS `-setup.exe`) now bundle both `modex-bridge` and `modex-desktop-host` sidecars (keeping zero collision with `/usr/bin/modex` and `/usr/bin/modex-host`), automatically starting the built-in local host on first launch (`--auto-start-local-host`, `internal/webui/local_host.go`) without requiring terminal setup.
- **Local host bootstrap API & recovery UI (#215):** Added authenticated `GET /api/local-host/status` and `POST /api/local-host/start`, single-flight async startup with `local_host_*` WS status fields (non-blocking when switching to remote SSH/Cloud Relay hosts), calm tonal starting banner, 1-click **Start local host** + **Switch host** + **Retry** actions (`App.tsx`), and a zero-ready-agents guidance card on `HomeLaunchView.tsx` (`localHostBootstrap.test.tsx`).
- **Interactive Modex Desktop showcase (#215):** Added a `#desktop` nav link, interactive 3-column Modex Desktop cockpit (`This computer · Built-in Host` vs `VPS · Cloud Relay`, clickable `ProductCard.tsx#L42` jump, `File Viewer` / `Inspector` tabs, `Open in Editor` cue), 3-tab Workflow install switcher (`Modex Desktop` / `Linux / macOS` / `Windows 10 / 11`), and `#download` platform pills on `site/index.html`.

### Changed
- **Agent-neutral `modex-host` startup without default Codex CLI (#215):** Unified supervisor/engine startup now succeeds when the default `codex` executable is absent (lazily starting Codex once installed via `maybeReloadUpgradedBinary`), while keeping explicit `--codex <path>` failure checks and argv contracts unchanged (`shared_bridge.go`, `serve.go`).
- **Desktop-first documentation (#215):** Updated bilingual `README.md`, `README.vi.md`, and `docs/{install,status,architecture}.md` (+ `docs/vi/`) Quick Start sections to lead with all-in-one Modex Desktop alongside headless host/CLI/Android setup.

## [v0.1.0-dev.108] - 2026-12-21

### Added
- **Workspace file viewer & external editor launch (#212):** Added shared shell-free `internal/editor` resolver and detached launcher (`proc_unix.go`, `proc_windows.go`, OS-aware argument splitting, Windows batch metachar guards, `--`/`./-` guards, `ParseEditorPreset`), authenticated local-only `POST /api/workspace/open-editor` (`internal/webui/files.go`), TUI `/files`, `/view`, and `/edit` commands (`internal/tui/files.go` with `$VISUAL`/`$EDITOR` launch), and Desktop `Settings → Layout → External editor` plus **Open in Editor** buttons across `FilesPanel`, `GitPanel`, and `FileViewerModal`.
- **Clickable response file links & docked right-side viewer pane (#212):** Added `desktop/src/lib/fileLinks.ts` and safe `modexMarkdownUrlTransform` in `MarkdownView.tsx` rendering clickable `.mx-file-link` pills for `file://` and relative paths (including `#L10-L20` ranges) across `MessageBubble`, `ChatTranscript`, and `OrchestratorView`. Upgraded `FileViewerModal.tsx` with `variant="pane"` docked right-side split view (tabs, breadcrumb path, splitter, maximize/restore, line-range highlight + auto-scroll, **Open in Editor**). Added TUI OSC 8 hyperlinks, direct left-click hitboxes (`linkHitRows`) jumping to `#L...`, and pinned reply links at the top of `/files`.
- **Rounded Terminal Android notification icon (#213):** Added 24dp monochrome white `ic_stat_modex.xml` status bar icon and `#89B4FA` accent (`colors.xml`), registered FCM default icon/color metadata in `AndroidManifest.xml`, and replaced legacy `stat_notify_chat` and `stat_notify_sync` usages in `ModexNotifier.kt` and `ConnectionService.kt`.

### Changed
- **Removed public `modex ui` command in favor of hidden internal Desktop bridge (#212):** Replaced `cmd/modex/ui.go` with hidden `cmd/modex/__desktop-bridge` (`cmd/modex/desktop_bridge.go`) used by Tauri (`desktop/src-tauri/src/lib.rs`), keeping `modex` pure-Go across release archives and updating `.goreleaser.yaml`, `.github/workflows/{verify,release}.yml`, `scripts/verify_native_packages.py --verify-bridge`, and `scripts/generate_release_notes.py`.

### Fixed
- **Desktop composer typing lag & Vietnamese IME caret jumps (#212):** Isolated `localDraft` in `Composer.tsx` with 120ms debounced sync, `compositionstart`/`compositionend` + `keyCode 229` guards, outgoing-thread flush on switch, `activeThreadId`-aware reset, `onSend(overrideText)`, rAF-coalesced height resize, and gated `getBoundingClientRect()`. Memoized `ChatTranscript` and stabilized `App.tsx` callbacks via refs/deps (`composerPerformanceAndIme.test.tsx`).
- **TUI scrolling & Windows/CI bridge checks (#212):** Routed mouse wheel events to active overlays (`OverlayFileViewer` scroll / list selection), enabled `Up`/`Down` (+ `Shift+Up`/`Shift+Down`) main-chat scrolling while focused on the composer, used `m.lastBodyH` in `maybeLoadOlderHistory()`, probed `/api/config` in `scripts/verify_native_packages.py`, and fixed Windows `TestSplitCommand`, `.cmd` fake editor, and RFC 3986 `file:///C:/...` URI fixtures.
- **Android duplicate cross-transport notifications (#213):** Hardened `NotificationDeduplicator` and `InAppBannerQueue` across Direct SSH (`"default"`) and Cloud Relay FCM (`"hst_..."`) with cross-alias `dec-any:`/`turn-any:` keys, a 15s sliding turn window (`TURN_DEDUP_WINDOW_MS`), blank vs non-blank `turnId` matching, decision tombstones (`markDecisionResolved`), cross-alias cancellation, and unresolved-profile foreground suppression on exact active `threadId` (`ModexNotifierTest.kt`).

## [v0.1.0-dev.107] - 2026-12-20

### Added
- **Browser-based Modex Cloud Relay login for Desktop and TUI (#208):** Added `mode: "client"` RFC 8628 device authorization flow in `internal/relayproto`, `internal/cloud`, and `internal/relayclient` (with `AutoApproveToken` and manual `confirm_client` interstitial confirmation), shared `0600` `CloudStore` + managed Ed25519 key lifecycle (`internal/remotehub/cloud_session.go`), `/api/cloud/*` bridge endpoints (`internal/webui/cloud.go`), Desktop `CloudAccountSection` in Settings, and TUI `/cloud` + `/hosts` login entry.
- **TUI & Desktop 20+ language stateful syntax highlighting (#210):** Added linear `O(N)` multi-line tokenizers (`internal/tui/syntax.go` and upgraded `desktop/src/lib/syntax.ts`) covering Bash/Shell commands, flags, `$VAR`, strings, pipes, comments, Go, TS/JS, Python, Rust, Kotlin, Java, C/C++, C#, Swift, Ruby, PHP, PowerShell, SQL, JSON, YAML (preserving `#anchor`), TOML, HTML/XML, CSS, Dockerfile, Makefile, CMake, and Diff — supporting transparent foreground-only and opaque `pal.Crust` code blocks in TUI with tab expansion, plus plain-fence preservation.
- **Desktop Files Explorer & unified Code/Image/Video viewer (#210):** Added Inspector **Files** tab (`FilesPanel.tsx`), Command Palette entry, syntax-highlighted Git diffs with quick file open, clickable video/code/text chat and composer attachment chips, and `FileViewerModal.tsx` (line numbers, wrap, copy, `.md`/`.svg` preview toggle, 2500-line plain cap, image zoom, native HTTP `Range` video player, binary fallback), backed by jailed `SFTPReadWorkspaceFile` and `hostGen`-pinned `/api/media/{ticket}` streaming (`internal/webui/files.go`, `internal/remotehub/sftp.go`) with loopback `img-src`/`media-src` CSP updates.

### Changed
- **Unified Rounded Terminal brand logo (#209):** Adopted the grid-aligned 24×24 **Rounded Terminal** Modex mark across `site/assets/icons/modex-mark.svg`, `README.md`, `README.vi.md`, Desktop `ModexMark` / `favicon.svg` / all 7 Tauri icons, and Android Adaptive Launcher icons (`ic_launcher_{background,foreground,monochrome}.xml` + legacy `mdpi`→`xxxhdpi` PNGs).

### Fixed
- **File viewer security & concurrency hardening (#210):** Enforced double-root containment (`allowedRoot` + `workspaceRoot`) against symlinked remote subdirectories and Windows drive roots, added `O_NOFOLLOW` + `os.SameFile` local TOCTOU guards, consolidated `hubSnapshot()` across host switches, added single-slot remote media caching for video Range seeks, sandboxed SVG media tickets (`default-src 'none'; sandbox`), kept `/api/attachment-preview` rejecting SVG (`415`), blocked arbitrary loopback `<img>` URLs inside Markdown rendering, and fenced stale `FilesPanel` requests.

## [v0.1.0-dev.106] - 2026-12-20

### Added
- **CLI/TUI GFM Markdown tables (#203):** Added rounded transparent box-drawing tables (`╭┬╮` / `│` / `├┼┤` / `╰┴╯`) in Modex CLI/TUI with water-filling + proportional column widths, left/center/right alignment, HTML `<br>` line breaks (preserving `<br>` inside code spans), escaped/code-span pipe handling, multi-line row dividers, streaming stability, and stacked vertical card fallback on narrow terminals.
- **Desktop/WebUI sidebar working indicators (#204):** Tracked active and background running threads globally (`runningThreadIds` with `threadTurnEpochRef` fencing against stale `threads/read` snapshots) and added Android-parity accent dots on agent icons, running spinners on session rows, and spinners on collapsed Project rows with running children (honoring `prefers-reduced-motion`).

### Changed
- **Gradle cache default moved off `/tmp` (#201):** Updated `Makefile` to default `GRADLE_USER_HOME` to `${XDG_CACHE_HOME}/modex-gradle` / `~/.cache/modex-gradle` instead of `/tmp/modex-gradle` (`tmpfs`).

### Fixed
- **Android Hosts cold-start flash & Cloud Relay SWR cache (#202):** Added encrypted SWR `cached_hosts` persistence, `CloudHostSkeletonCard` shimmer loading, retryable error card, `"Checking…"` / `"Unverified"` status badges, `authenticate()` race fencing, and cold-sync dedup guards preventing `"No computers linked yet"` flashes and Cloud Relay profile teleport into saved SSH hosts.
- **Desktop translucent text selection (#205):** Replaced opaque `--mx-primary-container` `::selection` fills with a shared translucent accent tint (`0.32` dark / `0.28` light) matching xterm, removed the forced foreground `color` override so syntax highlighting and links stay intact, and injected concrete `rgba(...)` literals via `#mx-selection-style` to avoid WebKitGTK dynamic `var()` quirks.
- **Desktop Codex unloaded-thread auto-resume (#206):** Automatically recovers unloaded (`status: notLoaded`) and `session_not_owned` / `thread_not_found` Codex threads via single-flight `threads/resume` during `openThread` Stage 2 and retries once across `turn/start`, `threads/mode`, `threads/permissions`, and `threads/status`, rolling back cleanly on mid-resume Stop and preserving `active_writer` takeover prompts.

## [v0.1.0-dev.105] - 2026-12-19

### Changed
- **Android multi-client Event Hub attach (#199):** Migrated Android SSH and Cloud Relay connections from legacy single-slot `--attach` to `--attach --hub --client-kind android` with automatic fallback to legacy `--attach` on pre-Hub hosts, eliminating `"Supervisor already has another client attached"` when multiple Android profiles (e.g., Direct SSH + Cloud Relay) or devices connect concurrently alongside TUI, CLI, and Desktop.

### Fixed
- **Android Hub framing & reconnect safety (#199):**
  - Handle direct Hub RPC success/error replies ahead of the stream error guard, accept `resynced: true` with `cursor >= 0` (including fresh `cursor: 0`), apply `snapshot` decision envelopes without moving the cursor, drop `ephemeral` PTY frames from disk persistence, and allow monotonic non-contiguous `seq` in Hub mode (keeping legacy strict contiguous checks unchanged).
  - Preserve uncertain-write warning banners on non-recovering Hub reconnects (`planHubReconnect`), guard Windows PowerShell `&` attach retries against clobbering real Hub/supervisor/journal errors, wait up to 300ms for SSH stderr flush, and isolate per-attempt stderr buffers.
  - Classify Hub-specific attach errors (`too many clients attached`, `previous client did not disconnect in time`, `pending decisions exceed relay limit`).

## [v0.1.0-dev.104] - 2026-12-19

### Added
- **Dynamic Antigravity catalog & hot-reload (#197):** Dynamically expose the full `agy 1.6.1+` model and reasoning-effort catalog across both Orchestrator Planner and Executor pickers, resolve legacy `settings.json` aliases in memory with generation-conflict guards, filter non-effort qualifiers (`preview`, `thinking`, `lite`), and hot-reload updated `agy` binaries cleanly with `binaryEpoch` cache fencing (no `turn/interrupt` stalls).

## [v0.1.0-dev.103] - 2026-12-19

### Added
- **Synced `/snip` prompt snippets (#195):** Shared `~/.config/modex/snippets.json` store with `/api/snippets` REST CRUD, TUI `/snip` picker/editor, and Desktop/WebUI Composer autocomplete and multiline expansion (never auto-sends).
- **Horizon TUI multi-host & workflow commands (#192, #193):** Added `/hosts` multi-host SSH/Cloud Relay switcher (`--host`, `/workspace`, remote SFTP `/attach`), `/checkpoints` with diff preview and undo, `Ctrl+F` transcript search, `Ctrl+G`/`/prompts` jump, and `/sessions` rename/delete.

### Changed
- **Desktop architecture cleanup (#194):** Split Desktop frontend state controllers and Settings tabs into modular packages under `desktop/src/state/` and `desktop/src/components/settings/`.
- *(Follow-up docs refresh for `v0.1.0-dev.103` landed in #196; `v0.1.0-dev.104` docs refresh landed in #198.)*

## [v0.1.0-dev.102] - 2026-12-18

### Added
- **Unified config & themes (#187):** Centralized `~/.config/modex/` (`config.json`, `tui.json`, `desktop.json`) and 19 dark/light themes + 9 custom accents across Android, TUI, and Desktop.
- **Cross-platform OS & in-app notifications (#188):** Added `internal/notify` desktop/OSC notifications and in-app toast delivery across TUI and Desktop.
- **Desktop Android parity & Settings (#189):** Added Android-style 3-column toggleable layout, 45 `ChatGlyph` icons, full Settings modal, and customizable keybindings with conflict guards.
- **TUI glass overlays & `/resume` (#191):** Made overlays transparent, added `/sessions` skeleton loading, inline non-jumping Usage spinner, `/resume` for the last exited session, and focus resync / history backfill.

### Fixed
- **Concurrency & godfile hardening (#190):** Resolved Android ViewModel/transport races and Go hub/runtime concurrency issues while decomposing oversized files.

## [v0.1.0-dev.101] - 2026-12-18

### Added
- **Wave 3 Engine/Gateway split (#181):** Decoupled the persistent `--engine` daemon (`internal/engineipc`) from the hot-swappable Gateway (`modex service reload --gateway`) so active turns and native CLI leases survive Gateway upgrades.
- **Horizon Surface TUI (#183, #185):** Redesigned TUI with cached 0ms agent pill dock, Horizon Light Beam progress indicator, top-right transparent toasts, and bundled Desktop build fixes.
- **First-Class Orchestrator on Desktop & CLI/TUI (#184):** Added dedicated Orchestrator conversations and pipeline views across Desktop/WebUI and CLI/TUI.

### Fixed
- **Synchronized turn timers (#182):** Aligned Desktop and TUI elapsed turn timers with Android.

## [v0.1.0-dev.100] - 2026-12-17

### Added
- **Cross-OS Tauri v2 Desktop & embedded Web UI (#170, #171, #172, #173, #174, #176, #177, #178):** Shipped `modex-desktop` installers (Linux `.deb`/`.rpm`/`.tar.gz`, macOS `.dmg`, Windows NSIS `-setup.exe`), embedded `modex ui`, cascading SVG model/effort pickers, shimmer skeletons, collapsible `Vibe`/`Tech` activity steps, Multi-Host Direct SSH/Relay (`internal/remotehub`), and Desktop Live Preview Studio.
- **Multi-Client Event Hub, PTY Broker & Scriptable CLI (#162, #163, #164, #165, #169):** Added `Hub:true` event multiplexing, cross-platform persistent PTY broker (`creack/pty` + Win32 `ConPTY`), realtime `threads/updated` sync, Bubble Tea TUI with image paste/attachments, and `--json` CLI commands (`sessions`, `worktrees`, `workers`, `term`, `events`).
- **Smooth adaptive streaming pacer (#179, #180):** Added adaptive token/Markdown streaming smoothing across Android, TUI, and Desktop (`v0.1.0-dev.99` tag included #179) plus Android slow-frame catch-up.

### Fixed
- **TUI UX, composer & session switching (#166, #167, #168):** Improved session switch speed, composer balance/cursor/Markdown rendering, modal layout, and mode guards.

## [v0.1.0-dev.98] - 2026-12-16

### Added
- **Direct SSH QR pairing (#160):** Added `modex pair` terminal QR flow and Android CameraX/ZXing scanner registering locally generated Ed25519 public keys over ephemeral pinned TLS.

## [v0.1.0-dev.97] - 2026-12-16

### Added
- **Android Host Doctor UI (#159):** Surfaced read-only `modex doctor` diagnostics directly inside the Android app.

## [v0.1.0-dev.96] - 2026-12-16

### Added
- **Workspace Git panel (#158):** Added zero-token diff viewer, staging, branch checkout, stash, commit, and push controls in Android (plus ViewModel shell refactor in #157).

## [v0.1.0-dev.95] - 2026-12-15

### Added
- **Self-update (#156):** Added `modex upgrade` for host binaries and in-app signed APK updates on Android.

## [v0.1.0-dev.94] - 2026-12-15

### Added
- **Host storage cleanup (#155):** Added host storage inspection and `modex cleanup` controls across CLI and Android.

## [v0.1.0-dev.93] - 2026-12-15

### Fixed
- **Supervisor drain deadlock (#153):** Fixed re-entrant drain-notification deadlock during reload, alongside CI workflow flake fixes and docs sync (#154).

## [v0.1.0-dev.92] - 2026-12-15

### Added
- **Showcase site & release automation (#152):** Launched `modex.io.vn`, aggregate SHA-256 checksums, and automated multi-platform release packaging.
- **One-line installers & `modex doctor` (#150):** Added `install.sh`, `install.ps1`, and read-only host/runtime diagnostics.
- **Cloud Relay abuse hardening (#151):** Added bounded rate limits, stream/push quotas, non-blocking backpressure eviction, and 15m idle watchdog to `modex-cloud`.

## [v0.1.0-dev.91] - 2026-12-15

### Added
- **Native Windows 10/11 host support (#147, #148):** Added Win32 NTFS DACL state protection, `LockFileEx` locking, `\ModexHost` Task Scheduler + Job Object reload, Windows OpenSSH / Cloud Relay, and Windows desktop packaging (WSL2 optional).
- **Android Host Reload controls (#149):** Added drain telemetry, blocker breakdown, Reload/Cancel controls in Host settings, and a live draining banner in chat.

## [v0.1.0-dev.90] - 2026-12-14

### Added
- **Zero-downtime host reload (#146):** Added `modex service reload` draining active work and replacing the supervisor in place via `execve`, plus automatic Android `cursor = 0` instance resync on supervisor swap.

[Unreleased]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.105...HEAD
[v0.1.0-dev.105]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.104...v0.1.0-dev.105
[v0.1.0-dev.104]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.103...v0.1.0-dev.104
[v0.1.0-dev.103]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.102...v0.1.0-dev.103
[v0.1.0-dev.102]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.101...v0.1.0-dev.102
[v0.1.0-dev.101]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.100...v0.1.0-dev.101
[v0.1.0-dev.100]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.98...v0.1.0-dev.100
[v0.1.0-dev.98]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.97...v0.1.0-dev.98
[v0.1.0-dev.97]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.96...v0.1.0-dev.97
[v0.1.0-dev.96]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.95...v0.1.0-dev.96
[v0.1.0-dev.95]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.94...v0.1.0-dev.95
[v0.1.0-dev.94]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.93...v0.1.0-dev.94
[v0.1.0-dev.93]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.92...v0.1.0-dev.93
[v0.1.0-dev.92]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.91...v0.1.0-dev.92
[v0.1.0-dev.91]: https://github.com/warmdev17/modex/compare/v0.1.0-dev.90...v0.1.0-dev.91
[v0.1.0-dev.90]: https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.90
