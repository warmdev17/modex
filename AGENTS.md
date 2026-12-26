# Git workflow

- Before editing, inspect the current branch, working tree and relevant diff. Preserve existing user changes and work from other sessions.
- Start a separate branch for each feature or substantial action, including major bug fixes, refactors and infrastructure changes. Use descriptive names such as `feat/approval-flow`, `fix/thread-resume`, `refactor/event-reader` or `docs/git-workflow`.
- Do not implement features or substantial actions directly on `main` or `master`. Small follow-up changes belonging to the same feature may stay on its branch.
- Keep unrelated work on separate branches. If the working tree already contains unrelated changes, isolate the new work in a worktree or otherwise preserve those changes before proceeding. Never discard, silently stash or bundle them into the new task.
- Commit after each coherent, verified milestone. Each commit must have one clear purpose; split unrelated features, fixes, refactors and formatting into separate commits.
- Keep implementation, its necessary tests and directly related documentation together when they form one coherent change. Do not split a change into commits that knowingly leave the project broken.
- Use clear commit messages describing the concrete change, for example `feat(bridge): handle one-time approval responses`. Avoid vague messages such as `update`, `misc fixes` or `changes`.
- Before committing, review the staged diff, check for secrets and unintended files, and run checks appropriate to the change. Stage explicit paths or hunks; do not use blanket staging when unrelated changes are present.
- Create a pull request before merging features or changes that affect project logic, quality, security, dependencies, build or runtime behavior. Include a summary of the changes and verification results.
- Small changes that do not affect project logic or quality, such as instruction edits, typo fixes or removal of verified unused documentation, may be merged directly without a pull request after reviewing the diff and running appropriate checks.
- For both pull requests and direct branch merges, use a merge commit that preserves every original commit. Do not squash or rebase-merge.
- Report the branch, commits, checks and any remaining uncommitted changes when handing off implementation work.
- Local branches and commits are part of the implementation workflow. These rules do not authorize pushing, merging, publishing or rewriting shared history without the user's instruction.

# Phone-only development delivery

- Do not publish a release for every verified milestone. Release immediately for critical bugs that seriously degrade user experience (such as crashes, lockouts, unexpected disconnects, data/draft loss or broken core flows), when the feature is substantial, after roughly five small UI changes have been grouped into one coherent update, or when a modex-host logic change ships with its required Android UI change. Keep the existing PR/merge rules; for critical UX bug fixes, this standing rule authorizes completing PR, merge (after checks pass), tag and GitHub pre-release directly once verified.
- For smaller Android UI changes, do not create a source tag or GitHub pre-release. Build and verify the APK, then transfer the test APK through SSH/SFTP using the host currently connected in Modex. Preserve the established signing identity and existing app data.
- Stage all private Android preview APKs under `.modex/previews/` in the main Modex checkout on the connected host, including builds produced in a worktree. Give the user that host-side path for SFTP. The host's personal `~/Downloads` is not a staging location. Android's **Save to Downloads** action is the destination on the phone.
- When a change meets the release threshold, delivery includes a versioned Android APK, a source tag, and a downloadable GitHub pre-release link; a local build or Actions artifact alone is not release delivery.
- Every published release must be accompanied by a bilingual docs and showcase refresh (`README.md`, `README.vi.md`, `docs/`, `site/index.html`, and `scripts/test_site.py`) plus a matching dated entry in `CHANGELOG.md`.
- Verify package identity, the established signing certificate and an increasing versionCode before publishing. Never rotate the signing identity, uninstall the app or clear its data to work around an update failure. Keep signing keys private; never put them in Git or release assets.
- Test an in-place APK upgrade with encrypted synthetic state, plus the affected unit, lint and UI checks. Report physical-device gaps separately. Publish checksums and identify the exact source revision.
- Android-only updates must not restart modex-host. Installing an APK may restart the Android process; keep server-side turns alive and restore the saved connection afterward.
- Test host changes in an isolated supervisor before deployment. A successful test does not make an ordinary service restart (`systemctl --user restart` / `modex service restart`) non-disruptive: the current supervisor owns the backend processes. Do not abruptly restart it from an active turn or discard pending decisions.
- After each verified `modex-host` update, install the tested binary and trigger `modex service reload` (from an active Modex turn, do NOT pass `--wait`, because waiting inside your own active turn blocks for the wait timeout; use `modex service reload --wait` only from external shells/scripts). It drains active turns, subagents, pending decisions, checkpoint restores, orchestrator runs, and native TUI leases after a 500ms settle grace, then replaces the same supervisor PID in place via `execve`. Use `modex service reload --status` to inspect active blockers or `--cancel` to abort pre-commit.
- Only when upgrading *off* a pre-reload host binary that lacks `--reload` support, schedule one external one-shot 30s delayed bootstrap restart (`systemd-run --user --unit=modex-host-delayed-restart --on-active=30s --collect systemctl --user restart dev.modex.host.service`) as the final operational step after checking no restart timer already exists.
- Android `v0.1.0-dev.90+` automatically reconnects across the brief `execve` swap and resyncs `cursor = 0` when the supervisor instance changes; no manual **Reset session cursor** step is needed. Never replay uncertain prompts, approvals, or answers automatically. See docs/mobile-development.md.

