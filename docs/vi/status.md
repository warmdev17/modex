# Trạng thái hiện tại

[English](../status.md) · **Tiếng Việt**

Modex `v0.1.0-dev.73` là bản xem trước dành cho phát triển, chưa sẵn sàng cho production. Package Android là `dev.modex`, hỗ trợ Android 8.0 (API 26) trở lên.

| Hạng mục | Trạng thái hiện tại |
| --- | --- |
| Ứng dụng Android | Ứng dụng Jetpack Compose native (hệ thống thiết kế Catppuccin Mocha trong [DESIGN.md](../../DESIGN.md), `WorkspaceShell` với pane `CHAT` và `PREVIEW` trực tiếp, vuốt sidebar 120Hz, tô màu Markdown & syntax trực tiếp), phân phối dưới dạng APK pre-release phát triển. |
| Host | Thao tác native trên Linux và macOS; dùng Windows làm host cần WSL2. |
| Truyền tải | SSH trực tiếp hoặc Modex Cloud Relay tự host (đường hầm WSS kèm thông báo đẩy FCM HTTP v1, chuyển tiếp cổng loopback SSH `direct-tcpip` và khung ping/pong bền bỉ) tới host supervisor và journal sự kiện có giới hạn. |
| Agent | Codex (`100%`, 15/15), Claude Code (`100%`, 15/15), OpenCode (`100%`, 15/15) và Antigravity (`97%`, 14.5/15) trên bộ năng lực theo dõi của bản xem trước, định tuyến qua `internal/runtime.Adapter` cắm rút và `internal/execution.Coordinator`, kèm **Project**, **Checkpoint & Undo**, **Vibe Code Studio**, **Goal có cấu trúc**, nhảy **O(1) Previous Prompt** và tự động làm mới trạng thái/quota. |
| Thông tin xác thực | Thông tin xác thực provider và quá trình chạy agent ở trên host. |
| Pro cloud và điều phối | Đã mở khớp nối kiến trúc (`conv_*`, `preview.Registry`, `InputPart`) và phát hành **Vibe Code Studio** xem trước + khoanh vùng trong bản xem trước này; host Pro được quản lý và điều phối chéo agent vẫn chưa mở. |
| Giấy phép | Chưa chọn giấy phép dự án. |

Xem [hướng dẫn cài đặt](../install.md) để biết cách tải và nền tảng hiện hỗ trợ, cùng [ma trận hỗ trợ agent](agents.md) để biết giới hạn theo khả năng. Không xem bản phát triển là kênh ký phát hành hoặc hỗ trợ production.

## Đã hoạt động trong bản xem trước

