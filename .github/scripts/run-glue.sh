#!/usr/bin/env bash
# Used by .github/workflows/run-glue.yml (D56).
#   check: validate MONTH and DAYS; refuse the holdout month (D23).
#   run:   start the zz-month Glue job, poll it once a minute until it ends,
#          and exit 1 unless it SUCCEEDED. For a full month, run the named
#          Athena count queries and exit 1 unless they equal summary.json's
#          rows_read (parsed) and rows_written (player_games).
# zz-apply sessions last at most an hour and a run may take three, so the
# poll re-assumes zz-apply with a fresh GitHub OIDC token every 45 minutes.
# Output carries IDs, counts, durations and statuses; for a full month the
# job summary also shows H1 and H2, labelled as discovery results. Nothing
# names a player.
set -euo pipefail

HOLDOUT_MONTH=2026-11
JOB=zz-month
WORKGROUP=zz
SUMMARY=${GITHUB_STEP_SUMMARY:-/dev/stdout}

check() {
  if [[ ! $MONTH =~ ^20[0-9]{2}-(0[1-9]|1[0-2])$ ]]; then
    echo "::error::month must be YYYY-MM"
    exit 1
  fi
  if [[ $MONTH == "$HOLDOUT_MONTH" ]]; then
    echo "::error::$HOLDOUT_MONTH is the holdout month (D23); this workflow refuses it."
    exit 1
  fi
  if [[ -n $DAYS ]]; then
    last=$(date -u -d "$MONTH-01 +1 month -1 day" +%d)
    if [[ ! $DAYS =~ ^[1-9][0-9]?$ ]] || ((10#$DAYS > 10#$last - 1)); then
      echo "::error::days must be blank (whole month) or 1-$((10#$last - 1)) for $MONTH"
      exit 1
    fi
  fi
}

refresh_credentials() {
  local token creds
  token=$(curl -sSf -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
    "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=sts.amazonaws.com" | jq -r .value)
  echo "::add-mask::$token"
  creds=$(env -u AWS_ACCESS_KEY_ID -u AWS_SECRET_ACCESS_KEY -u AWS_SESSION_TOKEN \
    aws sts assume-role-with-web-identity --no-sign-request \
    --role-arn "$APPLY_ROLE" --role-session-name "zz-run-glue-$GITHUB_RUN_ID" \
    --web-identity-token "$token" --duration-seconds 3600 \
    --query Credentials --output json)
  AWS_ACCESS_KEY_ID=$(jq -r .AccessKeyId <<<"$creds")
  AWS_SECRET_ACCESS_KEY=$(jq -r .SecretAccessKey <<<"$creds")
  AWS_SESSION_TOKEN=$(jq -r .SessionToken <<<"$creds")
  echo "::add-mask::$AWS_SECRET_ACCESS_KEY"
  echo "::add-mask::$AWS_SESSION_TOKEN"
  export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN
}

find_bucket() {
  local name
  name=$(aws s3api list-buckets --query "Buckets[?starts_with(Name, 'zz-data-')].Name" --output text)
  if [[ -z $name || $name == *$'\t'* ]]; then
    echo "::error::could not find exactly one zz-data-* bucket; has terraform.yml applied?"
    exit 1
  fi
  BUCKET=$name
  RESULTS="s3://$BUCKET/results/month=$MONTH"
}

start_run() {
  local args
  if ! aws glue get-job --job-name "$JOB" >/dev/null 2>&1; then
    echo "::error::$JOB does not exist: glue_job_enabled is false (D57)"
    exit 1
  fi
  args=$(jq -nc --arg m "$MONTH" --arg d "$DAYS" --arg b "$BUCKET" \
    '{"--month": $m, "--data": "s3://\($b)"} + (if $d == "" then {} else {"--days": $d} end)')
  RUN_ID=$(aws glue start-job-run --job-name "$JOB" --arguments "$args" --query JobRunId --output text)
  echo "started $JOB run $RUN_ID for month=$MONTH days=${DAYS:-all} (output prefix results/month=$MONTH/)"
}

# Sets RUN_JSON to get-job-run's JobRun once the run reaches a final state.
wait_run() {
  local refreshed=$SECONDS state
  while :; do
    if ((SECONDS - refreshed > 45 * 60)); then
      refresh_credentials
      refreshed=$SECONDS
    fi
    RUN_JSON=$(aws glue get-job-run --job-name "$JOB" --run-id "$RUN_ID" --query JobRun --output json)
    state=$(jq -r .JobRunState <<<"$RUN_JSON")
    case $state in
    SUCCEEDED | FAILED | TIMEOUT | STOPPED | ERROR | EXPIRED) break ;;
    esac
    echo "$(date -u +%H:%M) $state"
    sleep 60
  done
  # DPUSeconds is reported for auto-scaled runs only; zz-month has fixed
  # workers (G.1X = 1 DPU each), so otherwise it is execution time x workers.
  local secs workers dpu dpu_source=reported
  secs=$(jq -r '.ExecutionTime // 0' <<<"$RUN_JSON")
  workers=$(jq -r '.NumberOfWorkers // 0' <<<"$RUN_JSON")
  dpu=$(jq -r '.DPUSeconds // empty' <<<"$RUN_JSON")
  if [[ -z $dpu ]]; then
    dpu=$((secs * workers))
    dpu_source="execution time x $workers G.1X workers"
  fi
  {
    echo "### zz-month run (month=$MONTH, days=${DAYS:-all})"
    echo
    echo "| run ID | state | worker type | workers | execution time (s) | DPU-seconds |"
    echo "| --- | --- | --- | --- | --- | --- |"
    echo "| $RUN_ID | $state | $(jq -r '.WorkerType // "?"' <<<"$RUN_JSON") | $workers | $secs | $dpu ($dpu_source) |"
    echo
  } >>"$SUMMARY"
  echo "run $RUN_ID ended: state=$state execution_time_s=$secs dpu_seconds=$dpu"
  echo "Logs: CloudWatch log groups /aws-glue/jobs/output and /aws-glue/jobs/error, stream $RUN_ID"
  if [[ $state != SUCCEEDED ]]; then
    echo "::error::the Glue run did not succeed: $(jq -r '.ErrorMessage // "no message"' <<<"$RUN_JSON")"
    exit 1
  fi
}

stage_counts() {
  aws s3api head-object --bucket "$BUCKET" --key "results/month=$MONTH/_SUCCESS" >/dev/null || {
    echo "::error::$RESULTS/_SUCCESS is missing after a successful run"
    exit 1
  }
  aws s3 cp "$RESULTS/summary.json" summary.json --only-show-errors
  {
    echo "#### Stage counts (summary.json)"
    echo
    echo "| stage | count |"
    echo "| --- | --- |"
    jq -r '
      (.parse | to_entries[] | "| parse \(.key) | \(.value) |"),
      "| Parquet rows | \(.parquet_rows) |",
      "| sessions rows_read | \(.rows_read) |",
      (.rows_excluded | to_entries[] | "| sessions excluded \(.key) | \(.value) |"),
      "| sessions rows_written | \(.rows_written) |",
      "| players | \(.players) |",
      "| sessions | \(.sessions) |",
      (.games_by_speed_class | to_entries[] | "| rows \(.key) | \(.value) |"),
      "| H1 treated | \(.h1_treated) |",
      "| H2 treated | \(.h2_treated) |",
      "| overlap excluded | \(.overlap_excluded) |"' summary.json
    echo
  } >>"$SUMMARY"
}

# Prints the single count a named query returns for MONTH.
athena_count() {
  local name=$1 ids query qid state
  ids=$(aws athena list-named-queries --work-group "$WORKGROUP" --query NamedQueryIds --output text)
  # shellcheck disable=SC2086 # ids is a whitespace-separated list
  query=$(aws athena batch-get-named-query --named-query-ids $ids \
    --query "NamedQueries[?Name=='$name'] | [0].QueryString" --output text)
  if [[ -z $query || $query == None ]]; then
    echo "::error::named query $name not found in workgroup $WORKGROUP" >&2
    exit 1
  fi
  qid=$(aws athena start-query-execution --work-group "$WORKGROUP" --query-string "$query" \
    --execution-parameters "'$MONTH'" --query QueryExecutionId --output text)
  while :; do
    state=$(aws athena get-query-execution --query-execution-id "$qid" \
      --query QueryExecution.Status.State --output text)
    case $state in
    SUCCEEDED) break ;;
    FAILED | CANCELLED)
      echo "::error::Athena query $name ($qid) $state" >&2
      exit 1
      ;;
    esac
    sleep 5
  done
  aws athena get-query-results --query-execution-id "$qid" \
    --query 'ResultSet.Rows[1].Data[0].VarCharValue' --output text
}

