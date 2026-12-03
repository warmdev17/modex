# Agent-Neutral Checkpoint / Undo Design

**Date:** 2026-12-03
**Status:** Ready for Approval (builder check completed)
**Target Scope:** Go host (`internal/hoststate`, `internal/checkpoint`, `internal/execution`, `internal/bridge`, `internal/antigravity`, `internal/opencode`, `cmd/modex-host`) + Android (`Protocol.kt`, `Checkpoint.kt`, `ModexViewModel.kt`, `CheckpointSheet.kt`, `WorkspaceShell.kt`, `ChatPane.kt`, `ModexSheets.kt`)

---

## 1. Intent & Why

Mobile coding with autonomous agents (Codex, Antigravity, OpenCode) carries a high blast radius when an agent misunderstands a prompt or makes sweeping edits across multiple files while the user is away from their desktop keyboard. Today, recovering from a bad turn requires dropping to a terminal and untangling `git diff` / untracked files manually, and none of the three runtimes share a uniform native undo API.

Modex already opened the architectural seams in `v0.1.0-dev.59`:
- Go host: `internal/checkpoint` (`Store` interface + `ExecutionHooks`), `internal/execution.Coordinator` (`CheckAndBeforeStart` / `CompleteDetached` wired across Codex, Antigravity, and OpenCode), and `internal/conversation` (`conv_*` store).
- Android: `BackendCapabilities.checkpoints` flag in `Protocol.kt` / `SessionSettings.kt`, and `checkpointSlot` in `WorkspaceShell.kt` / `ChatPane.kt`.

This design turns those seams into a production, agent-neutral **Checkpoint / Undo** system owned by `modex-host` so every runtime gets automatic pre-turn workspace snapshots and safe, reversible file restoration from Android.

---

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
1. **Agent-neutral automatic capture:** Automatically capture a workspace snapshot right before every Modex-initiated `turn/start` across Codex, Antigravity, and OpenCode.
2. **Zero pollution of user Git:** Never touch the user's `.git/HEAD`, `.git/index`, `.git/refs`, `git stash`, or commit history.
3. **Works on both Git repos and non-Git folders** (including Git worktrees).
4. **Safe, surgical, reversible restore:**
   - Preview exact file changes (`added` / `modified` / `deleted`) before confirming.
   - Refuse restore when any active execution in the host coordinator shares the same canonical workspace or the target thread has pending decisions.
   - Automatically capture a `pre_restore` safety backup immediately before mutating files on disk so any restore can itself be undone in one tap.
   - Touch **only** paths that differ between the current workspace and target checkpoint (preserving mtimes on unchanged files, and leaving `.git/`, `.gitignore`d artifacts such as `node_modules/` / `build/` / `.privates/`, and skipped large files 100% untouched).
5. **Graceful degradation & backwards compatibility:** Older Android APKs ignore the new capability/events; older `modex-host` binaries without `"checkpoints"` simply hide checkpoint UI on Android; hosts without `git` installed omit `"checkpoints"` rather than breaking chat.

### Non-Goals (v1)
- Rewinding native LLM conversation transcripts inside Codex / Antigravity / OpenCode (chat history stays intact; Android clearly informs the user that Restore reverts workspace files only).
- Manual named bookmarks (`checkpoints/create`) or cross-host cloud backup of snapshots.
- Per-file / per-hunk partial restore (v1 restores the whole checkpoint snapshot).
- Checkpoints in standalone (projectless) scratch chats (`~/Documents/Modex` and legacy `~/Documents/Codex`): restoring a shared scratch folder from one standalone chat would silently affect files from unrelated standalone chats. New standalone chats across Codex, Antigravity, and OpenCode move from `~/Documents/Codex` to Modex's own agent-neutral `~/Documents/Modex` (`0700`, preserving existing `~/Documents/Codex` chats untouched), and checkpoints are enabled strictly for real project/workspace directories.
- Cross-session / CLI-originated external turns started outside `modex-host` or via desktop `modex --cli` TUI (only Modex-routed turns trigger `BeforeTurnStart`, keeping Codex and OpenCode consistent — *builder-check call*).
- Standalone legacy `--backend opencode` (`cmd/modex-host/opencode_serve.go`): v1 scopes checkpoints to the unified multi-agent host (`--supervise` / `agent_chat.go`, covering Codex, Antigravity, and OpenCode together); standalone `--backend opencode` omits `"checkpoints"` in v1 (*builder-check call*).

