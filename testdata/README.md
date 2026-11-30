testdata/ holds small committed fixtures: Lichess games with player names replaced, and synthetic Chess.com data. See CLAUDE.md, Data and account rules.

- `pgn/`: one hand-written Lichess-format game per file. Every username is synthetic and starts with `zzfx_` (any case); the no-names test relies on that.
- `golden/`: the expected parser output for each file in `pgn/`, with the test salt. Rewrite with `go test ./internal/... -update` and review the diff.
