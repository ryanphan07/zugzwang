#!/usr/bin/env bash
# FOR RYAN'S OWN TERMINAL ONLY. A Claude Code session never runs this: it applies
# Terraform with admin credentials and writes secrets to AWS.
#
# Everything that has to happen before the pull request that switches the live
# host on can be merged (docs/runbook.md, "Go live"). Each step is skipped when
# it is already done, so running it again is safe.
#
#   make live-prepare PROFILE=<aws profile> [DRY_RUN=1]
#   scripts/live-prepare.sh [--dry-run] <aws profile>
#
# --dry-run reads what the real run reads and changes nothing in AWS or GitHub.
set +x # a trace would print the secrets
set -euo pipefail

region=us-east-2
switch_branch=z3-s03o-switch-on

die() {
  echo "STOP: $*" >&2
  exit 1
}

dry=
if [ "${1:-}" = --dry-run ]; then
  dry=1
  shift
fi
if [ "$#" -ne 1 ] || [ -z "$1" ] || [ "${1#-}" != "$1" ]; then
  echo "usage: make live-prepare PROFILE=<aws profile> [DRY_RUN=1]" >&2
  exit 2
fi
profile=$1

cd "$(dirname "$0")/.."

# ---- 1. Checks ----------------------------------------------------------------

echo "== 1/4 checks"
for tool in git terraform aws openssl gh python3; do
  command -v "$tool" >/dev/null || die "$tool is not installed"
done
branch=$(git symbolic-ref --short -q HEAD || echo "no branch")
[ "$branch" = main ] || die "you are on $branch, not on main: git switch main"
[ -z "$(git status --porcelain)" ] || die "the working tree has changes: see git status"
git fetch --quiet origin main || die "cannot fetch origin/main"
[ "$(git rev-parse HEAD)" = "$(git rev-parse FETCH_HEAD)" ] || die "main is not the same as origin/main: git pull --ff-only"

# Only the named profile decides who Terraform and the AWS CLI are, and nothing
# from the shell changes what Terraform does.
unset AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY AWS_SESSION_TOKEN AWS_SECURITY_TOKEN AWS_DEFAULT_PROFILE
unset TF_CLI_ARGS TF_CLI_ARGS_init TF_CLI_ARGS_plan TF_CLI_ARGS_show TF_CLI_ARGS_apply TF_VAR_region TF_WORKSPACE TF_DATA_DIR
export AWS_PROFILE=$profile
aws sts get-caller-identity >/dev/null || die "the AWS profile $profile does not work"
configured=${AWS_REGION:-${AWS_DEFAULT_REGION:-$(aws configure get region || true)}}
[ -z "$configured" ] || [ "$configured" = "$region" ] || die "the region is $configured, and the project is in $region"
export AWS_REGION=$region AWS_DEFAULT_REGION=$region
[ -f infra/bootstrap/terraform.tfstate ] ||
  die "infra/bootstrap/terraform.tfstate is not here: run this in the clone where you first applied infra/bootstrap"
echo "ok: main is clean and current, the profile works, region $region"

# ---- 2. Bootstrap -------------------------------------------------------------

echo "== 2/4 infra/bootstrap"
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
terraform -chdir=infra/bootstrap init -input=false -lockfile=readonly >"$work/log" 2>&1 ||
  { cat "$work/log" >&2; die "terraform init failed"; }
terraform -chdir=infra/bootstrap plan -input=false -out="$work/plan" >"$work/log" 2>&1 ||
  { cat "$work/log" >&2; die "terraform plan failed"; }
terraform -chdir=infra/bootstrap show -json "$work/plan" >"$work/plan.json" || die "cannot read the plan"
# One line for each thing the plan would change.
python3 -I -c '
import json, sys
plan = json.load(open(sys.argv[1]))
if "format_version" not in plan:
    sys.exit("not a Terraform plan")
for r in plan.get("resource_changes", []):
    actions = r["change"]["actions"]
    if actions not in (["no-op"], ["read"]) or r["change"].get("importing"):
        print(r["address"], "-".join(actions) + ("-import" if r["change"].get("importing") else ""))
for name, o in plan.get("output_changes", {}).items():
    if o["actions"] != ["no-op"]:
        print("output." + name, "-".join(o["actions"]))
' "$work/plan.json" >"$work/changes" || die "cannot read the plan"

