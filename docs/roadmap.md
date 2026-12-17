# Roadmap

[English](roadmap.md) · [Tiếng Việt](vi/roadmap.md)

The near-term work is to improve the Android and host preview, close runtime-specific gaps, and make supported behavior clearer. The exact sequence can change as development continues; consult [current status](status.md) for shipped scope.

## Product pillars & architectural seams

In addition to closing runtime gaps, Modex's unified architecture prepares four future product pillars:

- **Cross-Device Agent Wrapper — TUI, Scriptable CLI & Tauri v2 Desktop (`main` source, ahead of next release):**
  - *Landed on `main`:* additive `Hub:true` Multi-Client Event Hub + realtime `threads/updated` broadcast across Android/TUI/Desktop, cross-platform persistent PTY broker (`internal/ptybroker` + `modex term`), standalone `worktrees/*` & `workers/*` orchestration RPCs, borderless Bubble Tea TUI & scriptable `--json` CLI (`modex`), plus `modex ui` Local Cockpit Web UI & `modex-desktop` Tauri v2 shell (`desktop/`) with full Android session/operational parity, cascading SVG model/effort pickers, `Vibe`/`Tech` collapsible step cards, AGY-style Markdown, and shimmer skeleton loaders.
  - *Next (`m3.2`):* Multi-host Direct SSH / Cloud Relay profile management in Desktop, Android-parity Live Preview Studio inside `modex-desktop` / `modex ui`, and cross-OS Tauri v2 release bundles (`.AppImage`/`.deb`, `.dmg`, MSI/NSIS).
- **Pluggable multi-agent runtimes (Codex, OpenCode, Antigravity, and Claude Code shipped):** adding runtimes via self-contained Go `internal/runtime.Adapter` implementations with capability-driven Android, TUI, and Desktop controls.
- **Vibe Code Studio & visual+voice feedback (shipped in `v0.1.0-dev.71`, expanded in `v0.1.0-dev.73`):** modular Android `WorkspaceShell` (`CHAT` + `PREVIEW` panes), host loopback dev-server discovery and `preview.Registry` (`preview/list`, `preview/register`, `preview/unregister`), zero-friction Auto-Open live app card & clickable chat `localhost` links, encrypted SSH local port forwarding (`direct-tcpip` over Direct SSH and Cloud Relay), sandboxed loopback `WebView` (`Mobile` / `1280px Desktop`, Route bar, zero-bridge Tap-to-Inspect component/`file:line`, redacted Network `4xx`/`5xx` + Console error capture), and structured multimodal `InputPart` prompts supporting circle-to-annotate regions, inspected elements, issues, and voice comments.
- **Agent-neutral Checkpoint / Undo (shipped in `v0.1.0-dev.61` preview):** isolated shadow Git workspace snapshots attached to `internal/execution.TurnHooks` (`checkpoint.GitStore`), with dry-run diff preview, safety backups, and one-tap Undo across Codex, Antigravity, OpenCode, and Claude Code.
- **Modex Orchestrator (BYO Hosts):** provider-neutral `conv_*` conversations owning `1..N` cross-provider `ExecutionBinding` runs for planner, implementer, reviewer, and deployer workflows on the user's own execution hosts.

## Cloud Relay & Self-Hosting Direction

Modex stays 100% free and open-source under GNU AGPLv3 with no commercial subscription tiers, paywalls, or managed execution VMs:

- **Direct SSH:** Works standalone with zero relay infrastructure required over LAN, Tailscale, or direct SSH reachability.
- **Zero-Trust Cloud Relay (Multi-POP & FCM HTTP v1):** End-to-end encrypted relay forwarding opaque SSH bytes across user-owned computers, supporting lowest-latency POP selection, multi-host linking, and metadata-only interactive push notifications without storing third-party provider credentials.
- **Community Relay Hardening & Self-Host Tooling:** Improve public community-relay abuse protections (OAuth gating and owner/host caps) alongside clearer single-command self-hosting guides.

The current local/SSH product remains useful without Modex Cloud; foreground SSH use does not depend on FCM. See the [design overview](design.md) for the current product direction.
