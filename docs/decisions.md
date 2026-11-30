# Decisions (append-only)

## D1 — 2026-11-30 — Zugzwang: tilt research plus nudges between games; proceed despite existing tilt extensions
Decision: build a research pipeline that measures tilt on Lichess's open database and a live service that gives signed-in players a personal tilt profile and nudges them between games.
Alternative: a Wikipedia edit-stream pipeline (WikiPulse) or a live lion dance troupe map (Lion Map).
Why: WikiPulse mostly repackaged trending lists that already exist; most troupes wouldn't opt in to sharing their location. Browser extensions already interrupt play after a losing streak, but with hand-picked rules. What's new here is thresholds measured from data, personal curves, the requeue signal and a breakdown of which losses tilt. The project also covers Ryan's resume gaps: AWS, Spark, Kafka, public Go, load numbers, microservices, real users.
Tradeoff: the "stop playing" idea is not new, so the research finding and the systems work carry the project, not the alert itself.

## D2 — 2026-11-30 — Population data from Lichess's open database; personal data from both sites
Decision: population curves come only from Lichess's monthly CC0 PGN files (cross-checked against Lichess's Parquet copy on Hugging Face). Personal profiles use each signed-in player's full history from Chess.com and Lichess. Every API call is sequential with a contact User-Agent and waits 60 s after a 429.
Alternative: crawl Chess.com players' archives for a population sample.
Why: Chess.com has no bulk database and asks for sequential requests; Lichess publishes every rated game. Ryan plays mainly on Chess.com, so personal profiles must support it.
Tradeoff: population results describe Lichess players; whether they hold on Chess.com is an open question (an optional later sample).

## D3 — 2026-11-30 — Go for the parser and services, PySpark for batch analysis
Decision: Go for the PGN parser, API readers, ingestor, consumers, notifier and API; PySpark for the Spark jobs.
Alternative: Python everywhere.
Why: Go is the one language Ryan has written by hand (CS 161) and has no public evidence of it; a concurrent parser and services are the strongest Go story. Spark's mainstream API is PySpark.
Tradeoff: two toolchains and two test setups.

## D4 — 2026-11-30 — Kafka self-managed in KRaft mode, one broker, on EC2 (from Z3)
Decision: one Kafka broker in KRaft mode on the main EC2 host; one topic of game results keyed by player.
Alternative: Amazon MSK or MSK Serverless; Kinesis.
Why: MSK and Kinesis are paid-plan only, and MSK Serverless bills per cluster-hour far beyond the budget (docs/budget.md). Keying by player keeps a player's games in order on one consumer.
Tradeoff: no replication; a broker loss stops the live lane until restart. Stated as a limit, and covered by "how I'd scale it" in interviews.

## D5 — 2026-11-30 — Spark on AWS Glue from Z2; local PySpark in Z1
Decision: PySpark runs locally (Docker) on a few days of games in Z1 and on AWS Glue for full months from Z2. Athena queries the results.
Alternative: EMR; Databricks Free Edition; PySpark in Docker against S3.
Why: EMR is paid-plan only; Databricks Free Edition has no custom storage locations, so it likely can't read the S3 bucket; Glue is on the free plan, serverless, and lives in the same Terraform.
Tradeoff: Glue's job model and start-up time; development stays local to keep Glue bills to full runs.

## D6 — 2026-11-30 — Stockfish on AWS Lambda for a sample of losses
Decision: Stockfish at a fixed search depth checks the last 20 moves before each loss in a random sample of population losses and in every loss of a signed-in player, fanned out on Lambda.
Alternative: engine-check every game; use the evaluations already in the data.
Why: only about 6% of Lichess games ship with evaluations, chosen by players (a skewed sample), and Chess.com accuracy exists only for reviewed games. Checking everything is far over budget.
Tradeoff: blunder and humiliation results rest on a sample; its size is set by measuring one check's cost against Lambda's free allowance (Z2) and fixed in the analysis plan.

## D7 — 2026-11-30 — One EC2 host for the live lane; Postgres on it; RDS only with extra credits
Decision: one small EC2 host runs Kafka, PostgreSQL (data on a persistent disk), Prometheus, Grafana and the Go services through ECS. The parser runs as an on-demand ECS task.
Alternative: RDS, separate hosts, Fargate per service.
Why: it keeps the whole project inside the guaranteed free-plan credits (docs/budget.md).
Tradeoff: one host's memory is shared, so every service gets a memory limit; RDS moves in only through a new decision if the extra credits are earned.

