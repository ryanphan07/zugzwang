#!/usr/bin/env bash
# Used by .github/workflows/run-engine.yml (D64) and run-holdout.yml (D76).
#   check: validate MODE, MONTH and CONCURRENCY; refuse the holdout month (D23).
#   run:   find the zz-data-* bucket and run `zugzwang engine-run`.
# ZZ_HOLDOUT=1, set by run-holdout.yml only, makes check accept the holdout
# month's sample and nothing else, and passes -holdout: N from the 2026-10
# probe (D77).
# zz-apply sessions last at most an hour and a sample runs for hours, so the
# Go SDK assumes zz-apply itself from a GitHub OIDC token file (web identity),
# which a background loop rewrites every 4 minutes; the SDK re-reads it each
# time it refreshes credentials. Output carries counts, seconds and GB-s only.
set -euo pipefail

HOLDOUT_MONTH=2026-11

check() {
  if [[ ! $MODE =~ ^(check|probe|sample)$ ]]; then
    echo "::error::mode must be check, probe or sample"
    exit 1
  fi
  if [[ ! $MONTH =~ ^20[0-9]{2}-(0[1-9]|1[0-2])$ ]]; then
    echo "::error::month must be YYYY-MM"
    exit 1
  fi
  if [[ ${ZZ_HOLDOUT:-} == 1 ]]; then
    if [[ $MONTH != "$HOLDOUT_MONTH" ]]; then
      echo "::error::ZZ_HOLDOUT=1 accepts the holdout month $HOLDOUT_MONTH only (D76)"
      exit 1
    fi
    if [[ $MODE != sample ]]; then
      echo "::error::the holdout month has no $MODE run: its N comes from the discovery probe (D77)"
      exit 1
    fi
  elif [[ $MONTH == "$HOLDOUT_MONTH" ]]; then
    echo "::error::$HOLDOUT_MONTH is the holdout month (D23); this workflow refuses it."
    exit 1
  fi
  if [[ -n $CONCURRENCY && ! $CONCURRENCY =~ ^[1-9][0-9]?$ ]]; then
    echo "::error::concurrency must be blank or 1-99"
    exit 1
  fi
}

write_token() {
  local token
  token=$(curl -sSf -H "Authorization: bearer $ACTIONS_ID_TOKEN_REQUEST_TOKEN" \
    "$ACTIONS_ID_TOKEN_REQUEST_URL&audience=sts.amazonaws.com" | jq -r .value)
  echo "::add-mask::$token"
  printf '%s' "$token" >"$TOKEN_FILE.tmp"
  mv "$TOKEN_FILE.tmp" "$TOKEN_FILE"
}

run() {
  local bucket
  bucket=$(aws s3api list-buckets --query "Buckets[?starts_with(Name, 'zz-data-')].Name" --output text)
  if [[ -z $bucket || $bucket == *$'\t'* ]]; then
    echo "::error::could not find exactly one zz-data-* bucket; has terraform.yml applied?"
    exit 1
  fi
  go build -o "$RUNNER_TEMP/zugzwang" ./cmd/zugzwang

  TOKEN_FILE="$RUNNER_TEMP/oidc-token"
  umask 077
  write_token
  (while sleep 240; do write_token || echo "::warning::OIDC token refresh failed"; done) &
  # refresher is global: the EXIT trap runs after run() has returned.
  refresher=$!
  trap 'kill "$refresher" 2>/dev/null || true; rm -f "$TOKEN_FILE"' EXIT

  env -u AWS_ACCESS_KEY_ID -u AWS_SECRET_ACCESS_KEY -u AWS_SESSION_TOKEN \
    AWS_ROLE_ARN="$APPLY_ROLE" AWS_WEB_IDENTITY_TOKEN_FILE="$TOKEN_FILE" \
    AWS_ROLE_SESSION_NAME="zz-run-engine-$GITHUB_RUN_ID" \
    "$RUNNER_TEMP/zugzwang" engine-run -mode "$MODE" -month "$MONTH" -bucket "$bucket" \
    ${CONCURRENCY:+-concurrency "$CONCURRENCY"} ${ZZ_HOLDOUT:+-holdout} | tee "$RUNNER_TEMP/engine-run.txt"

  {
    echo "### engine-run $MODE $MONTH"
    echo '```'
    tail -n 1 "$RUNNER_TEMP/engine-run.txt"
    echo '```'
  } >>"$GITHUB_STEP_SUMMARY"
}

case ${1:-} in
check) check ;;
run)
  check
  run
  ;;
*)
  echo "usage: run-engine.sh check|run" >&2
  exit 2
  ;;
esac
