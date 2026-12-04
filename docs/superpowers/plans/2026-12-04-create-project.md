# Agent-Neutral Create Project & Project Registry Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Replace Modex's SFTP-first, Codex-bound project creation with an agent-neutral host project registry (`projects.json` + Codex/OpenCode read overlay + unprivileged multi-level folder creation & `git init`) and a fast phone-first Android `CreateProjectSheet`.

**Architecture:** A new `internal/projects` package owns private `0700`/`0600` persistence (`projects.json` with `projects`, `hidden_roots`, and `idempotency` ledger), safe filesystem creation/rollback without `sudo`, and a pluggable `ProjectManager` merging Modex, Codex, and OpenCode projects by canonical path. Both unified `modex-host` and standalone `--backend opencode` route `projects/{list,create,delete}` and `threads/start` validation through `ProjectManager`, stripping non-Codex `project_id` before upstream Codex `thread/start` while binding `ProjectID` in `conversations.json`. On Android, capability `"project_init"` unlocks a direct `CreateProjectSheet` (`Create new` + `Existing folder`, editable `Parent folder` with `Browse…`, auto-slug + live path preview, `Initialize Git`, `Open new chat` handoff), with clean fallback on older hosts.

**Tech Stack:** Go 1.24 (`internal/projects`, `internal/conversation`, `internal/opencode`, `internal/bridge`, `cmd/modex-host`), Kotlin / Jetpack Compose Material 3 (`android/app/src/main/java/dev/modex`), JUnit + Compose instrumentation smokes.

**Spec:** [2026-12-04-create-project-design.md](../specs/2026-12-04-create-project-design.md)

## Global Constraints

- Projects and hosts stay agent-neutral: never require selecting an agent during project creation; update delete/uncertain copy to reference Modex (never `"from Codex?"`).
- Never elevate privileges or invoke `sudo`; surface `os.ErrPermission` / `EACCES` / `EROFS` explicitly as `"permission denied: cannot create folder without elevated privileges"` (or `"permission denied"` on read/git ops).
- Never delete files or folders on disk during `projects/delete`.
- Reject `..` path segments, control/NUL bytes, filesystem root (`/` or volume root), standalone scratch dirs (`~/Documents/Modex`, `~/Documents/Codex`), and `$HOME` itself for `create_dir: true` or `init_git: true`.
- Strip `GIT_*` environment variables when executing `git init`; check `exec.LookPath("git")` before creating directories; roll back ONLY newly created directories (leaf-to-top via `os.Remove`) if `git init` or store persistence fails.
- Gate `create_dir` and `init_git` wire parameters behind capability `"project_init"` so new Android clients remain 100% compatible with older hosts (`v0.1.0-dev.61` and earlier).
- Preserve all existing Android encrypted storage upgrade compatibility (`versionCode 99 -> 100`, additive `"last_project_parent"` key only) and compact Mocha UI rules (`titleMedium` headers, `10.dp`–`12.dp` radii).
- Commit only on branch `feat/create-project` inside an isolated git worktree; preserve uncommitted files in main checkout untouched; never commit `.privates/` or `google-services.json`.

## Review Focus

1. **Nested creation permission failure mid-path & rollback:** Creating `/readonly-parent/a/b` or failing `git init` after creating 2 intermediate dirs (`a`, `a/b`) must report `"permission denied"` (not a raw Go error) and leave zero orphaned empty directories behind while never removing pre-existing ancestors.
2. **Symlinked ancestor / trailing slash / `~/...` shorthand:** Passing `~/sub/../evil`, `~otheruser/foo`, `~/Documents/Modex`, or a symlinked parent (`/symlink-to-workspace/demo`) must reject traversal/standalone cleanly and canonicalize legitimate symlinked parents consistently across idempotency, dedup, and `threads/start`.
3. **Cross-restart zombie prevention & re-add flow:** Deleting a Modex `proj_*` while OpenCode's lazy `r.process` is stopped must still add `canonRoot` to `hidden_roots` so starting OpenCode later does not resurrect it; subsequently re-adding that folder via `Existing folder` must clear `hidden_roots` and succeed.
4. **Codex `thread/start` decoupling + `threads/list` annotation:** Starting a Codex thread in a Modex `proj_*` must strip `project_id` before calling `codex app-server`, preserve `cwd`, save `ProjectID` on `Conversation`, return `"projectId": "proj_..."` immediately, and clear `"projectId"` back to Recents after `projects/delete`.
5. **Android retry idempotency & version skew:** Retrying `CreateProjectSheet` after a transient error/disconnect must reuse the exact same `idempotency_key` (only regenerating when inputs change or sheet reopens); connecting to a legacy host without `"project_init"` must omit `create_dir`/`init_git` and fall back to legacy SFTP flow.

