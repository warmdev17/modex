# Unified Multi-Agent Runtime Architecture Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use `superpowers:executing-plans` or `superpowers:subagent-driven-development` to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Unify OpenCode/Antigravity/Codex execution & subagent lifecycle (fixing missing Running indicator, vanished timer, and missing Stop button when OpenCode waits on subagents), refactor Go host & Android into a pluggable capability-driven runtime architecture, and establish clean seams for Vibe Code Studio, visual+voice annotations, Checkpoint/Undo, and Modex Orchestrator.

**Architecture:** Three staged, independently CI-verified PRs preserving 100% wire and data backward compatibility: (1) `internal/execution` Coordinator + OpenCode unified subagent/timer/interrupt/steer lifecycle + Codex/AGY coordinator wiring; (2) `internal/runtime` Adapter SPI/Registry + `internal/conversation` agent-neutral store with legacy alias bridge + `InputPart`, `internal/checkpoint`, and `internal/preview` seams + `cmd/modex-host` de-duplication; (3) Android pure capability-driven runtime model (`BackendCapabilities`, `RuntimeCatalog`), unified `SessionState.ThreadExecution` (deleting `waitingForSubagents`), `SessionsScreen` header fix, and modular `WorkspaceShell` + `ModexViewModel` collaborator split.

**Tech Stack:** Go 1.24+ (stdlib only), Kotlin / Jetpack Compose / Material3 / Gradle 8.14.3 (`JAVA_HOME=/usr/lib/jvm/java-17-openjdk`), Python `unittest` supervisor harness.

**Spec:** [2026-12-03-unified-runtime-architecture-design.md](../specs/2026-12-03-unified-runtime-architecture-design.md)

## Global Constraints

- All new JSON fields (`execution_phase`, `runtimes`, `conversation_id`, `executions`, `parts`, `openable`, generic capability strings) are strictly additive and optional; legacy `v0.1.0-dev.58` host/APK skew must continue working without error.
- `bridge.DecodeCommand` allowlist, `MaxResponseFrame` (32 MiB), mobile event redaction (`mobileEventParams`), secret suppression (`diagnostic.RPCError`, `service.json` credentials, `CLIRequest`-only `cli/native`), priority out-of-band `turn/interrupt`/`decision/respond`, and Codex-first `client/attached` replay ordering remain intact.
- Empty `MODEX_AGENT_STATE_DIR` falls back to pure-Codex `bridge.ServeEvents` with `conversation.Store` disabled; non-empty enforces `0700` + `checkPrivatePath`.
- Standalone `--backend opencode` and `cmd/modex-host/backend_args_test.go` contracts remain intact; `supervisor.go` keeps emitting all legacy `ready` capability strings alongside additive `"runtimes"`.
- Android preserves `ModexViewModel` Compose `$delegate` fields and reflection-tested fields/methods (`sessions`, `pending`, `config`, `ownedThread`, `historyCache`, `journal`, `key`, `apply`, `invalidateSessionRequests`, `persist`) and preserves `ChatWorkspace(...)` signature & accessibility labels.
- Go tests run with `umask 022 && go vet ./... && go test -race -count=1 ./...` + `GOOS=windows go build ./...`; Android runs with `JAVA_HOME=/usr/lib/jvm/java-17-openjdk` without `google-services.json`.

## Review Focus

1. **OpenCode parent-idle + fast child-to-parent callback race:** Parent emits `session.idle` while child is busy, child completes 500ms later and wakes parent asynchronously — Coordinator must keep ONE continuous active execution + timer (never prematurely emitting `turn/completed` during the grace window) and still emit `turn/completed` if parent never wakes up. *(Pinned in Task 2)*
2. **Post-restart OpenCode `oc-subwait:*` interrupt & steer:** Host restarts while parent is idle and a child is busy; Android reopens chat, sees `active_turn = true` + `execution_phase = "waiting_subagents"` + valid `active_turn_elapsed_ms`, taps Stop (cancels busy child + settles parent) or sends steer (delivers normal prompt without `delivery: "steer"` and re-hydrates `Synthesizer`). *(Pinned in Task 3)*
3. **Decision resolution while subagents still run:** A pending decision transitions `Coordinator` to `waiting_decision`, then resolves while subagents are still busy — `Coordinator` must restore `waiting_subagents` (not `idle` or `working`), and Android must keep `busy == true` on unknown non-`"idle"` phases. *(Pinned in Task 1 & Task 9)*
4. **Legacy `v0.1.0-dev.58` skew & reflection fixtures:** New Android APK connecting to an old `v0.1.0-dev.58` host (omitting `"runtimes"`, omitting per-agent generic capabilities, emitting only legacy `antigravity_*` on `codex`) and existing `Antigravity*Smoke`/`SharedAgentChatsSmoke` reflection tests must still work identically. *(Pinned in Task 8)*
5. **`conversations.json` durability & symlink/permission safety:** Neutral `conv_<id>` bindings must survive restarts without silent rotation for active threads, synchronize `delete`/`archive`/`rename`, reject unsafe/symlinked state dirs, and never leak credentials or break existing `oc:`/`agy:`/Codex thread IDs. *(Pinned in Task 6)*

