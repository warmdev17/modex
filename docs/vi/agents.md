# Hỗ trợ agent

[English](../agents.md) · **Tiếng Việt**

Phạm vi hỗ trợ khác nhau theo từng runtime. Modex không tuyên bố các agent có bộ tính năng tương đương. Hãy cài và đăng nhập runtime trên host trước khi dùng; bridge đang chạy không chứng minh provider đã xác thực hay inference hoạt động.

## Kết nối agent

1. Cài runtime trên host và đăng nhập provider theo quy trình bình thường của runtime đó.
2. Cài Modex rồi khởi động host service cho workspace. Service mặc định dùng Codex; OpenCode cần cấu hình backend riêng theo [hướng dẫn backend](../opencode-backend.md).
3. Bật đăng nhập SSH bằng public key, kiểm tra fingerprint của host key bên ngoài Modex, sau đó thêm host vào ứng dụng Android.
4. Mở hoặc tạo project rồi chọn runtime khi tạo chat mới. Antigravity chỉ xuất hiện trên kết nối dùng Codex sau khi host xác nhận CLI, đăng nhập và khả năng khôi phục phiên ACP đã sẵn sàng.

Chat hiện có tiếp tục dùng runtime và phiên native đã chọn. Kết nối host không khóa toàn bộ project hay chat vào một agent.

| Runtime | Có trong bản xem trước này | Giới hạn đã biết |
| --- | --- | --- |
| Codex (`100%`, 15/15) | Đường tích hợp đầy đủ nhất: chat, streaming, lịch sử, chọn model/effort, gửi nối lượt, tệp đính kèm, phê duyệt/câu hỏi, plan mode, permission profile, theo dõi context/quota, Goal có cấu trúc, xem subagent và đồng bộ phiên ngoài. | Một số khả năng và thao tác native của Codex nằm ngoài protocol bản xem trước; xem [tài liệu protocol](../history-contract.md) và [thiết kế](../design.md). |
| OpenCode (`100%`, 15/15) | Chat, streaming, lịch sử phân trang kèm nhảy prompt O(1), chọn model và mức suy nghĩ (`variants`, gồm đổi model khi steer), gửi nối lượt (kể cả khi đang chờ subagent), tệp đính kèm, ngữ cảnh project, phê duyệt/form, trạng thái công cụ, trạng thái context/token/quota (`threads/status`), bộ chọn primary agent/plan mode, permission profiles cấp phiên gốc (`:default` / `:read-only` / `:workspace` / `:danger-full-access` trên `Permission.Ruleset`), Goal có cấu trúc (`threads/goal/*`, song song `/goal`), xem transcript subagent trực tiếp (`oc-sub:`) đồng nhất trạng thái Running/đồng hồ/nút Stop, lệnh slash & skill gốc (`/`), vòng đời phiên (`rename`, `archive`, `fork`, `delete` hỗ trợ tombstone offline & tự dọn phiên đã xoá trên desktop), đồng bộ OpenCode desktop ngoài (`opencode serve --service`) và bàn giao `modex cli`. | Các tính năng OpenCode gốc nằm ngoài protocol bản xem trước của Modex. |
| Antigravity (`100%`, 15/15) | Chọn model, mức suy nghĩ và chế độ thực thi ngay từ **New chat** (kèm đổi model/thinking giữa lượt và bộ chọn model+effort **Orchestrator** Planner/Executor khi phiên rảnh), streaming, luồng suy nghĩ (reasoning), đồng hồ thời gian bền qua restart, thẻ tìm kiếm web/đọc file/lệnh shell, lịch sử phân trang kèm nhảy prompt O(1), gửi nối nhiều lượt liên tiếp, đính kèm đa phương tiện gốc (`audio`, blob `video/*`/`application/pdf`, `image/webp`/`gif`, tự rơi về tham chiếu đường dẫn khi vượt ngưỡng), quyền dùng một lần kèm xem trước diff nội tuyến & ngữ cảnh `_meta.antigravity.autoReview` và form gốc, `agy usage --json` + `turnUsage` (tự làm mới khi qua mốc reset), xem transcript subagent phân trang (`agy-sub:`), lệnh gốc (`/`), Goal có cấu trúc (`threads/goal/*`), rẽ nhánh ACP gốc `session/fork` (kèm `"Tạo nhánh từ đây"` trên từng tin nhắn), `session/close` khi lưu trữ/xoá và đồng bộ lịch sử từ máy tính. | Cần Antigravity CLI >= 1.5.17 cho gửi nối lượt/đính kèm, >= 1.5.28 cho `session/fork` gốc, và 1.5.30 (đã kiểm chứng) cho đa phương tiện `audio`/PDF/video gốc, nhãn `autoReview`, `turnUsage`, `agy usage --json` và bộ chọn Orchestrator. Kiểm soát quyền giữ nghiêm ngặt phê duyệt một lần (`allow_once`/`reject_once`) cùng chế độ thực thi ACP (`Default` / `Accept edits` / `Auto` / `Plan`) thay vì profile cấp phép vĩnh viễn. |
| Claude Code (`100%`, 15/15) | Streaming hai chiều `stream-json` & nút Dừng, lịch sử JSONL phân trang kèm nhảy prompt O(1) và đồng hồ thời gian bền qua restart, chọn model & effort (`low`–`max`, cả khi tạo mới lẫn trong phiên), gửi nối lượt giữa turn (`turn/steer`, kèm đính kèm & đổi model), luồng suy nghĩ (`thinking`), hoạt động tool & thẻ diff `Edit`/`Write`, phê duyệt tương tác `can_use_tool` & form `AskUserQuestion`, Plan mode & permission profile (`:default` / `:read-only` / `:workspace` / `:danger-full-access`), theo dõi context `%`, token usage & hạn mức 5h/7d OAuth (`get_usage` / `get_context_usage`), xem transcript subagent trực tiếp (`cc-sub:` + `stop_task`), lệnh & skills `/` gốc, Goal có cấu trúc (`threads/goal/*`), vòng đời phiên (`rename`/`archive`/`fork`/`delete`), tự phát hiện phiên & project `~/.claude/projects`, Checkpoint/Undo và `modex cli` realtime 2 chiều (cùng `--native` Ink TUI kèm live-tail JSONL). | Cần CLI `claude` đã đăng nhập trên host (`claude auth status` trả `loggedIn: true`). Trên host dùng API key (`rate_limits_available: false`), thanh quota 5h/7d OAuth tự ẩn sạch sẽ. Ink TUI gốc của Claude (`modex cli --native`) không có chế độ attach client-server cục bộ nên Android xem thụ động qua live-tail JSONL cho đến khi đóng TUI. |

