# Kiến trúc

[English](../architecture.md) · **Tiếng Việt**

Modex kết hợp một supervisor Zero-Trust headless (`modex-host`) với các client đồng bộ trực tiếp trên Android (`WorkspaceShell`), terminal (`modex` TUI & CLI xuất `--json`), và Desktop (app Tauri v2 `modex-desktop`).

```mermaid
flowchart LR
  A1["Ứng dụng Android (WorkspaceShell: CHAT · ORCHESTRATOR · PREVIEW)"] -->|"SSH / Cloud Relay tự host + direct-tcpip"| B["modex-host (Gateway + --engine bền bỉ · Multi-Client Supervisor & Journal)"]
  A2["Modex Desktop & Web UI (desktop/ · internal/webui · internal/remotehub)"] -->|"Bridge HTTP/WS loopback -> Multi-Client Hub"| B
  A3["Modex TUI & JSON CLI (internal/tui · internal/cli)"] -->|"Hub Socket cục bộ -> Multi-Client Hub"| B
  B --> C["Runtime Registry, Execution Coordinator, PTY Broker (internal/ptybroker), Engine IPC (internal/engineipc) & Orchestrator"]
  C --> D["Conversation Store (conv_*), Checkpoints, Preview Registry & InputPart"]
  C --> E["Adapter runtime cắm rút (Codex / OpenCode / Antigravity / Claude Code)"]
  E --> F["Runtime agent, Dev-server loopback & Provider trên host"]
```

## Thành phần

