<p align="center">
  <a href="README.md">English</a> · <strong><a href="README.vi.md">Tiếng Việt</a></strong> · <a href="https://modex.io.vn/">Trang giới thiệu</a>
</p>

<p align="center"><strong>Modex</strong></p>
<h1 align="center">Điều khiển coding agent xuyên điện thoại, terminal và desktop.</h1>
<p align="center">Hệ thống Zero-Trust điều khiển Codex, Claude Code, OpenCode và Antigravity chạy ngay trên máy bạn qua Android native, Bubble Tea TUI &amp; CLI xuất JSON, hoặc Modex Desktop (Tauri v2) / Web UI — đồng bộ trực tiếp qua SSH hoặc Cloud Relay tự host.</p>

<p align="center">
  <a href="https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.98"><img alt="Bản xem trước mới nhất" src="https://img.shields.io/badge/preview-v0.1.0--dev.98-89b4fa?labelColor=1e1e2e"></a>
  <a href="LICENSE"><img alt="Giấy phép: AGPL-3.0" src="https://img.shields.io/badge/License-AGPL--3.0-cba6f7?labelColor=1e1e2e"></a>
  <a href="https://github.com/warmdev17/modex/actions/workflows/verify.yml"><img alt="CI" src="https://github.com/warmdev17/modex/actions/workflows/verify.yml/badge.svg"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Codex 100%" src="https://img.shields.io/badge/Codex-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Claude Code 100%" src="https://img.shields.io/badge/Claude%20Code-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="OpenCode 100%" src="https://img.shields.io/badge/OpenCode-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Antigravity 100%" src="https://img.shields.io/badge/Antigravity-100%25-a6e3a1?labelColor=1e1e2e"></a>
</p>

> **Bản phát triển xem trước (`AGPL-3.0`).** Modex đang được hoàn thiện nhanh theo chu kỳ bản preview `0.1.0-dev.*`.

## Ảnh giao diện thực tế

| Tự bật Live App & link Chat | Chạm soi Tap-to-Inspect | Khoanh vùng sửa UI + Bắt lỗi | Multi-Agent Orchestrator |
| :---: | :---: | :---: | :---: |
| <img src="site/assets/screens/preview_chat_card.png" width="185" alt="Thẻ Auto-Open dev server trong chat Modex"> | <img src="site/assets/screens/preview_inspect_mobile.png" width="185" alt="Tap-to-Inspect đang khoanh sáng component trên màn hình Mobile"> | <img src="site/assets/screens/preview_annotate.png" width="185" alt="Khoanh vùng gửi ghi chú cùng lỗi Console và Network 5xx"> | <img src="site/assets/screens/orchestrator_timeline.png" width="185" alt="Timeline Multi-Agent Orchestrator chéo provider"> |

## Điểm khác biệt của Modex

Thay vì căng mắt gõ lệnh qua terminal tí hon hay đứt mạch khi chuyển từ điện thoại sang máy tính, Modex gom tất cả vào chung một giao diện chuẩn Catppuccin Mocha ([DESIGN.md](DESIGN.md)) xuyên Android Jetpack Compose, Bubble Tea TUI &amp; CLI script hóa (`modex`), và Desktop Tauri v2 / Web UI (`modex-desktop` / `modex ui`), nối cùng một daemon `modex-host` trên Linux, macOS hoặc Windows 10/11 native (WSL2 là tùy chọn):

