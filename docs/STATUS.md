# Status
Last session: 2026-12-10, qt-record-engine-runs (docs only); before it qt-engine-ca-certs (PR #16)
## Phase & state
Z2 in progress. The engine check, probe and sample runs of month 2026-10 ran on Lambda and are recorded in METRICS.md; D66's N came out as 2200 from the probe.
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x]  Chess.com OAuth: denied 2026-12-05; Z3 needs a fallback design call
Z2: S1 [x] (PRs #6, #7)  S2 [x] (PR #8)  S3 [blocked: Glue jobs denied, D57]  S4a [x] (PR #13)  S4b [x] (PR #14; check, probe, sample runs [x])  S5 holdout [ ]

## Done this session
- METRICS.md: Research rows "Engine on Lambda" for check (run 48538373052), probe (48549235189) and sample (48712255089), with the month total beside its cap.
- docs/resume_log.md: one entry. docs/STATUS.md.
- The probe's and sample's mean GB-s per labelled loss differ by less than 10%, so no note under Open issues.

## Deviations from brief
- Another session switched the shared checkout to z2-s03b-spark-fargate mid-task, so this branch was finished in a separate git worktree; its spark/ edits were not touched.

## Checks
- `make check`: exit 0; lint, go test -race, ruff pass; pytest 46 passed.
- Every METRICS value was copied from `gh run view <run> --log`; commit SHAs from each run's head_sha. No blunder or humiliation counts, S3 reads or aws commands.

## Not verified
- Blunder and humiliation rates on the sample (not read); the labels join.
## Open issues and questions
- No test covers TLS inside the engine image (engine/Dockerfile): `check` mode reads fixture Parquet on the runner, so only a real Lambda run reaches S3.
- Where the Spark month job runs (D57): options A Fargate Spark local, B ECS cluster, C wait for AWS; undecided. Blocked on it: join labels into the month analysis and run the loss-type family (D54, D67).
- internal/enginerun/dispatch.go invokeOnce: a failed invocation's billing counts in the run but is not stored, so a rerun's month total misses it; the breaker stops up to 8 x 1,555 GB-s below 160,000 (D64).
- internal/labels/replay.go replayMu: drop only after Go 1.25 and a corentings/chess release that fixes the races (D61). AWS denies Glue CreateJob (case 179661965000557). Graviton waits for the provider (D52). A --days Glue run replaces results/month=M/ (D53).
- Month parse: no retry or resume (D50), bottleneck unmeasured (D49); a run past 6 hours needs run-month with task_id; cancelling run-month or run-glue does not stop the AWS run. Monthly budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- internal/parquetout/parquetout.go Commit swap window; internal/parse/parse.go writeStats; duplicate games in one input not removed; internal/history/normalize.go unlisted Chess.com Termination fails; CI spark job has no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
The Spark platform decision (D57), then the labels join and the loss-type family (D54, D67).
