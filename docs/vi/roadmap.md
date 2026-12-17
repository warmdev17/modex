# Lộ trình

[English](../roadmap.md) · **Tiếng Việt**

Trong thời gian tới, trọng tâm là cải thiện bản xem trước Android và host, thu hẹp các khoảng trống riêng từng runtime và làm rõ hành vi được hỗ trợ. Thứ tự cụ thể có thể thay đổi trong quá trình phát triển; xem [trạng thái hiện tại](status.md) để biết phạm vi đã có.

## Các trụ cột sản phẩm & khớp nối kiến trúc

Bên cạnh việc thu hẹp khoảng trống từng runtime, kiến trúc hợp nhất của Modex mở sẵn khớp nối cho bốn hướng sản phẩm tương lai:

- **Modex Agent Wrapper đa thiết bị — TUI, CLI Script Hóa & Tauri v2 Desktop (`main`, trước bản phát hành kế tiếp):**
  - *Đã lên `main`:* Hub sự kiện đa client `Hub:true` cộng thêm + đồng bộ `threads/updated` realtime xuyên Android/TUI/Desktop, PTY broker bền bỉ đa nền tảng (`internal/ptybroker` + `modex term`), API `worktrees/*` & `workers/*` độc lập, Bubble Tea TUI không viền & CLI xuất `--json` (`modex`), cùng Web UI `modex ui` & app Tauri v2 `modex-desktop` (`desktop/`) đạt parity đầy đủ các luồng phiên/vận hành của Android, menu chọn model/effort dạng thác kèm logo SVG, bước chạy `Vibe`/`Tech` gập gọn, Markdown mượt kiểu AGY và skeleton loading.
  - *Kế tiếp (`m3.2`):* Hồ sơ đa host Direct SSH / Cloud Relay trên Desktop, mang Live Preview Studio đầy đủ vào `modex-desktop` / `modex ui`, và đóng gói bundle Tauri v2 đa hệ điều hành (`.AppImage`/`.deb`, `.dmg`, MSI/NSIS).
- **Runtime đa agent cắm rút (đã hỗ trợ Codex, OpenCode, Antigravity và Claude Code):** mở rộng runtime bằng adapter Go `internal/runtime.Adapter` độc lập, Android, TUI và Desktop tự nhận năng lực không cần hardcode.
- **Vibe Code Studio & phản hồi khoanh vùng + giọng nói (phát hành ở `v0.1.0-dev.71`, mở rộng ở `v0.1.0-dev.73`):** `WorkspaceShell` tách pane mô-đun (`CHAT` + `PREVIEW`), tự dò dev-server loopback và `preview.Registry` trên host (`preview/list`, `preview/register`, `preview/unregister`), thẻ Auto-Open 1 chạm & chặn link `localhost` trong chat, chuyển tiếp cổng SSH mã hóa (`direct-tcpip` qua Direct SSH và Cloud Relay), `WebView` sandbox khóa loopback (`Mobile` / `Desktop 1280px`, thanh Route, Tap-to-Inspect không JS bridge bóc component/`file:line`, gom lỗi Console + Network `4xx`/`5xx` đã che bí mật), và đầu vào đa phương thức `InputPart` hỗ trợ khoanh vùng trực quan, phần tử đã soi, lỗi hệ thống cùng ghi chú giọng nói.
- **Checkpoint / Undo trung lập theo agent (đã phát hành trong bản xem trước `v0.1.0-dev.61`):** snapshot workspace shadow Git tách biệt gắn vào `internal/execution.TurnHooks` (`checkpoint.GitStore`), xem trước diff file, tự tạo safety backup và hoàn tác một chạm trên Codex, Antigravity, OpenCode và Claude Code.
- **Modex Orchestrator (trên máy chủ BYO của người dùng):** định danh hội thoại trung lập `conv_*` sở hữu `1..N` `ExecutionBinding` xuyên provider cho các vai trò điều phối (planner, implementer, reviewer, deployer) chạy hoàn toàn trên máy chủ do chính người dùng sở hữu.

## Định hướng Cloud Relay & Tự vận hành

Modex giữ vững cam kết hoàn toàn miễn phí và mã nguồn mở theo giấy phép GNU AGPLv3 — không chia gói thuê bao thương mại, không paywall, và không vận hành máy ảo thực thi hộ:

- **SSH trực tiếp:** Hoạt động độc lập không cần hạ tầng relay qua mạng LAN, Tailscale hoặc SSH trực tiếp.
- **Zero-Trust Cloud Relay (Đa POP & FCM HTTP v1):** Relay mã hóa đầu cuối chỉ chuyển tiếp byte SSH mù tới máy tính của người dùng, hỗ trợ chọn POP độ trễ thấp nhất, liên kết nhiều host và gửi thông báo đẩy tương tác chỉ chứa metadata mà tuyệt đối không lưu thông tin đăng nhập provider.
- **Gia cố Relay Cộng đồng & Tài liệu Tự host:** Bổ sung cơ chế chống lạm dụng cho relay cộng đồng công khai (đăng nhập OAuth và giới hạn tải nhẹ) cùng hướng dẫn tự triển khai `modex-cloud` đơn giản hơn.

Sản phẩm local/SSH hiện tại vẫn hữu ích mà không cần Modex Cloud; việc dùng SSH trực tiếp khi ứng dụng đang mở không phụ thuộc vào FCM. Xem [tổng quan thiết kế](../design.md) để biết định hướng sản phẩm hiện tại.
