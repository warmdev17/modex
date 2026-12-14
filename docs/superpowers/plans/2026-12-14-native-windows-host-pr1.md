# Native Windows Host Core (PR 1) Implementation Plan

> **For agentic workers:** Use executing-plans / test-driven development task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Deliver core native Windows 10/11 (`amd64`/`arm64`) support for `modex-host`, Task Scheduler user service (`--service-watch` + zero-downtime reload), Cloud Relay / Windows OpenSSH interop, Android Windows SSH/SFTP interop, and real `windows-2022` CI verification on branch `feat/native-windows-host-core`.

**Architecture:** Use `golang.org/x/sys/windows` Win32 APIs (`CGO_ENABLED=0`, zero new Go dependencies) for NTFS `SE_DACL_PROTECTED` ACLs, handle-verified non-reparse opens, `LockFileEx`, and Windows Job Objects (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), combined with Task Scheduler v1.2 XML (`\ModexHost`), dual-shell OpenSSH (`cmd.exe`/PowerShell) commands, `/C:/...` SFTP normalization, and `HostPlatform` selection on Android.

**Tech Stack:** Go 1.23 (`golang.org/x/sys/windows v0.33.0`), Kotlin / Jetpack Compose / JSch / JUnit4, GitHub Actions `windows-2022`.

**Spec:** [2026-12-14-native-windows-host-design.md](../specs/2026-12-14-native-windows-host-design.md)

## Global Constraints

- Target Windows 10 1803+ (build 17063+), Windows 11, and Windows Server 2022 (`amd64`, `arm64`), `CGO_ENABLED=0`, zero new Go dependencies beyond promoting existing `golang.org/x/sys v0.33.0`.
- Never invoke or parse `icacls.exe`, `netstat.exe`, or `powershell.exe` for ACL validation or port discovery.
- Reject UNC paths (`\\server\share`) and control characters (`< 32`, `127`) across supervisor state, Task Scheduler XML, Cloud Relay metadata, and Android host/SFTP inputs.
- Modex-created private dirs/files must write `Owner = tokenUserSID`, `SE_DACL_PROTECTED`, and strictly `[tokenUserSID, NT AUTHORITY\SYSTEM]`; validation checks open handles (`GetFileInformationByHandleEx` + `GetSecurityInfo`) and reject `Everyone`, `BUILTIN\Users`, `Authenticated Users`, unexpected owners, and reparse points (allowing `IO_REPARSE_TAG_AF_UNIX = 0xA0000023` solely inside `ValidateUnixSocket`).
- Preserve byte-identical behavior for existing POSIX Linux/macOS hosts and existing Android POSIX profiles; wrap local Linux Go test/build runs in `(umask 022 && ...)`; sign all commits with `git commit -s`.

## Review Focus

- Elevated GitHub Actions `windows-2022` (`runneradmin`) token ownership: `t.TempDir()` creates dirs owned by `BUILTIN\Administrators` (`TokenOwner`) with inherited ACLs; callers creating private dirs (`EnsurePrivateDir`) must stamp `[tokenUserSID, SYSTEM]` + `SE_DACL_PROTECTED` while handle validation accepts `tokenUserSID` or `tokenOwnerSID` without permitting `Users`/`Everyone`.
- Running `modex-host.exe` lock under Windows: `resolveReloadExecutable` must capture the pre-rename target path at startup, `.old.<timestamp>` swaps avoid image-lock collisions across repeated reloads, and `--service-watch` keeps Task Scheduler `RestartOnFailure` alive across reload exit code `75`.
- Windows OpenSSH `BUILTIN\Administrators` trap: `--login` detects `Match Group administrators` in `%ProgramData%\ssh\sshd_config`, attempts sync on `administrators_authorized_keys`, and surfaces an actionable non-fatal warning when non-elevated.
- Windows OpenSSH dual-shell (`cmd.exe` vs PowerShell) + `/C:/...` SFTP prefix leak: blank State omits `--state-dir`, spaced binary retries once pre-`ready` with `& "..."`, and Android translates `C:\...` <-> `/C:/...` cleanly at the SFTP boundary while tolerating `SSH_FX_OP_UNSUPPORTED` chmod only on Windows hosts.
- Cross-OS CI parity: fix `internal/opencode/turn_contract_test.go` cross-compile issue and tag/skip Unix-only `/bin/sh` / `syscall.Kill` test fixtures cleanly while keeping real Windows security/service/reload/bridge tests running on `windows-2022`.

