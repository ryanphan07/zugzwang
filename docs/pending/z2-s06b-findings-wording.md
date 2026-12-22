# Pending documents: Z2-S6b, branch z2-s06b-findings-wording (2026-12-22)
For a later session to fold in; that session gives the decision its number. This branch is built on z2-s06-holdout-results (PR #29).

## For docs/decisions.md

### D? — 2026-12-22 — The findings page names the method's bias, measured on synthetic players
Decision: docs/findings.md says what was measured ("not confirmed", both drops under the floor) and does not use the plan's prepared headline, "most tilt is variance". It states the method's bias from a simulation: spark/tests/no_tilt_sim.py makes players of fixed strength and runs them through sessions.build and estimate.estimate unchanged. The page may state the simulation's numbers, copied from the output below and labelled as assumptions (extends D82, which allows METRICS.md rows only). They get no METRICS.md row, because they measure no player. No definition, threshold, test or verdict changes, and no result is corrected for the bias. A section "Exploratory, never confirmed" is in its own commit; docs/analysis-plan.md says only confirmed results go on the public page, so it stays only if Ryan keeps it.
Alternative: keep the headline; argue the bias with arithmetic only; correct the estimates by the simulated bias; put the simulation in spark/zugzwang.
Why: failing to reach the floor is not evidence of no effect when players without tilt score +0.0123 on H1 and a true drop of 0.01 reads as +0.0026. Correcting by a simulated number would replace a measured result with an assumption. Code under spark/zugzwang would change the zz-spark image.
Tradeoff: the size of the bias depends on assumed values (5.8 rating points for an even loss, sessions and games per player, form swings, one speed, no draws, stopping at random). The simulation shows the bias exists and can have either sign; it does not say how large it is in the real months. The suite takes about a minute longer.

## The simulation's output
Synthetic players, no real data: every number is an assumption at work, not a measurement. Values are score per game.

    docker run --rm -e ZZ_SIM_REPORT=1 -v "$PWD":/repo:ro -w /repo/spark zugzwang-spark \
        python -m pytest -q -s tests/test_no_tilt_bias.py -k report

```
simulation, not data: players=20000 replicates=200 seed=20261222
rating change for a loss to an equal opponent=5.8
no tilt | h1 | +0.0123 | se 0.0011 | games 227988 | players 16613
no tilt | h2 | +0.0101 | se 0.0013 | games 188725 | players 16691
no tilt | pp:h1 | +0.0427 | se 0.0014 | games 227988 | players 16613
no tilt | pp:h2 | +0.0174 | se 0.0019 | games 188725 | players 16691
no tilt, ratings never move | h1 | +0.0066 | se 0.0012 | games 230034 | players 16576
no tilt, ratings never move | h2 | +0.0069 | se 0.0013 | games 188795 | players 16677
no tilt, ratings never move | pp:h1 | +0.0380 | se 0.0016 | games 230034 | players 16576
no tilt, ratings never move | pp:h2 | +0.0153 | se 0.0019 | games 188795 | players 16677
true drop of 0.01 | h1 | +0.0026 | se 0.0011 | games 229540 | players 16612
true drop of 0.01 | h2 | -0.0000 | se 0.0012 | games 188724 | players 16688
true drop of 0.01 | pp:h1 | +0.0334 | se 0.0014 | games 229540 | players 16612
true drop of 0.01 | pp:h2 | +0.0072 | se 0.0018 | games 188724 | players 16688
no tilt, form sd 25 | h1 | +0.0068 | se 0.0012 | games 228825 | players 16617
no tilt, form sd 25 | h2 | +0.0066 | se 0.0013 | games 188698 | players 16689
no tilt, form sd 25 | pp:h1 | +0.0368 | se 0.0015 | games 228825 | players 16617
no tilt, form sd 25 | pp:h2 | +0.0128 | se 0.0018 | games 188698 | players 16689
no tilt, form sd 50 | h1 | -0.0099 | se 0.0012 | games 232002 | players 16624
no tilt, form sd 50 | h2 | -0.0036 | se 0.0013 | games 188757 | players 16678
no tilt, form sd 50 | pp:h1 | +0.0205 | se 0.0016 | games 232002 | players 16624
no tilt, form sd 50 | pp:h2 | +0.0030 | se 0.0019 | games 188757 | players 16678
no tilt, long season | h1 | +0.0088 | se 0.0011 | games 240518 | players 1980
no tilt, long season | h2 | +0.0042 | se 0.0012 | games 198644 | players 1982
no tilt, long season | pp:h1 | +0.0156 | se 0.0021 | games 240518 | players 1980
no tilt, long season | pp:h2 | +0.0062 | se 0.0025 | games 198644 | players 1982
no tilt, long season, ratings never move | h1 | +0.0002 | se 0.0011 | games 242649 | players 1978
no tilt, long season, ratings never move | h2 | -0.0002 | se 0.0011 | games 199043 | players 1979
no tilt, long season, ratings never move | pp:h1 | +0.0086 | se 0.0021 | games 242649 | players 1978
no tilt, long season, ratings never move | pp:h2 | +0.0056 | se 0.0024 | games 199043 | players 1979
```

What it says about the 2026-12-22 review:
- Its direction is right: without tilt, the method reports a gain after losses, larger than the floor.
- Its cause is only part of it. With ratings that never move, H1 still reports +0.0066. That part comes from short histories (streak-selection bias: in a limited run of games, the games after a non-loss are a slightly unlucky set) and is gone with ten times the games per player (+0.0002), where rating lag alone leaves +0.0088.
- Its 0.017 is the arithmetic for two losses, not what the estimator reports: that is +0.0123 here, both causes together.
- Bad days do push the other way: form swings of 50 rating points per session give -0.0099 on H1 with no tilt; 25 points are not enough to turn the sign.

## For docs/STATUS.md

### Phase & state
Z2 is done and its findings are reworded: nothing is confirmed, and the page no longer says that tilt is absent.

### Done this session
- METRICS.md: 22 rows "Exploratory, never confirmed:", copied by script from the log of run 50972554035.
- spark/tests/no_tilt_sim.py, spark/tests/test_no_tilt_bias.py: the simulation, a small version in the suite and the full report behind ZZ_SIM_REPORT=1.
- docs/findings.md: headline, counts per test, loss types, the method's bias, limits; the exploratory section in its own commit.

### Deviations from brief
- The simulation has four cases the brief does not list: ratings that never move, a second size of form swings, and two long seasons. They separate the two causes of the bias.
- The suite's first version (1,500 players) did not reject zero: +0.0063, 95% CI [-0.0010, 0.0136]. After the full report it was resized to 4,000 players. The seed and the assertion did not change.
- The page says why the plan's prepared headline is not used; the brief did not ask for that sentence.
- The report uses 200 bootstrap replicates, not the 1000 of the real runs.

### Checks
- `make check`: exit 0; ruff pass; pytest 99 passed, 2 skipped (6m45s); Go tests pass; holdout-test.sh skips its jq parts on this laptop, CI runs them.
- The full simulation report: 1 passed (9m43s).
- Scripts: every result row of docs/findings.md (value, interval, games, players) equals its METRICS.md row; simulation values are in the output above.

### Not verified
- Ryan reads docs/findings.md and decides on the exploratory section.

### Open issues and questions
- Planning: rating lag should also reach the live side. internal/tilt/profile.go:38 shows a player's mean residual per streak and gap band, with no baseline, so a player without tilt would tend to look better after losses. This was read in the code, not simulated. The nudge threshold and the cohort curves use the same residuals. Decide before Z3-S3.
- Planning: docs/analysis-plan.md ("If H1 and H2 fail") still has the old headline. It is protected and unchanged; changing it needs a decision.
- The number of evaluated games after a plain loss is not recorded (D75), so the page gives sampled plain losses only.
- Resolved here: the open question of S6 about the headline "most tilt is variance". The session-coach question stays open.

### Suggested next session
Planning decides how the live tool handles the bias; then Z3-S3.

## For METRICS.md
None beyond the 22 rows on this branch.

## For docs/resume_log.md

## 2026-12-22 — z2-s06b-findings-wording
**Built:** A simulation that runs synthetic players of known strength through the real session and estimator code and shows the tilt estimator is biased; the findings page now states the results with that limit.
**How:** Python, PySpark, Elo-style rating model, shared random draws across scenarios, player-level Poisson bootstrap, pytest in Docker.
**Measured:** the 22 rows dated 2026-12-22 named "Exploratory, never confirmed: Holdout 2026-11: confirmation, secondary ...".
**Unverified:** Ryan has not reviewed docs/findings.md. The simulation's inputs are assumptions, not fitted to the data.

## For CLAUDE.md
- Commands, after `make spark-check`: the simulation command above.
- Session rules, Numbers and decisions: docs/findings.md may also state the simulation's numbers from this file, labelled as assumptions.