---

## Stage 1 (PR #77): Unified Execution Coordinator & OpenCode Subagent Parity

### Task 1: Create `internal/execution` Coordinator, Hooks & Read Annotation Helpers

**Files:**
- Create: `internal/execution/coordinator.go`
- Test: `internal/execution/coordinator_test.go`

**Interfaces:**
- Produces:
  - `type Phase string` (`PhaseIdle`, `PhaseWorking`, `PhaseWaitingSubagents`, `PhaseWaitingDecision`)
  - `type Snapshot struct { ThreadID, Runtime, TurnID string; Phase Phase; StartedAt time.Time; ActiveSubagents int; ActiveChildIDs []string; PendingDecisions int }`
  - `type TurnEvent struct { ThreadID, ConversationID, Runtime, TurnID, Workspace, Status string }`
  - `type TurnHooks interface { BeforeTurnStart(context.Context, TurnEvent) error; AfterTurnComplete(context.Context, TurnEvent) }`
  - `type ConcurrencyPolicy interface { AllowStart(ctx context.Context, runtime, threadID string, activeCount int) error }`
  - `type Coordinator struct` with `NewCoordinator(opts ...Option) *Coordinator`, `CheckAndBeforeStart(ctx, ev) error`, `Start(threadID, runtime, turnID string, startedAt time.Time) Snapshot`, `SetParentBusy(threadID string, busy bool) (Snapshot, bool)`, `SetActiveSubagents(threadID string, childIDs []string) (Snapshot, bool)`, `SetPendingDecisions(threadID string, count int) (Snapshot, bool)`, `Complete(threadID, turnID, status string) (Snapshot, bool)`, `Snapshot(threadID string) (Snapshot, bool)`, `ActiveIDs() []string`, `ActiveCount() int`
  - `func AnnotateReadResult(result map[string]any, active bool, turnID string, elapsedMs *int64, phase Phase)`
  - `func ExecutionUpdatedParams(threadID string, snap Snapshot, now time.Time) map[string]any`

- [ ] **Step 1: Write failing tests in `internal/execution/coordinator_test.go`**
  - `TestCoordinatorPhaseTransitionsAndDecisionRestore`: `Start` -> `working`, `SetActiveSubagents(["c1"])` + `SetParentBusy(false)` -> `waiting_subagents`, `SetPendingDecisions(1)` -> `waiting_decision`, `SetPendingDecisions(0)` -> restores `waiting_subagents`, `SetActiveSubagents(nil)` -> `idle` (until explicit `Complete` preserves/clears cleanly).
  - `TestCoordinatorBeforeStartPolicyAndHooks`: verifies `ConcurrencyPolicy.AllowStart` and `TurnHooks.BeforeTurnStart` errors abort before `Start`, and `Complete` triggers `AfterTurnComplete`.
  - `TestCoordinatorConcurrentAccess`: `-race` stress test across 16 goroutines reading/updating/completing snapshots.
  - `TestAnnotateReadResult`: verifies `active_turn`, `active_turn_id`, `active_turn_elapsed_ms`, and `execution_phase` normalization.
- [ ] **Step 2: Run `go test -race ./internal/execution/...` and verify FAIL**
- [ ] **Step 3: Implement `internal/execution/coordinator.go`**
- [ ] **Step 4: Run `go test -race -count=1 ./internal/execution/...` and verify PASS**
- [ ] **Step 5: Commit `feat(execution): add unified cross-runtime execution coordinator and turn hooks`**

