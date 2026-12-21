# Roadmap

[English](roadmap.md) · [Tiếng Việt](vi/roadmap.md)

The near-term work is to improve the Android and host preview, close runtime-specific gaps, and make supported behavior clearer. The exact sequence can change as development continues; consult [current status](status.md) for shipped scope.

## Product pillars & architectural seams

In addition to ongoing cross-client refinement, Modex's unified architecture connects six shipped product pillars:

- **Cross-Device Agent Wrapper — TUI, Scriptable CLI & Tauri v2 Desktop (shipped in `v0.1.0-dev.101`, expanded in `v0.1.0-dev.103`):**
  - *Cross-device core & TUI/Desktop cockpit:* additive `Hub:true` Multi-Client Event Hub + realtime `threads/updated` broadcast across Android/TUI/Desktop, cross-platform persistent PTY broker (`internal/ptybroker` + `modex term`), standalone `worktrees/*` & `workers/*` orchestration RPCs, pure-Go Horizon Surface Bubble Tea TUI & scriptable `--json` CLI (`modex`, with glass overlays, `/files`/`/view`/`/edit` with `$EDITOR` & clickable OSC 8 links, `/resume`, focus resync & history backfill, `/checkpoints`, `Ctrl+F` search, `Ctrl+G`/`/prompts` jump, `/sessions` rename/delete, `/hosts` multi-host SSH/Relay switcher + `--host` + `/workspace`, synced `/snip` prompt snippets, 19 themes + 9 accents, and OS/OSC notifications), plus cross-OS Tauri v2 `modex-desktop` installers (`.deb`/`.rpm`/`.tar.gz`, `.dmg`, NSIS `-setup.exe`) backed by hidden `modex __desktop-bridge` with Android 3-column layout, docked right-side file viewer pane, IME-smooth composer, 45 `ChatGlyph` icons, full Settings modal & customizable keybindings, unified `~/.config/modex/` (`config.json`, `tui.json`, `desktop.json`, `snippets.json`), synced `/snip` Composer autocomplete/multiline expansion, Multi-Host Direct SSH/Cloud Relay switching, Live Preview Studio, First-Class Orchestrator pipelines, smooth adaptive streaming, and modularized Go/Android/Desktop internals.
- **Wave 3 Persistent Engine / Gateway Separation (shipped in `v0.1.0-dev.101`):** decoupled `--engine` daemon (`internal/engineipc`) owning agent processes and native CLI sockets from the hot-swappable Gateway, enabling mid-turn `modex service reload --gateway` upgrades without interrupting active turns or native TUI leases.
- **Pluggable multi-agent runtimes (Codex, OpenCode, Antigravity, and Claude Code shipped at 100% parity):** runtime integrations isolated behind Go `internal/runtime.Adapter` with capability-driven Android, TUI, and Desktop controls.
- **Vibe Code Studio & visual+voice feedback (shipped in `v0.1.0-dev.71`, expanded across Android `v0.1.0-dev.73` and Desktop `v0.1.0-dev.101`):** modular `CHAT` + `PREVIEW` workspace panes, host loopback dev-server discovery and `preview.Registry` (`preview/list`, `preview/register`, `preview/unregister`), zero-friction Auto-Open live app card & clickable chat `localhost` links, encrypted SSH local port forwarding (`direct-tcpip` over Direct SSH and Cloud Relay), sandboxed loopback preview (`Mobile` / `1280px Desktop`, Route bar, zero-bridge Tap-to-Inspect component/`file:line`, redacted Network `4xx`/`5xx` + Console error capture), and structured multimodal `InputPart` prompts supporting circle-to-annotate regions, inspected elements, issues, and voice comments.
- **Agent-neutral Checkpoint / Undo (shipped in `v0.1.0-dev.61` preview):** isolated shadow Git workspace snapshots attached to `internal/execution.TurnHooks` (`checkpoint.GitStore`), with dry-run diff preview, safety backups, and one-tap Undo across Codex, Antigravity, OpenCode, and Claude Code.
- **Modex Orchestrator (BYO Hosts):** first-class `conv_*` / `orch:<runId>` workflows owning `1..N` cross-provider `ExecutionBinding` runs for planner, implementer, reviewer, and deployer workflows on the user's own execution hosts across Android, Desktop, and CLI/TUI.

## Cloud Relay & Self-Hosting Direction

Modex stays 100% free and open-source under GNU AGPLv3 with no commercial subscription tiers, paywalls, or managed execution VMs:

- **Direct SSH:** Works standalone with zero relay infrastructure required over LAN, Tailscale, or direct SSH reachability.
- **Zero-Trust Cloud Relay (Multi-POP & FCM HTTP v1):** End-to-end encrypted relay forwarding opaque SSH bytes across user-owned computers, supporting lowest-latency POP selection, multi-host linking, and metadata-only interactive push notifications without storing third-party provider credentials.
- **Community Relay Hardening & Self-Host Tooling:** Improve public community-relay abuse protections (OAuth gating and owner/host caps) alongside clearer single-command self-hosting guides.

The current local/SSH product remains useful without Modex Cloud; foreground SSH use does not depend on FCM. See the [design overview](design.md) for the current product direction.
