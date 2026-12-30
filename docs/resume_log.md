# Resume log

Append-only facts for Ryan's experience bank. Format and rules: the Resume log section of CLAUDE.md.

## 2026-12-01 — z1-s03-history-reconcile
**Built:** Readers for one Chess.com and one Lichess account that write the parser's Parquet schema; a check of per-day parser game counts against Lichess's Hugging Face Parquet copy; a counts-only dry run of sample, parse and Spark on three days and on both personal histories.
**How:** Go (net/http range requests, httptest replay of synthetic fixtures, parquet-go footer and row-group statistics), one sequential HTTP client with a 60 s wait after a 429, a normalize hook in the existing parse pipeline, PySpark 4.1.1 in Docker, make.
**Measured:** METRICS.md rows dated 2026-12-01: Sample 2026-10 days 1-3, Sample 2025-09 days 1-3, Parse 2026-10 days 1-3, Parse 2025-09 days 1-3, Reconcile 2025-09, Spark sessions 2026-10 days 1-3, History Chess.com, History Lichess, Spark sessions for both histories, Population sample cleanup.
**Unverified:** 2026-10 reconciliation (Hugging Face has no 2026 files yet); the Spark job on AWS Glue.

## 2026-12-02 — z2-s02-parse-on-aws
**Built:** The Go parser can stream a Lichess monthly file from its URL and write Parquet parts straight to an S3 prefix (cleared first, _SUCCESS last); Terraform for an ECS Fargate task, its IAM roles and SSM secret placeholders; CI that pushes the parser image and a dispatch workflow that runs and waits on one month's task.
**How:** Go (aws-sdk-go-v2 S3 upload manager behind a two-method interface, httptest fake S3 and recorded-fixture HTTP replay, streaming zstd), Docker multi-stage distroless image, Terraform (ECS, IAM with a permissions boundary, SSM write-only values, CloudWatch Logs), GitHub Actions with OIDC and an approval environment, IAM Access Analyzer policy lint.
**Measured:** METRICS.md rows dated 2026-12-02: Count gate 2026-10 (Lichess published games), Count gate Hugging Face months 2025-10 to 2026-10.
**Unverified:** everything on AWS: the apply, the 1-day and full-month task runs, the Access Analyzer step's permissions, Fargate prices for us-east-2 from AWS's own table.

## 2026-12-02 — qt-raise-parse-cap
**Built:** The 1-day month parse on AWS (ECS Fargate to S3) ran from the dispatch workflow and exited 0; its counts are recorded and the streaming cap is raised for the full month.
**How:** Go (context timeout), ECS Fargate, S3, GitHub Actions dispatch workflow with an approval environment.
**Measured:** METRICS.md rows dated 2026-12-02: Month parse on ECS 2026-10 day 1.
**Unverified:** the full-month run and the D47 count gate.

## 2026-12-03 — qt-record-full-month
**Built:** The full month 2026-10 was parsed on AWS (ECS Fargate, streamed from Lichess to Parquet on S3) and its game count matched Lichess's published count.
**How:** Go streaming parser, zstd, Parquet, ECS Fargate, S3, GitHub Actions dispatch workflow with an approval environment.
**Measured:** METRICS.md rows dated 2026-12-03: Month parse on ECS 2026-10 full month, Count gate 2026-10 full month, Month parse on ECS 2026-10 failed first attempt.
**Unverified:** reading the Parquet output from Glue (Z2-S3).

## 2026-12-09 — z2-s04a-engine-labels
**Built:** A Go labeler runs Stockfish 19 over the last 20 moves before each loss and labels it blunder and/or humiliation by the pre-registered engine rules (D59), writing Parquet labels; packaged in a Docker image with the engine pinned by SHA-256, checked in CI against golden labels.
**How:** Go (os/exec UCI client, bounded worker pool with one engine process per worker, context cancellation, in-order single writer), corentings/chess for SAN replay, parquet-go, Docker multi-stage build, GitHub Actions, a fake UCI engine via test-binary re-exec for unit tests.
**Measured:** METRICS.md rows dated 2026-12-09 "Engine labels, Ryan Lichess" and "Engine labels, Ryan Chess.com" (losses labelled, skips, blunder and humiliation counts, positions, wall time, mean and p95 seconds per labelled loss).
**Unverified:** the CI engine job on GitHub's runner CPU; time per loss on Lambda (S4b).

