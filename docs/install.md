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

## Connecting from Mobile (Direct SSH, Free Community Relay, or Self-Hosted)

- **Direct SSH / Tailscale:** Connect directly in Host settings with your SSH
  hostname/IP, username, SHA-256 host fingerprint, and Ed25519 private key.
- **Free Community Relay (`https://relay.modex.io.vn`):** Pre-configured in
  the official Android app for mobile-network reachability and native FCM push
  notifications without renting a VPS—sign in with GitHub on the **Account**
  tab and run `modex-host --login` on your machine.
- **Self-Hosted `modex-cloud`:** Deploy your own relay on a VPS, configure
  optional OAuth/limits, and switch **Server URL** in the Android **Account**
  tab. See [Modex Cloud Relay](modex-cloud-relay.md) for both guides.

## Linux and macOS

Configure Codex (including your provider) and an SSH server for your normal user.
No compiler, Go, Make, Python or Node is required to install the prebuilt binaries.
Download `install.sh` from a reviewed release, inspect it, then run:

```sh
sh install.sh --version v0.1.0-alpha.1
# Optional: --prefix /absolute/path/to/bin
~/.local/bin/modex --version
~/.local/bin/modex service install --workspace /absolute/path/to/project
~/.local/bin/modex service start
~/.local/bin/modex service status
```

Use an **actually published** version in place of the example. The installer
accepts Linux/macOS amd64/arm64, requires curl, tar and sha256sum or shasum, checks
the exact archive against the release checksum, and installs both sibling binaries
under `~/.local/bin`. Add that directory to PATH if needed. Checksums detect
corruption; trust also depends on the GitHub repository and HTTPS connection.
Each binary replacement is atomic, but the pair is not a filesystem transaction:
avoid launching the CLI during an upgrade. The installer does not restart a host.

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
`~/.local/state/modex`; existing phone/emulator state is not migrated. Optional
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

For a source build upgrade, build/install both binaries with `make build`, then
run `modex service restart` when idle. Restart preserves the installed configuration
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

## Windows

Native Windows 10 (1803+) and Windows 11 (`amd64`/`arm64`) are supported without
requiring WSL2 or Administrator privileges. Download the `windows_amd64` or
`windows_arm64` ZIP (contains both `modex.exe` and `modex-host.exe`; binaries
are not Authenticode signed) or build locally from source in PowerShell:

```powershell
powershell -ExecutionPolicy Bypass -File scripts\build.ps1
modex --version
modex service install --workspace C:\Users\you\workspace
modex service start
modex service status
```

`scripts\build.ps1` compiles with `CGO_ENABLED=0` in a temporary directory,
performs a rename-aside swap (`*.old.*`) so running supervisors stay alive,
adds `%USERPROFILE%\.local\bin` to your User `PATH`, and reminds you to run
`modex service reload` after rebuilding while a service is active.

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
