# Phase 4 Design Spec: Agent Readiness, Host Multi-Account Switching & 4-Role Orchestrator

- **Date:** 2026-12-10
- **Status:** Approved for Phase 4A implementation (Phase 4B seam defined below)
- **Scope:**
  - **Phase 4A (Milestone 1 — this release `v0.1.0-dev.80` / `versionCode 127`):** Real per-provider auth readiness, host-side multi-account profile isolation & switching (`codex`, `claude`, `opencode`, honest read-only `antigravity`), persistent 4-role orchestrator configuration (`planner`, `implementer`, `reviewer`, `deployer`), and Android `AgentOrchestratorSheet` UI.
  - **Phase 4B (Milestone 2 — follow-up):** Cross-provider DAG execution engine under `conv_*` + `ExecutionBinding`, isolated git worktrees, and Android `WorkspacePane.ORCHESTRATOR` timeline.

---

## 1. Boundaries & Security Guarantees

1. **Host-side Credential Isolation:** All OAuth tokens, API keys, and profile home/config directories remain strictly on the execution host under `0700` directories and `0600` files (`O_NOFOLLOW` on Unix, non-symlink file validation on Windows). Secrets, tokens, environment keys, or raw `opencode auth export` payloads are **never** stored in `accounts.json` / `orchestrator.json`, logged, transmitted over RPC, pushed to Modex Cloud, or sent to Android.
2. **Additive Capabilities:** Unified `modex-host` (`codex` supervisor mode) advertises `"agent_accounts"` and `"orchestrator_config"` in `ready.capabilities`. Older Android APKs safely ignore unknown capability flags and new `agents/list` fields.
3. **Never Treat Installed as Ready:** Every runtime reports concrete `installed`, `ready`, `auth_status`, `auth_summary`, and actionable `reason` when not ready. Unready agents cannot be silently assigned to Orchestrator roles.

---

## 2. Host Runtime Accounts (`internal/accounts`)

### 2.1 Per-Provider Account Isolation

| Runtime | Isolation Mechanism | Auth Probe Command | Multi-Account Switching | Login Flow |
| --- | --- | --- | --- | --- |
| `codex` | `CODEX_HOME=<stateDir>/accounts/codex/<id>` (empty = host default) | `codex login status` | Hot-swaps `sharedBackend` `app-server` with busy/pending/client guard | In-app device code (`codex login --device-auth` -> URL + user code) |
| `claude` | `CLAUDE_CONFIG_DIR=<stateDir>/accounts/claude/<id>` (empty = host default) | `claude auth status` JSON | Updates `claude.Router` `configDir`, clears caches, closes idle workers (busy-guarded) | Host CLI helper (`CLAUDE_CONFIG_DIR=... claude auth login`) + Refresh |
| `opencode` | Native OpenCode integrations/credentials | `opencode auth list --format json` | Runs `opencode auth switch <integration> <credential_id>` (busy-guarded via `HasActiveTurn`) | Host CLI helper (`opencode auth login`) + Refresh |
| `antigravity` | Host `~/.gemini` / `agy` daemon | Host `Antigravity` probe | Read-only (`multi_account: false`), honest note about host Google login | Unsupported in-app (`"Antigravity manages Google authentication directly on the host."`) |

### 2.2 Storage (`<stateDir>/accounts/accounts.json`)

- File mode `0600` inside `0700` dir, written atomically via temp file + rename under mutex.
- Profile IDs match `^[a-z0-9][a-z0-9_-]{0,31}$` and forbid `"default"`, `".."`, path separators, or control bytes.
- Persists only non-secret profile metadata (`{id, label, created_at}`) per runtime and `active` mapping (`runtime -> account_id`).

### 2.3 RPC Contract

