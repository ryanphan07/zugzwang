# Zugzwang

Chess tilt research and a live session coach: Spark over Lichess's open game database measures whether players score below their rating-expected result after losses, which kinds of losses do it (blunders, time trouble, cheeky openings and traps, "humiliation"), and when to stop. Players who sign in with Lichess get a personal tilt profile and a session page of actual against predicted score. Go services, Kafka, PostgreSQL, S3 + Parquet, PySpark on AWS Glue, Stockfish on AWS Lambda, all on AWS through Terraform. Resume project for Ryan Phan (new-grad SWE / data eng). Planning runs in Gemini (docs/planner.md) and another model reviews each PR (docs/reviewer.md, D81); this file is what a build session needs to work in the repo. The plan of record is `docs/plan.md`.

## Every session
Context is cleared after every session. Anything not written into the repo is lost, so write it down.
1. Read `docs/STATUS.md` (where things stand). Then list the decision titles with `grep '^## D' docs/decisions.md` and read only the entries the brief names or whose title covers what you are changing, for example `sed -n '/^## D60 /,/^## D61 /p' docs/decisions.md`. Never read the whole file (D81).
2. The brief is a file under `.briefs/` or pasted by Ryan. Do that task only.

## Git and CI
- Claude Code never merges PRs, never pushes to main and never force-pushes; Ryan merges after review. If a check fails for an infrastructure reason, re-run it or push an empty commit.
- Every PR also runs pr-guard (`.github/pr-guard.json`): append-only files stay append-only, deny rules stay, and the number of tests never falls. `wf merge` is Ryan's; never run it.
- main is protected: all changes go through a PR. Branch names: `z<phase>-s<NN>-<slug>` (for example `z1-s01-scaffold`) or `qt-<slug>` for a quick task.

## Current phase
Z2 (AWS, the full-month finding and engine checks) is done (docs/findings.md). Z1 (parser, analysis plan, local PySpark, history readers) is done. Z2-S1 adds Terraform under infra/ (D37-D39): infra/bootstrap is applied once by Ryan; infra/main is planned on PRs and applied by CI after Ryan approves the aws-apply environment. The AWS rules below apply from now on.
Z3 is built and the live host is on by default (`live_host_enabled`, D132): sign-in with Lichess, Postgres and profile pages (Z3-S1, D78-D80), the Kafka stream, tracker and Lichess follower, and the session coach page (Z3-S2, D84).
Later phases (docs/plan.md): Z2 AWS, the full-month finding and engine checks on Lambda; Z3 the live lane (sign-in, Kafka, session coach); Z4 load tests, launch and write-up.
Not in scope: nudges (D84), any frontend beyond Go templates (D12). Stockfish is in scope from Z2-S4a (D58).

## Data and account rules (hard requirements)
- Population data is Lichess's open database (CC0). Never download a full monthly file in a session: use `make sample` (bounded by days, streamed, stops early) or committed fixtures. Raw downloads live under `data/`, which is git-ignored; never commit anything under it.
- Fixtures are small and committed under `testdata/`. Lichess fixtures may be real CC0 games with player names replaced by synthetic ones; Chess.com fixtures are synthetic, built to match its documented JSON and PGN shape. Never commit real Chess.com game data.
- Personal data (D10): a personal profile exists only for a player who signed in. The only real accounts you may read are Ryan's own: Chess.com `idkanamechess` and Lichess `BobbyFisher12`, through make targets only. Never look up, store or print another named player's games, ratings or results outside an aggregate. Population outputs are aggregates; no output, page or log names a player.
- API etiquette (D2, D11): every call to Chess.com or Lichess goes through `internal/sources`, one request at a time, with a User-Agent naming the project and the contact email from `ZZ_CONTACT_EMAIL`. On a 429, wait 60 seconds before the next request; never retry in parallel. Never call undocumented endpoints. Tests and CI never call either API; they use recorded fixtures.
- Every page and the README say Zugzwang is not affiliated with Chess.com or Lichess (D10).
- Nudges come only between games, never while a game is in progress (D10).
- Secrets (OAuth client secrets, user tokens, the ntfy topic, AWS credentials) live in `.env` (git-ignored) or, on AWS, in SSM Parameter Store. Never print, log or commit them. Logs carry counts, IDs, durations and hashes, never tokens.

