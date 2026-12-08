# Vibe Code Studio Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver end-to-end Vibe Code Studio — host loopback preview registry & dev-server auto-discovery, SSH/Cloud-Relay local port forwarding tunnel, hardened Android live WebView preview pane, and circle-to-annotate + voice structured `InputPart` feedback loop across all runtimes.

**Architecture:** The Go host extends `internal/preview` with bounded target registration, Linux `/proc` same-UID loopback listener discovery, and loopback reachability probes, exposed over 3 allowlisted wire RPCs (`preview/list`, `preview/register`, `preview/unregister`) and advertised via `"preview_tunnel"`. Android reuses the active authenticated JSch `Session` (working over both Direct SSH and Cloud Relay) via `setPortForwardingL("127.0.0.1", 0, remoteHost, remotePort)`, renders the app inside a strictly sandboxed `WebView` hosted in `WorkspacePane.PREVIEW`, and composites freehand annotations into an SFTP-uploaded image sent via structured `parts` (`annotation` + optional `voice_note`).

**Tech Stack:** Go 1.24 (`internal/preview`, `internal/runtime`, `internal/bridge`, `cmd/modex-host`), Kotlin + Jetpack Compose + Material 3 + JSch `0.2.24` + Android `WebView` + `RecognizerIntent` (`android/app`).

**Spec:** `docs/superpowers/specs/2026-12-08-vibecode-studio-design.md`

## Global Constraints
- Strictly loopback-only targets (`127.0.0.1`, `localhost`, `::1`, `http`, ports `1..65535`); zero SSRF, zero `0.0.0.0` local bind on Android, zero public ports.
- `AndroidManifest.xml` keeps cleartext disabled globally via `network_security_config.xml` permitting cleartext strictly for `127.0.0.1` and `localhost`.
- Zero `WebView.addJavascriptInterface`, `allowFileAccess = false`, `allowContentAccess = false`, top-level navigation locked to active loopback tunnel origin.
- `DESIGN.md` normative rules: `LocalModexPalette.current`, `0dp` elevation + `0.5dp` hairline borders, `52–56dp` compact bars, `>= 48dp` touch targets, flat press feedback, zero mystery icons.
- Maintain full backward compatibility with older APKs/hosts, reflection-based `androidTest` suites, `GOOS=windows go build ./...`, and `umask 022 && go test -race -count=1 ./...`.

## Review Focus
1. **IPv6-only Linux dev servers (`[::1]`):** Vite/Next on Linux frequently bind `::1` only; `preview/list` and `preview/register` must probe both `127.0.0.1` and `::1` and return the reachable loopback host so Android forwards to the right address.
2. **Internal supervisor/agent port exposure:** Host discovery and `preview/register` must never expose `modex-host`'s own supervisor TCP listener port or internal daemon processes (`opencode`, `modex-host`, `modex-relay`, `sshd`, DBs).
3. **WebView origin escape & `file://` leak:** Redirects or links to external origins, `file://`, `content://`, `intent://`, or `javascript:` must be blocked cleanly without leaving the sandbox or leaking local app storage.
4. **Coordinate skew in Circle-to-Annotate:** Drawing on a letterboxed `ContentScale.Fit` screenshot must map pointer coordinates into the image's exact displayed rect before computing `NormalizedRect` (`x,y,w,h` clamped to `[0,1]`) and compositing strokes onto the bitmap.
5. **Tunnel & WebView lifecycle leaks on disconnect/switch/rotate:** Closing preview, switching host/session, or disconnecting must tear down the JSch local port forward (`delPortForwardingL`) and destroy the `WebView` without Main-thread network calls or dangling sockets.

---

### Task 1: Host `internal/preview` Discovery, Probing, Bounds & `InputPart.URL`

**Files:**
- Modify: `internal/preview/preview.go`
- Create: `internal/preview/discover_linux.go`, `internal/preview/discover_other.go`
- Modify: `internal/preview/preview_test.go`
- Modify: `internal/runtime/input.go`, `internal/runtime/input_test.go`

