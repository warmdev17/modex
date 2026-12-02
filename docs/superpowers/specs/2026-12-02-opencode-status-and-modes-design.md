# OpenCode Session Status, Context Usage & Primary Agent Switching Design

## Intent

Close the two highest-value OpenCode gaps in Phase 2 (`p2-opencode-parity`):
1. **`m1-opencode-status`**: Show live **Context %**, latest-turn/cumulative token usage, and best-effort OpenCode Go usage limits in Modex's existing chat header and Session Status sheet via `threads/status` and live `thread/tokenUsage/updated`.
2. **`m2-opencode-modes`**: Repurpose the existing composer **Mode** slot (currently `Default / Plan` on Codex) and Session sheet **Mode** card so OpenCode sessions switch between visible **primary agents** returned by OpenCode (`GET /api/agent` + `POST /api/session/{id}/agent`), syncing live via `session.agent.selected`.

## Verified OpenCode v2.4.x Native Contracts

Probed directly against `opencode v2.4.3` (`/openapi.json` and live isolated `opencode serve`):
- `GET /api/model?location[directory]=...` includes `limit.context` (integer context window tokens) on each `Model.Info`.
- `GET /api/session/{id}` returns `agent` (optional, empty until switched/set), `model` (`providerID`, `id`, `variant`), `tokens` (cumulative `{input, output, reasoning, cache: {read, write}}`), and `cost`.
- `GET /api/session/{id}/context` returns the active context messages since the last compaction; the latest `type == "assistant"` message with non-zero `tokens` gives exact latest-step context occupancy (`input + cache.read + cache.write + output + reasoning`). Missing/zero data stays unavailable (`nil`), never faked as `0%`.
- `GET /api/experimental/usage/limits?location[directory]=...` returns nullable `UsageLimits.Info` (including `go.rolling` / `go.weekly` with `percent`, `limited`, `resetsAt` ms). Best-effort only: 404/null/errors never fail `threads/status`.
- `GET /api/agent?location[directory]=...` lists available agents with `id`, `name`, `description`, `mode` (`"primary" | "subagent" | "all"`), and `hidden` (boolean). Custom primary agents from `opencode.jsonc` (e.g. `builder`, `quick-answer`) appear alongside built-in `build` and `plan`.
- `POST /api/session/{id}/agent` with `{"agent": "<id>"}` returns `204 No Content` and broadcasts SSE `session.agent.selected` (`{sessionID, agent, previous}`).
- SSE `session.step.ended` carries per-step `tokens`; `session.usage.updated` carries cumulative session `tokens`; `session.compaction.ended` resets active context window occupancy.

## Approaches Considered

1. **Fixed `Default`/`Plan` binary toggle**: maps `"plan"` ↔ `"build"`. Rejected because users configure custom primary agents in `opencode.jsonc` (e.g. `builder`, `quick-answer`) and need to switch between all visible primary agents.
2. **Reuse existing Mode slot + `threads/mode` for dynamic OpenCode primary agents (Chosen)**: keeps Modex's existing `session_status` + `plan_mode` capability flags, extends `session` with optional `available_modes: [{id, label, description}]`, lets `collaboration_mode` carry the active OpenCode primary agent ID, and turns the existing composer Mode slot + Session sheet Mode card into a compact primary-agent switcher on OpenCode while leaving Codex (`Default`/`Plan`) and Antigravity (`Execution mode`) completely unchanged.

## Wire Contracts

- **Capabilities**: OpenCode advertises `"session_status"` and `"plan_mode"` alongside `"session_lifecycle"` and `"session_rename"` (and `"projects_read"` in standalone `--backend opencode`).
- **`threads/status`**:
  - Params: `thread_id`, `workspace`, optional `force_reload` (boolean).
  - Response:
    - `session`: `thread`, `model`, optional `effort`, `collaboration_mode` (active primary agent ID, falling back to configured `default_agent` / `"build"` / first primary agent), `available_modes` (non-hidden `mode == "primary" || "all"` agents).
    - `token_usage`: `{last: {totalTokens}, total: {totalTokens}, modelContextWindow}` (omitted / `null` when unavailable).
    - `rate_limits`: optional OpenCode Go `{limitId: "opencode", limitName: "OpenCode Go", planType: "OpenCode Go", primary: (5h/300m), secondary: (7d/10080m)}` or `null`.
- **`threads/mode`**:
  - Params: `thread_id`, `workspace`, `mode` (non-empty primary agent ID validated against visible primary agents from `GET /api/agent`), optional `model` & `effort` (accepted for compatibility; switching agent does not mutate model).
  - Rejected while a turn is active on the session.
  - Calls `POST /api/session/{id}/agent`, re-reads session, returns updated `session` object (with `collaboration_mode` and `available_modes`).
- **Live events**:
  - `session.step.ended` / `session.usage.updated` → `thread/tokenUsage/updated` (with cached model context window when known).
  - `session.compaction.ended` → `thread/tokenUsage/updated` with `tokenUsage: null`.
  - `session.agent.selected` → `thread/settings/updated` with `collaborationMode.mode`.
  - Session-level SSE events are handled even when no turn is currently active.

## Non-Goals

- `plans/respond` remains Codex/Antigravity only (`plans/respond` stays unsupported on OpenCode and guarded on Android).
- Subagents (`m3`), Goals/Commands (`m4`), and External CLI DB sync (`m5`) stay in their own subsequent modules.
