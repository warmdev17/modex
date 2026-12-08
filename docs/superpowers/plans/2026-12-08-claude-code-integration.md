# Claude Code ~70% Integration Implementation Plan

**Design Spec:** `docs/superpowers/specs/2026-12-08-claude-code-integration-design.md`  
**Branch / Worktree:** `feat/claude-code-runtime` (`/home/warmdev/Workspace/modex/.modex/worktrees/claude-code`)

---

## Milestones & Commits

### Milestone 1: Design spec & plan (Docs)
- Commit `docs/superpowers/specs/2026-12-08-claude-code-integration-design.md` and `docs/superpowers/plans/2026-12-08-claude-code-integration.md`.

### Milestone 2: Core Go package `internal/claude/`
Create clean, modular, `-race`-tested package `internal/claude/`:
1. `protocol.go`: Wire types for Claude `stream-json` NDJSON (`control_request`, `control_response`, `user`, `assistant`, `stream_event`, `result`, `system`) + safe text/UTF-8 helpers + permission-profile <-> Claude `--permission-mode` mapping + synthetic unified diff generator for `Edit`/`Write`/`NotebookEdit`.
2. `client.go`: Bidirectional `stream-json` process manager (`Client`):
   - Spawns `claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --permission-prompt-tool stdio ...`
   - Runs `initialize` handshake (extracts `models`, `commands`, `current_permission_mode`, `claude_code_version`).
   - Serialized NDJSON writer (`writeMu`), background stdout reader with `bufio.Reader` (handles >2 MiB lines safely), bounded stderr capture.
   - Control RPCs: `SetModel`, `SetPermissionMode`, `Interrupt`, `ReplyPermission`, `SendUserTurn`.
   - Clean `Close()` with SIGTERM -> 3s SIGKILL fallback and context cancellation.
3. `transcript.go`: Direct `~/.claude/projects/*/*.jsonl` scanner & parser:
   - Incremental `(path, size, mtime)` metadata cache + bounded scan (max 200 dirs, max 2000 files, skips symlinks and >64 MiB files, `bufio.Reader` skipping >2 MiB lines).
   - Extracts authoritative `cwd`, `sessionId`, `title`, `createdAt`/`updatedAt`, `model`, `effort`, `permissionMode`, `cost-state`, `tokenUsage`, `system:turn_duration`.
   - Projects full Modex transcript entries (`user`, `reasoning`, `assistant`, `command`, `web_search`, `file_change`), computes `prompt_anchor` for O(1) previous-prompt jump, and supports instant JSONL `fork` (`copySessionJSONL` rewriting `sessionId`).
4. `store.go`: Private `0700`/`0600` `claude_chats.json` persistence (atomic temp+rename, `rename`/`archive`/`unarchive`/`dismissed`/settings), UUID v4 generator, attachment validator & Anthropic `image` base64 / UTF-8 file block builder (`<= 8 MiB` images total, `<= 20 MiB` per file, max 8 attachments).
5. `router.go`: Full Modex router implementing every command needed by `runtime.Adapter`:
   - `Readiness` (`claude auth status` + `LookPath` + 5m cache), `WarmDiscovery`, `WarmReadiness`, `Close`, idle worker eviction (10m TTL, max 6 idle warm workers).
   - `DiscoverThreads`, `PrepareThreadDiscovery`, `Threads`, `DiscoverProjects` (read-only external projects from `~/.claude/projects`), `Models` (live `initialize.models` cached 60s with static fallback if warm probe fails).
   - `Handle`: `threads/start`, `threads/list` (via adapter), `threads/resume`, `threads/read` (paged + `prompt_anchor` + live active overlay + `history_revision` + `active_turn_elapsed_ms`), `threads/status`, `threads/mode` (`plan` <-> `default`), `threads/permissions` (`:default`, `:read-only`, `:workspace`, `:danger-full-access`), `threads/commands` (cached 60s from `initialize.commands`), `threads/rename`, `threads/archive`, `threads/unarchive`, `threads/fork`, `threads/delete`, `turn/start`, `turn/interrupt`, `decision/respond`.
   - `NativeCLI` / `ReleaseNativeCLI` / `ReleaseNativeCLIs`, `IsThreadBusy`, `HasPendingDecision`, `SetExecutionCoordinator`, `SetSSHConnection`.
