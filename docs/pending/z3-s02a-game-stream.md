# Pending documents: Z3-S2a, branch z3-s02a-game-stream (2026-12-22)
For a later session to fold in; that session gives the decisions their numbers. Text in the code that belongs to these decisions cites D4, D10, D28, D29, D34 and D78 only.

## For docs/decisions.md

### D? — 2026-12-22 — github.com/twmb/franz-go v1.20.7 as the Kafka client, with kadm v1.17.2
Decision: franz-go for the producer and the consumer group, and its kadm module to create and check the topic. v1.20.7 and v1.17.2 are the newest releases whose go.mod builds on Go 1.24 (v1.21 needs 1.25, v1.22 needs 1.26). github.com/pierrec/lz4/v4 is held at v4.1.35, because the v4.1.25 that franz-go asks for is retracted by its author for losing data on a read.
Alternative: segmentio/kafka-go; IBM/sarama; confluent-kafka-go.
Why: it is pure Go (confluent's client wraps a C library and needs cgo), its producer is idempotent by default, and three of its options are what this design needs: AdjustFetchOffsetsFn (start from Postgres's offsets), NoResetOffset (a missing offset is an error, not a jump) and BlockRebalanceOnPoll (a partition never changes hands while its records are being handed out).
Tradeoff: it moves golang.org/x/sync, x/sys and x/text, which the parser and engine images also build with. The Go 1.25 bump (Open issues) would unlock newer releases.

### D? — 2026-12-22 — The game-results topic and its message
Decision: one topic, game-results, 6 partitions, 1 replica (D4), created by the program. Key `<site>:<user_id>`; value `{"v":1,"user_id","site","row"}` with one features.Row. A game is two messages under one key, the player's row and the opponent's, sent together. Topic retention is 7 days in 1-day segments. A topic with another partition count is refused.
Alternative: one message with both rows; only the player's row; a schema registry with Avro or Protobuf.
Why: the estimated end of a game needs both players' clocks (D29), so the player's row alone would give other gaps and sessions than the research job. Two messages keep the value one row, as the games table does. JSON with a version number is enough for one producer and one consumer in one repository.
Tradeoff: the tracker has to pair the rows, so a first row waits in the player's state. The key holds the Lichess ID, and messages of a player who deletes their data stay in Kafka until they expire (up to about 8 days).

