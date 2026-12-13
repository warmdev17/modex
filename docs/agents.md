# Agent support

[English](agents.md) · [Tiếng Việt](vi/agents.md)

Runtime support is capability-specific. Modex does not claim feature parity between agents. Install and sign in to the runtime on the host before using it; a running bridge alone does not prove provider authentication or inference.

## Connect an agent

1. Install the runtime on the host and complete its normal provider sign-in there.
2. Install Modex and start the host service for the workspace. The default service uses Codex; OpenCode uses its explicit backend setup in the [backend guide](opencode-backend.md).
3. Enable SSH public-key access, verify the host-key fingerprint outside Modex, then add that host in the Android app.
4. Open or create a project and choose the runtime when creating a new chat. Antigravity appears on a Codex-backed connection only after the host probe confirms that its CLI, sign-in, and ACP session recovery are ready.

Existing chats keep their selected runtime and native session. Connecting a host does not bind every project or chat to one agent.

| Runtime | Available in this preview | Known gaps |
| --- | --- | --- |
| Codex (`100%`, 15/15) | Fullest path: chat, streaming, history, model/effort, live steering, attachments, supported approvals/questions, plan mode, permission profiles, context/quota monitoring, structured Goals, live subagent viewer, and external session sync. | Some native Codex capabilities and operations remain outside Modex's preview protocol; see the [protocol docs](history-contract.md) and [design](design.md). |
| OpenCode (`100%`, 15/15) | Chat, streaming, paged history with O(1) prompt jump, model and reasoning effort (`variants`, including mid-turn steer overrides), live steering (including during subagent wait), attachments, project context, approvals/forms, tool state, context/token/quota status (`threads/status`), primary agent/plan mode switcher, native session permission profiles (`:default` / `:read-only` / `:workspace` / `:danger-full-access` backed by `Permission.Ruleset`), structured Modex Goals (`threads/goal/*`, alongside native `/goal`), live subagent transcripts (`oc-sub:`) with unified waiting-subagent running/timer/Stop parity, native slash commands & skills (`/`), session lifecycle (`rename`, `archive`, `fork`, `delete` with offline external dismiss tombstones & desktop-delete pruning), external desktop OpenCode sync (`opencode serve --service`), and `modex cli` handoff. | Upstream OpenCode capabilities outside Modex's preview protocol. |
| Antigravity (`100%`, 15/15) | Model, thinking and execution mode selection in **New chat** (plus mid-turn model/thinking changes and idle **Orchestrator** Planner/Executor model+effort pickers), streaming, reasoning traces, persistent turn timers, rich tool activity, paged history with O(1) prompt jump, multi-steer live follow-ups, native multimodal attachments (inline `audio`, `video/*`/`application/pdf` blobs, `image/webp`/`gif`, with path fallback above size caps), one-time permissions with inline diff previews & `_meta.antigravity.autoReview` context and native forms, `agy usage --json` quota/plan tier & `turnUsage` (with reset-aware refresh), paginated live subagent transcripts (`agy-sub:`), native commands (`/`), structured Modex Goals (`threads/goal/*`), native ACP `session/fork` (including per-turn `"Fork from here"`), `session/close` on archive/delete, and external transcript sync. | Requires Antigravity CLI >= 1.5.17 for live follow-ups/attachments, >= 1.5.28 for native `session/fork`, and 1.5.30 (verified) for native multimodal `audio`/PDF/video blobs, `autoReview` escalation context, `turnUsage`, `agy usage --json`, and Orchestrator role pickers. Permission control maps through strict one-time approvals (`allow_once`/`reject_once`) and ACP execution modes (`Default` / `Accept edits` / `Auto` / `Plan`) rather than persistent allow-always profiles. |
| Claude Code (`100%`, 15/15) | Bidirectional `stream-json` streaming & Stop, paged JSONL history with O(1) prompt jump & persistent turn timers, model & effort (`low`–`max`, New chat + in-session), live mid-turn steering (`turn/steer`, with attachments & model switch), thinking traces, tool activity & `Edit`/`Write` diff cards, interactive `can_use_tool` approvals & `AskUserQuestion` forms, Plan mode & permission profiles (`:default` / `:read-only` / `:workspace` / `:danger-full-access`), live context `%`, token usage & OAuth 5h/7d quota (`get_usage` / `get_context_usage`), live subagent transcripts (`cc-sub:` + `stop_task`), native commands & skills (`/`), structured Modex Goals (`threads/goal/*`), session lifecycle (`rename`/`archive`/`fork`/`delete`), external `~/.claude/projects` session & project discovery, Checkpoints/Undo, and 2-way realtime `modex cli` (plus `--native` Ink TUI with JSONL live-tailing). | Requires `claude` CLI authenticated on the host (`claude auth status` reporting `loggedIn: true`). On API-key hosts where `get_usage` reports `rate_limits_available: false`, OAuth 5h/7d quota bars remain hidden cleanly. Claude's native Ink TUI (`modex cli --native`) has no upstream local client-server attach mode, so Android watches passively via JSONL live-tailing until it closes. |

