# Development from a phone

The owner can ask the agent to implement and verify changes remotely, then download a versioned APK from a GitHub pre-release. A browser download and Android's package installer work without ADB or access to the computer. Installing requires the user's confirmation; there is no silent installation.

## Delivering Android updates

1. Finish a coherent commit and run the affected tests, lint and UI regressions. Preserve unrelated working-tree changes and the normal PR rules.
2. Build an explicitly versioned APK using the established private signing identity. Verify `dev.modex`, versionName, versionCode and certificate using `scripts/verify_release_apk.py`. Use `scripts/check_release_code.py` to reject an existing release/tag or a reused versionCode.
3. Test upgrading the previous APK with `adb install -r`, without uninstalling or clearing data. The `upgrade` instrumentation preview seeds encrypted fixture state at the previous version and reads it after the upgrade. Verify the retained model, cursor and synthetic host/key, then run affected UI previews on the actual distributable APK.
4. Create a development tag, publish a GitHub pre-release with the APK, `android-version-code.txt`, checksum and verification notes, then return a direct download link. Never publish a signing key, SSH profile, state directory or test-only APK.
5. On the phone, download the APK, allow the browser to install applications if Android requests it, install the update and reopen Modex. The established signer permits an in-place update. The Android process can close during installation, but that is not a host restart.

The current owner installation uses the local development certificate. A development pre-release must retain that identity and be labelled accordingly; it is not a newly provisioned production signing channel. The local keystore stays on the computer. The production `v*` workflow separately requires protected release signing secrets and a pinned certificate. Do not create a production tag before those prerequisites exist. Development tags use `v<version>-dev.<iteration>`; the production workflow excludes `v*-dev.*` so these tags do not trigger an unconfigured production signing job.

A source tag may identify a verified feature commit; this does not merge it to main. Keep every original commit when integration is requested. A later production versionCode must exceed every earlier development release code too.

Stage private preview APKs in `.modex/previews/` under the main Modex checkout on the connected host. On Android, open **From connected computer** in the chat attachment menu, tap the path edit icon, enter the full host directory path and tap **Go**. Preview the APK and tap **Save to Downloads** to save it to Android Downloads over SFTP. On Android 8–9, use **Save as…** and choose Downloads in the system picker. Then open the APK from Files and confirm the update with Android's package installer. Use the GitHub/browser link for the first upgrade from a release without Downloads support. The picker accepts files up to 20 MiB.

## Service continuity today

Android-only changes do not need a host rebuild or service restart. SSH loss and Android process replacement are separate from server-side turns. Do not restart a working host just to distribute an APK.

For `modex-host` upgrades on an already reload-capable host service, install the tested binary and choose between a full upgrade and a gateway-only hot-swap:

- **`modex service reload`** (`modex service reload --wait` from external shells; omit `--wait` when invoked from inside an active Modex turn to avoid waiting on your own turn): authenticates over `127.0.0.1`, validates the new executable on disk, enables the `host_draining` admission gate in the persistent `--engine`, lets all active turns, subagents, pending decisions, checkpoint restores, orchestrator runs, and `claude --native` / `opencode` native TUI leases finish (followed by a 500ms settle grace), shuts down the persistent Engine, and replaces the Gateway OS PID in place via `syscall.Exec` (`modex service reload --status` inspects blockers; `--cancel` releases pre-commit drain).
- **`modex service reload --gateway`** (`--wait` safe anytime): immediately hot-swaps only the `--supervise` Gateway process via `execve` **without** draining or interrupting the running `--engine` daemon (`stateDir/engine/engine.json`). The succeeding Gateway adopts the running Engine over authenticated loopback IPC with sequenced ring-buffer handoff (`gateway-handoff.json`), keeping active turns, pending decisions, and `codex.sock` alive across Gateway upgrades or crash recovery. Reserve default full `modex service reload` when Engine-side bridge/backend code itself must upgrade.

Across the brief `execve` gap, `modex-host --attach` polls every 100ms for up to 5s before returning `supervisor is unavailable; do not replay uncertain commands`. When the new supervisor instance comes up, Android `v0.1.0-dev.90+` automatically retries, reconciles `"supervisor instance changed; do not reuse cursor"` by resyncing with `cursor = 0`, refreshes sessions and pending decisions, and never resends unconfirmed prompts, approvals, or answers. No manual cursor reset is required.

`modex service restart` delegates directly to systemd/launchd and aborts active work; reserve it (or an external 30s delayed timer when running from a turn inside an older host) for the one-time bootstrap upgrade off a pre-reload host binary that does not recognize `--reload`.

## Host upgrades without lost work (architectural invariants)

