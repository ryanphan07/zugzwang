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


## D23 — 2026-11-30 — Discovery month 2026-10, holdout month 2026-11
Decision: the discovery month is 2026-10 and the holdout month 2026-11. No session downloads, samples or reconciles 2026-11 before the Z2 holdout run: `sample.HoldoutMonth` makes `zugzwang sample` (and so `make sample`) refuse it unless given `-allow-holdout`. Z1-S3's reconciliation and dry run use 2026-10 days only.
Alternative: an older pair of months; pick the holdout later.
Why: 2026-10 day 1 was already parsed in Z1-S1, so 2026-10 can only be discovery; the most recent full months describe current play. A code guard is harder to forget than a rule in a document.
Tradeoff: the guard knows one month by name; a new holdout needs a new decisions entry and a code change.

## D24 — 2026-11-30 — Speed classes in Spark; UltraBullet never evaluated
Decision: Spark derives speed_class from base + 40 x increment: under 30 s ultrabullet, under 180 bullet, under 480 blitz, under 1500 rapid, else classical. UltraBullet games stay in sessions, gaps and streak counts but are never an evaluated game (H1, H2, loss types), never a baseline game, and get no cohort curve. The Parquet `speed` column stays as D21 defines it. This applies D21's "bullet includes UltraBullet until the analysis plan filters it".
Alternative: a fifth parser speed (a Parquet schema change); drop UltraBullet games entirely.
Why: UltraBullet play is too fast to compare with bullet, but dropping the games would hide losses from streaks and break requeue gaps. No schema change is needed because base and increment are stored.
Tradeoff: "bullet" in the parser's column and in results differ; every result says bullet means 30-179 s.

## D25 — 2026-11-30 — Effect floor 0.01; meaningful and confirmed
Decision: the effect floor is 0.01 of a game's score (1 percentage point of expected score, about 7 rating points between evenly matched players). A result is meaningful only if its Holm-adjusted test rejects at alpha 0.05 and the absolute point estimate is at least 0.01; confirmed only if meaningful in both the discovery and the holdout month, in the same direction.
Alternative: significance alone; a larger floor such as 0.02.
Why: with millions of games a month almost any difference is significant (D9); 7 rating points is about the smallest change a player would notice.
Tradeoff: a real but smaller effect is reported only as not meaningful.

## D26 — 2026-11-30 — Trap-opening list, matched by SAN prefix
Decision: eleven trap openings (the table in docs/analysis-plan.md, mirrored in spark/zugzwang/traps.py), matched on moves_san with + and # removed as an exact prefix of whole moves. A loss gets the cheeky type from the list only when the opponent is the side that plays the trap. A pytest fails if the plan's table and the code list differ.
Alternative: match ECO codes or the Opening header.
Why: SAN prefixes work the same for Chess.com games in Z3, which carry no Lichess opening names; the side rule stops a player who loses with their own gambit from counting as a victim of it.
Tradeoff: transpositions into a trap by another move order are missed.

