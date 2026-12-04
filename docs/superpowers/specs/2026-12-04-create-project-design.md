# Agent-Neutral Create Project & Project Registry Design

- **Date:** 2026-12-04
- **Status:** Ready for approval (Builder Check completed & resolved)
- **Scope:** Go host (`modex-host`: unified multi-agent & standalone OpenCode) + Android app (`dev.modex`)
- **Size:** Full project (cross-stack host storage, wire protocol, runtime overlay, and mobile UX)

---

## 1. Intent & Why

Creating a project from Modex on a phone currently requires navigating an SFTP file browser starting at `~`, manually creating a folder over SFTP, selecting that folder, and only then typing a project name into a minimal dialog (`MainActivity.kt:114-133`). On the host side, `projects/create`, `projects/list`, and `projects/delete` are hard-wired to `codex app-server` (`internal/bridge/projects.go:103-140`, `cmd/modex-host/agent_chat.go:1059-1117`): the directory must already exist on disk, `git init` is unsupported, standalone OpenCode hosts block project creation/deletion entirely, and the Android delete dialog still asks *"Remove project … from Codex?"*.

This breaks Modex's core architecture rule (**hosts and projects must be agent-neutral**) and adds pointless friction to the most common mobile workflow: spinning up a fresh workspace folder with Git initialized and immediately opening a chat in it (with Codex, Antigravity, OpenCode, or any future runtime) so file diffs and Checkpoints/Undo work from turn one.

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
1. **Fast mobile project creation (2-tap happy path):** Tapping **New project** opens a dedicated sheet directly — no forced SFTP detour — defaulting to creating a new folder under a host-suggested parent directory (e.g., `~/Workspace/<slug>`), with optional `git init` (default ON) and optional immediate **New conversation** launch (default ON) bound to the created project.
2. **Existing-folder attachment preserved:** Users can switch to **Existing folder** inside the same sheet, pick an existing remote folder via the existing SFTP picker, and optionally run `git init` if desired (default OFF).
3. **Agent-neutral Modex project registry (`projects.json`):** `modex-host` owns a private `0700`/`0600` project registry independent of Codex, working identically in unified `modex-host` and standalone `--backend opencode`, and even if `codex app-server` is unavailable.
4. **Multi-runtime read overlay:** `projects/list` merges Modex's own projects with best-effort read-only discovery from Codex Desktop (`project/list`) and OpenCode Desktop/CLI (`GET /api/project`), deduplicated by canonical root path, with tombstone hiding when a user removes an externally discovered project from Modex.
5. **Cross-runtime chat compatibility:** Starting chats with Codex, Antigravity, or OpenCode inside a Modex-created project works reliably, groups conversations under the project in `SessionsScreen`, and supports Checkpoints/Undo immediately.
6. **Backward compatibility & version skew:** Connecting the new Android APK to an older `modex-host` (`v0.1.0-dev.61` or earlier) gracefully falls back to the legacy existing-folder flow without sending unsupported parameters; connecting an older APK to the upgraded `modex-host` continues to work unchanged.

### Non-Goals
- **No project scaffolding templates** (no README, `.gitignore`, license, or language boilerplate generators).
- **No git remote / clone / branch / initial commit workflows** during project creation (only clean `git init`).
- **No destructive filesystem deletion:** Removing a project from Modex NEVER deletes files or folders on disk.
- **No mandatory agent selection during project creation:** Per `AGENTS.md`, projects stay agent-neutral; choosing the initial agent happens in the **New conversation** dialog. (The `projects.json` schema reserves an optional `default_agent` field for future use, unused in UI today.)
- **No two-way write sync to Codex Desktop's sidebar** (see Approaches below).
- **No Antigravity project-list discovery:** Antigravity's ACP protocol exposes sessions with `cwd` only, not a project registry RPC; Antigravity sessions automatically group into Modex projects via `project_id` / root path matching.

### Anti-Goals (Failure Conditions Even If Code "Works")
- **Zombie projects:** Deleting a project whose folder also exists in Codex Desktop or OpenCode and watching it immediately reappear on the next `projects/list` refresh.
- **Dangerous filesystem mutations:** Running `git init` inside `$HOME` or `/`, invoking `sudo`/elevated privileges, swallowing `EACCES`/`EROFS` instead of surfacing a clear `permission denied` error, following symlinks unsafely, or leaving newly created folders behind when `git init` fails.
- **Codex `thread/start` rejection:** Forwarding a Modex-owned `proj_*` ID verbatim to `codex app-server`'s `thread/start` where Codex does not recognize that ID.
- **Blocking `projects/list` on slow/offline runtimes:** Letting a stopped/unreachable OpenCode daemon or slow Codex call block or fail `projects/list`.
- **Lost user input on transient mobile errors:** Dismissing the Create Project sheet before the RPC succeeds or regenerating `idempotency_key` on retry so a reconnect causes a spurious `"folder already exists"` failure.

---

## 3. Constraints & Existing Code Grounding