Antigravity cần tải được danh sách model và hỗ trợ khôi phục phiên qua
ACP thì mới chọn được. Codex và OpenCode cần khởi tạo được bridge. Khi
gửi prompt, mỗi provider kiểm tra tài khoản và quota theo quy định riêng.

Ma trận này mô tả bản xem trước hiện tại. [Snapshot triển khai backend OpenCode](../opencode-backend.md) ghi lại một revision đã kiểm chứng trước đây và có thể chưa gồm phần project, form hay lịch sử tool mới hơn.

## Chat nhiều agent trong bản phát triển

### Project trung lập theo agent

Với host (`modex-host`) và ứng dụng Android mới, Modex tự quản lý sổ project trung lập riêng (`<supervisor_state>/agent-chats/projects.json`) gộp đọc cùng danh sách từ Codex Desktop, OpenCode Desktop và Claude Code (`~/.claude/projects`, khử trùng theo đường dẫn chuẩn). Mở menu **(+)** vùng ngón cái → **New project** trong Sessions để tạo trực tiếp thư mục mới ngay trên điện thoại (gõ hoặc chọn thư mục cha, tùy chọn `git init`, và mở ngay hộp thoại **New conversation** — không dùng `sudo` và báo rõ `permission denied` nếu tài khoản host không có quyền ghi) hoặc gắn **Existing folder**. Xoá project sẽ xoá vĩnh viễn các hội thoại đang hoạt động và lưu trữ thuộc project trên mọi runtime (chặn nếu có phiên đang bận hoặc chờ duyệt) và tuyệt đối không xoá file trên ổ cứng.

### Checkpoint & Undo

Với host hợp nhất (`modex-host --supervise`) và ứng dụng Android mới, Modex tự động chụp một snapshot workspace trong kho shadow Git tách biệt (`<supervisor_state>/agent-chats/checkpoints/`) trước mỗi lượt chạy của Codex, OpenCode, Antigravity hoặc Claude Code trong **project workspace**. Lịch sử `.git`, staging index và reflog của chính dự án không bao giờ bị đụng vào.

