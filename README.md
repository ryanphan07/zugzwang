# Zugzwang

When should you stop playing chess for the night? Zugzwang measures whether tilt is real across Lichess's open game database, finds which kinds of losses tilt players (blunders, time trouble, cheeky openings and traps, opponents who drag out a won game), and gives signed-in Chess.com and Lichess players a personal tilt profile and a nudge between games.

**Status:** phase Z2 (AWS). Z1 is done (parser, analysis plan, local PySpark, history readers). Z2 S1-S4b are done (Terraform foundation, month parse on ECS Fargate, Spark month job on Fargate, engine labels on Lambda); S4c, joining engine labels to the month analysis, is next. Sign-in, Kafka and nudges (Z3) are not built. See [docs/plan.md](docs/plan.md) for the plan and [docs/STATUS.md](docs/STATUS.md) for where things stand. Results will appear in [METRICS.md](METRICS.md).

Zugzwang is not affiliated with Chess.com or Lichess.

## Planned architecture
- **Batch lane:** a Go parser turns Lichess's monthly PGN files into Parquet on S3; Stockfish on AWS Lambda checks sampled losses; PySpark in Spark local mode on one ECS Fargate task (Glue is blocked for this account, D57; D68-D70) builds sessions, rating-expected scores and tilt curves.
- **Live lane:** signed-in players' games flow through Kafka to a Go session tracker, which nudges them between games on a live page and through ntfy.
- Everything runs on AWS through Terraform, on the free plan.

## Develop
Requires Go 1.24 and Docker (the Spark checks run in a container). On WSL Ubuntu, first run `sudo apt install -y build-essential`: `go test -race` needs cgo and a C compiler.
```
make check         # gofmt, go vet, go test -race, then ruff and pytest for spark/ in Docker
make build         # bin/zugzwang
make spark-local IN=<parquet dir> OUT=<dir>   # the PySpark sessions job on parser output
```

### Your own history and the count check
Set `ZZ_CONTACT_EMAIL`, `ZZ_PLAYER_SALT`, `ZZ_CHESSCOM_USER` and `ZZ_LICHESS_USER` in `.env` (see `.env.example`), then:
```
make my-history                 # both sites; SITE=chesscom or SITE=lichess for one
make spark-local IN=data/personal/chesscom/parquet OUT=data/personal/chesscom/spark
make reconcile IN=<parse OUT dir> MONTH=YYYY-MM   # parser games per day vs Lichess's Hugging Face copy
```
`make my-history` reads only the two configured accounts, one request at a time, and writes Parquet under `data/personal/<site>/parquet` (git-ignored); opponents appear only as salted hashes. Rerunning it fetches only the Chess.com archive list and the current month, and gives the same Parquet. `make reconcile` reads Parquet footers and date statistics from Hugging Face with range requests (at most 200 MB) and exits non-zero if any day's counts differ.

## Infrastructure
AWS infrastructure is Terraform under [infra/](infra/): a one-time bootstrap ([infra/bootstrap/README.md](infra/bootstrap/README.md)) for remote state and GitHub OIDC roles, and the main stack (S3, ECR, IAM, a VPC without a NAT gateway, budget alarms, and an ECS cluster for the month parse) that CI plans on every pull request. Nothing is applied until Ryan runs the bootstrap and approves the `aws-apply` environment; priced resources are listed in [docs/budget.md](docs/budget.md).

The month parse runs the same Go parser in one ECS Fargate task: it streams Lichess's monthly file over HTTPS (one connection, never stored) and uploads Parquet parts to `s3://zz-data-*/parquet/month=YYYY-MM/`, then `_parse_stats.json` and a `_SUCCESS` marker last. The image is built from the root `Dockerfile` and pushed to ECR by the Terraform apply job; a run starts only from the `Run month parse` workflow (`gh workflow run run-month.yml -f month=YYYY-MM [-f days=n]`), after Ryan approves `aws-apply`. The holdout month is refused by both the workflow and the parser.

## How it's built
Ryan designs and directs the work; Claude Code implements it in scoped sessions, one pull request each, reviewed before merge. Decisions and their tradeoffs are in [docs/decisions.md](docs/decisions.md).

## License
MIT