## 2026-12-10 — qt-engine-ca-certs
**Built:** The engine container image now includes CA certificates, which the Go AWS SDK needs to verify S3 over TLS from Lambda.
**How:** Docker multi-stage build, apt-get in the final debian:bookworm-slim stage; golden engine-label check.
**Measured:** METRICS.md rows dated 2026-12-10: Engine image with ca-certificates, uncompressed size and compressed size.
**Unverified:** an S3 read from the zz-engine function (the probe run after merge and apply).

## 2026-12-10 — qt-record-engine-runs
**Built:** The engine fan-out ran on AWS for month 2026-10: a golden check, a timing probe that set the sample size, and the sample's labels written as S3 shards; reruns resumed from the stored shards without relabelling.
**How:** Go dispatcher on a GitHub Actions runner, AWS Lambda container image with Stockfish 19 at depth 18, S3 shards and stored selection for resume, billed GB-s taken from Lambda REPORT lines.
**Measured:** METRICS.md rows "Engine on Lambda, check run" and "probe run" dated 2026-12-10, and "sample run" dated 2026-12-11: labelled, skipped, select and label billed GB-s, mean seconds and GB-s per labelled loss, p95 and p99 seconds, cold starts, max memory used; check golden labels; probe n_sample; sample shards, shard size K, month_billed_gb_s_recorded.
**Unverified:** blunder and humiliation rate on the sample (not read yet); the labels join.

## 2026-12-11 — z2-s03b-spark-fargate
**Built:** The month Spark job (sessions, rating-expected scores, H1/H2 treated sets) runs in Spark local mode on one ECS Fargate task, started from a run-spark workflow behind an approval; the first full 2026-10 run wrote results and Athena tables over them.
**How:** PySpark local mode, Docker (spark/Dockerfile task stage) with hadoop-aws, ECS Fargate, S3, Athena, GitHub Actions dispatch workflow with an approval environment, Terraform (D68-D70, replaces the blocked Glue job, D57).
**Measured:** METRICS.md rows dated 2026-12-11 "Spark month job 2026-10 full month" (player-game rows, players, sessions, h1 treated, h2 treated, overlap excluded, rules-infraction losses excluded) and "Athena zz.parsed" / "zz.player_games" 2026-10 full month (run 48808123282).
**Unverified:** [run time and vCPU-hours of the first run: no row; the later rerun has them]; that output of run 48808123282 was lost to run-spark #3 (see METRICS.md).

## 2026-12-13 — z2-s03c-spark-prefix
**Built:** Day-limited Spark runs write to a separate results/smoke/ prefix, a full run refuses a non-empty results/month=M/ unless overwrite is set, and the data bucket is versioned (D71, D72); the full 2026-10 month was rerun and its counts matched the first run.
**How:** Python (PySpark task entrypoint), Terraform (S3 versioning), GitHub Actions workflow inputs, ECS Fargate, Athena.
**Measured:** METRICS.md rows dated 2026-12-13: "Spark month job 2026-10 full month" rows (parse, sessions, speed-class, h1/h2, overlap), "Athena zz.parsed" / "zz.player_games", "Spark task 2026-10 full month: run time, s" and "vCPU-hours", "Rerun vs run 48808123282: stage counts differing", "Spark task 2026-10 days=1 smoke: run time, s" and "vCPU-hours".
**Unverified:** [cost in dollars: not measured]; the S4c join to engine labels.

## 2026-12-19 — qt-record-2026-10-family
**Built:** The loss-type family job ran end to end on AWS on the 2026-10 month (one zz-spark Fargate task, engine labels from S3) and printed H1, H2 and the four loss-type comparisons.
**How:** run-spark workflow job=family, PySpark local mode on ECS Fargate, S3, Stockfish 19 labels from the Lambda sample run (D73-D75).
**Measured:** METRICS.md rows dated 2026-12-19 "Discovery 2026-10:" (engine sample, funnel, losses per type, family comparisons, H1, H2, run time and vCPU-hours; run 50494082880).
**Unverified:** every result is discovery-month only; the holdout (Z2-S5) has not run.

