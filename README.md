<p align="center">
  <strong><a href="README.md">English</a></strong> · <a href="README.vi.md">Tiếng Việt</a> · <a href="https://modex.io.vn/">Showcase Site</a>
</p>

<p align="center"><strong>Modex</strong></p>
<h1 align="center">Your coding agents, across phone, terminal, and desktop.</h1>
<p align="center">A Zero-Trust cross-device cockpit for driving Codex, Claude Code, OpenCode, and Antigravity on your own machine from native Android, a borderless Bubble Tea TUI &amp; scriptable JSON CLI, or Tauri v2 Desktop / Web UI — all synced live over SSH or self-hosted Cloud Relay.</p>

<p align="center">
  <a href="https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.98"><img alt="Latest preview" src="https://img.shields.io/badge/preview-v0.1.0--dev.98-89b4fa?labelColor=1e1e2e"></a>
  <a href="LICENSE"><img alt="License: AGPL-3.0" src="https://img.shields.io/badge/License-AGPL--3.0-cba6f7?labelColor=1e1e2e"></a>
  <a href="https://github.com/warmdev17/modex/actions/workflows/verify.yml"><img alt="CI" src="https://github.com/warmdev17/modex/actions/workflows/verify.yml/badge.svg"></a>
  <a href="#runtime-support"><img alt="Codex 100%" src="https://img.shields.io/badge/Codex-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="Claude Code 100%" src="https://img.shields.io/badge/Claude%20Code-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="OpenCode 100%" src="https://img.shields.io/badge/OpenCode-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="Antigravity 100%" src="https://img.shields.io/badge/Antigravity-100%25-a6e3a1?labelColor=1e1e2e"></a>
</p>

> **Development preview (`AGPL-3.0`).** Modex is under rapid active development and ships as versioned `0.1.0-dev.*` preview builds.

## Showcase

| Auto-Open & Chat Link | Mobile Tap-to-Inspect | Circle-to-Annotate + Errors | Multi-Agent Orchestrator |
| :---: | :---: | :---: | :---: |
| <img src="site/assets/screens/preview_chat_card.png" width="185" alt="Auto-Open live dev server card in Modex Chat"> | <img src="site/assets/screens/preview_inspect_mobile.png" width="185" alt="Vibe Code Studio Tap-to-Inspect highlighting a React component on Mobile"> | <img src="site/assets/screens/preview_annotate.png" width="185" alt="Circle-to-Annotate visual feedback with captured Console and Network 5xx errors"> | <img src="site/assets/screens/orchestrator_timeline.png" width="185" alt="Cross-provider Multi-Agent Orchestrator timeline step cards"> |

## Why Modex

Instead of squinting at raw terminal panes on a tiny screen—or losing context when switching between phone, laptop terminal, and desktop—Modex gives you one Zero-Trust Catppuccin Mocha cockpit ([DESIGN.md](DESIGN.md)) across Jetpack Compose Android, a borderless Bubble Tea TUI &amp; scriptable CLI (`modex`), and a React/Tauri v2 Desktop &amp; Web UI (`modex-desktop` / `modex ui`), all backed by a single headless Go supervisor on Linux, macOS, or native Windows 10/11 (WSL2 optional):

- **Zero-Trust BYO Host:** Provider OAuth logins, CLI binaries, API keys, and source trees stay strictly on your own computer. Even when using [Modex Cloud Relay](docs/modex-cloud-relay.md), SSH end-to-end encryption runs between Android and `modex-host`—relay nodes forward opaque bytes only and Modex never hosts managed agent VMs.
- **Cross-Device TUI, Scriptable CLI &amp; Desktop Cockpit (`main`):** Drive the same live sessions from Android, your terminal (`modex` borderless Bubble Tea TUI + `--json` automation via `sessions`, `worktrees`, `workers`, `term`, `events`), or browser/native desktop (`modex ui` / `modex-desktop`) with realtime `threads/updated` sync, multi-account/Orchestrator/Git/Checkpoint parity, cascading SVG model/effort pickers, `Vibe`/`Tech` collapsible tool steps, shimmer skeletons, and integrated `@xterm/xterm` host PTYs.
- **Vibe Code Studio:** Automatically discovers workspace localhost dev servers, surfaces a 1-tap `Open` card, opens `localhost` links in an SSH `direct-tcpip` loopback WebView (`Mobile` and true `1280px` `Desktop` viewports), resolves component `file:line` via zero-bridge **Tap-to-Inspect**, captures redacted Network `4xx`/`5xx` + Console errors, and sends **Circle-to-Annotate** + voice feedback straight back to the agent.
- **Multi-Agent Orchestrator:** Runs local 4-role cross-provider workflows (`Planner`, `Implementer`, `Reviewer`, `Deployer`) across Codex, Claude Code, OpenCode, and Antigravity with isolated Git worktrees, role-scoped warm thread reuse, tree delta diffs, soft token budgets, goal-first checkpoints, follow-up turns (`Direct` / `Re-plan`), and live Studio preview integration.
- **Resilient Mobile Transport &amp; UX:** Direct SSH (`LAN` / `Tailscale`), self-hosted WSS Multi-POP Cloud Relay (`Auto` 800ms LAN-first fallback), `<50ms` `MODEX_CLIENT_ID` reconnection handover across 5G/Wi-Fi drops, metadata-only FCM HTTP v1 push notifications with **OS Direct Reply**, **19 Dark/Light themes &amp; 9 custom accents**, **Vibe Code vs. Technical** onboarding presets, full-width symmetric **Right Session Drawer** (`120Hz` swipe gestures), shadow-Git **Checkpoints &amp; Undo**, smart on-device media compression, and 18+ language `O(N)` syntax highlighting.

