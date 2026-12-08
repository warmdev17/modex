# Claude Code Integration Design (~70% / 11 of 15 Capabilities)

**Date:** 2026-12-08  
**Target Release:** `v0.1.0-dev.69` (`versionCode=112`)  
**Runtime ID / Prefix:** `claude` / `cc:<uuid>` / `cc:decision:<token>`

---

## 1. Intent & Scope

Add **Claude Code** (`claude` CLI, verified empirically against `2.1.332`) as a first-class pluggable runtime inside Modex's unified multi-agent SPI (`internal/runtime.Adapter`) and capability-driven Android UI, targeting **~70% (~11/15 capabilities)** of Modex's preview capability matrix:

### In Scope (11 / 15)
1. **Chat, streaming, Stop & paged history + O(1) prompt jump:** Live chunk streaming (`--include-partial-messages`), `interrupt` control request, paged history from `~/.claude/projects/<slug>/<uuid>.jsonl`, and `prompt_anchor` O(1) jump.
2. **Model & reasoning effort:** Live catalog from `initialize.models` (`default`, `opus`, `fable`, `sonnet`, `haiku` + `low|medium|high|xhigh|max`), selectable on New chat and switchable in-session (`set_model`, with idle worker respawn when `--effort` changes).
3. **File & image attachments:** PNG/JPEG/GIF/WebP images (`<= 8 MiB` total base64 Anthropic `image` blocks) and UTF-8 text/workspace file attachments (`<= 20 MiB` per file).
4. **Reasoning, tool activity & diff cards:** `thinking` deltas (`item/reasoning/summaryTextDelta`), tool calls (`Bash`, `Read`, `Glob`, `Grep`, `WebSearch`, `WebFetch`, `Agent`, MCP tools -> `item/started`/`item/completed`), and `Edit`/`Write`/`NotebookEdit` synthetic unified diffs (`item/fileChange/patchUpdated`, 64 KiB cap).
5. **Approvals & interactive forms (`decision/respond`):** `--permission-prompt-tool stdio` `can_use_tool` control requests -> Modex `decision/required`:
   - `AskUserQuestion` -> `item/tool/requestUserInput` (options + freeform write-in + cancel -> `updatedInput.answers`).
   - `Bash`, `Edit`, `Write`, `ExitPlanMode`, MCP, etc. -> `item/commandExecution/requestApproval` (`accept` / `decline`, supporting `updatedInput`).
6. **Session lifecycle:** `rename`, `archive`, `unarchive`, `fork` (JSONL copy with rewritten `sessionId` for instant offline/zero-spawn fork history + `--resume <new-uuid>`), and `delete` (removes private JSONL + registry metadata or dismisses cleanly).
7. **Execution / Plan mode & Permission profiles:**
   - `threads/mode` (`plan` <-> `default`): switches live via `set_permission_mode("plan")` vs session's base permission mode.
   - `threads/permissions` & `threads/start` `permission_mode`: `:default` (`default`), `:read-only` (`dontAsk`), `:workspace` (`acceptEdits`), `:danger-full-access` (`bypassPermissions` with explicit `--allow-dangerously-skip-permissions` only when selected).
8. **Context `%` & token usage:** Live `thread/tokenUsage/updated` and `threads/status` from `message_delta` / `assistant.message.usage` / `result.modelUsage` (including `contextWindow`).
9. **Native slash commands & skills (`/`):** Populated from `initialize.commands` (`threads/commands`), cached with 60s TTL, invoked natively by sending `/cmd args` as a user prompt.
10. **Native terminal handoff (`modex cli`):** Stops warm `stream-json` worker cleanly when idle, returns `cli/native` descriptor so `modex cli` launches `claude --resume <uuid>` (or `--session-id <uuid>` if empty), and invalidates JSONL cache on `cli/native/end`.
11. **External / CLI session discovery & project sync:** Reads `~/.claude/projects/*/*.jsonl` directly (authoritative `cwd` from JSONL records, incremental `(path, size, mtime)` cache, bounded scans, `O_NOFOLLOW`/symlink skip, `bufio.Reader` >2 MiB line skip) + registers read-only external project provider in `projects.Manager`.