### Anti-Goals (Failure Conditions)
- Blocking or breaking `turn/start` if snapshot capture fails or times out (capture before a turn MUST be best-effort with a strict timeout; only explicit `Restore` fails loudly).
- Deleting `.gitignore`d files (`node_modules/`, `.env`, `.privates/`, Gradle/Go build caches) or oversized skipped binaries during restore.
- Leaving the workspace half-restored without first saving a `pre_restore` safety checkpoint.
- Introducing shell injection or path-traversal vulnerabilities via workspace paths, filenames, or checkpoint IDs.

---

## 3. Approaches Considered

| Approach | How It Works | Tradeoffs | Decision |
| --- | --- | --- | --- |
| **A. Isolated Shadow Git Store (Selected)** | Private bare Git repo (`0700`) under `<stateDir>/checkpoints/<workspace-hash>.git` invoked with `GIT_DIR`, `GIT_WORK_TREE`, and a temporary `GIT_INDEX_FILE`. | Zero touch to user `.git`; works identically in Git repos, worktrees, and non-Git folders; native `.gitignore`/symlink/exec-bit fidelity; content-addressed dedup (~30–100ms capture). Requires `git` CLI on host (degrades gracefully if absent). | **Selected** by user (`bradar`) |
| **B. Native Repo Shadow Refs** | Store `refs/modex/checkpoints/*` inside the workspace's own `.git`. | Fails on non-Git folders; messy in worktrees/submodules; mutates user's `.git/` directory (`objects/`, `refs/`, `git gc` interaction). | Rejected |
| **C. Pure-Go Blob Store** | Walk filesystem in Go, hash files to a custom blob store + JSON manifest. | No `git` dependency, but requires re-implementing nested `.gitignore` negation rules, global excludes, symlinks, and mode bits — high risk of snapshotting `node_modules/` or deleting ignored files on restore. | Rejected |

---

## 4. Architecture & Host Design (Go)

### 4.1 Storage Layout & Standalone Workspace Boundary (`internal/checkpoint/git_store.go`, `internal/hoststate/standalone.go`)

- **Agent-neutral standalone directory (`internal/hoststate/standalone.go`):**
  - `StandaloneDir()` resolves to `~/Documents/Modex` (created `0700` on demand) and replaces hardcoded `~/Documents/Codex` for new `standalone: true` chats across `internal/bridge/server.go`, `internal/antigravity/router.go`, `internal/opencode/router.go`, and `internal/opencode/server.go`.
  - Existing historical standalone threads stored under `~/Documents/Codex` remain fully readable and operable without migration.
  - `IsStandaloneWorkspace(dir string) bool` compares the canonicalized path against both `~/Documents/Modex` and legacy `~/Documents/Codex`. When true, `CaptureBefore` is a clean no-op, `checkpoints/list` returns `{ "data": [], "unsupported_reason": "standalone_workspace" }`, and `checkpoints/preview` / `checkpoints/restore` reject with `"checkpoints are only available in project workspaces"`.

All checkpoint state lives under `<agentStateDir>/checkpoints/` (created `0700`, verified via private-path checks matching `internal/conversation`):

```
<agentStateDir>/checkpoints/
├── index.json                     # 0600 atomic-rename metadata ledger across workspaces/threads
└── repos/
    └── <sha256(canonicalWorkspace)[:24]>.git/   # 0700 bare shadow Git repo
```

