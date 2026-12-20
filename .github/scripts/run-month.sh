#!/usr/bin/env bash
# Used by .github/workflows/run-month.yml (D46) and run-holdout.yml (D76).
#   check: validate MONTH, DAYS and TASK_ID; refuse the holdout month (D23).
#   run:   start the zz-parse task (unless TASK_ID is set), poll it once a
#          minute until it stops, and exit 1 unless the container exited 0.
#   start: start the task and exit 0 without waiting; the job summary gets the
#          commands that check on it.
# ZZ_HOLDOUT=1, set by run-holdout.yml only, makes check accept the holdout
# month and nothing else, and passes -holdout to the parser.
# zz-apply sessions last at most an hour, and a month runs for hours, so the
# poll re-assumes zz-apply with a fresh GitHub OIDC token every 45 minutes.
# Output carries IDs, counts and statuses only.
set -euo pipefail

HOLDOUT_MONTH=2026-11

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
  if [[ -n $DAYS ]]; then
    last=$(date -u -d "$MONTH-01 +1 month -1 day" +%d)
    if [[ ! $DAYS =~ ^[1-9][0-9]?$ ]] || ((10#$DAYS > 10#$last - 1)); then
      echo "::error::days must be blank (whole month) or 1-$((10#$last - 1)) for $MONTH"
      exit 1
    fi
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
    --role-arn "$APPLY_ROLE" --role-session-name "zz-run-month-$GITHUB_RUN_ID" \
    --web-identity-token "$token" --duration-seconds 3600 \
    --query Credentials --output json)
  AWS_ACCESS_KEY_ID=$(jq -r .AccessKeyId <<<"$creds")
  AWS_SECRET_ACCESS_KEY=$(jq -r .SecretAccessKey <<<"$creds")
  AWS_SESSION_TOKEN=$(jq -r .SessionToken <<<"$creds")
  echo "::add-mask::$AWS_SECRET_ACCESS_KEY"
  echo "::add-mask::$AWS_SESSION_TOKEN"
  export AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN
}

start_task() {
  local bucket subnets sg overrides arn
  bucket=$(aws s3api list-buckets --query "Buckets[?starts_with(Name, 'zz-data-')].Name" --output text)
  subnets=$(aws ec2 describe-subnets --filters "Name=tag:Name,Values=zz-public-*" \
    --query 'Subnets[].SubnetId' --output text | tr '\t' ',')
  sg=$(aws ec2 describe-security-groups --filters "Name=group-name,Values=zz-parse" \
    --query 'SecurityGroups[0].GroupId' --output text)
  if [[ -z $bucket || $bucket == *$'\t'* || -z $subnets || $sg == None ]]; then
    echo "::error::could not find exactly one zz-data-* bucket, the public subnets and the zz-parse security group; has terraform.yml applied?"
    exit 1
  fi
  overrides=$(jq -nc --arg m "$MONTH" --arg d "$DAYS" --arg b "$bucket" --arg h "${ZZ_HOLDOUT:-}" '{containerOverrides: [{
    name: "parser",
    command: (["parse",
      "-in", "https://database.lichess.org/standard/lichess_db_standard_rated_\($m).pgn.zst",
      "-out", "s3://\($b)/parquet/month=\($m)"] + (if $d == "" then [] else ["-days", $d] end) + (if $h == "1" then ["-holdout"] else [] end))
  }]}')
  arn=$(aws ecs run-task --cluster zz --task-definition zz-parse --launch-type FARGATE \
    --network-configuration "awsvpcConfiguration={subnets=[$subnets],securityGroups=[$sg],assignPublicIp=ENABLED}" \
    --overrides "$overrides" --query 'tasks[0].taskArn' --output text)
  if [[ -z $arn || $arn == None ]]; then
    echo "::error::run-task started no task"
    exit 1
  fi
  TASK_ID=${arn##*/}
  echo "started task $TASK_ID for month=$MONTH days=${DAYS:-all} (output prefix parquet/month=$MONTH/)"
}

wait_task() {
  local refreshed status started=$SECONDS
  refreshed=$SECONDS
  while :; do
    if ((SECONDS - refreshed > 45 * 60)); then
      refresh_credentials
      refreshed=$SECONDS
    fi
    status=$(aws ecs describe-tasks --cluster zz --tasks "$TASK_ID" \
      --query 'tasks[0].[lastStatus, containers[0].exitCode, stoppedReason]' --output text)
    read -r last exit_code reason <<<"$status"
    if [[ $last == STOPPED ]]; then
      echo "task $TASK_ID stopped after $(((SECONDS - started) / 60)) min here: exit_code=$exit_code reason=$reason"
      echo "Logs: CloudWatch log group /zz/ecs/parse, stream parse/parser/$TASK_ID"
      [[ $exit_code == 0 ]] && return 0
      echo "::error::the parse task did not exit 0"
      exit 1
    fi
    echo "$(date -u +%H:%M) $last"
    sleep 60
  done
}

# Copy-paste commands for a task nobody waits for. They look the bucket up, so
# the summary does not show its name.
start_summary() {
  local region="--region ${AWS_REGION:?}"
  {
    echo "### zz-parse task for $MONTH: started, not waited for"
    echo
    echo "Task ID: \`$TASK_ID\`. Its own cap is 20 hours (D49). To check on it:"
    echo
    echo '```'
    echo "aws ecs describe-tasks $region --cluster zz --tasks $TASK_ID --query 'tasks[0].[lastStatus, containers[0].exitCode, stoppedReason]' --output text"
    echo "bucket=\$(aws s3api list-buckets --query \"Buckets[?starts_with(Name, 'zz-data-')].Name\" --output text)"
    echo "aws s3 ls $region \"s3://\$bucket/parquet/month=$MONTH/_SUCCESS\""
    echo '```'
  } >>"${GITHUB_STEP_SUMMARY:-/dev/stdout}"
}

case ${1:-} in
check) check ;;
run)
  check
  [[ -n $TASK_ID ]] || start_task
  wait_task
  ;;
start)
  check
  start_task
  start_summary
  ;;
*)
  echo "usage: run-month.sh check|run|start" >&2
  exit 2
  ;;
esac
