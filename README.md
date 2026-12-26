# MCode

English · [简体中文](README.zh-CN.md)

MCode is a native desktop AI coding workbench.

It brings multi-tool sessions, cross-agent orchestration, Kanban goals, scheduled automation, and mobile remote control together in one window.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="docs/images/hero-dark.png">
  <img src="docs/images/hero-light.png" alt="MCode Main Window" width="100%">
</picture>

## Core Features

| Feature | Value |
| :--- | :--- |
| Cross-Agent Orchestration | Mix models and tools by task tier with isolated workspaces, automated checks, and staged review before merge |
| Unified Tools & Controlled Sessions | Connect major CLIs, ACP tools, and model APIs with multi-account routing, queuing, revert, and language controls |
| MoCo Steward & Attention Inbox | Steward schedules tasks and gates risky operations while all pending approvals land in one inbox |
| Kanban Goals & Scheduled Automation | Break large goals into dependency-ordered tasks with isolated execution, and run scheduled jobs with sleep prevention |
| Native Desktop Workbench | Smooth rendering for long threads and concurrent sessions, with Git review, artifacts, terminal, and full-text search |
| Mobile Remote Control | Check progress and continue chats from your phone, with offline push notifications and inline approval replies |

## Cross-Agent Orchestration

MCode coordinates multiple models and coding tools while keeping file writes isolated.

<img src="docs/images/swarm.png" alt="Orchestration and Subagents" width="100%">

- **Tiered Routing & Cross-Project Dispatch**: Includes five built-in tiers (`read`, `chore`, `edit`, `deep`, `design`). The lead agent mixes models and tools per tier, remembers orchestration choices per project, and dispatches subagents across projects.
- **Conflict-Free Parallel Isolation**: Tasks touching the same path queue automatically; tasks on different paths run in parallel inside isolated workspaces.
- **Automated Checks & Tiered Review**: Verification commands run automatically when subagents finish and trigger rework on failure. Choose AI review or human approval before merging.
- **`/goal` Mode**: Requests prefixed with `/goal` bypass delegation round caps, bee count limits, and total duration budgets; regular messages restore configured limits.
- **Interactive Mockup Finalization**: Design subagents preview live HTML mockups, iterate on your feedback, and finalize changes directly.
- **Floating Progress & Restart Safety**: Dedicated floating cards track live subagent progress, and incomplete work is never merged after an unexpected restart.

<img src="docs/images/swarm-floats.png" alt="Subagent Floating Cards" width="100%">

<img src="docs/images/swarm-bee.png" alt="Subagent Session" width="100%">

See [docs/reference.md](docs/reference.md) (Chinese) for full configuration and specifications.

## Unified Tools & Controlled Sessions

MCode connects multiple coding tools and model providers in a single workbench:

- **Primary CLIs**: Claude Code, Codex, Antigravity
- **Other CLIs**: Copilot, Pi, OMP, Command Code
- **ACP Tools**: Cline, Cursor, OpenCode, Grok, Devin, Mistral Vibe, Factory Droid
- **Built-in Engine & APIs**: Built-in engine, Anthropic, OpenAI, DeepSeek, Z.ai, Meta, custom endpoints, and Magpie gateway

Session and account controls include:

- **Multi-Account Routing & Usage Tracking**: Supports six routing strategies with quota cooldowns, displaying quotas, balances, and session costs in one panel.
- **Steer & Queue Management**: Steer active runs or reorder, edit, delete, and promote queued messages at any time.
- **Revert & Recovery**: Revert turns and roll back files to checkpoints, with automatic session recovery and retries across transient network failures.
- **Plan Mode with Question Cards**: Trade-offs in Plan mode prompt structured question cards (recommended option first) before drafting the plan, then submit for approval via `exit_plan_mode` with execution details collapsed by default.
- **AI Reply Language**: Configurable as Match interface language, Simplified Chinese, English, or Off, appending a per-turn reply language reminder and matching built-in prompts.
- **Tool Output Redaction & Loop Guard**: External tool outputs automatically redact credentials and wrap results in `<untrusted-data>` delimiters for the model; identical failing tool calls warn after 2 consecutive failures and stop at 4.

## MoCo Steward & Attention Inbox

<img src="docs/images/steward.png" alt="MoCo Steward" width="100%">

MoCo Steward reads workspace state and schedules Kanban tasks without directly editing code or pushing to remotes.

When a risky operation is triggered, Steward presents a decision card for confirmation first.

The Attention Inbox aggregates five pending event types in one place:

- Session approval requests
- Kanban approval requests
- Kanban review requests
- Goal planning failures
- Mockup finalization requests

## Kanban Goals & Scheduled Automation

<img src="docs/images/kanban.png" alt="Kanban Board" width="100%">

