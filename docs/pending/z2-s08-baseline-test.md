# Z2-S8 notes, to fold into the docs

## STATUS.md
- Done: spark/tests/test_estimate.py: `test_deviations_subtracts_player_baseline` checks `deviations()` against a positive and a negative player baseline. No production code changed.
- Deviations from brief: the brief asked for a DataFrame with explicit `baseline` values. `deviations()` takes no such column (it computes the baseline from `in_baseline` games, spark/zugzwang/estimate.py:73), so the test gives each player MIN_BASELINE_GAMES baseline games at +0.10 or -0.10.
- Checks: `GOFLAGS=-p=2 make check` exit 0 (lint pass; Go tests with -race, partly cached; ruff pass; pytest 111 passed, 8 skipped). On a copy of spark/ with `- F.col("baseline")` removed, test_estimate.py: the new test fails, 10 others pass.
- Not verified: nothing.

## decisions.md, METRICS.md, resume_log.md
- None (test only).
