# Status
Last session: 2026-12-02, quick task (qt-raise-parse-cap)

## Phase & state
Z2 in progress. Z2-S2: 1-day run done, full month pending.
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x]  Chess.com OAuth applied [x] (awaiting approval)
Z2: S1 Terraform foundation [x] (PRs #6, #7)  S2 month parse on ECS [~] (PR #8; full month pending)  S3 Glue + Athena [ ]  S4 engine checks [ ]  S5 holdout [ ]

## Done this session
- cmd/zugzwang/main.go, run-month.yml comment: streaming cap 12 h to 20 h (D49).
- docs/budget.md: Fargate, IPv4 and total rows at the 20 h cap. docs/decisions.md: D49. docs/resume_log.md: entry.
- METRICS.md: 1-day run of 2026-10 (workflow run 47002097652; checked with `gh run view`: success, task exit 0). Resolves "nothing on AWS verified" for apply, image push, secrets and the 1-day run.

## Deviations from brief
- No test or internal/parse comment named 12 hours; only main.go and run-month.yml changed.
- METRICS.md counts and times are as given in the brief; the session did not read _parse_stats.json. Rows are dated 2026-12-02 (the run's GitHub timestamp is 2026-12-03 UTC).

## Checks
- `make check`: exit 0; lint pass; `go test -race ./...` all packages ok (results cached; no test counts taken), spark-check ruff pass, pytest 36 passed (/tmp/zz-check.txt).

## Not verified
- The full-month run, its D47 gate, and a task running longer than one zz-apply session or one GitHub job.
- The new image push (happens in this PR's main apply). Fargate us-east-2 prices against AWS's own Ohio table. Whether Lichess's Games column counts every game (D47).

## Open issues and questions
- The full month is expected to take about 13 to 14 hours (scaled from the 1-day rate to Lichess's published game count), past GitHub's 6-hour job limit: rerun run-month with task_id each time. Cancelling the workflow does not stop the task.\n- The parse bottleneck (download or parser) is unmeasured (D49). A dropped connection loses the whole run: there is no resume.
- A failed S3 run leaves a prefix without _SUCCESS; Z2-S3's Glue job must require it (D45).
- Planning: Glue 6.0 or 6.1 (D40), before Z2-S3; D41 estimator guard due in Z2-S3; the monthly budget misses a slow burn (D38).
- internal/parquetout/parquetout.go:86 (local swap crash window) and internal/parse/parse.go writeStats: unchanged. Duplicate games within one input are not removed.
- internal/history/normalize.go: an unlisted Chess.com Termination wording fails as a parse error. CI's spark job has no layer cache; Pyright cannot resolve pyspark or pytest.

## Suggested next session
Run the full month (Ryan's steps in the PR); once it exits 0 and the D47 gate passes, Z2-S3 Glue + Athena (Opus), after deciding Glue 6.0 or 6.1.
