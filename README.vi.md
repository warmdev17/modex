<p align="center">
  <a href="README.md">English</a> · <strong><a href="README.vi.md">Tiếng Việt</a></strong> · <a href="https://modex.io.vn/">Trang giới thiệu</a>
</p>

<p align="center"><img src="site/assets/icons/modex-mark.svg" width="64" height="64" alt="Modex"></p>
<h1 align="center">Điều khiển coding agent xuyên điện thoại, terminal và desktop.</h1>
<p align="center">Hệ thống Zero-Trust điều khiển Codex, Claude Code, OpenCode và Antigravity chạy ngay trên máy bạn qua Android native, Bubble Tea TUI &amp; CLI xuất JSON, hoặc Modex Desktop (Tauri v2) — đồng bộ trực tiếp qua SSH hoặc Cloud Relay tự host.</p>

<p align="center">
  <a href="https://github.com/warmdev17/modex/releases/tag/v0.2.0-beta.1"><img alt="Public Beta" src="https://img.shields.io/badge/beta-v0.2.0--beta.1-89b4fa?labelColor=1e1e2e"></a>
  <a href="LICENSE"><img alt="Giấy phép: AGPL-3.0" src="https://img.shields.io/badge/License-AGPL--3.0-cba6f7?labelColor=1e1e2e"></a>
  <a href="https://github.com/warmdev17/modex/actions/workflows/verify.yml"><img alt="CI" src="https://github.com/warmdev17/modex/actions/workflows/verify.yml/badge.svg"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Codex 100%" src="https://img.shields.io/badge/Codex-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Claude Code 100%" src="https://img.shields.io/badge/Claude%20Code-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="OpenCode 100%" src="https://img.shields.io/badge/OpenCode-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Antigravity 100%" src="https://img.shields.io/badge/Antigravity-100%25-a6e3a1?labelColor=1e1e2e"></a>
</p>

> **Public Beta (`AGPL-3.0`).** Modex `v0.2.0-beta.1` đánh dấu bước chuyển từ chuỗi bản preview `0.1.0-dev.*` sang bản Public Beta đồng bộ giao diện Liquid Glass trên Android, Desktop, Horizon TUI và Cloud Relay.

## Ảnh giao diện thực tế

| Android Liquid Glass | Computer Use v3 &amp; `@tab` | Desktop Diff &amp; Stage hunk | Horizon TUI &amp; Cloud Relay |
| :---: | :---: | :---: | :---: |
| <img src="site/assets/screens/android_glass_chat_dark.png" width="185" alt="Modex Android Liquid Glass nền tối"> | <img src="site/assets/screens/desktop_glass_computer_use.png" width="230" alt="Modex Desktop Computer Use v3 trực tiếp qua Chrome Companion kèm Take Over và Panic Stop"> | <img src="site/assets/screens/desktop_glass_diff.png" width="230" alt="Modex Desktop Git diff Unified kèm stage từng hunk và commit DCO"> | <img src="site/assets/screens/tui_horizon_prompts.png" width="230" alt="Horizon TUI nhảy prompt toàn phiên Ctrl+G và lệnh /computer"> |

## Điểm khác biệt của Modex

Thay vì căng mắt gõ lệnh qua terminal tí hon hay đứt mạch khi chuyển từ điện thoại sang máy tính, Modex gom tất cả vào chung một giao diện chuẩn Catppuccin Mocha ([DESIGN.md](DESIGN.md)) xuyên Android Jetpack Compose, Bubble Tea TUI &amp; CLI script hóa (`modex`), và Desktop Tauri v2 (`modex-desktop`), nối cùng một daemon `modex-host` trên Linux, macOS hoặc Windows 10/11 native (WSL2 là tùy chọn):

