# OpenCode External Session Discovery & Two-Way Sync (Hướng A — Dual-Source)

**Date:** 2026-12-03
**Status:** Accepted (bradar selected Hướng A)
**Module:** `p2-opencode-parity / m5-opencode-external-sync`

## Goal

Discover and two-way sync external CLI/desktop OpenCode 2.4+ sessions running under the user's background service (`opencode serve --service`) inside Modex, while keeping existing Modex-created OpenCode sessions untouched on Modex's isolated `opencode serve` database and maintaining strict local-secret boundaries.

## Architecture (Dual-Source Routing)

Modex preserves two cleanly separated OpenCode sources under one unified `oc:<uuid>` conversation identity space:

1. **Managed source (`source: ""`, omitted in JSON):**
   - Existing and newly created Modex OpenCode sessions continue running on Modex's isolated `StartPersistentProcess` (`opencode serve --port 0` with private `OPENCODE_DB`).
   - Backward-compatible with existing `opencode-threads.json` files without migration.
2. **External source (`source: "external"`):**
   - Discovered from the user's OpenCode background service descriptor (`$XDG_STATE_HOME/opencode/service.json`, falling back to `$HOME/.local/state/opencode/service.json`).
   - Adopted once per `(source="external", canonicalWorkspace, nativeSessionID)` into `opencode-threads.json` with an opaque `oc:<uuid>` ID.
   - Routed to a dedicated per-source external workspace pool (`externalWorkspaces`) backed by an authenticated loopback HTTP client targeting the external service URL.
   - Supports full two-way operations: `threads/read`, `threads/resume`, `threads/status`, `threads/mode`, `threads/commands`, `turn/start`, `turn/steer`, `turn/interrupt`, `decision/respond`, `threads/rename`, `threads/archive`, `threads/unarchive`, `threads/delete`, `threads/fork` (retaining `source: "external"`), `oc-sub:` read-only subagent monitoring, SSE streaming/wakeup, and local `cli/native` handoff.

## Security Boundaries

- **Private file validation:** `service.json` is inspected with `os.Lstat` + `validatePrivateFile` (`0600`, non-symlink, regular file, same UID on Unix) and read with a `64 KiB` limit.
- **Loopback-only transport:** The parsed `url` must use `http` scheme, loopback host (`127.0.0.1`, `localhost`, or `::1`), valid port `1..65535`, and no userinfo/path/query/fragment.
- **Compatibility check:** External service version must pass `compatibleVersion` (`2.4+` in the `2.x` series), verified via `GET /api/info`.
- **Zero secret leakage:** `service.json` passwords, loopback URLs, raw `ses_*` IDs, and internal error details are never sent to Android, included in `discovery_warning`, or written to logs/journals. Only the authenticated local CLI (`cli/native`) receives loopback handoff credentials, matching managed sessions.
- **Rotation handling:** The router tracks a SHA-256 fingerprint of `(id, baseURL, password)`. If `opencode serve --service` restarts with a new port/password, old external SSE streams are canceled cleanly and replaced with clients bound to the new service credentials.

## Discovery & Graceful Fallback

- Triggered on explicit `threads/list(agent="opencode", cursor="", archived=false)` (and optional startup warmup `WarmDiscovery()`), matching Antigravity's `PrepareThreadDiscovery()` + 60s TTL cache pattern in `cmd/modex-host/agent_chat.go`.
- Calls `GET /api/session?limit=100[&directory=<ws>][&cursor=<next>]` with bounded pagination (`maxPages = 20`, `maxCandidates = 2000`) and SHA-256 cursor cycle detection.
- Filters out child subagent sessions (`parentID != ""`), invalid IDs, and inaccessible/non-directory workspaces; canonicalizes directories via `canonicalWorkspace`.
- Preserves user-assigned titles, archived state, and project metadata on already-adopted sessions; fills empty names if a discovered title becomes available.
- **Unavailable semantics:**
  - If `service.json` does not exist and no `source: "external"` chats exist in the registry, discovery succeeds silently (no false warning for managed-only users).
  - If `service.json` exists (or saved external chats exist) and the file is invalid or the service is unreachable/incompatible, saved managed and external sessions remain listed and `threads/list` returns `discovery_warning: "opencode_unavailable"`.
  - Android `threadDiscoveryWarning()` maps `"opencode_unavailable"` to a bounded safe notice without exposing raw errors.
