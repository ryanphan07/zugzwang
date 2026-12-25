#!/usr/bin/env bash
# The combined load test (docs/load-test.md): the site's profile pages (k6) and
# the session tracker's messages (zugzwang replay) at the same time, against
# Postgres, Kafka, the site and the tracker under the live server's limits. It
# does the target runs, then raises both rates until one target is missed, and
# removes what it started. Synthetic players only; nothing calls Lichess or
# Chess.com.
#
# Usage:  bash loadtest/both/run.sh
#         RUNS=1 WARMUP_SECONDS=5 MEASURE_SECONDS=20 STEPS=none bash loadtest/both/run.sh
# Variables, all optional: RUNS (3), WARMUP_SECONDS (60), MEASURE_SECONDS (300);
# STEPS (auto: the factors in docs/load-test.md; none; or e.g. "2 3"),
# STEP_WARMUP_SECONDS (20), STEP_SECONDS (60), TIME_LIMIT_SECONDS (2280: no step
# starts that could end later than this after the start).
#
# Results go to data/loadboth/<time>/ (git-ignored): summary.md, each run's
# files and CPU profiles. A missed target is a result: the exit status is
# not 0 only if it could not measure. Needs Docker, Go, taskset and 3 CPUs.
set -euo pipefail
cd "$(dirname "$0")/../.."
root=$PWD
started=$SECONDS

RUNS="${RUNS:-3}"
WARMUP_SECONDS="${WARMUP_SECONDS:-60}"
MEASURE_SECONDS="${MEASURE_SECONDS:-300}"
STEPS="${STEPS:-auto}"
STEP_WARMUP_SECONDS="${STEP_WARMUP_SECONDS:-20}"
STEP_SECONDS="${STEP_SECONDS:-60}"
TIME_LIMIT_SECONDS="${TIME_LIMIT_SECONDS:-2280}"
# The targets; internal/loadcheck holds the same numbers and judges by them.
PAGE_RATE=50
EVENT_RATE=500
PAGE_PLAYERS=500
STREAM_PLAYERS=1000
PROFILE_SECONDS=30

number='[1-9][0-9]*'
for name in RUNS WARMUP_SECONDS MEASURE_SECONDS STEP_WARMUP_SECONDS STEP_SECONDS TIME_LIMIT_SECONDS; do
  [[ ${!name} =~ ^$number$ ]] || { echo "$name must be a whole number" >&2; exit 2; }
done
factor='(0\.[0-9]*[1-9]|[1-9][0-9]*)'
[[ $STEPS == auto || $STEPS == none || $STEPS =~ ^$factor(\ $factor)*$ ]] ||
  { echo "STEPS must be auto, none or factors separated by spaces" >&2; exit 2; }
for tool in docker go taskset setsid; do
  command -v "$tool" >/dev/null || { echo "$tool is not installed" >&2; exit 2; }
done
cpus=$(nproc)
((cpus >= 3)) || { echo "needs at least 3 CPUs: 2 for the system under test and 1 for the load" >&2; exit 2; }
export LOAD_SUT_CPUS="0,1"
export LOAD_GEN_CPUS="2-$((cpus - 1))"

work=$(mktemp -d) # cookies, binaries and the synthetic games; only this user can read it
out="$root/data/loadboth/$(date -u +%Y%m%dT%H%M%SZ)-$$"
mkdir -p "$out"
export LOAD_WORK="$work/k6"
mkdir -p "$LOAD_WORK"
LOAD_USER="$(id -u):$(id -g)"
LOAD_TOKEN_KEY=$(head -c 32 /dev/urandom | base64)
LOAD_SALT=$(head -c 32 /dev/urandom | base64)
LOAD_EMAIL="load@loadboth.invalid"
export LOAD_USER LOAD_TOKEN_KEY LOAD_SALT LOAD_EMAIL
export LOAD_PROJECT="zz-loadboth-$$"
export LOAD_COMPOSE="$root/loadtest/both/compose.yaml"
export LOAD_RUN_DIR="$out" # set again for each run

