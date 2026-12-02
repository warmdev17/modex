# Hybrid Push & Background Notifications Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver reliable, metadata-only background notifications for Codex, Antigravity, and OpenCode both when SSH is connected (instant local Android notifications) and when SSH is disconnected / app killed / Android Doze (`modex-host` -> `modex-cloud` -> FCM HTTP v1 + native WSS fallback), with tap-to-open deep linking into the exact host and thread.

**Architecture:** Three clean layers sharing one normalized metadata-only event schema (`internal/relayproto/push.go`): (1) `modex-host` hooks `supervisor.Server.OnPublish` to asynchronously emit sanitized metadata events (with replay dedup and bounded queue) to `modex-cloud` using `relay.json`; (2) `modex-cloud` persists owner-scoped push devices, exposes `POST/DELETE /v1/account/push-devices`, `POST /v1/host/events`, and `GET /v1/client/notifications/ws`, and dispatches data-only high-priority pushes via a pure-Go stdlib FCM HTTP v1 sender plus live WSS fan-out; (3) Android `ModexNotifier` handles two channels (`modex_action_required` HIGH, `modex_turn_updates` DEFAULT), foreground active-thread suppression, cross-path SSH/Cloud dedup + resolved tombstones, lock-screen title redaction, tap-to-open deep links, conditional Gradle FCM wiring (CI stays green without `google-services.json`), and `CloudPushSocket` in-process fallback.

**Tech Stack:** Go stdlib + existing `github.com/coder/websocket`; Kotlin + Jetpack Compose + existing `RelayClient` `WsFrame`/`SSLSocket` + conditional `firebase-messaging` (`firebase-bom:33.12.0`, `com.google.gms.google-services:4.4.2`).

**Spec:** [`docs/superpowers/specs/2026-12-02-push-notifications-design.md`](../specs/2026-12-02-push-notifications-design.md)

## Global Constraints
1. Work in isolated worktree `/var/tmp/modex-push-notifications` (`feat/hybrid-push-notifications` from `main` `661ffd5`); preserve uncommitted local files in main checkout.
2. Add `.privates/` and `android/app/google-services.json` to `.gitignore`; never commit or print credentials/private keys.
3. Metadata-only push privacy: no prompts, assistant text, diffs, commands, paths, or raw error bodies in `modex-cloud`/FCM; `title` capped at `<= 80` runes with control chars stripped; event body capped at `4096` bytes.
4. Pure-Go FCM HTTP v1 client using stdlib only (no new third-party Go modules).
5. `com.google.gms.google-services` plugin applied ONLY when `file("google-services.json").exists()`; all Android unit tests, lint, and debug APK build MUST pass without `google-services.json`.
6. Run Go tests with `umask 022` and Gradle with `JAVA_HOME=/usr/lib/jvm/java-17-openjdk`.
7. Never reuse Android notification ID `1` (owned by `ConnectionService.kt`); use deterministic IDs `>= 1000`.

## Review Focus
1. Cross-path dedup + resolved tombstone blocking delayed push resurrection (`ModexNotifierTest`).
2. Host `client/attached` replay suppression in `cmd/modex-host/push_test.go`.
3. `POST /v1/host/events` `host_id` spoofing overwrite, control-char/80-rune sanitization, and oversize rejection (`internal/cloud/push_test.go`).
4. FCM unconfigured graceful mode + `UNREGISTERED` token pruning (`internal/cloud/fcm_test.go`, `push_test.go`).
5. Android build + `CloudPushManager` safety without `google-services.json` (`CloudPushManagerTest` + full Gradle verify).

---

### Task 1: Worktree Setup, `.gitignore`, Spec & Plan Docs, and `WORKPLAN.json` Expansion
- [x] Create `/var/tmp/modex-push-notifications` on `feat/hybrid-push-notifications`
- [ ] Add `.privates/` and `android/app/google-services.json` to `.gitignore`
- [ ] Save spec and plan docs, expand `WORKPLAN.json` `p3-cloud-push-and-runtimes / m1-push-notifications`, and commit docs + `.gitignore`

### Task 2: Shared Push Protocol (`internal/relayproto`) & `modex-cloud` Push Hub + Pure-Go FCM HTTP v1
- [ ] Create `internal/relayproto/push.go` (`PushEvent`, `PushDeviceRegistrationRequest/Response`, `SanitizePushTitle`, `ValidatePushEvent`)
- [ ] Extend `internal/cloud/store.go` (`PushDeviceRecord`, `UpsertPushDevice`, `DeletePushDevice`, `PushDevicesForOwner`, `RemoveFCMToken`)
- [ ] Implement `internal/cloud/fcm.go` + `internal/cloud/fcm_test.go` (pure-Go RS256 JWT + OAuth2 cache + HTTP v1 data-only sender + `ErrFCMUnregistered`)
- [ ] Implement `internal/cloud/push.go` + `internal/cloud/push_test.go` + wire routes in `server.go` and `--fcm-credentials-file` flag in `cmd/modex-cloud/main.go`
- [ ] Verify `umask 022 && go vet ./internal/relayproto/... ./internal/cloud/... ./cmd/modex-cloud/... && go test -race -count=1 ./internal/relayproto/... ./internal/cloud/... ./cmd/modex-cloud/...` passes and commit

### Task 3: `modex-host` Supervisor Publish Hook & Async Push Emitter
- [ ] Add `OnPublish func(raw json.RawMessage)` on `internal/supervisor/server.go` invoked outside `s.mu` in `internal/supervisor/cli.go` + locking-safe test
- [ ] Implement `cmd/modex-host/push.go` & `cmd/modex-host/push_test.go`, wire into `cmd/modex-host/supervisor.go`
- [ ] Verify `umask 022 && go vet ./... && go test -race -count=1 ./internal/supervisor/... ./cmd/modex-host/...` passes and commit

### Task 4: Android Notification Core (`ModexNotifier`), Preferences, Deep-Linking & Local SSH Alerts
- [ ] Implement `android/app/src/main/java/dev/modex/ModexNotifier.kt` + `ModexNotifierTest.kt`
- [ ] Wire foreground visibility, deep-links, `ModexApplication` state, `MainActivity.kt`, `ConnectionHome.kt`, and `ModexViewModel.kt` live SSH notifications
- [ ] Verify `ModexNotifierTest` & Android unit tests pass and commit

### Task 5: Android Hybrid Cloud Push (`CloudPushManager`, `CloudPushSocket`, Conditional FCM) & Settings UI
- [ ] Update `android/build.gradle.kts`, `android/app/build.gradle.kts` (conditional google-services), `AndroidManifest.xml`, and `RelayClient.kt`
- [ ] Implement `CloudPushManager.kt`, `ModexMessagingService.kt`, `CloudPushManagerTest.kt`, integrate triggers in `CloudAccountManager.kt`/`ConnectionManager.kt` and Settings card in `ConnectionHome.kt`
- [ ] Verify `:app:testDebugUnitTest :app:testReleaseUnitTest :app:lintDebug :app:lintRelease :app:assembleDebug` passes WITHOUT `google-services.json` and commit

### Task 6: Full Suite Verification, Independent Code Review, and Live FCM Release Gate
- [ ] Run full Go `-race` suite, Python supervisor suite, and Android CI-parity checks
- [ ] Dispatch independent `reviewer` (`Model: "pro"`) on `git diff main...HEAD` and resolve any valid findings
- [ ] Update `WORKPLAN.json` & `PROJECT_STATE.md`
- [ ] Check `.privates/google-services.json` and hand back via `enter_plan_mode` for Live FCM release / VPS deploy coordination
