# Pending documents: Z3-S3h, branch z3-s03h-departed-players (2026-12-24)
For a later session to fold in; that session gives the decision its number.

## For docs/decisions.md

### D? — 2026-12-24 — A player who has left is counted apart from a broken message
Decision: the tracker's counts gain `gone` (messages with reason no_user). `rejected` keeps undecodable, unknown_version, invalid_message and unknown_player. stream_rejects still stores all five. Each committed batch with any of them writes one log line after the commit: partition, first and last offset, and the number per reason; Warn if a broken one is among them, Info if all are no_user. It has no message, key or user ID.
Alternative: stop storing no_user; change the alarm rule to filter by reason; one log line per message.
Why: deleting your data while games are queued is normal use, and an alarm on rejected messages must not fire for it. A line per batch cannot fill the log in a flood, and a rolled-back batch is read again, so it is logged only once committed.
Tradeoff: if the users table were lost, every message would count as gone and an alarm on rejected would stay quiet; the log line and the count still show it. A process that dies between the commit and the log line loses that line; stream_rejects still has the rows.

## For docs/STATUS.md

### Phase & state
Z3: the tracker counts players who left apart from broken messages [PR].

### Done this session
- internal/stream: state.go (`Counts.Gone`), tracker.go (count it, `rejectSummary`, the log line), stream_test.go (three new tests and the summary table's, counts added to the existing one).
- internal/load/replay.go prints `gone`; cmd/zugzwang/load_test.go requires it to be zero.

### Deviations from brief
- Beyond the listed tests, the redelivery test captures the default logger, to show the second delivery logs nothing. It is therefore not parallel.

### Checks
- `make check`: exit 0; lint pass; Go tests pass with -race (unchanged packages cached); ruff pass; pytest 110 passed, 8 skipped.
- `go test -race -count=5 -run 'Reject|Gone|Deleted' ./internal/stream` with compose Postgres and Kafka: pass.
- Test functions (`git grep --untracked -h '^func Test'`, TestMain left out): 233 here, 229 on origin/main.

### Not verified
- No alarm has been run against this: PR #49 is not on this branch.

### Open issues and questions
- Once #49 is merged, the metrics page (internal/stream/metrics.go) and the tracker's closing line (cmd/zugzwang/stream.go runTracker) should show `gone` too.

## For METRICS.md
none

## For docs/resume_log.md

## 2026-12-24 — z3-s03h-departed-players
**Built:** The session tracker counts queued messages of players who deleted their data apart from broken ones, and logs why messages were not scored.
**How:** Go, structured logging with slog written after the PostgreSQL commit, tests on real Kafka and Postgres.
**Measured:** none
**Unverified:** local and CI only, synthetic games; no alarm run against it.