Mở menu chat (**…**) → **Checkpoints** để xem danh sách snapshot của hội thoại, xem trước danh sách file thay đổi (`+added · ~reverted · -removed`) và khôi phục file workspace mà vẫn giữ nguyên lịch sử trò chuyện. Trước khi ghi đè file, Modex chặn nếu workspace đang có lượt agent chạy hoặc có yêu cầu chờ duyệt (hoặc nếu file đích đã phình quá 10 MiB), tự động lưu một **Safety backup** trước rồi hiện thanh **Undo** trong chat để hoàn tác lại chỉ với một chạm. Chat độc lập (chat mới trong `~/Documents/Modex` và chat cũ trong `~/Documents/Codex`) không bật checkpoint.

### Vibe Code Studio (Xem trước trực tiếp, Tap-to-Inspect & Góp ý trực quan)

Với host mới (`modex-host`, bật năng lực `preview_tunnel`) và ứng dụng Android (`v0.1.0-dev.71+`, mở rộng ở `v0.1.0-dev.73`), Modex tự phát hiện các web dev-server đang chạy trong workspace (`127.0.0.1`, `localhost`, hoặc `::1`) và hiện thẻ **`Live app · [Open]`** ngay trong chat — hoặc mở menu chat (**…**) → **Preview** — mà không cần mở cổng ra mạng LAN hay internet công cộng.

- **Tự hiện thẻ Open & bấm link `localhost` ngay trong chat:** Khi mở chat hoặc ngay khi agent xong turn, Modex tự quét ngầm server thuộc workspace (kèm 1 nhịp thử lại cho server khởi động chậm) và hiện thẻ **Open** 1 chạm ngay trên khung soạn thảo. Bấm bất kỳ link `http://localhost:<port>/path` nào (link Markdown, inline backtick hay URL trần) trong chat sẽ mở thẳng đúng route đó trong Preview qua đường hầm SSH thay vì văng ra Chrome ngoài. Khi chưa có server nào chạy, bấm **Ask agent to start app** để nhờ agent đang mở tự khởi động dev server đúng stack.
- **Tự dò & thêm cổng tùy chỉnh:** `modex-host` tự quét dev-server loopback ở nền (`preview/list`) ưu tiên workspace hiện tại (lọc sạch daemon IDE/LSP/tunnel, cổng tạm ngoài workspace và socket không nói HTTP), đồng thời cho phép đăng ký cổng thủ công (`preview/register`, tối đa 32 mục) trong khi chặn các cổng nội bộ và DB phổ biến.
- **Đường hầm loopback mã hóa:** Android mở chuyển tiếp cổng SSH cục bộ theo nhu cầu (`127.0.0.1:<cổng tạm>` → cổng loopback trên host qua `direct-tcpip` RFC 4254), chạy đồng nhất trên cả Direct SSH lẫn Cloud Relay, tái sử dụng tunnel khi đổi route cùng cổng và tự đóng gọn khi đổi host hoặc tắt preview.
- **Sandbox, thanh Route, Tap-to-Inspect & gom lỗi hợp nhất:** `WebView` Android giữ tuyệt đối không `addJavascriptInterface`, khóa chặt HTTP cleartext vào đúng origin của tunnel (`network_security_config.xml` + bộ lọc điều hướng/subresource chặn `file://`, `content://`, `intent://` và quét chéo cổng loopback). Hỗ trợ **Mobile** / **Desktop `1280px`** thực, thanh **Route** thu gọn (Back / Forward / `/path`), thông báo **Code updated · Reload** sau lượt sửa, **Tap-to-Inspect** 1 chiều bóc tên component React/Vue/Svelte, `file:line` cùng CSS selector ngay cả khi thu phóng Desktop, và gom lỗi Console + HTTP `4xx`/`5xx` Network native (đã tự cắt query và header để không lộ bí mật).
- **Khoanh vùng góp ý & giọng nói:** bấm **Annotate** (hoặc khoanh trực tiếp từ phần tử vừa soi) để chụp khung hình sạch, khoanh tròn vùng UI cần sửa, tùy chọn đính kèm phần tử đã soi, lỗi console/network và đọc **Ghi chú giọng nói** (hiển thị tách biệt với khung nhập chữ, có thể xóa riêng), rồi bấm **Send to agent**. Modex ghép nét vẽ vào ảnh PNG/JPEG có giới hạn dung lượng, tải lên host qua SFTP và gửi `InputPart` có cấu trúc (`annotation` kèm `bounds` chuẩn hóa, `url`, `viewport` và `voice_note` nếu có) tới bất kỳ runtime nào (**Codex**, **Claude Code**, **Antigravity** hay **OpenCode**).

### Goal