---

### Task 2: Hold OpenCode Parent Turn Open While Subagents Run (`events.go`, `sse.go`, `subagents.go`)

**Files:**
- Modify: `internal/opencode/events.go` (`turnState`, `Synthesizer` waiting-subagent state, grace completion, wake-up transition back to `working`)
- Modify: `internal/opencode/sse.go` (`Stream.poll`, `reconcileWakeSession`, child-busy check before parent idle completion)
- Modify: `internal/opencode/subagents.go` (`reconcileSubagents`, `projectSubagentHistoryEntries` stamping `"openable": true` & `turn_id`)
- Test: `internal/opencode/subagents_test.go`, `internal/opencode/turn_contract_test.go`

**Interfaces:**
- Consumes: `internal/execution.Coordinator`, `execution.Phase*`, `execution.ExecutionUpdatedParams`
- Produces:
  - `Synthesizer.SetWaitingSubagents(sessionID string, childIDs []string) (turnID string, changed bool, snap execution.Snapshot)`
  - `Synthesizer.ResumeFromSubagentWait(sessionID string) (turnID string, resumed bool)`
  - `Synthesizer.WaitingSubagents(sessionID string) (turnID string, waiting bool)`
  - `Synthesizer.SetSubagentSettleGrace(d time.Duration)` (default `2s`, configurable in tests)
  - `Stream.SetExecutionCoordinator(c *execution.Coordinator)`

- [ ] **Step 1: Write failing tests in `internal/opencode/subagents_test.go`**
  - `TestParentIdleWithBusySubagentStaysActiveAndEmitsWaitingPhase`: parent hits `session.idle` while child is busy -> NO `turn/completed` emitted, emits `thread/execution/updated` with `phase: "waiting_subagents"`, `activeSubagents: 1`, `elapsedMs >= 0`; `ActiveTurn` stays true with original `turnID` & `startedAt`.
  - `TestSubagentCompletesAndParentWakesUpContinuously`: child completes -> within grace window parent becomes busy again -> transitions back to `phase: "working"` under the **same** `turnID` & `startedAt` (zero premature `turn/completed`, no fake `oc-wake:` split), then emits single `turn/completed` once resumed parent goes idle with 0 busy children.
  - `TestSubagentCompletesAndParentStaysIdleFinishesTurnAfterGrace`: child completes and parent stays idle -> after settle grace, emits parent `turn/completed` with original `turnID` and total elapsed `durationMs`.
  - `TestProjectedSubagentEntriesIncludeOpenableAndTurnID`: verifies `"openable": true`, `"live": true`, and `"turn_id"` on active subagent history entries.
- [ ] **Step 2: Run targeted tests and verify FAIL**
- [ ] **Step 3: Implement unified waiting-subagent hold, grace settle, wake-up continuation, and `execution.Coordinator` updates in `events.go`, `sse.go`, `subagents.go`**
- [ ] **Step 4: Run `umask 022 && go test -race -count=1 ./internal/opencode/...` and verify PASS**
- [ ] **Step 5: Commit `fix(opencode): keep parent turn active with continuous timer while subagents run`**

---

### Task 3: OpenCode `threads/read`, `turn/interrupt` (Parent + Children) & `turn/steer` While Waiting on Subagents

**Files:**
- Modify: `internal/opencode/server.go` (`threads/read` active-subagent promotion + elapsed calculation + `execution_phase`, `turn/steer` while waiting on subagents)
- Modify: `internal/opencode/events.go` (`InterruptTurn` cancelling parent + active same-workspace child sessions)
- Modify: `internal/opencode/router.go` (allow `turn/steer` & `turn/interrupt` when parent is in `waiting_subagents` or post-restart `oc-subwait:*`, wire `execution.Coordinator` & `TurnHooks`)
- Modify: `cmd/modex-host/opencode_serve.go` (align standalone `turn/steer` & `turn/interrupt` with shared helpers)
- Test: `internal/opencode/subagents_test.go`, `internal/opencode/turn_contract_test.go`

