# Current status

[English](status.md) · [Tiếng Việt](vi/status.md)

Modex `v0.1.0-dev.73` is a development preview, not production-ready software. The Android package is `dev.modex` and supports Android 8.0 (API 26) or later.

| Area | Current state |
| --- | --- |
| Android client | Native Jetpack Compose app (Catppuccin Mocha design system in [DESIGN.md](../DESIGN.md), `WorkspaceShell` with `CHAT` and live `PREVIEW` panes, 120Hz swipe sidebar, live Markdown & syntax highlighting) distributed as a development pre-release APK. |
| Host | Linux and macOS native operations; Windows host use through WSL2. |
| Transport | Direct SSH or self-hosted Modex Cloud Relay (WSS tunnel with FCM HTTP v1 push notifications, SSH loopback port forwarding `direct-tcpip`, and resilient ping/pong framing) to a host supervisor and bounded event journal. |
| Agents | Codex (`100%`, 15/15), Claude Code (`100%`, 15/15), OpenCode (`100%`, 15/15), and Antigravity (`97%`, 14.5/15) across Modex's tracked preview capabilities, routed through pluggable `internal/runtime.Adapter` and `internal/execution.Coordinator`, with agent-neutral **Projects**, **Checkpoints & Undo**, **Vibe Code Studio**, **Structured Goals**, O(1) **Prompt Jump**, and live/idle status refresh. |
| Credentials | Provider credentials and agent execution remain on the host. |
| Pro cloud & orchestration | Architectural seams (`conv_*` conversation store, `preview.Registry`, multimodal `InputPart`) are wired and **Vibe Code Studio** live preview + annotation ships in this preview; managed Pro hosts and cross-agent orchestration remain unavailable. |
| License | No project license has been chosen. |

See the [install guide](install.md) for current download and platform instructions and the [agent support matrix](agents.md) for capability limits. Do not treat development builds as a production signing or support channel.

## Already working in the preview

