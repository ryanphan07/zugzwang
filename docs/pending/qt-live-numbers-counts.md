# Pending notes: qt-live-numbers-counts

To fold into docs/decisions.md, docs/STATUS.md and docs/resume_log.md by a later session.

## Decisions

### (no number yet) — 2027-01-02 — Live numbers: catch-up counts only new games, and the 5xx row takes the larger of two lower bounds
Decision:
- The follower counts a game as caught up only if it started after the mark the export was asked from and was not sent by the same goroutine. What is sent to Kafka, the mark and `playedNow` are unchanged.
- The 5xx row of `make live-numbers` is "at least" the larger of the 5-minute growth and the sum of each series' highest value in the period. With scrapes and neither, it says "none recorded". This changes D139's "a series without data prints no data" for that row only.
Alternative: a zero series per status and page made by the site (many series for nothing); a stored list of sent games.
Why: the rows go into METRICS.md. A restart counted the last game again, and the first 5xx of a series was lost.
Tradeoff: a game that started in the same second as the mark is not counted. The 5xx row can include errors from just before a short period. Counts recorded before the deploy stay too high; the report says so.

## Resume log

## 2027-01-02 — qt-live-numbers-counts
**Built:** The live-numbers report no longer counts a player's last game again after a restart, and its server-error row keeps a new series' first error.
**How:** Go follower counting from the follow mark; a PromQL `max_over_time` query in the Bash and Python report script; tests with compose Postgres and Kafka and fake AWS commands.
**Measured:** none
**Unverified:** Neither the new query nor the new count has run against the live host.

## Status

- Resolved: `zugzwang_site_games_sent_total{how="catchup"}` counting the last game again when a player gets a place back or after a restart (the open issue that starts with that name).
- Resolved (was under stale text): scripts/live-numbers.sh no longer says Prometheus keeps 7 days (already so on main before this branch).
- Deviations from brief: none. CI not watched (launch prompt).
- Checks: `GOFLAGS=-p=2 make check` exit 0: lint pass (holdout-test.sh skips its gate and chain tests, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 111 passed, 8 skipped. 374 `func Test` lines, TestMain left out.
- The new TestCatchUpCountAfterRestart, before the fix: `CatchUp = 1, want 0` after a restart with nothing new, then `CatchUp = 3, want 1`.
- Not verified: `errors_peak` was checked only against the fake host's answers, not by a Prometheus.
- Ryan: after the deploy, take "games found by catching up" from `scripts/live-numbers.sh <profile> <days since the deploy>`.