**Interfaces:**
- Consumes: `internal/execution.Coordinator`, `execution.AnnotateReadResult`
- Produces:
  - `opencode.InterruptTurn` cancelling parent + busy child sessions
  - `threads/read` returning `active_turn: true`, stable `active_turn_id` (`<turnID>` or `oc-subwait:<earliestBusyChildCreated>`), continuous `active_turn_elapsed_ms`, and `execution_phase: "waiting_subagents"`

- [ ] **Step 1: Write failing tests in `internal/opencode/subagents_test.go` & `turn_contract_test.go`**
  - `TestThreadsReadPostRestartBusySubagentReturnsActiveWaitingPhaseAndElapsed`: simulates host restart (untracked `Synthesizer`) where parent is idle and 1 child is busy -> `threads/read` returns `active_turn: true`, stable `active_turn_id`, `active_turn_elapsed_ms >= 0`, `execution_phase: "waiting_subagents"`, and child `agent_activity` with `openable: true`, `live: true`.
  - `TestTurnInterruptDuringWaitingSubagentsCancelsParentAndBusyChildren`: calls `turn/interrupt` during both tracked `waiting_subagents` and post-restart `oc-subwait:*` -> verifies `POST /api/session/{childID}/interrupt` is invoked for every busy child, parent turn completes as `"interrupted"`, and `watchParents` clears cleanly.
  - `TestTurnSteerDuringWaitingSubagentsDeliversPromptWithoutSteerDelivery`: calls `turn/steer` while parent is idle waiting on busy subagent (both tracked and post-restart) -> sends prompt WITHOUT `"delivery": "steer"`, re-hydrates `Synthesizer`, transitions `waiting_subagents -> working` under same turn ID.
- [ ] **Step 2: Run targeted tests and verify FAIL**
- [ ] **Step 3: Implement `threads/read` promotion, parent+child `InterruptTurn`, and waiting-subagent `turn/steer` in `server.go`, `events.go`, `router.go`, `opencode_serve.go`**
- [ ] **Step 4: Run `umask 022 && go test -race -count=1 ./internal/opencode/... ./cmd/modex-host/...` and verify PASS**
- [ ] **Step 5: Commit `fix(opencode): unify threads/read, child-cancelling interrupt, and steer during subagent wait`**

---

### Task 4: Wire `execution.Coordinator`, `openable` Metadata & Codex `force_reload` Normalization

**Files:**
- Modify: `internal/bridge/server.go` (accept optional `force_reload: bool` on Codex `threads/status`, stamp `execution_phase` via `execution.AnnotateReadResult`)
- Modify: `internal/bridge/agent_activity.go` (stamp `"openable": true` on Codex subagent targets)
- Modify: `internal/antigravity/router.go` & `internal/antigravity/subagents.go` (wire optional `execution.Coordinator`, stamp `execution_phase` via `execution.AnnotateReadResult`, stamp `"openable": true` on `agy-sub:` targets, include `"turn": {"id": turn}` alongside `"turnId": turn` on `turn/steer`)
- Modify: `cmd/modex-host/agent_chat.go`, `cmd/modex-host/shared_bridge.go`, `cmd/modex-host/serve.go` (construct shared `execution.Coordinator` and observe Codex `turn/started`, `turn/completed`, `decision/required`, `decision/resolved`)
- Test: `internal/bridge/turn_notice_test.go`, `internal/antigravity/router_test.go`, `cmd/modex-host/agent_chat_test.go`

- [ ] **Step 1: Write failing tests covering Codex `threads/status(force_reload: true)`, `execution_phase` across Codex/AGY/OC `threads/read`, `"openable": true` on AGY & Codex subagents, and shared `Coordinator` tracking across `shared_bridge`**
- [ ] **Step 2: Run targeted tests and verify FAIL**
- [ ] **Step 3: Implement coordinator wiring, `openable` tagging, and `force_reload`/`turn/steer` normalizations**
- [ ] **Step 4: Run full Go `-race` (13+ packages), `GOOS=windows go build ./...`, 45 Python supervisor tests, independent `pro` review, open PR #77, verify 5/5 CI green, and merge onto `main`**

---

## Stage 2 (PR #78): Pluggable Go Runtime SPI, Neutral Conversation Store & Future Seams

### Task 5: Create `internal/runtime` SPI, `InputPart` Seam, `internal/checkpoint` & `internal/preview`

