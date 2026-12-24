# Pending notes: z4-s02-load-runner (Z4-S2, 2026-12-24)

To be folded into docs/STATUS.md, docs/decisions.md, METRICS.md,
docs/resume_log.md and CLAUDE.md by a later session.

## STATUS

### Done
- docs/load-test.md: targets, miss rules, machine, limits and length, committed
  before any load code or run (59859ca).
- loadtest/both/ (run.sh, compose.yaml, tracker.sh), .github/workflows/load.yml,
  internal/loadcheck + cmd/loadcheck (verdicts and tables).
- `replay -tracker-bin -warmup`, `tracker -warmup`, `serve -pprof-port`
  (127.0.0.1 only, off by default). loadtest/site/site.js takes a warm-up and
  counts good pages; loadtest/site/run.sh behaves as before.
- The open question "replay a real month or stay synthetic, and which targets"
  is resolved by the brief: invented games only, targets in docs/load-test.md.

### Deviations from brief
- Three small program changes the measurement needs, none meant to make
  anything faster: the replayer had no way to run its tracker under other
  limits, the site had no profiler, and the lag histogram had no warm-up.
- The memory limits come from `origin/z3-s03f-live-services`; the file is not on
  this branch.
- The site and the tracker use two databases in one Postgres (the replayer
  refuses a database with users that are not its own).

### Not verified
- The **Run workflow** button: it exists only once load.yml is on main.
- The full-length run on a local machine; only short runs ran here.

### Open
- CLAUDE.md "Commands" lacks `bash loadtest/both/run.sh` (and
  `loadtest/site/run.sh`). README.md mentions neither.
- The live host is a burstable t3.small; a sustained load there is throttled, so
  the targets are untested on AWS.

## Decisions (number them when folding in)

## D? — 2026-12-24 — One load test for the site and the tracker, targets fixed first, on GitHub's runner
Decision: docs/load-test.md fixes 50 profile pages a second (95 of 100 good in under 300 ms) and 500 messages a second (99th percentile lag at most 5 s), both at once, 3 runs of 5 minutes after 1 minute of warm-up, judged by the median, on a standard GitHub runner. Postgres, Kafka, site and tracker share 2 CPUs (`cpuset`) with the live memory limits; k6 and the replayer use the others. Then both rates are multiplied step by step until a target is missed. A missed target does not fail the job. `loadcheck` (Go) takes the verdicts.
Alternative: run on the AWS host; run on the laptop; judge in shell.
Why: the runner costs nothing and starts clean, the laptop is shared with other work, and verdict rules in Go have tests.
Tradeoff: not AWS: another processor and disk, no CPU-credit throttling, a bridge network. A step is shorter than a target run. The limits are copied into compose.yaml by hand, so a change in Terraform does not reach the test by itself.

## D? — 2026-12-24 — The load test's hooks: another program as the tracker, a warm-up, a loopback profiler
Decision: `replay -tracker-bin` starts a given program with the tracker's arguments (loadtest/both/tracker.sh runs it in a limited container); `-warmup` on replay and tracker leaves the first messages out of the lag figures, while events and throughput still count them; `serve -pprof-port` serves Go's profiler on 127.0.0.1 on its own port. The profiles are fetched from containers that share the service's network namespace.
Alternative: put the replayer under the tracker's limits; a second replay for warm-up; pprof routes on the site's own listener.
Why: the generator must be outside the limits; a second replay would start a cold tracker; the public listener must never serve a profiler.
Tradeoff: `tracker.sh` handles the signal itself, because `docker compose run` ends with 130 after SIGTERM and `docker start --attach` can leave before the report is written.

## METRICS.md rows

## docs/resume_log.md entry