## Download

Download the latest signed Android APK (`dev.modex`, Android 8.0 / API 26+) and prebuilt host binaries (`modex`, `modex-host`, `modex-cloud`) from the [v0.1.0-dev.98 GitHub pre-release](https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.98), or browse the [interactive showcase page](https://modex.io.vn/).

> **Note on `main` vs. pre-release binaries:** The `v0.1.0-dev.98` pre-release ships the signed Android APK plus host CLI/service binaries. The unified Bubble Tea TUI overhaul, scriptable `--json` orchestration CLI (`sessions`, `worktrees`, `workers`, `term`, `events`), `modex ui` Web cockpit, and `modex-desktop` Tauri v2 app are currently on `main` (build from source ahead of the next release; see [Installation](docs/install.md)).

## Quick start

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

Prefer building the latest `main` cockpit from source (Go `1.23+`, plus Node/`pnpm` and Rust for the Web UI &amp; `modex-desktop`)? Run `./scripts/build.sh` (POSIX) or `scripts\build.ps1` (Windows), see [Installation](docs/install.md) for Web UI / Tauri build steps, and use `modex service reload` for zero-downtime upgrades after active turns drain cleanly.

Launch the cross-device interfaces on your host (`main` source):

```sh
modex                          # Borderless Bubble Tea TUI (interactive terminal)
modex ui                       # Local Web Cockpit in your browser (or launch modex-desktop)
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
  A1["Android App (CHAT · ORCHESTRATOR · STUDIO)"] -->|"Direct SSH or E2E Cloud Relay (WSS + direct-tcpip)"| B["modex-host (Multi-Client Event Hub · PTY Broker · Worktrees/Workers · Orchestrator · Checkpoints · Preview Tunnel)"]
  A2["Modex Desktop & Web UI (modex-desktop · modex ui)"] -->|"Loopback HTTP/WS Bridge -> Multi-Client Hub"| B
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

## Similar projects

Comparison below reflects publicly documented capabilities as of **2026-12-17** across adjacent remote coding-agent projects:

| Project | Highlights | Approach vs Modex |
| --- | --- | --- |
| [Orca](https://orca.dev) | Open-source (MIT) multi-worktree Desktop ADE with **Orca Mobile** companion (iOS/Android), QR E2E pairing, idle push alerts, and remote VM boxes. | Orca Mobile mirrors raw terminal/PTY output with soft modifier keys (`Ctrl`/`Alt`/`Ctrl-C`); Modex pairs phone-native Jetpack Compose UX (with Vibe Code Studio visual annotation) alongside a borderless Bubble Tea TUI, scriptable `--json` CLI, Tauri v2 Desktop / Web UI, and self-hosted Multi-POP Cloud Relay. |
| [T3 Code](https://github.com/pingdotgg/t3code) | Desktop, web, and mobile control plane with worktrees, Git review, remote access, and cross-agent delegation. | Broader multi-surface IDE hub with documented telemetry opt-out controls; Modex stays mobile-first over SSH without managed account lock-in. |
| [Happy](https://github.com/slopus/happy) | Mobile/web/desktop clients, encrypted relay, push notifications, and multiplayer sessions. | Shared focus on encrypted relay mobile clients; Modex adds live loopback dev-server tunneling & Tap-to-Inspect UI annotations. |
| [Sesori](https://github.com/sesori-ai/sesori_apps_monorepo) | iOS/Android remote control, encrypted relay, diffs, worktrees, subagents, and managed runtime installs. | Supports wider agent list with managed installs; Modex keeps runtime credentials/installs local on user-owned hosts. |
| [OpenCode Mobile](https://github.com/alvarolorentedev/opencode-mobile) | Purpose-built iOS/Android companion connecting directly to self-hosted OpenCode servers. | OpenCode-only; Modex abstracts 4 runtimes + cross-provider Orchestrator behind one journaled SSH supervisor. |
| [AndCode](https://github.com/yuga-hashimoto/and-code) | Runs coding agents directly on Android via PRoot without requiring a remote PC, plus remote OpenCode. | On-device PRoot focus; Modex delegates heavy compilation, browsers, and worktrees to your workstation or server. |
| [MobileFlow](https://github.com/cwx2/mobile-flow) | Phone client + desktop agent with terminal, Git, local preview, and relay tunnel options. | ACP + terminal orientation; Modex adds Deep 4-runtime native adapters, shadow-Git Undo, and cross-agent DAG orchestration. |

## Documentation

- [Architecture](docs/architecture.md) · [Agent support](docs/agents.md) · [Cloud Relay](docs/modex-cloud-relay.md)
- [Current status](docs/status.md) · [Roadmap](docs/roadmap.md) · [All documentation](docs/README.md)
- [Installation](docs/install.md) · [Design notes](docs/design.md) · [Release process](docs/releasing.md)

## License, security & contributing

- **License:** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)
- **Security:** Review our Zero-Trust architecture and vulnerability disclosure channel in [SECURITY.md](SECURITY.md)
- **Contributing:** Build/test commands and PR conventions are documented in [CONTRIBUTING.md](CONTRIBUTING.md)
