# Zugzwang

When should you stop playing chess for the night? Zugzwang measures whether tilt is real across Lichess's open game database, finds which kinds of losses tilt players (blunders, time trouble, cheeky openings and traps, opponents who drag out a won game), and gives signed-in Chess.com and Lichess players a personal tilt profile and a nudge between games.

**Status:** early build (phase Z1). See [docs/plan.md](docs/plan.md) for the plan and [docs/STATUS.md](docs/STATUS.md) for where things stand. Results will appear in [METRICS.md](METRICS.md).

Zugzwang is not affiliated with Chess.com or Lichess.

## Planned architecture
- **Batch lane:** a Go parser turns Lichess's monthly PGN files into Parquet on S3; Stockfish on AWS Lambda checks sampled losses; PySpark on AWS Glue builds sessions, rating-expected scores and tilt curves.
- **Live lane:** signed-in players' games flow through Kafka to a Go session tracker, which nudges them between games on a live page and through ntfy.
- Everything runs on AWS through Terraform, on the free plan.

## Develop
Requires Go 1.24 and Docker (the Spark checks run in a container). On WSL Ubuntu, first run `sudo apt install -y build-essential`: `go test -race` needs cgo and a C compiler.
```
make check         # gofmt, go vet, go test -race, then ruff and pytest for spark/ in Docker
make build         # bin/zugzwang
make spark-local IN=<parquet dir> OUT=<dir>   # the PySpark sessions job on parser output
```

## How it's built
Ryan designs and directs the work; Claude Code implements it in scoped sessions, one pull request each, reviewed before merge. Decisions and their tradeoffs are in [docs/decisions.md](docs/decisions.md).

## License
MIT
