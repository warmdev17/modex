# Zero-Downtime `modex-host` Reload Design (Wave 2)

- **Date:** 2026-12-14
- **Branch:** `feat/zero-downtime-host-reload` (from `main` `70d73c90`)
- **Status:** Approved (`feat/zero-downtime-host-reload`)

## 1. Intent & Why

Today, `modex-host --supervise` runs as a single systemd/launchd service (`KillMode=control-group`) owning both the client RPC listener/journal and the child `--serve` bridge (which owns stdio pipes to `codex app-server`, `agy acp`, `claude`, and HTTP `opencode serve`). Running `modex service restart` or `systemctl --user restart dev.modex.host.service` immediately sends `SIGTERM`/`SIGKILL` to the entire process tree, terminating mid-flight agent turns, discarding pending approvals/questions, and forcing ad-hoc external 30-second `systemd-run` timers whenever upgrading `modex-host`.

This design introduces **Wait-Until-Idle Drain + In-Place `execve` Replacement (Approach 1)**: when an upgrade binary is installed on disk, calling reload arms a drain gate inside the running supervisor, lets all active agent turns, subagents, pending approvals/questions, active Orchestrator steps, and checkpoint restores finish naturally, performs clean bridge teardown, and replaces the supervisor PID in place via `execve` (`syscall.Exec`). Existing shipped Android clients (`v0.1.0-dev.90`, `versionCode 146`) automatically reconnect and resync without losing turns or requiring a new APK or manual cursor reset.

## 2. Goals, Non-Goals, and Anti-Goals

### Goals
- **Never interrupt active work:** Active turns across Codex, Claude Code, OpenCode, and Antigravity, active Orchestrator execution steps (`pending` / `running` / `waiting_decision`), pending approval/question/plan prompts (`HasPendingDecision`), active native CLI terminal leases (`claude --native` and `opencode` via `cli/native`), and in-progress checkpoint restores must complete cleanly before replacement executes.
- **Reject only new conflicting starts while draining:** Block new `turn/start`, `plans/respond` (`implement`/`fresh`), `orchestrator/run/start|followup|retry`, `orchestrator/run/approve` (`approve`/`revise`), `checkpoints/restore`, `accounts/switch|create|delete|login/start`, and `cli/native` with explicit `host_draining` error so drain converges instead of starving indefinitely, while continuing to allow `turn/steer`, `turn/interrupt`, `decision/respond`, `plans/respond` (`stay`), `orchestrator/run/approve` (`reject`), `orchestrator/run/cancel|cleanup`, session lifecycle updates, and all read operations.
- **Full-stack replacement on the same PID:** Upgrade both `--supervise` and `--serve` by re-execing the validated `modex-host` binary in place, preserving `systemd` (`dev.modex.host.service`), macOS `launchd`, and `--background` PID tracking without requiring an external `systemd-run` timer.
- **Safe invocation from inside an active turn:** `--reload` / `modex service reload` defaults to non-blocking arm-and-return (`{"draining":true, ...}`) so a coding agent running inside the same service cgroup can install binaries, trigger reload, finish its turn cleanly, and hand off without self-killing.
- **Cancelability & visibility:** Support `--cancel-reload` (aborts drain safely if pre-exec) and `--reload-status` / `modex service reload [--wait|--cancel|--status]`.
- **Zero-change Android compatibility:** Bridge the brief `execve` startup gap cleanly in `modex-host --attach` so Android `v0.1.0-dev.90` auto-reconnects (`retryable = true` + `recoverJournal = true` resync) without manual **Reset session cursor**.
- **Clean up obsolete rules:** Update [AGENTS.md](../../../AGENTS.md) and [docs/mobile-development.md](../../mobile-development.md) to use `modex service reload` after host updates and drop the obsolete manual cursor-reset instruction (keeping the delayed-restart note solely for bootstrapping hosts older than this feature, and keeping the never-auto-replay-uncertain-actions invariant).