Trong mọi chat **Codex**, **Claude Code**, **Antigravity** hoặc **OpenCode** với host và APK mới, mở menu chat rồi chọn **Goal**.
Modal cho nhập mục tiêu và ngân sách token tùy chọn, đồng thời xem trạng
thái, token đã dùng và thời gian. Pause dừng việc tự tiếp tục goal;
muốn ngắt lượt đang chạy thì dùng Stop (cũng tự tạm dừng goal do host quản lý).
Resume cho phép agent tiếp tục làm việc. Có thể sửa mục tiêu hoặc ngân sách
của goal hiện tại. Khi hết ngân sách, nhập mức mới cao hơn lượng đã dùng rồi
chọn **Update & resume**.

Với Codex (0.169.0+), goal dùng API gốc của Codex và đồng bộ trực tiếp với CLI.
Với Claude Code, Antigravity và OpenCode (trên host hợp nhất), Modex lưu trạng
thái goal có cấu trúc ngay trên host, tự động chạy các lượt kế tiếp cho đến khi
agent báo `[GOAL_COMPLETE]` (có chốt chặn an toàn 20 lượt tự động và kiểm soát
ngân sách token) và phát sự kiện `thread/goal/updated` / `thread/goal/cleared`
chuẩn cho Android và `modex cli`. Lệnh `/goal` gốc của OpenCode vẫn khả dụng qua `/`.

### Chọn runtime

Khi đã cập nhật cả host và Android, kết nối SSH một lần rồi chọn Codex,
OpenCode, Antigravity hoặc Claude Code trong **New chat**. Có thể lọc danh sách theo
agent. Các chat cùng project giữ agent và lịch sử riêng.

Đường OpenCode do Modex quản lý cần OpenCode từ 2.4 trong dòng 2.x. Nó
dùng cơ sở dữ liệu riêng trong thư mục trạng thái supervisor. Chat và
tài khoản OpenCode độc lập vẫn nằm trong hồ sơ hiện có. Hãy cấu hình
quyền truy cập provider trên host và kiểm tra model cần dùng trong hồ sơ
được quản lý trước khi làm việc.

Để đăng nhập OpenCode tương tác, đặt `supervisor_state` thành thư mục
trạng thái đã cấu hình trong Modex. Chạy bằng chính tài khoản người dùng
trên host, sau khi lần kiểm tra runtime đầu tiên đã tạo hồ sơ.

```sh
profile="$supervisor_state/agent-chats/opencode"
XDG_DATA_HOME="$profile/data" XDG_STATE_HOME="$profile/state" \
  OPENCODE_DB="$profile/data/opencode/opencode.db" opencode auth login --standalone
```

Làm mới danh sách agent sau khi đăng nhập.

## Dùng chung phiên trên terminal

Bộ chọn CLI hiện icon và kiểm tra từng agent độc lập. Có thể chọn Codex
khi AGY/OpenCode vẫn đang kiểm tra. Danh sách chat chỉ thuộc thư mục chạy
`modex cli` hoặc `--workspace` đã chỉ định, có phân giải đường dẫn symlink.
Đường dẫn project luôn hiện trong bộ chọn. Quay lại trang đã tải sẽ dùng
cache trong lần mở CLI đó; bấm `r` để tải lại session hoặc kiểm tra lại agent
đang chọn. Lỗi tải giữ nguyên màn hình để thử lại. Terminal không dùng
UTF-8 sẽ hiện icon ASCII.

Chạy `modex cli` trong terminal. Dùng ↑/↓ để chọn agent và phiên, Enter
để mở, Esc để quay lại. Chat mới dùng workspace hiện tại. Codex mở giao
diện terminal riêng.

OpenCode kết nối vào đúng server và phiên native do Modex quản lý.
Những tài khoản provider còn thiếu được nhập từ OpenCode trên host bằng
lệnh export/import của OpenCode. Tài khoản đã có trong hồ sơ Modex giữ
lựa chọn hiện tại. Khi TUI OpenCode mở, Modex theo dõi các lượt bắt đầu
từ terminal để Android nhận hoạt động và trả lời yêu cầu đang chờ. Thoát
TUI dừng theo dõi lượt mới, các lượt đã nhận vẫn tiếp tục chạy.

