<p align="center">
  <a href="README.md">English</a> · <strong><a href="README.vi.md">Tiếng Việt</a></strong>
</p>

<p align="center"><strong>Modex</strong></p>
<h1 align="center">Dùng agent lập trình trên điện thoại.</h1>
<p align="center">Ứng dụng Android native để làm việc với agent trên máy tính của bạn qua SSH.</p>

<p align="center">
  <a href="https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.73"><img alt="Bản xem trước mới nhất" src="https://img.shields.io/badge/preview-v0.1.0--dev.73-89b4fa?labelColor=1e1e2e"></a>
  <a href="https://github.com/warmdev17/modex/actions/workflows/verify.yml"><img alt="CI" src="https://github.com/warmdev17/modex/actions/workflows/verify.yml/badge.svg"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Codex 100%" src="https://img.shields.io/badge/Codex-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Antigravity 97%" src="https://img.shields.io/badge/Antigravity-97%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="OpenCode 100%" src="https://img.shields.io/badge/OpenCode-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#hỗ-trợ-runtime"><img alt="Claude Code 100%" src="https://img.shields.io/badge/Claude%20Code-100%25-a6e3a1?labelColor=1e1e2e"></a>
</p>

> **Phần mềm xem trước.** Modex đang được phát triển và chưa sẵn sàng cho môi trường production. Các bản hiện tại là bản phát triển.

## Làm việc với agent trên máy tính

Modex cung cấp giao diện chat Android native cho các runtime agent được cài trên máy Linux hoặc macOS của bạn. Điện thoại kết nối qua SSH; máy host chạy agent với tài khoản và cấu hình sẵn có. Hiện tại, muốn dùng Windows làm host thì cần WSL2.

- Bắt đầu và tiếp tục hội thoại agent trên Android.
- Theo dõi phản hồi trực tiếp, xem trước web dev-server trên host qua **Vibe Code Studio** (tự hiện thẻ `Open` 1 chạm sau mỗi turn, bấm link `localhost` ngay trong chat, đường hầm SSH loopback mã hóa, chạm soi component/`file:line` Tap-to-Inspect, bắt lỗi Network `4xx`/`5xx` + Console và khoanh vùng trực quan + ghi chú giọng nói) và xem các yêu cầu quyền được hỗ trợ.
- Giữ thông tin xác thực provider và quá trình chạy trên host.
- Dùng Codex, OpenCode, Antigravity hoặc Claude Code tùy cấu hình host và khả năng được hỗ trợ.

## Tải xuống

Bản xem trước hiện tại là [v0.1.0-dev.73](https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.73). Tải APK Android từ GitHub pre-release. Package ứng dụng là `dev.modex`, yêu cầu Android 8.0 (API 26) trở lên. Xem [hướng dẫn cài đặt](docs/install.md) để biết cách cài host và thông tin nền tảng.

## Bắt đầu nhanh

Bản pre-release `v0.1.0-dev.73` phát hành APK Android. Sau khi cài Go 1.23 trở lên, hãy build bộ công cụ host tương ứng từ checkout này trên Linux hoặc macOS:

```sh
./scripts/build.sh
~/.local/bin/modex service install --workspace /absolute/path/to/project
~/.local/bin/modex service start
```

Khi cần, build script sẽ thêm `~/.local/bin` vào file khởi động của các shell được hỗ trợ; hãy mở terminal mới trước khi dùng lệnh `modex` ngắn hơn.

Cấu hình đăng nhập provider cho agent và SSH public key trên host. Trong Android, thêm hostname/IP, port, user SSH, cùng đường dẫn binary/state mà `modex service install` in ra. Import một private key riêng, **không mã hóa**, đã được cấp quyền cho user SSH đó.

Paste fingerprint SHA256 của host key SSH sau khi kiểm tra trực tiếp trên host hoặc qua một kênh tin cậy khác. Ví dụ với host Linux dùng key Ed25519:

```sh
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256
```

