# Status
Last session: 2026-12-23, merge of main into z3-s02a-game-stream (PR #30)
## Phase & state
Z2 is done: nothing is confirmed, and the findings page does not say that tilt is absent (D83). Z3 has started, local only (sign-in works with Lichess; a real Chess.com import is pending). PR #30 adds the Kafka stream and session tracker.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 [x] S6 [x] S6b [x]
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S2a stream and tracker [PR #30]  S2 live source, nudges or coach, Chess.com delay test run [ ]  S3 deploy, cohort curves [ ]
## Done this session
- Merged origin/main into the branch. README.md was the only conflict: the `make check` line now names both sides' steps; the diagram shows replay-games, Kafka and the tracker as built (local), nudges and the live source as planned.
- PR #30's decisions, METRICS.md rows and resume_log entry are still in docs/pending/z3-s02a-game-stream.md, to be folded in with the other docs/pending/ files.
## Deviations from brief
- none
## Checks
- `make check` on the merged tree: exit 0; lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 99 passed, 2 skipped.
- Test functions (`grep '^func Test'`, TestMain left out): 171 on the merged tree, 157 on origin/main.
## Not verified
- No real game has gone through the topic; a broker restart under a running tracker (PR #30).
- Ryan reads docs/findings.md and decides on the exploratory section.
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset; /api/stream/event with challenge:read alone (D79).
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
## Open issues and questions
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
Planning decides how the live tool handles the bias. PRs #31 and #32 build on this branch and will need the new main after #30 merges.
