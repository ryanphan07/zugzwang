#!/usr/bin/env bash
# "Rebuild from nothing", as far as one machine can show it: from a copy of the
# repository in an empty directory, check the Terraform, build the image, start
# the live host's containers as Terraform describes them, look at the site with
# live-check.sh, and restore a backup. No AWS credentials and no AWS call.
#
#   make live-rebuild-check
#
# Needs Docker, Go, Terraform, python3 and curl, and the network for images, Go
# modules and Terraform providers. It removes the containers, the image and the
# directory it made. Images pulled from registries stay.
#
# What only AWS can show: the IAM policies and the boundary, the host booting and
# mounting its disk, ECS placing the services, the secrets reaching them, the
# memory of a t3.small, CloudFront with its certificate and redirect, SNS mail,
# the CloudWatch alarm, the scheduled backup and its upload to S3.
set -euo pipefail
cd "$(dirname "$0")/.."

for tool in git docker go terraform python3 curl; do
  command -v "$tool" >/dev/null || {
    echo "$tool is not installed" >&2
    exit 1
  }
done

prefix=zz-rebuild-$$
image=$prefix:local
work=$(mktemp -d)
had_postgres=$(docker compose ps -q --status running postgres)
cleanup() {
  docker image rm "$image" >/dev/null 2>&1 || true
  [ -n "$had_postgres" ] || docker compose stop postgres >/dev/null 2>&1 || true
  rm -rf "$work"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

# Tracked and new files, without what .gitignore names: no data, no .env, no state.
mkdir "$work/repo"
git ls-files -z --cached --others --exclude-standard |
  while IFS= read -r -d '' f; do
    if [ -e "$f" ]; then cp --parents -P "$f" "$work/repo/"; fi
  done
cd "$work/repo"

echo "== Terraform: validate and test both roots (mocked providers)"
for root in bootstrap main; do
  terraform -chdir="infra/$root" init -backend=false -input=false -lockfile=readonly >/dev/null
  terraform -chdir="infra/$root" validate >/dev/null
  terraform -chdir="infra/$root" test >"$work/test.log" || {
    cat "$work/test.log" >&2
    exit 1
  }
  echo "PASS  infra/$root"
done
# The same mocks as the monitoring test, one run with the switch on, to read the
# task definitions out of.
{
  sed -n '1,/^# live_host_enabled is not set here/p' infra/main/tests/live_monitoring.tftest.hcl
  printf 'run "rebuild" {\n  command = plan\n  variables {\n    live_host_enabled = true\n  }\n}\n'
} >infra/main/tests/zz_rebuild.tftest.hcl
terraform -chdir=infra/main test -filter=tests/zz_rebuild.tftest.hcl -verbose -json >"$work/plan.jsonl" || {
  grep '"diagnostic"' "$work/plan.jsonl" >&2
  exit 1
}

echo "== image, built with no cache"
docker build -q --no-cache -t "$image" . >/dev/null
echo "PASS  the image the site and the tracker run builds"

echo "== containers"
port=$(python3 -I -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
python3 -I scripts/live_rebuild.py "$work/plan.jsonl" "$work" "$image" "$port" "$prefix" \
  scripts/live-check.sh --no-certificate "http://localhost:$port"

echo "== restore drill"
make --no-print-directory restore-drill >"$work/drill.log" 2>&1 || {
  cat "$work/drill.log" >&2
  exit 1
}
echo "PASS  a dump of invented players restores and every table matches"

echo "live-rebuild-check passed. What only AWS can show is listed at the top of scripts/live-rebuild-check.sh."