- **Ứng dụng Android (`WorkspaceShell`):** giao diện Jetpack Compose gắn vào Event Hub đa client (`--attach --hub --client-kind android` từ `v0.1.0-dev.105+`, tự fallback legacy `--attach` trên host cũ), điều khiển thuần theo năng lực (`BackendCapabilities` + `agents/list` + `ready["runtimes"]`), đồng bộ trạng thái thực thi `ThreadExecution` (`IDLE` / `WORKING` / `WAITING_SUBAGENTS` / `WAITING_DECISION`), tách pane `CHAT`, `ORCHESTRATOR` và `PREVIEW` trực tiếp (**Vibe Code Studio**) kèm Auto-Open 1 chạm & chặn link `localhost` trong chat, `WebView` sandbox khóa chặt loopback không JS bridge (thanh Route, Tap-to-Inspect, gom lỗi Network/Console đã che bí mật), cùng lớp khoanh vùng trực quan + giọng nói.
- **Modex Horizon Surface TUI & CLI Script Hóa (`internal/tui`, `internal/cli`, `internal/clientconfig`, `internal/theme`, `internal/notify`, `internal/hubclient`, `cmd/modex`):** Bubble Tea TUI Horizon Surface khi chạy `modex` với cache danh sách agent 0ms (`tui-agents-cache.json`), overlay kính trong suốt, toast kính góc phải trên, vạch Horizon Light Beam, chế độ `Vibe`/`Tech`, `/resume`, focus resync & nạp bù trang tool history, `/checkpoints`, tìm kiếm `Ctrl+F`, nhảy prompt `Ctrl+G`/`/prompts`, đổi tên/xóa `/sessions`, đa host SSH/Relay `/hosts` (`--host`, `/workspace`, SFTP `/attach`), `/snip` đồng bộ (`~/.config/modex/snippets.json`), 19 theme + 9 accent + thông báo OS/OSC (`~/.config/modex/{config,tui}.json`), pacer streaming mượt adaptive, màn hình Orchestrator hạng nhất (`orch:<runId>`), `--native` cho Claude/Codex, và CLI `--json` cho `sessions`, `worktrees`, `workers`, `term`, `agents`, `events` qua Hub đa client.
- **Tauri v2 Desktop đa hệ điều hành (`internal/webui`, `internal/remotehub`, `internal/preview`, `internal/clientconfig`, `internal/notify`, `internal/editor`, `desktop/`, `desktop/src-tauri`):** Ứng dụng native Tauri v2 tự cấp (`modex-desktop`, `dev.modex.desktop`) đóng gói kèm cả `modex-bridge` (`modex __desktop-bridge --auto-start-local-host`) lẫn `modex-desktop-host` qua cầu nối loopback nội bộ (tự khởi chạy local host single-flight, `/api/local-host/{status,start}`, Origin/Host, xác thực CSPRNG khung đầu, cô lập tệp `O_NOFOLLOW`, proxy Live Preview `internal/webui/preview.go`, API REST `/api/snippets` và `/api/workspace/open-editor` bảo vệ auth) nối với SPA React/TS đã tách mô-đun (`desktop/src/state/`, `desktop/src/components/settings/`) chuẩn [DESIGN.md](../../DESIGN.md) (bố cục 3 cột chuẩn Android bật/tắt linh hoạt, pane xem file bên phải kèm link `file://` bấm mở & `Open in Editor`, ô nhập mượt cho bộ gõ tiếng Việt, 45 icon `ChatGlyph`, Settings đầy đủ & phím tắt tùy biến, cấu hình hợp nhất `~/.config/modex/{config,desktop,snippets}.json`, 19 theme + 9 accent, thông báo OS & in-app, `/snip` xếp hạng chính xác kèm đối số nhiều dòng, đa host Direct SSH/Cloud Relay qua `internal/remotehub`, Live Preview Studio kèm Tap-to-Inspect & Circle-to-Annotate, Orchestrator hạng nhất, streaming mượt adaptive, bước `Vibe`/`Tech`, menu chọn model/effort dạng thác có logo SVG, skeleton tải mượt, PTY `@xterm/xterm`, đóng gói Linux `.deb`/`.rpm`/`.tar.gz`, macOS `.dmg`, Windows NSIS `-setup.exe`).
- **Tách Engine/Gateway Wave 3, Hub đa client, PTY Broker & Worktrees/Workers (`modex-host`, `internal/engineipc`, `internal/supervisor`, `internal/ptybroker`, `internal/worktree`, `internal/worker`):** Tiến trình `--engine` bền bỉ (`internal/engineipc`) nắm `codex.sock` và `engine/engine.json` tách khỏi Gateway tráo nóng (`modex service reload --gateway` giữ nguyên lượt đang chạy và phiên CLI gốc qua `execve`), cơ chế `Hub:true` & `threads/updated` (mặc định trên Android `v0.1.0-dev.105+`, TUI và Desktop/Web UI, vẫn giữ tương thích ngược khe legacy cho Android `v0.1.0-dev.98–104`), journal phát lại khi mất kết nối, PTY đa nền tảng (`creack/pty` + Win32 `ConPTY`), cùng `worktrees/*` và `workers/*` dùng chung runtime SPI.
- **Truyền tải SSH & Cloud Relay tự host (`cmd/modex-cloud`, `internal/cloud`, `internal/relayclient`):** kênh truyền Zero-Trust mang lưu lượng JSON-RPC, sự kiện streaming, tải tệp SFTP, chuyển tiếp cổng cục bộ qua đường hầm SSH mã hóa (`direct-tcpip` cho live preview loopback) và thông báo đẩy chỉ chứa metadata giữa Android và `modex-host`. Máy chủ relay chỉ chuyển tiếp byte mù theo mô hình Zero-Trust BYO Host, tuyệt đối không lưu credential provider hay vận hành VM đám mây giữ hộ tài khoản.
- **Host supervisor và journal:** giữ cầu nối runtime hoạt động khi client ngắt kết nối và phát lại sự kiện còn trong giới hạn khi kết nối lại (chi tiết tại mục Multi-Client Supervisor Hub ở trên).
- **Runtime Registry, Execution Coordinator, Tài khoản & Điều phối đa agent:** định tuyến qua `internal/runtime.Adapter` cắm rút được (gồm đồng bộ danh sách model Antigravity động, chuẩn hóa alias `settings.json` cũ và hot-reload binary `agy` cô lập theo `binaryEpoch` trong `internal/antigravity`), kiểm tra sẵn sàng tài khoản CLI không lộ bí mật & đổi profile (`internal/accounts`), điều phối quy trình DAG 4 vai trò chéo provider với worktree cô lập và tái sử dụng luồng ấm (`internal/orchestrator`), thống nhất vòng đời lượt chạy / chờ subagent / đồng hồ / dừng / steer qua `internal/execution.Coordinator`, và cấp định danh hội thoại trung lập `conv_*` (`internal/conversation.Store`) kèm cầu nối tương thích ngược (`oc:*`, `agy:*`, `cc:*`, Codex UUID).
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
