# Roadmap

[English](roadmap.md) · [Tiếng Việt](vi/roadmap.md)

The near-term work is to improve the Android and host preview, close runtime-specific gaps, and make supported behavior clearer. The exact sequence can change as development continues; consult [current status](status.md) for shipped scope.

## Product pillars & architectural seams

In addition to closing runtime gaps, Modex's unified architecture prepares four future product pillars:

- **Pluggable multi-agent runtimes (Codex, OpenCode, Antigravity, and Claude Code shipped):** adding runtimes via self-contained Go `internal/runtime.Adapter` implementations with capability-driven Android controls.
- **Vibe Code Studio & visual+voice feedback (shipped in `v0.1.0-dev.71`, expanded in `v0.1.0-dev.73`):** modular Android `WorkspaceShell` (`CHAT` + `PREVIEW` panes), host loopback dev-server discovery and `preview.Registry` (`preview/list`, `preview/register`, `preview/unregister`), zero-friction Auto-Open live app card & clickable chat `localhost` links, encrypted SSH local port forwarding (`direct-tcpip` over Direct SSH and Cloud Relay), sandboxed loopback `WebView` (`Mobile` / `1280px Desktop`, Route bar, zero-bridge Tap-to-Inspect component/`file:line`, redacted Network `4xx`/`5xx` + Console error capture), and structured multimodal `InputPart` prompts supporting circle-to-annotate regions, inspected elements, issues, and voice comments.
- **Agent-neutral Checkpoint / Undo (shipped in `v0.1.0-dev.61` preview):** isolated shadow Git workspace snapshots attached to `internal/execution.TurnHooks` (`checkpoint.GitStore`), with dry-run diff preview, safety backups, and one-tap Undo across Codex, Antigravity, OpenCode, and Claude Code.
- **Modex Orchestrator (Pro):** provider-neutral `conv_*` conversations owning `1..N` cross-provider `ExecutionBinding` runs for lead, worker, reviewer, and deployer workflows.

## Future direction

These are not available features or final commercial commitments:

| Direction | Intended boundary |
| --- | --- |
| **Basic** | A relay to one user's own computer without manual VPN or router port forwarding, one active agent, limited phone uploads, and basic push notifications. The user's computer remains the execution host and the user brings the agent account. |
| **Plus** | The same user-owned execution model with up to three connected hosts, up to five independent active agents, larger upload limits, and richer notifications. It does not include automated cross-agent coordination. |
| **Pro** | A Modex-managed execution machine so the personal computer can be off, plus cross-provider agent orchestration for roles such as planning, implementation, review, and deployment. |

The current local/SSH product remains useful without Modex Cloud. Basic and Plus are relay concepts, not hosted agent execution. Pro is the managed-execution concept. Push notifications are part of this future cloud direction; the current preview does not depend on FCM for ordinary foreground SSH use.

Pricing, billing, quotas, provider-account handling, and commercial terms have not been decided. See the [design overview](design.md) for the current product direction.
