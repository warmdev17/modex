# Architecture

[English](architecture.md) · [Tiếng Việt](vi/architecture.md)

Modex pairs one headless Zero-Trust host supervisor (`modex-host`) with synchronized clients across Android (`WorkspaceShell`), terminal (`modex` TUI & scriptable `--json` CLI), and Desktop (`modex ui` Web UI & `modex-desktop` Tauri v2 app).

```mermaid
flowchart LR
  A1["Native Android app (WorkspaceShell: CHAT · ORCHESTRATOR · PREVIEW)"] -->|"SSH / Self-hosted Cloud Relay + direct-tcpip"| B["modex-host (Gateway + Persistent --engine · Multi-Client Supervisor & Journal)"]
  A2["Modex Desktop & Web UI (desktop/ · internal/webui · internal/remotehub)"] -->|"Loopback HTTP/WS Bridge -> Multi-Client Hub"| B
  A3["Modex TUI & JSON CLI (internal/tui · internal/cli)"] -->|"Local Hub Socket -> Multi-Client Hub"| B
  B --> C["Runtime Registry, Execution Coordinator, PTY Broker (internal/ptybroker), Engine IPC (internal/engineipc) & Orchestrator"]
  C --> D["Conversation Store (conv_*), Checkpoints, Preview Registry & InputPart"]
  C --> E["Pluggable Runtime Adapters (Codex / OpenCode / Antigravity / Claude Code)"]
  E --> F["Host Agent Runtimes, Loopback Dev Servers & Providers"]
```

## Components