### D? — 2026-12-22 — Exactly-once effect through one Postgres transaction per batch
Decision: internal/store.ApplyStream locks the partition's stream_offsets row, and the batch's game_points, player_state, stream_rejects and next offset commit together. The tracker starts from stream_offsets and commits nothing to Kafka. The locked offset is also the fence: a tracker the group has cut off, but that still runs, finds that the offset has moved, drops its cached players and skips what is applied. A stored offset the topic no longer has stops the tracker with an error.
Alternative: Kafka transactions; at-least-once with idempotent upserts; the group's committed offsets.
Why: the results are in Postgres, which a Kafka transaction does not cover. An upsert alone would repeat the point but could still apply a game twice to the streak in player_state. With the offset in the same transaction, "applied" and "will be read again" cannot disagree.
Tradeoff: one transaction per batch and partition bounds throughput (Z4 measures it). Kafka's own lag tools see no committed offset; lag is the topic's end minus stream_offsets. A database error ends the process, and something has to restart it (Z3-S3's deploy).

### D? — 2026-12-22 — Tracker rules for repeats, late games and rows that never pair
Decision:
- The player's own side of a game gets one game_points row, keyed like games. A loss the plan excludes (D28) gets a row with in_analysis = false and null streak_before and session_no, and does not touch the session. session_no counts a player's sessions from 1.
- A game that already has a row is a duplicate. A game that starts before the player's last recorded game is late. Neither writes anything. Both are counted once per game, on the player's own row.
- A first row waits until its partner comes. It is given up when a later game is scored, or when more than 16 wait.
- The player's key is computed from the salt and the account name, as in the import; Chess.com only for the owner (D78). A message for anyone else, or for a user who has no users row, goes to stream_rejects with a fixed reason and no payload.
- A user who deletes their data and signs in again starts from an empty state: the cached state carries users.created_at.
Alternative: rescore the player's later games when a late one arrives; keep late games in a table.
Why: a live message must not change what a player was already told, and the import still computes the profile from the whole history.
Tradeoff: after a late game, game_points differs from what tilt.Build gives over the full history. Two games with the same start second are scored in arrival order.

## For docs/STATUS.md

### Phase & state
Z3-S2 is split. S2a (this session): stream and session tracker [x], local only. Still open in S2: the live source (Lichess event stream), nudges or a session coach (Ryan has not chosen), the Chess.com delay test.

### Done this session
- compose.yaml, .github/workflows/ci.yml, Makefile: one Kafka broker (apache/kafka 4.3.2, KRaft, 127.0.0.1:5441); `make check` and CI start it like Postgres; `make stream-up`, `make tracker`.
- internal/stream: message.go (topic, message, reject reasons), producer.go (Producer, PlayerRows), tracker.go (group member, one goroutine per partition, apply), state.go (one player's rules), streamtest (a topic per test, synthetic games).
- internal/store: migrations/0002_stream.sql (stream_offsets, player_state, game_points, stream_rejects), stream.go (ApplyStream, StreamOffsets, HasUser).
- internal/tilt: Session is stored as JSON; NewGame scores one game from its two rows. Build uses the same code.
- cmd/zugzwang: `tracker`, `replay-games`. internal/config and .env.example: ZZ_KAFKA_BROKERS. README: how to run it.

### Deviations from brief
- A game is two messages, because the message holds one row and the estimated end needs both (D29). The message shape is the brief's.
- game_points.streak_before and session_no are nullable, for excluded losses. The brief does not define in_analysis; it is "not excluded by D28". Overlaps and the speeds the plan does not evaluate stay true: speed_class tells the speeds apart, and overlaps are not stored.
- The crash test runs the test binary itself as the command (TestMain calls main), so that the killed process has the race detector.
- `replay-games` has -site and -topic, and `tracker` has -group, -topic, -batch and -session-timeout. The tests need them. `replay-games` refuses a user who has not signed in (D10).
- Documents went to this file, as the brief says. CLAUDE.md's Commands need: make stream-up, make tracker, zugzwang tracker, zugzwang replay-games.

### Checks
- `make -j2 check`: exit 0 in 7m02s; lint pass (holdout-test.sh's jq parts skipped here, CI runs them); Go tests pass with -race, 157 test functions (143 on main); ruff pass; pytest 98 passed, 1 skipped.
- Crash test at 6265906 (`go test -race -count=1 -v -run TestTrackerSurvives ./cmd/zugzwang`, ZZ_CRASH_SEED=215339): 10 seeds, 36 SIGKILLs, all 36 inside the replay, every final row equal; package time 37.4 s.
- The crash test fails when it should: in a scratch copy that wrote player_state just after the transaction instead of in it, 1 of 10 seeds failed.

### Not verified
- No real game has gone through the topic: every test uses the committed tilt inputs or synthetic games. Ryan's own history can be replayed after a sign-in.
- A broker restart under a running tracker. Losing Postgres ends the tracker by design.

### Open issues and questions
- Planning: "delete my data" does not remove a player's messages from Kafka before they expire. Is up to 8 days acceptable, or should the key be a salted hash?
- Planning: who scores a signed-in player's games from before the tracker's first message? The tracker starts from an empty state; the import could write the first player_state.
- internal/stream/tracker.go work: any database error ends the tracker; it needs a supervisor (Z3-S3).
- internal/stream/tracker.go Counts: kept in memory and lost on a crash; Prometheus is to export them.
- Merging changes cmd/, internal/ and go.mod, so the next Terraform plan has new zz-parse and zz-engine image tags (D45, D63).
- The seed of a passing crash test shows only with `go test -v`; a failing one always prints it.

### Suggested next session
Z3-S2b, once Ryan picks nudges or the coach: the Lichess event stream into the Producer.

## For METRICS.md
| metric | value | date | how measured | commit |
|---|---|---|---|---|
| Tracker crash test: seeds | 10 | 2026-12-22 | `go test -race -count=1 -v -run TestTrackerSurvives ./cmd/zugzwang`, ZZ_CRASH_SEED=215339, test output; 2,880 messages of synthetic games, 6 partitions; Ryan's laptop, Kafka and Postgres in Docker | 6265906 (this branch's PR) |
| Tracker crash test: SIGKILLs inside the replay | 36 | 2026-12-22 | `go test -race -count=1 -v -run TestTrackerSurvives ./cmd/zugzwang`, ZZ_CRASH_SEED=215339, test output; 2,880 messages of synthetic games, 6 partitions; Ryan's laptop, Kafka and Postgres in Docker | 6265906 (this branch's PR) |
| Tracker crash test: seeds whose final rows differ from an uninterrupted run | 0 | 2026-12-22 | `go test -race -count=1 -v -run TestTrackerSurvives ./cmd/zugzwang`, ZZ_CRASH_SEED=215339, test output; 2,880 messages of synthetic games, 6 partitions; Ryan's laptop, Kafka and Postgres in Docker | 6265906 (this branch's PR) |

## For docs/resume_log.md

## 2026-12-22 — z3-s02a-game-stream
**Built:** Games replayed from Parquet flow through a Kafka topic into a Go tracker that scores each against its expected result and stores points, sessions and offsets in Postgres; killed with SIGKILL and restarted, it leaves the same rows as an uninterrupted run.
**How:** Go, Kafka 4.3.2 (KRaft, one broker), franz-go consumer groups with one goroutine per partition, PostgreSQL transactions holding the results and the offset together, an offset check that fences stale consumers, crash and rebalance tests on real Kafka and Postgres in GitHub Actions, race detector.
**Measured:** METRICS.md rows dated 2026-12-22: "Tracker crash test".
**Unverified:** local and CI only, with synthetic games and the committed test inputs; no live games, no throughput measurement.
