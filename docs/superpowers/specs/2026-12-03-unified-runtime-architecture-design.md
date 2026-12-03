# Unified Multi-Agent Runtime Architecture & Future-Ready Seams Design

**Date:** 2026-12-03  
**Status:** Approved for implementation (Approach A selected by user)  
**Base Revision:** `main` (`0089514`, tag `v0.1.0-dev.58`)

---

## 1. Intent & Why

Modex currently integrates three runtimes (Codex, Antigravity, OpenCode) through three divergent integration paths:

1. **Divergent execution & subagent behavior (immediate user-visible defect):**
   - Codex and Antigravity keep the parent turn active (`active_turn = true`) while subagents work, preserving the `Running` badge in Sessions/Home, continuous elapsed timer, and active red Stop button.
   - OpenCode marks the parent session `idle` (`session.idle` / `time.idle`) while spawned child sessions (`parentID = parent.ID`) keep running, then later wakes the parent asynchronously. Because `internal/opencode` emitted `turn/completed` immediately on parent idle and Android patched around it with a local Compose-only `waitingForSubagents` state (`ChatWorkspace.kt`), OpenCode sessions waiting on subagents lost their `Running` badge in Sessions/Home, lost the elapsed timer, replaced Stop with the microphone button, and leaked `"Waiting for subagent…"` into the host-level `SessionsScreen` header.
   - Interrupting an OpenCode parent while waiting on subagents was rejected with `"turn is no longer active"` and never interrupted active child sessions.
2. **Scattered provider conditionals blocking extensibility:**
   - Go host (`cmd/modex-host/` + `internal/`) contains **103** hardcoded provider name/prefix branches (`codex`/`antigravity`/`opencode`/`agy:`/`oc:`/`agy-sub:`/`oc-sub:`), with Codex embedded directly in `internal/bridge` and Antigravity/OpenCode wired through mismatched router interfaces.
   - Android (`android/app/src/main/java/dev/modex/`) contains **131+** discrete provider name/prefix checks across 10 files, `Protocol.kt` hard-whitelists `backend in setOf("codex", "opencode")`, `SessionSettings.kt` drops any `agents/list` entry outside `CHAT_AGENT_IDS`, and `BackendCapabilities` carries 8 Antigravity-specific `agy*` flags.
3. **Future product direction requires four foundational seams now:**
   - **Pluggable runtimes (Phase 3):** Adding Claude Code, Gemini CLI, or other runtimes must be a self-contained Go adapter + zero Android logic changes.
   - **Modex Orchestrator & Tier Boundaries (Phase 4 / Basic-Plus-Pro):** Provider-neutral `Conversation` identity owning `1..N` `AgentExecution` runs (supporting lead/worker/reviewer/deployer DAGs and cross-provider handoffs without migrating chat identity), plus a central execution tracker ready for Basic (1) / Plus (5) concurrency gates.
   - **Checkpoint / Undo:** Agent-neutral workspace snapshots hooked cleanly into the host turn lifecycle (`beforeTurnStart` / `afterTurnComplete`), independent of provider undo APIs.
   - **Vibe Code Studio & Circle-to-Annotate + Voice Comments:** Modular Android Workspace Shell (decoupled from monolithic `ChatWorkspace.kt` and `ModexViewModel.kt`), a structured `InputPart` prompt contract (supporting annotated screenshots, bounding boxes, and voice notes alongside text/files/refs), and a host `Preview` tunnel registry interface.

---

## 2. Goals, Non-Goals & Anti-Goals

### Goals
- Unify turn, subagent-waiting, timer, `Running` indicator, `turn/steer`, and `turn/interrupt` semantics across Codex, Antigravity, OpenCode, and future runtimes.
- Replace scattered Go host provider branching with one `internal/runtime` Adapter SPI & Registry and one `internal/execution` Coordinator.
- Introduce an agent-neutral `internal/conversation` Store with a zero-loss legacy alias bridge (`oc:*`, `agy:*`, Codex UUIDs) so existing chats, history, drafts, and push links keep working untouched.
- Expose clean, minimal future seams (`runtime.InputPart`, `checkpoint.Store` via `execution.TurnHooks`, `preview.TunnelRegistry`, and Android `WorkspaceShell` pane slot) without speculative dead UI or over-engineered frameworks.
- Refactor Android to pure capability-driven runtime controls (removing hardcoded `CHAT_AGENT_IDS` filtering, 8 `agy*` flags, and `waitingForSubagents` UI band-aid) while splitting `ChatWorkspace.kt` and `ModexViewModel.kt` into focused modules.

