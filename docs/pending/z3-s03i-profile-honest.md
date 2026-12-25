# Pending documents: z3-s03i-profile-honest

For a later session to fold into docs/. Written here because several PRs were open at once.

## Decision entry (no D number)

## D? — 2026-12-24 — The profile says how far its losing-run number can be off
Decision: the losing-run number is computed as before. One paragraph under the streak table, for each speed with games, gives the simulation's result for three or more losses (constants in internal/tilt/profile.go). The sentence promising cohort curves is gone; the code that would use curves stays. Population curves on profiles are dropped (Ryan, 2026-12-24).
Alternative: change how the number is computed (measures B and C of TestProfileBiasReport), or hide the table.
Why: no measure in the simulation was unbiased in every world (docs/pending/z3-s02h-profile-bias.md), and a reader should know the size of the error.
Tradeoff: the values come from invented players, one speed (blitz) and assumed constants, and are shown under bullet too. The test compares them with recorded METRICS rows, not with a fresh run, because the two worlds took 35.44 s under -race (limit set by the brief: 20 s).

## resume_log entry

## 2026-12-24 — z3-s03i-profile-honest
**Built:** The profile page says under each losing-run table that the number can hide a real drop, and by how much in the simulation.
**How:** Go templates; constants checked by a test against the recorded simulation rows.
**Measured:** none
**Unverified:** The page has not been looked at on a phone or a 380 px browser window.

## STATUS.md sections

### Done this session
- internal/tilt/profile.go: `SimDrop`, `SimShownDrop`, `SimShownNoDrop`.
- internal/web/profile.go, templates/profile.html: the paragraph; the cohort-curve sentence and `PersonalOnly` removed.
- internal/tilt/bias_test.go, internal/web/profile_test.go, internal/web/web_test.go: tests.

### Deviations from brief
- The paragraph is left out for a speed with no games, so an import without games shows none.
- The values are compared with METRICS rows (docs/pending/*.md and METRICS.md), not with a fresh run. Folding must keep the two rows' names.
- `PersonalOnly`, used only by the removed sentence, is deleted. Shrinking and cohort_curves are unchanged.

### Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass (holdout-test.sh skipped its gate and chain tests, no jq here); Go tests pass with -race; ruff pass; pytest 110 passed, 8 skipped. 259 `func Test` lines, 257 on origin/main (TestMain left out).
- A temporary test, not committed: `go test -race` over the no-tilt and drop-after-any-loss worlds, 4000 players each, took 35.44 s on Ryan's laptop.

### Not verified
- No browser check at 380 px: the test only shows that the paragraph is outside the table's scrolling box, and no CSS stops it wrapping.

### Open issues and questions
- The "Based on" column now reads "personal only" in every row, since population curves are dropped. Remove it?
- "Population curves dropped" also touches the open questions about cohort_curves (D80); another session changes docs/plan.md and README.md.

### Suggested next session
Unchanged.