Antigravity và Claude Code không có chế độ attach client-server cục bộ từ
upstream (khác `codex --remote` hay `opencode --server`), nên mặc định
`modex cli` mở cả hai qua terminal dùng chung realtime của supervisor —
đồng bộ 2 chiều PC ↔ Android tức thì (streaming, gửi nối lượt, phê duyệt,
`/status`, `/skills`, `/mode`, `/stop`) mà không khóa điện thoại. Với Claude Code,
thêm cờ `modex cli --native` khi muốn mở thẳng Ink TUI gốc của Claude:
Android sẽ chuyển sang theo dõi live-tail thụ động từ JSONL cho đến khi
đóng TUI.

Giao diện dùng màu RGB theo nền terminal và hỗ trợ `NO_COLOR`. Khi đọc
từ pipe, CLI giữ giao diện theo dòng. Mở thẳng phiên đã lưu bằng
`modex cli --thread <id>`. Với OpenCode hoặc Antigravity, chạy từ
workspace của phiên hoặc chỉ định `--workspace`.

## Antigravity trong bản phát triển

Modex dùng lại đăng nhập Antigravity hiện có của tài khoản trên host.
Khi không có token file cũ, Modex dùng kho đăng nhập native và không ép
AGY sang chế độ SSH/headless chỉ đọc token file. Các profile đã có token
file và cấu hình rõ `AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` giữ cách cũ.
Nếu chính CLI cần đăng nhập, chạy bằng tài khoản trên host:

```sh
agy acp --login
```

Modex không sao chép hay di chuyển credential. Với profile file cũ,
giữ cùng cấu hình kho token lúc đăng nhập và lúc khởi động host.

Khi cả host và Android hỗ trợ tùy chọn phiên và tùy chọn khởi tạo Antigravity,
**New chat** tải danh mục từ `agy models` (`models/list`) để chọn sẵn model,
mức suy nghĩ và chế độ thực thi ngay khi tạo chat. Trong chat, bộ chọn hiển thị
các model và mức suy nghĩ do ACP cung cấp và có thể đổi khi chat đang rảnh.
Modex lưu lựa chọn đã xác nhận theo từng chat, giữ nguyên model/mức suy nghĩ khi
mở chat mới để triển khai plan, và đối chiếu lại với tùy chọn khả dụng khi mở
lại phiên. Host cũ và phiên ACP thiếu tùy chọn tiếp tục dùng model mặc định của
Antigravity. Antigravity >= 1.5.17 đưa chat mới vào danh sách khôi phục sau
lượt chat đầu tiên được ghi lại.

Trên bản hỗ trợ tìm chat gốc, Refresh danh sách Antigravity cũng tìm các
chat đã tạo bằng CLI AGY. Android nhóm theo workspace; bộ chọn terminal
giữ phạm vi workspace đang chọn. Modex cấp định danh ổn định cho từng chat
và chỉ tải lịch sử khi mở chat. Việc tìm chat không gửi prompt. Nếu không
tìm được, các chat đã lưu vẫn hiện; Refresh để thử lại sau khi xử lý kết nối
hoặc đăng nhập AGY. Workspace đã mất thư mục sẽ không được nhập vào.

Với host và Android hỗ trợ chế độ chạy, bấm tên mode trên ô nhập để chọn
trong các chế độ AGY cung cấp cho chat đó. Có thể gồm Default, Accept edits,
Auto và Plan; đọc mô tả vì mỗi chế độ thay đổi lúc AGY hỏi quyền. Chọn một
lần khi chat rảnh, tên mode đổi sau khi AGY xác nhận. Plan dùng hành vi gốc
của AGY, không thêm bước xác nhận kế hoạch riêng của Codex.

Modex nhớ mode đã xác nhận theo từng chat. Nếu AGY từ chối khôi phục hoặc
không còn cung cấp mode đó, prompt nháp vẫn được giữ và Send tạm bị khóa.
Refresh chỉ đọc các lựa chọn hiện tại, không thử lại thay đổi vừa lỗi.
Chọn rõ một mode, kể cả mode đang hiện, để xác nhận trước khi gửi tiếp.
Mở terminal AGY gốc sẽ bàn giao quyền chọn mode cho terminal; sau khi đóng,
kiểm tra lại mode đã làm mới trên Android. Cấu hình AGY toàn máy được giữ
nguyên. Host cũ không hiện bộ chọn này.

Với host và Android hỗ trợ câu hỏi native, form AGY tương thích hiện bằng
thẻ câu hỏi đang dùng cho các agent khác. Chọn đáp án hoặc **Other** để tự
nhập, trả lời đủ các câu rồi bấm **Submit answer**. **Cancel** gửi yêu cầu
hủy native khi form cho phép. Câu trả lời đi vào yêu cầu AGY đang chờ,
không trở thành prompt chat mới. Terminal Modex cũng hiện các lựa chọn
của từng câu. Form đang chờ được giữ khi kết nối lại cùng host đang chạy;
không thể trả lời lại form của lượt đã xong hoặc đã Stop. Schema chưa hỗ
trợ đi qua cơ chế hỏi dự phòng của AGY.

