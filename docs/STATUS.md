# Status
Last session: 2026-12-19, qt-site-retry: per-site retry on the profile (POST /import)
## Phase & state
Z3 started (S1, local only) while Z2's last runs finish. `make serve` runs sign-in, import and profiles. Z3-S1 sign-in confirmed working by Ryan 2026-12-19: Lichess import of 8008 rows in 9m10s, cell counts identical after delete and sign-in again; the Chess.com import is pending. The family job ran on AWS on 2026-10 (run 50494082880); its results are recorded in METRICS.md as discovery results, not confirmed: the holdout has not run.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] (PR #23 merged, AWS family run recorded) S5 holdout [ ]
Z3: S1 sign-in and profiles [x] (Lichess confirmed; Chess.com import pending)  S2 stream, tracker, nudges, Chess.com delay test [ ]  S3 deploy, cohort curves [ ]

## Done this session
- internal/importer/importer.go: Start(user, sites...) imports only the named sites (none = all that apply); Chess.com is refused unless IsOwner (D78). Error messages now say "retry", not "sign in again".
- internal/web/web.go: POST /import (site=lichess|chesscom), signed-in only, Origin check shared with /account/delete via postUser, 400 unknown site, 409 while an import is active, 303 to /profile.
- internal/web/templates/profile.html: "Retry this import" form on a site's error and on "No import has finished yet"; "Re-import" under Updated (hidden while an import runs).
- Tests: importer (named site runs only that site, non-owner refused), web (route refusals, retry runs one site, forms per section, none for Chess.com to a non-owner).
## Deviations from brief
- none

## Checks
- `make check`: exit 0; ruff pass; pytest 87 passed, 1 skipped (7m36s); Go tests pass, including the new importer and web tests.

## Not verified
- A real Chess.com import and a real per-site retry click. A one-site retry replaces the page's last status, so another site's earlier error message disappears from it. That /api/stream/event accepts challenge:read alone (D79).
- Holdout confirmation of every 2026-10 result (Z2-S5). No test covers the zz-spark role's reads of engine/ on real S3 (spark/zugzwang/fs.py).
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
Z2-S5 (holdout 2026-11 confirmation), or Z3-S2 (event stream, Kafka, tracker, Chess.com delay test).