- **Zero-Trust BYO Host:** Phiên đăng nhập OAuth của provider, CLI agent, API key và mã nguồn nằm tuyệt đối trên máy bạn. Ngay cả khi đi qua [Modex Cloud Relay](docs/vi/modex-cloud-relay.md), kết nối SSH vẫn mã hóa đầu-cuối từ Android tới `modex-host` — relay chỉ chuyển tiếp byte mù và Modex không bao giờ lưu tài khoản provider hay chạy VM đám mây hộ người dùng.
- **TUI, CLI Script Hóa &amp; Desktop Cockpit đồng bộ live (`main`):** Điều khiển cùng phiên chat từ Android, terminal (`modex` TUI không viền + CLI `--json` cho `sessions`, `worktrees`, `workers`, `term`, `events`), hoặc trình duyệt/app desktop (`modex ui` / `modex-desktop`) với đồng bộ `threads/updated` hai chiều, parity thao tác đa tài khoản/Orchestrator/Git/Checkpoint, menu chọn model/effort dạng thác có logo SVG chuẩn, bước chạy `Vibe`/`Tech` gập gọn, skeleton tải mượt và terminal `@xterm/xterm` ngay trong app.
- **Vibe Code Studio:** Tự dò cổng dev server thuộc dự án, đẩy thẻ `Open` 1 chạm, mở trực tiếp địa chỉ `localhost` vào WebView qua đường hầm SSH `direct-tcpip` (chế độ `Mobile` và `Desktop 1280px` thực), soi file nguồn &amp; số dòng bằng **Tap-to-Inspect** không JS bridge, gom lỗi Network `4xx`/`5xx` + Console đã che secret, và **khoanh vùng + nói giọng nói** gửi thẳng vào agent.
- **Multi-Agent Orchestrator:** Điều phối quy trình 4 vai trò (`Planner`, `Implementer`, `Reviewer`, `Deployer`) chéo giữa Codex, Claude Code, OpenCode và Antigravity ngay trên máy bạn, với Git worktree cô lập, tái sử dụng luồng ấm (warm-thread) tiết kiệm token, diff theo cây thay đổi, ngưỡng token, checkpoint theo mục tiêu và chat nối lượt (`Direct` / `Re-plan`).
- **Kết nối bền bỉ &amp; UX hoàn thiện:** SSH trực tiếp (`LAN`/`Tailscale`), Cloud Relay Multi-POP tự host (`Auto` dò LAN 800ms), bàn giao cùng thiết bị `&lt;50ms` qua `MODEX_CLIENT_ID` khi đổi 5G/Wi-Fi, thông báo đẩy FCM HTTP v1 chỉ gửi metadata kèm **Trả lời trực tiếp trên thông báo OS**, **19 theme Sáng/Tối &amp; 9 màu Accent**, màn hình chào mừng phân luồng **Vibe Code vs. Kỹ thuật**, **Ngăn kéo phiên bên phải** rộng 100% đối xứng bằng thao tác vuốt `120Hz`, **Checkpoint &amp; Undo** bằng shadow Git độc lập, nén ảnh/video thông minh trên điện thoại và tô màu syntax `O(N)` cho 18+ ngôn ngữ.

## Tải xuống

