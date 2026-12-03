# Kiến trúc

[English](../architecture.md) · **Tiếng Việt**

Modex dùng ứng dụng Android native để điều khiển runtime agent trên host của người dùng qua SSH.

```mermaid
flowchart LR
  A["Ứng dụng Android (WorkspaceShell)"] -->|SSH / Cloud Relay| B["modex-host supervisor & journal"]
  B --> C["Runtime Registry & Execution Coordinator"]
  C --> D["Conversation Store (conv_*) & Khớp nối tương lai (Checkpoint / Preview / InputPart)"]
  C --> E["Adapter runtime cắm rút (Codex / OpenCode / Antigravity / tương lai)"]
  E --> F["Runtime agent & Provider trên host"]
```

## Thành phần

- **Ứng dụng Android (`WorkspaceShell`):** giao diện Jetpack Compose điều khiển thuần theo năng lực (`BackendCapabilities` + `agents/list` + `ready["runtimes"]`), đồng bộ trạng thái thực thi `ThreadExecution` (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), tách module sẵn sàng cho Live Preview và Orchestrator.
- **Truyền tải SSH & Cloud Relay:** mang lưu lượng JSON-RPC, sự kiện streaming và thông báo đẩy chỉ chứa metadata giữa Android và `modex-host`.
- **Host supervisor và journal:** giữ cầu nối runtime hoạt động khi điện thoại ngắt kết nối và phát lại sự kiện còn trong giới hạn khi kết nối lại.
- **Runtime Registry, Execution Coordinator & Conversation Store:** định tuyến qua `internal/runtime.Adapter` cắm rút được, thống nhất vòng đời lượt chạy / chờ subagent / đồng hồ / dừng / steer qua `internal/execution.Coordinator`, và cấp định danh hội thoại trung lập `conv_*` (`internal/conversation.Store`) kèm cầu nối tương thích ngược (`oc:*`, `agy:*`, Codex UUID).
- **Khớp nối hướng sản phẩm tương lai:** chuẩn hóa đầu vào đa phương thức `InputPart` (chữ, tệp, vùng khoanh chú thích trực quan `annotation`, ghi chú giọng nói `voice_note`), hook vòng đời `checkpoint.Store` cho hoàn tác không phụ thuộc agent, và `preview.Registry` kiểm định loopback.
- **Provider:** mỗi runtime agent dùng cấu hình và thông tin xác thực provider hiện có của người dùng trên host.

Việc chạy agent và thông tin xác thực provider nằm trên host. SSH bảo vệ đường truyền; Modex không cung cấp mã hóa đầu cuối vượt ngoài SSH. Android lưu trạng thái kết nối cục bộ; xem [hướng dẫn cài đặt](../install.md) và [ghi chú phát triển mobile](../mobile-development.md) để biết chi tiết vận hành.

## Nền tảng host

Các thao tác host native được hỗ trợ trên Linux và macOS. Hiện tại, dùng Windows làm host cần chạy bên trong WSL2; dịch vụ host và CLI takeover native trên Windows chưa được hỗ trợ. Ứng dụng Android có thể kết nối tới host SSH có thể truy cập.