## AWS rules (from Z2 on)
- The account is on the AWS free plan (D8). Every resource is in Terraform; nothing is created by hand or by the CLI.
- Never run `terraform apply`, `terraform destroy`, or any `aws` command that creates, changes or deletes a resource. You may run `terraform fmt`, `validate` and `plan`. Applies run in GitHub Actions after Ryan approves the environment.
- Never read `~/.aws/` or print credentials.
- No resource that costs money unless `docs/budget.md` lists it with an estimate. Never add a NAT gateway, MSK, EKS, EMR, Kinesis or RDS without a decisions entry that supersedes D4, D5 or D7.

## Stack
Go 1.27 (services, parser, CLI), PostgreSQL (Docker locally; on the main EC2 host on AWS, D7), Kafka in KRaft mode (from Z3, D4), Parquet on S3, PySpark (local in Docker in Z1, AWS Glue 6.1 from Z2, D5, D51) with uv for the Python side, Stockfish on AWS Lambda (Z2, D6), Terraform, GitHub Actions, Prometheus + Grafana, k6. Pages are Go templates with Server-Sent Events, no frontend framework (D12). Nudges go to the live page and ntfy (D13).

## Commands
```
make lint            # gofmt check + go vet + .github/scripts/holdout-test.sh (its gate and chain parts need jq; CI always runs them)
make test            # go test -race ./...
make check           # lint, test, spark-check; the gate before every commit (needs Docker, with host networking for internal/backup's tests); starts compose Postgres and Kafka for the database and stream tests, which plain make test skips
make serve           # the site on ZZ_LISTEN with compose Postgres and Kafka (D78-D80); also sends followed players' finished Lichess games to Kafka (D84, D103); needs ZZ_TOKEN_KEY, ZZ_CONTACT_EMAIL, ZZ_PLAYER_SALT; Ryan signs in, a session never does
zugzwang serve -metrics-port p   # also the site's metrics on 127.0.0.1 (D128)
make stream-up       # starts compose Kafka and Postgres
make tracker         # stream-up and build, then zugzwang tracker: scores games from the Kafka topic into Postgres until Ctrl-C
zugzwang replay-games -in <parquet dir> -user <Lichess ID> [-site lichess|chesscom]   # sends a signed-in player's own games to the topic
zugzwang loadgen -out <dir> -players n -games n -seed n   # synthetic players' games for the load test (D92)
zugzwang replay -in <loadgen dir> -rate n -duration d -out <dir>   # replays them into a tracker it starts; 0 is as fast as possible; removes its database's users
make load-smoke      # a short replay in its own database, only to show that the tool works; leaves Postgres and Kafka running
ZZ_DATABASE_URL=... go run ./cmd/signups   # first sign-ins per UTC day and in total, accounts and following now; environment only, never migrates (D108)
zugzwang signups   # what go run ./cmd/signups prints; reads ZZ_DATABASE_URL (.env too), never migrates; the image's way on the live host (D131)
make tilt-golden     # rewrite testdata/golden/tilt_sessions.json from sessions.py (D80); go test ./internal/tilt -update rewrites only its inputs, without Spark
go run ./cmd/findingschart   # rewrites docs/img/findings.svg from METRICS.md and docs/findings.md (D130)
make sample MONTH=YYYY-MM [DAYS=3]     # first n days of a Lichess monthly file into data/raw/ (needs ZZ_CONTACT_EMAIL); refuses the holdout month (D23)
make parse IN=<pgn|pgn.zst> OUT=<dir>   # one Parquet row per player-game; replaces OUT's part files (needs ZZ_PLAYER_SALT); fails on >1% parse errors (D27)
make spark-check     # build the Spark image (Glue 6.1's Spark and Python, D51); ruff and pytest in it
docker run --rm -e ZZ_SIM_REPORT=1 -v "$PWD":/repo:ro -w /repo/spark zugzwang-spark python -m pytest -q -s tests/test_no_tilt_bias.py -k report   # after make spark-check: the full simulation of the estimator's bias on synthetic players (D83)
ZZ_SIM_REPORT=1 go test -count=1 -run TestProfileBiasReport -v ./internal/tilt   # the profile's streak numbers against a known truth, on synthetic players
docker run --rm -e ZZ_SIM_REPORT=1 -v "$PWD":/repo:ro -w /repo/spark zugzwang-spark python -m pytest -q -s tests/test_spread.py -k report   # the full simulation of the spread between players (the spread job is not used, D120); add e.g. -k "report and none" for one world (none, form, fixed, all, few, fifth)
make spark-local IN=<parquet dir> OUT=<dir>   # sessions job in Docker: OUT/player_games and OUT/summary.json (counts only)
make my-history [SITE=chesscom|lichess]   # Ryan's two accounts only, into data/personal/<site>/parquet (D33, D34); needs ZZ_CONTACT_EMAIL, ZZ_PLAYER_SALT, ZZ_CHESSCOM_USER, ZZ_LICHESS_USER
make reconcile IN=<parse OUT dir> MONTH=YYYY-MM   # parser games per UTCDate vs Hugging Face; footer and range reads only, 200 MB cap; exits 1 on a mismatch (D35)
make engine-image    # labeler + pinned Stockfish 19 image, engine/Dockerfile (D59)
make label IN=<parquet dir> OUT=<dir under data/> [LIMIT=n] [SITE=chesscom|lichess]   # blunder/humiliation labels and OUT/_label_stats.json (D60); SITE keeps that account's own losses (D62)
make engine-check    # real Stockfish on the fixture losses, twice; byte-identical and equal to testdata/golden/engine_labels.json (UPDATE=1 rewrites)
zugzwang engine-run -mode check|probe|sample -month YYYY-MM -bucket <zz-data-*> [-concurrency n]   # Lambda fan-out (D64); runs only from the run-engine workflow (and run-holdout, which adds -holdout, D77)
gh workflow run run-engine.yml -f mode=check|probe|sample -f month=YYYY-MM   # Ryan approves aws-apply; a rerun resumes from the S3 shards
cd infra/main && terraform init -backend=false -lockfile=readonly && terraform test   # the live host's switch and settings with mocked providers, no credentials (D104); CI runs it in terraform.yml's check job; `terraform test` also runs in infra/bootstrap
make play-check      # starts serve and tracker, watches three real games go through and stops what it started (Ryan only: he signs in and plays) (D112)
bash monitoring/check.sh   # promtool on Prometheus's config, the alarms and their tests, amtool on Alertmanager's config (needs Docker; CI runs it)
make live-prepare PROFILE=<name> [DRY_RUN=1]   # Ryan's terminal only, never a session's (D129)
make live-numbers PROFILE=<name>   # Ryan's terminal only, never a session's: METRICS.md rows from the live host into data/live-numbers/ (D139)
make live-check URL=https://<address>   # looks at the live site; signs nobody in
make live-rebuild-check   # the live containers and a restore from a copy of the repo, no AWS
make restore-drill   # invented players, dumped as the backup task dumps them, restored into a second compose database and compared (CI runs it in the Go job)
scripts/restore.sh <file.dump | s3://bucket/db/name.dump>   # restores a backup into the userless database ZZ_DATABASE_URL names (docs/live-host.md)
bash loadtest/both/run.sh   # the combined load test (docs/load-test.md); run it through the load workflow (load.yml), not on the laptop
bash loadtest/site/run.sh   # the site's load test alone (D97)
make spark-task-check   # the zz-spark Fargate image (spark/Dockerfile --target task): tests/test_task.py with no network, S3A required (D69)
gh workflow run run-spark.yml -f month=YYYY-MM [-f job=month|family] [-f days=n | -f overwrite=true] [-f task_id=<id>]   # month Spark job on one Fargate task (D68-D71); days writes results/smoke/..., a full run refuses a non-empty results/month=M/ without overwrite; job=family (no days) runs the loss-type family on the finished month and the engine labels, writes results/month=M/loss_type_family.json and prints it with H1/H2 (D73-D75); Ryan approves aws-apply; never while run-month runs (6 vCPU quota); 10-hour cap
gh workflow run run-holdout.yml -f stage=parse|analyze|family|confirm   # the only path for 2026-11 (D76): parse starts the task and ends; analyze runs the engine sample, month, family and confirm jobs and prints the confirmation table; family and confirm are for recovery; Ryan approves aws-apply
go test ./internal/... -update          # rewrite testdata/golden/ and testdata/parquet/fixtures/; every internal test package imports internal/testflag
```
`make sample` and `make parse` read `.env` through `internal/config`; variables already set win.
`make parse` also writes OUT/_parse_stats.json (counts and games per UTCDate), which `make reconcile` reads.

