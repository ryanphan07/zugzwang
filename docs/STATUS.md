# Status
Last session: 2026-12-23, merge of main into z3-s02b-lichess-events (PR #31)
## Phase & state
Z2 is done: nothing is confirmed, and the findings page does not say that tilt is absent (D83). Z3 has started, local only (sign-in works with Lichess; a real Chess.com import is pending). The Kafka stream and tracker are on main (PR #30); PR #31 adds the Lichess follower.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 [x] S6 [x] S6b [x]
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S2a stream and tracker [x]  S2b follower [PR #31, fake Lichess only]  S2 nudges or coach, Chess.com delay test run [ ]  S3 deploy, cohort curves [ ]
## Done this session
- Merged origin/main into the branch, twice (PRs #30 and #38 merged while the first check ran). README.md was the only conflict: one `make check` line; the diagram shows the follower and replay-games feeding Kafka, nudges planned; "nothing feeds it live games yet" removed.
- PR #31's decisions and resume_log entry are still in docs/pending/z3-s02b-lichess-events.md, to be folded in with the other docs/pending/ files.
## Deviations from brief
- none
## Checks
- `make check` on the merged tree: exit 0; lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); Go tests pass with -race (packages cached from the first merge's run); ruff pass; pytest 110 passed, 8 skipped.
- Test functions (`grep '^func Test'`, TestMain left out): 188 on the merged tree, 171 on origin/main.
## Not verified
- The follower has never run against lichess.org; the scope question is D79's. No real game has gone through the topic; a broker restart under a running tracker.
- The README diagram has not been seen rendered since this merge.
- Ryan reads docs/findings.md and decides on the exploratory section.
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset.
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
## Open issues and questions
- Planning: `serve` and `follow` each have their own request slot, so D2 holds in each, not across both; running the follower inside serve would fix it (Z3-S3).
- internal/follow/player.go closeGap holds a whole export in memory; a broken Kafka or database makes each follower reconnect and export again. Two `follow` processes close each other's streams.
- CLAUDE.md still says Kafka is not in scope and its Commands lack stream-up, tracker, replay-games and follow (left for the docs fold-in).
- Planning: should the live tool become a session coach (docs/analysis-plan.md, "If H1 and H2 fail")? docs/plan.md's Z3 text is unchanged; the live nudge threshold entry is unwritten.
- Planning: internal/tilt/profile.go:38 shows mean residuals with no baseline, so rating lag likely flatters games after losses (read, not simulated). The nudge threshold and cohort curves use the same residuals. Decide before Z3-S3.
- Planning: "delete my data" leaves a player's messages in Kafka until they expire (up to about 8 days): acceptable, or key by salted hash? Who scores games from before the tracker's first message?
- internal/stream/tracker.go: a database error ends the tracker (needs a supervisor, Z3-S3); its counts are lost on a crash.
- The number of evaluated games after a plain loss is not recorded (D75), so the page gives sampled plain losses only.
- Planning: gap cells only after a loss? A rating band on cohort_curves (D80)? Both before Z3-S3. loss_type_family.json has no games and players per group (D75).
- One request slot: a long import blocks other sign-ins; anonymous export rate (D79). Go 1.25 bump: pgx advisories (D79), newer franz-go; internal/labels/replay.go replayMu (D61).
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling a run workflow never stops the AWS task (D68); run-month.sh run does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input kept; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Ryan's sign-in check of the event stream (PR #31's steps). Planning decides how the live tool handles the bias.
