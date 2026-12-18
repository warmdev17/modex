# Install prebuilt Modex

Modex is free and open-source software licensed under GNU AGPLv3 ([LICENSE](../LICENSE)).
The release pipeline builds versioned development pre-releases (`v0.1.0-dev.*`);
third-party notices live in `docs/licenses/`.

## Android

Download `modex-VERSION.apk` and `checksums.txt` from the same GitHub release.
Install the APK normally. Release updates use the same signing key. An existing
debug installation has a different signature and cannot upgrade directly to the
release APK. Preserve any information you need before a deliberate uninstall;
uninstalling deletes the saved SSH profile, private key and local cache. Modex
never uninstalls it automatically. Remote Codex history remains on the host.

## Connecting from Mobile (Direct SSH QR Pairing, Free Community Relay, or Self-Hosted)

- **Direct SSH / Tailscale QR Pairing (Zero-Cloud):** Run `modex pair` on your computer (Linux, macOS, or Windows), then open **Add host -> Scan QR** (or **Pair via QR code** on an empty Hosts screen) on Android. `modex pair` displays a terminal QR code with your LAN/Tailscale IP, SSH port, username, SSH `SHA256:...` host-key fingerprint, and an ephemeral TLS-pinned public-key exchange endpoint; Android generates its own Ed25519 keypair locally without ever putting private keys in the QR code (`--no-exchange` prints connection details only, and manual entry/URI paste remains available).
- **Direct SSH (Manual):** Connect directly in Host settings with your SSH hostname/IP, username, SHA-256 host fingerprint, and Ed25519 private key.
- **Free Community Relay (`https://relay.modex.io.vn`):** Pre-configured in
  the official Android app for mobile-network reachability and native FCM push
  notifications without renting a VPS—sign in with GitHub on the **Account**
  tab and run `modex-host --login` on your machine.
- **Self-Hosted `modex-cloud`:** Deploy your own relay on a VPS, configure
  optional OAuth/limits, and switch **Server URL** in the Android **Account**
  tab. See [Modex Cloud Relay](modex-cloud-relay.md) for both guides.

## Linux and macOS

Install at least one coding agent CLI you want to drive (`codex`, `claude`, `opencode`, or `agy`) and an SSH server for your normal user (unless using Modex Cloud Relay only).
No compiler, Go, Make, Python or Node is required to install the prebuilt binaries.

Quick install (auto-resolves the latest published release matching your OS/CPU and verifies SHA-256 before installing into `~/.local/bin`):

```sh
curl -fsSL https://modex.io.vn/install.sh | sh
```

To inspect first or pin a specific version/destination:

```sh
curl -fsSL https://modex.io.vn/install.sh -o install.sh
less install.sh
sh install.sh --version v0.1.0-dev.103
# Optional: --prefix /absolute/path/to/bin

modex doctor
modex service install --workspace /absolute/path/to/project
modex service start
modex service status
```

Use an **actually published** version when pinning `--version`. The installer accepts Linux/macOS `amd64`/`arm64`, requires `curl`, `tar`, `awk`, and `sha256sum` or `shasum`, verifies the downloaded archive against `checksums.txt` (or `SHA256SUMS.txt`), and atomically replaces both sibling binaries under `~/.local/bin`. Add `~/.local/bin` to `PATH` if prompted. Checksums detect corruption; trust also depends on GitHub and HTTPS.
Each binary replacement is atomic, but the pair is not a filesystem transaction: avoid launching the CLI during an upgrade. The installer does not restart a running host (use `modex service reload` after upgrading).

DEB/RPM packages are an alternative on the matching Linux architecture:

```sh
sudo apt install ./modex_VERSION_amd64.deb
# or: sudo dnf install ./modex_VERSION_amd64.rpm
modex service install --workspace /absolute/path/to/project
modex service start
```

Packages contain `/usr/bin/modex` and `/usr/bin/modex-host`. No package hook starts
an agent, modifies SSH/firewall settings, enables linger or deletes user data.
macOS archives are not Developer ID signed/notarized; Windows executables are not
Authenticode signed. Download only trusted releases and follow your OS's security
controls; no certification is claimed.

## User service lifecycle

`modex service install` writes configuration but does not start/restart the host.
It prints the absolute binary/state paths to enter on Android. Default state:
`~/.local/state/modex-phone`; existing phone/emulator state is not migrated. Optional
install flags: `--state-dir`, `--host-binary`, `--codex`, `--codex-home`.
Workspace/Codex paths must exist. PATH and explicit CODEX_HOME are captured; API
keys and arbitrary environment variables are not copied into the service file.
Set up provider credentials using Codex before starting; a locked desktop keyring
or shell-only secret may need manual setup in the service environment.

