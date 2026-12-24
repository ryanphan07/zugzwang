# Status
Last session: 2026-12-23, Z3-S2c session coach page (branch z3-s02c-session-coach)
## Phase & state
Z2 is done: nothing is confirmed, and the findings page does not say that tilt is absent (D83). Z3 has started, local only: sign-in, the Kafka tracker, the Lichess follower and the replay tool are on main, and this branch adds the session coach page (D84). The load test has not run.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback. Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 [x] S6 [x] S6b [x] S7 [x] (player spread, not run on real data)
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S2a stream and tracker [x]  S2b follower [x, fake Lichess only]  S2c coach page [PR, no real game yet]  Chess.com delay test run [ ]  S3 deploy, cohort curves [ ]
Z4: replay tool and `make load-smoke` [x]; targets and load test [ ]
## Done this session
- internal/coach (new): a session's actual and predicted score, losing run and its bound; the longer run from 10 games.
- internal/store/coach.go: CurrentSession, SinceFollowing, SetFollowing. No migration.
- internal/web: session.go and templates/session.html (GET /session, POST /following); page.Refresh is seconds; "This session" in layout.html; about.html. Tests, one through real Kafka and the tracker.
- docs: D84, docs/plan.md, CLAUDE.md, README.md, resume_log. Resolved: coach or nudges (D84); CLAUDE.md phase and `zugzwang follow`.
## Deviations from brief
- With following off the page still shows results already scored. The range has one decimal. README.md changed too: it still called nudges planned. `make check` ran with `GOFLAGS=-p=2`; no test or deadline changed. No METRICS.md row: nothing measured.
## Checks
- `GOFLAGS=-p=2 make check`: exit 0; lint pass; Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped.
- Test functions (`git grep --untracked -h '^func Test'`, TestMain left out): 207 here, 201 on origin/main.
## Not verified
- The session page has never shown a real game (the PR's steps). The follower has never run against lichess.org; the scope question is D79's (PR #31's steps). No real game has gone through the topic; a broker restart under a running tracker.
- No load test: no targets set, nothing on a quiet machine or AWS; no Prometheus server has scraped /metrics.
- The README diagram has not been seen rendered. Ryan reads docs/findings.md and decides on the exploratory section, and whether to run the player spread job (docs/pending/z2-s07-player-spread.md has how to read it).
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset. Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
## Open issues and questions
- Kafka tests and internal/web TestDeadlineStalledDatabase fail on a heavily loaded laptop; CI is the steadier check.
- Planning: `serve` and `follow` each have their own request slot, so D2 holds in each, not across both; running the follower inside serve would fix it (Z3-S3).
- internal/follow/player.go closeGap holds a whole export in memory; a broken Kafka or database makes each follower reconnect and export again. Two `follow` processes close each other's streams.
- CLAUDE.md Commands lack stream-up, tracker, replay-games, loadgen, replay and load-smoke (docs fold-in).
- Following turned off and on within 30 s: the follower keeps its stream and the deleted mark returns only at the next reconnect, at that time, so games missed in between are not exported. /session sums every game_points row of the player, so rows from `replay-games` count as "since you turned this on".
- Planning: docs/plan.md Z4 step 1 says to replay a real month, which would keep per-player rows for people who never signed in (D10). Stay synthetic, or a new decision? Set targets and the one machine both ends run on.
- Planning: internal/tilt/profile.go:38 shows mean residuals with no baseline, so rating lag likely flatters games after losses (read, not simulated). The cohort curves use the same residuals. Decide before Z3-S3.
- Planning: "delete my data" leaves a player's messages in Kafka until they expire (up to about 8 days): acceptable, or key by salted hash? Who scores games from before the tracker's first message?
- internal/stream/tracker.go: a database error ends the tracker (needs a supervisor, Z3-S3); its counts are lost on a crash. internal/stream/message.go decode: encoding/json is the tracker's largest CPU cost. WSL2 steps the wall clock back, so wall-clock timings on the laptop are suspect.
- The player spread job cannot run on AWS yet (run-spark.sh and run-spark.yml accept only month and family); its memory and runtime on a full month are unmeasured.
- The number of evaluated games after a plain loss is not recorded (D75). Planning: gap cells only after a loss? A rating band on cohort_curves (D80)? Both before Z3-S3. loss_type_family.json has no games and players per group (D75).
- One request slot: a long import blocks other sign-ins; anonymous export rate (D79). Go 1.25 bump: pgx advisories (D79), newer franz-go; internal/labels/replay.go replayMu (D61).
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling a run workflow never stops the AWS task (D68); run-month.sh run does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input kept; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Ryan's check of the session page with real games (the PR's steps). Then Z4's targets and the load test.
