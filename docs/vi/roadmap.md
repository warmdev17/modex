# Lộ trình

[English](../roadmap.md) · **Tiếng Việt**

Trong thời gian tới, trọng tâm là cải thiện bản xem trước Android và host, thu hẹp các khoảng trống riêng từng runtime và làm rõ hành vi được hỗ trợ. Thứ tự cụ thể có thể thay đổi trong quá trình phát triển; xem [trạng thái hiện tại](status.md) để biết phạm vi đã có.

## Các trụ cột sản phẩm & khớp nối kiến trúc

Bên cạnh việc tinh chỉnh trải nghiệm xuyên thiết bị, kiến trúc hợp nhất của Modex kết nối các trụ cột sản phẩm đã phát hành:

- **Modex Agent Wrapper đa thiết bị — TUI, CLI Script Hóa & Tauri v2 Desktop (phát hành ở `v0.1.0-dev.101`, mở rộng tới `v0.1.0-dev.103`):**
  - *Lõi đa client & buồng lái TUI/Desktop:* Hub sự kiện đa client `Hub:true` + đồng bộ `threads/updated` realtime xuyên Android/TUI/Desktop, PTY broker bền bỉ đa nền tảng (`internal/ptybroker` + `modex term`), API `worktrees/*` & `workers/*` độc lập, Horizon Surface Bubble Tea TUI & CLI xuất `--json` thuần Go (`modex`, gồm overlay kính trong suốt, `/files`/`/view`/`/edit` mở `$EDITOR` & link OSC 8 bấm trực tiếp, `/resume`, focus resync & nạp bù trang lịch sử tool, `/checkpoints`, tìm kiếm `Ctrl+F`, nhảy prompt `Ctrl+G`/`/prompts`, đổi tên/xóa `/sessions`, đa host SSH/Relay `/hosts` + `--host` + `/workspace`, `/snip` đồng bộ, 19 theme + 9 accent và thông báo OS/OSC), cùng bộ cài `modex-desktop` Tauri v2 đa hệ điều hành (`.deb`/`.rpm`/`.tar.gz`, `.dmg`, NSIS `-setup.exe`) chạy qua sidecar ẩn `modex __desktop-bridge` với bố cục 3 cột chuẩn Android, pane xem file bên phải, ô nhập mượt cho bộ gõ tiếng Việt, 45 icon `ChatGlyph`, Settings đầy đủ & phím tắt tùy biến, cấu hình hợp nhất `~/.config/modex/` (`config.json`, `tui.json`, `desktop.json`, `snippets.json`), `/snip` xếp hạng chính xác kèm đối số nhiều dòng, đa host Direct SSH/Cloud Relay, Live Preview Studio, Orchestrator hạng nhất, streaming mượt adaptive và mã nguồn Go/Android/Desktop đã tách mô-đun gọn gàng.
- **Phân tách Engine / Gateway bền bỉ Wave 3 (đã phát hành ở `v0.1.0-dev.101`):** tách tiến trình `--engine` (`internal/engineipc`) giữ tiến trình agent và socket CLI gốc khỏi Gateway tráo nóng, cho phép chạy `modex service reload --gateway` ngay giữa lượt mà không làm đứt turn hay phiên CLI gốc.
- **Runtime đa agent cắm rút (đã hỗ trợ Codex, OpenCode, Antigravity và Claude Code ở mức 100%):** cô lập runtime qua Go `internal/runtime.Adapter`, Android, TUI và Desktop tự nhận năng lực không cần hardcode.
- **Vibe Code Studio & phản hồi khoanh vùng + giọng nói (phát hành ở `v0.1.0-dev.71`, mở rộng trên Android `v0.1.0-dev.73` và Desktop `v0.1.0-dev.101`):** tách pane `CHAT` + `PREVIEW`, tự dò dev-server loopback và `preview.Registry` trên host (`preview/list`, `preview/register`, `preview/unregister`), thẻ Auto-Open 1 chạm & chặn link `localhost` trong chat, chuyển tiếp cổng SSH mã hóa (`direct-tcpip` qua Direct SSH và Cloud Relay), xem trước sandbox khóa loopback (`Mobile` / `Desktop 1280px`, thanh Route, Tap-to-Inspect không JS bridge bóc component/`file:line`, gom lỗi Console + Network `4xx`/`5xx` đã che bí mật), và đầu vào đa phương thức `InputPart` hỗ trợ khoanh vùng trực quan, phần tử đã soi, lỗi hệ thống cùng ghi chú giọng nói.
- **Checkpoint / Undo trung lập theo agent (đã phát hành trong bản xem trước `v0.1.0-dev.61`):** snapshot workspace shadow Git tách biệt gắn vào `internal/execution.TurnHooks` (`checkpoint.GitStore`), xem trước diff file, tự tạo safety backup và hoàn tác một chạm trên Codex, Antigravity, OpenCode và Claude Code.
- **Modex Orchestrator (trên máy chủ BYO của người dùng):** hội thoại hạng nhất `conv_*` / `orch:<runId>` sở hữu `1..N` lượt `ExecutionBinding` xuyên provider cho các vai trò điều phối (planner, implementer, reviewer, deployer) chạy hoàn toàn trên máy chủ do chính người dùng sở hữu trên Android, Desktop và CLI/TUI.

## Định hướng Cloud Relay & Tự vận hành

Modex giữ vững cam kết hoàn toàn miễn phí và mã nguồn mở theo giấy phép GNU AGPLv3 — không chia gói thuê bao thương mại, không paywall, và không vận hành máy ảo thực thi hộ:

- **SSH trực tiếp:** Hoạt động độc lập không cần hạ tầng relay qua mạng LAN, Tailscale hoặc SSH trực tiếp.
- **Zero-Trust Cloud Relay (Đa POP & FCM HTTP v1):** Relay mã hóa đầu cuối chỉ chuyển tiếp byte SSH mù tới máy tính của người dùng, hỗ trợ chọn POP độ trễ thấp nhất, liên kết nhiều host và gửi thông báo đẩy tương tác chỉ chứa metadata mà tuyệt đối không lưu thông tin đăng nhập provider.
- **Gia cố Relay Cộng đồng & Tài liệu Tự host:** Bổ sung cơ chế chống lạm dụng cho relay cộng đồng công khai (đăng nhập OAuth và giới hạn tải nhẹ) cùng hướng dẫn tự triển khai `modex-cloud` đơn giản hơn.

Sản phẩm local/SSH hiện tại vẫn hữu ích mà không cần Modex Cloud; việc dùng SSH trực tiếp khi ứng dụng đang mở không phụ thuộc vào FCM. Xem [tổng quan thiết kế](../design.md) để biết định hướng sản phẩm hiện tại.
