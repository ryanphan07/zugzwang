# Status
Last session: 2026-12-09, Z2-S4a engine labels (branch z2-s04a-engine-labels, PR #13)

## Phase & state
Z2 in progress. The Stockfish loss labeler works locally and in its image; Glue stays off (D57).
Z1: S1 [x] (PR #1)  S2 [x] (PR #3)  S3 [x] (PR #5)  plan approved [x]  Chess.com OAuth applied [x] (awaiting approval)
Z2: S1 [x] (PRs #6, #7)  S2 [x] (PR #8)  S3 [blocked: Glue jobs denied, D57]  S4a local labeler [x] (PR #13)  S4b Lambda fan-out [ ]  S5 holdout [ ]

## Done this session
- internal/uci: Stockfish process client (handshake, Threads/Hash, ucinewgame, `go depth`, last depth-18 score; killed on cancel). ucitest: fake engine (re-exec of the test binary) replaying testdata/engine/*.uci.
- internal/labels: Replay (SAN to UCI, promotions, queens, mate/stalemate), Window, WinPct, Evals, Classify (D59); Dir: bounded pool, one engine per worker, in-order writer, skip reasons, -limit, player filter, _label_stats.json (D60, D62).
- internal/parquetout: Writer is generic over the row type. internal/config: ZZ_STOCKFISH_PATH. cmd/zugzwang: `label`.
- engine/Dockerfile (Stockfish 19 pinned by SHA-256, non-root); Makefile engine-image, label, engine-check; CI job `engine`; testdata/golden/engine_labels.json.
- docs: D58-D62, analysis-plan.md "Engine rules (D59)", plan.md Z2 step 4 split, CLAUDE.md, .env.example, testdata/README.md, METRICS.md, resume_log.md.

## Deviations from brief
- No AVX2 binary: Stockfish 19 publishes only stockfish-linux-x86-64-universal, which picks its instruction set at run time (D59).
- corentings/chess v2.3.3, not the latest v2.6.1: v2.3.4+ needs Go 1.25 and v3 is beta only. v2.3.3 is not safe for concurrent use, so Replay holds a mutex (D61).
- Personal Parquet holds both players' rows (D34), so Ryan chose to add `-site` / `SITE=` (D62) to keep his own losses. A 50-loss probe before that labelled opponents' losses too; its output was overwritten.
- Real runs used LIMIT=500 on both sites: the full runs would take an estimated 2.3 h (Lichess) and 2.6 h (Chess.com).
- The safety check blocked a first engine-check that removed data/engine-check; the target now relies on output replacement (D20) and removes nothing.

## Checks
- `make check`: exit 0; lint pass; go test -race: 259 tests and subtests passed, 0 failed (go test -json); spark-check: ruff pass, pytest 46 passed.
- `make engine-check`: pass; all-worker and 1-worker runs byte-identical; equal to the golden labels (8 labelled fixture losses).
- Real data: two Lichess LIMIT=32 reruns gave byte-identical Parquet. Real runs: METRICS.md rows dated 2026-12-09 "Engine labels, Ryan ...".
- Each run's _label_stats.json wall time exceeds the shell's `time` of the make call (Lichess 1867.0 s vs 28m21s); the cause is not established (WSL or Docker clock?).

## Not verified
- CI's engine job on a GitHub runner's CPU (another instruction set than this machine's avx512icl): the golden labels must still match. If they do not, stop and report; never loosen.
- Seconds per loss with one engine per core and no SMT contention (S4b must measure Lambda's own time per loss).

## Open issues and questions
- data/personal/lichess/labels-rerun/ (32-loss determinism check) is left in git-ignored data/; delete it when convenient. internal/labels/replay.go replayMu: drop it only after Go 1.25 and a corentings/chess release that fixes the races (D61).
- AWS denies Glue CreateJob (support case 179661965000557); where the Spark month job runs is open (D57). Graviton waits for the provider (D52). A --days Glue run replaces results/month=M/ until the next full run (D53).
- The month parse has no retry or resume (D50); its bottleneck is unmeasured (D49). A run past GitHub's 6-hour limit needs a run-month rerun with task_id; cancelling run-month or run-glue does not stop the AWS run. The monthly budget misses a slow burn (D38); /aws-glue/* logs have no retention.
- internal/parquetout/parquetout.go Commit swap crash window and internal/parse/parse.go writeStats: unchanged. Duplicate games within one input are not removed. internal/history/normalize.go: an unlisted Chess.com Termination fails as a parse error. CI's spark job has no layer cache; Pyright cannot resolve pyspark or pytest.

## Suggested next session
Z2-S4b: the engine image on Lambda, measured cost of one check, engine sample size (D6), population sample, labels joined in Spark.
