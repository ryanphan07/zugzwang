# Zugzwang

Zugzwang tests whether chess players tilt, using Lichess's open game database, and shows players who sign in with Lichess how their own results change after losses.

## The finding
Lichess players did score slightly below their own usual level after a losing run or a very fast requeue, in the discovery month and again in the held-back month, but by less than the smallest effect fixed in advance as mattering. No kind of loss was confirmed to make the next game worse or better.

Method, tables and limits: [docs/findings.md](docs/findings.md). Every measurement: [METRICS.md](METRICS.md).

Zugzwang is not affiliated with Chess.com or Lichess.

## What is built
Solid lines exist in this repository; dashed boxes and arrows are planned. The batch lane has run on AWS; the site and the live lane run only locally, and the site does not yet read the batch results.

```mermaid
flowchart TB
    dump["Lichess monthly game files"]
    api["Lichess sign-in and game export"]

    subgraph batch["Batch lane on AWS"]
        parser["Go parser on ECS Fargate"]
        parquet[("Parquet on S3")]
        engine["Stockfish on Lambda<br/>sampled losses"]
        spark["PySpark on ECS Fargate"]
        results[("Results and per-game table on S3")]
        athena["Athena<br/>row count checks"]
    end

    subgraph site["Site, local only"]
        web["Go sign-in and profile pages"]
        db[("Postgres")]
    end

    subgraph live["Live lane, local only"]
        follow["Go follower<br/>finished games"]
        replay["replay-games<br/>own games from local Parquet"]
        kafka["Kafka"]
        tracker["Go session tracker"]
        coach["Session coach page<br/>actual vs expected score"]
    end

    curves["Population curves on profiles"]
    deploy["Site deployed on EC2"]

    dump --> parser --> parquet
    parquet --> engine
    engine -- "loss labels" --> spark
    parquet --> spark --> results
    parquet --> athena
    results --> athena

    api --> web
    web <--> db

    api --> follow --> kafka
    replay --> kafka --> tracker
    tracker --> db
    follow <--> db
    db --> coach
    results -.-> curves -.-> db
    web -.-> deploy

    classDef planned stroke-dasharray: 5 5
    class curves,deploy planned
```

## What I'd show in an interview
- [spark/zugzwang/estimate.py](spark/zugzwang/estimate.py): the statistics, with a bootstrap that resamples players by hashing so reruns agree, and a correction for testing several things at once.
- [internal/enginerun/dispatch.go](internal/enginerun/dispatch.go): the Lambda fan-out, which resumes from finished shards and reserves budget before each call so compute use stays under a cap.
- [internal/parse/parse.go](internal/parse/parse.go): the streaming parser, with parallel workers that still write rows in input order.
- [internal/tilt/parity_test.go](internal/tilt/parity_test.go): holds the site's Go session rules to the Spark job's, game by game.
- [.github/scripts/run-holdout.sh](.github/scripts/run-holdout.sh): the gates that must pass before anything touches the held-back month.