## 2026-12-19 — qt-import-fixes
**Built:** The Chess.com import reads games again after the live API's PGN Link became a UUID, and the Lichess export retries a transient transport failure up to 3 attempts.
**How:** Go; game ID taken from the archive entry's `url` (chesscom.go withLink), typed `sources.StatusError`, retry with 5 s and 15 s waits in internal/history, httptest servers that abort the connection mid-body.
**Measured:** none
**Unverified:** a real Lichess export reset has not been reproduced; the retry is tested against aborted httptest connections only.

## 2026-12-22 — z2-s06-holdout-results
**Built:** The holdout confirmation ran end to end on AWS for the 2026-11 month (parse, Spark-on-Fargate month, loss-type family and confirm runs, engine sample on Lambda); its confirmation table is in METRICS.md and docs/findings.md drafts the results.
**How:** Go parser on ECS Fargate to S3, PySpark local mode on ECS Fargate (D68-D75), Athena count check, Stockfish 19 on AWS Lambda, the run-holdout GitHub Actions workflow (D76, D77), player-level Poisson bootstrap with Holm correction against a pre-registered plan.
**Measured:** METRICS.md rows dated 2026-12-22 for 2026-11 (count gate, parts written, "Spark month job", "Athena", "Spark task", "Spark family task", "Spark confirm task", and the "Holdout 2026-11:" engine, family, H1, H2 and confirmation rows; runs 50617152848 and 50972554035).
**Unverified:** Ryan has not reviewed docs/findings.md.

## 2026-12-23 — z2-s06b-findings-wording
**Built:** A simulation that runs synthetic players of known strength through the real session and estimator code and shows the tilt estimator is biased; the findings page now states the results with that limit.
**How:** Python, PySpark, Elo-style rating model, shared random draws across scenarios, player-level Poisson bootstrap, pytest in Docker.
**Measured:** METRICS.md rows dated 2026-12-22 named "Exploratory, never confirmed: Holdout 2026-11: confirmation, secondary ..." and rows dated 2026-12-23 named "Simulation, not data: ...".
**Unverified:** Ryan has not reviewed docs/findings.md. The simulation's inputs are assumptions, not fitted to the data.

## 2026-12-23 — z3-s02c-session-coach
**Built:** A signed-in player can turn following on and see the current session's actual score next to the score the ratings predicted; a test sends games through Kafka and the tracker and reads the page.
**How:** Go, server-rendered templates with a meta refresh, PostgreSQL (repeatable-read snapshot, row lock on the follow flag), Kafka (franz-go), an independent-game variance range, table tests and tests on real Postgres and Kafka.
**Measured:** none.
**Unverified:** no real Lichess game has reached the page; Ryan's check is in the PR.

## 2026-12-22 — z3-s02a-game-stream
**Built:** Games replayed from Parquet flow through a Kafka topic into a Go tracker that scores each against its expected result and stores points, sessions and offsets in Postgres; killed with SIGKILL and restarted, it leaves the same rows as an uninterrupted run.
**How:** Go, Kafka 4.3.2 (KRaft, one broker), franz-go consumer groups with one goroutine per partition, PostgreSQL transactions holding the results and the offset together, an offset check that fences stale consumers, crash and rebalance tests on real Kafka and Postgres in GitHub Actions, race detector.
**Measured:** METRICS.md rows dated 2026-12-22: "Tracker crash test".
**Unverified:** local and CI only, with synthetic games and the committed test inputs; no live games, no throughput measurement.

## 2026-12-22 — z3-s02b-lichess-events
**Built:** A follower that keeps a Lichess event stream open per signed-in player, fetches each finished game once, recovers games missed while disconnected, and sends them to the Kafka session tracker; run end to end against a fake Lichess.
**How:** Go, long-lived NDJSON streams with idle detection and capped jittered backoff, one goroutine per player, a shared rate-limited HTTP client, Kafka (franz-go), PostgreSQL, httptest fake of the Lichess API, race detector.
**Measured:** none.
**Unverified:** not yet run against Lichess; the event stream with the challenge:read scope alone.

