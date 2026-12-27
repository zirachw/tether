# Tether User Guide

Tether keeps your coding agent rules, skills, MCP servers, hooks, and chat sessions synchronized from one private folder (`~/.tether/`). Instead of repeating edits across Claude, Codex, Antigravity, OpenCode, and T3 Code, you edit files in `~/.tether/` once and project them outward without touching unmanaged harness files.

## Core Setup and Usage

Follow these six steps to bootstrap a machine and sync your harnesses safely.

### 1. Check Detected Harnesses and Initialize `~/.tether/`

Run `make status` to inspect installed harnesses, running apps, and drift, then seed starter files into `~/.tether/` without overwriting anything that already exists.

```bash
make status
make init-config
```

Initialization creates six files and two skill directories inside `~/.tether/` (or `$TETHER_HOME`).

| Path | Purpose |
| --- | --- |
| `convention.md` | Shared engineering rules mirrored to every detected harness |
| `compact.md` | Template copied to `private/compact.md` for resuming after context compacts |
| `lessons/` | Short cards on habits to avoid, read by `tether check --lessons`. It starts with `habits.md`, and each further `.md` file is read as well |
| `config.toml` | Hook profile, custom command-gate rules, default models, sync options, AST checks |
| `skills.toml` | Inventory documenting your `[public.*]` and `[private.*]` skills |
| `mcp.json` | Canonical MCP server entries using `${ENV_VAR}` placeholders instead of raw tokens |
| `skills/private/` | Custom self-made skills (`<name>/SKILL.md`) |
| `skills/public/` | Upstream public skills installed from GitHub repos (`<name>/SKILL.md`) |

Add `~/.tether/machine.md` locally for paths or tools that apply only to the current laptop or server.

### 2. Preview and Sync Rules, Skills, and MCP Servers

Every sync target has a read-only `preview-*` sibling so you can inspect planned writes first.

```bash
make preview-config && make config
make preview-skills && make skills
make preview-mcp && make mcp
```

Tether writes only to harnesses whose folder exists, and names the ones it skipped. Your own rules and hooks stay. Tether writes its guidance between `<!-- tether:start -->` and `<!-- tether:end -->` markers in each rules file, and adds its own hooks beside yours. A file that Tether cannot read is left alone with a warning, and every file it changes is copied to the backup folder first.

Skills sync by SHA-256 hash without overwriting newer edits inside a harness. A skill of your own that shares a name with a Tether skill is reported as a conflict and stays as it is. If you edited a skill inside a harness and want that newer copy back in `~/.tether/skills/`, run `make pull-skills`.

MCP sync updates only the servers that Tether wrote. A server you added yourself stays as it is in every harness, even when `~/.tether/mcp.json` has one with the same name. Write a secret as `${NAME}` and Tether translates it into the form each harness reads. For Codex, managed entries stay inside explicit `tether:mcp` comment markers in `~/.codex/config.toml` and are validated with a strict TOML parser before any bytes are written.

| Harness | Env syntax in target config | Notes |
| --- | --- | --- |
| Claude | `${NAME}` | Written into `~/.claude.json` under `mcpServers` |
| Codex | `env_vars = ["NAME"]` | Forwards a variable only under its own name (`"TOKEN": "${TOKEN}"`), and reports any name Codex cannot map |
| Antigravity | `${NAME}` | Written into `~/.gemini/config/mcp_config.json` |
| OpenCode | `{env:NAME}` | Written into `~/.config/opencode/opencode.json` under `mcp` |

### 3. Preview and Sync Sessions