Tải file APK đã ký cho Android 8.0+ (`dev.modex`) và binary host dựng sẵn (`modex`, `modex-host`, `modex-cloud`) tại [GitHub pre-release v0.1.0-dev.98](https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.98), hoặc xem [trang giới thiệu tương tác](https://modex.io.vn/).

> **Ghi chú giữa bản pre-release và `main`:** Bản phát hành `v0.1.0-dev.98` đóng gói sẵn APK Android và bộ binary host CLI/service. Bộ Bubble Tea TUI mới, CLI điều phối `--json` (`sessions`, `worktrees`, `workers`, `term`, `events`), Web cockpit `modex ui` và app desktop Tauri v2 `modex-desktop` hiện đã có trên nhánh `main` (tự build từ mã nguồn trước đợt phát hành kế tiếp; xem [Hướng dẫn cài đặt](docs/vi/install.md)).

## Bắt đầu nhanh

Cài nhanh bộ thực thi host chỉ với một dòng lệnh trên Linux, macOS hoặc Windows 10/11 native (WSL2 là tùy chọn), kiểm tra môi trường rồi khởi chạy dịch vụ supervisor:

```sh
# Linux / macOS
curl -fsSL https://modex.io.vn/install.sh | sh
modex doctor
modex service install --workspace /absolute/path/to/project
modex service start
```

```powershell
# Windows 10/11 native (PowerShell)
irm https://modex.io.vn/install.ps1 | iex
modex doctor
modex service install --workspace C:\duong\dan\project
modex service start
```

Muốn tự biên dịch bản mới nhất trên `main` từ mã nguồn (Go `1.23+`, thêm Node/`pnpm` và Rust cho Web UI &amp; `modex-desktop`), chạy `./scripts/build.sh` (POSIX) hoặc `scripts\build.ps1` (Windows), xem [Hướng dẫn cài đặt](docs/vi/install.md) để build Web UI / Tauri và dùng `modex service reload` để nâng cấp không rớt lượt đang chạy.

Mở các giao diện đa thiết bị ngay trên máy host (`main`):

```sh
modex                          # Bubble Tea TUI không viền (terminal tương tác)
modex ui                       # Web Cockpit chạy trình duyệt cục bộ (hoặc mở modex-desktop)
modex sessions list --json     # CLI xuất JSON cho script (thêm: worktrees, workers, term, events)
```

Cấu hình đăng nhập CLI cho agent (`codex`, `claude`, `opencode`, `agy`), sau đó ghép nối điện thoại qua LAN hoặc Tailscale chỉ với một lần quét bằng `modex pair` (mã QR tuyệt đối không chứa khóa riêng tư; Android tự tạo cặp khóa Ed25519 cục bộ và đăng ký khóa công khai qua TLS ghim sẵn):

```sh
modex pair
```

Hoặc kiểm tra fingerprint SHA256 trực tiếp trên host trước khi nhập thủ công trên ứng dụng Android:

```sh
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256
```

Xem [hướng dẫn cài đặt](docs/vi/install.md), [ghi chú kết nối Android](docs/mobile-development.md) và [hướng dẫn Community Relay miễn phí & tự host](docs/vi/modex-cloud-relay.md).

## Cách hoạt động

```mermaid
flowchart LR
  A1["Ứng dụng Android (CHAT · ORCHESTRATOR · STUDIO)"] -->|"SSH trực tiếp hoặc Cloud Relay E2E (WSS + direct-tcpip)"| B["modex-host (Multi-Client Event Hub · PTY Broker · Worktrees/Workers · Orchestrator · Checkpoints · Preview Tunnel)"]
  A2["Modex Desktop & Web UI (modex-desktop · modex ui)"] -->|"Bridge HTTP/WS loopback -> Multi-Client Hub"| B
  A3["Modex TUI & JSON CLI (modex)"] -->|"Socket Unix/Pipe cục bộ -> Multi-Client Hub"| B
  B --> C["Adapter Runtime cắm rút (Codex · Claude Code · OpenCode · Antigravity)"]
  C --> D["Tài khoản CLI, Workspace & Dev Server loopback trên máy bạn"]
```

`modex-host` giữ nhật ký sự kiện giới hạn qua mọi lần rớt mạng và phân phối đồng thời `threads/updated` cùng sự kiện chạy tới Android, Desktop/Web UI và CLI/TUI nên lượt agent vẫn chạy tiếp dù điện thoại tắt màn hình hay cập nhật app. Thông báo đẩy FCM chỉ chứa định danh metadata, toàn bộ nội dung chat thật chỉ tải qua kênh SSH đã xác thực.

## Hỗ trợ runtime

| Runtime | Mức độ | Điểm nổi bật |
| --- | :---: | --- |
| **Codex** | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Đường tích hợp chuẩn: streaming, chọn model/effort, live steer, đính kèm, approval & form, plan mode, permission profiles, context & quota, subagent, skills/plugins, Goal có cấu trúc, `modex cli`, đồng bộ phiên ngoài và Checkpoints. |
| **Claude Code** (`claude`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | `stream-json` hai chiều + đọc JSONL `~/.claude/projects`, nhảy prompt O(1), effort `low`–`max`, `turn/steer` kèm file & đổi model, diff `Edit`/`Write`, phê duyệt `can_use_tool` & `AskUserQuestion`, hạn mức OAuth 5h/7d, `cc-sub:` live và `modex cli` (`--native` Ink TUI). |
| **OpenCode** (`2.4+`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Streaming, nhảy prompt O(1), override `variants` khi steer, permission profiles `Permission.Ruleset`, đổi primary agent, `oc-sub:` đồng bộ trạng thái chạy, đồng bộ `opencode serve --service` và `modex cli`. |
| **Antigravity** (`agy`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Chọn model/suy nghĩ/chế độ + bộ chọn Orchestrator Planner/Executor, multi-steer, đính kèm đa phương tiện audio/video/PDF/ảnh gốc, diff phê duyệt nội tuyến & nhãn auto-review, `session/fork` gốc (kèm rẽ nhánh từ từng tin nhắn) & `session/close`, `agy usage --json` + `turnUsage`, `agy-sub:`, `modex cli` và đồng bộ transcript. |

<sub>Tỷ lệ `%` đo trên hợp đồng 15 năng lực cốt lõi của Modex; xem chi tiết tại [hỗ trợ agent](docs/vi/agents.md).</sub>

## Kiến trúc Zero-Trust BYO Host & Cloud Relay

Modex hoàn toàn miễn phí và mã nguồn mở theo GNU AGPLv3, không chia gói trả phí hay giới hạn tính năng:

- **Đầy đủ tính năng trên phần cứng của bạn:** Cả 4 runtime agent, Vibe Code Studio, Checkpoints và Multi-Agent Orchestrator cục bộ đều chạy trực tiếp trên máy cá nhân hoặc VPS tự quản của bạn mà không bị khóa theo gói.
- **SSH trực tiếp, Community Relay miễn phí hoặc Tự host:** Kết nối thẳng qua LAN/Tailscale SSH, dùng ngay **Community Relay miễn phí** (`https://relay.modex.io.vn`, đăng nhập GitHub OAuth + sẵn thông báo đẩy FCM), hoặc tự dựng [Modex Cloud Relay](docs/vi/modex-cloud-relay.md) trên VPS riêng và đổi **URL máy chủ** trong app.
- **Không chạy Cloud giữ hộ tài khoản:** Modex chủ trương không bán VM đám mây giữ hộ OAuth/API key của nhà cung cấp — toàn bộ credential nằm trên phần cứng của chính bạn.

## So sánh các dự án cùng nhóm

Bảng tổng hợp đối chiếu tính năng công khai tại ngày **2026-12-17**:

| Dự án | Điểm nổi bật | Khác biệt với Modex |
| --- | --- | --- |
| [Orca](https://orca.dev) | Desktop ADE mã nguồn mở (MIT) chạy nhiều worktree song song kèm **Orca Mobile** (iOS/Android), ghép QR E2E, push báo idle và remote VM. | Orca Mobile chiếu gương trực tiếp màn terminal/PTY kèm hàng phím `Ctrl`/`Alt`/`Ctrl-C`; Modex kết hợp giao diện Jetpack Compose trên điện thoại (có Vibe Code Studio khoanh UI), Bubble Tea TUI không viền, CLI `--json`, Desktop Tauri v2 / Web UI và Cloud Relay multi-POP tự host. |
| [T3 Code](https://github.com/pingdotgg/t3code) | Control plane trên desktop, web và mobile với worktree, review Git và giao việc chéo agent. | Hệ sinh thái hub đa nền tảng rộng; Modex giữ hướng mobile-first thuần SSH không khóa tài khoản tập trung. |
| [Happy](https://github.com/slopus/happy) | Client mobile/web/desktop, relay mã hóa, push notification và phiên nhiều người. | Chung hướng relay mã hóa cho mobile; Modex bổ sung tunnel preview `direct-tcpip` & Tap-to-Inspect khoanh sửa giao diện. |
| [Sesori](https://github.com/sesori-ai/sesori_apps_monorepo) | Điều khiển iOS/Android, relay mã hóa, diff, worktree, xem subagent và cài runtime quản lý. | Hỗ trợ nhiều agent với cài đặt quản lý; Modex giữ mọi credential và bản cài agent thuần cục bộ trên máy chủ của user. |
| [OpenCode Mobile](https://github.com/alvarolorentedev/opencode-mobile) | Ứng dụng đồng hành iOS/Android kết nối thẳng server OpenCode tự host. | Chỉ phục vụ OpenCode; Modex thống nhất 4 runtime + Orchestrator chéo provider qua một host supervisor có journal. |
| [AndCode](https://github.com/yuga-hashimoto/and-code) | Chạy agent trực tiếp trên Android bằng PRoot không cần PC, kèm chế độ remote OpenCode. | Tối ưu chạy on-device trên điện thoại; Modex đẩy việc build nặng, trình duyệt và worktree về workstation/server. |
| [MobileFlow](https://github.com/cwx2/mobile-flow) | Client điện thoại + desktop agent với terminal, Git, local preview và relay tunnel. | Thiên về ACP + terminal; Modex có adapter chuyên sâu cho 4 runtime, shadow-Git Undo và điều phối DAG nhiều agent. |

## Tài liệu

- [Kiến trúc](docs/vi/architecture.md) · [Hỗ trợ agent](docs/vi/agents.md) · [Modex Cloud Relay](docs/vi/modex-cloud-relay.md)
- [Trạng thái hiện tại](docs/vi/status.md) · [Lộ trình](docs/vi/roadmap.md) · [Tất cả tài liệu](docs/vi/README.md)
- [Cài đặt](docs/vi/install.md) · [Ghi chú thiết kế](docs/design.md) · [Quy trình phát hành](docs/releasing.md)

## Giấy phép, bảo mật & đóng góp

- **Giấy phép:** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)
- **Bảo mật:** Đọc mô hình Zero-Trust và kênh báo lỗ hổng riêng tư tại [SECURITY.md](SECURITY.md)
- **Đóng góp:** Xem hướng dẫn chạy test Go/Android/Python và quy chuẩn PR tại [CONTRIBUTING.md](CONTRIBUTING.md)