### Non-Goals (explicitly out of scope for this refactor wave)
- Implementing the Vibe Code Studio live WebView UI, drawing/circle-annotation canvas, or voice recording pipeline.
- Implementing Git shadow-commit / filesystem snapshot storage inside `checkpoint.Store` (only the clean interface + `NoopStore` + lifecycle hooks land now).
- Implementing live dev-server port proxying inside `preview.TunnelRegistry` (only the clean interface lands now).
- Implementing multi-agent DAG scheduling, worktree orchestration, billing/plan enforcement, or adding Claude Code / Gemini CLI adapters.
- Changing `modex-cloud` or breaking existing SSH / Cloud Relay transport framing.

### Anti-Goals (failures even if tests pass)
- Losing existing saved conversations, history cache, drafts, or encrypted Android state on upgrade.
- Breaking standalone `--backend opencode`, `MODEX_AGENT_STATE_DIR == ""` pure-Codex mode, or `cmd/modex-host/backend_args_test.go` contracts.
- Breaking older Android APKs talking to the new `modex-host`, or the new APK talking to an older `modex-host` (`v0.1.0-dev.58`).
- Breaking reflection-based `androidTest` instrumentation suites or `ChatWorkspace(...)` direct callers.
- Introducing provider-specific hacks back into `ChatWorkspace` / `WorkspaceShell` or regressing OpenCode `service.json` security/secret isolation.

---

## 3. Approaches Considered

| Approach | Summary | Tradeoffs | Verdict |
| --- | --- | --- | --- |
| **A. Clean Seam + Staged Unification** | 4-layer architecture (`internal/execution`, `internal/runtime`, `internal/conversation` with legacy alias bridge, capability-driven Android `WorkspaceShell`) shipped across 3 cohesive, CI-verified PRs while preserving wire/data backward compatibility. | Retains a small (~150 LOC) legacy compatibility bridge for old thread prefixes and legacy `ready` capability names until older clients retire; eliminates 90%+ provider branching safely without big-bang risk. | **Selected** |
| **B. Clean-Slate V2 Protocol Rewrite** | Drop legacy `threads/*` shapes, prefixes, standalone OpenCode mode, and old cache/journal compatibility in one hard cutover. | Purest wire schema, but wipes user caches/drafts, breaks host/APK skew, touches `modex-cloud` deep links simultaneously, and carries extreme regression risk. | Rejected |
| **C. Runtime Adapter Only (Defer Conversation ID)** | Unify Go `Runtime` + `Execution` + Android capabilities, deferring neutral `Conversation` store to Phase 4. | Smaller immediate diff (~30% less code), but leaves `AGENTS.md` conversation-vs-execution identity unresolved, requiring a second migration across storage, history cache, and push links in Phase 4. | Rejected |

---

## 4. Global Constraints

1. **Wire & Upgrade Compatibility:** All new JSON fields (`execution_phase`, `conversation_id`, `executions`, `parts`, `openable`, generic capability names) are strictly additive and optional; existing fields (`active_turn`, `active_turn_id`, `active_turn_elapsed_ms`, `thread`, `messages`, `text`, `attachments`, `references`, legacy `ready` capabilities) remain preserved for skew compatibility.
2. **Protocol & Security Invariants:**
   - `bridge.DecodeCommand` allowlist, `MaxResponseFrame` (32 MiB), mobile event redaction (`mobileEventParams`), and secret suppression (`diagnostic.RPCError`, `service.json` credentials, `CLIRequest`-only `cli/native`) stay enforced.
   - `turn/interrupt` and `decision/respond` stay priority out-of-band in `ServeCommandsWithBackgroundSlots` and standalone `opencode.ServeEventsWithWriter`.
   - `client/attached` executes Codex before secondary runtime decision replay so Codex `decision/reset` never wipes replayed decisions.
   - `MODEX_AGENT_STATE_DIR` empty falls back to pure Codex `bridge.ServeEvents`; non-empty enforces `0700` + `checkPrivatePath`.
3. **Standalone & CLI Contracts:** `--backend opencode` remains isolated; `cmd/modex-host/backend_args_test.go` passes unchanged.
4. **Android Test & Build Invariants:**
   - Gradle runs with `JAVA_HOME=/usr/lib/jvm/java-17-openjdk`; CI builds cleanly without `google-services.json`.
   - `ModexViewModel` preserves its Compose `$delegate` properties and reflection-tested fields/methods (`sessions`, `pending`, `config`, `ownedThread`, `historyCache`, `journal`, `key`, `apply`, `invalidateSessionRequests`, `persist`) while delegating logic to internal collaborators.
   - `ChatWorkspace(...)` retains its existing public/internal signature and accessibility labels as a thin wrapper over `WorkspaceShell`.

---

## 5. Detailed Architecture (3 Staged PRs)

