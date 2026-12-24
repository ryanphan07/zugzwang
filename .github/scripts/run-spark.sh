#!/usr/bin/env bash
# Used by .github/workflows/run-spark.yml (D70) and run-holdout.yml (D76).
#   check: validate MONTH, JOB, DAYS, OVERWRITE and TASK_ID; refuse the holdout
#          month (D23), overwrite=true together with days (D71), job=family
#          together with days (D73: the labels cover a full month only) and
#          job=spread together with days or ZZ_HOLDOUT=1.
#   run:   refuse while a zz-parse or another zz-spark task runs (the 6 vCPU
#          Fargate quota fits one 4-vCPU task, D68); start the zz-spark task
#          (unless TASK_ID is set), poll it once a minute until it stops, and
#          exit 1 unless the container exited 0. Then write summary.json's
#          stage counts to the job summary and, for a full month, check the
#          Athena tables' counts against them. With JOB=family, write the
#          family's counts and results and the H1/H2 rows instead (D73). With
#          JOB=spread, write player_spread.json's row per speed instead.
#   holdout: run-holdout.yml's Spark steps for STAGE (D76). analyze: the month
#          job, wait for the engine sample's labels, the family job, the confirm
#          job; family or confirm: that job alone. A job whose marker exists is
#          skipped and only its summary is written again. One wait budget covers
#          the whole chain.
# ZZ_HOLDOUT=1, set by run-holdout.yml only, makes check accept the holdout
# month and nothing else, and passes --holdout to the month and family jobs.
# Where the task writes (D71): results/month=M/ for a full month, results/smoke/
# month=M/days=N/ for a days run. find_bucket computes RESULTS by the same rule
# as results_dir() in spark/zugzwang/month.py; keep the two identical. A full
# run on a prefix that already holds output fails unless OVERWRITE=true, which
# adds --overwrite to the task's command.
# The spending cap is the task's own: `timeout` in the task definition's
# entry point ends the job after MAX_HOURS. The runner's deadline only ends
# the wait (GitHub stops hosted jobs at 6 hours); rerun with task_id to keep
# waiting. A task found running past the cap plus 15 minutes is stopped.
# zz-apply sessions last at most an hour, so the poll re-assumes zz-apply with
# a fresh GitHub OIDC token every 45 minutes.
# Output carries IDs, counts, durations and statuses only: no estimate, except
# for JOB=family, whose summary prints the family and H1/H2 rows (D73), and
# JOB=spread, whose summary prints the exploratory spread rows.
set -euo pipefail

HOLDOUT_MONTH=2026-11
CLUSTER=zz
FAMILY=zz-spark
MAX_HOURS=10      # keep in step with spark_max_hours in infra/main/ecs.tf
TASK_VCPU=4       # the zz-spark task definition's cpu, for vCPU-hours
WAIT_MINUTES=345  # for the whole script, under the workflow's 360-minute job timeout
REFRESHED=0       # $SECONDS at the last credential refresh; the workflow's are fresh at the start
WORKGROUP=zz
SUMMARY=${GITHUB_STEP_SUMMARY:-/dev/stdout}

