# Current status

[English](status.md) · [Tiếng Việt](vi/status.md)

Modex `v0.1.0-dev.51` is a development preview, not production-ready software. The Android package is `dev.modex` and supports Android 8.0 (API 26) or later.

| Area | Current state |
| --- | --- |
| Android client | Native Jetpack Compose app (Catppuccin Mocha) distributed as a development pre-release APK. |
| Host | Linux and macOS native operations; Windows host use through WSL2. |
| Transport | Direct SSH or self-hosted Modex Cloud Relay (WSS tunnel) to a host supervisor and bounded event journal. |
| Agents | Codex (`100%`, 15/15), Antigravity (`90%`, 13.5/15), and OpenCode (`53%`, 8/15) across Modex's tracked preview capabilities. |
| Credentials | Provider credentials and agent execution remain on the host. |
| Pro cloud & orchestration | Future direction only; managed Pro hosts and cross-agent orchestration are unavailable in this preview. |
| License | No project license has been chosen. |

See the [install guide](install.md) for current download and platform instructions and the [agent support matrix](agents.md) for capability limits. Do not treat development builds as a production signing or support channel.

## Already working in the preview

- Native Android chat over direct SSH or self-hosted Cloud Relay with reconnectable host journals, draft retention on unexpected disconnect, and stale zombie-attach preemption.
- Codex conversations, streaming, history, live steering, attachments, approvals/questions, plan controls, permission profiles, context/quota monitoring, structured Goals, and read-only subagent activity.
- Antigravity conversations with New chat model/effort/execution mode selection, streaming, reasoning, live steering and attachments (`<= 20 MiB`), one-time permissions and native forms, context/quota/plan tier, live subagent transcripts (`agy-sub:`), native commands, and external transcript sync.
- OpenCode conversations with streaming, paged history, model and reasoning effort (`variants`) selection, live steering, attachments, projects, approvals/forms, session lifecycle (`rename`, `archive`, `fork`, `delete`), and `modex cli` handoff.

## Current focus

- Harden OpenCode and Antigravity behavior against their native CLIs and close the highest-value parity gaps.
- Improve setup, recovery messages, physical-device UX, accessibility, and release verification.
- Keep the runtime capability model agent-neutral so a host connection does not lock every chat to one agent.

## Preparing next

- More reliable background completion and action-required notifications.
- Broader host installation and lifecycle support, including a native Windows host path when its private-state protections are ready.
- The relay and managed-execution foundations described in the [roadmap](roadmap.md); they are not part of the current preview.
