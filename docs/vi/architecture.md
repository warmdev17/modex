# Kiến trúc

[English](../architecture.md) · **Tiếng Việt**

Modex dùng ứng dụng Android native để điều khiển runtime agent trên host của người dùng qua SSH.

```mermaid
flowchart LR
  A["Ứng dụng Android (WorkspaceShell: CHAT · ORCHESTRATOR · PREVIEW)"] -->|"SSH / Cloud Relay tự host + direct-tcpip"| B["modex-host supervisor & journal"]
  B --> C["Runtime Registry, Execution Coordinator & Orchestrator (internal/orchestrator, internal/accounts)"]
  C --> D["Conversation Store (conv_*), Checkpoints, Preview Registry & InputPart"]
  C --> E["Adapter runtime cắm rút (Codex / OpenCode / Antigravity / Claude Code)"]
  E --> F["Runtime agent, Dev-server loopback & Provider trên host"]
```

## Thành phần

- **Ứng dụng Android (`WorkspaceShell`):** giao diện Jetpack Compose điều khiển thuần theo năng lực (`BackendCapabilities` + `agents/list` + `ready["runtimes"]`), đồng bộ trạng thái thực thi `ThreadExecution` (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), tách pane `CHAT`, `ORCHESTRATOR` và `PREVIEW` trực tiếp (**Vibe Code Studio**) kèm Auto-Open 1 chạm & chặn link `localhost` trong chat, `WebView` sandbox khóa chặt loopback không JS bridge (thanh Route, Tap-to-Inspect, gom lỗi Network/Console đã che bí mật), cùng lớp khoanh vùng trực quan + giọng nói.
- **Truyền tải SSH & Cloud Relay tự host (`cmd/modex-cloud`, `internal/cloud`, `internal/relayclient`):** kênh truyền Zero-Trust mang lưu lượng JSON-RPC, sự kiện streaming, tải tệp SFTP, chuyển tiếp cổng cục bộ qua đường hầm SSH mã hóa (`direct-tcpip` cho live preview loopback) và thông báo đẩy chỉ chứa metadata giữa Android và `modex-host`. Máy chủ relay chỉ chuyển tiếp byte mù theo mô hình Zero-Trust BYO Host, tuyệt đối không lưu credential provider hay vận hành VM đám mây giữ hộ tài khoản.
- **Host supervisor và journal:** giữ cầu nối runtime hoạt động khi điện thoại ngắt kết nối và phát lại sự kiện còn trong giới hạn khi kết nối lại.
- **Runtime Registry, Execution Coordinator, Tài khoản & Điều phối đa agent:** định tuyến qua `internal/runtime.Adapter` cắm rút được, kiểm tra sẵn sàng tài khoản CLI không lộ bí mật & đổi profile (`internal/accounts`), điều phối quy trình DAG 4 vai trò chéo provider với worktree cô lập và tái sử dụng luồng ấm (`internal/orchestrator`), thống nhất vòng đời lượt chạy / chờ subagent / đồng hồ / dừng / steer qua `internal/execution.Coordinator`, và cấp định danh hội thoại trung lập `conv_*` (`internal/conversation.Store`) kèm cầu nối tương thích ngược (`oc:*`, `agy:*`, `cc:*`, Codex UUID).
- **Checkpoints, Vibe Code Studio Preview & Đầu vào đa phương thức:** hook vòng đời `checkpoint.GitStore` cho hoàn tác độc lập với agent, tự dò dev-server loopback không chặn luồng và `preview.Registry` có giới hạn (`preview/list`, `preview/register`, `preview/unregister`, loại cổng hệ thống/daemon), cùng chuẩn hóa `InputPart` đa phương thức (chữ, tệp, vùng khoanh chú thích trực quan `annotation` kèm URL/viewport, ghi chú giọng nói `voice_note`) xuyên mọi runtime.
- **Provider:** mỗi runtime agent dùng cấu hình và thông tin xác thực provider hiện có của người dùng trên host.

Việc chạy agent và thông tin xác thực provider nằm trên host. SSH bảo vệ đường truyền; Modex không cung cấp mã hóa đầu cuối vượt ngoài SSH. Android lưu trạng thái kết nối cục bộ; xem [hướng dẫn cài đặt](../install.md) và [ghi chú phát triển mobile](../mobile-development.md) để biết chi tiết vận hành.

## Nền tảng host

Thao tác host native được hỗ trợ trên Linux, macOS và Windows 10 (1803+) /
Windows 11 (`amd64`/`arm64`): bảo vệ trạng thái bằng NTFS DACL chỉ chủ sở hữu
và khóa `LockFileEx`, dịch vụ per-user Task Scheduler `\ModexHost` kèm hot-swap
không gián đoạn qua Win32 Job Object, tự dò dev-server localhost bằng
`GetExtendedTcpTable`, Windows OpenSSH, Cloud Relay và `modex cli` trực tiếp trên
desktop (WSL2 vẫn là tùy chọn thêm). Ứng dụng Android (`v0.1.0-dev.91+` cho host
Windows) kết nối được tới mọi host SSH hoặc Cloud Relay có thể truy cập.