---

### Task 1: Windows NTFS Private State & `LockFileEx` (`internal/hoststate` + callers)

**Files:**
- Modify: `go.mod`
- Create: `internal/hoststate/path.go`, `internal/hoststate/path_test.go`
- Modify: `internal/hoststate/private_unix.go`, `internal/hoststate/private_windows.go`, `internal/hoststate/lock_windows.go`
- Create: `internal/hoststate/private_windows_test.go`
- Modify: `cmd/modex-host/supervisor_windows.go`, `cmd/modex-host/supervisor.go`, `cmd/modex-host/supervisor_state.go`, `cmd/modex-host/shared_bridge.go`
- Modify: `internal/accounts/private_windows.go`, `internal/projects/private_windows.go`, `internal/checkpoint/git_store.go`, `internal/claude/open_windows.go`, `internal/opencode/private_windows.go`, `internal/relayclient/config.go`, `internal/relayclient/client_test.go`

**Interfaces:**
- Produces in `internal/hoststate`:
  - `IsSafeWindowsAbs(path string) bool`
  - `EnsurePrivateDir(dir string) error`
  - `EnsurePrivateFile(path string) error`
  - `WritePrivateFileAtomic(path string, data []byte) error`
  - `WritePrivateFileIfAbsent(path string, data []byte) error`
  - `Validate(path string, directory bool) error`
  - `ValidatePrivateDir(dir, label string) error`
  - `OpenPrivateFile(path, label string) (*os.File, error)`
  - `ValidateExternalPrivateDir(dir, label string) error`
  - `OpenExternalPrivateFile(path, label string) (*os.File, error)`
  - `OpenRegularNoFollow(path string) (*os.File, error)`
  - `ValidateUnixSocket(path string) error`
  - `Acquire(dir string) (func(), error)`

- [ ] **Step 1:** Promote `golang.org/x/sys` in `go.mod` and inspect Win32 symbols via `GOOS=windows go doc`.
- [ ] **Step 2:** Write `internal/hoststate/path.go` + `path_test.go` for `IsSafeWindowsAbs` (TDD: verify drive paths accepted, relative/UNC/control chars rejected).
- [ ] **Step 3:** Add portable helper functions to `internal/hoststate/private_unix.go`.
- [ ] **Step 4:** Implement `internal/hoststate/private_windows.go` and `internal/hoststate/lock_windows.go` using `golang.org/x/sys/windows` Win32 ACL, reparse-point, and `LockFileEx` calls.
- [ ] **Step 5:** Add comprehensive `internal/hoststate/private_windows_test.go` covering strict DACL creation, `Everyone`/`Users` rejection, symlink/junction rejection, `LockFileEx` contention/release, legacy `endpoint.json` refusal, `OpenRegularNoFollow`, external ACLs, and `ValidateUnixSocket` with `IO_REPARSE_TAG_AF_UNIX`.
- [ ] **Step 6:** Wire `hoststate` private helpers across `cmd/modex-host` and `internal/{accounts,projects,checkpoint,claude,opencode,relayclient}` + update `internal/relayclient/client_test.go` to test permissive ACL rejection on Windows too.
- [ ] **Step 7:** Verify tests & Windows cross-build, then commit with `-s`.

---

### Task 2: Task Scheduler Service (`internal/service`) + `--service-watch` & Host Reload (`cmd/modex-host`)

**Files:**
- Modify: `internal/service/config.go`, `internal/service/service.go`, `internal/service/config_test.go`
- Create: `internal/service/service_windows_test.go`
- Modify: `cmd/modex-host/main.go`, `cmd/modex-host/exec_unix.go`, `cmd/modex-host/exec_windows.go`, `cmd/modex-host/supervisor.go`
- Create: `cmd/modex-host/service_watch_unix.go`, `cmd/modex-host/service_watch_windows.go`, `cmd/modex-host/reload_windows_test.go`

