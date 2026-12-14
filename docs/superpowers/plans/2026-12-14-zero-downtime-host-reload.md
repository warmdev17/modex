# Zero-Downtime `modex-host` Reload Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task cleanly, using TDD and frequent verified commits. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add wait-until-idle internal drain + in-place `execve` binary replacement to `modex-host` (`--reload`, `--cancel-reload`, `--reload-status`) and `modex service reload`, bridging `--attach` seamlessly for shipped Android `v0.1.0-dev.90`.

**Architecture:** The supervisor (`--supervise`) validates the target binary before arming a `draining` gate in `--serve` (`unified` + `opencode` + `codex.sock`) over the reserved internal control ID `DrainCommandID = 2147483645`. Once all active turns, subagents, pending decisions, Orchestrator `running` executions, active `cli/native` leases (`claude --native` / `opencode` native TUI), and checkpoint restores settle for `500ms`, the supervisor tears down listeners/child/push/locks and re-execs itself via `syscall.Exec` on the same PID while `--attach` polls up to `5s` across the swap.

**Tech Stack:** Go (`cmd/modex-host`, `internal/execution`, `internal/bridge`, `internal/antigravity`, `internal/claude`, `internal/opencode`, `internal/orchestrator`, `internal/supervisor`, `internal/service`), Linux/macOS `syscall.Exec` (`!windows`) + Windows unsupported stub.

**Spec:** [2026-12-14-zero-downtime-host-reload-design.md](../specs/2026-12-14-zero-downtime-host-reload-design.md)

## Global Constraints

- Target executable for `execve` MUST never come from socket input; resolve via `os.Args[0]` (preserving symlink path without `EvalSymlinks`) or fallback `strings.TrimSuffix(os.Executable(), " (deleted)")`.
- Validate executable twice (pre-drain and immediately pre-`execve`): regular file, executable bit (`mode&0111 != 0`), immediate parent + resolved symlink immediate parent not world-writable (`mode&0002 == 0`) and owned by current effective UID or root (`0`), and `<path> --version` exits `0` within `3s` printing `"modex-host "` prefix; reject native Windows (`GOOS=windows`) cleanly.
- External attached clients MUST be rejected if sending `supervisor/drain`, `client/attached`, or ID `>= 2000000000` (`cliIDStart`).
- Reject with `"host_draining: host reload in progress; retry after reconnect completes"` while draining: `turn/start` (mobile + `codex.sock`), `plans/respond` (`implement`/`fresh`), `orchestrator/run/start|followup|retry`, `orchestrator/run/approve` (`approve`/`revise`), `checkpoints/restore`, `accounts/switch|create|delete|login/start`, `cli/native`.
- Allow while draining: `turn/steer`, `turn/interrupt`, `decision/respond`, `plans/respond` (`stay`), `orchestrator/run/approve` (`reject`), `orchestrator/run/cancel|cleanup`, `cli/native/end`, session metadata/status/read RPCs.
- Always run Go tests inside `(umask 022 && ...)` due to host service `UMask=0077`.

## Review Focus

1. **TOCTOU between `Admit` and `active == 0`:** A `turn/start` arriving concurrently while `SetDraining(true)` runs must either fail `host_draining` or hold `inFlightAdmits` so `supervisor/drained` never fires before `Coordinator` records the new execution.
2. **Stale drain completion after `--cancel-reload` + re-arm:** A monotonic generation counter (`gen uint64` / `reloadVersion`) ensures a delayed `500ms` settle callback or child `supervisor/drained` message from cycle N cannot commit cycle N+1.
3. **`stdout` line interleaving across internal `supervisor/drained` & `bridge.ServeCommandsWithBackgroundSlots`:** Wrapping `out` (`os.Stdout`) in a mutex-guarded `syncLineWriter` prevents corrupted JSON frames when async drain notifications fire concurrently with RPC replies.
4. **Post-`execve` failure / orphan cleanup:** `cleanupBeforeExec()` must explicitly run before `syscall.Exec` (not via `defer`, which `syscall.Exec` skips), removing `endpoint.json` & closing `owner.lock` (`O_CLOEXEC`) and exiting `1` if `syscall.Exec` errors so `systemd` recovers automatically.
5. **Distinguishing `--attach` polling from fast-fail permission/control paths:** `--attach` polls `100ms` up to `5s` ONLY on `os.ErrNotExist` (`endpoint.json`), `ECONNREFUSED`, or `"supervisor is unavailable; reload in progress"`, failing immediately on unsafe state/symlink/permission errors; `--stop`, `--reload`, `--cancel-reload`, `--reload-status` never wait on missing endpoint.

---

