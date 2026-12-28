# Pending notes: z4-s08-uptime (Z4-S8)

## Decision (docs/decisions.md)
## D? — 2026-12-27 — 30 days of measurements on the live host, and an hourly check from GitHub
Decision: Prometheus keeps 30 days instead of 7 (supersedes that number in D125); the 850 MB limit stays. `.github/workflows/uptime.yml` runs `scripts/live-uptime.sh` against the CloudFront address at minute 17 of each hour: `/healthz` says `ok` and `/` answers 200 with "Zugzwang", at most two tries, nothing else requested.
Alternative: a larger size limit; CloudWatch synthetics or an outside monitoring service; running scripts/live-check.sh, which opens /auth/login and would count a sign-in started.
Why: the numbers planned for two weeks live would be deleted after 7 days, and nothing outside the host looked at the site between deploys. A public repository's standard runners are free.
Tradeoff: if 30 days do not fit in 850 MB, the oldest go first. GitHub starts scheduled runs late, sometimes skips one and turns schedules off after 60 days without repository activity, so this is not a continuous measurement and gives no uptime percentage.

## Status (docs/STATUS.md)
- Done: infra/main/live_monitoring.tf and its test (30d); scripts/live-uptime.sh, .github/workflows/uptime.yml, internal/livescripts/uptime_test.go; docs/runbook.md (go-live ran on 2026-12-27, the `uptime` alarm row, disabling it when the site is off).
- Deviation from brief: the workflow has a checkout step before the one step that runs the script, which the script needs.
- Deviation from brief: CI not watched (launch prompt).
- Not verified: the apply that restarts Prometheus; the first `uptime` run on GitHub; that a red run's mail reaches Ryan (depends on their GitHub notification settings); whether 30 days fit in 850 MB.
- No resume log entry: nothing here runs on GitHub or the host until the merge.