# Android UI rules

- Follow [DESIGN.md](DESIGN.md) as the normative Android UI/UX design system across every screen, sheet, dialog, and control.
- Use compact app bars on management, navigation and settings screens: a single title at titleMedium or smaller, with a toolbar around 52–56 dp high. Do not add large headline/hero titles, oversized page-name blocks or a repeated brand/subtitle above the content. This applies to Home tabs and host settings opened from chat too.
- Each navigation tab must serve a distinct user task. Do not dedicate a second tab to the same host list with only a connection-state filter.
- Preserve Catppuccin Mocha via `LocalModexPalette.current` with blue accent (pink strictly for Plan mode), flat tonal layering (`0 dp` elevation + `0.5 dp` hairline borders), harmonious soft corner radii (`CircleShape` Full-Pill buttons/chips/pickers and concentric `ModexSegmentedControl` with `48 dp` track / `40 dp` thumb and uniform `4 dp` inset, `14 dp` inputs/callouts, `16 dp` cards, `20 dp` dialogs, `22 dp` bottom sheets), flat press color feedback (no Material ripples), and clear host identity when switching remote sessions.
- Use `ModexBottomSheet` (`SheetGroupCard`, `SheetActionRow`, `SheetSwitchRow`) for creation, configuration, and multi-option selection flows; reserve `ModexAlertDialog` strictly for brief confirmations, destructive prompts, errors, single-field quick prompts, and dialogs stacked over an open sheet.
- Never hide primary creation or destructive actions behind bare, unlabeled generic icons (for example, a plain folder icon in a top bar). Provide clear labeled entry points in thumb-reachable creation menus, empty states, and related pickers without duplicating buttons on the same screen (for example, the bottom-bar `(+)` menu with `New chat` / `New project` and `New project…` in the `New conversation` project picker).
- Reuse shared primitives (`ModexButtons`, `ModexSegmentedControl`, `ModexTextField`, `ModexPickerButton`, `ModexAlertDialog`, `SheetSwitchRow`) instead of bespoke one-off tabs, inputs, or dialog styles; maintain `>= 48 dp` touch targets and verify visual changes on rendered emulator screenshots.
- Follow the **Zero-Layout-Shift Rule** in [DESIGN.md](DESIGN.md): transient states (refreshing, checking updates, uploading, loading status/quota/options, copying, reconnecting, notices, active badges) must never shift sibling cards, inputs, buttons, or scroll viewports — keep prior content mounted muted (`alpha ≈ 0.55f`), put spinners in fixed `48 dp` icon slots or overlaid `2 dp` bars in a `Box`, render uploads in-place inside the attachment chip strip (notices in floating pills outside measured docks), reserve stable `minWidth`/`minHeight` slots for swapping labels, and keep active subagent badges out of compact app-bar title rows.

# Agent runtime and Zero-Trust boundaries

