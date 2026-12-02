#!/usr/bin/env bash
# Lints every aws_iam_policy_document a Terraform plan rendered with IAM Access
# Analyzer's ValidatePolicy (Z2-S2). Run from the Terraform root with the saved
# plan as $1. Writes a table to the job summary with the account ID masked.
# Exit 1 on any ERROR finding; exit 0 with a warning if the caller's role may
# not call ValidatePolicy (best effort: zz-plan is not widened for it).
set -euo pipefail

plan=${1:?usage: iam-lint.sh <saved plan>}
: "${ACCOUNT_ID:?account ID missing; refusing to publish unmasked output}"
summary=${GITHUB_STEP_SUMMARY:-/dev/stdout}
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

terraform show -json "$plan" >"$work/plan.json"
# Documents read during plan sit in prior_state; ones that depend on values
# known only after apply are deferred to apply and cannot be checked yet.
jq -c '.prior_state.values.root_module.resources // [] | .[]
  | select(.mode == "data" and .type == "aws_iam_policy_document")
  | {name: (.name + (if .index != null then "[\(.index)]" else "" end)), json: .values.json}' \
  "$work/plan.json" >"$work/docs.jsonl"
deferred=$(jq '[.resource_changes // [] | .[] | select(.mode == "data" and .type == "aws_iam_policy_document")] | length' "$work/plan.json")

errors=0
{
  echo '### IAM policy lint (Access Analyzer ValidatePolicy)'
  echo
  echo '| document | type | errors | security warnings | warnings | suggestions | issue codes |'
  echo '| --- | --- | --- | --- | --- | --- | --- |'
} >>"$summary"

while IFS= read -r doc; do
  name=$(jq -r .name <<<"$doc")
  jq -r .json <<<"$doc" >"$work/policy.json"
  args=(--policy-type IDENTITY_POLICY)
  if [[ $name == *_trust* ]]; then
    args=(--policy-type RESOURCE_POLICY --validate-policy-resource-type AWS::IAM::AssumeRolePolicyDocument)
  elif jq -e '[.Statement[] | has("Principal")] | any' "$work/policy.json" >/dev/null; then
    args=(--policy-type RESOURCE_POLICY)
    if grep -q '"arn:aws[a-z-]*:s3:::' "$work/policy.json"; then
      args+=(--validate-policy-resource-type AWS::S3::Bucket)
    fi
  fi
  if ! aws accessanalyzer validate-policy "${args[@]}" \
    --policy-document "file://$work/policy.json" --output json >"$work/out.json" 2>"$work/err.txt"; then
    if grep -q 'AccessDenied' "$work/err.txt"; then
      echo "::warning::zz-plan may not call access-analyzer:ValidatePolicy; IAM lint skipped (STATUS.md Open issues)."
      echo "Skipped: the plan role may not call ValidatePolicy." >>"$summary"
      exit 0
    fi
    sed "s/${ACCOUNT_ID}/<account>/g" "$work/err.txt" >&2
    exit 1
  fi
  count() { jq --arg t "$1" '[.findings[] | select(.findingType == $t)] | length' "$work/out.json"; }
  e=$(count ERROR)
  codes=$(jq -r '[.findings[].issueCode] | unique | join(", ")' "$work/out.json")
  echo "| $name | ${args[1]} | $e | $(count SECURITY_WARNING) | $(count WARNING) | $(count SUGGESTION) | $codes |" >>"$summary"
  errors=$((errors + e))
done <"$work/docs.jsonl"

{
  echo
  echo "Checked: $(wc -l <"$work/docs.jsonl") documents. Deferred to apply (not checked): $deferred."
} >>"$summary"
if ((errors > 0)); then
  echo "::error::Access Analyzer reported $errors ERROR finding(s); see the job summary."
  exit 1
fi