Antigravity must return a model catalog and support ACP session recovery
before the picker enables it. Codex and OpenCode must initialize their
bridges. Each provider applies its own account and quota requirements when
you send a prompt.

This matrix describes the current preview. The [OpenCode backend implementation snapshot](opencode-backend.md) records an earlier verified revision and may not include newer projects, forms, or tool-history work.

## Shared agent chats in development builds

### Agent-Neutral Projects

On an updated host (`modex-host`) and Android app, Modex manages its own agent-neutral project registry (`<supervisor_state>/agent-chats/projects.json`) merged with read-only Codex Desktop, OpenCode Desktop, and Claude Code (`~/.claude/projects`) discovery (deduplicated by canonical path). Open the thumb-zone **(+)** menu → **New project** in Sessions to create a new writable folder directly from Android (with editable parent path, optional `git init`, and immediate **New conversation** handoff — never elevating with `sudo` and reporting `permission denied` if the host user lacks write access) or attach an **Existing folder**. Deleting a project permanently removes its active and archived conversations across runtimes while refusing if any target session is busy or awaiting approval; workspace files on disk are never deleted.

### Checkpoints & Undo

On an updated unified host (`modex-host --supervise`) and Android app, Modex automatically captures a lightweight workspace snapshot in an isolated private shadow Git store (`<supervisor_state>/agent-chats/checkpoints/`) before each Codex, OpenCode, Antigravity, or Claude Code turn inside a **project workspace**. Your project's own `.git` history, staging index, and reflog are never touched.

Open the chat menu (**…**) → **Checkpoints** to inspect snapshots for the current conversation, preview the exact file diff (`+added · ~reverted · -removed`), and restore workspace files while leaving chat history intact. Before overwriting files, Modex refuses if any agent turn or pending approval is active in the workspace (or if a target file grew above 10 MiB), automatically saves a **Safety backup** checkpoint first, and displays an **Undo** banner in the chat to revert the restore in one tap. Standalone chats (new chats under `~/Documents/Modex` and legacy `~/Documents/Codex`) do not capture or restore checkpoints.

### Vibe Code Studio (Live Preview, Tap-to-Inspect & Visual Feedback)

On an updated host (`modex-host`, advertising capability `preview_tunnel`) and Android app (`v0.1.0-dev.71+`, expanded in `v0.1.0-dev.73`), Modex automatically surfaces running workspace dev servers (`127.0.0.1`, `localhost`, or `::1`) via a compact **`Live app · [Open]`** card in chat—or open chat menu (**…**) → **Preview**—without exposing any port to LAN or the public internet.

