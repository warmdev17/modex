# Security Policy

## Zero-Trust Architecture

Modex follows a strict **Zero-Trust BYO Host** design:

1. **Host-Owned Credentials & Execution:** Provider logins, OAuth sessions, API keys, workspaces, and coding agent processes (`Codex`, `Claude Code`, `OpenCode`, `Antigravity`) stay exclusively on your own computer or remote host.
2. **End-to-End Encrypted Transport:**
   - **Direct SSH:** Connections require explicit SHA-256 host-key fingerprint pinning and SSH public-key authentication.
   - **Self-Hosted / Optional Cloud Relay (`cmd/modex-cloud`):** The relay forwards opaque SSH/TCP bytes between the Android app and `modex-host`. Relay servers cannot decrypt SSH payloads, inspect prompts, or view repository contents; Modex never hosts managed execution VMs or provider credentials.
3. **Metadata-Only Push Notifications:** Optional FCM push alerts carry metadata identifiers only (never prompts, source code, diffs, or credentials). Full notification context is fetched directly over the authenticated SSH channel.
4. **Loopback-Isolated Previews:** **Vibe Code Studio** forwards target loopback dev-server ports over encrypted SSH `direct-tcpip` tunnels and restricts the Android `WebView` to sandboxed loopback hosts while redacting sensitive headers in network error summaries.

See [docs/modex-cloud-relay.md](docs/modex-cloud-relay.md) and [docs/mobile-development.md](docs/mobile-development.md) for deployment and key-pinning hardening guidance.

## Supported Versions

Modex is currently distributed as **development previews** (`0.1.0-dev.*`) under [GNU AGPLv3](LICENSE). Security fixes land directly on `main` and roll into subsequent preview releases.

## Reporting a Vulnerability

**Please do not open public GitHub issues for security vulnerabilities.**

Submit private reports via GitHub Security Advisories:

- https://github.com/warmdev17/modex/security/advisories/new

Include as much detail as possible:
- Affected component (`android`, `cmd/modex-host`, `cmd/modex-cloud`, SSH/Relay protocol, or runtime adapter)
- Minimal reproduction steps or proof of concept
- Potential impact (credential exposure, host-key/TLS bypass, privilege escalation, or cross-owner relay access)

You can expect an acknowledgment within **72 hours** and a clear timeline once reproduced. Coordinated fixes and advisories will be published transparently after verification.