- **Private host state pattern:** `cmd/modex-host/supervisor.go:111` already passes `MODEX_AGENT_STATE_DIR=<stateDir>/agent-chats` to the bridge child for both `codex` (unified) and `opencode` backends. `internal/conversation/store.go` (`conversations.json`) and `internal/checkpoint/git_store.go` (`checkpoints/index.json`) establish the private `0700` dir / `0600` atomic temp-file-rename + `O_NOFOLLOW` pattern.
- **Standalone workspace guard:** `internal/hoststate/standalone.go` defines `CanonicalPath`, `StandaloneDir` (`~/Documents/Modex`), `LegacyStandaloneDir` (`~/Documents/Codex`), and `IsStandaloneWorkspace`. Projects must not point to standalone scratch directories.
- **Wire framing & strict allowlists:**
  - `internal/bridge/protocol.go` `DecodeCommand` already accepts `"projects/create"`, `"projects/delete"`, `"projects/list"`.
  - `internal/bridge/server.go:110-116` and `internal/opencode/server.go:40-41` enforce strict per-method parameter allowlists. Legacy hosts reject unknown keys on `projects/create`, so new parameters (`create_dir`, `init_git`) MUST be gated behind a new capability (`"project_init"`).
- **Android project grouping:** `SessionSettings.kt:619-635` (`projectSessions`) groups threads by explicit `projectMembership[threadId]` first, and falls back to longest-prefix matching `threadWorkspaces[threadId]` against `RemoteProject.roots`.
- **Android encrypted persistence:** `ModexViewModel.kt:300-395` persists per-host state in one encrypted JSON blob; additive optional keys (`last_project_parent`) preserve seamless in-place upgrades (`versionCode 99 -> 100`).
- **Android UI rules (`AGENTS.md`):** Compact headers (`titleMedium` or smaller), Catppuccin Mocha palette + blue accent, restrained corner radii.

---

## 4. Approaches Considered

### Approach A — Modex-owned `projects.json` + Agent-Neutral Read Overlay *(Selected)*
- **How it works:** Modex persists its own projects and `hidden_roots` tombstones in `<MODEX_AGENT_STATE_DIR>/projects.json`. `projects/create` executes completely inside `modex-host` (`mkdir` + optional `git init` + save `proj_<hex>`). `projects/list` merges Modex's store with best-effort read-only discovery from Codex Desktop and OpenCode Desktop/CLI, deduplicating by canonical root path (priority: `Modex > Codex > OpenCode`). For Codex `threads/start` on a non-Codex project ID, `modex-host` omits `projectId` from the upstream Codex RPC (passing `cwd` only) and records `ProjectID` in `conversations.json` so `threads/{start,list,read,resume,fork}` emit the matching Modex `projectId`.
- **Tradeoffs:** Single clean source of truth for Modex; works identically with or without Codex; zero two-way sync races or upstream timeout latency on project creation; ready for future project metadata (`default_agent`). Only limitation: newly created Modex projects do not automatically appear in Codex Desktop's own sidebar (though Codex threads started in that folder remain visible in Codex Desktop, and OpenCode Desktop automatically discovers the project on first OpenCode session).

### Approach B — Modex-owned `projects.json` + Best-Effort Dual-Write to Codex Desktop *(Not Selected)*
- **How it works:** Same as Approach A, plus best-effort `project/create` / `project/delete` mirroring to `codex app-server` and maintaining a bidirectional ID mapping (`proj_* <-> codex_id`).
- **Tradeoffs:** Newly created projects would appear in Codex Desktop's sidebar too, at the cost of split-brain state when renamed/deleted externally, dual-ID bookkeeping, and extra Codex RPC latency/failure modes. Rejected as unnecessary complexity.

### Approach C — Extend Codex `project/create` Wrapper With `mkdir` + `git init` *(Rejected)*
- **How it works:** Keep `codex app-server` as the sole registry and add `mkdir`/`git init` before forwarding `project/create`.
- **Tradeoffs:** Violates the core requirement to decouple projects from Codex; stays broken for standalone OpenCode and non-Codex hosts.

---

## 5. Host Architecture & Contracts

### 5.1 New Package: `internal/projects/`

Create an agent-neutral package `internal/projects` with private file helpers (`private_unix.go`, `private_windows.go`, matching `internal/conversation/`).

#### On-Disk Storage (`<MODEX_AGENT_STATE_DIR>/projects.json`)
- Directory validated/created as private `0700`; file opened with `O_NOFOLLOW` / `0600` (same-UID regular file check on Unix) and written atomically via temp file + `Sync` + `Rename`, with in-memory rollback if save fails.
- Bounded file read (`maxStoreFileBytes = 4 MiB`), bounded project count (`maxProjects = 1024`), bounded tombstone count (`maxHiddenRoots = 2048`), bounded idempotency ledger (`maxIdempotencyEntries = 256`, pruned FIFO by `created_at`).
- Schema (`version: 1`):
  ```json
  {
    "version": 1,
    "projects": [
      {
        "id": "proj_<24-hex>",
        "name": "checkpoint-demo",
        "root": "/home/warmdev/Workspace/checkpoint-demo",
        "default_agent": "",
        "created_at": 1796340000000,
        "updated_at": 1796340000000
      }
    ],
    "hidden_roots": [
      "/home/warmdev/old-external-repo"
    ],
    "idempotency": [
      {
        "key": "uuid-...",
        "project_id": "proj_...",
        "name": "checkpoint-demo",
        "root": "/home/warmdev/Workspace/checkpoint-demo",
        "create_dir": true,
        "init_git": true,
        "created_at": 1796340000000
      }
    ]
  }
  ```
