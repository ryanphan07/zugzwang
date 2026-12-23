#!/usr/bin/env bash
# Load-tests the site's profile page: builds it, starts it with a throwaway
# Postgres in containers, seeds synthetic players, raises the request rate step
# by step with k6, prints one row per rate and removes what it started.
#
# Usage:  bash loadtest/site/run.sh
#         RATES=20 STAGE_SECONDS=5 bash loadtest/site/run.sh
# Variables: RATES (requests/s, default 50,100,200,400,800), STAGE_SECONDS
# (per rate, default 20), PLAYERS (synthetic players, default 500).
#
# The table is also saved under data/siteload/ (git-ignored). It gives no
# verdict: the run fails only if it cannot measure (the site never answers, or a
# check fails at every rate). Needs Docker; calls neither Lichess nor Chess.com.
set -euo pipefail
cd "$(dirname "$0")/../.."

export RATES="${RATES:-50,100,200,400,800}"
export STAGE_SECONDS="${STAGE_SECONDS:-20}"
PLAYERS="${PLAYERS:-500}"
number='[1-9][0-9]*'
[[ $RATES =~ ^$number(,$number)*$ ]] || { echo "RATES must be whole numbers separated by commas" >&2; exit 2; }
[[ $STAGE_SECONDS =~ ^$number$ ]] || { echo "STAGE_SECONDS must be a whole number" >&2; exit 2; }
[[ $PLAYERS =~ ^$number$ ]] || { echo "PLAYERS must be a whole number" >&2; exit 2; }

work=$(mktemp -d) # holds the session cookies; only this user can read it
export SITELOAD_WORK="$work"
SITELOAD_USER="$(id -u):$(id -g)"
SITELOAD_TOKEN_KEY=$(head -c 32 /dev/urandom | base64)
SITELOAD_SALT=$(head -c 32 /dev/urandom | base64)
SITELOAD_EMAIL="load@siteload.invalid"
export SITELOAD_USER SITELOAD_TOKEN_KEY SITELOAD_SALT SITELOAD_EMAIL

project="zz-siteload-$$"
# --env-file: take nothing from a .env file.
compose=(docker compose --env-file /dev/null -p "$project" -f loadtest/site/compose.yaml)
dc() { "${compose[@]}" "$@"; }

cleanup() {
  status=$?
  trap - EXIT
  trap '' INT TERM
  # Only this run's project: its containers, network, volume and built images.
  # setsid: compose would take a second Ctrl+C even though this shell ignores it,
  # so the removal runs where the terminal's signal cannot reach it.
  if ! setsid --wait "${compose[@]}" down --volumes --remove-orphans --rmi local >"$work/down.log" 2>&1; then
    cat "$work/down.log" >&2
    echo "could not remove the compose project $project" >&2
    status=1
  fi
  rm -rf "$work"
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

echo "building ($project)" >&2
dc build --quiet
dc up --detach --wait postgres
echo "seeding $PLAYERS synthetic players" >&2
dc run --rm -T --no-deps seed -players "$PLAYERS" >"$work/cookies.json"
# Fresh tables have no planner statistics; do it now rather than mid-run.
dc exec -T postgres psql -q -U zugzwang -d zz_siteload -c 'VACUUM ANALYZE'

dc up --detach --no-deps site
# The network has no host ports, so ask from inside it (the k6 image has wget).
# shellcheck disable=SC2016 # the loop expands in the container
if ! dc run --rm -T --no-deps --entrypoint sh k6 -c \
  'for _ in $(seq 30); do wget -q -T 2 -O /dev/null http://site:8080/about 2>/dev/null && exit 0; sleep 1; done; exit 1'; then
  echo "FAILED: the site never answered; its last log lines:" >&2
  dc logs --tail 20 site >&2
  exit 1
fi

echo "running k6: $RATES requests/s, ${STAGE_SECONDS}s each" >&2
dc run --rm -T --no-deps k6 run --quiet --no-usage-report /scripts/site.js | tee "$work/table.txt"

commit=$(git rev-parse --short HEAD)
[[ -z $(git status --porcelain) ]] || commit+=" plus uncommitted changes"
verdict=""
[[ -f $work/ok ]] || verdict="FAILED: a check failed at every rate, so these numbers measure nothing"
mkdir -p data/siteload
result="data/siteload/$(date -u +%Y%m%dT%H%M%SZ)-$$.md"
{
  echo "commit: $commit"
  echo "date: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
  echo "limits: site 1 CPU, 256 MB, GOMAXPROCS=1, pool_max_conns=4; postgres 1 CPU, 512 MB; k6 none; host $(nproc) CPUs"
  echo "stage: ${STAGE_SECONDS}s per rate, $PLAYERS players"
  echo
  cat "$work/table.txt"
  [[ -z $verdict ]] || printf '\n%s\n' "$verdict"
} >"$result"
echo "saved $result" >&2

if [[ -n $verdict ]]; then
  echo "$verdict" >&2
  exit 1
fi
