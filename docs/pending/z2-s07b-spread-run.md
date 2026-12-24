# Pending documents: z2-s07b-spread-run

For a later session to fold into docs/. Written here because several PRs were open at once.

## Decision entries (no D number)

### 2026-12-23 — The spread job runs through run-spark on the discovery month only
Decision: run-spark takes job=spread for the discovery month. check refuses it with days, under ZZ_HOLDOUT=1 and, like every job there, for 2026-11. The job summary shows one row per speed from player_spread.json under a fixed exploratory notice.
Alternative: allow the holdout month too.
Why: the job is exploratory, and nothing about the holdout month needs it.
Tradeoff: one month only, so the result cannot be checked against a second one.

## METRICS.md rows
None: nothing measured.

## resume_log entry
None: no run on real data or AWS.

## STATUS.md sections

### Done this session
- .github/scripts/run-spark.sh: job=spread (check, start_task, spread_results). run-spark.yml: the choice. holdout-test.sh: cases for it. docs/budget.md: a Z2-S7b section.
- Resolved: "The player spread job cannot run on AWS yet" (its memory and runtime on a full month are still unmeasured).

### Deviations from brief
- None.

### Not verified
- No workflow run was started. Ryan decides whether to run the job: write down first which result would change the view of the session coach, then `gh workflow run run-spark.yml -f month=2026-10 -f job=spread` and approve aws-apply. Never while run-month runs.

### Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass; Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped.
- Local `jq` and `shellcheck` are missing: holdout-test.sh skipped its gate and chain parts (the new run cases among them) and shellcheck did not run. CI runs both.

### Suggested next session
Unchanged.
