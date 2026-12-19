testdata/ holds small committed fixtures: Lichess games with player names replaced, and synthetic Chess.com data. See CLAUDE.md, Data and account rules.

- `pgn/`: one hand-written Lichess-format game per file. Every username is synthetic and starts with `zzfx_` (any case); the no-names test relies on that. Most use the current `Site` form, `https://lichess.org/game/<id>`; 03 and 05 keep the older one without `game/`.
- `golden/`: the expected parser output for each file in `pgn/`, with the test salt. Rewrite with `go test ./internal/... -update` and review the diff.
- `parquet/fixtures/`: the parser's Parquet output for all of `pgn/` with the test salt (internal/parse TestParquetFixture). The Spark tests read it, so it is the contract between the Go parser and the PySpark job. Rewrite with `go test ./internal/parse -update`.
- `engine/`: UCI transcripts the fake engine (internal/uci/ucitest) replays in unit tests. `stockfish19_sample.uci` is recorded from Stockfish 19 (Threads=1, Hash=16, depth 18; info lines below depth 16 trimmed) plus one crafted answer with no depth-18 line; `flat.uci` is synthetic.
- `golden/engine_labels.json`: the labels the real Stockfish in the engine image gives the losses in `parquet/fixtures/` (D59). Rewrite with `make engine-check UPDATE=1` and review the diff; unit tests never run Stockfish.
- `parquet/tilt/`: the inputs of the Go and Spark parity test (D80): the parser's output for both sites in `history/`, and synthetic session edge cases. Rewrite with `go test ./internal/tilt -update`, then `make tilt-golden`.
- `golden/tilt_sessions.json`: sessions.py's per-game columns for those inputs. Rewrite with `make tilt-golden` and review the diff.