- **Zero-Trust BYO Host:** Phiên đăng nhập OAuth của provider, CLI agent, API key và mã nguồn nằm tuyệt đối trên máy bạn. Ngay cả khi đi qua [Modex Cloud Relay](docs/vi/modex-cloud-relay.md), kết nối SSH vẫn mã hóa đầu-cuối từ Android tới `modex-host` — relay chỉ chuyển tiếp byte mù và Modex không bao giờ lưu tài khoản provider hay chạy VM đám mây hộ người dùng.
- **Horizon TUI, CLI Script Hóa &amp; Desktop Cockpit đồng bộ live:** Điều khiển cùng phiên chat từ Android, terminal (`modex` TUI Horizon Surface với thanh agent cache 0ms, overlay kính trong suốt, vạch Horizon Light Beam, `/files`/`/view`/`/edit` kèm link tệp OSC 8 bấm trực tiếp &amp; mở `$EDITOR`, `/resume`, `/checkpoints`, tìm kiếm `Ctrl+F`, nhảy prompt toàn phiên `Ctrl+G`/`/prompts`, `/computer [status|stop|reload-ext]`, đổi tên/xóa `/sessions`, chuyển đa host SSH/Relay `/hosts` + `--host`, `/workspace`, `/model default` &amp; `/agent default`, `/snip` đồng bộ, `Vibe`/`Tech`, `/settings` + CLI `--json` cho `sessions`, `worktrees`, `workers`, `term`, `events`), hoặc ứng dụng desktop (`modex-desktop` đa hệ điều hành với gói bundle tách nhỏ dưới `375 kB`, giao diện Glassy thanh thoát đi kèm modal/overlay đục rõ nét, tìm kiếm xuyên phiên `Ctrl+Shift+F` chuẩn hóa tiếng Việt, Markdown IDE có Callout/`<details>`/sao chép bảng `Copy MD` &amp; `Copy CSV`, Git diff `Unified | Split` tô theo từng từ &amp; phím tắt `j`/`k` `[`/`]` + `"Draft commit with Agent"`, `/snip` v2 có biến động &amp; ghim, đánh dấu tin nhắn `★`, biểu đồ Session Insights v2 SVG &amp; tóm tắt Markdown, bảng tra cứu phím tắt, `SplitChatPane` đồng bộ (`Ctrl+\`), khay hệ thống &amp; `close_to_tray`, single-instance, hộp thoại gốc &amp; deep link `modex://`, điều khiển/log local host &amp; ghép nối QR điện thoại, bố cục 3 cột chuẩn Android bật/tắt linh hoạt, pane xem file bên phải kèm link `file://` bấm mở &amp; `Open in Editor`, ô nhập mượt cho bộ gõ tiếng Việt, 45 icon `ChatGlyph`, Settings đầy đủ, phím tắt tùy biến, `/snip` xếp hạng chính xác &amp; hỗ trợ đối số nhiều dòng, Live Preview Studio, menu model/effort SVG, streaming mượt adaptive, shimmer skeleton và terminal `@xterm/xterm`).
- **Vibe Code Studio (Android &amp; Desktop):** Tự dò cổng dev server thuộc dự án, đẩy thẻ `Open` 1 chạm, mở trực tiếp địa chỉ `localhost` qua đường hầm SSH `direct-tcpip` (chế độ `Mobile` và `Desktop 1280px` thực), soi file nguồn &amp; số dòng bằng **Tap-to-Inspect** không JS bridge, gom lỗi Network `4xx`/`5xx` + Console đã che secret, và **khoanh vùng + nói giọng nói** gửi thẳng vào agent.
- **Multi-Agent Orchestrator hạng nhất:** Điều phối quy trình 4 vai trò (`Planner`, `Implementer`, `Reviewer`, `Deployer`) chéo giữa Codex, Claude Code, OpenCode và Antigravity ngay trên máy bạn dưới dạng hội thoại và màn hình riêng xuyên Android, Desktop/Web UI và CLI/TUI, với cổng duyệt plan/deploy/budget, Git worktree cô lập, tái sử dụng luồng ấm, diff theo cây thay đổi và chat nối lượt (`Direct` / `Re-plan`).
- **Computer Use v3 &amp; Chrome Companion (`v0.3.0`) chuẩn Zero-Trust:** Hỗ trợ native `AF_UNIX` IPC, browser bridge &amp; đăng ký Windows `HKCU` Native Messaging không cần UAC trên Linux, macOS và Windows 10/11 (Virtual Desktop Sandbox giữ Linux-only), trình duyệt CDP nội bộ lưu phiên và **Modex Browser Companion `v0.3.0`** (ID cố định `hcigamnkpkhfdhjkeneogiapeobdceip`, không mở cổng TCP debug), kèm push stream CDP `Page.startScreencast`, JPEG zero-redecode, bộ chụp `ffmpeg` MJPEG Linux bền bỉ, `browser_batch` (1–8 bước), `browser_type(submit=true)`, DOM delta an toàn ref, chờ SPA theo sự kiện (lọc `<script>` bằng `innerText`), tự chuyển hướng tab bị hạn chế qua `tabs.update`, nút **Reload extension** từ xa, tùy chọn `detach`/`close` cho tab Chrome, kết nối trình duyệt &amp; MCP 1 chạm, chip `@tab:` gọn sạch, **Share &amp; View** chủ động, preview web khoanh vùng theo đúng phiên trong chat (`148dp`/`148px`) &amp; filmstrip 4 bước, snapshot xuyên Shadow DOM/iframe, soi `browser_network` ẩn header/body/secret, **Domain Guard &amp; Auto-Takeover**, tự nhả quyền Chrome khi xong lượt và **Point-to-Prompt Element Picker**.
- **Lịch sử lượt nén 3 tầng &amp; nhảy prompt toàn phiên:** Phân trang theo nguyên lượt (`view="compact"`, nạp lười `threads/turn_activity`, chỉ mục `prompt_index` toàn phiên, nhảy hai chiều `turn:<N>` / `after_cursor`, và `history_revision` cấu trúc nhanh) cùng mục `PROJECTS` thu gọn được &amp; nút `Collapse all` xuyên Android và Desktop.
- **Tách Engine/Gateway Wave 3, Cấu hình hợp nhất &amp; UX hoàn thiện:** Tiến trình `--engine` bền bỉ tách khỏi Gateway tráo nóng (`modex service reload --gateway` giữ nguyên lượt chạy và TUI đang bám), SSH trực tiếp (`LAN`/`Tailscale`), Cloud Relay Multi-POP tự host (`Auto` dò LAN 800ms), bàn giao `&lt;50ms` qua `MODEX_CLIENT_ID`, keepalive thích ứng &amp; tự ngủ kết nối nền khi rảnh 3 phút trên Android để tiết kiệm pin, cấu hình hợp nhất `~/.config/modex/` (`config.json` gồm `default_agent` &amp; `default_models`, `tui.json`, `desktop.json`, `snippets.json`), **19 theme Sáng/Tối &amp; 9 màu Accent xuyên suốt Android, TUI và Desktop**, thông báo OS &amp; in-app đa nền tảng (kèm push FCM HTTP v1 &amp; **Trả lời trực tiếp trên thông báo OS**), streaming adaptive mượt mà, **Checkpoint &amp; Undo** shadow Git, nén ảnh/video thông minh và tô màu syntax `O(N)` cho 18+ ngôn ngữ.

## Tải xuống

Tải bộ cài **Modex Desktop** độc lập (tích hợp sẵn local host cho Linux `.deb`/`.rpm`/`.tar.gz`, macOS `.dmg`, Windows NSIS `-setup.exe`), **APK Android đã ký** (`dev.modex`, Android 8.0+), **bộ ZIP Modex Browser Companion `v0.3.0`** (CWS &amp; unpacked), hoặc binary host/CLI (`modex`, `modex-host`, `modex-cloud`) tại [GitHub pre-release v0.2.0-beta.1](https://github.com/warmdev17/modex/releases/tag/v0.2.0-beta.1), hoặc xem [trang giới thiệu Liquid Glass & video tour](https://modex.io.vn/).

## Bắt đầu nhanh

### Cách 1 — Modex Desktop (Tải một lần, mở là chạy)

Tải và mở thẳng `modex-desktop` trên Linux, macOS hoặc Windows 10/11. Bộ cài đã gói kèm cả sidecar cầu nối (`modex-bridge`) lẫn local host tích hợp (`modex-desktop-host`), **tự động khởi chạy host cục bộ ngay lần đầu mở app** (hoặc nối thẳng vào dịch vụ `modex-host` đang chạy sẵn), hoạt động trung lập kể cả khi máy chưa cài Codex, và chuyển nhanh sang VPS/máy bàn qua **Settings → Hosts**.

*(Nếu dùng ngay trên máy local, chỉ cần có ít nhất 1 agent CLI — `codex`, `claude`, `opencode` hoặc `agy` — đã đăng nhập; hoặc chuyển thẳng sang host từ xa đã có sẵn.)*

### Cách 2 — Host chạy nền, Android & Terminal (`modex` TUI)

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

Muốn tự biên dịch từ mã nguồn (Go `1.23+`, thêm Node/`pnpm` và Rust cho Web UI &amp; `modex-desktop`), chạy `./scripts/build.sh` (POSIX) hoặc `scripts\build.ps1` (Windows), xem [Hướng dẫn cài đặt](docs/vi/install.md) để build Web UI / Tauri và dùng `modex service reload` (hoặc `--gateway` để tráo Gateway ngay giữa lượt chạy) nhằm nâng cấp không gián đoạn.

Mở các giao diện đa thiết bị ngay trên máy host:

```sh
modex                          # Bubble Tea TUI Horizon Surface (hỗ trợ --host <id|name>, /snip, /checkpoints)
modex-desktop                  # Ứng dụng Desktop Tauri v2 (Linux/macOS/Windows)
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
  A1["Ứng dụng Android (CHAT · ORCHESTRATOR · STUDIO)"] -->|"SSH trực tiếp hoặc Cloud Relay E2E (WSS + direct-tcpip) -> Multi-Client Hub"| B["modex-host (Gateway + Engine bền bỉ · Multi-Client Hub · PTY Broker · Orchestrator · Checkpoints · Preview Tunnel)"]
  A2["Modex Desktop (modex-desktop)"] -->|"Bridge HTTP/WS nội bộ loopback & Remote Hub -> Multi-Client Hub"| B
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

## Tài liệu

- [Kiến trúc](docs/vi/architecture.md) · [Hỗ trợ agent](docs/vi/agents.md) · [Modex Cloud Relay](docs/vi/modex-cloud-relay.md)
- [Trạng thái hiện tại](docs/vi/status.md) · [Lộ trình](docs/vi/roadmap.md) · [Tất cả tài liệu](docs/vi/README.md)
- [Cài đặt](docs/vi/install.md) · [Ghi chú thiết kế](docs/design.md) · [Quy trình phát hành](docs/releasing.md) · [Nhật ký thay đổi](CHANGELOG.md)

## Giấy phép, bảo mật & đóng góp

- **Giấy phép:** [GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)
- **Bảo mật:** Đọc mô hình Zero-Trust và kênh báo lỗ hổng riêng tư tại [SECURITY.md](SECURITY.md)
- **Đóng góp:** Xem hướng dẫn chạy test Go/Android/Python và quy chuẩn PR tại [CONTRIBUTING.md](CONTRIBUTING.md)