Linux uses a **systemd user** unit. `start` enables it for future user logins;
`stop` disables it and stops the host. On a VPS, optionally use
`loginctl enable-linger YOUR_USER` if you deliberately want it to survive logout
and start before login. This is not enabled for you. Without systemd/user bus,
run `modex-host --supervise --workspace /absolute/project --state-dir /private/state`
in your existing process manager, or use `--background` explicitly.

macOS uses a LaunchAgent in `~/Library/LaunchAgents` and the logged-in GUI domain.
`start` bootstraps it; `stop` boots it out for the current login. The installed plist
loads again at the next login; uninstall to remove that registration permanently.
Headless SSH sessions without the GUI launchd domain must use a foreground host
under their own process manager. No root LaunchDaemon is installed.

```sh
# Stopping interrupts active work. Choose an idle time.
modex service stop
modex service uninstall
# Uninstall removes registration, not state, attachments, Codex history or keys.
```

For a source build upgrade, build/install both binaries and run
`modex service reload` for zero-downtime replacement (drains active turns and
replaces the running supervisor PID cleanly) or `modex service restart` when idle. Restart preserves the installed configuration
and state directory; it does not build or install binaries. On Linux it uses
`systemctl --user restart` without changing enablement; on macOS it uses
`launchctl kickstart -k` and requires the LaunchAgent to be loaded (use
`modex service start` first if it was stopped). For packaged upgrades, stop when
safe, replace the binaries, then start again. For
configuration changes, stop/uninstall first, then install using the same new-format
state path. Installation checks exclusive ownership and preserves attachments; it
refuses a live owner or legacy state. Normal start/restart reuses configured state.
Crash-released advisory locking allows new-format state recovery after process
death while retaining attachments. A legacy empty `owner.lock` or unidentified
endpoint fails closed: explicitly stop the old supervisor before migration, or
choose a fresh state directory. Never delete a lock merely because attach failed.
Restart creates a new journal instance; reconnect and observe, do not replay
uncertain prompts or approvals. Native service managers restart failures with
backoff; Linux additionally limits repeated failures to five per minute.

## Diagnostics (`modex doctor`)

Run `modex doctor` after installation or whenever troubleshooting host connectivity or runtime readiness. All checks are read-only and never print tokens, private keys, or raw `authorized_keys` contents:

```sh
modex doctor                 # Human-readable report with actionable fixes
modex doctor --json          # Machine-readable JSON output for scripts
modex doctor --no-network    # Skip HTTPS /v1/ping probe against Cloud Relay
```

Supported flags: `--state-dir`, `--host-binary`, `--relay-config`, `--cloud-url`, `--workspace`, `--codex`, `--claude`, `--opencode`, `--agy`, and `--timeout` (default `15s`). `modex doctor` checks:
- **Modex binaries:** matching versions between `modex` and sibling/registered `modex-host` and `PATH` visibility.
- **Private state directory & service:** owner-only permissions (`0700` / protected NTFS ACLs), service registration status, live supervisor `--reload-status`, and binary-vs-running version lag (`modex service reload` hint).
- **Local SSH & keys:** loopback `sshd` port reachability, local SSH SHA-256 host fingerprint, `authorized_keys` safety/count, and Windows `Match Group administrators` (`administrators_authorized_keys`) advisory.
- **Cloud Relay (`relay.json`):** private config validation and optional `/v1/ping` latency check (skipped cleanly when unlinked so Direct SSH users see no false failures).
- **Agent runtimes (concurrent):** non-secret readiness probes across **Codex**, **Claude Code**, **OpenCode 2.4+**, and **Antigravity ACP** (never treating an installed executable as ready without valid login/provider credentials). Exits `0` unless a hard failure is detected.

## Windows

Native Windows 10 (1803+) and Windows 11 (`amd64`/`arm64`) are supported without requiring WSL2 or Administrator privileges. Run the one-line PowerShell installer to download prebuilt `modex.exe` and `modex-host.exe` (binaries are not Authenticode signed), verify SHA-256 against release checksums, swap safely via rename-aside (`*.old.*`), and add `%USERPROFILE%\.local\bin` to User `PATH`:

```powershell
irm https://modex.io.vn/install.ps1 | iex
modex doctor
modex service install --workspace C:\Users\you\workspace
modex service start
modex service status
```

