# Pending notes: z4-s02b-load-limit (Z4-S2b, 2026-12-24)

To be folded into docs/STATUS.md, docs/decisions.md, METRICS.md and
docs/resume_log.md by a later session. Stacked on PR #62, whose own notes
(z4-s02-load-runner.md) hold the first run's rows.

## STATUS

### Done
- loadtest/both/run.sh: every run takes the CPU profiles and `docker stats`; the
  summary shows them and the statements for the first target run and for the last
  step that ran; up to 10 statements a database (was 8).
- internal/loadcheck: the summary says when a miss was the load generator's.
- docs/load-test.md: when and why the list of factors was made longer.
- The `load` run below found a rate that is missed.

### Checks
- `GOFLAGS=-p=2 make check`: exit 0 (lint, Go tests with -race, ruff, pytest 110
  passed, 8 skipped). 268 `func Test` lines, TestMain left out.
- ShellCheck (Docker image) on loadtest/both/*.sh: pass.
- `load` run 51727944310 on 3d736e6: success.

### Deviations from brief
- The stash the brief describes was not there (the two stashes present belong to
  other work and were left alone). Built from the brief.
- #62 had already made the list 2, 4, 8, 12, 16, 20, 24, 32, 48, 64. Kept: it has
  the brief's 24 to 64, adds 20 and leaves out 3 and 6.
- "The last step that ran" is not known until it has ended, so every step is now
  profiled, not only the last. Steps of earlier runs had no profiler running.
- The brief's "ten slowest statements": the script lists statements by total
  time, per database. The limit went from 8 to 10 a database.

### Not verified
- No run on AWS or on a local machine. One run has this code, and a step is 60 s:
  the last rate that holds can differ between runners.
- The generator-limit sentence has run only in Go tests, not on a real miss of
  the generator's.

### Open
- The open questions of z4-s02-load-runner.md stand.

## Decisions (number them when folding in)

## D? — 2026-12-24 — A miss is the load generator's only when everything missed is its own
Decision: the summary calls a step's miss the generator's, and no limit of the site, when each thing missed is one of: k6 dropped requests while at least 95% of the pages it sent were good; or the replayer sent less than 99% of its rate, or ran out of games, with lag p99 within 5 s. The miss rules and verdicts do not change.
Alternative: call the site idle below some CPU figure.
Why: a site waiting on Postgres can leave the CPUs quiet and still be what is slow; a new CPU threshold would have been chosen after a run had been seen.
Tradeoff: a slow Kafka can hold the replayer back and be put down to the generator; the CPU figures are beside it.

## METRICS.md rows

Every row below is from `load` run 51727944310, job summary:
https://github.com/ryanphan07/zugzwang/actions/runs/51727944310 — GitHub runner,
2 shared CPUs, live memory limits, invented data. Not AWS. Processor: INTEL(R)
XEON(R) PLATINUM 8573C.

| metric | value | date | how measured | commit |
|---|---|---|---|---|
| Load test at 50 pages/s with 500 messages/s: pages good in under 300 ms, median; worst of 3 runs | 100.00%; 100.00% | 2026-12-25 | https://github.com/ryanphan07/zugzwang/actions/runs/51727944310, GitHub runner, 2 shared CPUs, live memory limits, invented data | 3d736e6 (PR #64) |
| Load test at target: message lag p99, median; worst of 3 runs | 0.017 s; 0.017 s | 2026-12-25 | https://github.com/ryanphan07/zugzwang/actions/runs/51727944310, GitHub runner, 2 shared CPUs, live memory limits, invented data | 3d736e6 (PR #64) |
| Load test at target: page time p95, median; worst of 3 runs | 1.4 ms; 1.5 ms | 2026-12-25 | https://github.com/ryanphan07/zugzwang/actions/runs/51727944310, GitHub runner, 2 shared CPUs, live memory limits, invented data | 3d736e6 (PR #64) |
| Load test at target: message rate sent, of 500/s, median; worst of 3 runs | 99.99%; 99.99% | 2026-12-25 | https://github.com/ryanphan07/zugzwang/actions/runs/51727944310, GitHub runner, 2 shared CPUs, live memory limits, invented data | 3d736e6 (PR #64) |
| Load test: last rate that held, ×24 (1200 pages/s and 12000 messages/s): good pages; page p95; message lag p99 | 95.46%; 289.2 ms; 0.727 s | 2026-12-25 | https://github.com/ryanphan07/zugzwang/actions/runs/51727944310, GitHub runner, 2 shared CPUs, live memory limits, invented data | 3d736e6 (PR #64) |
| Load test: first rate missed, ×32 (1600 pages/s and 16000 messages/s), rule broken: fewer than 95% of asked pages good in under 300 ms: good pages; page p95; message lag p99 | 2.46%; 864.0 ms; 2.481 s | 2026-12-25 | https://github.com/ryanphan07/zugzwang/actions/runs/51727944310, GitHub runner, 2 shared CPUs, live memory limits, invented data | 3d736e6 (PR #64) |

## What gave way first

- Pages, at ×32: 2.46% good; messages held (lag p99 2.481 s). CPUs busy: system under test's 99.2%, load generators' 57.2%.
- CPU in the snapshot: site 75.58%, Postgres 75.56%, tracker 37.40%, Kafka 14.49%.
- Site profile, cumulative: `web.(*site).render` 43.40%, `html/template.(*Template).ExecuteTemplate` 36.31%; flat: `Syscall6` 17.29%.
- Tracker profile, cumulative: `encoding/json.Unmarshal` 42.96%.
- Statements, total ms: the tracker's `copy "game_points"` 54873.5 and `SELECT DISTINCT ... FROM game_points` 42307.8; the page's largest, `SELECT ... FROM profiles`, 4871.2 (mean 0.057).

## docs/resume_log.md entry

## 2026-12-24 — z4-s02b-load-limit
**Built:** the combined load test now finds a rate that is missed and records CPU use, CPU profiles and Postgres statement times at that step.
**How:** Go, k6, Kafka, PostgreSQL (`pg_stat_statements`), Docker Compose (`cpuset`, memory limits), pprof, GitHub Actions.
**Measured:** METRICS.md rows of 2026-12-25 whose metric starts with "Load test".
**Unverified:** no run on AWS; one run of this code.
