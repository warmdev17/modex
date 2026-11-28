# Antigravity Execution Modes Implementation Plan

> **For agentic workers:** Use subagent-driven-development with scoped owners.

**Goal:** Select native AGY execution modes from Android and recover safely
from failed restoration without losing a draft or permanently locking a chat.
**Architecture:** Extend acknowledged ACP session options, persist per-chat
mode/recovery state and publish sanitized option snapshots. Android uses the
same compact composer row as Codex with an AGY-specific one-tap selector.
**Tech Stack:** Existing Go ACP/supervisor, Kotlin Compose and SSH journal.
**Spec:** `docs/superpowers/specs/2026-11-28-antigravity-execution-modes-design.md`

## Global Constraints

- No dependencies, global AGY setting changes, synthetic mode catalog or
  inferred Codex plan-confirmation behavior. Values come from the runtime.
- Keep `threads/options` / `threads/options/set` request shapes; add supported
  `id:"mode"`. Both results and `thread/options/updated` event params use
  `{thread_id,options,mode_restore_required}`. Missing recovery flag means false
  for legacy hosts; malformed flag is not a confirmed usable snapshot.
- Each option has `id`, `name`, `currentValue`, `options`; each choice has
  `value`, `name`, optional `group`, optional plain-text `description` bounded
  to 512 characters. Native mode catalog/current value must agree.
- Hello adds `antigravity_session_modes`. Android gate is `agySessionModes`;
  keep existing `agySessionOptions` and old-host fallback unchanged.
- Native model/thinking uncertainty stays independent from the mode recovery
  marker. No pending, disconnected, busy or foreign-session mutations.
- Failed restoration persists the marker; read-only Refresh skips automatic
  mode restoration and returns the actual catalog. Explicit same-value mode
  SET is allowed for recovery. ACK plus durable save clears the marker.
- Mode recovery blocks host turn/start and turn/steer and Android Send.
  No automatic mutation replay. Preserve drafts and attachments.
- Persisted mode is cleared durably before granting a native terminal lease;
  descriptor includes the confirmed `mode` for AGY's `--mode` argument. Reject
  recovery-required/failed-save handoffs. Other native runtime launch unchanged.
- Primary alone writes PROJECT_STATE; it is the only progress tracker.
  No push/merge/public release without further user instruction. APK previews
  go in main checkout `.modex/previews/`, package/signer/data remain unchanged.

## Review Focus

- A live options event newer than a pending read/set reply must win.
- A rejected restoration must not make GET/SET recovery unreachable.
- Persistence failure must not admit a prompt or transfer terminal ownership.
- Reopening a chat must not silently substitute an approval mode.
- Missing/old host capabilities must preserve Codex and old AGY behavior.

### Task 1: ACP, router and native handoff

Owner `coder-be`. Own `internal/acp/{client.go,client_test.go}`,
`internal/antigravity/{router.go,router_test.go,session_options.go,native_cli.go,native_cli_test.go}`,
`cmd/modex-host/{supervisor.go,shared_cli_unix.go,native_cli_test.go}`
and directly associated Go tests required by changed native descriptors.
No Android, public docs, integration Python or PROJECT_STATE edits.

Produces the Global Constraints protocol. Reuse `Client.SetOption`, existing
option-version validation, router persistence/lease boundaries and private CLI
descriptor validation. Add `mode`/recovery record fields and acknowledged
current-mode state as needed; avoid a second generic settings framework.

- [x] Write failing tests in existing fixtures for native mode descriptions,
  valid-current membership, all offered values, malformed ACKs and duplicate/
  conflicting current_mode_update/config_option_update. Verify failure first.
- [x] Extend ACP parse/update snapshots and router options for mode. Reuse
  bounds and deep-copy semantics. Emit `thread/options/updated` only for known
  conversations, with effective native mode and mode recovery state.
- [x] Add failing router cases for restart restore, removed value, rejected
  restore, repeated read-only GET, explicit same-value SET recovery and
  persisted marker surviving restart without another restoration attempt.
- [x] Implement recovery without bypassing uncertain model/thinking saves.
  Assert turn/start and turn/steer denied while recovery/persistence is pending.
