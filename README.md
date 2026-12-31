<p align="center">
  <strong><a href="README.md">English</a></strong> · <a href="README.vi.md">Tiếng Việt</a> · <a href="https://modex.io.vn/">Showcase Site</a>
</p>

<p align="center"><img src="site/assets/icons/modex-mark.svg" width="64" height="64" alt="Modex"></p>
<h1 align="center">Your coding agents, across phone, terminal, and desktop.</h1>
<p align="center">A Zero-Trust cross-device cockpit for driving Codex, Claude Code, OpenCode, and Antigravity on your own machine from native Android, a borderless Bubble Tea TUI &amp; scriptable JSON CLI, or Tauri v2 Desktop — all synced live over SSH or self-hosted Cloud Relay.</p>

<p align="center">
  <a href="https://github.com/warmdev17/modex/releases/tag/v0.2.0-beta.1"><img alt="Public Beta" src="https://img.shields.io/badge/beta-v0.2.0--beta.1-89b4fa?labelColor=1e1e2e"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/License-AGPL--3.0-cba6f7?labelColor=1e1e2e"></a>
  <a href="https://github.com/warmdev17/modex/actions/workflows/verify.yml"><img alt="CI" src="https://github.com/warmdev17/modex/actions/workflows/verify.yml/badge.svg"></a>
  <a href="#runtime-support"><img alt="Codex 100%" src="https://img.shields.io/badge/Codex-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="Claude Code 100%" src="https://img.shields.io/badge/Claude%20Code-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="OpenCode 100%" src="https://img.shields.io/badge/OpenCode-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="Antigravity 100%" src="https://img.shields.io/badge/Antigravity-100%25-a6e3a1?labelColor=1e1e2e"></a>
</p>

> **Public Beta (`AGPL-3.0`).** Modex `v0.2.0-beta.1` marks the transition from `0.1.0-dev.*` previews to our unified Liquid Glass Public Beta across Android, Desktop, Horizon TUI, and Cloud Relay.

## Showcase

| Android Liquid Glass | Computer Use v3 &amp; `@tab` | Desktop Diff &amp; Hunk Stage | Horizon TUI &amp; Cloud Relay |
| :---: | :---: | :---: | :---: |
| <img src="site/assets/screens/android_glass_chat_dark.png" width="185" alt="Modex Android Liquid Glass Dark theme chat"> | <img src="site/assets/screens/desktop_glass_computer_use.png" width="230" alt="Modex Desktop Computer Use v3 live Chrome Companion stream with Take Over and Panic Stop"> | <img src="site/assets/screens/desktop_glass_diff.png" width="230" alt="Modex Desktop unified Git diff with one-click hunk staging and DCO commit"> | <img src="site/assets/screens/tui_horizon_prompts.png" width="230" alt="Horizon TUI full-session prompt jump (Ctrl+G) and /computer controls"> |

## Why Modex

Instead of squinting at raw terminal panes on a tiny screen—or losing context when switching between phone, laptop terminal, and desktop—Modex gives you one Zero-Trust Catppuccin Mocha cockpit ([DESIGN.md](DESIGN.md)) across Jetpack Compose Android, a borderless Bubble Tea TUI &amp; scriptable CLI (`modex`), and a React/Tauri v2 Desktop app (`modex-desktop`), all backed by a single headless Go supervisor on Linux, macOS, or native Windows 10/11 (WSL2 optional):