<img src="docs/images/automation.png" alt="Scheduled Automation" width="100%">

Create a Goal for large requirements and let the planner decompose it into dependency-linked Kanban tasks.

Each task runs in an isolated workspace and merges only after passing verification.

Scheduled automations run on cron schedules, evaluate stop conditions, and prevent system sleep while active.

## Native Desktop Workbench

<img src="docs/images/git.png" alt="Git and PR Review" width="100%">

<img src="docs/images/search.png" alt="Cross-Session Search" width="100%">

- **Smooth Rendering & Bilingual UI**: Built in pure Go with GPU-native UI rendering for responsive long threads and parallel work. Both desktop and web remote interfaces support Simplified Chinese, English, and system language, and the sidebar supports auto-discovered or custom project icons.
- **Code Review & Integrated Tools**: Unified Git and PR review panel (with multi-select batch fixes and in-card merge), integrated terminal, file manager with in-place text editing and keyboard shortcuts, Mermaid diagrams, and web preview.
- **Artifacts Tab & Built-in Browser**: Integrates Open Artifact with a right-panel Artifacts tab to browse and open project artifacts with automatic theme sync. The built-in browser supports `⌘R` reload, `⌘[` / `⌘]` back/forward, `⌘L` focus address bar, `⌘T` / `⌘W` / `⇧⌘[` / `⇧⌘]` tab controls, and `⌘F` find-in-page.
- **Cross-Session Full-Text Search**: Search messages across all historical sessions from the command palette and jump straight to matches.
- **Knowledge, Retention & Security**: Built-in project docs, memory proposal approval, MCP tool proxy, encrypted config backup, and configurable log retention (90 days by default; set to 0 to keep forever).

## Mobile Remote Control

<img src="docs/images/remote-web.png" alt="Mobile Remote Control" width="320">

Connect directly from a mobile browser over LAN, TLS, or Tailscale.

Operate the following features from mobile in sync with desktop:

- Sessions and orchestration
- Approvals, questions, and Kanban task review
- Mockup preview and finalization
- Code change review
- Running scripts

With offline push enabled, you can reply to approval requests directly from notifications.

## Installation

### Homebrew (macOS)

```sh
brew tap miniers/tap
brew trust miniers/tap
brew install --cask miniers/tap/mcode
```

Update with `brew upgrade --cask mcode`.

### Release Downloads

Download installers from the [MCode Releases](https://github.com/miniers/MCode/releases/latest) page:

- **macOS**: Download `mcode-<version>-arm64.dmg` (Apple Silicon) or `mcode-<version>-amd64.dmg` (Intel), open it, and drag MCode into Applications.
- **Windows**: Download `mcode-setup-<version>-amd64.exe`.

## Quick Start & Platforms

- **Platform Support**: macOS 14.0+ is the primary platform; Windows is best-effort.
- **Setup & Usage**: See [docs/user-guide.md](docs/user-guide.md) (Chinese) for installation and setup, and [docs/agent-install.md](docs/agent-install.md) (Chinese) for automated agent setup.
- **Local Development**: Run `go tool mygo dev` (requires Go 1.27.5). Run `scripts/check.sh` for full checks, or pass `--changed` to reuse test cache and skip frontend checks when `web/` is unchanged. See [docs/reference.md](docs/reference.md) (Chinese) for the full developer and release guide.

## Documentation

| Path | Description |
| :--- | :--- |
| [docs/user-guide.md](docs/user-guide.md) | New user guide: installation, agent setup, and Magpie gateway configuration (Chinese) |
| [docs/agent-install.md](docs/agent-install.md) | Installation and setup steps for AI agents (Chinese) |
| [docs/reference.md](docs/reference.md) | Technical reference: glossary, subsystem specs, layout, and dev/release workflow (Chinese) |
| [docs/remote-control-protocol.md](docs/remote-control-protocol.md) | Remote control protocol specification including offline push (Chinese) |
| [docs/remote-control.schema.json](docs/remote-control.schema.json) | JSON-RPC 2.0 Schema contract for remote control |
| [docs/THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md) | Third-party component and asset license notices |
| [CHANGELOG.md](CHANGELOG.md) | Release changelog (Chinese) |

## Acknowledgements

MCode was inspired by Droppy Code, which brought multiple AI coding sessions into a single desktop window.

MCode is an independent implementation built around that idea, focused on performance for long threads and concurrent sessions.

MCode contains no source code or assets from Droppy Code.

## License

Licensed under the [Apache License 2.0](LICENSE). See [NOTICE](NOTICE) for copyright attribution and [docs/THIRD_PARTY_NOTICES.md](docs/THIRD_PARTY_NOTICES.md) for third-party notices.