## File Structure

- Modify: `internal/execution/coordinator.go`, `internal/execution/coordinator_test.go` (`RestoringCount()`)
- Modify: `internal/bridge/protocol.go`, `internal/bridge/protocol_test.go` (allow `"supervisor/drain"`)
- Modify: `internal/antigravity/router.go`, `internal/claude/router.go`, `internal/opencode/{decisions.go,events.go,router.go}`, `internal/orchestrator/runner.go` (read-only active/pending/`ActiveNativeCLICount` probes + tests)
- Create: `cmd/modex-host/drain.go`, `cmd/modex-host/drain_test.go` (`drainController`, `drainSnapshot`, `syncLineWriter`)
- Modify: `cmd/modex-host/{shared_bridge.go,accounts_orchestrator.go,agent_chat.go,serve.go,opencode_serve.go}` (active probes + `drainController` wiring + `codex.sock` gate)
- Modify: `internal/supervisor/{server.go,server_test.go}` (`DrainCommandID`, `Hello` reload fields, callbacks, committing guard, frame filter)
- Create: `cmd/modex-host/exec_unix.go`, `cmd/modex-host/exec_windows.go`, `cmd/modex-host/reload_test.go`
- Modify: `cmd/modex-host/{supervisor.go,supervisor_state.go,main.go}` (drain watcher, `cleanupBeforeExec`, `execReplace`, `--attach` poll bridge, reload flags)
- Modify: `internal/service/{config.go,service.go,config_test.go,service_unix_test.go}` (`ParseRegistration`, `modex service reload`)
- Modify: `AGENTS.md`, `docs/mobile-development.md` (updated upgrade workflow & removal of manual cursor reset instruction)

---

### Task 1: Spec & Plan Baseline
**Files:** `docs/superpowers/specs/2026-12-14-zero-downtime-host-reload-design.md`, `docs/superpowers/plans/2026-12-14-zero-downtime-host-reload.md`

- [x] Finalize `Approved` spec with `cli/native` active-lease hold and `syncLineWriter` framing invariant.
- [x] Write implementation plan and commit docs (`-s`) cleanly on `feat/zero-downtime-host-reload`.

---

### Task 2: Cross-Runtime Active/Pending Probes & Protocol Command

**Files:**
- Modify: `internal/execution/{coordinator.go,coordinator_test.go}`
- Modify: `internal/bridge/{protocol.go,protocol_test.go}`
- Modify: `internal/antigravity/router.go`
- Modify: `internal/claude/router.go`
- Modify: `internal/opencode/{decisions.go,events.go,router.go}`
- Modify: `internal/orchestrator/runner.go`
- Modify: `cmd/modex-host/{shared_bridge.go,accounts_orchestrator.go}` (+ matching package tests)

**Interfaces:**
- Produces:
  - `(c *execution.Coordinator) RestoringCount() int`
  - `bridge.DecodeCommand` accepts `"supervisor/drain"`
  - `(r *antigravity.Router) HasAnyPendingDecision() bool`
  - `(r *claude.Router) HasAnyPendingDecision() bool` & `ActiveNativeCLICount() int`
  - `(d *opencode.Decisions) HasAnyPending() bool`
  - `(s *opencode.Synthesizer) HasActiveWork() bool`
  - `(r *opencode.Router) HasAnyPendingDecision() bool` & `ActiveNativeCLICount() int`
  - `(r *orchestrator.Runner) ActiveCount() int`
  - `(s *sharedBackend) HasAnyPendingDecision() bool`
  - `(h *accountsOrchestratorHost) ActiveExecutions() int`

- [ ] **Step 1:** Write failing unit tests asserting `Coordinator.RestoringCount()`, `DecodeCommand("supervisor/drain")`, `HasAnyPendingDecision()`/`ActiveNativeCLICount()`/`HasActiveWork()`/`Runner.ActiveCount()` (confirming `awaiting_plan_approval` returns `0` while `running` returns `1`), and verify they fail compilation (`go test`).
- [ ] **Step 2:** Implement each small probe method with `nil`-receiver safety and lock discipline matching existing file locks.
- [ ] **Step 3:** Run `(umask 022 && go test -race ./internal/execution/... ./internal/bridge/... ./internal/orchestrator/... ./internal/opencode/... ./internal/claude/... ./internal/antigravity/...)` and verify PASS.
- [ ] **Step 4:** Commit explicit paths with `-s`: `feat(host): add cross-runtime active work and pending-decision probes for drain`.

---

### Task 3: `--serve` Drain Controller & Dual-Backend Admission Wiring

