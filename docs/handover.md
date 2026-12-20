# Machine Handover Guide

This runbook explains how to move your `~/.tether/` configuration, shared skills, MCP definitions, and optional transcripts to another laptop or remote Linux host.

## Bundle Contract

Every archive created by `make export` is a standard zip file with a top-level `manifest.json` file that defines the contract between devices.

| Field | Meaning |
| --- | --- |
| `schema_version` | Contract version (`1`) checked strictly on import |
| `created_at` | UTC timestamp when the bundle was exported |
| `source_os` | Operating system name of the exporting host |
| `source_host` | Hostname of the exporting machine |
| `tether_version` | Version of `tether` that built the archive |
| `include_machine` | Whether `machine.md` was included in the archive |
| `include_sessions` | Whether portable Claude and Codex JSONL transcripts were included |
| `files` | List of archive paths with `scope`, `sha256`, `size`, and `mtime_utc` |

Each archived file carries one of three scopes so machine-specific paths never clobber another device.

| Scope | Included by default | Contents |
| --- | --- | --- |
| `shared` | Yes | `convention.md`, `convention/`, `compact.md`, `lessons.md`, `config.toml`, `skills.toml`, `mcp.json`, and `skills/{private,public}/` |
| `machine_local` | No | `machine.md`, opted in with `--include-machine` |
| `session` | No | Portable Claude and Codex JSONL transcripts, opted in with `--include-sessions` |

## Export on the Source Machine

Verify local state first, then build a timestamped zip archive under `bundles/`.

```bash
make status
make export
```

To include portable Claude and Codex JSONL session transcripts alongside `~/.tether/`, pass `EXPORT_FLAGS`.

```bash
make export EXPORT_FLAGS="--include-sessions"
```

Transfer the zip archive over a private channel such as Tailscale, AirDrop, or encrypted storage. Never commit `bundles/` to git.

## Import on the Target Machine

Install Go 1.27 or later, Git, optional GNU Make, and the coding harnesses you plan to use, then clone `tether`.

```bash
git clone https://github.com/zirachw/tether.git
cd tether
```

Preview the archive before writing any file. Import verifies every SHA-256 checksum against `manifest.json` first and flags any local file that is newer than the archive as `conflict`.

```bash
make preview-import BUNDLE=bundles/tether-bundle-20261220-010000.zip
```

Apply the import once the preview matches expectations. Existing files that are replaced are backed up automatically under Tether's state directory.

```bash
make import BUNDLE=bundles/tether-bundle-20261220-010000.zip
```

Use `IMPORT_FLAGS` when you explicitly want session transcripts, `machine.md`, or conflict overrides.

```bash
make import BUNDLE=bundles/tether-bundle-20261220-010000.zip IMPORT_FLAGS="--include-sessions --force"
```

## Post-Import Wiring

After importing `~/.tether/`, project rules, skills, MCP servers, and sessions into the installed harnesses on the new machine.

```bash
make status
make preview-config
make config
make skills
make mcp
make preview-sessions
make sessions
```

Create or edit `~/.tether/machine.md` locally for any machine-specific tool paths or workspace conventions.
