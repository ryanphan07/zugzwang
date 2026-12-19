# Status
Last session: 2026-12-19, docs cleanup from the 2026-12-19 sweep (z2-cleanup-docs)
## Phase & state
Z2 in progress. Z2 S1-S4b are done; S4c is next. The Spark platform (D68-D72) has a full 2026-10 month again: run-spark #5 (run 49100029317, task b5519c75d4ff47159514927b4545f326, overwrite=true) rewrote results/month=2026-10/.
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x]  Chess.com OAuth: denied 2026-12-05; Z3 needs a fallback design call
Z2: S1 [x] (PRs #6, #7)  S2 [x] (PR #8)  S3 [Glue blocked, D57]  S3b [x] (PR #18)  S3c [x] (PR #19, f15e690)  S4a [x] (PR #13)  S4b [x] (PR #14; runs in PR #17)  S5 holdout [ ]

## Done this session
- README.md: Glue wording replaced with Spark on Fargate (D57, D68-D70); status line now matches this file.
- docs/STATUS.md: run #6 removed from Not verified and Open issues (cancelled 2026-12-14 per Ryan; no ECS task running); next-session pointer set to Z2-S4c.
- docs/resume_log.md: entries for Z2-S3b and Z2-S3c.
- Remote branches (`git ls-remote --heads origin`): main and z2-s01-foundation (merged; Ryan deletes it). No other branches.
- No code, Terraform, schema, decisions or METRICS change.

## Deviations from brief
- briefs/Z2-S3.md does not exist in the repo (no briefs/ directory, no tracked file matching). The "Superseded by D57 and D68" header was not added; inventing the file is out of scope.
- resume_log.md is docs/resume_log.md.

## Checks
- `make check`: exit 0; lint and go test pass; spark-check: ruff pass, pytest 59 passed, 1 skipped in 253.62 s (docs-only change).

## Not verified
- Ryan confirms the ryan-admin access key is inactive (`aws iam list-access-keys --user-name ryan-admin`).

## Open issues and questions
- The engine month total (month_billed_gb_s_recorded) misses an earlier check's billing (about 66 GB-s; internal/enginerun/dispatch.go recordedGBs), no fix; the engine GB-s total undercounts.
- spark/tests/test_task.py end-to-end test takes about a minute. run-month.sh does not refuse while zz-spark runs (D68).
- No test covers TLS inside the engine image. internal/enginerun/dispatch.go invokeOnce: a failed invocation's billing is not stored for a rerun (D64).
- internal/labels/replay.go replayMu: drop only after Go 1.25 and a corentings/chess fix (D61). AWS denies Glue CreateJob (case 179661965000557). Graviton waits for the provider (D52).
- Month parse: no retry or resume (D50), bottleneck unmeasured (D49); cancelling run-month, run-glue or run-spark does not stop the AWS run. Monthly budget misses a slow burn (D38); /aws-glue/* logs have no retention (no fix).
- internal/parquetout/parquetout.go Commit swap window; internal/parse/parse.go writeStats; duplicate games in one input not removed; internal/history/normalize.go unlisted Chess.com Termination fails; CI spark jobs have no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Z2-S4c: join the engine labels to the month analysis and run the loss-type family once (D54, D67; docs/plan.md Z2 steps 3-4; docs/analysis-plan.md "Loss types" and the loss-type family paragraph). Design-heavy, so an Opus session: join key, label coverage of the sample vs. the full month, how the family estimates from a sample. Then S5 holdout on the same platform (D70).