### Non-Goals
- Mid-turn live binary replacement or cross-process stdio FD passing (`SCM_RIGHTS`) across `execve`.
- Native Windows `execve` hot-reload (Windows host remains WSL2-based; `--reload` fails explicitly on native Windows with an unsupported-platform error).
- New Android UI strings or dialogs for `host_draining` (deferred; shipped Android already surfaces rejected `turn/start` messages directly).
- Preserving ephemeral non-turn state across `execve` (such as live preview port registrations `preview/register` — preview servers are re-discovered automatically on reconnect — or idle `modex cli` Codex viewers, which disconnect cleanly so the operator can reopen `modex cli` on the upgraded host).

### Anti-Goals
- Never forcibly kill an active turn or drop a pending decision when reloading.
- Never trust a binary path supplied over the socket by a client, nor accept world-writable, symlink-hijacked, wrong-owner, or non-executable binaries.
- Never deadlock reload waiting on an idle attached phone connection, an idle `modex cli` terminal viewer, or a paused Orchestrator run sitting cleanly at `awaiting_plan_approval` / `awaiting_deploy_approval` / `awaiting_budget_approval` in `runs.json`.
- Never leak `owner.lock`, `endpoint.json`, `nativeDir` sockets, or orphaned child `--serve` / runtime subprocesses across `execve`.

## 3. Approaches Considered

| Approach | How it works | Trade-offs | Decision |
| :--- | :--- | :--- | :--- |
| **1. In-supervisor drain + in-place `execve`** | Supervisor validates new binary, enables `--serve` drain admission gate, waits for active work == 0 + flush grace, tears down child `--serve`/pipes cleanly, releases lock, and calls `syscall.Exec` on same PID. | Linux `" (deleted)"` `os.Executable()` suffix + Homebrew symlink edge cases require careful target path resolution; Windows host unsupported. | **Selected.** Upgrades 100% of `--supervise` + `--serve`, works from inside an active turn on the same cgroup PID, and covers systemd, launchd, and `--background` uniformly. |
| **2. External watcher + OS service restart** | Host exposes drain/idle RPC; external CLI polls idle and calls `systemctl restart` / `launchctl kickstart`. | Still suffers cgroup self-kill if run from inside an active turn unless wrapped in `systemd-run`; does not work for `--background`. | Rejected. Keep external restart strictly as bootstrap fallback for legacy pre-reload binaries. |
| **3. Keep old `--supervise` PID, swap only `--serve` child** | Respawn `--serve` child under long-lived `--supervise`. | Supervisor fixes (journal, push, capabilities, relay) never activate without a full restart; Android already reconnects + resyncs seamlessly across supervisor instances. | Rejected. Insufficient coverage for supervisor changes. |

## 4. Detailed Architecture & State Machine

### 4.1 Supervisor Target Executable Resolution & Validation

When `superviseHost(...)` starts (both initial `--supervise` and post-`execve` `--supervise`), it resolves and remembers a single immutable **reload executable path** (`execTarget`) without ever accepting a path over the control socket:

1. **Path resolution (`resolveReloadExecutable`):**
   - Prefer `os.Args[0]` when resolved via `exec.LookPath(os.Args[0])` + `filepath.Abs` **without resolving symlinks** (`filepath.EvalSymlinks`), so symlinks managed by package managers (e.g., Homebrew `/opt/homebrew/bin/modex-host`) point to the upgraded version rather than an unlinked old inode.
   - If `os.Args[0]` cannot be resolved to an absolute path, fall back to `os.Executable()`, trimming any Linux kernel `" (deleted)"` suffix if the running binary was replaced on disk (`mv -f`), followed by `filepath.Abs`.
2. **Pre-flight validation (`validateExecutable(execTarget)`):** Runs **twice** — synchronously before arming `draining`, and again right before `syscall.Exec` (TOCTOU defense):
   - Platform check: on `runtime.GOOS == "windows"`, reject immediately with `"host reload is unsupported on native Windows; use WSL2"`.
   - Metadata & immediate-parent safety check (Unix): Check `execTarget` (`os.Lstat`), its immediate parent directory `filepath.Dir(execTarget)`, and — if `execTarget` is a symlink — the `filepath.EvalSymlinks(execTarget)` resolved target and its immediate parent directory. Walk ONLY immediate parent directories (never all ancestor directories, so root-owned `01777` `/tmp` does not break `t.TempDir()` tests). Require:
     - Target resolves to an existing regular file with executable bit (`mode&0111 != 0`).
     - None of the checked target/parent paths are world-writable (`mode&0002 == 0`).
     - Every checked path (target, symlink if any, resolved target, immediate parents) is owned by either the current effective UID (`uint32(os.Geteuid())`) or `root` (`0`) so `~/.local/bin`, `/usr/local/bin`, `/opt/homebrew/bin`, and `t.TempDir()` pass while `/tmp`-planted binaries or foreign-UID symlinks fail.
   - Liveness probe: run `execTarget --version` under a `3s` timeout; exit code must be `0` and stdout must start with `"modex-host "`. (Validates `--version` returns `version.String("modex-host")` cleanly.)