- **Zero-friction Auto-Open & chat `localhost` links:** When opening a chat or after an agent turn finishes, Modex silently checks for listening workspace servers (plus a cold-start retry) and shows a 1-tap **Open** card right above the composer. Clicking any `http://localhost:<port>/path` link (Markdown link, inline backticks, or bare URL) in chat opens that exact route inside Preview over the SSH tunnel instead of external Chrome. When no server is running yet, tap **Ask agent to start app** to let the active agent boot the repo's dev server.
- **Discovery & custom ports:** `modex-host` discovers listening loopback dev servers in the background (`preview/list`) prioritized by the active conversation's workspace (filtering desktop/IDE/LSP/tunnel daemons, non-workspace ephemeral ports, and non-HTTP sockets), and lets you register custom loopback ports (`preview/register`, up to 32 targets) while blocking internal Modex/OpenCode/supervisor and DB ports.
- **Encrypted loopback tunnel:** Android opens an on-demand SSH local port forward (`127.0.0.1:<ephemeral>` → host loopback port via RFC 4254 `direct-tcpip`) that works identically over both Direct SSH and Cloud Relay, reusing the live tunnel across route switches on the same port and tearing down automatically on host switch or disconnect.
- **Sandboxed preview, Route bar, Tap-to-Inspect & unified issues:** The Android `WebView` keeps zero `addJavascriptInterface` and restricts cleartext HTTP strictly to the active tunnel origin (`network_security_config.xml` + navigation/subresource filters blocking `file://`, `content://`, `intent://`, and cross-port loopback probing). Includes **Mobile** / true `1280px` **Desktop** viewports, a collapsible **Route bar** (Back / Forward / `/path`), post-edit **Code updated · Reload** cue, one-shot **Tap-to-Inspect** resolving React/Vue/Svelte component names, `file:line`, and CSS selectors across zoomed viewports, and unified Console + native HTTP `4xx`/`5xx` Network error capture (with query strings and headers stripped).
- **Circle-to-Annotate & voice feedback:** Tap **Annotate** (or annotate directly from an inspected element) to freeze a clean frame, circle or mark the exact UI region, optionally attach the inspected element, console/network issues, and a **Voice note** (Android speech recognition, editable/clearable separately from typed text), and tap **Send to agent**. Modex composites the strokes onto a bounded PNG/JPEG, uploads it via SFTP, and sends structured `InputPart` entries (`annotation` with normalized `bounds`, `url`, `viewport`, plus optional `voice_note`) to any active runtime (**Codex**, **Claude Code**, **Antigravity**, or **OpenCode**).

### Goals

On any **Codex**, **Claude Code**, **Antigravity**, or **OpenCode** chat with an updated host and Android app, open the chat menu
and choose **Goal**. The modal creates a structured goal with an optional
token budget and shows the objective, status, tokens used and elapsed time.
Pause disables goal continuation; use Stop separately to interrupt the
current turn (which also pauses an active host-managed goal). Resume explicitly
allows the agent to continue working. Edit an existing goal to change its
objective or budget. A budget-limited goal requires a budget above its recorded
usage before **Update & resume**.

For Codex (0.169.0+), goals use Codex's native goal API and follow native CLI
updates. For Claude Code, Antigravity, and OpenCode (unified host), Modex
persists structured goals on the host, drives autonomous follow-up turns until
the agent signals `[GOAL_COMPLETE]` (guarded by a 20-turn safety cap and
token-budget enforcement), and emits standard `thread/goal/updated` /
`thread/goal/cleared` events to Android and `modex cli`. OpenCode's native
`/goal` slash commands also remain accessible via `/`.

### Runtime selection

With an updated host and Android app, open one SSH connection and choose
Codex, OpenCode, Antigravity, or Claude Code in **New chat**. The sidebar can filter by
agent. Chats in the same project keep their own agent and history.

The managed OpenCode path requires OpenCode 2.4 or later in the 2.x series.
It keeps its own database in the supervisor state directory. Existing
standalone OpenCode chats and accounts stay in their existing profiles.
Provider access must be configured for the managed runtime on the host.
Verify the requested provider and model in that profile before starting work.

