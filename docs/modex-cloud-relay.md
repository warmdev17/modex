# Modex Cloud Relay

**English** · [Tiếng Việt](vi/modex-cloud-relay.md)

Modex Cloud Relay lets the Android client reach your remote computer over mobile
networks (`4G`/`5G` or different Wi-Fi) without Tailscale, VPNs, or router port
forwarding, while keeping SSH authentication, host-key pinning, chat traffic,
check-ins, and SFTP end-to-end encrypted between Android and `modex-host`.

## Architecture

- **Control Plane + Edge POP (`cmd/modex-cloud`)**: Single Go binary with a zero-JS Liquid Glass web portal (`internal/cloud/web.go`, automatic Dark Mocha / Light Latte, strict CSP) supporting
  `--mode=all` (single VPS), `--mode=control`, and `--mode=edge` (additional
  regional POPs).
- **Host Connector (`modex-host --relay`)**: Runs separately from
  `modex-host --supervise` (so relay restarts never interrupt active agent
  turns). Probes healthy POPs, picks its lowest-RTT Home POP, and maintains a
  persistent binary-multiplexed WebSocket (`TCP_NODELAY`) forwarding only to a
  loopback SSH target (`127.0.0.1:22`).
- **Android Client (`RelayClient`, `RelayProxy`)**: Wraps `com.jcraft.jsch.Proxy`
  over a binary WSS tunnel on port `443`. Supports `Direct SSH`, `Cloud Relay`,
  and `Auto` (fast `800 ms` LAN probe falling back to the nearest Relay POP).
- **Multi-POP Routing**: Both Host and Android measure `/v1/ping` RTT across
  healthy POPs and pick the POP minimizing `RTT(client -> POP) + RTT(host -> POP)`,
  with a `10 ms` tie-break favoring the host's Home POP to reuse zero-handshake
  multiplexing.
- **Zero-Trust BYO Host**: `HostKind` stays strictly `relay_host`
  (`127.0.0.1:22` behind E2E SSH); Modex Cloud never hosts provider credentials
  or runs managed execution VMs.

---

## Option 1: Free Community Relay (`https://relay.modex.io.vn`)

Modex provides a free, best-effort Community Relay pre-configured with Firebase
Cloud Messaging (`FCM HTTP v1`) so you can connect from anywhere and receive
background turn/approval push notifications out of the box—without renting a
VPS or opening router ports.