- **When `MODEX_AGENT_STATE_DIR` is empty** (e.g., direct `--serve` tests without supervisor): fall back to an in-memory `Store` (no disk writes unless a state dir is configured) OR a caller-supplied path so unit tests remain isolated and clean.

#### Path & Filesystem Safety Rules (Locked Down)
All `projects/create` requests enforce these invariants before touching the filesystem:
1. **Input validation:**
   - `name`: trimmed non-empty, `1..256` UTF-8 bytes, no control characters (`unicode.IsControl`).
   - `idempotency_key`: trimmed non-empty, `1..256` bytes, no control characters.
   - `workspace`: non-empty, `<= 32768` bytes, no `\r`, `\n`, `\x00`. Accepts any absolute path (`filepath.IsAbs(workspace)`) OR user-home shorthand `~/...` (expanded to `os.UserHomeDir()` on host; rejects `~otheruser/...`). Must contain **no `..` path segments** in the raw input (checked by splitting on `/` and `filepath.Separator` before `filepath.Clean`).
   - `create_dir`, `init_git`: optional booleans (default `false`); reject non-boolean/null values with a clear error.
2. **Forbidden targets:**
   - Reject filesystem root (`/`, or Windows volume root `C:\` where `filepath.Dir(clean) == clean`).
   - Reject standalone workspaces (`hoststate.IsStandaloneWorkspace(target)` — both `~/Documents/Modex` and `~/Documents/Codex`).
   - Reject `$HOME` itself (canonicalized) whenever `create_dir == true` OR `init_git == true` (never allow creating `$HOME` or running `git init ~`).
3. **Directory existence & creation (any writable path, never `sudo`):**
   - Normalize via `hoststate.CanonicalPath` (which resolves symlinks on the nearest existing ancestor when leaf/intermediate directories do not yet exist).
   - **Idempotency check runs BEFORE filesystem creation:**
     - Look up `idempotency_key` in the store against the canonicalized target path:
       - If found AND `(entry.Root == targetRoot && entry.Name == trimmedName && entry.CreateDir == createDir && entry.InitGit == initGit)`:
         - If the project still exists in `projects` AND the directory exists on disk, return the existing project with its current `is_git_repo` status (idempotent success!).
         - If the project was subsequently deleted, reject with `"idempotency key already used for a deleted project"`.
       - If found with different parameters, reject with `"idempotency_key conflict"`.
   - **`create_dir == true`:**
     - Allowed at **any** path on the host where the unprivileged `modex-host` OS user has write permission — including creating missing intermediate/parent directories on the fly. **Never** elevate privileges or invoke `sudo`.
     - Refuse if target path already exists (`os.Lstat(target)` succeeds — file, symlink, or existing directory): return `"folder already exists; choose another name or switch to Existing folder"`.
     - Walk upward from `target` to find the nearest existing ancestor, verify that ancestor is a real directory (`os.Stat` → `IsDir()`; if a regular file blocks the path, return a clear error), and record the exact list of missing directories to create (top-to-leaf).
     - Create missing directories step-by-step using `os.Mkdir(dir, 0755)` (tracking every directory actually created by *this* call for exact rollback).
     - If `os.Mkdir` fails with `os.ErrPermission` / `syscall.EACCES` / `syscall.EROFS` (for example under `/opt`, `/etc`, `/root`, or a read-only mount requiring `sudo`), roll back any directories created earlier in this call and return an explicit **`"permission denied: cannot create folder without elevated privileges"`** error!
     - Verify `os.Lstat(target)` is a real directory (not a symlink) and re-canonicalize to `canonRoot`.
   - **`create_dir == false`:**
     - Target MUST already exist and be a directory (`os.Stat` → `IsDir()`). If `os.Stat` fails with permission error, surface `"permission denied"` clearly. Resolve symlinks via `filepath.EvalSymlinks` to obtain `canonRoot`.
4. **Optional Git Initialization (`init_git == true`):**
   - Check `os.Lstat(filepath.Join(canonRoot, ".git"))`:
     - If `.git` already exists (file or dir): treat as already initialized (`is_git_repo = true`, no command executed).
     - Otherwise: execute `git init` with `cmd.Dir = canonRoot`, **stripped `GIT_*` environment variables** (same `cleanGitEnv` helper pattern as `internal/checkpoint/git_store.go`), and a `10s` context timeout.
   - **Rollback on failure:** If `git init` fails (e.g., `git` missing, permission error, timeout) OR saving `projects.json` fails:
     - Check `exec.LookPath("git")` **before** creating any directories when `init_git == true` so missing `git` never touches the filesystem.
     - If `git init` or `projects.json` save still fails after creating directories:
       - For `create_dir == true`: best-effort clean up any partial `.git` created inside the brand-new leaf directory, then remove **only** the directories created by *this* call from leaf back up to the first newly-created ancestor using `os.Remove` (never deleting pre-existing directories!).
       - If `git init` failed due to permission error (e.g., read-only existing folder in `Existing folder` mode), surface `"permission denied"` clearly.
5. **Store registration & deduplication:**
   - **Duplicate check across all currently visible projects (`ProjectManager` merged view):**
     - If `canonRoot` is ALREADY visible in `projects/list` (whether `source == "modex"`, `source == "codex"`, or `source == "opencode"`), reject with `"project already exists for this folder"`. *(Our call: preserves intact Codex Desktop `projectId` linkage and guarantees one visible project per folder in Modex; if the user previously removed/hid that folder so it is NOT visible in `projects/list`, re-adding it succeeds below!)*
   - Remove `canonRoot` from `hidden_roots` (so explicitly re-adding a previously removed/hidden folder always succeeds and promotes it into `projects.json`).
   - Generate `id = "proj_" + randomHex(12)`, save atomically to `projects.json`, record idempotency entry, and return:
     ```json
     {
       "project": {
         "id": "proj_...",
         "name": "checkpoint-demo",
         "roots": [{"path": "/home/warmdev/Workspace/checkpoint-demo"}],
         "source": "modex",
         "is_git_repo": true
       }
     }
     ```

### 5.2 Multi-Runtime Read Overlay (`projects/list`) & Default Parent Directory

Create a host-level `ProjectManager` (in `internal/projects/manager.go` or `cmd/modex-host/projects.go`) wrapping `*projects.Store` and pluggable read-only external project providers:

```go
type ExternalProject struct {
    ID     string
    Name   string
    Roots  []string
    Source string // "codex" or "opencode"
}

type ExternalProvider interface {
    Source() string
    ListProjects(ctx context.Context) ([]ExternalProject, error)
    // DeleteProject is optional (nil or unsupported for read-only providers like OpenCode).
    DeleteProject(ctx context.Context, id string) error
}
```

#### Registered External Providers
1. **Codex Provider** (unified `modex-host` only):
   - Fetches Codex `project/list` (paginated up to 20 pages, bounded `3s` timeout per call).
   - Supports `DeleteProject` via Codex `project/delete`.
   - If Codex is unreachable or returns an error, log/degrade silently and return empty external slice — **never fail `projects/list`**.
2. **OpenCode Provider** (unified `modex-host` via `opencode.Router`, and standalone `--backend opencode` via its existing `opencode.Client`):
   - **Unified `modex-host`:** Add `Router.ListProjects(ctx context.Context)` that queries `GET /api/project` from:
     - the external OpenCode service (ONLY if `service.json` exists & validates — reusing the hardened `readExternalService` + loopback HTTP client; **never** spawning a new `opencode serve` binary just for `projects/list`!), and
     - the managed `r.process` ONLY if it is already running (`r.process != nil`).
     - Bounded `2s` timeout; errors are non-fatal (returns empty slice).
   - **Filtering OpenCode projects:** Skip entries with empty roots (`global`), skip standalone scratch dirs (`hoststate.IsStandaloneWorkspace`), and skip roots that do not currently exist as directories on disk (`os.Stat` check — eliminates stale deleted worktrees/temp dirs from OpenCode's history).
   - Read-only (`DeleteProject` returns unsupported; deleting hides via Modex `hidden_roots`).

#### Merge, Deduplication & Response Shape
1. Query external providers in parallel under bounded timeouts (`<= 3s` total budget).
2. Canonicalize every root path (`hoststate.CanonicalPath`).
3. Build merged list with deterministic priority:
   - **Priority 1:** Modex `projects.json` entries (always included; `source: "modex"`).
   - **Priority 2:** Codex external projects whose canonical primary root is NOT in Modex's projects and NOT in `hidden_roots`. (Skip if all roots are standalone scratch dirs.)
   - **Priority 3:** OpenCode external projects whose canonical primary root is NOT already seen and NOT in `hidden_roots`.
4. Maintain an in-memory snapshot index (`byID`, `byCanonicalRoot`) refreshed on `List`/`Create`/`Delete` (plus lazily refreshed when `ValidateProject` or `Delete` sees an uncached external ID).
5. **Default Parent Directory (`default_projects_dir`):**
   - Resolve once per `projects/list` call:
     1. Compute `home, err := os.UserHomeDir()`.
     2. Check `filepath.Join(home, "Workspace")`: if `os.Stat` succeeds and `IsDir()`, return its canonical path.
     3. Else check `filepath.Join(home, "workspace")`: if exists and `IsDir()`, return its canonical path. *(Our call: nice fallback for lowercase Linux setups; falls back cleanly to `home` if neither exists.)*
     4. Else return canonical `home`.
6. **Pagination & wire shape:**
   - Honor optional `limit` (default `100`, capped at `200`) and `cursor` (numeric offset string) cleanly.
   - Response JSON (100% additive & backwards-compatible with existing `readProjects` in `SessionSettings.kt`):
     ```json
     {
       "data": [
         {
           "id": "proj_...",
           "name": "checkpoint-demo",
           "roots": [{"path": "/home/warmdev/Workspace/checkpoint-demo"}],
           "source": "modex"
         }
       ],
       "next_cursor": null,
       "default_projects_dir": "/home/warmdev/Workspace"
     }
     ```

### 5.3 Cross-Runtime `threads/start`, `threads/list`, and `projects/delete` Interop

#### `threads/start` Validation & Codex Compatibility
1. Replace `validateAgentProject` (`cmd/modex-host/agent_chat.go:1059-1117`, which previously paged Codex `projects/list`) with `ProjectManager.ValidateWorkspace(ctx, projectID, workspace)`:
   - Runs for **ALL** runtimes (`codex`, `antigravity`, `opencode`, and any future runtime) whenever `project_id` is supplied on `threads/start` (not just `AttachOrder > 10`).
   - Resolves `workspace` with `hoststate.CanonicalPath` (and requires the directory to exist on disk) and verifies `projectID` exists in the merged project registry (Modex + Codex + OpenCode) with a matching canonical root.
2. **Codex `thread/start` decoupling (CRITICAL):**
   - Look up `projectID`'s source in `ProjectManager`:
     - If `source == "codex"`: pass `project_id` through to the Codex adapter unchanged (exact legacy behavior).
     - If `source == "modex"` or `source == "opencode"`: **strip `project_id`** from the command params passed to the Codex adapter (retaining `workspace` so Codex sets `cwd` properly!).
   - After `adapter.Handle(ctx, ...)` returns the new thread:
     - Persist `ProjectID = projectID` on the thread's `Conversation` record in `internal/conversation/store.go` (add optional `ProjectID string \`json:"project_id,omitempty"\`` field to `Conversation` + `SetProjectID(threadID, projectID)` / `ClearProjectID(projectID)` methods).
     - Stamp `"projectId": projectID` onto the returned `result["thread"]` object if absent so Android immediately sees the new thread inside the project without waiting for a refresh!