- **Canonical workspace key:** `filepath.EvalSymlinks` → `filepath.Clean` → `filepath.Abs` (falls back to `Clean(Abs)` if symlink resolution fails, rejecting non-directories, empty paths, and NUL/control characters).
- **Per-workspace lock:** In-memory `sync.Mutex` map keyed by canonical workspace path serializes all `CaptureBefore`, `Preview`, `Restore`, and `Prune` operations on the same workspace (never holding the global index mutex across `git` subprocess execution).
- **Temp index file:** Each `git` index operation uses a freshly created temp file (`os.CreateTemp(shadowRepoDir, "idx-*")`, removed in `defer`) passed via `GIT_INDEX_FILE` so concurrent/crashed commands never leave stale `index.lock` files.

### 4.2 Snapshot Exclusions & Limits

When capturing a workspace snapshot into the shadow Git repo:
1. **Exclude `.git` & embedded Git repos (*builder-check call*):** Always exclude the workspace's own `.git` directory/file (standard repos and Git worktrees). Any nested subdirectory containing its own `.git` entry (embedded sub-repository) is skipped as a whole directory rather than partially indexed or recorded as a broken gitlink.
2. **Respect ignore rules (*builder-check call*):**
   - For Git workspaces: sync workspace `.git/info/exclude` (resolved via `git rev-parse --git-path info/exclude`) into `<shadow>.git/info/exclude` alongside the fixed exclusion header (`.git`). Standard `.gitignore` files inside the worktree and global `core.excludesFile` are honored automatically by `git`.
   - For non-Git workspaces without a root `.gitignore`: write the repository's existing conservative default build/dependency ignores (matching `skippedWorkspaceDirs` in `internal/bridge/workspace_files.go`: `node_modules/`, `.venv/`, `venv/`, `build/`, `dist/`, `target/`, `.gradle/`, `.next/`, `__pycache__/`, `.cache/`) into `<shadow>.git/info/exclude` so plain folders don't stall on 100k vendored files.
3. **Oversized file protection & boundary-crossing safety (*builder-check call*):**
   - Before staging, enumerate non-ignored candidate files and exclude any regular file exceeding **`10 MiB`** (`maxFileBytes = 10 * 1024 * 1024`).
   - Persist the **complete** NUL-delimited skipped-path set (no 64-entry cap) in a private sidecar file `<shadow>.git/modex-skipped/<checkpoint-id>.nul` (`0600`), while storing only the integer count `skipped_large_files` in `index.json`.
   - **Restore boundary invariants:**
     - **Never delete previously skipped or ignored files:** If a `diff-tree` `D` entry (present now, absent in target) appears in the target checkpoint's skipped-paths sidecar OR is ignored by the target checkpoint's `.gitignore`, skip deleting it!
     - **Never overwrite an unbacked-up `> 10 MiB` file:** If a `diff-tree` `A`/`M`/`T` entry currently exists on disk with size `> 10 MiB` (meaning `pre_restore` excluded it and could not back it up), `PreviewRestore` flags it as a blocking conflict and `Restore` refuses with a clear actionable error (`"large_file_conflict: cannot safely overwrite >10 MiB file without backup"`) before mutating any file on disk!
4. **Capture timeout & best-effort policy:**
   - `CaptureBefore` runs with a bounded timeout (`8s`, derived from caller `ctx`).
   - If capture fails or times out (or workspace is empty/missing), `ExecutionHooks.BeforeTurnStart` returns `nil` so `turn/start` is **never blocked**.
   - Recording turn checkpoints that share an identical `Ref` (tree OID) with the previous checkpoint keeps 1-to-1 turn correspondence while deduplicating 100% of Git object storage.
5. **Retention & pruning:**
   - Keep at most **50** checkpoints per canonical workspace (`maxCheckpointsPerWorkspace = 50`).
   - When exceeded, drop the oldest checkpoints beyond 50 from `index.json`, delete their shadow refs (`refs/modex/chk/<id>`) and skipped-paths sidecars, and run non-blocking `git gc --auto` in a background goroutine (at most once every 20 prunes per repo).

### 4.3 Data Model (`internal/checkpoint/checkpoint.go`)

Extend `Checkpoint` cleanly (backwards-compatible additive JSON fields):

