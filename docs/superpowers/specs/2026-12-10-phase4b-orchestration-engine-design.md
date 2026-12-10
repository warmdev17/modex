# Phase 4B Design Spec: Multi-Agent Orchestrator Engine (Door 1 + Door 2), Global Settings Entry & Android Orchestrator Timeline

- **Date:** 2026-12-10
- **Base Revision:** `3f12458ab87adab5ce7fd3e8f0f9e066d75b09fb` (`v0.1.0-dev.80`)
- **Target Release:** `v0.1.0-dev.81` (`versionCode 128`, paired `modex-host` + Android)
- **Prerequisite Spec:** [2026-12-10-phase4-orchestrator-and-accounts-design.md](2026-12-10-phase4-orchestrator-and-accounts-design.md) (Phase 4A)

---

## 1. Boundaries & Guarantees

1. **Additive Capability:** `modex-host` (`codex` supervisor mode) advertises `"orchestrator_runs"` in `ready.capabilities`. Older Android APKs safely ignore `"orchestrator_runs"` and `"orchestrator/run/updated"` events.
2. **Neutral Conversation Identity:** Both **Door 1** (`entry_mode: "new"`) and **Door 2** (`entry_mode: "handoff"`) execute beneath a neutral `conv_*` record in `internal/conversation.Store`, binding each role execution (`ExecutionBinding` with `role`, `parent_exec_id`, `worktree`, `status`) without mutating chat identity into a single provider thread ID.
3. **Central Event Tap (`WrapEmit`):** `orchEventTap` wraps the host outbound event emitter centrally, inspecting `item/agentMessage/delta`, `item/completed`, `turn/completed`, `decision/required`, `decision/resolved`, and `error` only when at least one step watcher is active (`activeCount atomic.Int32 > 0`). Individual runtime adapters (`codex`, `claude`, `opencode`, `antigravity`) are never hijacked with custom per-adapter `emit` callbacks.
4. **No Secret Leakage:** Run records (`<stateDir>/orchestrator_runs.json`, mode `0600` inside `0700` dir), `orchestrator/run/*` RPC payloads, and events store only non-secret labels, role/agent IDs, account IDs, step summaries, capped output (`64 KiB`), and errors.
5. **Approval Gate Persistence:** When a run reaches `awaiting_plan_approval` or `awaiting_deploy_approval`, its state persists atomically to disk and the runner goroutine exits cleanly so pending approval gates survive `modex-host` restarts. Active `running` / `pending` / `waiting_decision` runs disrupted by a host restart transition cleanly to `failed` on startup with an actionable retry message.

---

## 2. Two Entry Doors (`entry_mode`)

1. **Door 1 (`entry_mode: "new"` — Fresh Orchestrator Task):**
   - Triggered from `New conversation -> Orchestrator` tab in Android (or RPC `orchestrator/run/start` without `source_thread_id` / `conversation_id`).
   - Validates `workspace` directory, checks all required roles (`planner` unless `skip_planner`, `implementer`, `reviewer`, `deployer` unless `skip_deployer`) report live `ready == true` from Phase 4A readiness, creates a fresh neutral `conv_*` (`primary_runtime: "orchestrator"`), inspects Git workspace state, and launches the DAG runner.
2. **Door 2 (`entry_mode: "handoff"` — Upgrade Existing Single-Agent Chat):**
   - Triggered from `PlanReviewCard` (`Run with Orchestrator`) or `SessionConfigSheet` (`Hand off to Orchestrator`) on an existing conversation (`source_thread_id` / `conversation_id`).
   - **Busy Guard:** Rejects handoff if `execution.Coordinator` reports non-idle phase or `hasPending(wireID)` is true, or if `RunStore.ActiveForConversation(conv.ID)` already exists.
   - **Structured `HandoffBrief`:** Extracts explicit or latest assistant/plan summary (`plan_summary`), Git branch & status summary, `source_thread_id`, `source_conversation_id`, `source_agent`, `source_title`, and optional `skip_planner` flag while keeping the original `conv_*` intact.

---

## 3. Bounded DAG State Machine & Git Worktree Isolation