grep -v '^#' infra/bootstrap/expected-live-changes.txt >"$work/expected"
unexpected=$(grep -vxF -f "$work/expected" "$work/changes" || true)
if [ -n "$unexpected" ]; then
  echo "The plan would also do this:" >&2
  echo "$unexpected" >&2
  die "the plan is not the expected one (infra/bootstrap/expected-live-changes.txt); nothing was applied"
fi
if [ ! -s "$work/changes" ]; then
  echo "already applied, skipping"
else
  echo "The plan would change:"
  sed 's/^/  /' "$work/changes"
  if [ -n "$dry" ]; then
    echo "would ask for yes, then run: terraform -chdir=infra/bootstrap apply <this plan>"
  else
    printf 'Type yes to apply: '
    read -r answer || answer=
    [ "$answer" = yes ] || die "you did not type yes; nothing was applied"
    terraform -chdir=infra/bootstrap apply -input=false "$work/plan"
  fi
fi

# ---- 3. Secrets ---------------------------------------------------------------

echo "== 3/4 secrets in SSM"

# holds_placeholder <name>: true while the parameter is Terraform's "change-me".
# The value stays in this shell and is never printed.
holds_placeholder() {
  local value
  value=$(aws ssm get-parameter --region "$region" --name "$1" --with-decryption --query Parameter.Value --output text) ||
    die "cannot read $1. If it does not exist yet: merge the live host's pull requests, approve the Terraform run on main, then run this again"
  [ "$value" = change-me ]
}

# These two were set by hand for the month parse. Nothing here may invent them.
for name in /zz/ZZ_PLAYER_SALT /zz/ZZ_CONTACT_EMAIL; do
  if holds_placeholder "$name"; then
    die "$name still holds the placeholder; set it first (docs/runbook.md, \"A secret has to change\")"
  fi
done

# store <name> <openssl rand arguments>: only over the placeholder. The new value
# reaches the AWS CLI on stdin, never on a command line.
store() {
  local name=$1 value
  shift
  if ! holds_placeholder "$name"; then
    echo "$name is already set, skipping"
    return
  fi
  if [ -n "$dry" ]; then
    echo "would make $name with openssl and store it"
    return
  fi
  value=$(openssl rand "$@") || die "openssl failed"
  [ "${#value}" -ge 40 ] || die "openssl gave too little for $name"
  # The error text is dropped: AWS may quote the value it refused.
  printf '%s' "$value" | aws ssm put-parameter --region "$region" --name "$name" --type SecureString --overwrite \
    --value file:///dev/stdin >/dev/null 2>&1 || die "could not store $name; check the profile's rights and run this again"
  echo "$name stored"
}
store /zz/ZZ_TOKEN_KEY -base64 32
store /zz/ZZ_POSTGRES_PASSWORD -hex 32

# ---- 4. The switch ------------------------------------------------------------

echo "== 4/4 the pull request that switches the host on"
if [ -n "$dry" ]; then
  echo "READY (dry run: nothing was changed)"
else
  echo "READY"
fi
prs=$(gh pr list --head "$switch_branch" --state all --json number,isDraft,state \
  --jq '.[] | "\(.number) \(.isDraft) \(.state)"') || die "gh cannot list pull requests: gh auth login, then run this again"
number='' draft=''
while read -r n d state; do
  case $state in
  OPEN) number=$n draft=$d ;;
  MERGED)
    echo "#$n is already merged. Approve its Terraform run if you have not (gh run list --workflow terraform.yml)."
    exit 0
    ;;
  esac
done <<<"$prs"
if [ -z "$number" ]; then
  echo "There is no open pull request from $switch_branch yet. A later session opens it; run this again then."
  exit 0
fi
if [ "$draft" != true ]; then
  echo "#$number is already out of draft"
elif [ -n "$dry" ]; then
  echo "would run: gh pr ready $number"
else
  gh pr ready "$number" || die "could not take #$number out of draft"
fi
cat <<EOF
Left to do:
  1. Merge pull request #$number on GitHub.
  2. Approve the Terraform run it starts (the aws-apply environment). Hourly costs start there.
  3. Open the mail "AWS Notification - Subscription Confirmation" and click "Confirm subscription".
Then: make live-check URL=<live_site_url, at the end of the apply job's log>
EOF