---

## File Structure

- **Create:** `internal/projects/store.go` — `Project`, `CreateOptions`, `CreateResult`, `Store`, atomic `0700`/`0600` persistence, path/symlink validation, unprivileged step-by-step directory creation + rollback, stripped-env `git init`, idempotency ledger, `hidden_roots`.
- **Create:** `internal/projects/private_unix.go`, `internal/projects/private_windows.go` — private directory validation and `O_NOFOLLOW` `0600` regular-file open helpers (matching `internal/conversation`).
- **Create:** `internal/projects/manager.go` — `ExternalProject`, `ExternalProvider`, `Manager` (parallel bounded overlay `Modex > Codex > OpenCode`, pagination, `default_projects_dir`, visible-project dedup check, unconditional tombstone delete, `ValidateWorkspace`, `SourceForID`, `MatchWorkspace`).
- **Create:** `internal/projects/store_test.go`, `internal/projects/manager_test.go` — comprehensive `-race` unit & security tests.
- **Create:** `internal/opencode/projects.go`, `internal/opencode/projects_test.go` — `Router.ListProjects(ctx)` querying active external `service.json` and already-running managed `r.process` (zero cold-spawn, `2s` cap, filtering global/standalone/nonexistent roots) plus `Client.ListProjects(ctx)` helper.
- **Modify:** `internal/conversation/store.go`, `internal/conversation/store_test.go` — add `ProjectID string` (`json:"project_id,omitempty"`), `SetProjectID(threadID, projectID)`, `ClearProjectID(projectID)`.
- **Modify:** `internal/bridge/server.go`, `internal/bridge/project_create_test.go` — allow optional `create_dir` and `init_git` on `projects/create` allowlist + wire decode test coverage.
- **Modify:** `internal/opencode/server.go` — add optional `ProjectHooks` / interceptor seam for `ServeEventsWithProjects` while keeping raw `HandleEvents` backwards-compatible (`TestUnsupportedMethods` unchanged).
- **Create:** `cmd/modex-host/projects.go`, `cmd/modex-host/projects_test.go` — host `ProjectManager` construction, Codex/OpenCode `ExternalProvider` adapters, `projects/{list,create,delete}` command handlers, black-box supervisor TCP attach wire tests.
- **Modify:** `cmd/modex-host/agent_chat.go`, `cmd/modex-host/opencode_serve.go`, `cmd/modex-host/runtime_catalog.go`, `cmd/modex-host/supervisor_test.go` — wire `ProjectManager` into unified & standalone OpenCode hosts, strip non-Codex `project_id` on Codex `threads/start`, annotate/clear `projectId` on `threads/*`, advertise `"project_init"` (plus `"projects"`, `"project_deletion"`, `"project_init"` on standalone OpenCode).
- **Modify:** `android/app/src/main/java/dev/modex/Protocol.kt`, `ModexViewModel.kt`, `FrameRouter.kt`, `WorkspaceDialogs.kt`, `WorkspaceShell.kt`, `ChatWorkspace.kt`, `MainActivity.kt` — `projectInit`, `defaultProjectsDir`, persisted `last_project_parent`, upgraded `createProject`, completion event for `openNewChat`, agent-neutral delete/error copy.
- **Create:** `android/app/src/main/java/dev/modex/CreateProjectSheet.kt` — `slugifyFolderName`, `joinRemotePath`, `CreateProjectSheet` (`ModalBottomSheet` with `Create new` / `Existing folder`, editable `Parent folder` + `Browse…`, live path preview, `Initialize Git`, `Open new chat`, inline error/spinner).
- **Create/Modify Tests:** `android/app/src/test/java/dev/modex/CreateProjectTest.kt`, `ProtocolTest.kt`, `android/app/src/androidTest/java/dev/modex/CreateProjectSmoke.kt` (registered in `ModexSmokeRunner.kt`).

