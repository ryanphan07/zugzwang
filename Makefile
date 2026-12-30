.PHONY: lint test check postgres stream-up serve tracker tilt-golden restore-drill live-prepare live-check live-numbers live-rebuild-check build sample parse my-history reconcile spark-image spark-check spark-local spark-task-image spark-task-check engine-image label engine-check load-smoke play-check

DAYS ?= 3

lint:
	@unformatted=$$(gofmt -l .); if [ -n "$$unformatted" ]; then echo "gofmt needed:"; echo "$$unformatted"; exit 1; fi
	go vet ./...
	bash .github/scripts/holdout-test.sh

test:
	go test -race ./...

# The commit gate covers Go and Python (D31). The store, importer and web tests
# need a real Postgres and the stream tests a real Kafka too: check starts the
# compose ones, and each test makes and drops its own database and topic there.
# Plain `make test` skips them without the two variables.
check: export ZZ_TEST_DATABASE_URL ?= postgres://zugzwang:zugzwang@127.0.0.1:5440/zugzwang?sslmode=disable
check: export ZZ_TEST_KAFKA_BROKERS ?= 127.0.0.1:5441
check: lint stream-up test spark-check

# Local Postgres (compose.yaml), listening on 127.0.0.1:5440 only.
postgres:
	docker compose up -d --wait postgres

# Local Kafka on 127.0.0.1:5441, with the Postgres the tracker writes to.
stream-up:
	docker compose up -d --wait postgres kafka

# The session tracker: scores games from Kafka into Postgres until Ctrl-C.
# Reads .env; needs ZZ_PLAYER_SALT. Fill the topic with zugzwang replay-games.
# It runs a built binary, because go run ends with an error after Ctrl-C.
tracker: stream-up build
	./bin/zugzwang tracker

# The site on ZZ_LISTEN (D78-D80), which also sends followed players' finished
# games to Kafka (D84). Reads .env; needs ZZ_TOKEN_KEY.
serve: stream-up
	go run ./cmd/zugzwang serve

# The first real games: starts the site and the tracker, watches three games go
# through and stops what it started. Reads .env; offers to create the two
# secrets if they are missing.
play-check:
	bash scripts/play-check.sh

build:
	go build -o bin/zugzwang ./cmd/zugzwang

# Invented players, dumped as the live host's backup task dumps them, restored
# into a second database and compared table by table. CI has its own Postgres on
# the same port and passes DRILL_POSTGRES= to skip the compose one.
DRILL_POSTGRES ?= postgres

restore-drill: $(DRILL_POSTGRES)
	scripts/restore-drill.sh

# For Ryan's terminal only, never a session's: applies infra/bootstrap, stores
# the two secrets and takes the switch-on pull request out of draft
# (docs/runbook.md, "Go live").
live-prepare:
	@test -n "$(PROFILE)" || { echo "usage: make live-prepare PROFILE=<aws profile> [DRY_RUN=1]"; exit 2; }
	@scripts/live-prepare.sh $(if $(DRY_RUN),--dry-run) "$(PROFILE)"

# Looks at the live site from outside; signs nobody in.
live-check:
	@test -n "$(URL)" || { echo "usage: make live-check URL=https://<address>"; exit 2; }
	@scripts/live-check.sh "$(URL)"

# For Ryan's terminal only, never a session's: reads the live host's numbers as
# METRICS.md rows into data/live-numbers/.
live-numbers:
	@test -n "$(PROFILE)" || { echo "usage: make live-numbers PROFILE=<aws profile>"; exit 2; }
	@scripts/live-numbers.sh "$(PROFILE)"

# The live host's containers and a restore, from a copy of the repository, with
# no AWS.
live-rebuild-check:
	scripts/live-rebuild-check.sh

# A 30-second replay of synthetic games through the real tracker, to show that
# the load tool works; its numbers are not results. It has its own database in
# the compose Postgres, because a replay removes that database's users, and its
# own salt, because nothing in it is anyone's.
load-smoke: export ZZ_DATABASE_URL = postgres://zugzwang:zugzwang@127.0.0.1:5440/zugzwang_load?sslmode=disable
load-smoke: export ZZ_KAFKA_BROKERS = 127.0.0.1:5441
load-smoke: export ZZ_PLAYER_SALT = load-smoke
load-smoke: stream-up build
	docker compose exec -T postgres sh -c 'psql -U zugzwang -d zugzwang -tAc "SELECT datname FROM pg_database" | grep -qx zugzwang_load || createdb -U zugzwang zugzwang_load'
	./bin/zugzwang loadgen -out data/load/games -players 1000 -games 40000 -seed 1
	./bin/zugzwang replay -in data/load/games -rate 2000 -duration 30s -out data/load/smoke

# Both read .env through internal/config; variables already set win over it.
sample:
	@test -n "$(MONTH)" || { echo "usage: make sample MONTH=YYYY-MM [DAYS=n]"; exit 2; }
	go run ./cmd/zugzwang sample -month "$(MONTH)" -days "$(DAYS)"

parse:
	@test -n "$(IN)" && test -n "$(OUT)" || { echo "usage: make parse IN=<pgn or pgn.zst> OUT=<dir>"; exit 2; }
	go run ./cmd/zugzwang parse -in "$(IN)" -out "$(OUT)"

# Ryan's own accounts only (ZZ_CHESSCOM_USER, ZZ_LICHESS_USER); both sites when SITE is empty (D33, D34).
my-history:
	go run ./cmd/zugzwang history $(if $(SITE),-site "$(SITE)")

