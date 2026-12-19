# Status
Last session: 2026-12-19, merged main (PR #23, Z2-S4c) into z3-s01-signin-profiles (PR #22); Z3-S1 is the work on this branch
## Phase & state
Z3 started (S1, local only) while Z2's last runs finish. `make serve` runs sign-in, import and profiles; no real sign-in has happened yet. The family job is built and tested locally but has not run on AWS, so no family result exists.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] (PR #23 merged, AWS family run pending) S5 holdout [ ]
Z3: S1 sign-in and profiles [PR #22 open; Ryan's sign-in pending]  S2 stream, tracker, nudges, Chess.com delay test [ ]  S3 deploy, cohort curves [ ]

## Done this session
- Z3-S1 (this branch): internal/tilt, auth, store, importer, web, cmd/zugzwang/serve.go; sources.Client as RoundTripper; compose.yaml, Makefile, ci.yml Postgres; D78-D80.
- Merge: docs/decisions.md keeps D73-D75 (main) then D78-D80; no D-number collides. docs/plan.md and CLAUDE.md merged without conflicts (S4c steps and run-spark job=family from main; Z3-S1 and Lichess-only wording from here).
## Deviations from brief
- The branch was checked out in the worktree /home/ryanp/zz-wt2, so the merge was done there.
- Z3-S1 deviations stand: game key is D20's, read inside (user_id, site); streak and gap bands are separate cuts; pgx v5.8.0 (Go 1.25 needed for newer); a second sign-in revokes the token it replaces.

## Checks
- `make check` after the merge: exit 0; Go tests pass with the database tests run; ruff pass; pytest 87 passed, 1 skipped (12m20s).

## Not verified
- A real Lichess sign-in, import, revoke and profile rebuild (Your steps in PR #22). Import time for a real history. That /api/stream/event accepts challenge:read alone (D79).
- The family run on AWS (run-spark job=family). Every family number and run time are unknown; no test covers the zz-spark role's reads of engine/ on real S3 (spark/zugzwang/fs.py).
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).

## Open issues and questions
- Planning: gap cells only after a loss, as H2 does? A rating band on cohort_curves (D80)? Before Z3-S3. Add games and players per group to loss_type_family.json before S5 (D75, estimate.family)?
- One request slot: a long import blocks other sign-ins; exports run at the anonymous rate (D79). Decide before launch.
- Go 1.25 bump: pgx advisories (D79); internal/labels/replay.go replayMu (D61, needs a corentings/chess fix).
- Merging changes the parser and engine image tags (terraform.yml PARSER_PATHS, ENGINE_PATHS), and any change to spark/zugzwang replaces the zz-spark task definition (D69): the aws-apply run waits for approval.
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling run-month, run-glue or run-spark never stops the AWS task (D68); run-month.sh does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input not removed; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; test_task.py end-to-end tests take about a minute each; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Run the family job on AWS (run-spark job=family on 2026-10), then a quick METRICS record (H1, H2, family, run ID, engine version), then Z2-S5 (holdout 2026-11) or Z3-S2 (event stream, Kafka, tracker, Chess.com delay test).
