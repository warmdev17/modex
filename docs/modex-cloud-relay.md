# Modex Cloud Relay

Modex Cloud Relay lets the Android client reach your remote computer over mobile
networks (4G/5G or different Wi-Fi) without Tailscale, VPNs, or router port
forwarding, while keeping SSH authentication, host-key pinning, chat traffic,
and SFTP end-to-end encrypted.

## Architecture

- **Control Plane + Edge POP (`cmd/modex-cloud`)**: Single Go binary supporting
  `--mode=all` (single VPS), `--mode=control`, and `--mode=edge` (additional
  regional POPs).
- **Host Connector (`modex-host --relay`)**: Runs separately from
  `modex-host --supervise` (so relay restarts never interrupt active agent
  turns). Probes healthy POPs, picks its lowest-RTT Home POP, and maintains a
  persistent binary-multiplexed WebSocket (`TCP_NODELAY`) forwarding only to a
  loopback SSH target (`127.0.0.1:22`).
- **Android Client (`RelayClient`, `RelayProxy`)**: Wraps `com.jcraft.jsch.Proxy`
  over a binary WSS tunnel on port `443`. Supports `Direct SSH`, `Cloud Relay`,
  and `Auto` (fast 800 ms LAN probe falling back to the nearest Relay POP).
- **Multi-POP Routing**: Both Host and Android measure `/v1/ping` RTT across
  healthy POPs and pick the POP minimizing `RTT(client -> POP) + RTT(host -> POP)`,
  with a 10 ms tie-break favoring the host's Home POP to use zero-handshake
  multiplexing.
- **Pro Cloud Expansion Seam**: `internal/cloud/provisioner.go` defines the
  `Provisioner` interface and `HostKind` (`relay_host` vs `cloud_pro`) plus
  `PlanTier` (`basic`, `plus`, `pro`) on the same Control Plane and Edge Data
  Plane.

## Quick Setup

1. Initialize state and tokens on the VPS:
   ```sh
   sudo -u modex-cloud /usr/local/bin/modex-cloud init \
     --state-dir /var/lib/modex-cloud \
     --owner default --plan pro --host-name "My computer"
   ```
2. Configure the remote computer (`0600` private file at
   `~/.local/state/modex-phone/relay.json`):
   ```json
   {
     "control_url": "https://your-relay-domain",
     "host_id": "<host_id>",
     "host_token": "<host_token>",
     "host_name": "My computer",
     "target_addr": "127.0.0.1:22"
   }
   ```
3. Start the outbound connector:
   ```sh
   modex-host --relay --relay-config "$HOME/.local/state/modex-phone/relay.json"
   ```
4. On Android, open **Host settings**, choose **Cloud Relay** (or **Auto** for
   LAN-first fallback), enter the Relay URL, Host ID, and client token, keep
   your existing SSH username, SHA256 fingerprint, and SSH private key, then
   connect.
