# Vibe Code Studio: Live Localhost Preview Tunnel & Circle-to-Annotate Feedback Loop

**Date:** 2026-12-08
**Status:** Approved for implementation (`/goal` autonomous delivery)
**Base Revision:** `main` (`8735613`, host `0.1.0-dev.70+parity.1`, Android `v0.1.0-dev.70` / `versionCode 113`)
**Target Release:** Paired host + signed FCM Android pre-release `v0.1.0-dev.71` (`versionCode 114`)

---

## 1. Intent & Why

Mobile coding with Modex lets developers drive Codex, Antigravity, OpenCode, and Claude Code from a phone, but verifying web UI changes still requires walking back to the desktop browser, taking manual screenshots, and typing imprecise prose descriptions ("move the button on the left down a bit").

**Vibe Code Studio** closes that loop directly inside Modex's existing `WorkspaceShell` seam (`WorkspacePane.PREVIEW`), `internal/preview` registry, and structured `runtime.InputPart` pipeline:
1. **Zero-config loopback preview over SSH & Cloud Relay:** Discover running local dev servers on the host (or register any `localhost:<port>`), tunnel them exclusively over the existing authenticated end-to-end encrypted JSch `Session` (`direct-tcpip` bound strictly to `127.0.0.1:0` on Android), and render live apps with native HTTP + WebSocket HMR support without exposing public ports or touching `modex-cloud`.
2. **Circle-to-annotate + voice feedback -> agent turn:** Freeze the live WebView frame, draw freehand circles/marks in Catppuccin Mocha stroke colors, optionally dictate a voice note or include captured JS console errors, upload the composited annotated screenshot via the existing private SFTP attachment channel, and dispatch a structured `InputPart` prompt (`annotation` + optional `voice_note` + optional `text`) directly into the active conversation across all four runtimes.

---

## 2. Goals, Non-Goals & Security Invariants

### Goals
- Wire `internal/preview` with bounded registry storage, same-UID Linux `/proc` loopback dev-server discovery (workspace-prioritized, excluding internal Modex/agent/DB daemons), loopback reachability probing (`127.0.0.1` vs `::1`), and cross-platform non-Linux fallback.
- Expose 3 allowlisted wire RPCs (`preview/list`, `preview/register`, `preview/unregister`) on `modex-host`, advertise `"preview_tunnel"` in host `ready` capabilities, and extend `runtime.InputPart` `annotation` with optional sanitized `url` metadata.
- Add managed single-active-tunnel SSH local port forwarding (`127.0.0.1:0 -> loopbackHost:remotePort`) to Android `SshTransport` working over both Direct SSH and Cloud Relay, with deterministic teardown on switch/close/disconnect.
- Add `android/app/src/main/res/xml/network_security_config.xml` keeping `cleartextTrafficPermitted="false"` globally while allowing cleartext strictly for device loopback (`127.0.0.1`, `localhost`).
- Build `WorkspacePane.PREVIEW` (`PreviewStudioPane`, `PreviewTargetSheet`, `PreviewAnnotationOverlay`) strictly following `DESIGN.md` (Catppuccin Mocha via `LocalModexPalette.current`, `0dp` elevation + `0.5dp` hairlines, compact `52–56dp` bars, `>= 48dp` touch targets, flat press feedback, zero mystery icons).
- Update EN/VI docs (`README.md`, `README.vi.md`, `docs/status.md`, `docs/agents.md`, `docs/roadmap.md`, `docs/vi/status.md`, `docs/vi/agents.md`, `docs/vi/roadmap.md`, `docs/architecture.md`, `docs/vi/architecture.md`), merge PR via `--merge`, clean feature branch & worktrees, and ship paired `v0.1.0-dev.71`.

### Non-Goals
- Multi-port simultaneous side-by-side preview panes or split-screen chat+WebView (phone portrait favors clean full-height switching with a 1-tap return bar).
- Inspecting/editing DOM elements via Chrome DevTools Protocol or injecting arbitrary JS bridges (`addJavascriptInterface` stays strictly forbidden).
- Changing `modex-cloud` or deploying VPS changes.
- Recording raw audio files (voice dictation uses Android `RecognizerIntent` -> structured `voice_note.transcript`).

