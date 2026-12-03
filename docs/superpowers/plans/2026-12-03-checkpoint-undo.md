# Agent-Neutral Checkpoint / Undo Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver automatic pre-turn workspace snapshots and safe, previewable, reversible file restoration across Codex, Antigravity, and OpenCode from Android, while moving new standalone chats to Modex's own `~/Documents/Modex` directory.

**Architecture:** `modex-host` owns an isolated bare shadow Git repository per canonical project workspace under `<agentStateDir>/checkpoints/repos/<hash>.git` (`0700`) plus an atomic `0600` metadata ledger (`index.json`) and per-checkpoint skipped-large-file sidecars. Pre-turn hooks run outside global backend dispatch locks across Codex (`internal/bridge/server.go`), Antigravity (`internal/antigravity/router.go`), and OpenCode (`internal/opencode/router.go`); `checkpoints/{list,preview,restore}` RPCs route centrally in `cmd/modex-host/agent_chat.go` and power Android's `CheckpointsSheet` + `checkpointSlot` undo banner.

**Tech Stack:** Go (`os/exec` git CLI, `encoding/json`, `crypto/sha256`, `sync`), Kotlin + Jetpack Compose Material 3 (Catppuccin Mocha), JUnit 4, Android Instrumentation (`TransportSmoke`).

**Spec:** [docs/superpowers/specs/2026-12-03-checkpoint-undo-design.md](../specs/2026-12-03-checkpoint-undo-design.md)

## Global Constraints
- Never touch or mutate the user's `.git/HEAD`, `.git/index`, `.git/refs`, `git stash`, or commit history.
- Works identically on Git repositories, Git worktrees, and non-Git directories; skips embedded sub-repositories (`subrepo/.git`) wholesale.
- Captures before turns are best-effort with an `8s` timeout and MUST NEVER block or fail `turn/start`.
- Standalone workspaces (`~/Documents/Modex` and legacy `~/Documents/Codex`) never capture or restore checkpoints; new `standalone: true` chats create & use `~/Documents/Modex` (`0700`) while existing `~/Documents/Codex` chats remain readable.
- Individual files `> 10 MiB` (`10 * 1024 * 1024` bytes) are excluded from snapshots, recorded in full in `<shadow>.git/modex-skipped/<id>.nul`, never deleted on restore, and never silently overwritten without backup (`large_file_conflict`).
- Keep at most `50` checkpoints per canonical workspace (`maxCheckpointsPerWorkspace = 50`).
- `checkpoints/restore` refuses whenever any active execution in `execution.Coordinator` shares the same canonical workspace (`workspace_busy`), whenever the target thread has pending decisions, or for read-only subagent IDs (`catalogIsSubagent`).
- Always save a `pre_restore` safety checkpoint before mutating any file on disk (skip creating a duplicate backup when `currentTree == targetTree`).
- Standalone legacy `--backend opencode` (`cmd/modex-host/opencode_serve.go`) omits `"checkpoints"` in v1.
- Android UI follows `AGENTS.md`: compact `titleMedium` headers (48–56 dp), Catppuccin Mocha + blue accent, restrained corner radii, zero unguarded `JSONObject.get*` calls on host payloads.
- All Go tests run with `umask 022` and `-race`; Android Gradle runs with `JAVA_HOME=/usr/lib/jvm/java-17-openjdk`.

