# Pending: z3-s05-game-delay (2026-12-28)

## Decision entry (needs a number)
## D? — 2026-12-28 — The wait before Kafka is measured in the site, apart from the tracker's
Decision:
- The site times each game from the moment its "game finished" event is read to Kafka accepting it (`zugzwang_site_game_send_seconds`). The tracker goes on timing from Kafka to the commit. Kafka messages, headers and timestamps do not change.
- Games found by catching up are counted (`zugzwang_site_games_sent_total{how="catchup"}`), not timed: Lichess's event has no end time and nobody knows how long they waited.
- `follow.Metrics` lives in `siteFollower` for the life of the process.
- `NobodyFollowed` fires after 10 minutes with `zugzwang_site_players_following > 0` and no open stream.
- `player.send` remembers the games as soon as Kafka has them, before the mark moves, so a failed mark update does not count them twice. The mark is still moved only after the send.
Alternative: put the event's arrival time in the Kafka message and time the whole path in the tracker.
Why: no change to the message, and two parts show where the time goes.
Tradeoff: there is no single percentile for the sum. A game whose fetch or send fails after its event arrives by catching up, so the histogram leaves out the slowest cases. The alarm sees only open connections: exports that fail while the stream opens may not fire it, and it is silent while the database does not answer.

## For docs/runbook.md (alarm table)
| NobodyFollowed | players want to be followed and no Lichess connection is open for 10 minutes | search the site log for `follow interrupted` and `follower not running` |

## For docs/resume_log.md
## 2026-12-28 — z3-s05-game-delay
**Built:** the site measures the time from Lichess's "game finished" event to the game being in Kafka, and an alarm fires when players want following and no connection is open.
**How:** Go, a hand-written Prometheus histogram and counters, a Prometheus rule with promtool tests, a Grafana panel, tests against real Kafka and PostgreSQL with a fake Lichess.
**Measured:** none
**Unverified:** no real game has been timed; the alarm and the panel have not run on AWS.

## For docs/STATUS.md
- Done: internal/follow/metrics.go (new); events.go (arrival time); player.go and follow.go (counting); cmd/zugzwang/follow.go and serve.go; internal/store/follow.go (FollowingCount); internal/web/metrics.go; monitoring/rules.yml, rules_test.yml, dashboard.json; tests in follow, web, store and cmd/zugzwang.
- Deviations: built on #76's branch and CI not watched (launch prompt). Status documents are written here (brief).
- Checks: `go test -p=2 -race -count=1` of follow, web, store and cmd/zugzwang with compose Postgres and Kafka: pass. `bash monitoring/check.sh`: pass, 13 rules. `GOFLAGS=-p=2 make check` exit 0: holdout-test.sh skipped its gate and chain tests (no jq here); pytest 111 passed, 8 skipped.
- Checked by hand: TestSendFailsWhileCatchingUp fails with the send and the mark update in `player.send` swapped.
- Not verified: after merge and the Terraform run, play a followed game and look at the dashboard's delay panel.
