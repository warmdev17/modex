# Native Windows Host Design (`modex-host`, `modex`, and Android Interop)

- **Date:** 2026-12-14
- **Status:** Approved (Approach C, Q1=A, Q2=A)
- **Phase:** `p6-native-windows-host` (see `WORKPLAN.json`)
- **Target OS:** Windows 10 (build 17063 / version 1803+) & Windows 11 & Windows Server 2022 (`amd64`, `arm64`)

## Intent & Why

Currently, running Modex natively on Windows requires WSL2: [internal/hoststate/lock_windows.go](../../../internal/hoststate/lock_windows.go), [internal/service/service.go](../../../internal/service/service.go), [cmd/modex-host/supervisor_windows.go](../../../internal/hoststate/private_windows.go), and Android's SSH command/path validators ([Protocol.kt](../../../android/app/src/main/java/dev/modex/Protocol.kt), [RemoteFiles.kt](../../../android/app/src/main/java/dev/modex/RemoteFiles.kt)) reject native Windows hosts explicitly. Many Windows developers run Codex, Claude Code, OpenCode, Antigravity, local web dev servers, and OpenSSH for Windows directly on Windows rather than duplicating their workspaces and OAuth credentials inside WSL2.

Enabling full native Windows support brings Windows 10/11 desktops and workstations to parity with Linux and macOS across security isolation, supervisor locking, persistent user background hosting, zero-downtime reload, Cloud Relay + Direct SSH phone connections, live Vibe Code Studio port discovery, and native `modex cli` hosting.

## Goals, Non-Goals, and Anti-Goals

