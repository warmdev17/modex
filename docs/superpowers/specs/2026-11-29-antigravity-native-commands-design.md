# Native Antigravity commands and skills

Continue the accepted AGY parity goal with the native per-session command catalog.
AGY 1.5.17 emits 64 name/description entries in available_commands_update,
including installed skills. ACP v1 specifies invocation as ordinary prompt text:
https://agentclientprotocol.com/protocol/v1/slash-commands .

## Contract

- `threads/commands` takes only `thread_id` and optional `workspace`, with the
  existing AGY ownership/workspace and native-terminal rules. Returns
  `{thread_id, available, commands:[{name,description}]}`. Unavailable is distinct
  from an authoritative empty list. No new provider filesystem references.
- Catalogs live on the current ACP session connection, not durable chat settings.
  Notifications replace the whole catalog, including empty/invalid updates.
  Retired clients cannot contribute. Before session/new returns, stage only
  bounded notifications during pending creation and adopt the returned ID only.
- Bounds: 512 commands, 128 KiB raw catalog, name 128 UTF-8 bytes, description
  4096 UTF-8 bytes. Names exclude initial slash, whitespace/control and duplicates.
  Descriptions allow ordinary whitespace, reject NUL/invalid UTF-8. Invalid
  updates invalidate the catalog. Do not expose raw invalid native data.
- Host capability `antigravity_commands` gates Android. An explicit attachment
  menu entry Commands & skills opens a compact searchable picker. Selecting a
  command stages `/name ` before existing draft text; when the draft already
  starts with a slash command, replace just that token and retain arguments.
  Selection never sends. Preserve draft text/files and the ordinary slash typing
  behavior. Keep Codex Skills & plugins unchanged.
- Android request/state is bound to connection, selected thread and workspace.
  Late results are ignored, changing chats clears selection UI, Refresh retries.
  Query each opening; native changes are seen on Refresh without replaying history
  for an already-loaded session. Loading/failure/empty are local to picker.
- `/goal` is native text only, not structured Goal status. No fake child APIs,
  archive/delete, global settings mutation, automatic execution or new dependency.

## Acceptance

Bounded snapshots, before-result notification, foreign session isolation,
replacement/invalidation, workspace denial and native-terminal exclusion;
Android stale responses, insertion preserving arguments/draft, explicit entry,
no send on selection and old-agent fallback; fixture prompt receives exact text.
Go race/vet, affected Android unit/lint/build and emulator flow. Real native
metadata-only catalog check; provider inference and physical phone limits reported.
