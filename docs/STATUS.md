# Status
Last session: 2026-12-02, Z2-S2 (z2-s02-parse-on-aws)

## Phase & state
Z2 in progress. Month parse on AWS is written and tested locally against fakes; nothing new is applied. Z2 is now five sessions (D45).
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x]  Chess.com OAuth applied [x] (awaiting approval)
Z2: S1 Terraform foundation [x] (PRs #6, #7)  S2 month parse on ECS [~] (this PR; runs pending)  S3 Glue + Athena [ ]  S4 engine checks [ ]  S5 holdout [ ]

## Done this session
- Count gate: no Hugging Face month after 2025-09; Lichess publishes a 2026-10 count: D47, METRICS.md (one-GET scratch program deleted).
- internal/sample: OpenURL/Stream (URL input, zstd as it arrives, -days cutoff, holdout always refused, URL must be a standard monthly file); copyUntil shares the cutter.
- internal/s3sink (+ fakes3): Store (Put, Clear), PutFile uploads then deletes local (aws-sdk-go-v2, D45); parquetout.NewStreaming publishes each part as it closes. internal/parse: ToStore (clear prefix, stream parts, _parse_stats.json with bytes_streamed and wall_time_s, _SUCCESS last); ReaderToDir. cmd/zugzwang parse: URL -in, s3:// -out, -days, 12 h cap.
- Dockerfile, .dockerignore (Go sources only). infra/main ecs.tf (cluster zz, task def zz-parse, roles zz-parse/zz-parse-exec, SG, log group 14 d, PassRole precondition), ssm.tf (write-only placeholders), variable parser_image_tag, outputs.
- infra/bootstrap/roles.tf: boundary allows ssm:GetParameters on parameter/zz/* (D48, Ryan chose this when asked).
- terraform.yml: parser paths trigger; image tag from the last parser commit; apply job requires bootstrap outputs, pushes the image after apply; plan job runs .github/scripts/iam-lint.sh. run-month.yml + .github/scripts/run-month.sh (D46). Docs: D45-D48, budget.md (ECS task priced), plan.md Z2 list, README, CLAUDE.md burst plan, resume log.

## Deviations from brief
- Boundary widened (D48), though the brief listed it as out of scope: without ssm:GetParameters the execution role could not read the secrets. Asked Ryan; he chose to widen it.
- Ephemeral storage is the free 20 GB (the brief's 100 GB was a maximum; disk holds one part); task role adds s3:AbortMultipartUpload. URL tests compress the committed PGN fixtures at test time (no new .zst fixture).
- No per-day count exists for a partial run (D47): the 1-day run is recorded as it is.
- actionlint was not run: installing it was denied by the permission classifier; workflows are unchecked locally (scripts' check logic was exercised by hand, `bash -n` passes).

## Checks
- `make check`: lint pass; `go test -race -count=1 -v ./...`: 60 top-level tests, 242 including subtests, 0 fail; spark-check ruff pass, pytest 36 passed.
- Terraform 1.17.2: fmt -check pass, validate pass on bootstrap and main; `docker build` passes and the image refuses 2026-11 before any request. Count gate: Lichess publishes 95395628 games for 2026-10; Hugging Face months 2025-10..2026-10: 0 (METRICS.md).
- CI on PR #8 (b156455): go, spark, check x2, plan pass; plan 10 to add, 0 change; Access Analyzer lint ran (no AccessDenied, no ERROR; findings table in the job summary). First push failed the plan job: empty image tag (step ran in infra/main), fixed.

## Not verified
- Anything on AWS: bootstrap re-apply (D48), main apply, image push, SSM values, the 1-day and full-month runs. Ryan: read the IAM lint table in the plan job summary for warnings.
- Fargate us-east-2 prices (third-party tables matching AWS's N. Virginia rates; AWS's Ohio table not read). Whether Lichess's Games column counts every game in the file (D47).

## Open issues and questions
- The full month may exceed GitHub's 6-hour job limit (day 1 streamed at a slow rate from Ryan's laptop); then rerun run-month with task_id. Cancelling the workflow does not stop the task.
- A failed S3 run leaves a prefix without _SUCCESS; Z2-S3's Glue job must require it (D45).
- Planning: Glue 6.0 or 6.1 (D40), before Z2-S3; D41 estimator guard due in Z2-S3; the monthly budget misses a slow burn (D38).
- internal/parquetout/parquetout.go:86 (local swap crash window) and internal/parse/parse.go writeStats: unchanged. Duplicate games within one input are not removed.
- internal/history/normalize.go: an unlisted Chess.com Termination wording fails as a parse error. CI's spark job has no layer cache; Pyright cannot resolve pyspark or pytest.

## Suggested next session
After the 1-day and full-month runs and the D47 gate pass: Z2-S3 Glue + Athena on parquet/month=2026-10 (Opus), once Glue 6.0/6.1 is decided.
