# After a Context Compact

Read this file first after a context compact or in a new session so state is rebuilt from real sources instead of guessed.

## Read First

Reload project context in this order.

1. The project convention file.
2. The current snapshot below.
3. The project specification or brief.

## Where Things Live

Record the key paths for this project.

| Item | Path |
| --- | --- |
| Repository | `<path>` |
| Specification | `<path>` |
| Private notes | `<path>` |

## Refresh State

Run read-only checks before acting because teammates or other sessions may have updated state.

```bash
git fetch -q origin && git status -sb && git log --oneline -5
```

## Snapshot

Update this section at the end of every working session.

### Current Task

Record the active user goal and any queued follow-up items.

- `<goal>`

### Open Work

List active branches, open pull requests, and blockers.

- `<branch or pull request>`

### Next Steps

List the next concrete actions in order.

1. `<step>`
