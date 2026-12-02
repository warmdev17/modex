# Modex Hybrid Push & Background Notifications Design

## Intent & Why
Users run long agent turns across Codex, Antigravity, and OpenCode and step away from the phone or switch apps. Previously `dev.modex` only posted a static `IMPORTANCE_LOW` `"Modex connections"` foreground notification and never notified when an agent required approval/answers (`decision/required`) or finished/failed (`turn/completed`, terminal `error`). Users need reliable notifications both **when SSH is connected** (backgrounded, screen off, or viewing another chat) and **when SSH is disconnected** (network drop, app killed, or Android Doze).

## Goals, Non-Goals & Anti-Goals
- **Goals:**
  1. Agent-neutral notifications for Codex, Antigravity, and OpenCode (`decision/required`, `decision/resolved`, `turn/completed`, non-retrying terminal `error`).
  2. Two Android notification channels: `modex_action_required` (`IMPORTANCE_HIGH`) for approvals/forms (auto-cancelled on `decision/resolved`) and `modex_turn_updates` (`IMPORTANCE_DEFAULT`) for turn finished/failed (suppressed when viewing that exact host and thread in foreground).
  3. Tap-to-open deep linking: opens the exact saved host profile and thread (auto-connecting SSH if disconnected).
  4. Cross-path deduplication so an event arriving via both SSH and Cloud Push never alerts twice, and resolved tombstones prevent delayed pushes from resurrecting cancelled notifications.
  5. Metadata-only push privacy: never send prompts, assistant prose, diffs, shell commands, paths, or raw error bodies through `modex-cloud` or FCM; provide an Android Settings toggle to hide chat titles on the lock screen.
  6. Zero CI breakage: Android builds, unit tests, and `:app:lintRelease` pass cleanly both WITH and WITHOUT `android/app/google-services.json`.
  7. Pure-Go FCM HTTP v1 sender in `modex-cloud` using stdlib RSA/SHA256 JWT + OAuth2 (zero new third-party Go modules).
- **Non-Goals:**
  - Inline Approve/Decline buttons in the Android notification shade (approvals stay E2E over pinned SSH inside the app).
  - Notifications for subagent child threads (`agy-sub:*`) or streaming deltas.
  - Desktop/CLI notifications or iOS APNs.
  - Disconnected Cloud Push for Direct-SSH-only hosts with no `relay.json` / Cloud Relay registration (they still get full local notifications while SSH is connected).
- **Anti-Goals:**
  - Never block `supervisor.Server.Publish()` if `modex-cloud` is slow or unreachable.
  - Never leak secrets, commands, or chat text into push payloads, or commit `.privates/`, `google-services.json`, or `fcm-service-account.json` to Git.
  - Never break existing encrypted `SavedHost` credentials or Direct SSH connections.

## Approaches Considered
1. **Selected — Approach 1 (Hybrid Local SSH + `modex-cloud` Push Hub + FCM HTTP v1 + Native WSS Fallback):**
   - With SSH connected, Android fires instant local notifications directly over the SSH stream.
   - When disconnected/Doze/app-killed, `modex-host` asynchronously posts metadata-only events to `modex-cloud`, which dispatches data-only `priority: HIGH` FCM HTTP v1 messages (falling back to `/v1/client/notifications/ws` when Firebase is not present). No companion distributor app is required on the phone.
2. **Rejected — Approach 2 (UnifiedPush / `ntfy`):**
   - Avoids Google entirely, but forces the user to install and keep a separate distributor app (e.g., `ntfy`) running in the background on Android.
3. **Rejected — Approach 3 (Pure `modex-cloud` WSS + WorkManager without FCM):**
   - Needs zero external configuration, but on Android 15/16 (`targetSdk = 36`), `dataSync` foreground services are capped at 6h/day and Doze throttles background sockets and defers WorkManager by 15+ minutes when the app is swiped away.

## Engineering Decisions Settled After Code Review
1. **Unconditional Host Emission + Replay Deduplication:** `modex-host` emits from `supervisor.Server.OnPublish` regardless of `s.attached` so events during a silent socket drop / 30s lease window are never missed. To prevent replay floods when SSH reconnects (`client/attached`), the emitter tracks active `emittedDecisions` and suppresses duplicates until resolved/reset; Android deduplicates across SSH and Cloud Push.
2. **Both Signed-in Cloud Accounts and Manual Relay/Auto Profiles Supported:** `CloudPushManager` collects deduplicated push endpoints from both `CloudAccountManager.session` and manual `ConnectionMode.RELAY`/`AUTO` host profiles (preserving `relayTlsPin` via `RelayClient` HTTP/WSS TLS pinning).
3. **`CloudPushSocket` Fallback Lifecycle:** `ConnectionService` remains SSH-only (`disconnectAll` / `stopConnectionServiceIfIdle`). When FCM is inactive, `CloudPushSocket` runs in-process (connecting while Modex is active/SSH-connected and catching up via `?since=<last_event_id>` on resume). When FCM is configured, FCM handles background/Doze wakeups directly.

