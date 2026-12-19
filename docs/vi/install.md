# Cài đặt Modex (Prebuilt & Dịch vụ Host)

[English](../install.md) · **Tiếng Việt**

Modex là phần mềm mã nguồn mở tự do theo giấy phép GNU AGPLv3 ([LICENSE](../../LICENSE)); thông báo mã nguồn bên thứ ba nằm trong `docs/licenses/`. Quy trình phát hành tạo các bản pre-release theo phiên bản (`v0.1.0-dev.*`).

## Android

Tải `modex-VERSION.apk` và `SHA256SUMS.txt` (hoặc `checksums.txt`) từ cùng một GitHub Release, kiểm tra checksum rồi cài đè trực tiếp. Các bản release dùng chung khóa ký; **bản debug có chữ ký khác và không thể cài đè lên release**. Hãy sao lưu profile/khóa nếu định gỡ cài đặt thủ công (lịch sử phiên của Codex/Claude/OpenCode/Antigravity vẫn nằm trên máy host).

## Kết nối từ điện thoại (Quét QR SSH trực tiếp, Community Relay miễn phí, hoặc Tự host)

- **Ghép nối SSH trực tiếp / Tailscale bằng QR (Không qua Cloud):** Chạy `modex pair` trên máy tính (Linux, macOS hoặc Windows), rồi mở **Thêm máy chủ -> Quét QR** (hoặc nút **Ghép nối bằng mã QR** khi danh sách trống) trên Android. Lệnh tạo mã QR trên terminal chứa IP LAN/Tailscale, cổng SSH, username, dấu vân tay máy chủ `SHA256:...` cùng endpoint trao đổi public key qua TLS ghim sẵn tạm thời; điện thoại tự tạo cặp khóa Ed25519 cục bộ và **tuyệt đối không đặt khóa riêng tư trong mã QR** (hỗ trợ `--no-exchange`, dán URI ghép nối hoặc nhập tay đầy đủ).
- **SSH trực tiếp (Thủ công):** Nhập IP/hostname, SSH username, host fingerprint SHA-256 và private key Ed25519 ngay trong **Host settings** trên Android.
- **Community Relay miễn phí (`https://relay.modex.io.vn`):** Cấu hình sẵn trong APK chính thức để xuyên NAT/4G và nhận push FCM không cần thuê VPS — đăng nhập GitHub ở tab **Account** trên điện thoại rồi chạy `modex-host --login` trên máy tính.
- **Tự host `modex-cloud`:** Triển khai relay riêng lên VPS của bạn và đổi **Server URL** ở tab **Account**. Xem [Modex Cloud Relay](modex-cloud-relay.md).

## Linux và macOS

Cài sẵn ít nhất một coding agent CLI bạn muốn dùng (`codex`, `claude`, `opencode`, hoặc `agy`) và SSH server cho user thường (nếu dùng Direct SSH). Không cần Go, Make, Python hay Node để cài binary dựng sẵn.

Cài nhanh 1 dòng (tự chọn bản release mới nhất khớp OS/CPU và kiểm tra SHA-256 trước khi ghi vào `~/.local/bin`):

```sh
curl -fsSL https://modex.io.vn/install.sh | sh
```

Hoặc tải về đọc trước / ghim phiên bản cụ thể:

```sh
curl -fsSL https://modex.io.vn/install.sh -o install.sh
less install.sh
sh install.sh --version v0.1.0-dev.106
# Tùy chọn: --prefix /duong/dan/tuyet/doi/toi/bin

modex doctor
modex service install --workspace /duong/dan/tuyet/doi/du-an
modex service start
modex service status
```

Script hỗ trợ Linux/macOS `amd64`/`arm64`, kiểm tra checksum bằng `sha256sum` hoặc `shasum -a 256` với `checksums.txt` (hoặc fallback sang `SHA256SUMS.txt`), thay file atomically nhưng **không tự động restart** service đang chạy (chạy `modex service reload` sau khi nâng cấp). Các gói `.deb`/`.rpm` trên Linux đặt binary vào `/usr/bin/modex` và `/usr/bin/modex-host`.

## Windows (Native 10/11 — Không cần WSL2)

Windows 10 (1803+) và Windows 11 (`amd64`/`arm64`) chạy trực tiếp không cần WSL2 hay quyền Administrator. Cài 1 dòng trong PowerShell (tự kiểm tra SHA-256, tráo file an toàn kiểu rename-aside `*.old.*` không làm gián đoạn supervisor đang chạy, và tự thêm `%USERPROFILE%\.local\bin` vào User `PATH`):

```powershell
irm https://modex.io.vn/install.ps1 | iex
modex doctor
modex service install --workspace C:\Users\you\workspace
modex service start
modex service status
```

Tùy chọn khi tải script chạy riêng: `-Version v0.1.0-dev.106`, `-Prefix C:\duong\dan` (cài file thực thi vào `C:\duong\dan\bin`), `-SkipPath`. Có thể tự build từ mã nguồn bằng `powershell -ExecutionPolicy Bypass -File scripts\build.ps1`.