reconcile() {
  local parsed games want_parsed want_games ok=1
  parsed=$(athena_count zz-count-parsed)
  games=$(athena_count zz-count-player-games)
  want_parsed=$(jq -r .rows_read summary.json)
  want_games=$(jq -r .rows_written summary.json)
  {
    echo "#### Athena reconciliation"
    echo
    echo "| table (month=$MONTH) | Athena count | summary.json | match |"
    echo "| --- | --- | --- | --- |"
    echo "| zz.parsed | $parsed | rows_read $want_parsed | $([[ $parsed == "$want_parsed" ]] && echo yes || echo NO) |"
    echo "| zz.player_games | $games | rows_written $want_games | $([[ $games == "$want_games" ]] && echo yes || echo NO) |"
    echo
  } >>"$SUMMARY"
  [[ $parsed == "$want_parsed" ]] || ok=0
  [[ $games == "$want_games" ]] || ok=0
  if ((!ok)); then
    echo "::error::Athena counts do not match summary.json (parsed $parsed vs $want_parsed, player_games $games vs $want_games)"
    exit 1
  fi
  echo "Athena counts match: parsed=$parsed player_games=$games"
}

estimates() {
  aws s3 cp "$RESULTS/estimates.json" estimates.json --only-show-errors
  {
    echo "#### H1 and H2: discovery month, not confirmed"
    echo
    echo "| test | estimate | 95% CI | p | Holm p | reject | meaningful | games | players | label |"
    echo "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |"
    jq -r '.primary[] | "| \(.name) | \(.estimate) | [\(.ci_low), \(.ci_high)] | \(.p) | \(.p_holm) | \(.reject) | \(.meaningful) | \(.games) | \(.players) | discovery month, not confirmed |"' estimates.json
    echo
  } >>"$SUMMARY"
}

case ${1:-} in
check) check ;;
run)
  check
  find_bucket
  start_run
  wait_run
  stage_counts
  if [[ -z $DAYS ]]; then
    reconcile
    estimates
  fi
  ;;
*)
  echo "usage: run-glue.sh check|run" >&2
  exit 2
  ;;
esac