## D8 — 2026-11-30 — AWS free plan, $0 out of pocket, account created when Z2 starts
Decision: use the AWS free plan only (it cannot charge a card until upgraded). Create the account at the start of Z2; budget alarms at 25%, 50% and 75% of credits; a planned teardown before credits run out. Region us-west-2.
Alternative: the paid plan (needed for AWS Student Rewards credits); other clouds' student credits.
Why: Ryan does not want to pay out of pocket. The free plan closes the account after 6 months or when credits run out, so everything must rebuild from Terraform.
Tradeoff: no paid-plan services, no instances of xlarge or larger, and a hard end date for the live window.

## D9 — 2026-11-30 — Pre-registered analysis with a discovery month and a holdout month
Decision: `docs/analysis-plan.md` fixes definitions, two primary hypotheses (losing streaks; fast requeue after a loss), a pre-registered loss-type family, an effect-size floor and player-level bootstrap intervals before any full-month run. The same code runs once on a holdout month; only replicated findings go public.
Alternative: explore the full data and report what looks strong.
Why: with about 100 million games a month almost anything is "significant"; a fixed plan and a holdout keep the finding honest, as in GC Wrapped's evals.
Tradeoff: some interesting patterns get reported only as exploratory.

## D10 — 2026-11-30 — Personal data and conduct rules
Decision: a personal profile exists only for the signed-in player; population outputs are aggregates and never name a player; bots are excluded; nudges fire only between games; every page says Zugzwang is not affiliated with Chess.com or Lichess.
Alternative: let anyone look up any username's tilt.
Why: profiling other people without their consent is not acceptable; nudging mid-game could count as outside help; Chess.com's terms require the affiliation notice.
Tradeoff: fewer "try it on your friend" moments at launch.

## D11 — 2026-11-30 — Chess.com support: history now, sign-in after OAuth approval, live nudges only if fast enough
Decision: Ryan's own Chess.com history is read through the public API from Z1. Other players get Chess.com sign-in once the OAuth application is approved. In Z3 a delay test measures how long finished games take to appear in the public API; if most appear within 2 minutes, Chess.com players get live nudges, otherwise a report after each session.
Alternative: Lichess only.
Why: Ryan plays mainly on Chess.com. The public API documents refreshes of up to 12 hours, so live support must be measured, not assumed.
Tradeoff: the Chess.com experience may be next-morning reports, and approval timing is outside our control.

## D12 — 2026-11-30 — Pages are Go templates with Server-Sent Events
Decision: server-rendered Go templates, SSE for live nudges, a small chart library for the findings page.
Alternative: React or TypeScript frontend.
Why: no frontend framework keeps the project on its gaps (TypeScript stays a never-claim) and keeps the stack to one language for services.
Tradeoff: plainer pages.

## D13 — 2026-11-30 — Nudges on the live page and through ntfy
Decision: the notifier sends each nudge to the open live page and, if the player turned it on, to an ntfy topic.
Alternative: email; browser push.
Why: Ryan already uses ntfy (resume agent); it needs no app store or push keys.
Tradeoff: players who want phone pushes install the ntfy app.

