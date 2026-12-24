#!/usr/bin/env bash
# Tests the holdout guards and chain of the run scripts (D76). Run by make lint.
# No network: `aws` and `sleep` are stand-ins on PATH, and the fake aws keeps
# the bucket's keys in a file. The parts that need jq are skipped on a machine
# without it, never in CI.
set -euo pipefail

cd "$(dirname "$0")/../.."
S=$PWD/.github/scripts
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
failed=0

# expect <name> <exit status> <text the output must contain> <command...>
# The output includes what the command wrote to the step output and job summary,
# which are a real file here, as on GitHub: through /dev/stdout, an append can be
# overwritten by the command's next line.
expect() {
  local name=$1 want=$2 text=$3 got=0
  shift 3
  : >"$T/github"
  "$@" >"$T/out" 2>&1 </dev/null || got=$?
  cat "$T/github" >>"$T/out"
  if [[ $got != "$want" ]] || { [[ -n $text ]] && ! grep -qF -- "$text" "$T/out"; }; then
    echo "FAIL $name: exit $got, want $want with \"$text\"; output:"
    sed 's/^/    /' "$T/out"
    failed=1
  fi
}

blank=(MODE=sample DAYS= TASK_ID= OVERWRITE=false CONCURRENCY= STAGE=analyze APPLY_ROLE=role)
for s in run-month run-engine run-spark; do
  expect "$s refuses the holdout month" 1 "is the holdout month (D23)" env "${blank[@]}" MONTH=2026-11 bash "$S/$s.sh" check
  expect "$s accepts the discovery month" 0 "" env "${blank[@]}" MONTH=2026-10 bash "$S/$s.sh" check
  expect "$s with ZZ_HOLDOUT accepts 2026-11" 0 "" env "${blank[@]}" ZZ_HOLDOUT=1 MONTH=2026-11 bash "$S/$s.sh" check
  for m in 2026-10 2026-12; do
    expect "$s with ZZ_HOLDOUT refuses $m" 1 "accepts the holdout month 2026-11 only" env "${blank[@]}" ZZ_HOLDOUT=1 MONTH=$m bash "$S/$s.sh" check
  done
done
for m in check probe; do
  expect "no holdout $m" 1 "has no $m run" env "${blank[@]}" ZZ_HOLDOUT=1 MONTH=2026-11 MODE=$m bash "$S/run-engine.sh" check
done
spread=("${blank[@]}" JOB=spread)
expect "spread accepts the discovery month" 0 "" env "${spread[@]}" MONTH=2026-10 bash "$S/run-spark.sh" check
expect "spread refuses the holdout month" 1 "is the holdout month (D23)" env "${spread[@]}" MONTH=2026-11 bash "$S/run-spark.sh" check
expect "spread refuses days" 1 "job=spread takes no days" env "${spread[@]}" DAYS=1 MONTH=2026-10 bash "$S/run-spark.sh" check
expect "spread refuses ZZ_HOLDOUT" 1 "does not run on the holdout month" env "${spread[@]}" ZZ_HOLDOUT=1 MONTH=2026-11 bash "$S/run-spark.sh" check
expect "run-spark holdout needs ZZ_HOLDOUT" 1 "from run-holdout.yml only" env "${blank[@]}" MONTH=2026-10 bash "$S/run-spark.sh" holdout

printf '%s\n' '| Discovery 2026-10: H1 | x |' '| Published games 2026-11 (D47) | 1,234 | 2026-12-20 |' >"$T/metrics.md"
grep -v Discovery "$T/metrics.md" >"$T/no-discovery.md"
grep -v Published "$T/metrics.md" >"$T/no-count.md"
expect "gate: METRICS.md has both rows" 0 "" env "${blank[@]}" bash "$S/run-holdout.sh" check
expect "gate: no discovery rows" 1 "discovery month is not final" env "${blank[@]}" METRICS="$T/no-discovery.md" bash "$S/run-holdout.sh" check
expect "gate: bad stage" 1 "stage must be" env "${blank[@]}" STAGE=all bash "$S/run-holdout.sh" check

if ! command -v jq >/dev/null; then
  [[ ${CI:-} != true ]] || { echo "FAIL jq is missing in CI"; exit 1; }
  echo "holdout-test: jq is not installed; skipped the gate and chain tests (CI runs them)"
  exit "$failed"
fi

mkdir "$T/bin" "$T/work"
cat >"$T/bin/aws" <<'FAKE'
#!/usr/bin/env bash
# One zz-data-* bucket whose keys are the lines of $FAKE/keys. run-task logs its
# command to $FAKE/calls and adds the keys that job would write.
set -euo pipefail
arg() { # the value after option $1
  local want=$1
  shift
  while (($#)); do
    [[ $1 == "$want" ]] && { echo "$2"; return; }
    shift
  done
}
case "$1 $2" in
"s3api list-buckets") echo zz-data-test ;;
"s3api list-objects-v2")
  [[ ! -e $FAKE/broken ]] || exit 254
  grep -m1 "^$(arg --prefix "$@")" "$FAKE/keys" || echo None
  ;;
