# Pending documents: Z3-S3d, branch z3-s03d-tracker-alarms (2026-12-24)
For a later session to fold in; that session gives the decisions their numbers. Fold in after z4-s01a-replayer.md and z3-s02f-tracker-outage.md, which this builds on.

## For docs/decisions.md

### D? — 2026-12-24 — Staleness of the consumer lag is its own metric; the series only for a report
Decision: the tracker keeps the latest and largest consumer lag in fixed fields and exports `zugzwang_tracker_consumer_lag_age_seconds`, the seconds since the last successful sample (or since the start), by the monotonic clock. The one-second series is kept only after `Metrics.KeepSeries()`, which `tracker -report` calls.
Alternative: hide the lag while sampling fails; keep a bounded ring of samples.
Why: a hidden lag looks like a tracker that never started. Only the report reads the series, and it was growing by one entry a second on a host with 2 GB.
Tradeoff: during an outage the lag gauge still shows the old value, so it must be read with the age. A tracker run with -report still grows.

### D? — 2026-12-24 — Tracker alarms are Prometheus rules in the repo, unit-tested in CI
Decision: monitoring/ holds the scrape config (tracker on 127.0.0.1:9101 every 15 s), four alarms (TrackerDown, TrackerLagUnknown, TrackerStuck, TrackerRejects) and their promtool tests; monitoring/check.sh runs them in the Prometheus image pinned by digest, and CI runs the script.
Alternative: write the alarms on the host when it exists; Grafana alerts.
Why: an alarm is known to fire, and to stay quiet, before there is a host.
Tradeoff: the thresholds are untried on real traffic, and nothing sends the alarms anywhere yet. Updating Prometheus means changing the digest by hand.

## For docs/STATUS.md

### Phase & state
Z3-S3d, honest tracker metrics and tested alarms [x]; no Prometheus server runs [ ].

### Done this session
- internal/stream/metrics.go: KeepSeries, the lag age gauge, fixed latest and maximum; the metrics page no longer copies the series. 3 new tests in metrics_test.go.
- cmd/zugzwang/stream.go: KeepSeries only with -report.
- monitoring/ (new): prometheus.yml, rules.yml, rules_test.yml, check.sh. ci.yml: a `monitoring` job; shellcheck covers check.sh.
- Resolved: "the alarm on consumer lag does not exist yet" (z3-s02f).

### Deviations from brief
- None. `make check` ran with `GOFLAGS=-p=2` because the laptop is shared; no test or deadline changed.

### Checks
- `make check`: exit 0; lint pass; Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped. 232 Go test functions, 229 on origin/main.
- Both faults were reproduced on the old code first: 100,000 samples kept 100,000 entries; with the database closed the page showed lag 0 and nothing about its age.
- `bash monitoring/check.sh`: exit 0. With the age threshold changed from 60 to 600 it exited 1 on the frozen-lag test.
- `make load-smoke`: exit 0; its report had lag samples.
- Review fix: the restart test checked at 91m and later, after its series ended at 81m, so it could not fail. It now checks from 30m45s to 80m. With `TrackerRejects` changed to `changes(...)` it passed before and exits 1 now.

### Not verified
- No Prometheus server has scraped a tracker or evaluated these rules live.

### Open issues and questions
- monitoring/rules.yml TrackerRejects: increase() does not count a series' first sample, so a message rejected before Prometheus's first ever scrape of the tracker raises no alarm (from how increase() works; not tested).
- internal/stream/tracker.go does not log a rejection; the reason is only in the stream_rejects table.
- internal/stream/metrics.go backlog: a sample has no deadline. On a frozen database the age rises and the alarm fires, but no "sample missed" line is logged (read, not tested).
- The host's deploy (Z3-S3) must start the tracker with -metrics-port 9101, or TrackerDown fires.

## For METRICS.md
None: nothing measured.

## For docs/resume_log.md

## 2026-12-24 — z3-s03d-tracker-alarms
**Built:** The tracker's metrics use fixed memory without a report and say how old the consumer lag is; four tracker alarms are unit-tested in CI.
**How:** Go, Prometheus text format and alerting rules, promtool rule tests in a digest-pinned Docker image, GitHub Actions.
**Measured:** none.
**Unverified:** no Prometheus server has run; alarms are not sent anywhere.