---

### Task 1: Core Modex Project Store & Filesystem Scaffolding (`internal/projects`)

**Files:**
- Create: `internal/projects/private_unix.go`, `internal/projects/private_windows.go`
- Create: `internal/projects/store.go`
- Test: `internal/projects/store_test.go`

**Interfaces:**
- Consumes: `internal/hoststate.CanonicalPath`, `internal/hoststate.IsStandaloneWorkspace`.
- Produces:
  - `type Project struct { ID, Name, Root, DefaultAgent string; CreatedAt, UpdatedAt int64 }`
  - `type CreateOptions struct { Name, Workspace, IdempotencyKey string; CreateDir, InitGit bool }`
  - `type CreateResult struct { Project Project; IsGitRepo bool }`
  - `type Store struct { ... }`
  - `func Open(stateDir string) (*Store, error)` (empty `stateDir` returns in-memory store)
  - `func (s *Store) Projects() []Project`
  - `func (s *Store) Get(id string) (Project, bool)`
  - `func (s *Store) FindByRoot(canonRoot string) (Project, bool)`
  - `func (s *Store) IsHidden(canonRoot string) bool`
  - `func (s *Store) HideRoot(canonRoot string) error`
  - `func (s *Store) Delete(id string) (Project, bool, error)` (deletes `proj_*` AND unconditionally records `canonRoot` in `hidden_roots`)
  - `func (s *Store) Create(ctx context.Context, opts CreateOptions, externalRootVisible func(canonRoot string) bool) (CreateResult, error)`
  - `func ExpandAndValidateWorkspace(raw string, createDir, initGit bool) (string, error)`
  - `func IsGitRepo(dir string) bool`

- [ ] **Step 1: Write failing tests in `internal/projects/store_test.go`**
  Cover:
  - `TestStoreCreateNewMultiLevelAndGitInit`: creates nested `<tmp>/a/b/demo` (`create_dir: true, init_git: true`), verifies `proj_` ID, `.git` created with clean env (even when `GIT_DIR=/bogus` is set in env!), `projects.json` mode `0600`, reload persistence.
  - `TestStoreCreatePermissionDeniedAndRollback`: `0555` read-only parent returns error containing `"permission denied"`; `init_git: true` with missing `git` (`PATH=""`) fails BEFORE creating dir; forced `git init` failure after creating nested `a/b` rolls back BOTH `a/b` and `a` cleanly while preserving pre-existing parent.
  - `TestStoreCreateValidationAndSecurity`: rejects `..` segments, `~otheruser/x`, `/`, `$HOME` (with `create_dir` or `init_git`), standalone dirs (`~/Documents/Modex`, `~/Documents/Codex`), existing target dir when `create_dir: true`, missing target dir when `create_dir: false`, and control chars. Also verifies `~/sub/demo` expands via `$HOME`.
  - `TestStoreIdempotencyAndConflict`: repeating same `idempotency_key` + matching params returns same `Project` without `"folder already exists"`; reusing key with different workspace/name returns conflict; reusing key after project deletion rejects cleanly.
  - `TestStoreDuplicateVisibleAndUnhideReadd`: `externalRootVisible` returning `true` rejects `"project already exists for this folder"`; `Delete` unconditionally adds `canonRoot` to `hidden_roots` (never removes folder on disk); re-adding via `Create` (`create_dir: false`) clears `hidden_roots` and registers new `proj_*`.
  - `TestStoreConcurrentAccess`: parallel `Create`/`Projects`/`HideRoot` under `-race`.

- [ ] **Step 2: Run test to verify it fails**
  Run: `umask 022 && go test -race ./internal/projects/...`
  Expected: FAIL (package/symbols do not exist yet).