"s3api head-object") grep -qx "$(arg --key "$@")" "$FAKE/keys" ;;
"s3 cp")
  case $3 in
  */_parse_stats.json) echo "{\"games_read\": $(cat "$FAKE/games_read")}" ;;
  *) cp "$FAKE/$(basename "$3")" "$4" ;;
  esac
  ;;
"ecs list-tasks") grep -cx "$(arg --family "$@")" "$FAKE/running" || true ;;
"ecs describe-task-definition") ;;
"ec2 describe-subnets") echo subnet-1 ;;
"ec2 describe-security-groups") echo sg-1 ;;
"ecs run-task")
  cmd=$(arg --overrides "$@" | jq -r '.containerOverrides[0].command | join(" ")')
  echo "$cmd" >>"$FAKE/calls"
  case $cmd in
  "--job family"*) echo results/month=2026-11/_FAMILY_SUCCESS >>"$FAKE/keys" ;;
  "--job spread"*) echo results/month=2026-10/player_spread.json >>"$FAKE/keys" ;;
  "--month"*) echo results/month=2026-11/_SUCCESS >>"$FAKE/keys" ;;
  esac
  echo arn:aws:ecs:x:y:task/zz/0123456789abcdef0123456789abcdef
  ;;
"ecs describe-tasks") printf 'STOPPED\t%s\t2026-12-20T00:00:00Z\t2026-12-20T00:01:00Z\tdone\n' "$(cat "$FAKE/exit")" ;;
"athena list-named-queries") echo q1 ;;
"athena batch-get-named-query") echo "SELECT 1" ;;
"athena start-query-execution") echo qid ;;
"athena get-query-execution") echo SUCCEEDED ;;
"athena get-query-results") echo 7 ;;
*) echo "fake aws: $*" >&2; exit 99 ;;
esac
FAKE
# Waiting for the labels: they appear during the first sleep.
cat >"$T/bin/sleep" <<'FAKE'
#!/usr/bin/env bash
echo slept >>"$FAKE/calls"
echo engine/month=2026-11/labels/_SUCCESS >>"$FAKE/keys"
FAKE
chmod +x "$T/bin/aws" "$T/bin/sleep"

side='{"estimate": -0.02, "ci_low": -0.03, "ci_high": -0.01, "p_holm": 0.001, "meaningful": true}'
none='{"estimate": null, "ci_low": null, "ci_high": null, "p_holm": null, "meaningful": null}'
cat >"$T/confirmation.json" <<JSON
{"primary": [{"name": "h1", "discovery": $side, "holdout": $side, "confirmed": true}],
 "loss_types": [{"name": "humiliation_vs_plain", "discovery": $side, "holdout": $none, "confirmed": false}],
 "secondary": [{"name": "h1|speed=blitz", "discovery": $side, "holdout": $side, "confirmed": false}]}
JSON
echo '{"parse": {"games_read": 1234}, "parquet_rows": 7, "rows_read": 7, "rows_written": 7, "rows_excluded": {}, "games_by_speed_class": {}}' >"$T/summary.json"
echo '{"sample": {"selected": 3, "labelled": 3, "skipped": {}}, "funnel": {}, "sampled_losses": {}, "loss_types": []}' >"$T/loss_type_family.json"
echo '{"primary": []}' >"$T/estimates.json"
cat >"$T/player_spread.json" <<JSON
{"exploratory": true, "month": "2026-10", "speeds": [
 {"speed_class": "bullet", "players": 12, "mean_change": -0.01, "spread": 0.002, "ci_low": 0.001, "ci_high": 0.003, "se": 0.0005, "typical_difference": 0.04},
 {"speed_class": "blitz", "players": 1, "mean_change": null, "spread": null, "ci_low": null, "ci_high": null, "se": null, "typical_difference": null}]}
JSON

