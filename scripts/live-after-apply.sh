#!/usr/bin/env bash
# The last step of the apply job (.github/workflows/terraform.yml). While the
# live host is on, it waits for the public address to answer /healthz, runs
# scripts/live-check.sh and puts the address in the job summary. With the switch
# off there is no live_site_url output, and it does nothing.
#
# Run it in infra/main after terraform init:
#   scripts/live-after-apply.sh [seconds to wait] [seconds between tries]
set -euo pipefail

wait=${1:-900}
pause=${2:-10}
summary=${GITHUB_STEP_SUMMARY:-/dev/stderr}
section='docs/runbook.md, "The check after a deploy failed"'
here=$(cd "$(dirname "$0")" && pwd)

say() { echo "$*" | tee -a "$summary"; }
die() {
  say "**FAILED:** $*"
  say "What to do: $section."
  exit 1
}

# Outputs can hold what must not be printed: only the address is taken out.
outputs=$(terraform output -json) || die "cannot read Terraform's outputs"
url=$(python3 -I -c 'import json, sys
print((json.load(sys.stdin).get("live_site_url") or {}).get("value") or "")' <<<"$outputs") ||
  die "cannot read Terraform's outputs"
if [ -z "$url" ]; then
  echo "The live host is switched off: nothing to check."
  exit 0
fi

say "### Live site: $url"
deadline=$((SECONDS + wait))
until [ "$(curl --silent --max-time 15 "$url/healthz" 2>/dev/null || true)" = ok ]; do
  [ "$SECONDS" -lt "$deadline" ] || die "$url/healthz did not answer ok within $wait seconds"
  sleep "$pause"
done

status=0
report=$("$here/live-check.sh" "$url" 2>&1) || status=$?
say '```'
say "$report"
say '```'
[ "$status" = 0 ] || die "scripts/live-check.sh found problems"