3. **Preserved argv:** Supervisor captures normalized startup `args` (`serveArgs`/`superviseArgs` reconstructed from validated `cwd`, `b`, `stateDir`, i.e., exact `[execTarget, "--supervise", ...]` — using `superviseArgs(cwd, b, dir)` — rather than trusting raw `os.Args` ordering) for `syscall.Exec(execTarget, argv, os.Environ())`.

### 4.2 Reload Lifecycle State Machine (Inside `internal/supervisor.Server` & `superviseHost`)

```text
  [running]
     │  Hello{Reload:true} (pre-flight binary passes)
     ▼
  [draining] ──(Hello{CancelReload:true})──► [running] + cancel drain in --serve
     │
     │ Drain condition: serveActiveCount == 0 && !reconciling
     ▼  (after 500ms flush grace + re-check still idle)
  [committing]  (CancelReload now rejected; control socket closes new attachments)
     │
     │ 1. Cancel drain watcher & stop accept loop / active clients
     │ 2. Gracefully stop child --serve (stdin EOF -> SIGINT -> 5s -> Kill)
     │ 3. Flush/close pushEmitter & remove nativeDir temp socket dir
     │ 4. Call release() -> remove endpoint.json & close owner.lock
     ▼
  syscall.Exec(execTarget, argv, env)  ──(on error)──► log & os.Exit(1) for systemd/launchd recovery
```

- **State synchronization:** `supervisor.Server` holds `reloadState` (`idle`, `draining`, `committing`) guarded by `s.mu`, alongside `reloadVersion int` (monotonically incremented on each arm/cancel so a late asynchronous drain completion notification from `--serve` cannot trigger an outdated drain cycle).
- **Idempotency:** Sending `--reload` while already `draining` succeeds idempotently (`{"ok":true,"draining":true,"active":N,"instance":"..."}`) instead of failing. Sending `--reload` while `committing` fails explicitly (`"reload already committing"`).
- **Cancel safety:** `--cancel-reload` succeeds while `draining` (clears state to `idle`, sends internal `supervisor/drain` `{"draining":false}` to `--serve`, re-enables new turn starts immediately). Once `[committing]` begins, `--cancel-reload` fails with `"cannot cancel reload while committing replacement"`.

### 4.3 Internal Control Channel (`--supervise` ↔ `--serve`)

Reuses the existing privileged stdin/stdout pipe between `--supervise` and `--serve`:
- **Reserved ID range guard:** Reserve `supervisor.DrainCommandID = 2147483644` (with `cliIDEnd = 2147483643`, leaving `2147483645` free for shipped Android `DIRECT_PROBE_COMMAND_ID` `"status"` probes) alongside `AttachmentCommandID = 2147483646` and status ping `2147483647`. In `supervisor.Server.Handle` (`internal/supervisor/server.go`), reject any client-submitted JSON command with `command.Method == "client/attached" || command.Method == "supervisor/drain" || (command.ID >= cliIDStart && command.ID <= cliIDEnd) || command.ID == DrainCommandID || command.ID == AttachmentCommandID || command.ID == 2147483647`, ensuring external phone or local attach clients can never inject `supervisor/drain`.
- **Command & reply contract (`supervisor/drain`):**
  - Request (`--supervise` → `--serve`): `{"id":2147483644,"method":"supervisor/drain","params":{"draining":true}}` (or `false` on cancel).
  - Synchronous Reply (`--serve` → `--supervise`, intercepted before `server.Publish` / journal): `{"id":2147483644,"result":{"draining":true,"active":N,"reasons":[...]}}`.
  - Asynchronous Event (`--serve` → `--supervise`, pushed ONLY when `--serve` is draining and active count drops to `0` — or emitted cleanly as `{"id":2147483644,"event":"supervisor/drained","result":{"active":0}}` handled inside the existing `lifecycle` frame check in `cmd/modex-host/supervisor.go`):
    - Keeping `id == DrainCommandID` keeps internal drain chatter **completely out of the mobile `Journal`** and out of `pushEmitter`!
