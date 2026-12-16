# Phase 14 Milestone 2 Design: OpenCode-Style Borderless Bubble Tea TUI & Scriptable JSON CLI

**Date:** 2026-12-16
**Scope:** `internal/hubclient`, `internal/cli`, `internal/tui`, and `cmd/modex` (consuming shipped `p14.m1` Hub/PTY/Worktree/Worker RPCs without altering `modex-host` wire contracts)

---

## 1. Objectives & Constraints

1. **Thin, host-neutral client architecture:** All state discovery, agent execution, Git worktrees, worker orchestration, and persistent PTYs stay inside `modex-host`. Both `internal/cli` and `internal/tui` connect over `internal/supervisor.DialHub` (`Hub: true`, `ClientKind: "cli"` / `"tui"`, `CLI: true`).
2. **Zero-Trust & secret hygiene:** Never echo `supervisor.Endpoint.Token`, local credentials, or raw SSH private state in CLI/TUI output, JSON responses, or logs.
3. **100% backward compatibility:** Preserve existing `modex cli [--native]`, `modex service`, `modex doctor`, `modex pair`, `modex cleanup`, `modex upgrade`, `modex --version`, and `modex --target ...` workflows.

---

## 2. `internal/hubclient`: Endpoint Resolution & Hub Transport

- `ResolveStateDir(flagStateDir string) (string, error)`: Explicit clean path, or `service.InspectRegistration(home)` state dir, falling back to `~/.local/state/modex-phone`.
- `NewClientID() string`: 32 lowercase hex chars (`crypto/rand`) matching `supervisor.ValidClientID` (`[0-9a-fA-F_-]`, length `16..64`).
- `DialLocal(ctx, stateDir, opts) (*supervisor.HubClient, supervisor.Endpoint, error)`: Reads `supervisor.ReadEndpoint(stateDir)`, fills default `ClientID` when empty, invokes `supervisor.DialHub`, and maps offline (`os.ErrNotExist`, connection refused) or pre-`p14.m1` supervisor rejections into actionable user errors.
- `CallJSON[T any](ctx, c, method, params) (T, error)`: Typed wrapper around `c.Call` with structured JSON unmarshaling.

---

## 3. `internal/cli`: Scriptable `--json` CLI

- Supports flag reordering around positional arguments (stopping before `--`) so `modex workers stop wk_abc --json` and `modex workers stop --json wk_abc` behave identically.
- Commands & aliases:
  - `agents [list|check <agent>]` -> `agents/list`, `cli/agents/check`
  - `sessions` / `threads`: `list`, `start`, `read`, `send` (with `--steer`, `--wait`, streaming deltas), `interrupt`/`stop`, `status`
  - `worktrees` / `wt`: `list`, `create`, `status`, `remove` (`--force`, `--delete-branch`)
  - `workers` / `wk`: `list`, `spawn` (`--worktree`, `--wait`), `get`, `send` (`--steer`, `--wait`), `stop`, `cleanup`
  - `term` / `pty`: `list`, `create` (`-- cmd...`), `read` (`--offset`, `--raw`), `write` (`--newline`, `-` stdin -> `data_b64`), `resize`, `signal`, `close`, and interactive `attach` (raw terminal mode with `defer RestoreTerm`, initial `term/read(0)`, ephemeral `term/output` streaming + offset gap catch-up via `term/read`, `Ctrl+]` (`0x1d`) clean detach without closing remote PTY, cross-platform resize watcher `SIGWINCH` on Unix / 250ms poll on Windows)
  - `events`: continuous event stream (`--since`, `--filter`, `--ephemeral`, NDJSON with `--json`)

---

## 4. `internal/tui`: OpenCode-Inspired Borderless Bubble Tea Cockpit

- **Palette & Visual Hierarchy:** Catppuccin Mocha (`DESIGN.md`: `#11111B` Crust, `#181825` Mantle, `#1E1E2E` Base, `#313244` Surface0, `#CDD6F4` Text, `#89B4FA` Blue accent, `#F5C2E7` Pink strictly in Plan mode, Green/Yellow/Peach/Red semantic accents). Zero outer box clutter: flat tonal bands, hairline `│` sidebar divider, left `┃` prompt/composer accent bars.
- **Responsive Cockpit Layout:**
  - Header bar: workspace, active runtime/model/mode, connection & cursor status, Vibe/Tech indicator.
  - Scrollable transcript viewport with `historySequence` delta overlap dedupe, width-aware markdown/code rendering, and `Ctrl+D` toggle between `Vibe` (clean summary/deltas) and `Tech` (tool/command/file pills & full metadata).
  - Conditional right sidebar (`Ctrl+B`, auto-shown at `>= 104` cols): Sessions, Workers, Worktrees, and PTY Terminals with live Hub updates.
  - Inline decision/question banner (`[a]` Accept, `[d]` Decline, `[c]` Cancel, or numbered/text answers) synchronized across all Hub devices (`decision/required`, `decision/resolved`, `decision/reset`).
  - Bottom composer band with `@file` (`workspace/files`) and `/slash` (built-ins + `threads/commands` + `/mode plan`) popups, `Ctrl+K` fuzzy command palette, `Ctrl+T` embedded persistent PTY drawer (`Tab` focus swap, auto-resize/output), `Ctrl+Y` OSC 52 SSH-friendly clipboard copy (capped at 64 KB), `Esc` turn interrupt, and automatic Hub reconnect backoff (`250ms..2s`, resetting `cursor = 0` if `instance` changes on `modex service reload`).

---

## 5. `cmd/modex` Wiring

- Bare `modex` launches the OpenCode-style Bubble Tea TUI when stdin/stdout are interactive TTYs; non-TTY prints concise grouped help.
- `modex tui [--workspace ...] [--state-dir ...] [--thread ...] [--agent ...] [--detail vibe|tech] [--native]` (`--native` delegates to preserved `launchCLI`).
- Subcommands `agents`, `sessions`/`threads`, `worktrees`/`wt`, `workers`/`wk`, `term`/`pty`, `events`, and `help`/`--help`/`-h` route cleanly while keeping `cli`, `service`, `doctor`, `pair`, `cleanup`, `upgrade`, `--version`, and SSH `--target` unchanged.