**Files:**
- Create: `cmd/modex-host/drain.go`, `cmd/modex-host/drain_test.go`
- Modify: `cmd/modex-host/{agent_chat.go,serve.go,shared_bridge.go,opencode_serve.go}`

**Interfaces:**
- Consumes: Task 2 probes + `supervisor.DrainCommandID` (`2147483645` — define constant in `internal/supervisor/server.go` or share constant cleanly across Task 3/4). Note: defining `const DrainCommandID = 2147483645` in `internal/supervisor/server.go` in Task 3 or Task 4 avoids duplicate magic numbers.
- Produces:
  - `syncLineWriter`: wraps `io.Writer` with `sync.Mutex` for line-atomic stdout JSON writes.
  - `drainSnapshot`: `{Draining bool, Active int, Reasons []string}`
  - `drainController`: `SetDraining(bool) drainSnapshot`, `Status() drainSnapshot`, `Admit(method string, params json.RawMessage) (func(), error)`, `NotifyChange()`, `Close()`
  - `(s *sharedBackend) SetDrainGate(gate *drainController)` guarding `ServeHTTP` (`codex.sock`) `"turn/start"` calls.

- [ ] **Step 1:** Write `cmd/modex-host/drain_test.go` covering: blocking `turn/start`, `plans/respond` (`implement`/`fresh`), `orchestrator/run/start|followup|retry`, `orchestrator/run/approve` (`approve`/`revise`), `checkpoints/restore`, `accounts/switch|create|delete|login/start`, `cli/native` with `host_draining`; allowing `turn/steer`, `turn/interrupt`, `decision/respond`, `plans/respond` (`stay`), `orchestrator/run/approve` (`reject`), `orchestrator/run/cancel|cleanup`, `cli/native/end`, reads; TOCTOU concurrent `inFlightAdmits` test; generation-guarded cancel+rearm settle grace test (`onDrained` fires only once for latest cycle).
- [ ] **Step 2:** Verify `go test ./cmd/modex-host -run TestDrain` fails (undefined `drainController`).
- [ ] **Step 3:** Implement `cmd/modex-host/drain.go` (`syncLineWriter`, `drainController`) and wire into `agent_chat.go`, `serve.go`, `shared_bridge.go` (`ServeHTTP` `"turn/start"`), and `opencode_serve.go` (wrapping `os.Stdout` in `syncLineWriter`, handling `DrainCommandID` `"supervisor/drain"`, triggering `dc.NotifyChange()` on turn/decision/native-CLI completion, emitting `{"id":2147483645,"event":"supervisor/drained","result":...}`).
- [ ] **Step 4:** Run `(umask 022 && go test -race ./cmd/modex-host/... -run 'TestDrain|TestSharedBackend')` and verify PASS.
- [ ] **Step 5:** Commit explicit paths with `-s`: `feat(host): add drain admission controller for unified and OpenCode bridges`.

---

### Task 4: Supervisor Reload State Machine, Executable Security, `execve` Seam & `--attach` Bridge

**Files:**
- Modify: `internal/supervisor/{server.go,server_test.go}`
- Create: `cmd/modex-host/{exec_unix.go,exec_windows.go,reload_test.go}`
- Modify: `cmd/modex-host/{supervisor.go,supervisor_state.go,main.go}`

**Interfaces:**
- Consumes: Task 3 `supervisor/drain` protocol + `DrainCommandID = 2147483645`
- Produces:
  - `supervisor.Hello`: `+ Reload, CancelReload, ReloadStatus bool`
  - `supervisor.Server`: `DrainCommandID = 2147483645`, `OnReload`, `OnCancelReload`, `OnReloadStatus`, `SetCommittingReload(bool)`
  - `cmd/modex-host`: `resolveReloadExecutable`, `validateReloadExecutable`, `execReplace`, `--reload [--wait] [--timeout 5m]`, `--cancel-reload`, `--reload-status`, `--attach` 5s reconnect bridge in `supervisorClient`.

