# Phase 14 Milestone 1 Design: Multi-Client Event Hub, Persistent PTY Broker, and Standalone Worktree & Worker RPCs

- **Date:** 2026-12-16
- **Branch:** `feat/p14m1-multi-client-pty-worker-core` (from `main @ 6aac1ed`)
- **Status:** In Execution (`p14.m1`)

## 1. Intent & Architectural Decisions

Phase 14 turns Modex from a single-phone remote into a synchronized cross-device agent platform spanning Bubble Tea TUI/CLI (`p14.m2`), `modex ui` + Tauri v2 Desktop (`p14.m3`), and Android. Milestone 1 builds the shared `modex-host` core while maintaining strict wire backward compatibility with already-shipped Android `v0.1.0-dev.98`.

Locked choices:
1. **Additive `Hub: true` Multi-Client Supervisor Event Hub:** Shipped Android (`v0.1.0-dev.98`) connects as Legacy Primary and enforces `seq == cursor + 1` with `message: null` skip tolerance. Adding an explicit `Hub: true` mode in `internal/supervisor` lets Desktop, TUI, CLI, Web, and updated Android clients share one supervisor concurrently alongside a legacy phone or legacy `--cli` viewer without altering legacy frames or cursor contracts.
2. **In-Process Cross-Platform PTY Broker (`creack/pty` + `charmbracelet/x/conpty`):** Persistent shells live inside the host bridge process, survive client disconnects, stream live output ephemerally outside the turn journal, and close cleanly on `modex service reload` without deadlocking zero-downtime host upgrades.
3. **Standalone `worktrees/*` and `workers/*` on `runtime.Registry` + `conversation.Store`:** Independent managed Git worktrees and ad-hoc single-agent workers run on the existing multi-runtime SPI (`codex`, `claude`, `opencode`, `antigravity`), surface concrete readiness failures (Zero-Trust rule), and register neutral `conv_*` records so sessions spawned from Desktop or CLI appear immediately on Android.

---

## 2. Multi-Client Supervisor Event Hub (`internal/supervisor`)

### Reserved Wire ID Ranges (`int32`)
All IDs remain positive `int32` to avoid breaking JSON/32-bit parsers:
- `1800000000 .. 1899999999` (`hubRemoteIDStart..hubRemoteIDEnd`): remote Hub clients (`Hub: true, CLI: false`).
- `1900000000 .. 1999999999` (`hubLocalIDStart..hubLocalIDEnd`): local/SSH Hub clients (`Hub: true, CLI: true`), recognized by `supervisor.CLIRequest(id)`.
- `2000000000 .. 2147483499` (`cliIDStart..cliIDEnd`): legacy single `--cli` lease (unchanged).
- `2147483500 .. 2147483647`: reserved internal supervisor control commands (`storage`, `drain`, `attachment`, `startup`).

`supervisor.HubRequest(id)` matches `[hubRemoteIDStart..hubLocalIDEnd]`. Legacy Primary readers drop/close if a client forges `HubRequest(id)`.

### Handshake & Introspection (`Hello`)
- New fields: `Hub bool`, `ClientKind string` (`tui` | `cli` | `desktop` | `web` | `android` | `other`), `HubClients bool`.
- `Hello{HubClients: true}` returns non-secret client telemetry (`instance`, `count`, `clients[]` with `{client_id, kind, legacy, heartbeat, connected_at}` — never tokens or SSH IPs).
- **Per-Client Handover:** If `incoming := ValidClientID(hello.ClientID)` matches an active Hub session, only that client's stale socket is preempted (2s teardown wait); other connected clients stay untouched.
- **Ref-Counted Attachment:** `OnAttachment(true, ssh)` fires only on `0 -> 1` active attachment (Legacy Primary OR first Hub client); `OnAttachment(false, "")` fires only on `1 -> 0` (when both Legacy Primary and all Hub sessions are disconnected). `OnAttachment` calls execute strictly outside `s.mu` to respect `s.mu` / `s.childMu` lock ordering.
- **Cap:** Up to `maxHubClients = 32` simultaneous Hub sessions; listener `slots` raised from `16` to `64`.

### Hub Wire Protocol & Ephemeral Bypass
- **Ready Ack:** `{"ready":true,"hub":true,"instance":...,"cursor":N,"resynced":bool,"clients":K,"backend":...,"capabilities":[...],"runtimes":[...]}`.
- **Decision Snapshot (on `Cursor == 0`):** Emits active `s.decisions` frames as `{"snapshot":true,"message":<raw>}` before live journal tailing.
- **Private Responses:** `Publish()` intercepts frames with `HubRequest(frame.ID)`, restores the caller's original request ID, routes to `sess.replies` (cap 64; slow/stalled Hub reader triggers self-cancel without blocking `Publish`), and never appends them to `s.Journal` or `s.OnPublish`.
- **Journaled Events:** Non-empty `event != "term/output"` appends to `s.Journal` once; Hub loops emit `{"seq":N,"message":<raw>}` only for non-empty `event` frames (always advancing cursor across `Journal` entries).
- **Ephemeral PTY Stream (`term/output`):** High-volume PTY output MUST NOT enter `s.Journal` (which would evict pending turn events from the 4096-entry journal) or `s.OnPublish` (no Cloud push). `Publish()` fans `term/output` out to each Hub session's `sess.ephemeral` channel (cap 128, non-blocking drop on saturation) wrapped as `{"ephemeral":true,"message":<raw>}`. Clients detect missed offsets via `offset` vs expected next offset and backfill via `term/read`.

### `HubClient` & Host Flags
- `internal/supervisor/hub_client.go`: `DialHub(ctx, addr, token, instance, HubDialOptions)` handles handshake, background reader, per-call pending map, optional heartbeat ticker, cursor tracking, and closed cleanup.
- `cmd/modex-host`: adds `--hub` and `--client-kind` (valid only with `--attach`; allowed with `--backend opencode --attach --hub`).