check() {
  if [[ ! $MONTH =~ ^20[0-9]{2}-(0[1-9]|1[0-2])$ ]]; then
    echo "::error::month must be YYYY-MM"
    exit 1
  fi
  if [[ ${ZZ_HOLDOUT:-} == 1 ]]; then
    if [[ $MONTH != "$HOLDOUT_MONTH" ]]; then
      echo "::error::ZZ_HOLDOUT=1 accepts the holdout month $HOLDOUT_MONTH only (D76)"
      exit 1
    fi
  elif [[ $MONTH == "$HOLDOUT_MONTH" ]]; then
    echo "::error::$HOLDOUT_MONTH is the holdout month (D23); this workflow refuses it."
    exit 1
  fi
  if [[ ${ZZ_HOLDOUT:-} == 1 && ! ${STAGE:-} =~ ^(analyze|family|confirm)$ ]]; then
    echo "::error::stage must be analyze, family or confirm"
    exit 1
  fi
  if [[ ! ${JOB:-month} =~ ^(month|family|spread)$ ]]; then
    echo "::error::job must be month, family or spread"
    exit 1
  fi
  if [[ ${JOB:-month} == spread && ${ZZ_HOLDOUT:-} == 1 ]]; then
    echo "::error::job=spread does not run on the holdout month"
    exit 1
  fi
  if [[ ${JOB:-month} == spread && -n $DAYS ]]; then
    echo "::error::job=spread takes no days: it reads a finished full month"
    exit 1
  fi
  if [[ ${JOB:-month} == family && -n $DAYS ]]; then
    echo "::error::job=family takes no days: the engine labels cover a full month only (D73)"
    exit 1
  fi
  if [[ -n $DAYS ]]; then
    last=$(date -u -d "$MONTH-01 +1 month -1 day" +%d)
    if [[ ! $DAYS =~ ^[1-9][0-9]?$ ]] || ((10#$DAYS > 10#$last - 1)); then
      echo "::error::days must be blank (whole month) or 1-$((10#$last - 1)) for $MONTH"
      exit 1
    fi
  fi
  if [[ ${OVERWRITE:-false} != true && ${OVERWRITE:-false} != false ]]; then
    echo "::error::overwrite must be true or false"
    exit 1
  fi
  if [[ ${OVERWRITE:-false} == true && -n $DAYS ]]; then
    echo "::error::overwrite applies to a full month; a days run replaces only its own smoke prefix (D71)"
    exit 1
  fi
  if [[ -n $TASK_ID && ! $TASK_ID =~ ^[0-9a-f]{32}$ ]]; then
    echo "::error::task_id must be an ECS task ID (32 hex characters)"
    exit 1
  fi
}

refresh_credentials() {
  local token creds
  token=$(curl -sSf -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
    "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=sts.amazonaws.com" | jq -r .value)
  echo "::add-mask::$token"
  creds=$(env -u AWS_ACCESS_KEY_ID -u AWS_SECRET_ACCESS_KEY -u AWS_SESSION_TOKEN \
    aws sts assume-role-with-web-identity --no-sign-request \
    --role-arn "$APPLY_ROLE" --role-session-name "zz-run-spark-$GITHUB_RUN_ID" \
    --web-identity-token "$token" --duration-seconds 3600 \
    --query Credentials --output json)
  AWS_ACCESS_KEY_ID=$(jq -r .AccessKeyId <<<"$creds")
  AWS_SECRET_ACCESS_KEY=$(jq -r .SecretAccessKey <<<"$creds")
  AWS_SESSION_TOKEN=$(jq -r .SessionToken <<<"$creds")
  echo "::add-mask::$AWS_SECRET_ACCESS_KEY"
  echo "::add-mask::$AWS_SESSION_TOKEN"
  export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN
}

refresh_if_due() {
  if ((SECONDS - REFRESHED > 45 * 60)); then
    refresh_credentials
    REFRESHED=$SECONDS
  fi
}

out_of_time() {
  ((SECONDS > WAIT_MINUTES * 60))
}

# Whether one S3 key exists. A failed call ends the script instead of reading as "no".
exists() {
  local key
  key=$(aws s3api list-objects-v2 --bucket "$BUCKET" --prefix "$1" --max-keys 1 --no-paginate \
    --query 'Contents[0].Key' --output text) || {
    echo "::error::could not list $1 in the data bucket"
    exit 1
  }
  [[ -n $key && $key != None ]]
}

find_bucket() {
  local name
  name=$(aws s3api list-buckets --query "Buckets[?starts_with(Name, 'zz-data-')].Name" --output text)
  if [[ -z $name || $name == *$'\t'* ]]; then
    echo "::error::could not find exactly one zz-data-* bucket; has terraform.yml applied?"
    exit 1
  fi
  BUCKET=$name
  # Same rule as results_dir() in spark/zugzwang/month.py (D71).
  if [[ -n $DAYS ]]; then
    PREFIX="results/smoke/month=$MONTH/days=$DAYS"
  else
    PREFIX="results/month=$MONTH"
  fi
  RESULTS="s3://$BUCKET/$PREFIX"
}

# Prints how many tasks of a family are running or about to.
running() {
  aws ecs list-tasks --cluster "$CLUSTER" --family "$1" --desired-status RUNNING \
    --query 'length(taskArns)' --output text
}

start_task() {
  local subnets sg overrides arn n
  if ! aws ecs describe-task-definition --task-definition "$FAMILY" >/dev/null 2>&1; then
    echo "::error::task definition $FAMILY does not exist: has terraform.yml applied with spark_task_enabled = true?"
    exit 1
  fi
  n=$(running zz-parse)
  if ((n > 0)); then
    echo "::error::$n zz-parse task(s) running; the Fargate quota (6 vCPU) fits one 4-vCPU task, so wait for it (D68)"
    exit 1
  fi
  n=$(running "$FAMILY")
  if ((n > 0)); then
    if [[ ${ZZ_HOLDOUT:-} == 1 ]]; then
      echo "::error::a $FAMILY task is already running; dispatch the stage again when it has stopped"
    else
      echo "::error::a $FAMILY task is already running; rerun with its task_id to wait for it"
    fi
    exit 1
  fi
  subnets=$(aws ec2 describe-subnets --filters "Name=tag:Name,Values=zz-public-*" \
    --query 'Subnets[].SubnetId' --output text | tr '\t' ',')
  sg=$(aws ec2 describe-security-groups --filters "Name=group-name,Values=zz-parse" \
    --query 'SecurityGroups[0].GroupId' --output text)
  if [[ -z $subnets || $sg == None ]]; then
    echo "::error::could not find the public subnets and the zz-parse security group; has terraform.yml applied?"
    exit 1
  fi
  overrides=$(jq -nc --arg m "$MONTH" --arg d "$DAYS" --arg b "$BUCKET" --arg o "${OVERWRITE:-false}" --arg j "${JOB:-month}" --arg h "${ZZ_HOLDOUT:-}" '{containerOverrides: [{
    name: "spark",
    command: (if $j == "confirm" then ["--job", $j, "--data", "s3a://\($b)"] else
      (if $j == "family" or $j == "spread" then ["--job", $j] else [] end) + ["--month", $m, "--data", "s3a://\($b)"] + (if $d == "" then [] else ["--days", $d] end) + (if $o == "true" then ["--overwrite"] else [] end) + (if $h == "1" then ["--holdout"] else [] end)
    end)
  }]}')
  arn=$(aws ecs run-task --cluster "$CLUSTER" --task-definition "$FAMILY" --launch-type FARGATE \
    --network-configuration "awsvpcConfiguration={subnets=[$subnets],securityGroups=[$sg],assignPublicIp=ENABLED}" \
    --overrides "$overrides" --query 'tasks[0].taskArn' --output text)
  if [[ -z $arn || $arn == None ]]; then
    echo "::error::run-task started no task"
    exit 1
  fi
  TASK_ID=${arn##*/}
  echo "started task $TASK_ID for job=${JOB:-month} month=$MONTH days=${DAYS:-all} overwrite=${OVERWRITE:-false} (output prefix $PREFIX/)"
}

# Seconds since the epoch for an ISO timestamp from describe-tasks; empty for None.
epoch() {
  if [[ -n $1 && $1 != None ]]; then
    date -u -d "$1" +%s
  fi
}

wait_task() {
  local status last exit_code reason started stopped secs vcpu_h next
  next="rerun with task_id=$TASK_ID to keep waiting"
  [[ ${ZZ_HOLDOUT:-} != 1 ]] || next="dispatch stage=$STAGE again when task $TASK_ID has stopped"
  while :; do
    refresh_if_due
    status=$(aws ecs describe-tasks --cluster "$CLUSTER" --tasks "$TASK_ID" \
      --query 'tasks[0].[lastStatus, containers[0].exitCode, startedAt, stoppedAt, stoppedReason]' --output text)
    IFS=$'\t' read -r last exit_code started stopped reason <<<"$status"
    started=$(epoch "$started")
    if [[ $last == STOPPED ]]; then
      stopped=$(epoch "$stopped")
      secs=$((${stopped:-0} - ${started:-${stopped:-0}}))
      vcpu_h=$(awk -v s="$secs" -v c="$TASK_VCPU" 'BEGIN { printf "%.2f", s * c / 3600 }')
      echo "task $TASK_ID stopped: exit_code=$exit_code run_s=$secs vcpu_hours=$vcpu_h reason=$reason"
      {
        echo "### zz-spark task (job=${JOB:-month}, month=$MONTH, days=${DAYS:-all})"
        echo
        echo "| task ID | exit code | run time (s) | vCPU-hours |"
        echo "| --- | --- | --- | --- |"
        echo "| $TASK_ID | $exit_code | $secs | $vcpu_h |"
        echo
      } >>"$SUMMARY"
      echo "Logs: CloudWatch log group /ecs/zz-spark, stream spark/spark/$TASK_ID"
      [[ $exit_code == 0 ]] && return 0
      [[ $exit_code == 124 || $exit_code == 137 ]] && echo "::error::the job hit its ${MAX_HOURS}-hour cap"
      echo "::error::the Spark task did not exit 0"
      exit 1
    fi
    if [[ -n $started ]] && (($(date -u +%s) - started > MAX_HOURS * 3600 + 15 * 60)); then
      echo "::error::task $TASK_ID is past its ${MAX_HOURS}-hour cap plus 15 minutes; stopping it"
      aws ecs stop-task --cluster "$CLUSTER" --task "$TASK_ID" --reason "run-spark: past the cap" >/dev/null
    fi
    if out_of_time; then
      echo "::error::still $last after $WAIT_MINUTES minutes; $next (the task's own cap is $MAX_HOURS hours)"
      exit 1
    fi
    echo "$(date -u +%H:%M) $last"
    sleep 60
  done
}

stage_counts() {
  aws s3api head-object --bucket "$BUCKET" --key "$PREFIX/_SUCCESS" >/dev/null || {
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
  } | tee -a "$SUMMARY"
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

# The Athena tables (D55) read what the task wrote: their counts must equal
# summary.json's.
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
  } | tee -a "$SUMMARY"
  [[ $parsed == "$want_parsed" ]] || ok=0
  [[ $games == "$want_games" ]] || ok=0
  if ((!ok)); then
    echo "::error::Athena counts do not match summary.json (parsed $parsed vs $want_parsed, player_games $games vs $want_games)"
    exit 1
  fi
  echo "Athena counts match: parsed=$parsed player_games=$games"
}

