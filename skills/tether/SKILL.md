---
name: tether
description: Sync sessions, skills, rules, MCP servers, hooks, and milestone checks across Claude, Codex, Antigravity, OpenCode, and T3 Code. Use when setting up tether for the first time, checking harness drift, syncing configs or sessions, exporting multi-device handover bundles, or running tether milestone AST checks.
---

# Tether Operator Guide

Use this skill when setting up tether, syncing coding harnesses, auditing skill or config drift, exporting handover bundles, or running `tether check`.

## 1. Set Up for the First Time

Skip this section when `~/.tether/` exists and the repository is already cloned.

1. Check that `git --version` and `go version` (1.27 or later) work. Ask before installing anything that is missing.
2. Ask where the repository should live, then clone it and build the static binary.

   ```bash
   git clone https://github.com/zirachw/tether.git
   cd tether
   go build -o bin/tether ./cmd/tether
   ./bin/tether status
   ```

3. Show the detected harnesses, then seed the starter files. Existing files are never overwritten.

   ```bash
   ./bin/tether init-config
   ```

4. Tell the user that their own rules and hooks stay where they are. Offer to move rules they want in every harness into `~/.tether/convention.md`, and let them approve the text.
5. Preview each part and explain in plain words what would change.

   ```bash
   ./bin/tether config --preview
   ./bin/tether skills --preview
   ./bin/tether mcp --preview
   ./bin/tether sessions --preview
   ```

6. After a clear yes, run `config`, `skills`, and `mcp` without `--preview`. Ask the user to run `sessions` from a separate terminal, since it closes the desktop apps.

The commands below are written as `tether`. Run them from the cloned folder as `./bin/tether` (or `go run ./cmd/tether`).

## 2. Inspect State First

Run read-only status before changing any harness file or database.

```bash
tether status
```

Preview every mutating command before applying it.

```bash
tether sync --preview
tether sessions --preview
tether skills --preview
tether mcp --preview
tether config --preview
```

## 3. Sync Workspace Files

Edit canonical files inside `~/.tether/` (`convention.md`, `lessons.md`, `config.toml`, `skills.toml`, `mcp.json`, and `skills/{private,public}/`), never inside harness copies.

- Apply rules and hooks with `tether config --hooks safety` (use `off` or `full` only when asked).
- Sync shared skills with `tether skills`, or pull newer harness edits back into `~/.tether/skills/` with `tether skills --pull`.
- Sync canonical MCP servers with `tether mcp` using `${ENV_VAR}` references rather than raw secrets. A server the user added to a harness stays untouched.

## 4. Sync Sessions Safely

Live session writes touch SQLite databases and Claude Desktop sidebars, so always preview first and close running desktop apps when prompted.

- Run `tether sessions` for automatic sync, or `tether sessions --choose` to review adds, updates, archives, deletions, and `[conflict/revive]` items interactively.
- Run `tether share --to all --preview --days 7` to preview copying recent chats across Claude, Codex, OpenCode, Antigravity, and T3 Code, then `tether share` to copy selected chats without overwriting continued copies.
- Expect a session deleted in a harness to be archived in T3 Code, not deleted. A fork is never touched when its parent is archived or deleted.
- Never force-kill desktop apps in non-interactive shells, and never delete backups by hand. Tether keeps the newest `backup_keep` of each kind.

## 5. Update Harnesses

Run `tether update --preview` to see where each harness CLI is installed and which command would update it. Run `tether update` only when the user asks, since it installs software.

## 6. Multi-Device Handover

Use the checksum-verified `manifest.json` bundle contract when moving between laptops or a remote Linux host.

```bash
tether export
tether import bundles/<archive>.zip --preview
tether import bundles/<archive>.zip
```

Keep `machine.md` per device unless `--include-machine` is requested explicitly, and pass `--include-sessions` only when transferring portable Claude and Codex JSONL transcripts.

## 7. Milestone Checks

Run `tether check --list` to inspect active AST rules from `~/.tether/config.toml`, run `tether check --lessons` to see which lessons a tool enforces, and run `tether check cmd internal tests` at feature milestones rather than after every small edit.