**Files:**
- Create: `internal/runtime/adapter.go` (`Descriptor`, `Adapter`, optional `NativeCLIAdapter`/`SSHContextAdapter`/`LegacyAppendAdapter`, `Registry`)
- Create: `internal/runtime/input.go` (`InputPart`, `NormalizedRect`, `ParsePromptInput`, `LowerPartsToLegacy`)
- Create: `internal/checkpoint/checkpoint.go` (`Checkpoint`, `Store`, `NoopStore`, `ExecutionHooks`)
- Create: `internal/preview/preview.go` (`Target`, `Registry`, `MemoryRegistry`, loopback URL validation)
- Test: `internal/runtime/registry_test.go`, `internal/runtime/input_test.go`, `internal/checkpoint/checkpoint_test.go`, `internal/preview/preview_test.go`

**Interfaces:**
- Produces:
  - `runtime.Registry` (`Register`, `Adapters`, `ByID`, `ForThread`, `ForDecision`, `IsSubagent`, `InferAgent`, `AttachOrdered`, `RuntimeIDs`)
  - `runtime.ParsePromptInput(params map[string]json.RawMessage) ([]InputPart, error)` and `LowerPartsToLegacy(parts []InputPart) (text string, attachments []map[string]any, references []json.RawMessage)`
  - `checkpoint.ExecutionHooks(store Store) execution.TurnHooks`
  - `preview.NewMemoryRegistry() *MemoryRegistry`

- [ ] **Step 1: Write failing unit tests for `runtime.Registry` (dynamic adapter lookup, attach ordering, subagent/agent inference), `InputPart` parsing/lowering (text + annotation normalized bounds + voice note + size/count validation), `checkpoint.ExecutionHooks`, and `preview.MemoryRegistry` (loopback-only URL guard)**
- [ ] **Step 2: Run tests and verify FAIL**
- [ ] **Step 3: Implement `internal/runtime`, `internal/checkpoint`, and `internal/preview`**
- [ ] **Step 4: Run `umask 022 && go test -race -count=1 ./internal/runtime/... ./internal/checkpoint/... ./internal/preview/...` and verify PASS**
- [ ] **Step 5: Commit `feat(runtime): add pluggable runtime SPI, multimodal InputPart, checkpoint and preview seams`**

---

### Task 6: Create `internal/conversation` Agent-Neutral Store with Zero-Loss Legacy Alias Bridge

**Files:**
- Create: `internal/conversation/store.go`
- Test: `internal/conversation/store_test.go`

**Interfaces:**
- Produces:
  - `type ExecutionBinding struct { ExecID, Runtime, NativeID, Role, ParentExecID, Worktree, Status string }`
  - `type Conversation struct { ID, LegacyID, Workspace, Title, PrimaryRuntime string; Archived bool; CreatedAt, UpdatedAt int64; Executions []ExecutionBinding }`
  - `type Store struct` with `Open(stateDir string) (*Store, error)`, `EnsureForThread(legacyID, runtimeID, workspace, title string) Conversation`, `ResolveThreadID(id string) (wireID string, conv Conversation, ok bool)`, `UpdateMetadata(id, title string, archived *bool)`, `Delete(id string)`, `BindExecution(convID string, binding ExecutionBinding) error`

- [ ] **Step 1: Write failing tests in `internal/conversation/store_test.go`**
  - `TestEnsureAndResolveBidirectionalAliasPersistence`: verifies `oc:<id>`/`agy:<id>`/Codex UUID get stable `conv_<hex>` across reload, `ResolveThreadID` resolves both legacy and neutral IDs, file mode is `0600`.
  - `TestLifecycleSyncAndRetentionCap`: verifies `rename`/`archive`/`delete` sync, capacity cap prunes oldest deleted/archived records first and never rotates active unarchived `conv_<id>`.
  - `TestRejectsUnsafeSymlinkPath`: verifies private-dir & non-symlink safety.
- [ ] **Step 2: Run tests and verify FAIL**
- [ ] **Step 3: Implement `internal/conversation/store.go`**
- [ ] **Step 4: Run `umask 022 && go test -race -count=1 ./internal/conversation/...` and verify PASS**
- [ ] **Step 5: Commit `feat(conversation): add agent-neutral conversation store with legacy alias bridge`**

---

### Task 7: Wire Adapters, `runtime_catalog.go`, `agent_chat.go`, `supervisor.go`, `push.go`, & CLI Picker to `runtime.Registry`

