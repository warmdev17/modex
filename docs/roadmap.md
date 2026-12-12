# Roadmap

[English](roadmap.md) · [Tiếng Việt](vi/roadmap.md)

The near-term work is to improve the Android and host preview, close runtime-specific gaps, and make supported behavior clearer. The exact sequence can change as development continues; consult [current status](status.md) for shipped scope.

## Product pillars & architectural seams

In addition to closing runtime gaps, Modex's unified architecture prepares four future product pillars:

- **Pluggable multi-agent runtimes (Codex, OpenCode, Antigravity, and Claude Code shipped):** adding runtimes via self-contained Go `internal/runtime.Adapter` implementations with capability-driven Android controls.
- **Vibe Code Studio & visual+voice feedback (shipped in `v0.1.0-dev.71`, expanded in `v0.1.0-dev.73`):** modular Android `WorkspaceShell` (`CHAT` + `PREVIEW` panes), host loopback dev-server discovery and `preview.Registry` (`preview/list`, `preview/register`, `preview/unregister`), zero-friction Auto-Open live app card & clickable chat `localhost` links, encrypted SSH local port forwarding (`direct-tcpip` over Direct SSH and Cloud Relay), sandboxed loopback `WebView` (`Mobile` / `1280px Desktop`, Route bar, zero-bridge Tap-to-Inspect component/`file:line`, redacted Network `4xx`/`5xx` + Console error capture), and structured multimodal `InputPart` prompts supporting circle-to-annotate regions, inspected elements, issues, and voice comments.
- **Agent-neutral Checkpoint / Undo (shipped in `v0.1.0-dev.61` preview):** isolated shadow Git workspace snapshots attached to `internal/execution.TurnHooks` (`checkpoint.GitStore`), with dry-run diff preview, safety backups, and one-tap Undo across Codex, Antigravity, OpenCode, and Claude Code.
- **Modex Orchestrator (BYO Hosts):** provider-neutral `conv_*` conversations owning `1..N` cross-provider `ExecutionBinding` runs for planner, implementer, reviewer, and deployer workflows on the user's own execution hosts.

## Future direction

These are not available features or final commercial commitments:

| Direction | Intended boundary |
| --- | --- |
| **Basic** | A Zero-Trust relay to one user-owned computer without manual VPN or router port forwarding, one active agent, local Multi-Agent Orchestrator, limited phone uploads, and basic push notifications. The user's machine remains the execution host and the user brings their own agent accounts. |
| **Plus** | The same Zero-Trust BYO Host execution model (personal computer or user-owned VPS — Modex never runs managed execution hosts or handles provider credentials), supporting multiple connected hosts, lowest-latency multi-POP Cloud Relay, up to five active agents, larger upload limits, and interactive push notifications. |

The current local/SSH product remains useful without Modex Cloud. Both Basic and Plus are strictly Zero-Trust BYO Host relay tiers (no Modex-managed execution machines). Push notifications are part of this cloud relay direction; the current preview does not depend on FCM for ordinary foreground SSH use.

Pricing, billing, quotas, provider-account handling, and commercial terms have not been decided. See the [design overview](design.md) for the current product direction.
