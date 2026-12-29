# Modex Computer Use — Architecture & Implementation Design

**Date:** 2026-12-29  
**Status:** Approved for M1 Implementation  
**Scope:** Linux-first (`Xvfb` Virtual Sandbox + `niri` Live Peek planned for M3), agent-neutral via built-in MCP in `modex-host`, remote viewing and Take Over on Android and Desktop over existing Zero-Trust SSH / Cloud Relay transport.

---

## 1. Goals & Non-Goals

### Goals
- Give every agent supported by `modex-host` (Codex, Antigravity, Claude Code, OpenCode, and Orchestrator) the same safe, structured **Computer Use** capability through a built-in stdio MCP bridge (`modex __computer-mcp`).
- Run Linux GUI tasks completely headless inside an isolated **`Xvfb`** virtual desktop (`1280×720` default, optional `i3` window manager with frameless fallback) so work proceeds even when the host is locked after a reboot (`Linger=yes`) and never hijacks the user's real cursor or exposes personal desktop apps.
- Provide live mobile-friendly viewing and touch/keyboard **Take Over** over existing Modex SSH/Relay transport with strict backpressure so video frames never starve chat/approval traffic.
- Enforce Zero-Trust, fail-closed safety: disabled by default, explicit host opt-in, per-session lease (`agent` / `user` / `none`), Panic Stop, CAPTCHA/2FA/OS-auth hard stop routed to human Take Over, rate-limit & step budgets, idle auto-reap, process-group isolation, and zero input replay on reconnect.

### Non-Goals (v1 / M1)
- No silent background input injection into real Wayland (`niri`) windows. Real desktop inspection (`live_peek`) is strictly read-only in M3.
- No access to the user's personal browser profile, password manager, SSH keys, or GPG keyring inside sandboxed apps.
- No audio forwarding or GPU-accelerated remote desktop protocol (WebRTC/VNC) in M1.
- No macOS or Windows capture/input implementation in M1 (clean build-tagged stubs keep cross-builds green until M3).

---

## 2. Two-Tier Model

| Tier | Mode | Purpose | Milestone |
|---|---|---|---|
| **Tier 1** | `virtual_sandbox` | Isolated headless `Xvfb` display (`1280×720x24`), private `0600` `XAUTHORITY` (MIT-MAGIC-COOKIE-1), optional `i3` WM (with frameless fallback), isolated browser profile, sandbox-scoped `xclip` clipboard, `xdotool` input, `maim`/`import` capture, optional bounded `AT-SPI` accessibility tree. | **M1** |
| **Tier 2** | `live_peek` | Read-only inspection of real `niri` Wayland windows via `niri msg --json`, `grim`, and `AT-SPI`, with user region annotation sent to the agent. Zero input injection. | **M3** |

---

## 3. Component Architecture

```text
  [Android Phone / Desktop App]
    ├── Chat Timeline  ──► Activity Card (cropped 240×160 thumbnail + red target dot)
    └── Computer View  ──► Live Stream (1–6 FPS JPEG, <=150 KiB) + Take Over + Panic Stop
            ▲
            │  Existing Zero-Trust SSH / Cloud Relay Stream
            │  (Drop-oldest frame queue, zero head-of-line blocking on chat/decisions)
            ▼
  ┌────────────────────────── modex-host (Go) ──────────────────────────┐
  │  Capability: "computer_use" (feature OFF by default in config)      │
  │                                                                      │
  │  internal/computeruse/                                               │
  │    ├── Manager       (config, lease state machine, rate-limit,      │
  │    │                  step budget, idle auto-reap, action ring)      │
  │    ├── FrameLoop     (active only when viewerCount>0 && !paused;    │
  │    │                  SHA-256 change skip; adaptive FPS & quality)   │
  │    ├── IPC Server    (Unix socket <stateDir>/computeruse.sock, 0600)│
  │    │       ▲                                                         │
  │    │       └──► [modex __computer-mcp] (stdio MCP JSON-RPC 2.0)     │
  │    │               ▲                                                 │
  │    │               └── Codex / Antigravity / Claude / OpenCode / Orchestrator
  │    │                                                                 │
  │    └── Backend (OS build-tagged)                                     │
  │         ├── Linux: Xvfb + MIT-MAGIC-COOKIE-1 + optional i3 +        │
  │         │          xdotool + maim/import + xclip + optional AT-SPI  │
  │         └── Other: clean unavailable stub (M3 adapters)             │
  └──────────────────────────────────────────────────────────────────────┘
```

---

## 4. Coordinate, Accessibility & Streaming Contracts

