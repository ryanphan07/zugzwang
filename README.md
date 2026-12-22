# Zugzwang

When should you stop playing chess for the night? Zugzwang measures whether tilt is real across Lichess's open game database, finds which kinds of losses tilt players (blunders, time trouble, cheeky openings and traps, opponents who drag out a won game), and gives players who sign in with Lichess a personal tilt profile and a nudge between games.

**Status:** phase Z2 (AWS). Z1 is done (parser, analysis plan, local PySpark, history readers). Z2 S1-S4b are done (Terraform foundation, month parse on ECS Fargate, Spark month job on Fargate, engine labels on Lambda); S4c, joining engine labels to the month analysis, is next. Z3 has started: Lichess sign-in and personal profiles run locally; Kafka and nudges are not built. See [docs/plan.md](docs/plan.md) for the plan and [docs/STATUS.md](docs/STATUS.md) for where things stand. Results will appear in [METRICS.md](METRICS.md).

Zugzwang is not affiliated with Chess.com or Lichess.

## Planned architecture
- **Batch lane:** a Go parser turns Lichess's monthly PGN files into Parquet on S3; Stockfish on AWS Lambda checks sampled losses; PySpark in Spark local mode on one ECS Fargate task (Glue is blocked for this account, D57; D68-D70) builds sessions, rating-expected scores and tilt curves.
- **Live lane:** signed-in players' games flow through Kafka to a Go session tracker, which nudges them between games on a live page and through ntfy.
- Everything runs on AWS through Terraform, on the free plan.

## Develop
Requires Go 1.24 and Docker (the Spark checks run in a container). On WSL Ubuntu, first run `sudo apt install -y build-essential`: `go test -race` needs cgo and a C compiler.
```
make check         # gofmt, go vet, go test -race (starts Postgres and Kafka in Docker), then ruff and pytest for spark/ in Docker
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

### Run the site
Sign-in with Lichess, history import and personal profiles run locally against Postgres in Docker; nothing is deployed yet. Set `ZZ_CONTACT_EMAIL` and `ZZ_PLAYER_SALT` in `.env` as above, add a token key, and start it:
```
echo "ZZ_TOKEN_KEY=$(openssl rand -base64 32)" >> .env
make serve         # starts Postgres (127.0.0.1:5440), then the site on http://localhost:8080
docker compose down        # stops Postgres; add -v to delete its data
```
| Variable | Default | What it is |
| --- | --- | --- |
| `ZZ_TOKEN_KEY` | none; `serve` refuses to start | 32 bytes, base64: encrypts stored Lichess tokens |
| `ZZ_DATABASE_URL` | the Postgres in `compose.yaml` | where accounts, games and profiles live |
| `ZZ_BASE_URL` | `http://localhost:8080` | the address you open; the OAuth redirect is under it |
| `ZZ_LISTEN` | `:8080` | the address the server binds |

Only you can see your profile, and "Sign out and delete my data" removes every row and revokes the token. The profile of the account in `ZZ_LICHESS_USER` also shows the Chess.com account in `ZZ_CHESSCOM_USER`; no other profile shows Chess.com games. The session rules are the research job's, ported to Go and checked against it game by game ([D78-D80](docs/decisions.md)).

### Run the game stream
Finished games go through a local Kafka topic, `game-results`, to a tracker that scores each one with the same session rules and writes `game_points` in Postgres. It is local only and nothing feeds it live games yet.
```
make tracker       # starts Kafka (127.0.0.1:5441) and Postgres, then the tracker; Ctrl-C finishes the batch and stops
bin/zugzwang replay-games -in data/personal/lichess/parquet -user <your Lichess ID>   # after signing in once; safe to repeat
```
`ZZ_KAFKA_BROKERS` (default `127.0.0.1:5441`) names the brokers. A batch's points, player states and next Kafka offset commit in one Postgres transaction, so a tracker killed at any point resumes with no game lost or scored twice; a test kills it with SIGKILL and compares every row with an uninterrupted run.

### Load the game stream
`zugzwang loadgen` writes synthetic players' games as Parquet (no real games, players or names), and `zugzwang replay` sends them through Kafka into a tracker it starts, at a chosen rate.
```
make load-smoke    # 30 seconds, only to show that the tool works
bin/zugzwang loadgen -out data/load/games -players 1000 -games 40000 -seed 1
bin/zugzwang replay -in data/load/games -rate 0 -duration 30s -out data/load/run    # -rate is events/s; 0 is as fast as possible
```
An event is one message, a player's or the opponent's row of a game. The report (`report.json` and a short table) has the events per second the tracker handled, the lag from produced to committed in Postgres (p50, p95, p99, maximum) and the consumer group's lag each second. `-metrics-port` serves the same numbers in Prometheus's format, and Go's pprof, on 127.0.0.1 only. A replay removes the users of its database (`ZZ_DATABASE_URL`, with the salt and brokers from the same settings as the tracker's) and refuses one where anyone has signed in; `make load-smoke` makes its own. Lag is measured with the machine's monotonic clock, so the replayer and the tracker run on one machine.

## Infrastructure
AWS infrastructure is Terraform under [infra/](infra/): a one-time bootstrap ([infra/bootstrap/README.md](infra/bootstrap/README.md)) for remote state and GitHub OIDC roles, and the main stack (S3, ECR, IAM, a VPC without a NAT gateway, budget alarms, and an ECS cluster for the month parse) that CI plans on every pull request. Nothing is applied until Ryan runs the bootstrap and approves the `aws-apply` environment; priced resources are listed in [docs/budget.md](docs/budget.md).

The month parse runs the same Go parser in one ECS Fargate task: it streams Lichess's monthly file over HTTPS (one connection, never stored) and uploads Parquet parts to `s3://zz-data-*/parquet/month=YYYY-MM/`, then `_parse_stats.json` and a `_SUCCESS` marker last. The image is built from the root `Dockerfile` and pushed to ECR by the Terraform apply job; a run starts only from the `Run month parse` workflow (`gh workflow run run-month.yml -f month=YYYY-MM [-f days=n]`), after Ryan approves `aws-apply`. Both the workflow and the parser refuse the holdout month; only the `Run holdout` workflow may parse it.

## How it's built
Ryan designs and directs the work; Claude Code implements it in scoped sessions, one pull request each, reviewed before merge. Decisions and their tradeoffs are in [docs/decisions.md](docs/decisions.md).

## License
MIT