```go
type Checkpoint struct {
	ID                string    `json:"id"`                            // "chk_<unixms>_<rand8>"
	ConversationID    string    `json:"conversation_id,omitempty"`     // conv_* if resolved
	ThreadID          string    `json:"thread_id,omitempty"`           // native/routed thread ID
	TurnID            string    `json:"turn_id,omitempty"`
	Runtime           string    `json:"runtime,omitempty"`             // "codex" | "antigravity" | "opencode" | ...
	Workspace         string    `json:"workspace,omitempty"`           // canonical workspace path
	Kind              string    `json:"kind"`                          // "before_turn" | "pre_restore"
	CreatedAt         time.Time `json:"created_at"`
	Summary           string    `json:"summary,omitempty"`             // truncated 1-line prompt snippet (<= 120 chars)
	Ref               string    `json:"ref,omitempty"`                 // shadow git tree OID (40-hex)
	SkippedLargeFiles int       `json:"skipped_large_files,omitempty"`
}

type DiffEntry struct {
	Path   string `json:"path"`   // slash-normalized workspace-relative path
	Status string `json:"status"` // "added" | "modified" | "deleted" (what Restore WILL do to workspace)
}

type RestorePreview struct {
	CheckpointID  string      `json:"checkpoint_id"`
	FilesAdded    int         `json:"files_added"`    // restored deleted files
	FilesModified int         `json:"files_modified"` // reverted modified/type-changed files
	FilesDeleted  int         `json:"files_deleted"`  // removed files created after checkpoint
	Paths         []DiffEntry `json:"paths"`          // capped at 100 entries for wire safety
	Truncated     bool        `json:"truncated,omitempty"`
}

type RestoreResult struct {
	RestoredID        string      `json:"restored_id"`
	SafetyCheckpoint  Checkpoint  `json:"safety_checkpoint"`
	FilesAdded        int         `json:"files_added"`
	FilesModified     int         `json:"files_modified"`
	FilesDeleted      int         `json:"files_deleted"`
}
```

Extend `Store` interface (plus `NoopStore` defaults):
- `CaptureBefore(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error)`
- `CaptureAfter(ctx context.Context, ev execution.TurnEvent) (Checkpoint, error)` *(remains no-op in v1; pre-turn + pre-restore cover all restore points without doubling turn latency)*
- `List(ctx context.Context, threadID, conversationID, workspace string, limit int) ([]Checkpoint, error)`
- `PreviewRestore(ctx context.Context, threadID, conversationID, checkpointID string) (RestorePreview, error)`
- `Restore(ctx context.Context, threadID, conversationID, checkpointID string) (RestoreResult, error)`

### 4.4 Surgical Restore Algorithm (`PreviewRestore` & `Restore`)

Both `PreviewRestore` and `Restore` work identically on the shadow tree diff:

1. **Validate inputs:**
   - `checkpointID` must match `^chk_[A-Za-z0-9_-]{1,64}$`.
   - Look up checkpoint in `index.json`; verify it belongs to the requested `thread_id` or `conversation_id` (prevent cross-thread/cross-workspace ID confusion).
   - Verify target shadow tree OID still exists via `git cat-file -t <ref> == tree`.
2. **Busy / concurrency gate (enforced in `Restore`, surfaced as `busy_reason` in `PreviewRestore`):**
   - Query `execution.Coordinator` (add `ActiveInWorkspace(canonicalWorkspace string) (Snapshot, bool)` to `internal/execution/coordinator.go`!): if ANY active execution (`Phase != PhaseIdle`) across ANY runtime shares the same canonical workspace, refuse `Restore` with structured error `"workspace_busy: wait for the active turn in this workspace to finish before restoring"`.
   - Also check target thread pending decisions across the router/backend; refuse if a decision is pending.
3. **Acquire per-workspace mutex.**
4. **Capture current workspace tree (`currentTree`):**
   - For `PreviewRestore`: write temporary shadow tree object (no index entry or ref written) using the same exclusion/size rules.
   - For `Restore`: persist a real `Kind: "pre_restore"` safety checkpoint (`Summary: "Safety backup before restoring <short summary>"`) to `index.json` + shadow ref **before** mutating a single file on disk! If safety capture fails, abort `Restore` with an error (zero disk mutations!).
