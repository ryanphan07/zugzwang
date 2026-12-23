# Pending documents: z2-s07-player-spread

For a later session to fold into docs/. Written here because several PRs were open at once.

## Decision entries (no D number)

### 2026-12-23 — An exploratory estimate of the spread between players, by split halves
Decision: spark/zugzwang/spread.py estimates how much the change after a losing run differs from player to player. It is defined before any run on real data and after both months' averages were known, so it is exploratory: no p-value, no verdict, never "confirmed", and docs/analysis-plan.md does not change. Each session goes to half A or B by pmod(xxhash64(session_id), 2). Per player, speed (bullet and blitz separately) and half, D is the mean residual of h1_treated games minus the mean residual of in_baseline games. The spread is the weighted covariance of D_A and D_B across players with at least 10 baseline and 5 treated games in each half; the weight is 1 / (V_A + V_B), V from expected_score x (1 - expected_score). Intervals come from the player bootstrap (D30) on four exact-decimal sums (D42). A negative estimate is reported as it is, and its square root is then null. `python -m zugzwang.spread --month YYYY-MM --data <dir or s3a://bucket> [--overwrite] [--holdout]` writes results/month=M/player_spread.json with "exploratory": true; a month rerun deletes that file, like the family's (D73). This expands Z2's scope on purpose (brief Z2-S7). Ryan decides whether it runs on real data.
Alternative: observed variance minus expected noise; a hierarchical model.
Why: subtracting expected noise is only as good as the noise model, and the noise is far larger than the spread. The halves share no games, so the covariance needs no noise model, and it fits in four sums per replicate.
Tradeoff: only players with enough games in both halves count, so it describes active players. Anything stable that differs between players, such as how far their rating lags, also counts as spread. In the simulation the four worlds with no true spread report a small positive residue, so a small positive estimate on real data is not evidence of a spread.

## METRICS.md rows
Replace `PR #n` with this PR's number.