- **Android client (`WorkspaceShell`):** Jetpack Compose UI driven by runtime capability flags (`BackendCapabilities` + `agents/list` + additive `ready["runtimes"]`), unified `ThreadExecution` phase tracking (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), modular `CHAT`, `ORCHESTRATOR`, and live `PREVIEW` (**Vibe Code Studio**) panes with zero-friction Auto-Open & chat `localhost` interception, a loopback-locked zero-bridge sandboxed `WebView` (Route bar, Tap-to-Inspect, redacted Network/Console error capture), and Circle-to-Annotate + Voice overlay.
- **Modex Horizon Surface TUI & Scriptable CLI (`internal/tui`, `internal/cli`, `internal/clientconfig`, `internal/theme`, `internal/notify`, `internal/hubclient`, `cmd/modex`):** Horizon Surface Bubble Tea TUI launched by bare `modex` with 0ms local stale-while-revalidate agent cache (`tui-agents-cache.json`), transparent glass overlays, shrink-to-fit top-right toasts, Horizon Light Beam indicator, Calm `Vibe`/`Tech`, `/resume`, focus resync & tool-page history backfill, `/checkpoints`, `Ctrl+F` search, `Ctrl+G`/`/prompts` jump, `/sessions` rename/delete, `/hosts` multi-host SSH/Relay switcher (`--host`, `/workspace`, remote SFTP `/attach`), synced `/snip` prompt snippets (`~/.config/modex/snippets.json`), 19 themes + 9 accents + OS/OSC notifications (`~/.config/modex/{config,tui}.json`), smooth adaptive streaming pacer, First-Class Orchestrator views (`orch:<runId>`), `--native` passthrough, and scriptable `--json` / tabular automation (`sessions`, `worktrees`, `workers`, `term`, `agents`, `events`) over the multi-client Hub.
- **Local Cockpit Web UI & Cross-OS Tauri v2 Desktop (`internal/webui`, `internal/remotehub`, `internal/preview`, `internal/clientconfig`, `internal/notify`, `desktop/`, `desktop/src-tauri`):** Self-contained embedded Web UI (`-tags embed_webui` in `modex ui`) over a loopback HTTP/WS bridge (Origin/Host checks, CSPRNG first-frame auth, `O_NOFOLLOW` attachment confinement, isolated Live Preview loopback proxy `internal/webui/preview.go`, auth-guarded `/api/snippets` REST CRUD) paired with a modular React/TypeScript SPA (`desktop/src/state/`, `desktop/src/components/settings/`) matching [DESIGN.md](../DESIGN.md) (Android 3-column toggleable layout, 45 `ChatGlyph` icons, full Settings modal & customizable keybindings, unified `~/.config/modex/{config,desktop,snippets}.json`, 19 themes + 9 accents, OS + in-app notifications, synced `/snip` ranked autocomplete & multiline expansion, Multi-Host Direct SSH/Cloud Relay switching via `internal/remotehub`, Desktop Live Preview Studio with Tap-to-Inspect & Circle-to-Annotate, First-Class Orchestrator pipelines, smooth adaptive streaming, `Vibe`/`Tech` activity steps, cascading official-SVG model/effort pickers, shimmer skeletons, `@xterm/xterm` PTYs) wrapped in Tauri v2 (`dev.modex.desktop`, packaged for Linux `.deb`/`.rpm`/`.tar.gz`, macOS `.dmg`, and Windows NSIS `-setup.exe`).
- **Wave 3 Engine/Gateway Split, Multi-Client Hub, PTY Broker & Worktree/Worker APIs (`modex-host`, `internal/engineipc`, `internal/supervisor`, `internal/ptybroker`, `internal/worktree`, `internal/worker`):** Persistent `--engine` daemon (`internal/engineipc`) owning `codex.sock` and `engine/engine.json` decoupled from the hot-swappable Gateway (`modex service reload --gateway` keeps active turns and native CLI leases alive across upgrades), additive `Hub:true` event fan-out + realtime `threads/updated` broadcast preserving compatibility with Android `v0.1.0-dev.98+`, bounded event replay journal, cross-platform persistent PTYs (`creack/pty` + Win32 `ConPTY`), and isolated `worktrees/*` + `workers/*` orchestration over the shared runtime SPI.
- **SSH & Self-Hosted Cloud Relay transport (`cmd/modex-cloud`, `internal/cloud`, `internal/relayclient`):** Zero-Trust encrypted transport carrying framed JSON-RPC commands, streaming events, SFTP uploads, encrypted SSH local port forwarding (`direct-tcpip` for loopback dev-server previews), and metadata-only push notifications between Android and `modex-host`. Relay servers forward opaque SSH bytes under a Zero-Trust BYO Host model without ever storing third-party provider credentials or running managed agent VMs.
- **Host supervisor and journal:** keeps the runtime bridge available across disconnects and replays bounded events on reconnect. (Detailed in the Multi-Client Supervisor Hub bullet above.)
- **Runtime Registry, Execution Coordinator, Accounts & Multi-Agent Orchestrator:** routes commands across pluggable `internal/runtime.Adapter` implementations (including dynamic Antigravity catalog sync, legacy `settings.json` alias resolution, and `binaryEpoch`-fenced `agy` binary hot-reload in `internal/antigravity`), probes non-secret multi-provider CLI readiness & profile switching (`internal/accounts`), coordinates local 4-role cross-provider DAG runs with isolated worktrees and warm-thread reuse (`internal/orchestrator`), enforces unified active-turn / subagent-wait / timer / interrupt / steer semantics via `internal/execution.Coordinator`, and assigns agent-neutral `conv_*` conversation identities (`internal/conversation.Store`) with a zero-loss legacy alias bridge (`oc:*`, `agy:*`, `cc:*`, Codex UUIDs).
- **Checkpoints, Vibe Code Studio Preview & Multimodal Input:** isolated host `checkpoint.GitStore` turn-lifecycle hooks, non-blocking host loopback dev-server discovery and bounded `preview.Registry` (`preview/list`, `preview/register`, `preview/unregister` with internal/daemon port exclusions), and structured multimodal `InputPart` lowering (`text`, files, visual `annotation` bounds/URL/viewport, `voice_note`) across all runtimes.
- **Provider:** each agent runtime uses the host user's existing provider configuration and credentials.

Agent execution and provider credentials stay on the host. SSH protects transport; Modex does not provide end-to-end encryption beyond SSH. Android stores its connection state locally; see the [installation guide](install.md) and [mobile development notes](mobile-development.md) for operational details.

## Host platforms

Native host operations are supported on Linux, macOS, and Windows 10 (1803+) /
Windows 11 (`amd64`/`arm64`): Win32 protected owner-only NTFS DACLs and
`LockFileEx` locking, per-user Task Scheduler `\ModexHost` + Job Object
zero-downtime reload, `GetExtendedTcpTable` localhost preview discovery, Windows
OpenSSH, Cloud Relay, and native desktop `modex cli` hosting (WSL2 remains
optional). The Android app (`v0.1.0-dev.91+` for Windows hosts) can connect to
any reachable SSH or Cloud Relay host.