## 2026-12-22 — z4-s01a-replayer
**Built:** Two commands that generate synthetic players' games and replay them through Kafka into the session tracker at a chosen rate, reporting throughput, end-to-end lag percentiles and consumer lag, with a Prometheus endpoint on the tracker.
**How:** Go, Kafka (franz-go), PostgreSQL, Parquet, a fixed-memory logarithmic histogram, CLOCK_MONOTONIC stamps in record headers, pprof-guided removal of a second JSON decode, a test on real Kafka and Postgres for per-player order and single commit.
**Measured:** none.
**Unverified:** smoke runs only; no load test against targets, nothing on AWS.

## 2026-12-23 — z3-s02e-chesscom-delay
**Built:** a command that measures how long finished Chess.com games take to appear in the public API and applies D11's 2-minute rule; tested against a fake archive only.
**How:** Go, conditional HTTP requests (ETag, If-None-Match), httptest with a fake clock.
**Measured:** none.
**Unverified:** a real run while Ryan plays.

## 2026-12-23 — z3-s01b-page-deadline
**Built:** When a database lookup stalls, pages answer with the site's error page after a fixed deadline instead of waiting for the stall to end; the sign-in callback keeps its own limit.
**How:** Go net/http middleware with context.WithTimeout; tests on a real Postgres that stall it with a table lock.
**Measured:** the METRICS rows dated 2026-12-23 named "Stalled-database test".
**Unverified:** not run against a paused Postgres under load on this branch.

## 2026-12-23 — z4-s01b-site-load
**Built:** one command starts the site and a throwaway Postgres in containers, seeds synthetic players, raises the request rate with k6, prints latency and errors per rate and removes what it started.
**How:** Go, pgx, PostgreSQL, Docker Compose with CPU and memory limits, k6 constant-arrival-rate scenarios, Bash.
**Measured:** none
**Unverified:** a measured run on the AWS host; no targets are set.

## 2026-12-23 — z2-s07-player-spread
**Built:** A Spark job that estimates how much the change after a losing run differs between players, and a simulation that compares its output with a known truth.
**How:** Python, PySpark, split-half covariance, inverse-variance weights, player-level Poisson bootstrap, exact decimal sums, synthetic players, pytest in Docker.
**Measured:** METRICS.md rows dated 2026-12-23 named "Simulation, not data: player spread: ...".
**Unverified:** The job has not run on real data or on AWS. The simulation's inputs are assumptions, not fitted to the data.

## 2026-12-23 — z3-s02f-tracker-outage
**Built:** The game tracker waits out a Postgres or Kafka outage and resumes by itself with every game scored once.
**How:** Go, retry loop with capped exponential backoff, SQLSTATE and Kafka error classification, PostgreSQL transactions holding results and offsets, outage tests through an in-process TCP proxy on real Kafka and Postgres, race detector.
**Measured:** none.
**Unverified:** local and CI only, with synthetic games.

## 2026-12-23 — z3-s02d-import-slices
**Built:** A player's history import reads only games not yet stored, saves as it goes so a failure resumes, and frees the shared request slot between batches; run end to end against a fake Lichess and a real Postgres.
**How:** Go, incremental sync with a time cursor and an overlap window, per-batch PostgreSQL transactions with idempotent inserts, a rate-limited single-slot HTTP client, httptest fake of the export API, race detector.
**Measured:** the METRICS rows dated 2026-12-23 named "Second import with nothing new".
**Unverified:** not yet run against Lichess or Chess.com.

## 2026-12-23 — z3-s02g-go-upgrade
**Built:** the site and tools build with Go 1.27.5 and patched modules, and CI scans for reachable vulnerabilities every week.
**How:** Go modules, Docker, GitHub Actions, govulncheck; a fix to the tracker supervisor's error classification for a pgx behavior change.
**Measured:** METRICS.md rows of 2026-12-23, reachable Go vulnerabilities before and after.
**Unverified:** the scheduled run and the AWS images on the new Go.

