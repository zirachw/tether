# tether <a name="tether"></a>

> Sync sessions, skills, rules, MCP servers, and hooks across Claude, Codex, Antigravity, OpenCode, and T3 Code, including multi-account setups, on Windows, Linux, and macOS from a single static Go binary.

<p align="center">
  <img src="assets/logo.svg" alt="tether" width="100%"/>
</p>

<div align="center">

[![CI](https://img.shields.io/github/actions/workflow/status/zirachw/tether/ci.yml?branch=main&style=for-the-badge&label=CI)][ci-url]
[![Go](https://img.shields.io/badge/go-1.27+-00ADD8?style=for-the-badge&logo=go&logoColor=white)][go-url]
[![Static Binary](https://img.shields.io/badge/build-static%20binary-2ea44f?style=for-the-badge)][go-url]
[![License](https://img.shields.io/badge/license-AGPL--3.0-A42E2B?style=for-the-badge&logo=gnu&logoColor=white)](LICENSE)
[![Windows](https://img.shields.io/badge/Windows-0078D6?style=for-the-badge&logo=windows&logoColor=white)][win-url]
[![macOS](https://img.shields.io/badge/macOS-000000?style=for-the-badge&logo=apple&logoColor=white)][mac-url]
[![Linux](https://img.shields.io/badge/Linux-FCC624?style=for-the-badge&logo=linux&logoColor=black)][linux-url]

</div>

---

### Table of Contents <a name="table-of-contents"></a>

The sections below cover the idea first, then setup, commands, and paths.

- [About](#about)
- [How It Works](#how-it-works)
- [Tested Versions](#tested-versions)
- [How to Run?](#run)
- [Make Targets](#targets)
- [Platform Paths](#paths)
- [Guides](#guides)
- [License](#license)
- [Author](#author)

---

### About <a name="about"></a>

I keep switching between AI coding apps and accounts, usually because one hits its limit halfway through a task. Then the next one knows nothing, and I start over.

> _"/init first, then read the whole repo. Claude was halfway through this, so pitch me your understanding and what's left in the queue."_

The setup doesn't come along either. I add the same skills, rules, and MCP servers again, and over time they drift apart, so a rule I fixed in one app is still the old one in the next.

So I made Tether. I keep one setup in `~/.tether/`, and every app gets it. When I move to another app, the chat can come along.

<p align="center">
  <img src="assets/architecture.svg" alt="Two laptops side by side, this device and another device. On this device, the folder ~/.tether/ holds your rules, skills, MCP servers, and hooks, and tether copies them into each app's own folder, ~/.claude/, ~/.codex/, ~/.config/opencode/, and ~/.gemini/. A chat that started in Claude is copied with tether share, continues in Codex, and can move on to OpenCode, Antigravity, or T3 Code, in any direction. With tether export and tether import, one zip file that you move carries the setup, and Claude and Codex chats, between the two devices. On the other device, tether share copies those chats to the other apps too." width="100%"/>
</p>

Each part of the picture is one command, and you can preview a sync before it changes anything.

- **One setup for every app:** `tether config`, `tether skills`, and `tether mcp` copy your rules, skills, and MCP servers into each app, and hooks into Claude, Codex, and Antigravity.
- **Chats between apps:** `tether share` copies a chat from any app to any other, so you continue where you stopped. It works with Claude, Codex, OpenCode, Antigravity, and T3 Code.
- **Chats between Claude accounts:** `tether claude` shows the same chat list in every account.
- **Chats in T3 Code and Antigravity:** `tether t3` brings the chats of your other apps into T3 Code, and `tether agy` keeps Antigravity's chats the same in both.
- **Another device:** `tether export` and `tether import` move your setup in one zip file, with your Claude and Codex chats if you want.
- **Nothing lost:** Tether makes a backup before it writes, and it never overwrites a chat that you continued.

**Why not just use T3 Code?** T3 Code works great when you start new chats inside it with its own tools. Tether is for when your chats and setups are already scattered across Claude, Codex, Antigravity, OpenCode, and multiple accounts or devices, and you want them synced across the apps and/or T3 Code.

The [User Guide](docs/guide.md) explains each one in detail.

---

### How It Works <a name="how-it-works"></a>

Your rules, machine notes, MCP definitions, config, and shared skills live in `~/.tether/` (or `$TETHER_HOME`). Tether projects them across every detected harness and syncs transcripts between desktop clients and T3 Code.

<p align="center">
  <img src="assets/folders.svg" alt="What ~/.tether/ writes to. ~/.claude/: CLAUDE.md, settings.json hooks, .claude.json MCP, skills/. Claude Desktop: The same chat list for every account, also when you use an API. ~/.codex/: AGENTS.md, hooks.json, config.toml MCP, skills/. ~/.gemini/: AGENTS.md, config/rules/, hooks.json, mcp_config.json, skills/. ~/.config/opencode/: AGENTS.md, opencode.json MCP, skills/. ~/.t3/userdata/: Threads from all four apps in statev2.sqlite, and antigravity-acp." width="100%"/>
</p>

Running `make status` prints a read-only snapshot across every harness on the machine.

<p align="center">
  <img src="assets/status-preview.svg" alt="make status terminal output" width="100%"/>
</p>

The Go codebase stays split into seven focused package areas.

| Path | Role |
| --- | --- |
| `cmd/tether/` | CLI entry point, flag parsing, and subcommand dispatch |
| `internal/harnesses/` | Standalone harness readers and writers for Claude, Codex, Antigravity, and OpenCode |
| `internal/aggregators/t3code/` | UI aggregator store, event projectors, and sync for T3 Code `statev2.sqlite` |
| `internal/sessions/` | Cross-harness gatherer, interactive `--choose` reviewer, and many-to-many `share` |
| `internal/workspace/` | Canonical rules, hooks, SHA-256 skills, MCP sync, CLI updater, and `manifest.json` handover |
| `internal/hooks/` and `internal/checks/` | Pre-command safety gate, Antigravity hook adapter, and deterministic AST milestone checks |
| `internal/{config,paths,sqlite,state,status,system}/` | Typed TOML config, OS paths, pure-Go SQLite wrapper, state backups, status, and process guards |

---

### Tested Versions <a name="tested-versions"></a>

Tether reads files that each harness can change in any release, so this table shows the versions it was checked with on Windows 11. A newer version usually works.

- **First time:** install only the harnesses you use, sign in, and start one chat in each, so that their files exist. Then follow [How to Run?](#run).
- **To update:** run `make preview-update` to see the plan, then `make update`. It finds each command-line tool on your `PATH` and updates that same copy, wherever it is installed. Add `NAME=codex` for a single tool. Desktop apps update on their own or through the links below.
- **After an update:** run `make preview-sync`, and open an issue when the preview looks wrong.

Each name in the table links to the release notes.

| Harness | Tested version | Install | Update | What Tether covers |
| --- | --- | --- | --- | --- |
| [Antigravity CLI](https://antigravity.google/docs/changelog/) | `1.6.1` | [Guide](https://antigravity.google/docs/getting-started/?tab=cli) | `agy update` | Rules, skills, hooks, MCP, two-way `conversations/*.db` |
| [Claude Code CLI](https://code.claude.com/docs/en/changelog) | `2.1.353` | [Guide](https://code.claude.com/docs/en/setup) | `claude update` | Rules, skills, hooks, MCP, JSONL sessions |
| [Claude Desktop](https://claude.com/changelog) | `19.39161.4.0` | [Download](https://claude.com/download) | In the app | Real-folder sidebars per account (18.35363 or later) |
| [Codex CLI](https://github.com/openai/codex/releases) | `0.179.0` | [Guide](https://learn.chatgpt.com/docs/codex/cli) | `codex update` | Rules, skills, hooks, TOML MCP, `state_5.sqlite` sessions |
| [Codex Desktop](https://learn.chatgpt.com/docs/changelog) | `26.1201.5006.0` | [Microsoft Store](https://apps.microsoft.com/detail/9PLM9XGG6VKS) | Microsoft Store | Shares `~/.codex` with Codex CLI and T3 Code |
| [OpenCode CLI](https://github.com/anomalyco/opencode/releases) | `2.6.4` | [Guide](https://opencode.ai/docs/) | `opencode upgrade` | Rules, skills, `opencode.json` MCP, `opencode.db` sessions into T3 Code |
| [T3 Code (Beta)](https://github.com/pingdotgg/t3code/releases) | `0.1.17` | [Download](https://t3.codes/download) | Download again | `statev2.sqlite` threads and `antigravity-acp` |

Tether itself needs [Go][go-url] 1.27 or later and was checked with `1.27.5`. It compiles with `CGO_ENABLED=0` using two pure-Go modules (`modernc.org/sqlite` and `github.com/BurntSushi/toml`).

GitHub Actions runs `golangci-lint`, `tether check`, the test suite, and `tether status` on Windows, macOS, and Linux. The names of running desktop apps on macOS and Linux still need a check on a real machine.

---

### How to Run? <a name="run"></a>

> [!NOTE]
> Before you start, make sure you have:
>
> - [**Go**][go-url] - `1.27` or later on `PATH`
> - [**Git**][git-url] - for cloning the repository
> - **At least one harness** - see the install links in [Tested Versions](#tested-versions)
> - [**GNU Make**][make-url] - optional, for `make` targets (without Make, build once with `go build -o bin/tether ./cmd/tether` or run `go run ./cmd/tether <command>`)

> [!TIP]
> **Let your agent do the setup.** Tether ships a skill that walks Claude Code, Codex, or another agent through the steps below and shows you a preview before anything is written. It needs [Node.js](https://nodejs.org/).
>
> ```bash
> npx skills add zirachw/tether --skill tether -g
> ```
>
> Then ask your agent: "Set up tether on this machine". Run the session sync yourself afterwards, since it closes the desktop apps.

To set it up by hand, run these steps from a standalone terminal outside the desktop apps.

1. **Clone the repository**

   ```bash
   git clone https://github.com/zirachw/tether.git
   cd tether
   ```

2. **Inspect detected harnesses and drift**

   ```bash
   make status
   ```

3. **Seed `~/.tether/` from starter templates**

   ```bash
   make init-config
   ```

   Edit `~/.tether/convention.md`, `~/.tether/config.toml`, `~/.tether/skills.toml`, `~/.tether/mcp.json`, and optional `~/.tether/machine.md` to fit your setup.

4. **Preview and sync**

   ```bash
   make preview-sync
   make sync
   ```

   See [docs/guide.md](docs/guide.md) for the full setup and usage guide, hook profiles, interactive `--choose` session review, and remote-host pairing.

> [!WARNING]
> Live session sync targets (`make claude`, `make agy`, `make t3`, `make sessions`) create a timestamped backup before writing and ask before closing any running desktop app (or exit unchanged if you decline or run non-interactively).

---

### Make Targets <a name="targets"></a>

Every sync target has a read-only `preview-*` sibling. Pass `HOOKS=off`, `HOOKS=safety` (default), or `HOOKS=full` to control hook intensity.

| Target | Effect |
| --- | --- |
| `help` | Lists every available target |
| `status` | Shows OS, harness counts, running status, skill drift, and MCP count |
| `init-config` | Seeds missing starter files in `~/.tether/` from `templates/` without overwriting |
| `preview-config`, `config` | Mirrors rules to every detected harness, and hooks to Claude, Codex, Antigravity, and T3 ACP profiles |
| `preview-skills`, `skills`, `pull-skills` | Diffs and syncs skills by SHA-256 hash without touching unmanaged harness skills |
| `preview-mcp`, `mcp` | Syncs `~/.tether/mcp.json` into every detected harness and leaves servers you added yourself alone |
| `preview-claude`, `claude` | Syncs Claude Desktop sidebars across accounts, also when it runs on an API, and repairs entries |
| `preview-agy`, `agy` | Syncs Antigravity Desktop and T3 ACP conversations in both directions |
| `preview-t3`, `t3` | Backs up `statev2.sqlite` and imports Claude, Codex, Antigravity, and OpenCode sessions |
| `preview-sessions`, `sessions`, `choose-sessions` | Runs session sync (or interactive `--choose` review) across Claude, Antigravity, and T3 Code |
| `preview-share`, `share` | Shares chosen chats across Claude, Codex, OpenCode, Antigravity, and T3 Code |
| `preview-sync`, `sync` | Runs sessions, skills, MCP, and config sync together |
| `export`, `preview-import`, `import` | Packs, previews, or imports checksum-verified `manifest.json` bundles under `bundles/` |
| `preview-update`, `update` | Updates each installed harness CLI in the place it is installed, and skips the ones that are missing |
| `build` | Compiles a static `CGO_ENABLED=0` binary to `bin/tether` |
| `check` | Runs deterministic AST milestone checks across `cmd/`, `internal/`, and `tests/` (`tether check --list` and `--lessons` show the rules and lessons) |
| `test`, `lint` | Runs offline tests (`tests/{harness,behaviour,rules}`) and `golangci-lint` (`depguard`, `dupl`, `funlen`, `gocognit`, `gocyclo`, `gosec`, `nestif`, `lll`, `decorder`, `wsl_v5`) |

---

### Platform Paths <a name="paths"></a>

Tether resolves every harness location natively per operating system and honors `TETHER_HOME`, `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `OPENCODE_CONFIG_DIR`, `T3CODE_HOME`, and XDG environment variables.

| Data | Windows | macOS | Linux |
| --- | --- | --- | --- |
| Canonical config, MCP, skills | `%USERPROFILE%\.tether` | `~/.tether` | `~/.tether` |
| Backups and sync state | `%LOCALAPPDATA%\tether` | `~/Library/Application Support/tether` | `~/.local/state/tether` |
| Antigravity Desktop data | `%USERPROFILE%\.gemini\antigravity` | `~/.gemini/antigravity` | `~/.gemini/antigravity` |
| Claude transcripts and MCP | `%USERPROFILE%\.claude` and `.claude.json` | `~/.claude` and `.claude.json` | `~/.claude` and `.claude.json` |
| Claude Desktop sidebars | `%APPDATA%\Claude` and `%LOCALAPPDATA%\Claude-3p` | `~/Library/Application Support/Claude` and `Claude-3p` | `~/.config/Claude` |
| Codex sessions and config | `%USERPROFILE%\.codex` | `~/.codex` | `~/.codex` |
| OpenCode config and DB | `%USERPROFILE%\.config\opencode` and `%USERPROFILE%\.local\share\opencode` | `~/.config/opencode` and `~/.local/share/opencode` | `~/.config/opencode` and `~/.local/share/opencode` |
| T3 Code database | `%USERPROFILE%\.t3\userdata\statev2.sqlite` | `~/.t3/userdata/statev2.sqlite` | `~/.t3/userdata/statev2.sqlite` |

---

### Guides <a name="guides"></a>

These guides go deeper than this page.

- [User Guide](docs/guide.md) covers initialization, `config.toml`/`skills.toml`/`mcp.json`, hook profiles, `--choose` session review, delete/archive/resurrect rules, milestone checks, and remote-phone Tailscale pairing.
- [Tether Skill](skills/tether/SKILL.md) teaches your coding agent to set up Tether, preview each sync, and run it safely.
- [Machine Handover Guide](docs/handover.md) documents the `manifest.json` zip contract and step-by-step migration across laptops or a Linux VPS.
- [Habits Worth Breaking](templates/lessons/habits.md) holds eight short cards on common engineering mistakes, each with a before and after diff and the check that catches it.

---

### License <a name="license"></a>

Copyright (C) 2026 zirachw. Tether is licensed under the [GNU Affero General Public License v3.0 only](LICENSE), which is strict about sharing. The points below are a summary, and the license text decides.

- **You may** use, study, and change Tether, also at work.
- **When you share it,** changed or not, you must pass on the source under this same license and keep the copyright notice.
- **When you change it and run it as an online service,** you must offer your changed source to its users.
- **There is no warranty.**

---

### Author <a name="author"></a>

<div align="center">
  <a href="https://github.com/zirachw">
    <img src="https://avatars.githubusercontent.com/u/148220821?v=4" width="64px" alt="zirachw"/>
    <br/>
    <sub><b>@zirachw</b></sub>
  </a>
</div>

<!-- MARKDOWN LINKS -->
[ci-url]: https://github.com/zirachw/tether/actions/workflows/ci.yml
[go-url]: https://go.dev/
[make-url]: https://www.gnu.org/software/make/
[git-url]: https://git-scm.com/
[win-url]: https://www.microsoft.com/windows
[mac-url]: https://www.apple.com/macos
[linux-url]: https://www.kernel.org/
