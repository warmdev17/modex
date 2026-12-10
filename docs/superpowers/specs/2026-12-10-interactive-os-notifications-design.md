# Interactive Android OS Notifications (`notification_context` + Action Pills & Direct Reply)

- **Date:** 2026-12-10
- **Status:** Accepted (Approach C: paired `modex-host` + Android)
- **Target Release:** `v0.1.0-dev.76` (Android `versionCode 123`)

## Overview

Enable Android users to respond to agent decisions, questions, plans, and completed turns directly from OS notifications (Action Pills up to 3 buttons and inline `RemoteInput` Direct Reply) for both the active foreground session and background sessions running on connected hosts.

## Protocol & Privacy Contract (`modex-host`)

### Local SSH/Relay Events (`turn/completed`)
- On successful turn completion (`turn.status == "completed"`), `modex-host` attaches an additive object `params.notification_context` over the authenticated local SSH/Relay event stream across all four runtimes (Codex, Antigravity, Claude Code, OpenCode):
  ```json
  {
    "workspace": "/abs/path",
    "reply_supported": true,
    "preview": "bounded single-line snippet (<= 140 runes)",
    "pending_plan": { "turn_id": "...", "item_id": "..." },
    "queued_questions": {
      "item_id": "...",
      "questions": [
        { "title": "...", "options": ["A", "B"] }
      ]
    }
  }
  ```
- **Antigravity:** Emits `notification_context` directly inside `finishTurnLocked` when `outcome.status == "completed"`, setting `pending_plan` if `c.Mode == "plan"` and the plan receipt is unclaimed.
- **Unified Enricher (`cmd/modex-host/notification_context.go`):** Tracks transient per-thread state from `turn/started`, `item/completed`, `item/agentMessage/delta`, `plan/resolved`, and outbound/inbound command metadata (bounded to 256 threads) to enrich Codex, Claude Code, and OpenCode `turn/completed` events, and passes through Antigravity events (filling `workspace` only if absent).
- **Non-completed / interrupted turns:** Omit `notification_context`.

### Strict Cloud/FCM Privacy Boundary (`modex-cloud`)
- `hostPushEmitter.Observe` (`cmd/modex-host/push.go`) continues emitting strictly metadata-only `relayproto.PushEvent` envelopes.
- `preview`, `pending_plan`, `queued_questions`, `workspace`, and commands are NEVER forwarded to `modex-cloud` or Firebase Cloud Messaging.

## Android Client Contract

### Action Planning Rules (Max 3 OS Actions)
When posted from a live host session (not a cold remote FCM wake):
1. **Proposed Plan (`pending_plan != null`):** Exactly 3 pill actions — `Thực thi` (`Implement`), `Phiên mới` (`New chat`), `Giữ Plan` (`Stay in Plan`). Uses `ACTION_REQUIRED_CHANNEL_ID`.
2. **Questions (`decision_kind == "question"` or `queued_questions`):** Uses `ACTION_REQUIRED_CHANNEL_ID`.
   - Single question (`questions.size == 1`):
     - Free-text (0 options): 1 Direct Reply (`Trả lời` / `Reply`).
     - `1..2` options with custom input allowed: up to 2 option pills + 1 Direct Reply (`Trả lời…` / `Reply…`) with `setChoices`.
     - `1..3` options without custom input: up to 3 option pills.
   - Multiple questions (`> 1`) or `> 3` closed options: 0 actions (tap opens the full form in Modex).
3. **Approvals (`decision_kind == "approval"`):** Uses `ACTION_REQUIRED_CHANNEL_ID`.
   - Shell/command approvals (default-on): summary of command/reason displayed in the notification body; up to 3 pills from `Cho phép` (`Allow once`), `Từ chối` (`Decline`), `Hủy` (`Cancel`).
   - File change approvals (`item/fileChange/requestApproval`): NEVER offer `Cho phép` / `Allow` without inspecting the diff (`Từ chối` / `Hủy` only).
4. **Completed Turn (`turn_completed`, no plan or queued question):** Uses `TURN_UPDATES_CHANNEL_ID`. 1 Direct Reply (`Nhắn tiếp` / `Reply`) when `reply_supported == true`.
5. **Cold Remote FCM Push / Lock Screen Privacy:**
   - Cold remote FCM pushes render 0 action buttons and no private preview text.
   - When `hideTitlesOnLockScreen` is enabled, `publicVersion` (`VISIBILITY_PRIVATE`) strips all preview/command/question snippets and includes 0 action buttons.
   - All builders keep `.setAllowSystemGeneratedContextualActions(false)` and `NotificationCompat.CATEGORY_STATUS`.

### Security, Single-Use Idempotency & Background Dispatch
- `NotificationActionReceiver` is registered with `android:exported="false"`.
- Every `PendingIntent` uses an explicit `ComponentName` intent (`FLAG_IMMUTABLE` for pills; `FLAG_MUTABLE` only for `RemoteInput` replies as permitted with explicit `exported="false"` receiver on Android 14–16).
- Each button carries a single-use random `token` registered in `ModexNotifier`. Consuming a token atomically invalidates all sibling buttons for that notification and updates the notification (`setOnlyAlertOnce(true)`, no actions) to *"Đang gửi…"* (`"Sending…"`).
- Uncertain/disconnected state: if the target host `ModexViewModel` is disconnected when an action triggers, Modex NEVER queues or replays the action silently — it updates the notification to *"Mất kết nối máy chủ — chạm để mở Modex"*.
- `ModexViewModel` resolves runtime capabilities per thread (`capabilitiesForAgent(agent)`) so replying to a background Codex/Claude/OpenCode/Antigravity thread succeeds without altering the foreground `selected` thread.
