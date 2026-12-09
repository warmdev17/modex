# Architecture

[English](architecture.md) · [Tiếng Việt](vi/architecture.md)

Modex uses a native Android client to control agent runtimes on a user's own host over SSH.

```mermaid
flowchart LR
  A["Native Android app (WorkspaceShell: CHAT + PREVIEW)"] -->|SSH / Cloud Relay + direct-tcpip| B["modex-host supervisor & journal"]
  B --> C["Runtime Registry & Execution Coordinator"]
  C --> D["Conversation Store (conv_*), Checkpoints, Preview Registry & InputPart"]
  C --> E["Pluggable Runtime Adapters (Codex / OpenCode / Antigravity / Claude Code)"]
  E --> F["Host Agent Runtimes, Loopback Dev Servers & Providers"]
```

## Components

- **Android client (`WorkspaceShell`):** Jetpack Compose UI driven by runtime capability flags (`BackendCapabilities` + `agents/list` + additive `ready["runtimes"]`), unified `ThreadExecution` phase tracking (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), modular `CHAT` and live `PREVIEW` (**Vibe Code Studio**) panes with zero-friction Auto-Open & chat `localhost` interception, a loopback-locked zero-bridge sandboxed `WebView` (Route bar, Tap-to-Inspect, redacted Network/Console error capture), Circle-to-Annotate + Voice overlay, and seams ready for future Orchestrator views.
- **SSH & Cloud Relay transport:** authenticated transport carrying framed JSON-RPC commands, streaming events, SFTP uploads, encrypted SSH local port forwarding (`direct-tcpip` for loopback dev-server previews), and metadata-only push notifications between Android and `modex-host`.
- **Host supervisor and journal:** keeps the runtime bridge available across phone disconnects and replays bounded events on reconnect.
- **Runtime Registry, Execution Coordinator & Conversation Store:** routes commands across pluggable `internal/runtime.Adapter` implementations, enforces unified active-turn / subagent-wait / timer / interrupt / steer semantics via `internal/execution.Coordinator`, and assigns agent-neutral `conv_*` conversation identities (`internal/conversation.Store`) with a zero-loss legacy alias bridge (`oc:*`, `agy:*`, `cc:*`, Codex UUIDs).
- **Checkpoints, Vibe Code Studio Preview & Multimodal Input:** isolated host `checkpoint.GitStore` turn-lifecycle hooks, non-blocking host loopback dev-server discovery and bounded `preview.Registry` (`preview/list`, `preview/register`, `preview/unregister` with internal/daemon port exclusions), and structured multimodal `InputPart` lowering (`text`, files, visual `annotation` bounds/URL/viewport, `voice_note`) across all runtimes.
- **Provider:** each agent runtime uses the host user's existing provider configuration and credentials.

Agent execution and provider credentials stay on the host. SSH protects transport; Modex does not provide end-to-end encryption beyond SSH. Android stores its connection state locally; see the [installation guide](install.md) and [mobile development notes](mobile-development.md) for operational details.

## Host platforms

Native host operations are supported on Linux and macOS. Windows host use currently runs inside WSL2; native Windows host service and CLI takeover are not supported. The Android app can connect to a reachable SSH host.
