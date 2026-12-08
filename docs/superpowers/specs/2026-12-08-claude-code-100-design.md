# Claude Code 100% Integration & Realtime CLI Sync Design

**Date:** 2026-12-08  
**Branch:** `feat/claude-code-100-percent`  
**Target Release:** `v0.1.0-dev.70` (`versionCode=113`)  
**Status:** Approved by user (Approach 1 + Full 100% 15/15 matrix)

## Intent & Goals

Elevate Modex's Claude Code (`claude`, `cc:<uuid>`) integration from 70% (`10.5/15`) to **100% (`15/15`)** of Modex's tracked capability matrix, resolve real-device feedback from `v0.1.0-dev.69`, and deliver **true two-way realtime CLI ↔ Android sync** via Approach 1:

1. **Realtime 2-way `modex cli` ↔ Android + `--native` JSONL live-tail (Approach 1):**
   - Route default `modex cli` for Claude Code through Modex's shared supervisor chat client (`runAgentCLIChat`, identical to Antigravity) so desktop terminal and Android share live streaming, prompts, steers, approvals, forms, Plan mode, Stop, and Goals with zero `"native terminal is attached"` lockouts.
   - Add an explicit `--native` escape hatch (`modex cli --native [--thread cc:...]`) for launching Anthropic's native Ink TUI (`claude --resume` / `--session-id`).
   - While `nativeTerminal` is attached, run a passive symlink-safe JSONL live-tail loop (~750ms) emitting newly appended turns, assistant text/thinking, tools, diffs, and token usage onto Android in near-realtime, releasing cleanly when the native TUI exits.
2. **#3 Live Turn Steering (`turn/steer` + `steer_attachments`):**
   - Accept `turn/steer` (text + image/file attachments + optional model override) while a turn is active on a warm `stream-json` worker.
   - Write the `user` NDJSON message directly to stdin and emit `item/completed` (`userMessage`) immediately.
   - Handle both upstream behaviors cleanly without wedging: mid-turn injection (single `result`) and immediate post-turn queued execution (auto-adopting a continuation turn on `stream_event`/`assistant` arriving shortly after `result` when `recentSteerAt` is fresh).
3. **#10 Live Account Usage / Quota / Plan Tier & Idle Context (`get_usage` + `get_context_usage`):**
   - Wire documented `claude` `control_request` RPCs `get_usage` and `get_context_usage` into `Client` and `Router.handleThreadStatus`.
   - Populate `token_usage` on idle sessions from `get_context_usage` (non-deferred `kind == "used"` tokens + context window) and `rate_limits` (`limitId: "claude"`, `planType: subscription_type`, `primary`/`secondary` windows) when `rate_limits_available == true` (OAuth Pro/Max accounts); keep `rate_limits: nil` honestly on API-key hosts (`rate_limits_available: false`).
   - Cache usage probes (30s TTL) and avoid spawning fresh subprocesses for background idle polling unless a worker is already warm or `force_reload: true` is explicitly requested.
4. **#11 Live Subagent Monitoring & `cc-sub:` Transcript Viewer:**
   - Pass `--forward-subagent-text` to `StartClient` and support `stop_task` (`control_request` `{"subtype":"stop_task","task_id":...}`).
   - Track subagents spawned by `Agent` / `Task` tool invocations under deterministic IDs `cc-sub:<parentUUID>:<toolUseID>` (`<= 128` chars), emitting `agentActivity` items on the parent thread (`openable: true`, `live: true`), updating `execution.Coordinator.SetActiveSubagents`, and routing `parent_tool_use_id` `stream_event`/`assistant`/`user` messages into live `cc-sub:` transcripts.
   - Reconstruct historical subagent activity & read-only transcripts from session JSONL (and `<projectsDir>/<slug>/<sid>/subagents/*.jsonl` when present), carry up to 64 active/recent older `agent_activity` entries onto the latest `threads/read` page via `:summary:` IDs, and enforce strict read-only handling on `cc-sub:` (`threads/read` + `turn/interrupt` via `stop_task` only).
5. **#13 Structured Goals (`threads/goal/get`, `threads/goal/set`, `threads/goal/clear`):**
   - Persist optional `Goal` state per Claude chat in private `claude_chats.json`, matching Modex's exact Goal wire schema (`internal/bridge/goal.go` & Android `Goal.kt`) and emitting `thread/goal/updated` & `thread/goal/cleared` through `bridge.EncodeEvent`.
   - Run a bounded, fail-safe host-managed continuation loop on `onResult`: accumulates exact turn tokens & elapsed seconds, stops immediately on `interrupted`/`failed`, `budgetLimited`, explicit `[GOAL_COMPLETE]` completion signal, pause/clear/delete/close, or a hard circuit breaker (`maxGoalAutoTurns = 20` per activation).
6. **UI & Repo Polish:**
   - Render Claude's starburst icon (`ic_model_claude`) in brand warm amber-orange (`#D97757`) across `AgentLogo` and `ModelLogo`.
   - Strip Anthropic's `(recommended)` suffix from `Default` in `projectInitModels` (`Default · claude-opus-5-5`).
   - Sync EN/VI docs (`README*.md`, `docs/{,vi/}{agents,status}.md`) to `100%` (`15/15`) and compact `PROJECT_STATE.md` (from ~433 KB to a concise handoff snapshot).

## Constraints & Non-Goals

- Use only documented, sanctioned `claude` CLI flags and `stream-json` control RPCs (`--forward-subagent-text`, `--permission-prompt-tool stdio`, `get_usage`, `get_context_usage`, `stop_task`, `set_model`, `set_permission_mode`, `interrupt`). Never probe or connect to undocumented internal sockets (`/run/user/.../cc-socks`).
- Preserve backward compatibility for legacy unscoped `threads/list` (`claudeAdapter` does not implement `LegacyAppendAdapter`) and keep `cc-sub:` filtered out of push notifications and checkpoints.
- No changes to VPS `modex-cloud`.

## Approaches Considered for CLI ↔ Android Realtime Sync

| Approach | Summary | Tradeoff | Selected |
| --- | --- | --- | :---: |
| **Approach 1 (Hybrid)** | Default `modex cli` uses Modex's shared supervisor chat client (`runAgentCLIChat`) for full 2-way realtime sync; `--native` launches Anthropic's Ink TUI while `modex-host` passively live-tails JSONL (~750ms) to Android. | Default CLI uses Modex's shared terminal UI instead of Anthropic's Ink TUI, unlocking true 2-way PC ↔ phone sync without lockouts. | **Yes** |
| **Approach 2 (Native-first)** | Default `modex cli` launches Anthropic's native Ink TUI + passive JSONL live-tail to Android. | Mobile stays read-only while the native TUI is open because Claude's Ink TUI exposes no local client-server RPC socket. | No |