- **Race-free emission & fallback:** Both unified and OpenCode `--serve` paths wrap `os.Stdout` in a mutex-guarded line writer so asynchronous `{"id":2147483644,"event":"supervisor/drained","result":...}` frames can never interleave with synchronous JSON-RPC lines emitted inside `internal/bridge`. While `draining`, the supervisor also runs a lightweight 100ms fallback poll checking readiness until zero active work + 500ms settle grace pass, so even if an edge transition missed an event, drain never hangs indefinitely.

### 4.4 `--serve` Admission Gate & Exhaustive Active-Work Inventory

Both unified host mode (`serveAgentChatsWithHostOptions` plus `sharedBackend.ServeHTTP` over `codex.sock` so local `modex cli` shares the exact same admission lock) and standalone OpenCode mode (`serveOpenCodeBridge`) wrap their command dispatch with a shared `drainController` (`cmd/modex-host/drain.go`):

1. **In-flight admission accounting (`inFlightAdmits`):** Before invoking any mutating-start handler, `drainController` acquires `mu`:
   - If `draining`: reject immediately with `"host_draining: host reload in progress; retry after reconnect completes"`. (For `plans/respond`, inspect `params.action`: allow `"stay"` while draining and reject `"implement"`/`"fresh"` before `PlanActions` marks the plan claimed. For `orchestrator/run/approve`, inspect `params.action`: allow `"reject"` while draining and reject `"approve"`/`"revise"` before spawning the pipeline.)
   - If not `draining`: increment `inFlightAdmits`, execute the handler's pre-check/start, decrement `inFlightAdmits` on return (triggering drain completion check if `draining` was armed concurrently while the admission call was mid-flight!).
   - Because `draining` checks happen under `drainController.mu` atomically with `inFlightAdmits`, there is **zero TOCTOU race** between an incoming `turn/start` (or `plans/respond` `"implement"`/`"fresh"` / `orchestrator/run/approve` `"approve"`/`"revise"`) passing admission and `supervisor/drain` reporting `active == 0`.
2. **Exact Blocked vs. Allowed RPCs while `draining == true`:**

| Behavior while `draining` | Methods | Rationale |
| :--- | :--- | :--- |
| **Blocked (`host_draining`)** | `turn/start` (mobile + `codex.sock`), `plans/respond` (`action=implement\|fresh`), `orchestrator/run/start\|followup\|retry`, `orchestrator/run/approve` (`action=approve\|revise`), `checkpoints/restore`, `accounts/switch\|create\|delete\|login/start`, `cli/native` | Starts new unbounded agent execution, mutates git worktree asynchronously, mutates host profile state, or launches a new local native terminal during shutdown. |
| **Allowed** | `turn/steer`, `turn/interrupt`, `decision/respond`, `plans/respond` (`action=stay`), `orchestrator/run/approve` (`action=reject`), `orchestrator/run/cancel\|cleanup`, `threads/list\|read\|resume\|fork\|rename\|archive\|unarchive\|delete\|status\|mode\|commands\|options\|options/set\|permissions\|goal/*`, `agents/list`, `models/list`, `references/list`, `workspace/files`, `checkpoints/list\|preview`, `preview/*`, `projects/*`, `accounts/list\|login/cancel`, `orchestrator/config/*`, `orchestrator/run/list\|get`, `status`, `cli/native/end` | Required for already-running turns, user approvals/steers, interrupting/cancelling stuck work, non-starting plan/approval exits, ending native CLI sessions, or read-only observation. |

