# Native AGY Conversation Discovery Implementation Plan

> **For agentic workers:** Use subagent-driven-development with scoped owners.

**Goal:** Show and reopen native AGY conversations through Modex's existing lists.
**Architecture:** Enumerate bounded ACP metadata, adopt once into the private
Modex registry, then reuse existing history/session/ownership code.
**Tech Stack:** Existing Go ACP/router/supervisor and Android list status.
**Spec:** `docs/superpowers/specs/2026-11-28-antigravity-native-discovery-design.md`

## Global Constraints

- Existing session/project neutrality and random Modex conversation IDs stay.
- No native prompts/history loads/global settings mutations during discovery.
- Preserve scoped `Client.List`; global enumeration must not authorize a foreign
  session for `Client.Load` in the default workspace.
- `all_workspaces:true` is explicit authority for global metadata discovery;
  otherwise filter canonical cwd before adoption. Validate absolute existing
  directory, native ID, title bounds and state size.
- First page discovers; continuation pages reuse durable registry. On discovery
  failure return saved rows with `discovery_warning:"antigravity_unavailable"`;
  CLI/Android show fixed copy, never raw upstream error text or empty replacement.
- Stable `(workspace,native ID)` deduplication, including page overlap and
  already registered empty/busy/native-terminal chats; preserve their settings.
- Codex/legacy combined list and OpenCode do not launch native AGY discovery.
- Only necessary Android list-warning wiring; no dependencies, push/merge/public release. Primary
  owns docs/PROJECT_STATE; backend owns scoped Go; reviewers are read-only.

## Review Focus

- Listing global metadata must not grant foreign-workspace load access.
- Failed persistence must not leak unstable new conversation IDs.
- Page cycles/duplicates must not hang or corrupt existing registrations.
- Codex-only list latency must not depend on optional AGY startup/auth.
- Native chat ownership and mode recovery must survive discovery/restart.

### Task 1: Native list enumeration and durable adoption

Owner backend. Files `internal/acp/client.go`, `client_test.go`,
`internal/antigravity/router.go`, `router_test.go`, optional focused
`internal/antigravity/discovery.go` and its tests,
`cmd/modex-host/agent_chat.go`, `agent_chat_test.go` and affected Go fixtures.
Own CLI page decode/render files/tests for the bounded discovery notice too.
Own necessary bounded bridge dispatch and its ordering/concurrency tests.

- [x] Add failing tests for global metadata enumeration without session
  registration and workspace alias canonicalization; keep existing List scope.
- [x] Implement smallest ACP metadata path, bounded to existing frame limits.
- [x] Add `Router.Discover(ctx, workspace string, all bool) error` (or existing
  equivalent) with at most 100 native pages/10,000 valid candidates, reject
  repeated cursors and cancellation; stage valid metadata then persist new
  registry records as one bounded batch. Preserve IDs/settings and roll back
  only the batch's additions on save failure.
- [x] Add scoped/global/duplicate/invalid-directory/title/save/cancel/paging
  regressions, showing no prompt or history load and stable IDs after restart.
- [x] Invoke optional discovery only in explicit AGY `threads/list`, after
  existing parameter validation, only at empty cursor. Propagate ctx/deadline;
  preserve non-discovery fixture routers/OpenCode/legacy combined behavior.
- [x] Run affected race tests/vet/diff check. No commit until primary review.
- [x] Resolve independent-review findings: slow discovery cannot block other
  agents; row parsing must be memory-bounded and cancellable; list-only
  runtimes cannot import unopenable chats. Preserve lifecycle ordering and
  concurrent create/discover identity, with RED/GREEN regressions.

### Task 2: Warning status, independent acceptance and activation

Owner primary; read-only reviewer validates Task1 before acceptance. Primary
may extend existing Python fixtures only if needed for end-to-end evidence.

- [x] Android displays fixed copy for the exact discovery warning code in the
  existing threadListStatus after accepting saved rows; ignores unknown or
  malformed warning codes. Unit and real VM fixture verify warning plus rows.
- [x] Verify actual native catalog/list without exposing user metadata or
  submitting prompts. Exercise fixture supervisor discovery/open/restart
  stable ID/history and retained mode/ownership safeguards.
- [x] Full Go race/vet and script regressions, independent source review.
- [x] Update bilingual agent support docs and PROJECT_STATE with actual checks.
- [x] Stamp/build tested source, install exact binary with backup, and as
  final operational action schedule one external 30-second service restart.
  Report Android reset-cursor/reconnect instructions and adoption gap.