## Develop
Requires Go (the version in [go.mod](go.mod)) and Docker (the Spark checks and the local Postgres run in containers). On WSL Ubuntu, first run `sudo apt install -y build-essential`: `go test -race` needs cgo and a C compiler.
```
make check         # gofmt, go vet, workflow script tests, go test -race with Postgres and Kafka in Docker, then ruff and pytest for spark/ in Docker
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
`make my-history` reads only the two configured accounts, one request at a time, and writes Parquet under `data/personal/<site>/parquet` (git-ignored); opponents appear only as salted hashes. A rerun over the same games gives the same Parquet; from Chess.com it skips earlier months already on disk, while the Lichess export is streamed again. `make reconcile` reads Parquet footers and date statistics from Hugging Face with range requests (with a download cap) and exits non-zero if any day's counts differ.

### Run the site
Sign-in with Lichess, history import and personal profiles run locally against Postgres in Docker; the site is not deployed. Set `ZZ_CONTACT_EMAIL` and `ZZ_PLAYER_SALT` in `.env` as above, add a token key, and start it:
```
echo "ZZ_TOKEN_KEY=$(openssl rand -base64 32)" >> .env
make serve         # starts Postgres and Kafka, then the site
docker compose down        # stops both; add -v to delete its data
```
Open the [local address](http://localhost:8080) once the site is up.

| Variable | Default | What it is |
| --- | --- | --- |
| `ZZ_TOKEN_KEY` | none; `serve` refuses to start | a random base64 key, made as above: encrypts stored Lichess tokens |
| `ZZ_DATABASE_URL` | the Postgres in `compose.yaml` | where accounts, games and profiles live |
| `ZZ_BASE_URL` | the local address in [.env.example](.env.example) | the address you open; the OAuth redirect is under it |
| `ZZ_LISTEN` | the local port in [.env.example](.env.example) | the address the server binds |

`GET /healthz` answers `ok` while the database does, and 503 when it does not.

Only you can see your profile, and "Sign out and delete my data" removes every row and revokes the token. The profile of the account in `ZZ_LICHESS_USER` also shows the Chess.com account in `ZZ_CHESSCOM_USER`; no other profile shows Chess.com games. The session rules are the research job's, ported to Go and checked against it game by game (see [the decisions log](docs/decisions.md)).

### Run the game stream
Finished games go through a local Kafka topic, `game-results`, to a tracker that scores each one with the same session rules and writes `game_points` in Postgres. It is local only.
```
make tracker       # starts Kafka and Postgres, then the tracker; Ctrl-C finishes the batch and stops
bin/zugzwang replay-games -in data/personal/lichess/parquet -user <your Lichess ID>   # after signing in once; safe to repeat
```
`ZZ_KAFKA_BROKERS` names the brokers (the default, in [.env.example](.env.example), is the Kafka in [compose.yaml](compose.yaml)). A batch's points, player states and next Kafka offset commit in one Postgres transaction, so a tracker killed at any point resumes with no game lost or scored twice; a test kills it with SIGKILL and compares every row with an uninterrupted run.

### Follow live Lichess games
`make serve` also feeds the topic from Lichess: for each signed-in player with following turned on, it keeps their event stream open, fetches each rated game once when it ends (never while it is in progress) and sends it to the tracker. After a lost connection it exports the games it missed. Sign-in, imports and following share one request slot. If Kafka is away the site stays up and following resumes when Kafka is back. It follows at most `ZZ_FOLLOW_MAX` players (default in [.env.example](.env.example)), and the page tells anyone past the limit that they are waiting. A signed-in player turns it on with "Follow my games" on "This session" (`/session`), which shows the session's actual score next to the score the ratings predicted:
```
make serve      # sign in, open "This session", press "Follow my games"
make tracker    # in a second terminal: scores the games
```
It is tested against a fake Lichess only; it has not yet run against the real one.

### Load the game stream
`zugzwang loadgen` writes synthetic players' games as Parquet (no real games, players or names), and `zugzwang replay` sends them through Kafka into a tracker it starts, at a chosen rate.
```
make load-smoke    # 30 seconds, only to show that the tool works
bin/zugzwang loadgen -out data/load/games -players 1000 -games 40000 -seed 1
bin/zugzwang replay -in data/load/games -rate 0 -duration 30s -out data/load/run    # -rate is events/s; 0 is as fast as possible
```
An event is one message, a player's or the opponent's row of a game. The report (`report.json` and a short table) has the events per second the tracker handled, the lag from produced to committed in Postgres (p50, p95, p99, maximum) and the consumer group's lag each second. `-metrics-port` serves the same numbers in Prometheus's format, and Go's pprof, on 127.0.0.1 only. A replay removes the users of its database (`ZZ_DATABASE_URL`, with the salt and brokers from the same settings as the tracker's) and refuses one where anyone has signed in; `make load-smoke` makes its own. Lag is measured with the machine's monotonic clock, so the replayer and the tracker run on one machine.

## Infrastructure
AWS infrastructure is Terraform under [infra/](infra/): a one-time bootstrap ([infra/bootstrap/README.md](infra/bootstrap/README.md)) for remote state and GitHub OIDC roles, and the main stack (S3, ECR, IAM, a VPC without a NAT gateway, budget alarms, an ECS cluster with the parse and Spark tasks, the engine Lambda and the Athena tables). A Glue job is defined but switched off, because AWS denies Glue for this account. CI plans the main stack on pull requests that touch it or the code it ships, and applies from `main` only after Ryan approves the `aws-apply` environment. Priced resources are listed in [docs/budget.md](docs/budget.md).

The month parse runs the same Go parser in one ECS Fargate task: it streams Lichess's monthly file over HTTPS (one connection, never stored) and uploads Parquet parts to `s3://zz-data-*/parquet/month=YYYY-MM/`, then `_parse_stats.json` and a `_SUCCESS` marker last. The image is built from the root `Dockerfile` and pushed to ECR by the Terraform apply job; a run starts only from the `Run month parse` workflow (`gh workflow run run-month.yml -f month=YYYY-MM [-f days=n]`), after Ryan approves `aws-apply`. Both the workflow and the parser refuse the holdout month; only the `Run holdout` workflow may parse it.

The engine labels and the Spark jobs start the same way, from the [run-engine](.github/workflows/run-engine.yml) and [run-spark](.github/workflows/run-spark.yml) workflows.

## How it's built
Ryan designs and directs the work; Claude Code implements it in scoped sessions, one pull request each, reviewed before merge. Decisions and their tradeoffs are in [docs/decisions.md](docs/decisions.md).

## License
MIT