- [ ] **Step 3: Implement `private_unix.go`, `private_windows.go`, and `store.go`**
  - Mirror `internal/conversation/private_{unix,windows}.go` (`O_NOFOLLOW`, regular-file `0600` same-UID check, `0700` dir validation).
  - Implement atomic save (`CreateTemp` → `Chmod(0600)` → `Write` → `Sync` → `Close` → `Rename`) with in-memory state snapshot rollback if `saveLocked` fails.
  - Implement step-by-step directory creation from nearest existing ancestor, mapping `os.ErrPermission` / `syscall.EACCES` / `syscall.EROFS` to `"permission denied: cannot create folder without elevated privileges"`, and leaf-to-top `os.Remove` rollback on `git init` or persistence failure.
  - Strip `GIT_*` env vars before `git init` (`10s` timeout), skip `git init` if `.git` already exists (`os.Lstat`).

- [ ] **Step 4: Run tests to verify green**
  Run: `umask 022 && go test -race -count=1 ./internal/projects/...`
  Expected: PASS (0 failures, 0 races).

- [ ] **Step 5: Commit Task 1**
  Commit message: `feat(projects): add agent-neutral project store and safe scaffolding`

---

### Task 2: Multi-Runtime `ProjectManager` & OpenCode Project Discovery

**Files:**
- Create: `internal/projects/manager.go`
- Test: `internal/projects/manager_test.go`
- Create: `internal/opencode/projects.go`
- Test: `internal/opencode/projects_test.go`

**Interfaces:**
- Consumes: `internal/projects.Store`, `internal/opencode.Router`, `internal/opencode.Client`.
- Produces:
  - `internal/projects`:
    - `type ExternalProject struct { ID, Name, Source string; Roots []string }`
    - `type ExternalProvider interface { Source() string; ListProjects(ctx context.Context) ([]ExternalProject, error); DeleteProject(ctx context.Context, id string) error }`
    - `type ListedProject struct { ID, Name, Source string; Roots []ProjectRoot; IsGitRepo *bool }`
    - `type ListResult struct { Data []ListedProject; NextCursor *string; DefaultProjectsDir string }`
    - `type Manager struct { ... }`
    - `func NewManager(store *Store, providers ...ExternalProvider) *Manager`
    - `func (m *Manager) List(ctx context.Context, limit int, cursor string) (ListResult, error)`
    - `func (m *Manager) Create(ctx context.Context, opts CreateOptions) (CreateResult, error)`
    - `func (m *Manager) Delete(ctx context.Context, id string) error`
    - `func (m *Manager) ValidateWorkspace(ctx context.Context, projectID, workspace string) (source string, canonRoot string, err error)`
    - `func (m *Manager) MatchWorkspace(ctx context.Context, workspace string) (projectID string, ok bool)`
    - `func (m *Manager) KnowsProject(id string) bool`
    - `func DefaultProjectsDir() string` (`~/Workspace` → `~/workspace` → `~`)
  - `internal/opencode`:
    - `type DiscoveredProject struct { ID, Name string; Roots []string }`
    - `func (c *Client) ListProjects(ctx context.Context) ([]DiscoveredProject, error)`
    - `func (r *Router) ListProjects(ctx context.Context) ([]DiscoveredProject, error)` (queries external `service.json` + already-running `r.process` only, never cold-spawns, `2s` cap, filters `global`/empty/standalone/missing-on-disk dirs).

- [ ] **Step 1: Write failing tests in `internal/projects/manager_test.go` and `internal/opencode/projects_test.go`**
  Cover:
  - Priority dedup (`Modex > Codex > OpenCode`) by canonical root path, standalone filtering, pagination (`limit`/`cursor`), `DefaultProjectsDir()` probe order.
  - Partial provider failure / slow provider timeout resilience (Modex projects still returned cleanly).
  - Visible duplicate rejection on `Create` across Modex/Codex/OpenCode, while hidden external root CAN be re-added.
  - Cross-restart zombie prevention: `Delete(proj_1)` when OpenCode provider returns empty list → OpenCode provider later returns `canonRoot` → `List` keeps it hidden until re-added!
  - `Delete` on Codex-only calls provider `DeleteProject` + hides root; `Delete` on OpenCode-only hides root without error; `Delete` on offline Codex still hides root cleanly.
  - `opencode.Router.ListProjects`: returns valid existing projects from fake external `service.json`, skips deleted/nonexistent dirs & standalone dirs, does NOT spawn managed binary when `r.process == nil`, degrades silently on missing/invalid `service.json`.