Optional installer parameters (download `install.ps1` first to inspect or customize): `-Version v0.1.0-dev.103`, `-Prefix C:\custom\dir` (installs executables into `C:\custom\dir\bin`), `-SkipPath`. You can also download the `windows_amd64` / `windows_arm64` ZIP manually from GitHub Releases or build from source in PowerShell:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
```

`scripts\build.ps1` and `install.ps1` both perform rename-aside swaps so running supervisors remain alive until you run `modex service reload`.

- **Per-user service & private state (zero UAC):** `modex service install`
  registers a per-user Scheduled Task (`\ModexHost`) running `--service-watch`
  inside a Win32 Job Object and stores state in `%USERPROFILE%\.local\state\modex-phone`
  with protected owner-only NTFS DACLs and `LockFileEx`. `modex service reload`
  drains active turns gracefully and swaps the binary seamlessly (`exit 75`).
- **Windows OpenSSH Server:** Enable the built-in OpenSSH Server for direct SSH
  or Cloud Relay forwarding. If your Windows user is in the `Administrators`
  group, Windows OpenSSH uses `%PROGRAMDATA%\ssh\administrators_authorized_keys`
  by default (`Match Group administrators` in `sshd_config`), or comment out that
  block to use `%USERPROFILE%\.ssh\authorized_keys`. Attaching a native Windows
  host from Android requires Modex Android `v0.1.0-dev.91` or later.
- **Modex Cloud Relay:** Run `modex-host.exe --login` and start
  `modex-host.exe --relay --relay-config "%USERPROFILE%\.local\state\modex-phone\relay.json"`.
- **Desktop CLI (`modex cli`):** Works natively in Windows Terminal and
  PowerShell (including `--native` for Claude Code). Codex uses `unix://` AF_UNIX
  when supported by the installed Codex binary and otherwise falls back cleanly
  to Modex's shared CLI relay. WSL2 remains optional for Linux toolchains.

## Modex TUI, Scriptable CLI & Cross-OS Desktop App

- **Self-contained Web UI (`modex ui`):** Prebuilt `modex` binaries embed the compiled desktop Web UI (`-tags embed_webui`). Run `modex ui` on Linux, macOS, or Windows with no extra asset setup (passing `--assets-dir` or installing into `~/.local/share/modex/ui` overrides the embedded bundle).
- **Prebuilt Tauri v2 Desktop (`modex-desktop`):** Download from the same GitHub Release along with `checksums.txt`:
  - **Linux (`x86_64`):** `modex-desktop_VERSION_linux_amd64.deb`, `modex-desktop_VERSION_linux_amd64.rpm`, or portable `modex-desktop_VERSION_linux_amd64.tar.gz`. Linux packages install `/usr/bin/modex-desktop` and its bundled `/usr/bin/modex-bridge` sidecar under package name `modex-desktop` so they never collide with `modex` / `modex-host`.
  - **macOS (`Apple Silicon`):** `modex-desktop_VERSION_darwin_arm64.dmg` (unsigned/ad-hoc; not Apple notarized).
  - **Windows (`x64`):** `modex-desktop_VERSION_windows_amd64-setup.exe` (NSIS installer; not Authenticode signed).

To build Web UI + Desktop + self-contained `modex` from source (requires Go 1.23+, Node.js + pnpm, and Rust/Tauri system dependencies):

```sh
# Interactive borderless TUI & scriptable automation
modex
modex sessions list --json
modex worktrees list --json
modex term list --json

# Build Web UI and stage embedded assets into modex CLI
pnpm --dir desktop install --frozen-lockfile
pnpm --dir desktop build
python3 scripts/stage_webui_assets.py --source desktop/dist --dest internal/webui/dist
go build -tags embed_webui -o ~/.local/bin/modex ./cmd/modex

# Optional: build native Tauri v2 Desktop shell without installers
pnpm --dir desktop tauri build --no-bundle
```

Once built, run `modex ui` to open the browser cockpit over `127.0.0.1` or launch `desktop/src-tauri/target/release/modex-desktop` directly alongside the running `modex-host` supervisor (or any saved Direct SSH / Cloud Relay host profile). Both `modex` TUI (also supporting `modex --host <id|name>`) and `modex-desktop` share `~/.config/modex/` (`config.json` for theme/accent/notifications, `tui.json`, `desktop.json`, and `snippets.json` for synced `/snip` prompt snippets).