- **Atomic drain before replacement:** Block new execution-starting actions (`turn/start`, `plans/respond` `implement`/`fresh`, `orchestrator/run/start|followup|retry`, `orchestrator/run/approve` `approve`/`revise`, active `threads/goal/set`, `checkpoints/restore`, `accounts/create|switch|delete|login/start`, `cli/native`), while allowing active-turn `turn/steer` (blocking fallback to new turns), `orchestrator/run/approve` (`reject`), `plans/respond` (`stay`), `orchestrator/run/cancel|cleanup|list|get`, `threads/goal/set(paused)|clear|get`, `accounts/list|login/cancel`, streaming output, interrupts, and `decision/respond`. Treat waiting approvals and native TUI leases as active work, and allow pre-commit cancellation (`--cancel`) without terminating work.
- **No heuristic sleeps:** Full replacement waits for explicit zero active work plus a settle grace and verified Engine shutdown; never guess idle with a blind timer.
- **Bounded auto-resync without duplicate mutations:** Only read/attach handshakes retry across `execve`; user prompts, approvals, answers, and file mutations never auto-replay.
- **Persistent Engine / Gateway separation (Wave 3):** `--supervise` runs as the thin reloadable Gateway owning `endpoint.json`, client journals, Hub leases, push emission, and `--reload`/`--gateway-only`; `--engine` runs in a detached sibling process owning the backend bridge (`codex app-server` / `opencode serve`), private `codex.sock`, active turns, and a sequenced loopback IPC ring buffer (`internal/engineipc`) so Engine PID and active work survive Gateway replacement or recovery while `--stop` and full `--reload` tear down Engine cleanly with zero orphans.

## Creating projects from Android

Open the sidebar and choose **New project**. The full-screen remote folder browser starts at SSH home; open a folder, type a path, or explicitly create one child with **New folder**. Choose **Use this folder**, set the project name and confirm. The project is stored in Codex's canonical project registry, so refreshing or reconnecting discovers it again.

Use the new-chat icon beside a project to start a conversation in its root. New conversation settings also offer a project picker and the host's default workspace. Project identity and the chosen root travel together; changing projects does not change the supervisor's default workspace. Model, effort and permission controls keep their existing behavior.

Both the new APK and updated host are needed. Folder operations require SFTP access for the existing SSH account. No Git repository is initialized, no existing files are replaced, and uncertain create requests are never replayed automatically. Refresh and inspect the folder/project list before retrying an uncertain creation.

The main New chat action starts outside projects in the remote account `Documents/Modex` folder (legacy standalone chats under `Documents/Codex` remain accessible). It does not inherit the selected conversation workspace or project, and workspace checkpoints are disabled for standalone directories. Use the square-and-pencil action beside a project for project chats (with automatic pre-turn checkpoints). The standalone request requires an updated host; stage its binary and activate only at an idle boundary.

## Managing Android connections

The Home screen contains **Hosts**, **Activity** and **Settings**. Hosts lists encrypted saved profiles; add a host, set its SSH address/account, verified fingerprint, remote host binary and supervisor state directory, import its key, then Save host or Connect. Existing single-host installations retain their original encrypted host/key/cursor as My computer; migration does not rewrite those credentials.

Activity shows running conversations and pending questions/approvals across remotes, with waiting items first. Offline cached items explicitly require reconnecting to verify their status. Selecting a row opens that host and conversation; no prompt or answer is automatically submitted. Hosts manages saved remotes. All navigation/settings headers use a compact 56dp toolbar. Open switches to that host's chat; Android Back or All hosts returns Home without disconnecting other hosts. Chat headers include the host name. Each profile has an independent SSH transport, journal cursor, history, model/effort and pending decisions. Disconnect affects only that profile; the foreground notification Disconnect all action affects all profiles. A manually disconnected profile is not automatically reopened during that app process. Settings controls reconnect-on-foreground; after process replacement, enabled reconnect restores saved hosts without replaying prompts or decisions.

Use the host menu to edit or remove a profile. Save a changed address in place to retain the saved key. Changing the hostname or port preserves session state when the pinned fingerprint, SSH username and state directory stay the same. Changing those identity fields clears that host's local session state, while keeping its saved key. Saving a changed endpoint detaches its connection. **Advanced settings** holds binary and state paths. Leave them blank for the defaults under the remote user's home directory. Removing a profile deletes its saved device key/state, while remote files and Codex conversations remain.

The aggregate foreground service remains subject to Android dataSync service limits; simultaneous remote connections do not bypass OS background restrictions. Profiles and SSH keys remain device-local, Keystore encrypted and excluded from Android backup. There is no cloud profile sync or shared keychain in this milestone.