- Chat Android native qua SSH trực tiếp hoặc Cloud Relay tự host (kèm thông báo đẩy FCM HTTP v1) với journal host kết nối lại được, xử lý khung điều khiển RFC 6455 an toàn, chuyển phiên không bị khoá, giữ nguyên draft khi rớt mạng bất ngờ, bàn giao cùng thiết bị `<50ms` (`MODEX_CLIENT_ID`), phát hiện chuyển mạng `NetworkCallback` và dò sống Relay/SSH chủ động kèm backoff 58s.
- **Vibe Code Studio (Xem trước trực tiếp, Tap-to-Inspect & Khoanh vùng góp ý):** tự dò dev-server loopback trên host (lọc daemon/cổng tạm/HTTP) kèm danh sách đăng ký giới hạn (`preview/list`, `preview/register`, `preview/unregister`), tự hiện thẻ **Auto-Open** (`Live app · [Open]`) sau khi agent xong turn, bấm mở thẳng link `localhost` trong chat Markdown, nút 1 chạm **Ask agent to start app**, chuyển tiếp cổng cục bộ qua đường hầm SSH mã hóa (`direct-tcpip` trên cả Direct SSH lẫn Cloud Relay), `WebView` Android khóa chặt loopback (`Mobile` / `Desktop 1280px` thực, thanh Route Back/Forward thu gọn, thông báo `Code updated · Reload` sau lượt sửa, **Tap-to-Inspect** không JS bridge bóc component/`file:line`/selector, và gom lỗi Console + Network `4xx`/`5xx` đã che thông tin nhạy cảm), cùng **Khoanh vùng trực quan + Ghi chú giọng nói** gửi `InputPart` có cấu trúc (`annotation` + `voice_note`) tới mọi runtime (Codex, Claude Code, Antigravity, OpenCode).
- UX di động hoàn thiện: hệ thống thiết kế Catppuccin Mocha đồng nhất với phản hồi nhấn phẳng, vuốt mở/đóng sidebar 120Hz 1:1, nhóm project mặc định thu gọn và nhớ trạng thái, render Markdown cho bong bóng prompt & tô màu Markdown trực tiếp trong ô nhập + lexer syntax 1 lượt `O(N)` cho 18+ ngôn ngữ, chọn nhiều ảnh bằng Photo Picker & dán ảnh từ clipboard tải theo lô trên 1 kênh SFTP, **nhảy O(1) về prompt trước** trong turn dài Antigravity/OpenCode/Claude Code (quay về đáy live 0 RPC), giữ đồng hồ thời gian làm việc qua restart host và tự động làm mới quota khi mở lại app hoặc qua mốc reset.
- **Tạo & quản lý Project trung lập của Modex** trên cả host hợp nhất lẫn host OpenCode độc lập: sổ `projects.json` riêng của host gộp đọc danh sách từ Codex/OpenCode/Claude Code, menu tạo nhanh `(+)` vùng ngón cái, sheet **Create new** / **Existing folder** tối ưu cho điện thoại (tự tạo thư mục đa cấp không cần `sudo`, báo `permission denied` rõ ràng), tùy chọn `git init`, mở thẳng **New conversation** và xoá project kèm xoá toàn bộ hội thoại thuộc project mà tuyệt đối giữ nguyên file trên ổ cứng.
- **Checkpoint & Undo** trung lập theo agent cho các project workspace trên Codex, Antigravity, OpenCode và Claude Code: tự chụp shadow Git tách biệt trước mỗi lượt chạy, xem trước diff file, chặn khi workspace đang bận hoặc có file lớn (`>10 MiB`), tự tạo safety backup trước khi khôi phục và thanh **Undo** một chạm ngay trong chat. Chat độc lập mới nằm trong `~/Documents/Modex` (tắt checkpoint).
- Hội thoại Codex, streaming, lịch sử, gửi nối lượt, tệp đính kèm, phê duyệt/câu hỏi, điều khiển plan, permission profile, theo dõi context/quota, Goal có cấu trúc và hoạt động subagent chỉ đọc.
- Hội thoại Antigravity (`97%`, 14.5/15) với chọn model/mức suy nghĩ từ **New chat** và ngay giữa lượt đang chạy, chọn chế độ thực thi, streaming, luồng suy nghĩ, gửi nối nhiều lượt liên tiếp và đính kèm (`<= 20 MiB`), quyền dùng một lần và form gốc, context/quota/gói tài khoản (tự làm mới khi qua mốc reset), xem transcript subagent phân trang (`agy-sub:`), Goal có cấu trúc (`threads/goal/*`), vòng đời phiên (`rename`/`archive`/`fork`/`delete` + danh sách lưu trữ), nhảy prompt O(1), lệnh gốc và đồng bộ lịch sử từ máy tính.
- Hội thoại OpenCode (`100%`, 15/15) với streaming, lịch sử phân trang & nhảy prompt O(1), chọn model và mức suy nghĩ (`variants`, gồm đổi model ngay khi steer), gửi nối lượt (kể cả khi đang đợi subagent), đính kèm file, project, phê duyệt/form, theo dõi context/token/quota, đổi primary agent/chế độ plan, permission profiles cấp phiên gốc (`:default` / `:read-only` / `:workspace` / `:danger-full-access`), Goal có cấu trúc (`threads/goal/*`), xem transcript subagent trực tiếp (`oc-sub:`) đồng nhất trạng thái chạy/đồng hồ/nút Dừng, lệnh `/` và skills, vòng đời phiên (`rename`, `archive`, `fork`, `delete` hỗ trợ tombstone offline & tự dọn phiên đã xoá trên desktop), đồng bộ phiên OpenCode desktop (`opencode serve --service`) và bàn giao `modex cli`.
- Hội thoại Claude Code (`claude`, `100%`, 15/15) qua giao thức `stream-json` hai chiều kết hợp đọc trực tiếp JSONL trong `~/.claude/projects`: streaming từng chunk & nút Dừng, lịch sử phân trang kèm nhảy prompt O(1) và đồng hồ thời gian bền qua restart, chọn model & effort (`low`–`max`, bỏ đuôi `(recommended)`), gửi nối lượt đang chạy (`turn/steer` kèm ảnh/file & đổi model), luồng suy nghĩ (`thinking`), thẻ hoạt động tool & diff `Edit`/`Write`, phê duyệt quyền `can_use_tool` & form `AskUserQuestion`, chuyển Plan mode & permission profile (`default`/`read-only`/`workspace`/`full`), theo dõi context `%`, token usage & hạn mức 5h/7d OAuth (`get_usage` / `get_context_usage`), xem transcript subagent trực tiếp (`cc-sub:` + `stop_task`), lệnh/skills `/` gốc, Goal có cấu trúc (`threads/goal/*`), vòng đời phiên (`rename`/`archive`/`fork`/`delete`), tự phát hiện phiên & project CLI, Checkpoints/Undo và `modex cli` realtime 2 chiều (cùng `--native` Ink TUI kèm live-tail JSONL).

## Đang tập trung

- Làm OpenCode và Antigravity ổn định hơn với CLI native, đồng thời thu hẹp các khoảng trống tính năng có giá trị cao nhất.
- Cải thiện cài đặt, thông báo khôi phục, UX trên thiết bị thật, khả năng tiếp cận và kiểm chứng release.
- Giữ mô hình khả năng độc lập với agent để một kết nối host không khóa toàn bộ chat vào một agent.

## Chuẩn bị tiếp theo

- Thông báo hoàn thành nền và yêu cầu hành động đáng tin cậy hơn.
- Mở rộng cài đặt và vòng đời host, gồm host Windows native khi cơ chế bảo vệ trạng thái riêng tư đã sẵn sàng.
- Nền tảng relay và môi trường thực thi được quản lý trong [lộ trình](roadmap.md); các phần này chưa có trong bản xem trước hiện tại.