## 2026-12-23 — z3-s02h-profile-bias
**Built:** A repeatable simulation that shows how far the profile page's losing-streak numbers, and two alternatives, are from a known truth.
**How:** Go, synthetic players with seeded PCG generators, a bounded worker pool, the site's own `tilt.Build` and `tilt.Cells`, standard errors across players.
**Measured:** METRICS.md rows dated 2026-12-23 named "Simulation, not data: profile bias: ...".
**Unverified:** The model's constants are assumptions, not fitted to players. Ryan has not chosen what the page shows.

## 2026-12-24 — z3-s03a-serve-follows
**Built:** One server process signs players in, imports their history and follows their live Lichess games through one shared request slot, shows each player whether they are being followed, and answers a health check.
**How:** Go (goroutines with owned shutdown, atomic pointer, mutex-guarded state), Kafka (franz-go), PostgreSQL (pgx), server-rendered templates; tests that run the real binary against a fake Lichess and a stalling TCP proxy in front of Postgres.
**Measured:** none.
**Unverified:** not yet run against Lichess.

## 2026-12-24 — z3-s03c-import-resume
**Built:** Waiting and running history imports continue by themselves after the site restarts; run end to end against fake sites and a real Postgres.
**How:** Go, a PostgreSQL job table with cascading delete and an attempt counter against crash loops, context-based shutdown handling, race detector.
**Measured:** none.
**Unverified:** no restart during a real import from Lichess or Chess.com.

## 2026-12-24 — z3-s03d-tracker-alarms
**Built:** The tracker's metrics use fixed memory without a report and say how old the consumer lag is; four tracker alarms are unit-tested in CI.
**How:** Go, Prometheus text format and alerting rules, promtool rule tests in a digest-pinned Docker image, GitHub Actions.
**Measured:** none.
**Unverified:** no Prometheus server has run; alarms are not sent anywhere.

## 2026-12-24 — z3-s03e-first-page
**Built:** a first page that explains the site, shows an example and names the permission asked for; links from the home and profile pages to the session page.
**How:** Go html/template, CSS without scripts, web tests against a fake Lichess and real Postgres.
**Measured:** none.
**Unverified:** a real phone; Lichess's real consent screen.

## 2026-12-24 — z3-s03g-signup-count
**Built:** One command prints first sign-ins per day and in total, and the count stays when a player deletes their data.
**How:** Go, PostgreSQL upsert in the sign-in transaction, SQL migration with a one-time fill, repeatable-read snapshot, tests on real Postgres including 20 concurrent sign-ins.
**Measured:** none.
**Unverified:** local and CI only, with synthetic players.

## 2026-12-24 — z3-s03h-departed-players
**Built:** The session tracker counts queued messages of players who deleted their data apart from broken ones, and logs why messages were not scored.
**How:** Go, structured logging with slog written after the PostgreSQL commit, tests on real Kafka and Postgres.
**Measured:** none
**Unverified:** local and CI only, synthetic games; no alarm run against it.

## 2026-12-24 — z3-s03i-profile-honest
**Built:** The profile page says under each losing-run table that the number can hide a real drop, and by how much in the simulation.
**How:** Go templates; constants checked by a test against the recorded simulation rows.
**Measured:** none
**Unverified:** The page has not been looked at on a phone or a 380 px browser window.

## 2026-12-24 — z3-s03j-play-check
**Built:** One command starts the site and the tracker, watches three games go through and reports pass or the failed check; run against a fake Lichess.
**How:** Bash (process groups, signal traps), Go, PostgreSQL read-only queries, Kafka consumption without a group (franz-go), log masking, tests on real Postgres and Kafka.
**Measured:** none.
**Unverified:** no real sign-in or game yet.

## 2026-12-24 — z4-s02-load-runner
**Built:** a GitHub workflow that loads the profile page and the session tracker at once under the live memory limits, judges targets written down first and shows CPU profiles and Postgres statement times.
**How:** Go, k6, Kafka, PostgreSQL (`pg_stat_statements`), Docker Compose (`cpuset`, memory limits), pprof, GitHub Actions.
**Measured:** METRICS.md rows of 2026-12-24 whose metric starts with "Load test".
**Unverified:** no run on AWS; no rate has been found at which a target is missed; the longer list of factors has no recorded run.

