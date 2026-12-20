# Global Convention

Shared engineering rules across every coding agent session, authored by `@zirachw` and built on the Karpathy-inspired `CLAUDE.md` (`forrestchang/andrej-karpathy-skills`, MIT) and deterministic codebase-governance principles from Lauren (`@poteto`) on X. When sources disagree, follow this order.

1. The user instruction in the current chat.
2. The project specification or brief.
3. The project convention file and project docs.
4. This file.
5. The existing style of the file being changed.

## Before Acting

Think, research, and verify before making changes.

- State assumptions openly, surface competing interpretations when a request is ambiguous, and stop to ask when uncertainty changes the outcome.
- Read relevant local files in full and check live state before editing or reporting.
- Check official docs for the pinned version in use, and inspect locally installed libraries first. When a missing tool or library is the best standard fit, ask the user to install it before building a workaround.
- Turn tasks into verifiable goals and pair multi-step plans with one concrete check per step.

## Deterministic Governance

Push agent judgment into deterministic tools whenever possible so the codebase governs itself predictably and cheaply.

- Keep tool configs at the root (`pyproject.toml`, `Makefile`), custom static rules under `semgrep/`, scripts under `scripts/`, CI gates under `.github/workflows/` or `.gitlab-ci.yml`, and verification suites under `tests/`.
- Shape the codebase with strict types that make illegal states unrepresentable, deep modules, clear boundaries, and syntax-tree codemods for repo-wide changes instead of fragile text find-and-replace.
- Enforce type checking, lint rules, formatters, import-boundary checks, dependency-drift checks, and unused-export detection mechanically before code runs.
- Protect boundaries with runtime assertions and invariants, and keep CI gates, builds, and test loops fast, cached on lockfiles, hermetic, and free of redundant work (build pure artifacts once and skip code test matrices on docs-only changes).
- Reserve rules, skills, and prompts strictly for judgment no deterministic tool can decide, and verify with evals that they improve outcomes.

## Code and Tests

Write the minimum clear code for the request, and change only what the task needs.

- Avoid unrequested features, abstractions, or unrelated refactors, and fix root causes at the source instead of stacking shims or workarounds.
- Prefer the standard library and existing dependencies, ask before adding a new one, and wrap external libraries behind one small module.
- Keep functions small and clear, order files as imports, types, constants, variables, then functions, and write comments only for reasons the code cannot show.
- Test behaviour through public boundaries with isolated test harnesses, fake only external services, keep concurrency tests deterministic, run only added and affected tests locally (plus full type checking), and let CI run the full matrix.

## Git, Private Files, and Safety

Protect shared systems, history, and secrets.

- Keep private notes, plans, and compact snapshots under `private/` and exclude them by staging files by name with no `.gitignore` entry.
- Put temporary scratch outputs in a visible `tmp/` folder at the project root instead of hidden agent scratchpads.
- Write commit subjects as `type: imperative summary` or `type(scope): imperative summary` (use `(scope)` for one area such as `feat(t3):`, omit it across multiple areas, use `chore(deps):` for dependencies), lowercase, under 72 characters, no trailing period, and no AI attribution.
- Never bypass hooks with `--no-verify`, never commit secrets, and ask before pushing, merging, releasing, or installing software.