3. **Standalone `--backend opencode` compatibility (`internal/opencode/server.go`):**
   - Wire `ProjectManager` (with Modex `Store` + standalone OpenCode `Client` as external provider) into `serveOpenCodeBridge` (`cmd/modex-host/opencode_serve.go`).
   - Handle `projects/list`, `projects/create`, `projects/delete` through `ProjectManager` instead of rejecting `projects/create` & `projects/delete` as unsupported.
   - On `threads/start` with `project_id`: validate against `ProjectManager`; when `project_id` is Modex-owned (`proj_*`), do NOT assert `created.ProjectID == projectID` (OpenCode assigns its own internal project hash); instead preserve/annotate `"projectId": projectID` via `ProjectManager` root mapping!
4. **`threads/list`, `threads/read`, `threads/resume`, `threads/fork` Project Annotation:**
   - In `attachConversationToThreadResult` and `annotateConversationList` (`cmd/modex-host/agent_chat.go`):
     - If a thread already has a non-empty `projectId` from its runtime AND that `projectId` is NOT superseded/hidden by a Modex project at the same canonical root, keep it.
     - Otherwise, if the thread is NOT explicitly marked `"projectless": true`:
       1. If `Conversation.ProjectID` is set and still exists in `ProjectManager`, set `thread["projectId"] = conv.ProjectID`.
       2. Else if the thread's `cwd` matches a registered Modex project root (longest-prefix match via canonical path, excluding standalone dirs), set `thread["projectId"] = matched.ID`.
     - If a thread's `projectId` refers to a deleted/hidden project (e.g., after `projects/delete`), omit/clear `projectId` so it cleanly surfaces in Recents!

