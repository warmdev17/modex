<p align="center">
  <strong><a href="README.md">English</a></strong> · <a href="README.vi.md">Tiếng Việt</a>
</p>

<p align="center"><strong>Modex</strong></p>
<h1 align="center">Your coding agents, from your phone.</h1>
<p align="center">A native Android client for working with agents on your own computer over SSH.</p>

<p align="center">
  <a href="https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.73"><img alt="Latest preview" src="https://img.shields.io/badge/preview-v0.1.0--dev.73-89b4fa?labelColor=1e1e2e"></a>
  <a href="https://github.com/warmdev17/modex/actions/workflows/verify.yml"><img alt="CI" src="https://github.com/warmdev17/modex/actions/workflows/verify.yml/badge.svg"></a>
  <a href="#runtime-support"><img alt="Codex 100%" src="https://img.shields.io/badge/Codex-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="Antigravity 97%" src="https://img.shields.io/badge/Antigravity-97%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="OpenCode 100%" src="https://img.shields.io/badge/OpenCode-100%25-a6e3a1?labelColor=1e1e2e"></a>
  <a href="#runtime-support"><img alt="Claude Code 100%" src="https://img.shields.io/badge/Claude%20Code-100%25-a6e3a1?labelColor=1e1e2e"></a>
</p>

> **Preview software.** Modex is under active development and is not production-ready. Current builds are development previews.

## Work with agents on your computer

Modex puts a native Android chat in front of agent runtimes installed on your Linux or macOS computer. The phone connects over SSH; the host runs the agent with your existing account and configuration. Windows host use currently requires WSL2.

- Start and continue agent conversations from Android.
- Follow streamed responses, inspect live local web previews via **Vibe Code Studio** (auto-surfaced 1-tap `Open` card, clickable chat `localhost` links, encrypted SSH loopback tunnel, Tap-to-Inspect component/`file:line`, Network `4xx`/`5xx` + Console error capture, and Circle-to-Annotate + voice feedback), and review supported permission requests.
- Keep provider credentials and execution on the host.
- Use Codex, OpenCode, Antigravity, or Claude Code where the host setup and supported capabilities permit.

## Download

