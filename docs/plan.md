# Plan of record

The full planning doc lives in Ryan's job-search plan (Project 3: Zugzwang tab). This file is the repo's copy of what matters for building. Decisions behind each choice are in `docs/decisions.md`; measured numbers go only in `METRICS.md`.

## What it does
- **Measures tilt at scale.** Spark over Lichess's open game database asks whether players score below their rating-expected result after a losing streak or an instant requeue.
- **Finds which losses tilt.** Losses are typed as blunder, time trouble, cheeky opening or trap, humiliation, or plain (D14), and the next game after each type is compared with the next game after a plain loss.
- **Builds personal profiles** from a signed-in player's full Lichess history (and the owner's Chess.com history, D78), with an interval for each number. ~~Shrunk toward their cohort's curve when they have few games.~~ Dropped 2026-12-24.
- **Coaches the session** on a live page: after each finished Lichess game, the player's actual score next to the score their ratings predicted. It sends nothing and gives no advice to stop or go on (D84).
- **Publishes the findings** on a public page.

## Data
| Part | Lichess | Chess.com |
| --- | --- | --- |
| Population research | Monthly CC0 PGN files from database.lichess.org; Hugging Face Parquet copy as a count cross-check | None (no bulk database) |
| Personal history | After sign-in (OAuth with PKCE) | Public monthly archives of the owner's account only, on the owner's profile (D78); no Chess.com sign-in (application denied 2026-12-05) |
| Live session coach | Per-player event stream | None: ~~the owner's games, if the Z3 delay test passes~~ dropped 2026-12-24 |

Ryan's accounts (the only real accounts a session may read): Chess.com `idkanamechess`, Lichess `BobbyFisher12`.

## Architecture
Batch lane, once per month: PGN parser (Go, ECS task) → S3 Parquet by month and time control → Stockfish on Lambda for sampled losses → PySpark in Spark local mode on one Fargate task, D68 (sessions, expected scores, residuals, loss types, curves) → S3 results, Athena. ~~Cohort curves in Postgres.~~ Dropped 2026-12-24.
Live lane: Lichess event streams → ingestor (Go) → Kafka topic keyed by player → session tracker (Go, state and offsets in Postgres) → session page (reloads every 15 seconds, D84). A replayer feeds a real historical month into Kafka at a chosen speed for load tests. Go API serves profiles and findings behind CloudFront.

## Phases
Your manual minutes are per phase; sessions are Claude Code sessions, one PR each.

### Z1 — Parser and research plan (about 3 sessions; 25 min of Ryan's time)
1. Lichess parser: `make sample` streams a bounded slice of a monthly file; the Go parser (streaming zstd, worker pool) writes one Parquet row per player-game, bots dropped; golden-file tests.
2. Analysis plan and local PySpark: `docs/analysis-plan.md` committed; sessions, expected scores, residuals, requeue gaps, and the engine-free loss types (time trouble, cheeky openings); pytest on synthetic sessions.
3. Personal history and dry run: readers for Ryan's Chess.com archives and Lichess games; per-day counts reconciled against Lichess's Hugging Face copy; dry run on a few days of Lichess games and on Ryan's history (private, exploratory).
Gate: parser counts match exactly; plan committed before any full-month run. Ryan: approve the plan (15 min), submit Chess.com's OAuth application (10 min).