```text
[Door 1: New conv_*] or [Door 2: Existing conv_* + HandoffBrief]
         │
         ├── (!skip_planner) ──► Planner step (read-only plan)
         │                            └── (require_plan_approval) ──► awaiting_plan_approval (goroutine exits)
         │                                                                   │ approve / revise / reject
         ▼                                                                   ▼
  Implementer (round R = 1..max_review_rounds) ◄─────────────────────────────┘
         │  (runs in isolated git worktree when worktree_isolation=true & git HEAD exists)
         ▼
  Reviewer (round R, receives goal + plan + impl output + bounded git diff)
         ├── VERDICT: CHANGES_REQUESTED & R < max_review_rounds ──► Implementer (round R+1)
         └── VERDICT: APPROVED (or max rounds reached)
                  │
                  ├── (require_deploy_approval) ──► awaiting_deploy_approval (goroutine exits)
                  │                                        │ approve / revise / reject
                  ▼                                        ▼
               (!skip_deployer) ──► Deployer ──► completed
```

- **Worktree Isolation (`internal/orchestrator/worktree.go`):**
  - When `worktree_isolation == true` and the workspace resolves to an initialized Git repository with a valid `HEAD`, creates branch `modex/orch-<runHex8>` at `<stateDir>/orchestrator-worktrees/<runID>` using explicit `os/exec` arguments (zero shell interpolation), preserving monorepo subdirectories via relative path resolution and never mutating or stashing uncommitted changes in the main workspace.
  - Non-Git or unborn-HEAD workspaces fall back transparently to running in `workspace` with an explicit `worktree_fallback_note`.
  - `CleanupWorktree` strictly verifies containment under `<stateDir>/orchestrator-worktrees/` before running `git worktree remove --force` + `git worktree prune`.

---

## 4. Host RPCs & Events

- `orchestrator/run/start` `{goal, workspace?, project_id?, source_thread_id?, conversation_id?, plan_summary?, skip_planner?, skip_deployer?, max_review_rounds?}` -> `{run}`
- `orchestrator/run/list` `{workspace?, conversation_id?}` -> `{data: [run...]}` (`checkSlots`)
- `orchestrator/run/get` `{run_id}` -> `{run}` (`checkSlots`)
- `orchestrator/run/approve` `{run_id, action: "approve"|"revise"|"reject", feedback?}` -> `{run}`
- `orchestrator/run/cancel` `{run_id}` -> `{run}` (`prioritySlots`)
- `orchestrator/run/retry` `{run_id}` -> `{run}`
- `orchestrator/run/cleanup` `{run_id}` -> `{run}`
- Event `orchestrator/run/updated` `{run}`

---

## 5. Android UX Additions (Material3 / Catppuccin Mocha)

1. **Global Settings Connected-Host Entry (`SettingsScreen.kt`, `ConnectionHome.kt`):** Top card in `SettingsContent` displays connected host(s) with readiness summary and opens `AgentOrchestratorSheet` directly without opening a chat first (disabled with actionable prompt when 0 hosts are connected).
2. **Door 1 (`WorkspaceDialogs.kt`):** `Single agent` / `Orchestrator` `ModexSegmentedControl` inside `NewConversationDialog` with Workspace/Project picker, multiline Goal field, 4-role readiness summary + `Configure roles` jump (`initialTab = 1`), `Include Deployer` toggle, and safety badges.
3. **Door 2 (`OrchestratorHandoffSheet.kt`, `PlanReview.kt`, `ModexSheets.kt`):** `Run with Orchestrator` button on `PlanReviewCard` and `Hand off to Orchestrator` / `View Orchestrator run` row in `SessionConfigSheet`, launching a pre-filled handoff sheet.
4. **Sidebar & Timeline (`SessionsScreen.kt`, `OrchestratorPane.kt`, `WorkspaceShell.kt`):** Sidebar `Orchestrator` section lists recent/active runs; `WorkspacePane.ORCHESTRATOR` shows run metadata chips, pending `Plan approval` / `Deploy approval` cards with revision feedback input, inline active step `DecisionCard` for tool/command approvals, expandable step cards with brand logos and reviewer verdicts, `Chat` quick-flip button on Door 2 runs, and pinned `Stop run` / `Retry` / `Clean up worktree` controls.