# job=family: the funnel counts, the four family rows and, so one log holds all
# of the month's results, the month job's H1/H2 rows (D73). jq prints null for a
# value that does not exist.
family_results() {
  local label="discovery month, not confirmed"
  [[ ${ZZ_HOLDOUT:-} != 1 ]] || label="holdout month; verdicts are in the confirmation table"
  aws s3api head-object --bucket "$BUCKET" --key "$PREFIX/_FAMILY_SUCCESS" >/dev/null || {
    echo "::error::$RESULTS/_FAMILY_SUCCESS is missing after a successful run"
    exit 1
  }
  aws s3 cp "$RESULTS/loss_type_family.json" loss_type_family.json --only-show-errors
  aws s3 cp "$RESULTS/estimates.json" estimates.json --only-show-errors
  {
    echo "#### Engine sample and evaluated games (loss_type_family.json)"
    echo
    echo "| stage | count |"
    echo "| --- | --- |"
    jq -r '
      "| sampled losses selected | \(.sample.selected) |",
      "| labelled | \(.sample.labelled) |",
      (.sample.skipped | to_entries[] | "| skipped \(.key) | \(.value) |"),
      "| labels matched to a loss | \(.funnel.labels_matched) |",
      "| followed by a game in the session | \(.funnel.followed_in_session) |",
      "| of those bullet or blitz | \(.funnel.followed_bullet_or_blitz) |",
      "| of those evaluated (baseline exists) | \(.funnel.evaluated) |",
      (.sampled_losses | to_entries[] | "| sampled losses, \(.key) | \(.value) |")' loss_type_family.json
    echo
    echo "labels_parquet_sha256: $(jq -r .sample.labels_parquet_sha256 loss_type_family.json)"
    echo
    echo "#### Loss-type family (Holm over 4): $label"
    echo
    echo "| test | estimate | 95% CI | se | p | Holm p | reject | meaningful | games | players | estimable | dropped replicates | label |"
    echo "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |"
    jq -r --arg l "$label" '.loss_types[] | "| \(.name) | \(.estimate) | [\(.ci_low), \(.ci_high)] | \(.se) | \(.p) | \(.p_holm) | \(.reject) | \(.meaningful) | \(.games) | \(.players) | \(.estimable) | \(.dropped_replicates) | \($l) |"' loss_type_family.json
    echo
    echo "#### H1 and H2 (Holm over 2): $label"
    echo
    echo "| test | estimate | 95% CI | se | p | Holm p | reject | meaningful | games | players | label |"
    echo "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |"
    jq -r --arg l "$label" '.primary[] | "| \(.name) | \(.estimate) | [\(.ci_low), \(.ci_high)] | \(.se) | \(.p) | \(.p_holm) | \(.reject) | \(.meaningful) | \(.games) | \(.players) | \($l) |"' estimates.json
    echo
  } | tee -a "$SUMMARY"
}

