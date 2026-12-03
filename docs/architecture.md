# Architecture

[English](architecture.md) · [Tiếng Việt](vi/architecture.md)

Modex uses a native Android client to control agent runtimes on a user's own host over SSH.

```mermaid
flowchart LR
  A["Native Android app (WorkspaceShell)"] -->|SSH / Cloud Relay| B["modex-host supervisor & journal"]
  B --> C["Runtime Registry & Execution Coordinator"]
  C --> D["Conversation Store (conv_*) & Future Seams (Checkpoint / Preview / InputPart)"]
  C --> E["Pluggable Runtime Adapters (Codex / OpenCode / Antigravity / future)"]
  E --> F["Host Agent Runtimes & Providers"]
```

## Components

- **Android client (`WorkspaceShell`):** Jetpack Compose UI driven by runtime capability flags (`BackendCapabilities` + `agents/list` + additive `ready["runtimes"]`), unified `ThreadExecution` phase tracking (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), and modular workspace panes ready for future Live Preview and Orchestrator views.
- **SSH & Cloud Relay transport:** authenticated transport carrying framed JSON-RPC commands, streaming events, and metadata-only push notifications between Android and `modex-host`.
- **Host supervisor and journal:** keeps the runtime bridge available across phone disconnects and replays bounded events on reconnect.
- **Runtime Registry, Execution Coordinator & Conversation Store:** routes commands across pluggable `internal/runtime.Adapter` implementations, enforces unified active-turn / subagent-wait / timer / interrupt / steer semantics via `internal/execution.Coordinator`, and assigns agent-neutral `conv_*` conversation identities (`internal/conversation.Store`) with a zero-loss legacy alias bridge (`oc:*`, `agy:*`, Codex UUIDs).
- **Future product seams:** structured multimodal `InputPart` lowering (`text`, files, visual `annotation` bounds, `voice_note`), host `checkpoint.Store` turn-lifecycle hooks, and loopback-validated `preview.Registry`.
- **Provider:** each agent runtime uses the host user's existing provider configuration and credentials.

Agent execution and provider credentials stay on the host. SSH protects transport; Modex does not provide end-to-end encryption beyond SSH. Android stores its connection state locally; see the [installation guide](install.md) and [mobile development notes](mobile-development.md) for operational details.

## Host platforms

Native host operations are supported on Linux and macOS. Windows host use currently runs inside WSL2; native Windows host service and CLI takeover are not supported. The Android app can connect to a reachable SSH host.