- **Normalized coordinates:** All pointer and scroll coordinates cross IPC, MCP, and client RPCs on a `0..1000` grid (`x`, `y`), validated strictly and mapped into `[0, width-1] × [0, height-1]` by `modex-host`.
- **Accessibility-first, Screenshot-second:** `computer_observe` returns visible window geometry plus a bounded (`<= 16 KiB`) `AT-SPI` interactive element summary when `python3` + `gi.repository.Atspi` are available, and optionally attaches a resized JPEG frame (`<= 1280px` longest edge, adaptive quality `68 → 55 → 42`, capped at `150 KiB`).
- **Adaptive backpressure stream:**
  - Frame capture runs **only** when `session != nil && viewerCount > 0 && !streamPaused`.
  - Idle rate defaults to `1 FPS` (skipping identical frames via SHA-256 hash); action bursts rise up to `StreamMaxFPS` (default `6 FPS`, clamped `1..10`) for `2s`.
  - Emits frames through a drop-oldest buffer (`cap 1`) so slow cellular links never queue stale screenshots or block transcript/approval events.
- **Chat action thumbnails:** Click/drag actions render a `240×160` JPEG crop centered on the target pixel with a red ring/dot marker (using Go stdlib `image`, `image/draw`, `image/jpeg`).

---

## 5. Host RPCs, Capability & MCP Tool Surface

### Host Capability
- Advertised as `"computer_use"` on the unified multi-agent host (`kind == "codex"`).
- **Capability presence ≠ enabled:** `config.enabled` defaults to `false` in `<stateDir>/computeruse.json` (`0600`).

### Host RPCs (`computer/*`)
- **Read-only / OOB safe:** `computer/status`, `computer/frame`, `computer/clipboard/get`.
- **Mutating / control:** `computer/config/set`, `computer/session/start`, `computer/session/stop`, `computer/session/launch`, `computer/stream/set`, `computer/input`, `computer/takeover/set`, `computer/panic_stop`, `computer/clipboard/set`.
- **Drain semantics during `modex service reload`:**
  - Live sandbox (`running` or `takeover`) reports `computer_use_active` to the drain controller.
  - Mutating starts/inputs (`computer/config/set`, `computer/session/start`, `computer/session/launch`, `computer/input`, `computer/clipboard/set`) are gated while draining.
  - Safety/inspection methods (`computer/status`, `computer/frame`, `computer/stream/set`, `computer/session/stop`, `computer/panic_stop`, `computer/takeover/set`) stay allowed while draining so the user can always observe, hand back, or stop.

### Streaming Events
- `computer/session/updated` — session state/lease/apps snapshot.
- `computer/action` — normalized action log entry (with optional cropped red-dot thumbnail).
- `computer/takeover_required` — emitted when an agent invokes `computer_request_takeover`.
- `computer/frame` — throttled live JPEG frame when streaming is active.

### Built-in Stdio MCP Tools (`modex __computer-mcp`)
1. `computer_status`
2. `computer_start_sandbox`
3. `computer_launch_app` (`preset`: `"browser" | "terminal" | "custom"`, optional validated `http://`/`https://` `url`)
4. `computer_observe` (`include_screenshot`, `include_accessibility`)
5. `computer_click` (`x`, `y` in `0..1000`, `button`: `"left"|"right"|"middle"`, `count`: `1|2`)
6. `computer_type` (`text` passed via stdin to `xdotool type --file -`, never shell-interpolated)
7. `computer_key` (`keys` validated against strict X11 keysym allowlist; blocks VT-switches & `XF86*`)
8. `computer_scroll` (`x`, `y`, `delta_x`, `delta_y`)
9. `computer_clipboard` (`action`: `"get"|"set"`, optional `text`, bounded `64 KiB`, sandbox-only)
10. `computer_request_takeover` (`reason`)

---

## 6. Security, Isolation & Crash Recovery

- **Default OFF / Fail-closed:** While `enabled == false`, all mutating RPCs and MCP tools return a structured disabled error; `status` and diagnostics remain readable so clients can display setup hints (`Xvfb`, `xdotool`, `maim`/`import`, `xclip`, `i3`, `AT-SPI`, `niri`, `grim`).
- **Disabling stops active sandbox:** Setting `enabled: false` immediately terminates any running sandbox.
- **Sanitized child environment:** Every app/WM launched inside `Xvfb` receives an explicit stripped environment with `DISPLAY=:<N>`, private `XAUTHORITY` (`0600`), and sandboxed `HOME`/`XDG_CONFIG_HOME`/`XDG_CACHE_HOME`. Host `WAYLAND_DISPLAY`, `NIRI_SOCKET`, `SWAYSOCK`, `I3SOCK`, and host `XAUTHORITY` are never passed through.
- **Browser isolation:** Browser launches always pass a fresh `--user-data-dir=<sessionDir>/browser-profile` (or `-profile` for Firefox) and validate URLs to `http://` or `https://` only.
- **MIT-MAGIC-COOKIE-1 written directly:** Go writes the binary `Xauthority` record (`0600`) with 16 random bytes from `crypto/rand` without requiring the external `xauth` CLI.
- **Process groups & stale boot cleanup:** All sandbox processes run under `internal/procgroup`. Each session writes `meta.json` (`pgid`, `display`, `created_at`). On host boot, `CleanupStale` checks `/proc/<pid>/cmdline` to verify the orphaned PGID leader actually contains `Xvfb` before terminating, then removes stale temp dirs.