## Review Focus
1. **File grows past `10 MiB` after checkpoint capture (boundary crossing):** A tracked/non-ignored file was `1 KiB` at checkpoint time and grew to `12 MiB` before restore; `pre_restore` excludes it, so `PreviewRestore` must flag `large_file_conflict` and `Restore` must refuse cleanly with zero disk writes instead of clobbering the unbacked-up `12 MiB` file. (Pinned in Task 2.)
2. **Symlink / file-vs-directory type swap (`T` status) & newly-emptied nested directories:** A turn replaces a symlink with a regular file (or adds `a/b/c.txt` inside a new directory, or adds `a/ignored.log` beside `a/new.txt`); restore must replace the type swap cleanly, delete `a/new.txt`, remove empty `a/b/`, and preserve `a/` when it still holds `a/ignored.log`. (Pinned in Task 2.)
3. **Concurrent turn in another runtime on the SAME canonical workspace (including via symlinked workspace path):** Thread A (Codex) is running in `/real/repo` while user calls `checkpoints/restore` on Thread B (OpenCode) opened via `/symlink-to-repo`; `ActiveInWorkspace` must canonicalize paths and reject with `workspace_busy`. (Pinned in Task 3.)
4. **Malformed or stale checkpoint payloads/responses on Android:** Switching sessions mid-flight while `checkpoints/list` or `checkpoints/preview` is in flight, or receiving `JSONObject.NULL` / missing fields in `thread/checkpoint/created`, must never crash or show Thread A's checkpoints under Thread B. (Pinned in Task 4 & Task 5.)
5. **Backwards compatibility with older `v0.1.0-dev.60` host & missing `git`:** Hosts omitting `"checkpoints"` from `ready` capabilities must hide the Checkpoints row in `SessionConfigSheet`, block `checkpoints/*` via `BackendCapabilities.supports`, and keep all existing supervisor capability tests green. (Pinned in Task 3 & Task 4.)

---

### Task 1: Agent-Neutral Standalone Directory (`~/Documents/Modex`) & `execution.Coordinator` Workspace Queries

**Files:**
- Create: `internal/hoststate/standalone.go`
- Create: `internal/hoststate/standalone_test.go`
- Modify: `internal/bridge/server.go:246-262`
- Modify: `internal/bridge/project_create_test.go:80-115`
- Modify: `internal/antigravity/router.go:1210-1230`
- Modify: `internal/opencode/router.go:605-625`
- Modify: `internal/opencode/server.go:295-315`
- Modify: `internal/opencode/server_test.go:165-190`
- Modify: `internal/execution/coordinator.go:33-42,358-408`
- Modify: `internal/execution/coordinator_test.go`