**Interfaces:**
- Produces:
  - `preview.Target` (extended with `Host`, `Port`, `Source`, `Listening`, `WorkspaceMatch`, `Process`)
  - `preview.ParseLoopbackTarget(rawURL string, port int) (host string, portNum int, normalizedURL string, err error)`
  - `preview.ProbeLoopback(ctx context.Context, host string, port int) (reachableHost string, listening bool)`
  - `preview.DiscoverLoopback(ctx context.Context, workspace string, excludePorts map[int]bool) []Target`
  - `preview.MemoryRegistry` with `MaxTargets = 32`, deduplication by `(Workspace, URL)`, and `ResolveByURL`
  - `runtime.InputPart.URL` validated & lowered in `LowerPartsToLegacy`

- [ ] **Step 1:** Write failing unit tests in `internal/preview/preview_test.go` (loopback parsing, IPv4/IPv6 probing against real `net.Listen`, excluded port filtering, registry cap/dedup, Linux `/proc/net/tcp` + `/proc/net/tcp6` parser + workspace matching) and `internal/runtime/input_test.go` (`annotation.url` valid + control-char/length rejection).
- [ ] **Step 2:** Run `umask 022 && go test ./internal/preview/... ./internal/runtime/...` and verify RED.
- [ ] **Step 3:** Implement `internal/preview/{preview.go,discover_linux.go,discover_other.go}` and `internal/runtime/input.go`.
- [ ] **Step 4:** Run `umask 022 && go test -race -count=1 ./internal/preview/... ./internal/runtime/... && GOOS=windows go build ./internal/preview/...` and verify GREEN.
- [ ] **Step 5:** Commit `feat(preview): add host loopback discovery, reachability probe, and annotation URL metadata`.

---

### Task 2: Host Wire Allowlist, `preview/*` RPC Handlers & `"preview_tunnel"` Capability

**Files:**
- Modify: `internal/bridge/protocol.go`, `internal/bridge/protocol_test.go` (or existing bridge tests)
- Create: `cmd/modex-host/preview.go`, `cmd/modex-host/preview_test.go`
- Modify: `cmd/modex-host/agent_chat.go`, `cmd/modex-host/supervisor.go`, `cmd/modex-host/runtime_catalog.go`, `cmd/modex-host/supervisor_test.go`
- Modify: `scripts/test_shared_agent_supervisor.py` (add end-to-end supervisor `preview/list`, `preview/register`, `preview/unregister`, and structured `parts` annotation smoke!)

**Interfaces:**
- Consumes: `internal/preview`
- Produces:
  - Wire methods `preview/list`, `preview/register`, `preview/unregister` allowlisted in `bridge.DecodeCommand`
  - `"preview_tunnel"` capability in `readyCapabilities("codex")`
  - `MODEX_SUPERVISOR_PORT` env passed from `superviseHost` to child `--serve` so `preview/*` excludes the supervisor listener port

- [ ] **Step 1:** Write failing tests in `cmd/modex-host/preview_test.go` (wire decode, `preview/list` with live local test HTTP server, `preview/register` & `preview/unregister`, non-loopback/SSRF rejection, supervisor port exclusion, unknown param rejection, full `bridge.ServeCommands` wire round-trip) and update `cmd/modex-host/supervisor_test.go`.
- [ ] **Step 2:** Run `umask 022 && go test ./internal/bridge/... ./cmd/modex-host/...` and verify RED.
- [ ] **Step 3:** Implement `internal/bridge/protocol.go`, `cmd/modex-host/preview.go`, `cmd/modex-host/agent_chat.go`, `cmd/modex-host/supervisor.go`, and `cmd/modex-host/runtime_catalog.go`.
- [ ] **Step 4:** Run `umask 022 && go vet ./... && GOOS=windows go build ./... && go test -race -count=1 ./...` and verify GREEN.
- [ ] **Step 5:** Add black-box supervisor preview smoke assertions to `scripts/test_shared_agent_supervisor.py` and run against built binary.
- [ ] **Step 6:** Commit `feat(host): wire preview/list, preview/register, preview/unregister RPCs and preview_tunnel capability`.