- **Dịch vụ theo user (zero UAC):** Đăng ký Scheduled Task `\ModexHost` chạy `--service-watch` trong Win32 Job Object và lưu state riêng tại `%USERPROFILE%\.local\state\modex-phone` với NTFS DACL chủ sở hữu + `LockFileEx`. `modex service reload` xả phiên an toàn rồi tráo binary (`exit 75`).
- **Windows OpenSSH Server:** Nếu tài khoản Windows nằm trong nhóm `Administrators`, OpenSSH đọc `%PROGRAMDATA%\ssh\administrators_authorized_keys` (trừ khi bạn bỏ block `Match Group administrators` trong `sshd_config`). Kết nối host Windows từ Android cần Modex `v0.1.0-dev.91` trở lên.
- **Desktop CLI (`modex cli`):** Hỗ trợ trực tiếp PowerShell / Windows Terminal (kèm `--native` cho Claude Code).

## Modex TUI, CLI Script Hóa & Ứng dụng Desktop đa nền tảng

- **Web UI tự cấp (`modex ui`):** Các bản build `modex` phát hành sẵn đã nhúng trực tiếp Web UI (`-tags embed_webui`). Chạy `modex ui` trên Linux, macOS hoặc Windows không cần tải thêm asset ngoài (cờ `--assets-dir` hoặc thư mục `~/.local/share/modex/ui` vẫn ghi đè bản nhúng khi cần).
- **Ứng dụng Tauri v2 Desktop (`modex-desktop`):** Tải bộ cài cùng tệp `checksums.txt` trong cùng GitHub Release:
  - **Linux (`x86_64`):** `modex-desktop_VERSION_linux_amd64.deb`, `modex-desktop_VERSION_linux_amd64.rpm`, hoặc bản portable `modex-desktop_VERSION_linux_amd64.tar.gz`. Gói Linux cài `/usr/bin/modex-desktop` và sidecar `/usr/bin/modex-bridge` dưới tên gói `modex-desktop`, hoàn toàn không xung đột với `modex` / `modex-host`.
  - **macOS (`Apple Silicon`):** `modex-desktop_VERSION_darwin_arm64.dmg` (ký ad-hoc / chưa công chứng Apple).
  - **Windows (`x64`):** `modex-desktop_VERSION_windows_amd64-setup.exe` (trình cài NSIS, chưa ký Authenticode).

Để tự build Web UI + Desktop + `modex` tự cấp từ mã nguồn (cần Go 1.23+, Node.js + pnpm và toolchain Rust/Tauri):

```sh
# TUI không viền & CLI xuất JSON cho automation
modex
modex sessions list --json
modex worktrees list --json
modex term list --json

# Build Web UI và nhúng trực tiếp vào modex CLI
pnpm --dir desktop install --frozen-lockfile
pnpm --dir desktop build
python3 scripts/stage_webui_assets.py --source desktop/dist --dest internal/webui/dist
go build -tags embed_webui -o ~/.local/bin/modex ./cmd/modex

# Tùy chọn: build shell Tauri v2 Desktop không tạo bộ cài
pnpm --dir desktop tauri build --no-bundle
```

Sau khi build, chạy `modex ui` để mở Web Cockpit qua `127.0.0.1` hoặc chạy thẳng `desktop/src-tauri/target/release/modex-desktop` nối vào supervisor `modex-host` đang chạy sẵn (hoặc kết nối qua Direct SSH / Cloud Relay). Cả `modex` TUI (hỗ trợ `modex --host <id|name>`) và `modex-desktop` dùng chung thư mục `~/.config/modex/` (`config.json` cho theme/accent/thông báo, `tui.json`, `desktop.json`, và `snippets.json` đồng bộ `/snip`).

## Chẩn đoán môi trường (`modex doctor`)

Chạy `modex doctor` ngay sau khi cài đặt hoặc khi cần kiểm tra cấu hình. Mọi bước kiểm tra đều **read-only** và **không bao giờ in token, private key hay nội dung `authorized_keys`**:

```sh
modex doctor                 # Báo cáo dễ đọc kèm gợi ý sửa lỗi
modex doctor --json          # Xuất JSON cho script/tự động hóa
modex doctor --no-network    # Bỏ qua bước ping HTTPS tới Cloud Relay
```

Hỗ trợ các cờ `--state-dir`, `--host-binary`, `--relay-config`, `--cloud-url`, `--workspace`, `--codex`, `--claude`, `--opencode`, `--agy`, `--timeout`. Lệnh sẽ kiểm tra:
- Khớp phiên bản `modex` / `modex-host` và `PATH`.
- Quyền riêng tư thư mục state (`0700` / NTFS DACL), trạng thái systemd/LaunchAgent/`\ModexHost` và phát hiện supervisor đang chạy bản cũ cần `modex service reload`.
- Cổng `sshd` nội bộ, SHA-256 SSH host fingerprint, số lượng key & quyền `.ssh/authorized_keys` (kèm nhắc nhở `administrators_authorized_keys` trên Windows).
- Cấu hình `relay.json` và độ trễ `/v1/ping` (tự `SKIP` khi chưa liên kết relay để không báo lỗi giả cho người chỉ dùng Direct SSH).
- Mức sẵn sàng thực sự (đã cài + đã đăng nhập/có provider) của **Codex**, **Claude Code**, **OpenCode 2.4+**, và **Antigravity ACP**. Mã thoát `0` khi không có check nào `FAIL`.