**Interfaces:**
- Produces in `internal/hoststate`:
  - `func StandaloneDir() (string, error)` → `filepath.Join(home, "Documents", "Modex")`
  - `func LegacyStandaloneDir() (string, error)` → `filepath.Join(home, "Documents", "Codex")`
  - `func CanonicalPath(path string) (string, error)` → cleaned absolute symlink-resolved path (falls back to `filepath.Clean(abs)` if leaf doesn't exist yet)
  - `func IsStandaloneWorkspace(path string) bool` → matches either canonical `~/Documents/Modex` or canonical `~/Documents/Codex`
- Produces in `internal/execution`:
  - `TurnEvent.Summary string` (additive field)
  - `func (c *Coordinator) ActiveInWorkspace(workspace string) (Snapshot, bool)` (canonicalizes both stored `rec.workspace` and argument `workspace`, returns active non-idle snapshot if any matches)
  - `func (c *Coordinator) CheckConcurrency(ctx context.Context, runtime, threadID string) error` & `func (c *Coordinator) NotifyBeforeStart(ctx context.Context, ev TurnEvent) error` (so Codex can run `NotifyBeforeStart` outside `dispatchMu` in `bridge/server.go` while keeping `CheckAndBeforeStart` working unchanged for Antigravity & OpenCode)

- [ ] **Step 1: Write failing tests** in `internal/hoststate/standalone_test.go` (verifying `StandaloneDir()` ends with `Documents/Modex`, `IsStandaloneWorkspace` returns `true` for both `~/Documents/Modex` and `~/Documents/Codex` including symlinks and `false` for normal project dirs) and in `internal/execution/coordinator_test.go` (`TestActiveInWorkspaceCanonicalizesSymlinksAndIgnoresIdle`).
- [ ] **Step 2: Run tests to verify failure:** `umask 022 && go test ./internal/hoststate/... ./internal/execution/...` → Expected: FAIL (undefined symbols).
- [ ] **Step 3: Implement** `internal/hoststate/standalone.go`, wire `hoststate.StandaloneDir()` in `bridge/server.go`, `antigravity/router.go`, `opencode/router.go`, `opencode/server.go` (updating the two unit tests asserting `Documents/Codex` to `Documents/Modex`), and add `Summary`, `ActiveInWorkspace`, `CheckConcurrency`, and `NotifyBeforeStart` to `internal/execution/coordinator.go`.
- [ ] **Step 4: Run tests:** `umask 022 && go test -race -count=1 ./internal/hoststate/... ./internal/execution/... ./internal/bridge/... ./internal/antigravity/... ./internal/opencode/...` → Expected: PASS.
- [ ] **Step 5: Commit:** `feat(host): move standalone chats to Documents/Modex and add workspace execution queries`.

---

### Task 2: Isolated Shadow Git Checkpoint Store (`internal/checkpoint`)

**Files:**
- Modify: `internal/checkpoint/checkpoint.go`
- Create: `internal/checkpoint/git_store.go`
- Create: `internal/checkpoint/git_store_test.go`
- Modify: `internal/checkpoint/checkpoint_test.go`

**Interfaces:**
- Consumes: `internal/execution.TurnEvent`, `internal/execution.TurnHooks`, `internal/hoststate.{CanonicalPath,IsStandaloneWorkspace}`
- Produces in `internal/checkpoint`:
  - `Checkpoint` (adds `Kind string`, `SkippedLargeFiles int`)
  - `DiffEntry { Path, Status string }`
  - `RestorePreview { CheckpointID string; FilesAdded, FilesModified, FilesDeleted int; Paths []DiffEntry; Truncated bool; ConflictPath string; Busy bool; BusyReason string }`
  - `RestoreResult { RestoredID string; SafetyCheckpoint *Checkpoint; FilesAdded, FilesModified, FilesDeleted int }`
  - `Store` interface (`CaptureBefore`, `CaptureAfter`, `List`, `PreviewRestore`, `Restore`) + `NoopStore`
  - `ExecutionHooksWithCallback(store Store, onCaptured func(Checkpoint)) execution.TurnHooks` (plus `ExecutionHooks(store)` wrapper; best-effort `BeforeTurnStart` swallows capture errors/timeouts so `turn/start` is never blocked!)
  - `func GitAvailable() bool`, `func CanInit(root string) bool`, `func OpenGitStore(root string) (*GitStore, error)`
  - `const MaxFileBytes = 10 * 1024 * 1024`, `MaxCheckpointsPerWorkspace = 50`, `CaptureTimeout = 8 * time.Second`
  - `var ErrWorkspaceBusy`, `ErrStandaloneWorkspace`, `ErrCheckpointNotFound`, `ErrLargeFileConflict`, `ErrInvalidCheckpointID`

- [ ] **Step 1: Write failing tests** in `internal/checkpoint/git_store_test.go` covering:
  1. `TestGitStoreIsolationInGitRepo` (staged + unstaged + commits untouched; user `.git/HEAD`, `.git/index`, `git log`, `git stash list`, and user `.git/objects` count unchanged).
  2. `TestGitStoreNonGitWorkspaceAndDefaultIgnores` (plain folder with no `.gitignore`: skips `node_modules/`, reverts modified/deleted, removes newly created files & newly-emptied nested dirs while preserving dir holding ignored file).
  3. `TestGitStoreEmbeddedGitRepoSkippedWholesale` (nested `subrepo/.git` skipped without indexing `subrepo/` or creating broken gitlink).
  4. `TestGitStoreLargeFileBoundaryAndSidecarProtection` (excludes `>10 MiB` files, persists full sidecar without 64-entry cap, never deletes previously skipped large file on restore, flags `ConflictPath` in `PreviewRestore` and returns `ErrLargeFileConflict` with zero disk mutations if a previously small file grew `>10 MiB`).
  5. `TestGitStoreSymlinkTypeSwapAndReversiblePreRestore` (symlink↔file type swap, `Restore` saves `pre_restore` safety backup, restoring `pre_restore` brings edits back, and zero-diff restore skips creating duplicate backup).
  6. `TestGitStoreRetentionPruningAndStandaloneSkip` (`>50` checkpoints prune oldest refs & sidecars; `~/Documents/Modex` and `~/Documents/Codex` return `ErrStandaloneWorkspace` / no-op on capture; invalid IDs like `../evil` return `ErrInvalidCheckpointID`).
  7. `TestExecutionHooksBestEffortNeverBlocksTurnStart` (failing/canceled store still returns `nil` from `BeforeTurnStart` and fires `onCaptured` on success).
- [ ] **Step 2: Run tests to verify failure:** `umask 022 && go test ./internal/checkpoint/...` → Expected: FAIL.
- [ ] **Step 3: Implement** `internal/checkpoint/checkpoint.go` and `internal/checkpoint/git_store.go`:
  - Private `0700` dirs (`root`, `repos/`, `<repo>.git/modex-skipped/`), atomic `0600` temp-file+rename for `index.json` (using `O_NOFOLLOW` where supported on Unix via `hoststate` or `os.Lstat` ownership/mode verification).
  - Per-canonical-workspace `sync.Mutex` map (never held while holding `indexMu`).
  - Temp `GIT_INDEX_FILE` per operation (`os.CreateTemp`, always removed in `defer`), `GIT_DIR`, `GIT_WORK_TREE`, explicit argv with `--` (never shell strings).
  - Sync `.git/info/exclude` (via `git rev-parse --git-path info/exclude` for Git repos/worktrees) or default build excludes (for non-Git folders without root `.gitignore`) + `.git` + embedded subrepos + `>10 MiB` paths into per-capture exclude file (`-c core.excludesFile=...` or repo `info/exclude` under workspace lock).
  - Surgical restore: `diff-tree -r --raw -z --no-renames <currentTree> <targetTree>`, filter out `D` entries present in target skipped sidecar or ignored by target `.gitignore`, fail-closed with `ErrLargeFileConflict` if any `A`/`M`/`T` path currently exceeds `10 MiB` on disk, save `pre_restore` safety backup first, delete `D` files + empty parents, `read-tree <targetTree>` + `checkout-index --index --force -z --stdin` for `A`/`M`/`T` (removing conflicting path first on `T`).
- [ ] **Step 4: Run tests:** `umask 022 && go test -race -count=1 ./internal/checkpoint/...` → Expected: PASS.
- [ ] **Step 5: Commit:** `feat(checkpoint): implement isolated shadow Git snapshot store and surgical restore`.

---

### Task 3: Host Runtime Wiring, Capabilities & `checkpoints/{list,preview,restore}` RPCs

**Files:**
- Modify: `internal/bridge/server.go:545-590` (optional `BeforeTurnStart` hook hookable by `cmd/modex-host` with verified `metadata.Thread.Cwd` + prompt summary, outside `sharedBackend.dispatchMu`)
- Modify: `cmd/modex-host/shared_bridge.go:115-175,230-255,300-325` (track Codex session `cwd` from `thread` metadata, call `coord.StartInWorkspace(id, "codex", turnID, cwd, now)`, run `coord.CheckConcurrency` under `dispatchMu` without running git capture under `dispatchMu`, expose `HasPendingDecision(threadID string) bool`)
- Modify: `internal/antigravity/router.go:1535-1565` (populate `TurnEvent.Summary` from prompt text; expose `HasPendingDecision(threadID string) bool`)
- Modify: `internal/opencode/router.go:657-680` (populate `TurnEvent.Summary` from prompt text; expose `HasPendingDecision(threadID string) bool`)
- Modify: `cmd/modex-host/runtime_catalog.go:150-190` (add `readyCapabilitiesWithCheckpoints(kind string, checkpoints bool) []string`)
- Modify: `cmd/modex-host/supervisor.go:145-155` (advertise `"checkpoints"` when `b.kind == "codex"` and `checkpoint.CanInit(filepath.Join(dir, "agent-chats", "checkpoints"))`)
- Modify: `cmd/modex-host/serve.go:40-58` (instantiate `checkpoint.OpenGitStore` when `MODEX_AGENT_STATE_DIR` is set and wire into `Coordinator` + `serveAgentChatsWithCoordinator`)
- Modify: `cmd/modex-host/agent_chat.go:75-145,250-320` (wire `checkpoint.Store` + `coord` + `OnCaptured` emitter `thread/checkpoint/created`, add central agent-neutral RPC handlers for `checkpoints/list`, `checkpoints/preview`, `checkpoints/restore`, rejecting read-only subagents and checking `coord.ActiveInWorkspace` + pending decisions + workspace resolution)
- Create: `cmd/modex-host/checkpoints_test.go`
- Modify: `cmd/modex-host/supervisor_test.go:165-175` (expect `"checkpoints"` in `"codex"` capabilities when `checkpoint.GitAvailable()` is true; `"opencode"` unchanged)

**Interfaces:**
- Consumes: `internal/checkpoint.{GitStore,OpenGitStore,CanInit,ExecutionHooksWithCallback,Checkpoint,RestorePreview,RestoreResult}`, `internal/execution.{Coordinator,TurnEvent}`, `internal/hoststate.IsStandaloneWorkspace`
- Produces wire RPCs (gated by `"checkpoints"` capability):
  - `checkpoints/list`: `{ thread_id, workspace?, limit? }` → `{ data: [Checkpoint...], unsupported_reason?: "standalone_workspace" }`
  - `checkpoints/preview`: `{ thread_id, checkpoint_id, workspace? }` → `RestorePreview` (with `busy` / `busy_reason` populated from `coord.ActiveInWorkspace` & pending decisions)
  - `checkpoints/restore`: `{ thread_id, checkpoint_id, workspace? }` → `RestoreResult` + emits `thread/checkpoint/restored` `{ threadId, restored_id, safety_checkpoint? }`
  - Event `thread/checkpoint/created` `{ threadId, checkpoint }`

- [ ] **Step 1: Write failing tests** in `cmd/modex-host/checkpoints_test.go` covering:
  - End-to-end `checkpoints/list`, `checkpoints/preview`, `checkpoints/restore` across Codex, Antigravity, and OpenCode thread IDs.
  - Cross-runtime `workspace_busy` refusal (Codex turn active in `/repo` blocks OpenCode `checkpoints/restore` in `/symlink-to-repo`).
  - Pending decision refusal & read-only subagent (`oc-sub:*`, `agy-sub:*`) refusal.
  - Standalone workspace (`~/Documents/Modex` & legacy `~/Documents/Codex`) returns `unsupported_reason: "standalone_workspace"` on list and rejects restore.
  - Emits `thread/checkpoint/created` on pre-turn capture and `thread/checkpoint/restored` on restore.
- [ ] **Step 2: Run tests to verify failure:** `umask 022 && go test ./cmd/modex-host/...` → Expected: FAIL.
- [ ] **Step 3: Implement** host wiring cleanly across the listed files, keeping `internal/bridge/server.go` decoupled via an optional `BeforeTurnStart` callback (`func(context.Context, execution.TurnEvent) error`) or bridge option so `internal/bridge` stays clean and `shared_bridge.go` never holds `dispatchMu` during git I/O.
- [ ] **Step 4: Run full Go & Windows cross-build checks:** `umask 022 && go vet ./... && go test -race -count=1 ./... && GOOS=windows go build ./...` → Expected: PASS (all packages green).
- [ ] **Step 5: Commit:** `feat(host): wire agent-neutral checkpoint hooks, capability, and RPCs`.

---

### Task 4: Android Protocol Gating, Models & `ModexViewModel` Checkpoint State

**Files:**
- Modify: `android/app/src/main/java/dev/modex/Protocol.kt:48-67` (add `"checkpoints/list", "checkpoints/preview", "checkpoints/restore" -> checkpoints` in `BackendCapabilities.supports`)
- Create: `android/app/src/main/java/dev/modex/Checkpoint.kt` (`CheckpointItem`, `CheckpointDiffEntry`, `CheckpointPreview`, `RestoredBanner`, safe JSON parsers, relative timestamp formatter)
- Modify: `android/app/src/main/java/dev/modex/ModexViewModel.kt` (add reactive state, request fencing, `refreshCheckpoints()`, `previewCheckpoint()`, `restoreCheckpoint()`, `dismissRestoredBanner()`, `applyResponse` / `applyEvent` handlers for `checkpoints/*` and `thread/checkpoint/{created,restored}`, cleanup in `select`/`leaveSession`/`disconnect`)
- Create: `android/app/src/test/java/dev/modex/CheckpointTest.kt`

**Interfaces:**
- Consumes: Host wire RPCs & events from Task 3
- Produces in `dev.modex`:
  - `CheckpointItem`, `CheckpointDiffEntry`, `CheckpointPreview`, `RestoredBanner`
  - `readCheckpointsList(result: JSONObject): Pair<List<CheckpointItem>, String>`
  - `readCheckpointPreview(result: JSONObject): CheckpointPreview?`
  - `readCheckpointItem(obj: JSONObject?): CheckpointItem?`
  - `ModexViewModel`: `checkpoints`, `checkpointsLoading`, `checkpointsError`, `checkpointsUnsupportedReason`, `checkpointPreview`, `checkpointPreviewLoading`, `checkpointRestoring`, `restoredBanner`, `refreshCheckpoints()`, `previewCheckpoint(String)`, `clearCheckpointPreview()`, `restoreCheckpoint(String)`, `dismissRestoredBanner()`

- [ ] **Step 1: Write failing tests** in `android/app/src/test/java/dev/modex/CheckpointTest.kt` covering:
  - `BackendCapabilities.supports("checkpoints/list" | "checkpoints/preview" | "checkpoints/restore")` true iff `"checkpoints"` advertised; false for legacy `dev.60` host.
  - Safe parsing of `checkpoints/list` (including `unsupported_reason: "standalone_workspace"`, `JSONObject.NULL` fields, malformed non-object items skipped cleanly).
  - Safe parsing of `checkpoints/preview` (`files_added`/`modified`/`deleted`, `paths`, `truncated`, `busy`, `busy_reason`, `conflict_path`).
  - Relative timestamp formatting & prompt snippet fallback (`"Before turn"` vs `"Safety backup"`).
- [ ] **Step 2: Run unit tests to verify failure:** `cd android && JAVA_HOME=/usr/lib/jvm/java-17-openjdk ./gradlew --no-daemon :app:testDebugUnitTest --tests dev.modex.CheckpointTest` → Expected: FAIL.
- [ ] **Step 3: Implement** `Protocol.kt`, `Checkpoint.kt`, and `ModexViewModel.kt` state/RPC/event plumbing (with generation fencing per selected thread and zero unguarded `get*` calls).
- [ ] **Step 4: Run Android unit tests:** `cd android && JAVA_HOME=/usr/lib/jvm/java-17-openjdk ./gradlew --no-daemon :app:testDebugUnitTest` → Expected: PASS.
- [ ] **Step 5: Commit:** `feat(android): add checkpoint protocol gating, parsers, and ViewModel state`.

---

### Task 5: Android `CheckpointsSheet`, `SessionConfigSheet` Entry Point & `checkpointSlot` Undo Banner

**Files:**
- Create: `android/app/src/main/java/dev/modex/CheckpointSheet.kt` (`CheckpointsSheet`, `CheckpointPreviewDialog`, `CheckpointRestoredBanner`)
- Modify: `android/app/src/main/java/dev/modex/ModexSheets.kt:378-490` (add `showCheckpoints`, `checkpointsCount`, `onOpenCheckpoints` action row in `SessionConfigSheet`)
- Modify: `android/app/src/main/java/dev/modex/WorkspaceShell.kt` (pass checkpoint state/callbacks, open `CheckpointsSheet`, wire `CheckpointRestoredBanner` into `ChatPane`'s `checkpointSlot`)
- Modify: `android/app/src/main/java/dev/modex/ChatWorkspace.kt` (forward new optional default parameters cleanly so existing call sites & smokes stay 100% compatible)
- Modify: `android/app/src/main/java/dev/modex/MainActivity.kt` (connect `ModexViewModel` checkpoint state/callbacks to `ChatWorkspace`)
- Create: `android/app/src/androidTest/java/dev/modex/CheckpointSmoke.kt`
- Modify: `android/app/src/androidTest/java/dev/modex/TransportSmoke.kt` (register `-e preview checkpoints`)

**Interfaces:**
- Consumes: Task 4 models & `ModexViewModel` state/callbacks; existing `ModexBottomSheet`, `SheetGroupCard`, `SheetActionRow`, `ChatPane(checkpointSlot = ...)`
- Produces: Complete mobile UX (Checkpoints entry in `...` menu → `CheckpointsSheet` → `CheckpointPreviewDialog` with busy/conflict/zero-diff guards → `CheckpointRestoredBanner` in `checkpointSlot` with 1-tap `Undo` opening preview on `safetyCheckpointId` and `×` dismiss)

- [ ] **Step 1: Implement** `CheckpointSheet.kt`, wire `ModexSheets.kt`, `WorkspaceShell.kt`, `ChatWorkspace.kt`, and `MainActivity.kt` (keeping all new params defaulted so existing smokes compile untouched).
- [ ] **Step 2: Write emulator UI smoke** in `android/app/src/androidTest/java/dev/modex/CheckpointSmoke.kt` and wire `-e preview checkpoints` in `TransportSmoke.kt` verifying:
  - Opening `SessionConfigSheet` → tapping `Checkpoints` opens `CheckpointsSheet` with newest-first rows and `"Safety backup"` badge.
  - Tapping a checkpoint displays preview diff counts (`+1 · ~2 · -1`), changed file paths, and disables `Restore files` when `busy == true` or `conflictPath` is non-empty.
  - Confirming restore while idle renders `CheckpointRestoredBanner` in `checkpointSlot` with `Undo` (re-opening preview for `safetyCheckpointId`) and dismiss button.
- [ ] **Step 3: Run full Android build/test/lint:** `cd android && JAVA_HOME=/usr/lib/jvm/java-17-openjdk ./gradlew --no-daemon :app:testDebugUnitTest :app:assembleDebug :app:assembleDebugAndroidTest :app:lintDebug` → Expected: PASS (0 errors).
- [ ] **Step 4: Commit:** `feat(android): add CheckpointsSheet, preview confirm dialog, and Undo banner`.

---

### Task 6: Documentation Sync, Independent `pro` Review, CI & Paired Release Gate (`v0.1.0-dev.61`)

**Files:**
- Modify: `docs/agents.md`, `docs/vi/agents.md`, `docs/status.md`, `docs/vi/status.md`, `docs/mobile-development.md` (document Agent-neutral Checkpoint/Undo and `~/Documents/Modex` standalone folder)

- [ ] **Step 1: Update user docs** (EN + VI) to reflect Checkpoint / Undo and `~/Documents/Modex` standalone directory; check zero broken links.
- [ ] **Step 2: Commit docs + design/plan:** `docs: document agent-neutral Checkpoint/Undo and Documents/Modex standalone workspace`.
- [ ] **Step 3: Run independent read-only `pro` reviewer** across full branch diff (`main..HEAD`), fix any verified findings with regression tests, and re-run Go (`go vet`, `go test -race -count=1 ./...`, `GOOS=windows go build ./...`) + Android (`:app:testDebugUnitTest :app:assembleDebug :app:assembleDebugAndroidTest :app:lintDebug`).
- [ ] **Step 4: Push branch, open PR #82, wait for 5/5 CI green, merge via `--merge --delete-branch`.**
- [ ] **Step 5: Execute paired signed FCM release `v0.1.0-dev.61` (`versionCode = 99`)** from clean detached worktree at merged `main` HEAD:
  - `check_release_code.py` (`v0.1.0-dev.61`, `99`)
  - Build `modex-host` + `modex` (`0.1.0-dev.61`), run 45/45 `scripts/test_*.py`
  - Build signed FCM APK (`99`), verify via `verify_release_apk.py` & `aapt2` (`modex-cloud-fcm`), Debug+Release unit tests & lint, stage at `.modex/previews/modex-0.1.0-dev.61.apk`
  - Headless `Pixel_4_XL` (animation scale `1.0`): encrypted upgrade `98 → 99`, FCM cold launch, release smokes (`account-tab`, `auto-follow`, `history-scroll`, `shared-agent-chats`, `agent-activity`, `antigravity-options`, `checkpoints`), debug smokes (`antigravity-mode`, `antigravity-attachments`, `session-management`, `stream-performance`, `storage`) + real SSH `--journal-recovery`
  - Tag & publish GitHub Pre-release `v0.1.0-dev.61`, atomically install `modex-host` & `modex` to `~/.local/bin/`, update `WORKPLAN.json` & `PROJECT_STATE.md`, and as the VERY FINAL operational step arm ONE 30-second delayed external restart (`modex-host-restart-dev61`).
