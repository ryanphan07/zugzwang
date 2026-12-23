# Pending documents: Z4-S1a, branch z4-s01a-replayer (2026-12-22)
For a later session to fold in; that session gives the decisions their numbers. Fold in z3-s02a-game-stream.md first: this branch is built on it. Text in the code that belongs to these decisions cites D4, D10, D28 and D29 only.

A later merge of main the same day (with PRs #30 and #38) conflicted only in README.md. Its checks are in docs/STATUS.md.

## For docs/decisions.md

### D? — 2026-12-22 — The load tool replays synthetic games into a tracker it starts
Decision: `loadgen` writes synthetic players (`load.NNNNNN`, a form no Lichess account can have) and opponents (`opp.NNNNNN`) as parser-schema Parquet in time order. `replay` refuses any dataset with a game that has not exactly one `load.` player, refuses a database holding any other user (it removes its users on each run), sends each game's two rows under the synthetic player's key at the asked rate, and runs `zugzwang tracker` as a child process on a new topic. `make load-smoke` uses its own database, zugzwang_load, and its own salt.
Alternative: replay a parser output of real games; run the tracker inside the replay process; a separately started tracker.
Why: the tracker keeps a row per game for each player, which D10 allows only for a signed-in player. A child process makes the load test one command while its measurements and CPU profile stay the tracker's own.
Tradeoff: every synthetic player is tracked and every opponent is not, so two tracked players never meet. The session and game shapes are chosen to be plausible, not fitted to data. A replay always runs exactly one tracker.

### D? — 2026-12-22 — Lag is measured with the monotonic clock, in a record header
Decision: Producer.Publish (used by the replay only) adds the header `zz-produced-monotonic-ns`, the system's CLOCK_MONOTONIC, and the tracker takes lag from it, else from the record's timestamp. The key and value of game-results do not change. golang.org/x/sys, already an indirect dependency at the same version, becomes a direct one.
Alternative: the record's timestamp (wall clock); a timestamp field in the message value.
Why: WSL2 on Ryan's laptop sets the wall clock back by most of a second about every half minute, which shortens or zeroes the lag of events in flight and shortens the span that events per second is divided by. The monotonic clock is shared by all processes on one kernel and is never set.
Tradeoff: the replayer and the tracker must run on one machine. Records from Send (the live lane) carry no header and are still measured by the wall clock.

### D? — 2026-12-22 — Tracker metrics written by hand, on 127.0.0.1 only
Decision: lag goes into a fixed histogram with 2% logarithmic buckets; consumer lag is the topic's end minus stream_offsets, sampled every second; `tracker -report` writes JSON and `tracker -metrics-port` serves the Prometheus text format and pprof, bound to 127.0.0.1 with no flag to widen it.
Alternative: prometheus/client_golang; keep every lag and sort.
Why: a dozen metrics do not need a dependency, and memory does not grow with the number of events.
Tradeoff: a percentile can read up to 2% high; the text format is this repository's to keep right. Grafana, when it comes, may justify the client library.

## For docs/STATUS.md

### Merge of main, 2026-12-23 (read with the sections below, which describe the branch before it)
- Done: origin/main (d1ca02d) merged into the branch. One conflict, README.md's `make check` line, keeps both sides: main's workflow script tests and this branch's Kafka. Append-only files merged without conflict.
- Done: README.md's "What is built" diagram, which came from main, now draws Kafka, the session tracker and its Postgres writes as built and local only. The game feed into Kafka, nudges and deployment stay planned.
- Checks on the merged tree: `make check` exit 0; lint pass (holdout-test.sh's jq parts skipped here, CI runs them); Go tests pass with -race, 188 test functions (160 on main, `git grep -h '^func Test'`); ruff pass; pytest 99 passed, 2 skipped. `make load-smoke` exit 0; smoke numbers, not results.
- Open: CLAUDE.md "Current phase" still lists Kafka as not yet in scope, which this branch and PR #30 contradict.

### Phase & state
Z4 step 1 has its tool (superseding the phase order for this tool only): replay, measurements, `make load-smoke` [x]; the load test itself and its targets [ ].

### Done this session
- internal/load: gen.go (synthetic games), dataset.go (streamed reading and its refusals), replay.go (pacing, tracker child, drain, report).
- internal/stream: metrics.go (histogram, backlog samples, report, Prometheus text), clock.go (monotonic stamp), Producer.Publish; message.go decodes each message once (its own commit, after the first profile).
- internal/store/load.go: ResetSyntheticUsers.
- cmd/zugzwang: `loadgen`, `replay`; `tracker` gains -metrics-port and -report. Makefile: `load-smoke`. README: how to run it.

### Deviations from brief
- A record header was added to replayed messages (decision above). The brief does not ask for it; the message's key and value are unchanged.
- `replay` also has -out, -topic, -batch and -metrics-port, and starts the tracker itself. It refuses anything but loadgen's output, so a real month cannot be replayed with it as it is.
- `loadgen -games` is the total over all players.
- `make load-smoke` needs Docker: it starts compose Postgres and Kafka and leaves them running, as `make stream-up` does.
- Documents went to this file, as the brief says. CLAUDE.md's Commands need: zugzwang loadgen, zugzwang replay, make load-smoke.

### Checks
- `make check`: exit 0 at both commits; lint pass (holdout-test.sh's jq parts skipped here, CI runs them); Go tests pass with -race, 174 test functions (161 on the base branch, `git grep -h '^func Test'`); ruff pass; pytest 98 passed, 1 skipped.
- `make load-smoke`: exit 0, every event sent was committed. Its numbers are smoke numbers from a busy laptop and are only in the PR body.

### Not verified
- No load test: no targets are set, and nothing was run on a quiet machine or on AWS.
- Nobody has pointed a Prometheus server at /metrics; a test checks the text's shape.

### Open issues and questions
- Planning: docs/plan.md Z4 step 1 says to replay a real month. The tracker would then hold per-player rows for people who never signed in, against D10. Stay synthetic, or a new decision?
- Planning: Ryan sets the targets before the real test. Decide too which machine it runs on: it must be one machine for both ends.
- internal/stream/message.go decode: after the fix encoding/json is still the tracker's largest CPU cost. A faster decoder or a binary message is a dependency or a schema change.
- A rate-0 run's lag is mostly the backlog it builds; only a run below the tracker's capacity says what lag a player would see.
- Ryan's laptop: WSL2 steps the wall clock back (seen with a Go program comparing it with the monotonic clock), so any other timing from wall-clock stamps there is suspect.
- PR #31 (z3-s02b) also edits cmd/zugzwang/main.go and README.md; whichever merges second needs a small conflict fix.

### Suggested next session
Ryan sets Z4's targets; then the load test: rising rates until consumer lag grows.

## For METRICS.md
None: this session's runs are smoke runs on a busy laptop (the brief says no rows and no pending rows).

## For docs/resume_log.md

## 2026-12-22 — z4-s01a-replayer
**Built:** Two commands that generate synthetic players' games and replay them through Kafka into the session tracker at a chosen rate, reporting throughput, end-to-end lag percentiles and consumer lag, with a Prometheus endpoint on the tracker.
**How:** Go, Kafka (franz-go), PostgreSQL, Parquet, a fixed-memory logarithmic histogram, CLOCK_MONOTONIC stamps in record headers, pprof-guided removal of a second JSON decode, a test on real Kafka and Postgres for per-player order and single commit.
**Measured:** none.
**Unverified:** smoke runs only; no load test against targets, nothing on AWS.