# job=spread: one row per speed from player_spread.json. The job has no success
# marker, so the file itself must be there. jq prints null for a value that does
# not exist.
spread_results() {
  aws s3api head-object --bucket "$BUCKET" --key "$PREFIX/player_spread.json" >/dev/null || {
    echo "::error::$RESULTS/player_spread.json is missing after a successful run"
    exit 1
  }
  aws s3 cp "$RESULTS/player_spread.json" player_spread.json --only-show-errors
  {
    echo "#### Spread between players (player_spread.json, month=$MONTH)"
    echo
    echo "Exploratory: defined after both months' averages were known. No test and no verdict. Compare the spread with the METRICS.md rows that start with 'Simulation, not data: player spread': players without any true spread also give a small positive value."
    echo
    echo "| speed | players | mean change | spread | 95% interval | standard error | typical difference |"
    echo "| --- | --- | --- | --- | --- | --- | --- |"
    jq -r '.speeds[] | "| \(.speed_class) | \(.players) | \(.mean_change) | \(.spread) | [\(.ci_low), \(.ci_high)] | \(.se) | \(.typical_difference) |"' player_spread.json
    echo
  } | tee -a "$SUMMARY"
}

# The confirmation table (D76): both months side by side, from results/confirmation.json.
confirm_results() {
  aws s3 cp "s3://$BUCKET/results/confirmation.json" confirmation.json --only-show-errors
  {
    echo "#### Confirmation (D25): meaningful in both months, in the same direction"
    echo
    echo "Secondary rows are exploratory (docs/analysis-plan.md): no Holm p, never confirmed. null: missing or not estimable."
    echo
    echo "| group | test | discovery estimate | 95% CI | Holm p | meaningful | holdout estimate | 95% CI | Holm p | meaningful | confirmed |"
    echo "| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |"
    jq -r '
      def side: "\(.estimate) | [\(.ci_low), \(.ci_high)] | \(.p_holm) | \(.meaningful)";
      . as $c | ("primary", "loss_types", "secondary") as $g | $c[$g][]
      | "| \($g) | \(.name | gsub("\\|"; " ")) | \(.discovery | side) | \(.holdout | side) | \(.confirmed) |"' confirmation.json
    echo
  } | tee -a "$SUMMARY"
}

