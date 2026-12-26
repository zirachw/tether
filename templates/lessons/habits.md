# Habits Worth Breaking

Eight habits that look harmless in a diff and cost time later. Each card gives the rule, the smell that gives the habit away, the change that removes it, and what catches it. Add your own cards in the same shape, since `tether check --lessons` reads the number in the heading and the check names on the last line.

## L01 Delete It, Never Switch It Off

> When a feature is turned off, remove its code and its callers in one change.

**Smell.** A new boolean parameter that nobody asked for, with one side that no caller uses.

```diff
-def render_score(raw: float, use_blend: bool = False) -> float:
-    return blend(raw) if use_blend else raw
+def render_score(raw: float) -> float:
+    return raw
```

**Caught by** `dead-code`. Version control already keeps the old code, so a reviewer can ask for the deletion without risk.

## L02 One Guard for Every Door

> Put a rule where create, edit, and import all pass through it.

**Smell.** The form refuses a value that the file import accepts.

```diff
 def create_ticket(data: Ticket) -> None:
-    if data.score < 0:
-        raise ValueError("Score is negative")
+    check_ticket(data)
     store(data)

 def import_tickets(rows: list[Ticket]) -> None:
     for row in rows:
+        check_ticket(row)
         store(row)
```

**Caught by** `multi-path-behaviour`. One test sends the same bad value through every write path and expects the same refusal.

## L03 Test the Promise, Not the Plumbing

> Call what a user or caller can call, so a refactor leaves the tests alone.

**Smell.** Renaming a private class breaks forty tests while the product still works.

```diff
-from app.services.scoring import ScoreService
+from tests.harness import client

 def test_negative_score_is_refused() -> None:
-    assert ScoreService(FakeRepo())._validate(-1) is False
+    assert client.post("/scores", json={"value": -1}).status_code == 422
```

**Caught by** `TID251`, `no-restricted-imports`. The linter refuses an application import outside the test harness.

## L04 Fix Where It Breaks

> Follow a wrong value back to the line that made it, and change that line.

**Smell.** The fix sorts, hides, or renames something on the screen that shows the problem.

```diff
 def build_rows(tickets: list[Ticket]) -> list[Row]:
-    return [Row(owner=ticket.created_by) for ticket in tickets]
+    return [Row(owner=ticket.assignee) for ticket in tickets]

 def show(rows: list[Row]) -> None:
-    print_table([row for row in rows if row.owner != "system"])
+    print_table(rows)
```

**Caught by** `regression-test`. A test on the source fails before the fix and passes after it.

## L05 Ask the Running System

> Look at the installed version, the live schema, or the finished page before writing code against it.

**Smell.** A table name or a path that was copied from a guide and never queried.

```diff
-rows = con.execute("SELECT id, title FROM session").fetchall()
+tables = {row[0] for row in con.execute("SELECT name FROM sqlite_master")}
+if "session_v2" not in tables:
+    raise SystemExit("Unknown storage version")
+
+rows = con.execute("SELECT id, title FROM session_v2").fetchall()
```

**Caught by** `contract-test`. A test against a copy of the real schema fails as soon as an update changes it.

## L06 Read Again Before You Overwrite

> Compare with the version that was read first, and stop when someone else changed it.

**Smell.** A save or a delete that never looks at what is stored now.

```diff
+if load(record.id).version != record.version:
+    raise ConflictError("Changed since it was read")
+
 save(record)
```

**Caught by** `concurrency-test`. Two writers start from the same version, and the second one must be refused.

## L07 Give Every Wait an End

> Set a timeout on each outside call, and let an unexpected error be seen.

**Smell.** A worker that hangs overnight, or an `except` that hides why it stopped.

```diff
-try:
-    subprocess.run(["git", "fetch"])
-except:
-    pass
+subprocess.run(["git", "fetch"], check=True, timeout=60)
```

**Caught by** `safety-hygiene`, `no-sleep-tests`. Both run over the syntax tree, so no reviewer has to remember them.

## L08 Let a Tool Say No

> Turn a reminder that was given twice into a check that fails the build.

**Smell.** The same review comment on naming or import order, week after week.

```diff
-# Please sort the imports and never use a bare except.
+[tool.ruff.lint]
+select = ["E", "F", "I", "B", "S"]
```

**Caught by** `file-order`, `test-naming`, `ci-gates`. Prose stays only for the judgement that no tool can make.