#### `projects/delete` Behavior (Zero Disk Deletion, Zero Zombies)
- Validates `confirm == true` and valid `project_id`.
- **Case 1 — `project_id` is a Modex project (`proj_*`):**
  1. Look up its `canonRoot`.
  2. Delete the record from `projects.json`.
  3. **Unconditionally** add `canonRoot` to `hidden_roots` in `projects.json`. *(Our call: guarantees zero cross-restart zombies even when OpenCode's lazy `r.process` or external `service.json` is offline at delete time; if the user ever wants that folder back in Modex later, `projects/create` in `Existing folder` mode explicitly clears `hidden_roots`.)*
  4. Clear `ProjectID` on any `conversations.json` records pointing to `project_id` (and ignore unknown/deleted `project_id` during read annotation so conversations cleanly surface in Recents across restarts).
  5. Return `{"deleted": true, "project_id": id}`.
- **Case 2 — `project_id` is a Codex-only external project:**
  1. Call Codex `project/delete` (if Codex is reachable).
  2. **Unconditionally** add `canonRoot` to `hidden_roots` (prevents OpenCode or an offline Codex restart from resurrecting it as a zombie; re-adding via Modex clears `hidden_roots`).
  3. Return `{"deleted": true, "project_id": id}`.
- **Case 3 — `project_id` is an OpenCode-only external project:**
  1. Add `canonRoot` to `hidden_roots` in `projects.json` (never mutates OpenCode's database or disk files).
  2. Return `{"deleted": true, "project_id": id}`.
- **Unknown `project_id`:** Return error `"project not found"`.
- **Disk safety invariant:** `projects/delete` NEVER calls `os.Remove` or `os.RemoveAll` on any workspace directory.

### 5.4 Capabilities & Wire Protocol Changes

1. **`internal/bridge/protocol.go`:** `projects/create`, `projects/delete`, `projects/list` are already in `DecodeCommand`. Add explicit wire-level tests covering `create_dir` and `init_git` params through both `DecodeCommand` and supervisor TCP attach!
2. **`internal/bridge/server.go` (`projects/create` allowlist):**
   - Allow optional `"create_dir"` and `"init_git"` alongside `"workspace"`, `"name"`, `"idempotency_key"` (for non-unified/legacy bridge unit coverage, while unified `modex-host` intercepts `projects/{list,create,delete}` inside `runtimeRegistryHandlerWithCheckpoints` BEFORE delegating to Codex!).
3. **`cmd/modex-host/runtime_catalog.go` (`readyCapabilities`):**
   - Unified host (`kind == "codex"`): keep existing capabilities and add **`"project_init"`**.
   - Standalone OpenCode (`kind == "opencode"`): add **`"projects"`**, **`"project_deletion"`**, and **`"project_init"`** (replacing read-only `"projects_read"` or keeping `"projects_read"` alongside `"projects"` so older APKs expecting `"projects_read"` keep working seamlessly!).
   - *(Note: verify whether any existing Python/Go tests assert the exact slice equality of `readyCapabilities("codex")` or `readyCapabilities("opencode")` and update those assertions explicitly during planning!)*
4. **Concurrency (`internal/bridge/server.go` background slots):**
   - Ensure `projects/list`, `projects/create`, `projects/delete` remain non-blocking relative to slow `agents/list` or active turns (keeping existing `TestProjectsListNotBlockedBehindSlowAgentsList` passing).

---

## 6. Android Architecture & UX Design

### 6.1 Capability & Protocol Updates (`Protocol.kt`, `SessionSettings.kt`, `ModexViewModel.kt`, `FrameRouter.kt`)

1. **`BackendCapabilities` (`Protocol.kt`):**
   - Add `val projectInit: Boolean = false` parsed from `"project_init" in keys`.
   - Keep `projects = "projects" in keys || "projects_read" in keys`, `projectCreation = "projects" in keys`, `projectDeletion = "project_deletion" in keys`.
2. **ViewModel State (`ModexViewModel.kt`):**
   - Add observable state:
     - `var defaultProjectsDir by mutableStateOf("")` (updated from `projects/list` result's `"default_projects_dir"`).
     - `var lastProjectParent by mutableStateOf("")` (persisted additively under `"last_project_parent"` in the encrypted per-host JSON snapshot; cleared when forgetting/switching host).
     - `var projectCreateError by mutableStateOf("")` (shown inline inside `CreateProjectSheet` rather than only in background toast/banner).
     - `var pendingCreatedProject by mutableStateOf<RemoteProject?>(null)` or a callback/event counter (`createdProjectEvent`) so when `projects/create` succeeds with `openNewChat == true`, `WorkspaceShell` immediately dismisses `CreateProjectSheet` and calls `openNewChat(workspace = project.roots.first(), projectId = project.id)`!
   - Update `createProject`:
     ```kotlin
     fun createProject(
         name: String,
         workspace: String,
         createDir: Boolean = false,
         initGit: Boolean = false,
         openNewChat: Boolean = false,
         idempotencyKey: String = UUID.randomUUID().toString(),
         rememberParent: String = "",
     )
     ```
     - When `backendCapabilities.projectInit` is **true**, include `"create_dir"` and `"init_git"` in `projects/create` params.
     - When `backendCapabilities.projectInit` is **false** (legacy host skew), omit `"create_dir"` and `"init_git"` completely so older hosts accept the RPC.
     - On **success** (`"projects/create"` response):
       - Merge returned `RemoteProject` into `projects` (`distinctBy { it.id }`).
       - If `rememberParent.isNotBlank()`, update `lastProjectParent = rememberParent` and persist.
       - Clear `projectCreating`, `projectCreateError`.
       - Emit completion signal (closing sheet, and if `openNewChat` was requested, opening `NewConversationDialog` pre-bound to the created project's `workspace` and `id`).
     - On **RPC error or uncertain disconnect**:
       - Clear `projectCreating`, set `projectCreateError` with the host's error message (or uncertain reconnect guidance), and **keep `CreateProjectSheet` open with the user's inputs and the SAME `idempotencyKey`** so pressing Retry after reconnecting is safely idempotent!
       - Only regenerate `idempotencyKey` when the user edits `name`, `workspace`, `createDir`, or `initGit`, or closes and reopens the sheet.
3. **Agent-neutral copy (`WorkspaceDialogs.kt`, `FrameRouter.kt`):**
   - `DeleteProjectDialog`: `"Remove project “$label”$detail from Modex? Files on disk are kept, and conversations in this project move to Recents."`
   - `FrameRouter.kt:26-27`: remove `"Codex"` mentions from uncertain project creation/deletion messages.

### 6.2 Phone-First `CreateProjectSheet` (`WorkspaceDialogs.kt` / `CreateProjectSheet.kt` + `MainActivity.kt` / `WorkspaceShell.kt`)

#### Behavior Matrix by Host Capability
- **New host (`backendCapabilities.projectInit == true`):** Tapping **New project** opens `CreateProjectSheet` directly (a `ModalBottomSheet` using Catppuccin Mocha palette, compact `titleMedium` header `"New project"`, restrained `10.dp`–`12.dp` radii).
- **Legacy host (`backendCapabilities.projectInit == false`):** Tapping **New project** falls back cleanly to the existing SFTP picker → simple name dialog (preserving 100% compatibility with `v0.1.0-dev.61` and older hosts).

#### `CreateProjectSheet` Layout & State Flow
1. **Header:** Compact `"New project"` (`titleMedium`, `SemiBold`) — no oversized hero block.
2. **Mode Selector (2 segmented chips/buttons):**
   - **`Create new`** *(default)*
   - **`Existing folder`**
3. **`Create new` Mode:**
   - **Project name** (`OutlinedTextField`, single-line, placeholder `"e.g. checkpoint-demo"`): validated `1..256` UTF-8 bytes, no ISO control chars.
   - **Parent folder** (`OutlinedTextField` + trailing **`Browse…`** button):
     - Pre-filled with `lastProjectParent.ifBlank { defaultProjectsDir }.ifBlank { "~" }`, **directly editable** so the user can type any absolute path (e.g., `/mnt/data/labs`, `/tmp/demo`) or `~/...` shorthand right on Android (host creates any missing intermediate folders automatically without sudo, or surfaces `permission denied` inline!).
     - Trailing **`Browse…`** button opens `RemoteFilePicker` (starting at current parent if it exists, else `"~"`; supports browsing anywhere on host and creating folders via SFTP). Selecting a folder updates Parent folder and returns to the sheet without losing the typed project name!
     - *(Note: If the host has not yet returned `defaultProjectsDir` and `lastProjectParent` is empty, `CreateProjectSheet` triggers a lightweight `projects/list` refresh on open so `~` resolves to the host's default directory automatically while still allowing immediate `~/...` or `/...` entry.)*
   - **Folder name** (`OutlinedTextField`, single-line, compact):
     - Auto-generated slug from **Project name** (`slugifyFolderName(name)`: lowercase ASCII/Unicode-safe letters & digits, spaces/punctuation collapsed to `-`, trimmed leading/trailing `-` and `.`, max 100 chars; rejects `.`, `..`, `/`, `\`).
     - As soon as the user manually edits **Folder name**, stop auto-overwriting it (unless they clear it back to empty).
   - **Full path preview** (below Folder name in `bodySmall`, `Mocha.Subtext`): `<parent>/<folderName>` (e.g., `/home/warmdev/Workspace/checkpoint-demo`).
   - **Toggle `Initialize Git`** *(default ON in `Create new`)*: `"Run git init in the new folder"`.
   - **Toggle `Open new chat`** *(default ON)*: `"Start a conversation in this project"`.
4. **`Existing folder` Mode:**
   - **Folder** card/row showing selected absolute path (or `"Choose a folder on host…"`), with **`Browse…`** button opening `RemoteFilePicker` (reusing existing SFTP directory chooser, which still allows creating nested subdirs if desired).
   - Selecting a folder auto-fills **Project name** with `projectName(path)` if the name field is still blank or matched the previous folder name.
   - **Project name** (`OutlinedTextField`, single-line).
   - **Toggle `Initialize Git`** *(default OFF in `Existing folder`)*: `"Run git init if not already a Git repo"`.
   - **Toggle `Open new chat`** *(default ON)*: `"Start a conversation in this project"`.
5. **Inline Error & Actions:**
   - If `projectCreateError.isNotBlank()`, show a compact `Mocha.Danger` inline message inside the sheet above the action buttons.
   - Bottom row: **`Cancel`** (`TextButton`) and **`Create project`** (`Button` with `Mocha.Accent`, showing a compact `16.dp` `CircularProgressIndicator` while `projectCreating`).
   - Dismissing the sheet is blocked while `projectCreating` is in flight (or cleanly leaves the request tracked if user navigates away, matching existing dialog conventions).
   - Disconnecting closes `RemoteFilePicker` (which needs SFTP) while keeping `CreateProjectSheet` inputs intact or showing `"Disconnected — reconnect to retry"` if an error occurred! *(Actually: if disconnected before submitting, disabling the Create button with a `"Host disconnected"` hint is friendlier than silently wiping what the user typed!)*

#### Handoff to `NewConversationDialog` (`Open new chat == true`)
- Currently `MainActivity.kt` hosts `projectBrowser`/`projectFolder` outside `WorkspaceShell`, whereas `WorkspaceShell.kt:242-252` owns `openNewChat(workspace, projectId)`.
- Wire `CreateProjectSheet` either directly inside `WorkspaceShell` (receiving `onPickRemoteFolder` callback from `MainActivity` for `RemoteFilePicker`, or hoisting `pendingOpenNewChatProject: RemoteProject?` into `WorkspaceShell` via `LaunchedEffect`) so when `projects/create` succeeds with `openNewChat == true`, `WorkspaceShell` seamlessly invokes `openNewChat(project.roots.first(), project.id)` (which opens `NewConversationDialog` pre-populated with the new project and refreshes models/agents for that workspace!).

---

## 7. Verification & Testing Plan

1. **Go Host Unit & Concurrency Tests (`umask 022 && go vet ./... && go test -race -count=1 ./...`):**
   - `internal/projects/`: atomic `0600` persistence + rollback, idempotency replay & conflict detection, path traversal (`..`) / root (`/`) / `$HOME` / standalone (`~/Documents/Modex`, `~/Documents/Codex`) rejection, `~/...` shorthand expansion, multi-level unprivileged directory creation (`create_dir: true`) + explicit `"permission denied"` error on `0555`/read-only parent + refusal on existing target folder, `git init` with stripped `GIT_*` env, no-op when `.git` exists, exact newly-created-chain rollback when `git` is missing or fails, `hidden_roots` tombstone hiding & re-add un-hiding, canonical-path dedup priority (`Modex > Codex > OpenCode`), concurrent access under `-race`.
   - `cmd/modex-host/`: merged `projects/list` (Codex + OpenCode + Modex, partial provider failure resilience, `default_projects_dir` resolution), `threads/start` for Codex on a Modex `proj_*` (verifying `projectId` is stripped upstream, `cwd` is preserved, `Conversation.ProjectID` is persisted, and `threads/list` annotates `projectId`), `threads/start` for Antigravity & OpenCode on a Modex `proj_*`, `projects/delete` across Modex / Codex / OpenCode / shadowed-root (zero zombie reappearance, zero disk deletion), standalone `--backend opencode` `projects/{create,list,delete}` + `threads/start`, and **wire-level black-box supervisor TCP attach test** sending `projects/create` (with `create_dir` & `init_git`), `projects/list`, and `projects/delete` through `bridge.DecodeCommand` + `supervisor.Server`.
   - Cross-compile check: `GOOS=windows go build ./...` + `scripts/test_*.py` supervisor suite against built `modex-host`.
2. **Android Tests:**
   - Unit tests (`:app:testDebugUnitTest`, `:app:testReleaseUnitTest`, `:app:lintDebug`, `:app:lintRelease`): `BackendCapabilities.fromReady` (`project_init`, standalone OpenCode capabilities, legacy host fallback), `slugifyFolderName` edge cases (spaces, punctuation, Unicode, `.`/`..`, length bounds), `projects/create` request payload gating (`projectInit = true` vs `false`), idempotency key stability across retry vs reset on input edit, `default_projects_dir` & `last_project_parent` persistence/restore, `DeleteProjectDialog` agent-neutral text.
   - Headless emulator (`Pixel_4_XL`): in-place encrypted upgrade (`99 -> 100`), Firebase FCM cold launch, Compose UI smoke covering `CreateProjectSheet` (`Create new` → live preview → `Initialize Git` + `Open new chat` → `NewConversationDialog` handoff, `Existing folder` mode, inline error preservation), and existing regression smokes.
3. **End-to-End Checkpoint Sanity Check:**
   - Verify creating a new project via `projects/create {create_dir: true, init_git: true}` immediately enables Checkpoints/Undo on its first turn (and is not treated as a standalone workspace).

---

## 8. Sensible Defaults & Calls Made by Designer (For Review)

- **`Initialize Git` default by mode:** Default **ON** in `Create new` mode (brand-new folder), default **OFF** in `Existing folder` mode (avoids surprising mutations to existing folders, still toggleable ON).
- **Default parent folder probe order:** Remembered `last_project_parent` (per host) → host's `default_projects_dir` (`~/Workspace` → `~/workspace` → `~`) → user can always pick any folder via `Change…` (SFTP).
- **Any writable path & multi-level creation without `sudo` (user decision):** `create_dir: true` allows creating missing intermediate and leaf folders at any path the unprivileged host user can write (including editable `Parent folder` + `~/...` shorthand on Android), never invokes `sudo`, and surfaces OS `EACCES`/`EROFS` cleanly as `"permission denied"` inline in the sheet. Rollback removes only the exact directories newly created by that failed call.
- **No cold-spawning OpenCode on `projects/list`:** OpenCode project discovery reads from an already-running external (`service.json`) or already-started managed OpenCode server with a `2s` cap so opening Sessions stays snappy when OpenCode isn't running.
- **Standalone `--backend opencode` included:** Upgrading standalone `--backend opencode` to share `ProjectManager` (gaining `projects`, `project_deletion`, `project_init`) ensures true agent-neutral parity everywhere with minimal extra code.
- **Unconditional `hidden_roots` tombstone on project delete (Builder Check #1):** Deleting any project (`Modex`, `Codex`, or `OpenCode`) unconditionally records its `canonRoot` in `hidden_roots` so an offline/lazy OpenCode or Codex instance can never resurrect it as a zombie later; explicitly re-adding that folder in `Existing folder` clears `hidden_roots`.
- **No shadowing already-visible projects (Builder Check #2):** `projects/create` rejects `"project already exists for this folder"` if `canonRoot` is already visible in `projects/list` (from Modex, Codex, or OpenCode), preserving Codex Desktop `projectId` linkage and keeping one clean entry per folder; hidden folders can always be re-added.
- **Agent-neutral copy everywhere:** Updated `DeleteProjectDialog` and uncertain project-operation messages in `FrameRouter.kt` to refer to Modex rather than Codex.

---

## 9. What's Left to the Builder

- Exact Kotlin file organization (adding `CreateProjectSheet` inside `WorkspaceDialogs.kt` vs a dedicated `CreateProjectSheet.kt` file).
- Exact Go helper placement (`internal/projects/` file split, `cleanGitEnv` reuse vs small local helper, and exact `Conversation.Store` method names).
- Exact pagination cursor encoding for merged `projects/list` (opaque offset token) and exact in-memory cache TTL/invalidation details inside `ProjectManager` (provided `Create`/`Delete` always invalidate immediately).
- Updating any existing Go/Python tests that assert the exact list of capability strings returned in `ready`.