# A port nothing listens on, for Kafka's second listener, which must be told it.
free_port() {
  local port
  while true; do
    port=$((20000 + RANDOM % 10000))
    (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null || { echo "$port"; return; }
  done
}
LOAD_KAFKA_PORT=$(free_port)
export LOAD_KAFKA_PORT

# --env-file: take nothing from a .env file.
compose=(docker compose --env-file /dev/null -p "$LOAD_PROJECT" -f "$LOAD_COMPOSE")
dc() { "${compose[@]}" "$@"; }
# Containers, networks and volumes of this run's project, and nothing else.
down() {
  docker rm -f "$LOAD_PROJECT-tracker" "$LOAD_PROJECT-profile-site" "$LOAD_PROJECT-profile-tracker" >/dev/null 2>&1 || true
  # setsid: a second Ctrl+C must not stop the removal.
  setsid --wait "${compose[@]}" --profile tracker down --volumes --remove-orphans "$@"
}

jobs_started=()
cleanup() {
  status=$?
  trap - EXIT
  trap '' INT TERM
  for pid in "${jobs_started[@]}"; do kill "$pid" 2>/dev/null || true; done
  wait 2>/dev/null || true
  if ! down --rmi local >"$work/down.log" 2>&1; then
    cat "$work/down.log" >&2
    echo "could not remove the compose project $LOAD_PROJECT" >&2
    status=1
  fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

fail() { echo "FAILED: $*" >&2; exit 1; }
times() { awk -v a="$1" -v b="$2" 'BEGIN { printf "%g", a * b }'; }

factors=()
[[ $STEPS == auto || $STEPS == none ]] || read -ra factors <<<"$STEPS"

echo "building ($LOAD_PROJECT)" >&2
dc --profile tracker build --quiet
go build -o "$work/" ./cmd/zugzwang ./cmd/loadcheck

# sql DATABASE [psql arguments] runs in the Postgres container.
sql() {
  local db=$1
  shift
  dc exec -T postgres psql -q -v ON_ERROR_STOP=1 -U zugzwang -d "$db" "$@"
}

# cpu_ticks CPU...: busy and total clock ticks of those CPUs since boot.
cpu_ticks() {
  awk -v want=" $* " '/^cpu[0-9]/ && index(want, " " substr($1, 4) " ") {
    for (i = 2; i <= 9; i++) total += $i; idle += $5 + $6 }
    END { print total - idle, total }' /proc/stat
}
# busy_percent "busy total" "busy total": between two readings.
busy_percent() { awk -v a="$1" -v b="$2" 'BEGIN { split(a, x); split(b, y); printf "%.1f", 100 * (y[1] - x[1]) / (y[2] - x[2]) }'; }
sut_cpus=(0 1)
read -ra gen_cpus <<<"$(seq -s ' ' 2 $((cpus - 1)))"

oom_killed() { [[ $(docker inspect -f '{{.State.OOMKilled}}' "$1" 2>/dev/null) == true ]]; }

# measure NAME FACTOR WARMUP SECONDS: one run of both loads on
# new containers and empty databases. It leaves in $out/NAME what loadcheck
# reads. It fails the script only if the run could not be measured.
measure() {
  local name=$1 f=$2 warmup=$3 seconds=$4
  local run="$out/$name" page_rate event_rate
  page_rate=$(times "$PAGE_RATE" "$f")
  event_rate=$(times "$EVENT_RATE" "$f")
  # k6 takes whole requests a second only.
  [[ $page_rate =~ ^$number$ ]] || fail "factor $f gives $page_rate pages a second, not a whole number"
  mkdir -p "$run"
  export LOAD_RUN_DIR="$run"
  printf '{"factor":%s,"page_rate":%s,"event_rate":%s}\n' "$f" "$page_rate" "$event_rate" >"$run/asked.json"
  echo "== $name: $page_rate pages/s and $event_rate messages/s, ${warmup}s warm-up + ${seconds}s" >&2

  down >"$work/down.log" 2>&1 || { cat "$work/down.log" >&2; fail "could not empty the compose project"; }
  dc up --quiet-pull --detach --wait postgres kafka >&2
  sql zz_siteload -c 'CREATE DATABASE zugzwang_load' -c 'CREATE EXTENSION pg_stat_statements'
  dc run --rm -T --no-deps seed -players "$PAGE_PLAYERS" >"$LOAD_WORK/cookies.json"
  # Fresh tables have no planner statistics; do it now rather than mid-run.
  sql zz_siteload -c 'VACUUM ANALYZE'
  dc up --detach --no-deps site >&2
  # The site has no host ports, so ask from inside its network (the k6 image has wget).
  # shellcheck disable=SC2016 # the loop expands in the container
  if ! dc run --rm -T --no-deps --entrypoint sh k6 -c \
    'for _ in $(seq 30); do wget -q -T 2 -O /dev/null http://site:8080/healthz 2>/dev/null && exit 0; sleep 1; done; exit 1'; then
    dc logs --tail 20 site >&2
    fail "the site never answered"
  fi

  # This run's games: two messages each, and a twentieth over. The same seed
  # makes a longer run's games begin with a shorter one's.
  local games
  games=$(awk -v r="$event_rate" -v t="$((warmup + seconds))" 'BEGIN { printf "%d", r * t / 2 * 1.05 + 1 }')
  "$work/zugzwang" loadgen -out "$work/games" -players "$STREAM_PLAYERS" -games "$games" -seed 1 >&2

  local kafka="127.0.0.1:$LOAD_KAFKA_PORT" postgres
  postgres=$(dc port postgres 5432)
  rm -f "$LOAD_WORK/pages.json"
  # From an empty directory, so that it reads no .env.
  (
    cd "$work"
    exec env ZZ_DATABASE_URL="postgres://zugzwang:zugzwang@$postgres/zugzwang_load?sslmode=disable" \
      ZZ_KAFKA_BROKERS="$kafka" ZZ_PLAYER_SALT="$LOAD_SALT" \
      taskset -c "$LOAD_GEN_CPUS" timeout -s TERM "$((warmup + seconds + 240))" \
      "$work/zugzwang" replay -in "$work/games" -out "$run" -rate "$event_rate" \
      -duration "$((warmup + seconds))s" -warmup "${warmup}s" -metrics-port 9101 \
      -tracker-bin "$root/loadtest/both/tracker.sh"
  ) >"$run/replay.log" 2>&1 &
  local replay=$!
  jobs_started=("$replay")

  # The page load starts when the messages do.
  local waited=0
  until grep -q 'INFO producing' "$run/replay.log"; do
    if ! kill -0 "$replay" 2>/dev/null || ((++waited > 120)); then
      tail -n 20 "$run/replay.log" >&2
      fail "the replay never started to send"
    fi
    sleep 1
  done
  RATES="$page_rate" STAGE_SECONDS="$seconds" WARMUP_SECONDS="$warmup" \
    "${compose[@]}" run --rm -T --no-deps k6 run --quiet --no-usage-report /scripts/site.js >"$run/k6.txt" 2>&1 &
  local k6=$!
  jobs_started=("$replay" "$k6")

  sleep "$warmup"
  sql zz_siteload -c 'SELECT pg_stat_statements_reset()' >/dev/null
  local sut_from gen_from
  sut_from=$(cpu_ticks "${sut_cpus[@]}") gen_from=$(cpu_ticks "${gen_cpus[@]}")
  # Every run, as no step is known to be the last one until it has ended.
  sleep "$((seconds / 4))"
  take_profiles "$run"

  if ! wait "$k6"; then
    tail -n 20 "$run/k6.txt" >&2
    fail "k6 failed"
  fi
  printf '{"sut_busy_percent":%s,"load_busy_percent":%s}\n' \
    "$(busy_percent "$sut_from" "$(cpu_ticks "${sut_cpus[@]}")")" \
    "$(busy_percent "$gen_from" "$(cpu_ticks "${gen_cpus[@]}")")" >"$run/cpu.json"
  [[ ! -f $LOAD_WORK/pages.json ]] || cp "$LOAD_WORK/pages.json" "$run/pages.json"
  statements >"$run/statements.md"

  local replayed=0
  wait "$replay" || replayed=$?
  jobs_started=()

  # Why the system under test did not finish, if it did not.
  local problem="" service id
  for service in postgres kafka site; do
    id=$(dc ps -a -q "$service")
    ! oom_killed "$id" || problem="$service ran out of memory"
  done
  ! oom_killed "$LOAD_PROJECT-tracker" || problem="the tracker ran out of memory"
  if ((replayed != 0)) && [[ -z $problem ]]; then
    if ((replayed == 124)); then
      problem="the tracker had not caught up 4 minutes after the end"
    elif grep -qE 'the tracker (ended early|stopped at|failed)' "$run/replay.log"; then
      problem="the tracker did not finish"
    else
      tail -n 20 "$run/replay.log" >&2
      fail "the replay failed for a reason of its own"
    fi
  fi
  if [[ -n $problem ]]; then
    echo "$problem" >"$run/problem.txt"
    tail -n 20 "$run/replay.log" >&2
  fi
  # A site that answered no page well, with nothing out of memory, means the test
  # is broken (at the target; past it, that is a miss).
  if [[ $name == target-* && -z $problem ]] && grep -q '"good":0[,}]' "$run/pages.json"; then
    dc logs --tail 20 site >&2
    fail "no page was answered: the run measures nothing"
  fi
  [[ -f $run/pages.json ]] || fail "k6 left no result"
  echo "$name: $("$work/loadcheck" held "$run")" >&2
}

# take_profiles RUN: a CPU profile of the site and of the tracker at the same
# time, from containers in their network namespaces (the profilers listen on
# 127.0.0.1 only), and what each service uses at that moment.
take_profiles() {
  local run=$1 name target port pids=()
  for name in site tracker; do
    if [[ $name == site ]]; then
      target=$(dc ps -q site) port=6060
    else
      target="$LOAD_PROJECT-tracker" port=9101
    fi
    docker run --rm --name "$LOAD_PROJECT-profile-$name" --cpuset-cpus "$LOAD_GEN_CPUS" --network "container:$target" \
      --user "$LOAD_USER" -v "$run:/out" --entrypoint wget grafana/k6:1.4.2 \
      -q -T "$((PROFILE_SECONDS * 2))" -O "/out/$name.pprof" "http://127.0.0.1:$port/debug/pprof/profile?seconds=$PROFILE_SECONDS" \
      >"$run/profile-$name.log" 2>&1 &
    pids+=($!)
    jobs_started+=($!)
  done
  sleep "$((PROFILE_SECONDS / 2))"
  # shellcheck disable=SC2046 # one argument per container
  docker stats --no-stream --format 'table {{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}' \
    $(dc ps -q postgres kafka site) "$LOAD_PROJECT-tracker" >"$run/stats.txt" 2>&1 || true
  for name in "${pids[@]}"; do
    # A missing profile is reported in the summary; it does not spoil the numbers.
    wait "$name" || echo "a CPU profile could not be taken; see $run/profile-*.log" >&2
  done
}

# The costliest statements of each database: zz_siteload is the profile page's,
# zugzwang_load the tracker's.
statements() {
  echo '| database | calls | total ms | mean ms | rows | query |'
  echo '|---|---:|---:|---:|---:|---|'
  sql zz_siteload -t -A -c "SELECT format('| %s | %s | %s | %s | %s | %s |', datname, calls,
      round(total_exec_time::numeric, 1), round(mean_exec_time::numeric, 3), rows,
      replace(left(regexp_replace(query, '\s+', ' ', 'g'), 160), '|', '\|'))
    FROM (SELECT datname, s.*, row_number() OVER (PARTITION BY dbid ORDER BY total_exec_time DESC) AS place
      FROM pg_stat_statements s JOIN pg_database d ON d.oid = s.dbid) ranked
    WHERE place <= 10 ORDER BY datname, place"
}