- **`agents/list`** (enriched, backward compatible): adds `auth_status`, `auth_summary`, `active_account_id`, `active_account_label`, `multi_account` to each runtime entry.
- **`accounts/list`** `{agent?}` -> `{data: [{agent, label, multi_account, installed, ready, auth_status, auth_summary, reason, active_account_id, note, accounts: [{id, label, active, ready, auth_summary, integration, removable, created_at}]}]}`
- **`accounts/create`** `{agent, label}` -> `{agent, account, accounts}` (`codex` and `claude`)
- **`accounts/switch`** `{agent, account_id, integration?}` -> refuses if active turn/pending decision/CLI client blocks swap; refreshes readiness cache and emits `accounts/updated`.
- **`accounts/delete`** `{agent, account_id}` -> refuses `"default"` or currently active profile; deletes only validated profile subdirectory.
- **`accounts/login/start`** `{agent, account_id}` -> returns `{login_id, mode: "device_code" | "host_cli" | "unsupported", ...}`; emits `accounts/login/updated` (`completed` / `failed` / `cancelled`) and `accounts/updated` on exit.
- **`accounts/login/cancel`** `{login_id}` -> cancels running device-auth child cleanly.

---

## 3. Orchestrator Role Config (`internal/orchestrator`)

### 3.1 Canonical Roles & Persistence (`<stateDir>/orchestrator.json`)

- Canonical roles: `planner`, `implementer`, `reviewer`, `deployer`.
- Schema:
  - `version`: `1`
  - `roles`: `map[role] -> {agent, account_id, model, effort}`
  - `worktree_isolation`: `bool` (default `true`)
  - `require_plan_approval`: `bool` (default `true`)
  - `require_deploy_approval`: `bool` (default `true`)
- **`orchestrator/config/get`** `{workspace?}`:
  - Resolves all 4 roles against live readiness & account options.
  - When a role is unassigned (`agent == ""`), computes smart defaults across `ready == true` agents preferring distinct providers before cycling.
  - When a previously saved role points to an agent/account that is no longer ready, keeps the saved assignment and surfaces `ready: false` + concrete `reason` so the user knows why.
- **`orchestrator/config/set`** `{roles, worktree_isolation, require_plan_approval, require_deploy_approval, workspace?}`:
  - Rejects unknown roles, unknown agents, any agent whose live probe reports `ready == false` (returning its concrete missing requirement), and invalid `account_id` values.
  - Persists atomically (`0600`) and emits `orchestrator/config/updated`.

---

## 4. Android UI (`AgentOrchestratorSheet.kt`)

- Entry point: `SheetActionRow` **`Agents & Orchestrator`** / **`Agent & Điều phối`** inside `SessionConfigSheet`, gated by `connected && (backendCapabilities.agentAccounts || backendCapabilities.orchestratorConfig)`.
- Uses `ModexBottomSheet`, `ModexSegmentedControl` (`Agents & Accounts` / `Orchestrator`), `SheetGroupCard`, `SheetActionRow`, `SheetSwitchRow`, `ModexAlertDialog`, Catppuccin Mocha palette (`LocalModexPalette.current`), `>= 48.dp` touch targets, authentic brand logos (`ModelBrand.kt`), and full EN/VI localization.
- **`Agents & Accounts` tab:** Displays live auth/readiness badges per runtime, missing requirement messages when unavailable, and `Manage accounts` / `Switch account` sheet (`AccountSwitcherSheet`) supporting profile add, active switch, Codex device-code login card (`URL` + `Copy code` + waiting/cancel), host CLI login command copy for Claude/OpenCode, and safe profile delete confirmation.
- **`Orchestrator` tab:** Displays the 4 role rows (`Planner`, `Implementer`, `Reviewer`, `Deployer`), opens `RoleAgentPickerSheet` disabling non-ready agents with concrete reasons alongside account pickers for ready agents, plus 3 safety switches (`Isolated worktrees`, `Require plan approval`, `Require deploy approval`) and explicit Save feedback.

---

## 5. Phase 4B Architecture Seam (Follow-Up Milestone)

Phase 4B will consume `orchestrator.Config` inside a DAG runner tied to `internal/conversation.Store` (`conv_*` -> multiple `ExecutionBinding`s with `role`, `parent_exec_id`, and isolated git `worktree`), surfacing live multi-agent step timelines inside `WorkspacePane.ORCHESTRATOR` without altering any Phase 4A schemas or RPCs.