# Runs one job of the holdout chain unless the marker it writes exists (D76).
holdout_job() {
  JOB=$1
  TASK_ID=""
  if [[ -n ${2:-} ]] && exists "$PREFIX/$2"; then
    echo "::notice::$PREFIX/$2 exists; skipping the $JOB job"
    return
  fi
  start_task
  wait_task
}

# The engine job of the same workflow run writes the labels' _SUCCESS last (D64).
wait_labels() {
  until exists "engine/month=$MONTH/labels/_SUCCESS"; do
    if out_of_time; then
      echo "::error::no engine labels after $WAIT_MINUTES minutes; when the engine job has finished, dispatch stage=family, then stage=confirm"
      exit 1
    fi
    echo "$(date -u +%H:%M) waiting for engine/month=$MONTH/labels/_SUCCESS"
    sleep 60
    refresh_if_due
  done
}

holdout() {
  if [[ ${ZZ_HOLDOUT:-} != 1 ]]; then
    echo "::error::the holdout steps run from run-holdout.yml only (D76)"
    exit 1
  fi
  check
  find_bucket
  if [[ $STAGE == analyze ]]; then
    holdout_job month _SUCCESS
    stage_counts
    reconcile
    wait_labels
  fi
  if [[ $STAGE != confirm ]]; then
    holdout_job family _FAMILY_SUCCESS
    family_results
  fi
  if [[ $STAGE != family ]]; then
    holdout_job confirm
    confirm_results
  fi
}

case ${1:-} in
check) check ;;
run)
  check
  find_bucket
  [[ -n $TASK_ID ]] || start_task
  wait_task
  if [[ ${JOB:-month} == family ]]; then
    family_results
  elif [[ ${JOB:-month} == spread ]]; then
    spread_results
  else
    stage_counts
    [[ -n $DAYS ]] || reconcile
  fi
  ;;
holdout) holdout ;;
*)
  echo "usage: run-spark.sh check|run|holdout" >&2
  exit 2
  ;;
esac