The current preview is [v0.1.0-dev.73](https://github.com/warmdev17/modex/releases/tag/v0.1.0-dev.73). Download the Android APK from its GitHub pre-release. The app package is `dev.modex` and requires Android 8.0 (API 26) or later. Host installation instructions and platform details are in the [installation guide](docs/install.md).

## Quick start

The `v0.1.0-dev.73` pre-release publishes the Android APK. With Go 1.23 or later installed, build the matching host tools from this checkout on Linux or macOS:

```sh
./scripts/build.sh
~/.local/bin/modex service install --workspace /absolute/path/to/project
~/.local/bin/modex service start
```

The build script adds `~/.local/bin` to supported shell startup files when needed; open a new terminal before using the shorter `modex` command.

Configure the agent's provider login and SSH public-key access on the host. In Android, add the host name/IP, port, SSH user, and the remote binary/state paths printed by `modex service install`. Import a dedicated, **unencrypted** private key that is authorized for that SSH user.

Paste the SSH server's SHA256 host-key fingerprint after verifying it on the host or through another trusted channel. For example, on a Linux host using its Ed25519 key:

```sh
ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub -E sha256
```

Do not trust a fingerprint learned only from an unverified network scan. See [managing Android connections](docs/mobile-development.md#managing-android-connections) and the [installation guide](docs/install.md) for the full setup and WSL2 notes.

## How it works

```mermaid
flowchart LR
  A[Modex Android app] -->|SSH| B[modex-host supervisor and journal]
  B --> C[Agent adapter and runtime]
  C --> D[Provider]
```

The SSH connection carries the app's requests and agent events. Agent execution and provider credentials stay on the host. SSH protects the transport; Modex does not claim end-to-end encryption beyond SSH.

## Runtime support

| Runtime | Integration | Current scope | Key gaps |
| --- | :---: | --- | --- |
| **Codex** | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Reference integration: streaming, model/effort, live steering, attachments, approvals & forms, plan mode, permission profiles, context & quota status, live subagents, skills/plugins, structured Goals, `modex cli`, and external session sync. | Upstream Codex capabilities outside Modex's preview protocol. |
| **Antigravity** (`agy`) | ![97%](https://img.shields.io/badge/97%25-14.5%2F15-a6e3a1?labelColor=1e1e2e) | Model, reasoning effort & execution mode from **New chat** (plus mid-turn model/thinking changes), streaming, reasoning, multi-steer follow-ups & attachments (`≤ 20 MiB`, `agy ≥ 1.5.17`), one-time permissions & native forms, context/quota/plan tier, live subagent transcripts (`agy-sub:`), O(1) prompt jump on long turns, native commands (`/`), structured Modex Goals (`threads/goal/*`), session lifecycle (`rename`/`archive`/`fork`/`delete` + archived list), `modex cli`, and external transcript sync. | Permission profiles map through ACP execution modes (`Default` / `Accept edits` / `Auto` / `Plan`) rather than a separate profile API. |
| **OpenCode** (`2.4+`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Streaming, paged history with O(1) prompt jump, model & reasoning effort (`variants`, including mid-turn steer overrides), live steering (including during subagent wait), attachments, approvals & forms, context/token/quota status, primary agent/plan mode switching, native session permission profiles (`:default` / `:read-only` / `:workspace` / `:danger-full-access` via `Permission.Ruleset`), structured Modex Goals (`threads/goal/*` alongside native `/goal`), live subagent transcripts (`oc-sub:`), native commands & skills (`/`), session lifecycle (`rename`/`archive`/`fork`/`delete`), external CLI/Desktop sync (`opencode serve --service`), and `modex cli` handoff. | Upstream OpenCode capabilities outside Modex's preview protocol. |
| **Claude Code** (`claude`) | ![100%](https://img.shields.io/badge/100%25-15%2F15-a6e3a1?labelColor=1e1e2e) | Bidirectional `stream-json` streaming & Stop, paged JSONL history with O(1) prompt jump & persistent turn timers, model & effort (`low`–`max`), live mid-turn steering (`turn/steer`, attachments & model switch), thinking traces, tool activity & `Edit`/`Write` diff cards, interactive `can_use_tool` approvals & `AskUserQuestion` forms, Plan mode & permission profiles (`default`/`read-only`/`workspace`/`full`), live context `%`, token usage & OAuth 5h/7d quota (`get_usage` / `get_context_usage`), live subagent transcripts (`cc-sub:` + `stop_task`), native commands/skills (`/`), structured Modex Goals (`threads/goal/*`), session lifecycle (`rename`/`archive`/`fork`/`delete`), external `~/.claude/projects` discovery, Checkpoints/Undo, and 2-way realtime `modex cli` (plus `--native` Ink TUI with JSONL live-tailing). | Upstream Claude Code features outside Modex's preview protocol; native Ink TUI (`--native`) has no upstream local client-server attach mode so mobile watches passively until it closes. |

<sub>Integration percentages measure coverage of Modex's 15-capability preview contract at `v0.1.0-dev.73` (full = `1`, partial = `0.5`); they do not claim full parity with every native upstream CLI feature.</sub>

<details>
<summary>Detailed capability matrix (15 tracked capabilities)</summary>

| # | Capability | Codex | Antigravity | OpenCode | Claude Code |
| :---: | --- | :---: | :---: | :---: | :---: |
| 1 | Chat, streaming, Stop & paged history | ✅ | ✅ | ✅ | ✅ |
| 2 | Model & reasoning effort (New chat + in-session) | ✅ | ✅ | ✅ | ✅ |
| 3 | Live turn steering (`turn/steer`) | ✅ | ✅ *(≥ 1.5.17)* | ✅ | ✅ |
| 4 | File & image attachments (including steer) | ✅ | ✅ *(≤ 20 MiB)* | ✅ | ✅ |
| 5 | Reasoning, tool activity & diff cards | ✅ | ✅ | ✅ | ✅ |
| 6 | Approvals & interactive forms (`decision/respond`) | ✅ | ✅ | ✅ | ✅ |
| 7 | Session lifecycle (`rename`, `archive`, `fork`, `delete`) | ✅ | ✅ | ✅ | ✅ |
| 8 | Execution / Plan mode switching | ✅ | ✅ | ✅ | ✅ |
| 9 | Permission profiles (`read-only` / `workspace` / `full`) | ✅ | ⚠️ *(via ACP modes)* | ✅ | ✅ |
| 10 | Context `%`, token usage & account quota/plan | ✅ | ✅ | ✅ | ✅ *(OAuth 5h/7d + ctx)* |
| 11 | Live subagent monitoring & transcript viewer | ✅ | ✅ | ✅ | ✅ *(`cc-sub:` + Stop)* |
| 12 | Commands, skills & references (`/` & `@`) | ✅ | ✅ | ✅ | ✅ |
| 13 | Structured Goals (`threads/goal/*`) | ✅ | ✅ | ✅ | ✅ |
| 14 | Shared / native terminal (`modex cli`) | ✅ | ✅ *(realtime)* | ✅ | ✅ *(realtime + `--native`)* |
| 15 | External / CLI session discovery & sync | ✅ | ✅ | ✅ *(via `serve --service`)* | ✅ *(JSONL + live-tail)* |

</details>

The host's supported operations are Linux and macOS. Windows host workflows use WSL2. See [agent support](docs/agents.md) for capability detail.

## Similar projects

This is a selected, non-exhaustive map of adjacent projects. Compatibility below is what each project publicly documents as of **2026-11-27**, not a Modex interoperability test. Named support may use a dedicated integration, ACP, or a terminal path, so feature depth can differ by agent.

| Project | Highlights | Documented agent compatibility |
| --- | --- | --- |
| [T3 Code](https://github.com/pingdotgg/t3code) | Desktop, web, and mobile control plane; worktrees, Git review, remote access, and cross-agent delegation. See the telemetry note below. | Names Claude Code, Codex, Cursor, OpenCode, Grok Build, Antigravity, Kiro, Pi, Muse Code, and fx; also accepts local or registry ACP agents. |
| [Happy](https://github.com/slopus/happy) | Mobile/web/desktop clients, encrypted relay, push notifications, multiplayer sessions, and orchestration. | Direct Claude, Codex, and Grok paths; Gemini through Antigravity; OpenCode and other ACP agents through harnesses. |
| [Sesori](https://github.com/sesori-ai/sesori_apps_monorepo) | iOS/Android remote control, encrypted relay, diffs, worktrees, subagent views, notifications, and managed runtime installs. | Claude Code, Codex, OpenCode, Cursor, GitHub Copilot, Antigravity, Grok Build, DeepSeek Harness, Hermes Agent, Pi, and Oh My Pi. |
| [OpenCode Mobile](https://github.com/alvarolorentedev/opencode-mobile) | Focused iOS/Android companion with live tools, approvals, diffs, terminal, voice, and direct connection to self-hosted servers. | OpenCode only; it follows the models, providers, agents, commands, and plugins exposed by the connected OpenCode server. |
| [AndCode](https://github.com/yuga-hashimoto/and-code) | Runs coding agents locally on Android through PRoot, so on-device use needs no PC or SSH; also supports remote OpenCode. | OpenCode stable; Claude Code, Codex, and Antigravity marked beta. Remote-PC mode is documented for OpenCode. |
| [MobileFlow](https://github.com/cwx2/mobile-flow) | Phone client plus desktop agent with files, terminal, Git, local preview, relay, and self-hosted tunnel options. | ACP paths for Claude Code, Codex, Aider, Gemini CLI, GitHub Copilot, and Kiro; generic CLI tools through its terminal. |

**T3 Code telemetry note.** A [community issue](https://github.com/pingdotgg/t3code/issues/4123) challenged default-on telemetry and earlier privacy messaging; that issue was closed on November 4, 2026. T3 Code's [current telemetry documentation](https://github.com/pingdotgg/t3code/blob/main/docs/user/telemetry.md) says it sends product-usage events and relay diagnostics, documents server/desktop opt-out environment variables and mobile diagnostics toggles, and says prompts, responses, file contents, and credentials are excluded unless a user explicitly approves conversation text in an agent-feedback report. See also the [KuCoin report](https://www.kucoin.com/vi/news/flash/t3-code-telemetry-controversy-sparks-community-outcry-and-code-fixes). Review the current settings and policy yourself before using any remote agent controller with sensitive repositories.

Modex currently takes a narrower path: native Android over user-managed SSH (or an optional self-hosted Cloud Relay), no required managed account, target-owned credentials, and explicit capability boundaries for each runtime. It does not yet match the broader projects above in managed hosted access or total agent count.

## Documentation

- [Architecture](docs/architecture.md) · [Agent support](docs/agents.md)
- [Current status](docs/status.md) · [Roadmap](docs/roadmap.md)
- [All documentation](docs/README.md)
- [Installation](docs/install.md) · [Design notes](docs/design.md) · [Release process](docs/releasing.md)

## Future direction

Modex Cloud, Basic/Plus relay, Pro managed execution, push notifications, and cross-agent orchestration are future direction only. They are not available in this preview. Pricing, billing, provider-account handling, and related commercial details are undecided.

Modex has no project license yet. See the [current status](docs/status.md) for what is implemented and what remains in preview.
