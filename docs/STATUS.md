# Status
Last session: 2026-12-19, qt-import-fixes: Chess.com import and Lichess export fixes from Ryan's `make serve` log
## Phase & state
Z3 started (S1, local only) while Z2's last runs finish. `make serve` runs sign-in, import and profiles; no real sign-in has happened yet. The 2026-10 family results are in METRICS.md as discovery results; the holdout has not run.
Z1: done (PRs #1, #3, #5). Chess.com OAuth: denied 2026-12-05, D78 is the fallback
Z2: S1 [x] S2 [x] S3 [Glue blocked, D57] S3b [x] S3c [x] S4a [x] S4b [x] S4c [x] S5 holdout [ ]
Z3: S1 sign-in and profiles [PR #22 merged; Ryan's sign-in pending]  S2 stream, tracker, nudges, Chess.com delay test [ ]  S3 deploy, cohort curves [ ]

## Done this session
- internal/history/chesscom.go: bug A. Chess.com's live PGN Link header is now a UUID (https://www.chess.com/game/live/<uuid>); the archive JSON "url" still ends in the number. `chessComStream` now writes the entry's url into the PGN's Link (`withLink`), so the ID source is explicit. On Ryan's cached archives Link equalled url for all 5509 PGNs, so the game ID is unchanged: no D20/D34 change.
- internal/history/lichess.go, history.go, internal/sources/sources.go: bug B. Export tried up to 3 times, waits 5 s then 15 s (Options.Sleep, injectable), only for 5xx, resets, unexpected EOF and HTTP/2 stream errors; never a 4xx, a 429 or a cancelled ctx. `sources.StatusError` replaces the formatted status error (same text).
- internal/history/history_test.go: UUID-Link rows equal numeric-Link rows; withLink table; retry once then succeed, 3 attempts then fail, 502 retried, 404 and 401 not, 429 not retried.
- docs/resume_log.md: entry added.
## Deviations from brief
- Task 1: with the old cached archives `make my-history SITE=chesscom` passed (0 parse errors); it failed only in a fresh data dir (ZZ_DATA_DIR set to a scratch directory), as `make serve` imports do. Real header names: Black BlackElo CurrentPosition Date ECO ECOUrl EndDate EndTime Event FEN Link Result Round SetUp Site StartTime Termination TimeControl Timezone UTCDate UTCTime Variant White WhiteElo. Link shape: https://www.chess.com/game/live/<uuid with digits as 9>; JSON url: https://www.chess.com/game/live/<11-12 digits as 9>.
- The brief said "numeric part of url if the PGN lacks Link"; the PGN has a Link, so the url is always used for live games.
- Removed an untracked stray file named `=1` in the repo root (empty shell-redirect leftover, not mine) while cleaning up.

## Checks
- `make check`: exit 0; ruff pass; pytest 87 passed, 1 skipped (7m00s).
- Fresh-dir `make my-history SITE=chesscom` after the fix: games_read 5612, rows_written 10632, parse_errors 0, dropped variant 105 / no_clock 32 / unrated 159, archives_fetched 59 (same counts as the cached run).

## Not verified
- Ryan re-runs the import in `make serve` (Chess.com and Lichess). A real HTTP/2 INTERNAL_ERROR reset is matched by its message text ("stream error"), tested only with aborted HTTP/1.1 connections.
- A real Lichess sign-in, revoke and profile rebuild (Your steps in PR #22). That /api/stream/event accepts challenge:read alone (D79).
- Holdout confirmation of every 2026-10 result (Z2-S5). No test covers the zz-spark role's reads of engine/ on real S3.

## Open issues and questions
- Planning: gap cells only after a loss, as H2 does? A rating band on cohort_curves (D80)? Before Z3-S3. Add games and players per group to loss_type_family.json before S5 (D75, estimate.family)?
- One request slot: a long import blocks other sign-ins; exports run at the anonymous rate (D79). Decide before launch.
- Go 1.25 bump: pgx advisories (D79); internal/labels/replay.go replayMu (D61, needs a corentings/chess fix).
- Merging changes the parser and engine image tags (terraform.yml PARSER_PATHS, ENGINE_PATHS), and any change to spark/zugzwang replaces the zz-spark task definition (D69): the aws-apply run waits for approval.
- internal/enginerun/dispatch.go recordedGBs misses an earlier check's billing; invokeOnce stores no failed invocation's billing (D64); no TLS test in the engine image. AWS denies Glue CreateJob (case 179661965000557); Graviton waits for the provider (D52).
- Cancelling run-month, run-glue or run-spark never stops the AWS task (D68); run-month.sh does not refuse while zz-spark runs. Month parse: no resume (D50), bottleneck unmeasured (D49). Budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- parquetout.go Commit swap window; parse.go writeStats; duplicate games in one input not removed; history/normalize.go fails on an unlisted Termination; CI spark jobs have no layer cache; test_task.py end-to-end tests take about a minute each; Pyright cannot resolve pyspark or pytest.
## Suggested next session
Z2-S5 (holdout 2026-11 confirmation), or Z3-S2 (event stream, Kafka, tracker, Chess.com delay test).
