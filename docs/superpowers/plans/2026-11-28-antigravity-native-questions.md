# Native Antigravity Questions Implementation Plan

> **For agentic workers:** Use subagent-driven-development with scoped owners.

**Goal:** Answer native AGY questions from Android and Modex CLI.
**Architecture:** Opt-in ACP form handler bound to live turns; adapt to the
existing decision protocol and extend its generic choice/Other metadata.
**Tech Stack:** Existing Go ACP/router/CLI and Android Compose question card.
**Spec:** `docs/superpowers/specs/2026-11-28-antigravity-native-questions-design.md`

## Global Constraints

- Follow the exact native/Modex contracts, bounds and safety rules in the spec.
- Keep Codex/OpenCode old question answers unchanged when metadata is absent.
- Reuse current form styling; no dependencies or unrelated UI/host refactors.
- Native string IDs and choice constants remain distinct from visible labels.
- No secret/raw form envelopes in user logs; no stale or uncertain replay.
- Primary owns contracts, integration, docs and PROJECT_STATE. Backend owns Go;
  frontend owns assigned Android files. No recursive agents, publishing or
  service operations by specialists. Worktree/source changes are shared.

## Review Focus

- Choice labels or write-in text equal to a native value must not select the
  wrong branch. Preserve chosen const and exact native property key.
- Prompt admission/update races cannot orphan a form or show a foreign card.
- Stop/finish/disconnect must close pending UI without sending stale answers.
- Unknown schema constraints must not silently become unchecked input.
- Existing Codex/OpenCode clients and ACP metadata/readiness startup stay valid.

### Task 1: Native ACP, router and CLI questions

Owner backend. Files `internal/acp/client.go`, new focused question parser/
lifecycle files/tests, `internal/antigravity/router.go` and focused question
adapter/tests; `cmd/modex-host/cli_runtime_chat.go` and affected CLI fixtures.

Produces the exact additive decision context/result contract in the spec;
Android Task2 depends only on that fixed contract and can proceed in parallel.

- [ ] Add failing ACP fixtures for opt-in capabilities, native string IDs,
  selected/write-in/multi/cancel, malformed/unsupported/foreign/stale input,
  size limits, duplicate IDs/replies, Stop/turn cleanup and uncertain writes.
- [ ] Implement minimal bounded parser, pending-turn lifecycle and reply API;
  keep existing Start/permission callers compatible and callbacks nonblocking.
- [ ] Add failing router/supervisor-path regressions for required/resolved,
  reconnect snapshot, wrong/contradictory result correction, native values,
  completion/cancellation races and uncertain delivery consumption.
- [ ] Adapt native requests to existing decision events and validate exact
  branch-specific results before replying. Preserve permission behavior.
- [ ] Extend Modex CLI's native-metadata question path for per-question choices,
  custom text and cancel, with existing unmarked question behavior unchanged.
- [ ] Run focused RED/GREEN, full Go race/vet and diff checks; report actual
  evidence. Primary commits after review; no service ops or publishing.

### Task 2: Android option identity, write-in and explicit Cancel

Owner frontend. Files `InlineDecisionCard.kt`, its questionAnswerResult helper,
associated unit tests and one focused question-card instrumentation fixture.

Consumes Task1's exact metadata: optional options[].value, question.otherId,
allowOther:false and explicitly offered context.availableDecisions:["cancel"].
Produces ordinary nested result.answers with native option/Other keys, or
result.decision cancel. Existing ViewModel and decision routing stay unchanged.

- [ ] Add failing unit tests for old label output, native value, Other-key
  routing (including text equal to a label), multiple questions, no Other,
  invalid/empty selection and explicit-only cancel availability.
- [ ] Update common answer builder/card without changing existing styling;
  use an explicit Cancel action only for offered question forms.
- [ ] Add emulator fixture for select/Other/multi/cancel and pending/disabled
  controls, proving submitted keys/values and no duplicate action.
- [ ] Run Android unit/lint/compile checks; report source and actual checks.
  No APK delivery/build-version/signing changes; primary/devops owns packaging.

### Task 3: Review, acceptance and activation

Owner primary with read-only independent reviewer and scoped delivery help.

- [ ] Reconcile diff against contracts and independently review full milestone;
  resolve verified findings with focused regression evidence.
- [ ] Exercise native AGY selected, write-in and cancel through an isolated
  exact candidate supervisor; use disposable synthetic sessions only.
- [ ] Run script regressions and final exact-binary checks; verify Android
  signed preview61, package/signer/version and encrypted in-place60→61 upgrade.
- [ ] Update bilingual support docs and PROJECT_STATE with verified scope,
  source hashes, limitations and remaining parity work. Keep branch local.
- [ ] Install tested binary with backup; final operational action schedules
  one external30s restart. Report reset-cursor/reconnect and remaining gaps.