**Files:**
- Create: `cmd/modex-host/runtime_catalog.go` (single source of truth for registered runtime IDs, generic capabilities, and legacy `ready` capability lists)
- Create: `cmd/modex-host/runtime_adapters.go` (thin `codexAdapter`, `antigravityAdapter`, `opencodeAdapter` implementing `runtime.Adapter`)
- Modify: `cmd/modex-host/agent_chat.go` (replace hardcoded provider switches with `runtime.Registry` dispatch + `conversation.Store` additive `"conversation_id"` + inbound `ResolveThreadID` + `InputPart` lowering on `turn/start`/`turn/steer`)
- Modify: `cmd/modex-host/supervisor.go` (add `"runtimes"` from `runtimeCatalogIDs` to `ready` frame while preserving every legacy capability string)
- Modify: `cmd/modex-host/push.go` (replace hardcoded `agy-sub:`/`oc-sub:` & `inferAgent` switches with registry helper, preserving fallback)
- Modify: `cmd/modex-host/cli_picker.go`, `cmd/modex-host/shared_cli_unix.go`, `cmd/modex-host/cli_runtime_chat.go` (delegate metadata/validation to `runtime_catalog.go`)
- Modify: `internal/antigravity/router.go`, `internal/opencode/router.go` (advertise canonical generic capability strings in `Readiness`)
- Test: `cmd/modex-host/agent_chat_test.go`, `cmd/modex-host/supervisor_test.go`, `cmd/modex-host/push_test.go`, `cmd/modex-host/backend_args_test.go`

- [ ] **Step 1: Write failing tests proving (a) registering a synthetic 4th dummy `runtime.Adapter` works end-to-end across `agents/list`, `threads/list`, `models/list`, `threads/start`, `turn/start` (including `parts` annotation lowering), `push`, and `conversation_id` aliasing with ZERO edits to `agent_chat.go`; (b) `ready` frame emits `"runtimes"` AND preserves all legacy capabilities; (c) `MODEX_AGENT_STATE_DIR == ""` disables `conversation.Store`**
- [ ] **Step 2: Run tests and verify FAIL**
- [ ] **Step 3: Implement `runtime_catalog.go`, `runtime_adapters.go`, and migrate `agent_chat.go`, `supervisor.go`, `push.go`, CLI files**
- [ ] **Step 4: Run full Go `-race`, `GOOS=windows go build ./...`, 45 Python supervisor tests (verifying legacy `ready` assertions pass!), independent `pro` review, open PR #78, verify 5/5 CI green, and merge onto `main`**

---

## Stage 3 (PR #79): Android Capability-Driven Runtime Model, Unified Execution State & Workspace Shell

### Task 8: Pure Capability-Driven `BackendCapabilities` & `RuntimeCatalog` (`Protocol.kt`, `SessionSettings.kt`, `ModelBrand.kt`, `SessionsScreen.kt`, `ModexNotifier.kt`)

**Files:**
- Modify: `android/app/src/main/java/dev/modex/Protocol.kt` (accept any non-blank `backend`, parse `"runtimes"`, replace 8 `agy*` flags with generic semantic capability flags + legacy-host compat mapping in `fromReady()`)
- Modify: `android/app/src/main/java/dev/modex/SessionSettings.kt` (remove `CHAT_AGENT_IDS` filtering, dynamic `RuntimeThreadPages` initialized from `backendCapabilities.runtimes` with legacy fallback, centralize legacy compat capability inference & prefix fallback in one helper)
- Modify: `android/app/src/main/java/dev/modex/AgentActivity.kt` (parse `openable: Boolean?` on `AgentTarget`, use capability instead of hardcoded agent check in `showAgentActivityButton` & `canOpenAgentConversation`)
- Modify: `android/app/src/main/java/dev/modex/ModexNotifier.kt` (prefer explicit `is_subagent`/`subagent` & `agent` fields over prefix sniffing; generic label formatting for unknown runtimes)
- Modify: `android/app/src/main/java/dev/modex/ModelBrand.kt` (add neutral fallback glyph for unknown future runtime IDs)
- Modify: `android/app/src/main/java/dev/modex/SessionsScreen.kt` (build filter chips dynamically from `chatAgents`)
- Test: `android/app/src/test/java/dev/modex/ProtocolTest.kt`, `SharedAgentChatsTest.kt`, `AgentActivityTest.kt`, `ModexNotifierTest.kt`