| Simulation, not data: player spread: no tilt | true spread 0.000000; estimate +0.000165; 95% interval -0.000032 to +0.000377; se 0.000106; mean change +0.0150; players 18247 | 2026-12-23 | none (synthetic players) | `ZZ_SIM_REPORT=1` run of spark/tests/test_spread.py -k report in the zugzwang-spark image, local; seed 20261222, 200 replicates, 30000 players, mean 60 sessions, assumed rating change 5.8 for a loss to an equal opponent; assumptions at work, not a measurement of players | de1ff73 (PR #n) |
| Simulation, not data: player spread: no tilt, form sd 50 | true spread 0.000000; estimate +0.000101; 95% interval -0.000080 to +0.000301; se 0.000101; mean change -0.0075; players 18363 | 2026-12-23 | none (synthetic players) | `ZZ_SIM_REPORT=1` run of spark/tests/test_spread.py -k report in the zugzwang-spark image, local; seed 20261222, 200 replicates, 30000 players, mean 60 sessions, assumed rating change 5.8 for a loss to an equal opponent; assumptions at work, not a measurement of players | de1ff73 (PR #n) |
| Simulation, not data: player spread: no tilt, ratings never move | true spread 0.000000; estimate +0.000240; 95% interval +0.000038 to +0.000433; se 0.000098; mean change +0.0080; players 18185 | 2026-12-23 | none (synthetic players) | `ZZ_SIM_REPORT=1` run of spark/tests/test_spread.py -k report in the zugzwang-spark image, local; seed 20261222, 200 replicates, 30000 players, mean 60 sessions, assumed rating change 5.8 for a loss to an equal opponent; assumptions at work, not a measurement of players | de1ff73 (PR #n) |
| Simulation, not data: player spread: everyone drops 0.02 | true spread 0.000000; estimate +0.000223; 95% interval +0.000044 to +0.000431; se 0.000102; mean change -0.0050; players 18315 | 2026-12-23 | none (synthetic players) | `ZZ_SIM_REPORT=1` run of spark/tests/test_spread.py -k report in the zugzwang-spark image, local; seed 20261222, 200 replicates, 30000 players, mean 60 sessions, assumed rating change 5.8 for a loss to an equal opponent; assumptions at work, not a measurement of players | de1ff73 (PR #n) |
| Simulation, not data: player spread: one in twenty drops 0.10 | true spread 0.000475; estimate +0.000591; 95% interval +0.000377 to +0.000812; se 0.000113; mean change +0.0100; players 18269 | 2026-12-23 | none (synthetic players) | `ZZ_SIM_REPORT=1` run of spark/tests/test_spread.py -k report in the zugzwang-spark image, local; seed 20261222, 200 replicates, 30000 players, mean 60 sessions, assumed rating change 5.8 for a loss to an equal opponent; assumptions at work, not a measurement of players | de1ff73 (PR #n) |
| Simulation, not data: player spread: one in five drops 0.15 | true spread 0.003600; estimate +0.003826; 95% interval +0.003545 to +0.004098; se 0.000137; mean change -0.0174; players 18356 | 2026-12-23 | none (synthetic players) | `ZZ_SIM_REPORT=1` run of spark/tests/test_spread.py -k report in the zugzwang-spark image, local; seed 20261222, 200 replicates, 30000 players, mean 60 sessions, assumed rating change 5.8 for a loss to an equal opponent; assumptions at work, not a measurement of players | de1ff73 (PR #n) |

## resume_log entry

## 2026-12-23 — z2-s07-player-spread
**Built:** A Spark job that estimates how much the change after a losing run differs between players, and a simulation that compares its output with a known truth.
**How:** Python, PySpark, split-half covariance, inverse-variance weights, player-level Poisson bootstrap, exact decimal sums, synthetic players, pytest in Docker.
**Measured:** METRICS.md rows dated 2026-12-23 named "Simulation, not data: player spread: ...".
**Unverified:** The job has not run on real data or on AWS. The simulation's inputs are assumptions, not fitted to the data.

## CLAUDE.md

Commands, after the test_no_tilt_bias.py line:
`docker run --rm -e ZZ_SIM_REPORT=1 -v "$PWD":/repo:ro -w /repo/spark zugzwang-spark python -m pytest -q -s tests/test_spread.py -k report   # the full simulation of the spread between players; add e.g. -k "report and none" for one world (none, form, fixed, all, few, fifth)`

## STATUS.md sections

### Phase & state
Add to Z2: S7 [x] (exploratory spread between players; not run on real data).

### Done this session
- spark/zugzwang/spread.py: halves(), spread(), run() and main(). task.py: `--job spread`. month.py: a rerun deletes player_spread.json.
- spark/tests/no_tilt_sim.py: World.tilter_share and World.true_spread. spark/tests/test_spread.py: new. spark/tests/test_task.py: one test.

### Deviations from brief
- None in the design or the definitions.
- Additions: a speed with fewer than two eligible players gets null values, and the file always lists both speeds.

### Checks
- `make check`: exit 0; ruff pass; pytest 110 passed, 8 skipped (13m52s, other work running on the laptop); Go tests pass; holdout-test.sh skipped its gate and chain parts (no jq here).
- `make spark-task-check`: exit 0, 12 passed.
- The new tests in test_spread.py took 74.88 s in that `make check` (sum of pytest --durations=0).
- Full simulation report: six worlds, each 1 passed; three at a time, 436 to 948 s per world on the busy laptop.
- By hand: for seed 20261222 the first 50 rows of `season` in each of PR #34's seven worlds, and a hash of 200 players' full seasons, are the same before and after the change.

### Not verified
- Nothing ran on real data or on AWS.

### Open issues and questions
- The job cannot run on AWS yet: .github/scripts/run-spark.sh and run-spark.yml accept only month and family. Its memory and runtime on a full month are unmeasured.
- Ryan: run it on real data? If yes, decide first how to read the result. In this simulation (30000 players) a spread whose interval reaches below about 0.00043 is not separable from the residue.
- The residue also appears when ratings never move, so rating lag alone does not explain it. A likely cause, not tested, is short histories: the bias from a small baseline depends on how many games a player has, which both halves share.
- All six worlds use the same random draws, so their residues are not independent measurements. The synthetic players all have the same strength, play one speed and never draw. A real month could have a larger residue, for example from ratings that lag by different amounts.

### Suggested next session
Unchanged.