- [ ] **Step 2: Run tests to verify they fail**
  Run: `umask 022 && go test -race ./internal/projects/... ./internal/opencode/...`
  Expected: FAIL (missing types/methods).

- [ ] **Step 3: Implement `internal/projects/manager.go` and `internal/opencode/projects.go`**
  - Query external providers concurrently with bounded per-provider timeout (`3s` cap for Codex, `2s` for OpenCode), never failing `List` on provider errors.
  - Cache merged snapshot in memory with immediate invalidation on `Create`/`Delete` and lazy refresh when `ValidateWorkspace`/`Delete` encounters an uncached ID.

- [ ] **Step 4: Run tests to verify green**
  Run: `umask 022 && go test -race -count=1 ./internal/projects/... ./internal/opencode/...`
  Expected: PASS.

- [ ] **Step 5: Commit Task 2**
  Commit message: `feat(projects): add multi-runtime ProjectManager and OpenCode project discovery`

---

### Task 3: Host Wiring, Codex Decoupling, `conversations.json` Binding & Standalone OpenCode

**Files:**
- Modify: `internal/conversation/store.go`, `internal/conversation/store_test.go`
- Modify: `internal/bridge/server.go`, `internal/bridge/project_create_test.go`
- Modify: `internal/opencode/server.go`
- Create: `cmd/modex-host/projects.go`, `cmd/modex-host/projects_test.go`
- Modify: `cmd/modex-host/agent_chat.go`, `cmd/modex-host/opencode_serve.go`, `cmd/modex-host/runtime_catalog.go`, `cmd/modex-host/supervisor_test.go`

**Interfaces:**
- Consumes: `internal/projects.Manager`, `internal/projects.Store`, `internal/opencode.Router.ListProjects`, `internal/opencode.Client.ListProjects`.
- Produces:
  - `Conversation.ProjectID string` (`json:"project_id,omitempty"`), `Store.SetProjectID(threadID, projectID string)`, `Store.ClearProjectID(projectID string)`.
  - Unified `modex-host` intercepts `projects/list`, `projects/create`, `projects/delete` in `runtimeRegistryHandlerWithCheckpoints` via `ProjectManager`.
  - `handleRegistryThreadStart` validates `(project_id, workspace)` via `ProjectManager` for ALL runtimes, strips non-Codex `project_id` before dispatching to Codex adapter, saves `Conversation.ProjectID`, and stamps `"projectId"` on response.
  - `attachConversationToThreadResult` & `annotateConversationList` stamp Modex `projectId` from `Conversation.ProjectID` or longest-prefix `MatchWorkspace` (skipping `projectless` threads) and clear deleted/hidden `projectId`s.
  - Standalone `serveOpenCodeBridge` wires `ProjectManager` (`Store` + `Client.ListProjects`) for `projects/{list,create,delete}` and `threads/start` `project_id` handling.
  - `readyCapabilities("codex")` adds `"project_init"`; `readyCapabilities("opencode")` includes `"projects_read"`, `"projects"`, `"project_deletion"`, `"project_init"`, `"session_status"`, `"plan_mode"`, `"native_commands"`.

- [ ] **Step 1: Write failing tests in `internal/conversation/store_test.go`, `internal/bridge/project_create_test.go`, and `cmd/modex-host/projects_test.go`**
  Cover:
  - `Conversation.SetProjectID` / `ClearProjectID` persistence & reload.
  - `bridge.DecodeCommand` + `bridge.Handle` allowlist accepting `create_dir` and `init_git` (and rejecting non-boolean values).
  - Unified `modex-host` handler tests:
    - `projects/create` with `create_dir: true, init_git: true` creates folder + `.git` without calling Codex `project/create`.
    - `threads/start` for Codex on Modex `proj_*`: strips `project_id` upstream to Codex, keeps `cwd`, persists `Conversation.ProjectID`, returns `"projectId": "proj_..."`, and `threads/list` annotates `"projectId": "proj_..."`.
    - `threads/start` for Codex on Codex-native project: forwards `project_id` to Codex unchanged.
    - `threads/start` for Antigravity & OpenCode on Modex `proj_*`: validates via `ProjectManager` and succeeds without Codex.
    - `projects/delete` on Modex `proj_*`: removes from `projects/list`, clears `Conversation.ProjectID` (thread moves to Recents in `threads/list`), preserves folder on disk.
    - Checkpoints sanity: newly created project is NOT standalone and allows checkpoint capture/list.
  - Standalone `--backend opencode` handler test: `projects/create`, `projects/list`, `projects/delete`, and `threads/start` with `proj_*` all succeed without failing `created.ProjectID != projectID`.
  - **Black-box supervisor TCP attach wire test** (`TestSupervisorWireCreateListDeleteProject`): sends raw JSON-RPC lines for `projects/create {create_dir:true, init_git:true}`, `projects/list`, `projects/delete` through `supervisor.Server` (`bridge.DecodeCommand` path) and asserts exact responses and zero EOF/reconnects!