- [ ] **Step 1: Write failing JVM unit tests**
  - `readChatAgentsAcceptsUnknownFutureRuntime`: synthetic `"claude-code"` with generic capabilities passes `readChatAgents`, populates `RuntimeThreadPages`, builds `threadsListParams`/`modelsListParams`/`newThreadParams`/`turnStartParams`, and enables capabilities strictly from advertised strings.
  - `legacyDev58HostSkewPreservesAllCodexAgyOpenCodeCapabilities`: feeds exact `v0.1.0-dev.58` `ready` + `agents/list` payloads (no `"runtimes"`, legacy `antigravity_*` on `codex`, omitted capabilities on `codex`) and verifies identical resolved `BackendCapabilities`.
  - `agentTargetHonorsExplicitOpenableWithoutPrefixSniffing` and `notifierHonorsExplicitSubagentFlag`.
- [ ] **Step 2: Run `./gradlew :app:testDebugUnitTest` and verify FAIL**
- [ ] **Step 3: Implement capability-driven `Protocol.kt`, `SessionSettings.kt`, `AgentActivity.kt`, `ModexNotifier.kt`, `ModelBrand.kt`, `SessionsScreen.kt`**
- [ ] **Step 4: Run `JAVA_HOME=/usr/lib/jvm/java-17-openjdk ./gradlew --no-daemon :app:testDebugUnitTest` and verify PASS**
- [ ] **Step 5: Commit `refactor(android): replace hardcoded agent whitelists and agy flags with capability-driven runtime catalog`**

---

### Task 9: Unified `SessionState.ThreadExecution`, Delete `waitingForSubagents` & Fix `SessionsScreen` Header