# world <key...>: a fresh bucket holding these keys, and nothing running.
world() {
  export FAKE=$T/fake
  rm -rf "$FAKE"
  mkdir "$FAKE"
  cp "$T"/*.json "$FAKE/"
  printf '%s\n' "$@" >"$FAKE/keys"
  echo 1234 >"$FAKE/games_read"
  echo 0 >"$FAKE/exit"
  : >"$FAKE/running"
  : >"$FAKE/calls"
}
calls() { # calls <name> <expected lines...>
  local name=$1
  shift
  if ! diff <(printf '%s' "${@/%/$'\n'}") "$FAKE/calls" >"$T/diff"; then
    echo "FAIL $name: tasks started (<  want, > got):"
    sed 's/^/    /' "$T/diff"
    failed=1
  fi
}
with=(env PATH="$T/bin:$PATH" "${blank[@]}" ZZ_HOLDOUT=1 MONTH=2026-11 AWS_REGION=us-east-2 METRICS="$T/metrics.md"
  GITHUB_OUTPUT="$T/github" GITHUB_STEP_SUMMARY="$T/github")
D=results/month=2026-10/_FAMILY_SUCCESS
P=parquet/month=2026-11/_SUCCESS
R=results/month=2026-11
L=engine/month=2026-11/labels/_SUCCESS

gate() { # gate <name> <status> <text> <stage>
  expect "gate: $1" "$2" "$3" "${with[@]}" STAGE="$4" bash "$S/run-holdout.sh" gate
}
world "$P"; gate "discovery family unfinished" 1 "discovery month is not final" parse
world "$D"; gate "parse may start" 0 "gate passed: stage=parse" parse
for f in zz-parse zz-spark; do
  echo "$f" >"$FAKE/running"
  gate "$f runs" 1 "1 $f task(s) running" parse
done
touch "$FAKE/broken"; gate "S3 does not answer" 1 "could not list" parse
world "$D" "$P"; gate "parsed already" 1 "already parsed" parse
world "$D"; gate "parse unfinished" 1 "the parse has not finished" analyze
world "$D" "$P"; gate "analyze may start" 0 "labels_done=false" analyze
echo 1233 >"$FAKE/games_read"; gate "count mismatch" 1 "the parse read 1233 games, Lichess publishes 1234" analyze
expect "gate: this repository's METRICS.md has the published count" 1 "Lichess publishes 95146393" "${with[@]}" METRICS=METRICS.md bash "$S/run-holdout.sh" gate
world "$D" "$P" "$L"; gate "labels done" 0 "labels_done=true" analyze
expect "gate: no published count" 1 "needs exactly one" "${with[@]}" METRICS="$T/no-count.md" bash "$S/run-holdout.sh" gate

world "$D"
expect "parse: summary commands" 0 "--tasks 0123456789abcdef0123456789abcdef" "${with[@]}" bash "$S/run-month.sh" start
calls "parse passes -holdout" "parse -in https://database.lichess.org/standard/lichess_db_standard_rated_2026-11.pgn.zst -out s3://zz-data-test/parquet/month=2026-11 -holdout"

cd "$T/work" # run-spark.sh leaves its downloads here
month_cmd="--month 2026-11 --data s3a://zz-data-test --holdout"
family_cmd="--job family $month_cmd"
confirm_cmd="--job confirm --data s3a://zz-data-test"
chain() { # chain <name> <status> <text> <stage>
  expect "chain: $1" "$2" "$3" "${with[@]}" STAGE="$4" bash "$S/run-spark.sh" holdout
}
world "$D" "$P"
chain "analyze runs everything, waiting for the labels" 0 "| primary | h1 | -0.02 | [-0.03, -0.01] | 0.001 | true | -0.02 | [-0.03, -0.01] | 0.001 | true | true |" analyze
calls "analyze order" "$month_cmd" slept "$family_cmd" "$confirm_cmd"
world "$D" "$P" "$R/_SUCCESS" "$R/_FAMILY_SUCCESS" "$L"
chain "a finished month and family are skipped" 0 "skipping the family job" analyze
calls "only confirm reruns" "$confirm_cmd"
world "$D" "$P" "$R/_SUCCESS" "$L"; chain "family alone" 0 "holdout month; verdicts" family
calls "family alone" "$family_cmd"
chain "confirm alone" 0 "| loss_types | humiliation_vs_plain | -0.02 | [-0.03, -0.01] | 0.001 | true | null | [null, null] | null | null | false |" confirm
calls "then confirm alone" "$family_cmd" "$confirm_cmd"
world "$D" "$P"; echo 1 >"$FAKE/exit"
chain "a failed month job stops the chain" 1 "the Spark task did not exit 0" analyze
calls "nothing after a failure" "$month_cmd"
world "$D" "$P"; echo zz-spark >"$FAKE/running"
chain "a running zz-spark task" 1 "dispatch the stage again when it has stopped" analyze

world; echo 0 >"$FAKE/exit"
expect "run-spark's own family run is unchanged" 1 "_FAMILY_SUCCESS is missing" "${with[@]}" ZZ_HOLDOUT='' MONTH=2026-10 JOB=family bash "$S/run-spark.sh" run
calls "no --holdout outside run-holdout" "--job family --month 2026-10 --data s3a://zz-data-test"

spread_run=("${with[@]}" ZZ_HOLDOUT='' MONTH=2026-10 JOB=spread)
spread_cmd="--job spread --month 2026-10 --data s3a://zz-data-test"
world
expect "spread run: the null row" 0 "| blitz | 1 | null | null | [null, null] | null | null |" "${spread_run[@]}" bash "$S/run-spark.sh" run
for text in "| bullet | 12 | -0.01 | 0.002 | [0.001, 0.003] | 0.0005 | 0.04 |" "Exploratory"; do
  grep -qF -- "$text" "$T/github" || { echo "FAIL spread summary lacks \"$text\""; failed=1; }
done
calls "spread command" "$spread_cmd"
world
expect "spread run with overwrite" 0 "" "${spread_run[@]}" OVERWRITE=true bash "$S/run-spark.sh" run
calls "spread command with overwrite" "$spread_cmd --overwrite"
world
expect "spread without its file" 1 "player_spread.json is missing" "${spread_run[@]}" TASK_ID=0123456789abcdef0123456789abcdef bash "$S/run-spark.sh" run

((failed)) || echo "holdout-test: ok"
exit "$failed"