---

## 7. Unified CDP Browser Control & `@tab` Targeting

Both browser paths share one CDP action/observation surface in `internal/computeruse/` and stream into the same **Computer View** on Desktop and Android:

| Source | Prefix | Transport | Profile & Isolation |
|---|---|---|---|
| **Internal Persistent Browser** | `int:<targetId>` | Headless Chrome (`--headless=new --remote-debugging-port=0 --remote-debugging-address=127.0.0.1`) over `github.com/coder/websocket` | Dedicated `<stateDir>/computeruse/browser-profile` when `persistent_browser_profile: true` (default), ephemeral temp dir when `false`; short `0700` `/tmp/mcu-*` runtime dir on Linux to satisfy `AF_UNIX` 108-byte `sun_path` |
| **User Chrome Companion Extension** | `ext:<tabId>` | Manifest V3 extension (`extensions/chrome-companion/`) using `chrome.debugger` + Native Messaging (`modex __browser-bridge`) -> mode-`0600` `<stateDir>/browser-bridge.sock` | Zero open debug port; per-tab opt-in sharing or explicit `@tab:` auto-attach; instant `detach_all` on Panic Stop |

### Unified `BrowserTab` & `@tab:<slug>` Prompt Injection
- Each tab exposes a deterministic unique marker `@tab:<slug>` (lowercase `[a-z0-9-]`, max 48 chars, e.g., `@tab:ext-42-github-com` or `@tab:int-1-localhost-3000`).
- Desktop (`Composer.tsx`) and Android (`ReferencePicker.kt` / `PromptComposer.kt`) surface live browser tabs inside the existing `@` autocomplete picker without adding new parameters to `ChatPane`.
- In `cmd/modex-host/agent_chat.go`, `injectBrowserTabReferences` strips `kind: "browser_tab"` from `references` (so no backend rejects unknown reference kinds), auto-pins the first matched tab, and appends a concise `[Modex Browser Target]` block on `turn/start` and `turn/steer` across **all** agents (Codex, Antigravity, Claude Code, OpenCode).

### Additional Host RPCs & MCP Tools
- **RPCs (`computer/*`):** `computer/tabs/list`, `computer/browser/start`, `computer/browser/stop`, `computer/browser/open`, `computer/browser/select`, `computer/browser/navigate`, `computer/browser/close_tab`, `computer/browser/clear_profile`, `computer/view/source`.
- **Event:** `computer/tabs/updated` — live internal + extension tab list and active view source.
- **MCP tools (`modex __computer-mcp`):** `browser_tabs`, `browser_open`, `browser_observe`, `browser_click`, `browser_type`, `browser_key`, `browser_scroll`, `browser_navigate`, `browser_console`.
- **Zero-Trust guardrails:** master `config.enabled` stays `false` by default; navigation validates `http://` / `https://` only; Panic Stop detaches every extension debugger immediately and optionally terminates Internal Browser & `Xvfb`.
- **Idle auto-reap:** Default `900s` (15 minutes) idle timeout tears down `Xvfb` and all children cleanly to reclaim host RAM.
- **Lease & Panic Stop:**
  - User **Take Over** sets `lease_owner = "user"`; agent MCP mutating calls fail with `takeover_active` until handed back.
  - **Panic Stop** sets `state = "frozen"` and `lease_owner = "none"` immediately (and optionally terminates the entire sandbox when `terminate: true`).
  - Reconnect never replays uncertain click/key actions.
- **Corrupt config recovery:** Invalid `<stateDir>/computeruse.json` safely falls back to `DefaultConfig()` (`enabled: false`) with a warning rather than failing supervisor boot.

---

## 7. Phased Delivery Roadmap

| Milestone | Scope | Verification |
|---|---|---|
| **M1 — Core Host + MCP + Linux Virtual Sandbox** | `internal/computeruse`, `modex __computer-mcp`, `"computer_use"` capability, 12 `computer/*` RPCs, drain integration, `i3` + frameless fallback, sandbox `xclip` clipboard. | `go vet`, Windows cross-build, `go test -race` including live Linux `Xvfb` integration test (zero zombie check), `scripts/test_supervisor.py`. |
| **M2 — Android & Desktop Computer View + Take Over** | Live adaptive frame viewer, pinch-zoom & touch/key Take Over, Panic Stop, red-dot action cards in chat, Host Settings opt-in toggle & diagnostics (`DESIGN.md` compliant, zero new `ChatPane` params). | Android & Desktop unit/lint/UI/e2e checks and rendered screenshots. |
| **M3 — Live Peek (`niri`) & Cross-Platform Adapters** | Read-only real desktop window list (`niri msg --json`), `grim` capture, region annotation to agent, macOS/Windows adapters. | Read-only `niri` peek tests and cross-platform builds. |
