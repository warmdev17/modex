# Trạng thái hiện tại

[English](../status.md) · **Tiếng Việt**

Modex `v0.1.0-dev.62` là bản xem trước dành cho phát triển, chưa sẵn sàng cho production. Package Android là `dev.modex`, hỗ trợ Android 8.0 (API 26) trở lên.

| Hạng mục | Trạng thái hiện tại |
| --- | --- |
| Ứng dụng Android | Ứng dụng Jetpack Compose native (Catppuccin Mocha, `WorkspaceShell`), phân phối dưới dạng APK pre-release phát triển. |
| Host | Thao tác native trên Linux và macOS; dùng Windows làm host cần WSL2. |
| Truyền tải | SSH trực tiếp hoặc Modex Cloud Relay tự host (đường hầm WSS) tới host supervisor và journal sự kiện có giới hạn. |
| Agent | Codex (`100%`, 15/15), Antigravity (`90%`, 13.5/15) và OpenCode (`90%`, 13.5/15) trên bộ năng lực theo dõi của bản xem trước, định tuyến qua `internal/runtime.Adapter` cắm rút và `internal/execution.Coordinator`, kèm **Checkpoint & Undo** trung lập cho cả ba runtime. |
| Thông tin xác thực | Thông tin xác thực provider và quá trình chạy agent ở trên host. |
| Pro cloud và điều phối | Đã mở khớp nối kiến trúc (`conv_*`, `preview.Registry`, `InputPart`); host Pro được quản lý, giao diện live preview Vibe Code Studio và điều phối chéo agent chưa có trong bản xem trước. |
| Giấy phép | Chưa chọn giấy phép dự án. |

Xem [hướng dẫn cài đặt](../install.md) để biết cách tải và nền tảng hiện hỗ trợ, cùng [ma trận hỗ trợ agent](agents.md) để biết giới hạn theo khả năng. Không xem bản phát triển là kênh ký phát hành hoặc hỗ trợ production.

## Đã hoạt động trong bản xem trước

- Chat Android native qua SSH trực tiếp hoặc Cloud Relay tự host với journal host kết nối lại được, cơ chế chống rớt transport/relay bền bỉ, giữ nguyên draft khi rớt mạng bất ngờ và tự giải phóng zombie attach.
- **Tạo & quản lý Project trung lập của Modex** trên cả host hợp nhất lẫn host OpenCode độc lập: sổ `projects.json` riêng của host gộp đọc danh sách từ Codex/OpenCode desktop, sheet **Create new** / **Existing folder** tối ưu cho điện thoại (gõ trực tiếp hoặc duyệt thư mục cha, tự tạo thư mục đa cấp nếu host có quyền không cần `sudo` và báo `permission denied` rõ ràng nếu bị chặn), tùy chọn `git init`, và mở thẳng hộp thoại **New conversation** ngay sau khi tạo.
- **Checkpoint & Undo** trung lập theo agent cho các project workspace trên Codex, Antigravity và OpenCode: tự chụp shadow Git tách biệt trước mỗi lượt chạy, xem trước diff file, chặn khi workspace đang bận hoặc có file lớn (`>10 MiB`), tự tạo safety backup trước khi khôi phục và thanh **Undo** một chạm ngay trong chat. Chat độc lập mới nằm trong `~/Documents/Modex` (tắt checkpoint).
- Hội thoại Codex, streaming, lịch sử, gửi nối lượt, tệp đính kèm, phê duyệt/câu hỏi, điều khiển plan, permission profile, theo dõi context/quota, Goal có cấu trúc và hoạt động subagent chỉ đọc.
- Hội thoại Antigravity với chọn model/mức suy nghĩ/chế độ thực thi từ **New chat**, streaming, luồng suy nghĩ, gửi nối lượt và đính kèm (`<= 20 MiB`), quyền dùng một lần và form gốc, context/quota/gói tài khoản, xem transcript subagent trực tiếp (`agy-sub:`), lệnh gốc và đồng bộ lịch sử từ máy tính.
- Hội thoại OpenCode với streaming, lịch sử phân trang, chọn model và mức suy nghĩ (`variants`), gửi nối lượt (kể cả khi đang đợi subagent), đính kèm file, project, phê duyệt/form, theo dõi context/token, đổi primary agent/chế độ plan, xem transcript subagent trực tiếp (`oc-sub:`) đồng nhất trạng thái chạy/đồng hồ/nút Dừng, lệnh `/` và skills, vòng đời phiên (`rename`, `archive`, `fork`, `delete`), đồng bộ phiên OpenCode desktop và bàn giao `modex cli`.

## Đang tập trung

- Làm OpenCode và Antigravity ổn định hơn với CLI native, đồng thời thu hẹp các khoảng trống tính năng có giá trị cao nhất.
- Cải thiện cài đặt, thông báo khôi phục, UX trên thiết bị thật, khả năng tiếp cận và kiểm chứng release.
- Giữ mô hình khả năng độc lập với agent để một kết nối host không khóa toàn bộ chat vào một agent.

## Chuẩn bị tiếp theo

- Thông báo hoàn thành nền và yêu cầu hành động đáng tin cậy hơn.
- Mở rộng cài đặt và vòng đời host, gồm host Windows native khi cơ chế bảo vệ trạng thái riêng tư đã sẵn sàng.
- Nền tảng relay và môi trường thực thi được quản lý trong [lộ trình](roadmap.md); các phần này chưa có trong bản xem trước hiện tại.