---

### Task 3: Android Preview Data Model, Protocol Plumbing & SSH Local Port-Forwarding Tunnel

**Files:**
- Create: `android/app/src/main/res/xml/network_security_config.xml`
- Modify: `android/app/src/main/AndroidManifest.xml`
- Create: `android/app/src/main/java/dev/modex/PreviewStudioModel.kt`
- Modify: `android/app/src/main/java/dev/modex/Protocol.kt`, `android/app/src/main/java/dev/modex/FrameRouter.kt`, `android/app/src/main/java/dev/modex/SshTransport.kt`, `android/app/src/main/java/dev/modex/ModexViewModel.kt`, `android/app/src/main/java/dev/modex/ChatIcons.kt`
- Create: `android/app/src/test/java/dev/modex/PreviewStudioTest.kt`

**Interfaces:**
- Produces:
  - `PreviewTarget`, `PreviewViewportPreset` (`MOBILE`, `DESKTOP`), `PreviewConsoleError`, `PreviewAnnotationStroke`, `NormalizedBounds`, `PreviewStudioState`
  - Pure testable functions: `readPreviewTargets`, `parsePreviewPortInput`, `isAllowedPreviewNavigation`, `computeAnnotationBounds`, `buildPreviewAnnotationParts`, `formatLocalPreviewDisplayText`, `explainPreviewError`
  - `SshTransport.openPreviewTunnel(remoteHost, remotePort): PreviewTunnelHandle` and `closePreviewTunnel()`
  - `ModexViewModel` methods: `refreshPreviewTargets()`, `openPreviewTarget(target)`, `registerPreviewPort(port, label)`, `unregisterPreviewTarget(id)`, `closePreviewTunnel()`, `sendPreviewAnnotation(bitmap, strokes, viewport, pageUrl, comment, voiceTranscript, consoleErrors)`

- [ ] **Step 1:** Write failing unit tests in `android/app/src/test/java/dev/modex/PreviewStudioTest.kt` covering JSON parsing, loopback URL/port validation, WebView navigation allowlist (blocking external domains, `file://`, `content://`, `intent://`, wrong port), normalized bounding box math over letterboxed rects, structured `parts` JSON payload generation, and `BackendCapabilities.supports("preview/*")`.
- [ ] **Step 2:** Run Gradle unit tests (`testDebugUnitTest`) and verify RED.
- [ ] **Step 3:** Implement `network_security_config.xml`, `AndroidManifest.xml`, `PreviewStudioModel.kt`, `Protocol.kt`, `FrameRouter.kt`, `SshTransport.kt`, `ModexViewModel.kt`, and `ChatIcons.kt` (`ChatIcon.Preview`, `ChatIcon.Undo`, `ChatIcon.Annotate`).
- [ ] **Step 4:** Run Debug & Release Android unit tests and verify GREEN.
- [ ] **Step 5:** Commit `feat(android): add SSH loopback preview tunnel, model, and structured InputPart wiring`.

---

### Task 4: Android Vibe Code Studio UI (`PreviewStudioPane`, `PreviewTargetSheet`, `PreviewAnnotationOverlay`) & `WorkspaceShell` Integration

**Files:**
- Create: `android/app/src/main/java/dev/modex/PreviewStudio.kt`
- Modify: `android/app/src/main/java/dev/modex/WorkspaceShell.kt`, `android/app/src/main/java/dev/modex/ChatWorkspace.kt`, `android/app/src/main/java/dev/modex/ModexSheets.kt`, `android/app/src/main/java/dev/modex/MainActivity.kt`
- Create: `android/app/src/androidTest/java/dev/modex/PreviewStudioSmoke.kt`
- Modify: `android/app/src/androidTest/java/dev/modex/TransportSmoke.kt`