### Goals
- **Security parity (fail-closed):** Enforce NTFS per-user privacy (`PROTECTED_DACL`, Owner + `NT AUTHORITY\SYSTEM`), handle-verified non-reparse checks (`O_NOFOLLOW` equivalent), and kernel-released exclusive locks (`LockFileEx`) across supervisor state, `endpoint.json`, `relay.json`, project/account stores, OpenCode local service state, Claude transcripts, and service registrations.
- **No-UAC user background lifecycle:** Provide `modex service install|start|stop|restart|status|uninstall|reload` backed by Windows Task Scheduler per-user logon tasks (running inside the user's interactive logon session with existing agent credentials and `AtLogOn` + crash restart triggers).
- **Zero-downtime host reload on Windows:** Drain active turns/decisions/restores/native CLIs, release listener/lock, and detach-respawn the new `modex-host.exe` without leaving broken console windows or overwriting in-use executables.
- **Phone-to-Windows compatibility:** Support Windows paths (`C:\...`) and dual-shell Windows OpenSSH (`cmd.exe` and PowerShell defaults) plus Windows OpenSSH SFTP (`chmod` tolerance and `/C:/...` path normalization) in both `modex-host`/`modex-cloud` and Android (`SshTransport.kt`, `Protocol.kt`, `RemoteFiles.kt`).
- **Desktop feature parity ("Maximum Gold"):** Implement pure-Win32 `GetExtendedTcpTable` localhost dev-server discovery for Vibe Code Studio, unlock native `modex cli` + `--native` terminal hosting, ship `modex-host.exe` in Windows release archives + `scripts/build.ps1`, and expand CI `windows-2022` coverage to run the real Go test suite.

### Non-Goals
- Running `modex-host` as a Session-0 LocalSystem Windows SCM service (would isolate agent CLIs from interactive user OAuth credentials, DPAPI secrets, and user PATH).
- Supporting Windows builds older than Windows 10 1803 (which lacked `AF_UNIX` loopback sockets) or 32-bit `386` Windows builds.
- Porting POSIX `SIGSTOP`/`kill -STOP` unmanaged external Codex CLI pausing (`cmd/modex-host/takeover_unix.go` remains POSIX-only; `modex cli` managed shared sessions work natively on Windows).
- Authenticode code signing infrastructure (tracked separately under release engineering).

### Anti-Goals
- **No locale-dependent CLI scraping:** Never invoke or parse `icacls.exe`, `netstat.exe`, or `powershell.exe` output for NTFS ACL validation or TCP listener discovery (breaks on localized Windows editions and introduces injection/latency hazards).
- **No UNC paths (`\\server\share`):** Strictly reject SMB/UNC paths across supervisor state, service config, Cloud Relay metadata, and Android host/SFTP inputs to prevent accidental NTLM credential leaks and slow remote shares.
- **No silent privacy degradation:** Never fall back to permissive `0755`/`Everyone` state directories if ACL application fails.

## Constraints

- **Zero new Go dependencies / `CGO_ENABLED=0`:** Promote existing `golang.org/x/sys` (`v0.33.0`, already in [go.mod](../../../go.mod)) from `// indirect` to a direct dependency for `golang.org/x/sys/windows` Win32 calls.
- **Strict Linux/macOS/Android backward compatibility:** Existing POSIX hosts, relay configs, and older Android clients connecting to Linux/macOS hosts must behave byte-identically.
- **Android companion release required for Windows phone attach:** Shipped Android `v0.1.0-dev.90` validates `binary.startsWith('/')` and wraps SSH commands in POSIX `exec env ...`; real phone-to-Windows connections will ship in the companion Android update (`v0.1.0-dev.91+`).

## Approaches Considered

| Approach | Summary | Trade-offs | Decision |
| :--- | :--- | :--- | :--- |
| **A: Pure Win32 Syscall + User Task Scheduler (1 monolithic PR)** | Implement `golang.org/x/sys/windows` ACL/`LockFileEx`, Task Scheduler XML, drain-and-respawn, Cloud/OpenSSH, Android Windows SSH/SFTP, `GetExtendedTcpTable`, `modex cli`, and CI expansion in one PR. | Clean Win32 architecture with zero Admin requirement, but creates an oversized PR mixing kernel ACLs, Kotlin SSH/SFTP, Preview TCP tables, and CLI hosting—harder to review and debug `windows-2022` CI failures. | Rejected |
| **B: Windows SCM Service (Admin) + `icacls` / `netstat` wrappers** | Install as privileged Windows Service and shell out to `icacls.exe`/`netstat.exe`. | Requires UAC elevation, breaks user-session agent OAuth/DPAPI credentials in Session 0, and breaks on localized Windows locales. | Rejected |
| **C: Pure Win32 + User Task Scheduler, split into 2 sequenced PRs *(Chosen)*** | Same architecture as A, cleanly delivered across two reviewable milestones: **PR 1 (Core Windows Host + Phone Interop + CI)** and **PR 2 (Desktop Preview Discovery + Native `modex cli` + Packaging/Docs)**. | Adds one extra PR cycle, in exchange for isolated `windows-2022` CI signal, focused security/interop reviews, and immediate usability of PR 1 before desktop extras land. | **Selected** |

---

## Detailed Design

### Delivery Split Overview

- **PR 1 — Core Windows Host, Service, Reload, Cloud/OpenSSH, Android SSH/SFTP & CI (`feat/native-windows-host-core`):**
  - §1 NTFS DACL private state & `LockFileEx` exclusive ownership (`internal/hoststate` + host callers)
  - §2 Per-user Task Scheduler service (`internal/service`) + drain-and-respawn reload (`cmd/modex-host/exec_windows.go`) + `.old` binary cleanup + `windows` `superviseHost` socket ACL hardening
  - §3 `--client-id` flag + OpenSSH `%ProgramData%\ssh` host-pin detection + `administrators_authorized_keys` handling + Cloud `state_dir` Windows validation (`internal/cloud`, `internal/relayclient`)
  - §4 Android SSH/SFTP/path support (`Protocol.kt`, `SshTransport.kt`, `RemoteFiles.kt`, `HostSettings.kt`)
  - §6 Expanded `.github/workflows/verify.yml` `windows-2022` Go test suite + Android unit checks
- **PR 2 — Windows Desktop Parity, Packaging & Docs (`feat/native-windows-desktop-and-release`):**
  - §5.1 Win32 `GetExtendedTcpTable` Vibe Code Studio port discovery (`internal/preview/discover_windows.go`)
  - §5.2 Native Windows `modex cli` & `--native` support (`cmd/modex/cli*.go`, `cmd/modex-host/shared_cli*.go`, `cmd/modex-host/cli_terminal_windows.go`)
  - §5.3 `scripts/build.ps1`, GoReleaser `modex-host.exe` build + `scripts/verify_native_packages.py` update, and EN/VI documentation updates (`docs/install.md`, `docs/architecture.md`, `docs/status.md`, `docs/modex-cloud-relay.md`, `docs/vi/*`)

---

### §1 Windows NTFS Private State & `LockFileEx` Ownership

#### Win32 Security Model (`internal/hoststate/private_windows.go`)
1. **Path safety preconditions:**
   - All private paths must be clean local absolute paths verified by `isSafeWindowsAbs(p)` (`len >= 3`, ASCII letter + `:\` or `:/`, never starting with `\\` UNC prefix, never containing `\r`, `\n`, `\x00`). Notice `filepath.IsAbs("\\foo")` or `filepath.IsAbs("\\\\srv\\share")` can behave unexpectedly; `filepath.VolumeName(clean)` must be exactly `"<Drive>:"` (`len == 2`, drive letter `A-Z`).
   - Standalone chats (`internal/hoststate/standalone.go`) already use `filepath.Join(home, "Documents", "Modex")` — ensure symlinks/junctions are checked cleanly on Windows via `os.Lstat` + reparse-point checks.
2. **Private Security Descriptor builder (`buildPrivateSD()`):**
   - Query current process token user SID via `windows.OpenCurrentProcessToken()` -> `GetTokenUser().User.Sid` (caching or constructing cleanly per call).
   - Resolve well-known `NT AUTHORITY\SYSTEM` SID via `windows.CreateWellKnownSid(windows.WinLocalSystemSid)`.
   - Construct explicit DACL (`windows.ACLFromEntries` with `PROTECTED_DACL_SECURITY_INFORMATION`, `NO_INHERITANCE` on files or `OBJECT_INHERIT_ACE | CONTAINER_INHERIT_ACE` on directories? Use `CONTAINER_INHERIT_ACE | OBJECT_INHERIT_ACE` on private directories and `PROTECTED_DACL_SECURITY_INFORMATION` with `SET_ACCESS` `FILE_ALL_ACCESS` strictly for `[userSID, systemSID]`). No `BUILTIN\Users`, `Everyone`, `Authenticated Users`, or generic `Administrators` ACEs are ever added unless `userSID` itself matches (note: even an elevated user process has user SID = the actual user account unless `Owner` defaults to `Administrators` when elevated — therefore we explicitly set `Owner = userSID` via `OWNER_SECURITY_INFORMATION | DACL_SECURITY_INFORMATION | PROTECTED_DACL_SECURITY_INFORMATION`!).
   - *Builder decision recorded:* Including `NT AUTHORITY\SYSTEM` alongside `userSID` matches Windows OpenSSH (`%USERPROFILE%\.ssh\authorized_keys`) and Task Scheduler requirements while keeping all other local users and non-SYSTEM accounts blocked.
3. **Zero-TOCTOU handle validation (`validateHandle(h windows.Handle, dir bool)`):**
   - Query `windows.FILE_ATTRIBUTE_TAG_INFO` (`GetFileInformationByHandleEx`) on the open handle: reject any symlink (`IO_REPARSE_TAG_SYMLINK`), junction/mount-point (`IO_REPARSE_TAG_MOUNT_POINT`), or unexpected `FILE_ATTRIBUTE_REPARSE_POINT` (noting that `AF_UNIX` sockets set `IO_REPARSE_TAG_AF_UNIX = 0x80000023` — allowed ONLY when opening/checking `codex.sock`, rejected everywhere else!), and verify `(FileAttributes & windows.FILE_ATTRIBUTE_DIRECTORY != 0) == dir`.
   - Call `windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION, &ownerSID, nil, &dacl, nil, &sd)`:
     - Note on elevated processes (such as GitHub Actions `windows-2022` `runneradmin` or an elevated administrator shell): Windows sets `TokenOwner` to `BUILTIN\Administrators` by default while `TokenUser` is the user account SID. Therefore, write paths (`EnsurePrivateDir`, `EnsurePrivateFile`, `WritePrivateFileAtomic`, `WritePrivateFileIfAbsent`, `Acquire`) ALWAYS explicitly set `Owner = tokenUserSID` + `SE_DACL_PROTECTED` + strictly `[tokenUserSID, NT AUTHORITY\SYSTEM]`. Validation paths (`Validate`, `ValidatePrivateDir`, `OpenPrivateFile`) require `ownerSID != nil` matching `tokenUserSID` or `tokenOwnerSID` (or `Administrators` in external-private mode), non-nil `dacl`, and every `ACCESS_ALLOWED_ACE` trustee SID strictly within `{tokenUserSID, NT AUTHORITY\SYSTEM, BUILTIN\Administrators}` (always failing closed on `Everyone`, `BUILTIN\Users`, `Authenticated Users`, or any other user/group SID).
     - **External third-party compatibility (our engineering call for Builder Question 2):** External tools under `%USERPROFILE%` (Windows OpenSSH `.ssh`, third-party `opencode` `service.json`, `claude` JSONL transcripts) inherit `%USERPROFILE%` ACLs containing `BUILTIN\Administrators` without `SE_DACL_PROTECTED`. Matching POSIX `internal/claude/open_unix.go` (which only enforces `O_NOFOLLOW` without `0600`), provide `OpenRegularNoFollow` (`FILE_FLAG_OPEN_REPARSE_POINT` + handle reparse/regular check) for Claude transcripts, and `ValidateExternalPrivateDir` / `OpenExternalPrivateFile` (requiring owner = `currentUserSID` or `Administrators`, rejecting `Everyone`, `BUILTIN\Users`, `Authenticated Users`, and non-owner accounts) for existing `%USERPROFILE%\.ssh` and external `opencode` `service.json`. Strict `SE_DACL_PROTECTED` + `[userSID, SYSTEM]` remains enforced for all Modex-owned state (`hoststate`, `endpoint.json`, `owner.lock`, `relay.json`, `projects.json`, `accounts`, `service/*.xml`).
   - **Temporary directory exception:** Note that `os.MkdirTemp("", ...)` under `%TEMP%` creates directories inheriting `%TEMP%`'s DACL; any caller creating private directories under `%TEMP%` (`nativeDir` in `cmd/modex-host/supervisor.go`, or test helpers in `t.TempDir()`) MUST call `hoststate.EnsurePrivateDir(dir)` rather than `os.Mkdir(..., 0700)` alone, because Go's `os.Mkdir` ignores POSIX mode bits on Windows!
4. **API Surface on Windows (`internal/hoststate/private_windows.go` & `lock_windows.go`):**
   - `EnsurePrivateDir(dir string) error`: Validates non-UNC local drive path, refuses if existing path is a reparse point/symlink/file; creates directory if missing; applies `SetSecurityInfo` (`PROTECTED_DACL`, owner = `userSID`, DACL = `[userSID, systemSID]`); opens handle with `FILE_FLAG_OPEN_REPARSE_POINT | FILE_FLAG_BACKUP_SEMANTICS` and runs `validateHandle(..., true)`.
   - `EnsurePrivateFile(path string) error` / `WritePrivateFile(path string, data []byte) error`: Atomically writes to `<path>.tmp-<rand>` created with `CreateFile` + `FILE_FLAG_OPEN_REPARSE_POINT` + private `SECURITY_ATTRIBUTES` DACL, flushes (`FlushFileBuffers`), closes, validates handle, and `windows.MoveFileEx(..., MOVEFILE_REPLACE_EXISTING)` (or `os.Rename`).
   - `Validate(path string, directory bool) error` & `ValidatePrivateDir(dir, label string) error`: Open with `CreateFile(path, READ_CONTROL|FILE_READ_ATTRIBUTES, FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE, nil, OPEN_EXISTING, FILE_FLAG_OPEN_REPARSE_POINT|dirFlag, 0)` and validate handle. Map missing error to `"private supervisor state does not exist"` inside `Validate` to match POSIX test expectations (`private_unix.go:14`).
   - `OpenPrivateFile(path, label string) (*os.File, error)`: Open with `CreateFile(path, GENERIC_READ|READ_CONTROL, FILE_SHARE_READ|FILE_SHARE_DELETE|FILE_SHARE_WRITE, nil, OPEN_EXISTING, FILE_FLAG_OPEN_REPARSE_POINT, 0)` (note `FILE_SHARE_WRITE|FILE_SHARE_DELETE` lets `owner.lock` or log readers open safely without sharing violation; handle security check fails closed on any wrong owner/ACL/reparse point), wrap via `os.NewFile(uintptr(h), path)`!
   - `Acquire(dir string) (func(), error)` (`lock_windows.go`):
     - `EnsurePrivateDir(dir)` -> `Validate(dir, true)` -> check legacy `endpoint.json` without `owner.lock` guard -> `CreateFile` (`GENERIC_READ|GENERIC_WRITE|WRITE_DAC|READ_CONTROL`, `FILE_SHARE_READ|FILE_SHARE_WRITE`, `OPEN_ALWAYS`, `FILE_FLAG_OPEN_REPARSE_POINT` + private DACL on create) -> `Validate` on handle (also check reparse=0, owner, DACL) -> `windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov)` -> verify/write `"modex-flock-v1\n"` + `FlushFileBuffers` -> return release func unlocking & closing handle. (Note: `UnlockFileEx` + `CloseHandle`; if process crashes, Windows kernel automatically releases `LockFileEx` handle locks).
5. **Wiring across host callers:**
   - Replace `os.MkdirAll(..., 0700)` / `os.OpenFile(..., 0600)` + `checkPrivatePath` in:
     - `cmd/modex-host/supervisor_windows.go`: `checkPrivatePath(path, dir)` delegates to `hoststate.Validate(path, dir)`!
     - `cmd/modex-host/supervisor.go`: call `hoststate.EnsurePrivateDir(nativeDir)` after `os.MkdirTemp("", "modex-native-")` (`superviseHost`).
     - `cmd/modex-host/supervisor_state.go`: `writeEndpoint` uses `hoststate.WritePrivateFileIfAbsent` (or `EnsurePrivateFile` after `O_EXCL` create + atomic `Rename`) so `endpoint.json` gets explicit protected DACL!
     - `cmd/modex-host/shared_bridge.go`: skip POSIX `os.Chmod(socket, 0600)` on `runtime.GOOS == "windows"` (since `nativeDir` already holds protected per-user DACL; note Go's `os.Chmod` only touches `FILE_ATTRIBUTE_READONLY` and would either break or fail on `AF_UNIX` reparse objects on Windows).
     - `internal/accounts/private_windows.go`, `internal/projects/private_windows.go`: use strict `hoststate.EnsurePrivateDir`, `hoststate.ValidatePrivateDir`, and `hoststate.OpenPrivateFile` / `WritePrivateFileAtomic`.
     - `internal/claude/open_windows.go`: handle-verified non-reparse regular-file open (`hoststate.OpenRegularNoFollow`, matching POSIX `open_unix.go`'s `O_NOFOLLOW`-only behavior so user Claude transcripts remain readable).
     - `internal/opencode/private_windows.go`: use `hoststate.ValidateExternalPrivateDir` (for user `service.json` dirs unless `temporary`) and `hoststate.OpenExternalPrivateFile` (allowing inherited `Administrators` alongside `[userSID, SYSTEM]`, blocking `Users`/`Everyone`), plus real `processAlive(pid int) bool` using `windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))` + `windows.GetExitCodeProcess` checking `exitCode == 259` (`STILL_ACTIVE`).
     - `internal/relayclient/config.go`: `LoadConfig` calls `hoststate.OpenPrivateFile(path, "relay config")`, and `SaveConfig` creates directory with `hoststate.EnsurePrivateDir` and writes via `hoststate.WritePrivateFileAtomic`.

---

### §2 Windows Task Scheduler Service & Drain-and-Respawn Reload

#### User Service Registration & Lifecycle (`internal/service`)
1. **Default host binary & registration file:**
   - In `service.go` (`install`): default `--host-binary` filename is `"modex-host.exe"` on `runtime.GOOS == "windows"` (instead of `"modex-host"`).
   - Registration path (`registration(home)`): `os.UserConfigDir()` -> `filepath.Join(cfgDir, "modex", Name+".xml")` (resolving to `%APPDATA%\modex\dev.modex.host.xml`). Wait: `hoststate.OpenPrivateFile` & `hoststate.WritePrivateFileAtomic` protect this XML file (`0600` NTFS equivalent) and its parent directory `EnsurePrivateDir(filepath.Dir(path))`.
2. **Task Scheduler v1.2 XML (`internal/service/config.go`):**
   - Task name constant: `WindowsTaskName = `\ModexHost`` (placed cleanly in user's default root folder without needing custom sub-folder creation).
   - `Render("windows", c)`: rejects control chars and UNC paths (`\\...`), then emits standard UTF-16 or UTF-8 Task Scheduler Schema `http://schemas.microsoft.com/windows/2004/02/mit/task` XML (note: `schtasks.exe /Create /XML ...` accepts UTF-16 LE BOM or UTF-8 XML cleanly when declaring `<?xml version="1.0" encoding="UTF-8"?>` — CI tests on `windows-2022` will verify `schtasks` or exact XML schema conformance!). Key settings:
     - `<Principals><Principal id="Author"><LogonType>InteractiveToken</LogonType><RunLevel>LeastPrivilege</RunLevel></Principal></Principals>` (no UAC Admin prompt; runs under user's interactive token with Codex/Claude/OpenCode/Git credentials!)
     - `<Triggers><LogonTrigger><Enabled>true</Enabled></LogonTrigger></Triggers>` (plus auto-start when user runs `modex service start` immediately)
     - `<Settings>`: `<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>`, `<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>`, `<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>`, `<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>`, `<Hidden>true</Hidden>`, `<RestartOnFailure><Interval>PT1M</Interval><Count>3</Count></RestartOnFailure>`
     - `<Actions Context="Author"><Exec><Command>escapedBinary</Command><Arguments>escapedServiceWatchArgs</Arguments><WorkingDirectory>escapedWorkspace</WorkingDirectory></Exec></Actions>` where `escapedServiceWatchArgs` runs `--service-watch --workspace ... --codex ... --state-dir ... [--codex-home ...]`.
   - Arguments inside `<Arguments>`: serialized using Windows `CommandLineToArgvW` quoting rules (`quoteWinArg`: wrap in `"..."` if empty or contains space/tab/`"`, double backslashes before `"` and trailing `\`, XML-escape the resulting string). `WorkingDirectory` = `c.Workspace`.
   - Note on `PATH` & `CODEX_HOME`: Task Scheduler `<Exec>` inherits user registry environment (`User` + `System` `PATH` + `CODEX_HOME`), unlike stripped `systemd`/`launchd` environments; `modex service install` documents explicit `--codex-home` as an argument in `<Arguments>` when non-empty. (Optional helper flag / environment check kept minimal).
   - `ParseRegistration("windows", content)`: parses Task XML `<Actions>/<Exec>/<Command>` and `<Arguments>` using a deterministic `splitWindowsCommandLine(args string)` matching Windows `CommandLineToArgvW` rules (handling `""` quoting and `\"` backslash rules cleanly), extracting `Binary` (`<Command>`) and `--state-dir` from `<Arguments>`, enforcing `IsSafeWindowsAbs(Binary) && IsSafeWindowsAbs(State)`.
3. **Service CLI actions (`internal/service/service.go`):**
   - Keep injection seam `var runManagerCommand = ...` (plus `schtasks.exe` execution):
     - `start`: `schtasks /Create /TN \ModexHost /XML <path> /F` + `schtasks /Run /TN \ModexHost` (`install` stays non-starting per `TestInstallIsPrivateExplicitAndDoesNotStartManager`, writing only the XML file).
     - `status`: runs `schtasks /Query /TN \ModexHost /V /FO LIST`.
     - `stop`: prints the turn-interruption warning, attempts graceful `<info.Binary> --state-dir <info.State> --stop` (best-effort) AND `schtasks /End /TN \ModexHost`.
     - `restart`: prints the turn-interruption warning, runs `stop` sequence, refreshes Task XML (`/Create /F`), and `/Run`.
     - `uninstall`: confirms task status isn't `Running` via `schtasks /Query /TN \ModexHost /FO CSV /NH` AND verifies state is unlocked via `hoststate.Acquire` -> runs `schtasks /Delete /TN \ModexHost /F` -> removes XML registration.
   - `reload`: reuses `reloadService(args, path, out)` (reads `path` with `hoststate.OpenPrivateFile`, calls `ParseRegistration("windows", ...)`, invokes `info.Binary --state-dir <info.State> --reload ...`).

#### Zero-Downtime Drain-and-Respawn Reload on Windows (`cmd/modex-host/exec_windows.go`, `service_watch_windows.go` & installers)
Because Windows lacks in-place `syscall.Exec` (`execve`) and refuses overwriting locked running `.exe` files:
1. **Atomic upgrade install rule (`modex-host.exe.old.<ts>` swap):**
   - Windows allows **renaming** a running executable while locked (`os.Rename` / `MoveFileEx`), freeing the path `modex-host.exe` so the updater/script/CI/user can place the new binary at `modex-host.exe` BEFORE calling `modex service reload`! Using unique `<dest>.old.<timestamp>` suffixes avoids colliding when `--service-watch` still holds an image lock from an earlier reload.
   - When the supervisor or `--service-watch` starts (`superviseHost` / `runServiceWatch`), perform best-effort cleanup of unlocked `<execPath>.old*` files in that directory.
2. **`--service-watch` launcher & Windows Job Object (Q2 = A):**
   - Running under Task Scheduler invokes `modex-host.exe --service-watch ...`. The lightweight watcher owns a Windows **Job Object** (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`) and spawns `<execTarget> --supervise ...` with `MODEX_SERVICE_WATCH=1` and `CREATE_NO_WINDOW`.
   - When the supervisor commits a zero-downtime reload, `execReplaceOS` exits with dedicated reload exit code `75`. The watcher catches `75`, cleans stale `.old*` files, re-validates `execTarget`, and respawns the new binary inside the same Task Scheduler task and Job Object — keeping Task Scheduler's `RestartOnFailure` active 24/7 across unlimited reloads!
   - Child exit `0` causes `--service-watch` to exit `0` cleanly (`--stop`); any other non-zero exit returns an error so Task Scheduler triggers `RestartOnFailure`.
3. **`exec_windows.go` behavior (standalone & watched modes):**
   - `reloadSupported() bool`: returns `true`!
   - `resolveReloadExecutable()`: resolves `os.Args[0]` via `filepath.Abs` / `exec.LookPath` at startup *before* any upgrade renames the old binary, falling back to `os.Executable()`.
   - `validateReloadExecutable(path string) (string, error)`:
     - Require `hoststate.IsSafeWindowsAbs(path)` (drive path, no UNC) and `.exe` suffix (`strings.EqualFold(filepath.Ext(path), ".exe")`).
     - Validate file and parent dir (`checkSafeWindowsExecutable(path)`) checking reparse=0 and safe executable DACL (no `Everyone`/`BUILTIN\Users`/`Authenticated Users`/other-user write ACEs; allow current user, `BUILTIN\Administrators`, `NT AUTHORITY\SYSTEM`, `NT SERVICE\TrustedInstaller`).
     - Probe `<path> --version` with `CREATE_NO_WINDOW` within `3s`, expecting exit `0` and `"modex-host "` prefix.
   - `execReplaceOS(path string, argv, env []string) error`:
     - Called ONLY after `cleanupAll()` has closed the TCP listener, waited for active workers, stopped `--serve` child, flushed `pushEmitter`, removed `nativeDir`, and called `release()` (`UnlockFileEx` + closed `owner.lock`).
     - If `MODEX_SERVICE_WATCH == "1"`: calls `exitForReload(75)` so `--service-watch` respawns `path` inside the Task Scheduler Job Object.
     - Otherwise (standalone `--background` / `--supervise` outside Task Scheduler): spawns detached `exec.Command(path, argv[1:]...)` with `Stdin/Stdout/Stderr = os.DevNull` and `CreationFlags = windows.CREATE_NEW_PROCESS_GROUP | windows.DETACHED_PROCESS | windows.CREATE_NO_WINDOW`, releases process handle, and returns `nil`.

---

### §3 Windows OpenSSH & Cloud Relay Interop

1. **`--client-id` CLI flag on `modex-host --attach` (`cmd/modex-host/main.go` & `supervisor.go`):**
   - Add `--client-id` (`flag.String("client-id", "", "Optional Modex device client ID for immediate reconnect handover")`), valid only when `*attach` is set.
   - In `supervisorClient`: prefer explicit flag value (`supervisor.ValidClientID(clientID)`) falling back to `supervisor.ValidClientID(os.Getenv("MODEX_CLIENT_ID"))`. Eliminates reliance on POSIX `env VAR=val` inline prefix over SSH!
   - Also validate `--state-dir` cleanly without Unix assumptions (`filepath.Abs` + reject UNC `\\` on Windows).
2. **`internal/relayclient/login.go` (`--login`):**
   - `DetectLocalSSHHostPin(targetAddr)`: before probing TCP `127.0.0.1:22`, check platform host public key files — on Windows (`runtime.GOOS == "windows"`): `filepath.Join(programData, "ssh", "ssh_host_{ed25519,ecdsa,rsa}_key.pub")` using `os.Getenv("ProgramData")` defaulting to `C:\ProgramData`!
   - `currentUsername()`: on Windows (`user.Current()` often returns `"MYPC\\alice"` or `"CORPDOMAIN\\alice"`): if `strings.Contains(u.Username, `\`)`, inspect prefix `domain`; if `strings.EqualFold(domain, computerName)` or `strings.EqualFold(domain, shortHostname)`, return just the unqualified username `"alice"` (matching what Windows OpenSSH expects when logging into a local Windows account, while keeping AD domain usernames intact as `DOMAIN\alice` if distinct from local hostname!). Fallback to `os.Getenv("USERNAME")` when needed.
3. **`internal/relayclient/sshkeys.go` (`SyncAuthorizedKeys`):**
   - Update `<homeDir>\.ssh\authorized_keys`: use `ValidateExternalPrivateDir` if `.ssh` already exists (or `EnsurePrivateDir` when creating `.ssh` fresh) so Windows OpenSSH's default `Administrators` ACE on `.ssh` is respected rather than destructively rewritten, while rejecting world-writable/Users ACLs; write `authorized_keys` preserving private DACL (`[userSID, SYSTEM]`, or keeping `Administrators` if already protected cleanly without `Users`/`Everyone`).
   - **Windows Administrators OpenSSH trap:** Detect on Windows whether current user belongs to `BUILTIN\Administrators` (`windows.CheckTokenMembership` on `WinBuiltinAdministratorsSid`) AND whether `%ProgramData%\ssh\sshd_config` contains `Match Group administrators` / `administrators_authorized_keys`:
     - If BOTH are true: attempt updating `%ProgramData%\ssh\administrators_authorized_keys` preserving user lines and setting ACL strictly to `BUILTIN\Administrators` + `NT AUTHORITY\SYSTEM`.
     - If opening/writing fails with permission error (`os.ErrPermission` — normal for non-elevated UAC user!), **do not fail `--login`**; return a structured non-fatal warning on `LoginResult.Warnings` so `cmd/modex-host/relay.go` prints the exact elevated PowerShell command for adding the public key line (or commenting out `Match Group administrators` in `sshd_config`).
4. **`internal/cloud/auth.go` (`state_dir` acceptance) & `cmd/modex-host/relay.go` service hint (our call for Builder Question 3):**
   - Relax `auth.go:355` (`stateDir` check) to accept either POSIX absolute (`/path`) OR Windows local drive absolute (`[A-Za-z]:[/\\]...`, rejecting UNC `\\` and control chars `\r`, `\n`, `\x00`) so `modex-host --login` on Windows successfully registers `C:\Users\...\modex-phone` in Modex Cloud.
   - Matching macOS/Linux (where `internal/service` owns only `dev.modex.host`, not `modex-relay`), `internal/service` continues owning `\ModexHost` only, while `cmd/modex-host/relay.go:98-99` prints a Windows-specific instruction on `runtime.GOOS == "windows"` (`modex-host.exe --relay --relay-config "<path>"` in a user startup task or background terminal, never referencing `systemctl --user`).

---

### §4 Android Windows Host Interop (`Protocol.kt`, `SshTransport.kt`, `RemoteFiles.kt`, `HostSettings.kt`)

1. **Path & Form Validation (`SshTransport.kt` & `Protocol.kt`):**
   - Helper `isWindowsDrivePath(value: String): Boolean`: `value.length >= 3 && value[0] in 'A'..'Z' || value[0] in 'a'..'z'`, `value[1] == ':'`, `(value[2] == '\\' || value[2] == '/')`. Wait: allow both `C:\...` and `C:/...`!
   - Helper `isWindowsHostTarget(binary: String, state: String)`: true when `isWindowsDrivePath(binary) || isWindowsDrivePath(state) || binary.endsWith(".exe", ignoreCase = true)`. Notice this works for BOTH **Direct SSH** profiles and **Modex Cloud Relay** profiles (`CloudAccountManager.prepareCloudHostConnection` populates `state = host.stateDir`, which is `C:\Users\...\modex-phone` from `--login`!).
   - Helper `isSafeRemotePath(value: String): Boolean`: empty OR `((value.startsWith('/') || isWindowsDrivePath(value)) && !value.startsWith("\\\\") && value.none { it == '\n' || it == '\r' || it == '\u0000' })`. For Windows paths also reject `;`, `|`, `&`, `<`, `>`, `$`, `` ` ``, `%`, `"` in `validateHostForm` and `remoteCommand`!
   - Update UI placeholder hints in `HostSettings.kt` to mention POSIX (`~/.local/bin/modex-host`) or Windows (`C:\Users\...\modex-host.exe`) without breaking existing layout.
2. **Dual-Shell OpenSSH Remote Command (`Protocol.kt` & `SshTransport.kt`):**
   - When `!isWindowsHostTarget(binary, state)`: emit the **exact existing POSIX command** (`exec env MODEX_CLIENT_ID=... '...' ...`) — 100% unchanged!
   - When `isWindowsHostTarget(binary, state)`:
     - Never use POSIX `exec`, `env`, single quotes `'...'`, or `"$HOME"`.
     - Blank `binary` -> `modex-host.exe` (bare unquoted command found via Windows User/System `PATH` installed by `scripts/build.ps1`; works identically in both `cmd.exe` and PowerShell!).
     - Blank `state` -> `%USERPROFILE%\.local\state\modex-phone`? Wait: OpenSSH PowerShell default does NOT expand `%USERPROFILE%`! Instead, omit `--state-dir` ONLY if allowed? Remember `--attach` requires `--state-dir` (`cmd/modex-host/main.go:196`) OR default `--attach` state-dir on host when omitted!
       - **Important improvement in `cmd/modex-host/main.go` (`L187-196`):** Allow `--attach` / `--stop` / `--reload*` to default `--state-dir` to `filepath.Join(home, ".local", "state", "modex-phone")` cleanly when `--state-dir` is omitted (just like `--cli` already does on line 187!). Wait: check existing Android calls — POSIX still passes `--state-dir "$HOME"/.local/state/modex-phone` explicitly; Windows hosts with blank `state` simply omit `--state-dir` OR resolve via SFTP `sftp.home` if needed, so `modex-host.exe --attach --heartbeat --cursor ... --client-id ...` works cleanly under BOTH `cmd.exe` and PowerShell without env var syntax differences! Check `cmd/modex-host/main_test.go` (if any) for `--attach` without `--state-dir`: spec explicitly notes `--attach` resolves default state dir cleanly when omitted, OR keep `--state-dir <path>` when non-blank! Wait: check `SshTransport.kt`: for `Direct` Windows host profiles where `state` was left blank, SFTP also needs `uploadAttachmentsRoot("", sftp.home)` which already computes `<sftpHome>/.local/state/modex-phone`! So making `--attach` default `--state-dir` to `~/.local/state/modex-phone` when omitted is completely clean and eliminates `%USERPROFILE%` vs `$env:USERPROFILE` shell mismatches!
     - Double-quoting Windows arguments (`--state-dir "C:\..."`, `--instance "..."`): unquoted if no spaces (`C:\Users\dev\.local\bin\modex-host.exe` works in both `cmd.exe` & PowerShell); if `binary` contains spaces (`"C:\Program Files\Modex\modex-host.exe"`), first attempt uses `"..."` (`cmd.exe` default), and if pre-`ready` exec exits non-zero / stderr matches PowerShell literal-string parse behavior (`isWindowsPowerShellInvocation`), retry **once pre-`ready`** with `& "..."` (read-only attach handshake, zero uncertain mutation replay).
3. **Windows OpenSSH SFTP Path Normalization & `chmod` (`RemoteFiles.kt`):**
   - `toSftpPath(path: String)`: on Windows OpenSSH SFTP, `C:\Users\dev\work` -> `/C:/Users/dev/work`; already `/C:/...` -> untouched; POSIX `/home/...` -> untouched.
   - `normalizeRemotePath(raw: String)` / `listRemoteDirectory`: on SFTP responses like `/C:/Users/dev`, keep SFTP wire operations valid while stripping redundant `/` ONLY when displaying Windows paths if appropriate OR keeping `/C:/...`? Wait: Go `filepath.Abs` / `os.Stat` on Windows rejects `/C:/foo`? **VERIFY!** Wait: `os.Stat("/C:/foo")` on Windows FAILS (`filepath.Clean("/C:/foo")` becomes `\C:\foo` relative to current drive!!). So when Android stores `Attachment.path` or selects a project folder from Windows OpenSSH SFTP (`sftp.realpath`), Android MUST convert leading-slash Windows drive paths (`/C:/...` -> `C:\...` or `C:/...`, e.g., `fromSftpWindowsPath`) before sending `workspace` / `attachments` / `path` to `modex-host.exe`, AND use `toSftpPath(...)` whenever calling JSch `ChannelSftp`! What a critical catch!
   - Handle `sftp.home`: in `uploadAttachmentsRoot(state, home)`, accept `/C:/Users/...` or `C:\...` cleanly alongside POSIX `/home/...`, joining attachments with `/` for SFTP (`toSftpPath`).
   - `tryChmodPrivate(sftp, path, mode)`: catch `SftpException` with `e.id == ChannelSftp.SSH_FX_OP_UNSUPPORTED` (code `8`, returned by older Windows OpenSSH SFTP servers) — ignore ONLY on detected Windows hosts (or when directory creation succeeded and NTFS DACLs inherited privately); preserve strict failure for POSIX servers and all non-unsupported errors (`SSH_FX_PERMISSION_DENIED`, etc.)! Also tolerate `cwd == "C:\\"` parent check (`parent == current`).

---

### §5 Desktop Gold — PR 2 (`internal/preview`, `cmd/modex`, `cmd/modex-host`, Packaging & Docs)

1. **Pure Win32 Localhost Port Discovery (`internal/preview/discover_windows.go` & `discover_other.go`):**
   - Update build tag in `internal/preview/discover_other.go` from `//go:build !linux` to `//go:build !linux && !windows`.
   - Implement `internal/preview/discover_windows.go` (`//go:build windows`):
     - Call `iphlpapi.dll` `GetExtendedTcpTable` for `AF_INET` (`MIB_TCPTABLE_OWNER_PID` / `TCP_TABLE_OWNER_PID_LISTENER`) and `AF_INET6` (`MIB_TCP6TABLE_OWNER_PID` / `TCP_TABLE_OWNER_PID_LISTENER`), growing the buffer safely when `ERROR_INSUFFICIENT_BUFFER` returns.
     - Filter for listeners in `MIB_TCP_STATE_LISTEN` (state `2`) whose bound IP is loopback (`127.0.0.1`, `::1`) or wildcard (`0.0.0.0`, `::` — rewriting connect host to `127.0.0.1` for browser reachability, preserving explicit `[::1]` separately just like `discover_linux.go`).
     - Exclude Windows ephemeral range (`49152–65535` on Vista+/Win10+) and explicit caller/host excluded ports + resolve owning process name/path via `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)` + `windows.QueryFullProcessImageName` (gracefully keeping unknown PIDs with non-excluded ports only if probe confirms HTTP; skip excluded system/IDE/database process names after stripping `.exe`, e.g., `svchost`, `system`, `wininit`, `services`, `lsass`, `spoolsv`, `msedge`, `webview2`, plus existing `excludedProcessNames`).
     - Pass candidate loopback ports through the existing shared `300ms` HTTP `GET /` probe so non-HTTP database/RPC sockets never surface as live apps!
2. **Native Windows `modex cli` & `--native` (`cmd/modex` & `cmd/modex-host`):**
   - `cmd/modex/cli.go`: remove `if runtime.GOOS == "windows"` blocker; default `--host-binary` sibling name to `"modex-host.exe"` on Windows; default state dir help/handling uses `filepath.Join(home, ".local", "state", "modex-phone")`.
   - `cmd/modex/cli_exec_windows.go`: spawn `&exec.Cmd{Path: binary, Args: append([]string{binary}, args...), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}`, attach cleanly to parent console, wait, and propagate child exit code (`*exec.ExitError`).
   - `cmd/modex-host/shared_cli_unix.go` -> split cleanly into shared `cmd/modex-host/shared_cli.go` (portable TUI picker via `charmbracelet/bubbletea` + shared chat client + Codex launcher) and tiny OS helpers (`shared_cli_unix.go` using `SIGTERM`/`SIGHUP`, `shared_cli_windows.go` using `os.Interrupt`). Validate `codex.sock` via `checkPrivatePath(dir, true)` + socket check allowing `IO_REPARSE_TAG_AF_UNIX` on Windows without failing on missing POSIX `0077` mode bits (`L165`).
   - **Codex `modex cli` transport fallback on Windows (our security call for Builder Question 4):** Keep `AF_UNIX` (`unix://` socket inside private `nativeDir`) as the sole native Codex gateway—never open an unauthenticated loopback TCP port for `codex --remote`, which would let any local user attach without a secret. If `codex.exe` on Windows supports `--remote unix://<socket>`, `runNativeCodex` uses it natively; if `codex.exe` lacks `unix://` support, `modex cli` launches Codex sessions seamlessly through Modex's built-in authenticated shared terminal client (`runAgentCLIChat`, identical to Antigravity and default Claude Code), preserving realtime desktop+mobile sync with zero weakened isolation.
   - `cmd/modex-host/cli_terminal_windows.go`: use `term.GetSize(os.Stdout.Fd())` (`github.com/charmbracelet/x/term`, already in `go.mod`!) returning actual terminal column width instead of `0`.
   - Note on Claude Code `--native` & Codex native TUI: spawn directly inheriting Windows ConPTY console (`os.Stdin/Stdout/Stderr`); ensure `codex`, `claude`, `opencode`, `agy` command resolution cleanly checks `.exe`/`.cmd`/`.bat` via Go's standard `exec.LookPath`.
3. **Install Scripts, GoReleaser, & Docs:**
   - Add `scripts/build.ps1`: builds `modex.exe` and `modex-host.exe` into temp dir, installs atomically into `%USERPROFILE%\.local\bin` using rename-aside (`<dest>.old` rename when target binary is running/locked before moving new `.exe` in place), ensures user `PATH` includes `%USERPROFILE%\.local\bin`, and reminds running supervisors to execute `modex service reload`.
   - `.goreleaser.yaml`: add `windows` to `modex-host` `goos` list (`amd64`, `arm64`).
   - `scripts/verify_native_packages.py`: update Windows ZIP check so it asserts BOTH `modex.exe` AND `modex-host.exe` are present in `modex_*_windows_{amd64,arm64}.zip`.
   - Update `docs/architecture.md`, `docs/install.md`, `docs/modex-cloud-relay.md`, `docs/status.md`, and their `docs/vi/*` mirrors to document native Windows host support, OpenSSH setup (including Administrator key note), Task Scheduler service management, and WSL2 remaining an optional alternative.

---

### §6 Verification & CI Matrix

- **CI (`windows-2022` in `.github/workflows/verify.yml`):**
  - PR 1 expands `windows-2022` from the 4-package stub to:
    - `go vet ./...`
    - `go build ./cmd/modex ./cmd/modex-host`
    - `go test -p 2 -count=1 ./...` (covering real Windows `hoststate` NTFS DACL negative/positive tests with `Everyone`/reparse points, `LockFileEx` multi-handle contention, supervisor `AF_UNIX` + attach + Task Scheduler XML + drain-respawn reload integration tests, `internal/relayclient`, `internal/cloud`, and 4 runtime/bridge suites!).
    - Any genuinely Unix-only tests (POSIX `0755` `chmod` / `systemctl` / `launchctl` / PTY `script` / kernel `/proc` mocks) remain tagged `//go:build !windows` (`linux || darwin`), with equivalent Windows native tests running under `windows-2022` (`*_windows_test.go`).
- **CI (Linux, macOS, Android, Packaging):**
  - Ubuntu + macOS: `(umask 022 && go vet ./... && go test -race -p 2 -count=1 ./...)`.
  - Android (PR 1): `./gradlew :app:testDebugUnitTest :app:testReleaseUnitTest :app:lintDebug :app:lintRelease`, testing Windows paths, `--client-id` dual-shell command construction, PowerShell retry fallback, `/C:/...` SFTP round-trip, and `SSH_FX_OP_UNSUPPORTED` chmod handling + `Pixel_4_XL` smoke if emulator connected.
  - Packaging (PR 2): GoReleaser snapshot + updated `verify_native_packages.py` verifying `modex.exe` + `modex-host.exe` inside Windows ZIPs.

---

## Approved Product Decisions

- **[Q1 = A — Explicit Per-Profile `HostPlatform` Selector + Cloud Auto-Detect]:** Add `HostPlatform` (`POSIX`, `WINDOWS`) persisted on `Connection` (`SavedHost.kt`) and exposed via a clean `ModexSegmentedControl` (`Linux / macOS` vs `Windows`) in `HostSettings.kt`. Cloud Relay auto-sets `WINDOWS` when `host.stateDir` carries a Windows drive path, and legacy blank-Advanced Direct Windows paths (`C:\...`, `.exe`) also infer `WINDOWS` automatically. Existing POSIX profiles remain byte-identical.
- **[Q2 = A — `--service-watch` + Windows Job Object + Exit Code `75`]:** Task Scheduler launches `modex-host.exe --service-watch ...`, which places the child `--supervise` process inside a `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE` Job Object and respawns it automatically whenever it exits with reload exit code `75`, preserving 24/7 `RestartOnFailure` protection across reloads without orphaned processes.

## Defaults & Engineering Calls Locked In

- **Task Scheduler Task Name & Registration Path:** `\ModexHost` stored in `%APPDATA%\modex\dev.modex.host.xml` (`os.UserConfigDir()`), consistent with cross-platform user-config registration files (`0600` NTFS protected DACL).
- **External vs. Modex State ACL Policy (Builder Question 2):** Modex-created files use strict `SE_DACL_PROTECTED` + `[currentUserSID, NT AUTHORITY\SYSTEM]`; existing `%USERPROFILE%\.ssh` and external `opencode` `service.json` permit owner/`BUILTIN\Administrators` while rejecting `Users`/`Everyone`/`Authenticated Users`; Claude transcripts use zero-TOCTOU non-reparse regular-file handles (`OpenRegularNoFollow`), matching POSIX `O_NOFOLLOW`.
- **`--relay` Lifecycle Scope (Builder Question 3):** Mirror Linux/macOS where `internal/service` manages only `dev.modex.host`, and update `cmd/modex-host/relay.go` to print a Windows-accurate `--relay` startup hint rather than `systemctl --user`.
- **`modex cli` Codex Fallback (Builder Question 4):** Keep authenticated `AF_UNIX` (`IO_REPARSE_TAG_AF_UNIX`) as the sole native Codex socket; never open an unauthenticated loopback TCP port for `codex --remote`. Use `codex --remote unix://...` if Windows `codex.exe` accepts it, otherwise route Codex cleanly through Modex's authenticated interactive CLI chat (`runAgentCLIChat`).
- **Default Install & State Directories:** `%USERPROFILE%\.local\bin` and `%USERPROFILE%\.local\state\modex-phone` (matching the existing cross-platform `~` layout in [cmd/modex/cli.go](../../../cmd/modex/cli.go) and [cmd/modex-host/relay.go](../../../cmd/modex-host/relay.go) so CLI docs stay uniform).
- **Android SFTP Home & Drive Translation:** Normalize `/C:/...` SFTP paths <-> `C:/...` host RPC paths inside `RemoteFiles.kt` cleanly at the SFTP boundary without exposing SFTP's virtual `/` drive prefix to Windows OS file calls.
- **Process Replacement Without `execve`:** `--service-watch` exit-`75` respawn inside Task Scheduler + standalone detached spawn (`CREATE_NEW_PROCESS_GROUP | DETACHED_PROCESS | CREATE_NO_WINDOW`) paired with unique `<dest>.old.<ts>` rename-swap and startup stale `.old*` cleanup.

## Left to Implementation Plan (`writing-plans`)

- Exact Win32 `SECURITY_DESCRIPTOR` / `EXPLICIT_ACCESS` struct marshaling and cleanup helpers in `internal/hoststate`.
- Exact Windows Task Scheduler XML golden schema & live `schtasks.exe` validation test on `windows-2022`.
- Exact runtime command resolution (`exec.LookPath` / `.cmd` wrappers for npm-installed CLIs like `claude.cmd` / `codex.cmd` / `opencode` / `agy` on Windows!).
- Exact PR 1 (`feat/native-windows-host-core`) and PR 2 (`feat/native-windows-desktop-and-release`) commit-by-commit task breakdown.
