# Bootstrap (run once, by Ryan)

Terraform needs a state bucket and a role to run as before CI can apply anything. This root creates them. It is the one stack applied by hand, with your own credentials and local state (D37). Everything else lives in `infra/main/` and is applied by CI after you approve the `aws-apply` environment (D39).

It creates (all free, docs/budget.md):
- `zz-tfstate-<random>`: S3 bucket for `infra/main`'s state. Versioned, encrypted (SSE-S3), public access blocked, TLS only; locking uses S3's native lock file, no DynamoDB table.
- The GitHub Actions OIDC identity provider.
- `zz-plan`: read-only (`ReadOnlyAccess`); any workflow in `ryanphan07/zugzwang` may assume it.
- `zz-apply`: `PowerUserAccess` plus IAM writes limited to roles under `/zz/` that carry `zz-workload-boundary`; only a job in the GitHub environment `aws-apply` may assume it. It cannot delete or repolicy the state bucket.
- `zz-workload-boundary`: the permissions boundary every role `infra/main` creates must carry.

## Before you start
- AWS account on the free plan, root user with MFA, region us-east-2.
- Your admin identity: an IAM user (with MFA), not IAM Identity Center. Identity Center needs AWS Organizations, and joining Organizations upgrades a free-plan account to the paid plan (AWS free plan docs). Give it an access key for this one run; you can deactivate the key afterwards.
- Terraform 1.17.2 (`terraform version`). Install: download `terraform_1.17.2_linux_amd64.zip` from releases.hashicorp.com, check it against `terraform_1.17.2_SHA256SUMS`, unzip to `~/.local/bin`.
- GitHub environment `aws-apply` with you as required reviewer, and under "Deployment branches and tags" limited to `main`.

## GitHub subject format (D44)
This repository uses immutable OIDC subjects, so tokens carry `repo:ryanphan07@<ownerID>/zugzwang@<repoID>:...`, not `repo:ryanphan07/zugzwang:...`. The trust conditions use the prefix in `variables.tf` (`github_subject_prefix`). The IDs are public. If the repository is renamed, nothing changes (the IDs stay); if it is deleted and recreated or transferred, re-read the prefix and re-apply:
```
gh api repos/ryanphan07/zugzwang/actions/oidc/customization/sub
```
Use the `sub_claim_prefix` value as `github_subject_prefix`.

## Run it (about 5 minutes)
From the repository root, with your admin credentials in the environment (for example `export AWS_PROFILE=<your profile>`):
```
cd infra/bootstrap
terraform init
terraform apply
```
Read the plan (14 resources, all free), type `yes`.

## Hand the outputs to GitHub (about 3 minutes)
Still in `infra/bootstrap`. These hold the account ID, so they go into GitHub settings, never into the repository:
```
gh variable set ZZ_TF_STATE_BUCKET --body "$(terraform output -raw state_bucket)"
gh variable set ZZ_PLAN_ROLE_ARN --body "$(terraform output -raw plan_role_arn)"
gh variable set ZZ_APPLY_ROLE_ARN --env aws-apply --body "$(terraform output -raw apply_role_arn)"
gh secret set ZZ_ALARM_EMAIL
```
The last command prompts for the address the budget alarms email; it is a secret so it never appears in public logs. AWS emails that address once to confirm the subscription after the first apply.

## Keep the local state
`infra/bootstrap/terraform.tfstate` is git-ignored and holds no secrets, only resource IDs. Keep it: changing or removing the bootstrap later needs it. The state bucket has `prevent_destroy`, so `terraform destroy` here fails until that line is removed on purpose (teardown, Z4).

## Changing it later
Only you apply this root. If a later session needs zz-apply or the boundary to allow more, it edits these files in a PR, and you rerun `terraform apply` here after merge.

## Before the live host
`infra/main/host.tf` describes the live EC2 host behind `live_host_enabled`, which is off. Before it can be switched on, this root must be applied once more. One run covers everything planned for the live host so far:
- `zz-apply` learns to manage instance profiles under `/zz/`, and to pass roles under `/zz/` to EC2 and to EventBridge Scheduler.
- The boundary gains the ECS agent's and Session Manager's actions, starting `zz-*` tasks in cluster `zz` on a schedule (with the roles those tasks use), and publishing to `zz-*` SNS topics.

CloudFront and its VPC origins, certificates, the `zz-backup-*` bucket, SNS topics, CloudWatch alarms and schedules need nothing here: `PowerUserAccess`, which `zz-apply` already has, covers creating them.

After the pull request is merged and pulled, from the repository root with your admin credentials in the environment:
```
terraform -chdir=infra/bootstrap apply
```
The plan should change two resources in place, `aws_iam_role_policy.apply_iam` and `aws_iam_policy.workload_boundary`: 0 to add, 2 to change, 0 to destroy. If it wants to add, replace or destroy anything, answer `no` and stop. It costs nothing, and no output changes, so nothing needs handing to GitHub again.