---

## 3. Cross-Platform Persistent PTY Broker (`internal/ptybroker` + `term/*`)

### Lifecycle & Ring Buffer
- **Bounds:** `MaxSessions = 16`, per-session ring buffer `256 KiB`, single write `<= 64 KiB`, `Cols` clamped/validated `[20..400]` (default `120`), `Rows` `[5..200]` (default `36`).
- **Coalesced Output:** Background reader batches bursts up to `8 KiB` or `16 ms`, writes atomically into the monotonic byte-offset ring buffer (`baseOffset..nextOffset`), and emits `term/output` (`{term_id, offset, next_offset, data_b64}`) outside locks. Pending buffered bytes are flushed strictly *before* emitting `term/exited` (`{term_id, status, exit_code}`).
- **Platform Backends:**
  - Unix (`!windows`): `creack/pty.StartWithSize` with `Setsid`/`Setctty`, immediate slave FD close, `EOF` and `syscall.EIO` treated as normal shell termination, process-group signals (`-pid`), graceful `SIGHUP` -> short grace -> `SIGKILL` on `Close`.
  - Windows (`windows`): `charmbracelet/x/conpty` pseudo-console with `exec.LookPath`, `WaitForSingleObject` + `GetExitCodeProcess` + mandatory `CloseHandle`, `\x03` (`SIGINT`) / `\x04` (`EOF`), `TerminateProcess` + `conpty.Close` on close, fallback shell lookup (`pwsh.exe` -> `powershell.exe` -> `cmd.exe`).
- **Env Hygiene:** Sets `TERM=xterm-256color`, `COLORTERM=truecolor`, `MODEX_TERM_ID=<id>`; optional `env` override map capped at 32 entries and blocks NUL/newlines or dynamic-loader injection variables (`LD_*`, `DYLD_*`, `IFS`, `BASH_ENV`, `ENV`).
- **Reload Drain Integration:** Open PTYs do NOT stall `modex service reload`; `CloseAll()` terminates PTYs cleanly at bridge teardown. While draining, `term/create` returns `host_draining`.
- **RPC Surface:** `term/create`, `term/list`, `term/read`, `term/write`, `term/resize`, `term/signal`, `term/close` dispatched via dedicated 8-slot `termSlots` OOB lane in `bridge.ServeCommandsWithBackgroundSlots`.

---

## 4. Standalone Worktree Manager (`internal/worktree` + `worktrees/*`)

- **Isolation & Path Safety:** Managed worktrees live exclusively at `<stateDir>/worktrees/<wt_id>` (`wt_<12 hex>`, dir mode `0700`, index `<stateDir>/worktrees/index.json` mode `0600`, cap 128). `List()` merges `git worktree list --porcelain` (canonicalizing symlink paths via `EvalSymlinks`) with managed metadata and reports `{is_repo, worktrees[]}` (`dirty`, `ahead`, `behind`, `head_oid`, `branch`, `managed`).
- **Git Safety:** Strips `GIT_DIR`, `GIT_WORK_TREE`, `GIT_INDEX_FILE`, `GIT_OBJECT_DIRECTORY`, `GIT_ALTERNATE_OBJECT_DIRECTORIES`; sets `GIT_TERMINAL_PROMPT=0`; uses Windows `CREATE_NO_WINDOW`. Branch names validated via `git check-ref-format --branch` and reject leading `-`.
- **Concurrency & Safety Guards:** `worktrees/list` and `worktrees/status` run OOB on `storageSlots`; `worktrees/create` supports `idempotency_key` deduplication; `worktrees/remove` refuses non-managed IDs, refuses active agent turns/workers inside that worktree, refuses open PTYs or dirty worktrees unless `force: true`, and supports optional `delete_branch`. Emits `worktrees/updated`.

---

## 5. Standalone Worker Orchestration (`internal/worker` + `workers/*`)

- **Persistence & Recovery:** `<stateDir>/workers.json` (`0600`, max 256 records). On host restart/reload, `Open(stateDir)` transitions previously `running` or `waiting_decision` workers to `interrupted` cleanly.
- **Runtime SPI Dispatch & Zero-Trust Readiness:** `workers/spawn` validates `agent` via `reg.ByID` and checks `adapter.Readiness(ctx, effectiveWS)` (`ready == true`), returning the concrete missing requirement if unavailable (never launching blind). Creates optional isolated managed worktree, calls `adapter.Handle("threads/start", ...)`, persists a neutral `conversation.Store` record (`Worktree`, `ParentExecID`) so workers show in Android/Desktop session lists, and fires `adapter.Handle("turn/start", ...)` (rolling back auto-created isolated worktree if `turn/start` immediately fails).
- **Live Telemetry & Drain:** `workerHost.WrapEmit` maps agent deltas (bounded `4 KiB` `OutputPreview`, throttled `worker/updated`), `decision/required` <-> `decision/resolved` (`waiting_decision` <-> `running`), `turn/completed`, and `error` without holding locks across emits. `dc` includes `"worker_active"` so `modex service reload` drains running workers cleanly before `execve`.
- **RPC Surface:** `workers/spawn`, `workers/list`, `workers/get` (OOB `checkSlots`), `workers/send` (turn/start or steer), `workers/stop` (OOB `prioritySlots` -> `turn/interrupt`), `workers/cleanup` (refuses active worker; optional managed worktree cleanup).
- **Host Capabilities:** Advertise `multi_client` and `pty` (Codex + OpenCode hosts), `worktrees` (when `gitpanel.Available()`), and `workers` (Codex unified host) in `ready.capabilities`.
