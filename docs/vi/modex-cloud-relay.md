# Modex Cloud Relay

[English](../modex-cloud-relay.md) · **Tiếng Việt**

Modex Cloud Relay giúp ứng dụng Android kết nối tới máy tính của bạn qua mạng
di động (`4G`/`5G` hoặc mạng Wi-Fi khác) mà không cần Tailscale, VPN hay mở port
router, trong khi toàn bộ xác thực SSH, ghim host-key, dữ liệu hội thoại và SFTP
vẫn được **mã hóa đầu-cuối (E2E)** trực tiếp giữa Android và `modex-host`.

## Kiến trúc

- **Control Plane + Edge POP (`cmd/modex-cloud`):** Một binary Go duy nhất kèm cổng web Liquid Glass không JS (`internal/cloud/web.go`, tự động Sáng/Tối, CSP chặt) hỗ
  trợ `--mode=all` (chạy trên 1 VPS), `--mode=control` và `--mode=edge` (bổ
  sung các điểm POP theo khu vực).
- **Host Connector (`modex-host --relay`):** Tách tiến trình độc lập với
  `modex-host --supervise` (restart relay không bao giờ làm đứt turn agent đang
  chạy). Tự đo độ trễ tới các POP khỏe, chọn Home POP gần nhất và duy trì kết
  nối WebSocket ghép kênh nhị phân (`TCP_NODELAY`) chỉ chuyển tiếp về cổng SSH
  cục bộ (`127.0.0.1:22`).
- **Ứng dụng Android (`RelayClient`, `RelayProxy`):** Bọc `com.jcraft.jsch.Proxy`
  qua đường hầm WSS nhị phân trên cổng `443`. Hỗ trợ 3 chế độ `Direct SSH`,
  `Cloud Relay` và `Auto` (dò LAN nhanh `800 ms` rồi tự lùi về POP Relay gần
  nhất).
- **Định tuyến đa POP:** Cả Host và Android đều đo `/v1/ping` RTT tới các POP và
  chọn POP có tổng `RTT(client -> POP) + RTT(host -> POP)` nhỏ nhất (ưu tiên
  `10 ms` cho Home POP của host để tái sử dụng kênh sẵn có).
- **Zero-Trust BYO Host:** `HostKind` chỉ duy nhất `relay_host` (`127.0.0.1:22`
  sau lớp SSH mã hóa E2E); Modex Cloud tuyệt đối không giữ credential provider
  hay chạy VM thay người dùng.

---

## Cách 1: Dùng Community Relay miễn phí (`https://relay.modex.io.vn`)

Modex vận hành sẵn một máy chủ **Community Relay miễn phí** đã cấu hình
`FCM HTTP v1` để bạn kết nối từ xa và nhận thông báo đẩy khi agent chạy xong
hoặc cần duyệt lệnh — không cần thuê VPS hay cấu hình mạng phức tạp.