### Z2 — AWS, the full-scale finding and engine checks (about 5 sessions; 30 min)
1. Terraform foundation: remote state, VPC without NAT, S3, ECR, IAM, GitHub OIDC, budget alarms; plan on PR, apply on merge after approval.
2. Month parse on AWS (D45): the Go parser on ECS Fargate streams the discovery month from Lichess into Parquet on S3; count gate against Lichess's published total (D47).
3. Discovery month with stage-by-stage count reconciliation; Athena tables. Glue jobs are denied for the account and the job is off (D57); S3b runs the month Spark job in Spark local mode on one Fargate task, zz-spark, from the run-spark workflow (D68-D70), and the holdout month runs on the same platform (D70). H1, H2 and the secondary breakdowns only; the loss-type family runs once, after step 4 adds the engine types (D54).
4. Engine checks, in two sessions (D58). S4a: the Stockfish loss labeler in Go, its engine image, and seconds per labelled loss measured locally on Ryan's own losses. S4b: the same image on Lambda with a Go dispatcher on the GitHub runner (D63, D64), a probe that measures billed GB-s per labelled loss on Lambda itself, the pre-registered sampling and sample-size rules (D65-D67), and the 2026-10 population sample. S4c: a second job on the zz-spark task, `family`, joins the labels to the month's player_games and runs the loss-type family once (D73-D75).
5. Holdout confirmation (S5): the run-holdout workflow, the only one that accepts 2026-11 (D76), in two dispatches with one approval each. Evening: stage=parse starts the parse and ends. Morning: stage=analyze runs the engine sample (same N, D77) and the Spark month job in parallel, then the family job and the confirmation (results/confirmation.json), on the same task and settings as discovery (D70, D73). stage=family and stage=confirm are for recovery. Then a draft findings page.
Gate: H1, H2 and loss-type verdicts for both months in METRICS.md. Ryan: AWS account with MFA, one bootstrap command, approvals (20 min).

### Z3 — The live lane (about 4 sessions; 1 h)
1. Sign-in and profiles: Lichess sign-in for everyone, history imports, personal profiles (~~shrinking toward the cohort curves~~ dropped 2026-12-24); the owner's profile also shows their Chess.com history (D78-D80).
2. Stream: ingestor, Kafka, session tracker (internal/tilt's rules, D80), session coach page (D84); crash test (no game lost or scored twice).
3. ~~Chess.com delay test on the owner's account.~~ Dropped 2026-12-24.
4. Deploy on one EC2 host behind CloudFront; Grafana; alarms; rebuild test; runbook.
Gate: a finished Lichess game shows on the session page; from-scratch rebuild passes. Ryan: sign in with Lichess, one Lichess session with the coach page open (45 min), confirm the alarm email.

Dropped 2026-12-24, for good: population curves on profiles, the run on real data of the job for the spread between players (D98), and the Chess.com delay test. The spread job, `cmd/chessdelay` and their tests stay in the repository, not used.

### Z4 — Load, launch and write-up (about 3 sessions; 30 min)
1. Replay ~~a real month~~ invented games (D118) through Kafka at rising speeds until lag grows; k6 against targets set in advance; one pprof fix.
2. Launch: findings page live; drafts for Lichess's community blog, a Chess.com blog post, r/chess and r/dataisbeautiful (checked against self-promotion rules).
3. Wrap-up: README, demo recording, METRICS exported, teardown before credits run low, experience-bank block.

## Resume targets
Templates only: every bracket is filled from METRICS.md after measurement, never before.
- Built Zugzwang, a Go and Kafka service that follows signed-in chess players' games and shows each one, after every game, their score next to what their ratings predicted; deployed on AWS (ECS, EC2, S3, Lambda) with Terraform
- Processed [N]M Lichess games ([X] GB of compressed PGN) with a concurrent Go parser and PySpark on AWS Fargate, sessionizing play and scoring every game against its rating-expected result
- Tested two pre-registered tilt hypotheses with player-level bootstrap intervals on a discovery month and a held-out month: [finding] (95% CI [a, b])
- Classified [N]k losses as blunders, time trouble, traps or drawn-out "humiliation" with Stockfish fanned out on AWS Lambda, and found [type] cost the most in the next game
- Replayed a month of real games through Kafka at [N]x speed ([N]k events/s, max lag [X] s), keying by player so each consumer owns its players' session state
- Load-tested the Go API with k6 at [N] requests/s (p95 [X] ms); [N] players signed in during the launch window