Với bản hỗ trợ command native, mở **+ → Commands & skills** trong chat AGY.
Danh sách gồm command và skill do chính phiên AGY công bố. Chọn một mục chỉ
điền `/tên` vào bản nháp; sửa tham số rồi bấm Send để chạy. Gõ `/` vẫn là
văn bản bình thường. Refresh đọc lại danh sách mà không gửi prompt; host cũ
ẩn mục này. `/goal` của AGY là command văn bản native, không phải modal Goal
có trạng thái và ngân sách của Codex.

Trên bản tương thích, đầu chat và Session status hiển thị dung lượng context
cùng tên gói tài khoản (`Plan`) do Antigravity báo về. Số token cập nhật theo
dữ liệu từ CLI và có thể cần đợi mẫu mới sau khi mở lại phiên native.

Khi host đã cập nhật, luồng suy nghĩ (`agent_thought_chunk`), đồng hồ thời gian
lượt chạy, thao tác tìm kiếm web, khám phá file và lệnh shell do Antigravity báo
về xuất hiện trong cuộc trò chuyện cả khi đang stream lẫn khi tải lại lịch sử.
Mở thẻ lệnh để xem output và mã thoát nếu có. Khi mở lại chat, Modex hiển thị
các hoạt động được Antigravity trả về trong lịch sử.

Khi Antigravity báo đã sửa file và gửi nội dung trước và sau khi sửa,
mở thẻ sửa file để xem các dòng thay đổi. Khi mở lại chat, Modex hiển thị
các bản sửa có trong lịch sử do Antigravity trả về. File quá lớn có thể
không xuất hiện, còn bản diff bị cắt sẽ có dòng báo trong thẻ.

Khi cả host lẫn Android đã cập nhật, tên do Antigravity tạo sẽ hiện ở
đầu chat và trong sidebar, kể cả sau khi kết nối lại. Chat cũ lấy lại
tên khi mở nếu Antigravity cung cấp tên đó.

Khi cả host lẫn Android đã cập nhật, dùng **Attach files** trong chat
Antigravity để gửi ảnh PNG, JPEG, GIF, WebP, file văn bản UTF-8 và file nhị
phân/media. Có thể gửi file riêng hoặc kèm lời nhắn. Mỗi tin nhắn gửi tối đa
tám file, mỗi file tối đa 20 MiB và tổng dữ liệu nhúng tối đa 8 MiB. Khả năng
nhận ảnh còn phụ thuộc model đang dùng. Sau khi host khởi động lại, Modex khôi
phục phần xem trước từ các đường dẫn file mà Antigravity trả về trong lịch sử.
Một số file đã gửi có thể không xuất hiện lại.

Với bản Modex host và Android tương thích cùng Antigravity CLI >= 1.5.17,
bấm Send lúc agent đang trả lời để gửi thêm prompt văn bản kèm tệp đính kèm vào
cùng phiên. Stop dừng lượt đang chạy nếu còn prompt chưa hoàn tất.

Bảng **Agents** hiển thị các subagent do Antigravity khởi chạy kèm trạng thái
đang chạy, hoàn tất hoặc lỗi theo thời gian thực. Khi có log phiên cục bộ của
Antigravity trên host, bấm vào một subagent (`agy-sub:`) để mở giao diện đọc
riêng, theo dõi prompt, suy nghĩ, hoạt động công cụ và tin nhắn trả về cả lúc
đang chạy lẫn trong lịch sử. Các mục cũ không có log subagent con vẫn chỉ hiển
thị trạng thái.

Trên host hỗ trợ ngữ cảnh duyệt quyền native, yêu cầu `run_command` của
Antigravity hiển thị đầy đủ câu lệnh, thư mục workspace gốc của phiên và loại
hành động trước khi chọn **Allow once** / **Decline** một lần. Nếu chi tiết
lệnh thiếu hoặc không rõ ràng, nút **Allow once** sẽ bị tắt và chỉ giữ
**Decline** (kèm hướng dẫn kiểm tra từ terminal gốc). Các phiên IDE được tìm
thấy mà `session/load` trả `-32002` sẽ tự chuyển sang `session/resume` khi ACP
hỗ trợ.