Session sync handles multi-account Claude Desktop sidebars, two-way Antigravity Desktop and T3 Antigravity ACP folders (T3 Code's isolated Antigravity profile), and importing Claude, Codex, Antigravity, and OpenCode sessions into T3 Code's `statev2.sqlite`.

```bash
make preview-sessions
make sessions
```

T3 Code shows a chat under the project whose folder it was started in, or for a Claude Desktop chat, the folder it was moved to. A chat from a subfolder goes to the same project, and `t3_match_subfolders = false` in `config.toml` turns that off.

Use interactive mode when you want to review and approve individual Claude Desktop, Antigravity, and T3 Code actions (`[add]`, `[mod]`, `[archive]`, `[del]`, and `[conflict/revive]`) before writing.

```bash
make choose-sessions
```

If Claude Desktop, Antigravity, or T3 Code is still running, Tether asks before closing it in an interactive shell and exits unchanged in non-interactive shells. Every live database or sidebar write creates a timestamped backup first, and each kind keeps the newest `backup_keep` ones (5 by default). T3 Code keeps at most 2, since each one holds its whole database.

### 4. Share Chats Across Harnesses

Use `tether share` to copy chosen chats from one harness into any other supported harness, including T3 Code, so you can continue the same conversation in a different tool.

<p align="center">
  <img src="../assets/share.svg" alt="A chat that started in Claude is copied with tether share and continues in Codex with the earlier messages in place." width="100%"/>
</p>

```bash
tether share
tether share --from claude --to codex,opencode,t3 --days 7
tether share --to all --preview
make preview-share SHARE_FLAGS="--to all --days 7"
```

While it works, `tether share` shows the passed time, the app, and the chat it is at, and it ends with the number of copied, updated, unchanged, and failed chats.

Tether records each shared copy in `share-sync.json` inside its state directory so copies never multiply or overwrite active work.

- An uncontinued copy updates automatically when the original grows, and stays hidden in T3 Code so the chat does not appear twice.
- When the original moves to another folder, its uncontinued copy moves along with the next share. Codex keeps the folder of a chat for good, so Tether backs up that copy, deletes it, and imports the chat again. A copy in Claude Desktop stays where the app has it.
- The name and the archive state of a chat travel with it, also without new messages. Archived chats are shared too and arrive archived. Antigravity cannot archive, so the copy is named `[Archived] ...` there until the original is opened again.
- When the folder of a chat no longer exists, its copy goes to the nearest parent folder that does, since Codex and OpenCode refuse such a chat.
- Codex dates every imported message with the day of the import. Tether writes the original dates back into the copy after each import.
- A copy that you continue in the target harness becomes an independent chat, is never overwritten by later shares, and links to the original as a fork in T3 Code.
- Messages carry over with an origin note, and tool calls become short step notes. Thinking blocks and images are omitted.
- A long Codex chat is stored in several files. Tether reads all of them, and it reports the chat as `failed` when one is missing, so you never get an incomplete copy.
- Antigravity has no import command, so Tether writes a new `conversations/*.db` file and its row in the chat list. Antigravity must be closed, and the chat list is backed up first. The copy uses no model quota. This format is not documented and was checked with version `1.6.1`, so try one chat first after an Antigravity update.
- T3 Code sorts chats by project. When a chat's folder has no project yet, `tether share` adds one with T3 Code's own `t3 project add` command. When the folder no longer exists, it takes the nearest parent that does, unless that is as wide as `Documents`. The project of a whole drive, such as `C:\`, takes only the chats of the drive itself, and none of its subfolders.
- T3 Code does not search the files of a whole drive, and it has no setting for that. So the file search finds nothing in such a project. To search files, first move the thread to a project with a normal folder.

### 5. How Delete, Archive, and Resurrect Work

Tether stores the last-synced progress snapshot for each synced session in its state directory so deletions and continuations never silently destroy work. Every harness follows the same lifecycle rules.

| Event | Cross-account and harness effect | T3 Code effect |
| --- | --- | --- |
| Archive in Claude, Codex, or OpenCode | Preserved in source harness (Antigravity has no archive) | Matching thread is archived, and unarchiving brings it back |
| Delete with unchanged surviving copy | Deletion propagates cleanly instead of resurrecting stale copies | Matching thread is archived rather than deleted |
| Unreadable or empty harness scan | Treated as a read error so nothing is deleted | Nothing is archived |
| Compacted or continued Claude chat | Older transcript IDs are chained and marked on delete | Stays one thread with its full history |
| Fork of an existing chat | Sibling branch stays independent from its parent | Imported as its own thread linked to its parent (unlinked for Antigravity) |
| Parent of a fork is archived or deleted | Fork is left untouched | Fork stays active and keeps its link |
| Continuation after delete or archive | Raises a `[conflict/revive]` action so newer work is kept with a warning | Thread revives with the newer messages (`make choose-sessions` lets you pick explicitly) |

### 6. Update the Harnesses

Preview the plan first. It prints the exact command for each tool and changes nothing.

```bash
make preview-update
make update
make update NAME=codex
```

Tether looks up `claude`, `codex`, `agy`, and `opencode` on your `PATH` and picks the command from where each one is installed.

| Found as | What runs |
| --- | --- |
| An npm package | `npm install -g` into the same npm folder |
| Any other install | The tool's own updater, such as `codex update` |
| A copy with no known updater | Nothing, and the line says `manual` |
| Not on `PATH` | Nothing, and the line says `missing` |

Run `make preview-sync` afterwards, since a new version can change the files that Tether reads.

## Optional and Advanced

Use these features when you want stricter hooks, automated milestone checks, private planning files, or remote phone access.

### Hook Profiles

Pass `HOOKS` to `make config` or `make sync` to tune hook strictness across Claude, Codex, Antigravity, and T3 Code Antigravity profiles. OpenCode receives no hooks.

| Profile | Pre-command safety gate | Post-edit and stop gates |
| --- | --- | --- |
| `off` | Disabled | Disabled |
| `safety` | Active (default) | Disabled |
| `full` | Active | Active in Claude, Codex, and Antigravity, using scripts listed in `~/.tether/config.toml` |

List the scripts of the `full` profile under `[hooks]` in `~/.tether/config.toml`. A relative path starts at `~/.tether/`, and a script that does not exist is skipped.

```toml
[hooks]
post_edit_gates = [{ script = "gates/layout.py", args = ["--hook"] }]
stop_gates = [{ script = "gates/writing.py", args = ["--stop"] }]
```

A script reads the event as JSON on standard input. It exits with code 2 and writes the problem to standard error to report a finding. Codex sends the patch text after an edit and no file path, so a post-edit script that needs a path finds none there.

Keep `HOOKS=safety` during normal coding so fast safety rules run immediately while slower static checks wait for milestones.

### Milestone Checks and Lesson Audits

Inspect active AST rules, audit which anti-patterns in `lessons/` have automated coverage, and run checks once a milestone is complete.

```bash
go run ./cmd/tether check --list
go run ./cmd/tether check --lessons
make check
make test
make lint
```

The lessons audit reads every `.md` file in `~/.tether/lessons/` and lists cards with a heading such as `## L01 Title`, whose letter is free, and the check names on their `**Caught by**` line. Tether once kept them in one `lessons.md`, and `tether config` moves that file into the folder after a backup.

Run only added and affected tests locally while iterating, and let CI run the full cross-OS matrix.

### Keeping Private Files Untracked Without `.gitignore`

Store personal notes, plans, and `compact.md` under `private/` without adding `private/` to `.gitignore`, and stage tracked files by explicit path name. Place temporary scratch outputs under a visible `tmp/` folder at the project root so stale files stay easy to inspect and remove.

### Remote Phone Access Pattern

Keep Tether focused on syncing config, skills, MCP servers, and sessions, and pair it with a headless Linux host when working from a phone.

1. Run an always-on Linux machine or VPS with OpenCode (`opencode service start` or `opencode web --hostname 127.0.0.1 --port 4096`) and optionally a single-worker task queue on loopback.
2. Expose loopback ports privately inside your Tailscale network (`tailscale serve --bg http://127.0.0.1:4096`) with no public ports open.
3. Move your `~/.tether/` setup onto the remote host with [docs/handover.md](handover.md) so remote sessions enforce the same rules, skills, MCP definitions, and `make check` gates as your laptop.