1. **Install the official APK** from
   [GitHub Releases](https://github.com/warmdev17/modex/releases) on your
   Android phone.
2. **Sign in on Android**: Open the **Account** tab (pre-filled with
   `https://relay.modex.io.vn`) and tap **Continue with GitHub**. Android
   generates an on-device `Ed25519` key in `AndroidKeyStore` and syncs only your
   public key to the relay.
3. **Link your computer**: Run `modex-host --login` on Linux, macOS, or Windows (no WSL2 required; `modex-host.exe --login` on Windows):
   ```sh
   modex-host --login
   ```
   Approve the verification code in your browser (`relay.modex.io.vn`),
   start the outbound relay service (`modex-relay.service`,
   `modex-host --relay --relay-config "$HOME/.local/state/modex-phone/relay.json"`,
   or on Windows `modex-host.exe --relay --relay-config "%USERPROFILE%\.local\state\modex-phone\relay.json"`),
   and tap your computer in Modex Android.

### Fair-use & push notifications note

- **Why official APK + Community Relay gives instant FCM push:** Android FCM
  device tokens are cryptographically bound to the Firebase project compiled
  into the official signed `dev.modex` APK, and only a `modex-cloud` server
  holding the matching Firebase Service Account can dispatch FCM HTTP v1 pushes
  to that APK. Self-hosted servers use the live WebSocket fallback unless you
  compile and sign your own APK with your own Firebase project.
- **Best-effort service:** The Community Relay is free with **no SLA**, enforces
  GitHub OAuth authentication plus light per-account host limits to prevent
  abuse, and remains 100% blind to your SSH session contents. If you need
  guaranteed uptime, unlimited hosts, or zero shared infrastructure, self-host
  using Option 2 below.

---

## Option 2: Self-Host `modex-cloud` on Your Own VPS

Modex Cloud is a single dependency-free static Go binary plus a single private
JSON state directory (`/var/lib/modex-cloud`, permissions `0700`/`0600`).

> **1-command deploy templates:** Ready-to-use Docker Compose + Caddy
> (`docker-compose.yml`, `Caddyfile`, `Dockerfile`, `.env.example`) and a
> hardened loopback-only `modex-cloud.service` unit live in
> [`deploy/cloud-relay/`](../deploy/cloud-relay/README.md).

### 1. Deploy the binary and systemd service

Run the helper script from your workstation against any Linux `amd64` VPS with
SSH key access (the script preserves existing variables in
`/etc/modex-cloud/env`, including OAuth secrets or `MODEX_CLOUD_FCM_CREDENTIALS_FILE`):

- **Behind Caddy / nginx reverse proxy on the VPS** (recommended):
  ```sh
  VPS_HOST=your.vps.ip VPS_PORT=22 DOMAIN=relay.example.com \
    PLAIN_LISTEN=127.0.0.1:8443 TLS_IP=127.0.0.1 \
    ./scripts/deploy_modex_cloud.sh
  ```
  Then proxy `https://relay.example.com` -> `http://127.0.0.1:8443` with
  standard HTTP/1.1 + WebSocket upgrade headers (`Upgrade`, `Connection`, and
  `X-Forwarded-For`). Strip or overwrite untrusted `CF-Connecting-IP` /
  `X-Real-IP` headers on your reverse proxy (unless fronted by Cloudflare and
  `MODEX_CLOUD_TRUST_CF_CONNECTING_IP="true"` is set).
- **Direct Let's Encrypt PEMs on `:443`**: Place `fullchain.pem` and
  `privkey.pem` under `/var/lib/modex-cloud/certs/` and run:
  ```sh
  VPS_HOST=your.vps.ip DOMAIN=relay.example.com ./scripts/deploy_modex_cloud.sh
  ```
- **Bare VPS IP without a domain** (self-signed cert with IP SAN + SHA-256 TLS
  pinning printed at startup):
  ```sh
  VPS_HOST=203.0.113.10 TLS_IP=203.0.113.10 ./scripts/deploy_modex_cloud.sh
  ```

### 2. Optional hardening & OAuth configuration

Add OAuth credentials or resource caps to `/etc/modex-cloud/env` on the VPS
(and restart `systemctl restart modex-cloud`):

```sh
MODEX_GITHUB_CLIENT_ID="your-github-oauth-client-id"
MODEX_GITHUB_CLIENT_SECRET="your-github-oauth-client-secret"
# Optional server-side abuse caps & auth policy:
MODEX_CLOUD_DISABLE_PASSWORD_REGISTRATION="true" # keep password login, OAuth signups only
MODEX_CLOUD_DISABLE_PASSWORD_AUTH="true"         # require GitHub/Google OAuth everywhere
MODEX_CLOUD_REQUIRE_VERIFIED_OAUTH_EMAIL="true"  # require verified OAuth email on new signups
MODEX_CLOUD_MAX_OWNERS="500"
MODEX_CLOUD_MAX_HOSTS_PER_OWNER="5"
MODEX_CLOUD_MAX_TOKENS_PER_OWNER="24"
MODEX_CLOUD_MAX_WEB_SESSIONS_PER_OWNER="16"
MODEX_CLOUD_MAX_STREAMS_PER_HOST="16"
MODEX_CLOUD_MAX_STREAMS_PER_OWNER="32"
MODEX_CLOUD_MAX_TOTAL_STREAMS="512"
MODEX_CLOUD_MAX_PUSH_SUBS_PER_OWNER="8"
MODEX_CLOUD_CLIENT_IDLE_TIMEOUT="15m"            # 15m idle client WS cleanup (SSH 15s keepalives keep active chats alive)
MODEX_CLOUD_STREAM_BACKPRESSURE_TIMEOUT="15s"    # evict stalled slow consumers after 15s without stalling other streams
# Set MODEX_CLOUD_TRUST_CF_CONNECTING_IP="true" only when proxied through Cloudflare.
```

When registering your GitHub OAuth App, set the authorization callback URL to:
`https://relay.example.com/v1/auth/oauth/github/callback`

### 3. Bootstrap or link computers

- **Interactive (`--login`)**: Create/sign in on the web dashboard or Android
  (**Account → Server URL → `https://relay.example.com`**), then on your
  computer run (using `%USERPROFILE%\.local\state\modex-phone\relay.json` on Windows):
  ```sh
  modex-host --login --cloud-url https://relay.example.com
  modex-host --relay --relay-config "$HOME/.local/state/modex-phone/relay.json"
  ```
- **Non-interactive (`init` CLI for private single-user deployments)**:
  ```sh
  sudo -u modex-cloud /usr/local/bin/modex-cloud init \
    --state-dir /var/lib/modex-cloud \
    --owner default --host-name "My computer"
  ```
  Copy the printed `host_id` and `host_token` into `~/.local/state/modex-phone/relay.json`
  (`0600`), then either sign in on Android or connect manually under **Host settings**
  using **Cloud Relay** (or **Auto**).

### 4. Multi-POP scaling & FCM when self-hosting

- **Multi-POP Edge nodes:** Run additional VPS nodes with `--mode=edge --pop-id pop-sg-1 --region ap-southeast --public-url https://sg.relay.example.com` and reference them via `--extra-pops-file` on the control node.
- **FCM Push on self-hosted relays:** Because Firebase credentials must match the
  Android signing certificate and `google-services.json`, the official prebuilt
  APK receives WebSocket fallback notifications from self-hosted servers. To use
  native FCM HTTP v1 on your own relay, compile `android/` with your own
  Firebase `google-services.json` and pass
  `MODEX_CLOUD_FCM_CREDENTIALS_FILE=/etc/modex-cloud/firebase-sa.json` to
  `modex-cloud serve`.
