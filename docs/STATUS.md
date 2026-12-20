# Status
Last session: 2026-12-20, Z2-S5, branch z2-s05-holdout (one-path holdout run)
## Phase & state
Z2's last step is built and not run: run-holdout.yml (D76, D77) is the only path for 2026-11, waiting for merge, the apply and Ryan's two dispatches. The 2026-10 results are final (METRICS.md "Discovery 2026-10:" rows). Z3 has started, local only (sign-in works with Lichess; a real Chess.com import is pending).
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 holdout [built; not run]
Z3: S1 sign-in and profiles [x] (Chess.com import pending)  S2 stream, tracker, nudges, Chess.com delay test [ ]  S3 deploy, cohort curves [ ]
## Done this session
- .github/workflows/run-holdout.yml: stages parse, analyze (engine and spark jobs in parallel), family, confirm. .github/scripts/run-holdout.sh: the gates. run-month.sh `start`, run-spark.sh `holdout`, ZZ_HOLDOUT=1 in the three check()s. holdout-test.sh, run by `make lint`.
- internal/enginerun/dispatch.go, cmd/zugzwang/main.go: `engine-run -holdout`, N from the 2026-10 probe, `n_source_month` (D77). internal/sample/sample.go: `parse -holdout`.
- spark/zugzwang/confirm.py, task.py `--job confirm`: results/confirmation.json. infra/main/athena.tf: 2026-11 added. No IAM change: zz-spark's and zz-engine's statements are not month-specific.
- Docs: D76, D77, one analysis-plan line, plan.md, budget.md, README, CLAUDE.md Commands; one METRICS.md row.
## Deviations from brief
- run-month.sh has no D47 marker; the 2026-10 gate was done by hand. The gate now compares _parse_stats.json's games_read with a new METRICS.md row, "Published games 2026-11", read with one GET of database.lichess.org through internal/sources (a one-off program, not a make target). No 2026-11 game data was read.
- The parser binary also refused 2026-11 (internal/sample OpenURL), so `parse` gained -holdout. engine-run's -allow-holdout became -holdout.
- The plan (2 to add, 4 to change, 2 to destroy) is the two Athena tables' months plus new image tags for zz-parse, zz-engine and zz-spark and the Glue package object, because cmd/, internal/ and spark/zugzwang changed (D45, D52, D63, D69). "Only the athena months" was not possible as written.
- H1/H2 secondaries are in confirmation.json but can never be confirmed: the plan calls them exploratory and they carry no verdict. The plan's 15- and 60-minute session gaps are not in estimates.json, so not compared.
- The gate and chain parts of holdout-test.sh need jq, which this laptop lacks: run here in a Debian container, and always in CI.
- No resume_log entry: nothing ran end to end on AWS.
## Checks
- `make check`: exit 0; ruff pass; pytest 98 passed, 1 skipped (12m19s); Go tests pass. `make spark-task-check`: 11 passed (4m46s).
- holdout-test.sh with jq: ok. shellcheck, actionlint (run-holdout.yml), terraform fmt and validate: pass. CI's first run failed in holdout-test.sh only: the harness sent the step output through /dev/stdout, where a later line overwrote it; it now uses a real file, as GitHub does.
## Not verified
- run-holdout has never run on GitHub or AWS; its scripts ran only against a fake aws. One approval covering both analyze jobs is GitHub's documented behavior, not seen here.
- A real Chess.com import and per-site retry; an HTTP/2 INTERNAL_ERROR reset; /api/stream/event with challenge:read alone (D79).
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).
## Open issues and questions
- Holdout: no overwrite, so a month job that crashes after writing files needs a decision and a PR (D76); the spark job polls to its budget's end if the engine job fails.
- Planning: gap cells only after a loss? A rating band on cohort_curves (D80)? Both before Z3-S3. loss_type_family.json has no games and players per group (D75); adding them now would change the code between the two months.
- One request slot: a long import blocks other sign-ins; anonymous export rate (D79). Go 1.25 bump: pgx advisories (D79); internal/labels/replay.go replayMu (D61).
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling a run workflow never stops the AWS task (D68); run-month.sh run does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input kept; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
After both holdout runs: record the 2026-11 rows and the confirmation table in METRICS.md, then the findings page. Meanwhile Z3-S2.
