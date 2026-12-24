# Pending documents: Z3-S2f, branch z3-s02f-tracker-outage (2026-12-23)
For a later session to fold in; that session gives the decision its number. Fold in z3-s02a-game-stream.md first: its entry "Exactly-once effect through one Postgres transaction per batch" says a database error ends the process, which this branch changes.

## For docs/decisions.md

### D? — 2026-12-23 — The tracker waits out database and broker outages itself
Decision: `zugzwang tracker` runs a stream.Supervisor. After a temporary error it waits and starts a new Tracker, which resumes at the offsets in Postgres. The wait is 1 s, doubling to 30 s, and starts again at 1 s after an attempt of at least a minute; attempts are not limited and each failure is logged. Temporary means: a Postgres answer of class 08, 53 or 57P; without an answer from Postgres, a failed or broken connection, a deadline, or a Kafka error marked retriable. Everything else ends the command with exit 1, as before.
Alternative: leave every restart to the host's supervisor; retry every error.
Why: it works the same on a laptop and on the host, and keeps the metrics endpoint and the counts through an outage. Retrying every error would hide a real fault, such as expired messages or a wrong password, behind endless retries.
Tradeoff: during a long outage the process looks alive while it scores nothing, so an alarm must watch the consumer lag, not the process. A crash still needs a restart policy (Z3-S3's deploy).

## For docs/STATUS.md

### Phase & state
Z3-S2f, the tracker rides out an outage [x], local only.

### Done this session
- internal/stream/supervise.go: Supervisor (Run, Counts) and temporary, which sorts errors.
- internal/stream/supervise_test.go: 8 tests; the database ones reach Postgres through a TCP proxy that goes down and comes back.
- internal/stream/tracker.go: the comment on Run. cmd/zugzwang/stream.go: runTracker uses the Supervisor.
- Resolved: the open issue "a database error ends the tracker (needs a supervisor, Z3-S3)", and "a broker restart under a running tracker" under Not verified.

### Deviations from brief
- None in the design. One case the brief leaves open: if the tracker is told to stop and its last batch then fails with a temporary error, Run logs a warning and returns nil; a permanent error is still returned.

### Checks
- `make check`: exit 0. Lint pass (holdout-test.sh skipped its jq parts here; CI runs them); Go tests pass with -race; ruff pass; pytest 110 passed, 8 skipped. 192 Go test functions, 184 before.
- An earlier `make -j3 check` failed in internal/web, which this branch does not touch: TestDeadlineStalledDatabase got a 500 after 229 ms while Spark ran beside it on a busy laptop. The package then passed alone and in the serial `make check` above.
- `go test -race -count=5 -run Supervis ./internal/stream`: pass.
- Time added to the internal/stream package: 6.8 s and 10.8 s in two with/without pairs, on a laptop shared with other work.
- The real binary on throwaway Postgres and Kafka containers, 40,000 synthetic messages, in two runs of the command over one database: two Postgres restarts or stops with 57P01, a Kafka restart, both stopped at once, and new attempts while Kafka was down. No outage ended the process, and game_points (20,000 rows), player_state and stream_offsets equal an uninterrupted run's. The first run was told to stop at 31,750 messages, when the trial script's time ran out; the second finished the rest.

### Not verified
- Nothing on AWS. An outage longer than about a minute was not tried.

### Open issues and questions
- cmd/zugzwang/stream.go openStream: the first connection and the migrations happen before the Supervisor, so a tracker started while Postgres is down still exits 1. The deploy's restart policy (Z3-S3) covers it.
- internal/stream/tracker.go startOffsets has no deadline of its own: on a frozen database (connected, never answering) it waits instead of failing, until the database answers or the connection breaks. Read in the code, not tested.
- internal/stream/metrics.go SampleBacklog logs a warning for each sample missed in an outage, up to one a second. Only with -report or -metrics-port.
- The alarm on consumer lag does not exist yet (Z3-S3).

### Suggested next session
Unchanged by this branch.

## For METRICS.md
None: the timings above are test runs on a busy laptop.

## For docs/resume_log.md

## 2026-12-23 — z3-s02f-tracker-outage
**Built:** The game tracker waits out a Postgres or Kafka outage and resumes by itself with every game scored once.
**How:** Go, retry loop with capped exponential backoff, SQLSTATE and Kafka error classification, PostgreSQL transactions holding results and offsets, outage tests through an in-process TCP proxy on real Kafka and Postgres, race detector.
**Measured:** none.
**Unverified:** local and CI only, with synthetic games.