**Interfaces:**
- Consumes: `PreviewStudioModel.kt`, `ModexViewModel` preview methods, `ModexBottomSheet`, `SheetGroupCard`, `SheetActionRow`, `ModexTextField`, `ModexButtons`
- Produces:
  - `WorkspacePane.PREVIEW` inside `WorkspaceShell`
  - `Preview` entry row in `SessionConfigSheet` + compact active `PreviewActiveBar` in `ChatPane`
  - `PreviewStudioPane` (hardened WebView + URL/viewport/console/refresh bar + `Annotate` CTA)
  - `PreviewTargetSheet` (detected & registered servers + manual port registration)
  - `PreviewAnnotationOverlay` (captured frame + freehand Mocha stroke canvas + undo/clear/color + voice dictation + console-error toggle + `Send to agent`)
  - Instrumentation smoke `preview-studio` testing entry -> target list -> live local HTTP preview -> annotate stroke -> feedback send -> return to chat + screenshot capture!

- [ ] **Step 1:** Implement `PreviewStudio.kt` and wire into `WorkspaceShell.kt`, `ChatWorkspace.kt`, `ModexSheets.kt`, and `MainActivity.kt` (preserving every existing signature & reflection contract!).
- [ ] **Step 2:** Write `PreviewStudioSmoke.kt` and register `"preview-studio"` in `TransportSmoke.kt`.
- [ ] **Step 3:** Run `:app:testDebugUnitTest`, `:app:testReleaseUnitTest`, `:app:lintDebug`, `:app:lintRelease` and verify 0 errors.
- [ ] **Step 4:** Run headless `Pixel_4_XL` emulator smokes (including `preview-studio` + existing release smokes) and visually inspect captured screenshots via `read_file` to verify `DESIGN.md` contrast, alignment, touch targets, and zero clipping!
- [ ] **Step 5:** Commit `feat(android): implement Vibe Code Studio preview pane, annotation canvas, and voice feedback UI`.

---

### Task 5: 2-Pass Independent `pro` Review, Docs Sync, PR Merge, Branch Cleanup & Paired `v0.1.0-dev.71` Delivery

**Files:**
- Modify: `README.md`, `README.vi.md`, `docs/status.md`, `docs/agents.md`, `docs/roadmap.md`, `docs/architecture.md`, `docs/vi/status.md`, `docs/vi/agents.md`, `docs/vi/roadmap.md`, `docs/vi/architecture.md`
- Update (in main checkout, uncommitted): `PROJECT_STATE.md`, `WORKPLAN.json`

- [ ] **Step 1:** Dispatch independent `pro` reviewers (Go host/security + Android UI/security/WebView) on the full branch diff; fix all Critical/Important/Minor findings with regression tests; achieve Round 2 **APPROVED**.
- [ ] **Step 2:** Sync EN/VI docs to `v0.1.0-dev.71` and verify 0 broken relative markdown links.
- [ ] **Step 3:** Re-run full verification (Go `-race`/vet/Windows build, Python tests, isolated supervisor smoke, Android Debug+Release unit tests & lint).
- [ ] **Step 4:** Push `feat/vibecode-studio`, open PR, merge via `gh pr merge --merge --delete-branch`, remove `.modex/worktrees/vibecode-studio`, delete local `feat/vibecode-studio`, fast-forward `main`.
- [ ] **Step 5:** Build clean detached-worktree paired release `v0.1.0-dev.71` (`versionCode=114`):
  - Verify signed FCM APK (`check_release_code.py`, `verify_release_apk.py`, `aapt2` `modex-cloud-fcm`, stage under `.modex/previews/modex-0.1.0-dev.71.apk`, test `113 -> 114` encrypted in-place upgrade + FCM cold launch + release UI smokes on `Pixel_4_XL`).
  - Create annotated tag `v0.1.0-dev.71` and GitHub Pre-release with APK + SHA-256 checksums + `android-version-code.txt`.
  - Build `modex-host` & `modex` (`0.1.0-dev.71 (<sha>)`), test in isolated supervisor, atomically install into `~/.local/bin/{modex-host,modex}`.
  - Update `PROJECT_STATE.md` and `WORKPLAN.json`.
  - Verify `systemctl --user list-timers`, arm ONE 30-second delayed external restart of `dev.modex.host.service` as the final operational step, and send final report immediately.