## D27 — 2026-11-30 — A parse fails on 0 games or more than 1% parse errors
Decision: `zugzwang parse` exits non-zero and leaves OUT unchanged (D20's failure path) when it reads 0 games or when parse errors exceed `-max-error-share` (default 0.01) of games read. The library's `Options.MaxErrorShare` zero value allows no errors. Only the first 20 parse errors get a log line each, then one summary line with the count. `make parse` passes nothing new.
Alternative: always succeed and report the count; a fixed error count.
Why: a format change that breaks every game would otherwise replace good output with an empty file and flood the log (the open issue at internal/parse/parse.go:177). A share scales from fixtures to full months.
Tradeoff: an input with a few more than 1% bad games needs an explicit flag to parse.

## D28 — 2026-11-30 — Engine-free loss types (refines D14)
Decision: a move means a full move, ceil(plies / 2). Time trouble: lost on time, or the loser's clock_end_s / clock_start_s below 0.10 at their last move. Cheeky opening or trap: lost within 20 moves (plies <= 40), mated within 15 (plies <= 30), or the opponent played a trap-list opening (D26); a loss with termination Abandoned never gets this type. Blunder and humiliation keep D14's wording and wait for Stockfish (Z2). Losses with termination Rules infraction or Unterminated are excluded from all analysis and counted; the winner's row stays. This refines D14 for what Z1 can compute.
Alternative: time trouble at the move that cost the game (D14's wording), which needs the engine.
Why: the parser stores the last clock reading, so the last-move rule is computable now; an abandoned game is not a tactical loss.
Tradeoff: time trouble at the last move can miss a player who was low earlier and then recovered on increment.

## D29 — 2026-11-30 — Sessions, game ends, gaps, streaks and baselines
Decision: a game's estimated end is utc_start plus both players' time used (clock_start_s - clock_end_s + increment x their moves, the loser's final clock taken as 0 when lost on time, the two rows joined by game_id). The requeue gap is this game's start minus the player's previous game's estimated end at any speed; a gap of 30 minutes or more starts a session (15 and 60 exploratory). Gaps below -60 s are overlaps, excluded from H2 and counted. Streaks count the immediately preceding losses in the session at any speed; a win or draw ends one. The baseline is per (player, speed_class), the mean residual over games that are first in their session or follow a win or draw, with at least 10 such games. A player who never moved used nothing, or base_seconds if they lost on time.
Alternative: game end from the last move's timestamp (Lichess's PGN has none); a baseline over all of a player's games.
Why: clocks are the only timing in the PGN; a baseline that excludes post-loss games cannot absorb the effect being measured.
Tradeoff: estimated ends ignore unrecorded time, so small gaps are approximate; players with fewer than 10 baseline games at a speed drop out of that speed.

## D30 — 2026-11-30 — Estimators: pooled mean deviation, Poisson bootstrap, Holm
Decision: H1 treats bullet or blitz games with a loss streak of at least 2; H2 bullet or blitz games after a loss in the session with a requeue gap under 10 s, not overlapping. The primary statistic is the mean over treated games of residual minus the player's baseline, pooled over bullet and blitz (2 tests, Holm at 0.05). The loss-type family compares the mean deviation after each type with that after a plain loss, over bullet and blitz games whose previous game in the session was a loss (4 tests, Holm at 0.05). Per-player means and speed and rating-band breakdowns are secondary. Intervals are 95% percentile bootstrap with Poisson(1) player weights drawn from xxhash64(player_key, replicate), B = 1000; p-values from a z test with the bootstrap standard error.
Alternative: a mixed model; resampling games; a seeded random generator.
Why: player resampling respects that a player's games are not independent; Poisson weights need no shuffle of all rows on Spark; hash-seeded weights make reruns identical on any cluster. Because a baseline uses only its own player's games, each replicate needs only per-player sums.
Tradeoff: percentile intervals are approximate for skewed statistics; the loss-type family's evaluated games follow H1 and H2 (bullet and blitz), a choice the brief left open.

## D31 — 2026-11-30 — Local PySpark pinned to AWS Glue 6.0
Decision: spark/ pins pyspark 4.1.1 on Python 3.13 with Java 17, matching AWS Glue 6.0 (the newest version on the Glue release notes page on 2026-11-30), so Z2 runs the same code on Glue. uv manages spark/pyproject.toml and uv.lock; the image (python:3.13-slim-bookworm, openjdk-17-jre-headless, `uv sync --frozen`) holds only dependencies, and make mounts the repository read-only. Containers run as root because Hadoop refuses a UID with no passwd entry; spark-local hands its output back to the host user. `make check` is lint, test, spark-check; CI runs jobs go and spark. Dependencies: pyspark (the Spark runtime Glue provides), pytest (the standard Python test runner, needed to test jobs locally), ruff (lint and format in one fast tool).
Alternative: Glue 5.0 (Spark 3.5.4, Python 3.11) as the brief assumed; a host Python and Java install.
Why: Glue 6.0 is current, and Spark 4 changes defaults (ANSI SQL mode), so testing on the same major version matters. Docker gives Ryan, CI and Glue the same Java and Python.
Tradeoff: every commit needs Docker; the first image build downloads about a gigabyte; Spark 4's ANSI mode fails on bad casts and division by zero instead of returning null, so the job guards those.

## D32 — 2026-11-30 — Analysis table schema and counts-only summary
Decision: the sessions job writes OUT/player_games, Parquet partitioned by speed_class, one row per kept input row: game_id, color, player_key, utc_start, speed_class, rating, opponent_rating, score, expected_score, residual, est_end, requeue_gap_s, session_id (player_key:first game_id), game_index, prior_loss_streak, prev_score, prev_loss_types, loss_types, in_baseline, h1_treated, h2_treated, overlap_excluded. OUT/summary.json holds counts only. Timestamps are written as TIMESTAMP_MICROS.
Alternative: compute estimates inside the job; one unpartitioned table.
Why: a flat per-game table can be queried with Athena in Z2 and feeds every estimator; keeping residual summaries out of logs and summaries until the plan is approved prevents peeking.
Tradeoff: the table stores per-game residuals on disk, so it is personal data under D17 like the parser's output.

## D33 — 2026-12-01 — History readers: two sites, one schema, Chess.com mapped to Lichess's vocabulary
Decision: internal/history reads the configured accounts only. Lichess: one streamed `GET /api/games/user/<ZZ_LICHESS_USER>?clocks=true&opening=true&rated=true` with `Accept: application/x-chess-pgn` to data/personal/lichess/raw.pgn, parsed unchanged (the export is the monthly files' PGN). Chess.com: the archive list, then each month's archive to data/personal/chesscom/raw/YYYY-MM.json; a month before the current one already on disk is not fetched again. Both write the parser's Parquet schema through parse.ToDir; no column is added, removed or retyped. Chess.com games reach the parser through a new `parse.Options.Normalize` hook (nil for Lichess, so pgn, features and the goldens are untouched): game_id is the numeric last segment of the Link header; a TimeControl without "+" gets "+0"; Termination maps by its ending: "won on time" and "drawn by timeout vs insufficient material" to Time forfeit, "won - game abandoned" to Abandoned, resignation, checkmate, agreement, repetition, stalemate, insufficient material and 50-move rule to Normal; any other text is a parse error. Before parsing, archive entries with rules other than "chess" count as variant, time_class daily as no_clock (a daily clock is days per move, not a game clock; no clocks are invented), and unrated games as a new reader-only reason, unrated (Lichess is asked for rated games only). Null or empty for Chess.com: rating_diff (no RatingDiff header) is null; opening is empty (Chess.com gives an ECOUrl, not a Lichess name; the column is not nullable); eco is Chess.com's ECO header. game_ids of the two sites are never mixed, because each site has its own OUT directory. Archive list entries must name the configured account or the run stops.
Alternative: rewrite Chess.com PGN text into Lichess's form before parsing; a separate Chess.com parser.
Why: one parser and one schema mean the Spark job and later the live lane read both sites the same way; a hook on the parsed game changes nothing for Lichess input.
Tradeoff: Chess.com's Termination wording is matched by suffix, so a new wording fails as a parse error until it is added; rating_diff and opening are unavailable for Chess.com games.

## D34 — 2026-12-01 — Personal data layout and opponent hashing
Decision: personal output lives under data/personal/<site>/ (raw files and parquet/, one OUT per site), never mixed with population Parquet and never committed (data/ is git-ignored). Both players' rows are written per game, because the Spark job needs both clocks for a game's estimated end; opponents appear only as salted player keys (D17). Raw files keep opponent names and are never read, printed or logged by a session except by the parser. `zugzwang history` prints counts, dates and durations only.
Alternative: keep only the account owner's row; hash opponents with a second salt.
Why: the opponent's row is needed for est_end (D29); the existing salt already makes names unrecoverable without the secret.
Tradeoff: the personal Parquet holds opponents' salted keys and ratings, so it is personal data and stays local.

## D35 — 2026-12-01 — Reconciliation against Hugging Face by footer statistics
Decision: `make reconcile IN=<parse OUT> MONTH=YYYY-MM` compares, for every date of MONTH that the parser read, the parser's games read (all games, before drops; written by `make parse` to OUT/_parse_stats.json, which Spark ignores) with the rows of that UTCDate in Lichess/standard-chess-games (data/year=YYYY/month=MM/train-*.parquet). The datasets-server /filter answered "the dataset index is loading" and its index covers only part of a dataset this size, so method (b) is used: files in name order through the sequential client; per file one range read of the 8-byte trailer, one of the footer, one of the leading magic; a row group whose UTCDate statistics give a single compared day adds its row count; a row group spanning days has only its UTCDate column chunk read and counted; the walk stops at the first row group starting after the last compared day. Range requests must answer 206, and the run stops at 200 MB transferred. It refuses the holdout month and exits non-zero on any difference, printing a per-day table.
Alternative: datasets-server /filter counts (method a); downloading a whole shard.
Why: footers and date statistics give exact counts for a few days at a small fraction of a shard's size, and the stop rule needs only Hugging Face's rows to be in the dump's order, which the report checks by counting out-of-order row groups.
Tradeoff: each footer is several megabytes, so later days of a month cost more; if Hugging Face reorders rows, the early stop could miss rows and show a mismatch rather than a false match.

## D36 — 2026-12-01 — The Z1 dry run is counts only
Decision: the Z1-S3 dry run (three days of 2026-10, and Ryan's history on both sites) records counts, sizes and wall times only: rows, sessions, games per speed_class, h1 and h2 treated games, drops. No residual, mean or estimate is computed or printed, and no hypothesis is tested; the estimators run on real data only from Z2 under the approved plan.
Alternative: a first look at effects on the sample.
Why: the plan is pre-registered (D9); looking at effects on discovery-month days before approval would invite tuning.
Tradeoff: the dry run shows the pipeline works end to end but says nothing about whether tilt exists.

## D37 — 2026-12-01 — Bootstrap is the one hand-run stack; CI roles trusted through GitHub OIDC
Decision: infra/bootstrap/ is a separate Terraform root with local state that Ryan applies once with his own credentials. It creates the state bucket (bucket_prefix zz-tfstate-, versioned, SSE-S3, public access blocked, TLS-only policy, old versions expire after 90 days, prevent_destroy), the GitHub OIDC provider, zz-plan, zz-apply and the policy zz-workload-boundary. This is the single exception to "nothing is created by hand or by the CLI"; it costs $0 (docs/budget.md). Trust: both roles require aud sts.amazonaws.com; zz-plan accepts sub `repo:ryanphan07/zugzwang:*`; zz-apply accepts only sub `repo:ryanphan07/zugzwang:environment:aws-apply` (StringEquals). zz-plan has ReadOnlyAccess. zz-apply has PowerUserAccess (no IAM), IAM read, and IAM writes only on roles under the path /zz/, and creating or changing a role's policies requires iam:PermissionsBoundary = zz-workload-boundary; iam:PassRole only for /zz/ roles to Glue, Lambda and ECS tasks; an explicit deny on deleting or repolicying the state bucket and deleting its object versions. The boundary allows S3, Logs, Glue, Athena, ECR pulls, ENIs, PutMetricData and Lambda invoke, and denies the state bucket. Names come from bucket_prefix and outputs; the account ID, ARNs and the alarm email live only in GitHub variables and secrets.
Alternative: AdministratorAccess for zz-apply; a custom allow-list per service; Terraform managing its own CI roles from infra/main; a DynamoDB lock table.
Why: something must exist before CI can authenticate, and a role that can rewrite its own trust or permissions is equivalent to admin. Keeping the CI roles and the boundary outside /zz/ means CI cannot edit them, and the boundary means any role CI creates is capped below zz-apply, so CI cannot mint itself a stronger role. PowerUserAccess lets later Z2 and Z3 sessions add Glue, Lambda, ECS and EC2 without Ryan re-running bootstrap. S3 native locking (use_lockfile, GA since Terraform 1.11; pinned 1.17.2) removes a table.
Tradeoff: zz-apply can still create any non-IAM resource, including ones that cost money; budget alarms (D38) and the reviewed plan are the guard, not IAM. ReadOnlyAccess lets zz-plan read objects in every bucket (the data is CC0 Lichess games and derived Parquet; personal data never goes to S3 under D34). Widening zz-apply or the boundary later needs a PR plus Ryan re-running bootstrap.

## D38 — 2026-12-01 — Main stack: remote state, two buckets, ECR, VPC without NAT, budgets on gross usage
Decision: infra/main/ is flat, one file per concern (versions, variables, s3, ecr, network, iam, budgets, outputs). State in the bootstrap bucket, key main/terraform.tfstate, use_lockfile, bucket passed at init. Buckets zz-data-* (raw/, parquet/, results/, engine/, tmp/) and zz-glue-* (scripts/, tmp/, spark-logs/, athena-results/): SSE-S3, public access blocked, bucket-owner-enforced, TLS only, no versioning; tmp/ and athena-results/ expire after 7 days, spark-logs/ after 14, incomplete uploads after 1. ECR zz-parser: immutable tags, scan on push, untagged images expire after a day, last 5 kept. VPC 10.40.0.0/16 over two AZs: public subnets (route to an internet gateway, no auto-assigned public IPs) and private subnets (no default route), an S3 gateway endpoint on both route tables, the default security group stripped of rules; no NAT gateway. IAM roles zz-glue and zz-engine (path /zz/, boundary from D37) scoped to their prefixes, unused until Z2-S2 and Z2-S3. Budgets, from the AWS docs read 2026-12-01: new accounts get USD 100 in credits plus up to USD 100 more from activities; the free plan ends after six months or when credits are used; AWS sends its own periodic credit-balance emails without documented thresholds. A budget cannot alarm on the credit balance: budget types are cost, usage, RI and Savings Plans, and credits are only a charge type a cost budget includes or excludes (IncludeCredit, default true, which nets usage paid by credits toward $0). The provider's time units are DAILY, MONTHLY, QUARTERLY and ANNUALLY. So, as the brief's fallback says, zz-credits-monthly is a monthly USD cost budget excluding credits and refunds (gross usage), limit var.credit_usd (default 100), with ACTUAL alarms at 25%, 50% and 75% and a FORECASTED alarm at 100%, emailed to var.alarm_email (sensitive; GitHub secret ZZ_ALARM_EMAIL). Notification-only budgets are free.
Alternative: a cost budget with credits included (always near $0, never alarms); an annual budget (its reset date against a December start was not verified); a NAT gateway or interface endpoints for private subnets; SSE-KMS; one bucket.
Why: gross usage is what draws down credits, so percentages of the credit amount are the closest alarm Budgets offers. Every network resource here is free, and the gateway endpoint gives private Glue or ECS tasks S3 access without the NAT gateway D4, D5 and D7 rule out. Separate buckets keep Glue's scratch and Athena output, which expire, apart from data.
Tradeoff: a monthly budget misses a slow burn across months (five months at 20% each never alarms); AWS's own credit emails and the Billing console's credits page cover that, and a forecast alarm needs about five weeks of history. Private subnets reach only S3; a later service that needs another AWS API from a private subnet needs an interface endpoint (about $7 a month each) or a public subnet, through a budget row first.

## D39 — 2026-12-01 — Terraform CI: plan on pull requests, apply on main behind an approved environment
Decision: .github/workflows/terraform.yml. On pull requests touching infra/** or the workflow: job check (bootstrap and main) runs `terraform fmt -check -recursive`, `init -backend=false -lockfile=readonly` and `validate`; job plan assumes zz-plan through OIDC and runs `plan -lock=false` on infra/main, posting `terraform show` to the job summary with the account ID replaced by `<account>` (the step fails rather than publish if the ID is missing). On push to main touching infra/main/**: job apply in environment aws-apply (required reviewer Ryan, deployment branches main) assumes zz-apply, plans to a file, writes the summary, applies that file; concurrency group terraform-apply, never cancelled. Terraform 1.17.2 and AWS provider ~> 6.74 pinned; .terraform.lock.hcl committed for both roots; third-party actions pinned by commit SHA. The terraform jobs are not required checks; ci.yml (go, spark) is unchanged and still runs on every pull request.
Alternative: plan as a PR comment; long-lived access keys in secrets; a lock-writing plan role; apply on merge without an environment.
Why: the repository is public, so a job summary keeps plans off the conversation while still reviewable, and masking keeps the account ID out of public logs. OIDC gives one-hour credentials per run and nothing to rotate. -lock=false keeps zz-plan truly read-only; a plan never writes state. Applying the reviewed saved plan, after a human approval, is the only path to change the account.
Tradeoff: until bootstrap runs and the variables exist, the plan job fails at its first step; a plan from a pull request can be stale by the time main applies, which is why apply re-plans and shows that plan before applying it.

## D40 — 2026-12-01 — Glue version re-check: D31's pin still matches Glue 6.0; Glue 6.1 now exists
Decision: keep D31 (pyspark 4.1.1, Python 3.13, Java 17 for Glue 6.0); nothing in this session pins a Glue version or creates a Glue resource. Read 2026-12-01: the Glue release notes list 6.0 as the newest version, with Spark 4.1.1, Python 3.13, Scala 2.13.17 and Java 17, and say 6.0 is the default for jobs created without a version; the add-job page also says new jobs default to 6.0 and lists 6.0 as Spark 4.1.1 / Python 3.13; neither the release notes nor the support policy list 6.0 as end of support. But the add-job page also lists Glue 6.1 (Spark 4.1.3, Python 3.14), and the version support policy page links a migration guide to 6.1 and calls it the latest version. Neither page states regional availability for 6.0 or 6.1.
Alternative: move to Glue 6.1 now.
Why: 6.0 is still supported and the default, and D31's versions match it exactly, so the condition the brief set holds; switching versions would change the local image and lock file, which is outside this session.
Tradeoff: whether the discovery-month job should pin 6.0 (matches local tests today) or 6.1 (newest) is open for planning before Z2-S2; staying on 6.0 is the smaller change.

## D41 — 2026-12-01 — Personal data never feeds a population estimator or the holdout confirmation
Decision: data/personal/ (Ryan's Chess.com and Lichess history, which includes his games from the holdout month 2026-11) is never an input to any population estimator, the discovery-month run or the holdout confirmation, and is never uploaded to S3. The personal profile is not a confirmatory test, so D23's holdout rule applies to the population file only; personal history may include 2026-11. No code check is added now: the only Spark job today (sessions) legitimately runs on personal Parquet, and the population estimators do not exist yet; a guard that refuses inputs under data/personal/ belongs in the estimator entry point when it is written (STATUS.md, Open issues).
Alternative: cut personal history at 2026-10-31; a guard in the sessions job now.
Why: the holdout must be untouched population data; Ryan's own games are a handful against millions and are read only for his profile. A guard in the sessions job would block the documented `make spark-local` on personal Parquet.
Tradeoff: until the estimator guard exists, the rule is enforced by review and by the fact that personal data stays local while population runs read S3.

## D42 — 2026-12-01 — Estimator sums in exact decimal so reruns are identical (implements D30)
Decision: spark/zugzwang/estimate.py sums residuals and deviations as decimal(38,18) (the baseline mean, per-player sums, group totals and weighted bootstrap sums) and converts to float only after the sums. A test checks that the result does not change when the input is coalesced to one partition or repartitioned two other ways.
Alternative: compare results with a tolerance in the test; sort before summing.
Why: double addition is not associative, so Spark's sums depended on which task finished first. CI (PR #6) got H1 estimates that differed in the 15th digit between two runs on the same data, which breaks D30's promise of identical reruns on any cluster. Decimal sums are exact, so their order cannot matter; a tolerance would hide the problem; sorting inside Spark does not fix the order of partial sums.
Tradeoff: residuals are rounded to 18 decimal places before summing (far below their precision), and decimal sums are slower than double sums; under ANSI mode an overflow would fail loudly, which needs sums above 10^20.

## D43 — 2026-12-01 — AWS region is us-east-2
Decision: every Zugzwang resource and the Terraform state bucket live in us-east-2. The region is the `region` variable in infra/bootstrap and infra/main (default us-east-2), the backend block in infra/main/versions.tf, and AWS_REGION in .github/workflows/terraform.yml.
Alternative: stay in us-west-2 (D8's earlier choice); use us-east-1.
Why: the account is in an AWS Organization whose service control policy denies s3:CreateBucket in us-west-2 and us-east-1 (confirmed with CLI tests by Ryan); us-east-2 works. The bootstrap apply already created the IAM roles and OIDC provider (global) but not the state bucket.
Tradeoff: no price re-check was possible for us-east-2 in this session (see docs/budget.md); the Z2-S2 brief's planned D43-D45 shift to D44-D46. Supersedes the region choice in D8.

## D44 — 2026-12-01 — OIDC trust conditions use the immutable subject prefix
Decision: infra/bootstrap's variable `github_subject_prefix` (default `repo:ryanphan07@94889760/zugzwang@1477695487`, from `gh api repos/ryanphan07/zugzwang/actions/oidc/customization/sub`) replaces `repo:${github_repo}`. zz-plan accepts sub `<prefix>:*` (StringLike); zz-apply accepts only `<prefix>:environment:aws-apply` (StringEquals). aud is unchanged. The `github_repo` variable is removed. Nothing in .github/workflows or infra/main referenced the old format.
Alternative: switch the repository's sub claim template back to the name-based format; wildcard the prefix.
Why: the repository uses immutable subjects (use_immutable_subject true), so GitHub's tokens never matched the name-based conditions and the plan job failed with "Not authorized to perform sts:AssumeRoleWithWebIdentity". The IDs are public. Trust is no wider: same repository, and apply still needs environment aws-apply.
Tradeoff: the IDs are tied to this repository object. A rename keeps them; deleting and recreating the repository, or transferring it, changes the repo ID and breaks CI until the prefix is re-read with the gh command above and bootstrap is re-applied. Z2-S2's planned decision numbers shift from D44-D46 to D45-D47.

## D45 — 2026-12-02 — The month parse runs the Go parser on ECS Fargate, streaming to S3; Z2 grows to five sessions
Decision: Z2-S2 is now the month parse on AWS; Glue plus Athena moves to Z2-S3, engine checks to Z2-S4, the holdout confirmation to Z2-S5 (docs/plan.md, STATUS.md). One Fargate task per month (4 vCPU, 8 GB, the free 20 GB of ephemeral storage, public subnet with a public IP, security group with HTTPS egress only) runs `zugzwang parse -in <Lichess monthly URL> -out s3://zz-data-*/parquet/month=<MONTH> [-days n]`. URL input (internal/sample.OpenURL) is one sequential GET through internal/sources, decoded by zstd as it arrives and never written to disk; `-days n` stops at the first game past day n, 0 reads the whole month; the holdout month is refused with no override, and a URL that is not a standard monthly file is refused because the guard needs its month. S3 output (parse.ToStore, internal/s3sink) first deletes everything under the month prefix, uploads each 1,000,000-row part as soon as it closes and deletes it locally (parquetout.NewStreaming), then writes _parse_stats.json (counts, bytes streamed, wall time) and the empty _SUCCESS last. A URL parse runs under a 12-hour context. ZZ_PLAYER_SALT and ZZ_CONTACT_EMAIL arrive as ECS secrets from SSM SecureString parameters /zz/ZZ_PLAYER_SALT and /zz/ZZ_CONTACT_EMAIL, which Terraform creates with the write-only placeholder "change-me" (never in state, never overwritten; internal/config rejects it). The image (root Dockerfile, distroless static, non-root) is tagged with the SHA of the last commit touching the parser's sources; terraform.yml's apply job computes that tag, applies the task definition naming it, then builds and pushes the image if the tag is not in ECR yet. New dependency: github.com/aws/aws-sdk-go-v2 (config, service/s3, feature/s3/manager only), behind the two-method s3sink.Store interface; tests use an httptest fake S3 (internal/s3sink/fakes3).
Alternative: Glue reading the PGN directly; downloading the file to disk or to S3 raw/ first; a Lambda fan-out by day; S3 multipart writes through the REST API by hand; a "latest" image tag.
Why: the parser already guarantees byte-identical output and the D27 checks, so reusing it keeps one definition of a row; streaming keeps disk and S3 storage bounded to one part; Fargate in a public subnet needs no NAT gateway (D8). The SDK is AWS's own, maintained and handles SigV4, retries and multipart uploads, which are not worth writing. A source-derived tag is the same in the PR plan and the main apply, so docs-only merges change nothing, and immutable ECR tags (D38) stay immutable.
Tradeoff: D20's "a failed run changes nothing" does not hold on S3: a failed or cancelled run leaves a cleared or partial prefix without _SUCCESS, so every reader (the Z2-S3 Glue job) must require _SUCCESS. Uploads run on the writer goroutine, so parsing pauses during each part's upload. The task's public IPv4 costs $0.005 an hour (docs/budget.md).

## D46 — 2026-12-02 — Month parse runs start only from a dispatch workflow behind aws-apply
Decision: .github/workflows/run-month.yml, `workflow_dispatch` with inputs month, days (blank: whole month) and task_id (wait for a running task instead of starting one). One job in environment aws-apply assumes zz-apply, checks the inputs (YYYY-MM, not 2026-11, days 1 to the month's length minus 1), finds the zz-data-* bucket, the public subnets and the zz-parse security group by name, calls `aws ecs run-task` with the command as a container override, polls `describe-tasks` once a minute and fails unless the container exited 0. zz-apply's one-hour session is renewed every 45 minutes with a fresh GitHub OIDC token (AssumeRoleWithWebIdentity). Concurrency group run-month, never cancelled. It builds and applies nothing.
Alternative: an EventBridge schedule; starting the task from the apply job; a Step Functions wait.
Why: each run costs money and touches Lichess, so each needs Ryan's approval, which the environment already provides with the role that may pass zz-parse roles. Polling from the runner adds no AWS service.
Tradeoff: hosted runners stop a job after 6 hours; a longer run keeps going (the task's own cap is 12 hours) and the workflow fails, so Ryan reruns it with task_id to wait for the result. Cancelling the workflow does not stop the task.

## D47 — 2026-12-02 — Month count gate: games read must equal Lichess's published count
Decision: Hugging Face's Lichess/standard-chess-games has no month after 2025-09 (the Hub tree API answered 404 for every month from 2025-10 through 2026-10, METRICS.md), so D35 cannot check 2026-10. For a full-month run the gate is: _parse_stats.json games_read equals, exactly, the Games column Lichess publishes for that month's standard rated file on https://database.lichess.org/ (read once through internal/sources; value in METRICS.md). The run's stage counts (games read, dropped by reason, parse errors, rows written, with rows written = 2 x games kept, bytes streamed, wall time) go into METRICS.md from _parse_stats.json. A partial run (-days) has no published count; its games read are recorded as they are. D35 stays the check for months Hugging Face covers. docs/analysis-plan.md is unchanged.
Alternative: wait for Hugging Face to add 2026; reconcile against a second download; no gate.
Why: Lichess's own count for the exact file is the most direct reference available, and an exact match catches a truncated stream or a splitter bug as D35 did per day.
Tradeoff: one number per month, not per day: an error that moves games between days, or one that cancels out, passes. Whether Lichess's Games column counts every game in the file (rather than, for example, excluding some) was not verified; a mismatch must be investigated before any analysis, not explained away.

## D48 — 2026-12-02 — The workload boundary allows reading SSM parameters under /zz/
Decision: infra/bootstrap's zz-workload-boundary gains one statement: ssm:GetParameters on arn:<partition>:ssm:<region>:<account>:parameter/zz/*. Ryan re-applies infra/bootstrap before the main apply that creates the parse task. Nothing else in the boundary or zz-apply changes.
Alternative: pass the secrets as run-task environment overrides from GitHub secrets; keep them in an S3 object (the boundary allows s3:*); leave the boundary and stop the session.
Why: the Z2-S2 brief puts the secrets in SSM and has ECS inject them through the execution role, which must carry the boundary, and the boundary had no SSM action, so the task could never start. Ryan chose this option in the session when asked. Overrides would show the salt in the ECS API and CloudTrail; an S3 object would be readable by zz-plan's ReadOnlyAccess.
Tradeoff: any role CI creates may now read /zz/ parameters if its own policy also allows it; the role policies, not the boundary, keep zz-glue and zz-engine away from them. The brief listed widening the boundary as out of scope; this entry records the exception.

## D49 — 2026-12-02 — A URL parse is capped at 20 hours
Decision: Supersedes the 12-hour cap in D45; the cap is now 20 hours (cmd/zugzwang maxStreamTime). This also replaces the figure in D46's tradeoff. Nothing else in D45 or D46 changes.
Alternative: leave the cap at 12 hours, find the bottleneck first (download speed or parser) and add a measurement for it later.
Why: at the stream rate measured by the 1-day run of 2026-10 (METRICS.md rows dated 2026-12-02, "Month parse on ECS 2026-10 day 1"), the full month would take longer than 12 hours and be cut off before _SUCCESS.
Tradeoff: a stuck task can now cost up to 20 hours of Fargate before it stops (docs/budget.md). The estimate assumes the full month streams at about the 1-day rate; the bottleneck is still unknown.

## D50 — 2026-12-03 — Resume support for the month parse is deferred, not scheduled
Decision: The month parse keeps no retry and no resume. The first full-month attempt of 2026-10 was lost to a connection reset late in the stream; the rerun completed and passed the D47 gate (METRICS.md rows dated 2026-12-03). With that month done, resume support is deferred with no session assigned.
Alternative: add HTTP Range-based resume now.
Why: the discovery month is on S3 and complete, so resume would not change any result already needed, and Z2-S3 does not depend on it.
Tradeoff: another reset on a later month (the holdout, 2026-11) would lose that whole run again, with its time and Fargate cost.

## D51 — 2026-12-06 — Glue 6.1; the local pin moves with it (supersedes D31's versions, settles D40)
Decision: Ryan chose Glue 6.1 (the session brief dates the choice 2026-12-07). spark/pyproject.toml pins pyspark 4.1.3 and requires Python 3.14 (ruff target py314; uv.lock regenerated); spark/Dockerfile is python:3.14-slim-bookworm with openjdk-17-jre-headless. Read 2026-12-06: https://docs.aws.amazon.com/glue/latest/dg/migrating-version-61.html says "AWS Glue version 6.1 runs Apache Spark 4.1.3, Python 3.14, Scala 2.13.17, and Amazon Corretto 17", that new Spark jobs without a WorkerType run on G.1X.GRAVITON, that the managed scaling profile is on by default and that Spark jobs emit Data Catalog lineage by default. https://docs.aws.amazon.com/glue/latest/dg/release-notes.html still lists 6.0 as newest and the default for jobs created without a version, and does not mention 6.1; nothing on it contradicts the 6.1 page. The workers are x86 G.1X, not Graviton (D52).
Alternative: stay on Glue 6.0 (D31's pin); Graviton workers.
Why: the discovery and holdout runs both happen on this version, so testing locally on its exact Spark and Python matters. The jobs are pure PySpark with no native wheels, and D42's decimal sums make results independent of CPU architecture, so a later move to Graviton changes no result.
Tradeoff: 6.1 is not yet on the release notes page, so its support window is not stated there; Python 3.14 is new, and the pin must move again if AWS changes 6.1's patch versions.

## D52 — 2026-12-06 — One Glue job per month, zz-month, in Terraform; x86 G.1X until the provider accepts Graviton
Decision: infra/main/glue.tf defines zz-month: glue_version 6.1, worker_type G.1X (x86), 10 workers, timeout 180 minutes, max_retries 0, max_concurrent_runs 1, execution class STANDARD, role zz-glue, no VPC connection. Default arguments: --scaling-profile disabled (https://docs.aws.amazon.com/glue/latest/dg/scaling-profile.html, read 2026-12-06: "balanced" turns the managed scaling profile on, "disabled" turns it off, removing the parameter does not), --TempDir s3://zz-glue-*/tmp/, --enable-spark-ui true with --spark-event-logs-path s3://zz-glue-*/spark-logs/, --extra-py-files scripts/zugzwang.zip. The script spark/glue_month.py and the zip are aws_s3_object resources in the same apply; the zip comes from hashicorp/archive's archive_file (~> 2.7, new provider, locked for five platforms), built from each spark/zugzwang/*.py by content. terraform.yml now also watches spark/zugzwang/** and spark/glue_month.py, so a change to the job's code is planned and uploaded. Lineage: none of the pages read (migration guide, job arguments, scaling profile, auto scaling, worker types) names a switch to turn off 6.1's Data Catalog lineage, so nothing is set; zz-glue was not given any lineage permission. Graviton: the AWS provider rejects worker_type "G.1X.GRAVITON" ("expected worker_type to be one of [Standard G.1X G.2X G.4X G.8X G.025X Z.2X G.12X G.16X R.1X R.2X R.4X R.8X]") in the locked 6.74.0; v6.75.0 and main (checked 2026-12-06) validate against aws-sdk-go-v2 service/glue v1.172.0, whose enum has no Graviton values (later SDK versions have them). Ryan chose x86 G.1X on 2026-12-06; the holdout run (Z2-S5) uses the same worker type as the discovery run unless a decision switches both before the discovery run.
Alternative: G.1X.GRAVITON set per run by run-glue.sh with worker type and count left out of Terraform; a crawler-free CLI-made job; packaging the code as a wheel; committing a built zip; leaving managed scaling on.
Why: fixed workers and the timeout are the cost cap, and keeping them in the job definition means the reviewed plan shows the cap. archive_file builds the zip in the plan from source, so no build step or binary sits in the repository; --extra-py-files takes files, not directories, so the package must be a zip.
Tradeoff: x86 costs more per DPU-hour than Graviton in Ohio (docs/budget.md); a new provider to keep updated; whether archive_file's zip is byte-identical across checkouts was not verified (a local apply to test it was denied), so an apply may re-upload an unchanged zip; with lineage on, a missing permission could show as a warning in the Glue logs.

## D53 — 2026-12-06 — Month entry point: spark/zugzwang/month.py, with guards, stage counts and a Hadoop FileSystem helper
Decision: `python -m zugzwang.month --month YYYY-MM --data <dir|s3://bucket> [--days n] [--holdout]`, called on Glue by spark/glue_month.py; argparse parse_known_args with allow_abbrev off, so Glue's own arguments are ignored; no awsglue import. Order: (a) guard: refuse a malformed month, any data path containing /personal/ or starting with data/personal (D41), and 2026-11 without --holdout (D23); (b) parquet/month=M/_SUCCESS must exist (D45); (c) from _parse_stats.json, rows_written must equal 2 x games kept, where games kept = games_read - parse_errors - the sum of dropped (internal/parse counts each game once as an error, a drop or kept), and for a full month Spark's count of the Parquet must equal rows_written; (d) delete results/month=M/_SUCCESS, summary.json and estimates.json, run the sessions job into results/month=M/player_games, check rows_read = rows_written + the sum of rows_excluded (D32 already counts this way: build() removes only the excluded terminations) and, for a full month, rows_read = the Parquet count, then write estimates.json (estimate.estimate with loss_types=(): "primary" H1, H2 with Holm over 2, and "secondary"; non-finite values as null), summary.json (sessions counts plus month, days, the parse counts and parquet_rows) and _SUCCESS last. A failed sessions check deletes player_games. (e) --days n keeps utc_start before day n+1, skips the Parquet-vs-stats equality, runs the estimators to time them and writes and prints nothing from them. File I/O goes through spark/zugzwang/fs.py, which calls Hadoop's FileSystem through Spark's JVM gateway, so local paths and s3:// work alike; sessions.run now writes summary.json through it and paths are joined with "/" (pathlib folds s3:// to s3:/). sessions.session takes master=None and driver_memory=None to keep Glue's own; the UTC time zone and TIMESTAMP_MICROS settings apply on both paths, the UI settings only locally. sessions.write_table splits the table write out of run() without changing a definition.
Alternative: boto3 for S3 I/O; awsglue's getResolvedOptions; a separate partial-run output prefix.
Why: one code path for tests and Glue; no new dependency; deleting the marker and old outputs first means a reader can never pair a new player_games with an old estimate, and a partial run never leaves estimates.json behind.
Tradeoff: a --days run writes player_games, summary.json and _SUCCESS under the same results/month=M/ prefix as a full run (summary.json's days field tells them apart), replacing any full-month result until the next full run; fs.py uses PySpark's private _jvm and _jsc handles, which Spark Connect would not provide; the sessions identity is checked after player_games is written.

## D54 — 2026-12-06 — The loss-type family waits for engine labels
Decision: the discovery-month run computes H1, H2 and the secondary breakdowns only (estimate.estimate with loss_types=()); estimates.json has no loss_types key. The loss-type family (Holm over 4) runs once, after Z2-S4 adds blunder and humiliation. docs/analysis-plan.md is unchanged; it already says the family runs in full once the engine types exist.
Alternative: run time_trouble and cheeky now (Holm over 2) and the full family later.
Why: running the family first over 2 types and again over 4 would be two looks at the same hypotheses with different corrections.
Tradeoff: the first full-month run says nothing about loss types.

## D55 — 2026-12-06 — Athena over Data Catalog tables made by Terraform, no crawlers
Decision: infra/main/athena.tf: Glue database zz; Athena workgroup zz (enforced configuration, engine version 3, results in s3://zz-glue-*/athena-results/ with SSE-S3, bytes_scanned_cutoff_per_query 10 GiB, CloudWatch metrics off, force_destroy for the Z4 teardown); table parsed (parquet/, the 23 columns of internal/features.Row as the parser writes them) and table player_games (results/month=M/player_games/, D32's columns with speed_class as a partition key; types checked against a local sessions run), both with partition projection: month an enum whose only value is 2026-10, speed_class an enum of the five classes. Named queries zz-count-parsed and zz-count-player-games take the month as an execution parameter. Athena skips files starting with _ (stats, markers).
Alternative: Glue crawlers; MSCK REPAIR or stored partitions; a month range projection.
Why: crawlers cost DPU time and guess types; projection needs no stored partitions; an enum of one month keeps the holdout unqueryable until Z2-S5 adds it on purpose.
Tradeoff: each new month needs a Terraform change; a column added to the parser or the sessions table must be added here by hand.

## D56 — 2026-12-06 — Glue runs start only from a dispatch workflow behind aws-apply
Decision: .github/workflows/run-glue.yml (inputs month and days) in environment aws-apply runs .github/scripts/run-glue.sh, modeled on run-month.sh (same input check and OIDC credential refresh every 45 minutes): it finds the zz-data-* bucket, starts zz-month with --month, --data s3://<bucket> and optional --days, polls get-job-run once a minute and fails unless SUCCEEDED. The job summary shows the run ID, worker type and count, execution time and DPU-seconds (Glue reports DPUSeconds only for auto-scaled runs, so otherwise execution time x workers, labelled as computed) and the stage counts from summary.json. For a full month it then runs the two named Athena queries in workgroup zz and fails unless parsed equals summary rows_read and player_games equals rows_written, and shows estimates.json's H1 and H2 rows labelled "discovery month, not confirmed". Concurrency group run-glue, never cancelled; job timeout 240 minutes.
Alternative: start runs from the apply job; a Glue trigger or schedule; Step Functions.
Why: each run costs money, so each needs Ryan's approval; checking Athena's counts against the job's own counts proves the tables read exactly what the job wrote.
Tradeoff: the estimates appear in a public Actions job summary as soon as the run ends (aggregates only); cancelling the workflow does not stop a Glue run.

## D57 — 2026-12-09 — The Glue job is off while AWS denies Glue jobs for this account
Decision: AWS denies Glue CreateJob for this account ("AccessDeniedException: Account is denied access", main apply run 47750907497; support case 179661965000557). infra/main has variable glue_job_enabled (default false); aws_glue_job.month has count = 0 when it is false, and the glue_job_name output is null. The script and package uploads, the Data Catalog database and tables, the Athena workgroup and the named queries stay. run-glue.sh checks with a read-only glue get-job and fails with "zz-month does not exist: glue_job_enabled is false (D57)". Where the Spark month job runs instead is not decided here.
Alternative: delete glue.tf and the run-glue files; leave applies failing until AWS replies.
Why: applies must pass for Z2-S4 work; keeping the code means turning Glue back on is one variable.
Tradeoff: dead code until AWS replies or a later decision replaces Glue; D52 and D56 stay in force but cannot run.

## D58 — 2026-12-09 — Z2-S4 splits into S4a (local labeler) and S4b (Lambda)
Decision: Z2 step 4 becomes two sessions. S4a builds the Stockfish loss labeler in Go, its engine image, and measures seconds per labelled loss locally on Ryan's own losses. S4b turns the image into a Lambda fan-out, measures the cost of one check, writes the engine sample size decision D6 asks for, labels the population sample and joins labels in Spark. Stockfish comes into scope with S4a.
Alternative: one session that builds the labeler and the Lambda fan-out together.
Why: the sample size needs a measured time per loss, and the labeling rules and their tests are a full session on their own; keeping AWS out of S4a means no apply is needed to get that number.
Tradeoff: one more session in Z2; the local time per loss is on Ryan's machine, so S4b still has to measure Lambda's own time per loss before the sample size is fixed.

## D59 — 2026-12-09 — Engine rules for blunder and humiliation (refines D14, D28)
Decision: written into docs/analysis-plan.md, "Engine rules (D59)", before any engine run on population data. Engine: Stockfish 19 (release tag sf_19, published 2026-09-05, the latest stable release on 2026-12-09), the official binary stockfish-linux-x86-64-universal from the release archive stockfish-linux-x86-64-universal.tar.gz, pinned in engine/Dockerfile by the archive's SHA-256 9defc0d4e55d49c65a6d042f3e571a39fcea499ade6dbe741b53b8c65e03611f (GitHub's published digest) and the binary's SHA-256 0f83d24cc46d2c66c60f16001af5444873bc112b7d028594513426894c12da19. Threads=1, Hash=16, ucinewgame and isready before each game, `go depth 18`, the last depth-18 score before bestmove. Window: the loser's last 20 moves and the winner's moves in between and after; final checkmate 0 for the mated side, stalemate 50, without the engine. Win chance: Lichess's formula on cp clamped to ±1000; mate for the side to move 100, being mated 0. Blunder: a loser move drops W_loser by at least 30. Humiliation: 10 or more winner moves with a mate score in hand, or an extra queen or an underpromotion at W_winner >= 90. Rows with score 0 only; D28's exclusions and losses with no loser move are skipped and counted.
Alternative: the AVX2 binary the brief named; a time or node limit instead of depth; Lichess's own evaluations.
Why: Stockfish 19 no longer publishes a separate AVX2 Linux binary; its one x86-64 binary picks AVX2, AVX-512 and so on at run time, and Stockfish's release check (scripts/check_universal.sh) requires the same bench result on every instruction set, so the search does not depend on the CPU. Fixed depth with one thread and a cleared hash gives the same score on any machine and load, which a time limit does not; make engine-check compares runs with the golden labels to keep that true. Lichess evaluations cover a self-selected minority of games (D6).
Tradeoff: depth 18 is weaker in sharp endgames than a long search; a mate found only past depth 18 is missed, which can undercount rule (a). Lichess's curve is tuned to its players, not to every rating band.

## D60 — 2026-12-09 — Labels schema, output and stats
Decision: one Parquet row per labelled loss: game_id string, color string (the loser), blunder bool, humiliation bool, max_drop double, mate_moves int32, extra_promotion bool, positions int32 (positions sent to the engine), engine string ("Stockfish 19"), depth int32; keyed by (game_id, color) as in D20. Rows are written in input order by one writer, so any worker count gives byte-identical files. A run replaces OUT's part files (parquetout, now generic over the row type) and writes OUT/_label_stats.json: rows read, losses read, selected, labelled, skipped by reason, blunders, humiliations, positions evaluated, workers, wall time, mean and p95 (nearest rank) seconds per labelled loss, engine and depth. Skip reasons: rules_infraction, unterminated, no_moves, and illegal_moves (moves_san does not replay legally, or its count differs from plies). `-limit n` keeps the n most recent losses by utc_start (ties by game_id, color), in input order. Personal labels go under data/personal/<site>/labels (D34) and never feed a population estimator (D41).
Alternative: add label columns to the parser's rows; write in completion order.
Why: the parser's rows are a stored schema that Spark and Athena read, and labels exist only for a sample; a separate table joined by the existing key changes nothing upstream. Input order makes reruns identical (D20). illegal_moves keeps one unreadable game from failing a long run while still counting it.
Tradeoff: one more join in Spark (S4b); the seconds per loss are measured with all workers busy, so they include contention between engine processes.

## D61 — 2026-12-09 — github.com/corentings/chess/v2 v2.3.3 for SAN replay
Decision: the labeler replays moves_san with corentings/chess v2 (the maintained fork of notnil/chess) to get UCI moves, promotion pieces, queens on the board and checkmate or stalemate at the end. v2.3.3 is the newest release whose go.mod accepts Go 1.24 (v2.3.4 to v2.6.1 require Go 1.25; v3 has only betas). Replay holds one package-level mutex: v2.3.3 is not safe for concurrent use (StartingPosition decodes a FEN through a package-level buffer, and SAN decoding returns a pooled slice after putting it back in the pool); go test -race found both.
Alternative: notnil/chess (unmaintained); a move generator of our own; Go 1.25 for the newest fork release.
Why: a legal-move generator with SAN disambiguation, castling, en passant and promotion is a large, easy-to-get-wrong piece of code; the repository stays on Go 1.24. A replay takes milliseconds against seconds of engine time per loss, so the lock does not slow the pool.
Tradeoff: one new module and its indirect golang.org/x/exp; replays run one at a time. Moving to Go 1.25 and a release that fixes the races would allow dropping the lock (re-run the race tests first).

## D62 — 2026-12-09 — Personal labels cover the account owner's own losses (-site)
Decision: `zugzwang label -site chesscom|lichess` (make label SITE=...) keeps only the rows whose player_key is PlayerKey(ZZ_PLAYER_SALT, ZZ_CHESSCOM_USER or ZZ_LICHESS_USER) (D17). With SITE set, make label mounts .env read-only into the local engine container so internal/config reads the account and salt as `go run` would; the name never leaves the process. Ryan chose this in the Z2-S4a session.
Alternative: label every loss in Ryan's games, his opponents' included; stop and ask the planning chat.
Why: personal Parquet holds both players' rows (D34), so without a filter about half the labelled losses are the opponents'. The brief asked for Ryan's own losses only, and the signed-in profile (D6) needs the same filter.
Tradeoff: a make and CLI option the brief did not specify; the local container can read all of .env, not only the two values it needs (the image itself never contains .env; on Lambda, S4b reads settings from SSM).
