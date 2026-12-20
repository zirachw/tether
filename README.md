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

Running multiple AI coding harnesses and switching between personal, work, and gateway accounts splits your chat history, skills, MCP servers, global rules, and hooks across separate folders. Tether keeps them in sync from one `~/.tether/` directory.

- **Multi-account Claude Desktop sidebar sync** across real per-account folders (no symlinks or junctions), with `lastActivityAt` conflict resolution, deletion tombstones, continuation chaining, fork linking, and a review of each change with `--choose`.
- **Multi-provider T3 Code session sync** importing Claude, Codex, Antigravity, and OpenCode sessions into `statev2.sqlite` with SQLite online backups and subfolder matching. Forks, archives, and deletes follow the same rules for every harness.
- **Many-to-many chat sharing (`tether share`)** copying chosen chats across Claude, Codex, OpenCode, and T3 Code (and reading from Antigravity), updating uncontinued copies when originals grow, and linking continued copies as forks in T3 Code.
- **Two-way Antigravity sync** copying real conversation `.db` files, `brain/` transcripts, and `conversation_summaries.db` rows between Antigravity Desktop and T3 Code ACP profiles.
- **Hash-verified skills and canonical MCP sync** comparing `~/.tether/skills/` by SHA-256 and projecting `~/.tether/mcp.json` non-destructively into every detected harness without overwriting servers or newer skill edits of your own.
- **Shared rules, safety hooks, checks, and multi-device handover** mirroring `~/.tether/` guidance to every harness, `off`/`safety`/`full` hooks to Claude, Codex, and Antigravity, deterministic AST checks, and checksum-verified `manifest.json` export/import archives.

---

### How It Works <a name="how-it-works"></a>

Your rules, machine notes, MCP definitions, config, and shared skills live in `~/.tether/` (or `$TETHER_HOME`). Tether projects them across every detected harness and syncs transcripts between desktop clients and T3 Code.

```text
~/.tether/                      rules, machine.md, config.toml, skills.toml, mcp.json, skills/
    |
    +--> ~/.claude/             CLAUDE.md, settings.json hooks, .claude.json MCP, skills/
    +--> Claude Desktop         real-folder sidebar sync across accounts and gateway mode
    +--> ~/.codex/              AGENTS.md, hooks.json, config.toml MCP, skills/
    +--> ~/.gemini/             AGENTS.md, config/rules/, hooks.json, mcp_config.json, skills/
    +--> ~/.config/opencode/    AGENTS.md, opencode.json MCP, skills/ (when detected)
    `--> ~/.t3/userdata/        statev2.sqlite (Claude, Codex, Antigravity, OpenCode) and antigravity-acp
```

Running `make status` prints a read-only snapshot across every harness on the machine.

<p align="center">
  <img src="assets/status-preview.svg" alt="make status terminal output" width="760"/>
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
| `preview-claude`, `claude` | Syncs Claude Desktop sidebars across accounts and gateway mode and repairs entries |
| `preview-agy`, `agy` | Syncs Antigravity Desktop and T3 ACP conversations in both directions |
| `preview-t3`, `t3` | Backs up `statev2.sqlite` and imports Claude, Codex, Antigravity, and OpenCode sessions |
| `preview-sessions`, `sessions`, `choose-sessions` | Runs session sync (or interactive `--choose` review) across Claude, Antigravity, and T3 Code |
| `preview-share`, `share` | Shares chosen chats across Claude, Codex, OpenCode, and T3 Code (reads from Antigravity too) |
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
- [Habits Worth Breaking](templates/lessons.md) holds eight short cards on common engineering mistakes, each with a before and after diff and the check that catches it.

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