**Interfaces:**
- Produces:
  - `service.WindowsTaskName = `\ModexHost``
  - `service.Render("windows", Config) (string, error)` / `service.ParseRegistration("windows", content) (RegistrationInfo, error)`
  - `service.Run` Windows actions (`install`, `start`, `stop`, `restart`, `status`, `uninstall`, `reload`)
  - `cmd/modex-host` `--service-watch` mode with Windows Job Object (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) and exit-`75` respawn loop
  - `reloadSupported() == true`, `validateReloadExecutable`, `execReplaceOS`, `cleanupStaleOldBinaries` on Windows

- [ ] **Step 1:** Update `internal/service/config_test.go` with Windows XML round-trip, escaping, and UNC rejection assertions (failing against stub).
- [ ] **Step 2:** Implement Windows XML rendering, `CommandLineToArgvW` parser (`splitWindowsCommandLine`), and `%APPDATA%\modex\dev.modex.host.xml` Task Scheduler `schtasks.exe` lifecycle in `internal/service/{config,service}.go`.
- [ ] **Step 3:** Add `internal/service/service_windows_test.go` testing install/privacy/start/stop/restart/status/uninstall (mocked `schtasks.exe` + lock check) and schema check.
- [ ] **Step 4:** Add `--service-watch` flag in `cmd/modex-host/main.go`, implement `exec_windows.go` (reload exit code `75`, detached fallback, safe exe DACL validation, `.old*` cleanup) and `service_watch_windows.go` (Job Object + respawn loop) + `service_watch_unix.go` + `exec_unix.go` stub.
- [ ] **Step 5:** Add `cmd/modex-host/reload_windows_test.go` testing `validateReloadExecutable`, `.old*` cleanup, exit-`75` vs detached `execReplaceOS`, and `--service-watch` respawn loop.
- [ ] **Step 6:** Verify `(umask 022 && go test -race ./internal/service ./cmd/modex-host)` and `GOOS=windows go test -c`, then commit with `-s`.

---

### Task 3: Windows OpenSSH & Cloud Relay Interop

**Files:**
- Modify: `cmd/modex-host/main.go`, `cmd/modex-host/main_test.go`, `cmd/modex-host/supervisor.go`, `cmd/modex-host/relay.go`
- Modify: `internal/relayclient/login.go`, `internal/relayclient/login_test.go`, `internal/relayclient/sshkeys.go`
- Create: `internal/relayclient/sshkeys_windows.go`, `internal/relayclient/sshkeys_unix.go`
- Modify: `internal/cloud/auth.go`, `internal/cloud/auth_test.go`

**Interfaces:**
- Produces:
  - `modex-host --attach --client-id <id>` (defaulting `--state-dir` cleanly when omitted on attach/stop/reload controls)
  - `relayclient.LoginResult.Warnings []string`
  - Windows `DetectLocalSSHHostPin`, `currentUsername` local-host prefix stripping, `.ssh` external ACL compatibility, and `%ProgramData%\ssh\administrators_authorized_keys` handling
  - `internal/cloud` accepting local Windows drive `state_dir` values

- [ ] **Step 1:** Inspect `cmd/modex-host/main_test.go` and add TDD cases for `--client-id` flag validation, omitted `--state-dir` on `--attach`, Windows `%ProgramData%\ssh` pin/admin warning helpers, and Windows `state_dir` registration in `internal/cloud/auth_test.go`.
- [ ] **Step 2:** Implement `--client-id` + `--state-dir` handling in `cmd/modex-host/{main,supervisor}.go` and `relay.go` Windows hints/warnings.
- [ ] **Step 3:** Implement Windows OpenSSH username normalization, `%ProgramData%\ssh` host pin detection, and `administrators_authorized_keys` detection/sync in `internal/relayclient/{login.go,sshkeys.go,sshkeys_windows.go,sshkeys_unix.go}`.
- [ ] **Step 4:** Relax `internal/cloud/auth.go` `state_dir` validation to accept POSIX `/` or local Windows drive `[A-Za-z]:[/\\]` (rejecting UNC `\\`).
- [ ] **Step 5:** Run tests + Windows cross-build, then commit with `-s`.

---

### Task 4: Android Windows Host Interop