### Stage 1 (PR #77): Unified Execution Coordinator (`internal/execution`) & OpenCode Subagent Parity

#### 5.1 `internal/execution` Package
A compact, concurrency-safe execution coordinator shared across all runtimes on the host:

- **Types:**
  - `Phase`: `"idle"` | `"working"` | `"waiting_subagents"` | `"waiting_decision"`
  - `Snapshot`: `ThreadID`, `Runtime`, `TurnID`, `Phase`, `StartedAt time.Time`, `ActiveSubagents int`, `ActiveChildIDs []string`, `PendingDecisions int`
  - `TurnEvent`: metadata passed to hooks (`ThreadID`, `ConversationID`, `Runtime`, `TurnID`, `Workspace`, `Status`)
  - `TurnHooks` interface:
    - `BeforeTurnStart(ctx context.Context, ev TurnEvent) error` — runs synchronously on Modex-initiated `turn/start`; non-nil error aborts the RPC before invoking the runtime. Externally/CLI-started turns bypass `BeforeTurnStart` (never blocking the user's terminal).
    - `AfterTurnComplete(ctx context.Context, ev TurnEvent)` — invoked non-blocking on turn completion for both Modex and observed external turns.
  - `ConcurrencyPolicy` interface:
    - `AllowStart(ctx context.Context, runtime, threadID string, activeCount int) error` (default `AllowAllPolicy` returns `nil`; enforced on Modex-initiated `turn/start` only, never blocking local CLI/external turns).
- **Coordinator API:**
  - `Start(threadID, runtime, turnID string, startedAt time.Time)`
  - `SetParentBusy(threadID string, busy bool)` / `SetPhase(threadID string, phase Phase)`
  - `SetActiveSubagents(threadID string, childIDs []string)`
  - `SetPendingDecisions(threadID string, count int)` — phase is derived deterministically from `(parentBusy, activeSubagents, pendingDecisions)`: `pendingDecisions > 0` → `waiting_decision`, else `!parentBusy && activeSubagents > 0` → `waiting_subagents`, else `parentBusy` → `working`, else `idle`. Resolving a decision while subagents still run automatically restores `waiting_subagents`!
  - `Complete(threadID, turnID string)`
  - `Snapshot(threadID string) (Snapshot, bool)`
  - `ActiveIDs() []string`, `ActiveCount() int`
  - `AnnotateReadResult(result map[string]any, active bool, turnID string, elapsedMs *int64, phase Phase)` — normalizes `active_turn`, `active_turn_id`, `active_turn_elapsed_ms`, and `execution_phase` uniformly across runtimes.
- **Event notification:** When an active turn changes phase without ending (e.g., `working` → `waiting_subagents` → `working` or `waiting_decision`), host emits additive event `thread/execution/updated`:
  ```json
  {
    "threadId": "<id>",
    "turnId": "<turnId>",
    "phase": "waiting_subagents",
    "activeSubagents": 1,
    "elapsedMs": 42000
  }
  ```
  Old Android clients ignore unknown event methods safely; updated Android updates phase/subagent count/elapsed start immediately.

#### 5.2 OpenCode Unified Subagent Lifecycle (`internal/opencode`)
Eliminates all three OpenCode subagent splits at the host source of truth:

1. **Hold Parent Turn Open While Children Run (`events.go`, `sse.go`, `subagents.go`):**
   - Before `Synthesizer.reconcile` emits `turn/completed` on parent idle (`sawIdle` / `Time.Idle` / `session.idle`), the stream/reconciler checks `ListChildSessions(parentID)` (bounded request timeout, filtered to same workspace).
   - If ≥1 child satisfies `sessionExternallyBusy(child)`:
     - Do **NOT** emit `turn/completed`!
     - Mark `turnState.waitingSubagents = true`, record active child IDs in `execution.Coordinator`, and emit `thread/execution/updated` (`phase: "waiting_subagents"`, `activeSubagents: N`, `elapsedMs`).
     - Keep `watchParents[parentID]` alive up to `subagentActiveMaxTTL` (`60m`), preserving the original `turnID` and `startedAt`.
   - When the parent later resumes (`session.execution.started` or `sessionExternallyBusy(parent)` detected during poll) while `waitingSubagents == true`:
     - Transition seamlessly back to `waitingSubagents = false` (`phase: "working"`) under the **same** `turnID` and `startedAt` — no spurious `turn/completed` + separate `oc-wake:` churn! Emit `thread/execution/updated` (`phase: "working"`).
     - Reset the parent-idle settle anchor so the resumed parent turn completes only after the resumed work itself goes idle AND no active children remain.
   - When all active children reach terminal/non-busy status while `waitingSubagents == true`:
     - Wait one brief grace poll (`2s`, configurable for deterministic tests) checking if the parent wakes up to synthesize child results (`sessionExternallyBusy(parent)` or new post-idle assistant message).
     - If parent wakes up: transition to `working` (above).
     - If parent stays idle with 0 busy children after the grace check: finalize and emit parent `turn/completed` (plus `Coordinator.Complete`), preserving the original `turnID` and total elapsed `durationMs`!
   - Cold-attach / post-restart wake-up (`oc-wake:<busyTs>`) remains intact as fallback when `Synthesizer` had no tracked turn before restart.
2. **Authoritative `threads/read` While Waiting on Subagents (`server.go`, `subagents.go`):**
   - On `cursor == ""` top-level parent `threads/read`, fetch `children := ListChildSessions(id)` **before** finalizing `active`/`activeID`.
   - Count `busyChildren` (`sessionExternallyBusy(child)` in same workspace).
   - If `!active && len(busyChildren) > 0`:
     - Promote parent to **`active = true`**, `phase = execution.PhaseWaitingSubagents`.
     - Preserve tracked `turnID` if present; otherwise derive stable `activeID` from `latestUserTurnID(messages)` (if non-`"external"`) or `"oc-subwait:<earliestBusyChildCreated>"`.
     - Compute continuous `active_turn_elapsed_ms` from tracked `startedAt`, else latest user message `time.created`, else earliest busy child `time.created`!
   - If `active && trackedWaitingSubagents`: set `phase = execution.PhaseWaitingSubagents`.
   - Stamp active `agent_activity` entries with `turn_id = activeID` and `"live": true` + `"openable": true`.
3. **Unified `turn/interrupt` Cancelling Parent + Active Children (`events.go`, `router.go`, `server.go`):**
   - `InterruptTurn` accepts `turn_id` matching EITHER the tracked active/waiting turn OR the post-restart `activeID` (`latestUserTurnID` / `oc-subwait:*`).
   - Calls `POST /api/session/{parentID}/interrupt` (best-effort when parent is idle) **AND** queries `ListChildSessions(parentID)` and issues `POST /api/session/{childID}/interrupt` for every active same-workspace child (bounded concurrency, ignoring already-idle children).
   - Clears `waitingSubagents`, marks `watchParents` settled, completes the parent turn as `"interrupted"`, and notifies `execution.Coordinator`.
4. **Unified `turn/steer` While Waiting on Subagents (`server.go`, `router.go`):**
   - When `turn/steer` arrives with `turn_id` matching a parent turn in `waiting_subagents` (whether tracked in `Synthesizer` OR post-restart untracked matching `latestUserTurnID` / `oc-subwait:*`): omit `"delivery": "steer"` (send normal prompt delivery because the OpenCode parent session is idle on the daemon), re-hydrate/update `Synthesizer` under the **same** active execution `turnID` & `startedAt`, transition `waitingSubagents = false` (`phase: "working"`), and return `{"turn": {"id": activeTurnID}}` instead of rejecting with `"turn is no longer active"`.
   - Note: Child-session interactive permission polling/forwarding for OpenCode subagents stays explicitly out of scope for Stage 1.
5. **Codex & Antigravity Wiring:**
   - Wire `internal/execution.Coordinator` into `internal/bridge` (Codex), `cmd/modex-host/shared_bridge.go` / `serve.go` (observing Codex `turn/started`, `turn/completed`, `decision/required`, `decision/resolved`), and `internal/antigravity` so all 3 runtimes register active turns, emit `execution_phase` on active `threads/read`, and invoke `TurnHooks` uniformly.
   - Normalize minor RPC skew in Go: accept optional `force_reload: bool` on Codex `threads/status` (validated as bool, ignored on Codex) so Android does not branch by agent; accept both `{"turn": {"id": ...}}` and `{"turnId": ...}` on `turn/steer` responses.
   - Stamp `"openable": true` on Antigravity (`agy-sub:`), OpenCode (`oc-sub:`), and Codex subagent `AgentTarget` projections so Android never needs prefix sniffing!

---

### Stage 2 (PR #78): Pluggable Go Runtime SPI (`internal/runtime`) + Neutral Conversation Store (`internal/conversation`) + Future Seams

#### 5.3 `internal/runtime` Package
Defines one uniform contract for all runtimes:

- **`Descriptor`:** `ID`, `Label`, `Capabilities []string`, `DiscoveryWarning string`, `SubagentPrefix string`, `SupportsArchivedList bool`, `AttachOrder int` (Codex = 10 so its `decision/reset` runs first; secondary runtimes = 20+).
- **`Adapter` interface:**
  - `Descriptor() Descriptor`
  - `Readiness(ctx context.Context, workspace string) map[string]any`
  - `Warmup()` / `Close()`
  - `MatchesThread(threadID string) bool`
  - `IsSubagentThread(threadID string) bool`
  - `MatchesDecision(decisionID string) bool`
  - `PrepareDiscovery() (slotKey string, fn func(context.Context, bool) (any, error))` (returns `"", nil` if runtime needs no background discovery slot)
  - `ListThreads(ctx context.Context, params map[string]json.RawMessage, cwd string, emit func(string, json.RawMessage)) (any, error)`
  - `ListModels(ctx context.Context, workspace string, params map[string]json.RawMessage, emit func(string, json.RawMessage)) (any, error)`
  - `Handle(ctx context.Context, cmd bridge.Command, emit func(string, json.RawMessage)) (any, bool, error)`
- **Optional capability interfaces (avoiding bloated stub methods):**
  - `NativeCLIAdapter`: `NativeCLI(ctx, workspace, threadID) (map[string]string, error)`, `ReleaseNativeCLI(workspace, threadID)`, `ReleaseNativeCLIs()`, `ValidCLISessionID(id string) bool`
  - `SSHContextAdapter`: `SetSSHConnection(conn string)`
  - `LegacyAppendAdapter`: `CachedThreads() []map[string]any` (only for legacy unscoped `threads/list` without `agent` param)
- **Built-in Adapters:**
  - `codexAdapter` (thin adapter wrapping `bridge.HandleEvents` + Codex `EventCaller`, keeping `internal/bridge` untouched for pure-Codex mode).
  - `antigravityAdapter` (thin wrapper over `*antigravity.Router`).
  - `opencodeAdapter` (thin wrapper over `*opencode.Router`).
- **`Registry` & Host `ready` Catalog (`cmd/modex-host/runtime_catalog.go`):**
  - `Register(Adapter)`, `Adapters()`, `ByID(id)`, `ForThread(threadID)`, `ForDecision(decisionID)`, `IsSubagent(threadID)`, `InferAgent(threadID, fallback)`, `AttachOrdered()`.
  - Generic `Dispatch(ctx, cwd, cmd, emit)` replaces 270+ lines of hardcoded `if agent == ...` in `cmd/modex-host/agent_chat.go`.
  - Generic `PrepareBackground(cmd)` replaces hardcoded `antigravity`/`opencode` slot branching in `serveAgentChatsMode`.
  - Shared `cmd/modex-host/runtime_catalog.go` supplies both `supervisor.go` (`ready` frame) and `agent_chat.go` (`agents/list`):
    - Supervisor `ready` frame **keeps emitting all legacy capability strings** (`antigravity_*`, `native_commands`, `runtime_routing`, etc.) for 100% compatibility with `v0.1.0-dev.58` APKs, `supervisor_test.go`, and all 5 Python supervisor tests, **AND** adds an optional `"runtimes"` list (e.g. `["codex", "antigravity", "opencode"]` in multi-agent mode, `["opencode"]` in standalone mode) so Android discovers all host runtimes immediately at attach time without blocking 3s on `agents/list`!
    - Each `agents/list` entry emits canonical generic capability strings (`session_lifecycle`, `session_rename`, `session_status`, `plan_mode`, `session_options`, `session_modes`, `start_options`, `attachments`, `steer`, `steer_attachments`, `context_usage`, `live_token_usage`, `slash_commands`, `goals`, `queued_questions`, `reply_as_plan`, `turn_model_override`, `custom_model_input`, `requires_start_model`, `provider_model_disambiguation`, `archived_list`, `subagents`, `permission_profiles`, `references`, `takeover`).
  - `cmd/modex-host/push.go`, `cli_picker.go`, `shared_cli_unix.go`, `cli_runtime_chat.go` query `Registry` / `Descriptor` metadata instead of hardcoding provider switches.
- **Structured Multimodal Input Seam (`internal/runtime/input.go`):**
  - `InputPart`: `Type` (`"text"` | `"file_attachment"` | `"image_attachment"` | `"reference"` | `"annotation"` | `"voice_note"`), `Text`, `Path`, `Kind`, `Ref`, `Bounds *NormalizedRect` (`X, Y, W, H` in `[0,1]`), `Viewport string`, `Transcript string`, `AudioPath string`.
  - `ParsePromptInput(params)` parses BOTH legacy `{text, attachments, references}` AND additive `{parts: [...]}` with strict validation (size/count/path bounds).
  - `LowerPartsToLegacy(parts)` produces `{text, attachments, references}` (formatting `annotation` / `voice_note` deterministically into text + image attachment) so every existing runtime adapter immediately understands future Vibe Code Studio annotations without protocol breaks!

#### 5.4 `internal/conversation` Package (Agent-Neutral Identity + Legacy Alias Bridge)
- Private store at `<MODEX_AGENT_STATE_DIR>/conversations.json` (`0600`, atomic temp-file + rename, bounded max entries, same private-dir checks).
- **Schema:**
  - `Conversation`: `ID` (`"conv_<random>"`), `LegacyID` (e.g. `"oc:<uuid>"`, `"agy:<uuid>"`, or Codex UUID when wrapping an existing/single-runtime thread), `Workspace`, `Title`, `Archived`, `PrimaryRuntime`, `CreatedAt`, `UpdatedAt`, `Executions []ExecutionBinding`.
  - `ExecutionBinding`: `ExecID`, `Runtime`, `NativeID`, `Role` (`"primary"` | `"subagent"` | `"lead"` | `"worker"` | `"reviewer"` | `"deployer"`), `ParentExecID`, `Worktree`, `Status`.
- **Zero-Loss Alias Bridge & Durability:**
  - `EnsureForThread(legacyThreadID, runtime, workspace, title) Conversation` lazily assigns a stable `conv_<id>` to any existing `oc:`/`agy:`/Codex thread on `threads/start`, `threads/list`, or `threads/read`, keeping an in-memory & persisted bidirectional index (`legacyToConv`, `convToLegacy`).
  - **Wire ID Rule (strictly non-breaking):** `<wireID>` remains the existing runtime-scoped ID (`oc:<uuid>`, `agy:<uuid>`, Codex UUID) for **all** single-runtime threads in Stage 2 (including newly created `threads/start` threads). `"conversation_id": "conv_..."` is strictly additive on `threads/list`, `threads/start`, and `threads/read` responses (plus `"executions"` on `threads/read` when multiple executions exist), and `ResolveThreadID(id)` accepts BOTH legacy `<wireID>` and neutral `conv_...` inbound.
  - **Lifecycle sync & retention:** `threads/delete` removes/marks deleted; `threads/archive`/`unarchive`/`rename` update `Archived` & `Title` in `conversations.json`. Capacity cap (`4096` records) prunes oldest deleted/archived entries first and never silently rotates the `conv_<id>` of active unarchived records.
  - **Pure-Codex / Standalone scope:** When `MODEX_AGENT_STATE_DIR == ""` (pure-Codex or standalone `--backend opencode`), `conversation.Store` is nil/disabled and `conversation_id` is omitted.
  - Future **Modex Orchestrator** simply creates a `Conversation` with `N` `ExecutionBinding`s (different runtimes/worktrees) under one `conv_<id>` without migrating identity!

#### 5.5 Minimal Future Seams (`internal/checkpoint` & `internal/preview`)
Strictly `ponytail`-sized interfaces + noop defaults (zero dead UI, zero speculative dependencies):
- **`internal/checkpoint/checkpoint.go`**: `Checkpoint` struct (`ID`, `ConversationID`, `TurnID`, `Runtime`, `Workspace`, `CreatedAt`, `Summary`, `Ref`), `Store` interface (`CaptureBefore`, `CaptureAfter`, `List`, `Restore`), `NoopStore`, and `ExecutionHookAdapter(store)` implementing `execution.TurnHooks`.
- **`internal/preview/preview.go`**: `Target` struct (`ID`, `Workspace`, `URL`, `Label`, `CreatedAt`), `Registry` interface (`Register`, `Unregister`, `List`, `Resolve`), loopback URL validator reusing strict loopback hygiene, and `MemoryRegistry`.

---

### Stage 3 (PR #79): Android Capability-Driven Runtime Model, Unified Execution State & Workspace Shell

#### 5.6 Pure Capability-Driven Runtime Model (`Protocol.kt`, `SessionSettings.kt`, `ModelBrand.kt`, `SessionsScreen.kt`)
- **Remove static runtime whitelists & fast startup discovery:**
  - `Protocol.kt`: Accept any non-blank `backend` with valid string `capabilities` array in `BackendCapabilities.fromReady()`. Parse optional `"runtimes"` array (falling back to `if (runtimeRouting) LEGACY_ROUTED_AGENTS else listOf(backend)` for `v0.1.0-dev.58` hosts and `SharedAgentChatsSmoke`). Store `backendLabel` (preferring `ready` / `agents/list` label, falling back to title-cased ID).
  - `SessionSettings.kt`: Delete `CHAT_AGENT_IDS` filtering in `readChatAgents()`, `modelsListParams()`, `threadsListParams()`, `RuntimeScope`, `RuntimeThreadPages`. `RuntimeThreadPages` initializes from `backendCapabilities.runtimes` (zero 3s stall waiting on `agents/list`) and dynamically absorbs any additional runtime discovered later by `agents/list`. Keep `CODEX_AGENT`, `OPENCODE_AGENT`, `ANTIGRAVITY_AGENT` constants ONLY for legacy-host compatibility translation and `ModelBrand` icon lookup.
- **Unify capabilities (retiring the 8 `agy*` flags):**
  - Replace `agySessionOptions`, `agySessionModes`, `agyAttachments`, `agySteer`, `agyStartOptions`, `agySteerAttachments`, `agyContextUsage`, `agyCommands`, `nativeCommands` with orthogonal generic semantic flags on `BackendCapabilities`:
    - `sessionOptions` (`threads/options` + `threads/options/set` dialect), `sessionModes` (mode selector enabled), `planMode` (`threads/mode` dialect — renders picker sheet automatically whenever `sessionStatus.availableModes.isNotEmpty()`, else `Default`/`Plan` toggle), `startOptions`, `attachments`, `steer`, `steerAttachments`, `contextUsage`, `liveTokenUsage`, `slashCommands`, `goals`, `queuedQuestions`, `replyAsPlan`, `turnModelOverride`, `archivedList`, `customModelInput`, `requiresStartModel`, `providerModelDisambiguation`, `subagents`, `checkpoints`, `previewTunnel`.
  - Keep a single backward-compatible mapping inside `BackendCapabilities.fromReady()` and `runtimeCapabilities()` that maps both new generic host capability strings AND legacy `v0.1.0-dev.58` `antigravity_*` / `native_commands` / omitted-Codex-capabilities fixtures (`AntigravityModeSmoke`, `AntigravityContextSmoke`, `AntigravityAttachmentSmoke`, `NewChatSmoke`) into the generic flags cleanly so host/APK skew and existing instrumentation suites never regress!
  - Host `agents/list` advertises per-runtime generic capabilities cleanly; `ModexViewModel` and `WorkspaceShell` gate every feature strictly on `sessionCapabilities.*` (zero `if (sessionAgent == ANTIGRAVITY_AGENT)` or `if (sessionAgent == OPENCODE_AGENT)` feature switches!).
- **Eliminate prefix sniffing:**
  - `AgentTarget` parses optional `openable: Boolean?` (defaulting to legacy prefix check inside ONE compat helper `legacyCanOpenSubagent(agent, id)` only when host omits `openable`).
  - `ModexNotifier` checks explicit `is_subagent` / `subagent` boolean and `agent` field on push/event payloads, falling back to legacy prefix helper only for older hosts.
  - `SessionsScreen` builds filter chips dynamically from `listOf(ALL_AGENTS to "All") + chatAgents.map { it.id to it.label }`.
  - `ModelBrand.kt` maps known IDs (`codex`, `opencode`, `antigravity`) to brand vectors and falls back to a clean neutral agent icon for any new host runtime (e.g., `claude-code`, `gemini-cli`).

#### 5.7 Unified `ThreadExecution` State & Deleting `waitingForSubagents` (`SessionState.kt`, `ChatWorkspace.kt`, `SessionsScreen.kt`, `ModexViewModel.kt`)
- **Single source of truth in `SessionState.kt`:**
  - Track `executions: Map<String, ThreadExecution>` (persisted via existing `activityJson()` / `activityStartsJson()` encrypted snapshot contract):
    - `turnId: String`, `phase: ExecutionPhase` (`IDLE`, `WORKING`, `WAITING_SUBAGENTS`, `WAITING_DECISION` — unknown non-`"idle"` wire phases safely map to `WORKING`), `startedAtMs: Long?`, `activeSubagents: Int`.
  - `runningThreads: Set<String>` = all thread IDs with `phase != IDLE` (includes BOTH `WORKING` and `WAITING_SUBAGENTS`!).
  - `busy: Boolean` = `executions[selected]?.phase != IDLE`.
  - `executionPhase: ExecutionPhase` = `executions[selected]?.phase ?: IDLE`.
  - `activeTurnStartedAtMs: Long?` = `executions[selected]?.startedAtMs` (preserved across `WORKING` ↔ `WAITING_SUBAGENTS`!).
  - `requestStop()` succeeds whenever `selected` is in `executions` (using `turnId`), so the **red Stop button stays enabled** during `WAITING_SUBAGENTS` and invokes `turn/interrupt` on the host!
  - Handle `thread/execution/updated` event and `execution_phase` field on `threads/read` in `ModexViewModel` → `SessionState`.
- **Delete the `waitingForSubagents` UI band-aid completely:**
  - Remove `waitingForSubagents` and synthetic `ChatEntry(id = "subagent-wait-$selected", ...)` from `ChatWorkspace.kt`!
  - Header & bottom `WorkTimer` simply render the unified active execution: when `busy == true`, show continuous `Working (Xm Ys)` or `Waiting for subagent (Xm Ys)` (when `executionPhase == WAITING_SUBAGENTS`) using the **real** `activeTurnStartedAtMs`!
  - **Fix `SessionsScreen` header leak:** Pass host-level `connectionStatus` (e.g. `Connected · SSH`, `Reconnecting…`, or `${runningThreads.size} running`) to `SessionsScreen`, NEVER the selected chat's per-thread status string!
  - And because `oc modex test` is now in `runningThreads`, **Sessions rows show the blue `Running` indicator** and **Home/Activity counts it** identically to Codex & Antigravity!

#### 5.8 Safe Decomposition of `ChatWorkspace.kt` & `ModexViewModel.kt`
- **Split `ChatWorkspace.kt` (2,185 lines) into 6 focused files (keeping `ChatWorkspace(...)` signature & accessibility semantics 100% preserved):**
  1. `ChatIcons.kt` — `ChatIcon` enum + `ChatGlyph` vector renderer.
  2. `TranscriptDisplay.kt` — `TranscriptDisplayItem`, `buildTranscriptDisplayItems`, pagination & anchor math (`shouldAutoLoadEarlier`, `resolvePrependAnchorTarget`).
  3. `ChatPane.kt` — transcript `LazyColumn`, scroll/auto-follow/older-pagination controller, inline decisions, plan review, plus a clean optional `topAccessory` / `checkpointSlot` for future Checkpoint/Undo bar.
  4. `PromptComposer.kt` — 2-state pill composer, circular Voice/Stop/Send action button, inline command/file/reference popovers, and structured attachment/voice/annotation hook point.
  5. `WorkspaceDialogs.kt` — `NewChatDialog`, unified runtime options/mode sheets, delete/rename/takeover dialogs.
  6. `WorkspaceShell.kt` — compact header, error/usage banners, `WorkspacePane` enum (`CHAT` today; clean seam for future `PREVIEW` / `ORCHESTRATOR` panes in Vibe Code Studio), `SessionsScreen` overlay, `SessionConfigSheet`, and the forwarding `ChatWorkspace(...)` entry point.
- **Modularize `ModexViewModel.kt` (1,893 lines) while preserving reflection test contracts:**
  - Extract pure internal collaborators: `FrameRouter.kt` (RPC response + event dispatch), `RuntimeCatalogStore.kt` (agents/models/thread pages), `SessionControlStore.kt` (status/options/modes/commands/goals/permissions).
  - Keep `ModexViewModel` owning the `by mutableStateOf(...)` state delegates and reflection-accessed fields/methods (`sessions`, `pending`, `config`, `ownedThread`, `historyCache`, `journal`, `key`, `apply`, `invalidateSessionRequests`, `persist`) so all 11 reflection-based `androidTest` suites pass without breakage.

---

## 6. Verification & Delivery Plan

- **Per PR (#77, #78, #79):**
  - TDD unit & `-race` tests covering every new state transition, edge case, security boundary, and backward-compatibility path.
  - Independent read-only `reviewer` (`pro`) audit before merge; all blocking/important findings resolved.
  - Full Go (`umask 022 && go vet ./... && go test -race -count=1 ./...`, `GOOS=windows go build ./...`), 45 Python supervisor tests, Android CI-parity Debug+Release unit tests & lint (without secrets), and **5/5 GitHub Actions CI green** before merge commit onto `main`.
- **Final Release (`v0.1.0-dev.59`, `versionCode = 97`):**
  - Build signed FCM release APK + `modex-host 0.1.0-dev.59` from clean merged `main`, verify with `check_release_code.py`, `verify_release_apk.py`, `aapt2`, isolated Python supervisor suite, and `Pixel_4_XL` emulator (encrypted in-place upgrade `96 → 97` + smoke suites + Firebase cold launch).
  - Tag & publish GitHub Pre-release, atomically install `~/.local/bin/modex-host`, update `WORKPLAN.json` & `PROJECT_STATE.md`, and arm ONE 30-second delayed external restart of `dev.modex.host.service`.

---

## 7. Left to the Builder
- Internal struct/helper names inside private package files beyond the public interfaces pinned above.
- Exact test helper fixtures and mock HTTP/ACP server scaffolding.
- Updating `docs/agents.md`, `docs/architecture.md`, and `docs/roadmap.md` (EN/VI) to reflect the unified architecture and newly recorded future pillars (Vibe Code Studio, visual+voice annotation, Checkpoint/Undo, Modex Orchestrator).