## Architecture & Contracts

### 1. Normalized Metadata-Only Event Schema (`internal/relayproto/push.go`)
```json
{
  "event_id": "<host_id>:<instance>:<seq>",
  "host_id": "h_...",
  "host_name": "arch",
  "thread_id": "agy:... | oc:... | <codex-uuid>",
  "agent": "codex | antigravity | opencode",
  "kind": "decision_required | decision_resolved | turn_completed | turn_failed",
  "decision_id": "optional",
  "decision_kind": "approval | question",
  "turn_id": "optional",
  "title": "sanitized <= 80 runes short session title (optional)",
  "timestamp_ms": 1796141790000
}
```
- Canonical Android dedup keys using `hostKey = relayHostId.ifBlank { profileId }`:
  - `decision_required` / `decision_resolved`: `dec:<hostKey>:<threadId>:<decisionId>`
  - `turn_completed` / `turn_failed`: `turn:<hostKey>:<threadId>:<turnId>` (falling back to 5s bucket `timestampMs / 5000` if `turnId` is blank)

### 2. `modex-host` Push Emitter (`internal/supervisor`, `cmd/modex-host/push.go`)
- Hooks `supervisor.Server.OnPublish` outside `s.mu` after `Journal.Append`.
- Auto-discovers `filepath.Join(stateDir, "relay.json")` (reloading on mtime change); silent no-op if absent.
- Passively caches thread titles (cap 512) from journaled `threads/list`, `threads/read`, `thread/started`, `thread/name/updated`, and `thread/updated` frames.
- Emits for `decision/required`, `decision/resolved`, `turn/completed` (ignoring `status == "interrupted"` and `agy-sub:` child threads), and terminal non-retrying `error` (`willRetry != true`).
- Bounded async queue (`cap = 64`, preserves decision events ahead of turn updates on overflow) posting to `POST <control_url>/v1/host/events` with `Authorization: Bearer <host_token>`, `tls_pin` support, 5s timeout, 1 retry.

### 3. `modex-cloud` Push Hub (`internal/cloud`, `cmd/modex-cloud`)
- Persists `PushDevices []PushDeviceRecord` in `storeState` (`state.json`), capped at 16 per owner.
- Endpoints:
  - `POST /v1/account/push-devices` (`ScopeClient`): upserts `device_id`, `platform`, `label`, optional `fcm_token`; returns `{"device_id", "fcm_enabled", "ws_url"}`.
  - `DELETE /v1/account/push-devices/{device_id}` (`ScopeClient`, owner-scoped).
  - `POST /v1/host/events` (`ScopeHost`): caps body at `4096` bytes, validates schema, overwrites `host_id` from verified token, fills `host_name` if missing, rate-limits per host, appends to per-owner ring buffer (100 events, 24h TTL), fans out to WSS subscribers and FCM HTTP v1.
  - `GET /v1/client/notifications/ws?since=<event_id>` (`ScopeClient`): text-frame JSON stream with Ping/Pong keepalive and bounded `?since=` catch-up.
- Pure-Go FCM HTTP v1 sender (`--fcm-credentials-file` / `MODEX_CLOUD_FCM_CREDENTIALS_FILE`): parses Service Account JSON, mints RS256 JWT via stdlib, caches OAuth2 token, sends data-only `android.priority=HIGH` (`ttl=86400s` decisions / `3600s` turns), prunes `UNREGISTERED`/`NOT_FOUND` tokens from `Store`.

### 4. Android Client (`dev.modex`)
- `ModexNotifier.kt`: channels `modex_action_required` (`IMPORTANCE_HIGH`) & `modex_turn_updates` (`IMPORTANCE_DEFAULT`), foreground visibility `(activityResumed, foregroundHostId, foregroundThreadId)`, `NotificationDeduplicator` + resolved tombstones, lock-screen `VISIBILITY_PRIVATE`, notification IDs `>= 1000` (never reusing ID `1`), `PendingIntent` deep-link to `MainActivity` (`singleTop`).
- `CloudPushManager.kt` + `ModexMessagingService.kt` + `RelayClient.kt`: conditional `com.google.gms.google-services` Gradle plugin, safe `FirebaseApp.getApps(context).isNotEmpty()` guard, endpoint collection across `CloudAccountManager` + manual Relay/Auto `ConnectionManager` profiles, TLS-pinned HTTP & WSS fallback, compact Settings controls in `ConnectionHome.kt`.