for ((i = 1; i <= RUNS; i++)); do
  measure "target-$i" 1 "$WARMUP_SECONDS" "$MEASURE_SECONDS"
done

stopped=""
last_step=""
if [[ $STEPS != none ]]; then
  if [[ $STEPS == auto ]]; then
    if [[ $("$work/loadcheck" median "$out") == held ]]; then
      factors=(2 4 8 12 16 20 24 32 48 64)
    else
      factors=(0.2 0.4 0.6 0.8)
    fi
  fi
  for f in "${factors[@]}"; do
    # A step's own time, and about 100 s to start, drain and stop.
    if ((SECONDS - started + STEP_WARMUP_SECONDS + STEP_SECONDS + 100 > TIME_LIMIT_SECONDS)); then
      stopped="No time was left for factor $f or those after it."
      break
    fi
    measure "step-$f" "$f" "$STEP_WARMUP_SECONDS" "$STEP_SECONDS"
    last_step="step-$f"
    [[ $("$work/loadcheck" held "$out/step-$f") == held ]] || break
  done
fi

# where_time_goes RUN TITLE: the profiles, the services' CPU use and the
# statements of one run, for the summary.
where_time_goes() {
  local dir="$out/$1" name
  echo
  echo "### From $2"
  for name in site tracker; do
    echo
    echo "#### CPU profile of the $name, ${PROFILE_SECONDS} s"
    echo '```'
    if [[ -s $dir/$name.pprof ]]; then
      go tool pprof -top -nodecount=25 "$dir/$name.pprof" 2>/dev/null
      echo
      echo "by cumulative time:"
      go tool pprof -top -cum -nodecount=25 "$dir/$name.pprof" 2>/dev/null
    else
      echo "no profile was taken"
    fi
    echo '```'
  done
  echo
  echo "#### Each service while the profiles were taken"
  echo '```'
  cat "$dir/stats.txt" 2>/dev/null || echo "not taken"
  echo '```'
  echo
  echo "#### Postgres statements in the counted part (pg_stat_statements)"
  echo
  cat "$dir/statements.md"
}

