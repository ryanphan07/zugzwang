# Status
Last session: 2026-12-01, Z2-S1d (z2-s01d-fix-glue-policy)

## Phase & state
Z1 done; Z2 started. Terraform for the AWS foundation is written and validated; nothing is applied until Ryan runs bootstrap and approves aws-apply.
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x] (PR #3 merged 2026-12-01)  Chess.com OAuth applied [x] (awaiting approval)
Z2: S1 Terraform foundation [~] (this PR)  S2 discovery month on Glue [ ]  S3 engine checks on Lambda [ ]  S4 holdout confirmation [ ]

## Done this session
- infra/bootstrap (D37): state bucket (S3 native locking), GitHub OIDC provider, zz-plan, zz-apply, zz-workload-boundary; README with Ryan's commands; lock file.
- infra/main (D38): zz-data-* and zz-glue-* buckets with expiring tmp/log/Athena prefixes, ECR zz-parser, VPC over 2 AZs without NAT plus S3 gateway endpoint, roles zz-glue and zz-engine (unused), budget zz-credits-monthly; lock file.
- .github/workflows/terraform.yml (D39): fmt/validate on both roots, read-only plan to the job summary with the account ID masked, gated apply on main.
- spark/zugzwang/estimate.py (D42): sums in exact decimal; CI showed reruns differing in the 15th digit. New test: same result under three partitionings.
- docs/budget.md priced; decisions D37-D42; README Infrastructure section and status line; CLAUDE.md Current phase now Z2.
- Resolved: personal history may include 2026-11 (D41); the bullet-and-blitz question closed when the plan merged as written (PR #3).

- Z2-S1b (D43): region moved to us-east-2 (an org SCP denies s3:CreateBucket in the other two US regions tried); literals in versions.tf backend, workflow, README, s3.tf comment, budget.md; variables default us-east-2. Z2-S2's planned D43-D45 are now D44-D46.
- Z2-S1c (D44): OIDC trust conditions use the immutable subject prefix (variable github_subject_prefix); `github_repo` removed; README section added. Z2-S2's planned D44-D46 are now D45-D47.
- Z2-S1d: first apply failed (run 46798063454): PutRolePolicy 400 MalformedPolicyDocument on zz-glue. Cause: infra/main/iam.tf built ARNs as `arn:<partition>:<region>:<account>:...` with no service segment (Glue catalog/database/table and CloudWatch log-group resources, also in the zz-engine policy). Fixed with `logs_arn` and `glue_cat_arn` locals that include the service. Same resources and actions, no scope change, so no decision. Reviewed every other policy document in infra/main by hand: S3 ARNs come from bucket attributes, trust documents are fine; no other ARN literals. aws accessanalyzer not run (no credentials).

## Deviations from brief
- Budgets cannot alarm on credits and the provider has no custom period, so the brief's fallback is used: a monthly USD budget on gross usage (credits excluded), 25/50/75% actual plus 100% forecast (D38).
- The alarm email is a GitHub secret (ZZ_ALARM_EMAIL), not a variable, to keep it out of public logs.
- Glue 6.1 (Spark 4.1.3, Python 3.14) now appears on the add-job and support-policy pages; 6.0 is still the default and matches D31, so D31 stands (D40) and the choice is an open question rather than a stop.
- Fixed the flaky spark job (D42), outside the brief: CLAUDE.md requires fixing a CI failure's root cause.
- D41's guard was not added (the only Spark job runs on personal Parquet by design; see Open issues). No local terraform plan: no AWS credentials in this session.

## Checks
- `make check`: lint pass; `go test -race -count=1 -v ./...`: 47 top-level tests, 196 including subtests, 0 fail; spark-check ruff pass, pytest 36 passed (the new partitioning test failed before the D42 fix).
- Terraform 1.17.2, AWS provider 6.74.x: fmt -check pass; validate pass on both roots. actionlint 1.7.12: pass (no shellcheck, so run: scripts unchecked). CI: see the PR checks.

## Not verified
- us-east-2 prices in docs/budget.md were not re-read (search could not confirm); recheck. Ryan: git pull, `cd infra/bootstrap && terraform apply` (2-resource trust update), re-run the plan job.
- Bootstrap apply; the plan job (fails at "Require bootstrap outputs" until the GitHub variables exist); the first apply, including whether zz-apply's permissions suffice; the budget email confirmation.

## Open issues and questions
- Planning: Glue 6.0 (matches local Spark today) or 6.1 (newest, Spark 4.1.3, Python 3.14) for the discovery month (D40). Decide before Z2-S2.
- Ryan's steps said "IAM Identity Center or IAM user": Identity Center needs AWS Organizations, and joining Organizations upgrades a free-plan account to the paid plan. Use an IAM user.
- D41 guard: the population estimator entry point (not yet written) must refuse inputs under data/personal/. The monthly budget misses a slow multi-month burn (D38).
- internal/parquetout/parquetout.go:86: a crash during the output swap leaves partial output until a rerun; internal/parse/parse.go writeStats has the same window for _parse_stats.json. Duplicate games within one input are not removed.
- internal/history/normalize.go: a Chess.com Termination wording not in the list fails as a parse error (0 such games in 5612).
- CI's spark job builds the image from scratch every run (no layer cache). LSP: Pyright cannot resolve pyspark or pytest (no host venv); `make spark-check` is the gate.

## Suggested next session
After bootstrap and the first apply: Z2-S2 discovery month on Glue (Opus), once the Glue 6.0/6.1 question is answered.
