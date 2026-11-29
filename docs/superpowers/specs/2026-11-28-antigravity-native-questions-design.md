# Native Antigravity question forms

Apply the existing question-card experience to the active AGY parity goal.
AGY1.5.17 was probed in isolated disposable sessions: native form accept,
cancel, and a two-question response combining a write-in and a selection
all completed. Synthetic wire evidence: `/tmp/modex-agy-native-question-roundtrip.md`.
Reuse this observed contract and the existing UI; no new interaction design.

## Native and Modex contracts

- Only an ACP chat client with a registered question handler advertises
  `clientCapabilities.elicitation.form:{}`. Existing startup callers, readiness
  checks and metadata discovery do not newly advertise unsupported UI.
- Handle `elicitation/create` with the original string/integer JSON-RPC ID,
  sessionId, optional toolCallId, mode `form`, message and requestedSchema.
  Bind requests to a live admitted native session/turn. Cap pending requests,
  schema/text/choice sizes; reject duplicates, foreign/stale sessions, URL,
  secret/hidden, nested or unsupported schema forms without auto-answering.
  Unsupported requests use the native rejection path so AGY can fall back to
  chat, rather than rendering raw schemas or accepting unknown data.
- Support the observed flat string object: text questions and string oneOf
  choices with const/title (string enums may use their values as labels).
  A matching optional `<question>_other` string property is the write-in
  branch, not a second question. Preserve native property/value identity;
  do not assume that option labels equal wire constants. Validate all schema
  constraints supported by the adapter; reject unsupported constraints.
- Bound to eight logical questions, sixteen choices each, 64KiB schema,
  1024-byte question copy, 256-byte choice label and 4096-byte answers.
  Preserve deterministic native question order. No new dependencies.
- Reuse `decision/required` with method `item/tool/requestUserInput`, existing
  thread/turn/item identity and `context.questions`. A choice includes optional
  `value` (native const); a question can include `otherId` (native write-in key)
  and `allowOther:false` when no write-in exists. Absent fields retain current
  Codex/OpenCode semantics. Add `context.availableDecisions:["cancel"]` only
  for native AGY forms; existing question cards do not gain implicit cancel.
- Answer retains `result.answers: {key:{answers:[string]}}`. A chosen option
  uses question ID with its native value; Other uses otherId with typed text.
  Exactly one branch per logical question, one nonblank bounded answer each,
  no extra keys, contradictory branches or unknown native choices. Flatten
  accepted values to ACP `{action:"accept",content:{nativeKey:value}}`.
  `{decision:"cancel"}` maps exactly to ACP `{action:"cancel"}`.
- Consume once before writing upstream. Duplicate/stale/double taps cannot
  replay. A transport failure is uncertain, never automatically retried;
  clear the matching visible card and surface a fixed safe failure notice.
  Invalid answers leave the request pending for correction. Permission
  requests remain a separate type and keep existing allow/deny behavior.
- Reattach snapshots retain live pending forms. Turn completion, Stop,
  client loss/retirement and native handoff remove stale forms; no persisted
  raw request can be replayed after host restart. Keep session isolation,
  request-reader callbacks nonblocking and Stop/decision priority dispatch.

## Clients and acceptance

Android uses its existing question card/fields, selected-state styling and
Submit button, with Cancel only when explicitly offered. Option values and
Other keys are honored by the common answer builder; ordinary cards retain
label answers. Modex CLI honors these same keys, displays each question's
choices, accepts a numbered choice or explicit custom text and offers cancel.
Neither client sends a normal prompt as a substitute for the ACP response.

TDD and isolated-supervisor evidence must cover selected/native-value,
write-in text equal to a visible label, multiple questions, cancel, invalid
answers, duplicate IDs/replies, stale/foreign sessions, Stop/reattach and
uncertain delivery. Native AGY round trips through the tested host must
verify selected, write-in and cancel without reading existing user sessions.
Run affected/full Go race/vet, Android unit/lint and release instrumentation,
encrypted in-place upgrade and exact signed preview checks. Stage private
APK in main `.modex/previews/`; no unsolicited push, merge or public release.
Activate an isolated-tested exact host with the established delayed external
restart only as the final operational step. Report physical-device gaps.