### Explicitly Deferred (Phase 2)
- Live mid-turn steering (`turn/steer` / `steer_attachments`) — single-flight turns in v1.
- Live subagent drill-down transcripts (`cc-sub:`) — `Agent` tool cards render in main timeline in v1.
- OAuth 5h/7d rate-limit bar scraping (API-key & cost/context telemetry supported in v1).
- Structured Modex Goals (`threads/goal/*`).

---

## 2. Architecture & Approaches Considered

- **Approach A (Selected): Persistent per-active-session bidirectional `stream-json` worker + direct `~/.claude/projects/*.jsonl` reader.**
  - Browsing, listing, paged history, O(1) prompt jump, and working-time hydration (`system:turn_duration`) read `.jsonl` directly from disk (**0 subprocesses spawned**).
  - Active sessions spawn `claude -p --input-format stream-json --output-format stream-json --verbose --include-partial-messages --permission-prompt-tool stdio --permission-mode <mode> [--allow-dangerously-skip-permissions] [--model <m>] [--effort <e>] [--resume <uuid> | --session-id <uuid>]`.
  - Idle workers (no active turn, no pending decision) are evicted after 10m TTL and bounded to 6 LRU warm idle workers.
- **Approach B (Rejected): One-shot `claude -p` per turn.** Drops interactive `can_use_tool` approvals/`AskUserQuestion` and pays 3–5s startup cost on every prompt.
- **Approach C (Rejected): `claude --bg`/`attach` PTY wrapper or third-party ACP bridge.** PTY loses structured diffs/approvals/context metrics; third-party ACP adds brittle external dependencies.

---

## 3. Wire Protocol & Safety Contracts (Empirically Verified on `claude 2.1.332`)

- **Readiness:** `exec.LookPath(binary)` + `claude auth status` JSON (`loggedIn == true`, 5s timeout, 5m TTL). Never marks an unauthenticated binary ready. Also captures `projectsDirectory` from `auth status` (fallback `~/.claude/projects`).
- **Session Store (`<stateDir>/claude_chats.json`, `0700`/`0600`):** Tracks Modex-local metadata (`title`, `archived`, `dismissed`, `model`, `effort`, `permission_profile`, `mode`, `persisted`, `workspace`, `created_at`, `updated_at`) keyed by `cc:<uuid>`.
- **Concurrency & Locking:**
  - `Router.mu` never held across subprocess I/O, `client` writes, or `execution.Coordinator` hooks.
  - `execution.Coordinator` tracks `BeginStart`/`MarkActive`/`CompleteDetached` (enabling `checkpoints` pre-turn shadow Git capture and cross-runtime busy guards automatically!).
  - `HasPendingDecision(threadID)` wired into `agent_chat.go` so `checkpoints/restore` and `projects/delete` fail closed while a Claude approval or question is pending.
  - `decision/required` and `decision/resolved` flow through `supervisor.OnPublish` -> FCM push notifications automatically via `runtimeCatalogEntry`.
- **Android Integration:**
  - Add `CLAUDE_AGENT = "claude"` in `SessionSettings.kt`, `cc:` prefix fallback in `legacyInferAgentFromThreadId`, `AgentLogo` -> `R.drawable.ic_model_claude` in `ModelBrand.kt`, `permissionProfileLabel(":default")`, `usageLimitWarning("claude")`, and `explainHostRejection` copy for Claude attachment/auth/turn rejections.
  - Zero bespoke Compose screens needed: `WorkspaceShell`, `SessionsScreen`, `NewConversationDialog`, `ModelSettingsDialog`, `SessionPermissionsDialog`, `InlineDecisionCard`, `ChatPane`, and `CheckpointsSheet` all adapt automatically from `agents/list` capabilities.
