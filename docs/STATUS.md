# Status
Last session: 2026-12-10, qt-engine-ca-certs (PR #16); before it Z2-S4b engine on Lambda (PR #14)
## Phase & state
Z2 in progress. The Lambda fan-out, the sampling rules (D65-D67) and run-engine are built and tested against fakes; nothing has run on Lambda yet (apply and three dispatches are Ryan's, after merge).
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x]  Chess.com OAuth: denied 2026-12-05; Z3 needs a fallback design call
Z2: S1 [x] (PRs #6, #7)  S2 [x] (PR #8)  S3 [blocked: Glue jobs denied, D57]  S4a [x] (PR #13)  S4b [built, PR #14; check, probe, sample runs pending]  S5 holdout [ ]

## Done this session
- qt-engine-ca-certs (2026-12-10): engine/Dockerfile final stage installs ca-certificates; the first Lambda probe (run 48538396549) failed in select on S3's TLS certificate. `make check` and `make engine-check` pass; bundle present in the built image; METRICS.md size rows.
- qt-run-engine-trap (2026-12-10): .github/scripts/run-engine.sh EXIT trap no longer fails on the unbound `refresher` (run 48522409953 went red after golden=match); ci.yml gains a shellcheck job.
- .github/workflows/terraform.yml: read-only Lambda/ECR preflight in the plan job; ENGINE_PATHS image tag; apply creates the zz-engine repository, pushes the engine image, then runs the full apply (D63).
- infra/main: lambda.tf (zz-engine function and log group; engine_lambda_enabled), ecr.tf (zz-engine), iam.tf (zz-engine: parquet/month=*/* reads, image pull, log writes), variables.tf, outputs.tf.
- internal/enginerun: Handler (ranks, rows, label), Run (two-pass exact select, shards, REPORT billing, resume, breaker, throttle retry), Rank, SampleSize, ShardSize, LambdaInvoker. internal/labels: StartEngine, LabelLoss. internal/s3sink: Get, List (fakes3 GetObject). internal/config: ZZ_DATA_BUCKET.
- cmd/zugzwang: `lambda`, `engine-run`. .github/workflows/run-engine.yml, .github/scripts/run-engine.sh. engine/Dockerfile comment.
- docs: D63-D67; analysis-plan.md (Engine sample D65 and size rule D66 replace the placeholder; D67 under Hypotheses); budget.md Z2-S4b; plan.md Z2 step 4; CLAUDE.md Commands; METRICS.md.

## Deviations from brief
- qt-run-engine-trap: CI had no shellcheck step, so one was added. run-month.sh and run-glue.sh set no trap, so unchanged. While reproducing with non-executable stubs, the real `aws s3api list-buckets` ran twice locally (read-only; both failed InvalidAccessKeyId), against the no-aws rule.
- aws-lambda-go v1.54.0 (v1.55 needs Go 1.26) and service/lambda v1.118.3 (v1.119 bumps the SDK core); D63.
- The plan has one new resource the brief did not list, aws_ecr_lifecycle_policy.engine (keep 3); the zz-engine role's description changes in place. A repository pull policy failed the plan job's Access Analyzer lint (no Resource element), so the pull moved to the role (D63).
- Additions: <mode>/select.json so a rerun does not select again; check never resumes; the workflow refuses 2026-11 and the binary needs -allow-holdout (D23); g charges skipped losses' time to labelled ones (D64).
- The first `gh pr create` picked up a stale /tmp/zz-pr-body.md from the S4a session; the body was replaced a minute later.

## Checks
- `make check`: exit 0; lint pass; go test -race: 281 tests and subtests passed, 0 failed (go test -json); spark-check: ruff pass, pytest 46 passed. `go test -race -count=3 ./internal/enginerun`: pass.
- `make engine-check`: pass. `terraform fmt` and `validate` (infra/main): pass.
- Preflight, plan job run 48303395699: no "is denied access"; ConcurrentExecutions 10, UnreservedConcurrentExecutions 10, quota "Concurrent executions" 10.0 (no function-memory quota listed); ECR: zz-parser only. Default concurrency stays 8 (8 + 2 = 10). METRICS.md rows dated 2026-12-09.
- CI on PR #14 (run 48485171686 and its CI run): go, spark, engine, terraform check and plan pass. Plan: 5 to add (ECR zz-engine and its lifecycle policy, log group, function), 2 in place (zz-engine role and policy), zz-parse task definition replaced (new parser image tag, D45). The first plan failed the IAM lint (fixed, D63).

## Not verified
- CreateFunction on this account (the first apply is the real check, D63); the REPORT line on real Lambda and whether Billed Duration includes init for images; part reads within 1,769 MB (the probe's max_memory_used shows it); the OIDC token-file refresh over hours; the buildx flags in the apply job.
## Open issues and questions
- No test covers TLS inside the engine image (engine/Dockerfile): `check` mode reads fixture Parquet on the runner, so only a real Lambda run reaches S3.
- Where the Spark month job runs (D57): options A Fargate Spark local, B ECS cluster, C wait for AWS; undecided. Blocked on it: join labels into the month analysis and run the loss-type family (D54, D67).
- internal/enginerun/dispatch.go invokeOnce: a failed invocation's billing counts in the run but is not stored, so a rerun's month total misses it; the breaker stops up to 8 x 1,555 GB-s below 160,000 (D64).
- internal/labels/replay.go replayMu: drop only after Go 1.25 and a corentings/chess release that fixes the races (D61). AWS denies Glue CreateJob (case 179661965000557). Graviton waits for the provider (D52). A --days Glue run replaces results/month=M/ (D53).
- Month parse: no retry or resume (D50), bottleneck unmeasured (D49); a run past 6 hours needs run-month with task_id; cancelling run-month or run-glue does not stop the AWS run. Monthly budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- internal/parquetout/parquetout.go Commit swap window; internal/parse/parse.go writeStats; duplicate games in one input not removed; internal/history/normalize.go unlisted Chess.com Termination fails; CI spark job has no layer cache; Pyright cannot resolve pyspark or pytest.
## Suggested next session
After Ryan's check, probe and sample runs: record the three _engine_stats.json in METRICS.md; then the Spark platform decision (D57) and the labels join.