commit=$(git rev-parse --short HEAD)
# A pull request's checkout is a merge commit; load.yml names the branch's commit.
commit="${LOAD_COMMIT:-$commit}"
[[ -z $(git status --porcelain) ]] || commit+=" plus uncommitted changes"
if [[ ${GITHUB_ACTIONS:-} == true ]]; then
  machine="GitHub's standard Linux runner. **Not AWS.**"
else
  machine="a local machine, not GitHub's runner and not AWS. Not comparable with either."
fi
{
  echo "# Load test: profile pages and game messages together"
  echo
  echo "- Machine: $machine"
  echo "- $(nproc) CPUs ($(sed -n 's/^model name[^:]*: //p' /proc/cpuinfo | head -n 1)), $(awk '/^MemTotal/ { print $2 }' /proc/meminfo) kB of memory"
  echo "- CPUs that share a core: $(cat /sys/devices/system/cpu/cpu*/topology/thread_siblings_list 2>/dev/null | sort -u | paste -sd ' ')"
  echo "- System under test on CPUs $LOAD_SUT_CPUS, load on $LOAD_GEN_CPUS. Limits, MiB: Postgres 512, Kafka 768, site 384, tracker 256."
  echo "- Target runs: ${WARMUP_SECONDS} s warm-up + ${MEASURE_SECONDS} s counted, $RUNS of them. Steps: ${STEP_WARMUP_SECONDS} s + ${STEP_SECONDS} s."
  echo "- Commit $commit, $(date -u +%Y-%m-%dT%H:%M:%SZ). Targets and rules: docs/load-test.md."
  echo
  "$work/loadcheck" summary "$out"
  [[ -z $stopped ]] || printf '\n%s\n' "$stopped"
  echo
  echo "## Where the time goes"
  echo
  echo "As the tools print it."
  where_time_goes target-1 "the first target run"
  [[ -z $last_step ]] || where_time_goes "$last_step" "the last step that ran, factor ${last_step#step-}"
} >"$out/summary.md"

cat "$out/summary.md"
echo "saved $out/summary.md" >&2