- [x] Cover wrong workspace/runtime, active turn/permission, save failure and
  terminal ownership. Add AGY descriptor `mode` validation/`--mode` launch;
  invalidate stored preference atomically before a successful handoff.
- [x] Run focused red/green tests, affected race tests and vet (Go 1.23.12,
  umask 022). Commit explicit owned paths as coherent backend milestone.

### Task 2: Android mode UI and acknowledged state

Owner `coder-fe`. Own Android production/unit/instrumentation files only:
`AntigravityOptions.kt`, `Protocol.kt`, `ModexViewModel.kt`, `ChatWorkspace.kt`,
affected tests and a focused AGY mode smoke registered in `TransportSmoke.kt`.
Consume Global Constraints; no Go, docs, build config or PROJECT_STATE edits.

- [x] Add failing parser/capability tests: mode metadata, optional description,
  malformed current/recovery flag, old-host fallback, unknown choices.
- [x] Extend `AntigravityOption` with bounded descriptions using a default
  parameter so existing model/thinking callers remain compatible. Add the
  `agySessionModes` capability and recovery state carried by snapshots.
- [x] Add real ViewModel regression coverage for ACK/pending/uncertain reads,
  recovery while effective value already selected, events newer than pending
  replies, cross-chat/disconnect isolation and preserved drafts/attachments.
  Follow existing generation/revision patterns; clear settings state on detach.
- [x] Add compact AGY mode control at Codex's current composer-row position,
  one-tap rows with native names/descriptions and existing app dialog styles.
  No additional Submit. Keep pending current value until ACK. Plan/send pink;
  others blue. Keep Worked/Agents placement and Codex toggle unchanged.
- [x] Refresh remains reachable after restore failure; show actionable inline
  recovery within the mode surface, block Send until explicit mode ACK/save.
  Retain no-ripple/no-outline feedback preferences and accessible touch areas.
- [x] UI smoke checks catalog labels, pending/failed/recovery states, one-tap
  selection, compact placement, Plan accent and Codex fallback. Run unit/lint
  and test-APK build with JDK21/offline cache; commit explicit Android paths.

### Task 3: Acceptance, documentation and delivery

Owner primary. Own `scripts/test_antigravity_modes_supervisor.py` if a small
isolated test is needed, `docs/{agents.md,vi/agents.md}`, plan/spec and state.
Devops may own APK builds/emulator operations after source is stable; no code
edits. Reviewer/tester remain read-only. Backend/Android owners repair findings.

- [x] Review each task's full commit range against spec and quality. Reconcile
  actual diff/commands; fix important findings with a failing regression.
- [x] Run integrated Go race/vet and isolated supervisor checks: native mode
  catalog/ACK/isolation, fixture restart/recovery marker, no mutation replay.
  Native empty-session listing is an existing limitation; do not introduce
  native-session import to bypass it or claim untested provider persistence.
- [x] Run Android unit/lint and matching release-target AGY mode/Codex smokes;
  verify rendered compact UI at shipping size and enlarged font.
- [x] Build versioned preview code 59 with established signer, seed encrypted
  fixture on code58, install-r59, verify retained state and distributable
  identity. Stage APK under main `.modex/previews/`, record hash/source.
- [x] Whole-branch independent review and bilingual AGY docs. Update state
  with actual evidence, limitations, clean commits and remaining work.
- [x] Install only the exact isolated-tested host. As the final operational
  step, check existing restart jobs and schedule one external 30-second
  restart, then reply immediately with Android reset-cursor instructions.

## Acceptance evidence

Source host `fc5af92`, Android `69d0653`. Native AGY 1.5.17 catalog/ACK and
second-session isolation passed without inference; controlled supervisor
recovery/restart checks passed. Full Go race/vet passed after final recovery
fixes; independent fix review addressed all five reproduced findings.
Android 202 unit tests and lint (0 errors, 19 existing warnings, one hint)
passed. Release-target mode smoke passed at font scales 1.0 and 1.3,
including an accessible action for selecting the current recovery mode.
Encrypted in-place upgrade 58 to59 passed. Physical-device TalkBack and
provider-backed inference were not exercised. Native empty-session discovery
remains a separate follow-on; no global user settings were modified.
The exact tested host was installed and activated through one external delayed
restart. Active process version and checksum were verified after activation.
