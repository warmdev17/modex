# Native Antigravity conversation discovery

This milestone applies the existing agent-neutral session browsing design to
the active goal of AGY parity with Codex: native CLI chats should appear and
open without creating a replacement session or sending a prompt.

## Approach

Use AGY's advertised ACP list/load APIs. Reuse Android's routed agent list
and existing history UI; add no new import screen. Reading private databases
or synthesizing conversation IDs from provider session IDs is unnecessary.
AGY1.5.17 was observed returning global sessions even when list includes cwd.

## Behavior and boundaries

- Explicit `threads/list(agent=antigravity)` refreshes native discovery before
  paging the Modex registry. CLI's workspace query stays scoped to its
  canonical folder; Android's explicit `all_workspaces:true` can discover
  native chats across accessible existing workspace directories.
- Keep `Client.List` workspace-bound for session load. A separate enumeration
  path may return global metadata but must not register foreign sessions as
  loadable in the default workspace's ACP client.
- Discovery reads metadata only, with bounded pagination, cancellation,
  duplicate/cyclic cursor detection and existing state/frame limits. Never
  load histories, send prompts or change global AGY settings while listing.
  Bound row decoding as well as accepted candidates; malformed rows must not
  amplify a legal frame into unbounded allocations. Require native loading
  support before importing chats which the user will be able to open.
- Validate IDs and canonical absolute workspace directories. Ignore rows
  outside an explicitly requested workspace and malformed or missing roots.
  Do not expose a raw native session as the Modex conversation identity.
- Adopt each valid `(canonical workspace,native ID)` once into the existing
  private registry with a random stable Modex ID. Commit the batch durably
  before returning new IDs. On list/save failure preserve existing records
  and page those saved rows with `discovery_warning:"antigravity_unavailable"`.
  Android and CLI display a fixed, bounded refresh/retry notice for that code;
  no raw upstream errors. Never replace saved rows with an empty failure list.
- Preserve existing records, project/projectless assignment, remembered
  model/thinking/mode/recovery state and active/native-terminal ownership.
  Deduplicate repeated native rows and page overlap. Keep Modex-created empty
  chats that AGY has not listed. Existing user-visible titles remain; an
  empty title may use bounded native title metadata.
- Refresh discovery only on the first Modex page; subsequent pages reuse
  the adopted registry and stable existing cursor behavior. An explicit
  first-page refresh can discover newly created native chats.
- A Codex-only or legacy combined list does not launch optional AGY discovery;
  it retains the current registered AGY rows. This preserves the responsive
  Codex path and old-client behavior. OpenCode remains unchanged.
  Slow discovery must not block ordinary requests to other agents. Preserve
  preceding attachment-context ordering and one conversation per native key
  when discovery overlaps a Modex-created native session.
- Opening an adopted chat reuses the existing workspace validation/load,
  mode recovery and exclusive terminal handoff. Nothing claims remote control
  of an independent running AGY CLI; Modex's own native-terminal lease stays
  authoritative. No session archive/delete/fork or Goal API is added.

## Acceptance

Tests must show native metadata -> durable Modex ID -> existing history load
-> restart -> same ID, including all-workspace and single-workspace cases,
canonical symlink aliases, overlapping pages, invalid roots/IDs, cyclic
cursor, cancellation, save failure and retained registry-only chats. Verify
global enumeration never makes a foreign native session loadable in a
workspace-bound client. A list operation must produce zero prompts/history
loads. Native no-inference validation may enumerate metadata without printing
private conversation titles, IDs or transcript contents.

Android already sends routed per-agent all-workspace requests. Add the bounded
warning to its existing list status so failed discovery remains visible without
losing saved rows. Verify through an isolated
supervisor, full Go race/vet and affected script checks. Keep the branch local;
test and activate an exact stamped host only after independent review, using
the established delayed external restart rule. Physical-device and native
provider execution gaps must be reported separately.