## Confirming a proposed plan

After a completed structured Codex plan, Android displays its Markdown and **Implement this plan?**, with three choices: implement in the current session, clear context and implement in a new chat, or stay in Plan mode. Clearing context creates another thread; it does not delete the source conversation. The host uses Codex's native approved-plan preparation and explicitly checks copied permissions before dispatch.

The planning turn has already finished, so Send replacing Stop is expected while confirmation is waiting. Stop is reserved for an active turn. Confirmations are hidden for interrupted/failed plans, newer turns and handled plans. Typed plan history and handled IDs survive encrypted state restoration. If delivery is uncertain, reconnect and inspect; Modex never automatically submits the choice again. Both the updated APK and host are required. CLI's local confirmation popup is not a remotely controllable approval dialog.

## Connection and conversation actions

Connect opens the selected host without automatically resuming its previous conversation. Choose a session, an Activity row or New chat explicitly. Foregrounding an already connected host keeps its current view. Disconnect or loss from chat returns to the saved Hosts screen and retains the encrypted host/key; other connected hosts keep running. Opening connection settings for setup remains a separate action.

Long-press a session in the sidebar to open its conversation actions. Ordinary tap opens the conversation; archived rows retain the long-press menu. Archive preserves history, and Archived offers Restore. Delete requires confirmation, uses the native Codex API and can refuse a conversation whose history is still referenced by a fork; archive it instead. Fork creates an ordinary new branch and opens it without automatically starting a turn. Busy sessions and pending decisions must be settled first. Do not resubmit an action whose delivery is uncertain: refresh and inspect the list.

Turn notices distinguish response-stream interruption, retries, exhausted retries, access/model/quota failures and terminal outcomes. They use safe fixed messages, never raw credential-bearing provider errors. Partial output remains available when a turn is interrupted. Interrupted from a shared Modex terminal is synchronized through the same backend; an independent Codex process is a separate event source and must not be assumed to provide instant live notifications to Android.

## Plan mode and session status

Use the small mode label above and outside the message editor border to switch between native Default and Plan mode. Default uses Mocha blue; Plan uses Catppuccin pink (#f5c2e7). The enabled Send button follows the acknowledged mode color, while Stop remains red. The label follows the host acknowledgement; a pending request disables repeat taps. A fresh session whose mode is not reported offers Enable Plan. Mode changes do not start a turn or change permissions and require an idle loaded conversation without pending decisions. If delivery is uncertain, refresh status or reload the session before retrying; Modex never retries automatically.

The context indicator below the chat title opens session status. It shows reported mode, model, reasoning, workspace, permissions, context/token usage and available account limits. Refresh explicitly for a new report. Context uses the latest reported native token breakdown; cumulative usage is separate. Missing provider data is unavailable, never assumed to be zero. Status is read only and remains available during a running turn. Both the updated APK and host are required.

While the keyboard is open, attachments use compact filename chips; tap one to preview or use its remove button. Attachment previews temporarily hide while choosing an @ reference and return when suggestions close; the files remain attached.

Slash commands have been removed entirely, including help. Typing `/` is ordinary prompt text and opens no menu. Conversation actions and model selection remain in their existing UI; skills/plugins remain available through @ and the attachment menu. Compact/review and terminal commands are not implemented.

Open the chat menu → **Session settings** to change permissions for the loaded conversation. Android lists built-in and custom profiles reported by the host and disables profiles restricted by policy. Select a profile and tap **Apply** while the session is idle. The picker requests user review with on-request approvals for ordinary profiles and no approval prompts for the built-in Full access profile. Codex reports the active profile and effective approvals. The change applies to subsequent turns in the same conversation and requires the updated host. If the result is uncertain, reload permissions before trying again.

When Codex reports exhausted quota or rejects a turn for a usage limit, Android shows a warning below the chat header. Tap it to open Session Status. Reset times are shown when reported by Codex.

The chat timeline shows Codex exploration actions, web searches and file changes as they occur and when reopening saved history. Expand a file change to inspect its reported diff. This displays the patch associated with the Codex item, which can differ from the current working tree. Large diffs are truncated on Android. Update the host along with the APK to load these activities from saved history.

## Following subagents

The **Agents** button above the message field opens the current chat’s subagent timeline. Its count shows agents reported as running. The timeline keeps the last reported outcome and the activity milestones from loaded chat history. If the button is absent in an older conversation, scroll back to load the turns that contain agent activity. Tap an agent to open its read-only conversation. It shows Codex’s available messages and tool output and follows live updates while the chat stays open. Agent names depend on the names Codex supplies. Subagent history requires a host that forwards agent activity (dev.33 or later).
