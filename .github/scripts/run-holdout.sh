#!/usr/bin/env bash
# Used by .github/workflows/run-holdout.yml (D76): what must be true before
# any stage touches the holdout month. The stages themselves run in
# run-month.sh, run-engine.sh and run-spark.sh with ZZ_HOLDOUT=1.
#   check: STAGE is valid and METRICS.md on this commit records the discovery
#          month's results. Needs no AWS.
#   gate:  check, then on S3: the discovery month's family run finished. For
#          parse, 2026-11 is not parsed yet and no zz-parse or zz-spark task
#          runs. For every later stage, the parse finished and its games_read
#          equals the published count recorded in METRICS.md (D47). For
#          analyze, writes labels_done to the step's output.
# Output carries counts, paths and statuses only.
set -euo pipefail

DISCOVERY_MONTH=2026-10
MONTH=2026-11
METRICS=${METRICS:-METRICS.md}

fail() {
  echo "::error::$1"
  exit 1
}

check() {
  [[ ${STAGE:-} =~ ^(parse|analyze|family|confirm)$ ]] || fail "stage must be parse, analyze, family or confirm"
  [[ -n ${APPLY_ROLE:-} ]] || fail "Set ZZ_APPLY_ROLE_ARN (infra/bootstrap/README.md)."
  grep -q "^| Discovery $DISCOVERY_MONTH:" "$METRICS" ||
    fail "METRICS.md has no \"Discovery $DISCOVERY_MONTH:\" rows on this commit: the discovery month is not final (D76)"
}

# Whether one S3 key exists. A failed call ends the script instead of reading as "no".
exists() {
  local key
  key=$(aws s3api list-objects-v2 --bucket "$BUCKET" --prefix "$1" --max-keys 1 --no-paginate \
    --query 'Contents[0].Key' --output text) || fail "could not list $1 in the data bucket"
  [[ -n $key && $key != None ]]
}

# D47: the parse read exactly as many games as Lichess publishes for the file.
count_gate() {
  local published read
  published=$(awk -F'|' -v m="$MONTH" '$2 ~ "^ Published games " m " " { gsub(/[ ,]/, "", $3); print $3 }' "$METRICS")
  [[ $published =~ ^[0-9]+$ ]] || fail "METRICS.md needs exactly one \"Published games $MONTH\" row (D47)"
  read=$(aws s3 cp "s3://$BUCKET/parquet/month=$MONTH/_parse_stats.json" - | jq -r .games_read)
  [[ $read == "$published" ]] ||
    fail "count gate: the parse read $read games, Lichess publishes $published (D47); investigate before any analysis"
  echo "count gate: games_read=$read equals the published count"
}

gate() {
  local family n
  check
  BUCKET=$(aws s3api list-buckets --query "Buckets[?starts_with(Name, 'zz-data-')].Name" --output text)
  [[ -n $BUCKET && $BUCKET != *$'\t'* ]] || fail "could not find exactly one zz-data-* bucket; has terraform.yml applied?"
  exists "results/month=$DISCOVERY_MONTH/_FAMILY_SUCCESS" ||
    fail "results/month=$DISCOVERY_MONTH/_FAMILY_SUCCESS is missing: the discovery month is not final (D76)"

  if [[ $STAGE == parse ]]; then
    if exists "parquet/month=$MONTH/_SUCCESS"; then
      fail "parquet/month=$MONTH/_SUCCESS exists: the holdout month is already parsed; dispatch stage=analyze"
    fi
    for family in zz-parse zz-spark; do
      n=$(aws ecs list-tasks --cluster zz --family "$family" --desired-status RUNNING \
        --query 'length(taskArns)' --output text)
      ((n == 0)) || fail "$n $family task(s) running; wait for them (D68)"
    done
  else
    exists "parquet/month=$MONTH/_SUCCESS" || fail "parquet/month=$MONTH/_SUCCESS is missing: the parse has not finished"
    count_gate
  fi
  if [[ $STAGE == analyze ]]; then
    if exists "engine/month=$MONTH/labels/_SUCCESS"; then
      echo "::notice::engine/month=$MONTH/labels/_SUCCESS exists; the engine job has nothing to do"
      echo "labels_done=true" >>"${GITHUB_OUTPUT:-/dev/stdout}"
    else
      echo "labels_done=false" >>"${GITHUB_OUTPUT:-/dev/stdout}"
    fi
  fi
  echo "gate passed: stage=$STAGE month=$MONTH"
}

case ${1:-} in
check) check ;;
gate) gate ;;
*)
  echo "usage: run-holdout.sh check|gate" >&2
  exit 2
  ;;
esac