## Burst plan
One session per brief; the brief decides scope. Phases map to Tab 1 of Ryan's job-search plan: Z1 Burst 2, Z2 Burst 3, Z3 Burst 4, Z4 Burst 5.
- Z1: S1 Lichess sample and parser; S2 analysis plan and local PySpark; S3 Chess.com and Lichess history readers, Hugging Face count reconciliation, dry run on a few days of games and on Ryan's history.
- Z2: foundation Terraform; month parse on ECS Fargate to S3 (D45); discovery month on Glue and Athena; engine checks on Lambda; holdout confirmation.
- Z3: sign-in and profiles; stream and session tracker; Chess.com delay test; deploy.
- Z4: replay and load tests; launch; wrap-up and teardown.

## Conventions
- Layout: `cmd/<binary>/` holds thin mains; logic lives in `internal/<package>/` and is testable without network, Docker or AWS. Python (PySpark jobs) lives in `spark/` with its own `pyproject.toml`.
- Every new behavior gets a test. Table-driven Go tests; golden files for parser output under `testdata/`. Parser fixtures cover edge cases deliberately (no clocks, abandoned games, variants, bots, odd headers, both sites' formats).
- Concurrency is bounded and cancellable: every goroutine has an owner, every loop watches `context.Context`, and `go test -race` passes.
- Ingestion is idempotent: re-running on the same input adds 0 rows (the game key design goes in decisions.md).
- Config comes from env through `internal/config`, never hardcoded. `.env.example` lists every variable with a safe default.
- Small diffs. Prefer the standard library and boring, widely used modules; justify any new dependency in decisions.md.

## Workflow rules
- Commit only after `make check` exits 0, chained with `&&`; never chain a commit after tests with `;`.
- If a permission check or the auto mode classifier denies a tool call, do not make the same change by another route (another tool, split edits, a script). Stop that change, record what was denied and why it was needed under Deviations from brief, and continue only with work that does not depend on it.

## Tooling
- If RTK is installed (`command -v rtk`), it rewrites Bash commands to compress their output; when you need full output (a failing test, a file:line for STATUS.md Open issues), rerun with `rtk bypass <cmd>`. If it is not installed, run commands directly. Never use any tool to reach paths the deny rules block.
- LSP (gopls) diagnostics are hints; `make check` is the gate. Don't change code only to satisfy a diagnostic `make check` doesn't report; list notable ones under Open issues.
- Skills never override this file. Tests, the data and account rules, the AWS rules, the STATUS.md format and the stop-and-ask triggers win over any skill's guidance. Don't add tool-branded markers to code; record deferred shortcuts under Deviations from brief or Open issues in STATUS.md.

## Token hygiene
Every session draws on a plan's usage limit, so keep context small (D22).
- Read what the brief names first. Find code with Grep and read line ranges of large files; don't read whole files you only need a function from.
- Never read `data/`, Parquet files, or whole fixture and golden files unless a test about them fails.
- Don't re-read or print a file you just wrote or edited; the edit tool already confirmed it.
- Keep command output short: run `make check 2>&1 | tail -n 40`. When a test fails, rerun only that package or test (`go test -race -run <Test> ./internal/<pkg>`) and read its full output then.
- Send long output (real-data runs, logs, CI watches) to a file under /tmp, then read its tail or grep it.
- Stay inside the brief: don't explore or refactor code the task doesn't touch.

## Compact instructions
When compacting, keep the brief's goal, branch and acceptance criteria; the files changed so far; the last `make check` result; and the deviations, measured numbers and open issues STATUS.md will need. Drop file contents and command output already acted on.

## Resume log
`docs/resume_log.md` feeds Ryan's experience bank, which lives in a separate job-search project that cannot see this repo. It is append-only: never edit or delete an old entry.
- Add one entry per session that shipped something working end to end or recorded a measured result. Skip refactor-only, docs-only, tooling-only and failed sessions.
- Format: `## <YYYY-MM-DD> — <branch>`, then four lines: **Built:** what now works (1-2 lines). **How:** languages, libraries, services and techniques actually used. **Measured:** the METRICS.md rows added this session, named by date and metric, or "none"; never restate a number here. **Unverified:** what still needs a real run or Ryan's check, or "none".
- Facts only, each checkable in this repo. No resume phrasing, adjectives or impact claims.

## Session rules

### Briefs and deviations
- Session briefs are written by a planner that reads a snapshot of main, not your branch or Ryan's machine. File names, paths, and helper names in a brief may still be wrong.
- `.github/pr-guard.json` lists protected files. A hook blocks editing them unless the brief's `Protected files allowed:` line names them. If the task needs one the brief does not allow, leave it, record it under Deviations from brief and do the rest. Never edit a protected file through Bash.
- For factual mismatches, adapt minimally and record each one under "Deviations from brief" in docs/STATUS.md.
- Stop and ask (end the session without opening a PR and state the question) only if:
  1. the brief doesn't answer a design question;
  2. a change would alter a stored schema (Parquet, Postgres, Kafka message), an HTTP route shape, or a make-target interface beyond what the brief specifies;
  3. you would delete files the brief didn't mention;
  4. a change would touch .claude/settings.json, the data and account rules, the AWS rules, or the pre-registered analysis plan (`docs/analysis-plan.md`, once committed) beyond what the brief specifies;
  5. the acceptance criteria can't be met as written;
  6. the brief conflicts with a decision in docs/decisions.md or with a constraint recorded in docs/STATUS.md (choosing a different task than Suggested next session is not a conflict), or expands scope beyond the current phase, unless the brief explicitly says it supersedes that decision or expands scope.
- Otherwise, don't wait for plan approval: state a plan in 10 lines or fewer and proceed.
- When docs and code disagree, the code and test runs win. Fix the doc.

### Pre-registration
- `docs/analysis-plan.md` fixes definitions, hypotheses, thresholds and the holdout month before any full-month run. Once Ryan approves it, it changes only through a new decisions entry that says what changed and why, written before the run it affects. Never tune a threshold after seeing a full-month or holdout result.

### Testing
- Mock only external boundaries (Chess.com and Lichess HTTP, AWS, Stockfish, ntfy). Never mock the logic under test. HTTP sources are tested against `httptest` servers that replay recorded fixtures.

### Session end (in this order)
1. Stop any containers or processes you started.
2. Overwrite docs/STATUS.md in the format below.
3. Append new decisions to docs/decisions.md. If the session qualifies, append its entry to docs/resume_log.md (see Resume log).
4. Run `make check`, then create a branch, commit, push, and open a PR with gh. If the brief says to update an existing PR, push to that PR's branch instead of opening a new one. Every PR body includes a "How this works" section: at most 15 lines per part, with the data flow in 2-3 lines, the key functions as file:line with one line each on what and why, and the 3-5 lines Ryan should be able to walk through in an interview.
Run the end-of-session git and gh steps as separate commands (git switch -c, git add, git commit, git push, gh pr create), never chained with && or ;. If a command is denied, stop and report it; do not retry it another way.
   Write the PR body to a file under /tmp with the Write tool and run `gh pr create --title "..." --body-file <that file>`; never build a command with command substitution or a heredoc.
5. After gh pr create, run `gh pr checks <PR number> --watch --interval 30 > /tmp/zz-checks.txt 2>&1`, then read the result with `tail -n 15 /tmp/zz-checks.txt` (watching in the foreground floods the context with repeated status frames). If any job fails, read its log with `gh run view <run id> --log-failed`, fix the root cause, commit, and push to the same branch, then watch again. Stop after 2 fix attempts and report what is still failing under Open issues in docs/STATUS.md. Never remove, skip or weaken a CI step or assertion to make CI pass.
6. End the PR body with the `Built by:` line from the launch prompt, if there is one.
7. When the session has a step for Ryan (an approval, a sign-in, a game to play, a command to run), the PR body includes the "Run in your terminal" or "Your steps" block verbatim (the same block that ends your reply).

### docs/STATUS.md format (overwrite every session, max 40 lines)
Sections, in this order:
- Phase & state (1-2 lines, plus the phase checklist)
- Done this session (grouped by file)
- Deviations from brief (or "none")
- Checks: lint, tests, each with pass/fail and count, plus any other value measured this session with its exact source
- Not verified: what Ryan should run or check
- Open issues (file:line) and open questions for planning
- Suggested next session

Done and Deviations cover this session only. Open issues and questions carry forward until resolved; when one is resolved, say so once under Done, then drop it.

### Numbers and decisions
- Measured numbers (test counts, game and row counts, runtimes, throughput, latency, cost, eval and research results) appear only in METRICS.md and the current docs/STATUS.md. Other docs, including this file, link to METRICS.md instead of stating numbers. The one exception is docs/findings.md, which may copy values from existing METRICS.md rows, each table naming its row (D82), and README.md's results table, which names its rows under it (D121).
- Cite a PR-branch commit as <sha> (PR #n).
- Every METRICS.md row has a date and commit SHA, plus the dataset month and engine version for research results. Add new rows; never edit or delete an existing row. Never round up or estimate.
- docs/decisions.md is append-only. Each entry has an ID and date in its header ("## D<n> — <YYYY-MM-DD> — <title>") and Decision / Alternative / Why / Tradeoff lines. To revise a decision, add a new entry that says "Supersedes D<n>"; never edit an old entry.

## Working with Ryan
- He must be able to explain every line in an interview. After each change, briefly explain the why and the tradeoffs.
- Claude Code implements all code. Ryan reviews every diff closely enough to explain each line, so end each session with a short explanation of the key design choices.
- His hands-on time is the scarce resource. Batch anything he must do into one "Your steps" block at the end of the reply, with exact commands and minutes estimated.

## Working agreement
- **Environment:** Ryan uses WSL Ubuntu with zsh and Docker Desktop. The repo lives in the WSL filesystem (`~/zugzwang`), not under `/mnt/c`.
- **Real runs:** reads of Ryan's own accounts and bounded Lichess samples may run in a session through make targets. Anything that needs his sign-in, his phone, an AWS approval or a chess game is his: end the reply with a "Your steps" block.