- Native Android chat over direct SSH or self-hosted Cloud Relay (with FCM HTTP v1 push notifications) using reconnectable host journals, RFC 6455 control-frame-safe relay framing, non-blocking session switching, draft retention on unexpected disconnect, same-client `<50ms` handover (`MODEX_CLIENT_ID`), Android `NetworkCallback` handoff detection, and active Relay/SSH liveness probing with 58s resilient backoff.
- **Vibe Code Studio (Live Preview, Tap-to-Inspect & Circle-to-Annotate):** host loopback dev-server discovery and bounded registry (`preview/list`, `preview/register`, `preview/unregister` with daemon/ephemeral/HTTP filtering), zero-friction **Auto-Open** live app card (`Live app · [Open]`) after turn completion, clickable `localhost` links in chat Markdown, 1-tap **Ask agent to start app**, encrypted SSH local port forwarding (`direct-tcpip` over both Direct SSH and Cloud Relay), hardened loopback-only Android `WebView` (`Mobile` / true `1280px` `Desktop` viewport, collapsible Route bar with Back/Forward, post-edit `Code updated · Reload` cue, zero-bridge **Tap-to-Inspect** component/`file:line` & selector overlay, and unified Console + redacted Network `4xx`/`5xx` error capture), and **Circle-to-Annotate + Voice feedback** sending structured `InputPart` (`annotation` + optional `voice_note`) to any active runtime (Codex, Claude Code, Antigravity, or OpenCode).
- Polished mobile chat UX: unified Catppuccin Mocha design system with flat press feedback, 120Hz interactive sidebar swipe gestures, default-collapsed persisted project groups, Markdown-rendered user prompts & live inline composer Markdown + single-pass `O(N)` syntax highlighting across 18+ languages, multi-photo Photo Picker & clipboard image paste over shared-channel batch SFTP uploads, **O(1) previous-prompt jump** on long Antigravity/OpenCode/Claude Code turns (with 0-RPC instant return to live streaming), persistent turn working timers across host restarts, and automatic foreground/reset-window quota refresh.
- Agent-neutral **Modex Projects & Quick Create** across unified and standalone OpenCode hosts: private host `projects.json` registry merged with read-only Codex/OpenCode/Claude Code discovery, thumb-zone `(+)` creation menu, phone-first **Create new** / **Existing folder** sheet (creating nested writable folders without `sudo` and reporting `permission denied` cleanly), optional `git init`, immediate **New conversation** handoff, and safe cascade project conversation deletion (keeping workspace files on disk untouched).
- Agent-neutral **Checkpoints & Undo** for project workspaces across Codex, Antigravity, OpenCode, and Claude Code: isolated shadow Git snapshots captured before each turn, dry-run diff preview, cross-runtime busy & large-file (`>10 MiB`) guards, automatic safety backup before restore, and one-tap **Undo** banner in chat. New standalone chats live in `~/Documents/Modex` (checkpoints disabled).
- Codex conversations, streaming, history, live steering, attachments, approvals/questions, plan controls, permission profiles, context/quota monitoring, structured Goals, and read-only subagent activity.
- Antigravity (`97%`, 14.5/15) conversations with New chat & mid-turn model/effort selection, execution mode selection, streaming, reasoning, multi-steer live follow-ups and attachments (`<= 20 MiB`), one-time permissions and native forms, context/quota/plan tier (with reset-aware background refresh), paginated live subagent transcripts (`agy-sub:`), structured Modex Goals (`threads/goal/*`), session lifecycle (`rename`/`archive`/`fork`/`delete` + archived list), O(1) prompt jump, native commands, and external transcript sync.
- OpenCode (`100%`, 15/15) conversations with streaming, paged history & O(1) prompt jump, model and reasoning effort (`variants`, including mid-turn steer overrides), live steering (including during subagent wait), attachments, projects, approvals/forms, context/token/quota status, primary agent/plan mode switcher, native session permission profiles (`:default` / `:read-only` / `:workspace` / `:danger-full-access`), structured Modex Goals (`threads/goal/*`), live subagent transcripts (`oc-sub:`) with unified waiting-subagent running/timer/Stop parity, native slash commands & skills, session lifecycle (`rename`, `archive`, `fork`, `delete` with offline external dismiss tombstones & desktop-delete pruning), external desktop sync (`opencode serve --service`), and `modex cli` handoff.
- Claude Code (`claude`, `100%`, 15/15) conversations via bidirectional `stream-json` + direct `~/.claude/projects` JSONL reader: live chunk streaming & Stop, paged history with O(1) prompt jump & persistent turn timers, model & effort selection (`low`–`max`, clean picker labels without `(recommended)`), live mid-turn steering (`turn/steer` with attachments & model switch), thinking traces, tool activity & `Edit`/`Write` diff cards, interactive `can_use_tool` approvals & `AskUserQuestion` forms, Plan mode & permission profiles (`default`/`read-only`/`workspace`/`full`), live context `%`, token usage & OAuth 5h/7d quota (`get_usage` / `get_context_usage`), live subagent transcripts (`cc-sub:` + `stop_task`), native commands/skills (`/`), structured Modex Goals (`threads/goal/*`), session lifecycle (`rename`/`archive`/`fork`/`delete`), external CLI session & project discovery, Checkpoints/Undo, and 2-way realtime `modex cli` (plus `--native` Ink TUI with JSONL live-tailing).

## Current focus

- Harden OpenCode and Antigravity behavior against their native CLIs and close the highest-value parity gaps.
- Improve setup, recovery messages, physical-device UX, accessibility, and release verification.
- Keep the runtime capability model agent-neutral so a host connection does not lock every chat to one agent.

## Preparing next

- More reliable background completion and action-required notifications.
- Broader host installation and lifecycle support, including a native Windows host path when its private-state protections are ready.
- The relay and managed-execution foundations described in the [roadmap](roadmap.md); they are not part of the current preview.