Không tin fingerprint chỉ lấy từ một lần quét mạng chưa xác minh. Xem [quản lý kết nối Android](docs/mobile-development.md#managing-android-connections) và [hướng dẫn cài đặt](docs/install.md) để biết toàn bộ quy trình và ghi chú WSL2.

## Cách hoạt động

```mermaid
flowchart LR
  A[Ứng dụng Modex Android] -->|SSH| B[modex-host supervisor và journal]
  B --> C[Adapter agent và runtime]
  C --> D[Provider]
```

Kết nối SSH truyền yêu cầu từ ứng dụng và sự kiện agent. Việc chạy agent và thông tin xác thực provider nằm trên host. SSH bảo vệ đường truyền; Modex không tuyên bố mã hóa đầu cuối vượt ngoài SSH.

## Hỗ trợ runtime

| Runtime | Tiến độ | Phạm vi hiện tại | Điểm còn thiếu chính |
| --- | :---: | --- | --- |
| **Codex** | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Đường tích hợp tham chiếu: streaming, chọn model/effort, gửi nối lượt, đính kèm file, phê duyệt & form, plan mode, permission profiles, context & quota, theo dõi subagent trực tiếp, skills/plugins, Goal có cấu trúc, `modex cli` và đồng bộ phiên ngoài. | Các tính năng Codex gốc nằm ngoài protocol bản xem trước của Modex. |
| **Antigravity** (`agy`) | ![97%](https://img.shields.io/badge/97%25-14.5%2F15-a6e3a1?labelColor=1e1e2e) | Chọn model, mức suy nghĩ & chế độ thực thi ngay từ **New chat**, streaming, luồng suy nghĩ, gửi nối lượt & đính kèm (`≤ 20 MiB`, `agy ≥ 1.5.17`), quyền dùng một lần & form gốc, context/quota/gói tài khoản, xem transcript subagent trực tiếp (`agy-sub:`), nhảy prompt O(1), lệnh gốc (`/`), Goal có cấu trúc (`threads/goal/*`), vòng đời phiên (`rename`/`archive`/`fork`/`delete` + danh sách lưu trữ), `modex cli` và đồng bộ lịch sử từ máy tính. | Permission profile đi qua các chế độ thực thi ACP (`Default` / `Accept edits` / `Auto` / `Plan`) thay vì API profile riêng. |
| **OpenCode** (`2.4+`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Streaming, lịch sử phân trang kèm nhảy prompt O(1), chọn model & mức suy nghĩ (`variants`, gồm đổi model ngay khi steer), gửi nối lượt (kể cả khi đang đợi subagent), đính kèm file, phê duyệt & form, trạng thái context/token/quota, đổi primary agent/plan mode, permission profiles cấp phiên gốc (`:default` / `:read-only` / `:workspace` / `:danger-full-access` qua `Permission.Ruleset`), Goal có cấu trúc (`threads/goal/*` song song `/goal`), xem transcript subagent trực tiếp (`oc-sub:`), lệnh `/` & skills, vòng đời phiên (`rename`/`archive`/`fork`/`delete`), đồng bộ phiên desktop (`opencode serve --service`) và bàn giao `modex cli`. | Các tính năng OpenCode gốc nằm ngoài protocol bản xem trước của Modex. |
| **Claude Code** (`claude`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Streaming `stream-json` hai chiều & nút Dừng, lịch sử JSONL phân trang kèm nhảy prompt O(1) & đồng hồ bền qua restart, chọn model & effort (`low`–`max`), gửi nối lượt đang chạy (`turn/steer`, kèm đính kèm & đổi model), luồng suy nghĩ, hoạt động tool & thẻ diff `Edit`/`Write`, phê duyệt `can_use_tool` & form `AskUserQuestion`, Plan mode & permission profiles (`default`/`read-only`/`workspace`/`full`), context `%`, token usage & hạn mức 5h/7d OAuth (`get_usage`/`get_context_usage`), xem transcript subagent trực tiếp (`cc-sub:` + `stop_task`), lệnh/skills gốc (`/`), Goal có cấu trúc (`threads/goal/*`), vòng đời phiên (`rename`/`archive`/`fork`/`delete`), tự tìm phiên `~/.claude/projects`, Checkpoints/Undo và `modex cli` realtime 2 chiều (cùng `--native` Ink TUI kèm live-tail JSONL). | Các tính năng Claude Code gốc ngoài protocol xem trước; Ink TUI gốc (`--native`) chưa có cơ chế client-server cục bộ nên điện thoại xem thụ động tới khi đóng TUI. |

<sub>Tỷ lệ `%` phản ánh độ phủ trên bộ 15 năng lực cốt lõi của bản xem trước Modex tại `v0.1.0-dev.73` (đầy đủ = `1`, một phần = `0.5`), không khẳng định tương đương 100% với mọi tính năng CLI gốc của từng runtime.</sub>

<details>
<summary>Ma trận tính năng chi tiết (15 năng lực theo dõi)</summary>

| # | Năng lực | Codex | Antigravity | OpenCode | Claude Code |
| :---: | --- | :---: | :---: | :---: | :---: |
| 1 | Chat, streaming, Stop & lịch sử phân trang | ✅ | ✅ | ✅ | ✅ |
| 2 | Chọn Model & mức suy nghĩ (New chat + trong phiên) | ✅ | ✅ | ✅ | ✅ |
| 3 | Gửi nối lượt đang chạy (`turn/steer`) | ✅ | ✅ *(≥ 1.5.17)* | ✅ | ✅ |
| 4 | Đính kèm file & ảnh (kể cả lúc steer) | ✅ | ✅ *(≤ 20 MiB)* | ✅ | ✅ |
| 5 | Luồng suy nghĩ, hoạt động công cụ & thẻ diff | ✅ | ✅ | ✅ | ✅ |
| 6 | Phê duyệt quyền & form câu hỏi (`decision/respond`) | ✅ | ✅ | ✅ | ✅ |
| 7 | Vòng đời phiên (`rename`, `archive`, `fork`, `delete`) | ✅ | ✅ | ✅ | ✅ |
| 8 | Chuyển chế độ thực thi / Plan mode | ✅ | ✅ | ✅ | ✅ |
| 9 | Permission profiles (`read-only` / `workspace` / `full`) | ✅ | ⚠️ *(qua chế độ ACP)* | ✅ | ✅ |
| 10 | Context `%`, token đã dùng & hạn mức/gói tài khoản | ✅ | ✅ | ✅ | ✅ *(OAuth 5h/7d + ctx)* |
| 11 | Theo dõi subagent trực tiếp & xem transcript con | ✅ | ✅ | ✅ | ✅ *(`cc-sub:` + Dừng)* |
| 12 | Lệnh, skill & tham chiếu (`/` & `@`) | ✅ | ✅ | ✅ | ✅ |
| 13 | Goal có cấu trúc (`threads/goal/*`) | ✅ | ✅ | ✅ | ✅ |
| 14 | Terminal dùng chung / gốc (`modex cli`) | ✅ | ✅ *(realtime)* | ✅ | ✅ *(realtime + `--native`)* |
| 15 | Tự tìm & đồng bộ phiên tạo từ máy tính / CLI | ✅ | ✅ | ✅ *(qua `serve --service`)* | ✅ *(JSONL + live-tail)* |

</details>

Các thao tác host được hỗ trợ trên Linux và macOS. Quy trình host trên Windows hiện dùng WSL2. Xem [chi tiết hỗ trợ agent](docs/vi/agents.md).

## Các dự án tương tự

Đây là danh sách chọn lọc, không phải toàn bộ thị trường. Mức tương thích bên dưới là nội dung từng dự án công bố tại ngày **2026-11-27**, không phải kết quả kiểm thử tương tác của Modex. Hỗ trợ được nêu tên có thể dùng tích hợp riêng, ACP hoặc terminal nên độ sâu tính năng sẽ khác nhau giữa các agent.

| Dự án | Điểm nổi bật | Mức tương thích agent được công bố |
| --- | --- | --- |
| [T3 Code](https://github.com/pingdotgg/t3code) | Control plane trên desktop, web và mobile; worktree, review Git, truy cập từ xa và giao việc chéo agent. Xem ghi chú telemetry bên dưới. | Công bố hỗ trợ Claude Code, Codex, Cursor, OpenCode, Grok Build, Antigravity, Kiro, Pi, Muse Code và fx; đồng thời nhận agent ACP local hoặc từ registry. |
| [Happy](https://github.com/slopus/happy) | Client mobile/web/desktop, relay mã hóa, push notification, phiên nhiều người và orchestration. | Đường tích hợp trực tiếp cho Claude, Codex và Grok; Gemini qua Antigravity; OpenCode cùng agent ACP khác qua harness. |
| [Sesori](https://github.com/sesori-ai/sesori_apps_monorepo) | Điều khiển từ xa trên iOS/Android, relay mã hóa, diff, worktree, xem subagent, notification và cài runtime được quản lý. | Claude Code, Codex, OpenCode, Cursor, GitHub Copilot, Antigravity, Grok Build, DeepSeek Harness, Hermes Agent, Pi và Oh My Pi. |
| [OpenCode Mobile](https://github.com/alvarolorentedev/opencode-mobile) | Companion iOS/Android tập trung cho mobile, có tool trực tiếp, approval, diff, terminal, voice và kết nối thẳng tới server tự host. | Chỉ OpenCode; dùng model, provider, agent, command và plugin mà server OpenCode đang kết nối cung cấp. |
| [AndCode](https://github.com/yuga-hashimoto/and-code) | Chạy agent ngay trên Android qua PRoot nên không cần PC hay SSH khi dùng on-device; đồng thời hỗ trợ OpenCode từ xa. | OpenCode stable; Claude Code, Codex và Antigravity được đánh dấu beta. Chế độ remote PC hiện được ghi rõ cho OpenCode. |
| [MobileFlow](https://github.com/cwx2/mobile-flow) | Client điện thoại và desktop agent với file, terminal, Git, local preview, relay và tunnel tự host. | Đường ACP cho Claude Code, Codex, Aider, Gemini CLI, GitHub Copilot và Kiro; công cụ CLI khác chạy qua terminal. |

**Ghi chú telemetry của T3 Code.** Một [issue cộng đồng](https://github.com/pingdotgg/t3code/issues/4123) phản đối telemetry bật mặc định và thông điệp quyền riêng tư trước đó; issue này được đóng ngày 4/11/2026. [Tài liệu telemetry hiện tại](https://github.com/pingdotgg/t3code/blob/main/docs/user/telemetry.md) của T3 Code cho biết sản phẩm gửi sự kiện sử dụng và chẩn đoán relay, cung cấp biến môi trường để opt-out trên server/desktop cùng các toggle chẩn đoán trên mobile, đồng thời nói prompt, response, nội dung file và credential không được gửi trừ khi người dùng chủ động duyệt kèm nội dung hội thoại trong báo cáo agent-feedback. Xem thêm [bài KuCoin](https://www.kucoin.com/vi/news/flash/t3-code-telemetry-controversy-sparks-community-outcry-and-code-fixes). Hãy tự kiểm tra policy và setting hiện tại trước khi dùng bất kỳ công cụ remote agent nào với repository nhạy cảm.

Modex hiện chọn phạm vi hẹp hơn: Android native qua SSH do người dùng quản lý (hoặc Cloud Relay tự host tùy chọn), không bắt buộc tài khoản quản lý tập trung, credential nằm trên máy đích và từng runtime có ranh giới khả năng rõ ràng. Modex chưa có hạ tầng truy cập được host sẵn hay số lượng agent rộng bằng các dự án trên.

## Tài liệu

- [Kiến trúc](docs/vi/architecture.md) · [Hỗ trợ agent](docs/vi/agents.md)
- [Trạng thái hiện tại](docs/vi/status.md) · [Lộ trình](docs/vi/roadmap.md)
- [Mục lục tài liệu](docs/vi/README.md)
- [Cài đặt](docs/install.md) · [Ghi chú thiết kế](docs/design.md) · [Quy trình phát hành](docs/releasing.md)

## Định hướng tương lai

Modex Cloud, relay Basic/Plus, thực thi do Modex quản lý ở gói Pro, thông báo đẩy và điều phối nhiều agent đều là định hướng tương lai, chưa có trong bản xem trước này. Giá, thanh toán, cách xử lý tài khoản provider và các chi tiết thương mại liên quan vẫn chưa được quyết định.

Modex chưa có giấy phép dự án. Xem [trạng thái hiện tại](docs/vi/status.md) để biết phần nào đã triển khai và phần nào vẫn đang xem trước.