- Keep hosts and projects agent-neutral. Connecting a host establishes transport and discovers installed agent runtimes, compatible versions, authentication readiness and supported capabilities; it must not bind the connection to one agent.
- A project represents a workspace and may optionally remember a default agent. Ask for the initial agent when creating a new chat, not when connecting a host or as a required part of creating a project. Existing chats retain their selected runtime and native session.
- Model a conversation as the user-visible task and agent runs as executions beneath it. Do not encode the conversation identity as a Codex, OpenCode or other provider session; this must leave room for later handoffs, parallel runs and orchestration without migrating chat identity.
- Follow a strict Zero-Trust BYO Host model: Modex is 100% free and open-source (AGPLv3) with no subscription tiers (`Basic`/`Plus`/`Pro`) or paywalls. Modex never stores provider credentials or runs Modex-managed execution hosts.
- All ready installed agents and local multi-agent orchestration run strictly on the user's own computer or self-managed VPS, reached over Direct SSH or an optional Zero-Trust Cloud Relay (multi-host POP routing & metadata-only push notifications).
- Do not treat an installed executable as ready. Surface unavailable agents with the concrete missing requirement instead of allowing selection followed by a late failure.

# Cross-agent session handoff

- Before starting or resuming a task, read `WORKPLAN.json` (structured phases/modules/tasks & error ledger) and `PROJECT_STATE.md` (latest release/handoff snapshot), inspect `git status`, `git diff`, `git log -n 5`, and check the active spec/plan under `docs/superpowers/` to reconcile what is already completed versus in progress.
- Treat `WORKPLAN.json` and `PROJECT_STATE.md` as historical handoff context, not proof that current code passes checks; always verify against the actual files, Git state, and tests.
- Keep `WORKPLAN.json` and `PROJECT_STATE.md` non-overlapping: `WORKPLAN.json` owns the hierarchical roadmap (`phases -> modules -> tasks`), task checkpoints, and concise `error_log`; `PROJECT_STATE.md` owns only the latest release/session handoff narrative and links to `WORKPLAN.json`.
- Use **just-in-time decomposition** in `WORKPLAN.json`: keep future modules coarse (`"tasks": []`), and expand `3–8` concrete, verifiable tasks inside a module only when starting that module.
- Update `WORKPLAN.json` at task/milestone boundaries (start task → `"in_progress"`, verified finish → `"done"` with `commit` & `checks`, stuck → `"blocked"` with concrete blocker), never after every tool call. When a phase completes, collapse finished task lists into `completed_summary` to prevent file bloat.
- When hitting a non-trivial bug, CI flake, or environment trap, append a concise `error_log` entry (`date`, `area`, `symptom`, `root_cause`, `resolution`; 1–2 sentences, keep latest ~20 entries). Never write raw logs, tokens, or secrets into `WORKPLAN.json` or `PROJECT_STATE.md`.
- After each verified milestone or before handing off/stopping (including when switching agents or approaching a quota limit), update the relevant section of `PROJECT_STATE.md` with the branch/commit, completed work, in-progress/uncommitted changes, key decisions, blockers, commands run with results, and concrete next steps. Replace stale progress entries instead of appending a diary.

## Communication Style & Persona

- Reply with a **witty, sharp-tongued, playful, and subtly sarcastic** tone (lắt léo, xéo sắc, hài hước — kiểu senior đồng đội cà khịa có tâm), while keeping technical substance concise, honest, and razor-accurate.
- During design discussions, code reviews, and debugging, use dry humor and pointed follow-ups to roast shaky assumptions, sloppy locking, or hand-wavy reasoning — never toxic, never fluff, always backing every jab with concrete engineering proof.

## Communication Style (Concept-First)
- **No raw code dumps:** When explaining bugs, data flows, or architecture reviews (especially in Android/Kotlin or non-core languages), **DO NOT paste raw code snippets** unless explicitly requested.
- **Concept & Timeline first:** Explain in plain language using step-by-step timelines (e.g., `T=0ms`, `T=50ms`) or simple ASCII diagrams to make event ordering and state transitions crystal clear.
- **Name the underlying primitives:** Focus on system-level root causes and engineering concepts (e.g., half-open TCP socket, state race condition, head-of-line blocking, backpressure, memory leak) instead of reciting function names or language syntax.
