# Native AGY Commands Implementation Plan

> Use executing-plans and test-driven-development; primary implements inline while specialists are quota limited.

**Goal:** Select native AGY commands/skills on Android and submit via existing prompt transport.
**Architecture:** Bounded ACP session snapshot, workspace-scoped read-only router endpoint, explicit composer picker.
**Tech Stack:** Go standard library; existing Kotlin Compose/JSON.
**Spec:** ../specs/2026-11-29-antigravity-native-commands-design.md

## Global constraints

Preserve native identities, drafts/files, slash typing and Codex references.
No new dependency or fabricated provider APIs. Use PROJECT_STATE.md as sole tracker.

## Review focus

Notification-before-result races; stale session/connection responses; invalid
catalog replacement; no automatic execution; native-terminal ownership.

## Task 1: ACP and host endpoint

- [x] Add failing ACP tests for bounded valid/empty/invalid snapshots, foreign IDs,
  before-NewSession-result delivery and isolated sessions.
- [x] Implement Command{Name,Description}, Commands(id) snapshot and bounded
  staging during NewSession; process available_commands_update independently of turns.
- [x] Add failing router/protocol tests; implement threads/commands using existing
  workspace/load/terminal rules and advertise antigravity_commands.
- [x] Verify affected packages, full Go race/vet and isolated supervisor exact text.

## Task 2: Android picker

- [x] Add failing unit tests for catalog parsing, scoped late replies and command
  insertion preserving draft/arguments; implement native model/state.
- [x] Wire gated Commands & skills menu and compact searchable picker into composer,
  ViewModel request/result and MainActivity. Selection stages text, never sends.
- [x] Add emulator fixture covering open/select/no-send/send exact text and fallback.
- [x] Run Android unit/lint/release build and matching signed emulator smoke.

## Task 3: Review and handoff

- [x] Review diff/security boundaries, fix concrete findings with regressions.
- [ ] Update directly related docs/PROJECT_STATE and commit coherent verified changes.
- [ ] Stage increasing signed preview in main .modex/previews, verify upgrade.
- [ ] Isolated-test final stamped host, atomically install then schedule external
  one-shot30s restart as final action. Report actual gaps, no unsolicited publish.