### Security & Failure Invariants
1. **Strict Loopback-Only Enforcement (No SSRF):** Host `preview/register` and `preview/list` accept ONLY `http://127.0.0.1:<port>`, `http://localhost:<port>`, or `http://[::1]:<port>` (`port` in `1..65535`, no userinfo/query/fragment/path). Android `SshTransport.openPreviewTunnel` independently re-validates loopback host & port and binds ONLY to `127.0.0.1:0` (never `0.0.0.0`).
2. **Exclude Internal Control Ports:** Host discovery excludes Modex's own supervisor TCP listener port and known internal agent/daemon processes (`modex-host`, `modex-relay`, `opencode`, `codex`, `agy`, `claude`, `sshd`, `adb`, DB engines). `preview/register` explicitly rejects the active supervisor listener port.
3. **Hardened WebView Sandbox:** `allowFileAccess = false`, `allowContentAccess = false`, `mixedContentMode = MIXED_CONTENT_NEVER_ALLOW`, `setSupportMultipleWindows(false)`, `safeBrowsingEnabled = true`, zero `addJavascriptInterface`, top-level `shouldOverrideUrlLoading` restricted strictly to `http://127.0.0.1:<activeLocalPort>` / `http://localhost:<activeLocalPort>`, and `shouldInterceptRequest` blocks `file://` and `content://` subresources.
4. **Bounded Resources & Clean Teardown:** Registry capped at `MaxTargets = 32`; console error ring buffer capped at 10 sanitized entries (`<= 240` chars each); screenshot scaled to `<= 1440px` edge and compressed (`<= 2 MiB` target, strictly `< 8 MiB` Antigravity cap); WebView destroyed and SSH local forward closed on close/switch/disconnect/`onCleared`.
5. **Wire & Upgrade Compatibility:** Older Android APKs ignore `"preview_tunnel"`; older hosts omit `"preview_tunnel"` so Android cleanly hides Preview entry points. Encrypted state & upgrade path (`113 -> 114`) stay 100% compatible.

---

## 3. Protocol Contracts

### 3.1 Host Wire RPCs (Allowlisted in `internal/bridge/protocol.go`)
- `preview/list`:
  - Request: `{"workspace": "<abs-path>" (optional), "thread_id": "<id>" (optional)}`
  - Response: `{"targets": [PreviewTarget...]}` sorted by: `registered` workspace match -> `detected` workspace match -> other `registered` -> other `detected`, then port ascending.
- `preview/register`:
  - Request: `{"url": "http://127.0.0.1:5173" | "port": 5173, "label": "optional", "workspace": "<abs-path>" (optional), "thread_id": "<id>" (optional)}`
  - Response: `{"target": PreviewTarget}`
- `preview/unregister`:
  - Request: `{"id": "<target-id>"}`
  - Response: `{"removed": true | false}`

`PreviewTarget` JSON shape:
```json
{
  "id": "prev_a1b2c3",
  "workspace": "/home/warmdev/Workspace/app",
  "url": "http://127.0.0.1:5173",
  "host": "127.0.0.1",
  "port": 5173,
  "label": "vite · :5173",
  "source": "registered",
  "listening": true,
  "workspace_match": true,
  "process": "vite",
  "created_at": "2026-12-08T14:20:00Z"
}
```

### 3.2 Structured Prompt `InputPart` Extension (`internal/runtime/input.go`)
- Additive optional field on `InputPart` for `"annotation"`: `URL string json:"url,omitempty"` (`<= 512` bytes, no ASCII control chars).
- `LowerPartsToLegacy` formats:
  `[Visual annotation url=<url> region=(x,y,w,h) viewport=<vp>] <note>`
  plus attaches `path` with `kind: "image"`, and appends `[Voice note] <transcript>` when a `voice_note` part is present.

---

## 4. Android UX & Component Structure (`DESIGN.md` Compliant)

- **Entry Points:**
  1. `SessionConfigSheet`: labeled `SheetActionRow` **"Preview"** (`ChatIcon.Preview`, subtitle `"Live localhost preview & annotate"`, value shows active `:<port>` when live) whenever `sessionCapabilities.previewTunnel && selected.isNotBlank()`.
  2. Active return bar in `ChatPane` (only when a preview tunnel is live for the current session): compact `mocha-mantle` + hairline bar (`Preview · :5173` + `Open` button + `Close` button) so returning to the live preview after an agent edit takes 1 tap.
- **`WorkspacePane.PREVIEW` (`PreviewStudioPane`):**
  - Compact `52dp` top bar: labeled `Chat` back pill (`>= 48dp`), active target title + current path (`fontFamily = Monospace`), refresh & `Servers` picker actions.
  - Full-height sandboxed `WebView` with loading progress bar, clear offline/blocked-navigation callout, and clickable JS console error pill when errors occur.
  - Bottom studio bar (`mocha-mantle` + hairline top border): `Mobile | Desktop` viewport toggle (`ModexSegmentedControl` compact or labeled toggle), `Servers` selector, and primary `mocha-blue` **`Annotate`** button.
- **`PreviewTargetSheet` (`ModexBottomSheet`):**
  - Detected & saved local servers (`SheetGroupCard` + `SheetActionRow` showing listening indicator, process/label, `:port`, workspace badge, and remove option for registered targets).
  - Manual port connect form (`ModexTextField` for port `1..65535` + optional label + primary `Connect` button).
- **`PreviewAnnotationOverlay`:**
  - Frozen captured screenshot in `mocha-crust` frame with freehand Compose `Canvas` drawing (normalized `[0..1]` stroke mapping over exact `ContentScale.Fit` rect).
  - Compact `52dp` top bar (`Cancel`, `Annotate`, `Undo`, `Clear`) + 4 Mocha color swatches (`48dp` targets).
  - Bottom feedback card (`mocha-base` + hairline): optional `"Include N console errors"` chip, `ModexTextField` (`"Describe the change…"`), Voice dictate button (`ChatIcon.Mic`, `RecognizerIntent`), and full-width `mocha-blue` **`Send to agent`** button.
