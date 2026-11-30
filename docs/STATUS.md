# Status
Last session: 2026-11-30, Z1-S1 (PR #1)

## Phase & state
Z1 (D1-D16): in progress. Sample download and parser built and run on one real day.
Z1: S1 sample + parser [x] (PR #1, awaiting review)  S2 analysis plan + local PySpark [ ]  S3 history readers + reconcile + dry run [ ]  plan approved [ ]  Chess.com OAuth applied [ ]

## Done this session
- internal/{pgn,features,parquetout,sample}, cmd/zugzwang `sample` and `parse`, `make sample`, `make parse` (+ tests).
- internal/sources (HTTP client), internal/config (.env), internal/parse (pipeline), internal/testflag; testdata/pgn (18), testdata/golden.
- go.mod/go.sum: klauspost/compress, parquet-go. docs/decisions.md D17-D21, METRICS.md Pipeline rows, CLAUDE.md Commands and phase line.
- Fixed (a9dd666): the first real parse wrote 0 rows because current files write Site as `lichess.org/game/<id>`.
- Resolved: `make check` now passes in Ryan's WSL environment.

## Deviations from brief
- Extra packages: sources (required by CLAUDE.md), config (loads .env without overriding set variables), parse (pipeline), testflag (so `-update` works across `./internal/...`).
- D21: UltraBullet counts as bullet; correspondence drops as no_clock; a game with any move lacking %clk drops; moves_san is bare space-separated SAN; DAYS cannot cover a whole month.
- data/raw/ holds Lichess's PGN, so it contains usernames; "no username in data/" holds for parser output only.
- 18 hand-written fixtures. Parse ran twice on the real sample (before and after the fix); METRICS has the second. Drop rows count games, not rows.
- parquet-go held at v0.25.1 (D19) and brings indirect modules.

## Checks
- `make check` (lint, `go test -race ./...`): pass. `go test -race -count=1 -v ./...`: 34 top-level tests pass, 156 including subtests, 0 fail, 0 skip.
- `go test ./internal/pgn -fuzz '^FuzzParse$' -fuzztime 45s`: pass, 7447657 execs (at 9409909's parser, before the Site fix).
- `make parse` on the concatenated fixtures, run twice: identical sha256.
- Real output, pyarrow script (not committed): 6024142 distinct (game_id, color); 0 values outside the allowed shape in game_id, player_key, opponent_key, color, speed, eco, moves_san; utc_start 2026-10-01 00:00:00 to 23:59:59 UTC; 7 files, 1177258605 bytes (`stat`).

## Not verified
- Spark reading the Parquet (read only by parquet-go and pyarrow). Rerun idempotency and 429 handling are tested on fixtures and a local server only.
- The no-names check on real output is by column shape; it did not search for each username. opening and termination are copied from their headers.

## Open issues and questions
- internal/parse/parse.go:177: if a format change breaks every game, parse exits 0, replaces OUT with an empty file and logs a line per game. Should a high error share fail the run?
- internal/parquetout/parquetout.go:86: a crash during the output swap leaves partial output until a rerun. Duplicate games within one input are not removed.
- Z1-S2: discovery and holdout months, trap-opening list and effect floor are not fixed. 2026-10 day 1 has now been parsed (counts, speeds, dates seen; no outcomes), which matters if it is picked as holdout. Decide whether bullet excludes UltraBullet.
- data/ keeps the sample and its Parquet on disk (sizes above and in METRICS.md); delete when no longer needed.
- Chess.com OAuth application not submitted yet (Ryan, Z1).

## Suggested next session
Z1-S2: analysis plan and local PySpark.