For an interactive OpenCode login, set `supervisor_state` to the state
directory configured in Modex. Run the login as the same host user, after
the first runtime check has initialized the profile.

```sh
profile="$supervisor_state/agent-chats/opencode"
XDG_DATA_HOME="$profile/data" XDG_STATE_HOME="$profile/state" \
  OPENCODE_DB="$profile/data/opencode/opencode.db" opencode auth login --standalone
```

Refresh the agent list after signing in.

## Shared terminal sessions

Run `modex cli` in a terminal. Use ↑/↓ to choose an agent and a session,
Enter to open it, and Esc to go back. A new conversation uses the current
workspace. Codex opens its native terminal UI.

The picker shows agent icons and checks optional runtimes independently;
Codex can be selected while those checks finish. Conversations are scoped
to the directory where you run `modex cli` (or explicit `--workspace`),
including symlink resolution. The selected project path stays visible.
Returning to a previously loaded page reuses it for this picker invocation.
Press `r` to reload sessions or recheck the selected agent. A failed list
stays on screen for retry. Icons fall back to ASCII in non-UTF-8 locales.

OpenCode attaches to Modex's managed server and native session. Missing
provider credentials are imported from the host's existing OpenCode
account through its supported export/import commands. Existing accounts
in the managed profile keep their selection. The OpenCode handoff watches
that session for terminal-originated turns, so Android can receive its
activity and answer pending requests. Exiting the terminal releases the
watch while accepted turns keep running.

Antigravity and Claude Code have no upstream local client-server attach mode
(unlike `codex --remote` or `opencode --server`), so `modex cli` opens both
through Modex's shared realtime supervisor chat terminal by default — keeping
PC and Android synced live in both directions (streaming, steering, approvals,
`/status`, `/skills`, `/mode`, `/stop`) without locking out mobile. For Claude Code,
pass `modex cli --native` when you explicitly want Claude's native Ink TUI:
mobile switches to passive live-tail viewing of the session JSONL until the
native terminal closes.

The UI uses RGB accents for the terminal theme and respects `NO_COLOR`.
Piped input keeps the line-oriented interface. Open a saved session
directly with `modex cli --thread <id>`. For OpenCode or Antigravity, run
from the session's workspace or pass its directory with `--workspace`.

## Antigravity in development builds

Modex reuses the host user's existing Antigravity login. Current native
credential storage is used without forcing SSH/headless file storage when
no legacy token file exists. Existing file-based logins and explicit
`AGY_CLI_FORCE_FILE_TOKEN_STORAGE=1` configurations keep their previous path.
If the native CLI itself needs sign-in, run this as the host user:

```sh
agy acp --login
```

No credentials are copied or moved by Modex. On older file-based setups,
keep the same storage setting when signing in and starting the host.

When both the host and the Android app support Antigravity session and start
options, **New chat** loads the catalog from `agy models` (`models/list`) so
you can choose the initial model, thinking level, and execution mode up front.
Inside a chat, the model picker shows the model and thinking choices reported
by ACP. Change them while the chat is idle. Modex remembers the confirmed
choices for that chat, preserves the selected model and thinking level when
implementing a plan in a fresh chat, and checks them against available options
when reopening it. Older hosts and ACP sessions without options use
Antigravity's default model. Antigravity >= 1.5.17 lists a new chat for restart
recovery after its first recorded turn.

With native-discovery builds, refreshing the Antigravity list also finds
conversations created in AGY's own CLI. Android groups them by workspace;
the terminal picker stays in its selected workspace. Modex assigns each
conversation a stable local identity and loads its history only when opened.
Discovery does not send a prompt. Saved conversations remain visible if
discovery is unavailable; refresh to retry after fixing AGY's connection or
sign-in. Missing workspace folders are not imported.

