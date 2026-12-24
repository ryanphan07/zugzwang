# Status
Last session: 2026-12-23, merge of main into z3-s02b-lichess-events (PR #31)
## Phase & state
Z2 is done: nothing is confirmed, and the findings page does not say that tilt is absent (D83). Z3 has started, local only (sign-in works with Lichess; a real Chess.com import is pending). The Kafka stream, tracker and replay tool are on main (PRs #30, #32); PR #31 adds the Lichess follower. The load test has not run.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback. Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 [x] S6 [x] S6b [x] S7 [x] (player spread, not run on real data)
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S2a stream and tracker [x]  S2b follower [PR #31, fake Lichess only]  S2 nudges or coach, Chess.com delay test run [ ]  S3 deploy, cohort curves [ ]
Z4: replay tool and `make load-smoke` [x]; targets and load test [ ]
## Done this session
- Merged origin/main (PR #32) into the branch. cmd/zugzwang/main.go keeps `follow` beside `loadgen` and `replay`; docs/STATUS.md combines both sides; README.md merged by itself. Earlier merges of main (PRs #30, #38) are on the branch. Resolved: PR #31's conflict with PR #32.
- Pending docs, to fold in later: docs/pending/z3-s02b-lichess-events.md (decisions, resume_log), z4-s01a-replayer.md and the others there.
## Deviations from brief
- none. `make check` ran with `GOFLAGS=-p=2` (two Go packages at a time); no test or deadline changed.
## Checks
- `GOFLAGS=-p=2 make check` on the merged tree: exit 0; lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); Go results cached; ruff pass; pytest 110 passed, 8 skipped. `go test -race -count=1 -p=2 ./...` with compose Postgres and Kafka: exit 0, every package passed.
- Two earlier `make check` runs at default parallelism failed, mostly on Kafka topic and database deadlines, with the load average near 20 from other work. A third was cut off when the laptop restarted.
- Test functions (`git grep -h '^func Test'`, TestMain left out): 201 on the merged tree, 184 on origin/main.
- `make load-smoke` not rerun.
## Not verified
- The follower has never run against lichess.org; the scope question is D79's (PR #31's steps). No real game has gone through the topic; a broker restart under a running tracker.
- No load test: no targets set, nothing on a quiet machine or AWS; no Prometheus server has scraped /metrics.
- The README diagram has not been seen rendered. Ryan reads docs/findings.md and decides on the exploratory section, and whether to run the player spread job (docs/pending/z2-s07-player-spread.md has how to read it).
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset. Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
## Open issues and questions
- Kafka tests and internal/web TestDeadlineStalledDatabase fail on a heavily loaded laptop; CI is the steadier check.
- Planning: `serve` and `follow` each have their own request slot, so D2 holds in each, not across both; running the follower inside serve would fix it (Z3-S3).
- internal/follow/player.go closeGap holds a whole export in memory; a broken Kafka or database makes each follower reconnect and export again. Two `follow` processes close each other's streams.
- CLAUDE.md "Current phase" still says Kafka is not in scope; its Commands lack stream-up, tracker, replay-games, follow, loadgen, replay and load-smoke (docs fold-in).
- Planning: docs/plan.md Z4 step 1 says to replay a real month, which would keep per-player rows for people who never signed in (D10). Stay synthetic, or a new decision? Set targets and the one machine both ends run on.
- Planning: should the live tool become a session coach (docs/analysis-plan.md, "If H1 and H2 fail")? docs/plan.md's Z3 text is unchanged; the live nudge threshold entry is unwritten.
- Planning: internal/tilt/profile.go:38 shows mean residuals with no baseline, so rating lag likely flatters games after losses (read, not simulated). The nudge threshold and cohort curves use the same residuals. Decide before Z3-S3.
- Planning: "delete my data" leaves a player's messages in Kafka until they expire (up to about 8 days): acceptable, or key by salted hash? Who scores games from before the tracker's first message?
- internal/stream/tracker.go: a database error ends the tracker (needs a supervisor, Z3-S3); its counts are lost on a crash. internal/stream/message.go decode: encoding/json is the tracker's largest CPU cost. WSL2 steps the wall clock back, so wall-clock timings on the laptop are suspect.
- The player spread job cannot run on AWS yet (run-spark.sh and run-spark.yml accept only month and family); its memory and runtime on a full month are unmeasured.
- The number of evaluated games after a plain loss is not recorded (D75). Planning: gap cells only after a loss? A rating band on cohort_curves (D80)? Both before Z3-S3. loss_type_family.json has no games and players per group (D75).
- One request slot: a long import blocks other sign-ins; anonymous export rate (D79). Go 1.25 bump: pgx advisories (D79), newer franz-go; internal/labels/replay.go replayMu (D61).
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling a run workflow never stops the AWS task (D68); run-month.sh run does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input kept; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Ryan's sign-in check of the event stream (PR #31's steps). Then Z4's targets and the load test. Planning decides how the live tool handles the bias.