**Files:**
- Modify: `android/app/src/main/java/dev/modex/SshTransport.kt`
- Modify: `android/app/src/main/java/dev/modex/SavedHost.kt`
- Modify: `android/app/src/main/java/dev/modex/CloudAccountManager.kt`
- Modify: `android/app/src/main/java/dev/modex/HostSettings.kt`
- Modify: `android/app/src/main/java/dev/modex/Protocol.kt`
- Modify: `android/app/src/main/java/dev/modex/RemoteFiles.kt`
- Modify: `android/app/src/test/java/dev/modex/ProtocolTest.kt`
- Modify: `android/app/src/test/java/dev/modex/HostValidationTest.kt`
- Modify: `android/app/src/test/java/dev/modex/AttachmentTest.kt`
- Modify: `android/app/src/test/java/dev/modex/CloudAccountTest.kt`

**Interfaces:**
- Produces:
  - `enum class HostPlatform { POSIX, WINDOWS }` on `Connection` (`effectivePlatform()`, persisted `"platform"` only when non-POSIX)
  - `isWindowsDrivePath`, `isWindowsHostTarget`, `isSafeRemotePath`
  - `remoteCommand(..., platform, powerShellCallOperator)`
  - `toSftpPath`, `fromSftpPath`, `tryChmodPrivate`

- [ ] **Step 1:** Add failing unit tests in `ProtocolTest.kt`, `HostValidationTest.kt`, `AttachmentTest.kt`, and `CloudAccountTest.kt` for Windows commands (default, custom, spaced, `& "..."` retry, `--client-id`, UNC/metacharacter rejection, `/C:/...` SFTP round-trip, drive root parent, `SSH_FX_OP_UNSUPPORTED` on Windows vs POSIX, Cloud `stateDir` auto-detect, `SavedHost` round-trip).
- [ ] **Step 2:** Implement `HostPlatform` + `Connection` + pre-`ready` PowerShell retry in `SshTransport.kt`, persistence in `SavedHost.kt`, Cloud auto-detect in `CloudAccountManager.kt`, and `ModexSegmentedControl` + Windows placeholders/EN-VI i18n in `HostSettings.kt`.
- [ ] **Step 3:** Implement Windows `remoteCommand` in `Protocol.kt` and SFTP path translation + conditional chmod handling in `RemoteFiles.kt`.
- [ ] **Step 4:** Verify `(cd android && ./gradlew :app:testDebugUnitTest :app:testReleaseUnitTest :app:lintDebug :app:lintRelease --no-daemon)` passes green, then commit with `-s`.

---

### Task 5: Expand `windows-2022` CI, Cross-Platform Test Audit, Pro Review & Merge PR 1

**Files:**
- Modify: `.github/workflows/verify.yml`
- Modify: `internal/opencode/turn_contract_test.go` and Unix-only `/bin/sh` / `syscall.Kill` test files as identified by Windows cross-compilation/run audit

- [ ] **Step 1:** Fix `internal/opencode/turn_contract_test.go` (`canonicalTestDir` + JSON string escaping for Windows paths) and audit every `*_test.go` file across the repo using `for pkg in $(go list ./...); do GOOS=windows GOARCH=amd64 go test -c "$pkg" -o /dev/null; done`. Tag or guard POSIX-only shell/signal tests cleanly while leaving native Windows tests active.
- [ ] **Step 2:** Update `.github/workflows/verify.yml` `windows-2022` job to run `go vet ./...`, `go build ./cmd/modex ./cmd/modex-host`, and `go test -p 2 -count=1 ./...`.
- [ ] **Step 3:** Run full local Go + Windows cross-compile + Android verification and commit with `-s`.
- [ ] **Step 4:** Run independent `pro` `reviewer` subagent across `main..HEAD`; fix any Critical/Important findings cleanly and re-verify.
- [ ] **Step 5:** Push `feat/native-windows-host-core`, open PR against `main`, monitor all 6 CI checks (`gh pr checks --watch`), resolve any real `windows-2022` CI issues cleanly if triggered, then merge via `gh pr merge --merge --delete-branch`, update `WORKPLAN.json` & `PROJECT_STATE.md`, and hand back for PR 2.