- [ ] **Step 1:** Extend `internal/supervisor/server_test.go` with tests for `Hello` reload/cancel/status callbacks, `SetCommittingReload(true)` rejecting new attach (`"supervisor is unavailable; reload in progress"`), and rejecting external client `"supervisor/drain"` or ID `>= cliIDStart`. Implement in `internal/supervisor/server.go` and verify `go test -race ./internal/supervisor/...` PASS.
- [ ] **Step 2:** Create `cmd/modex-host/exec_unix.go` & `cmd/modex-host/exec_windows.go` (`resolveReloadExecutable`, `validateReloadExecutable`, `execReplace`) and update `cmd/modex-host/{supervisor_state.go,supervisor.go,main.go}` (`superviseHost` reload state machine, 1s fallback poll, `cleanupBeforeExec()` before `execReplace`, `--attach` `100ms`/`5s` poll loop on `ErrNotExist`/`ECONNREFUSED`/`"reload in progress"`, CLI flags).
- [ ] **Step 3:** Write `cmd/modex-host/reload_test.go` covering:
  - Security validation matrix (world-writable binary/parent, foreign-UID symlink, non-executable, bad `--version`, symlink-preserved upgrade, `t.TempDir()`, Windows unsupported)
  - Mocked `execReplace` verifying `endpoint.json` unlinked & `--serve` exited before exec
  - `--attach` bridge poll success across temporary missing `endpoint.json` / `ECONNREFUSED` vs fast-fail on unsafe permissions (`0755` dir) and 5s timeout error message `"supervisor is unavailable; do not replay uncertain commands"`
  - Real-process `execve` subprocess integration test (compile helper v1/v2 binaries or multi-behavior test binary, start real `--supervise` with in-flight delayed turn + pending decision, swap binary on disk via `os.Rename`, run `--reload` -> verify `turn/start` returns `host_draining`, finish turn -> real `syscall.Exec` replaces same PID -> `--attach` bridge reconnects seamlessly to new instance)
  - `--cancel-reload` mid-turn cancels drain cleanly and re-admits `turn/start`.
- [ ] **Step 4:** Run `(umask 022 && GOOS=windows go build ./... && go test -race ./internal/supervisor/... ./cmd/modex-host/...)` and verify PASS.
- [ ] **Step 5:** Commit explicit paths with `-s`: `feat(host): add in-supervisor drain, execve reload, and attach bridge`.

---

### Task 5: `modex service reload` & Doc Updates

**Files:**
- Modify: `internal/service/{config.go,service.go,config_test.go,service_unix_test.go}`
- Modify: `AGENTS.md`, `docs/mobile-development.md`

**Interfaces:**
- Consumes: Task 4 `modex-host --state-dir ... --reload [--wait|--timeout]` / `--cancel-reload` / `--reload-status`
- Produces: `service.ParseRegistration(platform, content string) (binary, stateDir string, err error)`, `modex service reload [--wait|--cancel|--status] [--timeout 5m]`

- [ ] **Step 1:** Add failing tests in `internal/service/config_test.go` and `service_unix_test.go` round-tripping `Render` -> `ParseRegistration` (Linux `ExecStart` with spaces/`$`/`"`/`%` and macOS XML `ProgramArguments` plist) and rejecting `--wait` + `--cancel` or world-readable registration files.
- [ ] **Step 2:** Implement `ParseRegistration` and `"reload"` subcommand in `internal/service/{config.go,service.go}` with clear one-time `modex service restart` bootstrap hint when talking to pre-reload host binary.
- [ ] **Step 3:** Update `AGENTS.md` and `docs/mobile-development.md` for `modex service reload` and remove obsolete manual cursor-reset steps while retaining never-auto-replay-uncertain-actions invariant.
- [ ] **Step 4:** Run `(umask 022 && go vet ./... && GOOS=windows go build ./... && go test -race -p 2 -count=1 ./...)` and verify PASS.
- [ ] **Step 5:** Commit explicit paths with `-s`: `feat(service): add modex service reload and update host upgrade docs`.

---

### Task 6: Pro Review, PR #146, Live Reload Smoke & Bootstrap Activation

- [ ] **Step 1:** Dispatch `reviewer` (`Model: "pro"`) over `git diff main..HEAD` and fix any Critical/Important findings cleanly.
- [ ] **Step 2:** Re-run `(umask 022 && go vet ./... && GOOS=windows go build ./... && go test -race -p 2 -count=1 ./...)`, commit fixes (`-s`), push & open PR #146, wait for 6/6 CI green, and merge (`gh pr merge --merge --delete-branch`).
- [ ] **Step 3:** Fast-forward `main`, delete branch, build temp binaries from merged `main`, run live isolated supervisor smoke proving `--reload --wait` keeps **exact same PID**, swaps to **new `instance`**, passes `status` & `threads/list`, and `--stop` cleanly; then run `(umask 022 && ./scripts/build.sh)` to install `~/.local/bin/{modex,modex-host}`.
- [ ] **Step 4:** Update gitignored `WORKPLAN.json` + `PROJECT_STATE.md`, verify zero existing restart timers, arm ONE final one-time bootstrap 30s external restart (`systemd-run --user --unit=modex-host-delayed-restart --on-active=30s --collect systemctl --user restart dev.modex.host.service`), and send final summary without obsolete Reset Session Cursor instructions.