- [ ] **Step 2: Run tests to verify they fail**
  Run: `umask 022 && go test -race ./internal/conversation/... ./internal/bridge/... ./cmd/modex-host/...`
  Expected: FAIL.

- [ ] **Step 3: Implement Task 3 changes across Go host**
  - Keep `internal/bridge/server.go` allowlist updated for `create_dir`/`init_git`.
  - Update `cmd/modex-host/supervisor_test.go` capability expectations cleanly.
  - Ensure `internal/opencode/server_test.go` (`TestUnsupportedMethods`) remains untouched & green by intercepting `projects/*` cleanly in `serveOpenCodeBridge` via a `ProjectHandler` seam.

- [ ] **Step 4: Run full Go test suite + Windows cross-build + Python supervisor tests**
  Run: `umask 022 && go vet ./... && go test -race -count=1 ./... && GOOS=windows go build ./...`
  Expected: ALL packages PASS, 0 warnings, Windows build clean.

- [ ] **Step 5: Commit Task 3**
  Commit message: `feat(host): wire agent-neutral project registry across unified and OpenCode hosts`

---

### Task 4: Android Protocol, ViewModel State, Persistence & Copy Updates

**Files:**
- Modify: `android/app/src/main/java/dev/modex/Protocol.kt`
- Modify: `android/app/src/main/java/dev/modex/ModexViewModel.kt`
- Modify: `android/app/src/main/java/dev/modex/FrameRouter.kt`
- Modify: `android/app/src/main/java/dev/modex/WorkspaceDialogs.kt`
- Create: `android/app/src/main/java/dev/modex/CreateProjectHelpers.kt` (or top of `CreateProjectSheet.kt`)
- Test: `android/app/src/test/java/dev/modex/ProtocolTest.kt`, `android/app/src/test/java/dev/modex/CreateProjectTest.kt`

**Interfaces:**
- Consumes: Host `ready["capabilities"]` (`"project_init"`), `projects/list` (`"default_projects_dir"`), `projects/create` (`create_dir`, `init_git`).
- Produces:
  - `BackendCapabilities.projectInit: Boolean = false`
  - `slugifyFolderName(name: String): String`
  - `joinRemotePath(parent: String, folder: String): String`
  - `validRemoteProjectPath(path: String): Boolean` (accepts `/...` or `~/...`, rejects `..` segments, control chars, root `/`, bare `~`)
  - `createProjectParams(name, workspace, idempotencyKey, createDir, initGit, supportsProjectInit): JSONObject`
  - `ModexViewModel`:
    - `defaultProjectsDir: String` (from `projects/list` `"default_projects_dir"`)
    - `lastProjectParent: String` (persisted additively as `"last_project_parent"` in encrypted per-host JSON)
    - `projectCreateError: String`
    - `createdProjectEvent: Pair<Long, Pair<RemoteProject, Boolean>>?` (monotone nonce + `(project, openNewChat)` for one-shot sheet close & `NewConversationDialog` handoff)
    - `fun createProject(name: String, workspace: String, createDir: Boolean = false, initGit: Boolean = false, openNewChat: Boolean = false, idempotencyKey: String = UUID.randomUUID().toString(), rememberParent: String = "")`
    - `fun clearProjectCreateError()` / `fun consumeCreatedProjectEvent(nonce: Long)`

