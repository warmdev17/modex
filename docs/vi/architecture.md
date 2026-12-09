# Kiến trúc

[English](../architecture.md) · **Tiếng Việt**

Modex dùng ứng dụng Android native để điều khiển runtime agent trên host của người dùng qua SSH.

```mermaid
flowchart LR
  A["Ứng dụng Android (WorkspaceShell: CHAT + PREVIEW)"] -->|SSH / Cloud Relay + direct-tcpip| B["modex-host supervisor & journal"]
  B --> C["Runtime Registry & Execution Coordinator"]
  C --> D["Conversation Store (conv_*), Checkpoints, Preview Registry & InputPart"]
  C --> E["Adapter runtime cắm rút (Codex / OpenCode / Antigravity / Claude Code)"]
  E --> F["Runtime agent, Dev-server loopback & Provider trên host"]
```

## Thành phần

- **Ứng dụng Android (`WorkspaceShell`):** giao diện Jetpack Compose điều khiển thuần theo năng lực (`BackendCapabilities` + `agents/list` + `ready["runtimes"]`), đồng bộ trạng thái thực thi `ThreadExecution` (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), tách pane `CHAT` và `PREVIEW` trực tiếp (**Vibe Code Studio**) kèm Auto-Open 1 chạm & chặn link `localhost` trong chat, `WebView` sandbox khóa chặt loopback không JS bridge (thanh Route, Tap-to-Inspect, gom lỗi Network/Console đã che bí mật), lớp khoanh vùng trực quan + giọng nói, mở sẵn chỗ cho Orchestrator.
- **Truyền tải SSH & Cloud Relay:** mang lưu lượng JSON-RPC, sự kiện streaming, tải tệp SFTP, chuyển tiếp cổng cục bộ qua đường hầm SSH mã hóa (`direct-tcpip` cho live preview loopback) và thông báo đẩy chỉ chứa metadata giữa Android và `modex-host`.
- **Host supervisor và journal:** giữ cầu nối runtime hoạt động khi điện thoại ngắt kết nối và phát lại sự kiện còn trong giới hạn khi kết nối lại.
- **Runtime Registry, Execution Coordinator & Conversation Store:** định tuyến qua `internal/runtime.Adapter` cắm rút được, thống nhất vòng đời lượt chạy / chờ subagent / đồng hồ / dừng / steer qua `internal/execution.Coordinator`, và cấp định danh hội thoại trung lập `conv_*` (`internal/conversation.Store`) kèm cầu nối tương thích ngược (`oc:*`, `agy:*`, `cc:*`, Codex UUID).
- **Checkpoints, Vibe Code Studio Preview & Đầu vào đa phương thức:** hook vòng đời `checkpoint.GitStore` cho hoàn tác độc lập với agent, tự dò dev-server loopback không chặn luồng và `preview.Registry` có giới hạn (`preview/list`, `preview/register`, `preview/unregister`, loại cổng hệ thống/daemon), cùng chuẩn hóa `InputPart` đa phương thức (chữ, tệp, vùng khoanh chú thích trực quan `annotation` kèm URL/viewport, ghi chú giọng nói `voice_note`) xuyên mọi runtime.
- **Provider:** mỗi runtime agent dùng cấu hình và thông tin xác thực provider hiện có của người dùng trên host.

Việc chạy agent và thông tin xác thực provider nằm trên host. SSH bảo vệ đường truyền; Modex không cung cấp mã hóa đầu cuối vượt ngoài SSH. Android lưu trạng thái kết nối cục bộ; xem [hướng dẫn cài đặt](../install.md) và [ghi chú phát triển mobile](../mobile-development.md) để biết chi tiết vận hành.

## Nền tảng host

Các thao tác host native được hỗ trợ trên Linux và macOS. Hiện tại, dùng Windows làm host cần chạy bên trong WSL2; dịch vụ host và CLI takeover native trên Windows chưa được hỗ trợ. Ứng dụng Android có thể kết nối tới host SSH có thể truy cập.
