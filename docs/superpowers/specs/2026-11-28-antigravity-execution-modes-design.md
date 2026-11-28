# Antigravity execution modes

Status: proposed for approval. User selected execution modes as the next AGY
milestone after dev.40. Builder choices below need review before implementation.

## Intent and evidence

Choose AGY's execution mode on Android using the compact control above the
composer. Preserve the meaning of the installed runtime's modes and the selected
conversation's identity, model, thinking level and draft.

Fresh AGY 1.5.17 probes in synthetic workspaces, without prompts or inference:

- `session/new` returns `configOptions[id=mode]`, with names, descriptions,
  current value and `default`, `accept-edits`, `auto`, `plan` choices.
- `session/set_config_option` acknowledges the selected mode and emits
  `current_mode_update` followed by `config_option_update`.
- A second session is unchanged. Same-process load preserves Plan. A new
  ACP process loading the synthetic empty session resets it to Default.
  This last observation does not prove behavior for chats with recorded turns.
- Global AGY settings bytes were unchanged. Probe sessions were closed.

Native names/descriptions determine what Android offers. In particular, Plan
does not imply Codex's plan-confirmation workflow or a Modex read-only sandbox.
See [AGY execution modes](https://antigravity.google/docs/cli/modes) and
[ACP](https://antigravity.google/docs/ide/extensions/acp/).

## Approach

Extend the existing acknowledged session-options path used for model/thinking.
It already validates values, serializes idle updates, persists choices and
blocks sending after uncertain changes. A separate `session/set_mode` adapter
would duplicate that state machine. Global CLI configuration does not provide
conversation-local settings. The options approach is the builder's proposal.

## Behavior

- A compact current-mode button occupies the same left position above the
  composer as Codex's mode control. Tapping opens a small native-style choice
  dialog using the existing app components and Catppuccin palette. Each row
  shows its native label and description; one tap applies the choice. No
  separate Submit step. Existing pressed/hover feedback preferences remain.
- The displayed mode follows acknowledgement, not the tapped row. Plan uses
  the existing pink mode/send accent; other modes use blue. Worked time and
  Agents retain their current right-hand positions.
- Mode changes require an idle owned chat, no pending decision, no uncertain
  setting change and no attached native terminal. Disable repeated changes
  while waiting. Stop continues to control active turns independently.
- Keep drafts and attachments on failure. An unconfirmed mutation requires
  Refresh before sending; never replay the mutation on reconnect.
- Offer only valid modes from the selected session's current catalog. Missing
  or malformed mode state is unavailable, not an invented Default. Older
  hosts/AGY builds retain their existing controls without this mode picker.

## State and protocol

- Reuse `threads/options` and `threads/options/set` with `id: "mode"` and
  the native value. Add optional bounded descriptions to selector choices.
  Validate selected values against that exact session's catalog.
- Add `antigravity_session_modes` to host capabilities and an Android
  capability gate. Legacy Android ignores the extra selector; new Android
  hides mode controls when connected to an older host.
- Relay sanitized acknowledged option snapshots through `thread/options/updated`
  with the existing `{thread_id, options}` result shape. Only a known AGY
  session can emit/consume them. Guard pending read/set replies against a
  newer live snapshot and against chat/host changes, using the existing
  request generation/revision patterns. No provider credentials/raw inputs.
- Record the last confirmed Modex mode with its conversation, like model and
  thinking. Restore it after ACP load only if the runtime still offers it.
  If restoration fails, block sending and retain the draft. Persist a
  mode-recovery-required marker with the conversation before allowing any
  further action; an unpersisted recovery state fails closed. Subsequent
  options GET/Refresh must skip automatic mode restoration and return the
  native catalog/effective value, plus `mode_restore_required: true`, even
  after a host restart. Refresh is read-only and does not clear that marker.
  The user must explicitly select an offered mode (including the currently
  highlighted value); its successful native ACK and durable save clear the
  marker. This recovery SET is allowed while that mode marker is present,
  without bypassing unrelated uncertain model/thinking changes. There is no
  automatic retry of a rejected or unconfirmed restoration. Surface the
  recovery marker in options responses/live snapshots and keep both Android
  sending and host turn admission blocked until it is resolved.
  A missing stored mode follows the native value. A stored mode that is no
  longer offered also requires explicit recovery; never substitute another
  self-approval level. If the runtime provides no usable mode catalog, explain
  the missing runtime support while retaining history and the draft.
- Native terminal handoff remains exclusive. Pass the confirmed selected
  mode to the native terminal session when available. Before transferring
  control, durably invalidate the stored mode preference so reopening Android does
  not force an obsolete Modex permission choice over unobserved terminal
  changes. On return use ACP's newly acknowledged effective mode; no claim
  of live cross-client synchronization is added. A failed invalidation refuses
  handoff, and a mode-recovery-required chat requires resolving that state
  before handoff.
- Project/host defaults and AGY global settings are unchanged. Codex's
  binary Default/Plan behavior and OpenCode controls remain unchanged.

## Acceptance

- ACP fixtures cover catalog parsing/descriptions, all offered modes,
  invalid/malformed responses, session isolation, duplicate/reordered updates,
  exact ACK validation and pending-turn/decision exclusion.
- Router tests cover workspace/runtime isolation, save failures, restart
  restore, read-only refresh and explicit same-value recovery after a failed
  restoration, missing/removed modes, native-terminal handoff and legacy records.
- Android tests cover parsing/capabilities, labels/descriptions, one-tap ACK,
  pending/uncertain/refresh behavior, live updates versus stale replies,
  preserved drafts, chat switch/disconnect and old-host fallback.
- Emulator verifies mode dialog and compact composer placement alongside
  Codex's existing control. Verify encrypted in-place APK upgrade, established
  signer/package and increasing version code. Stage previews in main checkout
  `.modex/previews/`. Report physical-device gaps separately.
- Test a stamped host in an isolated supervisor before activation. Native
  runtime checks use synthetic sessions; provider inference is not necessary
  to verify mode selection and must be reported separately if not run.
- Primary owns integration/PROJECT_STATE. No unrelated native-session import,
  AGY Goal, child transcript, lifecycle operations or completion-duration fix.
  No push/merge/public release is implied by this implementation choice.