- [ ] **Step 1: Write failing unit tests in `CreateProjectTest.kt` and `ProtocolTest.kt`**
  Cover:
  - `BackendCapabilities.fromReady` parsing `"project_init"`, standalone OpenCode (`projects`, `project_deletion`, `project_init`), and legacy `v0.1.0-dev.61` host (`projectInit == false`).
  - `slugifyFolderName`: `"My Demo App"` → `"my-demo-app"`, punctuation/Unicode trimming, `.`/`..` sanitization, max length 100.
  - `joinRemotePath`: `"/home/dev/Workspace"` + `"demo"`, `"/home/dev/Workspace/"` + `"demo"`, `"~"` + `"demo"` → `"~/demo"`, `"/"` + `"demo"` → `"/demo"`.
  - `validRemoteProjectPath`: accepts `"/tmp/demo"`, `"~/Labs/demo"`; rejects `""`, `"relative/path"`, `"/"`, `"~"`, `"/tmp/../etc"`, `"~root/foo"`.
  - `createProjectParams`: includes `create_dir`/`init_git` ONLY when `supportsProjectInit == true`; omits both when `false`.
  - Agent-neutral copy check for `FrameRouter` uncertain messages (no `"Codex"` substring).

- [ ] **Step 2: Run Android unit tests to verify they fail**
  Run: `cd android && ./gradlew :app:testDebugUnitTest --tests "dev.modex.CreateProjectTest" --tests "dev.modex.ProtocolTest"`
  Expected: FAIL.

- [ ] **Step 3: Implement `Protocol.kt`, `CreateProjectHelpers` (in `CreateProjectSheet.kt`), `ModexViewModel.kt`, `FrameRouter.kt`, `WorkspaceDialogs.kt`**
  - Update `DeleteProjectDialog` text to `"Remove project “$label”$detail from Modex? Files on disk are kept, and conversations in this project move to Recents."`.
  - Update `FrameRouter.kt:26-27` to remove `"Codex"`.
  - Wire `projects/list` to capture `default_projects_dir`, `projects/create` response/error/uncertain handling to set `projectCreateError` or `createdProjectEvent` + `lastProjectParent`.

- [ ] **Step 4: Run Android unit tests to verify green**
  Run: `cd android && ./gradlew :app:testDebugUnitTest :app:testReleaseUnitTest`
  Expected: ALL unit tests PASS.

- [ ] **Step 5: Commit Task 4**
  Commit message: `feat(android): wire project_init capability, ViewModel state, and agent-neutral copy`

---

### Task 5: Android Phone-First `CreateProjectSheet` & `WorkspaceShell` Handoff

**Files:**
- Create: `android/app/src/main/java/dev/modex/CreateProjectSheet.kt`
- Modify: `android/app/src/main/java/dev/modex/WorkspaceShell.kt`
- Modify: `android/app/src/main/java/dev/modex/ChatWorkspace.kt`
- Modify: `android/app/src/main/java/dev/modex/MainActivity.kt`
- Create: `android/app/src/androidTest/java/dev/modex/CreateProjectSmoke.kt`
- Modify: `android/app/src/androidTest/java/dev/modex/ModexSmokeRunner.kt`

**Interfaces:**
- Consumes: Task 4 ViewModel state (`defaultProjectsDir`, `lastProjectParent`, `projectCreating`, `projectCreateError`, `createdProjectEvent`, `createProject`, `clearProjectCreateError`, `consumeCreatedProjectEvent`, `refreshProjects`).
- Produces:
  - `CreateProjectSheet` (`ModalBottomSheet`) shown when `backendCapabilities.projectInit == true`:
    - Segmented mode toggle: `Create new` (default) | `Existing folder`.
    - `Create new`: `Project name`, editable `Parent folder` (pre-filled `lastProjectParent` → `defaultProjectsDir` → `~`) + `Browse…` (opens `RemoteFilePicker` returning picked directory without losing typed inputs), editable auto-slug `Folder name` + live full path preview, `Initialize Git` switch (default ON), `Open new chat` switch (default ON).
    - `Existing folder`: `Folder` display + `Browse…` (`RemoteFilePicker`), `Project name` (auto-filled from folder basename), `Initialize Git` switch (default OFF), `Open new chat` switch (default ON).
    - Keeps inputs and reuses the SAME `idempotencyKey` on retry after error/disconnect; regenerates `idempotencyKey` only when inputs change or sheet opens fresh.
    - On success (`createdProjectEvent`): closes sheet and if `openNewChat == true`, calls `WorkspaceShell.openNewChat(project.roots.first(), project.id)` opening `NewConversationDialog` bound to the new project.
  - Legacy fallback: when `!backendCapabilities.projectInit`, `onNewProject` still runs the legacy `RemoteFilePicker` → `AlertDialog` path unchanged.