**Files:**
- Modify: `android/app/src/main/java/dev/modex/SessionState.kt` (`ExecutionPhase`, `ThreadExecution`, `executionPhase`, `activeSubagents`, `runningThreads`, `busy`, `requestStop()`, `updateExecution(...)`, `loadHistory`/`reconcileActivity` phase support)
- Modify: `android/app/src/main/java/dev/modex/ModexViewModel.kt` (handle `thread/execution/updated`, parse `execution_phase` on `threads/read`, remove agent-name switches in `send()`, `refreshSessionStatus()`, `changeSessionMode()`, `respondPlan()`, `refreshGoal()`, `thread/tokenUsage/updated`, `thread/settings/updated`, routing purely by `sessionCapabilities`)
- Modify: `android/app/src/main/java/dev/modex/SessionsScreen.kt` (accept host-level `connectionStatus` independent of selected chat's per-thread status)
- Modify: `android/app/src/main/java/dev/modex/ChatWorkspace.kt` (delete `waitingForSubagents` & synthetic `ChatEntry("subagent-wait-...")`; render unified `busy` timer with `Working` / `Waiting for subagent` / `Waiting for approval` label + active red Stop button; pass host-level `connectionStatus` to `SessionsScreen`)
- Test: `android/app/src/test/java/dev/modex/SessionStateTest.kt`, `ModexViewModelTest` / `SessionStatusTest.kt`

- [ ] **Step 1: Write failing JVM unit tests in `SessionStateTest.kt`**
  - `waitingSubagentsKeepsThreadRunningPreservesTimerAndAllowsStop`: `turn/started` -> `thread/execution/updated(phase="waiting_subagents", activeSubagents=1)` -> `busy == true`, `id in runningThreads`, `activeTurnStartedAtMs` preserved, `requestStop()` returns valid stop target!
  - `unknownNonIdleExecutionPhaseStaysBusy`: future phase string maps safely to `WORKING` (`busy == true`).
  - `loadHistoryWithWaitingSubagentsRestoresRunningAndElapsedMs`: `threads/read` with `active_turn = true`, `execution_phase = "waiting_subagents"`, `active_turn_elapsed_ms = 45000` -> `busy == true`, `id in runningThreads`, `activeTurnStartedAtMs` matches elapsed!
- [ ] **Step 2: Run `./gradlew :app:testDebugUnitTest` and verify FAIL**
- [ ] **Step 3: Implement unified `ThreadExecution` in `SessionState.kt`, wire `ModexViewModel.kt`, delete `waitingForSubagents` from `ChatWorkspace.kt`, decouple `SessionsScreen` header status**
- [ ] **Step 4: Run `JAVA_HOME=/usr/lib/jvm/java-17-openjdk ./gradlew --no-daemon :app:testDebugUnitTest` and verify PASS**
- [ ] **Step 5: Commit `fix(android): unify active execution state for subagent waiting, timer, Stop, and Sessions header`**

---

### Task 10: Decompose `ChatWorkspace.kt` into `WorkspaceShell` + Focused Panes & Extract `ModexViewModel` Collaborators

**Files:**
- Create: `android/app/src/main/java/dev/modex/ChatIcons.kt`
- Create: `android/app/src/main/java/dev/modex/TranscriptDisplay.kt`
- Create: `android/app/src/main/java/dev/modex/ChatPane.kt`
- Create: `android/app/src/main/java/dev/modex/PromptComposer.kt`
- Create: `android/app/src/main/java/dev/modex/WorkspaceDialogs.kt`
- Create: `android/app/src/main/java/dev/modex/WorkspaceShell.kt` (`WorkspacePane` enum seam for future `PREVIEW` / `ORCHESTRATOR` panes)
- Create: `android/app/src/main/java/dev/modex/FrameRouter.kt` (typed RPC response & event dispatch extracted from `ModexViewModel.apply`)
- Modify: `android/app/src/main/java/dev/modex/ChatWorkspace.kt` (slim forwarding facade preserving exact signature & accessibility semantics)
- Modify: `android/app/src/main/java/dev/modex/ModexViewModel.kt` (delegate frame dispatch to `FrameRouter` while keeping all Compose `$delegate` properties & reflection-tested fields/methods intact)
- Modify: `android/app/src/main/java/dev/modex/ModexSheets.kt` (replace `agentId == OPENCODE_AGENT` with `availableModes.isNotEmpty()`)
- Modify: `android/app/src/androidTest/java/dev/modex/AgentActivitySmoke.kt` (update legacy line 197 `"Send message"` -> `"Voice input"` for empty idle composer so full smoke passes green)
- Test: Full `:app:testDebugUnitTest :app:testReleaseUnitTest :app:lintDebug :app:lintRelease :app:assembleDebug :app:assembleDebugAndroidTest`

- [ ] **Step 1: Verify baseline unit & debug androidTest compilation before moving code**
- [ ] **Step 2: Extract `ChatIcons.kt`, `TranscriptDisplay.kt`, `ChatPane.kt`, `PromptComposer.kt`, `WorkspaceDialogs.kt`, `WorkspaceShell.kt` keeping `ChatWorkspace(...)` signature identical**
- [ ] **Step 3: Extract `FrameRouter.kt` from `ModexViewModel.kt` preserving all reflection-targeted fields & methods**
- [ ] **Step 4: Run full Android Debug+Release unit tests, lint (0 errors), `assembleDebugAndroidTest`, independent `pro` review, open PR #79, verify 5/5 CI green, and merge onto `main`**

---

## Final Release Gate (`v0.1.0-dev.59`, `versionCode = 97`)

- [ ] Update `docs/agents.md`, `docs/architecture.md`, `docs/roadmap.md` (EN/VI) with unified runtime architecture & recorded future pillars (Vibe Code Studio, visual+voice annotation, Checkpoint/Undo, Modex Orchestrator).
- [ ] Build signed FCM release APK `v0.1.0-dev.59` (`versionCode = 97`) & `modex-host 0.1.0-dev.59` from clean merged `main`.
- [ ] Verify `check_release_code.py`, `verify_release_apk.py`, `aapt2` (`modex-cloud-fcm`), 45/45 isolated Python supervisor tests, `Pixel_4_XL` emulator (`96 -> 97` encrypted upgrade, `account-tab`, `auto-follow`, `history-scroll`, `shared-agent-chats`, `agent-activity`, Firebase cold launch).
- [ ] Tag & publish GitHub Pre-release `v0.1.0-dev.59`, atomically install `~/.local/bin/modex-host`, update `WORKPLAN.json` & `PROJECT_STATE.md`, and arm ONE 30-second delayed external restart of `dev.modex.host.service`.