3. **Exact `activeCount()` definition (Unified Backend):**
   - `coord.ActiveCount()` (covers all Codex, Claude Code, OpenCode, Antigravity active working/subagent/decision records in `execution.Coordinator`).
   - `coord.RestoringCount()` (new lightweight helper on `Coordinator` returning `len(c.restoring)` under `RLock`, catching active checkpoint restores).
   - `inFlightAdmits` (new turns/orchestrations/restores currently inside admission before registering into `Coordinator`).
   - All-runtime unresolved pending decisions even if detached from `Coordinator`: `codexPendingAll()` (checks `len(s.pending) > 0` across native + mobile), `router.HasPendingDecision("")` / per-thread scan (`antigravity`, `claude`, `opencode` — add lightweight `HasAnyPendingDecision() bool` helper on each router + `sharedBackend` + `openCodeDecisions`!).
   - `ao.ActiveExecutions()` (new helper on `accountsOrchestratorHost` counting `r.runner.ActiveCount()` — i.e., runs currently tracked in `runner.active` or `run.Status.IsActive()` (`pending`, `running`, `waiting_decision`) — while deliberately NOT blocking on runs paused at `awaiting_*_approval` since those have zero live processes and persist on disk in `runs.json`).
   - `cc.ActiveNativeCLICount() + oc.ActiveNativeCLICount()` (`"native_cli_active"` — counts active `claude --native` (`c.nativeTerminal`) and OpenCode native TUI (`w.stream.native`) leases granted via `cli/native` so an open desktop terminal never loses its lock or server mid-turn across `execve`, until exited via `cli/native/end` or released by `ReleaseNativeCLIs()`).
   - Plus `previewReg` has no long-lived turn ownership (`preview` entries only hold port registrations), and idle attached phones (`attached == true`) or idle Codex `modex cli` viewers (`s.clients` with no active turn) do **NOT** block drain.
4. **Standalone OpenCode Backend (`serveOpenCodeBridge`):**
   - `activeCount()` = `inFlightAdmits` + active turns/starting flags on `opencode.Synthesizer` (expose small `HasActiveWork() bool` / `ActiveTurnCount() int` on `Synthesizer`) + `decisions.HasPending("")` (add `HasAnyPending() bool` on `opencode.Decisions`).
5. **Drain settle grace (`drainSettleGrace = 500ms`, injectable in tests):**
   - When `active == 0` is first observed while `draining`, the `--serve` watcher waits `500ms` (allowing any final `turn/completed` stdout flush, journal append, and `pushEmitter` dispatch to finish), then re-verifies `active == 0` and still `draining` under lock before notifying `supervisor/drained`.
   - Note: if `orchestrator` / background turn completed naturally and triggered a new step during or right before settle, the re-check catches `active > 0` and continues waiting cleanly; once `committing` starts in supervisor, `--serve` is already quiesced.

### 4.5 Teardown Before `execve`

Because `syscall.Exec` replaces the current process memory image directly **without running Go `defer` stack frames**, `superviseHost` extracts all cleanup into an explicit `cleanupBeforeExec()` function executed in deterministic order before `execReplace(...)`:

1. Stop accepting new TCP connections (`listener.Close()`).
2. Stop the heartbeat/journal client handler loop (`stop()`), wait up to `3s` for active client goroutines (`workers.Wait()`) so client sockets close cleanly (`EOF` → Android triggers auto-reconnect).
3. Close `--serve` child cleanly (`input.Close()`, `SIGINT` to `child.Process`, wait up to `5s` -> `Kill` fallback -> wait `<-done`), guaranteeing all child agent runtimes flush transcripts/state and terminate before replacement starts.
4. Flush and close `pushEmitter.Close()` (ensuring pending turn-completion FCM notifications complete bounded flush before exit).
5. Remove temporary `nativeDir` socket directory (`os.RemoveAll(nativeDir)`).
6. Call `release()` (unlinks `endpoint.json` and closes `owner.lock` FD, which also carries `O_CLOEXEC`).
7. Re-validate `validateExecutable(execTarget)` one last time, then call `execReplace(execTarget, argv, cleanEnv)`. If `execReplace` returns an error (which only happens if replacement itself failed), exit `1` cleanly so `systemd` (`Restart=on-failure`) or `launchd` recovers automatically instead of running half-torn-down.

