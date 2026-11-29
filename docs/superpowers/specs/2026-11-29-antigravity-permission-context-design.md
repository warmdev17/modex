# Native AGY permission review context

Continue the accepted AGY parity goal using the existing one-time approval flow.
An isolated AGY1.5.17 real request was observed with `toolCall.name=run_command`,
`kind=execute`, full `rawInput.CommandLine` and duplicate `args` metadata; the
request was canceled and created no file. ACP describes permission toolCall as
ToolCallUpdate: https://agentclientprotocol.com/protocol/v1/tool-calls .

## Behavior and contract

- Extend only review context, not the offered decisions, durable policy, session
  ownership or native option identity. Existing Android62/Modex CLI approval UI
  already displays `command`, `cwd`, `kind` and reason; no new application APK.
- Display exact native CommandLine for positively identified run_command/execute
  requests. Show the ACP session workspace as the base working directory. A
  second real probe used `cd ... &&` inside CommandLine instead of a Cwd field;
  explicit unproven Cwd metadata is declined rather than guessed. No shell execution, path resolution or filesystem reading
  is performed to construct review data. Do not dump rawInput/args/rawOutput.
- Command must be nonempty valid UTF-8, at most16KiB, no control characters except
  newline/tab, or invisible format controls. The workspace path must be an absolute valid UTF-8 path, at most4096bytes, without
  controls. Show the complete command/path; never approve a truncated version.
  Incomplete/invalid command context disables Allow once, retains native Decline
  if offered and uses a fixed explanation to review from the native terminal.
- Bound the permission envelope to256KiB/128 options, valid UTF-8/depth8 and
  reject duplicate/case-aliased envelope/option fields so allow_always cannot
  become allow_once through a conflicting Kind alias.
- Parse exact field names and reject duplicate/ambiguous review keys. Bound the
  toolCall JSON to128KiB and depth8. If optional native args duplicates rawInput,
  corresponding command values must agree. Unknown fields are never relayed.
- Agent-authored titles are informational, capped at1024bytes with an explicit
  truncation marker. Title alone never supplies a known run_command's command.
  Known ACP kinds are displayed; unknown tools retain generic one-time handling.
- Same-turn pending replay includes the same safe context. Bind metadata and
  response to the exact source client and live native pending ID; stage approval
  cards until turn admission, sharing the existing question decision queue. Responses still use
  the offered native option exactly once; Stop/retire/finish invalidate requests.
  Do not add always-allow, fabricated file diffs or cross-session metadata caches.

## Acceptance and limitations

Tests cover full multiline command/cwd, unknown-key suppression, duplicate and
wrong-case keys, conflicting args, missing/oversized/invalid inputs, generic
legacy handling, native IDs/options, replay and stale answers. Existing Android
approval UI must render full command/cwd and decline-only incomplete context.
Real native accept/deny in a fresh sandbox is required before activation. File
change payloads are not inferred from command data; richer file review requires
an observed native file-permission request.