5. **Compute exact diff (`currentTree` → `targetTree`):**
   - Run `git --git-dir=<shadow> diff-tree -r --raw -z --no-renames <currentTree> <targetTree>`.
   - Interpret status codes in the **direction of restore** (`currentTree` → `targetTree`):
     - `A` (absent in current, present in target) → file was deleted since checkpoint; Restore will **re-create** it (`files_added++`, `status: "added"`).
     - `M` / `T` (modified content, mode, or symlink/file type) → Restore will **overwrite** it (`files_modified++`, `status: "modified"`).
     - `D` (present in current, absent in target) → non-ignored file was created after checkpoint; Restore will **delete** it (`files_deleted++`, `status: "deleted"`).
   - If zero paths differ: `Restore` still succeeds cleanly (returning `0/0/0` and no disk writes; skip persisting redundant safety backup when `currentTree == targetTree` or return existing matching checkpoint ID — **decision:** skip creating a duplicate `pre_restore` safety backup when `currentTree == targetTree`, returning `safety_checkpoint` omitted and `0/0/0` so repeated taps don't spam backups!).
6. **Apply surgical disk updates (only in `Restore` when diff non-empty):**
   - **Path safety check:** Every relative path from `diff-tree` is validated (not absolute, no `..`, not `.git` or `.git/...`).
   - **Deletes (`D`):** Remove each `D` file (`os.Remove(filepath.Join(workspace, rel))`), then walk upward removing strictly empty parent directories stopping before `workspace` root (never removing `.git` or non-empty dirs holding ignored files).
   - **Creates/Updates (`A`, `M`, `T`):** Populate a temporary `GIT_INDEX_FILE` from `<targetTree>` (`git read-tree <targetTree>`), then pipe ONLY the `A`/`M`/`T` NUL-delimited paths into `git --git-dir=<shadow> --work-tree=<workspace> checkout-index --index --force -z --stdin` (for `T` file↔directory/symlink type swaps, remove the conflicting path first so `checkout-index -f` replaces cleanly).
   - Every unchanged file, `.git/`, `.gitignore`d path, and skipped large file is completely untouched!

### 4.5 Wiring Across Host Runtimes & RPCs

1. **Populate `Workspace`, `ConversationID`, and `Summary` in `execution.TurnEvent` (*builder-check call*):**
   - Extend `execution.TurnEvent` with `Summary string` (1-line sanitized prompt snippet, capped at 120 runes, never persisted with attachments/secrets).
   - **Codex (`internal/bridge/server.go` + `cmd/modex-host/shared_bridge.go`):** Invoke `BeforeTurnStart` for Modex-routed Codex `turn/start` inside `internal/bridge/server.go` (around line 556–577, **outside** `sharedBackend`'s global `dispatchMu` mutex!) where `metadata.Thread.Cwd` is already verified and the raw prompt text is directly available — never falling back to host default `cwd` and never stalling other Codex threads during git capture! (Keep concurrency policy / `StartInWorkspace` tracking in `shared_bridge.go` using the verified `cwd` from `settings["thread"]` so `ActiveInWorkspace` accurately protects Codex workspaces during restore without holding `dispatchMu` across git I/O.)
   - **Antigravity (`internal/antigravity/router.go:1541`):** already passes `Workspace: c.Workspace`; add `Summary: promptSnippet(text)`.
   - **OpenCode (`internal/opencode/router.go:665`):** already passes `Workspace: workspace`; add `Summary: promptSnippet(text)`.
2. **Initialize real `GitStore` in unified multi-agent `modex-host` (*builder-check call*):**
   - In `cmd/modex-host/serve.go` (`serveHostWithSocket`) and `cmd/modex-host/agent_chat.go` (`serveAgentChatsMode`): when `MODEX_AGENT_STATE_DIR` is set and `checkpoint.OpenGitStore(filepath.Join(stateDir, "checkpoints"))` succeeds (`git` available + private `0700` dir validated), wire `store` into both `execution.WithHooks(checkpoint.ExecutionHooks(store))` and `runtimeRegistryHandler(..., coord, store)`.
   - Standalone `--backend opencode` (`cmd/modex-host/opencode_serve.go`) is explicitly out of scope for v1 and does not advertise `"checkpoints"`.
   - Emit `thread/checkpoint/created` whenever `CaptureBefore` persists a checkpoint (via an optional callback `OnCaptured func(Checkpoint)` on `ExecutionHooks` wired to the bridge emitter, outside locks).
3. **Capability advertisement (`cmd/modex-host/runtime_catalog.go`, `cmd/modex-host/supervisor.go`):**
   - In `superviseHost` (`kind == "codex"` only), validate `checkpoint.CanInit(filepath.Join(dir, "agent-chats", "checkpoints"))` (verifying `git` binary AND private/writable checkpoints directory) before appending `"checkpoints"` to `server.Capabilities` (keeping `readyCapabilities(kind)` deterministic for existing unit tests or adding explicit helper `readyCapabilitiesWithCheckpoints(kind, enabled)`).
   - `agents/list` per-runtime capabilities inherit `"checkpoints"` from host readiness (`SessionSettings.kt:162` ALREADY has `checkpoints = "checkpoints" in keys || host.checkpoints`!).
4. **Host RPC methods (handled centrally in `runtimeRegistryHandler` in `cmd/modex-host/agent_chat.go`, agent-neutral):**
   - `checkpoints/list`
     - Request: `{ "thread_id": "...", "workspace": "...", "limit": 30 }` (default limit `30`, max `50`)
     - Response: `{ "data": [ Checkpoint... ], "unsupported_reason": "" }` (newest first; `unsupported_reason` is `"standalone_workspace"` when the session points to `~/Documents/Modex` or legacy `~/Documents/Codex`)
   - `checkpoints/preview`
     - Request: `{ "thread_id": "...", "checkpoint_id": "chk_..." }`
     - Response: `{ "checkpoint_id": "...", "files_added": N, "files_modified": M, "files_deleted": K, "paths": [ {"path": "...", "status": "added|modified|deleted"} ], "truncated": false, "busy": false, "busy_reason": "" }`
   - `checkpoints/restore`
     - Request: `{ "thread_id": "...", "checkpoint_id": "chk_..." }`
     - Response: `{ "restored_id": "...", "safety_checkpoint": Checkpoint?, "files_added": N, "files_modified": M, "files_deleted": K }`
     - Side effect: emits `thread/checkpoint/restored` `{ "threadId": "...", "restored_id": "...", "safety_checkpoint": Checkpoint? }` so connected clients stay in sync.
   - **Subagent safety:** Reject `checkpoints/*` for read-only subagent thread IDs (`catalogIsSubagent(threadID)`).
   - **Conversation ID resolution:** Resolve `conversation_id` from `convs.ResolveThread(threadID)` when available so checkpoints survive future `conv_*` handoffs across runtimes cleanly.

---

## 5. Android Design

### 5.1 Protocol & Capability Gating
- **`Protocol.kt` (`BackendCapabilities.supports`):** Add `"checkpoints/list", "checkpoints/preview", "checkpoints/restore" -> checkpoints`.
- **No legacy fallback:** Hosts older than this release omit `"checkpoints"`, so Android hides all checkpoint controls cleanly and never sends unsupported RPCs.

### 5.2 Data Model & ViewModel State (`Checkpoint.kt`, `ModexViewModel.kt`)
- Create a small focused file `android/app/src/main/java/dev/modex/Checkpoint.kt` holding immutable UI models + JSON parsers (`CheckpointItem`, `CheckpointDiffEntry`, `CheckpointPreview`, `RestoredBanner`, plus safe `optString`/`optInt` parsing — zero unguarded `get*` calls!):
  - `CheckpointItem(id, threadId, runtime, workspace, kind, createdAtMs, summary, skippedLargeFiles)`
  - `CheckpointPreview(checkpointId, filesAdded, filesModified, filesDeleted, paths, truncated, busy, busyReason)`
  - `RestoredBanner(restoredId, restoredSummary, safetyCheckpointId, filesAdded, filesModified, filesDeleted)`
- In `ModexViewModel.kt`:
  - Per-selected-session reactive state (cleared cleanly on `select()` / `leaveSession()` / `disconnect()`):
    - `checkpoints: List<CheckpointItem>`
    - `checkpointsLoading: Boolean`
    - `checkpointsError: String`
    - `checkpointPreview: CheckpointPreview?`
    - `checkpointPreviewLoading: Boolean`
    - `checkpointRestoring: Boolean`
    - `restoredBanner: RestoredBanner?`
  - Generation/request fencing (matching `goalRequests` / `catalogueRequests` pattern): stale `checkpoints/list`, `checkpoints/preview`, or `checkpoints/restore` responses for a previously selected thread are ignored safely.
  - Live event handling in `applyEvent`:
    - `thread/checkpoint/created`: if `threadId == selected`, prepend/dedup into `checkpoints` (capped at 50).
    - `thread/checkpoint/restored`: refresh `checkpoints` if sheet open and refresh session status.
  - Methods:
    - `refreshCheckpoints()` → requests `checkpoints/list` for `selected`.
    - `previewCheckpoint(checkpointId: String)` → requests `checkpoints/preview` for `selected`.
    - `restoreCheckpoint(checkpointId: String)` → gated on `connected && !busy && selectedDecisions.isEmpty() && !checkpointRestoring`; sends `checkpoints/restore`; on success sets `restoredBanner` (with `safetyCheckpointId` for 1-tap Undo!), prepends `safety_checkpoint` into `checkpoints`, and calls `refreshSessionStatus()`.
    - `dismissRestoredBanner()` → clears `restoredBanner`.

### 5.3 UI & Navigation (`CheckpointSheet.kt`, `ModexSheets.kt`, `WorkspaceShell.kt`, `ChatPane.kt`)
Follows `AGENTS.md` Android UI rules (compact headers, Catppuccin Mocha + blue accent, restrained radii, zero clutter):
1. **Entry point in `SessionConfigSheet` (`...` menu in chat top bar):**
   - When `sessionCapabilities.checkpoints` and `selected.isNotBlank()`, show a compact **Checkpoints** card/action row (with snapshot count if loaded, e.g. `Checkpoints · 4 snapshots` or `Checkpoints · Restore workspace files`).
   - Tapping it opens `CheckpointsSheet` and fires `refreshCheckpoints()`.
2. **`CheckpointsSheet` (ModalBottomSheet, Catppuccin Mocha):**
   - Compact `titleMedium` header: `"Checkpoints"` + subtitle `"Restores workspace files only; chat history stays intact."` + Refresh icon button.
   - Loading / empty / error states:
     - When `unsupported_reason == "standalone_workspace"`: explains `"Checkpoints are available for project workspaces, not standalone chats."`.
     - Otherwise empty state explains `"Snapshots are saved automatically before each turn."`.
   - Scrollable list of `CheckpointItem` cards (newest first):
     - Badge: `"Safety backup"` (accent tint) for `kind == "pre_restore"`, or runtime label (`Codex` / `Antigravity` / `OpenCode`) for `before_turn`.
     - Title: prompt snippet (`summary.ifBlank { "Before turn" }`) in 2 max lines.
     - Metadata row: relative timestamp (`Just now`, `3m ago`, `2h ago`) + warning chip if `skippedLargeFiles > 0` (`"$skippedLargeFiles large files excluded"`).
   - **Tap a checkpoint → Preview & Confirm dialog/expanded panel:**
     - Fetches `checkpoints/preview` and displays exact change counts (`+N restored · ~M reverted · -K removed`) and a compact scrollable list of affected file paths (with `+` / `~` / `-` markers and `"and more…"` if `truncated`).
     - If `0/0/0`: shows `"Workspace already matches this checkpoint."` with Restore disabled.
     - If `busy` or `preview.busy` or `selectedDecisions.isNotEmpty()`: shows clear disabled reason (`"Wait for the active turn in this workspace to finish before restoring."`).
     - Primary button: **`Restore files`** (with inline progress spinner while `checkpointRestoring == true`) and note `"A safety backup is saved automatically first."`.
3. **One-tap Undo banner in `ChatPane`'s `checkpointSlot`:**
   - Only rendered when `restoredBanner != null` (zero permanent screen clutter!).
   - Compact 1-line `Surface` right above the composer: `"Restored files (2 modified, 1 removed)"` + **`Undo`** button (calls `previewCheckpoint` or directly restores `safetyCheckpointId` after preview — **decision:** tapping `Undo` opens the preview/confirm sheet pre-selected on `safetyCheckpointId` OR directly restores `safetyCheckpointId`? Direct restore with busy guard is fastest for "oops undo", while showing a confirmation dialog prevents accidental double-tap; let's open the preview/confirm dialog for `safetyCheckpointId` so every disk mutation has explicit confirmation!) + `×` dismiss icon.

---

## 6. Verification & Testing Strategy

### Go Host Unit & Integration Tests (`internal/checkpoint/`, `internal/execution/`, `cmd/modex-host/`)
1. **Shadow Git isolation:** Capture & restore inside a real Git repo with staged changes, unstaged edits, and commits → verify user's `.git/HEAD`, `.git/index`, `git status --porcelain` (after restore), `git log`, and `git stash list` are 100% untouched (zero refs/objects added to user `.git`).
2. **Non-Git folder support:** Capture & restore in a plain directory with no `.git/` → modified files revert, deleted files return, newly created files are removed (along with newly-emptied subdirs).
3. **`.gitignore` & large file safety:** Verify ignored files (`node_modules/pkg.js`, `.privates/secret.json`) and >10 MiB untracked files are NOT snapshotted and NOT deleted on restore.
4. **Reversible restore (`pre_restore` safety backup):** Turn 1 edits `a.txt` → Restore to before Turn 1 → verify `a.txt` reverts AND a `pre_restore` checkpoint exists → Restore to that `pre_restore` checkpoint → verify Turn 1's edits return intact!
5. **Workspace busy fence:** Start an active execution on Thread A in `/repo` → attempt `checkpoints/restore` on Thread B in the SAME `/repo` → refused with `workspace_busy`; once Thread A completes → succeeds.
6. **Best-effort capture:** Corrupt/unreadable workspace or canceled context during `BeforeTurnStart` → `turn/start` still succeeds without breaking chat.
7. **Retention & path safety:** >50 checkpoints prune oldest cleanly; invalid `checkpoint_id` (`../evil`, `;rm`) and subagent IDs (`oc-sub:...`, `agy-sub:...`) rejected.
8. **Cross-runtime wiring (`cmd/modex-host`):** `go test -race -count=1 ./...` covering Codex, Antigravity, and OpenCode `turn/start` hooks + `checkpoints/{list,preview,restore}` RPCs.

### Android Unit & Emulator UI Tests
1. **`CheckpointTest.kt` (JVM unit tests):** JSON parsing (including malformed/null fields), `BackendCapabilities.supports("checkpoints/*")` gating (enabled vs legacy `dev.60` host), relative formatting, empty/busy/zero-diff preview state rules.
2. **`CheckpointSmoke.kt` (Emulator UI smoke on `Pixel_4_XL`):** Open `CheckpointsSheet` from `SessionConfigSheet`, verify checkpoint rows, tap checkpoint to view preview counts & paths, verify disabled state when busy, confirm restore, verify `checkpointSlot` `"Restored"` banner appears with `Undo` and dismisses cleanly.

---

## 7. Decisions Left to the Builder

- Exact Go helper decomposition inside `internal/checkpoint/` (e.g., git command runner wrapper, exclude-file builder, retention GC cadence).
- Exact Catppuccin Mocha color tokens/spacing details inside `CheckpointSheet.kt` (must respect `AGENTS.md` compact header & restrained corner radii).
- Whether `checkpoints/list` also accepts an optional `include_workspace_fallback` boolean for future cross-thread viewing (v1 strictly scopes to the active thread / its `conversation_id`).