> **Why no stale `endpoint.json` race?** `release()` unlinks `endpoint.json` right before `syscall.Exec`. Any client attempting `--attach` during the ~200ms–1s window while the new supervisor initializes sees either missing `endpoint.json` or `ECONNREFUSED` on the old closed port, NOT a stale half-dead server.

### 4.6 Seamless `--attach` Reconnect Bridge for Existing Android App (`v0.1.0-dev.90`)

Look at [ConnectionFailure.kt](../../../android/app/src/main/java/dev/modex/ConnectionFailure.kt#L91-L96) and [ModexViewModel.kt](../../../android/app/src/main/java/dev/modex/ModexViewModel.kt#L1142-L1149):
- Shipped Android (`v0.1.0-dev.90`) runs `exec env MODEX_CLIENT_ID=... ~/.local/bin/modex-host --attach --heartbeat --state-dir ... --cursor N --instance OLD_ID`.
- When the supervisor swaps instances via `execve`:
  1. Old attach stream gets EOF → Android closes channel (`stage = "stream"`, `retryable = true`) and immediately schedules bounded auto-reconnect (`nextAutoReconnectDelayMs`).
  2. When Android's next SSH `--attach` executes during the ~0.2–1s `execve` restart window, **`modex-host --attach`** (specifically `--attach` ONLY — NOT `--stop`, `--reload`, `--cancel-reload`, or `--reload-status`) polls `readEndpoint` / `net.DialTimeout` on missing `endpoint.json` (`os.IsNotExist`) or connection refused (`ECONNREFUSED`) every **`100ms` for up to `5s`**.
  3. As soon as the new supervisor publishes `endpoint.json` with `NEW_ID`:
     - If Android sent `--cursor > 0 --instance OLD_ID`, the new supervisor rejects `"supervisor instance changed; do not reuse cursor"` (`ConnectionFailure.kt:54`), setting `recoverJournal = true`.
     - Android immediately catches `recoverJournal` in the same connection attempt (`ModexViewModel.kt:1145-1148`), retries `attach(JournalState(), recovering = true)` with `cursor = 0` on the live socket, receives `resynced: true` + latest session state, and marks `uncertain` ONLY for requests that were genuinely still in `pending` across the EOF!
  - Zero user intervention, zero manual Reset Session Cursor needed, and zero extra retry loops required in Android.

### 4.7 Control CLI & Service Integration

1. **Direct `modex-host` supervisor control flags (`cmd/modex-host/main.go` & `supervisor.go`):**
   - `--reload`: Require `--state-dir` (defaulting cleanly or explicit just like `--stop`/`--attach`), connect to running supervisor via `endpoint.json`, send `Hello{Token: endpoint.Token, Reload: true}`:
     - Optional `--wait` (bool, default `false`): if `--wait`, note initial `instance` from reply, keep polling until EITHER `endpoint.json` publishes a **different** `instance` AND responds ready (reload complete) OR supervisor stays idle/errors OR `--timeout` (default `5m`, validated `>= 1s`) expires; if `!wait`, print concise JSON / human status (`draining`, `active`, `reasons`) and exit `0` immediately so an in-turn caller never blocks.
   - `--cancel-reload`: Send `Hello{Token: endpoint.Token, CancelReload: true}`, exit `0` on `{"cancelled": true}` or non-zero with clear error if `committing` or not draining.
   - `--reload-status`: Send `Hello{Token: endpoint.Token, ReloadStatus: true}`, print `{"draining":bool,"committing":bool,"active":int,"reasons":[...]}` and exit `0`.
   - Mutual-exclusion check in `main.go`: add `--reload`, `--cancel-reload`, `--reload-status` to the `modes` count (`modes > 1` fails cleanly), forbid incompatible flags (`--wait`/`--timeout` require `--reload`).
2. **`modex service reload [--wait|--cancel|--status] [--timeout 5m]` (`internal/service/service.go`):**
   - Inspect existing unit registration file (`dev.modex.host.service` on Linux systemd / `dev.modex.host.plist` on macOS launchd), verifying it is a private regular `0600` file (`info.Mode().IsRegular() && info.Mode().Perm()&0077 == 0`) — never executing arbitrary files.
   - Parse the configured `modex-host` binary path and `--state-dir` value from `ExecStart=` (Linux) or `<array>` `ProgramArguments` (macOS XML) via strict unquoting helpers matching `Render(...)`.
   - Invoke the resolved binary with `--state-dir <state> --reload` (plus `--wait` / `--timeout` if given, or `--cancel-reload` / `--reload-status` for `--cancel` / `--status`), streaming stdout/stderr directly cleanly.
   - If the running unit's `modex-host` predates `--reload` (returns `"invalid supervisor reply"` or `"unsupported"`), surface an explicit message telling the operator to use a one-time manual `modex service restart` at an idle boundary to bootstrap onto the reload-capable binary.

### 4.8 Documentation & Rule Updates

- [AGENTS.md](../../../AGENTS.md): Replace the delayed-restart + manual `Reset session cursor` rule under *Phone-only development delivery* with `modex service reload` after host updates (noting one-time idle restart only when upgrading from a pre-reload host binary), while explicitly keeping the rule never to auto-resend uncertain prompts, approvals, or answers.
- [docs/mobile-development.md](../../mobile-development.md): Update *Service continuity today* / *Needed for host upgrades without lost work* to document shipped in-supervisor drain + `execve` reload alongside any remaining bootstrap note.

## 5. Verification Strategy & Builder Boundary

### Acceptance & Test Plan
1. **Unit tests (`internal/supervisor`, `internal/service`, `internal/execution`, `cmd/modex-host`):**
   - `internal/supervisor`: Hello `Reload`, `CancelReload`, `ReloadStatus` state transitions; idempotent repeat `Reload`; rejection of external client `supervisor/drain` and `>= cliIDStart` IDs; `canPreemptAttachedLocked` unaffected.
   - `internal/execution`: `RestoringCount()` accurate during `AcquireRestore` and release.
   - `cmd/modex-host/drain_test.go`: Admission gate rejects `turn/start`, `orchestrator/run/start|followup|retry`, `checkpoints/restore`, `accounts/switch` with `host_draining` while allowing `turn/steer`, `turn/interrupt`, `decision/respond`, `plans/respond`, `orchestrator/run/approve|cancel`, reads; paused `awaiting_plan_approval` Orchestrator run does not block drain whereas `running` step does; mocked `execReplace` seam validates teardown order (`listener` closed, `--serve` stopped, `endpoint.json` unlinked before `execReplace` invoked).
   - `cmd/modex-host/reload_test.go`: `validateExecutable` rejects missing file, symlink-to-directory, world/group-writable (`0777`, `0755` passes), wrong owner/non-executable (`0644`), and non-`modex-host` `--version`; `--attach` bridges missing `endpoint.json` / `ECONNREFUSED` up to `5s` while `--stop`/`--reload` fail fast when supervisor isn't running.
   - `internal/service`: Round-trip unit `Render` → `ParseConfiguredService` (`ExecStart` on Linux with `$` / spaces / quotes and `ProgramArguments` XML on macOS) returns exact `Binary` and `State`.
2. **Real-process `execve` integration test (Linux/Unix, `go test -race`):**
   - Build a test helper / minimal subprocess binary `v1`, launch `--supervise --workspace ... --state-dir ...` with an active delayed turn + pending decision via test fixture runtime, overwrite binary atomically on disk with `v2` (different version/marker), invoke `--reload --wait`:
     - Verify `--reload` does not kill the running turn; sending `turn/start` returns `host_draining`; resolving approval + completing turn drains and triggers `syscall.Exec` into `v2` **on the exact same PID**; attached client bridging across the swap reconnects via `recoverJournal`/`resynced` cleanly and `status` reflects `v2`.
   - Separate test verifying `--cancel-reload` mid-turn restores `turn/start` admission cleanly without restarting.
3. **Cross-platform compile check:**
   - `(umask 022 && go vet ./... && GOOS=windows go build ./... && go test -race -p 2 -count=1 ./...)`.

### Left to the Builder
- Internal struct/file naming (`drain.go`, `exec_unix.go`, `exec_windows.go`, etc.), helper visibility, and test timing constants (e.g., short `10ms` settle grace override in unit tests vs `500ms` production default).
- Exact human-readable formatting of `modex-host --reload-status` / `modex service reload` stdout lines alongside JSON `--reload` status fields.
