# Pending: z3-s07-follow-places (2026-12-28)

## Decision entry (needs a number)
## D? — 2026-12-28 — An idle player gives up their follow place when someone waits
Decision: adds to D89; the limit of 20 stays.
- Active means the follower sent a new game of the player's, or their session page asked for their state (it reloads every 15 s). No table and no request to Lichess.
- A holder is idle after one hour without either, counted from getting the place at the earliest. That is twice the gap that ends a session.
- Places move only while someone waits. The one idle longest gives up first and joins the end of the line, and gets no place back in the same round.
- Among those waiting, whoever looked at their page in the last 2 minutes comes first, then the longest waiting.
- All of it is in memory: after a restart everyone has a fresh hour.
Alternative: more than 20 connections; first come, first served for good (before this change); a stored last visit.
Why: the limit protects Lichess and stays, so the places should go to people who use them.
Tradeoff: a player who played elsewhere for an hour may have to wait for a place, and their games then arrive late. A session page left open in a tab keeps its place. When more players want following than there are places and many are away, those away trade places: one who gave up a place is waiting again from the next round (30 s) and takes another idle holder's, so about once an hour each such place reopens a stream and exports.

## For docs/resume_log.md
## 2026-12-28 — z3-s07-follow-places
**Built:** when every place for live following is taken, a player idle for an hour gives theirs to one who is waiting, and someone with their session page open goes first.
**How:** Go, a waiting line and idle times in the follower's memory, a movable test clock, tests against real Kafka and PostgreSQL with a fake Lichess.
**Measured:** none
**Unverified:** not run on the live site, against real Lichess, or with 20 or more players.

## For docs/STATUS.md
- Done: internal/follow/places.go (new), places_test.go (new); follow.go (line of waiting players, `Options.IdleAfter`, `State` counts as looking); player.go (time of the last new game).
- Deviations: built on #78's branch and CI not watched (launch prompt). Status documents are written here (brief).
- Checks: `go test -race -count=5 ./internal/follow` with compose Postgres and Kafka: pass. `GOFLAGS=-p=2 make check` exit 0 on the second run: holdout-test.sh skipped its gate and chain tests (no jq here); pytest 111 passed, 8 skipped. The first run failed in cmd/zugzwang/serve_test.go:257 TestServePprofIsApart, `bind: address already in use`; the package passed alone.
- Checked by hand: with each of these broken in turn, its test failed: a repeated game counted as new; no priority for a recent look; looks never dropped; a player waiting again in the round that took the place.
- Open: `zugzwang_site_games_sent_total{how="catchup"}` counts the last game again each time a player gets a place back (internal/follow/player.go, `send`), as it already does after a restart.
- Not verified: after merge and the Terraform run, the log line `follow places moved` appears only once more than 20 players want following.