- [ ] **Step 1: Implement `CreateProjectSheet.kt` and wire `WorkspaceShell.kt`, `ChatWorkspace.kt`, `MainActivity.kt`**
  - Keep compact Mocha layout (`titleMedium` `"New project"` header, `10.dp`–`12.dp` corners, scrollable sheet content for small screens + IME keyboard padding).
  - Trigger `onRefreshProjects()` on sheet open if `defaultProjectsDir` and `lastProjectParent` are both blank.

- [ ] **Step 2: Write `CreateProjectSmoke.kt` instrumentation smoke & register `"create-project"` in `ModexSmokeRunner.kt`**
  Cover:
  - Opening `CreateProjectSheet` in `Create new` mode: typing `"Checkpoint Demo"` auto-generates folder `"checkpoint-demo"` and previews `"/home/dev/Workspace/checkpoint-demo"`; editing Parent folder to `"/opt/test"` displays error `"permission denied"` inline while preserving typed inputs; changing parent back to `"/home/dev/Workspace"` and submitting sends `projects/create` with `create_dir=true, init_git=true`; host reply closes sheet and hands off directly to `NewConversationDialog` pre-bound to the created project!
  - Switching to `Existing folder` verifies `Initialize Git` defaults OFF.
  - `DeleteProjectDialog` displays `"from Modex?"` (never `"from Codex?"`).

- [ ] **Step 3: Build & run unit tests + lint + androidTest compilation**
  Run: `cd android && ./gradlew :app:testDebugUnitTest :app:testReleaseUnitTest :app:lintDebug :app:lintRelease :app:assembleDebug :app:assembleDebugAndroidTest`
  Expected: ALL PASS, 0 lint errors.

- [ ] **Step 4: Commit Task 5**
  Commit message: `feat(android): add phone-first CreateProjectSheet with Git init and chat handoff`

---

### Task 6: Docs, Independent `pro` Review, Full Verification, PR/Merge & Paired Delivery

**Files:**
- Modify: `docs/agents.md`, `docs/vi/agents.md`, `docs/status.md`, `docs/vi/status.md` (concise updates noting agent-neutral Modex projects & quick creation)
- Modify: `WORKPLAN.json`, `PROJECT_STATE.md` (after merge & verification)

- [ ] **Step 1: Update EN/VI docs concisely & commit**
- [ ] **Step 2: Spawn independent read-only `reviewer` (`Model: "pro"`) on full branch diff `main..HEAD`**
  Fix any Critical/Important/valid Minor findings with regression tests and re-verify until APPROVED.
- [ ] **Step 3: Run full verification suite**
  - Go: `umask 022 && go vet ./... && go test -race -count=1 ./... && GOOS=windows go build ./...`
  - Python: `scripts/test_*.py` against freshly built `modex-host`
  - Android: Debug + Release unit tests & lint; signed FCM APK (`v0.1.0-dev.62`, `versionCode = 100`) verified with `check_release_code.py`, `verify_release_apk.py`, `aapt2` (`modex-cloud-fcm`)
  - Headless emulator (`Pixel_4_XL`): encrypted `99 -> 100` upgrade, FCM cold launch, `create-project` + `checkpoints` + regression smokes, real SSH `--journal-recovery`, then clean emulator shutdown.
- [ ] **Step 4: Open PR, wait for 5/5 CI green, merge with `--merge`, tag `v0.1.0-dev.62`, publish signed FCM GitHub pre-release, stage APK under `.modex/previews/`, install verified `modex-host` + `modex`, update `WORKPLAN.json` + `PROJECT_STATE.md`, and arm ONE 30s delayed external `dev.modex.host.service` restart as the final operational step.**
