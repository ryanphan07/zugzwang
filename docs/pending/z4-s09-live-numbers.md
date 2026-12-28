# Pending: z4-s09-live-numbers (2026-12-28)

## Decision entry (needs a number)
## D? — 2026-12-28 — Live numbers are read by one read-only command sent to the host
Decision:
- `make live-numbers PROFILE=<p>` (scripts/live-numbers.sh) sends one shell script to the instance tagged zz-live with `aws ssm send-command` (AWS-RunShellScript) and formats the answer on the laptop.
- Counters are counted as `sum(sum_over_time(clamp_min(X - X offset 5m, 0)[<n>d:5m]))` and labelled "at least". Speeds are "x of y within z seconds" from histogram bounds.
- A series without data prints "no data: <metric>" instead of a row. "alarms that fired: none recorded" is printed when `up` has samples and `ALERTS` has no firing series.
- The postgres counts come from one REPEATABLE READ, READ ONLY transaction and are all there is at the time of the run.
Alternative: a port forward and hand-written queries (needs the Session Manager plugin); `increase()` and `histogram_quantile()` (they estimate).
Why: METRICS.md takes no estimates, and Run Command needs only the AWS CLI on the laptop.
Tradeoff: never run against the host. Growth around a restart and a new series' first count are lost, so a single 5xx can show as 0. Prometheus keeps 7 days (D125), so traffic rows cover at most that.

## For docs/runbook.md (new section)
## Read the live numbers
`make live-numbers PROFILE=$AWS_PROFILE` prints METRICS.md rows and saves them to data/live-numbers/<date>.md (git-ignored). `scripts/live-numbers.sh <profile> <days>` asks for another period than 30 days; Prometheus keeps only 7. If the command fails, use the port forward under "Look at it" (9090).

## For CLAUDE.md (Commands)
make live-numbers PROFILE=<name>   # Ryan's terminal only, never a session's: METRICS.md rows from the live host into data/live-numbers/

## For docs/resume_log.md
No entry: tooling, and nothing has been measured with it.

## For docs/STATUS.md
- Done: scripts/live-numbers.sh and internal/livescripts/numbers_test.go (new); Makefile target `live-numbers`.
- Deviations: built on #78's branch and CI not watched (launch prompt). Status documents are written here (brief).
- Checks: `GOFLAGS=-p=2 make check` exit 0; pytest 111 passed, 8 skipped; 342 `func Test` lines, TestMain left out. shellcheck is not installed, so it did not run. The 14 PromQL queries each returned success on an empty Prometheus (syntax only); four counting and period expressions were checked on invented series with `promtool test rules` (not committed); the SQL ran on an empty migrated database.
- Not verified: the script against AWS or GitHub; Run Command on this host; psql in the live container; that uptime.yml exists.
- Open: Prometheus keeps 7 days (infra/main/live_monitoring.tf:68), shorter than the time the site will have been live.