- **Zero-Trust BYO Host:** Provider OAuth logins, CLI binaries, API keys, and source trees stay strictly on your own computer. Even when using [Modex Cloud Relay](docs/modex-cloud-relay.md), SSH end-to-end encryption runs between Android and `modex-host`—relay nodes forward opaque bytes only and Modex never hosts managed agent VMs.
- **Cross-Device Horizon TUI, Scriptable CLI &amp; Desktop Cockpit:** Drive the same live sessions from Android, your terminal (`modex` Horizon Surface Bubble Tea TUI with 0ms cached agent pill dock, transparent glass overlays, Horizon Light Beam progress, `/files`/`/view`/`/edit` workspace viewer with clickable OSC 8 file links &amp; `$EDITOR`, `/resume`, `/checkpoints`, `Ctrl+F` search, full-session `Ctrl+G`/`/prompts` jump, `/computer [status|stop|reload-ext]`, `/sessions` rename/delete, `/hosts` multi-host SSH/Relay switcher + `--host`, `/workspace`, `/model default` &amp; `/agent default`, synced `/snip` prompt snippets, Calm `Vibe`/`Tech`, `/settings` + `--json` CLI via `sessions`, `worktrees`, `workers`, `term`, `events`), or native desktop (cross-OS Tauri v2 `modex-desktop` with `<375 kB` split bundle, sheer Glassy chrome paired with opaque modals/overlays, `Ctrl+Shift+F` global cross-session search with Vietnamese normalization, IDE Markdown with Callouts/`<details>`/MD+CSV table copy, Git `Unified | Split` word-level diff &amp; `j`/`k` `[`/`]` shortcuts + `"Draft commit with Agent"`, synced `/snip` v2 variables &amp; pinning, `★` message bookmarks, Session Insights v2 SVG charts &amp; Markdown summary, read-only Shortcuts reference, synchronous `SplitChatPane` (`Ctrl+\`), system tray &amp; `close_to_tray`, single-instance focus, native dialogs &amp; `modex://` deep links, local host controls/logs &amp; QR phone pairing, Android 3-column toggleable layout, docked right-side file viewer pane with clickable response `file://` links &amp; `Open in Editor`, IME-smooth composer, 45 `ChatGlyph` icons, full Settings modal, customizable keybindings, synced `/snip` autocomplete &amp; multiline expansion, Desktop Live Preview Studio, cascading SVG model/effort pickers, smooth adaptive streaming, shimmer skeletons, and `@xterm/xterm` host PTYs).
- **Vibe Code Studio (Android &amp; Desktop):** Automatically discovers workspace localhost dev servers, surfaces a 1-tap `Open` card, opens `localhost` links in an SSH `direct-tcpip` loopback WebView/proxy (`Mobile` and true `1280px` `Desktop` viewports), resolves component `file:line` via zero-bridge **Tap-to-Inspect**, captures redacted Network `4xx`/`5xx` + Console errors, and sends **Circle-to-Annotate** + voice feedback straight back to the agent.
- **First-Class Multi-Agent Orchestrator:** Runs local 4-role cross-provider workflows (`Planner`, `Implementer`, `Reviewer`, `Deployer`) across Codex, Claude Code, OpenCode, and Antigravity with dedicated Orchestrator conversations and full-pane pipeline views across Android, Desktop/Web UI, and CLI/TUI, isolated Git worktrees, explicit plan/deploy approval gates, role-scoped warm thread reuse, tree delta diffs, soft token budgets, follow-up turns (`Direct` / `Re-plan`), and live Studio preview integration.
- **Zero-Trust Computer Use v3 &amp; Chrome Companion (`v0.3.0`):** Cross-platform native `AF_UNIX` IPC, browser bridge &amp; zero-UAC Windows `HKCU` Native Messaging across Linux, macOS, and Windows 10/11 (Virtual Desktop Sandbox remains Linux-only), persistent internal CDP browser, and **Modex Browser Companion `v0.3.0`** (deterministic ID `hcigamnkpkhfdhjkeneogiapeobdceip`, zero open TCP debug ports), featuring CDP `Page.startScreencast` push streaming, zero-redecode JPEG passthrough, persistent Linux `ffmpeg` MJPEG grabber, `browser_batch` (1–8 steps), `browser_type(submit=true)`, ref-safe compact DOM deltas, event-driven SPA settle (`innerText` filtering), restricted-tab `tabs.update` navigation, remote **Reload extension**, Chrome tab `detach`/`close` setting, 1-click browser &amp; MCP setup, `@tab:` clean chips, explicit **Share &amp; View**, session-scoped inline chat browser previews (`148dp`/`148px`) &amp; 4-step filmstrips, Shadow DOM/iframe snapshots, redacted `browser_network` inspection, Domain Guard &amp; sensitive-action Auto-Takeover, reliable auto-release on turn end, and **Point-to-Prompt Element Picker**.
- **Compact Turn History &amp; Full-Session Prompt Jump:** Fast 3-tier turn-based pagination (`view="compact"`, lazy `threads/turn_activity` step loading, full-session `prompt_index`, bidirectional `turn:<N>` / `after_cursor` jumping, and fast structural `history_revision`) paired with collapsible `PROJECTS` &amp; `Collapse all` sidebars across Android and Desktop.
- **Wave 3 Engine/Gateway Split, Unified Config &amp; Resilient UX:** Persistent `--engine` daemon decoupled from the hot-swappable Gateway (`modex service reload --gateway` keeps active turns and native TUI leases uninterrupted), Direct SSH (`LAN` / `Tailscale`), self-hosted WSS Multi-POP Cloud Relay (`Auto` 800ms LAN-first fallback), `<50ms` `MODEX_CLIENT_ID` handover, Android adaptive activity-aware keepalives &amp; 3-minute background idle auto-sleep, unified `~/.config/modex/` (`config.json` including `default_agent` &amp; `default_models`, `tui.json`, `desktop.json`, `snippets.json`), **19 Dark/Light themes &amp; 9 custom accents across Android, TUI, and Desktop**, cross-platform OS + in-app notifications (plus metadata-only FCM HTTP v1 push &amp; **OS Direct Reply**), smooth adaptive Markdown streaming, shadow-Git **Checkpoints &amp; Undo**, smart on-device media compression, and 18+ language `O(N)` syntax highlighting.

## Download

Download **Modex Desktop** (all-in-one installers with built-in local host for Linux `.deb`/`.rpm`/`.tar.gz`, macOS `.dmg`, Windows NSIS `-setup.exe`), the signed **Android APK** (`dev.modex`, Android 8.0 / API 26+), **Modex Browser Companion `v0.3.0` ZIPs** (CWS &amp; unpacked), or prebuilt headless binaries (`modex`, `modex-host`, `modex-cloud`) from the [v0.2.0-beta.1 GitHub pre-release](https://github.com/warmdev17/modex/releases/tag/v0.2.0-beta.1), or browse the [interactive Liquid Glass showcase & product tour](https://modex.io.vn/).

## Quick start

### Option 1 — Modex Desktop (All-in-One, zero terminal setup)

Download and launch `modex-desktop` for Linux, macOS, or Windows 10/11. It bundles both the loopback bridge (`modex-bridge`) and built-in local host (`modex-desktop-host`), **automatically starts the local host on first launch** (reusing any running `modex-host` service), works agent-neutrally even when Codex is not installed, and lets you switch to remote Direct SSH or Cloud Relay hosts anytime inside **Settings → Hosts**.

*(On a fresh machine, make sure at least one agent CLI — `codex`, `claude`, `opencode`, or `agy` — is installed and signed in locally, or connect to a remote host that already has them ready.)*

### Option 2 — Headless Host, Android & Terminal (`modex` TUI)

Install the prebuilt host binaries in one command on Linux, macOS, or native Windows 10/11 (WSL2 optional), verify your setup, and start the supervisor service:

```sh
# Linux / macOS
curl -fsSL https://modex.io.vn/install.sh | sh
modex doctor
modex service install --workspace /absolute/path/to/project
modex service start
```

```powershell
# Native Windows 10/11 (PowerShell)
irm https://modex.io.vn/install.ps1 | iex
modex doctor
modex service install --workspace C:\path\to\project
modex service start
```

Prefer building from source (Go `1.23+`, plus Node/`pnpm` and Rust for the Web UI &amp; `modex-desktop`)? Run `./scripts/build.sh` (POSIX) or `scripts\build.ps1` (Windows), see [Installation](docs/install.md) for Web UI / Tauri build steps, and use `modex service reload` (or `--gateway` for zero-interruption Gateway swaps) after active turns drain cleanly.

Launch the cross-device interfaces on your host:

```sh
modex                          # Horizon Surface Bubble Tea TUI (supports --host <id|name>, /snip, /checkpoints)
modex-desktop                  # Native Tauri v2 Desktop Cockpit (Linux/macOS/Windows)
modex sessions list --json     # Scriptable JSON CLI (also: worktrees, workers, term, events)
```

Configure your agent CLI logins (`codex`, `claude`, `opencode`, `agy`), then pair Android over LAN or Tailscale in one scan with `modex pair` (no private keys in the QR code; Android generates its Ed25519 keypair locally and registers the public key over ephemeral pinned TLS):

```sh
modex pair
```

Or verify your host key fingerprint manually before entering it in Android:

```sh
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256
```

See the [installation guide](docs/install.md), [mobile development notes](docs/mobile-development.md), and the [Free Community Relay & Self-Host Guide](docs/modex-cloud-relay.md).

## How it works

```mermaid
flowchart LR
  A1["Android App (CHAT · ORCHESTRATOR · STUDIO)"] -->|"Direct SSH or E2E Cloud Relay (WSS + direct-tcpip) -> Multi-Client Hub"| B["modex-host (Gateway + Persistent Engine · Multi-Client Hub · PTY Broker · Orchestrator · Checkpoints · Preview Tunnel)"]
  A2["Modex Desktop (modex-desktop)"] -->|"Internal Loopback HTTP/WS Bridge & Remote Hub -> Multi-Client Hub"| B
  A3["Modex TUI & JSON CLI (modex)"] -->|"Local Unix/Pipe Socket -> Multi-Client Hub"| B
  B --> C["Pluggable Runtime Adapters (Codex · Claude Code · OpenCode · Antigravity)"]
  C --> D["Host CLI Logins, Workspaces & Loopback Dev Servers"]
```

`modex-host` persists a bounded event journal across network changes and fan-outs realtime `threads/updated` + execution events across Android, Desktop/Web UI, and CLI/TUI, so active agent turns keep running even when your phone loses coverage or restarts after an app update. Optional FCM push notifications carry opaque metadata IDs only and fetch details over SSH.

## Runtime support

| Runtime | Integration | Highlights |
| --- | :---: | --- |
| **Codex** | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Reference integration: streaming, model/effort, live steering, attachments, approvals & forms, plan mode, permission profiles, context & quota telemetry, subagents, skills/plugins, structured Goals, `modex cli`, external sync, and Checkpoints. |
| **Claude Code** (`claude`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Bidirectional `stream-json` + `~/.claude/projects` JSONL reader, paged O(1) prompt jump, `low`–`max` effort, mid-turn `turn/steer` with attachments/model switch, `Edit`/`Write` diff cards, `can_use_tool` & `AskUserQuestion`, OAuth 5h/7d quota, live `cc-sub:` transcripts, and realtime `modex cli` (`--native` Ink TUI). |
| **OpenCode** (`2.4+`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Streaming, O(1) prompt jump, `variants` reasoning overrides during steer, native `Permission.Ruleset` profiles, primary agent switcher, `oc-sub:` monitoring, desktop `serve --service` sync, and `modex cli`. |
| **Antigravity** (`agy`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Model/thinking/mode + Orchestrator Planner/Executor pickers, multi-steer follow-ups, native multimodal audio/video/PDF/image attachments, inline diff approvals & auto-review triggers, native `session/fork` (with per-turn fork) & `session/close`, `agy usage --json` + `turnUsage`, `agy-sub:` transcripts, `modex cli`, and transcript sync. |

<sub>Integration percentages measure Modex's 15-capability runtime contract; see [agent support](docs/agents.md) for the complete breakdown.</sub>

## Zero-Trust BYO Host & Cloud Relay

Modex is 100% free and open-source under GNU AGPLv3 with no paid tiers or paywalls:

- **Full Capabilities on Your Hardware:** All four agent runtimes, Vibe Code Studio, Checkpoints, and the local Multi-Agent Orchestrator run on your own computer or self-managed VPS without feature gates or subscription plans.
- **Direct SSH, Free Community Relay, or Self-Hosted Relay:** Connect directly over LAN/Tailscale SSH, use the zero-setup Free Community Relay (`https://relay.modex.io.vn`, best-effort with GitHub OAuth + native FCM push pre-configured), or switch **Server URL** in Android to your own self-hosted [Modex Cloud Relay](docs/modex-cloud-relay.md) instance.
- **No Managed Cloud Execution:** Modex intentionally does not offer hosted execution VMs or store third-party provider OAuth credentials in the cloud—your accounts stay strictly under your control.

## Documentation

- [Architecture](docs/architecture.md) · [Agent support](docs/agents.md) · [Cloud Relay](docs/modex-cloud-relay.md)
- [Current status](docs/status.md) · [Roadmap](docs/roadmap.md) · [All documentation](docs/README.md)
- [Installation](docs/install.md) · [Design notes](docs/design.md) · [Release process](docs/releasing.md) · [Changelog](CHANGELOG.md)

## License, security & contributing

- **License:** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)
- **Security:** Review our Zero-Trust architecture and vulnerability disclosure channel in [SECURITY.md](SECURITY.md)
- **Contributing:** Build/test commands and PR conventions are documented in [CONTRIBUTING.md](CONTRIBUTING.md)
