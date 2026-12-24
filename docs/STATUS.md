# Status
Last session: 2026-12-23, fold the pending notes into the docs (branch qt-fold-notes-864f7d)
## Phase & state
Z2 is done: nothing is confirmed, and the findings page does not say that tilt is absent (D83). An exploratory job for the spread between players exists, not run on real data (D98). Z3 is local only: sign-in, profiles, sliced imports, stream, tracker, follower and coach page are on main; nothing is deployed. Z4 has its tools; no targets, no load test. PRs #43 (profile simulation) and #44 (spread job on AWS) are open and not covered here.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback. Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 [x] S6 [x] S6b [x] S7 [x]
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S1b page deadline [x]  S2a stream and tracker [x]  S2b follower [x, fake Lichess only]  S2c coach page [x, no real game yet]  S2d sliced imports [x, fake Lichess only]  S2e delay command [x]  delay test run [ ]  S2f outage handling [x]  S2g Go 1.27.5 [x]  S3 deploy, cohort curves [ ]
Z4: replay tool, `make load-smoke`, site load tool [x]; targets and load test [ ]
## Done this session
- docs/decisions.md: D85-D101, from the notes of PRs #30, #31, #32, #35, #36, #37, #38, #39, #41 and #42. METRICS.md: their rows. docs/resume_log.md: their ten entries.
- CLAUDE.md: Go 1.27, the stream and load commands, the spread simulation command, what `make check` starts. docs/pending/ removed. No code changed.
## Deviations from brief
- Decision entries were edited where a later PR had changed things (D85, D87) or where a note's deviation describes lasting behavior (D88, D95, D97-D100). The notes' per-session checks and test timings are not copied; git history and their PRs keep them.
## Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass (holdout-test.sh skipped its gate and chain tests, no jq here); Go tests pass with -race (packages cached, no code changed); ruff pass; pytest 110 passed, 8 skipped. 229 `func Test` lines in *_test.go, TestMain left out (`git grep --untracked -h '^func Test'`).
## Not verified
- Nothing has run against lichess.org: the follower, the sliced import (sign in twice; the second import should be quick), and the scope (D79). No real game has gone through the topic or the session page (PRs #31 and #40 have the steps).
- `go run ./cmd/chessdelay` has never called Chess.com. Its delays use this machine's clock: compare `date -u` with a phone first.
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset; a paused Postgres under `make serve`. Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
- No load test on a quiet machine or AWS; no Prometheus server has scraped /metrics. Tracker outages: nothing on AWS, none longer than about a minute.
- Go 1.27.5: the scheduled and by-hand runs of vuln.yml, the AWS images and runs. METRICS.md load and runtime numbers from before it were taken on Go 1.24. The README diagram has not been seen on GitHub. Ryan reads docs/findings.md and decides on the exploratory section.
## Open issues and questions
- Planning, player spread: run it on real data? Decide first how to read it: in the simulation (30000 players) an interval reaching below about 0.00043 is not separable from the residue, which appears even when ratings never move (short histories are a likely cause, untested). The worlds share their random draws and players share one strength, so a real month could have more. On main run-spark.sh takes only month and family; memory and runtime on a full month are unmeasured.
- Planning: docs/plan.md Z4 step 1 says to replay a real month, which would keep per-player rows for people who never signed in (D10); `replay` takes only loadgen output. Stay synthetic, or a new decision? Set the targets and the one machine both ends run on.
- Planning: internal/tilt/profile.go:38 shows mean residuals with no baseline, so rating lag likely flatters games after losses (read, not simulated). The cohort curves use the same residuals. Decide before Z3-S3.
- Planning: "delete my data" leaves a player's messages in Kafka until they expire (up to about 8 days): acceptable, or key by salted hash? Who scores games from before the tracker's first message?
- Planning: `serve` and `follow` each have their own request slot, so D2 holds in each, not across both; running the follower inside serve would fix it (Z3-S3).
- Planning: a later Chess.com import reads only recent months, so D27's 1% is much stricter: one unreadable game among fewer than 100 fails it, and every later one until the window holds 100 (internal/parse/parse.go:249, internal/history/chesscom.go:59; read, not tested). Extend the 3-error allowance? A new Termination wording (D33) would then be skipped, not reported.
- Imports: games after the newest stored one that are all dropped (variants, bots) are read again every time; over 300 games starting in one second would end an import early (unrealistic). Anonymous export rate (D79).
- internal/follow/player.go closeGap holds a whole export in memory; a broken Kafka or database makes each follower reconnect and export again. Two `follow` processes close each other's streams.
- Following turned off and on within 30 s: the follower keeps its stream and the deleted mark returns only at the next reconnect, so games missed in between are not exported. /session sums every game_points row of the player, so `replay-games` rows count as "since you turned this on".
- Tracker: it still exits 1 if Postgres is down at start (cmd/zugzwang/stream.go openStream; needs the deploy's restart policy). internal/stream/tracker.go startOffsets has no deadline, so a frozen database makes it wait (read, not tested). Counts are lost on a crash. No alarm on consumer lag (Z3-S3). SampleBacklog warns up to once a second in an outage.
- internal/stream/message.go decode: encoding/json is the tracker's largest CPU cost. A rate-0 replay's lag is mostly its own backlog. WSL2 steps the wall clock back, so wall-clock timings on the laptop are suspect.
- internal/web/web.go:276: deleteAccount's database calls have no deadline. Kafka tests and TestDeadlineStalledDatabase fail on a heavily loaded laptop; CI is the steadier check.
- Add `make chess-delay` (sessions may read Ryan's accounts through make targets only) and `make site-load`. README.md does not mention the site load tool; CI runs none of loadtest/site/. In site.js a saturated site levels latency near one second, so read dropped iterations.
- The number of evaluated games after a plain loss is not recorded (D75). Planning: gap cells only after a loss? A rating band on cohort_curves (D80)? Both before Z3-S3. loss_type_family.json has no games and players per group (D75).
- A newer franz-go; internal/labels/replay.go replayMu (D61). internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling a run workflow never stops the AWS task (D68); run-month.sh run does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input kept; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Ryan's check of the session page with real games. Then Z4's targets and the load test.