## 2026-12-24 — z4-s03-launch-ready
**Built:** The site shows the findings at /findings without sign-in, from the same document as the repository; the README opens with the results.
**How:** Go (go:embed, a converter for a small subset of Markdown, html/template), a test that checks the README's links.
**Measured:** none
**Unverified:** The page on a real screen and phone; the README's diagram on GitHub.

## 2026-12-24 — z4-s02b-load-limit
**Built:** the combined load test now finds a rate that is missed and records CPU use, CPU profiles and Postgres statement times at that step.
**How:** Go, k6, Kafka, PostgreSQL (`pg_stat_statements`), Docker Compose (`cpuset`, memory limits), pprof, GitHub Actions.
**Measured:** METRICS.md rows of 2026-12-25 whose metric starts with "Load test".
**Unverified:** no run on AWS; one run of this code.

## 2026-12-25 — z3-s03q-stuck-players
**Built:** A followed player whose token cannot be used is asked to sign in again, account deletion has a deadline, and a missed-games export that times out keeps what arrived.
**How:** Go context deadlines, AES-GCM open failure handling, ascending Lichess export with a follow mark, tests with a paced fake Lichess and locked Postgres tables.
**Measured:** none.
**Unverified:** fake Lichess and local Postgres and Kafka only.

## 2026-12-24 — z4-s04-result-chart
**Built:** One chart of the four main results against the floor set in advance, in the README and on /findings.
**How:** Go (standard library), SVG generated from METRICS.md rows, a golden test against the committed file.
**Measured:** none
**Unverified:** The chart on GitHub and on a real phone.

## 2026-12-25 — z3-s03r-signups-and-metrics
**Built:** The main binary prints the sign-up counts, and the tracker reports messages from players who deleted their data.
**How:** Go, pgx, PostgreSQL, a Prometheus counter.
**Measured:** none.
**Unverified:** Neither has run on the live host.

## 2026-12-27 — z3-s04-fast-import
**Built:** Lichess imports download with the player's own token, falling back to anonymous; a waiting player sees how many are ahead.
**How:** Go, net/http bearer requests through the one-request client, AES-GCM sealed tokens in PostgreSQL, tests against a fake Lichess.
**Measured:** none
**Unverified:** nothing ran against lichess.org or AWS; the real download speed.

## 2026-12-28 — z4-s10-example-page
**Built:** a public /example page showing an invented player's session and profile, and link-preview tags with a picture on every page.
**How:** Go templates, `coach.Summarize` and `section.fill` on fixed inputs, a `baseURL` template function, `img-src 'self'` in the content policy.
**Measured:** none
**Unverified:** the live page on a phone and the preview in a chat app.

## 2026-12-28 — z3-s05-game-delay
**Built:** the site measures the time from Lichess's "game finished" event to the game being in Kafka, and an alarm fires when players want following and no connection is open.
**How:** Go, a hand-written Prometheus histogram and counters, a Prometheus rule with promtool tests, a Grafana panel, tests against real Kafka and PostgreSQL with a fake Lichess.
**Measured:** none
**Unverified:** no real game has been timed; the alarm and the panel have not run on AWS.

## 2026-12-28 — z3-s06-import-turns
**Built:** history imports of several players take turns, one slice each, so a short history is ready without waiting for a long one.
**How:** Go, one worker over a mutex-guarded line of resumable jobs, PostgreSQL, race-detector tests against a fake Lichess that records the request order.
**Measured:** none
**Unverified:** nothing ran against lichess.org or AWS.

## 2026-12-28 — z3-s07-follow-places
**Built:** when every place for live following is taken, a player idle for an hour gives theirs to one who is waiting, and someone with their session page open goes first.
**How:** Go, a waiting line and idle times in the follower's memory, a movable test clock, tests against real Kafka and PostgreSQL with a fake Lichess.
**Measured:** none
**Unverified:** not run on the live site, against real Lichess, or with 20 or more players.