## D14 — 2026-11-30 — Proposed loss types (final wording in the analysis plan)
Decision: blunder (one of the player's moves in the last 20 before the loss cost at least 30 points of win chance, by the engine); time trouble (lost on time, or under 10% of the starting clock at the move that cost the game); cheeky opening or trap (lost within 20 moves, mated within 15, or lost to an opening on a fixed trap list); humiliation (the opponent had a forced mate for at least 10 moves before finishing, or promoted to extra queens or underpromoted while already winning); plain otherwise. A loss can have several types.
Alternative: a single "tilt-inducing loss" flag.
Why: these are the four losses Ryan says tilt him; each is measurable from clocks, openings or engine checks.
Tradeoff: "cheeky" and "humiliation" are judgment calls; their thresholds and the trap list are fixed before any data is seen.

## D15 — 2026-11-30 — Workflow copied from GC Wrapped and Maneframe
Decision: one Claude Code session per brief from the planning chat, one branch and PR per session, docs/STATUS.md overwritten each session, append-only decisions and METRICS.md, Claude Code never merges or pushes main, a "How this works" section in every PR.
Alternative: free-form sessions.
Why: it worked on both earlier projects and keeps every result traceable to a commit.
Tradeoff: some ceremony per session.

## D16 — 2026-11-30 — Environment: WSL Ubuntu, repo in the WSL filesystem
Decision: develop in WSL Ubuntu (zsh, Docker Desktop) with the repo at `~/zugzwang`.
Alternative: native Windows PowerShell as in Maneframe.
Why: Go, Docker, Spark and Terraform tooling are Linux-first, and GC Wrapped already runs this way.
Tradeoff: files are reached from Windows through `\\wsl$`.

## D17 — 2026-11-30 — Player keys are salted hashes; usernames stop at the parser
Decision: player_key and opponent_key are hex sha256 of ZZ_PLAYER_SALT followed by the lowercased username, with nothing between them (features.PlayerKey). Usernames never reach Parquet, logs or error messages; parse errors name a game ID, a game number and a header tag, never a value. The raw sample under data/raw/ is Lichess's PGN and still holds names.
Alternative: store usernames and hash later in Spark; HMAC-SHA256.
Why: nothing downstream needs a name, so the safest place to remove it is the first step. Lowercasing matches the sites' case-insensitive usernames, so a signed-in player's history gets the same key.
Tradeoff: changing or losing the salt breaks joins with earlier output. Anyone holding the salt can test a guessed username, so the salt is a secret and keyed rows are still personal data.

## D18 — 2026-11-30 — github.com/klauspost/compress for zstd
Decision: stream zstd with github.com/klauspost/compress/zstd.
Alternative: pipe through the zstd command; cgo bindings (DataDog/zstd).
Why: Go's standard library has no public zstd package; this one is pure Go, streams, and is widely used, so builds need no system library.
Tradeoff: a third-party dependency; its newest releases need a newer Go than the project's 1.24, so it is held at v1.19.2.

## D19 — 2026-11-30 — github.com/parquet-go/parquet-go for Parquet, v0.25.1
Decision: write Parquet with parquet-go v0.25.1: zstd compression, row groups of at most 200,000 rows, part files of 1,000,000 rows, schema taken from the features.Row struct.
Alternative: Apache Arrow Go; write CSV and convert in Spark.
Why: typed generic writer, pure Go, small. v0.25.1 is the newest release that keeps go.mod at Go 1.24 (later ones require 1.24.9 or newer).
Tradeoff: an older release; it brings indirect modules (brotli, uuid, lz4, x/sys). Revisit when the Go version moves.

## D20 — 2026-11-30 — Row key is (game_id, color); a parse replaces its output directory
Decision: game_id is the 8-character suffix of the Lichess Site header and a row is keyed by (game_id, color). The parser keeps input order, writes hidden temporary files, and on success removes earlier part-*.parquet files in OUT and renames the new ones; a failed run leaves OUT unchanged. One OUT directory per input.
Alternative: append and deduplicate by key; a manifest of processed inputs.
Why: the same input gives byte-identical files, so a rerun adds 0 rows with no state to keep.
Tradeoff: duplicate games inside one input are not removed (Z1-S3 reconciliation checks counts); a crash during the final swap leaves partial output until the next run.

## D21 — 2026-11-30 — Row definitions the brief left open
Decision: speed uses Lichess's estimate base + 40 x increment (under 180 bullet, which includes UltraBullet; under 480 blitz; under 1500 rapid; otherwise classical). clock_start_s is the player's first %clk reading, clock_end_s the last, min_clock_fraction the lowest reading over the start, moves_under_10pct the moves ending strictly under 10% of the start; all null or 0 for a player who never moved. A game with no moves or any move without %clk drops as no_clock. Drop reasons are checked in the order variant, bot, no_result, no_clock. moves_san is the moves alone, space-separated, without move numbers, marks or result. make sample refuses DAYS covering the whole month.
Alternative: a fifth ultrabullet speed or dropping those games; the starting clock from base_seconds.
Why: the four speeds are the brief's and base_seconds plus increment_seconds still separate UltraBullet; the first reading is the real starting clock in berserk and 0+n games.
Tradeoff: bullet includes UltraBullet until the analysis plan filters it; these definitions must be repeated in the analysis plan.

## D22 — 2026-11-30 — Token hygiene for Claude Code sessions
Decision: CLAUDE.md gets a Token hygiene section (read only what the task needs, short command output, long output to /tmp files, no re-reads after edits, stay inside the brief), compact instructions, and a CI watch that writes to a file instead of the terminal. Briefs from the planning project name the model to launch with (`claude --model sonnet` by default, `--model opus` for sessions with hard design or concurrency work).
Alternative: leave sessions unconstrained, or install a third-party output compressor such as RTK.
Why: build sessions and planning threads each draw on a plan's usage limit, and context size drives token use (Claude Code cost docs). A paired benchmark found RTK did not reduce total tokens because file reads and searches bypass its Bash hook, so it is optional, not required.
Tradeoff: Sonnet by default may need more fix-up on hard sessions; briefs escalate to Opus where that risk is high. Reading less up front can miss context, so a failing test still gets its full output.