# Parser counts per UTCDate against Lichess's Hugging Face copy; refuses the holdout month (D35).
reconcile:
	@test -n "$(IN)" && test -n "$(MONTH)" || { echo "usage: make reconcile IN=<parse OUT dir> MONTH=YYYY-MM"; exit 2; }
	go run ./cmd/zugzwang reconcile -in "$(IN)" -month "$(MONTH)"

# PySpark matching AWS Glue 6.1, in Docker (D31, D51). The image holds only the
# dependencies; the repository is mounted read-only.
SPARK_IMAGE := zugzwang-spark
# Root inside the container: Hadoop refuses a UID with no passwd entry.
# spark-local hands its output back to the host user.
SPARK_RUN := docker run --rm

spark-image:
	docker build -q --target deps -t $(SPARK_IMAGE) spark >/dev/null

spark-check: spark-image
	$(SPARK_RUN) -v "$(CURDIR)":/repo:ro -w /repo/spark $(SPARK_IMAGE) \
		sh -c 'ruff check --no-cache . && ruff format --no-cache --check . && python -m pytest -q'

# Rewrites testdata/golden/tilt_sessions.json from sessions.py (D80). Run it
# after `go test ./internal/tilt -update` or a change to the session rules.
tilt-golden: spark-image
	$(SPARK_RUN) -e ZZ_WRITE_TILT_GOLDEN=1 -v "$(CURDIR)":/repo:ro -v "$(CURDIR)/testdata/golden":/repo/testdata/golden -w /repo/spark $(SPARK_IMAGE) \
		sh -c "python -m pytest -q -p no:cacheprovider tests/test_tilt_golden.py; s=\$$?; chown $$(id -u):$$(id -g) /repo/testdata/golden/tilt_sessions.json; exit \$$s"

# The Fargate image (D69): spark-image plus the S3A jars and the code. The
# check runs test_task.py in it with no network, requiring the S3A connector.
SPARK_TASK_IMAGE := zugzwang-spark-task

spark-task-image:
	docker build -q --target task -t $(SPARK_TASK_IMAGE) spark >/dev/null

spark-task-check: spark-task-image
	$(SPARK_RUN) --network none --hostname localhost -e ZZ_REQUIRE_S3A=1 -v "$(CURDIR)":/repo:ro -w /repo/spark \
		--entrypoint python $(SPARK_TASK_IMAGE) -m pytest -q tests/test_task.py

# Reads .env for ZZ_SPARK_DRIVER_MEMORY if it is not set (variables already set win).
spark-local: spark-image
	@test -n "$(IN)" && test -n "$(OUT)" || { echo "usage: make spark-local IN=<parquet dir> OUT=<dir>"; exit 2; }
	@mkdir -p "$(OUT)"
	mem="$${ZZ_SPARK_DRIVER_MEMORY:-$$(sed -n 's/^ZZ_SPARK_DRIVER_MEMORY=//p' .env 2>/dev/null)}"; \
	$(SPARK_RUN) -v "$(abspath $(IN))":/in:ro -v "$(abspath $(OUT))":/out \
		-v "$(CURDIR)/spark":/app:ro -w /app -e ZZ_SPARK_DRIVER_MEMORY="$${mem:-4g}" $(SPARK_IMAGE) \
		sh -c "python -m zugzwang.sessions --in /in --out /out; s=\$$?; chown -R $$(id -u):$$(id -g) /out; exit \$$s"

# Stockfish labeler image (D59, D60). Runs as the host user with data/ mounted
# read-write and testdata/ read-only at the same relative paths, so IN and OUT
# are repository paths: OUT under data/, IN under data/ or testdata/.
ENGINE_IMAGE := zugzwang-engine
ENGINE_DOCKER := docker run --rm --user "$$(id -u):$$(id -g)" \
	-v "$(CURDIR)/data":/repo/data -v "$(CURDIR)/testdata":/repo/testdata:ro -w /repo
ENGINE_RUN := $(ENGINE_DOCKER) $(ENGINE_IMAGE)

engine-image:
	docker build -q -f engine/Dockerfile -t $(ENGINE_IMAGE) . >/dev/null

# SITE=chesscom|lichess labels only that account's own losses in personal
# Parquet (both players' rows are stored, D34); the container then reads .env,
# mounted read-only, for the account name and salt, as go run would.
label: engine-image
	@test -n "$(IN)" && test -n "$(OUT)" || { echo "usage: make label IN=<parquet dir> OUT=<dir under data/> [LIMIT=n] [SITE=chesscom|lichess]"; exit 2; }
	@mkdir -p data
	$(ENGINE_DOCKER) $(if $(SITE),-v "$(CURDIR)/.env":/repo/.env:ro) $(ENGINE_IMAGE) \
		label -in "$(IN)" -out "$(OUT)" $(if $(LIMIT),-limit "$(LIMIT)") $(if $(SITE),-site "$(SITE)")

# The real engine on the fixture losses, twice (all workers, then one): the two
# outputs must be byte-identical and match testdata/golden/engine_labels.json.
# Each run replaces its OUT's part files (D20). UPDATE=1 rewrites the golden file.
engine-check: engine-image
	@mkdir -p data/engine-check
	$(ENGINE_RUN) label -in testdata/parquet/fixtures -out data/engine-check/a >/dev/null
	$(ENGINE_RUN) label -in testdata/parquet/fixtures -out data/engine-check/b -workers 1 >/dev/null
	cmp data/engine-check/a/part-00000.parquet data/engine-check/b/part-00000.parquet
	ZZ_ENGINE_CHECK_OUT="$(CURDIR)/data/engine-check/a" go test -count=1 -run TestEngineGolden ./internal/labels $(if $(UPDATE),-update)
