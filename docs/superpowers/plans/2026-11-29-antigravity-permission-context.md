# AGY Permission Context Implementation Plan

> Use executing-plans, test-driven-development and verification-before-completion.

**Goal:** Review native AGY command and working directory before one-time approval.
**Architecture:** ACP whitelist decoder → existing router decision context → unchanged Android62/CLI controls.
**Tech Stack:** Go standard library and existing Android instrumentation.
**Spec:** ../specs/2026-11-29-antigravity-permission-context-design.md

## Global constraints

No new dependencies, Android production UI or provider-policy changes. Never
allow a known command based on omitted/truncated/contradictory review data.
Use PROJECT_STATE.md as the sole tracker and preserve pending decision identity.

## Review focus

Malformed field aliases/duplicates; args versus rawInput discrepancy; hidden
command suffix/control characters; wrong session/client/turn; older generic
requests and complete context on replay.

## Task 1: Bound native review metadata

- [ ] RED: add ACP permission tests for exact command/Cwd/kind and omission of
  unsafe or incomplete data, field duplicates/aliases, conflicting args and limits.
- [ ] GREEN: add permission-context decoder in internal/acp/permissions.go;
  extend PermissionRequest, then feed handlePermission's existing once choices.
  Invalid review metadata removes AllowOption; keep native Decline where offered.
- [ ] RED/GREEN router tests: propagate command/cwd/kind while preserving title
  and availableDecisions, workspace scoping and native response identity.

## Task 2: Verify existing clients and native runtime

- [ ] Add isolated supervisor replay/accept/decline regression with native fixture.
- [ ] Add matching-release Android permission context smoke, full command/path,
  pending disabled controls and decline-only incomplete context; run on installed62.
- [ ] Full Go race/vet, enabled Python suite and affected Android checks.
- [ ] Fresh actual AGY sandbox accept/deny round trips, no user files/config writes.

## Task 3: Delivery

- [ ] Independent review, regress concrete findings and update related docs/state.
- [ ] Commit source; verify exact stamped host in isolated supervisor and install
  atomically with old binary backup. Keep Android62 APK unchanged.
- [ ] Arm one external30s service restart as final operational action and hand off.