1. **Cài APK chính chủ** từ [GitHub Releases](https://github.com/warmdev17/modex/releases)
   lên điện thoại Android.
2. **Đăng nhập trên Android:** Mở tab **Tài khoản (Account)** (mặc định trỏ sẵn
   về `https://relay.modex.io.vn`) rồi bấm **Tiếp tục với GitHub**. App sẽ
   tự tạo khóa `Ed25519` ngay trong `AndroidKeyStore` trên điện thoại và chỉ đồng
   bộ public key lên relay.
3. **Liên kết máy tính:** Chạy lệnh dưới đây trên Linux, macOS hoặc Windows (không cần WSL2; dùng `modex-host.exe --login` trên Windows):
   ```sh
   modex-host --login
   ```
   Mở link xác nhận trên trình duyệt (`relay.modex.io.vn`), bật dịch vụ
   relay (`modex-relay.service`,
   `modex-host --relay --relay-config "$HOME/.local/state/modex-phone/relay.json"`,
   hoặc trên Windows là `modex-host.exe --relay --relay-config "%USERPROFILE%\.local\state\modex-phone\relay.json"`),
   sau đó chạm vào tên máy trên Modex Android để vào việc.

### Lưu ý sử dụng hợp lý & thông báo đẩy (FCM)

- **Vì sao APK chính chủ + Community Relay mới có push FCM nền:** FCM token của
  Android bị gắn chặt với Firebase project khi build & ký file APK `dev.modex`
  chính chủ; chỉ máy chủ `modex-cloud` giữ đúng Firebase Service Account tương
  ứng mới bắn được FCM HTTP v1 tới APK đó. Nếu tự host relay bằng APK tải từ
  GitHub, app vẫn nhận thông báo qua WebSocket khi còn kết nối; muốn dùng FCM
  riêng trên server tự host, bạn cần tự biên dịch APK bằng Firebase project riêng.
- **Dịch vụ cộng đồng (Best-effort):** Community Relay miễn phí, **không cam kết
  SLA**, yêu cầu đăng nhập GitHub OAuth và giới hạn nhẹ số máy/tài khoản để
  tránh spam. Relay mù hoàn toàn với dữ liệu SSH của bạn. Nếu cần uptime cam
  kết hoặc tài nguyên riêng, hãy tự host theo Cách 2 dưới đây.

---

## Cách 2: Tự host `modex-cloud` trên VPS riêng

Modex Cloud chỉ gồm một binary Go tĩnh không phụ thuộc thư viện ngoài và một
thư mục trạng thái riêng tư (`/var/lib/modex-cloud`, quyền `0700`/`0600`).

> **Template triển khai 1 lệnh:** Bộ Docker Compose + Caddy
> (`docker-compose.yml`, `Caddyfile`, `Dockerfile`, `.env.example`) và unit
> `modex-cloud.service` siết quyền (chỉ bind loopback) nằm tại
> [`deploy/cloud-relay/`](../../deploy/cloud-relay/README.md).

### 1. Triển khai binary và dịch vụ systemd

Chạy script có sẵn từ máy cá nhân tới bất kỳ VPS Linux `amd64` nào có SSH key
(script tự giữ nguyên các biến môi trường khác trong `/etc/modex-cloud/env`
như OAuth secret hay `MODEX_CLOUD_FCM_CREDENTIALS_FILE`):

- **Chạy sau reverse proxy Caddy / nginx trên VPS** (khuyến nghị):
  ```sh
  VPS_HOST=your.vps.ip VPS_PORT=22 DOMAIN=relay.example.com \
    PLAIN_LISTEN=127.0.0.1:8443 TLS_IP=127.0.0.1 \
    ./scripts/deploy_modex_cloud.sh
  ```
  Sau đó cấu hình Caddy/nginx proxy `https://relay.example.com` ->
  `http://127.0.0.1:8443` kèm header WebSocket (`Upgrade`, `Connection`) và
  `X-Forwarded-For`. Nên xóa/ghi đè các header `CF-Connecting-IP` / `X-Real-IP`
  từ bên ngoài trên reverse proxy (trừ khi chạy qua Cloudflare và bật
  `MODEX_CLOUD_TRUST_CF_CONNECTING_IP="true"`).
- **Chạy trực tiếp chứng chỉ Let's Encrypt trên `:443`:** Đặt `fullchain.pem`
  và `privkey.pem` vào `/var/lib/modex-cloud/certs/` rồi chạy:
  ```sh
  VPS_HOST=your.vps.ip DOMAIN=relay.example.com ./scripts/deploy_modex_cloud.sh
  ```
- **Chỉ dùng IP VPS không cần domain** (tự sinh cert SAN theo IP + in mã pin
  SHA-256 lúc khởi động):
  ```sh
  VPS_HOST=203.0.113.10 TLS_IP=203.0.113.10 ./scripts/deploy_modex_cloud.sh
  ```

### 2. Cấu hình OAuth & siết bảo mật (tùy chọn)

Bổ sung biến môi trường vào `/etc/modex-cloud/env` trên VPS rồi chạy
`systemctl restart modex-cloud`:

```sh
MODEX_GITHUB_CLIENT_ID="github-oauth-client-id"
MODEX_GITHUB_CLIENT_SECRET="github-oauth-client-secret"
# Tùy chọn siết đăng ký & giới hạn tài nguyên:
MODEX_CLOUD_DISABLE_PASSWORD_REGISTRATION="true" # khóa đăng ký email/mật khẩu, giữ login cũ
MODEX_CLOUD_DISABLE_PASSWORD_AUTH="true"         # chỉ cho phép đăng nhập OAuth
MODEX_CLOUD_REQUIRE_VERIFIED_OAUTH_EMAIL="true"  # bắt buộc email đã xác minh khi đăng ký OAuth mới
MODEX_CLOUD_MAX_OWNERS="500"
MODEX_CLOUD_MAX_HOSTS_PER_OWNER="5"
MODEX_CLOUD_MAX_TOKENS_PER_OWNER="24"
MODEX_CLOUD_MAX_WEB_SESSIONS_PER_OWNER="16"
MODEX_CLOUD_MAX_STREAMS_PER_HOST="16"
MODEX_CLOUD_MAX_STREAMS_PER_OWNER="32"
MODEX_CLOUD_MAX_TOTAL_STREAMS="512"
MODEX_CLOUD_MAX_PUSH_SUBS_PER_OWNER="8"
MODEX_CLOUD_CLIENT_IDLE_TIMEOUT="15m"            # tự đóng tunnel idle sau 15 phút (keepalive SSH 15s giữ phiên sống)
MODEX_CLOUD_STREAM_BACKPRESSURE_TIMEOUT="15s"    # ngắt stream tắc quá 15 giây để không kẹt các luồng khác
# Chỉ bật MODEX_CLOUD_TRUST_CF_CONNECTING_IP="true" khi chạy sau Cloudflare.
```

Khi tạo GitHub OAuth App, đặt **Authorization callback URL** là:
`https://relay.example.com/v1/auth/oauth/github/callback`

### 3. Liên kết máy tính & đổi Server URL trên Android

- **Liên kết nhanh (`--login`):** Trên Android, vào **Tài khoản → URL máy chủ**
  và đổi sang `https://relay.example.com`, đăng nhập xong chạy trên máy tính
  (trên Windows dùng đường dẫn `%USERPROFILE%\.local\state\modex-phone\relay.json`):
  ```sh
  modex-host --login --cloud-url https://relay.example.com
  modex-host --relay --relay-config "$HOME/.local/state/modex-phone/relay.json"
  ```
- **Khởi tạo thủ công (`init` không cần trình duyệt cho cá nhân):**
  ```sh
  sudo -u modex-cloud /usr/local/bin/modex-cloud init \
    --state-dir /var/lib/modex-cloud \
    --owner default --host-name "My computer"
  ```
  Dán `host_id` và `host_token` vào `~/.local/state/modex-phone/relay.json`
  (`0600`), rồi kết nối từ **Host settings** chọn **Cloud Relay** hoặc **Auto**.

### 4. Mở rộng đa POP & tự cấp FCM

- **Thêm Edge POP:** Chạy thêm VPS với `--mode=edge --pop-id pop-sg-1 --region ap-southeast --public-url https://sg.relay.example.com` và khai báo vào `--extra-pops-file` trên node control.
- **FCM cho server tự host:** Muốn bật FCM HTTP v1 trên máy chủ riêng, hãy tự
  build APK Android kèm file `google-services.json` của Firebase project riêng
  và cấu hình `MODEX_CLOUD_FCM_CREDENTIALS_FILE=/etc/modex-cloud/firebase-sa.json`
  cho `modex-cloud serve`.
