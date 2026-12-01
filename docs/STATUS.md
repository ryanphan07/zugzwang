# Status
Last session: 2026-12-01, Z1-S3 (PR #5)

## Phase & state
Z1 (D1-D16): build work done; waiting on plan approval. History readers, Hugging Face reconciliation and the counts-only dry run are done.
Z1: S1 sample + parser [x] (PR #1)  S2 analysis plan + local PySpark [x] (PR #3)  S3 history readers + reconcile + dry run [x] (PR #5, awaiting review)  plan approved [ ]  Chess.com OAuth applied [x] (2026-11-30, awaiting approval)

## Done this session
- internal/history (D33, D34): Lichess and Chess.com readers, NormalizeChessCom, refusal of any account other than ZZ_CHESSCOM_USER / ZZ_LICHESS_USER; synthetic fixtures under testdata/history. internal/sources: GetRange (only 206 is accepted), GetAccept, WithSleep.
- internal/reconcile (D35): footer and UTCDate statistics over range requests, 200 MB cap, holdout refusal. internal/parse: Options.Normalize (nil for Lichess), Stats.GamesByDate, ToDir, OUT/_parse_stats.json. Lichess goldens and the Parquet fixture are unchanged.
- cmd/zugzwang `history` and `reconcile`; `make my-history`, `make reconcile`; CLAUDE.md Commands; README; D33-D36.
- Dry run: 2026-10 days 1-3 sample, parse, and spark-local twice; history for both sites, then spark-local on each. Reconcile on 2025-09 days 1-3 (METRICS.md).
- Resolved: the sample time-ordering question (all 3 reconciled days matched, so the stop-at-the-first-later-date cutoff loses nothing); "Not verified: spark-local rerun" (summary.json identical); "data/ holds the sample" (deleted, 19611085804 bytes freed; data/personal kept).

## Deviations from brief
- Hugging Face has no 2026 files; its newest month is 2025-09, so neither 2026-10 nor the fallback 2026-09 exists there. Reconciled 2025-09 days 1-3 from a bounded `make sample` instead.
- The datasets-server /filter returned "the dataset index is loading", so the counts use method (b): Parquet footers and row-group statistics.
- The parser's per-day counts needed a home in OUT, so `make parse` now writes OUT/_parse_stats.json (Spark skips files that start with _). This is not a Parquet schema change.
- Chess.com unrated games are skipped and counted as a reader-only reason, `unrated`, to match Lichess's rated=true. Daily games count as no_clock, other `rules` values as variant.
- The first 2025-09 download was reset by the server after 2757354580 bytes; the second attempt completed.

## Checks
- `make check`: lint pass; `go test -race -count=1 -v ./...`: 46 top-level tests, 196 including subtests, 0 fail; spark-check ruff pass, pytest 35 passed.
- Reconcile 2025-09: UTCDates 01, 02 and 03 have 0 difference each; 40154960 bytes and 25 requests to Hugging Face. Spark and history counts and wall times: METRICS.md. No estimator was run (D36).
- `make my-history` run twice per site: the Parquet sha256 is identical; the second Chess.com run made 1 request (the archive list) and fetched 0 archives.
- CI: see the PR checks.

## Not verified
- The job on Glue (Z2). No estimator has run on real data (by design). 2026-10 itself is not reconciled until Hugging Face publishes it.

## Open issues and questions
- Planning: Ryan's Lichess history runs up to 2026-11-30, so it includes his own games from the holdout month (D23 covers only the population file). Should personal history stop before 2026-11? Only counts were looked at.
- Planning: the loss-type family evaluates bullet and blitz only (docs/analysis-plan.md, Hypotheses). Change before merging the plan if rapid and classical should count.
- internal/parquetout/parquetout.go:86: a crash during the output swap leaves partial output until a rerun; internal/parse/parse.go writeStats has the same window for _parse_stats.json. Duplicate games within one input are not removed.
- internal/history/normalize.go: a Chess.com Termination wording not in the list fails as a parse error (0 such games in 5612).
- CI's spark job builds the image from scratch every run (no layer cache).
- LSP: Pyright cannot resolve pyspark (no host venv); `make spark-check` is the gate.

## Suggested next session
The experience-bank block for Z1 (planning chat), then Z2 foundation Terraform (Opus).
