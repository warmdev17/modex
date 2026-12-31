# Self-Host Modex Cloud Relay

**English** · [Tiếng Việt](#tu-host-modex-cloud-relay)

Production-ready templates for running `modex-cloud` (featuring the zero-JS Liquid Glass web portal) behind automatic HTTPS with zero hardcoded secrets. `modex-cloud serve` enforces loopback-only binding on `--plain-listen` (`127.0.0.1` or `::1`), and requires `--listen=` (empty) when TLS terminates at a reverse proxy.

## Firewall & DNS

- Point an `A` (and optional `AAAA`) record for `relay.example.com` to your VPS.
- Allow inbound TCP `80` (ACME HTTP-01) and `443` (HTTPS / WSS). Do **not** expose `8443`.

## Option A: Docker Compose + Caddy (recommended)

```sh
cd deploy/cloud-relay
cp .env.example .env
# Edit .env and set MODEX_CLOUD_DOMAIN=your.domain.com (plus optional OAuth/limits)
docker compose up -d --build
docker compose ps
```

- `modex-cloud` shares Caddy's network namespace (`network_mode: "service:caddy"`) so Caddy proxies `127.0.0.1:8443` with `flush_interval -1` for SSE/WebSocket traffic.
  > **Important:** Because `modex-cloud` joins Caddy's network namespace, recreating `caddy` alone strands `modex-cloud` on the old netns and breaks proxying. Always recreate both services together via `docker compose up -d --force-recreate`.
- Health check polls the built-in unauthenticated `GET /v1/ping` endpoint on `127.0.0.1:8443`.
- The container runs as UID/GID `10001:10001` (`modex-cloud`). If you replace the named `modex_cloud_data` volume with a host bind mount, run `chown 10001:10001` and `chmod 0700` on that directory.
- Bootstrap a single-user host/client token (optional):
  ```sh
  docker compose exec modex-cloud modex-cloud init \
    --state-dir /var/lib/modex-cloud \
    --owner default --host-name "My computer"
  ```

## Option B: Bare-metal systemd + Caddy/Nginx

```sh
# 1. Build static binary from repo root
CGO_ENABLED=0 go build -trimpath -o /usr/local/bin/modex-cloud ./cmd/modex-cloud

# 2. Create system user & config directory
sudo useradd --system --home-dir /var/lib/modex-cloud --shell /usr/sbin/nologin modex-cloud
sudo install -d -m 0700 -o modex-cloud -g modex-cloud /var/lib/modex-cloud
sudo install -d -m 0750 -o root -g modex-cloud /etc/modex-cloud
sudo cp deploy/cloud-relay/.env.example /etc/modex-cloud/env
sudo chown root:modex-cloud /etc/modex-cloud/env
sudo chmod 0640 /etc/modex-cloud/env
# Edit /etc/modex-cloud/env and set MODEX_CLOUD_DOMAIN (and optional OAuth/limits)

# 3. Install & start hardened unit
sudo cp deploy/cloud-relay/modex-cloud.service /etc/systemd/system/modex-cloud.service
sudo systemctl daemon-reload
sudo systemctl enable --now modex-cloud
```

Point Caddy (using [`Caddyfile`](Caddyfile)) or Nginx at `http://127.0.0.1:8443` with WebSocket upgrade headers (`Upgrade`, `Connection`), response buffering disabled, and untrusted `CF-Connecting-IP` / `X-Real-IP` stripped (unless fronted by Cloudflare with `MODEX_CLOUD_TRUST_CF_CONNECTING_IP=true`).

## Optional FCM Push

Only a `modex-cloud` instance holding the Firebase Service Account matching your APK's `google-services.json` and signing certificate can send FCM HTTP v1 pushes (the official GitHub APK uses live WebSocket fallback against self-hosted relays).

- **Docker Compose:** Place the JSON on the host readable by UID `10001`, uncomment the read-only bind mount in `docker-compose.yml`, and set `MODEX_CLOUD_FCM_CREDENTIALS_FILE=/run/secrets/firebase-sa.json` in `.env`.
- **systemd:** Store the JSON at `/etc/modex-cloud/firebase-sa.json` (`0640 root:modex-cloud`) and set `MODEX_CLOUD_FCM_CREDENTIALS_FILE=/etc/modex-cloud/firebase-sa.json` in `/etc/modex-cloud/env`.

## Notes on Flags

- `--allow-registration` has no environment variable in `cmd/modex-cloud`; to disable all public signups, pass `--allow-registration=false` in `docker-compose.yml` or a systemd drop-in override.
- See [`.env.example`](.env.example) for all supported OAuth, auth-policy, and resource-limit env vars.

## Backup & Upgrade

- **State location:** All accounts, hosts, tokens, SSH public keys, and push registrations live in `/var/lib/modex-cloud/state.json`.
- **Docker Compose backup:**
  ```sh
  docker compose exec -T modex-cloud cat /var/lib/modex-cloud/state.json > state.backup.json
  ```
- **Docker Compose upgrade:** `git pull && docker compose up -d --build`
- **systemd backup:** `sudo cp -a /var/lib/modex-cloud/state.json state.backup.json`
- **systemd upgrade:** Rebuild/replace `/usr/local/bin/modex-cloud` and run `sudo systemctl restart modex-cloud`.

---

<a id="tu-host-modex-cloud-relay"></a>

# Tự host Modex Cloud Relay

[English](#self-host-modex-cloud-relay) · **Tiếng Việt**

Bộ template sẵn dùng để chạy `modex-cloud` sau HTTPS tự động, không hardcode secret. `modex-cloud serve` bắt buộc `--plain-listen` chỉ bind loopback (`127.0.0.1` hoặc `::1`), và phải truyền `--listen=` (rỗng) khi TLS do reverse proxy đảm nhiệm.

## Firewall & DNS

- Trỏ bản ghi `A` (và `AAAA` nếu có) của `relay.example.com` về IP VPS.
- Mở TCP `80` (ACME HTTP-01) và `443` (HTTPS / WSS). **Không** mở cổng `8443` ra Internet.

## Cách A: Docker Compose + Caddy (khuyến nghị)

```sh
cd deploy/cloud-relay
cp .env.example .env
# Sửa .env: đặt MODEX_CLOUD_DOMAIN=your.domain.com (và OAuth/giới hạn nếu cần)
docker compose up -d --build
docker compose ps
```

- `modex-cloud` dùng chung network namespace với Caddy (`network_mode: "service:caddy"`) để Caddy proxy `127.0.0.1:8443` với `flush_interval -1` cho SSE/WebSocket.
  > **Quan trọng:** Vì `modex-cloud` dùng chung network namespace với Caddy, nếu chỉ tạo lại riêng `caddy` thì `modex-cloud` sẽ bị kẹt ở netns cũ và mất kết nối proxy. Luôn tạo lại cả hai service cùng lúc bằng `docker compose up -d --force-recreate`.
- Health check gọi endpoint có sẵn `GET /v1/ping` trên `127.0.0.1:8443`.
- Container chạy với UID/GID `10001:10001` (`modex-cloud`). Nếu đổi named volume `modex_cloud_data` sang bind mount trên host, cần `chown 10001:10001` và `chmod 0700` thư mục đó.
- Khởi tạo token thủ công (tùy chọn):
  ```sh
  docker compose exec modex-cloud modex-cloud init \
    --state-dir /var/lib/modex-cloud \
    --owner default --host-name "My computer"
  ```

## Cách B: Bare-metal systemd + Caddy/Nginx

```sh
# 1. Build binary tĩnh từ thư mục gốc repo
CGO_ENABLED=0 go build -trimpath -o /usr/local/bin/modex-cloud ./cmd/modex-cloud

# 2. Tạo user hệ thống & thư mục cấu hình
sudo useradd --system --home-dir /var/lib/modex-cloud --shell /usr/sbin/nologin modex-cloud
sudo install -d -m 0700 -o modex-cloud -g modex-cloud /var/lib/modex-cloud
sudo install -d -m 0750 -o root -g modex-cloud /etc/modex-cloud
sudo cp deploy/cloud-relay/.env.example /etc/modex-cloud/env
sudo chown root:modex-cloud /etc/modex-cloud/env
sudo chmod 0640 /etc/modex-cloud/env
# Sửa /etc/modex-cloud/env và đặt MODEX_CLOUD_DOMAIN (cùng OAuth/giới hạn nếu cần)

# 3. Cài đặt & chạy unit systemd đã siết quyền
sudo cp deploy/cloud-relay/modex-cloud.service /etc/systemd/system/modex-cloud.service
sudo systemctl daemon-reload
sudo systemctl enable --now modex-cloud
```

Cấu hình Caddy (dùng [`Caddyfile`](Caddyfile)) hoặc Nginx proxy tới `http://127.0.0.1:8443`, bật header WebSocket (`Upgrade`, `Connection`), tắt buffering và xóa `CF-Connecting-IP` / `X-Real-IP` từ client (trừ khi đứng sau Cloudflare và bật `MODEX_CLOUD_TRUST_CF_CONNECTING_IP=true`).

## FCM Push (tùy chọn)

Chỉ máy chủ `modex-cloud` giữ Firebase Service Account khớp với `google-services.json` và chữ ký APK mới gửi được FCM HTTP v1 (APK chính chủ tải từ GitHub tự dùng WebSocket dự phòng khi nối relay tự host).

- **Docker Compose:** Mount read-only file JSON (cho phép UID `10001` đọc) theo dòng gợi ý trong `docker-compose.yml` và đặt `MODEX_CLOUD_FCM_CREDENTIALS_FILE=/run/secrets/firebase-sa.json` trong `.env`.
- **systemd:** Đặt file JSON tại `/etc/modex-cloud/firebase-sa.json` (`0640 root:modex-cloud`) và khai báo `MODEX_CLOUD_FCM_CREDENTIALS_FILE=/etc/modex-cloud/firebase-sa.json` trong `/etc/modex-cloud/env`.

## Lưu ý về cờ CLI

- `--allow-registration` chưa có biến môi trường trong `cmd/modex-cloud`; nếu muốn khóa toàn bộ đăng ký công khai, truyền `--allow-registration=false` trong `docker-compose.yml` hoặc systemd drop-in override.
- Xem [`.env.example`](.env.example) để biết đầy đủ biến môi trường OAuth, chính sách đăng nhập và giới hạn tài nguyên.

## Sao lưu & Nâng cấp

- **Vị trí dữ liệu:** Toàn bộ tài khoản, host, token, public key SSH và push device nằm trong `/var/lib/modex-cloud/state.json`.
- **Sao lưu (Docker Compose):**
  ```sh
  docker compose exec -T modex-cloud cat /var/lib/modex-cloud/state.json > state.backup.json
  ```
- **Nâng cấp (Docker Compose):** `git pull && docker compose up -d --build`
- **Sao lưu (systemd):** `sudo cp -a /var/lib/modex-cloud/state.json state.backup.json`
- **Nâng cấp (systemd):** Rebuild/thay `/usr/local/bin/modex-cloud` rồi chạy `sudo systemctl restart modex-cloud`.