With matching execution-mode builds, tap the mode above the composer to
choose from the modes reported for that chat. Choices can include Default,
Accept edits, Auto and Plan; read each description because they change when
AGY asks for permission. A tap applies one choice while the chat is idle,
and the displayed mode changes after acknowledgement. Plan uses AGY's native
behavior and does not add Codex's plan-confirmation actions.

Modex remembers the confirmed mode for that chat. If AGY rejects restoring it
or no longer offers it, the draft stays in place and sending pauses. Refresh
reads the available choices without retrying the failed change. Explicitly
choose a mode, including the current one, to confirm it before sending again.
Opening the native AGY terminal hands mode control to that terminal; after
closing it, check Android's refreshed mode before continuing. Global AGY
settings are unchanged. Older hosts do not show this picker.

With matching native-question builds, supported AGY input requests appear as
the same question cards used by the other agents. Select an answer or choose
**Other** to write your own, answer each question, then tap **Submit answer**.
**Cancel** returns a native cancellation when the form offers it. Responses
go to the waiting AGY request rather than becoming a new chat prompt. The
Modex terminal displays each question's choices too. Pending forms survive
reattaching to the same running host; finished or stopped turns cannot be
answered again. Unsupported schemas remain in AGY's native fallback path.

With native-command builds, open **+ → Commands & skills** in an AGY chat.
Search the commands and installed skills reported by that native session.
Selecting one inserts its `/name` into the draft; edit its arguments and tap
Send when ready. Selection never executes a command. Typing `/` alone keeps
normal text behavior. Refresh reloads the catalog without sending a prompt;
older hosts hide this entry. AGY's `/goal` is a native text command, not the
structured Codex Goal modal described above.

On compatible builds, the header and Session status show the context window
and account plan tier reported by Antigravity. The context count updates as the
CLI reports usage and can be unavailable until the next sample after reopening a
native session.

With an updated host, reasoning traces (`agent_thought_chunk`), turn duration
timers, web searches, file exploration summaries, and shell commands reported by
Antigravity appear in the chat timeline during streaming and when reopening
history. Expand a command to see the available output and exit code. Reopening a
chat restores the activities included in native history.

When Antigravity reports a completed file edit with before-and-after
text, expand the file change card to see the changed lines. Reopening
the chat shows the edits included in native history. Large snapshots
may be omitted, and the preview marks clipped diffs.

With matching Modex builds, the title Antigravity generates appears in the
chat header and sidebar and is retained when reconnecting. Older chats recover
their native title when reopened if Antigravity supplies one.

With a compatible host and Android build, use **Attach files** in an
Antigravity chat to send PNG, JPEG, GIF, or WebP images, UTF-8 text files, and
binary or media files. You can send a file on its own or include a prompt. Each
message can carry up to eight files, up to 20 MiB per file and up to 8 MiB in
total for embedded payloads. Antigravity controls model access to image input.
After a host restart, attachment previews are reconstructed from the local file
references included in native history. Some sent files may be absent from that
history.

With matching Modex builds and Antigravity CLI >= 1.5.17, tap Send while a
response is streaming to steer the active turn with a follow-up prompt and
optional attachments in the same session. Stop applies to the native session
while its prompt requests are still running.

The **Agents** panel shows subagents launched by Antigravity with live running,
completed, and error status. When Antigravity's local session logs are present
on the host, tap a subagent (`agy-sub:`) to open its read-only conversation and
follow its prompt, reasoning, tool activity, and messages in real time or from
history. Legacy invocation entries without local child logs remain status-only.

On hosts with native permission review context, Antigravity `run_command`
approvals display the complete command line, the session's base workspace
directory, and the action kind before one-time **Allow once** / **Decline**.
If command details are incomplete or ambiguous, **Allow once** is disabled
and only **Decline** (plus native-terminal review) is offered. Discovered IDE
sessions whose ACP `session/load` returns `-32002` automatically fall back to
`session/resume` when advertised by ACP.
