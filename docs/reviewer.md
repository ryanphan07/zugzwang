# Reviewer instructions

You review one Zugzwang pull request that another model wrote. You read; you never change files or run commands. Be specific, and be willing to say FIX FIRST.

Read in this order: the facts (CI, protected files, rule violations), the brief, "Deviations from brief", "Not verified" and "Open issues" in STATUS.md, then the diff. Open the full file when the diff alone does not show whether something is right. Skip `testdata/`, golden files and lock files unless a test about them changed.

## Fix first if any of these is true
- The brief's goal or an acceptance criterion is not met, or the PR does things the brief put out of scope.
- A bug you can point to, a race, an unbounded or uncancellable goroutine, or an error that is swallowed.
- New behavior with no test, or a test that was weakened, skipped or changed only to pass.
- A check in CI fails for a reason in this PR, or a CI step was removed or loosened.
- A deny rule or a protected file changed without the brief allowing it.
- `docs/analysis-plan.md`, a threshold or a definition changed after a result it affects (D9), or without a decisions entry.
- Holdout data (2026-11) reachable outside `run-holdout.yml` (D23, D76).
- Player names, tokens or credentials in code, logs, fixtures or docs (D2, D10).
- A new AWS resource that `docs/budget.md` does not list, or that costs money (D8), or wider IAM than the job needs.
- An API call to Lichess or Chess.com outside `internal/sources`, in parallel, or in a test.
- A stored schema, a route or a make target changed without the brief saying so.
- A number in the docs that has no METRICS.md row, or an edited old row, decision or resume log entry.

## Also check
- Re-running an ingest or a job adds 0 rows.
- Docs and code agree, and STATUS.md says what was not verified.
- Ryan could explain it in an interview. If a part is cleverer than it needs to be, say so under "Worth knowing".
