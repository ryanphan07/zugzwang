# Pending documents: Z3-S2b, branch z3-s02b-lichess-events (2026-12-22)
For a later session to fold in; that session gives the decisions their numbers. The branch is based on z3-s02a-game-stream (PR #30), whose own pending file goes in first.

## For docs/decisions.md

### D? — 2026-12-22 — One open event stream per followed player, outside the request slot
Decision: internal/follow keeps one `GET /api/stream/event` open per followed player, at most 20 (ZZ_FOLLOW_MAX). sources.Client gains Stream: RoundTrip that frees the one request slot once the response headers are in, so it sends in the slot, after any 429 pause, and reading holds up nobody. Exports of games go through GetAccept, one at a time, as before. The followed players are read from Postgres every 30 s. A stream silent for 30 s is dead (Lichess documents an empty line every 7 s). Reconnects wait 1 s doubling to 60 s, with jitter, and start over after a connection that lasted a minute.
Alternative: hold the slot while reading; poll each player's games instead of streaming; Postgres LISTEN for the flag.
Why: a held slot would let one stream block every other request. Polling costs a request per player per interval and is later.
Tradeoff: up to 20 open connections from one address, which D2's "one request at a time" does not cover; Lichess's limit on them is unknown. A changed flag takes up to 30 s.

### D? — 2026-12-22 — Which games are fetched, and how missed ones are recovered
Decision:
- Only a `gameFinish` event fetches (`/game/export/{id}`, clocks and opening), never `gameStart` (D10). Events that say casual, aborted or noStart are not fetched. Variants, bot games and games without clocks are fetched and give no rows (features.Rows).
- Both rows of a game are produced, the player's and the opponent's salted one, as the topic requires.
- follow_marks holds per user and site the start of the last game produced, or, before there is one, when following began. Every connection opens the stream, then exports the finished rated games since the mark (`ongoing=false`), then handles events.
- Any failure to fetch or send ends the connection, so the next export covers it and the mark never passes a game that was not sent. An export that says the game is not over counts as a failure. A game that cannot be parsed is skipped.
- The exports are anonymous and are parsed in memory: opponents' names reach no file.
Alternative: retry each fetch in place; keep a queue of unfetched IDs in Postgres; use the player's token for exports (faster).
Why: one recovery path, and games go to the topic in time order, which the tracker needs.
Tradeoff: one failed request reopens the stream. The mark is a start time, so a game that started before the last one sent and ends while disconnected is not exported (the tracker would call it late anyway), and neither is a game already running when following began if its one fetch fails. Following turned on again after a long pause exports everything since the old mark.

### D? — 2026-12-22 — A refused token turns following off
Decision: a 401 or 403 on the event stream sets users.following to false and ends that follower, but only if the stored token is still the one that was refused. The log line holds the status and the first 12 characters of the player's salted key, because a Lichess user ID is the account's name.
Alternative: keep retrying a 403; log the user ID.
Why: neither status can succeed with the same token, and a player who has just signed in again must stay followed. No log names a player (D10).
Tradeoff: if challenge:read turns out not to be enough (D79), the flag clears on the first try and has to be set again after the scope is fixed.

## For docs/STATUS.md

### Phase & state
Z3-S2: stream and tracker [x] (S2a), Lichess event stream [x, fake Lichess only] (S2b). Still open in S2: nudges or a session coach (Ryan has not chosen), the Chess.com delay test.

### Done this session
- internal/follow: follow.go (which players, the limit, start and stop), player.go (stream, gap export, fetch, produce, mark), events.go (which lines are a finished game, the silence timeout).
- internal/sources: Stream. internal/history: LichessRows, LichessGameURL, LichessSinceURL; the import's URL comes from the same function.
- internal/store: migrations/0003_follow.sql (users.following, follow_marks), follow.go. store_test.go's delete test now expects follow_marks too.
- cmd/zugzwang: `follow`. internal/config and .env.example: ZZ_FOLLOW_MAX. README: how to run it.

### Deviations from brief
- A finished game is two messages, the player's row and the opponent's, not only the player's: the topic needs both (D29).
- "The last produced game's time per site" is the table follow_marks, which starts at the time following began.
- A 403 is treated like a 401. The log identifies the player by a salted key prefix, not the user ID.
- cmd/zugzwang/tracker_test.go's TestMain now points `follow` at the test's fake Lichess, or at a closed port.
- No make target for `follow`. CLAUDE.md's Commands need: zugzwang follow (set users.following by hand first).

### Checks
- `make check`: exit 0 in 432 s; lint pass (holdout-test.sh's jq parts skipped here, CI runs them); Go tests pass with -race; 178 `func Test` lines in *_test.go (161 on z3-s02a-game-stream); ruff pass; pytest 98 passed, 1 skipped.
- `go test -race -count=8 ./internal/follow ./internal/sources`: pass.
- Each of these breaks, made on purpose and undone, failed the follow tests: Stream keeping the slot; no export after connecting; fetching on gameStart.

### Not verified
- Nothing has run against lichess.org. The event and export shapes are from lichess-org/api's documentation (master at fb4f626, read 2026-12-22), and the scope is still D79's open question.
- Whether a game's export is complete the moment its gameFinish arrives (if not, the follower reconnects and exports it).

### Open issues and questions
- Planning: `serve` and `follow` are two processes, each with its own sources.Client, so D2's one request at a time holds in each, not across both: an import and a game export can run together. Running the follower inside serve would fix it (Z3-S3).
- Lichess keeps one event stream per token, so two `follow` processes would close each other's streams in turn.
- internal/follow/player.go closeGap holds the whole export in memory. A broken Kafka or database makes each player reconnect about once a minute, with an export each time.

### Suggested next session
Ryan's sign-in check of the event stream; then nudges or the coach, once Ryan picks.

## For METRICS.md
none (no result measured beyond the test counts above).

## For docs/resume_log.md

## 2026-12-22 — z3-s02b-lichess-events
**Built:** A follower that keeps a Lichess event stream open per signed-in player, fetches each finished game once, recovers games missed while disconnected, and sends them to the Kafka session tracker; run end to end against a fake Lichess.
**How:** Go, long-lived NDJSON streams with idle detection and capped jittered backoff, one goroutine per player, a shared rate-limited HTTP client, Kafka (franz-go), PostgreSQL, httptest fake of the Lichess API, race detector.
**Measured:** none.
**Unverified:** not yet run against Lichess; the event stream with the challenge:read scope alone.