6. Comprehensive `-race` unit & fake-CLI integration tests (`protocol_test.go`, `transcript_test.go`, `client_test.go`, `router_test.go`) covering streaming deltas, thinking, Edit/Write diffs, `can_use_tool` approvals & `AskUserQuestion` forms, `ExitPlanMode`, `set_model`, `set_permission_mode`, `interrupt`, attachments, paged history + O(1) `prompt_anchor`, `turn_duration` across restart, lifecycle (`rename`/`archive`/`fork`/`delete`), idle worker eviction, `NativeCLI` handoff, and `execution.Coordinator` hooks.

### Milestone 3: Host SPI, Projects, Checkpoints & `modex cli` Wiring (`cmd/modex-host/`)
- Add `"claude"` entry to `builtinRuntimeCatalog` in `cmd/modex-host/runtime_catalog.go`.
- Add `claudeAdapter` in `cmd/modex-host/runtime_adapters.go`.
- Add `--claude` CLI flag (default `"claude"`) in `cmd/modex-host/main.go` & `serve.go` (`backendSpec.claude`), register `claudeAdapter`, wire `HasPendingDecision`, and register `newClaudeProjectProvider(cc)` in `cmd/modex-host/agent_chat.go` & `projects.go`.
- Add `case "claude":` in `cmd/modex-host/shared_cli_unix.go` (`runNativeAgentCLI`: launches `claude --resume <uuid>` or `--session-id <uuid>` with optional `--model`/`--effort`/`--permission-mode`).
- Update host tests (`runtime_spi_test.go`, `agent_chat_test.go`, `projects_test.go`, `cli_picker_test.go`).

### Milestone 4: Android Runtime Support, Brand Logo & Unit Tests (`android/`)
- `SessionSettings.kt`: `CLAUDE_AGENT = "claude"`, `formatRuntimeLabel`, `legacyInferAgentFromThreadId` (`cc:` -> `CLAUDE_AGENT`), `permissionProfileLabel(":default" -> "Default (ask)")`, `LEGACY_ROUTED_AGENTS` / `newThreadParams` / `turnStartParams` checks.
- `ModelBrand.kt`: `AgentLogo` maps `CLAUDE_AGENT` -> `R.drawable.ic_model_claude` (already bundled!).
- `SessionStatus.kt`: `usageLimitWarning` maps `"claude"` -> `"Claude Code"`.
- `FrameRouter.kt`: Clean user-facing rejection copy for Claude Code (`turn/start`, `threads/resume`, `threads/permissions`, attachments).
- `ModexNotifier.kt`: Recognizes `cc:` thread IDs cleanly via `legacyInferAgentFromThreadId`.
- Unit tests in `SessionSettingsTest.kt`, `SessionStatusTest.kt`, `ProtocolTest.kt`, `ModelBrandTest.kt`, `NotificationTest.kt`.

### Milestone 5: Docs, Independent `pro` Review & Paired Release `v0.1.0-dev.69`
- Sync `README.md`, `docs/status.md`, `docs/agents.md`, `docs/vi/status.md`, `docs/vi/agents.md` with Claude Code ~70% (`11/15`) coverage.
- Run full Go (`-race`, `go vet`, `GOOS=windows go build ./...`), Python (`scripts/test_*.py`), Android (`:app:testDebugUnitTest :app:lintDebug :app:compileDebugAndroidTestKotlin`), plus live read-only smoke against real `claude 2.1.332` on this host.
- Dispatch independent `pro` code review (fix all findings -> Round 2 **APPROVED**).
- Merge PR (`--merge`), clean branches, build & verify paired `v0.1.0-dev.69` (`versionCode=112`), run `Pixel_4_XL` `111 -> 112` upgrade + FCM cold launch + UI smokes, publish GitHub Pre-release, update `PROJECT_STATE.md` & `WORKPLAN.json`, install host binaries, and arm ONE 30s delayed restart.
